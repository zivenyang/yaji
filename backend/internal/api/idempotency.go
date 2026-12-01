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

	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/workstate"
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
			// P1-13：重放前重新校验当前 actor 权限与目标作品/版本状态，禁止直接返回旧成功结果
			// 绕过下架/转私/撤回/隔离/归档等后续状态变化。
			if gerr := s.replayGuard(r); gerr != nil {
				httpx.WriteError(w, r, gerr)
				return
			}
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

// ---------- P1-13 幂等重放守卫 ----------

// replayGuard 在幂等重放前按“当前状态”重新授权，而不是直接回放历史成功结果。
//
// 覆盖评审要求：下架 → 410/404 work_taken_down；私有对非 owner → 404；
// 撤回/隔离版本 → 404 version_not_found；归档上的写重放 → 409 work_archived；
// 管理员路由重新校验 yaji:admin；申诉处置重放时申诉必须仍为 open。
// 返回 nil 表示允许重放；返回 *httpx.APIError 时以该错误拒绝。
func (s *Server) replayGuard(r *http.Request) error {
	actor := s.actor(r)
	path := r.URL.Path
	// 管理员申诉处置：重放时申诉已结案 → 409（避免重复处置假成功）。
	if strings.HasPrefix(path, "/api/admin/appeals/") {
		if actor == nil || !actor.IsAdmin() || !actor.HasScope(auth.ScopeAdmin) {
			return httpx.Err(http.StatusForbidden, "forbidden", "重放该管理员操作需要 yaji:admin 权限")
		}
		segs := strings.Split(strings.TrimPrefix(path, "/api/admin/appeals/"), "/")
		if len(segs) > 0 && segs[0] != "" {
			var status string
			err := s.Store.QueryRow(r.Context(), `select status from work_appeals where id=$1`, segs[0]).Scan(&status)
			if err != nil {
				return httpx.Err(http.StatusNotFound, "not_found", "申诉不存在")
			}
			if status != "open" {
				return httpx.Err(http.StatusConflict, workstate.CodeInvalidState, "申诉已处置，不能重放旧的成功结果")
			}
		}
		return nil
	}

	workID, versionID, admin := replayTarget(path)
	if workID == "" {
		// 非作品目标的写请求：重放仍要求已登录（原动作的权限由各自 handler 再次校验的场景除外，
		// 这里至少阻止匿名重放旧成功响应）。
		if actor == nil {
			return httpx.Err(http.StatusUnauthorized, "unauthorized", "重放写请求需要有效身份")
		}
		return nil
	}
	action := replayAction(r.Method, path)
	if admin {
		if actor == nil || !actor.IsAdmin() || !actor.HasScope(auth.ScopeAdmin) {
			return httpx.Err(http.StatusForbidden, "forbidden", "重放该管理员操作需要 yaji:admin 权限")
		}
	} else {
		if actor == nil {
			return httpx.Err(http.StatusUnauthorized, "unauthorized", "重放写请求需要有效身份")
		}
		scope := replayScope(path)
		if !actor.HasScope(scope) {
			return httpx.Err(http.StatusForbidden, "forbidden", "当前账号缺少重放该操作所需 scope："+scope)
		}
	}
	work, err := s.getWork(r.Context(), workID)
	if err != nil {
		return s.notFound()
	}
	if !admin {
		if work.ModerationState == workstate.ModerationTakenDown {
			status := http.StatusGone
			if s.Cfg.TakedownPublicStatus == "404" {
				status = http.StatusNotFound
			}
			return httpx.Err(status, workstate.CodeWorkTakenDown, "作品已下架，不能重放旧的成功结果")
		}
		if work.Visibility != workstate.VisibilityPublic && actor.User.ID != work.OwnerID {
			return s.notFound()
		}
		if work.ArchivedAt != nil && action != "unarchive" && action != "delete" {
			return httpx.Err(http.StatusConflict, workstate.CodeWorkArchived, "作品已归档，写操作不能重放旧的成功结果")
		}
	}
	if versionID != "" {
		version, verr := s.getVersionInWork(r.Context(), workID, versionID)
		if verr != nil {
			return httpx.Err(http.StatusNotFound, workstate.CodeVersionNotFound, "指定版本不可见")
		}
		if version.Status == workstate.VersionWithdrawn || version.Status == workstate.VersionQuarantined {
			return httpx.Err(http.StatusNotFound, workstate.CodeVersionNotFound, "版本已撤回或隔离，不能重放旧的成功结果")
		}
	}
	return nil
}

// replayTarget 从路径解析作品/版本目标与是否管理员路由。
func replayTarget(path string) (workID, versionID string, admin bool) {
	var rest string
	switch {
	case strings.HasPrefix(path, "/api/admin/works/"):
		rest, admin = strings.TrimPrefix(path, "/api/admin/works/"), true
	case strings.HasPrefix(path, "/api/works/"):
		rest = strings.TrimPrefix(path, "/api/works/")
	default:
		return "", "", false
	}
	segs := strings.Split(rest, "/")
	if len(segs) == 0 || segs[0] == "" {
		return "", "", admin
	}
	workID = segs[0]
	if len(segs) >= 3 && segs[1] == "versions" && segs[2] != "" {
		versionID = segs[2]
	}
	return workID, versionID, admin
}

// replayAction 归一化写动作，用于归档例外（解档/删除允许在归档态重放）。
func replayAction(method, path string) string {
	switch {
	case strings.HasSuffix(path, "/unarchive"):
		return "unarchive"
	case method == http.MethodDelete && strings.HasPrefix(path, "/api/works/"):
		return "delete"
	case strings.HasSuffix(path, "/archive"):
		return "archive"
	default:
		return "write"
	}
}

// replayScope 按路径判断非管理员写操作所需 scope。
func replayScope(path string) string {
	switch {
	case strings.Contains(path, "/bookmark"), strings.Contains(path, "/likes"), strings.Contains(path, "/follow"):
		return auth.ScopeSocial
	case strings.Contains(path, "/feedback"):
		return auth.ScopeFeedback
	default:
		return auth.ScopePublish
	}
}
