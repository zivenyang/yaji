// Package auth 实现本地账号密码哈希、会话、Bearer/OAuth 令牌校验与 PKCE。
// 只保存密码哈希与令牌哈希，从不记录明文密码/令牌。
package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"golang.org/x/crypto/argon2"

	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/model"
)

// 作用域常量，与 docs/api-contract.md 第 6 节一致。
const (
	ScopeRead     = "yaji:read"
	ScopeSocial   = "yaji:social"
	ScopeFeedback = "yaji:feedback"
	ScopePublish  = "yaji:publish"
	ScopeAdmin    = "yaji:admin"
)

const (
	CookieSession = "yaji_session"
	CookieCSRF    = "yaji_csrf"
	csrfHeader    = "X-CSRF-Token"
)

const (
	AuthCookie = "cookie"
	AuthBearer = "bearer"
)

// AllScopes 是 web 会话隐含的全部作用域顺序。
var AllScopes = []string{ScopeRead, ScopeSocial, ScopeFeedback, ScopePublish}

// SupportedScopes 是实例支持的 OAuth scope 全集；OAuth 元数据、注册、授权与
// whoami/requestableScopes 共用这一份事实。
var SupportedScopes = []string{ScopeRead, ScopeSocial, ScopeFeedback, ScopePublish, ScopeAdmin}

// DefaultScopes 是未指定 scope 时的默认申请集合（不含 admin）。
var DefaultScopes = []string{ScopeRead, ScopeSocial, ScopeFeedback, ScopePublish}

// Actor 是已完成认证的调用者。
type Actor struct {
	User          model.User
	AuthType      string
	Scopes        map[string]bool
	SessionID     string
	SessionToken  string
	CSRFToken     string
	AccessTokenID string
	ClientID      string
	// Resource 是 access token 绑定的 canonical OAuth resource（RFC 8707）。
	// 升级前的 token 没有 resource 列，按实例 API 资源解释。
	Resource string
}

func (a *Actor) IsAdmin() bool { return a != nil && a.User.Role == "admin" }

func (a *Actor) HasScope(scope string) bool {
	if a == nil {
		return false
	}
	if a.AuthType == AuthCookie {
		// Web 会话隐含前四项作用域；管理员工具仍要求 admin 角色且请求方明确具备 admin。
		if scope == ScopeAdmin {
			return a.IsAdmin()
		}
		return true
	}
	return a.Scopes[scope]
}

func (a *Actor) ID() string { return a.User.ID }

// Service 处理认证相关的数据库访问与 Cookie。
type Service struct {
	Store *db.Store
	Cfg   *config.Config
}

func New(store *db.Store, cfg *config.Config) *Service { return &Service{Store: store, Cfg: cfg} }

// ---------- 密码 ----------

const (
	argonTime    = 3
	argonMemory  = 64 * 1024
	argonThreads = 2
	argonKeyLen  = 32
)

// PasswordNotSet 是目录首登账号的占位哈希：不是合法 Argon2id 串，
// 因此本地密码登录永远失败；不会被当作可校验密码。
const PasswordNotSet = "!ldap-only"

// HashPassword 生成 Argon2id 编码串。
func HashPassword(password string) (string, error) {
	if len(password) < 10 || len(password) > 200 {
		return "", errors.New("密码长度必须为 10–200 个字符")
	}
	salt := ids.RandomBytes(16)
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s",
		argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key)), nil
}

// VerifyPassword 校验密码。未知格式返回错误；密码不符返回 (false, nil)。
func VerifyPassword(encoded, password string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("密码哈希格式不支持")
	}
	var m uint32
	var t uint32
	var p uint8
	for _, kv := range strings.Split(parts[3], ",") {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			return false, errors.New("密码哈希参数无效")
		}
		n, err := strconv.ParseUint(v, 10, 32)
		if err != nil {
			return false, errors.New("密码哈希参数无效")
		}
		switch k {
		case "m":
			m = uint32(n)
		case "t":
			t = uint32(n)
		case "p":
			p = uint8(n)
		}
	}
	if m == 0 || t == 0 || p == 0 {
		return false, errors.New("密码哈希参数无效")
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, errors.New("密码哈希盐无效")
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, errors.New("密码哈希摘要无效")
	}
	got := argon2.IDKey([]byte(password), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// ---------- 令牌与 PKCE ----------

// HashToken 返回 SHA-256 十六进制摘要，数据库只存该值。
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

var verifierRe = regexp.MustCompile(`^[A-Za-z0-9\-._~]{43,128}$`)

// ValidCodeVerifier 校验 RFC 7636 verifier。
func ValidCodeVerifier(v string) bool { return verifierRe.MatchString(v) }

// S256Challenge 计算 PKCE S256 challenge。
func S256Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// VerifyPKCE 比较 verifier 与 challenge（常量时间）。
func VerifyPKCE(verifier, challenge string) bool {
	if !ValidCodeVerifier(verifier) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(S256Challenge(verifier)), []byte(challenge)) == 1
}

