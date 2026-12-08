package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/model"
	"yaji/internal/policy"
	"yaji/internal/storage"
)

// ---------- 点赞 ----------

func (s *Server) handleToggleLike(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireScope(r, auth.ScopeSocial)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !canReadWork(actor, work) {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	liked := false
	// 先尝试取消，再尝试插入；依赖主键去重。
	tag, err := s.Store.Exec(r.Context(), `delete from likes where user_id=$1 and work_id=$2`, actor.User.ID, work.ID)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "更新点赞失败"))
		return
	}
	if tag.RowsAffected() == 0 {
		_, err = s.Store.Exec(r.Context(), `insert into likes(user_id,work_id,created_at) values($1,$2,now()) on conflict do nothing`, actor.User.ID, work.ID)
		if err != nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "更新点赞失败"))
			return
		}
		liked = true
	}
	var count int64
	_ = s.Store.QueryRow(r.Context(), `select count(*) from likes where work_id=$1`, work.ID).Scan(&count)
	s.audit(r, "work.like", "work", work.ID, "success", "", map[string]any{"liked": liked})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"liked": liked, "count": count, "operationId": httpx.OperationID(r.Context())})
}

// ---------- 收藏 ----------

// bookmarkRequest 仅为识别旧客户端字段保留：P1 收藏是作品级关系，versionId 已移除。
type bookmarkRequest struct {
	VersionID string `json:"versionId"`
}

func (s *Server) handlePutBookmark(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireScope(r, auth.ScopeSocial)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	// 请求体可省略；P2-05：旧字段 versionId 出现即 400 invalid（即使值为空串），不做兼容映射。
	if r.ContentLength != 0 && r.Body != nil {
		var raw map[string]json.RawMessage
		if err := httpx.DecodeJSON(r, &raw); err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		if _, present := raw["versionId"]; present {
			httpx.WriteError(w, r, s.invalid("收藏是作品级关系，不再接受 versionId"))
			return
		}
	}
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.requireReadableWork(w, r, actor, work) {
		return
	}
	_, err = s.Store.Exec(r.Context(), `insert into bookmarks(user_id,work_id,created_at)
		values($1,$2,now()) on conflict (user_id,work_id) do update set created_at=now()`, actor.User.ID, work.ID)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "收藏失败"))
		return
	}
	s.audit(r, "work.bookmark", "work", work.ID, "success", "", nil)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"bookmarked": true, "operationId": httpx.OperationID(r.Context())})
}

func (s *Server) handleDeleteBookmark(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireScope(r, auth.ScopeSocial)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	// 取消收藏不要求作品当前可读：作品转私/下架后仍可清理自己的收藏。
	tag, err := s.Store.Exec(r.Context(), `delete from bookmarks where user_id=$1 and work_id=$2`, actor.User.ID, work.ID)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "取消收藏失败"))
		return
	}
	if tag.RowsAffected() > 0 {
		s.audit(r, "work.unbookmark", "work", work.ID, "success", "", nil)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"bookmarked": false, "operationId": httpx.OperationID(r.Context())})
}

// ---------- 文件 ----------

func (s *Server) handleVersionFiles(w http.ResponseWriter, r *http.Request) {
	actor := s.actor(r)
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.requireReadableWork(w, r, actor, work) {
		return
	}
	version, err := s.getVersionInWork(r.Context(), work.ID, r.PathValue("versionId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	// 所有者可读隔离/撤回版本的文件清单与 source 文本（Studio/治理需要，lead 裁决 b）。
	if !s.requireReadableVersion(w, r, actor, work, version) {
		return
	}
	files := make([]model.FileMeta, 0, len(version.Files))
	files = append(files, version.Files...)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"items": files, "versionId": version.ID, "workId": work.ID,
		"previewAvailable": version.PreviewEntry != nil && *version.PreviewEntry != "",
	})
}

