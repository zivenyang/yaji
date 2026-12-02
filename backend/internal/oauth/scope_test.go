package oauth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"yaji/internal/auth"
	"yaji/internal/config"
	"yaji/internal/httpx"
	"yaji/internal/model"
)

func TestIntersectScopeList(t *testing.T) {
	got := intersectScopeList([]string{"a", "b", "c"}, map[string]bool{"a": true, "c": true}, map[string]bool{"c": true, "a": true})
	if strings.Join(got, ",") != "a,c" {
		t.Fatalf("交集/顺序错误: %v", got)
	}
	if len(intersectScopeList(nil, map[string]bool{"a": true})) != 0 {
		t.Fatal("空请求应为空交集")
	}
}

// TestIntersectRequestedScopes 覆盖 grant 交集：客户端注册范围 + 浏览器会话角色。
func TestIntersectRequestedScopes(t *testing.T) {
	member := &auth.Actor{User: model.User{ID: "u1", Role: "member", Status: "active"}, AuthType: auth.AuthCookie}
	admin := &auth.Actor{User: model.User{ID: "u2", Role: "admin", Status: "active"}, AuthType: auth.AuthCookie}
	clientAll := strings.Join(SupportedScopes, " ")
	clientLimited := auth.ScopeRead + " " + auth.ScopeSocial

	// 客户端只注册 read/social：请求 publish 必须拒绝（不得扩大注册范围）。
	if _, ok := intersectRequestedScopes([]string{auth.ScopeRead, auth.ScopePublish}, clientLimited, member); ok {
		t.Fatal("超出客户端注册 scope 应被拒绝")
	}
	// member 请求 admin：交集丢弃 admin（角色不能推导 grant）。
	got, ok := intersectRequestedScopes([]string{auth.ScopeRead, auth.ScopeAdmin}, clientAll, member)
	if !ok || strings.Join(got, ",") != auth.ScopeRead {
		t.Fatalf("member 的 admin scope 应被丢弃: ok=%v got=%v", ok, got)
	}
	// admin 请求 admin：保留。
	got, ok = intersectRequestedScopes([]string{auth.ScopeRead, auth.ScopeAdmin}, clientAll, admin)
	if !ok || strings.Join(got, ",") != auth.ScopeRead+","+auth.ScopeAdmin {
		t.Fatalf("admin 的 admin scope 应保留: ok=%v got=%v", ok, got)
	}
}

// TestOAuthEntryRateLimit 验证注册/授权登录/token 兑换入口限流：
// 超限 429 + rate_limited + Retry-After；GET 与不同 IP 不误伤。
func TestOAuthEntryRateLimit(t *testing.T) {
	cfg := &config.Config{RateLimitEnabled: true}
	s := &Server{Cfg: cfg}
	s.SetRateLimiter(httpx.NewRateLimiter(2))
	h := s.withRateLimit(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	serve := func(method, path, ip string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, nil)
		req.RemoteAddr = ip + ":1234"
		h.ServeHTTP(rec, req)
		return rec
	}
	for i := 0; i < 2; i++ {
		if rec := serve(http.MethodPost, "/oauth/register", "10.0.0.1"); rec.Code != http.StatusOK {
			t.Fatalf("注册阈值内第 %d 次不应 429，实际 %d", i+1, rec.Code)
		}
	}
	rec := serve(http.MethodPost, "/oauth/token", "10.0.0.1")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("OAuth 入口超限应 429，实际 %d", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("429 必须带 Retry-After")
	}
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body["error"] != "rate_limited" {
		t.Fatalf("错误体应为 rate_limited: %+v", body)
	}
	// GET 授权页不计入限流。
	if rec := serve(http.MethodGet, "/oauth/authorize", "10.0.0.1"); rec.Code != http.StatusOK {
		t.Fatalf("GET /oauth/authorize 不应被 429: %d", rec.Code)
	}
	// 其他 IP 独立桶。
	other := serve(http.MethodPost, "/oauth/register", "10.0.0.2")
	if other.Code == http.StatusTooManyRequests {
		t.Fatal("不同 IP 不应共享限流桶")
	}
}
