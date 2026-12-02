// Package reports 是私密举报领域：提交、状态机、内部理由/处置结果与读取隐私规则。
//
// 与 Issues 一样，本包不依赖 HTTP；读写授权由调用方先经 internal/policy.EvaluateReport
// 判定（工作作品事实由调用方先按作品读守卫校验）。举报永远私密：提交者只能读自己的，
// 管理员队列只覆盖公开/已下架作品，绝不进入公开面。
package reports

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"
)

const (
	StatusOpen      = "open"
	StatusReviewing = "reviewing"
	StatusResolved  = "resolved"
	StatusDismissed = "dismissed"
)

const (
	DecisionReviewing = "reviewing"
	DecisionResolved  = "resolved"
	DecisionDismissed = "dismissed"
)

// 分类与 docs/publish-model-p2-plan.md §2.2 一致。
const (
	CategoryIllegal       = "illegal"
	CategoryMalware       = "malware"
	CategoryPrivacy       = "privacy"
	CategoryCopyright     = "copyright"
	CategoryHarassment    = "harassment"
	CategoryHate          = "hate"
	CategorySpam          = "spam"
	CategoryImpersonation = "impersonation"
	CategoryOther         = "other"
)

const (
	// DetailMinRunes / DetailMaxRunes：举报详情 10–4000 字。
	DetailMinRunes = 10
	DetailMaxRunes = 4000
	// ReasonMinRunes / ReasonMaxRunes：内部理由/处置结果 1–400 字。
	ReasonMinRunes = 1
	ReasonMaxRunes = 400
)

var categories = map[string]bool{
	CategoryIllegal: true, CategoryMalware: true, CategoryPrivacy: true,
	CategoryCopyright: true, CategoryHarassment: true, CategoryHate: true,
	CategorySpam: true, CategoryImpersonation: true, CategoryOther: true,
}

// Categories 返回全部合法举报分类（用于文档/测试与校验）。
func Categories() []string {
	return []string{CategoryIllegal, CategoryMalware, CategoryPrivacy, CategoryCopyright,
		CategoryHarassment, CategoryHate, CategorySpam, CategoryImpersonation, CategoryOther}
}

// ValidCategory 报告分类是否合法。
func ValidCategory(c string) bool { return categories[c] }

// ValidStatus 报告举报状态是否合法。
func ValidStatus(s string) bool {
	return s == StatusOpen || s == StatusReviewing || s == StatusResolved || s == StatusDismissed
}

// IsTerminal 报告状态是否为终态（resolved/dismissed）。
func IsTerminal(s string) bool { return s == StatusResolved || s == StatusDismissed }

// RuneLen 返回 rune 数（长度规则按字符计）。
func RuneLen(s string) int { return utf8.RuneCountInString(s) }

// Error 是举报领域错误（错误码/状态与契约 §3.2 一致）。
type Error struct {
	Code    string
	Status  int
	Message string
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// AsError 把任意 error 归一化为 *Error。
func AsError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return nil
}

func domainError(code string, status int, message string) *Error {
	return &Error{Code: code, Status: status, Message: message}
}

// ErrInvalid 是请求校验失败（400 invalid）。
func ErrInvalid(message string) *Error {
	return domainError("invalid", http.StatusBadRequest, message)
}

// ErrReportNotFound 是举报不存在/无权读取（404 report_not_found）。
func ErrReportNotFound() *Error {
	return domainError("report_not_found", http.StatusNotFound, "举报不存在")
}

// ErrReportNotOpen 是终态或不允许的状态迁移（409 report_not_open）。
func ErrReportNotOpen(message string) *Error {
	return domainError("report_not_open", http.StatusConflict, message)
}

// ErrForbidden 是权限不足（403 forbidden）。
func ErrForbidden(message string) *Error {
	return domainError("forbidden", http.StatusForbidden, message)
}

// ErrVersionNotFound 是举报关联版本不属于目标作品（404 version_not_found）。
func ErrVersionNotFound() *Error {
	return domainError("version_not_found", http.StatusNotFound, "指定版本不存在或不属于该作品")
}

// ValidateSubmit 校验提交举报的分类与详情。
func ValidateSubmit(category, detail string) error {
	if !ValidCategory(category) {
		return ErrInvalid("举报分类不合法")
	}
	if n := RuneLen(detail); n < DetailMinRunes || n > DetailMaxRunes {
		return ErrInvalid("举报详情必须为 10–4000 个字符")
	}
	return nil
}

// ValidateDecision 校验管理员处置入参：
//   - reviewing 只要求 internalReason；
//   - resolved/dismissed 必须同时给 internalReason 与 resolution（对提交者可见）。
func ValidateDecision(decision, internalReason, resolution string) error {
	switch decision {
	case DecisionReviewing:
		if n := RuneLen(strings.TrimSpace(internalReason)); n < ReasonMinRunes || n > ReasonMaxRunes {
			return ErrInvalid("内部理由必须为 1–400 个字符")
		}
		return nil
	case DecisionResolved, DecisionDismissed:
		if n := RuneLen(strings.TrimSpace(internalReason)); n < ReasonMinRunes || n > ReasonMaxRunes {
			return ErrInvalid("内部理由必须为 1–400 个字符")
		}
		if n := RuneLen(strings.TrimSpace(resolution)); n < ReasonMinRunes || n > ReasonMaxRunes {
			return ErrInvalid("处置结果必须为 1–400 个字符")
		}
		return nil
	default:
		return ErrInvalid("decision 只能是 reviewing/resolved/dismissed")
	}
}

// Transition 计算举报状态机迁移：open → reviewing|resolved|dismissed，
// reviewing → resolved|dismissed；终态或重复 reviewing 再次处置返回 409 report_not_open。
func Transition(currentStatus, decision string) (string, error) {
	if IsTerminal(currentStatus) {
		return "", ErrReportNotOpen("举报已处置完成，不能再次处置")
	}
	switch decision {
	case DecisionReviewing:
		if currentStatus != StatusOpen {
			return "", ErrReportNotOpen("举报已进入处置流程，不能重复标记")
		}
		return StatusReviewing, nil
	case DecisionResolved, DecisionDismissed:
		if currentStatus != StatusOpen && currentStatus != StatusReviewing {
			return "", ErrReportNotOpen("举报当前状态不允许该处置")
		}
		return decision, nil
	default:
		return "", ErrInvalid("decision 只能是 reviewing/resolved/dismissed")
	}
}

// CanRead 是举报读取隐私规则的纯事实：举报人本人可读；管理员必须同时具备
// admin 角色与 yaji:admin scope；其他任何人（含公开面）不可读。
//
// 管理员队列的作品范围（仅公开/已下架作品）由调用方用作品读守卫另行校验。
func CanRead(reporterID, viewerID string, isAdmin, hasAdminScope bool) bool {
	if viewerID == "" {
		return false
	}
	if viewerID == reporterID {
		return true
	}
	return isAdmin && hasAdminScope
}

// ReporterViewHidesInternal 是响应裁剪规则：提交者/公开表示绝不包含 internalReason、
// reporter 身份与处置人身份；只有管理员表示才可包含。
func ReporterViewHidesInternal(isAdmin, hasAdminScope bool) bool {
	return !(isAdmin && hasAdminScope)
}
