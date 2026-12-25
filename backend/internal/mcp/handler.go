// Package mcp 实现 Streamable HTTP MCP 的 JSON-RPC 传输层：
// initialize、notifications/initialized、tools/list、tools/call、ping。
// 无状态，不要求 Mcp-Session-Id；认证由调用方注入。
package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"yaji/internal/auth"
	"yaji/internal/httpx"
)

// Tool 是 MCP 工具定义，也是发现、调用、重放与验收契约的唯一事实源。
type Tool struct {
	Name        string
	Description string
	Scope       string
	InputSchema map[string]any
	// OutputSchema 非空时在 tools/list 声明，并要求 non-error structuredContent 满足它。
	OutputSchema map[string]any
	// AdminOnly 表示只有管理员角色可见/可调用；角色拒绝不发 OAuth challenge。
	AdminOnly bool
	// Feature 非空时受实例功能开关约束（开关关闭为业务拒绝，不发 challenge）。
	Feature string
	// ReadOnly/Destructive/Idempotent 只按已实现语义声明，不用于鉴权。
	ReadOnly    bool
	Destructive bool
	Idempotent  bool
	// ReplayAction 是重放守卫使用的动作归类；发现、调用、重放共用本字段，
	// 不允许在重放入口维护第二份动作表。
	ReplayAction string
	// Sensitive 表示调用结果只应返回一次短时指令，不进入通用幂等快照/日志。
	Sensitive bool
	// HostOnly 标记必须由受信传输端截获的票据结果，独立于是否支持幂等重试。
	HostOnly bool
	// Deprecated/Replacement 只影响发现提示；旧工具仍按原契约可用，下一大版本再移除。
	Deprecated  bool
	Replacement string
}

// Access 是工具对当前凭据的入口判定。
//
// Visible 为 true 时 tools/list 展示该工具且 tools/call 允许调用；Allowed 表示
// 角色/功能条件满足，仅 scope 缺失时可补授；Requestable 表示缺失的 scope 属于
// 当前注册客户端与账号角色确实能补授的范围。对象权限永不由这里判定。
type Access struct {
	Visible     bool
	Allowed     bool
	Requestable bool
	DeniedCode  string // 入口被禁用时保留原领域错误码，默认 forbidden
	Reason      string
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
	// ToolAccess 用同一工具定义与同一份角色/scope/注册客户端事实判定入口。
	// ctx 携带可选 AccessCache，避免 tools/list 对同一凭据重复查询注册范围。
	ToolAccess(ctx context.Context, actor *auth.Actor, tool *Tool) Access
	CallTool(r *http.Request, actor *auth.Actor, tool *Tool, args json.RawMessage, idemKey string) (map[string]any, *ToolError)
}

// 支持 initialize 协商的 MCP 日期版本。逐请求协议经 server/discover 公布。
var SupportedProtocolVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

// DefaultProtocolVersion 是无版本头存量客户端使用的共同子集。
const DefaultProtocolVersion = "2025-06-18"

// ToolSchemaVersion 是雅集 MCP 工具契约 schema 版本。
const ToolSchemaVersion = 16

