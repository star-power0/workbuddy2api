// Package server 暴露 OpenAI 兼容 HTTP 接口，内部驱动 pool 挑号 + upstream 转发。
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"workbuddy2api/internal/auth"
	"workbuddy2api/internal/pool"
	"workbuddy2api/internal/session"
	"workbuddy2api/internal/upstream"
)

// ctxKeyRegion 请求上下文键：鉴权解析出的区域限定（"cn"/"global"/"" = 自动路由）。
type ctxKeyRegion struct{}

// ctxKeyEntry 请求上下文键：命中的附加密钥条目（主 key / 分区 key 时为 nil）。
type ctxKeyEntry struct{}

// RegionKeys 分区 key 集（Config 组装用导出形态）。
type RegionKeys struct {
	Main   string // 主 key：自动路由（"" 区域语义）
	CN     string // 强制国内池
	Global string // 强制国际池
}

// regionKeys 鉴权用分区 key 集（启动时从 config 快照，运行期只读）。
type regionKeys = RegionKeys

// resolveRegion 返回 key 对应的区域限定；key 不匹配任何一把返回 matched=false。
func (rk *RegionKeys) resolveRegion(key string) (region string, matched bool) {
	if rk.Main != "" && key == rk.Main {
		return "", true
	}
	if rk.CN != "" && key == rk.CN {
		return "cn", true
	}
	if rk.Global != "" && key == rk.Global {
		return "global", true
	}
	return "", false
}

// Config handler 依赖。
type Config struct {
	Pool      *pool.Pool
	Upstream  *upstream.Client
	APIKey    string // 空 = 不鉴权
	MaxRotate int    // 单请求最多换号次数，默认 3
	// Session 会话粘性路由器（可选；nil = 关闭粘性，纯 Pick 轮换）。
	Session *session.Router
	// StickyCount 返回当前粘性会话绑定数（供 /status）；nil 时报告 0。
	StickyCount func() int
	// RedisMode 观测字段（"upstash" / "noop"），供 /status 透出。
	RedisMode    string
	SoftCooldown time.Duration // 429 冷却，默认 60s
	RefreshSkew  time.Duration // token 提前刷新窗口，默认 10m
	// Allowlist 模型白名单：空 = 全部放行；非空时 /v1/models 过滤 + chat 校验 403。
	// admin 改白名单直接替换本 slice（引用不可变，并发读安全）。
	Allowlist []string
	// RegionKeys 分区 key（可选）：命中 cn/global 专属 key 的请求强制路由对应区池；
	// 主 key 自动路由。零值 = 仅主 key 语义。
	RegionKeys RegionKeys
	// APIKeys 附加密钥列表（admin 页管理，存 config.json api_keys）：与主 key 并存，
	// 任一启用项命中即放行，语义等同主 key（两区自动路由）。整体原子替换（引用不可变，并发读安全）。
	APIKeys []APIKeyEntry
	// KeyDefaultMaxConcurrent / KeyDefaultRatePerMin 附加密钥未单独设置时的默认限额
	// （0 = 不限）。对应 config.key_defaults.max_concurrent / rate_per_min。
	KeyDefaultMaxConcurrent int
	KeyDefaultRatePerMin    int
	// Admin 状态页依赖（可零值：对应能力降级）。
	Admin AdminExtras
}

// Handler 主路由。
type Handler struct {
	cfg Config
	mux *http.ServeMux
}

// NewHandler 构建 handler。
func NewHandler(cfg Config) *Handler {
	if cfg.MaxRotate <= 0 {
		cfg.MaxRotate = 3
	}
	if cfg.SoftCooldown <= 0 {
		cfg.SoftCooldown = 60 * time.Second
	}
	if cfg.RefreshSkew <= 0 {
		cfg.RefreshSkew = 10 * time.Minute
	}
	// RegionKeys 归一化：Main 缺省取 APIKey（兼容零值 Config——只设 APIKey 时主 key 语义不变）。
	if cfg.RegionKeys.Main == "" {
		cfg.RegionKeys.Main = cfg.APIKey
	}
	h := &Handler{cfg: cfg, mux: http.NewServeMux()}
	// 注入分 key 的默认限额（未单独设置时回落）。
	limiter.Configure(cfg.KeyDefaultRatePerMin, cfg.KeyDefaultMaxConcurrent)
	h.mux.HandleFunc("POST /v1/chat/completions", h.withAuth(h.chatCompletions))
	h.mux.HandleFunc("GET /v1/models", h.withAuth(h.models))
	h.mux.HandleFunc("GET /status", h.withAuth(h.status))
	h.mux.HandleFunc("GET /healthz", h.healthz)
	h.registerAdmin(cfg.Admin)
	return h
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mux.ServeHTTP(w, r)
}

