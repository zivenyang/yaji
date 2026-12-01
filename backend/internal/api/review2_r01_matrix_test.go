package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// TestR01CrossEntryExposureMatrix 覆盖 R-01 跨入口一致性：合成“已发布未确认法务旧版 +
// 已确认新版”的遗留公开作品后，该旧版必须在 works 详情/版本列表/包 API/Registry/
// manifest/dist/files/下载票/预览票/MCP 解析全部一致隐藏；已确认版本仍正常。
func TestR01CrossEntryExposureMatrix(t *testing.T) {
	e := getEnv(t)
	fx := setupRegistrySecurityFixture(t, e, "R-01 跨入口矩阵")
	ctx := context.Background()
	anon := e.newClient()
	anon.t = t

	// 遗留未确认 2.0.0（published，法务冲突未确认）。
	v2 := fx.owner.createVersion(fx.workID, "v2.0.0", "index.html", htmlDoc("R-01 矩阵隐藏版"))
	v2ID, _ := v2["id"].(string)
	conflictLegal := `{"license":{"source":"custom","conflict":true,"confidence":"high","candidates":[],"evidence":["LICENSE"],"suggested":{"kind":"custom"}},"copyright":{"candidates":[]},"needsConfirmation":true}`
	if _, err := e.store.Exec(ctx, `update work_versions
		set status='published', license_source='detected', legal_detection=$2::jsonb, published_at=now()
		where id=$1`, v2ID, conflictLegal); err != nil {
		t.Fatalf("注入隐藏版失败: %v", err)
	}
	hidden := "2.0.0"

	// 1) works 固定版：匿名必须 404；版本列表匿名不得出现隐藏版。
	status, _, body := anon.do(http.MethodGet, "/api/works/"+fx.workID+"?version="+hidden, nil, "", nil)
	if status != http.StatusNotFound {
		t.Fatalf("R-01 works 固定版隐藏版期望 404，实际 %d %s", status, truncateStr(string(body), 200))
	}
	status, _, body = anon.do(http.MethodGet, "/api/works/"+fx.workID+"/versions", nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("R-01 匿名版本列表期望 200，实际 %d", status)
	}
	var list map[string]any
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("版本列表 JSON 解析失败: %v", err)
	}
	if strings.Contains(string(body), hidden) {
		t.Fatalf("R-01 匿名版本列表不得出现隐藏版 %s: %s", hidden, truncateStr(string(body), 400))
	}
	// 2) 包 API：packument 不含隐藏版、tags 不指向；精确版 404。
	pkgBase := packageAPIPath(t, fx.pkgName)
	status, _, body = anon.do(http.MethodGet, pkgBase, nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("R-01 包 packument 期望 200，实际 %d %s", status, truncateStr(string(body), 200))
	}
	if strings.Contains(string(body), `"`+hidden+`"`) {
		t.Fatalf("R-01 包 API 不得包含隐藏版 %s: %s", hidden, truncateStr(string(body), 400))
	}
	if status, _, _ := anon.do(http.MethodGet, pkgBase+"/"+hidden, nil, "", nil); status != http.StatusNotFound {
		t.Fatalf("R-01 包 API 精确隐藏版期望 404，实际 %d", status)
	}
	if status, _, _ := anon.do(http.MethodGet, pkgBase+"/latest", nil, "", nil); status != http.StatusOK {
		t.Fatalf("R-01 包 API @latest 应回退已确认版 200，实际 %d", status)
	}
	// 3) Registry：manifest/dist/files 全部 404；latest 不指向隐藏版且不含其内容。
	regBase := registryPackagePath(t, fx.pkgName)
	for _, path := range []string{
		regBase + "/" + hidden,
		regBase + "/" + hidden + "/dist",
		regBase + "/" + hidden + "/files/index.html",
	} {
		if status, _, body := anon.do(http.MethodGet, path, nil, "", nil); status != http.StatusNotFound {
			t.Fatalf("R-01 Registry %s 期望 404，实际 %d %s", path, status, truncateStr(string(body), 200))
		}
	}
	status, _, body = anon.do(http.MethodGet, regBase+"/latest", nil, "", nil)
	if status != http.StatusOK || strings.Contains(string(body), hidden) {
		t.Fatalf("R-01 Registry latest 应回退已确认版且不含隐藏版，实际 %d %s", status, truncateStr(string(body), 300))
	}
	// 4) 票据：隐藏版下载/预览票匿名签发均 404（不得出字节/预览）。
	versionPath := "/api/works/" + fx.workID + "/versions/" + v2ID
	if status, body, _ := anon.json(http.MethodPost, versionPath+"/download-ticket", nil, nil); status != http.StatusNotFound {
		t.Fatalf("R-01 隐藏版下载票期望 404，实际 %d %+v", status, body)
	}
	if status, body, _ := anon.json(http.MethodPost, versionPath+"/preview-ticket", map[string]any{}, nil); status != http.StatusNotFound {
		t.Fatalf("R-01 隐藏版预览票期望 404，实际 %d %+v", status, body)
	}
	// 5) MCP：packageRef @latest 解析到可暴露版本，不选隐藏版；owner 对隐藏版取下载票也 404。
	const cb = "http://127.0.0.1:53682/callback"
	ownerToken, _, _ := oauthFlowScope(t, fx.owner, cb, "yaji:read yaji:social yaji:publish")
	ownerName := strings.TrimPrefix(strings.SplitN(fx.pkgName, "/", 2)[0], "@")
	slug := strings.SplitN(fx.pkgName, "/", 2)[1]
	bad, out := mcpCallTool(t, e.origin, ownerToken, "yaji_get_work", map[string]any{
		"packageRef": "@" + ownerName + "/" + slug + "@latest",
	}, "")
	if bad {
		t.Fatalf("R-01 MCP packageRef @latest 失败: %+v", out)
	}
	version := mcpMap(mcpObject(t, out)["version"])
	if version["id"] == v2ID || strings.Contains(mcpString(version["semver"]), hidden) {
		t.Fatalf("R-01 MCP @latest 不得解析到隐藏版: %+v", version)
	}
	bad, ticketOut := mcpCallTool(t, e.origin, ownerToken, "yaji_create_download_ticket", map[string]any{
		"workId": fx.workID, "versionId": v2ID,
	}, "r01-matrix-ticket-1")
	if !bad {
		t.Fatalf("R-01 MCP 隐藏版下载票应失败（不出字节）: %+v", ticketOut)
	}
	// 6) 对照：已确认 1.0.0 的 Registry dist / 包精确版 / 下载票仍 200。
	confirmed := fx.semver
	if status, _, _ := anon.do(http.MethodGet, regBase+"/"+confirmed+"/dist", nil, "", nil); status != http.StatusOK {
		t.Fatalf("R-01 对照已确认版 Registry dist 期望 200，实际 %d", status)
	}
	if status, _, _ := anon.do(http.MethodGet, pkgBase+"/"+confirmed, nil, "", nil); status != http.StatusOK {
		t.Fatalf("R-01 对照已确认版包 API 期望 200，实际 %d", status)
	}
}

func mcpString(v any) string {
	s, _ := v.(string)
	return s
}
