package migrate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/ids"
	"yaji/internal/model"
	"yaji/internal/storage"
	migrations "yaji/migrations"
)

// newIsolatedStore 在测试数据库中创建独立 schema 并返回指向它的 Store，
// 避免与 api 包集成测试的 TRUNCATE 互相干扰。未配置测试数据库时跳过。
func newIsolatedStore(t *testing.T, schema string) *db.Store {
	t.Helper()
	dbURL := strings.TrimSpace(os.Getenv("YAJI_TEST_DATABASE_URL"))
	if dbURL == "" {
		t.Skip("集成测试需要 YAJI_TEST_DATABASE_URL；缺少环境时跳过（不冒充通过）")
	}
	ctx := context.Background()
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

// applyMigrationsUpTo 模拟“存量库停在 0008”的状态：只执行 <= maxVersion 的迁移并记录。
// 真实部署中回填命令运行在 0008 之后、0009 之前；测试必须复现这个顺序（0009 会把
// 空库的 works.slug 立刻置 not null，导致无法插入待回填数据）。
func applyMigrationsUpTo(t *testing.T, store *db.Store, maxVersion int64) {
	t.Helper()
	ctx := context.Background()
	conn, err := store.Pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("获取迁移连接失败: %v", err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `create table if not exists schema_migrations (
		version bigint primary key, name text not null, applied_at timestamptz not null default now())`); err != nil {
		t.Fatalf("创建 schema_migrations 失败: %v", err)
	}
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		t.Fatalf("读取内嵌迁移失败: %v", err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	// 已应用版本跳过：允许同一隔离库分阶段调用（如先 11、插夹具、再 12、再 13），
	// 与真实迁移器语义一致，避免重复执行历史迁移。
	applied := map[int64]bool{}
	rows, err := conn.Query(ctx, `select version from schema_migrations`)
	if err != nil {
		t.Fatalf("读取已应用迁移失败: %v", err)
	}
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			rows.Close()
			t.Fatalf("扫描已应用迁移失败: %v", err)
		}
		applied[v] = true
	}
	rows.Close()
	if rows.Err() != nil {
		t.Fatalf("遍历已应用迁移失败: %v", rows.Err())
	}
	for _, name := range names {
		idx := strings.IndexByte(name, '_')
		version, err := strconv.ParseInt(name[:idx], 10, 64)
		if err != nil {
			t.Fatalf("迁移文件名非法: %s", name)
		}
		if version > maxVersion || applied[version] {
			continue
		}
		body, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatalf("读取迁移 %s 失败: %v", name, err)
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			t.Fatalf("开启迁移事务失败: %v", err)
		}
		if _, err := tx.Exec(ctx, string(body), pgx.QueryExecModeSimpleProtocol); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatalf("执行迁移 %s 失败: %v", name, err)
		}
		if _, err := tx.Exec(ctx, `insert into schema_migrations(version,name) values($1,$2) on conflict (version) do nothing`, version, name); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatalf("记录迁移 %s 失败: %v", name, err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("提交迁移 %s 失败: %v", name, err)
		}
		applied[version] = true
	}
}

type fixtureVersion struct {
	semver     string
	files      map[string][]byte
	prerelease bool
	createdAt  time.Time
	preview    *string
}

func fileMetaJSON(files map[string][]byte) []byte {
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	metas := make([]model.FileMeta, 0, len(paths))
	for _, p := range paths {
		sum := sha256.Sum256(files[p])
		metas = append(metas, model.FileMeta{
			Path: p, Size: int64(len(files[p])),
			SHA256: "sha256:" + hex.EncodeToString(sum[:]), ContentType: "text/markdown; charset=utf-8",
		})
	}
	body, _ := json.Marshal(metas)
	return body
}

