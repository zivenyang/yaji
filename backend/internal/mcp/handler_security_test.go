package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"yaji/internal/auth"
	"yaji/internal/httpx"
	"yaji/internal/model"
)

// scopedBackend 用显式 Access 结果验证发现/调用/challenge 分层。
type scopedBackend struct {
	tools    []Tool
	access   func(actor *auth.Actor, tool *Tool) Access
	calls    atomic.Int64
	lastName string
}

func (b *scopedBackend) Tools() []Tool { return b.tools }

func (b *scopedBackend) ToolAccess(ctx context.Context, actor *auth.Actor, tool *Tool) Access {
	return b.access(actor, tool)
}

func (b *scopedBackend) CallTool(r *http.Request, actor *auth.Actor, tool *Tool, args json.RawMessage, idem string) (map[string]any, *ToolError) {
	b.calls.Add(1)
	b.lastName = tool.Name
	return map[string]any{"object": map[string]any{}, "status": "ok", "nextSteps": []string{}}, nil
}

func securityHandler(backend Backend, scopes map[string]bool) *Handler {
	return &Handler{
		Backend:        backend,
		Origin:         "https://yaji.example.com",
		MCPResource:    "https://yaji.example.com/mcp",
		AllowedOrigins: []string{"https://yaji.example.com"},
		Authenticate: func(r *http.Request) (*auth.Actor, *httpx.APIError) {
			if r.Header.Get("Authorization") != "Bearer good" {
				return nil, httpx.Err(http.StatusUnauthorized, "invalid_token", "bad")
			}
			return &auth.Actor{
				User:     model.User{ID: "usr_test", Username: "tester", DisplayName: "测试", Role: "member", Status: "active"},
				AuthType: auth.AuthBearer, Scopes: scopes, Resource: "https://yaji.example.com/mcp",
			}, nil
		},
	}
}

