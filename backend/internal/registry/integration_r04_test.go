package registry_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"yaji/internal/registry"
	"yaji/internal/storage"
)

// pausePutStore 在 Put 写对象前挂起，用于构造“对象已持锁、尚未登记引用”的同步点。
type pausePutStore struct {
	storage.Store
	entered chan string
	release chan struct{}
}

func (p *pausePutStore) Put(ctx context.Context, key string, data []byte, contentType string) error {
	select {
	case p.entered <- key:
	default:
	}
	<-p.release
	return p.Store.Put(ctx, key, data, contentType)
}

func waitChan[T any](t *testing.T, ch <-chan T, timeout time.Duration, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(timeout):
		t.Fatalf("%s 超时（%s）", what, timeout)
		var zero T
		return zero
	}
}

func assertBlocked[T any](t *testing.T, ch <-chan T, what string) {
	t.Helper()
	select {
	case v := <-ch:
		t.Fatalf("%s 不应在持锁期间完成，实际返回 %+v", what, v)
	case <-time.After(150 * time.Millisecond):
	}
}

func insertExpiredBlob(t *testing.T, f *fixture, digest string, refCount int) {
	t.Helper()
	ctx := context.Background()
	if _, err := f.store.Exec(ctx, `insert into blobs(sha256,size,content_type,ref_count,created_at)
		values($1,10,'application/octet-stream',$2,now()-interval '2 hours')
		on conflict (sha256) do update set ref_count=excluded.ref_count, created_at=excluded.created_at`, digest, refCount); err != nil {
		t.Fatalf("插入 blob 行失败: %v", err)
	}
}

func getRefCount(t *testing.T, f *fixture, digest string) int64 {
	t.Helper()
	var n int64
	if err := f.store.QueryRow(context.Background(), `select ref_count from blobs where sha256=$1`, digest).Scan(&n); err != nil {
		t.Fatalf("读取 ref_count 失败: %v", err)
	}
	return n
}

func cleanupBlobRow(t *testing.T, f *fixture, digest string) {
	t.Helper()
	_, _ = f.store.Exec(context.Background(), `delete from blobs where sha256=$1`, digest)
	if key, ok := storage.BlobKey(digest); ok {
		_ = f.blob.Delete(context.Background(), key)
	}
}

// R-04：Put vs GC（含 reuse-expired）——Put 持摘要锁写对象+登记引用，
// GC 不得在中间删除该对象；最终对象存在、ref_count 正确。
func TestR04PutVsGCReuseExpired(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	data := []byte("r04-shared-bytes")
	digest := "sha256:" + storage.SHA256Hex(data)
	insertExpiredBlob(t, f, digest, 0)
	defer cleanupBlobRow(t, f, digest)

	pause := &pausePutStore{Store: f.blob, entered: make(chan string, 1), release: make(chan struct{})}
	putBlobs := registry.NewBlobs(pause, f.store)
	putDone := make(chan error, 1)
	go func() {
		_, err := putBlobs.Put(ctx, f.store, data, "application/octet-stream")
		putDone <- err
	}()
	waitChan(t, pause.entered, 2*time.Second, "Put 进入对象写同步点")

	gcDone := make(chan *registry.GCResult, 1)
	gcErr := make(chan error, 1)
	go func() {
		res, err := f.service.Blobs.GCRun(ctx, false, 0, 100)
		gcDone <- res
		gcErr <- err
	}()
	// GC 必须被摘要锁挡住；不能删掉 Put 即将登记引用的对象。
	assertBlocked(t, gcDone, "GC（Put 持锁期间）")
	close(pause.release)
	if err := waitChan(t, putDone, 5*time.Second, "Put 完成"); err != nil {
		t.Fatalf("Put 失败: %v", err)
	}
	gcResult := waitChan(t, gcDone, 10*time.Second, "GC 完成")
	if err := waitChan(t, gcErr, time.Second, "GC 错误"); err != nil {
		t.Fatalf("GC 失败: %v", err)
	}
	if len(gcResult.Removed) != 0 {
		t.Fatalf("GC 不应删除已被 Put 引用的对象: %+v", gcResult)
	}
	if got := getRefCount(t, f, digest); got != 1 {
		t.Fatalf("并发后 ref_count 应为 1，实际 %d", got)
	}
	key, _ := storage.BlobKey(digest)
	if got, err := f.blob.Get(ctx, key); err != nil || string(got) != string(data) {
		t.Fatalf("对象字节丢失/tampered: err=%v data=%q", err, got)
	}
}

