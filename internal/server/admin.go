// admin.go /admin 状态页 + 管理 API：概览（key/账号/额度）、请求日志、手动签到、改 key、重启。
// 页面 GET /admin 无鉴权（纯静态壳）；/admin/api/* 一律走 Bearer 鉴权。
package server

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"workbuddy2api/internal/scheduler"
)

// AdminExtras admin 依赖（main.go 注入；Scheduler/ConfigPath 可为空，对应能力降级）。
type AdminExtras struct {
	Scheduler  *scheduler.Scheduler
	ConfigPath string
	StartedAt  time.Time
}

//go:embed admin.html
var adminHTML string

// adminExt 由 NewHandler 保存。
var adminExt AdminExtras

// maskKey 掩码展示：保留前 8 后 4。
func maskKey(k string) string {
	if len(k) <= 12 {
		return k
	}
	return k[:8] + "..." + k[len(k)-4:]
}

// registerAdmin 挂载 /admin 相关路由（NewHandler 内调用）。
// GET 类 API 不鉴权：服务只绑 127.0.0.1，且首次打开页面时浏览器还没有 key，
// 放开读接口才能看到状态并自动回填 key；变更类 POST 保留 Bearer 鉴权。
func (h *Handler) registerAdmin(ext AdminExtras) {
	adminExt = ext
	h.mux.HandleFunc("GET /admin", h.adminPage)
	h.mux.HandleFunc("GET /admin/api/overview", h.adminOverview)
	h.mux.HandleFunc("GET /admin/api/requests", h.adminRequests)
	h.mux.HandleFunc("GET /admin/api/stats", h.adminStats)
	h.mux.HandleFunc("POST /admin/api/checkin", h.withAuth(h.adminCheckin))
	h.mux.HandleFunc("POST /admin/api/restart", h.withAuth(h.adminRestart))
	h.mux.HandleFunc("POST /admin/api/stop", h.withAuth(h.adminStop))
	h.mux.HandleFunc("POST /admin/api/key", h.withAuth(h.adminSetKey))
	h.mux.HandleFunc("POST /admin/api/models", h.withAuth(h.adminSetModels))
	h.mux.HandleFunc("POST /admin/api/keys/create", h.withAuth(h.adminCreateKey))
	h.mux.HandleFunc("POST /admin/api/keys/update", h.withAuth(h.adminUpdateKey))
	h.mux.HandleFunc("POST /admin/api/keys/delete", h.withAuth(h.adminDeleteKey))
	h.mux.HandleFunc("GET /admin/api/concurrency", h.adminConcurrency)
	h.mux.HandleFunc("GET /admin/api/keystats", h.adminKeyStats)
}

// adminConcurrency 实时并发观测：全局在途总数、峰值、逐 key 在途与窗口用量。
func (h *Handler) adminConcurrency(w http.ResponseWriter, r *http.Request) {
	total, peak, perKey, perKeyRate := limiter.Snapshot()
	// 账号池维度：总在途 / 单账号在途 / 可用名额
	type acctView struct {
		UID      string `json:"uid"`
		Nickname string `json:"nickname"`
		Region   string `json:"region"`
		InFlight int    `json:"in_flight"`
		Healthy  bool   `json:"healthy"`
		// ModelCooling 该账号下模型级冷却（6004）：账号仍健康，只有这些模型暂不可用。
		ModelCooling map[string]string `json:"model_cooling,omitempty"`
	}
	accounts := h.cfg.Pool.List()
	views := make([]acctView, 0, len(accounts))
	for _, a := range accounts {
		// 取该账号仍在冷却中的模型及其解封时刻（本地时间 HH:MM）。
		var mc map[string]string
		if m := h.cfg.Pool.ModelCooldowns(a.UID); len(m) > 0 {
			mc = make(map[string]string, len(m))
			for model, until := range m {
				mc[model] = until.Format("01-02 15:04")
			}
		}
		views = append(views, acctView{
			UID: a.UID, Nickname: a.Nickname, Region: a.Region,
			InFlight: a.InFlight, Healthy: !a.Cooling && !a.Disabled,
			ModelCooling: mc,
		})
	}
	_, healthy, _, _, inFlightFull := h.cfg.Pool.CountsDetailed()
	writeJSON(w, http.StatusOK, map[string]any{
		"key_in_flight":    total,
		"key_peak":         peak,
		"per_key_in_flight": perKey,
		"per_key_rate":     perKeyRate,
		"accounts":         views,
		"healthy":          healthy,
		"in_flight_full":   inFlightFull,
		"server_time":      time.Now().Format("15:04:05"),
	})
}

