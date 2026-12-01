package registry

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/model"
	"yaji/internal/storage"
	"yaji/internal/versionpipe"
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
		writeRegistryError(w, r, registryNotFound())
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

// writeRegistryError 写 Registry 错误响应：一律 private,no-store，避免共享缓存复用
// 过期/拒绝结果（P0-02/P1-17）。httpx.WriteJSON 会保留调用方已设置的 Cache-Control。
func writeRegistryError(w http.ResponseWriter, r *http.Request, err error) {
	w.Header().Set("Cache-Control", workstate.CacheControlPrivateNoStore)
	httpx.WriteError(w, r, err)
}

// registryWorkProjection / registryVersionRef 把 model 映射为 workstate 判定输入。
func registryWorkProjection(w *model.Work) workstate.Work {
	if w == nil {
		return workstate.Work{}
	}
	return workstate.Work{
		ID: w.ID, OwnerID: w.OwnerID, Visibility: w.Visibility,
		Archived: w.ArchivedAt != nil, ModerationState: w.ModerationState,
	}
}

func registryVersionRef(v *model.WorkVersion) workstate.VersionRef {
	if v == nil {
		return workstate.VersionRef{}
	}
	// R-01：Registry 与 works/包 API 共用 versionpipe 的公开暴露判定所需事实，
	// 不能只投影状态而漏掉法务/扫描字段（否则未确认旧版仍可经 Registry 分发）。
	facts := exposureFacts(v)
	return workstate.VersionRef{
		ID: v.ID, WorkID: v.WorkID, Semver: v.Semver, Status: v.Status,
		Prerelease: v.Prerelease, PublishedAt: v.PublishedAt,
		LicenseSource: v.LicenseSource, LegalConflict: facts.LegalConflict,
		LegalNeedsConfirmation: facts.LegalNeedsConfirmation,
		LicenseConfidence:      facts.LicenseConfidence, ScanBlocked: facts.ScanBlocked,
	}
}

// exposureFacts 把版本行字段映射为 versionpipe 的公开暴露事实（R-01 唯一事实源）。
func exposureFacts(v *model.WorkVersion) versionpipe.PublicExposureFacts {
	if v == nil {
		return versionpipe.PublicExposureFacts{}
	}
	return versionpipe.ExposureFactsFromVersion(v.Status, v.LicenseSource, v.LegalDetection, v.ScanFindings, v.ScanState)
}

// publiclyExposable 判定版本能否出现在 Registry 匿名公开面（R-01）。
func publiclyExposable(v *model.WorkVersion) bool {
	return versionpipe.PubliclyExposable(exposureFacts(v))
}

// distributionError 对 Registry 入口执行统一分发策略（P0-02）：Registry 面向匿名读者，
// 仅公开未下架 + allowDownload=true + published 版本可出 manifest/dist/files 字节。
// 下架按实例配置 410/404，私有/隔离/撤回按 workstate 语义 404/403/409，不泄露存在性。
func (s *Service) distributionError(work *model.Work, version *model.WorkVersion) *httpx.APIError {
	werr := workstate.CanDistribute(registryWorkProjection(work), registryVersionRef(version),
		workstate.GuestViewer(), work != nil && work.AllowDownload)
	if werr == nil {
		return nil
	}
	status := werr.HTTPStatus
	if werr.Code == workstate.CodeWorkTakenDown {
		status = s.takedownStatus()
	}
	return httpx.Err(status, werr.Code, werr.Message)
}

// isDynamicVersionRef 判断是否动态标签（latest/next）。动态标签的 manifest/dist 必须短缓存并重验，
// 精确版本可长缓存；见 P1-17。
func isDynamicVersionRef(ref string) bool {
	switch strings.ToLower(strings.TrimSpace(ref)) {
	case "latest", "next", "@latest", "@next":
		return true
	}
	return false
}

