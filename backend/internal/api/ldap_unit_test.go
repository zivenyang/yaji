package api

import (
	"strings"
	"testing"

	"yaji/internal/ldap"
)

func TestLDAPUsernameBaseDerivedAndStable(t *testing.T) {
	du := &ldap.DirectoryUser{Username: "Alice.Doe", StableID: "uuid-a"}
	got := ldapUsernameBase(du, "ldaps://ldap:636/dc=x")
	if got != "alice.doe" {
		t.Fatalf("unexpected derived username: %q", got)
	}
	// 同名目录用户只影响派生用户名，不影响稳定身份；派生冲突由后缀解决。
	if got != ldapUsernameBase(du, "ldaps://other:636/dc=x") {
		t.Fatal("username derivation should not depend on directory instance")
	}
	fallback := &ldap.DirectoryUser{Username: "张三", StableID: "uuid-a"}
	name := ldapUsernameBase(fallback, "ldaps://ldap:636/dc=x")
	if !strings.HasPrefix(name, "ldap-") || len(name) < 5 {
		t.Fatalf("non-Latin directory username should fall back to stable hash, got %q", name)
	}
	if name != ldapUsernameBase(&ldap.DirectoryUser{Username: "张三", StableID: "uuid-a"}, "ldaps://ldap:636/dc=x") {
		t.Fatal("fallback username must be deterministic for the same identity")
	}
	if name == ldapUsernameBase(&ldap.DirectoryUser{Username: "张三", StableID: "uuid-b"}, "ldaps://ldap:636/dc=x") {
		t.Fatal("different stable identities must not share a fallback username")
	}
}

func TestSuffixUsernamePreservesLimit(t *testing.T) {
	base := strings.Repeat("a", 32)
	got := suffixUsername(base, 2)
	if len(got) > 32 {
		t.Fatalf("suffix username too long: %d", len(got))
	}
	if !strings.HasSuffix(got, "-2") {
		t.Fatalf("missing suffix: %q", got)
	}
	if got == base {
		t.Fatal("suffixed username must differ")
	}
}

func TestLDAPDisplayName(t *testing.T) {
	if got := ldapDisplayName(&ldap.DirectoryUser{DisplayName: " 林见 "}, "fallback"); got != "林见" {
		t.Fatalf("unexpected display name: %q", got)
	}
	if got := ldapDisplayName(&ldap.DirectoryUser{DisplayName: "\x00\x01"}, "alice"); got != "alice" {
		t.Fatalf("control-only display name should fall back, got %q", got)
	}
	long := strings.Repeat("名", 50)
	if got := ldapDisplayName(&ldap.DirectoryUser{DisplayName: long}, "fallback"); len([]rune(got)) != 40 {
		t.Fatalf("display name should be capped to 40 runes, got %d", len([]rune(got)))
	}
}

func TestPublicLDAPErrorMapping(t *testing.T) {
	cases := []struct {
		kind   ldap.ErrorKind
		code   string
		status int
	}{
		{ldap.KindInvalidCredentials, "invalid_credentials", 401},
		{ldap.KindNotAdmitted, "ldap_not_admitted", 403},
		{ldap.KindTLS, "ldap_tls_failed", 503},
		{ldap.KindUnavailable, "ldap_unavailable", 503},
		{ldap.KindIdentityUnsupported, "ldap_identity_unsupported", 409},
	}
	for _, tc := range cases {
		code, _, status := publicLDAPError(&ldap.Error{Kind: tc.kind})
		if code != tc.code || status != tc.status {
			t.Fatalf("kind %s mapped to %s/%d", tc.kind, code, status)
		}
	}
}
