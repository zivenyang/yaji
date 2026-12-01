package packages

import (
	"sort"
	"strings"

	"yaji/internal/model"
	"yaji/internal/semver"
)

// DistTags 返回 packument 的 distTags（§10.5）：
//   - latest 取 works.default_version_id 指向的默认正式版 SemVer，没有则 nil；
//   - next 取已发布版本中最高的预发布 SemVer，没有则 nil。
//
// 注意设计区分：@latest 解析用 default_version_id；packument.latestVersion
// 展示用 works.latest_version_id（可能指向预发布），二者不在此重算。
func DistTags(defaultVersion *model.WorkVersion, versions []model.WorkVersion) (latest, next *string) {
	if defaultVersion != nil && defaultVersion.Status == "published" && !defaultVersion.Prerelease {
		s := defaultVersion.Semver
		latest = &s
	}
	if v := HighestPrerelease(versions); v != nil {
		s := v.Semver
		next = &s
	}
	return latest, next
}

// HighestPrerelease 返回已发布版本中最高的预发布版本；没有则返回 nil。
//
// P1-09：预发布身份只认显式 `version.prerelease` 字段，不用 SemVer 后缀兜底；
// 因此作者可以把带后缀的版本标记为正式版（prerelease=false）而不进入 next。
func HighestPrerelease(versions []model.WorkVersion) *model.WorkVersion {
	var best *model.WorkVersion
	for i := range versions {
		v := &versions[i]
		if !v.Prerelease {
			continue
		}
		if best == nil || semverGreater(v.Semver, best.Semver) {
			best = v
		}
	}
	return best
}

// SelectVersionForRef 按 `latest` / `next` / 精确 SemVer 选择版本。
//
// versions 必须是已发布版本（含预发布）：
//   - latest 只认 defaultVersionID 指针且必须是非预发布已发布版本，否则 no_stable_version；
//   - next 取显式 prerelease=true 的最高版本（按 SemVer 优先级排序），没有则 no_prerelease；
//   - 精确版本按 P0-04 严格匹配：只接受“一个明确前导 v/V + 合法 SemVer”，比较完整
//     规范化标识（含 build metadata），**不做 SemVer 优先级兜底**；因此
//     `1.0.0` 不会命中 `1.0.0+first`，多义/找不到一律 version_not_found。
func SelectVersionForRef(versions []model.WorkVersion, defaultVersionID *string, selector string) (*model.WorkVersion, error) {
	ref := strings.ToLower(strings.TrimSpace(selector))
	ref = strings.TrimPrefix(ref, "@") // 兼容 @latest/@next（包引用/Registry 标签）
	switch ref {
	case "", "latest":
		if defaultVersionID == nil || *defaultVersionID == "" {
			return nil, &VersionError{Code: CodeNoStableVersion}
		}
		for i := range versions {
			v := &versions[i]
			if v.ID != *defaultVersionID {
				continue
			}
			if v.Status != "published" || v.Prerelease {
				return nil, &VersionError{Code: CodeNoStableVersion}
			}
			return v, nil
		}
		return nil, &VersionError{Code: CodeNoStableVersion}
	case "next":
		if v := HighestPrerelease(versions); v != nil {
			return v, nil
		}
		return nil, &VersionError{Code: CodeNoPrerelease}
	}
	want, ok := semver.CanonicalExact(selector)
	if !ok {
		return nil, &VersionError{Code: CodeVersionNotFound}
	}
	// 严格完整标识匹配（含 build metadata）；不按优先级兜底，保证 +first/+second 各自命中。
	for i := range versions {
		if got, ok := semver.CanonicalExact(versions[i].Semver); ok && got == want {
			return &versions[i], nil
		}
	}
	return nil, &VersionError{Code: CodeVersionNotFound}
}

// SortPublishedVersions 按 SemVer 降序排序已发布版本；同优先级按发布时间降序、ID 兜底。
// 版本号非法的历史数据排在最后，保证输出稳定。
func SortPublishedVersions(versions []model.WorkVersion) {
	sort.SliceStable(versions, func(i, j int) bool {
		cmp, err := semver.CompareStrings(versions[i].Semver, versions[j].Semver)
		switch {
		case err == nil && cmp != 0:
			return cmp > 0
		case err != nil:
			// 非法版本整体靠后；两者都非法时按原始字符串降序。
			_, jErr := semver.Parse(versions[j].Semver)
			if jErr == nil {
				return false
			}
			return versions[i].Semver > versions[j].Semver
		}
		// 优先级相同：较新的 published_at 在前，其次 ID。
		pi, pj := versions[i].PublishedAt, versions[j].PublishedAt
		if pi != nil && pj != nil && !pi.Equal(*pj) {
			return pi.After(*pj)
		}
		if pi != nil && pj == nil {
			return true
		}
		if pi == nil && pj != nil {
			return false
		}
		return versions[i].ID > versions[j].ID
	})
}

func semverGreater(a, b string) bool {
	cmp, err := semver.CompareStrings(a, b)
	if err != nil {
		return a > b
	}
	return cmp > 0
}
