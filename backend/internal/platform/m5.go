package platform

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"yaji/internal/httpx"
	"yaji/internal/ids"
)

const M5Version = "m5-read-1"
const M5Prefix = "/internal/m5/"
const M5Q = "version mode iss instance_id resource"
const M5T = M5Q + " client_id profile scope"

var m5Name = regexp.MustCompile("^[a-z][a-z0-9.-]{0,62}$")
var m5Host = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")
var visible = regexp.MustCompile("^[!-~]{1,255}$")
var M5Conflict = errors.New("M5 流冲突")

type M5Stream struct {
	Offline                                    atomic.Bool
	Q                                          Doc
	ID, Authority, Internal, Listen, Endpoints string
	Clients                                    map[string]*M5Client
	ServerTLS                                  *tls.Config
	PeerURI                                    string
	Keys                                       map[string]string
	Wake                                       chan struct{}
	Checking                                   chan struct{}
	http                                       *http.Client
	forbidden                                  publicKeys
}

type M5Client struct {
	Stream                        *M5Stream
	Target                        Doc
	ID, Label, Route, Fingerprint string
	Subjects, Kids                []string
	Enabled, Provision            bool
	keys                          publicKeys
}

func (s *M5Stream) Direct() bool   { return s.Q["mode"] == "direct" }
func (s *M5Stream) Issuer() string { return String(s.Q, "iss") }
func (s *M5Stream) Subject(sub string) bool {
	if s.Direct() {
		return visible.MatchString(sub)
	}
	return Subject(sub)
}
func m5Origin(v string) bool {
	if !Origin(v) || v != strings.ToLower(v) {
		return false
	}
	u, _ := url.Parse(v)
	host := u.Hostname()
	if ip := net.ParseIP(host); ip != nil {
		if ip.String() != host {
			return false
		}
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
	} else {
		if len(host) > 253 {
			return false
		}
		for _, part := range strings.Split(host, ".") {
			if !m5Host.MatchString(part) {
				return false
			}
		}
	}
	if p := u.Port(); p != "" {
		n, e := strconv.Atoi(p)
		if e != nil || n <= 0 || n > 65535 || n == 443 || strconv.Itoa(n) != p {
			return false
		}
		host += ":" + p
	}
	return u.Host == host
}
func m5Identity(c *x509.Certificate, uri string) bool {
	return c != nil && len(c.URIs) == 1 && c.URIs[0].String() == uri && !time.Now().Before(c.NotBefore) && time.Now().Before(c.NotAfter) &&
		slices.Contains(c.ExtKeyUsage, x509.ExtKeyUsageClientAuth) && slices.Contains(c.ExtKeyUsage, x509.ExtKeyUsageServerAuth)
}
func (s *M5Stream) Peer(st *tls.ConnectionState) bool {
	return st != nil && len(st.VerifiedChains) > 0 && len(st.PeerCertificates) > 0 && m5Identity(st.PeerCertificates[0], s.PeerURI) && !s.forbidden.contains(st.PeerCertificates[0].PublicKey)
}

// All direct issuers have the same URI SAN. Even a partially overlapping
// CA bundle would let one impersonate another on the event listener.
func (s *M5Stream) configureTLS(d Doc, rootsUsed map[string]bool) error {
	raw, e := os.ReadFile(String(d, "ca_file"))
	if e != nil {
		return Denied
	}
	pool := x509.NewCertPool()
	for len(bytes.TrimSpace(raw)) > 0 {
		block, rest := pem.Decode(raw)
		if block == nil || block.Type != "CERTIFICATE" {
			return Denied
		}
		root, err := x509.ParseCertificate(block.Bytes)
		if err != nil || !root.IsCA {
			return Denied
		}
		digest := fingerprint(root.RawSubjectPublicKeyInfo)
		if rootsUsed[digest] {
			return Denied
		}
		rootsUsed[digest] = true
		s.Keys[digest] = "ca/" + s.ID
		pool.AddCert(root)
		raw = rest
	}
	pair, e := tls.LoadX509KeyPair(String(d, "cert_file"), String(d, "key_file"))
	if e != nil {
		return Denied
	}
	uri := "spiffe://oiam.local/m5/resource/"
	s.PeerURI = "spiffe://oiam.local/oiam"
	if s.Direct() {
		uri = "spiffe://direct.local/resource/"
		s.PeerURI = "spiffe://direct.local/authority"
	}
	local, _ := url.Parse(s.Internal)
	if !m5Identity(pair.Leaf, uri+String(s.Q, "instance_id")) {
		return Denied
	}
	inter := x509.NewCertPool()
	for _, raw := range pair.Certificate[1:] {
		crt, err := x509.ParseCertificate(raw)
		if err != nil {
			return Denied
		}
		inter.AddCert(crt)
	}
	if _, e = pair.Leaf.Verify(x509.VerifyOptions{DNSName: local.Hostname(), Roots: pool, Intermediates: inter}); e != nil {
		return Denied
	}
	s.Keys[fingerprint(pair.Leaf.RawSubjectPublicKeyInfo)] = "tls/" + s.ID
	if pub, ok := pair.Leaf.PublicKey.(*rsa.PublicKey); ok {
		if s.forbidden.contains(pub) {
			return Denied
		}
		s.forbidden[fingerprint(pub)] = pub
		s.Keys[fingerprint(pub)] = "tls/" + s.ID
	}
	tc := &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool, Certificates: []tls.Certificate{pair}, VerifyConnection: func(st tls.ConnectionState) error {
		if !s.Peer(&st) {
			return Denied
		}
		return nil
	}}
	s.ServerTLS = tc.Clone()
	s.ServerTLS.ClientAuth = tls.RequireAndVerifyClientCert
	s.ServerTLS.ClientCAs = pool
	s.http = &http.Client{Transport: &http.Transport{TLSClientConfig: tc, DisableCompression: true, MaxConnsPerHost: 12, IdleConnTimeout: 15 * time.Second}, CheckRedirect: noRedirect}
	return nil
}

