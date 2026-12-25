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

const M5Prefix = "ym5_"

// The same client name can occur under different authorities. Only one
// statically registered key may authenticate the client, before any egress.
func (s *Service) ExchangeM5(ctx context.Context, id, client, user string) (*DelegatedToken, error) {
	var r *platform.M5Client
	var c platform.Doc
	for _, st := range s.Cfg.M5 {
		if candidate := st.Clients[id]; candidate != nil {
			if proof, e := candidate.VerifyClient(client); e == nil {
				if r != nil {
					return nil, platform.InvalidClient
				}
				r, c = candidate, proof
			}
		}
	}
	if r == nil {
		return nil, platform.InvalidClient
	}
	st := r.Stream
	start := time.Now()
	u, uses, kids, e := r.VerifyUser(ctx, user, c)
	if e != nil {
		return nil, e
	}
	sub, jti := platform.String(u, "sub"), HashToken(platform.String(u, "jti"))
	result := "denied"
	var epoch int64
	defer func() { s.m5Log(start, "exchange", r, u, epoch, result) }()
	// This independent commit consumes both proofs even on a mixed replay.
	var freshClient, freshUser bool
	e = s.Store.Pool.QueryRow(ctx, `with claimed as (
 insert into m5_proofs(stream,purpose,issuer,jti_hash) values($1,'client',$2,$3),($1,'user',$4,$5)
 on conflict do nothing returning purpose)
 select exists(select from claimed where purpose='client'),exists(select from claimed where purpose='user')`,
		st.ID, id, HashToken(platform.String(c, "jti")), st.Issuer(), jti).Scan(&freshClient, &freshUser)
	if e != nil {
		return nil, e
	}
	if !freshClient {
		return nil, platform.InvalidClient
	}
	if !freshUser || !slices.Contains(r.Subjects, sub) {
		return nil, platform.Denied
	}
	if e = s.Store.InTransaction(ctx, func(ctx context.Context) error {
		if err := s.reserveM5Keys(ctx, uses); err != nil {
			return err
		}
		_, err := s.Store.Exec(ctx, `update m5_streams set issuer_kids=$2 where stream=$1 and issuer_kids<>$2`, st.ID, kids)
		return err
	}); e != nil {
		return nil, e
	}
	var ready bool
	if e = s.Store.QueryRow(ctx, `select `+m5Ready+` from m5_streams where stream=$1`, st.ID).Scan(&ready); e != nil {
		return nil, e
	}
	if !ready {
		if e = s.CheckM5Head(ctx, st); e != nil {
			return nil, e
		}
	}
	end, e := st.Check(ctx, "exchange", u)
	if e != nil {
		return nil, e
	}
	end = min(end, platform.Int(c, "exp"), time.Now().Unix()+60)
	out := &DelegatedToken{Access: M5Prefix + ids.Token(32), TokenType: "Bearer", Scope: ScopeRead, Resource: s.MCPResource()}
	e = s.Store.InTransaction(ctx, func(ctx context.Context) error {
		if e := s.lock(ctx, st.Issuer(), sub); e != nil {
			return e
		}
		if err := s.Store.QueryRow(ctx, `select epoch,`+m5Ready+` from m5_streams join m5_registrations using(stream)
   where route=$1 and enabled and not suspended and fingerprint=$2 and valid_after<=to_timestamp($3)
   and not exists(select from m5_events where stream=$4 and jti_hash=$5) for share`, r.Route, r.Fingerprint, platform.Int(u, "iat"), st.ID, jti).Scan(&epoch, &ready); err != nil {
			return m5Denied(err)
		}
		if !ready || st.Offline.Load() {
			return platform.Unavailable
		}
		// Recheck tombstones in a new statement after obtaining the stream lock.
		member, binding, err := s.m5Member(ctx, r, sub)
		if err != nil {
			return err
		}
		out.MemberID = member
		if !platform.Reference(member) {
			return platform.Denied
		}
		tag, err := s.Store.Exec(ctx, `insert into m5_tokens(token_hash,stream,route,epoch,user_id,identity_id,jti_hash,claims,expires_at)
   select $1,$2,$3,$4,$5,$6,$7,$8,to_timestamp($9) where clock_timestamp()<to_timestamp($9)
   and exists(select from user_identities where id=$6 and m5_after<=to_timestamp($10))
   and not exists(select from m5_events where stream=$2 and jti_hash=$7)`,
			HashToken(out.Access), st.ID, r.Route, epoch, member, binding, jti, u, end, platform.Int(u, "iat"))
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return platform.Denied
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	out.ExpiresIn = int64(time.Until(time.Unix(end, 0)) / time.Second)
	if out.ExpiresIn <= 0 {
		return nil, platform.Denied
	}
	result = "issued"
	return out, nil
}

func m5Denied(e error) error {
	if errors.Is(e, pgx.ErrNoRows) || errors.Is(e, db.ErrNotFound) {
		return platform.Denied
	}
	return e
}

func (s *Service) m5Member(ctx context.Context, r *platform.M5Client, sub string) (string, string, error) {
	st := r.Stream
	if st.Direct() {
		p := &platform.Provider{Registration: platform.Registration{Issuer: st.Issuer(), Subjects: r.Subjects, Direct: &platform.Pair{}, Provision: r.Provision}}
		return s.external(ctx, p, platform.Binding{Issuer: st.Issuer(), Sub: sub})
	}
	var id string
	e := s.Store.QueryRow(ctx, `select i.user_id from user_identities i join users u on u.id=i.user_id
 where i.issuer=$1 and i.subject=$2 and i.retired_at is null and i.source='oiam' and i.id=u.id and i.enabled and u.status='active' for update`, st.Issuer(), sub).Scan(&id)
	if errors.Is(e, pgx.ErrNoRows) && r.Provision {
		var exists bool
		if e = s.Store.QueryRow(ctx, `select exists(select from user_identities where issuer=$1 and subject=$2)`, st.Issuer(), sub).Scan(&exists); e != nil {
			return "", "", e
		}
		if exists {
			return "", "", platform.Denied
		}
		m, e := Member(ctx, s.Store, st.Issuer(), sub)
		if e != nil {
			return "", "", m5Denied(e)
		}
		if m.Status != "active" {
			return "", "", platform.Denied
		}
		return m.ID, m.ID, nil
	}
	return id, id, m5Denied(e)
}

type M5Grant struct {
	Client    *platform.M5Client
	TokenHash string
	End       int64
	Epoch     int64
}

func (s *Service) UseM5(ctx context.Context, token string) (*M5Grant, error) {
	g := &M5Grant{TokenHash: HashToken(token)}
	var raw []byte
	var route string
	var until time.Time
	e := s.Store.QueryRow(ctx, `select route,claims,expires_at,epoch from m5_tokens where token_hash=$1 and revoked_at is null and expires_at>clock_timestamp()`, g.TokenHash).Scan(&route, &raw, &until, &g.Epoch)
	if e != nil {
		return nil, m5Denied(e)
	}
	u, e := platform.ParseDoc(raw)
	if e != nil {
		return nil, platform.Denied
	}
	for _, st := range s.Cfg.M5 {
		if r := st.Clients[platform.String(u, "client_id")]; r != nil && r.Route == route && r.Enabled {
			g.Client = r
			break
		}
	}
	r := g.Client
	if r == nil || r.Stream.Offline.Load() || platform.Hash(platform.Only(u, platform.M5T)) != route || !slices.Contains(r.Subjects, platform.String(u, "sub")) {
		return nil, platform.Denied
	}
	start := time.Now()
	result := "denied"
	defer func() {
		s.m5Log(start, "use", r, u, g.Epoch, result)
	}()
	end, e := r.Stream.Check(ctx, "use", u)
	if e != nil {
		if errors.Is(e, platform.Denied) {
			_, _ = s.Store.Exec(ctx, `update m5_tokens set revoked_at=now() where token_hash=$1 and revoked_at is null`, g.TokenHash)
		}
		return nil, e
	}
	g.End = min(end, until.Unix())
	if end < until.Unix() {
		if _, e = s.Store.Exec(ctx, `update m5_tokens set expires_at=least(expires_at,to_timestamp($2)) where token_hash=$1`, g.TokenHash, end); e != nil {
			return nil, e
		}
	}
	result = "active"
	return g, nil
}

// A read-only snapshot supplies the view. Before delivery, recheck under
// row locks outside that snapshot so a concurrent revocation wins.
func (s *Service) M5Actor(ctx context.Context, g *M5Grant, lock bool) (*Actor, error) {
	if g.Client.Stream.Offline.Load() {
		return nil, platform.Unavailable
	}
	suffix := ""
	if lock {
		suffix = " for share"
	}
	q := ` from m5_tokens t join m5_registrations r using(route,stream) join m5_streams s using(stream)
 join user_identities i on i.id=t.identity_id and i.user_id=t.user_id join users u on u.id=t.user_id
 where t.token_hash=$1 and t.route=$2 and r.fingerprint=$3 and r.enabled and not r.suspended and t.epoch=r.epoch
 and t.revoked_at is null and least(t.expires_at,to_timestamp($4))>clock_timestamp()
 and i.enabled and i.retired_at is null and i.issuer=s.issuer and i.subject=t.claims->>'sub' and u.status='active'`
	var ready bool
	args := []any{g.TokenHash, g.Client.Route, g.Client.Fingerprint, g.End}
	if e := s.Store.QueryRow(ctx, "select "+m5Ready+q+suffix, args...).Scan(&ready); e != nil {
		return nil, m5Denied(e)
	}
	if !ready {
		return nil, platform.Unavailable
	}
	u, e := db.One[model.User](ctx, s.Store, "select u.*"+q, args...)
	if e != nil {
		return nil, m5Denied(e)
	}
	return &Actor{User: *u, AuthType: AuthBearer, ClientID: g.Client.ID, Resource: s.MCPResource(), Scopes: map[string]bool{ScopeRead: true}, delegationID: g.TokenHash}, nil
}

func (s *Service) m5Log(start time.Time, stage string, r *platform.M5Client, u platform.Doc, epoch int64, result string) {
	mac := hmac.New(sha256.New, []byte(s.Cfg.SessionSecret))
	mac.Write([]byte("m5-audit\x00" + r.Stream.Issuer() + "\x00" + platform.String(u, "sub")))
	slog.Info("M5 authorization", "stage", stage, "result", result, "route", r.Route, "stream", r.Stream.ID, "mode", r.Stream.Q["mode"],
		"subject_digest", hex.EncodeToString(mac.Sum(nil)[:16]), "jti_digest", HashToken(platform.String(u, "jti")), "epoch", epoch, "ms", time.Since(start).Milliseconds())
}