// cacheControlForVersionRef 返回 Registry 版本资源的缓存策略（S-03 lead 裁决）：
// 公开时 manifest/dist/files 一律 `public, max-age=30, must-revalidate`，不使用 immutable/
// 一年缓存；内容身份仍由 ETag/摘要保证，下架/转私/隔离/关下载后最多 30s 重验停止分发。
func cacheControlForVersionRef(ref string) string {
	_ = ref
	return "public, max-age=30, must-revalidate"
}

// activeFileExt 按扩展名识别可执行/可脚本化内容（即使元数据 Content-Type 被错标也要降级）。
func activeFileExt(filePath string) bool {
	switch strings.ToLower(path.Ext(filePath)) {
	case ".html", ".htm", ".xhtml", ".xht", ".svg", ".svgz", ".xml", ".xsl", ".xslt",
		".js", ".mjs", ".cjs", ".jsx", ".css", ".wasm", ".swf", ".pdf":
		return true
	}
	return false
}

// activeFileType 按 MIME 识别活动内容类型。
func activeFileType(contentType string) bool {
	switch strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0])) {
	case "text/html", "application/xhtml+xml", "image/svg+xml",
		"text/xml", "application/xml", "text/javascript", "application/javascript",
		"application/x-javascript", "application/ecmascript", "text/ecmascript",
		"text/css", "application/pdf", "application/wasm", "application/x-shockwave-flash":
		return true
	}
	return false
}

// safeFileContentType 返回 Registry files 的对外 Content-Type（P0-01）：
// 活动内容一律降级为 text/plain; charset=utf-8（或 octet-stream），其余保留元数据/扩展名类型；
// 空类型归一为 application/octet-stream，任何值都配合 nosniff + attachment。
func safeFileContentType(meta *model.FileMeta, filePath string) string {
	raw := ""
	if meta != nil {
		raw = strings.TrimSpace(meta.ContentType)
	}
	lower := strings.ToLower(raw)
	base := strings.TrimSpace(strings.SplitN(lower, ";", 2)[0])
	if raw == "" {
		base = strings.TrimSpace(strings.ToLower(mime.TypeByExtension(path.Ext(filePath))))
		if i := strings.IndexByte(base, ';'); i >= 0 {
			base = strings.TrimSpace(base[:i])
		}
	}
	if activeFileType(base) || activeFileExt(filePath) {
		// 即使被错标成 text/plain 的活动扩展名也统一按纯文本；绝不回内联 MIME。
		if activeFileExt(filePath) && !activeFileType(base) {
			return "application/octet-stream"
		}
		return "text/plain; charset=utf-8"
	}
	if base == "" {
		return "application/octet-stream"
	}
	if strings.HasPrefix(base, "text/") && !strings.Contains(lower, "charset") {
		return base + "; charset=utf-8"
	}
	return raw
}

// fileAttachmentDisposition 生成附件下载头（含 UTF-8 文件名安全编码）。
func fileAttachmentDisposition(filePath string) string {
	name := filePath
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	if name == "" {
		name = "file"
	}
	if disp := mime.FormatMediaType("attachment", map[string]string{"filename": name}); disp != "" {
		return disp
	}
	return `attachment; filename="file"`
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
			writeRegistryError(w, r, err)
			return
		}
		since = &t
	}
	cursor, err := httpx.DecodeCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		writeRegistryError(w, r, err)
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
				writeRegistryError(w, r, httpx.Err(http.StatusBadRequest, "invalid_cursor", "游标格式不正确"))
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
		writeRegistryError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取目录失败"))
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
		writeRegistryError(w, r, pkg.apiErr)
		return
	}
	if pkg.alias {
		s.redirectAlias(w, r, pkg, "/api/registry/packages", "")
		return
	}
	versions, ae := s.loadVersions(r.Context(), pkg.work.ID)
	if ae != nil {
		writeRegistryError(w, r, ae)
		return
	}
	packument, ae := s.buildPackument(pkg.work, pkg.owner, versions)
	if ae != nil {
		writeRegistryError(w, r, ae)
		return
	}
	s.writeJSON(w, r, packument, "public, max-age=30, must-revalidate")
}

