// Package platform implements the oiam RP and internal transport.
package platform

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
	"yaji/internal/ids"
)

const clientID = "yaji-web"

var Denied = errors.New("平台会话无效或未获应用准入")
var Unavailable = errors.New("暂时无法核实平台身份")
var uuid = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

func Subject(v string) bool {
	return uuid.MatchString(v) && v != "00000000-0000-0000-0000-000000000000"
}
func Origin(v string) bool {
	u, e := url.Parse(v)
	return e == nil && u.Scheme == "https" && u.Hostname() != "" && v == "https://"+u.Host
}

type Client struct {
	Issuer, origin, internal, secret string
	public, mtls                     *http.Client
	ServerTLS                        *tls.Config
	mu                               sync.Mutex
	provider                         *oidc.Provider
	gateway                          publicKeys
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
func roots(file string) (*x509.CertPool, error) {
	p := x509.NewCertPool()
	b, e := os.ReadFile(file)
	if e != nil {
		return nil, e
	}
	if !p.AppendCertsFromPEM(b) {
		return nil, errors.New("无效的 CA 证书")
	}
	return p, nil
}
func serviceIdentity(leaf *x509.Certificate, name string) bool {
	return leaf != nil && len(leaf.URIs) == 1 && leaf.URIs[0].String() == "spiffe://oiam.local/"+name &&
		slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageClientAuth) && slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageServerAuth)
}
func peer(c tls.ConnectionState) error {
	if len(c.VerifiedChains) == 0 || len(c.PeerCertificates) == 0 || !serviceIdentity(c.PeerCertificates[0], "oiam") {
		return Denied
	}
	return nil
}
func New(origin, issuer, internal, secretFile, publicCA, ca, cert, key string) (*Client, error) {
	app, _ := url.Parse(origin)
	op, _ := url.Parse(issuer)
	if !Origin(origin) || !Origin(issuer) || !Origin(internal) || strings.EqualFold(strings.TrimSuffix(app.Hostname(), "."), strings.TrimSuffix(op.Hostname(), ".")) || internal == issuer || internal == origin {
		return nil, errors.New("请配置独立的 HTTPS 雅集、oiam 和内部 origin")
	}
	secret, e := os.ReadFile(secretFile)
	if e != nil {
		return nil, e
	}
	if strings.TrimSpace(string(secret)) == "" {
		return nil, errors.New("缺少 oiam 客户端密钥")
	}
	pair, e := tls.LoadX509KeyPair(cert, key)
	if e != nil {
		return nil, e
	}
	if !serviceIdentity(pair.Leaf, "yaji") {
		return nil, errors.New("雅集内部证书身份不匹配")
	}
	pool, e := roots(ca)
	if e != nil {
		return nil, e
	}
	tc := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}, VerifyConnection: peer, RootCAs: pool}
	server := tc.Clone()
	server.ClientCAs = pool
	server.ClientAuth = tls.RequireAndVerifyClientCert
	pc := &tls.Config{MinVersion: tls.VersionTLS12}
	if publicCA != "" {
		pc.RootCAs, e = roots(publicCA)
		if e != nil {
			return nil, e
		}
	}
	return &Client{Issuer: issuer, origin: origin, internal: internal, secret: strings.TrimSpace(string(secret)), ServerTLS: server,
		public: &http.Client{Transport: &http.Transport{TLSClientConfig: pc}, Timeout: 5 * time.Second, CheckRedirect: noRedirect},
		mtls:   &http.Client{Transport: &http.Transport{TLSClientConfig: tc}, Timeout: 3 * time.Second, CheckRedirect: noRedirect}}, nil
}

func (c *Client) discover(ctx context.Context) (*oauth2.Config, *oidc.Provider, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.provider == nil {
		p, e := oidc.NewProvider(oidc.ClientContext(ctx, c.public), c.Issuer)
		if e != nil {
			return nil, nil, Unavailable
		}
		var meta struct {
			Keys string `json:"jwks_uri"`
		}
		if p.Claims(&meta) != nil {
			return nil, nil, Unavailable
		}
		for _, v := range []string{meta.Keys, p.Endpoint().AuthURL, p.Endpoint().TokenURL} {
			if !strings.HasPrefix(v, c.Issuer+"/") {
				return nil, nil, Unavailable
			}
		}
		c.provider = p
	}
	ep := c.provider.Endpoint()
	ep.AuthStyle = oauth2.AuthStyleInHeader
	return &oauth2.Config{ClientID: clientID, ClientSecret: c.secret, Endpoint: ep, RedirectURL: c.origin + "/api/auth/oidc/callback", Scopes: []string{oidc.ScopeOpenID}}, c.provider, nil
}
func (c *Client) Authorize(ctx context.Context, state, nonce, verifier string) (string, error) {
	cfg, _, e := c.discover(ctx)
	if e != nil {
		return "", e
	}
	return cfg.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), nil
}

type Binding struct {
	Issuer      string `json:"iss"`
	Sub         string `json:"sub"`
	Application string `json:"application_id"`
	Mode        string `json:"mode"`
	SID         string `json:"platform_sid,omitempty"`
	Version     int64  `json:"subject_version,omitempty"`
	Policy      int64  `json:"policy_version,omitempty"`
}
type Status struct {
	Binding
	Active  *bool `json:"active"`
	Expires int64 `json:"expires_at,omitempty"`
	Checked int64 `json:"checked_at"`
}

