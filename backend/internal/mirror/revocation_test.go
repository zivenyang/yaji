package mirror

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// errorCodeUnsafe 读取 JSON 错误码（非错误响应返回空）。
func errorCodeUnsafe(body []byte) string {
	var payload struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &payload)
	return payload.Error.Code
}

// ---------- 测试工具 ----------

// fastTTLProxy 让每次代理请求都重新回源，便于验证“下一次请求即拒绝”。
func fastTTLProxy(c *Config) {
	c.PackumentTTL = time.Nanosecond
	c.ManifestTTL = time.Nanosecond
	c.DistTTL = time.Nanosecond
	c.FileTTL = time.Nanosecond
}

func warmProxyTwoVersions(t *testing.T, f *fakeOrigin) (*Server, *httptest.Server, *fakePackage) {
	t.Helper()
	pkg, _ := newSamplePackage(t, f)
	f.addVersion(pkg, "1.1.0", map[string][]byte{"SKILL.md": []byte("# v2\n")})
	srv, ts := newTestMirror(t, ModeProxy, f.URL(), fastTTLProxy)
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")
	for _, path := range []string{
		"", "/1.0.0", "/1.0.0/dist", "/1.0.0/files/SKILL.md", "/1.1.0", "/1.1.0/dist",
	} {
		requireStatus(t, doGET(t, base+path, nil), http.StatusOK)
	}
	return srv, ts, pkg
}

func warmSyncTwoVersions(t *testing.T, f *fakeOrigin) (*Server, *httptest.Server, *fakePackage) {
	t.Helper()
	pkg, _ := newSamplePackage(t, f)
	f.addVersion(pkg, "1.1.0", map[string][]byte{"SKILL.md": []byte("# v2\n")})
	srv, ts := newTestMirror(t, ModeSync, f.URL(), nil)
	if _, err := srv.SyncNow(context.Background()); err != nil {
		t.Fatalf("首轮同步失败: %v", err)
	}
	return srv, ts, pkg
}

// restartMirror 用同一缓存目录重启镜像，验证判定与缓存行为跨进程持久化。
func restartMirror(t *testing.T, srv *Server) (*Server, *httptest.Server) {
	t.Helper()
	cfg := srv.cfg
	again, err := NewServer(cfg, nil)
	if err != nil {
		t.Fatalf("使用同一缓存目录重启镜像失败: %v", err)
	}
	ts := httptest.NewServer(again.Handler())
	t.Cleanup(ts.Close)
	return again, ts
}

func requireNoStale(t *testing.T, res httpResult, context string) {
	t.Helper()
	if res.Header.Get("X-Yaji-Stale") != "" {
		t.Fatalf("%s 不应回退 stale（X-Yaji-Stale=%q）", context, res.Header.Get("X-Yaji-Stale"))
	}
}

func requireErrorCode(t *testing.T, res httpResult, wantStatus int, wantCode string) {
	t.Helper()
	requireStatus(t, res, wantStatus)
	if code := errorCode(t, res); code != wantCode {
		t.Fatalf("错误码 = %q，期望 %q；响应体：%s", code, wantCode, string(res.Body))
	}
}

func requireVersionServable(t *testing.T, srv *Server, pkg, version string, want bool, context string) {
	t.Helper()
	ref, servable := srv.versionDecisionFor(pkg, version)
	if want && (ref != nil || !servable) {
		t.Fatalf("%s：版本 %s 应可服务，实际 refusal=%+v servable=%v", context, version, ref, servable)
	}
	if !want && ref == nil && servable {
		t.Fatalf("%s：版本 %s 不应可服务", context, version)
	}
}

// ---------- 1. 拒绝落盘失败仍拒绝；重启后必须重验 ----------

