package mirror

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"yaji/internal/httpx"
)

// ---------- fake origin（按源站 Registry 公开契约实现最小只读面） ----------

type fakeOrigin struct {
	srv *httptest.Server

	mu       sync.Mutex
	packages map[string]*fakePackage
	requests []fakeOriginRequest
	down     bool
	// transportDown 模拟“真正的源站不可达”：劫持连接后直接关闭（传输层错误，
	// 与 5xx/超时这类 origin 有响应/过慢的不可用区分）。
	transportDown bool
	// allowDownload=false 时 manifest/dist/files 返回 403 download_disabled；
	// packument 仍公开可读（对应源站“关下载但保留作品公开”）。
	allowDownload bool
	// ordinaryForbidden 时字节端点返回普通 403（非 JSON，模拟网关/WAF 拒绝）。
	ordinaryForbidden bool
	// versionManifestStatus 按 pkg@semver 强制 manifest 响应码（模拟精确版撤回/故障）。
	versionManifestStatus map[string]int
	redirects             map[string]string
	pageSize              int
	evilHits              int
	failDist              map[string]bool // key pkg@version：dist 返回被篡改字节
	baseTime              time.Time
	// 可选的 packument 阻塞点，用于 purge/回源竞态测试；默认 nil 不阻塞。
	packumentStarted chan struct{}
	packumentGate    chan struct{}
}

type fakeOriginRequest struct {
	Method        string
	Path          string
	RawQuery      string
	Cookie        string
	Authorization string
	IfNoneMatch   string
	UserAgent     string
}

type fakePackage struct {
	Owner      string
	Slug       string
	WorkID     string
	Visibility string
	Archived   bool
	UpdatedAt  time.Time
	Removed    bool // packument 404（转私/删除）
	Gone       bool // packument 410（下架）
	Versions   []*fakeVersion
}

type fakeVersion struct {
	ID               string
	Semver           string
	Files            []fakeFile
	Dist             []byte
	Manifest         []byte
	ManifestDistOnly string // 非空时 manifest 的 dist.sha256 用该值（模拟源站数据不一致）
}

type fakeFile struct {
	Path string
	Data []byte
}

