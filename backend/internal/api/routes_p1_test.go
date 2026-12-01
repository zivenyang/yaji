package api_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// TestP1PackageAndLicenseRoutes 覆盖 task-14 新注册的包解析/协议只读路由：
// 认证边界、404 不泄露、方法不匹配 405、/api/ 兜底不吞路由，以及下架 410、私有 404。
func TestP1PackageAndLicenseRoutes(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "包路由所有者")
	admin := e.register(t, "包路由管理员")
	e.promoteAdmin(t, admin)
	anon := e.newClient()
	anon.t = t

	// 协议列表：公开可读，内置至少 13 种 SPDX/CC 协议。
	status, out, _ := anon.json(http.MethodGet, "/api/licenses", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /api/licenses 期望 200，实际 %d %+v", status, out)
	}
	licenses, _ := out["licenses"].([]any)
	if len(licenses) < 13 {
		t.Fatalf("协议列表期望 ≥13 种，实际 %d", len(licenses))
	}
	first, _ := licenses[0].(map[string]any)
	if first["id"] == nil || first["name"] == nil {
		t.Fatalf("协议项缺少 id/name: %+v", first)
	}
	// 方法不匹配：405。
	if status, _, _ := anon.do(http.MethodPost, "/api/licenses", nil, "application/json", nil); status != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/licenses 期望 405，实际 %d", status)
	}

	// availability：未登录 401；登录后返回可用性。
	if status, _, _ := anon.json(http.MethodGet, "/api/packages/availability?slug=route-smoke", nil, nil); status != http.StatusUnauthorized {
		t.Fatalf("匿名 availability 期望 401，实际 %d", status)
	}
	status, out, _ = owner.json(http.MethodGet, "/api/packages/availability?slug=route-smoke", nil, nil)
	if status != http.StatusOK || out["available"] == nil {
		t.Fatalf("登录 availability 期望 200 available，实际 %d %+v", status, out)
	}

	// 不存在包：metadata / resolve / dist 都 404，不泄露存在性。
	for _, path := range []string{
		"/api/packages/nosuchowner/nosuchslug",
		"/api/packages/nosuchowner/nosuchslug/latest",
		"/api/packages/nosuchowner/nosuchslug/1.0.0/dist",
	} {
		if status, _, _ := anon.json(http.MethodGet, path, nil, nil); status != http.StatusNotFound {
			t.Fatalf("GET %s 期望 404，实际 %d", path, status)
		}
	}

	// 私有作品：匿名 404；owner 可读自己的包元数据。
	privateCreated := owner.mustStatus(http.StatusCreated, http.MethodPost, "/api/works", map[string]any{
		"title": "包路由私有作品", "kind": "site",
	})
	privateID, _ := privateCreated["id"].(string)
	privatePkg, _ := privateCreated["packageName"].(string)
	if privateID == "" || privatePkg == "" {
		t.Fatalf("创建私有作品响应缺少 id/packageName: %+v", privateCreated)
	}
	privateVersion := owner.createVersion(privateID, "v1.0.0", "index.html", htmlDoc("包路由私有"))
	owner.publish(privateID, privateVersion["id"].(string))
	privatePath := packageAPIPath(t, privatePkg)
	if status, _, _ := anon.json(http.MethodGet, privatePath, nil, nil); status != http.StatusNotFound {
		t.Fatalf("匿名读取私有包期望 404，实际 %d", status)
	}
	if status, _, _ := owner.json(http.MethodGet, privatePath, nil, nil); status != http.StatusOK {
		t.Fatalf("owner 读取自己的私有包期望 200，实际 %d", status)
	}

	// 公开作品：metadata/resolve/dist/stats 全链路。
	created := owner.mustStatus(http.StatusCreated, http.MethodPost, "/api/works", map[string]any{
		"title": "包路由公开作品", "kind": "site",
	})
	workID, _ := created["id"].(string)
	packageName, _ := created["packageName"].(string)
	if workID == "" || packageName == "" {
		t.Fatalf("创建公开作品缺少 id/packageName: %+v", created)
	}
	html := htmlDoc("包路由公开内容")
	v := owner.createVersion(workID, "v1.0.0", "index.html", html)
	versionID, _ := v["id"].(string)
	owner.publish(workID, versionID)
	e.publishPublic(t, owner, admin, workID, versionID)
	d := persistVersionDist(t, e, workID, versionID, map[string][]byte{"index.html": html})

	pkgPath := packageAPIPath(t, packageName)
	status, out, _ = anon.json(http.MethodGet, pkgPath, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("公开包 metadata 期望 200，实际 %d %+v", status, out)
	}
	if out["package"] != packageName {
		t.Fatalf("packument package 期望 %s，实际 %v", packageName, out["package"])
	}
	// resolve latest：返回固定版本与摘要。
	status, out, _ = anon.json(http.MethodGet, pkgPath+"/latest", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("包解析 @latest 期望 200，实际 %d %+v", status, out)
	}
	if out["version"] != "1.0.0" || out["versionId"] != versionID {
		t.Fatalf("@latest 解析结果不正确: %+v", out)
	}
	// dist：确定性 tarball 字节与摘要。
	status, hdr, data := anon.do(http.MethodGet, pkgPath+"/1.0.0/dist", nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("包 dist 期望 200，实际 %d %s", status, data)
	}
	if ct := hdr.Get("Content-Type"); !strings.HasPrefix(ct, "application/gzip") {
		t.Fatalf("包 dist Content-Type 期望 application/gzip，实际 %q", ct)
	}
	sum := sha256.Sum256(data)
	if got := "sha256:" + hex.EncodeToString(sum[:]); got != d.Artifacts.DistSHA256 {
		t.Fatalf("包 dist 摘要不一致: %s != %s", got, d.Artifacts.DistSHA256)
	}
	// stats 路由已由 task-10 注册，公开作品匿名可读。
	status, out, _ = anon.json(http.MethodGet, "/api/works/"+workID+"/stats", nil, nil)
	if status != http.StatusOK || out["likes"] == nil {
		t.Fatalf("公开作品 stats 期望 200，实际 %d %+v", status, out)
	}

	// 下架：公开面 410 work_taken_down，不泄露包内容。
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/takedown",
		map[string]any{"category": "security", "internalReason": "包路由冒烟：验证下架公开面 410"})
	status, out, _ = anon.json(http.MethodGet, pkgPath, nil, nil)
	if status != http.StatusGone {
		t.Fatalf("下架包 metadata 期望 410，实际 %d %+v", status, out)
	}
	if code := errorCode(out); code != "work_taken_down" {
		t.Fatalf("下架包错误码期望 work_taken_down，实际 %q", code)
	}
	// 配置 404 时不泄露存在性（同 code）。
	e.cfg.TakedownPublicStatus = "404"
	status, out, _ = anon.json(http.MethodGet, pkgPath, nil, nil)
	if status != http.StatusNotFound || errorCode(out) != "work_taken_down" {
		t.Fatalf("404 配置下包 metadata 期望 404 work_taken_down，实际 %d %+v", status, out)
	}
	e.cfg.TakedownPublicStatus = ""

	// 方法不匹配：405（路由存在但方法不允许），而不是被 /api/ 兜底吞成 404。
	if status, _, _ := anon.do(http.MethodPut, pkgPath, nil, "application/json", nil); status != http.StatusMethodNotAllowed {
		t.Fatalf("PUT 包路径期望 405，实际 %d", status)
	}
	if status, _, _ := anon.do(http.MethodPost, "/api/packages/availability", nil, "application/json", nil); status != http.StatusMethodNotAllowed {
		t.Fatalf("POST availability 期望 405，实际 %d", status)
	}
	// /api/ 兜底：未知路径仍是 JSON 404。
	status, out, _ = anon.json(http.MethodGet, "/api/definitely-not-a-route", nil, nil)
	if status != http.StatusNotFound || errorCode(out) != "not_found" {
		t.Fatalf("未知 API 路径期望 404 not_found，实际 %d %+v", status, out)
	}
}

