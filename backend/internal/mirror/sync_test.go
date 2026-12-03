package mirror

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func mustSync(t *testing.T, srv *Server) SyncSummary {
	t.Helper()
	summary, err := srv.SyncNow(context.Background())
	if err != nil {
		t.Fatalf("同步失败: %v", err)
	}
	return summary
}

// TestSyncInitialAndOfflineRead 验证 sync 首轮同步后断网仍可读 packument/manifest/dist/files。
func TestSyncInitialAndOfflineRead(t *testing.T) {
	f := newFakeOrigin(t)
	newSamplePackage(t, f)
	srv, ts := newTestMirror(t, ModeSync, f.URL(), nil)

	summary := mustSync(t, srv)
	if summary.Packages != 1 || summary.Manifests != 1 || summary.Dists != 1 {
		t.Fatalf("同步摘要 = %+v", summary)
	}
	if summary.Files != 2 {
		t.Fatalf("同步文件数 = %d，期望 2", summary.Files)
	}
	if srv.Status().LastSyncAt == nil {
		t.Fatal("成功后 lastSyncAt 应为非空")
	}
	if !srv.Status().Healthy {
		t.Fatal("同步成功后应健康")
	}

	// 断网后仍可读：sync 模式请求只读本地缓存。
	f.setDown(true)
	before := len(f.requestsSnapshot())
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")
	packument := doGET(t, base, nil)
	requireStatus(t, packument, http.StatusOK)
	if mirror := packument.Header.Get("X-Yaji-Mirror"); mirror != "sync" {
		t.Fatalf("X-Yaji-Mirror = %q，期望 sync", mirror)
	}
	manifest := doGET(t, base+"/latest", nil)
	requireStatus(t, manifest, http.StatusOK)
	dist := doGET(t, base+"/latest/dist", nil)
	requireStatus(t, dist, http.StatusOK)
	file := doGET(t, base+"/latest/files/SKILL.md", nil)
	requireStatus(t, file, http.StatusOK)
	if !strings.Contains(string(file.Body), "周报") {
		t.Fatalf("离线文件内容 = %q", string(file.Body))
	}
	if ct := file.Header.Get("Content-Type"); !strings.Contains(ct, "text/plain") {
		t.Fatalf("文件 Content-Type = %q", ct)
	}
	catalog := doGET(t, ts.URL+"/api/registry/catalog", nil)
	requireStatus(t, catalog, http.StatusOK)
	var cat struct {
		Items []struct {
			Package string `json:"package"`
		} `json:"items"`
	}
	decodeBody(t, catalog, &cat)
	if len(cat.Items) != 1 || cat.Items[0].Package != "@linjian/weekly-notes" {
		t.Fatalf("本地 catalog = %+v", cat.Items)
	}
	wellKnown := doGET(t, ts.URL+"/api/registry/.well-known", nil)
	requireStatus(t, wellKnown, http.StatusOK)

	if after := len(f.requestsSnapshot()); after != before {
		t.Fatalf("sync 模式读请求不应回源：%d -> %d", before, after)
	}
	if stale := packument.Header.Get("X-Yaji-Stale"); stale != "" {
		t.Fatalf("同步成功后不应标记 stale：%q", stale)
	}

	unknown := doGET(t, pkgBaseURL(ts.URL, "linjian", "no-such-pkg"), nil)
	requireStatus(t, unknown, http.StatusNotFound)
}

// TestSyncIncrementalSince 验证第二轮使用一致性 snapshot 全量对账（仍能同步新增包）。
func TestSyncIncrementalSince(t *testing.T) {
	f := newFakeOrigin(t)
	firstPkg := f.addPackage("linjian", "alpha")
	f.addVersion(firstPkg, "1.0.0", map[string][]byte{"SKILL.md": []byte("# alpha\n")})
	srv, ts := newTestMirror(t, ModeSync, f.URL(), nil)
	mustSync(t, srv)

	reqs := f.requestsSnapshot()
	var catalogCalls int
	for _, req := range reqs {
		if req.Path == "/api/registry/catalog" {
			catalogCalls++
			if strings.Contains(req.RawQuery, "since=") {
				t.Fatalf("首轮 catalog 不应带 since：%q", req.RawQuery)
			}
		}
	}
	if catalogCalls != 1 {
		t.Fatalf("首轮 catalog 请求数 = %d，期望 1", catalogCalls)
	}

	secondPkg := f.addPackage("mingjing", "beta")
	f.addVersion(secondPkg, "2.0.0", map[string][]byte{"SKILL.md": []byte("# beta\n")})
	summary := mustSync(t, srv)
	if summary.Packages != 2 {
		t.Fatalf("snapshot 对账包数 = %d，期望 2（全量公开包）", summary.Packages)
	}

	var secondCatalogRaw string
	var alphaRequests []fakeOriginRequest
	for _, req := range f.requestsSnapshot() {
		if req.Path == "/api/registry/catalog" {
			secondCatalogRaw = req.RawQuery
		}
		if req.Path == "/api/registry/packages/linjian/alpha" {
			alphaRequests = append(alphaRequests, req)
		}
	}
	if !strings.Contains(secondCatalogRaw, "snapshot=1") {
		t.Fatalf("第二轮 catalog 应请求一致性 snapshot：%q", secondCatalogRaw)
	}
	if len(alphaRequests) < 2 {
		t.Fatalf("已缓存 packument 每轮应重验，实际请求 %d 次", len(alphaRequests))
	}
	if last := alphaRequests[len(alphaRequests)-1]; last.IfNoneMatch == "" {
		t.Fatalf("已缓存 packument 重验应带 If-None-Match（path=%s）", last.Path)
	}

	f.setDown(true)
	beta := doGET(t, pkgBaseURL(ts.URL, "mingjing", "beta"), nil)
	requireStatus(t, beta, http.StatusOK)
	alpha := doGET(t, pkgBaseURL(ts.URL, "linjian", "alpha"), nil)
	requireStatus(t, alpha, http.StatusOK)
}

