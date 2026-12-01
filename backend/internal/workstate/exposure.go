package workstate

import "yaji/internal/versionpipe"

// R-01：统一“可公开暴露”资格。
//
// 这是公开面（匿名/社区/包 API/Registry/预览/票据）判断某个已发布版本能否被
// 展示或分发字节的唯一事实源：工作必须是公开且未下架（归档只读仍可暴露），
// 版本必须是 published，且法务已确认（无冲突/低置信待确认）、凭据扫描未阻断。
//
// owner/admin 的治理视图可以额外读取元数据（private,no-store），但公开表示与
// 分发字节仍必须通过本函数；任何入口不得绕过。

// Exposable 判断版本是否可公开暴露（用于固定版/标签/default/latest/包/Registry/分发）。
func Exposable(w Work, ver Version) bool {
	if !EffectiveState(w).IsPublicVisible() {
		return false
	}
	// 唯一规则源：versionpipe.DecidePublicExposure（agent-3 纯函数）。
	// 本包装只负责作品级可见性（公开且未下架）与字段映射，避免两套 if 漂移。
	return versionpipe.PubliclyExposable(versionpipe.PublicExposureFacts{
		Status:                 ver.Status,
		LicenseSource:          ver.LicenseSource,
		LegalConflict:          ver.LegalConflict,
		LegalNeedsConfirmation: ver.LegalNeedsConfirmation,
		LicenseConfidence:      ver.LicenseConfidence,
		ScanBlocked:            ver.ScanBlocked,
	})
}

// SelectExposableVersions 在可公开暴露的版本集合上重算 default/latest/@next。
// default/latest 指针在公开表示中不得指向未确认/被阻断的版本；没有合格版本时返回空。
func SelectExposableVersions(w Work, refs []VersionRef) Selection {
	eligible := make([]VersionRef, 0, len(refs))
	for _, ref := range refs {
		if Exposable(w, ref) {
			eligible = append(eligible, ref)
		}
	}
	return SelectVersions(eligible)
}

// CacheControlForViewer 按身份与响应特权字段计算元数据缓存策略（R-02）：
//
//   - 任何 owner/admin/登录/凭证请求，或响应包含 legalDetection/未发布版本/私有来源等
//     特权字段时，一律 private, no-store；
//   - 只有完全匿名的公开可发现表示才允许公共短缓存（30s）。
//
// 调用方还应对可公共缓存响应设置 Vary: Cookie, Authorization。
func CacheControlForViewer(w Work, viewer Viewer, privileged bool) string {
	if privileged || !viewer.IsAnonymous() || viewer.IsAdmin() {
		return CacheControlPrivateNoStore
	}
	if EffectiveState(w).IsPublicVisible() {
		return CacheControlPublicMetadata
	}
	return CacheControlPrivateNoStore
}
