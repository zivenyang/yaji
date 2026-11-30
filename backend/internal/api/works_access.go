package api

import (
	"context"
	"encoding/json"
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

type bookmarkRequest struct {
	VersionID string `json:"versionId"`
}

func (s *Server) handlePutBookmark(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireScope(r, auth.ScopeSocial)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var req bookmarkRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if req.VersionID == "" {
		httpx.WriteError(w, r, s.invalid("versionId 不能为空"))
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
	if _, err := s.getVersionInWork(r.Context(), work.ID, req.VersionID); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	_, err = s.Store.Exec(r.Context(), `insert into bookmarks(user_id,work_id,version_id,created_at)
		values($1,$2,$3,now()) on conflict (user_id,work_id) do update set version_id=excluded.version_id, created_at=now()`,
		actor.User.ID, work.ID, req.VersionID)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "收藏失败"))
		return
	}
	s.audit(r, "work.bookmark", "work", work.ID, "success", "", map[string]any{"versionId": req.VersionID})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"bookmarked": true, "versionId": req.VersionID, "operationId": httpx.OperationID(r.Context())})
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
	if !canReadWork(actor, work) {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	tag, err := s.Store.Exec(r.Context(), `delete from bookmarks where user_id=$1 and work_id=$2`, actor.User.ID, work.ID)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "取消收藏失败"))
		return
	}
	if tag.RowsAffected() > 0 {
		s.audit(r, "work.unbookmark", "work", work.ID, "success", "", nil)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"bookmarked": false, "versionId": nil, "operationId": httpx.OperationID(r.Context())})
}

// ---------- 文件 ----------

func (s *Server) handleVersionFiles(w http.ResponseWriter, r *http.Request) {
	actor := s.actor(r)
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !canReadWork(actor, work) {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	version, err := s.getVersionInWork(r.Context(), work.ID, r.PathValue("versionId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !canReadVersion(actor, work, version) {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "version_not_found", "指定版本不可见"))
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
	if !canReadWork(actor, work) {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	version, err := s.getVersionInWork(r.Context(), work.ID, r.PathValue("versionId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !canReadVersion(actor, work, version) {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "version_not_found", "指定版本不可见"))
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
	data, err := s.Blob.Get(r.Context(), storage.FileKey(version.ID, meta.Path))
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "file_not_found", "文件内容不存在"))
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
	actor := s.actor(r)
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !canReadWork(actor, work) {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	version, err := s.getVersionInWork(r.Context(), work.ID, r.PathValue("versionId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !canReadVersion(actor, work, version) {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "version_not_found", "指定版本不可见"))
		return
	}
	if version.Status != "published" {
		httpx.WriteError(w, r, s.conflict("invalid_state", "只能为已发布版本创建下载票据"))
		return
	}
	agent, _ := r.Context().Value(agentToolContextKey{}).(bool)
	if agent && (actor == nil || actor.AccessTokenID == "") {
		httpx.WriteError(w, r, httpx.Err(http.StatusUnauthorized, "invalid_token", "Agent 传输需要 OAuth Bearer"))
		return
	}
	ticketID, token, expires, err := s.createTicket(r.Context(), "download", work.ID, version.ID, work.Visibility, actor)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "创建下载票据失败"))
		return
	}
	s.audit(r, "version.download_ticket", "version", version.ID, "success", "", map[string]any{"workId": work.ID})
	if agent {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"downloadId": ticketID, "versionId": version.ID, "sha256": version.PackageSHA256,
			"size": packageSize(r.Context(), s, version), "expiresAt": expires, "method": http.MethodGet,
			"url": strings.TrimRight(s.Cfg.PublicOrigin, "/") + "/api/transfers/downloads/by-id/" + ticketID,
		})
		return
	}
	httpx.WriteJSON(w, http.StatusOK, model.DownloadTicketView{
		URL:       strings.TrimRight(s.Cfg.PublicOrigin, "/") + "/api/transfers/downloads/" + token,
		SHA256:    version.PackageSHA256,
		Size:      packageSize(r.Context(), s, version),
		ExpiresAt: expires,
	})
}

func packageSize(ctx context.Context, s *Server, v *model.Version) int64 {
	if data, err := s.Blob.Get(ctx, storage.PackageKey(v.ID)); err == nil {
		return int64(len(data))
	}
	return 0
}

func (s *Server) handlePreviewTicket(w http.ResponseWriter, r *http.Request) {
	actor := s.actor(r)
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !canReadWork(actor, work) {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	version, err := s.getVersionInWork(r.Context(), work.ID, r.PathValue("versionId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !canReadVersion(actor, work, version) {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "version_not_found", "指定版本不可见"))
		return
	}
	if !s.Cfg.PreviewEnabled {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "not_found", "预览服务已关闭"))
		return
	}
	if version.Status != "published" || version.PreviewEntry == nil || *version.PreviewEntry == "" {
		httpx.WriteError(w, r, s.conflict("preview_unavailable", "该版本没有可用的网页预览入口或尚未发布"))
		return
	}
	_, token, expires, err := s.createTicket(r.Context(), "preview", work.ID, version.ID, work.Visibility, actor)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "创建预览票据失败"))
		return
	}
	u := strings.TrimRight(s.Cfg.PreviewBaseURL, "/") + "/pv/" + token + "/" + escapePreviewPath(*version.PreviewEntry)
	s.audit(r, "version.preview_ticket", "version", version.ID, "success", "", map[string]any{"workId": work.ID})
	httpx.WriteJSON(w, http.StatusOK, model.PreviewTicketView{URL: u, ExpiresAt: expires})
}

