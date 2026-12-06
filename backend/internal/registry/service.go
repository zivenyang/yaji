package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/legaldoc"
	"yaji/internal/model"
	"yaji/internal/policy"
	"yaji/internal/semver"
	"yaji/internal/storage"
	"yaji/internal/workstate"
)

// ProtocolVersion 是只读 Registry 协议版本，写入 .well-known 与响应头。
const ProtocolVersion = "1"

// Service 提供只读 Registry 的数据读取、版本解析与内容寻址分发。
type Service struct {
	Cfg   *config.Config
	Store *db.Store
	Blobs *Blobs

	// installRecorder 是分发成功（完整 200 dist 字节）后的可选安装量埋点回调。
	// Registry 属公开匿名入口，actor 可为 nil；回调必须自行去重且不得阻断响应。
	installRecorder func(r *http.Request, work *model.Work, version *model.WorkVersion)
}

// SetInstallRecorder 注入安装量埋点回调（由 api 层注入，Registry 包不反向依赖 api）。
// 仅在完整 200 GET 的 dist 字节写出成功后调用；HEAD/304/4xx/5xx 不调用。
func (s *Service) SetInstallRecorder(fn func(r *http.Request, work *model.Work, version *model.WorkVersion)) {
	s.installRecorder = fn
}

// New 构造只读 Registry 服务。
func New(cfg *config.Config, store *db.Store, blob storage.Store) *Service {
	return &Service{Cfg: cfg, Store: store, Blobs: NewBlobs(blob, store)}
}

// OwnerRef 是包所有者公开信息。
type OwnerRef struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
}

// OriginView 标识包来源实例，供镜像站记录 canonical origin。
type OriginView struct {
	InstanceID string `json:"instanceId"`
	Package    string `json:"package"`
}

// Packument 是 Registry packument（/api/registry/packages/{owner}/{slug}）。
type Packument struct {
	Package             string                   `json:"package"`
	Owner               OwnerRef                 `json:"owner"`
	Visibility          string                   `json:"visibility"`
	Archived            bool                     `json:"archived"`
	Moderation          model.WorkModerationView `json:"moderation"`
	DistTags            map[string]string        `json:"distTags"`
	DefaultVersionID    *string                  `json:"defaultVersionId"`
	LatestVersion       *model.LatestVersionView `json:"latestVersion"`
	Versions            []model.VersionSummary   `json:"versions"`
	License             json.RawMessage          `json:"license,omitempty"`
	Copyright           json.RawMessage          `json:"copyright,omitempty"`
	LicenseConfirmation json.RawMessage          `json:"licenseConfirmation,omitempty"`
	Source              map[string]any           `json:"source,omitempty"`
	Origin              OriginView               `json:"origin"`
	UpdatedAt           time.Time                `json:"updatedAt"`
}

// lookupOwnerByID 按用户 ID 读取所有者公开信息。
func (s *Service) lookupOwnerByID(ctx context.Context, q db.Queryer, userID string) (*model.User, error) {
	user, err := db.One[model.User](ctx, q, `select * from users where id=$1`, userID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, httpx.Err(http.StatusNotFound, "not_found", "所有者不存在")
		}
		return nil, err
	}
	return user, nil
}

// lookupOwner 按 username 读取所有者（大小写不敏感）。
func (s *Service) lookupOwner(ctx context.Context, username string) (*model.User, *httpx.APIError) {
	username = strings.TrimSpace(username)
	if username == "" {
		return nil, registryNotFound()
	}
	user, err := db.One[model.User](ctx, s.Store, `select * from users where lower(username)=lower($1)`, username)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, registryNotFound()
		}
		return nil, httpx.Err(http.StatusInternalServerError, "internal", "读取所有者失败")
	}
	return user, nil
}

