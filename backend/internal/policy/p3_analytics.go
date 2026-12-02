package policy

import "yaji/internal/workstate"

// P3 运营统计策略（docs/publish-model-p3-plan.md §6）。
//
// 统计只返回聚合，不返回个体访客。权限边界：
//   - 账户级统计：登录用户只能看自己拥有的作品（管理员也不例外，管理员看自己的账户）；
//   - 作品级统计：所有者可看自己作品（含 private/归档/下架历史）；
//     管理员 + yaji:admin 只看公开/已下架（曾公开）作品的聚合，不能读从未公开的 private；
//   - 匿名一律 401；非所有者对公开作品 403，对 private 作品 404（不泄露存在性）；
//   - 响应恒 private,no-store + Vary: Cookie, Authorization。
const (
	ActionReadAnalytics        Action = "read_analytics"
	ActionReadAccountAnalytics Action = "read_account_analytics"
)

// EvaluateWorkAnalytics 是作品级统计的唯一授权入口。
func EvaluateWorkAnalytics(v Viewer, w WorkFacts) Decision {
	if v.Anonymous {
		return deny(codeUnauthorized, 401, "需要登录后查看统计")
	}
	d := allowed(true, false, false)
	d.Cache = CachePrivateNoStore
	d.Vary = VaryIdentity
	if v.IsOwner(w) {
		return d
	}
	if v.IsAdmin() && v.HasScope("yaji:admin") {
		// 管理员治理可见范围与 ActionAdminRead 一致：公开/归档/已下架；从未公开 private 一律 404。
		if !workstate.EffectiveState(asWork(w)).IsPublic() {
			return deny(codeNotFound, 404, "资源不存在")
		}
		return d
	}
	if !workstate.EffectiveState(asWork(w)).IsPublic() {
		return deny(codeNotFound, 404, "资源不存在")
	}
	return deny(codeForbidden, 403, "只有作品所有者可以查看统计")
}

// EvaluateAccountAnalytics 是账户级统计的授权入口：只要求登录，数据范围由查询限定为本人作品。
func EvaluateAccountAnalytics(v Viewer) Decision {
	if v.Anonymous {
		return deny(codeUnauthorized, 401, "需要登录后查看统计")
	}
	d := allowed(true, false, false)
	d.Cache = CachePrivateNoStore
	d.Vary = VaryIdentity
	return d
}
