package auth

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"yaji/internal/ids"
	"yaji/internal/platform"
)

const m5Ready = `not blocked and received=head and coalesce(checked_at>clock_timestamp()-interval '125 seconds',false)`

func (s *Service) M5Internal(st *platform.M5Stream) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		fail := func(status int, code string) {
			platform.M5JSON(w, status, platform.Doc{"error": code, "request_id": id})
		}
		if len(r.Header.Values("X-Request-ID")) != 1 || !platform.Reference(id) {
			id = ids.Token(18)
			fail(400, "invalid_request")
			return
		}
		if !st.Peer(r.TLS) || "https://"+r.Host != st.Internal {
			fail(403, "forbidden")
			return
		}
		for name := range r.Header {
			if strings.HasPrefix(strings.ToLower(name), "x-forwarded-") {
				fail(400, "invalid_request")
				return
			}
		}
		if len(r.TransferEncoding) != 0 || r.Method != "POST" || !platform.M5Headers(r.Header, "application/json") || r.Header.Values("Authorization") != nil || r.Header.Values("Forwarded") != nil {
			fail(400, "invalid_request")
			return
		}
		if r.URL.RequestURI() != platform.M5Prefix+"capabilities" && r.URL.RequestURI() != platform.M5Prefix+"events" {
			fail(400, "invalid_request")
			return
		}
		timeout := 2 * time.Second
		if r.URL.RequestURI() == platform.M5Prefix+"capabilities" {
			timeout = time.Second
		}
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(timeout))
		b, e := io.ReadAll(io.LimitReader(r.Body, 16385))
		d, err := platform.ParseDoc(b)
		if e != nil || err != nil || len(b) > 16384 {
			fail(400, "invalid_request")
			return
		}
		if r.URL.RequestURI() == platform.M5Prefix+"events" && !platform.Exact(d, platform.M5Q+" seq event_id jti type") {
			fail(400, "invalid_request")
			return
		}
		if r.URL.RequestURI() == platform.M5Prefix+"capabilities" && !platform.Exact(d, platform.M5T) {
			fail(400, "invalid_request")
			return
		}
		if platform.Hash(platform.Only(d, platform.M5Q)) != st.ID {
			fail(403, "forbidden")
			return
		}
		switch r.URL.RequestURI() {
		case platform.M5Prefix + "capabilities":
			client := st.Clients[platform.String(d, "client_id")]
			if client == nil || !client.Enabled || client.Route != platform.Hash(d) {
				fail(403, "forbidden")
				return
			}
			var allowed bool
			if e = s.Store.QueryRow(ctx, `select exists(select from m5_registrations r join m5_streams s using(stream) where route=$1 and fingerprint=$2 and enabled and not suspended and valid_after<=clock_timestamp() and not blocked and received=head)`, client.Route, client.Fingerprint).Scan(&allowed); e != nil {
				fail(503, "temporarily_unavailable")
				return
			}
			if !allowed {
				fail(403, "access_denied")
				return
			}
			platform.M5JSON(w, 200, d)
		case platform.M5Prefix + "events":
			seq, event, jti := platform.Int(d, "seq"), platform.String(d, "event_id"), platform.String(d, "jti")
			if d["type"] != "grant.revoked" || seq < 1 || len(event) < 22 || !platform.Reference(event) || len(jti) < 22 || !platform.Reference(jti) {
				fail(400, "invalid_request")
				return
			}
			result, err := s.m5Event(ctx, st, seq, event, HashToken(jti))
			if errors.Is(err, platform.M5Conflict) {
				fail(409, "idempotency_conflict")
				return
			}
			if err != nil {
				fail(503, "temporarily_unavailable")
				return
			}
			platform.M5JSON(w, 200, platform.Doc{"result": result, "event_id": event, "seq": seq})
		default:
			fail(400, "invalid_request")
		}
	})
}

