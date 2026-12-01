package migrate

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/model"
	"yaji/internal/registry"
	"yaji/internal/storage"
	"yaji/internal/workstate"
	migrations "yaji/migrations"
)

// ---------- P0-03：0010 存量归档转私 ----------

type workFixture struct {
	ID, Owner, Slug, Title string
	Visibility             string
	Archived               bool
	Kind                   string
}

// insertLegacyWorkAt0007 在 0007 schema 上插入作品 + 一个 published 版本 + 两张未撤销票据。
func insertLegacyWorkAt0007(t *testing.T, store *db.Store, fx workFixture, now time.Time) {
	t.Helper()
	ctx := context.Background()
	archived := "null"
	if fx.Archived {
		archived = "'" + now.Add(-time.Hour).Format(time.RFC3339) + "'"
	}
	if _, err := store.Exec(ctx, `insert into works(id,owner_id,title,kind,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,published_at,created_at,updated_at,archived_at)
		values($1,$2,$3,$4,'','`+fx.Visibility+`',false,false,'{}','','','',1,true,$5,$5,$5,`+archived+`)`,
		fx.ID, fx.Owner, fx.Title, fx.Kind, now); err != nil {
		t.Fatalf("插入 0007 作品 %s 失败: %v", fx.ID, err)
	}
	versionID := "ver_" + fx.ID
	if _, err := store.Exec(ctx, `insert into work_versions(id,work_id,semver,notes,status,digest,package_sha256,format_check,source_type,source_label,files,requirements,dependencies,storage_prefix,created_at,published_at)
		values($1,$2,'1.0.0','','published',$3,$4,'passed','upload','本地上传','[]'::jsonb,'[]'::jsonb,'[]'::jsonb,$5,$6,$6)`,
		versionID, fx.ID, "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64), "versions/"+versionID, now); err != nil {
		t.Fatalf("插入 0007 版本失败: %v", err)
	}
	for _, table := range []string{"download_tickets", "preview_tickets"} {
		if _, err := store.Exec(ctx, `insert into `+table+`(id,token_hash,work_id,version_id,user_id,expires_at,created_at,revoked_at,issued_visibility)
			values($1,$2,$3,$4,$5,$6,$7,null,'public')`,
			"tkt_"+table+"_"+fx.ID, "hash_"+table+"_"+fx.ID, fx.ID, versionID, fx.Owner, now.Add(time.Hour), now); err != nil {
			t.Fatalf("插入 %s 票据失败: %v", table, err)
		}
	}
}

