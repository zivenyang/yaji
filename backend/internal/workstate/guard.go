package workstate

import "fmt"

// Action 是需要守卫的写操作。作品级动作与版本级动作分开：
// 作品级动作用 GuardWorkAction，版本级动作用 GuardVersionAction。
type Action string

// 作品级动作。
const (
	// ActionEditWork 修改标题/简介/标签/设置（仅所有者；归档或下架后停止）。
	ActionEditWork Action = "work.edit"
	// ActionChangeVisibility 转公开/转私有（仅所有者；归档或下架后停止）。
	ActionChangeVisibility Action = "work.change_visibility"
	// ActionArchiveWork 归档作品（仅所有者；重复归档返回 work_archived）。
	ActionArchiveWork Action = "work.archive"
	// ActionUnarchiveWork 解档作品（仅所有者，且必须已归档）。
	ActionUnarchiveWork Action = "work.unarchive"
	// ActionDeleteWork 删除作品（所有者；归档/下架后仍允许）。
	ActionDeleteWork Action = "work.delete"
	// ActionCreateVersion 创建版本（仅所有者；归档或下架后停止）。
	ActionCreateVersion Action = "version.create"
	// ActionCreateIssue 新建 Issue（登录用户；归档或下架后停止，设计 §3.4）。
	ActionCreateIssue Action = "issue.create"
	// ActionCommentIssue 评论 Issue（登录用户；归档或下架后停止，设计 §3.4）。
	ActionCommentIssue Action = "issue.comment"
	// ActionAppealWork 提交下架申诉（所有者；仅下架后可申诉）。
	ActionAppealWork Action = "work.appeal"
	// ActionAdminTakedownWork 管理员下架作品（平台强制动作，覆盖归档）。
	ActionAdminTakedownWork Action = "admin.work.takedown"
	// ActionAdminRestoreWork 管理员恢复作品（必须处于下架态）。
	ActionAdminRestoreWork Action = "admin.work.restore"
)

// 版本级动作。
const (
	// ActionPublishVersion 发布版本（仅所有者，且版本必须 ready）。
	ActionPublishVersion Action = "version.publish"
	// ActionWithdrawVersion 撤回版本（仅所有者，且版本必须 published）。
	ActionWithdrawVersion Action = "version.withdraw"
	// ActionAdminQuarantineVersion 管理员隔离单版（平台强制动作）。
	ActionAdminQuarantineVersion Action = "admin.version.quarantine"
	// ActionAdminRestoreVersion 管理员恢复单版（隔离/撤回版本，设计 §3.5.2）。
	ActionAdminRestoreVersion Action = "admin.version.restore"
)

// actionKind 决定动作需要的角色。
type actionKind int

const (
	kindOwner  actionKind = iota // 必须为作品所有者
	kindAdmin                    // 必须为平台管理员
	kindMember                   // 任意登录用户
)

var workActionKinds = map[Action]actionKind{
	ActionEditWork:          kindOwner,
	ActionChangeVisibility:  kindOwner,
	ActionArchiveWork:       kindOwner,
	ActionUnarchiveWork:     kindOwner,
	ActionDeleteWork:        kindOwner,
	ActionCreateVersion:     kindOwner,
	ActionCreateIssue:       kindMember,
	ActionCommentIssue:      kindMember,
	ActionAppealWork:        kindOwner,
	ActionAdminTakedownWork: kindAdmin,
	ActionAdminRestoreWork:  kindAdmin,
}

var versionActionKinds = map[Action]actionKind{
	ActionPublishVersion:         kindOwner,
	ActionWithdrawVersion:        kindOwner,
	ActionAdminQuarantineVersion: kindAdmin,
	ActionAdminRestoreVersion:    kindAdmin,
}

