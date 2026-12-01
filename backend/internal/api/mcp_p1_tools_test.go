package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"yaji/internal/auth"
	"yaji/internal/model"
)

func p1TestActor() *auth.Actor {
	return &auth.Actor{User: model.User{ID: "usr_1", Role: "admin", Status: "active"}, AuthType: auth.AuthCookie}
}

// p1ExpectedScopes 是 task-23 要求的 21 个新增工具及 scope（docs/api-contract.md §10.9）。
func p1ExpectedScopes() map[string]string {
	return map[string]string{
		"yaji_get_package":             auth.ScopeRead,
		"yaji_resolve_package":         auth.ScopeRead,
		"yaji_list_licenses":           auth.ScopeRead,
		"yaji_get_work_stats":          auth.ScopeRead,
		"yaji_list_my_appeals":         auth.ScopeRead,
		"yaji_get_work_moderation":     auth.ScopeRead,
		"yaji_bookmark_work":           auth.ScopeSocial,
		"yaji_archive_work":            auth.ScopePublish,
		"yaji_unarchive_work":          auth.ScopePublish,
		"yaji_delete_work":             auth.ScopePublish,
		"yaji_set_work_slug":           auth.ScopePublish,
		"yaji_set_work_settings":       auth.ScopePublish,
		"yaji_set_work_kind":           auth.ScopePublish,
		"yaji_set_work_legal_defaults": auth.ScopePublish,
		"yaji_set_version_legal":       auth.ScopePublish,
		"yaji_set_version_prerelease":  auth.ScopePublish,
		"yaji_submit_appeal":           auth.ScopePublish,
		"yaji_admin_takedown_work":     auth.ScopeAdmin,
		"yaji_admin_restore_work":      auth.ScopeAdmin,
		"yaji_admin_takedown_version":  auth.ScopeAdmin,
		"yaji_admin_restore_version":   auth.ScopeAdmin,
		"yaji_list_appeals":            auth.ScopeAdmin,
		"yaji_decide_appeal":           auth.ScopeAdmin,
		"yaji_get_admin_moderation":    auth.ScopeAdmin,
		"yaji_list_admin_works":        auth.ScopeAdmin,
		"yaji_get_registry_health":     auth.ScopeAdmin,
		"yaji_feature_work":            auth.ScopeAdmin,
		"yaji_list_members":            auth.ScopeAdmin,
		"yaji_disable_member":          auth.ScopeAdmin,
		"yaji_enable_member":           auth.ScopeAdmin,
		"yaji_get_admin_overview":      auth.ScopeAdmin,
	}
}

// p1WriteTools 是有副作用的 P1 工具集合；admin 列表/总览只读，不需要幂等键。
var p1WriteTools = map[string]bool{
	"yaji_bookmark_work":           true,
	"yaji_archive_work":            true,
	"yaji_unarchive_work":          true,
	"yaji_delete_work":             true,
	"yaji_set_work_slug":           true,
	"yaji_set_work_settings":       true,
	"yaji_set_work_kind":           true,
	"yaji_set_work_legal_defaults": true,
	"yaji_set_version_legal":       true,
	"yaji_set_version_prerelease":  true,
	"yaji_admin_takedown_work":     true,
	"yaji_admin_restore_work":      true,
	"yaji_admin_takedown_version":  true,
	"yaji_admin_restore_version":   true,
	"yaji_decide_appeal":           true,
	"yaji_submit_appeal":           true,
	"yaji_feature_work":            true,
	"yaji_disable_member":          true,
	"yaji_enable_member":           true,
}

