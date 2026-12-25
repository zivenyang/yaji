// Package app 组装雅集主进程的真实公开入口：/mcp、/oauth、/.well-known、
// /api 与 SPA 回退共享同一套生产中间件、认证与限流配置。
//
// 生产入口（cmd/yajid）与集成测试必须使用本包，避免“生产一套、测试另一套”
// 的入口/认证漂移（ROOT-CAUSE-AND-FIX-PLAN.md AR-1）。
package app

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"yaji/internal/api"
	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/mcp"
	"yaji/internal/oauth"
	"yaji/internal/storage"
)

// App 是组装后的主站入口与对外可见的服务对象。
type App struct {
	API   *api.Server
	OAuth *oauth.Server
	MCP   *mcp.Handler
	Root  http.Handler
}

// Build 用当前配置与依赖装配真实公开路由。调用方负责迁移、bucket 与后台 worker。
func Build(cfg *config.Config, store *db.Store, blob storage.Store, logger *slog.Logger) *App {
	apiSrv := api.New(cfg, store, blob)
	// 单实例重启后清退上一进程遗留的 complete 冻结代次，使“无幂等键”的
	// 原 uploadId 重试也能立即续办，而不是等待上传 TTL。
	if n, err := apiSrv.ReleaseAllCompletionClaims(context.Background()); err != nil {
		if logger != nil {
			logger.Warn("启动清退上传完成代次失败（继续启动）", "error", err)
		}
	} else if n > 0 && logger != nil {
		logger.Info("启动清退遗留上传完成代次", "count", n)
	}

	oauthSrv := oauth.New(cfg, store)
	oauthSrv.ReviewCheck = apiSrv.ReviewCheck
	if cfg.RateLimitEnabled {
		oauthSrv.SetRateLimiter(httpx.NewRateLimiter(cfg.RateLimitOAuthPerMin))
	}
	mcpHandler := &mcp.Handler{
		Backend:        apiSrv,
		Origin:         cfg.PublicOrigin,
		MCPResource:    cfg.MCPResource,
		AllowedOrigins: cfg.MCPAllowedOrigins,
		Logger:         logger,
		RateLimiter:    api.NewMCPToolRateLimiter(cfg),
		Authenticate:   api.MCPAuthenticator(apiSrv.Auth),
	}

	root := http.NewServeMux()
	root.Handle("/mcp", api.MCPRequestRateLimit(cfg, apiSrv.M5MCP(apiSrv.ReviewedMCP(mcpHandler, mcpHandler.RateLimiter), mcpHandler.RateLimiter)))
	root.Handle("/oauth/", oauthSrv.Handler())
	root.Handle("/.well-known/oauth-authorization-server", oauthSrv.Handler())
	root.Handle("/.well-known/oauth-protected-resource", oauthSrv.Handler())
	root.Handle("/.well-known/oauth-protected-resource/mcp", oauthSrv.Handler())
	root.Handle("/internal/", http.NotFoundHandler())
	root.Handle("/", apiSrv.Handler())

	return &App{
		API: apiSrv, OAuth: oauthSrv, MCP: mcpHandler,
		Root: api.SecurityHeaders(cfg, root),
	}
}

// RebindOrigin 供隔离测试在 httptest 端口确定后重新绑定受信 origin。
// 生产不得调用；它只修改同一配置对象与组装对象，不引入新的资源判定来源。
func (a *App) RebindOrigin(origin string) {
	origin = strings.TrimRight(origin, "/")
	a.API.Cfg.PublicOrigin = origin
	a.API.Cfg.MCPResource = origin + "/mcp"
	a.API.Cfg.MCPAllowedOrigins = []string{origin}
	a.OAuth.Cfg.PublicOrigin = origin
	a.MCP.Origin = origin
	a.MCP.MCPResource = origin + "/mcp"
	a.MCP.AllowedOrigins = []string{origin}
}
