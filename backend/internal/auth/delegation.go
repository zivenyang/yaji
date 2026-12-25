package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/model"
	"yaji/internal/platform"
)

// The prefix routes lookups only. A valid row in delegation_tokens and a
// fresh v2 check are both mandatory. No other endpoint reads this table.
const delegationPrefix = "yd2_"

func (a *Actor) Delegated() bool { return a != nil && a.delegationID != "" }

// Consume both verified proofs in a single autocommit statement outside the
// provisioning transaction. Even a mixed replay burns the new proof. Retain
// a small clock margin past each exclusive JWT expiration.
func (s *Service) consumeProofs(ctx context.Context, client, user platform.Proof) error {
	var clientOK, userOK bool
	err := s.Store.Pool.QueryRow(ctx, `with claimed as (
      insert into delegation_proofs(purpose,issuer,jti_hash,expires_at) values
        ('client',$1,$2,to_timestamp($3)+interval '1 minute'),
        ('user',$4,$5,to_timestamp($6)+interval '1 minute')
      on conflict do nothing returning purpose)
      select exists(select from claimed where purpose='client'),exists(select from claimed where purpose='user')`,
		client.Issuer, HashToken(client.JTI), client.Expires, user.Issuer, HashToken(user.JTI), user.Expires).Scan(&clientOK, &userOK)
	if err != nil {
		return err
	}
	if !clientOK {
		return platform.InvalidClient
	}
	if !userOK {
		return platform.Denied
	}
	return nil
}

type DelegatedToken struct {
	Access    string `json:"access_token"`
	TokenType string `json:"token_type"`
	ExpiresIn int64  `json:"expires_in"`
	Scope     string `json:"scope"`
	Resource  string `json:"resource"`
	MemberID  string `json:"member_id"`
}

func (s *Service) ExchangeDelegation(ctx context.Context, clientJWT, userJWT string) (*DelegatedToken, error) {
	client, a, err := s.Cfg.Platform.VerifyProofs(ctx, clientJWT, userJWT)
	if err != nil {
		return nil, err
	}
	if a.Resource != s.MCPResource() {
		return nil, platform.Denied
	}
	if err = s.consumeProofs(ctx, client, a.Proof); err != nil {
		return nil, err
	}
	d := platform.Delegation{
		Binding: platform.Binding{Issuer: a.Issuer, Sub: a.Sub, Application: "yaji", Mode: "delegation",
			SID: a.SID, Version: a.Version, Policy: a.Policy},
		Target: a.Target, AssertionJTI: a.JTI,
	}
	sessionEnd, err := s.Cfg.Platform.CheckDelegation(ctx, d, "exchange")
	if err != nil {
		return nil, err
	}
	if a.Expires > sessionEnd {
		return nil, platform.Denied
	}
	token := &DelegatedToken{Access: delegationPrefix + ids.Token(32), TokenType: "Bearer", Scope: a.Scope, Resource: a.Resource}
	var deadline time.Time
	err = s.Store.InTransaction(ctx, func(ctx context.Context) error {
		u, err := s.provision(ctx, d.Binding)
		if err != nil {
			return err
		}
		token.MemberID = u.ID
		// Sample both clocks only after acquiring the subject and member locks.
		deadline, err = insertDelegation(ctx, s.Store, token, d, min(client.Expires, a.Expires), sessionEnd, time.Now())
		return err
	})
	if err != nil {
		return nil, err
	}
	token.ExpiresIn = int64(time.Until(deadline) / time.Second)
	if token.ExpiresIn <= 0 {
		return nil, platform.Denied
	}
	return token, nil
}

// PostgreSQL's statement timestamp is stable for the whole INSERT. A skew in
// either direction can only shorten the lifetime. Never round up a partial
// second or give the caller more time than remains after commit.
func insertDelegation(ctx context.Context, q db.Queryer, token *DelegatedToken, d platform.Delegation, proofEnd, sessionEnd int64, now time.Time) (time.Time, error) {
	if proofEnd <= now.Unix() {
		return time.Time{}, platform.Denied
	}
	var created, expires time.Time
	err := q.QueryRow(ctx, `insert into delegation_tokens(
        id,token_hash,user_id,platform_sid,subject_version,policy_version,
        client_id,resource,purpose,scope,assertion_jti,created_at,expires_at,identity_id)
      select $1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,statement_timestamp(),
             least(statement_timestamp()+interval '300 seconds', $12::timestamptz, to_timestamp($13)),$3
      where clock_timestamp()<to_timestamp($14) and not exists(
        select from revoked_platform_sessions where issuer=$15 and subject=$16 and platform_sid=$4)
      returning created_at,expires_at`,
		ids.New("del"), HashToken(token.Access), token.MemberID, d.SID, d.Version, d.Policy,
		d.ClientID, d.Resource, d.Purpose, d.Scope, d.AssertionJTI, now.Add(300*time.Second), sessionEnd,
		proofEnd, d.Issuer, d.Sub).Scan(&created, &expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, platform.Denied
	}
	if err != nil {
		return time.Time{}, err
	}
	remaining := min(expires.Sub(created), expires.Sub(now))
	if remaining < time.Second {
		return time.Time{}, platform.Denied
	}
	return now.Add(remaining), nil
}

// HasDelegationBearer only selects the smaller body limit and read order.
// Identity and permissions always come from ResolveMCPBearer after the read.
func HasDelegationBearer(r *http.Request) bool {
	_, ok := delegationBearer(r)
	return ok
}

