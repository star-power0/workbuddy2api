// Package upstream 封装对 CodeBuddy 上游（chat / billing / auth）的全部 HTTP 调用，
// 以及错误分类（驱动 pool 冷却状态机）。
package upstream

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"workbuddy2api/internal/auth"
	"workbuddy2api/internal/session"
)

// ErrKind 错误分类，pool 据此决定冷却时长。
type ErrKind int

const (
	ErrNone        ErrKind = iota // 成功
	ErrHardCredit                 // 余额不足（402 或 body 关键词）→ 长冷却
	ErrSoftRate                   // 429 软限流 → 短冷却
	ErrSessionDead                // 401 + 12153 offline session 失效 → 禁用
	ErrNotFound                   // 404 上游偶发 → 短冷却，不累计错误计数（防雪崩）
	ErrServer                     // 5xx 上游故障
	ErrClient                     // 其他 4xx / 业务错误
	ErrDailyQuota                 // 6004 当日额度耗尽 → 冷却到上游给出的重置时刻
	ErrBanned                     // 11140 账号被上游风控限制 → 立即禁用，不再拿它轮转
)

func (k ErrKind) String() string {
	switch k {
	case ErrHardCredit:
		return "hard_credit"
	case ErrSoftRate:
		return "soft_rate"
	case ErrSessionDead:
		return "session_dead"
	case ErrNotFound:
		return "not_found"
	case ErrServer:
		return "server"
	case ErrClient:
		return "client"
	case ErrDailyQuota:
		return "daily_quota"
	case ErrBanned:
		return "banned"
	default:
		return "none"
	}
}

// Error 带分类的上游错误。
type Error struct {
	Kind   ErrKind
	Status int
	Msg    string
}

func (e *Error) Error() string {
	return fmt.Sprintf("upstream %s (http %d): %s", e.Kind, e.Status, e.Msg)
}

// hardMarkers 余额不足关键词（小写比较 + 中文原文比较双通道）。
var hardMarkers = []string{
	"insufficient credit", "no credit", "credit exhausted", "out of credit",
	"quota exceeded", "quota exhaust", "payment required", "credit not enough",
	"not enough credit",
	"积分不足", "额度不足", "余额不足", "积分用完", "额度用尽", "没有积分",
}

var sessionDeadMarkers = []string{"Offline user session not found", "12153"}

// bannedMarkers 账号被上游风控限制（code 11140）：
//
//	{"code":11140,"msg":"request illegal",
//	 "displayMsg":{"zh":"账号存在异常行为，已被限制使用"},
//	 "displayTips":{"zh":"系统检测到该账号存在异常使用行为，如需申诉请提交反馈"}}
//
// 这是「封号」而非限流：重试或换模型都不会自愈，继续拿它轮转只会把一个已受限的号
// 反复打向上游（加重处置）。命中即永久禁用，等人工处理后重新登录。
var bannedMarkers = []string{
	"account has been restricted",
	"has been restricted due to unusual activity",
	"due to unusual activity",
	"appeal this restriction",
	"账号存在异常行为",
	"帳號存在異常行為",
	"11140",
}

// dailyQuotaMarkers 当日额度耗尽（code 6004）：不是限流，要冷却到上游给出的重置时刻。
//
// 上游同一语义有两套文案，中文这套此前漏判（2026-10-21 空跑实测）：
//
//	EN: usage exceeds frequency limit, ... your usage will reset at 2026-10-18 21:33:33 UTC+8,
//	    alternatively, you can switch to the other models to continue using it.
//	ZH: 您的使用量已超出频率限制，将在 2026-10-21 23:45:28 UTC+8 重置，
//	    您也可以切换其他模型继续使用。
//
// 只按 "reset at" 匹配会让中文 6004 掉到 429 分支、只冷却 60 秒，
// 随后整段时间反复打这个已耗尽的模型（v19.1 修过同一类问题的英文形态）。
var dailyQuotaMarkers = []string{
	"your usage will reset at", "usage will reset at",
	"当日额度", "今日额度已用完",
	"切换其他模型继续使用", "使用量已超出频率限制",
}

