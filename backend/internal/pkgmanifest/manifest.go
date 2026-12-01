// Package pkgmanifest 提供 `yaji-package.json` 的纯函数解析与校验，供 create_version
// 在上传完成后同步校验作者随源提供的雅集声明。
//
// 设计依据：docs/artifact-registry.md §0.5 与 docs/publish-model-redesign.md §4.9。
// 本包复用 packageid（name/version/依赖引用）、typedetect（kind 枚举）与
// legaldoc（license/copyright 形状校验），不依赖 handler、数据库与网络；
// 文件清单由服务端计算，作者声明的 files 只作提示。
package pkgmanifest

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"

	"yaji/internal/legaldoc"
	"yaji/internal/packageid"
	"yaji/internal/typedetect"
)

// MaxManifestBytes 是 yaji-package.json 的体积上限（防滥用；正常清单远小于此）。
const MaxManifestBytes = 256 * 1024

// ErrorCode 是清单校验错误的稳定分类，供 handler 映射 400 错误文案。
type ErrorCode string

const (
	CodeTooLarge          ErrorCode = "manifest_too_large"
	CodeInvalidJSON       ErrorCode = "invalid_manifest_json"
	CodeMissingField      ErrorCode = "manifest_missing_field"
	CodeInvalidName       ErrorCode = "invalid_manifest_name"
	CodeNameMismatch      ErrorCode = "manifest_name_mismatch"
	CodeInvalidVersion    ErrorCode = "invalid_manifest_version"
	CodeVersionMismatch   ErrorCode = "manifest_version_mismatch"
	CodeInvalidKind       ErrorCode = "invalid_manifest_kind"
	CodeInvalidDocSubtype ErrorCode = "invalid_doc_subtype"
	CodeInvalidEntry      ErrorCode = "invalid_manifest_entry"
	CodeEntryNotInFiles   ErrorCode = "manifest_entry_not_in_files"
	CodeInvalidLicense    ErrorCode = "invalid_manifest_license"
	CodeInvalidCopyright  ErrorCode = "invalid_manifest_copyright"
	CodeInvalidDependency ErrorCode = "invalid_manifest_dependency"
)

// Error 是带稳定分类的清单校验错误。
type Error struct {
	Code    ErrorCode
	Field   string
	Message string
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Field != "" {
		return fmt.Sprintf("pkgmanifest: %s: %s: %s", e.Code, e.Field, e.Message)
	}
	return fmt.Sprintf("pkgmanifest: %s: %s", e.Code, e.Message)
}

func manifestError(code ErrorCode, field, message string) *Error {
	return &Error{Code: code, Field: field, Message: message}
}

