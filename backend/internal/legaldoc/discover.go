package legaldoc

import (
	"bytes"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// File 是发现所需的文件事实。Content 必须是包内原始字节；LICENSE/NOTICE 等根文件
// 与 SPDX 头扫描都依赖它，没有内容时只能记录文件存在，无法做指纹匹配。
type File struct {
	Path    string `json:"path"`
	Size    int64  `json:"size,omitempty"`
	Content []byte `json:"-"`
}

// Declaration 是调用方解析后的结构化声明（yaji-package.json 或原生清单字段）。
// Source 用于证据展示，建议填文件名，如 "yaji-package.json" / "package.json"。
type Declaration struct {
	Source    string    `json:"source,omitempty"`
	License   License   `json:"license"`
	Copyright Copyright `json:"copyright"`
}

// Input 是版权协议发现的全部输入。Manifest 是 yaji-package.json 的结构化声明；
// Native 是原生清单（package.json、插件 manifest、MCP 描述等）中提取的声明，按优先级排列。
type Input struct {
	Files    []File        `json:"files"`
	Manifest *Declaration  `json:"manifest,omitempty"`
	Native   []Declaration `json:"native,omitempty"`
}

// CopyrightCandidate 是一条版权发现候选（含证据文件）。
type CopyrightCandidate struct {
	Holder     string `json:"holder,omitempty"`
	Years      string `json:"years,omitempty"`
	Notice     string `json:"notice,omitempty"`
	File       string `json:"file,omitempty"`
	Source     string `json:"source"`
	Confidence string `json:"confidence"`
}

// SPDXHeaderResult 是 SPDX 头汇总结果（§3.3.8 优先级 5）。
type SPDXHeaderResult struct {
	LicenseIDs     []string `json:"licenseIds,omitempty"`     // 归一后的内置 SPDX ID
	Expressions    []string `json:"expressions,omitempty"`    // 复杂表达式或未收录 ID（不自动选择）
	CopyrightTexts []string `json:"copyrightTexts,omitempty"` // SPDX-FileCopyrightText 原文
	Files          []string `json:"files,omitempty"`          // 头信息所在文件
}

// LicenseDetection 对应 §4.9 的 legalDetection.license，并附带建议的最终声明。
type LicenseDetection struct {
	Source          string             `json:"source"`               // yaji_manifest/native_manifest/license_file/spdx_header/none
	Confidence      string             `json:"confidence"`           // high/medium/low
	SPDXID          string             `json:"spdxId,omitempty"`     // 唯一命中时的 SPDX ID
	Evidence        []string           `json:"evidence,omitempty"`   // 证据文件
	Conflict        bool               `json:"conflict"`             // 结构化声明与包内文件不一致（licenseConflict）
	Suggested       License            `json:"suggested"`            // 建议最终 license（预填）
	SuggestedSource string             `json:"suggestedSource"`      // 建议 licenseSource：manifest/detected/default
	Candidates      []LicenseCandidate `json:"candidates,omitempty"` // 并列展示的候选
}

// CopyrightDetection 对应 §4.9 的 legalDetection.copyright，并附带建议的最终声明。
type CopyrightDetection struct {
	Source     string               `json:"source"`               // yaji_manifest/native_manifest/notice_file/...
	Confidence string               `json:"confidence"`           // high/medium/low
	Notices    []string             `json:"notices,omitempty"`    // 所有发现到的版权行（全部展示）
	Files      []string             `json:"files,omitempty"`      // 证据文件
	Suggested  Copyright            `json:"suggested"`            // 建议最终 copyright（预填）
	Candidates []CopyrightCandidate `json:"candidates,omitempty"` // 候选（作者选择或合并）
}

// Detection 是版权协议自动发现的完整结果。
type Detection struct {
	License           LicenseDetection   `json:"license"`
	Copyright         CopyrightDetection `json:"copyright"`
	NeedsConfirmation bool               `json:"needsConfirmation"` // 冲突/缺省/低置信：公开发布前需作者确认
	Warnings          []string           `json:"warnings,omitempty"`
}

// Detect 按 §3.3.8 的优先级自动发现协议与版权。
//
// 顺序：yaji-package.json → 原生清单 → 根目录 LICENSE*/COPYING*/UNLICENSE →
// NOTICE/COPYRIGHT/AUTHORS 与 LICENSE 中的版权行 → SPDX 头 → 默认 unspecified。
// 冲突时不自动选择：Suggested 仍给出预填建议，但 Conflict/NeedsConfirmation=true，
// 并保留全部候选与证据文件；作者手动选择由调用方以 licenseSource=user 覆盖。
func Detect(in Input) Detection {
	ctx := buildPackageFiles(in.Files)
	warnings := []string{}
	headers := ExtractSPDXHeaders(in.Files)
	scan := scanLicenseFiles(ctx)

	// 根目录协议文件缺少原始内容时无法做指纹匹配，必须显式提示（避免静默漏检）。
	for _, f := range ctx {
		if f.root && isLicenseFileName(f.base) && len(f.Content) == 0 {
			warnings = appendUnique(warnings, "协议文件未提供原始内容，无法做指纹匹配："+f.Path)
		}
	}
	// 首版只识别包根协议文件；嵌套协议文件只提示，不参与自动识别。
	if nested := NestedLicenseFiles(in.Files); len(nested) > 0 {
		warnings = appendUnique(warnings, "发现非包根协议文件（首版只识别包根，未参与识别）："+strings.Join(nested, "、"))
	}

	det := Detection{}
	det.License, warnings = chooseLicense(in, headers, scan, warnings)
	det.Copyright = chooseCopyright(in, ctx, headers, &det.NeedsConfirmation, warnings)

	// 版权多个持有人时也需要作者确认（§3.3.8：多个版权行/持有人时全部展示，作者选择或合并）。
	if len(det.Copyright.Candidates) > 1 && distinctHolders(det.Copyright.Candidates) > 1 {
		det.NeedsConfirmation = true
		warnings = appendUnique(warnings, "发现多个版权持有人，全部并列展示，请作者选择或合并后再发布")
	}
	if det.License.Conflict || det.License.Suggested.Kind == LicenseKindUnspecified ||
		det.License.Confidence == ConfidenceLow || det.NeedsConfirmation {
		det.NeedsConfirmation = true
	}
	det.Warnings = dedupeStrings(warnings)
	return det
}

// chooseLicense 选择建议的协议声明并计算冲突。返回结果与累积的警告。
func chooseLicense(in Input, headers SPDXHeaderResult, scan fileLicenseScan, warnings []string) (LicenseDetection, []string) {
	det := LicenseDetection{Source: DetectSourceNone, Confidence: ConfidenceLow}
	var sourceFiles []string

	var chosen License
	var chosenSource string
	nativeLicense := firstNativeLicense(in.Native)
	switch {
	case in.Manifest != nil && hasLicenseDeclaration(in.Manifest.License):
		chosen, warnings = coerceDeclarationLicense(in.Manifest.License, warnings)
		det.Source = DetectSourceYajiManifest
		det.Confidence = ConfidenceHigh
		chosenSource = LicenseSourceManifest
		sourceFiles = append(sourceFiles, declarationName(in.Manifest, "yaji-package.json"))
	case nativeLicense != nil:
		chosen, warnings = coerceDeclarationLicense(nativeLicense.License, warnings)
		det.Source = DetectSourceNativeManifest
		det.Confidence = ConfidenceMedium
		chosenSource = LicenseSourceManifest
		sourceFiles = append(sourceFiles, declarationName(nativeLicense, "package.json"))
	case scan.definitive:
		chosen = licenseFromCandidate(scan.primary)
		det.Source = DetectSourceLicenseFile
		det.Confidence = scan.confidence
		chosenSource = LicenseSourceDetected
		sourceFiles = append(sourceFiles, scan.evidence...)
	case len(headers.LicenseIDs) == 1 && len(headers.Expressions) == 0:
		if license, ok := NewSPDXLicense(headers.LicenseIDs[0]); ok {
			chosen = license
			det.Source = DetectSourceSPDXHeader
			det.Confidence = ConfidenceMedium
			chosenSource = LicenseSourceDetected
			sourceFiles = append(sourceFiles, headers.Files...)
		} else {
			chosen = License{Kind: LicenseKindUnspecified}
			chosenSource = LicenseSourceDefault
		}
	default:
		chosen = License{Kind: LicenseKindUnspecified}
		chosenSource = LicenseSourceDefault
	}

	scanAmbiguous := scan.ambiguous
	conflict := false
	conflictEvidence := []string{}

	// 包内协议文件之间冲突（多个 LICENSE/COPYING 不一致或指纹歧义）。
	if scan.found && det.Source != DetectSourceLicenseFile && scan.conflict {
		conflict = true
		conflictEvidence = append(conflictEvidence, scan.evidence...)
		warnings = appendUnique(warnings, "包内多个协议文件不一致，未自动选择；请作者确认候选")
	}
	if scanAmbiguous {
		conflict = true
		conflictEvidence = append(conflictEvidence, scan.evidence...)
		warnings = appendUnique(warnings, "协议文件文本指纹存在歧义（与多个 SPDX 模板过近），请作者确认")
	}
	// 结构化声明（或 SPDX 头）与包内协议文件的一致性。
	chosenIdentity := licenseIdentity(chosen)
	if scan.found && det.Source != DetectSourceLicenseFile {
		for _, cand := range scan.candidates {
			identity := licenseIdentity(licenseFromCandidate(cand))
			if identity != chosenIdentity {
				conflict = true
				warnings = appendUnique(warnings, "结构化协议声明与包内协议文件不一致，未自动选择；请作者确认（以手动选择为准）")
				if cand.File != "" {
					conflictEvidence = append(conflictEvidence, cand.File)
				}
			}
		}
	}
	// SPDX 头：多个不同 ID / 复杂表达式不自动选择，并与最终声明比对。
	if len(headers.LicenseIDs) > 1 {
		conflict = true
		warnings = appendUnique(warnings, "多个文件声明的 SPDX-License-Identifier 不一致，未自动选择")
		conflictEvidence = append(conflictEvidence, headers.Files...)
	}
	if len(headers.Expressions) > 0 {
		warnings = appendUnique(warnings, "SPDX 头包含复杂表达式或未收录协议，首版不自动选择："+strings.Join(headers.Expressions, "、"))
		if det.Source != DetectSourceSPDXHeader {
			conflict = true
			conflictEvidence = append(conflictEvidence, headers.Files...)
		}
	}
	if len(headers.LicenseIDs) == 1 && det.Source != DetectSourceSPDXHeader {
		headerIdentity := "spdx:" + strings.ToLower(headers.LicenseIDs[0])
		if chosenIdentity != headerIdentity {
			conflict = true
			warnings = appendUnique(warnings, "SPDX 头声明的协议与当前建议不一致，请作者确认")
			conflictEvidence = append(conflictEvidence, headers.Files...)
		}
	}
	if scan.found && len(scan.candidates) > 0 && det.Source == DetectSourceLicenseFile {
		// 文件来源本身已确定；若同名文件仍存在其他候选（同一身份不同文件）不构成冲突。
	}
	// 多个许可证文件但身份一致 → 不冲突，仅作为证据。

	if conflict {
		if det.Confidence == ConfidenceHigh {
			det.Confidence = ConfidenceMedium
		}
	}
	det.Conflict = conflict
	det.Suggested = chosen
	det.SuggestedSource = chosenSource
	if chosen.Kind == LicenseKindSPDX {
		det.SPDXID = chosen.ID
	}
	det.Evidence = dedupeStrings(append(append(sourceFiles, conflictEvidence...), scan.evidence...))
	det.Candidates = scan.candidates
	if len(headers.LicenseIDs) == 1 {
		info, _ := LicenseInfoByID(headers.LicenseIDs[0])
		det.Candidates = append(det.Candidates, LicenseCandidate{
			SPDXID:     info.ID,
			Name:       info.Name,
			Confidence: ConfidenceMedium,
			Kind:       LicenseKindSPDX,
			File:       firstString(headers.Files),
		})
	}
	return det, warnings
}

// chooseCopyright 汇总版权候选并给出建议声明。needsConfirm 会被更新。
func chooseCopyright(in Input, ctx []packageFile, headers SPDXHeaderResult, needsConfirm *bool, warnings []string) CopyrightDetection {
	det := CopyrightDetection{Source: DetectSourceNone, Confidence: ConfidenceLow}
	var candidates []CopyrightCandidate

	addCandidate := func(c CopyrightCandidate) {
		clean, ok := SanitizeCopyright(Copyright{Holder: c.Holder, Years: c.Years, Notice: c.Notice})
		if !ok {
			return
		}
		c.Holder = truncateRunes(clean.Holder, MaxHolderRunes)
		c.Years = truncateRunes(clean.Years, MaxYearsRunes)
		c.Notice = truncateRunes(clean.Notice, MaxNoticeRunes)
		if c.Notice == "" && c.Holder == "" && c.Years == "" {
			return
		}
		candidates = append(candidates, c)
	}

	// 优先级 1：yaji-package.json 结构化版权。
	if in.Manifest != nil && hasCopyrightDeclaration(in.Manifest.Copyright) {
		c := normalizeCopyrightCandidate(in.Manifest.Copyright)
		addCandidate(CopyrightCandidate{
			Holder: c.Holder, Years: c.Years, Notice: c.Notice,
			File:   declarationName(in.Manifest, "yaji-package.json"),
			Source: DetectSourceYajiManifest, Confidence: ConfidenceHigh,
		})
	}
	// 优先级 2：原生清单。
	for i := range in.Native {
		native := &in.Native[i]
		if !hasCopyrightDeclaration(native.Copyright) {
			continue
		}
		c := normalizeCopyrightCandidate(native.Copyright)
		addCandidate(CopyrightCandidate{
			Holder: c.Holder, Years: c.Years, Notice: c.Notice,
			File:   declarationName(native, "package.json"),
			Source: DetectSourceNativeManifest, Confidence: ConfidenceMedium,
		})
	}
	// 优先级 4：NOTICE / COPYRIGHT / AUTHORS（根目录）。
	for _, f := range ctx {
		if !f.root || len(f.Content) == 0 {
			continue
		}
		switch {
		case isNoticeFileName(f.base):
			for _, c := range ParseCopyrightLines(string(f.Content)) {
				c.File, c.Source, c.Confidence = f.Path, DetectSourceNoticeFile, ConfidenceHigh
				addCandidate(c)
			}
		case isCopyrightFileName(f.base):
			for _, c := range ParseCopyrightLines(string(f.Content)) {
				c.File, c.Source, c.Confidence = f.Path, DetectSourceCopyrightFile, ConfidenceHigh
				addCandidate(c)
			}
		case isAuthorsFileName(f.base):
			for _, c := range ParseCopyrightLines(string(f.Content)) {
				c.File, c.Source, c.Confidence = f.Path, DetectSourceAuthorsFile, ConfidenceMedium
				addCandidate(c)
			}
		}
	}
	// 优先级 3/4：LICENSE/COPYING/UNLICENSE 中的版权行。
	for _, f := range ctx {
		if !f.root || !isLicenseFileName(f.base) || len(f.Content) == 0 {
			continue
		}
		for _, c := range ParseCopyrightLines(string(f.Content)) {
			c.File, c.Source, c.Confidence = f.Path, DetectSourceLicenseFile, ConfidenceHigh
			addCandidate(c)
		}
	}
	// 优先级 5：SPDX-FileCopyrightText。
	for _, text := range headers.CopyrightTexts {
		for _, c := range copyrightFromSPDXText(text, firstString(headers.Files)) {
			addCandidate(c)
		}
	}

	candidates = dedupeCopyrightCandidates(candidates)
	det.Candidates = candidates
	for _, c := range candidates {
		det.Notices = appendUnique(det.Notices, c.Notice)
		if c.File != "" {
			det.Files = appendUnique(det.Files, c.File)
		}
	}
	det.Files = dedupeStrings(det.Files)

	if len(candidates) == 0 {
		return det
	}
	// 建议值：清单版权 > 原生清单 > 文件发现；文件发现时合并全部证据文件。
	first := candidates[0]
	suggested := Copyright{Holder: first.Holder, Years: first.Years, Notice: first.Notice}
	suggested.Files = append([]string(nil), det.Files...)
	if first.Source == DetectSourceYajiManifest || first.Source == DetectSourceNativeManifest {
		if in.Manifest != nil && first.Source == DetectSourceYajiManifest {
			suggested = normalizeCopyrightCandidate(in.Manifest.Copyright)
		} else if native := firstNativeWithCopyright(in.Native); native != nil && first.Source == DetectSourceNativeManifest {
			suggested = normalizeCopyrightCandidate(native.Copyright)
		}
		if first.Source == DetectSourceNativeManifest {
			det.Confidence = ConfidenceMedium
		} else {
			det.Confidence = ConfidenceHigh
		}
	} else {
		det.Confidence = maxConfidence(candidates)
	}
	clamped, clampedChanged := clampCopyright(suggested)
	if clampedChanged {
		warnings = appendUnique(warnings, "版权预填内容超过长度上限，已按上限截断，请作者确认")
		*needsConfirm = true
	}
	det.Suggested = clamped
	det.Source = first.Source
	if len(det.Notices) == 0 {
		det.Notices = append(det.Notices, clamped.Notice)
	}

	// 清单版权与文件发现不一致时提示（不自动覆盖）。
	declared := first.Source == DetectSourceYajiManifest || first.Source == DetectSourceNativeManifest
	if declared {
		declaredHolder := strings.ToLower(strings.TrimSpace(first.Holder))
		for _, c := range candidates[1:] {
			if c.Source != DetectSourceYajiManifest && c.Source != DetectSourceNativeManifest {
				if declaredHolder != "" && strings.ToLower(strings.TrimSpace(c.Holder)) != "" &&
					declaredHolder != strings.ToLower(strings.TrimSpace(c.Holder)) {
					*needsConfirm = true
					warnings = appendUnique(warnings, "结构化版权声明与包内版权行不一致，请作者选择或合并")
					break
				}
			}
		}
	}
	return det
}

// fileLicenseScan 是根目录协议文件的扫描结果。
type fileLicenseScan struct {
	found      bool
	definitive bool // 所有文件候选身份一致且无歧义
	primary    LicenseCandidate
	candidates []LicenseCandidate
	evidence   []string
	confidence string
	conflict   bool
	ambiguous  bool
}

func (s fileLicenseScan) primaryFile() string {
	if s.primary.File != "" {
		return s.primary.File
	}
	return firstString(s.evidence)
}

// scanLicenseFiles 匹配根目录 LICENSE*/COPYING*/UNLICENSE 文本指纹。
func scanLicenseFiles(ctx []packageFile) fileLicenseScan {
	scan := fileLicenseScan{confidence: ConfidenceLow}
	for _, f := range ctx {
		if !f.root || !isLicenseFileName(f.base) {
			continue
		}
		scan.found = true
		scan.evidence = appendUnique(scan.evidence, f.Path)
		if len(f.Content) == 0 {
			scan.candidates = append(scan.candidates, LicenseCandidate{
				Kind:       LicenseKindCustom,
				Name:       truncateRunes(f.base, MaxLicenseNameRunes),
				File:       f.Path,
				Confidence: ConfidenceLow,
			})
			continue
		}
		if len(f.Content) > maxLicenseFileBytes {
			scan.candidates = append(scan.candidates, LicenseCandidate{
				Kind:       LicenseKindCustom,
				Name:       truncateRunes(customLicenseName(f.Content, f.base), MaxLicenseNameRunes),
				File:       f.Path,
				Confidence: ConfidenceLow,
			})
			continue
		}
		match := MatchText(string(f.Content))
		switch {
		case match.SPDXID != "":
			scan.candidates = append(scan.candidates, LicenseCandidate{
				SPDXID:     match.SPDXID,
				Name:       match.Name,
				Similarity: match.Similarity,
				Confidence: match.Confidence,
				Kind:       LicenseKindSPDX,
				File:       f.Path,
			})
		case match.Ambiguous:
			// 多个模板过近：每个候选都标记歧义，调用方必须让作者确认。
			for _, c := range match.Candidates {
				scan.candidates = append(scan.candidates, LicenseCandidate{
					SPDXID:     c.SPDXID,
					Name:       c.Name,
					Similarity: c.Similarity,
					Confidence: c.Confidence,
					Kind:       LicenseKindSPDX,
					File:       f.Path,
					Ambiguous:  true,
				})
			}
			scan.ambiguous = true
		default:
			// 无法高置信匹配 SPDX → custom，不冒充标准协议。
			scan.candidates = append(scan.candidates, LicenseCandidate{
				Kind:       LicenseKindCustom,
				Name:       truncateRunes(customLicenseName(f.Content, f.base), MaxLicenseNameRunes),
				File:       f.Path,
				Confidence: ConfidenceLow,
			})
		}
	}
	if len(scan.candidates) == 0 {
		return scan
	}
	identities := make(map[string]struct{}, len(scan.candidates))
	for _, c := range scan.candidates {
		identities[licenseIdentity(licenseFromCandidate(c))] = struct{}{}
	}
	if len(identities) > 1 {
		scan.conflict = true
	}
	scan.primary = scan.candidates[0]
	if scan.ambiguous {
		scan.conflict = true
	}
	scan.definitive = !scan.conflict
	if scan.definitive {
		scan.confidence = maxCandidateConfidence(scan.candidates)
	}
	return scan
}

const maxLicenseFileBytes = 1 << 20

func maxCandidateConfidence(candidates []LicenseCandidate) string {
	confidence := ConfidenceLow
	for _, c := range candidates {
		if c.Confidence == ConfidenceHigh {
			return ConfidenceHigh
		}
		if c.Confidence == ConfidenceMedium {
			confidence = ConfidenceMedium
		}
	}
	return confidence
}

func maxConfidence(candidates []CopyrightCandidate) string {
	confidence := ConfidenceLow
	for _, c := range candidates {
		if c.Confidence == ConfidenceHigh {
			return ConfidenceHigh
		}
		if c.Confidence == ConfidenceMedium {
			confidence = ConfidenceMedium
		}
	}
	return confidence
}

// licenseFromCandidate 把候选转成建议声明。
func licenseFromCandidate(c LicenseCandidate) License {
	if c.Kind == LicenseKindCustom {
		return License{Kind: LicenseKindCustom, Name: c.Name, File: c.File}
	}
	if license, ok := NewSPDXLicense(c.SPDXID); ok {
		license.File = c.File
		if c.File == "" {
			license.File = ""
		}
		return license
	}
	return License{Kind: LicenseKindCustom, Name: c.Name, File: c.File}
}

// licenseIdentity 返回协议身份键，用于冲突比较。
func licenseIdentity(l License) string {
	switch l.Kind {
	case LicenseKindSPDX:
		if id, ok := NormalizeID(l.ID); ok {
			return "spdx:" + strings.ToLower(id)
		}
		return "spdx:" + strings.ToLower(strings.TrimSpace(l.ID))
	case LicenseKindCustom:
		return "custom:" + strings.ToLower(strings.TrimSpace(l.Name))
	case LicenseKindAllRightsReserved:
		return "all-rights-reserved"
	case LicenseKindUnspecified:
		return "unspecified"
	default:
		return ""
	}
}

// coerceDeclarationLicense 把结构化声明转成可用的 License；未收录的 SPDX ID 降级为 custom 并警告。
func coerceDeclarationLicense(l License, warnings []string) (License, []string) {
	n := NormalizeLicense(l)
	if n.Kind == LicenseKindSPDX {
		if _, ok := NormalizeID(n.ID); !ok {
			warnings = appendUnique(warnings, "结构化声明中的 SPDX ID 不在内置列表，按自定义协议处理："+n.ID)
			return License{Kind: LicenseKindCustom, Name: truncateRunes(n.ID, MaxLicenseNameRunes), File: n.File}, warnings
		}
	}
	return n, warnings
}

func hasLicenseDeclaration(l License) bool {
	return !isBlank(l.Kind) || !isBlank(l.ID) || !isBlank(l.Name) || !isBlank(l.File) || !isBlank(l.Text)
}

func hasCopyrightDeclaration(c Copyright) bool {
	return !isBlank(c.Holder) || !isBlank(c.Years) || !isBlank(c.Notice) || len(c.Files) > 0
}

func firstNativeLicense(native []Declaration) *Declaration {
	for i := range native {
		if hasLicenseDeclaration(native[i].License) {
			return &native[i]
		}
	}
	return nil
}

func firstNativeWithCopyright(native []Declaration) *Declaration {
	for i := range native {
		if hasCopyrightDeclaration(native[i].Copyright) {
			return &native[i]
		}
	}
	return nil
}

func declarationName(d *Declaration, fallback string) string {
	if d != nil && !isBlank(d.Source) {
		return strings.TrimSpace(d.Source)
	}
	return fallback
}

func normalizeCopyrightCandidate(c Copyright) Copyright {
	c = NormalizeCopyright(c)
	if isBlank(c.Notice) {
		switch {
		case !isBlank(c.Holder) && !isBlank(c.Years):
			c.Notice = "© " + c.Years + " " + c.Holder
		case !isBlank(c.Holder):
			c.Notice = "© " + c.Holder
		case !isBlank(c.Years):
			c.Notice = "© " + c.Years
		}
	}
	c.Holder = truncateRunes(c.Holder, MaxHolderRunes)
	c.Years = truncateRunes(c.Years, MaxYearsRunes)
	c.Notice = truncateRunes(c.Notice, MaxNoticeRunes)
	return c
}

func firstString(items []string) string {
	if len(items) == 0 {
		return ""
	}
	return items[0]
}

func appendUnique(list []string, values ...string) []string {
	seen := make(map[string]struct{}, len(list))
	for _, v := range list {
		seen[v] = struct{}{}
	}
	for _, v := range values {
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		list = append(list, v)
	}
	return list
}

func dedupeStrings(values []string) []string {
	out := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, v := range values {
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

func distinctHolders(candidates []CopyrightCandidate) int {
	seen := make(map[string]struct{}, len(candidates))
	for _, c := range candidates {
		holder := strings.ToLower(strings.TrimSpace(c.Holder))
		if holder != "" {
			seen[holder] = struct{}{}
		}
	}
	return len(seen)
}

// dedupeCopyrightCandidates 按 (notice, holder, years) 去重并保留首次出现顺序。
func dedupeCopyrightCandidates(candidates []CopyrightCandidate) []CopyrightCandidate {
	out := make([]CopyrightCandidate, 0, len(candidates))
	seen := make(map[string]struct{}, len(candidates))
	for _, c := range candidates {
		key := strings.ToLower(strings.TrimSpace(c.Notice)) + "|" +
			strings.ToLower(strings.TrimSpace(c.Holder)) + "|" + strings.TrimSpace(c.Years)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, c)
	}
	return out
}

// copyrightFromSPDXText 把 SPDX-FileCopyrightText 的值转成版权候选。
func copyrightFromSPDXText(text, file string) []CopyrightCandidate {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	parsed := ParseCopyrightLines("© " + text)
	if len(parsed) > 0 {
		for i := range parsed {
			parsed[i].File = file
			parsed[i].Source = DetectSourceSPDXHeader
			parsed[i].Confidence = ConfidenceMedium
		}
		return parsed
	}
	holder := truncateRunes(text, MaxHolderRunes)
	return []CopyrightCandidate{{
		Holder:     holder,
		Notice:     truncateRunes("© "+text, MaxNoticeRunes),
		File:       file,
		Source:     DetectSourceSPDXHeader,
		Confidence: ConfidenceMedium,
	}}
}

// customLicenseName 从未匹配的协议文件中提取可读名称：首段非空行，否则文件名。
func customLicenseName(content []byte, fallback string) string {
	for _, line := range strings.Split(string(content), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "#"))
		if line == "" {
			continue
		}
		return truncateRunes(line, MaxLicenseNameRunes)
	}
	return truncateRunes(fallback, MaxLicenseNameRunes)
}

