// Package oauth 实现 OAuth 2.1 授权码 + PKCE（S256）、动态客户端注册、
// refresh/revoke 与发现元数据。所有 access/refresh token 只存 SHA-256。
package oauth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/auth"
	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/model"
)

var SupportedScopes = []string{auth.ScopeRead, auth.ScopeSocial, auth.ScopeFeedback, auth.ScopePublish, auth.ScopeAdmin}

var DefaultScopes = []string{auth.ScopeRead, auth.ScopeSocial, auth.ScopeFeedback, auth.ScopePublish}

// DirectoryLoginFunc 由 api.Server 提供：验证目录凭据并解析/创建雅集账号。
// 返回错误时由授权页显示通用失败信息，不泄漏目录内部错误。
type DirectoryLoginFunc func(r *http.Request, username, password string) (*model.User, *httpx.APIError)

type Server struct {
	Cfg   *config.Config
	Store *db.Store
	Auth  *auth.Service
	mux   *http.ServeMux

	directoryLogin DirectoryLoginFunc
}

// SetDirectoryLogin 启用授权页上的目录账号登录入口。未设置时只显示本地账号
// 登录，LDAP 用户仍可先在主站登录后再打开授权页。
func (s *Server) SetDirectoryLogin(fn DirectoryLoginFunc) { s.directoryLogin = fn }

func New(cfg *config.Config, store *db.Store) *Server {
	s := &Server{Cfg: cfg, Store: store, Auth: auth.New(store, cfg), mux: http.NewServeMux()}
	m := s.mux
	m.HandleFunc("GET /.well-known/oauth-authorization-server", s.handleAuthServerMetadata)
	m.HandleFunc("GET /.well-known/oauth-protected-resource", s.handleProtectedResourceMetadata)
	m.HandleFunc("POST /oauth/register", s.handleRegisterClient)
	m.HandleFunc("GET /oauth/authorize", s.handleAuthorizePage)
	m.HandleFunc("POST /oauth/authorize", s.handleAuthorizeSubmit)
	m.HandleFunc("POST /oauth/token", s.handleToken)
	m.HandleFunc("POST /oauth/revoke", s.handleRevoke)
	m.HandleFunc("POST /oauth/introspect", s.handleIntrospect)
	m.HandleFunc("/oauth/", func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
	})
	m.HandleFunc("/.well-known/", func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
	})
	return s
}

func (s *Server) Handler() http.Handler { return s.mux }

func (s *Server) handleAuthServerMetadata(w http.ResponseWriter, r *http.Request) {
	origin := strings.TrimRight(s.Cfg.PublicOrigin, "/")
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"issuer":                                origin,
		"authorization_endpoint":                origin + "/oauth/authorize",
		"token_endpoint":                        origin + "/oauth/token",
		"registration_endpoint":                 origin + "/oauth/register",
		"revocation_endpoint":                   origin + "/oauth/revoke",
		"scopes_supported":                      SupportedScopes,
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"none"},
	})
}

func (s *Server) handleProtectedResourceMetadata(w http.ResponseWriter, r *http.Request) {
	origin := strings.TrimRight(s.Cfg.PublicOrigin, "/")
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"resource":                 origin,
		"authorization_servers":    []string{origin},
		"scopes_supported":         SupportedScopes,
		"bearer_methods_supported": []string{"header"},
		"resource_documentation":   origin + "/docs/api-contract.md",
	})
}

type registerClientRequest struct {
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	Scope                   string   `json:"scope"`
}

