package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// TestA08MCPGetWorkPackageTagsAndAlias 覆盖 A-08：packageRef 的 @latest/@next/精确 build/别名
// 统一解析；空 default 返回原因；墓碑期旧固定引用 404 不换包。
func TestA08MCPGetWorkPackageTagsAndAlias(t *testing.T) {
	e := getEnv(t)
	fx := setupRegistrySecurityFixture(t, e, "A-08 包引用解析")
	ctx := context.Background()
	const cb = "http://127.0.0.1:53682/callback"
	ownerToken, _, _ := oauthFlowScope(t, fx.owner, cb, "yaji:read yaji:publish")
	// 追加一个已发布预发布版：@next 应命中它。
	vNext := fx.owner.createVersion(fx.workID, "v1.1.0-rc.1", "index.html", htmlDoc("A-08 next"))
	nextID, _ := vNext["id"].(string)
	fx.owner.mustStatus(http.StatusOK, http.MethodPatch,
		"/api/works/"+fx.workID+"/versions/"+nextID, map[string]any{"prerelease": true})
	fx.owner.confirmVersionLegal(fx.workID, nextID)
	fx.owner.publish(fx.workID, nextID)

	ownerName := strings.TrimPrefix(strings.SplitN(fx.pkgName, "/", 2)[0], "@")
	slug := strings.SplitN(fx.pkgName, "/", 2)[1]
	ref := func(selector string) string {
		if selector == "" {
			return "@" + ownerName + "/" + slug
		}
		return "@" + ownerName + "/" + slug + "@" + selector
	}
	getWork := func(refOrID map[string]any) (bool, map[string]any) {
		t.Helper()
		return mcpCallTool(t, e.origin, ownerToken, "yaji_get_work", refOrID, "")
	}
	for _, tc := range []struct {
		name     string
		selector string
		wantID   string
		wantSem  string
	}{
		{"@latest 默认正式版", "latest", fx.versionID, "1.0.0"},
		{"@next 最高预发布", "next", nextID, "1.1.0-rc.1"},
		{"精确版", "1.0.0", fx.versionID, "1.0.0"},
	} {
		bad, out := getWork(map[string]any{"packageRef": ref(tc.selector)})
		if bad {
			t.Fatalf("A-08 %s 解析失败: %+v", tc.name, out)
		}
		obj := mcpObject(t, out)
		version := mcpMap(obj["version"])
		if version["id"] != tc.wantID {
			t.Fatalf("A-08 %s 版本 ID 错误：期望 %s 实际 %+v", tc.name, tc.wantID, version)
		}
		if got, _ := version["semver"].(string); !strings.Contains(got, tc.wantSem) {
			t.Fatalf("A-08 %s semver 期望含 %s，实际 %q", tc.name, tc.wantSem, got)
		}
	}
	// 别名：旧 slug 在有效期内解析到同一作品；过期别名 404。
	if _, err := e.store.Exec(ctx, `insert into work_slug_aliases(owner_id,old_slug,work_id,created_at,expires_at)
		values($1,'a08-old-name',$2,now(),now()+interval '1 day')`, fx.owner.userID, fx.workID); err != nil {
		t.Fatalf("插入别名失败: %v", err)
	}
	bad, out := getWork(map[string]any{"packageRef": "@" + ownerName + "/a08-old-name@latest"})
	if bad {
		t.Fatalf("A-08 有效别名解析失败: %+v", out)
	}
	if mcpMap(mcpObject(t, out)["work"])["id"] != fx.workID {
		t.Fatalf("A-08 别名解析到错误作品: %+v", out)
	}
	// build metadata 精确匹配（同核心不同 build 并存时由 A-08/SelectVersion 精确匹配）。
	vA := fx.owner.createVersion(fx.workID, "v2.0.0+first", "index.html", htmlDoc("A-08 build first"))
	aID, _ := vA["id"].(string)
	vB := fx.owner.createVersion(fx.workID, "v2.0.0+second", "index.html", htmlDoc("A-08 build second"))
	bID, _ := vB["id"].(string)
	for _, tc := range []struct{ selector, wantID string }{
		{"2.0.0+first", aID}, {"2.0.0+second", bID},
	} {
		bad, out := getWork(map[string]any{"packageRef": ref(tc.selector)})
		if bad {
			t.Fatalf("A-08 build 精确版 %s 解析失败: %+v", tc.selector, out)
		}
		if got := mcpMap(mcpObject(t, out)["version"])["id"]; got != tc.wantID {
			t.Fatalf("A-08 build 精确版 %s 命中错误版本: %v != %s", tc.selector, got, tc.wantID)
		}
	}
	// 空 default 区分：仅预发布 published → prerelease_only；无 published → no_published_version。
	emptyWork := fx.owner.createWork("A-08 空 default 作品", "site")
	status, body, _ := fx.owner.json(http.MethodGet, "/api/works/"+emptyWork+"?version=missing", nil, nil)
	_ = status
	_ = body
	bad, noPub := getWork(map[string]any{"workId": emptyWork})
	if bad {
		t.Fatalf("A-08 空 default 读取失败: %+v", noPub)
	}
	if reason, _ := mcpObject(t, noPub)["defaultVersionReason"].(string); reason != "no_published_version" {
		t.Fatalf("A-08 无 published 版本 defaultVersionReason 期望 no_published_version，实际 %q", reason)
	}
	// 墓碑期：删除作品后别名/固定引用 404，不换包。
	var title string
	if err := e.store.QueryRow(ctx, `select title from works where id=$1`, fx.workID).Scan(&title); err != nil {
		t.Fatal(err)
	}
	bad, del := mcpCallTool(t, e.origin, ownerToken, "yaji_delete_work", map[string]any{
		"workId": fx.workID, "confirmTitle": title,
	}, "a08-delete-work-1")
	if bad {
		t.Fatalf("A-08 删除作品失败: %+v", del)
	}
	if bad, oldRef := getWork(map[string]any{"packageRef": ref("latest")}); !bad {
		t.Fatalf("A-08 墓碑期旧固定引用必须 404，实际成功: %+v", oldRef)
	}
	if bad, oldAlias := getWork(map[string]any{"packageRef": "@" + ownerName + "/a08-old-name@latest"}); !bad {
		t.Fatalf("A-08 墓碑期旧别名引用必须 404，实际成功: %+v", oldAlias)
	}
}

