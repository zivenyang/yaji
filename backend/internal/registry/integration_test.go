package registry_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"yaji/internal/artifacts"
	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/dist"
	"yaji/internal/ids"
	"yaji/internal/model"
	"yaji/internal/registry"
	"yaji/internal/storage"
)

// 集成测试需要真实 PostgreSQL 与 S3 兼容对象存储，与 api 包集成测试共用环境变量；
// 使用独立 schema（search_path）隔离，避免与 api 包的 TRUNCATE 互相干扰。
func newIsolatedStore(t *testing.T) *db.Store {
	t.Helper()
	dbURL := strings.TrimSpace(os.Getenv("YAJI_TEST_DATABASE_URL"))
	if dbURL == "" || strings.TrimSpace(os.Getenv("YAJI_TEST_S3_ENDPOINT")) == "" {
		t.Skip("集成测试需要 YAJI_TEST_DATABASE_URL 与 YAJI_TEST_S3_ENDPOINT；缺少环境时跳过（不冒充通过）")
	}
	ctx := context.Background()
	schema := "registry_it"
	adminCfg, err := pgxpool.ParseConfig(dbURL)
	if err != nil {
		t.Fatalf("解析测试数据库 DSN 失败: %v", err)
	}
	adminPool, err := pgxpool.NewWithConfig(ctx, adminCfg)
	if err != nil {
		t.Fatalf("连接测试数据库失败: %v", err)
	}
	defer adminPool.Close()
	for _, stmt := range []string{
		`drop schema if exists ` + schema + ` cascade`,
		`create schema ` + schema,
	} {
		if _, err := adminPool.Exec(ctx, stmt); err != nil {
			t.Fatalf("准备隔离 schema 失败: %v", err)
		}
	}
	cfg, err := pgxpool.ParseConfig(dbURL)
	if err != nil {
		t.Fatalf("解析测试数据库 DSN 失败: %v", err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("连接隔离 schema 失败: %v", err)
	}
	store := &db.Store{Pool: pool}
	if err := db.Migrate(ctx, store); err != nil {
		pool.Close()
		t.Fatalf("在隔离 schema 执行迁移失败: %v", err)
	}
	t.Cleanup(func() {
		pool.Close()
		cleanupCfg, err := pgxpool.ParseConfig(dbURL)
		if err != nil {
			return
		}
		cleanupPool, err := pgxpool.NewWithConfig(context.Background(), cleanupCfg)
		if err != nil {
			return
		}
		defer cleanupPool.Close()
		_, _ = cleanupPool.Exec(context.Background(), `drop schema if exists `+schema+` cascade`)
	})
	return store
}

func newTestBlob(t *testing.T) *storage.S3 {
	t.Helper()
	endpoint := strings.TrimSpace(os.Getenv("YAJI_TEST_S3_ENDPOINT"))
	blob, err := storage.NewS3(context.Background(), endpoint,
		os.Getenv("YAJI_TEST_S3_ACCESS_KEY"), os.Getenv("YAJI_TEST_S3_SECRET_KEY"),
		os.Getenv("YAJI_TEST_S3_BUCKET"), os.Getenv("YAJI_TEST_S3_REGION"))
	if err != nil {
		t.Fatalf("初始化测试对象存储失败: %v", err)
	}
	if err := blob.EnsureBucket(context.Background()); err != nil {
		t.Fatalf("准备测试 bucket 失败: %v", err)
	}
	return blob
}

// fixture 是一次测试的包/版本数据。
type fixture struct {
	store   *db.Store
	blob    *storage.S3
	service *registry.Service
	server  *httptest.Server
	cfg     *config.Config
	user    *model.User
	work    *model.Work
	version *model.WorkVersion
	files   []model.FileMeta
	content map[string][]byte
	nonce   string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	store := newIsolatedStore(t)
	blob := newTestBlob(t)
	cfg := &config.Config{
		InstanceID: "yaji-test", PublicOrigin: "http://registry.test",
		TakedownPublicStatus: "410", PublishReview: "auto",
	}
	service := registry.New(cfg, store, blob)
	mux := http.NewServeMux()
	service.Register(mux)
	service.RegisterPackageRoutes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	ctx := context.Background()
	nonce := strings.TrimPrefix(ids.New("t"), "t_")
	f := &fixture{store: store, blob: blob, service: service, server: srv, cfg: cfg, nonce: nonce}
	userID := "usr_reg_" + nonce
	workID := "wk_reg_" + nonce
	versionID := "ver_reg_" + nonce
	username := "reg" + nonce
	slug := "weekly-" + nonce
	now := time.Now().UTC()
	if _, err := store.Exec(ctx, `insert into users(id,username,display_name,issuer,subject,role,status,created_at,updated_at)
		values($1,$2,'集成测试','https://test.invalid',gen_random_uuid(),'member','active',$3,$3)`, userID, username, now); err != nil {
		t.Fatalf("插入测试用户失败: %v", err)
	}
	if _, err := store.Exec(ctx, `insert into works(id,owner_id,title,kind,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,published_at,created_at,updated_at,slug,kind_source,issues_visibility)
		values($1,$2,'集成测试作品','doc','集成测试','public',true,false,'{}','','','',1,true,$3,$3,$3,$4,'auto','public')`,
		workID, userID, now, slug); err != nil {
		t.Fatalf("插入测试作品失败: %v", err)
	}

	content := map[string][]byte{
		"SKILL.md":             []byte("# 集成测试技能\n\nnonce=" + nonce + "\n"),
		"references/format.md": []byte("# 格式 " + nonce + "\n"),
	}
	files := make([]model.FileMeta, 0, len(content))
	distFiles := make([]dist.File, 0, len(content))
	for _, p := range []string{"SKILL.md", "references/format.md"} {
		data := content[p]
		sum := sha256.Sum256(data)
		files = append(files, model.FileMeta{
			Path: p, Size: int64(len(data)),
			SHA256: "sha256:" + hex.EncodeToString(sum[:]), ContentType: artifacts.ContentTypeFor(p),
		})
		distFiles = append(distFiles, dist.File{Path: p, Data: data})
	}
	filesJSON, _ := json.Marshal(files)
	if _, err := store.Exec(ctx, `insert into work_versions(id,work_id,semver,notes,status,digest,format_check,source_type,source_label,files,license,license_source,copyright,created_at,published_at)
		values($1,$2,'1.0.0','集成测试','published',$3,'passed','upload','本地上传',$4,$5,'user',$6,$7,$7)`,
		versionID, workID, "sha256:"+strings.Repeat("d", 64), []byte(filesJSON),
		[]byte(`{"kind":"spdx","id":"MIT","name":"MIT License"}`), []byte(`{"holder":"林见","years":"2020-2026"}`), now); err != nil {
		t.Fatalf("插入测试版本失败: %v", err)
	}
	if _, err := store.Exec(ctx, `update works set default_version_id=$2, latest_version_id=$2 where id=$1`, workID, versionID); err != nil {
		t.Fatalf("写入默认版本指针失败: %v", err)
	}
	work, err := db.One[model.Work](ctx, store, `select * from works where id=$1`, workID)
	if err != nil {
		t.Fatalf("读取测试作品失败: %v", err)
	}
	version, err := db.One[model.WorkVersion](ctx, store, `select * from work_versions where id=$1`, versionID)
	if err != nil {
		t.Fatalf("读取测试版本失败: %v", err)
	}
	user, err := db.One[model.User](ctx, store, `select * from users where id=$1`, userID)
	if err != nil {
		t.Fatalf("读取测试用户失败: %v", err)
	}
	f.work, f.version, f.user, f.files, f.content = work, version, user, files, content
	f.persistVersion(t, versionID, distFiles)
	f.work, _ = db.One[model.Work](ctx, store, `select * from works where id=$1`, workID)
	f.version, _ = db.One[model.WorkVersion](ctx, store, `select * from work_versions where id=$1`, versionID)
	return f
}

// persistVersion 在事务内生成确定性分发产物，并登记测试清理。
func (f *fixture) persistVersion(t *testing.T, versionID string, files []dist.File) {
	t.Helper()
	ctx := context.Background()
	version, err := db.One[model.WorkVersion](ctx, f.store, `select * from work_versions where id=$1`, versionID)
	if err != nil {
		t.Fatalf("读取版本失败: %v", err)
	}
	var built *registry.VersionArtifacts
	if err := f.store.InTransaction(ctx, func(txCtx context.Context) error {
		var perr error
		built, perr = f.service.PersistVersionArtifacts(txCtx, f.store, f.work, version, files)
		return perr
	}); err != nil {
		t.Fatalf("生成确定性分发产物失败: %v", err)
	}
	if built == nil || built.DistSHA256 == "" || built.ManifestSHA256 == "" {
		t.Fatal("PersistVersionArtifacts 未返回完整产物")
	}
	digests := []string{built.DistSHA256, built.ManifestSHA256}
	for _, f := range files {
		digests = append(digests, "sha256:"+storage.SHA256Hex(f.Data))
	}
	f.cleanupArtifacts(t, digests)
}

// cleanupArtifacts 删除测试写入的 blob 行与对象，避免污染共享测试 bucket。
func (f *fixture) cleanupArtifacts(t *testing.T, digests []string) {
	t.Helper()
	t.Cleanup(func() {
		for _, digest := range digests {
			if key, ok := storage.BlobKey(digest); ok {
				_ = f.blob.Delete(context.Background(), key)
			}
			if key, ok := storage.ManifestKey(digest); ok {
				_ = f.blob.Delete(context.Background(), key)
			}
			_, _ = f.store.Exec(context.Background(), `delete from blobs where sha256=$1`, digest)
		}
	})
}

func (f *fixture) get(t *testing.T, path string, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, f.server.URL+path, nil)
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("请求 %s 失败: %v", path, err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, body
}

func (f *fixture) pkgPath() string {
	return "/api/registry/packages/" + f.user.Username + "/" + *f.work.Slug
}

func TestRegistryIntegrationPackumentManifestDistFiles(t *testing.T) {
	f := newFixture(t)

	resp, body := f.get(t, "/api/registry/.well-known", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf(".well-known 状态=%d body=%s", resp.StatusCode, body)
	}
	var wk map[string]any
	if err := json.Unmarshal(body, &wk); err != nil || wk["protocol"] != "1" {
		t.Fatalf(".well-known 内容不正确: %s", body)
	}

	resp, body = f.get(t, f.pkgPath(), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("packument 状态=%d body=%s", resp.StatusCode, body)
	}
	if resp.Header.Get("X-Yaji-Protocol") != "1" {
		t.Fatal("packument 缺少 X-Yaji-Protocol")
	}
	var packument registry.Packument
	if err := json.Unmarshal(body, &packument); err != nil {
		t.Fatalf("解析 packument 失败: %v", err)
	}
	if packument.Package != "@"+f.user.Username+"/"+*f.work.Slug {
		t.Fatalf("package 名不正确: %s", packument.Package)
	}
	if packument.DistTags["latest"] != "1.0.0" {
		t.Fatalf("distTags.latest=%v", packument.DistTags)
	}
	if len(packument.Versions) != 1 || packument.Versions[0].Dist == nil {
		t.Fatalf("versions 不正确: %+v", packument.Versions)
	}
	if packument.Versions[0].Dist.SHA256 != *f.version.DistSHA256 {
		t.Fatalf("packument dist.sha256=%s，期望 %s", packument.Versions[0].Dist.SHA256, *f.version.DistSHA256)
	}
	if !packument.Versions[0].IsDefault || !packument.Versions[0].IsLatest {
		t.Fatal("唯一版本应同时是 default 与 latest")
	}
	var license map[string]string
	if err := json.Unmarshal(packument.License, &license); err != nil ||
		license["kind"] != "spdx" || license["id"] != "MIT" || license["name"] != "MIT License" {
		t.Fatalf("license 快照不正确: %s", packument.License)
	}

	resp, body = f.get(t, f.pkgPath()+"/latest", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("manifest 状态=%d body=%s", resp.StatusCode, body)
	}
	manifestSum := sha256.Sum256(body)
	if "sha256:"+hex.EncodeToString(manifestSum[:]) != *f.version.ManifestSHA256 {
		t.Fatal("manifest 摘要与 manifest_sha256 不一致")
	}
	var manifest map[string]any
	if err := json.Unmarshal(body, &manifest); err != nil {
		t.Fatalf("解析 manifest: %v", err)
	}
	if manifest["schema"] != "yaji/package-manifest/v1" || manifest["package"] != "@"+f.user.Username+"/"+*f.work.Slug {
		t.Fatalf("manifest 元数据不正确: %v", manifest)
	}
	distObj, _ := manifest["dist"].(map[string]any)
	if distObj["sha256"] != *f.version.DistSHA256 {
		t.Fatalf("manifest dist.sha256=%v，期望 %s", distObj["sha256"], *f.version.DistSHA256)
	}
	etag := resp.Header.Get("ETag")
	if etag == "" {
		t.Fatal("manifest 缺少 ETag")
	}
	if resp, _ := f.get(t, f.pkgPath()+"/latest", map[string]string{"If-None-Match": etag}); resp.StatusCode != http.StatusNotModified {
		t.Fatalf("manifest 条件请求应 304，实际 %d", resp.StatusCode)
	}

	resp, body = f.get(t, f.pkgPath()+"/1.0.0/dist", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dist 状态=%d body=%s", resp.StatusCode, body)
	}
	distSum := sha256.Sum256(body)
	if hex.EncodeToString(distSum[:]) != strings.TrimPrefix(*f.version.DistSHA256, "sha256:") {
		t.Fatal("dist 字节 SHA-256 与 dist_sha256 不一致")
	}
	if int64(len(body)) != *f.version.DistSize {
		t.Fatalf("dist 大小=%d，期望 %d", len(body), *f.version.DistSize)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "gzip") {
		t.Fatalf("dist Content-Type=%q", ct)
	}

	resp, body = f.get(t, f.pkgPath()+"/1.0.0/files/SKILL.md", nil)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, f.content["SKILL.md"]) {
		t.Fatalf("文件读取失败: %d %q", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "markdown") {
		t.Fatalf("文件 Content-Type=%q", ct)
	}

	resp, body = f.get(t, "/api/packages/"+f.user.Username+"/"+*f.work.Slug, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/api/packages 元数据状态=%d body=%s", resp.StatusCode, body)
	}
	resp, body = f.get(t, "/api/packages/"+f.user.Username+"/"+*f.work.Slug+"/latest", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/api/packages 解析状态=%d body=%s", resp.StatusCode, body)
	}
	var resolved registry.PackageResolve
	if err := json.Unmarshal(body, &resolved); err != nil || resolved.VersionID != f.version.ID {
		t.Fatalf("解析结果不正确: %s", body)
	}
	if !strings.HasPrefix(resolved.Integrity, "sha256-") || resolved.TarballURL == "" {
		t.Fatalf("integrity/tarballUrl 不正确: %+v", resolved)
	}
}

func TestRegistryIntegrationVisibilityAndAlias(t *testing.T) {
	f := newFixture(t)

	if _, err := f.store.Exec(context.Background(), `update works set visibility='private', issues_visibility='internal' where id=$1`, f.work.ID); err != nil {
		t.Fatalf("转私失败: %v", err)
	}
	if resp, _ := f.get(t, f.pkgPath(), nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("私有包应 404，实际 %d", resp.StatusCode)
	}
	if _, err := f.store.Exec(context.Background(), `update works set visibility='public', issues_visibility='public' where id=$1`, f.work.ID); err != nil {
		t.Fatalf("恢复公开失败: %v", err)
	}

	now := time.Now().UTC()
	if _, err := f.store.Exec(context.Background(), `insert into work_moderation_actions(id,work_id,scope,action,category,reason_internal,reason_public,actor_id,created_at)
		values($1,$2,'work','takedown','malware','集成测试','测试下架',$3,$4)`,
		"wma_"+f.nonce, f.work.ID, f.user.ID, now); err != nil {
		t.Fatalf("插入治理动作失败: %v", err)
	}
	if _, err := f.store.Exec(context.Background(), `update works set moderation_state='taken_down', taken_down_at=$2, takedown_action_id=$3 where id=$1`,
		f.work.ID, now, "wma_"+f.nonce); err != nil {
		t.Fatalf("下架失败: %v", err)
	}
	if resp, _ := f.get(t, f.pkgPath(), nil); resp.StatusCode != http.StatusGone {
		t.Fatalf("下架包应 410，实际 %d", resp.StatusCode)
	}
	if resp, _ := f.get(t, f.pkgPath()+"/1.0.0/dist", nil); resp.StatusCode != http.StatusGone {
		t.Fatalf("下架包 dist 应 410，实际 %d", resp.StatusCode)
	}
	if _, err := f.store.Exec(context.Background(), `update works set moderation_state='clear', taken_down_at=null, takedown_action_id=null where id=$1`, f.work.ID); err != nil {
		t.Fatalf("恢复失败: %v", err)
	}

	oldSlug := "old-" + f.nonce
	if _, err := f.store.Exec(context.Background(), `insert into work_slug_aliases(owner_id,old_slug,work_id,created_at,expires_at)
		values($1,$2,$3,now(),now()+interval '1 day')`, f.user.ID, oldSlug, f.work.ID); err != nil {
		t.Fatalf("插入别名失败: %v", err)
	}
	resp, body := f.get(t, "/api/registry/packages/"+f.user.Username+"/"+oldSlug, nil)
	if resp.StatusCode != http.StatusPermanentRedirect {
		t.Fatalf("旧 slug 应 308，实际 %d body=%s", resp.StatusCode, body)
	}
	if loc := resp.Header.Get("Location"); !strings.Contains(loc, f.user.Username) || !strings.Contains(loc, *f.work.Slug) {
		t.Fatalf("别名重定向 Location 不正确: %s", loc)
	}
}

func TestRegistryPersistIdempotentAndBlobRefCount(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	readRef := func() int64 {
		t.Helper()
		var n int64
		if err := f.store.QueryRow(ctx, `select ref_count from blobs where sha256=$1`, *f.version.DistSHA256).Scan(&n); err != nil {
			t.Fatalf("读取 tarball 引用计数失败: %v", err)
		}
		return n
	}
	if got := readRef(); got != 1 {
		t.Fatalf("tarball 引用计数=%d，期望 1", got)
	}
	distFiles := make([]dist.File, 0, len(f.files))
	for _, p := range []string{"SKILL.md", "references/format.md"} {
		distFiles = append(distFiles, dist.File{Path: p, Data: f.content[p]})
	}
	// 已落库版本重复调用：摘要一致 => 幂等，不重复累加引用。
	if err := f.store.InTransaction(ctx, func(txCtx context.Context) error {
		_, perr := f.service.PersistVersionArtifacts(txCtx, f.store, f.work, f.version, distFiles)
		return perr
	}); err != nil {
		t.Fatalf("幂等重试失败: %v", err)
	}
	if got := readRef(); got != 1 {
		t.Fatalf("幂等重试后引用计数=%d，期望保持 1", got)
	}

	// 第二个版本引用同一组文件：tarball 字节相同，dist 引用计数应 +1。
	versionID := "ver_reg2_" + f.nonce
	filesJSON, _ := json.Marshal(f.files)
	now := time.Now().UTC()
	if _, err := f.store.Exec(ctx, `insert into work_versions(id,work_id,semver,notes,status,digest,format_check,source_type,source_label,files,created_at,published_at)
		values($1,$2,'1.0.1','第二版本','published',$3,'passed','upload','本地上传',$4,$5,$5)`,
		versionID, f.work.ID, "sha256:"+strings.Repeat("e", 64), []byte(filesJSON), now); err != nil {
		t.Fatalf("插入第二版本失败: %v", err)
	}
	f.persistVersion(t, versionID, distFiles)
	if got := readRef(); got != 2 {
		t.Fatalf("第二版本落库后 tarball 引用计数=%d，期望 2", got)
	}
}

func TestRegistryLegacyMigrationDryRunAndApply(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	nonce := f.nonce
	versionID := "ver_legacy_" + nonce
	fileData := []byte("# 旧版文件 " + nonce + "\n")
	sum := sha256.Sum256(fileData)
	meta := model.FileMeta{Path: "OLD.md", Size: int64(len(fileData)), SHA256: "sha256:" + hex.EncodeToString(sum[:]), ContentType: "text/markdown; charset=utf-8"}
	filesJSON, _ := json.Marshal([]model.FileMeta{meta})
	now := time.Now().UTC()
	if _, err := f.store.Exec(ctx, `insert into work_versions(id,work_id,semver,notes,status,digest,format_check,source_type,source_label,files,created_at,published_at)
		values($1,$2,'0.9.0','旧版本','published',$3,'passed','upload','本地上传',$4,$5,$5)`,
		versionID, f.work.ID, "sha256:"+strings.Repeat("f", 64), []byte(filesJSON), now); err != nil {
		t.Fatalf("插入旧版本失败: %v", err)
	}
	if err := f.blob.Put(ctx, storage.PackageKey(versionID), []byte("legacy-package-bytes"), "application/octet-stream"); err != nil {
		t.Fatalf("写入旧包对象失败: %v", err)
	}
	if err := f.blob.Put(ctx, storage.FileKey(versionID, meta.Path), fileData, meta.ContentType); err != nil {
		t.Fatalf("写入旧文件对象失败: %v", err)
	}
	t.Cleanup(func() {
		_ = f.blob.Delete(context.Background(), storage.PackageKey(versionID))
		_ = f.blob.Delete(context.Background(), storage.FileKey(versionID, meta.Path))
		if key, ok := storage.BlobKey(meta.SHA256); ok {
			_ = f.blob.Delete(context.Background(), key)
		}
		_, _ = f.store.Exec(context.Background(), `delete from blobs where sha256=$1`, meta.SHA256)
	})

	report, err := f.service.MigrateLegacyVersion(ctx, versionID, true)
	if err != nil {
		t.Fatalf("dry-run 迁移失败: %v", err)
	}
	if report.DistSHA256 == "" || report.ManifestSHA256 == "" || len(report.LegacyKeys) != 2 || report.FileCount != 1 {
		t.Fatalf("dry-run 报告不完整: %+v", report)
	}
	version, _ := db.One[model.WorkVersion](ctx, f.store, `select * from work_versions where id=$1`, versionID)
	if version.DistSHA256 != nil {
		t.Fatal("dry-run 不应写数据库")
	}
	if _, err := f.blob.Get(ctx, storage.PackageKey(versionID)); err != nil {
		t.Fatalf("dry-run 不应删除旧对象: %v", err)
	}

	report, err = f.service.MigrateLegacyVersion(ctx, versionID, false)
	if err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	version, _ = db.One[model.WorkVersion](ctx, f.store, `select * from work_versions where id=$1`, versionID)
	if version.DistSHA256 == nil || *version.DistSHA256 != report.DistSHA256 || version.ManifestSHA256 == nil {
		t.Fatalf("迁移后 dist 字段未回填: %+v", version)
	}
	if _, err := f.blob.Get(ctx, storage.PackageKey(versionID)); err == nil {
		t.Fatal("迁移后旧包对象应被删除")
	}
	if _, err := f.blob.Get(ctx, storage.FileKey(versionID, meta.Path)); err == nil {
		t.Fatal("迁移后旧文件对象应被删除")
	}
	if _, err := f.service.MigrateLegacyVersion(ctx, versionID, false); err != nil {
		t.Fatalf("二次迁移应幂等: %v", err)
	}
	if key, ok := storage.BlobKey(report.DistSHA256); ok {
		_ = f.blob.Delete(ctx, key)
	}
	if key, ok := storage.ManifestKey(report.ManifestSHA256); ok {
		_ = f.blob.Delete(ctx, key)
	}
	_, _ = f.store.Exec(ctx, `delete from blobs where sha256=$1 or sha256=$2`, report.DistSHA256, report.ManifestSHA256)
}

func TestRegistryGarbageCollectDryRun(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	orphan := []byte("orphan-blob-" + f.nonce)
	ref, err := f.service.Blobs.Put(ctx, nil, orphan, "text/plain")
	if err != nil {
		t.Fatalf("写入孤儿 blob 失败: %v", err)
	}
	if _, err := f.store.Exec(ctx, `insert into blobs(sha256,size,content_type,ref_count,created_at)
		values($1,$2,'text/plain',0,now()-interval '2 day')`, ref.SHA256, ref.Size); err != nil {
		t.Fatalf("插入无引用 blob 记录失败: %v", err)
	}
	candidates, err := f.service.Blobs.GC(ctx, true, 24*time.Hour, 100)
	if err != nil {
		t.Fatalf("GC dry-run 失败: %v", err)
	}
	found := false
	for _, d := range candidates {
		if d == ref.SHA256 {
			found = true
		}
	}
	if !found {
		t.Fatalf("GC dry-run 应列出孤儿 blob %s，实际 %v", ref.SHA256, candidates)
	}
	if key, ok := storage.BlobKey(ref.SHA256); ok {
		if _, err := f.blob.Get(ctx, key); err != nil {
			t.Fatal("dry-run 不应删除对象")
		}
	}
	removed, err := f.service.Blobs.GC(ctx, false, 24*time.Hour, 100)
	if err != nil || len(removed) == 0 {
		t.Fatalf("GC 执行失败: %v %v", removed, err)
	}
}

// R-04：旧对象字节与 version.Files 元数据不一致时必须失败：不生成 dist、不删旧对象、不新增 blob 引用。
func TestRegistryLegacyMigrationRejectsMetaMismatch(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	expected := []byte("# expected " + f.nonce + "\n")
	actual := []byte("# tampered " + f.nonce + "!!\n") // 与元数据 size/sha 均不一致
	sum := sha256.Sum256(expected)
	meta := model.FileMeta{
		Path: "README.md", Size: int64(len(expected)),
		SHA256: "sha256:" + hex.EncodeToString(sum[:]), ContentType: "text/markdown; charset=utf-8",
	}
	filesJSON, _ := json.Marshal([]model.FileMeta{meta})
	versionID := "ver_corrupt_" + f.nonce
	now := time.Now().UTC()
	if _, err := f.store.Exec(ctx, `insert into work_versions(id,work_id,semver,notes,status,digest,format_check,source_type,source_label,files,created_at,published_at)
		values($1,$2,'1.0.9','损坏夹具','published',$3,'passed','upload','本地上传',$4,$5,$5)`,
		versionID, f.work.ID, "sha256:"+strings.Repeat("9", 64), []byte(filesJSON), now); err != nil {
		t.Fatalf("插入损坏版本失败: %v", err)
	}
	if err := f.blob.Put(ctx, storage.PackageKey(versionID), []byte("legacy-package"), "application/octet-stream"); err != nil {
		t.Fatalf("写入旧包对象失败: %v", err)
	}
	if err := f.blob.Put(ctx, storage.FileKey(versionID, meta.Path), actual, meta.ContentType); err != nil {
		t.Fatalf("写入旧文件对象失败: %v", err)
	}
	t.Cleanup(func() {
		_ = f.blob.Delete(context.Background(), storage.PackageKey(versionID))
		_ = f.blob.Delete(context.Background(), storage.FileKey(versionID, meta.Path))
	})
	var before int64
	if err := f.store.QueryRow(ctx, `select count(*) from blobs`).Scan(&before); err != nil {
		t.Fatalf("读取 blobs 计数失败: %v", err)
	}
	_, err := f.service.MigrateLegacyVersion(ctx, versionID, false)
	if err == nil || !errors.Is(err, registry.ErrLegacyFileMismatch) {
		t.Fatalf("元数据与字节不一致应返回 ErrLegacyFileMismatch，实际 %v", err)
	}
	version, _ := db.One[model.WorkVersion](ctx, f.store, `select * from work_versions where id=$1`, versionID)
	if version.DistSHA256 != nil || version.ManifestSHA256 != nil || version.DistSize != nil {
		t.Fatalf("校验失败时不得写入 dist: %+v", version)
	}
	// 旧对象必须保留，blobs 不得新增引用。
	if _, err := f.blob.Get(ctx, storage.PackageKey(versionID)); err != nil {
		t.Fatalf("校验失败时旧包对象应保留: %v", err)
	}
	if _, err := f.blob.Get(ctx, storage.FileKey(versionID, meta.Path)); err != nil {
		t.Fatalf("校验失败时旧文件对象应保留: %v", err)
	}
	var after int64
	if err := f.store.QueryRow(ctx, `select count(*) from blobs`).Scan(&after); err != nil {
		t.Fatalf("读取 blobs 计数失败: %v", err)
	}
	if after != before {
		t.Fatalf("校验失败时不应新增 blobs 引用: before=%d after=%d", before, after)
	}
}

// R-08：PendingPurgeCount 与 GC 同口径（ref_count<=0 且超过 DefaultGCGrace）。
func TestRegistryPendingPurgeCount(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	oldDigest := "sha256:" + strings.Repeat("1", 64)
	freshDigest := "sha256:" + strings.Repeat("2", 64)
	refDigest := "sha256:" + strings.Repeat("3", 64)
	if _, err := f.store.Exec(ctx, `insert into blobs(sha256,size,content_type,ref_count,created_at) values
		($1,1,'text/plain',0,now()-interval '2 day'),
		($2,1,'text/plain',0,now()),
		($3,1,'text/plain',1,now()-interval '2 day')`,
		oldDigest, freshDigest, refDigest); err != nil {
		t.Fatalf("插入 blob 夹具失败: %v", err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Exec(context.Background(), `delete from blobs where sha256 = any($1)`, []string{oldDigest, freshDigest, refDigest})
	})
	count, err := f.service.Blobs.PendingPurgeCount(ctx, registry.DefaultGCGrace)
	if err != nil {
		t.Fatalf("PendingPurgeCount 失败: %v", err)
	}
	var want int64
	if err := f.store.QueryRow(ctx, `select count(*) from blobs where ref_count<=0 and created_at < now()-interval '24 hour'`).Scan(&want); err != nil {
		t.Fatalf("读取期望计数失败: %v", err)
	}
	if count != want {
		t.Fatalf("PendingPurgeCount=%d，期望与 GC 同口径 %d", count, want)
	}
	// 老的无引用对象必须在候选内，新鲜/有引用对象不在。
	var hasOld, hasFresh bool
	rows, err := f.store.Query(ctx, `select sha256 from blobs where ref_count<=0 and created_at < now()-interval '24 hour'`)
	if err != nil {
		t.Fatalf("查询候选失败: %v", err)
	}
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			rows.Close()
			t.Fatalf("scan: %v", err)
		}
		if d == oldDigest {
			hasOld = true
		}
		if d == freshDigest {
			hasFresh = true
		}
	}
	rows.Close()
	if !hasOld || hasFresh {
		t.Fatalf("候选集合不正确: old=%v fresh=%v", hasOld, hasFresh)
	}
}
