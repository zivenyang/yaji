package versionpipe_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"yaji/internal/artifacts"
	"yaji/internal/dist"
	"yaji/internal/legaldoc"
	"yaji/internal/model"
	"yaji/internal/typedetect"
	"yaji/internal/versionpipe"
)

// ---------- 夹具 ----------

func file(p string, data []byte) versionpipe.File {
	return versionpipe.File{Path: p, Data: data}
}

func md(p, text string) versionpipe.File { return file(p, []byte(text)) }

func workCtx(kind, subtype *string) versionpipe.WorkContext {
	return versionpipe.WorkContext{
		OwnerUsername: "linjian", Slug: "weekly-notes",
		Kind: kind, DocSubtype: subtype, KindSource: "auto", KindConfidence: "high",
	}
}

func strptr(s string) *string { return &s }

func mitLicense() []byte {
	text, _ := legaldoc.LicenseText("MIT")
	text = strings.Replace(text, "Copyright (c) <year> <copyright holders>", "Copyright (c) 2020-2026 林见", 1)
	return []byte(text)
}

func apacheLicense() []byte {
	text, _ := legaldoc.LicenseText("Apache-2.0")
	return []byte(text)
}

func manifestJSON(kind, version, name string, extra string) []byte {
	if name == "" {
		name = "@linjian/weekly-notes"
	}
	body := `{"name":"` + name + `","version":"` + version + `","kind":"` + kind + `"` + extra + `}`
	return []byte(body)
}

func baseInput(files []versionpipe.File) versionpipe.Input {
	return versionpipe.Input{Files: files, Work: workCtx(nil, nil), Semver: "1.2.0"}
}

// ---------- 类型识别 ----------

func TestPrepareDocCollectionWithoutMainDocument(t *testing.T) {
	prep, err := versionpipe.Prepare(baseInput([]versionpipe.File{
		md("a.md", "# A"), md("docs/b.md", "# B"), file("img/cover.png", []byte("png")),
	}))
	if err != nil {
		t.Fatalf("Prepare error: %v", err)
	}
	if prep.Kind != "doc" || prep.DocSubtype != "collection" {
		t.Fatalf("kind/docSubtype = %s/%s, want doc/collection", prep.Kind, prep.DocSubtype)
	}
	if prep.Entry != "" {
		t.Fatalf("无主文档 collection 的 Entry 应为空，got %q", prep.Entry)
	}
	if prep.KindSource != "auto" || prep.KindStatus != "resolved" {
		t.Fatalf("kindSource/status = %s/%s", prep.KindSource, prep.KindStatus)
	}
	if prep.DistSHA256 == "" || prep.ManifestSHA256 == "" || prep.DistSize == 0 || prep.DistFormat != "tgz-v1" {
		t.Fatalf("dist 结果缺失：%+v", prep)
	}
}

func TestPrepareSiteRootIndex(t *testing.T) {
	prep, err := versionpipe.Prepare(baseInput([]versionpipe.File{
		md("index.html", "<html></html>"), md("style.css", "body{}"),
	}))
	if err != nil {
		t.Fatalf("Prepare error: %v", err)
	}
	if prep.Kind != "site" || prep.Entry != "index.html" {
		t.Fatalf("site 识别错误：kind=%s entry=%s", prep.Kind, prep.Entry)
	}
}

func TestPrepareBundleMixed(t *testing.T) {
	prep, err := versionpipe.Prepare(baseInput([]versionpipe.File{
		file("app.bin", []byte{0, 1, 2}), file("data.db", []byte{3, 4}),
	}))
	if err != nil {
		t.Fatalf("Prepare error: %v", err)
	}
	if prep.Kind != "bundle" || prep.KindConfidence != "low" || prep.Entry != "" {
		t.Fatalf("bundle 识别错误：%+v", prep)
	}
}

func TestPrepareKindPendingAmbiguous(t *testing.T) {
	_, err := versionpipe.Prepare(baseInput([]versionpipe.File{
		md("a/SKILL.md", "# A"), md("b/SKILL.md", "# B"),
	}))
	if versionpipe.CodeOf(err) != versionpipe.CodeKindPending {
		t.Fatalf("类型歧义应 kind_pending，got %v", err)
	}
	var ve *versionpipe.Error
	if !errors.As(err, &ve) {
		t.Fatalf("应为 *versionpipe.Error：%v", err)
	}
	candidates, ok := ve.Details["candidates"].([]typedetect.Candidate)
	if !ok || len(candidates) != 2 {
		t.Fatalf("kind_pending 应带 2 个 candidates：%+v", ve.Details)
	}
}

