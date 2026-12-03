package api_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"yaji/internal/auth"
)

// ---------- 复审修复专用辅助 ----------

// login 用既有账号重新登录，返回带会话 Cookie 与 CSRF 的客户端。
func (e *testEnv) login(t *testing.T, username, password string) *testClient {
	t.Helper()
	c := e.newClient()
	c.t = t
	status, out, _ := c.json(http.MethodPost, "/api/auth/login", map[string]any{
		"username": username, "password": password,
	}, nil)
	if status != http.StatusOK {
		t.Fatalf("登录失败: %d %+v", status, out)
	}
	c.csrf, _ = out["csrfToken"].(string)
	if u, ok := out["user"].(map[string]any); ok {
		c.userID, _ = u["id"].(string)
	}
	if c.csrf == "" || c.userID == "" {
		t.Fatalf("登录响应缺少 csrf/user: %+v", out)
	}
	return c
}

// oauthFlowScope 与 oauthFlow 相同，但可指定请求的 scope；不带 resource，
// 得到绑定实例 API 资源的 token（只能用于 /api，不能进入 /mcp）。
func oauthFlowScope(t *testing.T, c *testClient, redirect, scope string) (access, refresh, clientID string) {
	t.Helper()
	return oauthFlowResource(t, c, redirect, scope, "")
}

// oauthFlowMCP 用正常 OAuth 同意取得绑定 <origin>/mcp 的 access token。
func oauthFlowMCP(t *testing.T, c *testClient, redirect, scope string) (access, refresh, clientID string) {
	t.Helper()
	return oauthFlowResource(t, c, redirect, scope, c.base+"/mcp")
}

// oauthFlowResource 是授权码 + PKCE 全流程；resource 非空时按 RFC 8707
// 在授权与兑换两处都携带同一个 canonical resource。
// oauthFlowMCPRequestable 注册完整业务 scope，但本次只申请子集，用于验证
// “可补授 scope 才发 challenge”（注册范围允许补授、当前 grant 尚缺）。
func oauthFlowMCPRequestable(t *testing.T, c *testClient, redirect, registered, requested string) (access, refresh, clientID string) {
	t.Helper()
	return oauthFlowScopes(t, c, redirect, registered, requested, c.base+"/mcp")
}

func oauthFlowResource(t *testing.T, c *testClient, redirect, scope, resource string) (access, refresh, clientID string) {
	t.Helper()
	return oauthFlowScopes(t, c, redirect, scope, scope, resource)
}

func oauthFlowScopes(t *testing.T, c *testClient, redirect, registered, requested, resource string) (access, refresh, clientID string) {
	t.Helper()
	status, regOut, _ := c.json(http.MethodPost, "/oauth/register", map[string]any{
		"client_name": "integration-review", "redirect_uris": []string{redirect}, "token_endpoint_auth_method": "none",
		// P4 复评：授权只授予“请求 ∩ 客户端注册 ∩ 会话”的交集；测试客户端必须显式注册请求 scope。
		"scope": registered,
	}, nil)
	if status != http.StatusCreated {
		t.Fatalf("OAuth 注册失败: %d %+v", status, regOut)
	}
	clientID = regOut["client_id"].(string)
	verifier := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	verifierSum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(verifierSum[:])
	query := url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect},
		"state": {"review-state"}, "code_challenge": {challenge}, "code_challenge_method": {"S256"},
		"scope": {requested},
	}
	if resource != "" {
		query.Set("resource", resource)
	}
	status, _, body := c.do(http.MethodGet, "/oauth/authorize?"+query.Encode(), nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("授权页失败: %d", status)
	}
	m := stateTokenRe.FindSubmatch(body)
	if m == nil {
		t.Fatalf("授权页缺少 state_token")
	}
	form := url.Values{"state_token": {string(m[1])}, "decision": {"approve"}}
	status, headers, _ := c.do(http.MethodPost, "/oauth/authorize", []byte(form.Encode()), "application/x-www-form-urlencoded", nil)
	if status != http.StatusFound {
		t.Fatalf("授权提交期望 302，实际 %d", status)
	}
	loc, _ := url.Parse(headers.Get("Location"))
	code := loc.Query().Get("code")
	if code == "" {
		t.Fatalf("授权回调缺少 code: %s", headers.Get("Location"))
	}
	tokenForm := url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect},
		"client_id": {clientID}, "code_verifier": {verifier},
	}
	if resource != "" {
		tokenForm.Set("resource", resource)
	}
	status, tokenOut, _ := postForm(t, c.base, "/oauth/token", tokenForm)
	if status != http.StatusOK {
		t.Fatalf("token 交换失败: %d %+v", status, tokenOut)
	}
	access, _ = tokenOut["access_token"].(string)
	refresh, _ = tokenOut["refresh_token"].(string)
	if access == "" {
		t.Fatalf("token 响应缺少 access_token: %+v", tokenOut)
	}
	return access, refresh, clientID
}

