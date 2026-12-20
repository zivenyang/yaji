package api_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"

	"yaji/internal/db"
	"yaji/internal/model"
)

// TestAgentEntryPointsAndEvidence 覆盖复审 P1：MCP 续办入口（维护者待办、按 ID 查审批、
// 治理撤回、版本验证证据写入口）以及 VersionView.evidence 读取。
func TestAgentEntryPointsAndEvidence(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "Agent 所有者")
	admin := e.register(t, "Agent 管理员")
	e.promoteAdmin(t, admin)
	reporter := e.register(t, "Agent 反馈者")
	redirect := "http://127.0.0.1:53682/callback"
	ownerToken, _, _ := oauthFlowMCP(t, owner, redirect, "yaji:read yaji:social yaji:feedback yaji:publish")
	adminToken, _, _ := oauthFlowMCP(t, admin, redirect, "yaji:read yaji:social yaji:feedback yaji:publish yaji:admin")

	// tools/list 必须声明新工具与可用 schema。
	status, out, _ := mcpPost(t, e.origin, adminToken, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	if status != http.StatusOK {
		t.Fatalf("tools/list 失败: %d", status)
	}
	tools := out["result"].(map[string]any)["tools"].([]any)
	toolMap := map[string]map[string]any{}
	for _, item := range tools {
		m, _ := item.(map[string]any)
		name, _ := m["name"].(string)
		toolMap[name] = m
	}
	for _, name := range []string{"yaji_get_approval", "yaji_admin_takedown_version", "yaji_record_version_evidence"} {
		tool := toolMap[name]
		if tool == nil {
			t.Fatalf("tools/list 缺少工具 %s", name)
		}
		schema, _ := tool["inputSchema"].(map[string]any)
		if schema == nil || schema["type"] != "object" {
			t.Fatalf("工具 %s 的 inputSchema 必须是对象: %+v", name, tool["inputSchema"])
		}
		if desc, _ := tool["description"].(string); strings.TrimSpace(desc) == "" {
			t.Fatalf("工具 %s 缺少描述", name)
		}
	}
	evSchema := toolMap["yaji_record_version_evidence"]["inputSchema"].(map[string]any)
	evProps, _ := evSchema["properties"].(map[string]any)
	for _, k := range []string{"harness", "harnessVersion", "environment", "task", "outcome", "method", "verificationKind", "number", "taskId"} {
		if evProps[k] == nil {
			t.Fatalf("证据工具 schema 缺少字段 %s", k)
		}
	}

	// 架构收敛：旧 quality 工作流工具已删除；report 举报兜底保留。
	for _, removed := range []string{"yaji_list_feedback_todo", "yaji_track_feedback", "yaji_resolve_feedback",
		"yaji_submit_feedback", "yaji_list_my_feedback", "yaji_get_feedback", "yaji_dismiss_report"} {
		if toolMap[removed] != nil {
			t.Fatalf("tools/list 不得再暴露旧反馈工具 %s", removed)
		}
	}
	workID := owner.createWork("Agent 公开作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("agent v1"))
	e.publishPublic(t, owner, admin, workID, v["id"].(string))
	// P2：旧 feedback 工具已删除；举报走新参数（category/detail）+ HTTP /reports。
	isErr, res := mcpCallTool(t, e.origin, ownerToken, "yaji_submit_report", map[string]any{
		"workId": workID, "versionId": v["id"], "category": "other", "detail": "MCP 举报：违规内容描述",
	}, "")
	if isErr {
		t.Fatalf("yaji_submit_report 失败: %+v", res)
	}
	reportObj, _ := res["object"].(map[string]any)
	if nested, ok := reportObj["report"].(map[string]any); ok {
		reportObj = nested
	}
	if reportObj["status"] != "open" {
		t.Fatalf("举报工具应返回 open 举报: %+v", res)
	}
	report := reporter.mustStatus(http.StatusCreated, http.MethodPost, "/api/works/"+workID+"/reports", map[string]any{
		"versionId": v["id"], "category": "spam", "detail": "HTTP 举报：垃圾内容描述",
	})
	if report["report"].(map[string]any)["category"] != "spam" {
		t.Fatalf("举报分类应保留: %+v", report)
	}

	// 按 ID 查审批（manual 模式专属，默认模式不产生审批）。
	e.cfg.PublishReview = "manual"
	work2 := owner.createWork("Agent 审批作品", "site")
	v2 := owner.createVersion(work2, "v1.0.0", "index.html", htmlDoc("agent apr"))
	owner.publish(work2, v2["id"].(string))
	apr := owner.mustStatus(http.StatusAccepted, http.MethodPatch, "/api/works/"+work2, map[string]any{"visibility": "public"})
	aprID := apr["approvalId"].(string)
	isErr, res = mcpCallTool(t, e.origin, ownerToken, "yaji_get_approval", map[string]any{"approvalId": aprID}, "")
	if isErr {
		t.Fatalf("查询审批失败: %+v", res)
	}
	if got, _ := res["object"].(map[string]any)["status"].(string); got != "pending" {
		t.Fatalf("审批状态期望 pending，实际 %q", got)
	}
	// 默认模式恢复：后续用例按默认放行执行。
	e.cfg.PublishReview = "auto"

	// 治理撤回：成员令牌因 scope 不足被 MCP 拒绝。
	status, out, _ = mcpPost(t, e.origin, ownerToken, map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{"name": "yaji_admin_takedown_version", "arguments": map[string]any{
			"workId": workID, "versionId": v["id"], "category": "other", "reason": "越权治理处置理由不少于十个字",
		}},
	})
	if status != http.StatusOK {
		t.Fatalf("成员调用治理撤回应为工具级拒绝（200），实际 %d %+v", status, out)
	}
	if res, _ := out["result"].(map[string]any); res["isError"] != true {
		t.Fatalf("成员调用治理撤回应 isError=true: %+v", out)
	}

	// 管理员单版处置 = quarantined，直接生效、不走审批（§3.5.2、lead 裁决 3/4）。
	work3 := owner.createWork("Agent 撤回作品", "site")
	v31 := owner.createVersion(work3, "v1.0.0", "index.html", htmlDoc("wd v1"))
	e.publishPublic(t, owner, admin, work3, v31["id"].(string))
	v32 := owner.createVersion(work3, "v1.1.0", "index.html", htmlDoc("wd v2"))
	owner.publish(work3, v32["id"].(string))
	isErr, res = mcpCallTool(t, e.origin, adminToken, "yaji_admin_takedown_version", map[string]any{
		"workId": work3, "versionId": v32["id"], "category": "other", "reason": "治理隔离默认版本理由",
	}, "")
	if isErr {
		t.Fatalf("治理隔离失败: %+v", res)
	}
	quarantined := res["object"].(map[string]any)["version"].(map[string]any)
	if quarantined["status"] != "quarantined" {
		t.Fatalf("管理员单版处置后状态应为 quarantined: %+v", quarantined)
	}
	// 隔离默认版后指针自动回退到 v31。
	if got := res["object"].(map[string]any)["defaultVersionId"]; got != v31["id"] {
		t.Fatalf("隔离默认版后指针应回退到 v1.0.0: %v", got)
	}
	isErr, res = mcpCallTool(t, e.origin, adminToken, "yaji_admin_takedown_version", map[string]any{
		"workId": work3, "versionId": v31["id"], "category": "other", "reason": "治理隔离旧版本的理由",
	}, "")
	if isErr {
		t.Fatalf("治理隔离旧版失败: %+v", res)
	}
	if res["object"].(map[string]any)["approvalId"] != nil {
		t.Fatalf("P1 管理员处置不应创建审批: %+v", res)
	}
	if res["status"] == "pending_approval" {
		t.Fatalf("管理员处置不应 pending_approval: %+v", res)
	}

	// 版本验证证据：MCP 写入口 + VersionView.evidence 读取。
	work4 := owner.createWork("Agent 证据作品", "site")
	v4 := owner.createVersion(work4, "v1.0.0", "index.html", htmlDoc("ev v1"))
	owner.publish(work4, v4["id"].(string))
	evidenceArgs := map[string]any{
		"workId": work4, "versionId": v4["id"], "harness": "claude-code",
		"harnessVersion": "2.0.0", "environment": "本地", "task": "最小 smoke",
		"outcome": "passed", "method": "manual",
	}
	isErr, res = mcpCallTool(t, e.origin, ownerToken, "yaji_record_version_evidence", evidenceArgs, "")
	if isErr {
		t.Fatalf("记录证据失败: %+v", res)
	}
	ev, _ := res["object"].(map[string]any)["evidence"].(map[string]any)
	for _, k := range []string{"id", "harness", "harnessVersion", "environment", "task", "outcome", "method", "recordedBy", "date"} {
		if _, ok := ev[k]; !ok {
			t.Fatalf("evidence 缺少字段 %s: %+v", k, ev)
		}
	}
	if ev["harness"] != "claude-code" || ev["outcome"] != "passed" {
		t.Fatalf("evidence 字段映射错误: %+v", ev)
	}
	if next, _ := res["nextSteps"].([]any); len(next) == 0 {
		t.Fatalf("证据工具应返回 nextSteps")
	}
	status, detail, _ := owner.json(http.MethodGet, "/api/works/"+work4+"?version="+v4["id"].(string), nil, nil)
	if status != http.StatusOK {
		t.Fatalf("读取证据详情失败: %d", status)
	}
	versions := detail["version"].(map[string]any)
	arr, _ := versions["evidence"].([]any)
	if len(arr) != 1 {
		t.Fatalf("VersionView.evidence 应包含 1 条记录: %+v", versions["evidence"])
	}
	if got := arr[0].(map[string]any)["harness"]; got != "claude-code" {
		t.Fatalf("evidence.harness 期望 claude-code，实际 %v", got)
	}

	// HTTP 写入口权限与状态校验。
	evidencePath := "/api/works/" + work4 + "/versions/" + v4["id"].(string) + "/evidence"
	reporter.mustStatus(http.StatusForbidden, http.MethodPost, evidencePath, map[string]any{
		"harness": "other", "task": "越权", "outcome": "passed",
	})
	ready := owner.createVersion(work4, "v1.1.0", "index.html", htmlDoc("ev ready"))
	owner.mustStatus(http.StatusConflict, http.MethodPost,
		"/api/works/"+work4+"/versions/"+ready["id"].(string)+"/evidence", map[string]any{
			"harness": "other", "task": "未发布", "outcome": "passed",
		})
	owner.mustStatus(http.StatusBadRequest, http.MethodPost, evidencePath, map[string]any{
		"harness": "other", "task": "非法 outcome", "outcome": "unknown",
	})
	created := owner.mustStatus(http.StatusCreated, http.MethodPost, evidencePath, map[string]any{
		"harness": "codex", "harnessVersion": "0.9", "environment": "CI",
		"task": "回归用例", "outcome": "failed", "method": "automated",
	})
	if created["evidence"].(map[string]any)["outcome"] != "failed" {
		t.Fatalf("HTTP 证据写入结果错误: %+v", created)
	}
	isErr, res = mcpCallTool(t, e.origin, ownerToken, "yaji_record_version_evidence", map[string]any{
		"workId": work4, "versionId": v4["id"], "harness": "x", "task": "非法 outcome", "outcome": "maybe",
	}, "")
	if !isErr || res["code"] != "invalid" {
		t.Fatalf("MCP 非法 outcome 应返回 invalid: isError=%v %+v", isErr, res)
	}
}