// lookupWork 在 owner 作用域内按 slug 查找作品（大小写不敏感）；
// 未命中时查 work_slug_aliases，命中返回 aliasHit=true 供调用方做 308 重定向。
func (s *Service) lookupWork(ctx context.Context, owner *model.User, slug string) (*model.Work, bool, *httpx.APIError) {
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return nil, false, registryNotFound()
	}
	work, err := db.One[model.Work](ctx, s.Store,
		`select w.* from works w where w.owner_id=$1 and lower(w.slug)=lower($2)`, owner.ID, slug)
	if err == nil {
		return work, false, nil
	}
	if !errors.Is(err, db.ErrNotFound) {
		return nil, false, httpx.Err(http.StatusInternalServerError, "internal", "读取作品失败")
	}
	// 旧包名重定向：只用于迁移/安全改名，正常发布不产生别名。
	var aliasWorkID string
	err = s.Store.QueryRow(ctx, `select work_id from work_slug_aliases
		where owner_id=$1 and lower(old_slug)=lower($2) and expires_at > now()
		order by created_at desc limit 1`, owner.ID, slug).Scan(&aliasWorkID)
	if err != nil {
		return nil, false, registryNotFound()
	}
	work, err = db.One[model.Work](ctx, s.Store, `select * from works where id=$1`, aliasWorkID)
	if err != nil {
		return nil, false, registryNotFound()
	}
	return work, true, nil
}

func registryNotFound() *httpx.APIError {
	return httpx.Err(http.StatusNotFound, workstate.CodeNotFound, "包或版本不存在")
}

// takedownStatus 返回下架作品在公开面使用的状态码（YAJI_TAKEDOWN_PUBLIC_STATUS）。
func (s *Service) takedownStatus() int {
	if s.Cfg != nil && s.Cfg.TakedownPublicStatus == "404" {
		return http.StatusNotFound
	}
	return http.StatusGone
}

// ensureReadable 实现 Registry 的公开可见性：私有/不存在统一 404，下架按配置 410/404；
// 归档仍可读（归档只读，不隐藏分发）。
func (s *Service) ensureReadable(work *model.Work) *httpx.APIError {
	// 架构收敛：Registry 匿名公开可见性统一由 policy 判定（不再本地比较 visibility/moderation）。
	decision := policy.EvaluateWork(policy.GuestViewer(), registryWorkFacts(work), policy.ActionReadMetadata)
	if decision.Allowed {
		return nil
	}
	status := decision.HTTPStatus
	if decision.ErrorCode == workstate.CodeWorkTakenDown {
		status = s.takedownStatus()
	}
	return httpx.Err(status, decision.ErrorCode, decision.Message)
}

// PackageName 返回 canonical 包名。
func (s *Service) packageName(work *model.Work, owner *model.User) (string, *httpx.APIError) {
	name, err := PackageName(owner.Username, work.Slug)
	if err != nil {
		return "", httpx.Err(http.StatusNotFound, workstate.CodeNotFound, "包名尚未就绪")
	}
	return name, nil
}

// artifactReady 报告版本是否已生成确定性分发包与清单（旧数据需先跑 P1-02 回填）。
func artifactReady(v *model.WorkVersion) bool {
	return v != nil && v.Status == workstate.VersionPublished &&
		v.DistSHA256 != nil && v.DistSize != nil && v.ManifestSHA256 != nil
}

// publishedVersions 过滤“已发布 + 分发产物就绪 + 可公开暴露（法务/扫描，R-01）”
// 的版本，并按 SemVer 优先级降序排列。Registry 是匿名公开面，未确认/被阻断版本
// 不得出现在 packument/manifest/dist/files/tag 解析中的任何一处。
// 暴露结论只由 policy.ExposeVersion 给出（唯一事实源），不再直接调用 versionpipe。
func publishedVersions(work *model.Work, versions []model.WorkVersion) []model.WorkVersion {
	out := make([]model.WorkVersion, 0, len(versions))
	for _, v := range versions {
		if artifactReady(&v) && policy.ExposeVersion(registryWorkFacts(work), registryVersionFacts(&v)) {
			out = append(out, v)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return semver.LessRef(versionRef(&out[i]), versionRef(&out[j]))
	})
	return out
}

func versionRef(v *model.WorkVersion) semver.Ref {
	return semver.Ref{Version: v.Semver, PublishedAt: v.PublishedAt, ID: v.ID}
}

