package api

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/model"
	"yaji/internal/policy"
	"yaji/internal/semver"
	"yaji/internal/stats"
)

// P3 运营统计 HTTP 入口（docs/publish-model-p3-plan.md §6）。
//
// 约束：
//   - 只返回聚合；不返回 visitor_key/actor_id/IP/UA/原始来源 URL；
//   - 新入口全部经 policy.Evaluate*，响应恒 private,no-store + Vary；
//   - 自然日统一 UTC，范围以请求时 UTC 今日为终点向前 N 天，缺失日补零。

const analyticsDefaultRange = "30d"

// DailyMetrics 是日维度指标；JSON 中平铺在 day 行/作品行上。
type DailyMetrics struct {
	Views        int64 `json:"views"`
	Viewers      int64 `json:"viewers"`
	Previews     int64 `json:"previews"`
	Installs     int64 `json:"installs"`
	Installers   int64 `json:"installers"`
	Forks        int64 `json:"forks"`
	Likes        int64 `json:"likes"`
	Bookmarks    int64 `json:"bookmarks"`
	IssuesOpened int64 `json:"issuesOpened"`
	Comments     int64 `json:"comments"`
}

func (m *DailyMetrics) add(n DailyMetrics) {
	m.Views += n.Views
	m.Viewers += n.Viewers
	m.Previews += n.Previews
	m.Installs += n.Installs
	m.Installers += n.Installers
	m.Forks += n.Forks
	m.Likes += n.Likes
	m.Bookmarks += n.Bookmarks
	m.IssuesOpened += n.IssuesOpened
	m.Comments += n.Comments
}

type analyticsPoint struct {
	Day string `json:"day"`
	DailyMetrics
}

type analyticsConversion struct {
	InstallsPerView     *float64 `json:"installsPerView"`
	InstallersPerViewer *float64 `json:"installersPerViewer"`
}

// analyticsDailyRow 是 work_stats_daily 的查询行。
type analyticsDailyRow struct {
	WorkID       string    `db:"work_id"`
	Day          time.Time `db:"day"`
	Views        int64     `db:"views"`
	Viewers      int64     `db:"viewers"`
	Previews     int64     `db:"previews"`
	Installs     int64     `db:"installs"`
	Installers   int64     `db:"installers"`
	Forks        int64     `db:"forks"`
	Likes        int64     `db:"likes"`
	Bookmarks    int64     `db:"bookmarks"`
	IssuesOpened int64     `db:"issues_opened"`
	Comments     int64     `db:"comments"`
}

func (r analyticsDailyRow) metrics() DailyMetrics {
	return DailyMetrics{
		Views: r.Views, Viewers: r.Viewers, Previews: r.Previews,
		Installs: r.Installs, Installers: r.Installers, Forks: r.Forks,
		Likes: r.Likes, Bookmarks: r.Bookmarks, IssuesOpened: r.IssuesOpened, Comments: r.Comments,
	}
}

// setAnalyticsCache 在入口最前面写入统计响应的缓存策略：
// 成功、401/403/404/400/500 等所有路径都必须 private,no-store + Vary。
func setAnalyticsCache(w http.ResponseWriter) {
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
}

// requireAnalyticsActor 统一统计读权限：Cookie 会话隐含 yaji:read；
// Bearer/OAuth 必须显式具备 yaji:read。匿名必须在读取任何作品/计数之前 401，
// 避免用 404 区分 private 作品是否存在。
func (s *Server) requireAnalyticsActor(r *http.Request) (*auth.Actor, error) {
	actor, err := s.requireUser(r)
	if err != nil {
		return nil, err
	}
	if !actor.HasScope(auth.ScopeRead) {
		return nil, httpx.Err(http.StatusForbidden, "insufficient_scope", "当前授权缺少作用域 yaji:read")
	}
	return actor, nil
}

// analyticsRange 解析并冻结 range 参数。
func analyticsRange(r *http.Request) (string, int, *httpx.APIError) {
	raw := strings.TrimSpace(r.URL.Query().Get("range"))
	if raw == "" {
		raw = analyticsDefaultRange
	}
	switch raw {
	case "7d":
		return raw, 7, nil
	case "30d":
		return raw, 30, nil
	case "90d":
		return raw, 90, nil
	default:
		return "", 0, httpx.ErrDetails(http.StatusBadRequest, "invalid_range",
			"range 只支持 7d、30d、90d", map[string]any{"allowed": []string{"7d", "30d", "90d"}})
	}
}