// createTicket 创建下载/预览票据，只把哈希写入数据库。
// 票据同时绑定签发时的会话/访问令牌与作品可见性：私有票据在退出、撤销令牌或
// 会话过期后立即失效；公开票据在作品转私时由转私事务批量撤销。
func (s *Server) createTicket(ctx context.Context, kind, workID, versionID, visibility string, actor *auth.Actor) (string, string, time.Time, error) {
	token := ids.Token(32)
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
	if visibility != "public" {
		visibility = "private"
	}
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
	rows, err := db.All[struct {
		WorkID    string    `db:"work_id"`
		VersionID string    `db:"version_id"`
		CreatedAt time.Time `db:"created_at"`
	}](r.Context(), s.Store, `select work_id, version_id, created_at from bookmarks where user_id=$1 order by created_at desc limit 100`, actor.User.ID)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取收藏失败"))
		return
	}
	type pair struct {
		workID, versionID string
	}
	visible := []pair{}
	works := []model.Work{}
	for _, row := range rows {
		work, err := s.getWork(r.Context(), row.WorkID)
		if err != nil || !canReadWork(actor, work) {
			continue
		}
		visible = append(visible, pair{row.WorkID, row.VersionID})
		works = append(works, *work)
	}
	cards, _ := s.buildCards(r.Context(), actor, works)
	cardMap := map[string]model.WorkCard{}
	for _, c := range cards {
		cardMap[c.ID] = c
	}
	items := make([]model.BookmarkView, 0, len(visible))
	for _, p := range visible {
		card, ok := cardMap[p.workID]
		if !ok {
			continue
		}
		var status *string
		var version *model.Version
		if v, err := s.getVersionInWork(r.Context(), p.workID, p.versionID); err == nil {
			version = v
			st := v.Status
			status = &st
		}
		readable := version != nil && canReadVersion(actor, mustWork(card, works), version)
		if version != nil && version.Status != "published" {
			readable = false
		}
		bv := model.BookmarkView{Work: card, VersionID: p.versionID, VersionStatus: status, Readable: readable}
		if !readable {
			reason := "收藏版本已撤回或不可用"
			bv.UnavailableReason = &reason
		}
		items = append(items, bv)
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func mustWork(card model.WorkCard, works []model.Work) *model.Work {
	for i := range works {
		if works[i].ID == card.ID {
			return &works[i]
		}
	}
	return nil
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
