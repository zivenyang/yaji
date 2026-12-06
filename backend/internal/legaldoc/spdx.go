package legaldoc

import (
	"embed"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

//go:embed spdx_texts/*.txt
var spdxTextFS embed.FS

// LicenseInfo 是内置 SPDX 协议清单项（供 /api/licenses 与前端渲染）。
type LicenseInfo struct {
	ID      string `json:"id"`      // SPDX ID
	Name    string `json:"name"`    // 展示名
	URL     string `json:"url"`     // SPDX 官方页面
	HasText bool   `json:"hasText"` // 是否内置离线全文（可用于指纹匹配与预览）
}

type spdxEntry struct {
	info    LicenseInfo
	textKey string // spdx_texts 下的文件名
}

// spdxCatalog 是内置协议清单（至少 12 种，覆盖 MIT/Apache/BSD/GPL/AGPL/LGPL/MPL/ISC/Unlicense/CC）。
// 首版不实现复杂 SPDX 表达式，只记录单一协议 ID。
var spdxCatalog = []spdxEntry{
	{info: LicenseInfo{ID: "AGPL-3.0", Name: "GNU Affero General Public License v3.0", URL: "https://spdx.org/licenses/AGPL-3.0.html", HasText: true}, textKey: "spdx_texts/AGPL-3.0.txt"},
	{info: LicenseInfo{ID: "Apache-2.0", Name: "Apache License 2.0", URL: "https://spdx.org/licenses/Apache-2.0.html", HasText: true}, textKey: "spdx_texts/Apache-2.0.txt"},
	{info: LicenseInfo{ID: "BSD-2-Clause", Name: `BSD 2-Clause "Simplified" License`, URL: "https://spdx.org/licenses/BSD-2-Clause.html", HasText: true}, textKey: "spdx_texts/BSD-2-Clause.txt"},
	{info: LicenseInfo{ID: "BSD-3-Clause", Name: `BSD 3-Clause "New" or "Revised" License`, URL: "https://spdx.org/licenses/BSD-3-Clause.html", HasText: true}, textKey: "spdx_texts/BSD-3-Clause.txt"},
	{info: LicenseInfo{ID: "CC-BY-4.0", Name: "Creative Commons Attribution 4.0 International", URL: "https://spdx.org/licenses/CC-BY-4.0.html", HasText: true}, textKey: "spdx_texts/CC-BY-4.0.txt"},
	{info: LicenseInfo{ID: "CC0-1.0", Name: "Creative Commons Zero v1.0 Universal", URL: "https://spdx.org/licenses/CC0-1.0.html", HasText: true}, textKey: "spdx_texts/CC0-1.0.txt"},
	{info: LicenseInfo{ID: "GPL-2.0", Name: "GNU General Public License v2.0", URL: "https://spdx.org/licenses/GPL-2.0.html", HasText: true}, textKey: "spdx_texts/GPL-2.0.txt"},
	{info: LicenseInfo{ID: "GPL-3.0", Name: "GNU General Public License v3.0", URL: "https://spdx.org/licenses/GPL-3.0.html", HasText: true}, textKey: "spdx_texts/GPL-3.0.txt"},
	{info: LicenseInfo{ID: "ISC", Name: "ISC License", URL: "https://spdx.org/licenses/ISC.html", HasText: true}, textKey: "spdx_texts/ISC.txt"},
	{info: LicenseInfo{ID: "LGPL-2.1", Name: "GNU Lesser General Public License v2.1", URL: "https://spdx.org/licenses/LGPL-2.1.html", HasText: true}, textKey: "spdx_texts/LGPL-2.1.txt"},
	{info: LicenseInfo{ID: "MIT", Name: "MIT License", URL: "https://spdx.org/licenses/MIT.html", HasText: true}, textKey: "spdx_texts/MIT.txt"},
	{info: LicenseInfo{ID: "MIT-0", Name: "MIT No Attribution", URL: "https://spdx.org/licenses/MIT-0.html", HasText: true}, textKey: "spdx_texts/MIT-0.txt"},
	{info: LicenseInfo{ID: "MPL-2.0", Name: "Mozilla Public License 2.0", URL: "https://spdx.org/licenses/MPL-2.0.html", HasText: true}, textKey: "spdx_texts/MPL-2.0.txt"},
	{info: LicenseInfo{ID: "Unlicense", Name: "The Unlicense", URL: "https://spdx.org/licenses/Unlicense.html", HasText: true}, textKey: "spdx_texts/Unlicense.txt"},
}

var (
	catalogByLower = func() map[string]string {
		m := make(map[string]string, len(spdxCatalog))
		for _, e := range spdxCatalog {
			m[strings.ToLower(e.info.ID)] = e.info.ID
		}
		return m
	}()
	catalogByID = func() map[string]spdxEntry {
		m := make(map[string]spdxEntry, len(spdxCatalog))
		for _, e := range spdxCatalog {
			m[e.info.ID] = e
		}
		return m
	}()
)

// licenseAliases 把常见 SPDX 别名/简写归一为内置 ID。
// 首版不做复杂 SPDX 表达式：`GPL-2.0-only`、`GPL-2.0-or-later` 等归一到 GPL-2.0，
// 不区分 or-later 语义，集成阶段如需精确语义应扩展数据模型。
var licenseAliases = map[string]string{
	"mit license":                      "MIT",
	"the mit license":                  "MIT",
	"mit-0":                            "MIT-0",
	"mit 0":                            "MIT-0",
	"mit no attribution":               "MIT-0",
	"apache":                           "Apache-2.0",
	"apache 2":                         "Apache-2.0",
	"apache 2.0":                       "Apache-2.0",
	"apache license":                   "Apache-2.0",
	"apache license 2.0":               "Apache-2.0",
	"apache license, version 2.0":      "Apache-2.0",
	"apache-2.0 license":               "Apache-2.0",
	"bsd":                              "BSD-3-Clause",
	"bsd 2-clause":                     "BSD-2-Clause",
	"bsd-2":                            "BSD-2-Clause",
	"bsd 2 clause":                     "BSD-2-Clause",
	"bsd 3-clause":                     "BSD-3-Clause",
	"bsd-3":                            "BSD-3-Clause",
	"bsd 3 clause":                     "BSD-3-Clause",
	"gplv2":                            "GPL-2.0",
	"gpl2":                             "GPL-2.0",
	"gpl-2":                            "GPL-2.0",
	"gpl-2.0-only":                     "GPL-2.0",
	"gpl-2.0-or-later":                 "GPL-2.0",
	"gplv3":                            "GPL-3.0",
	"gpl3":                             "GPL-3.0",
	"gpl-3":                            "GPL-3.0",
	"gpl-3.0-only":                     "GPL-3.0",
	"gpl-3.0-or-later":                 "GPL-3.0",
	"agplv3":                           "AGPL-3.0",
	"agpl3":                            "AGPL-3.0",
	"agpl-3":                           "AGPL-3.0",
	"agpl-3.0-only":                    "AGPL-3.0",
	"agpl-3.0-or-later":                "AGPL-3.0",
	"lgplv2.1":                         "LGPL-2.1",
	"lgpl2.1":                          "LGPL-2.1",
	"lgpl-2.1":                         "LGPL-2.1",
	"lgpl-2.1-only":                    "LGPL-2.1",
	"lgpl-2.1-or-later":                "LGPL-2.1",
	"mpl2":                             "MPL-2.0",
	"mpl-2":                            "MPL-2.0",
	"mpl 2.0":                          "MPL-2.0",
	"isc license":                      "ISC",
	"the unlicense":                    "Unlicense",
	"unlicensed":                       "Unlicense",
	"cc-by-4":                          "CC-BY-4.0",
	"cc by 4.0":                        "CC-BY-4.0",
	"creative commons attribution 4.0": "CC-BY-4.0",
	"cc0":                              "CC0-1.0",
	"cc-0":                             "CC0-1.0",
	"cc0 1.0":                          "CC0-1.0",
	"creative commons zero 1.0":        "CC0-1.0",
}

// normalizeIDKey 归一化 ID 查询键：小写、去首尾空白、折叠连续空白、下划线转连字符。
func normalizeIDKey(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, "_", "-")
	return strings.Join(strings.Fields(s), " ")
}

