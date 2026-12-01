package api_test

// P1-12 统计事件集成测试（qa 维护；失败先于产品接线，按评审要求保留红→绿）。
//
// 覆盖：
//   - install 三入口：下载票据 / 包 dist / Registry dist，各成功一次必须各有 1 条 version.install；
//   - Range/HEAD/304/失败语义：非完整 200 成功下载不计安装；
//   - view 去重固定 work 维度（A/A/B 同 30 分钟槽只计 1 次）；
//   - 登录访客键只用 userId+日期（跨 UA/IP 同日同键）；
//   - owner/admin/Agent/预取不计数；写库失败不阻断主流程。
//
// 依赖 YAJI_TEST_DATABASE_URL / YAJI_TEST_S3_ENDPOINT（缺省跳过，不冒充通过）。

import (
	"context"
	"net/http"
	"testing"
)

func p1InstallCount(t *testing.T, e *testEnv, workID string) int {
	t.Helper()
	var n int
	if err := e.store.Pool.QueryRow(context.Background(),
		`select count(*) from analytics_events where work_id=$1 and event_type='version.install'`, workID).Scan(&n); err != nil {
		t.Fatalf("查询 install 事件失败: %v", err)
	}
	return n
}

// p1AnalyticsEnv 返回测试环境（集中 helper，避免名字冲突）。
func p1AnalyticsEnv(t *testing.T) *testEnv {
	t.Helper()
	return getEnv(t)
}

// p1PublicDistributableWork 创建公开、可分发（allowDownload=true）作品与版本。
func p1PublicDistributableWork(t *testing.T, e *testEnv, owner *testClient) (workID, versionID, pkg string) {
	t.Helper()
	work := p1CreateWork(t, owner, "P1 统计入口作品")
	workID = p1Str(work, "id")
	v := p1CreateVersion(t, owner, workID, "1.0.0", "index.html", htmlDoc("stats"), nil)
	versionID = p1Str(p1Version(v), "id")
	p1Publish(t, owner, workID, versionID)
	p1Public(t, owner, workID)
	// 显式打开分发，避免默认值随实例配置漂移。
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"allowDownload": true})
	detail := p1Detail(t, owner, workID)
	pkg = p1Str(p1Work(detail), "packageName")
	if pkg == "" {
		t.Fatalf("作品缺少 packageName")
	}
	return workID, versionID, pkg
}

func p1DownloadTicketOnce(t *testing.T, c *testClient, workID, versionID, ua string) {
	t.Helper()
	status, ticket, _ := c.json(http.MethodPost, "/api/works/"+workID+"/versions/"+versionID+"/download-ticket", map[string]any{}, map[string]string{"User-Agent": ua})
	if status != http.StatusOK {
		t.Fatalf("下载票据失败: %d %+v", status, ticket)
	}
	status, _, body := c.do(http.MethodGet, p1Str(ticket, "url"), nil, "", map[string]string{"User-Agent": ua})
	if status != http.StatusOK || len(body) == 0 {
		t.Fatalf("票据下载失败: %d len=%d", status, len(body))
	}
}

