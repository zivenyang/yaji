package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/model"
	"yaji/internal/platform"
)

func ValidMember(iss, sub string) bool { return platform.Origin(iss) && platform.Subject(sub) }

// Member must be called in the provisioning transaction.
func Member(ctx context.Context, store *db.Store, iss, sub string) (*model.User, error) {
	if !ValidMember(iss, sub) {
		return nil, platform.Denied
	}
	name := "u" + ids.HexToken(10)
	_, err := store.Exec(ctx, `insert into users(id,username,display_name,issuer,subject,role,status,created_at,updated_at)
 values($1,$2,$3,$4,$5,'member','active',now(),now()) on conflict(issuer,subject) do nothing`, ids.New("usr"), name, "雅集成员 "+name[1:7], iss, sub)
	if err != nil {
		return nil, err
	}
	return db.One[model.User](ctx, store, `select * from users where issuer=$1 and subject=$2 for update`, iss, sub)
}

func validTarget(v string) bool {
	if len(v) > 4096 || !strings.HasPrefix(v, "/") || strings.HasPrefix(v, "//") || strings.Contains(v, "\\") || strings.IndexFunc(v, unicode.IsControl) >= 0 {
		return false
	}
	u, e := url.Parse(v)
	if e != nil || u.Host != "" || u.IsAbs() || strings.ContainsAny(u.Path, "\\%") || strings.IndexFunc(u.Path, unicode.IsControl) >= 0 || strings.Contains(u.Path, "//") {
		return false
	}
	for _, part := range strings.Split(u.Path, "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	switch strings.Split(u.Path, "/")[1] {
	case "api", "oauth", "internal", "mcp", ".well-known":
		return false
	}
	return true
}

const flowCookie = "__Host-yaji_flow"

func cookie(r *http.Request, key string) string {
	v, e := r.Cookie(key)
	if e != nil {
		return ""
	}
	return v.Value
}
func protect(w http.ResponseWriter) {
	httpx.SetCache(w, "private, no-store", "")
	w.Header().Set("Referrer-Policy", "no-referrer")
}

var expired = errors.New("登录事务已失效")

func loginError(w http.ResponseWriter, e error) {
	code, msg := 503, "平台暂时不可用，请稍后重新登录。"
	if errors.Is(e, platform.Denied) {
		code, msg = 403, "平台登录已过期、账号已停用或无雅集访问权限。请重新登录或联系管理员。"
	} else if errors.Is(e, expired) {
		code, msg = 403, "登录已过期或已取消，请从原页面重新登录。"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	fmt.Fprintf(w, `<!doctype html><meta charset=utf-8><title>雅集 · 平台登录</title><main><p>%s</p><a href="/">返回雅集</a></main>`, msg)
}
func (s *Service) Start(w http.ResponseWriter, r *http.Request) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	target := query.Get("return_to")
	if target == "" {
		target = "/"
	}
	if err != nil || !validTarget(target) || len(query["return_to"]) > 1 {
		http.Error(w, "无效的返回路径", 400)
		return
	}
	s.begin(w, r, target)
}

// Only the validated OAuth endpoint may create a continuation to /oauth.
func (s *Service) ResumeConsent(w http.ResponseWriter, r *http.Request) {
	s.begin(w, r, "/oauth/authorize?"+r.URL.RawQuery)
}
func (s *Service) begin(w http.ResponseWriter, r *http.Request, target string) {
	protect(w)
	if s.Cfg.Platform == nil {
		loginError(w, platform.Unavailable)
		return
	}
	state, nonce, verifier, browser := ids.Token(32), ids.Token(32), ids.Token(48), ids.Token(32)
	location, e := s.Cfg.Platform.Authorize(r.Context(), state, nonce, verifier)
	if e != nil {
		loginError(w, e)
		return
	}
	_, e = s.Store.Exec(r.Context(), `insert into oidc_transactions(state_hash,browser_hash,nonce,verifier,target,expires_at) values($1,$2,$3,$4,$5,now()+interval '10 minutes')`, HashToken(state), HashToken(browser), nonce, verifier, target)
	if e != nil {
		loginError(w, e)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: flowCookie, Value: browser, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 600})
	http.Redirect(w, r, location, 302)
}

