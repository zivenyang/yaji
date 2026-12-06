package legaldoc_test

import (
	"strings"
	"testing"

	"yaji/internal/legaldoc"
)

func TestLicensesAndTexts(t *testing.T) {
	list := legaldoc.Licenses()
	if len(list) < 12 {
		t.Fatalf("内置协议至少 12 种，got %d", len(list))
	}
	wantIDs := []string{
		"MIT", "MIT-0", "Apache-2.0", "BSD-2-Clause", "BSD-3-Clause", "GPL-2.0", "GPL-3.0",
		"AGPL-3.0", "LGPL-2.1", "MPL-2.0", "ISC", "Unlicense", "CC-BY-4.0", "CC0-1.0",
	}
	ids := make(map[string]bool, len(list))
	for _, info := range list {
		ids[info.ID] = true
		if !info.HasText {
			t.Fatalf("%s 应内置离线全文", info.ID)
		}
		if info.Name == "" || !strings.HasPrefix(info.URL, "https://spdx.org/licenses/") {
			t.Fatalf("%s 清单项缺少名称/URL：%+v", info.ID, info)
		}
		text, ok := legaldoc.LicenseText(info.ID)
		if !ok || len(text) < 500 {
			t.Fatalf("%s 协议全文缺失或过短", info.ID)
		}
	}
	for _, id := range wantIDs {
		if !ids[id] {
			t.Fatalf("内置协议缺少 %s", id)
		}
	}
	if _, ok := legaldoc.LicenseText("not-a-license"); ok {
		t.Fatalf("未收录协议应返回 false")
	}
}

func TestNormalizeID(t *testing.T) {
	tests := []struct {
		raw  string
		want string
		ok   bool
	}{
		{"MIT", "MIT", true},
		{"mit", "MIT", true},
		{"MIT License", "MIT", true},
		{"MIT-0", "MIT-0", true},
		{"mit no attribution", "MIT-0", true},
		{"Apache 2.0", "Apache-2.0", true},
		{"apache-2.0", "Apache-2.0", true},
		{"GPL-2.0-only", "GPL-2.0", true},
		{"GPL-3.0-or-later", "GPL-3.0", true},
		{"AGPL-3.0", "AGPL-3.0", true},
		{"LGPL-2.1", "LGPL-2.1", true},
		{"mpl2", "MPL-2.0", true},
		{"CC BY 4.0", "CC-BY-4.0", true},
		{"cc0", "CC0-1.0", true},
		{"the unlicense", "Unlicense", true},
		{"BSD-3", "BSD-3-Clause", true},
		{"unknown-license", "", false},
		{"", "", false},
	}
	for _, tt := range tests {
		got, ok := legaldoc.NormalizeID(tt.raw)
		if ok != tt.ok || got != tt.want {
			t.Fatalf("NormalizeID(%q) = %q,%v want %q,%v", tt.raw, got, ok, tt.want, tt.ok)
		}
	}
}

func TestMatchTextBuiltinExact(t *testing.T) {
	for _, info := range legaldoc.Licenses() {
		text, ok := legaldoc.LicenseText(info.ID)
		if !ok {
			t.Fatalf("缺少 %s 全文", info.ID)
		}
		match := legaldoc.MatchText(text)
		if match.SPDXID != info.ID {
			t.Fatalf("%s 全文匹配到 %q（candidates=%v）", info.ID, match.SPDXID, match.Candidates)
		}
		if match.Confidence != legaldoc.ConfidenceHigh {
			t.Fatalf("%s 全文匹配置信度 = %q", info.ID, match.Confidence)
		}
		if match.Similarity < 0.99 {
			t.Fatalf("%s 全文相似度 = %v", info.ID, match.Similarity)
		}
	}
}

func TestMatchTextCopyrightReplaced(t *testing.T) {
	mit, _ := legaldoc.LicenseText("MIT")
	mit = strings.Replace(mit, "Copyright (c) <year> <copyright holders>", "Copyright (c) 2020-2026 林见", 1)
	match := legaldoc.MatchText(mit)
	if match.SPDXID != "MIT" || match.Confidence != legaldoc.ConfidenceHigh {
		t.Fatalf("替换版权行的 MIT 应命中：%+v", match)
	}

	apache, _ := legaldoc.LicenseText("Apache-2.0")
	apache = strings.Replace(apache, "Copyright [yyyy] [name of copyright owner]", "Copyright 2026 林见", 1)
	if match := legaldoc.MatchText(apache); match.SPDXID != "Apache-2.0" {
		t.Fatalf("替换版权行的 Apache 应命中：%+v", match)
	}

	// 大小写与空白差异不应影响匹配。
	mitUpper := strings.ToUpper(strings.ReplaceAll(mit, "\n", "\n\n"))
	if match := legaldoc.MatchText(mitUpper); match.SPDXID != "MIT" {
		t.Fatalf("大小写/空白归一失败：%+v", match)
	}
}

