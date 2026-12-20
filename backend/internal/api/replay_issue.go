package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"yaji/internal/access"
	"yaji/internal/auth"
	"yaji/internal/httpx"
	"yaji/internal/issues"
	"yaji/internal/mcp"
	"yaji/internal/model"
	"yaji/internal/policy"
)

// Only the compact deletion receipt is recoverable. In particular, legacy
// responses containing an Issue or a comment must still pass the read policy.
type issueDeletionReceipt struct {
	WorkID      string `json:"workId"`
	IssueID     string `json:"issueId"`
	Number      int    `json:"number"`
	Deleted     bool   `json:"deleted"`
	OperationID string `json:"operationId,omitempty"`
}

func deletionReceipt(raw []byte) (issueDeletionReceipt, bool) {
	var receipt issueDeletionReceipt
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	ok := json.Valid(raw) && dec.Decode(&receipt) == nil && receipt.Deleted &&
		receipt.WorkID != "" && receipt.IssueID != "" && receipt.Number > 0
	return receipt, ok
}

// The idempotency principal or the operation row establishes who performed
// the deletion. Check current ownership and the exact tombstone as well.
func (s *Server) deletionReceiptVisible(ctx context.Context, actor *auth.Actor, receipt issueDeletionReceipt) bool {
	var visible bool
	err := s.Store.QueryRow(ctx, `select exists(select 1 from issues i join works w on w.id=i.work_id
		where w.owner_id=$1 and i.work_id=$2 and i.id=$3 and i.number=$4 and i.deleted_at is not null)`,
		actor.ID(), receipt.WorkID, receipt.IssueID, receipt.Number).Scan(&visible)
	return err == nil && visible
}

// replayIssueIDs extracts the current Issue/comment target from an HTTP write
// path. For a create response there is no target in the path yet, so the
// stored success body is used to find the created Issue/comment.
func replayIssueIDs(path, body string) (issueID, commentID string) {
	path = strings.Trim(path, "/")
	parts := strings.Split(path, "/")
	for i, part := range parts {
		switch part {
		case "issues":
			if i+1 < len(parts) {
				issueID = parts[i+1]
				if issueID == "comments" || issueID == "" {
					issueID = ""
				}
				if i+2 < len(parts) && parts[i+2] == "comments" && i+3 < len(parts) {
					commentID = parts[i+3]
				}
			}
		case "comments":
			if issueID != "" && i+1 < len(parts) {
				commentID = parts[i+1]
			}
		}
	}
	// POST /api/works/{workId}/issues has no Issue id in the path.
	if issueID == "" && body != "" {
		issueID = issueIDFromReplayBody(body)
	}
	// POST /api/issues/{id}/comments has no comment id in the path.
	if commentID == "" && body != "" && strings.HasSuffix(path, "/comments") {
		commentID = commentIDFromReplayBody(body)
	}
	return issueID, commentID
}

func issueIDFromReplayBody(body string) string {
	var v struct {
		Issue struct {
			ID string `json:"id"`
		} `json:"issue"`
		IssueID string `json:"issueId"`
	}
	if json.Unmarshal([]byte(body), &v) == nil {
		if v.Issue.ID != "" {
			return v.Issue.ID
		}
		return v.IssueID
	}
	return ""
}

func commentIDFromReplayBody(body string) string {
	var v struct {
		Comment struct {
			ID string `json:"id"`
		} `json:"comment"`
		CommentID string `json:"commentId"`
	}
	if json.Unmarshal([]byte(body), &v) == nil {
		if v.Comment.ID != "" {
			return v.Comment.ID
		}
		return v.CommentID
	}
	return ""
}

