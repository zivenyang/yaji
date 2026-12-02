package analytics

import (
	"net"
	"net/url"
	"regexp"
	"strings"
)

// 来源分类（docs/publish-model-p3-plan.md §5）：
//   - feed：同源发现流；
//   - search：同源搜索；
//   - user：同源用户空间；
//   - direct：无 Referer、同源作品/工作台等直接访问；
//   - external:<domain>：外站来源，只保留小写域名，不保留路径/query/完整 URL。
//
// 该函数只用于 work.view 的 analytics_events.source；其它事件保留
// download/preview/fork 等短值，不进入来源日表。
var externalHostRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9.-]{0,118}[a-z0-9])?$`)

// ClassifyReferrer 把 Referer 归一为固定来源枚举。publicOrigin 是实例主站 origin。
// 输入可以是完整 URL；非法/超长外站域名失败关闭为 direct。
func ClassifyReferrer(referer, publicOrigin string) string {
	referer = strings.TrimSpace(referer)
	if referer == "" {
		return "direct"
	}
	ref, err := url.Parse(referer)
	if err != nil || ref.Host == "" {
		return "direct"
	}
	origin, err := url.Parse(strings.TrimSpace(publicOrigin))
	if err == nil && origin.Host != "" &&
		strings.EqualFold(ref.Host, origin.Host) && strings.EqualFold(ref.Scheme, origin.Scheme) {
		path := ref.Path
		switch {
		case path == "" || path == "/":
			if strings.TrimSpace(ref.Query().Get("q")) != "" {
				return "search"
			}
			return "feed"
		case path == "/search" || strings.HasPrefix(path, "/search/"):
			return "search"
		case strings.HasPrefix(path, "/users/"):
			return "user"
		default:
			// 作品详情页、Studio、后台等站内跳转都按 direct 处理；
			// 不把内部路径写进来源。
			return "direct"
		}
	}
	host := strings.ToLower(strings.TrimSuffix(ref.Hostname(), "."))
	if host == "" || len(host) > 120 || !externalHostRe.MatchString(host) || net.ParseIP(host) != nil {
		return "direct"
	}
	return "external:" + host
}

// IsValidReferrerSource 判断来源值是否满足日表约束（供测试/防御使用）。
func IsValidReferrerSource(source string) bool {
	switch source {
	case "feed", "search", "user", "direct":
		return true
	}
	if strings.HasPrefix(source, "external:") {
		host := strings.TrimPrefix(source, "external:")
		return len(host) <= 120 && externalHostRe.MatchString(host) && net.ParseIP(host) == nil
	}
	return false
}
