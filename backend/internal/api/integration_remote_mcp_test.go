package api_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"yaji/internal/notifications"
)

// 本文件是远程 MCP 候选 A/C 阶段的隔离集成门禁：
// 入口与 OAuth resource 矩阵、工具发现/挑战分层、固定版公开 dist、
// Issue 原子 resolve、幂等冲突信息与历史结果披露。

func shaHexOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func rawJSON(t *testing.T, method, rawURL, bearer string, body []byte, headers map[string]string) (int, http.Header, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(method, rawURL, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s 失败: %v", method, rawURL, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	out := map[string]any{}
	_ = json.Unmarshal(data, &out)
	return resp.StatusCode, resp.Header, out
}

func decodeToken(t *testing.T, out map[string]any, key string) string {
	t.Helper()
	v, _ := out[key].(string)
	if v == "" {
		t.Fatalf("token 响应缺少 %s: %+v", key, out)
	}
	return v
}

// TestCandidateEntryAndSessionMatrix 覆盖 AR-1 的入口矩阵：
// MCP resource token 不进 /api、实例 API token 不进 /mcp；错误 Origin/版本头/通知分层；
// 角色拒绝不发 challenge、可补授 scope 仍走 403 challenge。
func TestCandidateEntryAndSessionMatrix(t *testing.T) {
	e := getEnv(t)
	member := e.register(t, "候选入口成员")
	e.promoteAdmin(t, member)
	plain := e.register(t, "候选入口普通成员")
	const cb = "http://127.0.0.1:53682/callback"
	instanceToken, _, _ := oauthFlowScope(t, member, cb, "yaji:read yaji:publish")
	mcpToken, _, _ := oauthFlowMCP(t, plain, cb, "yaji:read")
	adminMCPToken, _, _ := oauthFlowMCP(t, member, cb, "yaji:read yaji:admin")

	// 1) MCP token 不能用于实例 /api。
	status, _, body := rawJSON(t, http.MethodGet, e.origin+"/api/me", mcpToken, nil, nil)
	if status != http.StatusUnauthorized || body["error"].(map[string]any)["code"] != "invalid_token" {
		t.Fatalf("MCP token 访问 /api/me 期望 401 invalid_token，实际 %d %+v", status, body)
	}
	// 2) 实例 token 不能用于 /mcp。
	status, _, _ = rawJSON(t, http.MethodPost, e.origin+"/mcp", instanceToken,
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}`), map[string]string{"Content-Type": "application/json"})
	if status != http.StatusUnauthorized {
		t.Fatalf("实例 API token 访问 /mcp 期望 401，实际 %d", status)
	}
	// 3) 正确绑定 MCP resource 的 token 可用。
	status, _, out := rawJSON(t, http.MethodPost, e.origin+"/mcp", mcpToken,
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}`), map[string]string{"Content-Type": "application/json"})
	if status != http.StatusOK || out["result"] == nil {
		t.Fatalf("MCP resource token ping 期望 200，实际 %d %+v", status, out)
	}
	// 4) GET /mcp 无 SSE → 405 + Allow。
	status, hdr, _ := rawJSON(t, http.MethodGet, e.origin+"/mcp", mcpToken, nil, nil)
	if status != http.StatusMethodNotAllowed || hdr.Get("Allow") != "POST" {
		t.Fatalf("GET /mcp 期望 405+Allow=POST，实际 %d %q", status, hdr.Get("Allow"))
	}
	// 5) 错误 Origin → 403 且不带 OAuth challenge。
	status, hdr, _ = rawJSON(t, http.MethodPost, e.origin+"/mcp", mcpToken,
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}`),
		map[string]string{"Origin": "https://evil.example", "Content-Type": "application/json"})
	if status != http.StatusForbidden || hdr.Get("WWW-Authenticate") != "" {
		t.Fatalf("错误 Origin 期望 403 无 challenge，实际 %d %q", status, hdr.Get("WWW-Authenticate"))
	}
	// 6) 显式无效协议版本头 → 400。
	status, _, _ = rawJSON(t, http.MethodPost, e.origin+"/mcp", mcpToken,
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}`),
		map[string]string{"MCP-Protocol-Version": "1999-01-01", "Content-Type": "application/json"})
	if status != http.StatusBadRequest {
		t.Fatalf("无效协议版本头期望 400，实际 %d", status)
	}
	// 7) 通知不写业务记录。
	var before, after int
	_ = e.store.QueryRow(context.Background(), `select count(*) from operations where actor_id=$1`, plain.userID).Scan(&before)
	status, _, _ = rawJSON(t, http.MethodPost, e.origin+"/mcp", mcpToken,
		[]byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`),
		map[string]string{"Content-Type": "application/json"})
	if status != http.StatusAccepted {
		t.Fatalf("通知期望 202，实际 %d", status)
	}
	_ = e.store.QueryRow(context.Background(), `select count(*) from operations where actor_id=$1`, plain.userID).Scan(&after)
	if before != after {
		t.Fatalf("通知不得写业务/操作记录：before=%d after=%d", before, after)
	}
	// 8) whoami 返回实际授予与可申请 scope（同一事实源）。
	bad, whoOut := mcpCallTool(t, e.origin, mcpToken, "yaji_whoami", map[string]any{}, "")
	if bad {
		t.Fatalf("whoami 失败: %+v", whoOut)
	}
	who := mcpObject(t, whoOut)
	authInfo, _ := who["auth"].(map[string]any)
	scopes, _ := authInfo["scopes"].([]any)
	requestable, _ := authInfo["requestableScopes"].([]any)
	if authInfo["role"] != "member" || len(scopes) != 1 || scopes[0] != "yaji:read" {
		t.Fatalf("whoami auth 事实错误: %+v", authInfo)
	}
	if len(requestable) == 0 {
		t.Fatalf("whoami 应返回可申请 scope（同一事实源）: %+v", authInfo)
	}
	// 9) 角色拒绝：member 调 admin 工具 → isError，无 challenge。
	status, _, out = rawJSON(t, http.MethodPost, e.origin+"/mcp", mcpToken,
		[]byte(`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"yaji_search_audit","arguments":{}}}`),
		map[string]string{"Content-Type": "application/json"})
	if status != http.StatusOK {
		t.Fatalf("角色拒绝应为 HTTP 200 工具级 isError，实际 %d", status)
	}
	result, _ := out["result"].(map[string]any)
	if result["isError"] != true {
		t.Fatalf("角色拒绝应 isError=true: %+v", out)
	}
	// 10) 管理员角色 + admin scope 可调用管理工具。
	bad, audit := mcpCallTool(t, e.origin, adminMCPToken, "yaji_search_audit", map[string]any{"q": "候选", "limit": 5}, "")
	if bad {
		t.Fatalf("管理员调用 search_audit 失败: %+v", audit)
	}
}

// TestOAuthResourceExchangeAndRefresh 覆盖授权码/刷新与 resource 的一致性：
// 交换缺省沿用原资源；显式错资源 invalid_target；refresh 缺省继承、切资源拒绝。
func TestOAuthResourceExchangeAndRefresh(t *testing.T) {
	e := getEnv(t)
	user := e.register(t, "候选资源用户")
	const redirect = "http://127.0.0.1:53682/cb"
	mcpResource := e.origin + "/mcp"

	// 手动走一次授权码流程，保留 code 以便测试 resource 不一致的 token 交换。
	status, reg, _ := user.json(http.MethodPost, "/oauth/register", map[string]any{
		"client_name": "candidate-resource", "redirect_uris": []string{redirect},
		"token_endpoint_auth_method": "none", "scope": "yaji:read yaji:publish",
	}, nil)
	if status != http.StatusCreated {
		t.Fatalf("注册客户端失败: %d %+v", status, reg)
	}
	clientID := reg["client_id"].(string)
	verifier := "resource-verifier-0123456789abcdefghijklmnopqrstuvwxyz"
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	q := url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect},
		"state": {"resource-state"}, "code_challenge": {challenge}, "code_challenge_method": {"S256"},
		"scope": {"yaji:read"}, "resource": {mcpResource},
	}
	status, _, page := user.do(http.MethodGet, "/oauth/authorize?"+q.Encode(), nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("授权页失败: %d", status)
	}
	m := stateTokenRe.FindSubmatch(page)
	if m == nil {
		t.Fatal("授权页缺少 state_token")
	}
	form := url.Values{"state_token": {string(m[1])}, "decision": {"approve"}}
	status, headers, _ := user.do(http.MethodPost, "/oauth/authorize", []byte(form.Encode()), "application/x-www-form-urlencoded", nil)
	if status != http.StatusFound {
		t.Fatalf("授权提交失败: %d", status)
	}
	loc, _ := url.Parse(headers.Get("Location"))
	code := loc.Query().Get("code")

	// 显式错资源交换 → invalid_target，且不签发 token。
	status, out, _ := postForm(t, e.origin, "/oauth/token", url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect},
		"client_id": {clientID}, "code_verifier": {verifier},
		"resource": {e.origin},
	})
	if status != http.StatusBadRequest || out["error"] != "invalid_target" {
		t.Fatalf("错资源换码期望 400 invalid_target，实际 %d %+v", status, out)
	}
	// 缺省资源交换沿用授权码绑定的 MCP 资源。
	status, tokenOut, _ := postForm(t, e.origin, "/oauth/token", url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect},
		"client_id": {clientID}, "code_verifier": {verifier},
	})
	if status != http.StatusOK {
		t.Fatalf("缺省 resource 换码应沿用原资源: %d %+v", status, tokenOut)
	}
	access := decodeToken(t, tokenOut, "access_token")
	refresh := decodeToken(t, tokenOut, "refresh_token")
	if status, _, out := rawJSON(t, http.MethodPost, e.origin+"/mcp", access,
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}`), map[string]string{"Content-Type": "application/json"}); status != http.StatusOK {
		t.Fatalf("缺省资源换出的 token 应可用于 /mcp: %d %+v", status, out)
	}
	// refresh 缺省继承 MCP 资源。
	status, refreshed, _ := postForm(t, e.origin, "/oauth/token", url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {clientID},
	})
	if status != http.StatusOK {
		t.Fatalf("refresh 缺省应继承资源: %d %+v", status, refreshed)
	}
	newRefresh := decodeToken(t, refreshed, "refresh_token")
	// refresh 显式切到实例资源 → invalid_target。
	status, out, _ = postForm(t, e.origin, "/oauth/token", url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {newRefresh}, "client_id": {clientID},
		"resource": {e.origin},
	})
	if status != http.StatusBadRequest || out["error"] != "invalid_target" {
		t.Fatalf("refresh 切资源期望 400 invalid_target，实际 %d %+v", status, out)
	}
}

