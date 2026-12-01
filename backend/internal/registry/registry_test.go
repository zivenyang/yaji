package registry

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"yaji/internal/config"
	"yaji/internal/dist"
	"yaji/internal/model"
)

func testVersion(id, semver string, prerelease bool, status string, published *time.Time) model.WorkVersion {
	sha := "sha256:" + strings.Repeat("a", 64)
	size := int64(10)
	manifest := "sha256:" + strings.Repeat("b", 64)
	return model.WorkVersion{
		ID: id, WorkID: "wk_1", Semver: semver, Status: status, Prerelease: prerelease,
		PublishedAt: published, DistSHA256: &sha, DistSize: &size, ManifestSHA256: &manifest,
		DistFormat: "tgz-v1",
	}
}

func at(d time.Duration) *time.Time { t := time.Now().UTC().Add(d); return &t }

// testPublicWork 是 selectVersion/publishedVersions 的策略事实输入（Registry 匿名公开面）。
func testPublicWork() *model.Work {
	return &model.Work{ID: "wk_1", Visibility: "public"}
}

func TestPackageName(t *testing.T) {
	slug := "weekly-notes"
	if name, err := PackageName("linjian", &slug); err != nil || name != "@linjian/weekly-notes" {
		t.Fatalf("PackageName=(%q,%v)", name, err)
	}
	if _, err := PackageName("linjian", nil); err == nil {
		t.Fatal("slug 为空应返回错误")
	}
	if _, err := PackageName("", &slug); err == nil {
		t.Fatal("username 为空应返回错误")
	}
}

func TestBuildArtifactsDeterministic(t *testing.T) {
	version := &model.WorkVersion{
		ID: "ver_1", Semver: "1.2.0", License: json.RawMessage(`{"kind":"spdx","id":"MIT"}`),
		Copyright: json.RawMessage(`{"holder":"林见"}`),
	}
	files := []dist.File{
		{Path: "SKILL.md", Data: []byte("# Skill\n")},
		{Path: "references/format.md", Data: []byte("# 格式\n")},
	}
	first, err := buildArtifacts("@linjian/weekly-notes", "skill", version, files)
	if err != nil {
		t.Fatalf("buildArtifacts: %v", err)
	}
	// 输入顺序变化不得改变确定性 tarball 与清单摘要。
	shuffled := []dist.File{files[1], files[0]}
	second, err := buildArtifacts("@linjian/weekly-notes", "skill", version, shuffled)
	if err != nil {
		t.Fatalf("buildArtifacts(shuffled): %v", err)
	}
	if first.DistSHA256 != second.DistSHA256 || first.ManifestSHA256 != second.ManifestSHA256 {
		t.Fatalf("同一组文件得到不同摘要: %s/%s vs %s/%s",
			first.DistSHA256, first.ManifestSHA256, second.DistSHA256, second.ManifestSHA256)
	}
	if first.DistFormat != dist.Format || first.DistSize != int64(len(first.tarball)) {
		t.Fatalf("dist 元数据不一致: format=%s size=%d tarball=%d", first.DistFormat, first.DistSize, len(first.tarball))
	}
	if ok, _ := strings.CutPrefix(first.DistSHA256, "sha256:"); ok != first.TarballSHA256 {
		t.Fatalf("dist_sha256 与裸 hex 不一致: %q vs %q", first.DistSHA256, first.TarballSHA256)
	}

	var manifest dist.Manifest
	if err := json.Unmarshal(first.Manifest, &manifest); err != nil {
		t.Fatalf("解析 manifest: %v", err)
	}
	if manifest.Schema != dist.ManifestSchema || manifest.Package != "@linjian/weekly-notes" ||
		manifest.Version != "1.2.0" || manifest.Kind != "skill" {
		t.Fatalf("manifest 元数据不正确: %+v", manifest)
	}
	if manifest.Dist.SHA256 != first.DistSHA256 || manifest.Dist.Size != first.DistSize {
		t.Fatalf("manifest.dist 与生成结果不一致: %+v", manifest.Dist)
	}
	for _, ref := range manifest.Files {
		if !strings.HasPrefix(ref.SHA256, "sha256:") {
			t.Fatalf("manifest.files[].sha256 应为 sha256: 前缀: %+v", ref)
		}
	}
	if len(manifest.Files) != 2 {
		t.Fatalf("manifest.files 数量不正确: %d", len(manifest.Files))
	}
	if string(manifest.License) != string(version.License) || string(manifest.Copyright) != string(version.Copyright) {
		t.Fatalf("manifest 未保留法务快照: %s / %s", manifest.License, manifest.Copyright)
	}
}

