// P4 数据生命周期保留清理：通知 / 审计 / 过期票据 / 过期上传临时对象。
//
// 设计边界（docs/data-lifecycle.md）：
//   - 默认 dry-run：只统计候选，不写库、不删对象；-execute 才真正删除；
//   - 每类每次最多处理 limit 条（默认 200），避免长事务/一次扫全表；剩余量在报告中给出，
//     重复执行即可分批推进；
//   - 审计默认不清理（AuditRetentionDays=0）；显式启用时必须 >=365 天；operations 表不清理；
//   - 通知默认只清理“已读且超过保留期”的通知；未读通知需要显式 IncludeUnread；
//   - 过期上传先删对象再删行；对象删除失败保留行/计数，下次重试（不产生业务不可用）；
//   - 清理失败只写 job 状态与命令退出码，不影响主业务；与统计聚合/清理使用不同锁与状态表
//     （retention_job_state，0016）。
package stats

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"yaji/internal/db"
	"yaji/internal/storage"
	"yaji/internal/uploadgc"
)

// retentionLockKey 是保留清理作业的 advisory lock key（与 analytics/GC 的 key 不同）。
const retentionLockKey int64 = 0x59414A495245544E

// RetentionOptions 控制一次保留清理。
type RetentionOptions struct {
	// DryRun=true 只统计候选（只读事务），不写库、不写 job 状态、不删对象。
	DryRun bool
	// NotificationRetentionDays<=0 表示跳过通知清理；默认由命令设为 180。
	NotificationRetentionDays int
	// IncludeUnreadNotifications=true 时未读通知也会按保留期清理（默认 false）。
	IncludeUnreadNotifications bool
	// AuditRetentionDays=0 表示不清理审计；>0 时必须 >=365（审计默认永久保留）。
	AuditRetentionDays int
	// TicketGrace 是票据过期后额外保留时长（默认 24h），避免刚好过期仍被审计追溯。
	TicketGrace time.Duration
	// UploadGrace 是上传过期后额外保留时长（默认 24h），再回收临时对象。
	UploadGrace time.Duration
	// Limit 是每类本次最多处理条数（1–1000，默认 200）。
	Limit int
	// Now 是演练时间（零值=当前 UTC）。
	Now time.Time
}

// ValidateRetentionOptions 校验保留策略；审计最短 365 天是硬约束。
func ValidateRetentionOptions(opts RetentionOptions) error {
	if opts.NotificationRetentionDays < 0 {
		return errors.New("通知保留天数不能为负（0=跳过）")
	}
	if opts.AuditRetentionDays < 0 {
		return errors.New("审计保留天数不能为负（0=不清理）")
	}
	if opts.AuditRetentionDays > 0 && opts.AuditRetentionDays < 365 {
		return fmt.Errorf("审计保留天数 %d 低于最小 365 天：审计默认永久保留，显式清理必须 >=365 天", opts.AuditRetentionDays)
	}
	if opts.TicketGrace < 0 {
		return errors.New("票据过期保留期不能为负")
	}
	if opts.UploadGrace < 0 {
		return errors.New("上传过期保留期不能为负")
	}
	if opts.Limit == 0 {
		return errors.New("limit 不能为 0")
	}
	if opts.Limit < 0 || opts.Limit > 1000 {
		return errors.New("limit 必须在 1–1000 之间")
	}
	return nil
}

func (o RetentionOptions) normalized() RetentionOptions {
	if o.Limit == 0 {
		o.Limit = 200
	}
	if o.TicketGrace == 0 {
		o.TicketGrace = 24 * time.Hour
	}
	if o.UploadGrace == 0 {
		o.UploadGrace = 24 * time.Hour
	}
	if o.Now.IsZero() {
		o.Now = time.Now().UTC()
	} else {
		o.Now = o.Now.UTC()
	}
	return o
}

