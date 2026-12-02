// Package mcp 实现 Streamable HTTP MCP 的 JSON-RPC 传输层：
// initialize、notifications/initialized、tools/list、tools/call、ping。
// 无状态，不要求 Mcp-Session-Id；认证由调用方注入。
package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"yaji/internal/auth"
	"yaji/internal/httpx"
)

// Tool 是 MCP 工具定义。
type Tool struct {
	Name        string
	Description string
	Scope       string
	InputSchema map[string]any
}

// ToolError 是工具级结构化错误。
type ToolError struct {
	Code      string         `json:"code"`
	Message   string         `json:"message"`
	Details   map[string]any `json:"details"`
	NextSteps []string       `json:"nextSteps"`
}

func (e *ToolError) Error() string { return e.Message }

// Backend 由 API 层实现。
type Backend interface {
	Tools() []Tool
	CallTool(r *http.Request, actor *auth.Actor, name string, args json.RawMessage, idemKey string) (map[string]any, *ToolError)
}

// Handler 处理 POST /mcp。
type Handler struct {
	Backend      Backend
	Origin       string
	Authenticate func(*http.Request) (*auth.Actor, *httpx.APIError)
	Logger       *slog.Logger
	// RateLimiter 是 tools/call 的实例级滥用边界（可 nil=禁用）。
	// 由进程入口按 YAJI_RATE_LIMIT_MCP_PER_MIN 构造；key 为账号 ID。
	RateLimiter *httpx.RateLimiter
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "MCP 仅支持 POST（Streamable HTTP）", http.StatusMethodNotAllowed)
		return
	}
	actor, authErr := h.Authenticate(r)
	if authErr != nil {
		h.write401(w, authErr)
		return
	}
	if actor == nil {
		h.write401(w, httpx.Err(http.StatusUnauthorized, "invalid_token", "缺少可验证的 Bearer 访问令牌"))
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		h.writeRPC(w, rpcResponse{JSONRPC: "2.0", Error: &rpcError{Code: -32700, Message: "读取请求失败"}})
		return
	}
	var req rpcRequest
	if err := json.Unmarshal(body, &req); err != nil {
		h.writeRPC(w, rpcResponse{JSONRPC: "2.0", Error: &rpcError{Code: -32700, Message: "JSON-RPC 解析失败"}})
		return
	}
	if req.JSONRPC != "" && req.JSONRPC != "2.0" {
		h.writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32600, Message: "JSON-RPC 版本必须为 2.0"}})
		return
	}
	isNotification := len(req.ID) == 0 || string(req.ID) == "null"
	switch req.Method {
	case "initialize":
		protocol := negotiateProtocol(req.Params)
		if h.Logger != nil {
			logged := "unrecognized"
			if protocolDate.MatchString(protocol) {
				logged = protocol
			}
			// No request headers/body, _meta, query, OAuth or URL ever enters this log.
			h.Logger.Info("MCP initialize", "transport", "streamable-http", "protocolVersion", logged, "userId", actor.User.ID)
		}
		result := map[string]any{
			"protocolVersion": protocol,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "yaji", "title": "雅集", "version": "0.1.0"},
			"instructions":    "雅集作品库 MCP。先调用 yaji_whoami 确认身份；写操作需对应 scope；工具结果返回对象 ID、状态与 nextSteps。发布不等于已验证，下载后请自行核对摘要。",
		}
		h.writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: result})
		return
	case "notifications/initialized", "notifications/cancelled":
		w.WriteHeader(http.StatusAccepted)
		return
	case "ping":
		h.writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}})
		return
	case "tools/list":
		tools := h.Backend.Tools()
		list := make([]map[string]any, 0, len(tools))
		for _, t := range tools {
			list = append(list, map[string]any{
				"name": t.Name, "description": t.Description, "inputSchema": t.InputSchema,
				"annotations": map[string]any{"readOnlyHint": strings.HasPrefix(t.Name, "yaji_get") || strings.HasPrefix(t.Name, "yaji_list") || strings.HasPrefix(t.Name, "yaji_search") || strings.HasPrefix(t.Name, "yaji_resolve") || t.Name == "yaji_whoami"},
			})
		}
		h.writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"tools": list}})
		return
	case "tools/call":
		h.handleToolCall(w, r, actor, req)
		return
	default:
		if isNotification {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		h.writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32601, Message: "未知方法：" + req.Method}})
	}
}