func TestBuildArtifactsRejectsInvalidInput(t *testing.T) {
	version := &model.WorkVersion{ID: "ver_1", Semver: "1.0.0"}
	files := []dist.File{{Path: "a.md", Data: []byte("x")}}
	if _, err := buildArtifacts("", "doc", version, files); err == nil {
		t.Fatal("缺少包名应报错")
	}
	if _, err := buildArtifacts("@a/b", "", version, files); err == nil {
		t.Fatal("kind pending 应报错")
	}
	if _, err := buildArtifacts("@a/b", "doc", version, nil); err == nil {
		t.Fatal("空文件应报错")
	}
}

func TestSelectVersion(t *testing.T) {
	svc := &Service{Cfg: &config.Config{}}
	v100 := testVersion("ver_100", "1.0.0", false, "published", at(-3*time.Hour))
	v110rc := testVersion("ver_110rc", "1.1.0-rc.1", true, "published", at(-2*time.Hour))
	v110 := testVersion("ver_110", "1.1.0", false, "published", at(-time.Hour))
	withdrawn := testVersion("ver_120", "1.2.0", false, "withdrawn", at(-time.Minute))
	noDist := testVersion("ver_130", "1.3.0", false, "published", nil)
	noDist.DistSHA256 = nil
	versions := []model.WorkVersion{v100, v110rc, withdrawn, v110, noDist}

	cases := []struct {
		selector string
		wantID   string
		wantCode string
	}{
		{"latest", "ver_110", ""},
		{"@latest", "ver_110", ""},
		{"next", "ver_110rc", ""},
		{"@next", "ver_110rc", ""},
		{"1.0.0", "ver_100", ""},
		{"v1.1.0", "ver_110", ""},
		{"1.1.0-rc.1", "ver_110rc", ""},
		{"1.2.0", "", "version_not_found"}, // withdrawn 不得回退/命中
		{"1.3.0", "", "version_not_found"}, // 无分发包不算可用
		{"9.9.9", "", "version_not_found"}, // 精确版不存在
	}
	for _, tc := range cases {
		got, ae := svc.selectVersion(testPublicWork(), versions, tc.selector)
		if tc.wantCode != "" {
			if ae == nil || ae.Code != tc.wantCode || ae.HTTPStatus != http.StatusNotFound {
				t.Errorf("selectVersion(%q) 期望 %s/404，实际 %+v", tc.selector, tc.wantCode, ae)
			}
			continue
		}
		if ae != nil {
			t.Errorf("selectVersion(%q) 意外错误: %+v", tc.selector, ae)
			continue
		}
		if got == nil || got.ID != tc.wantID {
			t.Errorf("selectVersion(%q)=%+v，期望 %s", tc.selector, got, tc.wantID)
		}
	}

	// 只有预发布时 latest 命中 no_stable_version。
	onlyPre := []model.WorkVersion{testVersion("ver_200", "2.0.0-rc.1", true, "published", at(-time.Hour))}
	if _, ae := svc.selectVersion(testPublicWork(), onlyPre, "latest"); ae == nil || ae.Code != "no_stable_version" {
		t.Fatalf("只有预发布时 latest 应返回 no_stable_version，实际 %+v", ae)
	}
	// 没有预发布时 next 命中 no_prerelease。
	if _, ae := svc.selectVersion(testPublicWork(), []model.WorkVersion{v100}, "next"); ae == nil || ae.Code != "no_prerelease" {
		t.Fatalf("无预发布时 next 应返回 no_prerelease，实际 %+v", ae)
	}
}

func TestPublishedVersionsSortAndFilter(t *testing.T) {
	versions := []model.WorkVersion{
		testVersion("v_a", "1.9.0", false, "published", at(-time.Hour)),
		testVersion("v_b", "1.10.0", false, "published", at(-2*time.Hour)),
		testVersion("v_c", "1.10.0-rc.1", true, "published", at(-3*time.Hour)),
		testVersion("v_d", "2.0.0", false, "ready", nil),
	}
	got := publishedVersions(testPublicWork(), versions)
	if len(got) != 3 {
		t.Fatalf("应只保留 3 个已发布且产物就绪版本，实际 %d", len(got))
	}
	// 1.10.0 > 1.10.0-rc.1 > 1.9.0（数值比较而非字符串；预发布仍高于更低的正式版）。
	if got[0].ID != "v_b" || got[1].ID != "v_c" || got[2].ID != "v_a" {
		t.Fatalf("SemVer 排序不正确: %s,%s,%s", got[0].ID, got[1].ID, got[2].ID)
	}
}

