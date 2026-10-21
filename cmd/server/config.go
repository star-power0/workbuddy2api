// config.go 加载 JSON 配置 + 环境变量覆盖。
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"workbuddy2api/internal/server"
)

// Config 顶层配置。
type Config struct {
	Listen    string `json:"listen"`     // ":7863"
	APIKey    string `json:"api_key"`    // 空 = 不鉴权
	AuthDir   string `json:"auth_dir"`   // ./auths
	StateFile string `json:"state_file"` // ./data/state.json
	Region    string `json:"region"`     // "cn" / "global" / "all"（双区混跑）

	// ModelAllowlist 模型白名单：空 = 全部放行；非空时 /v1/models 过滤 + chat 请求校验。
	ModelAllowlist []string `json:"model_allowlist"`

	// RegionKeys 分区 API Key：命中 key 强制路由到对应区账号池（额度隔离）。
	//   region_keys.cn / region_keys.global；空 = 该区无专属 key（走主 key 自动路由）。
	// 主 key（api_key）语义不变：两区自动路由。
	RegionKeys struct {
		CN     string `json:"cn"`     // 强制国内池的 key
		Global string `json:"global"` // 强制国际池的 key
	} `json:"region_keys"`

	// APIKeys 附加 API 密钥列表（admin 密钥管理页维护，wb-sk- 前缀随机生成）：
	// 与主 api_key / region_keys 并存，任一启用项命中即放行（等同主 key 的自动路由语义）。
	APIKeys []server.APIKeyEntry `json:"api_keys"`

	// KeyDefaults 附加密钥未单独设置限额时的默认值（0 = 不限）。
	// 分 key 的并发/RPM 为空时回落到这里；账号池总并发仍由 pool.max_in_flight 决定。
	KeyDefaults struct {
		MaxConcurrent int `json:"max_concurrent"` // 每 key 默认并发上限
		RatePerMin    int `json:"rate_per_min"`   // 每 key 默认每分钟请求数
		Region        string `json:"region"`      // 每 key 默认区域："" | "cn" | "global"
	} `json:"key_defaults"`

	Cooldown struct {
		// hard_credit / err_threshold / err_cooldown 三个历史键已退役：
		// 硬冷却固定为次日 04:00（CooldownUntilTomorrow4AM），连续错误语义并入熔断器。
		// 旧 config 中的这些键因 JSON 未知字段而自然忽略，不报错。
		SoftRate string `json:"soft_rate"` // "60s"
	} `json:"cooldown"`

	Schedule struct {
		CheckinHours   []int `json:"checkin_hours"`   // [9,21]
		KeepaliveHours []int `json:"keepalive_hours"` // [22]
		// CheckinJitterMinutes 定时任务向后随机偏移上限（分钟），0 = 准点。
		// 准点签到是明显的机器特征，默认打散。
		CheckinJitterMinutes int `json:"checkin_jitter_minutes"`
	} `json:"schedule"`

	// Identity 出站客户端身份（UA）。空 = 用编译期默认值（对齐官方当前版本）。
	// 上游按 UA 里的版本号识别「是否官方客户端」，每发一版就抬高闸门；
	// 配置化后不必重新编译即可对齐。
	Identity struct {
		UACN     string `json:"ua_cn"`     // 国内区 UA，如 "WorkBuddy/5.8.3 WorkBuddy/5.8.3 CLI/2.161.0"
		UAGlobal string `json:"ua_global"` // 国际区 UA
	} `json:"identity"`

	Upstream struct {
		TimeoutSeconds int `json:"timeout_seconds"` // 默认 120
	} `json:"upstream"`

	Features struct {
		// SanitizeBlacklistFingerprints 出站请求体黑名单指纹脱敏（默认 true；false 完全还原）。
		SanitizeBlacklistFingerprints bool `json:"sanitize_blacklist_fingerprints"`
	} `json:"features"`

	Upstash struct {
		URL   string `json:"url"`   // 空 = 纯内存模式；支持完整 rediss:// URL 或 https://xxx.upstash.io host
		Token string `json:"token"` // url 非完整连接串时用于组装 rediss://default:<token>@<host>:6379
	} `json:"upstash"`

	Pool struct {
		MaxInFlight        int     `json:"max_in_flight"`        // 单账号最大在途请求数，0 = 不限
		BreakerThreshold   int     `json:"breaker_threshold"`    // 连续失败次数触发熔断，默认 3
		BreakerCooldown    string  `json:"breaker_cooldown"`     // 基础熔断时长，默认 "30m"
		BreakerCooldownMax string  `json:"breaker_cooldown_max"` // 指数退避封顶，默认 "6h"
		IdleWeightPerHour  float64 `json:"idle_weight_per_hour"` // 闲置补偿：每小时未用 +0.5 权重
		IdleWeightMax      float64 `json:"idle_weight_max"`      // 闲置补偿封顶，默认 5.0
	} `json:"pool"`

	SessionSticky struct {
		Enabled    bool   `json:"enabled"`     // 默认 true
		TTL        string `json:"ttl"`         // 会话绑定 TTL，默认 "30m"
		GCInterval string `json:"gc_interval"` // 会话 GC 周期，默认 "5m"
	} `json:"session_sticky"`

	// 解析后
	SoftRateDur         time.Duration `json:"-"`
	BreakerCooldownDur  time.Duration `json:"-"`
	BreakerCooldownMaxD time.Duration `json:"-"`
	SessionTTL          time.Duration `json:"-"`
	SessionGCInterval   time.Duration `json:"-"`
}

