package gitimport

import (
	"context"
	"errors"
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

// TestImportSubdirSymlinkEscape 是 P4 复评条件性 P0 的负控：
// 仓库内 subdir 分量是指向仓库外的符号链接时，必须拒绝导入，且不读取仓库外文件。
// 仅使用 t.TempDir() 合成文件，不触碰任何真实敏感路径。
func TestImportSubdirSymlinkEscape(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("需要 git 命令，跳过 Git 导入集成测试")
	}
	repo := t.TempDir()
	outside := t.TempDir()
	marker := "P4-SYMLINK-ESCAPE-MARKER"
	if err := os.WriteFile(filepath.Join(outside, "secret-marker.txt"), []byte(marker), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(repo, "escape")); err != nil {
		t.Skipf("当前文件系统不支持符号链接: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "pkg", "index.html"), []byte("<html></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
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
	run("add", "-A")
	run("commit", "-q", "-m", "init")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	raw := "file://" + filepath.ToSlash(repo)
	// 1) subdir=escape（仓库内符号链接指向仓库外目录）：必须拒绝。
	res, err := Import(ctx, raw, "main", "escape", Options{AllowFile: true, Timeout: 30 * time.Second})
	if err == nil {
		t.Fatalf("符号链接根逃逸必须拒绝导入，实际成功 files=%d package=%d", len(res.Files), len(res.Package))
	}
	var ie *Error
	if !errors.As(err, &ie) || (ie.Code != "invalid_subdir" && ie.Code != "symlink_unsupported") {
		t.Fatalf("错误码应为 invalid_subdir/symlink_unsupported，实际 %v", err)
	}
	if strings.Contains(err.Error(), marker) {
		t.Fatalf("错误信息不得包含仓库外文件内容: %v", err)
	}
	// 2) subdir=escape/child（中间符号链接分量）：同样必须拒绝，不能读到 secret-marker。
	if _, err := Import(ctx, raw, "main", "escape/child", Options{AllowFile: true, Timeout: 30 * time.Second}); err == nil {
		t.Fatal("subdir 中间符号链接分量越界必须拒绝")
	}
	// 3) 正常 subdir 仍可导入（正控）。
	if res, err := Import(ctx, raw, "main", "pkg", Options{AllowFile: true, Timeout: 30 * time.Second}); err != nil || len(res.Files) != 1 {
		t.Fatalf("正常子目录应可导入: files=%d err=%v", len(res.Files), err)
	}
}

// TestValidateURLStrictHostPort 覆盖复审 P1：host:port 必须严格匹配。
// 配置了端口的条目只允许相同端口；无端口条目只允许 scheme 默认端口。
func TestValidateURLStrictHostPort(t *testing.T) {
	opt := Options{AllowedHosts: []string{"git.example.com", "gitea.internal:3000"}}
	allowed := []string{
		"https://git.example.com/team/repo",
		"https://git.example.com:443/team/repo",
		"https://gitea.internal:3000/team/repo.git",
	}
	for _, raw := range allowed {
		if _, err := ValidateURL(raw, opt); err != nil {
			t.Fatalf("%s 应允许: %v", raw, err)
		}
	}
	denied := []string{
		"https://git.example.com:8443/team/repo",        // 配置域名但 URL 指定 8443
		"https://git.example.com:3000/team/repo",        // 默认端口条目禁止任意端口
		"https://gitea.internal/team/repo",              // 配置 :3000，缺端口等价 443，应拒绝
		"https://gitea.internal:3001/team/repo",         // 换端口绕过
		"https://gitea.internal:3000@evil.example/repo", // 凭据伪装
	}
	for _, raw := range denied {
		if _, err := ValidateURL(raw, opt); err == nil {
			t.Fatalf("%s 应拒绝", raw)
		}
	}
	// http 默认端口：AllowInsecure 只放开 scheme，不放开任意端口。
	insecure := Options{AllowedHosts: []string{"git.example.com", "gitea.internal:3000"}, AllowInsecure: true}
	if _, err := ValidateURL("http://git.example.com/repo", insecure); err != nil {
		t.Fatalf("http 默认 80 应允许: %v", err)
	}
	if _, err := ValidateURL("http://git.example.com:80/repo", insecure); err != nil {
		t.Fatalf("http:80 应允许: %v", err)
	}
	if _, err := ValidateURL("http://git.example.com:8080/repo", insecure); err == nil {
		t.Fatal("http 非默认端口应拒绝")
	}
	if _, err := ValidateURL("http://gitea.internal:3000/repo", insecure); err != nil {
		t.Fatalf("允许条目 http:3000 应通过: %v", err)
	}
}

// TestGitBaseArgsSecurity 覆盖复审 P1：禁用重定向、不因 AllowInsecure 关闭 TLS 校验、
// CA 文件继续传入、file:// 仅在显式 AllowFile 且目标为 file scheme 时放行。
func TestGitBaseArgsSecurity(t *testing.T) {
	args := gitBaseArgs("/tmp/yaji-git", "https", Options{AllowInsecure: true, AllowFile: true, CAFile: "/tmp/ca.pem"})
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "http.followRedirects=false") {
		t.Fatalf("必须禁用 Git 重定向: %v", args)
	}
	if strings.Contains(joined, "http.sslVerify=false") || strings.Contains(joined, "sslVerify") {
		t.Fatalf("AllowInsecure 不得关闭 HTTPS TLS 校验: %v", args)
	}
	if !strings.Contains(joined, "http.sslCAInfo=/tmp/ca.pem") {
		t.Fatalf("CA 文件必须继续传入: %v", args)
	}
	if strings.Contains(joined, "protocol.file.allow") {
		t.Fatalf("非 file scheme 不应开启 protocol.file.allow: %v", args)
	}

	fileArgs := strings.Join(gitBaseArgs("/tmp/yaji-git", "file", Options{AllowFile: true}), " ")
	if !strings.Contains(fileArgs, "protocol.file.allow=always") {
		t.Fatalf("显式 AllowFile 的 file:// 导入应放行: %s", fileArgs)
	}
	noFile := strings.Join(gitBaseArgs("/tmp/yaji-git", "file", Options{}), " ")
	if strings.Contains(noFile, "protocol.file.allow") {
		t.Fatalf("未 AllowFile 时不得开启 protocol.file.allow: %s", noFile)
	}
}