// checkRole 按动作类型校验角色/所有权；返回 nil 表示通过。
func checkRole(w Work, kind actionKind, viewer Viewer) *Error {
	switch kind {
	case kindOwner:
		if !viewer.IsOwner(w) {
			return errForbidden("只有作品所有者可以执行该操作")
		}
	case kindAdmin:
		if !viewer.IsAdmin() {
			return errForbidden("需要管理员权限")
		}
	case kindMember:
		if viewer.IsAnonymous() {
			return errForbidden("需要登录")
		}
	}
	return nil
}

// GuardWorkAction 守卫作品级写操作，返回 nil 表示允许。
//
// 规则（设计 §3.4、§3.5）：
//   - 角色：所有者动作要求所有者；治理动作要求管理员；Issue 写操作要求登录。
//   - 下架覆盖一切：下架作品仅允许所有者删除、申诉，以及管理员恢复/再次下架；
//     内容编辑、可见性、归档、发版、Issue 写操作全部返回 work_taken_down（410）。
//   - 归档只读：归档作品仅允许所有者解档/删除，以及管理员下架/恢复；
//     其余内容写操作返回 work_archived（409）。
//   - 重复归档、对未归档作品解档、对未下架作品申诉返回 invalid_state。
//
// 管理员不能替作者编辑内容：ActionEditWork 等所有者动作对管理员同样返回 forbidden。
// Issue 动作只校验登录与作品生命周期，公开/私有可见性由调用方先用 CanReadWork 校验。
// 版本级动作请使用 GuardVersionAction，混用返回 invalid。
func GuardWorkAction(w Work, action Action, viewer Viewer) *Error {
	kind, ok := workActionKinds[action]
	if !ok {
		if _, isVersionAction := versionActionKinds[action]; isVersionAction {
			return errInvalid("版本级动作需要版本上下文，请使用 GuardVersionAction")
		}
		return errInvalid("未知作品动作：" + string(action))
	}
	if err := checkRole(w, kind, viewer); err != nil {
		return err
	}
	state := EffectiveState(w)

	if kind == kindAdmin {
		if action == ActionAdminRestoreWork && !state.IsTakenDown() {
			return errInvalidState("作品未处于下架状态，无需恢复")
		}
		// 下架/恢复不受归档状态限制：下架覆盖归档，恢复回到原归档态。
		return nil
	}

	if state.IsTakenDown() {
		// 下架后所有者仍可删除与申诉，其余内容写操作停止。
		if action == ActionDeleteWork || action == ActionAppealWork {
			return nil
		}
		return errTakenDown()
	}
	if state.IsArchived() {
		// 归档后仅解档与删除可用，Issue 写操作对所有人停止。
		if action == ActionUnarchiveWork || action == ActionDeleteWork {
			return nil
		}
		return errArchived()
	}
	switch action {
	case ActionUnarchiveWork:
		return errInvalidState("作品未归档，无需解档")
	case ActionAppealWork:
		return errInvalidState("作品未下架，不能提交申诉")
	}
	return nil
}

