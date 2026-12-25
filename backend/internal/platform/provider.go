package platform

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"golang.org/x/oauth2"
)

const DirectProfile = "yaji-direct-read-v1"
const MaxInteger = 1<<53 - 1

var ref = regexp.MustCompile("^[a-zA-Z0-9._~-]{1,128}$")

func Reference(s string) bool { return ref.MatchString(s) }
func Opaque(s string) bool {
	if len(s) == 0 || len(s) > 255 {
		return false
	}
	for i := range len(s) {
		if s[i] == 0 || s[i] > 127 {
			return false
		}
	}
	return true
}

type Registration struct {
	ID            string   `json:"id"`
	Label         string   `json:"label"`
	Issuer        string   `json:"issuer"`
	WebClient     string   `json:"web_client"`
	Secret        string   `json:"secret_file"`
	CA            string   `json:"public_ca_file"`
	Authorization string   `json:"authorization_endpoint"`
	Token         string   `json:"oidc_token_endpoint"`
	JWKS          string   `json:"oidc_jwks"`
	Subjects      []string `json:"subjects"`
	WebSubjects   []string `json:"web_subjects,omitempty"`
	Provision     bool     `json:"provision"`
	Direct        *Pair    `json:"direct"`
}
type Pair struct {
	Addr        string         `json:"listen"`
	SourceDNS   string         `json:"source_dns"`
	ReceiverDNS string         `json:"receiver_dns"`
	Status      string         `json:"status"`
	Events      string         `json:"events"`
	Reconcile   string         `json:"reconcile"`
	CA          string         `json:"ca_file"`
	Cert        string         `json:"cert_file"`
	Key         string         `json:"key_file"`
	UserKeys    string         `json:"user_jwks_file"`
	Clients     []ReaderConfig `json:"clients"`
}
type ReaderConfig struct {
	ID       string   `json:"client_id"`
	Resource string   `json:"resource"`
	Endpoint string   `json:"token_endpoint"`
	Keys     string   `json:"client_jwks_file"`
	Subjects []string `json:"subjects"`
}
type Reader struct {
	ReaderConfig
	Provider    *Provider
	keys        publicKeys
	Fingerprint string
}
type Provider struct {
	Registration
	Readers          map[string]*Reader
	ServerTLS        *tls.Config
	Fingerprint      string
	origin, secret   string
	public, internal *http.Client
	users            publicKeys
	forbidden        publicKeys
}

