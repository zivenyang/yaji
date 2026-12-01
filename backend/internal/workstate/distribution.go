package workstate

// 分发策略（P0-02）：
//
// 分发 = 把版本字节（确定性 tarball / 预览文件）交给客户端。它比“读取元数据”更严格：
// 只有“公开且未下架 + allowDownload=true + 版本 published”才允许出字节；
// 私有、下架、隔离、撤回、未发布一律不出字节。owner/admin 的治理读只读元数据，
// 不能借角色绕过；ticket 是凭证 URL，响应必须 private/no-store。
//
// 三入口（票据签发/兑换、包 dist、Registry dist/files）必须共用本函数与缓存常量，
// 避免某个入口单独遗漏 allowDownload 或下架检查。

const (
	// CodeDownloadDisabled 分发被拒绝（allowDownload=false，或私有作品 owner 请求分发字节）。
	// 统一用契约新增错误码 download_disabled（403），不再使用 distribution_forbidden。
	CodeDownloadDisabled = "download_disabled"
)

const (
	// CacheControlPrivateNoStore 用于私有/凭证/治理只读响应，禁止任何共享缓存。
	CacheControlPrivateNoStore = "private, no-store"
	// CacheControlPublicMetadata 用于公开作品/版本/包元数据（契约 §10.5 短缓存）。
	CacheControlPublicMetadata = "public, max-age=30, must-revalidate"
	// CacheControlPublicDist 用于公开分发字节的短缓存；精确版长缓存由 Registry 入口分层。
	CacheControlPublicDist = "public, max-age=60, must-revalidate"
)

// CanDistribute 判断 viewer 能否取得该版本的分发字节；nil 表示允许。
//
// 判定顺序：
//  1. 私有可见性：一律不分发；匿名/非 owner 返回 not_found 隐藏存在性，
//     owner 返回 distribution_forbidden（治理读≠分发）。
//  2. 下架：一律不分发，返回 work_taken_down（公开面由调用方按实例配置 410/404）。
//  3. allowDownload=false：公开可见作品对所有角色一律 403 download_disabled。
//  4. 版本状态：隔离版本 owner/admin 返回 work_quarantined 409、其他 version_not_found；
//     撤回/未发布/不存在统一 version_not_found，绝不回退。
//  5. 通过：公开未下架 + 已发布 + 允许下载。
func CanDistribute(w Work, ver VersionRef, viewer Viewer, allowDownload bool) *Error {
	state := EffectiveState(w)
	// 1) 私有（含私有归档/私有下架）不提供字节。
	if !state.IsPublic() {
		if viewer.IsOwner(w) {
			return &Error{Code: CodeDownloadDisabled, HTTPStatus: statusForbidden, Message: "私有作品不提供分发，仅所有者可读取元数据"}
		}
		return errNotFound()
	}
	// 2) 下架覆盖一切；owner/admin 治理读也只能看元数据。
	if state.IsTakenDown() {
		return errTakenDown()
	}
	// 3) allowDownload 是分发开关，owner/admin 也不能绕过。
	if !allowDownload {
		return &Error{Code: CodeDownloadDisabled, HTTPStatus: statusForbidden, Message: "作品已关闭下载"}
	}
	// 4) R-01：未确认法务/扫描阻断/非发布状态一律不可分发（owner/admin 也不出字节）。
	if !Exposable(w, ver) {
		if ver.Status == VersionQuarantined && (viewer.IsOwner(w) || viewer.IsAdmin()) {
			return errQuarantined()
		}
		return errVersionNotFound()
	}
	// 5) 版本必须已发布且在分发时仍有效。
	switch ver.Status {
	case VersionPublished:
		return nil
	case VersionQuarantined:
		if viewer.IsOwner(w) || viewer.IsAdmin() {
			return errQuarantined()
		}
		return errVersionNotFound()
	default:
		return errVersionNotFound()
	}
}

// errVersionNotFound 返回固定版本不可见的 404（撤回/隔离/未发布/不存在共用）。
func errVersionNotFound() *Error {
	return &Error{Code: CodeVersionNotFound, HTTPStatus: statusNotFound, Message: "指定版本不可见"}
}

// CacheControlForDistribution 返回分发响应（含票据兑换与包/Registry dist）的缓存策略。
// 允许时短缓存公开字节；拒绝/私有/凭证一律 private, no-store。
func CacheControlForDistribution(allowed bool) string {
	if allowed {
		return CacheControlPublicDist
	}
	return CacheControlPrivateNoStore
}

// CacheControlForMetadata 返回作品/版本元数据响应缓存策略：
// 公开可发现作品（活跃/归档）短缓存；下架/私有/治理只读响应禁止缓存。
func CacheControlForMetadata(w Work, viewer Viewer) string {
	state := EffectiveState(w)
	if state.IsPublicVisible() {
		return CacheControlPublicMetadata
	}
	return CacheControlPrivateNoStore
}

// CanPreview 判断 viewer 能否取得预览字节（预览票据签发与预览站兑换共用）。
//
// 预览不受 allowDownload 影响（lead 裁决）：只受可见性、治理状态与版本状态约束。
// 私有作品仅所有者可预览；下架作品一律拒绝（治理只读不预览）；仅 published 版本可预览。
func CanPreview(w Work, ver VersionRef, viewer Viewer) *Error {
	state := EffectiveState(w)
	if !state.IsPublic() {
		// A-03：私有 owner 预览也必须版本状态合法；撤回/隔离/未发布一律不可预览。
		if viewer.IsOwner(w) {
			switch ver.Status {
			case VersionPublished:
				return nil
			case VersionQuarantined:
				return errQuarantined()
			default:
				return errVersionNotFound()
			}
		}
		return errNotFound()
	}
	if state.IsTakenDown() {
		return errTakenDown()
	}
	// R-01：公开面预览同样要求法务/扫描/状态合格；owner/admin 治理预览保留（private,no-store）。
	if !viewer.IsOwner(w) && !viewer.IsAdmin() && !Exposable(w, ver) {
		if ver.Status == VersionQuarantined {
			return errVersionNotFound()
		}
		return errVersionNotFound()
	}
	switch ver.Status {
	case VersionPublished:
		return nil
	case VersionQuarantined:
		if viewer.IsOwner(w) || viewer.IsAdmin() {
			return errQuarantined()
		}
		return errVersionNotFound()
	default:
		return errVersionNotFound()
	}
}