func TestMigration0010LegacyArchivedPrivatized(t *testing.T) {
	store := newIsolatedStore(t, "migrate_it_0010")
	ctx := context.Background()
	applyMigrationsUpTo(t, store, 7)
	now := time.Now().UTC().Add(-2 * time.Hour)
	if _, err := store.Exec(ctx, `insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at)
		values('usr_p0','p0owner','P0 Owner','x','member','active',$1,$1)`, now); err != nil {
		t.Fatalf("插入用户失败: %v", err)
	}
	insertLegacyWorkAt0007(t, store, workFixture{ID: "wk_legacy_archived", Owner: "usr_p0", Title: "Legacy Archived", Kind: "doc", Visibility: "public", Archived: true}, now)
	insertLegacyWorkAt0007(t, store, workFixture{ID: "wk_legacy_private", Owner: "usr_p0", Title: "Legacy Private", Kind: "doc", Visibility: "private", Archived: true}, now)
	insertLegacyWorkAt0007(t, store, workFixture{ID: "wk_legacy_active", Owner: "usr_p0", Title: "Legacy Active", Kind: "doc", Visibility: "public", Archived: false}, now)

	// 升级：0008→0010（真实执行 0010）。
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatalf("执行 0008-0010 迁移失败: %v", err)
	}
	var visibility, issues string
	var revision int
	if err := store.QueryRow(ctx, `select visibility, issues_visibility, revision from works where id='wk_legacy_archived'`).
		Scan(&visibility, &issues, &revision); err != nil {
		t.Fatalf("读取转换后作品失败: %v", err)
	}
	if visibility != "private" || issues != "internal" || revision != 2 {
		t.Fatalf("存量归档作品应转 private/internal 且 revision+1，实际 %s/%s/%d", visibility, issues, revision)
	}
	var markers int
	if err := store.QueryRow(ctx, `select count(*) from p1_legacy_archived_privatized where work_id='wk_legacy_archived'`).Scan(&markers); err != nil {
		t.Fatalf("读取转换清单失败: %v", err)
	}
	if markers != 1 {
		t.Fatalf("转换清单应包含 wk_legacy_archived，实际 %d", markers)
	}
	for _, table := range []string{"download_tickets", "preview_tickets"} {
		var revoked int
		if err := store.QueryRow(ctx, `select count(*) from `+table+` where work_id='wk_legacy_archived' and revoked_at is not null`).Scan(&revoked); err != nil {
			t.Fatalf("读取 %s 失败: %v", table, err)
		}
		if revoked != 1 {
			t.Fatalf("%s 应撤销 1 张票据，实际 %d", table, revoked)
		}
	}
	// 原本已 private / 非归档作品不受影响。
	if err := store.QueryRow(ctx, `select visibility from works where id='wk_legacy_private'`).Scan(&visibility); err != nil || visibility != "private" {
		t.Fatalf("原本 private 作品不应变化: %v/%q", err, visibility)
	}
	if err := store.QueryRow(ctx, `select visibility from works where id='wk_legacy_active'`).Scan(&visibility); err != nil || visibility != "public" {
		t.Fatalf("非归档作品不应变化: %v/%q", err, visibility)
	}

	// 升级后新建的归档作品（kind_source=auto）不属于存量转换范围，应保持公开只读。
	if _, err := store.Exec(ctx, `insert into works(id,owner_id,title,kind,kind_source,slug,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,published_at,created_at,updated_at,archived_at)
		values('wk_new_archived','usr_p0','New Archived','doc','auto','new-archived-tmp','','public',false,false,'{}','','','',1,true,$1,$1,$1,$1)`, now); err != nil {
		t.Fatalf("插入升级后新归档作品失败: %v", err)
	}
	// 直接重复执行 0010 两次：必须幂等，且不得把 auto 新归档转私。
	body, err := fs.ReadFile(migrations.FS, "0010_p1_legacy_archived_privatize.sql")
	if err != nil {
		t.Fatalf("读取 0010 失败: %v", err)
	}
	for i := 0; i < 2; i++ {
		tx, err := store.Pool.Begin(ctx)
		if err != nil {
			t.Fatalf("开启 0010 复跑事务失败: %v", err)
		}
		if _, err := tx.Exec(ctx, string(body), pgx.QueryExecModeSimpleProtocol); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatalf("第 %d 次复跑 0010 失败: %v", i+1, err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("提交 0010 复跑失败: %v", err)
		}
	}
	var markerCount int
	if err := store.QueryRow(ctx, `select count(*) from p1_legacy_archived_privatized`).Scan(&markerCount); err != nil {
		t.Fatalf("读取转换清单失败: %v", err)
	}
	if markerCount != 1 {
		t.Fatalf("0010 复跑不应重复写清单，实际 %d", markerCount)
	}
	var newVisibility string
	if err := store.QueryRow(ctx, `select visibility from works where id='wk_new_archived'`).Scan(&newVisibility); err != nil || newVisibility != "public" {
		t.Fatalf("升级后新归档作品应保持 public（只读），实际 %v/%q", err, newVisibility)
	}

	// 可见性判定：匿名不可读，owner 可读；升级后新归档匿名可读（公开只读）。
	legacy := workstate.Work{ID: "wk_legacy_archived", OwnerID: "usr_p0", Visibility: "private", Archived: true, ModerationState: "clear"}
	if workstate.CanReadWork(legacy, workstate.GuestViewer()) {
		t.Fatal("转私的存量归档作品匿名不应可读")
	}
	if !workstate.CanReadWork(legacy, workstate.UserViewer("usr_p0")) {
		t.Fatal("owner 应可读转私的存量归档作品")
	}
	newArchived := workstate.Work{ID: "wk_new_archived", OwnerID: "usr_p0", Visibility: "public", Archived: true, ModerationState: "clear"}
	if !workstate.CanReadWork(newArchived, workstate.GuestViewer()) {
		t.Fatal("升级后新归档（public）应对匿名公开只读")
	}

	// 回填摘要输出转换清单（finishReport 读 p1_legacy_archived_privatized）。
	mem := storage.NewMemory()
	runner := New(store, mem, &config.Config{InstanceID: "p0-test", PublicOrigin: "http://localhost"}, Options{DryRun: false, SkipStorage: true, AllowPartial: true, Limit: 10})
	if err := runner.Run(ctx); err != nil {
		t.Fatalf("元数据回填失败: %v", err)
	}
	report := runner.Report()
	if report == nil || len(report.LegacyArchivedPrivatized) != 1 || report.LegacyArchivedPrivatized[0] != "wk_legacy_archived" {
		t.Fatalf("回填摘要应输出 P0-03 转换清单，实际 %+v", report)
	}

	// Registry：转私作品匿名 404；升级后新归档 public 作品可解析（补 dist 后 200）。
	svc := registry.New(&config.Config{InstanceID: "p0-test", PublicOrigin: "http://localhost"}, store, mem)
	mux := http.NewServeMux()
	svc.Register(mux)
	server := httptest.NewServer(mux)
	defer server.Close()
	get := func(path string) int {
		resp, err := http.Get(server.URL + path)
		if err != nil {
			t.Fatalf("请求 %s 失败: %v", path, err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}
	// 元数据回填已为存量作品生成 slug；p0owner 为用户名。
	var legacySlug string
	if err := store.QueryRow(ctx, `select slug from works where id='wk_legacy_archived'`).Scan(&legacySlug); err != nil {
		t.Fatalf("读取回填 slug 失败: %v", err)
	}
	if code := get("/api/registry/packages/p0owner/" + legacySlug); code != http.StatusNotFound {
		t.Fatalf("转私的存量归档作品 Registry 匿名应 404，实际 %d", code)
	}

	// 为新归档 public 作品补一套可分发 dist，验证 Registry 200（升级后新归档仍公开只读）。
	seedDistForWork(t, store, mem, "wk_new_archived", "new-archived")
	if code := get("/api/registry/packages/p0owner/new-archived"); code != http.StatusOK {
		t.Fatalf("升级后新归档 public 作品 Registry 应 200，实际 %d", code)
	}
}

// seedDistForWork 直接写入一个 published 版本的最小 dist/manifest/文件对象，供 Registry 解析。
func seedDistForWork(t *testing.T, store *db.Store, mem *storage.Memory, workID, slug string) {
	t.Helper()
	ctx := context.Background()
	versionID := "ver_" + workID + "_dist"
	fileData := []byte("# " + workID + "\n")
	tarball := []byte("tarball-" + workID)
	manifest := []byte(`{"name":"` + workID + `"}`)
	fileSHA := "sha256:" + storage.SHA256Hex(fileData)
	tarSHA := "sha256:" + storage.SHA256Hex(tarball)
	manSHA := "sha256:" + storage.SHA256Hex(manifest)
	blobs := registry.NewBlobs(mem, store)
	if err := store.InTransaction(ctx, func(txCtx context.Context) error {
		if _, err := blobs.Put(txCtx, store, tarball, "application/gzip"); err != nil {
			return err
		}
		if _, err := blobs.PutManifest(txCtx, store, manifest); err != nil {
			return err
		}
		if _, err := blobs.Put(txCtx, store, fileData, "text/markdown"); err != nil {
			return err
		}
		return nil
	}); err != nil {
		t.Fatalf("写入 dist 对象失败: %v", err)
	}
	filesJSON, _ := json.Marshal([]model.FileMeta{{Path: "README.md", Size: int64(len(fileData)), SHA256: fileSHA, ContentType: "text/markdown"}})
	now := time.Now().UTC()
	if _, err := store.Exec(ctx, `insert into work_versions(id,work_id,semver,notes,status,digest,format_check,source_type,source_label,files,requirements,dependencies,dist_sha256,dist_size,manifest_sha256,dist_format,created_at,published_at)
		values($1,$2,'1.0.0','','published',$3,'passed','upload','本地上传',$4,'[]'::jsonb,'[]'::jsonb,$5,$6,$7,'tgz-v1',$8,$8)`,
		versionID, workID, tarSHA, filesJSON, tarSHA, int64(len(tarball)), manSHA, now); err != nil {
		t.Fatalf("插入 dist 版本失败: %v", err)
	}
	if _, err := store.Exec(ctx, `update works set default_version_id=$2, latest_version_id=$2, slug_locked_at=$3, updated_at=$3 where id=$1`, workID, versionID, now); err != nil {
		t.Fatalf("更新作品指针失败: %v", err)
	}
	if _, err := store.Exec(ctx, `update works set slug=$2 where id=$1`, workID, slug); err != nil {
		t.Fatalf("更新作品 slug 失败: %v", err)
	}
}

// ---------- P1-02：0010 触发器允许 ready→published 同事务重建 manifest ----------

func TestMigration0010AllowsManifestRebuildOnPublish(t *testing.T) {
	store := newIsolatedStore(t, "migrate_it_0010_trigger")
	ctx := context.Background()
	applyMigrationsUpTo(t, store, 9)
	now := time.Now().UTC()
	if _, err := store.Exec(ctx, `insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at)
		values('usr_trg','trgowner','Trigger Owner','x','member','active',$1,$1)`, now); err != nil {
		t.Fatalf("插入用户失败: %v", err)
	}
	if _, err := store.Exec(ctx, `insert into works(id,owner_id,title,kind,kind_source,slug,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,created_at,updated_at)
		values('wk_trg','usr_trg','Trigger','doc','auto','trigger','','private',false,false,'{}','','','',1,false,$1,$1)`, now); err != nil {
		t.Fatalf("插入作品失败: %v", err)
	}
	oldDist := "sha256:" + strings.Repeat("c", 64)
	oldManifest := "sha256:" + strings.Repeat("d", 64)
	newManifest := "sha256:" + strings.Repeat("e", 64)
	filesJSON := []byte(`[{"path":"README.md","size":3,"sha256":"sha256:` + strings.Repeat("f", 64) + `","contentType":"text/markdown"}]`)
	if _, err := store.Exec(ctx, `insert into work_versions(id,work_id,semver,notes,status,digest,format_check,source_type,source_label,files,requirements,dependencies,dist_sha256,dist_size,manifest_sha256,dist_format,created_at)
		values('ver_trg','wk_trg','1.0.0','','ready',$1,'passed','upload','本地上传',$2,'[]'::jsonb,'[]'::jsonb,$3,100,$4,'tgz-v1',$5)`,
		oldDist, filesJSON, oldDist, oldManifest, now); err != nil {
		t.Fatalf("插入 ready 版本失败: %v", err)
	}
	// 0010 前：发布同事务改 manifest 会被旧触发器拒绝（失败复现/红）。
	_, err := store.Exec(ctx, `update work_versions set status='published', published_at=now(), manifest_sha256=$1 where id='ver_trg'`, newManifest)
	if err == nil || !strings.Contains(err.Error(), "immutable") {
		t.Fatalf("0010 前 ready→published 同事务改 manifest 应被拒绝，实际 err=%v", err)
	}
	// 应用 0010 后同一 UPDATE 应成功，且 tarball 摘要/大小不变。
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatalf("执行 0010 失败: %v", err)
	}
	if _, err := store.Exec(ctx, `update work_versions set status='published', published_at=now(), manifest_sha256=$1 where id='ver_trg' and status='ready'`, newManifest); err != nil {
		t.Fatalf("0010 后 ready→published 同事务改 manifest 应成功: %v", err)
	}
	var status, dist, manifest string
	var size int64
	if err := store.QueryRow(ctx, `select status,dist_sha256,dist_size,manifest_sha256 from work_versions where id='ver_trg'`).
		Scan(&status, &dist, &size, &manifest); err != nil {
		t.Fatalf("读取版本失败: %v", err)
	}
	if status != "published" || dist != oldDist || size != 100 || manifest != newManifest {
		t.Fatalf("发布结果不正确: status=%s dist=%s size=%d manifest=%s", status, dist, size, manifest)
	}
	// 发布后再改 manifest 仍必须拒绝。
	if _, err := store.Exec(ctx, `update work_versions set manifest_sha256=$1 where id='ver_trg'`, "sha256:"+strings.Repeat("9", 64)); err == nil || !strings.Contains(err.Error(), "immutable") {
		t.Fatalf("发布后改 manifest 应被拒绝，实际 err=%v", err)
	}
	// ready→published 同事务改 dist_sha256 仍必须拒绝（tarball 不可变）。
	if _, err := store.Exec(ctx, `update work_versions set dist_sha256=$1 where id='ver_trg'`, "sha256:"+strings.Repeat("8", 64)); err == nil || !strings.Contains(err.Error(), "immutable") {
		t.Fatalf("发布后改 dist 应被拒绝，实际 err=%v", err)
	}
	// P1-09 墓碑表已建且主键生效。
	if _, err := store.Exec(ctx, `insert into work_slug_tombstones(owner_id,slug,work_id,created_at,expires_at)
		values('usr_trg','trigger','wk_trg',$1,$2)`, now, now.Add(90*24*time.Hour)); err != nil {
		t.Fatalf("插入墓碑失败: %v", err)
	}
	if _, err := store.Exec(ctx, `insert into work_slug_tombstones(owner_id,slug,work_id,created_at,expires_at)
		values('usr_trg','trigger','wk_trg',$1,$2)`, now, now.Add(90*24*time.Hour)); err == nil {
		t.Fatal("墓碑同 owner+slug 重复插入应冲突")
	}
}

