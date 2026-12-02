package stats_test

// P3 统计聚合集成测试：需要 YAJI_TEST_DATABASE_URL（缺失时跳过，不冒充通过）。
//
// 覆盖：日聚合指标/版本/来源、幂等重跑、迟到事件回算、works 累计计数对账、
// 24 个月日表清理并入 baseline、30 天原始事件/去重清理 dry-run 与执行。

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"yaji/internal/db"
	"yaji/internal/stats"
)

func testStore(t *testing.T) *db.Store {
	t.Helper()
	url := os.Getenv("YAJI_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("未设置 YAJI_TEST_DATABASE_URL；统计集成测试跳过")
	}
	ctx := context.Background()
	store, err := db.Open(ctx, url)
	if err != nil {
		t.Fatalf("连接测试库失败: %v", err)
	}
	t.Cleanup(store.Close)
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatalf("执行迁移失败: %v", err)
	}
	return store
}

func mustExec(t *testing.T, store *db.Store, sql string, args ...any) {
	t.Helper()
	if _, err := store.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("执行 SQL 失败: %v\nSQL: %s", err, sql)
	}
}

func TestAggregateAndReconcile(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	unique := fmt.Sprintf("%d", time.Now().UnixNano())
	userID := "usr_p3_" + unique
	workID := "wk_p3_" + unique
	versionID := "ver_p3_" + unique
	forkID := "wk_p3_fork_" + unique
	day := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	eventAt := day.Add(10 * time.Hour)
	now := day.Add(12 * time.Hour)

	mustExec(t, store, `delete from analytics_job_state`)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `delete from works where id = any($1)`, []string{workID, forkID})
		_, _ = store.Exec(context.Background(), `delete from users where id=$1`, userID)
		_, _ = store.Exec(context.Background(), `delete from analytics_job_state`)
	})
	mustExec(t, store, `insert into users (id, username, display_name, password_hash, role, status, created_at, updated_at)
		values ($1,$2,'P3 统计测试','x','member','active',now(),now())`, userID, "p3_"+unique)
	mustExec(t, store, `insert into works (id, owner_id, title, visibility, slug, created_at, updated_at)
		values ($1,$2,'P3 统计作品','public',$3,now(),now())`, workID, userID, "p3-"+unique)
	mustExec(t, store, `insert into works (id, owner_id, title, visibility, slug, forked_from_work_id, created_at, updated_at)
		values ($1,$2,'P3 Fork 作品','private',$3,$4,now(),now())`, forkID, userID, "p3-fork-"+unique, workID)
	mustExec(t, store, `insert into work_versions (id, work_id, semver, status, digest, created_at)
		values ($1,$2,'1.0.0','published','sha256:test',now())`, versionID, workID)

	// 浏览：3 次（visitor A/B/A），来源 feed/feed/search；预览 1；安装 2（A/B）。
	events := []struct {
		id, typ, visitor, version, source string
	}{
		{"evt_p3_a1_" + unique, "work.view", "visitor-a", versionID, "feed"},
		{"evt_p3_a2_" + unique, "work.view", "visitor-a", versionID, "feed"},
		{"evt_p3_b1_" + unique, "work.view", "visitor-b", versionID, "search"},
		{"evt_p3_p1_" + unique, "version.preview", "visitor-a", versionID, "preview"},
		{"evt_p3_i1_" + unique, "version.install", "visitor-a", versionID, "download"},
		{"evt_p3_i2_" + unique, "version.install", "visitor-b", versionID, "download"},
	}
	for _, ev := range events {
		mustExec(t, store, `insert into analytics_events
			(id, work_id, version_id, event_type, visitor_key, source, occurred_at, recorded_at)
			values ($1,$2,$3,$4,$5,$6,$7,$7)`,
			ev.id, workID, ev.version, ev.typ, ev.visitor, ev.source, eventAt)
	}
	// 关系表：like/bookmark/fork（works 表）/issue/comment；hidden/deleted 不计。
	mustExec(t, store, `insert into likes (user_id, work_id, created_at) values ($1,$2,$3)`, userID, workID, eventAt)
	mustExec(t, store, `insert into bookmarks (user_id, work_id, created_at) values ($1,$2,$3)`, userID, workID, eventAt)
	issueID := "iss_p3_" + unique
	mustExec(t, store, `insert into issues (id, work_id, number, author_id, title, body, visibility, created_at, updated_at)
		values ($1,$2,1,$3,'公开 Issue','body','public',$4,$4)`, issueID, workID, userID, eventAt)
	mustExec(t, store, `insert into issues (id, work_id, number, author_id, title, body, visibility, hidden_at, created_at, updated_at)
		values ($1,$2,2,$3,'隐藏 Issue','body','public',$4,$4,$4)`, "iss_p3_hidden_"+unique, workID, userID, eventAt)
	mustExec(t, store, `insert into issue_comments (id, issue_id, author_id, body, created_at)
		values ($1,$2,$3,'评论',$4)`, "cmt_p3_"+unique, issueID, userID, eventAt)
	mustExec(t, store, `insert into issue_comments (id, issue_id, author_id, body, created_at)
		values ($1,$2,$3,'已删评论',$4)`, "cmt_p3_del_"+unique, issueID, userID, eventAt)
	mustExec(t, store, `update issue_comments set deleted_at=now() where id=$1`, "cmt_p3_del_"+unique)

	opts := stats.Options{LookbackDays: 7, EventRetentionDays: 30, AggregateRetentionMonths: 24}
	res, err := stats.Aggregate(ctx, store, now, opts)
	if err != nil {
		t.Fatalf("首次聚合失败: %v", err)
	}
	if res.Skipped {
		t.Fatalf("不应跳过聚合")
	}

	var views, viewers, previews, installs, installers, forks, likes, bookmarks, issues, comments int64
	if err := store.QueryRow(ctx, `select views, viewers, previews, installs, installers,
		forks, likes, bookmarks, issues_opened, comments
		from work_stats_daily where work_id=$1 and day=$2`, workID, day).
		Scan(&views, &viewers, &previews, &installs, &installers, &forks, &likes, &bookmarks, &issues, &comments); err != nil {
		t.Fatalf("读取作品日聚合失败: %v", err)
	}
	if views != 3 || viewers != 2 || previews != 1 || installs != 2 || installers != 2 {
		t.Fatalf("作品日聚合指标错误: views=%d viewers=%d previews=%d installs=%d installers=%d",
			views, viewers, previews, installs, installers)
	}
	if forks != 1 || likes != 1 || bookmarks != 1 || issues != 1 || comments != 1 {
		t.Fatalf("关系表日聚合错误: forks=%d likes=%d bookmarks=%d issues=%d comments=%d",
			forks, likes, bookmarks, issues, comments)
	}

	var vViews, vInstalls, vInstallers int64
	if err := store.QueryRow(ctx, `select views, installs, installers from work_version_stats_daily
		where work_id=$1 and version_id=$2 and day=$3`, workID, versionID, day).
		Scan(&vViews, &vInstalls, &vInstallers); err != nil {
		t.Fatalf("读取版本日聚合失败: %v", err)
	}
	if vViews != 3 || vInstalls != 2 || vInstallers != 2 {
		t.Fatalf("版本日聚合错误: views=%d installs=%d installers=%d", vViews, vInstalls, vInstallers)
	}
	var refFeed, refSearch int64
	if err := store.QueryRow(ctx, `select coalesce(sum(views) filter (where source='feed'),0),
		coalesce(sum(views) filter (where source='search'),0)
		from work_stats_daily_referrers where work_id=$1 and day=$2`, workID, day).
		Scan(&refFeed, &refSearch); err != nil {
		t.Fatalf("读取来源聚合失败: %v", err)
	}
	if refFeed != 2 || refSearch != 1 {
		t.Fatalf("来源日聚合错误: feed=%d search=%d", refFeed, refSearch)
	}

	// 对账：事件由测试直接写入，works 计数器初始 0，聚合后应校正为日表合计。
	var wViews, wInstalls int64
	if err := store.QueryRow(ctx, `select view_count, install_count from works where id=$1`, workID).
		Scan(&wViews, &wInstalls); err != nil {
		t.Fatalf("读取作品累计计数失败: %v", err)
	}
	if wViews != 3 || wInstalls != 2 {
		t.Fatalf("works 累计计数未对账: views=%d installs=%d", wViews, wInstalls)
	}

	// 幂等重跑：值不变。
	if _, err := stats.Aggregate(ctx, store, now, opts); err != nil {
		t.Fatalf("重复聚合失败: %v", err)
	}
	if err := store.QueryRow(ctx, `select views, previews from work_stats_daily where work_id=$1 and day=$2`,
		workID, day).Scan(&views, &previews); err != nil {
		t.Fatalf("重复聚合读取失败: %v", err)
	}
	if views != 3 || previews != 1 {
		t.Fatalf("重复聚合应幂等: views=%d previews=%d", views, previews)
	}

	// 迟到事件：当天更晚写入（recorded_at 晚于上次聚合开始），下一次运行应回算该日并校正累计数。
	lateAt := time.Now().UTC()
	mustExec(t, store, `insert into analytics_events
		(id, work_id, version_id, event_type, visitor_key, source, occurred_at, recorded_at)
		values ($1,$2,$3,'work.view','visitor-c','direct',$4,$5)`,
		"evt_p3_late_"+unique, workID, versionID, eventAt, lateAt)
	if _, err := stats.Aggregate(ctx, store, now.Add(5*time.Minute), opts); err != nil {
		t.Fatalf("迟到事件回算失败: %v", err)
	}
	if err := store.QueryRow(ctx, `select views from work_stats_daily where work_id=$1 and day=$2`,
		workID, day).Scan(&views); err != nil {
		t.Fatalf("迟到事件读取失败: %v", err)
	}
	if views != 4 {
		t.Fatalf("迟到事件应回算为 4，实际 %d", views)
	}
	if err := store.QueryRow(ctx, `select view_count from works where id=$1`, workID).Scan(&wViews); err != nil {
		t.Fatalf("迟到事件对账读取失败: %v", err)
	}
	if wViews != 4 {
		t.Fatalf("迟到事件后累计计数应校正为 4，实际 %d", wViews)
	}
}