// Handler 处理 POST /mcp。
type Handler struct {
	Backend Backend
	// Origin 是受信 canonical HTTPS origin；用于拼 resource_metadata，不用于鉴权。
	Origin string
	// MCPResource 是 <Origin>/mcp，与 OAuth 授权/验票绑定值一致。
	MCPResource string
	// AllowedOrigins 是允许出现在 Origin 头的受信 origin 列表。
	AllowedOrigins []string
	Authenticate   func(*http.Request) (*auth.Actor, *httpx.APIError)
	Logger         *slog.Logger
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

type Resource struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}
type ResourceContent struct {
	URI      string `json:"uri"`
	MimeType string `json:"mimeType"`
	Text     string `json:"text"`
}
type ResourceProvider interface {
	Resources(context.Context, *auth.Actor) []Resource
	ReadResource(context.Context, *auth.Actor, string) (ResourceContent, *ToolError)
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

func (h *Handler) readBody(w http.ResponseWriter, r *http.Request, delegated bool) ([]byte, bool) {
	// 4 MiB 解码后文件须容纳 Base64 和 JSON 开销。按请求体另设上限，超长不能伪装成语法错误。
	maxRequest := 8 << 20
	if delegated {
		maxRequest = 16 << 10
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, int64(maxRequest)+1))
	if len(body) > maxRequest {
		msg := "MCP 请求超过 8 MiB，请用 yaji_create_upload 分离制品字节"
		if delegated {
			msg = "只读委托请求超过 16 KiB"
		}
		h.writeRPCStatus(w, http.StatusRequestEntityTooLarge, rpcResponse{JSONRPC: "2.0", Error: &rpcError{Code: -32600, Message: msg}})
		return nil, false
	}
	if err != nil {
		h.writeRPC(w, rpcResponse{JSONRPC: "2.0", Error: &rpcError{Code: -32700, Message: "读取请求失败"}})
		return nil, false
	}
	return body, true
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "MCP 仅支持 POST（Streamable HTTP）", http.StatusMethodNotAllowed)
		return
	}
	// Origin 校验先于认证：错误 Origin 返回 403，不带 OAuth challenge，避免诱导重授权。
	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && !h.originAllowed(origin) {
		httpx.WriteJSON(w, http.StatusForbidden, map[string]any{"error": map[string]any{
			"code": "origin_not_allowed", "message": "Origin 不在本实例 MCP 允许列表",
		}})
		return
	}
	// 未附凭据的协议探测也应能区分版本错误和需要登录。此时尚未读取请求体。
	versionErr := checkVersion(r.Header.Get("MCP-Protocol-Version"))
	if versionErr != nil && r.Header.Get("Authorization") == "" {
		h.writeRPCStatus(w, http.StatusBadRequest, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: versionErr})
		return
	}
	// Independent revocation has no local event. Never carry a successful v2
	// check across a slow body read. Other clients still authenticate first.
	preRead := auth.HasDelegationBearer(r)
	var body []byte
	if preRead {
		var ok bool
		body, ok = h.readBody(w, r, true)
		if !ok {
			return
		}
	}
	actor, authErr := h.Authenticate(r)
	if authErr != nil {
		// 只有确实无效/过期的凭据才是 401 + challenge；认证数据源故障是暂时性
		// 服务错误，不得伪装成 invalid_token 诱导重新授权。
		if authErr.HTTPStatus == 401 {
			h.write401(w, authErr)
		} else {
			status := authErr.HTTPStatus
			if status <= 0 {
				status = 500
			}
			httpx.WriteJSON(w, status, map[string]any{"error": map[string]any{
				"code": authErr.Code, "message": authErr.Message,
			}})
		}
		return
	}
	if actor == nil {
		h.write401(w, httpx.Err(http.StatusUnauthorized, "invalid_token", "缺少可验证的 Bearer 访问令牌"))
		return
	}
	r = r.WithContext(WithAccessCache(r.Context()))
	if !preRead {
		var ok bool
		body, ok = h.readBody(w, r, actor.Delegated())
		if !ok {
			return
		}
	}
	var req rpcRequest
	if actor.Delegated() {
		if actor.Binding.Mode == "direct" {
			if len(r.Header.Values("MCP-Protocol-Version")) != 1 || r.Header.Get("MCP-Protocol-Version") != DefaultProtocolVersion {
				h.writeRPCStatus(w, 400, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{Code: -32602, Message: "需要 MCP 2025-06-18"}})
				return
			}
			if !validDirectRequest(body, &req) {
				id := req.ID
				if !validRPCID(id) {
					id = json.RawMessage("null")
				}
				status := 200
				if forbiddenDirect(req) {
					status = 403
				}
				h.writeRPCStatus(w, status, rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "直连请求超出授权或参数无效"}})
				return
			}
		} else if !validDelegationRequest(body, &req) {
			id := req.ID
			if !validRPCID(id) {
				id = json.RawMessage("null")
			}
			h.writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "委托不允许此方法、工具或参数"}})
			return
		}
		// Ignore all caller-selected discovery and response profiles.
		r = r.Clone(r.Context())
		r.Header.Del(ProfileHeader)
	} else if err := json.Unmarshal(body, &req); err != nil {
		h.writeRPC(w, rpcResponse{JSONRPC: "2.0", Error: &rpcError{Code: -32700, Message: "JSON-RPC 解析失败"}})
		return
	}
	if versionErr != nil {
		h.writeRPCStatus(w, http.StatusBadRequest, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: versionErr})
		return
	}
	modern, protocolErr := checkProtocol(r, req)
	if protocolErr != nil {
		h.writeRPCStatus(w, http.StatusBadRequest, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: protocolErr})
		return
	}
	switch profile(r) {
	case "", "use", "publish", "maintain", "full":
	default:
		h.writeRPCStatus(w, 400, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32602, Message: "Unknown Yaji profile"}})
		return
	}
	if req.JSONRPC != "" && req.JSONRPC != "2.0" {
		h.writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32600, Message: "JSON-RPC 版本必须为 2.0"}})
		return
	}
	isNotification := len(req.ID) == 0 || string(req.ID) == "null"
	if isNotification {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	switch req.Method {
	case "server/discover":
		h.writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: h.discovery()})
		return
	case "resources/list":
		provider, ok := h.Backend.(ResourceProvider)
		if !ok {
			h.writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"resultType": "complete", "resources": []Resource{}}})
			return
		}
		h.writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"resultType": "complete", "resources": provider.Resources(r.Context(), actor)}})
		return
	case "resources/read":
		provider, ok := h.Backend.(ResourceProvider)
		if !ok {
			h.writeRPCStatus(w, http.StatusNotFound, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32601, Message: "Method not found"}})
			return
		}
		var p struct {
			URI string `json:"uri"`
		}
		_ = json.Unmarshal(req.Params, &p)
		content, err := provider.ReadResource(r.Context(), actor, p.URI)
		if err != nil {
			h.writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32002, Message: "Resource not found"}})
			return
		}
		h.writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"resultType": "complete", "contents": []ResourceContent{content}}})
		return
	case "initialize":
		if modern {
			h.writeRPCStatus(w, 404, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32601, Message: "Use server/discover"}})
			return
		}
		protocol := negotiateProtocol(req.Params)
		if h.Logger != nil && !actor.Delegated() {
			logged := "unrecognized"
			if protocolDate.MatchString(protocol) {
				logged = protocol
			}
			// No request headers/body, _meta, query, OAuth or URL ever enters this log.
			h.Logger.Info("MCP initialize", "transport", "streamable-http", "protocolVersion", logged, "userId", actor.User.ID)
		}
		result := map[string]any{
			"protocolVersion": protocol,
			"capabilities":    h.capabilities(),
			"serverInfo":      map[string]any{"name": "yaji", "title": "雅集", "version": "0.2.0"},
			"instructions":    guideHint,
			"_meta":           map[string]any{"yaji": map[string]any{"toolSchemaVersion": ToolSchemaVersion}},
		}
		if actor.Delegated() {
			result["capabilities"] = map[string]any{"tools": map[string]any{"listChanged": false}}
			result["instructions"] = "仅可核对本人身份和分页查询本人作品。"
		}
		h.writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: result})
		return
	case "notifications/initialized", "notifications/cancelled":
		// 通知永不触发工具写入。
		w.WriteHeader(http.StatusAccepted)
		return
	case "ping":
		if modern {
			h.writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"resultType": "complete"}})
			return
		}
		h.writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}})
		return
	case "tools/list":
		tools := h.Backend.Tools()
		list := make([]map[string]any, 0, len(tools))
		for i := range tools {
			t := tools[i]
			if actor.Delegated() && !DelegationTool(&t) || !inProfile(profile(r), t.Name) {
				continue
			}
			access := h.Backend.ToolAccess(r.Context(), actor, &t)
			if !access.Visible {
				// 缓存旧列表仍会在调用时重新授权；列表不替代每次调用的领域策略。
				continue
			}
			item := map[string]any{
				"name":        t.Name,
				"_meta":       map[string]any{"yaji": map[string]any{"requiredScope": t.Scope, "hostOnly": t.HostOnly}},
				"description": t.Description, "inputSchema": t.InputSchema,
				"annotations": map[string]any{
					"readOnlyHint": t.ReadOnly, "destructiveHint": t.Destructive, "idempotentHint": t.Idempotent,
				},
			}
			if t.Deprecated {
				item["deprecated"] = true
				if t.Replacement != "" {
					item["replacedBy"] = t.Replacement
				}
			}
			if t.OutputSchema != nil {
				item["outputSchema"] = t.OutputSchema
			}
			list = append(list, item)
		}
		h.writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"resultType": "complete", "tools": list}})
		return
	case "tools/call":
		h.handleToolCall(w, r, actor, req)
		return
	default:
		status := http.StatusOK
		if modern {
			status = http.StatusNotFound
		}
		h.writeRPCStatus(w, status, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32601, Message: "未知方法：" + req.Method}})
	}
}