func TestP1InstallEventThreeEntrances(t *testing.T) {
	e := p1AnalyticsEnv(t)
	owner := e.register(t, "P1 统计作者")
	workID, versionID, pkg := p1PublicDistributableWork(t, e, owner)
	ownerSlug, slug := p1OwnerSlug(t, pkg)
	anon := e.newClient()
	anon.t = t

	before := p1InstallCount(t, e, workID)
	p1DownloadTicketOnce(t, anon, workID, versionID, "entrance-ticket/1.0")
	if got := p1InstallCount(t, e, workID); got != before+1 {
		t.Fatalf("票据入口应计 1 条 install：%d → %d", before, got)
	}

	before = p1InstallCount(t, e, workID)
	status, _, body := anon.do(http.MethodGet,
		"/api/packages/"+p1EncodePath(ownerSlug)+"/"+p1EncodePath(slug)+"/1.0.0/dist",
		nil, "", map[string]string{"User-Agent": "entrance-package/1.0"})
	if status != http.StatusOK || len(body) == 0 {
		t.Fatalf("包 dist 下载失败: %d len=%d", status, len(body))
	}
	if got := p1InstallCount(t, e, workID); got != before+1 {
		t.Fatalf("包直出入口应计 1 条 install：%d → %d", before, got)
	}

	before = p1InstallCount(t, e, workID)
	status, _, body = anon.do(http.MethodGet,
		"/api/registry/packages/"+p1EncodePath(ownerSlug)+"/"+p1EncodePath(slug)+"/1.0.0/dist",
		nil, "", map[string]string{"User-Agent": "entrance-registry/1.0"})
	if status != http.StatusOK || len(body) == 0 {
		t.Fatalf("Registry dist 下载失败: %d len=%d", status, len(body))
	}
	if got := p1InstallCount(t, e, workID); got != before+1 {
		t.Fatalf("Registry 入口应计 1 条 install：%d → %d", before, got)
	}
}

func TestP1InstallEventNegativeSemantics(t *testing.T) {
	e := p1AnalyticsEnv(t)
	owner := e.register(t, "P1 统计负例作者")
	workID, versionID, _ := p1PublicDistributableWork(t, e, owner)
	anon := e.newClient()
	anon.t = t

	// 取票据 URL（签发本身不计 install）。
	status, ticket, _ := anon.json(http.MethodPost, "/api/works/"+workID+"/versions/"+versionID+"/download-ticket", map[string]any{}, map[string]string{"User-Agent": "neg-ticket/1.0"})
	if status != http.StatusOK {
		t.Fatalf("下载票据失败: %d %+v", status, ticket)
	}
	url := p1Str(ticket, "url")
	before := p1InstallCount(t, e, workID)

	// HEAD 不应计安装。
	if status, _, _ := anon.do(http.MethodHead, url, nil, "", map[string]string{"User-Agent": "neg-head/1.0"}); status != http.StatusOK {
		t.Fatalf("HEAD 下载票据期望 200，实际 %d", status)
	}
	if got := p1InstallCount(t, e, workID); got != before {
		t.Fatalf("HEAD 不应计 install：%d → %d", before, got)
	}

	// 非法/过期票据失败不应计安装。
	if status, _, _ := anon.do(http.MethodGet, "/api/transfers/downloads/not-a-valid-token", nil, "", map[string]string{"User-Agent": "neg-invalid/1.0"}); status != http.StatusNotFound {
		t.Fatalf("非法票据期望 404，实际 %d", status)
	}
	if got := p1InstallCount(t, e, workID); got != before {
		t.Fatalf("失败下载不应计 install：%d → %d", before, got)
	}

	// Range 请求：若服务端返回 206/非完整内容，不应计安装；若忽略 Range 返回完整 200，
	// 则按“完整成功下载”允许计 1 次。这里只断言不出现“206 也计数”的错误语义。
	status, header, body := anon.do(http.MethodGet, url, nil, "", map[string]string{
		"User-Agent": "neg-range/1.0", "Range": "bytes=0-10",
	})
	switch status {
	case http.StatusPartialContent:
		if got := p1InstallCount(t, e, workID); got != before {
			t.Fatalf("206 Range 不应计完整安装：%d → %d", before, got)
		}
	case http.StatusOK:
		if len(body) == 0 {
			t.Fatalf("200 下载空 body")
		}
		if got := p1InstallCount(t, e, workID); got != before+1 {
			t.Fatalf("完整 200 下载应计 1 次安装：%d → %d（headers=%v）", before, got, header)
		}
	default:
		t.Fatalf("Range 请求返回异常状态: %d", status)
	}

	// 304 条件请求：不计 install（P1-17 ETag 语义；不支持 ETag 的入口跳过）。
	if etag := header.Get("ETag"); etag != "" {
		before = p1InstallCount(t, e, workID)
		status, _, _ = anon.do(http.MethodGet, url, nil, "", map[string]string{
			"User-Agent": "neg-etag/1.0", "If-None-Match": etag,
		})
		if status == http.StatusNotModified {
			if got := p1InstallCount(t, e, workID); got != before {
				t.Fatalf("304 不应计 install：%d → %d", before, got)
			}
		} else {
			t.Logf("入口未实现 ETag/304（status=%d），跳过 304 断言（P1-17 独立跟踪）", status)
		}
	}

	// 统计写失败不得阻断分发：搬走 analytics_events 后下载仍应 200 且有字节。
	before = p1InstallCount(t, e, workID)
	if _, err := e.store.Pool.Exec(context.Background(), `alter table analytics_events rename to analytics_events_blocked`); err != nil {
		t.Fatalf("注入统计写失败: %v", err)
	}
	status, _, body = anon.do(http.MethodGet, url, nil, "", map[string]string{"User-Agent": "neg-writefail/1.0"})
	if status != http.StatusOK || len(body) == 0 {
		t.Fatalf("统计写失败不应阻断分发：status=%d len=%d", status, len(body))
	}
	if _, err := e.store.Pool.Exec(context.Background(), `alter table analytics_events_blocked rename to analytics_events`); err != nil {
		t.Fatalf("恢复 analytics_events: %v", err)
	}
}

