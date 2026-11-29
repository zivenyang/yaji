// Package api 实现雅集 HTTP API 业务动作、权限、审计、幂等、审批与 MCP 后端。
// Web、HTTP Agent 与 MCP 工具共享同一套服务方法。
package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"yaji/internal/auth"
	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/storage"
)

type actorCtxKey struct{}
type opResultCtxKey struct{}

type opResult struct {
	mu   chan struct{} // 未使用，仅占位避免误用；操作为单协程。
	data map[string]any
}

// Server 聚合依赖并提供 HTTP handler 与 MCP 后端。
type Server struct {
	Cfg   *config.Config
	Store *db.Store
	Blob  storage.Store
	Auth  *auth.Service

	mux     *http.ServeMux
	handler http.Handler
	logger  *slog.Logger
	webRoot string
}

// New 构造 Server。调用方需先完成迁移与 bucket 初始化。
func New(cfg *config.Config, store *db.Store, blob storage.Store) *Server {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	s := &Server{Cfg: cfg, Store: store, Blob: blob, Auth: auth.New(store, cfg), mux: http.NewServeMux(), logger: logger,
		webRoot: resolveWebRoot(cfg.WebDist)}
	s.routes()
	s.handler = s.middleware(s.mux)
	return s
}

func (s *Server) Handler() http.Handler { return s.handler }