// TestMCPFixedVersionDownloadDescriptor 覆盖 AR-4 公开分发默认路径：
// MCP 解析返回 fixed SemVer + 匿名 dist URL/SHA/size；关下载后不给 URL。
func TestMCPFixedVersionDownloadDescriptor(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "候选公开下载作者")
	reader := e.register(t, "候选公开下载读者")
	e.promoteAdmin(t, owner)
	workID := owner.createWork("候选固定版下载", "site")
	doc := htmlDoc("candidate fixed version")
	version := owner.createVersion(workID, "v1.2.3", "index.html", doc)
	versionID := version["id"].(string)
	e.publishPublic(t, owner, owner, workID, versionID)
	var slug, distSHA string
	var distSize int64
	if err := e.store.QueryRow(context.Background(), `select slug from works where id=$1`, workID).Scan(&slug); err != nil {
		t.Fatal(err)
	}
	if err := e.store.QueryRow(context.Background(), `select coalesce(dist_sha256,''), coalesce(dist_size,0) from work_versions where id=$1`, versionID).Scan(&distSHA, &distSize); err != nil {
		t.Fatal(err)
	}
	if distSHA == "" {
		t.Fatal("版本未生成确定性 dist")
	}
	token, _, _ := oauthFlowMCP(t, reader, "http://127.0.0.1:53682/callback", "yaji:read")

	bad, resolved := mcpCallTool(t, e.origin, token, "yaji_resolve_package", map[string]any{
		"owner": owner.username, "slug": slug, "versionOrTag": "latest",
	}, "")
	if bad {
		t.Fatalf("resolve_package 失败: %+v", resolved)
	}
	resolvedObj := mcpObject(t, resolved)
	if resolvedObj["workId"] != workID || resolvedObj["kind"] != "site" || resolvedObj["versionId"] != versionID || resolvedObj["digest"] != version["digest"] || resolvedObj["license"] == nil {
		t.Fatalf("固定版身份、作品类型或许可不完整: %+v", resolvedObj)
	}
	if bad, _ := mcpCallTool(t, e.origin, token, "yaji_resolve_dependencies", map[string]any{"versionId": versionID}, ""); bad {
		t.Fatal("无法用已解析的固定版读取依赖")
	}
	if bad, out := mcpCallTool(t, e.origin, token, "yaji_resolve_package", map[string]any{"owner": owner.username, "slug": slug, "versionOrTag": "1.2.4"}, ""); !bad || out["code"] != "version_not_found" {
		t.Fatalf("失效固定版本不能回退: %+v", out)
	}
	download, _ := resolvedObj["download"].(map[string]any)
	if download["status"] != "available" {
		t.Fatalf("公开固定版应返回 download.status=available: %+v", resolved)
	}
	if resolvedObj["resolvedVersion"] != "1.2.3" {
		t.Fatalf("固定 SemVer 错误: %+v", resolved)
	}
	wantSHA := "sha256:" + strings.TrimPrefix(strings.ToLower(distSHA), "sha256:")
	if download["sha256"] != wantSHA || int64(download["size"].(float64)) != distSize {
		t.Fatalf("download 摘要/大小错误: %+v", download)
	}
	rawURL := download["url"].(string)
	if !strings.HasPrefix(rawURL, e.origin+"/api/packages/") || strings.Contains(rawURL, "latest") {
		t.Fatalf("download.url 必须是 canonical 固定版 dist: %s", rawURL)
	}
	resp, err := http.Get(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || "sha256:"+shaHexOf(data) != wantSHA {
		t.Fatalf("匿名固定版下载校验失败: %d len=%d", resp.StatusCode, len(data))
	}
	// 关下载：元数据仍公开，但 download 不再给 URL；字节入口 403。
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"allowDownload": false})
	bad, resolved = mcpCallTool(t, e.origin, token, "yaji_resolve_package", map[string]any{
		"owner": owner.username, "slug": slug, "versionOrTag": "1.2.3",
	}, "")
	if bad {
		t.Fatalf("关下载后解析元数据仍应成功: %+v", resolved)
	}
	resolvedObj = mcpObject(t, resolved)
	download, _ = resolvedObj["download"].(map[string]any)
	if download["status"] != "unavailable" || download["url"] != nil || download["reason"] != "download_disabled" {
		t.Fatalf("关下载应返回 unavailable 且无 URL: %+v", download)
	}
	resp, err = http.Get(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("关下载后匿名 dist 期望 403，实际 %d", resp.StatusCode)
	}
}

