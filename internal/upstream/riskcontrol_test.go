// riskcontrol_test.go 2026-10 风控升级相关回归：
// 双区身份版本、会话头族血缘、system 品牌词中性化、11140 封号识别。
package upstream

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"workbuddy2api/internal/auth"
)

// ── ① 出站身份版本 ───────────────────────────────────────────

func TestUserAgentsRegionSpecific(t *testing.T) {
	SetUserAgents("", "")
	defer SetUserAgents("", "") // 用例间互不污染

	cn, global := ActiveUserAgents()
	if cn != DefaultUserAgentCN || global != DefaultUserAgentGlobal {
		t.Fatalf("空白配置应回落默认：cn=%q global=%q", cn, global)
	}
	if cn == global {
		t.Error("国内与国际区必须用各自官方版本号，不能共用一条 UA")
	}
	// 三段式必须保留（旧版单段 UA 已被上游逐字拉黑）。
	if strings.Count(cn, " ") != 2 || !strings.Contains(cn, "CLI/") {
		t.Errorf("UA 不是三段式：%q", cn)
	}

	if got := UserAgentFor(&auth.Auth{Domain: "www.codebuddy.cn"}); got != cn {
		t.Errorf("CN 账号 UA=%q want %q", got, cn)
	}
	if got := UserAgentFor(&auth.Auth{Domain: "www.workbuddy.ai"}); got != global {
		t.Errorf("INTL 账号 UA=%q want %q", got, global)
	}

	// 配置覆盖生效，空串回落默认。
	SetUserAgents("UA/9.9.9 CLI/9.9.9", "")
	if got := UserAgentFor(nil); !strings.Contains(got, "9.9.9") {
		t.Errorf("配置覆盖未生效：%q", got)
	}
	if _, g := ActiveUserAgents(); g != DefaultUserAgentGlobal {
		t.Errorf("global 空值应回落默认，得到 %q", g)
	}
}

func TestCommonHeadersCarryRegionUA(t *testing.T) {
	SetUserAgents("", "")
	defer SetUserAgents("", "")

	req, _ := http.NewRequest(http.MethodPost, "https://example.com/v2/chat/completions", nil)
	CommonHeaders(req, &auth.Auth{Domain: "www.workbuddy.ai"})
	if got := req.Header.Get("User-Agent"); got != DefaultUserAgentGlobal {
		t.Errorf("INTL User-Agent=%q want %q", got, DefaultUserAgentGlobal)
	}
	if got := req.Header.Get("Origin"); got != originRefererGlobal {
		t.Errorf("INTL Origin=%q", got)
	}
}

// ── ② 会话头族血缘 ───────────────────────────────────────────

func TestConversationTurnIDStableWithinConversation(t *testing.T) {
	resetTurns()
	now := time.Now()

	a1 := turns.turnID("conv-A", now)
	a2 := turns.turnID("conv-A", now)
	if a1 != a2 {
		t.Errorf("同一会话同一轮必须复用同一个轮级 ID：%q vs %q", a1, a2)
	}
	if b := turns.turnID("conv-B", now); b == a1 {
		t.Error("不同会话不能共用轮级 ID")
	}

	// 超过 turnMaxUses 跳视为新一轮：轮级 ID 必须换新（模拟"下一轮对话"）。
	var last string
	for i := 0; i < turnMaxUses; i++ {
		last = turns.turnID("conv-C", now)
	}
	if again := turns.turnID("conv-C", now); again == last {
		t.Error("超过单轮请求上限后应生成新的轮级 ID")
	}

	// 超时后同样换新。
	old := turns.turnID("conv-D", now)
	if later := turns.turnID("conv-D", now.Add(turnTTL+time.Minute)); later == old {
		t.Error("轮级 ID 过期后应换新")
	}
}

