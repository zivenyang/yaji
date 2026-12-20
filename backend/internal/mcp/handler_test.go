package mcp

import (
	"context"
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

func (fakeBackend) ToolAccess(ctx context.Context, actor *auth.Actor, tool *Tool) Access {
	if actor.HasScope(tool.Scope) {
		return Access{Visible: true, Allowed: true}
	}
	return Access{Allowed: true, Requestable: tool.Scope != auth.ScopeAdmin, Reason: "缺少作用域"}
}

func (fakeBackend) CallTool(r *http.Request, actor *auth.Actor, tool *Tool, args json.RawMessage, idem string) (map[string]any, *ToolError) {
	if tool.Name == "yaji_create_work" {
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
	if resp.StatusCode != 401 || !strings.Contains(resp.Header.Get("WWW-Authenticate"), "resource_metadata") ||
		!strings.Contains(resp.Header.Get("WWW-Authenticate"), "/.well-known/oauth-protected-resource/mcp") {
		t.Fatalf("期望 401+ MCP resource_metadata，实际 %d %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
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

// TestMCPToolCallRateLimit 验证 tools/call 的实例级限流：超限返回 HTTP 429 +
// JSON-RPC error code=rate_limited + Retry-After；tools/list 不受影响。
func TestMCPToolCallRateLimit(t *testing.T) {
	h := testHandler()
	h.RateLimiter = httpx.NewRateLimiter(1)
	ts := httptest.NewServer(h)
	defer ts.Close()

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
	// tools/list 不计入 tools/call 限流。
	if resp, _ := post(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`); resp.StatusCode != 200 {
		t.Fatalf("tools/list 应 200，实际 %d", resp.StatusCode)
	}
	if resp, out := post(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"yaji_whoami","arguments":{}}}`); resp.StatusCode != 200 || out["result"] == nil {
		t.Fatalf("首次 tools/call 应成功，实际 %d %v", resp.StatusCode, out)
	}
	resp, out := post(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"yaji_whoami","arguments":{}}}`)
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("超限 tools/call 应 429，实际 %d", resp.StatusCode)
	}
	if resp.Header.Get("Retry-After") == "" {
		t.Fatal("429 必须带 Retry-After")
	}
	errObj, _ := out["error"].(map[string]any)
	data, _ := errObj["data"].(map[string]any)
	if data["code"] != "rate_limited" {
		t.Fatalf("JSON-RPC error data.code 应为 rate_limited: %v", out)
	}
}

type adminProbeBackend struct{}

func (adminProbeBackend) Tools() []Tool {
	return []Tool{
		{Name: "yaji_admin_probe", Description: "admin only", Scope: auth.ScopeAdmin, InputSchema: map[string]any{"type": "object"}},
	}
}

func (adminProbeBackend) ToolAccess(ctx context.Context, actor *auth.Actor, tool *Tool) Access {
	if !actor.IsAdmin() {
		return Access{Reason: "需要管理员角色；重新授权不会改变结果"}
	}
	if !actor.HasScope(tool.Scope) {
		return Access{Allowed: true, Requestable: false, Reason: "缺少作用域"}
	}
	return Access{Visible: true, Allowed: true}
}

func (adminProbeBackend) CallTool(r *http.Request, actor *auth.Actor, tool *Tool, args json.RawMessage, idem string) (map[string]any, *ToolError) {
	return map[string]any{"status": "ok"}, nil
}

// TestMCPAdminToolRequiresRoleAndScope 验证 admin 工具双条件：
// token 有 yaji:admin scope 但账号不是 admin → 403；两者都满足 → 允许。
func TestMCPAdminToolRequiresRoleAndScope(t *testing.T) {
	makeHandler := func(role string) *Handler {
		return &Handler{
			Backend: adminProbeBackend{},
			Origin:  "http://127.0.0.1:8088",
			Authenticate: func(r *http.Request) (*auth.Actor, *httpx.APIError) {
				return &auth.Actor{
					User:     model.User{ID: "usr_probe", Username: "probe", Role: role, Status: "active"},
					AuthType: auth.AuthBearer,
					Scopes:   map[string]bool{auth.ScopeAdmin: true},
				}, nil
			},
		}
	}
	post := func(h *Handler) (*http.Response, map[string]any) {
		ts := httptest.NewServer(h)
		defer ts.Close()
		req, _ := http.NewRequest(http.MethodPost, ts.URL,
			strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"yaji_admin_probe","arguments":{}}}`))
		req.Header.Set("Authorization", "Bearer probe")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		resp.Body.Close()
		return resp, out
	}
	// 角色拒绝是已认证工具调用的业务拒绝：HTTP 200 + isError=true，不发 OAuth challenge。
	memberResp, memberOut := post(makeHandler("member"))
	if memberResp.StatusCode != http.StatusOK {
		t.Fatalf("member 调 admin 工具应为业务拒绝（200），实际 %d", memberResp.StatusCode)
	}
	if memberResp.Header.Get("WWW-Authenticate") != "" {
		t.Fatalf("角色拒绝不得发 OAuth challenge: %q", memberResp.Header.Get("WWW-Authenticate"))
	}
	memberResult, _ := memberOut["result"].(map[string]any)
	if memberResult == nil || memberResult["isError"] != true {
		t.Fatalf("member 调 admin 工具应 isError=true: %v", memberOut)
	}
	if resp, out := post(makeHandler("admin")); resp.StatusCode != http.StatusOK || out["result"] == nil {
		t.Fatalf("admin + admin scope 应允许，实际 %d %v", resp.StatusCode, out)
	}
}

func TestRPCBodyBudget(t *testing.T) {
	for _, size := range []int{3 << 20, 8 << 20} {
		body := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"text":"` + strings.Repeat("a", size) + `"}}`
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer good")
		w := httptest.NewRecorder()
		testHandler().ServeHTTP(w, req)
		if size < 8<<20 && (w.Code != 200 || !strings.Contains(w.Body.String(), `"result"`)) {
			t.Fatal(w.Body.String())
		}
		if size == 8<<20 && (w.Code != 413 || !strings.Contains(w.Body.String(), "yaji_create_upload")) {
			t.Fatal(w.Body.String())
		}
	}
}
