// sanitize_scope.go 作用域感知的净化层：在既有「黑名单指纹」层之上，
// 追加一条只作用于 system/developer 的「残留品牌词」中性化。
//
// 为什么不并进 sanitize.go：那一层是逐字指纹表（改动风险高、需要原样保留），
// 这一层是独立的作用域策略，单独成文件便于复核与回滚。
package upstream

import (
	"regexp"
	"strings"
)

// sanitizeBrand 残留品牌词层。
//
// 背景（2026-10-21，ardeyouxipianyi/workbuddy2api-hub#570）：DSH 的系统提示除首句
// 自述外，正文还提到自己的实现名，上游按逐字匹配拦 400/11-128；实测把 system 里
// 残留品牌词整体中性化后即恢复 200，与 UA / 账号 / 会话头无关——是纯内容指纹。
// 作用域只限 system/developer：user 正文与工具结果原样保留，避免改坏用户数据。
var (
	sanitizeBrandRe = regexp.MustCompile(`(?i)deepseek[ \t_-]*harness`)
	// sanitizeBrandGuard 快速预检词：不含 deepseek 就不必跑正则（零分配快路径）。
	sanitizeBrandGuard = "deepseek"
	// sanitizeBrandNeutral 中性替身：语义不变，不再是品牌词。
	sanitizeBrandNeutral = "the runtime"
)

// isIdentityRole 判定该消息是否属于「身份段」——只有身份段才做品牌词中性化。
// developer 是 OpenAI 新规范里 system 的别名；payload.normalizeRoles 已把
// developer 归一为 system，这里两种都认，避免归一化关闭时漏网。
func isIdentityRole(role string) bool {
	switch strings.ToLower(strings.TrimSpace(role)) {
	case "system", "developer":
		return true
	}
	return false
}

// sanitizeTextScoped 按作用域净化单段文本：
//   identity=true  → 先中性化残留品牌词，再走既有黑名单指纹层
//   identity=false → 行为与 sanitizeText 完全一致
func sanitizeTextScoped(text string, identity bool) string {
	if identity && strings.Contains(strings.ToLower(text), sanitizeBrandGuard) {
		text = sanitizeBrandRe.ReplaceAllString(text, sanitizeBrandNeutral)
	}
	return sanitizeText(text)
}

// sanitizeContentScoped 同 sanitizeContent，但按作用域净化 text part。
func sanitizeContentScoped(v any, identity bool) (any, bool) {
	switch c := v.(type) {
	case string:
		s := sanitizeTextScoped(c, identity)
		return s, s != c
	case []any:
		changed := false
		for _, p := range c {
			m, ok := p.(map[string]any)
			if !ok {
				continue
			}
			text, ok := m["text"].(string)
			if !ok {
				continue
			}
			if s := sanitizeTextScoped(text, identity); s != text {
				m["text"] = s
				changed = true
			}
		}
		return c, changed
	}
	return v, false
}
