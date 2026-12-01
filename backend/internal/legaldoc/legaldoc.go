// Package legaldoc 提供版权与协议声明的纯逻辑：SPDX 协议清单与离线全文、
// 归一化文本指纹匹配、LICENSE/COPYING/NOTICE/COPYRIGHT/AUTHORS 与 SPDX 头发现、
// 版权行解析、结构化声明与文件之间的冲突检测，以及 legalDefaults 的形状/长度校验。
//
// 设计依据：docs/publish-model-redesign.md §3.3.8 与 §4.9、docs/artifact-registry.md §0.5。
// 本包不依赖 handler、数据库与网络；协议文本与版权规则全部随二进制离线发布。
package legaldoc

import (
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// License.Kind 枚举（§4.9）。
const (
	LicenseKindSPDX              = "spdx"
	LicenseKindCustom            = "custom"
	LicenseKindAllRightsReserved = "all-rights-reserved"
	LicenseKindUnspecified       = "unspecified"
)

// 最终声明的 licenseSource 枚举（§4.9）。
const (
	LicenseSourceUser     = "user"     // 作者手动确认（冲突时优先）
	LicenseSourceDetected = "detected" // 自动发现
	LicenseSourceManifest = "manifest" // yaji-package.json / 原生清单声明
	LicenseSourceDefault  = "default"  // 默认未声明
	LicenseSourceLegacy   = "legacy"   // 历史数据回填
)

// legalDetection.license.source / copyright.source 的取值（§4.9 示例使用 license_file）。
const (
	DetectSourceYajiManifest   = "yaji_manifest"
	DetectSourceNativeManifest = "native_manifest"
	DetectSourceLicenseFile    = "license_file"
	DetectSourceSPDXHeader     = "spdx_header"
	DetectSourceNoticeFile     = "notice_file"
	DetectSourceCopyrightFile  = "copyright_file"
	DetectSourceAuthorsFile    = "authors_file"
	DetectSourceNone           = "none"
)

// 置信度（§3.3.8 / §4.9）。
const (
	ConfidenceHigh   = "high"
	ConfidenceMedium = "medium"
	ConfidenceLow    = "low"
)

// 形状与长度限制（§4.9）。
const (
	// MaxLicenseTextBytes 是自定义协议正文上限（16 KiB）。
	MaxLicenseTextBytes = 16 * 1024
	// MaxLicenseNameRunes 是 custom 协议名称上限（设计未给具体值，取 200 与版权持有人一致）。
	MaxLicenseNameRunes = 200
	// MaxHolderRunes / MaxYearsRunes / MaxNoticeRunes 是版权字段上限。
	MaxHolderRunes = 200
	MaxYearsRunes  = 40
	MaxNoticeRunes = 400
	// MaxCopyrightFiles 是版权证据文件数量上限。
	MaxCopyrightFiles = 32
	// MaxFilePathLength 是包内相对路径长度上限。
	MaxFilePathLength = 1024
	// MaxDefaultsJSONBytes 是 legalDefaults JSON 体积上限。
	MaxDefaultsJSONBytes = 32 * 1024
)

// License 是协议声明，形状对齐 §4.9。
type License struct {
	Kind string `json:"kind"`           // spdx / custom / all-rights-reserved / unspecified
	ID   string `json:"id,omitempty"`   // SPDX ID，仅 kind=spdx
	Name string `json:"name,omitempty"` // 展示名；kind=custom 时必填
	URL  string `json:"url,omitempty"`  // SPDX 页面；内置协议由服务端填写
	File string `json:"file,omitempty"` // 包内原始协议文件路径
	Text string `json:"text,omitempty"` // 自定义协议正文，上限 16 KiB
}

// Copyright 是版权声明快照，形状对齐 §4.9。
type Copyright struct {
	Holder string   `json:"holder"`          // 持有人，1–200 字
	Years  string   `json:"years"`           // 年份，1–40 字
	Notice string   `json:"notice"`          // 展示文本，1–400 字
	Files  []string `json:"files,omitempty"` // 证据文件
}

// LegalDefaults 是作品级默认值，只用于预填新版本，不参与历史版本渲染（§4.9）。
type LegalDefaults struct {
	License   License   `json:"license"`
	Copyright Copyright `json:"copyright"`
}

// ValidationError 是 legalDefaults 校验错误，Field 指明具体字段。
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string {
	if e == nil {
		return ""
	}
	if e.Field == "" {
		return "legaldoc: " + e.Message
	}
	return "legaldoc: " + e.Field + ": " + e.Message
}

func validationError(field, message string) *ValidationError {
	return &ValidationError{Field: field, Message: message}
}

// isBlank 判断字符串是否只有空白。
func isBlank(s string) bool { return strings.TrimSpace(s) == "" }

// truncateRunes 按 rune 截断并去除首尾空白。
func truncateRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	rs := []rune(s)
	return strings.TrimSpace(string(rs[:max]))
}

// ParseDefaults 解析并校验 legalDefaults JSON。未知字段、超长文本、非法路径都会被拒绝。
// 返回值的 SPDX 名称/URL 已由内置清单补齐，可直接落库。
func ParseDefaults(raw []byte) (LegalDefaults, error) {
	if len(raw) == 0 {
		return LegalDefaults{}, validationError("legalDefaults", "不能为空")
	}
	if len(raw) > MaxDefaultsJSONBytes {
		return LegalDefaults{}, validationError("legalDefaults", "JSON 体积超过 32 KiB 上限")
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	var d LegalDefaults
	if err := dec.Decode(&d); err != nil {
		return LegalDefaults{}, validationError("legalDefaults", "JSON 形状不合法："+err.Error())
	}
	if dec.More() {
		return LegalDefaults{}, validationError("legalDefaults", "存在多余的 JSON 内容")
	}
	if isBlank(d.License.Kind) {
		return LegalDefaults{}, validationError("license.kind", "license.kind 必填（spdx/custom/all-rights-reserved/unspecified）")
	}
	normalized, err := NormalizeDefaults(d)
	if err != nil {
		return LegalDefaults{}, err
	}
	if err := ValidateDefaults(normalized); err != nil {
		return LegalDefaults{}, err
	}
	return normalized, nil
}
