package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"yaji/internal/auth"
	"yaji/internal/ids"
	"yaji/internal/platform"
)

func (e *testEnv) internalPost(t *testing.T, path string, raw []byte, want int) object {
	t.Helper()
	req, _ := http.NewRequest("POST", strings.TrimSuffix(e.op.events, "/internal/v1/identity-events")+path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-ID", ids.Token(16))
	res, err := e.op.peer.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out object
	if res.StatusCode != want || res.Header.Get("Cache-Control") != "no-store" || json.NewDecoder(res.Body).Decode(&out) != nil {
		t.Fatalf("internal %s: got %d want %d", path, res.StatusCode, want)
	}
	return out
}

func TestDelegationCapabilities(t *testing.T) {
	e := getEnv(t)
	cap := contract(t)["delegation-capabilities"].(object)["request"].(object)
	cap["iss"], cap["resource"] = e.op.issuer, e.origin+"/mcp"
	raw, _ := json.Marshal(cap)
	path := platform.CapabilityPath
	e.internalPost(t, path, raw, 403)
	e.exchange(t, e.proofs(t, firstSub, firstSID), 400, "invalid_client")
	old := e.cfg.Platform
	e.cfg.Platform = e.op.m3.client
	defer func() { e.cfg.Platform = old; e.op.outage.Store(false) }()
	e.op.outage.Store(true) // capabilities must never recurse into the issuer
	if !reflect.DeepEqual(e.internalPost(t, path, raw, 200), cap) {
		t.Fatal("capabilities mismatch")
	}
	for _, extra := range []string{`"sub":"x"`, `"Client_id":"x"`, `"profile":"yaji-read-v2"`, `"extra":null`} {
		e.internalPost(t, path, []byte("{"+extra+","+string(raw[1:])), 400)
	}
	e.internalPost(t, path, bytes.Replace(raw, []byte("yaji-read-v2"), []byte("other"), 1), 403)
	res, err := http.Post(e.origin+path, "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 404 {
		t.Fatal("public internal route")
	}
}

func TestDelegationContract(t *testing.T) {
	e, m := delegationEnv(t)
	for _, raw := range contract(t)["negative"].([]any) {
		test := raw.(object)
		path := strings.Split(test["target"].(string), ".")
		switch path[0] {
		case "exchange", "assertion", "client_assertion":
		default:
			continue
		}
		form := e.proofs(t, firstSub, firstSID, func(f object) {
			dst := f[path[0]].(object)[path[1]].(object)
			for k, v := range test["patch"].(object) {
				if v == nil {
					delete(dst, k)
					continue
				}
				if k == "exp" {
					v = dst["iat"].(int64) + int64(v.(float64)) - 1800000000
				}
				dst[k] = v
			}
		})
		e.exchange(t, form, int(test["status"].(float64)), test["error"].(string))
	}
	for _, name := range []string{"assertion", "client_assertion"} {
		code := "invalid_grant"
		if name == "client_assertion" {
			code = "invalid_client"
		}
		for _, patch := range []object{{"iss": "https://other.invalid"}, {"aud": e.origin + "/oauth/token/"}, {"iat": time.Now().Unix() + 50}, {"exp": time.Now().Unix() - 1}, {"jti": "short"}, {"constraints": object{}}, {"SUB": "duplicate"}} {
			form := e.proofs(t, firstSub, firstSID, func(f object) {
				claims := f[name].(object)["claims"].(object)
				for k, v := range patch {
					claims[k] = v
				}
			})
			e.exchange(t, form, 400, code)
		}
		for _, patch := range []object{{"kid": "unknown"}, {"jku": "https://other.invalid/keys"}, {"typ": "at+jwt"}} {
			form := e.proofs(t, firstSub, firstSID, func(f object) {
				header := f[name].(object)["header"].(object)
				for k, v := range patch {
					header[k] = v
				}
			})
			e.exchange(t, form, 400, code)
		}
		form := e.proofs(t, firstSub, firstSID)
		form.Set(name, form.Get(name)+"AA")
		e.exchange(t, form, 400, code)
	}
	for _, patch := range []object{{"purpose": "reviewed_write"}, {"resource": e.origin + "/mcp/"}, {"scope": "yaji:read yaji:publish"}, {"client_id": "yaji-web"}, {"platform_sid": ""}, {"platform_sid": "opaque"}, {"platform_sid": "00000000-0000-0000-0000-000000000000"}, {"sub": "00000000-0000-4000-8000-00000000000A"}, {"subject_version": 2}, {"policy_version": 2}} {
		form := e.proofs(t, firstSub, firstSID, func(f object) {
			for k, v := range patch {
				f["assertion"].(object)["claims"].(object)[k] = v
			}
		})
		e.exchange(t, form, 400, "invalid_grant")
	}
	equal := e.proofs(t, firstSub, firstSID, func(f object) {
		f["client_assertion"].(object)["claims"].(object)["jti"] = f["assertion"].(object)["claims"].(object)["jti"]
	})
	e.exchange(t, equal, 400, "invalid_grant")
	for key := range e.proofs(t, firstSub, firstSID) {
		form := e.proofs(t, firstSub, firstSID)
		form.Add(key, form.Get(key))
		e.exchange(t, form, 400, "invalid_request")
	}
	c := e.newClient()
	c.t = t
	redirect := "http://localhost:18099/callback"
	id := registerConsentClient(t, c, redirect, "yaji:read")
	for field, value := range map[string]string{"client_id": id, "client_assertion_type": "none", "grant_type": "authorization_code", "client_secret": "disallowed", "scope": "", "resource": ""} {
		f := e.proofs(t, firstSub, firstSID)
		f.Set(field, value)
		code := "invalid_client"
		switch field {
		case "client_secret":
			code = "invalid_request"
		case "scope":
			code = "invalid_scope"
		case "resource":
			code = "invalid_target"
		}
		e.exchange(t, f, 400, code)
	}
	for _, grant := range []string{"authorization_code", "refresh_token"} {
		e.exchange(t, url.Values{"client_id": {platform.GatewayID}, "grant_type": {grant}}, 400, "invalid_client")
	}
	if code, _, _ := c.do("GET", consentAuthorizeURL(platform.GatewayID, redirect, "test", ids.Token(32), "yaji:read"), nil, "", nil); code != 400 {
		t.Fatal("gateway consent")
	}
	c.mustStatus(400, "POST", "/oauth/register", object{"client_name": "gateway", "client_id": platform.GatewayID, "redirect_uris": []string{redirect}})
	c.mustStatus(400, "POST", "/oauth/register", object{"client_name": "gateway", "token_endpoint_auth_method": "private_key_jwt", "redirect_uris": []string{redirect}})
	m.badEcho.Store(true)
	e.exchange(t, e.proofs(t, firstSub, firstSID), 400, "invalid_grant")
	m.badEcho.Store(false)
	e.checkCount(t, "select count(*) from users", 0)
	e.checkCount(t, "select count(*) from delegation_tokens", 0)
}

func TestDelegationTools(t *testing.T) {
	e, m := delegationEnv(t)
	tok := e.grant(t, firstSub, firstSID)
	c := e.newClient()
	c.t = t
	call := func(body, profile string) object {
		t.Helper()
		before := m.uses.Load()
		code, h, raw := c.do("POST", "/mcp", []byte(body), "application/json", map[string]string{"Authorization": "Bearer " + tok, "X-Yaji-Profile": profile})
		var out object
		if code != 200 || json.Unmarshal(raw, &out) != nil || h.Get("WWW-Authenticate") != "" || m.uses.Load() != before+1 {
			t.Fatalf("MCP %d or missing check", code)
		}
		return out
	}
	for _, profile := range []string{"", "use", "publish", "maintain", "full", "unknown"} {
		list := call(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, profile)["result"].(object)["tools"].([]any)
		if len(list) != 2 || list[0].(object)["name"] != "yaji_whoami" || list[1].(object)["name"] != "yaji_list_my_works" {
			t.Fatal("discovery escaped allowlist")
		}
		if call(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"yaji_list_my_works","arguments":{}}}`, profile)["result"] == nil {
			t.Fatal("profile denied approved call")
		}
		if call(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"yaji_mark_notification_read","arguments":{}}}`, profile)["error"] == nil {
			t.Fatal("profile expanded call")
		}
	}
	req, _ := http.NewRequest("POST", e.origin+"/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	actor, ae := e.srv.Auth.ResolveMCPBearer(req)
	if ae != nil || !actor.Delegated() {
		t.Fatal("missing delegated actor")
	}
	for _, tool := range e.srv.Tools() {
		if tool.Name == "yaji_whoami" || tool.Name == "yaji_list_my_works" {
			continue
		}
		tool.ReadOnly, tool.Scope = true, auth.ScopeRead
		if e.srv.ToolAccess(t.Context(), actor, &tool).Allowed {
			t.Fatal("authorized " + tool.Name)
		}
		if _, err := e.srv.CallTool(req, actor, &tool, json.RawMessage(`{}`), ""); err == nil {
			t.Fatal("executed " + tool.Name)
		}
		if call(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+tool.Name+`","arguments":{}}}`, "full")["error"] == nil {
			t.Fatal("unlisted tool " + tool.Name)
		}
	}
	for _, args := range []string{`null`, `[]`, `{"limit":1,"limit":2}`, `{"Limit":1}`, `{"limit":0}`, `{"limit":101}`, `{"limit":null}`, `{"limit":1.0}`, `{"limit":"2"}`, `{"cursor":null}`, `{"cursor":""}`, `{"cursor":"x/"}`, `{"cursor":"` + strings.Repeat("a", 1025) + `"}`, `{"owner_id":"other"}`, `{"idempotency_key":"12345678"}`} {
		if call(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"yaji_list_my_works","arguments":`+args+`}}`, "use")["error"] == nil {
			t.Fatal("invalid arguments accepted")
		}
	}
	for _, body := range []string{`{"method":"resources/list"}`, `{"method":"resources/read"}`, `{"method":"tools/call","params":{"name":"yaji_whoami"}}`, `{"method":"tools/call","params":{"name":"yaji_whoami","arguments":{"limit":1}}}`, `{"method":"tools/call","params":{"name":"yaji_whoami","arguments":{},"arguments":{}}}`} {
		if call(`{"jsonrpc":"2.0","id":1,`+body[1:], "")["error"] == nil {
			t.Fatal("unexpected MCP method or params")
		}
	}
	e.checkCount(t, "select count(*) from operations", 0)
	e.checkCount(t, "select count(*) from download_tickets", 0)
	e.checkCount(t, "select count(*) from works", 0)
}

type onRead func([]byte) (int, error)

func (read onRead) Read(b []byte) (int, error) { return read(b) }

func TestDelegationRevokedWhileReading(t *testing.T) {
	e, m := delegationEnv(t)
	token := e.grant(t, firstSub, firstSID)
	uses := m.uses.Load()
	// Revoke at a deterministic boundary between two chunks, without an M2 event.
	body := io.MultiReader(strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call",`),
		onRead(func([]byte) (int, error) {
			m.blocked.Store(true)
			return 0, io.EOF
		}), strings.NewReader(`"params":{"name":"yaji_list_my_works","arguments":{}}}`))
	req := httptest.NewRequest("POST", e.origin+"/mcp", body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	e.apiServer.Config.Handler.ServeHTTP(rec, req)
	if !m.blocked.Load() || rec.Code != 401 || m.uses.Load() != uses+1 {
		t.Fatalf("revocation during body: HTTP %d, use checks %d", rec.Code, m.uses.Load()-uses)
	}
}

