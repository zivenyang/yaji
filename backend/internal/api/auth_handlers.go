package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/ldap"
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
		LDAPEnabled:         s.LDAP != nil,
		OIDCEnabled:         false,
		PreviewEnabled:      s.Cfg.PreviewEnabled,
		PublishReview:       s.Cfg.PublishReview,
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
	_, err = s.Store.Exec(r.Context(), `insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at)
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
	u, err := db.One[model.User](r.Context(), s.Store, `select * from users where lower(username)=lower($1)`, req.Username)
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
	if actor.User.PasswordHash == auth.PasswordNotSet {
		s.audit(r, "account.password_change", "user", actor.User.ID, "denied", "local_password_not_set", nil)
		httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "local_password_not_set", "该账号通过目录登录，尚未设置本地密码；本地密码暂不支持在此修改"))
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
	_, err = s.Store.Exec(r.Context(), `update users set password_hash=$2, updated_at=now() where id=$1`, actor.User.ID, hash)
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

// ---------- LDAP 目录登录与显式绑定 ----------

type ldapLoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type ldapBindRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// handleLDAPInfo 只返回是否启用，不泄露目录地址、BaseDN 或服务账号。
func (s *Server) handleLDAPInfo(w http.ResponseWriter, r *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"enabled": s.LDAP != nil, "provider": "ldap"})
}

func (s *Server) handleLDAPLogin(w http.ResponseWriter, r *http.Request) {
	if s.LDAP == nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusServiceUnavailable, "ldap_not_configured",
			"本实例未配置 LDAP；本地账号仍可登录"))
		return
	}
	var req ldapLoginRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" || req.Password == "" {
		s.audit(r, "auth.login", "user", "", "failed", "invalid_credentials", map[string]any{"provider": "ldap"})
		httpx.WriteError(w, r, httpx.Err(http.StatusBadRequest, "invalid", "目录用户名和密码不能为空"))
		return
	}
	u, apiErr := s.directoryLogin(r.Context(), r, req.Username, req.Password)
	if apiErr != nil {
		httpx.WriteError(w, r, apiErr)
		return
	}
	token, csrf, _, err := s.Auth.CreateSession(r.Context(), u.ID)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "创建会话失败"))
		return
	}
	s.Auth.SetCookies(w, token, csrf)
	setOperationResult(r, map[string]any{"userId": u.ID, "provider": "ldap"})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"user": u.View(), "csrfToken": csrf, "operationId": httpx.OperationID(r.Context()),
	})
}

// directoryLogin 验证目录凭据并解析/创建雅集账号。登录成功不代表已授权任何
// 作品操作；账号禁用时拒绝且不创建会话。
func (s *Server) directoryLogin(ctx context.Context, r *http.Request, username, password string) (*model.User, *httpx.APIError) {
	if s.LDAP == nil {
		return nil, httpx.Err(http.StatusServiceUnavailable, "ldap_not_configured", "本实例未配置 LDAP")
	}
	du, err := s.LDAP.Authenticate(ctx, username, password)
	if err != nil {
		code, msg, status := publicLDAPError(err)
		result := "failed"
		if ldap.KindOf(err) == ldap.KindNotAdmitted || ldap.KindOf(err) == ldap.KindIdentityUnsupported {
			result = "denied"
		}
		s.audit(r, "auth.login", "user", "", result, code, map[string]any{"provider": "ldap"})
		return nil, httpx.Err(status, code, msg)
	}
	u, err := s.resolveDirectoryUser(ctx, du)
	if err != nil {
		s.logger.Error("LDAP 账号解析失败", "error", err)
		s.audit(r, "auth.login", "user", "", "failed", "ldap_account_error", map[string]any{"provider": "ldap"})
		return nil, httpx.Err(http.StatusInternalServerError, "internal", "目录账号处理失败，请联系管理员")
	}
	if u.Status != "active" {
		s.audit(r, "auth.login", "user", u.ID, "denied", "account_disabled", map[string]any{"provider": "ldap"})
		return nil, httpx.Err(http.StatusForbidden, "account_disabled", "账号已被禁用，请联系管理员")
	}
	s.audit(r, "auth.login", "user", u.ID, "success", "", map[string]any{
		"provider": "ldap", "directory": s.LDAP.InstanceID(), "subject": du.StableID,
	})
	return u, nil
}

// publicLDAPError 把底层目录错误映射成不泄露目录内部信息的 API 错误。
func publicLDAPError(err error) (code, message string, status int) {
	switch ldap.KindOf(err) {
	case ldap.KindInvalidCredentials:
		return "invalid_credentials", "目录账号或密码不正确", http.StatusUnauthorized
	case ldap.KindNotAdmitted:
		return "ldap_not_admitted", "目录账号未被本实例准入，请联系管理员", http.StatusForbidden
	case ldap.KindIdentityUnsupported:
		return "ldap_identity_unsupported", "目录条目缺少稳定身份标识，无法安全建立雅集账号；请联系管理员", http.StatusConflict
	case ldap.KindTLS:
		return "ldap_tls_failed", "目录证书校验失败；请联系管理员检查内网 CA 与主机名配置，本地账号登录不受影响", http.StatusServiceUnavailable
	default:
		return "ldap_unavailable", "目录服务暂时不可用；本地账号登录不受影响", http.StatusServiceUnavailable
	}
}

// resolveDirectoryUser 只按“目录实例标识 + 稳定条目 ID”识别身份。
// 用户名、邮箱、DN 都不参与合并；同名/同邮箱会创建独立账号。
func (s *Server) resolveDirectoryUser(ctx context.Context, du *ldap.DirectoryUser) (*model.User, error) {
	if s.LDAP == nil {
		return nil, errors.New("LDAP 未配置")
	}
	directory := s.LDAP.InstanceID()
	lookup := func() (*model.User, error) {
		return db.One[model.User](ctx, s.Store, `
			select u.* from identities i join users u on u.id = i.user_id
			where i.provider = 'ldap' and i.directory = $1 and i.subject = $2`, directory, du.StableID)
	}
	if u, err := lookup(); err == nil {
		_, _ = s.Store.Exec(ctx, `update identities
			set last_login_at = now(),
			    username_hint = case when username_hint = '' then $3 else username_hint end,
			    email = case when email is null or email = '' then $4 else email end
			where provider = 'ldap' and directory = $1 and subject = $2`,
			directory, du.StableID, du.Username, nullIfEmpty(du.Email))
		return u, nil
	} else if !errors.Is(err, db.ErrNotFound) {
		return nil, err
	}

	base := ldapUsernameBase(du, directory)
	var lastErr error
	for attempt := 0; attempt < 50; attempt++ {
		username := base
		if attempt > 0 {
			username = suffixUsername(base, attempt+1)
		}
		now := time.Now().UTC()
		u := model.User{
			ID: ids.New("usr"), Username: username, DisplayName: ldapDisplayName(du, username),
			PasswordHash: auth.PasswordNotSet, Role: "member", Status: "active",
			CreatedAt: now, UpdatedAt: now,
		}
		err := s.Store.InTransaction(ctx, func(txCtx context.Context) error {
			if _, err := s.Store.Exec(txCtx, `insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at)
				values($1,$2,$3,$4,$5,$6,$7,$8)`, u.ID, u.Username, u.DisplayName, u.PasswordHash, u.Role, u.Status, u.CreatedAt, u.UpdatedAt); err != nil {
				return err
			}
			_, err := s.Store.Exec(txCtx, `insert into identities(id,user_id,provider,directory,subject,email,username_hint,last_login_at,created_at)
				values($1,$2,'ldap',$3,$4,$5,$6,now(),now())`,
				ids.New("idn"), u.ID, directory, du.StableID, nullIfEmpty(du.Email), du.Username)
			return err
		})
		if err == nil {
			s.auditCtx(ctx, httpx.OperationID(ctx), nil, "account.ldap_provision", "user", u.ID, "success", "", map[string]any{
				"provider": "ldap", "directory": directory, "subject": du.StableID,
			})
			return &u, nil
		}
		lastErr = err
		if !db.IsUniqueViolation(err) {
			return nil, err
		}
		// 另一并发请求可能已创建同一目录身份；身份存在时以身份为准。
		if u, e := lookup(); e == nil {
			return u, nil
		}
	}
	return nil, fmt.Errorf("无法为目录账号分配唯一用户名: %w", lastErr)
}

func nullIfEmpty(v string) any {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	return strings.TrimSpace(v)
}

// ldapUsernameBase 从目录用户名派生合法本地用户名；非法/过短时使用稳定 ID 摘要。
func ldapUsernameBase(du *ldap.DirectoryUser, directory string) string {
	raw := strings.ToLower(strings.TrimSpace(du.Username))
	var b strings.Builder
	for _, r := range raw {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		}
	}
	candidate := strings.Trim(b.String(), ".-_")
	if len([]rune(candidate)) < 3 || len(candidate) > 32 {
		sum := sha256.Sum256([]byte(directory + "\x00" + du.StableID))
		candidate = "ldap-" + hex.EncodeToString(sum[:4])
	}
	if len(candidate) > 32 {
		candidate = candidate[:32]
	}
	return candidate
}

func suffixUsername(base string, n int) string {
	suffix := fmt.Sprintf("-%d", n)
	if len(base)+len(suffix) > 32 {
		base = base[:32-len(suffix)]
	}
	return base + suffix
}

func ldapDisplayName(du *ldap.DirectoryUser, fallback string) string {
	name := strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, du.DisplayName))
	runes := []rune(name)
	if len(runes) == 0 {
		return fallback
	}
	if len(runes) > 40 {
		return string(runes[:40])
	}
	return string(runes)
}

// handleLDAPBind 是“已有本地账号先以原身份登录、再显式绑定”的唯一入口。
// 绑定不改变账号 ID、作品、收藏、权限；同一目录身份不能绑定两个账号。
func (s *Server) handleLDAPBind(w http.ResponseWriter, r *http.Request) {
	actor, apiErr := s.requireUser(r)
	if apiErr != nil {
		httpx.WriteError(w, r, apiErr)
		return
	}
	if s.LDAP == nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusServiceUnavailable, "ldap_not_configured", "本实例未配置 LDAP"))
		return
	}
	if actor.AuthType != auth.AuthCookie {
		httpx.WriteError(w, r, httpx.Err(http.StatusForbidden, "cookie_required", "绑定目录身份必须在 Web 登录后发起"))
		return
	}
	if actor.User.PasswordHash == auth.PasswordNotSet {
		s.audit(r, "account.identity_bind", "user", actor.User.ID, "denied", "local_password_required", nil)
		httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "local_password_required", "该账号没有本地密码，不能作为绑定目标；请先用本地账号登录"))
		return
	}
	var req ldapBindRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" || req.Password == "" {
		httpx.WriteError(w, r, httpx.Err(http.StatusBadRequest, "invalid", "目录用户名和密码不能为空"))
		return
	}
	var count int
	if err := s.Store.QueryRow(r.Context(), `select count(*) from identities where user_id=$1 and provider='ldap'`, actor.User.ID).Scan(&count); err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取身份绑定失败"))
		return
	}
	if count > 0 {
		httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "ldap_already_bound", "当前账号已绑定目录身份；首版不支持更换绑定"))
		return
	}
	du, err := s.LDAP.Authenticate(r.Context(), req.Username, req.Password)
	if err != nil {
		code, msg, status := publicLDAPError(err)
		s.audit(r, "account.identity_bind", "user", actor.User.ID, "denied", code, map[string]any{"provider": "ldap"})
		httpx.WriteError(w, r, httpx.Err(status, code, msg))
		return
	}
	_, err = s.Store.Exec(r.Context(), `insert into identities(id,user_id,provider,directory,subject,email,username_hint,last_login_at,created_at)
		values($1,$2,'ldap',$3,$4,$5,$6,now(),now())`,
		ids.New("idn"), actor.User.ID, s.LDAP.InstanceID(), du.StableID, nullIfEmpty(du.Email), du.Username)
	if err != nil {
		if db.IsUniqueViolation(err) {
			s.audit(r, "account.identity_bind", "user", actor.User.ID, "denied", "identity_already_bound", map[string]any{"provider": "ldap"})
			httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "identity_already_bound", "该目录身份已绑定到另一个雅集账号；未做任何合并"))
			return
		}
		s.logger.Error("绑定目录身份失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "绑定目录身份失败"))
		return
	}
	s.audit(r, "account.identity_bind", "user", actor.User.ID, "success", "", map[string]any{
		"provider": "ldap", "directory": s.LDAP.InstanceID(), "subject": du.StableID,
	})
	setOperationResult(r, map[string]any{"userId": actor.User.ID, "provider": "ldap"})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"ok": true, "identities": s.buildIdentities(r.Context(), actor),
		"operationId": httpx.OperationID(r.Context()),
	})
}

type identityRow struct {
	Provider     string     `db:"provider"`
	Directory    string     `db:"directory"`
	Subject      string     `db:"subject"`
	UsernameHint string     `db:"username_hint"`
	Email        *string    `db:"email"`
	CreatedAt    time.Time  `db:"created_at"`
	LastLoginAt  *time.Time `db:"last_login_at"`
}

func (s *Server) handleIdentities(w http.ResponseWriter, r *http.Request) {
	actor, apiErr := s.requireUser(r)
	if apiErr != nil {
		httpx.WriteError(w, r, apiErr)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, model.IdentitiesView{Identities: s.buildIdentities(r.Context(), actor)})
}

func (s *Server) buildIdentities(ctx context.Context, actor *auth.Actor) []model.IdentityView {
	subject := actor.User.Username
	out := []model.IdentityView{{
		Provider: "local", Available: true, Subject: &subject, Status: "active",
		Description: "本地用户名密码",
	}}
	rows, err := db.All[identityRow](ctx, s.Store, `select provider, directory, subject, username_hint, email, created_at, last_login_at
		from identities where user_id=$1 and provider='ldap' order by created_at`, actor.User.ID)
	if err != nil {
		s.logger.Error("读取身份绑定失败", "error", err)
	}
	for i := range rows {
		row := rows[i]
		desc := "目录账号"
		if row.UsernameHint != "" {
			desc += " " + row.UsernameHint
		}
		if row.Directory != "" {
			desc += " · " + row.Directory
		}
		out = append(out, model.IdentityView{
			Provider: "ldap", Available: true, Status: "active",
			Description: desc, Directory: row.Directory, Username: row.UsernameHint,
			BoundAt: &row.CreatedAt, LastLoginAt: row.LastLoginAt,
		})
	}
	if len(rows) == 0 {
		if s.LDAP != nil {
			out = append(out, model.IdentityView{
				Provider: "ldap", Available: true, Status: "not_bound",
				Description: "可绑定目录账号；绑定后沿用当前账号与作品",
			})
		} else {
			out = append(out, model.IdentityView{
				Provider: "ldap", Available: false, Status: "not_configured",
				Description: "LDAP 未配置",
			})
		}
	}
	out = append(out, model.IdentityView{
		Provider: "oidc", Available: false, Status: "not_configured",
		Description: "OIDC 身份绑定放到后续批次",
	})
	return out
}

func (s *Server) handleOIDCNotImplemented(w http.ResponseWriter, r *http.Request) {
	httpx.WriteError(w, r, httpx.Err(http.StatusNotImplemented, "not_implemented", "OIDC 登录/身份绑定未接入；放到后续批次"))
}

// DirectoryLogin 供 OAuth 授权页复用同一套目录登录规则（含首登开户与禁用检查）。
func (s *Server) DirectoryLogin(r *http.Request, username, password string) (*model.User, *httpx.APIError) {
	return s.directoryLogin(r.Context(), r, username, password)
}