// ---------- 会话 ----------

type sessionRow struct {
	SessionID string
	UserID    string
	TokenHash string
	CSRFToken string
	ExpiresAt time.Time
	RevokedAt *time.Time
	// user
	UUsername    string
	UDisplayName string
	UPassword    string
	URole        string
	UStatus      string
	UCreatedAt   time.Time
	UUpdatedAt   time.Time
}

// CreateSession 创建会话并返回原始令牌与 CSRF 令牌（由调用方设置 Cookie）。
func (s *Service) CreateSession(ctx context.Context, userID string) (token, csrf string, sess *model.Session, err error) {
	token = ids.Token(32)
	csrf = ids.Token(32)
	now := time.Now().UTC()
	sess = &model.Session{
		ID:        ids.New("ses"),
		UserID:    userID,
		TokenHash: HashToken(token),
		CSRFToken: csrf,
		CreatedAt: now,
		ExpiresAt: now.Add(s.Cfg.SessionTTL),
	}
	_, err = s.Store.Exec(ctx, `insert into sessions(id,user_id,token_hash,csrf_token,created_at,expires_at)
		values($1,$2,$3,$4,$5,$6)`, sess.ID, sess.UserID, sess.TokenHash, sess.CSRFToken, sess.CreatedAt, sess.ExpiresAt)
	if err != nil {
		return "", "", nil, fmt.Errorf("创建会话失败: %w", err)
	}
	return token, csrf, sess, nil
}

// SetCookies 写入会话与 CSRF Cookie。会话 Cookie HttpOnly；CSRF Cookie 可被脚本读取。
func (s *Service) SetCookies(w http.ResponseWriter, token, csrf string) {
	maxAge := int(s.Cfg.SessionTTL / time.Second)
	http.SetCookie(w, &http.Cookie{
		Name: CookieSession, Value: token, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: s.Cfg.CookieSecure, MaxAge: maxAge,
	})
	http.SetCookie(w, &http.Cookie{
		Name: CookieCSRF, Value: csrf, Path: "/", HttpOnly: false,
		SameSite: http.SameSiteLaxMode, Secure: s.Cfg.CookieSecure, MaxAge: maxAge,
	})
}

// ClearCookies 清除会话 Cookie。
func (s *Service) ClearCookies(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: CookieSession, Value: "", Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: s.Cfg.CookieSecure, MaxAge: -1,
	})
	http.SetCookie(w, &http.Cookie{
		Name: CookieCSRF, Value: "", Path: "/", HttpOnly: false,
		SameSite: http.SameSiteLaxMode, Secure: s.Cfg.CookieSecure, MaxAge: -1,
	})
}