func TestInjectConversationHeadersBloodLine(t *testing.T) {
	resetTurns()
	a := &auth.Auth{AccessToken: "at", UID: "u1"}

	read := func() http.Header {
		req, _ := http.NewRequest(http.MethodPost, "https://example.com/v2/chat/completions", nil)
		ChatHeaders(req, a)
		InjectConversationHeaders(req, "conv-x")
		return req.Header
	}

	h1, h2 := read(), read()

	// 会话级：稳定
	if h1.Get("X-Conversation-ID") != "conv-x" || h2.Get("X-Conversation-ID") != "conv-x" {
		t.Errorf("会话 ID 必须透传 body 会话键")
	}
	// 轮级：跨请求稳定（这是原实现的破绽——每请求随机，请求之间没有血缘）
	if h1.Get("X-Root-Request-ID") != h2.Get("X-Root-Request-ID") {
		t.Errorf("同一会话的 X-Root-Request-ID 应稳定：%q vs %q",
			h1.Get("X-Root-Request-ID"), h2.Get("X-Root-Request-ID"))
	}
	if h1.Get("X-Trace-ID") != h2.Get("X-Trace-ID") {
		t.Errorf("同一会话的 X-Trace-ID 应稳定")
	}
	if h1.Get("X-Conversation-Request-ID") != h2.Get("X-Conversation-Request-ID") {
		t.Errorf("同一轮的 X-Conversation-Request-ID 应稳定")
	}
	// 消息级：逐请求独立
	if h1.Get("X-Request-ID") == h2.Get("X-Request-ID") {
		t.Errorf("X-Request-ID 必须逐请求变化")
	}
	if h1.Get("X-Conversation-Message-ID") == h2.Get("X-Conversation-Message-ID") {
		t.Errorf("X-Conversation-Message-ID 必须逐请求变化")
	}
	// 组内一致 + 组间不同
	for _, h := range []http.Header{h1, h2} {
		if h.Get("X-Request-ID") != h.Get("X-Conversation-Message-ID") {
			t.Error("消息级两键应同值")
		}
		if h.Get("X-Conversation-Request-ID") != h.Get("X-Root-Request-ID") ||
			h.Get("X-Root-Request-ID") != h.Get("X-Trace-ID") {
			t.Error("轮级三键应同值")
		}
		if h.Get("X-Request-ID") == h.Get("X-Root-Request-ID") {
			t.Error("消息级与轮级不能同值")
		}
	}
}

func resetTurns() {
	turns.mu.Lock()
	turns.m = map[string]*turnEntry{}
	turns.mu.Unlock()
}

// ── ③ system 品牌词中性化 ────────────────────────────────────

func TestBrandWordNeutralizedInSystemOnly(t *testing.T) {
	const userText = "DeepSeek Harness 这个框架怎么样"

	msgs := []any{
		map[string]any{"role": "system", "content": "You are a coding agent powered by DeepSeek Harness."},
		map[string]any{"role": "developer", "content": "The runtime context names the DeepSeek Harness implementation checkout."},
		map[string]any{"role": "user", "content": userText},
		map[string]any{"role": "assistant", "content": "DeepSeek-Harness 与 deepseekharness 都是变体"},
	}
	if !sanitizeMessages(msgs) {
		t.Fatal("应检测到改动")
	}

	sys := msgs[0].(map[string]any)["content"].(string)
	if strings.Contains(strings.ToLower(sys), "deepseek") {
		t.Errorf("system 品牌词未中性化：%q", sys)
	}
	if !strings.Contains(sys, "the runtime") {
		t.Errorf("system 应替换为中性替身：%q", sys)
	}
	dev := msgs[1].(map[string]any)["content"].(string)
	if strings.Contains(strings.ToLower(dev), "deepseek") {
		t.Errorf("developer（system 别名）品牌词未中性化：%q", dev)
	}

	// 用户内容与非身份角色的 assistant 历史必须原样保留（不能改坏用户数据）。
	if got := msgs[2].(map[string]any)["content"].(string); got != userText {
		t.Errorf("user 内容被改动：%q", got)
	}
	if got := msgs[3].(map[string]any)["content"].(string); got != "DeepSeek-Harness 与 deepseekharness 都是变体" {
		t.Errorf("assistant 内容被改动：%q", got)
	}
}

func TestBrandNeutralizedInMultimodalSystemPart(t *testing.T) {
	msgs := []any{
		map[string]any{"role": "system", "content": []any{
			map[string]any{"type": "text", "text": "You are powered by DeepSeek Harness."},
			map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,AA"}},
		}},
	}
	if !sanitizeMessages(msgs) {
		t.Fatal("多模态 system 应被净化")
	}
	parts := msgs[0].(map[string]any)["content"].([]any)
	if txt := parts[0].(map[string]any)["text"].(string); strings.Contains(strings.ToLower(txt), "harness") {
		t.Errorf("多模态 text part 未净化：%q", txt)
	}
	if _, ok := parts[1].(map[string]any)["image_url"]; !ok {
		t.Error("image part 不应被改动")
	}
}