func TestRefusalPersistFailureStillRefuses(t *testing.T) {
	f := newFakeOrigin(t)
	srv, ts, _ := warmProxyTwoVersions(t, f)
	pkg := packageKey("linjian", "weekly-notes")
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")
	cacheDir := srv.cfg.CacheDir

	// 注入判定落盘失败：拒绝仍须在内存生效，缓存清理后重启不能服务旧字节。
	srv.persistDecisions = func(string, []byte, os.FileMode) error {
		return errors.New("injected decision persist failure")
	}
	f.setAllowDownload(false)

	first := doGET(t, base+"/1.0.0/dist", nil)
	requireErrorCode(t, first, http.StatusForbidden, "download_disabled")
	requireNoStale(t, first, "关下载拒绝")
	if srv.cache.Has(distKey(pkg, "1.0.0")) || srv.cache.Has(manifestKey(pkg, "1.0.0")) {
		t.Fatal("拒绝后必须清理该作品所有版本字节")
	}

	// 同一进程内第二次请求仍拒绝（不能因落盘失败而放行）。
	second := doGET(t, base+"/1.1.0/dist", nil)
	requireErrorCode(t, second, http.StatusForbidden, "download_disabled")

	// 重启（判定未落盘，但字节缓存已清理；origin 此时不可达）：
	// 不允许返回 200/旧字节，必须重新确认。
	f.setTransportDown(true)
	restarted, rts := restartMirror(t, srv)
	if restarted.cache.Dir() != cacheDir {
		t.Fatalf("重启缓存目录 = %q，期望 %q", restarted.cache.Dir(), cacheDir)
	}
	afterRestart := doGET(t, pkgBaseURL(rts.URL, "linjian", "weekly-notes")+"/1.0.0/dist", nil)
	if afterRestart.Status == http.StatusOK {
		t.Fatalf("拒绝落盘失败后重启仍服务了旧字节：%s", string(afterRestart.Body))
	}
	requireNoStale(t, afterRestart, "拒绝落盘失败 + 重启")

	// 公开 packument 不受“关下载”影响：仍给出已确认的公开元数据（允许 stale 标记）。
	packument := doGET(t, pkgBaseURL(rts.URL, "linjian", "weekly-notes"), nil)
	requireStatus(t, packument, http.StatusOK)
	if code := errorCodeUnsafe(packument.Body); code != "" {
		t.Fatalf("packument 不应是错误响应：code=%q", code)
	}
}

// TestBytesRefusalSurvivesRestart 验证 403 download_disabled 拒绝原子落盘：
// 重启后即使源站不可达，仍返回 403 而不是缓存旧字节。
func TestBytesRefusalSurvivesRestart(t *testing.T) {
	f := newFakeOrigin(t)
	srv, ts, _ := warmProxyTwoVersions(t, f)
	pkg := packageKey("linjian", "weekly-notes")
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")

	f.setAllowDownload(false)
	requireErrorCode(t, doGET(t, base+"/1.0.0/dist", nil), http.StatusForbidden, "download_disabled")
	if srv.cache.Has(distKey(pkg, "1.0.0")) || srv.cache.Has(distKey(pkg, "1.1.0")) ||
		srv.cache.Has(manifestKey(pkg, "1.0.0")) || srv.cache.Has(manifestKey(pkg, "1.1.0")) {
		t.Fatal("download_disabled 必须停止该作品所有已缓存版本的字节")
	}
	if !srv.cache.Has(packumentKey("linjian", "weekly-notes")) {
		t.Fatal("download_disabled 不应删除仍公开的 packument")
	}

	// 重启后源站不可达：持久化拒绝必须优先于缓存/离线规则。
	f.setTransportDown(true)
	restarted, rts := restartMirror(t, srv)
	if ref, _ := restarted.packumentDecision(pkg); ref != nil {
		t.Fatalf("前置条件：作品元数据仍公开，不应有作品级拒绝：%+v", ref)
	}
	res := doGET(t, pkgBaseURL(rts.URL, "linjian", "weekly-notes")+"/1.0.0/dist", nil)
	requireErrorCode(t, res, http.StatusForbidden, "download_disabled")
	requireNoStale(t, res, "重启后的持久化关下载拒绝")

	// 仍公开的 packument 继续可读（离线 stale），不被字节拒绝牵连。
	packument := doGET(t, pkgBaseURL(rts.URL, "linjian", "weekly-notes"), nil)
	requireStatus(t, packument, http.StatusOK)
	if got := packument.Header.Get("X-Yaji-Stale"); got != "1" {
		t.Fatalf("源站不可达时 packument 应为 stale 表示（实际 %q）", got)
	}
}

// TestPurgeFailureKeepsRefusal 验证清理失败不解除拒绝；重启后拒绝仍生效。
func TestPurgeFailureKeepsRefusal(t *testing.T) {
	f := newFakeOrigin(t)
	srv, ts, _ := warmProxyTwoVersions(t, f)
	pkg := packageKey("linjian", "weekly-notes")
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")

	srv.removeCacheEntries = func(func(Entry) bool) (int, error) {
		return 0, errors.New("injected purge failure")
	}
	f.setAllowDownload(false)
	requireErrorCode(t, doGET(t, base+"/1.0.0/dist", nil), http.StatusForbidden, "download_disabled")
	if !srv.cache.Has(distKey(pkg, "1.0.0")) {
		t.Fatal("前置条件：注入清理失败后缓存条目应仍在")
	}
	// 清理失败，但拒绝已持久化：进程内再次请求仍拒绝，不返回旧字节。
	second := doGET(t, base+"/1.1.0/dist", nil)
	requireErrorCode(t, second, http.StatusForbidden, "download_disabled")
	requireNoStale(t, second, "清理失败 + 关下载拒绝")

	// 重启：缓存里仍有旧条目，但持久化拒绝必须先于缓存生效。
	f.setTransportDown(true)
	restarted, rts := restartMirror(t, srv)
	restartedPkg := packageKey("linjian", "weekly-notes")
	if !restarted.cache.Has(distKey(restartedPkg, "1.0.0")) {
		t.Fatal("前置条件：重启后旧 dist 条目应仍在（模拟清理失败）")
	}
	afterRestart := doGET(t, pkgBaseURL(rts.URL, "linjian", "weekly-notes")+"/1.0.0/dist", nil)
	requireErrorCode(t, afterRestart, http.StatusForbidden, "download_disabled")
	requireNoStale(t, afterRestart, "清理失败 + 重启后的持久化拒绝")
}

