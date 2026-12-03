package mirror

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"yaji/internal/semver"
)

// originStatusResult 表示一次未被持久化为拒答的 origin 404/410（例如单文件缺失、
// 或版本在 packument 解析后消失）：停止这次请求的分发并清理对应条目，
// 但不推断整个作品/版本被撤销。
type originStatusResult struct {
	resp *originResponse
}

// errPurgeRace 表示回源期间发生了 purge；旧代次响应必须丢弃并重试。
var errPurgeRace = errors.New("mirror purge raced cache fill")

func (e *originStatusResult) Error() string {
	return fmt.Sprintf("origin status %d", e.resp.Status)
}

// 单次回源提交的最大重试次数（purge 或更晚判定抢先时重取）。
const fetchAttempts = 3

func retryableFetchError(err error) bool {
	return errors.Is(err, errPurgeRace) || errors.Is(err, errStaleFetch)
}

// packumentResult 是 packument 的“表示 + 解析结果”。
type packumentResult struct {
	entry Entry
	doc   *packumentDoc
	stale bool
}

// ---------- 回源路径 ----------

func originPackumentPath(owner, slug string) string {
	return "/api/registry/packages/" + escapePathSegments(owner, slug)
}

func originManifestPath(owner, slug, selector string) string {
	return originPackumentPath(owner, slug) + "/" + escapePathSegments(selector)
}

func originDistPath(owner, slug, version string) string {
	return originPackumentPath(owner, slug) + "/" + escapePathSegments(version) + "/dist"
}

func originFilePath(owner, slug, version, filePath string) string {
	segs := strings.Split(filePath, "/")
	return originPackumentPath(owner, slug) + "/" + escapePathSegments(version) + "/files/" + escapePathSegments(segs...)
}

// ---------- packument ----------

// refreshPackument 用条件请求回源重验 packument（304 时只更新校验时间）。
//
// 404/410 是作品级明确拒绝：先记录并持久化拒绝（即使落盘失败也在内存生效），
// 再清理该包全部缓存并回传 origin 状态；网络等不可用返回分类错误，绝不当作拒绝。
func (s *Server) refreshPackument(ctx context.Context, owner, slug string) (*packumentResult, error) {
	key := packumentKey(owner, slug)
	pkg := packageKey(owner, slug)
	path := originPackumentPath(owner, slug)
	for attempt := 0; attempt < fetchAttempts; attempt++ {
		epoch := s.beginFetch(pkg)
		cached, hasCached := s.cache.Get(key)
		inm := ""
		if hasCached {
			inm = cached.ETag
		}
		resp, err := s.origin.get(ctx, path, nil, inm)
		if err != nil {
			return nil, err
		}
		if resp.Status == http.StatusNotModified {
			if hasCached {
				newEpoch, aerr := s.allowPackument(epoch, pkg)
				if errors.Is(aerr, errStaleFetch) {
					continue
				}
				if aerr != nil {
					return nil, aerr
				}
				if err := s.withFetchEpoch(pkg, newEpoch, func() error {
					return s.cache.Validate(key, s.now())
				}); err != nil {
					if retryableFetchError(err) {
						continue
					}
					return nil, err
				}
				current, ok := s.cache.Get(key)
				if !ok {
					continue
				}
				doc, derr := s.packumentDocFromEntry(current)
				if derr != nil {
					return nil, derr
				}
				return &packumentResult{entry: current, doc: doc}, nil
			}
			// 没有本地表示却收到 304（异常 origin）：退回无条件请求，再按状态处理。
			resp, err = s.origin.get(ctx, path, nil, "")
			if err != nil {
				return nil, err
			}
			if resp.Status == http.StatusNotModified {
				return nil, fmt.Errorf("%w: 无条件请求仍返回 304", errUpstreamPayload)
			}
		}
		switch resp.Status {
		case http.StatusOK:
			doc, perr := parsePackument(resp.Body)
			if perr != nil {
				return nil, perr
			}
			newEpoch, aerr := s.allowPackument(epoch, pkg)
			if errors.Is(aerr, errStaleFetch) {
				continue
			}
			if aerr != nil {
				return nil, aerr
			}
			pr, serr := s.storePackument(key, pkg, newEpoch, doc, resp)
			if retryableFetchError(serr) {
				continue
			}
			return pr, serr
		case http.StatusNotFound, http.StatusGone:
			rec := s.recordRefusal(&epoch, refusalScopeWork, pkg, "", resp)
			s.purgePackageQuiet(pkg)
			return nil, newRefusalError(rec)
		case http.StatusForbidden:
			// packument 不属于字节分发；出现 403 说明 origin 行为不符合契约。
			return nil, errOriginDegraded
		default:
			return nil, errOriginDegraded
		}
	}
	return nil, errStaleFetch
}

