package api

import (
	worktopics "yaji/internal/topics"
)

type createTopicRequest struct {
	Body     string                `json:"body"`
	WorkCard *worktopics.CardInput `json:"workCard,omitempty"`
}
type createTopicReplyRequest struct {
	Body     string                `json:"body"`
	WorkCard *worktopics.CardInput `json:"workCard,omitempty"`
}
type moderateTopicRequest struct {
	Action string `json:"action"`
	Reason string `json:"reason"`
}
type deleteTopicReplyRequest struct {
	Reason string `json:"reason"`
}
type topicMutationResponse struct {
	Topic       worktopics.Topic `json:"topic"`
	OperationID string           `json:"operationId,omitempty"`
}
type topicReplyMutationResponse struct {
	Reply       worktopics.Reply `json:"reply"`
	OperationID string           `json:"operationId,omitempty"`
}
type topicModerateResponse struct {
	TopicID     string `json:"topicId"`
	Hidden      bool   `json:"hidden"`
	OperationID string `json:"operationId,omitempty"`
}
type topicReplyDeleteResponse struct {
	TopicID     string `json:"topicId"`
	ReplyID     string `json:"replyId"`
	Deleted     bool   `json:"deleted"`
	OperationID string `json:"operationId,omitempty"`
}
