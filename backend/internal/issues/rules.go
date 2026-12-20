package issues

import (
	"strings"
	"time"
	"unicode/utf8"
)

// 本文件是 Issues 的纯领域规则：不依赖 HTTP、DB 或 model 包，可被单元测试穷举。
//
// 规则来源：docs/publish-model-p2-plan.md §2.1、docs/publish-model-redesign.md §3.7。
// 注意：本文件只产出事实/校验结论；谁可以读/写仍由 internal/policy.EvaluateIssue 决定，
// 调用方不得用这里的函数替代策略授权。

const (
	VisibilityPublic   = "public"
	VisibilityInternal = "internal"

	StateOpen   = "open"
	StateClosed = "closed"

	ReasonCompleted  = "completed"
	ReasonNotPlanned = "not_planned"
	ReasonDuplicate  = "duplicate"
	ReasonInvalid    = "invalid"
)

const (
	// TitleMinRunes / TitleMaxRunes：标题 2–120 字（按 rune 计）。
	TitleMinRunes = 2
	TitleMaxRunes = 120
	// BodyMaxRunes：正文 ≤8000 字。
	BodyMaxRunes = 8000
	// CommentMaxRunes：评论 ≤4000 字。
	CommentMaxRunes = 4000
	// CommentMinRunes：空评论没有意义，最少 1 字。
	CommentMinRunes = 1

	// LabelNameMaxRunes：标签名 1–30 字。
	LabelNameMaxRunes = 30
	// LabelDescriptionMaxRunes：标签描述上限（防御性，契约未单列）。
	LabelDescriptionMaxRunes = 200

	// HiddenReasonMaxRunes：管理员隐藏理由上限。
	HiddenReasonMaxRunes = 400

	// RateLimitWindow：24h 滑动窗口。
	RateLimitWindow = 24 * time.Hour
	// MaxIssuesPerWindow：同一用户同一作品 24h 新建 Issue 上限。
	MaxIssuesPerWindow = 10
	// MaxCommentsPerWindow：同一用户同一作品 24h 评论上限。
	MaxCommentsPerWindow = 50
)

// LabelTemplate 是懒初始化的默认标签。
type LabelTemplate struct {
	Name        string
	Color       string
	Description string
}

// DefaultLabels 返回作品首次读取/创建标签时写入的默认标签（GitHub 风格）。
func DefaultLabels() []LabelTemplate {
	return []LabelTemplate{
		{Name: "bug", Color: "d73a4a", Description: "功能异常或缺陷"},
		{Name: "enhancement", Color: "a2eeef", Description: "新功能或改进建议"},
		{Name: "question", Color: "d876e3", Description: "使用问题或疑问"},
	}
}

// ValidVisibility 报告单条 Issue 可见性是否合法。
func ValidVisibility(v string) bool {
	return v == VisibilityPublic || v == VisibilityInternal
}

// ValidState 报告 Issue 状态是否合法。
func ValidState(s string) bool { return s == StateOpen || s == StateClosed }

// ValidVerificationKind describes what was checked, independently of how
// the author recorded it (for example, manual or automated).
func ValidVerificationKind(kind string) bool { return verificationLevel(kind) > 0 }

func verificationLevel(kind string) int {
	switch kind {
	case "file_check":
		return 1
	case "isolated_run":
		return 2
	case "real_environment":
		return 3
	}
	return 0
}

// MeetsMinimum applies only to a repair task. Always show the actual kind on
// the Issue, regardless of which minimum a task's author chose.
func (v *AuthorVerification) MeetsMinimum(kind string) bool {
	required := verificationLevel(kind)
	return v != nil && v.Outcome == "passed" && required > 0 && verificationLevel(v.VerificationKind) >= required
}

// ValidStateReason 报告关闭原因是否合法。
func ValidStateReason(r string) bool {
	switch r {
	case ReasonCompleted, ReasonNotPlanned, ReasonDuplicate, ReasonInvalid:
		return true
	}
	return false
}

// RuneLen 返回 rune 数（对外长度规则统一按字符计，而不是字节）。
func RuneLen(s string) int { return utf8.RuneCountInString(s) }

