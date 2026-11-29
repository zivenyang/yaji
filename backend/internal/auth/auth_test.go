package auth

import "testing"

func TestPasswordHashAndVerify(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if hash == "" || hash == "correct horse battery staple" {
		t.Fatal("密码必须编码为哈希")
	}
	ok, err := VerifyPassword(hash, "correct horse battery staple")
	if err != nil || !ok {
		t.Fatalf("正确密码应通过: %v %v", ok, err)
	}
	ok, err = VerifyPassword(hash, "wrong password")
	if err != nil || ok {
		t.Fatalf("错误密码应失败: %v %v", ok, err)
	}
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("短密码应拒绝")
	}
	if _, err := VerifyPassword("$bad$format", "x"); err == nil {
		t.Fatal("坏哈希格式应报错")
	}
}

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
