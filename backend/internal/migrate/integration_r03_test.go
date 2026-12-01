package migrate

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/storage"
)

// R-03：dist/manifest 已非空不等于完成——旧 key 残留必须让命令非零，并在状态表持久化。
func TestCleanupOnlyResidualRequiresNonZero(t *testing.T) {
	store := newIsolatedStore(t, "migrate_it_r03_residual")
	ctx := context.Background()
	applyMigrationsUpTo(t, store, 7)
	now := time.Now().UTC()
	if _, err := store.Exec(ctx, `insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at)
		values('usr_r03','ur03','UR03','x','member','active',$1,$1)`, now); err != nil {
		t.Fatalf("插入用户失败: %v", err)
	}
	workID, versionID := "wk_r03", "ver_r03"
	if _, err := store.Exec(ctx, `insert into works(id,owner_id,title,kind,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,published_at,created_at,updated_at)
		values($1,'usr_r03','R03','doc','','private',false,false,'{}','','','',1,false,$2,$2,$2)`, workID, now); err != nil {
		t.Fatalf("插入作品失败: %v", err)
	}
	fileData := []byte("# r03\n")
	fileSHA := "sha256:" + storage.SHA256Hex(fileData)
	filesJSON := []byte(`[{"path":"README.md","size":6,"sha256":"` + fileSHA + `","contentType":"text/markdown"}]`)
	tarball := []byte("r03-tarball")
	manifest := []byte(`{"name":"r03"}`)
	distSHA := "sha256:" + storage.SHA256Hex(tarball)
	manifestSHA := "sha256:" + storage.SHA256Hex(manifest)
	if _, err := store.Exec(ctx, `insert into work_versions(id,work_id,semver,notes,status,digest,package_sha256,format_check,source_type,source_label,files,requirements,dependencies,storage_prefix,created_at,published_at)
		values($1,$2,'1.0.0','','published',$3,$3,'passed','upload','本地上传',$4,'[]'::jsonb,'[]'::jsonb,'versions/'||$1,$5,$5)`,
		versionID, workID, "sha256:"+strings.Repeat("1", 64), filesJSON, now); err != nil {
		t.Fatalf("插入版本失败: %v", err)
	}
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	mem := storage.NewMemory()
	// 模拟“分发包已写入数据库但 cleanup 未完成/状态缺失”的中断现场：dist 四字段必须已落库。
	if _, err := store.Exec(ctx, `update work_versions set dist_sha256=$2, dist_size=$3, manifest_sha256=$4, dist_format='tgz-v1' where id=$1`,
		versionID, distSHA, int64(len(tarball)), manifestSHA); err != nil {
		t.Fatalf("写入 dist 字段失败: %v", err)
	}
	// 直接写 dist/manifest/文件对象（模拟“分发包已写入但未登记状态”的中断现场）。
	_ = mem.Put(ctx, mustBlobKey(t, distSHA), tarball, "application/gzip")
	_ = mem.Put(ctx, mustManifestKey(t, manifestSHA), manifest, "application/json")
	_ = mem.Put(ctx, mustBlobKey(t, fileSHA), fileData, "text/markdown")
	// 残留旧 key（提交后中断/删除失败）。
	residualKey := storage.PackageKey(versionID)
	_ = mem.Put(ctx, residualKey, []byte("legacy-package"), "application/octet-stream")
	// 用删除失败的 store 跑 cleanup-only：必须非零且指出残留。
	failing := &failDeleteStore{Store: mem, failSubstring: "versions/" + versionID}
	runner := New(store, failing, &config.Config{InstanceID: "r03", PublicOrigin: "http://localhost"}, Options{DryRun: false, CleanupOnly: true, Limit: 10})
	if err := runner.Run(ctx); err != nil {
		t.Fatalf("Run 不应致命错误（失败应进入 report）: %v", err)
	}
	report := runner.Report()
	if report == nil || report.Storage.Remaining == 0 || report.Storage.Residual == 0 || report.Storage.Failed == 0 {
		t.Fatalf("残留旧 key 时 cleanup-only 必须非零并计数，实际 %+v", report)
	}
	if err := CheckComplete(report); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("残留时 CheckComplete 应 ErrIncomplete，实际 %v", err)
	}
	// 状态表应有 cleanup_pending/failed 记录。
	var status string
	if err := store.QueryRow(ctx, `select status from p1_legacy_migration_state where version_id=$1`, versionID).Scan(&status); err != nil {
		t.Fatalf("读取状态失败: %v", err)
	}
	if status == "done" {
		t.Fatalf("旧 key 残留时状态不得为 done，实际 %s", status)
	}
	// 正常 store 重跑 cleanup-only：删除残留并 done。
	runner2 := New(store, mem, &config.Config{InstanceID: "r03", PublicOrigin: "http://localhost"}, Options{DryRun: false, CleanupOnly: true, Limit: 10})
	if err := runner2.Run(ctx); err != nil {
		t.Fatalf("重跑 cleanup-only 失败: %v", err)
	}
	report2 := runner2.Report()
	if report2.Storage.Remaining != 0 || report2.Storage.Residual != 0 || report2.Storage.Failed != 0 {
		t.Fatalf("清理后应完成，实际 %+v", report2.Storage)
	}
	if err := CheckComplete(report2); err != nil {
		t.Fatalf("清理后 CheckComplete 应通过: %v", err)
	}
	var status2, cursor string
	if err := store.QueryRow(ctx, `select status from p1_legacy_migration_state where version_id=$1`, versionID).Scan(&status2); err != nil || status2 != "done" {
		t.Fatalf("清理后状态应为 done: %v/%s", err, status2)
	}
	if err := store.QueryRow(ctx, `select cursor from p1_migration_progress where name='legacy_storage'`).Scan(&cursor); err != nil || cursor == "" {
		t.Fatalf("应持久化回填游标: %v/%q", err, cursor)
	}
}

