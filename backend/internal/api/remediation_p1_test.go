package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
	"time"
)

// ---------- 独立评审整改（task-34）失败复现与回归测试 ----------
//
// 覆盖：
//   P0-01 Registry files 活动内容隔离（attachment/降级/CSP/HEAD/304/关闭预览）
//   P1-17 缓存分层与条件请求（动态 tag 短 TTL、精确版长缓存、下架/转私/隔离 410/404）
//   P1-18 已消费上传回收（commit 后清理、分页、并发、真 S3）
//   P1-10 MCP 契约承诺入口 + 下架→申诉→处置→复核
//   P1-11 set_work_settings 原子性 + 真实 aud_ auditId + 审计缺失不假成功

type registrySecurityFixture struct {
	owner     *testClient
	admin     *testClient
	workID    string
	versionID string
	semver    string
	pkgName   string
	files     map[string][]byte
}

// filesFixture 是 Registry 文件安全测试夹具：包含 HTML/SVG/XML/JS/CSS 等活动内容。
func filesFixture() map[string][]byte {
	return map[string][]byte{
		"index.html": []byte("<!doctype html><html><body><h1>P0-01 fixture</h1><script>window.__pwned=1</script></body></html>"),
		"logo.svg":   []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"><text>P0-01</text></svg>`),
		"data.xml":   []byte(`<?xml version="1.0"?><root><x>P0-01</x></root>`),
		"app.js":     []byte(`window.__pwned = 1; alert("P0-01");`),
		"style.css":  []byte(`body { background: url("javascript:alert(1)"); }`),
		"README.md":  []byte("# P0-01 fixture\n\n普通 Markdown 文件。\n"),
		"LICENSE":    []byte("P0-01 fixture license\n"),
	}
}

// setupRegistrySecurityFixture 创建一个公开、已发布、带确定性 tarball 的作品版本。
func setupRegistrySecurityFixture(t *testing.T, e *testEnv, title string) registrySecurityFixture {
	t.Helper()
	owner := e.register(t, title+" 所有者")
	admin := e.register(t, title+" 管理员")
	e.promoteAdmin(t, admin)
	created := owner.mustStatus(http.StatusCreated, http.MethodPost, "/api/works", map[string]any{
		"title": title, "kind": "site",
	})
	workID, _ := created["id"].(string)
	pkgName, _ := created["packageName"].(string)
	if workID == "" || pkgName == "" {
		t.Fatalf("创建作品响应缺少 id/packageName: %+v", created)
	}
	files := filesFixture()
	v := owner.createVersion(workID, "v1.0.0", "bundle.zip", mustZip(t, files))
	versionID, _ := v["id"].(string)
	semver, _ := v["semver"].(string)
	if versionID == "" || semver == "" {
		t.Fatalf("创建版本响应缺少 id/semver: %+v", v)
	}
	// P1-01 法务门禁：公开前作者显式确认协议/版权（版本自身已含 LICENSE 文件）。
	owner.confirmVersionLegal(workID, versionID)
	owner.publish(workID, versionID)
	e.publishPublic(t, owner, admin, workID, versionID)
	return registrySecurityFixture{
		owner: owner, admin: admin, workID: workID, versionID: versionID,
		semver: semver, pkgName: pkgName, files: files,
	}
}

// registryPackagePath 把 @owner/slug 转成 /api/registry/packages/{owner}/{slug}。
func registryPackagePath(t *testing.T, packageName string) string {
	t.Helper()
	trimmed := strings.TrimPrefix(packageName, "@")
	parts := strings.SplitN(trimmed, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		t.Fatalf("packageName 格式不正确: %q", packageName)
	}
	return "/api/registry/packages/" + parts[0] + "/" + parts[1]
}

// responseHeaders 便于断言 304/HEAD 的与 200 一致的表示头。
func assertSafeFileHeaders(t *testing.T, step string, hdr http.Header) {
	t.Helper()
	disp := hdr.Get("Content-Disposition")
	if !strings.HasPrefix(strings.ToLower(disp), "attachment") {
		t.Fatalf("%s: Content-Disposition 必须为 attachment，实际 %q", step, disp)
	}
	if strings.Contains(strings.ToLower(disp), "inline") {
		t.Fatalf("%s: 不允许 inline，实际 %q", step, disp)
	}
	if got := hdr.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("%s: X-Content-Type-Options 期望 nosniff，实际 %q", step, got)
	}
	csp := hdr.Get("Content-Security-Policy")
	if !strings.Contains(csp, "sandbox") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Fatalf("%s: CSP 必须包含 sandbox 与 frame-ancestors 'none'，实际 %q", step, csp)
	}
}

// isActiveContentType 判定必须降级的活动内容类型（与实现一致的测试侧清单）。
func isActiveContentType(contentType string) bool {
	ct := strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0]))
	switch ct {
	case "text/html", "application/xhtml+xml", "image/svg+xml", "text/xml", "application/xml",
		"text/javascript", "application/javascript", "application/x-javascript", "text/css",
		"application/ecmascript", "text/ecmascript":
		return true
	}
	return false
}

