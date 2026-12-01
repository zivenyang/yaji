package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// TestR01RegistryPublicExposurePolicy 复现外审 R-01：合成“已发布未确认法务旧版 + 已确认新版”
// 的遗留公开作品，断言该旧版在社区固定版、Registry manifest/dist/files、packument/标签、
// 票据等所有公开入口一致不可取；作者修复（撤回旧版并发新确认版）后新版本正常。
func TestR01RegistryPublicExposurePolicy(t *testing.T) {
	e := getEnv(t)
	fx := setupRegistrySecurityFixture(t, e, "R-01 Registry 暴露资格")
	regBase := registryPackagePath(t, fx.pkgName)
	ctx := context.Background()
	anon := e.newClient()
	anon.t = t

	// 造一个“已发布但未确认协议”的 2.0.0：正常创建 ready 版本后，直接落成遗留 published 态
	//（模拟整改前已公开的旧固定版；触发器的发布后不可变法务字段不适用于 OLD=ready 的这一次写入）。
	v2 := fx.owner.createVersion(fx.workID, "v2.0.0", "index.html", htmlDoc("R-01 未确认旧版"))
	v2ID, _ := v2["id"].(string)
	v2Semver, _ := v2["semver"].(string)
	if v2ID == "" || v2Semver == "" {
		t.Fatalf("创建 2.0.0 失败: %+v", v2)
	}
	var v2Dist string
	if err := e.store.QueryRow(ctx, `select coalesce(dist_sha256,'') from work_versions where id=$1`, v2ID).Scan(&v2Dist); err != nil || v2Dist == "" {
		t.Fatalf("2.0.0 缺少确定性 dist: %v", err)
	}
	conflictLegal := `{"license":{"source":"custom","conflict":true,"confidence":"high","candidates":[],"evidence":["LICENSE"],"suggested":{"kind":"custom"}},"copyright":{"candidates":[]},"needsConfirmation":true}`
	if _, err := e.store.Exec(ctx, `update work_versions
		set status='published', license_source='detected', legal_detection=$2::jsonb, published_at=now()
		where id=$1`, v2ID, conflictLegal); err != nil {
		t.Fatalf("注入遗留未确认 published 版本失败: %v", err)
	}

	code := func(client *testClient, path string) (int, string) {
		t.Helper()
		status, _, body := client.do(http.MethodGet, path, nil, "", nil)
		return status, string(body)
	}
	assertRegistryHidden := func(step string) {
		t.Helper()
		for _, path := range []string{
			regBase + "/" + v2Semver,
			regBase + "/" + v2Semver + "/dist",
			regBase + "/" + v2Semver + "/files/index.html",
		} {
			if status, body := code(fx.owner, path); status != http.StatusNotFound {
				t.Fatalf("%s：Registry %s 期望 404（不得分发未确认已发布版），实际 %d %s", step, path, status, truncateStr(body, 300))
			}
		}
	}
	// 1) 未确认旧版：Registry 固定版/字节必须 404（整改前 red：200）。
	assertRegistryHidden("未确认 2.0.0")
	// 2) packument/tags 不得把隐藏版当作 latest/default。
	status, _, raw := fx.owner.do(http.MethodGet, regBase, nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("packument 期望 200，实际 %d %s", status, raw)
	}
	var pack map[string]any
	if err := json.Unmarshal(raw, &pack); err != nil {
		t.Fatalf("packument JSON 解析失败: %v %s", err, raw)
	}
	if tags, _ := pack["distTags"].(map[string]any); tags != nil {
		if latest, _ := tags["latest"].(string); strings.Contains(latest, "2.0.0") {
			t.Fatalf("packument distTags.latest 不得指向未确认旧版: %+v", tags)
		}
	}
	if versions, _ := pack["versions"].([]any); len(versions) > 0 {
		for _, item := range versions {
			m, _ := item.(map[string]any)
			if sv, _ := m["semver"].(string); strings.Contains(sv, "2.0.0") {
				t.Fatalf("packument versions 不得包含未确认旧版 2.0.0: %+v", m)
			}
		}
	}
	// latest manifest 必须仍解析到可暴露的 1.0.0，不得 404（隐藏版应被跳过）。
	status, _, raw = fx.owner.do(http.MethodGet, regBase+"/latest", nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("latest manifest 期望 200（回退到已确认 1.0.0），实际 %d %s", status, raw)
	}
	if strings.Contains(string(raw), "2.0.0") {
		t.Fatalf("latest manifest 不得包含未确认旧版: %s", truncateStr(string(raw), 400))
	}
	// 3) 社区固定版：匿名 404；owner 可读元数据但不得取字节/票据（R-01 字节门禁对 owner 同样生效）。
	if status, body := code(anon, "/api/works/"+fx.workID+"?version="+v2Semver); status != http.StatusNotFound {
		t.Fatalf("匿名社区固定版期望 404，实际 %d %s", status, truncateStr(body, 300))
	}
	status, _, raw = fx.owner.do(http.MethodGet, "/api/works/"+fx.workID+"?version="+v2Semver, nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("owner 应能读取自己的未确认版本元数据（修复 UI 需要），实际 %d %s", status, raw)
	}
	if status, body, _ := fx.owner.json(http.MethodPost,
		"/api/works/"+fx.workID+"/versions/"+v2ID+"/download-ticket", nil, nil); status != http.StatusNotFound {
		t.Fatalf("owner 未确认版本下载票据期望 404（不得出字节），实际 %d %+v", status, body)
	}

	// 4) 作者修复：撤回未确认旧版，发布新的已确认 2.1.0；最新解析与字节恢复，旧版仍 404。
	fx.owner.mustStatus(http.StatusOK, http.MethodPost,
		"/api/works/"+fx.workID+"/versions/"+v2ID+"/withdraw", map[string]any{"reason": "R-01 撤回未确认遗留版本"})
	v3 := fx.owner.createVersion(fx.workID, "v2.1.0", "index.html", htmlDoc("R-01 修复后确认版"))
	v3ID, _ := v3["id"].(string)
	v3Semver, _ := v3["semver"].(string)
	if v3ID == "" || v3Semver == "" {
		t.Fatalf("创建修复版本失败: %+v", v3)
	}
	fx.owner.confirmVersionLegal(fx.workID, v3ID)
	fx.owner.publish(fx.workID, v3ID)
	if status, body := code(anon, regBase+"/"+v3Semver+"/dist"); status != http.StatusOK {
		t.Fatalf("修复后已确认 2.1.0 dist 期望 200，实际 %d %s", status, truncateStr(body, 300))
	}
	status, _, raw = fx.owner.do(http.MethodGet, regBase+"/latest", nil, "", nil)
	if status != http.StatusOK || !strings.Contains(string(raw), "2.1.0") {
		t.Fatalf("修复后 latest manifest 应指向 2.1.0，实际 %d %s", status, truncateStr(string(raw), 400))
	}
	assertRegistryHidden("撤回后的 2.0.0")

	// 5) 扫描阻断的已发布版本同样全入口隐藏（作者确认法务也不能放行）。
	v4 := fx.owner.createVersion(fx.workID, "v3.0.0", "index.html", htmlDoc("R-01 扫描阻断版"))
	v4ID, _ := v4["id"].(string)
	v4Semver, _ := v4["semver"].(string)
	if v4ID == "" || v4Semver == "" {
		t.Fatalf("创建扫描阻断版本失败: %+v", v4)
	}
	if _, err := e.store.Exec(ctx, `update work_versions
		set status='published', license_source='user', scan_state='blocked',
		scan_findings='[{"severity":"block","code":"aws_access_key","path":"config.js","line":1}]'::jsonb, published_at=now()
		where id=$1`, v4ID); err != nil {
		t.Fatalf("注入扫描阻断 published 版本失败: %v", err)
	}
	for _, path := range []string{
		regBase + "/" + v4Semver,
		regBase + "/" + v4Semver + "/dist",
		regBase + "/" + v4Semver + "/files/index.html",
	} {
		if status, body := code(fx.owner, path); status != http.StatusNotFound {
			t.Fatalf("扫描阻断版 Registry %s 期望 404，实际 %d %s", path, status, truncateStr(body, 300))
		}
	}
	// 版本撤回/隔离独立态：隔离后 Registry 固定版 404（管理员可通过 admin API 隔离已发布版本）。
	if status, body := code(fx.owner, regBase+"/"+v3Semver); status != http.StatusOK {
		t.Fatalf("对照：已确认 2.1.0 manifest 期望 200，实际 %d %s", status, truncateStr(body, 300))
	}
}

// truncateStr 截断测试断言输出，避免大响应污染日志。
func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