// ---------- 2. 迟到回源不得复活缓存（持久代次比较） ----------

func TestOlderFetchCannotCommitAfterRefusal(t *testing.T) {
	f := newFakeOrigin(t)
	newSamplePackage(t, f)
	srv, _ := newTestMirror(t, ModeProxy, f.URL(), nil)
	pkg := packageKey("linjian", "weekly-notes")

	tok := srv.beginFetch(pkg)
	rec := srv.recordRefusal(&tok, refusalScopeVersion, pkg, "1.0.0", &originResponse{
		Status:      http.StatusNotFound,
		Body:        []byte(`{"error":{"code":"version_not_found"}}`),
		ContentType: "application/json; charset=utf-8",
	})
	if rec == nil || rec.Scope != refusalScopeVersion {
		t.Fatalf("拒绝记录 = %+v", rec)
	}
	called := false
	err := srv.withFetchEpoch(pkg, tok, func() error {
		called = true
		return nil
	})
	if !errors.Is(err, errStaleFetch) || called {
		t.Fatalf("较早回源代次的写入必须被拒绝：err=%v called=%v", err, called)
	}
}

// TestLatePackumentResponseCannotReviveCache 真实暂停 origin 响应 → 记录下架拒绝 →
// 放行旧 200 响应，迟到的旧 packument 不得写回缓存。
func TestLatePackumentResponseCannotReviveCache(t *testing.T) {
	f := newFakeOrigin(t)
	pkg, _ := newSamplePackage(t, f)
	f.mu.Lock()
	f.packumentStarted = make(chan struct{}, 1)
	f.packumentGate = make(chan struct{})
	started, gate := f.packumentStarted, f.packumentGate
	f.mu.Unlock()

	srv, _ := newTestMirror(t, ModeProxy, f.URL(), nil)
	pkgKey := packageKey("linjian", "weekly-notes")

	done := make(chan error, 1)
	go func() {
		_, err := srv.refreshPackument(context.Background(), "linjian", "weekly-notes")
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("回源未到达 packument 阻塞点")
	}

	// 解除阻塞（让后续请求直接返回），并让作品下架。
	f.mu.Lock()
	f.packumentStarted = nil
	f.packumentGate = nil
	f.mu.Unlock()
	f.setRemoved(pkg, true)

	// 较新的权威观察：404 → 记录作品级拒绝并清理。
	if _, err := srv.refreshPackument(context.Background(), "linjian", "weekly-notes"); err == nil {
		t.Fatal("作品下架后回源应返回明确拒绝")
	}
	if srv.cache.Has(packumentKey("linjian", "weekly-notes")) {
		t.Fatal("下架拒绝后 packument 缓存应被清理")
	}

	close(gate)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("迟到的旧响应不得成功写回缓存")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("迟到回源未返回")
	}
	if srv.cache.Has(packumentKey("linjian", "weekly-notes")) {
		t.Fatal("迟到的较早回源响应不得复活缓存")
	}
	if ref, _ := srv.packumentDecision(pkgKey); ref == nil {
		t.Fatal("作品级拒绝应保持生效")
	}
}

// ---------- 3. download_disabled 与普通 403 / 5xx 的区分 ----------

