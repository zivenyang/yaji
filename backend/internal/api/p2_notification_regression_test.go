package api

// P2 独立评审 P2-1 回归：Issue 隐藏后，历史通知不得继续暴露 issueId/title。
import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestP2NotificationsHideAfterIssueLoss(t *testing.T) {
	s := p2HTTPTestServer(t)
	owner := p2SeedUser(t, s.Store, "通知所有者", "member")
	author := p2SeedUser(t, s.Store, "通知作者", "member")
	assignee := p2SeedUser(t, s.Store, "通知指派", "member")
	admin := p2SeedUser(t, s.Store, "通知管理员", "admin")
	workID := p2SeedWork(t, s.Store, owner.ID, "public", "public", true)
	issue := p2CreateIssue(t, s, author, workID, "隐藏后通知不应泄漏")

	rec := httptest.NewRecorder()
	s.handlePatchIssue(rec, p2ActorRequest(t, http.MethodPatch, "/api/works/"+workID+"/issues/1", &owner,
		map[string]any{"assignees": []string{assignee.ID}}, map[string]string{"workId": workID, "number": "1"}))
	if rec.Code != http.StatusOK {
		t.Fatalf("指派 Issue 失败: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handleListNotifications(rec, p2ActorRequest(t, http.MethodGet, "/api/me/notifications?limit=50", &assignee, nil, nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), issue.ID) {
		t.Fatalf("隐藏前应能看到指派通知: %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	s.handleAdminModerateIssue(rec, p2ActorRequest(t, http.MethodPost, "/api/admin/issues/"+issue.ID+"/moderate", &admin,
		map[string]any{"action": "hide", "reason": "通知回归"}, map[string]string{"issueId": issue.ID}))
	if rec.Code != http.StatusOK {
		t.Fatalf("隐藏 Issue 失败: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handleListNotifications(rec, p2ActorRequest(t, http.MethodGet, "/api/me/notifications?limit=50", &assignee, nil, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("通知列表失败: %d %s", rec.Code, rec.Body.String())
	}
	var page struct {
		Items []struct {
			IssueID *string        `json:"issueId"`
			Payload map[string]any `json:"payload"`
		} `json:"items"`
		NextCursor  string `json:"nextCursor"`
		UnreadCount int64  `json:"unreadCount"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("解析通知失败: %v", err)
	}
	for _, item := range page.Items {
		if item.IssueID != nil && *item.IssueID == issue.ID {
			t.Fatalf("隐藏后通知仍返回 issueId: %s", rec.Body.String())
		}
		if title, _ := item.Payload["title"].(string); title == issue.Title {
			t.Fatalf("隐藏后通知仍返回 title: %s", rec.Body.String())
		}
	}
	if page.UnreadCount != 0 || page.NextCursor != "" {
		t.Fatalf("隐藏后通知元数据未过滤: unreadCount=%d nextCursor=%q", page.UnreadCount, page.NextCursor)
	}
}

func TestP2IssueCountsIncludeParticipantInternal(t *testing.T) {
	s := p2HTTPTestServer(t)
	owner := p2SeedUser(t, s.Store, "计数所有者", "member")
	author := p2SeedUser(t, s.Store, "计数参与者", "member")
	workID := p2SeedWork(t, s.Store, owner.ID, "public", "public", true)
	rec := httptest.NewRecorder()
	s.handleCreateIssue(rec, p2ActorRequest(t, http.MethodPost, "/api/works/"+workID+"/issues", &author,
		map[string]any{"title": "参与者内部计数", "body": "内部正文", "visibility": "internal"},
		map[string]string{"workId": workID}))
	if rec.Code != http.StatusCreated {
		t.Fatalf("创建内部 Issue 失败: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handleListIssues(rec, p2ActorRequest(t, http.MethodGet, "/api/works/"+workID+"/issues", &author, nil,
		map[string]string{"workId": workID}))
	if rec.Code != http.StatusOK {
		t.Fatalf("参与者列表失败: %d %s", rec.Code, rec.Body.String())
	}
	var page issueListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("解析列表失败: %v", err)
	}
	if page.OpenCount != 1 {
		t.Fatalf("参与者内部 open Issue 未计入 openCount=%d", page.OpenCount)
	}
}