// CodeOf 返回错误链中的稳定分类；不是 *Error 时返回空串。
func CodeOf(err error) ErrorCode {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Dependencies 是清单依赖声明。首版只支持固定版本的雅集依赖；外部依赖仅记录，不自动安装。
type Dependencies struct {
	Yaji     map[string]string `json:"yaji,omitempty"`     // 包名 → 固定 SemVer
	External json.RawMessage   `json:"external,omitempty"` // 外部依赖，首版不解析
}

// Document 是解析后的 yaji-package.json。license/copyright 已按 legaldoc 规范化；
// version 为规范 SemVer；依赖 key 已归一为 @owner/slug。
type Document struct {
	Name         string                     `json:"name"`
	Version      string                     `json:"version"`
	Kind         string                     `json:"kind"`
	DocSubtype   string                     `json:"docSubtype,omitempty"`
	Entry        string                     `json:"entry,omitempty"`
	Description  string                     `json:"description,omitempty"`
	License      *legaldoc.License          `json:"license,omitempty"`
	Copyright    *legaldoc.Copyright        `json:"copyright,omitempty"`
	Files        []string                   `json:"files,omitempty"` // 作者声明，只作提示
	Dependencies *Dependencies              `json:"dependencies,omitempty"`
	Scripts      map[string]json.RawMessage `json:"scripts,omitempty"` // 生命周期脚本，永不执行
}

// Result 是解析校验结果。Present=false 表示未提供清单（简单上传由服务端自动生成）。
type Result struct {
	Manifest Document
	Present  bool
	Warnings []string
}

// Options 是校验所需的调用方事实。
type Options struct {
	// ExpectedOwner / ExpectedSlug 是调用方已知的包标识；提供时清单 name 必须等于 @owner/slug。
	ExpectedOwner string
	ExpectedSlug  string
	// ExpectedVersion 是本次发布的规范 SemVer；提供时清单 version 必须一致。
	ExpectedVersion string
	// Files 是服务端计算的包内文件清单（包内相对路径）；用于校验 entry 与 files 提示。
	Files []string
}

// rawDocument 是 JSON 层结构。license 既接受 §4.9 对象，也兼容 `"MIT"` 字符串写法。
type rawDocument struct {
	Name         string                     `json:"name"`
	Version      string                     `json:"version"`
	Kind         string                     `json:"kind"`
	DocSubtype   string                     `json:"docSubtype,omitempty"`
	Entry        string                     `json:"entry,omitempty"`
	Description  string                     `json:"description,omitempty"`
	License      json.RawMessage            `json:"license,omitempty"`
	Copyright    *legaldoc.Copyright        `json:"copyright,omitempty"`
	Files        []string                   `json:"files,omitempty"`
	Dependencies *Dependencies              `json:"dependencies,omitempty"`
	Scripts      map[string]json.RawMessage `json:"scripts,omitempty"`
}

// Parse 解析并校验 yaji-package.json。raw 为空或 `null` 时返回 Present=false 且不报错。
func Parse(raw []byte, opts Options) (Result, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return Result{}, nil
	}
	if len(raw) > MaxManifestBytes {
		return Result{}, manifestError(CodeTooLarge, "", "yaji-package.json 超过 256 KiB 上限")
	}
	var rawDoc rawDocument
	if err := json.Unmarshal(raw, &rawDoc); err != nil {
		return Result{}, manifestError(CodeInvalidJSON, "", "JSON 无法解析："+err.Error())
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return Result{}, manifestError(CodeInvalidJSON, "", "JSON 顶层必须是对象")
	}

	doc := Document{
		Name:         strings.TrimSpace(rawDoc.Name),
		Version:      strings.TrimSpace(rawDoc.Version),
		Kind:         strings.TrimSpace(rawDoc.Kind),
		DocSubtype:   strings.TrimSpace(rawDoc.DocSubtype),
		Entry:        strings.TrimSpace(rawDoc.Entry),
		Description:  strings.TrimSpace(rawDoc.Description),
		Files:        normalizeFileList(rawDoc.Files),
		Dependencies: rawDoc.Dependencies,
		Scripts:      rawDoc.Scripts,
	}
	var warnings []string

	// 必填字段（按固定顺序检查，保证错误提示稳定）。
	required := []struct{ field, value string }{
		{"name", doc.Name}, {"version", doc.Version}, {"kind", doc.Kind},
	}
	for _, req := range required {
		if req.value == "" {
			return Result{}, manifestError(CodeMissingField, req.field, "清单必填字段 "+req.field+" 缺失")
		}
	}

	// name 必须等于 @owner/slug（调用方传入期望值）。
	normalizedName, err := validateName(doc.Name, opts)
	if err != nil {
		return Result{}, err
	}
	doc.Name = normalizedName

	// version 必须是规范 SemVer，并与发布版本一致。
	version, err := packageid.NormalizeVersion(doc.Version)
	if err != nil {
		return Result{}, manifestError(CodeInvalidVersion, "version", err.Error())
	}
	if opts.ExpectedVersion != "" {
		expected, expErr := packageid.NormalizeVersion(opts.ExpectedVersion)
		if expErr != nil {
			return Result{}, manifestError(CodeVersionMismatch, "version", "调用方期望版本不是规范 SemVer："+expErr.Error())
		}
		if expected != version {
			return Result{}, manifestError(CodeVersionMismatch, "version",
				"清单版本 "+version+" 与发布版本 "+expected+" 不一致")
		}
	}
	doc.Version = version

	// kind / docSubtype。
	if !typedetect.IsValidKind(doc.Kind) {
		return Result{}, manifestError(CodeInvalidKind, "kind",
			"kind 必须是 skill|site|doc|prompt|mcp|plugin|bundle，收到："+doc.Kind)
	}
	if doc.Kind == typedetect.KindDoc {
		if doc.DocSubtype != "" && !typedetect.IsValidDocSubtype(doc.DocSubtype) {
			return Result{}, manifestError(CodeInvalidDocSubtype, "docSubtype", "docSubtype 只能是 single 或 collection")
		}
	} else if doc.DocSubtype != "" {
		return Result{}, manifestError(CodeInvalidDocSubtype, "docSubtype", "docSubtype 仅适用于 kind=doc")
	}

	// entry 必须在服务端文件清单内。
	if doc.Entry != "" {
		if err := validateManifestPath("entry", doc.Entry); err != nil {
			return Result{}, err
		}
		if len(opts.Files) > 0 {
			if !containsExact(opts.Files, doc.Entry) {
				return Result{}, manifestError(CodeEntryNotInFiles, "entry",
					"entry 不在服务端计算的文件清单中："+doc.Entry)
			}
		} else {
			warnings = append(warnings, "未提供服务端文件清单，无法校验 entry 是否存在于包内")
		}
	}

	// license / copyright：复用 legaldoc 校验与规范化。
	license, licenseWarnings, err := normalizeManifestLicense(rawDoc.License, opts.Files)
	if err != nil {
		return Result{}, err
	}
	doc.License = license
	warnings = append(warnings, licenseWarnings...)

	copyright, copyrightWarnings, err := normalizeManifestCopyright(rawDoc.Copyright, opts.Files)
	if err != nil {
		return Result{}, err
	}
	doc.Copyright = copyright
	warnings = append(warnings, copyrightWarnings...)

	// dependencies.yaji 只接受固定版本引用；外部依赖首版不解析。
	deps, dependencyWarnings, err := validateDependencies(doc.Dependencies)
	if err != nil {
		return Result{}, err
	}
	doc.Dependencies = deps
	warnings = append(warnings, dependencyWarnings...)

	// files 只作提示：与服务端清单不一致时警告，不改变服务端结果。
	if len(doc.Files) > 0 {
		warnings = append(warnings, compareDeclaredFiles(doc.Files, opts.Files)...)
	}

	// 生命周期脚本：发现即警告，永不执行。
	warnings = append(warnings, lifecycleWarnings(top, doc.Scripts)...)

	return Result{Manifest: doc, Present: true, Warnings: dedupeWarnings(warnings)}, nil
}