func TestDownloadDisabledVsGatewayForbidden(t *testing.T) {
	f := newFakeOrigin(t)
	srv, ts, _ := warmProxyTwoVersions(t, f)
	pkg := packageKey("linjian", "weekly-notes")
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")

	// 普通网关 403：不可用（502），不是拒绝，不清理缓存、不回退 stale。
	f.setOrdinaryForbidden(true)
	gateway := doGET(t, base+"/1.0.0/dist", nil)
	requireErrorCode(t, gateway, http.StatusBadGateway, "origin_unavailable")
	requireNoStale(t, gateway, "普通网关 403")
	if !srv.cache.Has(distKey(pkg, "1.0.0")) {
		t.Fatal("普通网关 403 不得当作拒绝清理缓存")
	}
	requireVersionServable(t, srv, pkg, "1.0.0", true, "普通网关 403 之后")

	// 5xx：不可用（502），同样不得回退 stale。
	f.setOrdinaryForbidden(false)
	f.setDown(true)
	degraded := doGET(t, base+"/1.0.0/dist", nil)
	requireErrorCode(t, degraded, http.StatusBadGateway, "origin_unavailable")
	requireNoStale(t, degraded, "5xx")
	if !srv.cache.Has(distKey(pkg, "1.0.0")) {
		t.Fatal("5xx 不得当作拒绝清理缓存")
	}
	f.setDown(false)

	// 源站恢复后仍可正常服务（普通 403/5xx 未污染判定）。
	requireStatus(t, doGET(t, base+"/1.0.0/dist", nil), http.StatusOK)

	// download_disabled：作品全部版本字节停止，packument 保留。
	f.setAllowDownload(false)
	refused := doGET(t, base+"/1.0.0/dist", nil)
	requireErrorCode(t, refused, http.StatusForbidden, "download_disabled")
	requireNoStale(t, refused, "download_disabled")
	for _, key := range []string{
		distKey(pkg, "1.0.0"), distKey(pkg, "1.1.0"),
		manifestKey(pkg, "1.0.0"), manifestKey(pkg, "1.1.0"),
	} {
		if srv.cache.Has(key) {
			t.Fatalf("download_disabled 后版本字节缓存 %q 应被清理", key)
		}
	}
	if !srv.cache.Has(packumentKey("linjian", "weekly-notes")) {
		t.Fatal("download_disabled 不应删除公开 packument")
	}
	requireStatus(t, doGET(t, base, nil), http.StatusOK)
	requireErrorCode(t, doGET(t, base+"/1.1.0/dist", nil), http.StatusForbidden, "download_disabled")

	// 恢复：只有“拒绝之后的权威精确版允许结果”才能逐版恢复。
	f.setAllowDownload(true)
	requireVersionServable(t, srv, pkg, "1.0.0", false, "重新开启下载但尚未复核")
	requireVersionServable(t, srv, pkg, "1.1.0", false, "重新开启下载但尚未复核")
	requireStatus(t, doGET(t, base+"/1.0.0", nil), http.StatusOK)
	requireVersionServable(t, srv, pkg, "1.0.0", true, "精确版 manifest 允许后")
	// 其他版本不能因 packument 200 或相同 SHA 被批量恢复。
	requireVersionServable(t, srv, pkg, "1.1.0", false, "另一版本尚未逐版复核")
	requireStatus(t, doGET(t, base+"/1.1.0", nil), http.StatusOK)
	requireVersionServable(t, srv, pkg, "1.1.0", true, "逐版精确 manifest 允许后")
	requireStatus(t, doGET(t, base+"/1.0.0/dist", nil), http.StatusOK)
	requireStatus(t, doGET(t, base+"/1.1.0/dist", nil), http.StatusOK)

	// 再次关闭下载：新的权威 403 必须重新撤销已恢复的版本（不能因旧的同码拒绝而忽略）。
	f.setAllowDownload(false)
	requireErrorCode(t, doGET(t, base+"/1.0.0/dist", nil), http.StatusForbidden, "download_disabled")
	requireVersionServable(t, srv, pkg, "1.0.0", false, "再次关下载后")
}

// ---------- 4. packument 404/410 与精确版 manifest 404/410 的作用域区分 ----------

