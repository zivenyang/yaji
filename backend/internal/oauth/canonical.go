package oauth

// 实例 canonical origin 归一：OAuth issuer、resource（RFC 8707）、授权码与
// access/refresh token 绑定值、/mcp 验票都只使用 PublicOrigin 这一个受信来源。
//
// 本地/Docker 部署常见把同一实例同时用 localhost 与 127.0.0.1 打开。canonical
// origin 只能是其中一个（YAJI_DOCKER_PUBLIC_ORIGIN）。为了让另一个 loopback
// 拼写不会得到不直观的 invalid_target：
//   1. resource 参数中与 canonical origin 同 scheme、同端口的 loopback 别名
//      （localhost / 127.0.0.0/8 / ::1）归一为 canonical origin；
//   2. 浏览器打开授权页时若 Host 是这类别名，308 到 canonical origin，
//      复用同一登录 Cookie，而不是在别名 host 上生成第二套会话。
// 生产域名（非 loopback）不接受任何别名，受信资源集合保持不变。

import (
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"yaji/internal/httpx"
	"yaji/internal/policy"
)

// canonicalOrigin 返回配置的 canonical origin（去掉末尾斜杠）。
func (s *Server) canonicalOrigin() string {
	if s.Cfg == nil {
		return ""
	}
	return strings.TrimRight(strings.TrimSpace(s.Cfg.PublicOrigin), "/")
}

// invalidTargetMessage 说明受信 resource 的取值，避免客户端只看到
// “不是受信资源”后不知道该用哪个 origin（127.0.0.1 vs canonical）。
func (s *Server) invalidTargetMessage() string {
	origin := s.canonicalOrigin()
	if origin == "" {
		return "resource 不是本实例的受信资源"
	}
	return "resource 必须是本实例 canonical origin " + origin + " 或其 " + origin + "/mcp"
}

// loopbackAliasResource 把客户端显式 resource 归一为 canonical 值。
// 只接受实例 API 资源（origin）或 MCP 资源（origin/mcp）；空值由调用方处理。
func (s *Server) loopbackAliasResource(raw string) (string, bool) {
	canonical := s.canonicalOrigin()
	if canonical == "" {
		return "", false
	}
	origin, err := url.Parse(canonical)
	if err != nil || origin.Scheme == "" || origin.Host == "" || origin.User != nil {
		return "", false
	}
	// 只有 canonical origin 自身是 loopback 时才启用别名归一；
	// 生产域名不允许 127.0.0.1/其它主机名冒充同一 audience。
	if !isLoopbackHost(origin.Hostname()) {
		return "", false
	}
	target, err := url.Parse(raw)
	if err != nil || target.Scheme == "" || target.Host == "" || target.User != nil {
		return "", false
	}
	if target.RawQuery != "" || target.Fragment != "" {
		return "", false
	}
	if target.Path != "" && target.Path != "/mcp" {
		return "", false
	}
	if !strings.EqualFold(target.Scheme, origin.Scheme) {
		return "", false
	}
	if !isLoopbackHost(target.Hostname()) {
		return "", false
	}
	if effectivePort(target.Scheme, target.Port()) != effectivePort(origin.Scheme, origin.Port()) {
		return "", false
	}
	if target.Path == "/mcp" {
		return canonical + "/mcp", true
	}
	return canonical, true
}

// canonicalHostRedirect 判断请求 Host 是否是需要重定向到 canonical origin 的
// loopback 别名；返回 canonical origin。canonical 自身或非 loopback 返回 false。
func (s *Server) canonicalHostRedirect(host string) (string, bool) {
	canonical := s.canonicalOrigin()
	if canonical == "" || host == "" {
		return "", false
	}
	origin, err := url.Parse(canonical)
	if err != nil || origin.Scheme == "" || origin.Host == "" || origin.User != nil {
		return "", false
	}
	if !isLoopbackHost(origin.Hostname()) {
		return "", false
	}
	if strings.EqualFold(host, origin.Host) {
		return "", false
	}
	hostname, port := splitHostPort(host)
	if hostname == "" || !isLoopbackHost(hostname) {
		return "", false
	}
	if effectivePort(origin.Scheme, port) != effectivePort(origin.Scheme, origin.Port()) {
		return "", false
	}
	return canonical, true
}

// withCanonicalOriginRedirect 把浏览器经 loopback 别名打开授权页的 GET 请求
// 308 到 canonical origin（保留 path/query）。授权页是唯一需要浏览器会话的
// OAuth 入口；token/register 等以 Bearer/表单为主，resource 已由别名归一秒级
// 处理，不做重定向以免不支持 308 的客户端中断。
func (s *Server) withCanonicalOriginRedirect(next http.Handler) http.Handler {
	if s.canonicalOrigin() == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/oauth/authorize" {
			if canonical, ok := s.canonicalHostRedirect(r.Host); ok {
				httpx.SetCache(w, string(policy.CachePrivateNoStore), "")
				http.Redirect(w, r, canonical+r.URL.RequestURI(), http.StatusPermanentRedirect)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// isLoopbackHost 判断 host 是否为回环拼写：localhost、127.0.0.0/8 或 ::1。
func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	h = strings.TrimPrefix(h, "[")
	h = strings.TrimSuffix(h, "]")
	if h == "" {
		return false
	}
	if h == "localhost" || h == "::1" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// splitHostPort 拆分 Host 头；缺省端口返回空字符串（由 effectivePort 补齐）。
func splitHostPort(host string) (string, string) {
	if h, p, err := net.SplitHostPort(host); err == nil {
		return h, p
	}
	// 无端口（含裸 IPv6 字面量）。
	return strings.Trim(host, "[]"), ""
}

// effectivePort 返回 URL 生效端口（http=80、https=443），用于别名比较。
func effectivePort(scheme, port string) string {
	if port != "" {
		return port
	}
	switch strings.ToLower(scheme) {
	case "http":
		return strconv.Itoa(80)
	case "https":
		return strconv.Itoa(443)
	}
	return ""
}
