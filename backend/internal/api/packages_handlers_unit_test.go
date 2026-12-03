package api

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"yaji/internal/auth"
	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/model"
	"yaji/internal/packages"
	"yaji/internal/storage"
)

// ---------- 测试替身：内存 Repository ----------

type fakePackageRepo struct {
	users    map[string]*model.User
	works    []*model.Work
	versions map[string][]model.WorkVersion
	aliases  []packages.Alias
}

func (f *fakePackageRepo) UserByUsername(_ context.Context, username string) (*model.User, error) {
	if u, ok := f.users[strings.ToLower(username)]; ok {
		return u, nil
	}
	return nil, db.ErrNotFound
}

func (f *fakePackageRepo) WorkByOwnerSlug(_ context.Context, ownerID, slug string) (*model.Work, error) {
	for _, w := range f.works {
		if w.OwnerID == ownerID && w.Slug != nil && strings.EqualFold(*w.Slug, slug) {
			return w, nil
		}
	}
	return nil, db.ErrNotFound
}

func (f *fakePackageRepo) PublishedVersions(_ context.Context, workID string) ([]model.WorkVersion, error) {
	versions := append([]model.WorkVersion(nil), f.versions[workID]...)
	packages.SortPublishedVersions(versions)
	return versions, nil
}

func (f *fakePackageRepo) UnexpiredAliasByOwnerSlug(_ context.Context, _ string, slug string) (*packages.Alias, error) {
	for i := range f.aliases {
		if strings.EqualFold(f.aliases[i].OldSlug, slug) {
			return &f.aliases[i], nil
		}
	}
	return nil, db.ErrNotFound
}

func (f *fakePackageRepo) SlugsByOwner(_ context.Context, ownerID string) ([]string, error) {
	var out []string
	for _, w := range f.works {
		if w.OwnerID == ownerID && w.Slug != nil && *w.Slug != "" {
			out = append(out, *w.Slug)
		}
	}
	return out, nil
}

func (f *fakePackageRepo) UnexpiredAliasSlugsByOwner(_ context.Context, _ string) ([]string, error) {
	out := make([]string, 0, len(f.aliases))
	for _, a := range f.aliases {
		out = append(out, a.OldSlug)
	}
	return out, nil
}

// ---------- 夹具与请求辅助 ----------

func strptr(s string) *string { return &s }
func i64ptr(n int64) *int64   { return &n }

// fakeTarball 是测试用确定性分发包字节；fakeDistHex 为其真实 SHA-256，供 dist 校验。
var fakeTarball = []byte("fake deterministic tarball for weekly-notes")
var fakeDistHex = storage.SHA256Hex(fakeTarball)