// ValidateTitle 校验标题 2–120 字（调用方应先 trim）。
func ValidateTitle(title string) error {
	n := RuneLen(title)
	if n < TitleMinRunes || n > TitleMaxRunes {
		return ErrInvalid("标题必须为 2–120 个字符")
	}
	return nil
}

// ValidateBody 校验正文 ≤8000 字；正文允许为空。
func ValidateBody(body string) error {
	if RuneLen(body) > BodyMaxRunes {
		return ErrInvalid("正文不能超过 8000 个字符")
	}
	return nil
}

// ValidateCommentBody 校验评论 1–4000 字（调用方应先 trim）。
func ValidateCommentBody(body string) error {
	n := RuneLen(body)
	if n < CommentMinRunes || n > CommentMaxRunes {
		return ErrInvalid("评论必须为 1–4000 个字符")
	}
	return nil
}

// ValidateLabel 校验标签名 1–30 字、颜色 6 位十六进制、描述长度。
func ValidateLabel(name, color, description string) error {
	if n := RuneLen(name); n < 1 || n > LabelNameMaxRunes {
		return ErrInvalid("标签名必须为 1–30 个字符")
	}
	if !validHexColor(color) {
		return ErrInvalid("标签颜色必须是 6 位十六进制颜色值（如 d73a4a）")
	}
	if RuneLen(description) > LabelDescriptionMaxRunes {
		return ErrInvalid("标签描述不能超过 200 个字符")
	}
	return nil
}

func validHexColor(s string) bool {
	if len(s) != 6 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			continue
		}
		return false
	}
	return true
}

// NormalizeColor 统一颜色为小写（存储规范化，不影响 6 位十六进制校验）。
func NormalizeColor(s string) string { return strings.ToLower(s) }

// NextNumber 返回作品内新 Issue 编号：现有最大编号 +1（最大为 0 时从 1 开始）。
//
// 真正的并发安全由服务层事务内 `select ... from works where id=$1 for update`
// + `max(number)` 保证；本函数只定义编号纯规则，禁止用 unique 冲突重试替代行锁。
func NextNumber(maxNumber int) int { return maxNumber + 1 }

// Transition 计算 Issue 状态机迁移结果：open --close(reason)--> closed --reopen--> open。
//
// 返回迁移后的 state 与 stateReason（reopen 清空 reason）。非法迁移返回领域错误：
// 关闭已关闭的 Issue / 重开未关闭的 Issue → 409 invalid_state；
// 关闭缺少合法 reason → 400 invalid。
func Transition(currentState, targetState string, reason *string) (string, *string, error) {
	switch targetState {
	case StateClosed:
		if currentState != StateOpen {
			return "", nil, ErrInvalidState("Issue 已是关闭状态")
		}
		if reason == nil || strings.TrimSpace(*reason) == "" {
			return "", nil, ErrInvalid("关闭 Issue 必须提供 stateReason")
		}
		r := strings.TrimSpace(*reason)
		if !ValidStateReason(r) {
			return "", nil, ErrInvalid("stateReason 只能是 completed/not_planned/duplicate/invalid")
		}
		return StateClosed, &r, nil
	case StateOpen:
		if currentState != StateClosed {
			return "", nil, ErrInvalidState("Issue 已是打开状态")
		}
		return StateOpen, nil, nil
	default:
		return "", nil, ErrInvalid("state 只能是 open 或 closed")
	}
}

// VersionRef 是 fixedVersion/versionContext 校验所需的最小版本事实。
type VersionRef struct {
	ID          string
	WorkID      string
	Status      string
	PublishedAt *time.Time
	WithdrawnAt *time.Time
}

// VersionStatusPublished 是 version_status.published 的字符串常量（domain 内避免依赖 model）。
const VersionStatusPublished = "published"

// ValidateVersionContext 校验上下文版本必须属于同一作品（不要求已发布）。
func ValidateVersionContext(workID string, v *VersionRef) error {
	if v == nil || v.ID == "" {
		return ErrVersionNotFound()
	}
	if v.WorkID != workID {
		return ErrVersionNotFound()
	}
	return nil
}

