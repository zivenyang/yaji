package stats

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/db"
)

// targetDays 返回本轮要处理的 UTC 日集合：
//   - 最近 EventRetentionDays 天（默认 30），覆盖关系表回填、隐藏/删除、迟到事件；
//   - analytics_events 中所有仍存续的事件日期（含 >30 天但尚未清理的边界数据）。
//
// 只按离散日期重算，绝不把 min..max 展开为连续区间，避免用已清理 raw 覆盖中间日。
func targetDays(ctx context.Context, q db.Queryer, now time.Time, opts Options) ([]time.Time, error) {
	today := utcDay(now)
	active := opts.EventRetentionDays
	if active < 30 {
		// 关系表/P2 存量回填至少覆盖 30 天，不能只跟 raw 保留期走。
		active = 30
	}
	if active > 90 {
		active = 90
	}
	days := map[string]time.Time{}
	for i := 0; i < active; i++ {
		d := today.AddDate(0, 0, -i)
		days[dayString(d)] = d
	}
	rows, err := q.Query(ctx, `select distinct (occurred_at at time zone 'UTC')::date as day from analytics_events`)
	if err != nil {
		return nil, fmt.Errorf("查询 raw 事件日期失败: %w", err)
	}
	for rows.Next() {
		var d time.Time
		if err := rows.Scan(&d); err != nil {
			rows.Close()
			return nil, err
		}
		days[dayString(d)] = utcDay(d)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	out := make([]time.Time, 0, len(days))
	for _, d := range days {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Before(out[j]) })
	return out, nil
}

// dayHasPartial 判断该日是否存在 raw 已被清理的 work/day 行。
func dayHasPartial(ctx context.Context, q db.Queryer, day time.Time) (bool, error) {
	var partial bool
	err := q.QueryRow(ctx, `select exists(select 1 from work_stats_daily where day=$1 and not raw_retained)`, day).Scan(&partial)
	return partial, err
}

// fullRebuildDay 删除并重建该日全部作品/版本/来源聚合（raw 完整时）。
func fullRebuildDay(ctx context.Context, q db.Queryer, day, runStartedAt time.Time) (workRows, versionRows, referrerRows int64, err error) {
	if _, err = q.Exec(ctx, `delete from work_stats_daily where day=$1`, day); err != nil {
		return
	}
	if _, err = q.Exec(ctx, `delete from work_version_stats_daily where day=$1`, day); err != nil {
		return
	}
	if _, err = q.Exec(ctx, `delete from work_stats_daily_referrers where day=$1`, day); err != nil {
		return
	}
	start := day
	end := day.AddDate(0, 0, 1)
	tag, err := q.Exec(ctx, aggregateWorkDailySQL, start, end, runStartedAt)
	if err != nil {
		return
	}
	workRows = tag.RowsAffected()
	tag, err = q.Exec(ctx, aggregateVersionDailySQL, start, end)
	if err != nil {
		return
	}
	versionRows = tag.RowsAffected()
	tag, err = q.Exec(ctx, aggregateReferrerDailySQL, start, end)
	if err != nil {
		return
	}
	referrerRows = tag.RowsAffected()
	return
}

// affectedWorkIDs 返回该日需要处理的 work（已有日表、raw 或关系表）。
func affectedWorkIDs(ctx context.Context, q db.Queryer, day time.Time) ([]string, error) {
	start := day
	end := day.AddDate(0, 0, 1)
	rows, err := q.Query(ctx, `
		select work_id from work_stats_daily where day=$1
		union select distinct work_id from analytics_events where occurred_at >= $2 and occurred_at < $3
		union select forked_from_work_id from works where forked_from_work_id is not null and created_at >= $2 and created_at < $3
		union select work_id from likes where created_at >= $2 and created_at < $3
		union select work_id from bookmarks where created_at >= $2 and created_at < $3
		union select work_id from issues where created_at >= $2 and created_at < $3
		union select i.work_id from issue_comments c join issues i on i.id=c.issue_id where c.created_at >= $2 and c.created_at < $3`,
		day, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if id != "" {
			ids = append(ids, id)
		}
	}
	return ids, rows.Err()
}

