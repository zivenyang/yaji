package workstate

import (
	"fmt"
	"time"
)

// ---------- 作品三轴枚举 ----------

// 作品可见性，对应 works.visibility。
const (
	VisibilityPublic  = "public"
	VisibilityPrivate = "private"
)

// 作品治理状态，对应 works.moderation_state（设计 §4.9）。
const (
	ModerationClear     = "clear"
	ModerationTakenDown = "taken_down"
)

// 版本状态，对应 work_versions.status（设计 §4.2）。
const (
	VersionDraft       = "draft"
	VersionValidating  = "validating"
	VersionReady       = "ready"
	VersionPublished   = "published"
	VersionWithdrawn   = "withdrawn"
	VersionQuarantined = "quarantined"
)

// ---------- 错误码（设计 §5.4） ----------

const (
	// CodeWorkArchived 归档作品上的写操作（409）。
	CodeWorkArchived = "work_archived"
	// CodeWorkTakenDown 作品已下架；公开面按实例配置返回 410 或 404。
	CodeWorkTakenDown = "work_taken_down"
	// CodeWorkQuarantined 版本被隔离，不能预览/下载/发布（409）。
	CodeWorkQuarantined = "work_quarantined"
	// CodeNoStableVersion @latest 无正式版（404）。
	CodeNoStableVersion = "no_stable_version"
	// CodeNoPrerelease @next 无预发布（404）。
	CodeNoPrerelease = "no_prerelease"
	// CodeVersionNotFound 固定版本不存在/已撤回/隔离（404）；绝不回退。
	CodeVersionNotFound = "version_not_found"
	// CodeNoPublishedVersion 公开切换缺少至少一个已发布版本（409，设计 §3.3.1）。
	CodeNoPublishedVersion = "no_published_version"
	// CodeInvalidState 状态不允许该动作（409，沿用现有 invalid_state 约定）。
	CodeInvalidState = "invalid_state"
	// CodeForbidden 角色或所有权不允许（403）。
	CodeForbidden = "forbidden"
	// CodeNotFound 资源不存在，或私有资源对无权读者隐藏存在性（404）。
	CodeNotFound = "not_found"
	// CodeInvalid 参数或守卫层级不匹配（400）。
	CodeInvalid = "invalid"
)

const (
	statusForbidden = 403
	statusNotFound  = 404
	statusConflict  = 409
	statusGone      = 410
)

// Error 描述读/写守卫失败。Code 与设计 §5.4 的错误码一致，
// HTTPStatus 是建议的 HTTP 状态；api 层负责转成 httpx.APIError 并按实例配置调整。
type Error struct {
	Code       string
	HTTPStatus int
	Message    string
}

// Error 实现 error；带错误码前缀便于日志检索。
func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// Is 支持 errors.Is 按错误码比较，便于 api 层与测试断言。
func (e *Error) Is(target error) bool {
	other, ok := target.(*Error)
	return ok && e != nil && other != nil && e.Code == other.Code
}

func errArchived() *Error {
	return &Error{Code: CodeWorkArchived, HTTPStatus: statusConflict, Message: "作品已归档，不能执行该写操作；请先解档"}
}

func errTakenDown() *Error {
	return &Error{Code: CodeWorkTakenDown, HTTPStatus: statusGone, Message: "作品已下架"}
}

func errQuarantined() *Error {
	return &Error{Code: CodeWorkQuarantined, HTTPStatus: statusConflict, Message: "版本已被隔离，不能执行该操作"}
}

func errInvalidState(message string) *Error {
	return &Error{Code: CodeInvalidState, HTTPStatus: statusConflict, Message: message}
}

func errForbidden(message string) *Error {
	return &Error{Code: CodeForbidden, HTTPStatus: statusForbidden, Message: message}
}

func errNotFound() *Error {
	return &Error{Code: CodeNotFound, HTTPStatus: statusNotFound, Message: "资源不存在"}
}

func errInvalid(message string) *Error {
	return &Error{Code: CodeInvalid, HTTPStatus: 400, Message: message}
}