// R-03：cleanup-only 发现残留后再次运行必须幂等（不重复计数、仍 done）。
func TestCleanupOnlyIdempotentAfterDone(t *testing.T) {
	store := newIsolatedStore(t, "migrate_it_r03_idem")
	ctx := context.Background()
	applyMigrationsUpTo(t, store, 7)
	now := time.Now().UTC()
	if _, err := store.Exec(ctx, `insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at)
		values('usr_r03i','ur03i','UR03I','x','member','active',$1,$1)`, now); err != nil {
		t.Fatalf("插入用户失败: %v", err)
	}
	if _, err := store.Exec(ctx, `insert into works(id,owner_id,title,kind,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,published_at,created_at,updated_at)
		values('wk_r03i','usr_r03i','R03I','doc','','private',false,false,'{}','','','',1,false,$1,$1,$1)`, now); err != nil {
		t.Fatalf("插入作品失败: %v", err)
	}
	fileData := []byte("# r03i\n")
	fileSHA := "sha256:" + storage.SHA256Hex(fileData)
	filesJSON := []byte(`[{"path":"README.md","size":7,"sha256":"` + fileSHA + `","contentType":"text/markdown"}]`)
	tarball := []byte("r03i-tarball")
	manifest := []byte(`{"name":"r03i"}`)
	distSHA := "sha256:" + storage.SHA256Hex(tarball)
	manifestSHA := "sha256:" + storage.SHA256Hex(manifest)
	if _, err := store.Exec(ctx, `insert into work_versions(id,work_id,semver,notes,status,digest,package_sha256,format_check,source_type,source_label,files,requirements,dependencies,storage_prefix,created_at,published_at)
		values('ver_r03i','wk_r03i','1.0.0','','published',$1,$1,'passed','upload','本地上传',$2,'[]'::jsonb,'[]'::jsonb,'versions/ver_r03i',$3,$3)`,
		"sha256:"+strings.Repeat("2", 64), filesJSON, now); err != nil {
		t.Fatalf("插入版本失败: %v", err)
	}
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	mem := storage.NewMemory()
	if _, err := store.Exec(ctx, `update work_versions set dist_sha256=$2, dist_size=$3, manifest_sha256=$4, dist_format='tgz-v1' where id=$1`,
		"ver_r03i", distSHA, int64(len(tarball)), manifestSHA); err != nil {
		t.Fatalf("写入 dist 字段失败: %v", err)
	}
	for _, item := range []struct {
		key, ctype string
		data       []byte
	}{
		{mustBlobKey(t, distSHA), "application/gzip", tarball},
		{mustManifestKey(t, manifestSHA), "application/json", manifest},
		{mustBlobKey(t, fileSHA), "text/markdown", fileData},
	} {
		if err := mem.Put(ctx, item.key, item.data, item.ctype); err != nil {
			t.Fatalf("写对象失败: %v", err)
		}
	}
	runner := New(store, mem, &config.Config{InstanceID: "r03i", PublicOrigin: "http://localhost"}, Options{DryRun: false, CleanupOnly: true, Limit: 10})
	if err := runner.Run(ctx); err != nil {
		t.Fatalf("首次 cleanup-only 失败: %v", err)
	}
	if err := CheckComplete(runner.Report()); err != nil {
		t.Fatalf("首次 cleanup-only 应完成: %v", err)
	}
	runner2 := New(store, mem, &config.Config{InstanceID: "r03i", PublicOrigin: "http://localhost"}, Options{DryRun: false, CleanupOnly: true, Limit: 10})
	if err := runner2.Run(ctx); err != nil {
		t.Fatalf("重复 cleanup-only 失败: %v", err)
	}
	report := runner2.Report()
	if report.Storage.Remaining != 0 || report.Storage.Residual != 0 || report.Storage.Failed != 0 {
		t.Fatalf("重复 cleanup-only 应幂等，实际 %+v", report.Storage)
	}
}

