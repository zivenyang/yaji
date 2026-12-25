package api_test

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"yaji/internal/ids"
	"yaji/internal/platform"
)

const cloud = "ai-cloud"
const assistant = "example-assistant"

func TestM5Frozen(t *testing.T) {
	raw, e := os.ReadFile("testdata/oiam-m5.json")
	if e != nil || fmt.Sprintf("%x", sha256.Sum256(raw)) != "dff9b541526ba86211f878d6f186b74a358fa63ee1fd4ffab1b7809a726c80f5" {
		t.Fatal("frozen vectors changed")
	}
	d, e := platform.ParseDoc(raw)
	if e != nil {
		t.Fatal(e)
	}
	for _, mode := range []string{"central", "direct"} {
		v := platform.Nested(d, mode)
		if platform.Hash(platform.Only(platform.Nested(v, "user"), platform.M5T)) != platform.Hash(v["capabilities"]) || platform.Hash(platform.Only(platform.Nested(v, "user"), platform.M5Q)) != platform.Hash(v["jwks"]) {
			t.Fatal(mode)
		}
	}
}

type m5Peer struct {
	*testEnv
	cfg             object
	client          *http.Client
	resource        *httptest.Server
	keys            map[string]*rsa.PrivateKey
	signer          *rsa.PrivateKey
	st              *platform.M5Stream
	inactive        sync.Map
	head, uses      atomic.Int64
	down, wrong     atomic.Bool
	hold            atomic.Bool
	entered, resume chan struct{}
}

