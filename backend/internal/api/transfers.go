package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/model"
	"yaji/internal/policy"
	"yaji/internal/storage"
	"yaji/internal/uploadgc"
	"yaji/internal/workstate"
)

var sha256Re = regexp.MustCompile(`^(?:sha256:)?([0-9a-fA-F]{64})$`)

func normalizeSHA256(v string) (string, bool) {
	m := sha256Re.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return "", false
	}
	return "sha256:" + strings.ToLower(m[1]), true
}

// Upload 传输层常量（docs/api-contract.md §10.7、设计 §5.5）。
//
// 单文件模式沿用 ≤10MiB 的旧上限；分片模式每片 5–10MiB，合计有内存合并的安全上限。
// 这些是传输层限制，不是作品包业务校验（版本创建仍由 artifacts/dist 校验包结构）。
const (
	maxSingleUploadBytes   int64 = 10 << 20
	minMultipartPartSize   int64 = 5 << 20
	maxMultipartPartSize   int64 = 10 << 20
	maxMultipartTotalBytes int64 = 100 << 20
	// maxActiveUploadsPerOwner 是机会式上传配额：TODO(p1) 后续按实例配置/账号等级分层，
	// 并接入限速中间件；当前先用固定上限阻止无限期占用临时对象。
	maxActiveUploadsPerOwner = 50
	// uploadCleanupBatch 是每次创建上传时顺带清理的过期上传条数（不做同步全表扫描）。
	uploadCleanupBatch = 20
	// uploadConsumedCleanupBatch 是每次机会式回收“已消费上传”的条数（P1-18，有界）。
	// 查询按 used_at 由新到旧，避免“最旧未标记行”长期占位导致清理常驻。
	uploadConsumedCleanupBatch = 20
)

var errUploadAlreadyCompleted = errors.New("upload already completed")

const (
	uploadModeSingle    = "single"
	uploadModeMultipart = "multipart"
)

type createUploadRequest struct {
	Filename     string `json:"filename"`
	Size         int64  `json:"size"`
	SHA256       string `json:"sha256"`
	Mode         string `json:"mode"`
	PartSize     int64  `json:"partSize"`
	TransferMode string `json:"transferMode"`
}

// uploadSessionView 是 POST /api/transfers/uploads 的响应。
// 契约 §10.7 的公共字段 + 分片模式的已收分片与（仅 Web 票据模式）分片地址模板。
type uploadSessionView struct {
	UploadID         string            `json:"uploadId"`
	Filename         string            `json:"filename"`
	Mode             string            `json:"mode"`
	PartSize         *int64            `json:"partSize"`
	PartCount        int64             `json:"partCount"`
	Parts            []uploadPartClaim `json:"parts"`
	URL              string            `json:"url"`
	Method           string            `json:"method"`
	Headers          map[string]string `json:"headers"`
	ExpiresAt        time.Time         `json:"expiresAt"`
	TransportAuth    string            `json:"transportAuth,omitempty"`
	PartsURLTemplate string            `json:"partsUrlTemplate,omitempty"`
	OperationID      string            `json:"operationId,omitempty"`
}