// 非身份段必须与旧行为逐字一致：新加的作用域层不能收窄既有指纹处理。
func TestBrandLayerKeepsExistingFingerprints(t *testing.T) {
	samples := []string{
		"You are Claude Code, Anthropic's official CLI tool for Claude.",
		"Main branch (you will usually use this for PRs)",
		"错误码 11-128 请重试",
		"x-anthropic-billing-hdr: 1",
		"You are a coding agent running in the Codex CLI tool, a terminal-based coding assistant.",
	}
	for _, s := range samples {
		if got, want := sanitizeTextScoped(s, false), sanitizeText(s); got != want {
			t.Errorf("非身份段行为被改变：%q → %q，want %q", s, got, want)
		}
	}
}

// ── ④ 11140 封号识别 ─────────────────────────────────────────

func TestClassifyBanned(t *testing.T) {
	cases := []string{
		`{"code":11140,"msg":"request illegal","displayMsg":{"zh":"账号存在异常行为，已被限制使用"}}`,
		`{"code":11140,"msg":"request illegal"}`,
		`{"displayMsg":{"en":"Your account has been restricted due to unusual activity"},` +
			`"displayTips":{"en":"We detected unusual activity on this account. Submit feedback to appeal this restriction"}}`,
		`账号存在异常行为，已被限制使用`,
	}
	for _, body := range cases {
		if got := Classify(http.StatusBadRequest, body); got != ErrBanned {
			t.Errorf("body=%s → %v, want ErrBanned", body, got)
		}
		if got := Classify(http.StatusForbidden, body); got != ErrBanned {
			t.Errorf("403 body=%s → %v, want ErrBanned", body, got)
		}
	}
	// 普通 400 不能被误判为封号。
	if got := Classify(http.StatusBadRequest, `{"code":11101,"msg":"model_param_invalid"}`); got == ErrBanned {
		t.Error("普通参数错误被误判为封号")
	}
	if got := Classify(http.StatusBadRequest, `{"code":11-128,"msg":"request illegal"}`); got == ErrBanned {
		t.Error("渠道校验失败（11-128）不是封号")
	}
	if ErrBanned.String() != "banned" {
		t.Errorf("ErrBanned.String()=%q", ErrBanned.String())
	}
}

// 中文 6004（2026-10-21 实测形态）：此前不含任何英文 marker，会掉到 429 分支只冷却 60s。
func TestClassifyChineseDailyQuota(t *testing.T) {
	const zh = `{"code":6004,"msg":"您的使用量已超出频率限制，将在 2026-10-21 23:45:28 UTC+8 重置，您也可以切换其他模型继续使用。","requestId":"95f89715ee10a0665e2b8c3efbf8a232"}`
	if got := Classify(http.StatusTooManyRequests, zh); got != ErrDailyQuota {
		t.Errorf("中文 6004 → %v, want ErrDailyQuota", got)
	}
	if got := Classify(http.StatusOK, zh); got != ErrDailyQuota {
		t.Errorf("HTTP 200 + 6004 → %v, want ErrDailyQuota", got)
	}
	// 重置时刻必须从中文文案里解析出来（UTC+8）。
	want := time.Date(2026, 10, 21, 23, 45, 28, 0, time.FixedZone("UTC+8", 8*3600))
	if got := DailyQuotaReset(zh); !got.Equal(want) {
		t.Errorf("DailyQuotaReset=%v, want %v", got, want)
	}
	// 英文形态回归：不因重构漏掉。
	const en = `usage exceeds frequency limit, but don't worry, your usage will reset at 2026-10-18 21:33:33 UTC+8, alternatively, you can switch to the other models to continue using it.`
	if got := Classify(http.StatusTooManyRequests, en); got != ErrDailyQuota {
		t.Errorf("英文 6004 → %v, want ErrDailyQuota", got)
	}
	wantEn := time.Date(2026, 10, 18, 21, 33, 33, 0, time.FixedZone("UTC+8", 8*3600))
	if got := DailyQuotaReset(en); !got.Equal(wantEn) {
		t.Errorf("英文重置时刻=%v, want %v", got, wantEn)
	}
	// 业务 code 判别的容错：code 值两侧带空格也能识别。
	if !hasBizCode(`{ "code" : 6004, "msg": "x" }`, 6004) {
		t.Error(`hasBizCode 应容忍 "code" : 6004 的空格形态`)
	}
}