func (s *Server) handleRegisterClient(w http.ResponseWriter, r *http.Request) {
	var req registerClientRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata", "请求 JSON 格式不正确")
		return
	}
	req.ClientName = strings.TrimSpace(req.ClientName)
	if req.ClientName == "" || len([]rune(req.ClientName)) > 80 {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata", "client_name 必须为 1–80 字符")
		return
	}
	if len(req.RedirectURIs) == 0 || len(req.RedirectURIs) > 10 {
		writeOAuthError(w, http.StatusBadRequest, "invalid_redirect_uri", "redirect_uris 必须为 1–10 个")
		return
	}
	for _, raw := range req.RedirectURIs {
		u, err := url.Parse(raw)
		if err != nil || u.Fragment != "" || u.Host == "" {
			writeOAuthError(w, http.StatusBadRequest, "invalid_redirect_uri", "回调地址必须是绝对地址且不含片段")
			return
		}
		if u.Scheme != "https" {
			host := strings.ToLower(u.Hostname())
			if !(u.Scheme == "http" && (host == "localhost" || host == "127.0.0.1" || host == "::1")) {
				writeOAuthError(w, http.StatusBadRequest, "invalid_redirect_uri", "回调地址只允许 https 或 localhost/127.0.0.1")
				return
			}
		}
	}
	if req.TokenEndpointAuthMethod != "" && req.TokenEndpointAuthMethod != "none" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata", "首版只支持公共客户端 token_endpoint_auth_method=none")
		return
	}
	grantTypes := req.GrantTypes
	if len(grantTypes) == 0 {
		grantTypes = []string{"authorization_code", "refresh_token"}
	}
	for _, g := range grantTypes {
		if g != "authorization_code" && g != "refresh_token" {
			writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata", "不支持的 grant_type")
			return
		}
	}
	respTypes := req.ResponseTypes
	if len(respTypes) == 0 {
		respTypes = []string{"code"}
	}
	for _, rt := range respTypes {
		if rt != "code" {
			writeOAuthError(w, http.StatusBadRequest, "invalid_client_metadata", "首版只支持 response_type=code")
			return
		}
	}
	scope := normalizeScopeString(req.Scope, DefaultScopes)
	if scope == "" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_scope", "scope 中包含不支持的项")
		return
	}
	client := model.OAuthClient{
		ID: ids.New("client"), ClientName: req.ClientName, RedirectURIs: req.RedirectURIs,
		GrantTypes: grantTypes, ResponseTypes: respTypes, TokenEndpointAuthMethod: "none",
		Scope: scope, CreatedAt: time.Now().UTC(),
	}
	_, err := s.Store.Pool.Exec(r.Context(), `insert into oauth_clients(id,client_name,redirect_uris,grant_types,response_types,token_endpoint_auth_method,scope,created_at)
		values($1,$2,$3,$4,$5,$6,$7,$8)`, client.ID, client.ClientName, client.RedirectURIs,
		client.GrantTypes, client.ResponseTypes, client.TokenEndpointAuthMethod, client.Scope, client.CreatedAt)
	if err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "注册客户端失败")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{
		"client_id": client.ID, "client_name": client.ClientName, "redirect_uris": client.RedirectURIs,
		"grant_types": client.GrantTypes, "response_types": client.ResponseTypes,
		"token_endpoint_auth_method": "none", "scope": client.Scope,
		"client_id_issued_at": client.CreatedAt.Unix(),
	})
}

// authorizeState 是 HMAC 签名的授权请求上下文。
type authorizeState struct {
	ClientID    string   `json:"client_id"`
	RedirectURI string   `json:"redirect_uri"`
	State       string   `json:"state"`
	Scopes      []string `json:"scopes"`
	Challenge   string   `json:"challenge"`
	ExpiresUnix int64    `json:"exp"`
}

func (s *Server) signState(st *authorizeState) string {
	raw, _ := json.Marshal(st)
	body := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, []byte(s.Cfg.SessionSecret))
	mac.Write([]byte(body))
	return body + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Server) verifyState(token string) (*authorizeState, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return nil, fmt.Errorf("状态无效")
	}
	mac := hmac.New(sha256.New, []byte(s.Cfg.SessionSecret))
	mac.Write([]byte(parts[0]))
	want := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(want), []byte(parts[1])) {
		return nil, fmt.Errorf("状态签名无效")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, fmt.Errorf("状态无效")
	}
	var st authorizeState
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, fmt.Errorf("状态无效")
	}
	if time.Now().Unix() > st.ExpiresUnix {
		return nil, fmt.Errorf("授权请求已过期")
	}
	return &st, nil
}

func (s *Server) consentToken(signed string) string {
	mac := hmac.New(sha256.New, []byte(s.Cfg.SessionSecret))
	mac.Write([]byte("consent:" + signed))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Server) setConsentCookie(w http.ResponseWriter, signed string) {
	http.SetCookie(w, &http.Cookie{
		Name: "yaji_oauth_consent", Value: s.consentToken(signed), Path: "/oauth",
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.Cfg.CookieSecure, MaxAge: 600,
	})
}

