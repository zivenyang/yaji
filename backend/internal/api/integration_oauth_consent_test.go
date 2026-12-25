package api_test

// 授权页同意提交的浏览器集成回归：
//   - 授权页脚本用同源 fetch + 显式模式头提交时，服务端返回 200 JSON
//     redirect_url（而不是 302），页面可顶层导航到跨端口 loopback callback；
//   - 不带模式头的普通表单提交仍返回 302，保持既有 CLI/验收脚本兼容；
//   - 未登录先完成平台登录，再拒绝或批准。
// 需要 YAJI_TEST_DATABASE_URL + YAJI_TEST_S3_ENDPOINT（缺失时继承集成测试跳过口径）。

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
)

const consentFetchMarker = "X-Yaji-Consent-Mode"

func registerConsentClient(t *testing.T, c *testClient, redirect, scope string) string {
	t.Helper()
	status, out, _ := c.json(http.MethodPost, "/oauth/register", map[string]any{
		"client_name": "integration-consent", "redirect_uris": []string{redirect},
		"token_endpoint_auth_method": "none", "scope": scope,
	}, nil)
	if status != http.StatusCreated {
		t.Fatalf("OAuth 注册失败: %d %+v", status, out)
	}
	clientID, _ := out["client_id"].(string)
	if clientID == "" {
		t.Fatalf("注册响应缺少 client_id: %+v", out)
	}
	return clientID
}

// consentAuthorizeURL 构造带 PKCE S256 的授权页 URL。
func consentAuthorizeURL(clientID, redirect, state, verifier, scope string) string {
	sum := sha256.Sum256([]byte(verifier))
	query := url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect},
		"state": {state}, "code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"}, "scope": {scope},
	}
	return "/oauth/authorize?" + query.Encode()
}

func consentStateToken(t *testing.T, page []byte) string {
	t.Helper()
	m := stateTokenRe.FindSubmatch(page)
	if m == nil {
		t.Fatalf("授权页缺少 state_token")
	}
	return string(m[1])
}

func consentPost(t *testing.T, c *testClient, form url.Values, headers map[string]string) (int, http.Header, []byte) {
	t.Helper()
	return c.do(http.MethodPost, "/oauth/authorize", []byte(form.Encode()),
		"application/x-www-form-urlencoded", headers)
}

// TestOAuthConsentFetchAndFormModes 覆盖两种提交模式的端到端语义。
func TestOAuthConsentFetchAndFormModes(t *testing.T) {
	e := getEnv(t)
	user := e.register(t, "同意提交用户")
	redirect := "http://localhost:18099/callback"
	clientID := registerConsentClient(t, user, redirect, "yaji:read")
	verifier := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	scope := "yaji:read"

	// 1) 授权页脚本的 fetch 模式：200 JSON，回调地址含 code/state，无 Location。
	status, _, page := user.do(http.MethodGet, consentAuthorizeURL(clientID, redirect, "state-fetch", verifier, scope), nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("授权页失败: %d", status)
	}
	token := consentStateToken(t, page)
	form := url.Values{"state_token": {token}, "decision": {"approve"}}
	status, headers, body := consentPost(t, user, form, map[string]string{consentFetchMarker: "navigate"})
	if status != http.StatusOK {
		t.Fatalf("fetch 同意期望 200，实际 %d：%s", status, body)
	}
	if loc := headers.Get("Location"); loc != "" {
		t.Fatalf("fetch 同意不应 302: %q", loc)
	}
	if cc := headers.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("fetch 同意必须 no-store，实际 %q", cc)
	}
	var out map[string]string
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("fetch 同意响应不是 JSON: %v（%s）", err, body)
	}
	callback, err := url.Parse(out["redirect_url"])
	if err != nil {
		t.Fatalf("redirect_url 无法解析: %v", err)
	}
	if callback.Scheme != "http" || callback.Host != "localhost:18099" || callback.Path != "/callback" {
		t.Fatalf("redirect_url 指向错误: %q", out["redirect_url"])
	}
	code := callback.Query().Get("code")
	if code == "" || callback.Query().Get("state") != "state-fetch" {
		t.Fatalf("redirect_url 缺少 code/state: %q", out["redirect_url"])
	}
	tokenForm := url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect},
		"client_id": {clientID}, "code_verifier": {verifier},
	}
	if status, tok, _ := postForm(t, e.origin, "/oauth/token", tokenForm); status != http.StatusOK || tok["access_token"] == "" {
		t.Fatalf("fetch 模式授权码兑换失败: %d %+v", status, tok)
	}

	// 2) 普通表单模式：保持 302，重复既有验收脚本/CLI 语义。
	status, _, page = user.do(http.MethodGet, consentAuthorizeURL(clientID, redirect, "state-form", verifier, scope), nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("第二个授权页失败: %d", status)
	}
	form = url.Values{"state_token": {consentStateToken(t, page)}, "decision": {"approve"}}
	status, headers, _ = consentPost(t, user, form, nil)
	if status != http.StatusFound {
		t.Fatalf("普通表单同意应保持 302，实际 %d", status)
	}
	loc, err := url.Parse(headers.Get("Location"))
	if err != nil || loc.Query().Get("code") == "" || loc.Query().Get("state") != "state-form" {
		t.Fatalf("302 Location 错误: %q（%v）", headers.Get("Location"), err)
	}
}

func TestOAuthConsentAfterOIDC(t *testing.T) {
	e := getEnv(t)
	for _, decision := range []string{"approve", "deny"} {
		c := e.newClient()
		c.t = t
		redirect := "http://localhost:18099/callback"
		id := registerConsentClient(t, c, redirect, "yaji:read")
		v := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		path := consentAuthorizeURL(id, redirect, "outer", v, "yaji:read")
		status, h, _ := c.signIn(path, "11111111-1111-4111-8111-111111111111", "device-"+decision)
		if status != 303 || h.Get("Location") != path {
			t.Fatal("outer request not restored", status)
		}
		status, _, page := c.do("GET", path, nil, "", nil)
		if status != 200 {
			t.Fatal(status)
		}
		form := url.Values{"state_token": {consentStateToken(t, page)}, "decision": {decision}}
		status, h, _ = consentPost(t, c, form, nil)
		cb, _ := url.Parse(h.Get("Location"))
		if status != 302 || cb.Query().Get("state") != "outer" {
			t.Fatal("outer state", status)
		}
		if decision == "approve" {
			tokenForm := url.Values{"grant_type": {"authorization_code"}, "code": {cb.Query().Get("code")}, "redirect_uri": {redirect}, "client_id": {id}, "code_verifier": {v}}
			if status, tok, _ := postForm(t, e.origin, "/oauth/token", tokenForm); status != 200 || tok["access_token"] == nil {
				t.Fatal("token", status)
			}
		} else if cb.Query().Get("error") != "access_denied" || cb.Query().Has("code") {
			t.Fatal("deny", status)
		}
		form.Set("decision", "approve")
		if code, _, _ := consentPost(t, c, form, nil); code != 400 {
			t.Fatal("decision replay", code)
		}
	}
}