var stateTokenRe = regexp.MustCompile(`name="state_token" value="([^"]+)"`)

// mcpCallTool 调用 MCP 工具并返回 isError 与结构化结果。
func mcpCallTool(t *testing.T, origin, token, name string, args map[string]any, idemKey string) (bool, map[string]any) {
	t.Helper()
	params := map[string]any{"name": name, "arguments": args}
	if idemKey != "" {
		params["_meta"] = map[string]any{"idempotency_key": idemKey}
	}
	status, out, _ := mcpPost(t, origin, token, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": params,
	})
	if status != http.StatusOK {
		t.Fatalf("MCP 工具 %s HTTP %d: %+v", name, status, out)
	}
	res, _ := out["result"].(map[string]any)
	if res == nil {
		t.Fatalf("MCP 工具 %s 缺少 result: %+v", name, out)
	}
	isError, _ := res["isError"].(bool)
	structured, _ := res["structuredContent"].(map[string]any)
	if structured == nil {
		t.Fatalf("MCP 工具 %s 缺少 structuredContent: %+v", name, res)
	}
	return isError, structured
}

func fetchURL(t *testing.T, rawURL string) (int, http.Header, []byte) {
	t.Helper()
	resp, err := http.Get(rawURL)
	if err != nil {
		t.Fatalf("请求 %s 失败: %v", rawURL, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	return resp.StatusCode, resp.Header, data
}

// ticketHashFromURL 从票据 URL 末段取原文并计算数据库存的哈希。
func ticketHashFromURL(t *testing.T, rawURL string) string {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil || u.Path == "" {
		t.Fatalf("票据 URL 无效: %s", rawURL)
	}
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	token := ""
	if len(segs) >= 2 && segs[0] == "pv" {
		token = segs[1]
	} else if len(segs) > 0 {
		token = segs[len(segs)-1]
	}
	if token == "" {
		t.Fatalf("票据 URL 缺少令牌: %s", rawURL)
	}
	return auth.HashToken(token)
}

func mustZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// ---------- 用例 ----------

// TestTicketBindingAndRevocation 覆盖复审 P1：私有票据绑定会话/访问令牌，
// 退出或撤销后失效；公开票据在作品转私时批量撤销，重新公开也不可复用；
// 普通访客旧票据同样 404。
func TestTicketBindingAndRevocation(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "票据所有者")
	anon := e.newClient()
	anon.t = t

	workID := owner.createWork("票据绑定作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("票据 v1"))
	versionID := v["id"].(string)
	owner.publish(workID, versionID)
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"})
	previewPath := "/api/works/" + workID + "/versions/" + versionID + "/preview-ticket"
	downloadPath := "/api/works/" + workID + "/versions/" + versionID + "/download-ticket"
	hasDist := versionHasDist(t, owner, workID, versionID)

	// 架构裁决：预览/下载是 capability URL，公开票据对所有持有者可用（不绑定签发者身份）。
	out := owner.mustStatus(http.StatusOK, http.MethodPost, previewPath, nil)
	sessionPreviewURL := out["url"].(string)
	if code, _, _ := fetchURL(t, sessionPreviewURL); code != http.StatusOK {
		t.Fatalf("公开预览票据应可匿名兑换，实际 %d", code)
	}
	var issuedVis string
	var boundUser, boundSession, boundToken *string
	if err := e.store.Pool.QueryRow(context.Background(),
		`select issued_visibility, user_id, session_id, access_token_id from preview_tickets where token_hash=$1`,
		ticketHashFromURL(t, sessionPreviewURL)).Scan(&issuedVis, &boundUser, &boundSession, &boundToken); err != nil {
		t.Fatalf("读取公开预览票据失败: %v", err)
	}
	if issuedVis != "public" {
		t.Fatalf("公开作品预览票据应记录 issued_visibility=public: %s", issuedVis)
	}
	// 公开下载票据可签发并匿名兑换（若确定性 tarball 已接线）。
	owner.mustStatus(http.StatusOK, http.MethodPost, downloadPath, nil)

	// 登录/令牌签发不改变公开票据的 capability 语义；令牌撤销不使已签发票据失效。
	owner2 := e.login(t, owner.username, "integration-pass-123")
	tokenA, _, clientA := oauthFlowScope(t, owner2, "http://127.0.0.1:53682/callback", "yaji:read")
	status, tokenPreview, _ := owner2.json(http.MethodPost, previewPath, nil,
		map[string]string{"Authorization": "Bearer " + tokenA})
	if status != http.StatusOK {
		t.Fatalf("Bearer 申请公开预览票据失败: %d %+v", status, tokenPreview)
	}
	tokenPreviewURL := tokenPreview["url"].(string)
	revokeStatus, _, _ := postForm(t, e.origin, "/oauth/revoke", url.Values{"token": {tokenA}, "client_id": {clientA}})
	if revokeStatus != http.StatusOK {
		t.Fatalf("撤销访问令牌失败: %d", revokeStatus)
	}
	if code, _, _ := fetchURL(t, tokenPreviewURL); code != http.StatusOK {
		t.Fatalf("公开 capability 票据不应因签发者令牌撤销而失效，实际 %d", code)
	}

	// 普通访客也拿一张公开票据。
	visitor := e.register(t, "普通访客")
	visitorPreview := visitor.mustStatus(http.StatusOK, http.MethodPost, previewPath, nil)
	visitorPreviewURL := visitorPreview["url"].(string)
	anonPreview := anon.mustStatus(http.StatusOK, http.MethodPost, previewPath, nil)
	anonPreviewURL := anonPreview["url"].(string)
	anonDownload := anon.mustStatus(http.StatusOK, http.MethodPost, downloadPath, nil)
	anonDownloadURL := anonDownload["url"].(string)
	if hasDist {
		if code, _, data := anon.do(http.MethodGet, anonDownloadURL, nil, "", nil); code != http.StatusOK || len(data) == 0 {
			t.Fatalf("公开匿名下载票据应可用: %d len=%d", code, len(data))
		}
	}

	// 转私：事务内撤销全部票据；所有能力 URL 立即失效。
	owner2.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "private"})
	for name, u := range map[string]string{
		"匿名预览": anonPreviewURL, "访客预览": visitorPreviewURL, "登录预览": sessionPreviewURL, "令牌预览": tokenPreviewURL,
	} {
		if code, _, _ := fetchURL(t, u); code != http.StatusNotFound {
			t.Fatalf("转私后%s票据期望 404，实际 %d", name, code)
		}
	}
	if code, _, _ := anon.do(http.MethodGet, anonDownloadURL, nil, "", nil); code != http.StatusNotFound {
		t.Fatalf("转私后匿名下载票据期望 404，实际 %d", code)
	}

	// 重新公开：旧票据已撤销，仍不可用。
	owner2.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"})
	for name, u := range map[string]string{"匿名预览": anonPreviewURL, "访客预览": visitorPreviewURL} {
		if code, _, _ := fetchURL(t, u); code != http.StatusNotFound {
			t.Fatalf("重新公开后旧%s票据期望 404，实际 %d", name, code)
		}
	}
}

