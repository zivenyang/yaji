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

// utcDay 返回 t 所在 UTC 自然日的零时。
func utcDay(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// dayString 返回 UTC 日期（YYYY-MM-DD）。
func dayString(t time.Time) string { return utcDay(t).Format("2006-01-02") }

// Aggregate 重算活跃窗口与仍存续 raw 事件的离散 UTC 日期，并对账 works 累计计数。
//
// 关键不变量：
//   - 只处理 targetDays 的离散日期，绝不按 min..max 展开，避免用已清理 raw 覆盖中间日；
//   - raw_retained=true 的 work/day 整日重建；false 的只并入 covered_through 后的新事件
//     并刷新关系表计数（见 aggregate_days.go）；
//   - 日表、版本/来源表与 job 成功水位在同一个事务提交；状态写失败则整体回滚。
func Aggregate(ctx context.Context, store *db.Store, now time.Time, opts Options) (Result, error) {
	if store == nil {
		return Result{}, errors.New("stats: nil store")
	}
	opts = opts.normalized()
	if err := validateRetention(opts); err != nil {
		return Result{}, err
	}
	now = now.UTC()
	runStartedAt := time.Now().UTC()
	res := Result{StartedAt: runStartedAt}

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
	var aggStart time.Time
	if err := tx.QueryRow(ctx, `select clock_timestamp()`).Scan(&aggStart); err != nil {
		return res, fmt.Errorf("读取聚合时间失败: %w", err)
	}
	targets, err := targetDays(ctx, tx, now, opts)
	if err != nil {
		return res, err
	}
	if len(targets) > 0 {
		res.StartDay, res.EndDay = targets[0], targets[len(targets)-1]
	} else {
		today := utcDay(now)
		res.StartDay, res.EndDay = today, today
	}
	for _, day := range targets {
		partial, perr := dayHasPartial(ctx, tx, day)
		if perr != nil {
			return res, fmt.Errorf("读取日聚合覆盖状态失败: %w", perr)
		}
		var w, v, r int64
		if partial {
			w, v, r, err = rebuildPartialDay(ctx, tx, day, runStartedAt)
		} else {
			w, v, r, err = fullRebuildDay(ctx, tx, day, runStartedAt)
		}
		if err != nil {
			return res, fmt.Errorf("重算 %s 失败: %w", dayString(day), err)
		}
		res.WorkRows += w
		res.VersionRows += v
		res.ReferrerRows += r
	}
	drift, err := collectDrift(ctx, tx)
	if err != nil {
		return res, fmt.Errorf("读取计数对账差异失败: %w", err)
	}
	res.DriftCandidates = int64(len(drift))
	res.FinishedAt = time.Now().UTC()

	// A7：日聚合与成功水位同事务提交；状态写失败则整轮回滚，不能出现“数据已发布但状态 idle”。
	if err := recordAggregateSuccessTx(ctx, tx, res, aggStart); err != nil {
		return res, fmt.Errorf("写入聚合作业状态失败（已回滚日聚合）: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return res, fmt.Errorf("提交聚合事务失败: %w", err)
	}

	// 对账是提交后的 works 精准 CAS；失败只把状态降级为 error，不回滚已发布日表。
	applied, skipped, rerr := applyDrift(ctx, store, drift)
	res.ReconciledWorks, res.ReconcileSkipped = applied, skipped
	if rerr != nil {
		res.ReconcileError = rerr.Error()
		_ = recordAggregateReconcileError(ctx, store, rerr)
		return res, fmt.Errorf("对账失败（数据已提交，状态已降级，下一轮重试）: %w", rerr)
	}
	if applied+skipped > 0 {
		_ = updateAggregateReconcileDetail(ctx, store, res)
	}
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
     forks, likes, bookmarks, issues_opened, comments, raw_retained, covered_through, updated_at)
select b.work_id, b.day,
       coalesce(ev.views, 0), coalesce(ev.viewers, 0), coalesce(ev.previews, 0),
       coalesce(ev.installs, 0), coalesce(ev.installers, 0),
       coalesce(fk.forks, 0), coalesce(lk.likes, 0), coalesce(bm.bookmarks, 0),
       coalesce(iss.issues_opened, 0), coalesce(cm.comments, 0), true, $3, now()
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
    issues_opened = excluded.issues_opened, comments = excluded.comments,
    raw_retained = true, covered_through = excluded.covered_through, updated_at = now()`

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
         when source ~ '^external:[a-z0-9.-]{1,120}$' and source !~ '^external:[0-9.]+$' then source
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
func aggregateDetail(res Result, aggStart time.Time) map[string]any {
	return map[string]any{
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
	}
}

// recordAggregateSuccessTx 在聚合事务内写成功水位；失败必须回滚日表，避免数据已发布但状态 idle。
func recordAggregateSuccessTx(ctx context.Context, q db.Queryer, res Result, aggStart time.Time) error {
	detail, _ := json.Marshal(aggregateDetail(res, aggStart))
	_, err := q.Exec(ctx, `
		insert into analytics_job_state
		    (job, status, last_aggregated_day, last_run_at, last_success_at, last_error, detail, updated_at)
		values ('aggregate', 'ok', $1, $2, $2, '', $3::jsonb, now())
		on conflict (job) do update set
		    status = 'ok', last_aggregated_day = excluded.last_aggregated_day,
		    last_run_at = excluded.last_run_at, last_success_at = excluded.last_success_at,
		    last_error = '', detail = excluded.detail, updated_at = now()`,
		utcDay(res.EndDay), res.FinishedAt, string(detail))
	return err
}

// recordAggregateReconcileError 在对账失败时把作业状态降级；日表/成功水位已提交，不回滚。
func recordAggregateReconcileError(ctx context.Context, store *db.Store, cause error) error {
	msg := ""
	if cause != nil {
		msg = cause.Error()
	}
	if len(msg) > 2000 {
		msg = msg[:2000]
	}
	_, err := store.Exec(ctx, `
		update analytics_job_state set status='error', last_error=$1, updated_at=now()
		 where job='aggregate'`, msg)
	return err
}

// updateAggregateReconcileDetail 把对账结果并入状态 detail（不改变成功水位/状态）。
func updateAggregateReconcileDetail(ctx context.Context, store *db.Store, res Result) error {
	detail, _ := json.Marshal(map[string]any{
		"reconciledWorks":  res.ReconciledWorks,
		"reconcileSkipped": res.ReconcileSkipped,
		"reconcileError":   res.ReconcileError,
		"finishedAt":       res.FinishedAt.UTC().Format(time.RFC3339Nano),
	})
	_, err := store.Exec(ctx, `
		update analytics_job_state
		   set detail = coalesce(detail, '{}'::jsonb) || $1::jsonb, updated_at=now()
		 where job='aggregate'`, string(detail))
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
		    last_run_at = now(),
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