func newFakeOrigin(t *testing.T) *fakeOrigin {
	t.Helper()
	f := &fakeOrigin{
		packages:              map[string]*fakePackage{},
		pageSize:              100,
		allowDownload:         true,
		versionManifestStatus: map[string]int{},
		redirects:             map[string]string{},
		failDist:              map[string]bool{},
		baseTime:              time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeOrigin) URL() string { return f.srv.URL }

func (f *fakeOrigin) addPackage(owner, slug string) *fakePackage {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := owner + "/" + slug
	pkg := &fakePackage{
		Owner:      owner,
		Slug:       slug,
		WorkID:     fmt.Sprintf("wk_%s_%s", owner, slug),
		Visibility: "public",
		UpdatedAt:  f.baseTime.Add(time.Duration(len(f.packages)+1) * time.Minute),
	}
	f.packages[key] = pkg
	return pkg
}

// addVersion 给包增加一个版本（自动构造确定性 tarball 与 manifest）。
func (f *fakeOrigin) addVersion(pkg *fakePackage, semver string, files map[string][]byte) *fakeVersion {
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	v := &fakeVersion{ID: "ver_" + strings.ReplaceAll(pkg.Slug+"_"+semver, ".", "_"), Semver: semver}
	for _, p := range paths {
		v.Files = append(v.Files, fakeFile{Path: p, Data: files[p]})
	}
	v.Dist = buildTestTarball(files)
	distDigest := "sha256:" + sha256Hex(v.Dist)
	manifest := map[string]any{
		"schema":  "yaji/package-manifest/v1",
		"package": "@" + pkg.Owner + "/" + pkg.Slug,
		"version": semver,
		"kind":    "skill",
		"dist": map[string]any{
			"sha256":      distDigest,
			"size":        len(v.Dist),
			"contentType": "application/gzip",
		},
	}
	fileEntries := make([]map[string]any, 0, len(v.Files))
	for _, file := range v.Files {
		fileEntries = append(fileEntries, map[string]any{
			"path": file.Path, "size": len(file.Data), "sha256": "sha256:" + sha256Hex(file.Data),
		})
	}
	manifest["files"] = fileEntries
	v.Manifest = mustJSON(manifest)
	f.mu.Lock()
	pkg.Versions = append(pkg.Versions, v)
	f.mu.Unlock()
	return v
}

func buildTestTarball(files map[string][]byte) []byte {
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, p := range paths {
		data := files[p]
		hdr := &tar.Header{
			Name:     p,
			Mode:     0o644,
			Size:     int64(len(data)),
			Typeflag: tar.TypeReg,
			ModTime:  time.Unix(0, 0).UTC(),
			Uid:      0,
			Gid:      0,
		}
		_ = tw.WriteHeader(hdr)
		_, _ = tw.Write(data)
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func (f *fakeOrigin) setDown(down bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.down = down
}

// setTransportDown 模拟真正的源站不可达（连接被关闭）。
func (f *fakeOrigin) setTransportDown(down bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.transportDown = down
}

// setAllowDownload 模拟作品关闭/开启匿名下载。
func (f *fakeOrigin) setAllowDownload(allow bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.allowDownload = allow
}

// setOrdinaryForbidden 模拟网关返回普通 403（不是分发拒绝）。
func (f *fakeOrigin) setOrdinaryForbidden(v bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ordinaryForbidden = v
}

// setVersionManifestStatus 强制某精确版本的 manifest 状态码（0 表示恢复正常）。
func (f *fakeOrigin) setVersionManifestStatus(owner, slug, semver string, status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := owner + "/" + slug + "@" + semver
	if status == 0 {
		delete(f.versionManifestStatus, key)
		return
	}
	f.versionManifestStatus[key] = status
}

func (f *fakeOrigin) setRemoved(pkg *fakePackage, removed bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	pkg.Removed = removed
}

func (f *fakeOrigin) setGone(pkg *fakePackage, gone bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	pkg.Gone = gone
}

func (f *fakeOrigin) requestsSnapshot() []fakeOriginRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]fakeOriginRequest, len(f.requests))
	copy(out, f.requests)
	return out
}

func (f *fakeOrigin) countPathContains(substr string) int {
	n := 0
	for _, r := range f.requestsSnapshot() {
		if strings.Contains(r.Path, substr) {
			n++
		}
	}
	return n
}

func (f *fakeOrigin) countPathEquals(path string) int {
	n := 0
	for _, r := range f.requestsSnapshot() {
		if r.Path == path {
			n++
		}
	}
	return n
}

func (f *fakeOrigin) lastRequest() (fakeOriginRequest, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) == 0 {
		return fakeOriginRequest{}, false
	}
	return f.requests[len(f.requests)-1], true
}

func (f *fakeOrigin) lookupPackage(owner, slug string) *fakePackage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.packages[owner+"/"+slug]
}

