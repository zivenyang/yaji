package main

// cleanup-uploads：远程 MCP 候选的上传生命周期运维清退命令。
//
// 覆盖四类责任：
//   1. 过期未消费会话（含旧 upload_parts 与新 upload_slots 暂存对象）；
//   2. 超过保留期的 put_grant 终态回执行（对象引用应已清空）；
//   3. 过期/已撤销的 PUT 授权行；
//   4. upload_orphan_objects 责任台账（删除结果不明可重试，key 永不复用）。
//
// 默认 dry-run 只统计不删除；-execute 才连接对象存储并删除。任何一步失败都
// 保留可重试记录，不把“删除结果不明”当成成功。

import (
	"context"
	"fmt"
	"time"

	"yaji/internal/db"
	"yaji/internal/storage"
)

type uploadCleanupReport struct {
	DryRun           bool                  `json:"dryRun"`
	Now              time.Time             `json:"now"`
	Grace            string                `json:"grace"`
	ExpiredSessions  uploadCleanupCategory `json:"expiredSessions"`
	ConsumedReceipts uploadCleanupCategory `json:"consumedReceipts"`
	Grants           uploadCleanupCategory `json:"uploadGrants"`
	OrphanObjects    uploadCleanupCategory `json:"orphanObjects"`
	Failures         []string              `json:"failures,omitempty"`
}

type uploadCleanupCategory struct {
	Enabled    bool  `json:"enabled"`
	Candidates int64 `json:"candidates"`
	Deleted    int64 `json:"deleted"`
	Failed     int64 `json:"failed"`
}

type cleanupUploadRow struct {
	ID           string  `db:"id"`
	StorageKey   string  `db:"storage_key"`
	TransferMode *string `db:"transfer_mode"`
}

func runCleanupUploads(ctx context.Context, store *db.Store, blob storage.Store, execute bool, grace time.Duration, limit int, jsonOut bool) error {
	if limit < 1 || limit > 1000 {
		return fmt.Errorf("limit 必须在 1–1000")
	}
	now := time.Now().UTC()
	cutoff := now.Add(-grace)
	report := uploadCleanupReport{DryRun: !execute, Now: now, Grace: grace.String()}

	// 1) 过期未消费会话。
	rows, err := db.All[cleanupUploadRow](ctx, store, `select id, storage_key, transfer_mode from uploads
		where expires_at < $1 and status <> 'used' order by expires_at limit $2`, cutoff, limit)
	if err != nil {
		return fmt.Errorf("查询过期上传失败: %w", err)
	}
	report.ExpiredSessions = uploadCleanupCategory{Enabled: true, Candidates: int64(len(rows))}
	if execute {
		for _, row := range rows {
			if err := deleteUploadObjectsFull(ctx, store, blob, row.ID, row.StorageKey); err != nil {
				report.ExpiredSessions.Failed++
				report.Failures = append(report.Failures, "upload "+row.ID+": "+err.Error())
				continue
			}
			if _, err := store.Exec(ctx, `delete from uploads where id=$1 and status <> 'used'`, row.ID); err != nil {
				report.ExpiredSessions.Failed++
				report.Failures = append(report.Failures, "upload row "+row.ID+": "+err.Error())
				continue
			}
			report.ExpiredSessions.Deleted++
		}
	}

	// 2) 超过保留期的 put_grant 终态回执。
	receipts, err := db.All[cleanupUploadRow](ctx, store, `select id, storage_key, transfer_mode from uploads
		where status='used' and transfer_mode='put_grant' and state_expires_at is not null and state_expires_at < $1
		order by state_expires_at limit $2`, cutoff, limit)
	if err != nil {
		return fmt.Errorf("查询上传回执失败: %w", err)
	}
	report.ConsumedReceipts = uploadCleanupCategory{Enabled: true, Candidates: int64(len(receipts))}
	if execute {
		for _, row := range receipts {
			if row.StorageKey != "" {
				if err := deleteUploadObjectsFull(ctx, store, blob, row.ID, row.StorageKey); err != nil {
					report.ConsumedReceipts.Failed++
					report.Failures = append(report.Failures, "receipt "+row.ID+": "+err.Error())
					continue
				}
			}
			if _, err := store.Exec(ctx, `delete from uploads where id=$1 and status='used' and transfer_mode='put_grant'`, row.ID); err != nil {
				report.ConsumedReceipts.Failed++
				report.Failures = append(report.Failures, "receipt row "+row.ID+": "+err.Error())
				continue
			}
			report.ConsumedReceipts.Deleted++
		}
	}

	// 3) 过期/撤销的 PUT 授权。
	var grantCandidates int64
	_ = store.QueryRow(ctx, `select count(*) from upload_grants
		where coalesce(revoked_at, expires_at) < $1`, cutoff).Scan(&grantCandidates)
	report.Grants = uploadCleanupCategory{Enabled: true, Candidates: grantCandidates}
	if execute {
		tag, err := store.Exec(ctx, `delete from upload_grants where id in (
			select id from upload_grants where coalesce(revoked_at, expires_at) < $1 order by coalesce(revoked_at, expires_at) limit $2)`,
			cutoff, limit)
		if err != nil {
			report.Grants.Failed = 1
			report.Failures = append(report.Failures, "upload_grants: "+err.Error())
		} else {
			report.Grants.Deleted = tag.RowsAffected()
		}
	}

	// 4) 暂存对象责任台账。
	orphans, err := db.All[struct {
		Key      string `db:"key"`
		UploadID string `db:"upload_id"`
	}](ctx, store, `select key, upload_id from upload_orphan_objects
		where next_attempt_at <= $1 order by next_attempt_at limit $2`, now, limit)
	if err != nil {
		return fmt.Errorf("查询暂存对象台账失败: %w", err)
	}
	report.OrphanObjects = uploadCleanupCategory{Enabled: true, Candidates: int64(len(orphans))}
	if execute {
		for _, row := range orphans {
			err := blob.Delete(ctx, row.Key)
			if err != nil && err != storage.ErrNotFound {
				report.OrphanObjects.Failed++
				_, _ = store.Exec(ctx, `update upload_orphan_objects set attempts=attempts+1,
					next_attempt_at=now() + interval '60 seconds', last_error=$2 where key=$1`, row.Key, err.Error())
				report.Failures = append(report.Failures, "orphan "+row.Key+": "+err.Error())
				continue
			}
			if _, err := store.Exec(ctx, `delete from upload_orphan_objects where key=$1`, row.Key); err != nil {
				report.OrphanObjects.Failed++
				report.Failures = append(report.Failures, "orphan ledger "+row.Key+": "+err.Error())
				continue
			}
			report.OrphanObjects.Deleted++
		}
	}

	if jsonOut {
		printJSON(report)
	} else {
		printUploadCleanupReport(report)
	}
	if len(report.Failures) > 0 {
		return fmt.Errorf("%d 项清理失败（已保留可重试记录）", len(report.Failures))
	}
	return nil
}

