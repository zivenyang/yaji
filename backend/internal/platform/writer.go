package platform

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"io"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
	"yaji/internal/httpx"
	"yaji/internal/ids"
)

var InvalidWriteScope = errors.New("受控写入范围不匹配")

// WriteProfileHint selects validation only. No claim is trusted before Verify.
func WriteProfileHint(raw string) bool {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return false
	}
	b, e := base64.RawURLEncoding.DecodeString(parts[1])
	if e != nil {
		return false
	}
	var x struct{ Profile string }
	return json.Unmarshal(b, &x) == nil && (x.Profile == CentralWrite || x.Profile == DirectWrite)
}

type WriteConfig struct {
	Profile   string   `json:"profile"`
	Issuer    string   `json:"issuer"`
	ClientID  string   `json:"client_id"`
	Resource  string   `json:"resource"`
	Subjects  []string `json:"subjects"`
	Families  []string `json:"families"`
	Provision string   `json:"provision"`
	Listen    string   `json:"listen,omitempty"`
	Source    string   `json:"source_origin,omitempty"`
	Receiver  string   `json:"receiver_origin,omitempty"`
	Gateway   string   `json:"gateway_dns,omitempty"`
	CA        string   `json:"ca_file,omitempty"`
	Cert      string   `json:"cert_file,omitempty"`
	Key       string   `json:"key_file,omitempty"`
	Users     string   `json:"user_jwks_file,omitempty"`
	Clients   string   `json:"client_jwks_file,omitempty"`
}
type Writer struct {
	Gap chan struct{}
	WriteConfig
	Route, Prefix             string
	ServerTLS                 *tls.Config
	Provider                  *Provider
	central                   *Client
	client                    *http.Client
	gateway, users, forbidden publicKeys
}

