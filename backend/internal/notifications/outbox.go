package notifications

// 事务性通知待投递（远程 MCP 候选 AR-5）。
//
// 领域命令（Issue resolve 等）在提交事务内调用 Enqueue，把通知先登记到
// notification_outbox；提交后由 Dispatch 幂等投递到 notifications。投递失败
// 只更新 attempts/next_attempt_at，不改变业务终态；同一 dedupe_key 唯一，
// 重投不会产生重复通知。不引入外部队列。
//
// 投递前可见性复核（AR-5）：
//   - 带 issue_id 的通知在 Emit 前用读取侧同一策略（issuevis → policy.EvaluateIssue）
//     复核接收者“当前”能否读该 Issue；
//   - 依赖故障（读事实失败）→ 保持可重试（failed + 指数退避），不得投递；
//   - 确定不可读（Issue/作品/账号不存在、账号非 active、策略拒绝）→ suppressed，
//     不产生 notifications 行，因此正文/对象引用/未读计数都不会侧漏；
//   - suppressed 是终态，历史事件不因之后恢复可见而批量重投（与 plan §2.5 一致）。
//
// 社区提醒复核公开版本、创作关系、订阅时间和静音设置。治理通知独立投递。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"yaji/internal/db"
	"yaji/internal/ids"
	"yaji/internal/notifications/issuevis"
)

// OutboxRow 是待投递通知。
type OutboxRow struct {
	ResolutionRevision *int64          `db:"resolution_revision" json:"-"`
	TopicLinkID        *int64          `db:"topic_link_id" json:"-"`
	ID                 string          `db:"id"`
	UserID             string          `db:"user_id"`
	Type               string          `db:"type"`
	WorkID             *string         `db:"work_id"`
	IssueID            *string         `db:"issue_id"`
	ActorID            *string         `db:"actor_id"`
	Payload            json.RawMessage `db:"payload"`
	DedupeKey          string          `db:"dedupe_key"`
	Status             string          `db:"status"`
	Attempts           int             `db:"attempts"`
	CreatedAt          time.Time       `db:"created_at"`
}

// Enqueue 在调用方当前事务/上下文中登记一条待投递通知；dedupe_key 必须非空。
func Enqueue(ctx context.Context, store *db.Store, e Event) error {
	if store == nil {
		return fmt.Errorf("notifications.Enqueue: store 为空")
	}
	if err := ValidateEvent(e); err != nil {
		return err
	}
	key := strings.TrimSpace(e.DedupeKey)
	if key == "" {
		return fmt.Errorf("notifications.Enqueue: dedupe_key 不能为空")
	}
	payload, err := json.Marshal(eventPayload(e.Type, e.Payload))
	if err != nil {
		return fmt.Errorf("通知 payload 序列化失败: %w", err)
	}
	_, err = store.Exec(ctx, `insert into notification_outbox
		(id,user_id,type,work_id,issue_id,actor_id,payload,dedupe_key,status,created_at,resolution_revision,topic_link_id)
		values($1,$2,$3,$4,$5,$6,$7,$8,'pending',statement_timestamp(),$9,$10)
		on conflict (user_id, dedupe_key) do nothing`,
		ids.New("nout"), e.UserID, e.Type, e.WorkID, e.IssueID, e.ActorID, payload, key, e.ResolutionRevision, e.TopicLinkID)
	if err != nil {
		return fmt.Errorf("登记待投递通知失败: %w", err)
	}
	return nil
}

// issueDeliverable 在投递前复核接收者当前能否读该 Issue。
//
// 返回 (suppress, reason, err)：
//   - err != nil：事实读取依赖故障，调用方必须保留可重试，不得投递；
//   - suppress=true：确定不可读，调用方标记 suppressed（终态），不得投递；
//   - 其余：可投递。
func issueDeliverable(ctx context.Context, store *db.Store, row *OutboxRow) (bool, string, error) {
	issueID := ""
	if row.IssueID != nil {
		issueID = strings.TrimSpace(*row.IssueID)
	}
	if issueID == "" {
		// 非 Issue 通知沿用既有投递语义（读取侧同样不做 Issue 过滤）。
		return false, "", nil
	}
	viewer, active, err := issuevis.ViewerForUser(ctx, store, row.UserID)
	if err != nil {
		return false, "", fmt.Errorf("复核通知接收者账号失败: %w", err)
	}
	if !active {
		// 账号不存在或非 active：确定不可读，抑制且不落通知。
		return true, "recipient_inactive", nil
	}
	d, err := issuevis.Evaluate(ctx, store, viewer, issueID)
	if errors.Is(err, issuevis.ErrNotFound) {
		return true, "target_not_found", nil
	}
	if err != nil {
		return false, "", fmt.Errorf("复核通知目标可见性失败: %w", err)
	}
	if !d.Allowed {
		reason := "issue_not_readable"
		if d.ErrorCode != "" {
			reason += ":" + d.ErrorCode
		}
		return true, reason, nil
	}
	return false, "", nil
}

