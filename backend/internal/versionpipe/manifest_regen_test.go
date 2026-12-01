package versionpipe_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"yaji/internal/dist"
	"yaji/internal/legaldoc"
	"yaji/internal/versionpipe"
)

func regenFixture(t *testing.T) ([]versionpipe.FileMeta, *dist.Result, []dist.File, []byte) {
	t.Helper()
	raw := []versionpipe.File{
		md("README.md", "# 周报"),
		file("LICENSE", mitLicense()),
		md("docs/guide.md", "# guide"),
		file("empty.txt", nil),
	}
	prep, err := versionpipe.Prepare(versionpipe.Input{
		Files: raw, Work: workCtx(nil, nil), Semver: "1.0.0",
	})
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	distFiles := make([]dist.File, 0, len(prep.Files))
	for _, f := range prep.Files {
		distFiles = append(distFiles, dist.File{Path: f.Path, Data: f.Data})
	}
	res, err := dist.Build(distFiles)
	if err != nil {
		t.Fatalf("dist.Build: %v", err)
	}
	metas := make([]versionpipe.FileMeta, 0, len(prep.FileMetas))
	for _, m := range prep.FileMetas {
		metas = append(metas, versionpipe.FileMeta{Path: m.Path, Size: m.Size, SHA256: m.SHA256, ContentType: m.ContentType})
	}
	return metas, res, distFiles, []byte(mitLicense())
}

func apache() legaldoc.License {
	return legaldoc.License{Kind: legaldoc.LicenseKindSPDX, ID: "Apache-2.0"}
}
func mit() legaldoc.License { return legaldoc.License{Kind: legaldoc.LicenseKindSPDX, ID: "MIT"} }

// P1-02：真正重生成时需要显式 FileMeta 列表类型（测试辅助）。
func TestRegenerateManifestSameLegalMatchesBuildManifest(t *testing.T) {
	metas, res, distFiles, originalLicense := regenFixture(t)
	lic := mit()
	copr := legaldoc.Copyright{Holder: "林见", Years: "2020-2026", Notice: "© 2020-2026 林见"}
	licenseJSON, _ := json.Marshal(legaldoc.NormalizeLicense(lic))
	copyrightJSON, _ := json.Marshal(legaldoc.NormalizeCopyright(copr))
	wantBody, wantHex, err := dist.BuildManifest(res, "@linjian/weekly-notes", "1.0.0", "doc", distFiles, licenseJSON, copyrightJSON)
	if err != nil {
		t.Fatalf("BuildManifest: %v", err)
	}
	got, err := versionpipe.RegenerateManifest(versionpipe.ManifestRegenInput{
		PackageName: "@linjian/weekly-notes", Version: "v1.0.0", Kind: "doc",
		DistSHA256: `sha256:` + res.SHA256, DistSize: res.Size, DistFormat: res.Format,
		Files: metas, License: lic, Copyright: copr,
	})
	if err != nil {
		t.Fatalf("RegenerateManifest: %v", err)
	}
	if !bytes.Equal(got.ManifestJSON, wantBody) {
		t.Fatalf("同法务下 manifest 字节应与 dist.BuildManifest 完全一致")
	}
	if got.ManifestSHA256 != "sha256:"+wantHex {
		t.Fatalf("ManifestSHA256 = %s, want sha256:%s", got.ManifestSHA256, wantHex)
	}
	_ = originalLicense
}