// adminKeyStats 分 key 用量统计：今日 + 累计。
func (h *Handler) adminKeyStats(w http.ResponseWriter, r *http.Request) {
	stats.mu.Lock()
	stats.load()
	day := time.Now().Format("2006-01-02")
	type keyStatView struct {
		ID       string  `json:"id"`
		Name     string  `json:"name"`
		Enabled  bool    `json:"enabled"`
		Region   string  `json:"region"`
		TodayReq int64   `json:"today_requests"`
		TodayIn  int64   `json:"today_in_tok"`
		TodayOut int64   `json:"today_out_tok"`
		TodayErr int64   `json:"today_errors"`
		TodayCr  float64 `json:"today_credit"`
		TotalReq int64   `json:"total_requests"`
		TotalIn  int64   `json:"total_in_tok"`
		TotalOut int64   `json:"total_out_tok"`
		TotalErr int64   `json:"total_errors"`
		TotalCr  float64 `json:"total_credit"`
	}
	out := make([]keyStatView, 0, len(h.cfg.APIKeys))
	for _, k := range h.cfg.APIKeys {
		v := keyStatView{ID: k.ID, Name: k.Name, Enabled: k.Enabled, Region: k.EffectiveRegion()}
		if v.Region == "" {
			v.Region = "any"
		}
		if kt := stats.Keys[k.ID]; kt != nil {
			v.TotalReq = kt.Total.Requests
			v.TotalIn = kt.Total.InTok
			v.TotalOut = kt.Total.OutTok
			v.TotalErr = kt.Total.Errors
			v.TotalCr = kt.Total.Credit
			if kd := kt.Days[day]; kd != nil {
				v.TodayReq = kd.Requests
				v.TodayIn = kd.InTok
				v.TodayOut = kd.OutTok
				v.TodayErr = kd.Errors
				v.TodayCr = kd.Credit
			}
		}
		out = append(out, v)
	}
	stats.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"keys": out, "date": day})
}

func (h *Handler) adminPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(adminHTML))
}

// adminOverview 概览：key、账号池、健康、模型（全量+白名单）、签到状态、运行时长。
func (h *Handler) adminOverview(w http.ResponseWriter, r *http.Request) {
	total, healthy, cooling, disabled, inFlightFull := h.cfg.Pool.CountsDetailed()
	accounts := h.cfg.Pool.List()
	all := h.modelList()
	filtered := filterModels(all, parseAllowlist(h.cfg.Allowlist))
	adminAll := h.adminRegionModels() // 两区原始表（不去重），供白名单分区展示
	uptime := time.Duration(0)
	if !adminExt.StartedAt.IsZero() {
		uptime = time.Since(adminExt.StartedAt)
	}
	resp := map[string]any{
		"api_key":        h.cfg.APIKey,
		"api_keys":       h.cfg.APIKeys,
		"region_keys":    map[string]string{"cn": h.cfg.RegionKeys.CN, "global": h.cfg.RegionKeys.Global},
		"accounts":       accounts,
		"total":          total,
		"healthy":        healthy,
		"cooling":        cooling,
		"disabled":       disabled,
		"in_flight_full": inFlightFull,
		"models":         len(filtered),
		"all_models":     modelIDsWithRegion(adminAll),
		"regions":        h.regionCounts(),
		"allowlist":      h.cfg.Allowlist,
		"uptime_seconds": int64(uptime.Seconds()),
		"redis_mode":     h.cfg.RedisMode,
		"has_scheduler":  adminExt.Scheduler != nil,
		"key_defaults": map[string]any{
			"max_concurrent": h.cfg.KeyDefaultMaxConcurrent,
			"rate_per_min":   h.cfg.KeyDefaultRatePerMin,
		},
	}
	if adminExt.Scheduler != nil {
		rep, next := adminExt.Scheduler.CheckinSnapshot()
		resp["checkin"] = rep
		resp["checkin_done"] = rep.CheckedInToday()
		resp["checkin_next"] = next.Format("01-02 15:04")
	}
	writeJSON(w, http.StatusOK, resp)
}

