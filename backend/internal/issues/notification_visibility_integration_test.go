package issues_test

// AR-5 通知投递可见性（真实 PostgreSQL 集成测试，隔离库）。
//
// 覆盖产品代码中的新语义：
//   - 投递前接收者失权（Issue 隐藏）→ suppressed 终态，不落 notifications 行，
//     未读计数为 0（正文/对象引用/未读计数均无侧漏）；
//   - 同一 suppressed 登记不会因目标之后恢复可见而被批量重投；
//   - 事实读取依赖故障 → 保留可重试（failed + 退避），恢复后合法投递恰好一份，
//     重复 Dispatch 不产生重复通知。
//
// 运行方式（隔离库，禁止开发库）：
//
//	YAJI_TEST_DATABASE_URL=postgres://... go test ./internal/issues -run NotificationVisibility -count=1 -v

import (
	"context"
	"strings"
	"testing"
	"time"

	"yaji/internal/db"
	"yaji/internal/issues"
	"yaji/internal/notifications"
)

type ar5OutboxState struct {
	Status       string     `db:"status"`
	Attempts     int        `db:"attempts"`
	SuppressedAt *time.Time `db:"suppressed_at"`
	LastError    *string    `db:"last_error"`
}

func ar5EnqueueIssueNotification(t *testing.T, store *db.Store, userID, dedupeKey, issueID, workID string) {
	t.Helper()
	if err := notifications.Enqueue(context.Background(), store, notifications.Event{
		UserID: userID, Type: notifications.TypeIssueOpened,
		WorkID: &workID, IssueID: &issueID,
		Payload:   map[string]any{"title": "AR5 通知可见性测试"},
		DedupeKey: dedupeKey,
	}); err != nil {
		t.Fatalf("登记待投递通知失败: %v", err)
	}
}

func ar5OutboxStateOf(t *testing.T, store *db.Store, dedupeKey string) ar5OutboxState {
	t.Helper()
	row, err := db.One[ar5OutboxState](context.Background(), store,
		`select status, attempts, suppressed_at, last_error from notification_outbox where dedupe_key=$1`, dedupeKey)
	if err != nil {
		t.Fatalf("读取 outbox 状态失败（%s）: %v", dedupeKey, err)
	}
	return *row
}

func ar5NotificationCount(t *testing.T, store *db.Store, dedupeKey string) int64 {
	t.Helper()
	var count int64
	if err := store.QueryRow(context.Background(),
		`select count(*) from notifications where dedupe_key=$1`, dedupeKey).Scan(&count); err != nil {
		t.Fatalf("读取通知数失败（%s）: %v", dedupeKey, err)
	}
	return count
}