func TestPrepareKindMismatch(t *testing.T) {
	kind := "site"
	in := baseInput([]versionpipe.File{md("SKILL.md", "# skill")})
	in.Work = workCtx(&kind, nil)
	_, err := versionpipe.Prepare(in)
	if versionpipe.CodeOf(err) != versionpipe.CodeKindMismatch {
		t.Fatalf("既有 site + SKILL.md 应 kind_mismatch，got %v", err)
	}
	var ve *versionpipe.Error
	if !errors.As(err, &ve) {
		t.Fatalf("应为 *versionpipe.Error")
	}
	detected, _ := ve.Details["detected"].(map[string]any)
	if detected["kind"] != "skill" {
		t.Fatalf("details.detected.kind = %v, want skill", detected["kind"])
	}

	// confirmKind 后采用检测类型。
	in.ConfirmKind = true
	prep, err := versionpipe.Prepare(in)
	if err != nil {
		t.Fatalf("confirmKind 后应成功：%v", err)
	}
	if prep.Kind != "skill" || prep.KindSource != "auto" {
		t.Fatalf("confirmKind 结果 = %s/%s", prep.Kind, prep.KindSource)
	}
}

func TestPrepareManifestKindMismatch(t *testing.T) {
	kind := "site"
	in := baseInput([]versionpipe.File{md("guide.md", "# guide")})
	in.Work = workCtx(&kind, nil)
	in.YajiManifest = manifestJSON("doc", "1.2.0", "", "")
	if _, err := versionpipe.Prepare(in); versionpipe.CodeOf(err) != versionpipe.CodeKindMismatch {
		t.Fatalf("清单 doc 与作品 site 冲突应 kind_mismatch，got %v", err)
	}
	in.ConfirmKind = true
	prep, err := versionpipe.Prepare(in)
	if err != nil {
		t.Fatalf("confirmKind 后应成功：%v", err)
	}
	if prep.Kind != "doc" || prep.KindSource != "manifest" {
		t.Fatalf("confirmKind 清单结果 = %s/%s", prep.Kind, prep.KindSource)
	}
}

func TestPrepareResolvedDocSubtype(t *testing.T) {
	kind := "doc"
	prep, err := versionpipe.Prepare(versionpipe.Input{
		Files: []versionpipe.File{md("README.md", "# readme"), md("a.md", "# a")},
		Work:  workCtx(&kind, nil), Semver: "1.2.0",
	})
	if err != nil {
		t.Fatalf("Prepare error: %v", err)
	}
	if prep.Kind != "doc" || prep.DocSubtype != "collection" || prep.Entry != "README.md" {
		t.Fatalf("既有 doc 应补全 subtype/entry：%+v", prep)
	}
}

// ---------- 协议/版权 ----------

func TestPrepareMITAutoDiscovery(t *testing.T) {
	prep, err := versionpipe.Prepare(baseInput([]versionpipe.File{
		md("README.md", "# 周报"), file("LICENSE", mitLicense()),
	}))
	if err != nil {
		t.Fatalf("Prepare error: %v", err)
	}
	if prep.License.Kind != "spdx" || prep.License.ID != "MIT" {
		t.Fatalf("应自动发现 MIT：%+v", prep.License)
	}
	if prep.LicenseSource != "detected" {
		t.Fatalf("licenseSource = %q, want detected", prep.LicenseSource)
	}
	if prep.LicenseConflict || prep.NeedsConfirmation {
		t.Fatalf("高置信 MIT 不应冲突/需确认：conflict=%v needs=%v", prep.LicenseConflict, prep.NeedsConfirmation)
	}
	if prep.Copyright.Holder != "林见" || prep.Copyright.Years != "2020-2026" {
		t.Fatalf("版权发现错误：%+v", prep.Copyright)
	}
	if len(prep.LicenseJSON) == 0 || len(prep.CopyrightJSON) == 0 || len(prep.LegalDetection) == 0 {
		t.Fatalf("法务 JSON 输出缺失")
	}
	var det legaldoc.Detection
	if err := json.Unmarshal(prep.LegalDetection, &det); err != nil || det.License.Source != "license_file" {
		t.Fatalf("legalDetection 形状不合法：%v %s", err, prep.LegalDetection)
	}
}

