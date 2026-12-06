package api_test

import (
	"net/http"
	"testing"
)

func TestP1MCPUpdateWorkSettingsAndLinks(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "P1 MCP 设置作者")
	workID := owner.createWork("P1 MCP 设置作品", "site")
	token, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/p1-links-callback", "yaji:read yaji:publish")

	isErr, out := mcpCallTool(t, e.origin, token, "yaji_update_work", map[string]any{
		"workId": workID, "allowFork": true, "allowDownload": false,
	}, "p1-update-work-links")
	if isErr {
		t.Fatalf("yaji_update_work 返回错误: %+v", out)
	}
	object, _ := out["object"].(map[string]any)
	if object["allowFork"] != true || object["allowDownload"] != false {
		t.Fatalf("allowFork/allowDownload 未生效: %+v", object)
	}
	links, _ := out["links"].(map[string]any)
	want := e.origin + "/studio/works/" + workID
	if links["studio"] != want {
		t.Fatalf("links.studio=%v，期望 %s", links["studio"], want)
	}
	if _, ok := links["public"]; ok {
		t.Fatalf("私有作品不应返回 public link: %+v", links)
	}

	status, listed, _ := mcpPost(t, e.origin, token, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list"})
	if status != http.StatusOK {
		t.Fatalf("tools/list HTTP %d: %+v", status, listed)
	}
	result, _ := listed["result"].(map[string]any)
	tools, _ := result["tools"].([]any)
	found := false
	for _, raw := range tools {
		tool, _ := raw.(map[string]any)
		if tool["name"] != "yaji_set_work_tags" {
			continue
		}
		found = true
		if tool["deprecated"] != true || tool["replacedBy"] != "yaji_update_work" {
			t.Fatalf("deprecated tool metadata = %+v", tool)
		}
	}
	if !found {
		t.Fatal("tools/list 缺少 yaji_set_work_tags")
	}
}