// TestSyncTombstonePurge 验证 origin packument 404（下架/转私/删除）后同步清理该包缓存。
func TestSyncTombstonePurge(t *testing.T) {
	f := newFakeOrigin(t)
	pkg, _ := newSamplePackage(t, f)
	srv, ts := newTestMirror(t, ModeSync, f.URL(), nil)
	mustSync(t, srv)
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")
	requireStatus(t, doGET(t, base, nil), http.StatusOK)

	f.setRemoved(pkg, true)
	summary := mustSync(t, srv)
	if summary.Errors != 0 {
		t.Fatalf("tombstone 属预期状态，不应记同步错误：%+v", summary)
	}
	if srv.cache.Has(packumentKey("linjian", "weekly-notes")) {
		t.Fatal("tombstone 后 packument 缓存应被清理")
	}
	if srv.cache.Has(distKey("@linjian/weekly-notes", "1.0.0")) {
		t.Fatal("tombstone 后版本作用域缓存应被清理")
	}
	requireStatus(t, doGET(t, base, nil), http.StatusNotFound)
	requireStatus(t, doGET(t, base+"/1.0.0/dist", nil), http.StatusNotFound)
}

// TestSyncOriginDownAndRecovery 验证断网记 lastError/不健康，恢复后清零并更新 lastSyncAt。
func TestSyncOriginDownAndRecovery(t *testing.T) {
	f := newFakeOrigin(t)
	newSamplePackage(t, f)
	f.setDown(true)
	srv, _ := newTestMirror(t, ModeSync, f.URL(), nil)

	if _, err := srv.SyncNow(context.Background()); err == nil {
		t.Fatal("origin 不可达时同步应返回错误")
	}
	status := srv.Status()
	if status.Healthy {
		t.Fatalf("同步失败后不应健康：%+v", status)
	}
	if status.LastError == "" {
		t.Fatal("同步失败后 lastError 应非空")
	}
	if status.LastSyncAt != nil {
		t.Fatal("从未成功同步时 lastSyncAt 应为空")
	}

	f.setDown(false)
	mustSync(t, srv)
	status = srv.Status()
	if !status.Healthy || status.LastError != "" || status.LastSyncAt == nil {
		t.Fatalf("恢复后状态 = %+v", status)
	}
}

// TestSyncPurgesWithdrawnVersion 验证版本从 packument 消失时清理版本作用域缓存。
func TestSyncPurgesWithdrawnVersion(t *testing.T) {
	f := newFakeOrigin(t)
	pkg, _ := newSamplePackage(t, f)
	f.addVersion(pkg, "1.1.0", map[string][]byte{"SKILL.md": []byte("# v1.1\n")})
	srv, ts := newTestMirror(t, ModeSync, f.URL(), nil)
	mustSync(t, srv)
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")
	requireStatus(t, doGET(t, base+"/1.0.0/dist", nil), http.StatusOK)

	// 撤回 1.0.0：packument 只剩 1.1.0。
	f.mu.Lock()
	pkg.Versions = pkg.Versions[1:]
	pkg.UpdatedAt = pkg.UpdatedAt.Add(time.Hour)
	f.mu.Unlock()
	mustSync(t, srv)

	if srv.cache.Has(manifestKey("@linjian/weekly-notes", "1.0.0")) {
		t.Fatal("被撤回版本的 manifest 缓存应被清理")
	}
	requireStatus(t, doGET(t, base+"/1.0.0/dist", nil), http.StatusNotFound)
	requireStatus(t, doGET(t, base+"/1.1.0/dist", nil), http.StatusOK)
}