var authorizeTmpl = template.Must(template.New("authorize").Parse(`<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>授权 {{.ClientName}} · 雅集</title>
<style>
body{font-family:system-ui,-apple-system,"Segoe UI",sans-serif;background:#f6f4ef;color:#222;margin:0}
.card{max-width:520px;margin:8vh auto;background:#fff;border:1px solid #e4ded2;border-radius:16px;padding:32px;box-shadow:0 8px 30px rgba(0,0,0,.06)}
h1{font-size:22px;margin:0 0 6px} .muted{color:#777;font-size:14px}
.scopes{background:#faf8f4;border-radius:10px;padding:12px 16px;margin:18px 0;font-size:14px}
label{display:block;font-size:13px;margin:12px 0 4px;color:#555}
input{width:100%;box-sizing:border-box;padding:10px 12px;border:1px solid #d9d2c4;border-radius:8px;font-size:15px}
.actions{display:flex;gap:12px;margin-top:24px}
.check{display:flex;align-items:center;gap:8px;font-size:14px;color:#444;margin-top:14px}
.check input{width:auto;margin:0}
button{flex:1;padding:11px;border-radius:9px;border:1px solid #222;font-size:15px;cursor:pointer}
.primary{background:#222;color:#fff}.secondary{background:#fff;color:#222}
.err{background:#fdecea;color:#a12a20;padding:10px 12px;border-radius:8px;font-size:14px;margin-top:14px}
code{background:#f1eee7;padding:2px 6px;border-radius:5px;font-size:12px}
</style></head><body><main class="card">
<h1>授权 {{.ClientName}}</h1>
<p class="muted">客户端请求代表 <strong>{{if .User}}{{.User}}{{else}}你{{end}}</strong> 访问雅集。仅在信任该客户端时继续。</p>
<div class="scopes">请求作用域：{{range .Scopes}}<code>{{.}}</code> {{end}}</div>
{{if .Error}}<div class="err">{{.Error}}</div>{{end}}
<form method="post" action="/oauth/authorize">
<input type="hidden" name="state_token" value="{{.SignedState}}">
{{if not .LoggedIn}}
<label for="username">用户名</label><input id="username" name="username" autocomplete="username" required>
<label for="password">密码</label><input id="password" name="password" type="password" autocomplete="current-password" required>
{{if .LDAPEnabled}}<label class="check" for="use_ldap"><input id="use_ldap" type="checkbox" name="use_ldap" value="1">使用 LDAP 目录账号（无需本地密码）</label>{{end}}
{{end}}
<div class="actions">
<button class="secondary" name="decision" value="deny">拒绝</button>
<button class="primary" name="decision" value="approve">同意并授权</button>
</div>
</form>
</main></body></html>`))

type authorizePageData struct {
	ClientName  string
	Scopes      []string
	SignedState string
	LoggedIn    bool
	LDAPEnabled bool
	User        string
	Error       string
}

func (s *Server) loadClient(r *http.Request, clientID string) (*model.OAuthClient, error) {
	return db.One[model.OAuthClient](r.Context(), s.Store.Pool, `select * from oauth_clients where id=$1`, clientID)
}

func (s *Server) handleAuthorizePage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	clientID := q.Get("client_id")
	redirectURI := q.Get("redirect_uri")
	if q.Get("response_type") != "code" {
		writeOAuthError(w, http.StatusBadRequest, "unsupported_response_type", "只支持 response_type=code")
		return
	}
	if clientID == "" || redirectURI == "" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "缺少 client_id 或 redirect_uri")
		return
	}
	client, err := s.loadClient(r, clientID)
	if err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client", "客户端不存在")
		return
	}
	if !contains(client.RedirectURIs, redirectURI) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_redirect_uri", "redirect_uri 与注册值不精确匹配")
		return
	}
	state := q.Get("state")
	if state == "" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "缺少 state")
		return
	}
	challenge := q.Get("code_challenge")
	if challenge == "" || q.Get("code_challenge_method") != "S256" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "必须使用 PKCE code_challenge_method=S256")
		return
	}
	if len(challenge) < 43 || len(challenge) > 128 {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "code_challenge 长度必须为 43–128")
		return
	}
	scopes, ok := parseScopes(q.Get("scope"))
	if !ok {
		writeOAuthError(w, http.StatusBadRequest, "invalid_scope", "包含不支持的 scope")
		return
	}
	if len(scopes) == 0 {
		scopes = append([]string{}, DefaultScopes...)
	}
	signed := s.signState(&authorizeState{
		ClientID: client.ID, RedirectURI: redirectURI, State: state, Scopes: scopes,
		Challenge: challenge, ExpiresUnix: time.Now().Add(10 * time.Minute).Unix(),
	})
	s.setConsentCookie(w, signed)
	actor, _ := s.Auth.Resolve(r)
	data := authorizePageData{ClientName: client.ClientName, Scopes: scopes, SignedState: signed, LDAPEnabled: s.directoryLogin != nil}
	if actor != nil {
		data.LoggedIn = true
		data.User = actor.User.DisplayName
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	_ = authorizeTmpl.Execute(w, data)
}

