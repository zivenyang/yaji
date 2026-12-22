package api

// 安全响应头与限流中间件单元测试（P4 安全基线）：
//   - CSP/nosniff/Referrer-Policy/Permissions-Policy 全局存在；
//   - HSTS 仅在 public + https 下发；
//   - /api 默认 private,no-store，策略 handler 可覆盖为公共短缓存；
//   - 登录/注册/上传/Registry 查询超额返回 429 rate_limited + Retry-After。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"yaji/internal/config"
	"yaji/internal/httpx"
	"yaji/internal/policy"
)

func testCfg() *config.Config {
	return &config.Config{
		InstanceID:       "test",
		Mode:             "intranet",
		PublicOrigin:     "http://127.0.0.1:8088",
		PreviewBaseURL:   "http://127.0.0.1:8089",
		CookieSecure:     false,
		RateLimitEnabled: true,
		TrustedProxyCIDRs: []string{
			"127.0.0.1/32", "::1/128", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16",
		},
	}
}

func TestSecurityHeadersPresent(t *testing.T) {
	cfg := testCfg()
	h := SecurityHeaders(cfg, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	header := rec.Header()
	if got := header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options 应为 nosniff，实际 %q", got)
	}
	if got := header.Get("Referrer-Policy"); got != "strict-origin-when-cross-origin" {
		t.Fatalf("Referrer-Policy 错误: %q", got)
	}
	if got := header.Get("Permissions-Policy"); !strings.Contains(got, "camera=()") || !strings.Contains(got, "geolocation=()") {
		t.Fatalf("Permissions-Policy 错误: %q", got)
	}
	csp := header.Get("Content-Security-Policy")
	for _, needle := range []string{
		"default-src 'self'", "frame-ancestors 'none'", "object-src 'none'",
		"frame-src 'self' http://127.0.0.1:8089", "form-action 'self'",
	} {
		if !strings.Contains(csp, needle) {
			t.Fatalf("CSP 缺少 %q：%q", needle, csp)
		}
	}
	if header.Get("Strict-Transport-Security") != "" {
		t.Fatal("intranet/http 不应下发 HSTS")
	}
}

func TestSecurityHeadersHSTSOnlyPublicHTTPS(t *testing.T) {
	cfg := testCfg()
	cfg.Mode = "public"
	cfg.PublicOrigin = "https://yaji.example.com"
	cfg.PreviewBaseURL = "https://preview.example.com"
	cfg.CookieSecure = true
	h := SecurityHeaders(cfg, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/auth/session", nil))
	if got := rec.Header().Get("Strict-Transport-Security"); !strings.Contains(got, "max-age=31536000") {
		t.Fatalf("public+https 应下发 HSTS，实际 %q", got)
	}

	// public + http（仅危险开关隔离验收）不下发 HSTS。
	cfg.PublicOrigin = "http://127.0.0.1:8088"
	rec = httptest.NewRecorder()
	SecurityHeaders(cfg, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := rec.Header().Get("Strict-Transport-Security"); got != "" {
		t.Fatalf("http 不应下发 HSTS，实际 %q", got)
	}
}

func TestSecurityHeadersDefaultAPINoStoreAndPolicyOverride(t *testing.T) {
	cfg := testCfg()
	// 未设置缓存策略的 API handler：默认 private,no-store。
	rec := httptest.NewRecorder()
	SecurityHeaders(cfg, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "not_found", "不存在"))
	})).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/works/unknown", nil))
	if cc := rec.Header().Get("Cache-Control"); cc != string(policy.CachePrivateNoStore) {
		t.Fatalf("错误/私有 API 默认应 %q，实际 %q", policy.CachePrivateNoStore, cc)
	}
	// 明确公共缓存的 handler 可以覆盖。
	rec = httptest.NewRecorder()
	SecurityHeaders(cfg, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.SetCache(w, string(policy.CachePublic30s), "")
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
	})).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/works", nil))
	if cc := rec.Header().Get("Cache-Control"); cc != string(policy.CachePublic30s) {
		t.Fatalf("公开缓存 handler 应覆盖默认值，实际 %q", cc)
	}
}

