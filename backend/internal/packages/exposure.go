package packages

import (
	"yaji/internal/model"
	"yaji/internal/policy"
)

// PubliclyExposableVersions 过滤出可出现在匿名公开面的版本（R-01）。
//
// 包 API（packument/解析/版本列表）与 Registry 必须与 works 详情使用同一判定；
// 规则唯一来源是 versionpipe.DecidePublicExposure（法务+扫描+版本状态）。
// 被隐藏版本不得出现在版本列表、tag/default 解析或精确解析中。
func PubliclyExposableVersions(versions []model.WorkVersion) []model.WorkVersion {
	out := make([]model.WorkVersion, 0, len(versions))
	for i := range versions {
		v := &versions[i]
		facts := policy.VersionFactsFrom(v.ID, v.Status, v.LicenseSource, v.LegalDetection, v.ScanFindings, v.ScanState, v.DistSHA256 != nil)
		if policy.ExposeVersion(policy.WorkFacts{Visibility: "public", Moderation: "clear"}, facts) {
			out = append(out, *v)
		}
	}
	return out
}