// Routes 注册路由。随着领域实现逐步增加。
func (s *Server) routes() {
	m := s.mux
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "instance": s.Cfg.InstanceID, "mode": s.Cfg.Mode})
	})

	// 身份与会话
	m.HandleFunc("GET /api/auth/session", s.handleAuthSession)
	m.HandleFunc("POST /api/auth/register", s.handleRegister)
	m.HandleFunc("POST /api/auth/login", s.handleLogin)
	m.HandleFunc("POST /api/auth/logout", s.handleLogout)
	m.HandleFunc("POST /api/auth/ldap", s.handleLDAPNotImplemented)
	m.HandleFunc("POST /api/auth/oidc", s.handleOIDCNotImplemented)
	m.HandleFunc("GET /api/auth/ldap", s.handleLDAPNotImplemented)
	m.HandleFunc("GET /api/auth/oidc", s.handleOIDCNotImplemented)
	m.HandleFunc("GET /api/me", s.handleMe)
	m.HandleFunc("POST /api/me/password", s.handleChangePassword)
	m.HandleFunc("GET /api/me/identities", s.handleIdentities)

	// 作品、版本、发现
	m.HandleFunc("GET /api/works", s.handleListWorks)
	m.HandleFunc("POST /api/works", s.handleCreateWork)
	m.HandleFunc("GET /api/works/{workId}", s.handleGetWork)
	m.HandleFunc("PATCH /api/works/{workId}", s.handlePatchWork)
	m.HandleFunc("GET /api/works/{workId}/versions", s.handleListVersions)
	m.HandleFunc("POST /api/works/{workId}/versions", s.handleCreateVersion)
	m.HandleFunc("POST /api/works/{workId}/versions/{versionId}/publish", s.handlePublishVersion)
	m.HandleFunc("POST /api/works/{workId}/versions/{versionId}/withdraw", s.handleWithdrawVersion)
	m.HandleFunc("POST /api/works/{workId}/versions/{versionId}/evidence", s.handleRecordEvidence)
	m.HandleFunc("POST /api/works/{workId}/versions/{versionId}/fork", s.handleForkVersion)
	m.HandleFunc("POST /api/works/{workId}/likes", s.handleToggleLike)
	m.HandleFunc("PUT /api/works/{workId}/bookmark", s.handlePutBookmark)
	m.HandleFunc("DELETE /api/works/{workId}/bookmark", s.handleDeleteBookmark)
	m.HandleFunc("GET /api/works/{workId}/versions/{versionId}/files", s.handleVersionFiles)
	m.HandleFunc("GET /api/works/{workId}/versions/{versionId}/file", s.handleVersionFile)
	m.HandleFunc("POST /api/works/{workId}/versions/{versionId}/download-ticket", s.handleDownloadTicket)
	m.HandleFunc("POST /api/works/{workId}/versions/{versionId}/preview-ticket", s.handlePreviewTicket)
	m.HandleFunc("POST /api/works/{workId}/git-import", s.handleGitImport)
	m.HandleFunc("GET /api/me/works", s.handleMyWorks)
	m.HandleFunc("GET /api/me/bookmarks", s.handleMyBookmarks)

	// 传输
	m.HandleFunc("POST /api/transfers/uploads", s.handleCreateUpload)
	m.HandleFunc("PUT /api/transfers/uploads/{uploadId}", s.handlePutUpload)
	m.HandleFunc("GET /api/transfers/uploads/{uploadId}", s.handleUploadStatus)
	m.HandleFunc("GET /api/transfers/downloads/{token}", s.handleDownload)

	// 反馈与治理
	m.HandleFunc("POST /api/works/{workId}/feedback", s.handleSubmitFeedback)
	m.HandleFunc("GET /api/feedback/{id}", s.handleGetFeedback)
	m.HandleFunc("GET /api/me/feedback", s.handleMyFeedback)
	m.HandleFunc("GET /api/me/feedback/todo", s.handleFeedbackTodo)
	m.HandleFunc("POST /api/feedback/{id}/track", s.handleTrackFeedback)
	m.HandleFunc("POST /api/feedback/{id}/resolve", s.handleResolveFeedback)
	m.HandleFunc("POST /api/feedback/{id}/dismiss", s.handleDismissFeedback)
	m.HandleFunc("GET /api/admin/reports", s.handleAdminReports)
	m.HandleFunc("GET /api/admin/quality", s.handleAdminQuality)

	// 审批
	m.HandleFunc("GET /api/approvals", s.handleListApprovals)
	m.HandleFunc("GET /api/approvals/{id}", s.handleGetApproval)
	m.HandleFunc("POST /api/approvals/{id}/approve", s.handleApprove)
	m.HandleFunc("POST /api/approvals/{id}/deny", s.handleDeny)

	// 管理
	m.HandleFunc("GET /api/admin/overview", s.handleAdminOverview)
	m.HandleFunc("GET /api/admin/works", s.handleAdminWorks)
	m.HandleFunc("POST /api/admin/works/{workId}/feature", s.handleFeatureWork)
	m.HandleFunc("POST /api/admin/works/{workId}/versions/{versionId}/withdraw", s.handleAdminWithdraw)
	m.HandleFunc("GET /api/admin/members", s.handleAdminMembers)
	m.HandleFunc("POST /api/admin/members/{userId}/disable", s.handleDisableMember)
	m.HandleFunc("POST /api/admin/members/{userId}/enable", s.handleEnableMember)
	m.HandleFunc("GET /api/audit", s.handleAudit)
	m.HandleFunc("GET /api/operations/{id}", s.handleOperation)
	m.HandleFunc("GET /api/jobs", s.handleJobs)

	// 未知 API 路径返回 JSON 404；其余交给 SPA。
	m.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "not_found", "接口不存在"))
	})
	m.Handle("/", s.spaHandler())
}

// ---------- 中间件 ----------

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}
func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}
func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *Server) middleware(next http.Handler) http.Handler {
	// 由内到外：mux <- 幂等 <- 操作记录 <- 认证 <- 日志 <- 恢复 <- 请求 ID。
	// 操作记录先于幂等创建，这样幂等占位可以写入 operation_id；重放不会创建业务副作用。
	h := next
	h = s.idempotencyMiddleware(h)
	h = s.operationMiddleware(h)
	h = s.authMiddleware(h)
	h = s.accessLogMiddleware(h)
	h = s.recoverMiddleware(h)
	h = s.requestIDMiddleware(h)
	return h
}

func (s *Server) requestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := ids.New("req")
		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(w, r.WithContext(httpx.WithRequestID(r.Context(), id)))
	})
}

