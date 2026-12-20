package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"yaji/internal/auth"
	"yaji/internal/httpx"
	"yaji/internal/model"
	"yaji/internal/policy"
	worktopics "yaji/internal/topics"
)

type topicReplayBody struct {
	topicIssueReceipt
	Topic struct {
		ID       string                `json:"id"`
		WorkCard *worktopics.CardInput `json:"workCard"`
	} `json:"topic"`
	Reply struct {
		TopicID  string                `json:"topicId"`
		WorkCard *worktopics.CardInput `json:"workCard"`
	} `json:"reply"`
}

// replayTopicHTTPGuard rechecks the current topic visibility before replaying a
// saved create/reply response, so a hidden topic or changed work setting cannot
// leak through an old idempotency key.
func (s *Server) replayTopicHTTPGuard(ctx context.Context, r *http.Request, work *model.Work, body string) error {
	path := r.URL.Path
	if !strings.Contains(path, "/topics") {
		return nil
	}
	var topicID string
	if strings.HasPrefix(path, "/api/topics/") {
		parts := strings.Split(strings.TrimPrefix(path, "/api/topics/"), "/")
		if len(parts) > 0 {
			topicID = parts[0]
		}
	}
	var result topicReplayBody
	if body != "" {
		_ = json.Unmarshal([]byte(body), &result)
	}
	if result.IssueID != "" || strings.HasSuffix(path, "/issues") {
		a, err := s.requireScope(r, auth.ScopePublish)
		if err != nil {
			return err
		}
		if result.Action == "create" && !a.HasScope(auth.ScopeFeedback) {
			return s.forbidden("重放新建问题需 yaji:feedback")
		}
		if result.TopicID != topicID || !s.topicReceiptVisible(ctx, a, result.topicIssueReceipt) {
			return s.notFound()
		}
		return nil
	}
	if topicID == "" {
		topicID = result.Topic.ID
		if topicID == "" {
			topicID = result.Reply.TopicID
		}
	}
	if topicID == "" {
		return nil
	}
	detail, err := s.topicService().Get(ctx, topicID)
	if err != nil {
		return httpx.Err(http.StatusNotFound, "topic_not_found", "话题不存在")
	}
	if work != nil && detail.Topic.WorkID != work.ID {
		return httpx.Err(http.StatusNotFound, "topic_not_found", "话题不存在")
	}
	work, err = s.getWork(ctx, detail.Topic.WorkID)
	if err != nil {
		return httpx.Err(http.StatusNotFound, "topic_not_found", "话题不存在")
	}
	d := s.topicDecision(r, work, &detail.Topic, policy.ActionReadTopic)
	if !d.Allowed {
		return httpx.Err(d.HTTPStatus, d.ErrorCode, d.Message)
	}
	card := result.Topic.WorkCard
	if card == nil {
		card = result.Reply.WorkCard
	}
	if card != nil {
		if _, err := worktopics.New(s.Store).ValidateCard(ctx, card); err != nil {
			return httpx.Err(http.StatusNotFound, "not_found", "原话题作品卡已不可见，不能重放旧结果")
		}
	}
	return nil
}
