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

// ---------- P1-13 / A-07 幂等重放守卫 ----------

// replayGuard 在幂等重放前重新校验“当前”权限与目标独立性（A-07 lead 裁决）。
//
// 语义：
//   - 同 actor + 同 key + 同请求体，首次已成功：重放返回首次成功结果，不因动作自身终态
//     （已归档/已下架/已撤回/已隔离/已处理申诉）而再次拒绝，也不新增 operationId/auditId；
//   - 若之后发生独立越权变化（actor 失权/不再是作者、目标删除/转移、scope 被撤销、
//     票据撤销），按当前权限返回 403/404/410，且不回放敏感载荷；
//   - 不同请求体由 idempotency request hash 在进入本函数前返回 409。
func (s *Server) replayGuard(r *http.Request) error {
	actor := s.actor(r)
	path := r.URL.Path
	// 管理员申诉处置：重放时申诉自身终态（accepted/rejected）是首次成功结果的一部分，
	// 允许回放；只有申诉被删除/转移等独立变化才拒绝。
	if strings.HasPrefix(path, "/api/admin/appeals/") {
		if err := requireAdminReplay(actor); err != nil {
			return err
		}
		segs := strings.Split(strings.TrimPrefix(path, "/api/admin/appeals/"), "/")
		if len(segs) > 0 && segs[0] != "" {
			var status string
			if err := s.Store.QueryRow(r.Context(), `select status from work_appeals where id=$1`, segs[0]).Scan(&status); err != nil {
				return httpx.Err(http.StatusNotFound, workstate.CodeNotFound, "申诉不存在（目标已删除）")
			}
			if status != "open" && status != "accepted" && status != "rejected" {
				return httpx.Err(http.StatusConflict, workstate.CodeInvalidState, "申诉状态已发生独立变化，不能重放旧结果")
			}
		}
		return nil
	}

	workID, versionID, admin := replayTarget(path)
	if workID == "" {
		if actor == nil {
			return httpx.Err(http.StatusUnauthorized, "unauthorized", "重放写请求需要有效身份")
		}
		return nil
	}
	action := replayAction(r.Method, path)
	if admin {
		if err := requireAdminReplay(actor); err != nil {
			return err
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
		// 删除作品是动作自身终态：同键重放 DELETE 应返回首次成功，而不是 404。
		if action == "delete" && !admin {
			return nil
		}
		return s.notFound()
	}
	if !admin {
		ownerOnly := action != "bookmark" && action != "like" && action != "follow" && action != "feedback" &&
			action != "submit_appeal"
		if ownerOnly && actor.User.ID != work.OwnerID {
			// 作品已转移/actor 失去作者权限：按当前权限拒绝且不回放首次响应。
			return httpx.Err(http.StatusForbidden, workstate.CodeForbidden, "当前账号不再是作品作者，不能重放该写操作")
		}
		if work.Visibility != workstate.VisibilityPublic && actor.User.ID != work.OwnerID {
			return s.notFound()
		}
		// 下架：申诉提交/管理员恢复等动作的合法输入态；其他动作回放属于独立治理变化。
		if work.ModerationState == workstate.ModerationTakenDown && action != "submit_appeal" {
			status := http.StatusGone
			if s.Cfg.TakedownPublicStatus == "404" {
				status = http.StatusNotFound
			}
			return httpx.Err(status, workstate.CodeWorkTakenDown, "作品已下架，不能重放旧的成功结果")
		}
		// 归档：归档/解档/删除是动作自身终态；发布/编辑等写操作在归档后不能重放。
		if work.ArchivedAt != nil && action != "archive" && action != "unarchive" && action != "delete" &&
			action != "bookmark" && action != "like" && action != "follow" && action != "feedback" {
			return httpx.Err(http.StatusConflict, workstate.CodeWorkArchived, "作品已归档，写操作不能重放旧的成功结果")
		}
	}
	if versionID != "" {
		version, verr := s.getVersionInWork(r.Context(), workID, versionID)
		if verr != nil {
			return httpx.Err(http.StatusNotFound, workstate.CodeVersionNotFound, "指定版本不存在（目标已删除）")
		}
		// 撤回/隔离是动作自身终态（撤回、隔离、恢复、票据撤销各自校验）；其他动作重放视为独立变化。
		if version.Status == workstate.VersionWithdrawn && action != "withdraw_version" && action != "admin_takedown_version" {
			return httpx.Err(http.StatusNotFound, workstate.CodeVersionNotFound, "版本已撤回，不能重放旧的成功结果")
		}
		if version.Status == workstate.VersionQuarantined && action != "publish_version" &&
			action != "admin_takedown_version" && action != "admin_restore_version" && action != "withdraw_version" {
			return httpx.Err(http.StatusNotFound, workstate.CodeVersionNotFound, "版本已隔离，不能重放旧的成功结果")
		}
		// 票据类动作：撤销/过期后不能回放旧 URL（A-07 “票据撤销另判”）。
		if action == "download_ticket" || action == "preview_ticket" {
			werr := workstate.CanDistribute(workProjection(work), versionProjection(version), workstateViewer(actor), work.AllowDownload)
			if action == "preview_ticket" {
				werr = workstate.CanPreview(workProjection(work), versionProjection(version), workstateViewer(actor))
			}
			if werr != nil {
				return httpx.Err(werr.HTTPStatus, werr.Code, "票据授权已撤销，不能重放旧下载/预览结果")
			}
		}
	}
	return nil
}

func requireAdminReplay(actor *auth.Actor) error {
	if actor == nil || !actor.IsAdmin() || !actor.HasScope(auth.ScopeAdmin) {
		return httpx.Err(http.StatusForbidden, "forbidden", "重放该管理员操作需要 yaji:admin 权限")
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

// replayAction 归一化写动作，用于区分“动作自身终态”与“独立变化”。
func replayAction(method, path string) string {
	switch {
	case strings.HasSuffix(path, "/unarchive"):
		return "unarchive"
	case method == http.MethodDelete && strings.HasPrefix(path, "/api/works/"):
		return "delete"
	case strings.HasSuffix(path, "/archive"):
		return "archive"
	case strings.HasSuffix(path, "/publish"):
		return "publish_version"
	case strings.HasSuffix(path, "/withdraw"):
		return "withdraw_version"
	case strings.HasSuffix(path, "/download-ticket"):
		return "download_ticket"
	case strings.HasSuffix(path, "/preview-ticket"):
		return "preview_ticket"
	case strings.HasSuffix(path, "/takedown"), strings.HasSuffix(path, "/quarantine"):
		return "admin_takedown_version"
	case strings.HasSuffix(path, "/restore"):
		return "admin_restore_version"
	case strings.HasSuffix(path, "/appeals"):
		return "submit_appeal"
	case strings.HasSuffix(path, "/bookmark"):
		return "bookmark"
	case strings.HasSuffix(path, "/likes"):
		return "like"
	case strings.HasPrefix(path, "/api/works/") && strings.HasSuffix(path, "/feedback"):
		return "feedback"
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