// Dispatch 投递到期通知并返回本次成功/失败数。单实例进程内调用；
// notifications 的 dedupe_key 唯一索引保证重投幂等。
//
// Issue 通知在 Emit 前复核接收者当前可读性（见文件头）；确定不可读的登记
// 置 suppressed（终态），依赖故障置 failed + 退避，二者都不会产生通知行。
func Dispatch(ctx context.Context, store *db.Store, limit int) (sent, failed int, err error) {
	if store == nil {
		return 0, 0, fmt.Errorf("notifications.Dispatch: store 为空")
	}
	if limit <= 0 {
		limit = 50
	}
	rows, err := db.All[OutboxRow](ctx, store, `select id,user_id,type,work_id,issue_id,actor_id,payload,dedupe_key,status,attempts,created_at,resolution_revision,topic_link_id
		from notification_outbox
		where status in ('pending','failed') and next_attempt_at <= now()
		order by next_attempt_at limit $1`, limit)
	if err != nil {
		return 0, 0, fmt.Errorf("扫描待投递通知失败: %w", err)
	}
	for i := range rows {
		row := &rows[i]
		var payload map[string]any
		_ = json.Unmarshal(row.Payload, &payload)
		var suppress bool
		var reason string
		var checkErr error
		var eventTime time.Time
		if IsTopic(row.Type) || row.Type == TypeIssueFixed {
			eventTime = row.CreatedAt
			suppress, reason, checkErr = discussionSuppressed(ctx, store, row, payload)
		} else if IsCommunity(row.Type) {
			eventTime = row.CreatedAt
			suppress, reason, checkErr = communitySuppressed(ctx, store, row, payload)
		} else {
			// Preserve the closure time in the inbox even when delivery is delayed.
			if row.Type == TypeIssueClosed {
				eventTime = row.CreatedAt
			}
			suppress, reason, checkErr = issueDeliverable(ctx, store, row)
		}
		if checkErr != nil {
			failed++
			if uerr := markOutboxRetry(ctx, store, row.ID, checkErr.Error()); uerr != nil {
				return sent, failed, fmt.Errorf("更新待投递通知失败状态失败: %w", uerr)
			}
			continue
		}
		if suppress {
			if _, uerr := store.Exec(ctx, `update notification_outbox
				set status='suppressed', suppressed_at=now(), last_error=$2
				where id=$1`, row.ID, reason); uerr != nil {
				return sent, failed, fmt.Errorf("标记通知抑制状态失败: %w", uerr)
			}
			continue
		}
		emitErr := Emit(ctx, store, Event{
			ResolutionRevision: row.ResolutionRevision, TopicLinkID: row.TopicLinkID,
			UserID: row.UserID, Type: row.Type, WorkID: row.WorkID, IssueID: row.IssueID,
			ActorID: row.ActorID, Payload: payload, DedupeKey: row.DedupeKey, CreatedAt: eventTime,
		})
		if emitErr != nil {
			failed++
			if uerr := markOutboxRetry(ctx, store, row.ID, emitErr.Error()); uerr != nil {
				return sent, failed, fmt.Errorf("更新待投递通知失败状态失败: %w", uerr)
			}
			continue
		}
		if _, uerr := store.Exec(ctx, `update notification_outbox set status='sent', sent_at=now(), last_error=null where id=$1`, row.ID); uerr != nil {
			return sent, failed, fmt.Errorf("标记通知已投递失败: %w", uerr)
		}
		sent++
	}
	return sent, failed, nil
}

// markOutboxRetry 把一条待投递通知记为可重试失败（指数退避，上限 1h）。
func markOutboxRetry(ctx context.Context, store *db.Store, rowID, msg string) error {
	_, err := store.Exec(ctx, `update notification_outbox
		set status='failed', attempts=attempts+1,
		    next_attempt_at=now() + make_interval(secs => least(3600, 15 * power(2, attempts))),
		    last_error=$2
		where id=$1`, rowID, msg)
	return err
}

// DispatchEvery 在后台按 interval 投递，直到 ctx 取消；单实例串行。
func DispatchEvery(ctx context.Context, store *db.Store, interval time.Duration) {
	if interval <= 0 {
		interval = 5 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, _, _ = Dispatch(ctx, store, 100)
		}
	}
}
