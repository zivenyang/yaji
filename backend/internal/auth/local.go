package auth

import (
	"context"
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/platform"
)

const localIssuer = "urn:yaji:local"

var localName = regexp.MustCompile("^[a-z][a-z0-9-]{2,31}$")
var invalidLocal = errors.New("用户名或密码无效，或账号不可用")

func passwordHash(v, salt string) string {
	key, err := pbkdf2.Key(sha256.New, v, []byte(salt), 600000, 32)
	if err != nil {
		panic("password derivation failed")
	}
	return "pbkdf2-sha256$600000$" + salt + "$" + base64.RawStdEncoding.EncodeToString(key)
}
func auditIdentity(ctx context.Context, q db.Queryer, user, action, source string, system bool) error {
	op := ids.New("op")
	var actor any = user
	kind := "cookie"
	if system {
		actor = nil
		kind = "system"
	}
	if _, err := q.Exec(ctx, `insert into operations(id,action,actor_id,status,created_at,updated_at)
 values($1,$2,$3,'succeeded',now(),now())`, op, action, actor); err != nil {
		return err
	}
	_, err := q.Exec(ctx, `insert into audit(id,operation_id,actor_id,actor_type,action,target_type,target_id,result,meta,created_at)
 values($1,$2,$3,$4,$5,'user',$6,'success',jsonb_build_object('provider',$7::text),now())`, ids.New("aud"), op, actor, kind, action, user, source)
	return err
}

// ManageLocal never adds a password to an existing external or sample author.
func (s *Service) ManageLocal(ctx context.Context, action, name, password string) error {
	hash, err := s.newLocalHash(name, password)
	if err != nil {
		return err
	}
	return s.Store.InTransaction(ctx, func(ctx context.Context) error {
		var account localAccount
		return s.applyLocal(ctx, action, name, hash, &account)
	})
}

type localAccount struct {
	user, binding string
	version       int64
}

func (s *Service) newLocalHash(name, password string) (string, error) {
	if !s.Cfg.LocalLogin || !localName.MatchString(name) || utf8.RuneCountInString(password) < 12 || len(password) > 256 || !utf8.ValidString(password) || strings.ContainsAny(password, "\r\n\x00") || strings.TrimSpace(password) == "" {
		return "", errors.New("请启用本地登录，用户名为小写字母开头的 3–32 位小写字母、数字或连字符，密码至少 12 字符且最多 256 字节")
	}
	return passwordHash(password, ids.Token(24)), nil
}

