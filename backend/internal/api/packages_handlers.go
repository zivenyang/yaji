package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"yaji/internal/access"
	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/legaldoc"
	"yaji/internal/mcp"
	"yaji/internal/model"
	"yaji/internal/packageid"
	"yaji/internal/packages"
	"yaji/internal/policy"
	"yaji/internal/storage"
)

// 本文件实现 P1 包解析只读 API（P1-16/P1-32）。路由注册由 task-14 platform
// 在 server.routes() 完成，本文件只提供 handler：
//
//	GET /api/packages/{owner}/{slug}              handlePackageMetadata
//	GET /api/packages/{owner}/{slug}/{versionOrTag} handlePackageResolve
//	GET /api/packages/availability?slug=        handlePackageAvailability（登录）
//	GET /api/licenses                            handleListLicenses
//
// private → 404；taken_down → 410（YAJI_TAKEDOWN_PUBLIC_STATUS=404 时 404），
// 均复用 works_service 的 workstate 守卫，不泄露存在性。

// packageService 从 Store 构造包读取服务（测试可注入 packages.NewWithRepository）。
func (s *Server) packageService() *packages.Service { return packages.New(s.Store) }

// handlePackageMetadata 是 GET /api/packages/{owner}/{slug} 的入口。
func (s *Server) handlePackageMetadata(w http.ResponseWriter, r *http.Request) {
	s.writePackageMetadata(w, r, s.packageService())
}

// handlePackageResolve 是 GET /api/packages/{owner}/{slug}/{versionOrTag} 的入口。
func (s *Server) handlePackageResolve(w http.ResponseWriter, r *http.Request) {
	s.writePackageResolve(w, r, s.packageService())
}

// handlePackageDist 是 GET /api/packages/{owner}/{slug}/{version}/dist 的入口，
// 从内容寻址 blob 返回确定性 tarball（与 /api/registry 的 dist 同字节、同校验）。
func (s *Server) handlePackageDist(w http.ResponseWriter, r *http.Request) {
	s.writePackageDist(w, r, s.packageService())
}

// handlePackageAvailability 是 GET /api/packages/availability?slug= 的入口（登录）。
func (s *Server) handlePackageAvailability(w http.ResponseWriter, r *http.Request) {
	s.writePackageAvailability(w, r, s.packageService())
}