// TestP0_01RegistryFileContentIsolation 覆盖 P0-01：
// Registry files 一律附件下载；HTML/SVG/XML/JS/CSS 降级为 text/plain；nosniff + CSP sandbox；
// HTTP/HEAD/304 表示头一致；关闭预览后该路径仍不可内联且字节可下载。
func TestP0_01RegistryFileContentIsolation(t *testing.T) {
	e := getEnv(t)
	fx := setupRegistrySecurityFixture(t, e, "P0-01 Registry 内容隔离")
	base := registryPackagePath(t, fx.pkgName) + "/" + fx.semver + "/files/"

	for name, content := range fx.files {
		step := "GET " + name
		req, err := http.NewRequest(http.MethodGet, e.origin+base+name, nil)
		if err != nil {
			t.Fatalf("构造请求失败: %v", err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s 请求失败: %v", step, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s 期望 200，实际 %d %s", step, resp.StatusCode, body)
		}
		assertSafeFileHeaders(t, step, resp.Header)
		if !bytes.Equal(body, content) {
			t.Fatalf("%s 字节内容不一致", step)
		}
		ct := resp.Header.Get("Content-Type")
		if isActiveContentType(ct) {
			t.Fatalf("%s 活动类型未降级，Content-Type=%q", step, ct)
		}
		if name != "README.md" {
			if !strings.HasPrefix(ct, "text/plain") && ct != "application/octet-stream" {
				t.Fatalf("%s 活动内容应降为 text/plain 或 octet-stream，实际 %q", step, ct)
			}
		}

		// HEAD：与 GET 相同的表示头、无正文。
		headReq, _ := http.NewRequest(http.MethodHead, e.origin+base+name, nil)
		headResp, err := http.DefaultClient.Do(headReq)
		if err != nil {
			t.Fatalf("%s HEAD 请求失败: %v", step, err)
		}
		headBody, _ := io.ReadAll(headResp.Body)
		headResp.Body.Close()
		if headResp.StatusCode != http.StatusOK || len(headBody) != 0 {
			t.Fatalf("%s HEAD 期望 200 空正文，实际 %d len=%d", step, headResp.StatusCode, len(headBody))
		}
		assertSafeFileHeaders(t, step+" HEAD", headResp.Header)
		if got := headResp.Header.Get("Content-Type"); got != ct {
			t.Fatalf("%s HEAD Content-Type 不一致：%q != %q", step, got, ct)
		}

		// 条件请求 304：表示头必须与 200 一致（避免缓存复用错误类型）。
		condReq, _ := http.NewRequest(http.MethodGet, e.origin+base+name, nil)
		condReq.Header.Set("If-None-Match", resp.Header.Get("ETag"))
		condResp, err := http.DefaultClient.Do(condReq)
		if err != nil {
			t.Fatalf("%s 条件请求失败: %v", step, err)
		}
		condBody, _ := io.ReadAll(condResp.Body)
		condResp.Body.Close()
		if condResp.StatusCode != http.StatusNotModified {
			t.Fatalf("%s 条件请求期望 304，实际 %d", step, condResp.StatusCode)
		}
		if len(condBody) != 0 {
			t.Fatalf("%s 304 不应有正文", step)
		}
		// Go net/http 按 RFC 7232 §4.1 对 304 抑制 Content-Type/Content-Length；缓存会复用
		// 已存储的 200 表示头。这里断言 304 仍带附件/CSP/nosniff/ETag（安全语义不丢），
		// 且 200/HEAD 的降级 Content-Type 已在上方验证。
		assertSafeFileHeaders(t, step+" 304", condResp.Header)
		if condResp.Header.Get("ETag") == "" {
			t.Fatalf("%s 304 缺少 ETag", step)
		}
	}

	// 关闭预览开关后，Registry files 仍只能附件下载（P0-01 关键点）。
	oldPreview := e.cfg.PreviewEnabled
	e.cfg.PreviewEnabled = false
	defer func() { e.cfg.PreviewEnabled = oldPreview }()
	req, _ := http.NewRequest(http.MethodGet, e.origin+base+"index.html", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("关闭预览后请求失败: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("关闭预览后 Registry 文件仍应可附件下载（200），实际 %d", resp.StatusCode)
	}
	assertSafeFileHeaders(t, "关闭预览后 GET index.html", resp.Header)
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") {
		t.Fatalf("关闭预览后 HTML 仍应降级 text/plain，实际 %q", resp.Header.Get("Content-Type"))
	}
	if !bytes.Equal(body, fx.files["index.html"]) {
		t.Fatalf("关闭预览后文件字节不一致")
	}
}

// TestP1_17RegistryCacheLayering 覆盖 P1-17：动态 tag 短 TTL、精确版/dist/files 长缓存；
// 下架/转私/隔离的 ETag 条件请求必须返回 410/404 而不是 304。
func TestP1_17RegistryCacheLayering(t *testing.T) {
	e := getEnv(t)
	fx := setupRegistrySecurityFixture(t, e, "P1-17 Registry 缓存")
	regBase := registryPackagePath(t, fx.pkgName) + "/"

	get := func(path string, ifNoneMatch string) (int, http.Header, []byte) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, e.origin+path, nil)
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET %s 失败: %v", path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp.StatusCode, resp.Header, body
	}

	// S-03（lead 裁决）：公开 manifest/dist/files 一律 30s must-revalidate，禁止 immutable。
	status, latestHdr, latestBody := get(regBase+"latest", "")
	if status != http.StatusOK {
		t.Fatalf("GET manifest latest 期望 200，实际 %d", status)
	}
	cc := latestHdr.Get("Cache-Control")
	if !strings.Contains(cc, "max-age=30") || !strings.Contains(cc, "must-revalidate") || strings.Contains(cc, "immutable") {
		t.Fatalf("动态 tag manifest 缓存策略错误：%q", cc)
	}
	latestETag := latestHdr.Get("ETag")

	// 精确版 manifest 也不再 immutable：授权可撤销，内容身份由 ETag/摘要保证。
	status, exactHdr, _ := get(regBase+fx.semver, "")
	if status != http.StatusOK {
		t.Fatalf("GET manifest exact 期望 200，实际 %d", status)
	}
	if cc := exactHdr.Get("Cache-Control"); !strings.Contains(cc, "max-age=30") || !strings.Contains(cc, "must-revalidate") || strings.Contains(cc, "immutable") {
		t.Fatalf("精确版 manifest 缓存策略错误：%q", cc)
	}
	// 精确版条件请求：304 且表示头一致。
	status, condHdr, _ := get(regBase+fx.semver, exactHdr.Get("ETag"))
	if status != http.StatusNotModified {
		t.Fatalf("精确版 manifest 条件请求期望 304，实际 %d", status)
	}
	if condHdr.Get("ETag") == "" || condHdr.Get("Cache-Control") == "" {
		t.Fatalf("304 缺少 ETag/Cache-Control：%v", condHdr)
	}
	// 动态 tag 的条件请求也允许 304（内容未变）。
	if status, _, _ := get(regBase+"latest", latestETag); status != http.StatusNotModified {
		t.Fatalf("latest manifest 条件请求期望 304，实际 %d", status)
	}

	// dist / files 精确版同样 30s must-revalidate（S-03）。
	status, distHdr, _ := get(regBase+fx.semver+"/dist", "")
	if status != http.StatusOK {
		t.Fatalf("GET dist 期望 200，实际 %d", status)
	}
	if cc := distHdr.Get("Cache-Control"); !strings.Contains(cc, "max-age=30") || !strings.Contains(cc, "must-revalidate") || strings.Contains(cc, "immutable") {
		t.Fatalf("精确版 dist 缓存策略错误：%q", cc)
	}
	status, fileHdr, _ := get(regBase+fx.semver+"/files/index.html", "")
	if status != http.StatusOK {
		t.Fatalf("GET files 期望 200，实际 %d", status)
	}
	if cc := fileHdr.Get("Cache-Control"); !strings.Contains(cc, "max-age=30") || !strings.Contains(cc, "must-revalidate") || strings.Contains(cc, "immutable") {
		t.Fatalf("精确版 files 缓存策略错误：%q", cc)
	}
	// 动态 tag 的 dist 必须短缓存（不允许 immutable）。
	status, tagDistHdr, _ := get(regBase+"latest/dist", "")
	if status != http.StatusOK {
		t.Fatalf("GET dist latest 期望 200，实际 %d", status)
	}
	if cc := tagDistHdr.Get("Cache-Control"); strings.Contains(cc, "immutable") || !strings.Contains(cc, "must-revalidate") {
		t.Fatalf("动态 tag dist 缓存策略错误：%q", cc)
	}

	// 发布 1.1.0 后，latest 标签切换：ETag/内容变化，缓存策略仍短 TTL。
	v2 := fx.owner.createVersion(fx.workID, "v1.1.0", "bundle2.zip", mustZip(t, map[string][]byte{
		"index.html": []byte("<!doctype html><html><body>v1.1.0</body></html>"),
		"LICENSE":    []byte("P1-17 license\n"),
	}))
	v2ID, _ := v2["id"].(string)
	fx.owner.confirmVersionLegal(fx.workID, v2ID)
	fx.owner.publish(fx.workID, v2ID)
	status, switchedHdr, switchedBody := get(regBase+"latest", "")
	if status != http.StatusOK {
		t.Fatalf("标签切换后 GET latest 期望 200，实际 %d", status)
	}
	if switchedHdr.Get("ETag") == latestETag || bytes.Equal(switchedBody, latestBody) {
		t.Fatalf("发布新正式版后 latest manifest 应变化：etag=%q", switchedHdr.Get("ETag"))
	}
	if cc := switchedHdr.Get("Cache-Control"); !strings.Contains(cc, "max-age=30") {
		t.Fatalf("标签切换后缓存策略应保持短 TTL，实际 %q", cc)
	}

	// 下架后：带旧 ETag 的条件请求必须 410 work_taken_down，不能 304。
	td := fx.admin.mustStatus(http.StatusOK, http.MethodPost,
		"/api/admin/works/"+fx.workID+"/takedown",
		map[string]any{"category": "security", "internalReason": "P1-17 缓存条件请求下架测试"})
	actionID, _ := td["actionId"].(string)
	for _, path := range []string{regBase + fx.semver, regBase + fx.semver + "/dist", regBase + fx.semver + "/files/index.html"} {
		status, hdr, body := get(path, exactHdr.Get("ETag"))
		if status != http.StatusGone {
			t.Fatalf("下架后条件请求 %s 期望 410，实际 %d %s", path, status, body)
		}
		if code := errorCodeFromBody(body); code != "work_taken_down" {
			t.Fatalf("下架后 %s 错误码期望 work_taken_down，实际 %q", path, code)
		}
		if cc := hdr.Get("Cache-Control"); !strings.Contains(cc, "private") || !strings.Contains(cc, "no-store") {
			t.Fatalf("下架后 %s 拒绝响应 Cache-Control 期望 private,no-store，实际 %q", path, cc)
		}
	}
	fx.admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+fx.workID+"/restore",
		map[string]any{"actionId": actionID, "internalReason": "P1-17 恢复作品"})

	// 单版隔离（quarantined）后：条件请求 404 version_not_found。
	tdv := fx.admin.mustStatus(http.StatusOK, http.MethodPost,
		"/api/admin/works/"+fx.workID+"/versions/"+v2ID+"/takedown",
		map[string]any{"category": "security", "internalReason": "P1-17 版本隔离条件请求测试"})
	versionAction, _ := tdv["actionId"].(string)
	for _, path := range []string{regBase + "1.1.0", regBase + "1.1.0/dist"} {
		status, _, body := get(path, switchedHdr.Get("ETag"))
		if status != http.StatusNotFound {
			t.Fatalf("隔离后条件请求 %s 期望 404，实际 %d %s", path, status, body)
		}
		if code := errorCodeFromBody(body); code != "version_not_found" {
			t.Fatalf("隔离后 %s 错误码期望 version_not_found，实际 %q", path, code)
		}
	}
	fx.admin.mustStatus(http.StatusOK, http.MethodPost,
		"/api/admin/works/"+fx.workID+"/versions/"+v2ID+"/restore",
		map[string]any{"actionId": versionAction, "internalReason": "P1-17 恢复版本"})

	// 转私后：条件请求 404（不泄露存在性）。
	fx.owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+fx.workID,
		map[string]any{"visibility": "private"})
	status, hdr404, body := get(regBase+fx.semver, exactHdr.Get("ETag"))
	if status != http.StatusNotFound {
		t.Fatalf("转私后 Registry 条件请求期望 404，实际 %d %s", status, body)
	}
	if cc := hdr404.Get("Cache-Control"); !strings.Contains(cc, "private") || !strings.Contains(cc, "no-store") {
		t.Fatalf("转私后 Registry 404 Cache-Control 期望 private,no-store，实际 %q", cc)
	}
}

