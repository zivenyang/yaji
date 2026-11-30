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
	"strings"
	"time"

	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/model"
	"yaji/internal/storage"
)

var sha256Re = regexp.MustCompile(`^(?:sha256:)?([0-9a-fA-F]{64})$`)

func normalizeSHA256(v string) (string, bool) {
	m := sha256Re.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return "", false
	}
	return "sha256:" + strings.ToLower(m[1]), true
}

type createUploadRequest struct {
	Filename string `json:"filename"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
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
	req.Filename = normalizeMultipartFilename(req.Filename)
	if req.Filename == "" || req.Filename == "." || req.Filename == "/" {
		httpx.WriteError(w, r, s.invalid("filename 不能为空"))
		return
	}
	if req.Size < 1 || req.Size > 10<<20 {
		httpx.WriteError(w, r, s.invalid("上传大小必须为 1 字节–10 MiB"))
		return
	}
	sha, ok := normalizeSHA256(req.SHA256)
	if !ok {
		httpx.WriteError(w, r, s.invalid("sha256 必须是 64 位十六进制或 sha256:<hex>"))
		return
	}
	now := time.Now().UTC()
	upload := model.Upload{
		ID: ids.New("up"), OwnerID: actor.User.ID, Filename: req.Filename,
		ExpectedSize: req.Size, ExpectedSHA256: sha, Status: "pending",
		ExpiresAt: now.Add(s.Cfg.UploadTTL), CreatedAt: now,
	}
	token := ids.Token(32)
	upload.TokenHash = auth.HashToken(token)
	if agent {
		upload.AccessTokenID = &actor.AccessTokenID
	}
	upload.StorageKey = uploadStorageKey(upload.ID)
	_, err = s.Store.Exec(r.Context(), `insert into uploads(id,owner_id,filename,expected_size,expected_sha256,status,token_hash,storage_key,expires_at,created_at,access_token_id)
		values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		upload.ID, upload.OwnerID, upload.Filename, upload.ExpectedSize, upload.ExpectedSHA256, upload.Status,
		upload.TokenHash, upload.StorageKey, upload.ExpiresAt, upload.CreatedAt, upload.AccessTokenID)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "创建上传任务失败"))
		return
	}
	s.audit(r, "transfer.upload_create", "upload", upload.ID, "success", "", map[string]any{"filename": upload.Filename, "size": upload.ExpectedSize})
	setOperationResult(r, map[string]any{"uploadId": upload.ID, "status": "pending"})
	result := map[string]any{
		"uploadId":    upload.ID,
		"url":         strings.TrimRight(s.Cfg.PublicOrigin, "/") + "/api/transfers/uploads/" + upload.ID,
		"method":      "PUT",
		"headers":     map[string]string{"Content-Type": "application/octet-stream"},
		"expiresAt":   upload.ExpiresAt,
		"operationId": httpx.OperationID(r.Context()),
	}
	if agent {
		result["transportAuth"] = "oauth_bearer"
	} else {
		result["url"] = result["url"].(string) + "?token=" + url.QueryEscape(token)
	}
	httpx.WriteJSON(w, http.StatusCreated, result)
}

func (s *Server) handlePutUpload(w http.ResponseWriter, r *http.Request) {
	uploadID := r.PathValue("uploadId")
	upload, err := db.One[model.Upload](r.Context(), s.Store, `select * from uploads where id=$1`, uploadID)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "upload_not_found", "上传任务不存在"))
		return
	}
	actor := s.actor(r)
	if upload.AccessTokenID != nil {
		if !s.canUseAgentTransfer(r.Context(), actor, upload.OwnerID, upload.AccessTokenID, auth.ScopePublish) {
			httpx.WriteError(w, r, s.notFound())
			return
		}
	} else {
		token := r.URL.Query().Get("token")
		if token == "" || subtle.ConstantTimeCompare([]byte(auth.HashToken(token)), []byte(upload.TokenHash)) != 1 ||
			(actor != nil && actor.User.ID != upload.OwnerID) {
			httpx.WriteError(w, r, httpx.Err(http.StatusForbidden, "forbidden", "上传令牌无效"))
			return
		}
	}
	if upload.Status != "pending" && !(upload.AccessTokenID != nil && upload.Status == "uploaded") {
		httpx.WriteError(w, r, s.conflict("upload_not_pending", "上传任务已上传或已被使用"))
		return
	}
	if time.Now().UTC().After(upload.ExpiresAt) {
		httpx.WriteError(w, r, s.conflict("upload_expired", "上传任务已过期"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 10<<20)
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
		// Safe transfer recovery after a lost PUT response: same grant and bytes,
		// no blob write and no duplicate transfer.upload_complete audit.
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"uploadId": upload.ID, "status": "uploaded", "sha256": actual, "size": len(data)})
		return
	}
	if err := s.Blob.Put(r.Context(), upload.StorageKey, data, "application/octet-stream"); err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "保存上传内容失败"))
		return
	}
	tag, err := s.Store.Exec(r.Context(), `update uploads set status='uploaded', actual_sha256=$2, actual_size=$3, uploaded_at=now()
		where id=$1 and status='pending'`, upload.ID, actual, int64(len(data)))
	if err != nil || tag.RowsAffected() != 1 {
		httpx.WriteError(w, r, s.conflict("upload_not_pending", "上传任务状态已变化"))
		return
	}
	s.audit(r, "transfer.upload_complete", "upload", upload.ID, "success", "", map[string]any{"sha256": actual, "size": len(data)})
	setOperationResult(r, map[string]any{"uploadId": upload.ID, "status": "uploaded", "sha256": actual})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"uploadId": upload.ID, "status": "uploaded", "sha256": actual, "size": len(data),
		"operationId": httpx.OperationID(r.Context()),
	})
}