// 版权行解析用正则。
var (
	copyrightLineRe = regexp.MustCompile(`(?i)^(?:版\s*权\s*所\s*有|copyright(?:\s*(?:\(c\)|©))?|\(c\)|©)\s*[:：]?\s*`)
	yearTokenRe     = regexp.MustCompile(`(?:19|20)[0-9]{2}(?:\s*[-–—~至]\s*(?:(?:19|20)[0-9]{2}|present|now))?`)
	allRightsRe     = regexp.MustCompile(`(?i)\ball rights reserved\.?`)
	placeholderRe   = regexp.MustCompile(`(?:<[^>]*>|\[[^\]]*\])`)
)

// ParseCopyrightLines 从文本中解析版权行，提取持有人、年份与展示文本。
// 支持 `Copyright (c) 2020-2026 林见`、`© 2020 林见`、`版权所有 © 2020 林见`、
// `Copyright 2020 by Lin` 等常见写法；含占位符（如 `<year>`）的模板行会被跳过。
func ParseCopyrightLines(text string) []CopyrightCandidate {
	var out []CopyrightCandidate
	seen := make(map[string]struct{})
	for _, rawLine := range strings.Split(text, "\n") {
		line := stripCommentPrefix(strings.TrimSpace(rawLine))
		if line == "" || placeholderRe.MatchString(line) {
			continue
		}
		if strings.HasPrefix(strings.ToLower(line), "spdx-") {
			continue
		}
		loc := copyrightLineRe.FindStringIndex(line)
		if loc == nil {
			continue
		}
		rest := strings.TrimSpace(line[loc[1]:])
		// 处理 "版权所有 © 2020 ..." 这类多重前缀。
		for {
			inner := copyrightLineRe.FindStringIndex(rest)
			if inner == nil || inner[0] != 0 {
				break
			}
			rest = strings.TrimSpace(rest[inner[1]:])
		}
		rest = strings.TrimSpace(allRightsRe.ReplaceAllString(rest, ""))
		years := normalizeCopyrightYears(rest)
		holder := extractCopyrightHolder(rest)
		if holder == "" && years == "" {
			continue
		}
		if IsBoilerplateCopyrightText(holder) || IsBoilerplateCopyrightText(rest) {
			continue
		}
		notice := buildCopyrightNotice(holder, years)
		key := strings.ToLower(notice)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, CopyrightCandidate{
			Holder: truncateRunes(holder, MaxHolderRunes),
			Years:  truncateRunes(years, MaxYearsRunes),
			Notice: truncateRunes(notice, MaxNoticeRunes),
		})
	}
	return out
}

