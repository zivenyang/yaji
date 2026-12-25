package api_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"

	"yaji/internal/auth"
	"yaji/internal/ids"
	"yaji/internal/platform"
)

// The synthetic source and issuer exist only in this test executable.
type testProvider struct {
	m3               *delegationPeer
	pin              string
	issuer, origin   string
	codes            sync.Map
	invalid          atomic.Pointer[string]
	version          atomic.Int64
	outage, disabled atomic.Bool
	peer             *http.Client
	events           string
	publicCA         []byte
}

func testPKI(dir, name string, root *x509.Certificate, key *rsa.PrivateKey) (*x509.Certificate, *rsa.PrivateKey, tls.Certificate) {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), BasicConstraintsValid: true, IsCA: root == nil, DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
	c.Subject.CommonName = name
	c.KeyUsage = x509.KeyUsageDigitalSignature
	if root == nil {
		c.KeyUsage |= x509.KeyUsageCertSign
		root = c
		key = k
	} else {
		u, _ := url.Parse("spiffe://oiam.local/" + name)
		if name == "m5-direct-authority" {
			u, _ = url.Parse("spiffe://direct.local/authority")
		}
		if name == "m5-direct-art" {
			u, _ = url.Parse("spiffe://direct.local/resource/art")
		}
		if strings.HasPrefix(name, "pair-") {
			c.DNSNames = []string{strings.TrimPrefix(name, "pair-")}
			c.IPAddresses = nil
		} else if name != "site" {
			c.URIs = []*url.URL{u}
		}
		c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}
	}
	raw, err := x509.CreateCertificate(rand.Reader, c, root, &k.PublicKey, key)
	if err != nil {
		panic(err)
	}
	b := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw})
	priv := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)})
	if os.WriteFile(filepath.Join(dir, name+".crt"), b, 0600) != nil || os.WriteFile(filepath.Join(dir, name+".key"), priv, 0600) != nil {
		panic("test PKI")
	}
	pair, err := tls.X509KeyPair(b, priv)
	if err != nil {
		panic(err)
	}
	return pair.Leaf, k, pair
}
func (f *testProvider) start(ts *httptest.Server, svc *auth.Service) error {
	dir, err := os.MkdirTemp("", "yaji-oidc-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	dir += "/"
	ca, k, _ := testPKI(dir, "ca", nil, nil)
	_, _, op := testPKI(dir, "oiam", ca, k)
	testPKI(dir, "yaji", ca, k)
	pub, pk, _ := testPKI(dir, "public", nil, nil)
	f.publicCA = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: pub.Raw})
	_, _, web := testPKI(dir, "web", pub, pk)
	_, signing, _ := testPKI(dir, "sign", pub, pk)
	hash := sha256.Sum256(web.Leaf.RawSubjectPublicKeyInfo)
	f.pin = base64.StdEncoding.EncodeToString(hash[:])
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	tlsCfg := &tls.Config{Certificates: []tls.Certificate{op}, ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert, RootCAs: pool}
	f.peer = &http.Client{Transport: &http.Transport{TLSClientConfig: tlsCfg}}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{RootCAs: x509.NewCertPool()}
	tr.TLSClientConfig.RootCAs.AddCert(pub)
	http.DefaultTransport = tr
	ts.TLS = &tls.Config{Certificates: []tls.Certificate{web}}
	f.origin = "https://" + ts.Listener.Addr().String()
	f.version.Store(1)
	status := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f.outage.Load() {
			w.WriteHeader(503)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/internal/v2/") {
			f.m3.serve(f, w, r)
			return
		}
		var b platform.Binding
		if r.URL.Path != "/internal/v1/access-status" || r.Method != "POST" || r.Header.Get("X-Request-ID") == "" || r.TLS.PeerCertificates[0].URIs[0].String() != "spiffe://oiam.local/yaji" || json.NewDecoder(r.Body).Decode(&b) != nil || b.Issuer != f.issuer || b.Application != "yaji" || !platform.Subject(b.Sub) || !(b.Mode == "session" && b.SID != "" || b.Mode == "subject" && b.SID == "") {
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		ok := !f.disabled.Load() && (b.Version == 0 && b.Policy == 0 || b.Version == f.version.Load() && b.Policy == 1)
		out := platform.Status{Checked: time.Now().Unix(), Active: &ok}
		if ok {
			out.Binding = b
			out.Version = f.version.Load()
			out.Policy = 1
			if b.Mode == "session" {
				out.Expires = time.Now().Unix() + 2400
			}
		}
		json.NewEncoder(w).Encode(out)
	}))
	status.TLS = tlsCfg
	status.StartTLS()
	secret := ids.Token(32)
	if err = os.WriteFile(dir+"secret", []byte(secret), 0600); err != nil {
		return err
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: signing}, (&jose.SignerOptions{}).WithHeader("kid", "k"))
	if err != nil {
		return err
	}
	provider := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			json.NewEncoder(w).Encode(map[string]any{"issuer": f.issuer, "authorization_endpoint": f.issuer + "/authorize", "token_endpoint": f.issuer + "/token", "jwks_uri": f.issuer + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
		case "/keys":
			json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &signing.PublicKey, KeyID: "k", Algorithm: "RS256", Use: "sig"}}})
		case "/authorize":
			q := r.URL.Query()
			if q.Get("redirect_uri") != f.origin+"/api/auth/oidc/callback" || q.Get("client_id") != "yaji-web" || q.Get("scope") != "openid" || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || q.Get("nonce") == "" || q.Get("state") == "" {
				w.WriteHeader(400)
				return
			}
			for _, name := range []string{"sub", "sid"} {
				v, e := r.Cookie(name)
				if e != nil {
					w.WriteHeader(403)
					return
				}
				q.Set(name, v.Value)
			}
			code := ids.Token(32)
			f.codes.Store(code, q)
			http.Redirect(w, r, q.Get("redirect_uri")+"?code="+code+"&state="+q.Get("state"), 302)
		case "/token":
			id, pw, _ := r.BasicAuth()
			x, ok := f.codes.LoadAndDelete(r.FormValue("code"))
			if !ok || id != "yaji-web" || pw != secret || r.FormValue("grant_type") != "authorization_code" {
				w.WriteHeader(400)
				return
			}
			q := x.(url.Values)
			if q.Get("code_challenge") != auth.S256Challenge(r.FormValue("code_verifier")) || r.FormValue("redirect_uri") != q.Get("redirect_uri") {
				w.WriteHeader(400)
				return
			}
			now := time.Now().Unix()
			claims := map[string]any{"iss": f.issuer, "sub": q.Get("sub"), "aud": "yaji-web", "azp": "yaji-web", "iat": now, "exp": now + 300, "platform_sid": q.Get("sid"), "nonce": q.Get("nonce"), "subject_version": f.version.Load(), "policy_version": 1}
			fault := f.invalid.Load()
			if fault != nil {
				switch *fault {
				case "iat":
					claims["iat"] = now + 100
				case "exp":
					claims["exp"] = now - 1
				case "aud":
					claims["aud"] = "different"
				case "azp":
					claims["azp"] = ""
				case "multi":
					claims["aud"] = []string{"yaji-web", "other"}
					delete(claims, "azp")
				case "subject_version", "policy_version":
					claims[*fault] = 2
				case "signature":
				default:
					claims[*fault] = ""
				}
			}
			body, _ := json.Marshal(claims)
			sig, _ := signer.Sign(body)
			raw, _ := sig.CompactSerialize()
			if fault != nil && *fault == "signature" {
				raw = raw[:strings.LastIndex(raw, ".")+1] + "AAAA"
			}
			json.NewEncoder(w).Encode(map[string]any{"id_token": raw, "access_token": ids.Token(32), "token_type": "Bearer", "expires_in": 300})
		default:
			w.WriteHeader(404)
		}
	}))
	provider.TLS = &tls.Config{Certificates: []tls.Certificate{web}}
	provider.StartTLS()
	f.issuer = strings.Replace(provider.URL, "127.0.0.1", "localhost", 1)
	svc.Cfg.Platform, err = platform.New(f.origin, f.issuer, status.URL, dir+"secret", dir+"public.crt", dir+"ca.crt", dir+"yaji.crt", dir+"yaji.key")
	if err != nil {
		return err
	}
	f.m3, err = newDelegationPeer(f, status.URL, dir)
	if err != nil {
		return err
	}
	events := httptest.NewUnstartedServer(http.HandlerFunc(svc.Internal))
	events.TLS = svc.Cfg.Platform.ServerTLS
	events.StartTLS()
	f.events = events.URL + "/internal/v1/identity-events"
	return nil
}