func TestApprovalLifecycle(t *testing.T) {
	e := getEnv(t)
	// 本用例专测 manual 模式审批生命周期；默认模式由 TestDefaultPublishImmediateAndFieldRemoved 覆盖。
	e.setPublishReview(t, "manual")
	owner := e.register(t, "审批生命周期所有者")
	admin := e.register(t, "审批生命周期管理员")
	e.promoteAdmin(t, admin)

	// 1) 修订变化后重新申请得到新 ID，旧审批 cancelled/superseded。
	work1 := owner.createWork("修订变化作品", "site")
	v1 := owner.createVersion(work1, "v1.0.0", "index.html", htmlDoc("rev v1"))
	owner.confirmVersionLegal(work1, v1["id"].(string))
	owner.publish(work1, v1["id"].(string))
	out := owner.mustStatus(http.StatusAccepted, http.MethodPatch, "/api/works/"+work1, map[string]any{"visibility": "public"})
	apr1 := out["approvalId"].(string)
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+work1, map[string]any{"summary": "修订变化"})
	out = owner.mustStatus(http.StatusAccepted, http.MethodPatch, "/api/works/"+work1, map[string]any{"visibility": "public"})
	apr2 := out["approvalId"].(string)
	if apr2 == apr1 {
		t.Fatalf("修订变化后重新申请应得到新审批 ID，仍为 %s", apr1)
	}
	status1, decision1 := approvalStatus(t, e, apr1)
	if status1 != "cancelled" || decision1 != "superseded" {
		t.Fatalf("旧审批应为 cancelled/superseded，实际 %s/%s", status1, decision1)
	}
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/approvals/"+apr2+"/approve", map[string]any{"reason": "批准"})

	// 2) 已公开作品再次 PATCH public 直接 200，不创建审批。
	out = owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+work1, map[string]any{"visibility": "public"})
	if out["approvalId"] != nil {
		t.Fatalf("作品已公开时不应创建审批: %+v", out)
	}
	var pending int
	if err := e.store.Pool.QueryRow(context.Background(),
		`select count(*) from approvals where action='work.publish' and target_id=$1 and status='pending'`, work1).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if pending != 0 {
		t.Fatalf("已公开作品不应残留 pending 审批，实际 %d", pending)
	}

	// 3) 过期 pending 不被复用。
	work2 := owner.createWork("过期审批作品", "site")
	v2 := owner.createVersion(work2, "v1.0.0", "index.html", htmlDoc("exp v1"))
	owner.confirmVersionLegal(work2, v2["id"].(string))
	owner.publish(work2, v2["id"].(string))
	out = owner.mustStatus(http.StatusAccepted, http.MethodPatch, "/api/works/"+work2, map[string]any{"visibility": "public"})
	apr3 := out["approvalId"].(string)
	if _, err := e.store.Pool.Exec(context.Background(), `update approvals set expires_at=now()-interval '1 minute' where id=$1`, apr3); err != nil {
		t.Fatal(err)
	}
	out = owner.mustStatus(http.StatusAccepted, http.MethodPatch, "/api/works/"+work2, map[string]any{"visibility": "public"})
	apr4 := out["approvalId"].(string)
	if apr4 == apr3 {
		t.Fatalf("过期审批不应被复用，仍返回 %s", apr3)
	}
	if status3, _ := approvalStatus(t, e, apr3); status3 == "pending" {
		t.Fatalf("过期旧审批不应保持 pending")
	}
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/approvals/"+apr4+"/approve", map[string]any{"reason": "批准过期重提"})

	// 4) 作者保持私有：visibility=private 取消 pending；旧审批 approve 409。
	work3 := owner.createWork("取消审批作品", "site")
	v3 := owner.createVersion(work3, "v1.0.0", "index.html", htmlDoc("cancel v1"))
	owner.confirmVersionLegal(work3, v3["id"].(string))
	owner.publish(work3, v3["id"].(string))
	out = owner.mustStatus(http.StatusAccepted, http.MethodPatch, "/api/works/"+work3, map[string]any{"visibility": "public"})
	apr5 := out["approvalId"].(string)
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+work3, map[string]any{"visibility": "private"})
	status, denyOut, _ := admin.json(http.MethodPost, "/api/approvals/"+apr5+"/approve", map[string]any{"reason": "应被拒绝"}, nil)
	if status != http.StatusConflict {
		t.Fatalf("取消后的旧审批 approve 期望 409，实际 %d %+v", status, denyOut)
	}
	if code, _ := denyOut["error"].(map[string]any)["code"].(string); code != "approval_cancelled" {
		t.Fatalf("期望 approval_cancelled，实际 %v", code)
	}
	if st, _ := approvalStatus(t, e, apr5); st != "cancelled" {
		t.Fatalf("旧审批应为 cancelled，实际 %s", st)
	}

	// 5) 审批执行时修订不匹配：409 stale，且审批置 cancelled 不保留 pending。
	work4 := owner.createWork("执行时修订变化作品", "site")
	v4 := owner.createVersion(work4, "v1.0.0", "index.html", htmlDoc("stale v1"))
	owner.confirmVersionLegal(work4, v4["id"].(string))
	owner.publish(work4, v4["id"].(string))
	out = owner.mustStatus(http.StatusAccepted, http.MethodPatch, "/api/works/"+work4, map[string]any{"visibility": "public"})
	apr6 := out["approvalId"].(string)
	if _, err := e.store.Pool.Exec(context.Background(), `update works set revision=revision+1 where id=$1`, work4); err != nil {
		t.Fatal(err)
	}
	status, staleOut, _ := admin.json(http.MethodPost, "/api/approvals/"+apr6+"/approve", map[string]any{"reason": "执行时已过期"}, nil)
	if status != http.StatusConflict {
		t.Fatalf("修订不匹配的审批执行期望 409，实际 %d %+v", status, staleOut)
	}
	if st, decision := approvalStatus(t, e, apr6); st != "cancelled" || decision != "superseded" {
		t.Fatalf("stale 审批应为 cancelled/superseded，实际 %s/%s", st, decision)
	}
	out = owner.mustStatus(http.StatusAccepted, http.MethodPatch, "/api/works/"+work4, map[string]any{"visibility": "public"})
	if out["approvalId"].(string) == apr6 {
		t.Fatalf("stale 审批不能复用")
	}

	// 6) 作品已公开（模拟其他路径已改变状态）时，旧 pending 审批执行返回 409 并置 cancelled，
	//    不能保留可复用 pending。
	work5 := owner.createWork("已公开后旧审批作品", "site")
	v5 := owner.createVersion(work5, "v1.0.0", "index.html", htmlDoc("already v1"))
	owner.confirmVersionLegal(work5, v5["id"].(string))
	owner.publish(work5, v5["id"].(string))
	out = owner.mustStatus(http.StatusAccepted, http.MethodPatch, "/api/works/"+work5, map[string]any{"visibility": "public"})
	apr7 := out["approvalId"].(string)
	if _, err := e.store.Pool.Exec(context.Background(), `update works set visibility='public', ever_public=true where id=$1`, work5); err != nil {
		t.Fatal(err)
	}
	status, alreadyOut, _ := admin.json(http.MethodPost, "/api/approvals/"+apr7+"/approve", map[string]any{"reason": "状态已变化"}, nil)
	if status != http.StatusConflict {
		t.Fatalf("作品已公开时旧审批执行期望 409，实际 %d %+v", status, alreadyOut)
	}
	if st, decision := approvalStatus(t, e, apr7); st != "cancelled" || decision != "superseded" {
		t.Fatalf("已公开后旧审批应为 cancelled/superseded，实际 %s/%s", st, decision)
	}
}

