package auth

import "testing"

func TestPKCE(t *testing.T) {
	// RFC 7636 附录 B 向量。
	verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	want := "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	if got := S256Challenge(verifier); got != want {
		t.Fatalf("challenge=%s want=%s", got, want)
	}
	if !VerifyPKCE(verifier, want) {
		t.Fatal("正确 verifier 应验证通过")
	}
	if VerifyPKCE("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXX", want) {
		t.Fatal("错误 verifier 不应通过")
	}
	if ValidCodeVerifier("short") {
		t.Fatal("过短 verifier 应无效")
	}
}

func TestTokenHash(t *testing.T) {
	h1 := HashToken("abc")
	h2 := HashToken("abc")
	if h1 != h2 || len(h1) != 64 {
		t.Fatalf("token hash 不稳定或长度错误: %s", h1)
	}
	if HashToken("abd") == h1 {
		t.Fatal("不同 token 不应同哈希")
	}
}

func TestOIDCTarget(t *testing.T) {
	for _, v := range []string{"/", "/works/wk_123?version=ver_1&tab=issues#comment", "/me/drafts", "/discover?q=%E9%9B%85", "/topics/1"} {
		if !validTarget(v) {
			t.Fatal(v)
		}
	}
	for _, v := range []string{"", "https://other.test", "//", "//?q=1", "//other.test", "/\\other.test", "/%2Fother.test", "/../api", "/%2e%2e/internal", "/api/login", "/oauth/authorize", "/mcp", "/internal", "/%0d%0a", "/%255c", "/a\nb"} {
		if validTarget(v) {
			t.Fatal(v)
		}
	}
}