// modelIDs 提取模型 id 列表（供页面勾选白名单）。
func modelIDs(list []map[string]any) []string {
	out := make([]string, 0, len(list))
	for _, m := range list {
		if id, ok := m["id"].(string); ok {
			out = append(out, id)
		}
	}
	return out
}

// modelIDsWithRegion 提取 {id, region} 对象列表（供页面勾选白名单时标注所属区）。
// 跨区同名模型不去重：两区各出一条（与官方客户端目录一致），白名单按 id 共享开关。
func modelIDsWithRegion(list []map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, m := range list {
		id, ok := m["id"].(string)
		if !ok {
			continue
		}
		out = append(out, map[string]any{"id": id, "region": m["region"]})
	}
	return out
}

// regionCounts 双区健康计数（供 admin 概览卡片）。
func (h *Handler) regionCounts() map[string]map[string]int {
	out := map[string]map[string]int{}
	for _, rg := range []string{"cn", "global"} {
		total, healthy := h.cfg.Pool.CountsByRegion(rg)
		out[rg] = map[string]int{"total": total, "healthy": healthy}
	}
	return out
}

// adminRequests 请求日志：?limit=N（默认 20，上限 500）。
func (h *Handler) adminRequests(w http.ResponseWriter, r *http.Request) {
	limit := 20
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= reqlogCapacity {
			limit = n
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"requests": recentRequests(limit)})
}

// adminCheckin 立即执行一轮签到 + 余额刷新 + 解冻。
// 同步执行（此前为 fire-and-forget + 前端 4s 轮询）：响应返回时签到已完成，
// 前端拿到结果即可即时把按钮置为「今日已签到」，实时性从"秒级轮询发现"提为"完成即知"。
// 上游调用最坏数秒，本机管理接口可接受。
func (h *Handler) adminCheckin(w http.ResponseWriter, r *http.Request) {
	if adminExt.Scheduler == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]any{"ok": false, "msg": "scheduler unavailable"})
		return
	}
	adminExt.Scheduler.RunCheckinNow()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "msg": "checkin done"})
}

// adminRestart 延迟退出，看门狗 3s 内自动拉起。
func (h *Handler) adminRestart(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "msg": "restarting (watchdog will respawn)"})
	go func() {
		time.Sleep(300 * time.Millisecond)
		os.Exit(0)
	}()
}

// adminStop 停止服务：执行 stop-helper.ps1（杀 watchdog 与自身进程）。
// 与重启不同：停止后不会自动拉起，需手动运行 start-workbuddy.cmd。
// 脚本路径默认相对 cwd，可用 WB2A_STOP_SCRIPT 覆盖。
func (h *Handler) adminStop(w http.ResponseWriter, r *http.Request) {
	script := os.Getenv("WB2A_STOP_SCRIPT")
	if script == "" {
		script = "stop-helper.ps1"
	}
	if _, err := os.Stat(script); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "msg": "stop script not found: " + script})
		return
	}
	// 延迟启动脚本，确保响应先回到浏览器；脚本随后杀掉 watchdog 与本进程。
	go func() {
		time.Sleep(500 * time.Millisecond)
		cmd := exec.Command("powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", script)
		_ = cmd.Start()
	}()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "msg": "stopping via " + script + " (restart with start-workbuddy.cmd)"})
}

