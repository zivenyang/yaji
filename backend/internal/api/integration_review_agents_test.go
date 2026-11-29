package api_test

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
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
	ownerToken, _, _ := oauthFlowScope(t, owner, redirect, "yaji:read yaji:social yaji:feedback yaji:publish")
	adminToken, _, _ := oauthFlowScope(t, admin, redirect, "yaji:read yaji:admin")

	// tools/list 必须声明新工具与可用 schema。
	status, out, _ := mcpPost(t, e.origin, ownerToken, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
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
	for _, name := range []string{"yaji_list_feedback_todo", "yaji_get_approval", "yaji_admin_withdraw_version", "yaji_record_version_evidence"} {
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
	for _, k := range []string{"harness", "harnessVersion", "environment", "task", "outcome", "method"} {
		if evProps[k] == nil {
			t.Fatalf("证据工具 schema 缺少字段 %s", k)
		}
	}

	// 维护者待办：公开作品上的 quality 反馈。
	workID := owner.createWork("Agent 公开作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("agent v1"))
	e.publishPublic(t, owner, admin, workID, v["id"].(string))
	reporter.mustStatus(http.StatusCreated, http.MethodPost, "/api/works/"+workID+"/feedback", map[string]any{
		"versionId": v["id"], "kind": "quality", "title": "待办反馈", "expected": "正确", "actual": "错误",
	})
	isErr, res := mcpCallTool(t, e.origin, ownerToken, "yaji_list_feedback_todo", map[string]any{}, "")
	if isErr {
		t.Fatalf("维护者待办工具失败: %+v", res)
	}
	items, _ := res["object"].(map[string]any)["items"].([]any)
	if len(items) == 0 {
		t.Fatalf("维护者待办应包含 quality 反馈: %+v", res)
	}

	// 按 ID 查审批。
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

	// 治理撤回：成员令牌因 scope 不足被 MCP 拒绝。
	status, out, _ = mcpPost(t, e.origin, ownerToken, map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{"name": "yaji_admin_withdraw_version", "arguments": map[string]any{
			"workId": workID, "versionId": v["id"], "reason": "越权撤回",
		}},
	})
	if status != http.StatusForbidden {
		t.Fatalf("成员调用治理撤回期望 403，实际 %d %+v", status, out)
	}

	// 管理员撤回非推荐版本 → 直接生效；撤回推荐版 → 需要另一名管理员审批。
	work3 := owner.createWork("Agent 撤回作品", "site")
	v31 := owner.createVersion(work3, "v1.0.0", "index.html", htmlDoc("wd v1"))
	e.publishPublic(t, owner, admin, work3, v31["id"].(string))
	v32 := owner.createVersion(work3, "v1.1.0", "index.html", htmlDoc("wd v2"))
	owner.publish(work3, v32["id"].(string))
	isErr, res = mcpCallTool(t, e.origin, adminToken, "yaji_admin_withdraw_version", map[string]any{
		"workId": work3, "versionId": v32["id"], "reason": "治理撤回非推荐版",
	}, "")
	if isErr {
		t.Fatalf("治理撤回失败: %+v", res)
	}
	withdrawn := res["object"].(map[string]any)["version"].(map[string]any)
	if withdrawn["status"] != "withdrawn" {
		t.Fatalf("治理撤回后状态应为 withdrawn: %+v", withdrawn)
	}
	isErr, res = mcpCallTool(t, e.origin, adminToken, "yaji_admin_withdraw_version", map[string]any{
		"workId": work3, "versionId": v31["id"], "reason": "治理撤回推荐版",
	}, "")
	if isErr {
		t.Fatalf("治理撤回推荐版应创建审批: %+v", res)
	}
	if res["object"].(map[string]any)["approvalId"] == nil {
		t.Fatalf("撤回推荐版应返回 approvalId: %+v", res)
	}
	if res["status"] != "pending_approval" {
		t.Fatalf("撤回推荐版状态期望 pending_approval，实际 %v", res["status"])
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

// TestIdempotencyLease 覆盖复审 P1：HTTP 与 MCP 幂等占位写入 processing_at/operation_id；
// 近期占位返回 409/processing，超过 5 分钟可原子回收并安全续办。
func TestIdempotencyLease(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "幂等租约用户")
	ctx := context.Background()

	// ---- HTTP ----
	key := "it-lease-http-0001"
	body := map[string]any{"title": "租约作品", "kind": "site"}
	headers := map[string]string{"Idempotency-Key": key}
	status, first, _ := owner.json(http.MethodPost, "/api/works", body, headers)
	if status != http.StatusCreated {
		t.Fatalf("首次创建失败: %d %+v", status, first)
	}
	firstID := first["id"].(string)
	var opID *string
	var processing *time.Time
	if err := e.store.Pool.QueryRow(ctx, `select operation_id, processing_at from idempotency_keys
		where principal=$1 and route=$2 and key=$3`, "user:"+owner.userID, "POST /api/works", key).Scan(&opID, &processing); err != nil {
		t.Fatalf("读取幂等占位失败: %v", err)
	}
	if opID == nil || *opID == "" {
		t.Fatalf("HTTP 幂等占位应写入 operation_id")
	}
	if processing != nil {
		t.Fatalf("完成后的幂等记录应清空 processing_at")
	}

	ageLease := func(delta string) {
		t.Helper()
		if _, err := e.store.Pool.Exec(ctx, `update idempotency_keys
			set status_code=null, content_type=null, response_body=null, processing_at=now()-($4)::interval
			where principal=$1 and route=$2 and key=$3`,
			"user:"+owner.userID, "POST /api/works", key, delta); err != nil {
			t.Fatal(err)
		}
	}
	ageLease("10 minutes")
	status, second, _ := owner.json(http.MethodPost, "/api/works", body, headers)
	if status != http.StatusCreated {
		t.Fatalf("租约超时后同 key 应可续办，实际 %d %+v", status, second)
	}
	if second["id"] == firstID {
		t.Fatalf("续办应创建新对象，不能返回旧结果")
	}

	// 近期占位 → 409 processing。
	recentKey := "it-lease-http-0002"
	if status, _, _ := owner.json(http.MethodPost, "/api/works", map[string]any{"title": "近期占位", "kind": "site"},
		map[string]string{"Idempotency-Key": recentKey}); status != http.StatusCreated {
		t.Fatalf("创建近期占位失败: %d", status)
	}
	if _, err := e.store.Pool.Exec(ctx, `update idempotency_keys
		set status_code=null, content_type=null, response_body=null, processing_at=now()
		where principal=$1 and route=$2 and key=$3`,
		"user:"+owner.userID, "POST /api/works", recentKey); err != nil {
		t.Fatal(err)
	}
	status, conflictOut, _ := owner.json(http.MethodPost, "/api/works", map[string]any{"title": "近期占位", "kind": "site"},
		map[string]string{"Idempotency-Key": recentKey})
	if status != http.StatusConflict {
		t.Fatalf("近期占位期望 409，实际 %d %+v", status, conflictOut)
	}
	if code, _ := conflictOut["error"].(map[string]any)["code"].(string); code != "processing" {
		t.Fatalf("近期占位错误码期望 processing，实际 %v", code)
	}

	// ---- MCP ----
	token, _, _ := oauthFlowScope(t, owner, "http://127.0.0.1:53682/callback", "yaji:read yaji:publish")
	mcpKey := "it-lease-mcp-0001"
	mcpArgs := map[string]any{"title": "MCP 租约作品", "kind": "site"}
	isErr, res := mcpCallTool(t, e.origin, token, "yaji_create_work", mcpArgs, mcpKey)
	if isErr {
		t.Fatalf("MCP 首次创建失败: %+v", res)
	}
	mcpFirstID, _ := res["objectId"].(string)
	if mcpFirstID == "" {
		t.Fatalf("MCP 首次创建缺少 objectId: %+v", res)
	}
	var mcpOp *string
	var mcpProcessing *time.Time
	if err := e.store.Pool.QueryRow(ctx, `select operation_id, processing_at from idempotency_keys
		where principal=$1 and route=$2 and key=$3`, "user:"+owner.userID, "mcp:yaji_create_work", mcpKey).Scan(&mcpOp, &mcpProcessing); err != nil {
		t.Fatalf("读取 MCP 幂等占位失败: %v", err)
	}
	if mcpOp == nil || *mcpOp == "" {
		t.Fatalf("MCP 幂等占位应写入 operation_id")
	}
	if mcpProcessing != nil {
		t.Fatalf("MCP 完成后的幂等记录应清空 processing_at")
	}
	if _, err := e.store.Pool.Exec(ctx, `update idempotency_keys
		set status_code=null, content_type=null, response_body=null, processing_at=now()-interval '10 minutes'
		where principal=$1 and route=$2 and key=$3`,
		"user:"+owner.userID, "mcp:yaji_create_work", mcpKey); err != nil {
		t.Fatal(err)
	}
	isErr, res = mcpCallTool(t, e.origin, token, "yaji_create_work", mcpArgs, mcpKey)
	if isErr {
		t.Fatalf("MCP 租约超时后应可续办: %+v", res)
	}
	if res["objectId"] == mcpFirstID {
		t.Fatalf("MCP 续办应创建新对象")
	}
	if _, ok := res["idempotentReplayed"]; ok {
		t.Fatalf("续办不是重放，不应标记 idempotentReplayed")
	}

	// MCP 近期占位 → processing 工具错误。
	mcpRecentKey := "it-lease-mcp-0002"
	if isErr, res = mcpCallTool(t, e.origin, token, "yaji_create_work",
		map[string]any{"title": "MCP 近期占位", "kind": "site"}, mcpRecentKey); isErr {
		t.Fatalf("MCP 创建近期占位失败: %+v", res)
	}
	if _, err := e.store.Pool.Exec(ctx, `update idempotency_keys
		set status_code=null, content_type=null, response_body=null, processing_at=now()
		where principal=$1 and route=$2 and key=$3`,
		"user:"+owner.userID, "mcp:yaji_create_work", mcpRecentKey); err != nil {
		t.Fatal(err)
	}
	isErr, res = mcpCallTool(t, e.origin, token, "yaji_create_work",
		map[string]any{"title": "MCP 近期占位", "kind": "site"}, mcpRecentKey)
	if !isErr || res["code"] != "processing" {
		t.Fatalf("MCP 近期占位期望 processing 工具错误，实际 isError=%v %+v", isErr, res)
	}
}

// TestDownloadOriginalFilenameAndContentType 覆盖复审 P2：下载使用上传时保存的
// 原始文件名与 Content-Type；单 HTML 保留 .html，ZIP 保留 .zip。
func TestDownloadOriginalFilenameAndContentType(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "下载头所有者")
	workID := owner.createWork("下载头作品", "site")

	html := htmlDoc("下载头单页")
	v1 := owner.createVersion(workID, "v1.0.0", "index.html", html)
	owner.publish(workID, v1["id"].(string))
	dl1 := owner.mustStatus(http.StatusOK, http.MethodPost,
		"/api/works/"+workID+"/versions/"+v1["id"].(string)+"/download-ticket", nil)
	status, hdr, data := owner.do(http.MethodGet, dl1["url"].(string), nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("单 HTML 下载失败: %d", status)
	}
	if !strings.HasPrefix(hdr.Get("Content-Type"), "text/html") {
		t.Fatalf("单 HTML 下载 Content-Type 期望 text/html，实际 %q", hdr.Get("Content-Type"))
	}
	disp := hdr.Get("Content-Disposition")
	if !strings.Contains(disp, "index.html") || strings.Contains(disp, ".zip") {
		t.Fatalf("单 HTML 下载文件名应保留 .html，实际 %q", disp)
	}
	if !bytes.Equal(data, html) {
		t.Fatalf("单 HTML 下载内容不一致")
	}

	zipData := mustZip(t, map[string][]byte{"index.html": htmlDoc("zip 内页")})
	v2 := owner.createVersion(workID, "v1.1.0", "bundle.zip", zipData)
	owner.publish(workID, v2["id"].(string))
	dl2 := owner.mustStatus(http.StatusOK, http.MethodPost,
		"/api/works/"+workID+"/versions/"+v2["id"].(string)+"/download-ticket", nil)
	status, hdr, data = owner.do(http.MethodGet, dl2["url"].(string), nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("ZIP 下载失败: %d", status)
	}
	if hdr.Get("Content-Type") != "application/zip" {
		t.Fatalf("ZIP 下载 Content-Type 期望 application/zip，实际 %q", hdr.Get("Content-Type"))
	}
	if disp := hdr.Get("Content-Disposition"); !strings.Contains(disp, "bundle.zip") {
		t.Fatalf("ZIP 下载文件名应保留 .zip，实际 %q", disp)
	}
	if !bytes.Equal(data, zipData) {
		t.Fatalf("ZIP 下载内容不一致")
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