func TestPackumentAndVersionRefusalScopes(t *testing.T) {
	f := newFakeOrigin(t)
	srv, ts, pkg := warmProxyTwoVersions(t, f)
	pkgKey := packageKey("linjian", "weekly-notes")
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")

	// 精确版 manifest 404：只拒绝该版本，packument 与其他版本不受影响。
	f.setVersionManifestStatus("linjian", "weekly-notes", "1.0.0", http.StatusNotFound)
	version404 := doGET(t, base+"/1.0.0", nil)
	requireErrorCode(t, version404, http.StatusNotFound, "version_not_found")
	requireNoStale(t, version404, "版本级 404")
	ref, servable := srv.versionDecisionFor(pkgKey, "1.0.0")
	if ref == nil || ref.Scope != refusalScopeVersion || servable {
		t.Fatalf("版本级 404 判定 = %+v servable=%v", ref, servable)
	}
	if srv.cache.Has(manifestKey(pkgKey, "1.0.0")) || srv.cache.Has(distKey(pkgKey, "1.0.0")) {
		t.Fatal("版本级拒绝后该版本缓存应被清理")
	}
	requireStatus(t, doGET(t, base, nil), http.StatusOK)
	requireStatus(t, doGET(t, base+"/1.1.0", nil), http.StatusOK)
	requireVersionServable(t, srv, pkgKey, "1.1.0", true, "版本级拒绝不影响其他版本")
	requireErrorCode(t, doGET(t, base+"/1.0.0/dist", nil), http.StatusNotFound, "version_not_found")

	// 精确版 manifest 410：同一版本作用域的其它状态。
	f.setVersionManifestStatus("linjian", "weekly-notes", "1.0.0", http.StatusGone)
	version410 := doGET(t, base+"/1.0.0", nil)
	requireErrorCode(t, version410, http.StatusGone, "work_taken_down")
	ref, _ = srv.versionDecisionFor(pkgKey, "1.0.0")
	if ref == nil || ref.Status != http.StatusGone || ref.Scope != refusalScopeVersion {
		t.Fatalf("版本级 410 判定 = %+v", ref)
	}
	requireStatus(t, doGET(t, base, nil), http.StatusOK)

	// packument 410：作品级拒绝，停止整包（含其他版本）并清理缓存。
	f.setGone(pkg, true)
	work410 := doGET(t, base, nil)
	requireErrorCode(t, work410, http.StatusGone, "work_taken_down")
	workRef, _ := srv.packumentDecision(pkgKey)
	if workRef == nil || workRef.Scope != refusalScopeWork || workRef.Status != http.StatusGone {
		t.Fatalf("作品级 410 判定 = %+v", workRef)
	}
	if srv.cache.Has(packumentKey("linjian", "weekly-notes")) {
		t.Fatal("作品级拒绝后 packument 缓存应被清理")
	}
	other := doGET(t, base+"/1.1.0/dist", nil)
	requireErrorCode(t, other, http.StatusGone, "work_taken_down")
	requireNoStale(t, other, "作品级 410")

	// 作品级 404（转私/删除）：与版本级 404 作用域不同。
	f.setGone(pkg, false)
	f.mu.Lock()
	pkg.Visibility = "private"
	f.mu.Unlock()
	work404 := doGET(t, base, nil)
	requireErrorCode(t, work404, http.StatusNotFound, "not_found")
	workRef, _ = srv.packumentDecision(pkgKey)
	if workRef == nil || workRef.Scope != refusalScopeWork || workRef.Status != http.StatusNotFound {
		t.Fatalf("作品级 404 判定 = %+v", workRef)
	}
	requireErrorCode(t, doGET(t, base+"/1.1.0/dist", nil), http.StatusNotFound, "not_found")
}

// ---------- 5. sync：按版本复核、部分成功不刷新全量窗口 ----------

func TestSyncPartialRoundDoesNotRefreshWindow(t *testing.T) {
	f := newFakeOrigin(t)
	srv, ts, _ := warmSyncTwoVersions(t, f)
	pkgKey := packageKey("linjian", "weekly-notes")
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")

	t0 := srv.Status().LastSyncAt
	if t0 == nil {
		t.Fatal("首轮同步后 lastSyncAt 应非空")
	}
	srv.stateMu.Lock()
	since0 := srv.state.CatalogSince
	srv.stateMu.Unlock()
	v1Before, ok := srv.versionCheckedAt(pkgKey, "1.0.0")
	if !ok {
		t.Fatal("首轮同步应记录 v1 的按版本检查进度")
	}
	v2Before, _ := srv.versionCheckedAt(pkgKey, "1.1.0")

	// 只让 v1 的 manifest 回源失败：属于部分成功，不得刷新全量窗口。
	f.setVersionManifestStatus("linjian", "weekly-notes", "1.0.0", http.StatusInternalServerError)
	beforeReqs := len(f.requestsSnapshot())
	summary, err := srv.SyncNow(context.Background())
	if err == nil {
		t.Fatal("部分包失败时 SyncNow 应返回错误")
	}
	if summary.Errors == 0 {
		t.Fatalf("部分失败应记录错误：%+v", summary)
	}
	status := srv.Status()
	if status.LastSyncAt == nil || !status.LastSyncAt.Equal(*t0) {
		t.Fatalf("部分成功后 lastSyncAt 不应刷新：%v -> %v", t0, status.LastSyncAt)
	}
	if status.Healthy || status.LastError == "" {
		t.Fatalf("部分成功后应 unhealthy 且有 lastError：%+v", status)
	}
	srv.stateMu.Lock()
	sinceAfter := srv.state.CatalogSince
	srv.stateMu.Unlock()
	if !sameTimePtr(since0, sinceAfter) {
		t.Fatalf("部分成功后 CatalogSince 不应推进：%v -> %v", since0, sinceAfter)
	}

	// 按版本记进度：成功的 v2 更新时间，失败的 v1 不被误记为已复核。
	v1After, _ := srv.versionCheckedAt(pkgKey, "1.0.0")
	v2After, _ := srv.versionCheckedAt(pkgKey, "1.1.0")
	if !v1After.Equal(v1Before) {
		t.Fatalf("回源失败的 v1 不应刷新按版本进度：%v -> %v", v1Before, v1After)
	}
	if !v2After.After(v2Before) {
		t.Fatalf("成功的 v2 应刷新按版本进度：%v -> %v", v2Before, v2After)
	}

	// 每轮仍用条件 manifest 复核上一轮可服务的版本（带 If-None-Match）。
	manifestINM := 0
	for _, req := range f.requestsSnapshot()[beforeReqs:] {
		if req.Path == "/api/registry/packages/linjian/weekly-notes/1.0.0" ||
			req.Path == "/api/registry/packages/linjian/weekly-notes/1.1.0" {
			if req.IfNoneMatch != "" {
				manifestINM++
			}
		}
	}
	if manifestINM < 2 {
		t.Fatalf("每轮应对可服务版本发送条件 manifest 请求，实际带 If-None-Match 的请求数 = %d", manifestINM)
	}

	// 部分失败时缓存仍可按离线规则读取，但须标记 stale；窗口不延长。
	failed := doGET(t, base+"/1.1.0", nil)
	requireStatus(t, failed, http.StatusOK)
	if failed.Header.Get("X-Yaji-Stale") != "1" {
		t.Fatal("部分失败后读取缓存应标记 stale")
	}

	// 整轮恢复后窗口才刷新。
	f.setVersionManifestStatus("linjian", "weekly-notes", "1.0.0", 0)
	if _, err := srv.SyncNow(context.Background()); err != nil {
		t.Fatalf("恢复后同步失败: %v", err)
	}
	recovered := srv.Status()
	if !recovered.Healthy || recovered.LastError != "" {
		t.Fatalf("恢复后应健康：%+v", recovered)
	}
	if recovered.LastSyncAt == nil || !recovered.LastSyncAt.After(*t0) {
		t.Fatalf("整轮成功后才应推进 lastSyncAt：%v", recovered.LastSyncAt)
	}

	// 按版本进度持久化：重启后仍可读到每个版本的最近权威检查时间。
	restarted, _ := restartMirror(t, srv)
	for _, version := range []string{"1.0.0", "1.1.0"} {
		if _, ok := restarted.versionCheckedAt(pkgKey, version); !ok {
			t.Fatalf("重启后应保留版本 %s 的权威检查进度", version)
		}
	}
}

