package auth

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"yaji/internal/httpx"
	"yaji/internal/platform"
)

type event struct {
	ID      string `json:"event_id"`
	Type    string `json:"type"`
	At      int64  `json:"occurred_at"`
	Issuer  string `json:"iss"`
	Sub     string `json:"sub"`
	Version int64  `json:"subject_version"`
	SID     string `json:"platform_sid"`
	Status  string `json:"status"`
	Reason  string `json:"reason"`
}

func (e event) valid(issuer string, fields map[string]json.RawMessage) bool {
	if e.Issuer != issuer || !platform.Subject(e.Sub) || e.Version < 1 || e.At <= 0 || strings.TrimSpace(e.ID) == "" || fields["login_sid"] != nil {
		return false
	}
	switch e.Type {
	case "session.revoked":
		return strings.TrimSpace(e.SID) != "" && fields["status"] == nil && (e.Reason == "logout" || e.Reason == "switch" || e.Reason == "revoked")
	case "subject.changed":
		if (e.Reason == "password_reset" || e.Reason == "password_changed") && e.Status == "suspended" {
			return fields["platform_sid"] == nil
		}
		return fields["platform_sid"] == nil && e.Status != "" && map[string]string{"password_reset": "active", "password_changed": "active", "reactivated": "active", "suspended": "suspended", "deleted": "deleted"}[e.Reason] == e.Status
	}
	return false
}

var requestID = regexp.MustCompile("^[a-zA-Z0-9._~-]{1,128}$")

func (s *Service) Internal(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	httpx.SetCache(w, "no-store", "")
	id := r.Header.Get("X-Request-ID")
	fail := func(code int, msg string) {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": msg, "request_id": id})
	}
	if !requestID.MatchString(id) || len(r.Header.Values("X-Request-ID")) != 1 {
		id = "invalid"
		fail(400, "invalid_request")
		return
	}
	path := r.URL.RequestURI()
	if r.Method != "POST" || (path != "/internal/v1/identity-events" && path != platform.CapabilityPath) ||
		r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.Header.Values("Origin")) != 0 {
		fail(403, "forbidden")
		return
	}
	if len(r.Header.Values("Content-Type")) != 1 || strings.Split(r.Header.Get("Content-Type"), ";")[0] != "application/json" {
		fail(400, "invalid_request")
		return
	}
	if path == platform.CapabilityPath {
		var cap platform.Capability
		if r.Header.Values("Cookie") != nil || r.Header.Values("Authorization") != nil ||
			platform.ClosedObject(r.Body, &cap, "iss", "client_id", "resource", "profile") != nil ||
			cap.Issuer == "" || cap.ClientID == "" || cap.Resource == "" || cap.Profile == "" {
			fail(400, "invalid_request")
			return
		}
		if !s.Cfg.Platform.Supports(cap) || cap.Resource != s.MCPResource() {
			fail(403, "forbidden")
			return
		}
		_ = json.NewEncoder(w).Encode(cap)
		return
	}
	var e event
	fields, raw, err := platform.Object(r.Body, &e)
	if err != nil || !e.valid(s.Cfg.Platform.Issuer, fields) {
		fail(400, "invalid_request")
		return
	}
	result, err := s.apply(r.Context(), e, HashToken(string(raw)))
	if errors.Is(err, conflict) {
		slog.Error("oiam 事件内容冲突", "request_id", id)
		fail(409, "idempotency_conflict")
		return
	}
	if err != nil {
		fail(503, "temporarily_unavailable")
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"event_id": e.ID, "result": result})
}

var conflict = errors.New("event conflict")

