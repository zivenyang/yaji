// Package notifications 实现 P2 站内通知（docs/publish-model-p2-plan.md §2.3）。
//
// 职责边界：
//   - Emit：事件入口，负责类型校验、payload 白名单、dedupe_key 幂等插入；
//   - List / MarkRead / UnreadCount：本人通知的读取与已读服务；
//   - View：对外 JSON（docs/api-contract.md §6.3）。
//
// 本包不依赖 HTTP 与 policy：授权（只能读自己的通知）由 policy.EvaluateNotification 判定；
// payload 只允许定位与公开信息，禁止 reporter/reporterId/internalReason、私有来源、
// Cookie/Bearer 等凭据进入任何通知响应。
package notifications

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/ids"
)

// 通知类型（与 notifications.type CHECK 约束一致）。
const (
	TypeIssueOpened    = "issue_opened"
	TypeIssueCommented = "issue_commented"
	TypeIssueClosed    = "issue_closed"
	TypeIssueAssigned  = "issue_assigned"
	TypeTakedown       = "takedown"
	TypeRestored       = "restored"
	TypeAppealDecided  = "appeal_decided"
	TypeQuarantined    = "quarantined"
)

// validTypes 是 DB CHECK 约束的镜像，Emit 在写库前拒绝未知类型。
var validTypes = map[string]bool{
	TypeTopicReply: true, TypeTopicResolved: true, TypeIssueFixed: true,
	TypeIssueOpened: true, TypeIssueCommented: true, TypeIssueClosed: true,
	TypeIssueAssigned: true, TypeTakedown: true, TypeRestored: true,
	TypeAppealDecided: true, TypeQuarantined: true,
	TypeCreatorFeatured: true, TypeFirstReuse: true, TypeNewReuse: true, TypeFollowedRelease: true, TypeRelatedRelease: true,
}

// allowedPayloadKeys 是通知 payload 的冻结白名单（plan §2.3）：
// 只含必要定位与公开信息。reporter/reporterId/internalReason/私有来源/凭据不在其中，
// 即使调用方误传也会被 SanitizePayload 丢弃。
var allowedPayloadKeys = map[string]bool{
	"workId": true, "issueId": true, "issueNumber": true, "commentId": true,
	"actionId": true, "versionId": true, "stateReason": true, "title": true,
	"actorDisplayName": true, "sourceVersionId": true,
	// lead 裁决（P2 治理通知 addendum）：公开事件定位 appealId 与对象公开状态 status。
	"appealId": true, "status": true,
}

// 错误：调用方参数非法（不写库）；DB 错误原样返回。
var (
	// ErrInvalidType 通知类型不在冻结清单内。
	ErrInvalidType = errors.New("未知通知类型")
	// ErrMissingUser 通知必须指定接收用户。
	ErrMissingUser = errors.New("通知缺少 userID")
	// ErrMissingSelection MarkRead 必须指定 ids 或 all。
	ErrMissingSelection = errors.New("必须指定 ids 或 all")
)

// Event 是一条待投递通知。WorkID/IssueID/ActorID 可空（对应 DB nullable 外键）。
// DedupeKey 为空表示不做幂等去重；非空时唯一索引 (user_id, dedupe_key) 冲突会被忽略。
type Event struct {
	ResolutionRevision *int64 `json:"-"`
	TopicLinkID        *int64 `json:"-"`
	UserID             string
	Type               string
	WorkID             *string
	IssueID            *string
	ActorID            *string
	Payload            map[string]any
	DedupeKey          string
	CreatedAt          time.Time
}

// WorkRef 是通知里的作品定位（id/title），不包含私有来源。
type WorkRef struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// View 是通知对外 JSON（docs/api-contract.md §6.3）：
// id,type,work{id,title}?,issueId?,payload,readAt,createdAt。
type View struct {
	// Internal references travel separately from the public notification payload.
	resolutionRevision *int64
	topicLinkID        *int64
	ID                 string         `json:"id"`
	Type               string         `json:"type"`
	Work               *WorkRef       `json:"work,omitempty"`
	Community          *CommunityView `json:"community,omitempty"`
	IssueID            *string        `json:"issueId,omitempty"`
	Payload            map[string]any `json:"payload"`
	ReadAt             *time.Time     `json:"readAt"`
	CreatedAt          time.Time      `json:"createdAt"`
}

