package api

// MCP（Streamable HTTP）传输层认证：只接受 Authorization: Bearer 的 OAuth access token。
//
// 复评 P1-08：MCP 不得复用 Web Cookie 会话，也不得从用户角色推导 scope；
// 工具授权只信 oauth_tokens.scope（mcp.Handler 再按工具 scope 与 admin 角色双条件校验）。

import (
	"net/http"

	"yaji/internal/auth"
	"yaji/internal/httpx"
)

// MCPAuthenticator 构造 mcp.Handler.Authenticate 使用的认证函数。
func MCPAuthenticator(authSvc *auth.Service) func(*http.Request) (*auth.Actor, *httpx.APIError) {
	return func(r *http.Request) (*auth.Actor, *httpx.APIError) {
		actor, ae := authSvc.ResolveBearer(r)
		if ae != nil {
			return nil, ae
		}
		if actor == nil {
			return nil, httpx.Err(http.StatusUnauthorized, "invalid_token",
				"MCP 只接受 OAuth Bearer 访问令牌；Web Cookie 会话不可用于 MCP")
		}
		// 防御性：MCP 入口只允许 Bearer 类型，不接受 Cookie 派生的 actor。
		if actor.AuthType != auth.AuthBearer {
			return nil, httpx.Err(http.StatusUnauthorized, "invalid_token", "MCP 只接受 Bearer 访问令牌")
		}
		return actor, nil
	}
}
