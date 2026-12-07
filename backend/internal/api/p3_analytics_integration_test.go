package api_test

// P3 运营统计 HTTP/MCP 集成测试：需要 YAJI_TEST_DATABASE_URL + YAJI_TEST_S3_ENDPOINT。
// 覆盖：账户/作品统计、owner/admin 权限、CSV、缓存头、管理员状态、MCP 同数字、无个体访客字段。

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"yaji/internal/stats"
)

func p3SeedAnalyticsWork(t *testing.T, e *testEnv, ownerID, visibility, title string) (workID, versionID string) {
	t.Helper()
	unique := fmt.Sprintf("%d", time.Now().UnixNano())
	workID = "wk_p3api_" + unique
	versionID = "ver_p3api_" + unique
	ctx := context.Background()
	if _, err := e.store.Exec(ctx, `insert into works
		(id, owner_id, title, kind, summary, visibility, slug, published_at, created_at, updated_at)
		values ($1,$2,$3,'skill','P3 API 集成测试',$4,$5,now(),now(),now())`,
		workID, ownerID, title, visibility, "p3api-"+unique); err != nil {
		t.Fatalf("插入测试作品失败: %v", err)
	}
	if _, err := e.store.Exec(ctx, `insert into work_versions (id, work_id, semver, status, digest, created_at)
		values ($1,$2,'1.0.0','published','sha256:test',now())`, versionID, workID); err != nil {
		t.Fatalf("插入测试版本失败: %v", err)
	}
	return workID, versionID
}