// NormalizeID 把 SPDX ID 或其常见别名归一为内置 ID；未收录时返回 false。
func NormalizeID(raw string) (string, bool) {
	key := normalizeIDKey(raw)
	if key == "" {
		return "", false
	}
	if id, ok := catalogByLower[key]; ok {
		return id, true
	}
	if id, ok := licenseAliases[key]; ok {
		return id, true
	}
	return "", false
}

// Licenses 返回内置协议清单（按 ID 排序的副本），供 /api/licenses 使用。
// 返回项的 HasText 表示该协议内置了离线全文，可用于指纹匹配与原文展示。
func Licenses() []LicenseInfo {
	out := make([]LicenseInfo, 0, len(spdxCatalog))
	for _, e := range spdxCatalog {
		out = append(out, e.info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// LicenseText 返回内置协议全文；未收录时返回 false。
func LicenseText(rawID string) (string, bool) {
	id, ok := NormalizeID(rawID)
	if !ok {
		return "", false
	}
	entry, ok := catalogByID[id]
	if !ok || !entry.info.HasText {
		return "", false
	}
	data, err := spdxTextFS.ReadFile(entry.textKey)
	if err != nil {
		return "", false
	}
	return string(data), true
}

// LicenseInfoByID 查询内置协议清单项（支持别名）。
func LicenseInfoByID(rawID string) (LicenseInfo, bool) {
	id, ok := NormalizeID(rawID)
	if !ok {
		return LicenseInfo{}, false
	}
	entry, ok := catalogByID[id]
	if !ok {
		return LicenseInfo{}, false
	}
	return entry.info, true
}

// NewSPDXLicense 由 ID 构造标准 SPDX 声明（名称/URL 来自内置清单）。
func NewSPDXLicense(rawID string) (License, bool) {
	info, ok := LicenseInfoByID(rawID)
	if !ok {
		return License{}, false
	}
	return License{Kind: LicenseKindSPDX, ID: info.ID, Name: info.Name, URL: info.URL}, true
}

// LicenseFromSpec 把常见的协议声明字符串转成 License：
//   - SPDX ID / 别名 → spdx（名称、URL 由内置清单补齐）；
//   - `UNLICENSED` / `none` / `all rights reserved` → all-rights-reserved；
//   - `unspecified` / 空串 → unspecified；
//   - `SEE LICENSE IN <file>` → custom + 文件引用；
//   - 其他文本 → custom（Name 保留原文，作者可再改）。
//
// 用于解析 package.json / 插件 manifest 等原生清单里的 license 字段；调用方仍需
// ValidateLicense 校验（例如 custom 必须有 file 或 text）。
func LicenseFromSpec(spec string) License {
	trimmed := strings.TrimSpace(spec)
	if trimmed == "" {
		return License{Kind: LicenseKindUnspecified}
	}
	key := normalizeIDKey(trimmed)
	switch key {
	case "unspecified", "unknown", "noassertion":
		return License{Kind: LicenseKindUnspecified}
	case "none":
		// npm 中 "none" 表示“无协议”，按保留所有权利处理。
		return License{Kind: LicenseKindAllRightsReserved}
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "unlicensed") ||
		strings.Contains(lower, "all rights reserved") ||
		lower == "all-rights-reserved" {
		return License{Kind: LicenseKindAllRightsReserved}
	}
	if file, ok := seeLicenseIn(trimmed); ok {
		return License{Kind: LicenseKindCustom, Name: "自定义协议（" + file + "）", File: file}
	}
	if id, ok := NormalizeID(trimmed); ok {
		if license, ok := NewSPDXLicense(id); ok {
			return license
		}
	}
	return License{Kind: LicenseKindCustom, Name: truncateRunes(trimmed, MaxLicenseNameRunes)}
}

// seeLicenseIn 解析 `SEE LICENSE IN <file>` / `SEE LICENCE IN <file>`。
func seeLicenseIn(spec string) (string, bool) {
	fields := strings.Fields(spec)
	if len(fields) < 4 {
		return "", false
	}
	if !strings.EqualFold(fields[0], "see") {
		return "", false
	}
	if !strings.EqualFold(fields[1], "license") && !strings.EqualFold(fields[1], "licence") {
		return "", false
	}
	if !strings.EqualFold(fields[2], "in") {
		return "", false
	}
	path := strings.TrimSpace(strings.Join(fields[3:], " "))
	path = strings.TrimSuffix(path, ".")
	if path == "" {
		return "", false
	}
	return path, true
}

// LicenseFromID 是 NormalizeID + NewSPDXLicense 的便捷组合。
func LicenseFromID(rawID string) (License, bool) { return NewSPDXLicense(rawID) }

// 指纹匹配常量。
const (
	shingleSize    = 4    // 4-gram 词元指纹
	matchHighMin   = 0.97 // 高置信度阈值（F1）
	matchMediumMin = 0.90 // 中置信度阈值；低于该值归为 custom
	matchAmbiguity = 0.02 // 前两名过近视为歧义
	maxCandidates  = 5    // 返回给调用方的候选数量
)

// LicenseCandidate 是一个协议匹配候选（含证据相似度）。
type LicenseCandidate struct {
	SPDXID     string  `json:"spdxId,omitempty"`
	Name       string  `json:"name,omitempty"`
	Similarity float64 `json:"similarity"`
	Confidence string  `json:"confidence,omitempty"`
	Kind       string  `json:"kind,omitempty"`
	File       string  `json:"file,omitempty"`
	Ambiguous  bool    `json:"ambiguous,omitempty"`
}

// Match 是归一化文本指纹匹配结果。
type Match struct {
	SPDXID     string             `json:"spdxId,omitempty"` // 唯一命中时非空
	Name       string             `json:"name,omitempty"`
	Similarity float64            `json:"similarity,omitempty"`
	Confidence string             `json:"confidence,omitempty"` // high/medium
	Ambiguous  bool               `json:"ambiguous,omitempty"`  // 前两名过近，不自动选
	Candidates []LicenseCandidate `json:"candidates,omitempty"` // 相似度降序前 5 名
}

type normalizedTemplate struct {
	info     LicenseInfo
	shingles map[uint64]struct{}
	count    int
}

var (
	templateOnce sync.Once
	templateList []normalizedTemplate
)

func loadTemplates() {
	templateOnce.Do(func() {
		for _, entry := range spdxCatalog {
			if !entry.info.HasText {
				continue
			}
			data, err := spdxTextFS.ReadFile(entry.textKey)
			if err != nil {
				continue
			}
			tokens := normalizeLicenseText(string(data))
			shingles := shingleSet(tokens)
			templateList = append(templateList, normalizedTemplate{
				info:     entry.info,
				shingles: shingles,
				count:    len(shingles),
			})
		}
	})
}

// normalizeLicenseText 把协议正文归一化为词元序列：
// 去掉 BOM、统一换行、删除版权声明行与 SPDX 元数据行、转小写、非字母数字折叠为空格。
// 原始协议文件保留在包内不变，归一化只用于指纹比较。
func normalizeLicenseText(text string) []string {
	text = strings.TrimPrefix(text, "\ufeff")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	var b strings.Builder
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || isCopyrightStatementLine(trimmed) || isSPDXMetadataLine(trimmed) {
			continue
		}
		for _, r := range strings.ToLower(trimmed) {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
				b.WriteRune(r)
			} else {
				b.WriteByte(' ')
			}
		}
		b.WriteByte(' ')
	}
	return strings.Fields(b.String())
}

var commentPrefixes = []string{"#", "//", "/*", "*", ";", "<!--", ">", "\""}

// isCopyrightStatementLine 判断整行是否是版权声明（如 `Copyright (c) 2020 X`、`© 2020 X`）。
// 只跳过以版权标记开头的行，保留正文中提及 “copyright holders” 的条款，避免破坏正文。
func isCopyrightStatementLine(line string) bool {
	s := strings.TrimSpace(line)
	for {
		trimmed := false
		for _, prefix := range commentPrefixes {
			if strings.HasPrefix(s, prefix) {
				s = strings.TrimSpace(strings.TrimPrefix(s, prefix))
				trimmed = true
				break
			}
		}
		if !trimmed {
			break
		}
	}
	lower := strings.ToLower(s)
	for _, prefix := range []string{"copyright", "©", "(c)", "版权所有"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

// isSPDXMetadataLine 判断 SPDX 头/工具元数据行，匹配时忽略，避免污染协议指纹。
func isSPDXMetadataLine(line string) bool {
	lower := strings.ToLower(strings.TrimSpace(line))
	return strings.HasPrefix(lower, "spdx-")
}

// shingleSet 把词元序列转成 4-gram 指纹集合（FNV-1a 哈希，避免长字符串内存开销）。
func shingleSet(tokens []string) map[uint64]struct{} {
	if len(tokens) < shingleSize {
		return map[uint64]struct{}{}
	}
	set := make(map[uint64]struct{}, len(tokens)-shingleSize+1)
	for i := 0; i+shingleSize <= len(tokens); i++ {
		var b strings.Builder
		for j := 0; j < shingleSize; j++ {
			if j > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(tokens[i+j])
		}
		set[fnv1a(b.String())] = struct{}{}
	}
	return set
}

func fnv1a(s string) uint64 {
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	var h uint64 = offset64
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= prime64
	}
	return h
}

// MatchText 对一段协议文件正文做归一化指纹匹配。
//
// 算法：4-gram 词元指纹的 F1（候选精确率与模板覆盖率的调和平均）。
// 归一化会去掉空白差异、大小写差异与版权声明行，所以替换了版权持有人的
// MIT/Apache 等标准协议仍可命中；抄改过多或自定义协议则不命中（返回空 Match，
// 由调用方归为 custom）。
func MatchText(text string) Match {
	tokens := normalizeLicenseText(text)
	if len(tokens) < 20 {
		return Match{}
	}
	candidateShingles := shingleSet(tokens)
	if len(candidateShingles) == 0 {
		return Match{}
	}
	loadTemplates()
	var candidates []LicenseCandidate
	for _, tmpl := range templateList {
		if tmpl.count == 0 {
			continue
		}
		intersection := 0
		for h := range candidateShingles {
			if _, ok := tmpl.shingles[h]; ok {
				intersection++
			}
		}
		precision := float64(intersection) / float64(len(candidateShingles))
		recall := float64(intersection) / float64(tmpl.count)
		score := 0.0
		if precision+recall > 0 {
			score = 2 * precision * recall / (precision + recall)
		}
		if score < matchMediumMin {
			continue
		}
		confidence := ConfidenceMedium
		if score >= matchHighMin {
			confidence = ConfidenceHigh
		}
		candidates = append(candidates, LicenseCandidate{
			SPDXID:     tmpl.info.ID,
			Name:       tmpl.info.Name,
			Similarity: roundScore(score),
			Confidence: confidence,
		})
	}
	if len(candidates) == 0 {
		return Match{}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Similarity != candidates[j].Similarity {
			return candidates[i].Similarity > candidates[j].Similarity
		}
		return candidates[i].SPDXID < candidates[j].SPDXID
	})
	if len(candidates) > maxCandidates {
		candidates = candidates[:maxCandidates]
	}
	match := Match{Candidates: candidates}
	best := candidates[0]
	if len(candidates) > 1 && best.Similarity-candidates[1].Similarity < matchAmbiguity {
		match.Ambiguous = true
		match.Confidence = ConfidenceMedium
		return match
	}
	match.SPDXID = best.SPDXID
	match.Name = best.Name
	match.Similarity = best.Similarity
	match.Confidence = best.Confidence
	return match
}

func roundScore(v float64) float64 {
	return float64(int(v*10000+0.5)) / 10000
}

// IsValidUTF8 判断文本是否是合法 UTF-8（协议正文/版权字段校验用）。
func IsValidUTF8(s string) bool { return utf8.ValidString(s) }
