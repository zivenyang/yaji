package mirror

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// sampleFiles 是测试包的确定性文件集合。
func sampleFiles() map[string][]byte {
	return map[string][]byte{
		"SKILL.md":  []byte("# 周报助手\n\n生成中文周报。\n"),
		"README.md": []byte("用法：/weekly-notes\n"),
	}
}

func newSamplePackage(t *testing.T, f *fakeOrigin) (*fakePackage, *fakeVersion) {
	t.Helper()
	pkg := f.addPackage("linjian", "weekly-notes")
	v := f.addVersion(pkg, "1.0.0", sampleFiles())
	return pkg, v
}

func pkgBaseURL(tsURL, owner, slug string) string {
	return tsURL + "/api/registry/packages/" + owner + "/" + slug
}

// TestProxyColdThenWarm 验证 proxy 冷请求回源、TTL 内热请求不回源。
func TestProxyColdThenWarm(t *testing.T) {
	f := newFakeOrigin(t)
	_, v := newSamplePackage(t, f)
	srv, ts := newTestMirror(t, ModeProxy, f.URL(), nil)
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")

	first := doGET(t, base, nil)
	requireStatus(t, first, http.StatusOK)
	if got := first.Header.Get("X-Yaji-Origin"); got != f.URL() {
		t.Fatalf("X-Yaji-Origin = %q，期望 %q", got, f.URL())
	}
	if got := first.Header.Get("X-Yaji-Mirror"); got != "proxy" {
		t.Fatalf("X-Yaji-Mirror = %q，期望 proxy", got)
	}
	if got := first.Header.Get("X-Yaji-Protocol"); got != "1" {
		t.Fatalf("X-Yaji-Protocol = %q，期望 1", got)
	}
	if cc := first.Header.Get("Cache-Control"); !strings.Contains(cc, "max-age=30") || strings.Contains(cc, "immutable") {
		t.Fatalf("packument Cache-Control = %q，期望 30s 重验且非 immutable", cc)
	}
	var doc map[string]any
	decodeBody(t, first, &doc)
	if doc["package"] != "@linjian/weekly-notes" {
		t.Fatalf("packument package = %v", doc["package"])
	}

	originPackumentPath := "/api/registry/packages/linjian/weekly-notes"
	if n := f.countPathEquals(originPackumentPath); n != 1 {
		t.Fatalf("冷请求后 origin packument 请求数 = %d，期望 1", n)
	}
	second := doGET(t, base, nil)
	requireStatus(t, second, http.StatusOK)
	if n := f.countPathEquals(originPackumentPath); n != 1 {
		t.Fatalf("TTL 内热请求不应回源：origin 请求数 = %d", n)
	}
	if !bytes.Equal(first.Body, second.Body) {
		t.Fatal("冷/热响应体不一致")
	}
	if !srv.cache.Has(packumentKey("linjian", "weekly-notes")) {
		t.Fatal("缓存未命中 packument 条目")
	}
	_ = v
}

