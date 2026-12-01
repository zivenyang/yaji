package analytics

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ---------- 纯函数：访客键 / 请求过滤 / 去重判定 ----------

func TestVisitorKey(t *testing.T) {
	day := time.Date(2026, 12, 1, 10, 30, 0, 0, time.UTC)
	secret := "instance-secret"
	ip := "203.0.113.9"
	ua := "Mozilla/5.0 (Macintosh) Chrome/120"
	key := VisitorKey(secret, "usr_actor", ip, ua, day)
	if len(key) != 32 {
		t.Fatalf("visitor key 长度 = %d，want 32 hex", len(key))
	}
	if _, err := hex.DecodeString(key); err != nil {
		t.Fatalf("visitor key 不是 hex：%v", err)
	}
	// 确定性；同日不同时刻相同；跨天不同。
	if again := VisitorKey(secret, "usr_actor", ip, ua, day.Add(2*time.Hour)); again != key {
		t.Fatalf("同一天应得到相同 visitor key")
	}
	if nextDay := VisitorKey(secret, "usr_actor", ip, ua, day.Add(24*time.Hour)); nextDay == key {
		t.Fatalf("跨天应得到不同 visitor key")
	}
	for _, other := range []string{
		VisitorKey("other-secret", "usr_actor", ip, ua, day),
		VisitorKey(secret, "usr_other", ip, ua, day),
	} {
		if other == key {
			t.Fatalf("不同 secret/user 应得到不同 visitor key")
		}
	}
	// P1-12：登录访客键只用 userId+日期，不混 IP/UA；同用户换网络/设备同日必须同键。
	if same := VisitorKey(secret, "usr_actor", "198.51.100.1", "OtherUA", day); same != key {
		t.Fatalf("登录用户换 IP/UA 后 visitor key 不应变化（只用 userId+日期）")
	}
	// 匿名访客仍按 IP/UA+日期区分。
	anon := VisitorKey(secret, "", ip, ua, day)
	anonOtherIP := VisitorKey(secret, "", "198.51.100.1", ua, day)
	anonOtherUA := VisitorKey(secret, "", ip, "OtherUA", day)
	if anon == anonOtherIP || anon == anonOtherUA {
		t.Fatalf("匿名访客应由 IP/UA 区分")
	}
	if anon == key {
		t.Fatalf("登录与匿名访客键不应相同")
	}
	// 不包含原始 IP/UA/用户 ID 明文。
	for _, raw := range []string{ip, "Mozilla", "Chrome", "usr_actor"} {
		if strings.Contains(key, raw) {
			t.Fatalf("visitor key 泄露原始输入 %q", raw)
		}
	}
}

func TestIsTrackableRequest(t *testing.T) {
	tests := []struct {
		name    string
		method  string
		ua      string
		purpose string
		want    bool
	}{
		{"普通 GET", "GET", "Mozilla/5.0 Chrome/120", "", true},
		{"HEAD", "HEAD", "Mozilla/5.0 Chrome/120", "", false},
		{"Googlebot", "GET", "Mozilla/5.0 (compatible; Googlebot/2.1)", "", false},
		{"爬虫", "GET", "MyCrawler/1.0", "", false},
		{"headless", "GET", "HeadlessChrome/120", "", false},
		{"curl", "GET", "curl/8.5.0", "", false},
		{"预取", "GET", "Mozilla/5.0 Chrome/120", "prefetch", false},
		{"prerender", "GET", "Mozilla/5.0 Chrome/120", "prerender", false},
		{"空 UA", "GET", "", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsTrackableRequest(tt.method, tt.ua, tt.purpose); got != tt.want {
				t.Fatalf("IsTrackableRequest(%q,%q,%q) = %v, want %v", tt.method, tt.ua, tt.purpose, got, tt.want)
			}
		})
	}
}

func baseEvent(eventType string) Event {
	return Event{
		Type: eventType, WorkID: "wk_1", VersionID: "ver_1", OwnerID: "usr_owner",
		ActorID: "usr_actor", IP: "203.0.113.9", UserAgent: "Mozilla/5.0 Chrome/120",
		Method: "GET", Surface: "web", SameOrigin: true, Source: "web",
		Now: time.Date(2026, 12, 1, 10, 17, 0, 0, time.UTC),
	}
}