func (h *Handler) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.cfg.APIKey != "" {
			authz := r.Header.Get("Authorization")
			if !strings.HasPrefix(authz, "Bearer ") {
				writeOpenAIError(w, http.StatusUnauthorized, "invalid_api_key", "missing or invalid API key")
				return
			}
			key := strings.TrimPrefix(authz, "Bearer ")
			region, matched := h.cfg.RegionKeys.resolveRegion(key)

			// 附加密钥列表：命中即放行，但要过到期 / 启用 / 限额四道闸门。
			var entry *APIKeyEntry
			if !matched {
				entry = findAPIKey(h.cfg.APIKeys, key)
				if entry != nil {
					if !entry.Enabled {
						writeOpenAIError(w, http.StatusUnauthorized, "invalid_api_key", "api key is disabled")
						return
					}
					if entry.Expired(time.Now()) {
						writeOpenAIError(w, http.StatusUnauthorized, "api_key_expired",
							"api key expired at "+entry.ExpiresAt)
						return
					}
					matched = true
					// 附加密钥可锁定区域；未锁定则跟随模型自动路由。
					region = entry.EffectiveRegion()
				}
			}

			if !matched {
				writeOpenAIError(w, http.StatusUnauthorized, "invalid_api_key", "missing or invalid API key")
				return
			}

			// key 级准入：每分钟请求数 + 并发在途（主 key / 分区 key 不受限）。
			if entry != nil {
				ls, retry, ok := limiter.Acquire(entry.ID, entry.RatePerMin, entry.MaxConcurrent)
				if !ok {
					w.Header().Set("Retry-After", strconv.Itoa(retry))
					writeOpenAIError(w, http.StatusTooManyRequests, "rate_limit_exceeded",
						fmt.Sprintf("key rate/concurrency limit exceeded, retry after %ds", retry))
					return
				}
				defer limiter.Release(ls)
			}

			// 区域限定随上下文传递（"" = 主 key 自动路由）。
			if region != "" {
				r = r.WithContext(context.WithValue(r.Context(), ctxKeyRegion{}, region))
			}
			if entry != nil {
				r = r.WithContext(context.WithValue(r.Context(), ctxKeyEntry{}, entry))
			}
		}
		next(w, r)
	}
}

func (h *Handler) healthz(w http.ResponseWriter, r *http.Request) {
	total, healthy, _, _, _ := h.cfg.Pool.CountsDetailed()
	// 用 ServableNow 判定：healthy>0 但全占满在途时 chat 会 503，探活必须同口径，
	// 否则负载均衡器会把流量持续打进无法受理的实例。
	status := http.StatusOK
	if !h.cfg.Pool.ServableNow() {
		status = http.StatusServiceUnavailable
	}
	writeJSON(w, status, map[string]any{"healthy": healthy, "total": total})
}

func (h *Handler) status(w http.ResponseWriter, r *http.Request) {
	total, healthy, cooling, disabled, inFlightFull := h.cfg.Pool.CountsDetailed()
	sticky := 0
	if h.cfg.StickyCount != nil {
		sticky = h.cfg.StickyCount()
	}
	redisMode := h.cfg.RedisMode
	if redisMode == "" {
		redisMode = "noop"
	}
	cnTotal, cnHealthy := h.cfg.Pool.CountsByRegion("cn")
	glTotal, glHealthy := h.cfg.Pool.CountsByRegion("global")
	writeJSON(w, http.StatusOK, map[string]any{
		"accounts":        h.cfg.Pool.List(),
		"total":           total,
		"healthy":         healthy,
		"cooling":         cooling,
		"disabled":        disabled,
		"in_flight_full":  inFlightFull,
		"sticky_sessions": sticky,
		"redis_mode":      redisMode,
		"regions": map[string]any{
			"cn":      map[string]int{"total": cnTotal, "healthy": cnHealthy},
			"global":  map[string]int{"total": glTotal, "healthy": glHealthy},
		},
	})
}

