package api_test

// P2 MCP 工具端到端集成测试：16 个工具全部经 internalCall 映射到 HTTP，
// 验证 Issues/Reports/Notifications/治理/镜像摘要的真实语义（不伪造成功）。
// 需要一次性隔离 PG+RustFS（getEnv 在缺少环境时 skip，不冒充通过）。

import (
	"net/http"
	"testing"
)

// p2MCPObject 从结构化工具结果中取 object。
func p2MCPObject(t *testing.T, res map[string]any) map[string]any {
	t.Helper()
	obj, ok := res["object"].(map[string]any)
	if !ok {
		t.Fatalf("工具结果缺少 object: %+v", res)
	}
	return obj
}

func TestMCPP2ToolsFlow(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "MCP P2 所有者")
	admin := e.register(t, "MCP P2 管理员")
	reader := e.register(t, "MCP P2 参与者")
	e.promoteAdmin(t, admin)
	const redirect = "http://127.0.0.1:53682/callback"
	ownerToken, _, _ := oauthFlowMCP(t, owner, redirect, "yaji:read yaji:feedback yaji:publish")
	adminToken, _, _ := oauthFlowMCP(t, admin, redirect, "yaji:read yaji:admin")
	readerToken, _, _ := oauthFlowMCP(t, reader, redirect, "yaji:read yaji:feedback")
	t.Setenv("YAJI_MIRROR_STATUS_URL", "")

	workID := owner.createWork("MCP P2 作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("mcp p2 v1"))
	e.publishPublic(t, owner, admin, workID, v["id"].(string))

	call := func(token, name string, args map[string]any) map[string]any {
		t.Helper()
		isErr, res := mcpCallTool(t, e.origin, token, name, args, "")
		if isErr {
			t.Fatalf("%s 失败: %+v", name, res)
		}
		return res
	}

	// ---- Issues：create → list → get(work+number / issueId) → update → comment ----
	created := p2MCPObject(t, call(ownerToken, "yaji_create_issue", map[string]any{
		"workId": workID, "title": "MCP 公开 Issue", "body": "来自 MCP 的正文", "visibility": "public",
	}))
	issue, ok := created["issue"].(map[string]any)
	if !ok {
		t.Fatalf("create_issue 应返回 issue: %+v", created)
	}
	issueID, _ := issue["id"].(string)
	if issueID == "" || issue["state"] != "open" || issue["visibility"] != "public" {
		t.Fatalf("create_issue 返回不正确: %+v", issue)
	}
	number := issue["number"]

	list := p2MCPObject(t, call(ownerToken, "yaji_list_issues", map[string]any{"workId": workID}))
	if items := list["items"].([]any); len(items) != 1 {
		t.Fatalf("list_issues 应 1 条，实际 %d", len(items))
	}
	filtered := p2MCPObject(t, call(ownerToken, "yaji_list_issues", map[string]any{"workId": workID, "label": "bug"}))
	if len(filtered["items"].([]any)) != 0 {
		t.Fatal(filtered)
	}
	var labelCount int
	if err := e.store.QueryRow(t.Context(), `select count(*) from issue_labels where work_id=$1`, workID).Scan(&labelCount); err != nil || labelCount != 0 {
		t.Fatalf("按标签查询不能创建标签: %d %v", labelCount, err)
	}
	byNumber := p2MCPObject(t, call(ownerToken, "yaji_get_issue", map[string]any{"workId": workID, "number": number}))
	if byNumber["issue"].(map[string]any)["id"] != issueID {
		t.Fatalf("get_issue(work+number) 返回错误 Issue: %+v", byNumber)
	}
	byID := p2MCPObject(t, call(ownerToken, "yaji_get_issue", map[string]any{"issueId": issueID}))
	if byID["issue"].(map[string]any)["id"] != issueID {
		t.Fatalf("get_issue(issueId) 返回错误 Issue: %+v", byID)
	}
	edited := p2MCPObject(t, call(ownerToken, "yaji_update_issue", map[string]any{
		"workId": workID, "number": number, "body": "编辑后的正文",
	}))
	if edited["issue"].(map[string]any)["body"] != "编辑后的正文" {
		t.Fatalf("update_issue 未生效: %+v", edited)
	}
	closed := p2MCPObject(t, call(ownerToken, "yaji_update_issue", map[string]any{
		"workId": workID, "number": number, "state": "closed", "stateReason": "completed",
	}))
	if closed["issue"].(map[string]any)["state"] != "closed" {
		t.Fatalf("update_issue 关闭未生效: %+v", closed)
	}
	reopened := p2MCPObject(t, call(ownerToken, "yaji_update_issue", map[string]any{
		"workId": workID, "number": number, "state": "open",
	}))
	if reopened["issue"].(map[string]any)["state"] != "open" {
		t.Fatalf("update_issue 重开未生效: %+v", reopened)
	}
	commented := p2MCPObject(t, call(ownerToken, "yaji_comment_issue", map[string]any{
		"issueId": issueID, "body": "来自 MCP 的评论",
	}))
	if cm, _ := commented["comment"].(map[string]any); cm == nil || cm["body"] != "来自 MCP 的评论" {
		t.Fatalf("comment_issue 应返回评论: %+v", commented)
	}

	// ---- Labels：懒初始化列表 + create ----
	labels := p2MCPObject(t, call(ownerToken, "yaji_list_issue_labels", map[string]any{"workId": workID}))
	if items := labels["items"].([]any); len(items) == 0 {
		t.Fatalf("list_issue_labels 应懒初始化默认标签: %+v", labels)
	}
	createdLabel := p2MCPObject(t, call(ownerToken, "yaji_manage_issue_labels", map[string]any{
		"workId": workID, "action": "create", "name": "mcp-triage", "color": "d73a4a",
	}))
	if lbl, _ := createdLabel["label"].(map[string]any); lbl == nil || lbl["name"] != "mcp-triage" {
		t.Fatalf("manage_issue_labels create 失败: %+v", createdLabel)
	}

	// ---- manage_issue（所有者）：锁定/解锁 ----
	locked := p2MCPObject(t, call(ownerToken, "yaji_manage_issue", map[string]any{
		"workId": workID, "number": number, "locked": true,
	}))
	if locked["issue"].(map[string]any)["locked"] != true {
		t.Fatalf("manage_issue 锁定未生效: %+v", locked)
	}
	unlocked := p2MCPObject(t, call(ownerToken, "yaji_manage_issue", map[string]any{
		"workId": workID, "number": number, "locked": false,
	}))
	if unlocked["issue"].(map[string]any)["locked"] != false {
		t.Fatalf("manage_issue 解锁未生效: %+v", unlocked)
	}

	// ---- Reports：提交 → 我的举报 ----
	reportRes := p2MCPObject(t, call(ownerToken, "yaji_submit_report", map[string]any{
		"workId": workID, "category": "spam", "detail": "MCP 举报详情：垃圾内容示例",
	}))
	report, _ := reportRes["report"].(map[string]any)
	reportID, _ := report["id"].(string)
	if reportID == "" || report["status"] != "open" || report["category"] != "spam" {
		t.Fatalf("submit_report 返回不正确: %+v", reportRes)
	}
	myReports := p2MCPObject(t, call(ownerToken, "yaji_list_my_reports", map[string]any{}))
	if items := myReports["items"].([]any); len(items) != 1 {
		t.Fatalf("list_my_reports 应 1 条，实际 %d", len(items))
	}

	// ---- Notifications：其他用户评论公开 Issue → 所有者收到 issue_commented； ----
	// 操作者本人不通知自己；通知 payload 不含举报人/内部理由。
	if isErr, res := mcpCallTool(t, e.origin, readerToken, "yaji_comment_issue", map[string]any{
		"issueId": issueID, "body": "来自参与者的 MCP 评论",
	}, ""); isErr {
		t.Fatalf("参与者评论失败: %+v", res)
	}
	notif := p2MCPObject(t, call(ownerToken, "yaji_list_notifications", map[string]any{"unreadOnly": true}))
	items, _ := notif["items"].([]any)
	if len(items) == 0 {
		t.Fatalf("所有者应收到 issue_commented 通知: %+v", notif)
	}
	foundComment := false
	for _, raw := range items {
		row, _ := raw.(map[string]any)
		if row["type"] != "issue_commented" {
			continue
		}
		foundComment = true
		payload, _ := row["payload"].(map[string]any)
		for _, forbidden := range []string{"reporterId", "internalReason", "cookie", "authorization"} {
			if _, ok := payload[forbidden]; ok {
				t.Fatalf("通知 payload 不得包含 %q: %+v", forbidden, payload)
			}
		}
		if row["issueId"] != issueID {
			t.Fatalf("issue_commented 通知应带 issueId=%s: %+v", issueID, row)
		}
	}
	if !foundComment {
		t.Fatalf("所有者通知应包含 issue_commented: %+v", items)
	}
	if notif["unreadCount"] == float64(0) {
		t.Fatalf("所有者未读数应 > 0: %+v", notif)
	}
	// 换到只授予 read 的连接查进度。审计可以记录查询，业务对象必须保持原状。
	task := p2MCPObject(t, call(ownerToken, "yaji_start_task", map[string]any{
		"workId": workID, "versionId": v["id"], "goal": "repair", "number": number, "idempotency_key": "status-check-task",
	}))
	viewToken, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/progress", "yaji:read")
	readState := func() string {
		t.Helper()
		var state string
		err := e.store.QueryRow(t.Context(), `select jsonb_build_array(
			(select to_jsonb(w) from works w where id=$1),
			(select jsonb_agg(i order by id) from issues i where work_id=$1),
			(select jsonb_agg(t order by id) from agent_tasks t where work_id=$1),
			(select jsonb_agg(n order by id) from notifications n where user_id=$2)
		)::text`, workID, owner.userID).Scan(&state)
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	before := readState()
	call(viewToken, "yaji_list_notifications", map[string]any{"unreadOnly": true})
	call(viewToken, "yaji_get_task", map[string]any{"taskId": task["taskId"]})
	call(viewToken, "yaji_list_my_works", map[string]any{})
	call(viewToken, "yaji_list_my_issues", map[string]any{"role": "owner"})
	call(viewToken, "yaji_get_issue", map[string]any{"issueId": issueID})
	if readState() != before {
		t.Fatal("查进度不应修改作品、问题、任务或通知")
	}
	// 评论者本人不应收到自己触发的通知。
	readerNotif := p2MCPObject(t, call(readerToken, "yaji_list_notifications", map[string]any{}))
	if got := readerNotif["items"].([]any); len(got) != 0 {
		t.Fatalf("自操作不应通知自己: %+v", got)
	}
	marked := p2MCPObject(t, call(ownerToken, "yaji_mark_notification_read", map[string]any{"all": true}))
	if updated, _ := marked["updated"].(float64); updated < 1 {
		t.Fatalf("mark_notification_read all 应更新 ≥1 条: %+v", marked)
	}
	if marked["unreadCount"] != float64(0) {
		t.Fatalf("全部已读后 unreadCount 应为 0: %+v", marked)
	}

	// ---- Admin：举报队列 → 处置；Issue 隐藏/恢复；镜像摘要 ----
	adminReports := p2MCPObject(t, call(adminToken, "yaji_list_reports", map[string]any{}))
	found := false
	for _, raw := range adminReports["items"].([]any) {
		row, _ := raw.(map[string]any)
		if row["id"] == reportID {
			found = true
			if row["internalReason"] != nil {
				t.Fatalf("未处置举报 internalReason 应为 null: %+v", row)
			}
		}
	}
	if !found {
		t.Fatalf("管理员队列应包含举报 %s: %+v", reportID, adminReports)
	}
	decided := p2MCPObject(t, call(adminToken, "yaji_admin_decide_report", map[string]any{
		"reportId": reportID, "decision": "dismissed",
		"internalReason": "MCP 处置内部理由", "resolution": "内容符合规范",
	}))
	if decided["report"].(map[string]any)["status"] != "dismissed" {
		t.Fatalf("admin_decide_report 未生效: %+v", decided)
	}
	// 终态重复处置：工具错误 + report_not_open nextSteps（不伪造成功）。
	if isErr, out := mcpCallTool(t, e.origin, adminToken, "yaji_admin_decide_report", map[string]any{
		"reportId": reportID, "decision": "resolved", "internalReason": "重复", "resolution": "重复",
	}, ""); !isErr || out["code"] != "report_not_open" {
		t.Fatalf("终态重复处置应报 report_not_open: isErr=%v %+v", isErr, out)
	}
	hidden := p2MCPObject(t, call(adminToken, "yaji_admin_moderate_issue", map[string]any{
		"issueId": issueID, "action": "hide", "reason": "MCP 违规处置",
	}))
	if hidden["issue"].(map[string]any)["hidden"] != true {
		t.Fatalf("admin_moderate_issue hide 未生效: %+v", hidden)
	}
	unhidden := p2MCPObject(t, call(adminToken, "yaji_admin_moderate_issue", map[string]any{
		"issueId": issueID, "action": "unhide", "reason": "MCP 恢复处置",
	}))
	if unhidden["issue"].(map[string]any)["hidden"] != false {
		t.Fatalf("admin_moderate_issue unhide 未生效: %+v", unhidden)
	}
	mirror := p2MCPObject(t, call(adminToken, "yaji_get_mirror_status", map[string]any{}))
	if mirror["configured"] != false {
		t.Fatalf("未配置 YAJI_MIRROR_STATUS_URL 时应 configured=false: %+v", mirror)
	}

	// ---- 错误路径 nextSteps 接线：issue_not_found → yaji_list_issues ----
	isErr, out := mcpCallTool(t, e.origin, ownerToken, "yaji_get_issue", map[string]any{"issueId": "iss_missing"}, "")
	if !isErr || out["code"] != "issue_not_found" {
		t.Fatalf("不存在的 Issue 应报 issue_not_found: isErr=%v %+v", isErr, out)
	}
	if steps, _ := out["nextSteps"].([]any); len(steps) == 0 {
		t.Fatalf("issue_not_found 应带 nextSteps: %+v", out)
	}
	// 未授权 scope：yaji_manage_issue 需要 publish，只读 token 必须被 MCP 拦截。
	readToken, _, _ := oauthFlowMCP(t, owner, redirect, "yaji:read")
	mcpStatus, mcpOut := mcpPostStatus(t, e.origin, readToken, "yaji_manage_issue", map[string]any{
		"workId": workID, "number": number, "locked": true,
	})
	if mcpStatus != http.StatusOK {
		t.Fatalf("不可补授的 publish scope 应为工具级拒绝（200），实际 %d %+v", mcpStatus, mcpOut)
	}
	if res, _ := mcpOut["result"].(map[string]any); res["isError"] != true {
		t.Fatalf("缺 publish scope 的 manage_issue 应 isError=true: %+v", mcpOut)
	}
	if mcpOut["result"] == nil {
		t.Fatalf("scope 拒绝应返回 MCP result 结构化错误: %+v", mcpOut)
	}
}

// mcpPostStatus 调用工具并返回原始 HTTP 状态（用于验证 MCP 层前置 scope 校验）。
func mcpPostStatus(t *testing.T, origin, token, name string, args map[string]any) (int, map[string]any) {
	t.Helper()
	status, out, _ := mcpPost(t, origin, token, map[string]any{
		"jsonrpc": "2.0", "id": 99, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": args},
	})
	return status, out
}

func mapsKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