func (s *Server) handleVersionFile(w http.ResponseWriter, r *http.Request) {
	actor := s.actor(r)
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.requireReadableWork(w, r, actor, work) {
		return
	}
	version, err := s.getVersionInWork(r.Context(), work.ID, r.PathValue("versionId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.requireReadableVersion(w, r, actor, work, version) {
		return
	}
	// 文件正文是分发字节：即使 owner/admin 也不能读取非法版本（撤回/隔离/未发布/未确认/
	// 扫描阻断/私有/关闭下载）的字节；授权统一走 policy.EvaluateBytes。
	if d := policy.EvaluateBytes(policyViewer(actor), policyWork(work), policyVersion(version)); !d.Allowed {
		s.writePolicyError(w, r, d)
		return
	}
	filePath := r.URL.Query().Get("path")
	if filePath == "" {
		httpx.WriteError(w, r, s.invalid("缺少 path 参数"))
		return
	}
	var meta *model.FileMeta
	for i := range version.Files {
		if version.Files[i].Path == filePath {
			meta = &version.Files[i]
			break
		}
	}
	if meta == nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "file_not_found", "文件不存在"))
		return
	}
	if meta.Size > 256<<10 {
		httpx.WriteError(w, r, httpx.Err(http.StatusUnsupportedMediaType, "unsupported", "文件超过 256KiB 只读展示上限"))
		return
	}
	if !artifactsIsText(meta.ContentType, meta.Path) {
		httpx.WriteError(w, r, httpx.Err(http.StatusUnsupportedMediaType, "unsupported", "二进制文件不提供文本正文；请使用下载票据"))
		return
	}
	data, err := s.readVersionFileBlob(r.Context(), *meta)
	if err != nil {
		// AR-4：文件清单存在但对象缺失/损坏不是 404（path 不存在才是 404）。
		// 对象不可用时返回 500，由 WriteError 强制 private,no-store，禁止共享缓存
		// 缓存错误响应；恢复对象后下一请求即可正常取回（不留下公共错误缓存）。
		if errors.Is(err, storage.ErrNotFound) {
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "文件内容暂不可用"))
			return
		}
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "文件内容校验失败"))
		return
	}
	if !utf8.Valid(data) {
		httpx.WriteError(w, r, httpx.Err(http.StatusUnsupportedMediaType, "unsupported", "文件不是有效 UTF-8 文本"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"path": meta.Path, "contentType": meta.ContentType, "size": meta.Size, "sha256": meta.SHA256, "text": string(data),
	})
}

// artifactsIsText 与 artifacts.IsTextPath 等价，避免在 handler 中重复扩展名表。
func artifactsIsText(contentType, p string) bool {
	if strings.HasPrefix(contentType, "text/") {
		return true
	}
	switch contentType {
	case "application/json; charset=utf-8", "application/xml; charset=utf-8", "image/svg+xml":
		return true
	}
	lower := strings.ToLower(p)
	for _, ext := range []string{".md", ".markdown", ".txt", ".prompt", ".json", ".yaml", ".yml", ".css", ".js", ".mjs", ".html", ".htm", ".xml", ".csv", ".svg"} {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

// ---------- 下载/预览票据 ----------

func escapePreviewPath(p string) string {
	if p == "" {
		return ""
	}
	segs := strings.Split(p, "/")
	for i := range segs {
		segs[i] = url.PathEscape(segs[i])
	}
	return strings.Join(segs, "/")
}

func (s *Server) handleDownloadTicket(w http.ResponseWriter, r *http.Request) {
	// 票据 URL 是凭证，任何响应（含 403/404）都不得进入共享缓存（policy 结论）。
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	actor := s.actor(r)
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	version, err := s.getVersionInWork(r.Context(), work.ID, r.PathValue("versionId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.guardDownloadTicket(w, r, actor, work, version) {
		return
	}
	agent, _ := r.Context().Value(agentToolContextKey{}).(bool)
	if agent && (actor == nil || actor.AccessTokenID == "") {
		httpx.WriteError(w, r, httpx.Err(http.StatusUnauthorized, "invalid_token", "Agent 传输需要 OAuth Bearer"))
		return
	}
	_, token, expires, err := s.createTicket(r.Context(), "download", work.ID, version.ID, work.Visibility, actor)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "创建下载票据失败"))
		return
	}
	s.audit(r, "version.download_ticket", "version", version.ID, "success", "", map[string]any{"workId": work.ID})
	if agent {
		// 架构清理：Agent 与 Web 共用 token URL，不再返回 by-id 旧协议。
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"versionId": version.ID, "sha256": distDigest(version),
			"size": packageSize(r.Context(), s, version), "expiresAt": expires, "method": http.MethodGet,
			"url": strings.TrimRight(s.Cfg.PublicOrigin, "/") + "/api/transfers/downloads/" + token,
		})
		return
	}
	httpx.WriteJSON(w, http.StatusOK, model.DownloadTicketView{
		URL:       strings.TrimRight(s.Cfg.PublicOrigin, "/") + "/api/transfers/downloads/" + token,
		SHA256:    distDigest(version),
		Size:      packageSize(r.Context(), s, version),
		ExpiresAt: expires,
	})
}