// TestP1RegistryAndSessionRoutes 覆盖 Registry 6 条路由的注册与 /api/auth/session 的
// publishReview 能力字段（契约 §10.10）。
func TestP1RegistryAndSessionRoutes(t *testing.T) {
	e := getEnv(t)
	anon := e.newClient()
	anon.t = t

	status, out, _ := anon.json(http.MethodGet, "/api/registry/.well-known", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("Registry .well-known 期望 200，实际 %d %+v", status, out)
	}
	status, out, _ = anon.json(http.MethodGet, "/api/registry/catalog", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("Registry catalog 期望 200，实际 %d %+v", status, out)
	}
	// 方法不匹配：405。
	if status, _, _ := anon.do(http.MethodPost, "/api/registry/catalog", nil, "application/json", nil); status != http.StatusMethodNotAllowed {
		t.Fatalf("POST registry catalog 期望 405，实际 %d", status)
	}
	// 不存在包：404，不泄露存在性。
	if status, _, _ := anon.json(http.MethodGet, "/api/registry/packages/nosuchowner/nosuchslug", nil, nil); status != http.StatusNotFound {
		t.Fatalf("Registry 不存在包期望 404，实际 %d", status)
	}

	// 会话实例能力：默认 auto 模式（测试环境显式设置，与 config.Load 默认一致）。
	old := e.cfg.PublishReview
	e.cfg.PublishReview = "auto"
	defer func() { e.cfg.PublishReview = old }()
	status, out, _ = anon.json(http.MethodGet, "/api/auth/session", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /api/auth/session 期望 200，实际 %d", status)
	}
	instance, _ := out["instance"].(map[string]any)
	if instance["publishReview"] != "auto" {
		t.Fatalf("实例能力 publishReview 期望 auto，实际 %+v", instance)
	}

	// /api/admin/registry（task-22）：匿名 401、普通成员 403、管理员 200 聚合形状。
	admin := e.register(t, "Registry 健康管理员")
	e.promoteAdmin(t, admin)
	member := e.register(t, "Registry 健康成员")
	if status, _, _ := anon.json(http.MethodGet, "/api/admin/registry", nil, nil); status != http.StatusUnauthorized {
		t.Fatalf("匿名 /api/admin/registry 期望 401，实际 %d", status)
	}
	if status, _, _ := member.json(http.MethodGet, "/api/admin/registry", nil, nil); status != http.StatusForbidden {
		t.Fatalf("普通成员 /api/admin/registry 期望 403，实际 %d", status)
	}
	status, out, _ = admin.json(http.MethodGet, "/api/admin/registry", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("管理员 /api/admin/registry 期望 200，实际 %d %+v", status, out)
	}
	for _, key := range []string{"available", "distCount", "missingDist", "pendingPurges", "checkedAt"} {
		if _, ok := out[key]; !ok {
			t.Fatalf("Registry 健康响应缺少 %s: %+v", key, out)
		}
	}
}