func (s *Server) handleAuthorizeSubmit(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "表单解析失败")
		return
	}
	signed := r.FormValue("state_token")
	st, err := s.verifyState(signed)
	if err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	cookie, cerr := r.Cookie("yaji_oauth_consent")
	if cerr != nil || cookie.Value != s.consentToken(signed) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "授权表单已过期或跨站，请重新打开授权页")
		return
	}
	client, err := s.loadClient(r, st.ClientID)
	if err != nil || !contains(client.RedirectURIs, st.RedirectURI) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_client", "客户端或回调地址无效")
		return
	}
	decision := r.FormValue("decision")
	if decision == "deny" {
		redirectWith(w, r, st.RedirectURI, map[string]string{"error": "access_denied", "error_description": "用户拒绝了授权", "state": st.State})
		return
	}
	if decision != "approve" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "decision 必须为 approve 或 deny")
		return
	}
	actor, _ := s.Auth.Resolve(r)
	if actor == nil {
		username := strings.TrimSpace(r.FormValue("username"))
		password := r.FormValue("password")
		u, err := s.directoryOrLocalLogin(r, username, password)
		if err != nil {
			s.renderAuthorizeError(w, client, st, "账号或密码不正确，或目录暂不可用")
			return
		}
		token, csrf, _, err := s.Auth.CreateSession(r.Context(), u.ID)
		if err != nil {
			s.renderAuthorizeError(w, client, st, "创建会话失败，请稍后重试")
			return
		}
		s.Auth.SetCookies(w, token, csrf)
		actor = &auth.Actor{User: *u, AuthType: auth.AuthCookie}
	}
	granted := make([]string, 0, len(st.Scopes))
	for _, sc := range st.Scopes {
		if sc == auth.ScopeAdmin && !actor.IsAdmin() {
			continue
		}
		granted = append(granted, sc)
	}
	if len(granted) == 0 {
		s.renderAuthorizeError(w, client, st, "当前账号没有可授予的请求作用域")
		return
	}
	code := ids.Token(32)
	now := time.Now().UTC()
	_, err = s.Store.Pool.Exec(r.Context(), `insert into oauth_codes(id,code_hash,client_id,user_id,redirect_uri,scope,code_challenge,code_challenge_method,expires_at,created_at)
		values($1,$2,$3,$4,$5,$6,$7,'S256',$8,$9)`,
		ids.New("code"), auth.HashToken(code), client.ID, actor.User.ID, st.RedirectURI,
		strings.Join(granted, " "), st.Challenge, now.Add(5*time.Minute), now)
	if err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "创建授权码失败")
		return
	}
	redirectWith(w, r, st.RedirectURI, map[string]string{"code": code, "state": st.State})
}

// directoryOrLocalLogin 在授权页内完成本地或目录登录。目录登录只在显式勾选
// “使用 LDAP 目录账号”时启用，不回落到本地密码。
func (s *Server) directoryOrLocalLogin(r *http.Request, username, password string) (*model.User, error) {
	if s.directoryLogin != nil && r.FormValue("use_ldap") == "1" {
		u, apiErr := s.directoryLogin(r, username, password)
		if apiErr != nil {
			return nil, apiErr
		}
		return u, nil
	}
	u, err := db.One[model.User](r.Context(), s.Store.Pool, `select * from users where lower(username)=lower($1)`, username)
	if err != nil || u.Status != "active" {
		return nil, errors.New("账号不存在或已禁用")
	}
	ok, verr := auth.VerifyPassword(u.PasswordHash, password)
	if verr != nil || !ok {
		return nil, errors.New("密码不正确")
	}
	return u, nil
}

