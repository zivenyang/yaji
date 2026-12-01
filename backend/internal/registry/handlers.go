package registry

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/model"
	"yaji/internal/storage"
	"yaji/internal/workstate"
)

// Register 注册只读 Registry 路由。调用方负责中间件与实例级限流；
// 本包路由不依赖 Cookie/会话，公开可读，不提供公共 /blobs/{hash} 入口。
func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/registry/.well-known", s.handleWellKnown)
	mux.HandleFunc("GET /api/registry/catalog", s.handleCatalog)
	mux.HandleFunc("GET /api/registry/packages/{owner}/{slug}", s.handlePackument)
	mux.HandleFunc("GET /api/registry/packages/{owner}/{slug}/{versionOrTag}", s.handleManifest)
	mux.HandleFunc("GET /api/registry/packages/{owner}/{slug}/{version}/dist", s.handleDist)
	mux.HandleFunc("GET /api/registry/packages/{owner}/{slug}/{version}/files/{path...}", s.handleFile)
}

// resolvedPackage 是解析后的包上下文。
type resolvedPackage struct {
	work   *model.Work
	owner  *model.User
	pkg    string
	alias  bool
	apiErr *httpx.APIError
}

// resolvePackage 解析 {owner}/{slug} 并做可见性校验。
func (s *Service) resolvePackage(r *http.Request) resolvedPackage {
	owner, ae := s.lookupOwner(r.Context(), r.PathValue("owner"))
	if ae != nil {
		return resolvedPackage{apiErr: ae}
	}
	work, alias, ae := s.lookupWork(r.Context(), owner, r.PathValue("slug"))
	if ae != nil {
		return resolvedPackage{apiErr: ae}
	}
	if ae := s.ensureReadable(work); ae != nil {
		return resolvedPackage{apiErr: ae}
	}
	pkg, ae := s.packageName(work, owner)
	if ae != nil {
		return resolvedPackage{apiErr: ae}
	}
	return resolvedPackage{work: work, owner: owner, pkg: pkg, alias: alias}
}

// redirectAlias 把旧 slug 请求 308 到 canonical 包路径；JSON 场景同时返回 redirectedTo。
func (s *Service) redirectAlias(w http.ResponseWriter, r *http.Request, pkg resolvedPackage, basePath, suffix string) {
	if pkg.work.Slug == nil {
		httpx.WriteError(w, r, registryNotFound())
		return
	}
	target := basePath + "/" + url.PathEscape(pkg.owner.Username) + "/" + url.PathEscape(*pkg.work.Slug) + suffix
	if r.Header.Get("Accept") != "" && strings.Contains(r.Header.Get("Accept"), "application/json") {
		httpx.WriteJSON(w, http.StatusPermanentRedirect, map[string]any{
			"redirectedTo": target,
			"package":      pkg.pkg,
			"operationId":  httpx.OperationID(r.Context()),
		})
		return
	}
	http.Redirect(w, r, target, http.StatusPermanentRedirect)
}

// handleWellKnown 返回 Registry 协议与实例发现信息。
func (s *Service) handleWellKnown(w http.ResponseWriter, r *http.Request) {
	body := map[string]any{
		"schema":   "yaji-registry/v1",
		"protocol": ProtocolVersion,
		"instance": s.Cfg.InstanceID,
		"origin":   s.Cfg.PublicOrigin,
		"endpoints": map[string]string{
			"catalog":   "/api/registry/catalog",
			"packument": "/api/registry/packages/{owner}/{slug}",
			"manifest":  "/api/registry/packages/{owner}/{slug}/{versionOrTag}",
			"dist":      "/api/registry/packages/{owner}/{slug}/{version}/dist",
			"files":     "/api/registry/packages/{owner}/{slug}/{version}/files/{path}",
		},
		"distFormat": "tgz-v1",
	}
	s.writeJSON(w, r, body, "public, max-age=300")
}