// stripCommentPrefix 去掉版权行前面的注释符号，如 `# Copyright ...` / `// (c) ...`。
func stripCommentPrefix(line string) string {
	for {
		trimmed := false
		for _, prefix := range []string{"#", "//", "/*", "*", ";", "<!--", ">", "\"", "'"} {
			if strings.HasPrefix(line, prefix) {
				line = strings.TrimSpace(strings.TrimPrefix(line, prefix))
				trimmed = true
				break
			}
		}
		if !trimmed {
			return line
		}
	}
}

// normalizeCopyrightYears 提取年份/年份区间，统一连字符并合并多个年份。
func normalizeCopyrightYears(text string) string {
	matches := yearTokenRe.FindAllString(text, -1)
	if len(matches) == 0 {
		return ""
	}
	for i, m := range matches {
		m = strings.ReplaceAll(m, "–", "-")
		m = strings.ReplaceAll(m, "—", "-")
		m = strings.ReplaceAll(m, "~", "-")
		m = strings.ReplaceAll(m, "至", "-")
		m = strings.Join(strings.Fields(m), "")
		matches[i] = m
	}
	years := strings.Join(matches, ", ")
	return truncateRunes(years, MaxYearsRunes)
}

// extractCopyrightHolder 去掉年份、连接词标点后得到持有人。
func extractCopyrightHolder(text string) string {
	holder := yearTokenRe.ReplaceAllString(text, " ")
	holder = strings.TrimSpace(holder)
	holder = strings.TrimPrefix(holder, "by ")
	holder = strings.TrimPrefix(holder, "By ")
	holder = strings.TrimLeft(holder, ",.:;—-– \t")
	// 不裁剪结尾的 "."：持有人常见 "Inc." / "Ltd." 等缩写，保留原文更准确。
	holder = strings.TrimRight(holder, ",;:—-– \t")
	holder = strings.Join(strings.Fields(holder), " ")
	return holder
}