func TestCleanupRetentionAndBaseline(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	unique := fmt.Sprintf("%d", time.Now().UnixNano())
	userID := "usr_p3c_" + unique
	workID := "wk_p3c_" + unique
	versionID := "ver_p3c_" + unique
	now := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	oldDay := now.AddDate(-2, 0, -5) // 24 个月 + 5 天前
	oldEventDay := now.AddDate(0, 0, -40)

	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `delete from works where id=$1`, workID)
		_, _ = store.Exec(context.Background(), `delete from users where id=$1`, userID)
	})
	mustExec(t, store, `insert into users (id, username, display_name, password_hash, role, status, created_at, updated_at)
		values ($1,$2,'P3 清理测试','x','member','active',now(),now())`, userID, "p3c_"+unique)
	mustExec(t, store, `insert into works (id, owner_id, title, visibility, slug, view_count, created_at, updated_at)
		values ($1,$2,'P3 清理作品','public',$3,7,now(),now())`, workID, userID, "p3c-"+unique)
	mustExec(t, store, `insert into work_versions (id, work_id, semver, status, digest, created_at)
		values ($1,$2,'1.0.0','published','sha256:test',now())`, versionID, workID)
	mustExec(t, store, `insert into work_stats_baseline (work_id, views, installs, captured_at, updated_at)
		values ($1,0,0,now(),now())`, workID)
	mustExec(t, store, `insert into work_stats_daily (work_id, day, views, installs) values ($1,$2,7,0)`,
		workID, oldDay)
	mustExec(t, store, `insert into work_version_stats_daily (work_id, version_id, day, views) values ($1,$2,$3,7)`,
		workID, versionID, oldDay)
	mustExec(t, store, `insert into work_stats_daily_referrers (work_id, day, source, views) values ($1,$2,'feed',7)`,
		workID, oldDay)
	// 40 天前的原始事件：其日期已有日表行，才允许被清理。
	mustExec(t, store, `insert into work_stats_daily (work_id, day, views) values ($1,$2,1)`,
		workID, oldEventDay)
	mustExec(t, store, `insert into analytics_events
		(id, work_id, event_type, visitor_key, source, occurred_at, recorded_at)
		values ($1,$2,'work.view','k','direct',$3,$3)`, "evt_p3c_"+unique, workID, oldEventDay)
	mustExec(t, store, `insert into analytics_seen (visitor_key, work_id, event_type, version_id, bucket_key, bucket_date)
		values ('k',$1,'work.view','',$2,$3)`, workID,
		oldEventDay.Format("2006-01-02")+"T00:00", oldEventDay)
	// >24 个月：有日表行的事件可删；没有日表行、从未聚合的事件必须保留。
	mustExec(t, store, `insert into analytics_events
		(id, work_id, event_type, visitor_key, source, occurred_at, recorded_at)
		values ($1,$2,'work.view','old-aggregated','direct',$3,$3)`, "evt_p3c_old_"+unique, workID, oldDay)
	orphanDay := now.AddDate(-2, 0, -3)
	mustExec(t, store, `insert into analytics_events
		(id, work_id, event_type, visitor_key, source, occurred_at, recorded_at)
		values ($1,$2,'work.view','orphan','direct',$3,$3)`, "evt_p3c_orphan_"+unique, workID, orphanDay)

	opts := stats.Options{LookbackDays: 7, EventRetentionDays: 30, AggregateRetentionMonths: 24}
	dry, err := stats.Cleanup(ctx, store, now, opts, true)
	if err != nil {
		t.Fatalf("清理 dry-run 失败: %v", err)
	}
	if !dry.DryRun || dry.WorkDailyRows == 0 || dry.EventsDeleted == 0 || dry.SeenDeleted == 0 {
		t.Fatalf("dry-run 统计不合理: %+v", dry)
	}
	var still int
	if err := store.QueryRow(ctx, `select count(*) from work_stats_daily where work_id=$1 and day=$2`,
		workID, oldDay).Scan(&still); err != nil || still != 1 {
		t.Fatalf("dry-run 不应删除日表: count=%d err=%v", still, err)
	}

	res, err := stats.Cleanup(ctx, store, now, opts, false)
	if err != nil {
		t.Fatalf("清理失败: %v", err)
	}
	if res.WorkDailyRows == 0 || res.EventsDeleted == 0 || res.SeenDeleted != 1 {
		t.Fatalf("清理结果不合理（seenDeleted 必须为 1）: %+v", res)
	}
	if err := store.QueryRow(ctx, `select count(*) from work_stats_daily where work_id=$1 and day=$2`,
		workID, oldDay).Scan(&still); err != nil || still != 0 {
		t.Fatalf("24 个月前日表应删除: count=%d err=%v", still, err)
	}
	var baselineViews int64
	if err := store.QueryRow(ctx, `select views from work_stats_baseline where work_id=$1`, workID).Scan(&baselineViews); err != nil {
		t.Fatalf("读取 baseline 失败: %v", err)
	}
	if baselineViews != 7 {
		t.Fatalf("删除前应把 7 次浏览并入 baseline，实际 %d", baselineViews)
	}
	var wViews int64
	if err := store.QueryRow(ctx, `select view_count from works where id=$1`, workID).Scan(&wViews); err != nil || wViews != 7 {
		t.Fatalf("清理不应改变 works 累计计数: views=%d err=%v", wViews, err)
	}
	var evtCount, seenCount, orphanCount, oldAggregatedCount int
	if err := store.QueryRow(ctx, `select count(*) from analytics_events where work_id=$1`, workID).Scan(&evtCount); err != nil {
		t.Fatalf("读取事件数失败: %v", err)
	}
	if err := store.QueryRow(ctx, `select count(*) from analytics_seen where work_id=$1`, workID).Scan(&seenCount); err != nil {
		t.Fatalf("读取去重数失败: %v", err)
	}
	if err := store.QueryRow(ctx, `select count(*) from analytics_events where id=$1`, "evt_p3c_orphan_"+unique).Scan(&orphanCount); err != nil {
		t.Fatalf("读取孤儿事件失败: %v", err)
	}
	if err := store.QueryRow(ctx, `select count(*) from analytics_events where id=$1`, "evt_p3c_old_"+unique).Scan(&oldAggregatedCount); err != nil {
		t.Fatalf("读取已聚合旧事件失败: %v", err)
	}
	if evtCount != 1 || seenCount != 0 || orphanCount != 1 || oldAggregatedCount != 0 {
		t.Fatalf("清理边界错误: events=%d seen=%d orphan=%d oldAggregated=%d", evtCount, seenCount, orphanCount, oldAggregatedCount)
	}
}