type uploadPartClaim struct {
	PartNo int64  `json:"partNo"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type uploadStatusView struct {
	UploadID      string    `json:"uploadId"`
	Filename      string    `json:"filename"`
	Status        string    `json:"status"`
	Mode          string    `json:"mode"`
	PartSize      *int64    `json:"partSize"`
	PartCount     int64     `json:"partCount"`
	ReceivedParts []int64   `json:"receivedParts"`
	MissingParts  []int64   `json:"missingParts"`
	SHA256        string    `json:"sha256"`
	Size          int64     `json:"size"`
	ExpiresAt     time.Time `json:"expiresAt"`
}

type completeUploadRequest struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// normalizeUploadMode 把空值视为 single；只接受 single|multipart。
func normalizeUploadMode(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", uploadModeSingle:
		return uploadModeSingle, true
	case uploadModeMultipart:
		return uploadModeMultipart, true
	default:
		return "", false
	}
}

// uploadPartLayout 计算分片布局：partSize 缺省取 5MiB，显式值必须落在 5–10MiB。
func uploadPartLayout(size, partSize int64) (int64, int64, *httpx.APIError) {
	if size < 1 {
		return 0, 0, httpx.Err(http.StatusBadRequest, "invalid", "上传大小必须为正整数")
	}
	if size > maxMultipartTotalBytes {
		// 传输层安全上限（合并分片需要整包进内存）。这是实现限制，不是作品包业务上限；
		// 413 + 独立错误码，便于客户端区分「包太大」与普通参数错误。
		return 0, 0, httpx.ErrDetails(http.StatusRequestEntityTooLarge, "upload_too_large",
			fmt.Sprintf("分片上传合计不能超过 %d MiB", maxMultipartTotalBytes>>20),
			map[string]any{"maxBytes": maxMultipartTotalBytes})
	}
	if partSize == 0 {
		partSize = minMultipartPartSize
	}
	if partSize < minMultipartPartSize || partSize > maxMultipartPartSize {
		return 0, 0, httpx.ErrDetails(http.StatusBadRequest, "invalid",
			fmt.Sprintf("分片大小必须为 %d–%d MiB", minMultipartPartSize>>20, maxMultipartPartSize>>20),
			map[string]any{"minBytes": minMultipartPartSize, "maxBytes": maxMultipartPartSize})
	}
	partCount := (size + partSize - 1) / partSize
	return partSize, partCount, nil
}

func (s *Server) handleCreateUpload(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireScope(r, auth.ScopePublish)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	agent, _ := r.Context().Value(agentToolContextKey{}).(bool)
	if agent && actor.AccessTokenID == "" {
		httpx.WriteError(w, r, httpx.Err(http.StatusUnauthorized, "invalid_token", "Agent 传输需要 OAuth Bearer"))
		return
	}
	var req createUploadRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if strings.TrimSpace(req.TransferMode) == transferModePutGrant {
		httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "put_grant_requires_mcp",
			"put_grant 新模式只能经 MCP 控制面创建；旧 REST/Web 传输不接受新模式"))
		return
	}
	req.Filename = normalizeMultipartFilename(req.Filename)
	if req.Filename == "" || req.Filename == "." || req.Filename == "/" {
		httpx.WriteError(w, r, s.invalid("filename 不能为空"))
		return
	}
	mode, ok := normalizeUploadMode(req.Mode)
	if !ok {
		httpx.WriteError(w, r, s.invalid("mode 只能是 single 或 multipart"))
		return
	}
	sha, ok := normalizeSHA256(req.SHA256)
	if !ok {
		httpx.WriteError(w, r, httpx.ErrDetails(http.StatusBadRequest, "invalid", "sha256 必须是 64 位十六进制或 sha256:<hex>", map[string]any{"field": "sha256"}))
		return
	}
	var partSize, partCount int64
	switch mode {
	case uploadModeSingle:
		if req.Size < 1 || req.Size > maxSingleUploadBytes {
			// S-01：超限在创建会话即拒绝（413），不能上传成功后才在消费/读取阶段失败。
			httpx.WriteError(w, r, httpx.ErrDetails(http.StatusRequestEntityTooLarge, "upload_too_large",
				fmt.Sprintf("单文件上传不能超过 %d MiB；更大内容请使用分片模式", maxSingleUploadBytes>>20),
				map[string]any{"maxBytes": maxSingleUploadBytes, "mode": mode}))
			return
		}
		partCount = 1
	default:
		var apiErr *httpx.APIError
		partSize, partCount, apiErr = uploadPartLayout(req.Size, req.PartSize)
		if apiErr != nil {
			httpx.WriteError(w, r, apiErr)
			return
		}
	}
	// 配额与插入在同一事务（账号级 advisory lock）内原子完成；过期对象机会式清理。
	s.cleanupExpiredUploadObjects(r.Context(), uploadCleanupBatch)
	s.cleanupConsumedUploads(r.Context(), uploadConsumedCleanupBatch)

	now := time.Now().UTC()
	upload := model.Upload{
		ID: ids.New("up"), OwnerID: actor.User.ID, Filename: req.Filename,
		ExpectedSize: req.Size, ExpectedSHA256: sha, Status: "pending", Mode: mode,
		ExpiresAt: now.Add(s.Cfg.UploadTTL), CreatedAt: now,
	}
	if mode == uploadModeMultipart {
		upload.PartSize = &partSize
		upload.PartCount = &partCount
	}
	token := ids.Token(32)
	upload.TokenHash = auth.HashToken(token)
	if agent {
		upload.AccessTokenID = &actor.AccessTokenID
	}
	// 临时对象统一放在 tmp/uploads/<uploadId>/ 下（storage 包内容寻址布局）；
	// 完成的分片在这里合并为单个临时对象，供 create_version 消费，原始分片随后删除。
	upload.StorageKey = storage.TmpUploadKey(upload.ID, "package")
	legacyMode := transferModeLegacy
	upload.TransferMode = &legacyMode
	err = s.insertUploadWithBudget(r.Context(), &upload)
	if err != nil {
		httpx.WriteError(w, r, httpx.AsAPIError(err))
		return
	}
	s.audit(r, "transfer.upload_create", "upload", upload.ID, "success", "",
		map[string]any{"filename": upload.Filename, "size": upload.ExpectedSize, "mode": upload.Mode,
			"partCount": partCount, "partSize": partSize})

	origin := strings.TrimRight(s.Cfg.PublicOrigin, "/")
	sessionURL := origin + "/api/transfers/uploads/" + upload.ID
	partsTemplate := sessionURL + "/parts/{partNo}"
	view := uploadSessionView{
		UploadID: upload.ID, Filename: upload.Filename, Mode: upload.Mode,
		PartCount: partCount, Parts: []uploadPartClaim{},
		URL: sessionURL, Method: http.MethodPut,
		Headers:   map[string]string{"Content-Type": "application/octet-stream"},
		ExpiresAt: upload.ExpiresAt,
	}
	if mode == uploadModeMultipart {
		view.PartSize = &partSize
	}
	if agent {
		view.TransportAuth = "oauth_bearer"
	} else {
		view.URL = sessionURL + "?token=" + url.QueryEscape(token)
		// 分片路径携带同一 token；multipart 客户端据此逐片直传，ID 本身不授权。
		partsTemplate = sessionURL + "/parts/{partNo}?token=" + url.QueryEscape(token)
	}
	if mode == uploadModeMultipart {
		view.PartsURLTemplate = partsTemplate
	}
	setOperationResult(r, map[string]any{"uploadId": upload.ID, "status": "pending", "mode": upload.Mode})
	view.OperationID = httpx.OperationID(r.Context())
	httpx.WriteJSON(w, http.StatusCreated, view)
}

// checkUploadQuota 是上传配额/限速的最小实现：同一账号的有效上传会话过多时返回 429。
// TODO(p1): 接入实例级配额、账号等级与按时间窗限速；错误码沿用通用 rate_limited。
func (s *Server) checkUploadQuota(ctx context.Context, ownerID string) error {
	var active int
	err := s.Store.QueryRow(ctx, `select count(*) from uploads
		where owner_id=$1 and expires_at>now() and status in ('pending','uploaded')`, ownerID).Scan(&active)
	if err != nil {
		return httpx.Err(http.StatusInternalServerError, "internal", "检查上传配额失败")
	}
	if active >= maxActiveUploadsPerOwner {
		return httpx.ErrDetails(http.StatusTooManyRequests, "rate_limited", "有效上传会话过多，请先完成或等待过期后再试",
			map[string]any{"limit": maxActiveUploadsPerOwner, "active": active,
				"nextSteps": []string{"完成已创建的上传任务或等待其过期后再创建新任务"}})
	}
	return nil
}

// cleanupExpiredUploadObjects 清理过期上传留下的临时对象（单文件对象 + 分片对象），
// 并在外层事务提交后删除 uploads 行作为“已清理”进度标记（S-02）：否则按最早 20 条
// 的查询会反复命中同一批行、游标永不推进。删除对象幂等；行删除失败保留等待下次重试。
// 未触发清理的过期会话仍返回 409 upload_expired；清理完成后变为 404。
func (s *Server) cleanupExpiredUploadObjects(ctx context.Context, limit int) {
	if limit <= 0 {
		return
	}
	uploads, err := db.All[model.Upload](ctx, s.Store,
		`select * from uploads where expires_at < now() and status <> 'used' order by expires_at limit $1`, limit)
	if err != nil {
		s.logger.Warn("扫描过期上传失败", "error", err)
		return
	}
	for i := range uploads {
		s.deleteUploadObjects(ctx, &uploads[i])
		id := uploads[i].ID
		// S-02：对象删除成功后删除行作为“已清理”进度标记，避免按最早 20 条的查询反复命中
		// 同一批已清理行而永不推进；事务回滚时行恢复，下次 sweep 幂等重试（对象 NotFound 忽略）。
		removeRow := func() {
			if _, err := s.Store.Exec(context.Background(),
				`delete from uploads where id=$1 and status <> 'used'`, id); err != nil {
				s.logger.Warn("删除已清理过期上传行失败，等待重试", "uploadId", id, "error", err)
			}
		}
		if !addPostCommitAction(ctx, removeRow) {
			removeRow()
		}
	}
}

// deleteUploadObjects 删除上传的临时对象与分片对象（不删数据库行）。幂等。
func (s *Server) deleteUploadObjects(ctx context.Context, upload *model.Upload) {
	if upload == nil {
		return
	}
	if upload.StorageKey != "" {
		if err := s.Blob.Delete(ctx, upload.StorageKey); err != nil && !errors.Is(err, storage.ErrNotFound) {
			s.logger.Warn("删除上传临时对象失败", "uploadId", upload.ID, "error", err)
		}
	}
	parts, err := db.All[model.UploadPart](ctx, s.Store, `select * from upload_parts where upload_id=$1`, upload.ID)
	if err != nil {
		s.logger.Warn("读取上传分片失败", "uploadId", upload.ID, "error", err)
		return
	}
	for i := range parts {
		if err := s.Blob.Delete(ctx, parts[i].StorageKey); err != nil && !errors.Is(err, storage.ErrNotFound) {
			s.logger.Warn("删除上传分片失败", "uploadId", upload.ID, "partNo", parts[i].PartNo, "error", err)
		}
	}
}

// uploadCleanupHooks 收集“提交成功后才允许执行”的上传对象回收任务（P1-18）。
// 关键背景：API handler 可能运行在外层幂等事务（db.InTransaction 绑定 ctx）中；
// 在事务内直接删除 S3 对象会在事务回滚后造成“行仍在、对象已删”的不一致。
// 因此 handler 只登记，待最外层确认 2xx（事务已提交）后再用独立 context 执行。
type uploadCleanupHooksKey struct{}

type uploadCleanupHooks struct {
	mu      sync.Mutex
	ids     []string
	actions []func()
}

// addPostCommitAction 登记“事务提交成功后才执行”的副作用（S-02：分片删除、过期行回收等）。
// 无 hooks 上下文（例如直接调用 handler 的单测）返回 false，由调用方立即执行。
func addPostCommitAction(ctx context.Context, fn func()) bool {
	hooks, _ := ctx.Value(uploadCleanupHooksKey{}).(*uploadCleanupHooks)
	if hooks == nil || fn == nil {
		return false
	}
	hooks.mu.Lock()
	hooks.actions = append(hooks.actions, fn)
	hooks.mu.Unlock()
	return true
}

// withUploadCleanupHooks 把回收任务收集器挂到 ctx；middleware/MCP 入口使用。
func withUploadCleanupHooks(ctx context.Context) (context.Context, *uploadCleanupHooks) {
	hooks := &uploadCleanupHooks{}
	return context.WithValue(ctx, uploadCleanupHooksKey{}, hooks), hooks
}

// addUploadCleanupHook 登记待回收 uploadId（去重）。无收集器时返回 false。
func addUploadCleanupHook(ctx context.Context, uploadID string) bool {
	hooks, _ := ctx.Value(uploadCleanupHooksKey{}).(*uploadCleanupHooks)
	if hooks == nil || uploadID == "" {
		return false
	}
	hooks.mu.Lock()
	defer hooks.mu.Unlock()
	for _, existing := range hooks.ids {
		if existing == uploadID {
			return true
		}
	}
	hooks.ids = append(hooks.ids, uploadID)
	return true
}

// runUploadCleanupHooks 在事务已提交后执行登记的回收任务；使用独立 ctx（不携带
// 已提交/已关闭的事务绑定），失败只告警，等待 sweeper 重试。
func (s *Server) runUploadCleanupHooks(hooks *uploadCleanupHooks) {
	if hooks == nil {
		return
	}
	hooks.mu.Lock()
	ids := append([]string(nil), hooks.ids...)
	actions := append([]func(){}, hooks.actions...)
	hooks.ids = nil
	hooks.actions = nil
	hooks.mu.Unlock()
	for _, id := range ids {
		if err := s.cleanupConsumedUploadNow(context.Background(), id); err != nil {
			s.logger.Warn("回收已消费上传失败，保留行等待重试", "uploadId", id, "error", err)
		}
	}
	// S-02：提交后才删除分片/过期行等副作用；失败只告警，后续 sweeper 兜底。
	for _, action := range actions {
		action()
	}
}

// CleanupConsumedUpload 在“创建版本”事务提交后回收已消费的原始上传（P1-18）。
//
// 语义：
//   - 只处理 status='used' 的上传（created_version 已在同一事务标记消费）；
//   - 删除原始对象与全部分片对象，成功后删除 uploads 行作为“清理完成”标记；
//   - 幂等：行已不存在直接返回 nil；对象已不存在（storage.ErrNotFound）视为已删除；
//   - 可重试：任一对象删除失败返回 error 并保留行，由 bounded sweeper 重试；
//   - 调用方必须把清理失败当作“可重试告警”，不得阻断已提交版本的响应。
func (s *Server) CleanupConsumedUpload(ctx context.Context, uploadID string) error {
	if strings.TrimSpace(uploadID) == "" {
		return nil
	}
	// 存在提交后收集器时（HTTP middleware / MCP 幂等入口）只登记，等事务提交后再删；
	// 避免外层幂等事务回滚时已删除 S3 对象造成不一致。
	if addUploadCleanupHook(ctx, uploadID) {
		return nil
	}
	return s.cleanupConsumedUploadNow(ctx, uploadID)
}

// cleanupConsumedUploadNow 立即执行回收（无外层事务时可直接调用；sweeper 也用它）。
func (s *Server) cleanupConsumedUploadNow(ctx context.Context, uploadID string) error {
	if strings.TrimSpace(uploadID) == "" {
		return nil
	}
	upload, err := db.One[model.Upload](ctx, s.Store, `select * from uploads where id=$1`, uploadID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil // 已清理（幂等）
		}
		return fmt.Errorf("读取已消费上传失败: %w", err)
	}
	if upload.Status != "used" {
		// 未消费（pending/uploaded）不属于回收范围；避免误删仍在创建版本中的字节。
		return nil
	}
	if err := s.removeUploadObjects(ctx, upload); err != nil {
		return err
	}
	if transferModeOf(upload) == transferModePutGrant {
		// 新模式保留终态回执行到明确保留期，原键重放/状态查询仍可返回已提交结果；
		// 对象引用清空，行不再持有可复活上传的字节。
		if _, err := s.Store.Exec(ctx, `update uploads set storage_key='', used_at=coalesce(used_at, now()),
			state_expires_at=coalesce(state_expires_at, now()) where id=$1 and status='used'`, upload.ID); err != nil {
			return fmt.Errorf("清空已消费上传对象引用失败: %w", err)
		}
		s.logger.Info("已回收已消费上传的原始对象（保留回执）", "uploadId", upload.ID, "ownerId", upload.OwnerID)
		return nil
	}
	if _, err := s.Store.Exec(ctx, `delete from uploads where id=$1 and status='used'`, upload.ID); err != nil {
		return fmt.Errorf("删除已消费上传行失败: %w", err)
	}
	s.logger.Info("已回收已消费上传的原始对象", "uploadId", upload.ID, "ownerId", upload.OwnerID)
	return nil
}

// removeUploadObjects 严格删除上传原始对象与分片对象；任何非 NotFound 错误都会返回，
// 用于“可重试”语义（deleteUploadObjects 是过期清理的 best-effort 变体）。
func (s *Server) removeUploadObjects(ctx context.Context, upload *model.Upload) error {
	if upload == nil {
		return nil
	}
	if upload.StorageKey != "" {
		if err := s.Blob.Delete(ctx, upload.StorageKey); err != nil && !errors.Is(err, storage.ErrNotFound) {
			return fmt.Errorf("删除上传对象 %s 失败: %w", upload.StorageKey, err)
		}
	}
	parts, err := db.All[model.UploadPart](ctx, s.Store, `select * from upload_parts where upload_id=$1`, upload.ID)
	if err != nil {
		return fmt.Errorf("读取上传分片失败: %w", err)
	}
	for i := range parts {
		if err := s.Blob.Delete(ctx, parts[i].StorageKey); err != nil && !errors.Is(err, storage.ErrNotFound) {
			return fmt.Errorf("删除分片 %s 失败: %w", parts[i].StorageKey, err)
		}
	}
	return nil
}

// cleanupConsumedUploads 机会式重试回收已消费上传（bounded）。按 used_at 由新到旧取一批，
// 避免“最旧未标记行”常驻阻塞；单条失败只告警，不影响新上传创建。
func (s *Server) cleanupConsumedUploads(ctx context.Context, limit int) {
	if limit <= 0 {
		return
	}
	rows, err := db.All[model.Upload](ctx, s.Store,
		`select * from uploads where status='used' order by used_at desc nulls last, id desc limit $1`, limit)
	if err != nil {
		s.logger.Warn("扫描已消费上传失败", "error", err)
		return
	}
	for i := range rows {
		// 走统一入口：若当前请求在外层事务中，则登记到提交后再删，避免回滚不一致。
		if err := s.CleanupConsumedUpload(ctx, rows[i].ID); err != nil {
			s.logger.Warn("回收已消费上传失败，保留行等待重试", "uploadId", rows[i].ID, "error", err)
		}
	}
}

// authorizeUploadRequest 重新校验上传会话的请求主体：ID 本身不授权。
//
//   - Agent 签发（access_token_id 非空）：必须是同一账号、仍有效、带 yaji:publish 的 Bearer；
//   - Web/票据：同一账号 Cookie 会话（CSRF 已由认证层强制），或匹配的上传 token；
//   - 其他主体统一 403/404，不泄露上传任务内容。
func (s *Server) authorizeUploadRequest(r *http.Request, upload *model.Upload, scope string) error {
	actor := s.actor(r)
	if upload.AccessTokenID != nil {
		if !s.canUseAgentTransfer(r.Context(), actor, upload.OwnerID, upload.AccessTokenID, scope) {
			return s.notFound()
		}
		return nil
	}
	if token := r.URL.Query().Get("token"); token != "" {
		if subtle.ConstantTimeCompare([]byte(auth.HashToken(token)), []byte(upload.TokenHash)) != 1 {
			return httpx.Err(http.StatusForbidden, "forbidden", "上传令牌无效")
		}
		if actor != nil && actor.User.ID != upload.OwnerID {
			return httpx.Err(http.StatusForbidden, "forbidden", "上传令牌与当前账号不匹配")
		}
		return nil
	}
	if actor == nil || actor.User.ID != upload.OwnerID {
		return httpx.Err(http.StatusForbidden, "forbidden", "需要同一账号会话或上传令牌")
	}
	return nil
}

// loadUploadOr404 读取上传任务；不存在的 ID 统一 404（不区分是否属于他人）。
func (s *Server) loadUploadOr404(ctx context.Context, uploadID string) (*model.Upload, error) {
	upload, err := db.One[model.Upload](ctx, s.Store, `select * from uploads where id=$1`, uploadID)
	if err != nil {
		return nil, httpx.Err(http.StatusNotFound, "upload_not_found", "上传任务不存在")
	}
	return upload, nil
}

func (s *Server) handlePutUpload(w http.ResponseWriter, r *http.Request) {
	upload, err := s.loadUploadOr404(r.Context(), r.PathValue("uploadId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if err := s.authorizeUploadRequest(r, upload, auth.ScopePublish); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if transferModeOf(upload) == transferModePutGrant {
		httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "put_grant_requires_ingress",
			"该上传使用新字节入口，旧 PUT 不接受新模式会话"))
		return
	}
	if upload.Mode == uploadModeMultipart {
		httpx.WriteError(w, r, httpx.ErrDetails(http.StatusBadRequest, "invalid",
			"该上传为分片模式，请使用 PUT /api/transfers/uploads/{uploadId}/parts/{partNo}",
			map[string]any{"mode": upload.Mode, "partsUrlTemplate": "/api/transfers/uploads/" + upload.ID + "/parts/{partNo}"}))
		return
	}
	// pending 接收字节；uploaded 允许同字节重试（放弃上次响应）但不重复写对象/审计；
	// used 表示已被创建版本消费，不能再传入字节。
	if upload.Status != "pending" && upload.Status != "uploaded" {
		httpx.WriteError(w, r, s.conflict("upload_incomplete", "上传任务已被使用"))
		return
	}
	if time.Now().UTC().After(upload.ExpiresAt) {
		httpx.WriteError(w, r, s.conflict("upload_expired", "上传任务已过期"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSingleUploadBytes)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpx.WriteError(w, r, httpx.Err(http.StatusRequestEntityTooLarge, "invalid", "上传内容超过 10 MiB"))
			return
		}
		httpx.WriteError(w, r, s.invalid("读取上传内容失败"))
		return
	}
	if int64(len(data)) != upload.ExpectedSize {
		httpx.WriteError(w, r, s.invalid("上传内容大小与声明不一致"))
		return
	}
	sum := sha256.Sum256(data)
	actual := "sha256:" + hex.EncodeToString(sum[:])
	if actual != upload.ExpectedSHA256 {
		httpx.WriteError(w, r, httpx.Err(http.StatusBadRequest, "checksum_mismatch", "上传内容摘要与声明不一致"))
		return
	}
	if upload.Status == "uploaded" {
		// 掉线后同字节重试：授权与摘要已重新校验，同字节不重复写对象/审计；
		// 不同字节在上面的摘要校验处已被拒绝。
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"uploadId": upload.ID, "status": "uploaded", "sha256": actual, "size": len(data), "mode": upload.Mode})
		return
	}
	// 旧模式也使用每次尝试唯一的暂存 key，并在短事务内替换引用；
	// 不覆写可能正被 complete 读取的对象。旧 key 删除失败由责任台账复扫。
	stageKey := storage.TmpUploadKey(upload.ID, "single-"+ids.New("obj"))
	if err := s.trackUploadObject(r.Context(), upload.ID, stageKey); err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "登记暂存对象失败"))
		return
	}
	if err := s.Blob.Put(r.Context(), stageKey, data, "application/octet-stream"); err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "保存上传内容失败"))
		return
	}
	var oldKey string
	err = s.Store.InTransaction(r.Context(), func(txCtx context.Context) error {
		var status, currentKey string
		if err := s.Store.QueryRow(txCtx, `select status, storage_key from uploads where id=$1 for update`, upload.ID).
			Scan(&status, &currentKey); err != nil {
			return s.notFound()
		}
		if status == "uploaded" {
			return errUploadAlreadyCompleted
		}
		if status != "pending" {
			return httpx.Err(http.StatusConflict, "upload_incomplete", "上传任务状态已变化")
		}
		if _, err := s.Store.Exec(txCtx, `update uploads set status='uploaded', actual_sha256=$2, actual_size=$3,
			storage_key=$4, uploaded_at=now() where id=$1 and status='pending'`, upload.ID, actual, int64(len(data)), stageKey); err != nil {
			return err
		}
		// 与回收器同一协调点：回收已认领则本次登记必须回滚（不得成功登记缺字节）。
		if err := uploadgc.ReleaseRegistration(txCtx, s.Store, stageKey); err != nil {
			return err
		}
		if currentKey != "" && currentKey != stageKey {
			oldKey = currentKey
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, uploadgc.ErrReclaimed) {
			s.writeUploadObjectReclaimed(w, r, upload.ID, stageKey)
			return
		}
		if errors.Is(err, errUploadAlreadyCompleted) {
			s.deleteOrphanUploadObject(context.WithoutCancel(r.Context()), upload.ID, stageKey)
			httpx.WriteJSON(w, http.StatusOK, map[string]any{"uploadId": upload.ID, "status": "uploaded", "sha256": actual, "size": len(data), "mode": upload.Mode})
			return
		}
		httpx.WriteError(w, r, httpx.AsAPIError(err))
		return
	}
	if oldKey != "" {
		s.deleteOrphanUploadObject(context.WithoutCancel(r.Context()), upload.ID, oldKey)
	}
	s.audit(r, "transfer.upload_complete", "upload", upload.ID, "success", "", map[string]any{"sha256": actual, "size": len(data), "mode": upload.Mode})
	setOperationResult(r, map[string]any{"uploadId": upload.ID, "status": "uploaded", "sha256": actual})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"uploadId": upload.ID, "status": "uploaded", "sha256": actual, "size": len(data), "mode": upload.Mode,
		"operationId": httpx.OperationID(r.Context()),
	})
}

// handlePutUploadPart 接收分片原始字节：校验同主体授权、片号、精确大小与 X-Part-Sha256。
// 同一片重传是幂等覆盖，不写成功审计（审计在 complete 记录整次上传）。
func (s *Server) handlePutUploadPart(w http.ResponseWriter, r *http.Request) {
	upload, err := s.loadUploadOr404(r.Context(), r.PathValue("uploadId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if err := s.authorizeUploadRequest(r, upload, auth.ScopePublish); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if transferModeOf(upload) == transferModePutGrant {
		httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "put_grant_requires_ingress",
			"该上传使用新字节入口，旧分片 PUT 不接受新模式会话"))
		return
	}
	if upload.Mode != uploadModeMultipart {
		httpx.WriteError(w, r, httpx.ErrDetails(http.StatusBadRequest, "invalid",
			"该上传不是分片模式", map[string]any{"mode": upload.Mode}))
		return
	}
	if time.Now().UTC().After(upload.ExpiresAt) {
		httpx.WriteError(w, r, s.conflict("upload_expired", "上传任务已过期"))
		return
	}
	if upload.Status != "pending" {
		httpx.WriteError(w, r, s.conflict("upload_incomplete", "上传任务不在可接收分片的状态"))
		return
	}
	partNo, perr := strconv.ParseInt(r.PathValue("partNo"), 10, 64)
	if perr != nil || upload.PartCount == nil || partNo < 1 || partNo > *upload.PartCount {
		httpx.WriteError(w, r, httpx.ErrDetails(http.StatusBadRequest, "invalid", "分片序号超出范围",
			map[string]any{"partNo": r.PathValue("partNo"), "partCount": partCountValue(upload)}))
		return
	}
	expectedSize, ok := expectedPartSize(upload, partNo)
	if !ok || expectedSize <= 0 {
		httpx.WriteError(w, r, s.invalid("分片大小与上传会话不一致"))
		return
	}
	declared, ok := normalizeSHA256(r.Header.Get("X-Part-Sha256"))
	if !ok {
		httpx.WriteError(w, r, httpx.ErrDetails(http.StatusBadRequest, "upload_part_mismatch",
			"缺少或非法的 X-Part-Sha256（需 64 位十六进制）", map[string]any{"partNo": partNo}))
		return
	}
	limit := *upload.PartSize
	if limit < expectedSize {
		limit = expectedSize
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	data, rerr := io.ReadAll(r.Body)
	if rerr != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(rerr, &tooLarge) {
			httpx.WriteError(w, r, httpx.ErrDetails(http.StatusBadRequest, "upload_part_mismatch",
				"分片大小超过 partSize 上限", map[string]any{"partNo": partNo, "partSize": *upload.PartSize}))
			return
		}
		httpx.WriteError(w, r, s.invalid("读取分片内容失败"))
		return
	}
	if int64(len(data)) != expectedSize {
		httpx.WriteError(w, r, httpx.ErrDetails(http.StatusBadRequest, "upload_part_mismatch",
			"分片大小与声明不一致", map[string]any{"partNo": partNo, "expectedSize": expectedSize, "actualSize": len(data)}))
		return
	}
	sum := sha256.Sum256(data)
	actual := "sha256:" + hex.EncodeToString(sum[:])
	if actual != declared {
		httpx.WriteError(w, r, httpx.ErrDetails(http.StatusBadRequest, "upload_part_mismatch",
			"分片摘要与 X-Part-Sha256 不一致", map[string]any{"partNo": partNo, "expectedSha256": declared, "actualSha256": actual}))
		return
	}
	// 每次分片尝试使用唯一 key，事务内替换引用；旧分片对象删除失败由台账复扫。
	storageKey := storage.TmpUploadKey(upload.ID, fmt.Sprintf("part-%06d-%s", partNo, ids.New("obj")))
	var oldKey string
	if existing, xerr := db.One[model.UploadPart](r.Context(), s.Store,
		`select * from upload_parts where upload_id=$1 and part_no=$2`, upload.ID, partNo); xerr == nil {
		oldKey = existing.StorageKey
	}
	if err := s.trackUploadObject(r.Context(), upload.ID, storageKey); err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "登记暂存对象失败"))
		return
	}
	if err := s.Blob.Put(r.Context(), storageKey, data, "application/octet-stream"); err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "保存分片失败"))
		return
	}
	err = s.Store.InTransaction(r.Context(), func(txCtx context.Context) error {
		var status string
		if err := s.Store.QueryRow(txCtx, `select status from uploads where id=$1 for update`, upload.ID).Scan(&status); err != nil {
			return s.notFound()
		}
		if status != "pending" {
			return httpx.Err(http.StatusConflict, "upload_incomplete", "上传任务不在可接收分片的状态")
		}
		if _, err := s.Store.Exec(txCtx, `insert into upload_parts(upload_id,part_no,size,sha256,storage_key,uploaded_at)
			values($1,$2,$3,$4,$5,now())
			on conflict (upload_id,part_no) do update set size=excluded.size, sha256=excluded.sha256,
				storage_key=excluded.storage_key, uploaded_at=excluded.uploaded_at`,
			upload.ID, partNo, int64(len(data)), actual, storageKey); err != nil {
			return err
		}
		// 与回收器同一协调点：回收已认领则本次分片登记必须回滚。
		return uploadgc.ReleaseRegistration(txCtx, s.Store, storageKey)
	})
	if err != nil {
		if errors.Is(err, uploadgc.ErrReclaimed) {
			s.writeUploadObjectReclaimed(w, r, upload.ID, storageKey)
			return
		}
		s.deleteOrphanUploadObject(context.WithoutCancel(r.Context()), upload.ID, storageKey)
		httpx.WriteError(w, r, httpx.AsAPIError(err))
		return
	}
	if oldKey != "" && oldKey != storageKey {
		s.deleteOrphanUploadObject(context.WithoutCancel(r.Context()), upload.ID, oldKey)
	}
	received, _ := s.uploadProgress(r.Context(), upload)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"uploadId": upload.ID, "partNo": partNo, "size": len(data), "sha256": actual,
		"receivedParts": received, "operationId": httpx.OperationID(r.Context()),
	})
}

// handleCompleteUpload 校验分片连续性、总大小与总摘要，合并为单个临时对象并置为 uploaded。
// 成功后供 create_version 消费；重复 complete 返回首次结果，不重复写审计。
func (s *Server) handleCompleteUpload(w http.ResponseWriter, r *http.Request) {
	upload, err := s.loadUploadOr404(r.Context(), r.PathValue("uploadId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if err := s.authorizeUploadRequest(r, upload, auth.ScopePublish); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if transferModeOf(upload) == transferModePutGrant {
		httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "put_grant_requires_mcp",
			"新模式完成只能经 MCP 控制面（yaji_complete_upload）"))
		return
	}
	if time.Now().UTC().After(upload.ExpiresAt) {
		httpx.WriteError(w, r, s.conflict("upload_expired", "上传任务已过期"))
		return
	}
	var req completeUploadRequest
	if derr := httpx.DecodeJSON(r, &req); derr != nil {
		if upload.Status == "uploaded" {
			s.writeCompletedUploadReplay(w, r, upload)
			return
		}
		httpx.WriteError(w, r, derr)
		return
	}
	if upload.Status == "uploaded" {
		if err := s.verifyCompletedUploadRequest(upload, &req); err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		s.writeCompletedUploadReplay(w, r, upload)
		return
	}
	if upload.Status != "pending" {
		httpx.WriteError(w, r, s.conflict("upload_incomplete", "上传任务已被使用或状态不可完成"))
		return
	}
	if upload.Mode != uploadModeMultipart {
		httpx.WriteError(w, r, s.conflict("upload_incomplete", "单文件上传尚未完成 PUT"))
		return
	}
	declaredSHA, ok := normalizeSHA256(req.SHA256)
	if !ok {
		httpx.WriteError(w, r, s.invalid("sha256 必须是 64 位十六进制或 sha256:<hex>"))
		return
	}
	if req.Size < 1 {
		httpx.WriteError(w, r, s.invalid("size 必须为正整数"))
		return
	}
	parts, err := db.All[model.UploadPart](r.Context(), s.Store,
		`select * from upload_parts where upload_id=$1 order by part_no`, upload.ID)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取分片失败"))
		return
	}
	partCount := partCountValue(upload)
	if partCount <= 0 {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "上传会话分片信息损坏"))
		return
	}
	byNo := make(map[int64]model.UploadPart, len(parts))
	for _, p := range parts {
		byNo[p.PartNo] = p
	}
	missing := make([]int64, 0)
	for n := int64(1); n <= partCount; n++ {
		if _, ok := byNo[n]; !ok {
			missing = append(missing, n)
		}
	}
	if len(missing) > 0 {
		httpx.WriteError(w, r, httpx.ErrDetails(http.StatusConflict, "upload_incomplete", "分片未齐，不能完成上传",
			map[string]any{"receivedParts": partNoSlice(parts), "missingParts": missing}))
		return
	}
	assembled := make([]byte, 0, upload.ExpectedSize)
	partsBroken := make([]int64, 0)
	for n := int64(1); n <= partCount; n++ {
		p := byNo[n]
		wantSize, ok := expectedPartSize(upload, n)
		if !ok || p.Size != wantSize {
			httpx.WriteError(w, r, httpx.ErrDetails(http.StatusBadRequest, "upload_part_mismatch",
				"已收分片大小与会话声明不一致", map[string]any{"partNo": n, "expectedSize": wantSize, "actualSize": p.Size}))
			return
		}
		data, gerr := s.Blob.Get(r.Context(), p.StorageKey)
		if gerr != nil {
			partsBroken = append(partsBroken, n)
			continue
		}
		sum := sha256.Sum256(data)
		actual := "sha256:" + hex.EncodeToString(sum[:])
		if actual != p.SHA256 || int64(len(data)) != p.Size {
			partsBroken = append(partsBroken, n)
			continue
		}
		assembled = append(assembled, data...)
	}
	if len(partsBroken) > 0 {
		httpx.WriteError(w, r, httpx.ErrDetails(http.StatusConflict, "upload_incomplete", "部分分片内容缺失或损坏，请重传",
			map[string]any{"missingParts": partsBroken}))
		return
	}
	if int64(len(assembled)) != upload.ExpectedSize || req.Size != upload.ExpectedSize {
		httpx.WriteError(w, r, httpx.ErrDetails(http.StatusBadRequest, "upload_part_mismatch", "分片合计大小与会话声明不一致",
			map[string]any{"expectedSize": upload.ExpectedSize, "actualSize": len(assembled), "declaredSize": req.Size}))
		return
	}
	if declaredSHA != upload.ExpectedSHA256 {
		httpx.WriteError(w, r, httpx.ErrDetails(http.StatusBadRequest, "upload_part_mismatch", "complete 声明的摘要与创建上传时不一致",
			map[string]any{"expectedSha256": upload.ExpectedSHA256, "declaredSha256": declaredSHA}))
		return
	}
	sum := sha256.Sum256(assembled)
	actual := "sha256:" + hex.EncodeToString(sum[:])
	if actual != upload.ExpectedSHA256 {
		httpx.WriteError(w, r, httpx.ErrDetails(http.StatusBadRequest, "upload_part_mismatch", "合并后的总摘要与声明不一致",
			map[string]any{"expectedSha256": upload.ExpectedSHA256, "actualSha256": actual}))
		return
	}
	if err := s.Blob.Put(r.Context(), upload.StorageKey, assembled, "application/octet-stream"); err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "合并分片失败"))
		return
	}
	tag, uerr := s.Store.Exec(r.Context(), `update uploads set status='uploaded', actual_sha256=$2, actual_size=$3, uploaded_at=now()
		where id=$1 and status='pending'`, upload.ID, actual, int64(len(assembled)))
	if uerr != nil || tag.RowsAffected() != 1 {
		// 并发 complete：以数据库中最终状态为准；已 uploaded 则按重放返回，避免双写审计。
		latest, lerr := s.loadUploadOr404(r.Context(), upload.ID)
		if lerr == nil && latest.Status == "uploaded" {
			s.writeCompletedUploadReplay(w, r, latest)
			return
		}
		httpx.WriteError(w, r, s.conflict("upload_incomplete", "上传任务状态已变化"))
		return
	}
	// S-02：原始分片在“外层事务确认提交后”删除。handler 可能运行在幂等事务内，
	// 在事务内直接删 S3 分片会在回滚后造成“complete 重试缺片”；无 hooks 时立即删。
	if !addPostCommitAction(r.Context(), func() { s.deletePartObjects(context.Background(), parts) }) {
		s.deletePartObjects(r.Context(), parts)
	}
	s.audit(r, "transfer.upload_complete", "upload", upload.ID, "success", "",
		map[string]any{"sha256": actual, "size": len(assembled), "mode": upload.Mode, "partCount": partCount})
	setOperationResult(r, map[string]any{"uploadId": upload.ID, "status": "uploaded", "sha256": actual})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"uploadId": upload.ID, "status": "uploaded", "sha256": actual, "size": len(assembled),
		"mode": upload.Mode, "partCount": partCount, "operationId": httpx.OperationID(r.Context()),
	})
}

func (s *Server) deletePartObjects(ctx context.Context, parts []model.UploadPart) {
	for i := range parts {
		if err := s.Blob.Delete(ctx, parts[i].StorageKey); err != nil && !errors.Is(err, storage.ErrNotFound) {
			s.logger.Warn("删除分片临时对象失败", "uploadId", parts[i].UploadID, "partNo", parts[i].PartNo, "error", err)
		}
	}
}

// verifyCompletedUploadRequest 校验重复 complete 的参数与首次结果一致；不一致拒绝，避免误解。
func (s *Server) verifyCompletedUploadRequest(upload *model.Upload, req *completeUploadRequest) error {
	sha, ok := normalizeSHA256(req.SHA256)
	if !ok || sha != upload.ExpectedSHA256 {
		return httpx.ErrDetails(http.StatusBadRequest, "upload_part_mismatch", "重复 complete 的摘要与首次不一致",
			map[string]any{"expectedSha256": upload.ExpectedSHA256})
	}
	if req.Size != upload.ExpectedSize {
		return httpx.ErrDetails(http.StatusBadRequest, "upload_part_mismatch", "重复 complete 的大小与首次不一致",
			map[string]any{"expectedSize": upload.ExpectedSize})
	}
	return nil
}

func (s *Server) writeCompletedUploadReplay(w http.ResponseWriter, r *http.Request, upload *model.Upload) {
	sha, size := uploadSummary(upload)
	setOperationResult(r, map[string]any{"uploadId": upload.ID, "status": "uploaded", "sha256": sha})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"uploadId": upload.ID, "status": "uploaded", "sha256": sha, "size": size,
		"mode": upload.Mode, "operationId": httpx.OperationID(r.Context()),
	})
}

func (s *Server) handleUploadStatus(w http.ResponseWriter, r *http.Request) {
	upload, err := s.loadUploadOr404(r.Context(), r.PathValue("uploadId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if err := s.authorizeUploadRequest(r, upload, auth.ScopePublish); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if transferModeOf(upload) == transferModePutGrant {
		httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "put_grant_requires_mcp",
			"新模式状态只能经 MCP 控制面（yaji_get_upload_status）查询"))
		return
	}
	if time.Now().UTC().After(upload.ExpiresAt) {
		httpx.WriteError(w, r, s.conflict("upload_expired", "上传任务已过期"))
		return
	}
	received, missing := s.uploadProgress(r.Context(), upload)
	sha, size := uploadSummary(upload)
	view := uploadStatusView{
		UploadID: upload.ID, Filename: upload.Filename, Status: upload.Status, Mode: upload.Mode,
		PartSize: upload.PartSize, PartCount: partCountValue(upload),
		ReceivedParts: received, MissingParts: missing,
		SHA256: sha, Size: size, ExpiresAt: upload.ExpiresAt,
	}
	httpx.WriteJSON(w, http.StatusOK, view)
}

// uploadProgress 返回已收片号与缺失片号（升序）；single 模式两者都为空。
func (s *Server) uploadProgress(ctx context.Context, upload *model.Upload) ([]int64, []int64) {
	received := []int64{}
	if upload.Mode != uploadModeMultipart {
		return received, []int64{}
	}
	parts, err := db.All[model.UploadPart](ctx, s.Store, `select * from upload_parts where upload_id=$1 order by part_no`, upload.ID)
	if err != nil {
		return received, []int64{}
	}
	have := make(map[int64]bool, len(parts))
	for i := range parts {
		received = append(received, parts[i].PartNo)
		have[parts[i].PartNo] = true
	}
	sort.Slice(received, func(i, j int) bool { return received[i] < received[j] })
	missing := []int64{}
	for n := int64(1); n <= partCountValue(upload); n++ {
		if !have[n] {
			missing = append(missing, n)
		}
	}
	return received, missing
}

func partNoSlice(parts []model.UploadPart) []int64 {
	out := make([]int64, 0, len(parts))
	for i := range parts {
		out = append(out, parts[i].PartNo)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func partCountValue(upload *model.Upload) int64 {
	if upload == nil || upload.PartCount == nil {
		return 1
	}
	return *upload.PartCount
}

// expectedPartSize 计算指定分片的精确字节数：非末片等于 partSize，末片为剩余大小。
func expectedPartSize(upload *model.Upload, partNo int64) (int64, bool) {
	if upload == nil || upload.PartSize == nil || upload.PartCount == nil || *upload.PartCount < 1 {
		return 0, false
	}
	count, size := *upload.PartCount, *upload.PartSize
	if partNo < 1 || partNo > count {
		return 0, false
	}
	if partNo == count {
		return upload.ExpectedSize - (count-1)*size, true
	}
	return size, true
}

func uploadSummary(upload *model.Upload) (string, int64) {
	if upload == nil {
		return "", 0
	}
	sha := upload.ExpectedSHA256
	if upload.ActualSHA256 != nil && *upload.ActualSHA256 != "" {
		sha = *upload.ActualSHA256
	}
	size := upload.ExpectedSize
	if upload.ActualSize != nil {
		size = *upload.ActualSize
	}
	return sha, size
}

// LoadCompletedUpload 供 create_version 消费已完成的上传任务。
//
// 参数与权限语义与 HTTP 传输端点一致：ID 本身不授权，必须由同一账号（Agent 还要
// 求同一有效 OAuth 令牌）重新校验；只接受 uploaded 状态且未过期，返回行与完整字节。
// 调用方负责在创建版本的事务中把 uploads.status 置为 used（同事务消费，避免复用）。
func (s *Server) LoadCompletedUpload(ctx context.Context, actor *auth.Actor, uploadID string) (*model.Upload, []byte, error) {
	upload, err := s.loadUploadOr404(ctx, uploadID)
	if err != nil {
		return nil, nil, err
	}
	if actor == nil || actor.User.ID != upload.OwnerID {
		return nil, nil, s.notFound()
	}
	if transferModeOf(upload) == transferModePutGrant {
		if !s.putGrantEnabled() {
			return nil, nil, httpx.Err(http.StatusConflict, "put_grant_disabled", "实例已关闭新上传模式，不能消费该会话")
		}
		if upload.ClientID == nil || actor.ClientID != *upload.ClientID || upload.FamilyID == nil || upload.Resource == nil {
			return nil, nil, s.notFound()
		}
		var family string
		if err := s.Store.QueryRow(ctx, `select family_id from oauth_tokens where id=$1 and user_id=$2
			and kind='access' and revoked_at is null and expires_at>now()`, actor.AccessTokenID, actor.User.ID).
			Scan(&family); err != nil || family != *upload.FamilyID {
			return nil, nil, s.notFound()
		}
		if strings.TrimRight(strings.TrimSpace(actor.Resource), "/") != strings.TrimRight(strings.TrimSpace(*upload.Resource), "/") {
			return nil, nil, s.notFound()
		}
	} else if upload.AccessTokenID != nil {
		if !s.canUseAgentTransfer(ctx, actor, upload.OwnerID, upload.AccessTokenID, auth.ScopePublish) {
			return nil, nil, s.notFound()
		}
	}
	if time.Now().UTC().After(upload.ExpiresAt) {
		return nil, nil, s.conflict("upload_expired", "上传任务已过期")
	}
	if upload.Status != "uploaded" {
		return nil, nil, s.conflict("upload_incomplete", "上传任务未完成或已被使用")
	}
	data, err := s.Blob.Get(ctx, upload.StorageKey)
	if err != nil {
		return nil, nil, httpx.Err(http.StatusConflict, "upload_incomplete", "上传内容已清理，请重新上传")
	}
	sum := sha256.Sum256(data)
	actual := "sha256:" + hex.EncodeToString(sum[:])
	if int64(len(data)) != upload.ExpectedSize || actual != upload.ExpectedSHA256 {
		return nil, nil, httpx.Err(http.StatusConflict, "upload_incomplete", "上传内容摘要与声明不一致，请重新上传")
	}
	if upload.ActualSHA256 != nil && *upload.ActualSHA256 != actual {
		return nil, nil, httpx.Err(http.StatusConflict, "upload_incomplete", "上传内容与完成记录不一致，请重新上传")
	}
	return upload, data, nil
}

// canUseAgentTransfer 校验 Agent 传输的两端授权：Bearer 主体与签发主体为同一账号，
// 且签发用的 OAuth 访问令牌仍有效并有对应 scope。ID/URL 本身不授权。
func (s *Server) canUseAgentTransfer(ctx context.Context, actor *auth.Actor, owner string, issuer *string, scope string) bool {
	if issuer == nil || actor == nil || actor.AccessTokenID == "" || actor.User.ID != owner || !actor.HasScope(scope) {
		return false
	}
	var active bool
	err := s.Store.QueryRow(ctx, `select exists(select 1 from oauth_tokens
		where id=$1 and user_id=$2 and kind='access' and revoked_at is null and expires_at>now())`, *issuer, owner).Scan(&active)
	return err == nil && active
}

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	ticket, err := db.One[model.Ticket](r.Context(), s.Store,
		`select * from download_tickets where token_hash=$1`, auth.HashToken(r.PathValue("token")))
	s.serveDownload(w, r, ticket, err)
}

// serveDownload 兑换下载票据：P1 起下载确定性 tarball（dist_sha256），并在每次
// 兑换时重新校验作品/版本状态，不信任票据签发时的快照（契约 §10.4、§10.6）。
//
//   - 作品下架：按实例配置返回 410/404 work_taken_down，不返回文件字节；
//   - 私有作品：仅所有者且票据为私有签发、绑定凭证仍有效；否则 404；
//   - 版本撤回/隔离/未发布：404 version_not_found，绝不回退到其他版本；
//   - 归档作品：正常放行（归档不撤销票据，也不禁止后续兑换）。
func (s *Server) serveDownload(w http.ResponseWriter, r *http.Request, ticket *model.Ticket, err error) {
	if err != nil || ticket == nil {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	work, werr := s.getWork(r.Context(), ticket.WorkID)
	if werr != nil {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	version, verr := s.getVersionInWork(r.Context(), work.ID, ticket.VersionID)
	if verr != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, workstate.CodeVersionNotFound, "指定版本不可见"))
		return
	}
	// 架构收敛：票据字节授权/缓存统一由 policy 判定（capability URL 恒 private,no-store）。
	actor := s.actor(r)
	decision := policy.EvaluateBytesTicket(policyViewerForActor(actor),
		policy.WorkFactsFrom(work.ID, work.OwnerID, work.Visibility, work.ModerationState,
			work.ArchivedAt != nil, work.AllowDownload, work.AllowFork),
		policy.VersionFactsFrom(version.ID, version.Status, version.LicenseSource,
			version.LegalDetection, version.ScanFindings, version.ScanState, version.DistSHA256 != nil))
	if !decision.Allowed {
		status := decision.HTTPStatus
		if decision.ErrorCode == "work_taken_down" && s.Cfg.TakedownPublicStatus == "404" {
			status = http.StatusNotFound
		}
		httpx.WriteError(w, r, httpx.Err(status, decision.ErrorCode, decision.Message))
		return
	}
	if ticket.RevokedAt != nil || !time.Now().Before(ticket.ExpiresAt) {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	sameUser := ticket.UserID != nil && actor != nil && actor.User.ID == *ticket.UserID
	bindingOK := sameUser && ticketBindingMatchesActor(actor, ticket)
	// 票据绑定（字节/预览授权已由 policy 判定；这里只处理 capability 的持有者绑定）。
	// 登录签发的票据（含公开票据）必须由同一用户且同一会话/访问令牌兑换：token URL 是 capability。
	if ticket.UserID != nil && (!sameUser || !bindingOK) {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	// P1 分发内容为确定性 tarball；缺失 dist 说明版本未完成生成，不做旧原始包回退。
	distSHA := ""
	if version.DistSHA256 != nil {
		distSHA = *version.DistSHA256
	}
	key, ok := storage.BlobKey(distSHA)
	if distSHA == "" || !ok {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	data, gerr := s.Blob.Get(r.Context(), key)
	if gerr != nil {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	bare, _ := storage.BareSHA256(distSHA)
	if storage.SHA256Hex(data) != bare {
		s.logger.Error("下载内容摘要与 dist_sha256 不一致", "versionId", version.ID, "distSha256", distSHA)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "分发内容校验失败"))
		return
	}
	name := s.downloadFilename(r.Context(), work, version)
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	// 票据兑换按凭证的私有响应：缓存结论来自 policy（capability URL 恒 private,no-store）。
	httpx.SetCache(w, string(decision.Cache), policy.VaryHeader(decision))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("ETag", `"`+bare+`"`)
	w.WriteHeader(http.StatusOK)
	if _, werr := w.Write(data); werr == nil {
		// 安装量口径 = 成功取走固定版本包；analytics 内部按 visitor+work+version+自然日去重、
		// 排除 owner/admin 与失败请求，失败只记日志不阻断下载（§10.8）。
		s.recordDownloadInstallEvent(r, work, version, actor)
	}
}

// downloadFilename 构造确定性 tarball 的下载名：<owner>-<slug>-<semver>.tgz。
// owner 取 username、slug 取作品包标识（未回填时退回标题），并过滤路径分隔符等非法字符。
func (s *Server) downloadFilename(ctx context.Context, work *model.Work, version *model.WorkVersion) string {
	owner, slug := "", ""
	if work != nil {
		_ = s.Store.QueryRow(ctx, `select username from users where id=$1`, work.OwnerID).Scan(&owner)
		if work.Slug != nil && *work.Slug != "" {
			slug = *work.Slug
		} else if work.Title != "" {
			slug = work.Title
		} else {
			slug = work.ID
		}
	}
	semver := "0.0.0"
	if version != nil {
		if version.Semver != "" {
			semver = strings.TrimPrefix(version.Semver, "v")
		} else {
			semver = version.ID
		}
	}
	name := strings.Trim(strings.Join([]string{owner, slug, semver}, "-"), "-")
	name = strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', '"', '\r', '\n', 0:
			return '-'
		}
		return r
	}, name)
	if runes := []rune(name); len(runes) > 120 {
		name = string(runes[:120])
	}
	return name + ".tgz"
}

// ticketBindingMatchesActor 校验当前请求凭证是否正是票据签发时绑定的会话或访问令牌。
// 私有票据在退出、撤销或改用其他凭证后必须失效。
func ticketBindingMatchesActor(actor *auth.Actor, t *model.Ticket) bool {
	if actor == nil || t == nil || t.UserID == nil || actor.User.ID != *t.UserID {
		return false
	}
	if t.SessionID != nil && actor.SessionID != "" && *t.SessionID == actor.SessionID {
		return true
	}
	if t.AccessTokenID != nil && actor.AccessTokenID != "" && *t.AccessTokenID == actor.AccessTokenID {
		return true
	}
	return false
}