func (s *Service) lookupSession(ctx context.Context, token string) (*sessionRow, error) {
	hash := HashToken(token)
	row := s.Store.QueryRow(ctx, `
		select s.id, s.user_id, s.token_hash, s.csrf_token, s.expires_at, s.revoked_at,
		       u.username, u.display_name, u.password_hash, u.role, u.status, u.created_at, u.updated_at
		from sessions s join users u on u.id = s.user_id
		where s.token_hash = $1`, hash)
	var sr sessionRow
	err := row.Scan(&sr.SessionID, &sr.UserID, &sr.TokenHash, &sr.CSRFToken, &sr.ExpiresAt, &sr.RevokedAt,
		&sr.UUsername, &sr.UDisplayName, &sr.UPassword, &sr.URole, &sr.UStatus, &sr.UCreatedAt, &sr.UUpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, db.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &sr, nil
}

// lookupBearer 查询 access token 与用户。
func (s *Service) lookupBearer(ctx context.Context, token string) (*Actor, error) {
	hash := HashToken(token)
	row := s.Store.QueryRow(ctx, `
		select t.id, t.client_id, t.scope, t.expires_at, t.revoked_at, t.resource,
		       u.id, u.username, u.display_name, u.password_hash, u.role, u.status, u.created_at, u.updated_at
		from oauth_tokens t join users u on u.id = t.user_id
		where t.token_hash = $1 and t.kind = 'access'`, hash)
	var (
		tokenID, clientID, scope string
		expiresAt                time.Time
		revokedAt                *time.Time
		resource                 *string
		u                        model.User
	)
	err := row.Scan(&tokenID, &clientID, &scope, &expiresAt, &revokedAt, &resource,
		&u.ID, &u.Username, &u.DisplayName, &u.PasswordHash, &u.Role, &u.Status, &u.CreatedAt, &u.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, db.ErrNotFound
		}
		return nil, err
	}
	if revokedAt != nil || time.Now().UTC().After(expiresAt) {
		return nil, db.ErrNotFound
	}
	if u.Status != "active" {
		return nil, db.ErrNotFound
	}
	scopes := map[string]bool{}
	for _, sc := range strings.Fields(scope) {
		scopes[sc] = true
	}
	// 主机制是 0017 迁移中的 users 触发器：角色/状态变更事务内持久撤销全部
	// 会话、OAuth token 与未消费授权码。这里保留防御性兜底：若库来自未触发该
	// 触发器的恢复/升级路径，观察到管理员 scope 与当前角色不符时仍立即撤销。
	if scopes[ScopeAdmin] && u.Role != "admin" {
		_, _ = s.Store.Exec(ctx, `update oauth_tokens set revoked_at=now() where id=$1 and revoked_at is null`, tokenID)
		return nil, db.ErrNotFound
	}
	return &Actor{User: u, AuthType: AuthBearer, Scopes: scopes, AccessTokenID: tokenID, ClientID: clientID,
		Resource: s.canonicalResource(resource)}, nil
}

// Resolve 从请求解析调用者（Web/API 通用入口）。
// Bearer 优先；否则 Cookie 会话；Cookie 认证的写请求会校验 CSRF。
func (s *Service) Resolve(r *http.Request) (*Actor, *httpx.APIError) {
	if h := strings.TrimSpace(r.Header.Get("Authorization")); h != "" {
		return s.resolveBearerToken(r.Context(), h)
	}
	return s.resolveCookieSession(r, true)
}

// ResolveBearer 只接受 Authorization: Bearer；绝不从 Cookie/角色推导身份或 scope。
// 用于 MCP 等 Agent 入口：Web Cookie 会话不得进入，匿名/无效返回 401。
func (s *Service) ResolveBearer(r *http.Request) (*Actor, *httpx.APIError) {
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	if h == "" {
		return nil, nil
	}
	return s.resolveBearerToken(r.Context(), h)
}

// canonicalResource 把存储的 resource 归一为 canonical 值：NULL/空表示升级前的
// 实例 API 资源，由受信配置的 PublicOrigin 解释；不得从 Host/转发头推导。
func (s *Service) canonicalResource(stored *string) string {
	if stored != nil {
		if v := strings.TrimRight(strings.TrimSpace(*stored), "/"); v != "" {
			return v
		}
	}
	if s.Cfg == nil {
		return ""
	}
	return strings.TrimRight(s.Cfg.PublicOrigin, "/")
}

// InstanceResource 返回实例 API 的 canonical resource。
func (s *Service) InstanceResource() string {
	if s.Cfg == nil {
		return ""
	}
	return strings.TrimRight(s.Cfg.PublicOrigin, "/")
}

// MCPResource 返回 MCP 的 canonical resource（<PublicOrigin>/mcp）。
func (s *Service) MCPResource() string {
	if s.Cfg == nil {
		return ""
	}
	return strings.TrimRight(s.Cfg.PublicOrigin, "/") + "/mcp"
}

// BoundToResource 报告 Bearer 凭据是否绑定指定 canonical resource。
// Cookie 会话没有 OAuth resource，永远为 false；升级前 token 按实例 API 解释。
func (s *Service) BoundToResource(a *Actor, canonical string) bool {
	if a == nil || a.AuthType != AuthBearer {
		return false
	}
	return a.Resource == s.canonicalResource(&canonical)
}

