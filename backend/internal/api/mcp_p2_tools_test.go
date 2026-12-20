package api

// P2 MCP 工具定义/状态/nextSteps 单元测试（无 DB）：保证与 plan §5 的工具
// 名称、scope、schema、错误提示映射一致，且不再暴露旧 feedback 工具。

import (
	"net/http/httptest"
	"strings"
	"testing"

	"yaji/internal/auth"
	"yaji/internal/model"
)

func p2ToolScopeMap() map[string]string {
	return map[string]string{
		"yaji_list_my_issues":               auth.ScopeRead,
		"yaji_list_issues":                  auth.ScopeRead,
		"yaji_get_issue":                    auth.ScopeRead,
		"yaji_list_issue_labels":            auth.ScopeRead,
		"yaji_list_notifications":           auth.ScopeRead,
		"yaji_get_notification_preferences": auth.ScopeRead,
		"yaji_set_notification_preferences": auth.ScopeSocial,
		"yaji_mark_notification_read":       auth.ScopeRead,
		"yaji_list_my_reports":              auth.ScopeRead,
		"yaji_create_issue":                 auth.ScopeFeedback,
		"yaji_comment_issue":                auth.ScopeFeedback,
		"yaji_update_issue":                 auth.ScopeFeedback,
		"yaji_submit_report":                auth.ScopeFeedback,
		"yaji_manage_issue":                 auth.ScopePublish,
		"yaji_manage_issue_labels":          auth.ScopePublish,
		"yaji_list_reports":                 auth.ScopeAdmin,
		"yaji_admin_decide_report":          auth.ScopeAdmin,
		"yaji_admin_moderate_issue":         auth.ScopeAdmin,
		"yaji_get_mirror_status":            auth.ScopeAdmin,
	}
}

func TestP2ToolsDefinition(t *testing.T) {
	s := &Server{}
	tools := s.P2Tools()
	want := p2ToolScopeMap()
	if len(tools) != len(want) {
		t.Fatalf("P2 工具数量与清单不符，实际 tools=%d want=%d", len(tools), len(want))
	}
	seen := map[string]bool{}
	for _, tool := range tools {
		if seen[tool.Name] {
			t.Fatalf("P2 工具重名: %s", tool.Name)
		}
		seen[tool.Name] = true
		scope, ok := want[tool.Name]
		if !ok {
			t.Fatalf("P2 出现未冻结工具 %q", tool.Name)
		}
		if tool.Scope != scope {
			t.Fatalf("%s scope=%q，契约要求 %q", tool.Name, tool.Scope, scope)
		}
		if strings.TrimSpace(tool.Description) == "" {
			t.Fatalf("%s 缺少描述", tool.Name)
		}
		if tool.InputSchema == nil || tool.InputSchema["type"] != "object" {
			t.Fatalf("%s inputSchema 必须是 object: %v", tool.Name, tool.InputSchema)
		}
	}
	for name := range want {
		if !seen[name] {
			t.Fatalf("缺少 P2 工具 %s", name)
		}
	}
	// 全量 Tools() 不得重名（P1/P2/旧工具接线后）。
	all := s.Tools()
	names := map[string]bool{}
	for _, tool := range all {
		if names[tool.Name] {
			t.Fatalf("Tools() 出现重名工具 %s", tool.Name)
		}
		names[tool.Name] = true
	}
}

func TestP2ToolsIdempotencyKeyAndNextSteps(t *testing.T) {
	s := &Server{}
	for _, tool := range s.P2Tools() {
		// 只读工具不要求 idempotency_key；写工具必须有（mark_notification_read 也是写）。
		props, _ := tool.InputSchema["properties"].(map[string]any)
		if !tool.ReadOnly {
			if _, ok := props["idempotency_key"]; !ok {
				t.Fatalf("写工具 %s 缺少 idempotency_key 属性", tool.Name)
			}
		}
		status := toolStatus(tool.Name, map[string]any{"status": "ok"})
		if status == "" {
			t.Fatalf("%s 缺少对外 status", tool.Name)
		}
		if steps := toolNextSteps(tool.Name, status); len(steps) == 0 {
			t.Fatalf("%s 成功路径缺少 nextSteps", tool.Name)
		}
	}
}