func buildCopyrightNotice(holder, years string) string {
	switch {
	case holder != "" && years != "":
		return "© " + years + " " + holder
	case holder != "":
		return "© " + holder
	case years != "":
		return "© " + years
	default:
		return ""
	}
}

// ExtractSPDXHeaders 扫描文件文本中的 SPDX-License-Identifier / SPDX-FileCopyrightText。
// 复杂表达式（OR/AND/WITH）与未收录 ID 只记录到 Expressions，不自动选择。
func ExtractSPDXHeaders(files []File) SPDXHeaderResult {
	res := SPDXHeaderResult{}
	ids := make(map[string]struct{})
	expressions := make(map[string]struct{})
	copyrights := make(map[string]struct{})
	evidence := make(map[string]struct{})
	for _, f := range files {
		content := f.Content
		if len(content) == 0 || len(content) > maxHeaderScanBytes {
			continue
		}
		if bytes.IndexByte(content, 0) >= 0 || !utf8.Valid(content) {
			continue
		}
		for _, line := range strings.Split(string(content), "\n") {
			lower := strings.ToLower(line)
			if idx := strings.Index(lower, "spdx-license-identifier:"); idx >= 0 {
				if value := cleanSPDXHeaderValue(line[idx+len("spdx-license-identifier:"):]); value != "" {
					addSPDXLicenseValue(value, ids, expressions)
					evidence[f.Path] = struct{}{}
				}
			}
			if idx := strings.Index(lower, "spdx-filecopyrighttext:"); idx >= 0 {
				if value := cleanSPDXHeaderValue(line[idx+len("spdx-filecopyrighttext:"):]); value != "" {
					copyrights[value] = struct{}{}
					evidence[f.Path] = struct{}{}
				}
			}
		}
	}
	for id := range ids {
		res.LicenseIDs = append(res.LicenseIDs, id)
	}
	for expr := range expressions {
		res.Expressions = append(res.Expressions, expr)
	}
	for text := range copyrights {
		res.CopyrightTexts = append(res.CopyrightTexts, text)
	}
	for file := range evidence {
		res.Files = append(res.Files, file)
	}
	sort.Strings(res.LicenseIDs)
	sort.Strings(res.Expressions)
	sort.Strings(res.CopyrightTexts)
	sort.Strings(res.Files)
	return res
}