func (h *Handler) handleToolCall(w http.ResponseWriter, r *http.Request, actor *auth.Actor, req rpcRequest) {
	if h.RateLimiter != nil && h.RateLimiter.Enabled() {
		if ok, retryAfter := h.RateLimiter.Allow("mcp:" + actor.User.ID); !ok {
			seconds := int(retryAfter.Seconds())
			if seconds < 1 {
				seconds = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(seconds))
			h.writeRPCStatus(w, http.StatusTooManyRequests, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{
				Code: -32029, Message: "请求过于频繁，请稍后重试",
				Data: map[string]any{"code": "rate_limited", "retryAfterSeconds": seconds,
					"nextSteps": []string{"等待 Retry-After 秒后重试；批量调用请降低并发"}},
			}})
			return
		}
	}
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
		Meta      struct {
			IdempotencyKey string `json:"idempotency_key"`
		} `json:"_meta"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil || params.Name == "" {
		h.writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32602, Message: "tools/call 参数无效"}})
		return
	}
	var tool *Tool
	for _, t := range h.Backend.Tools() {
		if t.Name == params.Name {
			tt := t
			tool = &tt
			break
		}
	}
	if tool == nil {
		h.writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32602, Message: "未知工具：" + params.Name}})
		return
	}
	if !actor.HasScope(tool.Scope) {
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer error="insufficient_scope", scope="%s", resource_metadata="%s/.well-known/oauth-protected-resource"`, tool.Scope, strings.TrimRight(h.Origin, "/")))
		h.writeRPCStatus(w, http.StatusForbidden, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{
			Code: -32003, Message: "授权作用域不足，需要 " + tool.Scope,
			Data: map[string]any{"code": "insufficient_scope", "requiredScope": tool.Scope, "nextSteps": []string{"重新完成 OAuth 授权并请求 scope " + tool.Scope + " 后重试"}},
		}})
		return
	}
	// admin 工具要求“token 具备 yaji:admin scope”且“账号角色为 admin”双条件；
	// 角色本身不推导 scope，也不得用 Web Cookie 会话替代 Bearer 授权。
	if tool.Scope == auth.ScopeAdmin && !actor.IsAdmin() {
		h.writeRPCStatus(w, http.StatusForbidden, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{
			Code: -32003, Message: "需要管理员角色与 yaji:admin 授权",
			Data: map[string]any{"code": "forbidden", "requiredScope": tool.Scope, "nextSteps": []string{"使用管理员账号重新完成 OAuth 授权（scope 含 yaji:admin）"}},
		}})
		return
	}
	args := params.Arguments
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	var argObj map[string]json.RawMessage
	if err := json.Unmarshal(args, &argObj); err != nil {
		h.writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32602, Message: "arguments 必须是 JSON 对象"}})
		return
	}
	idemKey := params.Meta.IdempotencyKey
	if idemKey == "" {
		if raw, ok := argObj["idempotency_key"]; ok {
			var s string
			if json.Unmarshal(raw, &s) == nil {
				idemKey = s
			}
		}
	}
	content, terr := h.Backend.CallTool(r, actor, params.Name, args, idemKey)
	if terr != nil {
		errObj := map[string]any{
			"code": terr.Code, "message": terr.Message, "details": terr.Details, "nextSteps": terr.NextSteps,
		}
		text, _ := json.Marshal(errObj)
		h.writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{
			"content":           []map[string]any{{"type": "text", "text": string(text)}},
			"structuredContent": errObj,
			"isError":           true,
		}})
		return
	}
	text, _ := json.Marshal(content)
	h.writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{
		"content":           []map[string]any{{"type": "text", "text": string(text)}},
		"structuredContent": content,
		"isError":           false,
	}})
}

var protocolDate = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)

func negotiateProtocol(raw json.RawMessage) string {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if json.Unmarshal(raw, &p) == nil && p.ProtocolVersion != "" {
		// 首版不声明版本矩阵；回显客户端希望版本，便于真实客户端联调时观察。
		return p.ProtocolVersion
	}
	return "2026-07-28"
}

func (h *Handler) write401(w http.ResponseWriter, err *httpx.APIError) {
	w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata="%s/.well-known/oauth-protected-resource", error="invalid_token"`, strings.TrimRight(h.Origin, "/")))
	msg := err.Message
	if msg == "" {
		msg = "未授权"
	}
	httpx.WriteJSON(w, http.StatusUnauthorized, map[string]any{"error": map[string]any{"code": err.Code, "message": msg}})
}

func (h *Handler) writeRPC(w http.ResponseWriter, resp rpcResponse) {
	h.writeRPCStatus(w, http.StatusOK, resp)
}

func (h *Handler) writeRPCStatus(w http.ResponseWriter, status int, resp rpcResponse) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(resp)
}

var _ = errors.Is