func TestMatchTextCustom(t *testing.T) {
	custom := `PROPRIETARY SOFTWARE LICENSE

Copyright (c) 2026 Yaji Corp. All rights reserved.

You may use this software only for internal evaluation. Redistribution, sublicensing,
reverse engineering, and commercial use are prohibited without prior written permission.
The software is provided as is without warranty of any kind.`
	if match := legaldoc.MatchText(custom); match.SPDXID != "" || match.Ambiguous {
		t.Fatalf("自定义协议不应冒充标准协议：%+v", match)
	}
	if match := legaldoc.MatchText("MIT"); match.SPDXID != "" {
		t.Fatalf("过短文本不应匹配")
	}
}

func TestLicenseFromSpec(t *testing.T) {
	tests := []struct {
		spec string
		kind string
		id   string
		file string
	}{
		{"MIT", legaldoc.LicenseKindSPDX, "MIT", ""},
		{"Apache 2.0", legaldoc.LicenseKindSPDX, "Apache-2.0", ""},
		{"", legaldoc.LicenseKindUnspecified, "", ""},
		{"UNLICENSED", legaldoc.LicenseKindAllRightsReserved, "", ""},
		{"all rights reserved", legaldoc.LicenseKindAllRightsReserved, "", ""},
		{"SEE LICENSE IN LICENSE.txt", legaldoc.LicenseKindCustom, "", "LICENSE.txt"},
		{"Proprietary internal license", legaldoc.LicenseKindCustom, "", ""},
	}
	for _, tt := range tests {
		got := legaldoc.LicenseFromSpec(tt.spec)
		if got.Kind != tt.kind || got.ID != tt.id || got.File != tt.file {
			t.Fatalf("LicenseFromSpec(%q) = %+v", tt.spec, got)
		}
	}
	if got := legaldoc.LicenseFromSpec("Proprietary internal license"); got.Name == "" {
		t.Fatalf("custom 声明应保留名称")
	}
}

func TestParseCopyrightLines(t *testing.T) {
	text := `Copyright (c) 2020-2026 林见
# Copyright 2021 Yaji Inc. All rights reserved.
© 2022 明镜
版权所有 © 2023 城市索引小组
Copyright 2024 by Lin Jian
Copyright <year> <copyright holders>
SPDX-FileCopyrightText: 2025 SPDX 作者
`
	got := legaldoc.ParseCopyrightLines(text)
	if len(got) != 5 {
		t.Fatalf("解析到 %d 条版权行，want 5：%+v", len(got), got)
	}
	checks := []struct {
		holder string
		years  string
		notice string
	}{
		{"林见", "2020-2026", "© 2020-2026 林见"},
		{"Yaji Inc.", "2021", "© 2021 Yaji Inc."},
		{"明镜", "2022", "© 2022 明镜"},
		{"城市索引小组", "2023", "© 2023 城市索引小组"},
		{"Lin Jian", "2024", "© 2024 Lin Jian"},
	}
	for i, want := range checks {
		if got[i].Holder != want.holder || got[i].Years != want.years || got[i].Notice != want.notice {
			t.Fatalf("第 %d 条 = %+v, want %+v", i, got[i], want)
		}
	}
}

func TestExtractSPDXHeaders(t *testing.T) {
	files := []legaldoc.File{
		{Path: "main.go", Content: []byte("// SPDX-License-Identifier: MIT\n// SPDX-FileCopyrightText: 2020-2026 林见\npackage main\n")},
		{Path: "README.md", Content: []byte("<!-- SPDX-License-Identifier: Apache-2.0 -->\n")},
		{Path: "binary.bin", Content: []byte{0x00, 0x01, 0x02}},
	}
	got := legaldoc.ExtractSPDXHeaders(files)
	if strings.Join(got.LicenseIDs, ",") != "Apache-2.0,MIT" {
		t.Fatalf("LicenseIDs = %v", got.LicenseIDs)
	}
	if len(got.CopyrightTexts) != 1 || got.CopyrightTexts[0] != "2020-2026 林见" {
		t.Fatalf("CopyrightTexts = %v", got.CopyrightTexts)
	}
	if len(got.Files) != 2 {
		t.Fatalf("Files = %v", got.Files)
	}

	expr := legaldoc.ExtractSPDXHeaders([]legaldoc.File{
		{Path: "a.txt", Content: []byte("SPDX-License-Identifier: MIT OR Apache-2.0\n")},
	})
	if len(expr.Expressions) != 1 || len(expr.LicenseIDs) != 0 {
		t.Fatalf("复杂表达式不应自动选择：%+v", expr)
	}
}