const maxHeaderScanBytes = 512 * 1024

// addSPDXLicenseValue 归类 SPDX-License-Identifier 的值。
func addSPDXLicenseValue(value string, ids, expressions map[string]struct{}) {
	lower := strings.ToLower(value)
	if lower == "noassertion" || lower == "none" {
		expressions[value] = struct{}{}
		return
	}
	if strings.Contains(lower, " or ") || strings.Contains(lower, " and ") || strings.Contains(lower, " with ") {
		expressions[value] = struct{}{}
		return
	}
	if id, ok := NormalizeID(value); ok {
		ids[id] = struct{}{}
		return
	}
	expressions[value] = struct{}{}
}

// cleanSPDXHeaderValue 清理头值：去掉注释结尾、引号与首尾空白。
func cleanSPDXHeaderValue(value string) string {
	value = strings.TrimSpace(value)
	for _, suffix := range []string{"*/", "-->", "\"", "'", "#"} {
		value = strings.TrimSpace(strings.TrimSuffix(value, suffix))
	}
	value = strings.TrimSpace(strings.TrimSuffix(value, "."))
	return value
}

// packageFile 是用于发现的包内文件（去掉单一包裹目录后的相对路径）。
type packageFile struct {
	File
	rel  string
	root bool
	base string // 小写 basename
}

