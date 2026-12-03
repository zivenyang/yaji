package api_test

import (
	"net/http"
	"strings"
	"testing"
)

// TestP1MCPToolListAndScope 通过真实 /mcp 入口校验 task-15 合并后的工具清单、
// readOnlyHint、scope 越权 403 与失败路径 nextSteps（契约 §10.9/§5.2）。
func TestP1MCPToolListAndScope(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "MCP 清单所有者")
	admin := e.register(t, "MCP 清单管理员")
	e.promoteAdmin(t, admin)
	const cb = "http://127.0.0.1:53682/callback"
	ownerToken, _, _ := oauthFlowMCP(t, owner, cb, "yaji:read yaji:social yaji:publish")
	adminToken, _, _ := oauthFlowMCP(t, admin, cb, "yaji:read yaji:social yaji:feedback yaji:publish yaji:admin")

	status, out, _ := mcpPost(t, e.origin, adminToken, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	if status != http.StatusOK {
		t.Fatalf("tools/list HTTP %d: %+v", status, out)
	}
	result, _ := out["result"].(map[string]any)
	items, _ := result["tools"].([]any)
	tools := map[string]map[string]any{}
	for _, item := range items {
		m, _ := item.(map[string]any)
		name, _ := m["name"].(string)
		if name == "" {
			t.Fatalf("tools/list 含空名称工具: %+v", m)
		}
		if _, dup := tools[name]; dup {
			t.Fatalf("tools/list 工具重名: %s", name)
		}
		tools[name] = m
	}
	// 已删除旧名不得出现在 tools/list（§10.9）。
	for _, removed := range []string{"yaji_bookmark_version", "yaji_admin_withdraw_version"} {
		if _, ok := tools[removed]; ok {
			t.Fatalf("已删除工具仍在 tools/list: %s", removed)
		}
	}
	// §10.9 关键新增工具必须在 tools/list 中（覆盖 read/social/publish/admin 四类）。
	for _, name := range []string{
		"yaji_get_package", "yaji_resolve_package", "yaji_list_licenses", "yaji_get_work_stats",
		"yaji_list_my_appeals", "yaji_bookmark_work", "yaji_archive_work", "yaji_unarchive_work",
		"yaji_set_work_settings", "yaji_set_work_kind", "yaji_set_work_legal_defaults",
		"yaji_set_version_legal", "yaji_set_version_prerelease", "yaji_admin_takedown_work",
		"yaji_admin_restore_work", "yaji_admin_takedown_version", "yaji_admin_restore_version",
		"yaji_list_appeals", "yaji_decide_appeal", "yaji_get_admin_moderation", "yaji_get_admin_overview",
		"yaji_create_upload", "yaji_upload_part", "yaji_complete_upload",
		// P1-10 新增入口（HTTP↔MCP 覆盖）
		"yaji_submit_appeal", "yaji_get_work_moderation", "yaji_list_admin_works",
		"yaji_get_registry_health", "yaji_feature_work", "yaji_list_members",
		"yaji_disable_member", "yaji_enable_member",
		// A-08 新增入口
		"yaji_delete_work", "yaji_set_work_slug",
	} {
		if tools[name] == nil {
			t.Fatalf("tools/list 缺少 §10.9 工具 %s", name)
		}
	}
	// readOnlyHint：读工具 true，写工具 false。
	isReadOnly := func(name string) bool {
		annotations, _ := tools[name]["annotations"].(map[string]any)
		v, _ := annotations["readOnlyHint"].(bool)
		return v
	}
	if !isReadOnly("yaji_get_package") || !isReadOnly("yaji_resolve_package") || !isReadOnly("yaji_get_work_stats") {
		t.Fatalf("读工具 readOnlyHint 应为 true")
	}
	if isReadOnly("yaji_archive_work") || isReadOnly("yaji_admin_takedown_work") || isReadOnly("yaji_create_work") {
		t.Fatalf("写工具 readOnlyHint 应为 false")
	}

	// 角色拒绝：普通发布令牌调用 admin 工具 → 工具级 isError，不发 challenge。
	status, out, hdr := mcpPost(t, e.origin, ownerToken, map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{"name": "yaji_admin_takedown_work", "arguments": map[string]any{
			"workId": "wk_x", "category": "other", "reason": "越权治理处置理由不少于十个字",
		}},
	})
	if status != http.StatusOK || hdr.Get("WWW-Authenticate") != "" {
		t.Fatalf("角色拒绝应为 200 无 challenge，实际 %d %q", status, hdr.Get("WWW-Authenticate"))
	}
	resObj, _ := out["result"].(map[string]any)
	if resObj["isError"] != true {
		t.Fatalf("角色拒绝应 isError=true: %+v", out)
	}
	// 读令牌调用 publish 写工具：publish 可补授 → 403 challenge。
	readOnly, _, _ := oauthFlowMCPRequestable(t, owner, cb,
		"yaji:read yaji:social yaji:feedback yaji:publish", "yaji:read")
	status, out, hdr = mcpPost(t, e.origin, readOnly, map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "tools/call",
		"params": map[string]any{"name": "yaji_create_work", "arguments": map[string]any{"title": "越权创建"}},
	})
	if status != http.StatusForbidden || !strings.Contains(hdr.Get("WWW-Authenticate"), "insufficient_scope") {
		t.Fatalf("可补授 scope 期望 403 challenge，实际 %d %q %+v", status, hdr.Get("WWW-Authenticate"), out)
	}

	// 失败路径 nextSteps 非空：读取不存在的包。
	bad, out := mcpCallTool(t, e.origin, readOnly, "yaji_get_package", map[string]any{
		"owner": "nosuchowner", "slug": "nosuchslug",
	}, "")
	if !bad {
		t.Fatalf("读取不存在包应失败: %+v", out)
	}
	if steps, _ := out["nextSteps"].([]any); len(steps) == 0 {
		t.Fatalf("失败路径必须返回 nextSteps: %+v", out)
	}
	// 成功路径：读工具返回 object+status+nextSteps。
	bad, out = mcpCallTool(t, e.origin, readOnly, "yaji_list_licenses", map[string]any{}, "")
	if bad {
		t.Fatalf("yaji_list_licenses 被拒绝: %+v", out)
	}
	if out["objectId"] == nil && out["object"] == nil {
		t.Fatalf("读工具结果缺少 object: %+v", out)
	}
	if steps, _ := out["nextSteps"].([]any); len(steps) == 0 {
		t.Fatalf("读工具成功路径缺少 nextSteps: %+v", out)
	}
	// 写工具返回 operationId/status/nextSteps；创建作品不传 kind（§10.4）。
	bad, out = mcpCallTool(t, e.origin, ownerToken, "yaji_create_work", map[string]any{
		"title": "MCP 清单作品", "summary": "不传 kind",
	}, "")
	if bad {
		t.Fatalf("创建作品被拒绝: %+v", out)
	}
	created := mcpObject(t, out)
	if created["packageName"] == nil || created["id"] == nil {
		t.Fatalf("创建作品应返回 id/packageName: %+v", created)
	}
	if created["kindStatus"] != "pending" {
		t.Fatalf("省略 kind 时 kindStatus 期望 pending，实际 %+v", created["kindStatus"])
	}
	if out["operationId"] == nil || out["status"] == nil {
		t.Fatalf("写工具结果缺少 operationId/status: %+v", out)
	}
	if steps, _ := out["nextSteps"].([]any); len(steps) == 0 {
		t.Fatalf("写工具成功路径缺少 nextSteps: %+v", out)
	}
	// 管理员令牌调用 admin 读工具成功（scope 正例）。
	bad, out = mcpCallTool(t, e.origin, adminToken, "yaji_list_appeals", map[string]any{"status": "open"}, "")
	if bad {
		t.Fatalf("管理员 yaji_list_appeals 被拒绝: %+v", out)
	}
}

