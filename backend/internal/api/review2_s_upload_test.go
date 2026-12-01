package api_test

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"testing"

	"yaji/internal/db"
	"yaji/internal/model"
)

// TestS01SingleUploadLimitAtSession 覆盖 S-01：单文件上限在建会话即拒绝（不再上传后建版 400）。
func TestS01SingleUploadLimitAtSession(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "S-01 上限所有者")
	payload := []byte("size probe")
	// >10MiB 的单文件会话：必须 413 upload_too_large（带 maxBytes），而不是 201。
	status, out, _ := owner.json(http.MethodPost, "/api/transfers/uploads", map[string]any{
		"filename": "big.zip", "size": int64(10<<20) + 1, "sha256": shaPrefixed(payload),
	}, nil)
	if status != http.StatusRequestEntityTooLarge {
		t.Fatalf("单文件 >10MiB 建会话期望 413，实际 %d %+v", status, out)
	}
	if code, _ := out["error"].(map[string]any)["code"].(string); code != "upload_too_large" {
		t.Fatalf("超限错误码期望 upload_too_large，实际 %q %+v", code, out)
	}
	// 10MiB 整：允许创建，但 complete 前不 PUT 字节会保持 pending（不被误判完成）。
	exact := bytes.Repeat([]byte("a"), 10<<20)
	status, out, _ = owner.json(http.MethodPost, "/api/transfers/uploads", map[string]any{
		"filename": "exact.zip", "size": int64(len(exact)), "sha256": shaPrefixed(exact),
	}, nil)
	if status != http.StatusCreated {
		t.Fatalf("单文件 10MiB 整建会话期望 201，实际 %d %+v", status, out)
	}
	uploadID, _ := out["uploadId"].(string)
	if status, body := owner.putRaw(out["url"].(string), exact); status != http.StatusOK {
		t.Fatalf("单文件 10MiB PUT 期望 200，实际 %d %+v", status, body)
	}
	if status, body, _ := owner.json(http.MethodPost, "/api/transfers/uploads/"+uploadID+"/complete",
		map[string]any{"sha256": shaPrefixed(exact), "size": len(exact)}, nil); status != http.StatusOK {
		t.Fatalf("单文件 10MiB complete 期望 200，实际 %d %+v", status, body)
	}

	// multipart：>100MiB 建会话 413；100MiB 整与每片 5–10MiB 校验在建会话完成。
	status, out, _ = owner.json(http.MethodPost, "/api/transfers/uploads", map[string]any{
		"filename": "huge.zip", "size": int64(100<<20) + 1, "sha256": shaPrefixed(payload),
		"mode": "multipart", "partSize": int64(5 << 20),
	}, nil)
	if status != http.StatusRequestEntityTooLarge || out["error"].(map[string]any)["code"] != "upload_too_large" {
		t.Fatalf("multipart >100MiB 期望 413 upload_too_large，实际 %d %+v", status, out)
	}
	status, out, _ = owner.json(http.MethodPost, "/api/transfers/uploads", map[string]any{
		"filename": "max.zip", "size": int64(100 << 20), "sha256": shaPrefixed(payload),
		"mode": "multipart", "partSize": int64(10 << 20),
	}, nil)
	if status != http.StatusCreated {
		t.Fatalf("multipart 100MiB 建会话期望 201，实际 %d %+v", status, out)
	}
	if got, _ := out["partCount"].(float64); int64(got) != 10 {
		t.Fatalf("100MiB/10MiB 分片数期望 10，实际 %+v", out["partCount"])
	}
	// 分片尺寸越界在建会话拒绝。
	for _, badPart := range []int64{4 << 20, 11 << 20} {
		status, out, _ = owner.json(http.MethodPost, "/api/transfers/uploads", map[string]any{
			"filename": "badpart.zip", "size": int64(10 << 20), "sha256": shaPrefixed(payload),
			"mode": "multipart", "partSize": badPart,
		}, nil)
		if status != http.StatusBadRequest {
			t.Fatalf("分片大小 %d 建会话期望 400，实际 %d %+v", badPart, status, out)
		}
	}
}

// mustParts 读取上传的全部分片行（用于验证回滚后 S3 分片对象仍在）。
func mustParts(t *testing.T, e *testEnv, uploadID string) []model.UploadPart {
	t.Helper()
	parts, err := db.All[model.UploadPart](context.Background(), e.store,
		`select * from upload_parts where upload_id=$1 order by part_no`, uploadID)
	if err != nil || len(parts) == 0 {
		t.Fatalf("读取上传分片失败: %v", err)
	}
	return parts
}

