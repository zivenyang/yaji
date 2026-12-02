package httpx

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRateLimiterBurstAndRefill(t *testing.T) {
	rl := NewRateLimiter(60) // 60/min = 1/s，容量 60
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 60; i++ {
		if ok, _ := rl.AllowAt("ip:1", base); !ok {
			t.Fatalf("容量内第 %d 次应允许", i+1)
		}
	}
	ok, retry := rl.AllowAt("ip:1", base)
	if ok {
		t.Fatal("超过容量的第 61 次必须拒绝")
	}
	if retry < time.Second || retry > 2*time.Second {
		t.Fatalf("Retry-After 应约 1s，实际 %v", retry)
	}
	// 其他 key 不受影响。
	if ok, _ := rl.AllowAt("ip:2", base); !ok {
		t.Fatal("不同 key 必须独立分桶")
	}
	// 1 秒后补充 1 个令牌。
	if ok, _ := rl.AllowAt("ip:1", base.Add(time.Second)); !ok {
		t.Fatal("补充令牌后应允许一次")
	}
	if ok, _ := rl.AllowAt("ip:1", base.Add(time.Second)); ok {
		t.Fatal("同一秒内第二次不应放行")
	}
}

func TestRateLimiterDisabled(t *testing.T) {
	rl := NewRateLimiter(0)
	for i := 0; i < 100; i++ {
		if ok, _ := rl.Allow("ip:1"); !ok {
			t.Fatal("禁用时限流不应拦截")
		}
	}
	var nilLimiter *RateLimiter
	if ok, _ := nilLimiter.Allow("x"); !ok {
		t.Fatal("nil 限流器不应 panic 且应放行")
	}
}

func TestRateLimiterSweep(t *testing.T) {
	rl := NewRateLimiter(10)
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	rl.AllowAt("old", base)
	rl.AllowAt("new", base.Add(11*time.Minute))
	rl.mu.Lock()
	_, oldKept := rl.buckets["old"]
	rl.mu.Unlock()
	if oldKept {
		t.Fatal("空闲超过 10 分钟的桶应被清理")
	}
}

func TestWriteRateLimited(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
	WriteRateLimited(rec, req, 2*time.Second)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("状态码应为 429，实际 %d", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != "2" {
		t.Fatalf("Retry-After 应为 2，实际 %q", got)
	}
	if ct := rec.Header().Get("Content-Type"); ct == "" {
		t.Fatal("应返回 JSON Content-Type")
	}
}