// 静态 CN 模型表（api-reference §5，动态接口失败时的回退）。
var staticModels = []map[string]any{
	{"id": "glm-5.2", "object": "model", "created": 1753600000, "owned_by": "workbuddy", "context_length": 131072},
	{"id": "glm-5.1", "object": "model", "created": 1753600000, "owned_by": "workbuddy", "context_length": 131072},
	{"id": "glm-5v-turbo", "object": "model", "created": 1753600000, "owned_by": "workbuddy", "context_length": 131072},
	{"id": "kimi-k2.7", "object": "model", "created": 1753600000, "owned_by": "workbuddy", "context_length": 131072},
	{"id": "minimax-m3", "object": "model", "created": 1753600000, "owned_by": "workbuddy", "context_length": 131072},
	{"id": "hy3", "object": "model", "created": 1753600000, "owned_by": "workbuddy", "context_length": 131072},
	{"id": "hy3-preview", "object": "model", "created": 1753600000, "owned_by": "workbuddy", "context_length": 131072},
	{"id": "hy3-preview-agent", "object": "model", "created": 1753600000, "owned_by": "workbuddy", "context_length": 131072},
	{"id": "deepseek-v4-pro", "object": "model", "created": 1753600000, "owned_by": "workbuddy", "context_length": 131072},
	{"id": "deepseek-v4-flash", "object": "model", "created": 1753600000, "owned_by": "workbuddy", "context_length": 131072},
}

// dynamicModelsCache 动态模型缓存（按区各一份；region="" 为旧单区语义，仅测试直接注入用）。
var dynamicModelsCache struct {
	sync.RWMutex
	cn, intl dynamicModelsEntry
}

type dynamicModelsEntry struct {
	ids      []upstream.ModelInfo
	fetched  time.Time // 最近一次成功拉取时间
	lastFail time.Time // 最近一次拉取失败时间（负缓存）
}

const (
	dynamicModelsTTL        = time.Hour
	modelsFetchFailCooldown = 5 * time.Minute
)

// models 返回模型列表：优先动态（缓存 1h），失败回退静态表；白名单非空时过滤。
// 分区 key（cn/global）只返回对应区目录（额度隔离语义）；主 key 返回两区并集（去重）。
func (h *Handler) models(w http.ResponseWriter, r *http.Request) {
	keyRegion, _ := r.Context().Value(ctxKeyRegion{}).(string)
	var list []map[string]any
	switch keyRegion {
	case "cn":
		cnInfos, _ := h.allRegionModels()
		list = h.wrapModels(cnInfos)
		if len(list) == 0 {
			list = staticModels
		}
	case "global":
		_, glInfos := h.allRegionModels()
		list = h.wrapModels(glInfos) // 无国际账号时为空列表（不暴露他区模型）
	default:
		list = h.modelList()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"object": "list",
		"data":   h.filterForAPIKey(r, filterModels(list, parseAllowlist(h.cfg.Allowlist))),
	})
}

// filterForAPIKey 按分 key 的 Models 再收窄模型列表（子集语义）；未限制则原样返回。
func (h *Handler) filterForAPIKey(r *http.Request, list []map[string]any) []map[string]any {
	entry, _ := r.Context().Value(ctxKeyEntry{}).(*APIKeyEntry)
	if entry == nil || len(entry.Models) == 0 {
		return list
	}
	allow := make(map[string]bool, len(entry.Models))
	for _, m := range entry.Models {
		allow[m] = true
	}
	out := make([]map[string]any, 0, len(list))
	for _, m := range list {
		if id, ok := m["id"].(string); ok && allow[id] {
			out = append(out, m)
		}
	}
	return out
}

// wrapModels ModelInfo 列表 → OpenAI 格式（modelList 的去重包装器拆出来的公用部分）。
func (h *Handler) wrapModels(infos []upstream.ModelInfo) []map[string]any {
	if len(infos) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(infos))
	for _, mi := range infos {
		entry := map[string]any{
			"id":                mi.ID,
			"object":            "model",
			"created":           1753600000,
			"owned_by":          "workbuddy",
			"context_length":    mi.ContextWindow,
			"max_output_tokens": mi.MaxTokens,
		}
		if mi.Region != "" {
			entry["region"] = mi.Region // admin 页标注用；OpenAI 客户端忽略未知字段
		}
		if mi.ContextWindow == 0 {
			entry["context_length"] = 131072 // 兜底
		}
		out = append(out, entry)
	}
	return out
}

// filterModels 按白名单过滤模型条目（条目可带 region；两区条目均放行）；白名单空 = 全部放行。
func filterModels(list []map[string]any, entries []allowlistEntry) []map[string]any {
	if len(entries) == 0 {
		return list
	}
	out := make([]map[string]any, 0, len(list))
	for _, m := range list {
		id, ok := m["id"].(string)
		if !ok {
			continue
		}
		rg, _ := m["region"].(string)
		if allowlistedFor(entries, id, rg) {
			out = append(out, m)
		}
	}
	return out
}

// allowlistEntry 单条白名单：id + 可选区域限定（"" = 两区生效，兼容旧纯 id 条目）。
type allowlistEntry struct {
	ID     string
	Region string // "cn" / "global" / ""（两区）
}