// TestS02CompletePartsSurviveIdempotencyRollback 覆盖 S-02：complete 不能在幂等外层事务
// 提交前删除分片；第一次 complete 因幂等结果写失败回滚后，重试必须仍能读到分片并成功。
func TestS02CompletePartsSurviveIdempotencyRollback(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "S-02 分片回滚所有者")
	ctx := context.Background()
	data := bytes.Repeat([]byte("rollback-part-data"), (6<<20)/len("rollback-part-data")+1)[:6<<20]
	partSize := int64(5 << 20)
	status, out, _ := owner.json(http.MethodPost, "/api/transfers/uploads", map[string]any{
		"filename": "pkg.zip", "size": len(data), "sha256": shaPrefixed(data),
		"mode": "multipart", "partSize": partSize,
	}, nil)
	if status != http.StatusCreated {
		t.Fatalf("创建分片会话失败: %d %+v", status, out)
	}
	uploadID, _ := out["uploadId"].(string)
	for i, chunk := range [][]byte{data[:partSize], data[partSize:]} {
		if status, body := owner.putPart(uploadID, i+1, chunk, shaHex(chunk)); status != http.StatusOK {
			t.Fatalf("PUT 分片 %d 失败: %d %+v", i+1, status, body)
		}
	}
	parts := mustParts(t, e, uploadID)
	key := "s02-rollback-complete-1"
	if _, err := e.store.Exec(ctx, `create or replace function yaji_s02_reject_result() returns trigger language plpgsql as $$
		begin
			if new.key like 's02-rollback-%' then raise exception 'injected idempotency result failure'; end if;
			return new;
		end $$`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Exec(ctx, `create trigger yaji_s02_reject_result before insert on idempotency_keys
		for each row execute function yaji_s02_reject_result()`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = e.store.Exec(ctx, `drop trigger if exists yaji_s02_reject_result on idempotency_keys`) })
	status, out, _ = owner.json(http.MethodPost, "/api/transfers/uploads/"+uploadID+"/complete",
		map[string]any{"sha256": shaPrefixed(data), "size": len(data)},
		map[string]string{"Idempotency-Key": key})
	if status != http.StatusInternalServerError {
		t.Fatalf("注入幂等写失败时 complete 期望 500，实际 %d %+v", status, out)
	}
	if _, err := e.store.Exec(ctx, `drop trigger yaji_s02_reject_result on idempotency_keys`); err != nil {
		t.Fatal(err)
	}
	// 事务已回滚：分片对象必须仍在（旧实现此处已删，导致重试 409 upload_incomplete）。
	for _, p := range parts {
		if _, err := e.blob.Get(ctx, p.StorageKey); err != nil {
			t.Fatalf("幂等回滚后分片对象不应被删除: %s: %v", p.StorageKey, err)
		}
	}
	status, out, _ = owner.json(http.MethodPost, "/api/transfers/uploads/"+uploadID+"/complete",
		map[string]any{"sha256": shaPrefixed(data), "size": len(data)},
		map[string]string{"Idempotency-Key": key})
	if status != http.StatusOK {
		t.Fatalf("回滚后同键重试 complete 期望 200，实际 %d %+v", status, out)
	}
	if out["status"] != "uploaded" {
		t.Fatalf("重试后状态期望 uploaded，实际 %+v", out)
	}
	// 提交成功后分片对象才删除。
	for _, p := range parts {
		if _, err := e.blob.Get(ctx, p.StorageKey); err == nil {
			t.Fatalf("complete 提交后分片对象应删除: %s", p.StorageKey)
		}
	}
}

// TestS02ExpiredCleanupAdvancesCursor 覆盖 S-02：过期清理成功后推进游标（删行），
// 真桶造 >2 批（45 条），每次机会式清理最多 20 条且不会反复命中同一批。
func TestS02ExpiredCleanupAdvancesCursor(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "S-02 过期游标所有者")
	ctx := context.Background()
	const total = 45
	for i := 0; i < total; i++ {
		id := fmt.Sprintf("up_s02exp_%02d", i)
		if _, err := e.store.Exec(ctx, `insert into uploads(id,owner_id,filename,expected_size,expected_sha256,status,token_hash,storage_key,expires_at,created_at,mode)
			values($1,$2,'expired.zip',4,'sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','pending',$3,$4,now()-interval '1 hour',now()-interval '2 hours','single')`,
			id, owner.userID, "s02-"+id, "tmp/uploads/"+id+"/package"); err != nil {
			t.Fatalf("插入过期夹具失败: %v", err)
		}
	}
	count := func() int {
		t.Helper()
		var n int
		if err := e.store.QueryRow(ctx, `select count(*) from uploads where id like 'up_s02exp_%'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	trigger := func() {
		t.Helper()
		status, out, _ := owner.json(http.MethodPost, "/api/transfers/uploads", map[string]any{
			"filename": "trigger.txt", "size": 2, "sha256": shaPrefixed([]byte("ok")),
		}, nil)
		if status != http.StatusCreated {
			t.Fatalf("触发清理的建会话失败: %d %+v", status, out)
		}
	}
	if got := count(); got != total {
		t.Fatalf("初始过期行期望 %d，实际 %d", total, got)
	}
	trigger()
	if got := count(); got != total-20 {
		t.Fatalf("第一批清理后剩余期望 %d，实际 %d（游标未推进）", total-20, got)
	}
	trigger()
	if got := count(); got != 5 {
		t.Fatalf("第二批清理后剩余期望 5，实际 %d", got)
	}
	trigger()
	if got := count(); got != 0 {
		t.Fatalf("第三批清理后应清零，实际 %d", got)
	}
}