func (c *testClient) signIn(path, sub, sid string) (int, http.Header, []byte) {
	c.t.Helper()
	u, _ := url.Parse(integrationEnv.op.issuer)
	c.hc.Jar.SetCookies(u, []*http.Cookie{{Name: "sub", Value: sub, Path: "/"}, {Name: "sid", Value: sid, Path: "/"}})
	for range 2 {
		code, h, b := c.do("GET", path, nil, "", nil)
		if code != 302 {
			c.t.Fatalf("OIDC redirect %d %.150s", code, b)
		}
		path = h.Get("Location")
	}
	return c.do("GET", path, nil, "", nil)
}
func (e *testEnv) platformUser(t *testing.T, sub, sid, display string) *testClient {
	t.Helper()
	c := e.newClient()
	c.t = t
	code, h, b := c.signIn("/api/auth/oidc/start", sub, sid)
	if code != 303 || h.Get("Location") != "/" {
		t.Fatalf("callback %d %.200s", code, b)
	}
	out := c.mustStatus(200, "GET", "/api/auth/session", nil)
	c.csrf = out["csrfToken"].(string)
	u := out["user"].(map[string]any)
	c.userID = u["id"].(string)
	c.username = u["username"].(string)
	if display != "" {
		c.mustStatus(200, "PATCH", "/api/me/profile", map[string]string{"displayName": display})
	}
	return c
}
func (e *testEnv) register(t *testing.T, display string) *testClient {
	userSeq++
	return e.platformUser(t, fmt.Sprintf("12345678-1234-4123-8123-%012d", userSeq), ids.Token(24), display)
}
func (e *testEnv) login(t *testing.T, username string) *testClient {
	var sub string
	if err := e.store.QueryRow(context.Background(), "select subject::text from users where username=$1", username).Scan(&sub); err != nil {
		t.Fatal(err)
	}
	return e.platformUser(t, sub, ids.Token(24), "")
}