// errorCodeFromBody 从统一错误响应体提取 code（空体返回空串）。
func errorCodeFromBody(raw []byte) string {
	var out map[string]any
	if len(raw) == 0 {
		return ""
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return ""
	}
	return errorCode(out)
}

// createVersionFromUpload 用 uploadId 创建版本（multipart 表单，与 Web/Agent 同一路径）。
func (c *testClient) createVersionFromUpload(workID, semver, uploadID string) (int, map[string]any) {
	c.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("semver", semver)
	_ = mw.WriteField("notes", "task-34 上传消费测试")
	_ = mw.WriteField("uploadId", uploadID)
	_ = mw.Close()
	status, _, data := c.do(http.MethodPost, "/api/works/"+workID+"/versions", buf.Bytes(), mw.FormDataContentType(), nil)
	var out map[string]any
	_ = json.Unmarshal(data, &out)
	return status, out
}

// uploadStorageKey 读取上传行登记的临时对象 key。
func uploadStorageKey(t *testing.T, e *testEnv, uploadID string) string {
	t.Helper()
	var key string
	if err := e.store.QueryRow(context.Background(), `select storage_key from uploads where id=$1`, uploadID).Scan(&key); err != nil {
		t.Fatalf("读取上传行失败: %v", err)
	}
	return key
}

// ---------- P1-18 已消费上传回收 ----------

// triggerUploadSweep 创建一个新上传任务，触发机会式已消费上传 sweeper。
func triggerUploadSweep(t *testing.T, c *testClient) {
	t.Helper()
	payload := []byte("trigger")
	status, out, _ := c.json(http.MethodPost, "/api/transfers/uploads", map[string]any{
		"filename": "sweep-trigger.txt", "size": len(payload), "sha256": shaPrefixed(payload),
	}, nil)
	if status != http.StatusCreated {
		t.Fatalf("触发 sweeper 的上传创建失败: %d %+v", status, out)
	}
}

// countUploadRows 统计指定 id 前缀的上传行数。
func countUploadRows(t *testing.T, e *testEnv, prefix string) int {
	t.Helper()
	var n int
	if err := e.store.QueryRow(context.Background(),
		`select count(*) from uploads where id like $1`, prefix+"%").Scan(&n); err != nil {
		t.Fatalf("统计 uploads 行失败: %v", err)
	}
	return n
}

// TestP1_18ConsumedUploadCleanupAfterCommit 覆盖“版本事务提交后立即清理已消费上传”。
func TestP1_18ConsumedUploadCleanupAfterCommit(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "P1-18 上传回收所有者")
	workID := owner.createWork("P1-18 上传回收作品", "site")
	data := htmlDoc("P1-18 上传内容")

	status, out, _ := owner.json(http.MethodPost, "/api/transfers/uploads", map[string]any{
		"filename": "index.html", "size": len(data), "sha256": shaPrefixed(data),
	}, nil)
	if status != http.StatusCreated {
		t.Fatalf("创建上传失败: %d %+v", status, out)
	}
	uploadID, _ := out["uploadId"].(string)
	putURL, _ := out["url"].(string)
	if st, body := owner.putRaw(putURL, data); st != http.StatusOK {
		t.Fatalf("上传字节失败: %d %+v", st, body)
	}
	key := uploadStorageKey(t, e, uploadID)
	if _, err := e.blob.Get(context.Background(), key); err != nil {
		t.Fatalf("上传对象应存在: %v", err)
	}
	status, created := owner.createVersionFromUpload(workID, "v1.0.0", uploadID)
	if status != http.StatusCreated {
		t.Fatalf("用 uploadId 创建版本失败: %d %+v", status, created)
	}
	// P1-18：commit 后应当回收原始上传（行作为完成标记删除；对象删除）。若此处失败，
	// 说明 works_handlers 尚未接入 CleanupConsumedUpload（sweeper 兜底见下一个用例）。
	if n := countUploadRows(t, e, uploadID); n != 0 {
		t.Fatalf("版本 commit 后已消费上传行应被清理，仍存在 %d 行（检查 create_version 调用 CleanupConsumedUpload）", n)
	}
	if _, err := e.blob.Get(context.Background(), key); err == nil {
		t.Fatalf("已消费上传的原始对象应已删除: %s", key)
	}
}

