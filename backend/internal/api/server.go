// Package api 实现雅集 HTTP 传输与业务编排：路由、中间件、审计、幂等、审批与
// MCP 工具后端。授权事实/视角统一经 internal/access 适配，结论由 internal/policy
// 给出；Web、HTTP Agent 与 MCP 工具共享同一套服务方法。
package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
	"yaji/internal/ldap"
	"yaji/internal/model"
	"yaji/internal/notifications"
	"yaji/internal/policy"
	"yaji/internal/registry"
	"yaji/internal/storage"
)

type actorCtxKey struct{}
type opResultCtxKey struct{}

type opResult struct {
	data map[string]any
}

// Server 聚合依赖并提供 HTTP handler 与 MCP 后端。
type Server struct {
	Cfg   *config.Config
	Store *db.Store
	Blob  storage.Store
	Auth  *auth.Service
	LDAP  *ldap.Service

	mux     *http.ServeMux
	handler http.Handler
	logger  *slog.Logger
	webRoot string

	limiters  apiRateLimiters
	health    healthOverrides
	startedAt time.Time
}

// New 构造 Server。调用方需先完成迁移与 bucket 初始化。
func New(cfg *config.Config, store *db.Store, blob storage.Store) *Server {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	normalizeRuntimeConfig(cfg)
	s := &Server{Cfg: cfg, Store: store, Blob: blob, Auth: auth.New(store, cfg), mux: http.NewServeMux(), logger: logger,
		webRoot: resolveWebRoot(cfg.WebDist), startedAt: time.Now().UTC()}
	if cfg.LDAPEnabled {
		svc, err := ldap.New(ldap.Settings{
			URL: cfg.LDAPURL, CAFile: cfg.LDAPCAFile,
			BindDN: cfg.LDAPBindDN, BindPassword: cfg.LDAPBindPassword,
			BaseDN: cfg.LDAPBaseDN, UserFilter: cfg.LDAPUserFilter,
			UsernameAttr: cfg.LDAPUsernameAttr, DisplayNameAttr: cfg.LDAPDisplayAttr,
			EmailAttr: cfg.LDAPEmailAttr, StableIDAttr: cfg.LDAPStableIDAttr,
			GroupBaseDN: cfg.LDAPGroupBaseDN, GroupFilter: cfg.LDAPGroupFilter,
			InstanceID: cfg.LDAPInstanceID, AllowInsecure: cfg.LDAPAllowInsecure,
			Timeout: cfg.LDAPTimeout,
		})
		if err != nil {
			logger.Error("LDAP 配置无效，目录登录不可用（本地登录不受影响）", "error", err)
		} else {
			s.LDAP = svc
			logger.Info("LDAP 目录登录已配置", "directory", svc.InstanceID(), "trustedCA", svc.HasTrustedCA())
		}
	}
	s.initRateLimiters()
	s.routes()
	s.handler = s.middleware(s.mux)
	return s
}

// normalizeRuntimeConfig 为直接构造 Config 的嵌入式/测试调用补齐有安全默认值的
// 运行时字段；生产 Load 已校验，这里只做幂等兜底，不改变显式配置。
func normalizeRuntimeConfig(cfg *config.Config) {
	if cfg == nil {
		return
	}
	if cfg.UploadGrantTTL <= 0 {
		cfg.UploadGrantTTL = 5 * time.Minute
	}
	if cfg.UploadCompletionLease <= 0 {
		cfg.UploadCompletionLease = 2 * time.Minute
	}
	if cfg.UploadStateTTL <= 0 {
		cfg.UploadStateTTL = 24 * time.Hour
	}
	if cfg.UploadMaxActiveBytesPerOwner <= 0 {
		cfg.UploadMaxActiveBytesPerOwner = 256 << 20
	}
	if strings.TrimSpace(cfg.MCPResource) == "" {
		cfg.MCPResource = strings.TrimRight(cfg.PublicOrigin, "/") + "/mcp"
	}
	if len(cfg.MCPAllowedOrigins) == 0 && cfg.PublicOrigin != "" {
		cfg.MCPAllowedOrigins = []string{strings.TrimRight(cfg.PublicOrigin, "/")}
	}
}

