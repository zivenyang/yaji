package ldap

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestMockLDAPProtocol 通过真实 LDAPS 协议验证 Mock LDAP。只有显式设置
// YAJI_TEST_LDAP_URL（以及测试 CA）时运行；不把本地 Mock 结果写成组织 LDAP 联调。
func TestMockLDAPProtocol(t *testing.T) {
	rawURL := os.Getenv("YAJI_TEST_LDAP_URL")
	if rawURL == "" {
		t.Skip("未设置 YAJI_TEST_LDAP_URL，跳过 Mock LDAP 协议测试")
	}
	userPassword := os.Getenv("YAJI_TEST_LDAP_USER_PASSWORD")
	if userPassword == "" {
		t.Fatal("缺少 YAJI_TEST_LDAP_USER_PASSWORD")
	}
	svc, err := New(Settings{
		URL: rawURL, CAFile: os.Getenv("YAJI_TEST_LDAP_CA_FILE"),
		BindDN:       "cn=svc,dc=intranet,dc=test",
		BindPassword: envOr("YAJI_TEST_LDAP_SVC_PASSWORD", "mock-ldap-svc-pass-123"),
		BaseDN:       "dc=intranet,dc=test", UserFilter: "(uid={username})",
		StableIDAttr: "entryUUID",
		GroupBaseDN:  "ou=groups,dc=intranet,dc=test",
		GroupFilter:  "(&(objectClass=groupOfNames)(member={dn}))",
		Timeout:      10 * time.Second,
	})
	if err != nil {
		t.Fatalf("构造 LDAP 客户端失败: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	alice, err := svc.Authenticate(ctx, "alice", userPassword)
	if err != nil {
		t.Fatalf("alice 首次认证失败: %v", err)
	}
	if alice.StableID == "" || alice.DN == "" {
		t.Fatalf("缺少稳定身份信息: %+v", alice)
	}
	again, err := svc.Authenticate(ctx, "alice", userPassword)
	if err != nil {
		t.Fatalf("alice 重复认证失败: %v", err)
	}
	if again.StableID != alice.StableID {
		t.Fatalf("稳定条目 ID 不稳定: %q != %q", again.StableID, alice.StableID)
	}

	if _, err := svc.Authenticate(ctx, "alice", "wrong-password"); KindOf(err) != KindInvalidCredentials {
		t.Fatalf("错误密码应返回 invalid_credentials，实际 %v", err)
	}
	if _, err := svc.Authenticate(ctx, "alice", ""); KindOf(err) != KindInvalidCredentials {
		t.Fatalf("空密码必须本地拒绝，实际 %v", err)
	}
	if _, err := svc.Authenticate(ctx, "nobody", userPassword); KindOf(err) != KindInvalidCredentials {
		t.Fatalf("不存在用户应返回 invalid_credentials，实际 %v", err)
	}
	if _, err := svc.Authenticate(ctx, "bob", userPassword); KindOf(err) != KindNotAdmitted {
		t.Fatalf("非准入组用户应被拒绝，实际 %v", err)
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func mockSettings(rawURL, caFile string) Settings {
	return Settings{
		URL: rawURL, CAFile: caFile,
		BindDN: "cn=svc,dc=intranet,dc=test", BindPassword: envOr("YAJI_TEST_LDAP_SVC_PASSWORD", "mock-ldap-svc-pass-123"),
		BaseDN: "dc=intranet,dc=test", UserFilter: "(uid={username})",
		StableIDAttr: "entryUUID", Timeout: 10 * time.Second,
	}
}

// TestMockLDAPRejectsUntrustedCA 证明证书不受信时客户端直接失败，不回落明文。
func TestMockLDAPRejectsUntrustedCA(t *testing.T) {
	rawURL := os.Getenv("YAJI_TEST_LDAP_URL")
	wrongCA := os.Getenv("YAJI_TEST_LDAP_WRONG_CA_FILE")
	if rawURL == "" || wrongCA == "" {
		t.Skip("未设置 YAJI_TEST_LDAP_URL/YAJI_TEST_LDAP_WRONG_CA_FILE")
	}
	svc, err := New(mockSettings(rawURL, wrongCA))
	if err != nil {
		t.Fatalf("构造客户端失败: %v", err)
	}
	_, err = svc.Authenticate(context.Background(), "alice", os.Getenv("YAJI_TEST_LDAP_USER_PASSWORD"))
	if KindOf(err) != KindTLS {
		t.Fatalf("错误 CA 应返回 tls 错误，实际 %v", err)
	}
}

// TestMockLDAPRejectsHostnameMismatch 证明证书主机名不匹配时同样失败。
func TestMockLDAPRejectsHostnameMismatch(t *testing.T) {
	rawURL := os.Getenv("YAJI_TEST_LDAP_HOST_MISMATCH_URL")
	ca := os.Getenv("YAJI_TEST_LDAP_CA_FILE")
	if rawURL == "" || ca == "" {
		t.Skip("未设置 YAJI_TEST_LDAP_HOST_MISMATCH_URL/YAJI_TEST_LDAP_CA_FILE")
	}
	svc, err := New(mockSettings(rawURL, ca))
	if err != nil {
		t.Fatalf("构造客户端失败: %v", err)
	}
	_, err = svc.Authenticate(context.Background(), "alice", os.Getenv("YAJI_TEST_LDAP_USER_PASSWORD"))
	if KindOf(err) != KindTLS {
		t.Fatalf("主机名不匹配应返回 tls 错误，实际 %v", err)
	}
}
