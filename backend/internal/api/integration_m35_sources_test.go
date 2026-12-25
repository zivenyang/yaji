package api_test

import (
	"crypto/rand"
	"crypto/rsa"
	"net/url"
	"os"
	"sync"
	"testing"
	"yaji/internal/ids"
	"yaji/internal/platform"
)

func TestM35Enterprise(t *testing.T) {
	e := standalone(t)
	m := e.sources(t, false)
	if e.cfg.DelegationEnabled() {
		t.Fatal("web-only delegation")
	}
	m.web(t, "partner", "Pair-B", "", 403)
	if err := e.srv.Auth.BootstrapProvider(t.Context(), "partner", "Pair-D"); err != nil {
		t.Fatal(err)
	}
	elevated := m.web(t, "partner", "Pair-D", "", 303)
	if elevated.mustStatus(200, "GET", "/api/me", nil)["user"].(object)["role"] != "admin" {
		t.Fatal("external bootstrap")
	}
	a := m.web(t, "enterprise", "Pair-A", "", 303)
	other := m.web(t, "enterprise", "pair-A", "", 303)
	if a.userID == other.userID {
		t.Fatal("case folded")
	}
	link := e.srv.Auth.MapIdentity
	if err := link(t.Context(), a.userID, "partner", "Pair-B", true); err != nil {
		t.Fatal(err)
	}
	b := m.web(t, "partner", "Pair-B", "", 303)
	if a.userID != b.userID || link(t.Context(), other.userID, "partner", "Pair-B", true) == nil {
		t.Fatal("binding")
	}
	if link(t.Context(), other.userID, "enterprise", "pair-A", false) == nil {
		t.Fatal("last method")
	}
	access, _, _ := oauthFlowMCP(t, b, "http://127.0.0.1:53682/callback", "yaji:read")
	e.ping(t, access, 200)
	if err := link(t.Context(), a.userID, "partner", "Pair-B", false); err != nil {
		t.Fatal(err)
	}
	e.ping(t, access, 401)
	a.mustStatus(200, "GET", "/api/me", nil)
	b.mustStatus(401, "GET", "/api/me", nil)
	e.checkCount(t, "select count(*) from sessions where platform_sid is not null or login_sid is not null or expires_at>created_at+interval '3601 seconds'", 0)
	e.checkCount(t, "select count(*) from user_credentials", 0)
	e.checkCount(t, "select count(*) from platform_subjects", 0)
}
func TestM35EnterpriseBrowser(t *testing.T) {
	if os.Getenv("YAJI_TEST_CHROME") != "1" || os.Getenv("YAJI_TEST_MCP_SDK") != "1" {
		t.Skip("needs Chrome")
	}
	e := standalone(t)
	e.sources(t, false)
	e.browserConsent(t, "", "enterprise")
}
func TestM35Direct(t *testing.T) {
	e := standalone(t)
	m := e.sources(t, true)
	ctx := t.Context()
	const id = "lotus-reader"
	const other = "other-reader"
	for i, sub := range []string{"Pair-A", "pair-A", "Pair-B"} {
		sid := ids.Token(24)
		var web *testClient
		var grant object
		webFirst := func() { web = m.web(t, "cloud", sub, sid, 303) }
		mcpFirst := func() { grant = e.exchange(t, m.form(t, sub, sid, id), 200, "") }
		switch i {
		case 0:
			webFirst()
			mcpFirst()
		case 1:
			mcpFirst()
			e.checkCount(t, "select count(*) from users", 2)
			webFirst()
		default:
			var wg sync.WaitGroup
			wg.Go(webFirst)
			wg.Go(mcpFirst)
			wg.Wait()
		}
		if web == nil || web.userID != grant["member_id"] {
			t.Fatal("identity mismatch")
		}
		token := grant["access_token"].(string)
		if e.delegatedCall(t, token, "yaji_whoami", object{})["user"].(object)["id"] != web.userID {
			t.Fatal("whoami")
		}
		if len(e.delegatedCall(t, token, "yaji_list_my_works", object{})["items"].([]any)) != 0 {
			t.Fatal("expected empty")
		}
		web.mustStatus(200, "PATCH", "/api/me/profile", object{"displayName": "same"})
		work := web.createWork("test", "site")
		page := e.delegatedCall(t, token, "yaji_list_my_works", object{})["items"].([]any)
		if len(page) != 1 || page[0].(object)["id"] != work {
			t.Fatal("private isolation")
		}
		e.checkCount(t, "select count(*) from users", i+1)
	}
	e.checkCount(t, "select count(*) from platform_subjects", 0)
	first, second := ids.Token(24), ids.Token(24)
	c := m.web(t, "cloud", "Pair-C", first, 303)
	d := m.web(t, "cloud", "Pair-C", second, 303)
	enterprise := m.web(t, "enterprise", "Pair-D", "", 303)
	if e.srv.Auth.MapIdentity(ctx, enterprise.userID, "cloud", "Pair-E", true) != nil {
		t.Fatal("enterprise binding")
	}
	m.web(t, "cloud", "Pair-E", first, 403)
	trusted := e.exchange(t, m.form(t, "Pair-E", first, id), 200, "")
	if trusted["member_id"] != enterprise.userID {
		t.Fatal("pairwise direct")
	}
	if e.srv.Auth.MapIdentity(ctx, enterprise.userID, "cloud", "Pair-C", true) == nil {
		t.Fatal("conflict")
	}
	grant := func(sid, client string) string {
		return e.exchange(t, m.form(t, "Pair-C", sid, client), 200, "")["access_token"].(string)
	}
	a, b, peer := grant(first, id), grant(second, id), grant(second, other)
	for _, request := range []object{
		{"method": "initialize", "params": object{"protocolVersion": "2025-06-18", "capabilities": object{}, "clientInfo": object{"name": id, "version": "1"}}},
		{"method": "notifications/initialized", "params": object{}}, {"method": "tools/list", "params": object{}},
		{"method": "tools/call", "params": object{"name": "yaji_list_issue_labels", "arguments": object{}}},
		{"method": "tools/call", "params": object{"name": "yaji_whoami", "arguments": object{"extra": 1}}},
	} {
		request["jsonrpc"] = "2.0"
		want := 200
		if request["method"] == "notifications/initialized" {
			want = 202
		} else {
			request["id"] = 1
		}
		if request["params"].(object)["name"] == "yaji_list_issue_labels" {
			want = 403
		}
		status, result, _ := mcpPost(t, e.origin, a, request)
		if status != want {
			t.Fatalf("direct protocol %s %d", request["method"], status)
		}
		if request["method"] == "tools/list" && len(result["result"].(object)["tools"].([]any)) != 2 {
			t.Fatal("tool set")
		}
		if request["method"] == "tools/call" && result["error"] == nil {
			t.Fatal("unexpected capability")
		}
	}
	c.createWork("first", "site")
	c.createWork("second", "site")
	page := e.delegatedCall(t, a, "yaji_list_my_works", object{"limit": 1})
	if bad, _ := mcpCallTool(t, e.origin, peer, "yaji_list_my_works", object{"cursor": page["nextCursor"]}, ""); !bad {
		t.Fatal("cross-client cursor")
	}
	third, _, _ := oauthFlowMCP(t, c, "http://127.0.0.1:53682/callback", "yaji:read")
	form := m.form(t, "Pair-C", first, id)
	form.Set("client_assertion", m.form(t, "Pair-C", first, other).Get("client_assertion"))
	e.exchange(t, form, 400, "invalid_client")
	form = m.form(t, "Pair-C", first, id)
	form.Set("resource", e.origin)
	e.exchange(t, form, 400, "invalid_target")
	form = m.form(t, "Pair-C", first, id)
	e.exchange(t, form, 200, "")
	e.exchange(t, form, 400, "invalid_client")
	m.outage.Store(true)
	e.ping(t, a, 503)
	c.mustStatus(503, "GET", "/api/me", nil)
	enterprise.mustStatus(200, "GET", "/api/me", nil)
	failed := m.form(t, "Pair-C", first, id)
	e.exchange(t, failed, 503, "temporarily_unavailable")
	m.outage.Store(false)
	e.exchange(t, failed, 400, "invalid_client")
	m.mismatch.Store(true)
	e.ping(t, a, 503)
	m.mismatch.Store(false)
	e.ping(t, a, 200)
	revoke := object{"seq": 2, "type": "login.revoked", "sub": "Pair-C", "login_sid": first}
	m.send(t, revoke, 200)
	m.send(t, revoke, 200)
	e.checkCount(t, "select count(*) from sessions where login_sid is not null and revoked_at is not null", 1)
	e.ping(t, a, 401)
	e.ping(t, b, 503)
	m.send(t, object{"seq": 1, "type": "policy.changed", "sub": "Pair-C", "policy_version": 1}, 200)
	e.ping(t, b, 200)
	e.ping(t, third, 200)
	e.ping(t, peer, 200)
	c.mustStatus(401, "GET", "/api/me", nil)
	d.mustStatus(200, "GET", "/api/me", nil)
	m.send(t, object{"seq": 3, "type": "delegation.changed", "sub": "Pair-C", "generation": 2, "client_id": id, "resource": e.origin + "/mcp"}, 200)
	e.ping(t, b, 401)
	e.ping(t, peer, 200)
	e.ping(t, third, 200)
	e.exchange(t, m.form(t, "Pair-C", second, id), 400, "invalid_grant")
	d.mustStatus(200, "POST", "/api/auth/logout", nil)
	e.ping(t, peer, 200)
	if err := e.srv.Auth.SyncSources(ctx); err != nil {
		t.Fatal(err)
	}
	m.sync(t)
	e.ping(t, b, 401)
	e.ping(t, peer, 200)
	m.send(t, object{"seq": 4, "type": "subject.changed", "sub": "Pair-C", "subject_version": 2}, 200)
	e.ping(t, third, 401)
	e.ping(t, peer, 401)
	old := trusted["access_token"].(string)
	e.ping(t, old, 200)
	delete(e.cfg.Providers["cloud"].Readers, id)
	if err := e.srv.Auth.SyncSources(ctx); err != nil {
		t.Fatal(err)
	}
	m.sync(t)
	e.ping(t, old, 401)
	if !e.srv.Auth.Reserved(ctx, id) {
		t.Fatal("removed client lost reservation")
	}
	e.exchange(t, m.form(t, "Pair-E", first, id), 400, "invalid_client")
	still := e.exchange(t, m.form(t, "Pair-E", first, other), 200, "")["access_token"].(string)
	e.ping(t, still, 200)
	revoke["sub"] = "Pair-A"
	m.send(t, revoke, 409)
	e.ping(t, still, 503)
	enterprise.mustStatus(200, "GET", "/api/me", nil)
	e.checkCount(t, "select count(*) from direct_events", 4)
}
func TestM35LocalResume(t *testing.T) {
	e := standalone(t)
	c := e.newClient()
	c.t = t
	redirect := "http://127.0.0.1:53682/callback"
	id := registerConsentClient(t, c, redirect, "yaji:read")
	path := consentAuthorizeURL(id, redirect, "outer", ids.Token(32), "yaji:read")
	status, h, _ := c.do("GET", path, nil, "", nil)
	if status != 303 {
		t.Fatal("resume", status)
	}
	u, _ := url.Parse(h.Get("Location"))
	state := u.Query().Get("login_continue")
	if !platform.Reference(state) {
		t.Fatal("missing continuation")
	}
	pass := ids.Token(20)
	if err := e.srv.Auth.ManageLocal(t.Context(), "local-create", "writer", pass); err != nil {
		t.Fatal(err)
	}
	input := object{"username": "writer", "password": pass, "continue": state}
	for _, client := range []*testClient{e.newClient(), c} {
		client.t = t
		code, out, _ := client.json("POST", "/api/auth/local/login", input, map[string]string{"Origin": e.origin})
		if client != c && code != 409 || client == c && (code != 200 || out["redirect"] != path) {
			t.Fatal("continuation binding", code)
		}
	}
}