// validateName 校验 name 形状，并在调用方提供期望 owner/slug 时要求完全一致。
func validateName(name string, opts Options) (string, error) {
	if !strings.HasPrefix(name, "@") {
		return "", manifestError(CodeInvalidName, "name", "清单 name 必须形如 @owner/slug（带作用域）")
	}
	owner, slug, err := packageid.ParsePackageName(name)
	if err != nil {
		return "", manifestError(CodeInvalidName, "name", "清单 name 不合法："+err.Error())
	}
	expectedOwner, expectedSlug := strings.TrimSpace(opts.ExpectedOwner), strings.TrimSpace(opts.ExpectedSlug)
	if expectedOwner == "" && expectedSlug == "" {
		return "@" + owner + "/" + slug, nil
	}
	if expectedOwner == "" || expectedSlug == "" {
		return "", manifestError(CodeNameMismatch, "name", "调用方必须同时提供期望 owner 与 slug")
	}
	normalizedOwner, err := packageid.NormalizeOwner(expectedOwner)
	if err != nil {
		return "", manifestError(CodeNameMismatch, "name", "调用方期望 owner 不合法："+err.Error())
	}
	normalizedSlug, err := packageid.NormalizeSlug(expectedSlug)
	if err != nil {
		return "", manifestError(CodeNameMismatch, "name", "调用方期望 slug 不合法："+err.Error())
	}
	if owner != normalizedOwner || slug != normalizedSlug {
		return "", manifestError(CodeNameMismatch, "name",
			fmt.Sprintf("清单 name %s 与目标包 @%s/%s 不一致", "@"+owner+"/"+slug, normalizedOwner, normalizedSlug))
	}
	return "@" + owner + "/" + slug, nil
}

