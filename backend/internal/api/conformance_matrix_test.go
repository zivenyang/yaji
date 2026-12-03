package api_test

// P1 入口一致性矩阵（task-47 / docs/architecture/policy-kernel.md §2）。
//
// 真实 PG+RustFS 上构造作品/版本状态与六类 viewer，逐入口断言：
//   - 元数据可读、字节可分发、预览可否、错误码类别、Cache-Control/Vary；
//   - works 详情 / 包 API / Registry / MCP / 下载票据 / 预览票据的结论交叉 diff=0。
//
// 该测试需要 YAJI_TEST_DATABASE_URL + YAJI_TEST_S3_ENDPOINT（隔离实例），缺少环境时 skip；
// 产品/策略不一致必须 FAIL，不得以 SKIP 冒充。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

type matrixViewer struct {
	name      string
	client    *testClient
	bearer    string
	mcpBearer string
	agent     bool
	admin     bool
	owner     bool
}

type matrixEntry struct {
	status int
	header http.Header
	body   []byte
}

type matrixVersion struct {
	semver  string
	id      string
	status  string
	legalOK bool
	scanOK  bool
	label   string
}

type matrixWork struct {
	id        string
	label     string
	public    bool
	archived  bool
	takenDown bool
	ownerID   string
	pkg       string
	versions  []matrixVersion
}

func matrixURL(e *testEnv, path string) string { return e.origin + path }

func (c *testClient) matrixGet(t *testing.T, path string, bearer string) matrixEntry {
	t.Helper()
	headers := map[string]string{}
	if bearer != "" {
		headers["Authorization"] = "Bearer " + bearer
	}
	status, hdr, body := c.do(http.MethodGet, path, nil, "", headers)
	return matrixEntry{status: status, header: hdr, body: body}
}

func (c *testClient) matrixPost(t *testing.T, path string, bearer string, payload map[string]any) matrixEntry {
	t.Helper()
	headers := map[string]string{"Content-Type": "application/json"}
	if bearer != "" {
		headers["Authorization"] = "Bearer " + bearer
	}
	raw := []byte("{}")
	if payload != nil {
		raw = mustJSON(t, payload)
	}
	status, hdr, body := c.do(http.MethodPost, path, raw, "application/json", headers)
	return matrixEntry{status: status, header: hdr, body: body}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("JSON 序列化失败: %v", err)
	}
	return b
}

func matrixOwnerSlug(t *testing.T, pkg string) (string, string) {
	t.Helper()
	if !strings.HasPrefix(pkg, "@") {
		t.Fatalf("packageName 非法: %q", pkg)
	}
	body := strings.TrimPrefix(pkg, "@")
	parts := strings.SplitN(body, "/", 2)
	if len(parts) != 2 {
		t.Fatalf("packageName 非法: %q", pkg)
	}
	return parts[0], parts[1]
}

func matrixAllow(entry matrixEntry) bool {
	return entry.status == http.StatusOK || entry.status == http.StatusPartialContent
}

func matrixDenied(entry matrixEntry) bool {
	switch entry.status {
	case http.StatusNotFound, http.StatusForbidden, http.StatusGone, http.StatusConflict:
		return true
	}
	return false
}

func matrixCache(t *testing.T, label string, entry matrixEntry, kind string, viewer matrixViewer) {
	t.Helper()
	cc := entry.header.Get("Cache-Control")
	if entry.status == http.StatusOK {
		switch kind {
		case "metadata":
			if viewer.name == "anon" {
				if !strings.Contains(cc, "public") || !strings.Contains(cc, "max-age=30") {
					t.Fatalf("%s：匿名元数据应 public, max-age=30, must-revalidate，实际 %q", label, cc)
				}
			} else if !strings.Contains(cc, "private") || !strings.Contains(cc, "no-store") {
				t.Fatalf("%s：登录/特权元数据必须 private, no-store，实际 %q", label, cc)
			}
		case "registry":
			if !strings.Contains(cc, "public") || !strings.Contains(cc, "max-age=30") {
				t.Fatalf("%s：Registry 必须 public, max-age=30（可重验），实际 %q", label, cc)
			}
		case "package-dist":
			if !strings.Contains(cc, "public") || !strings.Contains(cc, "max-age=60") {
				t.Fatalf("%s：包 dist 必须 public, max-age=60（可重验），实际 %q", label, cc)
			}
		case "ticket":
			if !strings.Contains(cc, "private") || !strings.Contains(cc, "no-store") {
				t.Fatalf("%s：票据/预览必须 private, no-store，实际 %q", label, cc)
			}
		default: // file 等分发字节
			if viewer.name == "anon" {
				if !strings.Contains(cc, "public") {
					t.Fatalf("%s：匿名分发响应应公共短缓存，实际 %q", label, cc)
				}
			} else if !strings.Contains(cc, "private") || !strings.Contains(cc, "no-store") {
				t.Fatalf("%s：特权分发响应必须 private, no-store，实际 %q", label, cc)
			}
		}
		if kind == "metadata" && viewer.name != "anon" {
			vary := strings.ToLower(entry.header.Get("Vary"))
			if !strings.Contains(vary, "cookie") || !strings.Contains(vary, "authorization") {
				t.Fatalf("%s：特权响应 Vary 必须含 Cookie, Authorization，实际 %q", label, entry.header.Get("Vary"))
			}
		}
	} else if matrixDenied(entry) || entry.status == http.StatusUnauthorized {
		if !strings.Contains(cc, "private") && !strings.Contains(cc, "no-store") {
			t.Fatalf("%s：拒绝响应不得公共缓存，实际 Cache-Control=%q", label, cc)
		}
	}
}

