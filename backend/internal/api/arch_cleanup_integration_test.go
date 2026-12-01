package api_test

import (
	"net/http"
	"strings"
	"testing"
)

// TestArchMCPDownloadTicketTokenURLOnly 覆盖旧协议删除：MCP 下载票据只返回
// `/api/transfers/downloads/{token}` token URL，不再返回 by-id 下载任务地址。
func TestArchMCPDownloadTicketTokenURLOnly(t *testing.T) {
	e := getEnv(t)
	fx := setupRegistrySecurityFixture(t, e, "Arch MCP 下载票 token URL")
	const cb = "http://127.0.0.1:53682/callback"
	token, _, _ := oauthFlowScope(t, fx.owner, cb, "yaji:read yaji:social yaji:publish")
	bad, out := mcpCallTool(t, e.origin, token, "yaji_create_download_ticket", map[string]any{
		"workId": fx.workID, "versionId": fx.versionID,
	}, "arch-ticket-url-1")
	if bad {
		t.Fatalf("MCP 下载票失败: %+v", out)
	}
	obj := mcpObject(t, out)
	url, _ := obj["url"].(string)
	if !strings.Contains(url, "/api/transfers/downloads/") || strings.Contains(url, "/by-id/") {
		t.Fatalf("MCP 下载票必须只返回 token URL（/api/transfers/downloads/{token}），实际 %q", url)
	}
	if _, ok := obj["downloadId"]; ok {
		t.Fatalf("MCP 下载票不应再返回旧 by-id downloadId: %+v", obj)
	}
}

// TestArchQualityRoutesRemoved 覆盖旧 quality workflow 路由删除：出现即 404，
// 不再提供 todo/track/resolve/dismiss；report 路由（/api/admin/reports）仍存在。
func TestArchQualityRoutesRemoved(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "Arch quality 路由所有者")
	admin := e.register(t, "Arch quality 路由管理员")
	e.promoteAdmin(t, admin)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/me/feedback/todo"},
		{http.MethodPost, "/api/feedback/fb_missing/track"},
		{http.MethodPost, "/api/feedback/fb_missing/resolve"},
	} {
		status, body, _ := owner.json(tc.method, tc.path, map[string]any{}, nil)
		if status != http.StatusNotFound {
			t.Fatalf("旧 quality 路由 %s %s 期望 404（旧协议不再兼容），实际 %d %+v", tc.method, tc.path, status, body)
		}
	}
	// report 治理队列与管理员 dismiss 保留（quality 的 todo/track/resolve 才删除）。
	if status, _, _ := owner.json(http.MethodPost, "/api/feedback/fb_missing/dismiss",
		map[string]any{"internalReason": "非管理员不应能处置举报"}, nil); status != http.StatusForbidden {
		t.Fatalf("非管理员 dismiss report 期望 403（路由保留），实际 %d", status)
	}
	// report 治理队列保留。
	if status, body, _ := admin.json(http.MethodGet, "/api/admin/reports", nil, nil); status != http.StatusOK {
		t.Fatalf("report 管理队列必须保留，实际 %d %+v", status, body)
	}
}

// TestArchUnknownFieldStrictJSON 覆盖 field_removed 旧兼容删除：PATCH 旧字段不再返回
// field_removed，而是严格 JSON 的 400 unknown_field。
func TestArchUnknownFieldStrictJSON(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "Arch strict JSON 所有者")
	workID := owner.createWork("Arch strict JSON 作品", "site")
	for _, field := range []string{"recommendedVersionId", "visibleVersionId"} {
		status, body, _ := owner.json(http.MethodPatch, "/api/works/"+workID,
			map[string]any{field: "ver_missing"}, nil)
		if status != http.StatusBadRequest {
			t.Fatalf("旧字段 %s PATCH 期望严格 JSON 400，实际 %d %+v", field, status, body)
		}
		code, _ := body["error"].(map[string]any)["code"].(string)
		if code != "unknown_field" {
			t.Fatalf("旧字段 %s 错误码期望 unknown_field（field_removed 已删除），实际 %q %+v", field, code, body)
		}
	}
}