func (h *Handler) originAllowed(origin string) bool {
	normalized := strings.TrimRight(strings.TrimSpace(origin), "/")
	for _, allowed := range h.AllowedOrigins {
		if strings.EqualFold(strings.TrimRight(strings.TrimSpace(allowed), "/"), normalized) {
			return true
		}
	}
	if len(h.AllowedOrigins) == 0 && h.Origin != "" {
		return strings.EqualFold(strings.TrimRight(h.Origin, "/"), normalized)
	}
	return false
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
		// 未知工具是协议错误，不是业务拒绝，也不发授权 challenge。
		h.writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: -32602, Message: "未知工具：" + params.Name}})
		return
	}
	access := h.Backend.ToolAccess(r.Context(), actor, tool)
	if !access.Allowed {
		// 角色/注册客户端/实例功能拒绝：已通过认证的工具调用返回 isError，
		// 不发 OAuth challenge，避免诱导永远无法满足的重授权。
		h.writeToolError(w, req.ID, &ToolError{
			Code: cmp.Or(access.DeniedCode, "forbidden"), Message: access.Reason,
			Details:   map[string]any{"requestable": false},
			NextSteps: []string{"该操作需要账号角色或实例功能支持；重新授权不会改变结果"},
		})
		return
	}
	if !access.Visible {
		if access.Requestable {
			h.writeInsufficientScope(w, req.ID, tool.Scope)
			return
		}
		h.writeToolError(w, req.ID, &ToolError{
			Code: "forbidden", Message: "当前授权缺少作用域 " + tool.Scope + "，且该账号/客户端无法补授",
			Details:   map[string]any{"requiredScope": tool.Scope, "requestable": false},
			NextSteps: []string{"使用具备该权限的账号或改变客户端注册范围"},
		})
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
	// arguments=null 沿用空对象的既有语义；显式对象才进入严格校验。
	if argObj == nil {
		argObj = map[string]json.RawMessage{}
		args = json.RawMessage("{}")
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
	// GA 契约：入参按工具 inputSchema 校验结构。未知字段返回 unknown_field，
	// 类型/必填/嵌套结构不符返回 invalid_params；枚举/长度/范围等业务值域仍由
	// 业务 handler 校验并返回与 HTTP 一致的错误码。校验失败不进入业务 dispatch，
	// 避免未知字段被静默忽略后返回看似成功的结果。
	if terr := ValidateArguments(tool, args); terr != nil {
		h.writeToolError(w, req.ID, terr)
		return
	}
	content, terr := h.Backend.CallTool(r, actor, tool, args, idemKey)
	if terr != nil {
		h.writeToolError(w, req.ID, terr)
		return
	}
	if mode := profile(r); mode != "" && mode != "full" {
		content = concise(params.Name, content)
	}
	text, _ := json.Marshal(content)
	h.writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{
		"resultType":        "complete",
		"content":           []map[string]any{{"type": "text", "text": string(text)}},
		"structuredContent": content,
		"isError":           false,
	}})
}