// distDigest 返回下载摘要：P1 对外分发使用确定性 tarball 的 dist_sha256。
// TODO(p1): P1-06 接入 tarball 后 dist_sha256 必须存在；当前尚未生成时返回空串，
// 由 P1-06 把“缺失 dist”改成显式错误。
func distDigest(v *model.WorkVersion) string {
	if v == nil || v.DistSHA256 == nil {
		return ""
	}
	return *v.DistSHA256
}

func packageSize(ctx context.Context, s *Server, v *model.WorkVersion) int64 {
	if v != nil && v.DistSize != nil {
		return *v.DistSize
	}
	return 0
}

func (s *Server) handlePreviewTicket(w http.ResponseWriter, r *http.Request) {
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	actor := s.actor(r)
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	version, err := s.getVersionInWork(r.Context(), work.ID, r.PathValue("versionId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.Cfg.PreviewEnabled {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "not_found", "预览服务已关闭"))
		return
	}
	if !s.guardPreviewTicket(w, r, actor, work, version) {
		return
	}
	if version.PreviewEntry == nil || *version.PreviewEntry == "" {
		httpx.WriteError(w, r, s.conflict("preview_unavailable", "该版本没有可用的网页预览入口"))
		return
	}
	mode := s.Cfg.PreviewMode()
	officeEntry := officeEntryPath(version)
	var officeDerivative *model.VersionPreviewDerivative
	if officeEntry != "" {
		derivatives, derr := db.All[model.VersionPreviewDerivative](r.Context(), s.Store,
			`select * from version_preview_derivatives where version_id=$1 order by source_path`, version.ID)
		if derr != nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取 Office 转换状态失败"))
			return
		}
		for i := range derivatives {
			if derivatives[i].SourcePath == officeEntry {
				officeDerivative = &derivatives[i]
				break
			}
		}
		if officeDerivative == nil || officeDerivative.Status == "pending" {
			httpx.WriteError(w, r, s.conflict("office_conversion_pending", "Office 文件正在转换为只读 PDF"))
			return
		}
		if officeDerivative.Status != "ready" || officeDerivative.PDFSHA256 == nil {
			code := "office_conversion_failed"
			if officeDerivative.Status == "unsupported" {
				code = "preview_unsupported_type"
			}
			httpx.WriteError(w, r, s.conflict(code, "Office 文件转换失败"))
			return
		}
	}
	token := ids.Token(32)
	if mode == "host" {
		// DNS labels cannot contain base64url "_" and wildcard TLS certificates do
		// not cover it. Host mode therefore uses a lowercase hex label.
		token = ids.HexToken(24)
	}
	_, token, expires, err := s.createTicketWithToken(r.Context(), "preview", work.ID, version.ID, work.Visibility, actor, token)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "创建预览票据失败"))
		return
	}
	viewer := "web"
	if officeDerivative != nil && officeDerivative.PDFSHA256 != nil {
		viewer = "pdf"
	}
	if version.PreviewEntry != nil && strings.EqualFold(pathExt(*version.PreviewEntry), ".pdf") {
		viewer = "pdf"
	}
	var u string
	if officeDerivative != nil && officeDerivative.PDFSHA256 != nil {
		bare, ok := storage.BareSHA256(*officeDerivative.PDFSHA256)
		if !ok {
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "Office PDF 摘要不合法"))
			return
		}
		derived := "__yaji/derived/" + bare
		if mode == "host" {
			u = s.Cfg.PreviewOriginScheme() + "://" + token + "." + s.Cfg.PreviewWildcardHost + s.Cfg.PreviewHostPort() + "/" + derived
		} else {
			u = strings.TrimRight(s.Cfg.PreviewBaseURL, "/") + "/pv/" + token + "/" + derived
		}
	} else if mode == "host" {
		u = s.Cfg.PreviewOriginScheme() + "://" + token + "." + s.Cfg.PreviewWildcardHost + s.Cfg.PreviewHostPort() + "/"
	} else {
		u = strings.TrimRight(s.Cfg.PreviewBaseURL, "/") + "/pv/" + token + "/" + escapePreviewPath(*version.PreviewEntry)
	}
	s.audit(r, "version.preview_ticket", "version", version.ID, "success", "", map[string]any{"workId": work.ID})
	httpx.WriteJSON(w, http.StatusOK, model.PreviewTicketView{URL: u, ExpiresAt: expires, Mode: mode, Viewer: viewer})
}

