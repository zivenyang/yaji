package policy

import (
	"yaji/internal/workstate"
)

// P2 §4：Issues / 举报 / 通知策略扩展。
//
// 本文件是 P2 新入口（issues、reports、notifications、admin mirror）的唯一策略来源：
// handler 只把 Decision 映射为 HTTP 状态/头，禁止自行比较 visibility/moderation、
// 自行判断锁定/隐藏/举报人可见性，或自行拼 Cache-Control。
//
// 决策表（docs/publish-model-p2-plan.md §4）：
//   read_issue         作品可读；effective public = work.public + issues_visibility=public
//                      + issue.visibility=public + !hidden + !deleted + 未下架；
//                      owner 可读本作品全部（含 internal/hidden，不含 deleted）；
//                      participant 可读 internal；admin 可读公开作品的公开 Issue（含 hidden，
//                      unhide 必需），不可读 internal/私有作品。
//   write_issue        登录 + feedback scope；private 仅 owner；issues_enabled；!archived；!taken_down。
//   write_comment      登录；Issue 可读；!archived；!taken_down；locked 时仅 owner/admin。
//   moderate_issue     owner 产品管理；admin 不得用此动作。
//   admin_moderate_issue admin + yaji:admin；作品 public、Issue public（hidden 允许 unhide）。
//   read_report        提交者本人；或 admin + yaji:admin；其他一律 404（不泄露存在性）。
//   write_report       登录 + feedback scope（work 事实由调用方按现状另判）。
//   admin_report       admin + yaji:admin；终态 409 report_not_open。
//   read_notification  v.UserID == ownerUserID；否则 404（不泄露存在性）。
//
// 缓存（§4 末）：匿名 effective public Issue 列表/详情 public,max-age=30；登录/参与者/
// 内部/隐藏/owner/admin 全部 private,no-store + Vary: Cookie, Authorization；
// Report/Notification/Admin 恒 private,no-store + Vary。

// Issues 可见性取值（对应 works.issues_visibility 与 issues.visibility）。
const (
	IssuesVisibilityPublic   = "public"
	IssuesVisibilityInternal = "internal"
)

// 举报状态（对应 reports.status）。
const (
	ReportStatusOpen      = "open"
	ReportStatusReviewing = "reviewing"
	ReportStatusResolved  = "resolved"
	ReportStatusDismissed = "dismissed"
)

// P2 新增错误码（docs/api-contract.md §5）。
const (
	codeIssueNotFound     = "issue_not_found"
	codeIssueLocked       = "issue_locked"
	codeIssuesDisabled    = "issues_disabled"
	codeReportNotOpen     = "report_not_open"
	codeReportNotFound    = "report_not_found"
	codeCommentNotFound   = "comment_not_found"
	codeRateLimited       = "rate_limited"
	codeInsufficientScope = "insufficient_scope"
	codeUnauthorized      = "unauthorized"
	codeInvalid           = "invalid"
)

// P2 新增 Action。前九项是 plan §4 冻结动作；ActionAdminMirrorRead 是 §3.1
// “所有新入口必须先 Evaluate*” 所需的 addendum（镜像健康摘要无作品上下文）。
const (
	ActionReadIssue          Action = "read_issue"
	ActionWriteIssue         Action = "write_issue"
	ActionWriteComment       Action = "write_comment"
	ActionModerateIssue      Action = "moderate_issue"       // 所有者产品管理
	ActionAdminModerateIssue Action = "admin_moderate_issue" // 管理员违规处置
	ActionReadReport         Action = "read_report"
	ActionWriteReport        Action = "write_report"
	ActionAdminReport        Action = "admin_report"
	ActionReadNotification   Action = "read_notification"
	ActionAdminMirrorRead    Action = "admin_mirror_read"
)

// IssueFacts 是 Issue 策略事实（调用方从 issues 行投影构造）。
// Visibility = issues.visibility；Participant = 作者/指派人/评论者（含 soft-deleted 评论者，
// 由领域包决定口径，政策只消费布尔值）。
type IssueFacts struct {
	ID          string
	WorkID      string
	AuthorID    string
	Visibility  string
	State       string
	Locked      bool
	Deleted     bool
	Hidden      bool
	Participant bool
}

