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

// validateRetention 拒绝会让“已归档到 baseline 的事件仍在 raw 中反复入账”的组合。
// 日聚合保留期必须明显长于 raw 保留期 + 重算窗口。
func validateRetention(opts Options) error {
	if opts.AggregateRetentionMonths*28 < opts.EventRetentionDays+opts.LookbackDays {
		return fmt.Errorf("留存配置不安全：aggregateRetentionMonths=%d 太短（需覆盖 eventRetentionDays=%d + lookbackDays=%d）",
			opts.AggregateRetentionMonths, opts.EventRetentionDays, opts.LookbackDays)
	}
	return nil
}

// lastAggregateStart 返回最近一次成功聚合的 run 开始时间；没有成功水位时返回零值，
// 此时清理不允许删除任何 raw 事件（宁可不删，不可丢数）。
func lastAggregateStart(ctx context.Context, q db.Queryer) time.Time {
	var raw string
	if err := q.QueryRow(ctx, `
		select coalesce(detail->>'startedAt', '')
		  from analytics_job_state
		 where job='aggregate' and status='ok'`).Scan(&raw); err != nil || raw == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

// Cleanup 清理超过保留期的原始事件、去重表与日聚合。
//
// 安全规则（评审 A1/A3/A5/A7）：
//   - 与 aggregate 共用同一把事务级 advisory lock，两个作业绝不交错；
//   - 只删除「same work/day 有日表行」且 recorded_at 早于最近成功聚合开始时间的 raw 事件，
//     避免把聚合开始后才提交的迟到事件先删掉；
//   - 删除 raw 前把对应 work/day 的 raw_retained 置 false，后续 aggregate 不再整日 rebuild；
//   - 日表移动 baseline 用 `delete ... returning` 同一批行入账，避免脱锁/重读造成 baseline 少加；
//   - dry-run 使用只读事务、不迁移、不写 job 状态；
//   - cleanup 状态与数据删除在同一事务提交；状态失败则回滚。
func Cleanup(ctx context.Context, store *db.Store, now time.Time, opts Options, dryRun bool) (CleanupResult, error) {
	if store == nil {
		return CleanupResult{}, errors.New("stats: nil store")
	}
	opts = opts.normalized()
	if err := validateRetention(opts); err != nil {
		return CleanupResult{}, err
	}
	now = now.UTC()
	res := CleanupResult{DryRun: dryRun}
	res.EventCutoff = now.AddDate(0, 0, -opts.EventRetentionDays)
	res.AggregateCutoff = utcDay(now).AddDate(0, -opts.AggregateRetentionMonths, 0)

	txOpts := pgx.TxOptions{}
	if dryRun {
		txOpts.AccessMode = pgx.ReadOnly
	}
	tx, err := store.Pool.BeginTx(ctx, txOpts)
	if err != nil {
		return res, fmt.Errorf("开启清理事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	var locked bool
	if err := tx.QueryRow(ctx, `select pg_try_advisory_xact_lock($1)`, aggregateLockKey).Scan(&locked); err != nil {
		return res, fmt.Errorf("获取清理锁失败: %w", err)
	}
	if !locked {
		res.Skipped = true
		_ = tx.Rollback(context.Background())
		if !dryRun {
			_ = recordJobSkipped(ctx, store, "cleanup")
		}
		return res, nil
	}

	lastStart := lastAggregateStart(ctx, tx)
	// 复评 P1：聚合快照开始前已开始、但提交晚于快照的写入事务，其 recorded_at
	// 可能早于 lastStart 却未被本次聚合看到。清理前额外留 5 分钟安全窗口，
	// 宁可多留 raw，也不能删除未被聚合覆盖的事件；该窗口只影响保留期边界。
	const cleanupRecordedSafety = 5 * time.Minute
	if !lastStart.IsZero() {
		lastStart = lastStart.Add(-cleanupRecordedSafety)
	}
	eventCond := `occurred_at < $1 and recorded_at < $2
		and exists (select 1 from work_stats_daily d
		             where d.work_id = analytics_events.work_id
		               and d.day = (analytics_events.occurred_at at time zone 'UTC')::date)`
	if dryRun {
		if err := tx.QueryRow(ctx, `select count(*) from analytics_events where `+eventCond,
			res.EventCutoff, lastStart).Scan(&res.EventsDeleted); err != nil {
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

	// 先标记 raw 将被清理的 work/day，再删事件；这样后续 aggregate 不会拿残缺 raw 整日重算。
	if _, err := tx.Exec(ctx, `update work_stats_daily set raw_retained=false, updated_at=now() where day < $1`,
		utcDay(res.EventCutoff)); err != nil {
		return res, fmt.Errorf("标记 raw 覆盖状态失败: %w", err)
	}
	tag, err := tx.Exec(ctx, `delete from analytics_events where `+eventCond, res.EventCutoff, lastStart)
	if err != nil {
		return res, fmt.Errorf("删除过期原始事件失败: %w", err)
	}
	res.EventsDeleted = tag.RowsAffected()
	tag, err = tx.Exec(ctx, `delete from analytics_seen where bucket_date < $1`, utcDay(res.EventCutoff))
	if err != nil {
		return res, fmt.Errorf("删除过期去重行失败: %w", err)
	}
	res.SeenDeleted = tag.RowsAffected()

	// 同一批被删除的日表行并入 baseline，避免“先读后删”在并发/重读下少加。
	var movedRows, aggWorks int64
	if err := tx.QueryRow(ctx, `
		with moved as (
		    delete from work_stats_daily where day < $1 returning work_id, views, installs
		), agg as (
		    select work_id, sum(views) as views, sum(installs) as installs from moved group by work_id
		), up as (
		    insert into work_stats_baseline (work_id, views, installs, captured_at, updated_at)
		    select work_id, views, installs, now(), now() from agg
		    on conflict (work_id) do update set
		        views = work_stats_baseline.views + excluded.views,
		        installs = work_stats_baseline.installs + excluded.installs,
		        updated_at = now()
		    returning work_id
		)
		select (select count(*) from moved), (select count(*) from agg),
		       (select coalesce(sum(views),0) from moved), (select coalesce(sum(installs),0) from moved)`,
		res.AggregateCutoff).Scan(&movedRows, &aggWorks, &res.MovedViews, &res.MovedInstalls); err != nil {
		return res, fmt.Errorf("并入计数基线失败: %w", err)
	}
	res.WorkDailyRows = movedRows
	res.BaselineWorks = aggWorks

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
	res.FinishedAt = time.Now().UTC()

	if err := recordCleanupSuccessTx(ctx, tx, res); err != nil {
		return res, fmt.Errorf("写入清理作业状态失败（已回滚清理）: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return res, fmt.Errorf("提交清理事务失败: %w", err)
	}
	return res, nil
}

func recordCleanupSuccessTx(ctx context.Context, q db.Queryer, res CleanupResult) error {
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
	_, err := q.Exec(ctx, `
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
