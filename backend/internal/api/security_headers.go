package api

// 主站全局安全响应头中间件（P4 GA 安全基线）。
//
// 覆盖范围：/api、/healthz、SPA 静态、/mcp、/oauth 与 /.well-known（入口在 cmd/yajid 用
// SecurityHeaders 包裹根 mux 时）。nginx 直接提供的 SPA HTML 需要在 nginx 层重复配置，
// 见 docs/security-baseline.md §4 的 nginx 清单。
//
// 规则：
//   - CSP 采用 SPA 可用最小策略：仅同源脚本/样式/图片/连接；frame-src 只允许预览站；
//     主站自身不允许被嵌入（frame-ancestors 'none'）；预览站 CSP 由 internal/preview 维护；
//   - HSTS 仅在 public 模式且 PublicOrigin=https 时下发；
//   - /api 响应在 handler 写入前预置 private,no-store，允许公开缓存的具体 handler 用
//     policy 结论覆盖（architecture/policy-kernel.md §1）；错误/私有响应不得被中间缓存。

import (
	"net/http"
	"net/url"
	"strings"

	"yaji/internal/config"
	"yaji/internal/httpx"
	"yaji/internal/policy"
)

// SecurityHeaders 为整个主站（含 /mcp、/oauth、SPA）附加安全响应头。
func SecurityHeaders(cfg *config.Config, next http.Handler) http.Handler {
	csp := contentSecurityPolicy(cfg)
	hsts := ""
	if cfg != nil && cfg.IsProductionLike() {
		if u, err := url.Parse(cfg.PublicOrigin); err == nil && u.Scheme == "https" && u.Host != "" {
			hsts = "max-age=31536000"
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		if hsts != "" {
			h.Set("Strict-Transport-Security", hsts)
		}
		// API 默认拒绝公共缓存；需要公共缓存的 handler 必须用 policy 结论覆盖。
		if strings.HasPrefix(r.URL.Path, "/api/") {
			httpx.SetCache(w, string(policy.CachePrivateNoStore), "")
		}
		next.ServeHTTP(w, r)
	})
}

// contentSecurityPolicy 构造 SPA 可用最小 CSP；预览站 origin 只进入 frame-src。
func contentSecurityPolicy(cfg *config.Config) string {
	frameSrc := []string{"'self'"}
	if cfg != nil {
		for _, raw := range []string{cfg.PreviewBaseURL} {
			u, err := url.Parse(strings.TrimSpace(raw))
			if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
				continue
			}
			origin := u.Scheme + "://" + u.Host
			dup := false
			for _, existing := range frameSrc {
				if existing == origin {
					dup = true
				}
			}
			if !dup {
				frameSrc = append(frameSrc, origin)
			}
		}
	}
	return "default-src 'self'; base-uri 'self'; object-src 'none'; frame-ancestors 'none'; " +
		"script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; " +
		"img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; " +
		"frame-src " + strings.Join(frameSrc, " ") + "; form-action 'self'; manifest-src 'self'"
}

// securityHeadersMiddleware 是 Server 内部对 mux 的包装（入口处 SecurityHeaders 仍可包裹根 mux）。
func (s *Server) securityHeadersMiddleware(next http.Handler) http.Handler {
	return SecurityHeaders(s.Cfg, next)
}
