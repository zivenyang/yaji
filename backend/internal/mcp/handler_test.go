package mcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"yaji/internal/auth"
	"yaji/internal/httpx"
	"yaji/internal/model"
)

type fakeBackend struct{}

func (fakeBackend) Tools() []Tool {
	return []Tool{
		{Name: "yaji_whoami", Description: "who", Scope: auth.ScopeRead, InputSchema: map[string]any{"type": "object"}},
		{Name: "yaji_create_work", Description: "create", Scope: auth.ScopePublish, InputSchema: map[string]any{"type": "object"}},
	}
}

func (fakeBackend) CallTool(r *http.Request, actor *auth.Actor, name string, args json.RawMessage, idem string) (map[string]any, *ToolError) {
	if name == "yaji_create_work" {
		return nil, &ToolError{Code: "forbidden", Message: "不可以", Details: map[string]any{}, NextSteps: []string{"换个账号"}}
	}
	return map[string]any{"object": map[string]any{"user": actor.User.Username}, "objectId": actor.User.ID, "status": "ok", "nextSteps": []string{}}, nil
}

func testHandler() *Handler {
	return &Handler{
		Backend: fakeBackend{},
		Origin:  "http://127.0.0.1:8088",
		Authenticate: func(r *http.Request) (*auth.Actor, *httpx.APIError) {
			if r.Header.Get("Authorization") != "Bearer good" {
				return nil, httpx.Err(http.StatusUnauthorized, "invalid_token", "bad")
			}
			return &auth.Actor{
				User:     model.User{ID: "usr_test", Username: "tester", DisplayName: "测试", Role: "member", Status: "active"},
				AuthType: auth.AuthBearer, Scopes: map[string]bool{auth.ScopeRead: true, auth.ScopePublish: true},
			}, nil
		},
	}
}

func TestMCPLifecycle(t *testing.T) {
	h := testHandler()
	ts := httptest.NewServer(h)
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodPost, ts.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 401 || !strings.Contains(resp.Header.Get("WWW-Authenticate"), "resource_metadata") {
		t.Fatalf("期望 401+resource_metadata，实际 %d %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
	}
	resp.Body.Close()

	post := func(body string) (*http.Response, map[string]any) {
		req, _ := http.NewRequest(http.MethodPost, ts.URL, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer good")
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		resp.Body.Close()
		return resp, out
	}
	resp, out := post(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2026-07-28"}}`)
	if resp.StatusCode != 200 || out["result"] == nil {
		t.Fatalf("initialize 失败: %d %v", resp.StatusCode, out)
	}
	resp, _ = post(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if resp.StatusCode != 202 {
		t.Fatalf("通知期望 202，实际 %d", resp.StatusCode)
	}
	_, out = post(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	res, _ := out["result"].(map[string]any)
	tools, _ := res["tools"].([]any)
	if len(tools) != 2 {
		t.Fatalf("工具数量错误: %v", out)
	}
	_, out = post(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"yaji_whoami","arguments":{}}}`)
	result, _ := out["result"].(map[string]any)
	if result == nil || result["isError"].(bool) {
		t.Fatalf("whoami 应成功: %v", out)
	}
	_, out = post(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"yaji_create_work","arguments":{}}}`)
	result, _ = out["result"].(map[string]any)
	if result == nil || !result["isError"].(bool) {
		t.Fatalf("工具错误应返回 isError=true: %v", out)
	}
	_, out = post(`{"jsonrpc":"2.0","id":5,"method":"unknown/method"}`)
	if out["error"] == nil {
		t.Fatalf("未知方法应返回 JSON-RPC error: %v", out)
	}
}

// 避免未使用导入。
var _ = auth.ScopeRead
