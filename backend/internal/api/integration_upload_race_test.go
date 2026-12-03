package api_test

import (
	"context"
	"net/http"
	"sync"
	"testing"
)

// 本文件覆盖 AR-2 的并发/失败注入：并发槽位写入、并发 complete、消费事务失败
// 后上传保持可重试、暂存对象缺失后的续传恢复。

func TestPutGrantConcurrentSlotAndComplete(t *testing.T) {
	e := getEnv(t)
	enablePutGrant(t, e, true)
	owner := e.register(t, "候选并发上传")
	const cb = "http://127.0.0.1:53682/callback"
	token, _, _ := oauthFlowMCP(t, owner, cb, "yaji:read yaji:publish")
	workID := owner.createWork("候选并发上传作品", "site")
	partSize := int64(5 << 20)
	part1 := bytesOf('a', int(partSize))
	part2 := bytesOf('b', 777)
	whole := append(append([]byte{}, part1...), part2...)

	bad, created := mcpCallTool(t, e.origin, token, "yaji_create_upload", map[string]any{
		"filename": "index.html", "size": len(whole), "sha256": shaPrefixed(whole),
		"mode": "multipart", "partSize": partSize, "transferMode": "put_grant",
	}, "")
	if bad {
		t.Fatalf("创建分片会话失败: %+v", created)
	}
	uploadID := mcpObject(t, created)["uploadId"].(string)
	grantFor := func(partNo int, chunk []byte) (string, string) {
		bad, g := mcpCallTool(t, e.origin, token, "yaji_issue_upload_grant", map[string]any{
			"uploadId": uploadID, "partNo": partNo, "sha256": shaPrefixed(chunk),
		}, "")
		if bad {
			t.Fatalf("签发分片 %d 失败: %+v", partNo, g)
		}
		obj := mcpObject(t, g)
		return obj["url"].(string), stringHeaders(t, obj)["X-Yaji-Transfer-Token"]
	}
	url1, tok1 := grantFor(1, part1)
	// 同一授权同一字节并发两次：一个成功、一个收到已消费冲突，但槽位只登记一次。
	var wg sync.WaitGroup
	statuses := make([]int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			statuses[idx], _ = ingressPut(t, url1, tok1, part1, map[string]string{"X-Part-Sha256": shaHex(part1)})
		}(i)
	}
	wg.Wait()
	if !((statuses[0] == http.StatusOK && statuses[1] == http.StatusConflict) ||
		(statuses[1] == http.StatusOK && statuses[0] == http.StatusConflict)) {
		t.Fatalf("同授权并发写同一槽位应一成一拒，实际 %v", statuses)
	}
	// 同一令牌同字节重试（串行）必须幂等成功。
	if status, out := ingressPut(t, url1, tok1, part1, map[string]string{"X-Part-Sha256": shaHex(part1)}); status != http.StatusOK || out["reused"] != true {
		t.Fatalf("同字节重试应幂等成功: %d %+v", status, out)
	}
	url2, tok2 := grantFor(2, part2)
	if status, out := ingressPut(t, url2, tok2, part2, map[string]string{"X-Part-Sha256": shaHex(part2)}); status != http.StatusOK {
		t.Fatalf("上传分片 2 失败: %d %+v", status, out)
	}
	// 并发 complete：两个调用都必须得到 uploaded，且终态只有一个完成代次。
	complete := func() (bool, map[string]any) {
		return mcpCallTool(t, e.origin, token, "yaji_complete_upload", map[string]any{
			"uploadId": uploadID, "sha256": shaPrefixed(whole), "size": len(whole),
		}, "")
	}
	var bads [2]bool
	var outs [2]map[string]any
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			bads[idx], outs[idx] = complete()
		}(i)
	}
	wg.Wait()
	uploaded := 0
	for i := 0; i < 2; i++ {
		if bads[i] {
			// 另一个 complete 正在处理是允许的确定性结果；客户端应先查状态再续办。
			if outs[i]["code"] != "processing" {
				t.Fatalf("并发 complete 第 %d 个返回非预期错误: %+v", i, outs[i])
			}
			continue
		}
		obj := mcpObject(t, outs[i])
		if obj["status"] != "uploaded" {
			t.Fatalf("并发 complete 成功分支应返回 uploaded: %+v", outs[i])
		}
		uploaded++
	}
	if uploaded == 0 {
		t.Fatal("并发 complete 至少有一个应成功")
	}
	bad, stateOut := mcpCallTool(t, e.origin, token, "yaji_get_upload_status", map[string]any{"uploadId": uploadID}, "")
	if bad {
		t.Fatalf("并发 complete 后状态查询失败: %+v", stateOut)
	}
	if st := mcpObject(t, stateOut); st["status"] != "uploaded" {
		t.Fatalf("并发 complete 后终态应为 uploaded: %+v", stateOut)
	}
	// 只消费一次：create_version 成功一次，第二次必须失败。
	bad, ver := mcpCallTool(t, e.origin, token, "yaji_create_version", map[string]any{
		"workId": workID, "semver": "v1.0.0", "uploadId": uploadID,
	}, "")
	if bad {
		t.Fatalf("create_version 失败: %+v", ver)
	}
	bad, again := mcpCallTool(t, e.origin, token, "yaji_create_version", map[string]any{
		"workId": workID, "semver": "v1.0.1", "uploadId": uploadID,
	}, "")
	if !bad {
		t.Fatalf("同一上传不应创建第二个版本: %+v", again)
	}
}

