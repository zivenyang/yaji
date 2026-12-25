package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/platform"
)

func directAllowed(ctx context.Context, q db.Queryer, b platform.Binding, client, resource string, generation int64, lock bool) error {
	query := `select received=head and not blocked and coalesce(checked_at>now()-interval '125 seconds',false) from direct_streams where issuer=$1`
	if lock {
		query += " for share"
	}
	var ok bool
	if err := q.QueryRow(ctx, query, b.Issuer).Scan(&ok); err != nil || !ok {
		return platform.Unavailable
	}
	err := q.QueryRow(ctx, `select not exists(select from direct_floors where issuer=$1 and subject=$2 and
 ((dimension='login.revoked' and reference=$3) or (dimension='subject.changed' and value>$4)
 or (dimension='policy.changed' and value>$5) or (dimension='delegation.changed' and reference=$6 and value>$7)))`, b.Issuer, b.Sub, b.SID, b.Version, b.Policy, client+"|"+resource, generation).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return platform.Denied
	}
	return nil
}

type directEvent struct {
	Profile    string `json:"profile"`
	Issuer     string `json:"iss"`
	ID         string `json:"event_id"`
	Seq        int64  `json:"seq"`
	At         int64  `json:"occurred_at"`
	Sub        string `json:"sub"`
	Type       string `json:"type"`
	SID        string `json:"login_sid"`
	Version    int64  `json:"subject_version"`
	Policy     int64  `json:"policy_version"`
	Client     string `json:"client_id"`
	Resource   string `json:"resource"`
	Generation int64  `json:"generation"`
}

