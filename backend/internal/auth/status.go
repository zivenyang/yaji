package auth

import (
	"context"
	"errors"
	"time"

	"yaji/internal/db"
	"yaji/internal/platform"
)

func (s *Service) Reserved(ctx context.Context, id string) bool {
	if id == "" {
		return false
	}
	for _, stream := range s.Cfg.M5 {
		if stream.Clients[id] != nil {
			return true
		}
	}
	if id == platform.GatewayID || s.Cfg.Trusted(id) != nil {
		return true
	}
	var reserved bool
	return s.Store.QueryRow(ctx, `select exists(select from trusted_clients where client_id=$1 union all select from write_registrations where client_id=$1 union all select from m5_registrations where client_id=$1)`, id).Scan(&reserved) != nil || reserved
}

func (s *Service) checkIdentity(ctx context.Context, q db.Queryer, source string, b platform.Binding, session bool) (int64, error) {
	if b.Version < 1 || b.Policy < 1 {
		return 0, platform.Denied
	}
	var ok bool
	var e error
	switch source {
	case "local":
		if !s.Cfg.LocalLogin || b.Issuer != localIssuer || b.SID != "" {
			return 0, platform.Denied
		}
		e = q.QueryRow(ctx, `select exists(select from user_credentials where user_id=$1 and enabled and version=$2)`, b.Sub, b.Version).Scan(&ok)
	case "oiam":
		if s.Cfg.Platform == nil || b.Issuer != s.Cfg.Platform.Issuer || session != (b.SID != "") {
			return 0, platform.Denied
		}
		st, err := s.Cfg.Platform.Check(ctx, b)
		if err != nil {
			return 0, err
		}
		e = q.QueryRow(ctx, `select exists(select from platform_subjects where issuer=$1 and subject=$2 and status='active' and not reconcile and version=$3)`, b.Issuer, b.Sub, b.Version).Scan(&ok)
		if e != nil {
			return 0, e
		}
		if !ok {
			return 0, platform.Denied
		}
		return st.Expires, nil
	case "oidc", "direct":
		p := s.Cfg.Provider(b.Issuer)
		if p == nil || p.Source() != source || !p.WebAllowed(b.Sub) {
			return 0, platform.Denied
		}
		if source == "oidc" {
			if b.SID != "" {
				return 0, platform.Denied
			}
			return 0, nil
		}
		var until int64
		if session {
			until, e = p.CheckWeb(ctx, b)
			if e != nil {
				return 0, e
			}
		}
		return until, directAllowed(ctx, q, b, "", "", 0, false)
	}
	if e != nil {
		return 0, e
	}
	if !ok {
		return 0, platform.Denied
	}
	return 0, nil
}

func (s *Service) Credential(ctx context.Context, session, access string) (platform.Binding, error) {
	var b platform.Binding
	var expiry time.Time
	var source, identity string
	table, id, filter := "oauth_tokens", access, " and t.kind='access'"
	sid := "''"
	if session != "" {
		table, id, filter = "sessions", session, ""
		sid = "case when i.source='direct' then coalesce(t.login_sid,'') else coalesce(t.platform_sid,'') end"
	}
	query := `select i.id,i.source,i.issuer,i.subject,` + sid + `,t.subject_version,t.policy_version,t.expires_at from ` + table + ` t
 join users u on t.user_id=u.id join user_identities i on i.id=t.identity_id and i.user_id=u.id
 where i.enabled and t.id=$1 and t.revoked_at is null and t.expires_at>clock_timestamp() and u.status='active'` + filter
	if err := s.Store.QueryRow(ctx, query, id).Scan(&identity, &source, &b.Issuer, &b.Sub, &b.SID, &b.Version, &b.Policy, &expiry); err != nil {
		return b, err
	}
	b.Application = "yaji"
	b.Mode = "subject"
	if session != "" {
		b.Mode = "session"
	}
	until, err := s.checkIdentity(ctx, s.Store, source, b, session != "")
	if err != nil {
		if errors.Is(err, platform.Denied) {
			if session != "" {
				_, _ = s.Store.Exec(ctx, `update sessions set revoked_at=now() where id=$1`, id)
			} else {
				_, _ = s.Store.Exec(ctx, `update oauth_tokens set revoked_at=now() where family_id=(select family_id from oauth_tokens where id=$1) and revoked_at is null`, id)
			}
		}
		return b, err
	}
	if session != "" && until > 0 && time.Unix(until, 0).Before(expiry) {
		if _, err = s.Store.Exec(ctx, `update sessions set expires_at=least(expires_at,to_timestamp($2)) where id=$1`, id, until); err != nil {
			return b, err
		}
	}
	var ok bool
	err = s.Store.QueryRow(ctx, "select exists("+query+" and i.id=$2)", id, identity).Scan(&ok)
	if err != nil {
		return b, err
	}
	if !ok {
		return b, platform.Denied
	}
	return b, nil
}
func (s *Service) CheckGrant(ctx context.Context, q db.Queryer, user string, version, policy int64, identity *string) error {
	if identity == nil {
		return platform.Denied
	}
	var source string
	b := platform.Binding{Mode: "subject", Application: "yaji", Version: version, Policy: policy}
	err := q.QueryRow(ctx, `select i.source,i.issuer,i.subject from user_identities i join users u on i.user_id=u.id
 where i.id=$1 and u.id=$2 and i.enabled and u.status='active' for share`, *identity, user).Scan(&source, &b.Issuer, &b.Sub)
	if err != nil {
		return platform.Denied
	}
	_, err = s.checkIdentity(ctx, q, source, b, false)
	return err
}