// TestP1_18ConsumedUploadSweeperPaginationConcurrency 覆盖 sweeper：真 S3 回收、分页有界、
// 并发触发不重复/不报错；并验证过期行同样被回收（不依赖“最旧未标记行”）。
func TestP1_18ConsumedUploadSweeperPaginationConcurrency(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "P1-18 sweeper 所有者")
	ctx := context.Background()
	// 25 条已消费上传（对象不存在也算删除成功；验证行级分页与完成标记）。
	for i := 0; i < 25; i++ {
		id := fmt.Sprintf("up_cleanup_%02d", i)
		if _, err := e.store.Exec(ctx, `insert into uploads(id,owner_id,filename,expected_size,expected_sha256,status,token_hash,storage_key,actual_sha256,actual_size,expires_at,uploaded_at,used_at,created_at,mode,part_size,part_count)
			values($1,$2,'cleanup.bin',4,'sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','used',$3,$4,$5,4,$6,now(),$7,now(),'single',null,null)`,
			id, owner.userID, "hash-"+id, "tmp/uploads/"+id+"/package",
			"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", time.Now().Add(time.Hour), time.Now().Add(-time.Duration(i)*time.Minute)); err != nil {
			t.Fatalf("插入已消费上传失败: %v", err)
		}
	}
	// 其中一条已过期：sweeper 回收已消费行不应等待过期。
	if _, err := e.store.Exec(ctx, `update uploads set expires_at=now()-interval '1 hour' where id='up_cleanup_00'`); err != nil {
		t.Fatal(err)
	}
	triggerUploadSweep(t, owner)
	if n := countUploadRows(t, e, "up_cleanup_"); n != 5 {
		t.Fatalf("第一批 sweeper 应回收 20 条（有界批次），剩余期望 5 实际 %d", n)
	}
	triggerUploadSweep(t, owner)
	if n := countUploadRows(t, e, "up_cleanup_"); n != 0 {
		t.Fatalf("第二批 sweeper 应清空剩余已消费上传，剩余 %d", n)
	}
	// 并发触发：多个账号会话同时创建上传，sweeper 并发执行不得报错或残留。
	for i := 0; i < 8; i++ {
		id := fmt.Sprintf("up_conc_%02d", i)
		if _, err := e.store.Exec(ctx, `insert into uploads(id,owner_id,filename,expected_size,expected_sha256,status,token_hash,storage_key,actual_sha256,actual_size,expires_at,uploaded_at,used_at,created_at,mode)
			values($1,$2,'conc.bin',4,'sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','used',$3,$4,$5,4,now()+interval '1 hour',now(),now(),now(),'single')`,
			id, owner.userID, "hash-"+id, "tmp/uploads/"+id+"/package",
			"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"); err != nil {
			t.Fatalf("插入并发夹具失败: %v", err)
		}
	}
	done := make(chan error, 4)
	for i := 0; i < 4; i++ {
		go func(n int) {
			c := e.login(t, owner.username, "integration-pass-123")
			payload := []byte("trigger")
			status, out, _ := c.json(http.MethodPost, "/api/transfers/uploads", map[string]any{
				"filename": "concurrent-sweep.txt", "size": len(payload), "sha256": shaPrefixed(payload),
			}, nil)
			if status != http.StatusCreated {
				done <- testErr(fmt.Sprintf("并发触发 sweeper 失败: %d %+v", status, out))
				return
			}
			done <- nil
		}(i)
	}
	for i := 0; i < 4; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if n := countUploadRows(t, e, "up_conc_"); n != 0 {
		t.Fatalf("并发 sweeper 后已消费上传应清空，剩余 %d", n)
	}
}

// ---------- P1-10 MCP 治理闭环 + P1-11 审计语义 ----------