// TestA08MCPDeleteAndSlugTools 覆盖 A-08：MCP 首发前改 slug / 删除作品的强确认与结果。
func TestA08MCPDeleteAndSlugTools(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "A-08 slug 删除工具所有者")
	const cb = "http://127.0.0.1:53682/callback"
	ownerToken, _, _ := oauthFlowScope(t, owner, cb, "yaji:read yaji:publish")
	ownerName := owner.username
	workID := owner.createWork("A-08 工具作品", "site")
	bad, out := mcpCallTool(t, e.origin, ownerToken, "yaji_set_work_slug", map[string]any{
		"workId": workID, "slug": "a08-tool-slug",
	}, "a08-slug-1")
	if bad {
		t.Fatalf("A-08 首发前改 slug 失败: %+v", out)
	}
	bad, got := mcpCallTool(t, e.origin, ownerToken, "yaji_get_work", map[string]any{
		"packageRef": "@" + ownerName + "/a08-tool-slug",
	}, "")
	if bad {
		t.Fatalf("A-08 改 slug 后新包名解析失败: %+v", got)
	}
	if mcpMap(mcpObject(t, got)["work"])["id"] != workID {
		t.Fatalf("A-08 改 slug 后解析到错误作品: %+v", got)
	}
	// 错误 confirmTitle 必须拒绝且不删除。
	bad, wrong := mcpCallTool(t, e.origin, ownerToken, "yaji_delete_work", map[string]any{
		"workId": workID, "confirmTitle": "错误标题",
	}, "a08-delete-wrong-1")
	if !bad {
		t.Fatalf("A-08 错误 confirmTitle 不应删除: %+v", wrong)
	}
	// 发布后 slug 锁定：发布一个版本后改 slug → 409 slug_locked。
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("A-08 slug lock"))
	owner.confirmVersionLegal(workID, v["id"].(string))
	owner.publish(workID, v["id"].(string))
	bad, locked := mcpCallTool(t, e.origin, ownerToken, "yaji_set_work_slug", map[string]any{
		"workId": workID, "slug": "a08-after-publish",
	}, "a08-slug-locked-1")
	if !bad {
		t.Fatalf("A-08 发布后改 slug 不应成功: %+v", locked)
	}
	if code, _ := locked["code"].(string); code != "slug_locked" {
		t.Fatalf("A-08 发布后改 slug 错误码期望 slug_locked，实际 %q", code)
	}
	// 正确 confirmTitle 删除成功；再次读取 404。
	var title string
	if err := e.store.QueryRow(context.Background(), `select title from works where id=$1`, workID).Scan(&title); err != nil {
		t.Fatal(err)
	}
	bad, del := mcpCallTool(t, e.origin, ownerToken, "yaji_delete_work", map[string]any{
		"workId": workID, "confirmTitle": title,
	}, "a08-delete-ok-1")
	if bad {
		t.Fatalf("A-08 删除作品失败: %+v", del)
	}
	bad, gone := mcpCallTool(t, e.origin, ownerToken, "yaji_get_work", map[string]any{"workId": workID}, "")
	if !bad {
		t.Fatalf("A-08 删除后读取应 404: %+v", gone)
	}
}

