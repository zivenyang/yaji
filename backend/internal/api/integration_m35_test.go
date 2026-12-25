package api_test

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"testing"
	"time"
	"yaji/internal/app"
	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/ids"
	"yaji/internal/storage"
)

// Do not call getEnv here: the older test harness starts a platform peer.
func standalone(t *testing.T) *testEnv {
	t.Helper()
	database, endpoint := os.Getenv("YAJI_TEST_DATABASE_URL"), os.Getenv("YAJI_TEST_S3_ENDPOINT")
	if database == "" || endpoint == "" || os.Getenv("YAJI_DISABLE_INTEGRATION") == "1" {
		t.Skip("requires isolated database and object storage")
	}
	store, err := db.Open(t.Context(), database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if err = db.Migrate(t.Context(), store); err != nil {
		t.Fatal(err)
	}
	blob, err := storage.NewS3(t.Context(), endpoint, os.Getenv("YAJI_TEST_S3_ACCESS_KEY"), os.Getenv("YAJI_TEST_S3_SECRET_KEY"), os.Getenv("YAJI_TEST_S3_BUCKET"), "us-east-1")
	if err != nil || blob.EnsureBucket(t.Context()) != nil {
		t.Fatal("storage")
	}
	dir := t.TempDir()
	ca, key, _ := testPKI(dir, "root", nil, nil)
	_, _, cert := testPKI(dir, "site", ca, key)
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	old := http.DefaultTransport
	http.DefaultTransport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}
	t.Cleanup(func() { http.DefaultTransport = old })
	ts := httptest.NewUnstartedServer(nil)
	ts.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	origin := "https://" + ts.Listener.Addr().String()
	cfg := &config.Config{Mode: "intranet", InstanceID: "test-m35", WebDist: "web/dist", PublicOrigin: origin, SessionSecret: ids.Token(32), CookieSecure: true, SessionTTL: 24 * time.Hour, UploadTTL: time.Hour, TicketTTL: time.Minute, ApprovalTTL: time.Hour, PublishReview: "auto", PreviewBaseURL: "https://preview.example.test"}
	for _, k := range []string{"YAJI_OIAM_ISSUER", "YAJI_OIAM_ENABLED", "YAJI_OIAM_SECRET_FILE", "YAJI_INTERNAL_ADDR", "YAJI_OIAM_INTERNAL_ORIGIN", "YAJI_DIRECT_ENABLED", "YAJI_DELEGATION_ENABLED", "YAJI_PROVIDERS_FILE", "YAJI_LOCAL_LOGIN", "YAJI_LOCAL_REGISTRATION"} {
		t.Setenv(k, "")
	}
	if cfg.ConfigurePlatform() == nil || cfg.LocalLogin {
		t.Fatal("missing explicit source accepted")
	}
	t.Setenv("YAJI_LOCAL_LOGIN", "true")
	t.Setenv("YAJI_LOCAL_REGISTRATION", "true")
	if err = cfg.ConfigurePlatform(); err != nil || cfg.Platform != nil {
		t.Fatal("standalone configuration", err)
	}
	application := app.Build(cfg, store, blob, nil)
	ts.Config.Handler = application.Root
	ts.StartTLS()
	t.Cleanup(ts.Close)
	hash := sha256.Sum256(cert.Leaf.RawSubjectPublicKeyInfo)
	e := &testEnv{store: store, blob: blob, cfg: cfg, srv: application.API, apiServer: ts, origin: origin, op: &testProvider{publicCA: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Raw}), pin: base64.StdEncoding.EncodeToString(hash[:])}}
	e.reset(t)
	if _, err = store.Exec(t.Context(), `truncate direct_events,direct_streams,direct_floors,identity_sources;delete from trusted_clients where profile='yaji-direct-read-v1'`); err != nil {
		t.Fatal(err)
	}
	if err = e.srv.Auth.SyncSources(t.Context()); err != nil {
		t.Fatal(err)
	}
	return e
}
func sessionIdentity(t *testing.T, c *testClient) {
	t.Helper()
	_, out, _ := c.json("GET", "/api/auth/session", nil, nil)
	u, ok := out["user"].(object)
	if !ok {
		t.Fatal("session missing")
	}
	c.csrf = out["csrfToken"].(string)
	c.userID = u["id"].(string)
	c.username = u["username"].(string)
}
func (e *testEnv) local(t *testing.T, action, name, pass string, want int) *testClient {
	t.Helper()
	c := e.newClient()
	c.t = t
	status, _, _ := c.json("POST", "/api/auth/local/"+action, object{"username": name, "password": pass}, map[string]string{"Origin": e.origin})
	if status != want {
		t.Fatalf("%s returned %d, expected %d", action, status, want)
	}
	if want == 200 {
		sessionIdentity(t, c)
	}
	return c
}
func TestM35Local(t *testing.T) {
	e := standalone(t)
	ctx := t.Context()
	pass := ids.Token(24)
	manage := e.srv.Auth.ManageLocal
	if err := manage(ctx, "local-bootstrap", "editor", pass); err != nil {
		t.Fatal(err)
	}
	if manage(ctx, "local-bootstrap", "second", pass) == nil {
		t.Fatal("second administrator")
	}
	admin := e.local(t, "login", "editor", pass, 200)
	if _, err := e.store.Exec(ctx, `insert into users(id,username,display_name,issuer,subject,role,created_at,updated_at)
 values('retired','legacy','old','urn:yaji:retired',gen_random_uuid(),'admin',now(),now())`); err != nil {
		t.Fatal(err)
	}
	admin.mustStatus(409, "POST", "/api/admin/members/"+admin.userID+"/disable", object{"reason": "guard"})
	if manage(ctx, "local-reset", "legacy", pass) == nil {
		t.Fatal("retired account")
	}
	e.cfg.Registration = false
	e.local(t, "register", "artist", pass, 400)
	e.cfg.Registration = true
	owner := e.local(t, "register", "artist", pass, 200)
	e.local(t, "login", "artist", ids.Token(18), 401)
	w := owner.createWork("independent", "site")
	v := owner.createVersion(w, "v1.0.0", "index.html", htmlDoc("local"))
	e.publishPublic(t, owner, admin, w, v["id"].(string))
	access, refresh, client := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/callback", "yaji:read")
	owner.mustStatus(200, "POST", "/api/auth/logout", nil)
	e.ping(t, access, 200)
	access, refresh, _ = refreshToken(t, e.origin, client, refresh)
	e.ping(t, access, 200)
	if code, _, _ := postForm(t, e.origin, "/oauth/revoke", url.Values{"token": {refresh}, "client_id": {client}}); code != 200 {
		t.Fatal("revoke", code)
	}
	e.ping(t, access, 401)
	owner = e.local(t, "login", "artist", pass, 200)
	access, refresh, client = oauthFlowMCP(t, owner, "http://127.0.0.1:53682/again", "yaji:read")
	next := ids.Token(24)
	if err := manage(ctx, "local-reset", "artist", next); err != nil {
		t.Fatal(err)
	}
	owner.mustStatus(401, "GET", "/api/me", nil)
	e.ping(t, access, 401)
	if code, _, _ := postForm(t, e.origin, "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {client}}); code != 400 {
		t.Fatal("reset refresh")
	}
	e.local(t, "login", "artist", pass, 401)
	owner = e.local(t, "login", "artist", next, 200)
	admin.mustStatus(200, "POST", "/api/admin/members/"+owner.userID+"/disable", object{"reason": "test"})
	owner.mustStatus(401, "GET", "/api/me", nil)
	e.local(t, "login", "artist", next, 401)
	e.checkCount(t, "select count(*) from platform_subjects", 0)
	e.checkCount(t, "select count(*) from user_identities where source='local'", 2)
}
func TestM35Browser(t *testing.T) {
	if os.Getenv("YAJI_TEST_CHROME") != "1" || os.Getenv("YAJI_TEST_MCP_SDK") != "1" {
		t.Skip("needs Chrome")
	}
	e := standalone(t)
	password := ids.Token(24)
	if err := e.srv.Auth.ManageLocal(t.Context(), "local-create", "browser", password); err != nil {
		t.Fatal(err)
	}
	e.browserConsent(t, password, "")
}
func (e *testEnv) browserConsent(t *testing.T, password, provider string) {
	raw, _ := json.Marshal(object{"origin": e.origin, "pin": e.op.pin, "password": password, "provider": provider})
	cmd := exec.CommandContext(t.Context(), "node", "../../../scripts/agent-client-e2e/m35.cjs")
	ca := t.TempDir() + "/root.pem"
	if err := os.WriteFile(ca, e.op.publicCA, 0600); err != nil {
		t.Fatal(err)
	}
	cmd.Env = []string{"NODE_EXTRA_CA_CERTS=" + ca, "PATH=" + os.Getenv("PATH"), "NODE_PATH=" + os.Getenv("NODE_PATH"), "HOME=" + t.TempDir()}
	cmd.Stdin = bytes.NewReader(raw)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Chrome %v stage %.40s", err, b)
	}
	e.checkCount(t, "select count(*) from oauth_codes", 1)
	e.checkCount(t, "select count(*) from oauth_tokens where revoked_at is null", 0)
}