// TestP1_10MCPGovernanceClosedLoop 真实 OAuth 跑：下架→作者申诉→管理员列表/处置→作者复核，
// 同时覆盖新增 MCP 入口（治理摘要/后台作品/Registry 健康/精选/成员处置）与 scope/审计。
func TestP1_10MCPGovernanceClosedLoop(t *testing.T) {
	e := getEnv(t)
	fx := setupRegistrySecurityFixture(t, e, "P1-10 MCP 治理闭环")
	const cb = "http://127.0.0.1:53682/callback"
	ownerToken, _, _ := oauthFlowMCP(t, fx.owner, cb, "yaji:read yaji:social yaji:publish")
	adminToken, _, _ := oauthFlowMCP(t, fx.admin, cb, "yaji:read yaji:admin")

	mustObj := func(token, name string, args map[string]any) map[string]any {
		t.Helper()
		bad, out := mcpCallTool(t, e.origin, token, name, args, "")
		if bad {
			t.Fatalf("%s 失败: %+v", name, out)
		}
		return mcpObject(t, out)
	}
	auditFor := func(operationID string) string {
		t.Helper()
		var id string
		if err := e.store.QueryRow(context.Background(), `select id from audit where operation_id=$1 order by created_at asc limit 1`, operationID).Scan(&id); err != nil {
			return ""
		}
		return id
	}

	// 1) 管理员下架：返回真实 aud_ auditId（不是 wma_ actionId），且 DB 审计存在。
	td := mustObj(adminToken, "yaji_admin_takedown_work", map[string]any{
		"workId": fx.workID, "category": "security", "reason": "P1-10 下架→申诉闭环测试",
	})
	actionID, _ := td["actionId"].(string)
	auditID, _ := td["auditId"].(string)
	if !strings.HasPrefix(actionID, "wma_") || !strings.HasPrefix(auditID, "aud_") {
		t.Fatalf("下架应返回 wma_ actionId + 真实 aud_ auditId，实际 action=%q audit=%q", actionID, auditID)
	}
	if opID, _ := td["operationId"].(string); opID == "" || auditFor(opID) != auditID {
		t.Fatalf("下架 auditId 与 operation 审计行不一致: op=%q audit=%q db=%q", opID, auditID, auditFor(opID))
	}

	// 2) 作者提交申诉（新 MCP 入口）：返回 apl_ + aud_。
	appeal := mustObj(ownerToken, "yaji_submit_appeal", map[string]any{
		"workId": fx.workID, "message": "P1-10 作者申诉：作品被误判，请管理员复核并恢复。",
	})
	appealID, _ := appeal["id"].(string)
	if !strings.HasPrefix(appealID, "apl_") || appeal["status"] != "open" {
		t.Fatalf("申诉结果不正确: %+v", appeal)
	}
	if audit, _ := appeal["auditId"].(string); !strings.HasPrefix(audit, "aud_") {
		t.Fatalf("申诉应返回真实 auditId: %+v", appeal)
	}

	// 3) 作者读取单作治理（新 MCP 入口）：taken_down、action、appeal、canAppeal=false（已申诉）。
	moderation := mustObj(ownerToken, "yaji_get_work_moderation", map[string]any{"workId": fx.workID})
	if moderation["state"] != "taken_down" || moderation["canAppeal"] != false {
		t.Fatalf("治理摘要不符合预期: %+v", moderation)
	}
	if m := mcpMap(moderation["action"]); m["id"] != actionID {
		t.Fatalf("治理摘要 action.id 期望 %s，实际 %+v", actionID, moderation["action"])
	}
	if m := mcpMap(moderation["appeal"]); m["id"] != appealID || m["status"] != "open" {
		t.Fatalf("治理摘要 appeal 不正确: %+v", moderation["appeal"])
	}

	// 4) 管理员申诉列表（已有工具）+ 处置（accepted）→ 真实 auditId。
	appeals := mustObj(adminToken, "yaji_list_appeals", map[string]any{"status": "open"})
	items, _ := appeals["items"].([]any)
	found := false
	for _, item := range items {
		if mcpMap(item)["id"] == appealID {
			found = true
		}
	}
	if !found {
		t.Fatalf("管理员申诉列表缺少 %s: %+v", appealID, appeals)
	}
	decided := mustObj(adminToken, "yaji_decide_appeal", map[string]any{
		"appealId": appealID, "decision": "accepted", "reason": "P1-10 复核通过，恢复作品",
	})
	if audit, _ := decided["auditId"].(string); !strings.HasPrefix(audit, "aud_") {
		t.Fatalf("申诉处置应返回真实 auditId: %+v", decided)
	}

	// 5) 作者复核：作品恢复、申诉已结案、作品可重新读取。
	// handleWorkModeration 的 state 是作品有效状态（active/archived），治理态在 action/canAppeal 与 WorkCard.moderation 中体现。
	after := mustObj(ownerToken, "yaji_get_work_moderation", map[string]any{"workId": fx.workID})
	if after["state"] == "taken_down" || after["canAppeal"] != false {
		t.Fatalf("恢复后治理摘要不符合预期: %+v", after)
	}
	if m := mcpMap(after["appeal"]); m["status"] != "accepted" {
		t.Fatalf("恢复后申诉状态期望 accepted: %+v", after["appeal"])
	}
	restored := mcpMap(mustObj(ownerToken, "yaji_get_work", map[string]any{"workId": fx.workID})["work"])
	if restored["id"] != fx.workID || mcpMap(restored["moderation"])["state"] != "clear" {
		t.Fatalf("恢复后作品治理态应为 clear: %+v", restored)
	}

	// 6) 新增后台读入口：后台作品列表 / Registry 健康 / 成员列表。
	adminWorks := mustObj(adminToken, "yaji_list_admin_works", map[string]any{"limit": 50})
	workItems, _ := adminWorks["items"].([]any)
	foundWork := false
	for _, item := range workItems {
		if mcpMap(item)["id"] == fx.workID {
			foundWork = true
		}
	}
	if !foundWork {
		t.Fatalf("后台作品列表缺少 %s", fx.workID)
	}
	health := mustObj(adminToken, "yaji_get_registry_health", map[string]any{})
	for _, key := range []string{"available", "distCount", "missingDist", "pendingPurges", "checkedAt"} {
		if _, ok := health[key]; !ok {
			t.Fatalf("Registry 健康缺少 %s: %+v", key, health)
		}
	}
	members := mustObj(adminToken, "yaji_list_members", map[string]any{})
	memberItems, _ := members["items"].([]any)
	if len(memberItems) == 0 {
		t.Fatalf("成员列表为空: %+v", members)
	}

	// 7) 精选（新 MCP 入口）：真实 auditId。
	featured := mustObj(adminToken, "yaji_feature_work", map[string]any{
		"workId": fx.workID, "featured": true, "reason": "P1-10 精选入口测试",
	})
	if featured["featured"] != true {
		t.Fatalf("精选结果应 featured=true: %+v", featured)
	}
	if audit, _ := featured["auditId"].(string); !strings.HasPrefix(audit, "aud_") {
		t.Fatalf("精选应返回真实 auditId: %+v", featured)
	}

	// 8) 成员处置（新 MCP 入口）：停用/启用临时成员，均返回真实 auditId。
	victim := e.register(t, "P1-10 待处置成员")
	disabled := mustObj(adminToken, "yaji_disable_member", map[string]any{
		"userId": victim.userID, "reason": "P1-10 成员处置测试",
	})
	if mcpMap(disabled["user"])["status"] != "disabled" {
		t.Fatalf("停用成员结果不正确: %+v", disabled)
	}
	if audit, _ := disabled["auditId"].(string); !strings.HasPrefix(audit, "aud_") {
		t.Fatalf("停用成员应返回真实 auditId: %+v", disabled)
	}
	enabled := mustObj(adminToken, "yaji_enable_member", map[string]any{
		"userId": victim.userID, "reason": "P1-10 成员恢复测试",
	})
	if mcpMap(enabled["user"])["status"] != "active" {
		t.Fatalf("启用成员结果不正确: %+v", enabled)
	}

	// 9) 角色拒绝：owner 令牌（无 admin）调用 admin 工具 → 工具级 isError，无 challenge。
	status, out, hdr := mcpPost(t, e.origin, ownerToken, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "yaji_get_registry_health", "arguments": map[string]any{}},
	})
	if status != http.StatusOK || hdr.Get("WWW-Authenticate") != "" {
		t.Fatalf("角色拒绝应为 200 无 challenge，实际 %d %q", status, hdr.Get("WWW-Authenticate"))
	}
	if res, _ := out["result"].(map[string]any); res["isError"] != true {
		t.Fatalf("角色拒绝应 isError=true: %+v", out)
	}
	// 非 owner 的发布令牌提交申诉 → 不成功且带 nextSteps。
	other := e.register(t, "P1-10 旁观者")
	otherToken, _, _ := oauthFlowMCP(t, other, cb, "yaji:read yaji:publish")
	bad, out := mcpCallTool(t, e.origin, otherToken, "yaji_submit_appeal", map[string]any{
		"workId": fx.workID, "message": "非 owner 不应能提交申诉（测试）",
	}, "")
	if !bad {
		t.Fatalf("非 owner 提交申诉不应成功: %+v", out)
	}
	if steps, _ := out["nextSteps"].([]any); len(steps) == 0 {
		t.Fatalf("申诉失败路径必须返回 nextSteps: %+v", out)
	}
}