// Default 默认配置。
func Default() *Config {
	c := &Config{
		Listen:    ":7863",
		APIKey:    "",
		AuthDir:   "./auths",
		StateFile: "./data/state.json",
		Region:    "cn",
	}
	c.Cooldown.SoftRate = "60s"
	c.Schedule.CheckinHours = []int{9, 21}
	c.Schedule.KeepaliveHours = []int{22}
	c.Schedule.CheckinJitterMinutes = 15
	c.Upstream.TimeoutSeconds = 120
	c.Features.SanitizeBlacklistFingerprints = true
	c.Pool.MaxInFlight = 3
	c.Pool.BreakerThreshold = 3
	c.Pool.BreakerCooldown = "30m"
	c.Pool.BreakerCooldownMax = "6h"
	c.Pool.IdleWeightPerHour = 0.5
	c.Pool.IdleWeightMax = 5.0
	c.KeyDefaults.MaxConcurrent = 6
	c.KeyDefaults.RatePerMin = 60
	c.KeyDefaults.Region = "global"
	c.SessionSticky.Enabled = true
	c.SessionSticky.TTL = "30m"
	c.SessionSticky.GCInterval = "5m"
	return c
}

// Load 从文件读，再用 WB2A_* env 覆盖。
func Load(path string) (*Config, error) {
	c := Default()
	if path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read config: %w", err)
		}
		if err := json.Unmarshal(raw, c); err != nil {
			return nil, fmt.Errorf("parse config: %w", err)
		}
	}
	applyEnv(c)
	if err := c.normalize(); err != nil {
		return nil, err
	}
	return c, nil
}

func applyEnv(c *Config) {
	if v := os.Getenv("WB2A_LISTEN"); v != "" {
		c.Listen = v
	}
	if v := os.Getenv("WB2A_API_KEY"); v != "" {
		c.APIKey = v
	}
	if v := os.Getenv("WB2A_CN_KEY"); v != "" {
		c.RegionKeys.CN = v
	}
	if v := os.Getenv("WB2A_INTL_KEY"); v != "" {
		c.RegionKeys.Global = v
	}
	if v := os.Getenv("WB2A_AUTH_DIR"); v != "" {
		c.AuthDir = v
	}
	if v := os.Getenv("WB2A_STATE_FILE"); v != "" {
		c.StateFile = v
	}
	if v := os.Getenv("WB2A_REGION"); v != "" {
		c.Region = v
	}
	if v := os.Getenv("WB2A_SOFT_RATE"); v != "" {
		c.Cooldown.SoftRate = v
	}
	if v := os.Getenv("WB2A_TIMEOUT_SECONDS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			c.Upstream.TimeoutSeconds = n
		}
	}
	if v := os.Getenv("WB2A_SANITIZE_FINGERPRINTS"); v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			c.Features.SanitizeBlacklistFingerprints = b
		}
	}
}