func newPackageFixture() *fakePackageRepo {
	publishedAt := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	mitLicense := json.RawMessage(`{"kind":"spdx","id":"MIT","name":"MIT License","url":"https://spdx.org/licenses/MIT.html","file":"LICENSE"}`)
	copr := json.RawMessage(`{"holder":"林见","years":"2020-2026","notice":"© 2020-2026 林见"}`)
	return &fakePackageRepo{
		users: map[string]*model.User{
			"linjian": {ID: "usr_owner", Username: "linjian", DisplayName: "林见", Role: "member", Status: "active"},
		},
		works: []*model.Work{{
			ID: "wk_1", OwnerID: "usr_owner", Title: "周报速写", Slug: strptr("weekly-notes"),
			Visibility: "public", ModerationState: "clear", AllowDownload: true,
			DefaultVersionID: strptr("ver_1"), LatestVersionID: strptr("ver_2"),
			UpdatedAt:     publishedAt,
			LegalDefaults: json.RawMessage(`{"license":{"kind":"spdx","id":"MIT"},"copyright":{"holder":"林见","years":"2020-2026","notice":"© 2020-2026 林见"}}`),
		}},
		versions: map[string][]model.WorkVersion{
			"wk_1": {
				{
					ID: "ver_1", WorkID: "wk_1", Semver: "1.2.0", Status: "published",
					Digest: "sha256:file-digest-1", DistSHA256: strptr(fakeDistHex), DistSize: i64ptr(int64(len(fakeTarball))),
					DistFormat: "tgz-v1", License: mitLicense, LicenseSource: "user", Copyright: copr,
					LegalDetection: json.RawMessage(`{"license":{"conflict":false}}`),
					CreatedAt:      publishedAt, PublishedAt: &publishedAt,
				},
				{
					ID: "ver_2", WorkID: "wk_1", Semver: "1.3.0-rc.1", Status: "published", Prerelease: true,
					Digest: "sha256:file-digest-2", License: mitLicense, LicenseSource: "user", Copyright: copr,
					CreatedAt: publishedAt.Add(time.Hour), PublishedAt: ptrTime(publishedAt.Add(time.Hour)),
				},
			},
		},
		aliases: []packages.Alias{{
			OldSlug: "old-name", WorkID: "wk_1", CanonicalSlug: "weekly-notes", CanonicalOwner: "linjian",
		}},
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

func newPackageTestServer(takedownStatus string) *Server {
	if takedownStatus == "" {
		takedownStatus = "410"
	}
	return &Server{Cfg: &config.Config{InstanceID: "yaji-local", TakedownPublicStatus: takedownStatus}}
}

func packageActor() *auth.Actor {
	return &auth.Actor{
		User:     model.User{ID: "usr_owner", Username: "linjian", DisplayName: "林见", Role: "member", Status: "active"},
		AuthType: auth.AuthCookie,
	}
}

func packageRequest(target, owner, slug, selector string, actor *auth.Actor) *http.Request {
	r := httptest.NewRequest(http.MethodGet, target, nil)
	if owner != "" {
		r.SetPathValue("owner", owner)
	}
	if slug != "" {
		r.SetPathValue("slug", slug)
	}
	if selector != "" {
		r.SetPathValue("versionOrTag", selector)
		r.SetPathValue("version", selector)
	}
	if actor != nil {
		r = r.WithContext(context.WithValue(r.Context(), actorCtxKey{}, actor))
	}
	return r
}

func decodePackageJSON(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是 JSON：%v，body=%s", err, rec.Body.String())
	}
	return body
}

func packageErrorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	body := decodePackageJSON(t, rec)
	errObj, _ := body["error"].(map[string]any)
	code, _ := errObj["code"].(string)
	return code
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

// ---------- packument ----------

func TestPackageMetadataHandler(t *testing.T) {
	svc := packages.NewWithRepository(newPackageFixture())
	s := newPackageTestServer("410")
	rec := httptest.NewRecorder()
	s.writePackageMetadata(rec, packageRequest("/api/packages/linjian/weekly-notes", "linjian", "weekly-notes", "", nil), svc)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	body := decodePackageJSON(t, rec)
	if body["package"] != "@linjian/weekly-notes" {
		t.Fatalf("package = %v", body["package"])
	}
	if owner := asMap(body["owner"]); owner["username"] != "linjian" || owner["displayName"] != "林见" {
		t.Fatalf("owner = %v", body["owner"])
	}
	if body["visibility"] != "public" || body["archived"] != false {
		t.Fatalf("visibility/archived = %v/%v", body["visibility"], body["archived"])
	}
	if mod := asMap(body["moderation"]); mod["state"] != "clear" {
		t.Fatalf("moderation = %v", body["moderation"])
	}
	tags := asMap(body["distTags"])
	if tags["latest"] != "1.2.0" || tags["next"] != "1.3.0-rc.1" {
		t.Fatalf("distTags = %v", tags)
	}
	if body["defaultVersionId"] != "ver_1" {
		t.Fatalf("defaultVersionId = %v", body["defaultVersionId"])
	}
	latest := asMap(body["latestVersion"])
	if latest["id"] != "ver_2" || latest["semver"] != "1.3.0-rc.1" || latest["prerelease"] != true {
		t.Fatalf("latestVersion = %v", latest)
	}
	versions := asSlice(body["versions"])
	if len(versions) != 2 {
		t.Fatalf("versions = %v", versions)
	}
	if first := asMap(versions[0]); first["id"] != "ver_2" || first["semver"] != "1.3.0-rc.1" {
		t.Fatalf("versions 应按 SemVer 降序：%v", versions)
	}
	license := asMap(body["license"])
	if license["kind"] != "spdx" || license["id"] != "MIT" {
		t.Fatalf("license = %v", body["license"])
	}
	if origin := asMap(body["origin"]); origin["instanceId"] != "yaji-local" || origin["package"] != "@linjian/weekly-notes" {
		t.Fatalf("origin = %v", body["origin"])
	}
	if body["updatedAt"] != "2026-11-01T00:00:00Z" {
		t.Fatalf("updatedAt = %v", body["updatedAt"])
	}
}

func TestPackageMetadataVisibility(t *testing.T) {
	repo := newPackageFixture()
	repo.works[0].Visibility = "private"
	svc := packages.NewWithRepository(repo)
	s := newPackageTestServer("410")

	rec := httptest.NewRecorder()
	s.writePackageMetadata(rec, packageRequest("/api/packages/linjian/weekly-notes", "linjian", "weekly-notes", "", nil), svc)
	if rec.Code != http.StatusNotFound || packageErrorCode(t, rec) != "not_found" {
		t.Fatalf("私有作品匿名应 404 not_found：%d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	s.writePackageMetadata(rec, packageRequest("/api/packages/linjian/weekly-notes", "linjian", "weekly-notes", "", packageActor()), svc)
	if rec.Code != http.StatusOK {
		t.Fatalf("所有者应可读私有作品：%d %s", rec.Code, rec.Body.String())
	}

	// 下架：默认 410；配置 404 时 404。
	repo = newPackageFixture()
	repo.works[0].ModerationState = "taken_down"
	svc = packages.NewWithRepository(repo)
	rec = httptest.NewRecorder()
	s.writePackageMetadata(rec, packageRequest("/api/packages/linjian/weekly-notes", "linjian", "weekly-notes", "", nil), svc)
	if rec.Code != http.StatusGone || packageErrorCode(t, rec) != "work_taken_down" {
		t.Fatalf("下架作品公开面应 410：%d %s", rec.Code, rec.Body.String())
	}

	s404 := newPackageTestServer("404")
	rec = httptest.NewRecorder()
	s404.writePackageMetadata(rec, packageRequest("/api/packages/linjian/weekly-notes", "linjian", "weekly-notes", "", nil), svc)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("配置 404 时下架作品应 404：%d", rec.Code)
	}
}

func TestPackageMetadataNotFound(t *testing.T) {
	svc := packages.NewWithRepository(newPackageFixture())
	s := newPackageTestServer("410")
	for _, target := range []struct {
		owner, slug string
	}{
		{"nobody", "weekly-notes"},
		{"linjian", "missing"},
	} {
		rec := httptest.NewRecorder()
		s.writePackageMetadata(rec, packageRequest("/api/packages/x/y", target.owner, target.slug, "", nil), svc)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s/%s 应 404，got %d", target.owner, target.slug, rec.Code)
		}
	}
}

// ---------- resolve ----------

func TestPackageResolveHandler(t *testing.T) {
	svc := packages.NewWithRepository(newPackageFixture())
	s := newPackageTestServer("410")

	rec := httptest.NewRecorder()
	s.writePackageResolve(rec, packageRequest("/api/packages/linjian/weekly-notes/latest", "linjian", "weekly-notes", "latest", nil), svc)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	body := decodePackageJSON(t, rec)
	if body["package"] != "@linjian/weekly-notes" || body["version"] != "1.2.0" || body["versionId"] != "ver_1" {
		t.Fatalf("基础字段 = %v", body)
	}
	if body["prerelease"] != false {
		t.Fatalf("prerelease = %v", body["prerelease"])
	}
	if body["digest"] != "sha256:file-digest-1" {
		t.Fatalf("digest = %v", body["digest"])
	}
	dist := asMap(body["dist"])
	if dist["sha256"] != "sha256:"+fakeDistHex || dist["size"] != float64(len(fakeTarball)) || dist["format"] != "tgz-v1" {
		t.Fatalf("dist = %v", dist)
	}
	raw, _ := hex.DecodeString(fakeDistHex)
	wantIntegrity := "sha256-" + base64.StdEncoding.EncodeToString(raw)
	if body["integrity"] != wantIntegrity {
		t.Fatalf("integrity = %v, want %v", body["integrity"], wantIntegrity)
	}
	if body["tarballUrl"] != "/api/packages/linjian/weekly-notes/1.2.0/dist" {
		t.Fatalf("tarballUrl = %v", body["tarballUrl"])
	}
	if license := asMap(body["license"]); license["id"] != "MIT" {
		t.Fatalf("license = %v", body["license"])
	}
	if body["licenseSource"] != "user" {
		t.Fatalf("licenseSource = %v", body["licenseSource"])
	}
	if copyright := asMap(body["copyright"]); copyright["holder"] != "林见" {
		t.Fatalf("copyright = %v", body["copyright"])
	}
	if body["licenseConflict"] != false {
		t.Fatalf("licenseConflict = %v", body["licenseConflict"])
	}

	// next 取最高预发布；没有 dist 时 tarballUrl 为 null。
	rec = httptest.NewRecorder()
	s.writePackageResolve(rec, packageRequest("/api/packages/linjian/weekly-notes/next", "linjian", "weekly-notes", "next", nil), svc)
	if rec.Code != http.StatusOK {
		t.Fatalf("next status = %d, body=%s", rec.Code, rec.Body.String())
	}
	body = decodePackageJSON(t, rec)
	if body["version"] != "1.3.0-rc.1" || body["prerelease"] != true || body["versionId"] != "ver_2" {
		t.Fatalf("next = %v", body)
	}
	if body["dist"] != nil || body["tarballUrl"] != nil {
		t.Fatalf("未生成 dist 时应为 null：%v/%v", body["dist"], body["tarballUrl"])
	}

	// 精确版本接受前导 v。
	rec = httptest.NewRecorder()
	s.writePackageResolve(rec, packageRequest("/api/packages/linjian/weekly-notes/v1.2.0", "linjian", "weekly-notes", "v1.2.0", nil), svc)
	if rec.Code != http.StatusOK || decodePackageJSON(t, rec)["versionId"] != "ver_1" {
		t.Fatalf("精确版本解析失败：%d %s", rec.Code, rec.Body.String())
	}
}

func TestPackageResolveErrors(t *testing.T) {
	svc := packages.NewWithRepository(newPackageFixture())
	s := newPackageTestServer("410")

	rec := httptest.NewRecorder()
	s.writePackageResolve(rec, packageRequest("/api/packages/linjian/weekly-notes/9.9.9", "linjian", "weekly-notes", "9.9.9", nil), svc)
	if rec.Code != http.StatusNotFound || packageErrorCode(t, rec) != packages.CodeVersionNotFound {
		t.Fatalf("不存在版本应 404 version_not_found：%d %s", rec.Code, rec.Body.String())
	}

	// 只有预发布版本：latest → no_stable_version；next 可用。
	repo := newPackageFixture()
	repo.works[0].DefaultVersionID = nil
	repo.versions["wk_1"] = repo.versions["wk_1"][1:]
	repo.works[0].LatestVersionID = strptr("ver_2")
	svc = packages.NewWithRepository(repo)
	rec = httptest.NewRecorder()
	s.writePackageResolve(rec, packageRequest("/api/packages/linjian/weekly-notes/latest", "linjian", "weekly-notes", "latest", nil), svc)
	if rec.Code != http.StatusNotFound || packageErrorCode(t, rec) != packages.CodeNoStableVersion {
		t.Fatalf("无正式版应 404 no_stable_version：%d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.writePackageResolve(rec, packageRequest("/api/packages/linjian/weekly-notes/next", "linjian", "weekly-notes", "next", nil), svc)
	if rec.Code != http.StatusOK {
		t.Fatalf("仅预发布时 next 应可用：%d", rec.Code)
	}

	// 只有正式版：next → no_prerelease。
	repo = newPackageFixture()
	repo.versions["wk_1"] = repo.versions["wk_1"][:1]
	repo.works[0].LatestVersionID = strptr("ver_1")
	svc = packages.NewWithRepository(repo)
	rec = httptest.NewRecorder()
	s.writePackageResolve(rec, packageRequest("/api/packages/linjian/weekly-notes/next", "linjian", "weekly-notes", "next", nil), svc)
	if rec.Code != http.StatusNotFound || packageErrorCode(t, rec) != packages.CodeNoPrerelease {
		t.Fatalf("无预发布应 404 no_prerelease：%d %s", rec.Code, rec.Body.String())
	}
}

func TestPackageResolvePrivate(t *testing.T) {
	repo := newPackageFixture()
	repo.works[0].Visibility = "private"
	svc := packages.NewWithRepository(repo)
	s := newPackageTestServer("410")
	rec := httptest.NewRecorder()
	s.writePackageResolve(rec, packageRequest("/api/packages/linjian/weekly-notes/latest", "linjian", "weekly-notes", "latest", nil), svc)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("私有作品匿名解析应 404：%d", rec.Code)
	}
	rec = httptest.NewRecorder()
	s.writePackageResolve(rec, packageRequest("/api/packages/linjian/weekly-notes/latest", "linjian", "weekly-notes", "latest", packageActor()), svc)
	// 包 API 是公开面：私有作品即使 owner 也 404（owner 管理读走 works）。
	if rec.Code != http.StatusNotFound || packageErrorCode(t, rec) != packages.CodeVersionNotFound {
		t.Fatalf("私有作品 owner 解析应 404 version_not_found：%d %s", rec.Code, rec.Body.String())
	}
}

// ---------- 别名 308 ----------

func TestPackageAliasRedirect(t *testing.T) {
	repo := newPackageFixture()
	// 保留目标作品（P1-13：308 前必须先确认目标可读），旧 slug 本身不在 works 中。
	svc := packages.NewWithRepository(repo)
	s := newPackageTestServer("410")

	rec := httptest.NewRecorder()
	s.writePackageMetadata(rec, packageRequest("/api/packages/linjian/old-name", "linjian", "old-name", "", nil), svc)
	if rec.Code != http.StatusPermanentRedirect {
		t.Fatalf("status = %d, want 308；body=%s", rec.Code, rec.Body.String())
	}
	if loc := rec.Header().Get("Location"); loc != "/api/packages/linjian/weekly-notes" {
		t.Fatalf("Location = %q", loc)
	}
	body := decodePackageJSON(t, rec)
	if body["redirectedTo"] != "@linjian/weekly-notes" {
		t.Fatalf("redirectedTo = %v", body["redirectedTo"])
	}
	// AR-4：别名 308 不得沿用匿名元数据的 public,max-age（共享缓存不得缓存重定向）。
	if cc := rec.Header().Get("Cache-Control"); cc != "private, no-store" {
		t.Fatalf("别名 308 Cache-Control = %q，期望 private, no-store", cc)
	}

	// 带版本选择器的解析请求：Location 保留选择器。
	rec = httptest.NewRecorder()
	s.writePackageResolve(rec, packageRequest("/api/packages/linjian/old-name/next", "linjian", "old-name", "next", nil), svc)
	if rec.Code != http.StatusPermanentRedirect {
		t.Fatalf("resolve 重定向 status = %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/api/packages/linjian/weekly-notes/next" {
		t.Fatalf("Location = %q", loc)
	}
}

// ---------- availability ----------

func TestPackageAvailabilityHandler(t *testing.T) {
	svc := packages.NewWithRepository(newPackageFixture())
	s := newPackageTestServer("410")

	// 未登录 → 401。
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/packages/availability?slug=weekly-notes", nil)
	s.writePackageAvailability(rec, r, svc)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("未登录应 401，got %d", rec.Code)
	}

	// 同 owner 重名。
	rec = httptest.NewRecorder()
	r = httptest.NewRequest(http.MethodGet, "/api/packages/availability?slug=weekly-notes", nil)
	r = r.WithContext(context.WithValue(r.Context(), actorCtxKey{}, packageActor()))
	s.writePackageAvailability(rec, r, svc)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	body := decodePackageJSON(t, rec)
	if body["available"] != false || body["slug"] != "weekly-notes" {
		t.Fatalf("availability = %v", body)
	}
	suggestions := asSlice(body["suggestions"])
	if len(suggestions) == 0 || suggestions[0] != "weekly-notes-2" {
		t.Fatalf("suggestions = %v", body["suggestions"])
	}
	if reason, _ := body["reason"].(string); !strings.Contains(reason, "占用") {
		t.Fatalf("reason = %v", body["reason"])
	}

	// 保留名。
	rec = httptest.NewRecorder()
	r = httptest.NewRequest(http.MethodGet, "/api/packages/availability?slug=admin", nil)
	r = r.WithContext(context.WithValue(r.Context(), actorCtxKey{}, packageActor()))
	s.writePackageAvailability(rec, r, svc)
	body = decodePackageJSON(t, rec)
	if body["available"] != false || !strings.Contains(body["reason"].(string), "保留名") {
		t.Fatalf("保留名结果 = %v", body)
	}

	// 中文标题自动生成并标 generated。
	rec = httptest.NewRecorder()
	r = httptest.NewRequest(http.MethodGet, "/api/packages/availability?slug=%E5%91%A8%E6%8A%A5%E9%80%9F%E5%86%99", nil)
	r = r.WithContext(context.WithValue(r.Context(), actorCtxKey{}, packageActor()))
	s.writePackageAvailability(rec, r, svc)
	body = decodePackageJSON(t, rec)
	if body["generated"] != true || body["slug"] != "zhou-bao-su-xie" || body["available"] != true {
		t.Fatalf("中文标题可用性 = %v", body)
	}
	if body["normalized"] != "zhou-bao-su-xie" {
		t.Fatalf("normalized = %v", body["normalized"])
	}

	// 空 slug → 400。
	rec = httptest.NewRecorder()
	r = httptest.NewRequest(http.MethodGet, "/api/packages/availability", nil)
	r = r.WithContext(context.WithValue(r.Context(), actorCtxKey{}, packageActor()))
	s.writePackageAvailability(rec, r, svc)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("空 slug 应 400，got %d", rec.Code)
	}
}

// ---------- dist ----------

func TestPackageDistHandler(t *testing.T) {
	repo := newPackageFixture()
	svc := packages.NewWithRepository(repo)
	s := newPackageTestServer("410")
	mem := storage.NewMemory()
	key, ok := storage.BlobKey("sha256:" + fakeDistHex)
	if !ok {
		t.Fatalf("BlobKey 构造失败")
	}
	if err := mem.Put(context.Background(), key, fakeTarball, "application/gzip"); err != nil {
		t.Fatalf("写 blob 失败：%v", err)
	}
	s.Blob = mem

	rec := httptest.NewRecorder()
	s.writePackageDist(rec, packageRequest("/api/packages/linjian/weekly-notes/1.2.0/dist", "linjian", "weekly-notes", "1.2.0", nil), svc)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/gzip" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "linjian-weekly-notes-1.2.0.tgz") {
		t.Fatalf("Content-Disposition = %q", cd)
	}
	if body := rec.Body.Bytes(); len(body) != len(fakeTarball) || string(body) != string(fakeTarball) {
		t.Fatalf("tarball 字节不一致：%d", len(body))
	}
	if etag := rec.Header().Get("ETag"); etag != "\"sha256:"+fakeDistHex+"\"" {
		t.Fatalf("ETag = %q", etag)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=60, must-revalidate" {
		t.Fatalf("公开 dist Cache-Control = %q", cc)
	}
	if rec.Header().Get("Content-Length") == "" {
		t.Fatalf("缺少 Content-Length")
	}

	// 别名命中 → 308 且 Location 指向 canonical dist。
	repo = newPackageFixture()
	// 保留目标作品供 P1-13 可读性检查；old-name 本身不在 works 中，仍走别名。
	svc = packages.NewWithRepository(repo)
	rec = httptest.NewRecorder()
	s.writePackageDist(rec, packageRequest("/api/packages/linjian/old-name/1.2.0/dist", "linjian", "old-name", "1.2.0", nil), svc)
	if rec.Code != http.StatusPermanentRedirect {
		t.Fatalf("别名 dist status = %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/api/packages/linjian/weekly-notes/1.2.0/dist" {
		t.Fatalf("Location = %q", loc)
	}
}

func TestPackageDistErrors(t *testing.T) {
	// 版本未生成确定性 tarball（ver_2 无 dist）→ 404 version_not_found。
	svc := packages.NewWithRepository(newPackageFixture())
	s := newPackageTestServer("410")
	s.Blob = storage.NewMemory()
	rec := httptest.NewRecorder()
	s.writePackageDist(rec, packageRequest("/api/packages/linjian/weekly-notes/1.3.0-rc.1/dist", "linjian", "weekly-notes", "1.3.0-rc.1", nil), svc)
	if rec.Code != http.StatusNotFound || packageErrorCode(t, rec) != packages.CodeVersionNotFound {
		t.Fatalf("无 dist 版本应 404 version_not_found：%d %s", rec.Code, rec.Body.String())
	}

	// blob 缺失 → 500 internal（不返回伪造内容）。
	rec = httptest.NewRecorder()
	s.writePackageDist(rec, packageRequest("/api/packages/linjian/weekly-notes/1.2.0/dist", "linjian", "weekly-notes", "1.2.0", nil), svc)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("blob 缺失应 500，got %d", rec.Code)
	}

	// 私有作品匿名 → 404，不泄露存在性。
	repo := newPackageFixture()
	repo.works[0].Visibility = "private"
	svc = packages.NewWithRepository(repo)
	mem := storage.NewMemory()
	key, _ := storage.BlobKey("sha256:" + fakeDistHex)
	_ = mem.Put(context.Background(), key, fakeTarball, "application/gzip")
	s = newPackageTestServer("410")
	s.Blob = mem
	rec = httptest.NewRecorder()
	s.writePackageDist(rec, packageRequest("/api/packages/linjian/weekly-notes/1.2.0/dist", "linjian", "weekly-notes", "1.2.0", nil), svc)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("私有作品 dist 应 404，got %d", rec.Code)
	}
}

// ---------- P0-02 分发策略（CanDistribute） ----------

func memBlobForFixture(t *testing.T) *storage.Memory {
	t.Helper()
	mem := storage.NewMemory()
	key, ok := storage.BlobKey("sha256:" + fakeDistHex)
	if !ok {
		t.Fatalf("BlobKey 构造失败")
	}
	if err := mem.Put(context.Background(), key, fakeTarball, "application/gzip"); err != nil {
		t.Fatalf("写 blob 失败：%v", err)
	}
	return mem
}

func TestPackageDistDistributionPolicy(t *testing.T) {
	distReq := func() *http.Request {
		return packageRequest("/api/packages/linjian/weekly-notes/1.2.0/dist", "linjian", "weekly-notes", "1.2.0", nil)
	}
	base := func() *fakePackageRepo { return newPackageFixture() }
	cases := []struct {
		name      string
		mutate    func(*fakePackageRepo)
		actor     *auth.Actor
		conf      string
		wantCode  int
		wantErr   string
		wantCache string
	}{
		{
			name: "公开允许下载", mutate: func(f *fakePackageRepo) {}, actor: nil,
			wantCode: 200, wantCache: "public, max-age=60, must-revalidate",
		},
		{
			name: "公开关闭下载", mutate: func(f *fakePackageRepo) { f.works[0].AllowDownload = false }, actor: nil,
			wantCode: 403, wantErr: "download_disabled", wantCache: "private, no-store",
		},
		{
			name: "私有匿名隐藏", mutate: func(f *fakePackageRepo) { f.works[0].Visibility = "private" }, actor: nil,
			wantCode: 404, wantErr: "not_found", wantCache: "private, no-store",
		},
		{
			name: "私有 owner 治理读不分发", mutate: func(f *fakePackageRepo) { f.works[0].Visibility = "private" }, actor: packageActor(),
			wantCode: 403, wantErr: "download_disabled", wantCache: "private, no-store",
		},
		{
			name: "下架 410", mutate: func(f *fakePackageRepo) { f.works[0].ModerationState = "taken_down" }, actor: nil,
			wantCode: 410, wantErr: "work_taken_down", wantCache: "private, no-store",
		},
		{
			name: "下架 owner 也不出字节", mutate: func(f *fakePackageRepo) { f.works[0].ModerationState = "taken_down" }, actor: packageActor(),
			wantCode: 410, wantErr: "work_taken_down", wantCache: "private, no-store",
		},
		{
			name: "隔离版本不可见", mutate: func(f *fakePackageRepo) { f.versions["wk_1"][0].Status = "quarantined" }, actor: nil,
			wantCode: 404, wantErr: "version_not_found",
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			repo := base()
			tt.mutate(repo)
			svc := packages.NewWithRepository(repo)
			s := newPackageTestServer("410")
			s.Blob = memBlobForFixture(t)
			rec := httptest.NewRecorder()
			s.writePackageDist(rec, packageRequest("/api/packages/linjian/weekly-notes/1.2.0/dist", "linjian", "weekly-notes", "1.2.0", tt.actor), svc)
			if rec.Code != tt.wantCode {
				t.Fatalf("HTTP %d, want %d；body=%s", rec.Code, tt.wantCode, rec.Body.String())
			}
			if tt.wantErr != "" {
				if code := packageErrorCode(t, rec); code != tt.wantErr {
					t.Fatalf("error code=%q, want %q", code, tt.wantErr)
				}
			}
			if tt.wantCache != "" {
				if cc := rec.Header().Get("Cache-Control"); cc != tt.wantCache {
					t.Fatalf("Cache-Control=%q, want %q", cc, tt.wantCache)
				}
			}
		})
	}
	distReq()
}