func TestPrepareNativeManifestLicense(t *testing.T) {
	prep, err := versionpipe.Prepare(baseInput([]versionpipe.File{
		md("README.md", "# x"),
		file("package.json", []byte(`{"license":"MIT","author":"林见"}`)),
	}))
	if err != nil {
		t.Fatalf("Prepare error: %v", err)
	}
	if prep.License.ID != "MIT" || prep.LicenseSource != "manifest" {
		t.Fatalf("原生清单 license 应作为 manifest 来源：%+v/%s", prep.License, prep.LicenseSource)
	}
}

func TestPrepareManifestLicenseConflictNeedsConfirmation(t *testing.T) {
	in := baseInput([]versionpipe.File{md("README.md", "# x"), file("LICENSE", apacheLicense())})
	in.YajiManifest = manifestJSON("doc", "1.2.0", "", `,"license":{"kind":"spdx","id":"MIT"}`)
	prep, err := versionpipe.Prepare(in)
	if err != nil {
		t.Fatalf("Prepare error: %v", err)
	}
	if prep.License.ID != "MIT" || prep.LicenseSource != "manifest" {
		t.Fatalf("清单声明应优先作为建议：%+v/%s", prep.License, prep.LicenseSource)
	}
	if !prep.LicenseConflict || !prep.NeedsConfirmation {
		t.Fatalf("MIT 清单 + Apache LICENSE 应冲突且待确认：conflict=%v needs=%v",
			prep.LicenseConflict, prep.NeedsConfirmation)
	}

	// 作者显式选择 MIT（手动选择为最终结果）→ licenseSource=user，已确认；冲突证据保留。
	mit := legaldoc.License{Kind: legaldoc.LicenseKindSPDX, ID: "MIT"}
	in.License = &mit
	prep, err = versionpipe.Prepare(in)
	if err != nil {
		t.Fatalf("显式选择后应成功：%v", err)
	}
	if prep.LicenseSource != "user" || prep.License.ID != "MIT" {
		t.Fatalf("显式选择结果 = %+v/%s", prep.License, prep.LicenseSource)
	}
	if !prep.LicenseConflict {
		t.Fatalf("显式选择与包内文件不一致时应保留 licenseConflict=true（证据）")
	}
	if prep.NeedsConfirmation {
		t.Fatalf("作者显式选择后不应再要求确认")
	}

	// ConfirmLegal 确认检测建议（不显式选择）也可放行。
	in.License = nil
	in.ConfirmLegal = true
	prep, err = versionpipe.Prepare(in)
	if err != nil {
		t.Fatalf("ConfirmLegal 后应成功：%v", err)
	}
	if prep.NeedsConfirmation {
		t.Fatalf("ConfirmLegal 后不应再要求确认")
	}
}

func TestPrepareCustomLicense(t *testing.T) {
	prep, err := versionpipe.Prepare(baseInput([]versionpipe.File{
		md("README.md", "# x"),
		file("LICENSE", []byte("PROPRIETARY LICENSE\n\nNo redistribution without permission.\n")),
	}))
	if err != nil {
		t.Fatalf("Prepare error: %v", err)
	}
	if prep.License.Kind != "custom" {
		t.Fatalf("无法匹配 SPDX 的协议应 custom：%+v", prep.License)
	}
	if prep.License.ID != "" || prep.License.Name == "MIT License" {
		t.Fatalf("自定义协议不得冒充标准协议：%+v", prep.License)
	}
	if !prep.NeedsConfirmation {
		t.Fatalf("custom/低置信应要求确认")
	}
}

func TestPrepareLegalDefaultsFallback(t *testing.T) {
	in := baseInput([]versionpipe.File{md("README.md", "# x")})
	in.LegalDefaults = &legaldoc.LegalDefaults{
		License:   legaldoc.License{Kind: legaldoc.LicenseKindSPDX, ID: "MIT"},
		Copyright: legaldoc.Copyright{Holder: "林见", Years: "2026", Notice: "© 2026 林见"},
	}
	prep, err := versionpipe.Prepare(in)
	if err != nil {
		t.Fatalf("Prepare error: %v", err)
	}
	if prep.License.ID != "MIT" || prep.LicenseSource != "default" {
		t.Fatalf("legalDefaults 预填 = %+v/%s", prep.License, prep.LicenseSource)
	}
	if prep.Copyright.Holder != "林见" {
		t.Fatalf("legalDefaults 版权预填错误：%+v", prep.Copyright)
	}
	if !prep.NeedsConfirmation {
		t.Fatalf("legalDefaults 预填发布前仍需确认")
	}
	in.ConfirmLegal = true
	prep, err = versionpipe.Prepare(in)
	if err != nil || prep.NeedsConfirmation {
		t.Fatalf("ConfirmLegal 后应放行：%v needs=%v", err, prep.NeedsConfirmation)
	}
}