func (f *fakeOrigin) handle(w http.ResponseWriter, r *http.Request) {
	req := fakeOriginRequest{
		Method:        r.Method,
		Path:          r.URL.Path,
		RawQuery:      r.URL.RawQuery,
		Cookie:        r.Header.Get("Cookie"),
		Authorization: r.Header.Get("Authorization"),
		IfNoneMatch:   r.Header.Get("If-None-Match"),
		UserAgent:     r.Header.Get("User-Agent"),
	}
	f.mu.Lock()
	f.requests = append(f.requests, req)
	down := f.down
	transportDown := f.transportDown
	redirect := f.redirects[r.URL.Path]
	f.mu.Unlock()

	if transportDown {
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, herr := hj.Hijack(); herr == nil {
				_ = conn.Close()
				return
			}
		}
		http.Error(w, "origin unreachable", http.StatusServiceUnavailable)
		return
	}
	if down {
		http.Error(w, "origin down", http.StatusServiceUnavailable)
		return
	}
	if redirect != "" {
		w.Header().Set("Location", redirect)
		w.WriteHeader(http.StatusFound)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeFakeError(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	path := r.URL.Path
	switch {
	case path == "/api/registry/.well-known":
		body := mustJSON(map[string]any{
			"schema": "yaji-registry/v1", "protocol": "1",
			"instance": "fake-origin", "origin": f.srv.URL, "distFormat": "tgz-v1",
		})
		writeFakeETag(w, r, http.StatusOK, "application/json", body, nil)
	case path == "/api/registry/catalog":
		f.handleCatalog(w, r)
	case strings.HasPrefix(path, "/api/registry/packages/"):
		rest := strings.TrimPrefix(path, "/api/registry/packages/")
		segs := strings.Split(rest, "/")
		if len(segs) < 2 || segs[0] == "" || segs[1] == "" {
			writeFakeError(w, http.StatusNotFound, "not_found")
			return
		}
		owner, slug := segs[0], segs[1]
		switch {
		case len(segs) == 2:
			f.handlePackument(w, r, owner, slug)
		case len(segs) == 3:
			f.handleManifest(w, r, owner, slug, segs[2])
		case len(segs) == 4 && segs[3] == "dist":
			f.handleDist(w, r, owner, slug, segs[2])
		case len(segs) >= 5 && segs[3] == "files":
			f.handleFile(w, r, owner, slug, segs[2], strings.Join(segs[4:], "/"))
		default:
			writeFakeError(w, http.StatusNotFound, "not_found")
		}
	default:
		writeFakeError(w, http.StatusNotFound, "not_found")
	}
}

func (f *fakeOrigin) handlePackument(w http.ResponseWriter, r *http.Request, owner, slug string) {
	pkg := f.lookupPackage(owner, slug)
	if pkg == nil {
		writeFakeError(w, http.StatusNotFound, "not_found")
		return
	}
	f.mu.Lock()
	removed, gone, visibility := pkg.Removed, pkg.Gone, pkg.Visibility
	versions := append([]*fakeVersion(nil), pkg.Versions...)
	archived := pkg.Archived
	updatedAt := pkg.UpdatedAt
	f.mu.Unlock()
	if removed || visibility != "public" {
		writeFakeError(w, http.StatusNotFound, "not_found")
		return
	}
	if gone {
		writeFakeError(w, http.StatusGone, "work_taken_down")
		return
	}
	if len(versions) == 0 {
		writeFakeError(w, http.StatusNotFound, "not_found")
		return
	}
	packumentVersions := make([]map[string]any, 0, len(versions))
	for _, v := range versions {
		dist := map[string]any{"sha256": "sha256:" + sha256Hex(v.Dist), "size": len(v.Dist), "format": "tgz-v1"}
		packumentVersions = append(packumentVersions, map[string]any{
			"id": v.ID, "workId": "wk", "semver": v.Semver, "notes": "",
			"status": "published", "prerelease": false,
			"digest": "sha256:" + sha256Hex(v.Manifest), "dist": dist,
			"license":   map[string]any{"kind": "spdx", "id": "MIT"},
			"isDefault": false, "isLatest": false,
			"createdAt": updatedAt, "publishedAt": updatedAt,
		})
	}
	latest := versions[len(versions)-1].Semver
	body := mustJSON(map[string]any{
		"package":    "@" + owner + "/" + slug,
		"owner":      map[string]any{"id": "usr_" + owner, "username": owner, "displayName": owner},
		"visibility": "public",
		"archived":   archived,
		"moderation": map[string]any{"state": "clear"},
		"distTags":   map[string]any{"latest": latest},
		"versions":   packumentVersions,
		"origin":     map[string]any{"instanceId": "fake-origin", "package": "@" + owner + "/" + slug},
		"updatedAt":  updatedAt,
	})
	// 阻塞点放在响应体构造之后：可用于模拟“较早观察到的 200 响应迟到送达”。
	f.mu.Lock()
	started, gate := f.packumentStarted, f.packumentGate
	f.mu.Unlock()
	if started != nil {
		select {
		case started <- struct{}{}:
		default:
		}
	}
	if gate != nil {
		<-gate
	}
	writeFakeETag(w, r, http.StatusOK, "application/json; charset=utf-8", body, nil)
}

func (f *fakeOrigin) handleManifest(w http.ResponseWriter, r *http.Request, owner, slug, selector string) {
	pkg := f.lookupPackage(owner, slug)
	if pkg == nil {
		writeFakeError(w, http.StatusNotFound, "not_found")
		return
	}
	f.mu.Lock()
	removed, gone := pkg.Removed, pkg.Gone
	versions := append([]*fakeVersion(nil), pkg.Versions...)
	f.mu.Unlock()
	if removed {
		writeFakeError(w, http.StatusNotFound, "not_found")
		return
	}
	if gone {
		writeFakeError(w, http.StatusGone, "work_taken_down")
		return
	}
	v := resolveFakeVersion(versions, selector)
	if v == nil {
		writeFakeError(w, http.StatusNotFound, "version_not_found")
		return
	}
	f.mu.Lock()
	forced := f.versionManifestStatus[owner+"/"+slug+"@"+v.Semver]
	allowDownload, ordinaryForbidden := f.allowDownload, f.ordinaryForbidden
	f.mu.Unlock()
	if forced != 0 {
		code := "internal"
		switch forced {
		case http.StatusNotFound:
			code = "version_not_found"
		case http.StatusGone:
			code = "work_taken_down"
		}
		writeFakeError(w, forced, code)
		return
	}
	if ordinaryForbidden {
		http.Error(w, "gateway forbidden", http.StatusForbidden)
		return
	}
	if !allowDownload {
		writeFakeError(w, http.StatusForbidden, "download_disabled")
		return
	}
	body := v.Manifest
	if v.ManifestDistOnly != "" {
		var doc map[string]any
		_ = json.Unmarshal(body, &doc)
		if dist, ok := doc["dist"].(map[string]any); ok {
			dist["sha256"] = v.ManifestDistOnly
		}
		body = mustJSON(doc)
	}
	writeFakeETag(w, r, http.StatusOK, "application/json; charset=utf-8", body, nil)
}

func (f *fakeOrigin) handleDist(w http.ResponseWriter, r *http.Request, owner, slug, selector string) {
	pkg := f.lookupPackage(owner, slug)
	if pkg == nil {
		writeFakeError(w, http.StatusNotFound, "not_found")
		return
	}
	f.mu.Lock()
	removed, gone, failDist := pkg.Removed, pkg.Gone, f.failDist[owner+"/"+slug+"@"+selector]
	versions := append([]*fakeVersion(nil), pkg.Versions...)
	f.mu.Unlock()
	if removed {
		writeFakeError(w, http.StatusNotFound, "not_found")
		return
	}
	if gone {
		writeFakeError(w, http.StatusGone, "work_taken_down")
		return
	}
	v := resolveFakeVersion(versions, selector)
	if v == nil || len(v.Dist) == 0 {
		writeFakeError(w, http.StatusNotFound, "version_not_found")
		return
	}
	f.mu.Lock()
	allowDownload, ordinaryForbidden := f.allowDownload, f.ordinaryForbidden
	f.mu.Unlock()
	if ordinaryForbidden {
		http.Error(w, "gateway forbidden", http.StatusForbidden)
		return
	}
	if !allowDownload {
		writeFakeError(w, http.StatusForbidden, "download_disabled")
		return
	}
	body := v.Dist
	if failDist {
		body = bytes.Repeat([]byte{0x00}, len(v.Dist))
	}
	writeFakeETag(w, r, http.StatusOK, "application/gzip", body, map[string]string{
		"Content-Disposition":    fmt.Sprintf("attachment; filename=%q", pkg.Slug+"-"+v.Semver+".tgz"),
		"X-Content-Type-Options": "nosniff",
	})
}

func (f *fakeOrigin) handleFile(w http.ResponseWriter, r *http.Request, owner, slug, selector, filePath string) {
	pkg := f.lookupPackage(owner, slug)
	if pkg == nil {
		writeFakeError(w, http.StatusNotFound, "not_found")
		return
	}
	f.mu.Lock()
	removed, gone := pkg.Removed, pkg.Gone
	versions := append([]*fakeVersion(nil), pkg.Versions...)
	f.mu.Unlock()
	if removed {
		writeFakeError(w, http.StatusNotFound, "not_found")
		return
	}
	if gone {
		writeFakeError(w, http.StatusGone, "work_taken_down")
		return
	}
	v := resolveFakeVersion(versions, selector)
	if v == nil {
		writeFakeError(w, http.StatusNotFound, "version_not_found")
		return
	}
	f.mu.Lock()
	allowDownload, ordinaryForbidden := f.allowDownload, f.ordinaryForbidden
	f.mu.Unlock()
	if ordinaryForbidden {
		http.Error(w, "gateway forbidden", http.StatusForbidden)
		return
	}
	if !allowDownload {
		writeFakeError(w, http.StatusForbidden, "download_disabled")
		return
	}
	for _, file := range v.Files {
		if file.Path == filePath {
			contentType := "text/plain; charset=utf-8"
			if strings.HasSuffix(filePath, ".json") {
				contentType = "application/json; charset=utf-8"
			}
			writeFakeETag(w, r, http.StatusOK, contentType, file.Data, map[string]string{
				"Content-Disposition":          fmt.Sprintf("attachment; filename=%q", pathBase(filePath)),
				"Content-Security-Policy":      "sandbox; default-src 'none'; frame-ancestors 'none'",
				"X-Frame-Options":              "DENY",
				"Cross-Origin-Resource-Policy": "same-origin",
			})
			return
		}
	}
	writeFakeError(w, http.StatusNotFound, "not_found")
}

func (f *fakeOrigin) handleCatalog(w http.ResponseWriter, r *http.Request) {
	snapshot := r.URL.Query().Get("snapshot") == "1"
	sinceRaw := strings.TrimSpace(r.URL.Query().Get("since"))
	var since time.Time
	if sinceRaw != "" {
		t, err := time.Parse(time.RFC3339, sinceRaw)
		if err != nil {
			writeFakeError(w, http.StatusBadRequest, "invalid")
			return
		}
		since = t.UTC()
	}
	var cursorT time.Time
	cursorID := ""
	if raw := strings.TrimSpace(r.URL.Query().Get("cursor")); raw != "" {
		cur, err := httpx.DecodeCursor(raw)
		if err != nil {
			writeFakeError(w, http.StatusBadRequest, "invalid_cursor")
			return
		}
		cursorT, _ = time.Parse(time.RFC3339Nano, fmt.Sprint(cur["t"]))
		cursorID, _ = cur["id"].(string)
	}
	f.mu.Lock()
	all := make([]*fakePackage, 0, len(f.packages))
	for _, pkg := range f.packages {
		all = append(all, pkg)
	}
	pageSize := f.pageSize
	if snapshot {
		pageSize = len(all) + 1
	}
	f.mu.Unlock()
	sort.Slice(all, func(i, j int) bool {
		if all[i].UpdatedAt.Equal(all[j].UpdatedAt) {
			return all[i].WorkID < all[j].WorkID
		}
		return all[i].UpdatedAt.Before(all[j].UpdatedAt)
	})
	type item struct {
		Package    string    `json:"package"`
		WorkID     string    `json:"workId"`
		Owner      any       `json:"owner"`
		Visibility string    `json:"visibility"`
		Archived   bool      `json:"archived"`
		UpdatedAt  time.Time `json:"updatedAt"`
	}
	filtered := make([]item, 0, len(all))
	for _, pkg := range all {
		f.mu.Lock()
		removed, visibility := pkg.Removed, pkg.Visibility
		f.mu.Unlock()
		if removed || visibility != "public" {
			continue
		}
		if !snapshot && !since.IsZero() && !pkg.UpdatedAt.After(since) {
			continue
		}
		if !snapshot && !cursorT.IsZero() {
			if pkg.UpdatedAt.Before(cursorT) || (pkg.UpdatedAt.Equal(cursorT) && pkg.WorkID <= cursorID) {
				continue
			}
		}
		filtered = append(filtered, item{
			Package:    "@" + pkg.Owner + "/" + pkg.Slug,
			WorkID:     pkg.WorkID,
			Owner:      map[string]any{"id": "usr_" + pkg.Owner, "username": pkg.Owner, "displayName": pkg.Owner},
			Visibility: pkg.Visibility,
			Archived:   pkg.Archived,
			UpdatedAt:  pkg.UpdatedAt,
		})
	}
	resp := map[string]any{"items": []item{}}
	nextCursor := ""
	if len(filtered) > pageSize {
		last := filtered[pageSize-1]
		nextCursor = httpx.EncodeCursor(httpx.Cursor{
			"t": last.UpdatedAt.UTC().Format(time.RFC3339Nano), "id": last.WorkID,
		})
		filtered = filtered[:pageSize]
	}
	resp["items"] = filtered
	if nextCursor != "" {
		resp["nextCursor"] = nextCursor
	}
	body := mustJSON(resp)
	writeFakeETag(w, r, http.StatusOK, "application/json; charset=utf-8", body, nil)
}

func resolveFakeVersion(versions []*fakeVersion, selector string) *fakeVersion {
	tag := strings.ToLower(strings.TrimPrefix(selector, "@"))
	if tag == "latest" && len(versions) > 0 {
		return versions[len(versions)-1]
	}
	for _, v := range versions {
		if v.Semver == selector {
			return v
		}
	}
	return nil
}

func writeFakeETag(w http.ResponseWriter, r *http.Request, status int, contentType string, body []byte, extra map[string]string) {
	etag := `"` + sha256Hex(body) + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Content-Type", contentType)
	for k, v := range extra {
		w.Header().Set(k, v)
	}
	if matchesETag(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Length", fmt.Sprint(len(body)))
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

func writeFakeError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{"code": code, "message": "fake origin error", "details": map[string]any{}},
	})
}

