package mirror

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"yaji/internal/httpx"
	"yaji/internal/policy"
)

// Server 是只读镜像 HTTP 服务与缓存/同步状态的持有者。不依赖数据库。
type Server struct {
	cfg     Config
	baseURL *url.URL
	origin  *originClient
	cache   *Cache
	logger  *slog.Logger

	now     func() time.Time
	flights *flightGroup

	stateMu   sync.Mutex
	state     syncState
	statePath string

	purgeMu     sync.Mutex
	purgeEpochs map[string]uint64
	purging     map[string]bool
	purgeCond   *sync.Cond

	syncMu sync.Mutex

	// 权威分发判定（拒绝/确认）持久化状态；decisionMu 保护。
	decisionMu     sync.Mutex
	decisions      map[string]*packageDecision
	decisionPath   string
	decisionsDirty bool

	// 测试注入点：默认使用真实落盘/清理实现，便于验证失败时仍 fail-closed。
	persistDecisions   func(path string, data []byte, perm os.FileMode) error
	removeCacheEntries func(match func(Entry) bool) (int, error)
}

// NewServer 构造镜像服务：校验配置、打开文件缓存、加载同步状态。
func NewServer(cfg Config, logger *slog.Logger) (*Server, error) {
	cfg = cfg.withDefaults()
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	base, err := parseOrigin(cfg.Origin)
	if err != nil {
		return nil, err
	}
	cache, err := OpenCache(cfg.CacheDir)
	if err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{}))
	}
	statePath := filepath.Join(cfg.CacheDir, syncStateFileName)
	state, err := loadSyncState(statePath)
	if err != nil {
		return nil, err
	}
	decisionPath := filepath.Join(cfg.CacheDir, decisionFileName)
	decisions, err := loadDecisions(decisionPath)
	if err != nil {
		return nil, err
	}
	s := &Server{
		cfg:          cfg,
		baseURL:      base,
		origin:       newOriginClient(base, cfg.HTTPTimeout, cfg.MaxBytes),
		cache:        cache,
		logger:       logger,
		now:          time.Now,
		flights:      newFlightGroup(),
		state:        state,
		statePath:    statePath,
		purgeEpochs:  map[string]uint64{},
		purging:      map[string]bool{},
		decisions:    decisions,
		decisionPath: decisionPath,
	}
	s.persistDecisions = writeFileAtomic
	s.removeCacheEntries = cache.DeleteMatching
	s.purgeCond = sync.NewCond(&s.purgeMu)
	// 测试可替换 s.now；缓存时间戳跟随服务时钟。
	s.cache.now = func() time.Time { return s.now() }
	return s, nil
}

// Mode 返回镜像模式。
func (s *Server) Mode() Mode { return s.cfg.Mode }

// Addr 返回监听地址。
func (s *Server) Addr() string { return s.cfg.Addr }

// Close 释放资源（当前缓存无后台句柄，保留给 cmd 生命周期对称关闭）。
func (s *Server) Close() error { return nil }

// originHeader 返回响应头 X-Yaji-Origin 的值（配置的单一 origin，不含凭据）。
// purgeEpochFor / bumpPurgeEpoch 使 purge 与在途回源写入互斥：回源开始后若发生
// purge，旧代次响应不得再写回缓存（否则 purge 成功后旧 packument 会复活）。
func (s *Server) purgeEpochFor(pkg string) uint64 {
	s.purgeMu.Lock()
	defer s.purgeMu.Unlock()
	for s.purging[pkg] {
		s.purgeCond.Wait()
	}
	return s.purgeEpochs[pkg]
}

// beginPurge/endPurge 线性化“失效代次 + 物理删除”：期间新回源等待，
// 旧回源响应因代次不匹配被拒绝。
func (s *Server) beginPurge(pkg string) {
	s.purgeMu.Lock()
	s.purgeEpochs[pkg]++
	s.purging[pkg] = true
	s.purgeMu.Unlock()
}

