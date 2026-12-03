package mirror

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"yaji/internal/httpx"
)

// ---------- packument ----------

func (s *Server) handlePackument(w http.ResponseWriter, r *http.Request, owner, slug string) {
	if !validOwner(owner) || !validSlug(slug) {
		s.writeMirrorError(w, r, errNotFound())
		return
	}
	pr, err := s.ensurePackument(r.Context(), owner, slug)
	if err != nil {
		s.writeHandledError(w, r, err)
		return
	}
	s.serveEntry(w, r, pr.entry, pr.stale)
}

// ensurePackument 返回当前可用的 packument：proxy 检查 TTL 并按需回源，
// sync 只读本地缓存（离线镜像不因请求回源）并执行持久化拒绝判定。
func (s *Server) ensurePackument(ctx context.Context, owner, slug string) (*packumentResult, error) {
	pkg := packageKey(owner, slug)
	if s.cfg.Mode == ModeSync {
		ref, confirmed := s.packumentDecision(pkg)
		if ref != nil {
			return nil, newRefusalError(ref)
		}
		key := packumentKey(owner, slug)
		e, ok := s.cache.Get(key)
		if !ok {
			return nil, errNotFound()
		}
		if e.Quarantined || !confirmed {
			return nil, errUnconfirmed()
		}
		doc, err := s.packumentDocFromEntry(e)
		if err != nil {
			s.dropCorruptEntry(e, err)
			return nil, errIntegrityError()
		}
		return &packumentResult{entry: e, doc: doc, stale: s.syncDataStale()}, nil
	}
	return s.ensurePackumentProxy(ctx, owner, slug)
}

func (s *Server) ensurePackumentProxy(ctx context.Context, owner, slug string) (*packumentResult, error) {
	key := packumentKey(owner, slug)
	pkg := packageKey(owner, slug)
	cached, hasCached := s.cache.Get(key)
	now := s.now()
	ref, confirmed := s.packumentDecision(pkg)
	if ref == nil && confirmed && hasCached && !cached.Quarantined &&
		now.Sub(cached.ValidatedAt) <= s.cfg.PackumentTTL {
		doc, err := s.packumentDocFromEntry(cached)
		if err != nil {
			s.dropCorruptEntry(cached, err)
			return nil, errIntegrityError()
		}
		return &packumentResult{entry: cached, doc: doc}, nil
	}
	val, err := s.flights.do(ctx, "packument:"+key, func() (any, error) {
		// 双检：等待单飞期间其他请求可能已写入缓存，避免重复回源。
		if entry, ok := s.cache.Get(key); ok && !entry.Quarantined {
			if refNow, confirmedNow := s.packumentDecision(pkg); refNow == nil && confirmedNow &&
				s.now().Sub(entry.ValidatedAt) <= s.cfg.PackumentTTL {
				if doc, derr := s.packumentDocFromEntry(entry); derr == nil {
					return &packumentResult{entry: entry, doc: doc}, nil
				}
			}
		}
		pr, rerr := s.refreshPackument(ctx, owner, slug)
		if rerr == nil {
			return pr, nil
		}
		stale, ferr := s.stalePackumentFallback(pkg, cached, hasCached, rerr)
		if ferr != nil {
			return nil, ferr
		}
		return stale, nil
	})
	if err != nil {
		return nil, err
	}
	return val.(*packumentResult), nil
}

// stalePackumentFallback 只在“真正不可达 + 无已知拒绝 + 已权威确认”时回退 stale。
func (s *Server) stalePackumentFallback(pkg string, cached Entry, hasCached bool, rerr error) (*packumentResult, error) {
	if !errors.Is(rerr, ErrOriginUnavailable) {
		return nil, rerr
	}
	ref, confirmed := s.packumentDecision(pkg)
	if ref != nil {
		return nil, newRefusalError(ref)
	}
	current, ok := s.cache.Get(cached.Key)
	if !hasCached || !ok || !confirmed || current.Quarantined {
		return nil, errOriginUnavailable()
	}
	if s.now().Sub(current.ValidatedAt) > s.cfg.StaleMax {
		return nil, errOriginUnavailable()
	}
	doc, derr := s.packumentDocFromEntry(current)
	if derr != nil {
		s.dropCorruptEntry(current, derr)
		return nil, errIntegrityError()
	}
	return &packumentResult{entry: current, doc: doc, stale: true}, nil
}

