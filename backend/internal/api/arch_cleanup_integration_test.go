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

// TestArchQualityRoutesRemoved 覆盖旧 quality workflow 与旧 feedback 举报兜底路由删除：
// 出现即 404；举报改走 P2 /api/admin/reports/{id}/decide（非管理员 403）。
func TestArchQualityRoutesRemoved(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "Arch quality 路由所有者")
	admin := e.register(t, "Arch quality 路由管理员")
	e.promoteAdmin(t, admin)
	workID := owner.createWork("Arch quality 路由作品", "site")
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/me/feedback/todo"},
		{http.MethodPost, "/api/feedback/fb_missing/track"},
		{http.MethodPost, "/api/feedback/fb_missing/resolve"},
		// P2：旧 feedback 举报兜底路由全部删除。
		{http.MethodPost, "/api/works/" + workID + "/feedback"},
		{http.MethodGet, "/api/feedback/fb_missing"},
		{http.MethodGet, "/api/me/feedback"},
		{http.MethodPost, "/api/feedback/fb_missing/dismiss"},
	} {
		status, body, _ := owner.json(tc.method, tc.path, map[string]any{}, nil)
		if status != http.StatusNotFound && status != http.StatusMethodNotAllowed {
			t.Fatalf("旧 feedback/quality 路由 %s %s 期望 404（旧协议不再兼容），实际 %d %+v", tc.method, tc.path, status, body)
		}
	}
	// P2 举报处置路由保留：非管理员 403，管理员队列 200。
	if status, _, _ := owner.json(http.MethodPost, "/api/admin/reports/rpt_missing/decide",
		map[string]any{"decision": "dismissed", "internalReason": "非管理员不应能处置举报"}, nil); status != http.StatusForbidden {
		t.Fatalf("非管理员处置举报期望 403（路由保留），实际 %d", status)
	}
	if status, body, _ := admin.json(http.MethodGet, "/api/admin/reports", nil, nil); status != http.StatusOK {
		t.Fatalf("举报管理队列必须保留，实际 %d %+v", status, body)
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