func TestDetectLicenseFromFile(t *testing.T) {
	mit, _ := legaldoc.LicenseText("MIT")
	mit = strings.Replace(mit, "Copyright (c) <year> <copyright holders>", "Copyright (c) 2020-2026 林见", 1)
	det := legaldoc.Detect(legaldoc.Input{Files: []legaldoc.File{
		{Path: "LICENSE", Content: []byte(mit)},
		{Path: "README.md", Content: []byte("# 周报\n")},
	}})
	if det.License.Suggested.Kind != legaldoc.LicenseKindSPDX || det.License.Suggested.ID != "MIT" {
		t.Fatalf("LICENSE 应识别为 MIT：%+v", det.License)
	}
	if det.License.Source != legaldoc.DetectSourceLicenseFile {
		t.Fatalf("Source = %q", det.License.Source)
	}
	if det.License.SuggestedSource != legaldoc.LicenseSourceDetected {
		t.Fatalf("SuggestedSource = %q", det.License.SuggestedSource)
	}
	if det.License.Conflict {
		t.Fatalf("单一 LICENSE 不应冲突：%+v", det.License)
	}
	if det.License.SPDXID != "MIT" {
		t.Fatalf("SPDXID = %q", det.License.SPDXID)
	}
	if det.Copyright.Suggested.Holder != "林见" || det.Copyright.Suggested.Years != "2020-2026" {
		t.Fatalf("版权应从 LICENSE 提取：%+v", det.Copyright)
	}
	if det.Copyright.Suggested.Notice != "© 2020-2026 林见" {
		t.Fatalf("Notice = %q", det.Copyright.Suggested.Notice)
	}
	if !contains(det.Copyright.Suggested.Files, "LICENSE") {
		t.Fatalf("版权证据文件应包含 LICENSE：%v", det.Copyright.Suggested.Files)
	}
}

func TestDetectLicenseFromManifestAndConflict(t *testing.T) {
	// 清单声明 MIT，包内 LICENSE 是 Apache-2.0 → 冲突，按清单预填但需确认。
	apache, _ := legaldoc.LicenseText("Apache-2.0")
	det := legaldoc.Detect(legaldoc.Input{
		Files: []legaldoc.File{{Path: "LICENSE", Content: []byte(apache)}},
		Manifest: &legaldoc.Declaration{
			Source:  "yaji-package.json",
			License: legaldoc.License{Kind: legaldoc.LicenseKindSPDX, ID: "MIT"},
		},
	})
	if det.License.Suggested.ID != "MIT" || det.License.Source != legaldoc.DetectSourceYajiManifest {
		t.Fatalf("清单声明应优先作为建议：%+v", det.License)
	}
	if !det.License.Conflict {
		t.Fatalf("MIT 清单 + Apache LICENSE 应判定冲突")
	}
	if !det.NeedsConfirmation {
		t.Fatalf("冲突时必须要求作者确认")
	}
	if !contains(det.License.Evidence, "LICENSE") {
		t.Fatalf("冲突证据应包含 LICENSE：%v", det.License.Evidence)
	}
	if len(det.Warnings) == 0 {
		t.Fatalf("冲突应给出警告")
	}

	// 清单声明与文件一致 → 不冲突。
	mit, _ := legaldoc.LicenseText("MIT")
	det = legaldoc.Detect(legaldoc.Input{
		Files: []legaldoc.File{{Path: "LICENSE", Content: []byte(mit)}},
		Manifest: &legaldoc.Declaration{
			Source:  "yaji-package.json",
			License: legaldoc.License{Kind: legaldoc.LicenseKindSPDX, ID: "MIT"},
		},
	})
	if det.License.Conflict || det.NeedsConfirmation {
		t.Fatalf("清单 MIT + LICENSE MIT 不应冲突：%+v", det)
	}
	if det.License.Source != legaldoc.DetectSourceYajiManifest {
		t.Fatalf("Source = %q", det.License.Source)
	}
}