// DailyQuotaReset 从 6004 响应体中解析上游给出的重置时间。
// 上游文案两种形态（时区均为 UTC+8）：
//
//	EN: "... your usage will reset at 2026-10-18 21:33:00 ..."
//	ZH: "... 将在 2026-10-21 23:45:28 UTC+8 重置 ..."
//
// 解析失败返回零值，由调用方回退到次日 04:00。
func DailyQuotaReset(body string) time.Time {
	layouts := []string{
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
		"2006/01/02 15:04:05",
		"2006-01-02T15:04:05",
	}
	loc := time.FixedZone("UTC+8", 8*3600)
	parse := func(s string) time.Time {
		s = strings.TrimSpace(s)
		for _, l := range layouts {
			if t, err := time.ParseInLocation(l, s, loc); err == nil {
				return t
			}
		}
		return time.Time{}
	}
	// 英文形态：取 "reset at" 之后的串（与历史行为一致）。
	if idx := strings.Index(strings.ToLower(body), "reset at"); idx >= 0 {
		rest := strings.TrimLeft(strings.TrimSpace(body[idx+len("reset at"):]), " :：")
		if len(rest) > 19 {
			rest = rest[:19]
		}
		if t := parse(rest); !t.IsZero() {
			return t
		}
	}
	// 中文形态及任何其它排布：直接扫正文里第一个日期时间串。
	if m := dateTimeRe.FindString(body); m != "" {
		return parse(strings.Replace(m, "T", " ", 1))
	}
	return time.Time{}
}

// dateTimeRe 匹配响应体里的日期时间串（含 T 分隔形态）。
var dateTimeRe = regexp.MustCompile(`\d{4}-\d{2}-\d{2}[ T]\d{2}:\d{2}(?::\d{2})?`)

// jsonSpaceReplacer 剥掉 JSON 里的空白，用于容错匹配 "code": 6004 这类带空格的写法。
var jsonSpaceReplacer = strings.NewReplacer(" ", "", "\t", "", "\n", "", "\r", "")

// hasBizCode 判断响应体是否携带指定业务 code（与文案无关）。
func hasBizCode(body string, code int) bool {
	return strings.Contains(jsonSpaceReplacer.Replace(body), fmt.Sprintf(`"code":%d`, code))
}

// Classify 按 HTTP 状态码 + body 判定错误类别。
func Classify(status int, body string) ErrKind {
	if status == http.StatusPaymentRequired {
		return ErrHardCredit
	}
	lower := strings.ToLower(body)
	for _, m := range hardMarkers {
		if strings.Contains(lower, strings.ToLower(m)) || strings.Contains(body, m) {
			return ErrHardCredit
		}
	}
	for _, m := range sessionDeadMarkers {
		if strings.Contains(body, m) {
			return ErrSessionDead
		}
	}
	// 封号（11140）优先于一切冷却类判定：已受限的账号再多冷却都不会恢复。
	// 业务 code 比文案可靠（文案中英交替、措辞会改，code 不会）。
	// 2026-10-21 实测：中文 6004 文案不含任何既有 marker，只按文案会掉到 429 分支。
	if hasBizCode(body, 11140) {
		return ErrBanned
	}
	if hasBizCode(body, 6004) {
		return ErrDailyQuota
	}
	for _, m := range bannedMarkers {
		if strings.Contains(lower, strings.ToLower(m)) || strings.Contains(body, m) {
			return ErrBanned
		}
	}
	// 当日额度耗尽（6004）优先于 429：它需要冷却到上游给的重置时刻，而不是固定短冷却。
	for _, m := range dailyQuotaMarkers {
		if strings.Contains(lower, strings.ToLower(m)) || strings.Contains(body, m) {
			return ErrDailyQuota
		}
	}
	if status == http.StatusTooManyRequests {
		return ErrSoftRate
	}
	if status == http.StatusNotFound {
		return ErrNotFound
	}
	if status >= 500 {
		return ErrServer
	}
	if status >= 400 {
		return ErrClient
	}
	// HTTP 200 但业务 code 非 0 且含余额关键词的情况已被上面 hardMarkers 捕获。
	return ErrNone
}