func postMCP(t *testing.T, h *Handler, body string, headers map[string]string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer good")
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

func TestMCPOriginAndProtocolGuards(t *testing.T) {
	h := securityHandler(&scopedBackend{tools: []Tool{{Name: "yaji_whoami", Scope: auth.ScopeRead}}, access: func(a *auth.Actor, tl *Tool) Access {
		return Access{Visible: true, Allowed: true}
	}}, map[string]bool{auth.ScopeRead: true})

	rec, out := postMCP(t, h, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{"Origin": "https://evil.example.com"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("错误 Origin 期望 403，实际 %d %v", rec.Code, out)
	}
	if rec.Header().Get("WWW-Authenticate") != "" {
		t.Fatalf("错误 Origin 不得带 OAuth challenge: %q", rec.Header().Get("WWW-Authenticate"))
	}

	rec, _ = postMCP(t, h, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{"MCP-Protocol-Version": "1999-01-01"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("无效协议版本头期望 400，实际 %d", rec.Code)
	}
	rec, _ = postMCP(t, h, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, map[string]string{"MCP-Protocol-Version": "2025-11-25"})
	if rec.Code != http.StatusOK {
		t.Fatalf("支持协议版本期望 200，实际 %d", rec.Code)
	}

	// GET 无 SSE：405 + Allow。
	req := httptest.NewRequest(http.MethodGet, "/mcp", nil)
	req.Header.Set("Authorization", "Bearer good")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "POST" {
		t.Fatalf("GET /mcp 期望 405+Allow=POST，实际 %d %q", rec.Code, rec.Header().Get("Allow"))
	}
}

func TestMCPInitializeNegotiatesOnlySupportedVersions(t *testing.T) {
	h := securityHandler(&scopedBackend{tools: nil, access: func(a *auth.Actor, tl *Tool) Access {
		return Access{Visible: true, Allowed: true}
	}}, map[string]bool{auth.ScopeRead: true})

	rec, out := postMCP(t, h,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2026-07-28"}}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("initialize 期望 200，实际 %d", rec.Code)
	}
	result, _ := out["result"].(map[string]any)
	if result["protocolVersion"] != SupportedProtocolVersions[0] {
		t.Fatalf("未知版本应返回最新支持版本 %s，实际 %v", SupportedProtocolVersions[0], result["protocolVersion"])
	}
	meta, _ := result["_meta"].(map[string]any)
	yajiMeta, _ := meta["yaji"].(map[string]any)
	if int(yajiMeta["toolSchemaVersion"].(float64)) != ToolSchemaVersion {
		t.Fatalf("initialize _meta 应报告雅集工具 schema 版本 %d: %v", ToolSchemaVersion, meta)
	}

	rec, out = postMCP(t, h,
		`{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`, nil)
	result, _ = out["result"].(map[string]any)
	if rec.Code != http.StatusOK || result["protocolVersion"] != "2025-06-18" {
		t.Fatalf("受支持版本应原样返回: %d %v", rec.Code, result)
	}
}

func TestMCPToolDiscoveryAndChallengeLayering(t *testing.T) {
	tools := []Tool{
		{Name: "yaji_whoami", Scope: auth.ScopeRead},
		{Name: "yaji_create_work", Scope: auth.ScopePublish},
		{Name: "yaji_admin_overview", Scope: auth.ScopeAdmin},
	}
	access := func(actor *auth.Actor, tl *Tool) Access {
		if tl.Scope == auth.ScopeAdmin && !actor.IsAdmin() {
			return Access{Reason: "需要管理员角色"}
		}
		if actor.HasScope(tl.Scope) {
			return Access{Visible: true, Allowed: true}
		}
		// 非 admin scope 视为可补授；对象权限不在这里判定。
		return Access{Allowed: true, Requestable: tl.Scope != auth.ScopeAdmin, Reason: "缺少作用域"}
	}
	backend := &scopedBackend{tools: tools, access: access}
	readOnly := securityHandler(backend, map[string]bool{auth.ScopeRead: true})

	_, out := postMCP(t, readOnly, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, nil)
	result, _ := out["result"].(map[string]any)
	items, _ := result["tools"].([]any)
	names := map[string]bool{}
	for _, item := range items {
		m, _ := item.(map[string]any)
		names[m["name"].(string)] = true
	}
	if !names["yaji_whoami"] || names["yaji_create_work"] || names["yaji_admin_overview"] {
		t.Fatalf("tools/list 必须只列当前凭据满足入口条件的工具: %v", names)
	}

	// 可补授 scope：403 challenge，resource_metadata 指向 /mcp 路径元数据。
	rec, out := postMCP(t, readOnly,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"yaji_create_work","arguments":{}}}`, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("可补授 scope 期望 403，实际 %d %v", rec.Code, out)
	}
	if !strings.Contains(rec.Header().Get("WWW-Authenticate"), "insufficient_scope") ||
		!strings.Contains(rec.Header().Get("WWW-Authenticate"), "/.well-known/oauth-protected-resource/mcp") {
		t.Fatalf("challenge 头不正确: %q", rec.Header().Get("WWW-Authenticate"))
	}
	if backend.calls.Load() != 0 {
		t.Fatal("未通过入口判定的调用不得执行工具")
	}

	// 角色拒绝：业务 isError，HTTP 200，无 challenge。
	rec, out = postMCP(t, readOnly,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"yaji_admin_overview","arguments":{}}}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("角色拒绝应为工具级 isError（200），实际 %d", rec.Code)
	}
	if rec.Header().Get("WWW-Authenticate") != "" {
		t.Fatalf("角色拒绝不得发 challenge: %q", rec.Header().Get("WWW-Authenticate"))
	}
	result, _ = out["result"].(map[string]any)
	if result["isError"] != true {
		t.Fatalf("角色拒绝应 isError=true: %v", out)
	}
	if backend.calls.Load() != 0 {
		t.Fatal("角色拒绝不得执行工具")
	}
}

func TestMCPNotificationsNeverWrite(t *testing.T) {
	backend := &scopedBackend{tools: []Tool{{Name: "yaji_whoami", Scope: auth.ScopeRead}}, access: func(a *auth.Actor, tl *Tool) Access {
		return Access{Visible: true, Allowed: true}
	}}
	h := securityHandler(backend, map[string]bool{auth.ScopeRead: true})
	for _, body := range []string{
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","method":"notifications/cancelled"}`,
		`{"jsonrpc":"2.0","method":"some/unknown_notification"}`,
	} {
		rec, _ := postMCP(t, h, body, nil)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("通知 %q 期望 202，实际 %d", body, rec.Code)
		}
	}
	if backend.calls.Load() != 0 {
		t.Fatal("通知不得触发工具写入")
	}
}

func TestMCPAuthDependencyFailureIsTemporary(t *testing.T) {
	backend := &scopedBackend{tools: []Tool{{Name: "yaji_whoami", Scope: auth.ScopeRead}}, access: func(a *auth.Actor, tl *Tool) Access {
		return Access{Visible: true, Allowed: true}
	}}
	h := &Handler{
		Backend: backend, Origin: "https://yaji.example.com", MCPResource: "https://yaji.example.com/mcp",
		AllowedOrigins: []string{"https://yaji.example.com"},
		Authenticate: func(r *http.Request) (*auth.Actor, *httpx.APIError) {
			return nil, httpx.Err(http.StatusInternalServerError, "internal", "认证数据源暂时不可用")
		},
	}
	rec, _ := postMCP(t, h, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("认证数据源故障应为 500，实际 %d", rec.Code)
	}
	if rec.Header().Get("WWW-Authenticate") != "" {
		t.Fatalf("依赖故障不得发 OAuth challenge: %q", rec.Header().Get("WWW-Authenticate"))
	}
}