// TestBackfillDryRunApplyIdempotent 覆盖 P1-02 全流程：dry-run 零写入 → apply → 再跑幂等。
func TestBackfillDryRunApplyIdempotent(t *testing.T) {
	store := newIsolatedStore(t, "migrate_it_apply")
	ctx := context.Background()
	applyMigrationsUpTo(t, store, 8)
	mem := storage.NewMemory()
	cfg := &config.Config{InstanceID: "yaji-test", PublicOrigin: "http://localhost", TakedownPublicStatus: "410"}

	nonce := strings.TrimPrefix(ids.New("t"), "t_")
	owner := "usr_it_" + nonce
	now := time.Now().UTC()
	if _, err := store.Exec(ctx, `insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at)
		values($1,$2,'存量作者','x','member','active',$3,$3)`, owner, "it"+nonce, now); err != nil {
		t.Fatalf("插入用户失败: %v", err)
	}
	insertWork := func(id, title string, kind *string, slug *string) {
		t.Helper()
		if _, err := store.Exec(ctx, `insert into works(id,owner_id,title,kind,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,created_at,updated_at,slug)
			values($1,$2,$3,$4,'','private',false,false,'{}','','','',1,false,$5,$5,$6)`, id, owner, title, kind, now, slug); err != nil {
			t.Fatalf("插入作品 %s 失败: %v", id, err)
		}
	}
	insertVersion := func(workID string, v fixtureVersion) string {
		t.Helper()
		id := "ver_" + nonce + "_" + strings.NewReplacer(".", "", "-", "").Replace(v.semver)
		if _, err := store.Exec(ctx, `insert into work_versions(id,work_id,semver,notes,status,digest,format_check,source_type,source_label,files,prerelease,preview_entry,created_at,published_at)
			values($1,$2,$3,'','published',$4,'passed','upload','本地上传',$5,$6,$7,$8,$8)`,
			id, workID, v.semver, "sha256:"+strings.Repeat("a", 64), fileMetaJSON(v.files), v.prerelease, v.preview, v.createdAt); err != nil {
			t.Fatalf("插入版本 %s 失败: %v", v.semver, err)
		}
		// 写旧对象布局 versions/<verId>/package 与 files/<path>，供存储迁移读取。
		if err := mem.Put(ctx, storage.PackageKey(id), []byte("legacy-package-"+v.semver), "application/octet-stream"); err != nil {
			t.Fatalf("写入旧包对象失败: %v", err)
		}
		for p, data := range v.files {
			if err := mem.Put(ctx, storage.FileKey(id, p), data, "text/markdown; charset=utf-8"); err != nil {
				t.Fatalf("写入旧文件对象失败: %v", err)
			}
		}
		return id
	}

	docKind := "doc"
	wk1 := "wk_it_" + nonce + "_1"
	wk2 := "wk_it_" + nonce + "_2"
	wk3 := "wk_it_" + nonce + "_3"
	insertWork(wk1, "周报速写", nil, nil)
	insertWork(wk2, "周报速写", nil, nil) // 同 owner 重名 → -2
	insertWork(wk3, "城市索引", &docKind, nil)
	ver1 := insertVersion(wk1, fixtureVersion{
		semver: "v1.0.0", createdAt: now.Add(-72 * time.Hour),
		files: map[string][]byte{"README.md": []byte("# 周报\n"), "docs/a.md": []byte("# A\n")},
	})
	ver2 := insertVersion(wk1, fixtureVersion{
		semver: "v1.1.0-rc.1", createdAt: now.Add(-24 * time.Hour),
		files: map[string][]byte{"README.md": []byte("# 周报 rc\n")},
	})
	ver3 := insertVersion(wk3, fixtureVersion{
		semver: "v0.1.0", createdAt: now.Add(-48 * time.Hour),
		files: map[string][]byte{"index.md": []byte("# 城市\n"), "a.md": []byte("# A\n")},
	})

	// 应用 0009（此时仍有空 slug，not null 会被跳过；其余 CHECK 应通过）。
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatalf("应用 0009 失败: %v", err)
	}

	// ---- dry-run：完整计划但零持久化 ----
	dry := New(store, mem, cfg, Options{DryRun: true, Limit: 10})
	if err := dry.Run(ctx); err != nil {
		t.Fatalf("dry-run 失败: %v", err)
	}
	dryReport := dry.Report()
	if dryReport == nil || dryReport.Metadata.Slugs.Generated != 3 {
		t.Fatalf("dry-run 应计划生成 3 个 slug: %+v", dryReport.Metadata.Slugs)
	}
	if dryReport.Metadata.Prerelease.Changed != 1 {
		t.Fatalf("dry-run 应计划 1 个 prerelease: %+v", dryReport.Metadata.Prerelease)
	}
	if dryReport.Metadata.Pointers.Updated != 2 {
		t.Fatalf("dry-run 应计划 2 个作品的指针: %+v", dryReport.Metadata.Pointers)
	}
	if dryReport.Storage.Migrated != 3 {
		t.Fatalf("dry-run 应计划 3 个版本存储迁移: %+v", dryReport.Storage)
	}
	// 零写入校验。
	assertWorkSlugNull := func(workID string) {
		t.Helper()
		var slug *string
		if err := store.QueryRow(ctx, `select slug from works where id=$1`, workID).Scan(&slug); err != nil {
			t.Fatalf("读取 slug 失败: %v", err)
		}
		if slug != nil {
			t.Fatalf("dry-run 不应写入 slug，作品 %s 实际 %q", workID, *slug)
		}
	}
	assertWorkSlugNull(wk1)
	assertWorkSlugNull(wk2)
	assertWorkSlugNull(wk3)
	var pre bool
	if err := store.QueryRow(ctx, `select prerelease from work_versions where id=$1`, ver2).Scan(&pre); err != nil || pre {
		t.Fatalf("dry-run 不应写 prerelease: %v %v", pre, err)
	}
	var dist *string
	if err := store.QueryRow(ctx, `select dist_sha256 from work_versions where id=$1`, ver1).Scan(&dist); err != nil || dist != nil {
		t.Fatalf("dry-run 不应写 dist: %v %v", dist, err)
	}
	if _, err := mem.Get(ctx, storage.FileKey(ver1, "README.md")); err != nil {
		t.Fatalf("dry-run 不应删除旧对象: %v", err)
	}

	// ---- apply：写库 + 迁移旧对象 + 收紧 schema ----
	runner := New(store, mem, cfg, Options{DryRun: false, Limit: 10})
	if err := runner.Run(ctx); err != nil {
		t.Fatalf("apply 失败: %v", err)
	}
	if err := TightenSchema(ctx, store); err != nil {
		t.Fatalf("收紧 schema 失败: %v", err)
	}
	if err := TightenSchema(ctx, store); err != nil {
		t.Fatalf("重复收紧 schema 应幂等: %v", err)
	}

	loadWork := func(id string) *model.Work {
		t.Helper()
		w, err := db.One[model.Work](ctx, store, `select * from works where id=$1`, id)
		if err != nil {
			t.Fatalf("读取作品 %s 失败: %v", id, err)
		}
		return w
	}
	w1 := loadWork(wk1)
	if w1.Slug == nil || *w1.Slug != "zhou-bao-su-xie" {
		t.Fatalf("wk1 slug 不正确: %+v", w1.Slug)
	}
	if w1.SlugLockedAt == nil {
		t.Fatal("wk1 slug_locked_at 应为首次发布时间")
	}
	if diff := w1.SlugLockedAt.Sub(now.Add(-72 * time.Hour)); diff > time.Millisecond || diff < -time.Millisecond {
		t.Fatalf("wk1 slug_locked_at 与首次发布时间偏差过大: %v", diff)
	}
	if w1.Kind == nil || *w1.Kind != "doc" || w1.DocSubtype == nil || *w1.DocSubtype != "single" {
		t.Fatalf("wk1 kind/docSubtype 回填不正确: kind=%v subtype=%v", w1.Kind, w1.DocSubtype)
	}
	w2 := loadWork(wk2)
	if w2.Slug == nil || *w2.Slug != "zhou-bao-su-xie-2" {
		t.Fatalf("wk2 同 owner 重名应加后缀: %+v", w2.Slug)
	}
	if w2.SlugLockedAt != nil {
		t.Fatalf("无发布版本的作品不应有 slug_locked_at: %+v", w2.SlugLockedAt)
	}
	w3 := loadWork(wk3)
	if w3.Slug == nil || *w3.Slug != "cheng-shi-suo-yin" {
		t.Fatalf("wk3 拼音 slug 不正确: %+v", w3.Slug)
	}
	if w3.DocSubtype == nil || *w3.DocSubtype != "collection" {
		t.Fatalf("wk3 doc/collection 回填不正确: %+v", w3.DocSubtype)
	}
	if w1.DefaultVersionID == nil || *w1.DefaultVersionID != ver1 || w1.LatestVersionID == nil || *w1.LatestVersionID != ver2 {
		t.Fatalf("wk1 指针不正确: default=%v latest=%v", w1.DefaultVersionID, w1.LatestVersionID)
	}
	if w3.DefaultVersionID == nil || *w3.DefaultVersionID != ver3 {
		t.Fatalf("wk3 指针不正确: %v", w3.DefaultVersionID)
	}
	if err := store.QueryRow(ctx, `select prerelease from work_versions where id=$1`, ver2).Scan(&pre); err != nil || !pre {
		t.Fatalf("prerelease 回填失败: %v %v", pre, err)
	}
	for _, verID := range []string{ver1, ver2, ver3} {
		var distSHA, manifestSHA *string
		var distSize *int64
		if err := store.QueryRow(ctx, `select dist_sha256,dist_size,manifest_sha256 from work_versions where id=$1`, verID).
			Scan(&distSHA, &distSize, &manifestSHA); err != nil {
			t.Fatalf("读取版本 %s dist 失败: %v", verID, err)
		}
		if distSHA == nil || distSize == nil || manifestSHA == nil {
			t.Fatalf("版本 %s dist 四字段未写全: %v %v %v", verID, distSHA, distSize, manifestSHA)
		}
	}
	// 旧对象已删除、新 blob 存在。
	for _, key := range []string{
		storage.PackageKey(ver1),
		storage.FileKey(ver1, "README.md"),
		storage.FileKey(ver2, "README.md"),
		storage.PackageKey(ver3),
	} {
		if _, err := mem.Get(ctx, key); err == nil || !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("旧对象 %s 应已删除，实际 err=%v", key, err)
		}
	}
	var distSHA string
	if err := store.QueryRow(ctx, `select dist_sha256 from work_versions where id=$1`, ver1).Scan(&distSHA); err != nil {
		t.Fatalf("读取 dist_sha256 失败: %v", err)
	}
	blobKey, ok := storage.BlobKey(distSHA)
	if !ok {
		t.Fatalf("非法 dist 摘要: %s", distSHA)
	}
	if _, err := mem.Get(ctx, blobKey); err != nil {
		t.Fatalf("新 tarball blob 不存在: %v", err)
	}

	// ---- 再跑一次：幂等，变更数为 0 ----
	again := New(store, mem, cfg, Options{DryRun: false, Limit: 10})
	if err := again.Run(ctx); err != nil {
		t.Fatalf("二次回填失败: %v", err)
	}
	againReport := again.Report()
	if againReport.Metadata.Prerelease.Changed != 0 || againReport.Metadata.Kinds.Changed != 0 ||
		againReport.Metadata.DocSubtype.Changed != 0 || againReport.Metadata.Slugs.Assigned != 0 ||
		againReport.Metadata.Pointers.Updated != 0 || againReport.Storage.Migrated != 0 {
		t.Fatalf("二次回填应零变更，实际: prerelease=%d kinds=%d doc=%d slugs=%d pointers=%d storage=%d",
			againReport.Metadata.Prerelease.Changed, againReport.Metadata.Kinds.Changed,
			againReport.Metadata.DocSubtype.Changed, againReport.Metadata.Slugs.Assigned,
			againReport.Metadata.Pointers.Updated, againReport.Storage.Migrated)
	}
	if againReport.Metadata.NullSlugsRemaining != 0 {
		t.Fatalf("回填后不应有空 slug: %d", againReport.Metadata.NullSlugsRemaining)
	}
}