func (s *Server) handleUploadStatus(w http.ResponseWriter, r *http.Request) {
	upload, err := db.One[model.Upload](r.Context(), s.Store, `select * from uploads where id=$1`, r.PathValue("uploadId"))
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "upload_not_found", "上传任务不存在"))
		return
	}
	allowed := s.canUseAgentTransfer(r.Context(), s.actor(r), upload.OwnerID, upload.AccessTokenID, auth.ScopePublish) && time.Now().Before(upload.ExpiresAt)
	if upload.AccessTokenID == nil {
		allowed = s.actor(r) != nil && s.actor(r).User.ID == upload.OwnerID
		if token := r.URL.Query().Get("token"); token != "" &&
			subtle.ConstantTimeCompare([]byte(auth.HashToken(token)), []byte(upload.TokenHash)) == 1 {
			allowed = true
		}
	}
	if !allowed {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "upload_not_found", "上传任务不存在"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, model.UploadStatus{
		UploadID: upload.ID, Filename: upload.Filename, Status: upload.Status,
		SHA256: upload.ActualSHA256, Size: upload.ActualSize, ExpiresAt: upload.ExpiresAt,
	})
}

// The local byte carrier can authenticate separately from the MCP client.
// Both authorizations must still be live; possession of the locator alone
// (or of a different user's token) grants nothing.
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
	s.serveDownload(w, r, ticket, err, false)
}

func (s *Server) handleAgentDownload(w http.ResponseWriter, r *http.Request) {
	actor := s.actor(r)
	if actor == nil || actor.AccessTokenID == "" || !actor.HasScope(auth.ScopeRead) {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	ticket, err := db.One[model.Ticket](r.Context(), s.Store,
		`select * from download_tickets where id=$1 and user_id=$2`, r.PathValue("downloadId"), actor.User.ID)
	s.serveDownload(w, r, ticket, err, true)
}

func (s *Server) serveDownload(w http.ResponseWriter, r *http.Request, ticket *model.Ticket, err error, bound bool) {
	actor := s.actor(r)
	if err != nil || ticket.RevokedAt != nil || !time.Now().Before(ticket.ExpiresAt) {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	if bound && (ticket.UserID == nil || !s.canUseAgentTransfer(r.Context(), actor, *ticket.UserID, ticket.AccessTokenID, auth.ScopeRead)) {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	work, err := s.getWork(r.Context(), ticket.WorkID)
	if err != nil {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	version, err := s.getVersionInWork(r.Context(), work.ID, ticket.VersionID)
	if err != nil {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	if version.Status != "published" {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	sameUser := ticket.UserID != nil && actor != nil && actor.User.ID == *ticket.UserID
	bindingOK := sameUser && (bound || ticketBindingMatchesActor(actor, ticket))
	switch {
	case work.Visibility != "public":
		// 私有作品：只允许所有者本人、私有签发且当前请求凭证正是票据绑定凭证。
		if ticket.IssuedVisibility != "private" || ticket.UserID == nil || *ticket.UserID != work.OwnerID || !bindingOK {
			httpx.WriteError(w, r, s.notFound())
			return
		}
	case ticket.IssuedVisibility == "private":
		// 私有签发票据在作品后来公开时仍要求绑定凭证仍有效（退出/撤销即失效）。
		if !bindingOK {
			httpx.WriteError(w, r, s.notFound())
			return
		}
	default:
		// 公开票据：作品仍公开时可用；匿名票据不要求登录，登录绑定的票据仍要求同一用户。
		if ticket.UserID != nil && !sameUser {
			httpx.WriteError(w, r, s.notFound())
			return
		}
	}
	data, err := s.Blob.Get(r.Context(), storage.PackageKey(version.ID))
	if err != nil {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	// 优先使用版本保存的原始包文件名与内容类型；旧版本为空时回退既有命名。
	name := fmt.Sprintf("%s-%s.zip", work.Title, version.Semver)
	if version.PackageFilename != nil && strings.TrimSpace(*version.PackageFilename) != "" {
		name = normalizeMultipartFilename(*version.PackageFilename)
	}
	contentType := "application/octet-stream"
	if version.PackageContentType != nil && strings.TrimSpace(*version.PackageContentType) != "" {
		contentType = strings.TrimSpace(*version.PackageContentType)
	}
	disp := mime.FormatMediaType("attachment", map[string]string{"filename": name})
	if disp == "" {
		disp = `attachment; filename="artifact.zip"`
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", disp)
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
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
