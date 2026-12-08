// Package policy 是横切策略内核（architecture/policy-kernel.md）。
//
// 纯包：只依赖领域规则库（workstate / versionpipe），不依赖 HTTP/DB/model。
// 所有入口（works、packages、registry、preview、transfers、MCP、admin）必须通过
// Evaluate 获取：元数据可读、字节可取、预览可取、写动作是否允许、缓存/Vary、
// 是否含特权字段、版本是否可公开暴露。handler 不得自行比较 visibility/moderation
// 做授权，也不得自行拼 Cache-Control。运行时身份/行 → 事实的适配统一在
// internal/access，本包不依赖 auth/model/HTTP/DB。
package policy

import (
	"strings"

	"yaji/internal/versionpipe"
	"yaji/internal/workstate"
)

// Viewer 是请求者视角。Anonymous=true 表示完全匿名（不携带任何凭证）；
// 缓存只有匿名且无特权字段时允许公共短缓存。
type Viewer struct {
	UserID    string
	Role      string // user / admin / agent
	Scopes    []string
	Anonymous bool
}

// GuestViewer 返回完全匿名视角。
func GuestViewer() Viewer { return Viewer{Anonymous: true} }

// UserViewer 返回已登录用户视角（可带 OAuth scopes）。
func UserViewer(userID string, scopes []string) Viewer {
	return Viewer{UserID: userID, Role: "user", Scopes: scopes}
}

// AdminViewer 返回平台管理员视角。
func AdminViewer(userID string, scopes []string) Viewer {
	return Viewer{UserID: userID, Role: "admin", Scopes: scopes}
}

// HasScope 报告 viewer 是否具备指定 scope（管理员角色不自动获得 admin scope）。
func (v Viewer) HasScope(scope string) bool {
	for _, s := range v.Scopes {
		if s == scope {
			return true
		}
	}
	return false
}

// IsAdmin 报告是否为平台管理员角色。
func (v Viewer) IsAdmin() bool { return !v.Anonymous && v.Role == "admin" }

// IsOwner 报告 viewer 是否为作品所有者。
func (v Viewer) IsOwner(w WorkFacts) bool {
	return !v.Anonymous && v.UserID != "" && v.UserID == w.OwnerID
}

// WorkFacts 是作品策略事实（由各入口从 DB/行投影构造，不含行为）。
type WorkFacts struct {
	ID            string
	OwnerID       string
	Visibility    string
	Moderation    string
	Archived      bool
	AllowDownload bool
	AllowFork     bool
	// IssuesEnabled / IssuesVisibility 对应 works.issues_enabled / works.issues_visibility
	//（P2 §4）。WorkFactsFrom 采用安全缺省：启用、internal（不公开），由 issue 入口用
	// WorkFactsForIssues 覆盖为真实列值，避免漏传时把内部 Issue 误当公开。
	IssuesEnabled    bool
	IssuesVisibility string
}

// VersionFacts 是版本策略事实；暴露相关字段必须由 versionpipe.ExposureFactsFromVersion
// 解析 legal_detection/scan 后填充（唯一规则源）。
type VersionFacts struct {
	ID                string
	Status            string
	LicenseSource     string
	LegalConflict     bool
	LegalNeeds        bool
	LicenseConfidence string
	ScanBlocked       bool
	HasDist           bool
}

// WorkFactsFrom 是各入口的通用构造 helper（参数均为原始列值）。
//
// P2 §4：签名保持不变；IssuesEnabled 默认 true、IssuesVisibility 默认 internal
// （安全默认）。issue 入口必须再用 WorkFactsForIssues 覆盖真实的作品设置。
func WorkFactsFrom(id, ownerID, visibility, moderation string, archived, allowDownload, allowFork bool) WorkFacts {
	return WorkFacts{ID: id, OwnerID: ownerID, Visibility: visibility, Moderation: moderation,
		Archived: archived, AllowDownload: allowDownload, AllowFork: allowFork,
		IssuesEnabled: true, IssuesVisibility: IssuesVisibilityInternal}
}