func TestDecideWorkView(t *testing.T) {
	secret := "s"
	ev := baseEvent(EventWorkView)
	dec := Decide(secret, ev)
	if !dec.Record || dec.BucketKey != "2026-12-01T10:00" || dec.BucketDate != "2026-12-01" {
		t.Fatalf("浏览事件判定错误：%+v", dec)
	}
	if want := VisitorKey(secret, ev.ActorID, ev.IP, ev.UserAgent, ev.Now); dec.VisitorKey != want {
		t.Fatalf("visitor key = %q, want %q", dec.VisitorKey, want)
	}
	// 30 分钟槽：10:59 → 10:30。
	ev.Now = time.Date(2026, 12, 1, 10, 59, 0, 0, time.UTC)
	if dec := Decide(secret, ev); dec.BucketKey != "2026-12-01T10:30" {
		t.Fatalf("10:59 bucket = %q", dec.BucketKey)
	}
	// 11:00 → 11:00。
	ev.Now = time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC)
	if dec := Decide(secret, ev); dec.BucketKey != "2026-12-01T11:00" {
		t.Fatalf("11:00 bucket = %q", dec.BucketKey)
	}
}

func TestDecideSkips(t *testing.T) {
	secret := "s"
	tests := []struct {
		name   string
		mutate func(*Event)
		reason string
	}{
		{"未知类型", func(ev *Event) { ev.Type = "work.install" }, "未知事件类型"},
		{"缺少作品", func(ev *Event) { ev.WorkID = "" }, "缺少作品 ID"},
		{"HEAD", func(ev *Event) { ev.Method = "HEAD" }, "HEAD/bot/预取"},
		{"bot", func(ev *Event) { ev.UserAgent = "Googlebot/2.1" }, "HEAD/bot/预取"},
		{"预取", func(ev *Event) { ev.Purpose = "prefetch" }, "HEAD/bot/预取"},
		{"所有者自己", func(ev *Event) { ev.ActorID = ev.OwnerID }, "所有者或管理员"},
		{"管理员", func(ev *Event) { ev.ActorAdmin = true }, "所有者或管理员"},
		{"非 Web 浏览", func(ev *Event) { ev.Surface = "mcp" }, "Web 详情"},
		{"不同源浏览", func(ev *Event) { ev.SameOrigin = false }, "不同源"},
		{"预览缺版本", func(ev *Event) { ev.Type = EventVersionPreview; ev.VersionID = "" }, "缺少版本"},
		{"安装缺版本", func(ev *Event) { ev.Type = EventVersionInstall; ev.VersionID = "" }, "缺少版本"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ev := baseEvent(EventWorkView)
			tt.mutate(&ev)
			dec := Decide(secret, ev)
			if dec.Record {
				t.Fatalf("应跳过记录：%+v", dec)
			}
			if !strings.Contains(dec.Reason, tt.reason) {
				t.Fatalf("原因 = %q, want 包含 %q", dec.Reason, tt.reason)
			}
		})
	}
}

func TestDecidePreviewInstallFork(t *testing.T) {
	secret := "s"
	for _, eventType := range []string{EventVersionPreview, EventVersionInstall, EventWorkFork} {
		t.Run(eventType, func(t *testing.T) {
			ev := baseEvent(eventType)
			ev.Surface = "" // 预览/安装/Fork 不要求 web surface
			dec := Decide(secret, ev)
			if !dec.Record {
				t.Fatalf("%s 应记录：%+v", eventType, dec)
			}
			if dec.BucketKey != "2026-12-01" {
				t.Fatalf("%s 应按自然日去重，bucket = %q", eventType, dec.BucketKey)
			}
			// 匿名访客也可记录，visitor key 不含明文。
			anon := ev
			anon.ActorID = ""
			adec := Decide(secret, anon)
			if !adec.Record || strings.Contains(adec.VisitorKey, anon.IP) {
				t.Fatalf("匿名事件判定错误：%+v", adec)
			}
		})
	}
}

// ---------- 写库流程（注入伪 Queryer） ----------

type execCall struct {
	sql  string
	args []any
}

type fakeQueryer struct {
	calls []execCall
	tags  []pgconn.CommandTag
	errs  []error
}

func (f *fakeQueryer) Exec(_ context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	idx := len(f.calls)
	f.calls = append(f.calls, execCall{sql: sql, args: args})
	if idx < len(f.errs) && f.errs[idx] != nil {
		return pgconn.CommandTag{}, f.errs[idx]
	}
	if idx < len(f.tags) {
		return f.tags[idx], nil
	}
	return pgconn.NewCommandTag("INSERT 0 1"), nil
}