// selectVersion 解析 versionOrTag：精确 SemVer、latest（默认正式版）、next（最高预发布）。
// 只返回已发布且分发产物就绪的版本；不存在/已撤回/隔离一律 404，绝不回退。
func (s *Service) selectVersion(work *model.Work, versions []model.WorkVersion, selector string) (*model.WorkVersion, *httpx.APIError) {
	ready := publishedVersions(work, versions)
	selector = strings.TrimSpace(selector)
	tag := strings.ToLower(strings.TrimPrefix(selector, "@"))
	if tag == "latest" || tag == "next" {
		refs := make([]workstate.VersionRef, 0, len(ready))
		for i := range ready {
			refs = append(refs, workstate.VersionRef{
				ID: ready[i].ID, WorkID: ready[i].WorkID, Semver: ready[i].Semver,
				Status: ready[i].Status, Prerelease: ready[i].Prerelease, PublishedAt: ready[i].PublishedAt,
			})
		}
		ref, werr := workstate.ResolveTag(workstate.SelectVersions(refs), tag)
		if werr != nil {
			return nil, httpx.Err(werr.HTTPStatus, werr.Code, werr.Message)
		}
		for i := range ready {
			if ready[i].ID == ref.ID {
				return &ready[i], nil
			}
		}
		return nil, httpx.Err(http.StatusNotFound, workstate.CodeVersionNotFound, "版本不存在")
	}
	// P0-04：精确版按完整规范化标识（含 build metadata）严格匹配；
	// 不做 SemVer 优先级兜底，因此 1.0.0 不会命中 1.0.0+first/+second。
	want, ok := semver.CanonicalExact(selector)
	if !ok {
		return nil, httpx.Err(http.StatusNotFound, workstate.CodeVersionNotFound, "版本不存在")
	}
	for i := range ready {
		if got, ok := semver.CanonicalExact(ready[i].Semver); ok && got == want {
			return &ready[i], nil
		}
	}
	return nil, httpx.Err(http.StatusNotFound, workstate.CodeVersionNotFound, "版本不存在")
}

// canonicalSemver 返回规范化 SemVer（去掉前导 v）；无法解析时回退原值。
func canonicalSemver(v string) string {
	parsed, err := semver.Parse(v)
	if err != nil {
		return v
	}
	return parsed.String()
}

// distViewOf 把版本 tarball 摘要转为对外视图。
func distViewOf(v *model.WorkVersion) *model.DistView {
	if v == nil || v.DistSHA256 == nil {
		return nil
	}
	size := int64(0)
	if v.DistSize != nil {
		size = *v.DistSize
	}
	return &model.DistView{SHA256: *v.DistSHA256, Size: size, Format: v.DistFormat}
}

// summaryOf 构造版本摘要；isDefault/isLatest 由作品指针判定。
func summaryOf(v *model.WorkVersion, isDefault, isLatest bool) model.VersionSummary {
	return model.VersionSummary{
		ID: v.ID, WorkID: v.WorkID, Semver: v.Semver, Notes: v.Notes, Status: v.Status,
		Prerelease: v.Prerelease, Digest: v.Digest, Dist: distViewOf(v),
		License: v.License, LicenseSource: v.LicenseSource, Copyright: legaldoc.SanitizeCopyrightJSON(v.Copyright),
		LicenseConfirmation: v.LicenseConfirmation,
		IsDefault:           isDefault, IsLatest: isLatest,
		CreatedAt: v.CreatedAt, PublishedAt: v.PublishedAt, WithdrawnAt: v.WithdrawnAt,
	}
}

