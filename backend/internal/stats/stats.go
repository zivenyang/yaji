// Package stats 实现 P3 运营统计的日聚合、留存清理与 works 累计计数对账。
//
// 设计依据：docs/publish-model-redesign.md §3.8 / §4.7；docs/publish-model-p3-plan.md。
//
// 本包不采集事件（采集在 internal/analytics，P1 已实现），只消费：
//   - analytics_events：work.view / version.preview / version.install / work.fork；
//   - 关系表：works.forked_from_work_id、likes、bookmarks、issues、issue_comments。
//
// 所有聚合都按 UTC 自然日；不保存/返回个体访客，只写聚合数值。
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

// 作业级 advisory lock key（与迁移锁 77802131、清理锁 77802133 区分）。
const (
	aggregateLockKey int64 = 77802132
	cleanupLockKey   int64 = 77802133
)

// 默认值（与 docs/publish-model-p3-plan.md §4 一致）。
const (
	DefaultLookbackDays            = 7
	DefaultEventRetentionDays      = 30
	DefaultAggregateRetentionMonth = 24
)

// Options 是聚合/清理的保留与窗口参数；零值使用默认值。
type Options struct {
	LookbackDays             int // 每次重算最近 N 天（默认 7）
	EventRetentionDays       int // 原始事件/去重表保留天数（默认 30）
	AggregateRetentionMonths int // 日聚合保留月数（默认 24）
}

func (o Options) normalized() Options {
	if o.LookbackDays <= 0 {
		o.LookbackDays = DefaultLookbackDays
	}
	if o.EventRetentionDays <= 0 {
		o.EventRetentionDays = DefaultEventRetentionDays
	}
	if o.AggregateRetentionMonths <= 0 {
		o.AggregateRetentionMonths = DefaultAggregateRetentionMonth
	}
	if o.EventRetentionDays < o.LookbackDays {
		o.EventRetentionDays = o.LookbackDays
	}
	return o
}

// Result 是一次聚合的结果（可安全写日志，不含访客数据）。
type Result struct {
	Skipped          bool      // 未拿到 advisory lock（另一实例正在跑）
	StartDay         time.Time // 本次重算的首个 UTC 日
	EndDay           time.Time // 本次重算的最后一个 UTC 日（今日）
	WorkRows         int64     // upsert 的作品日行数
	VersionRows      int64
	ReferrerRows     int64
	DriftCandidates  int64 // 对账发现不一致的作品数
	ReconciledWorks  int64 // 成功按快照对账的工作数
	ReconcileSkipped int64 // 因并发计数变化而跳过的作品数
	ReconcileError   string
	StartedAt        time.Time
	FinishedAt       time.Time
}

// dayRange 返回本次需要重算的 UTC 日窗口（闭区间）。
//
// 规则：
//  1. 最近 LookbackDays 天（含今日）总是重算，吸收迟到事件；
//  2. 原始事件里存在、但日表还没有任何行的日期，从最早缺失日开始回填（通常 ≤30 天）。
//     首轮必须把现存全部事件日期纳入，才能与 0014 的 baseline 扣减口径一致。
func dayRange(ctx context.Context, q db.Queryer, now time.Time, opts Options, previousStart time.Time) (time.Time, time.Time, error) {
	today := utcDay(now)
	recentStart := today.AddDate(0, 0, -(opts.LookbackDays - 1))
	start := recentStart

	// 目标日期 = 日表缺失的日期 ∪ 上次聚合开始后仍有事件写入的日期。
	// 对目标日期整日重算（先删后插），因此“上次开始后写入的迟到事件”会被吸收；
	// previousStart 为零表示首轮，此时等价于全部现存事件日期。
	var earliest *time.Time
	err := q.QueryRow(ctx, `
		select min(d.day)
		  from (
		        select distinct (occurred_at at time zone 'UTC')::date as day
		          from analytics_events e
		         where not exists (select 1 from work_stats_daily wd where wd.day = (e.occurred_at at time zone 'UTC')::date)
		        union
		        select distinct (occurred_at at time zone 'UTC')::date as day
		          from analytics_events
		         where recorded_at >= $1
		       ) d`, previousStart).
		Scan(&earliest)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, time.Time{}, fmt.Errorf("查询待重算日期失败: %w", err)
	}
	if earliest != nil {
		missing := utcDay(*earliest)
		if missing.Before(start) {
			start = missing
		}
	}
	return start, today, nil
}