// ResolveAPIBearer 是实例 /api 入口的 Bearer 认证：只接受绑定实例 API 资源的
// access token，不接受 /mcp resource token。旧 token（resource NULL）按实例资源解释。
func (s *Service) ResolveAPIBearer(r *http.Request) (*Actor, *httpx.APIError) {
	a, ae := s.ResolveBearer(r)
	if ae != nil || a == nil {
		return a, ae
	}
	if !s.BoundToResource(a, s.InstanceResource()) {
		return nil, httpx.Err(http.StatusUnauthorized, "invalid_token", "该访问令牌绑定的资源不是实例 API")
	}
	return a, nil
}

// RoleGrantableScopes 是账号角色在当前实例上下文可获得的 scope 上限。
// 角色本身不推导 token scope；这里只用于 OAuth 同意、requestableScopes 与发现过滤。
func RoleGrantableScopes(a *Actor) map[string]bool {
	set := map[string]bool{
		ScopeRead: true, ScopeSocial: true, ScopeFeedback: true, ScopePublish: true,
	}
	if a != nil && a.User.Role == "admin" {
		set[ScopeAdmin] = true
	}
	return set
}

// RequestableScopes 返回当前 Bearer 凭据所属客户端注册范围与账号角色上限的交集。
// 只有这里的 scope 缺失时才允许发 OAuth step-up challenge；对象/角色拒绝不得发。
func (s *Service) RequestableScopes(ctx context.Context, a *Actor) ([]string, error) {
	if a == nil {
		return nil, nil
	}
	allowed := RoleGrantableScopes(a)
	out := make([]string, 0, len(SupportedScopes))
	if a.AuthType == AuthCookie {
		for _, sc := range SupportedScopes {
			if allowed[sc] {
				out = append(out, sc)
			}
		}
		return out, nil
	}
	if a.ClientID == "" {
		return out, nil
	}
	var registered string
	if err := s.Store.QueryRow(ctx, `select scope from oauth_clients where id=$1`, a.ClientID).Scan(&registered); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return out, nil
		}
		return nil, err
	}
	registeredSet := map[string]bool{}
	for _, sc := range strings.Fields(registered) {
		registeredSet[sc] = true
	}
	for _, sc := range SupportedScopes {
		if allowed[sc] && registeredSet[sc] {
			out = append(out, sc)
		}
	}
	return out, nil
}

// ResolveCookieSession 只接受 yaji_session Cookie（忽略 Authorization: Bearer）。
// 用于 OAuth 授权页/同意：委托决定必须来自浏览器会话，不能由受限 Bearer 代替。
// CSRF 仍按 cookie 会话规则校验（/oauth/* 在 csrfExempt 中由 HMAC consent token 保护）。
func (s *Service) ResolveCookieSession(r *http.Request) (*Actor, *httpx.APIError) {
	return s.resolveCookieSession(r, true)
}

// resolveBearerToken 校验 Bearer access token；scope 只来自 token 的 oauth_tokens.scope。
func (s *Service) resolveBearerToken(ctx context.Context, header string) (*Actor, *httpx.APIError) {
	if !strings.HasPrefix(strings.ToLower(header), "bearer ") {
		return nil, httpx.Err(http.StatusUnauthorized, "unauthorized", "Authorization 必须是 Bearer 令牌")
	}
	token := strings.TrimSpace(header[len("Bearer "):])
	if token == "" {
		return nil, httpx.Err(http.StatusUnauthorized, "invalid_token", "Bearer 令牌为空")
	}
	actor, err := s.lookupBearer(ctx, token)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, httpx.Err(http.StatusUnauthorized, "invalid_token", "访问令牌无效、已过期或账号已被禁用")
		}
		return nil, httpx.Err(http.StatusInternalServerError, "internal", "校验访问令牌失败")
	}
	return actor, nil
}