// normalizeManifestLicense 解析并校验 license 字段（对象或字符串写法）。
func normalizeManifestLicense(raw json.RawMessage, files []string) (*legaldoc.License, []string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil, nil
	}
	license, err := parseLicenseField(raw)
	if err != nil {
		return nil, nil, manifestError(CodeInvalidLicense, "license", "license 形状不合法："+err.Error())
	}
	normalized := legaldoc.NormalizeLicense(license)
	if err := legaldoc.ValidateLicense(normalized); err != nil {
		return nil, nil, manifestError(CodeInvalidLicense, "license", err.Error())
	}
	var warnings []string
	if normalized.File != "" && len(files) > 0 && !containsExact(files, normalized.File) {
		warnings = append(warnings, "license.file 不在服务端文件清单中："+normalized.File)
	}
	return &normalized, warnings, nil
}

// parseLicenseField 接受 §4.9 对象或 `"MIT"` 之类字符串。
func parseLicenseField(raw json.RawMessage) (legaldoc.License, error) {
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, `"`) {
		var spec string
		if err := json.Unmarshal(raw, &spec); err != nil {
			return legaldoc.License{}, err
		}
		return legaldoc.LicenseFromSpec(spec), nil
	}
	var license legaldoc.License
	if err := json.Unmarshal(raw, &license); err != nil {
		return legaldoc.License{}, err
	}
	return license, nil
}

// normalizeManifestCopyright 解析并校验 copyright 字段。
func normalizeManifestCopyright(raw *legaldoc.Copyright, files []string) (*legaldoc.Copyright, []string, error) {
	if raw == nil {
		return nil, nil, nil
	}
	normalized := legaldoc.NormalizeCopyright(*raw)
	if err := legaldoc.ValidateCopyright(normalized); err != nil {
		return nil, nil, manifestError(CodeInvalidCopyright, "copyright", err.Error())
	}
	var warnings []string
	if len(files) > 0 {
		for _, f := range normalized.Files {
			if !containsExact(files, f) {
				warnings = append(warnings, "copyright.files 中的文件不在服务端文件清单中："+f)
			}
		}
	}
	return &normalized, warnings, nil
}

// validateDependencies 校验 dependencies.yaji 的固定版本引用，并归一 key。
func validateDependencies(deps *Dependencies) (*Dependencies, []string, error) {
	if deps == nil {
		return nil, nil, nil
	}
	var warnings []string
	normalized := &Dependencies{External: deps.External}
	if len(deps.Yaji) > 0 {
		normalized.Yaji = make(map[string]string, len(deps.Yaji))
		keys := make([]string, 0, len(deps.Yaji))
		for ref := range deps.Yaji {
			keys = append(keys, ref)
		}
		sort.Strings(keys)
		for _, ref := range keys {
			version := deps.Yaji[ref]
			owner, slug, err := packageid.ParsePackageName(ref)
			if err != nil {
				return nil, nil, manifestError(CodeInvalidDependency, "dependencies.yaji",
					fmt.Sprintf("依赖 %q 不是合法的雅集包名：%v", ref, err))
			}
			v, err := packageid.NormalizeVersion(version)
			if err != nil {
				return nil, nil, manifestError(CodeInvalidDependency, "dependencies.yaji",
					fmt.Sprintf("依赖 %s 必须是固定 SemVer（首版不支持 latest/next/范围）：%v", ref, err))
			}
			normalized.Yaji["@"+owner+"/"+slug] = v
		}
	}
	if len(deps.External) > 0 && string(deps.External) != "null" {
		warnings = append(warnings, "包含外部依赖声明；首版只记录、不解析、不自动安装")
	}
	return normalized, warnings, nil
}