// guardDownloadTicket 守卫下载票据签发：唯一授权走 policy.EvaluateBytes。
func (s *Server) guardDownloadTicket(w http.ResponseWriter, r *http.Request, actor *auth.Actor, work *model.Work, version *model.WorkVersion) bool {
	if version == nil {
		httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "version_not_found", "指定版本不可见"))
		return false
	}
	d := policy.EvaluateBytes(policyViewer(actor), policyWork(work), policyVersion(version))
	if !d.Allowed {
		s.writePolicyError(w, r, d)
		return false
	}
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	return true
}

// guardPreviewTicket 守卫预览票据签发：唯一授权走 policy.EvaluatePreview。
func (s *Server) guardPreviewTicket(w http.ResponseWriter, r *http.Request, actor *auth.Actor, work *model.Work, version *model.WorkVersion) bool {
	if version == nil {
		httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "version_not_found", "指定版本不可见"))
		return false
	}
	d := policy.EvaluatePreview(policyViewer(actor), policyWork(work), policyVersion(version))
	if !d.Allowed {
		s.writePolicyError(w, r, d)
		return false
	}
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	return true
}

// createTicket 创建下载/预览票据，只把哈希写入数据库。
// 票据同时绑定签发时的会话/访问令牌与作品可见性：私有票据在退出、撤销令牌或
// 会话过期后立即失效；公开票据在作品转私时由转私事务批量撤销。
func (s *Server) createTicket(ctx context.Context, kind, workID, versionID, visibility string, actor *auth.Actor) (string, string, time.Time, error) {
	return s.createTicketWithToken(ctx, kind, workID, versionID, visibility, actor, ids.Token(32))
}

func (s *Server) createTicketWithToken(ctx context.Context, kind, workID, versionID, visibility string, actor *auth.Actor, token string) (string, string, time.Time, error) {
	hash := auth.HashToken(token)
	now := time.Now().UTC()
	expires := now.Add(s.Cfg.TicketTTL)
	var userID, sessionID, tokenID *string
	if actor != nil {
		uid := actor.User.ID
		userID = &uid
		if actor.SessionID != "" {
			sid := actor.SessionID
			sessionID = &sid
		}
		if actor.AccessTokenID != "" {
			tid := actor.AccessTokenID
			tokenID = &tid
		}
	}
	// 票据可见性分类由 policy 统一（非授权分支）。
	visibility = policy.TicketVisibility(visibility)
	var err error
	var id string
	switch kind {
	case "download":
		id = ids.New("dtk")
		_, err = s.Store.Exec(ctx, `insert into download_tickets(id,token_hash,work_id,version_id,user_id,session_id,access_token_id,issued_visibility,expires_at,created_at)
			values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, id, hash, workID, versionID, userID, sessionID, tokenID, visibility, expires, now)
	case "preview":
		id = ids.New("ptk")
		_, err = s.Store.Exec(ctx, `insert into preview_tickets(id,token_hash,work_id,version_id,user_id,session_id,access_token_id,issued_visibility,expires_at,created_at)
			values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, id, hash, workID, versionID, userID, sessionID, tokenID, visibility, expires, now)
	default:
		return "", "", time.Time{}, fmt.Errorf("未知票据类型")
	}
	return id, token, expires, err
}