func (s *Server) Handler() http.Handler { return s.handler }

// Routes 注册路由。随着领域实现逐步增加。
func (s *Server) routes() {
	m := s.mux
	// 健康检查：主服务状态 + 统计聚合摘要；不含最近错误详情/个体数据。
	m.HandleFunc("GET /healthz", s.handleHealthz)

	// 身份与会话
	m.HandleFunc("GET /api/auth/session", s.handleAuthSession)
	m.HandleFunc("POST /api/auth/register", s.handleRegister)
	m.HandleFunc("POST /api/auth/login", s.handleLogin)
	m.HandleFunc("POST /api/auth/logout", s.handleLogout)
	m.HandleFunc("POST /api/auth/ldap", s.handleLDAPLogin)
	m.HandleFunc("GET /api/auth/ldap", s.handleLDAPInfo)
	m.HandleFunc("POST /api/auth/oidc", s.handleOIDCNotImplemented)
	m.HandleFunc("GET /api/auth/oidc", s.handleOIDCNotImplemented)
	m.HandleFunc("GET /api/me", s.handleMe)
	m.HandleFunc("POST /api/me/password", s.handleChangePassword)
	m.HandleFunc("GET /api/me/identities", s.handleIdentities)
	m.HandleFunc("POST /api/me/identities/ldap/bind", s.handleLDAPBind)

	// 作品、版本、发现
	m.HandleFunc("GET /api/gallery", s.handleGallery)
	m.HandleFunc("PUT /api/works/{workId}/versions/{versionId}/pick", s.handleGalleryPick)
	m.HandleFunc("GET /api/works", s.handleListWorks)
	m.HandleFunc("POST /api/works", s.handleCreateWork)
	m.HandleFunc("GET /api/works/{workId}", s.handleGetWork)
	// P1 统计：公开聚合计数，views 为公开聚合（analytics 包负责采集与去重）。
	m.HandleFunc("GET /api/works/{workId}/stats", s.handleWorkStats)
	// P3 运营统计：owner/admin 聚合；CSV 导出；账户级看板。
	m.HandleFunc("GET /api/me/analytics", s.handleMyAnalytics)
	m.HandleFunc("GET /api/me/analytics/export.csv", s.handleMyAnalyticsCSV)
	m.HandleFunc("GET /api/works/{workId}/analytics", s.handleWorkAnalytics)
	m.HandleFunc("GET /api/works/{workId}/analytics/export.csv", s.handleWorkAnalyticsCSV)
	m.HandleFunc("GET /api/admin/analytics", s.handleAdminAnalytics)
	m.HandleFunc("PATCH /api/works/{workId}", s.handlePatchWork)
	m.HandleFunc("POST /api/works/{workId}/archive", s.handleArchiveWork)
	m.HandleFunc("POST /api/works/{workId}/unarchive", s.handleUnarchiveWork)
	m.HandleFunc("DELETE /api/works/{workId}", s.handleDeleteWork)
	m.HandleFunc("GET /api/works/{workId}/cover", s.handleGetCover)
	m.HandleFunc("POST /api/works/{workId}/cover", s.handleUploadCover)
	m.HandleFunc("PATCH /api/works/{workId}/cover", s.handleSetCover)
	m.HandleFunc("GET /api/works/{workId}/versions/{versionId}/action-preview", s.handleActionPreview)
	m.HandleFunc("GET /api/works/{workId}/versions/{versionId}/recipe", s.handleRecipe)
	m.HandleFunc("GET /api/works/{workId}/versions/{versionId}/showcase", s.handleShowcase)
	m.HandleFunc("GET /api/works/{workId}/versions/{versionId}/reuse", s.handleReuseOptions)
	m.HandleFunc("GET /api/works/{workId}/versions/{versionId}/reuse/preview", s.handleReusePreview)
	m.HandleFunc("GET /api/works/{workId}/versions/{versionId}/quality", s.handleVersionQuality)
	m.HandleFunc("GET /api/works/{workId}/versions", s.handleListVersions)
	m.HandleFunc("POST /api/works/{workId}/versions", s.handleCreateVersion)
	m.HandleFunc("POST /api/works/{workId}/versions/{versionId}/publish", s.handlePublishVersion)
	m.HandleFunc("PATCH /api/works/{workId}/versions/{versionId}", s.handlePatchVersion)
	m.HandleFunc("DELETE /api/works/{workId}/versions/{versionId}", s.handleDeleteVersionDraft)
	m.HandleFunc("POST /api/works/{workId}/versions/{versionId}/withdraw", s.handleWithdrawVersion)
	m.HandleFunc("POST /api/works/{workId}/appeals", s.handleCreateAppeal)
	m.HandleFunc("GET /api/me/appeals", s.handleMyAppeals)
	m.HandleFunc("GET /api/works/{workId}/moderation", s.handleWorkModeration)
	m.HandleFunc("POST /api/works/{workId}/versions/{versionId}/evidence", s.handleRecordEvidence)
	m.HandleFunc("POST /api/works/{workId}/versions/{versionId}/license-confirmation", s.handleConfirmLicense)
	m.HandleFunc("POST /api/works/{workId}/versions/{versionId}/reissue", s.handleReissueVersion)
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
	m.HandleFunc("GET /api/me/impact", s.handleCreatorImpact)
	m.HandleFunc("GET /api/me/bookmarks", s.handleMyBookmarks)
	m.HandleFunc("GET /api/me/following", s.handleMyFollowing)

	// 用户空间与关注
	m.HandleFunc("GET /api/users/{userId}", s.handleGetUser)
	m.HandleFunc("GET /api/users/{userId}/works", s.handleListUserWorks)
	m.HandleFunc("GET /api/users/{userId}/exhibition", s.handleGetExhibition)
	m.HandleFunc("GET /api/users/{userId}/art/{slot}", s.handleCreatorArt)
	m.HandleFunc("PATCH /api/me/exhibition", s.handleEditExhibition)
	m.HandleFunc("GET /api/me/curations/{versionId}", s.handleCuration)
	m.HandleFunc("PUT /api/me/curations/{versionId}", s.handleCuration)
	m.HandleFunc("POST /api/users/{userId}/follow", s.handleFollowUser)
	m.HandleFunc("DELETE /api/users/{userId}/follow", s.handleFollowUser)

	// 传输：单文件 + 分片/续传 + complete（契约 §10.7）。
	// 上传 ID/URL 本身不授权，每个字节请求都重新校验同主体授权与摘要。
	m.HandleFunc("POST /api/transfers/uploads", s.handleCreateUpload)
	m.HandleFunc("PUT /api/transfers/uploads/{uploadId}", s.handlePutUpload)
	m.HandleFunc("PUT /api/transfers/uploads/{uploadId}/parts/{partNo}", s.handlePutUploadPart)
	m.HandleFunc("POST /api/transfers/uploads/{uploadId}/complete", s.handleCompleteUpload)
	m.HandleFunc("GET /api/transfers/uploads/{uploadId}", s.handleUploadStatus)
	m.HandleFunc("GET /api/transfers/downloads/{token}", s.handleDownload)
	// 远程 MCP 新字节入口：只接受 X-Yaji-Transfer-Token；不进入通用认证/操作/幂等中间件。
	m.HandleFunc("PUT /api/transfers/ingress/{uploadId}", s.handleIngressPutUpload)
	m.HandleFunc("PUT /api/transfers/ingress/{uploadId}/parts/{partNo}", s.handleIngressPutPart)

	// P2 Issues（docs/api-contract.md §6.1）：公开匿名只读、内部 404、写走 policy。
	m.HandleFunc("GET /api/works/{workId}/issues", s.handleListIssues)
	m.HandleFunc("POST /api/works/{workId}/issues", s.handleCreateIssue)
	m.HandleFunc("GET /api/works/{workId}/issues/{number}", s.handleGetIssue)
	m.HandleFunc("PATCH /api/works/{workId}/issues/{number}", s.handlePatchIssue)
	m.HandleFunc("DELETE /api/works/{workId}/issues/{number}", s.handleDeleteIssue)
	m.HandleFunc("GET /api/issues/{issueId}", s.handleGetIssueByID)
	m.HandleFunc("POST /api/issues/{issueId}/comments", s.handleCreateIssueComment)
	m.HandleFunc("PATCH /api/issues/{issueId}/comments/{commentId}", s.handlePatchIssueComment)
	m.HandleFunc("DELETE /api/issues/{issueId}/comments/{commentId}", s.handleDeleteIssueComment)
	m.HandleFunc("GET /api/works/{workId}/labels", s.handleListIssueLabels)
	m.HandleFunc("POST /api/works/{workId}/labels", s.handleCreateIssueLabel)
	m.HandleFunc("PATCH /api/works/{workId}/labels/{labelId}", s.handlePatchIssueLabel)
	m.HandleFunc("DELETE /api/works/{workId}/labels/{labelId}", s.handleDeleteIssueLabel)
	m.HandleFunc("GET /api/me/issues", s.handleMyIssues)

	// 作品话题：独立于维护 Issue；按作品可见性复核读写与举报权限。
	m.HandleFunc("GET /api/works/{workId}/topics", s.handleListTopics)
	m.HandleFunc("POST /api/works/{workId}/topics", s.handleCreateTopic)
	m.HandleFunc("GET /api/topics/{topicId}", s.handleGetTopic)
	m.HandleFunc("POST /api/topics/{topicId}/replies", s.handleCreateTopicReply)
	m.HandleFunc("POST /api/topics/{topicId}/issues", s.handleTopicIssue)
	m.HandleFunc("POST /api/admin/topics/{topicId}/moderate", s.handleAdminModerateTopic)
	m.HandleFunc("DELETE /api/admin/topics/{topicId}/replies/{replyId}", s.handleAdminDeleteTopicReply)

	// P2 举报与治理（docs/api-contract.md §6.2/§6.4）：举报永远私密，不自动下架内容。
	m.HandleFunc("POST /api/works/{workId}/reports", s.handleSubmitReport)
	m.HandleFunc("GET /api/me/reports", s.handleMyReports)
	m.HandleFunc("GET /api/admin/reports", s.handleAdminReports)
	m.HandleFunc("POST /api/admin/reports/{reportId}/decide", s.handleAdminDecideReport)
	m.HandleFunc("POST /api/admin/issues/{issueId}/moderate", s.handleAdminModerateIssue)
	m.HandleFunc("DELETE /api/admin/issues/{issueId}/comments/{commentId}", s.handleAdminDeleteIssueComment)

	// P2 通知（docs/api-contract.md §6.3）：只能读/标记自己的通知。
	m.HandleFunc("GET /api/me/notifications", s.handleListNotifications)
	m.HandleFunc("POST /api/me/notifications/read", s.handleMarkNotificationsRead)
	m.HandleFunc("GET /api/me/notifications/preferences", s.handleNotificationPreferences)
	m.HandleFunc("PUT /api/me/notifications/preferences", s.handleNotificationPreferences)
	// P2 只读镜像健康摘要（docs/api-contract.md §4.1）：admin only，未配置 configured=false。
	m.HandleFunc("GET /api/admin/mirror", s.handleAdminMirror)

	// 审批
	m.HandleFunc("GET /api/approvals", s.handleListApprovals)
	m.HandleFunc("GET /api/approvals/{id}", s.handleGetApproval)
	m.HandleFunc("POST /api/approvals/{id}/approve", s.handleApprove)
	m.HandleFunc("POST /api/approvals/{id}/deny", s.handleDeny)

	// 管理
	m.HandleFunc("GET /api/admin/overview", s.handleAdminOverview)
	m.HandleFunc("GET /api/admin/works", s.handleAdminWorks)
	m.HandleFunc("POST /api/admin/works/{workId}/feature", s.handleFeatureWork)
	// P1 治理：管理员直接下架/恢复（不返回 202、不再走 approvals 撤回审批）。
	m.HandleFunc("POST /api/admin/works/{workId}/takedown", s.handleAdminTakedownWork)
	m.HandleFunc("POST /api/admin/works/{workId}/restore", s.handleAdminRestoreWork)
	m.HandleFunc("POST /api/admin/works/{workId}/versions/{versionId}/takedown", s.handleAdminTakedownVersion)
	m.HandleFunc("POST /api/admin/works/{workId}/versions/{versionId}/restore", s.handleAdminRestoreVersion)
	m.HandleFunc("GET /api/admin/appeals", s.handleAdminAppeals)
	m.HandleFunc("POST /api/admin/appeals/{appealId}/decide", s.handleAdminDecideAppeal)
	m.HandleFunc("GET /api/admin/moderation", s.handleAdminModeration)
	// P1 只读 Registry 健康（task-22）：管理员 401/403，只返回聚合计数，不返回对象 key。
	m.HandleFunc("GET /api/admin/registry", s.handleAdminRegistry)
	m.HandleFunc("GET /api/admin/members", s.handleAdminMembers)
	m.HandleFunc("POST /api/admin/members/{userId}/disable", s.handleDisableMember)
	m.HandleFunc("POST /api/admin/members/{userId}/enable", s.handleEnableMember)
	m.HandleFunc("GET /api/audit", s.handleAudit)
	m.HandleFunc("GET /api/operations/{id}", s.handleOperation)
	m.HandleFunc("GET /api/jobs", s.handleJobs)

	// 包解析与协议（契约 §10.5）：公开只读，handler 在 packages_handlers.go/licenses_handlers.go。
	// 字面量 /api/packages/availability 优先于 /{owner}/{slug}（Go 1.22 ServeMux 精确匹配优先）。
	// 这些 handler 内部复用 workstate 守卫：private→404、takedown→410/404，不泄露存在性。
	m.HandleFunc("GET /api/packages/availability", s.handlePackageAvailability)
	m.HandleFunc("GET /api/packages/{owner}/{slug}", s.handlePackageMetadata)
	m.HandleFunc("GET /api/packages/{owner}/{slug}/{versionOrTag}", s.handlePackageResolve)
	m.HandleFunc("GET /api/packages/{owner}/{slug}/{version}/dist", s.handlePackageDist)
	m.HandleFunc("GET /api/licenses", s.handleListLicenses)

	// 只读 Registry：公开可读，不依赖 Cookie 会话；
	// 不提供公共 /blobs/{hash} 入口，分发一律按版本作用域（Registry/dist/files）。
	// /api/registry/* 由 registry 包注册；/api/packages/* 归 api 包 handler（上面），二者不重复。
	pkgAPI := registry.New(s.Cfg, s.Store, s.Blob)
	// P1-12：Registry 是公开匿名分发入口，dist 完整 200 成功后按同一 SafeRecord 计 install
	// （visitor 去重/owner 排除在 analytics 内部；失败不阻断响应）。
	pkgAPI.SetInstallRecorder(func(r *http.Request, work *model.Work, version *model.WorkVersion) {
		s.recordDownloadInstallEvent(r, work, version, s.actor(r))
	})
	pkgAPI.Register(m)

	// 未知 API 路径返回 JSON 404；同路径存在其他方法的路由时返回 405（不被兜底吞成 404）。
	m.HandleFunc(apiFallbackPattern, s.handleAPINotFound)
	m.Handle("/", s.spaHandler())
}

