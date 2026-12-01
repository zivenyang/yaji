package packages

import (
	"sort"
	"strings"

	"yaji/internal/model"
	"yaji/internal/packageid"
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
func HighestPrerelease(versions []model.WorkVersion) *model.WorkVersion {
	var best *model.WorkVersion
	for i := range versions {
		v := &versions[i]
		if !v.Prerelease && !isPrereleaseSemver(v.Semver) {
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
//   - next 取最高预发布版本，没有则 no_prerelease；
//   - 精确版本接受前导 v，先按规范化字符串匹配，再按 SemVer 优先级兜底；
//     不存在返回 version_not_found。
func SelectVersionForRef(versions []model.WorkVersion, defaultVersionID *string, selector string) (*model.WorkVersion, error) {
	ref := strings.ToLower(strings.TrimSpace(selector))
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
	normalized, err := packageid.NormalizeVersion(selector)
	if err != nil {
		return nil, &VersionError{Code: CodeVersionNotFound}
	}
	for i := range versions {
		if n, err := packageid.NormalizeVersion(versions[i].Semver); err == nil && n == normalized {
			return &versions[i], nil
		}
	}
	// 兜底：按 SemVer 优先级匹配（build metadata 不参与比较），要求唯一命中。
	var match *model.WorkVersion
	for i := range versions {
		cmp, err := semver.CompareStrings(versions[i].Semver, normalized)
		if err != nil || cmp != 0 {
			continue
		}
		if match != nil {
			return nil, &VersionError{Code: CodeVersionNotFound}
		}
		match = &versions[i]
	}
	if match == nil {
		return nil, &VersionError{Code: CodeVersionNotFound}
	}
	return match, nil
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

// isPrereleaseSemver 在 prerelease 标记缺失时用版本号兜底判断。
func isPrereleaseSemver(v string) bool {
	parsed, err := semver.Parse(v)
	if err != nil {
		return strings.Contains(v, "-")
	}
	return parsed.IsPrerelease()
}