func TestRateLimitMiddlewareLogin(t *testing.T) {
	cfg := testCfg()
	cfg.RateLimitLoginPerMin = 2
	s := &Server{Cfg: cfg}
	s.initRateLimiters()
	handler := s.rateLimitMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
	}))
	call := func(ip string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/auth/oidc/start", nil)
		req.RemoteAddr = ip + ":54321"
		handler.ServeHTTP(rec, req)
		return rec
	}
	for i := 0; i < 2; i++ {
		if rec := call("10.0.0.1"); rec.Code != http.StatusOK {
			t.Fatalf("阈值内第 %d 次应 200，实际 %d", i+1, rec.Code)
		}
	}
	rec := call("10.0.0.1")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("超限应 429，实际 %d", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got == "" || got == "0" {
		t.Fatalf("429 必须带 Retry-After，实际 %q", got)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("429 响应不是 JSON: %v", err)
	}
	errObj, _ := body["error"].(map[string]any)
	if errObj["code"] != "rate_limited" {
		t.Fatalf("错误码应为 rate_limited，实际 %+v", errObj)
	}
	// 其他 IP 不受影响。
	if rec := call("10.0.0.2"); rec.Code != http.StatusOK {
		t.Fatalf("其他 IP 不应被限，实际 %d", rec.Code)
	}
}

func TestRateLimitMiddlewareReadHeavyPaths(t *testing.T) {
	cfg := testCfg()
	cfg.RateLimitReadPerMin = 1
	cfg.RateLimitUploadPerMin = 1
	s := &Server{Cfg: cfg}
	s.initRateLimiters()
	handler := s.rateLimitMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	serve := func(method, path, ip string) int {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, nil)
		req.RemoteAddr = ip + ":1234"
		handler.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := serve(http.MethodGet, "/api/registry/packages/@owner/slug", "10.1.0.1"); code != http.StatusOK {
		t.Fatalf("Registry 首次查询应 200，实际 %d", code)
	}
	if code := serve(http.MethodGet, "/api/registry/packages/@owner/slug", "10.1.0.1"); code != http.StatusTooManyRequests {
		t.Fatalf("Registry 超限应 429，实际 %d", code)
	}
	if code := serve(http.MethodGet, "/api/works/wk_1/stats", "10.1.0.1"); code != http.StatusTooManyRequests {
		t.Fatalf("统计查询共用读桶应 429，实际 %d", code)
	}
	// 上传创建走独立桶：读桶超限不影响。
	if code := serve(http.MethodPost, "/api/transfers/uploads", "10.1.0.1"); code != http.StatusOK {
		t.Fatalf("上传创建应走独立桶，实际 %d", code)
	}
	if code := serve(http.MethodPost, "/api/transfers/uploads", "10.1.0.1"); code != http.StatusTooManyRequests {
		t.Fatalf("上传超限应 429，实际 %d", code)
	}
	// 普通 GET 不在限流范围。
	if code := serve(http.MethodGet, "/api/works", "10.1.0.1"); code != http.StatusOK {
		t.Fatalf("普通发现查询不应被限，实际 %d", code)
	}
}

func TestRateLimitDisabled(t *testing.T) {
	cfg := testCfg()
	cfg.RateLimitEnabled = false
	cfg.RateLimitLoginPerMin = 1
	s := &Server{Cfg: cfg}
	s.initRateLimiters()
	handler := s.rateLimitMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	for i := 0; i < 5; i++ {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/auth/oidc/start", nil)
		req.RemoteAddr = "10.9.0.1:1234"
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("禁用限流时第 %d 次应 200，实际 %d", i+1, rec.Code)
		}
	}
}