// resolveRequestVersion 先校验 packument/版本 allowlist，再解析 exact SemVer。
func (s *Server) resolveRequestVersion(ctx context.Context, owner, slug, selector string) (*packumentResult, string, *distView, error) {
	pr, err := s.ensurePackument(ctx, owner, slug)
	if err != nil {
		return nil, "", nil, err
	}
	canonical, dist, ok := pr.doc.resolve(selector)
	if !ok {
		// 版本不在公开 allowlist：停止分发并清掉本地可能的版本缓存。
		s.purgeSelectorVersion(packageKey(owner, slug), selector)
		return nil, "", nil, errNotFound()
	}
	return pr, canonical, dist, nil
}

// ---------- 版本分发门禁 ----------

// errUnconfirmed 表示缓存表示存在，但最近一次权威允许不能覆盖当前的拒绝代次
// （拒绝落盘失败/重启后/清理失败等），必须先重新确认才可服务。
func errUnconfirmed() *mirrorError {
	return &mirrorError{status: http.StatusBadGateway, code: "origin_unavailable", message: "镜像尚未完成权威复核，请稍后重试"}
}

// syncVersionGate 在 sync 只读路径执行持久化判定：拒绝原样回传，未确认不得服务。
func (s *Server) syncVersionGate(w http.ResponseWriter, r *http.Request, pkg, version string) bool {
	ref, servable := s.versionDecisionFor(pkg, version)
	if ref != nil {
		s.writeRefusal(w, r, ref)
		return false
	}
	if !servable {
		s.writeMirrorError(w, r, errUnconfirmed())
		return false
	}
	return true
}

// ---------- manifest ----------

func (s *Server) handleManifest(w http.ResponseWriter, r *http.Request, owner, slug, selector string) {
	if !validOwner(owner) || !validSlug(slug) || !validVersionSelector(selector) {
		s.writeMirrorError(w, r, errNotFound())
		return
	}
	pr, canonical, dist, err := s.resolveRequestVersion(r.Context(), owner, slug, selector)
	if err != nil {
		s.writeHandledError(w, r, err)
		return
	}
	pkg := packageKey(owner, slug)
	if s.cfg.Mode == ModeSync {
		if !s.syncVersionGate(w, r, pkg, canonical) {
			return
		}
		e, ok := s.cache.Get(manifestKey(pkg, canonical))
		if !ok {
			s.writeMirrorError(w, r, errNotFound())
			return
		}
		if e.Quarantined {
			s.writeMirrorError(w, r, errUnconfirmed())
			return
		}
		s.serveEntry(w, r, e, s.syncDataStale())
		return
	}
	e, stale, err := s.ensureManifestProxy(r.Context(), owner, slug, pr, canonical, dist)
	if err != nil {
		s.writeHandledError(w, r, err)
		return
	}
	s.serveEntry(w, r, e, stale)
}

// manifestOutcome 携带单飞结果与 stale 标记。
type manifestOutcome struct {
	entry Entry
	stale bool
}

func (s *Server) ensureManifestProxy(ctx context.Context, owner, slug string, pr *packumentResult, canonical string, dist *distView) (Entry, bool, error) {
	pkg := packageKey(owner, slug)
	key := manifestKey(pkg, canonical)
	cached, hasCached := s.cache.Get(key)
	ref, servable := s.versionDecisionFor(pkg, canonical)
	if ref == nil && servable && hasCached && !cached.Quarantined &&
		s.now().Sub(cached.ValidatedAt) <= s.cfg.ManifestTTL {
		if err := s.checkManifestConsistency(pkg, canonical, cached, dist); err != nil {
			return Entry{}, false, err
		}
		return cached, pr.stale, nil
	}
	val, err := s.flights.do(ctx, "manifest:"+key, func() (any, error) {
		// 双检：等待单飞期间其他请求可能已写入缓存，避免重复回源。
		if entry, ok := s.cache.Get(key); ok && !entry.Quarantined {
			if refNow, servableNow := s.versionDecisionFor(pkg, canonical); refNow == nil && servableNow &&
				s.now().Sub(entry.ValidatedAt) <= s.cfg.ManifestTTL {
				if cerr := s.checkManifestConsistency(pkg, canonical, entry, dist); cerr == nil {
					return manifestOutcome{entry: entry, stale: pr.stale}, nil
				}
			}
		}
		e, rerr := s.refreshManifest(ctx, owner, slug, canonical, dist)
		if rerr == nil {
			return manifestOutcome{entry: e, stale: pr.stale}, nil
		}
		if !errors.Is(rerr, ErrOriginUnavailable) {
			return nil, rerr
		}
		refNow, servableNow := s.versionDecisionFor(pkg, canonical)
		if refNow != nil {
			return nil, newRefusalError(refNow)
		}
		current, ok := s.cache.Get(key)
		if !hasCached || !ok || !servableNow || current.Quarantined ||
			s.now().Sub(current.ValidatedAt) > s.cfg.StaleMax {
			return nil, errOriginUnavailable()
		}
		if err := s.checkManifestConsistency(pkg, canonical, current, dist); err != nil {
			return nil, err
		}
		return manifestOutcome{entry: current, stale: true}, nil
	})
	if err != nil {
		return Entry{}, false, err
	}
	out := val.(manifestOutcome)
	return out.entry, out.stale, nil
}

