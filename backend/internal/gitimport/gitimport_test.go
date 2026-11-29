package gitimport

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestValidateURL(t *testing.T) {
	opt := Options{AllowedHosts: []string{"gitea.internal:3000", "git.example.com"}, AllowFile: true, AllowInsecure: false}
	ok := []string{
		"https://gitea.internal:3000/team/repo.git",
		"https://git.example.com/team/repo",
	}
	for _, raw := range ok {
		if _, err := ValidateURL(raw, opt); err != nil {
			t.Fatalf("%s 应允许: %v", raw, err)
		}
	}
	bad := map[string]string{
		"https://user:pass@gitea.internal:3000/team/repo.git": "credential",
		"https://gitea.internal:3000/team/repo.git?token=x":   "query",
		"https://gitea.internal:3000/team/repo.git#frag":      "fragment",
		"http://gitea.internal:3000/team/repo.git":            "insecure",
		"https://evil.example.com/team/repo.git":              "host",
		"ftp://gitea.internal:3000/repo":                      "scheme",
		"file:///tmp/repo":                                    "file allowed", // 该用例实际允许，见下
	}
	delete(bad, "file:///tmp/repo")
	for raw, kind := range bad {
		if _, err := ValidateURL(raw, opt); err == nil {
			t.Fatalf("%s 应拒绝（%s）", raw, kind)
		}
	}
	if _, err := ValidateURL("file:///tmp/repo", opt); err != nil {
		t.Fatalf("file 应允许: %v", err)
	}
	noFile := opt
	noFile.AllowFile = false
	if _, err := ValidateURL("file:///tmp/repo", noFile); err == nil {
		t.Fatal("未显式允许时 file:// 应拒绝")
	}
	insecure := opt
	insecure.AllowInsecure = true
	if _, err := ValidateURL("http://gitea.internal:3000/repo", insecure); err != nil {
		t.Fatalf("显式允许时 http 应可用: %v", err)
	}
}

func TestValidateSubdir(t *testing.T) {
	if _, err := ValidateSubdir("../etc"); err == nil {
		t.Fatal(".. 应拒绝")
	}
	if _, err := ValidateSubdir("/abs"); err == nil {
		t.Fatal("绝对路径应拒绝")
	}
	got, err := ValidateSubdir("packages/web")
	if err != nil || got != "packages/web" {
		t.Fatalf("合法子目录失败: %v %s", err, got)
	}
}

func TestImportLocalRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("需要 git 命令，跳过 Git 导入集成测试")
	}
	repo := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	if err := os.MkdirAll(filepath.Join(repo, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# repo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "index.html"), []byte("<html></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-q", "-m", "init")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	raw := "file://" + filepath.ToSlash(repo)
	res, err := Import(ctx, raw, "main", "pkg", Options{AllowFile: true, Timeout: 30 * time.Second})
	if err != nil {
		t.Fatalf("导入失败: %v", err)
	}
	if len(res.Commit) != 40 {
		t.Fatalf("commit 长度错误: %s", res.Commit)
	}
	if len(res.Files) != 1 || res.Files[0].Path != "index.html" {
		t.Fatalf("快照文件错误: %+v", res.Files)
	}
	if len(res.Package) == 0 {
		t.Fatal("快照包为空")
	}
	if !strings.Contains(res.Label, "Git") {
		t.Fatalf("来源标签错误: %s", res.Label)
	}
}