func ar5SeedIssueFixture(t *testing.T, workVisibility string) (store *db.Store, owner, author, workID string, issue *issues.Issue) {
	t.Helper()
	store = issuesStore(t)
	owner = seedUser(t, store, "member")
	author = seedUser(t, store, "member")
	workID = seedWork(t, store, owner, workVisibility, "public", true)
	svc := issues.New(store)
	created, err := svc.Create(context.Background(), issues.CreateInput{
		WorkID: workID, ActorID: author, ActorDisplayName: "AR5 通知作者",
		Title: "AR5 通知可见性测试", Now: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("创建测试 Issue 失败: %v", err)
	}
	return store, owner, author, workID, created
}

// TestIntegrationNotificationDispatchSuppressesUnreadableIssue 覆盖“投递前失权”。
func TestIntegrationNotificationDispatchSuppressesUnreadableIssue(t *testing.T) {
	store, owner, author, workID, issue := ar5SeedIssueFixture(t, "public")
	ctx := context.Background()
	outsider := seedUser(t, store, "member")

	// 先结清创建 Issue 时登记的 owner 通知，避免污染后续断言。
	if _, _, err := notifications.Dispatch(ctx, store, 500); err != nil {
		t.Fatalf("初始投递失败: %v", err)
	}
	// 管理员隐藏 Issue：参与者（作者）与普通读者均不可读，owner 仍可读。
	if _, err := store.Exec(ctx, `update issues set hidden_at=now(), hidden_by=$2, hidden_reason='AR5 可见性测试'
		where id=$1`, issue.ID, owner); err != nil {
		t.Fatalf("注入 Issue 隐藏失败: %v", err)
	}

	prefix := "it-ar5-vis:" + issue.ID + ":"
	keys := map[string]string{
		"owner":    prefix + "owner",
		"author":   prefix + "author",
		"outsider": prefix + "outsider",
	}
	ar5EnqueueIssueNotification(t, store, owner, keys["owner"], issue.ID, workID)
	ar5EnqueueIssueNotification(t, store, author, keys["author"], issue.ID, workID)
	ar5EnqueueIssueNotification(t, store, outsider, keys["outsider"], issue.ID, workID)

	if _, _, err := notifications.Dispatch(ctx, store, 500); err != nil {
		t.Fatalf("可见性复核投递失败: %v", err)
	}

	ownerState := ar5OutboxStateOf(t, store, keys["owner"])
	if ownerState.Status != "sent" || ownerState.SuppressedAt != nil {
		t.Fatalf("owner 可读，应正常投递: %+v", ownerState)
	}
	for _, who := range []string{"author", "outsider"} {
		state := ar5OutboxStateOf(t, store, keys[who])
		if state.Status != "suppressed" || state.SuppressedAt == nil {
			t.Fatalf("%s 已失权，应为 suppressed 且记录 suppressed_at: %+v", who, state)
		}
		if state.LastError == nil || !strings.Contains(*state.LastError, "issue_not_readable") {
			t.Fatalf("%s 抑制原因应可审计: %+v", who, state)
		}
		if n := ar5NotificationCount(t, store, keys[who]); n != 0 {
			t.Fatalf("%s 被抑制后不得产生通知行，实际 %d", who, n)
		}
	}
	if n := ar5NotificationCount(t, store, keys["owner"]); n != 1 {
		t.Fatalf("owner 应恰好一条通知，实际 %d", n)
	}
	// 未读计数不泄露被抑制对象。
	for who, userID := range map[string]string{"author": author, "outsider": outsider} {
		if unread, err := notifications.UnreadCount(ctx, store, userID); err != nil || unread != 0 {
			t.Fatalf("%s 未读数应为 0，实际 %d（err=%v）", who, unread, err)
		}
	}

	// 恢复可见后不得批量重投历史 suppressed 事件（终态）。
	if _, err := store.Exec(ctx, `update issues set hidden_at=null, hidden_by=null, hidden_reason=null where id=$1`, issue.ID); err != nil {
		t.Fatalf("恢复 Issue 可见失败: %v", err)
	}
	ar5EnqueueIssueNotification(t, store, author, keys["author"], issue.ID, workID)
	if _, _, err := notifications.Dispatch(ctx, store, 500); err != nil {
		t.Fatalf("恢复后重复投递失败: %v", err)
	}
	if state := ar5OutboxStateOf(t, store, keys["author"]); state.Status != "suppressed" {
		t.Fatalf("suppressed 为终态，恢复可见后不应重投: %+v", state)
	}
	if n := ar5NotificationCount(t, store, keys["author"]); n != 0 {
		t.Fatalf("恢复可见后仍不得补投历史事件，实际 %d", n)
	}
}

// TestIntegrationNotificationDispatchRetriesDependencyFailure 覆盖“依赖故障可重试”。
func TestIntegrationNotificationDispatchRetriesDependencyFailure(t *testing.T) {
	store, owner, author, workID, issue := ar5SeedIssueFixture(t, "public")
	ctx := context.Background()
	if _, _, err := notifications.Dispatch(ctx, store, 500); err != nil {
		t.Fatalf("初始投递失败: %v", err)
	}
	prefix := "it-ar5-dep:" + issue.ID + ":"
	ownerKey, authorKey := prefix+"owner", prefix+"author"
	ar5EnqueueIssueNotification(t, store, owner, ownerKey, issue.ID, workID)
	ar5EnqueueIssueNotification(t, store, author, authorKey, issue.ID, workID)

	// 故障注入：临时重命名 issues 表，使可见性事实读取失败（依赖故障，不是失权）。
	if _, err := store.Exec(ctx, `alter table issues rename to issues_ar5_dependency_fault`); err != nil {
		t.Fatalf("注入依赖故障失败: %v", err)
	}
	restored := false
	defer func() {
		if !restored {
			_, _ = store.Exec(context.Background(), `alter table issues_ar5_dependency_fault rename to issues`)
		}
	}()
	if _, _, err := notifications.Dispatch(ctx, store, 500); err != nil {
		t.Fatalf("依赖故障时 Dispatch 不应整体报错: %v", err)
	}
	for _, key := range []string{ownerKey, authorKey} {
		state := ar5OutboxStateOf(t, store, key)
		if state.Status != "failed" || state.Attempts < 1 {
			t.Fatalf("依赖故障应保留可重试 failed: %+v", state)
		}
		if n := ar5NotificationCount(t, store, key); n != 0 {
			t.Fatalf("依赖故障时不得投递，实际 %d", n)
		}
	}
	if _, err := store.Exec(ctx, `alter table issues_ar5_dependency_fault rename to issues`); err != nil {
		t.Fatalf("恢复 issues 表失败: %v", err)
	}
	restored = true

	// 让退避立即到期（隔离库夹具写），恢复后合法投递恰好一份。
	if _, err := store.Exec(ctx, `update notification_outbox set next_attempt_at=now()
		where dedupe_key in ($1,$2)`, ownerKey, authorKey); err != nil {
		t.Fatalf("夹具写 next_attempt_at 失败: %v", err)
	}
	if _, _, err := notifications.Dispatch(ctx, store, 500); err != nil {
		t.Fatalf("恢复后投递失败: %v", err)
	}
	for _, key := range []string{ownerKey, authorKey} {
		state := ar5OutboxStateOf(t, store, key)
		if state.Status != "sent" || state.SuppressedAt != nil {
			t.Fatalf("恢复后应合法投递: %+v", state)
		}
		if n := ar5NotificationCount(t, store, key); n != 1 {
			t.Fatalf("恢复后应恰好一条通知，实际 %d", n)
		}
	}
	// 重复投递不产生重复通知。
	if _, _, err := notifications.Dispatch(ctx, store, 500); err != nil {
		t.Fatalf("重复投递失败: %v", err)
	}
	for _, key := range []string{ownerKey, authorKey} {
		if n := ar5NotificationCount(t, store, key); n != 1 {
			t.Fatalf("重复投递不得产生重复通知，实际 %d", n)
		}
	}
}