// RetentionCategoryResult 是单类保留清理结果。
type RetentionCategoryResult struct {
	Job        string    `json:"job"`
	Enabled    bool      `json:"enabled"`
	Cutoff     time.Time `json:"cutoff,omitempty"`
	Candidates int64     `json:"candidates"`
	// Selected 是本次按 limit 选中的条数；execute 时等于 Deleted+Failed。
	Selected  int64  `json:"selected"`
	Deleted   int64  `json:"deleted"`
	Failed    int64  `json:"failed"`
	Remaining int64  `json:"remaining"`
	Skipped   bool   `json:"skipped,omitempty"`
	Error     string `json:"error,omitempty"`
	// 上传类别额外记录暂存对象责任台账（与 API/CLI 共用 uploadgc 规则）。
	OrphanCandidates int64 `json:"orphanCandidates,omitempty"`
	OrphanDeleted    int64 `json:"orphanDeleted,omitempty"`
	OrphanFailed     int64 `json:"orphanFailed,omitempty"`
}

// RetentionReport 是一次保留清理的完整报告（可 JSON 存档）。
type RetentionReport struct {
	DryRun        bool                    `json:"dryRun"`
	LockSkipped   bool                    `json:"lockSkipped,omitempty"`
	StartedAt     time.Time               `json:"startedAt"`
	FinishedAt    time.Time               `json:"finishedAt"`
	Notifications RetentionCategoryResult `json:"notifications"`
	Audit         RetentionCategoryResult `json:"audit"`
	Tickets       RetentionCategoryResult `json:"tickets"`
	Uploads       RetentionCategoryResult `json:"uploads"`
	Failures      []string                `json:"failures,omitempty"`
}

// RetentionJobState 是 retention_job_state 的一行（healthz/管理脚本只读展示用）。
type RetentionJobState struct {
	Job           string          `db:"job" json:"job"`
	Status        string          `db:"status" json:"status"`
	LastStartedAt *time.Time      `db:"last_started_at" json:"lastStartedAt,omitempty"`
	LastRunAt     *time.Time      `db:"last_run_at" json:"lastRunAt,omitempty"`
	LastSuccessAt *time.Time      `db:"last_success_at" json:"lastSuccessAt,omitempty"`
	LastError     string          `db:"last_error" json:"lastError,omitempty"`
	Detail        json.RawMessage `db:"detail" json:"detail,omitempty"`
	UpdatedAt     time.Time       `db:"updated_at" json:"updatedAt"`
}

// LoadRetentionJobStates 读取保留清理作业状态（表不存在时返回明确错误）。
func LoadRetentionJobStates(ctx context.Context, store *db.Store) ([]RetentionJobState, error) {
	if store == nil {
		return nil, errors.New("stats: nil store")
	}
	var exists bool
	if err := store.QueryRow(ctx, `select to_regclass('retention_job_state') is not null`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, errors.New("retention_job_state 不存在：请先升级到 0016（yaji-admin migrate-status 查看）")
	}
	return db.All[RetentionJobState](ctx, store,
		`select job, status, last_started_at, last_run_at, last_success_at, last_error, detail, updated_at
		   from retention_job_state order by job`)
}