func (s *Server) storePackument(key, pkg string, epoch fetchEpoch, doc *packumentDoc, resp *originResponse) (*packumentResult, error) {
	entry := Entry{
		Key:         key,
		Kind:        KindPackument,
		Package:     pkg,
		ContentType: contentTypeOr(resp, "application/json; charset=utf-8"),
		ETag:        resp.ETag,
		Header:      resp.Header,
	}
	if err := s.withFetchEpoch(pkg, epoch, func() error {
		return s.cache.Put(entry, resp.Body)
	}); err != nil {
		return nil, err
	}
	stored, _ := s.cache.Get(key)
	// 撤回/下架版本：清掉版本缓存与判定进度；重新出现时必须重新确认。
	s.forgetVersionsNotIn(pkg, doc.versionSet())
	s.purgeVersionsNotIn(pkg, doc.versionSet())
	return &packumentResult{entry: stored, doc: doc}, nil
}

// packumentDocFromEntry 读取并解析已缓存 packument；body 校验失败按缓存损坏处理。
func (s *Server) packumentDocFromEntry(e Entry) (*packumentDoc, error) {
	body, err := s.cache.ReadBody(e)
	if err != nil {
		return nil, err
	}
	doc, err := parsePackument(body)
	if err != nil {
		_, _ = s.cache.Delete(e.Key)
		return nil, fmt.Errorf("%w: %v", ErrIntegrity, err)
	}
	return doc, nil
}

// ---------- manifest ----------

// refreshManifest 回源重验某个精确版本的 manifest，并交叉校验 packument 的 dist 摘要。
//
// 404/410 是该版本的明确拒绝（只停止该版本字节，不影响 packument 与其他版本）；
// 403 download_disabled 是作品级字节拒绝（停止该作品所有版本字节，保留 packument）。
func (s *Server) refreshManifest(ctx context.Context, owner, slug, canonical string, expectedDist *distView) (Entry, error) {
	pkg := packageKey(owner, slug)
	key := manifestKey(pkg, canonical)
	path := originManifestPath(owner, slug, canonical)
	for attempt := 0; attempt < fetchAttempts; attempt++ {
		epoch := s.beginFetch(pkg)
		cached, hasCached := s.cache.Get(key)
		manifestUsable := hasCached && cached.Manifest != nil && sameVersion(cached.Manifest.Version, canonical)
		inm := ""
		if manifestUsable {
			inm = cached.ETag
		}
		resp, err := s.origin.get(ctx, path, nil, inm)
		if err != nil {
			return Entry{}, err
		}
		if resp.Status == http.StatusNotModified {
			if manifestUsable {
				newEpoch, aerr := s.allowVersion(epoch, pkg, canonical)
				if errors.Is(aerr, errStaleFetch) {
					continue
				}
				if aerr != nil {
					return Entry{}, aerr
				}
				if err := s.withFetchEpoch(pkg, newEpoch, func() error {
					return s.cache.Validate(key, s.now())
				}); err != nil {
					if retryableFetchError(err) {
						continue
					}
					return Entry{}, err
				}
				e, ok := s.cache.Get(key)
				if !ok {
					continue
				}
				return e, nil
			}
			resp, err = s.origin.get(ctx, path, nil, "")
			if err != nil {
				return Entry{}, err
			}
			if resp.Status == http.StatusNotModified {
				return Entry{}, fmt.Errorf("%w: 无条件请求仍返回 304", errUpstreamPayload)
			}
		}
		switch resp.Status {
		case http.StatusOK:
			info, perr := parseManifest(resp.Body)
			if perr != nil {
				return Entry{}, perr
			}
			if !sameVersion(info.Version, canonical) {
				return Entry{}, fmt.Errorf("%w: manifest 版本 %q 与请求版本 %q 不一致", errUpstreamPayload, info.Version, canonical)
			}
			if expectedDist != nil && expectedDist.SHA256 != "" && info.DistSHA256 != "" && info.DistSHA256 != expectedDist.SHA256 {
				s.purgeVersionQuiet(pkg, canonical)
				return Entry{}, errIntegrityError()
			}
			newEpoch, aerr := s.allowVersion(epoch, pkg, canonical)
			if errors.Is(aerr, errStaleFetch) {
				continue
			}
			if aerr != nil {
				return Entry{}, aerr
			}
			entry := Entry{
				Key:         key,
				Kind:        KindManifest,
				Package:     pkg,
				Version:     canonical,
				ContentType: contentTypeOr(resp, "application/json; charset=utf-8"),
				ETag:        resp.ETag,
				Header:      resp.Header,
				Manifest:    info,
			}
			if err := s.withFetchEpoch(pkg, newEpoch, func() error {
				return s.cache.Put(entry, resp.Body)
			}); err != nil {
				if retryableFetchError(err) {
					continue
				}
				return Entry{}, err
			}
			stored, _ := s.cache.Get(key)
			return stored, nil
		case http.StatusNotFound, http.StatusGone:
			rec := s.recordRefusal(&epoch, refusalScopeVersion, pkg, canonical, resp)
			s.purgeVersionQuiet(pkg, canonical)
			return Entry{}, newRefusalError(rec)
		case http.StatusForbidden:
			if resp.authorizationRefused() {
				rec := s.recordRefusal(&epoch, refusalScopeBytes, pkg, "", resp)
				s.purgePackageBytesQuiet(pkg)
				return Entry{}, newRefusalError(rec)
			}
			return Entry{}, errOriginDegraded
		default:
			return Entry{}, errOriginDegraded
		}
	}
	return Entry{}, errStaleFetch
}

