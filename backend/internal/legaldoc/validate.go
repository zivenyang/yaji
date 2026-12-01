package legaldoc

import (
	"fmt"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Default 生成作品级默认版权协议值：协议未声明，版权按显示名 + 年份预填。
// 年份由调用方注入（保持纯函数），通常传当前年份；displayName 为空时用“未署名”。
func Default(displayName string, year int) LegalDefaults {
	holder := truncateRunes(displayName, MaxHolderRunes)
	if holder == "" {
		holder = "未署名"
	}
	years := strconv.Itoa(year)
	notice := truncateRunes("© "+years+" "+holder, MaxNoticeRunes)
	return LegalDefaults{
		License: License{Kind: LicenseKindUnspecified},
		Copyright: Copyright{
			Holder: holder,
			Years:  years,
			Notice: notice,
		},
	}
}

// NormalizeLicense 规范化协议声明：去空白、ID 归一、内置协议补齐名称/URL，
// 非 SPDX 类型清空 SPDX 专属字段。不会静默放宽校验（长度等仍由 ValidateLicense 检查）。
func NormalizeLicense(l License) License {
	l.Kind = strings.ToLower(strings.TrimSpace(l.Kind))
	l.ID = strings.TrimSpace(l.ID)
	l.Name = strings.TrimSpace(l.Name)
	l.URL = strings.TrimSpace(l.URL)
	l.File = strings.TrimSpace(l.File)
	l.Text = strings.TrimSpace(l.Text)
	if l.Kind == "" {
		switch {
		case l.ID != "":
			l.Kind = LicenseKindSPDX
		case l.Name != "" || l.File != "" || l.Text != "":
			l.Kind = LicenseKindCustom
		default:
			l.Kind = LicenseKindUnspecified
		}
	}
	switch l.Kind {
	case LicenseKindSPDX:
		if id, ok := NormalizeID(l.ID); ok {
			if info, ok := LicenseInfoByID(id); ok {
				l.ID = info.ID
				l.Name = info.Name
				l.URL = info.URL
			}
		}
		l.Text = ""
	case LicenseKindCustom:
		l.ID = ""
		l.URL = ""
	case LicenseKindAllRightsReserved, LicenseKindUnspecified:
		l.ID = ""
		l.URL = ""
		l.Text = ""
	}
	return l
}

// NormalizeCopyright 规范化版权声明：去空白、证据文件去重并保持顺序。
func NormalizeCopyright(c Copyright) Copyright {
	c.Holder = strings.TrimSpace(c.Holder)
	c.Years = strings.TrimSpace(c.Years)
	c.Notice = strings.TrimSpace(c.Notice)
	if len(c.Files) > 0 {
		seen := make(map[string]struct{}, len(c.Files))
		files := make([]string, 0, len(c.Files))
		for _, f := range c.Files {
			f = strings.TrimSpace(f)
			if f == "" {
				continue
			}
			if _, ok := seen[f]; ok {
				continue
			}
			seen[f] = struct{}{}
			files = append(files, f)
		}
		c.Files = files
	}
	return c
}

// NormalizeDefaults 同时规范化协议与版权字段。
func NormalizeDefaults(d LegalDefaults) (LegalDefaults, error) {
	d.License = NormalizeLicense(d.License)
	d.Copyright = NormalizeCopyright(d.Copyright)
	return d, nil
}

// ValidateLicense 校验协议声明的形状与长度（§4.9）。
func ValidateLicense(l License) error {
	if !IsValidUTF8(l.Kind) || !IsValidUTF8(l.ID) || !IsValidUTF8(l.Name) ||
		!IsValidUTF8(l.URL) || !IsValidUTF8(l.File) || !IsValidUTF8(l.Text) {
		return validationError("license", "包含非法 UTF-8 字符")
	}
	switch l.Kind {
	case LicenseKindSPDX:
		info, ok := LicenseInfoByID(l.ID)
		if !ok {
			return validationError("license.id", "kind=spdx 时 id 必须在内置 SPDX 列表中，收到："+l.ID)
		}
		if l.Name != "" && l.Name != info.Name {
			return validationError("license.name", "kind=spdx 时名称由服务端按内置清单填写，不应自定义")
		}
		if l.URL != "" && l.URL != info.URL {
			return validationError("license.url", "kind=spdx 时 URL 由服务端按内置清单填写，不应自定义")
		}
		if l.Text != "" {
			return validationError("license.text", "kind=spdx 时不应带自定义正文")
		}
		if l.File != "" {
			if err := validateRelPath("license.file", l.File); err != nil {
				return err
			}
		}
	case LicenseKindCustom:
		if l.ID != "" {
			return validationError("license.id", "kind=custom 时不应带 SPDX ID")
		}
		if isBlank(l.Name) {
			return validationError("license.name", "kind=custom 时 name 必填")
		}
		if utf8.RuneCountInString(l.Name) > MaxLicenseNameRunes {
			return validationError("license.name", fmt.Sprintf("名称不能超过 %d 字", MaxLicenseNameRunes))
		}
		if isBlank(l.Text) && isBlank(l.File) {
			return validationError("license", "kind=custom 时 text 或 file 至少提供一个")
		}
		if l.Text != "" {
			if len(l.Text) > MaxLicenseTextBytes {
				return validationError("license.text", "自定义协议正文不能超过 16 KiB")
			}
			if !IsValidUTF8(l.Text) {
				return validationError("license.text", "自定义协议正文必须是合法 UTF-8")
			}
		}
		if l.File != "" {
			if err := validateRelPath("license.file", l.File); err != nil {
				return err
			}
		}
	case LicenseKindAllRightsReserved, LicenseKindUnspecified:
		if l.ID != "" {
			return validationError("license.id", "kind="+l.Kind+" 时不应带 SPDX ID")
		}
		if l.Text != "" {
			return validationError("license.text", "kind="+l.Kind+" 时不应带自定义正文")
		}
		if l.Name != "" && utf8.RuneCountInString(l.Name) > MaxLicenseNameRunes {
			return validationError("license.name", fmt.Sprintf("名称不能超过 %d 字", MaxLicenseNameRunes))
		}
		if l.File != "" {
			if err := validateRelPath("license.file", l.File); err != nil {
				return err
			}
		}
	default:
		return validationError("license.kind", "协议类型必须是 spdx / custom / all-rights-reserved / unspecified")
	}
	return nil
}

// ValidateCopyright 校验版权字段形状与长度（§4.9：holder 1–200、years 1–40、notice 1–400）。
// 字段允许为空（作品可能尚未预填），非空时按上限校验。
func ValidateCopyright(c Copyright) error {
	if !IsValidUTF8(c.Holder) || !IsValidUTF8(c.Years) || !IsValidUTF8(c.Notice) {
		return validationError("copyright", "包含非法 UTF-8 字符")
	}
	if n := utf8.RuneCountInString(c.Holder); n > MaxHolderRunes {
		return validationError("copyright.holder", fmt.Sprintf("持有人不能超过 %d 字（当前 %d）", MaxHolderRunes, n))
	}
	if n := utf8.RuneCountInString(c.Years); n > MaxYearsRunes {
		return validationError("copyright.years", fmt.Sprintf("年份不能超过 %d 字（当前 %d）", MaxYearsRunes, n))
	}
	if n := utf8.RuneCountInString(c.Notice); n > MaxNoticeRunes {
		return validationError("copyright.notice", fmt.Sprintf("展示文本不能超过 %d 字（当前 %d）", MaxNoticeRunes, n))
	}
	if len(c.Files) > MaxCopyrightFiles {
		return validationError("copyright.files", fmt.Sprintf("证据文件不能超过 %d 个", MaxCopyrightFiles))
	}
	seen := make(map[string]struct{}, len(c.Files))
	for i, f := range c.Files {
		if _, ok := seen[f]; ok {
			return validationError("copyright.files", fmt.Sprintf("证据文件重复：%s", f))
		}
		seen[f] = struct{}{}
		if err := validateRelPath(fmt.Sprintf("copyright.files[%d]", i), f); err != nil {
			return err
		}
	}
	return nil
}

// ValidateDefaults 校验 legalDefaults 的完整形状（协议 + 版权）。
// license.kind 必须显式存在；其余字段按 §4.9 长度限制校验。
func ValidateDefaults(d LegalDefaults) error {
	if d.License.Kind == "" {
		return validationError("license.kind", "协议类型不能为空")
	}
	if err := ValidateLicense(d.License); err != nil {
		return err
	}
	return ValidateCopyright(d.Copyright)
}

// validateRelPath 校验包内相对路径：非空、长度受限、不能绝对路径或跳出包目录。
func validateRelPath(field, p string) error {
	if isBlank(p) {
		return validationError(field, "路径不能为空")
	}
	if len(p) > MaxFilePathLength {
		return validationError(field, "路径过长")
	}
	if strings.Contains(p, "\\") {
		return validationError(field, "路径必须使用 / 分隔")
	}
	if strings.HasPrefix(p, "/") || path.IsAbs(p) {
		return validationError(field, "必须是包内相对路径")
	}
	cleaned := path.Clean(p)
	if cleaned != p {
		return validationError(field, "路径必须已规范化（不能含 . / .. 或重复分隔符）")
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return validationError(field, "路径不能跳出包目录")
	}
	for _, r := range p {
		if r == 0 || r == '\n' || r == '\r' || r == '\t' {
			return validationError(field, "路径包含控制字符")
		}
	}
	return nil
}

// clampCopyright 把检测候选裁剪到合法长度（检测结果只作预填，超长时截断而不是阻塞发布）。
func clampCopyright(c Copyright) (Copyright, bool) {
	changed := false
	if utf8.RuneCountInString(c.Holder) > MaxHolderRunes {
		c.Holder = truncateRunes(c.Holder, MaxHolderRunes)
		changed = true
	}
	if utf8.RuneCountInString(c.Years) > MaxYearsRunes {
		c.Years = truncateRunes(c.Years, MaxYearsRunes)
		changed = true
	}
	if utf8.RuneCountInString(c.Notice) > MaxNoticeRunes {
		c.Notice = truncateRunes(c.Notice, MaxNoticeRunes)
		changed = true
	}
	return c, changed
}