// ReportFacts 是举报策略事实；作品可读性由调用方在 f 之外先按现有 workstate.ReadError 校验。
// Status 为空表示“新建/列表”等无单条状态的场景。
type ReportFacts struct {
	ID                  string
	WorkID              string
	ReporterID          string
	Status              string
	WorkVisibility      string
	WorkModerationState string
	WorkArchived        bool
}

// WorkFactsForIssues 用作品真实 Issues 设置覆盖 WorkFacts 的安全缺省。
// visibility 为空或非法值按 internal（失败关闭）处理。
func WorkFactsForIssues(base WorkFacts, enabled bool, visibility string) WorkFacts {
	base.IssuesEnabled = enabled
	base.IssuesVisibility = normalizeIssuesVisibility(visibility)
	return base
}

// IssuesPublicSurface 报告作品是否允许匿名/普通读者看到 public Issues 的公开面。
// 统计等只读聚合必须复用同一判定，不在 handler 内直接比较 visibility。
func IssuesPublicSurface(workVisibility string, enabled bool, issuesVisibility string) bool {
	return enabled && workVisibility == "public" && normalizeIssuesVisibility(issuesVisibility) == IssuesVisibilityPublic
}

func normalizeIssuesVisibility(visibility string) string {
	if visibility == IssuesVisibilityPublic {
		return IssuesVisibilityPublic
	}
	return IssuesVisibilityInternal
}

// EvaluateIssue 是 Issue 相关动作的唯一策略入口。
func EvaluateIssue(v Viewer, w WorkFacts, f IssueFacts, action Action) Decision {
	work := asWork(w)
	viewer := asViewer(v)
	switch action {
	case ActionReadIssue:
		return evaluateIssueRead(v, work, w, viewer, f)
	case ActionWriteIssue:
		return evaluateIssueWrite(v, work, w, viewer, f)
	case ActionWriteComment:
		return evaluateCommentWrite(v, work, w, viewer, f)
	case ActionModerateIssue:
		return evaluateModerateIssue(v, work, w, viewer)
	case ActionAdminModerateIssue:
		return evaluateAdminModerateIssue(v, work, w, f)
	default:
		return deny(codeInvalidState, 400, "未知 Issue 策略动作")
	}
}

// EvaluateIssueList 是 Issue 列表入口的便捷封装（无单条 Issue 事实）：
// participant 表示当前用户是否已参与该作品的某个 Issue（作者/指派人/评论者，由领域包判定）。
// 内部可见性面或 Issues 关闭时，仅 owner/参与者可读；匿名与非参与者一律 404，
// 避免用 200 + 空列表泄露“存在内部讨论”。只有 effective public 面允许匿名公共缓存。
func EvaluateIssueList(v Viewer, w WorkFacts, participant bool) Decision {
	return issueListDecision(v, w, participant)
}

