package registry_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"yaji/internal/db"
	"yaji/internal/dist"
	"yaji/internal/model"
	"yaji/internal/registry"
	"yaji/internal/storage"
)

// ---------- P1-08：按出现次数 Release / 可执行 GC / 对账 ----------

func refCount(t *testing.T, store *db.Store, digest string) int64 {
	t.Helper()
	row, err := db.One[struct {
		RefCount int64 `db:"ref_count"`
	}](context.Background(), store, `select ref_count from blobs where sha256=$1`, digest)
	if err != nil {
		return -1
	}
	return row.RefCount
}

// addSecondVersionWithSameFiles 在同一作品下新增一个 semver 不同的 published 版本，
// 使用相同文件内容（tarball 摘要因此相同），用于验证共享摘要按出现次数计数/释放。
func addSecondVersionWithSameFiles(t *testing.T, f *fixture, semver string) *model.WorkVersion {
	t.Helper()
	ctx := context.Background()
	versionID := "ver_reg2_" + f.nonce
	filesJSON, _ := json.Marshal(f.files)
	now := time.Now().UTC()
	if _, err := f.store.Exec(ctx, `insert into work_versions(id,work_id,semver,notes,status,digest,format_check,source_type,source_label,files,license,license_source,copyright,created_at,published_at)
		values($1,$2,$3,'第二版本','published',$4,'passed','upload','本地上传',$5,$6,'user',$7,$8,$8)`,
		versionID, f.work.ID, semver, "sha256:"+strings.Repeat("e", 64), []byte(filesJSON),
		[]byte(`{"kind":"spdx","id":"MIT","name":"MIT License"}`), []byte(`{"holder":"林见","years":"2020-2026"}`), now); err != nil {
		t.Fatalf("插入第二版本失败: %v", err)
	}
	distFiles := make([]dist.File, 0, len(f.content))
	for _, p := range []string{"SKILL.md", "references/format.md"} {
		distFiles = append(distFiles, dist.File{Path: p, Data: f.content[p]})
	}
	f.persistVersion(t, versionID, distFiles)
	version, err := db.One[model.WorkVersion](ctx, f.store, `select * from work_versions where id=$1`, versionID)
	if err != nil {
		t.Fatalf("读取第二版本失败: %v", err)
	}
	version.Decode()
	return version
}

func TestBlobsReleaseByOccurrenceAndGC(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.version.Decode()
	second := addSecondVersionWithSameFiles(t, f, "1.0.1")
	if f.version.DistSHA256 == nil || second.DistSHA256 == nil {
		t.Fatal("两个版本都应有 dist")
	}
	if *f.version.DistSHA256 != *second.DistSHA256 {
		t.Fatalf("相同文件内容应生成相同 tarball 摘要: %s vs %s", *f.version.DistSHA256, *second.DistSHA256)
	}
	fileDigest := f.files[0].SHA256
	// 相同 tarball 被 2 个版本引用；相同文件被 2 个版本各引用一次 → ref_count 均 2。
	if got := refCount(t, f.store, *f.version.DistSHA256); got != 2 {
		t.Fatalf("共享 tarball ref_count 应为 2，实际 %d", got)
	}
	if got := refCount(t, f.store, fileDigest); got != 2 {
		t.Fatalf("共享文件 ref_count 应为 2，实际 %d", got)
	}
	// 按出现次数 Release：每个版本释放 tarball+manifest+2 文件 = 4 次。
	released, missing := 0, 0
	if err := f.store.InTransaction(ctx, func(txCtx context.Context) error {
		r1, m1, err := f.service.Blobs.ReleaseVersionReferences(txCtx, f.store, f.version)
		if err != nil {
			return err
		}
		r2, m2, err := f.service.Blobs.ReleaseVersionReferences(txCtx, f.store, second)
		if err != nil {
			return err
		}
		released, missing = r1+r2, m1+m2
		return nil
	}); err != nil {
		t.Fatalf("按次数释放失败: %v", err)
	}
	if released != 8 || missing != 0 {
		t.Fatalf("应按出现次数释放 8 次且无缺失，实际 released=%d missing=%d", released, missing)
	}
	for _, digest := range []string{*f.version.DistSHA256, *f.version.ManifestSHA256, *second.ManifestSHA256, fileDigest} {
		if got := refCount(t, f.store, digest); got != 0 {
			t.Fatalf("释放后 %s ref_count 应为 0，实际 %d", digest, got)
		}
	}

	// P1-05：GC 删除前按 work_versions 真实引用复核；测试释放引用后必须同时删除版本行，
	// 否则仍被版本行引用，GC 会 fail-closed 跳过（旧夹具不代表真实删除作品流程）。
	if _, err := f.store.Exec(ctx, `delete from work_versions where id=$1 or id=$2`, f.version.ID, second.ID); err != nil {
		t.Fatalf("删除版本行失败: %v", err)
	}
	// 归零对象需超过保留期才被 GC；这里把 created_at 提前以验证候选筛选。
	if _, err := f.store.Exec(ctx, `update blobs set created_at=now()-interval '2 hours' where ref_count=0`); err != nil {
		t.Fatalf("调整 blob 时间失败: %v", err)
	}
	dry, err := f.service.Blobs.GCRun(ctx, true, 0, 100)
	if err != nil {
		t.Fatalf("GC dry-run 失败: %v", err)
	}
	if len(dry.Candidates) < 4 {
		t.Fatalf("GC dry-run 候选应包含共享/独立对象，实际 %d", len(dry.Candidates))
	}
	// 对象删除失败：保留 blobs 行待重试（R-11）。
	tarKey, _ := storage.BlobKey(*f.version.DistSHA256)
	failing := &failDeleteStore{Store: f.blob, failSubstring: tarKey}
	failingBlobs := registry.NewBlobs(failing, f.store)
	result, err := failingBlobs.GCRun(ctx, false, 0, 100)
	if err != nil {
		t.Fatalf("GC 执行（注入删除失败）应返回结果而非致命错误: %v", err)
	}
	if len(result.Failed) == 0 {
		t.Fatal("注入删除失败应记录 failed")
	}
	if got := refCount(t, f.store, *f.version.DistSHA256); got != 0 {
		t.Fatalf("删除失败时 blobs 行应保留（ref_count=0），实际 %d", got)
	}
	// 正常重试：删除成功，行/Object 清理。
	result2, err := f.service.Blobs.GCRun(ctx, false, 0, 100)
	if err != nil {
		t.Fatalf("GC 重试失败: %v", err)
	}
	// 上一轮已成功删除其它候选，只剩注入失败的对象需要重试。
	if len(result2.Removed) < 1 || len(result2.Failed) != 0 {
		t.Fatalf("GC 重试统计不正确: removed=%d failed=%d", len(result2.Removed), len(result2.Failed))
	}
	if _, err := f.blob.Get(ctx, tarKey); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("GC 后对象应删除，实际 err=%v", err)
	}
	if got := refCount(t, f.store, *f.version.DistSHA256); got != -1 {
		t.Fatalf("GC 后 blobs 行应删除，实际 ref_count=%d", got)
	}

	// advisory lock：另一个 GC 持锁时返回 ErrGCBusy。
	conn, err := f.store.Pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("获取连接失败: %v", err)
	}
	defer conn.Release()
	var locked bool
	if err := conn.QueryRow(ctx, `select pg_try_advisory_lock(0x59414A4947432026)`).Scan(&locked); err != nil || !locked {
		t.Fatalf("获取测试 advisory lock 失败: %v/%v", err, locked)
	}
	if _, err := f.service.Blobs.GCRun(ctx, true, 0, 100); !errors.Is(err, registry.ErrGCBusy) {
		t.Fatalf("持锁时 GC 应返回 ErrGCBusy，实际 %v", err)
	}
	if _, err := conn.Exec(ctx, `select pg_advisory_unlock(0x59414A4947432026)`); err != nil {
		t.Fatalf("释放测试 advisory lock 失败: %v", err)
	}
}