func (p *Provider) Source() string {
	if p.Direct != nil {
		return "direct"
	}
	return "oidc"
}
func (p *Provider) Allows(sub string) bool { return Opaque(sub) && slices.Contains(p.Subjects, sub) }
func (p *Provider) WebEnabled() bool {
	return p.WebSubjects == nil || len(p.WebSubjects) > 0
}
func (p *Provider) WebAllowed(sub string) bool {
	return p.Allows(sub) && (p.WebSubjects == nil || slices.Contains(p.WebSubjects, sub))
}
func endpoint(v string) bool {
	u, e := url.Parse(v)
	return e == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && !u.ForceQuery && !strings.ContainsAny(v, "#*\\") && u.String() == v
}
func fingerprint(v any) string {
	raw, _ := json.Marshal(v)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func LoadProviders(path, origin string) (map[string]*Provider, error) {
	out := map[string]*Provider{}
	if path == "" {
		return out, nil
	}
	bad := errors.New("外部身份或直连登记无效，请核对来源、端点、准入和独立密钥")
	raw, e := os.ReadFile(path)
	if e != nil {
		return nil, bad
	}
	var configs []Registration
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&configs) != nil || d.Decode(new(any)) != io.EOF || len(configs) == 0 || !Origin(origin) {
		return nil, bad
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	if !unique(d, 0) {
		return nil, bad
	}
	issuers, clients := map[string]bool{}, map[string]bool{GatewayID: true}
	keys := publicKeys{}
	load := func(path string) (publicKeys, error) {
		f, e := os.Open(path)
		if e != nil {
			return nil, bad
		}
		defer f.Close()
		set, e := readKeys(f)
		if e != nil {
			return nil, bad
		}
		for id, k := range set {
			if !Reference(id) || keys.contains(k) {
				return nil, bad
			}
			keys[fingerprint(k)] = k
		}
		return set, nil
	}
	for _, c := range configs {
		if !Reference(c.ID) || c.ID == "oiam" || c.ID == "consent" || c.ID == "local" || out[c.ID] != nil || c.Label == "" || issuers[c.Issuer] || !endpoint(c.Issuer) || strings.HasSuffix(c.Issuer, "/") || c.Issuer == origin || !Reference(c.WebClient) || !endpoint(c.Authorization) || !endpoint(c.Token) || !endpoint(c.JWKS) || len(c.Subjects) == 0 {
			return nil, bad
		}
		for _, sub := range c.Subjects {
			if !Opaque(sub) {
				return nil, bad
			}
		}
		for _, sub := range c.WebSubjects {
			if !slices.Contains(c.Subjects, sub) {
				return nil, bad
			}
		}
		issuers[c.Issuer] = true
		secret, e := os.ReadFile(c.Secret)
		if e != nil || len(bytes.TrimSpace(secret)) == 0 {
			return nil, bad
		}
		tc := &tls.Config{MinVersion: tls.VersionTLS12}
		if c.CA != "" {
			tc.RootCAs, e = roots(c.CA)
			if e != nil {
				return nil, bad
			}
		}
		p := &Provider{Registration: c, origin: origin, secret: strings.TrimSpace(string(secret)), Readers: map[string]*Reader{}, forbidden: keys,
			public: &http.Client{Transport: &http.Transport{TLSClientConfig: tc}, Timeout: 5 * time.Second, CheckRedirect: noRedirect}}
		// Reader changes invalidate only the affected registration.
		pair := c.Direct
		if pair != nil {
			copyPair := *pair
			copyPair.Clients = nil
			c.Direct = &copyPair
		}
		p.Fingerprint = fingerprint([]any{origin, c, c.WebSubjects})
		out[c.ID] = p
		if pair == nil {
			continue
		}
		if pair.Addr == "" || pair.SourceDNS == "" || pair.SourceDNS == pair.ReceiverDNS || len(pair.Clients) == 0 {
			return nil, bad
		}
		for route, location := range map[string]string{"access-status": pair.Status, "identity-events": pair.Events, "reconcile": pair.Reconcile} {
			u, err := url.Parse(location)
			dns := pair.SourceDNS
			if route == "identity-events" {
				dns = pair.ReceiverDNS
			}
			if err != nil || !endpoint(location) || u.Hostname() != dns || u.EscapedPath() != "/internal/direct/v1/"+route {
				return nil, bad
			}
		}
		ca, e := roots(pair.CA)
		if e != nil {
			return nil, bad
		}
		cert, e := tls.LoadX509KeyPair(pair.Cert, pair.Key)
		if e != nil || !directCert(cert.Leaf, pair.ReceiverDNS) || keys.contains(cert.Leaf.PublicKey) {
			return nil, bad
		}
		if _, e = cert.Leaf.Verify(x509.VerifyOptions{Roots: ca, DNSName: pair.ReceiverDNS}); e != nil {
			return nil, bad
		}
		if pub, ok := cert.Leaf.PublicKey.(*rsa.PublicKey); ok {
			keys[fingerprint(pub)] = pub
		}
		verify := func(st tls.ConnectionState) error {
			if len(st.VerifiedChains) == 0 || !directCert(st.PeerCertificates[0], pair.SourceDNS) || keys.contains(st.PeerCertificates[0].PublicKey) {
				return Denied
			}
			return nil
		}
		p.ServerTLS = &tls.Config{Certificates: []tls.Certificate{cert}, ClientCAs: ca, ClientAuth: tls.RequireAndVerifyClientCert, MinVersion: tls.VersionTLS13, VerifyConnection: verify}
		p.internal = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{Certificates: []tls.Certificate{cert}, RootCAs: ca, MinVersion: tls.VersionTLS13, VerifyConnection: verify}}, Timeout: 2 * time.Second, CheckRedirect: noRedirect}
		p.users, e = load(pair.UserKeys)
		if e != nil {
			return nil, e
		}
		for _, r := range pair.Clients {
			if !Reference(r.ID) || clients[r.ID] || r.ID == p.WebClient || r.Endpoint != origin+"/oauth/token" || r.Resource != origin+"/mcp" || len(r.Subjects) == 0 {
				return nil, bad
			}
			for _, sub := range r.Subjects {
				if !p.Allows(sub) {
					return nil, bad
				}
			}
			set, e := load(r.Keys)
			if e != nil {
				return nil, e
			}
			clients[r.ID] = true
			p.Readers[r.ID] = &Reader{r, p, set, fingerprint([]any{p.Fingerprint, r, p.users, set})}
		}
	}
	return out, nil
}

