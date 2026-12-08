package registry

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"yaji/internal/access"
	"yaji/internal/httpx"
	"yaji/internal/legaldoc"
	"yaji/internal/model"
	"yaji/internal/policy"
	"yaji/internal/storage"
)

// RegisterPackageRoutes 注册 /api/packages 下与 Registry 共用数据源的最小只读路由：
// 包元数据、固定版本解析与 dist 下载。完整包标识语义（slug 可用性、别名墓碑、
// availability、可用性建议）由 P1-16/P1-32 owner 在此函数内扩展；本包只保证
// Registry 与人类入口读到同一份 canonical 数据，避免两套解析。
func (s *Service) RegisterPackageRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/packages/{owner}/{slug}", s.handlePackageMetadata)
	mux.HandleFunc("GET /api/packages/{owner}/{slug}/{versionOrTag}", s.handlePackageResolve)
	mux.HandleFunc("GET /api/packages/{owner}/{slug}/{version}/dist", s.handlePackageDist)
}

// handlePackageMetadata 返回包元数据；与 Registry packument 同源同构，
// 但使用 /api/packages 前缀做别名重定向与 tarballUrl。
func (s *Service) handlePackageMetadata(w http.ResponseWriter, r *http.Request) {
	pkg := s.resolvePackage(r)
	if pkg.apiErr != nil {
		httpx.WriteError(w, r, pkg.apiErr)
		return
	}
	if pkg.alias {
		s.redirectAlias(w, r, pkg, "/api/packages", "")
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
	s.writeJSON(w, r, packument, string(policy.CachePublic30s), policy.VaryHeader(access.ListCache(access.Anonymous())))
}

// PackageResolve 是固定版本解析响应（/api/packages/{owner}/{slug}/{versionOrTag}）。
type PackageResolve struct {
	Package             string          `json:"package"`
	Version             string          `json:"version"`
	VersionID           string          `json:"versionId"`
	Prerelease          bool            `json:"prerelease"`
	Digest              string          `json:"digest"`
	Integrity           string          `json:"integrity"`
	Dist                *DistRef        `json:"dist"`
	TarballURL          string          `json:"tarballUrl"`
	License             json.RawMessage `json:"license,omitempty"`
	LicenseSource       string          `json:"licenseSource"`
	Copyright           json.RawMessage `json:"copyright,omitempty"`
	LicenseConfirmation json.RawMessage `json:"licenseConfirmation,omitempty"`
	Source              map[string]any  `json:"source,omitempty"`
	LicenseConflict     bool            `json:"licenseConflict"`
	PublishedAt         *time.Time      `json:"publishedAt,omitempty"`
	ManifestURL         string          `json:"manifestUrl"`
	RegistryURL         string          `json:"registryUrl"`
}

// DistRef 是对外分发摘要；SHA256 为 "sha256:<hex>"，size 为字节数。
type DistRef struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	Format string `json:"format"`
}

func (s *Service) handlePackageResolve(w http.ResponseWriter, r *http.Request) {
	pkg := s.resolvePackage(r)
	if pkg.apiErr != nil {
		httpx.WriteError(w, r, pkg.apiErr)
		return
	}
	versionOrTag := r.PathValue("versionOrTag")
	if pkg.alias {
		s.redirectAlias(w, r, pkg, "/api/packages", "/"+url.PathEscape(versionOrTag))
		return
	}
	versions, ae := s.loadVersions(r.Context(), pkg.work.ID)
	if ae != nil {
		httpx.WriteError(w, r, ae)
		return
	}
	version, ae := s.selectVersion(pkg.work, versions, versionOrTag)
	if ae != nil {
		httpx.WriteError(w, r, ae)
		return
	}
	base := "/api/packages/" + url.PathEscape(pkg.owner.Username) + "/" + url.PathEscape(*pkg.work.Slug)
	sem := canonicalSemver(version.Semver)
	resp := PackageResolve{
		Package:             pkg.pkg,
		Version:             sem,
		VersionID:           version.ID,
		Prerelease:          version.Prerelease,
		Digest:              version.Digest,
		Integrity:           integrityOf(*version.DistSHA256),
		Dist:                distRefView(version),
		TarballURL:          base + "/" + url.PathEscape(sem) + "/dist",
		License:             version.License,
		LicenseSource:       version.LicenseSource,
		Copyright:           legaldoc.SanitizeCopyrightJSON(version.Copyright),
		LicenseConfirmation: version.LicenseConfirmation,
		Source:              version.PublicSourceMeta(),
		LicenseConflict:     legalConflict(version),
		PublishedAt:         version.PublishedAt,
		ManifestURL:         "/api/registry/packages/" + url.PathEscape(pkg.owner.Username) + "/" + url.PathEscape(*pkg.work.Slug) + "/" + url.PathEscape(sem),
		RegistryURL:         "/api/registry/packages/" + url.PathEscape(pkg.owner.Username) + "/" + url.PathEscape(*pkg.work.Slug),
	}
	s.writeJSON(w, r, resp, string(policy.CachePublic30s), policy.VaryHeader(access.ListCache(access.Anonymous())))
}

// handlePackageDist 按固定版本返回确定性 tarball（与 Registry dist 同源校验）。
func (s *Service) handlePackageDist(w http.ResponseWriter, r *http.Request) {
	pkg := s.resolvePackage(r)
	if pkg.apiErr != nil {
		httpx.WriteError(w, r, pkg.apiErr)
		return
	}
	versionID := r.PathValue("version")
	if pkg.alias {
		s.redirectAlias(w, r, pkg, "/api/packages", "/"+url.PathEscape(versionID)+"/dist")
		return
	}
	versions, ae := s.loadVersions(r.Context(), pkg.work.ID)
	if ae != nil {
		httpx.WriteError(w, r, ae)
		return
	}
	version, ae := s.selectVersion(pkg.work, versions, versionID)
	if ae != nil {
		httpx.WriteError(w, r, ae)
		return
	}
	data, err := s.Blobs.GetVerified(r.Context(), *version.DistSHA256, *version.DistSize)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "分发包暂不可用"))
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="`+versionFileName(pkg.pkg, version)+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	s.writeBytes(w, r, data, "application/gzip", manifestETag(*version.DistSHA256), string(policy.CachePublic30s), policy.VaryHeader(access.ListCache(access.Anonymous())))
}

// distRefView 转换分发摘要；缺失时返回 nil。
func distRefView(v *model.WorkVersion) *DistRef {
	if v == nil || v.DistSHA256 == nil {
		return nil
	}
	size := int64(0)
	if v.DistSize != nil {
		size = *v.DistSize
	}
	return &DistRef{SHA256: *v.DistSHA256, Size: size, Format: v.DistFormat}
}

// integrityOf 生成 npm 风格 SRI（sha256-<base64>），供客户端校验 tarball。
func integrityOf(digest string) string {
	bare, ok := storage.BareSHA256(digest)
	if !ok {
		return ""
	}
	raw, err := hex.DecodeString(bare)
	if err != nil {
		return ""
	}
	return "sha256-" + base64.StdEncoding.EncodeToString(raw)
}

// legalConflict 读取自动发现结果中的协议冲突标记。
func legalConflict(v *model.WorkVersion) bool {
	if v == nil || len(v.LegalDetection) == 0 {
		return false
	}
	var det struct {
		License struct {
			Conflict bool `json:"conflict"`
		} `json:"license"`
	}
	if err := json.Unmarshal(v.LegalDetection, &det); err != nil {
		return false
	}
	return det.License.Conflict
}