// writePackageMetadata 生成 packument。可见性/下架状态由 workstate 守卫决定。
func (s *Server) writePackageMetadata(w http.ResponseWriter, r *http.Request, svc *packages.Service) {
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	owner, slug, err := normalizePackagePath(r)
	if err != nil {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	pack, err := svc.PackageByName(r.Context(), owner, slug)
	if err != nil {
		var redirect *packages.Redirect
		if errors.As(err, &redirect) {
			s.redirectAfterReadableCheck(w, r, svc, redirect, "")
			return
		}
		s.writePackageLookupError(w, r, err)
		return
	}
	actor := s.actor(r)
	if !s.requireReadableWork(w, r, actor, pack.Work) {
		return
	}
	setMetadataCacheHeaders(w, pack.Work, actor)
	httpx.WriteJSON(w, http.StatusOK, s.packageMetadataResponse(pack))
}

// publicPackageResolution 是 HTTP/MCP 共用的公开包解析结果。
type publicPackageResolution struct {
	Pres          *packages.PackageResolution
	Version       *model.WorkVersion
	Selector      string
	ReadDecision  policy.Decision
	BytesDecision policy.Decision
}

// policyDecisionError 把策略拒绝作为 error 返回给共享查询调用方。
type policyDecisionError struct{ Decision policy.Decision }

func (e *policyDecisionError) Error() string { return e.Decision.ErrorCode }

// resolvePublicPackage 先按公开视角校验作品可读/别名目标，再解析版本并做
// 包 API 版本可见与字节分发判定。MCP 用它得到服务端 canonical 目标，不跟随
// 客户端提供的 URL；HTTP 308 契约由调用方保留。
func (s *Server) resolvePublicPackage(ctx context.Context, svc *packages.Service, actor *auth.Actor, owner, slug, selector string, followAliases bool) (*publicPackageResolution, error) {
	pres, err := svc.ResolvePackage(ctx, owner, slug)
	if err != nil {
		var redirect *packages.Redirect
		if followAliases && errors.As(err, &redirect) {
			pres, err = svc.ResolvePackage(ctx, redirect.Owner, redirect.Slug)
			if err != nil {
				return nil, err
			}
		} else {
			return nil, err
		}
	}
	readDecision := access.ReadWork(access.FromActor(actor), pres.Work)
	if !readDecision.Allowed {
		return nil, &policyDecisionError{Decision: readDecision}
	}
	version, err := svc.ResolveVersion(ctx, pres.Work, selector)
	if err != nil {
		return nil, err
	}
	readVersion := access.PackageVersionRead(access.FromActor(actor), pres.Work, version)
	if !readVersion.Allowed {
		return nil, &policyDecisionError{Decision: readVersion}
	}
	bytesDecision := access.BytesPackage(access.FromActor(actor), pres.Work, version)
	return &publicPackageResolution{
		Pres: pres, Version: version, Selector: selector,
		ReadDecision: readVersion, BytesDecision: bytesDecision,
	}, nil
}

// writePublicPackageError 把共享查询错误投影为 HTTP 响应（含 308 别名契约）。
func (s *Server) writePublicPackageError(w http.ResponseWriter, r *http.Request, selector string, svc *packages.Service, err error) {
	var redirect *packages.Redirect
	if errors.As(err, &redirect) {
		redirect.Selector = selector
		s.redirectAfterReadableCheck(w, r, svc, redirect, "")
		return
	}
	var decision *policyDecisionError
	if errors.As(err, &decision) {
		s.writePolicyError(w, r, decision.Decision)
		return
	}
	s.writePackageLookupError(w, r, err)
}

// mcpResolvePackage 是 MCP yaji_resolve_package 的服务端 canonical 解析：
// 不跟随客户端 URL，别名在服务端解析；返回 object.download 描述，默认指向
// 固定版本匿名 dist 与 SHA-256，而不是需要签发凭据的下载票据。
func (s *Server) mcpResolvePackage(ctx context.Context, actor *auth.Actor, owner, slug, selector string) (map[string]any, *mcp.ToolError) {
	res, err := s.resolvePublicPackage(ctx, s.packageService(), actor, owner, slug, selector, true)
	if err != nil {
		var decision *policyDecisionError
		if errors.As(err, &decision) {
			d := decision.Decision
			status := d.HTTPStatus
			if d.ErrorCode == "work_taken_down" && s.Cfg != nil && s.Cfg.TakedownPublicStatus == "404" {
				status = http.StatusNotFound
			}
			_ = status
			te := toolErr(d.ErrorCode, d.Message, errorNextSteps(d.ErrorCode))
			te.Details["strategy"] = "policy"
			return nil, te
		}
		var versionErr *packages.VersionError
		if errors.As(err, &versionErr) {
			return nil, toolErr(versionErr.Code, versionErrorMessage(versionErr.Code), errorNextSteps(versionErr.Code))
		}
		if errors.Is(err, packages.ErrNotFound) || errors.Is(err, db.ErrNotFound) {
			return nil, toolErr("not_found", "包不存在或对当前身份不可见", errorNextSteps("not_found"))
		}
		if s.logger != nil {
			s.logger.Error("MCP 解析包失败", "error", err)
		}
		return nil, toolErr("internal", "读取包失败", errorNextSteps("internal"))
	}
	resp := s.packageResolutionResponse(&packages.Resolution{
		Owner: res.Pres.Owner, Work: res.Pres.Work, CanonicalSlug: res.Pres.CanonicalSlug,
		Version: res.Version, Selector: selector,
	})
	raw, _ := json.Marshal(resp)
	body := map[string]any{}
	_ = json.Unmarshal(raw, &body)
	semverText := res.Version.Semver
	if normalized, nerr := packageid.NormalizeVersion(res.Version.Semver); nerr == nil {
		semverText = normalized
	}
	download := map[string]any{"status": "unavailable", "reason": "download_disabled"}
	switch {
	case !res.BytesDecision.Allowed:
		download["reason"] = res.BytesDecision.ErrorCode
	case res.Version.DistSHA256 == nil || res.Version.DistSize == nil:
		download["reason"] = "dist_missing"
	default:
		url := strings.TrimRight(s.Cfg.PublicOrigin, "/") + "/api/packages/" +
			url.PathEscape(res.Pres.Owner.Username) + "/" + url.PathEscape(res.Pres.CanonicalSlug) +
			"/" + url.PathEscape(semverText) + "/dist"
		download = map[string]any{
			"status": "available",
			"url":    url,
			"sha256": withSHA256Prefix(*res.Version.DistSHA256),
			"size":   *res.Version.DistSize,
		}
	}
	body["download"] = download
	body["canonicalPackage"] = "@" + res.Pres.Owner.Username + "/" + res.Pres.CanonicalSlug
	body["resolvedVersion"] = semverText
	body["nextSteps"] = []string{
		"公开安装使用 download.url + download.sha256/size，匿名下载后必须校验摘要",
		"不要用 latest/next 作为固定安装目标；需要固定版本时使用 resolvedVersion",
	}
	return body, nil
}

// writePackageResolve 解析 latest/next/精确版本。固定版本链接不回退，已撤回/隔离
// 版本不在已发布列表中，因此返回 404 version_not_found。
func (s *Server) writePackageResolve(w http.ResponseWriter, r *http.Request, svc *packages.Service) {
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	owner, slug, err := normalizePackagePath(r)
	if err != nil {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	selector := strings.TrimSpace(r.PathValue("versionOrTag"))
	// 选择器大小写不敏感（latest/next）；精确版本交给 packageid 归一。
	if selector == "" {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, packages.CodeVersionNotFound, "指定版本不存在"))
		return
	}
	res, err := s.resolvePublicPackage(r.Context(), svc, s.actor(r), owner, slug, selector, false)
	if err != nil {
		s.writePublicPackageError(w, r, selector, svc, err)
		return
	}
	httpx.SetCache(w, string(res.ReadDecision.Cache), res.ReadDecision.Vary)
	httpx.WriteJSON(w, http.StatusOK, s.packageResolutionResponse(&packages.Resolution{
		Owner: res.Pres.Owner, Work: res.Pres.Work, CanonicalSlug: res.Pres.CanonicalSlug,
		Version: res.Version, Selector: selector,
	}))
}