func TestDetectLicenseCustom(t *testing.T) {
	det := legaldoc.Detect(legaldoc.Input{Files: []legaldoc.File{
		{Path: "LICENSE", Content: []byte("PROPRIETARY LICENSE\n\nNo redistribution without permission.\n")},
	}})
	if det.License.Suggested.Kind != legaldoc.LicenseKindCustom {
		t.Fatalf("无法匹配 SPDX 的 LICENSE 应归为 custom：%+v", det.License)
	}
	if det.License.Suggested.Name != "PROPRIETARY LICENSE" {
		t.Fatalf("custom 名称应取首行：%q", det.License.Suggested.Name)
	}
	if det.License.Suggested.File != "LICENSE" {
		t.Fatalf("custom 应保留 file 引用：%q", det.License.Suggested.File)
	}
	if det.License.SPDXID != "" {
		t.Fatalf("custom 不应带 SPDX ID")
	}
}

func TestDetectLicenseConflictingFiles(t *testing.T) {
	mit, _ := legaldoc.LicenseText("MIT")
	apache, _ := legaldoc.LicenseText("Apache-2.0")
	det := legaldoc.Detect(legaldoc.Input{Files: []legaldoc.File{
		{Path: "LICENSE", Content: []byte(mit)},
		{Path: "COPYING", Content: []byte(apache)},
	}})
	if !det.License.Conflict || !det.NeedsConfirmation {
		t.Fatalf("多个不一致协议文件应冲突：%+v", det.License)
	}
	if len(det.License.Candidates) < 2 {
		t.Fatalf("应并列展示候选：%+v", det.License.Candidates)
	}
}

func TestDetectSPDXHeaderOnly(t *testing.T) {
	det := legaldoc.Detect(legaldoc.Input{Files: []legaldoc.File{
		{Path: "main.go", Content: []byte("// SPDX-License-Identifier: MIT\npackage main\n")},
	}})
	if det.License.Suggested.ID != "MIT" || det.License.Source != legaldoc.DetectSourceSPDXHeader {
		t.Fatalf("SPDX 头应作为来源：%+v", det.License)
	}
	if det.License.Confidence != legaldoc.ConfidenceMedium {
		t.Fatalf("SPDX 头置信度应为 medium，got %q", det.License.Confidence)
	}

	conflict := legaldoc.Detect(legaldoc.Input{Files: []legaldoc.File{
		{Path: "a.txt", Content: []byte("SPDX-License-Identifier: MIT\n")},
		{Path: "b.txt", Content: []byte("SPDX-License-Identifier: Apache-2.0\n")},
	}})
	if !conflict.License.Conflict || !conflict.NeedsConfirmation {
		t.Fatalf("多个 SPDX 头不一致应冲突：%+v", conflict.License)
	}
}

func TestDetectNoLicense(t *testing.T) {
	det := legaldoc.Detect(legaldoc.Input{Files: []legaldoc.File{{Path: "README.md", Content: []byte("# hi\n")}}})
	if det.License.Suggested.Kind != legaldoc.LicenseKindUnspecified {
		t.Fatalf("无发现应默认 unspecified：%+v", det.License.Suggested)
	}
	if det.License.Source != legaldoc.DetectSourceNone || det.License.SuggestedSource != legaldoc.LicenseSourceDefault {
		t.Fatalf("Source/SuggestedSource = %q/%q", det.License.Source, det.License.SuggestedSource)
	}
	if !det.NeedsConfirmation {
		t.Fatalf("未声明协议发布前需确认")
	}
	if det.License.Conflict {
		t.Fatalf("无发现不应判定冲突")
	}
}

func TestDetectNativeManifest(t *testing.T) {
	mit, _ := legaldoc.LicenseText("MIT")
	det := legaldoc.Detect(legaldoc.Input{
		Files: []legaldoc.File{{Path: "LICENSE", Content: []byte(mit)}},
		Native: []legaldoc.Declaration{{
			Source:  "package.json",
			License: legaldoc.License{Kind: legaldoc.LicenseKindSPDX, ID: "MIT"},
		}},
	})
	if det.License.Source != legaldoc.DetectSourceNativeManifest {
		t.Fatalf("Source = %q", det.License.Source)
	}
	if det.License.SuggestedSource != legaldoc.LicenseSourceManifest {
		t.Fatalf("SuggestedSource = %q", det.License.SuggestedSource)
	}
	if det.License.Conflict {
		t.Fatalf("原生清单与 LICENSE 一致不应冲突")
	}
}