func TestM35RotationAndBan(t *testing.T) {
	e := standalone(t)
	m := e.sources(t, true)
	ctx := t.Context()
	v := e.srv.Auth
	pass := ids.Token(24)
	if err := v.ManageLocal(ctx, "local-bootstrap", "operator", pass); err != nil {
		t.Fatal(err)
	}
	admin := e.local(t, "login", "operator", pass, 200)
	member := e.local(t, "register", "tester", pass, 200)
	if err := v.MapIdentity(ctx, member.userID, "cloud", "Pair-A", true); err != nil {
		t.Fatal(err)
	}
	sid := ids.Token(24)
	web := m.web(t, "cloud", "Pair-A", sid, 303)
	a, b := "lotus-reader", "other-reader"
	proof := m.form(t, "Pair-A", sid, a)
	first := e.exchange(t, m.form(t, "Pair-A", sid, a), 200, "")["access_token"].(string)
	second := e.exchange(t, m.form(t, "Pair-A", sid, b), 200, "")["access_token"].(string)
	reload := func() {
		if err := e.cfg.ConfigurePlatform(); err != nil {
			t.Fatal(err)
		}
		if err := v.SyncSources(ctx); err != nil {
			t.Fatal(err)
		}
		m.sync(t)
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	path := e.cfg.Trusted(a).Keys
	if err = os.WriteFile(path, testJWKS(key, "reader-1"), 0600); err != nil {
		t.Fatal(err)
	}
	reload()
	e.ping(t, first, 401)
	e.ping(t, second, 200)
	e.exchange(t, proof, 400, "invalid_client")
	m.readers[a] = key
	e.exchange(t, m.form(t, "Pair-A", sid, a), 400, "invalid_grant")
	// Advance only this fixture's registration deadline, not the host clock.
	if _, err = e.store.Exec(ctx, "update trusted_clients set valid_after=now() where client_id=$1", a); err != nil {
		t.Fatal(err)
	}
	fresh := e.exchange(t, m.form(t, "Pair-A", sid, a), 200, "")["access_token"].(string)
	e.ping(t, fresh, 200)
	web.mustStatus(200, "GET", "/api/me", nil)
	for _, action := range []string{"disable", "enable"} {
		admin.mustStatus(200, "POST", "/api/admin/members/"+member.userID+"/"+action, object{"reason": "test"})
		web.mustStatus(401, "GET", "/api/me", nil)
		member.mustStatus(401, "GET", "/api/me", nil)
		e.ping(t, second, 401)
		e.ping(t, fresh, 401)
	}
	t.Setenv("YAJI_DIRECT_ENABLED", "false")
	reload()
	if !v.Reserved(ctx, a) || e.cfg.DelegationEnabled() {
		t.Fatal("closed registration")
	}
	e.exchange(t, m.form(t, "Pair-A", sid, a), 400, "invalid_client")
	t.Setenv("YAJI_DIRECT_ENABLED", "true")
	reload()
	e.exchange(t, m.form(t, "Pair-A", sid, a), 400, "invalid_grant")
	e.ping(t, first, 401)
	admin.mustStatus(200, "GET", "/api/me", nil)
}

func TestM35DirectBrowser(t *testing.T) {
	if os.Getenv("YAJI_TEST_CHROME") != "1" || os.Getenv("YAJI_TEST_MCP_SDK") != "1" {
		t.Skip("needs Chrome and MCP SDK")
	}
	e := standalone(t)
	e.sources(t, true)
	e.browserConsent(t, "", "cloud")
	e.checkCount(t, "select count(*) from users", 1)
	e.checkCount(t, "select count(*) from delegation_tokens", 0)
}