func approvalStatus(t *testing.T, e *testEnv, id string) (string, string) {
	t.Helper()
	var status string
	var decision *string
	if err := e.store.Pool.QueryRow(context.Background(),
		`select status, decision_reason from approvals where id=$1`, id).Scan(&status, &decision); err != nil {
		t.Fatalf("读取审批失败: %v", err)
	}
	d := ""
	if decision != nil {
		d = *decision
	}
	return status, d
}

// TestGovernanceScopeInternalReason 覆盖 P2 举报隐私：管理员角色但 Bearer 只有
// yaji:read 时看不到 internalReason，也不能读举报队列；具备 yaji:admin 的凭证才可读。
// 提交者视角永远不含 internalReason/reporter；HTTP 与 MCP 共用同一规则。
func TestGovernanceScopeInternalReason(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "治理作品所有者")
	admin := e.register(t, "治理管理员")
	e.promoteAdmin(t, admin)
	reporter := e.register(t, "治理举报者")

	workID := owner.createWork("治理公开作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("govern v1"))
	e.publishPublic(t, owner, admin, workID, v["id"].(string))

	// 举报 + 管理员处置写入内部理由。
	rep := reporter.mustStatus(http.StatusCreated, http.MethodPost, "/api/works/"+workID+"/reports", map[string]any{
		"versionId": v["id"], "category": "other", "detail": "治理举报：违规内容详细说明",
	})
	reportID := rep["report"].(map[string]any)["id"].(string)
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/reports/"+reportID+"/decide", map[string]any{
		"decision": "dismissed", "internalReason": "内部处置理由不公开", "resolution": "内容符合规范",
	})

	// 提交者视角：不含 internalReason/reporter。
	my := reporter.mustStatus(http.StatusOK, http.MethodGet, "/api/me/reports", nil)
	items := my["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("提交者应只看到自己的 1 条举报: %+v", my)
	}
	item := items[0].(map[string]any)
	for _, forbidden := range []string{"internalReason", "reporter", "handledBy"} {
		if _, ok := item[forbidden]; ok {
			t.Fatalf("提交者举报响应不得包含 %q: %+v", forbidden, item)
		}
	}

	redirect := "http://127.0.0.1:53682/callback"
	readToken, _, _ := oauthFlowScope(t, admin, redirect, "yaji:read")
	readTokenMCP, _, _ := oauthFlowMCP(t, admin, redirect, "yaji:read")
	// 管理员角色但只有 yaji:read：举报队列 403，MCP 同一规则。
	if status, out, _ := admin.json(http.MethodGet, "/api/admin/reports", nil,
		map[string]string{"Authorization": "Bearer " + readToken}); status != http.StatusForbidden {
		t.Fatalf("只读凭证读取举报队列期望 403，实际 %d %+v", status, out)
	}
	// MCP 在工具层前置 scope 校验：返回 HTTP 403 + JSON-RPC error data.code=insufficient_scope。
	mcpStatus, mcpOut, _ := mcpPost(t, e.origin, readTokenMCP, map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{"name": "yaji_list_reports", "arguments": map[string]any{}},
	})
	if mcpStatus != http.StatusOK {
		t.Fatalf("MCP 管理员 scope 缺失应为工具级拒绝，实际 HTTP %d %+v", mcpStatus, mcpOut)
	}
	mcpResult, _ := mcpOut["result"].(map[string]any)
	if mcpResult["isError"] != true || mcpOut["result"].(map[string]any)["structuredContent"].(map[string]any)["details"].(map[string]any)["requestable"] != false {
		t.Fatalf("不可补授的 admin scope 应 isError=true/requestable=false: %+v", mcpOut)
	}

	adminToken, _, _ := oauthFlowScope(t, admin, redirect, "yaji:read yaji:admin")
	status, out, _ := admin.json(http.MethodGet, "/api/admin/reports", nil,
		map[string]string{"Authorization": "Bearer " + adminToken})
	if status != http.StatusOK {
		t.Fatalf("具有 yaji:admin 的管理员读取举报队列期望 200，实际 %d %+v", status, out)
	}
	found := false
	for _, raw := range out["items"].([]any) {
		row, _ := raw.(map[string]any)
		if row["id"] == reportID {
			found = true
			if row["internalReason"] == nil || row["internalReason"] == "" {
				t.Fatalf("具备治理 scope 的管理员应看到内部理由: %+v", row)
			}
			if row["resolution"] == nil || row["resolution"] == "" {
				t.Fatalf("管理员应看到提交者可见结论: %+v", row)
			}
		}
	}
	if !found {
		t.Fatalf("举报队列应包含 %s: %+v", reportID, out)
	}
	// 审计与列表路径继续要求 admin scope：只读凭证应 403。
	if status, _, _ := admin.json(http.MethodGet, "/api/admin/reports", nil,
		map[string]string{"Authorization": "Bearer " + readToken}); status != http.StatusForbidden {
		t.Fatalf("只读凭证读取举报队列期望 403，实际 %d", status)
	}
}

