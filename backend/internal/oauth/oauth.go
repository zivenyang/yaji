// Package oauth 实现 OAuth 2.1 授权码 + PKCE（S256）、动态客户端注册、
// refresh/revoke 与发现元数据。所有 access/refresh token 只存 SHA-256。
package oauth

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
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
	"yaji/internal/platform"
)

// SupportedScopes / DefaultScopes 是 auth 包唯一定义的投影，避免 OAuth 元数据、
// 同意页、requestableScopes 与工具发现各维护一份。
var SupportedScopes = auth.SupportedScopes

var DefaultScopes = auth.DefaultScopes

type Server struct {
	ReviewCheck auth.ReviewCheck
	Cfg         *config.Config
	Store       *db.Store
	Auth        *auth.Service
	mux         *http.ServeMux

	// limiter 是 OAuth 入口限流（动态注册 / 授权登录 / token 兑换），单实例进程内。
	// 授权页 GET 不计入；POST approve/deny 计入，防暴力破解与注册滥用。
	limiter *httpx.RateLimiter
}

// SetRateLimiter 注入实例级 OAuth 入口限流器（nil=禁用）。
func (s *Server) SetRateLimiter(l *httpx.RateLimiter) { s.limiter = l }

func New(cfg *config.Config, store *db.Store) *Server {
	s := &Server{Cfg: cfg, Store: store, Auth: auth.New(store, cfg), mux: http.NewServeMux()}
	m := s.mux
	m.HandleFunc("GET /.well-known/oauth-authorization-server", s.handleAuthServerMetadata)
	m.HandleFunc("GET /.well-known/oauth-protected-resource", s.handleProtectedResourceMetadata)
	// 路径级 MCP resource 元数据：resource = <PublicOrigin>/mcp（RFC 9728 §3.1）。
	m.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", s.handleMCPProtectedResourceMetadata)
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

func (s *Server) Handler() http.Handler {
	// 顺序：先做 canonical origin 重定向（不消耗限流预算、不进入业务），
	// 再做写入口限流。
	return s.withCanonicalOriginRedirect(s.withRateLimit(s.mux))
}

// oauthRateLimitedPaths 是需要限流的 OAuth 写入口：动态注册、授权同意/登录、token 兑换。
var oauthRateLimitedPaths = map[string]bool{
	"/oauth/register":  true,
	"/oauth/authorize": true,
	"/oauth/token":     true,
}

// withRateLimit 对 OAuth 写入口按真实客户端 IP 做实例级限流；
// 超限 429 + error=rate_limited + Retry-After（单实例进程内，重启清零）。
func (s *Server) withRateLimit(next http.Handler) http.Handler {
	if s.limiter == nil || !s.limiter.Enabled() {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && oauthRateLimitedPaths[r.URL.Path] {
			ip := s.Cfg.ClientIP(r.RemoteAddr, r.Header.Get("X-Forwarded-For"))
			if ok, retryAfter := s.limiter.Allow("ip:" + ip); !ok {
				seconds := int((retryAfter + time.Second - 1) / time.Second)
				if seconds < 1 {
					seconds = 1
				}
				w.Header().Set("Retry-After", fmt.Sprintf("%d", seconds))
				w.Header().Set("Cache-Control", "no-store")
				httpx.WriteJSON(w, http.StatusTooManyRequests, map[string]any{
					"error": "rate_limited", "error_description": "请求过于频繁，请稍后重试",
				})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleAuthServerMetadata(w http.ResponseWriter, r *http.Request) {
	origin := strings.TrimRight(s.Cfg.PublicOrigin, "/")
	grants, methods := []string{"authorization_code", "refresh_token"}, []string{"none"}
	if s.Cfg.DelegationEnabled() || len(s.Cfg.Writers) > 0 || s.Cfg.M5Enabled() {
		grants = append(grants, jwtGrant)
		methods = append(methods, "private_key_jwt")
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"issuer":                                origin,
		"authorization_endpoint":                origin + "/oauth/authorize",
		"token_endpoint":                        origin + "/oauth/token",
		"registration_endpoint":                 origin + "/oauth/register",
		"revocation_endpoint":                   origin + "/oauth/revoke",
		"scopes_supported":                      SupportedScopes,
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 grants,
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": methods,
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

// handleMCPProtectedResourceMetadata 是 /mcp 的 canonical resource 元数据。
// 该 resource 与授权码/access/refresh 存储及 /mcp 验票使用同一个受信配置值。
func (s *Server) handleMCPProtectedResourceMetadata(w http.ResponseWriter, r *http.Request) {
	origin := strings.TrimRight(s.Cfg.PublicOrigin, "/")
	w.Header().Set("Cache-Control", "no-store")
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"resource":                 origin + "/mcp",
		"authorization_servers":    []string{origin},
		"scopes_supported":         SupportedScopes,
		"bearer_methods_supported": []string{"header"},
		"resource_documentation":   origin + "/docs/agent-connect.md",
	})
}

// canonicalResource 把客户端显式 resource 归一为受信 canonical 值。
// 只接受实例 API 资源（PublicOrigin）或 MCP 资源（PublicOrigin/mcp），
// 空值表示实例 API 缺省；同 scheme/端口的 loopback 别名（localhost 与
// 127.0.0.1 等）归一为 canonical origin，其余错实例或其它路径一律拒绝。
func (s *Server) canonicalResource(raw string) (string, bool) {
	origin := s.canonicalOrigin()
	v := strings.TrimRight(strings.TrimSpace(raw), "/")
	switch v {
	case "", origin:
		return origin, true
	case origin + "/mcp":
		return origin + "/mcp", true
	}
	if alias, ok := s.loopbackAliasResource(v); ok {
		return alias, true
	}
	return "", false
}

// canonicalResourceOr 把数据库中的可空 resource 归一为 canonical 值；
// NULL/空表示升级前实例 API 资源。
func (s *Server) canonicalResourceOr(stored *string) string {
	if stored != nil {
		if v := strings.TrimRight(strings.TrimSpace(*stored), "/"); v != "" {
			return v
		}
	}
	return strings.TrimRight(s.Cfg.PublicOrigin, "/")
}

// requestResource 解析并校验授权/token 请求中的 resource 参数（RFC 8707）。
// explicit=false 表示请求未携带 resource（按实例 API 缺省）。
func requestResource(w http.ResponseWriter, r *http.Request, s *Server) (resource string, explicit bool, ok bool) {
	values := r.Form["resource"]
	if len(values) > 1 {
		writeOAuthError(w, http.StatusBadRequest, codeInvalidTarget, "resource 只能出现一次")
		return "", false, false
	}
	if len(values) == 0 {
		return "", false, true
	}
	if len(values) == 1 && strings.TrimSpace(values[0]) == "" {
		return "", false, true
	}
	canonical, valid := s.canonicalResource(values[0])
	if !valid {
		writeOAuthError(w, http.StatusBadRequest, codeInvalidTarget, s.invalidTargetMessage())
		return "", false, false
	}
	return canonical, true, true
}

type registerClientRequest struct {
	ClientID                string   `json:"client_id"`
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
	if s.Auth.Reserved(r.Context(), req.ClientID) || req.TokenEndpointAuthMethod != "" && req.TokenEndpointAuthMethod != "none" {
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
	Session     string
	Request     string
	ClientID    string   `json:"client_id"`
	RedirectURI string   `json:"redirect_uri"`
	State       string   `json:"state"`
	Scopes      []string `json:"scopes"`
	Challenge   string   `json:"challenge"`
	Resource    string   `json:"resource,omitempty"`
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

// consentFetchHeader 是授权页脚本同源 fetch 提交同意/拒绝时的显式标记；
// 服务端据此返回 JSON 回调地址，由页面做顶层导航，而不是返回 302。
// 302 的跨源 callback 会被 CSP form-action 'self' 拦截：Chrome 把重定向
// 目标也纳入 form-action 检查，跨端口 loopback（localhost:8000 对
// localhost:18080）即非同源。
const consentFetchHeader = "X-Yaji-Consent-Mode"

const consentFetchValue = "navigate"

// isConsentFetch 只认授权页脚本的显式标记。跨源页面无法自带自定义请求头
// （先要预检，本端点不返回 CORS 许可），因此不能被第三方诱导进入 JSON 分支。
func isConsentFetch(r *http.Request) bool {
	return r.Header.Get(consentFetchHeader) == consentFetchValue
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
button:disabled{opacity:.55;cursor:progress}
code{background:#f1eee7;padding:2px 6px;border-radius:5px;font-size:12px}
</style></head><body><main class="card">
<h1>授权 {{.ClientName}}</h1>
<p class="muted">客户端请求代表 <strong>{{if .User}}{{.User}}{{else}}你{{end}}</strong> 访问雅集。仅在信任该客户端时继续。</p>
<div class="scopes">请求作用域：{{range .Scopes}}<code>{{.}}</code> {{end}}</div>
{{if .Error}}<div class="err">{{.Error}}</div>{{end}}
<form method="post" action="/oauth/authorize">
<input type="hidden" name="state_token" value="{{.SignedState}}">
<div class="actions">
<button class="secondary" name="decision" value="deny">拒绝</button>
<button class="primary" name="decision" value="approve">同意并授权</button>
</div>
</form>
</main>
<script>
(function () {
  var form = document.querySelector('form');
  if (!form) return;
  var pending = false;
  function showError(message) {
    var box = document.querySelector('.err');
    if (!box) {
      box = document.createElement('div');
      box.className = 'err';
      form.parentNode.insertBefore(box, form);
    }
    box.textContent = message;
  }
  function setEnabled(enabled) {
    var buttons = form.querySelectorAll('button');
    for (var i = 0; i < buttons.length; i++) buttons[i].disabled = !enabled;
  }
  // 同源 fetch 提交同意/拒绝：POST 的 302 目标是跨源 loopback callback，
  // Chrome 会把重定向目标纳入 form-action 检查而整单拦截；改为由页面拿 JSON
  // 回调地址后 window.location.assign 做顶层导航（form-action 不约束导航）。
  // 未启用脚本时仍回退为普通表单 POST（服务端保持 302 语义）。
  form.addEventListener('submit', function (event) {
    event.preventDefault();
    if (pending) return;
    var body = new FormData(form);
    var submitter = event.submitter;
    if (submitter && submitter.name) body.append(submitter.name, submitter.value);
    pending = true;
    setEnabled(false);
    fetch(form.getAttribute('action'), {
      method: 'POST',
      body: new URLSearchParams(body),
      credentials: 'same-origin',
      cache: 'no-store',
      headers: {'Accept': 'application/json', 'X-Yaji-Consent-Mode': 'navigate'}
    }).then(function (response) {
      return response.json().catch(function () { return {}; }).then(function (data) {
        return {ok: response.ok, data: data};
      });
    }).then(function (result) {
      if (result.ok && result.data.redirect_url) {
        window.location.assign(result.data.redirect_url);
        return;
      }
      pending = false;
      setEnabled(true);
      showError(result.data.error_description || '提交失败，请重新打开授权页后重试');
    }).catch(function () {
      pending = false;
      setEnabled(true);
      showError('网络异常，请稍后重试');
    });
  });
})();
</script>
</body></html>`))

type authorizePageData struct {
	ClientName  string
	Scopes      []string
	SignedState string
	LoggedIn    bool
	User        string
	Error       string
}

func (s *Server) loadClient(r *http.Request, clientID string) (*model.OAuthClient, error) {
	if s.Auth.Reserved(r.Context(), clientID) {
		return nil, db.ErrNotFound
	}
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
	if len(q["resource"]) > 1 {
		writeOAuthError(w, http.StatusBadRequest, codeInvalidTarget, "resource 只能出现一次")
		return
	}
	resource, validResource := s.canonicalResource(q.Get("resource"))
	if !validResource {
		writeOAuthError(w, http.StatusBadRequest, codeInvalidTarget, s.invalidTargetMessage())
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
	// 请求 scope 必须 ⊆ 客户端注册 scope；授权页只展示交集，不把注册范围扩大。
	clientSet := absoluteScopeSet(client.Scope)
	for _, sc := range scopes {
		if !clientSet[sc] {
			writeOAuthError(w, http.StatusBadRequest, "invalid_scope", "请求 scope 超出该客户端注册范围: "+sc)
			return
		}
	}
	scopes = intersectScopeList(scopes, clientSet)
	actor, ae := s.Auth.ResolveCookieSession(r)
	if ae != nil {
		writeOAuthError(w, 503, "temporarily_unavailable", "平台暂不可用")
		return
	}
	if actor == nil {
		s.Auth.ResumeConsent(w, r)
		return
	}
	signed := s.signState(&authorizeState{Session: actor.SessionID, Request: ids.Token(24),
		ClientID: client.ID, RedirectURI: redirectURI, State: state, Scopes: scopes,
		Challenge: challenge, Resource: resource, ExpiresUnix: time.Now().Add(10 * time.Minute).Unix(),
	})
	s.setConsentCookie(w, signed)
	data := authorizePageData{ClientName: client.ClientName, Scopes: scopes, SignedState: signed, LoggedIn: true, User: actor.User.DisplayName + " (@" + actor.User.Username + ")"}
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
	actor, ae := s.Auth.ResolveCookieSession(r)
	if ae != nil {
		writeOAuthError(w, 503, "temporarily_unavailable", "平台暂不可用")
		return
	}
	if actor == nil || actor.SessionID != st.Session {
		writeOAuthError(w, 400, "invalid_request", "登录已变更，请重新授权")
		return
	}
	tag, err := s.Store.Exec(r.Context(), `insert into oauth_decisions values($1,to_timestamp($2)) on conflict do nothing`, auth.HashToken(signed), st.ExpiresUnix)
	if err != nil || tag.RowsAffected() != 1 {
		writeOAuthError(w, 400, "invalid_request", "授权表单已失效")
		return
	}
	decision := r.FormValue("decision")
	if decision == "deny" {
		consentRedirect(w, r, st.RedirectURI, map[string]string{"error": "access_denied", "error_description": "用户拒绝了授权", "state": st.State})
		return
	}
	if decision != "approve" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "decision 必须为 approve 或 deny")
		return
	}
	// grant = 请求 scope ∩ 客户端注册 scope ∩ 当前浏览器会话可授予 scope；
	// 管理员 scope 需账号角色 admin（token 只存交集结果，不用角色推导代表 grant）。
	granted, registeredOK := intersectRequestedScopes(st.Scopes, client.Scope, actor)
	if !registeredOK {
		s.renderAuthorizeError(w, r, client, st, "请求作用域超出客户端注册范围")
		return
	}
	if len(granted) == 0 {
		s.renderAuthorizeError(w, r, client, st, "当前账号没有可授予的请求作用域")
		return
	}
	code := ids.Token(32)
	now := time.Now().UTC()
	tag, err = s.Store.Pool.Exec(r.Context(), `insert into oauth_codes(id,code_hash,client_id,user_id,redirect_uri,scope,code_challenge,code_challenge_method,expires_at,created_at,resource,subject_version,policy_version,identity_id)
 select $1,$2,$3,$4,$5,$6,$7,'S256',$8,$9,$10,subject_version,policy_version,identity_id from sessions where id=$11 and user_id=$4 and revoked_at is null and expires_at>now() for share`,
		ids.New("code"), auth.HashToken(code), client.ID, actor.User.ID, st.RedirectURI,
		strings.Join(granted, " "), st.Challenge, now.Add(5*time.Minute), now, st.Resource, actor.SessionID)
	if err != nil || tag.RowsAffected() != 1 {
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "创建授权码失败")
		return
	}
	consentRedirect(w, r, st.RedirectURI, map[string]string{"code": code, "state": st.State})
}

func (s *Server) renderAuthorizeError(w http.ResponseWriter, r *http.Request, client *model.OAuthClient, st *authorizeState, msg string) {
	// fetch 模式不重新签发 state/consent cookie：原 state_token 与新 Cookie 仍
	// 配对有效，页面 JS 可在同一表单上修正后重试；这里只返回可展示的错误。
	if isConsentFetch(r) {
		writeOAuthError(w, http.StatusBadRequest, "consent_failed", msg)
		return
	}
	signed := s.signState(st)
	s.setConsentCookie(w, signed)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = authorizeTmpl.Execute(w, authorizePageData{
		ClientName: client.ClientName, Scopes: st.Scopes, SignedState: signed, Error: msg,
	})
}

// consentRedirect 完成同意/拒绝的浏览器跳转，有两种响应模式：
//   - 普通表单 POST（含未启用脚本/API 验收）：302 到客户端注册的 callback，
//     保持既有语义；
//   - 授权页脚本的同源 fetch（isConsentFetch）：200 JSON {redirect_url}，
//     由页面 window.location.assign 做顶层导航。顶层导航不属于 form-action
//     的检查范围，因此跨端口 loopback callback 不再被 CSP 拦截。
func consentRedirect(w http.ResponseWriter, r *http.Request, raw string, params map[string]string) {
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
	if isConsentFetch(r) {
		// 回调地址含一次性授权码：禁止缓存，且不写 Location 以免被当作导航响应。
		w.Header().Set("Cache-Control", "no-store")
		httpx.WriteJSON(w, http.StatusOK, map[string]string{"redirect_url": u.String()})
		return
	}
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func (s *Server) handleToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	start := time.Now()
	body, readErr := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if readErr != nil {
		writeOAuthError(w, 400, "invalid_request", "表单过长")
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "表单解析失败")
		return
	}
	if s.m5Client(r.PostForm.Get("client_id")) {
		s.tokenM5(w, r, len(body), start)
		return
	}
	if contains(r.Form["grant_type"], jwtGrant) || contains(r.Form["client_id"], platform.GatewayID) || r.Form.Has("client_assertion") || r.Form.Has("client_assertion_type") || r.Form.Has("assertion") {
		if (s.Cfg.Trusted(r.PostForm.Get("client_id")) != nil || r.PostForm.Get("scope") != "yaji:read") && len(body) > 16<<10 {
			writeOAuthError(w, 400, "invalid_request", "直连表单过长")
			return
		}
		if s.Cfg.Writers[r.PostForm.Get("client_id")] != nil && r.PostForm.Get("scope") != auth.ScopeRead {
			ctx, cancel := context.WithDeadline(r.Context(), start.Add(5*time.Second))
			defer cancel()
			r = r.WithContext(ctx)
		}
		s.tokenDelegation(w, r)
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
	requestedResource, resourceExplicit, rok := requestResource(w, r, s)
	if !rok {
		return
	}
	var access, refresh, scope string
	var expiresIn int64
	err := s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
		oc, err := db.One[model.OAuthCode](r.Context(), tx, `select * from oauth_codes where code_hash=$1 for update`, auth.HashToken(code))
		if err != nil {
			return errInvalidGrant
		}
		if oc.ClientID != client.ID || oc.RedirectURI != redirectURI || oc.ConsumedAt != nil || time.Now().UTC().After(oc.ExpiresAt) {
			return errInvalidGrant
		}
		if !auth.VerifyPKCE(verifier, oc.CodeChallenge) {
			return errInvalidGrant
		}
		user, err := db.One[model.User](r.Context(), tx, `select * from users where id=$1`, oc.UserID)
		if err != nil || user.Status != "active" {
			return errInvalidGrant
		}
		tag, err := tx.Exec(r.Context(), `update oauth_codes set consumed_at=now() where id=$1 and consumed_at is null`, oc.ID)
		if err != nil || tag.RowsAffected() != 1 {
			return errInvalidGrant
		}
		// 兑换时再次与客户端注册 scope、当前账号角色上限取交集（防御 scope 收窄/降级后的历史码）。
		granted := intersectScopeList(strings.Fields(oc.Scope), absoluteScopeSet(client.Scope),
			auth.RoleGrantableScopes(&auth.Actor{User: *user}))
		if len(granted) == 0 {
			return errInvalidGrant
		}
		codeResource := s.canonicalResourceOr(oc.Resource)
		if resourceExplicit && requestedResource != codeResource {
			return errInvalidTarget
		}
		access, refresh, expiresIn, err = s.issueTokens(r.Context(), tx, client.ID, oc.UserID, strings.Join(granted, " "), "", codeResource, oc.SubjectVersion, oc.PolicyVersion, oc.IdentityID)
		scope = strings.Join(granted, " ")
		return err
	})
	if err != nil {
		writeTokenExchangeError(w, s, err, "授权码无效、已过期或已被使用")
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
	requestedResource, resourceExplicit, rok := requestResource(w, r, s)
	if !rok {
		return
	}
	var access, refresh, scope string
	var expiresIn int64
	err := s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
		tok, err := db.One[model.OAuthToken](r.Context(), tx, `select * from oauth_tokens where token_hash=$1 and kind='refresh' for update`, auth.HashToken(refreshToken))
		if err != nil || tok.ClientID != client.ID {
			return errInvalidGrant
		}
		if tok.RevokedAt != nil {
			// refresh token 重放：标记后由外层（事务回滚后）撤销整个 token family，
			// 否则 return error 会把撤销一起回滚。
			return &refreshReuseError{familyID: tok.FamilyID}
		}
		if time.Now().UTC().After(tok.ExpiresAt) {
			return errInvalidGrant
		}
		user, err := db.One[model.User](r.Context(), tx, `select * from users where id=$1`, tok.UserID)
		if err != nil || user.Status != "active" {
			return errInvalidGrant
		}
		if _, err := tx.Exec(r.Context(), `update oauth_tokens set revoked_at=now() where id=$1`, tok.ID); err != nil {
			return err
		}
		granted := intersectScopeList(strings.Fields(tok.Scope), absoluteScopeSet(client.Scope),
			auth.RoleGrantableScopes(&auth.Actor{User: *user}))
		if len(granted) == 0 {
			return errInvalidGrant
		}
		tokenResource := s.canonicalResourceOr(tok.Resource)
		if resourceExplicit && requestedResource != tokenResource {
			return errInvalidTarget
		}
		access, refresh, expiresIn, err = s.issueTokens(r.Context(), tx, client.ID, tok.UserID, strings.Join(granted, " "), tok.FamilyID, tokenResource, tok.SubjectVersion, tok.PolicyVersion, tok.IdentityID)
		scope = strings.Join(granted, " ")
		return err
	})
	if err != nil {
		var reuse *refreshReuseError
		if errors.As(err, &reuse) && reuse.familyID != "" {
			_, _ = s.Store.Pool.Exec(context.Background(), `update oauth_tokens set revoked_at=now() where family_id=$1 and revoked_at is null`, reuse.familyID)
		}
		writeTokenExchangeError(w, s, err, "refresh_token 无效、已过期或已被撤销")
		return
	}
	s.writeTokenResponse(w, access, refresh, scope, expiresIn)
}

// codeInvalidTarget 是 RFC 8707 资源不一致错误码；以 code 前缀声明以便契约 golden 扫描。
const codeInvalidTarget = "invalid_target"

var errInvalidGrant = errors.New("invalid_grant")

var errInvalidTarget = errors.New(codeInvalidTarget)

type refreshReuseError struct{ familyID string }

func (e *refreshReuseError) Error() string { return "refresh token reused" }

func (s *Server) issueTokens(ctx context.Context, tx pgx.Tx, clientID, userID, scope, family, resource string, version, policy int64, identity *string) (access, refresh string, expiresIn int64, err error) {
	now := time.Now().UTC()
	if e := s.Auth.CheckGrant(ctx, tx, userID, version, policy, identity); e != nil {
		if errors.Is(e, platform.Denied) {
			e = errInvalidGrant
		}
		return "", "", 0, e
	}
	access = ids.Token(32)
	refresh = ids.Token(48)
	if family == "" {
		family = ids.New("tfam")
	}
	accessExp := now.Add(time.Hour)
	refreshExp := now.Add(30 * 24 * time.Hour)
	_, err = tx.Exec(ctx, `insert into oauth_tokens(id,token_hash,kind,client_id,user_id,scope,family_id,expires_at,created_at,resource,subject_version,policy_version,identity_id)
		values($1,$2,'access',$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		ids.New("tok"), auth.HashToken(access), clientID, userID, scope, family, accessExp, now, resource, version, policy, identity)
	if err != nil {
		return "", "", 0, err
	}
	_, err = tx.Exec(ctx, `insert into oauth_tokens(id,token_hash,kind,client_id,user_id,scope,family_id,expires_at,created_at,resource,subject_version,policy_version,identity_id)
		values($1,$2,'refresh',$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		ids.New("tok"), auth.HashToken(refresh), clientID, userID, scope, family, refreshExp, now, resource, version, policy, identity)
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

// writeTokenExchangeError 把交换/刷新错误分层：资源不一致与无效凭据是 4xx，
// 数据源/依赖故障是 500 server_error，不得伪装成 invalid_grant 诱导重新授权。
func writeTokenExchangeError(w http.ResponseWriter, s *Server, err error, invalidGrantDesc string) {
	switch {
	case errors.Is(err, platform.Unavailable):
		writeOAuthError(w, 503, "temporarily_unavailable", "平台暂不可用")
	case errors.Is(err, errInvalidTarget):
		writeOAuthError(w, http.StatusBadRequest, codeInvalidTarget, "resource 与令牌绑定的资源不一致；实例 canonical origin 为 "+s.canonicalOrigin())
	case errors.Is(err, errInvalidGrant):
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", invalidGrantDesc)
	default:
		var reuse *refreshReuseError
		if errors.As(err, &reuse) {
			writeOAuthError(w, http.StatusBadRequest, "invalid_grant", invalidGrantDesc)
			return
		}
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "授权服务暂时不可用，请稍后重试")
	}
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

// absoluteScopeSet 把空格分隔的 scope 串转为集合。
func absoluteScopeSet(raw string) map[string]bool {
	set := map[string]bool{}
	for _, sc := range strings.Fields(raw) {
		set[sc] = true
	}
	return set
}

// intersectScopeList 按 requested 顺序保留同时出现在所有 allowed 集合中的 scope。
func intersectScopeList(requested []string, allowed ...map[string]bool) []string {
	out := make([]string, 0, len(requested))
	for _, sc := range requested {
		ok := true
		for _, set := range allowed {
			if !set[sc] {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, sc)
		}
	}
	return out
}

// sessionGrantedScopeSet 是 Web Cookie 会话可授予的 scope：由 auth 包统一给出
// 角色上限（admin 只在账号角色为 admin 时授予；角色不替代 OAuth grant）。
func sessionGrantedScopeSet(actor *auth.Actor) map[string]bool {
	return auth.RoleGrantableScopes(actor)
}

// intersectRequestedScopes 校验请求 scope 必须 ⊆ 客户端注册 scope，
// 并与浏览器会话可授予 scope 取交集；返回交集（保持请求顺序）与是否全部被注册允许。
func intersectRequestedScopes(requested []string, clientScope string, actor *auth.Actor) ([]string, bool) {
	clientSet := absoluteScopeSet(clientScope)
	for _, sc := range requested {
		if !clientSet[sc] {
			return nil, false
		}
	}
	granted := intersectScopeList(requested, clientSet, sessionGrantedScopeSet(actor))
	return granted, true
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