// revokeVersionTickets 撤销单个版本未撤销的预览/下载票据（隔离/撤回/下架单版）。
func revokeVersionTickets(ctx context.Context, q db.Queryer, versionID string) error {
	if _, err := q.Exec(ctx, `update preview_tickets set revoked_at=now() where version_id=$1 and revoked_at is null`, versionID); err != nil {
		return err
	}
	if _, err := q.Exec(ctx, `update download_tickets set revoked_at=now() where version_id=$1 and revoked_at is null`, versionID); err != nil {
		return err
	}
	return nil
}

// revokeWorkTickets 撤销作品所有未撤销的预览/下载票据（转私、撤回等场景）。
func revokeWorkTickets(ctx context.Context, tx db.Queryer, workID string) error {
	if _, err := tx.Exec(ctx, `update preview_tickets set revoked_at=now() where work_id=$1 and revoked_at is null`, workID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `update download_tickets set revoked_at=now() where work_id=$1 and revoked_at is null`, workID); err != nil {
		return err
	}
	return nil
}

// ---------- 我的作品/收藏 ----------

func (s *Server) handleMyWorks(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireUser(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	limit, err := httpx.QueryInt(r, "limit", 50, 1, 100)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	rows, err := db.All[model.Work](r.Context(), s.Store,
		`select * from works where owner_id=$1 order by updated_at desc limit $2`, actor.User.ID, limit)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取我的作品失败"))
		return
	}
	cards, _ := s.buildCards(r.Context(), actor, rows)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": cards})
}