func (s *Server) recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.logger.Error("request panic", "requestId", httpx.RequestID(r.Context()), "pattern", r.Pattern, "panic", fmt.Sprint(rec))
				httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "服务器内部错误"))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) accessLogMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		if sw.status == 0 {
			sw.status = http.StatusOK
		}
		p := r.Pattern
		if p == "" {
			p = "static"
		}
		s.logger.Info("http", "method", r.Method, "pattern", p, "status", sw.status,
			"ms", time.Since(start).Milliseconds(), "requestId", httpx.RequestID(r.Context()))
	})
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		needAuth := strings.HasPrefix(p, "/api/") || p == "/mcp" || strings.HasPrefix(p, "/oauth/authorize")
		if !needAuth {
			next.ServeHTTP(w, r)
			return
		}
		actor, authErr := s.Auth.Resolve(r)
		if authErr != nil {
			httpx.WriteError(w, r, authErr)
			return
		}
		if actor != nil {
			r = r.WithContext(context.WithValue(r.Context(), actorCtxKey{}, actor))
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) actor(r *http.Request) *auth.Actor {
	a, _ := r.Context().Value(actorCtxKey{}).(*auth.Actor)
	return a
}

func (s *Server) requireUser(r *http.Request) (*auth.Actor, error) {
	a := s.actor(r)
	if a == nil {
		return nil, httpx.Err(http.StatusUnauthorized, "unauthorized", "需要登录后操作")
	}
	return a, nil
}

func (s *Server) requireScope(r *http.Request, scope string) (*auth.Actor, error) {
	a, err := s.requireUser(r)
	if err != nil {
		return nil, err
	}
	if !a.HasScope(scope) {
		return nil, httpx.Err(http.StatusForbidden, "insufficient_scope", "当前授权缺少作用域 "+scope)
	}
	return a, nil
}

func (s *Server) requireAdmin(r *http.Request) (*auth.Actor, error) {
	a, err := s.requireScope(r, auth.ScopeAdmin)
	if err != nil {
		return nil, err
	}
	if !a.IsAdmin() {
		return nil, httpx.Err(http.StatusForbidden, "forbidden", "需要管理员权限")
	}
	return a, nil
}

func (s *Server) requireAdminRole(r *http.Request) (*auth.Actor, error) {
	a, err := s.requireUser(r)
	if err != nil {
		return nil, err
	}
	if !a.IsAdmin() {
		return nil, httpx.Err(http.StatusForbidden, "forbidden", "需要管理员权限")
	}
	return a, nil
}

// ---------- 操作记录与审计 ----------

const opTable = `operations`

// operationMiddleware 为 /api 写请求建立操作记录；响应头携带 operationId。
func (s *Server) operationMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isWritePath(r) {
			next.ServeHTTP(w, r)
			return
		}
		actor := s.actor(r)
		opID := ids.New("op")
		now := time.Now().UTC()
		var actorID *string
		if actor != nil {
			actorID = &actor.User.ID
		}
		action := r.Method + " " + r.URL.Path
		if len(action) > 200 {
			action = action[:200]
		}
		_, err := s.Store.Pool.Exec(r.Context(), `insert into operations(id,action,actor_id,status,created_at,updated_at)
			values($1,$2,$3,'pending',$4,$4)`, opID, action, actorID, now)
		if err != nil {
			s.logger.Error("创建操作记录失败", "error", err)
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "无法创建操作记录"))
			return
		}
		w.Header().Set("X-Operation-Id", opID)
		ctx := httpx.WithOperationID(r.Context(), opID)
		ctx = context.WithValue(ctx, opResultCtxKey{}, &opResult{})
		r = r.WithContext(ctx)
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		status := sw.status
		if status == 0 {
			status = http.StatusOK
		}
		opStatus := "succeeded"
		var errJSON any
		if status >= 400 {
			opStatus = "failed"
			errJSON = map[string]any{"statusCode": status}
		}
		res := opResultFrom(r)
		var resultJSON any
		if res != nil && res.data != nil {
			resultJSON = res.data
		}
		pattern := r.Pattern
		if pattern != "" {
			action = r.Method + " " + pattern
		}
		update := func() error {
			_, err := s.Store.Pool.Exec(context.Background(), `update operations
				set status=$2, action=$3, result=$4, error=$5, updated_at=now() where id=$1`,
				opID, opStatus, action, mustJSON(resultJSON), mustJSON(errJSON))
			return err
		}
		if err := update(); err != nil {
			s.logger.Error("更新操作记录失败", "error", err, "operationId", opID)
		}
	})
}