func TestCanonicalSemverAndIntegrity(t *testing.T) {
	if got := canonicalSemver("v1.10.0-rc.1"); got != "1.10.0-rc.1" {
		t.Fatalf("canonicalSemver=%q", got)
	}
	if got := canonicalSemver("not-semver"); got != "not-semver" {
		t.Fatalf("非法版本应原样返回，实际 %q", got)
	}
	digest := "sha256:" + strings.Repeat("a", 64)
	integrity := integrityOf(digest)
	if !strings.HasPrefix(integrity, "sha256-") || len(integrity) < 20 {
		t.Fatalf("integrity 格式不正确: %q", integrity)
	}
	if integrityOf("bad") != "" {
		t.Fatal("非法摘要的 integrity 应为空")
	}
}

func TestVersionFileName(t *testing.T) {
	v := &model.WorkVersion{ID: "v", Semver: "v1.2.0"}
	if got := versionFileName("@linjian/weekly-notes", v); got != "linjian-weekly-notes-1.2.0.tgz" {
		t.Fatalf("versionFileName=%q", got)
	}
}

func TestMatchesETag(t *testing.T) {
	etag := `"abc"`
	for _, header := range []string{`"abc"`, `"xyz", "abc"`, `*`, `W/"abc"`} {
		if !matchesETag(header, etag) {
			t.Errorf("matchesETag(%q) 应命中", header)
		}
	}
	for _, header := range []string{"", `"other"`} {
		if matchesETag(header, etag) {
			t.Errorf("matchesETag(%q) 不应命中", header)
		}
	}
}

func TestWriteBytesConditional(t *testing.T) {
	svc := &Service{}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	svc.writeBytes(rec, req, []byte("hello"), "text/plain", `"etag1"`, "public, max-age=60", "")
	if rec.Code != http.StatusOK || rec.Body.String() != "hello" {
		t.Fatalf("普通响应不正确: %d %q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Yaji-Protocol") != ProtocolVersion {
		t.Fatalf("缺少 X-Yaji-Protocol 响应头")
	}

	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.Header.Set("If-None-Match", `"etag1"`)
	rec2 := httptest.NewRecorder()
	svc.writeBytes(rec2, req2, []byte("hello"), "text/plain", `"etag1"`, "public, max-age=60", "")
	if rec2.Code != http.StatusNotModified || rec2.Body.Len() != 0 {
		t.Fatalf("条件请求应返回 304 且无 body，实际 %d %q", rec2.Code, rec2.Body.String())
	}
}

// R-04：旧对象字节与 files 元数据的 size/sha256 校验（兼容 sha256: 前缀与裸 hex）。
func TestVerifyLegacyFile(t *testing.T) {
	data := []byte("hello-旧对象")
	sum := sha256.Sum256(data)
	hexSum := hex.EncodeToString(sum[:])
	base := model.FileMeta{Path: "README.md", Size: int64(len(data))}

	withPrefix := base
	withPrefix.SHA256 = "sha256:" + hexSum
	if err := verifyLegacyFile(withPrefix, data); err != nil {
		t.Fatalf("带 sha256: 前缀的合法元数据应通过: %v", err)
	}
	bare := base
	bare.SHA256 = hexSum
	if err := verifyLegacyFile(bare, data); err != nil {
		t.Fatalf("裸 hex 元数据应通过: %v", err)
	}
	sizeBad := withPrefix
	sizeBad.Size++
	if err := verifyLegacyFile(sizeBad, data); !errors.Is(err, ErrLegacyFileMismatch) {
		t.Fatalf("大小不一致应返回 ErrLegacyFileMismatch，实际 %v", err)
	}
	shaBad := withPrefix
	shaBad.SHA256 = "sha256:" + strings.Repeat("0", 64)
	if err := verifyLegacyFile(shaBad, data); !errors.Is(err, ErrLegacyFileMismatch) {
		t.Fatalf("sha 不一致应返回 ErrLegacyFileMismatch，实际 %v", err)
	}
	invalid := base
	invalid.SHA256 = "not-a-digest"
	if err := verifyLegacyFile(invalid, data); !errors.Is(err, ErrLegacyFileMismatch) {
		t.Fatalf("非法元数据 sha 应返回 ErrLegacyFileMismatch，实际 %v", err)
	}
}