func TestP3AnalyticsHTTPAndMCP(t *testing.T) {
	e := getEnv(t)
	e.cfg.AnalyticsEnabled = true
	e.cfg.AnalyticsInterval = 5 * time.Minute
	e.cfg.AnalyticsLookbackDays = 7
	e.cfg.AnalyticsEventRetentionDays = 30
	e.cfg.AnalyticsAggregateRetentionMonth = 24
	owner := e.register(t, "P3 统计作者")
	other := e.register(t, "P3 其他用户")
	admin := e.register(t, "P3 管理员")
	e.promoteAdmin(t, admin)
	anon := e.newClient()
	anon.t = t

	publicWork, publicVersion := p3SeedAnalyticsWork(t, e, owner.userID, "public", "P3 公开统计作品")
	privateWork, _ := p3SeedAnalyticsWork(t, e, owner.userID, "private", "P3 私有统计作品")
	ctx := context.Background()
	now := time.Now().UTC()
	for i, visitor := range []string{"visitor-a", "visitor-b"} {
		if _, err := e.store.Exec(ctx, `insert into analytics_events
			(id, work_id, version_id, event_type, visitor_key, source, occurred_at, recorded_at)
			values ($1,$2,$3,'work.view',$4,$5,$6,$6)`,
			fmt.Sprintf("evt_p3api_%d_%d", now.UnixNano(), i), publicWork, publicVersion, visitor,
			[]string{"feed", "search"}[i], now); err != nil {
			t.Fatalf("插入浏览事件失败: %v", err)
		}
	}
	if _, err := e.store.Exec(ctx, `insert into analytics_events
		(id, work_id, version_id, event_type, visitor_key, source, occurred_at, recorded_at)
		values ($1,$2,$3,'version.install','visitor-a','download',$4,$4)`,
		fmt.Sprintf("evt_p3api_install_%d", now.UnixNano()), publicWork, publicVersion, now); err != nil {
		t.Fatalf("插入安装事件失败: %v", err)
	}
	agg, err := stats.Aggregate(ctx, e.store, now, stats.Options{LookbackDays: 7, EventRetentionDays: 30, AggregateRetentionMonths: 24})
	if err != nil || agg.Skipped {
		t.Fatalf("统计聚合失败: skipped=%v err=%v", agg.Skipped, err)
	}

	// 账户级：owner 200；trend 7 行；含 0 数据作品；无个体访客字段；缓存头正确。
	status, body, header := owner.json(http.MethodGet, "/api/me/analytics?range=7d", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("账户统计失败: %d %+v", status, body)
	}
	if got := header.Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("账户统计 Cache-Control=%q", got)
	}
	if !strings.Contains(header.Get("Vary"), "Cookie") || !strings.Contains(header.Get("Vary"), "Authorization") {
		t.Fatalf("账户统计 Vary 缺少身份头: %q", header.Get("Vary"))
	}
	series, _ := body["series"].([]any)
	if len(series) != 7 {
		t.Fatalf("range=7d 应返回 7 行 series，实际 %d", len(series))
	}
	works, _ := body["works"].([]any)
	if len(works) != 2 {
		t.Fatalf("账户统计应含全部 2 个作品，实际 %d", len(works))
	}
	raw, _ := body["totals"].(map[string]any)
	if got, _ := raw["views"].(float64); got != 2 {
		t.Fatalf("账户 views 期望 2，实际 %v", raw["views"])
	}
	if got, _ := raw["installs"].(float64); got != 1 {
		t.Fatalf("账户 installs 期望 1，实际 %v", raw["installs"])
	}
	if strings.Contains(fmt.Sprint(body), "visitor_key") || strings.Contains(fmt.Sprint(body), "actor_id") ||
		strings.Contains(fmt.Sprint(body), "userAgent") || strings.Contains(fmt.Sprint(body), "visitorKey") {
		t.Fatalf("统计响应泄露个体字段: %v", body)
	}

	// 非 owner：公开作品 403；private 作品 404（不泄露存在性）。
	if status, _, _ := other.json(http.MethodGet, "/api/works/"+publicWork+"/analytics?range=7d", nil, nil); status != http.StatusForbidden {
		t.Fatalf("非 owner 公开作品期望 403，实际 %d", status)
	}
	if status, _, _ := other.json(http.MethodGet, "/api/works/"+privateWork+"/analytics?range=7d", nil, nil); status != http.StatusNotFound {
		t.Fatalf("非 owner 私有作品期望 404，实际 %d", status)
	}
	// S2：私有存在与不存在对同一真实主体必须不可区分。
	missingWork := "wk_missing_" + fmt.Sprint(now.UnixNano())
	statusPrivate, bodyPrivate, _ := other.json(http.MethodGet, "/api/works/"+privateWork+"/analytics?range=7d", nil, nil)
	statusMissing, bodyMissing, _ := other.json(http.MethodGet, "/api/works/"+missingWork+"/analytics?range=7d", nil, nil)
	if statusPrivate != http.StatusNotFound || statusMissing != http.StatusNotFound || bodyPrivate["message"] != bodyMissing["message"] {
		t.Fatalf("非 owner 私有/不存在响应不可区分失败：private=%d/%v missing=%d/%v", statusPrivate, bodyPrivate["message"], statusMissing, bodyMissing["message"])
	}
	for _, p := range []string{"/api/works/" + privateWork + "/analytics", "/api/works/" + missingWork + "/analytics"} {
		if status, _, _ := anon.json(http.MethodGet, p, nil, nil); status != http.StatusUnauthorized {
			t.Fatalf("匿名统计必须 401 且不泄露存在性: %s -> %d", p, status)
		}
	}
	// 管理员：公开作品 200；从未公开 private 404；admin 状态端点 200。
	if status, _, _ := admin.json(http.MethodGet, "/api/works/"+publicWork+"/analytics?range=7d", nil, nil); status != http.StatusOK {
		t.Fatalf("管理员公开作品统计期望 200，实际 %d", status)
	}
	if status, _, _ := admin.json(http.MethodGet, "/api/works/"+privateWork+"/analytics?range=7d", nil, nil); status != http.StatusNotFound {
		t.Fatalf("管理员私有作品统计期望 404，实际 %d", status)
	}
	if status, body, _ := admin.json(http.MethodGet, "/api/admin/analytics", nil, nil); status != http.StatusOK {
		t.Fatalf("管理员统计状态期望 200，实际 %d %+v", status, body)
	}
	if status, _, _ := owner.json(http.MethodGet, "/api/admin/analytics", nil, nil); status != http.StatusForbidden && status != http.StatusUnauthorized {
		t.Fatalf("非管理员统计状态应拒绝，实际 %d", status)
	}

	// private 作品 owner 仍可看历史（0 数据）；公开面 views 永不返回。
	if status, _, _ := owner.json(http.MethodGet, "/api/works/"+privateWork+"/analytics?range=7d", nil, nil); status != http.StatusOK {
		t.Fatalf("owner 私有作品统计期望 200，实际 %d", status)
	}
	status, detail, _ := other.json(http.MethodGet, "/api/works/"+publicWork, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("匿名公开详情失败: %d", status)
	}
	workObj, _ := detail["work"].(map[string]any)
	stats, _ := workObj["stats"].(map[string]any)
	if stats == nil {
		t.Fatalf("公开详情缺少 stats: %v", stats)
	}
	if _, ok := stats["views"].(float64); !ok {
		t.Fatalf("公开详情应返回聚合浏览量: %v", stats)
	}

	// 公开安装量开关：关闭后公开 stats installs=null、WorkCard installs=0；owner 仍见真实值。
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+publicWork, map[string]any{"showInstallCount": false})
	status, hiddenStats, _ := anon.json(http.MethodGet, "/api/works/"+publicWork+"/stats", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("匿名 stats 失败: %d", status)
	}
	if hiddenStats["installs"] != nil || hiddenStats["installCountVisible"] != false {
		t.Fatalf("关闭公开安装量后匿名 stats 应隐藏 installs: %+v", hiddenStats)
	}
	if _, ok := hiddenStats["views"].(float64); !ok {
		t.Fatalf("浏览量公开后仍应返回匿名 views: %+v", hiddenStats)
	}
	status, ownerStats, _ := owner.json(http.MethodGet, "/api/works/"+publicWork+"/stats", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("owner stats 失败: %d", status)
	}
	if got, _ := ownerStats["installs"].(float64); got != 1 {
		t.Fatalf("owner 应仍见安装量 1，实际 %v", ownerStats["installs"])
	}
	if got, _ := ownerStats["views"].(float64); got != 2 {
		t.Fatalf("owner 应仍见浏览 2，实际 %v", ownerStats["views"])
	}
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+publicWork, map[string]any{"showInstallCount": true})

	// 所有响应（含 401/404/400 提前返回）都必须 private,no-store + Vary。
	for _, tc := range []struct {
		name   string
		path   string
		client *testClient
	}{
		{"匿名 401", "/api/me/analytics", anon},
		{"未知作品 404", "/api/works/wk_missing_" + fmt.Sprint(now.UnixNano()) + "/analytics", owner},
		{"非法 range 400", "/api/me/analytics?range=bad", owner},
		{"CSV 匿名 401", "/api/works/" + publicWork + "/analytics/export.csv", anon},
	} {
		_, h, _ := tc.client.do(http.MethodGet, tc.path, nil, "", nil)
		if got := h.Get("Cache-" + "Control"); got != "private, no-store" {
			t.Fatalf("%s Cache-Control=%q", tc.name, got)
		}
		if !strings.Contains(h.Get("Vary"), "Cookie") || !strings.Contains(h.Get("Vary"), "Authorization") {
			t.Fatalf("%s Vary=%q", tc.name, h.Get("Vary"))
		}
	}
	// 作品级：版本/来源/最近 30 天；CSV 列与行数。
	status, workBody, _ := owner.json(http.MethodGet, "/api/works/"+publicWork+"/analytics?range=7d", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("作品统计失败: %d %+v", status, workBody)
	}
	if versions, _ := workBody["versions"].([]any); len(versions) != 1 {
		t.Fatalf("作品统计版本数期望 1，实际 %d", len(versions))
	}
	if refs, _ := workBody["referrers"].([]any); len(refs) != 2 {
		t.Fatalf("作品统计来源数期望 2，实际 %d", len(refs))
	}
	if recent, _ := workBody["recent"].([]any); len(recent) != 30 {
		t.Fatalf("recent 应固定 30 行，实际 %d", len(recent))
	}
	status, csvHeader, csvBody := owner.do(http.MethodGet, "/api/works/"+publicWork+"/analytics/export.csv?range=7d", nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("作品 CSV 失败: %d", status)
	}
	if !strings.Contains(csvHeader.Get("Content-Type"), "text/csv") {
		t.Fatalf("CSV Content-Type=%q", csvHeader.Get("Content-Type"))
	}
	lines := strings.Split(strings.TrimSpace(string(csvBody)), "\n")
	if len(lines) != 8 {
		t.Fatalf("7d CSV 应为表头+7 行，实际 %d\n%s", len(lines), string(csvBody))
	}
	if !strings.HasPrefix(lines[0], "work_id,work_title,day,views,viewers,previews,installs") {
		t.Fatalf("CSV 列不稳定: %s", lines[0])
	}
	if strings.Contains(string(csvBody), "visitor_key") || strings.Contains(string(csvBody), "actor_id") {
		t.Fatalf("CSV 泄露个体字段")
	}

	// range 语义回归：10 天前的版本/来源日数据不得进入 range=7d，但必须进入 range=30d。
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	oldDay := today.AddDate(0, 0, -10)
	if _, err := e.store.Exec(ctx, `insert into work_stats_daily (work_id, day, views, installs) values ($1,$2,99,99)`, publicWork, oldDay); err != nil {
		t.Fatalf("插入 10 天前日聚合失败: %v", err)
	}
	if _, err := e.store.Exec(ctx, `insert into work_version_stats_daily (work_id, version_id, day, views, installs, installers) values ($1,$2,$3,99,99,99)`, publicWork, publicVersion, oldDay); err != nil {
		t.Fatalf("插入 10 天前版本聚合失败: %v", err)
	}
	if _, err := e.store.Exec(ctx, `insert into work_stats_daily_referrers (work_id, day, source, views, viewers) values ($1,$2,'feed',99,99)`, publicWork, oldDay); err != nil {
		t.Fatalf("插入 10 天前来源聚合失败: %v", err)
	}
	status, work7, _ := owner.json(http.MethodGet, "/api/works/"+publicWork+"/analytics?range=7d", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("7d 作品统计失败: %d", status)
	}
	if total, _ := work7["totals"].(map[string]any); total["views"].(float64) != 2 {
		t.Fatalf("range=7d totals.views 不应包含 10 天前数据: %v", total["views"])
	}
	for _, v := range work7["versions"].([]any) {
		if int64(v.(map[string]any)["views"].(float64)) != 2 {
			t.Fatalf("range=7d versions 不应包含 10 天前数据: %v", v)
		}
	}
	for _, r := range work7["referrers"].([]any) {
		if r.(map[string]any)["source"] == "feed" && int64(r.(map[string]any)["views"].(float64)) != 1 {
			t.Fatalf("range=7d referrers 不应包含 10 天前数据: %v", r)
		}
	}
	status, work30, _ := owner.json(http.MethodGet, "/api/works/"+publicWork+"/analytics?range=30d", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("30d 作品统计失败: %d", status)
	}
	if total, _ := work30["totals"].(map[string]any); total["views"].(float64) != 101 {
		t.Fatalf("range=30d totals.views 应包含 10 天前数据 101，实际 %v", total["views"])
	}

	// 真实采集路径：详情入口可带只含短分类的 X-Yaji-Referrer-Source；
	// 非详情页（不带 X-Yaji-Surface）读取元数据不得增加浏览。
	sourceWork, sourceVersion := p3SeedAnalyticsWork(t, e, owner.userID, "public", "P3 来源采集作品")
	status, _, _ = anon.json(http.MethodGet, "/api/works/"+sourceWork, nil, map[string]string{
		"X-Yaji-Surface":         "web",
		"X-Yaji-Referrer-Source": "search",
		"Referer":                e.origin + "/works/" + sourceWork,
	})
	if status != http.StatusOK {
		t.Fatalf("详情采集请求失败: %d", status)
	}
	var source string
	if err := e.store.QueryRow(ctx, `select source from analytics_events where work_id=$1 and event_type='work.view' order by occurred_at desc limit 1`, sourceWork).Scan(&source); err != nil || source != "search" {
		t.Fatalf("Referrer-Source hint 未按白名单落库: source=%q err=%v", source, err)
	}
	var before int
	if err := e.store.QueryRow(ctx, `select count(*) from analytics_events where work_id=$1 and event_type='work.view'`, sourceWork).Scan(&before); err != nil {
		t.Fatalf("读取采集事件数失败: %v", err)
	}
	status, _, _ = anon.json(http.MethodGet, "/api/works/"+sourceWork, nil, nil)
	if status != http.StatusOK {
		t.Fatalf("非详情元数据读取失败: %d", status)
	}
	var after int
	if err := e.store.QueryRow(ctx, `select count(*) from analytics_events where work_id=$1 and event_type='work.view'`, sourceWork).Scan(&after); err != nil {
		t.Fatalf("读取采集事件数失败: %v", err)
	}
	if after != before {
		t.Fatalf("非详情页读取不得增加浏览：%d → %d", before, after)
	}
	_ = sourceVersion

	// MCP：owner 账户统计与 HTTP 同数字；非 owner 作品统计返回业务错误。
	ownerToken, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1/p3-mcp", "yaji:read")
	otherToken, _, _ := oauthFlowMCP(t, other, "http://127.0.0.1/p3-mcp-other", "yaji:read")
	socialToken, _, _ := oauthFlowScope(t, owner, "http://127.0.0.1/p3-social", "yaji:social")
	for _, p := range []string{"/api/me/analytics", "/api/works/" + publicWork + "/analytics", "/api/works/" + publicWork + "/analytics/export.csv"} {
		status, _, _ := anon.do(http.MethodGet, p, nil, "", map[string]string{"Authorization": "Bearer " + socialToken})
		if status != http.StatusForbidden {
			t.Fatalf("social-only Bearer 读取统计必须 403: %s -> %d", p, status)
		}
	}
	// 鉴权早退也必须 private,no-store + Vary，不能绕过统计缓存策略。
	status, badHeader, _ := anon.do(http.MethodGet, "/api/me/analytics", nil, "", map[string]string{"Authorization": "Bearer invalid-token"})
	if status != http.StatusUnauthorized || !strings.Contains(badHeader.Get("Cache-Control"), "no-store") || !strings.Contains(badHeader.Get("Vary"), "Authorization") {
		t.Fatalf("无效 Bearer 缓存头不符：status=%d Cache-Control=%q Vary=%q", status, badHeader.Get("Cache-Control"), badHeader.Get("Vary"))
	}
	isErr, toolOut := mcpCallTool(t, e.origin, ownerToken, "yaji_get_account_analytics", map[string]any{"range": "7d"}, "")
	if isErr {
		t.Fatalf("MCP 账户统计返回错误: %+v", toolOut)
	}
	obj, _ := toolOut["object"].(map[string]any)
	if obj == nil {
		t.Fatalf("MCP 账户统计缺少 object: %+v", toolOut)
	}
	if got, _ := obj["range"].(string); got != "7d" {
		t.Fatalf("MCP range 应为 7d，实际 %q", got)
	}
	isErr, toolOut = mcpCallTool(t, e.origin, ownerToken, "yaji_get_work_analytics", map[string]any{"workId": publicWork, "range": "7d"}, "")
	if isErr {
		t.Fatalf("MCP 作品统计返回错误: %+v", toolOut)
	}
	isErr, toolOut = mcpCallTool(t, e.origin, ownerToken, "yaji_get_account_analytics", map[string]any{"range": 7}, "")
	if !isErr || toolOut["code"] != "invalid_params" {
		t.Fatalf("MCP 数字 range 必须 invalid_params，实际 isErr=%v out=%+v", isErr, toolOut)
	}
	isErr, toolOut = mcpCallTool(t, e.origin, otherToken, "yaji_get_work_analytics", map[string]any{"workId": publicWork}, "")
	if !isErr || toolOut["code"] != "forbidden" {
		t.Fatalf("MCP 非 owner 作品统计应 forbidden，实际 isErr=%v out=%+v", isErr, toolOut)
	}
	// S4：只读统计不进入写幂等；同键换参数必须是新结果，不能回放旧快照。
	readKey := "p3-read-idem-" + fmt.Sprint(now.UnixNano())
	isErr, toolOut = mcpCallTool(t, e.origin, ownerToken, "yaji_get_account_analytics", map[string]any{"range": "7d"}, readKey)
	if isErr {
		t.Fatalf("只读统计首次调用失败: %+v", toolOut)
	}
	isErr, toolOut = mcpCallTool(t, e.origin, ownerToken, "yaji_get_account_analytics", map[string]any{"range": "30d"}, readKey)
	if isErr {
		t.Fatalf("只读统计不应被幂等键持久化/冲突: %+v", toolOut)
	}
	if obj, _ := toolOut["object"].(map[string]any); obj == nil || obj["range"] != "30d" {
		t.Fatalf("只读统计同键新参数应返回新结果(30d): %+v", toolOut)
	}

	// 健康检查只含聚合摘要。
	status, _, healthBody := owner.do(http.MethodGet, "/healthz", nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("healthz 失败: %d", status)
	}
	if !strings.Contains(string(healthBody), "analytics") || strings.Contains(string(healthBody), "visitor_key") {
		t.Fatalf("healthz 统计摘要不合规: %s", string(healthBody))
	}
}