type pending struct {
	Binding  platform.Binding
	Previous string
	Until    int64
}

func (s *Service) consume(r *http.Request, state string, sw bool) (string, string, string, []byte, error) {
	var nonce, verifier, target string
	var raw []byte
	e := s.Store.QueryRow(r.Context(), `delete from oidc_transactions where state_hash=$1 and browser_hash=$2 and expires_at>now() and (pending is not null)=$3 returning nonce,verifier,target,pending`, HashToken(state), HashToken(cookie(r, flowCookie)), sw).Scan(&nonce, &verifier, &target, &raw)
	return nonce, verifier, target, raw, e
}
func (s *Service) Callback(w http.ResponseWriter, r *http.Request) {
	protect(w)
	q, e := url.ParseQuery(r.URL.RawQuery)
	if e != nil || len(q["state"]) != 1 || s.Cfg.Platform == nil {
		loginError(w, platform.Denied)
		return
	}
	nonce, verifier, target, _, e := s.consume(r, q.Get("state"), false)
	if e != nil || len(q["iss"]) > 1 || q.Has("iss") && q.Get("iss") != s.Cfg.Platform.Issuer {
		loginError(w, expired)
		return
	}
	if q.Has("error") {
		switch q.Get("error") {
		case "temporarily_unavailable", "server_error":
			loginError(w, platform.Unavailable)
		case "login_required", "interaction_required":
			loginError(w, expired)
		default:
			loginError(w, platform.Denied)
		}
		return
	}
	if len(q["code"]) != 1 || q.Get("code") == "" {
		loginError(w, platform.Denied)
		return
	}
	b, e := s.Cfg.Platform.Exchange(r.Context(), q.Get("code"), nonce, verifier)
	if e != nil {
		loginError(w, e)
		return
	}
	st, e := s.Cfg.Platform.Check(r.Context(), b)
	if e != nil {
		loginError(w, e)
		return
	}
	previous := cookie(r, CookieSession)
	if previous != "" {
		old, e := s.lookupSession(r.Context(), previous)
		if e != nil && !errors.Is(e, db.ErrNotFound) {
			loginError(w, e)
			return
		}
		if old != nil && old.RevokedAt == nil && old.ExpiresAt.After(time.Now()) && (old.Issuer != b.Issuer || old.Sub != b.Sub) {
			state := ids.Token(32)
			raw, _ := json.Marshal(pending{b, HashToken(previous), st.Expires})
			_, e = s.Store.Exec(r.Context(), `insert into oidc_transactions values($1,$2,'','',$3,$4,now()+interval '2 minutes')`, HashToken(state), HashToken(cookie(r, flowCookie)), target, raw)
			if e != nil {
				loginError(w, e)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Referrer-Policy", "origin")
			fmt.Fprintf(w, `<!doctype html><meta charset=utf-8><meta name=viewport content="width=device-width, initial-scale=1"><title>雅集 · 切换账号</title><main style="max-width:28rem;margin:12vh auto;padding:24px;font:16px/1.7 system-ui;color:#34342f"><h2>切换雅集账号？</h2><p>当前平台账号与雅集账号不同。继续将退出本页使用的雅集账号。取消会保留原账号并停止跳转。</p><form method=post action="/api/auth/oidc/switch"><input type=hidden name=state value="%s"><button name=decision value=cancel>取消</button> <button name=decision value=confirm>切换账号</button></form></main>`, state)
			return
		}
	}
	s.finish(w, r, st, target)
}
func (s *Service) Switch(w http.ResponseWriter, r *http.Request) {
	protect(w)
	if r.Header.Get("Origin") != s.Cfg.PublicOrigin || r.ParseForm() != nil {
		loginError(w, platform.Denied)
		return
	}
	_, _, target, raw, e := s.consume(r, r.PostForm.Get("state"), true)
	var p pending
	if e != nil || json.Unmarshal(raw, &p) != nil || p.Previous != HashToken(cookie(r, CookieSession)) || p.Until <= time.Now().Unix() {
		loginError(w, platform.Denied)
		return
	}
	if r.PostForm.Get("decision") != "confirm" {
		http.Redirect(w, r, "/", 303)
		return
	}
	st, e := s.Cfg.Platform.Check(r.Context(), p.Binding)
	if e != nil {
		loginError(w, e)
		return
	}
	st.Expires = min(st.Expires, p.Until)
	s.finish(w, r, st, target)
}

// provision is shared by Web and MCP. Call inside the issuance transaction.
// The same lock serializes first use, subject updates and session tombstones.
func (s *Service) provision(ctx context.Context, st platform.Binding) (*model.User, error) {
	if e := s.lock(ctx, st.Issuer, st.Sub); e != nil {
		return nil, e
	}
	tag, e := s.Store.Exec(ctx, `insert into platform_subjects values($1,$2,$3,'active',false) on conflict(issuer,subject) do update set version=excluded.version,status='active'
 where not platform_subjects.reconcile and platform_subjects.status<>'deleted' and (platform_subjects.version<excluded.version or platform_subjects.version=excluded.version and platform_subjects.status='active')`, st.Issuer, st.Sub, st.Version)
	if e != nil {
		return nil, e
	}
	if tag.RowsAffected() != 1 {
		return nil, platform.Denied
	}
	if e = s.revoke(ctx, st.Issuer, st.Sub, "", st.Version); e != nil {
		return nil, e
	}
	u, e := Member(ctx, s.Store, st.Issuer, st.Sub)
	if e != nil {
		return nil, e
	}
	if u.Status != "active" {
		return nil, platform.Denied
	}
	return u, nil
}

func (s *Service) finish(w http.ResponseWriter, r *http.Request, st platform.Status, target string) {
	token, csrf := ids.Token(32), ids.Token(32)
	err := s.Store.InTransaction(r.Context(), func(ctx context.Context) error {
		u, e := s.provision(ctx, st.Binding)
		if e != nil {
			return e
		}
		if _, e = s.Store.Exec(ctx, `update sessions set revoked_at=now() where token_hash=$1 and revoked_at is null`, HashToken(cookie(r, CookieSession))); e != nil {
			return e
		}
		tag, e := s.Store.Exec(ctx, `insert into sessions(id,user_id,token_hash,csrf_token,created_at,expires_at,platform_sid,subject_version,policy_version)
 select $1,$2,$3,$4,now(),least($5::timestamptz,to_timestamp($6)), $7,$8,$9
 where to_timestamp($6)>clock_timestamp() and not exists(select from revoked_platform_sessions where issuer=$10 and subject=$11 and platform_sid=$7)`,
			ids.New("ses"), u.ID, HashToken(token), csrf, time.Now().Add(s.Cfg.SessionTTL), st.Expires, st.SID, st.Version, st.Policy, st.Issuer, st.Sub)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return platform.Denied
		}
		op := ids.New("op")
		if _, e = s.Store.Exec(ctx, `insert into operations(id,action,actor_id,status,created_at,updated_at) values($1,'auth.login',$2,'succeeded',now(),now())`, op, u.ID); e != nil {
			return e
		}
		_, e = s.Store.Exec(ctx, `insert into audit(id,operation_id,actor_id,actor_type,action,target_type,target_id,result,meta,created_at) values($1,$2,$3,'cookie','auth.login','user',$3,'success','{"provider":"oiam"}',now())`, ids.New("aud"), op, u.ID)
		return e
	})
	if err != nil {
		loginError(w, err)
		return
	}
	s.SetCookies(w, token, csrf)
	w.Header().Set("Location", target)
	w.WriteHeader(303)
}