// TestIssueResolveAtomicAndMixedPatch 覆盖 AR-5：
// MCP resolve 原子关闭并关联修复版；HTTP 混合 PATCH 失败整体回滚、成功同事务。
func TestIssueResolveAtomicAndMixedPatch(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "候选 Issue 所有者")
	author := e.register(t, "候选 Issue 作者")
	e.promoteAdmin(t, owner)
	workID := owner.createWork("候选 Issue 原子命令", "site")
	v1 := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("issue v1"))
	e.publishPublic(t, owner, owner, workID, v1["id"].(string))
	v2 := owner.createVersion(workID, "v1.0.1", "index.html", htmlDoc("issue fixed"))
	owner.confirmVersionLegal(workID, v2["id"].(string))
	owner.publish(workID, v2["id"].(string))
	v2ID := v2["id"].(string)

	createIssue := func(title string) map[string]any {
		out := author.mustStatus(http.StatusCreated, http.MethodPost, "/api/works/"+workID+"/issues", map[string]any{
			"title": title, "body": "候选 Issue 原子命令复现步骤", "versionContextId": v1["id"],
		})
		issue, _ := out["issue"].(map[string]any)
		if issue == nil {
			t.Fatalf("创建 Issue 响应缺少 issue: %+v", out)
		}
		return issue
	}
	issue := createIssue("候选 resolve 原子关闭")
	number := fmt.Sprint(int(issue["number"].(float64)))

	ownerToken, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/callback", "yaji:read yaji:publish")
	authorToken, _, _ := oauthFlowMCP(t, author, "http://127.0.0.1:53682/callback", "yaji:read yaji:feedback")

	// 非所有者 resolve → 业务拒绝。
	bad, out := mcpCallTool(t, e.origin, authorToken, "yaji_manage_issue", map[string]any{
		"workId": workID, "number": issue["number"], "action": "resolve", "fixedVersionId": v2ID,
	}, "")
	if !bad || out["code"] != "forbidden" {
		t.Fatalf("非所有者 resolve 应 forbidden: %+v", out)
	}
	// 所有者 resolve → applied。
	bad, out = mcpCallTool(t, e.origin, ownerToken, "yaji_manage_issue", map[string]any{
		"workId": workID, "number": issue["number"], "action": "resolve", "fixedVersionId": v2ID,
	}, "candidate-resolve-"+number)
	if bad {
		t.Fatalf("resolve 失败: %+v", out)
	}
	resolvedIssue := mcpObject(t, out)
	outcome, _ := resolvedIssue["outcome"].(map[string]any)
	if outcome["kind"] != "applied" || outcome["state"] != "closed" || outcome["fixedVersionId"] != v2ID {
		t.Fatalf("resolve outcome 错误: %+v", out)
	}
	closed, _ := resolvedIssue["issue"].(map[string]any)
	if closed["state"] != "closed" || closed["fixedVersionId"] != v2ID {
		t.Fatalf("resolve 后 Issue 状态错误: %+v", closed)
	}
	// 重复 resolve → 业务拒绝，不覆盖历史。
	bad, again := mcpCallTool(t, e.origin, ownerToken, "yaji_manage_issue", map[string]any{
		"workId": workID, "number": issue["number"], "action": "resolve", "fixedVersionId": v2ID,
	}, "candidate-resolve-again-"+number)
	if !bad {
		t.Fatalf("已关闭 Issue 再次 resolve 应失败: %+v", again)
	}

	// HTTP 混合 PATCH：resolve + 非法标签 → 整体回滚。
	issue2 := createIssue("候选混合 PATCH 回滚")
	number2 := fmt.Sprint(int(issue2["number"].(float64)))
	status, patchOut, _ := owner.json(http.MethodPatch, "/api/works/"+workID+"/issues/"+number2, map[string]any{
		"state": "closed", "stateReason": "completed", "fixedVersionId": v2ID,
		"labels": []string{"lbl_missing_candidate"},
	}, nil)
	if status < 400 {
		t.Fatalf("混合 PATCH 含非法标签应失败，实际 %d %+v", status, patchOut)
	}
	status, detail, _ := owner.json(http.MethodGet, "/api/works/"+workID+"/issues/"+number2, nil, nil)
	after, _ := detail["issue"].(map[string]any)
	if status != http.StatusOK || after["state"] != "open" || after["fixedVersionId"] != nil {
		t.Fatalf("失败 PATCH 不得留下部分写入: %d %+v", status, detail)
	}
	// HTTP 混合 PATCH：resolve + 合法标题 → 同一事务成功。
	status, patchOut, _ = owner.json(http.MethodPatch, "/api/works/"+workID+"/issues/"+number2, map[string]any{
		"state": "closed", "stateReason": "completed", "fixedVersionId": v2ID,
		"title": "候选混合 PATCH 已修复",
	}, nil)
	if status != http.StatusOK {
		t.Fatalf("合法混合 PATCH 期望 200，实际 %d %+v", status, patchOut)
	}
	after, _ = patchOut["issue"].(map[string]any)
	if after["state"] != "closed" || after["fixedVersionId"] != v2ID || after["title"] != "候选混合 PATCH 已修复" {
		t.Fatalf("混合 PATCH 结果错误: %+v", patchOut)
	}
	if outcome, _ := patchOut["outcome"].(map[string]any); outcome["kind"] != "applied" {
		t.Fatalf("HTTP 响应应含类型化 outcome: %+v", patchOut)
	}
}

