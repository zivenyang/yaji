package api

// MCP 认证边界负控（复评 P1-08）：只接受 Bearer；Web Cookie 会话不得进入 MCP。

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"yaji/internal/auth"
	"yaji/internal/config"
)

func TestMCPAuthenticatorRejectsCookieAndMissing(t *testing.T) {
	authFn := MCPAuthenticator(auth.New(nil, &config.Config{}))
	// 完全无凭证 → 401。
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{}`))
	if _, ae := authFn(req); ae == nil || ae.Code != "invalid_token" {
		t.Fatalf("无凭证 MCP 必须 401 invalid_token，实际 %+v", ae)
	}
	// 只有 Web Cookie 会话 Token → 仍然 401（不得用 Cookie 推导身份/scope）。
	req = httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{}`))
	req.AddCookie(&http.Cookie{Name: auth.CookieSession, Value: "web-session-token"})
	if _, ae := authFn(req); ae == nil || ae.Code != "invalid_token" {
		t.Fatalf("Cookie-only MCP 必须 401，实际 %+v", ae)
	}
	// 非 Bearer Authorization → 401 unauthorized（不尝试 Cookie 回退）。
	req = httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Basic dXNlcjpwYXNz")
	req.AddCookie(&http.Cookie{Name: auth.CookieSession, Value: "web-session-token"})
	if _, ae := authFn(req); ae == nil || ae.Code != "unauthorized" {
		t.Fatalf("非 Bearer Authorization 必须 401 unauthorized，实际 %+v", ae)
	}
}