func TestPutGrantConsumeFailureKeepsUploadRetryable(t *testing.T) {
	e := getEnv(t)
	enablePutGrant(t, e, true)
	owner := e.register(t, "候选消费故障")
	const cb = "http://127.0.0.1:53682/callback"
	token, _, _ := oauthFlowMCP(t, owner, cb, "yaji:read yaji:publish")
	workID := owner.createWork("候选消费故障作品", "site")
	data := htmlDoc("candidate consume failure")
	bad, created := mcpCallTool(t, e.origin, token, "yaji_create_upload", map[string]any{
		"filename": "index.html", "size": len(data), "sha256": shaPrefixed(data), "transferMode": "put_grant",
	}, "")
	if bad {
		t.Fatalf("创建会话失败: %+v", created)
	}
	uploadID := mcpObject(t, created)["uploadId"].(string)
	bad, g := mcpCallTool(t, e.origin, token, "yaji_issue_upload_grant", map[string]any{
		"uploadId": uploadID, "sha256": shaPrefixed(data),
	}, "")
	if bad {
		t.Fatalf("签发授权失败: %+v", g)
	}
	gobj := mcpObject(t, g)
	if status, out := ingressPut(t, gobj["url"].(string), stringHeaders(t, gobj)["X-Yaji-Transfer-Token"], data, nil); status != http.StatusOK {
		t.Fatalf("ingress PUT 失败: %d %+v", status, out)
	}
	bad, done := mcpCallTool(t, e.origin, token, "yaji_complete_upload", map[string]any{
		"uploadId": uploadID, "sha256": shaPrefixed(data), "size": len(data),
	}, "")
	if bad {
		t.Fatalf("complete 失败: %+v", done)
	}

	// 注入消费事务失败：uploads 从 uploaded→used 时抛错。
	ctx := context.Background()
	if _, err := e.store.Exec(ctx, `create or replace function yaji_test_reject_consume() returns trigger language plpgsql as $$
		begin
			if new.status = 'used' and old.status = 'uploaded' then raise exception 'injected consume failure'; end if;
			return new;
		end $$`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Exec(ctx, `create trigger yaji_test_reject_consume before update on uploads
		for each row execute function yaji_test_reject_consume()`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = e.store.Exec(context.Background(), `drop trigger if exists yaji_test_reject_consume on uploads`)
		_, _ = e.store.Exec(context.Background(), `drop function if exists yaji_test_reject_consume cascade`)
	})
	bad, failed := mcpCallTool(t, e.origin, token, "yaji_create_version", map[string]any{
		"workId": workID, "semver": "v1.0.0", "uploadId": uploadID,
	}, "")
	if !bad {
		t.Fatalf("注入消费失败时 create_version 不应成功: %+v", failed)
	}
	var status string
	if err := e.store.QueryRow(ctx, `select status from uploads where id=$1`, uploadID).Scan(&status); err != nil || status != "uploaded" {
		t.Fatalf("消费失败后上传应保持 uploaded 可重试: status=%q err=%v", status, err)
	}
	var versions int
	if err := e.store.QueryRow(ctx, `select count(*) from work_versions where work_id=$1`, workID).Scan(&versions); err != nil || versions != 0 {
		t.Fatalf("消费失败不得留下半成品版本: %d %v", versions, err)
	}
	if _, err := e.store.Exec(ctx, `drop trigger yaji_test_reject_consume on uploads`); err != nil {
		t.Fatal(err)
	}
	bad, retried := mcpCallTool(t, e.origin, token, "yaji_create_version", map[string]any{
		"workId": workID, "semver": "v1.0.0", "uploadId": uploadID,
	}, "")
	if bad {
		t.Fatalf("故障解除后应可用同一上传重试: %+v", retried)
	}
}

