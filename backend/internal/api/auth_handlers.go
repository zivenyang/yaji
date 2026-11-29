package api

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/model"
)

var usernameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{3,32}$`)

func validateUsername(v string) error {
	if !usernameRe.MatchString(v) {
		return httpx.Err(http.StatusBadRequest, "invalid", "用户名必须为 3–32 位字母、数字、下划线、点或连字符")
	}
	return nil
}

func validateDisplayName(v string) error {
	n := len([]rune(v))
	if n < 1 || n > 40 {
		return httpx.Err(http.StatusBadRequest, "invalid", "显示名必须为 1–40 个字符")
	}
	return nil
}

func validatePassword(v string) error {
	if len(v) < 10 || len(v) > 200 {
		return httpx.Err(http.StatusBadRequest, "invalid", "密码长度必须为 10–200 个字符")
	}
	return nil
}

// handleAuthSession 返回当前会话与实例配置状态。
func (s *Server) handleAuthSession(w http.ResponseWriter, r *http.Request) {
	actor := s.actor(r)
	instance := model.InstanceView{
		ID:                  s.Cfg.InstanceID,
		Mode:                s.Cfg.Mode,
		RegistrationEnabled: s.Cfg.RegistrationEnabled,
		LDAPEnabled:         false,
		OIDCEnabled:         false,
		PreviewEnabled:      s.Cfg.PreviewEnabled,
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

type registerRequest struct {
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Password    string `json:"password"`
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if !s.Cfg.RegistrationEnabled {
		httpx.WriteError(w, r, httpx.Err(http.StatusForbidden, "registration_disabled", "本实例已关闭注册"))
		return
	}
	var req registerRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	req.DisplayName = strings.TrimSpace(req.DisplayName)
	if err := validateUsername(req.Username); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if err := validateDisplayName(req.DisplayName); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if err := validatePassword(req.Password); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		httpx.WriteError(w, r, s.invalid("密码不符合要求"))
		return
	}
	now := time.Now().UTC()
	u := model.User{
		ID: ids.New("usr"), Username: req.Username, DisplayName: req.DisplayName,
		PasswordHash: hash, Role: "member", Status: "active", CreatedAt: now, UpdatedAt: now,
	}
	_, err = s.Store.Pool.Exec(r.Context(), `insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at)
		values($1,$2,$3,$4,$5,$6,$7,$8)`, u.ID, u.Username, u.DisplayName, u.PasswordHash, u.Role, u.Status, u.CreatedAt, u.UpdatedAt)
	if err != nil {
		if db.IsUniqueViolation(err) {
			httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "username_taken", "用户名已被占用"))
			return
		}
		s.logger.Error("创建用户失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "创建账号失败"))
		return
	}
	token, csrf, _, err := s.Auth.CreateSession(r.Context(), u.ID)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "创建会话失败"))
		return
	}
	s.Auth.SetCookies(w, token, csrf)
	s.audit(r, "auth.register", "user", u.ID, "success", "", nil)
	setOperationResult(r, map[string]any{"userId": u.ID, "username": u.Username})
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{
		"user": u.View(), "csrfToken": csrf, "operationId": httpx.OperationID(r.Context()),
	})
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	u, err := db.One[model.User](r.Context(), s.Store.Pool, `select * from users where lower(username)=lower($1)`, req.Username)
	if err != nil || req.Username == "" {
		s.audit(r, "auth.login", "user", "", "failed", "invalid_credentials", nil)
		httpx.WriteError(w, r, httpx.Err(http.StatusUnauthorized, "invalid_credentials", "用户名或密码不正确"))
		return
	}
	ok, verr := auth.VerifyPassword(u.PasswordHash, req.Password)
	if verr != nil || !ok {
		s.audit(r, "auth.login", "user", u.ID, "failed", "invalid_credentials", nil)
		httpx.WriteError(w, r, httpx.Err(http.StatusUnauthorized, "invalid_credentials", "用户名或密码不正确"))
		return
	}
	if u.Status != "active" {
		s.audit(r, "auth.login", "user", u.ID, "denied", "account_disabled", nil)
		httpx.WriteError(w, r, httpx.Err(http.StatusForbidden, "account_disabled", "账号已被禁用，请联系管理员"))
		return
	}
	token, csrf, _, err := s.Auth.CreateSession(r.Context(), u.ID)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "创建会话失败"))
		return
	}
	s.Auth.SetCookies(w, token, csrf)
	s.audit(r, "auth.login", "user", u.ID, "success", "", nil)
	setOperationResult(r, map[string]any{"userId": u.ID})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"user": u.View(), "csrfToken": csrf, "operationId": httpx.OperationID(r.Context()),
	})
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
	stats := struct {
		Works             int64 `db:"works"`
		PublishedVersions int64 `db:"published_versions"`
		LikesReceived     int64 `db:"likes_received"`
		Bookmarks         int64 `db:"bookmarks"`
		FeedbackSubmitted int64 `db:"feedback_submitted"`
	}{}
	err = s.Store.Pool.QueryRow(r.Context(), `
		select
		 (select count(*) from works where owner_id=$1),
		 (select count(*) from work_versions v join works w on w.id=v.work_id where w.owner_id=$1 and v.status='published'),
		 (select count(*) from likes l join works w on w.id=l.work_id where w.owner_id=$1),
		 (select count(*) from bookmarks where user_id=$1),
		 (select count(*) from feedback where reporter_id=$1)`, actor.User.ID).
		Scan(&stats.Works, &stats.PublishedVersions, &stats.LikesReceived, &stats.Bookmarks, &stats.FeedbackSubmitted)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取个人统计失败"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, model.MeView{
		User: actor.User.View(),
		Stats: model.StatsView{
			Works: stats.Works, PublishedVersions: stats.PublishedVersions, LikesReceived: stats.LikesReceived,
			Bookmarks: stats.Bookmarks, FeedbackSubmitted: stats.FeedbackSubmitted,
		},
	})
}

type changePasswordRequest struct {
	CurrentPassword string `json:"currentPassword"`
	NewPassword     string `json:"newPassword"`
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireUser(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var req changePasswordRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if err := validatePassword(req.NewPassword); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	ok, verr := auth.VerifyPassword(actor.User.PasswordHash, req.CurrentPassword)
	if verr != nil || !ok {
		s.audit(r, "account.password_change", "user", actor.User.ID, "denied", "current_password_invalid", nil)
		httpx.WriteError(w, r, httpx.Err(http.StatusForbidden, "current_password_invalid", "当前密码不正确"))
		return
	}
	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		httpx.WriteError(w, r, s.invalid("新密码不符合要求"))
		return
	}
	_, err = s.Store.Pool.Exec(r.Context(), `update users set password_hash=$2, updated_at=now() where id=$1`, actor.User.ID, hash)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "更新密码失败"))
		return
	}
	if actor.AuthType == auth.AuthCookie {
		if err := s.Auth.RevokeOtherSessions(r.Context(), actor.User.ID, actor.SessionID); err != nil {
			s.logger.Error("撤销其他会话失败", "error", err)
		}
	} else {
		_ = s.Auth.RevokeAllUserCredentials(r.Context(), actor.User.ID)
	}
	s.audit(r, "account.password_change", "user", actor.User.ID, "success", "", nil)
	setOperationResult(r, map[string]any{"userId": actor.User.ID})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "operationId": httpx.OperationID(r.Context())})
}

func (s *Server) handleIdentities(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireUser(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	subject := actor.User.Username
	httpx.WriteJSON(w, http.StatusOK, model.IdentitiesView{Identities: []model.IdentityView{
		{Provider: "local", Available: true, Subject: &subject, Status: "active", Description: "本地用户名密码"},
		{Provider: "ldap", Available: false, Status: "not_configured", Description: "LDAP 登录未接入（首批不实现，显式 501）"},
		{Provider: "oidc", Available: false, Status: "not_configured", Description: "OIDC 身份绑定未接入（首批不实现，显式 501）"},
	}})
}

func (s *Server) handleLDAPNotImplemented(w http.ResponseWriter, r *http.Request) {
	httpx.WriteError(w, r, httpx.Err(http.StatusNotImplemented, "not_implemented", "LDAP 登录未接入：首版仅保留端点与配置状态，不提供演示身份切换"))
}

func (s *Server) handleOIDCNotImplemented(w http.ResponseWriter, r *http.Request) {
	httpx.WriteError(w, r, httpx.Err(http.StatusNotImplemented, "not_implemented", "OIDC 登录/身份绑定未接入：首版仅保留端点与配置状态，不提供演示身份切换"))
}

var _ = errors.Is
