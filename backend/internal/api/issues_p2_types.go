package api

import (
	"encoding/json"
	"time"

	"yaji/internal/issues"
	"yaji/internal/model"
)

// 本文件是 P2 Issues HTTP 契约类型（docs/api-contract.md §6.1）。
// 只放本 owner 的 P2 类型，避免改 model.go 与平台文件；严格 JSON 由 httpx.DecodeJSON 保证。

// issueLabelView 是 Issue 标签表示。
type issueLabelView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description"`
}

// issueCapabilitiesView 是当前查看者对单条 Issue 的能力位（全部来自 policy 决策）。
type issueCapabilitiesView struct {
	CanEdit          bool `json:"canEdit"`
	CanComment       bool `json:"canComment"`
	CanClose         bool `json:"canClose"`
	CanReopen        bool `json:"canReopen"`
	CanLock          bool `json:"canLock"`
	CanManage        bool `json:"canManage"`
	CanDelete        bool `json:"canDelete"`
	CanSetVisibility bool `json:"canSetVisibility"`
}

// issueView 是 Issue 列表项/详情主体（契约 IssueView）。
type issueView struct {
	ID                 string                     `json:"id"`
	WorkID             string                     `json:"workId"`
	Number             int                        `json:"number"`
	Title              string                     `json:"title"`
	Body               string                     `json:"body"`
	Author             model.UserRef              `json:"author"`
	State              string                     `json:"state"`
	StateReason        *string                    `json:"stateReason"`
	Visibility         string                     `json:"visibility"`
	Locked             bool                       `json:"locked"`
	VersionContextID   *string                    `json:"versionContextId"`
	FixedVersionID     *string                    `json:"fixedVersionId"`
	AuthorVerification *issues.AuthorVerification `json:"authorVerification,omitempty"`
	Labels             []issueLabelView           `json:"labels"`
	Assignees          []model.UserRef            `json:"assignees"`
	CommentCount       int64                      `json:"commentCount"`
	Hidden             bool                       `json:"hidden"`
	HiddenReason       *string                    `json:"hiddenReason,omitempty"` // 仅管理员表示
	CreatedAt          time.Time                  `json:"createdAt"`
	UpdatedAt          time.Time                  `json:"updatedAt"`
	EditedAt           *time.Time                 `json:"editedAt"`
	ClosedAt           *time.Time                 `json:"closedAt"`
	ClosedBy           *string                    `json:"closedBy"`
	Capabilities       issueCapabilitiesView      `json:"capabilities"`
}

// issueCommentView 是评论表示（软删除评论不返回）。
type issueCommentView struct {
	ID        string        `json:"id"`
	IssueID   string        `json:"issueId"`
	Author    model.UserRef `json:"author"`
	Body      string        `json:"body"`
	CreatedAt time.Time     `json:"createdAt"`
	EditedAt  *time.Time    `json:"editedAt"`
}

// issueEventView 是时间线事件表示；payload 由领域包记录前后值。
type issueEventView struct {
	ID        string          `json:"id"`
	Type      string          `json:"type"`
	Actor     *model.UserRef  `json:"actor"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt time.Time       `json:"createdAt"`
}

// issueDetailResponse 是 GET 详情的响应（契约：{issue,comments,timeline}）。
type issueDetailResponse struct {
	SourceTopics []topicRef         `json:"sourceTopics,omitempty"`
	Fix          *fixRelease        `json:"fix,omitempty"`
	Issue        issueView          `json:"issue"`
	Comments     []issueCommentView `json:"comments"`
	Timeline     []issueEventView   `json:"timeline"`
}

// issueListResponse 是 Issue 列表响应。
type issueListResponse struct {
	Items       []issueView `json:"items"`
	NextCursor  string      `json:"nextCursor,omitempty"`
	OpenCount   int64       `json:"openCount"`
	ClosedCount int64       `json:"closedCount"`
}

// issueMutationResponse 是写动作响应（额外 operationId 便于续办/审计定位）。
type issueMutationResponse struct {
	Issue       issueView `json:"issue"`
	OperationID string    `json:"operationId,omitempty"`
	// Outcome 是类型化领域结果（kind=applied 等）；历史客户端可忽略。
	Outcome map[string]any `json:"outcome,omitempty"`
}

// issueCommentMutationResponse 是评论写动作响应。
type issueCommentMutationResponse struct {
	Comment     issueCommentView `json:"comment"`
	OperationID string           `json:"operationId,omitempty"`
}

// issueLabelListResponse 是标签列表响应。
type issueLabelListResponse struct {
	Items []issueLabelView `json:"items"`
}

// issueLabelMutationResponse 是标签写动作响应。
type issueLabelMutationResponse struct {
	Label       issueLabelView `json:"label"`
	OperationID string         `json:"operationId,omitempty"`
}

// createIssueRequest 是 POST /api/works/{workId}/issues 的请求体。
type createIssueRequest struct {
	Title            string `json:"title"`
	Body             string `json:"body"`
	Visibility       string `json:"visibility"`
	VersionContextID string `json:"versionContextId"`
}

// nullableString 区分“字段缺省”与“显式 null”（fixedVersionId 用 null 清空）。
type nullableString struct {
	Set   bool
	Value *string
}

// UnmarshalJSON 实现显式 null 与字符串两种形态。
func (n *nullableString) UnmarshalJSON(data []byte) error {
	n.Set = true
	if string(data) == "null" {
		n.Value = nil
		return nil
	}
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	n.Value = &s
	return nil
}

// patchIssueRequest 是 PATCH Issue 的严格请求体（指针区分设置/缺省）。
type patchIssueRequest struct {
	ExpectedSnapshot json.RawMessage `json:"expectedSnapshot"`
	Title            *string         `json:"title"`
	Body             *string         `json:"body"`
	State            *string         `json:"state"`
	StateReason      *string         `json:"stateReason"`
	Locked           *bool           `json:"locked"`
	Labels           *[]string       `json:"labels"`
	Assignees        *[]string       `json:"assignees"`
	Visibility       *string         `json:"visibility"`
	FixedVersionID   nullableString  `json:"fixedVersionId"`
	Deleted          *bool           `json:"deleted"`
}

// hasAnyField 报告 PATCH 是否至少设置了一个字段。
func (p *patchIssueRequest) hasAnyField() bool {
	return p.Title != nil || p.Body != nil || p.State != nil || p.StateReason != nil ||
		p.Locked != nil || p.Labels != nil || p.Assignees != nil || p.Visibility != nil ||
		p.FixedVersionID.Set || p.Deleted != nil
}

// createIssueCommentRequest 是发表评论请求体。
type createIssueCommentRequest struct {
	Body string `json:"body"`
}

// patchIssueCommentRequest 是编辑评论请求体。
type patchIssueCommentRequest struct {
	Body string `json:"body"`
}

// createIssueLabelRequest 是新建标签请求体。
type createIssueLabelRequest struct {
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description"`
}

// patchIssueLabelRequest 是编辑标签请求体（指针区分缺省）。
type patchIssueLabelRequest struct {
	Name        *string `json:"name"`
	Color       *string `json:"color"`
	Description *string `json:"description"`
}