// apiEnvelope 上游统一信封。
type apiEnvelope struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

// Client 上游 HTTP 客户端。Base 字段可覆盖便于测试。
type Client struct {
	HTTP *http.Client

	// effortsMu/efforts 缓存各模型 supportedEfforts（FetchModels 刷新），供请求体 effort 降级。
	effortsMu sync.RWMutex
	efforts   map[string][]string

	// SanitizeFingerprints 出站请求体黑名单指纹脱敏开关（默认 true；false 完全还原）。
	SanitizeFingerprints bool

	ChatBaseCN      string
	BillingBaseCN   string
	ChatBaseGlobal  string
	BillingBaseGlob string
}

// New 生产默认值。配置连接池减少 TLS 握手。
func New() *Client {
	tr := &http.Transport{
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 20,
		IdleConnTimeout:     90 * time.Second,
	}
	return &Client{
		HTTP:                 &http.Client{Timeout: 120 * time.Second, Transport: tr},
		SanitizeFingerprints: true,
		ChatBaseCN:           "https://copilot.tencent.com",
		BillingBaseCN:        "https://www.codebuddy.cn",
		// 全球区 chat 走 workbuddy.ai 自身域名（实测：intl token 打 copilot 一律 401 APISIX 层拒绝，
		// 打 workbuddy.ai/v2/chat/completions 正常出流）。参考实现的"同后端"口径不成立，以实测为准。
		ChatBaseGlobal:  "https://www.workbuddy.ai",
		BillingBaseGlob: "https://www.workbuddy.ai",
	}
}

func (c *Client) chatBase(a *auth.Auth) string {
	if a != nil && a.Region() == "global" {
		return c.ChatBaseGlobal
	}
	return c.ChatBaseCN
}

// prepareBody 组装出站请求体（脱敏开关由 Client.SanitizeFingerprints 控制）。
func (c *Client) prepareBody(body []byte) []byte {
	return PrepareBodyOptWithEfforts(body, c.SanitizeFingerprints, c.effortsSnapshot())
}

// effortsSnapshot 返回 effort 能力缓存副本；nil 表示未知（透传不降级）。
func (c *Client) effortsSnapshot() map[string][]string {
	c.effortsMu.RLock()
	defer c.effortsMu.RUnlock()
	if len(c.efforts) == 0 {
		return nil
	}
	cp := make(map[string][]string, len(c.efforts))
	for k, v := range c.efforts {
		cp[k] = v
	}
	return cp
}

func (c *Client) billingBase(a *auth.Auth) string {
	if a != nil && a.Region() == "global" {
		return c.BillingBaseGlob
	}
	return c.BillingBaseCN
}

// doJSON 发请求并解信封；HTTP 非 2xx 或业务 code != 0 时返回带 body 片段的 *Error。
func (c *Client) doJSON(req *http.Request) (json.RawMessage, error) {
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		kind := Classify(resp.StatusCode, string(raw))
		return nil, &Error{Kind: kind, Status: resp.StatusCode, Msg: truncate(string(raw), 200)}
	}
	var env apiEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("parse failed: %w (body: %s)", err, truncate(string(raw), 120))
	}
	if env.Code != 0 {
		kind := Classify(resp.StatusCode, env.Msg)
		if kind == ErrNone {
			kind = ErrClient
		}
		return nil, &Error{Kind: kind, Status: resp.StatusCode, Msg: fmt.Sprintf("code=%d msg=%s", env.Code, truncate(env.Msg, 160))}
	}
	return env.Data, nil
}

