package versionpipe

import (
	"encoding/json"
	"strings"

	"yaji/internal/legaldoc"
	"yaji/internal/pkgmanifest"
)

// legalResult 是协议/版权阶段的中间结果。
type legalResult struct {
	License           legaldoc.License
	LicenseJSON       json.RawMessage
	LicenseSource     string
	Copyright         legaldoc.Copyright
	CopyrightJSON     json.RawMessage
	LegalDetection    json.RawMessage
	LicenseConflict   bool
	NeedsConfirmation bool
	Warnings          []string
}

// resolveLegal 按优先级组合协议与版权：
//  1. 作者显式 License/Copyright（licenseSource=user，视为已确认）；
//  2. yaji-package.json 结构化声明（manifest）；
//  3. LICENSE/COPYING/NOTICE/COPYRIGHT/SPDX 头/原生清单自动发现（detected）；
//  4. 作品 legalDefaults 预填（default，需要作者确认）；
//  5. 默认 unspecified。
//
// 冲突不静默选择：detect.Suggested 仍给出建议，但 LicenseConflict=true；
// 未显式选择且未 ConfirmLegal 时 NeedsConfirmation=true，由 handler 返回 409。
func resolveLegal(in Input, files []File, pkgResult pkgmanifest.Result) (legalResult, error) {
	out := legalResult{}

	legalFiles := make([]legaldoc.File, 0, len(files))
	for _, f := range files {
		legalFiles = append(legalFiles, legaldoc.File{Path: f.Path, Size: int64(len(f.Data)), Content: f.Data})
	}
	native := nativeDeclarations(files)

	decl := legaldoc.Declaration{Source: "yaji-package.json"}
	hasDeclaration := false
	if pkgResult.Present && pkgResult.Manifest.License != nil {
		decl.License = *pkgResult.Manifest.License
		hasDeclaration = true
	}
	if pkgResult.Present && pkgResult.Manifest.Copyright != nil {
		decl.Copyright = *pkgResult.Manifest.Copyright
		hasDeclaration = true
	}
	// 作者显式选择覆盖清单声明，并进入冲突比较（结构化声明 vs 包内文件）。
	if in.License != nil {
		decl.License = legaldoc.NormalizeLicense(*in.License)
		hasDeclaration = true
	}
	if in.Copyright != nil {
		decl.Copyright = legaldoc.NormalizeCopyright(*in.Copyright)
		hasDeclaration = true
	}

	detectInput := legaldoc.Input{Files: legalFiles, Native: native}
	if hasDeclaration {
		detectInput.Manifest = &decl
	}
	detect := legaldoc.Detect(detectInput)

	explicitLicense := in.License != nil
	explicitCopyright := in.Copyright != nil
	usedDefaultLicense := false
	usedDefaultCopyright := false

	// ---- 协议最终值 ----
	switch {
	case explicitLicense:
		normalized := legaldoc.NormalizeLicense(*in.License)
		if err := legaldoc.ValidateLicense(normalized); err != nil {
			return legalResult{}, pipeErr(CodeInvalidLicense, err.Error(), map[string]any{"field": "license"})
		}
		out.License = normalized
		out.LicenseSource = legaldoc.LicenseSourceUser
	case detect.License.Suggested.Kind != "" && detect.License.Suggested.Kind != legaldoc.LicenseKindUnspecified:
		out.License = detect.License.Suggested
		out.LicenseSource = detect.License.SuggestedSource
	case in.LegalDefaults != nil && in.LegalDefaults.License.Kind != "" &&
		in.LegalDefaults.License.Kind != legaldoc.LicenseKindUnspecified:
		normalized := legaldoc.NormalizeLicense(in.LegalDefaults.License)
		if err := legaldoc.ValidateLicense(normalized); err != nil {
			return legalResult{}, pipeErr(CodeInvalidLicense, "作品 legalDefaults.license 不合法："+err.Error(),
				map[string]any{"field": "legalDefaults.license"})
		}
		out.License = normalized
		out.LicenseSource = legaldoc.LicenseSourceDefault
		usedDefaultLicense = true
		out.Warnings = append(out.Warnings, "包内未发现协议，使用作品 legalDefaults.license 预填；公开发布前需确认")
	default:
		out.License = legaldoc.License{Kind: legaldoc.LicenseKindUnspecified}
		out.LicenseSource = legaldoc.LicenseSourceDefault
	}

	// ---- 版权最终值 ----
	switch {
	case explicitCopyright:
		normalized := legaldoc.NormalizeCopyright(*in.Copyright)
		if err := legaldoc.ValidateCopyright(normalized); err != nil {
			return legalResult{}, pipeErr(CodeInvalidLicense, err.Error(), map[string]any{"field": "copyright"})
		}
		out.Copyright = normalized
	case hasCopyright(detect.Copyright.Suggested):
		out.Copyright = detect.Copyright.Suggested
	case in.LegalDefaults != nil && hasCopyright(in.LegalDefaults.Copyright):
		normalized := legaldoc.NormalizeCopyright(in.LegalDefaults.Copyright)
		if err := legaldoc.ValidateCopyright(normalized); err != nil {
			return legalResult{}, pipeErr(CodeInvalidLicense, "作品 legalDefaults.copyright 不合法："+err.Error(),
				map[string]any{"field": "legalDefaults.copyright"})
		}
		out.Copyright = normalized
		usedDefaultCopyright = true
		out.Warnings = append(out.Warnings, "包内未发现版权行，使用作品 legalDefaults.copyright 预填")
	default:
		out.Copyright = legaldoc.Copyright{}
	}
	if out.Copyright.Files == nil {
		out.Copyright.Files = []string{}
	}

	licenseJSON, err := json.Marshal(out.License)
	if err != nil {
		return legalResult{}, pipeErr(CodeInvalidLicense, "序列化协议声明失败："+err.Error(), nil)
	}
	copyrightJSON, err := json.Marshal(out.Copyright)
	if err != nil {
		return legalResult{}, pipeErr(CodeInvalidLicense, "序列化版权声明失败："+err.Error(), nil)
	}
	detectionJSON, err := json.Marshal(detect)
	if err != nil {
		return legalResult{}, pipeErr(CodeInvalidLicense, "序列化法务检测结果失败："+err.Error(), nil)
	}
	out.LicenseJSON = licenseJSON
	out.CopyrightJSON = copyrightJSON
	out.LegalDetection = detectionJSON
	out.LicenseConflict = detect.License.Conflict
	out.Warnings = append(out.Warnings, detect.Warnings...)

	// ---- 是否需要作者确认（handler → 409 legal_confirmation_required/license_conflict） ----
	needs := false
	if !in.ConfirmLegal {
		if !explicitLicense {
			if detect.License.Conflict || detect.License.Confidence == legaldoc.ConfidenceLow ||
				detect.License.Suggested.Kind == legaldoc.LicenseKindUnspecified || usedDefaultLicense {
				needs = true
			}
		}
		if !explicitCopyright && len(detect.Copyright.Candidates) > 1 {
			needs = true
		}
		if usedDefaultCopyright {
			needs = true
		}
	}
	out.NeedsConfirmation = needs
	return out, nil
}