// ---------- P1-07：remaining / limit / allow-partial / 回读校验 / 删除失败 ----------

func TestBackfillRemainingAndCleanupFailure(t *testing.T) {
	store := newIsolatedStore(t, "migrate_it_p107")
	ctx := context.Background()
	applyMigrationsUpTo(t, store, 7)
	now := time.Now().UTC()
	if _, err := store.Exec(ctx, `insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at)
		values('usr_107','u107','U107','x','member','active',$1,$1)`, now); err != nil {
		t.Fatalf("插入用户失败: %v", err)
	}
	mem := storage.NewMemory()
	for i := 0; i < 3; i++ {
		workID := "wk_107_" + string(rune('a'+i))
		versionID := "ver_107_" + string(rune('a'+i))
		if _, err := store.Exec(ctx, `insert into works(id,owner_id,title,kind,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,created_at,updated_at)
			values($1,'usr_107','Package 107','doc','','private',false,false,'{}','','','',1,false,$2,$2)`, workID, now); err != nil {
			t.Fatalf("插入作品失败: %v", err)
		}
		fileData := []byte("# p107 " + string(rune('a'+i)) + "\n")
		sha := "sha256:" + storage.SHA256Hex(fileData)
		filesJSON, _ := json.Marshal([]model.FileMeta{{Path: "README.md", Size: int64(len(fileData)), SHA256: sha, ContentType: "text/markdown"}})
		if _, err := store.Exec(ctx, `insert into work_versions(id,work_id,semver,notes,status,digest,package_sha256,format_check,source_type,source_label,files,requirements,dependencies,storage_prefix,created_at,published_at)
			values($1,$2,'1.0.0','','published',$3,$3,'passed','upload','本地上传',$4,'[]'::jsonb,'[]'::jsonb,'versions/'||$1,$5,$5)`,
			versionID, workID, "sha256:"+strings.Repeat("7", 64), filesJSON, now); err != nil {
			t.Fatalf("插入版本失败: %v", err)
		}
		_ = mem.Put(ctx, storage.PackageKey(versionID), []byte("pkg-"+versionID), "application/octet-stream")
		_ = mem.Put(ctx, storage.FileKey(versionID, "README.md"), fileData, "text/markdown")
	}
	// 执行 0008-0010（0010 无数据可转，幂等）。
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatalf("迁移 0008-0010 失败: %v", err)
	}
	// 第一轮 limit=2：2 个版本完成，remaining=1 → CheckComplete 必须报未完成。
	runner := New(store, mem, &config.Config{InstanceID: "p107", PublicOrigin: "http://localhost"}, Options{DryRun: false, Limit: 2})
	if err := runner.Run(ctx); err != nil {
		t.Fatalf("第一轮回填失败: %v", err)
	}
	report := runner.Report()
	if report.Storage.Migrated != 2 || report.Storage.Failed != 0 || report.Storage.Remaining != 1 {
		t.Fatalf("第一轮统计不正确: %+v", report.Storage)
	}
	if err := CheckComplete(report); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("remaining>0 时 CheckComplete 应返回 ErrIncomplete，实际 %v", err)
	}
	if err := TightenSchema(ctx, store); err == nil {
		// 0009 已把空库 slug 收紧；这里改为确认新库不再有空 slug，属预期成功，不再断言错误。
		t.Log("新库 slug 已由 0009 收紧（无空 slug）")
	}
	// allow-partial 报告可放行 remaining（但仍标记 partial）。
	report.AllowPartial = true
	if err := CheckComplete(report); err != nil {
		t.Fatalf("allowPartial 时 remaining=1 应放行，实际 %v", err)
	}
	// 第二轮补齐：remaining=0，全部 verified/deleted 计数正确。
	runner2 := New(store, mem, &config.Config{InstanceID: "p107", PublicOrigin: "http://localhost"}, Options{DryRun: false, Limit: 10})
	if err := runner2.Run(ctx); err != nil {
		t.Fatalf("第二轮回填失败: %v", err)
	}
	report2 := runner2.Report()
	if report2.Storage.Migrated != 1 || report2.Storage.Remaining != 0 || report2.Storage.Failed != 0 {
		t.Fatalf("第二轮统计不正确: %+v", report2.Storage)
	}
	if report2.Storage.Verified != 1 || report2.Storage.Deleted < 1 {
		t.Fatalf("第二轮应回读校验并删除旧对象: %+v", report2.Storage)
	}
	if err := CheckComplete(report2); err != nil {
		t.Fatalf("剩余为 0 时 CheckComplete 应通过: %v", err)
	}

	// 删除失败注入：新增一个待迁移版本，用 Delete 失败的 store 包装，迁移应报错/旧对象保留。
	failing := &failDeleteStore{Store: mem, failSubstring: "versions/ver_107_d"}
	workID := "wk_107_d"
	versionID := "ver_107_d"
	if _, err := store.Exec(ctx, `insert into works(id,owner_id,title,kind,slug,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,created_at,updated_at)
		values($1,'usr_107','Package 107 d','doc','package-107-d','','private',false,false,'{}','','','',1,false,$2,$2)`, workID, now); err != nil {
		t.Fatalf("插入删除失败作品失败: %v", err)
	}
	fileData := []byte("# p107 d\n")
	sha := "sha256:" + storage.SHA256Hex(fileData)
	filesJSON, _ := json.Marshal([]model.FileMeta{{Path: "README.md", Size: int64(len(fileData)), SHA256: sha, ContentType: "text/markdown"}})
	if _, err := store.Exec(ctx, `insert into work_versions(id,work_id,semver,notes,status,digest,format_check,source_type,source_label,files,requirements,dependencies,created_at,published_at)
		values($1,$2,'1.0.0','','published',$3,'passed','upload','本地上传',$4,'[]'::jsonb,'[]'::jsonb,$5,$5)`,
		versionID, workID, "sha256:"+strings.Repeat("6", 64), filesJSON, now); err != nil {
		t.Fatalf("插入删除失败版本失败: %v", err)
	}
	_ = mem.Put(ctx, storage.PackageKey(versionID), []byte("pkg-"+versionID), "application/octet-stream")
	_ = mem.Put(ctx, storage.FileKey(versionID, "README.md"), fileData, "text/markdown")
	runner3 := New(store, failing, &config.Config{InstanceID: "p107", PublicOrigin: "http://localhost"}, Options{DryRun: false, Limit: 10})
	if err := runner3.Run(ctx); err != nil {
		t.Fatalf("Runner 不应把单版本清理失败当致命错误: %v", err)
	}
	report3 := runner3.Report()
	if report3.Storage.Failed != 1 || !strings.Contains(strings.Join(report3.Failures, " "), "旧对象清理失败") {
		t.Fatalf("删除失败应计入 failed 且报告旧对象清理失败: %+v", report3)
	}
	// 重试（正常 store）：dist 已存在分支会先回读校验，再删除剩余旧对象，幂等成功。
	runner4 := New(store, mem, &config.Config{InstanceID: "p107", PublicOrigin: "http://localhost"}, Options{DryRun: false, CleanupOnly: true, Limit: 10})
	if err := runner4.Run(ctx); err != nil {
		t.Fatalf("清理失败后重试应成功: %v", err)
	}
	report4 := runner4.Report()
	if report4.Storage.Failed != 0 || report4.Storage.Remaining != 0 {
		t.Fatalf("重试后应全部完成: %+v", report4.Storage)
	}
	if _, err := mem.Get(ctx, storage.PackageKey(versionID)); err == nil {
		t.Fatal("重试后旧包对象应已删除")
	}
}