// R-03：回读失败（对象缺失/不可读）必须非零，不能因为 dist 非空误判完成。
func TestCleanupOnlyReadbackFailureNonZero(t *testing.T) {
	store := newIsolatedStore(t, "migrate_it_r03_get")
	ctx := context.Background()
	applyMigrationsUpTo(t, store, 7)
	now := time.Now().UTC()
	if _, err := store.Exec(ctx, `insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at)
		values('usr_r03g','ur03g','UR03G','x','member','active',$1,$1)`, now); err != nil {
		t.Fatalf("插入用户失败: %v", err)
	}
	if _, err := store.Exec(ctx, `insert into works(id,owner_id,title,kind,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,published_at,created_at,updated_at)
		values('wk_r03g','usr_r03g','R03G','doc','','private',false,false,'{}','','','',1,false,$1,$1,$1)`, now); err != nil {
		t.Fatalf("插入作品失败: %v", err)
	}
	fileSHA := "sha256:" + storage.SHA256Hex([]byte("x"))
	filesJSON := []byte(`[{"path":"README.md","size":1,"sha256":"` + fileSHA + `","contentType":"text/markdown"}]`)
	if _, err := store.Exec(ctx, `insert into work_versions(id,work_id,semver,notes,status,digest,package_sha256,format_check,source_type,source_label,files,requirements,dependencies,storage_prefix,created_at,published_at)
		values('ver_r03g','wk_r03g','1.0.0','','published',$1,$1,'passed','upload','本地上传',$2,'[]'::jsonb,'[]'::jsonb,'versions/ver_r03g',$3,$3)`,
		"sha256:"+strings.Repeat("3", 64), filesJSON, now); err != nil {
		t.Fatalf("插入版本失败: %v", err)
	}
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	// dist 字段非空但对象不存在：cleanup-only 回读必须失败并非零。
	distSHA := "sha256:" + strings.Repeat("4", 64)
	manifestSHA := "sha256:" + strings.Repeat("5", 64)
	if _, err := store.Exec(ctx, `update work_versions set dist_sha256=$2, dist_size=10, manifest_sha256=$3, dist_format='tgz-v1' where id=$1`, "ver_r03g", distSHA, manifestSHA); err != nil {
		t.Fatalf("写入 dist 字段失败: %v", err)
	}
	mem := storage.NewMemory()
	runner := New(store, mem, &config.Config{InstanceID: "r03g", PublicOrigin: "http://localhost"}, Options{DryRun: false, CleanupOnly: true, Limit: 10})
	if err := runner.Run(ctx); err != nil {
		t.Fatalf("Run 不应致命错误: %v", err)
	}
	report := runner.Report()
	if report.Storage.Failed == 0 || report.Storage.Remaining == 0 {
		t.Fatalf("回读失败应非零，实际 %+v", report)
	}
	if err := CheckComplete(report); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("回读失败 CheckComplete 应 ErrIncomplete，实际 %v", err)
	}
}

func mustBlobKey(t *testing.T, digest string) string {
	t.Helper()
	key, ok := storage.BlobKey(digest)
	if !ok {
		t.Fatalf("非法 blob 摘要 %q", digest)
	}
	return key
}

func mustManifestKey(t *testing.T, digest string) string {
	t.Helper()
	key, ok := storage.ManifestKey(digest)
	if !ok {
		t.Fatalf("非法 manifest 摘要 %q", digest)
	}
	return key
}