// ---------- 预发布 / 入口 / 错误 ----------

func TestPreparePrereleaseDerivation(t *testing.T) {
	in := baseInput([]versionpipe.File{md("README.md", "# x")})
	in.Semver = "v1.3.0-rc.1"
	prep, err := versionpipe.Prepare(in)
	if err != nil {
		t.Fatalf("Prepare error: %v", err)
	}
	if !prep.Prerelease || prep.Semver != "1.3.0-rc.1" {
		t.Fatalf("预发布推导错误：%+v", prep)
	}
	explicit := false
	in.Prerelease = &explicit
	prep, err = versionpipe.Prepare(in)
	if err != nil || prep.Prerelease {
		t.Fatalf("显式 prerelease=false 应覆盖：%v %+v", err, prep)
	}
	in.Semver = "1.2"
	if _, err := versionpipe.Prepare(in); versionpipe.CodeOf(err) != versionpipe.CodeInvalidVersion {
		t.Fatalf("非法版本应 invalid_version，got %v", err)
	}
}

func TestPrepareInvalidPreviewEntry(t *testing.T) {
	in := baseInput([]versionpipe.File{md("README.md", "# x")})
	in.PreviewEntry = "missing.md"
	if _, err := versionpipe.Prepare(in); versionpipe.CodeOf(err) != versionpipe.CodeInvalid {
		t.Fatalf("不存在的 previewEntry 应 invalid，got %v", err)
	}
	in.PreviewEntry = "README.md"
	prep, err := versionpipe.Prepare(in)
	if err != nil || prep.Entry != "README.md" {
		t.Fatalf("合法 previewEntry 应生效：%v %+v", err, prep)
	}
}

func TestPrepareBundleIgnoresEntry(t *testing.T) {
	in := baseInput([]versionpipe.File{file("app.bin", []byte{1}), file("data.db", []byte{2})})
	in.PreviewEntry = "app.bin"
	prep, err := versionpipe.Prepare(in)
	if err != nil {
		t.Fatalf("Prepare error: %v", err)
	}
	if prep.Entry != "" {
		t.Fatalf("bundle 不应有预览入口，got %q", prep.Entry)
	}
	found := false
	for _, w := range prep.Warnings {
		if strings.Contains(w, "bundle") && strings.Contains(w, "忽略") {
			found = true
		}
	}
	if !found {
		t.Fatalf("应提示忽略 entry：%v", prep.Warnings)
	}
}

func TestPrepareInvalidManifest(t *testing.T) {
	cases := []struct {
		name string
		raw  []byte
		code string
	}{
		{"名称不匹配", manifestJSON("doc", "1.2.0", "@linjian/other", ""), versionpipe.CodeInvalid},
		{"版本不匹配", manifestJSON("doc", "9.9.9", "", ""), versionpipe.CodeInvalidVersion},
		{"非法 SPDX", manifestJSON("doc", "1.2.0", "", `,"license":{"kind":"spdx","id":"MIT-X"}`), versionpipe.CodeInvalidLicense},
		{"非法 JSON", []byte("{"), versionpipe.CodeInvalid},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			in := baseInput([]versionpipe.File{md("README.md", "# x")})
			in.YajiManifest = tt.raw
			if _, err := versionpipe.Prepare(in); versionpipe.CodeOf(err) != tt.code {
				t.Fatalf("错误码 = %q, want %q（err=%v）", versionpipe.CodeOf(err), tt.code, err)
			}
		})
	}
}

func TestPrepareEmptyFiles(t *testing.T) {
	if _, err := versionpipe.Prepare(baseInput(nil)); versionpipe.CodeOf(err) != versionpipe.CodeEmptyArtifact {
		t.Fatalf("空文件应 empty_artifact，got %v", err)
	}
}

// ---------- 分发确定性 ----------

func TestPrepareDeterministic(t *testing.T) {
	filesA := []versionpipe.File{
		md("README.md", "# x"), md("docs/a.md", "# a"), file("LICENSE", mitLicense()),
	}
	filesB := []versionpipe.File{filesA[2], filesA[0], filesA[1]}
	a, err := versionpipe.Prepare(baseInput(filesA))
	if err != nil {
		t.Fatalf("Prepare A error: %v", err)
	}
	b, err := versionpipe.Prepare(baseInput(filesB))
	if err != nil {
		t.Fatalf("Prepare B error: %v", err)
	}
	if a.Digest != b.Digest || a.DistSHA256 != b.DistSHA256 || a.ManifestSHA256 != b.ManifestSHA256 {
		t.Fatalf("输入顺序不应影响摘要：%s/%s vs %s/%s", a.Digest, a.DistSHA256, b.Digest, b.DistSHA256)
	}
	if string(a.Tarball) != string(b.Tarball) || string(a.ManifestJSON) != string(b.ManifestJSON) {
		t.Fatalf("输入顺序不应影响 tarball/manifest 字节")
	}
}