func delegationBearer(r *http.Request) (string, bool) {
	scheme, raw, _ := strings.Cut(strings.TrimSpace(r.Header.Get("Authorization")), " ")
	raw = strings.TrimSpace(raw)
	return raw, strings.EqualFold(scheme, "Bearer") && (strings.HasPrefix(raw, delegationPrefix) || strings.HasPrefix(raw, directPrefix)) && len(raw) == len(delegationPrefix)+43
}

// ResolveMCPBearer is deliberately separate from ResolveBearer, including
// the legacy API exception for redemption of MCP download tickets.
func (s *Service) ResolveMCPBearer(r *http.Request) (*Actor, *httpx.APIError) {
	invalid := httpx.Err(401, "invalid_token", "访问令牌无效或已失效")
	if len(r.Header.Values("Authorization")) > 1 {
		return nil, invalid
	}
	raw, ok := delegationBearer(r)
	if !ok {
		return s.ResolveBearer(r)
	}
	if !s.Cfg.DelegationEnabled() ||
		r.Method != "POST" || r.URL.RequestURI() != "/mcp" || "https://"+r.Host != s.Cfg.PublicOrigin ||
		r.Header.Values("Origin") != nil || r.Header.Values("Cookie") != nil {
		return nil, invalid
	}
	var actor *Actor
	var err error
	if strings.HasPrefix(raw, directPrefix) {
		actor, err = s.lookupDirect(r.Context(), raw)
	} else {
		actor, err = s.lookupDelegation(r.Context(), raw)
	}
	if errors.Is(err, platform.Denied) || errors.Is(err, pgx.ErrNoRows) || errors.Is(err, db.ErrNotFound) {
		return nil, invalid
	}
	if err != nil {
		return nil, httpx.Err(503, "temporarily_unavailable", "暂时无法核实委托")
	}
	return actor, nil
}

const liveDelegation = ` from delegation_tokens t join users u on u.id=t.user_id
    join user_identities i on i.id=t.identity_id and i.enabled and i.source='oiam' and i.issuer=u.issuer and i.subject=u.subject::text
    join platform_subjects p on p.issuer=u.issuer and p.subject=u.subject
    where t.revoked_at is null and t.expires_at>clock_timestamp() and u.status='active'
    and not p.reconcile and p.status='active' and p.version=t.subject_version
    and not exists(select from revoked_platform_sessions r where r.issuer=u.issuer and r.subject=u.subject and r.platform_sid=t.platform_sid)`

func (s *Service) lookupDelegation(ctx context.Context, raw string) (*Actor, error) {
	var a Actor
	var d platform.Delegation
	var exp time.Time
	err := s.Store.QueryRow(ctx, `select t.id,t.user_id,u.issuer,u.subject::text,t.platform_sid,t.subject_version,t.policy_version,
        t.client_id,t.resource,t.purpose,t.scope,t.assertion_jti,t.expires_at`+liveDelegation+` and t.token_hash=$1`, HashToken(raw)).Scan(
		&a.delegationID, &a.User.ID, &d.Issuer, &d.Sub, &d.SID, &d.Version, &d.Policy, &d.ClientID, &d.Resource, &d.Purpose, &d.Scope, &d.AssertionJTI, &exp)
	if err != nil {
		return nil, err
	}
	if d.Resource != s.MCPResource() {
		return nil, platform.Denied
	}
	d.Application, d.Mode = "yaji", "delegation"
	until, err := s.Cfg.Platform.CheckDelegation(ctx, d, "use")
	if err != nil {
		if errors.Is(err, platform.Denied) {
			_, _ = s.Store.Exec(ctx, `update delegation_tokens set revoked_at=now() where id=$1 and revoked_at is null`, a.delegationID)
		}
		return nil, err
	}
	if until < exp.Unix() {
		if _, err = s.Store.Exec(ctx, `update delegation_tokens set expires_at=least(expires_at,to_timestamp($2)) where id=$1`, a.delegationID, until); err != nil {
			return nil, err
		}
	}
	a.Binding, a.AuthType, a.ClientID, a.Resource = d.Binding, AuthBearer, d.ClientID, d.Resource
	a.Scopes = map[string]bool{ScopeRead: true}
	u, err := s.DelegationMember(ctx, &a)
	if err != nil {
		return nil, err
	}
	a.User = *u
	return &a, nil
}

// Recheck local state after the network round trip and in the same read-only
// snapshot as the requested data. A concurrent event or ban wins.
func (s *Service) DelegationMember(ctx context.Context, a *Actor) (*model.User, error) {
	if a.Delegated() && a.Binding.Mode == "direct" {
		return s.directMember(ctx, a)
	}
	if !a.Delegated() || !s.Cfg.Platform.DelegationEnabled() || a.Binding.SID == "" {
		return nil, platform.Denied
	}
	return db.One[model.User](ctx, s.Store, `select u.*`+liveDelegation+` and t.id=$1 and u.id=$2 and u.issuer=$3 and u.subject=$4 and t.platform_sid=$5 and t.subject_version=$6 and t.policy_version=$7 and t.resource=$8`,
		a.delegationID, a.ID(), a.Binding.Issuer, a.Binding.Sub, a.Binding.SID, a.Binding.Version, a.Binding.Policy, s.MCPResource())
}