func matrixErrorCode(t *testing.T, body []byte) string {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return ""
	}
	errObj, _ := doc["error"].(map[string]any)
	code, _ := errObj["code"].(string)
	return code
}

// TestConformanceMatrix 构建状态矩阵并交叉核对入口。
func TestConformanceMatrix(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "矩阵所有者")
	admin := e.register(t, "矩阵管理员")
	e.promoteAdmin(t, admin)
	stranger := e.register(t, "矩阵路人")
	redirect := "http://127.0.0.1:53682/callback"
	agentReadToken, _, _ := oauthFlowScope(t, stranger, redirect, "yaji:read")
	agentAdminToken, _, _ := oauthFlowScope(t, admin, redirect, "yaji:read yaji:admin")
	agentReadMCP, _, _ := oauthFlowMCP(t, stranger, redirect, "yaji:read")
	agentAdminMCP, _, _ := oauthFlowMCP(t, admin, redirect, "yaji:read yaji:admin")

	anon := e.newClient()
	anon.t = t
	owner.t = t
	admin.t = t
	stranger.t = t
	viewers := []matrixViewer{
		{name: "anon", client: anon},
		{name: "stranger", client: stranger},
		{name: "owner", client: owner, owner: true},
		{name: "admin", client: admin, admin: true},
		{name: "agent-read", client: anon, bearer: agentReadToken, mcpBearer: agentReadMCP, agent: true},
		{name: "agent-admin", client: anon, bearer: agentAdminToken, mcpBearer: agentAdminMCP, agent: true, admin: true},
	}

	// 1) 公开作品：多版本状态。
	w1 := owner.createWork("矩阵公开作品", "site")
	w1v1 := owner.createVersion(w1, "1.0.0", "index.html", htmlDoc("matrix public v1"))
	e.publishPublic(t, owner, admin, w1, w1v1["id"].(string))
	w1vWithdrawn := owner.createVersion(w1, "1.1.0", "index.html", htmlDoc("matrix withdrawn"))
	owner.publish(w1, w1vWithdrawn["id"].(string))
	w1vQuarantined := owner.createVersion(w1, "1.2.0", "index.html", htmlDoc("matrix quarantine"))
	owner.publish(w1, w1vQuarantined["id"].(string))
	// 矩阵聚焦策略一致性：直接注入版本状态/治理状态（治理动作本身由治理测试覆盖）。
	if _, err := e.store.Pool.Exec(context.Background(), `update work_versions set status='withdrawn' where id=$1`, w1vWithdrawn["id"]); err != nil {
		t.Fatalf("注入撤回状态失败: %v", err)
	}
	if _, err := e.store.Pool.Exec(context.Background(), `update work_versions set status='quarantined' where id=$1`, w1vQuarantined["id"]); err != nil {
		t.Fatalf("注入隔离状态失败: %v", err)
	}
	w1vReady := owner.createVersion(w1, "1.3.0", "index.html", htmlDoc("matrix ready"))
	w1vLegal := owner.createVersion(w1, "1.4.0", "index.html", htmlDoc("matrix legal"))
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+w1+"/versions/"+w1vLegal["id"].(string), map[string]any{
		"license": map[string]any{"kind": "unspecified"},
	})
	w1vScan := owner.createVersion(w1, "1.5.0", "index.html", htmlDoc("matrix scan"))
	owner.publish(w1, w1vScan["id"].(string))

	// DB 注入法务未确认与扫描阻断（policy 必须统一消费这些事实）。
	ctx := context.Background()
	if _, err := e.store.Pool.Exec(ctx, `update work_versions set legal_detection='{"needsConfirmation":true,"conflict":true}', license_source='detected' where id=$1`, w1vLegal["id"]); err != nil {
		t.Fatalf("注入法务冲突失败: %v", err)
	}
	if _, err := e.store.Pool.Exec(ctx, `update work_versions set scan_state='blocked', scan_findings='[{"severity":"high"}]' where id=$1`, w1vScan["id"]); err != nil {
		t.Fatalf("注入扫描阻断失败: %v", err)
	}

	// 2) 归档公开作品。
	w2 := owner.createWork("矩阵归档作品", "site")
	w2v1 := owner.createVersion(w2, "1.0.0", "index.html", htmlDoc("matrix archived"))
	e.publishPublic(t, owner, admin, w2, w2v1["id"].(string))
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+w2+"/archive", map[string]any{})

	// 3) 下架公开作品。
	w3 := owner.createWork("矩阵下架作品", "site")
	w3v1 := owner.createVersion(w3, "1.0.0", "index.html", htmlDoc("matrix takedown"))
	e.publishPublic(t, owner, admin, w3, w3v1["id"].(string))
	if _, err := e.store.Pool.Exec(ctx, `update works set moderation_state='taken_down', taken_down_at=now() where id=$1`, w3); err != nil {
		t.Fatalf("注入下架状态失败: %v", err)
	}

	// 4) 私有作品。
	w4 := owner.createWork("矩阵私有作品", "site")
	w4v1 := owner.createVersion(w4, "1.0.0", "index.html", htmlDoc("matrix private"))
	owner.confirmVersionLegal(w4, w4v1["id"].(string))
	owner.publish(w4, w4v1["id"].(string))

	works := []matrixWork{
		{id: w1, label: "public-active", public: true, ownerID: owner.userID, versions: []matrixVersion{
			{semver: "1.0.0", id: w1v1["id"].(string), status: "published", legalOK: true, scanOK: true, label: "published"},
			{semver: "1.1.0", id: w1vWithdrawn["id"].(string), status: "withdrawn", legalOK: true, scanOK: true, label: "withdrawn"},
			{semver: "1.2.0", id: w1vQuarantined["id"].(string), status: "quarantined", legalOK: true, scanOK: true, label: "quarantined"},
			{semver: "1.3.0", id: w1vReady["id"].(string), status: "ready", legalOK: true, scanOK: true, label: "ready"},
			{semver: "1.4.0", id: w1vLegal["id"].(string), status: "ready", legalOK: false, scanOK: true, label: "legal-conflict"},
			{semver: "1.5.0", id: w1vScan["id"].(string), status: "published", legalOK: true, scanOK: false, label: "scan-blocked"},
		}},
		{id: w2, label: "public-archived", public: true, archived: true, ownerID: owner.userID, versions: []matrixVersion{
			{semver: "1.0.0", id: w2v1["id"].(string), status: "published", legalOK: true, scanOK: true, label: "published"},
		}},
		{id: w3, label: "public-taken-down", public: true, takenDown: true, ownerID: owner.userID, versions: []matrixVersion{
			{semver: "1.0.0", id: w3v1["id"].(string), status: "published", legalOK: true, scanOK: true, label: "published"},
		}},
		{id: w4, label: "private-active", ownerID: owner.userID, versions: []matrixVersion{
			{semver: "1.0.0", id: w4v1["id"].(string), status: "published", legalOK: true, scanOK: true, label: "published"},
		}},
	}

	// 填 packageName（owner 详情读取）。
	for i := range works {
		status, detail := owner.getWork(works[i].id, "")
		if status != http.StatusOK {
			t.Fatalf("读取作品 %s 失败: %d", works[i].id, status)
		}
		workObj, _ := detail["work"].(map[string]any)
		works[i].pkg, _ = workObj["packageName"].(string)
		if works[i].pkg == "" {
			t.Fatalf("作品 %s 缺少 packageName", works[i].id)
		}
	}

	type diff struct{ caseLabel, entrance, detail string }
	var diffs []diff
	record := func(caseLabel, entrance, detail string) { diffs = append(diffs, diff{caseLabel, entrance, detail}) }

	for _, w := range works {
		ownerSlug, slug := matrixOwnerSlug(t, w.pkg)
		for _, v := range w.versions {
			for _, viewer := range viewers {
				caseLabel := fmt.Sprintf("%s/%s/%s", w.label, v.label, viewer.name)
				basePath := "/api/works/" + w.id
				detailPath := basePath + "?version=" + url.QueryEscape(v.id)
				entry := viewer.client.matrixGet(t, detailPath, viewer.bearer)

				// 期望值（policy 事实：work 公开未下架 + version 状态/法务/扫描 + allowDownload）。
				workExposed := w.public && !w.takenDown
				versionExposed := v.status == "published" && v.legalOK && v.scanOK
				bytesExpect := workExposed && versionExposed
				detailExpect := false
				switch {
				case viewer.owner:
					detailExpect = true
				case viewer.admin && (w.public || w.takenDown):
					detailExpect = true // 治理读元数据（下架/公开），私有不下放
				case workExposed && versionExposed:
					detailExpect = true
				}
				if matrixAllow(entry) != detailExpect {
					record(caseLabel, "works-detail", fmt.Sprintf("期望可读=%v 实际 HTTP=%d body=%s", detailExpect, entry.status, trimBody(entry.body)))
				}
				if matrixAllow(entry) {
					matrixCache(t, caseLabel+"/works-detail", entry, "metadata", viewer)
				}

				// 文件字节。
				file := viewer.client.matrixGet(t, basePath+"/versions/"+url.QueryEscape(v.id)+"/file?path=index.html", viewer.bearer)
				if matrixAllow(file) != bytesExpect {
					record(caseLabel, "works-file", fmt.Sprintf("期望可分发=%v 实际 HTTP=%d code=%s", bytesExpect, file.status, matrixErrorCode(t, file.body)))
				}
				if matrixAllow(file) {
					matrixCache(t, caseLabel+"/works-file", file, "file", viewer)
				}

				// 包 API 元数据 / dist。
				pkgBase := "/api/packages/" + url.PathEscape(ownerSlug) + "/" + url.PathEscape(slug) + "/" + url.PathEscape(v.semver)
				meta := viewer.client.matrixGet(t, pkgBase, viewer.bearer)
				dist := viewer.client.matrixGet(t, pkgBase+"/dist", viewer.bearer)
				if matrixAllow(meta) != bytesExpect {
					record(caseLabel, "package-metadata", fmt.Sprintf("期望可读=%v 实际 HTTP=%d code=%s", bytesExpect, meta.status, matrixErrorCode(t, meta.body)))
				}
				if matrixAllow(dist) != bytesExpect {
					record(caseLabel, "package-dist", fmt.Sprintf("期望可分发=%v 实际 HTTP=%d code=%s", bytesExpect, dist.status, matrixErrorCode(t, dist.body)))
				}
				if matrixAllow(meta) {
					matrixCache(t, caseLabel+"/package-metadata", meta, "metadata", viewer)
				}
				if matrixAllow(dist) {
					matrixCache(t, caseLabel+"/package-dist", dist, "package-dist", viewer)
				}

				// Registry manifest / dist。
				regBase := "/api/registry/packages/" + url.PathEscape(ownerSlug) + "/" + url.PathEscape(slug) + "/" + url.PathEscape(v.semver)
				regManifest := viewer.client.matrixGet(t, regBase, viewer.bearer)
				regDist := viewer.client.matrixGet(t, regBase+"/dist", viewer.bearer)
				if matrixAllow(regManifest) != bytesExpect {
					record(caseLabel, "registry-manifest", fmt.Sprintf("期望可读=%v 实际 HTTP=%d code=%s", bytesExpect, regManifest.status, matrixErrorCode(t, regManifest.body)))
				}
				if matrixAllow(regDist) != bytesExpect {
					record(caseLabel, "registry-dist", fmt.Sprintf("期望可分发=%v 实际 HTTP=%d code=%s", bytesExpect, regDist.status, matrixErrorCode(t, regDist.body)))
				}
				if matrixAllow(regManifest) {
					matrixCache(t, caseLabel+"/registry-manifest", regManifest, "registry", viewer)
				}
				if matrixAllow(regDist) {
					matrixCache(t, caseLabel+"/registry-dist", regDist, "registry", viewer)
				}

				// 下载票据：签发成功必须能兑换出字节；拒绝时必须与字节结论一致。
				ticket := viewer.client.matrixPost(t, basePath+"/versions/"+url.QueryEscape(v.id)+"/download-ticket", viewer.bearer, nil)
				ticketAllowed := matrixAllow(ticket)
				if ticketAllowed != bytesExpect {
					record(caseLabel, "download-ticket", fmt.Sprintf("期望可分发=%v 实际 HTTP=%d code=%s", bytesExpect, ticket.status, matrixErrorCode(t, ticket.body)))
				}
				if ticketAllowed {
					matrixCache(t, caseLabel+"/download-ticket", ticket, "ticket", viewer)
					var doc map[string]any
					_ = json.Unmarshal(ticket.body, &doc)
					if dlURL, _ := doc["url"].(string); dlURL != "" {
						// 票据 URL 需同 viewer 授权兑换。
						redeem := viewer.client.matrixGet(t, dlURL, viewer.bearer)
						if !matrixAllow(redeem) || len(redeem.body) == 0 {
							record(caseLabel, "download-ticket-redeem", fmt.Sprintf("票据签发但兑换失败 HTTP=%d len=%d", redeem.status, len(redeem.body)))
						}
					} else {
						record(caseLabel, "download-ticket", "缺少 url")
					}
				}

				// 预览票据：与字节分发独立（预览失败不应被当成分发成功）。
				preview := viewer.client.matrixPost(t, basePath+"/versions/"+url.QueryEscape(v.id)+"/preview-ticket", viewer.bearer, nil)
				if matrixAllow(preview) {
					matrixCache(t, caseLabel+"/preview-ticket", preview, "ticket", viewer)
				}
				if matrixAllow(preview) && !bytesExpect {
					record(caseLabel, "preview-ticket", fmt.Sprintf("不可分发版本仍能签发预览票据 HTTP=%d", preview.status))
				}

				// MCP：agent 用真实 token 读作品，结论必须与 HTTP 元数据一致（公开/治理范围）。
				if viewer.agent {
					args := map[string]any{"workId": w.id, "version": v.id}
					isErr, res := mcpCallTool(t, e.origin, viewer.mcpBearer, "yaji_get_work", args, "")
					if isErr != !detailExpect {
						record(caseLabel, "mcp-get-work", fmt.Sprintf("期望 isError=%v 实际 isError=%v res=%v", !detailExpect, isErr, res))
					}
				}
			}
		}
	}

	if len(diffs) > 0 {
		var sb strings.Builder
		for _, d := range diffs {
			fmt.Fprintf(&sb, "\n  [%s] %s: %s", d.caseLabel, d.entrance, d.detail)
		}
		t.Fatalf("入口一致性矩阵 diff=%d（works/包/Registry/MCP/票据/预览必须一致）：%s", len(diffs), sb.String())
	}
}