func TestRegenerateManifestAfterLegalChangeKeepsDist(t *testing.T) {
	metas, res, distFiles, _ := regenFixture(t)
	oldMIT := mit()
	oldCopyright := legaldoc.Copyright{Holder: "林见", Years: "2020-2026", Notice: "© 2020-2026 林见"}
	oldReq := versionpipe.ManifestRegenInput{
		PackageName: "@linjian/weekly-notes", Version: "1.0.0", Kind: "doc",
		DistSHA256: `sha256:` + res.SHA256, DistSize: res.Size, DistFormat: res.Format,
		Files: metas, License: oldMIT, Copyright: oldCopyright,
	}
	before, err := versionpipe.RegenerateManifest(oldReq)
	if err != nil {
		t.Fatalf("before: %v", err)
	}
	// ready 阶段作者把 MIT 改成 Apache + 新版权（P1-02 场景）。
	newCopyright := legaldoc.Copyright{Holder: "林见", Years: "2020-2027", Notice: "© 2020-2027 林见"}
	after, err := versionpipe.RegenerateManifest(versionpipe.ManifestRegenInput{
		PackageName: "@linjian/weekly-notes", Version: "1.0.0", Kind: "doc",
		DistSHA256: `sha256:` + res.SHA256, DistSize: res.Size, DistFormat: res.Format,
		Files: metas, License: apache(), Copyright: newCopyright,
	})
	if err != nil {
		t.Fatalf("after: %v", err)
	}
	if before.ManifestSHA256 == after.ManifestSHA256 {
		t.Fatalf("法务变化后 manifest_sha256 应变化")
	}
	// tarball 摘要/大小/文件引用不变。
	if after.Manifest.Dist.SHA256 != "sha256:"+res.SHA256 || after.Manifest.Dist.Size != res.Size {
		t.Fatalf("dist 不应变化：%+v", after.Manifest.Dist)
	}
	if len(after.Manifest.Files) != len(metas) {
		t.Fatalf("files 数变化")
	}
	var gotLicense legaldoc.License
	if err := json.Unmarshal(after.Manifest.License, &gotLicense); err != nil {
		t.Fatalf("license JSON: %v", err)
	}
	if gotLicense.ID != "Apache-2.0" {
		t.Fatalf("manifest license = %+v, want Apache-2.0", gotLicense)
	}
	var gotCopyright legaldoc.Copyright
	if err := json.Unmarshal(after.Manifest.Copyright, &gotCopyright); err != nil || gotCopyright.Years != "2020-2027" {
		t.Fatalf("manifest copyright = %+v, %v", gotCopyright, err)
	}
	// tarball 字节不变：函数不接收/不重建 tarball，原 tarball 仍可校验。
	if bytes.Contains(after.ManifestJSON, []byte(`"tarball"`)) {
		t.Fatalf("manifest 不应包含 tarball 字节")
	}
	_ = distFiles
}

func TestRegenerateManifestValidation(t *testing.T) {
	metas, res, _, _ := regenFixture(t)
	base := versionpipe.ManifestRegenInput{
		PackageName: "@linjian/weekly-notes", Version: "1.0.0", Kind: "doc",
		DistSHA256: `sha256:` + res.SHA256, DistSize: res.Size,
		Files: metas, License: mit(), Copyright: legaldoc.Copyright{Holder: "林见", Years: "2026", Notice: "© 2026 林见"},
	}
	cases := []struct {
		name string
		mod  func(*versionpipe.ManifestRegenInput)
	}{
		{"非法包名", func(in *versionpipe.ManifestRegenInput) { in.PackageName = "bad" }},
		{"非法版本", func(in *versionpipe.ManifestRegenInput) { in.Version = "1.0" }},
		{"非法类型", func(in *versionpipe.ManifestRegenInput) { in.Kind = "video" }},
		{"无文件", func(in *versionpipe.ManifestRegenInput) { in.Files = nil }},
		{"非法 dist 摘要", func(in *versionpipe.ManifestRegenInput) { in.DistSHA256 = "sha256:xyz" }},
		{"非法文件摘要", func(in *versionpipe.ManifestRegenInput) {
			in.Files = []versionpipe.FileMeta{{Path: "a.md", SHA256: "x"}}
		}},
		{"非法协议", func(in *versionpipe.ManifestRegenInput) {
			in.License = legaldoc.License{Kind: legaldoc.LicenseKindCustom, File: "LICENSE"} // custom 缺 name
		}},
		{"非法版权", func(in *versionpipe.ManifestRegenInput) { in.Copyright.Holder = strings.Repeat("林", 201) }},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			in := base
			in.Files = append([]versionpipe.FileMeta(nil), base.Files...)
			tt.mod(&in)
			if _, err := versionpipe.RegenerateManifest(in); err == nil {
				t.Fatalf("应返回校验错误")
			}
		})
	}
}

// P1-16：合法包允许 0 字节文件，versionpipe 必须能生成摘要/清单/tarball。
func TestPrepareAllowsEmptyFile(t *testing.T) {
	prep, err := versionpipe.Prepare(versionpipe.Input{
		Files: []versionpipe.File{md("README.md", "# x"), file("empty.txt", nil)},
		Work:  workCtx(nil, nil), Semver: "1.0.0",
	})
	if err != nil {
		t.Fatalf("空文件应允许：%v", err)
	}
	var empty *versionpipe.FileMeta
	for i := range prep.FileMetas {
		if prep.FileMetas[i].Path == "empty.txt" {
			empty = &prep.FileMetas[i]
		}
	}
	if empty == nil || empty.Size != 0 {
		t.Fatalf("空文件 FileMeta = %+v", empty)
	}
	emptySHA := sha256.Sum256(nil)
	if empty.SHA256 != "sha256:"+hex.EncodeToString(emptySHA[:]) {
		t.Fatalf("空文件 sha256 = %q", empty.SHA256)
	}
	if prep.DistSHA256 == "" || prep.DistSize == 0 || len(prep.ManifestJSON) == 0 {
		t.Fatalf("空文件包的分发结果缺失：%+v", prep)
	}
}