// sameVersion 比较两个版本标识（优先按 SemVer 规范化比较）。
func sameVersion(a, b string) bool {
	if a == b {
		return true
	}
	ca, okA := semver.CanonicalExact(a)
	cb, okB := semver.CanonicalExact(b)
	return okA && okB && ca == cb
}

// ---------- dist / files（版本作用域字节） ----------

// refreshVersionBlob 回源获取并校验 dist 或文件字节，校验失败绝不写入缓存。
//
// 单文件/单对象 404 不等于整版撤销：只清理该条目并回传 404，不记录版本拒绝；
// 403 download_disabled 才是作品级字节拒绝。
func (s *Server) refreshVersionBlob(ctx context.Context, kind, owner, slug, canonical, filePath string, expected manifestFile) (Entry, error) {
	pkg := packageKey(owner, slug)
	var key, originPath string
	switch kind {
	case KindDist:
		key = distKey(pkg, canonical)
		originPath = originDistPath(owner, slug, canonical)
	case KindFile:
		key = fileKey(pkg, canonical, filePath)
		originPath = originFilePath(owner, slug, canonical, filePath)
	default:
		return Entry{}, fmt.Errorf("未知字节类型 %q", kind)
	}

	for attempt := 0; attempt < fetchAttempts; attempt++ {
		epoch := s.beginFetch(pkg)
		cached, hasCached := s.cache.Get(key)
		inm := ""
		if hasCached && expected.SHA256 != "" && cached.SHA256 == expected.SHA256 {
			inm = cached.ETag
		}
		resp, err := s.origin.get(ctx, originPath, nil, inm)
		if err != nil {
			return Entry{}, err
		}
		if resp.Status == http.StatusNotModified {
			if hasCached && expected.SHA256 != "" && cached.SHA256 == expected.SHA256 {
				newEpoch, aerr := s.allowVersion(epoch, pkg, canonical)
				if errors.Is(aerr, errStaleFetch) {
					continue
				}
				if aerr != nil {
					return Entry{}, aerr
				}
				if err := s.withFetchEpoch(pkg, newEpoch, func() error {
					return s.cache.Validate(key, s.now())
				}); err != nil {
					if retryableFetchError(err) {
						continue
					}
					return Entry{}, err
				}
				e, ok := s.cache.Get(key)
				if !ok {
					continue
				}
				return e, nil
			}
			resp, err = s.origin.get(ctx, originPath, nil, "")
			if err != nil {
				return Entry{}, err
			}
			if resp.Status == http.StatusNotModified {
				return Entry{}, fmt.Errorf("%w: 无条件请求仍返回 304", errUpstreamPayload)
			}
		}
		switch resp.Status {
		case http.StatusOK:
			actual := sha256Hex(resp.Body)
			if expected.SHA256 != "" && actual != expected.SHA256 {
				_, _ = s.cache.Delete(key)
				return Entry{}, errIntegrityError()
			}
			if expected.Size > 0 && int64(len(resp.Body)) != expected.Size {
				_, _ = s.cache.Delete(key)
				return Entry{}, errIntegrityError()
			}
			newEpoch, aerr := s.allowVersion(epoch, pkg, canonical)
			if errors.Is(aerr, errStaleFetch) {
				continue
			}
			if aerr != nil {
				return Entry{}, aerr
			}
			return s.storeVersionBlob(key, kind, pkg, newEpoch, canonical, filePath, actual, resp)
		case http.StatusNotFound, http.StatusGone:
			// 单对象缺失：不回退旧字节，但不推断整版撤销。
			_, _ = s.cache.Delete(key)
			return Entry{}, &originStatusResult{resp: resp}
		case http.StatusForbidden:
			if resp.authorizationRefused() {
				rec := s.recordRefusal(&epoch, refusalScopeBytes, pkg, "", resp)
				s.purgePackageBytesQuiet(pkg)
				return Entry{}, newRefusalError(rec)
			}
			return Entry{}, errOriginDegraded
		default:
			return Entry{}, errOriginDegraded
		}
	}
	return Entry{}, errStaleFetch
}

