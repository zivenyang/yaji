// Package gitimport 实现受限的 Git 导入：仅允许配置的 host、https（测试可 file://）、
// 不保存仓库历史、无 hooks/submodule/LFS 内容，失败信息明确且不泄露凭据。
package gitimport

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"yaji/internal/artifacts"
)

// Options 是 Git 导入的安全与超时配置。
type Options struct {
	AllowedHosts  []string
	AllowFile     bool
	AllowInsecure bool
	CAFile        string
	Timeout       time.Duration
	GitBin        string
}

// Result 是一次成功快照。
type Result struct {
	Files   []artifacts.SourceFile
	Package []byte
	Commit  string
	Label   string
}

// Error 是可读的导入错误。
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

func importErr(code, msg string) *Error { return &Error{Code: code, Message: msg} }

var shaRe = regexp.MustCompile(`^[0-9a-fA-F]{7,40}$`)

// ValidateURL 校验 Git 来源。返回的 URL 已确认无凭据/查询串/片段。
func ValidateURL(raw string, opt Options) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 2000 {
		return nil, importErr("invalid_git_url", "Git 地址不能为空且不能超过 2000 字符")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, importErr("invalid_git_url", "Git 地址格式不正确")
	}
	if u.User != nil {
		return nil, importErr("invalid_git_url", "Git 地址不能包含用户名或密码")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, importErr("invalid_git_url", "Git 地址不能包含查询串或片段")
	}
	switch u.Scheme {
	case "https":
		// 默认允许 https，但仍必须在 host 白名单内。
	case "http":
		if !opt.AllowInsecure {
			return nil, importErr("insecure_git_url", "不允许非 TLS 的 Git 地址；如仅本地测试，可显式设置 YAJI_GIT_ALLOW_INSECURE=true")
		}
	case "file":
		if !opt.AllowFile {
			return nil, importErr("forbidden_git_scheme", "仅测试允许 file:// Git 地址")
		}
		if u.Host != "" && u.Host != "localhost" {
			return nil, importErr("invalid_git_url", "file:// 只允许本机路径")
		}
		if !filepath.IsAbs(u.Path) {
			return nil, importErr("invalid_git_url", "file:// 必须是绝对路径")
		}
		return u, nil
	default:
		return nil, importErr("forbidden_git_scheme", "只允许 https（测试可 file://）Git 地址")
	}
	if u.Host == "" || u.Hostname() == "" {
		return nil, importErr("invalid_git_url", "Git 地址缺少主机名")
	}
	if len(opt.AllowedHosts) == 0 {
		return nil, importErr("git_host_not_allowed", "未配置允许的 Git host，拒绝导入")
	}
	hostname := strings.ToLower(u.Hostname())
	port := u.Port()
	allowed := false
	for _, entry := range opt.AllowedHosts {
		entry = strings.ToLower(strings.TrimSpace(entry))
		if entry == "" {
			continue
		}
		entryHost, entryPort := splitHostPortLoose(entry)
		if entryHost != hostname {
			continue
		}
		if entryPort != "" {
			// 配置了端口的条目只允许完全相同的 host:port，禁止换端口绕过。
			if port == entryPort {
				allowed = true
				break
			}
			continue
		}
		// 无端口条目只允许 scheme 默认端口：https 443 / http 80；
		// 未显式写端口等价于默认端口，其余任意端口一律拒绝。
		if port == "" || port == defaultSchemePort(u.Scheme) {
			allowed = true
			break
		}
	}
	if !allowed {
		return nil, importErr("git_host_not_allowed", "Git 主机不在允许列表内")
	}
	// 禁止明显指向本地文件的异常路径，但仍允许常规仓库路径。
	if strings.Contains(u.Path, "\x00") || !strings.HasPrefix(u.Path, "/") {
		return nil, importErr("invalid_git_url", "Git 地址路径不合法")
	}
	return u, nil
}

// splitHostPortLoose 解析允许列表条目：带端口时按 host:port 拆分，
// 不带端口时视为整个 entry 是 hostname。IPv6 字面量需写成 [::1]:port 形式。
func splitHostPortLoose(entry string) (host, port string) {
	if h, p, err := net.SplitHostPort(entry); err == nil {
		return strings.Trim(h, "[]"), p
	}
	return strings.Trim(entry, "[]"), ""
}

