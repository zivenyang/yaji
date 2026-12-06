package oauth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"yaji/internal/config"
)

func testLoopbackServer() *Server {
	return &Server{Cfg: &config.Config{PublicOrigin: "http://localhost:18080"}}
}

func TestCanonicalResourceLoopbackAlias(t *testing.T) {
	s := testLoopbackServer()
	cases := []struct {
		raw  string
		want string
		ok   bool
	}{
		{"", "http://localhost:18080", true},
		{"http://localhost:18080", "http://localhost:18080", true},
		{"http://localhost:18080/", "http://localhost:18080", true},
		{"http://localhost:18080/mcp", "http://localhost:18080/mcp", true},
		// 同 scheme、同端口的 loopback 别名归一为 canonical origin。
		{"http://127.0.0.1:18080", "http://localhost:18080", true},
		{"http://127.0.0.1:18080/mcp", "http://localhost:18080/mcp", true},
		{"http://127.1.2.3:18080/mcp", "http://localhost:18080/mcp", true},
		{"http://[::1]:18080/mcp", "http://localhost:18080/mcp", true},
		// 端口/scheme/路径/主机不一致一律拒绝。
		{"http://127.0.0.1:18081/mcp", "", false},
		{"https://127.0.0.1:18080/mcp", "", false},
		{"http://[::1]:18081/mcp", "", false},
		{"http://example.com:18080/mcp", "", false},
		{"http://localhost:18080/other", "", false},
		{"http://127.0.0.1:18080/mcp?x=1", "", false},
		{"http://user@127.0.0.1:18080/mcp", "", false},
	}
	for _, tc := range cases {
		got, ok := s.canonicalResource(tc.raw)
		if ok != tc.ok || (tc.ok && got != tc.want) {
			t.Fatalf("canonicalResource(%q) = (%q,%v)，期望 (%q,%v)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}

// 生产域名不接受 loopback 别名，受信 resource 集合保持不变。
func TestCanonicalResourceProductionRejectsLoopbackAlias(t *testing.T) {
	s := testServer() // https://yaji.example.com
	if got, ok := s.canonicalResource("https://127.0.0.1:443/mcp"); ok {
		t.Fatalf("生产实例不应接受 loopback 别名，实际归一为 %q", got)
	}
}

func TestInvalidTargetMessageNamesCanonicalOrigin(t *testing.T) {
	s := testLoopbackServer()
	msg := s.invalidTargetMessage()
	if !strings.Contains(msg, "http://localhost:18080") || !strings.Contains(msg, "http://localhost:18080/mcp") {
		t.Fatalf("invalid_target 说明应包含 canonical origin 及 /mcp：%q", msg)
	}
}

func TestAuthorizeRedirectsLoopbackAliasToCanonical(t *testing.T) {
	s := testLoopbackServer()
	called := 0
	h := s.withCanonicalOriginRedirect(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		w.WriteHeader(http.StatusOK)
	}))
	do := func(method, host, target string) *httptest.ResponseRecorder {
		called = 0
		req := httptest.NewRequest(method, target, nil)
		req.Host = host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	rec := do(http.MethodGet, "127.0.0.1:18080", "/oauth/authorize?client_id=c&state=s")
	if rec.Code != http.StatusPermanentRedirect {
		t.Fatalf("loopback 别名访问授权页应 308 到 canonical，实际 %d", rec.Code)
	}
	want := "http://localhost:18080/oauth/authorize?client_id=c&state=s"
	if got := rec.Header().Get("Location"); got != want {
		t.Fatalf("Location = %q，期望 %q", got, want)
	}
	if called != 0 {
		t.Fatal("重定向后不应再进入业务 handler")
	}

	for _, tc := range []struct {
		name   string
		method string
		host   string
		target string
	}{
		{"canonical 自身不重定向", http.MethodGet, "localhost:18080", "/oauth/authorize?client_id=c"},
		{"端口不一致不重定向", http.MethodGet, "127.0.0.1:18081", "/oauth/authorize?client_id=c"},
		{"非授权页不重定向", http.MethodGet, "127.0.0.1:18080", "/oauth/token"},
		{"POST 不重定向", http.MethodPost, "127.0.0.1:18080", "/oauth/authorize"},
	} {
		rec := do(tc.method, tc.host, tc.target)
		if rec.Code != http.StatusOK || called != 1 {
			t.Fatalf("%s：期望直接进入业务 handler，实际 status=%d called=%d", tc.name, rec.Code, called)
		}
	}
}