// writeToolError 返回 MCP 工具级错误（isError:true），HTTP 状态保持 200，
// 与协议/认证错误分层。敏感工具的短时指令错误走同一形状。
func (h *Handler) writeToolError(w http.ResponseWriter, id json.RawMessage, terr *ToolError) {
	errObj := map[string]any{
		"code": terr.Code, "message": terr.Message, "details": terr.Details, "nextSteps": terr.NextSteps,
	}
	if errObj["details"] == nil {
		errObj["details"] = map[string]any{}
	}
	text, _ := json.Marshal(errObj)
	h.writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: id, Result: map[string]any{
		"resultType":        "complete",
		"content":           []map[string]any{{"type": "text", "text": string(text)}},
		"structuredContent": errObj,
		"isError":           true,
	}})
}

func (h *Handler) writeInsufficientScope(w http.ResponseWriter, id json.RawMessage, scope string) {
	meta := strings.TrimRight(h.Origin, "/") + "/.well-known/oauth-protected-resource/mcp"
	w.Header().Set("WWW-Authenticate",
		fmt.Sprintf(`Bearer error="insufficient_scope", scope="%s", resource_metadata="%s"`, scope, meta))
	h.writeRPCStatus(w, http.StatusForbidden, rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{
		Code: -32003, Message: "授权作用域不足，需要 " + scope,
		Data: map[string]any{"code": "insufficient_scope", "requiredScope": scope, "requestable": true,
			"nextSteps": []string{"重新完成 OAuth 授权并请求 scope " + scope + " 后重试"}},
	}})
}