// TestP1_11MCPSettingsAtomicAudit 覆盖 P1-11 MCP 部分：
// set_work_settings 禁止混合 visibility+其它字段（无部分写入）、同键异体 409、
// 工具返回真实 aud_ auditId、审计缺失不假成功。
func TestP1_11MCPSettingsAtomicAudit(t *testing.T) {
	e := getEnv(t)
	fx := setupRegistrySecurityFixture(t, e, "P1-11 MCP 原子与审计")
	const cb = "http://127.0.0.1:53682/callback"
	ownerToken, _, _ := oauthFlowMCP(t, fx.owner, cb, "yaji:read yaji:social yaji:publish")
	adminToken, _, _ := oauthFlowMCP(t, fx.admin, cb, "yaji:read yaji:admin")

	// 1) 混合提交 → invalid_params，且工作区未被部分修改（用 schema 支持的 allowDownload 字段）。
	bad, out := mcpCallTool(t, e.origin, ownerToken, "yaji_set_work_settings", map[string]any{
		"workId": fx.workID, "allowDownload": false, "visibility": "private",
	}, "")
	if !bad {
		t.Fatalf("visibility+其它字段混合提交应被拒绝: %+v", out)
	}
	if code, _ := out["code"].(string); code != "invalid_params" {
		t.Fatalf("混合提交错误码期望 invalid_params，实际 %q", code)
	}
	// 状态不变：作品仍 public，summary 未被部分写入。
	status, workOut, _ := fx.owner.json(http.MethodGet, "/api/works/"+fx.workID, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("读取作品失败: %d", status)
	}
	card := mcpMap(workOut["work"])
	if card["visibility"] != "public" {
		t.Fatalf("混合提交失败后可见性不应变化: %+v", card)
	}
	if card["allowDownload"] != true {
		t.Fatalf("混合提交失败后 allowDownload 不应被部分写入: %+v", card)
	}

	// 2) 单字段 settings 成功且返回真实 auditId。
	okOut := mcpObject(t, func() map[string]any {
		bad, out := mcpCallTool(t, e.origin, ownerToken, "yaji_set_work_settings", map[string]any{
			"workId": fx.workID, "showInstallCount": false,
		}, "")
		if bad {
			t.Fatalf("单字段设置失败: %+v", out)
		}
		return out
	}())
	if audit, _ := okOut["auditId"].(string); !strings.HasPrefix(audit, "aud_") {
		t.Fatalf("settings 成功应返回真实 aud_ auditId: %+v", okOut)
	}

	// 3) 同幂等键不同请求体 → 409 idempotency_conflict（工具错误，非假成功）。
	bad, first := mcpCallTool(t, e.origin, ownerToken, "yaji_set_work_settings", map[string]any{
		"workId": fx.workID, "showInstallCount": true,
	}, "p1-11-settings-key-1")
	if bad {
		t.Fatalf("首次幂等设置失败: %+v", first)
	}
	bad, second := mcpCallTool(t, e.origin, ownerToken, "yaji_set_work_settings", map[string]any{
		"workId": fx.workID, "showInstallCount": false,
	}, "p1-11-settings-key-1")
	if !bad {
		t.Fatalf("同键异体应返回错误: %+v", second)
	}
	if code, _ := second["code"].(string); code != "idempotency_conflict" {
		t.Fatalf("同键异体错误码期望 idempotency_conflict，实际 %q", code)
	}

	// 4) 审计缺失不得假成功：feature 已是目标值时 handler 幂等提前返回、无 audit 行；
	//    MCP 必须返回 audit_missing，而不是把无审计的 200 当成功。
	if out := mcpObject(t, func() map[string]any {
		bad, out := mcpCallTool(t, e.origin, adminToken, "yaji_feature_work", map[string]any{
			"workId": fx.workID, "featured": true, "reason": "P1-11 首次精选",
		}, "")
		if bad {
			t.Fatalf("首次精选失败: %+v", out)
		}
		return out
	}()); out["featured"] != true {
		t.Fatalf("首次精选应成功: %+v", out)
	}
	bad, noop := mcpCallTool(t, e.origin, adminToken, "yaji_feature_work", map[string]any{
		"workId": fx.workID, "featured": true, "reason": "P1-11 重复精选（无审计）",
	}, "")
	if !bad {
		t.Fatalf("无审计的幂等成功不得伪装为工具成功: %+v", noop)
	}
	if code, _ := noop["code"].(string); code != "audit_missing" {
		t.Fatalf("审计缺失错误码期望 audit_missing，实际 %q", code)
	}
	if steps, _ := noop["nextSteps"].([]any); len(steps) == 0 {
		t.Fatalf("audit_missing 必须返回 nextSteps: %+v", noop)
	}
}

// toErr 是测试内小工具：把格式化后的错误串转为 error（并发 goroutine 回传用）。
type testErr string

func (e testErr) Error() string { return string(e) }

func (s testErr) toErr() error { return s }

// TestP1_12RegistryDistInstallEvent 覆盖 P1-12 三入口之一：Registry dist 完整 200 GET
// 成功后计 install；HEAD/304/4xx/bot 不计，失败不阻断分发。
func TestP1_12RegistryDistInstallEvent(t *testing.T) {
	e := getEnv(t)
	fx := setupRegistrySecurityFixture(t, e, "P1-12 Registry install 事件")
	distPath := registryPackagePath(t, fx.pkgName) + "/" + fx.semver + "/dist"
	installCount := func() int64 {
		t.Helper()
		var n int64
		if err := e.store.QueryRow(context.Background(), `select install_count from works where id=$1`, fx.workID).Scan(&n); err != nil {
			t.Fatalf("读取 install_count 失败: %v", err)
		}
		return n
	}
	do := func(method, ua, ifNoneMatch string) (int, []byte) {
		t.Helper()
		req, _ := http.NewRequest(method, e.origin+distPath, nil)
		req.Header.Set("User-Agent", ua)
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s dist 请求失败: %v", method, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp.StatusCode, body
	}
	const ua = "Mozilla/5.0 (compatible; YajiP1Test/1.0)"
	if geta := installCount(); geta != 0 {
		t.Fatalf("初始 install_count 应为 0，实际 %d", geta)
	}
	status, body := do(http.MethodGet, ua, "")
	if status != http.StatusOK || len(body) == 0 {
		t.Fatalf("Registry dist 首次 GET 期望 200 有字节，实际 %d len=%d", status, len(body))
	}
	if got := installCount(); got != 1 {
		t.Fatalf("Registry dist 首次 200 GET 后 install_count 期望 1，实际 %d", got)
	}
	// 同 visitor/作品/版本/自然日去重：再次 GET 不重复计数。
	if status, _ := do(http.MethodGet, ua, ""); status != http.StatusOK {
		t.Fatalf("Registry dist 第二次 GET 期望 200，实际 %d", status)
	}
	if got := installCount(); got != 1 {
		t.Fatalf("同 visitor 重复 GET 不应重复计 install，实际 %d", got)
	}
	// HEAD 不计（无正文，writeBytes 返回 false）。
	if status, body := do(http.MethodHead, ua, ""); status != http.StatusOK || len(body) != 0 {
		t.Fatalf("HEAD 期望 200 空正文，实际 %d len=%d", status, len(body))
	}
	if got := installCount(); got != 1 {
		t.Fatalf("HEAD 不应计 install，实际 %d", got)
	}
	// 304 不计。
	firstETag := func() string {
		req, _ := http.NewRequest(http.MethodGet, e.origin+distPath, nil)
		req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; YajiP1Etag/1.0)")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("获取 ETag 失败: %v", err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.Header.Get("ETag")
	}()
	if firstETag == "" {
		t.Fatalf("dist 响应缺少 ETag")
	}
	// 上一个带新 UA 的 GET 会再计 1（新 visitor）；后续 304 不得再计。
	before := installCount()
	if status, _ := do(http.MethodGet, "Mozilla/5.0 (compatible; YajiP1Etag/1.0)", firstETag); status != http.StatusNotModified {
		t.Fatalf("条件请求期望 304，实际 %d", status)
	}
	if got := installCount(); got != before {
		t.Fatalf("304 不应计 install，before=%d after=%d", before, got)
	}
	// bot UA 不计。
	if status, _ := do(http.MethodGet, "Googlebot/2.1", ""); status != http.StatusOK {
		t.Fatalf("bot GET 仍应正常分发 200，实际 %d", status)
	}
	if got := installCount(); got != before {
		t.Fatalf("bot UA 不应计 install，before=%d after=%d", before, got)
	}
	// 分发拒绝（allowDownload=false）不计且不返回字节。
	fx.owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+fx.workID, map[string]any{"allowDownload": false})
	if status, body := do(http.MethodGet, "Mozilla/5.0 (compatible; YajiP1Denied/1.0)", ""); status != http.StatusForbidden || len(body) == 0 {
		t.Fatalf("allowDownload=false dist 期望 403，实际 %d", status)
	}
	if got := installCount(); got != before {
		t.Fatalf("分发拒绝不应计 install，before=%d after=%d", before, got)
	}
}