func (m *m5Peer) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if m.down.Load() {
		w.WriteHeader(503)
		return
	}
	var d object
	if len(r.Header.Values("X-Request-ID")) != 1 || json.NewDecoder(r.Body).Decode(&d) != nil {
		w.WriteHeader(400)
		return
	}
	switch r.URL.Path {
	case platform.M5Prefix + "jwks":
		w.Write(testJWKS(m.signer, "user"))
	case platform.M5Prefix + "reconcile":
		d["head_seq"] = m.head.Load()
		json.NewEncoder(w).Encode(d)
	case platform.M5Prefix + "access-status":
		u := d["claims"].(object)
		if d["stage"] == "use" {
			m.uses.Add(1)
			if m.hold.CompareAndSwap(true, false) {
				close(m.entered)
				select {
				case <-m.resume:
				case <-r.Context().Done():
					return
				}
			}
		}
		if _, revoked := m.inactive.Load(u["jti"]); revoked {
			d = object{"active": false}
		} else {
			d["active"] = true
			d["expires_at"] = u["exp"]
		}
		if m.wrong.Load() {
			u["scope"] = "invalid"
		}
		d["checked_at"] = time.Now().Unix()
		json.NewEncoder(w).Encode(d)
	default:
		w.WriteHeader(404)
	}
}
func (e *testEnv) newM5(t *testing.T, mode, issuer string, clients ...string) *m5Peer {
	t.Helper()
	m := &m5Peer{entered: make(chan struct{}), resume: make(chan struct{}), testEnv: e, keys: map[string]*rsa.PrivateKey{}}
	dir := t.TempDir() + "/"
	m.signer, _ = rsa.GenerateKey(rand.Reader, 2048)
	ca, k, _ := testPKI(dir, "ca", nil, nil)
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	source, receiver := "oiam", "m5/resource/art"
	sub := firstSub
	if mode == "direct" {
		source, receiver, sub = "m5-direct-authority", "m5-direct-art", firstSub
	}
	if err := os.MkdirAll(dir+filepath.Dir(receiver), 0700); err != nil {
		t.Fatal(err)
	}
	_, _, cert := testPKI(dir, source, ca, k)
	testPKI(dir, receiver, ca, k)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(m.serve))
	srv.TLS = &tls.Config{ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool, Certificates: []tls.Certificate{cert}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	m.client = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, Certificates: []tls.Certificate{cert}}}, Timeout: 4 * time.Second}
	m.resource = httptest.NewUnstartedServer(nil)
	t.Cleanup(m.resource.Close)
	addr := m.resource.Listener.Addr().String()
	var entries []object
	for _, id := range clients {
		key, _ := rsa.GenerateKey(rand.Reader, 2048)
		m.keys[id] = key
		if err := os.WriteFile(dir+id+".json", testJWKS(key, "kid"), 0600); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, object{"client_id": id, "display_name": id, "profile": "yaji-read-1", "scope": "yaji:read", "subjects": []string{sub, otherSub}, "provision": "allowlisted-member", "enabled": true, "client_jwks": dir + id + ".json"})
	}
	m.cfg = object{"version": platform.M5Version, "mode": mode, "iss": issuer, "resource": e.origin + "/mcp", "instance_id": "art", "internal": "https://" + addr, "listen": addr, "authority": srv.URL, "ca_file": dir + "ca.crt", "cert_file": dir + receiver + ".crt", "key_file": dir + receiver + ".key", "clients": entries}
	return m
}
func (e *testEnv) setupM5(t *testing.T, peers ...*m5Peer) {
	t.Helper()
	var streams []object
	for _, m := range peers {
		streams = append(streams, m.cfg)
	}
	raw, _ := json.Marshal(object{"streams": streams})
	path := t.TempDir() + "/trusted.json"
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := platform.LoadM5(path, e.origin, e.cfg.Platform, e.cfg.Providers, e.cfg.Writers)
	if err != nil {
		t.Fatal(err)
	}
	e.cfg.M5 = cfg
	if err = e.srv.Auth.SyncSources(t.Context()); err != nil {
		t.Fatal(err)
	}
	for i, m := range peers {
		m.st = cfg[i]
		if m.resource.TLS == nil {
			m.resource.Config.Handler = e.srv.Auth.M5Internal(m.st)
			m.resource.TLS = m.st.ServerTLS
			m.resource.StartTLS()
		}
		if err = e.srv.Auth.CheckM5Head(t.Context(), m.st); err != nil {
			t.Fatal(err)
		}
	}
}
func (m *m5Peer) internalM5(t *testing.T, path string, d object, want int) object {
	t.Helper()
	b, _ := json.Marshal(d)
	req, _ := http.NewRequest("POST", m.resource.URL+platform.M5Prefix+path, bytes.NewReader(b))
	req.Header.Set("X-Request-ID", ids.Token(18))
	req.Header.Set("Content-Type", "application/json")
	res, e := m.client.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	defer res.Body.Close()
	var out object
	if json.NewDecoder(res.Body).Decode(&out) != nil || res.StatusCode != want || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("internal %s %d want %d", path, res.StatusCode, want)
	}
	return out
}
func (m *m5Peer) form(id, jti string, patch ...func(object, object)) url.Values {
	r := m.st.Clients[id]
	u := maps.Clone(r.Target)
	now := time.Now().Unix()
	maps.Copy(u, object{"jti": jti, "sub": r.Subjects[0], "iat": now, "exp": now + 60, "aud": m.origin + "/oauth/token"})
	c := object{"iss": id, "sub": id, "jti": ids.Token(24), "user_jti": jti, "version": platform.M5Version, "mode": m.st.Q["mode"], "iat": now, "exp": now + 60, "aud": u["aud"]}
	for _, p := range patch {
		p(u, c)
	}
	sign := func(key *rsa.PrivateKey, kid string, v object) string {
		return signedTestJWT(key, object{"alg": "RS256", "typ": "JWT", "kid": kid}, v)
	}
	return url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "client_assertion_type": {"urn:ietf:params:oauth:client-assertion-type:jwt-bearer"}, "resource": {m.origin + "/mcp"}, "scope": {"yaji:read"}, "client_id": {id}, "assertion": {sign(m.signer, "user", u)}, "client_assertion": {sign(m.keys[id], r.Kids[0], c)}}
}
func (m *m5Peer) issue(t *testing.T, id, jti string) object {
	t.Helper()
	return m.exchange(t, m.form(id, jti), 200, "")
}
func (e *testEnv) rpc5(t *testing.T, grant object, method string, p object, want int) object {
	t.Helper()
	req := object{"method": method, "jsonrpc": "2.0", "params": p}
	if method != "notifications/initialized" {
		req["id"] = 1
	}
	status, out, h := mcpPost(t, e.origin, grant["access_token"].(string), req)
	if status != want || h.Get("Cache-Control") != "no-store" || h.Get("Content-Type") != "application/json" {
		t.Fatalf("rpc %s %d want %d (error %v)", method, status, want, out["error"])
	}
	return out
}
func (e *testEnv) read5(t *testing.T, grant object, title string) {
	t.Helper()
	e.rpc5(t, grant, "initialize", object{"protocolVersion": "2025-06-18", "capabilities": object{}, "clientInfo": object{"name": "caller", "version": "1"}}, 200)
	e.rpc5(t, grant, "notifications/initialized", object{}, 202)
	tools := e.rpc5(t, grant, "tools/list", object{}, 200)["result"].(object)["tools"].([]any)
	if len(tools) != 2 {
		t.Fatal("discovery")
	}
	call := func(name string) object {
		result := e.rpc5(t, grant, "tools/call", object{"name": name, "arguments": object{}}, 200)["result"].(object)
		if !platform.Exact(result, "isError content structuredContent") || result["isError"] != false || len(result["content"].([]any)) != 0 {
			t.Fatal("envelope")
		}
		return result["structuredContent"].(object)["object"].(object)
	}
	if platform.Hash(call("yaji_whoami")) != platform.Hash(object{"user": object{"id": grant["member_id"]}}) {
		t.Fatal("identity leak")
	}
	page := call("yaji_list_my_works")
	items := page["items"].([]any)
	if len(page) != 1 || len(items) != 1 || !platform.Exact(items[0].(object), "id title") || items[0].(object)["title"] != title {
		t.Fatal("projection")
	}
}
func (m *m5Peer) event(t *testing.T, n int64, jti string) object {
	d := maps.Clone(m.st.Q)
	maps.Copy(d, object{"seq": n, "jti": jti, "event_id": ids.Token(24), "type": "grant.revoked"})
	m.head.Store(max(m.head.Load(), n))
	if m.internalM5(t, "events", d, 200)["result"] != "applied" {
		t.Fatal("event")
	}
	return d
}
func TestM5Central(t *testing.T) {
	writer, _ := writerEnv(t, false)
	e := writer.testEnv
	m := e.newM5(t, "central", writer.w.Issuer, cloud, assistant)
	e.setupM5(t, m)
	for _, r := range m.st.Clients {
		if platform.Hash(m.internalM5(t, "capabilities", r.Target, 200)) != r.Route {
			t.Fatal("echo")
		}
	}
	ja, jb := ids.Token(24), ids.Token(24)
	var a, b object
	var wg sync.WaitGroup
	wg.Go(func() { a = m.issue(t, cloud, ja) })
	wg.Go(func() { b = m.issue(t, assistant, jb) })
	wg.Wait()
	if a["member_id"] != b["member_id"] || a["access_token"] == b["access_token"] {
		t.Fatal("shared grant or duplicate member")
	}
	e.checkCount(t, "select count(*) from users", 1)
	c, args := writer.fresh(t)
	receipt := writer.execute(t, c, args)
	for _, g := range []object{a, b} {
		e.read5(t, g, "确认私稿")
	}
	for _, name := range []string{"yaji_create_work", "yaji_create_version", "review-facts", "review-receipt", "yaji_get_operation", "yaji_advance_task"} {
		e.rpc5(t, b, "tools/call", object{"name": name, "arguments": object{}}, 403)
	}
	if e.rpc5(t, b, "tools/call", object{"name": "yaji_list_my_works", "arguments": object{"operation_id": receipt["operationId"], "idempotency_key": c["idempotency_key"]}}, 200)["error"].(object)["code"] != float64(-32602) {
		t.Fatal("arguments")
	}
	m.internalM5(t, "review-facts", c, 400)
	form := writer.form(c)
	form.Set("client_id", assistant)
	m.exchange(t, form, 400, "invalid_scope")
	e.checkCount(t, "select count(*) from reviewed_steps", 1)
	evt := m.event(t, 1, ja)
	if m.internalM5(t, "events", evt, 200)["result"] != "duplicate" {
		t.Fatal("duplicate")
	}
	e.rpc5(t, a, "ping", object{}, 401)
	e.rpc5(t, b, "ping", object{}, 200)
	a = m.issue(t, cloud, ids.Token(24))
	if err := e.srv.Auth.SuspendM5(t.Context(), m.st.Clients[cloud].Route, true); err != nil {
		t.Fatal(err)
	}
	e.rpc5(t, a, "ping", object{}, 401)
	e.read5(t, b, "确认私稿")
	m.internalM5(t, "capabilities", m.st.Clients[cloud].Target, 403)
	if writer.result(t, c)["state"] != "committed" {
		t.Fatal("lost M4 result")
	}
	m.inactive.Store(jb, true)
	e.rpc5(t, b, "ping", object{}, 401)
	m.inactive.Delete(jb)
	e.rpc5(t, b, "ping", object{}, 401)
}
func TestM5Direct(t *testing.T) {
	e := standalone(t)
	a := e.newM5(t, "direct", "https://cloud.test", cloud)
	b := e.newM5(t, "direct", "https://assistant.test", assistant)
	e.setupM5(t, a, b)
	owner := e.local(t, "register", "artist", ids.Token(24), 200)
	owner.createWork("Alpha", "site")
	other := e.local(t, "register", "second", ids.Token(24), 200)
	other.createWork("Beta", "doc")
	access, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/callback", "yaji:read")
	for _, m := range []*m5Peer{a, b} {
		if err := e.srv.Auth.MapM5(t.Context(), owner.userID, m.st.Issuer(), firstSub, true); err != nil {
			t.Fatal(err)
		}
	}
	if e.srv.Auth.MapM5(t.Context(), other.userID, b.st.Issuer(), firstSub, true) == nil {
		t.Fatal("moved binding")
	}
	jti := ids.Token(24)
	ga, gb := a.issue(t, cloud, jti), b.issue(t, assistant, jti)
	e.read5(t, ga, "Alpha")
	e.read5(t, gb, "Alpha")
	a.down.Store(true)
	e.rpc5(t, ga, "ping", object{}, 503)
	e.read5(t, gb, "Alpha")
	e.ping(t, access, 200)
	a.down.Store(false)
	ahead := ids.Token(24)
	a.event(t, 2, ahead)
	e.rpc5(t, ga, "ping", object{}, 503)
	e.rpc5(t, gb, "ping", object{}, 200)
	evt := a.event(t, 1, ids.Token(24))
	if e.srv.Auth.CheckM5Head(t.Context(), a.st) != nil {
		t.Fatal("catchup")
	}
	e.rpc5(t, ga, "ping", object{}, 200)
	a.exchange(t, a.form(cloud, ahead), 400, "invalid_grant")
	a.event(t, 3, jti)
	e.rpc5(t, ga, "ping", object{}, 401)
	e.rpc5(t, gb, "ping", object{}, 200)
	evt["jti"] = ids.Token(24)
	a.internalM5(t, "events", evt, 409)
	if err := e.srv.Auth.MapM5(t.Context(), owner.userID, a.st.Issuer(), firstSub, false); err != nil {
		t.Fatal(err)
	}
	e.read5(t, gb, "Alpha")
	e.ping(t, access, 200)
	if _, err := e.store.Exec(t.Context(), `update users set status='disabled' where id=$1`, owner.userID); err != nil {
		t.Fatal(err)
	}
	e.rpc5(t, gb, "ping", object{}, 401)
	e.ping(t, access, 401)
}
func TestM5Proofs(t *testing.T) {
	e := standalone(t)
	m := e.newM5(t, "central", "https://issuer.test", cloud, assistant)
	e.setupM5(t, m)
	f := m.form(cloud, ids.Token(24))
	m.wrong.Store(true)
	e.exchange(t, f, 503, "temporarily_unavailable")
	m.wrong.Store(false)
	e.exchange(t, f, 400, "invalid_client")
	f = m.form(cloud, ids.Token(24))
	f.Set("client_id", assistant)
	e.exchange(t, f, 400, "invalid_client")
	f = m.form(cloud, ids.Token(24))
	f.Add("scope", "yaji:read")
	e.exchange(t, f, 400, "invalid_request")
	raw, _ := os.ReadFile("testdata/oiam-m5.json")
	v, _ := platform.ParseDoc(raw)
	for _, item := range v["negative"].([]any) {
		d := item.(object)
		patch := d["patch"].(object)
		f = m.form(cloud, ids.Token(24), func(u, c object) {
			switch d["part"] {
			case "client":
				maps.Copy(c, patch)
				if patch["jti"] != nil {
					c["jti"] = u["jti"]
				}
			case "user":
				maps.Copy(u, patch)
				if patch["exp"] != nil {
					u["exp"] = u["iat"].(int64) + 61
				}
			}
		})
		if d["part"] == "exchange" {
			for k, x := range patch {
				f.Set(k, x.(string))
			}
		}
		e.exchange(t, f, 400, d["error"].(string))
	}
	e.checkCount(t, "select count(*) from users", 0)
	a, b := m.issue(t, cloud, ids.Token(24)), m.issue(t, assistant, ids.Token(24))
	stale := m.form(cloud, ids.Token(24))
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	cfg := m.cfg["clients"].([]object)[0]
	if err := os.WriteFile(cfg["client_jwks"].(string), testJWKS(key, "rotated"), 0600); err != nil {
		t.Fatal(err)
	}
	e.setupM5(t, m)
	e.exchange(t, stale, 400, "invalid_client")
	e.rpc5(t, a, "ping", object{}, 401)
	e.rpc5(t, b, "ping", object{}, 200)
	m.keys[cloud] = key
	// The new signing time must be beyond the two-second skew fence.
	time.Sleep(3 * time.Second)
	rotated := m.issue(t, cloud, ids.Token(24))
	e.rpc5(t, rotated, "ping", object{}, 200)
	e.rpc5(t, b, "ping", object{}, 200)
	if !e.srv.Auth.Reserved(t.Context(), assistant) {
		t.Fatal("unreserved")
	}
	e.cfg.M5 = nil
	if err := e.srv.Auth.SyncSources(t.Context()); err != nil || !e.srv.Auth.Reserved(t.Context(), assistant) {
		t.Fatal("lost reservation")
	}
}