// TestMCPRequestRateLimit 验证 /mcp 传输层限流（认证前按 IP）：
// POST /mcp 超额 429 rate_limited + Retry-After；GET 等方法不误伤；禁用时不限。
func TestMCPRequestRateLimit(t *testing.T) {
	cfg := testCfg()
	cfg.RateLimitMCPPerMin = 2
	h := MCPRequestRateLimit(cfg, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": 1,
			"result": map[string]any{"tools": []any{}}})
	}))
	post := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		req.RemoteAddr = "10.20.0.1:9999"
		h.ServeHTTP(rec, req)
		return rec
	}
	for i := 0; i < 2; i++ {
		if rec := post(); rec.Code != http.StatusOK {
			t.Fatalf("MCP 阈值内第 %d 次应 200（tools/list/tools/call 不误伤），实际 %d", i+1, rec.Code)
		}
	}
	rec := post()
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("MCP 超限应 429，实际 %d", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("MCP 429 必须带 Retry-After")
	}
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	errObj, _ := body["error"].(map[string]any)
	if errObj["code"] != "rate_limited" {
		t.Fatalf("MCP 429 错误码应为 rate_limited: %+v", errObj)
	}
	// 非 POST 不经过该桶（由 mcp.Handler 返回 405）。
	rec = httptest.NewRecorder()
	getReq := httptest.NewRequest(http.MethodGet, "/mcp", nil)
	getReq.RemoteAddr = "10.20.0.1:9999"
	MCPRequestRateLimit(cfg, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusMethodNotAllowed)
	})).ServeHTTP(rec, getReq)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /mcp 不应被限流中间件改写，实际 %d", rec.Code)
	}
	// 禁用限流时全部放行。
	cfg.RateLimitEnabled = false
	disabled := MCPRequestRateLimit(cfg, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	for i := 0; i < 5; i++ {
		rec = httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		req.RemoteAddr = "10.20.0.1:9999"
		disabled.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("禁用限流时 MCP 第 %d 次应 200，实际 %d", i+1, rec.Code)
		}
	}
}

// TestRateLimitTrustedProxyBuckets 验证 X-Forwarded-For 只在可信反代下参与分桶：
// 可信代理后不同真实 IP 独立分桶；公网直连伪造 XFF 不改变分桶（仍按 RemoteAddr）。
func TestRateLimitTrustedProxyBuckets(t *testing.T) {
	cfg := testCfg() // 默认信任回环/RFC1918
	cfg.RateLimitLoginPerMin = 1
	s := &Server{Cfg: cfg}
	s.initRateLimiters()
	handler := s.rateLimitMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	serve := func(remote, xff string) int {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/auth/oidc/start", nil)
		req.RemoteAddr = remote
		if xff != "" {
			req.Header.Set("X-Forwarded-For", xff)
		}
		handler.ServeHTTP(rec, req)
		return rec.Code
	}
	// 可信 nginx（172.x）：真实 IP 独立分桶。
	if code := serve("172.17.0.2:5555", "198.51.100.1"); code != http.StatusOK {
		t.Fatalf("可信代理真实 IP1 首次应 200，实际 %d", code)
	}
	if code := serve("172.17.0.2:5555", "198.51.100.2"); code != http.StatusOK {
		t.Fatalf("可信代理真实 IP2 应独立分桶 200，实际 %d", code)
	}
	if code := serve("172.17.0.2:5555", "198.51.100.1"); code != http.StatusTooManyRequests {
		t.Fatalf("可信代理真实 IP1 超限应 429，实际 %d", code)
	}
	// 公网直连：XFF 是伪造的，按 RemoteAddr 分桶。
	if code := serve("203.0.113.9:1234", "198.51.100.1"); code != http.StatusOK {
		t.Fatalf("公网直连首次应 200，实际 %d", code)
	}
	if code := serve("203.0.113.9:1234", "198.51.100.2"); code != http.StatusTooManyRequests {
		t.Fatalf("公网直连伪造不同 XFF 仍应共用 RemoteAddr 桶（429），实际 %d", code)
	}
}

// TestMCPRateLimitTrustedProxy 验证 /mcp 传输层限流同样使用可信反代解析。
func TestMCPRateLimitTrustedProxy(t *testing.T) {
	cfg := testCfg()
	cfg.RateLimitMCPPerMin = 1
	h := MCPRequestRateLimit(cfg, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	serve := func(remote, xff string) int {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		req.RemoteAddr = remote
		if xff != "" {
			req.Header.Set("X-Forwarded-For", xff)
		}
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := serve("172.17.0.2:5555", "198.51.100.1"); code != http.StatusOK {
		t.Fatalf("MCP 可信代理真实 IP1 首次应 200，实际 %d", code)
	}
	if code := serve("172.17.0.2:5555", "198.51.100.2"); code != http.StatusOK {
		t.Fatalf("MCP 可信代理真实 IP2 应独立分桶，实际 %d", code)
	}
	if code := serve("172.17.0.2:5555", "198.51.100.1"); code != http.StatusTooManyRequests {
		t.Fatalf("MCP 真实 IP1 超限应 429，实际 %d", code)
	}
}