// deleteUploadObjectsFull 删除会话主对象、旧分片对象与新暂存槽位对象；幂等。
func deleteUploadObjectsFull(ctx context.Context, store *db.Store, blob storage.Store, uploadID, storageKey string) error {
	keys := []string{}
	if storageKey != "" {
		keys = append(keys, storageKey)
	}
	parts, err := db.All[struct {
		StorageKey string `db:"storage_key"`
	}](ctx, store, `select storage_key from upload_parts where upload_id=$1`, uploadID)
	if err != nil {
		return err
	}
	for _, p := range parts {
		if p.StorageKey != "" {
			keys = append(keys, p.StorageKey)
		}
	}
	slots, err := db.All[struct {
		StorageKey string `db:"storage_key"`
	}](ctx, store, `select storage_key from upload_slots where upload_id=$1`, uploadID)
	if err != nil {
		return err
	}
	for _, s := range slots {
		if s.StorageKey != "" {
			keys = append(keys, s.StorageKey)
		}
	}
	for _, key := range keys {
		if err := blob.Delete(ctx, key); err != nil && err != storage.ErrNotFound {
			return err
		}
	}
	return nil
}

func printUploadCleanupReport(report uploadCleanupReport) {
	mode := "DRY-RUN"
	if !report.DryRun {
		mode = "EXECUTE"
	}
	fmt.Printf("上传生命周期清理（%s）now=%s grace=%s\n", mode, report.Now.Format(time.RFC3339), report.Grace)
	for _, row := range []struct {
		name string
		cat  uploadCleanupCategory
	}{
		{"过期会话", report.ExpiredSessions},
		{"消费回执", report.ConsumedReceipts},
		{"PUT 授权", report.Grants},
		{"暂存对象台账", report.OrphanObjects},
	} {
		fmt.Printf("  %-12s candidates=%d deleted=%d failed=%d\n", row.name, row.cat.Candidates, row.cat.Deleted, row.cat.Failed)
	}
	for _, f := range report.Failures {
		fmt.Printf("  FAIL %s\n", f)
	}
}
