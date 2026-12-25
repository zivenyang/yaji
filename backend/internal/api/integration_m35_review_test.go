package api_test

import (
	"net/http"
	"net/url"
	"regexp"
	"testing"

	"yaji/internal/ids"
)

// Drive both redirects in one browser. Never include the redirect or
// authorization response in a test failure.
func (m *m35Peer) callbackFor(t *testing.T, c *testClient, provider, sub string, withoutIssuer bool) (int, http.Header, []byte) {
	t.Helper()
	target := "/works/example?version=version-1#read"
	code, h, _ := c.do("GET", "/api/auth/oidc/start?provider="+provider+"&return_to="+url.QueryEscape(target), nil, "", nil)
	if code != 302 {
		t.Fatal("start", code)
	}
	code, h, _ = c.do("GET", h.Get("Location")+"&test_sub="+url.QueryEscape(sub), nil, "", nil)
	if code != 302 {
		t.Fatal("authorization", code)
	}
	callback, err := url.Parse(h.Get("Location"))
	if err != nil {
		t.Fatal("invalid callback")
	}
	if withoutIssuer {
		q := callback.Query()
		q.Del("iss")
		callback.RawQuery = q.Encode()
	}
	return c.do("GET", callback.String(), nil, "", nil)
}

func TestM35WebProviderCount(t *testing.T) {
	e := standalone(t)
	m := e.sources(t, true)
	c := e.newClient()
	c.t = t
	delete(e.cfg.Providers, "partner")
	e.cfg.Providers["cloud"].WebSubjects = []string{}
	if code, _, _ := m.callbackFor(t, c, "enterprise", "Pair-A", true); code != 303 {
		t.Fatal("single web OP with delegated-only peer", code)
	}
	e.cfg.Providers["cloud"].WebSubjects = nil
	if code, _, _ := m.callbackFor(t, c, "enterprise", "Pair-A", true); code != 403 {
		t.Fatal("two web OPs require response issuer", code)
	}
	if code, _, _ := m.callbackFor(t, c, "enterprise", "Pair-A", false); code != 303 {
		t.Fatal("two web OPs with issuer", code)
	}
}

func TestM35LinkedMemberSwitch(t *testing.T) {
	e := standalone(t)
	m := e.sources(t, true)
	owner := e.local(t, "register", "author", ids.Token(20), 200)
	uid := owner.userID
	for _, p := range []string{"enterprise", "cloud"} {
		if err := e.srv.Auth.MapIdentity(t.Context(), uid, p, "Pair-A", true); err != nil {
			t.Fatal(err)
		}
		code, h, _ := m.callbackFor(t, owner, p, "Pair-A", false)
		if code != 303 || h.Get("Location") != "/works/example?version=version-1#read" {
			t.Fatal("same member not returned to deep link", code)
		}
		sessionIdentity(t, owner)
		if owner.userID != uid {
			t.Fatal("member changed")
		}
	}
	other := m.web(t, "enterprise", "Pair-B", "", 303)
	for _, sub := range []string{"Pair-B", "Pair-C"} {
		code, _, page := m.callbackFor(t, owner, "enterprise", sub, false)
		matches := regexp.MustCompile(`name=state value="([^"]+)"`).FindSubmatch(page)
		if code != 200 || len(matches) != 2 {
			t.Fatal("missing switch confirmation", code)
		}
		form := url.Values{"state": {string(matches[1])}, "decision": {"cancel"}}
		code, h, _ := owner.do("POST", "/api/auth/oidc/switch", []byte(form.Encode()), "application/x-www-form-urlencoded", map[string]string{"Origin": e.origin})
		if code != 303 || h.Get("Location") != "/" {
			t.Fatal("cancel", code)
		}
		sessionIdentity(t, owner)
		if owner.userID != uid || owner.userID == other.userID {
			t.Fatal("cancel changed account")
		}
	}
	e.checkCount(t, "select count(*) from users", 2)
}

func TestM35RegistrationContinuation(t *testing.T) {
	e := standalone(t)
	c := e.newClient()
	c.t = t
	redirect := "http://127.0.0.1:53682/callback"
	client := registerConsentClient(t, c, redirect, "yaji:read")
	path := consentAuthorizeURL(client, redirect, "outer", ids.Token(32), "yaji:read")
	start := func() string {
		code, h, _ := c.do("GET", path, nil, "", nil)
		u, err := url.Parse(h.Get("Location"))
		if err != nil || code != 303 || u.Query().Get("login_continue") == "" {
			t.Fatal("resume start", code)
		}
		return u.Query().Get("login_continue")
	}
	input := object{"username": "author", "password": ids.Token(20), "continue": start()}
	submit := func(c *testClient, want int) {
		t.Helper()
		code, out, _ := c.json("POST", "/api/auth/local/register", input, map[string]string{"Origin": e.origin})
		if code != want || want == 200 && out["redirect"] != path {
			t.Fatal("registration", code)
		}
		if want != 200 {
			for _, table := range []string{"users", "user_credentials", "user_identities", "sessions", "operations", "audit"} {
				e.checkCount(t, "select count(*) from "+table, 0)
			}
		}
	}
	if _, err := e.store.Exec(t.Context(), "update oidc_transactions set expires_at=now()-interval '1 second'"); err != nil {
		t.Fatal(err)
	}
	submit(c, 409)
	input["continue"] = start()
	other := e.newClient()
	other.t = t
	submit(other, 409)
	submit(c, 200)
	e.checkCount(t, "select count(*) from users", 1)
	e.checkCount(t, "select count(*) from sessions", 1)
	e.checkCount(t, "select count(*) from oidc_transactions", 1)
}