// TestBackfillEmptyDatabase 覆盖空库快速跳过（0009 已先收紧 slug not null）。
func TestBackfillEmptyDatabase(t *testing.T) {
	store := newIsolatedStore(t, "migrate_it_empty")
	ctx := context.Background()
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatalf("空库迁移失败: %v", err)
	}
	runner := New(store, storage.NewMemory(), &config.Config{InstanceID: "yaji-test"}, Options{Limit: 10})
	if err := runner.Run(ctx); err != nil {
		t.Fatalf("空库回填失败: %v", err)
	}
	rpt := runner.Report()
	if rpt.Metadata.Prerelease.Changed != 0 || rpt.Metadata.Slugs.Assigned != 0 ||
		rpt.Metadata.Pointers.Updated != 0 || rpt.Storage.Migrated != 0 {
		t.Fatalf("空库应零变更: %+v", rpt)
	}
	if err := TightenSchema(ctx, store); err != nil {
		t.Fatalf("空库收紧 schema 失败: %v", err)
	}
	// 空库收紧后，新作品必须提供 slug。
	if _, err := store.Exec(ctx, `insert into users(id,username,display_name,issuer,subject,role,status,created_at,updated_at)
		values('usr_empty','empty','空','https://test.invalid',gen_random_uuid(),'member','active',now(),now())`); err != nil {
		t.Fatalf("插入用户失败: %v", err)
	}
	if _, err := store.Exec(ctx, `insert into works(id,owner_id,title,kind,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,created_at,updated_at)
		values('wk_empty','usr_empty','无 slug','doc','','private',false,false,'{}','','','',1,false,now(),now())`); err == nil {
		t.Fatal("slug not null 收紧后插入无 slug 作品应失败")
	}
}