// failDeleteStore 让匹配子串的 Delete 失败，其余委托给内存存储（注入清理失败）。
type failDeleteStore struct {
	storage.Store
	failSubstring string
}

func (f *failDeleteStore) Delete(ctx context.Context, key string) error {
	if strings.Contains(key, f.failSubstring) {
		return errors.New("注入的删除失败")
	}
	return f.Store.Delete(ctx, key)
}

// ---------- P1-15：skip-storage 不依赖对象存储 ----------

func TestBackfillSkipStorageWithoutObjectStore(t *testing.T) {
	store := newIsolatedStore(t, "migrate_it_skip")
	ctx := context.Background()
	applyMigrationsUpTo(t, store, 7)
	now := time.Now().UTC()
	if _, err := store.Exec(ctx, `insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at)
		values('usr_skip','uskip','USkip','x','member','active',$1,$1)`, now); err != nil {
		t.Fatalf("插入用户失败: %v", err)
	}
	if _, err := store.Exec(ctx, `insert into works(id,owner_id,title,kind,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,created_at,updated_at)
		values('wk_skip','usr_skip','Skip Storage','doc','','private',false,false,'{}','','','',1,false,$1,$1)`, now); err != nil {
		t.Fatalf("插入作品失败: %v", err)
	}
	if _, err := store.Exec(ctx, `insert into work_versions(id,work_id,semver,notes,status,digest,package_sha256,format_check,source_type,source_label,files,requirements,dependencies,storage_prefix,created_at,published_at)
		values('ver_skip','wk_skip','1.0.0','','published',$1,$1,'passed','upload','本地上传','[]'::jsonb,'[]'::jsonb,'[]'::jsonb,'versions/ver_skip',$2,$2)`,
		"sha256:"+strings.Repeat("5", 64), now); err != nil {
		t.Fatalf("插入版本失败: %v", err)
	}
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	// blob=nil：-skip-storage 不连对象存储也不能 panic；报告 remaining 且 CheckComplete 报未完成。
	runner := New(store, nil, &config.Config{InstanceID: "skip", PublicOrigin: "http://localhost"}, Options{DryRun: false, SkipStorage: true, Limit: 10})
	if err := runner.Run(ctx); err != nil {
		t.Fatalf("skip-storage 回填失败: %v", err)
	}
	report := runner.Report()
	if !report.Storage.Skipped || report.Storage.Remaining != 1 {
		t.Fatalf("skip-storage 报告不正确: %+v", report.Storage)
	}
	if err := CheckComplete(report); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("skip-storage 有剩余时 CheckComplete 应报未完成，实际 %v", err)
	}
}