func analyticsUTCDay(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func analyticsDayString(t time.Time) string { return analyticsUTCDay(t).Format("2006-01-02") }

// analyticsRangeWindow 返回 range 序列窗口（以 UTC 今日为终点向前 N 天）。
func analyticsRangeWindow(days int, now time.Time) (start, end time.Time) {
	end = analyticsUTCDay(now)
	start = end.AddDate(0, 0, -(days - 1))
	return start, end
}

// analyticsWindows 返回查询窗口：range 序列与固定 30 天 recent 的并集。
func analyticsWindows(days int, now time.Time) (start, end, recentStart time.Time) {
	end = analyticsUTCDay(now)
	start = end.AddDate(0, 0, -(days - 1))
	recentStart = end.AddDate(0, 0, -29)
	if recentStart.Before(start) {
		start = recentStart
	}
	return start, end, recentStart
}

// loadDailyRows 读取指定窗口内的作品日聚合；workIDs 为空时返回空。
func (s *Server) loadDailyRows(ctx context.Context, workIDs []string, start, end time.Time) ([]analyticsDailyRow, error) {
	if len(workIDs) == 0 {
		return nil, nil
	}
	return db.All[analyticsDailyRow](ctx, s.Store, `
		select work_id, day, views, viewers, previews, installs, installers,
		       forks, likes, bookmarks, issues_opened, comments
		  from work_stats_daily
		 where work_id = any($1) and day >= $2 and day <= $3`,
		workIDs, analyticsUTCDay(start), analyticsUTCDay(end))
}

// analyticsSnapshot 读取最后聚合日/最近成功时间；失败只记日志并返回 null（不阻断统计读取）。
func (s *Server) analyticsSnapshot(ctx context.Context) (dataThrough *string, lastAggregatedAt *string) {
	st, err := stats.LoadStatus(ctx, s.Store)
	if err != nil {
		if s.logger != nil {
			s.logger.Warn("读取统计作业状态失败", "error", err)
		}
		return nil, nil
	}
	dataThrough = st.Aggregate.LastAggregatedDay
	if st.Aggregate.LastSuccessAt != nil {
		v := st.Aggregate.LastSuccessAt.UTC().Format(time.RFC3339)
		lastAggregatedAt = &v
	}
	return dataThrough, lastAggregatedAt
}

func ratio(numerator, denominator int64) *float64 {
	if denominator <= 0 {
		return nil
	}
	v := float64(numerator) / float64(denominator)
	return &v
}

// seriesFromRows 把日行按 day 零填充为有序序列。
func seriesFromRows(rows []analyticsDailyRow, start, end time.Time) ([]analyticsPoint, map[string]DailyMetrics, DailyMetrics) {
	byDay := map[string]DailyMetrics{}
	var totals DailyMetrics
	for _, row := range rows {
		day := analyticsDayString(row.Day)
		m := byDay[day]
		m.add(row.metrics())
		byDay[day] = m
		totals.add(row.metrics())
	}
	var out []analyticsPoint
	for d := analyticsUTCDay(start); !d.After(end); d = d.AddDate(0, 0, 1) {
		key := analyticsDayString(d)
		out = append(out, analyticsPoint{Day: key, DailyMetrics: byDay[key]})
	}
	return out, byDay, totals
}

// ---------- 账户级 ----------

type accountWorkItem struct {
	WorkID           string `json:"workId"`
	Title            string `json:"title"`
	PackageName      string `json:"packageName"`
	Visibility       string `json:"visibility"`
	Archived         bool   `json:"archived"`
	Moderation       string `json:"moderation"`
	ShowInstallCount bool   `json:"showInstallCount"`
	DailyMetrics
}

type accountAnalyticsResponse struct {
	Range            string              `json:"range"`
	Timezone         string              `json:"timezone"`
	GeneratedAt      string              `json:"generatedAt"`
	DataThrough      *string             `json:"dataThrough"`
	LastAggregatedAt *string             `json:"lastAggregatedAt"`
	Totals           DailyMetrics        `json:"totals"`
	Conversion       analyticsConversion `json:"conversion"`
	Series           []analyticsPoint    `json:"series"`
	Works            []accountWorkItem   `json:"works"`
}

// handleMyAnalytics 是 GET /api/me/analytics 的入口。
func (s *Server) handleMyAnalytics(w http.ResponseWriter, r *http.Request) {
	setAnalyticsCache(w)
	actor, err := s.requireAnalyticsActor(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	d := policy.EvaluateAccountAnalytics(policyViewer(actor))
	if !d.Allowed {
		s.writePolicyError(w, r, d)
		return
	}
	httpx.SetCache(w, string(d.Cache), d.Vary)

	rangeKey, days, aerr := analyticsRange(r)
	if aerr != nil {
		httpx.WriteError(w, r, aerr)
		return
	}
	now := time.Now().UTC()
	start, end := analyticsRangeWindow(days, now)
	works, err := db.All[model.Work](r.Context(), s.Store,
		`select * from works where owner_id=$1 order by title asc, id asc`, actor.User.ID)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取作品统计失败"))
		return
	}
	ids := make([]string, 0, len(works))
	for i := range works {
		ids = append(ids, works[i].ID)
	}
	rows, err := s.loadDailyRows(r.Context(), ids, start, end)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取作品统计失败"))
		return
	}
	series, _, totals := seriesFromRows(rows, start, end)
	byWork := map[string]DailyMetrics{}
	for _, row := range rows {
		m := byWork[row.WorkID]
		m.add(row.metrics())
		byWork[row.WorkID] = m
	}
	username := ""
	_ = s.Store.QueryRow(r.Context(), `select username from users where id=$1`, actor.User.ID).Scan(&username)
	items := make([]accountWorkItem, 0, len(works))
	for i := range works {
		w := &works[i]
		items = append(items, accountWorkItem{
			WorkID: w.ID, Title: w.Title, PackageName: packageName(username, w.Slug),
			Visibility: w.Visibility, Archived: w.ArchivedAt != nil, Moderation: w.ModerationState,
			ShowInstallCount: w.ShowInstallCount, DailyMetrics: byWork[w.ID],
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Installs != items[j].Installs {
			return items[i].Installs > items[j].Installs
		}
		if items[i].Views != items[j].Views {
			return items[i].Views > items[j].Views
		}
		return items[i].Title < items[j].Title
	})
	dataThrough, lastAt := s.analyticsSnapshot(r.Context())
	httpx.WriteJSON(w, http.StatusOK, accountAnalyticsResponse{
		Range: rangeKey, Timezone: "UTC", GeneratedAt: now.Format(time.RFC3339),
		DataThrough: dataThrough, LastAggregatedAt: lastAt,
		Totals: totals, Conversion: analyticsConversion{
			InstallsPerView:     ratio(totals.Installs, totals.Views),
			InstallersPerViewer: ratio(totals.Installers, totals.Viewers),
		},
		Series: series, Works: items,
	})
}

// ---------- 作品级 ----------

type workVersionAnalytics struct {
	VersionID  string `json:"versionId"`
	Semver     string `json:"semver"`
	Prerelease bool   `json:"prerelease"`
	Status     string `json:"status"`
	Views      int64  `json:"views"`
	Installs   int64  `json:"installs"`
	Installers int64  `json:"installers"`
}

type workReferrerAnalytics struct {
	Source  string `json:"source"`
	Views   int64  `json:"views"`
	Viewers int64  `json:"viewers"`
}

type workAnalyticsWork struct {
	ID               string `json:"id"`
	Title            string `json:"title"`
	PackageName      string `json:"packageName"`
	Visibility       string `json:"visibility"`
	Archived         bool   `json:"archived"`
	Moderation       string `json:"moderation"`
	ShowInstallCount bool   `json:"showInstallCount"`
}

type workAnalyticsResponse struct {
	Range            string                  `json:"range"`
	Timezone         string                  `json:"timezone"`
	GeneratedAt      string                  `json:"generatedAt"`
	DataThrough      *string                 `json:"dataThrough"`
	LastAggregatedAt *string                 `json:"lastAggregatedAt"`
	Work             workAnalyticsWork       `json:"work"`
	Totals           DailyMetrics            `json:"totals"`
	Conversion       analyticsConversion     `json:"conversion"`
	Series           []analyticsPoint        `json:"series"`
	Versions         []workVersionAnalytics  `json:"versions"`
	Referrers        []workReferrerAnalytics `json:"referrers"`
	Recent           []analyticsPoint        `json:"recent"`
}

// handleWorkAnalytics 是 GET /api/works/{workId}/analytics 的入口。
func (s *Server) handleWorkAnalytics(w http.ResponseWriter, r *http.Request) {
	setAnalyticsCache(w)
	actor, err := s.requireAnalyticsActor(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		if ae, ok := err.(*httpx.APIError); ok && ae.HTTPStatus == http.StatusNotFound {
			err = httpx.Err(http.StatusNotFound, "not_found", "资源不存在")
		}
		httpx.WriteError(w, r, err)
		return
	}
	d := policy.EvaluateWorkAnalytics(policyViewer(actor), policyWork(work))
	if !d.Allowed {
		s.writePolicyError(w, r, d)
		return
	}
	httpx.SetCache(w, string(d.Cache), d.Vary)

	rangeKey, days, aerr := analyticsRange(r)
	if aerr != nil {
		httpx.WriteError(w, r, aerr)
		return
	}
	now := time.Now().UTC()
	start, end, recentStart := analyticsWindows(days, now)
	rangeStart := end.AddDate(0, 0, -(days - 1))
	rows, err := s.loadDailyRows(r.Context(), []string{work.ID}, start, end)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取作品统计失败"))
		return
	}
	// series 只取 range 窗口（rows 可能包含 recent 的额外早期日期）。
	var seriesRows []analyticsDailyRow
	for _, row := range rows {
		if !analyticsUTCDay(row.Day).Before(analyticsUTCDay(end).AddDate(0, 0, -(days - 1))) {
			seriesRows = append(seriesRows, row)
		}
	}
	series, _, totals := seriesFromRows(seriesRows, rangeStart, end)
	_, recentByDay, _ := seriesFromRows(rows, recentStart, end)
	recent := make([]analyticsPoint, 0, 30)
	for d := recentStart; !d.After(end); d = d.AddDate(0, 0, 1) {
		key := analyticsDayString(d)
		recent = append(recent, analyticsPoint{Day: key, DailyMetrics: recentByDay[key]})
	}

	versions, err := s.workVersionAnalytics(r.Context(), work, rangeStart, end)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取版本统计失败"))
		return
	}
	referrers, err := s.workReferrerAnalytics(r.Context(), work.ID, rangeStart, end)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取来源统计失败"))
		return
	}
	username := ""
	_ = s.Store.QueryRow(r.Context(), `select username from users where id=$1`, work.OwnerID).Scan(&username)
	dataThrough, lastAt := s.analyticsSnapshot(r.Context())
	httpx.WriteJSON(w, http.StatusOK, workAnalyticsResponse{
		Range: rangeKey, Timezone: "UTC", GeneratedAt: now.Format(time.RFC3339),
		DataThrough: dataThrough, LastAggregatedAt: lastAt,
		Work: workAnalyticsWork{
			ID: work.ID, Title: work.Title, PackageName: packageName(username, work.Slug),
			Visibility: work.Visibility, Archived: work.ArchivedAt != nil,
			Moderation: work.ModerationState, ShowInstallCount: work.ShowInstallCount,
		},
		Totals: totals, Conversion: analyticsConversion{
			InstallsPerView:     ratio(totals.Installs, totals.Views),
			InstallersPerViewer: ratio(totals.Installers, totals.Viewers),
		},
		Series: series, Versions: versions, Referrers: referrers, Recent: recent,
	})
}

