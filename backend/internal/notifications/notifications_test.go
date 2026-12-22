package notifications

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"yaji/internal/db"
)

// ---------- 纯单元：payload 白名单 / 事件校验 ----------

func TestSanitizePayloadWhitelist(t *testing.T) {
	in := map[string]any{
		"workId": "wk_1", "issueId": "iss_1", "issueNumber": 3, "commentId": "cm_1",
		"actionId": "act_1", "versionId": "ver_1", "stateReason": "completed",
		"title": "Issue 标题", "actorDisplayName": "明镜",
		// 以下字段必须被丢弃：举报人身份、内部理由、私有来源/凭据。
		"reporter": "usr_reporter", "reporterId": "usr_reporter",
		"internalReason": "内部理由", "cookie": "session=1", "authorization": "Bearer x",
		"sourceUrl": "https://private.example", "nilField": nil,
	}
	got := SanitizePayload(in)
	for _, banned := range []string{"reporter", "reporterId", "internalReason", "cookie", "authorization", "sourceUrl", "nilField"} {
		if _, ok := got[banned]; ok {
			t.Fatalf("payload 不得包含 %q：%v", banned, got)
		}
	}
	for _, keep := range []string{"workId", "issueId", "issueNumber", "commentId", "actionId", "versionId", "stateReason", "title", "actorDisplayName"} {
		if _, ok := got[keep]; !ok {
			t.Fatalf("payload 白名单字段 %q 丢失：%v", keep, got)
		}
	}
	if SanitizePayload(nil) == nil {
		t.Fatal("nil payload 应返回空 map（JSON 输出 {} 而非 null）")
	}
	if len(got) != 9 {
		t.Fatalf("白名单应保留 9 个键，实际 %d: %v", len(got), got)
	}
}

func TestValidateEvent(t *testing.T) {
	if err := ValidateEvent(Event{}); !errors.Is(err, ErrMissingUser) {
		t.Fatalf("缺少 userID 应返回 ErrMissingUser: %v", err)
	}
	if err := ValidateEvent(Event{UserID: "usr_1", Type: "bogus"}); !errors.Is(err, ErrInvalidType) {
		t.Fatalf("未知类型应返回 ErrInvalidType: %v", err)
	}
	for _, typ := range []string{TypeIssueOpened, TypeIssueCommented, TypeIssueClosed, TypeIssueAssigned,
		TypeTakedown, TypeRestored, TypeAppealDecided, TypeQuarantined} {
		if err := ValidateEvent(Event{UserID: "usr_1", Type: typ}); err != nil {
			t.Fatalf("合法类型 %q 校验失败: %v", typ, err)
		}
	}
}

func TestEmitNilStore(t *testing.T) {
	if err := Emit(context.Background(), nil, Event{UserID: "usr_1", Type: TypeIssueOpened}); err == nil {
		t.Fatal("nil store 必须返回错误，不能静默成功")
	}
	if _, err := List(context.Background(), nil, "usr_1", false, 10, ""); err == nil {
		t.Fatal("nil store List 必须返回错误")
	}
	if _, err := MarkRead(context.Background(), nil, "usr_1", []string{"ntf_1"}, false); err == nil {
		t.Fatal("nil store MarkRead 必须返回错误")
	}
	if _, err := UnreadCount(context.Background(), nil, "usr_1"); err == nil {
		t.Fatal("nil store UnreadCount 必须返回错误")
	}
}

// ---------- 集成：需要 YAJI_TEST_DATABASE_URL（隔离 schema） ----------