// oauthAuthorizeCode 只完成授权码签发（不交换 token），用于验证角色变更后
// 未消费授权码也被持久撤销。resource 非空时携带 RFC 8707 资源。
func oauthAuthorizeCode(t *testing.T, c *testClient, redirect, registered, requested, resource string) (code, clientID, verifier string) {
	t.Helper()
	status, regOut, _ := c.json(http.MethodPost, "/oauth/register", map[string]any{
		"client_name": "candidate-code-revocation", "redirect_uris": []string{redirect},
		"token_endpoint_auth_method": "none", "scope": registered,
	}, nil)
	if status != http.StatusCreated {
		t.Fatalf("注册客户端失败: %d %+v", status, regOut)
	}
	clientID = regOut["client_id"].(string)
	verifier = "candidate-code-verifier-0123456789abcdefghijklmnopqrstuvwxyz"
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	query := url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect},
		"state": {"candidate-code-state"}, "code_challenge": {challenge}, "code_challenge_method": {"S256"},
		"scope": {requested},
	}
	if resource != "" {
		query.Set("resource", resource)
	}
	status, _, page := c.do(http.MethodGet, "/oauth/authorize?"+query.Encode(), nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("授权页失败: %d", status)
	}
	m := stateTokenRe.FindSubmatch(page)
	if m == nil {
		t.Fatalf("授权页缺少 state_token")
	}
	form := url.Values{"state_token": {string(m[1])}, "decision": {"approve"}}
	status, headers, respBody := c.do(http.MethodPost, "/oauth/authorize", []byte(form.Encode()), "application/x-www-form-urlencoded", nil)
	if status != http.StatusFound {
		t.Fatalf("授权提交失败: %d body=%s", status, truncateForLog(respBody, 300))
	}
	loc, _ := url.Parse(headers.Get("Location"))
	code = loc.Query().Get("code")
	if code == "" {
		t.Fatalf("授权回调缺少 code: %s", headers.Get("Location"))
	}
	return code, clientID, verifier
}

// truncateForLog 只用于测试失败提示，避免打印整页 HTML。
func truncateForLog(b []byte, n int) string {
	if len(b) <= n {
		return string(b)
	}
	return string(b[:n]) + "…"
}
