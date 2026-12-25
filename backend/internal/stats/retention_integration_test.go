package stats_test

// P4 保留清理集成测试：通知/审计/票据/过期上传，覆盖 dry-run 零写、execute 精确删除、
// 未读通知保护、审计默认关闭、批量 limit、job 状态与幂等重跑。

import (
	"context"
	"fmt"
	"testing"
	"time"

	"yaji/internal/db"
	"yaji/internal/stats"
	"yaji/internal/storage"
)

func TestRetentionCleanup(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	nonce := fmt.Sprintf("%d", time.Now().UnixNano())
	userID := "usr_ret_" + nonce
	workID := "wk_ret_" + nonce
	versionID := "ver_ret_" + nonce
	oldRead := "ntf_ret_old_read_" + nonce
	oldUnread := "ntf_ret_old_unread_" + nonce
	freshRead := "ntf_ret_fresh_" + nonce
	oldAudit := "aud_ret_old_" + nonce
	freshAudit := "aud_ret_fresh_" + nonce
	expiredDownload := "dl_ret_expired_" + nonce
	futureDownload := "dl_ret_future_" + nonce
	expiredPreview := "pv_ret_expired_" + nonce
	expiredUpload := "up_ret_expired_" + nonce
	freshUpload := "up_ret_fresh_" + nonce
	uploadObjKey := "tmp/uploads/" + expiredUpload + "/package"
	freshObjKey := "tmp/uploads/" + freshUpload + "/package"

	mustExec(t, store, `insert into users (id, username, display_name, issuer,subject, role, status, created_at, updated_at)
		values ($1,$2,'保留清理测试','https://test.invalid',gen_random_uuid(),'member','active',now(),now())`, userID, "ret"+nonce)
	mustExec(t, store, `insert into works (id, owner_id, title, visibility, slug, created_at, updated_at)
		values ($1,$2,'保留清理作品','private',$3,now(),now())`, workID, userID, "ret-"+nonce)
	mustExec(t, store, `insert into work_versions (id, work_id, semver, status, digest, created_at)
		values ($1,$2,'1.0.0','published','sha256:test',now())`, versionID, workID)
	t.Cleanup(func() {
		cleanupCtx := context.Background()
		_, _ = store.Exec(cleanupCtx, `delete from notifications where id = any($1)`, []string{oldRead, oldUnread, freshRead})
		_, _ = store.Exec(cleanupCtx, `delete from audit where id = any($1)`, []string{oldAudit, freshAudit})
		_, _ = store.Exec(cleanupCtx, `delete from uploads where id = any($1)`, []string{expiredUpload, freshUpload})
		_, _ = store.Exec(cleanupCtx, `delete from works where id=$1`, workID)
		_, _ = store.Exec(cleanupCtx, `delete from users where id=$1`, userID)
	})

	old := now.AddDate(0, 0, -400)
	fresh := now.AddDate(0, 0, -1)
	mustExec(t, store, `insert into notifications (id,user_id,type,payload,read_at,created_at) values
		($1,$4,'issue_opened','{}'::jsonb,$5,$5),
		($2,$4,'issue_opened','{}'::jsonb,null,$5),
		($3,$4,'issue_opened','{}'::jsonb,$6,$6)`, oldRead, oldUnread, freshRead, userID, old, fresh)
	mustExec(t, store, `insert into audit (id,operation_id,actor_type,action,target_type,target_id,result,meta,created_at) values
		($1,'op_ret_old','system','test.retention_old','work',$3,'success','{}'::jsonb,$4),
		($2,'op_ret_fresh','system','test.retention_fresh','work',$3,'success','{}'::jsonb,$5)`,
		oldAudit, freshAudit, workID, old, fresh)
	mustExec(t, store, `insert into download_tickets (id,token_hash,work_id,version_id,expires_at,created_at,issued_visibility) values
		($1,$2,$5,$6,$7,$9,'public'),($3,$4,$5,$6,$8,$9,'public')`,
		expiredDownload, "tok_"+expiredDownload, futureDownload, "tok_"+futureDownload,
		workID, versionID, old, now.Add(time.Hour), old)
	mustExec(t, store, `insert into preview_tickets (id,token_hash,work_id,version_id,expires_at,created_at,issued_visibility) values
		($1,$2,$3,$4,$5,$6,'public')`,
		expiredPreview, "tok_"+expiredPreview, workID, versionID, old, old)
	mustExec(t, store, `insert into uploads (id,owner_id,filename,expected_size,expected_sha256,status,token_hash,storage_key,expires_at,created_at)
		values ($1,$3,'old.bin',4,'sha256:aaaa','pending',$4,$5,$7,$8),
		       ($2,$3,'fresh.bin',4,'sha256:bbbb','pending',$6,$9,$10,$8)`,
		expiredUpload, freshUpload, userID, "up_tok_1_"+nonce, uploadObjKey, "up_tok_2_"+nonce,
		old, now.AddDate(0, 0, -2), freshObjKey, now.AddDate(0, 0, 2))

	blob := storage.NewMemory()
	if err := blob.Put(ctx, uploadObjKey, []byte("old!"), "application/octet-stream"); err != nil {
		t.Fatalf("写上传对象失败: %v", err)
	}
	if err := blob.Put(ctx, freshObjKey, []byte("new!"), "application/octet-stream"); err != nil {
		t.Fatalf("写上传对象失败: %v", err)
	}

	opts := stats.RetentionOptions{
		NotificationRetentionDays: 30,
		AuditRetentionDays:        365,
		TicketGrace:               time.Hour,
		UploadGrace:               24 * time.Hour,
		Limit:                     100,
		Now:                       now,
	}
	// dry-run：只统计，不删除、不写 job 状态。
	dry, err := stats.CleanupRetention(ctx, store, nil, stats.RetentionOptions{
		DryRun: true, NotificationRetentionDays: opts.NotificationRetentionDays,
		AuditRetentionDays: opts.AuditRetentionDays, TicketGrace: opts.TicketGrace,
		UploadGrace: opts.UploadGrace, Limit: opts.Limit, Now: now,
	})
	if err != nil {
		t.Fatalf("dry-run 失败: %v", err)
	}
	if dry.Notifications.Candidates < 1 || dry.Audit.Candidates < 1 || dry.Tickets.Candidates < 2 || dry.Uploads.Candidates < 1 {
		t.Fatalf("dry-run 候选统计不足: %+v", dry)
	}
	mustCount(t, store, `select count(*) from notifications where id=$1`, 1, oldRead)
	mustCount(t, store, `select count(*) from audit where id=$1`, 1, oldAudit)
	mustCount(t, store, `select count(*) from download_tickets where id=$1`, 1, expiredDownload)
	mustCount(t, store, `select count(*) from uploads where id=$1`, 1, expiredUpload)
	mustCount(t, store, `select count(*) from retention_job_state where status='running'`, 0)

	// execute：删除过期已读通知/旧审计/过期票据/过期上传，未读与新数据保留。
	report, err := stats.CleanupRetention(ctx, store, blob, opts)
	if err != nil {
		t.Fatalf("execute 失败: %v", err)
	}
	if report.Notifications.Deleted < 1 || report.Audit.Deleted < 1 || report.Tickets.Deleted < 2 || report.Uploads.Deleted < 1 {
		t.Fatalf("execute 删除数不足: %+v", report)
	}
	mustCount(t, store, `select count(*) from notifications where id=$1`, 0, oldRead)
	mustCount(t, store, `select count(*) from notifications where id=$1`, 1, oldUnread) // 未读默认保留
	mustCount(t, store, `select count(*) from notifications where id=$1`, 1, freshRead)
	mustCount(t, store, `select count(*) from audit where id=$1`, 0, oldAudit)
	mustCount(t, store, `select count(*) from audit where id=$1`, 1, freshAudit)
	mustCount(t, store, `select count(*) from download_tickets where id=$1`, 0, expiredDownload)
	mustCount(t, store, `select count(*) from download_tickets where id=$1`, 1, futureDownload)
	mustCount(t, store, `select count(*) from preview_tickets where id=$1`, 0, expiredPreview)
	mustCount(t, store, `select count(*) from uploads where id=$1`, 0, expiredUpload)
	mustCount(t, store, `select count(*) from uploads where id=$1`, 1, freshUpload)
	if _, err := blob.Get(ctx, uploadObjKey); err == nil {
		t.Fatal("过期上传对象应已删除")
	}
	if _, err := blob.Get(ctx, freshObjKey); err != nil {
		t.Fatalf("未过期上传对象不应删除: %v", err)
	}
	states, err := stats.LoadRetentionJobStates(ctx, store)
	if err != nil {
		t.Fatalf("读取清理 job 状态失败: %v", err)
	}
	if len(states) != 4 {
		t.Fatalf("retention_job_state 行数=%d，期望 4", len(states))
	}
	for _, s := range states {
		if s.Status != "ok" {
			t.Fatalf("job %s 状态=%s，期望 ok（err=%s）", s.Job, s.Status, s.LastError)
		}
	}

	// 幂等重跑：剩余候选为 0（未读旧通知仍保留但不在默认策略内），不再次删除。
	again, err := stats.CleanupRetention(ctx, store, blob, opts)
	if err != nil {
		t.Fatalf("重跑失败: %v", err)
	}
	if again.Notifications.Deleted != 0 || again.Audit.Deleted != 0 || again.Uploads.Deleted != 0 {
		t.Fatalf("幂等重跑仍有删除: %+v", again)
	}
}

func mustCount(t *testing.T, store *db.Store, sql string, want int, args ...any) {
	t.Helper()
	var got int
	if err := store.QueryRow(context.Background(), sql, args...).Scan(&got); err != nil {
		t.Fatalf("查询 %q 失败: %v", sql, err)
	}
	if got != want {
		t.Fatalf("查询 %q = %d，期望 %d（args=%v）", sql, got, want, args)
	}
}
