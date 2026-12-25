package oauth

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"strings"
	"time"

	"yaji/internal/auth"
	"yaji/internal/httpx"
	"yaji/internal/platform"
)

const (
	jwtGrant  = "urn:ietf:params:oauth:grant-type:jwt-bearer"
	jwtClient = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"
)

func (s *Server) delegationFormError(r *http.Request) string {
	f := r.PostForm
	media, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || len(r.Header.Values("Content-Type")) != 1 || media != "application/x-www-form-urlencoded" ||
		len(params) > 0 && (len(params) != 1 || !strings.EqualFold(params["charset"], "utf-8")) ||
		r.URL.RequestURI() != "/oauth/token" || r.Header.Values("Origin") != nil || r.Header.Values("Authorization") != nil || r.Header.Values("Cookie") != nil {
		return "invalid_request"
	}
	if "https://"+r.Host != s.Cfg.PublicOrigin {
		return codeInvalidTarget
	}
	writer := s.Cfg.Writers[f.Get("client_id")]
	if writer != nil && f.Get("scope") == auth.ScopeRead && (writer.Direct() || platform.WriteProfileHint(f.Get("assertion"))) {
		return "invalid_scope"
	}
	write := writer != nil && (f.Get("scope") == auth.ScopePublish || f.Get("scope") == auth.ScopeFeedback)
	if !(write || s.Cfg.Platform.DelegationEnabled() && f.Get("client_id") == platform.GatewayID || s.Cfg.Trusted(f.Get("client_id")) != nil) || f.Get("grant_type") != jwtGrant || f.Get("client_assertion_type") != jwtClient || f.Get("client_assertion") == "" {
		return "invalid_client"
	}
	if f.Get("resource") != s.Auth.MCPResource() {
		return codeInvalidTarget
	}
	if !write && f.Get("scope") != "yaji:read" {
		return "invalid_scope"
	}
	if f.Get("assertion") == "" {
		return "invalid_grant"
	}
	if len(f) != 7 {
		return "invalid_request"
	}
	for _, values := range f {
		if len(values) != 1 {
			return "invalid_request"
		}
	}
	return ""
}

func (s *Server) tokenDelegation(w http.ResponseWriter, r *http.Request) {
	if code := s.delegationFormError(r); code != "" {
		writeOAuthError(w, 400, code, "委托请求无效")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var token *auth.DelegatedToken
	var err error
	client, user := r.PostForm.Get("client_assertion"), r.PostForm.Get("assertion")
	if writer := s.Cfg.Writers[r.PostForm.Get("client_id")]; writer != nil && r.PostForm.Get("scope") != auth.ScopeRead {
		if r.Header.Values("Content-Encoding") != nil || s.ReviewCheck == nil {
			writeOAuthError(w, 400, "invalid_request", "写委托请求无效")
			return
		}
		token, err = s.Auth.ExchangeWrite(ctx, writer, client, user, r.PostForm.Get("scope"), s.ReviewCheck)
	} else if reader := s.Cfg.Trusted(r.PostForm.Get("client_id")); reader != nil {
		token, err = s.Auth.ExchangeDirect(ctx, reader, client, user)
	} else {
		token, err = s.Auth.ExchangeDelegation(ctx, client, user)
	}
	switch {
	case err == nil:
		httpx.WriteJSON(w, 200, token)
	case errors.Is(err, platform.InvalidWriteScope):
		writeOAuthError(w, 400, "invalid_scope", "受控写入范围无效")
	case errors.Is(err, platform.InvalidClient):
		writeOAuthError(w, 400, "invalid_client", "委托客户端证明无效")
	case errors.Is(err, platform.Denied):
		writeOAuthError(w, 400, "invalid_grant", "委托无效或已失效")
	default:
		writeOAuthError(w, 503, "temporarily_unavailable", "暂时无法核实委托")
	}
}

func (s *Server) m5Client(id string) bool {
	for _, st := range s.Cfg.M5 {
		if st.Clients[id] != nil {
			return true
		}
	}
	return false
}
func (s *Server) tokenM5(w http.ResponseWriter, r *http.Request, size int, start time.Time) {
	fail := func(status int, code string) { platform.M5JSON(w, status, platform.Doc{"error": code}) }
	f := r.PostForm
	if r.Method != "POST" || r.URL.RequestURI() != "/oauth/token" || size > 16384 || !platform.M5Headers(r.Header, "application/x-www-form-urlencoded") || r.Header.Values("Authorization") != nil || len(f) != 7 {
		fail(400, "invalid_request")
		return
	}
	for _, k := range []string{"grant_type", "client_id", "resource", "scope", "assertion", "client_assertion_type", "client_assertion"} {
		if len(f[k]) != 1 || f.Get(k) == "" {
			fail(400, "invalid_request")
			return
		}
	}
	if f.Get("grant_type") != jwtGrant || f.Get("client_assertion_type") != jwtClient {
		fail(400, "invalid_request")
		return
	}
	if "https://"+r.Host != s.Cfg.PublicOrigin || f.Get("resource") != s.Auth.MCPResource() {
		fail(400, "invalid_target")
		return
	}
	if f.Get("scope") != auth.ScopeRead {
		fail(400, "invalid_scope")
		return
	}
	ctx, cancel := context.WithDeadline(r.Context(), start.Add(5*time.Second))
	defer cancel()
	token, e := s.Auth.ExchangeM5(ctx, f.Get("client_id"), f.Get("client_assertion"), f.Get("assertion"))
	switch {
	case e == nil:
		platform.M5JSON(w, 200, token)
	case errors.Is(e, platform.InvalidClient):
		fail(400, "invalid_client")
	case errors.Is(e, platform.Denied):
		fail(400, "invalid_grant")
	default:
		fail(503, "temporarily_unavailable")
	}
}