// GuardVersionAction 守卫版本级写操作，返回 nil 表示允许。
//
// 除版本状态外，仍需满足作品生命周期与角色规则：
//   - 发布/撤回要求所有者，作品归档返回 work_archived、下架返回 work_taken_down；
//   - 发布仅允许 ready（published 幂等通过），撤回仅允许 published（withdrawn 幂等通过）；
//   - 隔离版本不能发布/撤回，返回 work_quarantined（409）；
//   - 管理员隔离/恢复不受作品归档或下架限制（治理动作）；
//   - 管理员恢复单版仅允许 quarantined/withdrawn → published（published 幂等通过）。
func GuardVersionAction(w Work, ver Version, action Action, viewer Viewer) *Error {
	kind, ok := versionActionKinds[action]
	if !ok {
		if _, isWorkAction := workActionKinds[action]; isWorkAction {
			return errInvalid("作品级动作不需要版本上下文，请使用 GuardWorkAction")
		}
		return errInvalid("未知版本动作：" + string(action))
	}
	if err := checkRole(w, kind, viewer); err != nil {
		return err
	}
	state := EffectiveState(w)
	if kind == kindOwner {
		if state.IsTakenDown() {
			return errTakenDown()
		}
		if state.IsArchived() {
			return errArchived()
		}
	}

	switch action {
	case ActionPublishVersion:
		switch ver.Status {
		case VersionPublished:
			return nil // 幂等：已发布版本再次发布直接成功
		case VersionQuarantined:
			return errQuarantined()
		case VersionReady:
			return TransitionError(ver.Status, VersionPublished)
		default:
			return errInvalidState(fmt.Sprintf("只有 ready 版本可以发布，当前状态为 %q", ver.Status))
		}
	case ActionWithdrawVersion:
		switch ver.Status {
		case VersionWithdrawn:
			return nil // 幂等：已撤回版本再次撤回直接成功
		case VersionQuarantined:
			return errQuarantined()
		case VersionPublished:
			return TransitionError(ver.Status, VersionWithdrawn)
		default:
			return errInvalidState(fmt.Sprintf("只有已发布版本可以撤回，当前状态为 %q", ver.Status))
		}
	case ActionAdminQuarantineVersion:
		switch ver.Status {
		case VersionQuarantined:
			return nil // 幂等
		case VersionPublished:
			return nil
		default:
			return errInvalidState(fmt.Sprintf("只有已发布版本可以隔离，当前状态为 %q", ver.Status))
		}
	case ActionAdminRestoreVersion:
		switch ver.Status {
		case VersionPublished:
			return nil // 幂等：已恢复
		case VersionQuarantined:
			return TransitionError(ver.Status, VersionPublished)
		default:
			// withdrawn 版本不可复活（0008 不可变触发器 D-02），只能发布新版本。
			return errInvalidState(fmt.Sprintf("只有已隔离版本可以恢复，当前状态为 %q", ver.Status))
		}
	default:
		return errInvalid("未知版本动作：" + string(action))
	}
}

// ---------- 版本状态机（设计 §4.2） ----------

// transitions 描述版本状态机允许的跨状态迁移；同状态迁移视为幂等，另行允许。
//
// draft → validating → ready：创建版本时的同步校验流程，校验失败可回到 draft；
// ready → published：所有者发布（无人工审批）；
// published → withdrawn：所有者/管理员撤回；published → quarantined：异步扫描命中隔离；
// quarantined → published：管理员恢复单版；quarantined → withdrawn：管理员确认违规后撤回。
// withdrawn 是终态：不可复活（0008 不可变触发器 D-02），所有者/管理员都只能发布新版本。
var transitions = map[string][]string{
	VersionDraft:       {VersionValidating},
	VersionValidating:  {VersionReady, VersionDraft},
	VersionReady:       {VersionPublished},
	VersionPublished:   {VersionWithdrawn, VersionQuarantined},
	VersionWithdrawn:   {},
	VersionQuarantined: {VersionPublished, VersionWithdrawn},
}

// IsVersionStatus 报告 s 是否为已知版本状态。
func IsVersionStatus(s string) bool {
	_, ok := transitions[s]
	return ok
}

// CanTransition 报告版本状态迁移 from → to 是否允许。
// 同状态迁移视为幂等，允许（例如重复发布 published 版本）。
func CanTransition(from, to string) bool {
	if !IsVersionStatus(from) || !IsVersionStatus(to) {
		return false
	}
	if from == to {
		return true
	}
	for _, candidate := range transitions[from] {
		if candidate == to {
			return true
		}
	}
	return false
}

// TransitionError 校验版本状态迁移：允许返回 nil，非法返回 invalid_state（409）。
func TransitionError(from, to string) *Error {
	if CanTransition(from, to) {
		return nil
	}
	return errInvalidState(fmt.Sprintf("版本状态不允许从 %q 迁移到 %q", from, to))
}