// ---------- 轻量输入结构体 ----------

// Work 是作品在治理逻辑中的轻量投影。
// Archived 对应 works.archived_at != nil；ModerationState 对应 works.moderation_state。
type Work struct {
	ID              string
	OwnerID         string
	Visibility      string
	Archived        bool
	ModerationState string
}

// IsOwner 报告 userID 是否为作品所有者；空 userID（匿名）永远不是所有者。
func (w Work) IsOwner(userID string) bool {
	return userID != "" && userID == w.OwnerID
}

// VersionRef 是版本在治理逻辑中的轻量投影，供读权限与指针选择共用。
// PublishedAt 对应 work_versions.published_at（未发布时为空）。
type VersionRef struct {
	ID          string
	WorkID      string
	Semver      string
	Status      string
	Prerelease  bool
	PublishedAt *time.Time
	// LicenseSource / LegalConflict / LegalNeedsConfirmation 是 P1-01 法务投影：
	// licenseSource=user 表示作者已确认；冲突/待确认版本对访客不可读。
	LicenseSource          string
	LegalConflict          bool
	LegalNeedsConfirmation bool
	LicenseConfidence      string
	// ScanBlocked 表示同步凭据扫描命中 block（P1-04），访客不可读。
	ScanBlocked bool
}

// Version 是 VersionRef 的别名：读守卫与指针选择使用同一投影，避免两份结构体漂移。
type Version = VersionRef

// Viewer 是读者视角：UserID 为空表示匿名访客；Admin 表示平台管理员。
type Viewer struct {
	UserID string
	Admin  bool
}

// GuestViewer 返回匿名访客视角。
func GuestViewer() Viewer { return Viewer{} }

// UserViewer 返回登录用户视角；userID 不能为空。
func UserViewer(userID string) Viewer { return Viewer{UserID: userID} }

// AdminViewer 返回平台管理员视角。
func AdminViewer(userID string) Viewer { return Viewer{UserID: userID, Admin: true} }

// IsAnonymous 报告是否为匿名访客。
func (v Viewer) IsAnonymous() bool { return v.UserID == "" }

// IsAdmin 报告是否具备管理员身份。
func (v Viewer) IsAdmin() bool { return v.Admin }

// IsOwner 报告该视角是否为作品所有者。
func (v Viewer) IsOwner(w Work) bool { return w.IsOwner(v.UserID) }

// ---------- 有效状态 ----------

// State 是作品三轴（visibility × archived × moderation）合成后的有效状态。
// 下架覆盖归档：归档作品被下架时按 taken_down 处理，恢复后回到原归档态（设计 §3.2）。
type State string

const (
	StatePublicActive    State = "public_active"
	StatePublicArchived  State = "public_archived"
	StatePublicTakenDown State = "public_taken_down"

	StatePrivateActive    State = "private_active"
	StatePrivateArchived  State = "private_archived"
	StatePrivateTakenDown State = "private_taken_down"
)

// EffectiveState 计算作品的有效状态。
//
// 未知 visibility 按 private 处理、未知 moderation_state 按 taken_down 处理（失败关闭），
// 避免把状态异常的作品误当成正常公开作品。
func EffectiveState(w Work) State {
	isPublic := w.Visibility == VisibilityPublic
	switch w.ModerationState {
	case "", ModerationClear:
		if w.Archived {
			if isPublic {
				return StatePublicArchived
			}
			return StatePrivateArchived
		}
		if isPublic {
			return StatePublicActive
		}
		return StatePrivateActive
	case ModerationTakenDown:
		if isPublic {
			return StatePublicTakenDown
		}
		return StatePrivateTakenDown
	default:
		// 未知治理状态失败关闭：按已下架处理。
		if isPublic {
			return StatePublicTakenDown
		}
		return StatePrivateTakenDown
	}
}

// IsPublic 报告有效状态是否保留公开可见性（下架状态仍记录原可见性）。
func (s State) IsPublic() bool {
	switch s {
	case StatePublicActive, StatePublicArchived, StatePublicTakenDown:
		return true
	default:
		return false
	}
}