// buildPackageFiles 归一化路径并剥掉唯一包裹目录（Git 导入仓库常带一层目录）。
func buildPackageFiles(files []File) []packageFile {
	cleaned := make([]string, 0, len(files))
	kept := make([]File, 0, len(files))
	for _, f := range files {
		p := cleanRelPath(f.Path)
		if p == "" {
			continue
		}
		cleaned = append(cleaned, p)
		kept = append(kept, f)
	}
	wrapper := commonWrapperDir(cleaned)
	out := make([]packageFile, 0, len(kept))
	for i, p := range cleaned {
		rel := strings.TrimPrefix(p, wrapper)
		out = append(out, packageFile{
			File: kept[i],
			rel:  rel,
			root: !strings.Contains(rel, "/"),
			base: strings.ToLower(path.Base(rel)),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].rel < out[j].rel })
	return out
}

func cleanRelPath(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	if p == "" || strings.HasSuffix(p, "/") {
		return ""
	}
	for strings.HasPrefix(p, "./") {
		p = p[2:]
	}
	p = strings.TrimPrefix(p, "/")
	if p == "" || p == "." {
		return ""
	}
	p = path.Clean(p)
	if p == "." || p == ".." || strings.HasPrefix(p, "../") {
		return ""
	}
	return p
}