// resolveCookieSession 校验 Cookie 会话（可选 CSRF）。
func (s *Service) resolveCookieSession(r *http.Request, checkCSRF bool) (*Actor, *httpx.APIError) {
	c, err := r.Cookie(CookieSession)
	if err != nil || c.Value == "" {
		return nil, nil
	}
	sr, err := s.lookupSession(r.Context(), c.Value)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, nil
		}
		return nil, httpx.Err(http.StatusInternalServerError, "internal", "读取会话失败")
	}
	if sr.RevokedAt != nil || time.Now().UTC().After(sr.ExpiresAt) || sr.UStatus != "active" {
		return nil, nil
	}
	actor := &Actor{
		User: model.User{
			ID: sr.UserID, Username: sr.UUsername, DisplayName: sr.UDisplayName,
			PasswordHash: sr.UPassword, Role: sr.URole, Status: sr.UStatus,
			CreatedAt: sr.UCreatedAt, UpdatedAt: sr.UUpdatedAt,
		},
		AuthType:     AuthCookie,
		SessionID:    sr.SessionID,
		SessionToken: c.Value,
		CSRFToken:    sr.CSRFToken,
	}
	if checkCSRF && isUnsafeMethod(r.Method) && !csrfExempt(r.URL.Path) {
		header := r.Header.Get(csrfHeader)
		cookie, _ := r.Cookie(CookieCSRF)
		if header == "" || cookie == nil || subtle.ConstantTimeCompare([]byte(header), []byte(sr.CSRFToken)) != 1 ||
			subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(sr.CSRFToken)) != 1 {
			return nil, httpx.Err(http.StatusForbidden, "csrf_invalid", "CSRF 校验失败，请刷新页面后重试")
		}
	}
	return actor, nil
}

func isUnsafeMethod(m string) bool {
	switch m {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return true
}

func csrfExempt(path string) bool {
	switch {
	case path == "/api/auth/register", path == "/api/auth/login", path == "/api/auth/ldap", path == "/api/auth/logout":
		// logout 仍需有效会话；无 CSRF 的风险是登出 CSRF，可接受但保留会话校验。
		return path != "/api/auth/logout"
	case strings.HasPrefix(path, "/oauth/"):
		return true
	}
	return false
}

// RevokeCurrent 撤销当前 Cookie 会话。
func (s *Service) RevokeCurrent(ctx context.Context, actor *Actor) error {
	if actor == nil || actor.AuthType != AuthCookie {
		return nil
	}
	_, err := s.Store.Exec(ctx, `update sessions set revoked_at = now() where id = $1 and revoked_at is null`, actor.SessionID)
	return err
}

// RevokeOtherSessions 撤销除当前会话外的全部会话。
func (s *Service) RevokeOtherSessions(ctx context.Context, userID, keepSessionID string) error {
	_, err := s.Store.Exec(ctx, `update sessions set revoked_at = now()
		where user_id = $1 and revoked_at is null and id <> $2`, userID, keepSessionID)
	return err
}

// RevokeAllUserCredentials 撤销账号全部会话与 OAuth 令牌（禁用账号时调用）。
func (s *Service) RevokeAllUserCredentials(ctx context.Context, userID string) error {
	return s.Store.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `update sessions set revoked_at = now() where user_id = $1 and revoked_at is null`, userID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update oauth_tokens set revoked_at = now() where user_id = $1 and revoked_at is null`, userID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update oauth_codes set consumed_at = now() where user_id = $1 and consumed_at is null`, userID); err != nil {
			return err
		}
		return nil
	})
}

// RevalidateActorUser 在敏感动作执行前重新读取账号状态与角色，避免凭证撤销后继续操作。
func (s *Service) RevalidateActorUser(ctx context.Context, actor *Actor) (*Actor, error) {
	if actor == nil || actor.AuthType == AuthBearer {
		// Bearer 在每次请求已校验；这里仍刷新用户状态。
	}
	u, err := db.One[struct {
		ID     string `db:"id"`
		Role   string `db:"role"`
		Status string `db:"status"`
	}](ctx, s.Store, `select id, role, status from users where id = $1`, actor.User.ID)
	if err != nil {
		return nil, httpx.Err(http.StatusUnauthorized, "invalid_token", "账号不存在或已被删除")
	}
	if u.Status != "active" {
		return nil, httpx.Err(http.StatusForbidden, "account_disabled", "账号已被禁用")
	}
	actor.User.Role = u.Role
	actor.User.Status = u.Status
	return actor, nil
}