func evaluateIssueRead(v Viewer, work workstate.Work, w WorkFacts, viewer workstate.Viewer, f IssueFacts) Decision {
	// 作品级可读：private 对非 owner 404；下架对非 owner 410（owner/admin 治理读放行）。
	if err := workstate.ReadError(work, viewer); err != nil {
		return fromWorkError(err)
	}
	if f.Deleted {
		return deny(codeIssueNotFound, 404, "Issue 不存在")
	}
	// 列表（无单条事实）：只做作品级判定与缓存裁剪。
	if f.ID == "" && f.WorkID == "" {
		return issueListDecision(v, w, f.Participant)
	}
	// Issues 关闭：仅所有者与参与者可读历史讨论；其他（含管理员）404。
	// design §3.7.2 off 行：关闭 Issues 不暴露内部讨论存在性。
	if !w.IssuesEnabled && !viewer.IsOwner(work) && !(!v.Anonymous && f.Participant) {
		return deny(codeIssueNotFound, 404, "Issue 不存在")
	}
	// owner 可读本作品全部（含 internal/hidden），deleted 已在上方拒绝。
	if viewer.IsOwner(work) {
		return allowed(true, false, false)
	}
	if f.Hidden {
		// plan §2.1：隐藏 Issue 仅所有者与管理员可读；参与者/公开面 404。
		// 管理员只对公开作品中的公开 Issue 有治理可见性（unhide 必须能先读到）；
		// 隐藏内容/理由是治理数据，还需显式 yaji:admin scope，不能只凭角色读取。
		if viewer.IsAdmin() && v.HasScope("yaji:admin") &&
			w.Visibility == "public" && w.IssuesVisibility == IssuesVisibilityPublic &&
			f.Visibility == IssuesVisibilityPublic {
			return allowed(true, false, false)
		}
		return deny(codeIssueNotFound, 404, "Issue 不存在")
	}
	// 内部 Issue：参与者可读（含作者/指派人/评论者）；管理员不可读内部。
	if f.Visibility == IssuesVisibilityInternal {
		if !v.Anonymous && f.Participant {
			return allowed(true, false, false)
		}
		return deny(codeIssueNotFound, 404, "Issue 不存在")
	}
	// 公开 Issue：effective public 才允许匿名/普通读者；否则 404。
	if issueEffectivePublic(w, f) {
		return allowed(privilegedFor(v, nil), false, false)
	}
	if viewer.IsAdmin() && w.Visibility == "public" && w.IssuesVisibility == IssuesVisibilityPublic {
		// 公开作品（含归档/已下架）的公开 Issue：管理员治理读；响应 private,no-store。
		// works.issues_visibility=internal 时 admin 也不可读（effective internal）。
		return allowed(true, false, false)
	}
	return deny(codeIssueNotFound, 404, "Issue 不存在")
}

// issueListDecision 判定列表响应：
//   - owner / 参与者：可读内部与已关闭 Issues 的列表，private,no-store；
//   - effective public 面（作品 public + issues_visibility=public + issues_enabled + 未下架）：
//     匿名 public,max-age=30；登录 private,no-store；
//   - 其余（内部面/Issues 关闭/匿名非参与者）：404，避免 200 空列表泄密。
func issueListDecision(v Viewer, w WorkFacts, participant bool) Decision {
	work := asWork(w)
	viewer := asViewer(v)
	if err := workstate.ReadError(work, viewer); err != nil {
		return fromWorkError(err)
	}
	if viewer.IsOwner(work) || (!v.Anonymous && participant) {
		return allowed(true, false, false)
	}
	state := workstate.EffectiveState(work)
	publicSurface := w.Visibility == "public" && w.IssuesVisibility == IssuesVisibilityPublic &&
		w.IssuesEnabled && !state.IsTakenDown()
	if !publicSurface {
		return deny(codeIssueNotFound, 404, "Issues 不可见")
	}
	if v.Anonymous {
		return allowed(false, false, false) // public, max-age=30，无 Vary
	}
	return allowed(true, false, false) // private, no-store + Vary
}

func evaluateIssueWrite(v Viewer, work workstate.Work, w WorkFacts, viewer workstate.Viewer, f IssueFacts) Decision {
	if v.Anonymous {
		return deny(codeUnauthorized, 401, "需要登录后操作")
	}
	if !v.HasScope("yaji:feedback") {
		return deny(codeInsufficientScope, 403, "当前授权缺少作用域 yaji:feedback")
	}
	// private 作品：仅 owner 可写（不泄露存在性给非 owner）。
	if w.Visibility != "public" && !viewer.IsOwner(work) {
		return deny(codeNotFound, 404, "资源不存在")
	}
	state := workstate.EffectiveState(work)
	if state.IsTakenDown() {
		return deny(codeWorkTakenDown, 410, "作品已下架")
	}
	if state.IsArchived() {
		return deny(codeWorkArchived, 409, "作品已归档，不能执行该写操作；请先解档")
	}
	// Issues 关闭只阻止新建；既有 Issue 的编辑/关闭/重开仍允许（否则历史讨论无法收尾）。
	if f.ID == "" && !w.IssuesEnabled {
		return deny(codeIssuesDisabled, 409, "作品已关闭 Issues，不能新建 Issue")
	}
	if f.Visibility == IssuesVisibilityPublic && w.Visibility != "public" {
		return deny(codeInvalid, 400, "私有作品不能创建公开 Issue")
	}
	return allowed(true, false, false)
}