// VersionFactsFrom 用 versionpipe.ExposureFactsFromVersion 解析法务/扫描事实，
// 避免入口各自手写 JSON 解析。
func VersionFactsFrom(id, status, licenseSource string, legalDetection, scanFindings []byte, scanState string, hasDist bool) VersionFacts {
	f := versionpipe.ExposureFactsFromVersion(status, licenseSource, legalDetection, scanFindings, scanState)
	return VersionFacts{
		ID: id, Status: status, LicenseSource: licenseSource,
		LegalConflict: f.LegalConflict, LegalNeeds: f.LegalNeedsConfirmation,
		LicenseConfidence: f.LicenseConfidence, ScanBlocked: f.ScanBlocked, HasDist: hasDist,
	}
}

// Action 是策略动作。
type Action string

const (
	ActionReadMetadata    Action = "read_metadata"
	ActionReadBytes       Action = "read_bytes"
	ActionReadBytesTicket Action = "read_bytes_ticket"
	ActionPreview         Action = "preview"
	ActionWritePublish    Action = "write_publish"
	ActionWriteGovernance Action = "write_governance"
	ActionWriteSocial     Action = "write_social"
	ActionAdminRead       Action = "admin_read"
)

// CachePolicy 是响应的 Cache-Control 结论；只有本包可以产生。
type CachePolicy string

const (
	CachePublic30s CachePolicy = "public, max-age=30, must-revalidate"
	// CachePublicDist 用于 Registry 等公开 manifest/分发（lead 裁决 30s）。
	CachePublicDist CachePolicy = "public, max-age=30, must-revalidate"
	// CachePublicPackageDist 用于 /api/packages 固定版 dist（lead 裁决 60s）。
	CachePublicPackageDist CachePolicy = "public, max-age=60, must-revalidate"
	// CachePublicStale 用于只读镜像 origin 不可达时的 stale 表示：允许共享缓存但必须立即重验。
	CachePublicStale    CachePolicy = "public, max-age=0, must-revalidate"
	CachePrivateNoStore CachePolicy = "private, no-store"
)

// VaryIdentity 是所有按身份/凭证裁剪响应的 Vary 值。
const VaryIdentity = "Cookie, Authorization"

// Decision 是策略结论；API 层只映射 HTTP 状态与写头，不再二次判断授权。
type Decision struct {
	Allowed         bool
	ErrorCode       string
	HTTPStatus      int
	Message         string
	Cache           CachePolicy
	Vary            string
	Privileged      bool
	ExposeVersion   bool
	DistributeBytes bool
}

const (
	codeForbidden        = "forbidden"
	codeNotFound         = "not_found"
	codeWorkArchived     = "work_archived"
	codeWorkTakenDown    = "work_taken_down"
	codeWorkQuarantined  = "work_quarantined"
	codeVersionNotFound  = "version_not_found"
	codeDownloadDisabled = "download_disabled"
	codeInvalidState     = "invalid_state"
)

func allowed(privileged, expose, distribute bool) Decision {
	d := Decision{Allowed: true, Cache: CachePrivateNoStore, Vary: VaryIdentity,
		Privileged: privileged, ExposeVersion: expose, DistributeBytes: distribute}
	if !privileged {
		// 完全匿名的公开表示可公共短缓存；分发字节另由调用动作决定 TTL。
		d.Cache = CachePublic30s
		if distribute {
			d.Cache = CachePublicDist
		}
		d.Vary = ""
	}
	return d
}

func deny(code string, status int, message string) Decision {
	return Decision{Allowed: false, ErrorCode: code, HTTPStatus: status, Message: message,
		Cache: CachePrivateNoStore, Vary: VaryIdentity}
}

func asWork(w WorkFacts) workstate.Work {
	return workstate.Work{ID: w.ID, OwnerID: w.OwnerID, Visibility: w.Visibility,
		Archived: w.Archived, ModerationState: w.Moderation}
}

func asViewer(v Viewer) workstate.Viewer {
	if v.Anonymous {
		return workstate.GuestViewer()
	}
	if v.IsAdmin() {
		return workstate.AdminViewer(v.UserID)
	}
	return workstate.UserViewer(v.UserID)
}

func asVersion(ver *VersionFacts) workstate.VersionRef {
	if ver == nil {
		return workstate.VersionRef{}
	}
	return workstate.VersionRef{ID: ver.ID, Status: ver.Status, LicenseSource: ver.LicenseSource,
		LegalConflict: ver.LegalConflict, LegalNeedsConfirmation: ver.LegalNeeds,
		LicenseConfidence: ver.LicenseConfidence, ScanBlocked: ver.ScanBlocked}
}