func (s *Server) storeVersionBlob(key, kind, pkg string, epoch fetchEpoch, canonical, filePath, actual string, resp *originResponse) (Entry, error) {
	contentType := contentTypeOr(resp, "")
	if contentType == "" {
		if kind == KindDist {
			contentType = "application/gzip"
		} else {
			contentType = "application/octet-stream"
		}
	}
	entry := Entry{
		Key:         key,
		Kind:        kind,
		Package:     pkg,
		Version:     canonical,
		FilePath:    filePath,
		ContentType: contentType,
		ETag:        resp.ETag,
		Header:      resp.Header,
		SHA256:      actual,
	}
	if err := s.withFetchEpoch(pkg, epoch, func() error { return s.cache.Put(entry, resp.Body) }); err != nil {
		return Entry{}, err
	}
	stored, _ := s.cache.Get(key)
	return stored, nil
}

// ---------- well-known / catalog（无包作用域的公开元数据） ----------

// refreshRawEntry 回源重验一个无包作用域的公开资源（.well-known 或 catalog 查询页）。
func (s *Server) refreshRawEntry(ctx context.Context, key, kind, originPath string, query url.Values) (Entry, error) {
	cached, hasCached := s.cache.Get(key)
	inm := ""
	if hasCached {
		inm = cached.ETag
	}
	resp, err := s.origin.get(ctx, originPath, query, inm)
	if err != nil {
		return Entry{}, err
	}
	if resp.Status == http.StatusNotModified {
		if !hasCached {
			resp, err = s.origin.get(ctx, originPath, query, "")
			if err != nil {
				return Entry{}, err
			}
			if resp.Status == http.StatusNotModified {
				return Entry{}, fmt.Errorf("%w: 无条件请求仍返回 304", errUpstreamPayload)
			}
		} else {
			if err := s.cache.Validate(key, s.now()); err != nil {
				s.logger.Warn("更新元数据缓存校验时间失败", "kind", kind, "error", err)
			}
			e, _ := s.cache.Get(key)
			return e, nil
		}
	}
	switch resp.Status {
	case http.StatusOK:
		entry := Entry{
			Key:         key,
			Kind:        kind,
			ContentType: contentTypeOr(resp, "application/json; charset=utf-8"),
			ETag:        resp.ETag,
			Header:      resp.Header,
		}
		if err := s.cache.Put(entry, resp.Body); err != nil {
			return Entry{}, err
		}
		stored, _ := s.cache.Get(key)
		return stored, nil
	case http.StatusNotFound, http.StatusGone:
		_, _ = s.cache.Delete(key)
		return Entry{}, &originStatusResult{resp: resp}
	default:
		return Entry{}, errOriginDegraded
	}
}

// ---------- 缓存清理 ----------

