package mirror

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"yaji/internal/semver"
)

// originStatusResult 表示 origin 明确返回 404/410：镜像必须先停止分发并清理缓存，
// 再把 origin 状态（与其错误码）回传给客户端。
type originStatusResult struct {
	resp *originResponse
}

// errPurgeRace 表示回源期间发生了 purge；旧代次响应必须丢弃并重试。
var errPurgeRace = errors.New("mirror purge raced cache fill")

func (e *originStatusResult) Error() string {
	return fmt.Sprintf("origin status %d", e.resp.Status)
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
// 404/410 会清理该包全部缓存并返回 originStatusResult；网络/5xx 返回 ErrOriginUnavailable。
func (s *Server) refreshPackument(ctx context.Context, owner, slug string) (*packumentResult, error) {
	key := packumentKey(owner, slug)
	pkg := packageKey(owner, slug)
	for attempt := 0; attempt < 2; attempt++ {
		epoch := s.beginFetch(pkg)
		cached, hasCached := s.cache.Get(key)
		inm := ""
		if hasCached {
			inm = cached.ETag
		}
		resp, err := s.origin.get(ctx, originPackumentPath(owner, slug), nil, inm)
		if err != nil {
			return nil, err
		}
		if resp.Status == 304 {
			if hasCached {
				// 304 + purge 竞态：不能把旧表示重新 Touch 成新代次。
				if s.purgeEpochFor(pkg) != epoch {
					continue
				}
				if err := s.withPurgeEpoch(pkg, epoch, func() error {
					return s.cache.Touch(key, s.now())
				}); err != nil {
					if errors.Is(err, errPurgeRace) {
						continue
					}
					return nil, err
				}
				doc, derr := s.packumentDocFromEntry(cached)
				if derr != nil {
					return nil, derr
				}
				return &packumentResult{entry: cached, doc: doc}, nil
			}
			// 没有本地表示却收到 304（异常 origin）：退回无条件请求，再按状态处理。
			resp, err = s.origin.get(ctx, originPackumentPath(owner, slug), nil, "")
			if err != nil {
				return nil, err
			}
			if resp.Status == 304 {
				return nil, fmt.Errorf("%w: 无条件请求仍返回 304", errUpstreamPayload)
			}
		}
		switch resp.Status {
		case 200:
			pr, serr := s.storePackument(key, pkg, epoch, resp)
			if errors.Is(serr, errPurgeRace) {
				continue
			}
			return pr, serr
		case 404, 410:
			s.purgePackageQuiet(pkg)
			return nil, &originStatusResult{resp: resp}
		default:
			return nil, errOriginUnavailable()
		}
	}
	return nil, errPurgeRace
}

func (s *Server) storePackument(key, pkg string, epoch uint64, resp *originResponse) (*packumentResult, error) {
	doc, err := parsePackument(resp.Body)
	if err != nil {
		return nil, err
	}
	entry := Entry{
		Key:         key,
		Kind:        KindPackument,
		Package:     pkg,
		ContentType: contentTypeOr(resp, "application/json; charset=utf-8"),
		ETag:        resp.ETag,
		Header:      resp.Header,
	}
	if err := s.withPurgeEpoch(pkg, epoch, func() error {
		return s.cache.Put(entry, resp.Body)
	}); err != nil {
		return nil, err
	}
	stored, _ := s.cache.Get(key)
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
func (s *Server) refreshManifest(ctx context.Context, owner, slug, canonical string, expectedDist *distView) (Entry, error) {
	pkg := packageKey(owner, slug)
	epoch := s.beginFetch(pkg)
	key := manifestKey(pkg, canonical)
	cached, hasCached := s.cache.Get(key)
	inm := ""
	if hasCached {
		inm = cached.ETag
	}
	resp, err := s.origin.get(ctx, originManifestPath(owner, slug, canonical), nil, inm)
	if err != nil {
		return Entry{}, err
	}
	if resp.Status == 304 {
		if !hasCached {
			resp, err = s.origin.get(ctx, originManifestPath(owner, slug, canonical), nil, "")
			if err != nil {
				return Entry{}, err
			}
			if resp.Status == 200 {
				return s.storeManifest(key, pkg, epoch, canonical, expectedDist, resp)
			}
		} else {
			if err := s.withPurgeEpoch(pkg, epoch, func() error { return s.cache.Touch(key, s.now()) }); err != nil {
				if errors.Is(err, errPurgeRace) {
					return Entry{}, err
				}
				s.logger.Warn("更新 manifest 校验时间失败", "package", pkg, "version", canonical, "error", err)
			}
			e, _ := s.cache.Get(key)
			return e, nil
		}
	}
	switch resp.Status {
	case 200:
		return s.storeManifest(key, pkg, epoch, canonical, expectedDist, resp)
	case 404, 410:
		s.purgeVersionQuiet(pkg, canonical)
		return Entry{}, &originStatusResult{resp: resp}
	default:
		return Entry{}, errOriginUnavailable()
	}
}

func (s *Server) storeManifest(key, pkg string, epoch uint64, canonical string, expectedDist *distView, resp *originResponse) (Entry, error) {
	info, err := parseManifest(resp.Body)
	if err != nil {
		return Entry{}, err
	}
	if !sameVersion(info.Version, canonical) {
		return Entry{}, fmt.Errorf("%w: manifest 版本 %q 与请求版本 %q 不一致", errUpstreamPayload, info.Version, canonical)
	}
	if expectedDist != nil && expectedDist.SHA256 != "" && info.DistSHA256 != "" && info.DistSHA256 != expectedDist.SHA256 {
		s.purgeVersionQuiet(pkg, canonical)
		return Entry{}, errIntegrityError()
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
	if err := s.withPurgeEpoch(pkg, epoch, func() error { return s.cache.Put(entry, resp.Body) }); err != nil {
		return Entry{}, err
	}
	stored, _ := s.cache.Get(key)
	return stored, nil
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

	epoch := s.beginFetch(pkg)
	cached, hasCached := s.cache.Get(key)
	inm := ""
	if hasCached && cached.SHA256 == expected.SHA256 {
		inm = cached.ETag
	}
	resp, err := s.origin.get(ctx, originPath, nil, inm)
	if err != nil {
		return Entry{}, err
	}
	if resp.Status == 304 {
		if hasCached && cached.SHA256 == expected.SHA256 {
			if err := s.withPurgeEpoch(pkg, epoch, func() error { return s.cache.Touch(key, s.now()) }); err != nil {
				if errors.Is(err, errPurgeRace) {
					return Entry{}, err
				}
				s.logger.Warn("更新字节缓存校验时间失败", "package", pkg, "version", canonical, "error", err)
			}
			e, _ := s.cache.Get(key)
			return e, nil
		}
		resp, err = s.origin.get(ctx, originPath, nil, "")
		if err != nil {
			return Entry{}, err
		}
	}
	switch resp.Status {
	case 200:
		return s.storeVersionBlob(key, kind, pkg, epoch, canonical, filePath, expected, resp)
	case 404, 410:
		s.purgeVersionQuiet(pkg, canonical)
		return Entry{}, &originStatusResult{resp: resp}
	default:
		return Entry{}, errOriginUnavailable()
	}
}

func (s *Server) storeVersionBlob(key, kind, pkg string, epoch uint64, canonical, filePath string, expected manifestFile, resp *originResponse) (Entry, error) {
	actual := sha256Hex(resp.Body)
	if expected.SHA256 != "" && actual != expected.SHA256 {
		_, _ = s.cache.Delete(key)
		return Entry{}, errIntegrityError()
	}
	if expected.Size > 0 && int64(len(resp.Body)) != expected.Size {
		_, _ = s.cache.Delete(key)
		return Entry{}, errIntegrityError()
	}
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
	if err := s.withPurgeEpoch(pkg, epoch, func() error { return s.cache.Put(entry, resp.Body) }); err != nil {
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
	if resp.Status == 304 {
		if !hasCached {
			resp, err = s.origin.get(ctx, originPath, query, "")
			if err != nil {
				return Entry{}, err
			}
			if resp.Status == 304 {
				return Entry{}, fmt.Errorf("%w: 无条件请求仍返回 304", errUpstreamPayload)
			}
		} else {
			if err := s.cache.Touch(key, s.now()); err != nil {
				s.logger.Warn("更新元数据缓存校验时间失败", "kind", kind, "error", err)
			}
			e, _ := s.cache.Get(key)
			return e, nil
		}
	}
	switch resp.Status {
	case 200:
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
	case 404, 410:
		_, _ = s.cache.Delete(key)
		return Entry{}, &originStatusResult{resp: resp}
	default:
		return Entry{}, errOriginUnavailable()
	}
}

// ---------- 缓存清理 ----------

func (s *Server) purgePackageQuiet(pkg string) {
	s.beginPurge(pkg)
	n, err := s.cache.PurgePackage(pkg)
	s.endPurge(pkg)
	if err != nil {
		s.logger.Error("清理包缓存失败", "package", pkg, "error", err)
		return
	}
	if n > 0 {
		s.logger.Info("origin 已不可分发，镜像停止分发并清理缓存", "package", pkg, "entries", n)
	}
}

func (s *Server) purgeVersionQuiet(pkg, version string) {
	s.beginPurge(pkg)
	n, err := s.cache.PurgeVersion(pkg, version)
	s.endPurge(pkg)
	if err != nil {
		s.logger.Error("清理版本缓存失败", "package", pkg, "version", version, "error", err)
		return
	}
	if n > 0 {
		s.logger.Info("origin 版本已不可分发，镜像清理版本作用域缓存", "package", pkg, "version", version, "entries", n)
	}
}

// purgeVersionsNotIn 删除 origin 已不再公开的版本（撤回/下架/删除）。
func (s *Server) purgeVersionsNotIn(pkg string, keep map[string]struct{}) {
	var staleKeys []string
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
			staleKeys = append(staleKeys, e.Key)
		}
	}
	if len(staleKeys) == 0 {
		return
	}
	s.beginPurge(pkg)
	defer s.endPurge(pkg)
	if n, err := s.cache.Delete(staleKeys...); err != nil {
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
	if errors.Is(err, ErrOriginUnavailable) || errors.Is(err, errUpstreamPayload) {
		s.logger.Warn("镜像回源不可用或数据不合约", "scope", scope, "error", err)
		return
	}
	s.logger.Error("镜像回源失败", "scope", scope, "error", err)
}