// RefreshToken 刷新 access token；成功时更新 a 的字段（缺省值保留旧值），
// 调用方负责 SaveAtomic。全程持 a 锁，防止并发 SaveAtomic 读半更新 token。
func (c *Client) RefreshToken(a *auth.Auth) error {
	a.Lock()
	defer a.Unlock()
	if strings.TrimSpace(a.RefreshToken) == "" {
		return fmt.Errorf("no refreshToken")
	}
	url := c.chatBase(a) + "/v2/plugin/auth/token/refresh"
	req, err := http.NewRequest(http.MethodPost, url, nil)
	if err != nil {
		return err
	}
	RefreshHeaders(req, a)
	data, err := c.doJSON(req)
	if err != nil {
		return err
	}
	var tok struct {
		AccessToken  string `json:"accessToken"`
		RefreshToken string `json:"refreshToken"`
		ExpiresIn    int64  `json:"expiresIn"`
		Domain       string `json:"domain"`
	}
	if err := json.Unmarshal(data, &tok); err != nil || tok.AccessToken == "" {
		return fmt.Errorf("refresh_failed: no accessToken in response — re-login required")
	}
	a.AccessToken = tok.AccessToken
	if tok.RefreshToken != "" {
		a.RefreshToken = tok.RefreshToken
	}
	if tok.Domain != "" {
		a.Domain = tok.Domain
	}
	// preserveExpiry：响应缺 expiresIn 时保留旧过期时间，避免刷新风暴。
	if tok.ExpiresIn > 0 {
		a.ExpiresAt = time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second).Unix()
	}
	return nil
}

// ChatStream 发 chat 请求并返回原始 SSE body 流（调用方负责 Close）。
// 非 2xx 时 rc 为 nil、body 为上游响应体（供调用方 Classify(status, string(body))）、err 为 nil；
// 只有传输层失败才返回 err。
func (c *Client) ChatStream(a *auth.Auth, body []byte) (rc io.ReadCloser, status int, respBody []byte, err error) {
	// 国际站强制首条消息为 system（上游 code=11128 "first message is not system prompt"）：
	// 客户端首条非 system 时网关自动补一条兜底，客户端零改造。
	if a.Region() == "global" {
		body = ensureLeadingSystem(body)
	}
	url := c.chatBase(a) + "/v2/chat/completions"
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(c.prepareBody(body)))
	if err != nil {
		return nil, 0, nil, err
	}
	ChatHeaders(req, a)
	// 会话头族（2026-10-19 Intl 网关 11128 渠道校验修复）：conversationID 取
	// body 会话键（metadata.conversation_id / conversation_id），空则头内回落。
	InjectConversationHeaders(req, session.ExtractKey(body))
	resp, err := c.HTTP.Do(req)
	if err != nil {
		log.Printf("chat_stream uid=%s: transport error: %v", a.UID, err)
		return nil, 0, nil, err
	}
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		kind := Classify(resp.StatusCode, string(raw))
		log.Printf("chat_stream uid=%s: upstream %d %s body=%s",
			a.UID, resp.StatusCode, kind, truncate(string(raw), 200))
		return nil, resp.StatusCode, raw, nil
	}
	return resp.Body, resp.StatusCode, nil, nil
}

// ModelInfo 动态模型信息（含 maxInputTokens/maxOutputTokens）。
type ModelInfo struct {
	ID            string
	Name          string
	ContextWindow int64    // = maxInputTokens
	MaxTokens     int64    // = maxOutputTokens
	Efforts       []string // reasoning.supportedEfforts（空=未知/固定档）
	Region        string   // 条目来源区（"cn"/"global"），由 server 层标注；零值=未标注
}

