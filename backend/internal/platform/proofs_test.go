package platform

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/go-jose/go-jose/v4"
)

func TestDelegationKeyRotation(t *testing.T) {
	var set jose.JSONWebKeySet
	for _, kid := range []string{"old", "new"} {
		priv, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		set.Keys = append(set.Keys, jose.JSONWebKey{Key: &priv.PublicKey, KeyID: kid, Algorithm: "RS256", Use: "sig"})
	}
	raw, err := json.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := readKeys(bytes.NewReader(raw))
	if err != nil || len(keys) != 2 {
		t.Fatal("overlap")
	}
	for _, k := range set.Keys {
		if !keys[k.KeyID].Equal(k.Key) {
			t.Fatal("wrong key during rotation")
		}
	}
	set.Keys = set.Keys[1:]
	current, _ := json.Marshal(set)
	keys, err = readKeys(bytes.NewReader(current))
	if err != nil || keys["old"] != nil || keys["new"] == nil {
		t.Fatal("retirement")
	}
	for _, bad := range []string{
		`{"keys":[]}`, `{"keys":null}`, string(raw) + "{}",
		strings.Replace(string(raw), `"old"`, `"new"`, 1),
		strings.Replace(string(raw), `"sig"`, `"enc"`, 1),
		strings.Replace(string(raw), `"kid"`, `"KID"`, 1),
		strings.Replace(string(raw), `"kid"`, `"d":"AA","kid"`, 1),
		strings.Replace(string(raw), `"kid"`, `"kid":"old","kid"`, 1),
		`{"keys":[{"kty":"RSA","kid":"small","alg":"RS256","use":"sig","n":"AQAB","e":"AQAB"}]}`,
	} {
		if _, err = readKeys(strings.NewReader(bad)); err == nil {
			t.Fatal("accepted invalid JWKS")
		}
	}
	if ClosedObject(strings.NewReader(`{"sub":"x","\u0073ub":"x"}`), &Proof{}, "sub") == nil {
		t.Fatal("duplicate JWT claim")
	}
}

func TestInternalServiceIdentity(t *testing.T) {
	uri := func(name string) *url.URL { u, _ := url.Parse("spiffe://oiam.local/" + name); return u }
	leaf := &x509.Certificate{URIs: []*url.URL{uri("oiam")}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}}
	if !serviceIdentity(leaf, "oiam") {
		t.Fatal("valid peer denied")
	}
	for _, name := range []string{"ai-cloud-auth", GatewayID, "yaji"} {
		leaf.URIs = []*url.URL{uri(name)}
		if serviceIdentity(leaf, "oiam") {
			t.Fatal("wrong peer")
		}
	}
	leaf.URIs = []*url.URL{uri("oiam"), uri(GatewayID)}
	if serviceIdentity(leaf, "oiam") {
		t.Fatal("multiple identities")
	}
	leaf.URIs = leaf.URIs[:1]
	leaf.ExtKeyUsage = leaf.ExtKeyUsage[:1]
	if serviceIdentity(leaf, "oiam") {
		t.Fatal("missing client EKU")
	}
}
