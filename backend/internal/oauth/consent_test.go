package oauth

// 授权页同意/拒绝的响应模式回归：
//   - 授权页脚本以同源 fetch 提交时返回 200 JSON（redirect_url），由页面做
//     顶层导航，避免 CSP form-action 拦截跨源 callback 重定向；
//   - 普通表单/API 提交保持 302，不改变既有客户端与验收脚本语义；
//   - fetch 模式错误返回 JSON 且不重设 consent cookie，页面可在原表单重试。

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"yaji/internal/model"
)

func TestConsentRedirectModes(t *testing.T) {
	redirect := "http://localhost:8000/callback?existing=1"
	params := map[string]string{"code": "abc", "state": "s1"}

	t.Run("fetch", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/oauth/authorize", nil)
		req.Header.Set(consentFetchHeader, consentFetchValue)
		rec := httptest.NewRecorder()
		consentRedirect(rec, req, redirect, params)
		if rec.Code != http.StatusOK {
			t.Fatalf("fetch 模式应 200，实际 %d：%s", rec.Code, rec.Body.String())
		}
		if loc := rec.Header().Get("Location"); loc != "" {
			t.Fatalf("fetch 模式不应返回 302 Location：%q", loc)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("回调地址含授权码，必须 no-store，实际 %q", cc)
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("fetch 响应不是 JSON：%v（%s）", err, rec.Body.String())
		}
		got, err := url.Parse(body["redirect_url"])
		if err != nil || got.Host != "localhost:8000" || got.Path != "/callback" {
			t.Fatalf("redirect_url 错误：%q（%v）", body["redirect_url"], err)
		}
		if got.Query().Get("code") != "abc" || got.Query().Get("state") != "s1" || got.Query().Get("existing") != "1" {
			t.Fatalf("redirect_url 参数未合并：%q", rawQuery(got))
		}
	})

	t.Run("form", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/oauth/authorize", nil)
		rec := httptest.NewRecorder()
		consentRedirect(rec, req, redirect, params)
		if rec.Code != http.StatusFound {
			t.Fatalf("普通表单应保持 302，实际 %d", rec.Code)
		}
		loc, err := url.Parse(rec.Header().Get("Location"))
		if err != nil || loc.Query().Get("code") != "abc" || loc.Query().Get("existing") != "1" {
			t.Fatalf("302 Location 错误：%q（%v）", rec.Header().Get("Location"), err)
		}
		if strings.Contains(rec.Body.String(), "redirect_url") {
			t.Fatalf("普通表单不应返回 JSON 回调：%s", rec.Body.String())
		}
	})

	t.Run("invalid-redirect", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/oauth/authorize", nil)
		req.Header.Set(consentFetchHeader, consentFetchValue)
		rec := httptest.NewRecorder()
		consentRedirect(rec, req, "://bad", params)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("非法回调应 400，实际 %d", rec.Code)
		}
	})
}

func rawQuery(u *url.URL) string {
	if u == nil {
		return ""
	}
	return u.RawQuery
}

// TestIsConsentFetch 只认授权页脚本的精确标记，避免普通表单请求被误判。
func TestIsConsentFetch(t *testing.T) {
	cases := []struct {
		header string
		want   bool
	}{
		{"", false},
		{"navigate", true},
		{"NAVIGATE", false},
		{"json", false},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodPost, "/oauth/authorize", nil)
		if tc.header != "" {
			req.Header.Set(consentFetchHeader, tc.header)
		}
		if got := isConsentFetch(req); got != tc.want {
			t.Fatalf("isConsentFetch(%q) = %v，期望 %v", tc.header, got, tc.want)
		}
	}
}

// TestAuthorizeTemplateConsentScript 授权页必须同时保留同源表单回退和
// fetch 提交脚本；脚本固定同源凭据并带显式模式头。
func TestAuthorizeTemplateConsentScript(t *testing.T) {
	var buf bytes.Buffer
	err := authorizeTmpl.Execute(&buf, authorizePageData{
		ClientName: "示例客户端", Scopes: []string{"yaji:read"}, SignedState: "signed-state", LoggedIn: true,
	})
	if err != nil {
		t.Fatalf("渲染授权页失败：%v", err)
	}
	page := buf.String()
	for _, needle := range []string{
		`<form method="post" action="/oauth/authorize">`,
		`name="state_token" value="signed-state"`,
		`name="decision" value="approve"`,
		`name="decision" value="deny"`,
		"X-Yaji-Consent-Mode",
		"window.location.assign",
		"credentials: 'same-origin'",
		"event.preventDefault()",
	} {
		if !strings.Contains(page, needle) {
			t.Fatalf("授权页缺少 %q", needle)
		}
	}
}

// TestRenderAuthorizeErrorFetchMode 登录失败等错误在 fetch 模式返回可展示的
// JSON，且不重签 state/重设 consent cookie（否则原表单 state_token 会失配）。
func TestRenderAuthorizeErrorFetchMode(t *testing.T) {
	s := testServer()
	req := httptest.NewRequest(http.MethodPost, "/oauth/authorize", nil)
	req.Header.Set(consentFetchHeader, consentFetchValue)
	rec := httptest.NewRecorder()
	s.renderAuthorizeError(rec, req, &model.OAuthClient{ClientName: "c"},
		&authorizeState{Scopes: []string{"yaji:read"}}, "账号或密码不正确")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("fetch 模式错误应 400，实际 %d", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("错误响应不是 JSON：%v", err)
	}
	if body["error"] != "consent_failed" || body["error_description"] != "账号或密码不正确" {
		t.Fatalf("错误体不符：%+v", body)
	}
	if cookies := rec.Header().Values("Set-Cookie"); len(cookies) != 0 {
		t.Fatalf("fetch 错误不应重设 cookie：%v", cookies)
	}
}