func TestDetectCopyrightFromNotice(t *testing.T) {
	det := legaldoc.Detect(legaldoc.Input{Files: []legaldoc.File{
		{Path: "NOTICE", Content: []byte("City Index\nCopyright (c) 2020-2026 林见\nAll rights reserved.\n")},
	}})
	if det.Copyright.Source != legaldoc.DetectSourceNoticeFile {
		t.Fatalf("Source = %q", det.Copyright.Source)
	}
	if det.Copyright.Suggested.Holder != "林见" {
		t.Fatalf("Holder = %q", det.Copyright.Suggested.Holder)
	}
	if len(det.Copyright.Notices) != 1 {
		t.Fatalf("Notices = %v", det.Copyright.Notices)
	}
}

func TestDetectCopyrightMultipleHolders(t *testing.T) {
	det := legaldoc.Detect(legaldoc.Input{Files: []legaldoc.File{
		{Path: "COPYRIGHT", Content: []byte("Copyright 2020 林见\nCopyright 2021 明镜\n")},
	}})
	if len(det.Copyright.Candidates) != 2 {
		t.Fatalf("两个持有人应全部展示：%+v", det.Copyright.Candidates)
	}
	if !det.NeedsConfirmation {
		t.Fatalf("多个持有人应要求作者选择或合并")
	}
}

func TestDetectWrapperDir(t *testing.T) {
	mit, _ := legaldoc.LicenseText("MIT")
	det := legaldoc.Detect(legaldoc.Input{Files: []legaldoc.File{
		{Path: "repo/LICENSE", Content: []byte(mit)},
		{Path: "repo/README.md", Content: []byte("# hi\n")},
	}})
	if det.License.Source != legaldoc.DetectSourceLicenseFile {
		t.Fatalf("包裹目录下的 LICENSE 应识别：%+v", det.License)
	}
	if nested := legaldoc.NestedLicenseFiles([]legaldoc.File{
		{Path: "repo/LICENSE", Content: []byte(mit)},
		{Path: "repo/README.md", Content: []byte("# hi\n")},
	}); len(nested) != 0 {
		t.Fatalf("包裹目录不应被视为嵌套：%v", nested)
	}
	if nested := legaldoc.NestedLicenseFiles([]legaldoc.File{
		{Path: "README.md", Content: []byte("# hi\n")},
		{Path: "docs/LICENSE", Content: []byte(mit)},
	}); len(nested) != 1 || nested[0] != "docs/LICENSE" {
		t.Fatalf("嵌套 LICENSE 应被发现：%v", nested)
	}
}

