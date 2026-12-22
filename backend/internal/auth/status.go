package auth

import (
	"context"
	"errors"
	"time"

	"yaji/internal/db"
	"yaji/internal/platform"
)

// Always recheck. The optional 60s cache is deliberately unused.
func (s *Service) Credential(ctx context.Context, session, access string) (platform.Binding, error) {
	var b platform.Binding
	var expiry time.Time
	var id string
	q := `select u.issuer,u.subject::text,coalesce(t.platform_sid,''),t.subject_version,t.policy_version,t.expires_at,t.id from `
	if session != "" {
		q += "sessions"
		id = session
	} else {
		q += "oauth_tokens"
		id = access
	}
	q += ` t join users u on t.user_id=u.id where t.id=$1 and t.revoked_at is null and t.expires_at>now() and u.status='active'`
	if session == "" {
		q += " and t.kind='access'"
	}
	if err := s.Store.QueryRow(ctx, q, id).Scan(&b.Issuer, &b.Sub, &b.SID, &b.Version, &b.Policy, &expiry, &id); err != nil {
		return b, err
	}
	b.Mode = "subject"
	b.Application = "yaji"
	if b.SID != "" {
		b.Mode = "session"
	} else if session != "" {
		return b, platform.Denied
	}
	st, err := s.Cfg.Platform.Check(ctx, b)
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
	if session != "" && time.Unix(st.Expires, 0).Before(expiry) {
		if _, err = s.Store.Exec(ctx, `update sessions set expires_at=least(expires_at,to_timestamp($2)) where id=$1`, id, st.Expires); err != nil {
			return b, err
		}
	}
	var ok bool
	err = s.Store.QueryRow(ctx, "select exists("+q+` and exists(select from platform_subjects p where p.issuer=u.issuer and p.subject=u.subject and not p.reconcile and p.status='active' and p.version=t.subject_version))`, id).Scan(&ok)
	if err != nil {
		return b, err
	}
	if !ok {
		return b, platform.Denied
	}
	return b, nil
}

func (s *Service) CheckGrant(ctx context.Context, q db.Queryer, user string, version, policy int64) error {
	var b platform.Binding
	b.Application = "yaji"
	b.Mode = "subject"
	b.Version = version
	b.Policy = policy
	if version < 1 || policy < 1 {
		return platform.Denied
	}
	row, err := db.One[struct {
		Issuer  string `db:"issuer"`
		Subject string `db:"subject"`
	}](ctx, q, `select u.issuer,u.subject::text from users u join platform_subjects p using(issuer,subject)
 where u.id=$1 and u.status='active' and not p.reconcile and p.status='active' and p.version=$2`, user, version)
	if errors.Is(err, db.ErrNotFound) {
		return platform.Denied
	}
	if err != nil {
		return err
	}
	b.Issuer = row.Issuer
	b.Sub = row.Subject
	_, err = s.Cfg.Platform.Check(ctx, b)
	return err
}
