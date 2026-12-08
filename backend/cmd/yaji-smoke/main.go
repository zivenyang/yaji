// yaji-smoke 对运行中的雅集实例走 HTTP + MCP 全链路，按 P1 契约逐项输出 PASS/FAIL。
//
// 契约事实源：docs/api-contract.md §10（P1 增量契约）与 docs/publish-model-redesign.md v1.5。
// 本冒烟默认实例为 auto 发布模式：首次公开 200 即时生效、无审批；manual 审批属可选合规配置，
// 不在默认冒烟的必过项内（仅在输出中提示）。
//
// MCP 使用确定性 OAuth 公共客户端 + PKCE 流程获取 Bearer；不使用长期令牌，不落盘凭据。
//
// 依赖：已运行 yajid，并已执行 yaji-seed（需要 linjian/mingjing/admin 开发样例账号）。
// 环境变量：YAJI_SMOKE_BASE_URL、YAJI_PREVIEW_BASE_URL、YAJI_DEV_PASSWORD。
//
// P1 覆盖：创建（不选类型）→ 单文件/分片上传 → 版本 ready/publish → 默认/最新/预发布 →
// 首次公开 200 → 包解析 @owner/slug@latest/@next/精确版 → 归档只读 → 作品级收藏 →
// 类型/法务自动识别与冲突手选 → 确定性 tarball/dist_sha256 → 只读 Registry →
// 治理（直接下架/申诉/恢复/单版隔离）→ 事件与统计（owner 排除/去重）→ 权限与审计。
//
// 输出：每项 PASS/FAIL；失败退出非零。不输出 Cookie/Bearer/票据/密码。
package main

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"yaji/internal/legaldoc"
)

var (
	baseURL        string
	previewURL     string
	devPass        string
	allowedOrigins string
	expectInstance string
	passed         int
	failed         int
	keepData       bool
	cleanupFailed  bool
)

func main() {
	flag.BoolVar(&keepData, "keep", false, "保留 smoke 产生的临时用户与作品（默认尽力清理）")
	flag.Parse()
	baseURL = strings.TrimRight(env("YAJI_SMOKE_BASE_URL", "http://127.0.0.1:8088"), "/")
	previewURL = strings.TrimRight(env("YAJI_PREVIEW_BASE_URL", "http://localhost:8089"), "/")
	devPass = env("YAJI_DEV_PASSWORD", "yaji-dev-only")
	allowedOrigins = strings.TrimSpace(os.Getenv("YAJI_SMOKE_ALLOWED_ORIGINS"))
	expectInstance = strings.TrimSpace(os.Getenv("YAJI_SMOKE_EXPECT_INSTANCE_ID"))
	if err := preflightIsolation(); err != nil {
		fmt.Printf("FAIL  ISOLATION_PREFLIGHT：%v\n", err)
		os.Exit(2)
	}
	if err := run(); err != nil {
		fmt.Printf("\nFAIL 致命错误: %v\n", err)
		failed++
	}
	if cleanupFailed {
		failed++
		fmt.Println("FAIL  CLEANUP_FAILED：smoke 清理动作失败或未完成（P1-06）")
	}
	fmt.Printf("\n结果：PASS %d / FAIL %d\n", passed, failed)
	if failed > 0 {
		os.Exit(1)
	}
}

// preflightIsolation 默认拒绝共享/开发资源（P1-06）：必须显式 allowlist + 期望实例 ID。
func preflightIsolation() error {
	if allowedOrigins == "" || expectInstance == "" {
		return fmt.Errorf("必须显式设置 YAJI_SMOKE_ALLOWED_ORIGINS 与 YAJI_SMOKE_EXPECT_INSTANCE_ID（默认拒绝共享/开发实例）")
	}
	origin := ""
	if u, err := url.Parse(baseURL); err == nil {
		origin = u.Scheme + "://" + u.Host
	}
	allowed := false
	for _, cand := range strings.Split(allowedOrigins, ",") {
		cand = strings.TrimSuffix(strings.TrimSpace(cand), "/")
		if cand != "" && cand == origin {
			allowed = true
		}
	}
	if !allowed {
		return fmt.Errorf("目标 %s 不在 YAJI_SMOKE_ALLOWED_ORIGINS=%s（allowlist 拒绝）", origin, allowedOrigins)
	}
	c := newClient()
	status, out, _, err := c.json(http.MethodGet, "/api/auth/session", nil, nil)
	if err != nil || status != http.StatusOK {
		return fmt.Errorf("读取实例会话失败：HTTP %d %v", status, err)
	}
	got := str(out, "instance", "id")
	if got == "" {
		return fmt.Errorf("实例会话 JSON 非法：缺少 instance.id（INSTANCE_SESSION_INVALID）")
	}
	if got != expectInstance {
		return fmt.Errorf("实例 ID 不匹配：实际 %s，期望 %s（ISOLATION_INSTANCE_MISMATCH）", got, expectInstance)
	}
	return nil
}

func env(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func check(name string, fn func() error) bool {
	if err := fn(); err != nil {
		failed++
		fmt.Printf("FAIL  %s：%v\n", name, err)
		return false
	}
	passed++
	fmt.Printf("PASS  %s\n", name)
	return true
}

func truncate(s string) string {
	if len(s) > 300 {
		return s[:300] + "…"
	}
	return s
}

func apiErr(m map[string]any) string {
	if e, ok := m["error"].(map[string]any); ok {
		return fmt.Sprintf("%v: %v", e["code"], e["message"])
	}
	b, _ := json.Marshal(m)
	return truncate(string(b))
}

// ---------- 取值小工具 ----------

func dig(v any, path ...string) any {
	cur := v
	for _, p := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur, ok = m[p]
		if !ok {
			return nil
		}
	}
	return cur
}

func digOK(v any, path ...string) bool {
	cur := v
	for _, p := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return false
		}
		cur, ok = m[p]
		if !ok {
			return false
		}
	}
	return true
}

func str(v any, path ...string) string {
	s, _ := dig(v, path...).(string)
	return s
}

func num(v any, path ...string) (float64, bool) {
	f, ok := dig(v, path...).(float64)
	return f, ok
}

func m(v any, path ...string) map[string]any {
	mm, _ := dig(v, path...).(map[string]any)
	return mm
}

func list(v any, path ...string) []any {
	aa, _ := dig(v, path...).([]any)
	return aa
}

// workCard 兼容 {work:{...}} 详情包与直接 WorkCard（发现流/创建响应）。
func workCard(out map[string]any) map[string]any {
	if w := m(out, "work"); w != nil {
		return w
	}
	return out
}

func versionView(out map[string]any) map[string]any {
	return m(out, "version")
}

func normVer(s string) string { return strings.TrimPrefix(strings.TrimSpace(s), "v") }

func shaHex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func shaPrefixed(b []byte) string { return "sha256:" + shaHex(b) }

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func randomURL(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// ---------- HTTP 客户端 ----------

type client struct {
	base string
	hc   *http.Client
	csrf string
	user map[string]any
}

func newClient() *client {
	jar, _ := cookiejar.New(nil)
	return &client{base: baseURL, hc: &http.Client{Jar: jar, Timeout: 90 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (c *client) request(method, path string, body []byte, contentType string, headers map[string]string) (int, http.Header, []byte, error) {
	if !strings.HasPrefix(path, "http") {
		path = c.base + path
	}
	req, err := http.NewRequest(method, path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.csrf != "" && method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return resp.StatusCode, resp.Header, nil, err
	}
	return resp.StatusCode, resp.Header, data, nil
}

func (c *client) json(method, path string, payload any, headers map[string]string) (int, map[string]any, http.Header, error) {
	var body []byte
	if payload != nil {
		body, _ = json.Marshal(payload)
	}
	status, header, data, err := c.request(method, path, body, "application/json", headers)
	if err != nil {
		return status, nil, header, err
	}
	var out map[string]any
	if len(data) > 0 {
		if err := json.Unmarshal(data, &out); err != nil {
			return status, nil, header, fmt.Errorf("响应不是 JSON（status=%d）: %s", status, truncate(string(data)))
		}
	}
	return status, out, header, nil
}

func (c *client) login(username, password string) error {
	status, out, _, err := c.json(http.MethodPost, "/api/auth/login", map[string]any{"username": username, "password": password}, nil)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("登录 %s 失败：HTTP %d %s", username, status, apiErr(out))
	}
	if csrf, _ := out["csrfToken"].(string); csrf != "" {
		c.csrf = csrf
	}
	if u, ok := out["user"].(map[string]any); ok {
		c.user = u
	}
	return nil
}

func (c *client) mustStatus(want int, method, path string, payload any) (map[string]any, error) {
	status, out, _, err := c.json(method, path, payload, nil)
	if err != nil {
		return nil, err
	}
	if status != want {
		return out, fmt.Errorf("%s %s 期望 %d，实际 %d %s", method, path, want, status, apiErr(out))
	}
	return out, nil
}

func (c *client) putRaw(u string, data []byte, bearer string) (int, []byte, error) {
	req, err := http.NewRequest(http.MethodPut, u, bytes.NewReader(data))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	hc := &http.Client{Timeout: 120 * time.Second}
	resp, err := hc.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, body, nil
}

func (c *client) fetch(u string) (int, http.Header, []byte, error) {
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return 0, nil, nil, err
	}
	hc := &http.Client{Timeout: 120 * time.Second}
	resp, err := hc.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	return resp.StatusCode, resp.Header, body, nil
}

// createSingleUpload 完成单文件上传（HTTP 会话）：创建任务 → PUT 字节，返回 uploadId。
func (c *client) createSingleUpload(filename string, data []byte) (string, error) {
	status, out, _, err := c.json(http.MethodPost, "/api/transfers/uploads", map[string]any{
		"filename": filename, "size": len(data), "sha256": shaPrefixed(data),
	}, nil)
	if err != nil {
		return "", err
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return "", fmt.Errorf("创建上传任务 HTTP %d %s", status, apiErr(out))
	}
	uploadID := str(out, "uploadId")
	putURL := str(out, "url")
	if uploadID == "" || putURL == "" {
		return "", fmt.Errorf("上传响应缺少 uploadId/url：%+v", out)
	}
	code, body, err := c.putRaw(putURL, data, "")
	if err != nil || code != http.StatusOK {
		return "", fmt.Errorf("上传 PUT HTTP %d %v %s", code, err, truncate(string(body)))
	}
	return uploadID, nil
}

// createVersionFromUpload 用已上传的 uploadId 创建版本（multipart）。
func (c *client) createVersionFromUpload(workID, semver, uploadID string, extra map[string]string) (int, map[string]any, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("semver", semver)
	_ = mw.WriteField("notes", "smoke "+semver)
	_ = mw.WriteField("uploadId", uploadID)
	for k, v := range extra {
		_ = mw.WriteField(k, v)
	}
	_ = mw.Close()
	status, _, data, err := c.request(http.MethodPost, "/api/works/"+workID+"/versions", buf.Bytes(), mw.FormDataContentType(), nil)
	if err != nil {
		return status, nil, err
	}
	var out map[string]any
	if len(data) > 0 {
		if err := json.Unmarshal(data, &out); err != nil {
			return status, nil, fmt.Errorf("创建版本响应不是 JSON（%d）：%s", status, truncate(string(data)))
		}
	}
	return status, out, nil
}

// createVersionArtifact 用 multipart artifact 文件创建版本（用于夹具 ZIP）。
func (c *client) createVersionArtifact(workID, semver, filename string, data []byte, extra map[string]string) (int, map[string]any, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("semver", semver)
	_ = mw.WriteField("notes", "smoke 夹具 "+semver)
	for k, v := range extra {
		_ = mw.WriteField(k, v)
	}
	fw, err := mw.CreateFormFile("artifact", filename)
	if err != nil {
		return 0, nil, err
	}
	if _, err := fw.Write(data); err != nil {
		return 0, nil, err
	}
	_ = mw.Close()
	status, _, resp, err := c.request(http.MethodPost, "/api/works/"+workID+"/versions", buf.Bytes(), mw.FormDataContentType(), nil)
	if err != nil {
		return status, nil, err
	}
	var out map[string]any
	if len(resp) > 0 {
		if err := json.Unmarshal(resp, &out); err != nil {
			return status, nil, fmt.Errorf("创建版本响应不是 JSON（%d）：%s", status, truncate(string(resp)))
		}
	}
	return status, out, nil
}

// ---------- 夹具（内置生成，保证 smoke 自包含） ----------

func zipFiles(files map[string][]byte) []byte {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	fixed := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, name := range names {
		hdr := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: fixed}
		hdr.SetMode(0644)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			continue
		}
		_, _ = w.Write(files[name])
	}
	_ = zw.Close()
	return buf.Bytes()
}