func TestM5InFlightRevocation(t *testing.T) {
	e := standalone(t)
	m := e.newM5(t, "central", "https://issuer.test", cloud, assistant)
	e.setupM5(t, m)
	j := ids.Token(24)
	a := m.issue(t, cloud, j)
	b := m.issue(t, assistant, ids.Token(24))
	m.hold.Store(true)
	result := make(chan int, 1)
	go func() {
		status, _, _ := mcpPost(t, e.origin, a["access_token"].(string), object{"id": 1, "method": "ping", "jsonrpc": "2.0", "params": object{}})
		result <- status
	}()
	select {
	case <-m.entered:
	case <-time.After(4 * time.Second):
		t.Fatal("callback not reached")
	}
	m.event(t, 1, j)
	close(m.resume)
	if status := <-result; status != 403 {
		t.Fatalf("stale use returned %d", status)
	}
	e.rpc5(t, b, "ping", object{}, 200)
	m.head.Store(0)
	if e.srv.Auth.CheckM5Head(t.Context(), m.st) == nil {
		t.Fatal("watermark rollback")
	}
	m.head.Store(1)
	if e.srv.Auth.CheckM5Head(t.Context(), m.st) == nil {
		t.Fatal("conflict cleared without operator")
	}
	e.rpc5(t, b, "ping", object{}, 503)
}