func TestAggregateMultiDayBackfillAndLateWatermark(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	unique := fmt.Sprintf("%d", time.Now().UnixNano())
	userID := "usr_p3w_" + unique
	workID := "wk_p3w_" + unique
	versionID := "ver_p3w_" + unique
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	oldDay := today.AddDate(0, 0, -10)

	mustExec(t, store, `delete from analytics_job_state`)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `delete from works where id=$1`, workID)
		_, _ = store.Exec(context.Background(), `delete from users where id=$1`, userID)
		_, _ = store.Exec(context.Background(), `delete from analytics_job_state`)
	})
	mustExec(t, store, `insert into users (id, username, display_name, password_hash, role, status, created_at, updated_at)
		values ($1,$2,'P3 回填测试','x','member','active',now(),now())`, userID, "p3w_"+unique)
	mustExec(t, store, `insert into works (id, owner_id, title, visibility, slug, created_at, updated_at)
		values ($1,$2,'P3 回填作品','public',$3,now(),now())`, workID, userID, "p3w-"+unique)
	mustExec(t, store, `insert into work_versions (id, work_id, semver, status, digest, created_at)
		values ($1,$2,'1.0.0','published','sha256:test',now())`, versionID, workID)

	// 首轮：两个缺失日期（3 天前、5 天前）必须一次回填；10 天前作为 watermark 用例的既有日表。
	for i, day := range []time.Time{today.AddDate(0, 0, -3), today.AddDate(0, 0, -5), oldDay} {
		mustExec(t, store, `insert into analytics_events
			(id, work_id, version_id, event_type, visitor_key, source, occurred_at, recorded_at)
			values ($1,$2,$3,'work.view',$4,'feed',$5,$5)`,
			fmt.Sprintf("evt_p3w_%d_%s", i, unique), workID, versionID, "k"+fmt.Sprint(i), day.Add(10*time.Hour))
	}
	opts := stats.Options{LookbackDays: 7, EventRetentionDays: 30, AggregateRetentionMonths: 24}
	if _, err := stats.Aggregate(ctx, store, now, opts); err != nil {
		t.Fatalf("首轮回填聚合失败: %v", err)
	}
	for _, day := range []time.Time{today.AddDate(0, 0, -3), today.AddDate(0, 0, -5), oldDay} {
		var n int64
		if err := store.QueryRow(ctx, `select views from work_stats_daily where work_id=$1 and day=$2`, workID, day).
			Scan(&n); err != nil || n != 1 {
			t.Fatalf("首轮应回填 %s: views=%d err=%v", day.Format("2006-01-02"), n, err)
		}
	}

	// watermark-only：日表已有 oldDay 行，事件日期早于 lookback 且日期不再缺失；
	// 只有 recorded_at 晚于上次聚合开始才会触发整日重算。
	time.Sleep(5 * time.Millisecond)
	mustExec(t, store, `insert into analytics_events
		(id, work_id, version_id, event_type, visitor_key, source, occurred_at, recorded_at)
		values ($1,$2,$3,'work.view','late-watermark','search',$4,now())`,
		"evt_p3w_late_"+unique, workID, versionID, oldDay.Add(11*time.Hour))
	if _, err := stats.Aggregate(ctx, store, now, opts); err != nil {
		t.Fatalf("watermark 聚合失败: %v", err)
	}
	var views int64
	if err := store.QueryRow(ctx, `select views from work_stats_daily where work_id=$1 and day=$2`, workID, oldDay).
		Scan(&views); err != nil || views != 2 {
		t.Fatalf("watermark-only 迟到事件应回算 oldDay 为 2: views=%d err=%v", views, err)
	}
	var wViews int64
	if err := store.QueryRow(ctx, `select view_count from works where id=$1`, workID).Scan(&wViews); err != nil || wViews != 4 {
		t.Fatalf("works 累计计数应校正为 4: views=%d err=%v", wViews, err)
	}
}