func (s *Server) handleMyBookmarks(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireUser(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	limit, err := httpx.QueryInt(r, "limit", 50, 1, 100)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	cursor, err := httpx.DecodeCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	offset := 0
	if cursor != nil {
		if f, ok := cursor["o"].(float64); ok && f >= 0 {
			offset = int(f)
		}
	}
	// 收藏是作品级关系（0008 已删除 bookmarks.version_id）；作品转私/下架后仍保留并展示不可读原因。
	rows, err := db.All[struct {
		WorkID    string    `db:"work_id"`
		CreatedAt time.Time `db:"created_at"`
	}](r.Context(), s.Store, `select work_id, created_at from bookmarks where user_id=$1
		order by created_at desc limit $2 offset $3`, actor.User.ID, limit+1, offset)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取收藏失败"))
		return
	}
	hasNext := len(rows) > limit
	if hasNext {
		rows = rows[:limit]
	}
	works := make([]model.Work, 0, len(rows))
	workByID := make(map[string]model.Work, len(rows))
	readable := make(map[string]bool, len(rows))
	for _, row := range rows {
		work, werr := s.getWork(r.Context(), row.WorkID)
		if werr != nil {
			// 作品被删除时数据库级联删除收藏关系；理论上不会出现，跳过脏行。
			continue
		}
		workByID[work.ID] = *work
		readable[work.ID] = canReadWork(actor, work)
		if readable[work.ID] {
			// 只对“当前可读”的作品构建实时完整卡片，避免不可读收藏泄露最新内容。
			works = append(works, *work)
		}
	}
	cards, _ := s.buildCards(r.Context(), actor, works)
	cardMap := make(map[string]model.WorkCard, len(cards))
	for _, c := range cards {
		cardMap[c.ID] = c
	}
	items := make([]model.BookmarkView, 0, len(rows))
	for _, row := range rows {
		work, exists := workByID[row.WorkID]
		if !exists {
			continue
		}
		if readable[row.WorkID] {
			card, ok := cardMap[row.WorkID]
			if !ok {
				continue
			}
			items = append(items, model.BookmarkView{Work: card, Readable: true, BookmarkedAt: row.CreatedAt})
			continue
		}
		// P1-13：不可读收藏只返回最小占位/快照（id/title/state），不带实时摘要、协议、
		// 统计、最新版本指针等，避免从收藏侧通道泄露当前内容。
		placeholder := model.WorkCard{
			ID: work.ID, Title: work.Title, State: workState(&work),
			Archived:   work.ArchivedAt != nil,
			Moderation: model.WorkModerationView{State: work.ModerationState},
			Tags:       []string{},
		}
		reason := "作品当前不可读（已下架或已转私有）"
		items = append(items, model.BookmarkView{
			Work: placeholder, Readable: false, UnavailableReason: &reason, BookmarkedAt: row.CreatedAt,
		})
	}
	resp := map[string]any{"items": items}
	if hasNext {
		resp["nextCursor"] = httpx.EncodeCursor(httpx.Cursor{"o": offset + limit})
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// ---------- JSON 字段校验 ----------

func parseRequirementsJSON(raw string) ([]byte, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return []byte("[]"), nil
	}
	var arr []string
	if err := json.Unmarshal([]byte(raw), &arr); err != nil {
		return nil, httpx.Err(http.StatusBadRequest, "invalid", "requirements 必须是字符串数组")
	}
	if len(arr) > 30 {
		return nil, httpx.Err(http.StatusBadRequest, "invalid", "requirements 最多 30 项")
	}
	for _, r := range arr {
		if len([]rune(r)) > 300 {
			return nil, httpx.Err(http.StatusBadRequest, "invalid", "单条 requirements 不能超过 300 字符")
		}
	}
	if arr == nil {
		arr = []string{}
	}
	out, _ := json.Marshal(arr)
	return out, nil
}

func parseDependenciesJSON(raw string) ([]byte, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return []byte("[]"), nil
	}
	var arr []map[string]any
	if err := json.Unmarshal([]byte(raw), &arr); err != nil {
		return nil, httpx.Err(http.StatusBadRequest, "invalid", "dependencies 必须是对象数组")
	}
	if len(arr) > 30 {
		return nil, httpx.Err(http.StatusBadRequest, "invalid", "dependencies 最多 30 项")
	}
	for i, d := range arr {
		for k, v := range d {
			if _, ok := v.(string); !ok {
				return nil, httpx.ErrDetails(http.StatusBadRequest, "invalid", "dependencies 字段值必须是字符串", map[string]any{"index": i, "field": k})
			}
		}
	}
	if arr == nil {
		arr = []map[string]any{}
	}
	out, _ := json.Marshal(arr)
	if len(out) > 20000 {
		return nil, httpx.Err(http.StatusBadRequest, "invalid", "dependencies 过大")
	}
	return out, nil
}

func parseTaskSpecJSON(raw string) ([]byte, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return nil, nil
	}
	if len(raw) > 20000 {
		return nil, httpx.Err(http.StatusBadRequest, "invalid", "taskSpec 不能超过 20KB")
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return nil, httpx.Err(http.StatusBadRequest, "invalid", "taskSpec 必须是 JSON 对象")
	}
	out, _ := json.Marshal(v)
	return out, nil
}

func officeEntryPath(version *model.WorkVersion) string {
	if version == nil || version.PreviewEntry == nil {
		return ""
	}
	switch strings.ToLower(pathExt(*version.PreviewEntry)) {
	case ".docx", ".xlsx", ".pptx":
		return *version.PreviewEntry
	}
	return ""
}

func pathExt(p string) string {
	i := strings.LastIndexByte(p, '.')
	if i < 0 {
		return ""
	}
	return p[i:]
}