func (s *Server) workVersionAnalytics(ctx context.Context, work *model.Work, start, end time.Time) ([]workVersionAnalytics, error) {
	type versionMeta struct {
		ID         string `db:"id"`
		Semver     string `db:"semver"`
		Prerelease bool   `db:"prerelease"`
		Status     string `db:"status"`
	}
	metas, err := db.All[versionMeta](ctx, s.Store, `
		select id, semver, prerelease, status from work_versions
		 where work_id=$1 order by created_at desc`, work.ID)
	if err != nil {
		return nil, err
	}
	type statRow struct {
		VersionID  string `db:"version_id"`
		Views      int64  `db:"views"`
		Installs   int64  `db:"installs"`
		Installers int64  `db:"installers"`
	}
	statsRows, err := db.All[statRow](ctx, s.Store, `
		select version_id, sum(views) as views, sum(installs) as installs, sum(installers) as installers
		  from work_version_stats_daily
		 where work_id=$1 and day >= $2 and day <= $3
		 group by version_id`, work.ID, analyticsUTCDay(start), analyticsUTCDay(end))
	if err != nil {
		return nil, err
	}
	byVersion := map[string]statRow{}
	for _, row := range statsRows {
		byVersion[row.VersionID] = row
	}
	out := make([]workVersionAnalytics, 0, len(metas))
	for _, m := range metas {
		st := byVersion[m.ID]
		out = append(out, workVersionAnalytics{
			VersionID: m.ID, Semver: m.Semver, Prerelease: m.Prerelease, Status: m.Status,
			Views: st.Views, Installs: st.Installs, Installers: st.Installers,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Installs != out[j].Installs {
			return out[i].Installs > out[j].Installs
		}
		if out[i].Views != out[j].Views {
			return out[i].Views > out[j].Views
		}
		if c, err := semver.CompareStrings(out[i].Semver, out[j].Semver); err == nil {
			return c > 0
		}
		return out[i].Semver > out[j].Semver
	})
	if len(out) > 100 {
		out = out[:100]
	}
	return out, nil
}

func (s *Server) workReferrerAnalytics(ctx context.Context, workID string, start, end time.Time) ([]workReferrerAnalytics, error) {
	type row struct {
		Source  string `db:"source"`
		Views   int64  `db:"views"`
		Viewers int64  `db:"viewers"`
	}
	rows, err := db.All[row](ctx, s.Store, `
		select source, sum(views) as views, sum(viewers) as viewers
		  from work_stats_daily_referrers
		 where work_id=$1 and day >= $2 and day <= $3
		 group by source`, workID, analyticsUTCDay(start), analyticsUTCDay(end))
	if err != nil {
		return nil, err
	}
	out := make([]workReferrerAnalytics, 0, len(rows))
	for _, r := range rows {
		out = append(out, workReferrerAnalytics{Source: r.Source, Views: r.Views, Viewers: r.Viewers})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Views != out[j].Views {
			return out[i].Views > out[j].Views
		}
		return out[i].Source < out[j].Source
	})
	if len(out) > 10 {
		out = out[:10]
	}
	return out, nil
}