// rebuildPartialDay 处理包含 raw_retained=false 的日期：按 work 逐项处理，
// raw 完整的工作整日重建；raw 已被清理的工作只做增量 raw + 关系刷新。
func rebuildPartialDay(ctx context.Context, q db.Queryer, day, runStartedAt time.Time) (workRows, versionRows, referrerRows int64, err error) {
	ids, err := affectedWorkIDs(ctx, q, day)
	if err != nil {
		return
	}
	for _, workID := range ids {
		var rawRetained bool
		var covered time.Time
		err = q.QueryRow(ctx, `select raw_retained, covered_through from work_stats_daily where work_id=$1 and day=$2`, workID, day).
			Scan(&rawRetained, &covered)
		if errors.Is(err, pgx.ErrNoRows) {
			// 没有日表行：必须按 raw 完整处理（该行尚未被清理标记）。
			w, v, r, ferr := fullRebuildWorkDay(ctx, q, workID, day, runStartedAt)
			workRows += w
			versionRows += v
			referrerRows += r
			if ferr != nil {
				return workRows, versionRows, referrerRows, ferr
			}
			continue
		}
		if err != nil {
			return
		}
		if rawRetained {
			w, v, r, ferr := fullRebuildWorkDay(ctx, q, workID, day, runStartedAt)
			workRows += w
			versionRows += v
			referrerRows += r
			if ferr != nil {
				return workRows, versionRows, referrerRows, ferr
			}
			continue
		}
		v, r, ferr := incrementalWorkDay(ctx, q, workID, day, covered, runStartedAt)
		versionRows += v
		referrerRows += r
		if ferr != nil {
			return workRows, versionRows, referrerRows, ferr
		}
		workRows++
	}
	return
}

// fullRebuildWorkDay 只重建一个 work/day（raw 完整）。
func fullRebuildWorkDay(ctx context.Context, q db.Queryer, workID string, day, runStartedAt time.Time) (workRows, versionRows, referrerRows int64, err error) {
	if _, err = q.Exec(ctx, `delete from work_stats_daily where work_id=$1 and day=$2`, workID, day); err != nil {
		return
	}
	if _, err = q.Exec(ctx, `delete from work_version_stats_daily where work_id=$1 and day=$2`, workID, day); err != nil {
		return
	}
	if _, err = q.Exec(ctx, `delete from work_stats_daily_referrers where work_id=$1 and day=$2`, workID, day); err != nil {
		return
	}
	start, end := day, day.AddDate(0, 0, 1)
	tag, err := q.Exec(ctx, rebuildWorkDaySQL, workID, day, start, end, runStartedAt)
	if err != nil {
		return
	}
	workRows = tag.RowsAffected()
	tag, err = q.Exec(ctx, rebuildVersionDaySQL, workID, day, start, end)
	if err != nil {
		return
	}
	versionRows = tag.RowsAffected()
	tag, err = q.Exec(ctx, rebuildReferrerDaySQL, workID, day, start, end)
	if err != nil {
		return
	}
	referrerRows = tag.RowsAffected()
	return
}

// incrementalWorkDay 在 raw_retained=false 的工作日上：
//   - raw 只并入 covered_through 之后的新事件（避免重复计入已清理的历史事件）；
//   - 关系表计数按当前状态刷新（隐藏/删除/移动可收敛）；
//   - 版本/来源表只增加新 raw 事件。
func incrementalWorkDay(ctx context.Context, q db.Queryer, workID string, day, covered, runStartedAt time.Time) (versionRows, referrerRows int64, err error) {
	start, end := day, day.AddDate(0, 0, 1)
	var views, viewers, previews, installs, installers int64
	if err = q.QueryRow(ctx, `
		select count(*) filter (where event_type='work.view'),
		       count(distinct visitor_key) filter (where event_type='work.view'),
		       count(*) filter (where event_type='version.preview'),
		       count(*) filter (where event_type='version.install'),
		       count(distinct visitor_key) filter (where event_type='version.install')
		  from analytics_events
		 where work_id=$1 and occurred_at >= $2 and occurred_at < $3 and recorded_at > $4`,
		workID, start, end, covered).Scan(&views, &viewers, &previews, &installs, &installers); err != nil {
		return
	}
	var forks, likes, bookmarks, issuesOpened, comments int64
	if err = q.QueryRow(ctx, `
		select
		  (select count(*) from works where forked_from_work_id=$1 and created_at >= $2 and created_at < $3),
		  (select count(*) from likes where work_id=$1 and created_at >= $2 and created_at < $3),
		  (select count(*) from bookmarks where work_id=$1 and created_at >= $2 and created_at < $3),
		  (select count(*) from issues where work_id=$1 and deleted_at is null and hidden_at is null and created_at >= $2 and created_at < $3),
		  (select count(*) from issue_comments c join issues i on i.id=c.issue_id
		    where i.work_id=$1 and c.deleted_at is null and i.deleted_at is null and i.hidden_at is null
		      and c.created_at >= $2 and c.created_at < $3)`,
		workID, start, end).Scan(&forks, &likes, &bookmarks, &issuesOpened, &comments); err != nil {
		return
	}
	if _, err = q.Exec(ctx, `
		update work_stats_daily set
		    views = views + $3, viewers = viewers + $4, previews = previews + $5,
		    installs = installs + $6, installers = installers + $7,
		    forks = $8, likes = $9, bookmarks = $10, issues_opened = $11, comments = $12,
		    covered_through = $13, updated_at = now()
		 where work_id=$1 and day=$2`,
		workID, day, views, viewers, previews, installs, installers,
		forks, likes, bookmarks, issuesOpened, comments, runStartedAt); err != nil {
		return
	}
	tag, err := q.Exec(ctx, incrementalVersionSQL, workID, day, start, end, covered)
	if err != nil {
		return
	}
	versionRows = tag.RowsAffected()
	tag, err = q.Exec(ctx, incrementalReferrerSQL, workID, day, start, end, covered)
	if err != nil {
		return
	}
	referrerRows = tag.RowsAffected()
	return
}