// TestProxyManifestDistFileAndETag 验证 manifest/dist/files 内容、缓存头、ETag/304 与 HEAD。
func TestProxyManifestDistFileAndETag(t *testing.T) {
	f := newFakeOrigin(t)
	newSamplePackage(t, f)
	// 增加第二版用于 latest 解析。
	v2 := f.addVersion(f.lookupPackage("linjian", "weekly-notes"), "1.1.0", map[string][]byte{
		"SKILL.md": []byte("# 周报助手 v2\n"),
	})
	_, ts := newTestMirror(t, ModeProxy, f.URL(), nil)
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")

	manifest := doGET(t, base+"/latest", nil)
	requireStatus(t, manifest, http.StatusOK)
	if ct := manifest.Header.Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("manifest Content-Type = %q", ct)
	}
	etag := manifest.Header.Get("ETag")
	if etag == "" {
		t.Fatal("manifest 缺少 ETag")
	}
	if !bytes.Equal(manifest.Body, v2.Manifest) {
		t.Fatalf("manifest 响应体与 origin 不一致")
	}

	// 精确版 manifest 也应命中同一份缓存（canonical key）。
	exact := doGET(t, base+"/1.1.0", nil)
	requireStatus(t, exact, http.StatusOK)
	if !bytes.Equal(exact.Body, manifest.Body) {
		t.Fatal("latest 与精确版 manifest 响应体不一致")
	}
	if n := f.countPathEquals("/api/registry/packages/linjian/weekly-notes/1.1.0"); n != 1 {
		t.Fatalf("同一版本 manifest 应只回源一次，实际 %d", n)
	}

	dist := doGET(t, base+"/1.1.0/dist", nil)
	requireStatus(t, dist, http.StatusOK)
	if !bytes.Equal(dist.Body, v2.Dist) {
		t.Fatal("dist 字节与 origin 不一致")
	}
	if ct := dist.Header.Get("Content-Type"); ct != "application/gzip" {
		t.Fatalf("dist Content-Type = %q", ct)
	}
	if disp := dist.Header.Get("Content-Disposition"); !strings.Contains(disp, "attachment") {
		t.Fatalf("dist 缺少 attachment Content-Disposition：%q", disp)
	}
	if cc := dist.Header.Get("Cache-Control"); !strings.Contains(cc, "max-age=60") || strings.Contains(cc, "immutable") {
		t.Fatalf("dist Cache-Control = %q，期望 60s 重验且非 immutable", cc)
	}

	// 文件预览：内容与安全头。
	file := doGET(t, base+"/1.1.0/files/SKILL.md", nil)
	requireStatus(t, file, http.StatusOK)
	if string(file.Body) != string(v2.Files[0].Data) {
		t.Fatalf("文件内容不一致：%s", string(file.Body))
	}
	if csp := file.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") {
		t.Fatalf("文件缺少 CSP sandbox：%q", csp)
	}
	if xfo := file.Header.Get("X-Frame-Options"); xfo != "DENY" {
		t.Fatalf("文件 X-Frame-Options = %q", xfo)
	}
	if nosniff := file.Header.Get("X-Content-Type-Options"); nosniff != "nosniff" {
		t.Fatalf("文件 X-Content-Type-Options = %q", nosniff)
	}

	// 客户端条件请求 → 304。
	notModified := doGET(t, base+"/1.1.0", map[string]string{"If-None-Match": etag})
	requireStatus(t, notModified, http.StatusNotModified)
	if len(notModified.Body) != 0 {
		t.Fatalf("304 不应有响应体：%q", string(notModified.Body))
	}
	if got := notModified.Header.Get("ETag"); got != etag {
		t.Fatalf("304 ETag = %q，期望 %q", got, etag)
	}

	// HEAD 返回同样的头但没有响应体。
	head := doRequest(t, http.MethodHead, base+"/1.1.0/dist", nil, nil)
	requireStatus(t, head, http.StatusOK)
	if len(head.Body) != 0 {
		t.Fatalf("HEAD 不应有响应体：%d 字节", len(head.Body))
	}
	if cl := head.Header.Get("Content-Length"); cl == "" || cl == "0" {
		t.Fatalf("HEAD Content-Length = %q", cl)
	}

	// 原样保留 dist 缓存，TTL 内不重复回源。
	before := f.countPathContains("/1.1.0/dist")
	again := doGET(t, base+"/1.1.0/dist", nil)
	requireStatus(t, again, http.StatusOK)
	if after := f.countPathContains("/1.1.0/dist"); after != before {
		t.Fatalf("dist 热请求不应回源：%d -> %d", before, after)
	}
}

// TestProxyConditionalRevalidation 验证缓存过期后镜像带 If-None-Match 回源，304 时续期。
func TestProxyConditionalRevalidation(t *testing.T) {
	f := newFakeOrigin(t)
	newSamplePackage(t, f)
	_, ts := newTestMirror(t, ModeProxy, f.URL(), func(c *Config) {
		c.PackumentTTL = time.Nanosecond
		c.ManifestTTL = time.Nanosecond
		c.DistTTL = time.Nanosecond
	})
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")
	first := doGET(t, base, nil)
	requireStatus(t, first, http.StatusOK)
	etag := first.Header.Get("ETag")
	if etag == "" {
		t.Fatal("packument 缺少 ETag")
	}
	second := doGET(t, base, nil)
	requireStatus(t, second, http.StatusOK)
	if !bytes.Equal(first.Body, second.Body) {
		t.Fatal("重验后响应体变化")
	}
	reqs := f.requestsSnapshot()
	last := reqs[len(reqs)-1]
	if last.IfNoneMatch != etag {
		t.Fatalf("重验 If-None-Match = %q，期望 %q", last.IfNoneMatch, etag)
	}
	if n := f.countPathEquals("/api/registry/packages/linjian/weekly-notes"); n != 2 {
		t.Fatalf("packument 回源次数 = %d，期望 2（冷 + 重验）", n)
	}
}