// checkManifestConsistency 交叉校验 manifest 的 dist 摘要与 packument 版本摘要。
func (s *Server) checkManifestConsistency(pkg, canonical string, e Entry, dist *distView) error {
	if e.Manifest == nil {
		_, _ = s.cache.Delete(e.Key)
		return errIntegrityError()
	}
	if !sameVersion(e.Manifest.Version, canonical) {
		s.purgeVersionQuiet(pkg, canonical)
		return errIntegrityError()
	}
	if dist != nil && dist.SHA256 != "" && e.Manifest.DistSHA256 != "" && dist.SHA256 != e.Manifest.DistSHA256 {
		s.purgeVersionQuiet(pkg, canonical)
		return errIntegrityError()
	}
	return nil
}

// ---------- dist ----------

func (s *Server) handleDist(w http.ResponseWriter, r *http.Request, owner, slug, selector string) {
	if !validOwner(owner) || !validSlug(slug) || !validVersionSelector(selector) {
		s.writeMirrorError(w, r, errNotFound())
		return
	}
	pr, canonical, dist, err := s.resolveRequestVersion(r.Context(), owner, slug, selector)
	if err != nil {
		s.writeHandledError(w, r, err)
		return
	}
	pkg := packageKey(owner, slug)
	if s.cfg.Mode == ModeSync {
		if !s.syncVersionGate(w, r, pkg, canonical) {
			return
		}
		e, ok := s.cache.Get(distKey(pkg, canonical))
		if !ok {
			s.writeMirrorError(w, r, errNotFound())
			return
		}
		if e.Quarantined {
			s.writeMirrorError(w, r, errUnconfirmed())
			return
		}
		s.serveEntry(w, r, e, s.syncDataStale())
		return
	}
	e, stale, err := s.ensureDistProxy(r.Context(), owner, slug, pr, canonical, dist)
	if err != nil {
		s.writeHandledError(w, r, err)
		return
	}
	s.serveEntry(w, r, e, stale)
}

func (s *Server) ensureDistProxy(ctx context.Context, owner, slug string, pr *packumentResult, canonical string, dist *distView) (Entry, bool, error) {
	pkg := packageKey(owner, slug)
	manifestEntry, manifestStale, err := s.ensureManifestProxy(ctx, owner, slug, pr, canonical, dist)
	if err != nil {
		return Entry{}, false, err
	}
	info := manifestEntry.Manifest
	if info == nil || info.DistSHA256 == "" {
		return Entry{}, false, errUnconfirmed()
	}
	if dist != nil && dist.SHA256 != "" && dist.SHA256 != info.DistSHA256 {
		s.purgeVersionQuiet(pkg, canonical)
		return Entry{}, false, errIntegrityError()
	}
	expected := manifestFile{Size: info.DistSize, SHA256: info.DistSHA256}
	return s.ensureVersionBlobProxy(ctx, KindDist, owner, slug, canonical, "", expected, manifestStale)
}

// ---------- files ----------

func (s *Server) handleFile(w http.ResponseWriter, r *http.Request, owner, slug, selector, filePath string) {
	if !validOwner(owner) || !validSlug(slug) || !validVersionSelector(selector) {
		s.writeMirrorError(w, r, errNotFound())
		return
	}
	cleanPath, ok := validateFilePath(filePath)
	if !ok {
		s.writeMirrorError(w, r, errNotFound())
		return
	}
	pr, canonical, dist, err := s.resolveRequestVersion(r.Context(), owner, slug, selector)
	if err != nil {
		s.writeHandledError(w, r, err)
		return
	}
	pkg := packageKey(owner, slug)
	if s.cfg.Mode == ModeSync {
		if !s.syncVersionGate(w, r, pkg, canonical) {
			return
		}
		e, ok := s.cache.Get(fileKey(pkg, canonical, cleanPath))
		if !ok {
			s.writeMirrorError(w, r, errNotFound())
			return
		}
		if e.Quarantined {
			s.writeMirrorError(w, r, errUnconfirmed())
			return
		}
		s.serveEntry(w, r, e, s.syncDataStale())
		return
	}
	e, stale, err := s.ensureFileProxy(r.Context(), owner, slug, pr, canonical, cleanPath, dist)
	if err != nil {
		s.writeHandledError(w, r, err)
		return
	}
	s.serveEntry(w, r, e, stale)
}

