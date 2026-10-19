// Package headers 构造三类上游请求头（common / chat / billing / refresh）。
// 规则来自 docs/api-reference.md §0/§4/§6。
package upstream

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"

	"workbuddy2api/internal/auth"
)

const (
	// clientUA 对齐官方 WorkBuddy Desktop 三段式 UA：
	// 旧值 CLI/2.63.2 CodeBuddy/2.63.2 已被上游风控拉黑（逐字 UA 黑名单，
	// 命中即 400 code=11128）。国际站官方客户端同为 WorkBuddy 品牌，两区共用。
	clientUA            = "WorkBuddy/5.5.4 WorkBuddy/5.5.4 CLI/2.137.1"
	originRefererCN     = "https://www.codebuddy.cn"
	originRefererGlobal = "https://www.workbuddy.ai"
)

func originRefererFor(a *auth.Auth) string {
	if a != nil && a.Region() == "global" {
		return originRefererGlobal
	}
	return originRefererCN
}

// CommonHeaders 设置所有 API 共享的请求头。
func CommonHeaders(req *http.Request, a *auth.Auth) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	// X-CodeBuddy-Request: 1 官方客户端所有 API 请求必带的风控闸门头
	// （对齐 HanawaBanana 延续仓库 CommonHeaders；缺头可能被渠道校验判为非官方客户端）。
	req.Header.Set("X-CodeBuddy-Request", "1")
	origin := originRefererFor(a)
	req.Header.Set("Origin", origin)
	req.Header.Set("Referer", origin+"/")
	req.Header.Set("User-Agent", clientUA)
}

// newTraceID 生成 32 位 hex 随机串（UUID v4 去横线形态，与官方客户端
// conversationRequestId 同形）。crypto/rand 失败时退回全 0 串——上游渠道校验
// 只看头存在性不看值（workbuddy-bridge#1 A/B 实测），退化为常量仍可通过。
func newTraceID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "00000000000000000000000000000000"
	}
	return hex.EncodeToString(b[:])
}

// InjectConversationHeaders 注入官方客户端会话头族（2026-10-19 Intl 网关 11128
// 「request illegal / 渠道校验失败」的修复；社区证据 cpa-multi-plugins#43/#44、
// workbuddy-bridge#1：上游校验头族的**存在性**而非取值——多个头同时塞常量都能过，
// 但单个头不够，需整族齐发）。头族分工：
//   - X-Conversation-ID：会话级，多轮稳定；conversationID 取 body 会话键
//     （session.ExtractKey），为空时回落 messageID（保证恒在——缺头即拒收）
//   - X-Conversation-Request-ID：对话轮级聚合键，必发
//   - X-Conversation-Message-ID / X-Request-ID：消息级，每请求独立
//   - X-Root-Request-ID / X-Trace-ID：根请求与链路追踪，同轮级键
func InjectConversationHeaders(req *http.Request, conversationID string) {
	messageID := newTraceID()
	turnID := newTraceID()
	if conversationID == "" {
		conversationID = messageID
	}
	req.Header.Set("X-Conversation-ID", conversationID)
	req.Header.Set("X-Conversation-Request-ID", turnID)
	req.Header.Set("X-Conversation-Message-ID", messageID)
	req.Header.Set("X-Request-ID", messageID)
	req.Header.Set("X-Root-Request-ID", turnID)
	req.Header.Set("X-Trace-ID", turnID)
}

// ChatHeaders 在 common 之上加 chat 专属的账号头。
// 缺省字段用 X-No-* 约定（与 CodeBuddy 官方 CLI 一致）。
func ChatHeaders(req *http.Request, a *auth.Auth) {
	CommonHeaders(req, a)
	if a.AccessToken != "" {
		req.Header.Set("Authorization", "Bearer "+a.AccessToken)
	} else {
		req.Header.Set("X-No-Authorization", "1")
	}
	if a.UID != "" {
		req.Header.Set("X-User-Id", a.UID)
	} else {
		req.Header.Set("X-No-User-Id", "1")
	}
	if a.EnterpriseID != "" {
		req.Header.Set("X-Enterprise-Id", a.EnterpriseID)
	} else {
		req.Header.Set("X-No-Enterprise-Id", "1")
	}
	// 安全红线：绝不在 chat 请求里携带 X-Refresh-Token。
	if a.Domain != "" {
		req.Header.Set("X-Domain", a.Domain)
	} else {
		req.Header.Set("X-No-Department-Info", "1")
	}
	req.Header.Set("X-Product", "SaaS")
}

// BillingHeaders billing 接口请求头。
func BillingHeaders(req *http.Request, a *auth.Auth) {
	req.Header.Set("Authorization", "Bearer "+a.AccessToken)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	if a.UID != "" {
		req.Header.Set("X-User-Id", a.UID)
	}
	if a.EnterpriseID != "" {
		req.Header.Set("X-Enterprise-Id", a.EnterpriseID)
		req.Header.Set("X-Tenant-Id", a.EnterpriseID)
	}
	if a.Domain != "" {
		req.Header.Set("X-Domain", a.Domain)
	}
}

// RefreshHeaders refresh 端点专属头（X-Refresh-Token 只允许出现在这里）。
func RefreshHeaders(req *http.Request, a *auth.Auth) {
	CommonHeaders(req, a)
	req.Header.Set("X-Refresh-Token", a.RefreshToken)
	if a.EnterpriseID != "" {
		req.Header.Set("X-Enterprise-Id", a.EnterpriseID)
	}
	req.Header.Set("X-Auth-Refresh-Source", "workbuddy")
}
