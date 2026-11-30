// yaji-smoke 对运行中的雅集实例走 HTTP + MCP 全链路，逐项输出 PASS/FAIL。
// MCP 使用确定性 OAuth 公共客户端 + PKCE 流程获取 Bearer；不使用长期令牌。
//
// 依赖：已运行 yajid，并已执行 yaji-seed（需要 mingjing/admin 两个样例账号）。
// 环境变量：YAJI_SMOKE_BASE_URL、YAJI_PREVIEW_BASE_URL、YAJI_DEV_PASSWORD。
package main

import (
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
	"strings"
	"time"
)

var (
	baseURL    string
	previewURL string
	devPass    string
	passed     int
	failed     int
	keepData   bool
)

func main() {
	flag.BoolVar(&keepData, "keep", false, "保留 smoke 产生的临时用户与作品（默认尽力清理）")
	flag.Parse()
	baseURL = strings.TrimRight(env("YAJI_SMOKE_BASE_URL", "http://127.0.0.1:8088"), "/")
	previewURL = strings.TrimRight(env("YAJI_PREVIEW_BASE_URL", "http://localhost:8089"), "/")
	devPass = env("YAJI_DEV_PASSWORD", "yaji-dev-only")
	if err := run(); err != nil {
		fmt.Printf("\nFAIL 致命错误: %v\n", err)
		failed++
	}
	fmt.Printf("\n结果：PASS %d / FAIL %d\n", passed, failed)
	if failed > 0 {
		os.Exit(1)
	}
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

// ---------- HTTP 客户端 ----------

type client struct {
	base string
	hc   *http.Client
	csrf string
	user map[string]any
}

func newClient(base string) *client {
	jar, _ := cookiejar.New(nil)
	return &client{base: base, hc: &http.Client{Jar: jar, Timeout: 30 * time.Second,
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
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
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

func apiErr(m map[string]any) string {
	if e, ok := m["error"].(map[string]any); ok {
		return fmt.Sprintf("%v: %v", e["code"], e["message"])
	}
	b, _ := json.Marshal(m)
	return truncate(string(b))
}

func truncate(s string) string {
	if len(s) > 300 {
		return s[:300] + "…"
	}
	return s
}

// ---------- OAuth PKCE ----------

func randomURL(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

var stateTokenRe = regexp.MustCompile(`name="state_token" value="([^"]+)"`)

func oauthAccessToken(c *client, redirectURI string) (string, error) {
	status, out, _, err := c.json(http.MethodPost, "/oauth/register", map[string]any{
		"client_name": "yaji-smoke", "redirect_uris": []string{redirectURI},
		"token_endpoint_auth_method": "none",
		"scope":                      "yaji:read yaji:social yaji:feedback yaji:publish yaji:admin",
	}, nil)
	if err != nil {
		return "", err
	}
	if status != http.StatusCreated {
		return "", fmt.Errorf("动态注册失败：HTTP %d %s", status, apiErr(out))
	}
	clientID, _ := out["client_id"].(string)
	verifier := randomURL(32)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	state := randomURL(16)
	authURL := "/oauth/authorize?" + url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirectURI},
		"state": {state}, "code_challenge": {challenge}, "code_challenge_method": {"S256"},
		"scope": {"yaji:read yaji:social yaji:feedback yaji:publish yaji:admin"},
	}.Encode()
	status, _, body, err := c.request(http.MethodGet, authURL, nil, "", nil)
	if err != nil || status != http.StatusOK {
		return "", fmt.Errorf("授权页加载失败：HTTP %d %v", status, err)
	}
	m := stateTokenRe.FindSubmatch(body)
	if m == nil {
		return "", fmt.Errorf("授权页缺少 state_token")
	}
	form := url.Values{
		"state_token": {string(m[1])}, "decision": {"approve"},
	}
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
		return "", fmt.Errorf("回调缺少 code：%s", truncate(header.Get("Location")))
	}
	tokenForm := url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirectURI},
		"client_id": {clientID}, "code_verifier": {verifier},
	}
	status, _, body, err = c.request(http.MethodPost, "/oauth/token", []byte(tokenForm.Encode()), "application/x-www-form-urlencoded", nil)
	if err != nil {
		return "", err
	}
	var tok map[string]any
	if err := json.Unmarshal(body, &tok); err != nil {
		return "", fmt.Errorf("token 响应不是 JSON：%s", truncate(string(body)))
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("token 交换失败：HTTP %d %s", status, apiErr(tok))
	}
	access, _ := tok["access_token"].(string)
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

func (m *mcpClient) roundTrip(method string, params any) (int, http.Header, map[string]any, error) {
	m.id++
	payload := map[string]any{"jsonrpc": "2.0", "id": m.id, "method": method}
	if params != nil {
		payload["params"] = params
	}
	body, _ := json.Marshal(payload)
	req, _ := http.NewRequest(http.MethodPost, m.base+"/mcp", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if m.token != "" {
		req.Header.Set("Authorization", "Bearer "+m.token)
	}
	resp, err := m.hc.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	var out map[string]any
	if len(data) > 0 {
		_ = json.Unmarshal(data, &out)
	}
	return resp.StatusCode, resp.Header, out, nil
}

func (m *mcpClient) tool(name string, args map[string]any, idem string) (map[string]any, bool, error) {
	params := map[string]any{"name": name, "arguments": args}
	if idem != "" {
		params["_meta"] = map[string]any{"idempotency_key": idem}
	}
	status, _, out, err := m.roundTrip("tools/call", params)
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

// ---------- 主流程 ----------

type smokeState struct {
	workID      string
	version1    string
	version2    string
	feedbackID  string
	reportID    string
	approvalID  string
	forkWorkID  string
	previewURL  string
	downloadURL string
}

func run() error {
	st := &smokeState{}
	owner := newClient(baseURL)
	admin := newClient(baseURL)
	other := newClient(baseURL)
	anon := newClient(baseURL)
	unique := fmt.Sprintf("smoke-%d-%s", time.Now().Unix(), randomURL(4))
	smokePassword := "smoke-" + randomURL(9)
	htmlV1 := []byte("<!doctype html><html><head><meta charset=\"utf-8\"><title>Smoke v1</title></head><body><h1>Smoke 工件 v1</h1></body></html>")
	htmlV2 := []byte("<!doctype html><html><head><meta charset=\"utf-8\"><title>Smoke v2</title></head><body><h1>Smoke 工件 v2</h1><p>修复版</p></body></html>")

	check("实例会话可读", func() error {
		status, out, _, err := anon.json(http.MethodGet, "/api/auth/session", nil, nil)
		if err != nil {
			return err
		}
		if status != http.StatusOK {
			return fmt.Errorf("HTTP %d", status)
		}
		inst, _ := out["instance"].(map[string]any)
		if inst == nil || inst["id"] == "" {
			return fmt.Errorf("缺少 instance")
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
	defer cleanupSmoke(st, owner, admin)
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
		tok, err := oauthAccessToken(owner, redirectURI)
		if err != nil {
			return err
		}
		ownerToken = tok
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
			return fmt.Errorf("initialized 期望 202，实际 %d %v", status, err)
		}
		status, _, out, err = mcpOwner.roundTrip("tools/list", nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("tools/list HTTP %d %v", status, err)
		}
		res, _ := out["result"].(map[string]any)
		tools, _ := res["tools"].([]any)
		names := map[string]bool{}
		for _, t := range tools {
			if tm, ok := t.(map[string]any); ok {
				names[fmt.Sprint(tm["name"])] = true
			}
		}
		for _, want := range []string{"yaji_whoami", "yaji_create_work", "yaji_create_download_ticket", "yaji_create_upload", "yaji_create_version", "yaji_publish_version", "yaji_withdraw_version", "yaji_search_audit", "yaji_approve_action", "yaji_import_git_version", "yaji_list_feedback_todo", "yaji_get_approval", "yaji_admin_withdraw_version", "yaji_record_version_evidence"} {
			if !names[want] {
				return fmt.Errorf("tools/list 缺少 %s", want)
			}
		}
		if names["yaji_create_preview_ticket"] {
			return fmt.Errorf("MCP 不应暴露会返回预览凭据的工具")
		}
		return nil
	})
	check("MCP whoami 与 HTTP 身份一致", func() error {
		obj, isErr, err := mcpOwner.tool("yaji_whoami", map[string]any{}, "")
		if err != nil || isErr {
			return fmt.Errorf("%v %v", err, obj)
		}
		object, _ := obj["object"].(map[string]any)
		u, _ := object["user"].(map[string]any)
		if u["username"] != unique {
			return fmt.Errorf("whoami 用户不符：%v", u["username"])
		}
		return nil
	})

	// 幂等创建作品
	idemKey := "smoke-create-" + randomURL(6)
	body := map[string]any{"title": "Smoke 作品 " + unique[6:], "kind": "site", "summary": "端到端冒烟测试作品"}
	check("幂等：同 key 同体重放、不同体 409", func() error {
		status, first, header, err := owner.json(http.MethodPost, "/api/works", body, map[string]string{"Idempotency-Key": idemKey})
		if err != nil || status != http.StatusCreated {
			return fmt.Errorf("首次 HTTP %d %s %v", status, apiErr(first), err)
		}
		firstID, _ := first["id"].(string)
		if firstID == "" {
			return fmt.Errorf("首次缺少 work id")
		}
		st.workID = firstID
		status, replay, header2, err := owner.json(http.MethodPost, "/api/works", body, map[string]string{"Idempotency-Key": idemKey})
		if err != nil || status != http.StatusCreated {
			return fmt.Errorf("重放 HTTP %d %v", status, err)
		}
		replayID, _ := replay["id"].(string)
		if replayID != firstID || header2.Get("Idempotent-Replayed") != "true" {
			return fmt.Errorf("重放未返回首次结果（id=%s replay=%s header=%s）", firstID, replayID, header2.Get("Idempotent-Replayed"))
		}
		_ = header
		diff := map[string]any{"title": "Smoke 作品 DIFFERENT", "kind": "site", "summary": "不同体"}
		status, conflict, _, _ := owner.json(http.MethodPost, "/api/works", diff, map[string]string{"Idempotency-Key": idemKey})
		if status != http.StatusConflict {
			return fmt.Errorf("不同体期望 409，实际 %d %s", status, apiErr(conflict))
		}
		return nil
	})
	if st.workID == "" {
		return nil
	}

	sum := sha256.Sum256(htmlV1)
	shaV1 := "sha256:" + hex.EncodeToString(sum[:])
	check("MCP create_upload + HTTP PUT 原始字节", func() error {
		obj, isErr, err := mcpOwner.tool("yaji_create_upload", map[string]any{
			"filename": "index.html", "size": len(htmlV1), "sha256": shaV1,
		}, "smoke-upload-"+randomURL(6))
		if err != nil || isErr {
			return fmt.Errorf("%v %v", err, obj)
		}
		object, _ := obj["object"].(map[string]any)
		uploadID, _ := object["uploadId"].(string)
		uploadURL, _ := object["url"].(string)
		if uploadID == "" || uploadURL == "" {
			return fmt.Errorf("缺少 uploadId/url")
		}
		raw := newClient(baseURL)
		status, _, resp, err := raw.request(http.MethodPut, uploadURL, htmlV1, "application/octet-stream", map[string]string{"Authorization": "Bearer " + mcpOwner.token})
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("PUT HTTP %d %v %s", status, err, truncate(string(resp)))
		}
		// 用一个临时变量把 uploadId 传给下一步：直接放进 map。
		st.version1 = uploadID // 暂存 uploadId，下一步覆盖为 versionId
		return nil
	})
	check("MCP create_version（ready，不自动发布）", func() error {
		obj, isErr, err := mcpOwner.tool("yaji_create_version", map[string]any{
			"workId": st.workID, "semver": "v1.0.0", "notes": "v1 冒烟", "uploadId": st.version1,
		}, "smoke-version-"+randomURL(6))
		if err != nil || isErr {
			return fmt.Errorf("%v %v", err, obj)
		}
		version, _ := obj["object"].(map[string]any)
		v, _ := version["version"].(map[string]any)
		if v["status"] != "ready" {
			return fmt.Errorf("期望 ready，实际 %v", v["status"])
		}
		id, _ := v["id"].(string)
		st.version1 = id
		digest, _ := v["digest"].(string)
		if !strings.HasPrefix(digest, "sha256:") {
			return fmt.Errorf("digest 格式错误：%s", digest)
		}
		return nil
	})
	check("MCP publish_version v1", func() error {
		obj, isErr, err := mcpOwner.tool("yaji_publish_version", map[string]any{"workId": st.workID, "versionId": st.version1}, "")
		if err != nil || isErr {
			return fmt.Errorf("%v %v", err, obj)
		}
		object, _ := obj["object"].(map[string]any)
		v, _ := object["version"].(map[string]any)
		if v["status"] != "published" {
			return fmt.Errorf("期望 published，实际 %v", v["status"])
		}
		return nil
	})
	check("首次公开：202 审批 + 管理员批准 + 一次性消费", func() error {
		status, out, _, err := owner.json(http.MethodPatch, "/api/works/"+st.workID, map[string]any{"visibility": "public"}, nil)
		if err != nil {
			return err
		}
		if status != http.StatusAccepted {
			return fmt.Errorf("首次公开期望 202，实际 %d %s", status, apiErr(out))
		}
		st.approvalID, _ = out["approvalId"].(string)
		if st.approvalID == "" {
			return fmt.Errorf("缺少 approvalId")
		}
		approvalObj, approvalErr, err := mcpOwner.tool("yaji_get_approval", map[string]any{"approvalId": st.approvalID}, "")
		if err != nil || approvalErr {
			return fmt.Errorf("MCP 查询审批失败：%v %v", err, approvalObj)
		}
		approvalBody, _ := approvalObj["object"].(map[string]any)
		if approvalBody["status"] != "pending" {
			return fmt.Errorf("MCP 审批状态期望 pending，实际 %v", approvalBody["status"])
		}
		status, approve, _, err := admin.json(http.MethodPost, "/api/approvals/"+st.approvalID+"/approve", map[string]any{"reason": "smoke 首次公开审批"}, nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("批准 HTTP %d %s %v", status, apiErr(approve), err)
		}
		status, detail, _, _ := anon.json(http.MethodGet, "/api/works/"+st.workID, nil, nil)
		if status != http.StatusOK {
			return fmt.Errorf("公开后匿名读取 HTTP %d", status)
		}
		work, _ := detail["work"].(map[string]any)
		if work["visibility"] != "public" {
			return fmt.Errorf("审批后未公开：%v", work["visibility"])
		}
		status, second, _, _ := admin.json(http.MethodPost, "/api/approvals/"+st.approvalID+"/approve", map[string]any{"reason": "重复批准"}, nil)
		if status != http.StatusConflict {
			return fmt.Errorf("重复批准期望 409，实际 %d %s", status, apiErr(second))
		}
		status, _, _, _ = owner.json(http.MethodPatch, "/api/works/"+st.workID, map[string]any{"allowFork": true}, nil)
		if status != http.StatusOK {
			return fmt.Errorf("公开后设置 allowFork 期望 200，实际 %d", status)
		}
		return nil
	})
	check("发现流与固定版语义（非法 version 404 不回退）", func() error {
		status, list, _, err := anon.json(http.MethodGet, "/api/works?q="+url.QueryEscape("Smoke 作品"), nil, nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("列表 HTTP %d %v", status, err)
		}
		items, _ := list["items"].([]any)
		found := false
		for _, it := range items {
			if m, ok := it.(map[string]any); ok && m["id"] == st.workID {
				found = true
			}
		}
		if !found {
			return fmt.Errorf("公开作品未出现在发现流")
		}
		status, detail, _, _ := anon.json(http.MethodGet, "/api/works/"+st.workID+"?version=v1.0.0", nil, nil)
		if status != http.StatusOK {
			return fmt.Errorf("固定版 HTTP %d", status)
		}
		version, _ := detail["version"].(map[string]any)
		if !strings.HasPrefix(fmt.Sprint(version["digest"]), "sha256:") || version["packageSha256"] == nil {
			return fmt.Errorf("固定版缺少摘要")
		}
		status, bad, _, _ := anon.json(http.MethodGet, "/api/works/"+st.workID+"?version=v9.9.9", nil, nil)
		if status != http.StatusNotFound {
			return fmt.Errorf("不存在版本期望 404，实际 %d", status)
		}
		if e, _ := bad["error"].(map[string]any); e["code"] != "version_not_found" {
			return fmt.Errorf("错误码期望 version_not_found，实际 %v", e["code"])
		}
		return nil
	})
	check("提交 quality 反馈（mingjing）", func() error {
		status, out, _, err := other.json(http.MethodPost, "/api/works/"+st.workID+"/feedback", map[string]any{
			"versionId": st.version1, "kind": "quality", "title": "冒烟反馈",
			"expected": "标题显示 v1", "actual": "期望修复", "environment": "smoke",
		}, nil)
		if err != nil || status != http.StatusCreated {
			return fmt.Errorf("HTTP %d %s %v", status, apiErr(out), err)
		}
		fb, _ := out["feedback"].(map[string]any)
		st.feedbackID, _ = fb["id"].(string)
		if st.feedbackID == "" {
			return fmt.Errorf("缺少 feedback id")
		}
		return nil
	})
	check("维护者待办包含反馈", func() error {
		status, out, _, err := owner.json(http.MethodGet, "/api/me/feedback/todo", nil, nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("HTTP %d %v", status, err)
		}
		items, _ := out["items"].([]any)
		for _, it := range items {
			if m, ok := it.(map[string]any); ok && m["id"] == st.feedbackID {
				return nil
			}
		}
		return fmt.Errorf("待办中缺少反馈")
	})
	check("MCP 维护者待办可接手", func() error {
		obj, isErr, err := mcpOwner.tool("yaji_list_feedback_todo", map[string]any{}, "")
		if err != nil || isErr {
			return fmt.Errorf("%v %v", err, obj)
		}
		object, _ := obj["object"].(map[string]any)
		items, _ := object["items"].([]any)
		for _, it := range items {
			if m, ok := it.(map[string]any); ok && m["id"] == st.feedbackID {
				return nil
			}
		}
		return fmt.Errorf("MCP 待办中缺少反馈")
	})
	check("multipart 创建 v1.1.0（与 uploadId 共用校验）", func() error {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("semver", "v1.1.0")
		_ = mw.WriteField("notes", "v1.1 修复版")
		fw, _ := mw.CreateFormFile("artifact", "index.html")
		_, _ = fw.Write(htmlV2)
		_ = mw.Close()
		status, header, data, err := owner.request(http.MethodPost, "/api/works/"+st.workID+"/versions", buf.Bytes(), mw.FormDataContentType(), nil)
		if err != nil {
			return err
		}
		if status != http.StatusCreated {
			return fmt.Errorf("HTTP %d %s（header=%v）", status, truncate(string(data)), header)
		}
		var out map[string]any
		_ = json.Unmarshal(data, &out)
		version, _ := out["version"].(map[string]any)
		st.version2, _ = version["id"].(string)
		if st.version2 == "" {
			return fmt.Errorf("缺少 version id")
		}
		return nil
	})
	check("发布 v1.1.0 后旧固定版仍可取", func() error {
		status, out, _, err := owner.json(http.MethodPost, "/api/works/"+st.workID+"/versions/"+st.version2+"/publish", map[string]any{}, nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("HTTP %d %s %v", status, apiErr(out), err)
		}
		status, _, _, _ = anon.json(http.MethodGet, "/api/works/"+st.workID+"?version=v1.0.0", nil, nil)
		if status != http.StatusOK {
			return fmt.Errorf("旧版 v1.0.0 HTTP %d", status)
		}
		return nil
	})
	check("MCP 记录版本验证结果", func() error {
		obj, isErr, err := mcpOwner.tool("yaji_record_version_evidence", map[string]any{
			"workId": st.workID, "versionId": st.version2, "harness": "yaji-smoke",
			"harnessVersion": "0.1.0", "environment": "docker/local", "task": "fixed version preview smoke",
			"outcome": "passed", "method": "automated",
		}, "")
		if err != nil || isErr {
			return fmt.Errorf("%v %v", err, obj)
		}
		obj, isErr, err = mcpOwner.tool("yaji_get_version", map[string]any{"workId": st.workID, "versionId": st.version2}, "")
		if err != nil || isErr {
			return fmt.Errorf("读取证据失败：%v %v", err, obj)
		}
		object, _ := obj["object"].(map[string]any)
		version, _ := object["version"].(map[string]any)
		evidence, _ := version["evidence"].([]any)
		if len(evidence) == 0 {
			return fmt.Errorf("版本详情缺少验证证据")
		}
		first, _ := evidence[0].(map[string]any)
		if first["outcome"] != "passed" || first["harness"] != "yaji-smoke" {
			return fmt.Errorf("证据内容不符：%v", first)
		}
		return nil
	})
	check("反馈 tracking → resolved 并关联更晚修复版", func() error {
		status, out, _, err := owner.json(http.MethodPost, "/api/feedback/"+st.feedbackID+"/track", map[string]any{}, nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("track HTTP %d %s %v", status, apiErr(out), err)
		}
		status, out, _, err = owner.json(http.MethodPost, "/api/feedback/"+st.feedbackID+"/resolve", map[string]any{
			"explanation": "v1.1.0 已修复，请升级后验证", "fixedVersionId": st.version2,
		}, nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("resolve HTTP %d %s %v", status, apiErr(out), err)
		}
		fb, _ := out["feedback"].(map[string]any)
		if fb["status"] != "resolved" {
			return fmt.Errorf("期望 resolved，实际 %v", fb["status"])
		}
		return nil
	})
	check("提交者查询解决说明（不含内部理由）", func() error {
		status, out, _, err := other.json(http.MethodGet, "/api/feedback/"+st.feedbackID, nil, nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("HTTP %d %v", status, err)
		}
		if out["status"] != "resolved" {
			return fmt.Errorf("状态不符：%v", out["status"])
		}
		res, _ := out["resolution"].(map[string]any)
		if res == nil || res["fixedVersion"] == nil {
			return fmt.Errorf("缺少修复版信息")
		}
		if out["internalReason"] != nil {
			return fmt.Errorf("提交者不应看到内部理由")
		}
		return nil
	})
	check("举报提交与管理员处置（内部理由不公开、不自动撤回）", func() error {
		status, out, _, err := other.json(http.MethodPost, "/api/works/"+st.workID+"/feedback", map[string]any{
			"versionId": st.version1, "kind": "report", "title": "冒烟举报",
			"actual": "举报说明只用于治理核对", "environment": "smoke",
		}, nil)
		if err != nil || status != http.StatusCreated {
			return fmt.Errorf("提交举报 HTTP %d %s %v", status, apiErr(out), err)
		}
		fb, _ := out["feedback"].(map[string]any)
		st.reportID, _ = fb["id"].(string)
		if st.reportID == "" {
			return fmt.Errorf("缺少 report id")
		}
		status, out, _, err = admin.json(http.MethodGet, "/api/feedback/"+st.reportID, nil, nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("管理员读取举报 HTTP %d %v", status, err)
		}
		if out["internalReason"] != nil {
			return fmt.Errorf("处置前不应有内部理由")
		}
		status, out, _, err = admin.json(http.MethodPost, "/api/feedback/"+st.reportID+"/dismiss", map[string]any{
			"internalReason": "冒烟：治理核对后不撤回内容",
		}, nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("处置举报 HTTP %d %s %v", status, apiErr(out), err)
		}
		fb, _ = out["feedback"].(map[string]any)
		if fb["status"] != "dismissed" {
			return fmt.Errorf("期望 dismissed，实际 %v", fb["status"])
		}
		status, out, _, err = other.json(http.MethodGet, "/api/feedback/"+st.reportID, nil, nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("提交者读取举报 HTTP %d %v", status, err)
		}
		if out["status"] != "dismissed" {
			return fmt.Errorf("提交者状态不符：%v", out["status"])
		}
		if out["internalReason"] != nil {
			return fmt.Errorf("提交者不应看到内部处置理由")
		}
		status, _, _, err = anon.json(http.MethodGet, "/api/works/"+st.workID+"?version=v1.0.0", nil, nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("处置举报不应撤回内容，固定版 HTTP %d %v", status, err)
		}
		return nil
	})
	check("创建预览/下载票据", func() error {
		status, out, _, err := owner.json(http.MethodPost, "/api/works/"+st.workID+"/versions/"+st.version1+"/preview-ticket", map[string]any{}, nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("preview-ticket HTTP %d %s %v", status, apiErr(out), err)
		}
		st.previewURL, _ = out["url"].(string)
		status, out, _, err = owner.json(http.MethodPost, "/api/works/"+st.workID+"/versions/"+st.version1+"/download-ticket", map[string]any{}, nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("download-ticket HTTP %d %s %v", status, apiErr(out), err)
		}
		st.downloadURL, _ = out["url"].(string)
		if st.previewURL == "" || st.downloadURL == "" {
			return fmt.Errorf("缺少票据 URL")
		}
		status, header, body, err := anon.request(http.MethodGet, st.previewURL, nil, "", nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("预览访问 HTTP %d %v", status, err)
		}
		if !strings.Contains(header.Get("Content-Security-Policy"), "sandbox allow-scripts") {
			return fmt.Errorf("预览缺少 CSP sandbox")
		}
		if header.Get("Cache-Control") != "no-store" {
			return fmt.Errorf("预览缺少 no-store")
		}
		_ = body
		return nil
	})
	check("Fork v1.1.0 为独立私有作品", func() error {
		status, out, _, err := other.json(http.MethodPost, "/api/works/"+st.workID+"/versions/"+st.version2+"/fork", map[string]any{}, nil)
		if err != nil || status != http.StatusCreated {
			return fmt.Errorf("Fork HTTP %d %s %v", status, apiErr(out), err)
		}
		work, _ := out["work"].(map[string]any)
		st.forkWorkID, _ = work["id"].(string)
		if work["visibility"] != "private" {
			return fmt.Errorf("Fork 期望 private，实际 %v", work["visibility"])
		}
		if work["forkedFrom"] == nil {
			return fmt.Errorf("Fork 缺少来源声明")
		}
		status, _, _, _ = anon.json(http.MethodGet, "/api/works/"+st.forkWorkID, nil, nil)
		if status != http.StatusNotFound {
			return fmt.Errorf("匿名读取私有 Fork 期望 404，实际 %d", status)
		}
		status, _, _, _ = other.json(http.MethodGet, "/api/works/"+st.forkWorkID, nil, nil)
		if status != http.StatusOK {
			return fmt.Errorf("所有者读取私有 Fork 期望 200，实际 %d", status)
		}
		return nil
	})
	check("撤回推荐版 v1.0.0：不回退、旧票据失效、v1.1.0 仍可取", func() error {
		status, out, _, err := owner.json(http.MethodPost, "/api/works/"+st.workID+"/versions/"+st.version1+"/withdraw", map[string]any{"reason": "smoke 撤回测试"}, nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("撤回 HTTP %d %s %v", status, apiErr(out), err)
		}
		status, _, _, _ = anon.request(http.MethodGet, st.previewURL, nil, "", nil)
		if status != http.StatusNotFound {
			return fmt.Errorf("撤回后旧预览票据期望 404，实际 %d", status)
		}
		status, _, _, _ = owner.request(http.MethodGet, st.downloadURL, nil, "", nil)
		if status != http.StatusNotFound {
			return fmt.Errorf("撤回后旧下载票据期望 404，实际 %d", status)
		}
		status, detail, _, _ := owner.json(http.MethodGet, "/api/works/"+st.workID, nil, nil)
		if status != http.StatusOK {
			return fmt.Errorf("作品详情 HTTP %d", status)
		}
		if detail["version"] != nil {
			return fmt.Errorf("推荐版撤回后应置空不回退，实际 %v", detail["version"])
		}
		status, _, _, _ = anon.json(http.MethodGet, "/api/works/"+st.workID+"?version=v1.1.0", nil, nil)
		if status != http.StatusOK {
			return fmt.Errorf("v1.1.0 固定版仍应可取，实际 %d", status)
		}
		status, _, _, _ = anon.json(http.MethodGet, "/api/works/"+st.workID+"?version=v1.0.0", nil, nil)
		if status != http.StatusNotFound {
			return fmt.Errorf("已撤回固定版对匿名期望 404，实际 %d", status)
		}
		return nil
	})
	check("权限拒绝：成员访问管理接口为 403 且审计记 denied", func() error {
		status, out, _, _ := owner.json(http.MethodGet, "/api/audit", nil, nil)
		if status != http.StatusForbidden {
			return fmt.Errorf("成员访问审计期望 403，实际 %d %s", status, apiErr(out))
		}
		status, out, _, _ = owner.json(http.MethodPost, "/api/admin/works/"+st.workID+"/feature", map[string]any{"featured": true, "reason": "越权尝试"}, nil)
		if status != http.StatusForbidden {
			return fmt.Errorf("成员精选期望 403，实际 %d", status)
		}
		status, audit, _, err := admin.json(http.MethodGet, "/api/audit?q=work.feature", nil, nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("管理员审计 HTTP %d %v", status, err)
		}
		items, _ := audit["items"].([]any)
		denied := false
		for _, it := range items {
			if m, ok := it.(map[string]any); ok && m["result"] == "denied" && m["targetId"] == st.workID {
				denied = true
			}
		}
		if !denied {
			return fmt.Errorf("审计中缺少 work.feature denied")
		}
		return nil
	})
	check("MCP scope 不足返回 403 + insufficient_scope", func() error {
		status, header, out, err := mcpOwner.roundTrip("tools/call", map[string]any{"name": "yaji_search_audit", "arguments": map[string]any{"q": "x"}})
		if err != nil {
			return err
		}
		if status != http.StatusForbidden {
			return fmt.Errorf("期望 403，实际 %d %s", status, apiErr(out))
		}
		if !strings.Contains(header.Get("WWW-Authenticate"), "insufficient_scope") {
			return fmt.Errorf("缺少 insufficient_scope")
		}
		return nil
	})
	adminToken := ""
	check("管理员 OAuth + MCP 治理工具", func() error {
		tok, err := oauthAccessToken(admin, redirectURI)
		if err != nil {
			return err
		}
		adminToken = tok
		m := newMCP(adminToken)
		for _, tc := range []struct {
			name string
			args map[string]any
		}{
			{"yaji_list_pending_approvals", map[string]any{}},
			{"yaji_list_reports", map[string]any{}},
			{"yaji_search_audit", map[string]any{"q": "work.feature", "limit": 20}},
		} {
			obj, isErr, err := m.tool(tc.name, tc.args, "")
			if err != nil || isErr {
				return fmt.Errorf("%s 失败：%v %v", tc.name, err, obj)
			}
			if obj["objectId"] == nil && obj["object"] == nil {
				return fmt.Errorf("%s 缺少结构化结果", tc.name)
			}
			if next, _ := obj["nextSteps"].([]any); next == nil {
				return fmt.Errorf("%s 缺少 nextSteps", tc.name)
			}
		}
		return nil
	})
	check("审批成功审计可查（不重复记成功）", func() error {
		status, out, _, err := admin.json(http.MethodGet, "/api/audit?q=approval.approve", nil, nil)
		if err != nil || status != http.StatusOK {
			return fmt.Errorf("HTTP %d %v", status, err)
		}
		items, _ := out["items"].([]any)
		success := 0
		for _, it := range items {
			if m, ok := it.(map[string]any); ok && m["targetId"] == st.approvalID && m["result"] == "success" {
				success++
			}
		}
		if success != 1 {
			return fmt.Errorf("审批成功审计期望 1 条，实际 %d", success)
		}
		return nil
	})
	check("保护最后一名应急管理员", func() error {
		if c, ok := admin.user["id"].(string); ok && c != "" {
			status, out, _, _ := admin.json(http.MethodPost, "/api/admin/members/"+c+"/disable", map[string]any{"reason": "smoke 最后管理员保护"}, nil)
			if status != http.StatusConflict {
				return fmt.Errorf("停用最后管理员期望 409，实际 %d %s", status, apiErr(out))
			}
			return nil
		}
		return fmt.Errorf("admin 用户 ID 缺失")
	})
	return nil
}

// cleanupSmoke 尽力让 smoke 数据不出现在演示流中：撤回已发布版本、把作品转私、停用临时用户。
// API 不提供删除作品/账号能力，因此数据库保留必要审计记录；seed 本身不写任何 smoke 数据。
func cleanupSmoke(st *smokeState, owner, admin *client) {
	if keepData {
		fmt.Println("INFO 保留 smoke 测试数据（-keep）")
		return
	}
	if st.workID != "" {
		for _, vid := range []string{st.version1, st.version2} {
			if vid == "" {
				continue
			}
			_, _, _, _ = owner.json(http.MethodPost, "/api/works/"+st.workID+"/versions/"+vid+"/withdraw",
				map[string]any{"reason": "smoke 清理"}, nil)
		}
		_, _, _, _ = owner.json(http.MethodPatch, "/api/works/"+st.workID, map[string]any{"visibility": "private"}, nil)
	}
	uid, _ := owner.user["id"].(string)
	if uid != "" {
		if admin.user == nil {
			_ = admin.login("admin", devPass)
		}
		if admin.csrf != "" {
			_, _, _, _ = admin.json(http.MethodPost, "/api/admin/members/"+uid+"/disable",
				map[string]any{"reason": "smoke 测试账号清理"}, nil)
		}
	}
	fmt.Println("INFO 清理：smoke 作品已转为私有并撤回已发布版本；临时账号已停用（审计记录保留，可用 -keep 保留现场）")
}