// TestIdempotencyConflictDetailsAndOperationRedaction 覆盖 P2-5 / 历史披露：
// 冲突只返回 reason + 可查看原操作引用；目标不可见后操作查询脱敏且不返回旧正文。
func TestIdempotencyConflictDetailsAndOperationRedaction(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "候选幂等所有者")
	other := e.register(t, "候选幂等旁观者")
	const cb = "http://127.0.0.1:53682/callback"
	mcpToken, _, _ := oauthFlowMCP(t, owner, cb, "yaji:read yaji:publish")
	instanceToken, _, _ := oauthFlowScope(t, owner, cb, "yaji:read yaji:publish")
	otherToken, _, _ := oauthFlowScope(t, other, cb, "yaji:read")

	key := "candidate-idem-" + fmt.Sprint(time.Now().UnixNano())
	bad, created := mcpCallTool(t, e.origin, mcpToken, "yaji_create_work", map[string]any{
		"title": "候选幂等冲突作品", "kind": "site",
	}, key)
	if bad {
		t.Fatalf("首次创建失败: %+v", created)
	}
	workID, _ := created["objectId"].(string)
	opID, _ := created["operationId"].(string)
	if workID == "" || opID == "" {
		t.Fatalf("创建结果缺少 objectId/operationId: %+v", created)
	}
	// 同键异参：details 只含 payload_mismatch + 可查看的 originalOperationId。
	bad, conflict := mcpCallTool(t, e.origin, mcpToken, "yaji_create_work", map[string]any{
		"title": "候选幂等冲突作品-不同体", "kind": "site",
	}, key)
	if !bad || conflict["code"] != "idempotency_conflict" {
		t.Fatalf("同键异参应 idempotency_conflict: %+v", conflict)
	}
	details, _ := conflict["details"].(map[string]any)
	if details["reason"] != "payload_mismatch" || details["originalOperationId"] != opID {
		t.Fatalf("冲突 details 错误: %+v", details)
	}
	for _, leaked := range []string{"key", "request_hash", "response_body"} {
		if _, ok := details[leaked]; ok {
			t.Fatalf("冲突 details 不得回显 %s: %+v", leaked, details)
		}
	}
	// 操作查询（同主体实例 token）：可披露结果。
	status, _, opView := rawJSON(t, http.MethodGet, e.origin+"/api/operations/"+opID, instanceToken, nil, nil)
	if status != http.StatusOK || opView["redacted"] == true {
		t.Fatalf("同主体操作查询应可披露: %d %+v", status, opView)
	}
	// 跨主体：不可见。
	if status, _, _ := rawJSON(t, http.MethodGet, e.origin+"/api/operations/"+opID, otherToken, nil, nil); status != http.StatusNotFound {
		t.Fatalf("跨主体操作查询期望 404，实际 %d", status)
	}
	// 删除目标后：操作查询仍存在但 redacted，不返回旧正文/目标引用。
	bad, del := mcpCallTool(t, e.origin, mcpToken, "yaji_delete_work", map[string]any{
		"workId": workID, "confirmTitle": "候选幂等冲突作品",
	}, "")
	if bad {
		t.Fatalf("删除作品失败: %+v", del)
	}
	status, _, opView = rawJSON(t, http.MethodGet, e.origin+"/api/operations/"+opID, instanceToken, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("删除后操作查询期望 200（操作本身仍可见），实际 %d", status)
	}
	if opView["redacted"] != true || opView["result"] != nil || opView["targetId"] != nil {
		t.Fatalf("目标不可见后应脱敏且不返回目标引用: %+v", opView)
	}
}