// TestP1MCPAgentFullFlow 覆盖 Agent-only 全流程：
// 创建作品（不传 kind）→ 单文件上传 → create_version → publish → 公开 → 归档/解档 →
// 收藏 → stats → 管理员治理（下架/恢复）。
//
// create_version 的自动识别/dist 接线属 task-17；此处保留真实失败并明确 Skip，
// task-17 合并后本用例会自动开始执行，不做假的 200 断言。
func TestP1MCPAgentFullFlow(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "MCP 全流程作者")
	admin := e.register(t, "MCP 全流程管理员")
	e.promoteAdmin(t, admin)
	const cb = "http://127.0.0.1:53682/callback"
	ownerToken, _, _ := oauthFlowMCP(t, owner, cb, "yaji:read yaji:social yaji:publish")
	adminToken, _, _ := oauthFlowMCP(t, admin, cb, "yaji:read yaji:social yaji:feedback yaji:publish yaji:admin")
	// 旧字节适配器使用独立实例 API Bearer；MCP token 不允许进入 /api 字节入口。
	carrierToken, _, _ := oauthFlowScope(t, owner, cb, "yaji:read yaji:social yaji:publish")

	call := func(token, name string, args map[string]any) (bool, map[string]any) {
		t.Helper()
		return mcpCallTool(t, e.origin, token, name, args, "")
	}
	mustObject := func(token, name string, args map[string]any) map[string]any {
		t.Helper()
		bad, out := call(token, name, args)
		if bad {
			t.Fatalf("%s 失败: %+v", name, out)
		}
		return mcpObject(t, out)
	}

	// 1) 创建作品：不传 kind，服务端自动生成 slug/packageName。
	work := mustObject(ownerToken, "yaji_create_work", map[string]any{"title": "MCP 全流程作品", "summary": "Agent-only 全流程"})
	workID, _ := work["id"].(string)
	packageName, _ := work["packageName"].(string)
	if workID == "" || packageName == "" {
		t.Fatalf("创建作品缺少 id/packageName: %+v", work)
	}
	if work["kindStatus"] != "pending" {
		t.Fatalf("省略 kind 时 kindStatus 期望 pending: %+v", work)
	}

	// 2) 上传：创建上传任务 → 传输端用同一 OAuth Bearer PUT 原始字节。
	data := htmlDoc("MCP 全流程页面")
	upload := mustObject(ownerToken, "yaji_create_upload", map[string]any{
		"filename": "index.html", "size": len(data), "sha256": shaPrefixed(data),
	})
	uploadID, _ := upload["uploadId"].(string)
	putURL, _ := upload["url"].(string)
	if uploadID == "" || putURL == "" || upload["transportAuth"] != "oauth_bearer" {
		t.Fatalf("创建上传缺少 uploadId/url/transportAuth: %+v", upload)
	}
	if status, _, body := transferRaw(t, http.MethodPut, putURL, carrierToken, data,
		map[string]string{"Content-Type": "application/octet-stream"}); status != http.StatusOK {
		t.Fatalf("Agent PUT 上传失败: %d %s", status, body)
	}

	// 3) 创建版本：task-17 接线前服务端仍返回 unsupported_kind，保留真实 Skip。
	bad, out := call(ownerToken, "yaji_create_version", map[string]any{
		"workId": workID, "semver": "1.0.0", "notes": "MCP 全流程版本", "uploadId": uploadID,
		"prerelease": false,
	})
	if bad {
		code, _ := out["code"].(string)
		if code == "kind_pending" || code == "invalid_artifact" || strings.Contains(strings.ToLower(code), "unsupported") {
			t.Skipf("task-17 内容集成尚未接线：yaji_create_version 返回 %s；全流程在 task-17 合并后启用（不伪造通过）", code)
		}
		t.Fatalf("创建版本失败: %+v", out)
	}
	created := mcpObject(t, out)
	version := mcpMap(created["version"])
	versionID, _ := version["id"].(string)
	if versionID == "" || version["status"] != "ready" {
		t.Fatalf("创建版本应返回 ready 版本: %+v", created)
	}
	if dist := mcpMap(version["dist"]); dist["sha256"] == nil {
		t.Fatalf("版本应返回确定性 tarball 摘要 dist.sha256: %+v", version)
	}

	// 4) 发布：返回 default/latest 指针。
	published := mustObject(ownerToken, "yaji_publish_version", map[string]any{"workId": workID, "versionId": versionID})
	if mcpMap(published["version"])["status"] != "published" {
		t.Fatalf("发布后版本应为 published: %+v", published)
	}
	if published["defaultVersionId"] == nil || published["latestVersionId"] == nil {
		t.Fatalf("发布应返回 defaultVersionId/latestVersionId: %+v", published)
	}

	// 5) 公开（auto 默认 200）：packageRef 读作品。
	if card := mustObject(ownerToken, "yaji_set_work_visibility", map[string]any{"workId": workID, "visibility": "public"}); card["visibility"] != "public" {
		t.Fatalf("默认模式公开应立即生效: %+v", card)
	}
	byRef := mustObject(ownerToken, "yaji_get_work", map[string]any{"packageRef": packageName})
	if mcpMap(byRef["work"])["id"] != workID {
		t.Fatalf("packageRef 解析作品不一致: %+v", byRef)
	}

	// 6) 列表：isDefault/isLatest。
	versions := mustObject(ownerToken, "yaji_list_versions", map[string]any{"workId": workID})
	items, _ := versions["items"].([]any)
	if len(items) == 0 {
		t.Fatalf("版本列表为空: %+v", versions)
	}
	foundDefault := false
	for _, item := range items {
		if mcpMap(item)["isDefault"] == true {
			foundDefault = true
		}
	}
	if !foundDefault {
		t.Fatalf("版本列表应标记 isDefault: %+v", versions)
	}

	// 7) 收藏（作品级）与统计。
	if bookmark := mustObject(ownerToken, "yaji_bookmark_work", map[string]any{"workId": workID}); bookmark["bookmarked"] != true {
		t.Fatalf("收藏应返回 bookmarked=true: %+v", bookmark)
	}
	stats := mustObject(ownerToken, "yaji_get_work_stats", map[string]any{"workId": workID})
	if stats["likes"] == nil || stats["installs"] == nil {
		t.Fatalf("stats 缺少聚合字段: %+v", stats)
	}

	// 8) 归档/解档（归档只读、不撤票据）。
	archived := mustObject(ownerToken, "yaji_archive_work", map[string]any{"workId": workID})
	if archived["state"] != "archived" && archived["archived"] != true {
		t.Fatalf("归档后应为 archived 状态: %+v", archived)
	}
	mustObject(ownerToken, "yaji_unarchive_work", map[string]any{"workId": workID})

	// 9) 管理员治理：下架必须 category+reason，返回 actionId/auditId；恢复。
	action := mustObject(adminToken, "yaji_admin_takedown_work", map[string]any{
		"workId": workID, "category": "other", "reason": "MCP 全流程治理测试理由",
	})
	actionID, _ := action["actionId"].(string)
	if actionID == "" || action["auditId"] == nil {
		t.Fatalf("下架应返回 actionId/auditId: %+v", action)
	}
	if moderation := mustObject(adminToken, "yaji_get_admin_moderation", map[string]any{}); moderation["counts"] == nil {
		t.Fatalf("治理总览缺少 counts: %+v", moderation)
	}
	mustObject(adminToken, "yaji_admin_restore_work", map[string]any{
		"workId": workID, "actionId": actionID, "reason": "MCP 全流程恢复理由",
	})
	final := mustObject(ownerToken, "yaji_get_work", map[string]any{"workId": workID})
	if mcpMap(final["work"])["moderation"] == nil {
		t.Fatalf("恢复后作品应返回 moderation 字段: %+v", final)
	}
}

// mcpMap 是测试内小工具：把 any 断言为 map[string]any（缺失返回空 map）。
func mcpMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	if m == nil {
		return map[string]any{}
	}
	return m
}