// removeEntries 删除满足条件的缓存条目；测试可注入清理失败。
func (s *Server) removeEntries(match func(Entry) bool) (int, error) {
	remove := s.removeCacheEntries
	if remove == nil {
		remove = s.cache.DeleteMatching
	}
	return remove(match)
}

func (s *Server) purgePackageQuiet(pkg string) {
	s.beginPurge(pkg)
	n, err := s.removeEntries(func(e Entry) bool { return e.Package != "" && e.Package == pkg })
	s.endPurge(pkg)
	if err != nil {
		s.logger.Error("清理包缓存失败，拒绝保持生效", "package", pkg, "error", err)
		return
	}
	if n > 0 {
		s.logger.Info("origin 已不可分发，镜像停止分发并清理缓存", "package", pkg, "entries", n)
	}
}

// purgePackageBytesQuiet 删除作品全部版本字节（manifest/dist/files），保留 packument。
func (s *Server) purgePackageBytesQuiet(pkg string) {
	s.beginPurge(pkg)
	n, err := s.removeEntries(func(e Entry) bool {
		if e.Package != pkg {
			return false
		}
		switch e.Kind {
		case KindManifest, KindDist, KindFile:
			return true
		default:
			return false
		}
	})
	s.endPurge(pkg)
	if err != nil {
		s.logger.Error("清理作品字节缓存失败，分发拒绝保持生效", "package", pkg, "error", err)
		return
	}
	if n > 0 {
		s.logger.Info("origin 已关闭匿名分发，镜像停止该作品所有版本字节但保留 packument",
			"package", pkg, "entries", n)
	}
}

func (s *Server) purgeVersionQuiet(pkg, version string) {
	s.beginPurge(pkg)
	n, err := s.removeEntries(func(e Entry) bool {
		if e.Package != pkg || e.Version != version {
			return false
		}
		switch e.Kind {
		case KindManifest, KindDist, KindFile:
			return true
		default:
			return false
		}
	})
	s.endPurge(pkg)
	if err != nil {
		s.logger.Error("清理版本缓存失败，拒绝保持生效", "package", pkg, "version", version, "error", err)
		return
	}
	if n > 0 {
		s.logger.Info("origin 版本已不可分发，镜像清理版本作用域缓存", "package", pkg, "version", version, "entries", n)
	}
}

// purgeVersionsNotIn 删除 origin 已不再公开的版本（撤回/下架/删除）。
func (s *Server) purgeVersionsNotIn(pkg string, keep map[string]struct{}) {
	stale := map[string]struct{}{}
	for _, e := range s.cache.Entries() {
		if e.Package != pkg || e.Version == "" {
			continue
		}
		switch e.Kind {
		case KindManifest, KindDist, KindFile:
		default:
			continue
		}
		if _, ok := keep[e.Version]; !ok {
			stale[e.Key] = struct{}{}
		}
	}
	if len(stale) == 0 {
		return
	}
	s.beginPurge(pkg)
	defer s.endPurge(pkg)
	if n, err := s.removeEntries(func(e Entry) bool { _, ok := stale[e.Key]; return ok }); err != nil {
		s.logger.Error("清理过期版本缓存失败", "package", pkg, "error", err)
	} else if n > 0 {
		s.logger.Info("清理 origin 已不再公开的版本缓存", "package", pkg, "entries", n)
	}
}

// purgeSelectorVersion 在版本 allowlist 判定失败时清掉该版本可能的本地缓存。
func (s *Server) purgeSelectorVersion(pkg, selector string) {
	if canonical, ok := semver.CanonicalExact(selector); ok {
		s.purgeVersionQuiet(pkg, canonical)
		return
	}
	s.purgeVersionQuiet(pkg, selector)
}

// contentTypeOr 返回响应 Content-Type，缺省用 fallback。
func contentTypeOr(resp *originResponse, fallback string) string {
	if strings.TrimSpace(resp.ContentType) != "" {
		return resp.ContentType
	}
	return fallback
}

// logFetchError 记录非预期回源错误（不含访客身份与请求头）。
func (s *Server) logFetchError(scope string, err error) {
	if errors.Is(err, ErrOriginUnavailable) || errors.Is(err, errOriginDegraded) || errors.Is(err, errUpstreamPayload) {
		s.logger.Warn("镜像回源不可用或数据不合约", "scope", scope, "error", err)
		return
	}
	s.logger.Error("镜像回源失败", "scope", scope, "error", err)
}