// Page 是分页结果；UnreadCount 为该用户当前全部未读数（与列表筛选无关）。
type Page struct {
	Items       []View
	NextCursor  string
	UnreadCount int64
}

// SanitizePayload 返回只含白名单键的 payload 副本；nil 值被丢弃。
// 不会返回 nil（无内容时为空的 map，保证 JSON 输出 `{}` 而不是 null）。
func SanitizePayload(payload map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range payload {
		if !allowedPayloadKeys[k] || v == nil {
			continue
		}
		out[k] = v
	}
	return out
}

// ValidateEvent 校验事件类型与接收人（导出便于调用方提前校验）。
func ValidateEvent(e Event) error {
	if strings.TrimSpace(e.UserID) == "" {
		return ErrMissingUser
	}
	if !validTypes[e.Type] {
		return fmt.Errorf("%w: %q", ErrInvalidType, e.Type)
	}
	return nil
}

// Emit 投递一条通知。dedupe_key 冲突时忽略（幂等重试不重复投递），返回 nil。
// payload 在写库前经 SanitizePayload 裁剪；任何调用方误传的举报人/内部理由/凭据字段
// 都不会落库，也不会出现在 List 响应。
func Emit(ctx context.Context, store *db.Store, e Event) error {
	if store == nil {
		return errors.New("notifications.Emit: store 为空")
	}
	if err := ValidateEvent(e); err != nil {
		return err
	}
	payload, err := json.Marshal(eventPayload(e.Type, e.Payload))
	if err != nil {
		return fmt.Errorf("通知 payload 序列化失败: %w", err)
	}
	var dedupe *string
	if key := strings.TrimSpace(e.DedupeKey); key != "" {
		dedupe = &key
	}
	now := e.CreatedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	_, err = store.Exec(ctx, `insert into notifications(id,user_id,type,work_id,issue_id,actor_id,payload,dedupe_key,read_at,created_at,resolution_revision,topic_link_id)
		values($1,$2,$3,$4,$5,$6,$7,$8,null,$9,$10,$11)
		on conflict do nothing`,
		ids.New("ntf"), e.UserID, e.Type, e.WorkID, e.IssueID, e.ActorID, payload, dedupe, now, e.ResolutionRevision, e.TopicLinkID)
	if err != nil {
		return fmt.Errorf("写入通知失败: %w", err)
	}
	return nil
}

// List 返回用户通知（created_at desc, id desc），可选仅未读。
// cursor 为上一页 NextCursor；limit 由调用方校验（1–100）。
func List(ctx context.Context, store *db.Store, userID string, unreadOnly bool, limit int, cursor string) (Page, error) {
	page, err := ScanPage(ctx, store, userID, unreadOnly, limit, cursor)
	if err != nil {
		return page, err
	}
	page.UnreadCount, err = UnreadCount(ctx, store, userID)
	return page, err
}

func CursorAfter(last View) string {
	return httpx.EncodeCursor(httpx.Cursor{"createdAt": last.CreatedAt.UTC().Format(time.RFC3339Nano), "id": last.ID})
}