// parseAllowlist 解析白名单条目：支持 "model"（两区）与 "model@cn" / "model@global"（分区）。
func parseAllowlist(items []string) []allowlistEntry {
	out := make([]allowlistEntry, 0, len(items))
	for _, raw := range items {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		e := allowlistEntry{ID: s}
		if i := strings.LastIndex(s, "@"); i > 0 {
			suffix := strings.ToLower(s[i+1:])
			if suffix == "cn" || suffix == "global" {
				e.ID, e.Region = s[:i], suffix
			}
		}
		out = append(out, e)
	}
	return out
}

// allowlistedFor 判定 (model, region) 是否放行：条目 region 为空 = 两区生效；
// region 非空时仅匹配对应区（region 空的请求按任意区放行语义处理）。
func allowlistedFor(entries []allowlistEntry, model, region string) bool {
	for _, e := range entries {
		if e.ID != model {
			continue
		}
		if e.Region == "" || region == "" || e.Region == region {
			return true
		}
	}
	return false
}

// allRegionModels 返回（国内表， 国际表）。国内无账号时国内表为 nil（回退静态表）；
// 国际无账号时国际表恒 nil（国际模型不对外暴露，路由全部落国内）。
// 返回前给每个条目标上 Region（admin 页标注 + modelRegion 二次利用）。
// 注意：跨区同名模型**不去重**——admin 页两区各显示一条（对齐官方客户端目录）；
// 去重只发生在 modelList() 的对外 /v1/models 输出（OpenAI 语义要求 id 唯一）。
func (h *Handler) allRegionModels() (cn, intl []upstream.ModelInfo) {
	cnRaw := h.fetchDynamicModelsFor("cn")
	intl = h.fetchDynamicModelsFor("global")
	cn = make([]upstream.ModelInfo, len(cnRaw))
	for i, mi := range cnRaw {
		mi.Region = "cn"
		cn[i] = mi
	}
	for i := range intl {
		intl[i].Region = "global"
	}
	return cn, intl
}

// adminRegionModels admin 页专用：两区原始表（不去重，跨区模型两区各一条，
// 对齐官方客户端目录）。条目只含 id/region。
func (h *Handler) adminRegionModels() []map[string]any {
	cnInfos, glInfos := h.allRegionModels()
	out := make([]map[string]any, 0, len(cnInfos)+len(glInfos))
	for _, mi := range cnInfos {
		out = append(out, map[string]any{"id": mi.ID, "region": "cn"})
	}
	for _, mi := range glInfos {
		out = append(out, map[string]any{"id": mi.ID, "region": "global"})
	}
	return out
}

// modelList 动态获取模型列表（两区并集去重，国内优先）并包装成 OpenAI 格式（含 context_length）。
// 两区动态表都拿不到时回退静态 CN 表。
func (h *Handler) modelList() []map[string]any {
	cnInfos, glInfos := h.allRegionModels()
	seen := map[string]bool{}
	var infos []upstream.ModelInfo
	for _, mi := range cnInfos {
		if !seen[mi.ID] {
			seen[mi.ID] = true
			infos = append(infos, mi)
		}
	}
	for _, mi := range glInfos {
		if !seen[mi.ID] {
			seen[mi.ID] = true
			infos = append(infos, mi)
		}
	}
	if len(infos) > 0 {
		return h.wrapModels(infos)
	}
	return staticModels
}

// modelRegion 解析模型所属区（只读缓存表，不触发上游拉取——chat 热路径安全）：
// 国际表有它 → "global"；国内表有它（国际表没有）→ "cn"；两区都有或都未知 → ""（任意区，全池轮转）。
// 缓存表由 /v1/models 与 admin 页访问驱动刷新；空表阶段未知模型走全池轮换（与旧行为一致）。
func (h *Handler) modelRegion(model string) string {
	dynamicModelsCache.RLock()
	cnInfos := dynamicModelsCache.cn.ids
	glInfos := dynamicModelsCache.intl.ids
	dynamicModelsCache.RUnlock()
	inCN, inGL := false, false
	for _, mi := range cnInfos {
		if mi.ID == model {
			inCN = true
			break
		}
	}
	for _, mi := range glInfos {
		if mi.ID == model {
			inGL = true
			break
		}
	}
	switch {
	case inGL && !inCN:
		return "global"
	case inCN && !inGL:
		return "cn"
	default:
		return "" // 两区都有 / 都未知：任意区
	}
}