func isWritePath(r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, "/api/") {
		return false
	}
	switch r.Method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

func opResultFrom(r *http.Request) *opResult {
	v, _ := r.Context().Value(opResultCtxKey{}).(*opResult)
	return v
}

// setOperationResult 记录可续办的操作结果摘要（不得含秘密/完整文件内容）。
func setOperationResult(r *http.Request, data map[string]any) {
	if res := opResultFrom(r); res != nil {
		res.data = data
	}
}

func mustJSON(v any) []byte {
	if v == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return b
}

// audit 写入一条审计。result 必须是 success/denied/failed；拒绝不得写成 success。
func (s *Server) audit(r *http.Request, action, targetType, targetID, result, reason string, meta map[string]any) {
	if r == nil {
		return
	}
	opID := httpx.OperationID(r.Context())
	if opID == "" {
		return
	}
	s.auditCtx(r.Context(), opID, s.actor(r), action, targetType, targetID, result, reason, meta)
}

func (s *Server) auditCtx(ctx context.Context, opID string, actor *auth.Actor, action, targetType, targetID, result, reason string, meta map[string]any) {
	if meta == nil {
		meta = map[string]any{}
	}
	var actorID *string
	actorType := "system"
	if actor != nil {
		actorID = &actor.User.ID
		actorType = actor.AuthType
	}
	var reasonPtr *string
	if reason != "" {
		reasonPtr = &reason
	}
	_, err := s.Store.Pool.Exec(ctx, `insert into audit(id,operation_id,actor_id,actor_type,action,target_type,target_id,result,reason,meta,created_at)
		values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,now())`,
		ids.New("aud"), opID, actorID, actorType, action, targetType, targetID, result, reasonPtr, mustJSON(meta))
	if err != nil {
		s.logger.Error("写审计失败", "error", err, "action", action)
	}
}

// requireOperation 检查操作查看权限。
func (s *Server) canViewOperation(r *http.Request, actor *auth.Actor, operationActorID *string) bool {
	if actor == nil {
		return false
	}
	if actor.IsAdmin() {
		return true
	}
	return operationActorID != nil && *operationActorID == actor.User.ID
}

// ---------- 幂等 ----------

type recordingWriter struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
	header http.Header
}