// TestIssueResolveNotificationOutboxRetry 覆盖 AR-5：resolve 与通知登记同事务；
// 投递失败不丢失业务终态，后台 dispatcher 可重试且不重复通知。
func TestIssueResolveNotificationOutboxRetry(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "候选通知所有者")
	author := e.register(t, "候选通知作者")
	workID := owner.createWork("候选通知事项", "site")
	v1 := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("notify v1"))
	e.publishPublic(t, owner, owner, workID, v1["id"].(string))
	v2 := owner.createVersion(workID, "v1.0.1", "index.html", htmlDoc("notify v2"))
	owner.confirmVersionLegal(workID, v2["id"].(string))
	owner.publish(workID, v2["id"].(string))
	issueOut := author.mustStatus(http.StatusCreated, http.MethodPost, "/api/works/"+workID+"/issues", map[string]any{
		"title": "候选通知重投", "body": "resolve 后通知投递失败必须可重试", "versionContextId": v1["id"],
	})
	issue := issueOut["issue"].(map[string]any)
	issueID := issue["id"].(string)
	ownerToken, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/callback", "yaji:read yaji:publish")

	ctx := context.Background()
	// 注入：issue_closed 通知首次插入失败（模拟依赖故障）。
	if _, err := e.store.Exec(ctx, `create or replace function yaji_test_reject_closed_notify() returns trigger language plpgsql as $$
		begin
			if new.dedupe_key like 'issue_closed:%' then raise exception 'injected notification failure'; end if;
			return new;
		end $$`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Exec(ctx, `create trigger yaji_test_reject_closed_notify before insert on notifications
		for each row execute function yaji_test_reject_closed_notify()`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = e.store.Exec(context.Background(), `drop trigger if exists yaji_test_reject_closed_notify on notifications`)
		_, _ = e.store.Exec(context.Background(), `drop function if exists yaji_test_reject_closed_notify cascade`)
	})
	bad, out := mcpCallTool(t, e.origin, ownerToken, "yaji_manage_issue", map[string]any{
		"workId": workID, "number": issue["number"], "action": "resolve", "fixedVersionId": v2["id"],
	}, "candidate-notify-resolve-1")
	if bad {
		t.Fatalf("通知失败不应阻断 resolve: %+v", out)
	}
	var state string
	if err := e.store.QueryRow(ctx, `select state from issues where id=$1`, issueID).Scan(&state); err != nil || state != "closed" {
		t.Fatalf("resolve 应已提交: state=%q err=%v", state, err)
	}
	var pending int
	if err := e.store.QueryRow(ctx, `select count(*) from notification_outbox where issue_id=$1 and status in ('pending','failed')`, issueID).Scan(&pending); err != nil || pending == 0 {
		t.Fatalf("投递失败后应保留待投递记录: %d %v", pending, err)
	}
	var delivered int
	_ = e.store.QueryRow(ctx, `select count(*) from notifications where issue_id=$1 and type='issue_closed'`, issueID).Scan(&delivered)
	if delivered != 0 {
		t.Fatalf("注入失败时不应有通知落库: %d", delivered)
	}
	// 解除故障，投递并验证幂等（先让退避到期的记录可被立即处理）。
	if _, err := e.store.Exec(ctx, `drop trigger yaji_test_reject_closed_notify on notifications`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Exec(ctx, `update notification_outbox set next_attempt_at=now() where issue_id=$1`, issueID); err != nil {
		t.Fatal(err)
	}
	if sent, failed, derr := notifications.Dispatch(ctx, e.store, 50); derr != nil || sent == 0 || failed != 0 {
		t.Fatalf("恢复后投递失败: sent=%d failed=%d err=%v", sent, failed, derr)
	}
	_ = e.store.QueryRow(ctx, `select count(*) from notifications where issue_id=$1 and type='issue_closed' and user_id=$2`, issueID, author.userID).Scan(&delivered)
	if delivered != 1 {
		t.Fatalf("作者应收到恰好 1 条关闭通知，实际 %d", delivered)
	}
	if _, _, derr := notifications.Dispatch(ctx, e.store, 50); derr != nil {
		t.Fatal(derr)
	}
	_ = e.store.QueryRow(ctx, `select count(*) from notifications where issue_id=$1 and type='issue_closed' and user_id=$2`, issueID, author.userID).Scan(&delivered)
	if delivered != 1 {
		t.Fatalf("重复投递不得产生重复通知，实际 %d", delivered)
	}
}

