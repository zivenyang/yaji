package auth

// 会话 Cookie 与 CSRF 边界的单元测试（P4 安全基线）：
//   - 会话 Cookie HttpOnly+SameSite=Lax，Secure 跟随配置（public 由 config 强制 true）；
//   - CSRF Cookie 可被前端脚本读取（非 HttpOnly），但写请求必须 Header/Cookie/DB 三方一致；
//   - 登录/注册/LDAP 为 CSRF 豁免（无会话）；logout 不豁免；OAuth 授权页豁免由独立流程保护。

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"yaji/internal/config"
)

func cookieByName(t *testing.T, rec *httptest.ResponseRecorder, name string) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("响应缺少 Cookie %s", name)
	return nil
}

func TestSetCookiesAttributes(t *testing.T) {
	for _, secure := range []bool{false, true} {
		cfg := &config.Config{CookieSecure: secure, SessionTTL: 24 * time.Hour}
		svc := New(nil, cfg)
		rec := httptest.NewRecorder()
		svc.SetCookies(rec, "session-token", "csrf-token")
		session := cookieByName(t, rec, CookieSession)
		if !session.HttpOnly || session.Secure != secure || session.SameSite != http.SameSiteLaxMode ||
			session.Path != "/" || session.Value != "session-token" {
			t.Fatalf("会话 Cookie 属性错误（secure=%v）：%+v", secure, session)
		}
		csrf := cookieByName(t, rec, CookieCSRF)
		if csrf.HttpOnly || csrf.Secure != secure || csrf.SameSite != http.SameSiteLaxMode ||
			csrf.Path != "/" || csrf.Value != "csrf-token" {
			t.Fatalf("CSRF Cookie 属性错误（secure=%v）：%+v", secure, csrf)
		}
		if csrf.MaxAge <= 0 || session.MaxAge <= 0 {
			t.Fatalf("Cookie 必须设置正 MaxAge: session=%d csrf=%d", session.MaxAge, csrf.MaxAge)
		}
	}
}

func TestClearCookies(t *testing.T) {
	svc := New(nil, &config.Config{SessionTTL: time.Hour})
	rec := httptest.NewRecorder()
	svc.ClearCookies(rec)
	for _, name := range []string{CookieSession, CookieCSRF} {
		c := cookieByName(t, rec, name)
		if c.Value != "" || c.MaxAge >= 0 {
			t.Fatalf("清理 Cookie %s 应为空且 MaxAge<0：%+v", name, c)
		}
	}
}

func TestCSRFRequirementMatrix(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodOptions} {
		if isUnsafeMethod(method) {
			t.Fatalf("%s 应为安全方法", method)
		}
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		if !isUnsafeMethod(method) {
			t.Fatalf("%s 必须要求 CSRF", method)
		}
	}
	exempt := []string{"/api/auth/register", "/api/auth/login", "/api/auth/ldap", "/oauth/authorize", "/oauth/token"}
	for _, path := range exempt {
		if !csrfExempt(path) {
			t.Fatalf("%s 应为 CSRF 豁免（无会话登录/授权页）", path)
		}
	}
	for _, path := range []string{
		"/api/auth/logout", "/api/works", "/api/transfers/uploads",
		"/api/me/password", "/api/works/wk_1/versions/ver_1/publish",
	} {
		if csrfExempt(path) {
			t.Fatalf("%s 不得豁免 CSRF", path)
		}
	}
}

// TestResolveBearerIgnoresCookie：MCP/Agent 入口只接受 Authorization: Bearer，
// 即使请求带有效形态的 Web Cookie 也不得推导身份/scope。
func TestResolveBearerIgnoresCookie(t *testing.T) {
	svc := New(nil, &config.Config{})
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.AddCookie(&http.Cookie{Name: CookieSession, Value: "cookie-session-token"})
	actor, ae := svc.ResolveBearer(req)
	if actor != nil || ae != nil {
		t.Fatalf("只有 Cookie 时 ResolveBearer 必须返回 (nil,nil)，实际 actor=%v err=%v", actor, ae)
	}
	req.Header.Set("Authorization", "Basic dXNlcjpwYXNz")
	if _, ae := svc.ResolveBearer(req); ae == nil || ae.Code != "unauthorized" {
		t.Fatalf("非 Bearer Authorization 必须 401 unauthorized，实际 %+v", ae)
	}
}

// TestResolveCookieSessionIgnoresBearer：OAuth 授权页/同意只接受浏览器 Cookie 会话，
// 不得用受限 Bearer 代表用户完成委托。
func TestResolveCookieSessionIgnoresBearer(t *testing.T) {
	svc := New(nil, &config.Config{})
	req := httptest.NewRequest(http.MethodGet, "/oauth/authorize", nil)
	req.Header.Set("Authorization", "Bearer some-token")
	actor, ae := svc.ResolveCookieSession(req)
	if actor != nil || ae != nil {
		t.Fatalf("只有 Bearer 时 ResolveCookieSession 必须返回 (nil,nil)，实际 actor=%v err=%v", actor, ae)
	}
}
