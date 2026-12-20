package mcp

import (
	"encoding/json"
	"testing"
)

func TestModernProtocol(t *testing.T) {
	h := testHandler()
	for _, tc := range []struct {
		method, header, version, tool string
		status, code                  int
	}{
		{"server/discover", "server/discover", modernVersion, "", 200, 0},
		{"tools/list", "tools/list", modernVersion, "", 200, 0},
		{"tools/call", "tools/call", modernVersion, "yaji_whoami", 200, 0},
		{"tools/call", "tools/call", modernVersion, "=?base64?eWFqaV93aG9hbWk=?=", 200, 0},
		{"tools/call", "tools/call", modernVersion, "wrong", 400, -32020},
		{"tools/list", "tools/call", modernVersion, "", 400, -32020},
		{"tools/list", "tools/list", "1999-01-01", "", 400, -32022},
		{"tools/list", "tools/list", "", "", 400, -32020},
		{"missing", "missing", modernVersion, "", 404, -32601},
	} {
		params := map[string]any{"_meta": map[string]any{"io.modelcontextprotocol/protocolVersion": modernVersion, "io.modelcontextprotocol/clientInfo": map[string]string{"name": "test", "version": "1"}, "io.modelcontextprotocol/clientCapabilities": map[string]any{}}}
		if tc.method == "tools/call" {
			params["name"] = "yaji_whoami"
		}
		b, _ := json.Marshal(map[string]any{"id": 10, "jsonrpc": "2.0", "method": tc.method, "params": params})
		headers := map[string]string{"MCP-Protocol-Version": tc.version, "Mcp-Method": tc.header}
		if tc.tool != "" {
			headers["Mcp-Name"] = tc.tool
		}
		rec, out := postMCP(t, h, string(b), headers)
		if rec.Code != tc.status {
			t.Fatalf("%+v: %d %+v", tc, rec.Code, out)
		}
		if tc.method == "server/discover" && tc.status == 200 {
			meta := out["result"].(map[string]any)["_meta"].(map[string]any)["yaji"].(map[string]any)
			if meta["toolSchemaVersion"] != float64(ToolSchemaVersion) {
				t.Fatalf("server/discover 应报告工具契约 v%d: %v", ToolSchemaVersion, meta)
			}
		}
		if tc.code != 0 {
			if out["error"].(map[string]any)["code"] != float64(tc.code) {
				t.Fatal(out)
			}
		} else if out["result"].(map[string]any)["resultType"] != "complete" {
			t.Fatal(out)
		}
	}
}

func TestUnsupportedVersionProbe(t *testing.T) {
	h := securityHandler(&scopedBackend{}, nil)
	for _, token := range []string{"", "Bearer good"} {
		rec, out := postMCP(t, h, `{"jsonrpc":"2.0","id":10,"method":"initialize"}`, map[string]string{"Authorization": token, "MCP-Protocol-Version": "1999-01-01"})
		if rec.Code != 400 || rec.Header().Get("WWW-Authenticate") != "" || out["error"].(map[string]any)["code"] != float64(-32022) || (token != "" && out["id"] != float64(10)) {
			t.Fatal(out)
		}
	}
}

func TestSummaryResult(t *testing.T) {
	obj := map[string]any{"version": map[string]any{"id": "ver_1", "files": []string{"large"}}, "blockedReasons": []string{"license"}, "published": false}
	compact := concise("yaji_create_version", map[string]any{"object": obj, "operationId": "op_1"})
	o := compact["object"].(map[string]any)
	if o["version"].(map[string]any)["files"] != nil || o["blockedReasons"] == nil || o["published"] != false || compact["operationId"] != "op_1" || obj["version"].(map[string]any)["files"] == nil {
		t.Fatal(compact)
	}
}

func TestCreationSearchAndPreviewSummary(t *testing.T) {
	type obj = map[string]any
	search := obj{"object": obj{"items": []any{obj{
		"id": "wk_method", "defaultVersionId": "ver_method", "methodTask": "整理周报",
		"showcase": obj{"examples": []string{"author material"}},
	}}}}
	compact := concise("yaji_search_works", search)
	card := compact["object"].(obj)["items"].([]any)[0].(obj)
	if card["defaultVersionId"] != "ver_method" || card["methodTask"] != "整理周报" || card["showcase"] != nil {
		t.Fatal(card)
	}
	preview := obj{"object": obj{"canReuse": false, "missingRequired": 1, "credits": []any{obj{"workId": "wk_method"}}}}
	got := concise("yaji_preview_reuse", preview)["object"].(obj)
	if got["canReuse"] != false || got["missingRequired"] != 1 || got["credits"] == nil {
		t.Fatal(got)
	}
}
