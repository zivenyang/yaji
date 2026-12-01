package packageid

import (
	"regexp"
	"strings"
)

const (
	// MaxRefLength 限制引用字符串长度，避免超长输入进入日志与解析路径。
	MaxRefLength = 256
	// MaxVersionLength 限制版本字符串长度（SemVer 本身不设上限，这里防滥用）。
	MaxVersionLength = 128
)

// semverRe 是 SemVer 2.0 规范形式（不带前导 v），允许预发布标识与构建元数据。
var semverRe = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-((?:0|[1-9][0-9]*|[0-9]*[a-zA-Z-][0-9a-zA-Z-]*)(?:\.(?:0|[1-9][0-9]*|[0-9]*[a-zA-Z-][0-9a-zA-Z-]*))*))?(?:\+([0-9a-zA-Z-]+(?:\.[0-9a-zA-Z-]+)*))?$`)

// Ref 是解析后的包引用：`@owner/slug` 或 `@owner/slug@version|latest|next`。
type Ref struct {
	Owner   string // 规范化小写 owner
	Slug    string // 规范化小写 slug
	Version string // 固定版本（规范形式，不带前导 v）；为空表示未指定版本
	Tag     string // dist-tag：latest / next；仅当 Version 为空时可能非空
}

// PackageName 返回不含版本的 `@owner/slug`。
func (r Ref) PackageName() string { return "@" + r.Owner + "/" + r.Slug }

// String 返回规范引用：显式版本/标签时保留 `@…` 后缀。
func (r Ref) String() string {
	switch {
	case r.Version != "":
		return r.PackageName() + "@" + r.Version
	case r.Tag != "":
		return r.PackageName() + "@" + r.Tag
	default:
		return r.PackageName()
	}
}

// VersionOrTag 返回解析时应使用的版本或标签：显式版本、显式标签，或默认 latest。
func (r Ref) VersionOrTag() string {
	switch {
	case r.Version != "":
		return r.Version
	case r.Tag != "":
		return r.Tag
	default:
		return "latest"
	}
}

// IsStable 判断引用是否指向 latest（无版本或显式 latest）。
func (r Ref) IsStable() bool { return r.Version == "" && (r.Tag == "" || r.Tag == "latest") }

// IsPrereleaseTag 判断引用是否使用 next 标签。
func (r Ref) IsPrereleaseTag() bool { return r.Version == "" && r.Tag == "next" }

// ParseRef 解析 `@owner/slug[@version|latest|next]` 形式的包引用。
//
// 规约（artifact-registry §0.2/§0.3）：
//   - 必须带 owner 作用域，owner/slug 大小写归一；
//   - 版本为 SemVer 2.0，输入 `v1.2.0` 规范化为 `1.2.0`；
//   - 标签只支持 latest / next（大小写不敏感）；
//   - 不带版本等价于 latest（由调用方按 VersionOrTag 解析）。
//
// 非法输入返回带稳定分类的 *Error（invalid_ref/invalid_owner/invalid_slug/invalid_version/
// unsupported_scheme 等），便于 handler 直接映射错误文案。
func ParseRef(raw string) (Ref, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Ref{}, codeError(CodeEmptyInput, "ref", raw, "包引用不能为空")
	}
	if len(s) > MaxRefLength {
		return Ref{}, codeError(CodeInvalidRef, "ref", raw, "包引用过长")
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "yaji://") || strings.Contains(lower, "://") {
		return Ref{}, codeError(CodeUnsupportedScheme, "ref", raw,
			"暂不支持 URL 形式引用，请使用 @owner/slug[@version|latest|next]")
	}
	if !strings.HasPrefix(s, "@") {
		return Ref{}, codeError(CodeInvalidRef, "ref", raw, "包引用必须以 @ 开头，例如 @linjian/weekly-notes")
	}
	rest := s[1:]
	namePart := rest
	versionPart := ""
	hasVersion := false
	// owner/slug 中不允许 @，因此首个 @ 之后就是版本/标签段。
	if i := strings.IndexByte(rest, '@'); i >= 0 {
		namePart, versionPart = rest[:i], rest[i+1:]
		hasVersion = true
		if strings.Contains(versionPart, "@") {
			return Ref{}, codeError(CodeInvalidVersion, "version", versionPart, "版本或标签中不能再包含 @")
		}
	}
	if namePart == "" {
		return Ref{}, codeError(CodeInvalidRef, "ref", raw, "缺少 owner/slug")
	}
	parts := strings.Split(namePart, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return Ref{}, codeError(CodeInvalidRef, "ref", raw, "包引用必须形如 @owner/slug")
	}
	owner, err := NormalizeOwner(parts[0])
	if err != nil {
		return Ref{}, err
	}
	slug, err := NormalizeSlug(parts[1])
	if err != nil {
		return Ref{}, err
	}
	ref := Ref{Owner: owner, Slug: slug}
	if !hasVersion {
		return ref, nil
	}
	if versionPart == "" {
		return Ref{}, codeError(CodeInvalidVersion, "version", raw, "版本或标签不能为空")
	}
	switch strings.ToLower(versionPart) {
	case "latest":
		ref.Tag = "latest"
		return ref, nil
	case "next":
		ref.Tag = "next"
		return ref, nil
	}
	// 仅接受显式 version 段的自定义 tag？首版不开放自定义 dist-tag。
	if !looksLikeVersion(versionPart) {
		return Ref{}, codeError(CodeInvalidVersion, "version", versionPart,
			"版本必须是 SemVer 2.0 或 latest/next（首版不开放自定义 dist-tag）")
	}
	version, err := NormalizeVersion(versionPart)
	if err != nil {
		return Ref{}, err
	}
	ref.Version = version
	return ref, nil
}

// looksLikeVersion 粗略判断版本段是否以数字或 v+数字开头，用于区分自定义标签与版本。
func looksLikeVersion(s string) bool {
	if s == "" {
		return false
	}
	if s[0] >= '0' && s[0] <= '9' {
		return true
	}
	return len(s) > 1 && (s[0] == 'v' || s[0] == 'V') && s[1] >= '0' && s[1] <= '9'
}

// NormalizeVersion 规范化 SemVer 2.0：去前导 v、校验语法；构建元数据保留。
func NormalizeVersion(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", codeError(CodeEmptyInput, "version", raw, "版本不能为空")
	}
	if len(v) > MaxVersionLength {
		return "", codeError(CodeInvalidVersion, "version", raw, "版本字符串过长")
	}
	if len(v) > 1 && (v[0] == 'v' || v[0] == 'V') && v[1] >= '0' && v[1] <= '9' {
		v = v[1:]
	}
	if !semverRe.MatchString(v) {
		return "", codeError(CodeInvalidVersion, "version", raw,
			"版本必须是 SemVer 2.0 规范形式（如 1.2.0 / 1.3.0-rc.1），首版不支持范围表达式")
	}
	return v, nil
}

// IsValidVersion 判断版本是否是规范 SemVer 2.0。
func IsValidVersion(v string) bool { return semverRe.MatchString(v) }

// VersionKey 返回版本的大小写不敏感去重键（§0.2 “包名与版本均大小写不敏感去重”）。
// 存储仍保留规范化后的原始大小写，仅唯一性比较时使用该键。
func VersionKey(version string) string { return strings.ToLower(strings.TrimSpace(version)) }

// FormatPackageName 校验并格式化 `@owner/slug`。
func FormatPackageName(owner, slug string) (string, error) {
	o, err := NormalizeOwner(owner)
	if err != nil {
		return "", err
	}
	s, err := NormalizeSlug(slug)
	if err != nil {
		return "", err
	}
	return "@" + o + "/" + s, nil
}

// ParsePackageName 解析不含版本的 `@owner/slug`（也接受 API 路径使用的 `owner/slug`）。
// 若输入带版本/标签，返回 invalid_ref，提示改用 ParseRef。
func ParsePackageName(raw string) (owner, slug string, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", codeError(CodeEmptyInput, "package", raw, "包名不能为空")
	}
	if len(s) > MaxRefLength {
		return "", "", codeError(CodeInvalidRef, "package", raw, "包名过长")
	}
	if strings.HasPrefix(strings.ToLower(s), "yaji://") || strings.Contains(s, "://") {
		return "", "", codeError(CodeUnsupportedScheme, "package", raw,
			"暂不支持 URL 形式引用，请使用 @owner/slug")
	}
	namePart := strings.TrimPrefix(s, "@")
	if strings.Contains(namePart, "@") {
		return "", "", codeError(CodeInvalidRef, "package", raw,
			"包名不应包含版本，请使用 ParseRef 解析带版本引用")
	}
	parts := strings.Split(namePart, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", codeError(CodeInvalidRef, "package", raw, "包名必须形如 @owner/slug")
	}
	owner, err = NormalizeOwner(parts[0])
	if err != nil {
		return "", "", err
	}
	slug, err = NormalizeSlug(parts[1])
	if err != nil {
		return "", "", err
	}
	return owner, slug, nil
}