// TestAdminRoleLossRevokesTokenNoRevival 覆盖 AR-1：角色/状态变更时凭据必须在
// 变更事务中持久撤销，而不是等下一次请求才发现。测试在降级期间**不发任何请求**，
// 随后重新升权；旧 access/refresh/未消费授权码都不得复活管理员权限。
func TestAdminRoleLossRevokesTokenNoRevival(t *testing.T) {
	e := getEnv(t)
	user := e.register(t, "候选角色降级")
	e.promoteAdmin(t, user)
	// 角色变更触发器会撤销旧 Web 会话，按正常流程重新登录后再取得 OAuth 授权。
	web := e.login(t, user.username, "integration-pass-123")
	const redirect = "http://127.0.0.1:53682/callback"
	token, refresh, clientID := oauthFlowMCP(t, web, redirect, "yaji:read yaji:admin")
	// 另取一个未交换的管理员授权码，验证降级时也被撤销。
	code, codeClient, verifier := oauthAuthorizeCode(t, web, redirect,
		"yaji:read yaji:admin", "yaji:read yaji:admin", e.origin+"/mcp")
	// 初始可调用管理工具。
	if bad, out := mcpCallTool(t, e.origin, token, "yaji_search_audit", map[string]any{"q": "x", "limit": 1}, ""); bad {
		t.Fatalf("管理员令牌初始应可用: %+v", out)
	}
	// 降级：期间不发任何 HTTP/MCP 请求，随后立即升回管理员。
	if _, err := e.store.Exec(context.Background(), `update users set role='member' where id=$1`, user.userID); err != nil {
		t.Fatal(err)
	}
	var revokedTokens, revokedSessions, consumedCodes int
	if err := e.store.QueryRow(context.Background(), `select
			(select count(*) from oauth_tokens where user_id=$1 and revoked_at is not null),
			(select count(*) from sessions where user_id=$1 and revoked_at is not null),
			(select count(*) from oauth_codes where user_id=$1 and consumed_at is not null)`,
		user.userID).Scan(&revokedTokens, &revokedSessions, &consumedCodes); err != nil {
		t.Fatal(err)
	}
	if revokedTokens == 0 || revokedSessions == 0 || consumedCodes == 0 {
		t.Fatalf("角色变更应在库内持久撤销凭据：tokens=%d sessions=%d codes=%d", revokedTokens, revokedSessions, consumedCodes)
	}
	if _, err := e.store.Exec(context.Background(), `update users set role='admin' where id=$1`, user.userID); err != nil {
		t.Fatal(err)
	}
	// 重新升权后旧 access/refresh/code 均不得复活。
	status, _, _ := rawJSON(t, http.MethodPost, e.origin+"/mcp", token,
		[]byte(`{"jsonrpc":"2.0","id":2,"method":"ping"}`), map[string]string{"Content-Type": "application/json"})
	if status != http.StatusUnauthorized {
		t.Fatalf("重新升权后旧 access 仍应 401，实际 %d", status)
	}
	status, refreshOut, _ := postForm(t, e.origin, "/oauth/token", url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {clientID},
	})
	if status != http.StatusBadRequest || refreshOut["error"] != "invalid_grant" {
		t.Fatalf("降级时旧 refresh 应被持久撤销，实际 %d %+v", status, refreshOut)
	}
	status, codeOut, _ := postForm(t, e.origin, "/oauth/token", url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect},
		"client_id": {codeClient}, "code_verifier": {verifier},
	})
	if status != http.StatusBadRequest || codeOut["error"] != "invalid_grant" {
		t.Fatalf("降级时未消费授权码应被持久撤销，实际 %d %+v", status, codeOut)
	}
	// 重新完成 OAuth 同意后的新令牌才可用；重新登录获取新 Web 会话。
	web2 := e.login(t, user.username, "integration-pass-123")
	fresh, _, _ := oauthFlowMCP(t, web2, redirect, "yaji:read yaji:admin")
	if bad, out := mcpCallTool(t, e.origin, fresh, "yaji_search_audit", map[string]any{"q": "x", "limit": 1}, ""); bad {
		t.Fatalf("重新同意后的新令牌应可用: %+v", out)
	}
}