func (s *Server) endPurge(pkg string) {
	s.purgeMu.Lock()
	delete(s.purging, pkg)
	s.purgeCond.Broadcast()
	s.purgeMu.Unlock()
}

func (s *Server) bumpPurgeEpoch(pkg string) uint64 {
	s.purgeMu.Lock()
	defer s.purgeMu.Unlock()
	s.purgeEpochs[pkg]++
	return s.purgeEpochs[pkg]
}

// withPurgeEpoch 在同一把锁内校验代次并执行写入，确保 purge 返回后旧响应
// 不可能再写入缓存。只用于短小的缓存提交，不包裹 origin 网络请求。
func (s *Server) withPurgeEpoch(pkg string, epoch uint64, fn func() error) error {
	s.purgeMu.Lock()
	defer s.purgeMu.Unlock()
	for s.purging[pkg] {
		s.purgeCond.Wait()
	}
	if s.purgeEpochs[pkg] != epoch {
		return errPurgeRace
	}
	return fn()
}

func (s *Server) originHeader() string {
	return strings.TrimRight(strings.TrimSpace(s.cfg.Origin), "/")
}

// Handler 返回只读镜像 HTTP 处理器。
func (s *Server) Handler() http.Handler {
	return s.withBaseHeaders(http.HandlerFunc(s.route))
}

func (s *Server) withBaseHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Yaji-Origin", s.originHeader())
		h.Set("X-Yaji-Mirror", string(s.cfg.Mode))
		h.Set("X-Yaji-Protocol", "1")
		h.Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

// route 是手写路由：只暴露契约 §7.2 的只读端点；其余路径/方法统一 405 + Allow。
func (s *Server) route(w http.ResponseWriter, r *http.Request) {
	escaped := r.URL.EscapedPath()
	switch {
	case escaped == "/healthz":
		s.requireGET(w, r, s.handleHealth)
	case escaped == "/api/mirror/status":
		s.requireGET(w, r, s.handleStatus)
	case escaped == "/api/mirror/purge":
		s.requirePOST(w, r, s.handlePurge)
	case escaped == "/api/registry/.well-known":
		s.requireGET(w, r, s.handleWellKnown)
	case escaped == "/api/registry/catalog":
		s.requireGET(w, r, s.handleCatalog)
	case strings.HasPrefix(escaped, "/api/registry/packages/"):
		s.requireGET(w, r, s.handlePackagePath)
	default:
		// 未知路径也按契约返回 405 + Allow，避免暴露内部路由结构。
		w.Header().Set("Allow", "GET, HEAD")
		s.writeMirrorError(w, r, errMethodNotAllowed())
	}
}

func (s *Server) requireGET(w http.ResponseWriter, r *http.Request, next func(http.ResponseWriter, *http.Request)) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		s.writeMirrorError(w, r, errMethodNotAllowed())
		return
	}
	next(w, r)
}

func (s *Server) requirePOST(w http.ResponseWriter, r *http.Request, next func(http.ResponseWriter, *http.Request)) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		s.writeMirrorError(w, r, errMethodNotAllowed())
		return
	}
	next(w, r)
}

// handlePackagePath 解析 /api/registry/packages/{owner}/{slug}[...] 的路径形态。
func (s *Server) handlePackagePath(w http.ResponseWriter, r *http.Request) {
	escaped := r.URL.EscapedPath()
	rest := strings.TrimPrefix(escaped, "/api/registry/packages/")
	rawSegs := strings.Split(rest, "/")
	segs := make([]string, len(rawSegs))
	for i := range rawSegs {
		seg, err := url.PathUnescape(rawSegs[i])
		if err != nil {
			s.writeMirrorError(w, r, errNotFound())
			return
		}
		segs[i] = seg
	}
	if len(segs) < 2 || segs[0] == "" || segs[1] == "" {
		w.Header().Set("Allow", "GET, HEAD")
		s.writeMirrorError(w, r, errMethodNotAllowed())
		return
	}
	owner, slug := segs[0], segs[1]
	switch {
	case len(segs) == 2:
		s.handlePackument(w, r, owner, slug)
	case len(segs) == 3 && segs[2] != "":
		s.handleManifest(w, r, owner, slug, segs[2])
	case len(segs) == 4 && segs[2] != "" && segs[3] == "dist":
		s.handleDist(w, r, owner, slug, segs[2])
	case len(segs) >= 5 && segs[2] != "" && segs[3] == "files":
		filePath := strings.TrimPrefix(strings.Join(segs[4:], "/"), "/")
		s.handleFile(w, r, owner, slug, segs[2], filePath)
	default:
		w.Header().Set("Allow", "GET, HEAD")
		s.writeMirrorError(w, r, errMethodNotAllowed())
	}
}