var protocolDate = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)

func supportedProtocolVersion(v string) bool {
	for _, supported := range SupportedProtocolVersions {
		if v == supported {
			return true
		}
	}
	return false
}

// negotiateProtocol 只回真实支持的版本：客户端提议受支持则沿用，否则返回最新支持版本。
func negotiateProtocol(raw json.RawMessage) string {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if json.Unmarshal(raw, &p) == nil && supportedProtocolVersion(p.ProtocolVersion) {
		return p.ProtocolVersion
	}
	return SupportedProtocolVersions[0]
}

func (h *Handler) write401(w http.ResponseWriter, err *httpx.APIError) {
	meta := strings.TrimRight(h.Origin, "/") + "/.well-known/oauth-protected-resource/mcp"
	w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata="%s", error="invalid_token"`, meta))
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

// accessCache 是单次 tools/list 或 tools/call 内的请求级缓存。
type accessCache struct {
	mu      sync.Mutex
	loaded  bool
	scopes  []string
	loadErr error
}

type accessCacheKey struct{}

// WithAccessCache 给一次 MCP 请求挂上入口判定缓存。
func WithAccessCache(ctx context.Context) context.Context {
	return context.WithValue(ctx, accessCacheKey{}, &accessCache{})
}

// AccessCacheFrom 取出请求级缓存（可能为 nil）。
func AccessCacheFrom(ctx context.Context) *accessCache {
	v, _ := ctx.Value(accessCacheKey{}).(*accessCache)
	return v
}

// CachedRequestableScopes 用请求级缓存加载可补授 scope；加载失败按空集合处理，
// 只影响是否发 challenge，不影响实际授权（缺失 scope 仍被拒绝）。
func CachedRequestableScopes(ctx context.Context, load func() ([]string, error)) []string {
	cache := AccessCacheFrom(ctx)
	if cache == nil {
		scopes, _ := load()
		return scopes
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if !cache.loaded {
		cache.scopes, cache.loadErr = load()
		cache.loaded = true
	}
	return cache.scopes
}
