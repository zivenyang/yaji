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
	"time"

	"yaji/internal/auth"
	"yaji/internal/httpx"
	"yaji/internal/notifications"
	"yaji/internal/policy"
)

// handleListNotifications 列出当前用户通知。
func (s *Server) handleListNotifications(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireUser(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	d := policy.EvaluateNotification(policyViewer(actor), actor.User.ID, policy.ActionReadNotification)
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
	page, err := notifications.List(r.Context(), s.Store, actor.User.ID, unreadOnly, limit, r.URL.Query().Get("cursor"))
	if err != nil {
		s.writeNotificationError(w, r, err)
		return
	}
	original := len(page.Items)
	filtered, _ := s.filterReadableIssueNotifications(r, actor, page.Items)
	page.Items = filtered
	// unreadCount 必须按“可见通知全集”计算，不能沿用过滤前分页的计数。
	if visibleUnread, uerr := s.visibleUnreadNotifications(r, actor); uerr == nil {
		page.UnreadCount = visibleUnread
	}
	// 被过滤的 Issue 不得成为 nextCursor 的来源；有过滤时只从实际可见行重编码。
	if len(page.Items) == 0 {
		page.NextCursor = ""
	} else if len(page.Items) < original {
		last := page.Items[len(page.Items)-1]
		page.NextCursor = httpx.EncodeCursor(httpx.Cursor{
			"createdAt": last.CreatedAt.UTC().Format(time.RFC3339Nano),
			"id":        last.ID,
		})
	}
	httpx.SetCache(w, string(d.Cache), d.Vary)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"items":       page.Items,
		"nextCursor":  page.NextCursor,
		"unreadCount": page.UnreadCount,
	})
}

// filterReadableIssueNotifications 在通知读取时重新授权 Issue 资源：
// hide/转私/下架后，历史通知不能再暴露已失去读取权限的 issueId/title/正文定位信息。
// 通知本身不属于 Issue 读取授权的一部分；不可读的 Issue 通知整条丢弃。
func (s *Server) visibleUnreadNotifications(r *http.Request, actor *auth.Actor) (int64, error) {
	var total int64
	cursor := ""
	for pageNo := 0; pageNo < 1000; pageNo++ {
		page, err := notifications.List(r.Context(), s.Store, actor.User.ID, true, 100, cursor)
		if err != nil {
			return 0, err
		}
		visible, _ := s.filterReadableIssueNotifications(r, actor, page.Items)
		total += int64(len(visible))
		if page.NextCursor == "" {
			return total, nil
		}
		cursor = page.NextCursor
	}
	return total, nil
}

func (s *Server) filterReadableIssueNotifications(r *http.Request, actor *auth.Actor, items []notifications.View) ([]notifications.View, int64) {
	out := make([]notifications.View, 0, len(items))
	var filteredUnread int64
	for _, item := range items {
		if item.IssueID == nil || *item.IssueID == "" {
			out = append(out, item)
			continue
		}
		issue, err := s.issueService().GetByID(r.Context(), *item.IssueID, actor.User.ID)
		if err != nil {
			if item.ReadAt == nil {
				filteredUnread++
			}
			continue
		}
		work, err := s.getWork(r.Context(), issue.WorkID)
		if err != nil {
			if item.ReadAt == nil {
				filteredUnread++
			}
			continue
		}
		d := policy.EvaluateIssue(policyViewer(actor), s.issueWorkFacts(work), issuePolicyFacts(issue), policy.ActionReadIssue)
		if !d.Allowed {
			if item.ReadAt == nil {
				filteredUnread++
			}
			continue
		}
		out = append(out, item)
	}
	return out, filteredUnread
}

type markNotificationsReadRequest struct {
	IDs []string `json:"ids"`
	All bool     `json:"all"`
}

// maxNotificationIDs 限制单次标记数量，避免一次请求携带超大数组。
const maxNotificationIDs = 200

// handleMarkNotificationsRead 标记通知已读（只能标记自己的）。
func (s *Server) handleMarkNotificationsRead(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireUser(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	d := policy.EvaluateNotification(policyViewer(actor), actor.User.ID, policy.ActionReadNotification)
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
	updated, err := notifications.MarkRead(r.Context(), s.Store, actor.User.ID, req.IDs, req.All)
	if err != nil {
		s.writeNotificationError(w, r, err)
		return
	}
	unread, err := s.visibleUnreadNotifications(r, actor)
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