func (s *Server) renderAuthorizeError(w http.ResponseWriter, client *model.OAuthClient, st *authorizeState, msg string) {
	signed := s.signState(st)
	s.setConsentCookie(w, signed)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = authorizeTmpl.Execute(w, authorizePageData{
		ClientName: client.ClientName, Scopes: st.Scopes, SignedState: signed, Error: msg,
		LDAPEnabled: s.directoryLogin != nil,
	})
}

func redirectWith(w http.ResponseWriter, r *http.Request, raw string, params map[string]string) {
	u, err := url.Parse(raw)
	if err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_redirect_uri", "回调地址无效")
		return
	}
	q := u.Query()
	for k, v := range params {
		if v != "" {
			q.Set(k, v)
		}
	}
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func (s *Server) handleToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "表单解析失败")
		return
	}
	clientID := r.FormValue("client_id")
	client, err := s.loadClient(r, clientID)
	if err != nil {
		writeOAuthError(w, http.StatusUnauthorized, "invalid_client", "客户端不存在")
		return
	}
	grantType := r.FormValue("grant_type")
	switch grantType {
	case "authorization_code":
		s.tokenAuthorizationCode(w, r, client)
	case "refresh_token":
		s.tokenRefresh(w, r, client)
	default:
		writeOAuthError(w, http.StatusBadRequest, "unsupported_grant_type", "只支持 authorization_code 与 refresh_token")
	}
}

func (s *Server) tokenAuthorizationCode(w http.ResponseWriter, r *http.Request, client *model.OAuthClient) {
	code := r.FormValue("code")
	redirectURI := r.FormValue("redirect_uri")
	verifier := r.FormValue("code_verifier")
	if code == "" || redirectURI == "" || verifier == "" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "缺少 code、redirect_uri 或 code_verifier")
		return
	}
	var access, refresh, scope string
	var expiresIn int64
	err := s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
		oc, err := db.One[model.OAuthCode](r.Context(), tx, `select * from oauth_codes where code_hash=$1 for update`, auth.HashToken(code))
		if err != nil {
			return fmt.Errorf("invalid_grant")
		}
		if oc.ClientID != client.ID || oc.RedirectURI != redirectURI || oc.ConsumedAt != nil || time.Now().UTC().After(oc.ExpiresAt) {
			return fmt.Errorf("invalid_grant")
		}
		if !auth.VerifyPKCE(verifier, oc.CodeChallenge) {
			return fmt.Errorf("invalid_grant")
		}
		user, err := db.One[model.User](r.Context(), tx, `select * from users where id=$1`, oc.UserID)
		if err != nil || user.Status != "active" {
			return fmt.Errorf("invalid_grant")
		}
		tag, err := tx.Exec(r.Context(), `update oauth_codes set consumed_at=now() where id=$1 and consumed_at is null`, oc.ID)
		if err != nil || tag.RowsAffected() != 1 {
			return fmt.Errorf("invalid_grant")
		}
		access, refresh, expiresIn, err = s.issueTokens(r.Context(), tx, client.ID, oc.UserID, oc.Scope, "")
		scope = oc.Scope
		return err
	})
	if err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "授权码无效、已过期或已被使用")
		return
	}
	s.writeTokenResponse(w, access, refresh, scope, expiresIn)
}

func (s *Server) tokenRefresh(w http.ResponseWriter, r *http.Request, client *model.OAuthClient) {
	refreshToken := r.FormValue("refresh_token")
	if refreshToken == "" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "缺少 refresh_token")
		return
	}
	var access, refresh, scope string
	var expiresIn int64
	err := s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
		tok, err := db.One[model.OAuthToken](r.Context(), tx, `select * from oauth_tokens where token_hash=$1 and kind='refresh' for update`, auth.HashToken(refreshToken))
		if err != nil || tok.ClientID != client.ID {
			return fmt.Errorf("invalid_grant")
		}
		if tok.RevokedAt != nil {
			// refresh token 重放：标记后由外层（事务回滚后）撤销整个 token family，
			// 否则 return error 会把撤销一起回滚。
			return &refreshReuseError{familyID: tok.FamilyID}
		}
		if time.Now().UTC().After(tok.ExpiresAt) {
			return fmt.Errorf("invalid_grant")
		}
		user, err := db.One[model.User](r.Context(), tx, `select * from users where id=$1`, tok.UserID)
		if err != nil || user.Status != "active" {
			return fmt.Errorf("invalid_grant")
		}
		if _, err := tx.Exec(r.Context(), `update oauth_tokens set revoked_at=now() where id=$1`, tok.ID); err != nil {
			return err
		}
		access, refresh, expiresIn, err = s.issueTokens(r.Context(), tx, client.ID, tok.UserID, tok.Scope, tok.FamilyID)
		scope = tok.Scope
		return err
	})
	if err != nil {
		var reuse *refreshReuseError
		if errors.As(err, &reuse) && reuse.familyID != "" {
			_, _ = s.Store.Pool.Exec(context.Background(), `update oauth_tokens set revoked_at=now() where family_id=$1 and revoked_at is null`, reuse.familyID)
		}
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "refresh_token 无效、已过期或已被撤销")
		return
	}
	s.writeTokenResponse(w, access, refresh, scope, expiresIn)
}

