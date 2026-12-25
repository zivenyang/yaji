package api_test

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"yaji/internal/ids"
	"yaji/internal/platform"
)

type object = map[string]any

// Only the test binary owns these synthetic signing keys. Use the shared
// contract as wire data, independently of the Go production structs.
type delegationPeer struct {
	client                        *platform.Client
	gateway, issuer               *rsa.PrivateKey
	issued                        sync.Map
	blocked, unavailable, badEcho atomic.Bool
	expiry, uses, exchanges       atomic.Int64
}

func testJWKS(k *rsa.PrivateKey, id string) []byte {
	raw, err := json.Marshal(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &k.PublicKey, Algorithm: "RS256", KeyID: id, Use: "sig"}}})
	if err != nil {
		panic(err)
	}
	return raw
}

func newDelegationPeer(f *testProvider, internal, dir string) (*delegationPeer, error) {
	m := &delegationPeer{}
	var err error
	m.gateway, err = rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	m.issuer, err = rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	if os.WriteFile(dir+"gateway.json", testJWKS(m.gateway, "gateway-example"), 0600) != nil {
		return nil, errors.New("test gateway key")
	}
	m.client, err = platform.New(f.origin, f.issuer, internal, dir+"secret", dir+"public.crt", dir+"ca.crt", dir+"yaji.crt", dir+"yaji.key")
	if err != nil {
		return nil, err
	}
	return m, m.client.EnableDelegation(dir + "gateway.json")
}

func (m *delegationPeer) serve(f *testProvider, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("X-Request-ID") == "" || r.TLS.PeerCertificates[0].URIs[0].String() != "spiffe://oiam.local/yaji" {
		w.WriteHeader(403)
		return
	}
	body, _ := io.ReadAll(r.Body)
	if r.URL.Path == "/internal/v2/delegation-jwks" && string(body) == "{}" {
		w.Write(testJWKS(m.issuer, "delegation-example"))
		return
	}
	if m.unavailable.Load() {
		w.WriteHeader(503)
		return
	}
	var d object
	if r.URL.Path != "/internal/v2/access-status" || json.Unmarshal(body, &d) != nil {
		w.WriteHeader(400)
		return
	}
	now := time.Now().Unix()
	stage := d["stage"]
	switch stage {
	case "exchange":
		m.exchanges.Add(1)
	case "use":
		m.uses.Add(1)
	default:
		w.WriteHeader(400)
		return
	}
	saved, ok := m.issued.Load(d["assertion_jti"])
	if ok {
		expected := maps.Clone(saved.(object))
		expected["stage"] = stage
		ok = reflect.DeepEqual(expected, d)
	}
	if !ok || m.blocked.Load() || f.disabled.Load() || d["subject_version"] != float64(f.version.Load()) || d["policy_version"] != float64(1) {
		json.NewEncoder(w).Encode(object{"active": false, "checked_at": now})
		return
	}
	if m.badEcho.Load() {
		d["platform_sid"] = "wrong-device"
	}
	until := m.expiry.Load()
	if until == 0 {
		until = now + 900
	}
	d["active"], d["checked_at"], d["expires_at"] = true, now, until
	json.NewEncoder(w).Encode(d)
}

func delegationEnv(t *testing.T) (*testEnv, *delegationPeer) {
	t.Helper()
	e := getEnv(t)
	m := e.op.m3
	old := e.cfg.Platform
	e.cfg.Platform = m.client
	t.Cleanup(func() {
		e.cfg.Platform = old
		m.blocked.Store(false)
		m.unavailable.Store(false)
		m.badEcho.Store(false)
		m.expiry.Store(0)
		e.op.version.Store(1)
		e.op.outage.Store(false)
		e.op.disabled.Store(false)
		m.issued.Clear()
	})
	return e, m
}

func contract(t *testing.T) object {
	raw, err := os.ReadFile("testdata/oiam-m3.json")
	var out object
	if err != nil || json.Unmarshal(raw, &out) != nil {
		t.Fatal("M3 fixture")
	}
	return out
}

func signedTestJWT(key *rsa.PrivateKey, head, claims object) string {
	encode := func(data object) string {
		raw, _ := json.Marshal(data)
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	data := encode(head) + "." + encode(claims)
	digest := sha256.Sum256([]byte(data))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		panic(err)
	}
	return data + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func (e *testEnv) proofs(t *testing.T, sub, sid string, patch ...func(object)) url.Values {
	f := contract(t)
	m := e.op.m3
	a := f["assertion"].(object)
	c := f["client_assertion"].(object)
	in := f["exchange"].(object)["request"].(object)
	u := a["claims"].(object)
	now := time.Now().Unix()
	for _, jwt := range []object{a, c} {
		claims := jwt["claims"].(object)
		claims["iat"], claims["exp"], claims["jti"], claims["aud"] = now, now+60, ids.Token(24), e.origin+"/oauth/token"
	}
	u["iss"], u["sub"], u["platform_sid"] = e.op.issuer, sub, sid
	u["subject_version"], u["policy_version"] = float64(e.op.version.Load()), float64(1)
	u["resource"], in["resource"] = e.origin+"/mcp", e.origin+"/mcp"
	d := f["access-status"].(object)["request"].(object)
	for _, k := range []string{"iss", "sub", "platform_sid", "resource", "subject_version", "policy_version"} {
		d[k] = u[k]
	}
	d["assertion_jti"] = u["jti"]
	m.issued.Store(u["jti"], d)
	for _, change := range patch {
		change(f)
	}
	in["assertion"] = signedTestJWT(m.issuer, a["header"].(object), u)
	in["client_assertion"] = signedTestJWT(m.gateway, c["header"].(object), c["claims"].(object))
	form := url.Values{}
	for k, v := range in {
		form.Set(k, v.(string))
	}
	return form
}

func (e *testEnv) exchange(t *testing.T, form url.Values, want int, code string) object {
	t.Helper()
	status, out, h := postForm(t, e.origin, "/oauth/token", form)
	if status != want || h.Get("Cache-Control") != "no-store" || h.Get("Set-Cookie") != "" || h.Get("Location") != "" {
		t.Fatalf("exchange got HTTP %d (%v), want %d", status, out["error"], want)
	}
	if want != 200 {
		if out["error"] != code || out["access_token"] != nil {
			t.Fatalf("got %v, want %s", out["error"], code)
		}
		return nil
	}
	if len(out) != 6 || out["member_id"] == "" || out["access_token"] == "" || out["token_type"] != "Bearer" || out["refresh_token"] != nil || out["resource"] != e.origin+"/mcp" || out["scope"] != "yaji:read" || out["expires_in"].(float64) <= 0 || out["expires_in"].(float64) > 300 {
		t.Fatal("invalid token response")
	}
	return out
}