// apiFallbackPattern 是 /api/ 的兜底 pattern（只匹配未命中的 API 路径）。
const apiFallbackPattern = "/api/"

// handleAPINotFound 处理未命中的 API 路径。
//
// 因为 /api/ 兜底本身匹配所有方法，Go ServeMux 不会自动产出 405；这里用
// mux.Handler 探测同一路径在其他 HTTP 方法下是否有真实路由（pattern 不是兜底），
// 有则返回 405 + Allow，否则统一 JSON 404。兜底不得吞掉已注册路由。
func (s *Server) handleAPINotFound(w http.ResponseWriter, r *http.Request) {
	methods := []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}
	allowed := make([]string, 0, len(methods))
	for _, method := range methods {
		if method == r.Method {
			continue
		}
		probe := r.Clone(r.Context())
		probe.Method = method
		if _, pattern := s.mux.Handler(probe); pattern != "" && pattern != apiFallbackPattern {
			allowed = append(allowed, method)
		}
	}
	if len(allowed) > 0 {
		w.Header().Set("Allow", strings.Join(allowed, ", "))
		httpx.WriteError(w, r, httpx.Err(http.StatusMethodNotAllowed, "method_not_allowed",
			"该接口不支持 "+r.Method+" 方法"))
		return
	}
	httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "not_found", "接口不存在"))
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
	// 顺序遵循“先准入、后占资源”：
	//   requestID/安全头/recover/访问日志 → 来源粗限流 → 认证 → 幂等 → 操作记录
	//   → 上传提交后回收 → handler。
	// 认证必须先于幂等/操作：拒绝的请求不得先读完整 body 或写业务/操作记录。
	// 字节入口（旧 PUT 与新 ingress）不经过通用写操作和幂等中间件，只做专用准入。
	h := next
	h = s.operationMiddleware(h)
	h = s.idempotencyMiddleware(h)
	h = s.uploadCleanupMiddleware(h)
	h = s.authMiddleware(h)
	h = s.rateLimitMiddleware(h)
	h = s.accessLogMiddleware(h)
	h = s.recoverMiddleware(h)
	h = s.requestIDMiddleware(h)
	h = s.securityHeadersMiddleware(h)

	ingress := next
	ingress = s.recoverMiddleware(ingress)
	ingress = s.requestIDMiddleware(ingress)
	ingress = s.securityHeadersMiddleware(ingress)
	ingress = s.ingressAdmissionMiddleware(ingress)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isTransferIngressPath(r.URL.Path) {
			ingress.ServeHTTP(w, r)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// isTransferIngressPath 判定新上传字节入口：只接受专用 PUT 授权，
// 不进入通用认证/操作/幂等中间件，避免未授权请求先读 body 或落库。
func isTransferIngressPath(path string) bool {
	return strings.HasPrefix(path, "/api/transfers/ingress/")
}

// isLegacyByteTransferPath 判定旧上传字节入口：认证仍需要，但不得在认证前
// 建操作记录或读取请求体做幂等。
func isLegacyByteTransferPath(r *http.Request) bool {
	if r.Method != http.MethodPut {
		return false
	}
	p := r.URL.Path
	if !strings.HasPrefix(p, "/api/transfers/uploads/") {
		return false
	}
	rest := strings.TrimPrefix(p, "/api/transfers/uploads/")
	segs := strings.Split(rest, "/")
	// /api/transfers/uploads/{uploadId}            整包 PUT
	// /api/transfers/uploads/{uploadId}/parts/{n}  分片 PUT
	if len(segs) == 1 && segs[0] != "" {
		return true
	}
	return len(segs) == 3 && segs[0] != "" && segs[1] == "parts" && segs[2] != ""
}

// uploadCleanupMiddleware 为请求挂载“提交后才执行”的上传对象回收收集器（P1-18）。
// 位于幂等中间件外侧：只有幂等事务/业务事务成功提交且响应 2xx 后才真正删除 S3 对象；
// 事务回滚（如幂等结果写失败注入）时丢弃任务，行与对象保持一致，后续 sweeper 再清。
func (s *Server) uploadCleanupMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, hooks := withUploadCleanupHooks(r.Context())
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r.WithContext(ctx))
		if sw.status == 0 {
			sw.status = http.StatusOK
		}
		if sw.status >= 200 && sw.status < 300 {
			s.runUploadCleanupHooks(hooks)
			// 事务性通知在业务提交后投递；失败保留待重试，不影响响应。
			_, _, _ = notifications.Dispatch(context.WithoutCancel(ctx), s.Store, 50)
		}
	})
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
				s.logger.Error("request panic", "requestId", httpx.RequestID(r.Context()),
					"operationId", httpx.OperationID(r.Context()), "pattern", r.Pattern, "panic", fmt.Sprint(rec))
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
			"ms", time.Since(start).Milliseconds(), "requestId", httpx.RequestID(r.Context()),
			"operationId", httpx.OperationID(r.Context()))
	})
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		// /mcp 由 mcp.Handler 用自己的 MCPAuthenticator 验票，绝不经过 Cookie/通用 Bearer。
		needAuth := strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/oauth/authorize")
		if !needAuth {
			next.ServeHTTP(w, r)
			return
		}
		actor, authErr := s.resolveAPIActor(r)
		if authErr != nil {
			httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
			httpx.WriteError(w, r, authErr)
			return
		}
		if actor == nil {
			next.ServeHTTP(w, r)
			return
		}
		inner := r.WithContext(context.WithValue(r.Context(), actorCtxKey{}, actor))
		next.ServeHTTP(w, inner)
		r.Pattern = inner.Pattern
	})
}

