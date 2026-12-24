package api_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"yaji/internal/ids"
	"yaji/internal/platform"
)

type writePeer struct {
	denyUse, holdUse atomic.Int64
	entered, resume  chan struct{}
	*testEnv
	w                 *platform.Writer
	user, client      *rsa.PrivateKey
	auth, gateway     *http.Client
	origin            string
	identity          object
	decisions, issued sync.Map
	down, revoked     atomic.Bool
	uses, head        atomic.Int64
}

func (m *writePeer) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	if m.down.Load() {
		w.WriteHeader(503)
		return
	}
	if r.URL.Path == "/internal/v2/delegation-jwks" {
		w.Write(testJWKS(m.user, "user"))
		return
	}
	var d object
	if json.NewDecoder(r.Body).Decode(&d) != nil {
		w.WriteHeader(400)
		return
	}
	now := time.Now().Unix()
	result := object{"active": false, "checked_at": now}
	switch r.URL.Path {
	case m.w.Prefix + "review-status":
		if expected, ok := m.decisions.Load(d["decision_id"]); ok && platform.Hash(expected) == platform.Hash(d) {
			result = maps.Clone(m.identity)
			result["decision_id"] = d["decision_id"]
			result["active"] = true
			result["checked_at"] = now
		}
	case m.w.Prefix + "access-status":
		if d["stage"] == "use" {
			n := m.uses.Add(1)
			if n == m.denyUse.Load() {
				break
			}
			if n == m.holdUse.Load() {
				close(m.entered)
				select {
				case <-m.resume:
				case <-r.Context().Done():
					return
				}
			}
		}
		if expected, ok := m.issued.Load(d["assertion_jti"]); ok && !m.revoked.Load() {
			u := expected.(object)
			in := maps.Clone(u)
			for _, k := range []string{"aud", "exp", "iat", "jti"} {
				delete(in, k)
			}
			if !m.w.Direct() {
				delete(in, "profile")
				in["application_id"] = "yaji"
				in["mode"] = "delegation"
			}
			in["stage"] = d["stage"]
			in["assertion_jti"] = u["jti"]
			if platform.Hash(in) == platform.Hash(d) {
				result = d
				result["active"] = true
				result["checked_at"] = now
				result["expires_at"] = u["exp"]
			}
		}
	case m.w.Prefix + "reconcile":
		result = d
		result["head_seq"] = m.head.Load()
	default:
		w.WriteHeader(400)
		return
	}
	json.NewEncoder(w).Encode(result)
}
func writerEnv(t *testing.T, direct bool) (*writePeer, *m35Peer) {
	t.Helper()
	return attachWriter(t, standalone(t), direct, true)
}
func attachWriter(t *testing.T, env *testEnv, direct, activate bool) (*writePeer, *m35Peer) {
	t.Helper()
	m := &writePeer{testEnv: env, entered: make(chan struct{}), resume: make(chan struct{})}
	dir := t.TempDir() + "/"
	write := func(name string, b []byte) string {
		if e := os.WriteFile(dir+name, b, 0600); e != nil {
			t.Fatal(e)
		}
		return dir + name
	}
	m.user, _ = rsa.GenerateKey(rand.Reader, 2048)
	m.client, _ = rsa.GenerateKey(rand.Reader, 2048)
	ca, k, _ := testPKI(dir, "ca", nil, nil)
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	name, receiver, gateway := "oiam", "yaji", "ai-cloud-yaji"
	if direct {
		name, receiver, gateway = "pair-localhost", "pair-write.test", "pair-gateway.test"
	}
	_, _, source := testPKI(dir, name, ca, k)
	testPKI(dir, receiver, ca, k)
	_, _, gw := testPKI(dir, gateway, ca, k)
	server := httptest.NewUnstartedServer(http.HandlerFunc(m.serve))
	server.TLS = &tls.Config{ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool, Certificates: []tls.Certificate{source}}
	server.StartTLS()
	t.Cleanup(server.Close)
	y := httptest.NewUnstartedServer(nil)
	address := y.Listener.Addr().String()
	cfg := platform.WriteConfig{Resource: m.testEnv.origin + "/mcp", Provision: "allowlisted-member", Families: []string{"draft", "community", "publish", "share"}}
	var reads *m35Peer
	m.identity = object{"subject_version": 1, "policy_version": 1, "decision_expires_at": time.Now().Unix() + 280}
	if direct {
		reads = m.sources(t, true)
		cfg.Profile = platform.DirectWrite
		cfg.ClientID = "lotus-writer"
		cfg.Issuer = reads.issuer
		cfg.Subjects = []string{"Pair-A", "pair-A"}
		cfg.Source = strings.Replace(server.URL, "127.0.0.1", "localhost", 1)
		cfg.Receiver = "https://write.test:" + fmt.Sprint(y.Listener.Addr().(*net.TCPAddr).Port)
		cfg.Gateway = "gateway.test"
		cfg.Listen = address
		cfg.CA = dir + "ca.crt"
		cfg.Cert = dir + receiver + ".crt"
		cfg.Key = dir + receiver + ".key"
		cfg.Users = write("user", testJWKS(m.user, "user"))
		cfg.Clients = write("client", testJWKS(m.client, "client"))
		maps.Copy(m.identity, object{"profile": cfg.Profile, "login_sid": ids.Token(24), "generation": 1, "family_generation": 1, "issuer_epoch": 1})
		m.origin = cfg.Receiver
	} else {
		cfg.Profile = platform.CentralWrite
		cfg.ClientID = platform.GatewayID
		cfg.Issuer = "https://authority.example.test"
		cfg.Subjects = []string{firstSub, otherSub}
		c, e := platform.New(m.testEnv.origin, cfg.Issuer, server.URL, write("secret", []byte(ids.Token(24))), "", dir+"ca.crt", dir+"yaji.crt", dir+"yaji.key")
		if e != nil || c.EnableDelegation(write("gateway", testJWKS(m.client, "client"))) != nil {
			t.Fatal(e)
		}
		m.cfg.Platform = c
		maps.Copy(m.identity, object{"platform_sid": firstSID, "delegation_generation": 1, "write_generation": 1, "write_epoch": 1})
		m.origin = "https://" + address
	}
	m.identity["iss"] = cfg.Issuer
	m.identity["sub"] = cfg.Subjects[0]
	configs := []platform.WriteConfig{cfg}
	for _, existing := range m.cfg.Writers {
		configs = append(configs, existing.WriteConfig)
	}
	data, _ := json.Marshal(configs)
	var e error
	m.cfg.Writers, e = platform.LoadWriters(write("writers", data), m.testEnv.origin, m.cfg.Platform, m.cfg.Providers)
	if e != nil {
		t.Fatal(e)
	}
	m.w = m.cfg.Writers[cfg.ClientID]
	if activate {
		if e = m.srv.Auth.StartWriters(t.Context()); e != nil {
			t.Fatal(e)
		}
	}
	y.Config.Handler = m.srv.ReviewInternal(m.w)
	y.TLS = m.w.ServerTLS
	y.StartTLS()
	t.Cleanup(y.Close)
	client := func(cert tls.Certificate) *http.Client {
		return &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, Certificates: []tls.Certificate{cert}}, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, address)
		}}}
	}
	m.auth = client(source)
	m.gateway = client(gw)
	if direct && activate {
		if e = m.srv.Auth.CheckWriteHead(t.Context(), m.w); e != nil {
			t.Fatal(e)
		}
	}
	return m, reads
}
func (m *writePeer) internal(t *testing.T, client *http.Client, path string, in object, want int) object {
	t.Helper()
	raw, _ := json.Marshal(in)
	req, _ := http.NewRequest("POST", m.origin+m.w.Prefix+path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-ID", ids.Token(16))
	resp, e := client.Do(req)
	if e != nil {
		t.Fatal(e)
	}
	defer resp.Body.Close()
	var d object
	if json.NewDecoder(resp.Body).Decode(&d) != nil || resp.Header.Get("Cache-Control") != "no-store" || resp.StatusCode != want {
		t.Fatalf("%s %d %v want %d", path, resp.StatusCode, d["error"], want)
	}
	return d
}
func (m *writePeer) preview(t *testing.T, op string, target object, rev int) (object, object) {
	t.Helper()
	in := object{"operation": op, "target": target, "decision_id": ids.Token(24)}
	if rev > 0 {
		in["revision"] = rev
	}
	if m.w.Direct() {
		maps.Copy(in, m.w.Registration())
	}
	m.decisions.Store(in["decision_id"], maps.Clone(in))
	in["kind"] = "preview"
	d := m.internal(t, m.gateway, "review-facts", in, 200)
	return platform.Only(in, "operation target decision_id revision"), d["basis"].(object)
}
func (m *writePeer) form(c object) url.Values {
	now := time.Now().Unix()
	u := maps.Clone(m.identity)
	delete(u, "decision_id")
	maps.Copy(u, m.w.Registration())
	scope := platform.Operations[c["operation"].(string)].Scope
	maps.Copy(u, object{"iat": now, "exp": now + 55, "jti": ids.Token(24), "aud": m.testEnv.origin + "/oauth/token", "purpose": "reviewed_write", "scope": scope, "constraints": c})
	if m.w.Direct() {
		u["interaction_hash"] = platform.Hash("synthetic")
	}
	client := object{"iss": m.w.ClientID, "sub": m.w.ClientID, "profile": m.w.Profile, "aud": u["aud"], "iat": now, "exp": now + 54, "jti": ids.Token(24), "user_jti": u["jti"]}
	m.issued.Store(u["jti"], u)
	return url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "client_assertion_type": {"urn:ietf:params:oauth:client-assertion-type:jwt-bearer"}, "client_id": {m.w.ClientID}, "scope": {scope}, "resource": {m.w.Resource}, "assertion": {signedTestJWT(m.user, object{"kid": "user", "typ": "JWT", "alg": "RS256"}, u)}, "client_assertion": {signedTestJWT(m.client, object{"kid": "client", "typ": "JWT", "alg": "RS256"}, client)}}
}
func bindStep(c, basis, payload object) {
	c["idempotency_key"] = platform.BusinessKey(c["decision_id"].(string), c["operation"].(string))
	snap := object{"basis": platform.Hash(basis), "payload": platform.Hash(payload)}
	if b := basis["expectedSnapshot"]; b != nil {
		snap["expectedSnapshot"] = b
	}
	c["snapshot"] = snap
}
func (m *writePeer) grantWrite(t *testing.T, c object) string {
	t.Helper()
	form := m.form(c)
	status, out, _ := postForm(t, m.testEnv.origin, "/oauth/token", form)
	if status != 200 || len(out) != 6 || out["expires_in"].(float64) > 54 {
		t.Fatalf("%v exchange %d %v", c["operation"], status, out["error"])
	}
	token := out["access_token"].(string)
	status, out, _ = postForm(t, m.testEnv.origin, "/oauth/token", form)
	if status != 400 || out["error"] != "invalid_client" {
		t.Fatal("replayed proof")
	}
	status, out, _ = mcpPost(t, m.testEnv.origin, token, object{"id": "init", "jsonrpc": "2.0", "method": "initialize", "params": object{"protocolVersion": "2025-06-18", "capabilities": object{}, "clientInfo": object{"name": m.w.ClientID, "version": "1"}}})
	if status != 200 || out["id"] != "init" || out["result"] == nil {
		t.Fatal("initialize")
	}
	status, _, _ = mcpPost(t, m.testEnv.origin, token, object{"jsonrpc": "2.0", "method": "notifications/initialized", "params": object{}})
	if status != 202 {
		t.Fatal("initialized")
	}
	status, out, _ = mcpPost(t, m.testEnv.origin, token, object{"id": 1, "jsonrpc": "2.0", "method": "tools/list"})
	if status != 200 {
		t.Fatalf("list %d", status)
	}
	tools := out["result"].(object)["tools"].([]any)
	if len(tools) != 1 || tools[0].(object)["name"] != platform.Operations[c["operation"].(string)].Tool {
		t.Fatal("discovery")
	}
	return token
}
func (m *writePeer) call(t *testing.T, c, args object, token string, want int) object {
	t.Helper()
	arguments := maps.Clone(args)
	arguments["idempotency_key"] = c["idempotency_key"]
	status, out, _ := mcpPost(t, m.testEnv.origin, token, object{"id": 1, "jsonrpc": "2.0", "method": "tools/call", "params": object{"name": platform.Operations[c["operation"].(string)].Tool, "arguments": arguments}})
	if status != want {
		t.Fatalf("%v call %d want %d", c["operation"], status, want)
	}
	if want != 200 {
		return nil
	}
	result, ok := out["result"].(object)
	if !ok || result["isError"] != false {
		t.Fatalf("%v failed %v", c["operation"], out)
	}
	return result["structuredContent"].(object)
}
func (m *writePeer) result(t *testing.T, c object) object {
	t.Helper()
	in := platform.First(c)
	in["decision_id"] = c["decision_id"]
	in["kind"] = "result"
	in["idempotency_key"] = c["idempotency_key"]
	if m.w.Direct() {
		maps.Copy(in, m.w.Registration())
	}
	return m.internal(t, m.gateway, "review-facts", in, 200)
}
func (m *writePeer) execute(t *testing.T, c, args object) object {
	t.Helper()
	token := m.grantWrite(t, c)
	out := m.call(t, c, args, token, 200)
	if len(out) != 3 || out["state"] != "committed" || platform.Hash(m.result(t, c)) != platform.Hash(out) || platform.Hash(m.call(t, c, args, token, 200)) != platform.Hash(out) {
		t.Fatal("result/replay", c["operation"])
	}
	return out["receipt"].(object)
}
func (m *writePeer) child(t *testing.T, c object, op string, extra object) object {
	t.Helper()
	next := maps.Clone(c)
	next["operation"] = op
	next["idempotency_key"] = platform.BusinessKey(c["decision_id"].(string), op)
	target := maps.Clone(c["target"].(object))
	maps.Copy(target, extra)
	next["target"] = target
	if op != "draft.version" {
		next["revision"] = 1
	}
	in := object{"iss": m.w.Issuer, "sub": m.identity["sub"], "client_id": m.w.ClientID, "resource": m.w.Resource, "constraints": next, "previous_key": c["idempotency_key"]}
	if m.w.Direct() {
		in["profile"] = m.w.Profile
	}
	out := m.internal(t, m.auth, "review-receipt", in, 200)
	if out["active"] != true || out["request_hash"] != platform.Hash(in) {
		t.Fatal("parent receipt", op)
	}
	return next
}
func (m *writePeer) draft(t *testing.T) (string, string) {
	t.Helper()
	work := object{"kind": "doc", "title": "首个私稿", "allowFork": false}
	version := object{"license": object{"kind": "all-rights-reserved"}, "files": []any{object{"path": "report.md", "encoding": "utf8", "content": "# 周报\n" + strings.Repeat("甲", 7000)}}, "creation": object{}, "semver": "v1.0.0", "publish": false}
	c, b := m.preview(t, "draft.create", object{"intent": platform.Hash(work)}, 0)
	m.checkCount(t, "select count(*) from users", 0)
	bindStep(c, b, object{"work": work, "version": version})
	m.revoked.Store(true)
	status, _, _ := postForm(t, m.testEnv.origin, "/oauth/token", m.form(c))
	if status != 400 {
		t.Fatal("unconfirmed")
	}
	m.revoked.Store(false)
	m.checkCount(t, "select count(*) from users", 0)
	r := m.execute(t, c, work)
	wid := r["work_id"].(string)
	next := m.child(t, c, "draft.version", object{"work_id": wid, "operation_id": r["operationId"]})
	version["workId"] = wid
	token := m.grantWrite(t, next)
	bad := maps.Clone(version)
	bad["publish"] = true
	m.call(t, next, bad, token, 403)
	m.checkCount(t, "select count(*) from works", 1)
	m.checkCount(t, "select count(*) from work_versions", 0)
	m.call(t, next, version, token, 200)
	result := m.result(t, next)
	m.checkCount(t, "select count(*) from work_versions where status='ready'", 1)
	return wid, result["receipt"].(object)["version_id"].(string)
}
func (m *writePeer) community(t *testing.T, kind, w, v, id string) object {
	t.Helper()
	target := object{"work_id": w, "version_id": v, "visibility": "internal"}
	args := object{"body": "已核对的正文"}
	switch kind {
	case "issue":
		maps.Copy(args, object{"workId": w, "versionContextId": v, "title": "文档问题", "visibility": "internal"})
	case "comment":
		target["issue_id"] = id
		args["issueId"] = id
	case "topic":
		target["visibility"] = "public"
		args["workId"] = w
		args["workCard"] = object{"workId": w, "versionId": v}
	case "reply":
		target["visibility"] = "public"
		target["topic_id"] = id
		args["topicId"] = id
	}
	c, b := m.preview(t, "community."+kind, target, 0)
	bindStep(c, b, args)
	token := m.grantWrite(t, c)
	bad := maps.Clone(args)
	bad["body"] = "修改过的内容"
	m.call(t, c, bad, token, 403)
	return m.execute(t, c, args)
}
func (m *writePeer) task(t *testing.T, family, w, v string, cancel bool) object {
	t.Helper()
	target := object{"work_id": w, "version_id": v}
	c, b := m.preview(t, family+".start", target, 0)
	args := object{"workId": w, "versionId": v, "goal": family}
	payload := maps.Clone(args)
	payload["action"] = family
	payload["expectedSnapshot"] = b["expectedSnapshot"]
	bindStep(c, b, payload)
	created := m.execute(t, c, args)
	if cancel {
		return m.closeTask(t, family, w, v, created, "cancel")
	}
	next := m.child(t, c, family+".advance", object{"task_id": created["task_id"], "operation_id": created["operationId"]})
	advance := object{"taskId": created["task_id"], "revision": 1, "action": family, "expectedSnapshot": b["expectedSnapshot"]}
	bad := maps.Clone(advance)
	bad["action"] = "finish"
	m.call(t, next, bad, m.grantWrite(t, next), 403)
	return m.execute(t, next, advance)
}
func (m *writePeer) closeTask(t *testing.T, family, w, v string, step object, action string) object {
	t.Helper()
	rev := int(step["revision"].(float64))
	c, b := m.preview(t, family+"."+action, object{"work_id": w, "version_id": v, "task_id": step["task_id"]}, rev)
	args := object{"taskId": step["task_id"], "revision": rev, "action": action}
	bindStep(c, b, args)
	return m.execute(t, c, args)
}
func (m *writePeer) business(t *testing.T, reads *m35Peer) {
	t.Helper()
	w, v := m.draft(t)
	if reads != nil {
		sid := m.identity["login_sid"].(string)
		a := reads.web(t, "cloud", "Pair-A", sid, 303)
		read := m.exchange(t, reads.form(t, "Pair-A", sid, "lotus-reader"), 200, "")
		if read["member_id"] != a.userID {
			t.Fatal("member mismatch")
		}
		m.checkCount(t, "select count(*) from users", 1)
		other := reads.web(t, "cloud", "pair-A", ids.Token(24), 303)
		for _, c := range []*testClient{a, other} {
			c.mustStatus(200, "PATCH", "/api/me/profile", object{"displayName": "同名作者"})
		}
		if code, _ := other.getWork(w, v); code != 404 {
			t.Fatal("private leak")
		}
	}
	m.task(t, "publish", w, v, true)
	published := m.task(t, "publish", w, v, false)
	m.checkCount(t, "select count(*) from works where visibility='private'", 1)
	m.closeTask(t, "publish", w, v, published, "finish")
	issue := m.community(t, "issue", w, v, "")
	m.community(t, "comment", w, v, issue["issue_id"].(string))
	m.task(t, "share", w, v, true)
	if reads != nil {
		m.setPublishReview(t, "manual")
		admin := m.local(t, "register", "reviewer4", ids.Token(24), 200)
		m.promoteAdmin(t, admin)
		first := m.task(t, "share", w, v, false)
		if first["status"] != "waiting" {
			t.Fatal("must wait")
		}
		replacement := m.task(t, "share", w, v, false)
		m.checkCount(t, "select count(*) from approvals where status='cancelled'", 1)
		m.checkCount(t, "select count(*) from works where visibility='private'", 1)
		m.community(t, "comment", w, v, issue["issue_id"].(string))
		admin.mustStatus(409, "POST", "/api/approvals/"+replacement["approval_id"].(string)+"/approve", object{"reason": "过时"})
		current := m.task(t, "share", w, v, false)
		admin.mustStatus(200, "POST", "/api/approvals/"+current["approval_id"].(string)+"/approve", object{"reason": "核实公开范围"})
		m.closeTask(t, "share", w, v, current, "finish")
	} else {
		shared := m.task(t, "share", w, v, false)
		m.closeTask(t, "share", w, v, shared, "finish")
	}
	m.checkCount(t, "select count(*) from works where visibility='public'", 1)
	topic := m.community(t, "topic", w, v, "")
	m.community(t, "reply", w, v, topic["topic_id"].(string))
}
func TestM4Central(t *testing.T) { m, _ := writerEnv(t, false); m.business(t, nil) }
func TestM4Direct(t *testing.T)  { m, reads := writerEnv(t, true); m.business(t, reads) }