func newIsolatedStore(t *testing.T, schema string) *db.Store {
	t.Helper()
	dbURL := strings.TrimSpace(os.Getenv("YAJI_TEST_DATABASE_URL"))
	if dbURL == "" {
		t.Skip("通知集成测试需要 YAJI_TEST_DATABASE_URL；缺少环境时跳过（不冒充通过）")
	}
	ctx := context.Background()
	adminCfg, err := pgxpool.ParseConfig(dbURL)
	if err != nil {
		t.Fatalf("解析测试数据库 DSN 失败: %v", err)
	}
	adminPool, err := pgxpool.NewWithConfig(ctx, adminCfg)
	if err != nil {
		t.Fatalf("连接测试数据库失败: %v", err)
	}
	defer adminPool.Close()
	for _, stmt := range []string{
		`drop schema if exists ` + schema + ` cascade`,
		`create schema ` + schema,
	} {
		if _, err := adminPool.Exec(ctx, stmt); err != nil {
			t.Fatalf("准备隔离 schema 失败: %v", err)
		}
	}
	cfg, err := pgxpool.ParseConfig(dbURL)
	if err != nil {
		t.Fatalf("解析测试数据库 DSN 失败: %v", err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("连接隔离 schema 失败: %v", err)
	}
	store := &db.Store{Pool: pool}
	t.Cleanup(func() {
		pool.Close()
		cleanupCfg, err := pgxpool.ParseConfig(dbURL)
		if err != nil {
			return
		}
		cleanupPool, err := pgxpool.NewWithConfig(context.Background(), cleanupCfg)
		if err != nil {
			return
		}
		defer cleanupPool.Close()
		_, _ = cleanupPool.Exec(context.Background(), `drop schema if exists `+schema+` cascade`)
	})
	return store
}

// seedNotificationFixture 建两个用户 + 一个公开作品 + 一条 Issue，供通知 FK 使用。
func seedNotificationFixture(t *testing.T, store *db.Store) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	if _, err := store.Exec(ctx, `insert into users(id,username,display_name,issuer,subject,role,status,created_at,updated_at) values
		('usr_alice','alice','Alice','https://test.invalid',gen_random_uuid(),'member','active',$1,$1),
		('usr_bob','bob','Bob','https://test.invalid',gen_random_uuid(),'member','active',$1,$1)`, now); err != nil {
		t.Fatalf("插入用户失败: %v", err)
	}
	if _, err := store.Exec(ctx, `insert into works(id,owner_id,title,kind,slug,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,issues_visibility,issues_enabled,moderation_state,created_at,updated_at)
		values('wk_notify','usr_alice','通知作品','doc','notify-work','','public',false,false,'{}','','','',1,true,'public',true,'clear',$1,$1)`, now); err != nil {
		t.Fatalf("插入作品失败: %v", err)
	}
	if _, err := store.Exec(ctx, `insert into issues(id,work_id,number,author_id,title,body,visibility,state,created_at,updated_at)
		values('iss_notify','wk_notify',1,'usr_bob','通知 Issue','', 'public','open',$1,$1)`, now); err != nil {
		t.Fatalf("插入 Issue 失败: %v", err)
	}
}

func TestEmitDedupeListMarkRead(t *testing.T) {
	store := newIsolatedStore(t, "notify_it_p2")
	ctx := context.Background()
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatalf("迁移空库到 0013 失败: %v", err)
	}
	seedNotificationFixture(t, store)

	workID, issueID, actorID := "wk_notify", "iss_notify", "usr_bob"
	// 1) 幂等：同一 dedupe_key 重试只落一条。
	opened := Event{
		UserID: "usr_alice", Type: TypeIssueOpened,
		WorkID: &workID, IssueID: &issueID, ActorID: &actorID,
		Payload:   map[string]any{"workId": workID, "issueId": issueID, "issueNumber": 1, "title": "通知 Issue", "actorDisplayName": "Bob", "reporterId": "usr_bob", "internalReason": "内部"},
		DedupeKey: "issue_opened:iss_notify",
	}
	for i := 0; i < 3; i++ {
		if err := Emit(ctx, store, opened); err != nil {
			t.Fatalf("第 %d 次 Emit 失败: %v", i+1, err)
		}
	}
	commentID := "cm_notify"
	commented := Event{
		UserID: "usr_alice", Type: TypeIssueCommented,
		WorkID: &workID, IssueID: &issueID, ActorID: &actorID,
		Payload:   map[string]any{"workId": workID, "issueId": issueID, "commentId": commentID},
		DedupeKey: "issue_commented:" + commentID + ":usr_alice",
	}
	if err := Emit(ctx, store, commented); err != nil {
		t.Fatalf("Emit commented 失败: %v", err)
	}
	if err := Emit(ctx, store, commented); err != nil {
		t.Fatalf("重复 Emit commented 失败: %v", err)
	}
	var total int
	if err := store.QueryRow(ctx, `select count(*) from notifications where user_id='usr_alice'`).Scan(&total); err != nil || total != 2 {
		t.Fatalf("去重后应只有 2 条通知: err=%v count=%d", err, total)
	}
	// payload 白名单在落库时生效。
	var payload []byte
	if err := store.QueryRow(ctx, `select payload from notifications where dedupe_key='issue_opened:iss_notify'`).Scan(&payload); err != nil {
		t.Fatalf("读取 payload 失败: %v", err)
	}
	for _, banned := range []string{"reporterId", "internalReason"} {
		if strings.Contains(string(payload), banned) {
			t.Fatalf("落库 payload 不得包含 %q: %s", banned, payload)
		}
	}

	// 2) 列表：最新在前、work 标题、payload 裁剪、未读数。
	page, err := List(ctx, store, "usr_alice", false, 10, "")
	if err != nil {
		t.Fatalf("List 失败: %v", err)
	}
	if len(page.Items) != 2 || page.UnreadCount != 2 {
		t.Fatalf("List 应 2 条/未读 2，实际 %d/%d", len(page.Items), page.UnreadCount)
	}
	if page.Items[0].Type != TypeIssueCommented || page.Items[1].Type != TypeIssueOpened {
		t.Fatalf("通知应按 created_at desc 排序: %+v", page.Items)
	}
	if page.Items[1].Work == nil || page.Items[1].Work.Title != "通知作品" || page.Items[1].Work.ID != "wk_notify" {
		t.Fatalf("通知应带 work{id,title}: %+v", page.Items[1].Work)
	}
	if _, ok := page.Items[1].Payload["reporterId"]; ok {
		t.Fatalf("List 响应不得包含举报人: %+v", page.Items[1].Payload)
	}
	if page.Items[0].ReadAt != nil {
		t.Fatalf("新通知 readAt 应为 null: %+v", page.Items[0].ReadAt)
	}

	// 3) 已读：只能标记自己的通知；他人 ID 静默忽略。
	if updated, err := MarkRead(ctx, store, "usr_bob", []string{page.Items[0].ID}, false); err != nil || updated != 0 {
		t.Fatalf("不得标记他人通知: updated=%d err=%v", updated, err)
	}
	updated, err := MarkRead(ctx, store, "usr_alice", []string{page.Items[0].ID}, false)
	if err != nil || updated != 1 {
		t.Fatalf("标记自己的通知应 updated=1: updated=%d err=%v", updated, err)
	}
	if unread, err := UnreadCount(ctx, store, "usr_alice"); err != nil || unread != 1 {
		t.Fatalf("已读 1 条后未读应为 1: unread=%d err=%v", unread, err)
	}
	unreadPage, err := List(ctx, store, "usr_alice", true, 10, "")
	if err != nil || len(unreadPage.Items) != 1 || unreadPage.UnreadCount != 1 {
		t.Fatalf("unreadOnly 列表应 1 条: len=%d unread=%d err=%v", len(unreadPage.Items), unreadPage.UnreadCount, err)
	}
	// 4) 全部已读。
	if updated, err := MarkRead(ctx, store, "usr_alice", nil, true); err != nil || updated != 1 {
		t.Fatalf("全部已读应 updated=1: updated=%d err=%v", updated, err)
	}
	if unread, _ := UnreadCount(ctx, store, "usr_alice"); unread != 0 {
		t.Fatalf("全部已读后未读应为 0，实际 %d", unread)
	}
	if _, err := MarkRead(ctx, store, "usr_alice", nil, false); !errors.Is(err, ErrMissingSelection) {
		t.Fatalf("无 ids 且 all=false 应返回 ErrMissingSelection: %v", err)
	}
}