// resolveAPIActor 是实例 /api 入口的认证：Cookie 会话照旧；Bearer 默认只接受
// 绑定实例 API 资源的 token。下载票据兑换路由是唯一显式例外：它按票据绑定
// 接受对应的 MCP resource token，但仍由 serveDownload 校验同一签发凭据。
func (s *Server) resolveAPIActor(r *http.Request) (*auth.Actor, *httpx.APIError) {
	if strings.TrimSpace(r.Header.Get("Authorization")) == "" {
		return s.Auth.ResolveCookieSession(r)
	}
	if isTicketRedemptionPath(r.URL.Path) {
		return s.Auth.ResolveBearer(r)
	}
	return s.Auth.ResolveAPIBearer(r)
}

func isTicketRedemptionPath(path string) bool {
	return strings.HasPrefix(path, "/api/transfers/downloads/")
}

// isAnonymousOperationPath 是允许在认证前登记操作/审计的认证自身入口。
func isAnonymousOperationPath(path string) bool {
	switch path {
	case "/api/auth/login", "/api/auth/register", "/api/auth/ldap":
		return true
	}
	return false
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

// operationMiddleware 为 /api 写请求建立操作记录；响应头携带 operationId。
func (s *Server) operationMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isWritePath(r) {
			next.ServeHTTP(w, r)
			return
		}
		actor := s.actor(r)
		// 认证前不得创建业务操作记录；仅登录/注册等认证自身入口允许匿名操作记录，
		// 以便它们保留审计链路。
		if actor == nil && !isAnonymousOperationPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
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
		_, err := s.Store.Exec(r.Context(), `insert into operations(id,action,actor_id,status,created_at,updated_at)
			values($1,$2,$3,'pending',$4,$4)`, opID, action, actorID, now)
		if err != nil {
			s.logger.Error("创建操作记录失败", "error", err)
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "无法创建操作记录"))
			return
		}
		w.Header().Set("X-Operation-Id", opID)
		ctx := httpx.WithOperationID(r.Context(), opID)
		ctx = context.WithValue(ctx, opResultCtxKey{}, &opResult{})
		inner := r.WithContext(ctx)
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, inner)
		r.Pattern = inner.Pattern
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
		res := opResultFrom(inner)
		var resultJSON any
		if res != nil && res.data != nil {
			resultJSON = res.data
		}
		pattern := r.Pattern
		if pattern != "" {
			action = pattern
		}
		update := func() error {
			_, err := s.Store.Exec(context.WithoutCancel(r.Context()), `update operations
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
	if opID == "" {
		// OAuth 授权页等无操作中间件的路径不写残缺审计；不伪造 operationId。
		return
	}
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
	_, err := s.Store.Exec(ctx, `insert into audit(id,operation_id,actor_id,actor_type,action,target_type,target_id,result,reason,meta,created_at)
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

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	return r.RemoteAddr
}

// realClientIP 解析真实客户端 IP：仅当直连地址属于 YAJI_TRUSTED_PROXY_CIDRS 时
// 才采信 X-Forwarded-For；否则忽略该头，防止外部伪造来源绕过限流/幂等/统计去重。
// 该值只用于内存 key 与 visitor HMAC 输入，不写日志、不落库。
func (s *Server) realClientIP(r *http.Request) string {
	if s.Cfg == nil {
		return clientIP(r)
	}
	return s.Cfg.ClientIP(r.RemoteAddr, r.Header.Get("X-Forwarded-For"))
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