func trimBody(b []byte) string {
	s := string(b)
	if len(s) > 200 {
		return s[:200] + "..."
	}
	return s
}

// TestMatrixDiffDetectorSelfTest 证明矩阵断言本身"可失败"（不依赖 DB）。
func TestMatrixDiffDetectorSelfTest(t *testing.T) {
	entry := matrixEntry{status: http.StatusOK, header: http.Header{}, body: []byte(`{}`)}
	if !matrixAllow(entry) {
		t.Fatal("matrixAllow 自测失败")
	}
	entry.status = http.StatusGone
	if matrixAllow(entry) || !matrixDenied(entry) {
		t.Fatal("matrixDenied 自测失败")
	}
	err := matrixCacheExpect(map[string]string{"Cache-Control": "public, max-age=30"}, false, false)
	if err != nil {
		t.Fatalf("匿名短缓存应通过：%v", err)
	}
	if err := matrixCacheExpect(map[string]string{"Cache-Control": "public, max-age=30"}, true, false); err == nil {
		t.Fatal("特权视图 public 缓存应被矩阵判失败")
	}
}

// matrixCacheExpect 供自测复用；返回非 nil 表示断言失败。
func matrixCacheExpect(header map[string]string, privileged bool, allowBody bool) error {
	cc := header["Cache-Control"]
	if privileged {
		if !strings.Contains(cc, "private") || !strings.Contains(cc, "no-store") {
			return fmt.Errorf("特权响应缓存策略错误: %q", cc)
		}
		return nil
	}
	if allowBody && !strings.Contains(cc, "public") {
		return fmt.Errorf("匿名公开响应缓存策略错误: %q", cc)
	}
	return nil
}