// fetchDynamicModelsFor 从指定 region 池中任一健康账号拉模型列表（含 contextWindow/maxTokens），缓存 1h。
// 拉取失败记录时间戳进入 5min 负缓存，冷却期内直接用静态表，避免反复打上游。
// region="cn" 时池中无账号返回 nil（回退静态表）；region="global" 无账号同样 nil（不暴露国际模型）。
func (h *Handler) fetchDynamicModelsFor(region string) []upstream.ModelInfo {
	ent := &dynamicModelsCache.cn
	if region == "global" {
		ent = &dynamicModelsCache.intl
	}
	dynamicModelsCache.RLock()
	if len(ent.ids) > 0 && time.Since(ent.fetched) < dynamicModelsTTL {
		out := ent.ids
		dynamicModelsCache.RUnlock()
		return out
	}
	// 失败负缓存：冷却期内不再请求上游。
	if !ent.lastFail.IsZero() && time.Since(ent.lastFail) < modelsFetchFailCooldown {
		dynamicModelsCache.RUnlock()
		return nil
	}
	dynamicModelsCache.RUnlock()

	acct := h.cfg.Pool.PickForRegion(region, nil)
	if acct == nil {
		return nil
	}
	infos, err := h.cfg.Upstream.FetchModels(acct)
	if err != nil || len(infos) == 0 {
		// 拉取失败惩罚该账号，避免下次 Pick 又选中同一个反复失败；lastFail 保持该区负缓存。
		h.cfg.Pool.NoteError(acct.UID)
		dynamicModelsCache.Lock()
		ent.lastFail = time.Now()
		dynamicModelsCache.Unlock()
		return nil
	}
	dynamicModelsCache.Lock()
	ent.ids = infos
	ent.fetched = time.Now()
	ent.lastFail = time.Time{} // 成功则清空负缓存
	dynamicModelsCache.Unlock()
	return infos
}

// maxBodyBytes 请求体上限。旧值 8<<20 会静默截断超限请求体：JSON 变成半截 →
// 解析失败 → model 字段读不到 → 被白名单门禁误报成 403 model_not_allowed /
// 400 model is required，把「请求体过大」伪装成「账号或白名单有问题」。
// 实测依据（2026-09-18）：
//   - 上游 copilot.tencent.com 接受 ≥96 MiB 请求体（1/8/16/24/32/48/64/96 MiB 全部 200）；
//   - 本代理内存随 body 线性增长：8 MiB→105 MB / 32 MiB→266 MB / 64 MiB→454 MB / 96 MiB→710 MB；
//   - DSH 会把截图以 base64 内联进请求体，实测约 3.7 MB/张（1080x2400 长截图）。
// 取 32 MiB：覆盖「十几张高清截图」的真实会话（观察到的失败样本 base64 后约 8.2 MiB），
// 留约 4 倍余量，同时把单请求内存峰值压在 ~270 MB（本机单用户代理可接受）。
const maxBodyBytes = 32 << 20