// TestProxyVersionResolution 验证 latest/精确版解析与未知版本 404（不回源 manifest）。
func TestProxyVersionResolution(t *testing.T) {
	f := newFakeOrigin(t)
	pkg, _ := newSamplePackage(t, f)
	f.addVersion(pkg, "1.1.0", map[string][]byte{"SKILL.md": []byte("# v2\n")})
	_, ts := newTestMirror(t, ModeProxy, f.URL(), nil)
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")

	for _, selector := range []string{"latest", "1.0.0", "1.1.0"} {
		res := doGET(t, base+"/"+selector, nil)
		requireStatus(t, res, http.StatusOK)
	}
	unknown := doGET(t, base+"/9.9.9", nil)
	requireStatus(t, unknown, http.StatusNotFound)
	if code := errorCode(t, unknown); code != "not_found" {
		t.Fatalf("未知版本错误码 = %q，期望 not_found", code)
	}
	if n := f.countPathContains("/9.9.9"); n != 0 {
		t.Fatalf("未知版本不应回源 manifest，实际 %d 次", n)
	}
}

// TestProxyOriginUnavailableStale 验证“真正的源站不可达”（传输层故障）时缓存对象
// stale 提供、未知包 502。5xx/超时/普通 403 不满足离线续供条件，见 revocation_test.go。
func TestProxyOriginUnavailableStale(t *testing.T) {
	f := newFakeOrigin(t)
	newSamplePackage(t, f)
	srv, ts := newTestMirror(t, ModeProxy, f.URL(), func(c *Config) {
		c.PackumentTTL = time.Nanosecond
		c.ManifestTTL = time.Nanosecond
		c.DistTTL = time.Nanosecond
		c.FileTTL = time.Nanosecond
	})
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")
	for _, path := range []string{"", "/latest", "/1.0.0/dist", "/1.0.0/files/SKILL.md"} {
		requireStatus(t, doGET(t, base+path, nil), http.StatusOK)
	}
	f.setTransportDown(true)

	for _, path := range []string{"", "/latest", "/1.0.0/dist", "/1.0.0/files/SKILL.md"} {
		res := doGET(t, base+path, nil)
		requireStatus(t, res, http.StatusOK)
		if got := res.Header.Get("X-Yaji-Stale"); got != "1" {
			t.Fatalf("%s stale 响应缺少 X-Yaji-Stale:1（实际 %q）", path, got)
		}
		if warning := res.Header.Get("Warning"); !strings.Contains(warning, "110") {
			t.Fatalf("%s stale 响应缺少 Warning: 110（实际 %q）", path, warning)
		}
		if cc := res.Header.Get("Cache-Control"); !strings.Contains(cc, "max-age=0") {
			t.Fatalf("%s stale 响应 Cache-Control = %q，期望 max-age=0", path, cc)
		}
	}
	_ = srv

	unknown := doGET(t, pkgBaseURL(ts.URL, "linjian", "no-such-pkg"), nil)
	requireStatus(t, unknown, http.StatusBadGateway)
	if code := errorCode(t, unknown); code != "origin_unavailable" {
		t.Fatalf("未知包错误码 = %q，期望 origin_unavailable", code)
	}
}

// TestProxyStaleMaxBound 验证超过 STALE_MAX 后不再提供缓存（502 origin_unavailable）。
func TestProxyStaleMaxBound(t *testing.T) {
	f := newFakeOrigin(t)
	newSamplePackage(t, f)
	_, ts := newTestMirror(t, ModeProxy, f.URL(), func(c *Config) {
		c.PackumentTTL = time.Nanosecond
		c.StaleMax = time.Nanosecond
	})
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")
	requireStatus(t, doGET(t, base, nil), http.StatusOK)
	f.setDown(true)
	res := doGET(t, base, nil)
	requireStatus(t, res, http.StatusBadGateway)
	if code := errorCode(t, res); code != "origin_unavailable" {
		t.Fatalf("错误码 = %q，期望 origin_unavailable", code)
	}
	if stale := res.Header.Get("X-Yaji-Stale"); stale != "" {
		t.Fatalf("超过 STALE_MAX 不应标记 stale：%q", stale)
	}
}

