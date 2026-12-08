// Package packages 提供按 `@owner/slug` 读取包元数据、解析版本引用与检查 slug
// 可用性的服务层。它只依赖数据库查询接口（Repository）与纯逻辑包
// packageid/semver，不感知 HTTP；handler 负责可见性、状态码与 JSON 形状。
//
// 设计依据：docs/artifact-registry.md §0（三层身份、引用解析、别名/墓碑）、
// docs/publish-model-redesign.md §3.3.5/§3.3.6 与 docs/api-contract.md §10.5。
package packages

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"yaji/internal/access"
	"yaji/internal/db"
	"yaji/internal/model"
	"yaji/internal/packageid"
)

// ErrNotFound 表示 owner 或包不存在。handler 统一映射 404，不泄露私有作品存在性。
var ErrNotFound = errors.New("packages: 包不存在")

// AliasTTL / TombstoneTTL 是包名生命周期统一期限（P1-09）：旧 slug 别名重定向与
// 删除作品后的墓碑期均为 90 天。writer（works handler）与读取侧应使用同一常量/时长。
const (
	AliasTTL     = 90 * 24 * time.Hour
	TombstoneTTL = 90 * 24 * time.Hour
)

// VersionError 是版本解析失败分类，Code 与 api-contract §10.5 的错误码一致。
type VersionError struct {
	Code string
}

const (
	// CodeNoStableVersion @latest 无正式版（§0.3）。
	CodeNoStableVersion = "no_stable_version"
	// CodeNoPrerelease @next 无预发布版本。
	CodeNoPrerelease = "no_prerelease"
	// CodeVersionNotFound 精确版本不存在、已撤回或隔离。
	CodeVersionNotFound = "version_not_found"
)

func (e *VersionError) Error() string {
	switch e.Code {
	case CodeNoStableVersion:
		return "包没有正式发布版本"
	case CodeNoPrerelease:
		return "包没有预发布版本"
	case CodeVersionNotFound:
		return "指定版本不存在"
	default:
		return "版本解析失败"
	}
}

// Redirect 表示旧 slug 命中别名，应重定向到 canonical 包（§0.4）。
type Redirect struct {
	Owner    string // canonical owner（username）
	Slug     string // canonical slug
	Selector string // 原请求的版本/标签选择器（packument 请求为空）
}

func (r *Redirect) Error() string {
	return fmt.Sprintf("packages: 旧包名重定向到 @%s/%s", r.Owner, r.Slug)
}

// TargetPath 返回 canonical 包解析路径（用于 HTTP 308 Location）。
func (r *Redirect) TargetPath() string {
	p := "/api/packages/" + r.Owner + "/" + r.Slug
	if r.Selector != "" {
		p += "/" + r.Selector
	}
	return p
}

// PackageName 返回 canonical `@owner/slug`。
func (r *Redirect) PackageName() string { return "@" + r.Owner + "/" + r.Slug }

// Owner 是包所有者的公开身份摘要。
type Owner struct {
	ID          string
	Username    string
	DisplayName string
}

func ownerFromUser(u *model.User) Owner {
	if u == nil {
		return Owner{}
	}
	return Owner{ID: u.ID, Username: u.Username, DisplayName: u.DisplayName}
}

// Packument 是 `GET /api/packages/{owner}/{slug}` 所需的领域数据。
//
// Versions 只含 published 版本（含预发布），按 SemVer 降序；
// DefaultVersion / LatestVersion 严格来自 works.default_version_id /
// works.latest_version_id 指针（不在此重算，§3.3.5）。
type Packument struct {
	Owner          Owner
	Work           *model.Work
	CanonicalSlug  string
	Versions       []model.WorkVersion
	DefaultVersion *model.WorkVersion
	LatestVersion  *model.WorkVersion
}

// Resolution 是 `GET /api/packages/{owner}/{slug}/{versionOrTag}` 的解析结果。
type Resolution struct {
	Owner         Owner
	Work          *model.Work
	CanonicalSlug string
	Version       *model.WorkVersion
	Selector      string
}

// Availability 是 slug 可用性检查结果。
type Availability struct {
	Requested   string   // 原始输入
	Slug        string   // 归一化/生成的 slug（与 normalized 相同）
	Available   bool     // 是否可直接使用
	Reserved    bool     // 是否命中平台保留名
	Taken       bool     // 是否被同 owner 现有作品/未过期别名/墓碑占用
	Tombstone   bool     // 是否命中已删除作品的墓碑期（90 天，P1-09）
	Generated   bool     // 输入不是合法 slug，是否由标题/名称自动生成
	Suggestions []string // 可用候选
	Reason      string   // 中文原因
}

// Tombstone 是已删除作品留下的 slug 占用事实（work_slug_tombstones，0010 迁移）。
// 接口只在 0010 部署后由 sqlRepository 返回；未部署时查询降级为空（可用性不受影响，
// 但墓碑语义需 0010 生效后完整）。
type Tombstone struct {
	Slug      string
	ExpiresAt time.Time
}