// TestP1UploadRouteRegistration 确认 task-9 的分片/完成路由已接线（未知 ID 404 upload_not_found，
// 而不是 /api/ 兜底的“接口不存在”）。
func TestP1UploadRouteRegistration(t *testing.T) {
	e := getEnv(t)
	anon := e.newClient()
	anon.t = t

	status, out, _ := anon.json(http.MethodGet, "/api/transfers/uploads/up_missing", nil, nil)
	if status != http.StatusNotFound || errorCode(out) != "upload_not_found" {
		t.Fatalf("未知上传 ID 期望 404 upload_not_found，实际 %d %+v", status, out)
	}
	for _, probe := range []struct {
		method, path string
		body         []byte
	}{
		{http.MethodPut, "/api/transfers/uploads/up_missing/parts/1", bytes.Repeat([]byte("x"), 16)},
		{http.MethodPost, "/api/transfers/uploads/up_missing/complete", []byte(`{"sha256":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","size":16}`)},
	} {
		status, _, raw := anon.do(probe.method, probe.path, probe.body, "application/octet-stream", map[string]string{"X-Part-Sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"})
		var parsed map[string]any
		_ = json.Unmarshal(raw, &parsed)
		if status != http.StatusNotFound || errorCode(parsed) != "upload_not_found" {
			t.Fatalf("%s %s 期望 404 upload_not_found，实际 %d %s", probe.method, probe.path, status, raw)
		}
	}
}

// packageAPIPath 把 canonical 包名 @owner/slug 转成 /api/packages/{owner}/{slug}。
func packageAPIPath(t *testing.T, packageName string) string {
	t.Helper()
	trimmed := strings.TrimPrefix(packageName, "@")
	parts := strings.SplitN(trimmed, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		t.Fatalf("packageName 格式不正确: %q", packageName)
	}
	return "/api/packages/" + parts[0] + "/" + parts[1]
}
