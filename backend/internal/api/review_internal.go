package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/platform"
)

type doc = platform.Doc

func str(d doc, k string) string { return platform.String(d, k) }
func obj(d doc, k string) doc    { return platform.Nested(d, k) }
func deniedReview(e error) bool {
	return errors.Is(e, platform.Denied) || errors.Is(e, db.ErrNotFound) || errors.Is(e, pgx.ErrNoRows)
}
func (s *Server) ReviewInternal(w *platform.Writer) http.Handler {
	facts := make(chan struct{}, 8)
	events := make(chan struct{}, 4)
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.RequestURI(), w.Prefix)
		if !w.Direct() && !strings.HasPrefix(r.URL.RequestURI(), w.Prefix) && w.Peer(r.TLS, false) {
			s.Auth.Internal(rw, r)
			return
		}
		httpx.SetCache(rw, "no-store", "")
		id := r.Header.Get("X-Request-ID")
		fail := func(status int, code string) { httpx.WriteJSON(rw, status, doc{"error": code, "request_id": id}) }
		if !platform.Reference(id) || len(r.Header.Values("X-Request-ID")) != 1 {
			id = ids.Token(18)
			fail(400, "invalid_request")
			return
		}
		if !w.Peer(r.TLS, path == "review-facts") {
			fail(403, "forbidden")
			return
		}
		if w.Direct() {
			u, _ := url.Parse(w.Receiver)
			if r.Host != u.Host {
				fail(403, "forbidden")
				return
			}
		}
		if r.Method != "POST" || !strings.HasPrefix(r.URL.RequestURI(), w.Prefix) || !platform.JSONHeader(r.Header) {
			fail(400, "invalid_request")
			return
		}
		for _, h := range []string{"Cookie", "Origin", "Authorization", "Idempotency-Key"} {
			if r.Header.Values(h) != nil {
				fail(400, "invalid_request")
				return
			}
		}
		timeout := time.Second
		var slots chan struct{}
		switch path {
		case "review-facts":
			timeout = 4 * time.Second
			slots = facts
		case "identity-events":
			timeout = 2 * time.Second
			slots = events
		case "review-receipt", "delegation-capabilities":
		default:
			fail(400, "invalid_request")
			return
		}
		if slots != nil {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			default:
				fail(503, "temporarily_unavailable")
				return
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		raw, e := io.ReadAll(io.LimitReader(r.Body, 16385))
		d, parse := platform.ParseDoc(raw)
		if e != nil || len(raw) > 16384 || parse != nil {
			fail(400, "invalid_request")
			return
		}
		if w.Direct() || path == "delegation-capabilities" {
			if platform.Hash(platform.Only(d, "profile client_id resource")) != platform.Hash(w.Registration()) {
				fail(403, "forbidden")
				return
			}
		}
		if path != "review-facts" && (d["iss"] != w.Issuer || d["client_id"] != w.ClientID || d["resource"] != w.Resource) {
			fail(403, "forbidden")
			return
		}
		var out doc
		switch path {
		case "delegation-capabilities":
			op := str(d, "operation")
			if !platform.Exact(d, "iss profile client_id resource operation scope") || platform.Operations[op].Tool == "" {
				fail(400, "invalid_request")
				return
			}
			if !w.Supports(op) || d["scope"] != platform.Operations[op].Scope {
				fail(403, "forbidden")
				return
			}
			out = d
		case "identity-events":
			if !w.Direct() {
				fail(403, "forbidden")
				return
			}
			out, e = s.Auth.WriteEvent(ctx, w, d)
		case "review-receipt":
			keys := "iss sub client_id resource previous_key constraints"
			if w.Direct() {
				keys += " profile"
			}
			c := obj(d, "constraints")
			first := platform.First(c)
			if !platform.Exact(d, keys) || !platform.ValidConstraints(c) || obj(c, "target")["operation_id"] == nil || d["previous_key"] != platform.BusinessKey(str(c, "decision_id"), str(first, "operation")) {
				fail(400, "invalid_request")
				return
			}
			if !w.Supports(str(c, "operation")) || !w.Allows(str(d, "sub")) {
				fail(403, "forbidden")
				return
			}
			e = s.Store.WithReadOnlySnapshot(ctx, func(ctx context.Context) error {
				_, err := s.reviewParent(ctx, &auth.WriteGrant{Writer: w, Constraints: c, Claims: d}, false)
				return err
			})
			out = doc{"checked_at": time.Now().Unix(), "active": e == nil}
			if e == nil {
				out["request_hash"] = platform.Hash(d)
			} else if deniedReview(e) {
				e = nil
			}
		case "review-facts":
			keys := "decision_id operation target revision? kind"
			if w.Direct() {
				keys += " profile client_id resource"
			}
			if d["kind"] == "result" {
				keys += " idempotency_key operation_id?"
				if !validBusinessKey(str(d, "idempotency_key")) || d["operation_id"] != nil && !platform.ValidID("operation_id", str(d, "operation_id")) {
					fail(400, "invalid_request")
					return
				}
			} else if d["kind"] != "preview" {
				fail(400, "invalid_request")
				return
			}
			if !platform.Exact(d, keys) || !platform.ValidSelection(d, true) {
				fail(400, "invalid_request")
				return
			}
			if !w.Supports(str(d, "operation")) {
				fail(403, "forbidden")
				return
			}
			in := platform.Only(d, "decision_id operation target revision profile client_id resource")
			var claims doc
			claims, e = w.Review(ctx, in)
			if e == nil {
				g := &auth.WriteGrant{Writer: w, Claims: claims, Constraints: in}
				e = s.Store.WithReadOnlySnapshot(ctx, func(ctx context.Context) error {
					if err := s.Auth.WriteMember(ctx, g, false, false); err != nil {
						return err
					}
					if d["kind"] == "result" {
						var err error
						out, err = s.reviewResult(ctx, g, str(d, "idempotency_key"), str(d, "operation_id"))
						if time.Now().Unix() >= platform.Int(claims, "decision_expires_at") {
							return platform.Denied
						}
						return err
					}
					basis, err := s.reviewBasis(ctx, g)
					if err != nil {
						return err
					}
					member := ""
					if g.Actor != nil {
						member = g.Actor.ID()
					}
					out = doc{"member_id": member, "basis": basis}
					if len(mustJSON(out)) >= 16384 || time.Now().Unix() >= platform.Int(claims, "decision_expires_at") {
						return platform.Denied
					}
					return nil
				})
			}
		}
		switch {
		case errors.Is(e, auth.ErrWriteEvent):
			fail(400, "invalid_request")
		case errors.Is(e, auth.ErrWriteConflict):
			fail(409, "conflict")
		case deniedReview(e):
			fail(403, "access_denied")
		case e != nil || ctx.Err() != nil:
			fail(503, "temporarily_unavailable")
		default:
			httpx.WriteJSON(rw, 200, out)
		}
	})
}