// compareDeclaredFiles 比较作者声明的 files 与服务端清单，只产出警告。
func compareDeclaredFiles(declared, actual []string) []string {
	if len(actual) == 0 {
		return []string{"清单 files 仅作提示；未提供服务端文件清单，已忽略作者声明"}
	}
	actualSet := make(map[string]struct{}, len(actual))
	for _, f := range actual {
		actualSet[f] = struct{}{}
	}
	var missing []string
	for _, f := range declared {
		if _, ok := actualSet[f]; !ok {
			missing = append(missing, f)
		}
	}
	var warnings []string
	if len(missing) > 0 {
		warnings = append(warnings, fmt.Sprintf("清单 files 中有 %d 个文件不在服务端清单中（files 仅作提示）：%s",
			len(missing), strings.Join(missing, "、")))
	}
	if len(declared) != len(actual) {
		warnings = append(warnings, fmt.Sprintf("清单 files 声明 %d 个文件，服务端实际 %d 个；以服务端计算为准",
			len(declared), len(actual)))
	}
	return warnings
}

// lifecycleScriptKeys 是禁止执行的生命周期脚本字段（npm/插件生态常见形式）。
var lifecycleScriptKeys = []string{
	"scripts", "preinstall", "install", "postinstall", "preuninstall", "uninstall",
	"postuninstall", "prepublish", "prepublishOnly", "prepare", "prepack", "postpack",
	"postpublish", "preversion", "postversion",
}

// lifecycleWarnings 检测生命周期脚本字段并给出忽略警告（平台永不执行包脚本）。
func lifecycleWarnings(top map[string]json.RawMessage, scripts map[string]json.RawMessage) []string {
	var warnings []string
	if len(scripts) > 0 {
		names := make([]string, 0, len(scripts))
		for name := range scripts {
			names = append(names, name)
		}
		sort.Strings(names)
		warnings = append(warnings, fmt.Sprintf(
			"清单 scripts 包含 %d 个脚本（%s）；平台永不执行包生命周期脚本，已忽略",
			len(names), strings.Join(names, "、")))
	}
	for _, key := range lifecycleScriptKeys {
		if key == "scripts" {
			continue
		}
		value, ok := top[key]
		if !ok || len(value) == 0 || string(value) == "null" {
			continue
		}
		warnings = append(warnings, fmt.Sprintf(
			"清单包含生命周期脚本字段 %s；平台永不执行包生命周期脚本，已忽略", key))
	}
	return warnings
}

// validateManifestPath 校验 entry 等包内相对路径。
func validateManifestPath(field, p string) error {
	if strings.Contains(p, "\\") {
		return manifestError(CodeInvalidEntry, field, "路径必须使用 / 分隔")
	}
	if strings.HasPrefix(p, "/") || path.IsAbs(p) {
		return manifestError(CodeInvalidEntry, field, "必须是包内相对路径")
	}
	cleaned := path.Clean(p)
	if cleaned != p {
		return manifestError(CodeInvalidEntry, field, "路径必须已规范化（不能含 . / .. 或重复分隔符）")
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return manifestError(CodeInvalidEntry, field, "路径不能跳出包目录")
	}
	for _, r := range p {
		if r == 0 || r == '\n' || r == '\r' || r == '\t' {
			return manifestError(CodeInvalidEntry, field, "路径包含控制字符")
		}
	}
	return nil
}

func normalizeFileList(files []string) []string {
	out := make([]string, 0, len(files))
	seen := make(map[string]struct{}, len(files))
	for _, f := range files {
		f = strings.TrimSpace(strings.ReplaceAll(f, "\\", "/"))
		if f == "" {
			continue
		}
		if _, ok := seen[f]; ok {
			continue
		}
		seen[f] = struct{}{}
		out = append(out, f)
	}
	return out
}

func containsExact(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

func dedupeWarnings(warnings []string) []string {
	if len(warnings) == 0 {
		return nil
	}
	out := make([]string, 0, len(warnings))
	seen := make(map[string]struct{}, len(warnings))
	for _, w := range warnings {
		if w == "" {
			continue
		}
		if _, ok := seen[w]; ok {
			continue
		}
		seen[w] = struct{}{}
		out = append(out, w)
	}
	return out
}
