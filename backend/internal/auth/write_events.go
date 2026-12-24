package auth

import (
	"context"
	"errors"
	"time"
	"yaji/internal/platform"
)

var ErrWriteConflict = errors.New("写事件流冲突")
var ErrWriteEvent = errors.New("写事件无效")

func (s *Service) WriteEvent(ctx context.Context, w *platform.Writer, d platform.Doc) (platform.Doc, error) {
	kind := platform.String(d, "type")
	field := map[string]string{"login.revoked": "login_sid", "subject.changed": "subject_version", "policy.changed": "policy_version", "delegation.changed": "generation", "family.changed": "family_generation", "issuer.restarted": "issuer_epoch"}[kind]
	sub := platform.String(d, "sub")
	seq := platform.Int(d, "seq")
	id := platform.String(d, "event_id")
	extra := field
	ref := ""
	value := platform.Int(d, field)
	switch kind {
	case "family.changed":
		extra += " family"
		ref = platform.String(d, "family")
		switch ref {
		case "draft", "community", "publish", "share":
		default:
			return nil, ErrWriteEvent
		}
	case "login.revoked":
		ref = platform.String(d, field)
		if !platform.Reference(ref) || len(ref) < 22 {
			return nil, ErrWriteEvent
		}
		value = 1
	case "issuer.restarted":
		sub = ""
	}
	if !w.Direct() || field == "" || !platform.Exact(d, "iss sub profile resource client_id seq event_id occurred_at type "+extra) || !platform.Opaque(platform.String(d, "sub")) || seq < 1 || !platform.Reference(id) || value < 1 || platform.Int(d, "occurred_at") < 1 {
		return nil, ErrWriteEvent
	}
	result := "applied"
	conflict, gap := false, false
	e := s.Store.InTransaction(ctx, func(ctx context.Context) error {
		var received, head int64
		if e := s.Store.QueryRow(ctx, `select received,head from write_registrations where route=$1 for update`, w.Route).Scan(&received, &head); e != nil {
			return e
		}
		digest := platform.Hash(d)
		tag, e := s.Store.Exec(ctx, `insert into write_events values($1,$2,$3,$4) on conflict do nothing`, w.Route, seq, id, digest)
		if e != nil {
			return e
		}
		if tag.RowsAffected() == 0 {
			if e = s.Store.QueryRow(ctx, `select not exists(select from write_events where route=$1 and seq=$2 and event_id=$3 and digest=$4)`, w.Route, seq, id, digest).Scan(&conflict); e != nil {
				return e
			}
			if conflict {
				_, e = s.Store.Exec(ctx, `update write_registrations set blocked=true where route=$1`, w.Route)
			}
			result = "duplicate"
			return e
		}
		if _, e = s.Store.Exec(ctx, `insert into write_floors values($1,$2,$3,$4,$5) on conflict(route,subject,dimension,reference) do update set value=greatest(write_floors.value,excluded.value)`, w.Route, sub, kind, ref, value); e != nil {
			return e
		}
		if _, e = s.Store.Exec(ctx, `update write_tokens set revoked_at=now() where route=$1 and revoked_at is null and ($2='' or claims->>'sub'=$2) and
 case when $3='login_sid' then claims->>'login_sid'=$4 else (claims->>$3)::bigint<$5 and ($3<>'family_generation' or split_part(claims#>>'{constraints,operation}','.',1)=$4) end`, w.Route, sub, field, ref, value); e != nil {
			return e
		}
		head = max(seq, head)
		if seq == received+1 {
			if e = s.Store.QueryRow(ctx, `select coalesce(min(n) filter(where seq<>n),$3::bigint+1)-1 from (select seq,$2::bigint+row_number() over(order by seq) n from write_events where route=$1 and seq>$2) a`, w.Route, received, head).Scan(&received); e != nil {
				return e
			}

		}
		gap = received < head
		_, e = s.Store.Exec(ctx, `update write_registrations set received=$2,head=$3 where route=$1`, w.Route, received, head)
		return e
	})
	if e != nil {
		return nil, e
	}
	if conflict {
		return nil, ErrWriteConflict
	}
	if gap {
		select {
		case w.Gap <- struct{}{}:
		default:
		}
	}
	return platform.Doc{"event_id": id, "seq": seq, "result": result}, nil
}
func (s *Service) CheckWriteHead(ctx context.Context, w *platform.Writer) error {
	var after, head int64
	if e := s.Store.QueryRow(ctx, `select received,head from write_registrations where route=$1`, w.Route).Scan(&after, &head); e != nil {
		return e
	}
	n, e := w.Head(ctx, after)
	if e != nil {
		_, _ = s.Store.Exec(ctx, `update write_registrations set checked_at=null where route=$1`, w.Route)
		return e
	}
	_, e = s.Store.Exec(ctx, `update write_registrations set blocked=blocked or $2::bigint<$3,checked_at=clock_timestamp(),head=greatest(head,$2) where route=$1`, w.Route, n, head)
	return e
}
func (s *Service) ReconcileWrites(ctx context.Context, w *platform.Writer) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		_ = s.CheckWriteHead(ctx, w)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-w.Gap:
		}
	}
}