func htmlDoc(title string) []byte {
	return []byte("<!doctype html><html><head><meta charset=\"utf-8\"><title>" + title +
		"</title></head><body><h1>" + title + "</h1></body></html>")
}

func docCollectionZip() []byte {
	return zipFiles(map[string][]byte{
		"docs/guide/01-introduction.md": []byte("# 简介\n\n多文档文档集没有 README/index 主文件，应识别为 doc/collection。\n"),
		"docs/guide/02-install.md":      []byte("# 安装\n\n1. 下载 tarball\n2. 核对 dist_sha256\n"),
		"docs/reference/api.md":         []byte("# API\n\n- GET /api/works/{workId}\n"),
	})
}

func siteRootIndexZip() []byte {
	return zipFiles(map[string][]byte{
		"index.html":      []byte("<!doctype html><html><head><meta charset=\"utf-8\"><title>根目录网页</title></head><body><h1>根 index</h1></body></html>"),
		"assets/site.css": []byte("body{font-family:system-ui,sans-serif}\n"),
	})
}

func mixedBundleZip() []byte {
	bin := make([]byte, 512)
	for i := range bin {
		bin[i] = byte(i % 256)
	}
	return zipFiles(map[string][]byte{
		"bin/convert.sh":  []byte("#!/usr/bin/env bash\necho convert\n"),
		"data/sample.bin": bin,
		"config/app.toml": []byte("[app]\nmode = \"offline\"\n"),
	})
}

func licenseBytes(id string) []byte {
	text, ok := legaldoc.LicenseText(id)
	if !ok {
		return []byte(id + " license text unavailable\n")
	}
	return []byte(text)
}

func mitLicenseZip() []byte {
	return zipFiles(map[string][]byte{
		"LICENSE":      licenseBytes("MIT"),
		"package.json": []byte("{\"name\":\"smoke-mit\",\"version\":\"1.0.0\",\"license\":\"MIT\"}\n"),
		"guide.md":     []byte("# MIT 夹具\n\nLICENSE 与 package.json 均声明 MIT。\n"),
	})
}

func licenseConflictZip() []byte {
	apache := append(licenseBytes("Apache-2.0"), []byte("\n\nCopyright 2026 Smoke QA\n")...)
	return zipFiles(map[string][]byte{
		"LICENSE":      apache,
		"package.json": []byte("{\"name\":\"smoke-conflict\",\"version\":\"1.0.0\",\"license\":\"MIT\"}\n"),
		"guide.md":     []byte("# 协议冲突夹具\n\n清单声明 MIT，LICENSE 为 Apache-2.0。\n"),
	})
}

// ---------- OAuth PKCE ----------

var stateTokenRe = regexp.MustCompile(`name="state_token" value="([^"]+)"`)