// adminSetKey 修改 config.json 的 api_key（JSON 逐字段回写，保留其他配置）。
func (h *Handler) adminSetKey(w http.ResponseWriter, r *http.Request) {
	if adminExt.ConfigPath == "" {
		writeJSON(w, http.StatusNotImplemented, map[string]any{"ok": false, "msg": "config path unavailable"})
		return
	}
	var req struct {
		APIKey string `json:"api_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.APIKey == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "msg": "api_key required"})
		return
	}
	if err := writeConfigField(adminExt.ConfigPath, "api_key", req.APIKey); err != "" {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "msg": err})
		return
	}
	h.cfg.APIKey = req.APIKey // 内存同步生效；新 key 立即可用
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "msg": "api_key updated (live)"})
}

// adminSetModels 修改模型白名单；空数组 = 全部放行。
func (h *Handler) adminSetModels(w http.ResponseWriter, r *http.Request) {
	if adminExt.ConfigPath == "" {
		writeJSON(w, http.StatusNotImplemented, map[string]any{"ok": false, "msg": "config path unavailable"})
		return
	}
	var req struct {
		Allowlist []string `json:"allowlist"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "msg": "allowlist required"})
		return
	}
	// 去空格去空项
	clean := make([]string, 0, len(req.Allowlist))
	for _, m := range req.Allowlist {
		if m = strings.TrimSpace(m); m != "" {
			clean = append(clean, m)
		}
	}
	if err := writeConfigField(adminExt.ConfigPath, "model_allowlist", clean); err != "" {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "msg": err})
		return
	}
	h.cfg.Allowlist = clean // 即时生效：/v1/models 过滤 + chat 403 门禁
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "msg": "allowlist updated (live)", "count": len(clean)})
}