// FetchModels 调上游动态模型接口。
// 字段名与上游实际返回对齐：maxInputTokens（非 contextWindow）、maxOutputTokens（非 maxTokens）。
// 端点按区分支：国内 /console/enterprises/personal/models（含 supportedEfforts，供 effort 降级）；
// 国际站该端点不存在（APISIX 500），走 /v3/config。
// 国际站 /v3/config 按 UA 返回不同目录：WorkBuddy/5.5.2 桌面客户端视角（21 个，与官方客户端
// 模型下拉一致，含 gpt-6-astra / hy4-preview-f / hy3 免费标）；CLI UA 返回 35 个 CLI 视角。
// 取桌面视角（与维护者在官方客户端看到的模型一致），需 x-client-platform: workbuddy。
func (c *Client) FetchModels(a *auth.Auth) ([]ModelInfo, error) {
	url := c.chatBase(a) + "/console/enterprises/personal/models"
	ua := UserAgentFor(a)
	if a != nil && a.Region() == "global" {
		url = c.BillingBaseGlob + "/v3/config"
		// 国际站 /v3/config 按 UA 返回不同目录：保留 5.5.2 桌面视角（21 个模型，
		// 与官方客户端下拉一致）；换成新版 UA 会切到另一套目录，故沿用原值。
		ua = "WorkBuddy/5.5.2"
	}
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+a.AccessToken)
	req.Header.Set("Accept", "application/json")
	if a != nil && a.Region() == "global" {
		req.Header.Set("X-Client-Platform", "workbuddy")
	}
	origin := originRefererFor(a)
	req.Header.Set("Origin", origin)
	req.Header.Set("Referer", origin+"/")
	req.Header.Set("User-Agent", ua)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("models api status %d: %s", resp.StatusCode, truncate(string(raw), 120))
	}
	var env struct {
		Code int `json:"code"`
		Data struct {
			Models []struct {
				ID              string `json:"id"`
				Name            string `json:"name"`
				MaxInputTokens  int64  `json:"maxInputTokens"`
				MaxOutputTokens int64  `json:"maxOutputTokens"`
				Disabled        bool   `json:"disabled"`
				Reasoning       struct {
					Effort           string   `json:"effort"`
					SupportedEfforts []string `json:"supportedEfforts"`
				} `json:"reasoning"`
			} `json:"models"`
			Agents []struct {
				Name   string   `json:"name"`
				Models []string `json:"models"`
			} `json:"agents"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("models parse: %w", err)
	}
	if env.Code != 0 {
		return nil, fmt.Errorf("models api code=%d", env.Code)
	}
	var cliIDs []string
	for _, ag := range env.Data.Agents {
		if ag.Name == "cli" {
			cliIDs = ag.Models
			break
		}
	}
	if len(cliIDs) == 0 {
		return nil, fmt.Errorf("no cli agent models found")
	}
	dynMap := make(map[string]struct {
		ID              string
		Name            string
		MaxInputTokens  int64
		MaxOutputTokens int64
		Disabled        bool
		Efforts         []string
	}, len(env.Data.Models))
	for _, m := range env.Data.Models {
		dynMap[m.ID] = struct {
			ID              string
			Name            string
			MaxInputTokens  int64
			MaxOutputTokens int64
			Disabled        bool
			Efforts         []string
		}{m.ID, m.Name, m.MaxInputTokens, m.MaxOutputTokens, m.Disabled, m.Reasoning.SupportedEfforts}
	}
	out := make([]ModelInfo, 0, len(cliIDs))
	for _, id := range cliIDs {
		m, ok := dynMap[id]
		if !ok || m.Disabled {
			continue
		}
		out = append(out, ModelInfo{
			ID:            m.ID,
			Name:          m.Name,
			ContextWindow: m.MaxInputTokens,
			MaxTokens:     m.MaxOutputTokens,
			Efforts:       m.Efforts,
		})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("models api returned empty list")
	}
	// 刷新 effort 能力缓存（供请求体降级；无 supportedEfforts 的模型不入缓存）。
	cache := make(map[string][]string, len(out))
	for _, mi := range out {
		if len(mi.Efforts) > 0 {
			cache[mi.ID] = mi.Efforts
		}
	}
	c.effortsMu.Lock()
	c.efforts = cache
	c.effortsMu.Unlock()
	return out, nil
}

// UserResource 查询账号当前可花费积分余额（所有套餐 CycleCapacity 聚合，负值钳 0）。
func (c *Client) UserResource(a *auth.Auth) (remain int64, err error) {
	url := c.billingBase(a) + "/v2/billing/meter/get-user-resource"
	now := time.Now()
	body := map[string]any{
		"PageNumber":               1,
		"PageSize":                 100,
		"ProductCode":              "p_tcaca",
		"Status":                   []int{0, 3},
		"PackageEndTimeRangeBegin": now.Format("2006-01-02 15:04:05"),
		"PackageEndTimeRangeEnd":   now.Add(365 * 101 * 24 * time.Hour).Format("2006-01-02 15:04:05"),
	}
	raw, _ := json.Marshal(body)
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return 0, err
	}
	BillingHeaders(req, a)
	data, err := c.doJSON(req)
	if err != nil {
		return 0, err
	}
	var resp struct {
		Response struct {
			Data struct {
				Accounts []struct {
					PackageName         string `json:"PackageName"`
					CapacitySize        int64  `json:"CapacitySize"`
					CapacityRemain      int64  `json:"CapacityRemain"`
					CapacityUsed        int64  `json:"CapacityUsed"`
					CycleCapacitySize   int64  `json:"CycleCapacitySize"`
					CycleCapacityRemain int64  `json:"CycleCapacityRemain"`
					CycleCapacityUsed   int64  `json:"CycleCapacityUsed"`
				} `json:"Accounts"`
			} `json:"Data"`
		} `json:"Response"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return 0, fmt.Errorf("resource parse: %w", err)
	}
	for _, acct := range resp.Response.Data.Accounts {
		var r int64
		switch {
		case acct.CycleCapacitySize > 0:
			r = acct.CycleCapacityRemain
		case acct.CycleCapacityRemain > 0 || acct.CycleCapacityUsed > 0:
			r = acct.CycleCapacityRemain
		default:
			r = acct.CapacityRemain
		}
		if r < 0 {
			r = 0
		}
		remain += r
	}
	return remain, nil
}