func oauthAccessToken(c *client, redirectURI, scope, resource string) (string, error) {
	status, out, _, err := c.json(http.MethodPost, "/oauth/register", map[string]any{
		"client_name": "yaji-smoke", "redirect_uris": []string{redirectURI},
		"token_endpoint_auth_method": "none",
		"scope":                      scope,
	}, nil)
	if err != nil {
		return "", err
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return "", fmt.Errorf("动态注册失败：HTTP %d %s", status, apiErr(out))
	}
	clientID, _ := out["client_id"].(string)
	if clientID == "" {
		return "", fmt.Errorf("动态注册缺少 client_id")
	}
	verifier := randomURL(32)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	state := randomURL(16)
	authURL := "/oauth/authorize?" + url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirectURI},
		"state": {state}, "code_challenge": {challenge}, "code_challenge_method": {"S256"},
		"scope": {scope}, "resource": {resource},
	}.Encode()
	status, _, body, err := c.request(http.MethodGet, authURL, nil, "", nil)
	if err != nil || status != http.StatusOK {
		return "", fmt.Errorf("授权页加载失败：HTTP %d %v", status, err)
	}
	match := stateTokenRe.FindSubmatch(body)
	if match == nil {
		return "", fmt.Errorf("授权页缺少 state_token")
	}
	form := url.Values{"state_token": {string(match[1])}, "decision": {"approve"}}
	status, header, body, err := c.request(http.MethodPost, "/oauth/authorize", []byte(form.Encode()), "application/x-www-form-urlencoded", nil)
	if err != nil {
		return "", err
	}
	if status != http.StatusFound {
		return "", fmt.Errorf("授权提交失败：HTTP %d %s", status, truncate(string(body)))
	}
	loc, err := url.Parse(header.Get("Location"))
	if err != nil {
		return "", fmt.Errorf("回调地址无效")
	}
	code := loc.Query().Get("code")
	if code == "" {
		return "", fmt.Errorf("回调缺少 code")
	}
	tokenForm := url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirectURI},
		"client_id": {clientID}, "code_verifier": {verifier}, "resource": {resource},
	}
	req, err := http.NewRequest(http.MethodPost, baseURL+"/oauth/token", strings.NewReader(tokenForm.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var tokOut map[string]any
	if err := json.Unmarshal(data, &tokOut); err != nil {
		return "", fmt.Errorf("token 响应不是 JSON：%s", truncate(string(data)))
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("token 交换失败：HTTP %d %s", resp.StatusCode, apiErr(tokOut))
	}
	access, _ := tokOut["access_token"].(string)
	if access == "" {
		return "", fmt.Errorf("token 响应缺少 access_token")
	}
	return access, nil
}

// ---------- MCP ----------

type mcpClient struct {
	base  string
	token string
	id    int
	hc    *http.Client
}

func newMCP(token string) *mcpClient {
	return &mcpClient{base: baseURL, token: token, hc: &http.Client{Timeout: 60 * time.Second}}
}

func (mc *mcpClient) roundTrip(method string, params any) (int, http.Header, map[string]any, error) {
	mc.id++
	payload := map[string]any{"jsonrpc": "2.0", "id": mc.id, "method": method}
	if params != nil {
		payload["params"] = params
	}
	body, _ := json.Marshal(payload)
	req, _ := http.NewRequest(http.MethodPost, mc.base+"/mcp", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if mc.token != "" {
		req.Header.Set("Authorization", "Bearer "+mc.token)
	}
	resp, err := mc.hc.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	var out map[string]any
	if len(data) > 0 {
		_ = json.Unmarshal(data, &out)
	}
	return resp.StatusCode, resp.Header, out, nil
}

func (mc *mcpClient) tool(name string, args map[string]any, idem string) (map[string]any, bool, error) {
	params := map[string]any{"name": name, "arguments": args}
	if idem != "" {
		params["_meta"] = map[string]any{"idempotency_key": idem}
	}
	status, _, out, err := mc.roundTrip("tools/call", params)
	if err != nil {
		return nil, false, err
	}
	if status != http.StatusOK {
		return nil, false, fmt.Errorf("MCP HTTP %d：%s", status, apiErr(out))
	}
	if e, ok := out["error"].(map[string]any); ok {
		return nil, false, fmt.Errorf("JSON-RPC 错误 %v: %v", e["code"], e["message"])
	}
	result, _ := out["result"].(map[string]any)
	if result == nil {
		return nil, false, fmt.Errorf("MCP 响应缺少 result")
	}
	structured, _ := result["structuredContent"].(map[string]any)
	isErr, _ := result["isError"].(bool)
	return structured, isErr, nil
}

func (mc *mcpClient) mustTool(name string, args map[string]any) (map[string]any, error) {
	obj, isErr, err := mc.tool(name, args, "smoke-"+name+"-"+randomURL(4))
	if err != nil {
		return nil, err
	}
	if isErr {
		return obj, fmt.Errorf("%s 返回错误：%+v", name, obj)
	}
	if obj == nil {
		return nil, fmt.Errorf("%s 缺少结构化结果", name)
	}
	return obj, nil
}

func mcpObject(obj map[string]any) map[string]any {
	if o := m(obj, "object"); o != nil {
		return o
	}
	return obj
}

// ---------- 主流程 ----------

type smokeState struct {
	username string
	workID   string
	slug     string
	pkg      string
	v1       string // 1.0.0
	apiToken string
	v2       string // 1.1.0
	vBeta    string // 1.2.0-beta.1
	v3       string // 1.2.0
	v4       string // 1.4.0（收藏回归）
	private  string
	fork     string
	archive  string // 归档后删除用
	works    []string
}

func run() error {
	st := &smokeState{}
	owner := newClient()
	admin := newClient()
	other := newClient()
	anon := newClient()
	unique := fmt.Sprintf("smoke-%d-%s", time.Now().Unix(), randomHex(5))
	smokePassword := "smoke-" + randomURL(9)
	st.username = unique
	htmlV1 := htmlDoc("Smoke v1 单页")
	htmlV2 := htmlDoc("Smoke v2 单页")

	// ---------- 1. 会话与身份 ----------
	check("实例会话可读", func() error {
		status, out, _, err := anon.json(http.MethodGet, "/api/auth/session", nil, nil)
		if err != nil {
			return err
		}
		if status != http.StatusOK {
			return fmt.Errorf("HTTP %d", status)
		}
		if str(out, "instance", "id") == "" {
			return fmt.Errorf("缺少 instance.id")
		}
		return nil
	})
	registered := check("注册临时用户", func() error {
		status, out, _, err := owner.json(http.MethodPost, "/api/auth/register", map[string]any{
			"username": unique, "displayName": "Smoke 用户", "password": smokePassword,
		}, nil)
		if err != nil {
			return err
		}
		if status != http.StatusCreated {
			return fmt.Errorf("HTTP %d %s", status, apiErr(out))
		}
		owner.csrf, _ = out["csrfToken"].(string)
		owner.user, _ = out["user"].(map[string]any)
		return nil
	})
	if !registered {
		return nil
	}
	defer func() {
		if err := cleanupSmoke(st, owner, other, admin); err != nil {
			cleanupFailed = true
			fmt.Printf("WARN  清理未完成：%v\n", err)
		}
	}()
	check("样例账号 mingjing 登录", func() error { return other.login("mingjing", devPass) })
	check("样例账号 admin 登录", func() error { return admin.login("admin", devPass) })

	redirectURI := "http://127.0.0.1:53682/callback"
	ownerToken := ""
	check("OAuth 发现元数据", func() error {
		status, out, _, err := anon.json(http.MethodGet, "/.well-known/oauth-authorization-server", nil, nil)
		if err != nil {
			return err
		}
		if status != http.StatusOK || out["authorization_endpoint"] == nil || out["code_challenge_methods_supported"] == nil {
			return fmt.Errorf("元数据不完整：HTTP %d", status)
		}
		hr, _, _, _ := anon.json(http.MethodGet, "/.well-known/oauth-protected-resource", nil, nil)
		if hr != http.StatusOK {
			return fmt.Errorf("protected-resource HTTP %d", hr)
		}
		return nil
	})
	check("OAuth 动态注册 + PKCE + token（owner）", func() error {
		tok, err := oauthAccessToken(owner, redirectURI, "yaji:read yaji:social yaji:feedback yaji:publish", baseURL+"/mcp")
		if err != nil {
			return err
		}
		ownerToken = tok
		apiTok, err := oauthAccessToken(owner, redirectURI, "yaji:read yaji:social yaji:feedback yaji:publish", baseURL)
		if err != nil {
			return err
		}
		st.apiToken = apiTok
		return nil
	})
	check("MCP 无令牌 401 + resource_metadata", func() error {
		status, header, _, err := newMCP("").roundTrip("initialize", map[string]any{"protocolVersion": "2026-07-28"})
		if err != nil {
			return err
		}
		if status != http.StatusUnauthorized {
			return fmt.Errorf("期望 401，实际 %d", status)
		}
		if !strings.Contains(header.Get("WWW-Authenticate"), "resource_metadata") {
			return fmt.Errorf("缺少 resource_metadata")
		}
		return nil
	})
	mcpOwner := newMCP(ownerToken)
	check("MCP initialize / notifications/initialized / tools/list", func() error {
		status, _, out, err := mcpOwner.roundTrip("initialize", map[string]any{"protocolVersion": "2026-07-28", "clientInfo": map[string]any{"name": "yaji-smoke"}})
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("initialize HTTP %d %v", status, err)
		}
		if out["result"] == nil {
			return fmt.Errorf("initialize 缺少 result")
		}
		status, _, _, err = mcpOwner.roundTrip("notifications/initialized", nil)
		if err != nil || status != http.StatusAccepted {
			return fmt.Errorf("initialized 期望 202（MCP 协议通知，非审批），实际 %d %v", status, err)
		}
		status, _, out, err = mcpOwner.roundTrip("tools/list", nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("tools/list HTTP %d %v", status, err)
		}
		names := map[string]bool{}
		for _, t := range list(out, "result", "tools") {
			if tm, ok := t.(map[string]any); ok {
				names[fmt.Sprint(tm["name"])] = true
			}
		}
		for _, want := range []string{
			"yaji_whoami", "yaji_get_work", "yaji_get_version", "yaji_list_versions",
			"yaji_create_work", "yaji_create_upload", "yaji_upload_part", "yaji_complete_upload",
			"yaji_create_version", "yaji_publish_version", "yaji_withdraw_version",
			"yaji_archive_work", "yaji_unarchive_work", "yaji_bookmark_work",
			"yaji_get_package", "yaji_resolve_package", "yaji_list_licenses",
			"yaji_set_work_settings", "yaji_set_work_kind", "yaji_set_work_visibility", "yaji_set_version_legal",
			"yaji_set_version_prerelease", "yaji_get_work_stats", "yaji_get_account_analytics", "yaji_get_work_analytics",
			"yaji_submit_report", "yaji_list_my_reports",
			"yaji_create_issue", "yaji_comment_issue", "yaji_update_issue",
			"yaji_list_issues", "yaji_get_issue", "yaji_list_issue_labels",
			"yaji_manage_issue", "yaji_manage_issue_labels",
			"yaji_list_notifications", "yaji_mark_notification_read",
		} {
			if !names[want] {
				return fmt.Errorf("tools/list 缺少 P2 工具 %s", want)
			}
		}
		for _, gone := range []string{
			"yaji_bookmark_version", "yaji_list_feedback_todo", "yaji_track_feedback",
			"yaji_resolve_feedback", "yaji_submit_feedback", "yaji_list_my_feedback",
			"yaji_get_feedback", "yaji_dismiss_report",
		} {
			if names[gone] {
				return fmt.Errorf("tools/list 仍暴露已删除工具 %s", gone)
			}
		}
		if names["yaji_create_preview_ticket"] {
			return fmt.Errorf("MCP 不应暴露会返回预览凭据的工具")
		}
		return nil
	})
	check("MCP whoami 与 HTTP 身份一致", func() error {
		obj, err := mcpOwner.mustTool("yaji_whoami", map[string]any{})
		if err != nil {
			return err
		}
		object := mcpObject(obj)
		if got := str(object, "user", "username"); got != unique {
			return fmt.Errorf("whoami 用户名不符：%q", got)
		}
		return nil
	})

	// ---------- 2. 创建作品 / 幂等 ----------
	idemKey := "smoke-create-" + randomURL(6)
	createBody := map[string]any{"title": "Smoke 作品 " + unique[6:], "summary": "P1 冒烟测试作品"}
	check("创建作品（不传 kind）+ 幂等重放/不同体 409", func() error {
		status, first, header, err := owner.json(http.MethodPost, "/api/works", createBody, map[string]string{"Idempotency-Key": idemKey})
		if err != nil || status != http.StatusCreated {
			return fmt.Errorf("首次创建 HTTP %d %s %v", status, apiErr(first), err)
		}
		firstID := str(first, "id")
		if firstID == "" {
			return fmt.Errorf("首次创建缺少 work id")
		}
		st.workID = firstID
		st.works = append(st.works, firstID)
		status, replay, replayHeader, err := owner.json(http.MethodPost, "/api/works", createBody, map[string]string{"Idempotency-Key": idemKey})
		if err != nil || status != http.StatusCreated {
			return fmt.Errorf("重放 HTTP %d %v", status, err)
		}
		if str(replay, "id") != firstID || replayHeader.Get("Idempotent-Replayed") != "true" {
			return fmt.Errorf("重放未返回首次结果（header=%q）", replayHeader.Get("Idempotent-Replayed"))
		}
		_ = header
		status, conflict, _, _ := owner.json(http.MethodPost, "/api/works", map[string]any{"title": "Smoke 不同体", "summary": "不同"}, map[string]string{"Idempotency-Key": idemKey})
		if status != http.StatusConflict {
			return fmt.Errorf("不同体期望 409，实际 %d %s", status, apiErr(conflict))
		}
		if str(first, "packageName") == "" || str(first, "kindStatus") != "pending" {
			return fmt.Errorf("创建响应应含 packageName 且 kindStatus=pending：%s", truncate(string(mustJSON(first))))
		}
		if digOK(first, "recommendedVersionId") || digOK(first, "visibleVersionId") {
			return fmt.Errorf("创建响应仍含旧字段 recommendedVersionId/visibleVersionId")
		}
		st.pkg = str(first, "packageName")
		if st.pkg == "" {
			return fmt.Errorf("缺少 packageName")
		}
		parts := strings.SplitN(strings.TrimPrefix(st.pkg, "@"), "/", 2)
		if len(parts) != 2 || parts[1] == "" {
			return fmt.Errorf("packageName 格式错误：%q", st.pkg)
		}
		st.slug = parts[1]
		return nil
	})
	if st.workID == "" {
		return nil
	}
	check("PATCH 未知字段 → 400 unknown_field（旧字段不再兼容）", func() error {
		status, out, _, _ := owner.json(http.MethodPatch, "/api/works/"+st.workID, map[string]any{"unknownField": true}, nil)
		if status != http.StatusBadRequest || str(out, "error", "code") != "unknown_field" {
			return fmt.Errorf("期望 400 unknown_field，实际 %d/%s", status, str(out, "error", "code"))
		}
		return nil
	})

	// ---------- 3. MCP 上传 → 创建版本 → 发布 ----------
	check("MCP create_upload + HTTP PUT 原始字节（单文件）", func() error {
		obj, err := mcpOwner.mustTool("yaji_create_upload", map[string]any{
			"filename": "index.html", "size": len(htmlV1), "sha256": shaPrefixed(htmlV1),
		})
		if err != nil {
			return err
		}
		object := mcpObject(obj)
		uploadID := str(object, "uploadId")
		putURL := str(object, "url")
		if uploadID == "" || putURL == "" {
			return fmt.Errorf("create_upload 缺少 uploadId/url：%+v", object)
		}
		code, body, err := owner.putRaw(putURL, htmlV1, st.apiToken)
		if err != nil || code != http.StatusOK {
			return fmt.Errorf("PUT 期望 200，实际 %d %v %s", code, err, truncate(string(body)))
		}
		if next := list(obj, "nextSteps"); next == nil {
			return fmt.Errorf("create_upload 缺少 nextSteps")
		}
		// 用 uploadId 立即创建版本，避免跨断言传值。
		obj, err = mcpOwner.mustTool("yaji_create_version", map[string]any{
			"workId": st.workID, "semver": "1.0.0", "notes": "smoke v1", "uploadId": uploadID,
		})
		if err != nil {
			return err
		}
		version := mcpObject(obj)
		v := m(version, "version")
		if v == nil {
			v = version
		}
		if str(v, "status") != "ready" {
			return fmt.Errorf("版本期望 ready（创建不等于发布），实际 %v", str(v, "status"))
		}
		if str(v, "prerelease") == "true" {
			return fmt.Errorf("1.0.0 不应是预发布")
		}
		distSHA := str(v, "dist", "sha256")
		if !strings.HasPrefix(distSHA, "sha256:") {
			return fmt.Errorf("版本缺少 dist.sha256：%s", truncate(string(mustJSON(v))))
		}
		st.v1 = str(v, "id")
		if st.v1 == "" {
			return fmt.Errorf("版本缺少 id")
		}
		return nil
	})
	check("MCP publish_version → default/latest 指针", func() error {
		obj, err := mcpOwner.mustTool("yaji_publish_version", map[string]any{"workId": st.workID, "versionId": st.v1})
		if err != nil {
			return err
		}
		object := mcpObject(obj)
		if def := str(object, "defaultVersionId"); def != st.v1 {
			return fmt.Errorf("首次发布 defaultVersionId=%q，期望 %q", def, st.v1)
		}
		if latest := str(object, "latestVersionId"); latest != st.v1 {
			return fmt.Errorf("首次发布 latestVersionId=%q，期望 %q", latest, st.v1)
		}
		return nil
	})
	check("首次公开默认 200 即时生效（无 202/审批）", func() error {
		status, out, _, err := owner.json(http.MethodPatch, "/api/works/"+st.workID, map[string]any{"visibility": "public"}, nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("首次公开期望 200，实际 %d %s %v", status, apiErr(out), err)
		}
		if str(out, "visibility") != "public" {
			return fmt.Errorf("公开后 visibility=%q", str(out, "visibility"))
		}
		if digOK(out, "approvalId") || digOK(out, "approval") {
			return fmt.Errorf("默认路径不应返回审批信息：%s", truncate(string(mustJSON(out))))
		}
		if state := str(out, "state"); state != "" && state != "active" {
			return fmt.Errorf("公开后 state=%q", state)
		}
		return nil
	})
	check("公开后匿名可见 + 固定版不回退", func() error {
		status, out, _, err := anon.json(http.MethodGet, "/api/works/"+st.workID, nil, nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("匿名详情 HTTP %d %v", status, err)
		}
		work := workCard(out)
		if str(work, "visibility") != "public" {
			return fmt.Errorf("visibility=%q", str(work, "visibility"))
		}
		if def := str(work, "defaultVersionId"); def != st.v1 {
			return fmt.Errorf("defaultVersionId=%q，期望 %q", def, st.v1)
		}
		// 分享链接锁固定版本：不存在/已撤回版本 404，不回退。
		status, fixed, _, _ := anon.json(http.MethodGet, "/api/works/"+st.workID+"?version=1.0.0", nil, nil)
		if status != http.StatusOK || str(fixed, "version", "id") != st.v1 {
			return fmt.Errorf("固定版读取失败：HTTP %d version=%q", status, str(fixed, "version", "id"))
		}
		status, missing, _, _ := anon.json(http.MethodGet, "/api/works/"+st.workID+"?version=9.9.9", nil, nil)
		if status != http.StatusNotFound || str(missing, "error", "code") != "version_not_found" {
			return fmt.Errorf("不存在固定版期望 404 version_not_found，实际 %d/%s", status, str(missing, "error", "code"))
		}
		// 允许 Fork（归档后 Fork 也要求 allowFork）。
		status, _, _, _ = owner.json(http.MethodPatch, "/api/works/"+st.workID, map[string]any{"allowFork": true}, nil)
		if status != http.StatusOK {
			return fmt.Errorf("开启 allowFork HTTP %d", status)
		}
		return nil
	})

	// ---------- 4. 包标识与解析 ----------
	check("包元数据：packageName/slug/latest 与 availability", func() error {
		status, out, _, err := anon.json(http.MethodGet, "/api/packages/"+strings.TrimPrefix(st.pkg, "@"), nil, nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("包元数据 HTTP %d %s %v", status, apiErr(out), err)
		}
		if str(out, "package") != st.pkg {
			return fmt.Errorf("package=%q，期望 %q", str(out, "package"), st.pkg)
		}
		if tag := distTag(out, "latest"); tag != "1.0.0" {
			return fmt.Errorf("dist-tags.latest=%q，期望 1.0.0", tag)
		}
		query := url.Values{"slug": {"smoke-avail-" + randomURL(4)}}
		status, avail, _, _ := owner.json(http.MethodGet, "/api/packages/availability?"+query.Encode(), nil, nil)
		if status != http.StatusOK {
			return fmt.Errorf("availability HTTP %d %s", status, apiErr(avail))
		}
		if _, ok := avail["available"]; !ok {
			return fmt.Errorf("availability 缺少 available：%s", truncate(string(mustJSON(avail))))
		}
		return nil
	})
	check("包解析：@latest/精确版/未知版", func() error {
		base := "/api/packages/" + strings.TrimPrefix(st.pkg, "@")
		status, latest, _, _ := anon.json(http.MethodGet, base+"/latest", nil, nil)
		if status != http.StatusOK || str(latest, "versionId") != st.v1 {
			return fmt.Errorf("@latest HTTP %d versionId=%q", status, str(latest, "versionId"))
		}
		status, exact, _, _ := anon.json(http.MethodGet, base+"/1.0.0", nil, nil)
		if status != http.StatusOK || str(exact, "versionId") != st.v1 {
			return fmt.Errorf("精确版 HTTP %d versionId=%q", status, str(exact, "versionId"))
		}
		if str(exact, "dist", "sha256") == "" {
			return fmt.Errorf("解析结果缺少 dist.sha256")
		}
		status, _, _, _ = anon.json(http.MethodGet, base+"/9.9.9", nil, nil)
		if status != http.StatusNotFound {
			return fmt.Errorf("未知版本期望 404，实际 %d", status)
		}
		status, _, _, _ = anon.json(http.MethodGet, base+"/next", nil, nil)
		if status != http.StatusNotFound {
			return fmt.Errorf("无预发布时 @next 期望 404 no_prerelease，实际 %d", status)
		}
		return nil
	})
	check("首次发布后 slug 锁定 409", func() error {
		status, out, _, _ := owner.json(http.MethodPatch, "/api/works/"+st.workID, map[string]any{"slug": "smoke-renamed"}, nil)
		if status != http.StatusConflict || str(out, "error", "code") != "slug_locked" {
			return fmt.Errorf("期望 409 slug_locked，实际 %d/%s", status, str(out, "error", "code"))
		}
		return nil
	})

	// ---------- 5. 默认/最新/预发布 ----------
	check("发布 v1.1.0 正式版 → 默认版本切换", func() error {
		uploadID, err := owner.createSingleUpload("index.html", htmlV2)
		if err != nil {
			return err
		}
		status, out, err := owner.createVersionFromUpload(st.workID, "1.1.0", uploadID, nil)
		if err != nil || (status != http.StatusCreated && status != http.StatusOK) {
			return fmt.Errorf("创建 v1.1.0 HTTP %d %v %s", status, err, truncate(string(mustJSON(out))))
		}
		st.v2 = str(out, "version", "id")
		if st.v2 == "" {
			return fmt.Errorf("创建 v1.1.0 缺少版本 id")
		}
		owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+st.workID+"/versions/"+st.v2+"/publish", map[string]any{})
		status, detail, _, _ := owner.json(http.MethodGet, "/api/works/"+st.workID, nil, nil)
		if status != http.StatusOK {
			return fmt.Errorf("详情 HTTP %d", status)
		}
		if def := str(workCard(detail), "defaultVersionId"); def != st.v2 {
			return fmt.Errorf("发布 1.1.0 后 defaultVersionId=%q，期望 %q", def, st.v2)
		}
		return nil
	})
	check("预发布 v1.2.0-beta.1 不改变 @latest、@next 指向 beta", func() error {
		uploadID, err := owner.createSingleUpload("index.html", append(htmlV1, []byte("<!-- beta -->\n")...))
		if err != nil {
			return err
		}
		status, out, err := owner.createVersionFromUpload(st.workID, "1.2.0-beta.1", uploadID, map[string]string{"prerelease": "true"})
		if err != nil || (status != http.StatusCreated && status != http.StatusOK) {
			return fmt.Errorf("创建 beta HTTP %d %v", status, err)
		}
		st.vBeta = str(out, "version", "id")
		if st.vBeta == "" {
			return fmt.Errorf("缺少 beta 版本 id")
		}
		if dig(out, "version", "prerelease") != true {
			return fmt.Errorf("beta 版本 prerelease 应为 true：%s", truncate(string(mustJSON(out))))
		}
		owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+st.workID+"/versions/"+st.vBeta+"/publish", map[string]any{})
		status, detail, _, _ := owner.json(http.MethodGet, "/api/works/"+st.workID, nil, nil)
		if status != http.StatusOK {
			return fmt.Errorf("详情 HTTP %d", status)
		}
		work := workCard(detail)
		if def := str(work, "defaultVersionId"); def != st.v2 {
			return fmt.Errorf("beta 发布后 defaultVersionId=%q，应仍为 v1.1.0 %q", def, st.v2)
		}
		if latest := str(work, "latestVersion", "semver"); normVer(latest) != "1.2.0-beta.1" {
			return fmt.Errorf("latestVersion=%q，期望 1.2.0-beta.1", latest)
		}
		base := "/api/packages/" + strings.TrimPrefix(st.pkg, "@")
		status, latestPkg, _, _ := anon.json(http.MethodGet, base+"/latest", nil, nil)
		if status != http.StatusOK || normVer(str(latestPkg, "version")) != "1.1.0" {
			return fmt.Errorf("@latest 应仍为 1.1.0，实际 %d/%q", status, str(latestPkg, "version"))
		}
		status, nextPkg, _, _ := anon.json(http.MethodGet, base+"/next", nil, nil)
		if status != http.StatusOK || normVer(str(nextPkg, "version")) != "1.2.0-beta.1" {
			return fmt.Errorf("@next 期望 1.2.0-beta.1，实际 %d/%q", status, str(nextPkg, "version"))
		}
		return nil
	})
	check("发布 v1.2.0 正式版 → @latest 自动切换、@next 仍 beta", func() error {
		uploadID, err := owner.createSingleUpload("index.html", append(htmlDoc("Smoke v1.2.0"), []byte("<!-- stable -->\n")...))
		if err != nil {
			return err
		}
		status, out, err := owner.createVersionFromUpload(st.workID, "1.2.0", uploadID, nil)
		if err != nil || (status != http.StatusCreated && status != http.StatusOK) {
			return fmt.Errorf("创建 v1.2.0 HTTP %d %v", status, err)
		}
		st.v3 = str(out, "version", "id")
		owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+st.workID+"/versions/"+st.v3+"/publish", map[string]any{})
		status, detail, _, _ := owner.json(http.MethodGet, "/api/works/"+st.workID, nil, nil)
		if status != http.StatusOK {
			return fmt.Errorf("详情 HTTP %d", status)
		}
		if def := str(workCard(detail), "defaultVersionId"); def != st.v3 {
			return fmt.Errorf("发布 1.2.0 后 defaultVersionId=%q，期望 %q", def, st.v3)
		}
		base := "/api/packages/" + strings.TrimPrefix(st.pkg, "@")
		status, latestPkg, _, _ := anon.json(http.MethodGet, base+"/latest", nil, nil)
		if status != http.StatusOK || normVer(str(latestPkg, "version")) != "1.2.0" {
			return fmt.Errorf("@latest 期望 1.2.0，实际 %d/%q", status, str(latestPkg, "version"))
		}
		status, nextPkg, _, _ := anon.json(http.MethodGet, base+"/next", nil, nil)
		if status != http.StatusOK || normVer(str(nextPkg, "version")) != "1.2.0-beta.1" {
			return fmt.Errorf("@next 期望 1.2.0-beta.1，实际 %d/%q", status, str(nextPkg, "version"))
		}
		return nil
	})
	check("SemVer 后缀推导预发布（1.3.0-rc.1，不发布）", func() error {
		uploadID, err := owner.createSingleUpload("index.html", append(htmlDoc("Smoke v1.3.0-rc.1"), []byte("<!-- rc -->\n")...))
		if err != nil {
			return err
		}
		status, out, err := owner.createVersionFromUpload(st.workID, "1.3.0-rc.1", uploadID, nil)
		if err != nil || (status != http.StatusCreated && status != http.StatusOK) {
			return fmt.Errorf("创建 rc HTTP %d %v", status, err)
		}
		if dig(out, "version", "prerelease") != true {
			return fmt.Errorf("1.3.0-rc.1 应自动推导 prerelease=true：%s", truncate(string(mustJSON(out))))
		}
		return nil
	})

	// ---------- 6. 归档只读 ----------
	check("归档成功且响应带 archived/state", func() error {
		status, out, _, err := owner.json(http.MethodPost, "/api/works/"+st.workID+"/archive", map[string]any{}, nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("归档 HTTP %d %s %v", status, apiErr(out), err)
		}
		if dig(out, "archived") != true || str(out, "state") != "archived" {
			return fmt.Errorf("归档响应缺少 archived=true/state=archived：%s", truncate(string(mustJSON(out))))
		}
		return nil
	})
	check("归档后公开详情 200 + 徽标；写操作 409", func() error {
		status, out, _, err := anon.json(http.MethodGet, "/api/works/"+st.workID, nil, nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("归档后公开详情期望 200，实际 %d %v", status, err)
		}
		if dig(workCard(out), "archived") != true {
			return fmt.Errorf("归档徽标缺失")
		}
		status, edit, _, _ := owner.json(http.MethodPatch, "/api/works/"+st.workID, map[string]any{"summary": "归档后编辑"}, nil)
		if status != http.StatusConflict || str(edit, "error", "code") != "work_archived" {
			return fmt.Errorf("归档后编辑期望 409 work_archived，实际 %d/%s", status, str(edit, "error", "code"))
		}
		uploadID, err := owner.createSingleUpload("archived.html", htmlDoc("归档后新版本"))
		if err != nil {
			return err
		}
		status, ver, err := owner.createVersionFromUpload(st.workID, "1.9.0", uploadID, nil)
		if err != nil || status != http.StatusConflict || str(ver, "error", "code") != "work_archived" {
			return fmt.Errorf("归档后发版期望 409 work_archived，实际 %d/%s", status, str(ver, "error", "code"))
		}
		return nil
	})
	check("归档后预览/下载/Fork/收藏仍可用", func() error {
		if st.v3 == "" {
			return fmt.Errorf("前置版本 ID 为空（v1.2.0 创建失败）")
		}
		status, pv, _, _ := anon.json(http.MethodPost, "/api/works/"+st.workID+"/versions/"+st.v3+"/preview-ticket", map[string]any{}, nil)
		if status != http.StatusOK || str(pv, "url") == "" {
			return fmt.Errorf("归档后预览票据 HTTP %d %s", status, apiErr(pv))
		}
		status, dl, _, _ := anon.json(http.MethodPost, "/api/works/"+st.workID+"/versions/"+st.v3+"/download-ticket", map[string]any{}, nil)
		if status != http.StatusOK || str(dl, "url") == "" {
			return fmt.Errorf("归档后下载票据 HTTP %d %s", status, apiErr(dl))
		}
		status, bm, _, _ := other.json(http.MethodPut, "/api/works/"+st.workID+"/bookmark", map[string]any{}, nil)
		if status != http.StatusOK {
			return fmt.Errorf("归档后收藏 HTTP %d %s", status, apiErr(bm))
		}
		other.mustStatus(http.StatusOK, http.MethodDelete, "/api/works/"+st.workID+"/bookmark", nil)
		status, fork, _, _ := other.json(http.MethodPost, "/api/works/"+st.workID+"/versions/"+st.v3+"/fork", map[string]any{}, nil)
		if status != http.StatusCreated && status != http.StatusOK {
			return fmt.Errorf("归档后 Fork HTTP %d %s", status, apiErr(fork))
		}
		st.fork = str(fork, "work", "id")
		if st.fork == "" {
			st.fork = str(fork, "id")
		}
		if st.fork != "" {
			st.works = append(st.works, st.fork)
		}
		return nil
	})
	check("发现流默认包含归档，state=active 排除", func() error {
		status, out, _, _ := anon.json(http.MethodGet, "/api/works?limit=50", nil, nil)
		if status != http.StatusOK {
			return fmt.Errorf("默认发现流 HTTP %d", status)
		}
		found, archived := findCard(list(out, "items"), st.workID)
		if !found {
			return fmt.Errorf("默认发现流应包含归档作品（设计 §6.1）")
		}
		if !archived {
			return fmt.Errorf("发现流归档作品缺少 archived=true 徽标")
		}
		status, active, _, _ := anon.json(http.MethodGet, "/api/works?state=active&limit=50", nil, nil)
		if status != http.StatusOK {
			return fmt.Errorf("state=active HTTP %d", status)
		}
		if found, _ := findCard(list(active, "items"), st.workID); found {
			return fmt.Errorf("state=active 不应包含归档作品")
		}
		return nil
	})
	check("解档恢复可写", func() error {
		owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+st.workID+"/unarchive", map[string]any{})
		status, out, _, _ := anon.json(http.MethodGet, "/api/works/"+st.workID, nil, nil)
		if status != http.StatusOK || dig(workCard(out), "archived") == true {
			return fmt.Errorf("解档后详情 HTTP %d archived=%v", status, dig(workCard(out), "archived"))
		}
		status, edit, _, _ := owner.json(http.MethodPatch, "/api/works/"+st.workID, map[string]any{"summary": "解档后可写"}, nil)
		if status != http.StatusOK {
			return fmt.Errorf("解档后编辑 HTTP %d %s", status, apiErr(edit))
		}
		return nil
	})

	// ---------- 7. 作品级收藏 ----------
	check("作品级收藏空体成功 + 列表可见 + 显式 versionId 400 invalid", func() error {
		status, out, _, _ := other.json(http.MethodPut, "/api/works/"+st.workID+"/bookmark", map[string]any{}, nil)
		if status != http.StatusOK || dig(out, "bookmarked") != true {
			return fmt.Errorf("作品级收藏 HTTP %d %s", status, apiErr(out))
		}
		status, marks, _, _ := other.json(http.MethodGet, "/api/me/bookmarks", nil, nil)
		if status != http.StatusOK {
			return fmt.Errorf("收藏列表 HTTP %d", status)
		}
		if !containsID(list(marks, "items"), st.workID) {
			return fmt.Errorf("收藏列表不含作品 %s", st.workID)
		}
		status, explicit, _, _ := other.json(http.MethodPut, "/api/works/"+st.workID+"/bookmark", map[string]any{"versionId": st.v1}, nil)
		if status != http.StatusBadRequest || str(explicit, "error", "code") != "invalid" {
			return fmt.Errorf("显式 versionId 期望 400 invalid，实际 %d/%s", status, str(explicit, "error", "code"))
		}
		return nil
	})
	check("收藏随作品保留（发版/撤回/转私再公开）", func() error {
		// 发新版。
		uploadID, err := owner.createSingleUpload("index.html", append(htmlDoc("Smoke v1.4.0"), []byte("<!-- v14 -->\n")...))
		if err != nil {
			return err
		}
		status, out, err := owner.createVersionFromUpload(st.workID, "1.4.0", uploadID, nil)
		if err != nil || (status != http.StatusCreated && status != http.StatusOK) {
			return fmt.Errorf("创建 v1.4.0 HTTP %d %v", status, err)
		}
		st.v4 = str(out, "version", "id")
		owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+st.workID+"/versions/"+st.v4+"/publish", map[string]any{})
		if ok, err := bookmarkContains(other, st.workID); err != nil || !ok {
			return fmt.Errorf("发新版后收藏丢失：%v", err)
		}
		// 转私再公开。
		owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+st.workID, map[string]any{"visibility": "private"})
		if ok, err := bookmarkContains(other, st.workID); err != nil || !ok {
			return fmt.Errorf("转私后收藏丢失：%v", err)
		}
		status, pub, _, _ := owner.json(http.MethodPatch, "/api/works/"+st.workID, map[string]any{"visibility": "public"}, nil)
		if status != http.StatusOK {
			return fmt.Errorf("重新公开 HTTP %d %s", status, apiErr(pub))
		}
		if ok, err := bookmarkContains(other, st.workID); err != nil || !ok {
			return fmt.Errorf("重新公开后收藏丢失：%v", err)
		}
		// 撤回新版本，收藏仍在。
		owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+st.workID+"/versions/"+st.v4+"/withdraw", map[string]any{"reason": "smoke 收藏回归撤回"})
		if ok, err := bookmarkContains(other, st.workID); err != nil || !ok {
			return fmt.Errorf("撤回版本后收藏丢失：%v", err)
		}
		return nil
	})

	// ---------- 8. 类型自动识别 ----------
	typeFixture := func(name, title string, files map[string][]byte, wantKind, wantSubtype string) error {
		status, created, _, err := owner.json(http.MethodPost, "/api/works", map[string]any{"title": title}, nil)
		if err != nil || status != http.StatusCreated {
			return fmt.Errorf("创建 %s 作品 HTTP %d %v", name, status, err)
		}
		workID := str(created, "id")
		if workID == "" {
			return fmt.Errorf("创建 %s 作品缺少 id", name)
		}
		st.works = append(st.works, workID)
		status, ver, err := owner.createVersionArtifact(workID, "1.0.0", name+".zip", zipFiles(files), nil)
		if err != nil || status != http.StatusCreated {
			return fmt.Errorf("%s 创建版本 HTTP %d %v %s", name, status, err, truncate(string(mustJSON(ver))))
		}
		version := m(ver, "version")
		kind := str(ver, "kind")
		if kind == "" {
			kind = str(version, "kind")
		}
		subtype := str(ver, "docSubtype")
		if subtype == "" {
			subtype = str(version, "docSubtype")
		}
		if kind != wantKind {
			return fmt.Errorf("%s 期望 kind=%s，实际 %q（响应：%s）", name, wantKind, kind, truncate(string(mustJSON(ver))))
		}
		if wantSubtype != "" && subtype != wantSubtype {
			return fmt.Errorf("%s 期望 docSubtype=%s，实际 %q", name, wantSubtype, subtype)
		}
		if str(ver, "kindConfidence") == "" {
			return fmt.Errorf("%s 缺少 kindConfidence", name)
		}
		return nil
	}
	check("类型识别：多文档无主文件 → doc/collection", func() error {
		return typeFixture("doc-collection", "Smoke 文档集 "+randomURL(3), map[string][]byte{
			"docs/guide/01-introduction.md": []byte("# 简介\n\n无主文件多文档。\n"),
			"docs/guide/02-install.md":      []byte("# 安装\n\n按步骤安装。\n"),
			"docs/reference/api.md":         []byte("# API\n\n接口说明。\n"),
		}, "doc", "collection")
	})
	check("类型识别：根 index.html → site", func() error {
		return typeFixture("site-root", "Smoke 网页 "+randomURL(3), map[string][]byte{
			"index.html":       []byte("<!doctype html><html><head><meta charset=\"utf-8\"><title>站点</title></head><body><h1>站点</h1></body></html>"),
			"assets/style.css": []byte("body{font-family:system-ui}\n"),
		}, "site", "")
	})
	check("类型识别：混合包 → bundle", func() error {
		var bin []byte
		for i := 0; i < 256; i++ {
			bin = append(bin, byte(i))
		}
		return typeFixture("mixed-bundle", "Smoke 混合包 "+randomURL(3), map[string][]byte{
			"bin/convert.sh":  []byte("#!/usr/bin/env bash\necho convert\n"),
			"data/sample.bin": bin,
			"config/app.toml": []byte("[app]\nmode=\"offline\"\n"),
		}, "bundle", "")
	})

	// ---------- 9. 法务 ----------
	check("LICENSE 自动发现（MIT）", func() error {
		status, created, _, err := owner.json(http.MethodPost, "/api/works", map[string]any{"title": "Smoke MIT 协议 " + randomURL(3)}, nil)
		if err != nil || status != http.StatusCreated {
			return fmt.Errorf("创建作品 HTTP %d %v", status, err)
		}
		workID := str(created, "id")
		st.works = append(st.works, workID)
		status, ver, err := owner.createVersionArtifact(workID, "1.0.0", "mit.zip", mitLicenseZip(), nil)
		if err != nil || status != http.StatusCreated {
			return fmt.Errorf("创建 MIT 版本 HTTP %d %v", status, err)
		}
		v := m(ver, "version")
		if id := str(v, "license", "id"); id != "MIT" {
			return fmt.Errorf("license.id 期望 MIT，实际 %q（响应：%s）", id, truncate(string(mustJSON(v))))
		}
		if src := str(v, "licenseSource"); src == "" || src == "unspecified" {
			return fmt.Errorf("licenseSource=%q", src)
		}
		if !versionHasFile(v, "LICENSE") {
			return fmt.Errorf("版本文件清单缺少原始 LICENSE")
		}
		return nil
	})
	check("自定义 LICENSE → kind=custom（不冒充 SPDX）", func() error {
		status, created, _, err := owner.json(http.MethodPost, "/api/works", map[string]any{"title": "Smoke 自定义协议 " + randomURL(3)}, nil)
		if err != nil || status != http.StatusCreated {
			return fmt.Errorf("创建作品 HTTP %d %v", status, err)
		}
		workID := str(created, "id")
		st.works = append(st.works, workID)
		customZip := zipFiles(map[string][]byte{
			"LICENSE":  []byte("Smoke Internal License v1.0\n\nCopyright (c) 2026 Smoke QA\n\n1. 仅限内部测试使用。\n2. 不得对外分发。\n3. 本许可不属于 OSI/SPDX 标准协议。\n"),
			"guide.md": []byte("# 自定义协议夹具\n\n无法匹配 SPDX。\n"),
		})
		status, ver, err := owner.createVersionArtifact(workID, "1.0.0", "custom-license.zip", customZip, nil)
		if err != nil || status != http.StatusCreated {
			return fmt.Errorf("创建自定义协议版本 HTTP %d %v", status, err)
		}
		v := m(ver, "version")
		if kind := str(v, "license", "kind"); kind != "custom" {
			return fmt.Errorf("license.kind 期望 custom，实际 %q（%s）", kind, truncate(string(mustJSON(v))))
		}
		if !versionHasFile(v, "LICENSE") {
			return fmt.Errorf("自定义协议版本缺少原始 LICENSE")
		}
		return nil
	})
	check("协议冲突：清单 MIT vs LICENSE Apache-2.0 → 手选优先且原文保留", func() error {
		status, created, _, err := owner.json(http.MethodPost, "/api/works", map[string]any{"title": "Smoke 协议冲突 " + randomURL(3)}, nil)
		if err != nil || status != http.StatusCreated {
			return fmt.Errorf("创建作品 HTTP %d %v", status, err)
		}
		workID := str(created, "id")
		st.works = append(st.works, workID)
		status, ver, err := owner.createVersionArtifact(workID, "1.0.0", "conflict.zip", licenseConflictZip(), nil)
		if err != nil || status != http.StatusCreated {
			return fmt.Errorf("创建冲突版本 HTTP %d %v", status, err)
		}
		v := m(ver, "version")
		vid := str(v, "id")
		if dig(v, "licenseConflict") != true {
			return fmt.Errorf("licenseConflict 期望 true：%s", truncate(string(mustJSON(v))))
		}
		if !versionHasFile(v, "LICENSE") {
			return fmt.Errorf("冲突版本缺少原始 LICENSE 文件")
		}
		// 作者手动选择 MIT：以用户选择为准。
		status, patched, _, _ := owner.json(http.MethodPatch, "/api/works/"+workID+"/versions/"+vid, map[string]any{
			"license": map[string]any{"kind": "spdx", "id": "MIT"},
		}, nil)
		if status != http.StatusOK {
			return fmt.Errorf("手动确认协议 HTTP %d %s", status, apiErr(patched))
		}
		if src := str(patched, "version", "licenseSource"); src != "user" {
			return fmt.Errorf("手动选择后 licenseSource 期望 user，实际 %q", src)
		}
		// 发布私有版本，确认不阻断且保留选择。
		status, pub, _, _ := owner.json(http.MethodPost, "/api/works/"+workID+"/versions/"+vid+"/publish", map[string]any{}, nil)
		if status != http.StatusOK {
			return fmt.Errorf("发布冲突版本 HTTP %d %s", status, apiErr(pub))
		}
		if id := str(pub, "version", "license", "id"); id != "MIT" {
			return fmt.Errorf("发布后 license.id=%q，期望 MIT", id)
		}
		return nil
	})

	// ---------- 10. 分片上传 ----------
	check("分片上传（2 片，续传状态，complete）→ 创建版本", func() error {
		status, created, _, err := owner.json(http.MethodPost, "/api/works", map[string]any{"title": "Smoke 分片上传 " + randomURL(3)}, nil)
		if err != nil || status != http.StatusCreated {
			return fmt.Errorf("创建作品 HTTP %d %v", status, err)
		}
		workID := str(created, "id")
		st.works = append(st.works, workID)
		// 分片上传要求包 > partSize（5MiB），同时单文件 ≤5MiB、包 ≤10MiB：
		// 用 3 个 2MiB 的不可压缩二进制文件组成 ZIP（约 6MiB，2 个分片）。
		files := map[string][]byte{}
		for i := 0; i < 3; i++ {
			blob := make([]byte, 2<<20)
			_, _ = rand.Read(blob)
			files[fmt.Sprintf("data/part-%d.bin", i+1)] = blob
		}
		data := zipFiles(files)
		partSize := 5 << 20
		status, up, _, err := owner.json(http.MethodPost, "/api/transfers/uploads", map[string]any{
			"filename": "big.html", "size": len(data), "sha256": shaPrefixed(data),
			"mode": "multipart", "partSize": partSize,
		}, nil)
		if err != nil || (status != http.StatusCreated && status != http.StatusOK) {
			return fmt.Errorf("创建分片上传 HTTP %d %s %v", status, apiErr(up), err)
		}
		uploadID := str(up, "uploadId")
		if uploadID == "" {
			return fmt.Errorf("分片上传缺少 uploadId")
		}
		if mode := str(up, "mode"); mode != "" && mode != "multipart" {
			return fmt.Errorf("上传 mode=%q，期望 multipart", mode)
		}
		if count := int(numOrZero(up, "partCount")); count != 0 && count != 2 {
			return fmt.Errorf("partCount=%d，期望 2", count)
		}
		parts := splitParts(data, partSize)
		// 先只传第 1 片，complete 必须 409 upload_incomplete 并给 missingParts。
		if code, _, body, err := owner.request(http.MethodPut, "/api/transfers/uploads/"+uploadID+"/parts/1",
			parts[0], "application/octet-stream", map[string]string{"X-Part-Sha256": shaHex(parts[0])}); err != nil || code != http.StatusOK {
			return fmt.Errorf("上传第 1 片 HTTP %d %v %s", code, err, truncate(string(body)))
		}
		status, incomplete, _, _ := owner.json(http.MethodPost, "/api/transfers/uploads/"+uploadID+"/complete", map[string]any{
			"sha256": shaPrefixed(data), "size": len(data),
		}, nil)
		if status != http.StatusConflict || str(incomplete, "error", "code") != "upload_incomplete" {
			return fmt.Errorf("缺片 complete 期望 409 upload_incomplete，实际 %d %+v", status, incomplete)
		}
		if missing := list(incomplete, "error", "details", "missingParts"); len(missing) == 0 {
			return fmt.Errorf("缺片 409 缺少 details.missingParts")
		}
		// 补传剩余分片后 complete 成功。
		for i := 1; i < len(parts); i++ {
			if code, _, body, err := owner.request(http.MethodPut, "/api/transfers/uploads/"+uploadID+"/parts/"+fmt.Sprint(i+1),
				parts[i], "application/octet-stream", map[string]string{"X-Part-Sha256": shaHex(parts[i])}); err != nil || code != http.StatusOK {
				return fmt.Errorf("上传第 %d 片 HTTP %d %v %s", i+1, code, err, truncate(string(body)))
			}
		}
		status, stOut, _, _ := owner.json(http.MethodGet, "/api/transfers/uploads/"+uploadID, nil, nil)
		if status != http.StatusOK {
			return fmt.Errorf("上传状态 HTTP %d", status)
		}
		if got := len(list(stOut, "receivedParts")); got != len(parts) {
			return fmt.Errorf("receivedParts=%d，期望 %d", got, len(parts))
		}
		status, complete, _, _ := owner.json(http.MethodPost, "/api/transfers/uploads/"+uploadID+"/complete", map[string]any{
			"sha256": shaPrefixed(data), "size": len(data),
		}, nil)
		if status != http.StatusOK {
			return fmt.Errorf("complete HTTP %d %s", status, apiErr(complete))
		}
		status, ver, err := owner.createVersionFromUpload(workID, "1.0.0", uploadID, nil)
		if err != nil || status != http.StatusCreated {
			return fmt.Errorf("分片上传创建版本 HTTP %d %v", status, err)
		}
		if str(ver, "version", "status") != "ready" {
			return fmt.Errorf("版本期望 ready，实际 %q", str(ver, "version", "status"))
		}
		return nil
	})

	// ---------- 11. 确定性 tarball 与下载摘要 ----------
	check("确定性 tarball：同文件两个版本 dist.sha256 一致", func() error {
		status, created, _, err := owner.json(http.MethodPost, "/api/works", map[string]any{"title": "Smoke 确定性 " + randomURL(3)}, nil)
		if err != nil || status != http.StatusCreated {
			return fmt.Errorf("创建作品 HTTP %d %v", status, err)
		}
		workID := str(created, "id")
		st.works = append(st.works, workID)
		same := htmlDoc("确定性 tarball")
		upload1, err := owner.createSingleUpload("same.html", same)
		if err != nil {
			return err
		}
		status, ver1, err := owner.createVersionFromUpload(workID, "1.0.0", upload1, nil)
		if err != nil || status != http.StatusCreated {
			return fmt.Errorf("创建版本 1 HTTP %d %v", status, err)
		}
		upload2, err := owner.createSingleUpload("same.html", same)
		if err != nil {
			return err
		}
		status, ver2, err := owner.createVersionFromUpload(workID, "1.1.0", upload2, nil)
		if err != nil || status != http.StatusCreated {
			return fmt.Errorf("创建版本 2 HTTP %d %v", status, err)
		}
		d1 := str(ver1, "version", "dist", "sha256")
		d2 := str(ver2, "version", "dist", "sha256")
		if d1 == "" || d2 == "" {
			return fmt.Errorf("版本缺少 dist.sha256（%q/%q）", d1, d2)
		}
		if d1 != d2 {
			return fmt.Errorf("同文件两次生成 tarball 摘要不一致：%s vs %s", d1, d2)
		}
		return nil
	})
	check("下载票据返回确定性 tarball，sha256=dist_sha256", func() error {
		if st.v3 == "" {
			return fmt.Errorf("前置版本 ID 为空（v1.2.0 创建失败）")
		}
		status, ticket, _, _ := anon.json(http.MethodPost, "/api/works/"+st.workID+"/versions/"+st.v3+"/download-ticket", map[string]any{}, nil)
		if status != http.StatusOK {
			return fmt.Errorf("下载票据 HTTP %d %s", status, apiErr(ticket))
		}
		ticketSHA := str(ticket, "sha256")
		ticketURL := str(ticket, "url")
		if ticketSHA == "" || ticketURL == "" {
			return fmt.Errorf("下载票据缺少 sha256/url")
		}
		versionSHA := ""
		if _, detail, _, _ := owner.json(http.MethodGet, "/api/works/"+st.workID+"?version=1.2.0", nil, nil); detail != nil {
			versionSHA = str(detail, "version", "dist", "sha256")
		}
		if versionSHA == "" {
			return fmt.Errorf("版本详情缺少 dist.sha256")
		}
		if ticketSHA != versionSHA {
			return fmt.Errorf("票据 sha256=%q 与 dist.sha256=%q 不一致", ticketSHA, versionSHA)
		}
		code, header, data, err := anon.fetch(ticketURL)
		if err != nil || code != http.StatusOK || len(data) == 0 {
			return fmt.Errorf("tarball 下载 HTTP %d len=%d %v", code, len(data), err)
		}
		if got := shaPrefixed(data); got != versionSHA {
			return fmt.Errorf("tarball 字节 sha256=%q，期望 %q", got, versionSHA)
		}
		if ct := header.Get("Content-Type"); !strings.Contains(ct, "gzip") && !strings.Contains(ct, "octet-stream") {
			return fmt.Errorf("tarball Content-Type=%q", ct)
		}
		disp := header.Get("Content-Disposition")
		if !strings.Contains(disp, ".tgz") {
			return fmt.Errorf("tarball 文件名应含 .tgz，实际 %q", disp)
		}
		return nil
	})

	// ---------- 12. 只读 Registry ----------
	check("Registry .well-known / catalog / packument / manifest / dist", func() error {
		status, well, _, err := anon.json(http.MethodGet, "/api/registry/.well-known", nil, nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("well-known HTTP %d %v", status, err)
		}
		if str(well, "protocol") == "" && str(well, "registry") == "" {
			return fmt.Errorf("well-known 缺少 protocol/registry")
		}
		status, catalog, _, _ := anon.json(http.MethodGet, "/api/registry/catalog?limit=50", nil, nil)
		if status != http.StatusOK {
			return fmt.Errorf("catalog HTTP %d", status)
		}
		if list(catalog, "items") == nil && list(catalog, "packages") == nil {
			return fmt.Errorf("catalog 响应缺少 items/packages：%s", truncate(string(mustJSON(catalog))))
		}
		ownerSeg := strings.TrimPrefix(strings.SplitN(st.pkg, "/", 2)[0], "@")
		regBase := "/api/registry/packages/" + ownerSeg + "/" + st.slug
		status, pack, header, _ := anon.json(http.MethodGet, regBase, nil, nil)
		if status != http.StatusOK {
			return fmt.Errorf("packument HTTP %d %s", status, apiErr(pack))
		}
		if tag := distTag(pack, "latest"); tag != "1.2.0" {
			return fmt.Errorf("packument dist-tags.latest=%q，期望 1.2.0", tag)
		}
		if header.Get("ETag") == "" {
			return fmt.Errorf("packument 缺少 ETag")
		}
		status, manifest, manifestHeader, _ := anon.json(http.MethodGet, regBase+"/1.2.0", nil, nil)
		if status != http.StatusOK {
			return fmt.Errorf("manifest HTTP %d %s", status, apiErr(manifest))
		}
		distSHA := str(manifest, "dist", "sha256")
		if distSHA == "" {
			return fmt.Errorf("manifest 缺少 dist.sha256")
		}
		if manifestHeader.Get("ETag") == "" {
			return fmt.Errorf("manifest 缺少 ETag")
		}
		code, _, data, err := anon.fetch(baseURL + regBase + "/1.2.0/dist")
		if err != nil || code != http.StatusOK || len(data) == 0 {
			return fmt.Errorf("Registry dist HTTP %d len=%d %v", code, len(data), err)
		}
		if got := shaPrefixed(data); got != distSHA {
			return fmt.Errorf("Registry dist sha256=%q，期望 %q", got, distSHA)
		}
		return nil
	})
	check("Registry/包解析 private → 404（不泄露存在性）", func() error {
		status, created, _, err := owner.json(http.MethodPost, "/api/works", map[string]any{"title": "Smoke 私有包 " + randomURL(3)}, nil)
		if err != nil || status != http.StatusCreated {
			return fmt.Errorf("创建私有作品 HTTP %d %v", status, err)
		}
		st.private = str(created, "id")
		st.works = append(st.works, st.private)
		uploadID, err := owner.createSingleUpload("private.html", htmlDoc("私有包"))
		if err != nil {
			return err
		}
		status, ver, err := owner.createVersionFromUpload(st.private, "1.0.0", uploadID, nil)
		if err != nil || status != http.StatusCreated {
			return fmt.Errorf("创建私有版本 HTTP %d %v", status, err)
		}
		vid := str(ver, "version", "id")
		owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+st.private+"/versions/"+vid+"/publish", map[string]any{})
		status, _, _, _ = anon.json(http.MethodGet, "/api/packages/"+strings.TrimPrefix(st.pkg, "@"), nil, nil)
		_ = status
		// 用私有作品自己的 packageName 解析。
		status, detail, _, _ := owner.json(http.MethodGet, "/api/works/"+st.private, nil, nil)
		if status != http.StatusOK {
			return fmt.Errorf("私有作品详情 HTTP %d", status)
		}
		privatePkg := str(workCard(detail), "packageName")
		if privatePkg == "" {
			return fmt.Errorf("私有作品缺少 packageName")
		}
		status, _, _, _ = anon.json(http.MethodGet, "/api/packages/"+strings.TrimPrefix(privatePkg, "@"), nil, nil)
		if status != http.StatusNotFound {
			return fmt.Errorf("私有包解析期望 404，实际 %d", status)
		}
		status, _, _, _ = anon.json(http.MethodGet, "/api/registry/packages/"+strings.TrimPrefix(privatePkg, "@"), nil, nil)
		if status != http.StatusNotFound {
			return fmt.Errorf("私有包 Registry 期望 404，实际 %d", status)
		}
		return nil
	})

	// ---------- 13. 治理：下架/申诉/恢复/审计 ----------
	check("后台总览默认不含首次公开审批", func() error {
		status, out, _, err := admin.json(http.MethodGet, "/api/admin/overview", nil, nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("overview HTTP %d %v", status, err)
		}
		counts := m(out, "counts")
		if counts == nil {
			counts = out
		}
		if v, ok := counts["pendingApprovals"]; ok {
			if f, isNum := v.(float64); !isNum || f != 0 {
				return fmt.Errorf("默认 auto 实例不应有待审批：%v", v)
			}
		}
		return nil
	})
	check("管理员直接下架 → 410/404 + 固定版工作级错误 + owner 边界", func() error {
		if st.v3 == "" {
			return fmt.Errorf("前置版本 ID 为空（v1.2.0 创建失败）")
		}
		status, out, _, err := admin.json(http.MethodPost, "/api/admin/works/"+st.workID+"/takedown", map[string]any{
			"category": "other", "internalReason": "smoke 下架测试理由（不少于十个字）",
		}, nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("下架 HTTP %d %s %v", status, apiErr(out), err)
		}
		actionID := str(out, "actionId")
		if actionID == "" {
			return fmt.Errorf("下架缺少 actionId")
		}
		status, _, _, _ = anon.json(http.MethodGet, "/api/works/"+st.workID, nil, nil)
		if status != http.StatusGone && status != http.StatusNotFound {
			return fmt.Errorf("下架后公开详情期望 410/404，实际 %d", status)
		}
		var fixed map[string]any
		status, fixed, _, _ = anon.json(http.MethodGet, "/api/works/"+st.workID+"?version=1.2.0", nil, nil)
		fixedCode := str(fixed, "error", "code")
		if (status != http.StatusGone && status != http.StatusNotFound) || (fixedCode != "work_taken_down" && fixedCode != "version_not_found") {
			return fmt.Errorf("下架后公开固定版期望 410/404 且工作级 work_taken_down（或版本级 version_not_found），实际 %d/%s", status, fixedCode)
		}
		// owner 可读文件清单，但不签发下载/预览票据。
		status, files, _, _ := owner.json(http.MethodGet, "/api/works/"+st.workID+"/versions/"+st.v3+"/files", nil, nil)
		if status != http.StatusOK {
			return fmt.Errorf("owner 文件清单期望 200，实际 %d %s", status, apiErr(files))
		}
		status, _, _, _ = owner.json(http.MethodPost, "/api/works/"+st.workID+"/versions/"+st.v3+"/download-ticket", map[string]any{}, nil)
		if status >= 200 && status < 300 {
			return fmt.Errorf("下架后 owner 仍可签发下载票据（不应签发）")
		}
		status, moderation, _, _ := owner.json(http.MethodGet, "/api/works/"+st.workID+"/moderation", nil, nil)
		if status != http.StatusOK || str(moderation, "state") != "taken_down" {
			return fmt.Errorf("owner 下架状态 HTTP %d state=%q", status, str(moderation, "state"))
		}
		return nil
	})
	check("owner 申诉 → 管理员受理 → 恢复原状态", func() error {
		status, out, _, err := owner.json(http.MethodPost, "/api/works/"+st.workID+"/appeals", map[string]any{
			"message": "smoke 申诉：作品为测试样例，请复核下架原因并恢复。",
		}, nil)
		if err != nil || (status != http.StatusCreated && status != http.StatusOK) {
			return fmt.Errorf("申诉 HTTP %d %s %v", status, apiErr(out), err)
		}
		appealID := str(out, "id")
		if appealID == "" {
			return fmt.Errorf("申诉缺少 id")
		}
		status, queue, _, _ := admin.json(http.MethodGet, "/api/admin/appeals?status=open", nil, nil)
		if status != http.StatusOK || !containsID(list(queue, "items"), appealID) {
			return fmt.Errorf("申诉队列 HTTP %d 或不含申诉 %s", status, appealID)
		}
		status, decided, _, _ := admin.json(http.MethodPost, "/api/admin/appeals/"+appealID+"/decide", map[string]any{
			"decision": "accepted", "reason": "smoke 复核通过，恢复",
		}, nil)
		if status != http.StatusOK {
			return fmt.Errorf("受理申诉 HTTP %d %s", status, apiErr(decided))
		}
		status, detail, _, _ := anon.json(http.MethodGet, "/api/works/"+st.workID, nil, nil)
		if status != http.StatusOK || str(workCard(detail), "visibility") != "public" {
			return fmt.Errorf("恢复后公开详情 HTTP %d visibility=%q", status, str(workCard(detail), "visibility"))
		}
		return nil
	})
	check("单版隔离 → version_not_found → 恢复", func() error {
		if st.v3 == "" {
			return fmt.Errorf("前置版本 ID 为空（v1.2.0 创建失败）")
		}
		status, out, _, _ := admin.json(http.MethodPost, "/api/admin/works/"+st.workID+"/versions/"+st.v3+"/takedown", map[string]any{
			"category": "other", "internalReason": "smoke 单版隔离测试理由（不少于十个字）",
		}, nil)
		if status != http.StatusOK {
			return fmt.Errorf("单版隔离 HTTP %d %s", status, apiErr(out))
		}
		versionActionID := str(out, "actionId")
		status, fixed, _, _ := anon.json(http.MethodGet, "/api/works/"+st.workID+"?version=1.2.0", nil, nil)
		if status != http.StatusNotFound || str(fixed, "error", "code") != "version_not_found" {
			return fmt.Errorf("隔离版公开读取期望 404 version_not_found，实际 %d/%s", status, str(fixed, "error", "code"))
		}
		status, restored, _, _ := admin.json(http.MethodPost, "/api/admin/works/"+st.workID+"/versions/"+st.v3+"/restore", map[string]any{
			"actionId": versionActionID, "internalReason": "smoke 复核恢复（版本）",
		}, nil)
		if status != http.StatusOK {
			return fmt.Errorf("恢复隔离版 HTTP %d %s", status, apiErr(restored))
		}
		status, _, _, _ = anon.json(http.MethodGet, "/api/works/"+st.workID+"?version=1.2.0", nil, nil)
		if status != http.StatusOK {
			return fmt.Errorf("恢复后固定版 HTTP %d", status)
		}
		return nil
	})
	check("治理审计可查（下架/恢复）", func() error {
		status, out, _, _ := admin.json(http.MethodGet, "/api/audit?q=takedown&limit=50", nil, nil)
		if status != http.StatusOK {
			return fmt.Errorf("审计 HTTP %d", status)
		}
		found := false
		for _, it := range list(out, "items") {
			item, _ := it.(map[string]any)
			if str(item, "targetId") == st.workID && str(item, "result") == "success" {
				found = true
			}
		}
		if !found {
			return fmt.Errorf("审计中缺少作品 %s 的成功治理解记录", st.workID)
		}
		return nil
	})
	check("归档后删除作品仍允许（写矩阵例外）", func() error {
		status, created, _, err := owner.json(http.MethodPost, "/api/works", map[string]any{"title": "Smoke 归档删除 " + randomURL(3)}, nil)
		if err != nil || status != http.StatusCreated {
			return fmt.Errorf("创建作品 HTTP %d %v", status, err)
		}
		workID := str(created, "id")
		st.archive = workID
		st.works = append(st.works, workID)
		uploadID, err := owner.createSingleUpload("index.html", htmlDoc("归档删除样例"))
		if err != nil {
			return err
		}
		status, ver, err := owner.createVersionFromUpload(workID, "1.0.0", uploadID, nil)
		if err != nil || status != http.StatusCreated {
			return fmt.Errorf("创建版本 HTTP %d %v", status, err)
		}
		owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/versions/"+str(ver, "version", "id")+"/publish", map[string]any{})
		owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"})
		owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/archive", map[string]any{})
		status, del, _, _ := owner.json(http.MethodDelete, "/api/works/"+workID, nil, nil)
		if status != http.StatusOK {
			return fmt.Errorf("归档后删除 HTTP %d %s", status, apiErr(del))
		}
		st.archive = ""
		return nil
	})

	// ---------- 14. 权限 / MCP scope / 审计 ----------
	check("权限拒绝：成员访问管理接口 403 且审计 denied", func() error {
		status, out, _, _ := owner.json(http.MethodGet, "/api/audit", nil, nil)
		if status != http.StatusForbidden {
			return fmt.Errorf("成员访问审计期望 403，实际 %d %s", status, apiErr(out))
		}
		status, out, _, _ = owner.json(http.MethodPost, "/api/admin/works/"+st.workID+"/takedown", map[string]any{
			"category": "other", "internalReason": "越权尝试（smoke）",
		}, nil)
		if status != http.StatusForbidden {
			return fmt.Errorf("成员下架期望 403，实际 %d %s", status, apiErr(out))
		}
		status, audit, _, _ := admin.json(http.MethodGet, "/api/audit?q=takedown&limit=100", nil, nil)
		if status != http.StatusOK {
			return fmt.Errorf("审计 HTTP %d", status)
		}
		for _, it := range list(audit, "items") {
			item, _ := it.(map[string]any)
			if str(item, "targetId") == st.workID && str(item, "result") == "denied" {
				return nil
			}
		}
		return fmt.Errorf("审计中缺少 denied 记录")
	})
	check("MCP 无权工具返回 isError 业务拒绝", func() error {
		status, _, out, err := mcpOwner.roundTrip("tools/call", map[string]any{"name": "yaji_get_admin_overview", "arguments": map[string]any{}})
		if err != nil {
			return err
		}
		if status != http.StatusOK {
			return fmt.Errorf("角色拒绝应为 MCP isError（HTTP 200），实际 %d %s", status, apiErr(out))
		}
		body := truncate(string(mustJSON(out)))
		if !strings.Contains(body, "forbidden") && !strings.Contains(body, "该工具需要管理员角色") {
			return fmt.Errorf("缺少 forbidden 业务错误：%s", body)
		}
		return nil
	})

	// ---------- 15. 事件与统计 ----------
	check("公开统计只返回聚合 views；owner 不计浏览；匿名浏览 30 分钟去重", func() error {
		ownerStats, err := getStats(owner, st.workID)
		if err != nil {
			return err
		}
		ownerViewsBefore, _ := num(ownerStats, "views")

		// owner 浏览不计入。
		surface := map[string]string{
			"X-Yaji-Surface": "web",
			"Origin":         baseURL,
			"Referer":        baseURL + "/works/" + st.workID,
		}
		status, _, _, _ := owner.json(http.MethodGet, "/api/works/"+st.workID, nil, surface)
		if status != http.StatusOK {
			return fmt.Errorf("owner 详情 HTTP %d", status)
		}
		ownerStats, err = getStats(owner, st.workID)
		if err != nil {
			return err
		}
		if ownerViewsAfter, _ := num(ownerStats, "views"); ownerViewsAfter != ownerViewsBefore {
			return fmt.Errorf("owner 浏览被计数：%v → %v", ownerViewsBefore, ownerViewsAfter)
		}

		// 匿名公开 stats：views 是公开聚合值（docs/api-contract.md §10.2），但不得携带访客明细。
		status, publicStats, _, _ := anon.json(http.MethodGet, "/api/works/"+st.workID+"/stats", nil, nil)
		if status != http.StatusOK {
			return fmt.Errorf("公开 stats HTTP %d %s", status, apiErr(publicStats))
		}
		publicStatsView := publicStats
		if nested := m(publicStats, "stats"); nested != nil {
			publicStatsView = nested
		}
		publicViews, ok := num(publicStatsView, "views")
		if !ok {
			return fmt.Errorf("公开 stats.views 应为公开聚合数值，实际 %v", publicStatsView["views"])
		}
		if publicViews != ownerViewsBefore {
			return fmt.Errorf("公开 views 与 owner 聚合不一致：%v vs %v", publicViews, ownerViewsBefore)
		}
		for _, forbidden := range []string{"viewers", "visitors", "visitorIds", "viewerIds", "ip", "ips"} {
			if _, ok := publicStatsView[forbidden]; ok {
				return fmt.Errorf("公开 stats 不得返回访客明细字段 %q", forbidden)
			}
		}

		// 同一访客 30 分钟内两次浏览只计 1 次。
		status, _, _, _ = anon.json(http.MethodGet, "/api/works/"+st.workID, nil, surface)
		if status != http.StatusOK {
			return fmt.Errorf("匿名详情 HTTP %d", status)
		}
		afterFirst, err := getStats(owner, st.workID)
		if err != nil {
			return err
		}
		firstViews, _ := num(afterFirst, "views")
		status, _, _, _ = anon.json(http.MethodGet, "/api/works/"+st.workID, nil, surface)
		if status != http.StatusOK {
			return fmt.Errorf("匿名详情第二次 HTTP %d", status)
		}
		afterSecond, err := getStats(owner, st.workID)
		if err != nil {
			return err
		}
		secondViews, _ := num(afterSecond, "views")
		if secondViews != firstViews {
			return fmt.Errorf("30 分钟内重复浏览被重复计数：%v → %v", firstViews, secondViews)
		}
		return nil
	})
	check("安装事件去重（同日同一访客两次下载只计 1）", func() error {
		if st.v2 == "" {
			return fmt.Errorf("前置版本 ID 为空（v1.1.0 创建失败）")
		}
		before, err := getStats(owner, st.workID)
		if err != nil {
			return err
		}
		installBefore, _ := num(before, "installs")
		// 用尚未下载过的 v1.1.0 验证“首次 +1、同日重复不加”。
		for i := 0; i < 2; i++ {
			status, ticket, _, _ := anon.json(http.MethodPost, "/api/works/"+st.workID+"/versions/"+st.v2+"/download-ticket", map[string]any{}, nil)
			if status != http.StatusOK {
				return fmt.Errorf("下载票据 HTTP %d %s", status, apiErr(ticket))
			}
			code, _, data, err := anon.fetch(str(ticket, "url"))
			if err != nil || code != http.StatusOK || len(data) == 0 {
				return fmt.Errorf("下载 HTTP %d %v", code, err)
			}
		}
		after, err := getStats(owner, st.workID)
		if err != nil {
			return err
		}
		installAfter, _ := num(after, "installs")
		if installAfter != installBefore+1 {
			return fmt.Errorf("两次下载安装计数期望 +1，实际 %v → %v", installBefore, installAfter)
		}
		return nil
	})

	// ---------- 16. 管理员 MCP 治理工具 ----------
	check("P3 运营统计契约：账户/作品/CSV/健康摘要", func() error {
		status, acct, header, err := owner.json(http.MethodGet, "/api/me/analytics?range=7d", nil, nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("账户统计 HTTP %d %v %s", status, err, apiErr(acct))
		}
		if cc := header.Get("Cache-" + "Control"); cc != "private, no-store" {
			return fmt.Errorf("账户统计 Cache-%s=%q", "Control", cc)
		}
		if tz, _ := acct["timezone"].(string); tz != "UTC" {
			return fmt.Errorf("账户统计 timezone=%v", acct["timezone"])
		}
		if series, _ := acct["series"].([]any); len(series) != 7 {
			return fmt.Errorf("账户统计 series 期望 7 行，实际 %d", len(series))
		}
		status, workStats, _, err := owner.json(http.MethodGet, "/api/works/"+st.workID+"/analytics?range=7d", nil, nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("作品统计 HTTP %d %v %s", status, err, apiErr(workStats))
		}
		if recent, _ := workStats["recent"].([]any); len(recent) != 30 {
			return fmt.Errorf("作品统计 recent 期望 30 行，实际 %d", len(recent))
		}
		if _, ok := workStats["referrers"]; !ok {
			return fmt.Errorf("作品统计缺少 referrers")
		}
		status, _, body, err := owner.request(http.MethodGet, "/api/works/"+st.workID+"/analytics/export.csv?range=7d", nil, "", nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("作品 CSV HTTP %d %v", status, err)
		}
		if !strings.HasPrefix(string(body), "work_id,work_title,day,views,viewers,previews,installs") {
			return fmt.Errorf("作品 CSV 表头不符: %q", truncate(string(body)))
		}
		if status, health, _, err := owner.json(http.MethodGet, "/healthz", nil, nil); err != nil || status != http.StatusOK {
			return fmt.Errorf("healthz HTTP %d %v", status, err)
		} else if analytics, _ := health["analytics"].(map[string]any); analytics == nil || analytics["enabled"] != true {
			return fmt.Errorf("healthz 缺少 analytics.enabled=true: %v", health["analytics"])
		}
		return nil
	})
	check("管理员 OAuth + MCP 治理工具（overview/appeals/audit）", func() error {
		tok, err := oauthAccessToken(admin, redirectURI, "yaji:read yaji:admin", baseURL+"/mcp")
		if err != nil {
			return err
		}
		adminMCP := newMCP(tok)
		status, _, out, err := adminMCP.roundTrip("initialize", map[string]any{"protocolVersion": "2026-07-28", "clientInfo": map[string]any{"name": "yaji-smoke-admin"}})
		if err != nil || status != http.StatusOK || out["result"] == nil {
			return fmt.Errorf("admin initialize HTTP %d %v", status, err)
		}
		for _, name := range []string{"yaji_get_admin_overview", "yaji_list_appeals", "yaji_search_audit"} {
			var args map[string]any
			if name == "yaji_search_audit" {
				args = map[string]any{"q": "takedown", "limit": 20}
			} else {
				args = map[string]any{}
			}
			obj, err := adminMCP.mustTool(name, args)
			if err != nil {
				return fmt.Errorf("%s: %v", name, err)
			}
			if list(obj, "nextSteps") == nil {
				return fmt.Errorf("%s 缺少 nextSteps", name)
			}
			if mcpObject(obj) == nil {
				return fmt.Errorf("%s 缺少 object", name)
			}
		}
		return nil
	})
	check("保护最后一名应急管理员", func() error {
		adminID := str(admin.user, "id")
		if adminID == "" {
			return fmt.Errorf("admin 用户 ID 缺失")
		}
		status, out, _, _ := admin.json(http.MethodPost, "/api/admin/members/"+adminID+"/disable", map[string]any{"reason": "smoke 最后管理员保护"}, nil)
		if status != http.StatusConflict {
			return fmt.Errorf("停用最后管理员期望 409，实际 %d %s", status, apiErr(out))
		}
		return nil
	})
	_ = previewURL
	return nil
}