// TestProxyTakedownAndPrivateStopDistribution 验证 origin 404/410 时立即停止分发并清理缓存。
func TestProxyTakedownAndPrivateStopDistribution(t *testing.T) {
	f := newFakeOrigin(t)
	pkg, _ := newSamplePackage(t, f)
	srv, ts := newTestMirror(t, ModeProxy, f.URL(), func(c *Config) {
		c.PackumentTTL = time.Nanosecond
		c.ManifestTTL = time.Nanosecond
		c.DistTTL = time.Nanosecond
	})
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")
	requireStatus(t, doGET(t, base, nil), http.StatusOK)
	requireStatus(t, doGET(t, base+"/1.0.0/dist", nil), http.StatusOK)
	if !srv.cache.Has(distKey("@linjian/weekly-notes", "1.0.0")) {
		t.Fatal("前置条件：dist 应已缓存")
	}

	// 下架：origin packument 410 → 镜像 410 且清理缓存。
	f.setGone(pkg, true)
	gone := doGET(t, base, nil)
	requireStatus(t, gone, http.StatusGone)
	if code := errorCode(t, gone); code != "work_taken_down" {
		t.Fatalf("下架错误码 = %q，期望 work_taken_down", code)
	}
	if srv.cache.Has(packumentKey("linjian", "weekly-notes")) {
		t.Fatal("下架后 packument 缓存应被清理")
	}
	if srv.cache.Has(distKey("@linjian/weekly-notes", "1.0.0")) {
		t.Fatal("下架后版本作用域 dist 缓存应被清理")
	}
	// 下架后 dist 请求应 410，且不返回旧字节。
	dist := doGET(t, base+"/1.0.0/dist", nil)
	requireStatus(t, dist, http.StatusGone)

	// 恢复后转私有（origin 404）：镜像 404。
	f.setGone(pkg, false)
	pkg.Visibility = "private"
	notFound := doGET(t, base, nil)
	requireStatus(t, notFound, http.StatusNotFound)
}

// TestProxyWithdrawnVersionPurged 验证版本 allowlist 判定失败时清理版本缓存。
func TestProxyWithdrawnVersionPurged(t *testing.T) {
	f := newFakeOrigin(t)
	pkg, _ := newSamplePackage(t, f)
	srv, ts := newTestMirror(t, ModeProxy, f.URL(), func(c *Config) {
		c.PackumentTTL = time.Nanosecond
	})
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")
	requireStatus(t, doGET(t, base+"/1.0.0", nil), http.StatusOK)
	if !srv.cache.Has(manifestKey("@linjian/weekly-notes", "1.0.0")) {
		t.Fatal("前置条件：manifest 应已缓存")
	}
	// 撤回 v1：packument 只剩 v2。
	pkg.Versions = nil
	f.addVersion(pkg, "2.0.0", map[string][]byte{"SKILL.md": []byte("# v2\n")})
	withdrawn := doGET(t, base+"/1.0.0", nil)
	requireStatus(t, withdrawn, http.StatusNotFound)
	if srv.cache.Has(manifestKey("@linjian/weekly-notes", "1.0.0")) {
		t.Fatal("版本 allowlist 失败后应清理 manifest 缓存")
	}
}

// TestProxyNoCredentialForwarding 验证镜像绝不转发访客 Cookie/Authorization。
func TestProxyNoCredentialForwarding(t *testing.T) {
	f := newFakeOrigin(t)
	newSamplePackage(t, f)
	_, ts := newTestMirror(t, ModeProxy, f.URL(), func(c *Config) {
		c.PackumentTTL = time.Nanosecond
	})
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")
	headers := map[string]string{
		"Cookie":        "yaji_session=visitor-secret",
		"Authorization": "Bearer visitor-token",
	}
	requireStatus(t, doGET(t, base, headers), http.StatusOK)
	requireStatus(t, doGET(t, base, headers), http.StatusOK)
	requireStatus(t, doGET(t, base+"/1.0.0/dist", headers), http.StatusOK)

	reqs := f.requestsSnapshot()
	if len(reqs) == 0 {
		t.Fatal("origin 未收到请求")
	}
	for _, req := range reqs {
		if req.Cookie != "" {
			t.Fatalf("镜像转发了 Cookie：%q（path=%s）", req.Cookie, req.Path)
		}
		if req.Authorization != "" {
			t.Fatalf("镜像转发了 Authorization：%q（path=%s）", req.Authorization, req.Path)
		}
		if req.UserAgent != "yaji-mirror/1" {
			t.Fatalf("回源 User-Agent = %q", req.UserAgent)
		}
	}
}