// TestDownloadOriginalFilenameAndContentType 覆盖 P1 分发语义：下载内容为确定性
// tarball（application/gzip、<owner>-<slug>-<semver>.tgz），字节 SHA-256 == dist_sha256，
// 原始上传包（单 HTML / ZIP）不再作为下载载体。
func TestDownloadOriginalFilenameAndContentType(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "下载头所有者")
	workID := owner.createWork("下载头作品", "site")

	html := htmlDoc("下载头单页")
	v1 := owner.createVersion(workID, "v1.0.0", "index.html", html)
	owner.publish(workID, v1["id"].(string))
	// P0-02：私有作品不提供分发字节，下载语义在公开作品上验证。
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"})

	dist := func(versionID string) (sha string, size int64, wantName string) {
		t.Helper()
		version, err := db.One[model.WorkVersion](context.Background(), e.store,
			`select * from work_versions where id=$1`, versionID)
		if err != nil || version.DistSHA256 == nil {
			t.Fatalf("版本 %s 缺少 dist_sha256: %v", versionID, err)
		}
		work, err := db.One[model.Work](context.Background(), e.store, `select * from works where id=$1`, workID)
		if err != nil || work.Slug == nil {
			t.Fatalf("读取作品 slug 失败: %v", err)
		}
		var username string
		if err := e.store.QueryRow(context.Background(), `select username from users where id=$1`, work.OwnerID).Scan(&username); err != nil {
			t.Fatalf("读取所有者用户名失败: %v", err)
		}
		return *version.DistSHA256, *version.DistSize, username + "-" + *work.Slug + "-" + version.Semver + ".tgz"
	}
	download := func(versionID, step string) []byte {
		t.Helper()
		dl := owner.mustStatus(http.StatusOK, http.MethodPost,
			"/api/works/"+workID+"/versions/"+versionID+"/download-ticket", nil)
		status, hdr, data := owner.do(http.MethodGet, dl["url"].(string), nil, "", nil)
		if status != http.StatusOK {
			t.Fatalf("%s 下载失败: %d %s", step, status, data)
		}
		if ct := hdr.Get("Content-Type"); !strings.HasPrefix(ct, "application/gzip") {
			t.Fatalf("%s Content-Type 期望 application/gzip，实际 %q", step, ct)
		}
		sha, size, wantName := dist(versionID)
		if dl["sha256"] != sha || int64(dl["size"].(float64)) != size {
			t.Fatalf("%s 票据摘要/大小应等于 dist（%s/%d），实际 %+v", step, sha, size, dl)
		}
		disp := hdr.Get("Content-Disposition")
		if !strings.Contains(disp, wantName) || !strings.Contains(disp, ".tgz") {
			t.Fatalf("%s 下载文件名期望 %s，实际 %q", step, wantName, disp)
		}
		sum := sha256.Sum256(data)
		if "sha256:"+hex.EncodeToString(sum[:]) != sha {
			t.Fatalf("%s 下载字节 SHA-256 与 dist_sha256 不一致", step)
		}
		return data
	}

	body := download(v1["id"].(string), "单 HTML 版本")
	if content := readTarballFile(t, body, "index.html"); !bytes.Equal(content, html) {
		t.Fatalf("单 HTML 版本的 tarball 内文件内容不一致")
	}

	zipData := mustZip(t, map[string][]byte{"index.html": htmlDoc("zip 内页")})
	v2 := owner.createVersion(workID, "v1.1.0", "bundle.zip", zipData)
	owner.publish(workID, v2["id"].(string))
	body = download(v2["id"].(string), "ZIP 版本")
	if content := readTarballFile(t, body, "index.html"); !bytes.Equal(content, htmlDoc("zip 内页")) {
		t.Fatalf("ZIP 版本的 tarball 内文件内容不一致")
	}
}

