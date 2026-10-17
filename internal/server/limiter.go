// limiter.go per-key 并发 + 每分钟请求数（滑动窗口）准入控制。
//
// 语义对齐社区实现（xiaofan6ya/workbuddy2api 的 gateway_limits.py）：
//   - MaxConcurrent == nil → 跟随全局默认（cfg.KeyDefaultMaxConcurrent）
//   - MaxConcurrent == 0   → 该 key 不限并发
//   - MaxConcurrent == N   → 最多 N 路在途
//   - RatePerMin 同理，0 = 不限
//
// 到顶统一返回 429 + Retry-After（语义比 503 准确：429 是「临时限流，稍后重试」，
// 客户端会按 Retry-After 自动退避；503 会被当成服务不可用）。
//
// 单进程内存实现：本服务单实例部署，不需要跨进程租约；进程重启计数清零可接受
// （key 的额度/用量统计另有持久化，不依赖本模块）。
package server

import (
	"math"
	"sync"
	"time"
)

// keyLimiter 进程级准入控制器。
type keyLimiter struct {
	mu      sync.Mutex
	windows map[string][]time.Time // keyID -> 最近 60s 内的请求时间戳
	active  map[string]int         // keyID -> 当前在途数

	// 全局默认（供 MaxConcurrent/RatePerMin 为 nil 时回落）
	defRate       int
	defConcurrent int

	// 实时观测：全局在途总数（供 /admin 实时并发显示）
	totalActive int
	peakActive  int
}

var limiter = &keyLimiter{
	windows: make(map[string][]time.Time),
	active:  make(map[string]int),
}

// Configure 注入全局默认限额（启动时调用一次；0 = 不限）。
func (l *keyLimiter) Configure(defaultRate, defaultConcurrent int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.defRate = defaultRate
	l.defConcurrent = defaultConcurrent
}

// lease 一次准入凭证；Release 必须被调用（defer）。
type lease struct {
	keyID   string
	held    bool
	release sync.Once
}

// Acquire 申请准入。ok=false 时 retryAfter 为建议重试秒数。
//   keyID   : 分 key 的稳定 id（主 key / 分区 key 传空串 = 不参与 key 级限制）
//   rate    : 该 key 每分钟上限；nil = 跟随全局默认
//   concur  : 该 key 并发上限；nil = 跟随全局默认
func (l *keyLimiter) Acquire(keyID string, rate, concur *int) (ls *lease, retryAfter int, ok bool) {
	if keyID == "" {
		return &lease{}, 0, true // 主 key / 分区 key：不受 key 级限制
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	effRate := l.defRate
	if rate != nil {
		effRate = *rate
	}
	effConc := l.defConcurrent
	if concur != nil {
		effConc = *concur
	}

	now := time.Now()

	// ① 每分钟请求数（滑动窗口 60s）
	if effRate > 0 {
		q := l.windows[keyID]
		cut := now.Add(-60 * time.Second)
		i := 0
		for i < len(q) && q[i].Before(cut) {
			i++
		}
		if i > 0 {
			q = q[i:]
		}
		if len(q) >= effRate {
			l.windows[keyID] = q
			// 最早一条滑出窗口即可再试
			wait := 60 - int(now.Sub(q[0]).Seconds())
			if wait < 1 {
				wait = 1
			}
			return nil, wait, false
		}
		l.windows[keyID] = append(q, now)
	}

	// ② 并发在途
	if effConc > 0 && l.active[keyID] >= effConc {
		// 回滚已计入的 RPM 名额
		if effRate > 0 {
			if q := l.windows[keyID]; len(q) > 0 {
				l.windows[keyID] = q[:len(q)-1]
			}
		}
		return nil, 1, false
	}

	l.active[keyID]++
	l.totalActive++
	if l.totalActive > l.peakActive {
		l.peakActive = l.totalActive
	}

	return &lease{keyID: keyID, held: true}, 0, true
}

// Release 释放在途名额（幂等）。
func (l *keyLimiter) Release(ls *lease) {
	if ls == nil || !ls.held {
		return
	}
	ls.release.Do(func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if n := l.active[ls.keyID]; n <= 1 {
			delete(l.active, ls.keyID)
		} else {
			l.active[ls.keyID] = n - 1
		}
		if l.totalActive > 0 {
			l.totalActive--
		}
	})
}

// Snapshot 实时观测快照：全局在途总数、峰值、逐 key 在途数、逐 key 窗口用量。
func (l *keyLimiter) Snapshot() (total, peak int, perKey map[string]int, perKeyRate map[string]int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	perKey = make(map[string]int, len(l.active))
	for k, v := range l.active {
		perKey[k] = v
	}
	perKeyRate = make(map[string]int, len(l.windows))
	cut := time.Now().Add(-60 * time.Second)
	for k, q := range l.windows {
		n := 0
		for _, t := range q {
			if t.After(cut) {
				n++
			}
		}
		if n > 0 {
			perKeyRate[k] = n
		}
	}
	return l.totalActive, l.peakActive, perKey, perKeyRate
}

// gcWindows 清理空窗口，避免长期运行内存缓慢增长（由后台 goroutine 定期调用）。
func (l *keyLimiter) gcWindows() {
	l.mu.Lock()
	defer l.mu.Unlock()
	cut := time.Now().Add(-60 * time.Second)
	for k, q := range l.windows {
		i := 0
		for i < len(q) && q[i].Before(cut) {
			i++
		}
		if i > 0 {
			q = q[i:]
		}
		if len(q) == 0 {
			if _, busy := l.active[k]; !busy {
				delete(l.windows, k)
			}
			continue
		}
		l.windows[k] = q
	}
}

// retryAfterSeconds 把时长换算成 Retry-After 秒（向上取整，最小 1）。
func retryAfterSeconds(d time.Duration) int {
	s := int(math.Ceil(d.Seconds()))
	if s < 1 {
		s = 1
	}
	return s
}