// privilegedFor 返回响应是否含 owner/admin/凭证特权字段。
func privilegedFor(v Viewer, ver *VersionFacts) bool {
	if !v.Anonymous {
		return true // 登录用户可能带 liked/bookmarked/capabilities/未发布版本等个性化字段
	}
	return false
}

// Evaluate 是唯一策略入口。ver 为 nil 表示只判作品级动作；write_* 动作不依赖 ver。
func Evaluate(v Viewer, w WorkFacts, ver *VersionFacts, action Action) Decision {
	work := asWork(w)
	viewer := asViewer(v)
	switch action {
	case ActionReadMetadata:
		if ver != nil {
			return EvaluateVersionRead(v, w, *ver)
		}
		return evaluateMetadata(v, work, viewer, nil)
	case ActionReadBytes:
		if ver == nil {
			return deny(codeVersionNotFound, 404, "指定版本不可见")
		}
		return evaluateBytesWithAllow(v, w, *ver)
	case ActionReadBytesTicket:
		if ver == nil {
			return deny(codeVersionNotFound, 404, "指定版本不可见")
		}
		return evaluateBytesTicket(v, w, *ver)
	case ActionPreview:
		return evaluatePreview(v, work, viewer, ver)
	case ActionAdminRead:
		return evaluateAdminRead(v, work, viewer, ver)
	case ActionReadAnalytics:
		return EvaluateWorkAnalytics(v, w)
	case ActionWritePublish:
		return evaluateWritePublish(v, work, viewer)
	case ActionWriteGovernance:
		return evaluateWriteGovernance(v, work, viewer, ver)
	case ActionWriteSocial:
		return evaluateWriteSocial(v, work, viewer)
	default:
		return deny(codeInvalidState, 400, "未知策略动作")
	}
}

func evaluateMetadata(v Viewer, work workstate.Work, viewer workstate.Viewer, ver *VersionFacts) Decision {
	if err := workstate.ReadError(work, viewer); err != nil {
		return fromWorkError(err)
	}
	privileged := privilegedFor(v, ver)
	expose := false
	if ver != nil {
		vr := asVersion(ver)
		expose = versionpipe.PubliclyExposable(versionpipe.PublicExposureFacts{
			Status: vr.Status, LicenseSource: vr.LicenseSource, LegalConflict: vr.LegalConflict,
			LegalNeedsConfirmation: vr.LegalNeedsConfirmation, LicenseConfidence: vr.LicenseConfidence,
			ScanBlocked: vr.ScanBlocked,
		})
		if expose {
			// 对外暴露的版本对普通读者必须可读；owner/admin 治理读允许未发布/未确认。
			if !viewer.IsOwner(work) && !viewer.IsAdmin() && !workstate.CanReadVersion(work, vr, viewer) {
				return deny(codeVersionNotFound, 404, "指定版本不可见")
			}
		} else if ver.Status == workstate.VersionQuarantined && (viewer.IsOwner(work) || viewer.IsAdmin()) {
			return deny(codeWorkQuarantined, 409, "版本已被隔离")
		} else if !viewer.IsOwner(work) && !viewer.IsAdmin() {
			if ver.Status == workstate.VersionWithdrawn || ver.Status == workstate.VersionReady || ver.Status == workstate.VersionDraft {
				return deny(codeVersionNotFound, 404, "指定版本不可见")
			}
			return deny(codeVersionNotFound, 404, "指定版本不可见")
		}
	}
	return allowed(privileged, expose, false)
}

func evaluatePreview(v Viewer, work workstate.Work, viewer workstate.Viewer, ver *VersionFacts) Decision {
	if ver == nil {
		return deny(codeVersionNotFound, 404, "指定版本不可见")
	}
	if err := workstate.CanPreview(work, asVersion(ver), viewer); err != nil {
		return fromWorkError(err)
	}
	privileged := privilegedFor(v, ver)
	return allowed(privileged, true, false)
}

func evaluateAdminRead(v Viewer, work workstate.Work, viewer workstate.Viewer, ver *VersionFacts) Decision {
	if !v.IsAdmin() || !v.HasScope("yaji:admin") {
		return deny(codeForbidden, 403, "需要管理员权限")
	}
	// 管理员治理读只允许公开/已下架（曾公开）作品元数据；从未公开 private 一律 404。
	// 响应恒 private,no-store；私有仅 owner 可读。
	if !workstate.EffectiveState(work).IsPublic() {
		return deny(codeNotFound, 404, "资源不存在")
	}
	privileged := true
	expose := false
	if ver != nil {
		expose = versionpipe.PubliclyExposable(versionpipe.PublicExposureFacts{
			Status: ver.Status, LicenseSource: ver.LicenseSource, LegalConflict: ver.LegalConflict,
			LegalNeedsConfirmation: ver.LegalNeeds, LicenseConfidence: ver.LicenseConfidence, ScanBlocked: ver.ScanBlocked,
		})
	}
	return allowed(privileged, expose, false)
}