// applyLocal runs in the caller's transaction after password derivation.
func (s *Service) applyLocal(ctx context.Context, action, name, hash string, account *localAccount) error {
	user := ids.New("usr")
	role := "member"
	switch action {
	case "local-bootstrap":
		if _, err := s.Store.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended('yaji-local-admin',0))`); err != nil {
			return err
		}
		var anyAdmin bool
		if err := s.Store.QueryRow(ctx, `select exists(select from users u join user_credentials c on c.user_id=u.id where u.role='admin')`).Scan(&anyAdmin); err != nil {
			return err
		}
		if anyAdmin {
			return errors.New("已有本地管理员，请使用 local-reset")
		}
		role = "admin"
	case "local-reset":
		var binding string
		err := s.Store.QueryRow(ctx, `update user_credentials c set password_hash=$2,version=version+1 from users u,user_identities i
 where c.user_id=u.id and u.username=$1 and i.user_id=u.id and i.source='local' and i.enabled and c.enabled returning u.id,i.id`, name, hash).Scan(&user, &binding)
		if err != nil {
			return errors.New("没有可重置的本地凭据")
		}
		if _, err = s.Store.Exec(ctx, `select revoke_identity($1)`, binding); err != nil {
			return err
		}
		return auditIdentity(ctx, s.Store, user, "auth.local-reset", "local", true)
	case "local-create":
	case "register":
		if !s.Cfg.Registration {
			return invalidLocal
		}
	default:
		return invalidLocal
	}
	if _, err := s.Store.Exec(ctx, `insert into users(id,username,display_name,issuer,subject,role,created_at,updated_at)
 values($1,$2,$2,'urn:yaji:local',gen_random_uuid(),$3,now(),now())`, user, name, role); err != nil {
		return errors.New("无法创建成员，请检查用户名是否可用")
	}
	account.user = user
	if err := s.Store.QueryRow(ctx, `insert into user_identities(user_id,source,issuer,subject) values($1,'local',$2,$1) returning id`, user, localIssuer).Scan(&account.binding); err != nil {
		return err
	}
	if err := s.Store.QueryRow(ctx, `insert into user_credentials(user_id,password_hash) values($1,$2) returning version`, user, hash).Scan(&account.version); err != nil {
		return err
	}
	return auditIdentity(ctx, s.Store, user, "auth."+action, "local", action != "register")
}

func (s *Service) Local(w http.ResponseWriter, r *http.Request) {
	protect(w)
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var input struct{ Username, Password, Continue string }
	register := r.URL.Path == "/api/auth/local/register"
	if !s.Cfg.LocalLogin || register && !s.Cfg.Registration || len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != s.Cfg.PublicOrigin || r.Header.Values("Authorization") != nil || r.URL.RawQuery != "" || media != "application/json" || platform.ClosedObject(r.Body, &input, "username", "password", "continue") != nil || !localName.MatchString(input.Username) || len(input.Password) > 256 || input.Password == "" {
		httpx.WriteError(w, r, httpx.Err(400, "invalid", "本地登录或注册请求无效"))
		return
	}
	ctx := r.Context()
	if old, err := s.lookupSession(ctx, cookie(r, CookieSession)); err != nil && !errors.Is(err, db.ErrNotFound) || old != nil && old.RevokedAt == nil && time.Now().Before(old.ExpiresAt) {
		httpx.WriteError(w, r, httpx.Err(409, "invalid_state", "请先退出当前账号"))
		return
	}
	var account localAccount
	var hash string
	var err error
	if register {
		hash, err = s.newLocalHash(input.Username, input.Password)
		if err != nil {
			httpx.WriteError(w, r, httpx.Err(400, "invalid", "注册失败，请检查用户名和密码要求"))
			return
		}
	} else {
		err = s.Store.QueryRow(ctx, `select u.id,i.id,c.password_hash,c.version from users u join user_identities i on i.user_id=u.id
 join user_credentials c on c.user_id=u.id where i.enabled and i.source='local' and c.enabled and u.status='active' and u.username=$1`, input.Username).Scan(&account.user, &account.binding, &hash, &account.version)
		parts := strings.Split(hash, "$")
		salt := "unavailable"
		if len(parts) == 4 {
			salt = parts[2]
		}
		candidate := passwordHash(input.Password, salt)
		if err != nil || subtle.ConstantTimeCompare([]byte(hash), []byte(candidate)) != 1 {
			httpx.WriteError(w, r, httpx.Err(401, "unauthorized", invalidLocal.Error()))
			return
		}
	}
	target := ""
	token, csrf := ids.Token(32), ids.Token(32)
	err = s.Store.InTransaction(ctx, func(ctx context.Context) error {
		if input.Continue != "" {
			var e error
			target, e = s.resumeTarget(ctx, r, input.Continue)
			if e != nil {
				return e
			}
		}
		if register {
			if err := s.applyLocal(ctx, "register", input.Username, hash, &account); err != nil {
				return invalidLocal
			}
		}
		tag, e := s.Store.Exec(ctx, `insert into sessions(id,user_id,identity_id,token_hash,csrf_token,created_at,expires_at,subject_version,policy_version)
 select $1,u.id,i.id,$4,$5,now(),$6,c.version,1 from users u join user_credentials c on c.user_id=u.id join user_identities i on i.user_id=u.id
 where u.id=$2 and i.id=$3 and i.enabled and c.enabled and c.version=$7 and u.status='active' for share`, ids.New("ses"), account.user, account.binding, HashToken(token), csrf, time.Now().Add(s.Cfg.SessionTTL), account.version)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return pgx.ErrNoRows
		}
		return auditIdentity(ctx, s.Store, account.user, "auth.login", "local", false)
	})
	if errors.Is(err, invalidLocal) {
		httpx.WriteError(w, r, httpx.Err(400, "invalid", "注册失败，请检查用户名和密码要求"))
		return
	}
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(409, "invalid_state", "登录请求已失效，请重新开始"))
		return
	}
	s.SetCookies(w, token, csrf)
	httpx.WriteJSON(w, 200, map[string]string{"redirect": target})
}
func (s *Service) resumeTarget(ctx context.Context, r *http.Request, state string) (string, error) {
	var target string
	err := s.Store.QueryRow(ctx, `delete from oidc_transactions where provider='consent' and state_hash=$1 and browser_hash=$2 and expires_at>now() returning target`, HashToken(state), HashToken(cookie(r, flowCookie))).Scan(&target)
	return target, err
}