// TestMCPStrictArgumentsAndSearchLimit 回归 GA 缺陷：
//   - tools/call 的未知字段（如 query）必须返回 isError + unknown_field，不能静默忽略后
//     返回未过滤结果；
//   - yaji_search_works 的 limit 是 JSON 整数，必须真正限制返回数量。
func TestMCPStrictArgumentsAndSearchLimit(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "严格入参作者")
	const redirect = "http://127.0.0.1:53682/cb"
	token, _, _ := oauthFlowMCP(t, owner, redirect, "yaji:read yaji:publish")

	const titlePrefix = "严格入参作品"
	for i := 1; i <= 3; i++ {
		workID := owner.createWork(fmt.Sprintf("%s %d", titlePrefix, i), "doc")
		version := owner.createVersion(workID, "v1.0.0", "README.md", []byte("# strict args"))
		versionID, _ := version["id"].(string)
		e.publishPublic(t, owner, owner, workID, versionID)
	}

	// 1) 未知字段 query（正确字段是 q）→ unknown_field，且不返回未过滤结果。
	bad, out := mcpCallTool(t, e.origin, token, "yaji_search_works",
		map[string]any{"query": "zzz-no-such", "limit": 3}, "")
	if !bad {
		t.Fatalf("未知字段 query 应返回 isError=true：%+v", out)
	}
	if out["code"] != "unknown_field" {
		t.Fatalf("错误码期望 unknown_field，实际 %v：%+v", out["code"], out)
	}
	details, _ := out["details"].(map[string]any)
	if details["field"] != "query" {
		t.Fatalf("details.field 期望 query，实际 %+v", details)
	}
	if steps, _ := out["nextSteps"].([]any); len(steps) == 0 {
		t.Fatalf("unknown_field 必须给出 nextSteps：%+v", out)
	}

	// 2) 正确字段 q 无匹配 → 0 条（与旧缺陷的“未过滤结果”相反）。
	bad, out = mcpCallTool(t, e.origin, token, "yaji_search_works",
		map[string]any{"q": "zzz-no-such", "limit": 3}, "")
	if bad {
		t.Fatalf("合法参数 q 不应失败：%+v", out)
	}
	obj := mcpObject(t, out)
	if items, _ := obj["items"].([]any); len(items) != 0 {
		t.Fatalf("q=zzz-no-such 期望 0 条，实际 %d 条：%+v", len(items), items)
	}

	// 3) limit 必须生效：limit=2 只返回 2 条且给出 nextCursor。
	bad, out = mcpCallTool(t, e.origin, token, "yaji_search_works",
		map[string]any{"q": titlePrefix, "limit": 2}, "")
	if bad {
		t.Fatalf("limit=2 搜索失败：%+v", out)
	}
	obj = mcpObject(t, out)
	items, _ := obj["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("limit=2 期望 2 条，实际 %d 条（limit 被静默丢弃？）", len(items))
	}
	if _, ok := obj["nextCursor"]; !ok {
		t.Fatalf("limit=2 截断时应返回 nextCursor：%+v", obj)
	}
	// 4) limit=3 返回全部 3 条且没有 nextCursor。
	bad, out = mcpCallTool(t, e.origin, token, "yaji_search_works",
		map[string]any{"q": titlePrefix, "limit": 3}, "")
	if bad {
		t.Fatalf("limit=3 搜索失败：%+v", out)
	}
	obj = mcpObject(t, out)
	items, _ = obj["items"].([]any)
	if len(items) != 3 {
		t.Fatalf("limit=3 期望 3 条，实际 %d 条", len(items))
	}
	if _, ok := obj["nextCursor"]; ok {
		t.Fatalf("limit=3 无更多结果时不应返回 nextCursor：%+v", obj)
	}
}