func TestM35IdentityTransition(t *testing.T) {
	e := standalone(t)
	m := e.sources(t, true)
	ctx := t.Context()
	p := e.cfg.Providers["cloud"]
	direct := p.Direct
	p.Direct = nil
	first := m.web(t, "cloud", "Pair-A", "", 303)
	uid := first.userID
	work := first.createWork("transition", "site")
	access, _, _ := oauthFlowMCP(t, first, "http://127.0.0.1:53682/callback", "yaji:read")
	e.ping(t, access, 200)
	bind := e.srv.Auth.MapIdentity
	if bind(ctx, uid, "cloud", "Pair-B", true) != nil || bind(ctx, uid, "cloud", "Pair-B", false) != nil {
		t.Fatal("prepare disabled binding")
	}
	change := e.srv.Auth.TransitionIdentity
	if change(ctx, uid, "cloud", p.Issuer, "Pair-A", "oidc", "direct") == nil {
		t.Fatal("ignored target configuration")
	}
	p.Direct = direct
	m.web(t, "cloud", "Pair-A", "", 403)
	if change(ctx, "another", "cloud", p.Issuer, "Pair-A", "oidc", "direct") == nil ||
		change(ctx, uid, "cloud", p.Issuer+"/other", "Pair-A", "oidc", "direct") == nil ||
		change(ctx, uid, "cloud", p.Issuer, "Pair-A", "oiam", "direct") == nil ||
		bind(ctx, uid, "cloud", "Pair-A", true) == nil {
		t.Fatal("invalid transition accepted")
	}
	for _, sub := range []string{"Pair-A", "Pair-B"} {
		if err := change(ctx, uid, "cloud", p.Issuer, sub, "oidc", "direct"); err != nil {
			t.Fatal(err)
		}
	}
	e.checkCount(t, "select count(*) from sessions where revoked_at is null", 0)
	e.checkCount(t, "select count(*) from oauth_tokens where revoked_at is null", 0)
	e.checkCount(t, "select count(*) from user_identities where subject='Pair-B' and enabled", 0)
	m.web(t, "cloud", "Pair-B", "", 403)
	sid := ids.Token(24)
	second := m.web(t, "cloud", "Pair-A", sid, 303)
	grant := e.exchange(t, m.form(t, "Pair-A", sid, "lotus-reader"), 200, "")
	token := grant["access_token"].(string)
	page := e.delegatedCall(t, token, "yaji_list_my_works", object{})["items"].([]any)
	if grant["member_id"] != uid || second.userID != uid || len(page) != 1 || page[0].(object)["id"] != work {
		t.Fatal("ownership changed")
	}
	p.Direct = nil
	if err := change(ctx, uid, "cloud", p.Issuer, "Pair-A", "direct", "oidc"); err != nil {
		t.Fatal(err)
	}
	e.checkCount(t, "select count(*) from delegation_tokens where revoked_at is null", 0)
	if m.web(t, "cloud", "Pair-A", "", 303).userID != uid {
		t.Fatal("return transition changed member")
	}
	first.mustStatus(401, "GET", "/api/me", nil)
	e.ping(t, access, 401)
	e.checkCount(t, "select count(*) from audit where action='auth.transition' and actor_type='system'", 3)
	e.checkCount(t, "select count(*) from user_identities where retired_at is not null and not enabled", 3)
	e.checkCount(t, "select count(*) from users", 1)
}

func TestM35RestoreAdminPolicy(t *testing.T) {
	e := standalone(t)
	e.sources(t, true)
	ctx := t.Context()
	s := e.srv.Auth
	check := func(want int) {
		t.Helper()
		allowed, err := s.AdminLoginDigests(ctx)
		if err != nil || len(allowed) != want || s.HasLogin(ctx, "", "excluded") != (want > 0) {
			t.Fatal("eligible administrator bindings", len(allowed), "want", want, err)
		}
	}
	if err := s.BootstrapProvider(ctx, "cloud", "Pair-A"); err != nil {
		t.Fatal(err)
	}
	check(1)
	p := e.cfg.Providers["cloud"]
	p.WebSubjects = []string{"Pair-B"}
	check(0)
	p.WebSubjects = []string{}
	check(0)
	p.WebSubjects = nil
	direct := p.Direct
	p.Direct = nil
	check(0)
	if err := s.ManageLocal(ctx, "local-bootstrap", "curator", ids.Token(24)); err != nil {
		t.Fatal(err)
	}
	check(1)
	e.cfg.LocalLogin = false
	check(0)
	e.cfg.LocalLogin = true
	p.Direct = direct
	check(2)
	if _, err := e.store.Exec(ctx, "update user_credentials set enabled=false"); err != nil {
		t.Fatal(err)
	}
	check(1)
	if _, err := e.store.Exec(ctx, "update user_identities set enabled=false where source='direct'"); err != nil {
		t.Fatal(err)
	}
	check(0)
}