// TestProxyMethodNotAllowed 验证写请求/未知路径 405 + Allow，不转发 origin。
func TestProxyMethodNotAllowed(t *testing.T) {
	f := newFakeOrigin(t)
	newSamplePackage(t, f)
	_, ts := newTestMirror(t, ModeProxy, f.URL(), nil)
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")

	cases := []struct {
		method string
		path   string
		allow  string
	}{
		{http.MethodPost, "/api/registry/catalog", "GET, HEAD"},
		{http.MethodPut, "/api/registry/packages/linjian/weekly-notes", "GET, HEAD"},
		{http.MethodDelete, "/api/registry/packages/linjian/weekly-notes/1.0.0/dist", "GET, HEAD"},
		{http.MethodPost, "/api/registry/.well-known", "GET, HEAD"},
		{http.MethodGet, "/api/registry/unknown", "GET, HEAD"},
		{http.MethodPatch, "/api/mirror/status", "GET, HEAD"},
		{http.MethodGet, "/api/mirror/purge", "POST"},
	}
	_ = base
	for _, tc := range cases {
		res := doRequest(t, tc.method, ts.URL+tc.path, nil, strings.NewReader("{}"))
		requireStatus(t, res, http.StatusMethodNotAllowed)
		if got := res.Header.Get("Allow"); got != tc.allow {
			t.Fatalf("%s %s Allow = %q，期望 %q", tc.method, tc.path, got, tc.allow)
		}
		if code := errorCode(t, res); code != "method_not_allowed" {
			t.Fatalf("%s %s 错误码 = %q", tc.method, tc.path, code)
		}
	}
	if n := len(f.requestsSnapshot()); n != 0 {
		t.Fatalf("写请求不得转发 origin：收到 %d 次回源", n)
	}
}

// TestProxyPurge 验证 purge token、包/版本作用域与未配置 token 时 404。
func TestProxyPurge(t *testing.T) {
	f := newFakeOrigin(t)
	newSamplePackage(t, f)
	srv, ts := newTestMirror(t, ModeProxy, f.URL(), func(c *Config) {
		c.AdminToken = "test-admin-token"
	})
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")
	requireStatus(t, doGET(t, base, nil), http.StatusOK)
	requireStatus(t, doGET(t, base+"/1.0.0/dist", nil), http.StatusOK)

	purgeURL := ts.URL + "/api/mirror/purge"
	unauthorized := doRequest(t, http.MethodPost, purgeURL,
		map[string]string{"Authorization": "Bearer wrong-token"},
		strings.NewReader(`{"owner":"linjian","slug":"weekly-notes"}`))
	requireStatus(t, unauthorized, http.StatusUnauthorized)
	if code := errorCode(t, unauthorized); code != "invalid_mirror_token" {
		t.Fatalf("purge 错误码 = %q", code)
	}

	ok := doRequest(t, http.MethodPost, purgeURL,
		map[string]string{"Authorization": "Bearer test-admin-token"},
		strings.NewReader(`{"owner":"linjian","slug":"weekly-notes"}`))
	requireStatus(t, ok, http.StatusOK)
	var resp struct {
		Purged  int    `json:"purged"`
		Package string `json:"package"`
	}
	decodeBody(t, ok, &resp)
	if resp.Purged == 0 || resp.Package != "@linjian/weekly-notes" {
		t.Fatalf("purge 响应 = %+v", resp)
	}
	if srv.cache.Has(packumentKey("linjian", "weekly-notes")) || srv.cache.Has(distKey("@linjian/weekly-notes", "1.0.0")) {
		t.Fatal("包作用域 purge 后缓存应为空")
	}

	// 版本作用域 purge：保留 packument，仅删版本字节。
	requireStatus(t, doGET(t, base, nil), http.StatusOK)
	requireStatus(t, doGET(t, base+"/1.0.0/dist", nil), http.StatusOK)
	versionPurge := doRequest(t, http.MethodPost, purgeURL,
		map[string]string{"Authorization": "Bearer test-admin-token"},
		strings.NewReader(`{"owner":"linjian","slug":"weekly-notes","version":"1.0.0"}`))
	requireStatus(t, versionPurge, http.StatusOK)
	if !srv.cache.Has(packumentKey("linjian", "weekly-notes")) {
		t.Fatal("版本作用域 purge 不应删除 packument")
	}
	if srv.cache.Has(distKey("@linjian/weekly-notes", "1.0.0")) {
		t.Fatal("版本作用域 purge 应删除 dist")
	}

	// 非法请求体 → 400。
	bad := doRequest(t, http.MethodPost, purgeURL,
		map[string]string{"Authorization": "Bearer test-admin-token"},
		strings.NewReader(`{"owner":"linjian","slug":"weekly-notes","unknown":true}`))
	requireStatus(t, bad, http.StatusBadRequest)

	// 未配置 token：端点视为不存在。
	_, tsNoToken := newTestMirror(t, ModeProxy, f.URL(), nil)
	missing := doRequest(t, http.MethodPost, tsNoToken.URL+"/api/mirror/purge",
		map[string]string{"Authorization": "Bearer anything"}, strings.NewReader(`{}`))
	requireStatus(t, missing, http.StatusNotFound)
}