func directCert(c *x509.Certificate, name string) bool {
	return c != nil && len(c.DNSNames) == 1 && c.DNSNames[0] == name && len(c.IPAddresses)+len(c.EmailAddresses)+len(c.URIs) == 0 && slices.Contains(c.ExtKeyUsage, x509.ExtKeyUsageClientAuth) && slices.Contains(c.ExtKeyUsage, x509.ExtKeyUsageServerAuth)
}

func (p *Provider) oauth(ctx context.Context) (*oauth2.Config, error) {
	op, e := oidc.NewProvider(oidc.ClientContext(ctx, p.public), p.Issuer)
	if e != nil {
		return nil, Unavailable
	}
	var meta struct {
		Keys string `json:"jwks_uri"`
	}
	ep := op.Endpoint()
	if op.Claims(&meta) != nil || meta.Keys != p.JWKS || ep.AuthURL != p.Authorization || ep.TokenURL != p.Token {
		return nil, Denied
	}
	ep.AuthStyle = oauth2.AuthStyleInHeader
	return &oauth2.Config{ClientID: p.WebClient, ClientSecret: p.secret, Endpoint: ep, RedirectURL: p.origin + "/api/auth/oidc/callback", Scopes: []string{"openid"}}, nil
}
func (p *Provider) Authorize(ctx context.Context, state, nonce, verifier string) (string, error) {
	c, e := p.oauth(ctx)
	if e != nil {
		return "", e
	}
	return c.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), nil
}
func (p *Provider) Exchange(ctx context.Context, code, nonce, verifier string) (Status, error) {
	var st Status
	ctx, cancel := context.WithTimeout(oidc.ClientContext(ctx, p.public), 8*time.Second)
	defer cancel()
	cfg, e := p.oauth(ctx)
	if e != nil {
		return st, e
	}
	tok, e := cfg.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if e != nil {
		return st, Denied
	}
	raw, _ := tok.Extra("id_token").(string)
	req, e := http.NewRequestWithContext(ctx, "GET", p.JWKS, nil)
	if e != nil {
		return st, Denied
	}
	resp, e := p.public.Do(req)
	if e != nil {
		return st, Unavailable
	}
	defer resp.Body.Close()
	var set jose.JSONWebKeySet
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&set) != nil {
		return st, Unavailable
	}
	jws, parseErr := jose.ParseSignedCompact(raw, []jose.SignatureAlgorithm{jose.RS256})
	if parseErr != nil || len(jws.Signatures) != 1 {
		return st, Denied
	}
	kid := jws.Signatures[0].Protected.KeyID
	ks := &oidc.StaticKeySet{}
	for _, k := range set.Keys {
		if !k.IsPublic() || p.forbidden.contains(k.Key) {
			return st, Denied
		}
		if kid != "" && kid != k.KeyID {
			continue
		}
		if (k.Use == "" || k.Use == "sig") && (k.Algorithm == "" || k.Algorithm == "RS256") {
			ks.PublicKeys = append(ks.PublicKeys, k.Key)
		}
	}
	if len(ks.PublicKeys) == 0 || kid != "" && len(ks.PublicKeys) != 1 {
		return st, Denied
	}
	id, e := oidc.NewVerifier(p.Issuer, ks, &oidc.Config{ClientID: p.WebClient, SupportedSigningAlgs: []string{oidc.RS256}}).Verify(ctx, raw)
	now := time.Now()
	if e != nil || id.Issuer != p.Issuer || !p.WebAllowed(id.Subject) || id.Nonce != nonce || id.IssuedAt.IsZero() || id.IssuedAt.After(now.Add(2*time.Second)) || !id.IssuedAt.Before(id.Expiry) || !now.Before(id.Expiry) {
		return st, Denied
	}
	var claims map[string]json.RawMessage
	var azp string
	if id.Claims(&claims) != nil || (len(id.Audience) > 1 || claims["azp"] != nil) && (json.Unmarshal(claims["azp"], &azp) != nil || azp != p.WebClient) {
		return st, Denied
	}
	st.Binding = Binding{Issuer: p.Issuer, Sub: id.Subject, Application: "yaji", Mode: p.Source(), Version: 1, Policy: 1}
	st.Expires = now.Add(time.Hour).Unix()
	if p.Direct != nil {
		if json.Unmarshal(claims["login_sid"], &st.SID) != nil || !Reference(st.SID) || json.Unmarshal(claims["subject_version"], &st.Version) != nil || json.Unmarshal(claims["policy_version"], &st.Policy) != nil || !positive(st.Version) || !positive(st.Policy) {
			return st, Denied
		}
		st.Expires, e = p.CheckWeb(ctx, st.Binding)
	}
	return st, e
}