// DailyCheckin 执行每日签到。已签到（业务 code 非 0）也返回错误，调用方按 msg 区分。
func (c *Client) DailyCheckin(a *auth.Auth) error {
	url := c.billingBase(a) + "/v2/billing/meter/daily-checkin"
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader([]byte("{}")))
	if err != nil {
		return err
	}
	BillingHeaders(req, a)
	_, err = c.doJSON(req)
	return err
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n]
	}
	return s
}

// defaultSystemPrompt 国际站兜底 system（客户端未携带时注入）。
const defaultSystemPrompt = "You are a helpful assistant."

// ensureLeadingSystem 国际站 chat 强制首条消息为 system（上游 code=11128）。
// 首条非 system（user/developer/assistant 等）或缺/空 messages 时自动补一条 system 兜底；
// 已是 system 或 body 非 JSON 等异常形态一律原样返回（交由上游报真实错误）。
func ensureLeadingSystem(body []byte) []byte {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(body, &obj); err != nil {
		return body
	}
	sysMsg, _ := json.Marshal(map[string]string{"role": "system", "content": defaultSystemPrompt})
	raw, ok := obj["messages"]
	if !ok {
		obj["messages"] = json.RawMessage("[" + string(sysMsg) + "]")
	} else {
		var msgs []json.RawMessage
		if uerr := json.Unmarshal(raw, &msgs); uerr != nil || len(msgs) == 0 {
			obj["messages"] = json.RawMessage("[" + string(sysMsg) + "]")
		} else {
			var first struct {
				Role string `json:"role"`
			}
			if err := json.Unmarshal(msgs[0], &first); err != nil || strings.EqualFold(strings.TrimSpace(first.Role), "system") {
				return body // 已是 system（或首条结构异常），原样透传
			}
			msgs = append([]json.RawMessage{sysMsg}, msgs...)
			out, err := json.Marshal(msgs)
			if err != nil {
				return body
			}
			obj["messages"] = out
		}
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return body
	}
	return out
}