func (f *fakeQueryer) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, errors.New("fake: Query 不应被调用")
}

func (f *fakeQueryer) QueryRow(context.Context, string, ...any) pgx.Row {
	return fakeRow{}
}

type fakeRow struct{}

func (fakeRow) Scan(...any) error { return errors.New("fake: Scan 不应被调用") }

func seenFirst() pgconn.CommandTag { return pgconn.NewCommandTag("INSERT 0 1") }
func seenDuplicate() pgconn.CommandTag {
	return pgconn.NewCommandTag("INSERT 0 0")
}

func TestRecordTxFirstEvent(t *testing.T) {
	q := &fakeQueryer{}
	ev := baseEvent(EventWorkView)
	res, err := RecordTx(context.Background(), q, "secret", ev)
	if err != nil {
		t.Fatalf("RecordTx error: %v", err)
	}
	if !res.Recorded || !strings.HasPrefix(res.EventID, "evt_") {
		t.Fatalf("首次事件应记录：%+v", res)
	}
	if len(q.calls) != 3 {
		t.Fatalf("应执行 3 条 SQL（seen/events/count），got %d", len(q.calls))
	}
	if !strings.Contains(q.calls[0].sql, "analytics_seen") || !strings.Contains(q.calls[0].sql, "on conflict do nothing") {
		t.Fatalf("第一条 SQL 应为去重写入：%s", q.calls[0].sql)
	}
	if !strings.Contains(q.calls[1].sql, "analytics_events") {
		t.Fatalf("第二条 SQL 应为原始事件：%s", q.calls[1].sql)
	}
	if !strings.Contains(q.calls[2].sql, "view_count") {
		t.Fatalf("浏览事件应递增 view_count：%s", q.calls[2].sql)
	}
	// 原始 IP/UA 不得出现在任何 SQL 参数中。
	for _, call := range q.calls {
		for _, arg := range call.args {
			text := fmt.Sprint(arg)
			if strings.Contains(text, ev.IP) || strings.Contains(text, ev.UserAgent) {
				t.Fatalf("SQL 参数泄露原始 IP/UA：%v", arg)
			}
		}
	}
	// 去重键与自然日正确。
	args := q.calls[0].args
	if len(args) != 6 || args[0] != res.VisitorKey || args[1] != ev.WorkID || args[2] != EventWorkView {
		t.Fatalf("analytics_seen 参数 = %v", args)
	}
	if args[5] != "2026-12-01" {
		t.Fatalf("bucket_date = %v", args[5])
	}
}

func TestRecordTxViewDedupWorkDimension(t *testing.T) {
	// 同一访客 30 分钟内访问同一作品的 A、A、B 三个版本：analytics_seen 的 version_id
	// 必须恒为空（work 维度），从而跨版本只计 1 次；原始事件仍可记录具体版本。
	// 调用序列：第 1 次 seen/events/update 占 3 条，第 2 次 seen 为第 4 条（重复）。
	q := &fakeQueryer{tags: []pgconn.CommandTag{seenFirst(), seenFirst(), seenFirst(), seenDuplicate()}}
	ev := baseEvent(EventWorkView)
	ev.VersionID = "ver_A"
	first, err := RecordTx(context.Background(), q, "secret", ev)
	if err != nil || !first.Recorded {
		t.Fatalf("首个浏览事件应记录：%+v %v", first, err)
	}
	if len(q.calls) == 0 {
		t.Fatalf("缺少 analytics_seen 写入")
	}
	if args := q.calls[0].args; len(args) < 4 || args[3] != "" {
		t.Fatalf("work.view 的 analytics_seen.version_id 必须为空（work 维度去重），got %v", args)
	}
	// 同槽不同版本：重复判定（seen 返回 0 行）后不应再写 events。
	ev.VersionID = "ver_B"
	second, err := RecordTx(context.Background(), q, "secret", ev)
	if err != nil {
		t.Fatalf("第二个浏览事件不应报错：%v", err)
	}
	if second.Recorded {
		t.Fatalf("同槽同作品跨版本不应重复计数：%+v", second)
	}
	// 首次 3 条（seen/events/update）+ 重复 1 条（seen）= 4 条。
	if len(q.calls) != 4 {
		t.Fatalf("重复事件只应再执行 1 条去重 SQL，got %d 条", len(q.calls))
	}
}