func evaluateWritePublish(v Viewer, work workstate.Work, viewer workstate.Viewer) Decision {
	if v.Anonymous {
		return deny(codeForbidden, 401, "需要登录后操作")
	}
	if !v.HasScope("yaji:publish") {
		return deny(codeForbidden, 403, "缺少 yaji:publish scope")
	}
	if !viewer.IsOwner(work) {
		return deny(codeForbidden, 403, "只有作品所有者可以执行该写操作")
	}
	state := workstate.EffectiveState(work)
	if state.IsTakenDown() {
		return deny(codeWorkTakenDown, 410, "作品已下架")
	}
	if state.IsArchived() {
		return deny(codeWorkArchived, 409, "作品已归档，不能执行该写操作；请先解档")
	}
	return allowed(true, false, false)
}

func evaluateWriteGovernance(v Viewer, work workstate.Work, viewer workstate.Viewer, ver *VersionFacts) Decision {
	if !v.IsAdmin() || !v.HasScope("yaji:admin") {
		return deny(codeForbidden, 403, "需要管理员权限")
	}
	return allowed(true, false, false)
}

func evaluateWriteSocial(v Viewer, work workstate.Work, viewer workstate.Viewer) Decision {
	if v.Anonymous {
		return deny(codeForbidden, 401, "需要登录后操作")
	}
	if !v.HasScope("yaji:social") && !v.HasScope("yaji:feedback") {
		return deny(codeForbidden, 403, "缺少 yaji:social/yaji:feedback scope")
	}
	if err := workstate.ReadError(work, viewer); err != nil {
		return fromWorkError(err)
	}
	return allowed(true, false, false)
}

func fromWorkError(err *workstate.Error) Decision {
	if err == nil {
		return allowed(true, false, false)
	}
	return deny(err.Code, err.HTTPStatus, err.Message)
}

// EvaluateWork 是只判作品级动作的便捷封装。
func EvaluateWork(v Viewer, w WorkFacts, action Action) Decision {
	return Evaluate(v, w, nil, action)
}

// EvaluateVersion 是版本级动作的便捷封装。
func EvaluateVersion(v Viewer, w WorkFacts, ver VersionFacts, action Action) Decision {
	return Evaluate(v, w, &ver, action)
}

// EvaluateBytes / EvaluatePreview 提供入口特化封装（work.AllowDownload 参与字节判定）。
func EvaluateBytes(v Viewer, w WorkFacts, ver VersionFacts) Decision {
	return evaluateBytesWithAllow(v, w, ver)
}

func evaluateBytesWithAllow(v Viewer, w WorkFacts, ver VersionFacts) Decision {
	work := asWork(w)
	viewer := asViewer(v)
	if ver.ID == "" {
		return deny(codeVersionNotFound, 404, "指定版本不可见")
	}
	vr := asVersion(&ver)
	if err := workstate.CanDistribute(work, vr, viewer, w.AllowDownload); err != nil {
		return fromWorkError(err)
	}
	privileged := privilegedFor(v, &ver)
	return allowed(privileged, true, true)
}

func EvaluatePreview(v Viewer, w WorkFacts, ver VersionFacts) Decision {
	work := asWork(w)
	viewer := asViewer(v)
	vr := asVersion(&ver)
	if err := workstate.CanPreview(work, vr, viewer); err != nil {
		return fromWorkError(err)
	}
	// 预览是 capability（票据）响应：必须 private,no-store，不能因匿名而公共缓存。
	d := allowed(true, true, false)
	d.Cache = CachePrivateNoStore
	d.Vary = VaryIdentity
	return d
}

// evaluateBytesTicket 是下载票据 capability URL 的字节判定：授权同 ReadBytes，
// 但缓存恒为 private,no-store（凭证 URL 不得进入共享缓存）。
func evaluateBytesTicket(v Viewer, w WorkFacts, ver VersionFacts) Decision {
	d := evaluateBytesWithAllow(v, w, ver)
	if !d.Allowed {
		return d
	}
	d.Cache = CachePrivateNoStore
	d.Vary = VaryIdentity
	return d
}