func sameTimePtr(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

// ---------- 6. sync：恢复只由精确版允许结果逐版完成 ----------

func TestSyncVersionRecoveryPerVersion(t *testing.T) {
	f := newFakeOrigin(t)
	srv, ts, _ := warmSyncTwoVersions(t, f)
	pkgKey := packageKey("linjian", "weekly-notes")
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")
	requireVersionServable(t, srv, pkgKey, "1.0.0", true, "首轮同步后")

	// 精确版 manifest 404：只拒绝该版本（packument 仍列出它）。
	f.setVersionManifestStatus("linjian", "weekly-notes", "1.0.0", http.StatusNotFound)
	if _, err := srv.SyncNow(context.Background()); err != nil {
		t.Fatalf("明确版本拒绝不应计为同步错误: %v", err)
	}
	ref, _ := srv.versionDecisionFor(pkgKey, "1.0.0")
	if ref == nil || ref.Scope != refusalScopeVersion {
		t.Fatalf("v1 版本拒绝缺失：%+v", ref)
	}
	requireVersionServable(t, srv, pkgKey, "1.1.0", true, "v2 不受 v1 拒绝影响")
	if srv.cache.Has(manifestKey(pkgKey, "1.0.0")) || srv.cache.Has(distKey(pkgKey, "1.0.0")) {
		t.Fatal("版本拒绝后 v1 缓存应被清理")
	}
	requireErrorCode(t, doGET(t, base+"/1.0.0", nil), http.StatusNotFound, "version_not_found")
	requireStatus(t, doGET(t, base+"/1.1.0", nil), http.StatusOK)
	// packument 仍列出 v1，但 200 不能批量恢复版本字节。
	requireStatus(t, doGET(t, base, nil), http.StatusOK)

	// 下一轮仍拒绝：仍以精确 manifest 的 404 为准，不因 packument 200 恢复。
	if _, err := srv.SyncNow(context.Background()); err != nil {
		t.Fatalf("第二轮明确版本拒绝不应计为同步错误: %v", err)
	}
	ref, _ = srv.versionDecisionFor(pkgKey, "1.0.0")
	if ref == nil {
		t.Fatal("版本拒绝在继续下架期间应保持")
	}
	requireErrorCode(t, doGET(t, base+"/1.0.0", nil), http.StatusNotFound, "version_not_found")

	// 恢复版本（内容 SHA 完全不变）：仍必须由拒绝之后的精确版允许结果逐版恢复。
	f.setVersionManifestStatus("linjian", "weekly-notes", "1.0.0", 0)
	requireErrorCode(t, doGET(t, base+"/1.0.0", nil), http.StatusNotFound, "version_not_found")
	beforeReqs := len(f.requestsSnapshot())
	if _, err := srv.SyncNow(context.Background()); err != nil {
		t.Fatalf("恢复轮同步失败: %v", err)
	}
	revalidated := 0
	for _, req := range f.requestsSnapshot()[beforeReqs:] {
		if req.Path == "/api/registry/packages/linjian/weekly-notes/1.0.0" {
			revalidated++
		}
	}
	if revalidated == 0 {
		t.Fatal("恢复必须重新回源该精确版 manifest")
	}
	requireVersionServable(t, srv, pkgKey, "1.0.0", true, "精确版允许后")
	requireStatus(t, doGET(t, base+"/1.0.0", nil), http.StatusOK)
	requireStatus(t, doGET(t, base+"/1.0.0/dist", nil), http.StatusOK)
	// 仍保留的旧 dist/文件在权威允许后解除“待复核”，且内容校验通过。
	requireStatus(t, doGET(t, base+"/1.0.0/files/SKILL.md", nil), http.StatusOK)
}

// TestSyncDownloadDisabledKeepsPackument 验证 sync 模式关下载：停止全部版本字节、
// 保留 packument，并在重新开启后逐版恢复。
func TestSyncDownloadDisabledKeepsPackument(t *testing.T) {
	f := newFakeOrigin(t)
	srv, ts, _ := warmSyncTwoVersions(t, f)
	pkgKey := packageKey("linjian", "weekly-notes")
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")

	f.setAllowDownload(false)
	if _, err := srv.SyncNow(context.Background()); err != nil {
		t.Fatalf("明确字节拒绝不应计为同步错误: %v", err)
	}
	for _, key := range []string{
		distKey(pkgKey, "1.0.0"), distKey(pkgKey, "1.1.0"),
		manifestKey(pkgKey, "1.0.0"), manifestKey(pkgKey, "1.1.0"),
	} {
		if srv.cache.Has(key) {
			t.Fatalf("关下载后版本字节缓存 %q 应被清理", key)
		}
	}
	requireStatus(t, doGET(t, base, nil), http.StatusOK)
	requireErrorCode(t, doGET(t, base+"/1.0.0/dist", nil), http.StatusForbidden, "download_disabled")
	requireErrorCode(t, doGET(t, base+"/1.1.0/files/SKILL.md", nil), http.StatusForbidden, "download_disabled")

	f.setAllowDownload(true)
	if _, err := srv.SyncNow(context.Background()); err != nil {
		t.Fatalf("重新开启下载后同步失败: %v", err)
	}
	requireStatus(t, doGET(t, base+"/1.0.0/dist", nil), http.StatusOK)
	requireStatus(t, doGET(t, base+"/1.1.0/dist", nil), http.StatusOK)
}

// ---------- 7. sync：拒绝落盘失败 + 重启后必须重新确认 ----------

func TestSyncRefusalPersistFailureRequiresRevalidationAfterRestart(t *testing.T) {
	f := newFakeOrigin(t)
	srv, _, _ := warmSyncTwoVersions(t, f)
	pkgKey := packageKey("linjian", "weekly-notes")

	// 判定落盘失败 + 清理失败：旧字节仍在索引中，必须被标记为待重新确认。
	srv.persistDecisions = func(string, []byte, os.FileMode) error {
		return errors.New("injected decision persist failure")
	}
	srv.removeCacheEntries = func(func(Entry) bool) (int, error) {
		return 0, errors.New("injected purge failure")
	}
	f.setVersionManifestStatus("linjian", "weekly-notes", "1.0.0", http.StatusNotFound)
	if _, err := srv.SyncNow(context.Background()); err != nil {
		t.Fatalf("明确版本拒绝不应计为同步错误: %v", err)
	}
	if ref, _ := srv.versionDecisionFor(pkgKey, "1.0.0"); ref == nil {
		t.Fatal("进程内版本拒绝应生效")
	}

	// 重启：拒绝未落盘、旧字节未清理 → 必须重新确认后才可服务，不能直接 200。
	restarted, rts := restartMirror(t, srv)
	base := pkgBaseURL(rts.URL, "linjian", "weekly-notes")
	manifest := doGET(t, base+"/1.0.0", nil)
	if manifest.Status == http.StatusOK {
		t.Fatal("拒绝落盘失败 + 重启后不得直接服务未复核的旧字节")
	}
	requireErrorCode(t, manifest, http.StatusBadGateway, "origin_unavailable")
	requireNoStale(t, manifest, "拒绝落盘失败 + 重启")
	dist := doGET(t, base+"/1.0.0/dist", nil)
	if dist.Status == http.StatusOK {
		t.Fatal("拒绝落盘失败 + 重启后不得直接服务未复核的旧 dist")
	}
	file := doGET(t, base+"/1.0.0/files/SKILL.md", nil)
	if file.Status == http.StatusOK {
		t.Fatal("拒绝落盘失败 + 重启后不得直接服务未复核的旧文件")
	}

	// 重新同步：仍下架 → 403/404 拒绝落盘；复用同一目录的 restarted 服务端。
	f.setVersionManifestStatus("linjian", "weekly-notes", "1.0.0", http.StatusNotFound)
	if _, err := restarted.SyncNow(context.Background()); err != nil {
		t.Fatalf("复核轮同步失败: %v", err)
	}
	ref, _ := restarted.versionDecisionFor(pkgKey, "1.0.0")
	if ref == nil || ref.Scope != refusalScopeVersion {
		t.Fatalf("重新确认后应记录版本拒绝：%+v", ref)
	}
	requireErrorCode(t, doGET(t, base+"/1.0.0", nil), http.StatusNotFound, "version_not_found")

	// 恢复：精确版允许后逐版恢复。
	f.setVersionManifestStatus("linjian", "weekly-notes", "1.0.0", 0)
	if _, err := restarted.SyncNow(context.Background()); err != nil {
		t.Fatalf("恢复轮同步失败: %v", err)
	}
	requireStatus(t, doGET(t, base+"/1.0.0", nil), http.StatusOK)
	requireStatus(t, doGET(t, base+"/1.0.0/dist", nil), http.StatusOK)
	// 仍保留的旧 dist/文件在权威允许后解除“待复核”，且内容校验通过。
	requireStatus(t, doGET(t, base+"/1.0.0/files/SKILL.md", nil), http.StatusOK)
}

// ---------- 8. 网关/协议错误的分类 ----------

func TestGatewayProtocolErrorsAreUnavailable(t *testing.T) {
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/forbidden"):
			http.Error(w, "gateway forbidden", http.StatusForbidden)
		case strings.HasSuffix(r.URL.Path, "/server-error"):
			http.Error(w, "gateway error", http.StatusInternalServerError)
		default:
			http.Error(w, "gateway not found", http.StatusNotFound)
		}
	}))
	defer gw.Close()
	srv, _ := newTestMirror(t, ModeProxy, gw.URL, fastTTLProxy)

	// 纯文本 404：协议错误，不可用；不是作品级明确拒绝。
	if _, err := srv.refreshPackument(context.Background(), "linjian", "weekly-notes"); err == nil {
		t.Fatal("普通网关 404 应返回错误")
	}
	if ref, _ := srv.packumentDecision(packageKey("linjian", "weekly-notes")); ref != nil {
		t.Fatalf("普通网关 404 不得记录作品级拒绝：%+v", ref)
	}
	if srv.cache.Has(packumentKey("linjian", "weekly-notes")) {
		t.Fatal("协议错误不得写入缓存")
	}

	// 非 JSON 403、5xx、纯文本 404 均为 errOriginDegraded（不可用但非“真正不可达”）。
	for _, path := range []string{"/x/forbidden", "/x/server-error", "/x/not-found"} {
		_, err := srv.origin.get(context.Background(), path, nil, "")
		if err == nil {
			t.Fatalf("%s 应返回错误", path)
		}
		if !errors.Is(err, errOriginDegraded) {
			t.Fatalf("%s 错误 = %v，期望 errOriginDegraded", path, err)
		}
		if errors.Is(err, ErrOriginUnavailable) {
			t.Fatalf("%s 不得归类为可 stale 的真正不可达：%v", path, err)
		}
	}
}

// TestWorkRefusalSurvivesRestart 验证 packument 412/404 作品级拒绝持久化：
// 重启后源站不可达时仍拒绝整包，而不是回退旧元数据/字节。
func TestWorkRefusalSurvivesRestart(t *testing.T) {
	f := newFakeOrigin(t)
	srv, ts, pkg := warmProxyTwoVersions(t, f)
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")
	f.setGone(pkg, true)

	requireErrorCode(t, doGET(t, base, nil), http.StatusGone, "work_taken_down")
	if srv.cache.Has(packumentKey("linjian", "weekly-notes")) {
		t.Fatal("作品级拒绝后 packument 缓存应被清理")
	}

	f.setTransportDown(true)
	_, rts := restartMirror(t, srv)
	restartedBase := pkgBaseURL(rts.URL, "linjian", "weekly-notes")
	packument := doGET(t, restartedBase, nil)
	requireErrorCode(t, packument, http.StatusGone, "work_taken_down")
	requireNoStale(t, packument, "重启后的作品级拒绝")
	dist := doGET(t, restartedBase+"/1.0.0/dist", nil)
	requireErrorCode(t, dist, http.StatusGone, "work_taken_down")
	requireNoStale(t, dist, "重启后的作品级拒绝")
}