// replayIssueTarget re-checks the *current* read policy of the Issue/comment
// before a stored success response is replayed. Without this a cached 201 can
// keep exposing a body after an administrator hides the Issue or soft-deletes
// a comment.
func (s *Server) replayIssueTarget(ctx context.Context, r *http.Request, work *model.Work, issueID, commentID string) error {
	issueID = strings.TrimSpace(issueID)
	if issueID == "" {
		return nil
	}
	actor := s.actor(r)
	viewerID := ""
	if actor != nil {
		viewerID = actor.User.ID
	}
	svc := s.issueService()

	var issue *issues.Issue
	var err error
	if work == nil {
		// /api/issues/{id}/... has no work id in the path. Only an iss_ id can
		// be resolved without a work scope; numeric ids need a work context.
		if !strings.HasPrefix(issueID, "iss_") {
			return httpx.Err(http.StatusNotFound, "issue_not_found", "Issue 不存在")
		}
		issue, err = svc.GetByID(ctx, issueID, viewerID)
		if err != nil {
			return httpx.Err(http.StatusNotFound, "issue_not_found", "Issue 不存在")
		}
		work, err = s.getWork(ctx, issue.WorkID)
		if err != nil {
			return httpx.Err(http.StatusNotFound, "issue_not_found", "Issue 不存在")
		}
	} else if strings.HasPrefix(issueID, "iss_") {
		issue, err = svc.GetByID(ctx, issueID, viewerID)
		if err == nil && issue.WorkID != work.ID {
			return httpx.Err(http.StatusNotFound, "issue_not_found", "Issue 不存在")
		}
	} else {
		number, nerr := strconv.Atoi(issueID)
		if nerr != nil || number < 1 {
			return httpx.Err(http.StatusNotFound, "issue_not_found", "Issue 不存在")
		}
		issue, err = svc.GetByNumber(ctx, work.ID, number, viewerID)
	}
	if err != nil {
		return httpx.Err(http.StatusNotFound, "issue_not_found", "Issue 不存在")
	}

	d := policy.EvaluateIssue(access.FromActor(actor), s.issueWorkFacts(work), issuePolicyFacts(issue), policy.ActionReadIssue)
	if !d.Allowed {
		status := d.HTTPStatus
		if d.ErrorCode == "work_taken_down" && s.Cfg.TakedownPublicStatus == "404" {
			status = http.StatusNotFound
		}
		msg := d.Message
		if msg == "" {
			msg = "Issue 不存在"
		}
		return httpx.Err(status, d.ErrorCode, msg)
	}

	if err := s.replayIssueScopeError(r, work, issue); err != nil {
		return err
	}
	if commentID != "" {
		comment, cerr := svc.GetComment(ctx, issue.ID, commentID)
		if cerr != nil || comment.DeletedAt != nil {
			return issues.ErrCommentNotFound()
		}
	}
	return nil
}

// replayIssueScopeError 重新校验重放动作当前所需的写 scope，而不是用
// feedback/publish 的并集放过 owner 管理动作。
func (s *Server) replayIssueScopeError(r *http.Request, work *model.Work, issue *issues.Issue) error {
	actor := s.actor(r)
	if actor == nil {
		return httpx.Err(http.StatusUnauthorized, "unauthorized", "重放写请求需要有效身份")
	}
	path := r.URL.Path
	if !strings.Contains(path, "issues") {
		return nil
	}
	if strings.Contains(path, "/comments") {
		if r.Method == http.MethodDelete && actor.User.ID == work.OwnerID && actor.User.ID != issue.AuthorID {
			if !actor.HasScope(auth.ScopePublish) {
				return httpx.Err(http.StatusForbidden, "insufficient_scope", "当前授权缺少作用域 yaji:publish")
			}
			return nil
		}
		if !actor.HasScope(auth.ScopeFeedback) {
			return httpx.Err(http.StatusForbidden, "insufficient_scope", "当前授权缺少作用域 yaji:feedback")
		}
		return nil
	}
	if r.Method == http.MethodPost && strings.HasSuffix(path, "/issues") {
		if !actor.HasScope(auth.ScopeFeedback) {
			return httpx.Err(http.StatusForbidden, "insufficient_scope", "当前授权缺少作用域 yaji:feedback")
		}
		return nil
	}
	if r.Method == http.MethodPatch || r.Method == http.MethodDelete {
		if actor.User.ID == work.OwnerID {
			if !actor.HasScope(auth.ScopePublish) {
				return httpx.Err(http.StatusForbidden, "insufficient_scope", "当前授权缺少作用域 yaji:publish")
			}
			return nil
		}
		if !actor.HasScope(auth.ScopeFeedback) {
			return httpx.Err(http.StatusForbidden, "insufficient_scope", "当前授权缺少作用域 yaji:feedback")
		}
	}
	return nil
}