// redirectAfterReadableCheck 在写旧 slug 308 前先解析目标作品并做读权限守卫（P1-13）：
// 目标私有/下架对匿名仍按 404/410 处理，不因别名先泄露目标存在性。
func (s *Server) redirectAfterReadableCheck(w http.ResponseWriter, r *http.Request, svc *packages.Service, redirect *packages.Redirect, suffix string) {
	if redirect == nil {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	target, err := svc.ResolvePackage(r.Context(), redirect.Owner, redirect.Slug)
	if err != nil {
		s.writePackageLookupError(w, r, err)
		return
	}
	if !s.requireReadableWork(w, r, s.actor(r), target.Work) {
		return
	}
	writePackageRedirect(w, redirect, suffix)
}

// writePackageDist 返回固定版本的确定性 tarball：Content-Type application/gzip，
// 文件名 `<owner>-<slug>-<semver>.tgz`，ETag/摘要来自 dist_sha256；读取后再次校验
// 字节 SHA-256 与大小，避免内容寻址对象损坏时静默返回错误内容。
func (s *Server) writePackageDist(w http.ResponseWriter, r *http.Request, svc *packages.Service) {
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	owner, slug, err := normalizePackagePath(r)
	if err != nil {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	selector := strings.TrimSpace(r.PathValue("version"))
	if selector == "" {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, packages.CodeVersionNotFound, "该版本没有可用分发包"))
		return
	}
	pres, err := svc.ResolvePackage(r.Context(), owner, slug)
	if err != nil {
		var redirect *packages.Redirect
		if errors.As(err, &redirect) {
			redirect.Selector = selector
			s.redirectAfterReadableCheck(w, r, svc, redirect, "/dist")
			return
		}
		s.writePackageLookupError(w, r, err)
		return
	}
	actor := s.actor(r)
	// P1-13：先作品读权限，再解析版本；版本可见（法务/状态）再由 CanDistribute 做分发门禁。
	if !s.requireReadableWork(w, r, actor, pres.Work) {
		return
	}
	version, err := svc.ResolveVersion(r.Context(), pres.Work, selector)
	if err != nil {
		s.writePackageLookupError(w, r, err)
		return
	}
	if !s.requireReadableVersion(w, r, actor, pres.Work, version) {
		return
	}
	// P0-02：包 dist 与票据/Registry 共用分发策略——仅公开未下架 + allowDownload +
	// published 可出字节；owner/admin 治理读也只能读元数据。私有/下架/关闭下载
	// 分别映射 404/410(或配置 404)/403 download_disabled，并禁止共享缓存。
	// 包 API 固定版 dist 匿名公开缓存 60s（lead 裁决），其余同 policy 分发授权。
	d := access.BytesPackage(access.FromActor(actor), pres.Work, version)
	if !d.Allowed {
		s.writePolicyError(w, r, d)
		return
	}
	// 缓存头只能在“通过当前策略且字节校验成功”后写入；S3 缺失、超时、摘要/大小
	// 不符、拒绝响应都不能被公共缓存复用。
	if version.DistSHA256 == nil || version.DistSize == nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, packages.CodeVersionNotFound, "该版本没有可用分发包"))
		return
	}
	key, ok := storage.BlobKey(*version.DistSHA256)
	if !ok || s.Blob == nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "分发包暂不可用"))
		return
	}
	data, err := s.Blob.Get(r.Context(), key)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "分发包暂不可用"))
		return
	}
	bare, ok := storage.BareSHA256(*version.DistSHA256)
	if !ok || int64(len(data)) != *version.DistSize || storage.SHA256Hex(data) != bare {
		if s.logger != nil {
			s.logger.Error("分发包校验失败", "versionId", version.ID, "size", *version.DistSize, "actualSize", len(data))
		}
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "分发包校验失败"))
		return
	}
	pkg := "@" + pres.Owner.Username + "/" + pres.CanonicalSlug
	filename := tarballFileName(pkg, version.Semver)
	// 缓存头已在 policy 决策后统一写入；这里只写内容协商头。
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("ETag", `"`+withSHA256Prefix(*version.DistSHA256)+`"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	httpx.SetCache(w, string(d.Cache), d.Vary)
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(data); err != nil {
		return
	}
	// P1-12：完整 200 成功分发才计安装事件（HEAD/206/304/失败不计）；失败不阻断。
	if r.Method == http.MethodGet {
		s.recordDownloadInstallEvent(r, pres.Work, version, actor)
	}
}

// tarballFileName 生成下载文件名：owner-slug-semver.tgz，去掉 @/斜杠并限制长度。
func tarballFileName(pkg, semverText string) string {
	name := strings.TrimPrefix(pkg, "@")
	name = strings.NewReplacer("/", "-", "\\", "-", " ", "-").Replace(name)
	if normalized, err := packageid.NormalizeVersion(semverText); err == nil {
		semverText = normalized
	}
	name += "-" + semverText + ".tgz"
	if len(name) > 200 {
		name = name[len(name)-200:]
	}
	return name
}

// writePackageAvailability 返回 slug 可用性；中文标题输入会自动生成 slug 并标 generated。
func (s *Server) writePackageAvailability(w http.ResponseWriter, r *http.Request, svc *packages.Service) {
	actor, err := s.requireUser(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	raw := strings.TrimSpace(r.URL.Query().Get("slug"))
	if raw == "" {
		httpx.WriteError(w, r, httpx.Err(http.StatusBadRequest, "invalid", "slug 不能为空"))
		return
	}
	avail, err := svc.Availability(r.Context(), actor.User.Username, raw)
	if err != nil {
		var pkgErr *packageid.Error
		if errors.As(err, &pkgErr) {
			httpx.WriteError(w, r, httpx.Err(http.StatusBadRequest, "invalid_slug", "slug 无法规范化，请手动指定 ASCII slug"))
			return
		}
		if errors.Is(err, packages.ErrNotFound) {
			httpx.WriteError(w, r, s.notFound())
			return
		}
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "检查 slug 可用性失败"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, packageAvailabilityResponse{
		Available:   avail.Available,
		Slug:        avail.Slug,
		Normalized:  avail.Slug,
		Generated:   avail.Generated,
		Suggestions: avail.Suggestions,
		Reason:      avail.Reason,
	})
}

// ---------- 响应形状（对齐 docs/api-contract.md §10.5 与 web api-types） ----------

type packageOwnerResponse struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
}

type packageDistTagsResponse struct {
	Latest *string `json:"latest"`
	Next   *string `json:"next"`
}

type packageOriginResponse struct {
	InstanceID string `json:"instanceId"`
	Package    string `json:"package"`
}

type packageMetadataResponse struct {
	Package             string                   `json:"package"`
	Owner               packageOwnerResponse     `json:"owner"`
	Visibility          string                   `json:"visibility"`
	Archived            bool                     `json:"archived"`
	Moderation          model.WorkModerationView `json:"moderation"`
	DistTags            packageDistTagsResponse  `json:"distTags"`
	DefaultVersionID    *string                  `json:"defaultVersionId"`
	LatestVersion       *model.LatestVersionView `json:"latestVersion"`
	Versions            []model.VersionSummary   `json:"versions"`
	License             json.RawMessage          `json:"license"`
	Copyright           json.RawMessage          `json:"copyright"`
	LicenseConfirmation json.RawMessage          `json:"licenseConfirmation,omitempty"`
	Source              map[string]any           `json:"source,omitempty"`
	Origin              *packageOriginResponse   `json:"origin"`
	UpdatedAt           time.Time                `json:"updatedAt"`
}

type packageDistResponse struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	Format string `json:"format"`
}

type packageResolutionResponse struct {
	WorkID              string               `json:"workId"`
	Kind                *string              `json:"kind"`
	Package             string               `json:"package"`
	Version             string               `json:"version"`
	VersionID           string               `json:"versionId"`
	Prerelease          bool                 `json:"prerelease"`
	Digest              string               `json:"digest"`
	Integrity           string               `json:"integrity"`
	Dist                *packageDistResponse `json:"dist"`
	TarballURL          *string              `json:"tarballUrl"`
	License             json.RawMessage      `json:"license"`
	LicenseSource       string               `json:"licenseSource"`
	Copyright           json.RawMessage      `json:"copyright"`
	LicenseConfirmation json.RawMessage      `json:"licenseConfirmation,omitempty"`
	Source              map[string]any       `json:"source,omitempty"`
	LicenseConflict     bool                 `json:"licenseConflict"`
}

type packageAvailabilityResponse struct {
	Available   bool     `json:"available"`
	Slug        string   `json:"slug"`
	Normalized  string   `json:"normalized"`
	Generated   bool     `json:"generated"`
	Suggestions []string `json:"suggestions"`
	Reason      string   `json:"reason,omitempty"`
}

// packageMetadataResponse 组装 packument。distTags.latest 取默认正式版指针，
// latestVersion 取 works.latest_version_id（不重算，§3.3.5）。
func (s *Server) packageMetadataResponse(pack *packages.Packument) packageMetadataResponse {
	work := pack.Work
	pkg := "@" + pack.Owner.Username + "/" + pack.CanonicalSlug
	latestTag, nextTag := packages.DistTags(pack.DefaultVersion, pack.Versions)
	resp := packageMetadataResponse{
		Package:          pkg,
		Owner:            packageOwnerResponse{ID: pack.Owner.ID, Username: pack.Owner.Username, DisplayName: pack.Owner.DisplayName},
		Visibility:       work.Visibility,
		Archived:         work.ArchivedAt != nil,
		Moderation:       model.WorkModerationView{State: work.ModerationState},
		DistTags:         packageDistTagsResponse{Latest: latestTag, Next: nextTag},
		DefaultVersionID: work.DefaultVersionID,
		LatestVersion:    latestVersionView(pack.LatestVersion),
		Versions:         make([]model.VersionSummary, 0, len(pack.Versions)),
		License:          json.RawMessage(`{"kind":"unspecified"}`),
		Copyright:        json.RawMessage("null"),
		Origin:           &packageOriginResponse{InstanceID: s.Cfg.InstanceID, Package: pkg},
		UpdatedAt:        work.UpdatedAt,
	}
	for i := range pack.Versions {
		resp.Versions = append(resp.Versions, toVersionSummary(work, &pack.Versions[i]))
	}
	resp.License, resp.Copyright = packageLegal(work, pack.DefaultVersion)
	if pack.DefaultVersion != nil {
		resp.Source = pack.DefaultVersion.PublicSourceMeta()
		resp.LicenseConfirmation = pack.DefaultVersion.LicenseConfirmation
	}
	return resp
}

// latestVersionView 把 works.latest_version_id 指向的版本转成卡片摘要；指针悬空时 nil。
func latestVersionView(v *model.WorkVersion) *model.LatestVersionView {
	if v == nil {
		return nil
	}
	return &model.LatestVersionView{ID: v.ID, Semver: v.Semver, Prerelease: v.Prerelease}
}

// packageResolutionResponse 组装解析结果。dist 摘要为确定性 tarball 的 SHA-256；
// tarballUrl 仅在已生成 dist 时返回，指向 /api/packages/{owner}/{slug}/{version}/dist。
func (s *Server) packageResolutionResponse(res *packages.Resolution) packageResolutionResponse {
	version := res.Version
	pkg := "@" + res.Owner.Username + "/" + res.CanonicalSlug
	semverForURL, err := packageid.NormalizeVersion(version.Semver)
	if err != nil {
		semverForURL = version.Semver
	}
	resp := packageResolutionResponse{
		WorkID: res.Work.ID, Kind: res.Work.Kind,
		Package:             pkg,
		Version:             semverForURL,
		VersionID:           version.ID,
		Prerelease:          version.Prerelease || isPrereleaseSemverText(version.Semver),
		Digest:              version.Digest,
		Integrity:           integrityFromDistSHA(version.DistSHA256),
		Dist:                packageDist(version),
		License:             json.RawMessage("null"),
		LicenseSource:       version.LicenseSource,
		Copyright:           json.RawMessage("null"),
		LicenseConfirmation: version.LicenseConfirmation,
		Source:              version.PublicSourceMeta(),
		LicenseConflict:     legalDetectionConflict(version.LegalDetection),
	}
	if resp.LicenseSource == "" {
		resp.LicenseSource = legaldoc.LicenseSourceLegacy
	}
	if license := normalizeLegalRaw(version.License); len(license) > 0 {
		resp.License = license
	}
	if copyright := legaldoc.SanitizeCopyrightJSON(version.Copyright); len(copyright) > 0 {
		resp.Copyright = copyright
	}
	if resp.Dist != nil {
		url := "/api/packages/" + res.Owner.Username + "/" + res.CanonicalSlug + "/" + semverForURL + "/dist"
		resp.TarballURL = &url
	}
	return resp
}

// packageDist 把版本行转成 dist 摘要；未生成确定性 tarball 时返回 nil。
func packageDist(v *model.WorkVersion) *packageDistResponse {
	if v == nil || v.DistSHA256 == nil || strings.TrimSpace(*v.DistSHA256) == "" {
		return nil
	}
	size := int64(0)
	if v.DistSize != nil {
		size = *v.DistSize
	}
	format := strings.TrimSpace(v.DistFormat)
	if format == "" {
		format = "tgz-v1"
	}
	return &packageDistResponse{SHA256: withSHA256Prefix(*v.DistSHA256), Size: size, Format: format}
}

// packageLegal 选择 packument 顶层协议/版权：默认版本快照优先，其次作品 legalDefaults。
func packageLegal(work *model.Work, defaultVersion *model.WorkVersion) (license, copyright json.RawMessage) {
	if defaultVersion != nil {
		license = normalizeLegalRaw(defaultVersion.License)
		copyright = legaldoc.SanitizeCopyrightJSON(defaultVersion.Copyright)
	}
	if (len(license) == 0 || len(copyright) == 0) && work != nil && len(work.LegalDefaults) > 0 {
		var defs struct {
			License   json.RawMessage `json:"license"`
			Copyright json.RawMessage `json:"copyright"`
		}
		if json.Unmarshal(work.LegalDefaults, &defs) == nil {
			if len(license) == 0 {
				license = normalizeLegalRaw(defs.License)
			}
			if len(copyright) == 0 {
				copyright = normalizeLegalRaw(defs.Copyright)
			}
		}
	}
	if len(license) == 0 {
		license = json.RawMessage(`{"kind":"unspecified"}`)
	}
	if len(copyright) == 0 {
		copyright = json.RawMessage("null")
	}
	return license, copyright
}

// normalizeLegalRaw 过滤空对象与 null；返回 nil 表示“无声明”。
func normalizeLegalRaw(raw json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" || string(trimmed) == "{}" {
		return nil
	}
	return json.RawMessage(trimmed)
}

// withSHA256Prefix 统一对外摘要格式为 `sha256:<hex>`。
func withSHA256Prefix(sha string) string {
	sha = strings.TrimSpace(sha)
	if sha == "" {
		return ""
	}
	lower := strings.ToLower(sha)
	if strings.HasPrefix(lower, "sha256:") {
		return sha
	}
	return "sha256:" + sha
}

// integrityFromDistSHA 把 dist_sha256（十六进制）转成 SRI 形式 `sha256-<base64>`。
func integrityFromDistSHA(sha *string) string {
	if sha == nil {
		return ""
	}
	hexText := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(*sha)), "sha256:")
	raw, err := hex.DecodeString(hexText)
	if err != nil || len(raw) != 32 {
		return ""
	}
	return "sha256-" + base64.StdEncoding.EncodeToString(raw)
}

// isPrereleaseSemverText 在 prerelease 标记缺失时用版本号兜底（例如历史数据）。
func isPrereleaseSemverText(v string) bool {
	return strings.Contains(strings.SplitN(strings.TrimPrefix(strings.TrimSpace(v), "v"), "+", 2)[0], "-")
}

// normalizePackagePath 归一化路径参数 owner/slug；非法输入按不存在处理（不泄露细节）。
func normalizePackagePath(r *http.Request) (owner, slug string, err error) {
	owner, err = packageid.NormalizeOwner(r.PathValue("owner"))
	if err != nil {
		return "", "", err
	}
	slug, err = packageid.NormalizeSlug(r.PathValue("slug"))
	if err != nil {
		return "", "", err
	}
	return owner, slug, nil
}

// writePackageRedirect 输出旧 slug 别名重定向：308 + Location，并带 JSON
// redirectedTo 便于 API 客户端读取（api-contract §10.5）。
//
// AR-4：308 是导航重定向而不是公开字节/元数据成功表示；此前 requireReadableWork
// 为匿名请求写入的 public, max-age=30 不能沿用到重定向上（否则共享缓存会缓存
// 别名跳转）。重定向统一 private, no-store，与 Registry 别名行为一致；目标表示
// 每次请求仍按当前策略重新判定。
func writePackageRedirect(w http.ResponseWriter, redirect *packages.Redirect, suffix string) {
	location := redirect.TargetPath() + suffix
	w.Header().Set("Location", location)
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	httpx.WriteJSON(w, http.StatusPermanentRedirect, map[string]any{
		"redirectedTo": redirect.PackageName(),
		"location":     location,
	})
}

// writePackageLookupError 把 packages 服务错误映射为 HTTP：
// 别名 → 308；版本错误 → 404 具体错误码；不存在 → 404；其余 500。
func (s *Server) writePackageLookupError(w http.ResponseWriter, r *http.Request, err error) {
	var redirect *packages.Redirect
	if errors.As(err, &redirect) {
		writePackageRedirect(w, redirect, "")
		return
	}
	var versionErr *packages.VersionError
	if errors.As(err, &versionErr) {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, versionErr.Code, versionErrorMessage(versionErr.Code)))
		return
	}
	if errors.Is(err, packages.ErrNotFound) {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	if s.logger != nil {
		s.logger.Error("读取包失败", "error", err)
	}
	httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取包失败"))
}

func versionErrorMessage(code string) string {
	switch code {
	case packages.CodeNoStableVersion:
		return "包没有正式发布版本"
	case packages.CodeNoPrerelease:
		return "包没有预发布版本"
	default:
		return "指定版本不存在"
	}
}