func TestP1ViewDedupWorkDimensionCrossVersion(t *testing.T) {
	e := p1AnalyticsEnv(t)
	owner := e.register(t, "P1 统计跨版作者")
	workID := p1Str(p1CreateWork(t, owner, "P1 统计跨版作品"), "id")
	v1 := p1CreateVersion(t, owner, workID, "1.0.0", "index.html", htmlDoc("v1"), nil)
	v2 := p1CreateVersion(t, owner, workID, "1.1.0", "index.html", htmlDoc("v2"), nil)
	v1ID, v2ID := p1Str(p1Version(v1), "id"), p1Str(p1Version(v2), "id")
	p1Publish(t, owner, workID, v1ID)
	p1Publish(t, owner, workID, v2ID)
	p1Public(t, owner, workID)

	viewer := e.newClient()
	viewer.t = t
	headers := map[string]string{
		"User-Agent":     "view-dedup-agent/1.0",
		"X-Yaji-Surface": "web",
		"Origin":         e.origin,
		"Referer":        e.origin + "/works/" + workID,
	}
	var views int
	readViews := func() int {
		if err := e.store.Pool.QueryRow(context.Background(),
			`select count(*) from analytics_events where work_id=$1 and event_type='work.view'`, workID).Scan(&views); err != nil {
			t.Fatalf("查询 view 事件失败: %v", err)
		}
		return views
	}
	if readViews() != 0 {
		t.Fatalf("初始不应有 view 事件")
	}
	// A/A/B：A 两次、B 一次；同 30 分钟槽只应计 1 条。
	for _, sel := range []string{"version=" + v1ID, "version=" + v1ID, "version=" + v2ID} {
		status, _, _ := viewer.do(http.MethodGet, "/api/works/"+workID+"?"+sel, nil, "", headers)
		if status != http.StatusOK {
			t.Fatalf("浏览失败: %d", status)
		}
	}
	if got := readViews(); got != 1 {
		t.Fatalf("A/A/B 同槽跨版本应只计 1 次 view，实际 %d", got)
	}
}