// LoadM5 consumes only the administrator's local file. No discovery, remote
// registration or JWT-controlled endpoint participates in constructing trust.
func LoadM5(path, origin string, c *Client, providers map[string]*Provider, writers map[string]*Writer) ([]*M5Stream, error) {
	if path == "" {
		return nil, nil
	}
	bad := errors.New("M5 登记无效，请核对目标、身份、准入、证书和独立公钥")
	raw, e := os.ReadFile(path)
	if e != nil || !m5Origin(origin) {
		return nil, bad
	}
	root, e := ParseDoc(raw)
	streams, _ := root["streams"].([]any)
	if e != nil || !Exact(root, "streams") || len(streams) == 0 {
		return nil, bad
	}
	reserved := map[string]bool{"yaji": true, clientID: true, GatewayID: true}
	forbidden := publicKeys{}
	addTLS := func(tc *tls.Config) {
		if tc != nil {
			if k, ok := tc.Certificates[0].Leaf.PublicKey.(*rsa.PublicKey); ok {
				forbidden[fingerprint(k)] = k
			}
		}
	}
	if c != nil {
		addTLS(c.ServerTLS)
		for _, k := range c.gateway {
			forbidden[fingerprint(k)] = k
		}
	}
	for _, p := range providers {
		reserved[p.WebClient] = true
		maps.Copy(forbidden, p.forbidden)
		if p.Direct != nil {
			for _, r := range p.Direct.Clients {
				reserved[r.ID] = true
			}
		}
	}
	for id, w := range writers {
		reserved[id] = true
		maps.Copy(forbidden, w.forbidden)
		addTLS(w.ServerTLS)
	}
	rootsUsed := map[string]bool{}
	var result []*M5Stream
	seen := map[string]bool{}
	instance := ""
	for _, item := range streams {
		d, _ := item.(Doc)
		if !Exact(d, M5Q+" authority internal listen ca_file cert_file key_file clients") {
			return nil, bad
		}
		q := Only(d, M5Q)
		s := &M5Stream{Q: q, ID: Hash(q), Authority: String(d, "authority"), Internal: String(d, "internal"), Listen: String(d, "listen"), Clients: map[string]*M5Client{}, forbidden: forbidden, Keys: map[string]string{}, Wake: make(chan struct{}, 1), Checking: make(chan struct{}, 1)}
		ins := String(q, "instance_id")
		if instance != "" && ins != instance || !m5Name.MatchString(ins) || q["version"] != M5Version || q["resource"] != origin+"/mcp" || !s.Direct() && q["mode"] != "central" {
			return nil, bad
		}
		instance = ins
		for _, v := range []string{s.Issuer(), s.Authority, s.Internal} {
			if !m5Origin(v) || v == origin || seen[v] {
				return nil, bad
			}
			seen[v] = true
		}
		_, port, err := net.SplitHostPort(s.Listen)
		n, err2 := strconv.Atoi(port)
		if err != nil || err2 != nil || n < 1 || n > 65535 || seen[s.Listen] {
			return nil, bad
		}
		seen[s.Listen] = true
		if c != nil && s.Issuer() == c.Issuer && s.Direct() {
			return nil, bad
		}
		for _, p := range providers {
			if p.Issuer == s.Issuer() && (!s.Direct() || p.Direct == nil) {
				return nil, bad
			}
		}
		s.Endpoints = Hash([]string{s.Authority, s.Internal})
		if s.configureTLS(d, rootsUsed) != nil {
			return nil, bad
		}
		entries, _ := d["clients"].([]any)
		if len(entries) == 0 {
			return nil, bad
		}
		for _, entry := range entries {
			x, _ := entry.(Doc)
			if !Exact(x, "client_id display_name enabled client_jwks profile scope subjects provision") {
				return nil, bad
			}
			id := String(x, "client_id")
			label := String(x, "display_name")
			enabled, ok := x["enabled"].(bool)
			if !ok || !m5Name.MatchString(id) || reserved[id] || s.Clients[id] != nil || strings.TrimSpace(label) == "" || len(label) > 128 ||
				x["profile"] != "yaji-read-1" || x["scope"] != "yaji:read" || x["provision"] != "prebound" && x["provision"] != "allowlisted-member" {
				return nil, bad
			}
			target := maps.Clone(q)
			maps.Copy(target, Only(x, "client_id profile scope"))
			r := &M5Client{Stream: s, ID: id, Label: label, Enabled: enabled, Provision: x["provision"] == "allowlisted-member", Target: target, Route: Hash(target)}
			subs, _ := x["subjects"].([]any)
			if len(subs) == 0 {
				return nil, bad
			}
			for _, value := range subs {
				sub, _ := value.(string)
				if !s.Subject(sub) || slices.Contains(r.Subjects, sub) {
					return nil, bad
				}
				r.Subjects = append(r.Subjects, sub)
			}
			keys, err := os.ReadFile(String(x, "client_jwks"))
			if err != nil {
				return nil, bad
			}
			r.keys, err = m5Keys(keys)
			if err != nil {
				return nil, bad
			}
			for kid, k := range r.keys {
				if forbidden.contains(k) {
					return nil, bad
				}
				forbidden[fingerprint(k)] = k
				s.Keys[fingerprint(k)] = "client/" + r.Route
				r.Kids = append(r.Kids, kid)
			}
			slices.Sort(r.Kids)
			slices.Sort(r.Subjects)
			r.Fingerprint = fingerprint([]any{r.Subjects, r.Provision, r.keys})
			s.Clients[id] = r
		}
		result = append(result, s)
	}
	return result, nil
}