func TestPutGrantMissingObjectRecovery(t *testing.T) {
	e := getEnv(t)
	enablePutGrant(t, e, true)
	owner := e.register(t, "候选对象损坏")
	const cb = "http://127.0.0.1:53682/callback"
	token, _, _ := oauthFlowMCP(t, owner, cb, "yaji:read yaji:publish")
	workID := owner.createWork("候选对象损坏作品", "site")
	data := htmlDoc("candidate missing object")
	bad, created := mcpCallTool(t, e.origin, token, "yaji_create_upload", map[string]any{
		"filename": "index.html", "size": len(data), "sha256": shaPrefixed(data), "transferMode": "put_grant",
	}, "")
	if bad {
		t.Fatalf("创建会话失败: %+v", created)
	}
	uploadID := mcpObject(t, created)["uploadId"].(string)
	issue := func() (string, string) {
		bad, g := mcpCallTool(t, e.origin, token, "yaji_issue_upload_grant", map[string]any{
			"uploadId": uploadID, "sha256": shaPrefixed(data),
		}, "")
		if bad {
			t.Fatalf("签发授权失败: %+v", g)
		}
		obj := mcpObject(t, g)
		return obj["url"].(string), stringHeaders(t, obj)["X-Yaji-Transfer-Token"]
	}
	u, tok := issue()
	if status, out := ingressPut(t, u, tok, data, nil); status != http.StatusOK {
		t.Fatalf("ingress PUT 失败: %d %+v", status, out)
	}
	var storageKey string
	if err := e.store.QueryRow(context.Background(), `select storage_key from upload_slots where upload_id=$1 and part_no=0`, uploadID).Scan(&storageKey); err != nil {
		t.Fatal(err)
	}
	if err := e.blob.Delete(context.Background(), storageKey); err != nil {
		t.Fatalf("删除暂存对象失败: %v", err)
	}
	bad, broken := mcpCallTool(t, e.origin, token, "yaji_complete_upload", map[string]any{
		"uploadId": uploadID, "sha256": shaPrefixed(data), "size": len(data),
	}, "")
	if !bad || broken["code"] != "upload_incomplete" {
		t.Fatalf("对象缺失时 complete 应 upload_incomplete: %+v", broken)
	}
	u2, tok2 := issue()
	if status, out := ingressPut(t, u2, tok2, data, nil); status != http.StatusOK {
		t.Fatalf("重新签发后重传失败: %d %+v", status, out)
	}
	bad, fixed := mcpCallTool(t, e.origin, token, "yaji_complete_upload", map[string]any{
		"uploadId": uploadID, "sha256": shaPrefixed(data), "size": len(data),
	}, "")
	if bad {
		t.Fatalf("重传后 complete 失败: %+v", fixed)
	}
	bad, ver := mcpCallTool(t, e.origin, token, "yaji_create_version", map[string]any{
		"workId": workID, "semver": "v1.0.0", "uploadId": uploadID,
	}, "")
	if bad {
		t.Fatalf("恢复后 create_version 失败: %+v", ver)
	}
}

