package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"yaji/internal/db"
	"yaji/internal/ids"
	"yaji/internal/model"
	"yaji/internal/platform"
)

const directPrefix = "yd1_"

func directBinding(a platform.DirectAssertion) platform.Binding {
	return platform.Binding{Issuer: a.Issuer, Sub: a.Sub, Mode: "direct", SID: a.SID, Version: a.Version, Policy: a.Policy, Application: "yaji"}
}
func (s *Service) ExchangeDirect(ctx context.Context, r *platform.Reader, client, user string) (*DelegatedToken, error) {
	start := time.Now()
	c, a, e := r.Verify(client, user)
	result := "denied"
	defer func() { s.directLog(start, "exchange", r.ID, a.Issuer, a.Sub, a.Resource, a.Generation, result) }()
	if e != nil {
		return nil, e
	}
	if e = s.consumeProofs(ctx, c, a.Proof); e != nil {
		return nil, e
	}
	end, e := r.Check(ctx, a, "exchange")
	if e != nil {
		return nil, e
	}
	if a.Expires > end {
		return nil, platform.Denied
	}
	b := directBinding(a)
	out := &DelegatedToken{Access: directPrefix + ids.Token(32), TokenType: "Bearer", Scope: a.Scope, Resource: r.Resource}
	var expires time.Time
	e = s.Store.InTransaction(ctx, func(ctx context.Context) error {
		member, id, e := s.external(ctx, r.Provider, b)
		if e != nil {
			return e
		}
		out.MemberID = member
		if e = directAllowed(ctx, s.Store, b, r.ID, r.Resource, a.Generation, true); e != nil {
			return e
		}
		var epoch int64
		err := s.Store.QueryRow(ctx, `select epoch from trusted_clients where client_id=$1 and fingerprint=$2 and enabled and issuer=$3 and resource=$4 and valid_after<=clock_timestamp() for share`, r.ID, r.Fingerprint, a.Issuer, a.Resource).Scan(&epoch)
		if errors.Is(err, pgx.ErrNoRows) {
			return platform.Denied
		}
		if err != nil {
			return err
		}
		if time.Now().Unix() >= min(c.Expires, a.Expires) {
			return platform.Denied
		}
		err = s.Store.QueryRow(ctx, `insert into delegation_tokens(id,token_hash,user_id,identity_id,login_sid,subject_version,policy_version,
    client_id,resource,purpose,scope,assertion_jti,generation,epoch,created_at,expires_at)
  select $1,$2,$3,$4,$5,$6,$7,$8,$9,'read','yaji:read',$10,$11,$12,statement_timestamp(),
    least(statement_timestamp()+interval '300 seconds',to_timestamp($13),$14::timestamptz)
  where clock_timestamp()<to_timestamp($15) returning expires_at`, ids.New("del"), HashToken(out.Access), member, id, a.SID, a.Version, a.Policy, r.ID, r.Resource, a.JTI, a.Generation, epoch, end, time.Now().Add(300*time.Second), min(c.Expires, a.Expires)).Scan(&expires)
		if errors.Is(err, pgx.ErrNoRows) {
			return platform.Denied
		}
		return err
	})
	if e != nil {
		return nil, e
	}
	out.ExpiresIn = int64(time.Until(expires) / time.Second)
	if out.ExpiresIn <= 0 {
		return nil, platform.Denied
	}
	result = "issued"
	return out, nil
}

const directLive = ` from delegation_tokens t join user_identities i on t.identity_id=i.id and i.source='direct' and i.enabled
 join users u on u.id=i.user_id and u.status='active'
 join trusted_clients c on c.client_id=t.client_id and c.epoch=t.epoch and c.enabled and c.issuer=i.issuer and c.resource=t.resource
 where t.revoked_at is null and t.expires_at>clock_timestamp() and t.purpose='read' and t.scope='yaji:read'`

func (s *Service) lookupDirect(ctx context.Context, raw string) (*Actor, error) {
	start := time.Now()
	var a platform.DirectAssertion
	var actor Actor
	var fp string
	var exp time.Time
	e := s.Store.QueryRow(ctx, `select t.id,u.id,i.issuer,i.subject,t.login_sid,t.subject_version,t.policy_version,t.generation,t.client_id,t.resource,t.purpose,t.scope,t.assertion_jti,c.fingerprint,t.expires_at`+directLive+` and t.token_hash=$1`, HashToken(raw)).Scan(&actor.delegationID, &actor.User.ID, &a.Issuer, &a.Sub, &a.SID, &a.Version, &a.Policy, &a.Generation, &a.ClientID, &a.Resource, &a.Purpose, &a.Scope, &a.JTI, &fp, &exp)
	if e != nil {
		return nil, e
	}
	result := "denied"
	defer func() { s.directLog(start, "use", a.ClientID, a.Issuer, a.Sub, a.Resource, a.Generation, result) }()
	r := s.Cfg.Trusted(a.ClientID)
	if r == nil || fp != r.Fingerprint || r.Provider.Issuer != a.Issuer || a.Resource != s.MCPResource() {
		return nil, platform.Denied
	}
	end, e := r.Check(ctx, a, "use")
	if e != nil {
		if errors.Is(e, platform.Denied) {
			_, _ = s.Store.Exec(ctx, `update delegation_tokens set revoked_at=now() where id=$1`, actor.delegationID)
		}
		return nil, e
	}
	if end < exp.Unix() {
		if _, e = s.Store.Exec(ctx, `update delegation_tokens set expires_at=least(expires_at,to_timestamp($2)) where id=$1`, actor.delegationID, end); e != nil {
			return nil, e
		}
	}
	actor.AuthType = AuthBearer
	actor.Binding = directBinding(a)
	actor.ClientID = r.ID
	actor.Resource = r.Resource
	actor.generation = a.Generation
	actor.Scopes = map[string]bool{ScopeRead: true}
	u, e := s.directMember(ctx, &actor)
	if e != nil {
		return nil, e
	}
	result = "authorized"
	actor.User = *u
	return &actor, nil
}
func (s *Service) directMember(ctx context.Context, a *Actor) (*model.User, error) {
	r := s.Cfg.Trusted(a.ClientID)
	if r == nil || r.Provider.Issuer != a.Binding.Issuer || !slices.Contains(r.Subjects, a.Binding.Sub) {
		return nil, platform.Denied
	}
	if e := directAllowed(ctx, s.Store, a.Binding, r.ID, r.Resource, a.generation, false); e != nil {
		return nil, e
	}
	return db.One[model.User](ctx, s.Store, "select u.*"+directLive+` and t.id=$1 and u.id=$2 and c.fingerprint=$3 and c.client_id=$4 and t.login_sid=$5 and i.subject=$6 and t.generation=$7`, a.delegationID, a.ID(), r.Fingerprint, a.ClientID, a.Binding.SID, a.Binding.Sub, a.generation)
}

func (s *Service) directLog(start time.Time, stage, client, issuer, sub, resource string, generation int64, result string) {
	digest := func(domain, value string) string {
		mac := hmac.New(sha256.New, []byte(s.Cfg.SessionSecret))
		mac.Write([]byte("direct-audit\x00" + domain + "\x00" + value))
		return hex.EncodeToString(mac.Sum(nil)[:16])
	}
	slog.Info("direct authorization", "stage", stage, "result", result, "client", digest("client", client), "identity", digest("subject", issuer+"\x00"+sub), "resource", digest("resource", resource), "generation", generation, "ms", time.Since(start).Milliseconds())
}
