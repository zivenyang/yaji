package api

import (
	"time"

	"yaji/internal/model"
)

// 本文件是 P2 举报/管理员治理 HTTP 契约类型（docs/api-contract.md §6.2/§6.4）。

// submitReportRequest 是 POST /api/works/{workId}/reports 的请求体。
type submitReportRequest struct {
	TargetType string `json:"targetType"`
	TargetID   string `json:"targetId"`
	Category   string `json:"category"`
	Detail     string `json:"detail"`
	VersionID  string `json:"versionId"`
}

// reportWorkRef 是举报目标作品定位（只含公开标题）。
type reportWorkRef struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// reportView 是提交者表示：不含 reporter/internalReason/handledBy。
type reportView struct {
	ID            string        `json:"id"`
	TargetType    string        `json:"targetType"`
	TargetID      *string       `json:"targetId"`
	TargetTopicID *string       `json:"targetTopicId"`
	Work          reportWorkRef `json:"work"`
	VersionID     *string       `json:"versionId"`
	Category      string        `json:"category"`
	Detail        string        `json:"detail"`
	Status        string        `json:"status"`
	Resolution    *string       `json:"resolution"`
	CreatedAt     time.Time     `json:"createdAt"`
	UpdatedAt     time.Time     `json:"updatedAt"`
	HandledAt     *time.Time    `json:"handledAt"`
}

// adminReportView 是管理员表示：额外含举报人、内部理由与处置人。
type adminReportView struct {
	reportView
	Reporter       model.UserRef  `json:"reporter"`
	InternalReason *string        `json:"internalReason"`
	HandledBy      *model.UserRef `json:"handledBy"`
}

// reportListResponse 是提交者举报列表响应。
type reportListResponse struct {
	Items      []reportView `json:"items"`
	NextCursor string       `json:"nextCursor,omitempty"`
}

// adminReportListResponse 是管理员举报队列响应。
type adminReportListResponse struct {
	Items      []adminReportView `json:"items"`
	NextCursor string            `json:"nextCursor,omitempty"`
}

// reportSubmitResponse 是提交举报响应（提交者表示，不含内部理由）。
type reportSubmitResponse struct {
	Report      reportView `json:"report"`
	OperationID string     `json:"operationId,omitempty"`
}

// reportMutationResponse 是管理员处置举报响应（管理员表示）。
type reportMutationResponse struct {
	Report      adminReportView `json:"report"`
	OperationID string          `json:"operationId,omitempty"`
}

// decideReportRequest 是管理员处置举报请求体。
type decideReportRequest struct {
	Decision       string `json:"decision"`
	InternalReason string `json:"internalReason"`
	Resolution     string `json:"resolution"`
}

// adminModerateIssueRequest 是管理员 hide/unhide Issue 请求体。
type adminModerateIssueRequest struct {
	Action string `json:"action"`
	Reason string `json:"reason"`
}

// adminDeleteIssueCommentRequest 是管理员删除违规评论请求体。
type adminDeleteIssueCommentRequest struct {
	Reason string `json:"reason"`
}
