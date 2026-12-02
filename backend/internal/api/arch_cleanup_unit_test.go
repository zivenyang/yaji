package api

import (
	"os"
	"strings"
	"testing"
)

// TestArchServerRoutesCurrentOnly 是旧路由静态守卫（policy-kernel §2.4/§3）：
// server.go 只允许注册当前 P1 路由；旧 by-id 下载、quality workflow 路由一旦重新出现即失败。
func TestArchServerRoutesCurrentOnly(t *testing.T) {
	src, err := os.ReadFile("server.go")
	if err != nil {
		t.Fatalf("读取 server.go 失败: %v", err)
	}
	text := string(src)
	for _, forbidden := range []string{
		"/api/transfers/downloads/by-id/",
		"/api/me/feedback/todo",
		"/api/feedback/{id}/track",
		"/api/feedback/{id}/resolve",
		"/api/admin/quality",
		// P2：旧 feedback 举报兜底路由整体删除（提交/查询/我的/驳回）。
		"/api/works/{workId}/feedback",
		"GET /api/feedback/{id}",
		"/api/me/feedback",
		"/api/feedback/{id}/dismiss",
	} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("server.go 不得再注册旧路由 %q（旧协议不再兼容）", forbidden)
		}
	}
	for _, required := range []string{
		"/api/transfers/downloads/{token}",
		// P2 Issues / Reports / Notifications / 镜像路由（docs/api-contract.md §6/§4.1）。
		"GET /api/works/{workId}/issues",
		"POST /api/works/{workId}/issues",
		"GET /api/issues/{issueId}",
		"POST /api/issues/{issueId}/comments",
		"GET /api/works/{workId}/labels",
		"GET /api/me/issues",
		"POST /api/works/{workId}/reports",
		"GET /api/me/reports",
		"GET /api/admin/reports",
		"POST /api/admin/reports/{reportId}/decide",
		"POST /api/admin/issues/{issueId}/moderate",
		"GET /api/me/notifications",
		"POST /api/me/notifications/read",
		"GET /api/admin/mirror",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("server.go 缺少当前 P2 路由 %q", required)
		}
	}
}

// TestArchMCPToolNamesCurrentOnly 是 MCP 工具清单静态守卫：
// quality 工作流工具（todo/track/resolve）必须删除；report 工具保留；旧协议提示不出现。
func TestArchMCPToolNamesCurrentOnly(t *testing.T) {
	s := &Server{}
	names := map[string]bool{}
	for _, tool := range s.Tools() {
		names[tool.Name] = true
	}
	for _, forbidden := range []string{
		"yaji_list_feedback_todo",
		"yaji_track_feedback",
		"yaji_resolve_feedback",
		"yaji_dismiss_feedback",
		"yaji_submit_feedback",
		"yaji_list_my_feedback",
		// P2：旧 feedback 单条查询/驳回工具删除；yaji_submit_report 等保留名字但换新契约。
		"yaji_get_feedback",
		"yaji_dismiss_report",
	} {
		if names[forbidden] {
			t.Fatalf("MCP 不得再暴露旧反馈工具 %q", forbidden)
		}
	}
	for _, required := range []string{
		"yaji_list_issues", "yaji_get_issue", "yaji_list_issue_labels",
		"yaji_list_notifications", "yaji_mark_notification_read",
		"yaji_create_issue", "yaji_comment_issue", "yaji_update_issue",
		"yaji_manage_issue", "yaji_manage_issue_labels",
		"yaji_submit_report", "yaji_list_my_reports", "yaji_list_reports",
		"yaji_admin_decide_report", "yaji_admin_moderate_issue", "yaji_get_mirror_status",
	} {
		if !names[required] {
			t.Fatalf("MCP 必须暴露 P2 工具 %q", required)
		}
	}
	// 旧协议提示与旧反馈端点不残留。
	for _, file := range []string{"mcp_backend.go", "mcp_p1_tools.go", "mcp_p2_tools.go", "transfers.go"} {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("读取 %s 失败: %v", file, err)
		}
		for _, forbidden := range []string{"transfer_renewal_required", "field_removed", "/api/feedback/", "/api/me/feedback"} {
			if strings.Contains(string(src), forbidden) {
				t.Fatalf("%s 不得保留旧协议标识 %q", file, forbidden)
			}
		}
	}
}
