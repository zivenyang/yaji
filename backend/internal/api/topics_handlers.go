package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"yaji/internal/access"
	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/model"
	"yaji/internal/policy"
	worktopics "yaji/internal/topics"
)

func (s *Server) topicService() *worktopics.Service { return worktopics.New(s.Store) }
func topicPolicyFacts(t *worktopics.Topic) policy.TopicFacts {
	if t == nil {
		return policy.TopicFacts{}
	}
	return policy.TopicFacts{ID: t.ID, WorkID: t.WorkID, AuthorID: t.AuthorID, Hidden: t.HiddenAt != nil}
}
func (s *Server) topicDecision(r *http.Request, w *model.Work, t *worktopics.Topic, action policy.Action) policy.Decision {
	return policy.EvaluateTopic(access.FromActor(s.actor(r)), access.IssueWork(w), topicPolicyFacts(t), action)
}
func (s *Server) writeTopicError(w http.ResponseWriter, r *http.Request, err error) {
	if de := worktopics.AsError(err); de != nil {
		httpx.WriteError(w, r, httpx.Err(de.Status, de.Code, de.Message))
		return
	}
	if errors.Is(err, db.ErrNotFound) {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "not_found", "资源不存在"))
		return
	}
	s.logger.Error("话题操作失败", "error", err, "pattern", r.Pattern)
	httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "服务器内部错误，请稍后重试"))
}
func (s *Server) requireTopicsDecision(w http.ResponseWriter, r *http.Request, work *model.Work, t *worktopics.Topic, action policy.Action) bool {
	d := s.topicDecision(r, work, t, action)
	if !d.Allowed {
		s.writePolicyError(w, r, d)
		return false
	}
	httpx.SetCache(w, policy.MetadataCacheControl(d), policy.VaryHeader(d))
	return true
}
func (s *Server) handleListTopics(w http.ResponseWriter, r *http.Request) {
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	decision := s.topicDecision(r, work, nil, policy.ActionReadTopics)
	if !decision.Allowed {
		s.writePolicyError(w, r, decision)
		return
	}
	limit, err := httpx.QueryInt(r, "limit", 20, 1, 100)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	before, beforeID, err := decodeCursor(r.URL.Query().Get("cursor"), "u")
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	page, err := s.topicService().List(r.Context(), worktopics.ListFilter{WorkID: work.ID, Limit: limit, BeforeUpdated: before, BeforeID: beforeID})
	if err != nil {
		s.writeTopicError(w, r, err)
		return
	}
	actor := s.actor(r)
	if actor != nil && (actor.User.ID == work.OwnerID || actor.IsAdmin() && actor.HasScope(auth.ScopeAdmin)) {
		page, err = s.topicService().List(r.Context(), worktopics.ListFilter{WorkID: work.ID, Limit: limit, BeforeUpdated: before, BeforeID: beforeID, IncludeHidden: true})
		if err != nil {
			s.writeTopicError(w, r, err)
			return
		}
	}
	httpx.SetCache(w, policy.MetadataCacheControl(decision), policy.VaryHeader(decision))
	httpx.WriteJSON(w, http.StatusOK, page)
}
func (s *Server) handleGetTopic(w http.ResponseWriter, r *http.Request) {
	detail, err := s.topicService().Get(r.Context(), r.PathValue("topicId"))
	if err != nil {
		s.writeTopicError(w, r, err)
		return
	}
	work, err := s.getWork(r.Context(), detail.Topic.WorkID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.requireTopicsDecision(w, r, work, &detail.Topic, policy.ActionReadTopic) {
		return
	}
	linked, err := s.topicIssues(r.Context(), work, &detail.Topic)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	httpx.WriteJSON(w, http.StatusOK, struct {
		*worktopics.Detail
		LinkedIssues    []linkedIssue `json:"linkedIssues"`
		CanManageIssues bool          `json:"canManageIssues"`
	}{detail, linked, s.topicDecision(r, work, &detail.Topic, policy.ActionManageTopicIssue).Allowed})
}
func (s *Server) handleCreateTopic(w http.ResponseWriter, r *http.Request) {
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.requireTopicsDecision(w, r, work, nil, policy.ActionWriteTopic) {
		return
	}
	actor := s.actor(r)
	var req createTopicRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	topic, err := s.topicService().Create(r.Context(), worktopics.CreateInput{WorkID: work.ID, AuthorID: actor.User.ID, Body: req.Body, WorkCard: req.WorkCard, Now: time.Now().UTC()})
	if err != nil {
		s.writeTopicError(w, r, err)
		return
	}
	s.audit(r, "topic.create", "topic", topic.ID, "success", "", map[string]any{"workId": work.ID})
	setOperationResult(r, map[string]any{"workId": work.ID, "topicId": topic.ID})
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	httpx.WriteJSON(w, http.StatusCreated, topicMutationResponse{Topic: *topic, OperationID: httpx.OperationID(r.Context())})
}
func (s *Server) handleCreateTopicReply(w http.ResponseWriter, r *http.Request) {
	detail, err := s.topicService().Get(r.Context(), r.PathValue("topicId"))
	if err != nil {
		s.writeTopicError(w, r, err)
		return
	}
	work, err := s.getWork(r.Context(), detail.Topic.WorkID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.requireTopicsDecision(w, r, work, &detail.Topic, policy.ActionReplyTopic) {
		return
	}
	actor := s.actor(r)
	var req createTopicReplyRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	reply, err := s.topicService().AddReply(r.Context(), worktopics.ReplyInput{TopicID: detail.Topic.ID, AuthorID: actor.User.ID, Body: req.Body, WorkCard: req.WorkCard, Now: time.Now().UTC()})
	if err != nil {
		s.writeTopicError(w, r, err)
		return
	}
	s.audit(r, "topic.reply", "topic", detail.Topic.ID, "success", "", map[string]any{"workId": work.ID, "replyId": reply.ID})
	setOperationResult(r, map[string]any{"workId": work.ID, "topicId": detail.Topic.ID, "replyId": reply.ID})
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	httpx.WriteJSON(w, http.StatusCreated, topicReplyMutationResponse{Reply: *reply, OperationID: httpx.OperationID(r.Context())})
}
func (s *Server) handleAdminModerateTopic(w http.ResponseWriter, r *http.Request) {
	if !s.adminIssueGate(w, r) {
		return
	}
	detail, err := s.topicService().Get(r.Context(), r.PathValue("topicId"))
	if err != nil {
		s.writeTopicError(w, r, err)
		return
	}
	work, err := s.getWork(r.Context(), detail.Topic.WorkID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.requireTopicsDecision(w, r, work, &detail.Topic, policy.ActionAdminModerateTopic) {
		return
	}
	var req moderateTopicRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if req.Action != "hide" && req.Action != "unhide" {
		httpx.WriteError(w, r, s.invalid("action 只能是 hide 或 unhide"))
		return
	}
	actor := s.actor(r)
	hidden := req.Action == "hide"
	if err := s.topicService().Moderate(r.Context(), worktopics.ModerateInput{TopicID: detail.Topic.ID, ActorID: actor.User.ID, Reason: req.Reason, Hidden: hidden, Now: time.Now().UTC()}); err != nil {
		s.writeTopicError(w, r, err)
		return
	}
	verb := "hide"
	if !hidden {
		verb = "unhide"
	}
	s.audit(r, "topic.moderate", "topic", detail.Topic.ID, "success", req.Reason, map[string]any{"workId": work.ID, "action": verb})
	setOperationResult(r, map[string]any{"workId": work.ID, "topicId": detail.Topic.ID, "hidden": hidden})
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	httpx.WriteJSON(w, http.StatusOK, topicModerateResponse{TopicID: detail.Topic.ID, Hidden: hidden, OperationID: httpx.OperationID(r.Context())})
}
func (s *Server) handleAdminDeleteTopicReply(w http.ResponseWriter, r *http.Request) {
	if !s.adminIssueGate(w, r) {
		return
	}
	detail, err := s.topicService().Get(r.Context(), r.PathValue("topicId"))
	if err != nil {
		s.writeTopicError(w, r, err)
		return
	}
	work, err := s.getWork(r.Context(), detail.Topic.WorkID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.requireTopicsDecision(w, r, work, &detail.Topic, policy.ActionAdminModerateTopic) {
		return
	}
	var req deleteTopicReplyRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	actor := s.actor(r)
	replyID := r.PathValue("replyId")
	if err := s.topicService().DeleteReply(r.Context(), detail.Topic.ID, replyID, actor.User.ID, req.Reason, time.Now().UTC()); err != nil {
		s.writeTopicError(w, r, err)
		return
	}
	s.audit(r, "topic.reply.delete", "topic_reply", replyID, "success", req.Reason, map[string]any{"workId": work.ID, "topicId": detail.Topic.ID})
	setOperationResult(r, map[string]any{"workId": work.ID, "topicId": detail.Topic.ID, "replyId": replyID, "deleted": true})
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	httpx.WriteJSON(w, http.StatusOK, topicReplyDeleteResponse{TopicID: detail.Topic.ID, ReplyID: replyID, Deleted: true, OperationID: httpx.OperationID(r.Context())})
}

func (s *Server) loadTopicTarget(ctx context.Context, workID, targetType, targetID string) (*worktopics.Topic, error) {
	if targetType != "topic" && targetType != "topic_reply" {
		return nil, worktopics.ErrNotFound()
	}
	var topicID string
	if targetType == "topic" {
		topicID = targetID
	} else if err := s.Store.QueryRow(ctx, `select topic_id from work_topic_replies where id=$1 and deleted_at is null`, targetID).Scan(&topicID); err != nil {
		return nil, worktopics.ErrNotFound()
	}
	topic, err := s.topicService().Get(ctx, topicID)
	if err != nil {
		return nil, err
	}
	if topic.Topic.WorkID != workID || topic.Topic.HiddenAt != nil {
		return nil, worktopics.ErrNotFound()
	}
	return &topic.Topic, nil
}