func TestCleanupRetention(t *testing.T) {
	q := &fakeQueryer{tags: []pgconn.CommandTag{pgconn.NewCommandTag("DELETE 3"), pgconn.NewCommandTag("DELETE 7")}}
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	res, err := Cleanup(context.Background(), q, now, 30*24*time.Hour)
	if err != nil {
		t.Fatalf("Cleanup error: %v", err)
	}
	if res.EventsDeleted != 3 || res.SeenDeleted != 7 {
		t.Fatalf("清理计数错误：%+v", res)
	}
	if len(q.calls) != 2 {
		t.Fatalf("应执行 2 条 DELETE，got %d", len(q.calls))
	}
	if !strings.Contains(q.calls[0].sql, "analytics_events") || !strings.Contains(q.calls[0].sql, "occurred_at") {
		t.Fatalf("第一条应清理 analytics_events：%s", q.calls[0].sql)
	}
	if !strings.Contains(q.calls[1].sql, "analytics_seen") || !strings.Contains(q.calls[1].sql, "bucket_date") {
		t.Fatalf("第二条应清理 analytics_seen：%s", q.calls[1].sql)
	}
	want := now.Add(-30 * 24 * time.Hour)
	for _, args := range [][]any{q.calls[0].args, q.calls[1].args} {
		if len(args) != 1 {
			t.Fatalf("清理参数应只有 cutoff：%v", args)
		}
		ts, ok := args[0].(time.Time)
		if !ok || !ts.Equal(want) {
			t.Fatalf("cutoff = %v，want %v", args[0], want)
		}
	}
	// 零/负保留期不做任何删除。
	before := len(q.calls)
	if _, err := Cleanup(context.Background(), q, now, 0); err != nil {
		t.Fatalf("零保留期不应报错：%v", err)
	}
	if len(q.calls) != before {
		t.Fatalf("零保留期不应执行 DELETE")
	}
}

func TestRecordTxDuplicate(t *testing.T) {
	q := &fakeQueryer{tags: []pgconn.CommandTag{seenDuplicate()}}
	res, err := RecordTx(context.Background(), q, "secret", baseEvent(EventWorkView))
	if err != nil {
		t.Fatalf("重复事件不应报错：%v", err)
	}
	if res.Recorded {
		t.Fatalf("去重窗口内不应重复记录")
	}
	if !strings.Contains(res.Reason, "去重") {
		t.Fatalf("原因 = %q", res.Reason)
	}
	if len(q.calls) != 1 {
		t.Fatalf("重复事件只应执行去重 SQL，got %d 条", len(q.calls))
	}
}

func TestRecordTxInstallIncrementsInstallCount(t *testing.T) {
	q := &fakeQueryer{}
	ev := baseEvent(EventVersionInstall)
	ev.Surface = ""
	res, err := RecordTx(context.Background(), q, "secret", ev)
	if err != nil || !res.Recorded {
		t.Fatalf("安装事件应记录：%+v %v", res, err)
	}
	if len(q.calls) != 3 || !strings.Contains(q.calls[2].sql, "install_count") {
		t.Fatalf("安装事件应递增 install_count：%v", q.calls)
	}
	// 事件行应带 version_id。
	if args := q.calls[1].args; len(args) < 3 || args[2] != ev.VersionID {
		t.Fatalf("analytics_events 参数 = %v", args)
	}
}

func TestRecordTxSkipsPIIEvents(t *testing.T) {
	q := &fakeQueryer{}
	ev := baseEvent(EventWorkView)
	ev.ActorID = ev.OwnerID // 所有者自浏览
	res, err := RecordTx(context.Background(), q, "secret", ev)
	if err != nil {
		t.Fatalf("跳过事件不应报错：%v", err)
	}
	if res.Recorded || len(q.calls) != 0 {
		t.Fatalf("所有者事件不应写库：%+v", res)
	}
}

func TestRecordTxFailureReturnedNotPanic(t *testing.T) {
	boom := errors.New("db down")
	q := &fakeQueryer{errs: []error{boom}}
	res, err := RecordTx(context.Background(), q, "secret", baseEvent(EventWorkView))
	if !errors.Is(err, boom) {
		t.Fatalf("应返回数据库错误供调用方忽略/记录，err=%v", err)
	}
	if res.Recorded {
		t.Fatalf("失败时不应标记 Recorded")
	}
}