type refreshReuseError struct{ familyID string }

func (e *refreshReuseError) Error() string { return "refresh token reused" }

func (s *Server) issueTokens(ctx context.Context, tx pgx.Tx, clientID, userID, scope, family string) (access, refresh string, expiresIn int64, err error) {
	now := time.Now().UTC()
	access = ids.Token(32)
	refresh = ids.Token(48)
	if family == "" {
		family = ids.New("tfam")
	}
	accessExp := now.Add(time.Hour)
	refreshExp := now.Add(30 * 24 * time.Hour)
	_, err = tx.Exec(ctx, `insert into oauth_tokens(id,token_hash,kind,client_id,user_id,scope,family_id,expires_at,created_at)
		values($1,$2,'access',$3,$4,$5,$6,$7,$8)`,
		ids.New("tok"), auth.HashToken(access), clientID, userID, scope, family, accessExp, now)
	if err != nil {
		return "", "", 0, err
	}
	_, err = tx.Exec(ctx, `insert into oauth_tokens(id,token_hash,kind,client_id,user_id,scope,family_id,expires_at,created_at)
		values($1,$2,'refresh',$3,$4,$5,$6,$7,$8)`,
		ids.New("tok"), auth.HashToken(refresh), clientID, userID, scope, family, refreshExp, now)
	if err != nil {
		return "", "", 0, err
	}
	return access, refresh, int64(time.Hour / time.Second), nil
}

func (s *Server) writeTokenResponse(w http.ResponseWriter, access, refresh, scope string, expiresIn int64) {
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"access_token": access, "token_type": "Bearer", "expires_in": expiresIn,
		"refresh_token": refresh, "scope": scope,
	})
}

func (s *Server) handleRevoke(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "表单解析失败")
		return
	}
	token := r.FormValue("token")
	clientID := r.FormValue("client_id")
	if token == "" {
		w.WriteHeader(http.StatusOK)
		return
	}
	tok, err := db.One[model.OAuthToken](r.Context(), s.Store.Pool, `select * from oauth_tokens where token_hash=$1`, auth.HashToken(token))
	if err == nil && (clientID == "" || tok.ClientID == clientID) {
		if tok.Kind == "refresh" {
			_, _ = s.Store.Pool.Exec(r.Context(), `update oauth_tokens set revoked_at=now() where family_id=$1 and revoked_at is null`, tok.FamilyID)
		} else {
			_, _ = s.Store.Pool.Exec(r.Context(), `update oauth_tokens set revoked_at=now() where id=$1`, tok.ID)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleIntrospect(w http.ResponseWriter, r *http.Request) {
	writeOAuthError(w, http.StatusNotImplemented, "unsupported", "introspection 首批未实现")
}

func writeOAuthError(w http.ResponseWriter, status int, code, desc string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": code, "error_description": desc})
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func parseScopes(raw string) ([]string, bool) {
	if strings.TrimSpace(raw) == "" {
		return nil, true
	}
	seen := map[string]bool{}
	var out []string
	for _, sc := range strings.Fields(raw) {
		if !contains(SupportedScopes, sc) {
			return nil, false
		}
		if !seen[sc] {
			seen[sc] = true
			out = append(out, sc)
		}
	}
	return out, true
}

func normalizeScopeString(raw string, def []string) string {
	scopes, ok := parseScopes(raw)
	if !ok {
		return ""
	}
	if len(scopes) == 0 {
		scopes = def
	}
	return strings.Join(scopes, " ")
}
