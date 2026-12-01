package secretscan

import (
	"strings"
	"testing"
)

func TestScanBlocksPrivateKeyAndPlatformTokens(t *testing.T) {
	files := []File{
		{Path: "config/server.pem", Data: []byte("-----BEGIN RSA PRIVATE KEY-----\nMIIE...\n")},
		{Path: "deploy/.env", Data: []byte("AWS_ACCESS_KEY_ID=AKIAIOSFODNN7EXAMPLE\n")},
		{Path: "docs/token.md", Data: []byte("token: ghp_abcdefghijklmnopqrstuvwxyz0123456789\n")},
		{Path: "ci.yml", Data: []byte("image: x\n  GITLAB_TOKEN: glpat-abcdefghijklmnopqrst\n")},
	}
	res := Scan(files)
	if !res.Blocked {
		t.Fatalf("应阻断：%+v", res.Findings)
	}
	for _, want := range []string{"private_key", "aws_access_key", "github_token", "gitlab_token"} {
		found := false
		for _, f := range res.Findings {
			if f.Code == want && f.Severity == SeverityBlock {
				found = true
			}
		}
		if !found {
			t.Fatalf("缺少阻断类型 %s：%+v", want, res.Findings)
		}
	}
	// 错误路径/日志不得含完整秘密。
	for _, f := range res.Findings {
		if strings.Contains(f.Snippet, "AKIAIOSFODNN7EXAMPLE") || strings.Contains(f.Snippet, "ghp_abcdefghijklmnopqrstuvwxyz0123456789") {
			t.Fatalf("snippet 泄露秘密: %+v", f)
		}
	}
}

func TestScanWarnsGenericSecrets(t *testing.T) {
	res := Scan([]File{
		{Path: "app/config.json", Data: []byte(`{"api_key":"abcdefghijklmnop1234567890"}`)},
		{Path: "README.md", Data: []byte("Authorization: Bearer abcdefghijklmnopqrstuvwxyz0123456789")},
	})
	if res.Blocked {
		t.Fatalf("通用命中不应阻断公开：%+v", res.Findings)
	}
	if !res.Warned {
		t.Fatalf("应给出警告：%+v", res.Findings)
	}
}

func TestScanIgnoresBinaryAndCleanFiles(t *testing.T) {
	res := Scan([]File{
		{Path: "SKILL.md", Data: []byte("# 周报\n\n正常文档，无凭据。\n")},
		{Path: "assets/palette.bin", Data: []byte{0x00, 0x01, 0xff, 0x10}},
		{Path: "package.json", Data: []byte(`{"name":"demo","version":"1.0.0","license":"MIT"}`)},
	})
	if len(res.Findings) != 0 || res.Blocked || res.Warned {
		t.Fatalf("干净包不应命中：%+v", res.Findings)
	}
}

func TestScanDeterministicOrder(t *testing.T) {
	files := []File{
		{Path: "b.txt", Data: []byte("AKIAIOSFODNN7EXAMPLE\n")},
		{Path: "a.txt", Data: []byte("AKIAIOSFODNN7EXAMPLE\n")},
	}
	res := Scan(files)
	if len(res.Findings) != 2 || res.Findings[0].Path != "a.txt" || res.Findings[1].Path != "b.txt" {
		t.Fatalf("结果未按路径排序: %+v", res.Findings)
	}
}