func (m *writePeer) fresh(t *testing.T) (object, object) {
	t.Helper()
	work := object{"title": "确认私稿", "kind": "doc", "allowFork": false}
	c, b := m.preview(t, "draft.create", object{"intent": platform.Hash(work)}, 0)
	bindStep(c, b, object{"work": work, "version": object{"semver": "v1.0.0", "publish": false, "files": []object{{"path": "a.md", "content": "# 安全", "encoding": "utf8"}}, "license": object{"kind": "spdx", "id": "MIT"}, "creation": object{}}})
	return c, work
}
func TestM4RecoveryAndLimits(t *testing.T) {
	m, _ := writerEnv(t, false)
	c, work := m.fresh(t)
	cap := m.w.Registration()
	cap["iss"] = m.w.Issuer
	cap["operation"] = "draft.create"
	cap["scope"] = "yaji:publish"
	m.internal(t, m.gateway, "delegation-capabilities", cap, 403)
	m.internal(t, m.auth, "delegation-capabilities", cap, 200)
	m.internal(t, m.auth, "review-facts", cap, 403)
	bad := m.form(c)
	bad.Add("scope", "yaji:publish")
	if code, _, _ := postForm(t, m.testEnv.origin, "/oauth/token", bad); code != 400 {
		t.Fatal("duplicate form")
	}
	token := m.grantWrite(t, c)
	if m.result(t, c)["state"] != "unknown" {
		t.Fatal("missing result")
	}
	for _, name := range []string{"yaji_whoami", "yaji_approve_action", "yaji_create_version", "yaji_list_my_works"} {
		code, _, _ := mcpPost(t, m.testEnv.origin, token, object{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": object{"name": name, "arguments": object{}}})
		if code != 403 {
			t.Fatal(name)
		}
	}
	web := m.newClient()
	web.t = t
	if code, _, _ := web.do("GET", "/api/me", nil, "", map[string]string{"Authorization": "Bearer " + token}); code != 401 {
		t.Fatal("web", code)
	}
	m.down.Store(true)
	m.ping(t, token, 503)
	m.down.Store(false)
	m.denyUse.Store(m.uses.Load() + 2)
	m.call(t, c, work, token, 403)
	if m.result(t, c)["state"] != "failed" {
		t.Fatal("failed result")
	}
	m.checkCount(t, "select count(*) from works", 0)
	token = m.grantWrite(t, c)
	m.holdUse.Store(m.uses.Load() + 2)
	done := make(chan int, 1)
	arguments := maps.Clone(work)
	arguments["idempotency_key"] = c["idempotency_key"]
	go func() {
		status, _, _ := mcpPost(t, m.testEnv.origin, token, object{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": object{"name": "yaji_create_work", "arguments": arguments}})
		done <- status
	}()
	select {
	case <-m.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("final use")
	}
	if m.result(t, c)["state"] != "pending" {
		t.Fatal("pending")
	}
	status, out, _ := mcpPost(t, m.testEnv.origin, token, object{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": object{"name": "yaji_create_work", "arguments": arguments}})
	if status != 200 || out["result"].(object)["structuredContent"].(object)["code"] != "processing" {
		t.Fatal("duplicate in flight")
	}
	close(m.resume)
	if <-done != 200 || m.result(t, c)["state"] != "committed" {
		t.Fatal("lost response")
	}
	fresh, _ := m.fresh(t)
	fresh["idempotency_key"] = c["idempotency_key"]
	if m.result(t, fresh)["state"] != "committed" {
		t.Fatal("new context reconciliation")
	}
	m.checkCount(t, "select count(*) from works", 1)
	m.checkCount(t, "select count(*) from operations", 1)
	m.checkCount(t, "select count(*) from idempotency_keys", 1)
	m.revoked.Store(true)
	m.ping(t, token, 401)
	m.revoked.Store(false)
	m.ping(t, token, 401)
	if err := m.srv.Auth.StartWriters(t.Context()); err != nil {
		t.Fatal(err)
	}
	m.ping(t, token, 401)
	m.checkCount(t, "select count(*) from reviewed_steps where state='committed'", 1)
}
func TestM4Events(t *testing.T) {
	m, reads := writerEnv(t, true)
	c, _ := m.fresh(t)
	first := m.grantWrite(t, c)
	sid := m.identity["login_sid"].(string)
	read := m.exchange(t, reads.form(t, "Pair-A", sid, "lotus-reader"), 200, "")["access_token"].(string)
	m.identity["login_sid"] = ids.Token(24)
	secondDecision, _ := m.fresh(t)
	second := m.grantWrite(t, secondDecision)
	event := func(n int, kind string, data object) object {
		d := m.w.Registration()
		maps.Copy(d, object{"iss": m.w.Issuer, "sub": "Pair-A", "event_id": ids.Token(20), "seq": n, "occurred_at": time.Now().Unix(), "type": kind})
		maps.Copy(d, data)
		m.head.Store(max(int64(n), m.head.Load()))
		if m.internal(t, m.auth, "identity-events", d, 200)["result"] != "applied" {
			t.Fatal(kind)
		}
		return d
	}
	e := event(1, "login.revoked", object{"login_sid": sid})
	if m.internal(t, m.auth, "identity-events", e, 200)["result"] != "duplicate" {
		t.Fatal("duplicate")
	}
	m.ping(t, first, 401)
	m.ping(t, second, 200)
	event(3, "family.changed", object{"family": "share", "family_generation": 2})
	m.ping(t, second, 503)
	event(2, "family.changed", object{"family": "publish", "family_generation": 2})
	m.ping(t, second, 200)
	event(4, "family.changed", object{"family": "draft", "family_generation": 2})
	m.ping(t, second, 401)
	m.ping(t, read, 200)
	if code, _, _ := postForm(t, m.testEnv.origin, "/oauth/token", m.form(secondDecision)); code == 200 {
		t.Fatal("old generation")
	}
	m.identity["family_generation"] = 2
	newer, _ := m.fresh(t)
	newToken := m.grantWrite(t, newer)
	event(5, "delegation.changed", object{"generation": 2})
	m.ping(t, newToken, 401)
	m.identity["generation"] = 2
	c, _ = m.fresh(t)
	last := m.grantWrite(t, c)
	event(6, "subject.changed", object{"subject_version": 2})
	event(7, "subject.changed", object{"subject_version": 3})
	m.ping(t, last, 401)
	m.identity["subject_version"] = 3
	c, _ = m.fresh(t)
	last = m.grantWrite(t, c)
	event(8, "issuer.restarted", object{"issuer_epoch": 2})
	m.ping(t, last, 401)
	e["login_sid"] = ids.Token(24)
	m.internal(t, m.auth, "identity-events", e, 409)
	m.checkCount(t, "select count(*) from write_registrations where blocked and received=8", 1)
}

func TestM4ExistingTasksAndChangedVersion(t *testing.T) {
	m, _ := writerEnv(t, false)
	w, v := m.draft(t)
	for _, family := range []string{"publish", "share"} {
		start, basis := m.preview(t, family+".start", object{"work_id": w, "version_id": v}, 0)
		args := object{"workId": w, "versionId": v, "goal": family}
		payload := maps.Clone(args)
		payload["action"] = family
		payload["expectedSnapshot"] = basis["expectedSnapshot"]
		bindStep(start, basis, payload)
		if family == "publish" {
			token := m.grantWrite(t, start)
			if _, e := m.store.Exec(t.Context(), "update work_versions set notes='changed' where id=$1", v); e != nil {
				t.Fatal(e)
			}
			m.call(t, start, args, token, 403)
			m.checkCount(t, "select count(*) from agent_tasks", 0)
			start, basis = m.preview(t, family+".start", object{"work_id": w, "version_id": v}, 0)
			payload["expectedSnapshot"] = basis["expectedSnapshot"]
			bindStep(start, basis, payload)
		}
		first := m.execute(t, start, args)
		task := first["task_id"]
		current, projection := m.preview(t, family+".advance", object{"work_id": w, "version_id": v, "task_id": task}, 1)
		payload["taskId"] = task
		payload["revision"] = 1
		payload["expectedSnapshot"] = projection["expectedSnapshot"]
		bindStep(current, projection, payload)
		params := platform.Only(payload, "taskId revision action expectedSnapshot")
		bad := maps.Clone(params)
		bad["revision"] = 2
		token := m.grantWrite(t, current)
		m.call(t, current, bad, token, 403)
		step := m.execute(t, current, params)
		m.closeTask(t, family, w, v, step, "finish")
	}
}
func TestM4BindingAndExpiry(t *testing.T) {
	m, _ := writerEnv(t, true)
	c, work := m.fresh(t)
	form := m.form(c)
	form.Set("scope", "yaji:read")
	if code, out, _ := postForm(t, m.testEnv.origin, "/oauth/token", form); code != 400 || out["error"] != "invalid_scope" {
		t.Fatal("scope")
	}
	m.down.Store(true)
	form = m.form(c)
	if code, _, _ := postForm(t, m.testEnv.origin, "/oauth/token", form); code != 503 {
		t.Fatal("outage")
	}
	m.down.Store(false)
	if code, out, _ := postForm(t, m.testEnv.origin, "/oauth/token", form); code != 400 || out["error"] != "invalid_client" {
		t.Fatal("proof refund")
	}
	token := m.grantWrite(t, c)
	for _, body := range []object{
		{"jsonrpc": "2.0", "method": "tools/call", "id": 1, "params": object{"name": "yaji_create_work", "arguments": work, "_meta": object{}}},
		{"jsonrpc": "2.0", "method": "tools/call", "id": 1, "params": object{"name": "yaji_create_work", "arguments": object{"title": "a", "_meta": object{}}}},
	} {
		code, out, _ := mcpPost(t, m.testEnv.origin, token, body)
		if code != 200 || out["error"].(object)["code"] != float64(-32602) {
			t.Fatal("rpc shape")
		}
	}
	if status, _, _ := mcpPost(t, m.testEnv.origin, token, object{"method": "tools/call", "id": 1, "jsonrpc": "2.0", "params": object{"name": "yaji_create_work", "arguments": object{"title": strings.Repeat("a", 1<<20)}}}); status != 413 {
		t.Fatal("size")
	}
	if _, e := m.store.Exec(t.Context(), "update users set status='disabled';update users set status='active'"); e != nil {
		t.Fatal(e)
	}
	m.ping(t, token, 401)
	c, _ = m.fresh(t)
	token = m.grantWrite(t, c)
	if _, e := m.store.Exec(t.Context(), "update write_tokens set expires_at=now() where revoked_at is null"); e != nil {
		t.Fatal(e)
	}
	m.ping(t, token, 401)
	c, _ = m.fresh(t)
	token = m.grantWrite(t, c)
	if e := m.srv.Auth.StartWriters(t.Context()); e != nil {
		t.Fatal(e)
	}
	m.ping(t, token, 401)
	m.checkCount(t, "select count(*) from works", 0)
}

func TestM4MixedRelations(t *testing.T) {
	env := standalone(t)
	direct, _ := attachWriter(t, env, true, false)
	central, _ := attachWriter(t, env, false, true)
	if err := env.srv.Auth.CheckWriteHead(t.Context(), direct.w); err != nil {
		t.Fatal(err)
	}
	c1, work := direct.fresh(t)
	c2, _ := central.fresh(t)
	form := direct.form(c1)
	form.Set("client_id", central.w.ClientID)
	if code, out, _ := postForm(t, env.origin, "/oauth/token", form); code != 400 || out["error"] != "invalid_client" {
		t.Fatal("cross-client proof")
	}
	a := direct.grantWrite(t, c1)
	b := central.grantWrite(t, c2)
	env.checkCount(t, "select count(*) from users", 2)
	direct.call(t, c1, work, a, 200)
	in := platform.First(c2)
	in["decision_id"] = c2["decision_id"]
	in["kind"] = "result"
	in["idempotency_key"] = c1["idempotency_key"]
	central.internal(t, central.gateway, "review-facts", in, 403)
	central.down.Store(true)
	env.ping(t, b, 503)
	env.ping(t, a, 200)
	central.down.Store(false)
	event := direct.w.Registration()
	maps.Copy(event, object{"iss": direct.w.Issuer, "sub": "Pair-A", "event_id": ids.Token(20), "occurred_at": time.Now().Unix(), "type": "policy.changed", "policy_version": 2, "seq": 1})
	direct.internal(t, direct.auth, "identity-events", event, 200)
	env.ping(t, a, 401)
	env.ping(t, b, 200)
	central.call(t, c2, work, b, 200)
	env.checkCount(t, "select count(distinct owner_id) from works", 2)
	event = object{"event_id": ids.Token(20), "occurred_at": time.Now().Unix(), "type": "session.revoked", "iss": central.w.Issuer, "sub": firstSub, "platform_sid": firstSID, "subject_version": 1, "reason": "logout"}
	req, _ := http.NewRequest("POST", central.origin+"/internal/v1/identity-events", bytes.NewReader(mustMarshalM4(t, event)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-ID", ids.Token(18))
	response, err := central.auth.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatal("central event", response.StatusCode)
	}
	env.ping(t, b, 401)
}
func mustMarshalM4(t *testing.T, x any) []byte {
	t.Helper()
	data, e := json.Marshal(x)
	if e != nil {
		t.Fatal(e)
	}
	return data
}