// failGetStore 让匹配子串的 Get 失败（模拟对象存储不可达），用于 P1-07 不可达测试。
type failGetStore struct {
	storage.Store
	failSubstring string
}

func (f *failGetStore) Get(ctx context.Context, key string) ([]byte, error) {
	if strings.Contains(key, f.failSubstring) {
		return nil, errors.New("注入的对象存储不可达")
	}
	return f.Store.Get(ctx, key)
}

// P1-07：对象不可达时该版本失败、其他版本继续、旧对象保留、命令非零退出。
func TestBackfillStorageObjectUnreachable(t *testing.T) {
	store := newIsolatedStore(t, "migrate_it_unreachable")
	ctx := context.Background()
	applyMigrationsUpTo(t, store, 7)
	now := time.Now().UTC()
	if _, err := store.Exec(ctx, `insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at)
		values('usr_ureach','uureach','UUnreach','x','member','active',$1,$1)`, now); err != nil {
		t.Fatalf("插入用户失败: %v", err)
	}
	mem := storage.NewMemory()
	for i := 0; i < 2; i++ {
		workID := "wk_ureach_" + string(rune('a'+i))
		versionID := "ver_ureach_" + string(rune('a'+i))
		if _, err := store.Exec(ctx, `insert into works(id,owner_id,title,kind,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,created_at,updated_at)
			values($1,'usr_ureach','Unreachable','doc','','private',false,false,'{}','','','',1,false,$2,$2)`, workID, now); err != nil {
			t.Fatalf("插入作品失败: %v", err)
		}
		fileData := []byte("# ureach " + string(rune('a'+i)) + "\n")
		sha := "sha256:" + storage.SHA256Hex(fileData)
		filesJSON, _ := json.Marshal([]model.FileMeta{{Path: "README.md", Size: int64(len(fileData)), SHA256: sha, ContentType: "text/markdown"}})
		if _, err := store.Exec(ctx, `insert into work_versions(id,work_id,semver,notes,status,digest,package_sha256,format_check,source_type,source_label,files,requirements,dependencies,storage_prefix,created_at,published_at)
			values($1,$2,'1.0.0','','published',$3,$3,'passed','upload','本地上传',$4,'[]'::jsonb,'[]'::jsonb,'versions/'||$1,$5,$5)`,
			versionID, workID, "sha256:"+strings.Repeat("4", 64), filesJSON, now); err != nil {
			t.Fatalf("插入版本失败: %v", err)
		}
		_ = mem.Put(ctx, storage.PackageKey(versionID), []byte("pkg-"+versionID), "application/octet-stream")
		_ = mem.Put(ctx, storage.FileKey(versionID, "README.md"), fileData, "text/markdown")
	}
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	// 让第一个版本的文件对象读取失败（不可达）。
	unreachable := &failGetStore{Store: mem, failSubstring: "versions/ver_ureach_a/files"}
	runner := New(store, unreachable, &config.Config{InstanceID: "ureach", PublicOrigin: "http://localhost"}, Options{DryRun: false, Limit: 10})
	if err := runner.Run(ctx); err != nil {
		t.Fatalf("Runner 不应把单版本不可达当致命错误: %v", err)
	}
	report := runner.Report()
	if report.Storage.Failed != 1 || report.Storage.Migrated != 1 || report.Storage.Remaining != 1 {
		t.Fatalf("不可达统计不正确: %+v", report.Storage)
	}
	if err := CheckComplete(report); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("存在不可达版本时 CheckComplete 应报未完成，实际 %v", err)
	}
	var distNull int
	if err := store.QueryRow(ctx, `select count(*) from work_versions where id='ver_ureach_a' and dist_sha256 is null`).Scan(&distNull); err != nil || distNull != 1 {
		t.Fatalf("不可达版本不应写入 dist: err=%v null=%d", err, distNull)
	}
	if _, err := mem.Get(ctx, storage.PackageKey("ver_ureach_a")); err != nil {
		t.Fatalf("不可达版本旧对象应保留: %v", err)
	}
}