func TestPlatformLifecycle(t *testing.T) {
	e := getEnv(t)
	const sub = "22222222-2222-4222-8222-222222222222"
	const other = "33333333-3333-4333-8333-333333333333"
	f := e.op
	defer func() { f.version.Store(1); f.disabled.Store(false); f.outage.Store(false) }()
	var users [6]*testClient
	var wg sync.WaitGroup
	for i := range users {
		wg.Add(1)
		go func() { defer wg.Done(); users[i] = e.platformUser(t, sub, fmt.Sprint("device", i), "") }()
	}
	wg.Wait()
	a := users[0]
	for _, c := range users {
		if c.userID != a.userID || c.username != a.username || strings.Contains(c.username, sub) {
			t.Fatal("unstable identity")
		}
	}
	a.mustStatus(200, "PATCH", "/api/me/profile", map[string]string{"displayName": "同名"})
	b := e.platformUser(t, other, "other", "同名")
	if b.userID == a.userID || b.username == a.username {
		t.Fatal("matched by name")
	}
	e.promoteAdmin(t, a)
	c := e.platformUser(t, sub, "device7", "")
	if c.username != a.username || c.mustStatus(200, "GET", "/api/me", nil)["user"].(map[string]any)["role"] != "admin" {
		t.Fatal("local role or name changed")
	}
	access, refresh, client := oauthFlowMCP(t, a, "http://127.0.0.1:53682/callback", "yaji:read")
	event := func(id, sid, reason, status string, v int64, want string) {
		t.Helper()
		data := map[string]any{"event_id": id, "type": "subject.changed", "sub": sub, "iss": f.issuer, "occurred_at": int64(1700000000), "subject_version": v, "reason": reason}
		if sid != "" {
			data["platform_sid"] = sid
			data["type"] = "session.revoked"
		} else {
			data["status"] = status
		}
		raw, _ := json.Marshal(data)
		req, _ := http.NewRequest("POST", f.events, strings.NewReader(string(raw)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Request-ID", ids.Token(16))
		res, er := f.peer.Do(req)
		if er != nil {
			t.Fatal(er)
		}
		defer res.Body.Close()
		var out map[string]string
		if json.NewDecoder(res.Body).Decode(&out) != nil || !(res.StatusCode == 200 && out["result"] == want || res.StatusCode == 409 && out["error"] == want) {
			t.Fatal(want, res.StatusCode, out)
		}
	}
	event("a", "device0", "logout", "", 1, "applied")
	event("a", "device0", "logout", "", 1, "duplicate")
	event("a", "device1", "logout", "", 1, "idempotency_conflict")
	a.mustStatus(401, "GET", "/api/me", nil)
	c.mustStatus(200, "GET", "/api/me", nil)
	if bad, _ := mcpCallTool(t, e.origin, access, "yaji_whoami", nil, ""); bad {
		t.Fatal("independent grant revoked on logout")
	}
	f.outage.Store(true)
	c.mustStatus(503, "PATCH", "/api/me/profile", map[string]string{"displayName": "failed"})
	c.mustStatus(503, "GET", "/api/me", nil)
	f.outage.Store(false)
	c.mustStatus(200, "GET", "/api/me", nil)
	users[1].mustStatus(200, "POST", "/api/auth/logout", nil)
	users[1].mustStatus(401, "GET", "/api/me", nil)
	f.disabled.Store(true)
	event("b", "", "suspended", "suspended", 2, "applied")
	c.mustStatus(401, "GET", "/api/me", nil)
	f.version.Store(3)
	f.disabled.Store(false)
	event("c", "", "reactivated", "active", 3, "applied")
	event("d", "", "suspended", "suspended", 2, "stale")
	event("e", "late", "switch", "", 1, "applied")
	c.mustStatus(401, "GET", "/api/me", nil)
	if code, _, _ := postForm(t, e.origin, "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "client_id": {client}, "refresh_token": {refresh}}); code != 400 {
		t.Fatal("revived refresh", code)
	}
	d := e.platformUser(t, sub, "new", "")
	if d.userID != a.userID {
		t.Fatal("re-provisioned")
	}
	f.version.Store(5)
	event("f", "", "password_reset", "active", 5, "applied")
	if code, _, _ := d.signIn("/api/auth/oidc/start", sub, "new2"); code != 403 {
		t.Fatal("gap fail open", code)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go e.srv.Auth.Reconcile(ctx)
	for range 100 {
		var pending bool
		if e.store.QueryRow(ctx, "select reconcile from platform_subjects where subject=$1", sub).Scan(&pending) == nil && !pending {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if e.platformUser(t, sub, "new3", "").userID != a.userID {
		t.Fatal("reconciliation")
	}
}

func TestPlatformValidation(t *testing.T) {
	e := getEnv(t)
	const sub = "11111111-1111-4111-8111-111111111111"
	defer e.op.invalid.Store(nil)
	for _, bad := range []string{"signature", "iss", "sub", "aud", "multi", "azp", "iat", "exp", "nonce", "platform_sid", "subject_version", "policy_version"} {
		e.op.invalid.Store(&bad)
		c := e.newClient()
		c.t = t
		if status, _, _ := c.signIn("/api/auth/oidc/start", sub, "device"); status != 403 {
			t.Fatal(bad, status)
		}
	}
	e.op.invalid.Store(nil)
	var members int
	if err := e.store.QueryRow(context.Background(), "select count(*) from users").Scan(&members); err != nil || members != 0 {
		t.Fatal(err, members)
	}
	for _, expired := range []bool{false, true} {
		c, other := e.newClient(), e.newClient()
		c.t = t
		other.t = t
		issuer, _ := url.Parse(e.op.issuer)
		c.hc.Jar.SetCookies(issuer, []*http.Cookie{{Name: "sub", Value: sub, Path: "/"}, {Name: "sid", Value: "device", Path: "/"}})
		p := "/api/auth/oidc/start?return_to=%2Fworks%2Ftest%3Fversion%3Dv1"
		for range 2 {
			status, h, _ := c.do("GET", p, nil, "", nil)
			if status != 302 {
				t.Fatal(status)
			}
			p = h.Get("Location")
		}
		if status, _, _ := other.do("GET", p, nil, "", nil); status != 403 {
			t.Fatal("wrong browser", status)
		}
		if expired {
			if _, err := e.store.Exec(context.Background(), "update oidc_transactions set expires_at=now()"); err != nil {
				t.Fatal(err)
			}
		}
		status, h, _ := c.do("GET", p, nil, "", nil)
		if expired && status != 403 || !expired && (status != 303 || h.Get("Location") != "/works/test?version=v1") {
			t.Fatal("callback", status)
		}
		if status, _, _ := c.do("GET", p, nil, "", nil); status != 403 {
			t.Fatal("callback replay", status)
		}
	}
}

func TestPlatformBrowser(t *testing.T) {
	if os.Getenv("YAJI_TEST_CHROME") != "1" {
		t.Skip("set YAJI_TEST_CHROME=1 with local Chrome and playwright-core")
	}
	e := getEnv(t)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, e.op.publicCA, 0600); err != nil {
		t.Fatal(err)
	}
	for _, script := range []string{"m2-web.cjs", "rc10-web.cjs", "rc9-web.cjs", "rc8-web.cjs"} {
		e.reset(t)
		cmd := exec.Command("node", "../../../scripts/agent-client-e2e/"+script)
		cmd.Env = append(os.Environ(), "GA_INSTANCE_ID="+e.cfg.InstanceID, "NODE_EXTRA_CA_CERTS="+ca, "GA_BASE_URL="+e.origin, "YAJI_TEST_ISSUER="+e.op.issuer, "YAJI_TEST_SPKI="+e.op.pin)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("chrome %v %.500s", err, b)
		} else {
			t.Log(string(b))
		}
	}
	dir := t.TempDir()
	writeSession(t, e, e.register(t, "Chrome"), dir)
	for _, decision := range []string{"approve", "deny"} {
		args := []string{"../../../scripts/oauth-consent-browser.mjs", "--base", e.origin, "--session-file", dir + "/session", "--decision", decision, "--out", dir + "/result.json"}
		if decision == "approve" {
			args = append(args, "--token")
		}
		cmd := exec.Command("node", args...)
		cmd.Env = append(os.Environ(), "NODE_EXTRA_CA_CERTS="+ca, "YAJI_TEST_SPKI="+e.op.pin)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("consent %s %v %.400s", decision, err, b)
		}
		t.Log("Chrome consent", decision, "PASS")
	}
}

func TestPlatformClients(t *testing.T) {
	if os.Getenv("YAJI_TEST_CLI") != "1" {
		t.Skip("requires local Codex and Claude Code")
	}
	e := getEnv(t)
	c := e.register(t, "CLI")
	dir := t.TempDir()
	writeSession(t, e, c, dir)
	script, _ := filepath.Abs("../../../scripts/agent-client-e2e/oauth_login.py")
	cc, _ := exec.LookPath("claude")
	codex, _ := exec.LookPath("codex")
	for _, client := range []string{"codex", "cc"} {
		t.Run(client, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 110*time.Second)
			defer cancel()
			env := []string{"HOME=" + dir, "PATH=" + os.Getenv("PATH"), "CLAUDE_CONFIG_DIR=" + dir + "/cc", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "CODEX_HOME=" + dir, "E2E_CLAUDE_BIN=" + cc, "E2E_CODEX_BIN=" + codex, "NO_PROXY=127.0.0.1,localhost"}
			if client == "cc" {
				l, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				port := fmt.Sprint(l.Addr().(*net.TCPAddr).Port)
				l.Close()
				id := registerConsentClient(t, c, "http://localhost:"+port+"/callback", strings.Join(auth.SupportedScopes, " "))
				setup := exec.CommandContext(ctx, cc, "mcp", "add", "--transport", "http", "--scope", "local", "--client-id", id, "--callback-port", port, "yaji", e.origin+"/mcp")
				setup.Dir = dir
				setup.Env = env
				if err := setup.Run(); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.CommandContext(ctx, "python3", script, "--client", client, "--state-file", dir+"/state", "--session-file", dir+"/session", "--ca-cert", dir+"/ca.pem", "--workdir", dir, "--client-home", dir, "--log", dir+"/"+client+".json")
			cmd.Dir = dir
			cmd.Env = env
			err := cmd.Run()
			raw, _ := os.ReadFile(dir + "/" + client + ".json")
			var out map[string]any
			_ = json.Unmarshal(raw, &out)
			t.Log(client, out["clientVersion"], out["authorizeGet"], out["authorizePost"], out["callbackDelivery"], out["status"])
			if err != nil || out["status"] != "PASS" {
				t.Fatal("client login failed", err)
			}
		})
	}
	var n int
	if err := e.store.QueryRow(context.Background(), "select count(distinct client_id) from oauth_tokens where user_id=$1 and kind='access' and resource=$2", c.userID, e.origin+"/mcp").Scan(&n); err != nil || n != 2 {
		t.Fatal("MCP grant count", n, err)
	}
}

func writeSession(t *testing.T, e *testEnv, c *testClient, dir string) {
	u, _ := url.Parse(e.origin)
	jar := "# Netscape HTTP Cookie File\n"
	for _, v := range c.hc.Jar.Cookies(u) {
		jar += fmt.Sprintf("%s\tFALSE\t/\tTRUE\t%d\t%s\t%s\n", u.Hostname(), time.Now().Unix()+300, v.Name, v.Value)
	}
	for name, data := range map[string]string{"session": jar, "ca.pem": string(e.op.publicCA), "state": "GA_BASE_URL=" + e.origin + "\n", "config.toml": "mcp_oauth_credentials_store = \"file\"\n[mcp_servers.yaji]\nurl = \"" + e.origin + "/mcp\"\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
}
