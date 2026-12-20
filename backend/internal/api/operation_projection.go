package api

// 历史结果披露规则（P2-5 / §2.9）。
//
// 重放、幂等冲突提示与 GET /api/operations/{id} / yaji_get_operation 共用同一
// 投影：按当前授权和目标事实重新判定；操作所有权不代表仍有权查看原对象。
// 当前不能披露时返回 redacted，不返回旧正文或目标引用。

import (
	"context"
	"encoding/json"
	"strings"

	"yaji/internal/access"
	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/model"
	"yaji/internal/policy"
	worktopics "yaji/internal/topics"
)

// operationRefs 从操作的目标与结果中提取需要复核的引用。
func (s *Server) operationRefs(ctx context.Context, op *model.Operation) (workID, versionID, issueID, uploadID string) {
	if op == nil {
		return "", "", "", ""
	}
	targetType := ""
	if op.TargetType != nil {
		targetType = *op.TargetType
	}
	targetID := ""
	if op.TargetID != nil {
		targetID = *op.TargetID
	}
	switch targetType {
	case "work":
		workID = targetID
	case "version":
		versionID = targetID
	case "issue":
		issueID = targetID
	case "upload":
		uploadID = targetID
	}
	var payload map[string]any
	if len(op.Result) > 0 {
		_ = json.Unmarshal(op.Result, &payload)
	}
	if v, ok := payload["workId"].(string); ok && workID == "" {
		workID = v
	}
	if v, ok := payload["versionId"].(string); ok && versionID == "" {
		versionID = v
	}
	if v, ok := payload["issueId"].(string); ok && issueID == "" {
		issueID = v
	}
	if v, ok := payload["uploadId"].(string); ok && uploadID == "" {
		uploadID = v
	}
	if v, ok := payload["objectId"].(string); ok {
		switch {
		case strings.HasPrefix(v, "wk_") && workID == "":
			workID = v
		case strings.HasPrefix(v, "ver_") && versionID == "":
			versionID = v
		case strings.HasPrefix(v, "iss_") && issueID == "":
			issueID = v
		case strings.HasPrefix(v, "up_") && uploadID == "":
			uploadID = v
		}
	}
	return workID, versionID, issueID, uploadID
}

// A public work can contain hidden or internal Issues. Read the current
// participation and moderation facts before disclosing even an old reference.
func (s *Server) canDiscloseIssue(ctx context.Context, actor *auth.Actor, workID, issueID, commentID string) bool {
	svc := s.issueService()
	issue, err := svc.GetByID(ctx, issueID, actor.ID())
	if err != nil || (workID != "" && issue.WorkID != workID) {
		return false
	}
	work, err := s.getWork(ctx, issue.WorkID)
	if err != nil || !policy.EvaluateIssue(access.FromActor(actor), s.issueWorkFacts(work), issuePolicyFacts(issue), policy.ActionReadIssue).Allowed {
		return false
	}
	if commentID != "" {
		comment, err := svc.GetComment(ctx, issue.ID, commentID)
		return err == nil && comment.DeletedAt == nil
	}
	return true
}