// TestProxyCatalogAndWellKnown 验证 catalog/.well-known 的透传缓存、cursor/since 与参数校验。
func TestProxyCatalogAndWellKnown(t *testing.T) {
	f := newFakeOrigin(t)
	for _, name := range []string{"a", "b", "c"} {
		pkg := f.addPackage("linjian", name)
		f.addVersion(pkg, "1.0.0", map[string][]byte{"SKILL.md": []byte("# " + name + "\n")})
	}
	f.mu.Lock()
	f.pageSize = 2
	f.mu.Unlock()
	_, ts := newTestMirror(t, ModeProxy, f.URL(), nil)

	wellKnown := doGET(t, ts.URL+"/api/registry/.well-known", nil)
	requireStatus(t, wellKnown, http.StatusOK)
	var discovery map[string]any
	decodeBody(t, wellKnown, &discovery)
	if discovery["protocol"] != "1" {
		t.Fatalf(".well-known protocol = %v", discovery["protocol"])
	}
	wellKnownCount := f.countPathEquals("/api/registry/.well-known")
	requireStatus(t, doGET(t, ts.URL+"/api/registry/.well-known", nil), http.StatusOK)
	if got := f.countPathEquals("/api/registry/.well-known"); got != wellKnownCount {
		t.Fatal(".well-known TTL 内不应重复回源")
	}

	page1 := doGET(t, ts.URL+"/api/registry/catalog", nil)
	requireStatus(t, page1, http.StatusOK)
	var first struct {
		Items      []map[string]any `json:"items"`
		NextCursor string           `json:"nextCursor"`
	}
	decodeBody(t, page1, &first)
	if len(first.Items) != 2 || first.NextCursor == "" {
		t.Fatalf("catalog 第一页 items=%d nextCursor=%q", len(first.Items), first.NextCursor)
	}
	page2 := doGET(t, ts.URL+"/api/registry/catalog?cursor="+first.NextCursor, nil)
	requireStatus(t, page2, http.StatusOK)
	var second struct {
		Items []map[string]any `json:"items"`
	}
	decodeBody(t, page2, &second)
	if len(second.Items) != 1 {
		t.Fatalf("catalog 第二页 items=%d，期望 1", len(second.Items))
	}
	if n := f.countPathEquals("/api/registry/catalog"); n != 2 {
		t.Fatalf("catalog 回源次数 = %d，期望 2", n)
	}

	// 非法 since / cursor → 400 invalid（不回源）。
	badSince := doGET(t, ts.URL+"/api/registry/catalog?since=not-a-time", nil)
	requireStatus(t, badSince, http.StatusBadRequest)
	badCursor := doGET(t, ts.URL+"/api/registry/catalog?cursor=!!!", nil)
	requireStatus(t, badCursor, http.StatusBadRequest)
}

