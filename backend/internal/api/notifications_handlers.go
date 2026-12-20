package api

// P2 通知 HTTP 入口（docs/api-contract.md §6.3）：
//   GET  /api/me/notifications?unreadOnly=1&limit=&cursor=  → {items,nextCursor,unreadCount}
//   POST /api/me/notifications/read {ids?,all?}             → {updated,unreadCount}
//
// 授权/HTTP 状态/Cache/Vary 全部由 policy.EvaluateNotification 产生；handler 只做
// 参数解析、服务调用与响应映射。通知恒 private,no-store + Vary: Cookie, Authorization，
// 且只能读/标记自己的通知（policy 对非本人统一 404，不泄露存在性）。

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"yaji/internal/access"
	"yaji/internal/auth"
	"yaji/internal/httpx"
	"yaji/internal/notifications"
	"yaji/internal/notifications/issuevis"
	"yaji/internal/policy"
)

// handleListNotifications 列出当前用户通知。
func (s *Server) handleListNotifications(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireScope(r, auth.ScopeRead)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	d := policy.EvaluateNotification(access.FromActor(actor), actor.User.ID, policy.ActionReadNotification)
	if !d.Allowed {
		s.writePolicyError(w, r, d)
		return
	}
	// 读取前尽力投递已登记的待投递通知；失败不影响列表（后台 dispatcher 重试）。
	_, _, _ = notifications.Dispatch(r.Context(), s.Store, 50)
	limit, err := httpx.QueryInt(r, "limit", 20, 1, 100)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	unreadOnly := r.URL.Query().Get("unreadOnly") == "1"
	cursor := r.URL.Query().Get("cursor")
	items := make([]notifications.View, 0, limit+1)
	// The badge requests the first unread page. Count in that same pass so
	// each underlying issue or community relation is authorized only once.
	countInPage := unreadOnly && cursor == ""
	var unread int64
	err = s.walkInbox(r, actor, unreadOnly, cursor, func(item notifications.View) bool {
		if len(items) <= limit {
			items = append(items, item)
		}
		if countInPage {
			unread++
		}
		return countInPage || len(items) <= limit
	})
	if err != nil {
		s.writeNotificationError(w, r, err)
		return
	}
	next := ""
	if len(items) > limit {
		items = items[:limit]
		next = notifications.CursorAfter(items[limit-1])
	}
	if !countInPage {
		unread, err = s.countUnread(r, actor)
	}
	if err != nil {
		s.writeNotificationError(w, r, err)
		return
	}
	httpx.SetCache(w, string(d.Cache), d.Vary)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items, "nextCursor": next, "unreadCount": unread})
}

// The cursor used internally can refer to a hidden row. Only the last visible
// row returned to the reader may become a public cursor. Count and mark read
// use the same checks, including when an entire raw page has disappeared.
func (s *Server) walkInbox(r *http.Request, actor *auth.Actor, unread bool, cursor string, visit func(notifications.View) bool) error {
	ctx := r.Context()
	for {
		page, err := notifications.ScanPage(ctx, s.Store, actor.User.ID, unread, 100, cursor)
		if err != nil {
			return err
		}
		rows, err := notifications.ResolveCommunity(ctx, s.Store, actor.User.ID, page.Items)
		if err != nil {
			return err
		}
		rows, err = notifications.ResolveDiscussion(ctx, s.Store, actor.User.ID, rows)
		if err != nil {
			return err
		}
		for _, item := range rows {
			if item.IssueID != nil && *item.IssueID != "" {
				d, err := issuevis.Evaluate(ctx, s.Store, access.FromActor(actor), *item.IssueID)
				if err != nil && !errors.Is(err, issuevis.ErrNotFound) {
					return err
				}
				if err != nil || !d.Allowed {
					continue
				}
			}
			if !visit(item) {
				return nil
			}
		}
		if page.NextCursor == "" {
			return nil
		}
		cursor = page.NextCursor
	}
}

func (s *Server) countUnread(r *http.Request, actor *auth.Actor) (int64, error) {
	var count int64
	err := s.walkInbox(r, actor, true, "", func(notifications.View) bool { count++; return true })
	return count, err
}

type markNotificationsReadRequest struct {
	IDs []string `json:"ids"`
	All bool     `json:"all"`
}

// maxNotificationIDs 限制单次标记数量，避免一次请求携带超大数组。
const maxNotificationIDs = 200