func m5Keys(raw []byte) (publicKeys, error) {
	doc, e := ParseDoc(raw)
	if e != nil || len(raw) > 16384 {
		return nil, Denied
	}
	rows, _ := doc["keys"].([]any)
	for _, v := range rows {
		k, _ := v.(Doc)
		if !Exact(k, "kid kty alg use n e") || !Reference(String(k, "kid")) || k["kty"] != "RSA" {
			return nil, Denied
		}
	}
	return readKeys(bytes.NewReader(raw))
}

func M5JSON(w http.ResponseWriter, status int, data any) {
	httpx.SetCache(w, "no-store", "")
	w.Header().Set("Content-Type", "application/json")
	raw, _ := json.Marshal(data)
	if len(raw) > 1<<20 {
		status = 503
		raw = []byte("{\"error\":\"temporarily_unavailable\"}")
	}
	w.WriteHeader(status)
	if status != 202 {
		_, _ = w.Write(raw)
	}
}
func M5Headers(h http.Header, media string) bool {
	for _, key := range []string{"Origin", "Cookie", "Content-Encoding", "Idempotency-Key", "Proxy-Authorization", "X-Yaji-Profile", "X-Forwarded-Client-Cert", "X-SSL-Client-Cert"} {
		if h.Values(key) != nil {
			return false
		}
	}
	return len(h.Values("Content-Type")) == 1 && h.Get("Content-Type") == media
}
func (s *M5Stream) post(ctx context.Context, path string, body Doc) (Doc, *x509.Certificate, error) {
	timeout := 2 * time.Second
	if path == "access-status" {
		timeout = 3 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	raw, e := json.Marshal(body)
	if e != nil || len(raw) > 16384 {
		return nil, nil, Denied
	}
	req, e := http.NewRequestWithContext(ctx, "POST", s.Authority+M5Prefix+path, bytes.NewReader(raw))
	if e != nil {
		return nil, nil, Unavailable
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-ID", ids.Token(18))
	resp, e := s.http.Do(req)
	if e != nil {
		return nil, nil, Unavailable
	}
	defer resp.Body.Close()
	if resp.Header.Values("Location") != nil || !s.Peer(resp.TLS) || !M5Headers(resp.Header, "application/json") || resp.Header.Values("Set-Cookie") != nil || !httpx.IsNoStore(resp.Header) {
		return nil, nil, Unavailable
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, 16385))
	if e != nil || len(b) > 16384 {
		return nil, nil, Unavailable
	}
	d, e := ParseDoc(b)
	if resp.StatusCode == 409 && e == nil && Exact(d, "error request_id") && d["error"] == "idempotency_conflict" && d["request_id"] == req.Header.Get("X-Request-ID") {
		return nil, nil, M5Conflict
	}
	if resp.StatusCode != 200 || e != nil {
		return nil, nil, Unavailable
	}
	return d, resp.TLS.PeerCertificates[0], nil
}
func (s *M5Stream) Head(ctx context.Context, after int64) (int64, error) {
	q := maps.Clone(s.Q)
	q["after_seq"] = after
	d, _, e := s.post(ctx, "reconcile", q)
	if e != nil {
		return 0, e
	}
	n, ok := d["head_seq"].(json.Number)
	delete(d, "head_seq")
	if !ok || Hash(q) != Hash(d) {
		return 0, Unavailable
	}
	head, _ := n.Int64()
	return head, nil
}
func (s *M5Stream) Check(ctx context.Context, stage string, u Doc) (int64, error) {
	in := Doc{"stage": stage, "claims": u}
	start := time.Now().Unix()
	d, _, e := s.post(ctx, "access-status", in)
	if e != nil {
		return 0, e
	}
	now := time.Now().Unix()
	if checked := Int(d, "checked_at"); checked < start-2 || checked > now+2 {
		return 0, Unavailable
	}
	if d["active"] == false && Exact(d, "active checked_at") {
		return 0, Denied
	}
	end := Int(d, "expires_at")
	if d["active"] != true || !Exact(d, "stage claims active checked_at expires_at") || end > Int(u, "exp") || end <= now || d["stage"] != stage || Hash(d["claims"]) != Hash(u) {
		return 0, Unavailable
	}
	return end, nil
}
func (r *M5Client) VerifyClient(raw string) (Doc, error) {
	var d Doc
	if !r.Enabled || r.Stream.Offline.Load() || verifyM5(raw, r.keys, &d, "version", "mode", "user_jti") != nil || d["iss"] != r.ID || d["sub"] != r.ID || d["mode"] != r.Target["mode"] || d["version"] != M5Version || !r.validProof(d) || !jtiPattern.MatchString(String(d, "user_jti")) || d["user_jti"] == d["jti"] {
		return nil, InvalidClient
	}
	return d, nil
}
func verifyM5(raw string, keys publicKeys, out *Doc, extra ...string) error {
	var fields json.RawMessage
	if verifyJWT(raw, keys, &fields, extra...) != nil {
		return Denied
	}
	d, e := ParseDoc(fields)
	if e != nil {
		return Denied
	}
	*out = d
	return nil
}
func (r *M5Client) validProof(d Doc) bool {
	p := Proof{Audience: String(d, "aud"), Issued: Int(d, "iat"), Expires: Int(d, "exp"), JTI: String(d, "jti")}
	return p.valid(strings.TrimSuffix(String(r.Target, "resource"), "/mcp") + "/oauth/token")
}
func (r *M5Client) VerifyUser(ctx context.Context, raw string, client Doc) (Doc, map[string]string, []string, error) {
	d, peer, e := r.Stream.post(ctx, "jwks", r.Stream.Q)
	if e != nil {
		return nil, nil, nil, e
	}
	rawKeys, _ := json.Marshal(d)
	keys, e := m5Keys(rawKeys)
	if e != nil {
		return nil, nil, nil, Unavailable
	}
	uses := map[string]string{}
	if k, ok := peer.PublicKey.(*rsa.PublicKey); ok {
		uses[fingerprint(k)] = "authority/" + r.Stream.ID
	}
	for _, k := range keys {
		if r.Stream.forbidden.contains(k) || k.Equal(peer.PublicKey) {
			return nil, nil, nil, Denied
		}
		uses[fingerprint(k)] = "user/" + r.Stream.ID
	}
	var u Doc
	if verifyM5(raw, keys, &u, strings.Fields("version mode instance_id resource profile scope client_id")...) != nil ||
		!r.validProof(u) || !r.Stream.Subject(String(u, "sub")) || !maps.Equal(Only(u, M5T), r.Target) {
		return nil, nil, nil, Denied
	}
	if client["user_jti"] != u["jti"] || Int(client, "exp") > Int(u, "exp") {
		return nil, nil, nil, InvalidClient
	}
	return u, uses, slices.Sorted(maps.Keys(keys)), nil
}
