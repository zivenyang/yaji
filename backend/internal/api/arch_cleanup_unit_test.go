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
	} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("server.go 不得再注册旧路由 %q（旧协议不再兼容）", forbidden)
		}
	}
	for _, required := range []string{
		"/api/transfers/downloads/{token}",
		"POST /api/works/{workId}/feedback",
		"GET /api/me/feedback",
		"POST /api/feedback/{id}/dismiss",
		"GET /api/admin/reports",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("server.go 缺少当前 P1 路由 %q", required)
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
	} {
		if names[forbidden] {
			t.Fatalf("MCP 不得再暴露旧 quality 工作流工具 %q", forbidden)
		}
	}
	for _, required := range []string{
		"yaji_submit_report",
		"yaji_list_my_reports",
		"yaji_get_feedback",
		"yaji_list_reports",
		"yaji_dismiss_report",
	} {
		if !names[required] {
			t.Fatalf("MCP 必须保留 report/反馈读工具 %q", required)
		}
	}
	// 旧协议提示不残留。
	for _, file := range []string{"mcp_backend.go", "mcp_p1_tools.go", "transfers.go"} {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("读取 %s 失败: %v", file, err)
		}
		for _, forbidden := range []string{"transfer_renewal_required", "field_removed"} {
			if strings.Contains(string(src), forbidden) {
				t.Fatalf("%s 不得保留旧协议标识 %q", file, forbidden)
			}
		}
	}
}