// defaultSchemePort 返回 scheme 的默认端口。只允许 https/http，
// ValidateURL 已在更早的分支拒绝其他 scheme。
func defaultSchemePort(scheme string) string {
	switch scheme {
	case "https":
		return "443"
	case "http":
		return "80"
	default:
		return ""
	}
}

// ValidateSubdir 校验并返回干净的相对子目录（空表示仓库根）。
func ValidateSubdir(subdir string) (string, error) {
	subdir = strings.TrimSpace(subdir)
	if subdir == "" || subdir == "." {
		return "", nil
	}
	if strings.Contains(subdir, "\\") || strings.HasPrefix(subdir, "/") || strings.Contains(subdir, "\x00") {
		return "", importErr("invalid_subdir", "子目录必须是仓库内相对路径")
	}
	clean := filepath.ToSlash(filepath.Clean(subdir))
	if clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") {
		return "", importErr("invalid_subdir", "子目录不能包含 ..")
	}
	return clean, nil
}

func sanitizeGitError(err error, rawURL string) string {
	msg := err.Error()
	if u, perr := url.Parse(rawURL); perr == nil {
		msg = strings.ReplaceAll(msg, rawURL, u.Scheme+"://"+u.Host+"/…")
	}
	msg = strings.ReplaceAll(msg, "\n", " ")
	msg = strings.TrimSpace(msg)
	if len(msg) > 300 {
		msg = msg[:300] + "…"
	}
	return "git 命令失败：" + msg
}

// gitBaseArgs 构造所有 git 子命令共享的安全配置：
//   - 禁用重定向，避免白名单 host 把请求 302 到任意地址；
//   - AllowInsecure 只影响是否允许 http scheme，绝不关闭 HTTPS TLS 校验；
//   - file:// 仅在显式 AllowFile 且目标本身是 file scheme 时放行 protocol.file.allow；
//   - CA 文件继续通过 http.sslCAInfo 传给内网 Git。
func gitBaseArgs(tmpDir, scheme string, opt Options) []string {
	args := []string{
		"-c", "core.hooksPath=" + filepath.Join(tmpDir, "no-hooks"),
		"-c", "http.followRedirects=false",
	}
	if scheme == "file" && opt.AllowFile {
		args = append(args, "-c", "protocol.file.allow=always")
	}
	if opt.CAFile != "" {
		args = append(args, "-c", "http.sslCAInfo="+opt.CAFile)
	}
	return args
}