// R-04：Release vs Put —— 两者都持同一摘要锁；Put 先登记再释放，
// 不会出现“释放把并发新增引用减掉”或对象被误删。
func TestR04ReleaseVsPut(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	data := []byte("r04-release-put")
	digest := "sha256:" + storage.SHA256Hex(data)
	key, _ := storage.BlobKey(digest)
	if err := f.blob.Put(ctx, key, data, "application/octet-stream"); err != nil {
		t.Fatalf("写入对象失败: %v", err)
	}
	insertExpiredBlob(t, f, digest, 1)
	defer cleanupBlobRow(t, f, digest)

	pause := &pausePutStore{Store: f.blob, entered: make(chan string, 1), release: make(chan struct{})}
	putBlobs := registry.NewBlobs(pause, f.store)
	putDone := make(chan error, 1)
	go func() {
		_, err := putBlobs.Put(ctx, f.store, data, "application/octet-stream")
		putDone <- err
	}()
	waitChan(t, pause.entered, 2*time.Second, "Put 进入同步点")

	releaseDone := make(chan int, 1)
	releaseErr := make(chan error, 1)
	go func() {
		released, missing, _ := f.service.Blobs.ReleaseVersionReferences(ctx, f.store, f.version)
		_ = released
		_ = missing
		// 这里直接用单摘要释放，制造 Release vs Put；版本 helper 的锁集合与版本无关。
		ok, rerr := f.service.Blobs.Release(ctx, f.store, digest)
		if rerr == nil && !ok {
			rerr = errors.New("release 未命中")
		}
		releaseDone <- 1
		releaseErr <- rerr
	}()
	assertBlocked(t, releaseDone, "Release（Put 持锁期间）")
	close(pause.release)
	if err := waitChan(t, putDone, 5*time.Second, "Put 完成"); err != nil {
		t.Fatalf("Put 失败: %v", err)
	}
	waitChan(t, releaseDone, 10*time.Second, "Release 完成")
	if err := waitChan(t, releaseErr, time.Second, "Release 错误"); err != nil {
		t.Fatalf("Release 失败: %v", err)
	}
	// 初始 1 + Put +1 - Release 1 = 1。
	if got := getRefCount(t, f, digest); got != 1 {
		t.Fatalf("Release vs Put 后 ref_count 应为 1，实际 %d", got)
	}
	if got, err := f.blob.Get(ctx, key); err != nil || string(got) != string(data) {
		t.Fatalf("对象字节丢失: err=%v", err)
	}
}

// Office derivatives are real blob references: reconcile must not zero them,
// and deleting the version must release the derived PDF.
func TestDerivativeReferenceSurvivesReconcileAndReleases(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	data := []byte("%PDF-1.4\nderivative-reference-test")
	ref, err := f.service.Blobs.Put(ctx, f.store, data, "application/pdf")
	if err != nil {
		t.Fatalf("写入派生 PDF 失败: %v", err)
	}
	if _, err := f.store.Exec(ctx, `insert into version_preview_derivatives(version_id,source_path,format,status,pdf_sha256,pdf_size,pages)
		values($1,'source.docx','docx','ready',$2,$3,1)`, f.version.ID, ref.SHA256, ref.Size); err != nil {
		t.Fatalf("插入派生行失败: %v", err)
	}
	if got := getRefCount(t, f, ref.SHA256); got != 1 {
		t.Fatalf("派生 PDF 初始 ref_count=%d，期望 1", got)
	}
	result, err := f.service.Blobs.ReconcileRefCounts(ctx, false)
	if err != nil {
		t.Fatalf("对账失败: %v", err)
	}
	for _, change := range result.Changed {
		if change.SHA256 == ref.SHA256 {
			t.Fatalf("对账不应把派生 PDF 归零: %+v", change)
		}
	}
	if got := getRefCount(t, f, ref.SHA256); got != 1 {
		t.Fatalf("对账后派生 PDF ref_count=%d，期望 1", got)
	}
	if _, _, err := f.service.Blobs.ReleaseVersionReferences(ctx, f.store, f.version); err != nil {
		t.Fatalf("释放版本引用失败: %v", err)
	}
	if got := getRefCount(t, f, ref.SHA256); got != 0 {
		t.Fatalf("删版后派生 PDF ref_count=%d，期望 0", got)
	}
}

// R-04：Reconcile vs Put —— 对账持锁内重读，不能把并发新增引用覆盖成旧值。
func TestR04ReconcileVsPut(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	// 使用 fixture 版本真实引用的文件摘要：Reconcile 的“正确值”为 1（版本引用一次）。
	data := f.content["SKILL.md"]
	digest := f.files[0].SHA256
	key, _ := storage.BlobKey(digest)
	if err := f.blob.Put(ctx, key, data, "application/octet-stream"); err != nil {
		t.Fatalf("写入对象失败: %v", err)
	}
	insertExpiredBlob(t, f, digest, 99) // 故意漂移；fixture 版本引用 2 个文件+dist/manifest，digest 为额外对象
	defer cleanupBlobRow(t, f, digest)

	pause := &pausePutStore{Store: f.blob, entered: make(chan string, 1), release: make(chan struct{})}
	putBlobs := registry.NewBlobs(pause, f.store)
	putDone := make(chan error, 1)
	go func() {
		_, err := putBlobs.Put(ctx, f.store, data, "application/octet-stream")
		putDone <- err
	}()
	waitChan(t, pause.entered, 2*time.Second, "Put 进入同步点")

	reconcileDone := make(chan *registry.ReconcileResult, 1)
	reconcileErr := make(chan error, 1)
	go func() {
		res, err := f.service.Blobs.ReconcileRefCounts(ctx, false)
		reconcileDone <- res
		reconcileErr <- err
	}()
	assertBlocked(t, reconcileDone, "Reconcile（Put 持锁期间）")
	close(pause.release)
	if err := waitChan(t, putDone, 5*time.Second, "Put 完成"); err != nil {
		t.Fatalf("Put 失败: %v", err)
	}
	waitChan(t, reconcileDone, 15*time.Second, "Reconcile 完成")
	if err := waitChan(t, reconcileErr, time.Second, "Reconcile 错误"); err != nil {
		t.Fatalf("Reconcile 失败: %v", err)
	}
	// 对账锁内重读后：该摘要被 fixture 版本引用 1 次，最终 ref_count 必须为 1；
	// 若对账在锁外统计再写回，会把并发 Put 的登记覆盖为错误值。
	if got := getRefCount(t, f, digest); got != 1 {
		t.Fatalf("对账不得覆盖并发 Put 的引用，期望 1，实际 %d", got)
	}
	if got, err := f.blob.Get(ctx, key); err != nil || string(got) != string(data) {
		t.Fatalf("对象字节丢失: err=%v", err)
	}
}