func (s *Server) ensureFileProxy(ctx context.Context, owner, slug string, pr *packumentResult, canonical, filePath string, dist *distView) (Entry, bool, error) {
	pkg := packageKey(owner, slug)
	manifestEntry, manifestStale, err := s.ensureManifestProxy(ctx, owner, slug, pr, canonical, dist)
	if err != nil {
		return Entry{}, false, err
	}
	info := manifestEntry.Manifest
	if info == nil {
		return Entry{}, false, errUnconfirmed()
	}
	expected, ok := info.Files[filePath]
	if !ok {
		// 清单没有该文件：清掉本地可能的旧缓存，绝不返回清单外内容（也不推断整版撤销）。
		_, _ = s.cache.Delete(fileKey(pkg, canonical, filePath))
		return Entry{}, false, errNotFound()
	}
	return s.ensureVersionBlobProxy(ctx, KindFile, owner, slug, canonical, filePath, expected, manifestStale)
}

// blobOutcome 携带单飞结果与 stale 标记。
type blobOutcome struct {
	entry Entry
	stale bool
}

// ensureVersionBlobProxy 处理版本作用域字节（dist/files）的缓存、重验与 stale 回退。
// 调用前 manifest 已权威确认该版本；命中拒绝时绝不回退旧字节。
func (s *Server) ensureVersionBlobProxy(ctx context.Context, kind, owner, slug, canonical, filePath string, expected manifestFile, staleSeed bool) (Entry, bool, error) {
	pkg := packageKey(owner, slug)
	var key string
	if kind == KindDist {
		key = distKey(pkg, canonical)
	} else {
		key = fileKey(pkg, canonical, filePath)
	}
	cached, hasCached := s.cache.Get(key)
	ref, servable := s.versionDecisionFor(pkg, canonical)
	if ref != nil {
		return Entry{}, false, newRefusalError(ref)
	}
	if !servable {
		return Entry{}, false, errUnconfirmed()
	}
	if hasCached && expected.SHA256 != "" && cached.SHA256 != expected.SHA256 {
		_, _ = s.cache.Delete(key)
		hasCached = false
	}
	if hasCached && !cached.Quarantined && s.now().Sub(cached.ValidatedAt) <= s.cfg.ttlFor(kind) {
		return cached, staleSeed, nil
	}
	val, err := s.flights.do(ctx, kind+":"+key, func() (any, error) {
		// 双检：等待单飞期间其他请求可能已写入缓存，避免重复回源。
		if entry, ok := s.cache.Get(key); ok && !entry.Quarantined &&
			(expected.SHA256 == "" || entry.SHA256 == expected.SHA256) {
			if refNow, servableNow := s.versionDecisionFor(pkg, canonical); refNow == nil && servableNow &&
				s.now().Sub(entry.ValidatedAt) <= s.cfg.ttlFor(kind) {
				return blobOutcome{entry: entry, stale: staleSeed}, nil
			}
		}
		e, rerr := s.refreshVersionBlob(ctx, kind, owner, slug, canonical, filePath, expected)
		if rerr == nil {
			return blobOutcome{entry: e, stale: staleSeed}, nil
		}
		if !errors.Is(rerr, ErrOriginUnavailable) {
			return nil, rerr
		}
		refNow, servableNow := s.versionDecisionFor(pkg, canonical)
		if refNow != nil {
			return nil, newRefusalError(refNow)
		}
		current, ok := s.cache.Get(key)
		if !hasCached || !ok || !servableNow || current.Quarantined ||
			s.now().Sub(current.ValidatedAt) > s.cfg.StaleMax {
			return nil, errOriginUnavailable()
		}
		return blobOutcome{entry: current, stale: true}, nil
	})
	if err != nil {
		return Entry{}, false, err
	}
	out := val.(blobOutcome)
	return out.entry, out.stale, nil
}

// ---------- well-known / catalog ----------

func (s *Server) handleWellKnown(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Mode == ModeSync {
		e, ok := s.cache.Get(wellKnownKey)
		if !ok {
			s.writeMirrorError(w, r, errNotFound())
			return
		}
		s.serveEntry(w, r, e, s.syncDataStale())
		return
	}
	e, stale, err := s.ensureRawProxy(r.Context(), wellKnownKey, KindWellKnown, "/api/registry/.well-known", nil)
	if err != nil {
		s.writeHandledError(w, r, err)
		return
	}
	s.serveEntry(w, r, e, stale)
}