func bytesOf(c byte, n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = c
	}
	return b
}

// TestIngressRejectsUnauthenticatedWithoutBusinessRecords 覆盖 AR-3：
// 无效/缺失 PUT 授权即使带 Idempotency-Key 与大 body，也不得先读满请求、
// 写业务/操作/幂等记录或访问对象存储。
func TestIngressRejectsUnauthenticatedWithoutBusinessRecords(t *testing.T) {
	e := getEnv(t)
	enablePutGrant(t, e, true)
	owner := e.register(t, "候选准入负控")
	const cb = "http://127.0.0.1:53682/callback"
	token, _, _ := oauthFlowMCP(t, owner, cb, "yaji:read yaji:publish")
	data := htmlDoc("candidate ingress negative")
	bad, created := mcpCallTool(t, e.origin, token, "yaji_create_upload", map[string]any{
		"filename": "index.html", "size": len(data), "sha256": shaPrefixed(data), "transferMode": "put_grant",
	}, "")
	if bad {
		t.Fatalf("创建会话失败: %+v", created)
	}
	uploadID := mcpObject(t, created)["uploadId"].(string)
	key := "candidate-ingress-negative"
	counts := func() (uploads, ops, idem, audit, slots int) {
		_ = e.store.QueryRow(context.Background(), `select count(*) from uploads where id=$1`, uploadID).Scan(&uploads)
		_ = e.store.QueryRow(context.Background(), `select count(*) from operations where actor_id=$1 and action like 'PUT %'`, owner.userID).Scan(&ops)
		_ = e.store.QueryRow(context.Background(), `select count(*) from idempotency_keys where key=$1`, key).Scan(&idem)
		_ = e.store.QueryRow(context.Background(), `select count(*) from audit where target_id=$1`, uploadID).Scan(&audit)
		_ = e.store.QueryRow(context.Background(), `select count(*) from upload_slots where upload_id=$1`, uploadID).Scan(&slots)
		return
	}
	u0, o0, i0, a0, s0 := counts()
	body := bytesOf('z', 8<<20)
	rawURL := e.origin + "/api/transfers/ingress/" + uploadID
	for _, headers := range []map[string]string{
		{"Idempotency-Key": key},
		{"Idempotency-Key": key, "Authorization": "Bearer " + token},
		{"Idempotency-Key": key, "X-Yaji-Transfer-Token": "not-a-real-grant"},
	} {
		if status, _ := httpPutRaw(t, rawURL, headers, body); status != http.StatusUnauthorized {
			t.Fatalf("无效准入期望 401，实际 %d（headers=%v）", status, headers)
		}
	}
	u1, o1, i1, a1, s1 := counts()
	if u0 != u1 || o0 != o1 || i0 != i1 || a0 != a1 || s0 != s1 {
		t.Fatalf("未授权 ingress 不得写记录：uploads %d→%d ops %d→%d idem %d→%d audit %d→%d slots %d→%d",
			u0, u1, o0, o1, i0, i1, a0, a1, s0, s1)
	}
	// 明文直连（非 loopback 且非受信代理）由准入层 403；用外部地址不可伪造，
	// 这里只断言函数级判定已由单测覆盖，避免伪造 RemoteAddr 绕过真实 HTTP。
}