// ---------- CSV 导出 ----------

var analyticsCSVHeader = []string{
	"work_id", "work_title", "day", "views", "viewers", "previews", "installs",
	"installers", "forks", "likes", "bookmarks", "issues_opened", "comments",
}

// safeCSVText 防止电子表格公式注入；列保持不变，只把危险前缀文本化。
func safeCSVText(value string) string {
	if value == "" {
		return value
	}
	switch value[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + value
	default:
		return value
	}
}

func analyticsCSVRow(workID, title, day string, m DailyMetrics) []string {
	return []string{
		workID, safeCSVText(title), day, strconv.FormatInt(m.Views, 10), strconv.FormatInt(m.Viewers, 10),
		strconv.FormatInt(m.Previews, 10), strconv.FormatInt(m.Installs, 10),
		strconv.FormatInt(m.Installers, 10), strconv.FormatInt(m.Forks, 10),
		strconv.FormatInt(m.Likes, 10), strconv.FormatInt(m.Bookmarks, 10),
		strconv.FormatInt(m.IssuesOpened, 10), strconv.FormatInt(m.Comments, 10),
	}
}

func writeAnalyticsCSV(w http.ResponseWriter, r *http.Request, rangeKey string, header []string, rows [][]string) {
	var buf bytes.Buffer
	cw := csv.NewWriter(&buf)
	_ = cw.Write(header)
	for _, row := range rows {
		_ = cw.Write(row)
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "生成 CSV 失败"))
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"yaji-analytics-%s.csv\"", rangeKey))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

