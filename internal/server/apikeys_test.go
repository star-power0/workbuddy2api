// apikeys_test.go 附加密钥鉴权：任一启用项命中即放行（等同主 key），停用项与未知 key 拒绝。
package server

import (
	"net/http/httptest"
	"testing"

	"workbuddy2api/internal/auth"
	"workbuddy2api/internal/upstream"
)

func TestAPIKeysExtraAuth(t *testing.T) {
	h := NewHandler(Config{
		Pool:     testPoolWith(&auth.Auth{UID: "u1", AccessToken: "at", ExpiresAt: 9999999999}),
		Upstream: upstream.New(),
		APIKey:   "main",
		APIKeys: []APIKeyEntry{
			{ID: "k1", Name: "测试机", Key: "wb-sk-enabled", Enabled: true},
			{ID: "k2", Name: "已停用", Key: "wb-sk-disabled", Enabled: false},
		},
	})
	cases := []struct {
		key  string
		want int
	}{
		{"main", 200},            // 主 key 不受影响
		{"wb-sk-enabled", 200},   // 启用的附加密钥放行
		{"wb-sk-disabled", 401},  // 停用的附加密钥拒绝
		{"wb-sk-unknown", 401},   // 未知 key 拒绝
	}
	for _, c := range cases {
		req := httptest.NewRequest("GET", "/v1/models", nil)
		req.Header.Set("Authorization", "Bearer "+c.key)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != c.want {
			t.Errorf("key=%q code=%d want %d", c.key, rec.Code, c.want)
		}
	}
}