func TestListCursorPagination(t *testing.T) {
	store := newIsolatedStore(t, "notify_it_cursor")
	ctx := context.Background()
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatalf("迁移空库失败: %v", err)
	}
	seedNotificationFixture(t, store)
	for i := 0; i < 5; i++ {
		key := "issue_opened:iss_notify:" + string(rune('a'+i))
		if err := Emit(ctx, store, Event{
			UserID: "usr_alice", Type: TypeIssueOpened, DedupeKey: key,
			Payload: map[string]any{"workId": "wk_notify"},
		}); err != nil {
			t.Fatalf("Emit %d 失败: %v", i, err)
		}
		time.Sleep(2 * time.Millisecond) // 保证 created_at 可区分
	}
	first, err := List(ctx, store, "usr_alice", false, 2, "")
	if err != nil {
		t.Fatalf("首页失败: %v", err)
	}
	if len(first.Items) != 2 || first.NextCursor == "" {
		t.Fatalf("首页应 2 条且有 nextCursor: len=%d cursor=%q", len(first.Items), first.NextCursor)
	}
	seen := map[string]bool{}
	for _, it := range first.Items {
		seen[it.ID] = true
	}
	cursor := first.NextCursor
	pages := 1
	for cursor != "" {
		p, err := List(ctx, store, "usr_alice", false, 2, cursor)
		if err != nil {
			t.Fatalf("续页失败: %v", err)
		}
		pages++
		if len(p.Items) == 0 {
			t.Fatalf("续页不应为空（cursor=%q）", cursor)
		}
		for _, it := range p.Items {
			if seen[it.ID] {
				t.Fatalf("分页出现重复通知 %s", it.ID)
			}
			seen[it.ID] = true
		}
		cursor = p.NextCursor
	}
	if pages != 3 {
		t.Fatalf("5 条 limit=2 应 3 页，实际 %d", pages)
	}
	if len(seen) != 5 {
		t.Fatalf("分页应覆盖全部 5 条通知，实际 %d", len(seen))
	}
	if _, err := List(ctx, store, "usr_alice", false, 2, "!!!not-base64"); err == nil {
		t.Fatal("非法游标必须返回错误（invalid_cursor），不能静默忽略")
	}
}