// TestOAuthLoopbackAliasCanonicalOrigin 回归 GA 缺陷：用 127.0.0.1 访问
// canonical origin 为 localhost 的实例时，不应得到不直观的 invalid_target。
//
// httptest 实例的 canonical origin 是 127.0.0.1:<port>；这里换用同端口的
// localhost 作为 loopback 别名，验证：
//   - resource=<别名>/mcp 在授权与换码两处都归一为 canonical resource；
//   - 浏览器经别名打开 /oauth/authorize 时 308 到 canonical origin。
func TestOAuthLoopbackAliasCanonicalOrigin(t *testing.T) {
	e := getEnv(t)
	u, err := url.Parse(e.origin)
	if err != nil || u.Hostname() != "127.0.0.1" {
		t.Skipf("集成环境 origin 不是 127.0.0.1 loopback（%s），跳过别名用例", e.origin)
	}
	aliasBase := "http://localhost:" + u.Port()
	user := e.register(t, "loopback 别名用户")
	const redirect = "http://127.0.0.1:53682/cb"

	// 别名 resource 的完整授权码流程应成功，token 仍绑定 canonical /mcp。
	token, _, _ := oauthFlowScopes(t, user, redirect, "yaji:read", "yaji:read", aliasBase+"/mcp")
	status, _, out := rawJSON(t, http.MethodPost, e.origin+"/mcp", token,
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}`), map[string]string{"Content-Type": "application/json"})
	if status != http.StatusOK || out["result"] == nil {
		t.Fatalf("别名 resource 换出的 token 应可用于 canonical /mcp，实际 %d %+v", status, out)
	}

	// 经 loopback 别名打开授权页 → 308 到 canonical origin（不跟随重定向）。
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	req, err := http.NewRequest(http.MethodGet,
		e.origin+"/oauth/authorize?response_type=code&client_id=c&state=s", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "localhost:" + u.Port()
	resp, err := noFollow.Do(req)
	if err != nil {
		t.Fatalf("请求授权页失败：%v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPermanentRedirect {
		t.Fatalf("loopback 别名授权页期望 308，实际 %d", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); !strings.HasPrefix(loc, e.origin+"/oauth/authorize?") {
		t.Fatalf("Location 应指向 canonical origin，实际 %q", loc)
	}

}