// handleMyAnalyticsCSV 是 GET /api/me/analytics/export.csv 的入口。
func (s *Server) handleMyAnalyticsCSV(w http.ResponseWriter, r *http.Request) {
	setAnalyticsCache(w)
	actor, err := s.requireAnalyticsActor(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	d := policy.EvaluateAccountAnalytics(policyViewer(actor))
	if !d.Allowed {
		s.writePolicyError(w, r, d)
		return
	}
	httpx.SetCache(w, string(d.Cache), d.Vary)
	rangeKey, days, aerr := analyticsRange(r)
	if aerr != nil {
		httpx.WriteError(w, r, aerr)
		return
	}
	now := time.Now().UTC()
	start, end := analyticsRangeWindow(days, now)
	works, err := db.All[model.Work](r.Context(), s.Store,
		`select * from works where owner_id=$1 order by id asc`, actor.User.ID)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取作品统计失败"))
		return
	}
	ids := make([]string, 0, len(works))
	for i := range works {
		ids = append(ids, works[i].ID)
	}
	rows, err := s.loadDailyRows(r.Context(), ids, start, end)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取作品统计失败"))
		return
	}
	byWork := map[string]map[string]DailyMetrics{}
	for _, row := range rows {
		m := byWork[row.WorkID]
		if m == nil {
			m = map[string]DailyMetrics{}
			byWork[row.WorkID] = m
		}
		cur := m[analyticsDayString(row.Day)]
		cur.add(row.metrics())
		m[analyticsDayString(row.Day)] = cur
	}
	var out [][]string
	for i := range works {
		w := &works[i]
		byDay := byWork[w.ID]
		for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
			day := analyticsDayString(d)
			out = append(out, analyticsCSVRow(w.ID, w.Title, day, byDay[day]))
		}
	}
	writeAnalyticsCSV(w, r, rangeKey, analyticsCSVHeader, out)
}