// TestSyncCatalogSnapshotPagination 验证 sync 模式本地 catalog 的 since/cursor 语义。
func TestSyncCatalogSnapshotPagination(t *testing.T) {
	f := newFakeOrigin(t)
	for _, name := range []string{"alpha", "beta", "gamma"} {
		pkg := f.addPackage("linjian", name)
		f.addVersion(pkg, "1.0.0", map[string][]byte{"SKILL.md": []byte("# " + name + "\n")})
	}
	f.mu.Lock()
	f.pageSize = 1
	f.mu.Unlock()
	srv, ts := newTestMirror(t, ModeSync, f.URL(), nil)
	mustSync(t, srv)

	res := doGET(t, ts.URL+"/api/registry/catalog", nil)
	requireStatus(t, res, http.StatusOK)
	var page struct {
		Items []struct {
			Package   string    `json:"package"`
			UpdatedAt time.Time `json:"updatedAt"`
		} `json:"items"`
		NextCursor string `json:"nextCursor"`
	}
	decodeBody(t, res, &page)
	if len(page.Items) != 3 {
		t.Fatalf("本地 catalog items = %d，期望 3（同步分页后合并）", len(page.Items))
	}
	// since 过滤。
	since := page.Items[1].UpdatedAt.UTC().Format(time.RFC3339Nano)
	filtered := doGET(t, ts.URL+"/api/registry/catalog?since="+url.QueryEscape(since), nil)
	requireStatus(t, filtered, http.StatusOK)
	var filteredPage struct {
		Items []struct {
			Package string `json:"package"`
		} `json:"items"`
	}
	decodeBody(t, filtered, &filteredPage)
	if len(filteredPage.Items) != 1 {
		t.Fatalf("since 过滤后 items = %d，期望 1", len(filteredPage.Items))
	}
	// 非法参数。
	requireStatus(t, doGET(t, ts.URL+"/api/registry/catalog?since=bad", nil), http.StatusBadRequest)
	requireStatus(t, doGET(t, ts.URL+"/api/registry/catalog?cursor=bad!", nil), http.StatusBadRequest)
	_ = srv
}

// TestSyncModeDoesNotContactOriginOnRead 验证 sync 模式未同步包不回源。
func TestSyncModeDoesNotContactOriginOnRead(t *testing.T) {
	f := newFakeOrigin(t)
	newSamplePackage(t, f)
	_, ts := newTestMirror(t, ModeSync, f.URL(), nil)
	before := len(f.requestsSnapshot())
	unknown := doGET(t, pkgBaseURL(ts.URL, "linjian", "weekly-notes"), nil)
	requireStatus(t, unknown, http.StatusNotFound)
	if after := len(f.requestsSnapshot()); after != before {
		t.Fatalf("sync 模式读路径不应回源：%d -> %d", before, after)
	}
}

// TestSyncStatusCounts 验证状态端点计数与持久化同步状态。
func TestSyncStatusCounts(t *testing.T) {
	f := newFakeOrigin(t)
	newSamplePackage(t, f)
	srv, ts := newTestMirror(t, ModeSync, f.URL(), nil)
	mustSync(t, srv)
	res := doGET(t, ts.URL+"/api/mirror/status", nil)
	requireStatus(t, res, http.StatusOK)
	var status Status
	decodeBody(t, res, &status)
	if status.Mode != "sync" || status.Packuments != 1 || status.Manifests != 1 || status.Dists != 1 {
		t.Fatalf("sync status = %+v", status)
	}
	if status.LastSyncAt == nil || status.LastError != "" || !status.Healthy {
		t.Fatalf("sync 健康字段 = %+v", status)
	}
	// 重启（同 cacheDir）后同步状态应持久化。
	cacheDir := srv.cfg.CacheDir
	cfg := srv.cfg
	cfg.CacheDir = cacheDir
	again, err := NewServer(cfg, nil)
	if err != nil {
		t.Fatalf("使用同一缓存目录重启失败: %v", err)
	}
	status2 := again.Status()
	if status2.LastSyncAt == nil {
		t.Fatal("重启后 lastSyncAt 应保留")
	}
	if status2.Packuments != 1 {
		t.Fatalf("重启后 packument 计数 = %d", status2.Packuments)
	}
}