// handleManifest 返回固定版本的版本清单（yaji/package-manifest/v1）。
func (s *Service) handleManifest(w http.ResponseWriter, r *http.Request) {
	pkg := s.resolvePackage(r)
	if pkg.apiErr != nil {
		writeRegistryError(w, r, pkg.apiErr)
		return
	}
	versionOrTag := r.PathValue("versionOrTag")
	if pkg.alias {
		s.redirectAlias(w, r, pkg, "/api/registry/packages", "/"+url.PathEscape(versionOrTag))
		return
	}
	versions, ae := s.loadVersions(r.Context(), pkg.work.ID)
	if ae != nil {
		writeRegistryError(w, r, ae)
		return
	}
	version, ae := s.selectVersion(versions, versionOrTag)
	if ae != nil {
		writeRegistryError(w, r, ae)
		return
	}
	if ae := s.distributionError(pkg.work, version); ae != nil {
		// P0-02：分发拒绝响应不得被共享缓存；httpx.WriteJSON 会保留调用方已设置的 Cache-Control。
		w.Header().Set("Cache-Control", workstate.CacheControlPrivateNoStore)
		writeRegistryError(w, r, ae)
		return
	}
	body, err := s.Blobs.GetManifest(r.Context(), *version.ManifestSHA256)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			writeRegistryError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "版本清单暂不可用"))
			return
		}
		writeRegistryError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "版本清单校验失败"))
		return
	}
	// 动态标签（latest/next）必须短 TTL 重验；精确版清单不可变可长缓存（P1-17）。
	// 下架/转私/隔离由前序 resolvePackage 与 distributionError 每次请求即时拦截。
	s.writeBytes(w, r, body, "application/json; charset=utf-8",
		manifestETag(*version.ManifestSHA256), cacheControlForVersionRef(versionOrTag))
}

// handleDist 返回固定版本的确定性 tarball（每次校验大小与 SHA-256）。
func (s *Service) handleDist(w http.ResponseWriter, r *http.Request) {
	pkg := s.resolvePackage(r)
	if pkg.apiErr != nil {
		writeRegistryError(w, r, pkg.apiErr)
		return
	}
	versionID := r.PathValue("version")
	if pkg.alias {
		s.redirectAlias(w, r, pkg, "/api/registry/packages", "/"+url.PathEscape(versionID)+"/dist")
		return
	}
	versions, ae := s.loadVersions(r.Context(), pkg.work.ID)
	if ae != nil {
		writeRegistryError(w, r, ae)
		return
	}
	version, ae := s.selectVersion(versions, versionID)
	if ae != nil {
		writeRegistryError(w, r, ae)
		return
	}
	if ae := s.distributionError(pkg.work, version); ae != nil {
		// P0-02：分发拒绝响应不得被共享缓存；httpx.WriteJSON 会保留调用方已设置的 Cache-Control。
		w.Header().Set("Cache-Control", workstate.CacheControlPrivateNoStore)
		writeRegistryError(w, r, ae)
		return
	}
	data, err := s.Blobs.GetVerified(r.Context(), *version.DistSHA256, *version.DistSize)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			writeRegistryError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "分发包暂不可用"))
			return
		}
		writeRegistryError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "分发包校验失败"))
		return
	}
	name := versionFileName(pkg.pkg, version)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// 精确版 tarball 不可变可长缓存；动态标签短 TTL 重验（P1-17）。
	written := s.writeBytes(w, r, data, "application/gzip", manifestETag(*version.DistSHA256),
		cacheControlForVersionRef(versionID))
	if written && s.installRecorder != nil {
		// P1-12：只有完整 200 GET 的 dist 字节成功写出才计 install；HEAD/304/4xx/5xx 不计，
		// 埋点失败由 api 层 SafeRecord 自行吞掉，不阻断分发。
		s.installRecorder(r, pkg.work, version)
	}
}