// ---------- licenses ----------

func TestListLicensesHandler(t *testing.T) {
	s := newPackageTestServer("410")
	rec := httptest.NewRecorder()
	s.handleListLicenses(rec, httptest.NewRequest(http.MethodGet, "/api/licenses", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := decodePackageJSON(t, rec)
	list := asSlice(body["licenses"])
	if len(list) < 12 {
		t.Fatalf("内置协议应至少 12 种，got %d", len(list))
	}
	ids := map[string]bool{}
	hasTextCount := 0
	for _, item := range list {
		entry := asMap(item)
		id, _ := entry["id"].(string)
		if id == "" || entry["name"] == "" || entry["url"] == "" {
			t.Fatalf("协议项字段不完整：%v", entry)
		}
		if entry["hasText"] == true {
			hasTextCount++
		}
		ids[id] = true
	}
	for _, want := range []string{"MIT", "Apache-2.0", "BSD-2-Clause", "GPL-3.0", "CC-BY-4.0"} {
		if !ids[want] {
			t.Fatalf("协议清单缺少 %s：%v", want, ids)
		}
	}
	if hasTextCount < 12 {
		t.Fatalf("内置全文数量不足：%d", hasTextCount)
	}
	// 不返回协议全文正文。
	if strings.Contains(rec.Body.String(), "Permission is hereby granted") {
		t.Fatalf("licenses 接口不应返回协议正文")
	}
}

// ---------- P0-04 精确版 build metadata HTTP（包解析/dist） ----------

func TestPackageBuildMetadataExactResolutionHTTP(t *testing.T) {
	firstData := []byte("first tarball")
	secondData := []byte("second tarball")
	firstHex := storage.SHA256Hex(firstData)
	secondHex := storage.SHA256Hex(secondData)
	repo := &fakePackageRepo{
		users: map[string]*model.User{"linjian": {ID: "usr_owner", Username: "linjian", DisplayName: "林见", Role: "member", Status: "active"}},
		works: []*model.Work{{
			ID: "wk_1", OwnerID: "usr_owner", Title: "Build 变体", Slug: strptr("weekly-notes"),
			Visibility: "public", ModerationState: "clear", AllowDownload: true,
			DefaultVersionID: strptr("ver_first"), LatestVersionID: strptr("ver_first"),
		}},
		versions: map[string][]model.WorkVersion{"wk_1": {
			{ID: "ver_first", WorkID: "wk_1", Semver: "1.0.0+first", Status: "published",
				Digest: "sha256:first", DistSHA256: strptr(firstHex), DistSize: i64ptr(int64(len(firstData))), DistFormat: "tgz-v1",
				License: json.RawMessage(`{"kind":"spdx","id":"MIT"}`), LicenseSource: "user",
				LegalDetection: json.RawMessage(`{}`)},
			{ID: "ver_second", WorkID: "wk_1", Semver: "1.0.0+second", Status: "published",
				Digest: "sha256:second", DistSHA256: strptr(secondHex), DistSize: i64ptr(int64(len(secondData))), DistFormat: "tgz-v1",
				License: json.RawMessage(`{"kind":"spdx","id":"MIT"}`), LicenseSource: "user",
				LegalDetection: json.RawMessage(`{}`)},
		}},
		aliases: nil,
	}
	svc := packages.NewWithRepository(repo)
	s := newPackageTestServer("410")
	mem := storage.NewMemory()
	for hexStr, data := range map[string][]byte{firstHex: firstData, secondHex: secondData} {
		key, _ := storage.BlobKey("sha256:" + hexStr)
		if err := mem.Put(context.Background(), key, data, "application/gzip"); err != nil {
			t.Fatalf("put blob: %v", err)
		}
	}
	s.Blob = mem

	resolve := func(selector string) (int, map[string]any) {
		rec := httptest.NewRecorder()
		s.writePackageResolve(rec, packageRequest("/api/packages/linjian/weekly-notes/"+selector, "linjian", "weekly-notes", selector, nil), svc)
		return rec.Code, decodePackageJSON(t, rec)
	}
	if code, body := resolve("1.0.0+first"); code != 200 || body["versionId"] != "ver_first" {
		t.Fatalf("+first 解析 = %d %v", code, body)
	}
	if code, body := resolve("v1.0.0+second"); code != 200 || body["versionId"] != "ver_second" {
		t.Fatalf("+second 解析 = %d %v", code, body)
	}
	if code, body := resolve("1.0.0"); code != 404 || asMap(body["error"])["code"] != "version_not_found" {
		t.Fatalf("无 build 多义应 404 version_not_found：%d %v", code, body)
	}
	// 两变体 dist 字节各自正确、不同。
	download := func(selector string) []byte {
		rec := httptest.NewRecorder()
		s.writePackageDist(rec, packageRequest("/api/packages/linjian/weekly-notes/"+selector+"/dist", "linjian", "weekly-notes", selector, nil), svc)
		if rec.Code != 200 {
			t.Fatalf("%s dist HTTP %d", selector, rec.Code)
		}
		return rec.Body.Bytes()
	}
	if got := download("1.0.0+first"); string(got) != string(firstData) {
		t.Fatalf("+first dist 字节错误：%q", got)
	}
	if got := download("1.0.0+second"); string(got) != string(secondData) {
		t.Fatalf("+second dist 字节错误：%q", got)
	}
	// 撤回 +first 后：精确 +first 404，+second 仍可取；无 build 仍 404。
	repo.versions["wk_1"][0].Status = "withdrawn"
	if code, body := resolve("1.0.0+first"); code != 404 || asMap(body["error"])["code"] != "version_not_found" {
		t.Fatalf("撤回后 +first 应 404：%d %v", code, body)
	}
	if code, _ := resolve("1.0.0+second"); code != 200 {
		t.Fatalf("撤回 +first 不应影响 +second：%d", code)
	}
}

// P1-13：旧 slug 308 前必须先确认目标作品可读；私有目标对匿名不得泄露存在性。
func TestPackageAliasRedirectRequiresTargetReadable(t *testing.T) {
	repo := newPackageFixture()
	repo.works[0].Visibility = "private"
	svc := packages.NewWithRepository(repo)
	s := newPackageTestServer("410")

	rec := httptest.NewRecorder()
	s.writePackageMetadata(rec, packageRequest("/api/packages/linjian/old-name", "linjian", "old-name", "", nil), svc)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("私有目标别名 metadata status = %d, want 404；body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.writePackageResolve(rec, packageRequest("/api/packages/linjian/old-name/latest", "linjian", "old-name", "latest", nil), svc)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("私有目标别名 resolve status = %d, want 404；body=%s", rec.Code, rec.Body.String())
	}
}

// P0-02：公开 metadata/resolve 用 short metadata cache；私有 owner 响应 private/no-store。
func TestPackageMetadataResolveCacheHeaders(t *testing.T) {
	repo := newPackageFixture()
	svc := packages.NewWithRepository(repo)
	s := newPackageTestServer("410")
	rec := httptest.NewRecorder()
	s.writePackageMetadata(rec, packageRequest("/api/packages/linjian/weekly-notes", "linjian", "weekly-notes", "", nil), svc)
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "public, max-age=30, must-revalidate" {
		t.Fatalf("公开 metadata status=%d cache=%q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	rec = httptest.NewRecorder()
	s.writePackageResolve(rec, packageRequest("/api/packages/linjian/weekly-notes/latest", "linjian", "weekly-notes", "latest", nil), svc)
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "public, max-age=30, must-revalidate" {
		t.Fatalf("公开 resolve status=%d cache=%q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	repo.works[0].Visibility = "private"
	rec = httptest.NewRecorder()
	s.writePackageResolve(rec, packageRequest("/api/packages/linjian/weekly-notes/latest", "linjian", "weekly-notes", "latest", packageActor()), svc)
	// 包 API 是公开面：私有作品即使 owner 也 404（治理读走 works，不走包 API）。
	if rec.Code != http.StatusNotFound || rec.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("私有 owner resolve status=%d cache=%q", rec.Code, rec.Header().Get("Cache-Control"))
	}
}
