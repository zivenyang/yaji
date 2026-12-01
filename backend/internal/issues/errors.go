package issues

import (
	"errors"
	"net/http"
)

// Error 是 Issues 领域错误：携带契约错误码与 HTTP 状态，供 API/MCP 层统一映射。
//
// 本类型只表达“领域校验/生命周期”结论（非法标题、已锁定、归档冻结、限流等）；
// 授权（可见性/参与者/管理员治理权限）一律由 internal/policy.EvaluateIssue 决定，
// handler 不得用本类型的错误替代策略结论。
type Error struct {
	Code    string
	Status  int
	Message string
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// AsError 把任意 error 归一化为 *Error；非领域错误返回 nil。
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

// ErrIssueNotFound 是 Issue 不存在/已软删除（404 issue_not_found）。
func ErrIssueNotFound() *Error {
	return domainError("issue_not_found", http.StatusNotFound, "Issue 不存在")
}

// ErrCommentNotFound 是评论不存在/已软删除（404 comment_not_found）。
func ErrCommentNotFound() *Error {
	return domainError("comment_not_found", http.StatusNotFound, "评论不存在")
}

// ErrLabelNotFound 是标签不存在或不属于该作品（404 label_not_found）。
func ErrLabelNotFound() *Error {
	return domainError("label_not_found", http.StatusNotFound, "标签不存在")
}

// ErrIssueLocked 是 Issue 已锁定（409 issue_locked）。
func ErrIssueLocked() *Error {
	return domainError("issue_locked", http.StatusConflict, "Issue 已锁定，仅作品所有者或管理员可以评论")
}

// ErrIssuesDisabled 是作品关闭了 Issues（409 issues_disabled）。
func ErrIssuesDisabled() *Error {
	return domainError("issues_disabled", http.StatusConflict, "该作品未开启 Issues")
}

// ErrInvalidState 是状态机/固定版本校验失败（409 invalid_state）。
func ErrInvalidState(message string) *Error {
	return domainError("invalid_state", http.StatusConflict, message)
}

// ErrWorkArchived 是归档冻结（409 work_archived）。
func ErrWorkArchived() *Error {
	return domainError("work_archived", http.StatusConflict, "作品已归档，Issue 只读")
}

// ErrWorkTakenDown 是下架冻结（410 work_taken_down）。
func ErrWorkTakenDown() *Error {
	return domainError("work_taken_down", http.StatusGone, "作品已下架，Issue 只读")
}

// ErrRateLimited 是 24h 限流（429 rate_limited）。
func ErrRateLimited(message string) *Error {
	return domainError("rate_limited", http.StatusTooManyRequests, message)
}

// ErrLabelExists 是作品内标签重名（409 label_exists）。
func ErrLabelExists() *Error {
	return domainError("label_exists", http.StatusConflict, "作品内已存在同名标签")
}

// ErrWorkNotFound 是作品不存在（404 not_found）。
func ErrWorkNotFound() *Error {
	return domainError("not_found", http.StatusNotFound, "作品不存在")
}

// ErrForbidden 是产品规则拒绝（403 forbidden），用于作者/所有者身份不匹配等非可见性授权。
func ErrForbidden(message string) *Error {
	return domainError("forbidden", http.StatusForbidden, message)
}

// ErrVersionNotFound 是版本不存在或不属于目标作品（404 version_not_found）。
func ErrVersionNotFound() *Error {
	return domainError("version_not_found", http.StatusNotFound, "指定版本不存在或不属于该作品")
}
