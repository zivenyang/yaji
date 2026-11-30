package ldap

import (
	"strings"
	"testing"

	goldap "github.com/go-ldap/ldap/v3"
)

func TestNormalizeInstanceID(t *testing.T) {
	got := NormalizeInstanceID("", "ldaps://LDAP.intranet.test", "DC=Intranet,DC=Test")
	if got != "ldaps://ldap.intranet.test:636/dc=intranet,dc=test" {
		t.Fatalf("unexpected instance id: %q", got)
	}
	if got := NormalizeInstanceID("Directory-A", "ldaps://x", "dc=x"); got != "directory-a" {
		t.Fatalf("explicit instance id not normalized: %q", got)
	}
	if got := NormalizeInstanceID("", "ldap://ldap:389", "dc=x"); got != "ldap://ldap:389/dc=x" {
		t.Fatalf("unexpected ldap instance id: %q", got)
	}
}

func TestNewValidatesSettings(t *testing.T) {
	base := Settings{
		URL: "ldaps://ldap.intranet.test:1636", BaseDN: "dc=intranet,dc=test",
		UserFilter: "(uid={username})", StableIDAttr: "entryUUID",
	}
	if _, err := New(base); err != nil {
		t.Fatalf("valid settings rejected: %v", err)
	}
	cases := map[string]Settings{
		"plaintext with allow false": func() Settings { s := base; s.URL = "ldap://ldap.intranet.test:389"; return s }(),
		"missing base dn":            func() Settings { s := base; s.BaseDN = ""; return s }(),
		"missing placeholder":        func() Settings { s := base; s.UserFilter = "(uid=x)"; return s }(),
		"group half configured":      func() Settings { s := base; s.GroupBaseDN = "ou=groups"; return s }(),
		"url with credentials":       func() Settings { s := base; s.URL = "ldaps://u:p@ldap.intranet.test:1636"; return s }(),
	}
	for name, settings := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := New(settings); err == nil {
				t.Fatalf("expected error for %s", name)
			} else if KindOf(err) != KindConfig {
				t.Fatalf("expected config error, got %v", err)
			}
		})
	}
}

func TestNewAllowsExplicitInsecureForTests(t *testing.T) {
	_, err := New(Settings{
		URL: "ldap://ldap.intranet.test:389", BaseDN: "dc=intranet,dc=test",
		UserFilter: "(uid={username})", AllowInsecure: true,
	})
	if err != nil {
		t.Fatalf("explicit test ldap:// rejected: %v", err)
	}
}

func TestNormalizeStableIDText(t *testing.T) {
	entry := goldap.NewEntry("cn=alice,dc=intranet,dc=test", map[string][]string{
		"entryUUID": {" 550E8400-E29B-41D4-A716-446655440000 "},
	})
	if got := normalizeStableID("entryUUID", entry); got != "550e8400-e29b-41d4-a716-446655440000" {
		t.Fatalf("unexpected stable id: %q", got)
	}
	if got := normalizeStableID("entryUUID", goldap.NewEntry("cn=x", nil)); got != "" {
		t.Fatalf("missing stable id should be empty, got %q", got)
	}
}

func TestNormalizeStableIDObjectGUID(t *testing.T) {
	raw := []byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef, 0xfe, 0xdc, 0xba, 0x98, 0x76, 0x54, 0x32, 0x10}
	entry := goldap.NewEntry("cn=x", map[string][]string{"objectGUID": {string(raw)}})
	if got := normalizeStableID("objectGUID", entry); got != "01234567-89ab-cdef-fedc-ba9876543210" {
		t.Fatalf("unexpected objectGUID: %q", got)
	}
}

func TestErrorKinds(t *testing.T) {
	if KindOf(errorf(KindTLS, "x")) != KindTLS {
		t.Fatal("tls kind lost")
	}
	if KindOf(assertErr{}) != KindUnavailable {
		t.Fatal("unknown error should map to unavailable")
	}
	if !strings.Contains(errorf(KindUnavailable, "boom").Error(), "unavailable") {
		t.Fatal("error message must carry kind")
	}
}

type assertErr struct{}

func (assertErr) Error() string { return "boom" }