// ---------- 管理端点 ----------

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	httpx.SetCache(w, "no-store", "")
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"mode":     string(s.cfg.Mode),
		"origin":   s.originHeader(),
		"protocol": 1,
	})
}

// Status 是 /api/mirror/status 的响应体（契约 §7.2；不含任何凭据）。
type Status struct {
	Mode       string     `json:"mode"`
	Origin     string     `json:"origin"`
	CacheDir   string     `json:"cacheDir"`
	Packuments int        `json:"packuments"`
	Manifests  int        `json:"manifests"`
	Dists      int        `json:"dists"`
	StaleItems int        `json:"staleItems"`
	LastSyncAt *time.Time `json:"lastSyncAt"`
	LastError  string     `json:"lastError"`
	Healthy    bool       `json:"healthy"`
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	httpx.SetCache(w, "no-store", "")
	httpx.WriteJSON(w, http.StatusOK, s.Status())
}

// Status 计算当前镜像健康摘要。
func (s *Server) Status() Status {
	now := s.now()
	stats := s.cache.Stats(now, s.cfg.ttlFor)
	s.stateMu.Lock()
	lastSyncAt := s.state.LastSyncAt
	lastError := s.state.LastError
	s.stateMu.Unlock()
	healthy := true
	if s.cfg.Mode == ModeSync {
		healthy = lastError == ""
	}
	return Status{
		Mode:       string(s.cfg.Mode),
		Origin:     s.originHeader(),
		CacheDir:   s.cfg.CacheDir,
		Packuments: stats.Packuments,
		Manifests:  stats.Manifests,
		Dists:      stats.Dists,
		StaleItems: stats.Stale,
		LastSyncAt: lastSyncAt,
		LastError:  lastError,
		Healthy:    healthy,
	}
}

// purgeRequest 是 POST /api/mirror/purge 的请求体。
type purgeRequest struct {
	Owner   string `json:"owner"`
	Slug    string `json:"slug"`
	Version string `json:"version,omitempty"`
}