// CleanupRetention 执行保留清理。blob 仅在 execute 且需要清理过期上传对象时使用；
// 传 nil 时跳过 uploads 类（其余类别继续），并在结果中记录原因。
func CleanupRetention(ctx context.Context, store *db.Store, blob storage.Store, opts RetentionOptions) (RetentionReport, error) {
	if store == nil {
		return RetentionReport{}, errors.New("stats: nil store")
	}
	opts = opts.normalized()
	if err := ValidateRetentionOptions(opts); err != nil {
		return RetentionReport{}, err
	}
	report := RetentionReport{DryRun: opts.DryRun, StartedAt: opts.Now}
	report.Notifications = RetentionCategoryResult{Job: "notifications", Enabled: opts.NotificationRetentionDays > 0}
	report.Audit = RetentionCategoryResult{Job: "audit", Enabled: opts.AuditRetentionDays > 0}
	report.Tickets = RetentionCategoryResult{Job: "tickets", Enabled: true}
	report.Uploads = RetentionCategoryResult{Job: "uploads", Enabled: true}

	var exists bool
	if err := store.QueryRow(ctx, `select to_regclass('retention_job_state') is not null`).Scan(&exists); err != nil {
		return report, fmt.Errorf("检查 retention_job_state 失败: %w", err)
	}
	if !exists {
		return report, errors.New("retention_job_state 不存在：请先升级到 0016（yaji-admin migrate-status 查看）；仅 dry-run 也要求该表存在")
	}

	// 与并发清理互斥；拿不到锁说明另一个清理在跑，直接跳过（不视为失败）。
	conn, err := store.Pool.Acquire(ctx)
	if err != nil {
		return report, fmt.Errorf("获取保留清理连接失败: %w", err)
	}
	defer conn.Release()
	var locked bool
	if err := conn.QueryRow(ctx, `select pg_try_advisory_lock($1)`, retentionLockKey).Scan(&locked); err != nil {
		return report, fmt.Errorf("获取保留清理锁失败: %w", err)
	}
	if !locked {
		report.LockSkipped = true
		report.FinishedAt = time.Now().UTC()
		return report, nil
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = conn.Exec(unlockCtx, `select pg_advisory_unlock($1)`, retentionLockKey)
	}()

	run := func(res *RetentionCategoryResult, fn func(context.Context, *RetentionCategoryResult) error) {
		if !res.Enabled {
			res.Skipped = true
			return
		}
		if opts.DryRun {
			if err := fn(ctx, res); err != nil {
				res.Error = err.Error()
				report.Failures = append(report.Failures, res.Job+": "+err.Error())
			}
			return
		}
		if err := markRetentionRunning(ctx, store, res.Job, opts.Now); err != nil {
			res.Error = err.Error()
			report.Failures = append(report.Failures, res.Job+": 记录 running 状态失败: "+err.Error())
			return
		}
		if err := fn(ctx, res); err != nil {
			res.Error = err.Error()
			report.Failures = append(report.Failures, res.Job+": "+err.Error())
			_ = recordRetentionError(ctx, store, res.Job, err, opts.Now)
			return
		}
	}
	run(&report.Notifications, func(ctx context.Context, res *RetentionCategoryResult) error {
		return cleanupNotifications(ctx, store, opts, res)
	})
	run(&report.Audit, func(ctx context.Context, res *RetentionCategoryResult) error {
		return cleanupAudit(ctx, store, opts, res)
	})
	run(&report.Tickets, func(ctx context.Context, res *RetentionCategoryResult) error {
		return cleanupTickets(ctx, store, opts, res)
	})
	run(&report.Uploads, func(ctx context.Context, res *RetentionCategoryResult) error {
		if opts.DryRun {
			return countExpiredUploads(ctx, store, opts, res)
		}
		if blob == nil {
			return errors.New("未配置对象存储，跳过过期上传对象回收（其余类别已执行）")
		}
		return cleanupUploads(ctx, store, blob, opts, res)
	})
	report.FinishedAt = time.Now().UTC()
	if len(report.Failures) > 0 {
		return report, fmt.Errorf("保留清理有 %d 类失败: %v", len(report.Failures), report.Failures)
	}
	return report, nil
}