func commonWrapperDir(cleaned []string) string {
	if len(cleaned) == 0 {
		return ""
	}
	prefix := ""
	for i, p := range cleaned {
		parts := strings.SplitN(p, "/", 2)
		if len(parts) < 2 {
			return ""
		}
		cand := parts[0] + "/"
		if i == 0 {
			prefix = cand
			continue
		}
		if !strings.HasPrefix(p, prefix) {
			return ""
		}
	}
	return prefix
}

// isLicenseFileName 判断包根文件名是否属于 LICENSE*/COPYING*/UNLICENSE 家族。
func isLicenseFileName(base string) bool {
	lower := strings.ToLower(base)
	switch {
	case lower == "license", lower == "licence", lower == "unlicense":
		return true
	case strings.HasPrefix(lower, "license."), strings.HasPrefix(lower, "license-"), strings.HasPrefix(lower, "license_"),
		strings.HasPrefix(lower, "licence."), strings.HasPrefix(lower, "licence-"), strings.HasPrefix(lower, "licence_"):
		return true
	case strings.HasPrefix(lower, "unlicense."), strings.HasPrefix(lower, "unlicense-"):
		return true
	case strings.HasPrefix(lower, "copying."), strings.HasPrefix(lower, "copying-"), lower == "copying":
		return true
	case strings.HasSuffix(strings.TrimSuffix(lower, path.Ext(lower)), "-license"),
		strings.HasSuffix(strings.TrimSuffix(lower, path.Ext(lower)), "-licence"):
		return true
	}
	return false
}

