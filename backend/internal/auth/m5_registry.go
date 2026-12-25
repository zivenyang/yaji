package auth

import (
	"context"
	"errors"
	"maps"
	"slices"

	"yaji/internal/platform"
)

var registrationConflict = errors.New("M5 身份、服务端点或密钥用途与历史登记冲突")

// Persist assignments across removal and restart. Compare fingerprints of
// public key material, not kid strings chosen by different issuers.
func (s *Service) reserveM5Keys(ctx context.Context, uses map[string]string) error {
	for _, k := range slices.Sorted(maps.Keys(uses)) {
		tag, e := s.Store.Exec(ctx, `insert into m5_key_uses values($1,$2) on conflict do nothing`, k, uses[k])
		if e != nil {
			return e
		}
		if tag.RowsAffected() == 0 {
			var purpose string
			if e = s.Store.QueryRow(ctx, `select purpose from m5_key_uses where digest=$1`, k).Scan(&purpose); e != nil {
				return e
			}
			if purpose != uses[k] {
				return registrationConflict
			}
		}
	}
	return nil
}

func (s *Service) syncM5(ctx context.Context) error {
	active := []string{}
	legacy := []string{"ai-cloud-yaji", "yaji-web"}
	for id := range s.Cfg.Writers {
		legacy = append(legacy, id)
	}
	for _, p := range s.Cfg.Providers {
		legacy = append(legacy, p.WebClient)
		if p.Direct != nil {
			for _, r := range p.Direct.Clients {
				legacy = append(legacy, r.ID)
			}
		}
	}
	var collision bool
	if err := s.Store.QueryRow(ctx, `select exists(select from m5_registrations where client_id=any($1))`, legacy).Scan(&collision); err != nil {
		return err
	}
	if collision {
		return registrationConflict
	}
	for _, st := range s.Cfg.M5 {
		tag, e := s.Store.Exec(ctx, `insert into m5_streams(stream,mode,issuer,instance_id,resource,endpoints_hash) values($1,$2,$3,$4,$5,$6)
 on conflict(stream) do update set checked_at=null where m5_streams.endpoints_hash=$6`, st.ID, st.Q["mode"], st.Issuer(), st.Q["instance_id"], st.Q["resource"], st.Endpoints)
		if e != nil || tag.RowsAffected() != 1 {
			return registrationConflict
		}
		if e = s.reserveM5Keys(ctx, st.Keys); e != nil {
			return e
		}
		for _, r := range st.Clients {
			if e = s.Store.QueryRow(ctx, `select exists(select from oauth_clients where id=$1 union all select from trusted_clients where client_id=$1 union all select from write_registrations where client_id=$1)`, r.ID).Scan(&collision); e != nil {
				return e
			}
			if collision {
				return registrationConflict
			}
			active = append(active, r.Route)
			_, e = s.Store.Exec(ctx, `insert into m5_registrations(route,stream,client_id,label,profile,scope,fingerprint,key_ids,enabled)
 values($1,$2,$3,$4,'yaji-read-1','yaji:read',$5,$6,$7)
 on conflict(route) do update set label=$4, fingerprint=$5,key_ids=$6,enabled=$7,
 epoch=m5_registrations.epoch+case when m5_registrations.enabled<>$7 or m5_registrations.fingerprint<>$5 then 1 else 0 end,
 valid_after=case when m5_registrations.enabled<>$7 or m5_registrations.fingerprint<>$5 then clock_timestamp()+interval '2 seconds' else m5_registrations.valid_after end`, r.Route, st.ID, r.ID, r.Label, r.Fingerprint, r.Kids, r.Enabled)
			if e != nil {
				return e
			}
		}
	}
	if _, err := s.Store.Exec(ctx, `update m5_registrations set enabled=false,epoch=epoch+1 where enabled and not(route=any($1))`, active); err != nil {
		return err
	}
	_, err := s.Store.Exec(ctx, `update m5_tokens t set revoked_at=now() from m5_registrations r where t.route=r.route and t.revoked_at is null and (t.epoch<>r.epoch or not r.enabled or r.suspended)`)
	return err
}

// Suspension is persistent and independent of the deployment file.
func (s *Service) SuspendM5(ctx context.Context, route string, off bool) error {
	return s.Store.InTransaction(ctx, func(ctx context.Context) error {
		tag, e := s.Store.Exec(ctx, `update m5_registrations set suspended=$2,epoch=epoch+1,valid_after=clock_timestamp()+interval '2 seconds' where route=$1 and suspended<>$2`, route, off)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return platform.Denied
		}
		if _, e = s.Store.Exec(ctx, `update m5_tokens set revoked_at=now() where route=$1 and revoked_at is null`, route); e != nil {
			return e
		}
		action := "m5.resume"
		if off {
			action = "m5.suspend"
		}
		return auditIdentity(ctx, s.Store, route, action, "m5", true)
	})
}

// A direct-only source needs no Web client, discovery endpoints or login
// secret. Use the same audited, non-transferable binding as direct Web.
func (s *Service) MapM5(ctx context.Context, member, issuer, sub string, bind bool) error {
	for _, st := range s.Cfg.M5 {
		if st.Issuer() != issuer || !st.Direct() || !st.Subject(sub) {
			continue
		}
		for _, r := range st.Clients {
			if bind && !slices.Contains(r.Subjects, sub) {
				continue
			}
			p := &platform.Provider{Registration: platform.Registration{ID: "m5-" + st.ID, Issuer: issuer, Direct: &platform.Pair{}, Subjects: []string{sub}}}
			return s.mapIdentity(ctx, member, p.ID, sub, bind, p)
		}
	}
	return platform.Denied
}