// tombstoneRepository 是可选 Repository 扩展：实现后 Availability 会把墓碑期内的
// slug 视为已占用。拆成可选接口避免影响既有测试替身/其他 Repository 实现。
type tombstoneRepository interface {
	TombstonesByOwner(ctx context.Context, ownerID string) ([]Tombstone, error)
}

// Alias 是旧 slug 到 canonical 作品的重定向事实。
type Alias struct {
	OldSlug        string
	WorkID         string
	CanonicalSlug  string
	CanonicalOwner string
}

// Repository 是 packages 服务需要的只读数据访问接口；生产实现见 sqlRepository，
// 测试可注入内存实现。所有方法找不到数据时返回 db.ErrNotFound。
type Repository interface {
	UserByUsername(ctx context.Context, username string) (*model.User, error)
	WorkByOwnerSlug(ctx context.Context, ownerID, slug string) (*model.Work, error)
	PublishedVersions(ctx context.Context, workID string) ([]model.WorkVersion, error)
	UnexpiredAliasByOwnerSlug(ctx context.Context, ownerID, slug string) (*Alias, error)
	SlugsByOwner(ctx context.Context, ownerID string) ([]string, error)
	UnexpiredAliasSlugsByOwner(ctx context.Context, ownerID string) ([]string, error)
}

// Service 是包读取/解析服务。
type Service struct {
	repo Repository
}

// New 使用数据库查询接口构造服务（*db.Store 满足 db.Queryer）。
func New(q db.Queryer) *Service { return &Service{repo: &sqlRepository{q: q}} }

// NewWithRepository 允许调用方注入自定义 Repository（测试/DI）。
func NewWithRepository(repo Repository) *Service { return &Service{repo: repo} }

// PackageByName 读取包元数据与已发布版本列表。owner/slug 大小写不敏感。
// 找不到包时若命中未过期别名返回 *Redirect，否则返回 ErrNotFound。
func (s *Service) PackageByName(ctx context.Context, owner, slug string) (*Packument, error) {
	ownerUser, err := s.owner(ctx, owner)
	if err != nil {
		return nil, err
	}
	work, err := s.repo.WorkByOwnerSlug(ctx, ownerUser.ID, slug)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, s.aliasRedirect(ctx, ownerUser, slug, "")
		}
		return nil, err
	}
	canonicalSlug, err := canonicalSlug(work)
	if err != nil {
		return nil, err
	}
	versions, err := s.repo.PublishedVersions(ctx, work.ID)
	if err != nil {
		return nil, err
	}
	versions = access.PublicExposableVersions(versions)
	return &Packument{
		Owner:          ownerFromUser(ownerUser),
		Work:           work,
		CanonicalSlug:  canonicalSlug,
		Versions:       versions,
		DefaultVersion: findVersionByID(versions, work.DefaultVersionID),
		LatestVersion:  findVersionByID(versions, work.LatestVersionID),
	}, nil
}

// Resolve 解析 `latest` / `next` / 精确 SemVer 到已发布版本。
// 找不到包时若命中未过期别名返回 *Redirect（Selector 保留原选择器）。
// Resolve 是 ResolvePackage + ResolveVersion 的便捷组合（既有调用方兼容）。
func (s *Service) Resolve(ctx context.Context, owner, slug, selector string) (*Resolution, error) {
	pres, err := s.ResolvePackage(ctx, owner, slug)
	if err != nil {
		var redirect *Redirect
		if errors.As(err, &redirect) {
			redirect.Selector = selector
		}
		return nil, err
	}
	version, err := s.ResolveVersion(ctx, pres.Work, selector)
	if err != nil {
		return nil, err
	}
	return &Resolution{
		Owner:         pres.Owner,
		Work:          pres.Work,
		CanonicalSlug: pres.CanonicalSlug,
		Version:       version,
		Selector:      selector,
	}, nil
}

// PackageResolution 只解析 owner + 作品（含未过期别名重定向），不解析版本。
// P1-13：HTTP handler 必须先用它做读权限/可见性守卫，再调用 ResolveVersion；
// 避免“先解析版本/别名再鉴权”造成私有作品或撤回版本存在性侧通道。
type PackageResolution struct {
	Owner         Owner
	Work          *model.Work
	CanonicalSlug string
}

// ResolvePackage 解析 owner 与作品；works 中找不到 slug 时尝试未过期别名并返回
// *Redirect（由 handler 在确认目标作品可读后写 308）。
func (s *Service) ResolvePackage(ctx context.Context, owner, slug string) (*PackageResolution, error) {
	ownerUser, err := s.owner(ctx, owner)
	if err != nil {
		return nil, err
	}
	work, err := s.repo.WorkByOwnerSlug(ctx, ownerUser.ID, slug)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, s.aliasRedirect(ctx, ownerUser, slug, "")
		}
		return nil, err
	}
	canonicalSlug, err := canonicalSlug(work)
	if err != nil {
		return nil, err
	}
	return &PackageResolution{Owner: ownerFromUser(ownerUser), Work: work, CanonicalSlug: canonicalSlug}, nil
}