func (s *Service) DirectEvents(p *platform.Provider) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.SetCache(w, "no-store", "")
		fail := func(status int, code string) { httpx.WriteJSON(w, status, map[string]string{"error": code}) }
		if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || p.ServerTLS.VerifyConnection(*r.TLS) != nil || r.Method != "POST" || "https://"+r.Host+r.URL.RequestURI() != p.Direct.Events || len(r.Header.Values("Origin"))+len(r.Header.Values("Cookie"))+len(r.Header.Values("Authorization")) != 0 {
			fail(403, "forbidden")
			return
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, 16385))
		var e directEvent
		invalid := func() { fail(400, "invalid_request") }
		if err != nil || len(r.Header.Values("X-Request-ID")) != 1 || !platform.Reference(r.Header.Get("X-Request-ID")) || len(r.Header.Values("Content-Type")) != 1 || strings.Split(r.Header.Get("Content-Type"), ";")[0] != "application/json" || json.Unmarshal(raw, &e) != nil {
			invalid()
			return
		}
		fields := []string{"profile", "iss", "event_id", "seq", "occurred_at", "sub", "type"}
		ref, value := "", int64(1)
		switch e.Type {
		case "login.revoked":
			fields = append(fields, "login_sid")
			ref = e.SID
			if !platform.Reference(ref) {
				invalid()
				return
			}
		case "subject.changed":
			fields = append(fields, "subject_version")
			value = e.Version
		case "policy.changed":
			fields = append(fields, "policy_version")
			value = e.Policy
		case "delegation.changed":
			fields = append(fields, "client_id", "resource", "generation")
			ref = e.Client + "|" + e.Resource
			value = e.Generation
			if !platform.Reference(e.Client) || e.Resource != s.MCPResource() {
				invalid()
				return
			}
		default:
			invalid()
			return
		}
		if platform.ClosedObject(bytes.NewReader(raw), &e, fields...) != nil || e.Profile != platform.DirectProfile || e.Issuer != p.Issuer || !platform.Reference(e.ID) || !platform.Opaque(e.Sub) || e.At < 1 || e.At > time.Now().Unix()+2 || e.Seq < 1 || e.Seq > platform.MaxInteger || value < 1 || value > platform.MaxInteger {
			invalid()
			return
		}
		canonical, _ := json.Marshal(e)
		result, gap, err := s.receiveDirect(r.Context(), e, HashToken(string(canonical)), ref, value)
		if err != nil {
			fail(503, "temporarily_unavailable")
			return
		}
		if result == "conflict" {
			slog.Error("直连事件序号或内容冲突，已阻断该来源")
			fail(409, "conflict")
			return
		}
		if gap {
			s.reconcileDirect(r.Context(), p)
		}
		httpx.WriteJSON(w, 200, map[string]any{"event_id": e.ID, "seq": e.Seq, "result": result})
	})
}
func (s *Service) receiveDirect(ctx context.Context, e directEvent, digest, ref string, value int64) (string, bool, error) {
	result := "applied"
	gap := false
	err := s.Store.InTransaction(ctx, func(ctx context.Context) error {
		if err := s.lock(ctx, e.Issuer, e.Sub); err != nil {
			return err
		}
		var after, head int64
		if err := s.Store.QueryRow(ctx, `select received,head from direct_streams where issuer=$1 for update`, e.Issuer).Scan(&after, &head); err != nil {
			return err
		}
		var old string
		err := s.Store.QueryRow(ctx, `select digest from direct_events where issuer=$1 and (seq=$2 or event_id=$3)`, e.Issuer, e.Seq, e.ID).Scan(&old)
		if err == nil {
			if digest == old {
				result = "duplicate"
				return nil
			}
			result = "conflict"
			_, err = s.Store.Exec(ctx, `update direct_streams set blocked=true where issuer=$1`, e.Issuer)
			return err
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if _, err = s.Store.Exec(ctx, `insert into direct_events values($1,$2,$3,$4)`, e.Issuer, e.Seq, e.ID, digest); err != nil {
			return err
		}
		if _, err = s.Store.Exec(ctx, `insert into direct_floors values($1,$2,$3,$4,$5) on conflict(issuer,subject,dimension,reference) do update set value=greatest(direct_floors.value,excluded.value)`, e.Issuer, e.Sub, e.Type, ref, value); err != nil {
			return err
		}
		for _, table := range []string{"sessions", "oauth_codes", "oauth_tokens", "delegation_tokens"} {
			column, filter, param := "revoked_at", "subject_version<$3", any(value)
			if table == "oauth_codes" {
				column = "consumed_at"
			}
			switch e.Type {
			case "login.revoked":
				if table != "sessions" && table != "delegation_tokens" {
					continue
				}
				filter, param = "login_sid=$3", ref
			case "policy.changed":
				filter = "policy_version<$3"
			case "delegation.changed":
				if table != "delegation_tokens" {
					continue
				}
				filter = "generation<$3 and client_id||'|'||resource=$4"
			}
			args := []any{e.Issuer, e.Sub, param}
			if e.Type == "delegation.changed" {
				args = append(args, ref)
			}
			if _, err = s.Store.Exec(ctx, "update "+table+" set "+column+"=now() where "+column+` is null and identity_id in(select id from user_identities where source='direct' and issuer=$1 and subject=$2) and `+filter, args...); err != nil {
				return err
			}
		}
		head = max(head, e.Seq)
		if e.Seq == after+1 {
			err = s.Store.QueryRow(ctx, `select coalesce(min(seq),$3) from (select seq,lead(seq,1,$3::bigint+1) over(order by seq) as following from direct_events where issuer=$1 and seq>$2) t where following<>seq+1`, e.Issuer, after, head).Scan(&after)
			if err != nil {
				return err
			}
		}
		gap = after < head
		_, err = s.Store.Exec(ctx, `update direct_streams set received=$2,head=$3 where issuer=$1`, e.Issuer, after, head)
		return err
	})
	return result, gap, err
}
func (s *Service) reconcileDirect(ctx context.Context, p *platform.Provider) {
	var after, old int64
	if s.Store.QueryRow(ctx, `select received,head from direct_streams where issuer=$1`, p.Issuer).Scan(&after, &old) != nil {
		return
	}
	head, e := p.Head(ctx, after)
	if e != nil {
		_, _ = s.Store.Exec(ctx, `update direct_streams set checked_at=null where issuer=$1`, p.Issuer)
		return
	}
	if head < old {
		slog.Error("直连来源水位回退，已阻断该来源")
	}
	_, _ = s.Store.Exec(ctx, `update direct_streams set head=greatest(head,$2),blocked=blocked or $2<$3,checked_at=clock_timestamp() where issuer=$1`, p.Issuer, head, old)
}
func (s *Service) ReconcileDirect(ctx context.Context, p *platform.Provider) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		s.reconcileDirect(ctx, p)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