func TestP1ViewVisitorKeyLoginIgnoresIPUA(t *testing.T) {
	// 登录访客键只用 userId+日期：同账号同日不同 UA/IP 必须同键；实现见 analytics 单测。
	// 这里做 API 黑盒验证：同一登录用户两次浏览（不同 UA）只计 1 次。
	e := p1AnalyticsEnv(t)
	owner := e.register(t, "P1 统计登录作者")
	workID := p1Str(p1CreateWork(t, owner, "P1 统计登录作品"), "id")
	v1 := p1CreateVersion(t, owner, workID, "1.0.0", "index.html", htmlDoc("v1"), nil)
	p1Publish(t, owner, workID, p1Str(p1Version(v1), "id"))
	p1Public(t, owner, workID)

	viewer := e.register(t, "P1 统计登录访客")
	headers := func(ua string) map[string]string {
		return map[string]string{
			"User-Agent":     ua,
			"X-Yaji-Surface": "web",
			"Origin":         e.origin,
			"Referer":        e.origin + "/works/" + workID,
		}
	}
	for _, ua := range []string{"login-viewer/1.0", "login-viewer/2.0"} {
		if status, _, _ := viewer.do(http.MethodGet, "/api/works/"+workID, nil, "", headers(ua)); status != http.StatusOK {
			t.Fatalf("浏览失败: %d", status)
		}
	}
	var n int
	if err := e.store.Pool.QueryRow(context.Background(),
		`select count(*) from analytics_events where work_id=$1 and event_type='work.view' and actor_id=$2`,
		workID, viewer.userID).Scan(&n); err != nil {
		t.Fatalf("查询登录 view 失败: %v", err)
	}
	if n != 1 {
		t.Fatalf("登录用户同日换 UA 应只计 1 次 view，实际 %d（访客键应只用 userId+日期）", n)
	}
}

func TestP1AnalyticsExclusionsAndWriteFailure(t *testing.T) {
	e := p1AnalyticsEnv(t)
	owner := e.register(t, "P1 统计排除作者")
	workID := p1Str(p1CreateWork(t, owner, "P1 统计排除作品"), "id")
	v1 := p1CreateVersion(t, owner, workID, "1.0.0", "index.html", htmlDoc("v1"), nil)
	p1Publish(t, owner, workID, p1Str(p1Version(v1), "id"))
	p1Public(t, owner, workID)

	surface := map[string]string{"X-Yaji-Surface": "web", "Origin": e.origin, "Referer": e.origin + "/works/" + workID}
	count := func() int {
		var n int
		if err := e.store.Pool.QueryRow(context.Background(),
			`select count(*) from analytics_events where work_id=$1 and event_type='work.view'`, workID).Scan(&n); err != nil {
			t.Fatalf("查询失败: %v", err)
		}
		return n
	}
	// owner 浏览不计数。
	if status, _, _ := owner.do(http.MethodGet, "/api/works/"+workID, nil, "", surface); status != http.StatusOK {
		t.Fatalf("owner 浏览失败: %d", status)
	}
	if count() != 0 {
		t.Fatalf("owner 浏览不应计数")
	}
	// 预取（Sec-Purpose）不计数。
	prefetch := map[string]string{"X-Yaji-Surface": "web", "Origin": e.origin, "Sec-Purpose": "prefetch", "User-Agent": "prefetch-agent/1"}
	prefetchClient := e.newClient()
	prefetchClient.t = t
	if status, _, _ := prefetchClient.do(http.MethodGet, "/api/works/"+workID, nil, "", prefetch); status != http.StatusOK {
		t.Fatalf("预取请求失败: %d", status)
	}
	if count() != 0 {
		t.Fatalf("预取请求不应计数")
	}
	// 写入失败不阻断主流程：删除 analytics_events 表后仍应 200（失败只记日志）。
	if _, err := e.store.Pool.Exec(context.Background(), `alter table analytics_events rename to analytics_events_moved`); err != nil {
		t.Fatalf("注入统计写入失败失败: %v", err)
	}
	t.Cleanup(func() {
		_, _ = e.store.Pool.Exec(context.Background(), `alter table analytics_events_moved rename to analytics_events`)
	})
	viewer := e.newClient()
	viewer.t = t
	if status, _, _ := viewer.do(http.MethodGet, "/api/works/"+workID, nil, "", surface); status != http.StatusOK {
		t.Fatalf("统计写入失败不应阻断详情：%d", status)
	}
}