func TestValidateDefaults(t *testing.T) {
	valid := legaldoc.LegalDefaults{
		License: legaldoc.License{Kind: legaldoc.LicenseKindSPDX, ID: "MIT"},
		Copyright: legaldoc.Copyright{
			Holder: "林见", Years: "2020-2026", Notice: "© 2020-2026 林见", Files: []string{"LICENSE"},
		},
	}
	normalized, err := legaldoc.NormalizeDefaults(valid)
	if err != nil {
		t.Fatalf("NormalizeDefaults error: %v", err)
	}
	if normalized.License.Name != "MIT License" || normalized.License.URL == "" {
		t.Fatalf("SPDX 名称/URL 应自动补齐：%+v", normalized.License)
	}
	if err := legaldoc.ValidateDefaults(normalized); err != nil {
		t.Fatalf("合法 legalDefaults 校验失败：%v", err)
	}

	tests := []struct {
		name  string
		apply func(*legaldoc.LegalDefaults)
	}{
		{"缺少kind", func(d *legaldoc.LegalDefaults) { d.License = legaldoc.License{} }},
		{"未知kind", func(d *legaldoc.LegalDefaults) { d.License.Kind = "public-domain" }},
		{"未知SPDX", func(d *legaldoc.LegalDefaults) {
			d.License = legaldoc.License{Kind: legaldoc.LicenseKindSPDX, ID: "MIT-X"}
		}},
		{"custom缺name", func(d *legaldoc.LegalDefaults) {
			d.License = legaldoc.License{Kind: legaldoc.LicenseKindCustom, File: "LICENSE"}
		}},
		{"custom缺文件与正文", func(d *legaldoc.LegalDefaults) {
			d.License = legaldoc.License{Kind: legaldoc.LicenseKindCustom, Name: "自定义"}
		}},
		{"custom正文超长", func(d *legaldoc.LegalDefaults) {
			d.License = legaldoc.License{Kind: legaldoc.LicenseKindCustom, Name: "自定义", Text: strings.Repeat("a", legaldoc.MaxLicenseTextBytes+1)}
		}},
		{"ARR带ID", func(d *legaldoc.LegalDefaults) {
			d.License = legaldoc.License{Kind: legaldoc.LicenseKindAllRightsReserved, ID: "MIT"}
		}},
		{"SPDX带正文", func(d *legaldoc.LegalDefaults) {
			d.License = legaldoc.License{Kind: legaldoc.LicenseKindSPDX, ID: "MIT", Text: "x"}
		}},
		{"持有人超长", func(d *legaldoc.LegalDefaults) { d.Copyright.Holder = strings.Repeat("林", legaldoc.MaxHolderRunes+1) }},
		{"年份超长", func(d *legaldoc.LegalDefaults) { d.Copyright.Years = strings.Repeat("2", legaldoc.MaxYearsRunes+1) }},
		{"通知超长", func(d *legaldoc.LegalDefaults) { d.Copyright.Notice = strings.Repeat("©", legaldoc.MaxNoticeRunes+1) }},
		{"重复证据文件", func(d *legaldoc.LegalDefaults) { d.Copyright.Files = []string{"LICENSE", "LICENSE"} }},
		{"绝对路径", func(d *legaldoc.LegalDefaults) { d.Copyright.Files = []string{"/etc/passwd"} }},
		{"跳出路径", func(d *legaldoc.LegalDefaults) { d.Copyright.Files = []string{"../LICENSE"} }},
		{"未规范化路径", func(d *legaldoc.LegalDefaults) { d.Copyright.Files = []string{"docs/../LICENSE"} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := valid
			d.License = legaldoc.License{Kind: legaldoc.LicenseKindSPDX, ID: "MIT"}
			tt.apply(&d)
			if err := legaldoc.ValidateDefaults(d); err == nil {
				t.Fatalf("应校验失败")
			}
		})
	}

	custom := legaldoc.LegalDefaults{
		License: legaldoc.License{Kind: legaldoc.LicenseKindCustom, Name: "内部协议", Text: "仅限内部使用"},
	}
	if err := legaldoc.ValidateDefaults(custom); err != nil {
		t.Fatalf("合法 custom legalDefaults 校验失败：%v", err)
	}
}

func TestParseDefaultsJSON(t *testing.T) {
	raw := []byte(`{"license":{"kind":"spdx","id":"mit"},"copyright":{"holder":"林见","years":"2026","notice":"© 2026 林见"}}`)
	d, err := legaldoc.ParseDefaults(raw)
	if err != nil {
		t.Fatalf("ParseDefaults error: %v", err)
	}
	if d.License.ID != "MIT" || d.License.Name != "MIT License" {
		t.Fatalf("SPDX ID 应归一：%+v", d.License)
	}

	badCases := []struct {
		name string
		raw  string
	}{
		{"未知字段", `{"license":{"kind":"unspecified"},"extra":true}`},
		{"非法JSON", `{`},
		{"空JSON", `{}`},
		{"类型错误", `{"license":{"kind":123}}`},
		{"超长JSON", `{"license":{"kind":"unspecified"},"copyright":{"holder":"` + strings.Repeat("林", legaldoc.MaxDefaultsJSONBytes) + `"}}`},
	}
	for _, tt := range badCases {
		if _, err := legaldoc.ParseDefaults([]byte(tt.raw)); err == nil {
			t.Fatalf("%s 应解析失败", tt.name)
		}
	}
}

func TestDefault(t *testing.T) {
	d := legaldoc.Default("林见", 2026)
	if d.License.Kind != legaldoc.LicenseKindUnspecified {
		t.Fatalf("默认协议应为 unspecified：%+v", d.License)
	}
	if d.Copyright.Holder != "林见" || d.Copyright.Years != "2026" || d.Copyright.Notice != "© 2026 林见" {
		t.Fatalf("默认版权错误：%+v", d.Copyright)
	}
	if err := legaldoc.ValidateDefaults(d); err != nil {
		t.Fatalf("默认值应通过校验：%v", err)
	}
	if empty := legaldoc.Default("  ", 2026); empty.Copyright.Holder != "未署名" {
		t.Fatalf("空显示名应兜底：%+v", empty.Copyright)
	}
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
