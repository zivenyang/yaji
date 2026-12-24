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
	return db.One[model.User](ctx, store, `select u.* from users u join user_identities i on i.user_id=u.id
 where i.source='oiam' and i.enabled and i.issuer=$1 and i.subject=$2 and i.id=u.id and u.issuer=i.issuer and u.subject::text=i.subject for update`, iss, sub)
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
	if err != nil || len(query["provider"]) > 1 || query.Has("continue") && query.Has("return_to") {
		loginError(w, expired)
		return
	}
	if state := query.Get("continue"); state != "" {
		target, err = s.resumeTarget(r.Context(), r, state)
		if err != nil || len(query["continue"]) != 1 {
			loginError(w, expired)
			return
		}
	} else if err != nil || !validTarget(target) || len(query["return_to"]) > 1 {
		http.Error(w, "无效的返回路径", 400)
		return
	}
	s.begin(w, r, target)
}

// Only the validated OAuth endpoint may create a continuation to /oauth.
func (s *Service) ResumeConsent(w http.ResponseWriter, r *http.Request) {
	target := "/oauth/authorize?" + r.URL.RawQuery
	if !s.Cfg.LocalLogin && s.Cfg.Platform != nil && s.Cfg.WebProviderCount() == 1 {
		s.begin(w, r, target)
		return
	}
	protect(w)
	state, browser := ids.Token(32), ids.Token(32)
	_, err := s.Store.Exec(r.Context(), `insert into oidc_transactions(state_hash,browser_hash,nonce,verifier,target,expires_at,provider,issuer)
 values($1,$2,'','',$3,now()+interval '10 minutes','consent','')`, HashToken(state), HashToken(browser), target)
	if err != nil {
		loginError(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: flowCookie, Value: browser, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 600})
	http.Redirect(w, r, "/?login_continue="+state, 303)
}
func (s *Service) begin(w http.ResponseWriter, r *http.Request, target string) {
	protect(w)
	name := r.URL.Query().Get("provider")
	if name == "" && s.Cfg.Platform != nil {
		name = "oiam"
	}
	p := s.Cfg.Providers[name]
	if p != nil && !p.WebEnabled() || p == nil && (name != "oiam" || s.Cfg.Platform == nil) {
		loginError(w, platform.Unavailable)
		return
	}
	state, nonce, verifier, browser := ids.Token(32), ids.Token(32), ids.Token(48), ids.Token(32)
	var location, issuer string
	var e error
	if p != nil {
		issuer = p.Issuer
		location, e = p.Authorize(r.Context(), state, nonce, verifier)
	} else {
		issuer = s.Cfg.Platform.Issuer
		location, e = s.Cfg.Platform.Authorize(r.Context(), state, nonce, verifier)
	}
	if e != nil {
		loginError(w, e)
		return
	}
	_, e = s.Store.Exec(r.Context(), `insert into oidc_transactions(state_hash,browser_hash,nonce,verifier,target,expires_at,provider,issuer) values($1,$2,$3,$4,$5,now()+interval '10 minutes',$6,$7)`, HashToken(state), HashToken(browser), nonce, verifier, target, name, issuer)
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

func (s *Service) consume(r *http.Request, state string, sw bool) (string, string, string, []byte, string, string, error) {
	var nonce, verifier, target, name, issuer string
	var raw []byte
	e := s.Store.QueryRow(r.Context(), `delete from oidc_transactions where provider<>'consent' and state_hash=$1 and browser_hash=$2 and expires_at>now() and (pending is not null)=$3 returning nonce,verifier,target,pending,provider,issuer`, HashToken(state), HashToken(cookie(r, flowCookie)), sw).Scan(&nonce, &verifier, &target, &raw, &name, &issuer)
	return nonce, verifier, target, raw, name, issuer, e
}
func (s *Service) Callback(w http.ResponseWriter, r *http.Request) {
	protect(w)
	q, e := url.ParseQuery(r.URL.RawQuery)
	if e != nil || len(q["state"]) != 1 {
		loginError(w, platform.Denied)
		return
	}
	nonce, verifier, target, _, name, issuer, e := s.consume(r, q.Get("state"), false)
	p := s.Cfg.Providers[name]
	if e != nil || p == nil && (name != "oiam" || s.Cfg.Platform == nil || issuer != s.Cfg.Platform.Issuer) || p != nil && (!p.WebEnabled() || p.Issuer != issuer) ||
		len(q["iss"]) > 1 || q.Has("iss") && q.Get("iss") != issuer || !q.Has("iss") && s.Cfg.WebProviderCount() > 1 {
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
	var st platform.Status
	if p != nil {
		st, e = p.Exchange(r.Context(), q.Get("code"), nonce, verifier)
	} else {
		var binding platform.Binding
		binding, e = s.Cfg.Platform.Exchange(r.Context(), q.Get("code"), nonce, verifier)
		if e == nil {
			st, e = s.Cfg.Platform.Check(r.Context(), binding)
		}
	}
	b := st.Binding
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
		if old != nil && old.RevokedAt == nil && old.ExpiresAt.After(time.Now()) {
			// Only verified, existing bindings can suppress the switch prompt.
			// Provisioning waits until after confirmation.
			source := "oiam"
			if p != nil {
				source = p.Source()
			}
			var sameMember bool
			e = s.Store.QueryRow(r.Context(), `select exists(select from user_identities i join users u on i.user_id=u.id
 where i.issuer=$1 and i.subject=$2 and i.source=$3 and i.user_id=$4 and i.enabled and u.status='active')`,
				b.Issuer, b.Sub, source, old.UserID).Scan(&sameMember)
			if e != nil {
				loginError(w, e)
				return
			}
			if sameMember {
				s.finish(w, r, st, target)
				return
			}
			state := ids.Token(32)
			raw, _ := json.Marshal(pending{b, HashToken(previous), st.Expires})
			_, e = s.Store.Exec(r.Context(), `insert into oidc_transactions values($1,$2,'','',$3,$4,now()+interval '2 minutes',$5,$6)`, HashToken(state), HashToken(cookie(r, flowCookie)), target, raw, name, issuer)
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
	_, _, target, raw, name, issuer, e := s.consume(r, r.PostForm.Get("state"), true)
	var p pending
	old, lookupErr := s.lookupSession(r.Context(), cookie(r, CookieSession))
	if e != nil || lookupErr != nil || old == nil || old.RevokedAt != nil || !old.ExpiresAt.After(time.Now()) || old.UStatus != "active" || json.Unmarshal(raw, &p) != nil || p.Previous != HashToken(cookie(r, CookieSession)) || p.Until <= time.Now().Unix() {
		loginError(w, platform.Denied)
		return
	}
	if r.PostForm.Get("decision") != "confirm" {
		http.Redirect(w, r, "/", 303)
		return
	}
	st := platform.Status{Binding: p.Binding, Expires: p.Until}
	if issuer != p.Binding.Issuer {
		loginError(w, expired)
		return
	}
	if provider := s.Cfg.Providers[name]; provider != nil && issuer == provider.Issuer && p.Binding.Mode == provider.Source() {
		if provider.Direct != nil {
			st.Expires, e = provider.CheckWeb(r.Context(), p.Binding)
		}
	} else if name == "oiam" && s.Cfg.Platform != nil {
		st, e = s.Cfg.Platform.Check(r.Context(), p.Binding)
	} else {
		e = expired
	}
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
	var err error
	if st.Mode == "oidc" || st.Mode == "direct" {
		err = s.finishExternal(r.Context(), s.Cfg.Provider(st.Issuer), st, cookie(r, CookieSession), token, csrf)
	} else {
		err = s.Store.InTransaction(r.Context(), func(ctx context.Context) error {
			u, e := s.provision(ctx, st.Binding)
			if e != nil {
				return e
			}
			if _, e = s.Store.Exec(ctx, `update sessions set revoked_at=now() where token_hash=$1 and revoked_at is null`, HashToken(cookie(r, CookieSession))); e != nil {
				return e
			}
			tag, e := s.Store.Exec(ctx, `insert into sessions(id,user_id,token_hash,csrf_token,created_at,expires_at,platform_sid,subject_version,policy_version,identity_id)
 select $1,$2,$3,$4,now(),least($5::timestamptz,to_timestamp($6)), $7,$8,$9,$2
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
	}
	if err != nil {
		loginError(w, err)
		return
	}
	s.SetCookies(w, token, csrf)
	w.Header().Set("Location", target)
	w.WriteHeader(303)
}