func TestP2ToolStatusMapping(t *testing.T) {
	cases := []struct {
		name string
		body map[string]any
		want string
	}{
		{"yaji_create_issue", map[string]any{}, "open"},
		{"yaji_submit_report", map[string]any{}, "open"},
		{"yaji_comment_issue", map[string]any{}, "commented"},
		{"yaji_update_issue", map[string]any{}, "updated"},
		{"yaji_mark_notification_read", map[string]any{}, "read"},
		{"yaji_manage_issue", map[string]any{}, "ok"},
		{"yaji_manage_issue_labels", map[string]any{}, "ok"},
		{"yaji_get_mirror_status", map[string]any{}, "ok"},
		{"yaji_admin_decide_report", map[string]any{"report": map[string]any{"status": "dismissed"}}, "dismissed"},
	}
	for _, tc := range cases {
		if got := toolStatus(tc.name, tc.body); got != tc.want {
			t.Fatalf("%s status=%q，期望 %q", tc.name, got, tc.want)
		}
	}
}

func TestP2ErrorNextStepsCoverage(t *testing.T) {
	for _, code := range []string{
		"unauthorized", "insufficient_scope", "forbidden", "issue_not_found", "comment_not_found",
		"report_not_found", "issue_locked", "issues_disabled", "report_not_open", "work_archived",
		"work_taken_down", "work_quarantined", "rate_limited", "invalid_cursor", "invalid",
		"invalid_state", "origin_unavailable", "mirror_integrity_error", "method_not_allowed",
		"invalid_mirror_token",
	} {
		if steps := P2ErrorNextSteps(code); len(steps) == 0 {
			t.Fatalf("错误码 %s 缺少可执行 nextSteps", code)
		}
		if steps := errorNextSteps(code); len(steps) == 0 {
			t.Fatalf("errorNextSteps(%s) 返回空（P2 分支未接线）", code)
		}
	}
}

func TestDispatchP2ToolHandledContract(t *testing.T) {
	// 非 P2 工具必须 handled=false，交回 P1/旧 dispatch。
	req := httptest.NewRequest("GET", "/mcp", nil)
	actor := &auth.Actor{User: model.User{ID: "usr_1", Role: "member"}, AuthType: auth.AuthCookie}
	if _, _, _, handled := (&Server{}).DispatchP2Tool(req, actor, "yaji_get_work", nil); handled {
		t.Fatal("非 P2 工具不能由 DispatchP2Tool 接管")
	}
	// 未认证：P2 工具族统一 unauthorized 且 handled=true。
	_, _, terr, handled := (&Server{}).DispatchP2Tool(req, nil, "yaji_list_issues", nil)
	if !handled || terr == nil || terr.Code != "unauthorized" {
		t.Fatalf("未认证 P2 工具应 handled=true + unauthorized: handled=%v terr=%+v", handled, terr)
	}
	// 缺参：P2 工具 handled=true + invalid_params（不落到 HTTP）。
	_, _, terr, handled = (&Server{}).DispatchP2Tool(req, actor, "yaji_list_issues", []byte(`{}`))
	if !handled || terr == nil || terr.Code != "invalid_params" {
		t.Fatalf("缺参应 invalid_params: handled=%v terr=%+v", handled, terr)
	}
}

func TestP2ToolStatusMirrorUnconfigured(t *testing.T) {
	if got := P2ToolStatus("yaji_get_mirror_status", map[string]any{"configured": false}); got != "unconfigured" {
		t.Fatalf("未配置镜像状态 = %q，期望 unconfigured", got)
	}
	if got := P2ToolStatus("yaji_get_mirror_status", map[string]any{"configured": true, "healthy": false}); got != "unhealthy" {
		t.Fatalf("不健康镜像状态 = %q，期望 unhealthy", got)
	}
	steps := P2ToolNextSteps("yaji_get_mirror_status", "unconfigured")
	if len(steps) == 0 || !strings.Contains(steps[0], "YAJI_MIRROR_STATUS_URL") {
		t.Fatalf("未配置镜像 nextSteps 不可执行: %v", steps)
	}
}