// nativeDeclarations 从根目录原生清单（package.json / plugin.json / server.json / mcp.json）
// 提取 license/author/copyright 字段，作为 legaldoc 的优先级 2 输入。
// 解析失败的文件忽略（格式校验属于原生格式校验器，不在本包范围）。
func nativeDeclarations(files []File) []legaldoc.Declaration {
	var out []legaldoc.Declaration
	for _, f := range files {
		if !isNativeManifestPath(f.Path) {
			continue
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(f.Data, &raw); err != nil {
			continue
		}
		decl := legaldoc.Declaration{Source: f.Path}
		has := false
		if rawLicense, ok := raw["license"]; ok {
			if license, ok := parseNativeLicense(rawLicense); ok {
				decl.License = license
				has = true
			}
		}
		if rawCopyright, ok := raw["copyright"]; ok {
			var text string
			if json.Unmarshal(rawCopyright, &text) == nil && strings.TrimSpace(text) != "" {
				if lines := legaldoc.ParseCopyrightLines(text); len(lines) > 0 {
					decl.Copyright = legaldoc.Copyright{
						Holder: lines[0].Holder, Years: lines[0].Years,
						Notice: lines[0].Notice, Files: []string{f.Path},
					}
					has = true
				}
			} else {
				var copyright legaldoc.Copyright
				if json.Unmarshal(rawCopyright, &copyright) == nil && hasCopyright(copyright) {
					decl.Copyright = legaldoc.NormalizeCopyright(copyright)
					has = true
				}
			}
		}
		if !has {
			if rawAuthor, ok := raw["author"]; ok {
				if holder := parseAuthorName(rawAuthor); holder != "" {
					decl.Copyright = legaldoc.Copyright{Holder: holder, Notice: "© " + holder, Files: []string{f.Path}}
					has = true
				}
			}
		}
		if has {
			out = append(out, decl)
		}
	}
	return out
}

// isNativeManifestPath 判断原生清单路径：包根 package.json/plugin.json/server.json/mcp.json，
// 或 .claude-plugin/.codex-plugin 下的 plugin.json。
func isNativeManifestPath(p string) bool {
	lower := strings.ToLower(p)
	if !strings.Contains(p, "/") {
		switch lower {
		case "package.json", "plugin.json", "server.json", "mcp.json":
			return true
		}
		return false
	}
	switch lower {
	case ".claude-plugin/plugin.json", ".codex-plugin/plugin.json":
		return true
	}
	return false
}

// parseNativeLicense 解析原生清单里的 license：字符串走 LicenseFromSpec，对象按 legaldoc.License。
func parseNativeLicense(raw json.RawMessage) (legaldoc.License, bool) {
	var spec string
	if json.Unmarshal(raw, &spec) == nil {
		spec = strings.TrimSpace(spec)
		if spec == "" {
			return legaldoc.License{}, false
		}
		return legaldoc.LicenseFromSpec(spec), true
	}
	var license legaldoc.License
	if json.Unmarshal(raw, &license) == nil && license.Kind != "" {
		return license, true
	}
	return legaldoc.License{}, false
}

// parseAuthorName 解析 package.json author（字符串或 {name}）。
func parseAuthorName(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return strings.TrimSpace(text)
	}
	var obj struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		return strings.TrimSpace(obj.Name)
	}
	return ""
}

func hasCopyright(c legaldoc.Copyright) bool {
	return strings.TrimSpace(c.Holder) != "" || strings.TrimSpace(c.Years) != "" ||
		strings.TrimSpace(c.Notice) != "" || len(c.Files) > 0
}
