package api

import (
	"net/http"
	"strings"

	"yaji/internal/auth"
	"yaji/internal/httpx"
	"yaji/internal/model"
)

func validateDisplayName(v string) error {
	n := len([]rune(v))
	if n < 1 || n > 40 {
		return httpx.Err(http.StatusBadRequest, "invalid", "显示名必须为 1–40 个字符")
	}
	return nil
}

// handleAuthSession 返回当前会话与实例配置状态。
func (s *Server) handleAuthSession(w http.ResponseWriter, r *http.Request) {
	actor := s.actor(r)
	instance := model.InstanceView{
		ID:             s.Cfg.InstanceID,
		Mode:           s.Cfg.Mode,
		OIDCEnabled:    s.Cfg.Platform != nil,
		PreviewEnabled: s.Cfg.PreviewEnabled,
		PublishReview:  s.Cfg.PublishReview,
	}
	instance.LocalLogin = s.Cfg.LocalLogin
	instance.Registration = s.Cfg.Registration
	instance.Providers = map[string]string{}
	for id, p := range s.Cfg.Providers {
		if p.WebEnabled() {
			instance.Providers[id] = p.Label
		}
	}
	resp := map[string]any{"user": nil, "csrfToken": nil, "instance": instance}
	if actor != nil {
		u := actor.User.View()
		resp["user"] = u
		if actor.AuthType == auth.AuthCookie && actor.CSRFToken != "" {
			resp["csrfToken"] = actor.CSRFToken
		}
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	actor := s.actor(r)
	if actor != nil && actor.AuthType == auth.AuthCookie {
		if err := s.Auth.RevokeCurrent(r.Context(), actor); err != nil {
			s.logger.Error("撤销会话失败", "error", err)
		}
		s.audit(r, "auth.logout", "session", actor.SessionID, "success", "", nil)
	}
	s.Auth.ClearCookies(w)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "operationId": httpx.OperationID(r.Context())})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireUser(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	// P2 破坏性计数（docs/api-contract.md §3）：删除 feedbackSubmitted，
	// 新增 issuesSubmitted/reportsSubmitted；数据分别来自 issues/reports 表。
	stats := struct {
		Works             int64 `db:"works"`
		PublishedVersions int64 `db:"published_versions"`
		LikesReceived     int64 `db:"likes_received"`
		Bookmarks         int64 `db:"bookmarks"`
		IssuesSubmitted   int64 `db:"issues_submitted"`
		ReportsSubmitted  int64 `db:"reports_submitted"`
	}{}
	err = s.Store.QueryRow(r.Context(), `
		select
		 (select count(*) from works where owner_id=$1),
		 (select count(*) from work_versions v join works w on w.id=v.work_id where w.owner_id=$1 and v.status='published'),
		 (select count(*) from likes l join works w on w.id=l.work_id where w.owner_id=$1),
		 (select count(*) from bookmarks where user_id=$1),
		 (select count(*) from issues where author_id=$1 and deleted_at is null),
		 (select count(*) from reports where reporter_id=$1)`, actor.User.ID).
		Scan(&stats.Works, &stats.PublishedVersions, &stats.LikesReceived, &stats.Bookmarks,
			&stats.IssuesSubmitted, &stats.ReportsSubmitted)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取个人统计失败"))
		return
	}
	// 实际授予与可申请 scope 共用一个事实源；whoami 仍要求 yaji:read。
	granted := make([]string, 0, len(actor.Scopes))
	for _, sc := range auth.SupportedScopes {
		if actor.HasScope(sc) {
			granted = append(granted, sc)
		}
	}
	requestable, rerr := s.Auth.RequestableScopes(r.Context(), actor)
	if rerr != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取授权范围失败"))
		return
	}
	// 直接用 map 输出（不改 model.go 共享类型）：字段与 P2 契约逐字一致，旧 feedbackSubmitted 不再出现。
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"user": actor.User.View(),
		"auth": map[string]any{
			"role": actor.User.Role, "scopes": granted, "requestableScopes": requestable,
			"resource": actor.Resource,
		},
		"stats": map[string]any{
			"works":             stats.Works,
			"publishedVersions": stats.PublishedVersions,
			"likesReceived":     stats.LikesReceived,
			"bookmarks":         stats.Bookmarks,
			"issuesSubmitted":   stats.IssuesSubmitted,
			"reportsSubmitted":  stats.ReportsSubmitted,
		},
	})
}

func (s *Server) handleProfile(w http.ResponseWriter, r *http.Request) {
	actor := s.actor(r)
	if actor == nil || actor.AuthType != auth.AuthCookie {
		s.writeErr(w, r, httpx.Err(401, "unauthorized", "请使用网页登录"))
		return
	}
	var req struct {
		DisplayName string `json:"displayName"`
	}
	if e := httpx.DecodeJSON(r, &req); e != nil {
		s.writeErr(w, r, e)
		return
	}
	name := strings.TrimSpace(req.DisplayName)
	if e := validateDisplayName(name); e != nil {
		s.writeErr(w, r, e)
		return
	}
	tag, e := s.Store.Exec(r.Context(), `update users set display_name=$1,updated_at=now() where id=$2 and status='active'`, name, actor.ID())
	if e != nil {
		s.writeErr(w, r, e)
		return
	}
	if tag.RowsAffected() != 1 {
		s.writeErr(w, r, httpx.Err(403, "forbidden", "成员已停用"))
		return
	}
	s.audit(r, "profile.update", "user", actor.ID(), "success", "", nil)
	s.ok(w, r, 200, map[string]any{"displayName": name})
}
