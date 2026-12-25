package auth

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"yaji/internal/ids"
	"yaji/internal/platform"
)

// Both direct grants and browser sign-in hold this lock until issuance commits.
func (s *Service) external(ctx context.Context, p *platform.Provider, b platform.Binding) (string, string, error) {
	if p == nil || b.Issuer != p.Issuer || !p.Allows(b.Sub) {
		return "", "", platform.Denied
	}
	if err := s.lock(ctx, b.Issuer, b.Sub); err != nil {
		return "", "", err
	}
	var user, id, source string
	var enabled bool
	err := s.Store.QueryRow(ctx, `select i.user_id,i.id,i.source,i.enabled and u.status='active' from user_identities i join users u on i.user_id=u.id
 where i.issuer=$1 and i.subject=$2 and i.retired_at is null for update`, b.Issuer, b.Sub).Scan(&user, &id, &source, &enabled)
	if errors.Is(err, pgx.ErrNoRows) && p.Provision {
		user = ids.New("usr")
		name := "u" + ids.HexToken(10)
		_, err = s.Store.Exec(ctx, `insert into users(id,username,display_name,issuer,subject,role,created_at,updated_at)
    values($1,$2,$3,'urn:yaji:external',gen_random_uuid(),'member',now(),now())`, user, name, "雅集成员 "+name[1:7])
		if err != nil {
			return "", "", err
		}
		err = s.Store.QueryRow(ctx, `insert into user_identities(user_id,source,issuer,subject) values($1,$2,$3,$4) returning id`, user, p.Source(), b.Issuer, b.Sub).Scan(&id)
		return user, id, err
	}
	if errors.Is(err, pgx.ErrNoRows) || !enabled || source != p.Source() {
		return "", "", platform.Denied
	}
	return user, id, err
}

func (s *Service) MapIdentity(ctx context.Context, member, name, sub string, bind bool) error {
	return s.mapIdentity(ctx, member, name, sub, bind, s.Cfg.Providers[name])
}
func (s *Service) mapIdentity(ctx context.Context, member, name, sub string, bind bool, p *platform.Provider) error {
	if p == nil || !platform.Opaque(sub) || bind && !p.Allows(sub) {
		return platform.Denied
	}
	return s.Store.InTransaction(ctx, func(ctx context.Context) error {
		if err := s.lock(ctx, p.Issuer, sub); err != nil {
			return err
		}
		var legacy string
		if err := s.Store.QueryRow(ctx, `select issuer from users where id=$1 and status='active' for update`, member).Scan(&legacy); err != nil || legacy == "urn:yaji:retired" || legacy == "urn:yaji:sample" {
			return platform.Denied
		}
		action := "auth.bind"
		var id string
		if bind {
			if err := s.Store.QueryRow(ctx, `insert into user_identities(user_id,source,issuer,subject) values($1,$2,$3,$4)
    on conflict(issuer,subject) where retired_at is null do update set enabled=true where user_identities.user_id=$1 and user_identities.source=$2 and not user_identities.enabled returning id`, member, p.Source(), p.Issuer, sub).Scan(&id); err != nil {
				return platform.Denied
			}
		} else {
			action = "auth.unbind"
			if err := s.Store.QueryRow(ctx, `update user_identities set enabled=false where user_id=$1 and issuer=$2 and subject=$3 and source=$4 and retired_at is null and enabled returning id`, member, p.Issuer, sub, p.Source()).Scan(&id); err != nil {
				return platform.Denied
			}
			if !s.HasLogin(ctx, member, "") {
				return platform.Denied
			}
		}
		return auditIdentity(ctx, s.Store, member, action, name+"/"+id, true)
	})
}

// TransitionIdentity is an explicit operator action. It does not infer a new
// source from changed configuration or grant access to a disabled identity.
func (s *Service) TransitionIdentity(ctx context.Context, member, name, issuer, sub, from, to string) error {
	p := s.Cfg.Providers[name]
	if p == nil || p.Issuer != issuer || p.Source() != to || !p.Allows(sub) ||
		!(from == "oidc" && to == "direct" || from == "direct" && to == "oidc") {
		return platform.Denied
	}
	return s.Store.InTransaction(ctx, func(ctx context.Context) error {
		if err := s.lock(ctx, issuer, sub); err != nil {
			return err
		}
		var previous, replacement string
		var enabled bool
		if err := s.Store.QueryRow(ctx, `select i.id,i.enabled from user_identities i join users u on u.id=i.user_id
 where i.user_id=$1 and i.source=$2 and i.issuer=$3 and i.subject=$4 and i.retired_at is null
 and u.issuer not in ('urn:yaji:retired','urn:yaji:sample') for update`, member, from, issuer, sub).Scan(&previous, &enabled); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return platform.Denied
			}
			return err
		}
		if _, err := s.Store.Exec(ctx, `update user_identities set enabled=false,retired_at=now() where id=$1`, previous); err != nil {
			return err
		}
		if err := s.Store.QueryRow(ctx, `insert into user_identities(user_id,source,issuer,subject,enabled)
 values($1,$2,$3,$4,$5) returning id`, member, to, issuer, sub, enabled).Scan(&replacement); err != nil {
			return err
		}
		// A pending authorization has no subject until the code is exchanged.
		if _, err := s.Store.Exec(ctx, `delete from oidc_transactions where issuer=$1`, issuer); err != nil {
			return err
		}
		return auditIdentity(ctx, s.Store, member, "auth.transition", name+"/"+from+"/"+previous+"/"+to+"/"+replacement, true)
	})
}