func TestM5RegistrationAndBinding(t *testing.T) {
	e := standalone(t)
	a := e.newM5(t, "direct", "https://one.test", cloud, assistant)
	b := e.newM5(t, "direct", "https://two.test", assistant)
	entries := a.cfg["clients"].([]object)
	deny := func(key string, value any) {
		t.Helper()
		before := entries[1][key]
		entries[1][key] = value
		raw, _ := json.Marshal(object{"streams": []object{a.cfg}})
		path := t.TempDir() + "/config"
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := platform.LoadM5(path, e.origin, nil, nil, nil); err == nil {
			t.Fatal("invalid config accepted", key)
		}
		entries[1][key] = before
	}
	deny("client_id", platform.GatewayID)
	deny("client_id", cloud)
	deny("client_jwks", entries[0]["client_jwks"])
	deny("profile", platform.DirectWrite)
	deny("subjects", []string{"space not allowed"})
	ca := b.cfg["ca_file"].(string)
	own, _ := os.ReadFile(ca)
	other, _ := os.ReadFile(a.cfg["ca_file"].(string))
	if err := os.WriteFile(ca, append(own, other...), 0600); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(object{"streams": []object{a.cfg, b.cfg}})
	path := t.TempDir() + "/config"
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := platform.LoadM5(path, e.origin, nil, nil, nil); err == nil {
		t.Fatal("shared direct CA")
	}
	if err := os.WriteFile(ca, own, 0600); err != nil {
		t.Fatal(err)
	}
	entries[1]["provision"] = "prebound"
	e.setupM5(t, a, b)
	a.exchange(t, a.form(assistant, ids.Token(24)), 400, "invalid_grant")
	e.checkCount(t, "select count(*) from users", 0)
	ga := a.issue(t, cloud, ids.Token(24))
	shared := a.issue(t, assistant, ids.Token(24))
	gb := b.issue(t, assistant, ids.Token(24))
	if ga["member_id"] != shared["member_id"] || ga["member_id"] == gb["member_id"] {
		t.Fatal("issuer binding")
	}
	e.checkCount(t, "select count(*) from users", 2)
	e.checkCount(t, "select count(*) from user_identities where enabled", 2)
	e.rpc5(t, ga, "ping", object{}, 200)
	e.rpc5(t, gb, "ping", object{}, 200)
	c := e.newClient()
	c.t = t
	c.mustStatus(400, "POST", "/oauth/register", object{"client_name": "self", "client_id": assistant, "redirect_uris": []string{"https://rp.test/cb"}})
	if code, _, _ := postForm(t, e.origin, "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {gb["access_token"].(string)}, "client_id": {assistant}}); code != 400 {
		t.Fatal("refresh")
	}
	ctx := t.Context()
	old := a.form(assistant, ids.Token(24))
	if err := e.srv.Auth.SuspendM5(ctx, a.st.Clients[assistant].Route, true); err != nil {
		t.Fatal(err)
	}
	e.setupM5(t, a, b)
	e.rpc5(t, shared, "ping", object{}, 401)
	e.rpc5(t, ga, "ping", object{}, 200)
	e.rpc5(t, gb, "ping", object{}, 200)
	if err := e.srv.Auth.SuspendM5(ctx, a.st.Clients[assistant].Route, false); err != nil {
		t.Fatal(err)
	}
	e.exchange(t, old, 400, "invalid_grant")
	e.rpc5(t, shared, "ping", object{}, 401)
}