// TestProxyDistIntegrity 验证 dist 摘要校验：源站坏字节与本地缓存损坏都拒发并清理。
func TestProxyDistIntegrity(t *testing.T) {
	f := newFakeOrigin(t)
	newSamplePackage(t, f)
	// 源站返回被篡改的 dist 字节 → 502 mirror_integrity_error，不缓存。
	f.mu.Lock()
	f.failDist["linjian/weekly-notes@1.0.0"] = true
	f.mu.Unlock()
	srv, ts := newTestMirror(t, ModeProxy, f.URL(), nil)
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")
	bad := doGET(t, base+"/1.0.0/dist", nil)
	requireStatus(t, bad, http.StatusBadGateway)
	if code := errorCode(t, bad); code != "mirror_integrity_error" {
		t.Fatalf("坏 dist 错误码 = %q，期望 mirror_integrity_error", code)
	}
	if srv.cache.Has(distKey("@linjian/weekly-notes", "1.0.0")) {
		t.Fatal("校验失败的 dist 不得写入缓存")
	}

	// 正常源站缓存后，篡改本地缓存文件 → 502 且删除条目；再次请求可重新拉取正确字节。
	f.mu.Lock()
	delete(f.failDist, "linjian/weekly-notes@1.0.0")
	f.mu.Unlock()
	requireStatus(t, doGET(t, base+"/1.0.0/dist", nil), http.StatusOK)
	entry, ok := srv.cache.Get(distKey("@linjian/weekly-notes", "1.0.0"))
	if !ok {
		t.Fatal("前置条件：dist 应已缓存")
	}
	bodyPath := filepath.Join(srv.cache.Dir(), entry.BodyFile)
	data, err := os.ReadFile(bodyPath)
	if err != nil {
		t.Fatalf("读取缓存 body 失败: %v", err)
	}
	corrupted := bytes.Repeat([]byte{0xAA}, len(data))
	if err := os.WriteFile(bodyPath, corrupted, 0o640); err != nil {
		t.Fatalf("篡改缓存失败: %v", err)
	}
	corruptRes := doGET(t, base+"/1.0.0/dist", nil)
	requireStatus(t, corruptRes, http.StatusBadGateway)
	if code := errorCode(t, corruptRes); code != "mirror_integrity_error" {
		t.Fatalf("坏缓存错误码 = %q，期望 mirror_integrity_error", code)
	}
	if srv.cache.Has(distKey("@linjian/weekly-notes", "1.0.0")) {
		t.Fatal("坏缓存条目应被删除")
	}
	recovered := doGET(t, base+"/1.0.0/dist", nil)
	requireStatus(t, recovered, http.StatusOK)
}

// TestProxyManifestDistMismatch 验证 manifest 与 packument 的 dist 摘要不一致时拒发。
func TestProxyManifestDistMismatch(t *testing.T) {
	f := newFakeOrigin(t)
	pkg, v := newSamplePackage(t, f)
	v.ManifestDistOnly = "sha256:" + strings.Repeat("0", 64)
	_, ts := newTestMirror(t, ModeProxy, f.URL(), nil)
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")
	res := doGET(t, base+"/1.0.0", nil)
	requireStatus(t, res, http.StatusBadGateway)
	if code := errorCode(t, res); code != "mirror_integrity_error" {
		t.Fatalf("摘要不一致错误码 = %q", code)
	}
	_ = pkg
}

// TestProxySingleflight 验证并发冷请求只回源一次。
func TestProxySingleflight(t *testing.T) {
	f := newFakeOrigin(t)
	newSamplePackage(t, f)
	_, ts := newTestMirror(t, ModeProxy, f.URL(), nil)
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")

	const workers = 16
	var wg sync.WaitGroup
	statuses := make([]int, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			resp, err := http.Get(base)
			if err != nil {
				return
			}
			defer resp.Body.Close()
			statuses[idx] = resp.StatusCode
		}(i)
	}
	wg.Wait()
	for i, status := range statuses {
		if status != http.StatusOK {
			t.Fatalf("并发请求 %d 状态 = %d", i, status)
		}
	}
	if n := f.countPathEquals("/api/registry/packages/linjian/weekly-notes"); n != 1 {
		t.Fatalf("并发冷请求 origin packument 次数 = %d，期望 1（单飞）", n)
	}
}

