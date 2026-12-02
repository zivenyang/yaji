package api_test

// GET /api/admin/mirror 集成测试（docs/api-contract.md §4.1）：
//   - admin only（未登录 401、普通用户 403）；
//   - YAJI_MIRROR_STATUS_URL 未配置 → {configured:false}；
//   - 配置时 2s 内探测镜像 /api/mirror/status，返回 healthy/mode/staleItems/lastSyncAt/lastError/checkedAt；
//   - 探测失败/非法 URL → configured:true + healthy:false + lastError；
//   - URL 中的 userinfo/query 凭据绝不回显；响应恒 private,no-store。

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestAdminMirrorStatus(t *testing.T) {
	e := getEnv(t)
	admin := e.register(t, "镜像健康管理员")
	e.promoteAdmin(t, admin)
	user := e.register(t, "镜像健康普通用户")
	anon := e.newClient()
	anon.t = t

	t.Setenv("YAJI_MIRROR_STATUS_URL", "")
	if status, _, _ := anon.json(http.MethodGet, "/api/admin/mirror", nil, nil); status != http.StatusUnauthorized {
		t.Fatalf("匿名读镜像健康期望 401，实际 %d", status)
	}
	if status, body, _ := user.json(http.MethodGet, "/api/admin/mirror", nil, nil); status != http.StatusForbidden {
		t.Fatalf("普通用户读镜像健康期望 403，实际 %d %+v", status, body)
	}
	status, unconfigured, hdr := admin.json(http.MethodGet, "/api/admin/mirror", nil, nil)
	if status != http.StatusOK || unconfigured["configured"] != false {
		t.Fatalf("未配置时应 {configured:false}: %d %+v", status, unconfigured)
	}
	if cc := hdr.Get("Cache-Control"); cc != "private, no-store" {
		t.Fatalf("镜像健康响应必须 private,no-store，实际 %q", cc)
	}
	if vary := hdr.Get("Vary"); !strings.Contains(vary, "Cookie") {
		t.Fatalf("镜像健康响应应带 Vary: Cookie, Authorization，实际 %q", vary)
	}
	if _, ok := unconfigured["checkedAt"]; !ok {
		t.Fatalf("应返回 checkedAt: %+v", unconfigured)
	}

	// 成功探测：配置为镜像基址，探测 URL 必须追加 /api/mirror/status。
	var probedPath string
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probedPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"mode":"sync","origin":"https://origin.example","cacheDir":"/data","packuments":3,"manifests":4,"dists":5,"staleItems":2,"lastSyncAt":"2026-12-01T00:00:00Z","lastError":null,"healthy":true}`))
	}))
	defer mirror.Close()
	t.Setenv("YAJI_MIRROR_STATUS_URL", mirror.URL)
	status, healthy, _ := admin.json(http.MethodGet, "/api/admin/mirror", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("配置镜像后期望 200，实际 %d %+v", status, healthy)
	}
	if probedPath != "/api/mirror/status" {
		t.Fatalf("应探测镜像 /api/mirror/status，实际 %q", probedPath)
	}
	if healthy["configured"] != true || healthy["healthy"] != true || healthy["mode"] != "sync" {
		t.Fatalf("健康摘要字段不正确: %+v", healthy)
	}
	if healthy["staleItems"] != float64(2) || healthy["lastSyncAt"] != "2026-12-01T00:00:00Z" {
		t.Fatalf("staleItems/lastSyncAt 应透传: %+v", healthy)
	}
	if healthy["lastError"] != nil {
		t.Fatalf("健康时 lastError 应为 null: %+v", healthy["lastError"])
	}
	if got, _ := healthy["url"].(string); got != mirror.URL+"/api/mirror/status" {
		t.Fatalf("url 应回显剥离凭据后的探测地址，实际 %q", got)
	}
	if _, ok := healthy["checkedAt"]; !ok {
		t.Fatalf("应返回 checkedAt: %+v", healthy)
	}

	// 探测失败（HTTP 503）：configured=true + healthy=false + lastError 非空。
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusServiceUnavailable)
	}))
	defer failing.Close()
	t.Setenv("YAJI_MIRROR_STATUS_URL", failing.URL)
	status, unhealthy, _ := admin.json(http.MethodGet, "/api/admin/mirror", nil, nil)
	if status != http.StatusOK || unhealthy["configured"] != true || unhealthy["healthy"] != false {
		t.Fatalf("探测失败应 configured=true/healthy=false: %d %+v", status, unhealthy)
	}
	if le, _ := unhealthy["lastError"].(string); le == "" {
		t.Fatalf("探测失败应返回 lastError: %+v", unhealthy)
	}

	// 凭据剥离：userinfo/query 不得出现在响应 url 中，也不带凭据发请求。
	parsed, err := url.Parse(mirror.URL)
	if err != nil {
		t.Fatal(err)
	}
	tainted := "http://mirroruser:mirrorsecret@" + parsed.Host + "/?token=should-not-leak"
	t.Setenv("YAJI_MIRROR_STATUS_URL", tainted)
	status, sanitized, _ := admin.json(http.MethodGet, "/api/admin/mirror", nil, nil)
	if status != http.StatusOK || sanitized["healthy"] != true {
		t.Fatalf("剥离凭据后探测应成功: %d %+v", status, sanitized)
	}
	echo, _ := sanitized["url"].(string)
	if strings.Contains(echo, "mirrorsecret") || strings.Contains(echo, "token=") || strings.Contains(echo, "mirroruser") {
		t.Fatalf("响应 url 不得包含凭据/query: %q", echo)
	}
	if echo != mirror.URL+"/api/mirror/status" {
		t.Fatalf("剥离后的 url 不正确: %q", echo)
	}

	// 非法 URL：configured=true + healthy=false + lastError，不得 panic。
	t.Setenv("YAJI_MIRROR_STATUS_URL", "not-a-url")
	status, invalid, _ := admin.json(http.MethodGet, "/api/admin/mirror", nil, nil)
	if status != http.StatusOK || invalid["configured"] != true || invalid["healthy"] != false {
		t.Fatalf("非法 URL 应 configured=true/healthy=false: %d %+v", status, invalid)
	}
	if le, _ := invalid["lastError"].(string); le == "" {
		t.Fatalf("非法 URL 应返回 lastError: %+v", invalid)
	}
}