// ValidateFixedVersion 校验 fixedVersionId：
//   - 必须属于同一作品；
//   - 必须 status=published 且未撤回（withdrawn_at 为空）；
//   - 有上下文版本时，修复版发布时间必须晚于上下文版本发布时间。
//
// 不满足返回 409 invalid_state（与契约 §2.1 一致）。
func ValidateFixedVersion(workID string, candidate *VersionRef, contextVersion *VersionRef) error {
	if candidate == nil || candidate.ID == "" || candidate.WorkID != workID {
		return ErrInvalidState("fixedVersionId 必须属于同一作品")
	}
	if candidate.Status != VersionStatusPublished || candidate.WithdrawnAt != nil {
		return ErrInvalidState("fixedVersionId 必须是已发布且未撤回的版本")
	}
	if contextVersion != nil && contextVersion.PublishedAt != nil {
		if candidate.PublishedAt == nil || !candidate.PublishedAt.After(*contextVersion.PublishedAt) {
			return ErrInvalidState("fixedVersionId 的发布时间必须晚于 Issue 上下文版本")
		}
	}
	return nil
}

// CommentAllowed 判断 Issue 锁定后是否仍可评论：只有作品所有者或管理员可以。
func CommentAllowed(locked, isOwner, isAdmin bool) bool {
	return !locked || isOwner || isAdmin
}

// EffectivePublic 是 effective public 的事实推导：作品公开 + 作品 Issues 公开 +
// 单条 Issue 公开 + 未隐藏 + 未软删除。
//
// 该函数只用于事实推导/测试矩阵；授权结论仍由 policy.EvaluateIssue 产出。
func EffectivePublic(workPublic, workIssuesPublic bool, issueVisibility string, hidden, deleted bool) bool {
	return workPublic && workIssuesPublic && issueVisibility == VisibilityPublic && !hidden && !deleted
}

// HiddenVisibleTo 推导隐藏 Issue 的可读范围：仅作品所有者与管理员。
func HiddenVisibleTo(isOwner, isAdmin bool) bool { return isOwner || isAdmin }

// CanEditContent 是产品规则：Issue 标题/正文可由提交者或作品所有者编辑。
func CanEditContent(authorID, actorID string, isOwner bool) bool {
	if actorID == "" {
		return false
	}
	return isOwner || authorID == actorID
}

// CanChangeState 是产品规则：Issue 可由提交者或作品所有者关闭/重开。
func CanChangeState(authorID, actorID string, isOwner bool) bool {
	return CanEditContent(authorID, actorID, isOwner)
}

// CanDeleteComment 是产品规则：评论可由评论作者或作品所有者软删除。
func CanDeleteComment(commentAuthorID, actorID string, isOwner bool) bool {
	if actorID == "" {
		return false
	}
	return isOwner || commentAuthorID == actorID
}

// CheckIssueRateLimit 校验 24h 新建 Issue 计数。
func CheckIssueRateLimit(count int) error {
	if count >= MaxIssuesPerWindow {
		return ErrRateLimited("同一作品 24 小时内最多新建 10 个 Issue，请稍后再试")
	}
	return nil
}

// CheckCommentRateLimit 校验 24h 评论计数。
func CheckCommentRateLimit(count int) error {
	if count >= MaxCommentsPerWindow {
		return ErrRateLimited("同一作品 24 小时内最多发表 50 条评论，请稍后再试")
	}
	return nil
}

// EventType 是 issue_events.type 的枚举。
type EventType string

const (
	EventOpened     EventType = "opened"
	EventEdited     EventType = "edited"
	EventClosed     EventType = "closed"
	EventReopened   EventType = "reopened"
	EventLocked     EventType = "locked"
	EventUnlocked   EventType = "unlocked"
	EventLabeled    EventType = "labeled"
	EventUnlabeled  EventType = "unlabeled"
	EventAssigned   EventType = "assigned"
	EventUnassigned EventType = "unassigned"
	EventHidden     EventType = "hidden"
	EventUnhidden   EventType = "unhidden"
	EventDeleted    EventType = "deleted"
)