// adminCreateKey 新建附加 API key：随机生成，写 config.json + 内存即时生效。
// 支持名称、区域、模型子集、并发、RPM、到期时间、备注。
func (h *Handler) adminCreateKey(w http.ResponseWriter, r *http.Request) {
	if adminExt.ConfigPath == "" {
		writeJSON(w, http.StatusNotImplemented, map[string]any{"ok": false, "msg": "config path unavailable"})
		return
	}
	var req struct {
		Name          string   `json:"name"`
		Region        string   `json:"region"`
		Models        []string `json:"models"`
		MaxConcurrent *int     `json:"max_concurrent"`
		RatePerMin    *int     `json:"rate_per_min"`
		ExpiresAt     string   `json:"expires_at"`
		Note          string   `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "msg": "body required"})
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		req.Name = "未命名"
	}
	entry, err := newAPIKeyEntry(req.Name)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "msg": err.Error()})
		return
	}
	entry.Region = normalizeRegion(req.Region)
	entry.Models = cleanModels(req.Models)
	entry.MaxConcurrent = req.MaxConcurrent
	entry.RatePerMin = req.RatePerMin
	entry.Note = strings.TrimSpace(req.Note)
	if v, msg := validateExpiresAt(req.ExpiresAt); msg != "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "msg": msg})
		return
	} else {
		entry.ExpiresAt = v
	}

	list := make([]APIKeyEntry, 0, len(h.cfg.APIKeys)+1)
	list = append(list, h.cfg.APIKeys...)
	list = append(list, entry)
	if err := writeConfigField(adminExt.ConfigPath, "api_keys", list); err != "" {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "msg": err})
		return
	}
	h.cfg.APIKeys = list
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "key": entry})
}

// normalizeRegion 归一化区域：cn / global / ""（any）。
func normalizeRegion(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "cn" || s == "global" {
		return s
	}
	return ""
}

// cleanModels 去空格、去空项、去重。
func cleanModels(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, m := range in {
		m = strings.TrimSpace(m)
		if m == "" || seen[m] {
			continue
		}
		seen[m] = true
		out = append(out, m)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// validateExpiresAt 校验到期时间格式；返回归一化值与错误说明（msg 非空即失败）。
func validateExpiresAt(s string) (string, string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", ""
	}
	if _, err := time.ParseInLocation(TimeLayout, s, time.Local); err != nil {
		return "", "expires_at must be in format 2006-01-02 15:04"
	}
	return s, ""
}

// adminUpdateKey 更新附加 API key：可改名称、启用状态、区域、模型、并发、RPM、到期、备注。
// 主 key 与分区 key 不在列表内，不受影响。
func (h *Handler) adminUpdateKey(w http.ResponseWriter, r *http.Request) {
	if adminExt.ConfigPath == "" {
		writeJSON(w, http.StatusNotImplemented, map[string]any{"ok": false, "msg": "config path unavailable"})
		return
	}
	var req struct {
		ID            string   `json:"id"`
		Name          *string  `json:"name"`
		Enabled       *bool    `json:"enabled"`
		Region        *string  `json:"region"`
		Models        []string `json:"models"`
		ModelsSet     bool     `json:"models_set"`
		MaxConcurrent *int     `json:"max_concurrent"`
		RatePerMin    *int     `json:"rate_per_min"`
		ExpiresAt     *string  `json:"expires_at"`
		Note          *string  `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "msg": "id required"})
		return
	}
	list := make([]APIKeyEntry, len(h.cfg.APIKeys))
	copy(list, h.cfg.APIKeys)
	idx := -1
	for i := range list {
		if list[i].ID == req.ID {
			idx = i
			break
		}
	}
	if idx < 0 {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "msg": "key id not found"})
		return
	}
	e := &list[idx]
	if req.Name != nil {
		if n := strings.TrimSpace(*req.Name); n != "" {
			e.Name = n
		}
	}
	if req.Enabled != nil {
		e.Enabled = *req.Enabled
	}
	if req.Region != nil {
		e.Region = normalizeRegion(*req.Region)
	}
	if req.ModelsSet {
		e.Models = cleanModels(req.Models)
	}
	if req.MaxConcurrent != nil {
		e.MaxConcurrent = req.MaxConcurrent
	}
	if req.RatePerMin != nil {
		e.RatePerMin = req.RatePerMin
	}
	if req.ExpiresAt != nil {
		v, msg := validateExpiresAt(*req.ExpiresAt)
		if msg != "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "msg": msg})
			return
		}
		e.ExpiresAt = v
	}
	if req.Note != nil {
		e.Note = strings.TrimSpace(*req.Note)
	}
	if err := writeConfigField(adminExt.ConfigPath, "api_keys", list); err != "" {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "msg": err})
		return
	}
	h.cfg.APIKeys = list
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "msg": "key updated (live)"})
}

// adminDeleteKey 删除附加 API key，即时失效。
func (h *Handler) adminDeleteKey(w http.ResponseWriter, r *http.Request) {
	if adminExt.ConfigPath == "" {
		writeJSON(w, http.StatusNotImplemented, map[string]any{"ok": false, "msg": "config path unavailable"})
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "msg": "id required"})
		return
	}
	list := make([]APIKeyEntry, 0, len(h.cfg.APIKeys))
	removed := false
	for _, k := range h.cfg.APIKeys {
		if k.ID == req.ID {
			removed = true
			continue
		}
		list = append(list, k)
	}
	if !removed {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "msg": "key id not found"})
		return
	}
	if err := writeConfigField(adminExt.ConfigPath, "api_keys", list); err != "" {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "msg": err})
		return
	}
	h.cfg.APIKeys = list
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "msg": "key deleted (live)"})
}

// writeConfigField 读 config.json → 更新单字段 → 原样回写（保留其他字段）。返回 "" 成功。
func writeConfigField(path, field string, value any) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "read config: " + err.Error()
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return "parse config: " + err.Error()
	}
	m[field] = value
	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return "marshal config"
	}
	if err := os.WriteFile(path, out, 0o600); err != nil {
		return "write config: " + err.Error()
	}
	return ""
}
