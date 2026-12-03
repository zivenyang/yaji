package api

// MCP（Streamable HTTP）传输层认证：只接受绑定 MCP canonical resource 的
// OAuth access token。
//
// 复评 P1-08 / 远程 MCP AR-1：MCP 不得复用 Web Cookie 会话，不得从用户角色推导
// scope；也不接受实例 API resource 的 Bearer。工具入口判定只信 oauth_tokens 的
// scope/role 与注册客户端事实（见 Server.ToolAccess）。

import (
	"net/http"

	"yaji/internal/auth"
	"yaji/internal/httpx"
)

// MCPAuthenticator 构造 mcp.Handler.Authenticate 使用的认证函数。
// 凭据必须显式绑定 <PublicOrigin>/mcp；升级前无 resource 的 token 只按实例 API
// 资源解释，不能进入 /mcp。
func MCPAuthenticator(authSvc *auth.Service) func(*http.Request) (*auth.Actor, *httpx.APIError) {
	return func(r *http.Request) (*auth.Actor, *httpx.APIError) {
		actor, ae := authSvc.ResolveBearer(r)
		if ae != nil {
			return nil, ae
		}
		if actor == nil {
			return nil, httpx.Err(http.StatusUnauthorized, "invalid_token",
				"MCP 只接受绑定 /mcp 资源的 OAuth Bearer 访问令牌；Web Cookie 与实例 API 令牌不可用于 MCP")
		}
		// 防御性：MCP 入口只允许 Bearer 类型，不接受 Cookie 派生的 actor。
		if actor.AuthType != auth.AuthBearer {
			return nil, httpx.Err(http.StatusUnauthorized, "invalid_token", "MCP 只接受 Bearer 访问令牌")
		}
		if !authSvc.BoundToResource(actor, authSvc.MCPResource()) {
			return nil, httpx.Err(http.StatusUnauthorized, "invalid_token",
				"访问令牌绑定的资源不是本实例的 MCP 资源，请重新完成 /mcp 的 OAuth 授权")
		}
		return actor, nil
	}
}