// IsArchived 报告有效状态是否为归档态（下架覆盖归档，因此 taken_down 不算归档）。
func (s State) IsArchived() bool {
	return s == StatePublicArchived || s == StatePrivateArchived
}

// IsTakenDown 报告有效状态是否为下架态。
func (s State) IsTakenDown() bool {
	return s == StatePublicTakenDown || s == StatePrivateTakenDown
}

// IsReadOnly 报告作品内容是否只读：归档与下架都停止内容写操作（设计 §3.4、§3.5）。
func (s State) IsReadOnly() bool { return s.IsArchived() || s.IsTakenDown() }

// IsPublicVisible 报告作品是否可出现在发现流、搜索、用户空间等公开面。
func (s State) IsPublicVisible() bool { return s.IsPublic() && !s.IsTakenDown() }

// ---------- 读权限（设计 §3.2、§3.4、§3.5、§3.9） ----------

// CanReadWork 判断 viewer 能否读取作品（详情、文件清单等）。
//
// 公开且未下架的作品（含归档）所有人可读；下架作品：所有者与管理员可读（治理只读，
// 后台需查看版本/恢复/处理申诉，契约 §10.6）；私有作品仅所有者可读。
// 管理员不能借管理身份读取私有作品（break-glass 另计，§3.5.4）。
func CanReadWork(w Work, viewer Viewer) bool {
	switch EffectiveState(w) {
	case StatePublicActive, StatePublicArchived:
		return true
	case StatePublicTakenDown:
		return viewer.IsOwner(w) || viewer.IsAdmin()
	case StatePrivateActive, StatePrivateArchived, StatePrivateTakenDown:
		return viewer.IsOwner(w)
	default:
		return false
	}
}

// ReadError 返回作品读守卫错误：nil 表示可读。
//
// 公开作品被下架时，非 owner/非管理员返回 work_taken_down（410，实例可配置降级为 404）；
// 管理员治理只读放行（返回 nil）；私有作品对无权读者返回 not_found，不泄露存在性。
func ReadError(w Work, viewer Viewer) *Error {
	if CanReadWork(w, viewer) {
		return nil
	}
	if EffectiveState(w) == StatePublicTakenDown {
		return errTakenDown()
	}
	return errNotFound()
}

// CanReadVersion 判断 viewer 能否读取指定版本（文件清单、预览、下载）。
//
// 所有者可读自己作品的全部版本（含 draft/ready/withdrawn/quarantined，供 Studio 管理）；
// 其他读者只能读公开且未下架作品（含归档）的 published 版本，预发布已发布版本同样可读。
// 已撤回/隔离版本对非所有者不可见，固定链接返回 version_not_found，绝不回退。
//
// 实现上先做作品读权限判断：非所有者能读作品时有效状态必然是 public active/archived，
// 因此不会再单独放行下架作品。
func CanReadVersion(w Work, ver Version, viewer Viewer) bool {
	if !CanReadWork(w, viewer) {
		return false
	}
	if viewer.IsOwner(w) {
		return true
	}
	// R-01：非 owner/非治理读必须通过统一暴露资格（法务确认/扫描/发布状态）。
	// 管理员治理读仍可看元数据；作者确认后（licenseSource=user）由 Exposable 放行。
	if !viewer.IsAdmin() && !Exposable(w, ver) {
		return false
	}
	return ver.Status == VersionPublished
}

// VersionReadError 返回版本读守卫错误：nil 表示可读。
//
// 作品级不可读时透传作品错误；作品可读但版本不可读时统一返回 version_not_found，
// 避免泄露撤回/隔离等内部状态。
func VersionReadError(w Work, ver Version, viewer Viewer) *Error {
	if CanReadVersion(w, ver, viewer) {
		return nil
	}
	if err := ReadError(w, viewer); err != nil {
		return err
	}
	return &Error{Code: CodeVersionNotFound, HTTPStatus: statusNotFound, Message: "指定版本不可见"}
}