// Reconcile explicit registrations before opening public listeners. Removed
// clients stay reserved. A change burns outstanding proofs for the full window.
func (s *Service) SyncSources(ctx context.Context) error {
	return s.Store.InTransaction(ctx, func(ctx context.Context) error {
		if _, err := s.Store.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended('yaji-registration',0))`); err != nil {
			return err
		}
		if err := s.syncM5(ctx); err != nil {
			return err
		}
		sources := map[string]string{}
		if s.Cfg.LocalLogin {
			sources[localIssuer] = "local"
		}
		central := ""
		if s.Cfg.Platform != nil {
			central = s.Cfg.Platform.Issuer
			sources[central] = "oiam"
		}
		readers := []string{platform.GatewayID}
		for _, p := range s.Cfg.Providers {
			sources[p.Issuer] = p.Fingerprint
			if p.Direct != nil {
				if _, e := s.Store.Exec(ctx, `insert into direct_streams(issuer) values($1) on conflict(issuer) do update set checked_at=null`, p.Issuer); e != nil {
					return e
				}
			}
			if p.Direct != nil && len(p.Readers) == 0 {
				for _, disabled := range p.Direct.Clients {
					if _, err := s.Store.Exec(ctx, `insert into trusted_clients(client_id,profile,issuer,resource,fingerprint,enabled)
 values($1,$2,$3,$4,'',false) on conflict do nothing`, disabled.ID, platform.DirectProfile, p.Issuer, disabled.Resource); err != nil {
						return err
					}
				}
			}
			for _, r := range p.Readers {
				readers = append(readers, r.ID)
				var exists bool
				if e := s.Store.QueryRow(ctx, `select exists(select from oauth_clients where id=$1)`, r.ID).Scan(&exists); e != nil || exists {
					return errors.New("受信标识已用于独立 OAuth")
				}
				_, e := s.Store.Exec(ctx, `insert into trusted_clients(client_id,profile,issuer,resource,fingerprint,enabled)
    values($1,$2,$3,$4,$5,true) on conflict(client_id) do update set enabled=true,issuer=$3,resource=$4,fingerprint=$5,
    epoch=trusted_clients.epoch+1,valid_after=clock_timestamp()+interval '62 seconds'
    where not trusted_clients.enabled or trusted_clients.fingerprint<>$5`, r.ID, platform.DirectProfile, p.Issuer, r.Resource, r.Fingerprint)
				if e != nil {
					return e
				}
			}
		}
		if _, e := s.Store.Exec(ctx, `update trusted_clients set enabled=false,epoch=epoch+1 where enabled and not(client_id=any($1))`, readers); e != nil {
			return e
		}
		if _, e := s.Store.Exec(ctx, `update trusted_clients set enabled=$1,issuer=$2,resource=$3 where client_id='ai-cloud-yaji'`, s.Cfg.Platform.DelegationEnabled(), central, s.MCPResource()); e != nil {
			return e
		}
		if _, e := s.Store.Exec(ctx, `update delegation_tokens t set revoked_at=now() from trusted_clients c where c.client_id=t.client_id and t.revoked_at is null and (not c.enabled or t.epoch<>c.epoch or t.resource<>c.resource)`); e != nil {
			return e
		}
		names := []string{}
		changed := false
		for issuer, f := range sources {
			names = append(names, issuer)
			var old string
			e := s.Store.QueryRow(ctx, `select fingerprint from identity_sources where issuer=$1`, issuer).Scan(&old)
			if e != nil && !errors.Is(e, pgx.ErrNoRows) {
				return e
			}
			if old != f {
				changed = true
				if old != "" {
					if _, e = s.Store.Exec(ctx, `select revoke_identity(id) from user_identities where issuer=$1`, issuer); e != nil {
						return e
					}
				}
				if _, e = s.Store.Exec(ctx, `insert into identity_sources values($1,$2) on conflict(issuer) do update set fingerprint=$2`, issuer, f); e != nil {
					return e
				}
			}
		}
		if _, e := s.Store.Exec(ctx, `select revoke_identity(id) from user_identities where not (issuer=any($1))`, names); e != nil {
			return e
		}
		tag, e := s.Store.Exec(ctx, `delete from identity_sources where not(issuer=any($1))`, names)
		if e != nil {
			return e
		}
		if changed || tag.RowsAffected() > 0 {
			_, e = s.Store.Exec(ctx, `delete from oidc_transactions`)
		}
		return e
	})
}
func (s *Service) finishExternal(ctx context.Context, p *platform.Provider, st platform.Status, previous, token, csrf string) error {
	return s.Store.InTransaction(ctx, func(ctx context.Context) error {
		if p == nil || !p.WebAllowed(st.Sub) {
			return platform.Denied
		}
		user, id, e := s.external(ctx, p, st.Binding)
		if e != nil {
			return e
		}
		if p.Direct != nil {
			if e = directAllowed(ctx, s.Store, st.Binding, "", "", 0, true); e != nil {
				return e
			}
		}
		if _, e = s.Store.Exec(ctx, `update sessions set revoked_at=now() where token_hash=$1 and revoked_at is null`, HashToken(previous)); e != nil {
			return e
		}
		tag, e := s.Store.Exec(ctx, `insert into sessions(id,user_id,identity_id,token_hash,csrf_token,created_at,expires_at,login_sid,subject_version,policy_version)
   select $1,$2,$3,$4,$5,now(),least($6::timestamptz,to_timestamp($7)),nullif($8,''),$9,$10 where to_timestamp($7)>clock_timestamp()`, ids.New("ses"), user, id, HashToken(token), csrf, time.Now().Add(s.Cfg.SessionTTL), st.Expires, st.SID, st.Version, st.Policy)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return platform.Denied
		}
		return auditIdentity(ctx, s.Store, user, "auth.login", p.ID, false)
	})
}

// BootstrapProvider is only called by the local operator after verifying the
// exact issuer and subject. An existing mapping is never moved to another user.
func (s *Service) BootstrapProvider(ctx context.Context, name, sub string) error {
	p := s.Cfg.Providers[name]
	if p == nil || !p.WebAllowed(sub) {
		return platform.Denied
	}
	copyProvider := *p
	copyProvider.Provision = true
	return s.Store.InTransaction(ctx, func(ctx context.Context) error {
		member, binding, e := s.external(ctx, &copyProvider, platform.Binding{Issuer: p.Issuer, Sub: sub})
		if e != nil {
			return e
		}
		if _, e = s.Store.Exec(ctx, `update users set role='admin',updated_at=now() where id=$1`, member); e != nil {
			return e
		}
		return auditIdentity(ctx, s.Store, member, "admin.bootstrap", name+"/"+binding, true)
	})
}

// HasLogin checks the current site policy, independent of legacy users.issuer.
// For the last-admin guard, search the other active administrators only.
func (s *Service) HasLogin(ctx context.Context, member, otherThan string) bool {
	if member == "" && otherThan == "" {
		return false
	}
	bindings, err := s.loginBindings(ctx, member, otherThan, false)
	return err == nil && len(bindings) > 0
}

// AdminLoginDigests is a read-only restore preflight. It also checks that
// the running service reconciled the same registration as the admin tool.
// A real Web login after cutover replay must still confirm upstream access.
func (s *Service) AdminLoginDigests(ctx context.Context) ([]string, error) {
	return s.loginBindings(ctx, "", "", true)
}

func (s *Service) loginBindings(ctx context.Context, member, otherThan string, restore bool) ([]string, error) {
	rows, err := s.Store.Query(ctx, `select i.id,i.source,i.issuer,i.subject,coalesce(c.enabled,false),coalesce(s.fingerprint,'')
 from user_identities i join users u on u.id=i.user_id left join user_credentials c on c.user_id=u.id
 left join identity_sources s on s.issuer=i.issuer
 where u.status='active' and i.enabled and (($1<>'' and u.id=$1) or ($1='' and u.id<>$2 and u.role='admin'))`, member, otherThan)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var bindings []string
	for rows.Next() {
		var id, kind, iss, key, registered string
		var password bool
		if err := rows.Scan(&id, &kind, &iss, &key, &password, &registered); err != nil {
			return nil, err
		}
		expected := kind
		switch kind {
		case "local":
			if !password || !s.Cfg.LocalLogin || iss != localIssuer {
				continue
			}
		case "oiam":
			if s.Cfg.Platform == nil || s.Cfg.Platform.Issuer != iss || !ValidMember(iss, key) {
				continue
			}
		default:
			p := s.Cfg.Provider(iss)
			if p == nil || p.Source() != kind || !p.WebAllowed(key) {
				continue
			}
			expected = p.Fingerprint
		}
		if restore && (registered == "" || registered != expected) {
			continue
		}
		bindings = append(bindings, HashToken(id))
		if !restore {
			break
		}
	}
	return bindings, rows.Err()
}