// cleanupNotifications 只删“超过保留期且已读”的通知；IncludeUnread=true 时连未读一起。
func cleanupNotifications(ctx context.Context, store *db.Store, opts RetentionOptions, res *RetentionCategoryResult) error {
	cutoff := opts.Now.AddDate(0, 0, -opts.NotificationRetentionDays)
	res.Cutoff = cutoff
	cond := `created_at < $1`
	if !opts.IncludeUnreadNotifications {
		cond += ` and read_at is not null`
	}
	if opts.DryRun {
		return store.QueryRow(ctx, `select count(*) from notifications where `+cond, cutoff).Scan(&res.Candidates)
	}
	tx, err := store.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("开启通知清理事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	tag, err := tx.Exec(ctx, `delete from notifications where id in (
		select id from notifications where `+cond+` order by created_at limit $2)`, cutoff, opts.Limit)
	if err != nil {
		return fmt.Errorf("删除过期通知失败: %w", err)
	}
	res.Deleted = tag.RowsAffected()
	// 已投递的事务性通知待投递行不再需要保留；未投递/失败行不在此删除。
	if _, err := tx.Exec(ctx, `delete from notification_outbox where status='sent' and sent_at < $1`, cutoff); err != nil {
		return fmt.Errorf("删除已投递通知台账失败: %w", err)
	}
	res.Selected = res.Deleted
	if err := tx.QueryRow(ctx, `select count(*) from notifications where `+cond, cutoff).Scan(&res.Remaining); err != nil {
		return fmt.Errorf("统计剩余通知失败: %w", err)
	}
	if err := recordRetentionSuccessTx(ctx, tx, res.Job, retentionDetail(res, opts), opts.Now); err != nil {
		return fmt.Errorf("写入清理状态失败（已回滚）: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("提交通知清理失败: %w", err)
	}
	return nil
}

// cleanupAudit 显式清理超过保留期的审计；默认不执行（AuditRetentionDays=0）。
// 只删 audit 行，不删 operations；保留期硬下限 365 天（ValidateRetentionOptions）。
func cleanupAudit(ctx context.Context, store *db.Store, opts RetentionOptions, res *RetentionCategoryResult) error {
	cutoff := opts.Now.AddDate(0, 0, -opts.AuditRetentionDays)
	res.Cutoff = cutoff
	if opts.DryRun {
		return store.QueryRow(ctx, `select count(*) from audit where created_at < $1`, cutoff).Scan(&res.Candidates)
	}
	tx, err := store.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("开启审计清理事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	tag, err := tx.Exec(ctx, `delete from audit where id in (
		select id from audit where created_at < $1 order by created_at limit $2)`, cutoff, opts.Limit)
	if err != nil {
		return fmt.Errorf("删除过期审计失败（审计默认应长期保留，请检查策略）: %w", err)
	}
	res.Deleted = tag.RowsAffected()
	res.Selected = res.Deleted
	if err := tx.QueryRow(ctx, `select count(*) from audit where created_at < $1`, cutoff).Scan(&res.Remaining); err != nil {
		return fmt.Errorf("统计剩余审计失败: %w", err)
	}
	if err := recordRetentionSuccessTx(ctx, tx, res.Job, retentionDetail(res, opts), opts.Now); err != nil {
		return fmt.Errorf("写入清理状态失败（已回滚）: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("提交审计清理失败: %w", err)
	}
	return nil
}

// cleanupTickets 清理过期下载/预览票据（含已撤销的过期票据）；未过期票据不动。
func cleanupTickets(ctx context.Context, store *db.Store, opts RetentionOptions, res *RetentionCategoryResult) error {
	cutoff := opts.Now.Add(-opts.TicketGrace)
	res.Cutoff = cutoff
	if opts.DryRun {
		return store.QueryRow(ctx, `select
			(select count(*) from download_tickets where expires_at < $1) +
			(select count(*) from preview_tickets where expires_at < $1)`, cutoff).Scan(&res.Candidates)
	}
	tx, err := store.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("开启票据清理事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	var deleted int64
	for _, table := range []string{"download_tickets", "preview_tickets"} {
		tag, err := tx.Exec(ctx, `delete from `+table+` where id in (
			select id from `+table+` where expires_at < $1 order by expires_at limit $2)`, cutoff, opts.Limit)
		if err != nil {
			return fmt.Errorf("删除过期票据 %s 失败: %w", table, err)
		}
		deleted += tag.RowsAffected()
	}
	res.Deleted = deleted
	res.Selected = deleted
	if err := tx.QueryRow(ctx, `select
		(select count(*) from download_tickets where expires_at < $1) +
		(select count(*) from preview_tickets where expires_at < $1)`, cutoff).Scan(&res.Remaining); err != nil {
		return fmt.Errorf("统计剩余票据失败: %w", err)
	}
	if err := recordRetentionSuccessTx(ctx, tx, res.Job, retentionDetail(res, opts), opts.Now); err != nil {
		return fmt.Errorf("写入清理状态失败（已回滚）: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("提交票据清理失败: %w", err)
	}
	return nil
}

type expiredUpload struct {
	ID         string `db:"id"`
	StorageKey string `db:"storage_key"`
	OwnerID    string `db:"owner_id"`
}

// countExpiredUploads 统计过期未消费上传会话（行数），不触碰对象存储。
func countExpiredUploads(ctx context.Context, store *db.Store, opts RetentionOptions, res *RetentionCategoryResult) error {
	cutoff := opts.Now.Add(-opts.UploadGrace)
	res.Cutoff = cutoff
	if err := store.QueryRow(ctx,
		`select count(*) from uploads where expires_at < $1 and status <> 'used'`, cutoff).Scan(&res.Candidates); err != nil {
		return err
	}
	// 暂存对象责任台账使用与执行阶段相同的可认领谓词；dry-run 只读计数。
	orphans, err := (&uploadgc.Reclaimer{Store: store}).Run(ctx, uploadgc.Options{
		DryRun: true, Limit: opts.Limit, Now: opts.Now,
	})
	if err != nil {
		return fmt.Errorf("统计暂存对象台账失败: %w", err)
	}
	res.OrphanCandidates = orphans.Candidates
	return nil
}

// cleanupUploads 先删上传临时对象/分片，再删数据库行；对象删除失败的会话保留待重试。
// 已消费（used）上传由 API 的提交后回收处理，本命令不碰，避免误删仍在使用的字节。
func cleanupUploads(ctx context.Context, store *db.Store, blob storage.Store, opts RetentionOptions, res *RetentionCategoryResult) error {
	cutoff := opts.Now.Add(-opts.UploadGrace)
	res.Cutoff = cutoff
	rows, err := db.All[expiredUpload](ctx, store, `select id, storage_key, owner_id from uploads
		where expires_at < $1 and status <> 'used' order by expires_at limit $2`, cutoff, opts.Limit)
	if err != nil {
		return fmt.Errorf("查询过期上传失败: %w", err)
	}
	res.Candidates = int64(len(rows))
	res.Selected = int64(len(rows))
	removable := make([]string, 0, len(rows))
	for _, row := range rows {
		if err := deleteUploadObjects(ctx, store, blob, row.ID, row.StorageKey); err != nil {
			res.Failed++
			continue
		}
		removable = append(removable, row.ID)
	}
	if len(removable) > 0 {
		tx, err := store.Pool.Begin(ctx)
		if err != nil {
			return fmt.Errorf("开启上传清理事务失败: %w", err)
		}
		defer func() { _ = tx.Rollback(context.Background()) }()
		tag, err := tx.Exec(ctx, `delete from uploads where id = any($1) and status <> 'used'`, removable)
		if err != nil {
			return fmt.Errorf("删除过期上传行失败: %w", err)
		}
		res.Deleted = tag.RowsAffected()
		if err := recordRetentionSuccessTx(ctx, tx, res.Job, retentionDetail(res, opts), opts.Now); err != nil {
			return fmt.Errorf("写入清理状态失败（已回滚）: %w", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("提交上传清理失败: %w", err)
		}
	}
	if err := store.QueryRow(ctx, `select count(*) from uploads where expires_at < $1 and status <> 'used'`, cutoff).Scan(&res.Remaining); err != nil {
		return fmt.Errorf("统计剩余上传失败: %w", err)
	}
	// 暂存对象责任台账与 API 后台复扫/cleanup-uploads 共用同一认领/删除/复扫规则；
	// 删除失败保留可重试记录，不计入会话行删除失败但仍使本次类别失败。
	orphans, orphanErr := (&uploadgc.Reclaimer{Store: store, Blob: blob}).Run(ctx, uploadgc.Options{
		Limit: opts.Limit, Now: opts.Now,
	})
	res.OrphanCandidates = orphans.Candidates
	res.OrphanDeleted = orphans.Deleted
	res.OrphanFailed = orphans.Failed
	if orphanErr != nil {
		res.Failed += orphans.Failed
	}
	if res.Failed > 0 {
		if orphanErr != nil {
			return fmt.Errorf("%d 个过期上传对象/暂存台账删除失败（责任已保留，下次重试）: %w", res.Failed, orphanErr)
		}
		return fmt.Errorf("%d 个过期上传对象删除失败（行已保留，下次重试）", res.Failed)
	}
	return nil
}

func deleteUploadObjects(ctx context.Context, store *db.Store, blob storage.Store, uploadID, storageKey string) error {
	if storageKey != "" {
		if err := blob.Delete(ctx, storageKey); err != nil && !errors.Is(err, storage.ErrNotFound) {
			return err
		}
	}
	parts, err := db.All[struct {
		StorageKey string `db:"storage_key"`
	}](ctx, store, `select storage_key from upload_parts where upload_id=$1`, uploadID)
	if err != nil {
		return err
	}
	for _, p := range parts {
		if p.StorageKey == "" {
			continue
		}
		if err := blob.Delete(ctx, p.StorageKey); err != nil && !errors.Is(err, storage.ErrNotFound) {
			return err
		}
	}
	// 远程 MCP 新模式槽位对象（0017 upload_slots）与旧分片同样必须删除，避免孤儿字节。
	slots, err := db.All[struct {
		StorageKey string `db:"storage_key"`
	}](ctx, store, `select storage_key from upload_slots where upload_id=$1`, uploadID)
	if err != nil {
		return err
	}
	for _, s := range slots {
		if s.StorageKey == "" {
			continue
		}
		if err := blob.Delete(ctx, s.StorageKey); err != nil && !errors.Is(err, storage.ErrNotFound) {
			return err
		}
	}
	return nil
}

func retentionDetail(res *RetentionCategoryResult, opts RetentionOptions) string {
	detail, _ := json.Marshal(map[string]any{
		"dryRun":           opts.DryRun,
		"cutoff":           res.Cutoff.UTC().Format(time.RFC3339),
		"candidates":       res.Candidates,
		"deleted":          res.Deleted,
		"failed":           res.Failed,
		"remaining":        res.Remaining,
		"limit":            opts.Limit,
		"orphanCandidates": res.OrphanCandidates,
		"orphanDeleted":    res.OrphanDeleted,
		"orphanFailed":     res.OrphanFailed,
	})
	return string(detail)
}

func markRetentionRunning(ctx context.Context, store *db.Store, job string, now time.Time) error {
	_, err := store.Exec(ctx, `
		insert into retention_job_state (job, status, last_started_at, updated_at)
		values ($1, 'running', $2, now())
		on conflict (job) do update set
		    status = 'running', last_started_at = excluded.last_started_at, updated_at = now()`,
		job, now)
	if err != nil {
		return fmt.Errorf("写入 %s running 状态失败: %w", job, err)
	}
	return nil
}

func recordRetentionSuccessTx(ctx context.Context, q db.Queryer, job, detail string, now time.Time) error {
	_, err := q.Exec(ctx, `
		insert into retention_job_state
		    (job, status, last_run_at, last_success_at, last_error, detail, updated_at)
		values ($1, 'ok', $2, $2, '', $3::jsonb, now())
		on conflict (job) do update set
		    status='ok', last_run_at=excluded.last_run_at, last_success_at=excluded.last_success_at,
		    last_error='', detail=excluded.detail, updated_at=now()`,
		job, now, detail)
	if err != nil {
		return fmt.Errorf("写入 %s 成功状态失败: %w", job, err)
	}
	return nil
}

func recordRetentionError(ctx context.Context, store *db.Store, job string, cause error, now time.Time) error {
	detail, _ := json.Marshal(map[string]any{"error": cause.Error()})
	_, err := store.Exec(ctx, `
		insert into retention_job_state (job, status, last_run_at, last_error, detail, updated_at)
		values ($1, 'error', $2, $3, $4::jsonb, now())
		on conflict (job) do update set
		    status='error', last_run_at=excluded.last_run_at, last_error=excluded.last_error,
		    detail = coalesce(retention_job_state.detail, '{}'::jsonb) || excluded.detail, updated_at=now()`,
		job, now, cause.Error(), string(detail))
	if err != nil {
		return fmt.Errorf("写入 %s 失败状态失败: %w", job, err)
	}
	return nil
}