func (w *Writer) Direct() bool { return w.Profile == DirectWrite }
func (w *Writer) Supports(op string) bool {
	o, ok := Operations[op]
	return ok && slices.Contains(w.Families, o.Family)
}
func (w *Writer) Allows(sub string) bool { return slices.Contains(w.Subjects, sub) }
func (w *Writer) Registration() Doc {
	return Doc{"profile": w.Profile, "client_id": w.ClientID, "resource": w.Resource}
}
func (w *Writer) Peer(st *tls.ConnectionState, gateway bool) bool {
	if st == nil || len(st.VerifiedChains) == 0 || len(st.PeerCertificates) == 0 {
		return false
	}
	leaf := st.PeerCertificates[0]
	if time.Now().Before(leaf.NotBefore) || !time.Now().Before(leaf.NotAfter) {
		return false
	}
	if !w.Direct() {
		role := "oiam"
		if gateway {
			role = GatewayID
		}
		return serviceIdentity(leaf, role)
	}
	u, _ := url.Parse(w.Source)
	name := u.Hostname()
	if gateway {
		name = w.Gateway
	}
	return directCert(leaf, name) && !w.forbidden.contains(leaf.PublicKey)
}
func LoadWriters(path, origin string, c *Client, providers map[string]*Provider) (map[string]*Writer, error) {
	out := map[string]*Writer{}
	if path == "" {
		return out, nil
	}
	bad := errors.New("受控写入登记无效，请核对来源、角色、目标、类别与独立密钥")
	raw, e := os.ReadFile(path)
	if e != nil || !jsontext.Value(raw).IsValid() {
		return nil, bad
	}
	var configs []WriteConfig
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&configs) != nil || len(configs) == 0 {
		return nil, bad
	}
	var registrations []json.RawMessage
	if json.Unmarshal(raw, &registrations) != nil {
		return nil, bad
	}
	for _, registration := range registrations {
		item, e := ParseDoc(registration)
		fields := "profile issuer client_id resource subjects families provision"
		if item["profile"] == DirectWrite {
			fields += " listen source_origin receiver_origin gateway_dns ca_file cert_file key_file user_jwks_file client_jwks_file"
		}
		if e != nil || !Exact(item, fields) {
			return nil, bad
		}
	}
	reserved := map[string]bool{"yaji": true, "yaji-web": true}
	keys := publicKeys{}
	if c != nil {
		if pub, ok := c.ServerTLS.Certificates[0].Leaf.PublicKey.(*rsa.PublicKey); ok {
			keys[fingerprint(pub)] = pub
		}
		for _, key := range c.gateway {
			keys[fingerprint(key)] = key
		}
	}
	for _, p := range providers {
		reserved[p.WebClient] = true
		for id, pub := range p.forbidden {
			keys[id] = pub
		}
		if p.Direct != nil {
			for _, r := range p.Direct.Clients {
				reserved[r.ID] = true
			}
		}
	}
	load := func(file string) (publicKeys, error) {
		f, e := os.Open(file)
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
	for _, cfg := range configs {
		w := &Writer{Gap: make(chan struct{}, 1), WriteConfig: cfg, forbidden: keys}
		if !Reference(w.ClientID) || reserved[w.ClientID] || out[w.ClientID] != nil || w.Resource != origin+"/mcp" || len(w.Subjects) == 0 || len(w.Families) == 0 || w.Provision != "prebound" && w.Provision != "allowlisted-member" {
			return nil, bad
		}
		for _, f := range w.Families {
			if !slices.Contains([]string{"draft", "community", "publish", "share"}, f) {
				return nil, bad
			}
		}
		w.Route = Hash([]string{w.Profile, w.Issuer, w.ClientID, w.Resource})
		out[w.ClientID] = w
		if w.Profile == CentralWrite {
			if !c.DelegationEnabled() || w.Issuer != c.Issuer || w.ClientID != GatewayID || w.Source+w.Receiver+w.Listen+w.Gateway+w.CA+w.Key+w.Cert+w.Users+w.Clients != "" {
				return nil, bad
			}
			for _, sub := range w.Subjects {
				if !Subject(sub) {
					return nil, bad
				}
			}
			w.central = c
			w.Source = c.internal
			w.client = c.mtls
			w.gateway = c.gateway
			w.Prefix = "/internal/v3/"
			w.ServerTLS = c.ServerTLS.Clone()
		} else {
			if !w.Direct() || w.ClientID == GatewayID || !Origin(w.Source) || !Origin(w.Receiver) || w.Listen == "" || w.Gateway == "" {
				return nil, bad
			}
			for _, p := range providers {
				if p.Issuer == w.Issuer {
					w.Provider = p
				}
			}
			if w.Provider == nil || w.Provider.Direct == nil || w.Provision == "allowlisted-member" && !w.Provider.Provision {
				return nil, bad
			}
			for _, sub := range w.Subjects {
				if !w.Provider.Allows(sub) {
					return nil, bad
				}
			}
			src, _ := url.Parse(w.Source)
			dst, _ := url.Parse(w.Receiver)
			if src.Hostname() == dst.Hostname() || src.Hostname() == w.Gateway || dst.Hostname() == w.Gateway {
				return nil, bad
			}
			ca, e := roots(w.CA)
			if e != nil {
				return nil, bad
			}
			for _, p := range providers {
				if p.ServerTLS != nil && p.ServerTLS.ClientCAs.Equal(ca) {
					return nil, bad
				}
			}
			if c != nil && c.ServerTLS.ClientCAs.Equal(ca) {
				return nil, bad
			}
			cert, e := tls.LoadX509KeyPair(w.Cert, w.Key)
			if e != nil || !directCert(cert.Leaf, dst.Hostname()) {
				return nil, bad
			}
			if _, e = cert.Leaf.Verify(x509.VerifyOptions{Roots: ca, DNSName: dst.Hostname()}); e != nil {
				return nil, bad
			}
			w.users, e = load(w.Users)
			if e != nil {
				return nil, bad
			}
			w.gateway, e = load(w.Clients)
			if e != nil || keys.contains(cert.Leaf.PublicKey) {
				return nil, bad
			}
			if pub, ok := cert.Leaf.PublicKey.(*rsa.PublicKey); ok {
				keys[fingerprint(pub)] = pub
			}
			w.Prefix = "/internal/direct/write/v1/"
			tc := &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: ca, Certificates: []tls.Certificate{cert}, VerifyConnection: func(st tls.ConnectionState) error {
				if !w.Peer(&st, false) {
					return Denied
				}
				return nil
			}}
			w.client = &http.Client{Transport: &http.Transport{TLSClientConfig: tc, DisableCompression: true}, CheckRedirect: noRedirect, Timeout: 2 * time.Second}
			w.ServerTLS = tc.Clone()
			w.ServerTLS.ClientCAs = ca
			w.ServerTLS.ClientAuth = tls.RequireAndVerifyClientCert
		}
		w.ServerTLS.VerifyConnection = func(st tls.ConnectionState) error {
			if w.Peer(&st, false) || w.Peer(&st, true) {
				return nil
			}
			return Denied
		}
	}
	return out, nil
}
func JSONHeader(h http.Header) bool {
	mt, p, e := mime.ParseMediaType(h.Get("Content-Type"))
	return e == nil && len(h.Values("Content-Type")) == 1 && mt == "application/json" && (len(p) == 0 || len(p) == 1 && strings.EqualFold(p["charset"], "utf-8")) && h.Values("Content-Encoding") == nil
}
func (w *Writer) post(ctx context.Context, path string, in Doc) (Doc, error) {
	b, _ := json.Marshal(in)
	if len(b) > 16384 {
		return nil, Denied
	}
	req, e := http.NewRequestWithContext(ctx, "POST", w.Source+w.Prefix+path, bytes.NewReader(b))
	if e != nil {
		return nil, Unavailable
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-ID", ids.Token(18))
	req.Header.Set("Accept-Encoding", "identity")
	start := time.Now().Unix()
	resp, e := w.client.Do(req)
	if e != nil {
		return nil, Unavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || !JSONHeader(resp.Header) || resp.Header.Values("Set-Cookie") != nil || !httpx.IsNoStore(resp.Header) {
		return nil, Unavailable
	}
	raw, e := io.ReadAll(io.LimitReader(resp.Body, 16385))
	if e != nil || len(raw) > 16384 {
		return nil, Unavailable
	}
	d, e := ParseDoc(raw)
	if e != nil {
		return nil, Unavailable
	}
	if path == "reconcile" {
		return d, nil
	}
	checked := Int(d, "checked_at")
	if checked < start-2 || checked > time.Now().Unix()+2 {
		return nil, Unavailable
	}
	if d["active"] == false && len(d) == 2 {
		return nil, Denied
	}
	if d["active"] != true {
		return nil, Unavailable
	}
	delete(d, "active")
	delete(d, "checked_at")
	return d, nil
}
func (w *Writer) Head(ctx context.Context, after int64) (int64, error) {
	in := w.Registration()
	in["iss"] = w.Issuer
	in["after_seq"] = after
	out, e := w.post(ctx, "reconcile", in)
	if e != nil {
		return 0, e
	}
	v, ok := out["head_seq"].(json.Number)
	delete(out, "head_seq")
	if !ok || Hash(in) != Hash(out) {
		return 0, Unavailable
	}
	n, _ := v.Int64()
	return n, nil
}
func (w *Writer) identityFields() string {
	fields := "iss sub subject_version policy_version decision_expires_at "
	if w.Direct() {
		return fields + "profile login_sid generation family_generation issuer_epoch"
	}
	return fields + "platform_sid delegation_generation write_generation write_epoch"
}
func (w *Writer) validIdentity(d Doc) bool {
	now := time.Now().Unix()
	if d["iss"] != w.Issuer || !w.Allows(String(d, "sub")) || Int(d, "decision_expires_at") <= now || Int(d, "decision_expires_at") > now+302 {
		return false
	}
	for _, k := range strings.Fields(w.identityFields()) {
		switch k {
		case "iss", "sub":
		case "profile":
			if d[k] != w.Profile {
				return false
			}
		case "platform_sid":
			if !Subject(String(d, k)) {
				return false
			}
		case "login_sid":
			if !idPattern.MatchString(String(d, k)) || len(String(d, k)) < 22 {
				return false
			}
		default:
			if !positive(Int(d, k)) {
				return false
			}
		}
	}
	return true
}
func (w *Writer) Review(ctx context.Context, in Doc) (Doc, error) {
	out, e := w.post(ctx, "review-status", in)
	if e != nil {
		return nil, e
	}
	if !Exact(out, w.identityFields()+" decision_id") || out["decision_id"] != in["decision_id"] || !w.validIdentity(out) {
		return nil, Denied
	}
	return out, nil
}
func (w *Writer) Access(ctx context.Context, d Doc, stage string) (int64, error) {
	in := maps.Clone(d)
	delete(in, "iat")
	delete(in, "exp")
	delete(in, "aud")
	delete(in, "jti")
	if !w.Direct() {
		delete(in, "profile")
		in["application_id"] = "yaji"
		in["mode"] = "delegation"
	}
	in["assertion_jti"] = d["jti"]
	in["stage"] = stage
	out, e := w.post(ctx, "access-status", in)
	if e != nil {
		return 0, e
	}
	end := Int(out, "expires_at")
	delete(out, "expires_at")
	if Hash(in) != Hash(out) || end > Int(d, "exp") || end <= time.Now().Unix() {
		return 0, Unavailable
	}
	return end, nil
}
func (w *Writer) Verify(ctx context.Context, client, user, scope string) (Proof, Proof, Doc, error) {
	var p struct {
		Proof
		Profile string
		UserJTI string `json:"user_jti"`
	}
	var a Proof
	aud := strings.TrimSuffix(w.Resource, "/mcp") + "/oauth/token"
	if verifyJWT(client, w.gateway, &p, "profile", "user_jti") != nil || !p.valid(aud) || p.Profile != w.Profile || p.Issuer != w.ClientID || p.Sub != w.ClientID || !jtiPattern.MatchString(p.UserJTI) || p.UserJTI == p.JTI {
		return p.Proof, a, nil, InvalidClient
	}
	keys := w.users
	fields := w.identityFields() + " purpose client_id resource scope constraints"
	if !w.Direct() {
		fields += " profile"
		var e error
		keys, e = w.central.delegationKeys(ctx)
		if e != nil {
			return p.Proof, a, nil, e
		}
		for _, key := range keys {
			if w.forbidden.contains(key) {
				return p.Proof, a, nil, Denied
			}
		}
	} else {
		fields += " interaction_hash"
	}
	if verifyJWT(user, keys, &a, strings.Fields(fields)...) != nil || !a.valid(aud) {
		return p.Proof, a, nil, Denied
	}
	if a.JTI != p.UserJTI || p.Expires > a.Expires {
		return p.Proof, a, nil, InvalidClient
	}
	raw, _ := base64.RawURLEncoding.DecodeString(strings.Split(user, ".")[1])
	d, e := ParseDoc(raw)
	c := Nested(d, "constraints")
	op := String(c, "operation")
	if d["scope"] != scope || w.Supports(op) && scope != Operations[op].Scope {
		return p.Proof, a, nil, InvalidWriteScope
	}
	if e != nil || !Exact(d, fields+" aud iat exp jti") || !w.validIdentity(d) || d["client_id"] != w.ClientID || d["profile"] != w.Profile || d["resource"] != w.Resource || d["purpose"] != "reviewed_write" || d["scope"] != scope || !w.Supports(op) || scope != Operations[op].Scope || !ValidConstraints(c) || a.Expires > Int(d, "decision_expires_at") || w.Direct() && !digestPattern.MatchString(String(d, "interaction_hash")) {
		return p.Proof, a, nil, Denied
	}
	return p.Proof, a, d, nil
}
