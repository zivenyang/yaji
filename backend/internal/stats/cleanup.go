package stats

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/db"
)

// CleanupResult 是一次留存清理的结果；dry-run 时只统计不删除。
type CleanupResult struct {
	DryRun          bool      `json:"dryRun"`
	Skipped         bool      `json:"skipped"`
	EventCutoff     time.Time `json:"eventCutoff"`
	AggregateCutoff time.Time `json:"aggregateCutoff"`
	EventsDeleted   int64     `json:"eventsDeleted"`
	SeenDeleted     int64     `json:"seenDeleted"`
	WorkDailyRows   int64     `json:"workDailyRows"`
	VersionRows     int64     `json:"versionRows"`
	ReferrerRows    int64     `json:"referrerRows"`
	BaselineWorks   int64     `json:"baselineWorks"`
	MovedViews      int64     `json:"movedViews"`
	MovedInstalls   int64     `json:"movedInstalls"`
	FinishedAt      time.Time `json:"finishedAt"`
}

// Cleanup 清理超过保留期的原始事件、去重表与日聚合。
//
//   - 原始事件 analytics_events / analytics_seen：默认 30 天；只删除“所在日期已有日聚合”的
//     原始事件，避免 worker 长时间停机时先删原始数据导致永久丢失；
//   - 日聚合：默认 24 个月；删除前把 views/installs 并入 work_stats_baseline，
//     保证 works 累计计数对账（baseline + 日表）不会因保留期缩水；
//   - 版本/来源日表：直接删除过期行（没有 lifetime 语义）。
//
// dryRun=true 返回将要删除/迁移的数量，不做任何写操作。
func Cleanup(ctx context.Context, store *db.Store, now time.Time, opts Options, dryRun bool) (CleanupResult, error) {
	if store == nil {
		return CleanupResult{}, errors.New("stats: nil store")
	}
	opts = opts.normalized()
	now = now.UTC()
	res := CleanupResult{DryRun: dryRun}
	res.EventCutoff = now.AddDate(0, 0, -opts.EventRetentionDays)
	res.AggregateCutoff = utcDay(now).AddDate(0, -opts.AggregateRetentionMonths, 0)

	tx, err := store.Pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return res, fmt.Errorf("开启清理事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	var locked bool
	if err := tx.QueryRow(ctx, `select pg_try_advisory_xact_lock($1)`, cleanupLockKey).Scan(&locked); err != nil {
		return res, fmt.Errorf("获取清理锁失败: %w", err)
	}
	if !locked {
		res.Skipped = true
		_ = tx.Rollback(context.Background())
		_ = recordJobSkipped(ctx, store, "cleanup")
		return res, nil
	}

	// 原始事件：只删已聚合日期的事件；同日多事件时按 exists 判断。
	// 只删“同 work/日已有聚合”的事件，防止 worker 停机时先删原始数据；
	// 早于日聚合保留期的事件已并入 baseline，即使日表行已删也可安全清理。
	eventCond := `occurred_at < $1
		and (occurred_at < $2
		     or exists (select 1 from work_stats_daily d
		                 where d.work_id = analytics_events.work_id
		                   and d.day = (analytics_events.occurred_at at time zone 'UTC')::date))`
	if dryRun {
		if err := tx.QueryRow(ctx, `select count(*) from analytics_events where `+eventCond, res.EventCutoff, res.AggregateCutoff).Scan(&res.EventsDeleted); err != nil {
			return res, fmt.Errorf("统计待清理事件失败: %w", err)
		}
		if err := tx.QueryRow(ctx, `select count(*) from analytics_seen where bucket_date < $1`,
			utcDay(res.EventCutoff)).Scan(&res.SeenDeleted); err != nil {
			return res, fmt.Errorf("统计待清理去重行失败: %w", err)
		}
		if err := tx.QueryRow(ctx, `select count(*), coalesce(sum(views),0), coalesce(sum(installs),0), count(distinct work_id)
			from work_stats_daily where day < $1`, res.AggregateCutoff).
			Scan(&res.WorkDailyRows, &res.MovedViews, &res.MovedInstalls, &res.BaselineWorks); err != nil {
			return res, fmt.Errorf("统计待清理日聚合失败: %w", err)
		}
		if err := tx.QueryRow(ctx, `select count(*) from work_version_stats_daily where day < $1`,
			res.AggregateCutoff).Scan(&res.VersionRows); err != nil {
			return res, fmt.Errorf("统计待清理版本聚合失败: %w", err)
		}
		if err := tx.QueryRow(ctx, `select count(*) from work_stats_daily_referrers where day < $1`,
			res.AggregateCutoff).Scan(&res.ReferrerRows); err != nil {
			return res, fmt.Errorf("统计待清理来源聚合失败: %w", err)
		}
		res.FinishedAt = time.Now().UTC()
		return res, nil
	}

	// 先把过期日聚合的作品累计值并入 baseline，再删除日表。
	tag, err := tx.Exec(ctx, `
		insert into work_stats_baseline (work_id, views, installs, captured_at, updated_at)
		select work_id, sum(views), sum(installs), now(), now()
		  from work_stats_daily
		 where day < $1
		 group by work_id
		on conflict (work_id) do update set
		    views = work_stats_baseline.views + excluded.views,
		    installs = work_stats_baseline.installs + excluded.installs,
		    updated_at = now()`,
		res.AggregateCutoff)
	if err != nil {
		return res, fmt.Errorf("并入计数基线失败: %w", err)
	}
	res.BaselineWorks = tag.RowsAffected()
	if err := tx.QueryRow(ctx, `select count(*), coalesce(sum(views),0), coalesce(sum(installs),0)
		from work_stats_daily where day < $1`, res.AggregateCutoff).
		Scan(&res.WorkDailyRows, &res.MovedViews, &res.MovedInstalls); err != nil {
		return res, fmt.Errorf("统计待清理日聚合失败: %w", err)
	}

	tag, err = tx.Exec(ctx, `delete from work_stats_daily where day < $1`, res.AggregateCutoff)
	if err != nil {
		return res, fmt.Errorf("删除过期作品日聚合失败: %w", err)
	}
	_ = tag
	tag, err = tx.Exec(ctx, `delete from work_version_stats_daily where day < $1`, res.AggregateCutoff)
	if err != nil {
		return res, fmt.Errorf("删除过期版本日聚合失败: %w", err)
	}
	res.VersionRows = tag.RowsAffected()
	tag, err = tx.Exec(ctx, `delete from work_stats_daily_referrers where day < $1`, res.AggregateCutoff)
	if err != nil {
		return res, fmt.Errorf("删除过期来源日聚合失败: %w", err)
	}
	res.ReferrerRows = tag.RowsAffected()

	tag, err = tx.Exec(ctx, `delete from analytics_events where `+eventCond, res.EventCutoff, res.AggregateCutoff)
	if err != nil {
		return res, fmt.Errorf("删除过期原始事件失败: %w", err)
	}
	res.EventsDeleted = tag.RowsAffected()

	tag, err = tx.Exec(ctx, `delete from analytics_seen where bucket_date < $1`, utcDay(res.EventCutoff))
	if err != nil {
		return res, fmt.Errorf("删除过期去重行失败: %w", err)
	}
	res.SeenDeleted = tag.RowsAffected()
	res.FinishedAt = time.Now().UTC()

	if err := tx.Commit(ctx); err != nil {
		return res, fmt.Errorf("提交清理事务失败: %w", err)
	}
	// 清理结果写入作业状态；失败不影响主流程，只保留日志。
	_ = recordCleanupSuccess(ctx, store, res)
	return res, nil
}

func recordCleanupSuccess(ctx context.Context, store *db.Store, res CleanupResult) error {
	detail, _ := json.Marshal(map[string]any{
		"eventCutoff":     res.EventCutoff.UTC().Format(time.RFC3339),
		"aggregateCutoff": res.AggregateCutoff.UTC().Format("2006-01-02"),
		"eventsDeleted":   res.EventsDeleted,
		"seenDeleted":     res.SeenDeleted,
		"workDailyRows":   res.WorkDailyRows,
		"versionRows":     res.VersionRows,
		"referrerRows":    res.ReferrerRows,
		"baselineWorks":   res.BaselineWorks,
		"movedViews":      res.MovedViews,
		"movedInstalls":   res.MovedInstalls,
	})
	_, err := store.Exec(ctx, `
		insert into analytics_job_state
		    (job, status, last_run_at, last_success_at, last_error, detail, updated_at)
		values ('cleanup', 'ok', $1, $1, '', $2::jsonb, now())
		on conflict (job) do update set
		    status = 'ok', last_run_at = excluded.last_run_at,
		    last_success_at = excluded.last_success_at, last_error = '',
		    detail = excluded.detail, updated_at = now()`,
		res.FinishedAt, string(detail))
	return err
}