// TestMCPArtifactSchemaRejectedByAPI 覆盖复审 P2 的 API 集成路径：非法 MCP remotes
// 必须 400 invalid_artifact，合法结构才产生 formatCheck=passed 的版本。
func TestMCPArtifactSchemaRejectedByAPI(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "MCP 制品所有者")
	workID := owner.createWork("MCP 制品作品", "mcp")

	invalid := `{"name":"io.yaji/x","version":"1.0.0","remotes":"https://example.com/mcp"}`
	status, out := owner.createVersionRaw(workID, "v1.0.0", "server.json", []byte(invalid))
	if status != http.StatusBadRequest {
		t.Fatalf("非法 remotes 期望 400，实际 %d %+v", status, out)
	}
	if code, _ := out["error"].(map[string]any)["code"].(string); code != "invalid_artifact" {
		t.Fatalf("错误码期望 invalid_artifact，实际 %v", code)
	}

	valid := `{"name":"io.yaji/x","description":"合法描述","version":"1.0.0",
		"remotes":[{"type":"streamable-http","url":"https://example.com/mcp"}]}`
	status, out = owner.createVersionRaw(workID, "v1.1.0", "server.json", []byte(valid))
	if status != http.StatusCreated {
		t.Fatalf("合法 MCP 结构期望 201，实际 %d %+v", status, out)
	}
	version, _ := out["version"].(map[string]any)
	if version["formatCheck"] != "passed" {
		t.Fatalf("合法结构才应 formatCheck=passed: %+v", version)
	}
}