// handleWorkAnalyticsCSV 是 GET /api/works/{workId}/analytics/export.csv 的入口。
func (s *Server) handleWorkAnalyticsCSV(w http.ResponseWriter, r *http.Request) {
	setAnalyticsCache(w)
	actor, err := s.requireAnalyticsActor(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		if ae, ok := err.(*httpx.APIError); ok && ae.HTTPStatus == http.StatusNotFound {
			err = httpx.Err(http.StatusNotFound, "not_found", "资源不存在")
		}
		httpx.WriteError(w, r, err)
		return
	}
	d := policy.EvaluateWorkAnalytics(policyViewer(actor), policyWork(work))
	if !d.Allowed {
		s.writePolicyError(w, r, d)
		return
	}
	httpx.SetCache(w, string(d.Cache), d.Vary)
	rangeKey, days, aerr := analyticsRange(r)
	if aerr != nil {
		httpx.WriteError(w, r, aerr)
		return
	}
	now := time.Now().UTC()
	start, end := analyticsRangeWindow(days, now)
	rows, err := s.loadDailyRows(r.Context(), []string{work.ID}, start, end)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取作品统计失败"))
		return
	}
	byDay := map[string]DailyMetrics{}
	for _, row := range rows {
		cur := byDay[analyticsDayString(row.Day)]
		cur.add(row.metrics())
		byDay[analyticsDayString(row.Day)] = cur
	}
	var out [][]string
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		day := analyticsDayString(d)
		out = append(out, analyticsCSVRow(work.ID, work.Title, day, byDay[day]))
	}
	writeAnalyticsCSV(w, r, rangeKey, analyticsCSVHeader, out)
}

// ---------- 管理/健康 ----------

// handleAdminAnalytics 是 GET /api/admin/analytics 的入口（admin only，private,no-store）。
func (s *Server) handleAdminAnalytics(w http.ResponseWriter, r *http.Request) {
	setAnalyticsCache(w)
	if _, err := s.requireAdmin(r); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	st, err := stats.LoadStatus(r.Context(), s.Store)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取统计作业状态失败"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"enabled":                  s.Cfg.AnalyticsEnabled,
		"intervalSeconds":          int(s.Cfg.AnalyticsInterval.Seconds()),
		"lookbackDays":             s.Cfg.AnalyticsLookbackDays,
		"eventRetentionDays":       s.Cfg.AnalyticsEventRetentionDays,
		"aggregateRetentionMonths": s.Cfg.AnalyticsAggregateRetentionMonth,
		"aggregate":                st.Aggregate,
		"cleanup":                  st.Cleanup,
		"generatedAt":              time.Now().UTC().Format(time.RFC3339),
	})
}

// handleHealthz 是 GET /healthz 的入口：主服务健康 + 统计聚合摘要（不含错误详情/个体数据）。
func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	resp := map[string]any{"status": "ok", "instance": s.Cfg.InstanceID, "mode": s.Cfg.Mode}
	a := map[string]any{"enabled": s.Cfg.AnalyticsEnabled, "status": "disabled"}
	if s.Cfg.AnalyticsEnabled && s.Store != nil {
		if st, err := stats.LoadStatus(r.Context(), s.Store); err == nil {
			a["status"] = st.Aggregate.Status
			if st.Aggregate.LastAggregatedDay != nil {
				a["lastAggregatedDay"] = *st.Aggregate.LastAggregatedDay
			}
			runAt := st.Aggregate.LastRunAt
			if runAt == nil {
				runAt = st.Aggregate.LastSuccessAt
			}
			if runAt != nil {
				a["lastRunAt"] = runAt.UTC().Format(time.RFC3339)
			}
		} else {
			a["status"] = "unknown"
		}
	}
	resp["analytics"] = a
	httpx.WriteJSON(w, http.StatusOK, resp)
}