func TestPreparedManifestJSON(t *testing.T) {
	prep, err := versionpipe.Prepare(baseInput([]versionpipe.File{
		md("README.md", "# x"), file("LICENSE", mitLicense()),
	}))
	if err != nil {
		t.Fatalf("Prepare error: %v", err)
	}
	var manifest dist.Manifest
	if err := json.Unmarshal(prep.ManifestJSON, &manifest); err != nil {
		t.Fatalf("manifest JSON 不合法：%v", err)
	}
	if manifest.Schema != dist.ManifestSchema || manifest.Package != "@linjian/weekly-notes" ||
		manifest.Version != "1.2.0" || manifest.Kind != "doc" {
		t.Fatalf("manifest 基础字段错误：%+v", manifest)
	}
	if manifest.Dist.SHA256 != prep.DistSHA256 || manifest.Dist.Size != prep.DistSize || manifest.Dist.Format != "tgz-v1" {
		t.Fatalf("manifest.dist 与输出不一致：%+v vs %+v", manifest.Dist, prep)
	}
	if len(manifest.Files) != 2 || manifest.Files[0].Path != "LICENSE" || !strings.HasPrefix(manifest.Files[0].SHA256, "sha256:") {
		t.Fatalf("manifest.files 应排序且 sha256 带前缀：%+v", manifest.Files)
	}
	if len(manifest.License) == 0 || len(manifest.Copyright) == 0 {
		t.Fatalf("manifest 应包含 license/copyright 快照")
	}
	// 文件摘要均为 sha256:<hex>。
	for _, meta := range prep.FileMetas {
		if !strings.HasPrefix(meta.SHA256, "sha256:") || len(meta.SHA256) != len("sha256:")+64 {
			t.Fatalf("FileMeta.SHA256 格式错误：%+v", meta)
		}
	}
}

func TestPreparedDigestMatchesArtifacts(t *testing.T) {
	// 仅测试用于确认 versionpipe 的 digest 与既有 artifacts.Digest 完全一致，
	// 避免 create_version 接入后 work_versions.digest 语义漂移。
	prep, err := versionpipe.Prepare(baseInput([]versionpipe.File{
		md("README.md", "# x"), file("LICENSE", mitLicense()),
	}))
	if err != nil {
		t.Fatalf("Prepare error: %v", err)
	}
	metas := make([]model.FileMeta, 0, len(prep.FileMetas))
	for _, m := range prep.FileMetas {
		metas = append(metas, model.FileMeta{Path: m.Path, Size: m.Size, SHA256: m.SHA256, ContentType: m.ContentType})
	}
	want, err := artifacts.Digest(metas)
	if err != nil {
		t.Fatalf("artifacts.Digest error: %v", err)
	}
	if prep.Digest != want {
		t.Fatalf("digest 与 artifacts.Digest 不一致：%q != %q", prep.Digest, want)
	}
}

// S-01：12.5MiB 合法包必须能走完整纯构建（无更低上限），供 handler 建版。
func TestPrepareLargeArtifactS01(t *testing.T) {
	mk := func(n int) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(i*37 + i>>7)
		}
		return b
	}
	kind := "bundle"
	prep, err := versionpipe.Prepare(versionpipe.Input{
		Files: []versionpipe.File{
			{Path: "data.bin", Data: mk(10 << 20)},
			{Path: "extra.bin", Data: mk(2<<20 + 512<<10)},
		},
		Work:        workCtx(&kind, nil),
		Semver:      "1.0.0",
		ConfirmKind: true,
	})
	if err != nil {
		t.Fatalf("12.5MiB 合法包应可构建：%v", err)
	}
	var total int64
	for _, meta := range prep.FileMetas {
		total += meta.Size
	}
	if total < int64(12<<20) {
		t.Fatalf("文件总大小=%d 小于 12MiB", total)
	}
	if prep.DistSHA256 == "" || len(prep.Tarball) == 0 || prep.DistSize <= 0 {
		t.Fatalf("构建结果缺失")
	}
}