// ---------- 辅助 ----------

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func findCard(items []any, workID string) (found, archived bool) {
	for _, it := range items {
		card, _ := it.(map[string]any)
		if str(card, "id") == workID {
			return true, dig(card, "archived") == true
		}
	}
	return false, false
}

func containsID(items []any, id string) bool {
	for _, it := range items {
		item, _ := it.(map[string]any)
		if str(item, "id") == id || str(item, "work", "id") == id {
			return true
		}
	}
	return false
}

func bookmarkContains(c *client, workID string) (bool, error) {
	status, out, _, err := c.json(http.MethodGet, "/api/me/bookmarks", nil, nil)
	if err != nil {
		return false, err
	}
	if status != http.StatusOK {
		return false, fmt.Errorf("收藏列表 HTTP %d %s", status, apiErr(out))
	}
	return containsID(list(out, "items"), workID), nil
}

func getStats(c *client, workID string) (map[string]any, error) {
	status, out, _, err := c.json(http.MethodGet, "/api/works/"+workID+"/stats", nil, nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("stats HTTP %d %s", status, apiErr(out))
	}
	if s := m(out, "stats"); s != nil {
		return s, nil
	}
	return out, nil
}

func distTag(pack map[string]any, name string) string {
	if v := str(pack, "dist-tags", name); v != "" {
		return normVer(v)
	}
	if v := str(pack, "distTags", name); v != "" {
		return normVer(v)
	}
	if v := str(pack, "versions", "dist-tags", name); v != "" {
		return normVer(v)
	}
	return ""
}