func (s *Service) m5Event(ctx context.Context, st *platform.M5Stream, seq int64, id, jti string) (string, error) {
	result := "applied"
	var conflict, gap bool
	err := s.Store.InTransaction(ctx, func(ctx context.Context) error {
		var received, head int64
		if e := s.Store.QueryRow(ctx, `select received,head from m5_streams where stream=$1 for update`, st.ID).Scan(&received, &head); e != nil {
			return e
		}
		tag, e := s.Store.Exec(ctx, `insert into m5_events(stream,seq,event_id,jti_hash) values($1,$2,$3,$4) on conflict do nothing`, st.ID, seq, id, jti)
		if e != nil {
			return e
		}
		if tag.RowsAffected() == 0 {
			if e = s.Store.QueryRow(ctx, `select not exists(select from m5_events where stream=$1 and seq=$2 and event_id=$3 and jti_hash=$4)`, st.ID, seq, id, jti).Scan(&conflict); e != nil {
				return e
			}
			if conflict {
				_, e = s.Store.Exec(ctx, `update m5_streams set blocked=true where stream=$1`, st.ID)
			}
			result = "duplicate"
			return e
		}
		if _, e = s.Store.Exec(ctx, `update m5_tokens set revoked_at=now() where stream=$1 and jti_hash=$2 and revoked_at is null`, st.ID, jti); e != nil {
			return e
		}
		head = max(head, seq)
		if seq == received+1 {
			if e = s.Store.QueryRow(ctx, `select coalesce(min(n) filter(where n<>seq)-1,max(seq)) from
   (select seq,$2::bigint+row_number() over(order by seq) n from m5_events where stream=$1 and seq>$2) t`, st.ID, received).Scan(&received); e != nil {
				return e
			}
		}
		gap = received < head
		_, e = s.Store.Exec(ctx, `update m5_streams set received=$2,head=$3,checked_at=case when $2::bigint<$3 then null else checked_at end where stream=$1`, st.ID, received, head)
		return e
	})
	if err != nil {
		return "", err
	}
	if conflict {
		return "", platform.M5Conflict
	}
	if gap {
		select {
		case st.Wake <- struct{}{}:
		default:
		}
	}
	return result, nil
}

func (s *Service) CheckM5Head(ctx context.Context, st *platform.M5Stream) error {
	select {
	case st.Checking <- struct{}{}:
		defer func() { <-st.Checking }()
	case <-ctx.Done():
		return ctx.Err()
	}
	var after, head int64
	if e := s.Store.QueryRow(ctx, `select received,head from m5_streams where stream=$1`, st.ID).Scan(&after, &head); e != nil {
		return e
	}
	n, e := st.Head(ctx, after)
	if e != nil {
		_, _ = s.Store.Exec(ctx, `update m5_streams set checked_at=null,attempted_at=clock_timestamp(),blocked=blocked or $2 where stream=$1`, st.ID, errors.Is(e, platform.M5Conflict))
		return platform.Unavailable
	}
	// Only compare with the high water mark captured before the call. Delivery
	// may have advanced it while the authority's response was in flight.
	var ready bool
	if e = s.Store.QueryRow(ctx, `update m5_streams set blocked=blocked or $2::bigint<$3,head=greatest(head,$2),
 attempted_at=clock_timestamp(),checked_at=case when received=greatest(head,$2) then clock_timestamp() end
 where stream=$1 returning `+m5Ready, st.ID, n, head).Scan(&ready); e != nil {
		return e
	}
	if !ready {
		return platform.Unavailable
	}
	return nil
}
func (s *Service) ReconcileM5(ctx context.Context, st *platform.M5Stream) {
	retry := time.Second
	for ctx.Err() == nil {
		delay := time.Minute
		if s.CheckM5Head(ctx, st) != nil {
			delay = retry
			retry = min(retry*2, time.Minute)
		} else {
			retry = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-st.Wake:
		case <-time.After(delay):
		}
	}
}