// previousAggregateStart 读取上次聚合开始时间（用于定位“上次之后写入的迟到事件”）。
// 首次运行/状态缺失返回零值；读取失败不阻断聚合。
func previousAggregateStart(ctx context.Context, q db.Queryer) time.Time {
	var raw string
	if err := q.QueryRow(ctx, `select coalesce(detail->>'startedAt', '') from analytics_job_state where job = 'aggregate'`).Scan(&raw); err != nil || raw == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

// utcDay 返回 t 所在 UTC 自然日的零时。
func utcDay(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// dayString 返回 UTC 日期（YYYY-MM-DD）。
func dayString(t time.Time) string { return utcDay(t).Format("2006-01-02") }

// Aggregate 重算最近窗口的作品/版本/来源日聚合，并对账 works 累计计数。
//
// 幂等：事务内只删除并重建目标日期窗口（最近 7 天 + 首轮缺失日），重复执行结果一致。
// 并发：事务级 advisory lock 保证同一时刻只有一个聚合器；拿不到锁返回 Skipped=true。
// 一致性：聚合事务使用 repeatable read；对账以该快照的 works 计数为 CAS 旧值，
// 任何并发事件自增都会使 CAS 失败并跳过（下一轮收敛），绝不覆盖实时计数。
func Aggregate(ctx context.Context, store *db.Store, now time.Time, opts Options) (Result, error) {
	if store == nil {
		return Result{}, errors.New("stats: nil store")
	}
	opts = opts.normalized()
	now = now.UTC()
	runStartedAt := time.Now().UTC()
	res := Result{StartedAt: runStartedAt}
	previousStart := previousAggregateStart(ctx, store)

	tx, err := store.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return res, fmt.Errorf("开启聚合事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	var locked bool
	if err := tx.QueryRow(ctx, `select pg_try_advisory_xact_lock($1)`, aggregateLockKey).Scan(&locked); err != nil {
		return res, fmt.Errorf("获取聚合锁失败: %w", err)
	}
	if !locked {
		res.Skipped = true
		_ = tx.Rollback(context.Background())
		_ = recordJobSkipped(ctx, store, "aggregate")
		return res, nil
	}
	// 快照已在上一句建立；clock_timestamp 是快照之后的时间，用于日志/状态。
	var aggStart time.Time
	if err := tx.QueryRow(ctx, `select clock_timestamp()`).Scan(&aggStart); err != nil {
		return res, fmt.Errorf("读取聚合时间失败: %w", err)
	}

	startDay, endDay, err := dayRange(ctx, tx, now, opts, previousStart)
	if err != nil {
		return res, err
	}
	res.StartDay, res.EndDay = startDay, endDay
	startTS := startDay
	endTS := endDay.AddDate(0, 0, 1)

	if _, err := tx.Exec(ctx, `delete from work_stats_daily where day >= $1 and day <= $2`, startDay, endDay); err != nil {
		return res, fmt.Errorf("清理作品日聚合窗口失败: %w", err)
	}
	if _, err := tx.Exec(ctx, `delete from work_version_stats_daily where day >= $1 and day <= $2`, startDay, endDay); err != nil {
		return res, fmt.Errorf("清理版本日聚合窗口失败: %w", err)
	}
	if _, err := tx.Exec(ctx, `delete from work_stats_daily_referrers where day >= $1 and day <= $2`, startDay, endDay); err != nil {
		return res, fmt.Errorf("清理来源日聚合窗口失败: %w", err)
	}

	tag, err := tx.Exec(ctx, aggregateWorkDailySQL, startTS, endTS)
	if err != nil {
		return res, fmt.Errorf("写入作品日聚合失败: %w", err)
	}
	res.WorkRows = tag.RowsAffected()

	tag, err = tx.Exec(ctx, aggregateVersionDailySQL, startTS, endTS)
	if err != nil {
		return res, fmt.Errorf("写入版本日聚合失败: %w", err)
	}
	res.VersionRows = tag.RowsAffected()

	tag, err = tx.Exec(ctx, aggregateReferrerDailySQL, startTS, endTS)
	if err != nil {
		return res, fmt.Errorf("写入来源日聚合失败: %w", err)
	}
	res.ReferrerRows = tag.RowsAffected()

	drift, err := collectDrift(ctx, tx)
	if err != nil {
		return res, fmt.Errorf("读取计数对账差异失败: %w", err)
	}
	res.DriftCandidates = int64(len(drift))

	if err := tx.Commit(ctx); err != nil {
		return res, fmt.Errorf("提交聚合事务失败: %w", err)
	}
	res.FinishedAt = time.Now().UTC()

	// 日聚合已提交；对账失败不回滚日表，只记录状态/日志。
	applied, skipped, rerr := applyDrift(ctx, store, drift)
	res.ReconciledWorks, res.ReconcileSkipped = applied, skipped
	if rerr != nil {
		res.ReconcileError = rerr.Error()
	}
	_ = recordAggregateSuccess(ctx, store, res, aggStart)
	return res, nil
}

// aggregateWorkDailySQL 把事件与关系表按 UTC 日合成作品日聚合。
// 入参 $1=start timestamptz, $2=endExclusive timestamptz。
const aggregateWorkDailySQL = `
with ev as (
    select work_id,
           (occurred_at at time zone 'UTC')::date as day,
           count(*) filter (where event_type = 'work.view') as views,
           count(distinct visitor_key) filter (where event_type = 'work.view') as viewers,
           count(*) filter (where event_type = 'version.preview') as previews,
           count(*) filter (where event_type = 'version.install') as installs,
           count(distinct visitor_key) filter (where event_type = 'version.install') as installers
      from analytics_events
     where occurred_at >= $1 and occurred_at < $2
     group by 1, 2
),
fk as (
    select forked_from_work_id as work_id,
           (created_at at time zone 'UTC')::date as day,
           count(*) as forks
      from works
     where forked_from_work_id is not null and created_at >= $1 and created_at < $2
     group by 1, 2
),
lk as (
    select work_id, (created_at at time zone 'UTC')::date as day, count(*) as likes
      from likes where created_at >= $1 and created_at < $2
     group by 1, 2
),
bm as (
    select work_id, (created_at at time zone 'UTC')::date as day, count(*) as bookmarks
      from bookmarks where created_at >= $1 and created_at < $2
     group by 1, 2
),
iss as (
    select work_id, (created_at at time zone 'UTC')::date as day, count(*) as issues_opened
      from issues
     where deleted_at is null and hidden_at is null and created_at >= $1 and created_at < $2
     group by 1, 2
),
cm as (
    select i.work_id, (c.created_at at time zone 'UTC')::date as day, count(*) as comments
      from issue_comments c
      join issues i on i.id = c.issue_id
     where c.deleted_at is null and i.deleted_at is null and i.hidden_at is null
       and c.created_at >= $1 and c.created_at < $2
     group by 1, 2
),
base as (
    select work_id, day from ev
    union select work_id, day from fk
    union select work_id, day from lk
    union select work_id, day from bm
    union select work_id, day from iss
    union select work_id, day from cm
)
insert into work_stats_daily
    (work_id, day, views, viewers, previews, installs, installers,
     forks, likes, bookmarks, issues_opened, comments, updated_at)
select b.work_id, b.day,
       coalesce(ev.views, 0), coalesce(ev.viewers, 0), coalesce(ev.previews, 0),
       coalesce(ev.installs, 0), coalesce(ev.installers, 0),
       coalesce(fk.forks, 0), coalesce(lk.likes, 0), coalesce(bm.bookmarks, 0),
       coalesce(iss.issues_opened, 0), coalesce(cm.comments, 0), now()
  from base b
  left join ev on ev.work_id = b.work_id and ev.day = b.day
  left join fk on fk.work_id = b.work_id and fk.day = b.day
  left join lk on lk.work_id = b.work_id and lk.day = b.day
  left join bm on bm.work_id = b.work_id and bm.day = b.day
  left join iss on iss.work_id = b.work_id and iss.day = b.day
  left join cm on cm.work_id = b.work_id and cm.day = b.day
on conflict (work_id, day) do update set
    views = excluded.views, viewers = excluded.viewers, previews = excluded.previews,
    installs = excluded.installs, installers = excluded.installers,
    forks = excluded.forks, likes = excluded.likes, bookmarks = excluded.bookmarks,
    issues_opened = excluded.issues_opened, comments = excluded.comments, updated_at = now()`

// aggregateVersionDailySQL 版本级 views/installs/installers。
const aggregateVersionDailySQL = `
insert into work_version_stats_daily
    (work_id, version_id, day, views, installs, installers, updated_at)
select work_id, version_id, (occurred_at at time zone 'UTC')::date as day,
       count(*) filter (where event_type = 'work.view') as views,
       count(*) filter (where event_type = 'version.install') as installs,
       count(distinct visitor_key) filter (where event_type = 'version.install') as installers,
       now()
  from analytics_events
 where occurred_at >= $1 and occurred_at < $2 and version_id is not null
 group by 1, 2, 3
on conflict (work_id, version_id, day) do update set
    views = excluded.views, installs = excluded.installs,
    installers = excluded.installers, updated_at = now()`

// aggregateReferrerDailySQL 来源日聚合；非法旧值一律归为 direct，保证表约束不炸。
const aggregateReferrerDailySQL = `
insert into work_stats_daily_referrers (work_id, day, source, views, viewers, updated_at)
select work_id,
       (occurred_at at time zone 'UTC')::date as day,
       case
         when source in ('feed', 'search', 'user', 'direct') then source
         when source ~ '^external:[a-z0-9.-]{1,120}$' then source
         else 'direct'
       end as source,
       count(*) as views,
       count(distinct visitor_key) as viewers,
       now()
  from analytics_events
 where event_type = 'work.view' and occurred_at >= $1 and occurred_at < $2
 group by 1, 2, 3
on conflict (work_id, day, source) do update set
    views = excluded.views, viewers = excluded.viewers, updated_at = now()`

// driftRow 是快照内发现的一处累计计数差异。
type driftRow struct {
	WorkID   string
	OldViews int64
	OldInst  int64
	Views    int64
	Installs int64
}

// collectDrift 在聚合快照内计算 works 计数与日表+基线的差异。
// 期望值只使用快照内可见的日表与 baseline；并发事件造成的差异由 CAS 跳过。
func collectDrift(ctx context.Context, q db.Queryer) ([]driftRow, error) {
	rows, err := q.Query(ctx, `
		select w.id, w.view_count, w.install_count,
		       coalesce(b.views, 0) + coalesce(d.views, 0) as expected_views,
		       coalesce(b.installs, 0) + coalesce(d.installs, 0) as expected_installs
		  from works w
		  left join work_stats_baseline b on b.work_id = w.id
		  left join (
		        select work_id, sum(views) as views, sum(installs) as installs
		          from work_stats_daily group by work_id
		       ) d on d.work_id = w.id
		 where w.view_count <> coalesce(b.views, 0) + coalesce(d.views, 0)
		    or w.install_count <> coalesce(b.installs, 0) + coalesce(d.installs, 0)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []driftRow
	for rows.Next() {
		var r driftRow
		if err := rows.Scan(&r.WorkID, &r.OldViews, &r.OldInst, &r.Views, &r.Installs); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// applyDrift 在聚合事务提交后用独立的短事务对账：
// 仅当 works 计数仍等于聚合快照的旧值时才写入，否则视为期间有实时事件而跳过。
func applyDrift(ctx context.Context, store *db.Store, drift []driftRow) (applied, skipped int64, err error) {
	if len(drift) == 0 {
		return 0, 0, nil
	}
	for _, r := range drift {
		tag, uerr := store.Exec(ctx, `
			update works
			   set view_count = $2, install_count = $3
			 where id = $1 and view_count = $4 and install_count = $5`,
			r.WorkID, r.Views, r.Installs, r.OldViews, r.OldInst)
		if uerr != nil {
			return applied, skipped, fmt.Errorf("对账作品 %s 失败: %w", r.WorkID, uerr)
		}
		if tag.RowsAffected() == 1 {
			applied++
		} else {
			skipped++
		}
	}
	return applied, skipped, nil
}

// AggregateState 是 admin/健康检查可见的聚合状态（只含聚合信息，不含个体数据）。
type AggregateState struct {
	Status            string         `json:"status"`
	LastAggregatedDay *string        `json:"lastAggregatedDay"`
	LastRunAt         *time.Time     `json:"lastRunAt"`
	LastSuccessAt     *time.Time     `json:"lastSuccessAt"`
	LastError         string         `json:"lastError"`
	Detail            map[string]any `json:"detail,omitempty"`
}

// LoadState 读取 analytics_job_state 中某个 job 的状态；不存在返回零值。
func LoadState(ctx context.Context, q db.Queryer, job string) (AggregateState, error) {
	var (
		status  string
		lastDay *time.Time
		lastRun *time.Time
		lastOK  *time.Time
		lastErr string
		detail  []byte
	)
	err := q.QueryRow(ctx, `select status, last_aggregated_day, last_run_at, last_success_at,
		last_error, detail from analytics_job_state where job = $1`, job).
		Scan(&status, &lastDay, &lastRun, &lastOK, &lastErr, &detail)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return AggregateState{Status: "idle"}, nil
		}
		return AggregateState{}, err
	}
	st := AggregateState{Status: status, LastRunAt: lastRun, LastSuccessAt: lastOK, LastError: lastErr}
	if lastDay != nil {
		s := lastDay.UTC().Format("2006-01-02")
		st.LastAggregatedDay = &s
	}
	if len(detail) > 0 {
		_ = json.Unmarshal(detail, &st.Detail)
	}
	return st, nil
}

// recordAggregateSuccess 写入聚合成功状态。失败只由调用方忽略/记日志，不影响主流程。
func recordAggregateSuccess(ctx context.Context, store *db.Store, res Result, aggStart time.Time) error {
	detail, _ := json.Marshal(map[string]any{
		"lookbackStart":    dayString(res.StartDay),
		"lookbackEnd":      dayString(res.EndDay),
		"workRows":         res.WorkRows,
		"versionRows":      res.VersionRows,
		"referrerRows":     res.ReferrerRows,
		"driftCandidates":  res.DriftCandidates,
		"reconciledWorks":  res.ReconciledWorks,
		"reconcileSkipped": res.ReconcileSkipped,
		"aggStart":         aggStart.UTC().Format(time.RFC3339Nano),
		"startedAt":        res.StartedAt.UTC().Format(time.RFC3339Nano),
	})
	// 日聚合成功但对账失败时状态必须为 error：不能把不完整对账伪装成 ok。
	status, lastErr := "ok", ""
	if res.ReconcileError != "" {
		status, lastErr = "error", res.ReconcileError
		if len(lastErr) > 2000 {
			lastErr = lastErr[:2000]
		}
	}
	_, err := store.Exec(ctx, `
		insert into analytics_job_state
		    (job, status, last_aggregated_day, last_run_at, last_success_at, last_error, detail, updated_at)
		values ('aggregate', $4, $1, $2, $2, $5, $3::jsonb, now())
		on conflict (job) do update set
		    status = excluded.status, last_aggregated_day = excluded.last_aggregated_day,
		    last_run_at = excluded.last_run_at,
		    last_success_at = case when excluded.status = 'ok' then excluded.last_success_at else analytics_job_state.last_success_at end,
		    last_error = excluded.last_error, detail = excluded.detail, updated_at = now()`,
		utcDay(res.EndDay), res.FinishedAt, string(detail), status, lastErr)
	return err
}

// recordJobSkipped 记录“advisory lock 被其他实例持有”的跳过事件；不改 last_success_at。
func recordJobSkipped(ctx context.Context, store *db.Store, job string) error {
	if store == nil {
		return nil
	}
	_, err := store.Exec(ctx, `
		insert into analytics_job_state (job, status, last_run_at, detail, updated_at)
		values ($1, 'running', now(), jsonb_build_object('skipped', true, 'skippedAt', now()), now())
		on conflict (job) do update set
		    status = 'running', last_run_at = now(),
		    detail = coalesce(analytics_job_state.detail, '{}'::jsonb) || jsonb_build_object('skipped', true, 'skippedAt', now()),
		    updated_at = now()`, job)
	return err
}

// RecordError 记录作业失败状态；调用方应只记日志，不阻断主业务。
func RecordError(ctx context.Context, store *db.Store, job string, cause error) {
	if store == nil {
		return
	}
	msg := ""
	if cause != nil {
		msg = cause.Error()
	}
	if len(msg) > 2000 {
		msg = msg[:2000]
	}
	_, _ = store.Exec(ctx, `
		insert into analytics_job_state (job, status, last_run_at, last_error, updated_at)
		values ($1, 'error', now(), $2, now())
		on conflict (job) do update set
		    status = 'error', last_run_at = now(), last_error = excluded.last_error, updated_at = now()`,
		job, msg)
}