func isNoticeFileName(base string) bool {
	lower := strings.ToLower(base)
	return lower == "notice" || strings.HasPrefix(lower, "notice.") || strings.HasPrefix(lower, "notice-") || strings.HasPrefix(lower, "notice_")
}

func isCopyrightFileName(base string) bool {
	lower := strings.ToLower(base)
	return lower == "copyright" || lower == "copyrights" ||
		strings.HasPrefix(lower, "copyright.") || strings.HasPrefix(lower, "copyright-") || strings.HasPrefix(lower, "copyright_")
}

func isAuthorsFileName(base string) bool {
	lower := strings.ToLower(base)
	return lower == "authors" || lower == "author" ||
		strings.HasPrefix(lower, "authors.") || strings.HasPrefix(lower, "authors-") || strings.HasPrefix(lower, "authors_") ||
		strings.HasPrefix(lower, "author.") || strings.HasPrefix(lower, "author-")
}

// NestedLicenseFiles 返回非包根的协议文件名，便于调用方提示“首版只识别根目录协议文件”。
func NestedLicenseFiles(files []File) []string {
	ctx := buildPackageFiles(files)
	var out []string
	for _, f := range ctx {
		if !f.root && isLicenseFileName(f.base) {
			out = append(out, f.Path)
		}
	}
	sort.Strings(out)
	return out
}
