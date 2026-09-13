package upstream

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestEnsureLeadingSystem 国际站首条 system 兜底：user-first 注入、system-first 透传、
// 缺/空 messages 注入、非 JSON 原样返回。
func TestEnsureLeadingSystem(t *testing.T) {
	// user-first → 注入 system 到首位
	out := ensureLeadingSystem([]byte(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`))
	var obj struct {
		Messages []struct {
			Role string `json:"role"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(out, &obj); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(obj.Messages) != 2 || !strings.EqualFold(obj.Messages[0].Role, "system") || obj.Messages[1].Role != "user" {
		t.Errorf("user-first not fixed: %s", out)
	}

	// system-first → 原样透传
	src := []byte(`{"model":"m","messages":[{"role":"system","content":"You are helpful."},{"role":"user","content":"hi"}]}`)
	if got := ensureLeadingSystem(src); string(got) != string(src) {
		t.Errorf("system-first modified: %s", got)
	}

	// 缺 messages → 注入
	out = ensureLeadingSystem([]byte(`{"model":"m"}`))
	if err := json.Unmarshal(out, &obj); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(obj.Messages) != 1 || !strings.EqualFold(obj.Messages[0].Role, "system") {
		t.Errorf("missing messages not fixed: %s", out)
	}

	// 空 messages → 注入
	out = ensureLeadingSystem([]byte(`{"model":"m","messages":[]}`))
	if err := json.Unmarshal(out, &obj); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(obj.Messages) != 1 || !strings.EqualFold(obj.Messages[0].Role, "system") {
		t.Errorf("empty messages not fixed: %s", out)
	}

	// 非 JSON → 原样返回
	bad := []byte(`not-json`)
	if got := ensureLeadingSystem(bad); string(got) != string(bad) {
		t.Errorf("bad json modified: %s", got)
	}
}

func TestPrepareBodyOptWithEfforts(t *testing.T) {
	efforts := map[string][]string{
		"glm-5.2":      {"off", "low", "high"},
		"glm-5.2-mini": {"low", "medium"},
		"glm-5.2-max":  {"high", "xhigh"},
	}
	cases := []struct {
		name    string
		body    string
		efforts map[string][]string
		wantKey string // 输出应带有的 effort 字段名；空表示该字段应不存在
		wantVal string // 期望值
	}{
		{"downgrade to highest supported at or below request",
			`{"model":"glm-5.2-mini","reasoning_effort":"high"}`, efforts, "reasoning_effort", "medium"},
		{"floor to lowest when all supported above request",
			`{"model":"glm-5.2-max","reasoning_effort":"low"}`, efforts, "reasoning_effort", "high"},
		{"supported effort passes through unchanged",
			`{"model":"glm-5.2","reasoning_effort":"low"}`, efforts, "reasoning_effort", "low"},
		{"camelCase field name downgrades and keeps key",
			`{"model":"glm-5.2-mini","reasoningEffort":"high"}`, efforts, "reasoningEffort", "medium"},
		{"unknown model passes through",
			`{"model":"unknown","reasoning_effort":"max"}`, efforts, "reasoning_effort", "max"},
		{"unknown effort value passes through",
			`{"model":"glm-5.2","reasoning_effort":"ultra"}`, efforts, "reasoning_effort", "ultra"},
		{"empty cache passes through",
			`{"model":"glm-5.2","reasoning_effort":"max"}`, map[string][]string{}, "reasoning_effort", "max"},
		{"no effort field untouched",
			`{"model":"glm-5.2-mini","messages":[]}`, efforts, "", ""},
		{"nil efforts map passes through",
			`{"model":"glm-5.2","reasoning_effort":"max"}`, nil, "reasoning_effort", "max"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := PrepareBodyOptWithEfforts([]byte(c.body), false, c.efforts)
			var m map[string]any
			if err := json.Unmarshal(out, &m); err != nil {
				t.Fatalf("unmarshal: %v (body=%s)", err, out)
			}
			if c.wantKey == "" {
				if _, ok := m["reasoning_effort"]; ok {
					t.Errorf("reasoning_effort should be absent, got %v", m["reasoning_effort"])
				}
				if _, ok := m["reasoningEffort"]; ok {
					t.Errorf("reasoningEffort should be absent, got %v", m["reasoningEffort"])
				}
				return
			}
			got, ok := m[c.wantKey].(string)
			if !ok || got != c.wantVal {
				t.Errorf("%s: got %v (%T) want %q", c.wantKey, m[c.wantKey], m[c.wantKey], c.wantVal)
			}
		})
	}
}

// normalizeRoles：developer → system 归一（上游 role 白名单校验，developer 命中即 400 code=11128）。
// 与 sanitize 解耦：sanitize=false 也必须归一（协议兼容，非内容脱敏）。
func TestNormalizeRolesDeveloperToSystem(t *testing.T) {
	body := []byte(`{"model":"m","messages":[` +
		`{"role":"developer","content":"instr"},` +
		`{"role":"user","content":"hi"}]}`)
	out := PrepareBodyOpt(body, false)
	var obj map[string]any
	if err := json.Unmarshal(out, &obj); err != nil {
		t.Fatal(err)
	}
	msgs := obj["messages"].([]any)
	if got := msgs[0].(map[string]any)["role"]; got != "system" {
		t.Errorf("developer not normalized: %v", got)
	}
	if got := msgs[1].(map[string]any)["role"]; got != "user" {
		t.Errorf("other roles must be untouched: %v", got)
	}
}