func (h *Handler) chatCompletions(w http.ResponseWriter, r *http.Request) {
	// MaxBytesReader 超限时返回 *http.MaxBytesError，而不是像 LimitReader 那样
	// 静默截断——截断会让下游把「请求体过大」误诊成 model 缺失。
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			// 请求级统计：与下方正常路径一致地记一行表格日志 + /admin 请求日志。
			// 注意 body 已被截断、无法解析 model，st 以空 body 构造（model 记为 "-"）。
			st := newChatStat(time.Now(), nil, false)
			defer st.done()
			st.status = http.StatusRequestEntityTooLarge
			// 显式落一行 stderr：旧行为下这类请求完全静默，是排查时最大的盲区。
			log.Printf("chat: request body over limit (%d bytes) - rejected 413", mbe.Limit)
			writeOpenAIError(w, http.StatusRequestEntityTooLarge, "request_too_large",
				fmt.Sprintf("request body exceeds limit of %d bytes", maxBodyBytes))
			return
		}
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request", "read body: "+err.Error())
		return
	}
	var peek struct {
		Stream bool   `json:"stream"`
		Model  string `json:"model"`
	}
	_ = json.Unmarshal(body, &peek)

	// 请求级统计：出口即打一行表格日志（任何路径都会走到）。
	st := newChatStat(time.Now(), body, peek.Stream)
	defer st.done()

	// 命中的附加密钥（主 key / 分区 key 时为 nil）：用于分 key 统计与模型子集校验。
	if keyEntry, _ := r.Context().Value(ctxKeyEntry{}).(*APIKeyEntry); keyEntry != nil {
		st.keyID = keyEntry.ID
		st.keyName = keyEntry.Name
	}

	// key 区域限定（"" = 主 key 自动路由）。
	keyRegion, _ := r.Context().Value(ctxKeyRegion{}).(string)

	// model 必填校验：缺失时返回 400（OpenAI 语义），
	// 避免被下方白名单误报成 403 "model - not in allowlist"（该错误码指向白名单/账号，排查时严重误导）。
	if peek.Model == "" {
		st.status = http.StatusBadRequest
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "model is required")
		return
	}

	// 白名单门禁：非空时请求模型必须对 (模型, key区域) 放行（zcode-api 同语义 403 model_not_allowed）。
	entries := parseAllowlist(h.cfg.Allowlist)
	if len(entries) > 0 && !allowlistedFor(entries, st.model, keyRegion) {
		st.status = http.StatusForbidden
		writeOpenAIError(w, http.StatusForbidden, "model_not_allowed",
			"model "+st.model+" not in allowlist")
		return
	}

	// 分 key 的模型限制：在主 key 白名单之上再收窄（子集语义，不能突破主 key）。
	// keyEntry.Models 为空 = 不额外限制，沿用主 key 白名单。
	if keyEntry, _ := r.Context().Value(ctxKeyEntry{}).(*APIKeyEntry); keyEntry != nil && len(keyEntry.Models) > 0 {
		allowed := false
		for _, m := range keyEntry.Models {
			if m == st.model {
				allowed = true
				break
			}
		}
		if !allowed {
			st.status = http.StatusForbidden
			writeOpenAIError(w, http.StatusForbidden, "model_not_allowed",
				"model "+st.model+" not allowed for this api key")
			return
		}
	}

	tried := map[string]bool{}
	var lastErr error

	// 会话粘性：从请求体提取会话键并解析绑定号（找不到/无效则 stickyUID 为空，走普通轮换）。
	sessKey := ""
	stickyUID := ""
	if h.cfg.Session != nil {
		sessKey = session.ExtractKey(body)
		if sessKey != "" {
			if uid, ok := h.cfg.Session.Resolve(sessKey); ok {
				stickyUID = uid
			}
		}
	}

	// 区域限定：分区 key（cn/global）优先于模型自动路由——额度隔离语义，
	// key 说了算。主 key（无区域限定）时回落到按模型所属区自动路由。
	modelRegion := keyRegion
	if modelRegion == "" {
		modelRegion = h.modelRegion(peek.Model)
	}
	if stickyUID != "" && modelRegion != "" {
		if a := h.cfg.Pool.PickByUID(stickyUID); a != nil && a.Region() != modelRegion {
			h.cfg.Session.Unbind(sessKey)
			stickyUID = ""
		}
	}

	// 在途租约：成功选中即占名额；函数出口（含成功 return 与 panic）统一释放。
	var heldUID string
	defer func() {
		if heldUID != "" {
			h.cfg.Pool.Release(heldUID)
		}
	}()
	releaseHeld := func() {
		if heldUID != "" {
			h.cfg.Pool.Release(heldUID)
			heldUID = ""
		}
	}
	// fail 在轮转失败分支统一：释放租约 + 若失败号正是粘性号则解绑（下次请求重新分配）。
	fail := func(uid string) {
		releaseHeld()
		if stickyUID != "" && uid == stickyUID {
			h.cfg.Session.Unbind(sessKey)
			stickyUID = ""
		}
	}

	for i := 0; i < h.cfg.MaxRotate; i++ {
		// 选号：粘性号优先（PickByUID 已校验 health + 在途未满），否则普通轮换。
		var acct *auth.Auth
		if stickyUID != "" {
			acct = h.cfg.Pool.PickByUID(stickyUID)
			if acct == nil {
				// 粘性号当前不可用（冷却/占满）→ 解绑，本次回落普通轮换。
				h.cfg.Session.Unbind(sessKey)
				stickyUID = ""
			}
		}
		if acct == nil {
			acct = h.pickForModel(modelRegion, peek.Model, tried)
		}
		if acct == nil {
			st.status = http.StatusServiceUnavailable
			break
		}
		st.uid = acct.UID
		tried[acct.UID] = true

		// 占用在途名额：Pick 已跳过满额账号，此处 CAS 兜底并发抢名额的竞态。
		if !h.cfg.Pool.Acquire(acct.UID) {
			// 若被抢的正是粘性号，立即解绑并回落普通轮换，避免下一轮仍撞同一个
			// 满载粘性号再浪费一次 PickByUID 往返（语义与 fail()/PickByUID-nil 的解绑一致）。
			if stickyUID != "" && acct.UID == stickyUID {
				h.cfg.Session.Unbind(sessKey)
				stickyUID = ""
			}
			continue // 最后一个名额被并发抢走 → 换号
		}
		heldUID = acct.UID

		// token 临近过期 → 先 refresh（失败冷却换号）
		if acct.NeedsRefresh(h.cfg.RefreshSkew) {
			if err := h.cfg.Upstream.RefreshToken(acct); err != nil {
				lastErr = err
				var ue *upstream.Error
				if errors.As(err, &ue) && ue.Kind == upstream.ErrSessionDead {
					h.cfg.Pool.Disable(acct.UID, "refresh session dead")
				} else {
					h.cfg.Pool.NoteError(acct.UID)
				}
				fail(acct.UID)
				continue
			}
			if err := acct.SaveAtomic(); err != nil {
				// 刷新成功但落盘失败：下次启动会用旧 token，必须暴露
				log.Printf("chat refresh uid=%s: save auth failed: %v", acct.UID, err)
			}
		}

		rc, status, respBody, terr := h.cfg.Upstream.ChatStream(acct, body)
		if terr != nil {
			// 网络层抖动：只换号，不喂熔断计数（传输层错误对连续失败连坐熔断过于严苛）。
			// 上游 client 已打 transport error 日志。
			st.status = http.StatusServiceUnavailable
			lastErr = terr
			fail(acct.UID)
			continue
		}
		if status >= 400 {
			st.status = status
			kind := upstream.Classify(status, string(respBody))
			lastErr = &upstream.Error{Kind: kind, Status: status, Msg: string(respBody)}
			// 400 means the request body itself is invalid (e.g. model_param_invalid);
			// another account would fail identically, so pass the upstream status and
			// body straight through instead of burning the rotation budget and then
			// reporting a misleading 503.
			if status == http.StatusBadRequest {
				fail(acct.UID)
				writeUpstreamClientError(w, status, respBody)
				return
			}
			h.applyErrorPolicy(acct.UID, kind, string(respBody), peek.Model)
			fail(acct.UID)
			continue
		}
		h.cfg.Pool.NoteSuccess(acct.UID)
		// 粘性跟随最终成功号：本轮成功的账号成为该会话的粘性绑定（覆盖旧绑定）。
		// 若 sticky 号失败、轮换到别的号成功，这里把会话重绑到新号，多轮对话下一跳不再随机抽。
		if sessKey != "" && h.cfg.Session != nil {
			h.cfg.Session.Bind(sessKey, acct.UID)
		}
		if peek.Stream {
			// 流式：透传结束后立即关闭上游 body，避免 defer 在轮转场景下堆积 fd。
			st.status = http.StatusOK
			stats := newChatStatsReaderSince(rc, st.start)
			_ = upstream.Stream(w, stats)
			st.ttfb = stats.TTFB()
			st.toks, _ = stats.Tokens()
			st.inToks = stats.InputTokens()
			st.credit = stats.Credit()
			rc.Close()
			return
		}
		resp, err := upstream.Aggregate(rc)
		rc.Close()
		if err != nil {
			// 上游流解析失败：客户端还没看到任何输出，回 502 并告知原因。
			writeOpenAIError(w, http.StatusBadGateway, "upstream_parse", err.Error())
			st.status = http.StatusBadGateway
			return
		}
		writeJSON(w, http.StatusOK, resp)
		st.status = http.StatusOK
		st.toks = completionTokens(resp)
		st.inToks = syncInputTokens(resp)
		st.credit = syncCredit(resp)
		return
	}
	msg := "all accounts unavailable (cooling/disabled)"
	if lastErr != nil {
		msg += ": " + lastErr.Error()
	}
	// 账号池满载/不可用统一 429：客户端会按 Retry-After 退避重试；
	// 503 会被当作服务故障直接失败（语义不如 429 准确）。
	w.Header().Set("Retry-After", "3")
	writeOpenAIError(w, http.StatusTooManyRequests, "no_healthy_account", msg)
	st.status = http.StatusTooManyRequests
}