// buildPackument 组装 packument；license/copyright 取默认版本快照。
func (s *Service) buildPackument(work *model.Work, owner *model.User, versions []model.WorkVersion) (*Packument, *httpx.APIError) {
	pkg, ae := s.packageName(work, owner)
	if ae != nil {
		return nil, ae
	}
	ready := publishedVersions(work, versions)
	if len(ready) == 0 {
		return nil, httpx.Err(http.StatusNotFound, workstate.CodeNotFound, "包尚无可用分发包")
	}
	refs := make([]workstate.VersionRef, 0, len(ready))
	for i := range ready {
		refs = append(refs, workstate.VersionRef{
			ID: ready[i].ID, WorkID: ready[i].WorkID, Semver: ready[i].Semver,
			Status: ready[i].Status, Prerelease: ready[i].Prerelease, PublishedAt: ready[i].PublishedAt,
		})
	}
	selection := workstate.SelectVersions(refs)
	distTags := map[string]string{}
	if selection.Default != nil {
		distTags["latest"] = canonicalSemver(selection.Default.Semver)
	}
	if selection.Next != nil {
		distTags["next"] = canonicalSemver(selection.Next.Semver)
	}
	byID := make(map[string]*model.WorkVersion, len(ready))
	for i := range ready {
		byID[ready[i].ID] = &ready[i]
	}
	summaries := make([]model.VersionSummary, 0, len(ready))
	for i := range ready {
		summaries = append(summaries, summaryOf(&ready[i],
			selection.Default != nil && selection.Default.ID == ready[i].ID,
			selection.Latest != nil && selection.Latest.ID == ready[i].ID))
	}
	p := &Packument{
		Package:          pkg,
		Owner:            OwnerRef{ID: owner.ID, Username: owner.Username, DisplayName: owner.DisplayName},
		Visibility:       work.Visibility,
		Archived:         work.ArchivedAt != nil,
		Moderation:       model.WorkModerationView{State: work.ModerationState},
		DistTags:         distTags,
		DefaultVersionID: work.DefaultVersionID,
		Versions:         summaries,
		Origin:           OriginView{InstanceID: s.Cfg.InstanceID, Package: pkg},
		UpdatedAt:        work.UpdatedAt,
	}
	if selection.Latest != nil {
		if latest, ok := byID[selection.Latest.ID]; ok {
			p.LatestVersion = &model.LatestVersionView{ID: latest.ID, Semver: latest.Semver, Prerelease: latest.Prerelease}
		}
	}
	if selection.Default != nil {
		if def, ok := byID[selection.Default.ID]; ok {
			p.License = defaultJSON(def.License)
			p.Copyright = legaldoc.SanitizeCopyrightJSON(def.Copyright)
			p.LicenseConfirmation = def.LicenseConfirmation
			p.Source = def.PublicSourceMeta()
		}
	}
	return p, nil
}

// defaultJSON 兜底空 JSON，保证 packument 的 license/copyright 始终是对象。
func defaultJSON(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || string(raw) == "null" {
		return json.RawMessage(`{}`)
	}
	return raw
}

// loadVersions 读取作品全部版本并解码文件清单。
func (s *Service) loadVersions(ctx context.Context, workID string) ([]model.WorkVersion, *httpx.APIError) {
	versions, err := db.All[model.WorkVersion](ctx, s.Store,
		`select * from work_versions where work_id=$1 order by created_at`, workID)
	if err != nil {
		return nil, httpx.Err(http.StatusInternalServerError, "internal", "读取版本列表失败")
	}
	for i := range versions {
		versions[i].Decode()
	}
	return versions, nil
}

// loadVersionByID 读取单个版本（不校验可见性，由调用方负责）。
func (s *Service) loadVersionByID(ctx context.Context, workID, versionID string) (*model.WorkVersion, *httpx.APIError) {
	version, err := db.One[model.WorkVersion](ctx, s.Store,
		`select * from work_versions where id=$1 and work_id=$2`, versionID, workID)
	if err != nil {
		return nil, httpx.Err(http.StatusNotFound, workstate.CodeVersionNotFound, "版本不存在")
	}
	version.Decode()
	return version, nil
}

// versionFileName 返回 tarball 下载文件名（owner-slug-semver.tgz，避免路径分隔符）。
func versionFileName(pkg string, v *model.WorkVersion) string {
	safe := strings.TrimPrefix(pkg, "@")
	safe = strings.NewReplacer("/", "-", "\\", "-", " ", "-").Replace(safe)
	sem := canonicalSemver(v.Semver)
	name := fmt.Sprintf("%s-%s.tgz", safe, sem)
	if len(name) > 200 {
		name = name[len(name)-200:]
	}
	return name
}