// ScanPage reads raw rows only. Never expose its cursor or count before authorization.
func ScanPage(ctx context.Context, store *db.Store, userID string, unreadOnly bool, limit int, cursor string) (Page, error) {
	page := Page{Items: []View{}}
	if store == nil {
		return page, errors.New("notifications.List: store 为空")
	}
	if strings.TrimSpace(userID) == "" {
		return page, ErrMissingUser
	}
	if limit <= 0 {
		limit = 20
	}
	c, err := httpx.DecodeCursor(cursor)
	if err != nil {
		return page, err
	}
	args := []any{userID}
	where := []string{"n.user_id = $1"}
	if unreadOnly {
		where = append(where, "n.read_at is null")
	}
	if c != nil {
		rawTime, _ := c["createdAt"].(string)
		rawID, _ := c["id"].(string)
		createdAt, perr := time.Parse(time.RFC3339Nano, rawTime)
		if perr != nil || rawID == "" {
			return page, httpx.Err(400, "invalid_cursor", "游标格式不正确")
		}
		args = append(args, createdAt, rawID)
		where = append(where, fmt.Sprintf("(n.created_at, n.id) < ($%d, $%d)", len(args)-1, len(args)))
	}
	// 多取一行判断是否还有下一页。
	limitPlaceholder := len(args) + 1
	args = append(args, limit+1)
	rows, err := store.Query(ctx, `select n.id, n.type, n.work_id, w.title, n.issue_id, n.payload, n.read_at, n.created_at, n.resolution_revision, n.topic_link_id
		from notifications n left join works w on w.id = n.work_id
		where `+strings.Join(where, " and ")+`
		order by n.created_at desc, n.id desc limit $`+fmt.Sprint(limitPlaceholder), args...)
	if err != nil {
		return page, fmt.Errorf("读取通知失败: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var workID, workTitle *string
		var payload []byte
		item := View{Payload: map[string]any{}}
		if err := rows.Scan(&item.ID, &item.Type, &workID, &workTitle, &item.IssueID, &payload,
			&item.ReadAt, &item.CreatedAt, &item.resolutionRevision, &item.topicLinkID); err != nil {
			return page, fmt.Errorf("扫描通知失败: %w", err)
		}
		if len(payload) > 0 {
			if err := json.Unmarshal(payload, &item.Payload); err != nil {
				item.Payload = map[string]any{}
			}
		}
		item.Payload = eventPayload(item.Type, item.Payload)
		if workID != nil && *workID != "" {
			ref := WorkRef{ID: *workID}
			if workTitle != nil {
				ref.Title = *workTitle
			}
			item.Work = &ref
		}
		page.Items = append(page.Items, item)
	}
	if err := rows.Err(); err != nil {
		return page, fmt.Errorf("遍历通知失败: %w", err)
	}
	if len(page.Items) > limit {
		last := page.Items[limit-1]
		page.Items = page.Items[:limit]
		page.NextCursor = CursorAfter(last)
	}
	return page, nil
}

// MarkRead 把当前用户的通知标记为已读；ids 非空时只标记这些 ID，all=true 时标记全部未读。
// 只能标记自己的通知：实现始终带 user_id 过滤，他人的 ID 被静默忽略（不泄露存在性）。
// 返回实际更新的行数。
func MarkRead(ctx context.Context, store *db.Store, userID string, ids []string, all bool) (int64, error) {
	if store == nil {
		return 0, errors.New("notifications.MarkRead: store 为空")
	}
	if strings.TrimSpace(userID) == "" {
		return 0, ErrMissingUser
	}
	if all {
		out, err := store.Exec(ctx,
			`update notifications set read_at = now() where user_id = $1 and read_at is null`, userID)
		if err != nil {
			return 0, fmt.Errorf("标记通知已读失败: %w", err)
		}
		return out.RowsAffected(), nil
	}
	cleaned := make([]string, 0, len(ids))
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" {
			cleaned = append(cleaned, id)
		}
	}
	if len(cleaned) == 0 {
		return 0, ErrMissingSelection
	}
	out, err := store.Exec(ctx,
		`update notifications set read_at = now()
		 where user_id = $1 and read_at is null and id = any($2::text[])`, userID, cleaned)
	if err != nil {
		return 0, fmt.Errorf("标记通知已读失败: %w", err)
	}
	return out.RowsAffected(), nil
}

// UnreadCount 返回用户全部未读通知数。
func UnreadCount(ctx context.Context, store *db.Store, userID string) (int64, error) {
	if store == nil {
		return 0, errors.New("notifications.UnreadCount: store 为空")
	}
	if strings.TrimSpace(userID) == "" {
		return 0, ErrMissingUser
	}
	var count int64
	if err := store.QueryRow(ctx,
		`select count(*) from notifications where user_id = $1 and read_at is null`, userID).Scan(&count); err != nil {
		return 0, fmt.Errorf("读取未读通知数失败: %w", err)
	}
	return count, nil
}