// canDiscloseOperation 按当前授权与目标事实判定旧结果能否披露。
func (s *Server) canDiscloseOperation(ctx context.Context, actor *auth.Actor, op *model.Operation) bool {
	if actor == nil || op == nil {
		return false
	}
	if op.Action == "mcp:yaji_manage_topic_issue" || op.Action == "POST /api/topics/{topicId}/issues" {
		var receipt topicIssueReceipt
		return json.Unmarshal(op.Result, &receipt) == nil && s.topicReceiptVisible(ctx, actor, receipt)
	}
	if op.Action == "mcp:yaji_get_topic" {
		var result struct {
			ObjectID string `json:"objectId"`
		}
		if json.Unmarshal(op.Result, &result) != nil || result.ObjectID == "" {
			return false
		}
		topic, err := db.One[worktopics.Topic](ctx, s.Store, `select id,work_id,author_id,hidden_at from work_topics where id=$1`, result.ObjectID)
		if err != nil {
			return false
		}
		work, err := s.getWork(ctx, topic.WorkID)
		return err == nil && policy.EvaluateTopic(access.FromActor(actor), access.IssueWork(work), topicPolicyFacts(topic), policy.ActionReadTopic).Allowed
	}
	if op.Action == "mcp:yaji_manage_issue" || op.Action == "PATCH /api/works/{workId}/issues/{number}" {
		if receipt, ok := deletionReceipt(op.Result); ok {
			return op.Status == "succeeded" && ptrValue(op.ActorID) == actor.ID() &&
				actor.HasScope(auth.ScopeRead) && s.deletionReceiptVisible(ctx, actor, receipt)
		}
	}
	workID, versionID, issueID, uploadID := s.operationRefs(ctx, op)
	// A successful DELETE receipt records the actor's own action, not the old discussion.
	ownDelete := op.Status == "succeeded" && strings.HasPrefix(op.Action, "DELETE ") && ptrValue(op.ActorID) == actor.ID()
	if issueID != "" && !ownDelete && !s.canDiscloseIssue(ctx, actor, workID, issueID, "") {
		return false
	}
	if actor.IsAdmin() {
		return true
	}
	if workID == "" && versionID == "" && issueID == "" && uploadID == "" {
		// 结果摘要没有可复核的目标引用（部分 MCP 操作只存 operationId）：无法按
		// 当前授权和目标事实确认调用者仍有权查看原对象，按 fail-closed 不披露旧
		// 结果/目标引用，也不在幂等冲突中给出 originalOperationId。
		return false
	}
	if versionID != "" && workID == "" {
		_ = s.Store.QueryRow(ctx, `select work_id from work_versions where id=$1`, versionID).Scan(&workID)
	}
	if issueID != "" && workID == "" {
		_ = s.Store.QueryRow(ctx, `select work_id from issues where id=$1`, issueID).Scan(&workID)
	}
	if workID != "" {
		work, err := s.getWork(ctx, workID)
		if err != nil || !canReadWork(actor, work) {
			return false
		}
		if versionID != "" {
			version, verr := s.getVersionInWork(ctx, work.ID, versionID)
			if verr != nil || !canReadVersion(actor, work, version) {
				return false
			}
		}
	}
	if uploadID != "" {
		var ownerID string
		if err := s.Store.QueryRow(ctx, `select owner_id from uploads where id=$1`, uploadID).Scan(&ownerID); err != nil {
			return false
		}
		if ownerID != actor.User.ID && !actor.IsAdmin() {
			return false
		}
	}
	return true
}

// projectOperationForViewer 返回可披露的结果/错误与是否已被脱敏。
func (s *Server) projectOperationForViewer(ctx context.Context, actor *auth.Actor, op *model.Operation) (json.RawMessage, json.RawMessage, bool) {
	if s.canDiscloseOperation(ctx, actor, op) {
		return op.Result, op.Error, false
	}
	return nil, nil, true
}

// canDiscloseResultRefs 复核一段结果 JSON 中引用的对象当前是否仍可读。
func (s *Server) canDiscloseResultRefs(ctx context.Context, actor *auth.Actor, result map[string]any) bool {
	if actor == nil {
		return false
	}
	workID, _ := result["workId"].(string)
	versionID, _ := result["versionId"].(string)
	issueID, _ := result["issueId"].(string)
	uploadID, _ := result["uploadId"].(string)
	if objectID, ok := result["objectId"].(string); ok {
		switch {
		case strings.HasPrefix(objectID, "wk_"):
			workID = objectID
		case strings.HasPrefix(objectID, "ver_"):
			versionID = objectID
		case strings.HasPrefix(objectID, "iss_"):
			issueID = objectID
		case strings.HasPrefix(objectID, "up_"):
			uploadID = objectID
		}
	}
	// MCP wraps the created Issue or comment inside object. A creation
	// request has no ID yet, so its arguments alone cannot guard a replay.
	obj, _ := result["object"].(map[string]any)
	commentID := ""
	if issue, ok := obj["issue"].(map[string]any); ok {
		issueID = mapString(issue, "id")
	} else if comment, ok := obj["comment"].(map[string]any); ok {
		issueID, commentID = mapString(comment, "issueId"), mapString(comment, "id")
	}
	if issueID != "" && !s.canDiscloseIssue(ctx, actor, workID, issueID, commentID) {
		return false
	}
	if actor.IsAdmin() {
		return true
	}
	if versionID != "" && workID == "" {
		_ = s.Store.QueryRow(ctx, `select work_id from work_versions where id=$1`, versionID).Scan(&workID)
	}
	if issueID != "" && workID == "" {
		_ = s.Store.QueryRow(ctx, `select work_id from issues where id=$1`, issueID).Scan(&workID)
	}
	if workID != "" {
		work, err := s.getWork(ctx, workID)
		if err != nil || !canReadWork(actor, work) {
			return false
		}
		if versionID != "" {
			version, verr := s.getVersionInWork(ctx, work.ID, versionID)
			if verr != nil || !canReadVersion(actor, work, version) {
				return false
			}
		}
	}
	if uploadID != "" {
		var ownerID string
		if err := s.Store.QueryRow(ctx, `select owner_id from uploads where id=$1`, uploadID).Scan(&ownerID); err != nil || ownerID != actor.User.ID {
			return false
		}
	}
	return true
}