// Import 克隆来源并生成 subdir 快照（ZIP 包）。临时目录在返回前删除，不保存仓库历史。
func Import(ctx context.Context, rawURL, ref, subdir string, opt Options) (*Result, error) {
	repoURL, err := ValidateURL(rawURL, opt)
	if err != nil {
		return nil, err
	}
	if ref != "" {
		ref = strings.TrimSpace(ref)
		if len(ref) > 200 || strings.HasPrefix(ref, "-") || strings.ContainsAny(ref, " \t\n") {
			return nil, importErr("invalid_git_ref", "Git ref 不合法")
		}
	}
	cleanSubdir, err := ValidateSubdir(subdir)
	if err != nil {
		return nil, err
	}
	if opt.Timeout <= 0 {
		opt.Timeout = 90 * time.Second
	}
	if opt.GitBin == "" {
		opt.GitBin = "git"
	}
	ctx, cancel := context.WithTimeout(ctx, opt.Timeout)
	defer cancel()
	tmp, err := os.MkdirTemp("", "yaji-git-import-*")
	if err != nil {
		return nil, importErr("git_import_failed", "无法创建临时目录")
	}
	defer os.RemoveAll(tmp)
	repoDir := filepath.Join(tmp, "repo")
	env := append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_LFS_SKIP_SMUDGE=1",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+filepath.Join(tmp, "empty-gitconfig"),
		"HOME="+tmp,
	)
	baseArgs := gitBaseArgs(tmp, repoURL.Scheme, opt)
	run := func(args ...string) (string, error) {
		full := append(append([]string{}, baseArgs...), args...)
		cmd := exec.CommandContext(ctx, opt.GitBin, full...)
		cmd.Env = env
		cmd.Dir = tmp
		out, err := cmd.CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("%s", sanitizeGitError(fmt.Errorf("%v: %s", err, string(out)), rawURL))
		}
		return strings.TrimSpace(string(out)), nil
	}
	if ref != "" && shaRe.MatchString(ref) && len(ref) >= 32 {
		// 直接拉取指定 commit。
		if _, err := run("init", "--quiet", repoDir); err != nil {
			return nil, importErr("git_import_failed", err.Error())
		}
		if _, err := run("-C", repoDir, "remote", "add", "origin", repoURL.String()); err != nil {
			return nil, importErr("git_import_failed", err.Error())
		}
		if _, err := run("-C", repoDir, "fetch", "--quiet", "--depth", "1", "--no-tags", "origin", ref); err != nil {
			return nil, importErr("git_unreachable", err.Error())
		}
		if _, err := run("-C", repoDir, "checkout", "--quiet", "--detach", "FETCH_HEAD"); err != nil {
			return nil, importErr("git_import_failed", err.Error())
		}
	} else {
		args := []string{"clone", "--quiet", "--depth", "1", "--no-tags", "--single-branch", "--no-local"}
		if ref != "" {
			args = append(args, "--branch", ref)
		}
		args = append(args, repoURL.String(), repoDir)
		if _, err := run(args...); err != nil {
			return nil, importErr("git_unreachable", err.Error())
		}
	}
	commit, err := run("-C", repoDir, "rev-parse", "HEAD")
	if err != nil || !shaRe.MatchString(commit) {
		return nil, importErr("git_import_failed", "无法解析实际 commit")
	}
	root := repoDir
	if cleanSubdir != "" {
		candidate := filepath.Join(repoDir, filepath.FromSlash(cleanSubdir))
		rel, relErr := filepath.Rel(repoDir, candidate)
		if relErr != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
			return nil, importErr("invalid_subdir", "子目录越出仓库范围")
		}
		// P4 复评整改：词法检查不够——subdir 的中间分量可能是符号链接，os.Stat/WalkDir
		// 会跟随到仓库外。这里对仓库根与子目录都做 EvalSymlinks，并要求真实子目录仍在
		// 真实仓库根内；否则拒绝导入（不读取/不返回仓库外任何文件）。
		realRepo, err := filepath.EvalSymlinks(repoDir)
		if err != nil {
			return nil, importErr("git_import_failed", "无法解析仓库根路径")
		}
		realRoot, err := filepath.EvalSymlinks(candidate)
		if err != nil {
			return nil, importErr("subdir_not_found", "指定的子目录不存在")
		}
		realRel, relErr := filepath.Rel(realRepo, realRoot)
		if relErr != nil || realRel == ".." || strings.HasPrefix(realRel, ".."+string(filepath.Separator)) || filepath.IsAbs(realRel) {
			return nil, importErr("invalid_subdir", "子目录通过符号链接越出仓库范围，拒绝导入")
		}
		st, statErr := os.Stat(realRoot)
		if statErr != nil || !st.IsDir() {
			return nil, importErr("subdir_not_found", "指定的子目录不存在")
		}
		root = realRoot
	}
	var files []artifacts.SourceFile
	err = filepath.WalkDir(root, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() == ".gitmodules" {
			return importErr("submodule_unsupported", "首版不导入 Git submodule（发现 .gitmodules）")
		}
		if d.Type()&os.ModeSymlink != 0 {
			return importErr("symlink_unsupported", "Git 快照包含符号链接，拒绝导入："+rel)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return importErr("special_file", "Git 快照包含非普通文件："+rel)
		}
		if info.Size() > artifacts.DefaultLimits.MaxFileBytes {
			return importErr("file_too_large", "Git 快照单文件超过上限："+rel)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files = append(files, artifacts.SourceFile{Path: rel, Data: data})
		return nil
	})
	if err != nil {
		if ge, ok := err.(*Error); ok {
			return nil, ge
		}
		return nil, importErr("git_import_failed", "读取 Git 快照失败："+err.Error())
	}
	snapshot, err := artifacts.SnapshotFiles(files, artifacts.DefaultLimits)
	if err != nil {
		return nil, importErr("git_import_failed", err.Error())
	}
	zipBytes, err := artifacts.BuildZip(snapshot)
	if err != nil {
		return nil, importErr("git_import_failed", "打包快照失败")
	}
	if int64(len(zipBytes)) > artifacts.DefaultLimits.MaxPackageBytes {
		return nil, importErr("archive_too_large", "Git 快照打包后超过 10 MiB 上限")
	}
	return &Result{Files: snapshot, Package: zipBytes, Commit: strings.ToLower(commit), Label: "Git 导入"}, nil
}