func (w *recordingWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}
func (w *recordingWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	w.body.Write(b)
	return w.ResponseWriter.Write(b)
}
func (w *recordingWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

type idemRecord struct {
	RequestHash  string     `db:"request_hash"`
	StatusCode   *int       `db:"status_code"`
	ContentType  *string    `db:"content_type"`
	Body         *string    `db:"response_body"`
	OperationID  *string    `db:"operation_id"`
	ProcessingAt *time.Time `db:"processing_at"`
}

// idempotencyLease 是幂等占位的处理租约。超过该时间仍未写入结果时，
// 允许同一 key 的请求原子回收并继续执行（可安全续办）。
const idempotencyLease = 5 * time.Minute

func (s *Server) idempotencyMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
		if key == "" || !isWritePath(r) {
			next.ServeHTTP(w, r)
			return
		}
		if len(key) < 8 || len(key) > 128 {
			httpx.WriteError(w, r, httpx.Err(http.StatusBadRequest, "invalid", "Idempotency-Key 长度必须为 8–128"))
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, httpx.MaxUploadBody+1))
		if err != nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusBadRequest, "invalid", "读取请求体失败"))
			return
		}
		if int64(len(body)) > httpx.MaxUploadBody {
			httpx.WriteError(w, r, httpx.Err(http.StatusRequestEntityTooLarge, "invalid", "请求体超过上限"))
			return
		}
		_ = r.Body.Close()
		r.Body = io.NopCloser(bytes.NewReader(body))
		r.ContentLength = int64(len(body))
		h := sha256.Sum256(body)
		reqHash := hex.EncodeToString(h[:])
		principal := "anon:" + shortHash(clientIP(r))
		if a := s.actor(r); a != nil {
			principal = "user:" + a.User.ID
		}
		route := r.Method + " " + r.URL.Path
		ctx := r.Context()
		opID := httpx.OperationID(ctx)
		var opPtr *string
		if opID != "" {
			opPtr = &opID
		}
		// 占位写入 processing_at 与 operation_id；结果写入后清空 processing_at。
		tag, err := s.Store.Pool.Exec(ctx, `insert into idempotency_keys(principal,route,key,request_hash,processing_at,operation_id,created_at)
			values($1,$2,$3,$4,now(),$5,now()) on conflict do nothing`, principal, route, key, reqHash, opPtr)
		if err != nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "保存幂等键失败"))
			return
		}
		if tag.RowsAffected() == 0 {
			rec, err := db.One[idemRecord](ctx, s.Store.Pool, `select request_hash, status_code, content_type, response_body, operation_id, processing_at
				from idempotency_keys where principal=$1 and route=$2 and key=$3`, principal, route, key)
			if err != nil {
				s.logger.Error("读取幂等记录失败", "error", err, "route", route)
				httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取幂等记录失败"))
				return
			}
			if rec.RequestHash != reqHash {
				httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "idempotency_conflict", "同一 Idempotency-Key 提交了不同请求体"))
				return
			}
			if rec.StatusCode != nil && rec.Body != nil {
				if rec.ContentType != nil {
					w.Header().Set("Content-Type", *rec.ContentType)
				}
				if rec.OperationID != nil {
					w.Header().Set("X-Operation-Id", *rec.OperationID)
				}
				w.Header().Set("Idempotent-Replayed", "true")
				w.Header().Set("Cache-Control", "no-store")
				w.WriteHeader(*rec.StatusCode)
				_, _ = w.Write([]byte(*rec.Body))
				return
			}
			// 无结果的占位：租约未过期则判定为处理中；超时则原子回收后继续执行。
			if rec.ProcessingAt != nil && time.Since(*rec.ProcessingAt) < idempotencyLease {
				httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "processing", "相同幂等键的请求正在处理中，请稍后重试"))
				return
			}
			claim, err := s.Store.Pool.Exec(ctx, `update idempotency_keys set processing_at=now(), operation_id=$4
				where principal=$1 and route=$2 and key=$3 and status_code is null and response_body is null
				  and (processing_at is null or processing_at < now() - interval '5 minutes')`,
				principal, route, key, opPtr)
			if err != nil {
				httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "回收幂等租约失败"))
				return
			}
			if claim.RowsAffected() != 1 {
				httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "processing", "相同幂等键的请求正在处理中，请稍后重试"))
				return
			}
		}
		rw := &recordingWriter{ResponseWriter: w}
		next.ServeHTTP(rw, r)
		if rw.status == 0 {
			rw.status = http.StatusOK
		}
		ct := rw.Header().Get("Content-Type")
		respOpID := rw.Header().Get("X-Operation-Id")
		var respOpPtr *string
		if respOpID != "" {
			respOpPtr = &respOpID
		}
		bodyCopy := rw.body.String()
		_, err = s.Store.Pool.Exec(context.Background(), `update idempotency_keys
			set status_code=$4, content_type=$5, response_body=$6, operation_id=coalesce($7, operation_id), processing_at=null
			where principal=$1 and route=$2 and key=$3`,
			principal, route, key, rw.status, ct, bodyCopy, respOpPtr)
		if err != nil {
			s.logger.Error("保存幂等响应失败", "error", err)
		}
	})
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	return r.RemoteAddr
}

func shortHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:8])
}

// ---------- 错误与响应辅助 ----------

func (s *Server) writeErr(w http.ResponseWriter, r *http.Request, err error) {
	httpx.WriteError(w, r, err)
}

func (s *Server) ok(w http.ResponseWriter, r *http.Request, status int, v any) {
	httpx.WriteJSON(w, status, v)
}

func (s *Server) notFound() error {
	return httpx.Err(http.StatusNotFound, "not_found", "对象不存在")
}

func (s *Server) invalid(msg string) error {
	return httpx.Err(http.StatusBadRequest, "invalid", msg)
}

func (s *Server) conflict(code, msg string) error {
	return httpx.Err(http.StatusConflict, code, msg)
}

func (s *Server) forbidden(msg string) error {
	return httpx.Err(http.StatusForbidden, "forbidden", msg)
}

// requireOwnActive 重新校验账号状态。
func (s *Server) requireActive(r *http.Request, a *auth.Actor) error {
	if a.User.Status != "active" {
		return httpx.Err(http.StatusForbidden, "account_disabled", "账号已被禁用")
	}
	return nil
}

// spaHandler 提供构建后的 SPA：静态文件 + 子路径回退 index.html；/api、/oauth、/mcp 不参与回退。
func (s *Server) spaHandler() http.Handler {
	dist := s.webRoot
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.NotFound(w, r)
			return
		}
		p := r.URL.Path
		if strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/oauth/") ||
			strings.HasPrefix(p, "/.well-known/") || p == "/mcp" {
			httpx.WriteError(w, r, s.notFound())
			return
		}
		if dist == "" {
			httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "not_found", "前端未构建；请设置 YAJI_WEB_DIST 或使用 API"))
			return
		}
		root, err := filepath.Abs(dist)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		clean := filepath.Clean("/" + strings.TrimPrefix(p, "/"))
		file := filepath.Join(root, filepath.FromSlash(clean))
		if !strings.HasPrefix(file, root+string(filepath.Separator)) && file != root {
			http.NotFound(w, r)
			return
		}
		if st, err := os.Stat(file); err == nil && !st.IsDir() {
			http.ServeFile(w, r, file)
			return
		}
		// 无扩展名的子路径回退到 index.html；带扩展名缺失则 404，避免把资源错误当页面。
		if strings.Contains(filepath.Base(p), ".") {
			http.NotFound(w, r)
			return
		}
		index := filepath.Join(root, "index.html")
		if _, err := os.Stat(index); err != nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "not_found", "前端构建产物不存在"))
			return
		}
		http.ServeFile(w, r, index)
	})
}

// resolveWebRoot 将 YAJI_WEB_DIST 解析为稳定路径：支持从 backend/ 或仓库根启动，
// 也支持绝对路径与可执行文件旁的构建产物。避免把 "web/dist" 错误解析成 backend/web/dist。
func resolveWebRoot(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	candidates := []string{}
	if filepath.IsAbs(raw) {
		candidates = append(candidates, raw)
	} else {
		cwd, err := os.Getwd()
		if err == nil {
			base := cwd
			for i := 0; i < 6; i++ {
				candidates = append(candidates, filepath.Join(base, filepath.FromSlash(raw)))
				parent := filepath.Dir(base)
				if parent == base {
					break
				}
				base = parent
			}
		}
		if exe, err := os.Executable(); err == nil {
			exeDir := filepath.Dir(exe)
			candidates = append(candidates,
				filepath.Join(exeDir, filepath.FromSlash(raw)),
				filepath.Join(filepath.Dir(exeDir), filepath.FromSlash(raw)),
			)
		}
	}
	for _, cand := range candidates {
		if st, err := os.Stat(cand); err == nil && st.IsDir() {
			return cand
		}
	}
	// 保持原值用于错误提示；不存在时 spaHandler 返回可读 JSON 错误。
	return raw
}

// 保持 errors 导入用于未来错误包装。
var _ = errors.Is