func evaluateCommentWrite(v Viewer, work workstate.Work, w WorkFacts, viewer workstate.Viewer, f IssueFacts) Decision {
	if v.Anonymous {
		return deny(codeUnauthorized, 401, "需要登录后操作")
	}
	if !v.HasScope("yaji:feedback") {
		return deny(codeInsufficientScope, 403, "当前授权缺少作用域 yaji:feedback")
	}
	if err := workstate.ReadError(work, viewer); err != nil {
		return fromWorkError(err)
	}
	state := workstate.EffectiveState(work)
	if state.IsTakenDown() {
		return deny(codeWorkTakenDown, 410, "作品已下架")
	}
	if state.IsArchived() {
		return deny(codeWorkArchived, 409, "作品已归档，不能执行该写操作；请先解档")
	}
	// Issues 关闭后停止评论（含所有者），仅保留历史只读。
	if !w.IssuesEnabled {
		return deny(codeIssuesDisabled, 409, "作品已关闭 Issues，不能评论")
	}
	if f.Deleted {
		return deny(codeIssueNotFound, 404, "Issue 不存在")
	}
	if f.Hidden {
		if !(viewer.IsOwner(work) || (viewer.IsAdmin() && w.Visibility == "public" && f.Visibility == IssuesVisibilityPublic)) {
			return deny(codeIssueNotFound, 404, "Issue 不存在")
		}
	}
	readable := viewer.IsOwner(work) || issueEffectivePublic(w, f) ||
		(!v.Anonymous && f.Visibility == IssuesVisibilityInternal && f.Participant)
	if !readable {
		return deny(codeIssueNotFound, 404, "Issue 不存在")
	}
	if f.Locked {
		adminCan := viewer.IsAdmin() && w.Visibility == "public" && f.Visibility == IssuesVisibilityPublic
		if !viewer.IsOwner(work) && !adminCan {
			return deny(codeIssueLocked, 409, "Issue 已锁定，仅作品所有者或管理员可以评论")
		}
	}
	return allowed(true, false, false)
}

func evaluateModerateIssue(v Viewer, work workstate.Work, w WorkFacts, viewer workstate.Viewer) Decision {
	if v.Anonymous {
		return deny(codeUnauthorized, 401, "需要登录后操作")
	}
	if err := workstate.ReadError(work, viewer); err != nil {
		return fromWorkError(err)
	}
	state := workstate.EffectiveState(work)
	if state.IsTakenDown() {
		return deny(codeWorkTakenDown, 410, "作品已下架")
	}
	if state.IsArchived() {
		return deny(codeWorkArchived, 409, "作品已归档，不能执行该写操作；请先解档")
	}
	// 所有者产品管理动作：admin 不得借用（管理员违规处置走 admin_moderate_issue）。
	if !viewer.IsOwner(work) {
		return deny(codeForbidden, 403, "只有作品所有者可以执行该管理操作")
	}
	return allowed(true, false, false)
}

func evaluateAdminModerateIssue(v Viewer, work workstate.Work, w WorkFacts, f IssueFacts) Decision {
	if !v.IsAdmin() || !v.HasScope("yaji:admin") {
		return deny(codeForbidden, 403, "需要管理员权限")
	}
	// 管理员只对公开作品的“effective public” Issue 有治理可见性：作品必须公开、
	// 作品 Issues 设置必须 public、Issue 本身 public 且未删除；effective internal 一律 404。
	if w.Visibility != "public" || w.IssuesVisibility != IssuesVisibilityPublic ||
		f.Visibility != IssuesVisibilityPublic || f.Deleted {
		return deny(codeNotFound, 404, "资源不存在")
	}
	return allowed(true, false, false)
}