func TestP1ToolsDefinitions(t *testing.T) {
	s := &Server{}
	tools := s.P1Tools()
	want := p1ExpectedScopes()
	if len(tools) != len(want) {
		t.Fatalf("P1Tools 数量 = %d, want %d", len(tools), len(want))
	}
	seen := map[string]bool{}
	// s.Tools() 在 task-15 合并后 = 旧工具 + P1Tools()；这里只统计旧工具集合，
	// 断言 P1 工具不与旧定义重名（task-15 已删除旧 yaji_admin_takedown_version 定义）。
	existing := map[string]bool{}
	for _, tool := range s.Tools() {
		if _, isP1 := want[tool.Name]; !isP1 {
			existing[tool.Name] = true
		}
	}
	for _, tool := range tools {
		if tool.Name == "" || tool.Description == "" {
			t.Fatalf("工具定义缺少 name/description：%+v", tool)
		}
		if seen[tool.Name] {
			t.Fatalf("P1Tools 名称重复：%s", tool.Name)
		}
		seen[tool.Name] = true
		if existing[tool.Name] {
			t.Fatalf("P1 工具与旧 Tools() 名称冲突：%s", tool.Name)
		}
		scope, ok := want[tool.Name]
		if !ok {
			t.Fatalf("未预期的 P1 工具：%s", tool.Name)
		}
		if tool.Scope != scope {
			t.Fatalf("%s scope = %q, want %q", tool.Name, tool.Scope, scope)
		}
		if tool.InputSchema == nil || tool.InputSchema["type"] != "object" {
			t.Fatalf("%s inputSchema 必须是 JSON object：%v", tool.Name, tool.InputSchema)
		}
		props, ok := tool.InputSchema["properties"].(map[string]any)
		if !ok {
			t.Fatalf("%s inputSchema 缺少 properties", tool.Name)
		}
		if req, ok := tool.InputSchema["required"].([]string); ok {
			for _, field := range req {
				if _, exists := props[field]; !exists {
					t.Fatalf("%s required 字段 %q 不在 properties 中", tool.Name, field)
				}
			}
		}
		// 所有有副作用的工具都必须接受 idempotency_key（admin 只读列表类除外）。
		if p1WriteTools[tool.Name] {
			if _, ok := props["idempotency_key"]; !ok {
				t.Fatalf("写工具 %s 缺少 idempotency_key 属性", tool.Name)
			}
		}
	}
	for name := range want {
		if !seen[name] {
			t.Fatalf("缺少工具 %s", name)
		}
	}
}

func TestP1TakedownToolsRequireCategoryAndReason(t *testing.T) {
	s := &Server{}
	byName := map[string]mcpToolLike{}
	for _, tool := range s.P1Tools() {
		byName[tool.Name] = mcpToolLike{required: stringSlice(tool.InputSchema["required"]), props: tool.InputSchema["properties"].(map[string]any)}
	}
	for _, name := range []string{"yaji_admin_takedown_work", "yaji_admin_takedown_version"} {
		tool, ok := byName[name]
		if !ok {
			t.Fatalf("缺少 %s", name)
		}
		if !containsString(tool.required, "category") || !containsString(tool.required, "reason") {
			t.Fatalf("%s required 必须包含 category/reason：%v", name, tool.required)
		}
		reason, _ := tool.props["reason"].(map[string]any)
		if reason == nil || reason["minLength"] != 10 {
			t.Fatalf("%s reason 应有 minLength 10：%v", name, tool.props["reason"])
		}
		category, _ := tool.props["category"].(map[string]any)
		enum, _ := category["enum"].([]string)
		if len(enum) != 10 {
			t.Fatalf("%s category 枚举应有 10 类：%v", name, category["enum"])
		}
	}
}

type mcpToolLike struct {
	required []string
	props    map[string]any
}