func pathBase(p string) string {
	if idx := strings.LastIndex(p, "/"); idx >= 0 {
		return p[idx+1:]
	}
	return p
}

// ---------- 镜像测试工具 ----------

func testServerConfig(originURL string) Config {
	return Config{
		Mode:         ModeProxy,
		Origin:       originURL,
		CacheDir:     "", // 由 newTestMirror 填入 t.TempDir()
		Addr:         "127.0.0.1:0",
		SyncInterval: time.Hour,
		HTTPTimeout:  5 * time.Second,
		MaxBytes:     10 << 20,
		StaleMax:     time.Hour,
		PackumentTTL: 30 * time.Second,
		ManifestTTL:  60 * time.Second,
		DistTTL:      60 * time.Second,
		FileTTL:      60 * time.Second,
		CatalogTTL:   30 * time.Second,
		WellKnownTTL: 60 * time.Second,
	}
}

func newTestMirror(t *testing.T, mode Mode, originURL string, mutate func(*Config)) (*Server, *httptest.Server) {
	t.Helper()
	cfg := testServerConfig(originURL)
	cfg.Mode = mode
	cfg.CacheDir = t.TempDir()
	if mutate != nil {
		mutate(&cfg)
	}
	srv, err := NewServer(cfg, nil)
	if err != nil {
		t.Fatalf("构造镜像服务失败: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return srv, ts
}

type httpResult struct {
	Status int
	Body   []byte
	Header http.Header
}

func doRequest(t *testing.T, method, rawURL string, headers map[string]string, body io.Reader) httpResult {
	t.Helper()
	req, err := http.NewRequest(method, rawURL, body)
	if err != nil {
		t.Fatalf("构造请求失败: %v", err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("请求 %s 失败: %v", rawURL, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("读取响应失败: %v", err)
	}
	return httpResult{Status: resp.StatusCode, Body: data, Header: resp.Header.Clone()}
}

func doGET(t *testing.T, rawURL string, headers map[string]string) httpResult {
	t.Helper()
	return doRequest(t, http.MethodGet, rawURL, headers, nil)
}

func requireStatus(t *testing.T, res httpResult, want int) {
	t.Helper()
	if res.Status != want {
		t.Fatalf("状态码 = %d，期望 %d；响应体：%s", res.Status, want, string(res.Body))
	}
}

func errorCode(t *testing.T, res httpResult) string {
	t.Helper()
	var payload struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(res.Body, &payload); err != nil {
		t.Fatalf("错误响应不是 JSON：%s", string(res.Body))
	}
	return payload.Error.Code
}

func decodeBody(t *testing.T, res httpResult, dst any) {
	t.Helper()
	if err := json.Unmarshal(res.Body, dst); err != nil {
		t.Fatalf("解析 JSON 失败：%v；响应体：%s", err, string(res.Body))
	}
}

func mustParseURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("解析 URL 失败: %v", err)
	}
	return u
}