const rebuildWorkDaySQL = `
with ev as (
    select
      count(*) filter (where event_type='work.view') as views,
      count(distinct visitor_key) filter (where event_type='work.view') as viewers,
      count(*) filter (where event_type='version.preview') as previews,
      count(*) filter (where event_type='version.install') as installs,
      count(distinct visitor_key) filter (where event_type='version.install') as installers
      from analytics_events where work_id=$1 and occurred_at >= $3 and occurred_at < $4
),
fk as (select count(*) as n from works where forked_from_work_id=$1 and created_at >= $3 and created_at < $4),
lk as (select count(*) as n from likes where work_id=$1 and created_at >= $3 and created_at < $4),
bm as (select count(*) as n from bookmarks where work_id=$1 and created_at >= $3 and created_at < $4),
iss as (select count(*) as n from issues where work_id=$1 and deleted_at is null and hidden_at is null and created_at >= $3 and created_at < $4),
cm as (select count(*) as n from issue_comments c join issues i on i.id=c.issue_id
       where i.work_id=$1 and c.deleted_at is null and i.deleted_at is null and i.hidden_at is null
         and c.created_at >= $3 and c.created_at < $4)
insert into work_stats_daily
  (work_id, day, views, viewers, previews, installs, installers, forks, likes, bookmarks,
   issues_opened, comments, raw_retained, covered_through, updated_at)
select $1, $2::date, ev.views, ev.viewers, ev.previews, ev.installs, ev.installers,
       fk.n, lk.n, bm.n, iss.n, cm.n, true, $5, now()
  from ev, fk, lk, bm, iss, cm`

const rebuildVersionDaySQL = `
insert into work_version_stats_daily (work_id, version_id, day, views, installs, installers, updated_at)
select work_id, version_id, $2::date,
       count(*) filter (where event_type='work.view'),
       count(*) filter (where event_type='version.install'),
       count(distinct visitor_key) filter (where event_type='version.install'),
       now()
  from analytics_events
 where work_id=$1 and occurred_at >= $3 and occurred_at < $4 and version_id is not null
 group by 1,2
on conflict (work_id, version_id, day) do update set
    views=excluded.views, installs=excluded.installs, installers=excluded.installers, updated_at=now()`

const rebuildReferrerDaySQL = `
insert into work_stats_daily_referrers (work_id, day, source, views, viewers, updated_at)
select work_id, $2::date,
       case when source in ('feed','search','user','direct') then source
            when source ~ '^external:[a-z0-9.-]{1,120}$' and source !~ '^external:[0-9.]+$' then source
            else 'direct' end,
       count(*), count(distinct visitor_key), now()
  from analytics_events
 where work_id=$1 and event_type='work.view' and occurred_at >= $3 and occurred_at < $4
 group by 1,2,3
on conflict (work_id, day, source) do update set
    views=work_stats_daily_referrers.views+excluded.views,
    viewers=work_stats_daily_referrers.viewers+excluded.viewers, updated_at=now()`

const incrementalVersionSQL = `
insert into work_version_stats_daily (work_id, version_id, day, views, installs, installers, updated_at)
select work_id, version_id, $2::date,
       count(*) filter (where event_type='work.view'),
       count(*) filter (where event_type='version.install'),
       count(distinct visitor_key) filter (where event_type='version.install'),
       now()
  from analytics_events
 where work_id=$1 and occurred_at >= $3 and occurred_at < $4 and recorded_at > $5 and version_id is not null
 group by 1,2
on conflict (work_id, version_id, day) do update set
    views=work_version_stats_daily.views+excluded.views,
    installs=work_version_stats_daily.installs+excluded.installs,
    installers=work_version_stats_daily.installers+excluded.installers, updated_at=now()`

const incrementalReferrerSQL = `
insert into work_stats_daily_referrers (work_id, day, source, views, viewers, updated_at)
select work_id, $2::date,
       case when source in ('feed','search','user','direct') then source
            when source ~ '^external:[a-z0-9.-]{1,120}$' and source !~ '^external:[0-9.]+$' then source
            else 'direct' end,
       count(*), count(distinct visitor_key), now()
  from analytics_events
 where work_id=$1 and event_type='work.view' and occurred_at >= $3 and occurred_at < $4 and recorded_at > $5
 group by 1,2,3
on conflict (work_id, day, source) do update set
    views=work_stats_daily_referrers.views+excluded.views,
    viewers=work_stats_daily_referrers.viewers+excluded.viewers, updated_at=now()`
