package api

import (
	"strings"
	"testing"

	"yaji/internal/auth"
)

// mcpContractScopes 是 docs/api-contract.md §10.9 规定的 P1 工具清单与 scope。
// P1 契约测试允许实现集合是 P1 契约集合的超集（P2 已删除旧 feedback 工具），
// 但契约要求的每个名字都必须存在、scope 必须一致，且已删除的旧名不得出现。
func mcpContractScopes() map[string]string {
	read := []string{
		"yaji_whoami", "yaji_search_works", "yaji_get_work", "yaji_get_version", "yaji_list_versions",
		"yaji_get_package", "yaji_resolve_package", "yaji_list_licenses", "yaji_get_work_stats",
		"yaji_get_operation", "yaji_list_my_works", "yaji_list_my_appeals",
	}
	social := []string{"yaji_like_work", "yaji_bookmark_work", "yaji_fork_version", "yaji_create_download_ticket"}
	publish := []string{
		"yaji_create_work", "yaji_set_work_settings", "yaji_set_work_tags", "yaji_set_work_visibility",
		"yaji_set_work_kind", "yaji_set_work_legal_defaults", "yaji_create_upload", "yaji_upload_part",
		"yaji_complete_upload", "yaji_create_version", "yaji_set_version_legal", "yaji_set_version_prerelease",
		"yaji_publish_version", "yaji_withdraw_version", "yaji_archive_work", "yaji_unarchive_work",
		"yaji_import_git_version", "yaji_record_version_evidence",
	}
	admin := []string{
		"yaji_admin_takedown_work", "yaji_admin_restore_work", "yaji_admin_takedown_version",
		"yaji_admin_restore_version", "yaji_list_appeals", "yaji_decide_appeal", "yaji_search_audit",
		"yaji_get_admin_moderation", "yaji_get_admin_overview",
	}
	manual := []string{"yaji_list_pending_approvals", "yaji_approve_action", "yaji_deny_action"}
	want := map[string]string{}
	for _, names := range []struct {
		scope string
		list  []string
	}{
		{auth.ScopeRead, read}, {auth.ScopeSocial, social}, {auth.ScopePublish, publish},
		{auth.ScopeAdmin, admin}, {auth.ScopeAdmin, manual},
	} {
		for _, name := range names.list {
			want[name] = names.scope
		}
	}
	return want
}

// isMCPReadTool 判断工具是否只读（只读工具不要求 idempotency_key）。
func isMCPReadTool(name string) bool {
	for _, prefix := range []string{"yaji_get", "yaji_list", "yaji_search", "yaji_resolve", "yaji_whoami"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// TestP1MCPToolContract 枚举 Tools() 断言：§10.9 名单齐全且 scope 一致、
// 已删除旧名不存在、无重名、schema 为对象、写工具带 idempotency_key、成功/失败 nextSteps 非空。
func TestP1MCPToolContract(t *testing.T) {
	s := &Server{}
	tools := s.Tools()
	if len(tools) < len(mcpContractScopes()) {
		t.Fatalf("Tools() 数量 %d 少于契约要求的 %d", len(tools), len(mcpContractScopes()))
	}
	type toolView struct {
		scope  string
		schema map[string]any
	}
	byName := map[string]toolView{}
	sensitive := map[string]bool{}
	removed := map[string]bool{
		"yaji_bookmark_version":       true, // §10.9：旧名删除，不保留别名
		"yaji_admin_withdraw_version": true, // 旧管理员撤回工具已由 yaji_admin_takedown_version 取代
	}
	for _, tool := range tools {
		if tool.Name == "" || strings.TrimSpace(tool.Description) == "" {
			t.Fatalf("工具缺少 name/description：%+v", tool)
		}
		if _, dup := byName[tool.Name]; dup {
			t.Fatalf("工具重名：%s", tool.Name)
		}
		if removed[tool.Name] {
			t.Fatalf("已删除的旧工具仍在 tools/list：%s", tool.Name)
		}
		if tool.InputSchema == nil || tool.InputSchema["type"] != "object" {
			t.Fatalf("%s inputSchema 必须是 JSON object：%v", tool.Name, tool.InputSchema)
		}
		switch tool.Scope {
		case auth.ScopeRead, auth.ScopeSocial, auth.ScopeFeedback, auth.ScopePublish, auth.ScopeAdmin:
		default:
			t.Fatalf("%s scope 非法：%q", tool.Name, tool.Scope)
		}
		byName[tool.Name] = toolView{scope: tool.Scope, schema: tool.InputSchema}
		if tool.Sensitive {
			sensitive[tool.Name] = true
		}
	}
	for name, scope := range mcpContractScopes() {
		got, ok := byName[name]
		if !ok {
			t.Fatalf("§10.9 要求工具缺失：%s", name)
		}
		if got.scope != scope {
			t.Fatalf("%s scope = %q，契约要求 %q", name, got.scope, scope)
		}
	}
	for name := range byName {
		if isMCPReadTool(name) {
			continue
		}
		// 敏感签发工具每次返回新短时凭据，明确不参与通用幂等/重放。
		if sensitive[name] {
			status := toolStatus(name, map[string]any{"status": "ok"})
			if steps := toolNextSteps(name, status); len(steps) == 0 {
				t.Fatalf("敏感写工具 %s 成功路径缺少 nextSteps", name)
			}
			continue
		}
		props, _ := byName[name].schema["properties"].(map[string]any)
		if _, ok := props["idempotency_key"]; !ok {
			t.Fatalf("写工具 %s 缺少 idempotency_key 属性", name)
		}
		status := toolStatus(name, map[string]any{"status": "ok"})
		if steps := toolNextSteps(name, status); len(steps) == 0 {
			t.Fatalf("写工具 %s 成功路径缺少 nextSteps", name)
		}
	}
	// 失败路径：§10.1 的错误码都必须给出可执行 nextSteps（不返回空）。
	for _, code := range []string{
		"invalid", "unauthorized", "forbidden", "not_found", "conflict", "rate_limited",
		"slug_taken", "slug_locked", "kind_mismatch", "kind_pending", "legal_confirmation_required",
		"license_conflict", "invalid_license", "no_stable_version", "no_prerelease",
		"version_not_found", "work_archived", "work_taken_down", "work_quarantined",
		"upload_incomplete", "upload_part_mismatch", "upload_expired", "idempotency_conflict",
	} {
		if steps := errorNextSteps(code); len(steps) == 0 {
			t.Fatalf("错误码 %s 的失败路径缺少 nextSteps", code)
		}
	}
}