func (c *Config) normalize() error {
	var err error
	if c.SoftRateDur, err = time.ParseDuration(c.Cooldown.SoftRate); err != nil {
		return fmt.Errorf("cooldown.soft_rate: %w", err)
	}
	if c.BreakerCooldownDur, err = time.ParseDuration(c.Pool.BreakerCooldown); err != nil {
		return fmt.Errorf("pool.breaker_cooldown: %w", err)
	}
	if c.BreakerCooldownMaxD, err = time.ParseDuration(c.Pool.BreakerCooldownMax); err != nil {
		return fmt.Errorf("pool.breaker_cooldown_max: %w", err)
	}
	if c.SessionTTL, err = time.ParseDuration(c.SessionSticky.TTL); err != nil {
		return fmt.Errorf("session_sticky.ttl: %w", err)
	}
	if c.SessionGCInterval, err = time.ParseDuration(c.SessionSticky.GCInterval); err != nil {
		return fmt.Errorf("session_sticky.gc_interval: %w", err)
	}
	if c.Pool.BreakerThreshold <= 0 {
		c.Pool.BreakerThreshold = 3
	}
	if c.Pool.IdleWeightPerHour <= 0 {
		c.Pool.IdleWeightPerHour = 0.5
	}
	if c.Pool.IdleWeightMax <= 0 {
		c.Pool.IdleWeightMax = 5.0
	}
	if c.Upstream.TimeoutSeconds <= 0 {
		c.Upstream.TimeoutSeconds = 120
	}
	if c.Region == "" {
		c.Region = "cn"
	}
	c.Region = strings.ToLower(c.Region)
	// key_defaults.region 归一化：非法值回落 global（分 key 默认区）。
	c.KeyDefaults.Region = strings.ToLower(strings.TrimSpace(c.KeyDefaults.Region))
	if c.KeyDefaults.Region != "" && c.KeyDefaults.Region != "cn" && c.KeyDefaults.Region != "global" && c.KeyDefaults.Region != "any" {
		c.KeyDefaults.Region = "global"
	}
	// 旧 config.json 没有 key_defaults 段时，用默认值补齐（避免 0 值导致"默认不限"）。
	if c.KeyDefaults.MaxConcurrent < 0 {
		c.KeyDefaults.MaxConcurrent = 0
	}
	if c.KeyDefaults.RatePerMin < 0 {
		c.KeyDefaults.RatePerMin = 0
	}
	// 为分 key 补齐默认区域（写入侧生效；读取侧 EffectiveRegion 已做兜底）。
	for i := range c.APIKeys {
		if strings.TrimSpace(c.APIKeys[i].Region) == "" && c.KeyDefaults.Region != "any" {
			c.APIKeys[i].Region = c.KeyDefaults.Region
		}
	}
	if c.Region != "cn" && c.Region != "global" && c.Region != "all" {
		return fmt.Errorf("region must be cn, global or all, got %q", c.Region)
	}
	// region_keys 防呆：三把 key 互不相同（相同会使区域路由歧义）。
	c.RegionKeys.CN = strings.TrimSpace(c.RegionKeys.CN)
	c.RegionKeys.Global = strings.TrimSpace(c.RegionKeys.Global)
	if c.APIKey != "" {
		for name, k := range map[string]string{"region_keys.cn": c.RegionKeys.CN, "region_keys.global": c.RegionKeys.Global} {
			if k != "" && k == c.APIKey {
				return fmt.Errorf("%s must differ from api_key", name)
			}
		}
	}
	if c.RegionKeys.CN != "" && c.RegionKeys.CN == c.RegionKeys.Global {
		return fmt.Errorf("region_keys.cn and region_keys.global must differ")
	}
	if !strings.HasPrefix(c.Listen, ":") && !strings.Contains(c.Listen, ":") {
		c.Listen = ":" + c.Listen
	}
	return nil
}