func TestBlobsReconcileRefCounts(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	// 人为破坏引用计数（模拟历史泄漏/漂移）。
	if _, err := f.store.Exec(ctx, `update blobs set ref_count=99 where sha256=$1`, *f.version.DistSHA256); err != nil {
		t.Fatalf("破坏 ref_count 失败: %v", err)
	}
	dry, err := f.service.Blobs.ReconcileRefCounts(ctx, true)
	if err != nil {
		t.Fatalf("对账 dry-run 失败: %v", err)
	}
	var found bool
	for _, diff := range dry.Changed {
		if diff.SHA256 == *f.version.DistSHA256 && diff.After == 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("对账 dry-run 应报告 tarball 99→1 差异: %+v", dry.Changed)
	}
	if got := refCount(t, f.store, *f.version.DistSHA256); got != 99 {
		t.Fatalf("dry-run 不应写库，实际 ref_count=%d", got)
	}
	if _, err := f.service.Blobs.ReconcileRefCounts(ctx, false); err != nil {
		t.Fatalf("对账执行失败: %v", err)
	}
	if got := refCount(t, f.store, *f.version.DistSHA256); got != 1 {
		t.Fatalf("对账后 ref_count 应为 1，实际 %d", got)
	}
	// 被引用但缺 blobs 行 → Missing（命令应非零退出）。
	fileDigest := f.files[0].SHA256
	if _, err := f.store.Exec(ctx, `delete from blobs where sha256=$1`, fileDigest); err != nil {
		t.Fatalf("删除文件 blob 行失败: %v", err)
	}
	missing, err := f.service.Blobs.ReconcileRefCounts(ctx, true)
	if err != nil {
		t.Fatalf("对账 Missing 检测失败: %v", err)
	}
	if len(missing.Missing) == 0 {
		t.Fatal("被引用但缺 blobs 行应进入 Missing")
	}
	// 恢复行，避免清理函数对不存在的对象报错。
	if _, err := f.store.Exec(ctx, `insert into blobs(sha256,size,content_type,ref_count,created_at) values($1,$2,'text/markdown',1,now())`,
		fileDigest, f.files[0].Size); err != nil {
		t.Fatalf("恢复文件 blob 行失败: %v", err)
	}
}

// ---------- P1-16：空文件（0 字节）内容寻址 ----------

func TestBlobsPutEmptyFile(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	ref, err := f.service.Blobs.Put(ctx, f.store, []byte{}, "application/octet-stream")
	if err != nil {
		t.Fatalf("空文件写入不应报错: %v", err)
	}
	if ref.Size != 0 || ref.SHA256 != "sha256:e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Fatalf("空文件摘要/大小不正确: %+v", ref)
	}
	data, err := f.service.Blobs.GetVerified(ctx, ref.SHA256, 0)
	if err != nil || len(data) != 0 {
		t.Fatalf("空文件回读失败: err=%v len=%d", err, len(data))
	}
	if got := refCount(t, f.store, ref.SHA256); got != 1 {
		t.Fatalf("空文件 ref_count 应为 1，实际 %d", got)
	}
	if _, err := f.store.Exec(ctx, `delete from blobs where sha256=$1`, ref.SHA256); err != nil {
		t.Fatalf("清理空文件行失败: %v", err)
	}
	if key, ok := storage.BlobKey(ref.SHA256); ok {
		_ = f.blob.Delete(ctx, key)
	}
}

// failDeleteStore 让匹配子串的 Delete 失败，其余委托给真实存储。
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