func TestDelegationRevocation(t *testing.T) {
	e, m := delegationEnv(t)
	one, two := e.grant(t, firstSub, firstSID), e.grant(t, firstSub, otherSID)
	c := e.platformUser(t, firstSub, firstSID, "")
	other := e.platformUser(t, firstSub, otherSID, "")
	access, refresh, id := oauthFlowMCP(t, c, "http://127.0.0.1:53123/callback", "yaji:read")
	pending := e.proofs(t, firstSub, firstSID)
	// Simulate the authority's independent revoke/restore fence. A token
	// and an assertion never presented during the block must also fail.
	m.blocked.Store(true)
	m.issued.Clear()
	e.ping(t, one, 401)
	e.exchange(t, e.proofs(t, firstSub, firstSID), 400, "invalid_grant")
	c.mustStatus(200, "GET", "/api/me", nil)
	other.mustStatus(200, "GET", "/api/me", nil)
	e.ping(t, access, 200)
	m.blocked.Store(false)
	e.ping(t, one, 401)
	e.ping(t, two, 401)
	e.exchange(t, pending, 400, "invalid_grant")
	one, two = e.grant(t, firstSub, firstSID), e.grant(t, firstSub, otherSID)
	e.ping(t, one, 200)
	e.ping(t, two, 200)
	event := object{"event_id": ids.Token(16), "type": "session.revoked", "occurred_at": time.Now().Unix(), "iss": e.op.issuer, "sub": firstSub, "subject_version": 1, "platform_sid": firstSID, "reason": "logout"}
	raw, _ := json.Marshal(event)
	for _, want := range []string{"applied", "duplicate"} {
		if e.internalPost(t, "/internal/v1/identity-events", raw, 200)["result"] != want {
			t.Fatal("event dedup")
		}
	}
	e.ping(t, one, 401)
	e.exchange(t, e.proofs(t, firstSub, firstSID), 400, "invalid_grant")
	e.ping(t, two, 200)
	c.mustStatus(401, "GET", "/api/me", nil)
	other.mustStatus(200, "GET", "/api/me", nil)
	access, refresh, _ = refreshToken(t, e.origin, id, refresh)
	e.ping(t, access, 200)
	delete(event, "platform_sid")
	event["event_id"], event["type"], event["reason"], event["status"], event["subject_version"] = ids.Token(16), "subject.changed", "password_changed", "active", 2
	raw, _ = json.Marshal(event)
	e.internalPost(t, "/internal/v1/identity-events", raw, 200)
	e.ping(t, two, 401)
	e.ping(t, access, 401)
	other.mustStatus(401, "GET", "/api/me", nil)
	e.exchange(t, e.proofs(t, firstSub, otherSID), 400, "invalid_grant")
	if status, _, _ := postForm(t, e.origin, "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "client_id": {id}, "refresh_token": {refresh}}); status != 400 {
		t.Fatal("revived refresh")
	}
	e.checkCount(t, "select count(*) from delegation_tokens where revoked_at is null", 0)
}