func (s *Server) handleCatalog(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Mode == ModeSync {
		s.serveSyncCatalog(w, r)
		return
	}
	query, key, me := proxyCatalogQuery(r)
	if me != nil {
		s.writeMirrorError(w, r, me)
		return
	}
	e, stale, err := s.ensureRawProxy(r.Context(), key, KindCatalog, "/api/registry/catalog", query)
	if err != nil {
		s.writeHandledError(w, r, err)
		return
	}
	s.serveEntry(w, r, e, stale)
}

// proxyCatalogQuery 只接受契约声明的 cursor/since 参数，其余参数不转发不回源。
func proxyCatalogQuery(r *http.Request) (url.Values, string, *mirrorError) {
	q := url.Values{}
	if raw := strings.TrimSpace(r.URL.Query().Get("since")); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return nil, "", errInvalidRequest()
		}
		q.Set("since", t.UTC().Format(time.RFC3339Nano))
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("cursor")); raw != "" {
		if _, err := httpx.DecodeCursor(raw); err != nil {
			return nil, "", errInvalidRequest()
		}
		q.Set("cursor", raw)
	}
	return q, catalogQueryKey(q.Encode()), nil
}

// ensureRawProxy 处理无包作用域资源的 TTL 重验与 stale 回退。
func (s *Server) ensureRawProxy(ctx context.Context, key, kind, originPath string, query url.Values) (Entry, bool, error) {
	cached, hasCached := s.cache.Get(key)
	if hasCached && s.now().Sub(cached.ValidatedAt) <= s.cfg.ttlFor(kind) {
		return cached, false, nil
	}
	val, err := s.flights.do(ctx, kind+":"+key, func() (any, error) {
		e, rerr := s.refreshRawEntry(ctx, key, kind, originPath, query)
		if rerr == nil {
			return blobOutcome{entry: e}, nil
		}
		if errors.Is(rerr, ErrOriginUnavailable) && hasCached && s.now().Sub(cached.ValidatedAt) <= s.cfg.StaleMax {
			if current, ok := s.cache.Get(key); ok {
				return blobOutcome{entry: current, stale: true}, nil
			}
		}
		return nil, rerr
	})
	if err != nil {
		return Entry{}, false, err
	}
	out := val.(blobOutcome)
	return out.entry, out.stale, nil
}

// ---------- 错误映射 ----------

// dropCorruptEntry 删除校验失败的缓存条目并记日志（不含访客信息）。
func (s *Server) dropCorruptEntry(e Entry, cause error) {
	_, _ = s.cache.Delete(e.Key)
	s.logger.Warn("镜像缓存校验失败，已删除", "kind", e.Kind, "package", e.Package, "version", e.Version, "error", cause)
}

// writeHandledError 把内部错误映射为契约错误码/状态：
// 已记录的权威拒绝原样回传；单对象 404/410 回传 origin 状态；
// 不可用（含非 stale 类）统一 502 origin_unavailable。
func (s *Server) writeHandledError(w http.ResponseWriter, r *http.Request, err error) {
	if err == nil {
		return
	}
	var re *refusalError
	if errors.As(err, &re) {
		s.writeRefusal(w, r, &re.rec)
		return
	}
	var osr *originStatusResult
	if errors.As(err, &osr) {
		s.writeOriginStatus(w, r, osr.resp)
		return
	}
	var me *mirrorError
	if errors.As(err, &me) {
		s.writeMirrorError(w, r, me)
		return
	}
	switch {
	case errors.Is(err, ErrIntegrity):
		s.writeMirrorError(w, r, errIntegrityError())
	case errors.Is(err, ErrOriginUnavailable), errors.Is(err, errOriginDegraded), errors.Is(err, errUpstreamPayload),
		errors.Is(err, errStaleFetch), errors.Is(err, errPurgeRace):
		s.logFetchError("请求回源", err)
		s.writeMirrorError(w, r, errOriginUnavailable())
	default:
		if r.Context().Err() != nil {
			// 客户端已断开：不再写响应，也不把断开误记为 origin 故障。
			return
		}
		s.logFetchError("请求回源", err)
		s.writeMirrorError(w, r, errOriginUnavailable())
	}
}

// syncDataStale 在 sync 模式最近一轮同步失败时，给缓存表示加 stale 标记（不阻止离线读）。
func (s *Server) syncDataStale() bool {
	if s.cfg.Mode != ModeSync {
		return false
	}
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	return s.state.LastError != ""
}