var _ = fmt.Sprintf

// R-01：单个版本旧对象缺失/迁移失败时，Runner 记录 Failures 不阻断其它版本；
// CheckComplete 必须返回 ErrIncomplete（cmd 据此非零退出），且失败版本无半状态、旧对象保留。
func TestBackfillStorageFailureRequiresIncomplete(t *testing.T) {
	store := newIsolatedStore(t, "migrate_it_storage_fail")
	ctx := context.Background()
	applyMigrationsUpTo(t, store, 8)
	mem := storage.NewMemory()
	cfg := &config.Config{InstanceID: "yaji-test"}
	now := time.Now().UTC()
	nonce := strings.TrimPrefix(ids.New("t"), "t_")
	owner := "usr_fail_" + nonce
	if _, err := store.Exec(ctx, `insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at)
		values($1,$2,'失败演练','x','member','active',$3,$3)`, owner, "f"+nonce, now); err != nil {
		t.Fatalf("插入用户失败: %v", err)
	}
	workID := "wk_fail_" + nonce
	if _, err := store.Exec(ctx, `insert into works(id,owner_id,title,kind,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,created_at,updated_at)
		values($1,$2,'失败演练作品','doc','','private',false,false,'{}','','','',1,false,$3,$3)`, workID, owner, now); err != nil {
		t.Fatalf("插入作品失败: %v", err)
	}
	insertVersion := func(id, semver string, files map[string][]byte, writeObjects bool) {
		t.Helper()
		filesJSON := fileMetaJSON(files)
		if _, err := store.Exec(ctx, `insert into work_versions(id,work_id,semver,notes,status,digest,format_check,source_type,source_label,files,created_at,published_at)
			values($1,$2,$3,'','published',$4,'passed','upload','本地上传',$5,$6,$6)`,
			id, workID, semver, "sha256:"+strings.Repeat("d", 64), filesJSON, now); err != nil {
			t.Fatalf("插入版本 %s 失败: %v", id, err)
		}
		if !writeObjects {
			return
		}
		_ = mem.Put(ctx, storage.PackageKey(id), []byte("legacy-package-"+id), "application/octet-stream")
		for path, data := range files {
			_ = mem.Put(ctx, storage.FileKey(id, path), data, "text/markdown; charset=utf-8")
		}
	}
	badVer := "ver_fail_bad_" + nonce
	okVer := "ver_fail_ok_" + nonce
	// 坏版本：files 元数据含 2 个文件，但只写 package + README（缺 docs/a.md）→ 迁移失败。
	insertVersion(badVer, "v1.0.0", map[string][]byte{
		"README.md": []byte("# bad\n"),
		"docs/a.md": []byte("# a\n"),
	}, true)
	// 删除坏版本缺失文件对应的对象（确保失败）。
	_ = mem.Delete(ctx, storage.FileKey(badVer, "docs/a.md"))
	insertVersion(okVer, "v1.1.0", map[string][]byte{"README.md": []byte("# ok\n")}, true)

	// 先升级历史表结构，再用当前版本的对象模型执行存储回填。
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatalf("升级存储迁移夹具: %v", err)
	}
	runner := New(store, mem, cfg, Options{DryRun: false, Limit: 10})
	if err := runner.Run(ctx); err != nil {
		t.Fatalf("Runner 不应把单版本失败当作致命错误（应进入 report.Failures）: %v", err)
	}
	rpt := runner.Report()
	if rpt == nil || rpt.Storage.Failed != 1 || rpt.Storage.Migrated != 1 {
		t.Fatalf("存储迁移统计不正确: %+v", rpt.Storage)
	}
	if err := CheckComplete(rpt); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("CheckComplete 应返回 ErrIncomplete（cmd 非零退出依据），实际 %v", err)
	}
	if len(rpt.Failures) == 0 {
		t.Fatal("report.Failures 应包含失败详情")
	}
	// 失败版本：dist 三字段全空、旧对象保留；成功版本已迁移并删除旧对象。
	bad, err := db.One[model.WorkVersion](ctx, store, `select * from work_versions where id=$1`, badVer)
	if err != nil {
		t.Fatalf("读取坏版本失败: %v", err)
	}
	if bad.DistSHA256 != nil || bad.DistSize != nil || bad.ManifestSHA256 != nil {
		t.Fatalf("失败版本不得写入 dist: %+v", bad)
	}
	if _, err := mem.Get(ctx, storage.PackageKey(badVer)); err != nil {
		t.Fatalf("失败版本旧包对象应保留: %v", err)
	}
	if _, err := mem.Get(ctx, storage.FileKey(badVer, "README.md")); err != nil {
		t.Fatalf("失败版本已存在旧文件对象应保留: %v", err)
	}
	okVersion, err := db.One[model.WorkVersion](ctx, store, `select * from work_versions where id=$1`, okVer)
	if err != nil {
		t.Fatalf("读取成功版本失败: %v", err)
	}
	if okVersion.DistSHA256 == nil || okVersion.ManifestSHA256 == nil {
		t.Fatalf("成功版本应写入 dist: %+v", okVersion)
	}
	if _, err := mem.Get(ctx, storage.PackageKey(okVer)); err == nil || !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("成功版本旧包对象应删除，实际 err=%v", err)
	}
}
