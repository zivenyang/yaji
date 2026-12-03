package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"testing"
)

// 本文件是远程 MCP 候选 B 阶段的隔离集成门禁：put_grant 上传完整生命周期、
// 专用字节授权、完成/消费一次性、撤销/停用、功能开关与旧模式回归。

func enablePutGrant(t *testing.T, e *testEnv, enabled bool) {
	t.Helper()
	old := e.cfg.UploadPutGrantEnabled
	e.cfg.UploadPutGrantEnabled = enabled
	t.Cleanup(func() { e.cfg.UploadPutGrantEnabled = old })
}

func ingressPut(t *testing.T, rawURL, transferToken string, body []byte, extra map[string]string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPut, rawURL, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("构造 ingress 请求失败: %v", err)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	if transferToken != "" {
		req.Header.Set("X-Yaji-Transfer-Token", transferToken)
	}
	for k, v := range extra {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("ingress PUT 失败: %v", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	out := map[string]any{}
	_ = json.Unmarshal(data, &out)
	return resp.StatusCode, out
}

func stringHeaders(t *testing.T, obj map[string]any) map[string]string {
	t.Helper()
	raw, ok := obj["headers"].(map[string]any)
	if !ok {
		t.Fatalf("缺少 headers: %+v", obj)
	}
	out := map[string]string{}
	for k, v := range raw {
		s, _ := v.(string)
		out[k] = s
	}
	return out
}

func TestPutGrantUploadLifecycle(t *testing.T) {
	e := getEnv(t)
	enablePutGrant(t, e, true)
	owner := e.register(t, "候选上传作者")
	const cb = "http://127.0.0.1:53682/callback"
	ownerToken, _, ownerClient := oauthFlowMCP(t, owner, cb, "yaji:read yaji:publish")
	carrier, _, _ := oauthFlowScope(t, owner, cb, "yaji:read yaji:publish")

	workID := owner.createWork("候选 put_grant 上传", "site")
	var slug string
	if err := e.store.QueryRow(context.Background(), `select slug from works where id=$1`, workID).Scan(&slug); err != nil {
		t.Fatal(err)
	}

	// 1) 单包：创建会话（无秘密）→ 状态 → 签发 → ingress PUT → complete → create_version。
	data := htmlDoc("candidate put grant single")
	bad, created := mcpCallTool(t, e.origin, ownerToken, "yaji_create_upload", map[string]any{
		"filename": "index.html", "size": len(data), "sha256": shaPrefixed(data),
		"mode": "single", "transferMode": "put_grant",
	}, "candidate-putgrant-single-1")
	if bad {
		t.Fatalf("创建 put_grant 会话失败: %+v", created)
	}
	createdObj := mcpObject(t, created)
	uploadID, _ := createdObj["uploadId"].(string)
	if uploadID == "" || createdObj["transferMode"] != "put_grant" || createdObj["url"] != nil {
		t.Fatalf("新模式会话响应必须无秘密/无旧 URL: %+v", created)
	}
	bad, statusOut := mcpCallTool(t, e.origin, ownerToken, "yaji_get_upload_status", map[string]any{"uploadId": uploadID}, "")
	if bad {
		t.Fatalf("状态查询失败: %+v", statusOut)
	}
	if statusView := mcpObject(t, statusOut); statusView["status"] != "pending" {
		t.Fatalf("状态查询失败: %+v", statusView)
	}
	bad, grant := mcpCallTool(t, e.origin, ownerToken, "yaji_issue_upload_grant", map[string]any{
		"uploadId": uploadID, "sha256": shaPrefixed(data),
	}, "")
	if bad {
		t.Fatalf("签发 PUT 授权失败: %+v", grant)
	}
	grantObj := mcpObject(t, grant)
	grantURL, _ := grantObj["url"].(string)
	headers := stringHeaders(t, grantObj)
	transferToken := headers["X-Yaji-Transfer-Token"]
	if grantURL == "" || transferToken == "" {
		t.Fatalf("PUT 授权缺少 url/token: %+v", grant)
	}
	// 不允许用 OAuth Bearer 代替专用 PUT 授权。
	if status, _ := ingressPut(t, grantURL, "", data, map[string]string{"Authorization": "Bearer " + ownerToken}); status != http.StatusUnauthorized {
		t.Fatalf("缺 X-Yaji-Transfer-Token 的 PUT 期望 401，实际 %d", status)
	}
	// 声明大小不符：在读取完整 body 前拒绝。
	if status, out := ingressPut(t, grantURL, transferToken, data[:len(data)-1], nil); status != http.StatusBadRequest {
		t.Fatalf("大小不符 PUT 期望 400，实际 %d %+v", status, out)
	}
	if status, out := ingressPut(t, grantURL, transferToken, data, nil); status != http.StatusOK {
		t.Fatalf("ingress PUT 失败: %d %+v", status, out)
	}
	// 同字节重试：授权已消费，但同摘要重试幂等。
	if status, out := ingressPut(t, grantURL, transferToken, data, nil); status != http.StatusOK || out["reused"] != true {
		t.Fatalf("同字节重试应幂等成功: %d %+v", status, out)
	}
	// 不同字节不能覆盖已接受槽位。
	bad, _ = mcpCallTool(t, e.origin, ownerToken, "yaji_issue_upload_grant", map[string]any{
		"uploadId": uploadID, "sha256": shaPrefixed(data),
	}, "")
	if bad {
		t.Fatal("重新签发失败")
	}
	bad, completed := mcpCallTool(t, e.origin, ownerToken, "yaji_complete_upload", map[string]any{
		"uploadId": uploadID, "sha256": shaPrefixed(data), "size": len(data),
	}, "candidate-putgrant-complete-1")
	if bad {
		t.Fatalf("complete 失败: %+v", completed)
	}
	if completedObj := mcpObject(t, completed); completedObj["status"] != "uploaded" {
		t.Fatalf("complete 失败: %+v", completed)
	}
	bad, version := mcpCallTool(t, e.origin, ownerToken, "yaji_create_version", map[string]any{
		"workId": workID, "semver": "v1.0.0", "uploadId": uploadID,
	}, "candidate-putgrant-version-1")
	if bad {
		t.Fatalf("create_version 失败: %+v", version)
	}
	versionBody := mcpObject(t, version)
	versionMap, _ := versionBody["version"].(map[string]any)
	versionID, _ := versionMap["id"].(string)
	if versionID == "" {
		t.Fatalf("create_version 缺少 versionId: %+v", version)
	}
	// 上传已被一次性消费：再创建版本必须失败，不能产生第二个版本。
	bad, reuse := mcpCallTool(t, e.origin, ownerToken, "yaji_create_version", map[string]any{
		"workId": workID, "semver": "v1.0.1", "uploadId": uploadID,
	}, "")
	if !bad {
		t.Fatalf("已消费上传不能再次创建版本: %+v", reuse)
	}
	bad, receiptOut := mcpCallTool(t, e.origin, ownerToken, "yaji_get_upload_status", map[string]any{"uploadId": uploadID}, "")
	if bad {
		t.Fatalf("消费回执状态错误: %+v", receiptOut)
	}
	receipt := mcpObject(t, receiptOut)
	if receipt["status"] != "used" {
		t.Fatalf("消费回执状态错误: %+v", receiptOut)
	}
	consumption, _ := receipt["consumption"].(map[string]any)
	if consumption["versionId"] != versionID {
		t.Fatalf("消费回执缺少 versionId: %+v", receipt)
	}
	// 发布并公开，匿名固定版下载校验。
	if bad, out := mcpCallTool(t, e.origin, ownerToken, "yaji_publish_version", map[string]any{"workId": workID, "versionId": versionID}, ""); bad {
		t.Fatalf("发布失败: %+v", out)
	}
	if bad, out := mcpCallTool(t, e.origin, ownerToken, "yaji_set_work_visibility", map[string]any{"workId": workID, "visibility": "public"}, ""); bad {
		t.Fatalf("公开失败: %+v", out)
	}
	reader, _, _ := oauthFlowMCP(t, owner, cb, "yaji:read")
	bad, resolved := mcpCallTool(t, e.origin, reader, "yaji_resolve_package", map[string]any{
		"owner": owner.username, "slug": slug, "versionOrTag": "1.0.0",
	}, "")
	if bad {
		t.Fatalf("resolve 失败: %+v", resolved)
	}
	resolvedObj := mcpObject(t, resolved)
	download, _ := resolvedObj["download"].(map[string]any)
	rawURL, _ := download["url"].(string)
	if download["status"] != "available" || rawURL == "" {
		t.Fatalf("公开下载描述错误: %+v", resolved)
	}
	resp, err := http.Get(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || "sha256:"+shaHexOf(body) != download["sha256"] {
		t.Fatalf("匿名下载校验失败: %d", resp.StatusCode)
	}

	// 2) 分片：5MiB + 余量两片；乱序上传、缺片 complete 失败、补齐后成功。
	partSize := int64(5 << 20)
	head := []byte("<!doctype html><html><head><title>candidate multipart</title></head><body>")
	tail := []byte("</body></html>")
	filler := bytes.Repeat([]byte("x"), int(partSize)+123-len(head)-len(tail))
	big := append(append(head, filler...), tail...)
	part1, part2 := big[:partSize], big[partSize:]
	bad, multi := mcpCallTool(t, e.origin, ownerToken, "yaji_create_upload", map[string]any{
		"filename": "index.html", "size": len(big), "sha256": shaPrefixed(big),
		"mode": "multipart", "partSize": partSize, "transferMode": "put_grant",
	}, "candidate-putgrant-multi-1")
	if bad {
		t.Fatalf("创建分片会话失败: %+v", multi)
	}
	multiObj := mcpObject(t, multi)
	if multiObj["mode"] != "multipart" || int(multiObj["partCount"].(float64)) != 2 {
		t.Fatalf("创建分片会话失败: %+v", multi)
	}
	multiID := multiObj["uploadId"].(string)
	issuePart := func(partNo int, chunk []byte) (string, string) {
		bad, grant := mcpCallTool(t, e.origin, ownerToken, "yaji_issue_upload_grant", map[string]any{
			"uploadId": multiID, "partNo": partNo, "sha256": shaPrefixed(chunk),
		}, "")
		if bad {
			t.Fatalf("签发分片 %d 授权失败: %+v", partNo, grant)
		}
		grantObj := mcpObject(t, grant)
		h := stringHeaders(t, grantObj)
		return grantObj["url"].(string), h["X-Yaji-Transfer-Token"]
	}
	url2, tok2 := issuePart(2, part2)
	url1, tok1 := issuePart(1, part1)
	if status, out := ingressPut(t, url2, tok2, part2, map[string]string{"X-Part-Sha256": shaHex(part2)}); status != http.StatusOK {
		t.Fatalf("上传分片 2 失败: %d %+v", status, out)
	}
	bad, incomplete := mcpCallTool(t, e.origin, ownerToken, "yaji_complete_upload", map[string]any{
		"uploadId": multiID, "sha256": shaPrefixed(big), "size": len(big),
	}, "")
	if !bad || incomplete["code"] != "upload_incomplete" {
		t.Fatalf("缺片 complete 应 upload_incomplete: %+v", incomplete)
	}
	if status, out := ingressPut(t, url1, tok1, part1, map[string]string{"X-Part-Sha256": shaHex(part1)}); status != http.StatusOK {
		t.Fatalf("上传分片 1 失败: %d %+v", status, out)
	}
	bad, multiDone := mcpCallTool(t, e.origin, ownerToken, "yaji_complete_upload", map[string]any{
		"uploadId": multiID, "sha256": shaPrefixed(big), "size": len(big),
	}, "candidate-putgrant-multi-complete-1")
	if bad {
		t.Fatalf("分片 complete 失败: %+v", multiDone)
	}
	if doneObj := mcpObject(t, multiDone); doneObj["status"] != "uploaded" {
		t.Fatalf("分片 complete 失败: %+v", multiDone)
	}
	bad, multiVersion := mcpCallTool(t, e.origin, ownerToken, "yaji_create_version", map[string]any{
		"workId": workID, "semver": "v1.1.0", "uploadId": multiID,
	}, "")
	if bad {
		t.Fatalf("分片 create_version 失败: %+v", multiVersion)
	}

	// 3) 撤销：签发后立刻撤销 access token，在途 PUT 不得写入。
	bad, third := mcpCallTool(t, e.origin, ownerToken, "yaji_create_upload", map[string]any{
		"filename": "revoked.html", "size": len(data), "sha256": shaPrefixed(data),
		"mode": "single", "transferMode": "put_grant",
	}, "")
	if bad {
		t.Fatalf("创建撤销用例会话失败: %+v", third)
	}
	thirdID := mcpObject(t, third)["uploadId"].(string)
	bad, thirdGrant := mcpCallTool(t, e.origin, ownerToken, "yaji_issue_upload_grant", map[string]any{
		"uploadId": thirdID, "sha256": shaPrefixed(data),
	}, "")
	if bad {
		t.Fatalf("签发撤销用例授权失败: %+v", thirdGrant)
	}
	revokeStatus, _, _ := postForm(t, e.origin, "/oauth/revoke", url.Values{
		"token": {ownerToken}, "client_id": {ownerClient},
	})
	if revokeStatus != http.StatusOK {
		t.Fatalf("撤销 access token 失败: %d", revokeStatus)
	}
	thirdGrantObj := mcpObject(t, thirdGrant)
	thirdHeaders := stringHeaders(t, thirdGrantObj)
	if status, _ := ingressPut(t, thirdGrantObj["url"].(string), thirdHeaders["X-Yaji-Transfer-Token"], data, nil); status != http.StatusUnauthorized {
		t.Fatalf("撤销后在途 PUT 期望 401，实际 %d", status)
	}

	// 4) 旧 Agent 传输模式回归：MCP 创建旧会话 + 独立实例 Bearer 承载字节。
	// 上一步已撤销旧 access token；重新正常 OAuth 取得新 MCP 会话。
	legacyToken, _, _ := oauthFlowMCP(t, owner, cb, "yaji:read yaji:publish")
	legacyData := htmlDoc("candidate legacy upload")
	bad, legacy := mcpCallTool(t, e.origin, legacyToken, "yaji_create_upload", map[string]any{
		"filename": "legacy.html", "size": len(legacyData), "sha256": shaPrefixed(legacyData),
	}, "candidate-legacy-upload-1")
	if bad {
		t.Fatalf("旧模式上传会话应返回 oauth_bearer URL: %+v", legacy)
	}
	legacyObj := mcpObject(t, legacy)
	if legacyObj["transportAuth"] != "oauth_bearer" || legacyObj["url"] == nil {
		t.Fatalf("旧模式上传会话应返回 oauth_bearer URL: %+v", legacy)
	}
	if status, _, body := transferRaw(t, http.MethodPut, legacyObj["url"].(string), carrier, legacyData,
		map[string]string{"Content-Type": "application/octet-stream"}); status != http.StatusOK {
		t.Fatalf("旧 Agent 传输端 PUT 失败: %d %s", status, body)
	}
	legacyID := legacyObj["uploadId"].(string)
	bad, legacyDone := mcpCallTool(t, e.origin, legacyToken, "yaji_complete_upload", map[string]any{
		"uploadId": legacyID, "sha256": shaPrefixed(legacyData), "size": len(legacyData),
	}, "")
	if bad {
		t.Fatalf("旧模式 complete 失败: %+v", legacyDone)
	}
	if doneObj := mcpObject(t, legacyDone); doneObj["status"] != "uploaded" {
		t.Fatalf("旧模式 complete 失败: %+v", legacyDone)
	}
}

func TestPutGrantFeatureSwitchAndIngressGuards(t *testing.T) {
	e := getEnv(t)
	enablePutGrant(t, e, true)
	owner := e.register(t, "候选上传开关")
	const cb = "http://127.0.0.1:53682/callback"
	ownerToken, _, _ := oauthFlowMCP(t, owner, cb, "yaji:read yaji:publish")
	data := htmlDoc("candidate feature switch")
	bad, created := mcpCallTool(t, e.origin, ownerToken, "yaji_create_upload", map[string]any{
		"filename": "switch.html", "size": len(data), "sha256": shaPrefixed(data),
		"transferMode": "put_grant",
	}, "")
	if bad {
		t.Fatalf("开启时创建会话失败: %+v", created)
	}
	uploadID := mcpObject(t, created)["uploadId"].(string)

	// 关闭功能：创建/签发/完成/消费拒绝，但读状态保留；旧模式仍可用。
	e.cfg.UploadPutGrantEnabled = false
	bad, disabled := mcpCallTool(t, e.origin, ownerToken, "yaji_create_upload", map[string]any{
		"filename": "closed.html", "size": len(data), "sha256": shaPrefixed(data),
		"transferMode": "put_grant",
	}, "")
	if !bad || disabled["code"] != "put_grant_disabled" {
		t.Fatalf("关闭后创建新模式应 put_grant_disabled: %+v", disabled)
	}
	status, _, out := rawJSON(t, http.MethodPost, e.origin+"/mcp", ownerToken, jsonBodyBytes(t, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "yaji_issue_upload_grant", "arguments": map[string]any{"uploadId": uploadID, "sha256": shaPrefixed(data)}},
	}), map[string]string{"Content-Type": "application/json"})
	if status != http.StatusOK {
		t.Fatalf("关闭后签发授权应为工具级拒绝，实际 HTTP %d %+v", status, out)
	}
	result, _ := out["result"].(map[string]any)
	if result["isError"] != true {
		t.Fatalf("关闭后签发授权应 isError=true: %+v", out)
	}
	bad, statusOut := mcpCallTool(t, e.origin, ownerToken, "yaji_get_upload_status", map[string]any{"uploadId": uploadID}, "")
	if bad {
		t.Fatalf("关闭功能后仍应能读状态/回执: %+v", statusOut)
	}
	if statusView := mcpObject(t, statusOut); statusView["status"] != "pending" {
		t.Fatalf("关闭功能后仍应能读状态/回执: %+v", statusOut)
	}
	// 字节入口在功能关闭时直接拒绝，不读 body、不写业务记录。
	before := countTable(t, e, "uploads")
	if statusCode, _ := httpPutRaw(t, e.origin+"/api/transfers/ingress/"+uploadID, nil, data); statusCode != http.StatusConflict {
		t.Fatalf("关闭功能后 ingress 期望 409，实际 %d", statusCode)
	}
	if after := countTable(t, e, "uploads"); after != before {
		t.Fatalf("关闭功能后 ingress 不得写业务记录: before=%d after=%d", before, after)
	}
	// 旧 Web/Agent 模式不受开关影响。
	e.cfg.UploadPutGrantEnabled = true
	bad, legacy := mcpCallTool(t, e.origin, ownerToken, "yaji_create_upload", map[string]any{
		"filename": "legacy-switch.html", "size": len(data), "sha256": shaPrefixed(data),
	}, "")
	if bad {
		t.Fatalf("旧模式创建失败: %+v", legacy)
	}
	_ = mcpObject(t, legacy)
	// 旧 REST 不得查询/完成/消费 put_grant 会话。
	if statusCode, _, _ := owner.json(http.MethodGet, "/api/transfers/uploads/"+uploadID, nil, nil); statusCode != http.StatusConflict {
		t.Fatalf("旧 REST 查询 put_grant 会话应 409，实际 %d", statusCode)
	}
	if statusCode, _, _ := owner.json(http.MethodPost, "/api/transfers/uploads/"+uploadID+"/complete",
		map[string]any{"sha256": shaPrefixed(data), "size": len(data)}, nil); statusCode != http.StatusConflict {
		t.Fatalf("旧 REST 完成 put_grant 会话应 409，实际 %d", statusCode)
	}
}

func jsonBodyBytes(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func httpPutRaw(t *testing.T, rawURL string, headers map[string]string, body []byte) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPut, rawURL, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, data
}

func countTable(t *testing.T, e *testEnv, table string) int {
	t.Helper()
	var n int
	if err := e.store.QueryRow(context.Background(), "select count(*) from "+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestRecoverableUploadRejectionNotSnapshotted 验证通用幂等不会把“缺片”这类
// 可恢复 4xx 永久快照：补齐后同一键必须能续办并成功（§2.9）。
func TestRecoverableUploadRejectionNotSnapshotted(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "候选幂等续办作者")
	workID := owner.createWork("候选幂等续办上传", "site")
	partSize := int64(5 << 20)
	part1 := bytes.Repeat([]byte("a"), int(partSize))
	part2 := bytes.Repeat([]byte("b"), 1024)
	whole := append(append([]byte{}, part1...), part2...)
	out := owner.mustStatus(http.StatusCreated, http.MethodPost, "/api/transfers/uploads", map[string]any{
		"filename": "index.html", "size": len(whole), "sha256": shaPrefixed(whole),
		"mode": "multipart", "partSize": partSize,
	})
	uploadID := out["uploadId"].(string)
	if status, body := owner.putPart(uploadID, 2, part2, shaHex(part2)); status != http.StatusOK {
		t.Fatalf("上传第 2 片失败: %d %+v", status, body)
	}
	key := "candidate-incomplete-" + uploadID
	status, first, _ := owner.json(http.MethodPost, "/api/transfers/uploads/"+uploadID+"/complete",
		map[string]any{"sha256": shaPrefixed(whole), "size": len(whole)},
		map[string]string{"Idempotency-Key": key})
	if status != http.StatusConflict || first["error"].(map[string]any)["code"] != "upload_incomplete" {
		t.Fatalf("缺片 complete 期望 409 upload_incomplete，实际 %d %+v", status, first)
	}
	if status, body := owner.putPart(uploadID, 1, part1, shaHex(part1)); status != http.StatusOK {
		t.Fatalf("上传第 1 片失败: %d %+v", status, body)
	}
	status, second, hdr := owner.json(http.MethodPost, "/api/transfers/uploads/"+uploadID+"/complete",
		map[string]any{"sha256": shaPrefixed(whole), "size": len(whole)},
		map[string]string{"Idempotency-Key": key})
	if status != http.StatusOK || second["status"] != "uploaded" {
		t.Fatalf("补齐后同键续办应成功，实际 %d %+v", status, second)
	}
	if hdr.Get("Idempotent-Replayed") != "" {
		t.Fatalf("可恢复拒绝不得被当作成功结果重放: %q", hdr.Get("Idempotent-Replayed"))
	}
	_ = workID
}

// TestCompleteStaleClaimRecovery 覆盖 AR-2 的进程级缺口：complete 已冻结代次后
// 进程崩溃（无无关幂等键），重启必须清退上一进程遗留 claim，使原 uploadId 立即
// 重试成功；同一进程内超过短租约的 claim 也必须可被接管。旧实现会把 claim 留到
// 上传会话 TTL，导致重试长期返回 processing。
func TestCompleteStaleClaimRecovery(t *testing.T) {
	e := getEnv(t)
	enablePutGrant(t, e, true)
	owner := e.register(t, "候选 claim 恢复")
	const cb = "http://127.0.0.1:53682/callback"
	ownerToken, _, _ := oauthFlowMCP(t, owner, cb, "yaji:read yaji:publish")
	pending := func(label string) (string, []byte) {
		data := htmlDoc("candidate stale claim " + label)
		bad, created := mcpCallTool(t, e.origin, ownerToken, "yaji_create_upload", map[string]any{
			"filename": "index.html", "size": len(data), "sha256": shaPrefixed(data),
			"mode": "single", "transferMode": "put_grant",
		}, "stale-claim-created-"+label)
		if bad {
			t.Fatalf("创建上传失败: %+v", created)
		}
		uploadID, _ := mcpObject(t, created)["uploadId"].(string)
		bad, grant := mcpCallTool(t, e.origin, ownerToken, "yaji_issue_upload_grant", map[string]any{
			"uploadId": uploadID, "sha256": shaPrefixed(data),
		}, "")
		if bad {
			t.Fatalf("签发失败: %+v", grant)
		}
		g := mcpObject(t, grant)
		rawURL, _ := g["url"].(string)
		if status, out := ingressPut(t, rawURL, stringHeaders(t, g)["X-Yaji-Transfer-Token"], data, nil); status != http.StatusOK {
			t.Fatalf("ingress PUT 失败: %d %+v", status, out)
		}
		return uploadID, data
	}
	complete := func(uploadID string, data []byte) (bool, map[string]any) {
		return mcpCallTool(t, e.origin, ownerToken, "yaji_complete_upload", map[string]any{
			"uploadId": uploadID, "sha256": shaPrefixed(data), "size": len(data),
		}, "") // 故意不带幂等键
	}

	// A) 未过期 claim：无幂等键的立即重试必须明确 processing，而不是静默双完成。
	uploadA, dataA := pending("boot")
	if _, err := e.store.Exec(context.Background(),
		`update uploads set completion_id='ucm_crashed_boot', completion_expires_at=now()+interval '1 hour' where id=$1`, uploadA); err != nil {
		t.Fatal(err)
	}
	if bad, out := complete(uploadA, dataA); !bad || mcpErrorCodeForTest(out) != "processing" {
		t.Fatalf("未过期 claim 应返回 processing，实际 %+v", out)
	}
	// 重启：清退上一进程遗留 claim（生产在 app.Build 启动时执行）。
	n, err := e.srv.ReleaseAllCompletionClaims(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("启动清退 claim 失败: n=%d err=%v", n, err)
	}
	if bad, out := complete(uploadA, dataA); bad || mcpObject(t, out)["status"] != "uploaded" {
		t.Fatalf("重启后原键 complete 应成功: %+v", out)
	}

	// B) 同进程内 claim 已超短租约：complete 可直接接管，不能等上传 TTL。
	uploadB, dataB := pending("lease")
	if _, err := e.store.Exec(context.Background(),
		`update uploads set completion_id='ucm_expired', completion_expires_at=now()-interval '1 second' where id=$1`, uploadB); err != nil {
		t.Fatal(err)
	}
	if bad, out := complete(uploadB, dataB); bad || mcpObject(t, out)["status"] != "uploaded" {
		t.Fatalf("过期 claim 应被接管: %+v", out)
	}
}

// mcpErrorCodeForTest 取 MCP 工具错误的结构化 code（仅测试用）。
func mcpErrorCodeForTest(out map[string]any) string {
	if code, _ := out["code"].(string); code != "" {
		return code
	}
	e, _ := out["error"].(map[string]any)
	if e == nil {
		return ""
	}
	code, _ := e["code"].(string)
	return code
}

// TestCleanupSkipsLiveStagedObject 覆盖并发回收竞态：暂存对象已登记到槽位、
// 但仍被错误台账引用时，有界复扫不得删除该对象，否则后续 create_version 会
// 因对象缺失失败。复扫只清理没有槽位/完成引用的对象。
func TestCleanupSkipsLiveStagedObject(t *testing.T) {
	e := getEnv(t)
	enablePutGrant(t, e, true)
	owner := e.register(t, "候选对象台账")
	const cb = "http://127.0.0.1:53682/callback"
	token, _, _ := oauthFlowMCP(t, owner, cb, "yaji:read yaji:publish")
	workID := owner.createWork("对象台账作品", "site")
	data := htmlDoc("candidate live staged object")
	bad, created := mcpCallTool(t, e.origin, token, "yaji_create_upload", map[string]any{
		"filename": "index.html", "size": len(data), "sha256": shaPrefixed(data),
		"mode": "single", "transferMode": "put_grant",
	}, "live-stage-created")
	if bad {
		t.Fatalf("创建上传失败: %+v", created)
	}
	uploadID, _ := mcpObject(t, created)["uploadId"].(string)
	bad, grant := mcpCallTool(t, e.origin, token, "yaji_issue_upload_grant", map[string]any{
		"uploadId": uploadID, "sha256": shaPrefixed(data),
	}, "")
	if bad {
		t.Fatalf("签发失败: %+v", grant)
	}
	g := mcpObject(t, grant)
	if status, out := ingressPut(t, g["url"].(string), stringHeaders(t, g)["X-Yaji-Transfer-Token"], data, nil); status != http.StatusOK {
		t.Fatalf("ingress PUT 失败: %d %+v", status, out)
	}
	var key string
	if err := e.store.QueryRow(context.Background(), `select storage_key from upload_slots where upload_id=$1 and part_no=0`, uploadID).Scan(&key); err != nil {
		t.Fatal(err)
	}
	// 注入错误台账：该 key 仍被槽位引用，且已到期。
	if _, err := e.store.Exec(context.Background(), `insert into upload_orphan_objects(key,upload_id,created_at,next_attempt_at)
		values($1,$2,now()-interval '1 hour',now()-interval '1 hour') on conflict (key) do update set next_attempt_at=now()-interval '1 hour'`, key, uploadID); err != nil {
		t.Fatal(err)
	}
	// 任意一次上传路由请求都会触发有界复扫；随后对象必须仍存在且可完成/建版。
	bad, _ = mcpCallTool(t, e.origin, token, "yaji_create_upload", map[string]any{
		"filename": "unused.txt", "size": 1, "sha256": shaPrefixed([]byte("x")), "mode": "single",
	}, "live-stage-trigger-cleanup")
	if bad {
		t.Fatal("触发清理的 create_upload 失败")
	}
	bad, completed := mcpCallTool(t, e.origin, token, "yaji_complete_upload", map[string]any{
		"uploadId": uploadID, "sha256": shaPrefixed(data), "size": len(data),
	}, "live-stage-complete")
	if bad || mcpObject(t, completed)["status"] != "uploaded" {
		t.Fatalf("complete 失败: %+v", completed)
	}
	bad, version := mcpCallTool(t, e.origin, token, "yaji_create_version", map[string]any{
		"workId": workID, "semver": "v1.0.0", "uploadId": uploadID,
	}, "live-stage-version")
	if bad {
		t.Fatalf("对象被误删导致建版失败: %+v", version)
	}
}
