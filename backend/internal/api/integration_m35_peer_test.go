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
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"yaji/internal/auth"
	"yaji/internal/ids"
	"yaji/internal/platform"
)

type m35Peer struct {
	*testEnv
	issuer           string
	fixture          []byte
	readers          map[string]*rsa.PrivateKey
	signing          *rsa.PrivateKey
	outage, mismatch atomic.Bool
	head             atomic.Int64
	events           string
	peer             *http.Client
	issued           sync.Map
}

func (e *testEnv) sources(t *testing.T, direct bool) *m35Peer {
	t.Helper()
	dir := t.TempDir() + "/"
	m := &m35Peer{testEnv: e, readers: map[string]*rsa.PrivateKey{}}
	var err error
	m.fixture, err = os.ReadFile("testdata/oiam-m3.5.json")
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, data []byte) string {
		if err := os.WriteFile(dir+name, data, 0600); err != nil {
			t.Fatal(err)
		}
		return dir + name
	}
	secret := ids.Token(24)
	webKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	var codes sync.Map
	op := httptest.NewUnstartedServer(nil)
	op.TLS = e.apiServer.TLS.Clone()
	base := "https://localhost:" + fmt.Sprint(op.Listener.Addr().(*net.TCPAddr).Port)
	m.issuer = base + "/cloud"
	op.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		path := strings.SplitN(r.URL.Path, "/", 3)
		if len(path) != 3 {
			w.WriteHeader(404)
			return
		}
		issuer := base + "/" + path[1]
		web := path[1] + "-web"
		switch path[2] {
		case ".well-known/openid-configuration":
			json.NewEncoder(w).Encode(object{"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token", "jwks_uri": issuer + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
		case "keys":
			w.Write(testJWKS(webKey, "web"))
		case "authorize":
			q := r.URL.Query()
			if q.Get("client_id") != web || q.Get("redirect_uri") != e.origin+"/api/auth/oidc/callback" || q.Get("code_challenge_method") != "S256" || q.Get("nonce") == "" {
				w.WriteHeader(400)
				return
			}
			code := ids.Token(24)
			codes.Store(code, q)
			http.Redirect(w, r, q.Get("redirect_uri")+"?"+url.Values{"code": {code}, "state": {q.Get("state")}, "iss": {issuer}}.Encode(), 302)
		case "token":
			id, pass, ok := r.BasicAuth()
			v, exists := codes.LoadAndDelete(r.FormValue("code"))
			if !ok || id != web || pass != secret || !exists {
				w.WriteHeader(400)
				return
			}
			q := v.(url.Values)
			if q.Get("client_id") != id || auth.S256Challenge(r.FormValue("code_verifier")) != q.Get("code_challenge") || r.FormValue("redirect_uri") != q.Get("redirect_uri") {
				w.WriteHeader(400)
				return
			}
			now := time.Now().Unix()
			sub := q.Get("test_sub")
			if sub == "" {
				sub = "Pair-A"
			}
			payload := object{"iss": issuer, "sub": sub, "aud": web, "nonce": q.Get("nonce"), "iat": now, "exp": now + 120}
			if issuer == m.issuer {
				payload["login_sid"] = q.Get("test_sid")
				if q.Get("test_sid") == "" {
					payload["login_sid"] = ids.Token(24)
				}
				payload["policy_version"] = 1
				payload["subject_version"] = 1
			}
			json.NewEncoder(w).Encode(object{"access_token": ids.Token(24), "token_type": "Bearer", "id_token": signedTestJWT(webKey, object{"alg": "RS256", "kid": "web", "typ": "JWT"}, payload)})
		default:
			w.WriteHeader(404)
		}
	})
	op.StartTLS()
	t.Cleanup(op.Close)
	subjects := []string{"Pair-A", "pair-A", "Pair-B", "Pair-C", "Pair-D", "Pair-E"}
	cfg := []platform.Registration{}
	for _, id := range []string{"enterprise", "partner", "cloud"} {
		if id == "cloud" && !direct {
			continue
		}
		issuer := base + "/" + id
		cfg = append(cfg, platform.Registration{ID: id, Label: id, Issuer: issuer, WebClient: id + "-web", Secret: write("rp", []byte(secret)), CA: write("public", e.op.publicCA), Authorization: issuer + "/authorize", Token: issuer + "/token", JWKS: issuer + "/keys", Subjects: subjects, Provision: id != "partner"})
	}
	var receiver *httptest.Server
	if direct {
		t.Setenv("YAJI_DIRECT_ENABLED", "true")
		ca, k, _ := testPKI(dir, "pairCA", nil, nil)
		_, _, source := testPKI(dir, "pair-localhost", ca, k)
		testPKI(dir, "pair-receiver.test", ca, k)
		pool := x509.NewCertPool()
		pool.AddCert(ca)
		internal := httptest.NewUnstartedServer(http.HandlerFunc(m.status))
		internal.TLS = &tls.Config{Certificates: []tls.Certificate{source}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool}
		internal.StartTLS()
		t.Cleanup(internal.Close)
		receiver = httptest.NewUnstartedServer(nil)
		address := receiver.Listener.Addr().String()
		m.events = "https://receiver.test:" + fmt.Sprint(receiver.Listener.Addr().(*net.TCPAddr).Port) + "/internal/direct/v1/identity-events"
		m.peer = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{Certificates: []tls.Certificate{source}, RootCAs: pool}, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, address)
		}}}
		m.signing, _ = rsa.GenerateKey(rand.Reader, 2048)
		api := strings.Replace(internal.URL, "127.0.0.1", "localhost", 1) + "/internal/direct/v1/"
		pair := &platform.Pair{Addr: address, SourceDNS: "localhost", ReceiverDNS: "receiver.test", Status: api + "access-status", Events: m.events, Reconcile: api + "reconcile", CA: dir + "pairCA.crt", Cert: dir + "pair-receiver.test.crt", Key: dir + "pair-receiver.test.key", UserKeys: write("user", testJWKS(m.signing, "delegate-1"))}
		for _, id := range []string{"lotus-reader", "other-reader"} {
			key, _ := rsa.GenerateKey(rand.Reader, 2048)
			m.readers[id] = key
			pair.Clients = append(pair.Clients, platform.ReaderConfig{ID: id, Resource: e.origin + "/mcp", Endpoint: e.origin + "/oauth/token", Keys: write(id, testJWKS(key, "reader-1")), Subjects: subjects})
		}
		cfg[len(cfg)-1].Direct = pair
		cfg[len(cfg)-1].WebSubjects = subjects[:len(subjects)-1]
	}
	raw, _ := json.Marshal(cfg)
	t.Setenv("YAJI_PROVIDERS_FILE", write("registration", raw))
	if err = e.cfg.ConfigurePlatform(); err != nil {
		t.Fatal(err)
	}
	if err = e.srv.Auth.SyncSources(t.Context()); err != nil {
		t.Fatal(err)
	}
	if direct {
		p := e.cfg.Providers["cloud"]
		receiver.Config.Handler = e.srv.Auth.DirectEvents(p)
		receiver.TLS = p.ServerTLS
		receiver.StartTLS()
		t.Cleanup(receiver.Close)
		m.sync(t)
	}
	return m
}
func (m *m35Peer) sync(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	done := make(chan struct{})
	go func() { m.srv.Auth.ReconcileDirect(ctx, m.cfg.Providers["cloud"]); close(done) }()
	defer func() { stop(); <-done }()
	for range 120 {
		var ok bool
		if e := m.store.QueryRow(ctx, "select checked_at is not null from direct_streams where issuer=$1", m.issuer).Scan(&ok); e == nil && ok {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("reconciliation failed")
}
func (m *m35Peer) status(w http.ResponseWriter, r *http.Request) {
	var req object
	if m.outage.Load() || r.TLS.PeerCertificates[0].DNSNames[0] != "receiver.test" || r.Method != "POST" || !platform.Reference(r.Header.Get("X-Request-ID")) || json.NewDecoder(r.Body).Decode(&req) != nil || req["iss"] != m.issuer || req["profile"] != platform.DirectProfile {
		w.WriteHeader(503)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if strings.HasSuffix(r.URL.Path, "/reconcile") {
		req["head_seq"] = m.head.Load()
		json.NewEncoder(w).Encode(req)
		return
	}
	if req["stage"] == "web" {
		if req["client_id"] != "cloud-web" || req["resource"] != m.origin {
			w.WriteHeader(403)
			return
		}
	} else {
		a, ok := m.issued.Load(req["assertion_jti"])
		if !ok || req["stage"] != "use" && req["stage"] != "exchange" {
			w.WriteHeader(403)
			return
		}
		for _, k := range []string{"sub", "login_sid", "client_id", "scope", "purpose", "resource", "generation", "subject_version", "policy_version"} {
			if req[k] != a.(object)[k] {
				w.WriteHeader(403)
				return
			}
		}
	}
	if m.mismatch.Load() {
		req["stage"] = "other"
	}
	req["active"] = true
	req["checked_at"] = time.Now().Unix()
	req["expires_at"] = time.Now().Unix() + 600
	json.NewEncoder(w).Encode(req)
}
func (m *m35Peer) web(t *testing.T, id, sub, sid string, want int) *testClient {
	t.Helper()
	c := m.newClient()
	c.t = t
	path := "/works/example?version=version-1#read"
	status, h, _ := c.do("GET", "/api/auth/oidc/start?provider="+id+"&return_to="+url.QueryEscape(path), nil, "", nil)
	if status != 302 {
		t.Fatalf("start %d", status)
	}
	status, h, _ = c.do("GET", h.Get("Location")+"&test_sub="+url.QueryEscape(sub)+"&test_sid="+sid, nil, "", nil)
	if status != 302 {
		t.Fatal("authorize", status)
	}
	status, h, _ = c.do("GET", h.Get("Location"), nil, "", nil)
	if status != want {
		t.Fatalf("callback %d expected %d", status, want)
	}
	if want == 303 {
		if h.Get("Location") != path {
			t.Fatal("deep link")
		}
		sessionIdentity(t, c)
	}
	return c
}
func (m *m35Peer) form(t *testing.T, sub, sid, id string) url.Values {
	t.Helper()
	var f object
	if json.Unmarshal(m.fixture, &f) != nil {
		t.Fatal("fixture")
	}
	u, c := f["user"].(object), f["client"].(object)
	for _, claims := range []object{u, c} {
		claims["aud"] = m.origin + "/oauth/token"
		claims["iat"] = time.Now().Unix()
		claims["exp"] = time.Now().Unix() + 60
		claims["jti"] = ids.Token(24)
	}
	u["iss"] = m.issuer
	u["sub"] = sub
	u["login_sid"] = sid
	u["client_id"] = id
	u["resource"] = m.origin + "/mcp"
	for _, key := range []string{"generation", "subject_version", "policy_version"} {
		u[key] = float64(1)
	}
	c["iss"] = id
	c["sub"] = id
	m.issued.Store(u["jti"], u)
	form := url.Values{}
	for k, v := range f["form"].(object) {
		form.Set(k, v.(string))
	}
	form.Set("client_id", id)
	form.Set("resource", m.origin+"/mcp")
	form.Set("assertion", signedTestJWT(m.signing, f["user_header"].(object), u))
	form.Set("client_assertion", signedTestJWT(m.readers[id], f["client_header"].(object), c))
	return form
}
func (m *m35Peer) send(t *testing.T, event object, want int) {
	t.Helper()
	event["profile"] = platform.DirectProfile
	event["iss"] = m.issuer
	if event["occurred_at"] == nil {
		event["occurred_at"] = time.Now().Unix()
		event["event_id"] = ids.Token(24)
	}
	for {
		old := m.head.Load()
		if m.head.CompareAndSwap(old, max(old, int64(event["seq"].(int)))) {
			break
		}
	}
	raw, _ := json.Marshal(event)
	req, _ := http.NewRequest("POST", m.events, bytes.NewReader(raw))
	req.Header.Set("X-Request-ID", ids.Token(20))
	req.Header.Set("Content-Type", "application/json")
	resp, err := m.peer.Do(req)
	if err != nil {
		t.Fatal("event transport")
	}
	defer resp.Body.Close()
	var out object
	json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != want || want == 200 && (!slices.Contains([]any{"applied", "duplicate"}, out["result"]) || out["event_id"] != event["event_id"]) {
		t.Fatalf("event %v got %d", event["seq"], resp.StatusCode)
	}
}