// TestProxyStatusAndHealth 验证健康/状态端点字段与“不查询 origin”。
func TestProxyStatusAndHealth(t *testing.T) {
	f := newFakeOrigin(t)
	newSamplePackage(t, f)
	srv, ts := newTestMirror(t, ModeProxy, f.URL(), nil)
	base := pkgBaseURL(ts.URL, "linjian", "weekly-notes")
	requireStatus(t, doGET(t, base, nil), http.StatusOK)
	requireStatus(t, doGET(t, base+"/latest", nil), http.StatusOK)
	requireStatus(t, doGET(t, base+"/1.0.0/dist", nil), http.StatusOK)

	f.setDown(true)
	health := doGET(t, ts.URL+"/healthz", nil)
	requireStatus(t, health, http.StatusOK)
	var healthBody map[string]any
	decodeBody(t, health, &healthBody)
	if healthBody["status"] != "ok" || healthBody["mode"] != "proxy" || healthBody["origin"] != f.URL() {
		t.Fatalf("healthz = %v", healthBody)
	}
	if healthBody["protocol"] != float64(1) {
		t.Fatalf("healthz protocol = %v", healthBody["protocol"])
	}
	status := doGET(t, ts.URL+"/api/mirror/status", nil)
	requireStatus(t, status, http.StatusOK)
	var body Status
	decodeBody(t, status, &body)
	if body.Mode != "proxy" || body.Origin != f.URL() || body.CacheDir != srv.cache.Dir() {
		t.Fatalf("status 基本字段 = %+v", body)
	}
	if body.Packuments == 0 || body.Manifests == 0 || body.Dists == 0 {
		t.Fatalf("status 计数 = %+v", body)
	}
	if !body.Healthy {
		t.Fatal("proxy 模式应健康")
	}
	if body.LastError != "" {
		t.Fatalf("proxy lastError = %q", body.LastError)
	}
	if strings.Contains(fmt.Sprint(body), "token") || strings.Contains(string(status.Body), "test-admin-token") {
		t.Fatal("status 不得包含凭据")
	}
	// healthz 不查询 origin。
	if n := f.countPathEquals("/healthz"); n != 0 {
		t.Fatalf("healthz 不应回源，实际 %d", n)
	}
}

// TestProxyRedirectWhitelist 验证拒绝跟随非白名单重定向。
func TestProxyRedirectWhitelist(t *testing.T) {
	f := newFakeOrigin(t)
	evil := newFakeOrigin(t)
	evil.addPackage("evil", "pkg")
	// 源站对目标包返回跨 origin 302。
	f.mu.Lock()
	f.redirects["/api/registry/packages/linjian/evil-redirect"] = evil.URL() + "/api/registry/packages/evil/pkg"
	f.mu.Unlock()
	_, ts := newTestMirror(t, ModeProxy, f.URL(), nil)
	res := doGET(t, ts.URL+"/api/registry/packages/linjian/evil-redirect", nil)
	requireStatus(t, res, http.StatusBadGateway)
	if code := errorCode(t, res); code != "origin_unavailable" {
		t.Fatalf("重定向拒绝错误码 = %q", code)
	}
	if n := len(evil.requestsSnapshot()); n != 0 {
		t.Fatalf("镜像不得跟随到非白名单 origin，实际请求 %d 次", n)
	}
}

// TestProxyUnknownRouteAndJSON 验证未知路径 405、健康端点不缓存。
func TestProxyUnknownRoute(t *testing.T) {
	f := newFakeOrigin(t)
	_, ts := newTestMirror(t, ModeProxy, f.URL(), nil)
	for _, path := range []string{"/", "/metrics", "/api/registry", "/api/mirror"} {
		res := doGET(t, ts.URL+path, nil)
		requireStatus(t, res, http.StatusMethodNotAllowed)
		if code := errorCode(t, res); code != "method_not_allowed" {
			t.Fatalf("%s 错误码 = %q", path, code)
		}
	}
}

var _ = json.Marshal

// TestProxyMaxBytesLimit 验证回源响应体大小上限（超限 502 origin_unavailable，不入缓存）。
func TestProxyMaxBytesLimit(t *testing.T) {
	f := newFakeOrigin(t)
	newSamplePackage(t, f)
	srv, ts := newTestMirror(t, ModeProxy, f.URL(), func(c *Config) {
		c.MaxBytes = 64
	})
	res := doGET(t, pkgBaseURL(ts.URL, "linjian", "weekly-notes"), nil)
	requireStatus(t, res, http.StatusBadGateway)
	if code := errorCode(t, res); code != "origin_unavailable" {
		t.Fatalf("超限错误码 = %q，期望 origin_unavailable", code)
	}
	if srv.cache.Has(packumentKey("linjian", "weekly-notes")) {
		t.Fatal("超过大小上限的响应不得写入缓存")
	}
}