// handleMarkNotificationsRead 标记通知已读（只能标记自己的）。
func (s *Server) handleMarkNotificationsRead(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireScope(r, auth.ScopeRead)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	d := policy.EvaluateNotification(access.FromActor(actor), actor.User.ID, policy.ActionReadNotification)
	if !d.Allowed {
		s.writePolicyError(w, r, d)
		return
	}
	var req markNotificationsReadRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !req.All && len(req.IDs) == 0 {
		httpx.WriteError(w, r, s.invalid("必须提供 ids 或 all=true"))
		return
	}
	if req.All && len(req.IDs) > 0 {
		httpx.WriteError(w, r, s.invalid("ids 与 all 不能同时提供"))
		return
	}
	if len(req.IDs) > maxNotificationIDs {
		httpx.WriteError(w, r, s.invalid("单次最多标记 200 条通知"))
		return
	}
	wanted := make(map[string]bool, len(req.IDs))
	for _, id := range req.IDs {
		if id = strings.TrimSpace(id); id != "" {
			wanted[id] = true
		}
	}
	if !req.All && len(wanted) == 0 {
		s.writeNotificationError(w, r, notifications.ErrMissingSelection)
		return
	}
	var ids []string
	err = s.walkInbox(r, actor, true, "", func(item notifications.View) bool {
		if req.All || wanted[item.ID] {
			ids = append(ids, item.ID)
		}
		return req.All || len(ids) < len(wanted)
	})
	var updated int64
	if err == nil && len(ids) > 0 {
		updated, err = notifications.MarkRead(r.Context(), s.Store, actor.User.ID, ids, false)
	}
	if err != nil {
		s.writeNotificationError(w, r, err)
		return
	}
	unread, err := s.countUnread(r, actor)
	if err != nil {
		s.writeNotificationError(w, r, err)
		return
	}
	httpx.SetCache(w, string(d.Cache), d.Vary)
	setOperationResult(r, map[string]any{"updated": updated, "unreadCount": unread})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"updated":     updated,
		"unreadCount": unread,
		"operationId": httpx.OperationID(r.Context()),
	})
}

// emitNotification 是通知旁路投递的统一入口：Emit 失败只记日志、不阻断主业务
// （plan §2.3：通知是旁路；收件人/自操作过滤与 dedupe_key 由调用方决定）。
func (s *Server) emitNotification(ctx context.Context, e notifications.Event) {
	if s == nil || s.Store == nil || s.logger == nil {
		return
	}
	if err := notifications.Emit(ctx, s.Store, e); err != nil {
		s.logger.Error("发送通知失败", "type", e.Type, "user", e.UserID,
			"dedupeKey", e.DedupeKey, "error", err)
	}
}

// emitIssueNotification 是 Issue 领域触发通知的统一入口（Emit 失败只记日志、不阻断主业务）。
func (s *Server) emitIssueNotification(ctx context.Context, e notifications.Event) {
	s.emitNotification(ctx, e)
}

// writeNotificationError 映射通知服务错误：参数错误 400，游标错误透传，其余 500 不泄露内部细节。
func (s *Server) writeNotificationError(w http.ResponseWriter, r *http.Request, err error) {
	var apiErr *httpx.APIError
	switch {
	case errors.Is(err, notifications.ErrMissingSelection):
		httpx.WriteError(w, r, s.invalid("必须提供 ids 或 all=true"))
	case errors.As(err, &apiErr):
		httpx.WriteError(w, r, apiErr)
	default:
		s.logger.Error("通知服务错误", "error", err, "requestId", httpx.RequestID(r.Context()))
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "通知操作失败"))
	}
}

// Preferences affect future community messages, never issue or moderation notices.
func (s *Server) handleNotificationPreferences(w http.ResponseWriter, r *http.Request) {
	scope := auth.ScopeRead
	if r.Method == http.MethodPut {
		scope = auth.ScopeSocial
	}
	actor, err := s.requireScope(r, scope)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	d := policy.EvaluateNotification(access.FromActor(actor), actor.User.ID, policy.ActionReadNotification)
	if !d.Allowed {
		s.writePolicyError(w, r, d)
		return
	}
	httpx.SetCache(w, string(d.Cache), d.Vary)
	var prefs struct {
		Muted []string `json:"muted"`
	}
	if r.Method == http.MethodPut {
		if err := httpx.DecodeJSON(r, &prefs); err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		if prefs.Muted == nil {
			httpx.WriteError(w, r, s.invalid("muted 必须是社区提醒类型列表"))
			return
		}
		seen := map[string]bool{}
		for _, kind := range prefs.Muted {
			if !(notifications.IsCommunity(kind) || notifications.IsTopic(kind)) || seen[kind] {
				httpx.WriteError(w, r, s.invalid("无效或重复的社区提醒类型"))
				return
			}
			seen[kind] = true
		}
		err = notifications.SetMuted(r.Context(), s.Store, actor.User.ID, prefs.Muted)
	} else {
		prefs.Muted, err = notifications.Muted(r.Context(), s.Store, actor.User.ID)
	}
	if err != nil {
		s.writeNotificationError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, prefs)
}
