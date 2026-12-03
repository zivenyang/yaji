package api

// P4 实例级滥用边界（限流/配额）：
//
//   - 登录/LDAP 登录、注册、上传创建、Registry/包/统计查询使用进程内令牌桶；
//   - 只做“防滥用”最小边界，不替代领域配额（上传会话上限、Issue 24h 计数等）；
//   - 超限统一 429 `rate_limited` + Retry-After，复用既有错误码，不新增契约码；
//   - 单实例内存态：重启清零、不跨实例共享（GA 单实例口径，见 docs/security-baseline.md）；
//   - 默认阈值按 e2e/压测留余量，可用 YAJI_RATE_LIMIT_* 覆盖，0 表示禁用该桶。

import (
	"net/http"
	"strings"

	"yaji/internal/config"
	"yaji/internal/httpx"
)

type apiRateLimiters struct {
	login    *httpx.RateLimiter
	register *httpx.RateLimiter
	upload   *httpx.RateLimiter
	read     *httpx.RateLimiter
	mcp      *httpx.RateLimiter
}

func (s *Server) initRateLimiters() {
	if s.Cfg == nil || !s.Cfg.RateLimitEnabled {
		return
	}
	s.limiters = apiRateLimiters{
		login:    httpx.NewRateLimiter(s.Cfg.RateLimitLoginPerMin),
		register: httpx.NewRateLimiter(s.Cfg.RateLimitRegisterPerMin),
		upload:   httpx.NewRateLimiter(s.Cfg.RateLimitUploadPerMin),
		read:     httpx.NewRateLimiter(s.Cfg.RateLimitReadPerMin),
		mcp:      httpx.NewRateLimiter(s.Cfg.RateLimitMCPPerMin),
	}
}

// rateLimitMiddleware 在认证/操作记录之前快速拒绝超额流量（避免 DB 写入放大）。
func (s *Server) rateLimitMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if limiter, key := s.rateLimitTarget(r); limiter != nil && limiter.Enabled() {
			if ok, retryAfter := limiter.Allow(key); !ok {
				httpx.WriteRateLimited(w, r, retryAfter)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// MCPRequestRateLimit 是 /mcp 的传输层粗粒度限流（认证前、按客户端 IP）。
//
// /mcp 挂在根 mux，不经过 Server.middleware；因此由入口（cmd/yajid）用本包装器
// 覆盖 POST /mcp。认证后 mcp.Handler 另有按账号的 tools/call 细粒度限流；
// 两层都是单实例进程内令牌桶，重启清零、不跨实例共享。
func MCPRequestRateLimit(cfg *config.Config, next http.Handler) http.Handler {
	if cfg == nil || !cfg.RateLimitEnabled || cfg.RateLimitMCPPerMin <= 0 {
		return next
	}
	limiter := httpx.NewRateLimiter(cfg.RateLimitMCPPerMin)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/mcp" {
			key := "ip:" + cfg.ClientIP(r.RemoteAddr, r.Header.Get("X-Forwarded-For"))
			if ok, retryAfter := limiter.Allow(key); !ok {
				httpx.WriteRateLimited(w, r, retryAfter)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// NewMCPToolRateLimiter 构造 /mcp tools/call 的按账号细粒度限流器（nil=禁用）。
func NewMCPToolRateLimiter(cfg *config.Config) *httpx.RateLimiter {
	if cfg == nil || !cfg.RateLimitEnabled || cfg.RateLimitMCPPerMin <= 0 {
		return nil
	}
	return httpx.NewRateLimiter(cfg.RateLimitMCPPerMin)
}

// rateLimitTarget 返回该请求命中的桶与 key；未命中返回 nil。
// key 使用客户端 IP；不记录/不回显 IP，仅作为内存 map key。
func (s *Server) rateLimitTarget(r *http.Request) (*httpx.RateLimiter, string) {
	if s.Cfg == nil || !s.Cfg.RateLimitEnabled {
		return nil, ""
	}
	ip := "ip:" + s.realClientIP(r)
	p := r.URL.Path
	switch {
	case r.Method == http.MethodPost && (p == "/api/auth/login" || p == "/api/auth/ldap"):
		return s.limiters.login, ip
	case r.Method == http.MethodPost && p == "/api/auth/register":
		return s.limiters.register, ip
	case r.Method == http.MethodPost && p == "/api/transfers/uploads":
		return s.limiters.upload, ip
	}
	if isReadHeavyQuery(r.Method, p) {
		return s.limiters.read, ip
	}
	return nil, ""
}

// isReadHeavyQuery 标记 Registry/包/统计等公开读接口：成本高、易被爬取/放大，
// 但阈值默认较高，不影响正常浏览与 e2e。
func isReadHeavyQuery(method, p string) bool {
	if method != http.MethodGet && method != http.MethodHead {
		return false
	}
	switch {
	case strings.HasPrefix(p, "/api/registry/"), strings.HasPrefix(p, "/api/packages/"),
		strings.HasPrefix(p, "/api/licenses"):
		return true
	case strings.HasSuffix(p, "/stats"):
		return true
	case strings.Contains(p, "/analytics"):
		return true
	}
	return false
}