// Serialize issuance and event delivery even before first provisioning.
func (s *Service) lock(ctx context.Context, iss, sub string) error {
	_, err := s.Store.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended($1,0))`, iss+"|"+sub)
	return err
}

func (s *Service) apply(ctx context.Context, e event, digest string) (string, error) {
	result := "applied"
	err := s.Store.InTransaction(ctx, func(ctx context.Context) error {
		var legacy bool
		if err := s.Store.QueryRow(ctx, `select exists(select from identity_events where issuer='' and event_id=$1 and digest=$2)`, e.ID, digest).Scan(&legacy); err != nil {
			return err
		}
		if legacy {
			result = "duplicate"
			return nil
		}
		tag, err := s.Store.Exec(ctx, `insert into identity_events(event_id,digest,issuer) values($1,$2,$3) on conflict do nothing`, e.ID, digest, e.Issuer)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var old string
			if err = s.Store.QueryRow(ctx, `select digest from identity_events where event_id=$1 and issuer=$2`, e.ID, e.Issuer).Scan(&old); err != nil {
				return err
			}
			if old != digest {
				return conflict
			}
			result = "duplicate"
			return nil
		}
		if err = s.lock(ctx, e.Issuer, e.Sub); err != nil {
			return err
		}
		if e.Type == "session.revoked" {
			_, err = s.Store.Exec(ctx, `insert into revoked_platform_sessions values($1,$2,$3) on conflict do nothing`, e.Issuer, e.Sub, e.SID)
			if err != nil {
				return err
			}
			return s.revoke(ctx, e.Issuer, e.Sub, e.SID, 0)
		}
		var version int64
		var status string
		var pending bool
		err = s.Store.QueryRow(ctx, `select coalesce(max(version),0),coalesce(max(status),''),coalesce(bool_or(reconcile),false) from platform_subjects where issuer=$1 and subject=$2`, e.Issuer, e.Sub).Scan(&version, &status, &pending)
		if err != nil {
			return err
		}
		if version > e.Version || version == e.Version && status == e.Status || status == "deleted" {
			result = "stale"
			return nil
		}
		pending = pending || version == e.Version || e.Version > version+1
		_, err = s.Store.Exec(ctx, `insert into platform_subjects values($1,$2,$3,$4,$5) on conflict(issuer,subject) do update set version=excluded.version,status=excluded.status,reconcile=excluded.reconcile`, e.Issuer, e.Sub, e.Version, e.Status, pending)
		if err != nil {
			return err
		}
		cutoff := e.Version
		if e.Status != "active" || version == e.Version {
			cutoff = 0
		}
		return s.revoke(ctx, e.Issuer, e.Sub, "", cutoff)
	})
	return result, err
}

func (s *Service) revoke(ctx context.Context, iss, sub, sid string, cutoff int64) error {
	if _, err := s.Store.Exec(ctx, `update write_tokens set revoked_at=now() where revoked_at is null and claims->>'iss'=$1 and claims->>'sub'=$2 and ($3='' or claims->>'platform_sid'=$3) and ($4::bigint=0 or (claims->>'subject_version')::bigint<$4)`, iss, sub, sid, cutoff); err != nil {
		return err
	}
	for _, q := range []string{
		`update sessions set revoked_at=now() where revoked_at is null and ($3='' or platform_sid=$3)`,
		`update oauth_tokens set revoked_at=now() where revoked_at is null and ($3='' or platform_sid=$3)`,
		`update delegation_tokens set revoked_at=now() where revoked_at is null and ($3='' or platform_sid=$3)`,
		`update oauth_codes set consumed_at=now() where consumed_at is null and $3=''`,
	} {
		if _, err := s.Store.Exec(ctx, q+` and ($4::bigint=0 or subject_version<$4) and identity_id in(select id from user_identities where source='oiam' and issuer=$1 and subject=$2)`, iss, sub, sid, cutoff); err != nil {
			return err
		}
	}
	return nil
}

// Pending subjects stay blocked through outages. An inactive unversioned
// response does not reveal a version, so leave the job queued until active.
func (s *Service) Reconcile(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		s.sweep(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (s *Service) sweep(ctx context.Context) {
	for _, q := range []string{"delete from oidc_transactions where expires_at<=now()", "delete from oauth_decisions where expires_at<=now()",
		"delete from m5_tokens where expires_at<=now()", "delete from write_tokens where expires_at<=now()", "delete from delegation_tokens where expires_at<=now()", "delete from delegation_proofs where expires_at<=now()"} {
		if _, e := s.Store.Exec(ctx, q); e != nil {
			slog.Warn("登录事务清理失败")
		}
	}
	if s.Cfg.Platform == nil {
		return
	}
	rows, err := s.Store.Pool.Query(ctx, `select subject::text from platform_subjects where issuer=$1 and reconcile and status<>'deleted' order by random() limit 100`, s.Cfg.Platform.Issuer)
	if err != nil {
		return
	}
	var subs []string
	for rows.Next() {
		var sub string
		if rows.Scan(&sub) == nil {
			subs = append(subs, sub)
		}
	}
	rows.Close()
	for _, sub := range subs {
		b := platform.Binding{Issuer: s.Cfg.Platform.Issuer, Sub: sub, Application: "yaji", Mode: "subject"}
		st, e := s.Cfg.Platform.Check(ctx, b)
		if e != nil {
			continue
		}
		if err = s.Store.InTransaction(ctx, func(ctx context.Context) error {
			if e := s.lock(ctx, b.Issuer, sub); e != nil {
				return e
			}
			tag, e := s.Store.Exec(ctx, `update platform_subjects set reconcile=false,status='active',version=$3 where issuer=$1 and subject=$2 and version<=$3 and reconcile and status<>'deleted'`, b.Issuer, sub, st.Version)
			if e != nil || tag.RowsAffected() == 0 {
				return e
			}
			return s.revoke(ctx, b.Issuer, sub, "", st.Version)
		}); err != nil {
			slog.Warn("平台主体对账失败")
		}
	}
}