// MetadataCacheControl 返回 handler 应写入的 Cache-Control（空表示不缓存头）。
func MetadataCacheControl(d Decision) string { return string(d.Cache) }

// VaryHeader 返回 handler 应写入的 Vary（空表示匿名公共响应无需 Vary）。
func VaryHeader(d Decision) string { return d.Vary }

// NormalizeScopes 去掉空 scope，供入口构造 Viewer。
func NormalizeScopes(scopes []string) []string {
	out := make([]string, 0, len(scopes))
	for _, s := range scopes {
		if strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return out
}

// ---------- 领域细粒度守卫（policy 是唯一调用 workstate *Can*/*Guard* 的地方） ----------

// ExposeVersion 报告公开表示中该版本是否可暴露（工作公开可见 + 版本暴露规则）。
func ExposeVersion(w WorkFacts, ver VersionFacts) bool {
	if !workstate.EffectiveState(asWork(w)).IsPublicVisible() {
		return false
	}
	return versionpipe.PubliclyExposable(versionpipe.PublicExposureFacts{
		Status: ver.Status, LicenseSource: ver.LicenseSource, LegalConflict: ver.LegalConflict,
		LegalNeedsConfirmation: ver.LegalNeeds, LicenseConfidence: ver.LicenseConfidence, ScanBlocked: ver.ScanBlocked,
	})
}

// EvaluateVersionRead 判版本级元数据读取（works 固定版/列表/包 API 共用）：
// 作品级可读 + 版本可读（owner/admin 治理读可看未确认/未发布；公开读者需 ExposeVersion）。
func EvaluateVersionRead(v Viewer, w WorkFacts, ver VersionFacts) Decision {
	work := asWork(w)
	viewer := asViewer(v)
	if err := workstate.ReadError(work, viewer); err != nil {
		return fromWorkError(err)
	}
	vr := asVersion(&ver)
	expose := ExposeVersion(w, ver)
	privileged := privilegedFor(v, &ver)
	if expose {
		if !viewer.IsOwner(work) && !viewer.IsAdmin() && !workstate.CanReadVersion(work, vr, viewer) {
			return deny(codeVersionNotFound, 404, "指定版本不可见")
		}
		return allowed(privileged, true, false)
	}
	if viewer.IsOwner(work) || viewer.IsAdmin() {
		// owner/admin 治理读可读任意状态版本元数据（隔离/撤回/未发布），响应 private,no-store；
		// 隔离只限制分发/预览/发布，不限制元数据修复路径。
		return allowed(true, false, false)
	}
	if ver.Status == workstate.VersionQuarantined {
		return deny(codeVersionNotFound, 404, "指定版本不可见")
	}
	return deny(codeVersionNotFound, 404, "指定版本不可见")
}

// EvaluateDomainWorkWrite 组合通用写授权（角色/生命周期）与 workstate 的细粒度动作状态机。
func EvaluateDomainWorkWrite(v Viewer, w WorkFacts, action workstate.Action) Decision {
	generic := evaluateDomainAuthorized(v, w)
	if !generic.Allowed {
		return generic
	}
	if err := workstate.GuardWorkAction(asWork(w), action, asViewer(v)); err != nil {
		return fromWorkError(err)
	}
	return allowed(true, false, false)
}

// EvaluateDomainVersionWrite 组合版本写授权与 workstate 的版本状态机。
func EvaluateDomainVersionWrite(v Viewer, w WorkFacts, ver VersionFacts, action workstate.Action) Decision {
	generic := evaluateDomainAuthorized(v, w)
	if !generic.Allowed {
		return generic
	}
	if err := workstate.GuardVersionAction(asWork(w), asVersion(&ver), action, asViewer(v)); err != nil {
		return fromWorkError(err)
	}
	return allowed(true, false, false)
}

// evaluateDomainAuthorized 只做登录+owner+生命周期检查（scope 已由 API requireScope 校验），
// 供已通过 scope 中间件的细粒度动作状态机包装使用。
func evaluateDomainAuthorized(v Viewer, w WorkFacts) Decision {
	work := asWork(w)
	viewer := asViewer(v)
	if v.Anonymous {
		return deny(codeForbidden, 401, "需要登录后操作")
	}
	if !viewer.IsOwner(work) {
		return deny(codeForbidden, 403, "只有作品所有者可以执行该写操作")
	}
	// 归档/下架等生命周期由 workstate.Guard*Action 的细粒度动作状态机判断
	//（delete/unarchive/appeal 等对归档有例外），这里只做身份授权。
	return allowed(true, false, false)
}

// CacheForList 返回列表响应缓存策略：匿名公开列表短缓存；任何登录/凭证响应禁止共享缓存。
func CacheForList(v Viewer) Decision {
	d := allowed(privilegedFor(v, nil), false, false)
	if v.Anonymous {
		d.Cache = CachePublic30s
		d.Vary = ""
	} else {
		d.Cache = CachePrivateNoStore
	}
	return d
}

// EvaluateAdminWrite 管理员治理写动作：角色 + yaji:admin scope + workstate 动作状态机。
func EvaluateAdminWrite(v Viewer, w WorkFacts, ver *VersionFacts, action workstate.Action) Decision {
	if !v.IsAdmin() || !v.HasScope("yaji:admin") {
		return deny(codeForbidden, 403, "需要管理员权限")
	}
	work := asWork(w)
	var err *workstate.Error
	if ver != nil {
		err = workstate.GuardVersionAction(work, asVersion(ver), action, asViewer(v))
	} else {
		err = workstate.GuardWorkAction(work, action, asViewer(v))
	}
	if err != nil {
		return fromWorkError(err)
	}
	return allowed(true, false, false)
}

// EvaluateBytesPackage 是 /api/packages 固定版 dist 的字节判定：授权同 ReadBytes，
// 匿名公开响应 60s，凭证/拒绝 private,no-store。
func EvaluateBytesPackage(v Viewer, w WorkFacts, ver VersionFacts) Decision {
	d := evaluateBytesWithAllow(v, w, ver)
	if !d.Allowed {
		return d
	}
	// 包固定版 dist 是同一份不可变字节，不含身份/特权字段：无论匿名还是登录/Agent，
	// 都允许公共 60s 短缓存（可重验），避免“登录用户看到 private 缓存”的入口差。
	d.Cache = CachePublicPackageDist
	d.Vary = ""
	return d
}

// EvaluatePackageVersionRead 是 /api/packages/{owner}/{slug}/{version} 的公开包解析判定。
//
// 与 works 固定版不同：包 API 是公开面，不提供 owner/admin 治理读——即使 owner/admin
// 也只能读取“公开未下架作品 + 可公开暴露版本”；其余统一 version_not_found/work_taken_down。
// 缓存按表示裁剪：匿名 public, max-age=30；登录/凭证 private, no-store + Vary。
func EvaluatePackageVersionRead(v Viewer, w WorkFacts, ver VersionFacts) Decision {
	d := EvaluateVersionRead(v, w, ver)
	if !d.Allowed {
		return d
	}
	if !d.ExposeVersion {
		return deny(codeVersionNotFound, 404, "指定版本不可见")
	}
	// 版本已确认可公开暴露：重新按包 API 的表示裁剪缓存。
	d.Cache = CachePrivateNoStore
	d.Vary = VaryIdentity
	d.Privileged = true
	if v.Anonymous {
		d.Cache = CachePublic30s
		d.Vary = ""
		d.Privileged = false
	}
	return d
}

// EvaluateBytesTicket 是 capability 下载票据 URL 的字节判定（与 ReadBytes 同授权，
// 缓存恒 private,no-store）。
func EvaluateBytesTicket(v Viewer, w WorkFacts, ver VersionFacts) Decision {
	return evaluateBytesTicket(v, w, ver)
}

// TicketVisibility 规范化票据签发时记录的可见性（仅数据分类，非授权）：
// 只有 public 原样保留，其余一律 private。授权由 Evaluate* 决定。
func TicketVisibility(visibility string) string {
	if visibility == workstate.VisibilityPublic {
		return workstate.VisibilityPublic
	}
	return workstate.VisibilityPrivate
}

// PrivateTicketBindingRequired 报告票据是否必须校验签发时的会话/令牌绑定：
// 私有可见性票据需要绑定；公开 capability 票据不绑定签发者。
func PrivateTicketBindingRequired(issuedVisibility string) bool {
	return issuedVisibility == workstate.VisibilityPrivate
}
