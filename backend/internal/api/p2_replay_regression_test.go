package api

// P2 独立评审 P1-2 回归：Issue/评论隐藏或软删后，幂等重放不得返回旧正文。
// 这里直接验证 replay 目标的当前授权；完整 HTTP 路径由 p2-e2e 覆盖。

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"yaji/internal/httpx"
)

func TestP2ReplayHiddenIssueTargetDenied(t *testing.T) {
	s := p2HTTPTestServer(t)
	owner := p2SeedUser(t, s.Store, "Replay 所有者", "member")
	author := p2SeedUser(t, s.Store, "Replay 作者", "member")
	admin := p2SeedUser(t, s.Store, "Replay 管理员", "admin")
	workID := p2SeedWork(t, s.Store, owner.ID, "public", "public", true)
	issue := p2CreateIssue(t, s, author, workID, "隐藏后不得重放")

	rec := httptest.NewRecorder()
	s.handleAdminModerateIssue(rec, p2ActorRequest(t, http.MethodPost, "/api/admin/issues/"+issue.ID+"/moderate", &admin,
		map[string]any{"action": "hide", "reason": "评审回归"}, map[string]string{"issueId": issue.ID}))
	if rec.Code != http.StatusOK {
		t.Fatalf("隐藏 Issue 失败: %d %s", rec.Code, rec.Body.String())
	}
	work, err := s.getWork(context.Background(), workID)
	if err != nil {
		t.Fatalf("读取作品失败: %v", err)
	}
	body := `{"issue":{"id":"` + issue.ID + `"},"operationId":"op_replay"}`
	req := p2ActorRequest(t, http.MethodPost, "/api/works/"+workID+"/issues", &author,
		map[string]any{"title": "隐藏后不得重放", "body": "敏感正文"}, map[string]string{"workId": workID})
	if err := s.replayIssueTarget(req.Context(), req, work, issue.ID, ""); err == nil {
		t.Fatal("隐藏 Issue 后 replay 仍允许返回旧结果")
	} else {
		var ae *httpx.APIError
		if !errors.As(err, &ae) || ae.Code != "issue_not_found" {
			t.Fatalf("应返回 issue_not_found，实际 %v", err)
		}
	}
	if err := s.replayGuard(req, body); err == nil {
		t.Fatal("replayGuard 未拦截隐藏 Issue 的旧成功体")
	}
}

func TestP2ReplayDeletedCommentTargetDenied(t *testing.T) {
	s := p2HTTPTestServer(t)
	owner := p2SeedUser(t, s.Store, "Replay 评论所有者", "member")
	author := p2SeedUser(t, s.Store, "Replay 评论作者", "member")
	other := p2SeedUser(t, s.Store, "Replay 评论者", "member")
	workID := p2SeedWork(t, s.Store, owner.ID, "public", "public", true)
	issue := p2CreateIssue(t, s, author, workID, "评论软删后不得重放")

	rec := httptest.NewRecorder()
	s.handleCreateIssueComment(rec, p2ActorRequest(t, http.MethodPost, "/api/issues/"+issue.ID+"/comments", &other,
		map[string]any{"body": "将被删除的评论"}, map[string]string{"issueId": issue.ID}))
	if rec.Code != http.StatusCreated {
		t.Fatalf("创建评论失败: %d %s", rec.Code, rec.Body.String())
	}
	var comment issueCommentMutationResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &comment); err != nil {
		t.Fatalf("解析评论失败: %v", err)
	}
	rec = httptest.NewRecorder()
	s.handleDeleteIssueComment(rec, p2ActorRequest(t, http.MethodDelete,
		"/api/issues/"+issue.ID+"/comments/"+comment.Comment.ID, &owner, nil,
		map[string]string{"issueId": issue.ID, "commentId": comment.Comment.ID}))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("所有者删除评论失败: %d %s", rec.Code, rec.Body.String())
	}
	work, err := s.getWork(context.Background(), workID)
	if err != nil {
		t.Fatalf("读取作品失败: %v", err)
	}
	req := p2ActorRequest(t, http.MethodPost, "/api/issues/"+issue.ID+"/comments", &other,
		map[string]any{"body": "将被删除的评论"}, map[string]string{"issueId": issue.ID})
	if err := s.replayIssueTarget(req.Context(), req, work, issue.ID, comment.Comment.ID); err == nil {
		t.Fatal("软删评论后 replay 仍允许返回旧评论正文")
	}
}
