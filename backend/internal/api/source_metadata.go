package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"yaji/internal/auth"
	"yaji/internal/httpx"
	"yaji/internal/model"
)

// 来源提供方。新增值需要同时更新 docs/api-contract.md 与 Web 选择器。
var sourceProviders = map[string]string{
	"github":       "GitHub",
	"gitea":        "Gitea",
	"git":          "Git",
	"skills.sh":    "skills.sh",
	"clawhub":      "ClawHub",
	"mcp-registry": "MCP Registry",
	"npm":          "npm",
	"pypi":         "PyPI",
	"manual":       "手动上传",
	"other":        "其他",
}

var sourceCommitRe = regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`)

type sourceInput struct {
	Provider    string
	URL         string
	Ref         string
	Commit      string
	Path        string
	Author      string
	Visibility  string
	RetrievedAt *time.Time
}

// parseSourceForm 解析 multipart 或 PATCH JSON 提供的来源字段。
// 任一字段出现即视为声明来源；没有来源字段时返回 nil。
func parseSourceForm(r *http.Request) (*sourceInput, error) {
	return parseSource(func(key string) string { return r.FormValue(key) }, true)
}

func hasSourceFields(raw map[string]json.RawMessage) bool {
	for _, key := range []string{"sourceProvider", "sourceUrl", "sourceRef", "sourceCommit", "sourcePath",
		"sourceAuthor", "sourceVisibility", "sourceRetrievedAt"} {
		if _, ok := raw[key]; ok {
			return true
		}
	}
	return false
}

// withSourceDefaults 在 PATCH/reissue 的部分来源字段上补齐旧值，避免只改 URL 时
// 把 author/ref/path/可见性静默清空。
func withSourceDefaults(raw map[string]json.RawMessage, v *model.WorkVersion) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(raw)+8)
	for k, val := range raw {
		out[k] = val
	}
	set := func(key, value string) {
		if _, ok := out[key]; ok {
			return
		}
		body, _ := json.Marshal(value)
		out[key] = body
	}
	set("sourceProvider", v.SourceProvider)
	if v.SourceURL != nil {
		set("sourceUrl", *v.SourceURL)
	}
	set("sourceRef", v.SourceRef)
	if v.SourceCommit != nil {
		set("sourceCommit", *v.SourceCommit)
	}
	set("sourcePath", v.SourcePath)
	set("sourceAuthor", v.SourceAuthor)
	if v.SourcePrivate {
		set("sourceVisibility", "private")
	} else {
		set("sourceVisibility", "public")
	}
	if v.SourceRetrievedAt != nil {
		set("sourceRetrievedAt", v.SourceRetrievedAt.UTC().Format(time.RFC3339))
	}
	return out
}

func parseSourceJSON(raw map[string]json.RawMessage) (*sourceInput, error) {
	keys := []string{"sourceProvider", "sourceUrl", "sourceRef", "sourceCommit", "sourcePath",
		"sourceAuthor", "sourceVisibility", "sourceRetrievedAt"}
	present := false
	values := map[string]string{}
	for _, key := range keys {
		v, ok := raw[key]
		if !ok {
			continue
		}
		present = true
		var s string
		if err := json.Unmarshal(v, &s); err != nil {
			return nil, httpx.Err(http.StatusBadRequest, "invalid", key+" 必须是字符串")
		}
		values[key] = s
	}
	if !present {
		return nil, nil
	}
	return parseSource(func(key string) string { return values[key] }, true)
}

func parseSource(get func(string) string, uploadDefaultPublic bool) (*sourceInput, error) {
	provider := strings.ToLower(strings.TrimSpace(get("sourceProvider")))
	rawURL := strings.TrimSpace(get("sourceUrl"))
	ref := strings.TrimSpace(get("sourceRef"))
	commit := strings.TrimSpace(get("sourceCommit"))
	sourcePath := strings.TrimSpace(get("sourcePath"))
	author := strings.TrimSpace(get("sourceAuthor"))
	visibilityMode := strings.ToLower(strings.TrimSpace(get("sourceVisibility")))
	retrieved := strings.TrimSpace(get("sourceRetrievedAt"))
	if provider == "" && rawURL == "" && ref == "" && commit == "" && sourcePath == "" && author == "" && visibilityMode == "" && retrieved == "" {
		return nil, nil
	}
	if provider == "" {
		return nil, httpx.Err(http.StatusBadRequest, "invalid", "sourceProvider 不能为空")
	}
	if _, ok := sourceProviders[provider]; !ok {
		return nil, httpx.Err(http.StatusBadRequest, "invalid", "sourceProvider 不在允许列表中")
	}
	if len([]rune(author)) > 200 {
		return nil, httpx.Err(http.StatusBadRequest, "invalid", "sourceAuthor 不能超过 200 字")
	}
	if len([]rune(ref)) > 200 {
		return nil, httpx.Err(http.StatusBadRequest, "invalid", "sourceRef 不能超过 200 字")
	}
	if rawURL != "" {
		if len(rawURL) > 2048 {
			return nil, httpx.Err(http.StatusBadRequest, "invalid", "sourceUrl 不能超过 2048 字符")
		}
		u, err := url.Parse(rawURL)
		if err != nil || u.Host == "" || (u.Scheme != "https" && !(u.Scheme == "http" && isLocalSourceHost(u.Hostname()))) {
			return nil, httpx.Err(http.StatusBadRequest, "invalid", "sourceUrl 必须是 https 地址（本地开发允许 http://localhost/127.0.0.1）")
		}
		if u.User != nil {
			return nil, httpx.Err(http.StatusBadRequest, "invalid", "sourceUrl 不能包含凭据")
		}
	}
	if commit != "" && !sourceCommitRe.MatchString(commit) {
		return nil, httpx.Err(http.StatusBadRequest, "invalid", "sourceCommit 必须是 7–64 位十六进制")
	}
	if sourcePath != "" {
		cleaned := path.Clean(strings.ReplaceAll(sourcePath, "\\", "/"))
		if cleaned == "." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") || len(cleaned) > 400 {
			return nil, httpx.Err(http.StatusBadRequest, "invalid", "sourcePath 必须是包内相对路径")
		}
		sourcePath = cleaned
	}
	if visibilityMode == "" {
		// 公开 OSS 导入默认可见；没有 URL 的来源没有可见性可谈。
		if rawURL != "" && uploadDefaultPublic {
			visibilityMode = "public"
		} else {
			visibilityMode = "private"
		}
	}
	if visibilityMode != "public" && visibilityMode != "private" {
		return nil, httpx.Err(http.StatusBadRequest, "invalid", "sourceVisibility 只能是 public 或 private")
	}
	if rawURL == "" {
		// 没有 URL 时没有可公开的地址；ref/path 按私有来源处理。
		visibilityMode = "private"
	}
	var at *time.Time
	if retrieved != "" {
		t, err := time.Parse(time.RFC3339, retrieved)
		if err != nil {
			return nil, httpx.Err(http.StatusBadRequest, "invalid", "sourceRetrievedAt 必须是 RFC3339 时间")
		}
		t = t.UTC()
		at = &t
	}
	return &sourceInput{
		Provider: provider, URL: rawURL, Ref: ref, Commit: commit, Path: sourcePath,
		Author: author, Visibility: visibilityMode, RetrievedAt: at,
	}, nil
}

func sourceProviderFromURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "git"
	}
	switch strings.ToLower(u.Hostname()) {
	case "github.com", "www.github.com":
		return "github"
	case "gitea.com", "www.gitea.com":
		return "gitea"
	default:
		return "git"
	}
}

func isLocalSourceHost(host string) bool {
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

// applySourceInput 把已校验来源写入版本；label 由服务端生成，避免客户端自由文本。
func applySourceInput(v *model.WorkVersion, in *sourceInput, now time.Time) {
	if in == nil {
		return
	}
	v.SourceProvider = in.Provider
	v.SourceRef = in.Ref
	v.SourceCommit = ptrOrNil(in.Commit)
	v.SourcePath = in.Path
	v.SourceAuthor = in.Author
	v.SourcePrivate = in.Visibility != "public"
	v.SourceRetrievedAt = in.RetrievedAt
	if v.SourceRetrievedAt == nil {
		v.SourceRetrievedAt = &now
	}
	if in.URL != "" {
		u := in.URL
		v.SourceURL = &u
	}
	v.SourceLabel = sourceProviders[in.Provider] + " 导入"
}

func ptrOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// sourceManifestJSON 只把公开可分发字段写进 manifest；私有 URL/ref/path 不进入 hash。
func sourceManifestJSON(v *model.WorkVersion) json.RawMessage {
	meta := v.PublicSourceMeta()
	if len(meta) == 0 {
		return nil
	}
	body, err := json.Marshal(meta)
	if err != nil {
		return nil
	}
	return body
}

// sourceView 构造版本来源视图；私有 URL/ref/path 只对 owner/admin 暴露。
func sourceView(actor *auth.Actor, w *model.Work, v *model.WorkVersion, allowPrivate bool) model.VersionSourceView {
	out := model.VersionSourceView{
		Type: v.SourceType, Label: v.SourceLabel, Provider: v.SourceProvider,
		Commit: v.SourceCommit, Author: v.SourceAuthor, RetrievedAt: v.SourceRetrievedAt,
		Private: v.SourcePrivate,
	}
	if !v.SourcePrivate {
		out.URL = v.SourceURL
		out.Ref = ptrOrNil(v.SourceRef)
		out.Path = v.SourcePath
		return out
	}
	if allowPrivate && actor != nil && (actor.User.ID == w.OwnerID || actor.IsAdmin()) {
		out.URLVisibleToOwner = v.SourceURL
	}
	return out
}