// replayIssueMCPTarget applies the same current-read check for MCP replays.
func (s *Server) replayIssueMCPTarget(ctx context.Context, r *http.Request, actor *auth.Actor, name string, args map[string]any, body string) *mcp.ToolError {
	if actor == nil {
		return toolErr("unauthorized", "重放写请求需要有效身份", errorNextSteps("unauthorized"))
	}
	workID, _ := args["workId"].(string)
	issueID, _ := args["issueId"].(string)
	commentID, _ := args["commentId"].(string)
	if name == "yaji_manage_issue" && args["deleted"] == true {
		var saved struct {
			Object      json.RawMessage `json:"object"`
			ObjectID    string          `json:"objectId"`
			OperationID string          `json:"operationId"`
		}
		if err := json.Unmarshal([]byte(body), &saved); err != nil {
			return toolErr("internal", "无法核对删除回执", nil)
		}
		receipt, ok := deletionReceipt(saved.Object)
		if !ok || saved.OperationID == "" || receipt.OperationID != saved.OperationID || receipt.IssueID != saved.ObjectID ||
			receipt.WorkID != workID || float64(receipt.Number) != args["number"] || !s.deletionReceiptVisible(ctx, actor, receipt) {
			return toolErr("issue_not_found", "原删除回执不可见", errorNextSteps("issue_not_found"))
		}
		return nil
	}
	if name == "yaji_record_version_evidence" {
		// A task-only submission has no issue number in its arguments.
		var stored struct {
			Object json.RawMessage `json:"object"`
		}
		if json.Unmarshal([]byte(body), &stored) != nil {
			return toolErr("internal", "无法核对验证记录", nil)
		}
		issueID = issueIDFromReplayBody(string(stored.Object))
	}
	// A create response has no id in arguments; use the stored result.
	if issueID == "" && (name == "yaji_create_issue" || name == "yaji_comment_issue") {
		issueID, commentID = replayIssueIDs("", body)
	}
	if name == "yaji_comment_issue" && commentID == "" {
		commentID = commentIDFromReplayBody(body)
	}
	if issueID == "" && (name == "yaji_update_issue" || name == "yaji_manage_issue") {
		if number, ok := args["number"].(float64); ok {
			issueID = strconv.Itoa(int(number))
		}
	}
	if issueID == "" {
		return nil
	}
	var work *model.Work
	if workID != "" {
		var err error
		work, err = s.getWork(ctx, workID)
		if err != nil {
			return toolErr("not_found", "作品不存在（目标已删除）", errorNextSteps("not_found"))
		}
	}
	if err := s.replayIssueTarget(ctx, r, work, issueID, commentID); err != nil {
		var ae *httpx.APIError
		if errors.As(err, &ae) {
			return toolErr(ae.Code, ae.Message, errorNextSteps(ae.Code))
		}
		if de := issues.AsError(err); de != nil {
			return toolErr(de.Code, de.Message, errorNextSteps(de.Code))
		}
		return toolErr("internal", "重放校验失败", nil)
	}
	return nil
}

// replayIssueHTTPGuard is called after the generic work/version replay guard
// for non-admin HTTP writes.
func (s *Server) replayIssueHTTPGuard(ctx context.Context, r *http.Request, work *model.Work, body string) error {
	switch r.Method {
	case http.MethodPost, http.MethodPatch, http.MethodDelete, http.MethodPut:
	default:
		return nil
	}
	issueID, commentID := replayIssueIDs(r.URL.Path, body)
	if issueID == "" {
		return nil
	}
	if r.Method == http.MethodPatch && work != nil && commentID == "" && strings.Contains(r.URL.Path, "/issues/") {
		if receipt, ok := deletionReceipt([]byte(body)); ok {
			actor, err := s.requireScope(r, auth.ScopePublish)
			if err != nil {
				return err
			}
			number, _ := strconv.Atoi(issueID)
			if receipt.OperationID == "" || receipt.WorkID != work.ID || (receipt.IssueID != issueID && receipt.Number != number) || !s.deletionReceiptVisible(ctx, actor, receipt) {
				return s.notFound()
			}
			return nil
		}
	}
	return s.replayIssueTarget(ctx, r, work, issueID, commentID)
}