// TestP1_13IdempotentReplayStateGuards 覆盖 P1-13：幂等重放不能返回旧成功绕过
// 下架/转私/撤回/处置等后续状态变化；同键异体仍 409。HTTP 与 MCP 两个入口都验证。
func TestP1_13IdempotentReplayStateGuards(t *testing.T) {
	e := getEnv(t)
	fx := setupRegistrySecurityFixture(t, e, "P1-13 幂等重放守卫")
	const cb = "http://127.0.0.1:53682/callback"
	ownerToken, _, _ := oauthFlowMCP(t, fx.owner, cb, "yaji:read yaji:social yaji:publish")
	adminToken, _, _ := oauthFlowMCP(t, fx.admin, cb, "yaji:read yaji:admin")
	member := e.register(t, "P1-13 普通成员")

	// 1) HTTP：下架后重放下架前的成功结果 → 410/404 work_taken_down。
	patch := map[string]any{"summary": "P1-13 重放守卫摘要"}
	status, out, _ := fx.owner.json(http.MethodPatch, "/api/works/"+fx.workID, patch,
		map[string]string{"Idempotency-Key": "p1-13-http-patch-1"})
	if status != http.StatusOK {
		t.Fatalf("首次 PATCH 期望 200，实际 %d %+v", status, out)
	}
	td := fx.admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+fx.workID+"/takedown",
		map[string]any{"category": "security", "internalReason": "P1-13 重放守卫下架"})
	actionID, _ := td["actionId"].(string)
	status, out, _ = fx.owner.json(http.MethodPatch, "/api/works/"+fx.workID, patch,
		map[string]string{"Idempotency-Key": "p1-13-http-patch-1"})
	if status != http.StatusGone {
		t.Fatalf("下架后重放 PATCH 期望 410，实际 %d %+v", status, out)
	}
	if code := errorCode(out); code != "work_taken_down" {
		t.Fatalf("下架后重放错误码期望 work_taken_down，实际 %q", code)
	}
	// 同键异体仍 409（先于状态守卫，按 request hash 判定）。
	status, out, _ = fx.owner.json(http.MethodPatch, "/api/works/"+fx.workID, map[string]any{"summary": "不同请求体"},
		map[string]string{"Idempotency-Key": "p1-13-http-patch-1"})
	if status != http.StatusConflict || errorCode(out) != "idempotency_conflict" {
		t.Fatalf("同键异体期望 409 idempotency_conflict，实际 %d %+v", status, out)
	}
	fx.admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+fx.workID+"/restore",
		map[string]any{"actionId": actionID, "internalReason": "P1-13 恢复作品"})

	// 2) HTTP：公开时成员收藏成功；转私后重放同一幂等请求 → 404（不泄露私有作品）。
	status, out, _ = member.json(http.MethodPut, "/api/works/"+fx.workID+"/bookmark", nil,
		map[string]string{"Idempotency-Key": "p1-13-http-bookmark-1"})
	if status != http.StatusOK {
		t.Fatalf("公开作品成员收藏期望 200，实际 %d %+v", status, out)
	}
	fx.owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+fx.workID, map[string]any{"visibility": "private"})
	status, out, _ = member.json(http.MethodPut, "/api/works/"+fx.workID+"/bookmark", nil,
		map[string]string{"Idempotency-Key": "p1-13-http-bookmark-1"})
	if status != http.StatusNotFound {
		t.Fatalf("转私后重放收藏期望 404，实际 %d %+v", status, out)
	}
	fx.owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+fx.workID, map[string]any{"visibility": "public"})

	// 3) MCP：版本撤回后重放 publish_version 成功结果 → 404 version_not_found。
	v := fx.owner.createVersion(fx.workID, "v2.0.0", "index.html", htmlDoc("P1-13 重放版本"))
	vID, _ := v["id"].(string)
	fx.owner.confirmVersionLegal(fx.workID, vID)
	bad, out := mcpCallTool(t, e.origin, ownerToken, "yaji_publish_version", map[string]any{
		"workId": fx.workID, "versionId": vID,
	}, "p1-13-mcp-publish-1")
	if bad {
		t.Fatalf("首次 MCP 发布失败: %+v", out)
	}
	fx.owner.mustStatus(http.StatusOK, http.MethodPost,
		"/api/works/"+fx.workID+"/versions/"+vID+"/withdraw", map[string]any{"reason": "P1-13 撤回用于重放守卫"})
	bad, out = mcpCallTool(t, e.origin, ownerToken, "yaji_publish_version", map[string]any{
		"workId": fx.workID, "versionId": vID,
	}, "p1-13-mcp-publish-1")
	if !bad {
		t.Fatalf("撤回后重放发布不应成功: %+v", out)
	}
	if code, _ := out["code"].(string); code != "version_not_found" {
		t.Fatalf("撤回后重放错误码期望 version_not_found，实际 %q %+v", code, out)
	}

	// 4) A-07：申诉处置重放返回首次成功（动作自身终态），不报 invalid_state；审计不新增。
	td2 := fx.admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+fx.workID+"/takedown",
		map[string]any{"category": "security", "internalReason": "P1-13 申诉重放守卫下架"})
	action2, _ := td2["actionId"].(string)
	bad, appealOut := mcpCallTool(t, e.origin, ownerToken, "yaji_submit_appeal", map[string]any{
		"workId": fx.workID, "message": "P1-13 重放守卫申诉说明不少于十个字",
	}, "p1-13-mcp-appeal-1")
	if bad {
		t.Fatalf("提交申诉失败: %+v", appealOut)
	}
	appealID, _ := mcpObject(t, appealOut)["id"].(string)
	bad, decided := mcpCallTool(t, e.origin, adminToken, "yaji_decide_appeal", map[string]any{
		"appealId": appealID, "decision": "accepted", "reason": "P1-13 处理申诉",
	}, "p1-13-mcp-decide-1")
	if bad {
		t.Fatalf("处置申诉失败: %+v", decided)
	}
	bad, replayDecide := mcpCallTool(t, e.origin, adminToken, "yaji_decide_appeal", map[string]any{
		"appealId": appealID, "decision": "accepted", "reason": "P1-13 处理申诉",
	}, "p1-13-mcp-decide-1")
	if bad {
		t.Fatalf("A-07：动作自身终态（已处理申诉）同键重放应返回首次成功，不应拒绝: %+v", replayDecide)
	}
	if replayed, _ := replayDecide["idempotentReplayed"].(bool); !replayed {
		t.Fatalf("A-07：重放结果应标记 idempotentReplayed: %+v", replayDecide)
	}
	_ = action2
}

