// Package httpx 的实例级内存限流原语（P4 安全基线）。
//
// 设计约束：
//   - 单实例、进程内、固定窗口内的令牌桶：不做 Redis/跨实例共享，符合 GA 单实例上限；
//   - 每个调用方（IP 或账号）独立桶，空闲桶会被周期清理，避免无界内存增长；
//   - 只做滥用边界，不替代业务配额（上传会话数、Issue 24h 计数等仍由领域包负责）；
//   - 超限统一返回 429 `rate_limited` + Retry-After，错误码不新造。
package httpx

import (
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// RateLimiter 是按 key 分桶的令牌桶限流器。并发安全。
//
// perMinute 是每分钟允许的请求数（桶容量与补充速率）；<=0 表示禁用。
type RateLimiter struct {
	perMinute float64
	now       func() time.Time

	mu      sync.Mutex
	buckets map[string]*tokenBucket
	// lastSweep 控制空闲桶清理频率；避免每个请求都全表扫描。
	lastSweep time.Time
}

type tokenBucket struct {
	tokens float64
	last   time.Time
}

// NewRateLimiter 创建限流器；perMinute<=0 时 Allow 恒为 true（禁用）。
func NewRateLimiter(perMinute int) *RateLimiter {
	return &RateLimiter{perMinute: float64(perMinute), now: time.Now, buckets: map[string]*tokenBucket{}}
}

// Enabled 报告限流器是否生效。
func (l *RateLimiter) Enabled() bool { return l != nil && l.perMinute > 0 }

// Allow 判断 key 当前是否允许通过；不允许时返回建议的 Retry-After。
func (l *RateLimiter) Allow(key string) (bool, time.Duration) {
	if !l.Enabled() {
		return true, 0
	}
	return l.AllowAt(key, l.now())
}

// AllowAt 是 Allow 的可注入时钟版本，用于确定性测试。
func (l *RateLimiter) AllowAt(key string, now time.Time) (bool, time.Duration) {
	if !l.Enabled() {
		return true, 0
	}
	if key == "" {
		key = "unknown"
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lastSweep.IsZero() {
		l.lastSweep = now
	} else if now.Sub(l.lastSweep) >= time.Minute {
		l.sweepLocked(now)
	}
	b, ok := l.buckets[key]
	if !ok {
		b = &tokenBucket{tokens: l.perMinute, last: now}
		l.buckets[key] = b
	}
	// 按时间补充令牌，容量上限为 perMinute（即每分钟 N 次的平滑桶）。
	if elapsed := now.Sub(b.last).Seconds(); elapsed > 0 {
		b.tokens = math.Min(l.perMinute, b.tokens+elapsed*l.perMinute/60)
		b.last = now
	}
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	need := 1 - b.tokens
	seconds := need * 60 / l.perMinute
	if seconds < 1 {
		seconds = 1
	}
	return false, time.Duration(math.Ceil(seconds)) * time.Second
}

// sweepLocked 清理超过 10 分钟未使用且已回满的桶（调用方持有锁）。
func (l *RateLimiter) sweepLocked(now time.Time) {
	for key, b := range l.buckets {
		if now.Sub(b.last) > 10*time.Minute {
			delete(l.buckets, key)
		}
	}
	l.lastSweep = now
}

// RateLimited 构造统一的 429 APIError；details 只含可公开的 Retry-After 秒数。
func RateLimited(retryAfter time.Duration) *APIError {
	seconds := int(math.Ceil(retryAfter.Seconds()))
	if seconds < 1 {
		seconds = 1
	}
	return ErrDetails(http.StatusTooManyRequests, "rate_limited", "请求过于频繁，请稍后重试",
		map[string]any{"retryAfterSeconds": seconds})
}

// WriteRateLimited 写入 429 与 Retry-After 头；错误体仍是统一错误外壳。
func WriteRateLimited(w http.ResponseWriter, r *http.Request, retryAfter time.Duration) {
	seconds := int(math.Ceil(retryAfter.Seconds()))
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	WriteError(w, r, RateLimited(retryAfter))
}