// TestSyncSameTimestampAcrossPages 回归 P1-3：同一 UpdatedAt 跨页不能因推进 since 漏包。
func TestSyncSameTimestampAcrossPages(t *testing.T) {
	f := newFakeOrigin(t)
	f.pageSize = 2
	same := f.baseTime.Add(10 * time.Minute)
	var names []string
	for _, slug := range []string{"alpha", "beta", "gamma"} {
		pkg := f.addPackage("linjian", slug)
		pkg.UpdatedAt = same
		f.addVersion(pkg, "1.0.0", map[string][]byte{"SKILL.md": []byte("# " + slug + "\n")})
		names = append(names, slug)
	}
	srv, ts := newTestMirror(t, ModeSync, f.URL(), nil)
	summary := mustSync(t, srv)
	if summary.Packages != 3 {
		t.Fatalf("同时间戳三个包应全部同步，实际 %+v", summary)
	}
	f.setDown(true)
	for _, slug := range names {
		resp := doGET(t, pkgBaseURL(ts.URL, "linjian", slug), nil)
		requireStatus(t, resp, http.StatusOK)
	}
}

// TestPurgeEpochRejectsInFlightWrite 证明 purge 后旧代次回源响应不能写入缓存。
func TestPurgeEpochRejectsInFlightWrite(t *testing.T) {
	f := newFakeOrigin(t)
	srv, _ := newTestMirror(t, ModeProxy, f.URL(), nil)
	pkg := packageKey("linjian", "alpha")
	oldEpoch := srv.purgeEpochFor(pkg)
	srv.bumpPurgeEpoch(pkg)
	called := false
	err := srv.withPurgeEpoch(pkg, oldEpoch, func() error { called = true; return nil })
	if !errors.Is(err, errPurgeRace) || called {
		t.Fatalf("旧代次写入应被拒绝，err=%v called=%v", err, called)
	}
}

// TestSyncStateSaveFailureUnhealthy 回归 P2-9：状态文件写失败不能报告 healthy=true。
func TestSyncStateSaveFailureUnhealthy(t *testing.T) {
	f := newFakeOrigin(t)
	pkg := f.addPackage("linjian", "alpha")
	f.addVersion(pkg, "1.0.0", map[string][]byte{"SKILL.md": []byte("# alpha\n")})
	srv, _ := newTestMirror(t, ModeSync, f.URL(), nil)
	srv.statePath = t.TempDir() // 目录不能作为文件原子替换目标
	if _, err := srv.SyncNow(context.Background()); err == nil {
		t.Fatal("状态文件不可写时 SyncNow 应返回错误")
	}
	st := srv.Status()
	if st.Healthy || st.LastError == "" {
		t.Fatalf("状态持久化失败后应 unhealthy 且有错误，实际 %+v", st)
	}
}

// TestPurgeGateBlocksNewFetchUntilDelete 证明 purge 的 bump/delete 期间，新回源
// 会等待；旧回源代次写入被拒绝。不能替代真实 origin 暂停测试，但覆盖门本身。
func TestPurgeGateBlocksNewFetchUntilDelete(t *testing.T) {
	f := newFakeOrigin(t)
	srv, _ := newTestMirror(t, ModeProxy, f.URL(), nil)
	pkg := packageKey("linjian", "alpha")
	srv.beginPurge(pkg)
	started := make(chan fetchEpoch, 1)
	go func() { started <- srv.beginFetch(pkg) }()
	select {
	case <-started:
		t.Fatal("purge 未结束前新回源不应拿到代次")
	case <-time.After(20 * time.Millisecond):
	}
	srv.endPurge(pkg)
	select {
	case epoch := <-started:
		if epoch.purge == 0 {
			t.Fatal("purge 后应拿到递增代次")
		}
	case <-time.After(time.Second):
		t.Fatal("purge 结束后新回源未继续")
	}
}

// TestPurgeRacesInFlightPackument: 真实暂停 origin 响应 → purge → 放行，
// 旧响应不得把下架前 packument 写回缓存。
func TestPurgeRacesInFlightPackument(t *testing.T) {
	f := newFakeOrigin(t)
	newSamplePackage(t, f)
	f.mu.Lock()
	f.packumentStarted = make(chan struct{}, 1)
	f.packumentGate = make(chan struct{})
	started, gate := f.packumentStarted, f.packumentGate
	f.mu.Unlock()
	srv, _ := newTestMirror(t, ModeProxy, f.URL(), nil)
	type result struct {
		err error
	}
	done := make(chan result, 1)
	go func() {
		_, err := srv.refreshPackument(context.Background(), "linjian", "weekly-notes")
		done <- result{err: err}
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("回源未到达 packument 阻塞点")
	}
	pkg := packageKey("linjian", "weekly-notes")
	srv.beginPurge(pkg)
	_, _ = srv.cache.PurgePackage(pkg)
	f.setRemoved(f.lookupPackage("linjian", "weekly-notes"), true) // 下架后重试应 404，而不是再缓存旧体
	srv.endPurge(pkg)
	close(gate)
	select {
	case r := <-done:
		if r.err == nil {
			t.Fatal("purge 后旧回源不应成功返回")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("回源未返回")
	}
	if srv.cache.Has(packumentKey("linjian", "weekly-notes")) {
		t.Fatal("purge 后旧 packument 被写回")
	}
}
