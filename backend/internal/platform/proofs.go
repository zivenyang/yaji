package platform

import (
	"bytes"
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/go-jose/go-jose/v4"
)

var InvalidClient = errors.New("委托客户端证明无效")

type publicKeys map[string]*rsa.PublicKey

func (keys publicKeys) contains(key any) bool {
	for _, k := range keys {
		if k.Equal(key) {
			return true
		}
	}
	return false
}

// Keep the JWKS parser separate from OIDC. A deployment file or a v2
// response may contain only RSA verification keys, each with one unique kid.
func readKeys(r io.Reader) (publicKeys, error) {
	var set struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if ClosedObject(r, &set, "keys") != nil || len(set.Keys) == 0 {
		return nil, Denied
	}
	keys := publicKeys{}
	for _, raw := range set.Keys {
		var key jose.JSONWebKey
		if ClosedObject(bytes.NewReader(raw), &key, "kty", "kid", "alg", "use", "n", "e") != nil ||
			!reference(key.KeyID) || key.Algorithm != "RS256" || key.Use != "sig" || keys[key.KeyID] != nil {
			return nil, Denied
		}
		pub, ok := key.Key.(*rsa.PublicKey)
		if !ok || pub.N.BitLen() < 2048 || pub.E < 3 || pub.E%2 == 0 {
			return nil, Denied
		}
		keys[key.KeyID] = pub
	}
	return keys, nil
}

// EnableDelegation is called during startup, before either listener starts.
func (c *Client) EnableDelegation(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return errors.New("无法读取网关公钥文件")
	}
	defer f.Close()
	keys, err := readKeys(f)
	if err != nil || keys.contains(c.ServerTLS.Certificates[0].Leaf.PublicKey) {
		return errors.New("网关公钥集无效或复用了内部证书")
	}
	c.gateway = keys
	return nil
}

func (c *Client) delegationKeys(ctx context.Context) (publicKeys, error) {
	// Fetch on every exchange. There is no stale or cross-purpose fallback.
	resp, err := c.postV2(ctx, "delegation-jwks", struct{}{})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	keys, err := readKeys(resp.Body)
	if err != nil {
		return nil, Unavailable
	}
	peer := resp.TLS.PeerCertificates[0].PublicKey
	if c.gateway.contains(peer) || keys.contains(peer) || keys.contains(c.ServerTLS.Certificates[0].Leaf.PublicKey) {
		return nil, Denied
	}
	for _, key := range keys {
		if c.gateway.contains(key) {
			return nil, Denied
		}
	}
	return keys, nil
}

type Proof struct {
	Issuer   string `json:"iss"`
	Sub      string `json:"sub"`
	Audience string `json:"aud"`
	Issued   int64  `json:"iat"`
	Expires  int64  `json:"exp"`
	JTI      string `json:"jti"`
}
type Assertion struct {
	Proof
	Target
	SID     string `json:"platform_sid"`
	Version int64  `json:"subject_version"`
	Policy  int64  `json:"policy_version"`
}

func (p Proof) valid(aud string) bool {
	now := time.Now().Unix()
	return p.Audience == aud && p.Issued > 0 && p.Issued <= now+2 && p.Expires > max(now, p.Issued) && p.Expires-p.Issued <= 60 && jtiPattern.MatchString(p.JTI)
}

func verifyJWT(raw string, keys publicKeys, claims any, extra ...string) error {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 || strings.ContainsAny(raw, "\r\n") {
		return Denied
	}
	var header struct{ Alg, Typ, Kid string }
	enc := base64.RawURLEncoding.Strict()
	b, err := enc.DecodeString(parts[0])
	if err != nil || ClosedObject(bytes.NewReader(b), &header, "alg", "typ", "kid") != nil || header.Alg != "RS256" || header.Typ != "JWT" || keys[header.Kid] == nil {
		return Denied
	}
	for _, part := range parts[1:] {
		if _, err := enc.DecodeString(part); err != nil {
			return Denied
		}
	}
	jws, err := jose.ParseSignedCompact(raw, []jose.SignatureAlgorithm{jose.RS256})
	if err != nil {
		return Denied
	}
	payload, err := jws.Verify(keys[header.Kid])
	if err != nil {
		return Denied
	}
	fields := append([]string{"iss", "sub", "aud", "iat", "exp", "jti"}, extra...)
	return ClosedObject(bytes.NewReader(payload), claims, fields...)
}

// VerifyProofs authenticates the static client before doing any network I/O.
func (c *Client) VerifyProofs(ctx context.Context, clientJWT, userJWT string) (Proof, Assertion, error) {
	var p Proof
	var a Assertion
	if !c.DelegationEnabled() || verifyJWT(clientJWT, c.gateway, &p) != nil ||
		p.Issuer != GatewayID || p.Sub != GatewayID || !p.valid(c.origin+"/oauth/token") {
		return p, a, InvalidClient
	}
	keys, err := c.delegationKeys(ctx)
	if err != nil {
		return p, a, err
	}
	if verifyJWT(userJWT, keys, &a, "platform_sid", "subject_version", "policy_version", "client_id", "resource", "purpose", "scope") != nil ||
		!a.valid(c.origin+"/oauth/token") || a.Issuer != c.Issuer || !Subject(a.Sub) || !Subject(a.SID) ||
		a.Version < 1 || a.Policy < 1 || a.Target != c.target() || a.JTI == p.JTI {
		return p, a, Denied
	}
	return p, a, nil
}
