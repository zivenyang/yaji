package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/model"
	"yaji/internal/policy"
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
				// 只返回可安全使用的信息：不同原因 + 调用者按现行规则确实有权查看的
				// 原操作引用；不回显幂等键、请求哈希或历史响应体。
				details := map[string]any{"reason": "payload_mismatch"}
				if rec.OperationID != nil && s.canDiscloseOperationByID(ctx, req.principal, *rec.OperationID) {
					details["originalOperationId"] = *rec.OperationID
				}
				return httpx.ErrDetails(http.StatusConflict, "idempotency_conflict",
					"同一幂等键提交了不同参数；保留原参数重试原动作，确认是新动作则更换新键", details)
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
		if status >= 400 {
			// 4xx 可能是“缺片/处理中/限流/暂时依赖故障”等可恢复状态；不写幂等快照，
			// 让同一键在前置条件恢复后可以续办，而不是被永久重放为错误。
			return nil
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
		principal := "anon:" + shortHash(s.realClientIP(r))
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
			if gerr := s.replayGuard(r, *replay.Body); gerr != nil {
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
			httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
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

// canDiscloseOperationByID 由幂等冲突提示使用：只有当前调用者确实有权查看原操作
// 与目标事实时才返回操作引用。principal 为 "user:<id>" 或 "anon:<hash>"。
func (s *Server) canDiscloseOperationByID(ctx context.Context, principal, operationID string) bool {
	if !strings.HasPrefix(principal, "user:") || operationID == "" {
		return false
	}
	actor := &auth.Actor{User: model.User{ID: strings.TrimPrefix(principal, "user:")}, AuthType: auth.AuthBearer}
	op, err := db.One[model.Operation](ctx, s.Store, `select * from operations where id=$1`, operationID)
	if err != nil {
		return false
	}
	if op.ActorID == nil || *op.ActorID != actor.User.ID {
		return false
	}
	// 复用操作查询的当前目标事实投影；跨主体/失权/目标不可见一律不披露。
	return s.canDiscloseOperation(ctx, actor, op)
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
func (s *Server) replayGuard(r *http.Request, replayBody string) error {
	actor := s.actor(r)
	path := r.URL.Path
	// 管理员申诉处置：重放时申诉自身终态（accepted/rejected）是首次成功结果的一部分，
	// 允许回放；只有申诉被删除/转移等独立变化才拒绝。
	if strings.HasPrefix(path, "/api/admin/reports/") {
		if err := requireAdminReplay(actor); err != nil {
			return err
		}
		rest := strings.TrimPrefix(path, "/api/admin/reports/")
		reportID := strings.Split(rest, "/")[0]
		return s.replayReportGuardHTTP(r.Context(), r, reportID)
	}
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
	action := replayAction(r.Method, path)
	if admin {
		// P2 管理入口（reports decide / issues moderate 等）没有 workId 也必须校验 admin。
		if err := requireAdminReplay(actor); err != nil {
			return err
		}
	}
	if workID == "" {
		if actor == nil {
			return httpx.Err(http.StatusUnauthorized, "unauthorized", "重放写请求需要有效身份")
		}
		if !admin {
			if scopes := replayScopes(path); len(scopes) > 0 && !actorHasAnyScope(actor, scopes) {
				return httpx.Err(http.StatusForbidden, "forbidden", "当前账号缺少重放该操作所需 scope："+strings.Join(scopes, "/"))
			}
			// /api/issues/{id}/... has no work id in the path; resolve and
			// re-authorize against the Issue's current state.
			if strings.HasPrefix(path, "/api/issues/") {
				if gerr := s.replayIssueHTTPGuard(r.Context(), r, nil, replayBody); gerr != nil {
					return gerr
				}
			}
		}
		return nil
	}
	if !admin {
		if actor == nil {
			return httpx.Err(http.StatusUnauthorized, "unauthorized", "重放写请求需要有效身份")
		}
		if scopes := replayScopes(path); len(scopes) > 0 && !actorHasAnyScope(actor, scopes) {
			return httpx.Err(http.StatusForbidden, "forbidden", "当前账号缺少重放该操作所需 scope："+strings.Join(scopes, "/"))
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
		// 架构收敛：重放授权/生命周期统一由 policy 判定，不再本地比较 visibility/moderation/archived。
		wf := policyWorkFactsFor(work)
		pv := policyViewerForActor(actor)
		ownerOnly := action != "bookmark" && action != "like" && action != "follow" && action != "feedback" &&
			action != "submit_appeal"
		if ownerOnly {
			d := policy.EvaluateWork(pv, wf, policy.ActionWritePublish)
			if !d.Allowed {
				ownTerminal := ((action == "archive" || action == "unarchive") && d.ErrorCode == workstate.CodeWorkArchived) ||
					(action == "submit_appeal" && d.ErrorCode == workstate.CodeWorkTakenDown)
				if !ownTerminal {
					status := d.HTTPStatus
					if d.ErrorCode == workstate.CodeWorkTakenDown && s.Cfg.TakedownPublicStatus == "404" {
						status = http.StatusNotFound
					}
					return httpx.Err(status, d.ErrorCode, d.Message)
				}
			}
		} else {
			d := policy.EvaluateWork(pv, wf, policy.ActionReadMetadata)
			if !d.Allowed {
				status := d.HTTPStatus
				if d.ErrorCode == workstate.CodeWorkTakenDown && s.Cfg.TakedownPublicStatus == "404" {
					status = http.StatusNotFound
				}
				return httpx.Err(status, d.ErrorCode, d.Message)
			}
		}
	}
	if !admin {
		if gerr := s.replayIssueHTTPGuard(r.Context(), r, work, replayBody); gerr != nil {
			return gerr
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
		// 历史结果披露：动作自身终态允许回放，但结果中引用的对象若已不可读，
		// 不得返回旧正文/目标引用（与 GET /api/operations/{id} 同一规则）。
		if actor != nil {
			var payload map[string]any
			if json.Unmarshal([]byte(replayBody), &payload) == nil && !s.canDiscloseResultRefs(r.Context(), actor, payload) {
				return httpx.Err(http.StatusNotFound, "not_found", "原操作目标已不可见，不能重放旧结果")
			}
		}
		// 票据类动作：撤销/过期后不能回放旧 URL（A-07 “票据撤销另判”）。
		if action == "download_ticket" || action == "preview_ticket" {
			pv := policyViewerForActor(actor)
			var d policy.Decision
			if action == "preview_ticket" {
				d = policy.EvaluatePreview(pv, policyWorkFactsFor(work), policyVersionFactsFor(version))
			} else {
				d = policy.EvaluateBytesTicket(pv, policyWorkFactsFor(work), policyVersionFactsFor(version))
			}
			if !d.Allowed {
				return httpx.Err(d.HTTPStatus, d.ErrorCode, "票据授权已撤销，不能重放旧下载/预览结果")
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
	case strings.HasPrefix(path, "/api/admin/"):
		// P2 管理入口（reports decide、issues moderate/delete comment 等）无 workId：
		// 只要求 admin 重放校验，不猜作品作用域。
		return "", "", true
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
	case strings.Contains(path, "/issues"), strings.Contains(path, "/comments"), strings.Contains(path, "/reports"):
		// P2 反馈类写动作（建 Issue/评论/作者编辑关闭/举报）：非 owner-only，
		// 重放只要求作品仍可读；所有者管理字段的重放同样先过可读性，再由 policy 兜底。
		return "feedback"
	default:
		return "write"
	}
}

// replayScopes 按路径判断非管理员写操作可接受的 scope 集合（满足任一即可）。
// 授权本身仍由 policy 判定，这里只做与入口一致的 scope 粗校验。
func replayScopes(path string) []string {
	switch {
	case strings.Contains(path, "/bookmark"), strings.Contains(path, "/likes"), strings.Contains(path, "/follow"):
		return []string{auth.ScopeSocial}
	case strings.Contains(path, "/notifications"):
		return []string{auth.ScopeRead}
	case strings.Contains(path, "/issues"), strings.Contains(path, "/comments"), strings.Contains(path, "/reports"):
		// 作者编辑/评论/举报需 feedback；所有者管理 Issue/标签需 publish；两者都接受。
		return []string{auth.ScopeFeedback, auth.ScopePublish}
	default:
		return []string{auth.ScopePublish}
	}
}

// actorHasAnyScope 报告 actor 是否具备任一 scope。
func actorHasAnyScope(actor *auth.Actor, scopes []string) bool {
	for _, scope := range scopes {
		if actor.HasScope(scope) {
			return true
		}
	}
	return false
}

// policyViewerForActor 把 API actor 映射为 policy.Viewer（供重放守卫等跨入口统一策略使用）。
func policyViewerForActor(actor *auth.Actor) policy.Viewer {
	if actor == nil {
		return policy.GuestViewer()
	}
	scopes := make([]string, 0, len(actor.Scopes)+len(auth.AllScopes))
	for scope := range actor.Scopes {
		scopes = append(scopes, scope)
	}
	if actor.AuthType == auth.AuthCookie {
		// Web 会话隐含 read/social/feedback/publish（与 auth.Actor.HasScope 语义一致）；
		// admin scope 不自动授予，仍要求管理员角色 + 显式 admin scope。
		scopes = append(scopes, auth.ScopeRead, auth.ScopeSocial, auth.ScopeFeedback, auth.ScopePublish)
	}
	if actor.IsAdmin() {
		return policy.AdminViewer(actor.User.ID, scopes)
	}
	return policy.UserViewer(actor.User.ID, scopes)
}

// policyWorkFactsFor / policyVersionFactsFor 构造 policy 事实输入。
func policyWorkFactsFor(w *model.Work) policy.WorkFacts {
	if w == nil {
		return policy.WorkFacts{}
	}
	return policy.WorkFactsFrom(w.ID, w.OwnerID, w.Visibility, w.ModerationState,
		w.ArchivedAt != nil, w.AllowDownload, w.AllowFork)
}

func policyVersionFactsFor(v *model.WorkVersion) policy.VersionFacts {
	if v == nil {
		return policy.VersionFacts{}
	}
	return policy.VersionFactsFrom(v.ID, v.Status, v.LicenseSource,
		v.LegalDetection, v.ScanFindings, v.ScanState, v.DistSHA256 != nil)
}