// TestP1_10MCPBuildMetadataExactVersion 覆盖 reviewer 指出的 MCP 精确版低风险缺口：
// 同核心不同 build metadata 并存时，yaji_get_work 的 version 选择器必须按完整规范化
// 标识精确匹配（+first/+second 各取各的版本与 dist），无 build 输入在多义时 404 不回退。
func TestP1_10MCPBuildMetadataExactVersion(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "MCP build 精确版所有者")
	const cb = "http://127.0.0.1:53682/callback"
	ownerToken, _, _ := oauthFlowMCP(t, owner, cb, "yaji:read yaji:publish")
	workID := owner.createWork("MCP build 精确版作品", "site")
	htmlFirst := htmlDoc("build first")
	htmlSecond := htmlDoc("build second")
	vFirst := owner.createVersion(workID, "v1.0.0+first", "index.html", htmlFirst)
	vSecond := owner.createVersion(workID, "v1.0.0+second", "index.html", htmlSecond)
	firstID, _ := vFirst["id"].(string)
	secondID, _ := vSecond["id"].(string)
	if firstID == "" || secondID == "" {
		t.Fatalf("创建 build metadata 版本失败: first=%+v second=%+v", vFirst, vSecond)
	}
	distOf := func(versionID string) string {
		t.Helper()
		var sha string
		if err := e.store.QueryRow(context.Background(), `select coalesce(dist_sha256,'') from work_versions where id=$1`, versionID).Scan(&sha); err != nil {
			t.Fatalf("读取版本 dist 失败: %v", err)
		}
		return sha
	}
	getByVersion := func(selector string) (bool, map[string]any) {
		t.Helper()
		return mcpCallTool(t, e.origin, ownerToken, "yaji_get_work", map[string]any{
			"workId": workID, "version": selector,
		}, "")
	}
	for _, tc := range []struct {
		selector string
		wantID   string
		wantHTML []byte
	}{
		{"1.0.0+first", firstID, htmlFirst},
		{"1.0.0+second", secondID, htmlSecond},
	} {
		bad, out := getByVersion(tc.selector)
		if bad {
			t.Fatalf("MCP get_work(%q) 失败: %+v", tc.selector, out)
		}
		version := mcpMap(mcpObject(t, out)["version"])
		if version["id"] != tc.wantID {
			t.Fatalf("MCP get_work(%q) 返回错误版本：%+v", tc.selector, version)
		}
		if got := mcpMap(version["dist"])["sha256"]; got != distOf(tc.wantID) {
			t.Fatalf("MCP get_work(%q) dist.sha256 不匹配：%v != %s", tc.selector, got, distOf(tc.wantID))
		}
		_ = tc.wantHTML
	}
	// 无 build 输入在多义时 404 version_not_found，不按优先级兜底。
	bad, out := getByVersion("1.0.0")
	if !bad {
		t.Fatalf("无 build 的多义选择不应成功: %+v", out)
	}
	if code, _ := out["code"].(string); code != "version_not_found" {
		t.Fatalf("多义选择错误码期望 version_not_found，实际 %q", code)
	}
	// 不存在的 build 组合同样 404。
	if bad, out := getByVersion("1.0.0+third"); !bad {
		t.Fatalf("不存在的 build 版本不应成功: %+v", out)
	}
}

// TestP1_10MCPManualVisibilityFlow 覆盖 reviewer 指出的 MCP manual 低风险缺口：
// 首次公开走 202 approval_required（MCP 返回 approvalId/pending_approval）；管理员批准后
// 复公开直接 200，不再产生审批。
func TestP1_10MCPManualVisibilityFlow(t *testing.T) {
	e := getEnv(t)
	e.setPublishReview(t, "manual")
	owner := e.register(t, "MCP manual 作者")
	admin := e.register(t, "MCP manual 管理员")
	e.promoteAdmin(t, admin)
	const cb = "http://127.0.0.1:53682/callback"
	ownerToken, _, _ := oauthFlowMCP(t, owner, cb, "yaji:read yaji:publish")

	workID := owner.createWork("MCP manual 作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("manual visibility"))
	vID, _ := v["id"].(string)
	owner.confirmVersionLegal(workID, vID)
	owner.publish(workID, vID)

	bad, out := mcpCallTool(t, e.origin, ownerToken, "yaji_set_work_visibility", map[string]any{
		"workId": workID, "visibility": "public",
	}, "")
	if bad {
		t.Fatalf("manual 首次公开 MCP 调用失败: %+v", out)
	}
	obj := mcpObject(t, out)
	approvalID, _ := obj["approvalId"].(string)
	if approvalID == "" {
		t.Fatalf("manual 首次公开应返回 approvalId: %+v", out)
	}
	if status, _ := out["status"].(string); status != "pending_approval" {
		t.Fatalf("manual 首次公开工具状态期望 pending_approval，实际 %q", status)
	}
	// 默认 nextSteps 必须引导审批而非假成功。
	if steps, _ := out["nextSteps"].([]any); len(steps) == 0 {
		t.Fatalf("manual 202 必须返回可执行 nextSteps: %+v", out)
	}
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/approvals/"+approvalID+"/approve",
		map[string]any{"reason": "MCP manual 审批通过"})
	if status, body, _ := admin.json(http.MethodGet, "/api/works/"+workID, nil, nil); status != http.StatusOK {
		t.Fatalf("批准后读取作品失败: %d %+v", status, body)
	}

	// 复公开（ever_public=true）直接 200，不产生审批。
	setVisibility := func(visibility string) map[string]any {
		t.Helper()
		bad, out := mcpCallTool(t, e.origin, ownerToken, "yaji_set_work_visibility", map[string]any{
			"workId": workID, "visibility": visibility,
		}, "")
		if bad {
			t.Fatalf("MCP set_work_visibility(%s) 失败: %+v", visibility, out)
		}
		return mcpObject(t, out)
	}
	if card := setVisibility("private"); card["visibility"] != "private" {
		t.Fatalf("转私应直接生效: %+v", card)
	}
	republic := setVisibility("public")
	if republic["visibility"] != "public" {
		t.Fatalf("复公开应直接生效: %+v", republic)
	}
	if republic["approvalId"] != nil {
		t.Fatalf("复公开不应再产生审批: %+v", republic)
	}
}
