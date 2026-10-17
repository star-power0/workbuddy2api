// keys.go 多 API key 管理：附加密钥存 config.json 的 api_keys 数组，与主 key（cfg.APIKey）并存。
// 变更走 writeConfigField 持久化 + 内存整体替换（引用不可变，并发读安全，同 allowlist 模式）。
package server

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

// APIKeyEntry 一条附加 API key。
//
// 限额字段全部可选，零值 = 不限制，保证旧 config.json 无需迁移即可加载：
//   - Region      "" = any（跟随模型自动路由）；"cn" / "global" = 锁定该区账号池
//   - Models      非空时只能调用其中的模型；且必须同时落在主 key 白名单内（子集语义）
//   - MaxConcurrent  nil = 跟随全局默认；0 = 不限；N = 最多 N 路在途
//   - RatePerMin      nil = 跟随全局默认；0 = 不限；N = 每分钟最多 N 次
//   - ExpiresAt    "" = 永不过期；格式 "2006-01-02 15:04"
type APIKeyEntry struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Key       string `json:"key"`
	Enabled   bool   `json:"enabled"`
	CreatedAt string `json:"created_at"` // "2006-01-02 15:04"

	Region        string   `json:"region,omitempty"`         // "" | "cn" | "global"
	Models        []string `json:"models,omitempty"`         // 空 = 跟随主 key 白名单
	MaxConcurrent *int     `json:"max_concurrent,omitempty"` // nil = 跟随全局
	RatePerMin    *int     `json:"rate_per_min,omitempty"`   // nil = 跟随全局
	ExpiresAt     string   `json:"expires_at,omitempty"`     // "" = 永久
	Note          string   `json:"note,omitempty"`
}

// TimeLayout 密钥到期时间的存储格式（本地时区，精确到分钟）。
const TimeLayout = "2006-01-02 15:04"

// Expired 判断密钥是否已过期；空字符串视为永不过期。
func (e *APIKeyEntry) Expired(now time.Time) bool {
	if strings.TrimSpace(e.ExpiresAt) == "" {
		return false
	}
	t, err := time.ParseInLocation(TimeLayout, e.ExpiresAt, time.Local)
	if err != nil {
		return false // 解析失败不当作过期，避免误封；写入侧已校验格式
	}
	return now.After(t)
}

// EffectiveRegion 返回该 key 的区域限定（"" = any 自动路由）。
func (e *APIKeyEntry) EffectiveRegion() string {
	r := strings.ToLower(strings.TrimSpace(e.Region))
	if r == "cn" || r == "global" {
		return r
	}
	return ""
}

// newAPIKeyEntry 生成一条新密钥：id 随机 6 hex，key 为 wb-sk- + 32 hex。
func newAPIKeyEntry(name string) (APIKeyEntry, error) {
	id, err := randHex(3)
	if err != nil {
		return APIKeyEntry{}, err
	}
	body, err := randHex(16)
	if err != nil {
		return APIKeyEntry{}, err
	}
	return APIKeyEntry{
		ID:        id,
		Name:      name,
		Key:       "wb-sk-" + body,
		Enabled:   true,
		CreatedAt: time.Now().Format(TimeLayout),
	}, nil
}

// randHex 返回 n 字节的 hex 字符串（2n 字符）。
func randHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("rand: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// findAPIKey 按明文 key 查找启用中的条目（含限额字段）；未命中返回 nil。
func findAPIKey(list []APIKeyEntry, key string) *APIKeyEntry {
	for i := range list {
		if list[i].Key == key {
			return &list[i]
		}
	}
	return nil
}
