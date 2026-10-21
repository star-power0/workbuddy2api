// Package headers 构造三类上游请求头（common / chat / billing / refresh）。
// 规则来自 docs/api-reference.md §0/§4/§6。
package upstream

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
	"time"

	"workbuddy2api/internal/auth"
)

const (
	// 官方客户端 UA 三段式。版本号是上游识别「是否官方客户端」的第二道闸门：
	// 旧值 CLI/2.63.2 CodeBuddy/2.63.2 已被逐字 UA 黑名单拉黑（命中即 400 code=11-128）；
	// 2026-10 封号潮里「身份版本对不上官方当前版」是社区实证的封号主因之一。
	// 默认值对齐 2026-10-18 实跑抓包：国内桌面 WorkBuddy 5.8.3 / CLI 2.161.0，
	// 国际桌面 WorkBuddy 5.8.4 / CLI 2.161.0（两区版本号不同，故拆成两个常量）。
	DefaultUserAgentCN     = "WorkBuddy/5.8.3 WorkBuddy/5.8.3 CLI/2.161.0"
	DefaultUserAgentGlobal = "WorkBuddy/5.8.4 WorkBuddy/5.8.4 CLI/2.161.0"

	originRefererCN     = "https://www.codebuddy.cn"
	originRefererGlobal = "https://www.workbuddy.ai"
)

var (
	uaMu     sync.RWMutex
	uaCN     = DefaultUserAgentCN
	uaGlobal = DefaultUserAgentGlobal
)

// SetUserAgents 覆盖双区出站 UA；空串回落编译期默认值。
// 上游每发一版官方客户端就会抬高版本闸门，配置化后免重新编译即可对齐。
func SetUserAgents(cn, global string) {
	uaMu.Lock()
	defer uaMu.Unlock()
	uaCN = stringOrDefault(cn, DefaultUserAgentCN)
	uaGlobal = stringOrDefault(global, DefaultUserAgentGlobal)
}

// UserAgentFor 返回该账号所属区的出站 UA（a 为 nil 时按国内区）。
func UserAgentFor(a *auth.Auth) string {
	uaMu.RLock()
	defer uaMu.RUnlock()
	if a != nil && a.Region() == "global" {
		return uaGlobal
	}
	return uaCN
}

// ActiveUserAgents 返回当前生效的双区 UA（供启动日志核对身份是否对上官方版本）。
func ActiveUserAgents() (cn, global string) {
	uaMu.RLock()
	defer uaMu.RUnlock()
	return uaCN, uaGlobal
}

func stringOrDefault(v, def string) string {
	if v = strings.TrimSpace(v); v == "" {
		return def
	}
	return v
}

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
	req.Header.Set("User-Agent", UserAgentFor(a))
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

// ── 会话头族血缘 ─────────────────────────────────────────────
//
// 官方客户端的头族是有血缘的：
//   - 会话级 X-Conversation-ID          整个对话稳定
//   - 轮级   X-Conversation-Request-ID / X-Root-Request-ID / X-Trace-ID
//     同一轮（一次用户输入引发的全部 agent 调用）内稳定
//   - 消息级 X-Conversation-Message-ID / X-Request-ID
//     每个 HTTP 请求独立
//
// 原实现把轮级 ID 也做成「每请求随机」，请求之间没有任何血缘关系——
// 上游现在只验头存在性，所以过得去；一旦升级为校验头与头之间的对应关系，
// 这种「每一跳都是全新对话轮」的形态就非常显眼。这里按会话缓存轮级 ID。

const (
	// turnTTL 轮级 ID 的存活窗口：超过即视为新的一轮（重新生成）。
	turnTTL = 30 * time.Minute
	// turnMaxUses 同一轮最多复用次数；agent 长循环里单轮几十跳是常态，
	// 超过这个数按新一轮处理（官方客户端一轮也很少超过此量级）。
	turnMaxUses = 32
	// turnMaxConvs 注册表容量上限，超过先做一次惰性清理再插入，防无界增长。
	turnMaxConvs = 4096
)

type turnEntry struct {
	id   string
	uses int
	seen time.Time
}

type turnRegistry struct {
	mu sync.Mutex
	m  map[string]*turnEntry
}

var turns = &turnRegistry{m: map[string]*turnEntry{}}

// turnID 返回该会话当前轮的轮级 ID；过期、超次或不存在时生成新的。
func (r *turnRegistry) turnID(convID string, now time.Time) string {
	if convID == "" {
		return newTraceID()
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	if e, ok := r.m[convID]; ok && now.Sub(e.seen) < turnTTL && e.uses < turnMaxUses {
		e.uses++
		e.seen = now
		return e.id
	}
	if len(r.m) >= turnMaxConvs {
		r.purgeLocked(now)
	}
	id := newTraceID()
	r.m[convID] = &turnEntry{id: id, uses: 1, seen: now}
	return id
}

// purgeLocked 清理过期条目；清完仍超限时按最久未用淘汰。
func (r *turnRegistry) purgeLocked(now time.Time) {
	for k, e := range r.m {
		if now.Sub(e.seen) >= turnTTL {
			delete(r.m, k)
		}
	}
	for len(r.m) >= turnMaxConvs {
		var oldestKey string
		var oldest time.Time
		for k, e := range r.m {
			if oldestKey == "" || e.seen.Before(oldest) {
				oldestKey, oldest = k, e.seen
			}
		}
		delete(r.m, oldestKey)
	}
}

// InjectConversationHeaders 注入官方客户端会话头族（2026-10-19 Intl 网关 11-128
// 「request illegal / 渠道校验失败」的修复；社区证据 cpa-multi-plugins#43/#44、
// workbuddy-bridge#1：上游校验头族的**存在性**而非取值——多个头同时塞常量都能过，
// 但单个头不够，需整族齐发）。头族分工：
//   - X-Conversation-ID：会话级，多轮稳定；conversationID 取 body 会话键
//     （session.ExtractKey），为空时回落 messageID（保证恒在——缺头即拒收）
//   - X-Conversation-Request-ID：对话轮级聚合键，同一轮内稳定
//   - X-Conversation-Message-ID / X-Request-ID：消息级，每请求独立
//   - X-Root-Request-ID / X-Trace-ID：根请求与链路追踪，与轮级键同值
func InjectConversationHeaders(req *http.Request, conversationID string) {
	messageID := newTraceID()
	if conversationID == "" {
		conversationID = messageID
	}
	turnID := turns.turnID(conversationID, time.Now())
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
