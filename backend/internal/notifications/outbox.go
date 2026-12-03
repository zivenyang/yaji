package notifications

// 事务性通知待投递（远程 MCP 候选 AR-5）。
//
// 领域命令（Issue resolve 等）在提交事务内调用 Enqueue，把通知先登记到
// notification_outbox；提交后由 Dispatch 幂等投递到 notifications。投递失败
// 只更新 attempts/next_attempt_at，不改变业务终态；同一 dedupe_key 唯一，
// 重投不会产生重复通知。不引入外部队列。

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"yaji/internal/db"
	"yaji/internal/ids"
)

// OutboxRow 是待投递通知。
type OutboxRow struct {
	ID        string          `db:"id"`
	UserID    string          `db:"user_id"`
	Type      string          `db:"type"`
	WorkID    *string         `db:"work_id"`
	IssueID   *string         `db:"issue_id"`
	ActorID   *string         `db:"actor_id"`
	Payload   json.RawMessage `db:"payload"`
	DedupeKey string          `db:"dedupe_key"`
	Status    string          `db:"status"`
	Attempts  int             `db:"attempts"`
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
	payload, err := json.Marshal(SanitizePayload(e.Payload))
	if err != nil {
		return fmt.Errorf("通知 payload 序列化失败: %w", err)
	}
	_, err = store.Exec(ctx, `insert into notification_outbox
		(id,user_id,type,work_id,issue_id,actor_id,payload,dedupe_key,status,created_at)
		values($1,$2,$3,$4,$5,$6,$7,$8,'pending',now())
		on conflict (user_id, dedupe_key) do nothing`,
		ids.New("nout"), e.UserID, e.Type, e.WorkID, e.IssueID, e.ActorID, payload, key)
	if err != nil {
		return fmt.Errorf("登记待投递通知失败: %w", err)
	}
	return nil
}

// Dispatch 投递到期通知并返回本次成功/失败数。单实例进程内调用；
// notifications 的 dedupe_key 唯一索引保证重投幂等。
func Dispatch(ctx context.Context, store *db.Store, limit int) (sent, failed int, err error) {
	if store == nil {
		return 0, 0, fmt.Errorf("notifications.Dispatch: store 为空")
	}
	if limit <= 0 {
		limit = 50
	}
	rows, err := db.All[OutboxRow](ctx, store, `select id,user_id,type,work_id,issue_id,actor_id,payload,dedupe_key,status,attempts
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
		emitErr := Emit(ctx, store, Event{
			UserID: row.UserID, Type: row.Type, WorkID: row.WorkID, IssueID: row.IssueID,
			ActorID: row.ActorID, Payload: payload, DedupeKey: row.DedupeKey,
		})
		if emitErr != nil {
			failed++
			_, uerr := store.Exec(ctx, `update notification_outbox
				set status='failed', attempts=attempts+1,
				    next_attempt_at=now() + make_interval(secs => least(3600, 15 * power(2, attempts))),
				    last_error=$2
				where id=$1`, row.ID, emitErr.Error())
			if uerr != nil {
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