// pickForModel 按模型所属区选号：region 非空走 PickForRegion（区池隔离），
// region 空（两区都有/未知/单区部署）走全池轮换（原语义）。
// model 非空时同时按模型粒度过滤：跳过该账号下该模型仍在 6004 冷却期的记录。
func (h *Handler) pickForModel(region, model string, tried map[string]bool) *auth.Auth {
	if region != "" {
		return h.cfg.Pool.PickForRegionModel(region, model, tried)
	}
	return h.cfg.Pool.PickExcludingModel(model, tried)
}

// nextDay4AMLocal 返回 now 之后最近的 04:00（本地时区），用于 6004 解析不到重置时刻时的兜底。
func nextDay4AMLocal(now time.Time) time.Time {
	today4 := time.Date(now.Year(), now.Month(), now.Day(), 4, 0, 0, 0, now.Location())
	if now.Before(today4) {
		return today4
	}
	return time.Date(now.Year(), now.Month(), now.Day()+1, 4, 0, 0, 0, now.Location())
}

// applyErrorPolicy 按错误分类对账号施加冷却/禁用/熔断策略（最终版状态机）。
// kind 是唯一权威分类（来自 upstream.Classify），此处不再按原始 status 二次判断。
// 仅在 chatCompletions 轮转循环内调用：调用方已准备好 lastErr 并打算 continue 换号。
//
// 五条路径，各司其职：
//   - ErrHardCredit → CooldownUntilTomorrow4AM：即时硬冷却到次日 04:00（等签到恢复）。
//   - ErrDailyQuota → CoolModelUntil：只封该账号下的**这一个模型**到上游给的重置时刻。
//     上游明确说 "alternatively, you can switch to the other models"，所以绝不能封整个账号，
//     否则一个模型超额会连累同账号其他所有模型（实测同一 global 账号 deepseek 耗尽时
//     glm-5.3 / kimi-k3 / step-5-preview 仍然 200）。
//   - ErrSoftRate / ErrNotFound → Cooldown(CoolSoft)：即时软冷却（429/404）。
//   - ErrSessionDead → Disable：session 死亡，永久禁用（需人工重登）。
//   - ErrServer → NoteError：喂单一连续失败计数器 fails + 累计错误 errTotal，
//     达到 breakerThreshold 触发熔断（指数退避）。
//   - 其他（default：ErrClient/ErrNone）→ 只换号不罚（防雪崩），不喂熔断。
//
// 恢复出口：CoolSoft/CoolHard 各自到期自动恢复；熔断按其指数退避截止到期；
// 成功（NoteSuccess）清 fails/熔断；签到解冻（ReenableIfCredits→reviveCoolingLocked）只清冷却，不动熔断。
func (h *Handler) applyErrorPolicy(uid string, kind upstream.ErrKind, body, model string) {
	switch kind {
	case upstream.ErrHardCredit:
		// 402 + 余额关键词即积分耗尽：同步冷却到次日 04:00（签到任务 09/21 点恢复），
		// 不需要异步核查（冗余）。立即换号。
		h.cfg.Pool.CooldownUntilTomorrow4AM(uid, "余额不足")
	case upstream.ErrDailyQuota:
		// 6004 = 该模型当日额度耗尽（不是账号级，也不是限流）。
		// 只封这一个模型到上游给的重置时刻；解析不到就退到次日 04:00。
		reset := upstream.DailyQuotaReset(body)
		if reset.IsZero() {
			reset = nextDay4AMLocal(time.Now())
		}
		if model != "" {
			h.cfg.Pool.CoolModelUntil(uid, model, reset)
		}
	case upstream.ErrSoftRate:
		h.cfg.Pool.Cooldown(uid, pool.CoolSoft, h.cfg.SoftCooldown, "429 rate limit")
	case upstream.ErrSessionDead:
		h.cfg.Pool.Disable(uid, "12153 session dead")
	case upstream.ErrBanned:
		// 11140 = 账号被上游风控限制（封号）。冷却/换模型都不会自愈，
		// 继续轮转只会把这个已受限的号反复打向上游、加重处置。立即禁用等人工处理。
		h.cfg.Pool.Disable(uid, "11140 账号被上游限制（异常行为）")
		log.Printf("chat uid=%s: BANNED by upstream (11140) — account disabled, manual action required", uid)
	case upstream.ErrNotFound:
		// 404 短冷却（软冷却），防雪崩。
		h.cfg.Pool.Cooldown(uid, pool.CoolSoft, h.cfg.SoftCooldown, "upstream 404")
	case upstream.ErrServer:
		// 5xx 上游故障：Classify 已把 ≥500 判为 ErrServer，在此喂熔断计数（不再手写 status>=500）。
		h.cfg.Pool.NoteError(uid)
	default:
		// 其余（ErrClient/ErrNone）：只换号不罚（防雪崩），不喂熔断。
	}
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func writeJSON(w http.ResponseWriter, status int, v any) {
	raw, _ := json.Marshal(v)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func writeOpenAIError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]any{
			"message": msg,
			"type":    "api_error",
			"code":    code,
		},
	})
}

// writeUpstreamClientError passes an upstream client error (the request itself is
// invalid, so retrying on another account cannot help) through to the caller.
// The raw upstream body is kept in message so the real cause (e.g.
// model_param_invalid) survives for the caller to act on.
func writeUpstreamClientError(w http.ResponseWriter, status int, body []byte) {
	msg := strings.TrimSpace(string(body))
	if msg == "" {
		msg = http.StatusText(status)
	}
	writeOpenAIError(w, status, "upstream_client_error", msg)
}