func (s *Server) handlePurge(w http.ResponseWriter, r *http.Request) {
	if s.cfg.AdminToken == "" {
		// 未配置 token 时端点视为不存在，避免暴露管理面。
		s.writeMirrorError(w, r, errNotFound())
		return
	}
	token := bearerToken(r.Header.Get("Authorization"))
	if token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(s.cfg.AdminToken)) != 1 {
		s.writeMirrorError(w, r, errInvalidMirrorToken())
		return
	}
	var req purgeRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		s.writeMirrorError(w, r, errInvalidRequest())
		return
	}
	owner, slug, ok := validatePackagePath(req.Owner, req.Slug)
	if !ok {
		s.writeMirrorError(w, r, errInvalidRequest())
		return
	}
	pkg := packageKey(owner, slug)
	version := strings.TrimSpace(req.Version)
	if version != "" && !validVersionSelector(version) {
		s.writeMirrorError(w, r, errInvalidRequest())
		return
	}
	s.beginPurge(pkg)
	var purged int
	var err error
	if version == "" {
		purged, err = s.cache.PurgePackage(pkg)
	} else {
		purged, err = s.cache.PurgeVersion(pkg, version)
	}
	s.endPurge(pkg)
	if err != nil {
		s.logger.Error("镜像缓存清理失败", "package", pkg, "version", version, "error", err)
		s.writeMirrorError(w, r, errIntegrityError())
		return
	}
	s.logger.Info("镜像缓存已清理", "package", pkg, "version", version, "entries", purged)
	httpx.SetCache(w, "no-store", "")
	resp := map[string]any{"purged": purged, "package": pkg}
	if version != "" {
		resp["version"] = version
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// ---------- 响应与错误 ----------

// mirrorError 是镜像自身产生的稳定错误（code/status 按契约 §3.2 镜像侧错误码）。
type mirrorError struct {
	status  int
	code    string
	message string
	allow   string
}

func (e *mirrorError) Error() string { return e.code + ": " + e.message }

func errNotFound() *mirrorError {
	return &mirrorError{status: http.StatusNotFound, code: "not_found", message: "对象不存在"}
}

func errMethodNotAllowed() *mirrorError {
	return &mirrorError{status: http.StatusMethodNotAllowed, code: "method_not_allowed", message: "只读镜像仅支持 GET/HEAD（管理清理仅支持 POST）"}
}

func errOriginUnavailable() *mirrorError {
	return &mirrorError{status: http.StatusBadGateway, code: "origin_unavailable", message: "镜像源暂不可用，请稍后重试"}
}

func errIntegrityError() *mirrorError {
	return &mirrorError{status: http.StatusBadGateway, code: "mirror_integrity_error", message: "镜像缓存校验失败，已拒绝分发损坏内容"}
}

func errInvalidMirrorToken() *mirrorError {
	return &mirrorError{status: http.StatusUnauthorized, code: "invalid_mirror_token", message: "镜像管理令牌无效"}
}

func errInvalidRequest() *mirrorError {
	return &mirrorError{status: http.StatusBadRequest, code: "invalid", message: "请求参数不合法"}
}

// writeMirrorError 统一写镜像错误（JSON 外壳与源站一致，no-store）。
func (s *Server) writeMirrorError(w http.ResponseWriter, r *http.Request, me *mirrorError) {
	if me.allow != "" {
		w.Header().Set("Allow", me.allow)
	}
	httpx.WriteError(w, r, httpx.Err(me.status, me.code, me.message))
}

// writeOriginStatus 把 origin 的 404/410 原样回传（保留其错误码与“停止分发”语义），
// 同时已由调用方完成缓存清理。
func (s *Server) writeOriginStatus(w http.ResponseWriter, r *http.Request, resp *originResponse) {
	if len(resp.Body) == 0 {
		switch resp.Status {
		case http.StatusGone:
			s.writeMirrorError(w, r, &mirrorError{status: http.StatusGone, code: "gone", message: "对象已不可用"})
		default:
			s.writeMirrorError(w, r, errNotFound())
		}
		return
	}
	httpx.SetCache(w, "no-store", "")
	writeBody(w, r, resp.Status, resp.ContentType, resp.Body)
}

// serveEntry 从缓存读取并校验 body 后写出；坏缓存删除并返回 502 mirror_integrity_error。
func (s *Server) serveEntry(w http.ResponseWriter, r *http.Request, e Entry, stale bool) {
	body, err := s.cache.ReadBody(e)
	if err != nil {
		if errors.Is(err, ErrIntegrity) {
			_, _ = s.cache.Delete(e.Key)
			s.logger.Warn("镜像缓存校验失败，已删除并拒绝分发",
				"kind", e.Kind, "package", e.Package, "version", e.Version)
			s.writeMirrorError(w, r, errIntegrityError())
			return
		}
		s.writeMirrorError(w, r, errIntegrityError())
		return
	}
	etag := e.ETag
	if etag == "" {
		etag = `"` + e.SHA256 + `"`
	}
	s.serveBytes(w, r, e.Kind, e.ContentType, etag, body, e.Header, stale)
}

// serveBytes 写出一份已验证的缓存表示，处理 If-None-Match/HEAD/缓存头/stale 头。
func (s *Server) serveBytes(w http.ResponseWriter, r *http.Request, kind, contentType, etag string, body []byte, extraHeaders map[string]string, stale bool) {
	for k, v := range extraHeaders {
		w.Header().Set(k, v)
	}
	if stale {
		w.Header().Set("X-Yaji-Stale", "1")
		w.Header().Set("Warning", `110 - "Response is Stale"`)
	}
	httpx.SetCache(w, s.cacheControlFor(kind, stale), "")
	if etag != "" {
		w.Header().Set("ETag", etag)
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	if etag != "" && matchesETag(r.Header.Get("If-None-Match"), etag) {
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	writeBody(w, r, http.StatusOK, contentType, body)
}

// cacheControlFor 返回镜像自身的 TTL（禁止 immutable；stale 表示 max-age=0 重验）。
func (s *Server) cacheControlFor(kind string, stale bool) string {
	if stale {
		return string(policy.CachePublicStale)
	}
	switch kind {
	case KindPackument, KindCatalog:
		return string(policy.CachePublic30s)
	default:
		return string(policy.CachePublicPackageDist)
	}
}

// writeBody 写状态码/Content-Length/正文；HEAD 只写头。
func writeBody(w http.ResponseWriter, r *http.Request, status int, contentType string, body []byte) {
	if contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	if status != http.StatusNotModified {
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	}
	w.WriteHeader(status)
	if r.Method == http.MethodHead || status == http.StatusNotModified {
		return
	}
	_, _ = w.Write(body)
}

// matchesETag 支持逗号分隔、弱校验前缀与 "*"（与源站语义一致）。
func matchesETag(header, etag string) bool {
	header = strings.TrimSpace(header)
	if header == "" || etag == "" {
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

// ---------- 参数校验 ----------

var (
	ownerRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	slugRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	versionRe = regexp.MustCompile(`^[A-Za-z0-9@][A-Za-z0-9._+@-]{0,127}$`)
)

func validOwner(v string) bool { return ownerRe.MatchString(strings.TrimSpace(v)) }
func validSlug(v string) bool  { return slugRe.MatchString(strings.TrimSpace(v)) }

// validVersionSelector 接受 SemVer（含 build metadata）与 latest/next 标签。
func validVersionSelector(v string) bool { return versionRe.MatchString(strings.TrimSpace(v)) }

// validatePackagePath 校验 owner/slug 并返回裁剪后的值。
func validatePackagePath(owner, slug string) (string, string, bool) {
	owner = strings.TrimSpace(owner)
	slug = strings.TrimSpace(slug)
	if !validOwner(owner) || !validSlug(slug) {
		return "", "", false
	}
	return owner, slug, true
}

// validateFilePath 校验版本内文件路径：禁止空段、.、..、反斜杠与控制字符。
func validateFilePath(p string) (string, bool) {
	p = strings.TrimPrefix(strings.TrimSpace(p), "/")
	if p == "" || len(p) > 1024 {
		return "", false
	}
	segs := strings.Split(p, "/")
	if len(segs) > 32 {
		return "", false
	}
	for _, seg := range segs {
		if seg == "" || seg == "." || seg == ".." || len(seg) > 255 {
			return "", false
		}
		if strings.ContainsAny(seg, "\\\x00") {
			return "", false
		}
	}
	return p, true
}

// bearerToken 提取 Authorization: Bearer <token>。
func bearerToken(header string) string {
	header = strings.TrimSpace(header)
	const prefix = "Bearer "
	if len(header) <= len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return ""
	}
	return strings.TrimSpace(header[len(prefix):])
}

// marshalJSON 供少量内部状态序列化使用。
func marshalJSON(v any) ([]byte, error) { return json.Marshal(v) }

// escapePathSegments 对每个路径段单独转义（保留 "/" 结构）。
func escapePathSegments(parts ...string) string {
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = url.PathEscape(p)
	}
	return strings.Join(out, "/")
}

// syncContextError 判断 ctx 是否已取消（避免把客户端断开记为 origin 故障）。
func syncContextError(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
		return nil
	}
}