func stringSlice(v any) []string {
	switch list := v.(type) {
	case []string:
		return list
	case []any:
		out := make([]string, 0, len(list))
		for _, item := range list {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func containsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

func TestP1ToolNextStepsAndStatus(t *testing.T) {
	for name := range p1ExpectedScopes() {
		if steps := P1ToolNextSteps(name, "ok"); len(steps) == 0 {
			t.Fatalf("%s 成功路径 nextSteps 不能为空", name)
		}
		if status := P1ToolStatus(name, map[string]any{}); status == "" {
			t.Fatalf("%s 状态映射不能为空", name)
		}
	}
	if status := P1ToolStatus("yaji_admin_takedown_work", map[string]any{"status": "taken_down"}); status != "taken_down" {
		t.Fatalf("body.status 应优先：%q", status)
	}
	if steps := P1ToolNextSteps("unknown_tool", "ok"); len(steps) != 0 {
		t.Fatalf("未知工具不应返回 P1 nextSteps：%v", steps)
	}
}

func TestP1ErrorNextSteps(t *testing.T) {
	for _, code := range []string{
		"no_stable_version", "no_prerelease", "kind_pending", "kind_mismatch",
		"legal_confirmation_required", "license_conflict", "slug_taken", "slug_locked",
		"work_archived", "work_taken_down", "work_published_immutable", "no_published_version",
		"field_removed", "invalid_state",
	} {
		if steps := P1ErrorNextSteps(code); len(steps) == 0 {
			t.Fatalf("%s 失败路径 nextSteps 不能为空", code)
		}
	}
	if steps := P1ErrorNextSteps("unknown_code"); len(steps) != 0 {
		t.Fatalf("未知错误码不应返回 P1 nextSteps：%v", steps)
	}
}

func TestDispatchP1ToolUnknown(t *testing.T) {
	s := &Server{}
	_, _, _, handled := s.DispatchP1Tool(httptest.NewRequest(http.MethodPost, "/", nil), p1TestActor(), "yaji_unknown", json.RawMessage(`{}`))
	if handled {
		t.Fatalf("未知工具应 handled=false，交回旧 dispatch")
	}
}

func TestDispatchP1ToolValidation(t *testing.T) {
	s := &Server{}
	actor := p1TestActor()
	tests := []struct {
		name string
		args string
	}{
		{"yaji_get_package", `{"owner":"linjian"}`},
		{"yaji_resolve_package", `{"owner":"linjian","slug":"weekly-notes"}`},
		{"yaji_get_work_stats", `{}`},
		{"yaji_bookmark_work", `{}`},
		{"yaji_archive_work", `{}`},
		{"yaji_set_work_settings", `{"workId":"wk_1"}`},
		{"yaji_set_work_kind", `{"workId":"wk_1"}`},
		{"yaji_set_work_legal_defaults", `{"workId":"wk_1"}`},
		{"yaji_set_version_legal", `{"workId":"wk_1","versionId":"ver_1"}`},
		{"yaji_set_version_prerelease", `{"workId":"wk_1","versionId":"ver_1"}`},
		{"yaji_admin_takedown_work", `{"workId":"wk_1"}`},
		{"yaji_admin_restore_work", `{"workId":"wk_1"}`},
		{"yaji_admin_takedown_version", `{"workId":"wk_1","versionId":"ver_1"}`},
		{"yaji_admin_restore_version", `{"workId":"wk_1","versionId":"ver_1"}`},
		{"yaji_decide_appeal", `{"appealId":"apl_1"}`},
		{"yaji_get_work_moderation", `{}`},
		{"yaji_submit_appeal", `{"workId":"wk_1"}`},
		{"yaji_feature_work", `{"workId":"wk_1"}`},
		{"yaji_disable_member", `{"userId":"usr_1"}`},
		{"yaji_enable_member", `{"userId":"usr_1"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/", nil)
			_, _, te, handled := s.DispatchP1Tool(r, actor, tt.name, json.RawMessage(tt.args))
			if !handled {
				t.Fatalf("%s 应 handled=true", tt.name)
			}
			if te == nil || te.Code != "invalid_params" {
				t.Fatalf("%s 缺参应返回 invalid_params，got %+v", tt.name, te)
			}
			if len(te.NextSteps) == 0 {
				t.Fatalf("%s 参数错误 nextSteps 不能为空", tt.name)
			}
		})
	}
}

func TestDispatchP1ToolUnauthorized(t *testing.T) {
	s := &Server{}
	_, _, te, handled := s.DispatchP1Tool(httptest.NewRequest(http.MethodGet, "/", nil), nil, "yaji_list_licenses", nil)
	if !handled || te == nil || te.Code != "unauthorized" {
		t.Fatalf("无 actor 应返回 unauthorized，got handled=%v te=%+v", handled, te)
	}
}

func TestDispatchP1ToolForwardsToMux(t *testing.T) {
	// 只验证已知工具会发起内部调用（mux 为空 → 真实 404），不伪造成功。
	s := &Server{Cfg: nil, mux: http.NewServeMux()}
	r := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(context.Background())
	status, _, te, handled := s.DispatchP1Tool(r, p1TestActor(), "yaji_list_licenses", json.RawMessage(`{}`))
	if !handled {
		t.Fatalf("yaji_list_licenses 应 handled=true")
	}
	if te != nil {
		t.Fatalf("内部调用不应返回 ToolError：%+v", te)
	}
	if status != http.StatusNotFound {
		t.Fatalf("未注册路由时应保留真实 404，got %d", status)
	}
}