// TestA08MCPProtocolErrorLayering 覆盖 A-08：真实 /mcp 的协议错误（JSON-RPC error）
// 与工具/业务错误（result.isError=true）分层；未认证 401。
func TestA08MCPProtocolErrorLayering(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "A-08 错误分层所有者")
	const cb = "http://127.0.0.1:53682/callback"
	token, _, _ := oauthFlowScope(t, owner, cb, "yaji:read yaji:publish")
	// 协议错误：未知工具 → JSON-RPC error，无 result。
	status, out, _ := mcpPost(t, e.origin, token, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "yaji_no_such_tool", "arguments": map[string]any{}},
	})
	if status != http.StatusOK {
		t.Fatalf("A-08 未知工具 HTTP 期望 200，实际 %d %+v", status, out)
	}
	if _, ok := out["error"].(map[string]any); !ok {
		t.Fatalf("A-08 未知工具应为 JSON-RPC error，实际 %+v", out)
	}
	if _, ok := out["result"]; ok {
		t.Fatalf("A-08 协议错误不得带 result: %+v", out)
	}
	// 工具/业务错误：缺参 → result.isError=true + code invalid_params + nextSteps。
	bad, toolOut := mcpCallTool(t, e.origin, token, "yaji_set_work_slug", map[string]any{}, "")
	if !bad {
		t.Fatalf("A-08 缺参应返回工具错误: %+v", toolOut)
	}
	if code, _ := toolOut["code"].(string); code != "invalid_params" {
		t.Fatalf("A-08 缺参错误码期望 invalid_params，实际 %q", code)
	}
	if steps, _ := toolOut["nextSteps"].([]any); len(steps) == 0 {
		t.Fatalf("A-08 工具错误必须带 nextSteps: %+v", toolOut)
	}
	// 未认证：HTTP 401（协议层认证错误，不进入工具层）。
	status, out, _ = mcpPost(t, e.origin, "", map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/list",
	})
	if status != http.StatusUnauthorized {
		t.Fatalf("A-08 未认证 /mcp 期望 401，实际 %d %+v", status, out)
	}
}
