package auth

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"yaji/internal/db"
	"yaji/internal/ids"
	"yaji/internal/model"
	"yaji/internal/platform"
)

const WritePrefix = "yw4_"

type ReviewCheck func(context.Context, *WriteGrant) error
type WriteGrant struct {
	Writer              *platform.Writer
	Claims, Constraints platform.Doc
	Identity, TokenHash string
	Actor               *Actor
	Epoch               int64
}

func (g *WriteGrant) Op() string { return platform.String(g.Constraints, "operation") }
func (g *WriteGrant) BindingHash() string {
	return platform.Hash(platform.Only(g.Claims, "iss sub profile platform_sid login_sid subject_version policy_version generation family_generation issuer_epoch delegation_generation write_generation write_epoch decision_expires_at interaction_hash client_id resource purpose scope"))
}

// Single-instance startup fences older processes and proofs. This deliberately
// runs only from yajid, never from a management command.
func (s *Service) StartWriters(ctx context.Context) error {
	return s.Store.InTransaction(ctx, func(ctx context.Context) error {
		if _, e := s.Store.Exec(ctx, `update write_registrations set epoch=epoch+1,enabled=false,checked_at=null,valid_after=clock_timestamp()+interval '302 seconds'`); e != nil {
			return e
		}
		if _, e := s.Store.Exec(ctx, `update write_tokens set revoked_at=now() where revoked_at is null`); e != nil {
			return e
		}
		for _, w := range s.Cfg.Writers {
			var conflict bool
			if e := s.Store.QueryRow(ctx, `select exists(select from oauth_clients where id=$1 union all select from trusted_clients where client_id=$1 and client_id<>'ai-cloud-yaji')`, w.ClientID).Scan(&conflict); e != nil || conflict {
				return errors.New("写客户端与既有登记冲突")
			}
			if _, e := s.Store.Exec(ctx, `insert into write_registrations(route,profile,issuer,client_id,resource) values($1,$2,$3,$4,$5) on conflict(route) do update set enabled=true`, w.Route, w.Profile, w.Issuer, w.ClientID, w.Resource); e != nil {
				return e
			}
		}
		return nil
	})
}
func (s *Service) WriteMember(ctx context.Context, g *WriteGrant, lock, provision bool) error {
	w, d := g.Writer, g.Claims
	sub := platform.String(d, "sub")
	if !w.Allows(sub) || !w.Supports(g.Op()) || w.Resource != s.MCPResource() || platform.Int(d, "decision_expires_at") <= time.Now().Unix() {
		return platform.Denied
	}
	query := `select epoch,not blocked and (profile<>'yaji-direct-reviewed-write-v1' or received=head and coalesce(checked_at>clock_timestamp()-interval '125 seconds',false)) from write_registrations where route=$1 and enabled and valid_after<=clock_timestamp()`
	if lock {
		query += " for share"
	}
	var epoch int64
	var ready bool
	if e := s.Store.QueryRow(ctx, query, w.Route).Scan(&epoch, &ready); e != nil {
		return e
	}
	if !ready {
		return platform.Unavailable
	}
	if g.Epoch != 0 && epoch != g.Epoch {
		return platform.Denied
	}
	g.Epoch = epoch
	b := platform.Binding{Issuer: w.Issuer, Sub: sub, Version: platform.Int(d, "subject_version"), Policy: platform.Int(d, "policy_version"), Application: "yaji", Mode: "delegation", SID: platform.String(d, "platform_sid")}
	if lock {
		if e := s.lock(ctx, b.Issuer, sub); e != nil {
			return e
		}
	}
	source := "oiam"
	var ok bool
	if w.Direct() {
		source = "direct"
		b.SID = platform.String(d, "login_sid")
		b.Mode = "direct"
		e := s.Store.QueryRow(ctx, `select not exists(select from write_floors where route=$1 and
 ((dimension='issuer.restarted' and value>$2) or subject=$3 and
 ((dimension='login.revoked' and reference=$4) or (dimension='subject.changed' and value>$5)
 or (dimension='policy.changed' and value>$6) or (dimension='delegation.changed' and value>$7)
 or (dimension='family.changed' and reference=$8 and value>$9))))`, w.Route, platform.Int(d, "issuer_epoch"), sub, b.SID, b.Version, b.Policy, platform.Int(d, "generation"), platform.Operations[g.Op()].Family, platform.Int(d, "family_generation")).Scan(&ok)
		if e != nil {
			return e
		}
	} else {
		e := s.Store.QueryRow(ctx, `select not exists(select from revoked_platform_sessions where issuer=$1 and subject=$2 and platform_sid=$3) and not exists(select from platform_subjects where issuer=$1 and subject=$2 and (reconcile or status='deleted' or version>$4 or (version=$4 and status<>'active')))`, w.Issuer, sub, b.SID, b.Version).Scan(&ok)
		if e != nil {
			return e
		}
	}
	if !ok {
		return platform.Denied
	}
	var identity, member, mode string
	var active bool
	query = `select i.id,i.user_id,i.source,i.enabled and u.status='active' from user_identities i join users u on u.id=i.user_id where i.issuer=$1 and i.subject=$2 and i.retired_at is null`
	if lock {
		query += " for update"
	}
	err := s.Store.QueryRow(ctx, query, w.Issuer, sub).Scan(&identity, &member, &mode, &active)
	missing := errors.Is(err, pgx.ErrNoRows)
	if missing {
		if g.Op() != "draft.create" || w.Provision != "allowlisted-member" || g.Identity != "" {
			return platform.Denied
		}
		if !provision {
			return nil
		}
	} else if err != nil {
		return err
	} else if !active || source != mode || g.Identity != "" && identity != g.Identity {
		return platform.Denied
	}
	if provision {
		if w.Direct() {
			member, identity, err = s.external(ctx, w.Provider, b)
		} else {
			var u *model.User
			u, err = s.provision(ctx, b)
			if err == nil {
				member = u.ID
				identity = u.ID
			}
		}
		if err != nil {
			return err
		}
	}
	if g.TokenHash != "" && !provision {
		query = `select true from write_tokens where token_hash=$1 and epoch=$2 and identity_id=$3 and route=$4 and revoked_at is null and expires_at>clock_timestamp()`
		if lock {
			query += " for update"
		}
		if err = s.Store.QueryRow(ctx, query, g.TokenHash, epoch, identity, w.Route).Scan(&ok); err != nil {
			return err
		}
	}
	u, err := db.One[model.User](ctx, s.Store, `select * from users where id=$1 and status='active'`, member)
	if err != nil {
		return err
	}
	g.Identity = identity
	g.Actor = &Actor{Binding: b, User: *u, AuthType: AuthBearer, ClientID: w.ClientID, Resource: w.Resource, Scopes: map[string]bool{platform.Operations[g.Op()].Scope: true}}
	return nil
}
func (s *Service) ExchangeWrite(ctx context.Context, w *platform.Writer, client, user, scope string, check ReviewCheck) (*DelegatedToken, error) {
	p, a, d, e := w.Verify(ctx, client, user, scope)
	if e != nil {
		return nil, e
	}
	// Domain-separate the common atomic proof ledger, even where the read
	// gateway and the write gateway have the same issuer and signing key.
	p.Issuer = w.Route + ":" + p.Issuer
	a.Issuer = w.Route + ":" + a.Issuer
	if e = s.consumeProofs(ctx, p, a); e != nil {
		return nil, e
	}
	end, e := w.Access(ctx, d, "exchange")
	if e != nil {
		return nil, e
	}
	out := &DelegatedToken{Access: WritePrefix + ids.Token(32), TokenType: "Bearer", Scope: scope, Resource: w.Resource}
	g := &WriteGrant{Writer: w, Claims: d, Constraints: platform.Nested(d, "constraints"), TokenHash: HashToken(out.Access)}
	var exp time.Time
	e = s.Store.InTransaction(ctx, func(ctx context.Context) error {
		if err := s.WriteMember(ctx, g, true, true); err != nil {
			return err
		}
		if err := check(ctx, g); err != nil {
			return err
		}
		out.MemberID = g.Actor.ID()
		return s.Store.QueryRow(ctx, `insert into write_tokens(token_hash,route,epoch,user_id,identity_id,claims,client_expires,expires_at)
 select $1,$2,$3,$4,$5,$6,$7,least(clock_timestamp()+interval '60 seconds',to_timestamp($8)) where clock_timestamp()+interval '1 second'<to_timestamp($8) returning expires_at`, g.TokenHash, w.Route, g.Epoch, out.MemberID, g.Identity, d, p.Expires, min(end, p.Expires, a.Expires)).Scan(&exp)
	})
	if e != nil {
		return nil, e
	}
	out.ExpiresIn = int64(time.Until(exp) / time.Second)
	if out.ExpiresIn < 1 {
		return nil, platform.Denied
	}
	return out, nil
}
func (s *Service) UseWrite(ctx context.Context, token string) (*WriteGrant, error) {
	if !strings.HasPrefix(token, WritePrefix) || len(token) != 47 {
		return nil, platform.Denied
	}
	var raw []byte
	var route string
	g := &WriteGrant{TokenHash: HashToken(token)}
	if e := s.Store.QueryRow(ctx, `select claims,route,epoch,identity_id from write_tokens where token_hash=$1 and revoked_at is null and expires_at>clock_timestamp()`, g.TokenHash).Scan(&raw, &route, &g.Epoch, &g.Identity); e != nil {
		return nil, e
	}
	d, e := platform.ParseDoc(raw)
	if e != nil {
		return nil, e
	}
	g.Claims = d
	g.Constraints = platform.Nested(d, "constraints")
	g.Writer = s.Cfg.Writers[platform.String(d, "client_id")]
	if g.Writer == nil || g.Writer.Route != route {
		return nil, platform.Denied
	}
	if e = s.RecheckWrite(ctx, g); e != nil {
		return nil, e
	}
	return g, s.WriteMember(ctx, g, false, false)
}
func (s *Service) RecheckWrite(ctx context.Context, g *WriteGrant) error {
	end, e := g.Writer.Access(ctx, g.Claims, "use")
	if e != nil {
		if errors.Is(e, platform.Denied) {
			_, _ = s.Store.Exec(ctx, `update write_tokens set revoked_at=now() where token_hash=$1`, g.TokenHash)
		}
		return e
	}
	_, e = s.Store.Exec(ctx, `update write_tokens set expires_at=to_timestamp($2) where token_hash=$1 and expires_at>to_timestamp($2)`, g.TokenHash, end)
	return e
}
