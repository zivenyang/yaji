package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"yaji/internal/db"
	"yaji/internal/httpx"
)

type idemRequest struct {
	principal, route, key, hash string
}

type idemResult struct {
	RequestHash  string     `db:"request_hash"`
	StatusCode   *int       `db:"status_code"`
	ContentType  *string    `db:"content_type"`
	Body         *string    `db:"response_body"`
	OperationID  *string    `db:"operation_id"`
	ProcessingAt *time.Time `db:"processing_at"`
}

var errUncommitted = errors.New("uncommitted operation")

// The lock covers execution, not just the claim. No reservation from this path
// survives a rollback. Use a try-lock so a concurrent retry does not run the
// handler or wait for an external upload/import. Hash collisions only cause a
// transient processing response, never cross-request replay.
func (s *Server) runIdempotent(ctx context.Context, req idemRequest, run func(context.Context) (int, string, string, string)) (replay *idemResult, err error) {
	err = s.Store.InTransaction(ctx, func(ctx context.Context) error {
		var locked bool
		if err := s.Store.QueryRow(ctx, `select pg_try_advisory_xact_lock(hashtextextended(jsonb_build_array($1::text,$2::text,$3::text)::text, 0))`,
			req.principal, req.route, req.key).Scan(&locked); err != nil {
			return err
		}
		if !locked {
			return httpx.Err(http.StatusConflict, "processing", "相同幂等键正在处理中，请使用原键重试")
		}
		rec, err := db.One[idemResult](ctx, s.Store, `select request_hash, status_code, content_type, response_body, operation_id, processing_at
			from idempotency_keys where principal=$1 and route=$2 and key=$3`, req.principal, req.route, req.key)
		if err == nil {
			if rec.RequestHash != req.hash {
				return httpx.Err(http.StatusConflict, "idempotency_conflict", "同一幂等键提交了不同参数")
			}
			if rec.Body == nil || rec.StatusCode == nil {
				// Pre-upgrade rows were not atomic. Never infer that no side effect
				// occurred just because the lease expired or the response is empty.
				if rec.ProcessingAt != nil && time.Since(*rec.ProcessingAt) < 5*time.Minute {
					return httpx.Err(http.StatusConflict, "processing", "旧幂等记录仍在处理期内，请使用原键查询")
				}
				details := map[string]any{}
				if rec.OperationID != nil {
					details["originalOperationId"] = *rec.OperationID
				}
				return httpx.ErrDetails(http.StatusConflict, "outcome_unknown", "旧幂等记录缺少结果；先核对原操作和审计，不自动补做", details)
			}
			replay = rec
			return nil
		}
		if !errors.Is(err, db.ErrNotFound) {
			return err
		}
		status, ct, body, op := run(ctx)
		if status >= 500 {
			return errUncommitted
		}
		_, err = s.Store.Exec(ctx, `insert into idempotency_keys
			(principal, route, key, request_hash, status_code, content_type, response_body, operation_id, created_at)
			values($1,$2,$3,$4,$5,$6,$7,nullif($8,''),now())`, req.principal, req.route, req.key, req.hash, status, ct, body, op)
		return err
	})
	return replay, err
}

func (s *Server) idempotencyMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
		if key == "" || !isWritePath(r) {
			next.ServeHTTP(w, r)
			return
		}
		// Byte endpoints authenticate the specific grant on every call. They do
		// not replay a previously authorized PUT via the generic result cache.
		if r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/api/transfers/uploads/") {
			next.ServeHTTP(w, r)
			return
		}
		if len(key) < 8 || len(key) > 128 {
			httpx.WriteError(w, r, httpx.Err(http.StatusBadRequest, "invalid", "Idempotency-Key 长度必须为 8–128"))
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, httpx.MaxUploadBody+1))
		if err != nil || int64(len(body)) > httpx.MaxUploadBody {
			if err == nil {
				httpx.WriteError(w, r, httpx.Err(http.StatusRequestEntityTooLarge, "invalid", "请求体超过上限"))
			} else {
				httpx.WriteError(w, r, s.invalid("读取请求体失败"))
			}
			return
		}
		_ = r.Body.Close()
		r.Body = io.NopCloser(bytes.NewReader(body))
		r.ContentLength = int64(len(body))
		hash := sha256.Sum256(body)
		principal := "anon:" + shortHash(clientIP(r))
		if a := s.actor(r); a != nil {
			principal = "user:" + a.User.ID
		}
		req := idemRequest{principal, r.Method + " " + r.URL.Path, key, hex.EncodeToString(hash[:])}
		var rec *httptest.ResponseRecorder
		var pattern string
		replay, err := s.runIdempotent(r.Context(), req, func(ctx context.Context) (int, string, string, string) {
			rec = httptest.NewRecorder()
			inner := r.WithContext(ctx)
			next.ServeHTTP(rec, inner)
			pattern = inner.Pattern
			return rec.Code, rec.Header().Get("Content-Type"), rec.Body.String(), rec.Header().Get("X-Operation-Id")
		})
		if err != nil {
			var ae *httpx.APIError
			if !errors.As(err, &ae) {
				// The commit may have succeeded even if the connection to PG broke.
				// The same key is the only safe retry in either case.
				s.logger.Error("幂等事务未确认", "requestId", httpx.RequestID(r.Context()))
				err = httpx.Err(http.StatusInternalServerError, "retry_same_key", "未能确认结果，请用相同幂等键重试")
			}
			httpx.WriteError(w, r, err)
			return
		}
		if replay != nil {
			if replay.ContentType != nil {
				w.Header().Set("Content-Type", *replay.ContentType)
			}
			if replay.OperationID != nil {
				w.Header().Set("X-Operation-Id", *replay.OperationID)
			}
			w.Header().Set("Idempotent-Replayed", "true")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(*replay.StatusCode)
			_, _ = io.WriteString(w, *replay.Body)
			return
		}
		r.Pattern = pattern
		for k, v := range rec.Result().Header {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		_, _ = w.Write(rec.Body.Bytes())
	})
}