// ResolveVersion 在作品的可发布版本中解析 latest/next/精确 SemVer（P0-04 严格匹配）。
// 调用方必须已完成作品读权限守卫（P1-13）。
func (s *Service) ResolveVersion(ctx context.Context, work *model.Work, selector string) (*model.WorkVersion, error) {
	versions, err := s.repo.PublishedVersions(ctx, work.ID)
	if err != nil {
		return nil, err
	}
	return SelectVersionForRef(access.PublicExposableVersions(versions), work.DefaultVersionID, selector)
}

// Availability 检查当前 owner 下 slug 是否可用并给出候选。
// 输入可以是合法 slug，也可以是中文标题（自动转拼音并标记 Generated）。
func (s *Service) Availability(ctx context.Context, owner, raw string) (*Availability, error) {
	ownerUser, err := s.owner(ctx, owner)
	if err != nil {
		return nil, err
	}
	workSlugs, err := s.repo.SlugsByOwner(ctx, ownerUser.ID)
	if err != nil {
		return nil, err
	}
	aliasSlugs, err := s.repo.UnexpiredAliasSlugsByOwner(ctx, ownerUser.ID)
	if err != nil {
		return nil, err
	}
	var tombstones []Tombstone
	if tr, ok := s.repo.(tombstoneRepository); ok {
		tombstones, err = tr.TombstonesByOwner(ctx, ownerUser.ID)
		if err != nil {
			return nil, err
		}
	}
	taken := make([]string, 0, len(workSlugs)+len(aliasSlugs)+len(tombstones))
	taken = append(taken, workSlugs...)
	taken = append(taken, aliasSlugs...)
	tombstoneSet := make(map[string]struct{}, len(tombstones))
	for _, ts := range tombstones {
		if slug := strings.ToLower(strings.TrimSpace(ts.Slug)); slug != "" {
			taken = append(taken, slug)
			tombstoneSet[slug] = struct{}{}
		}
	}
	avail, err := packageid.CheckAvailability(raw, packageid.DedupOptions{Taken: taken})
	if err != nil {
		return nil, err
	}
	_, hitTombstone := tombstoneSet[strings.ToLower(avail.Slug)]
	return &Availability{
		Requested:   raw,
		Slug:        avail.Slug,
		Available:   avail.Available,
		Reserved:    avail.Reserved,
		Taken:       avail.Taken,
		Tombstone:   hitTombstone,
		Generated:   avail.Generated,
		Suggestions: avail.Suggestions,
		Reason:      availabilityReason(avail, hitTombstone),
	}, nil
}

func availabilityReason(avail packageid.Availability, tombstone bool) string {
	switch {
	case avail.Reserved:
		return "slug 是平台保留名，不分配给用户包"
	case tombstone:
		return "slug 属于已删除作品的墓碑期（90 天），暂不可复用"
	case avail.Taken:
		return "同 owner 下已被现有作品或旧包名占用"
	case avail.Available:
		return "slug 可用"
	default:
		return "slug 不可用"
	}
}

// owner 按 username 查找用户；找不到返回 ErrNotFound（不区分用户不存在与包不存在）。
func (s *Service) owner(ctx context.Context, username string) (*model.User, error) {
	username = strings.TrimSpace(username)
	if username == "" {
		return nil, ErrNotFound
	}
	user, err := s.repo.UserByUsername(ctx, username)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return user, nil
}

// aliasRedirect 查询旧 slug 别名；没有未过期别名时返回 ErrNotFound。
func (s *Service) aliasRedirect(ctx context.Context, owner *model.User, slug, selector string) error {
	alias, err := s.repo.UnexpiredAliasByOwnerSlug(ctx, owner.ID, slug)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return ErrNotFound
		}
		return err
	}
	if alias == nil || alias.CanonicalSlug == "" {
		return ErrNotFound
	}
	canonicalOwner := strings.TrimSpace(alias.CanonicalOwner)
	if canonicalOwner == "" {
		canonicalOwner = owner.Username
	}
	return &Redirect{Owner: canonicalOwner, Slug: alias.CanonicalSlug, Selector: selector}
}

func canonicalSlug(work *model.Work) (string, error) {
	if work == nil || work.Slug == nil || strings.TrimSpace(*work.Slug) == "" {
		return "", ErrNotFound
	}
	return strings.TrimSpace(*work.Slug), nil
}

// findVersionByID 在已发布版本列表中按指针查找；指针为空或悬空时返回 nil（不重算）。
func findVersionByID(versions []model.WorkVersion, id *string) *model.WorkVersion {
	if id == nil || *id == "" {
		return nil
	}
	for i := range versions {
		if versions[i].ID == *id {
			return &versions[i]
		}
	}
	return nil
}