func versionHasFile(v map[string]any, name string) bool {
	files, _ := dig(v, "files").([]any)
	for _, f := range files {
		item, _ := f.(map[string]any)
		if str(item, "path") == name {
			return true
		}
	}
	return false
}

func numOrZero(v any, path ...string) float64 {
	f, _ := num(v, path...)
	return f
}

func splitParts(data []byte, partSize int) [][]byte {
	var parts [][]byte
	for len(data) > partSize {
		parts = append(parts, data[:partSize])
		data = data[partSize:]
	}
	if len(data) > 0 {
		parts = append(parts, data)
	}
	return parts
}

// cleanupSmoke 删除本次创建的作品（P1 允许所有者删除），并停用临时账号。
// Fork 作品归属 mingjing（other），需用其会话删除。
// 安全约束（P1-06）：绝不幂等停用共享 seed 账号（admin/linjian/mingjing）；
// 任一步失败返回错误，由 main 计入 FAIL/非零。
func cleanupSmoke(st *smokeState, owner, other, admin *client) error {
	if keepData {
		fmt.Println("INFO 保留 smoke 测试数据（-keep）")
		return nil
	}
	var errs []string
	for _, id := range st.works {
		if id == "" {
			continue
		}
		c := owner
		if id == st.fork {
			c = other
		}
		// 解档后删除；失败记录并最终非零。
		if status, _, _, err := c.json(http.MethodPost, "/api/works/"+id+"/unarchive", map[string]any{}, nil); err != nil || (status != http.StatusOK && status != http.StatusNotFound) {
			errs = append(errs, fmt.Sprintf("unarchive %s HTTP %d %v", id, status, err))
		}
		if status, _, _, err := c.json(http.MethodDelete, "/api/works/"+id, nil, nil); err != nil || (status != http.StatusOK && status != http.StatusNotFound) {
			errs = append(errs, fmt.Sprintf("delete %s HTTP %d %v", id, status, err))
		}
	}
	uid := str(owner.user, "id")
	username := str(owner.user, "username")
	seedAdminID := str(admin.user, "id")
	if uid != "" {
		// 只清理本次随机创建的 smoke-* 临时账号；不触碰共享 seed 账号。
		if username == "" || !strings.HasPrefix(username, "smoke-") ||
			(seedAdminID != "" && uid == seedAdminID) ||
			username == "admin" || username == "linjian" || username == "mingjing" {
			fmt.Printf("INFO 跳过停用非 smoke 临时账号 uid=%s username=%s（不得停用共享 seed admin）\n", uid, username)
		} else {
			if admin.user == nil {
				if err := admin.login("admin", devPass); err != nil {
					errs = append(errs, "admin 登录失败，无法清理临时账号: "+err.Error())
				}
			}
			if admin.csrf != "" {
				if status, _, _, err := admin.json(http.MethodPost, "/api/admin/members/"+uid+"/disable",
					map[string]any{"reason": "smoke 测试账号清理"}, nil); err != nil || status != http.StatusOK {
					errs = append(errs, fmt.Sprintf("disable 临时账号 HTTP %d %v", status, err))
				}
			}
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	fmt.Println("INFO 清理：smoke 作品已删除、临时账号已停用（审计记录保留，可用 -keep 保留现场）")
	return nil
}