// catalogItem 是增量目录条目，供镜像站按 updatedAt 同步。
type catalogItem struct {
	Package    string    `json:"package"`
	WorkID     string    `json:"workId"`
	Owner      OwnerRef  `json:"owner"`
	Visibility string    `json:"visibility"`
	Archived   bool      `json:"archived"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// handleCatalog 返回公开包的增量目录（含已归档，不含已下架）。
// 只做元数据同步；版本与分发包由 packument/manifest/dist 获取。
func (s *Service) handleCatalog(w http.ResponseWriter, r *http.Request) {
	const pageSize = 100
	sinceRaw := strings.TrimSpace(r.URL.Query().Get("since"))
	var since *time.Time
	if sinceRaw != "" {
		t, err := httpx.ParseTime(sinceRaw)
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		since = &t
	}
	cursor, err := httpx.DecodeCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	sql := `select w.id, w.owner_id, w.slug, u.username, u.display_name,
			w.visibility, w.moderation_state, w.archived_at, w.updated_at
		from works w join users u on u.id = w.owner_id
		where w.visibility = 'public' and w.moderation_state = 'clear' and w.slug is not null`
	args := []any{}
	add := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if since != nil {
		sql += ` and w.updated_at > ` + add(*since)
	}
	if cursor != nil {
		tsRaw, _ := cursor["t"].(string)
		idRaw, _ := cursor["id"].(string)
		if tsRaw != "" && idRaw != "" {
			ts, perr := time.Parse(time.RFC3339Nano, tsRaw)
			if perr != nil {
				httpx.WriteError(w, r, httpx.Err(http.StatusBadRequest, "invalid_cursor", "游标格式不正确"))
				return
			}
			sql += ` and (w.updated_at, w.id) > (` + add(ts) + `, ` + add(idRaw) + `)`
		}
	}
	sql += ` order by w.updated_at asc, w.id asc limit ` + add(pageSize+1)
	type catalogRow struct {
		ID              string     `db:"id"`
		OwnerID         string     `db:"owner_id"`
		Slug            *string    `db:"slug"`
		Username        string     `db:"username"`
		DisplayName     string     `db:"display_name"`
		Visibility      string     `db:"visibility"`
		ModerationState string     `db:"moderation_state"`
		ArchivedAt      *time.Time `db:"archived_at"`
		UpdatedAt       time.Time  `db:"updated_at"`
	}
	rows, qerr := db.All[catalogRow](r.Context(), s.Store, sql, args...)
	if qerr != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取目录失败"))
		return
	}
	hasNext := len(rows) > pageSize
	if hasNext {
		rows = rows[:pageSize]
	}
	items := make([]catalogItem, 0, len(rows))
	for _, row := range rows {
		if row.Slug == nil {
			continue
		}
		items = append(items, catalogItem{
			Package:    "@" + row.Username + "/" + *row.Slug,
			WorkID:     row.ID,
			Owner:      OwnerRef{ID: row.OwnerID, Username: row.Username, DisplayName: row.DisplayName},
			Visibility: row.Visibility, Archived: row.ArchivedAt != nil, UpdatedAt: row.UpdatedAt,
		})
	}
	resp := map[string]any{"items": items}
	if hasNext && len(rows) > 0 {
		last := rows[len(rows)-1]
		resp["nextCursor"] = httpx.EncodeCursor(httpx.Cursor{
			"t":  last.UpdatedAt.UTC().Format(time.RFC3339Nano),
			"id": last.ID,
		})
	}
	s.writeJSON(w, r, resp, "public, max-age=30, must-revalidate")
}

// handlePackument 返回包元数据（dist-tags/versions/visible 状态/license/origin）。
func (s *Service) handlePackument(w http.ResponseWriter, r *http.Request) {
	pkg := s.resolvePackage(r)
	if pkg.apiErr != nil {
		httpx.WriteError(w, r, pkg.apiErr)
		return
	}
	if pkg.alias {
		s.redirectAlias(w, r, pkg, "/api/registry/packages", "")
		return
	}
	versions, ae := s.loadVersions(r.Context(), pkg.work.ID)
	if ae != nil {
		httpx.WriteError(w, r, ae)
		return
	}
	packument, ae := s.buildPackument(pkg.work, pkg.owner, versions)
	if ae != nil {
		httpx.WriteError(w, r, ae)
		return
	}
	s.writeJSON(w, r, packument, "public, max-age=30, must-revalidate")
}

// handleManifest 返回固定版本的版本清单（yaji/package-manifest/v1）。
func (s *Service) handleManifest(w http.ResponseWriter, r *http.Request) {
	pkg := s.resolvePackage(r)
	if pkg.apiErr != nil {
		httpx.WriteError(w, r, pkg.apiErr)
		return
	}
	versionOrTag := r.PathValue("versionOrTag")
	if pkg.alias {
		s.redirectAlias(w, r, pkg, "/api/registry/packages", "/"+url.PathEscape(versionOrTag))
		return
	}
	versions, ae := s.loadVersions(r.Context(), pkg.work.ID)
	if ae != nil {
		httpx.WriteError(w, r, ae)
		return
	}
	version, ae := s.selectVersion(versions, versionOrTag)
	if ae != nil {
		httpx.WriteError(w, r, ae)
		return
	}
	body, err := s.Blobs.GetManifest(r.Context(), *version.ManifestSHA256)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "版本清单暂不可用"))
			return
		}
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "版本清单校验失败"))
		return
	}
	// 清单内容不可变，可长期缓存；takedown/转私仍由前面的可见性校验即时拦截。
	s.writeBytes(w, r, body, "application/json", manifestETag(*version.ManifestSHA256), "public, max-age=31536000, immutable")
}

// handleDist 返回固定版本的确定性 tarball（每次校验大小与 SHA-256）。
func (s *Service) handleDist(w http.ResponseWriter, r *http.Request) {
	pkg := s.resolvePackage(r)
	if pkg.apiErr != nil {
		httpx.WriteError(w, r, pkg.apiErr)
		return
	}
	versionID := r.PathValue("version")
	if pkg.alias {
		s.redirectAlias(w, r, pkg, "/api/registry/packages", "/"+url.PathEscape(versionID)+"/dist")
		return
	}
	versions, ae := s.loadVersions(r.Context(), pkg.work.ID)
	if ae != nil {
		httpx.WriteError(w, r, ae)
		return
	}
	version, ae := s.selectVersion(versions, versionID)
	if ae != nil {
		httpx.WriteError(w, r, ae)
		return
	}
	data, err := s.Blobs.GetVerified(r.Context(), *version.DistSHA256, *version.DistSize)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "分发包暂不可用"))
			return
		}
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "分发包校验失败"))
		return
	}
	name := versionFileName(pkg.pkg, version)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	s.writeBytes(w, r, data, "application/gzip", manifestETag(*version.DistSHA256), "public, max-age=300, must-revalidate")
}

// handleFile 返回版本内单个文件（从内容寻址 blob 读取并校验）。不含公共 /blobs/{hash} 入口。
func (s *Service) handleFile(w http.ResponseWriter, r *http.Request) {
	pkg := s.resolvePackage(r)
	if pkg.apiErr != nil {
		httpx.WriteError(w, r, pkg.apiErr)
		return
	}
	versionID := r.PathValue("version")
	filePath := strings.TrimPrefix(r.PathValue("path"), "/")
	if pkg.alias {
		s.redirectAlias(w, r, pkg, "/api/registry/packages", "/"+url.PathEscape(versionID)+"/files/"+escapePath(filePath))
		return
	}
	versions, ae := s.loadVersions(r.Context(), pkg.work.ID)
	if ae != nil {
		httpx.WriteError(w, r, ae)
		return
	}
	version, ae := s.selectVersion(versions, versionID)
	if ae != nil {
		httpx.WriteError(w, r, ae)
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
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, workstate.CodeNotFound, "文件不存在"))
		return
	}
	data, err := s.Blobs.Get(r.Context(), meta.SHA256)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "文件对象暂不可用"))
			return
		}
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "文件对象校验失败"))
		return
	}
	if int64(len(data)) != meta.Size {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "文件对象大小不一致"))
		return
	}
	contentType := meta.ContentType
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	s.writeBytes(w, r, data, contentType, manifestETag(meta.SHA256), "public, max-age=300, must-revalidate")
}

// manifestETag 把摘要转成强 ETag。
func manifestETag(digest string) string {
	if bare, ok := storage.BareSHA256(digest); ok {
		return `"` + bare + `"`
	}
	return `"` + strings.TrimSpace(digest) + `"`
}

// writeJSON 序列化并写入 JSON 响应，带 ETag/If-None-Match 与 Registry 响应头。
func (s *Service) writeJSON(w http.ResponseWriter, r *http.Request, v any, cacheControl string) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "响应编码失败"))
		return
	}
	body := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	s.writeBytes(w, r, body, "application/json; charset=utf-8", etagOf(body), cacheControl)
}

// writeBytes 写入响应并处理条件请求（If-None-Match → 304）。
func (s *Service) writeBytes(w http.ResponseWriter, r *http.Request, body []byte, contentType, etag, cacheControl string) {
	w.Header().Set("X-Yaji-Protocol", ProtocolVersion)
	w.Header().Set("Cache-Control", cacheControl)
	w.Header().Set("ETag", etag)
	if matchesETag(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

func etagOf(body []byte) string { return `"` + storage.SHA256Hex(body) + `"` }

// matchesETag 支持逗号分隔的多个 ETag、弱校验前缀与 "*"。
func matchesETag(header, etag string) bool {
	header = strings.TrimSpace(header)
	if header == "" {
		return false
	}
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "*" || part == etag || strings.TrimPrefix(part, "W/") == etag {
			return true
		}
	}
	return false
}

// escapePath 对多段文件路径逐段转义，保留 "/"。
func escapePath(p string) string {
	segments := strings.Split(p, "/")
	for i := range segments {
		segments[i] = url.PathEscape(segments[i])
	}
	return strings.Join(segments, "/")
}
