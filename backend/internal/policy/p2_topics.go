package policy

import "yaji/internal/workstate"

const codeTopicNotFound = "topic_not_found"

const (
	ActionManageTopicIssue   Action = "manage_topic_issue"
	ActionReadTopics         Action = "read_topics"
	ActionWriteTopic         Action = "write_topic"
	ActionReadTopic          Action = "read_topic"
	ActionReplyTopic         Action = "reply_topic"
	ActionAdminModerateTopic Action = "admin_moderate_topic"
	ActionWriteTopicReport   Action = "write_topic_report"
)

type TopicFacts struct {
	ID       string
	WorkID   string
	AuthorID string
	Hidden   bool
	Deleted  bool
}

// EvaluateTopic is the single authorization path for public work conversations.
// The existing work Issues visibility switch controls whether a conversation surface is open.
func EvaluateTopic(v Viewer, work WorkFacts, f TopicFacts, action Action) Decision {
	w, viewer := asWork(work), asViewer(v)
	readWork := func() *Decision {
		if err := workstate.ReadError(w, viewer); err != nil {
			d := fromWorkError(err)
			return &d
		}
		return nil
	}
	switch action {
	case ActionManageTopicIssue:
		// A management or moderation view must never turn a hidden topic into a public link.
		if !EvaluateTopic(GuestViewer(), work, f, ActionReadTopic).Allowed || f.WorkID != work.ID {
			return deny(codeTopicNotFound, 404, "话题不存在")
		}
		if !v.HasScope("yaji:publish") {
			return deny(codeInsufficientScope, 403, "关联管理需要 yaji:publish")
		}
		return EvaluateIssue(v, work, IssueFacts{}, ActionModerateIssue)
	case ActionReadTopics:
		if d := readWork(); d != nil {
			return *d
		}
		if v.IsOwner(work) {
			return allowed(true, false, false)
		}
		if work.Visibility != "public" || work.IssuesVisibility != IssuesVisibilityPublic || !work.IssuesEnabled {
			return deny(codeTopicNotFound, 404, "话题不可见")
		}
		return allowed(!v.Anonymous, false, false)
	case ActionReadTopic:
		if d := readWork(); d != nil {
			return *d
		}
		if f.ID == "" {
			return deny(codeTopicNotFound, 404, "话题不存在")
		}
		if v.IsOwner(work) {
			return allowed(true, false, false)
		}
		if viewer.IsAdmin() && v.HasScope("yaji:admin") && work.Visibility == "public" && work.IssuesVisibility == IssuesVisibilityPublic && work.IssuesEnabled {
			return allowed(true, false, false)
		}
		if f.Hidden || f.Deleted || work.Visibility != "public" || work.IssuesVisibility != IssuesVisibilityPublic || !work.IssuesEnabled || workstate.EffectiveState(w).IsTakenDown() {
			return deny(codeTopicNotFound, 404, "话题不存在")
		}
		return allowed(!v.Anonymous, false, false)
	case ActionWriteTopic, ActionReplyTopic, ActionWriteTopicReport:
		if v.Anonymous {
			return deny(codeUnauthorized, 401, "需要登录后操作")
		}
		if !v.HasScope("yaji:feedback") {
			return deny(codeInsufficientScope, 403, "当前授权缺少作用域 yaji:feedback")
		}
		if d := readWork(); d != nil {
			return *d
		}
		if work.Visibility != "public" {
			return deny(codeNotFound, 404, "资源不存在")
		}
		if workstate.EffectiveState(w).IsTakenDown() {
			return deny(codeWorkTakenDown, 410, "作品已下架")
		}
		if action != ActionWriteTopicReport && workstate.EffectiveState(w).IsArchived() {
			return deny(codeWorkArchived, 409, "作品已归档，不能继续交流")
		}
		if !work.IssuesEnabled || work.IssuesVisibility != IssuesVisibilityPublic {
			return deny(codeTopicNotFound, 404, "话题不可见")
		}
		if action != ActionWriteTopic && (f.ID == "" || f.Hidden || f.Deleted) {
			return deny(codeTopicNotFound, 404, "话题不存在")
		}
		return allowed(true, false, false)
	case ActionAdminModerateTopic:
		if !v.IsAdmin() || !v.HasScope("yaji:admin") {
			return deny(codeForbidden, 403, "需要管理员权限")
		}
		if work.Visibility != "public" || work.IssuesVisibility != IssuesVisibilityPublic || !work.IssuesEnabled || f.ID == "" || f.Deleted {
			return deny(codeNotFound, 404, "资源不存在")
		}
		return allowed(true, false, false)
	default:
		return deny(codeInvalidState, 400, "未知话题策略动作")
	}
}