func TestDelegationLifetimeAndOutage(t *testing.T) {
	e, m := delegationEnv(t)
	m.unavailable.Store(true)
	lost := e.proofs(t, firstSub, firstSID)
	e.exchange(t, lost, 503, "temporarily_unavailable")
	m.unavailable.Store(false)
	e.exchange(t, lost, 400, "invalid_client")
	e.checkCount(t, "select count(*) from users", 0)
	m.expiry.Store(time.Now().Unix() + 80)
	out := e.exchange(t, e.proofs(t, firstSub, firstSID), 200, "")
	if out["expires_in"].(float64) > 80 {
		t.Fatal("session lifetime exceeded")
	}
	token := out["access_token"].(string)
	member := e.platformUser(t, firstSub, firstSID, "")
	w := member.createWork("公开作品", "site")
	v := member.createVersion(w, "v1.0.0", "index.html", htmlDoc("public"))["id"].(string)
	member.confirmVersionLegal(w, v)
	e.publishPublic(t, member, nil, w, v)
	e.op.outage.Store(true)
	e.ping(t, token, 503)
	member.mustStatus(503, "GET", "/api/me", nil)
	anon := e.newClient()
	anon.t = t
	anon.mustStatus(200, "GET", "/api/works/"+w, nil)
	e.op.outage.Store(false)
	m.expiry.Store(time.Now().Unix() + 20)
	e.ping(t, token, 200)
	e.exchange(t, e.proofs(t, firstSub, firstSID), 400, "invalid_grant") // user proof outlives session
	m.expiry.Store(0)
	e.ping(t, token, 200)
	e.checkCount(t, "select count(*) from delegation_tokens where expires_at<=now()+interval '21 seconds'", 1)
	update := func(q string) {
		t.Helper()
		if _, err := e.store.Exec(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	update("update delegation_tokens set policy_version=2")
	e.ping(t, token, 401)
	token = e.grant(t, firstSub, firstSID)
	m.badEcho.Store(true)
	e.ping(t, token, 401)
	m.badEcho.Store(false)
	token = e.grant(t, firstSub, firstSID)
	e.promoteAdmin(t, member)
	update("update users set role='member'")
	e.ping(t, token, 401)
	token = e.grant(t, firstSub, firstSID)
	update("update users set status='disabled'")
	e.ping(t, token, 401)
	e.exchange(t, e.proofs(t, firstSub, firstSID), 400, "invalid_grant")
	update("update users set status='active'")
	e.ping(t, token, 401)
	token = e.grant(t, firstSub, firstSID)
	update("update delegation_tokens set expires_at=now()")
	e.ping(t, token, 401)
}
