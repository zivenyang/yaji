package packages

import (
	"strings"

	"yaji/internal/model"
	"yaji/internal/packageid"
	"yaji/internal/semver"
)

// PackageRef 是包引用的统一解析结果（A-08）：owner/slug/selector。
//
// Selector 统一为 `latest`、`next` 或完整规范化精确版本（含 build metadata）；
// 无版本段时默认 latest。works/MCP 的 `get_work(packageRef)`、包解析与 Registry
// 都应使用本函数，不得各自 split @@ 或忽略 build。
type PackageRef struct {
	Owner      string
	Slug       string
	Selector   string // latest / next / 1.0.0+first（去一个明确前导 v 的规范形式）
	Tag        string // latest / next；精确版为空
	Exact      string // 精确版本规范形式（含 build）；tag 时为空
	Canonical  string // @owner/slug
	RawVersion string // 原始版本/标签段（便于错误提示）
}

// ParsePackageRef 解析 `@owner/slug[@latest|@next|@1.0.0+first]`。
// 兼容不带前导 @ 的 `owner/slug` 与 `owner/slug@...`（内部补 @）；
// 拒绝 URL、范围表达式、空版本段、自定义 dist-tag 与非法 build metadata。
func ParsePackageRef(raw string) (*PackageRef, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, &packageid.Error{Code: packageid.CodeEmptyInput, Field: "ref", Input: raw, Message: "包引用不能为空"}
	}
	if !strings.HasPrefix(s, "@") {
		// 仅当形如 owner/slug 时补 @，避免把普通字符串误当包名。
		if strings.Contains(s, "/") && !strings.Contains(s, ":") {
			s = "@" + s
		}
	}
	ref, err := packageid.ParseRef(s)
	if err != nil {
		return nil, err
	}
	out := &PackageRef{
		Owner: ref.Owner, Slug: ref.Slug,
		Canonical: "@" + ref.Owner + "/" + ref.Slug,
	}
	switch {
	case ref.Tag != "":
		out.Tag = strings.ToLower(ref.Tag)
		out.Selector = out.Tag
		out.RawVersion = ref.Tag
	case ref.Version != "":
		canonical, ok := semver.CanonicalExact(ref.Version)
		if !ok {
			return nil, &packageid.Error{Code: packageid.CodeInvalidVersion, Field: "version", Input: ref.Version, Message: "版本必须是 SemVer 2.0（含 build metadata）"}
		}
		out.Exact = canonical
		out.Selector = canonical
		out.RawVersion = ref.Version
	default:
		out.Tag = "latest"
		out.Selector = "latest"
	}
	return out, nil
}

// SelectVersion 是包/Registry/MCP 共用的统一版本选择器（A-08）：
//   - latest 取 defaultVersionID 指向的非预发布已发布版本；
//   - next 取显式 prerelease=true 的最高已发布版本；
//   - 精确版按完整规范化标识（含 build metadata）全串匹配；
//   - 多义/不存在/撤回/隔离统一 *VersionError（version_not_found 等），绝不回退。
func SelectVersion(versions []model.WorkVersion, defaultVersionID *string, selector string) (*model.WorkVersion, error) {
	return SelectVersionForRef(versions, defaultVersionID, selector)
}