func (c *Client) Exchange(ctx context.Context, code, nonce, verifier string) (Binding, error) {
	ctx, cancel := context.WithTimeout(oidc.ClientContext(ctx, c.public), 5*time.Second)
	defer cancel()
	cfg, p, e := c.discover(ctx)
	if e != nil {
		return Binding{}, e
	}
	tok, e := cfg.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if e != nil {
		var failure *oauth2.RetrieveError
		if errors.As(e, &failure) && failure.ErrorCode == "invalid_grant" {
			return Binding{}, Denied
		}
		return Binding{}, Unavailable
	}
	raw, _ := tok.Extra("id_token").(string)
	id, e := p.Verifier(&oidc.Config{ClientID: clientID, SupportedSigningAlgs: []string{oidc.RS256}}).Verify(ctx, raw)
	if e != nil || id.Issuer != c.Issuer || id.Nonce != nonce || !Subject(id.Subject) || id.IssuedAt.IsZero() || id.IssuedAt.After(time.Now().Add(2*time.Second)) || !id.IssuedAt.Before(id.Expiry) || !time.Now().Before(id.Expiry) {
		return Binding{}, Denied
	}
	var claims struct {
		SID     string          `json:"platform_sid"`
		AZP     json.RawMessage `json:"azp"`
		Version int64           `json:"subject_version"`
		Policy  int64           `json:"policy_version"`
	}
	var azp string
	if id.Claims(&claims) != nil || strings.TrimSpace(claims.SID) == "" || claims.Version < 1 || claims.Policy < 1 || (len(id.Audience) > 1 || claims.AZP != nil) && (json.Unmarshal(claims.AZP, &azp) != nil || azp != clientID) {
		return Binding{}, Denied
	}
	return Binding{c.Issuer, id.Subject, "yaji", "session", claims.SID, claims.Version, claims.Policy}, nil
}

// Decode a single bounded JSON object, preserving exact field names. Ignore
// extensions only after detecting duplicate keys, including in nested objects.
func Object(r io.Reader, dst any) (map[string]json.RawMessage, []byte, error) {
	fields, raw, e := readObject(r)
	if e != nil {
		return nil, nil, e
	}
	for k := range fields {
		if strings.ToLower(k) != k {
			delete(fields, k)
		}
	}
	clean, _ := json.Marshal(fields)
	if json.Unmarshal(clean, dst) != nil {
		return nil, nil, Denied
	}
	return fields, raw, nil
}

func readObject(r io.Reader) (map[string]json.RawMessage, []byte, error) {
	raw, e := io.ReadAll(io.LimitReader(r, 16385))
	if e != nil || len(raw) > 16384 || !utf8.Valid(raw) {
		return nil, nil, Denied
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if !unique(d, 0) {
		return nil, nil, Denied
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, nil, Denied
	}
	return fields, raw, nil
}
func unique(d *json.Decoder, depth int) bool {
	if depth > 64 {
		return false
	}
	t, e := d.Token()
	if e != nil {
		return false
	}
	if t != json.Delim('{') && t != json.Delim('[') {
		return true
	}
	seen := map[string]bool{}
	for d.More() {
		if t == json.Delim('{') {
			v, e := d.Token()
			k, ok := v.(string)
			if e != nil || !ok || seen[k] {
				return false
			}
			seen[k] = true
		}
		if !unique(d, depth+1) {
			return false
		}
	}
	_, e = d.Token()
	return e == nil
}
func (c *Client) Check(ctx context.Context, b Binding) (Status, error) {
	var out Status
	if c == nil || b.Issuer != c.Issuer || !Subject(b.Sub) || b.Application != "yaji" || !(b.Mode == "session" && b.SID != "" || b.Mode == "subject" && b.SID == "") {
		return out, Denied
	}
	raw, _ := json.Marshal(b)
	req, e := http.NewRequestWithContext(ctx, "POST", c.internal+"/internal/v1/access-status", bytes.NewReader(raw))
	if e != nil {
		return out, Unavailable
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-ID", ids.Token(18))
	resp, e := c.mtls.Do(req)
	if e != nil {
		return out, Unavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || strings.Split(resp.Header.Get("Content-Type"), ";")[0] != "application/json" {
		return out, Unavailable
	}
	fields, _, e := Object(resp.Body, &out)
	now := time.Now().Unix()
	if e != nil || out.Active == nil || out.Checked < now-5 || out.Checked > now+2 {
		return out, Unavailable
	}
	if !*out.Active {
		return out, Denied
	}
	if b.Version == 0 && b.Policy == 0 {
		b.Version = out.Version
		b.Policy = out.Policy
	}
	if b != out.Binding || out.Version < 1 || out.Policy < 1 || b.Mode == "session" && out.Expires <= max(now, out.Checked) || b.Mode == "subject" && (fields["platform_sid"] != nil || fields["expires_at"] != nil) {
		return out, Denied
	}
	return out, nil
}
