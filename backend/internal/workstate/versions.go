package workstate

import (
	"fmt"
	"sort"

	"yaji/internal/semver"
)

// Selection 是作品版本指针的计算结果，对应设计 §3.3.5：
//
//   - Default：default_version_id，已发布且 prerelease=false 的版本中 SemVer 优先级最高者；
//   - Latest：latest_version_id，已发布版本中 SemVer 优先级最高者（可能是预发布）；
//   - Next：@next 通道，已发布预发布版本中 SemVer 优先级最高者（不是数据库字段）。
//
// 三者都由已发布版本集合整体重算，因此默认版本被撤回或隔离时会自动回退到下一个
// 最新正式版；没有可用版本时为 nil（作品公开面显示「暂无正式版本」）。
type Selection struct {
	Default *VersionRef
	Latest  *VersionRef
	Next    *VersionRef
}

// DefaultID 返回默认版本 ID；没有默认版本时返回空字符串。
func (s Selection) DefaultID() string { return refID(s.Default) }

// LatestID 返回最新版本 ID；没有已发布版本时返回空字符串。
func (s Selection) LatestID() string { return refID(s.Latest) }

// NextID 返回最高预发布版本 ID；没有已发布预发布版本时返回空字符串。
func (s Selection) NextID() string { return refID(s.Next) }

func refID(ref *VersionRef) string {
	if ref == nil {
		return ""
	}
	return ref.ID
}

// SelectVersions 从作品的全部版本中选出 default/latest/@next 指针。
//
// 只有 status=published 的版本参与选择；draft/validating/ready/withdrawn/quarantined
// 一律排除，因此撤回与隔离会自动回退，无需额外维护指针。SemVer 无法解析的版本
// 同样排除，避免把非法版本写成默认版本。排序规则见 semver.LessRef：
// SemVer 优先级降序，同优先级按 published_at 降序、id 降序兜底。
//
// 注意 default 只看 prerelease 标记（设计 §3.3.5 的字段语义），不看 SemVer 后缀：
// 作者手动取消预发布标记的版本按正式版对待。
func SelectVersions(refs []VersionRef) Selection {
	// 候选携带排序键，避免多次解析 SemVer，也避免对入参切片做原地排序。
	type candidate struct {
		ref VersionRef
		key semver.Ref
	}
	candidates := make([]candidate, 0, len(refs))
	for _, ref := range refs {
		if ref.Status != VersionPublished {
			continue
		}
		if _, err := semver.Parse(ref.Semver); err != nil {
			continue
		}
		candidates = append(candidates, candidate{
			ref: ref,
			key: semver.Ref{Version: ref.Semver, PublishedAt: ref.PublishedAt, ID: ref.ID},
		})
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return semver.LessRef(candidates[i].key, candidates[j].key)
	})

	var sel Selection
	if len(candidates) == 0 {
		return sel
	}
	latest := candidates[0].ref
	sel.Latest = &latest
	for i := range candidates {
		if !candidates[i].ref.Prerelease {
			def := candidates[i].ref
			sel.Default = &def
			break
		}
	}
	for i := range candidates {
		if candidates[i].ref.Prerelease {
			next := candidates[i].ref
			sel.Next = &next
			break
		}
	}
	return sel
}

// ResolveTag 按安装/分享使用的标签解析版本引用（设计 §3.3.5）。
//
// 支持 @latest/latest（默认版本）、@next/next（最高预发布版本）。
// latest 无正式版返回 no_stable_version（404）；next 无预发布返回 no_prerelease（404）；
// 其他标签按固定版本不存在返回 version_not_found（404），绝不回退。
func ResolveTag(sel Selection, tag string) (*VersionRef, *Error) {
	switch tag {
	case "@latest", "latest":
		if sel.Default == nil {
			return nil, &Error{Code: CodeNoStableVersion, HTTPStatus: statusNotFound, Message: "作品没有可用的正式版本"}
		}
		return sel.Default, nil
	case "@next", "next":
		if sel.Next == nil {
			return nil, &Error{Code: CodeNoPrerelease, HTTPStatus: statusNotFound, Message: "作品没有可用的预发布版本"}
		}
		return sel.Next, nil
	default:
		return nil, &Error{
			Code:       CodeVersionNotFound,
			HTTPStatus: statusNotFound,
			Message:    fmt.Sprintf("版本标签 %q 无法解析", tag),
		}
	}
}

// PublicVisibilityError 校验作品切换为公开的前置条件：至少一个已发布版本（设计 §3.3.1）。
//
// 这是完整性检查而不是审批：作者可以先私有发布、验证、再公开。
// 满足条件返回 nil；否则返回 no_published_version（409）。
func PublicVisibilityError(refs []VersionRef) *Error {
	for _, ref := range refs {
		if ref.Status == VersionPublished {
			return nil
		}
	}
	return &Error{
		Code:       CodeNoPublishedVersion,
		HTTPStatus: statusConflict,
		Message:    "公开作品需要至少一个已发布版本",
	}
}