// handleFile 返回版本内单个文件（从内容寻址 blob 读取并校验）。不含公共 /blobs/{hash} 入口。
func (s *Service) handleFile(w http.ResponseWriter, r *http.Request) {
	pkg := s.resolvePackage(r)
	if pkg.apiErr != nil {
		writeRegistryError(w, r, pkg.apiErr)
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
		writeRegistryError(w, r, ae)
		return
	}
	version, ae := s.selectVersion(versions, versionID)
	if ae != nil {
		writeRegistryError(w, r, ae)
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
		writeRegistryError(w, r, httpx.Err(http.StatusNotFound, workstate.CodeNotFound, "文件不存在"))
		return
	}
	data, err := s.Blobs.Get(r.Context(), meta.SHA256)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			writeRegistryError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "文件对象暂不可用"))
			return
		}
		writeRegistryError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "文件对象校验失败"))
		return
	}
	if int64(len(data)) != meta.Size {
		writeRegistryError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "文件对象大小不一致"))
		return
	}
	if ae := s.distributionError(pkg.work, version); ae != nil {
		// P0-02：分发拒绝响应不得被共享缓存；httpx.WriteJSON 会保留调用方已设置的 Cache-Control。
		w.Header().Set("Cache-Control", workstate.CacheControlPrivateNoStore)
		writeRegistryError(w, r, ae)
		return
	}
	// P0-01：Registry 文件一律附件下载；活动内容降级为纯文本/octet-stream，禁止内联执行；
	// nosniff + CSP sandbox/frame-ancestors none 在 HTTP/HEAD/304 上保持一致（writeBytesWithHeaders）。
	headers := map[string]string{
		"Content-Disposition":          fileAttachmentDisposition(filePath),
		"X-Content-Type-Options":       "nosniff",
		"Content-Security-Policy":      "sandbox; default-src 'none'; frame-ancestors 'none'",
		"X-Frame-Options":              "DENY",
		"Cross-Origin-Resource-Policy": "same-origin",
	}
	s.writeBytesWithHeaders(w, r, data, safeFileContentType(meta, filePath),
		manifestETag(meta.SHA256), cacheControlForVersionRef(versionID), headers)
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
		writeRegistryError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "响应编码失败"))
		return
	}
	body := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	s.writeBytes(w, r, body, "application/json; charset=utf-8", etagOf(body), cacheControl)
}

// writeBytes 写入响应并处理条件请求（If-None-Match → 304）。
// 返回 true 表示本次写入了完整 200 响应体（GET 且非 304）；HEAD/304 返回 false。
func (s *Service) writeBytes(w http.ResponseWriter, r *http.Request, body []byte, contentType, etag, cacheControl string) bool {
	return s.writeBytesWithHeaders(w, r, body, contentType, etag, cacheControl, nil)
}

// writeBytesWithHeaders 在 writeBytes 基础上设置表示头（Content-Type/Disposition/CSP 等）。
// 关键：Content-Type 与附加头在 304/HEAD 分支之前写入，保证条件请求与缓存复用的表示语义一致
// （P0-01 要求 HTTP/HEAD/304 一致；304 不写 Content-Length 与正文）。
func (s *Service) writeBytesWithHeaders(w http.ResponseWriter, r *http.Request, body []byte, contentType, etag, cacheControl string, headers map[string]string) bool {
	w.Header().Set("X-Yaji-Protocol", ProtocolVersion)
	w.Header().Set("Cache-Control", cacheControl)
	w.Header().Set("ETag", etag)
	w.Header().Set("Content-Type", contentType)
	for k, v := range headers {
		w.Header().Set(k, v)
	}
	if matchesETag(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return false
	}
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return false
	}
	_, _ = w.Write(body)
	return true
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