// EvaluateReport 是举报相关动作的唯一策略入口。
// work 事实由调用方在 f 之外先按现有 workstate.ReadError 校验（plan §4 冻结签名）。
func EvaluateReport(v Viewer, f ReportFacts, action Action) Decision {
	switch action {
	case ActionReadReport:
		if !v.Anonymous && v.UserID != "" && v.UserID == f.ReporterID {
			return allowed(true, false, false) // 提交者本人；恒 private,no-store
		}
		if v.IsAdmin() && v.HasScope("yaji:admin") {
			// P2 举报边界：管理员只能治理公开/已下架作品上的举报；
			// private 作品无 break-glass，不能因 admin 同时是 owner 而放宽。
			if f.WorkVisibility != "" && f.WorkVisibility != "public" {
				return deny(codeReportNotFound, 404, "举报不存在")
			}
			return allowed(true, false, false) // 管理员治理读
		}
		// 404 不泄露举报存在性；举报永不出现在公开/提交者以外响应。
		return deny(codeReportNotFound, 404, "举报不存在")
	case ActionWriteReport:
		if v.Anonymous {
			return deny(codeUnauthorized, 401, "需要登录后操作")
		}
		if !v.HasScope("yaji:feedback") {
			return deny(codeInsufficientScope, 403, "当前授权缺少作用域 yaji:feedback")
		}
		if f.WorkVisibility != "" {
			if f.WorkVisibility != "public" {
				// 私有作品举报不存在；不能因为 owner 能读私有作品而走通用读守卫。
				return deny(codeReportNotFound, 404, "举报不存在")
			}
			if f.WorkModerationState == "taken_down" {
				return deny(workstate.CodeWorkTakenDown, 410, "作品已下架")
			}
		}
		return allowed(true, false, false) // 举报恒 private,no-store
	case ActionAdminReport:
		if !v.IsAdmin() || !v.HasScope("yaji:admin") {
			return deny(codeForbidden, 403, "需要管理员权限")
		}
		if f.WorkVisibility != "" && f.WorkVisibility != "public" {
			return deny(codeReportNotFound, 404, "举报不存在")
		}
		// 终态不可再次处置（plan §2.2）；状态机细节由 reports 领域包再校验。
		if f.Status == ReportStatusResolved || f.Status == ReportStatusDismissed {
			return deny(codeReportNotOpen, 409, "举报已处置，不能重复处置")
		}
		return allowed(true, false, false)
	default:
		return deny(codeInvalidState, 400, "未知举报策略动作")
	}
}

// EvaluateNotification 是通知相关动作的唯一策略入口。
// ownerUserID 是通知所属用户；非本人一律 404，不泄露通知存在性。
func EvaluateNotification(v Viewer, ownerUserID string, action Action) Decision {
	switch action {
	case ActionReadNotification:
		if v.Anonymous || v.UserID == "" || ownerUserID == "" || v.UserID != ownerUserID {
			return deny(codeNotFound, 404, "通知不存在")
		}
		return allowed(true, false, false) // 通知恒 private,no-store + Vary
	default:
		return deny(codeInvalidState, 400, "未知通知策略动作")
	}
}

// EvaluateAdminMirror 判定源站后台镜像健康摘要读取（admin + yaji:admin，恒 no-store）。
func EvaluateAdminMirror(v Viewer) Decision {
	if !v.IsAdmin() || !v.HasScope("yaji:admin") {
		return deny(codeForbidden, 403, "需要管理员权限")
	}
	return allowed(true, false, false)
}

// issueEffectivePublic 计算 Issue 的 effective public（plan §4 决策表定义）。
func issueEffectivePublic(w WorkFacts, f IssueFacts) bool {
	if !w.IssuesEnabled || w.Visibility != "public" || w.IssuesVisibility != IssuesVisibilityPublic {
		return false
	}
	if f.Visibility != IssuesVisibilityPublic || f.Hidden || f.Deleted {
		return false
	}
	return !workstate.EffectiveState(asWork(w)).IsTakenDown()
}
