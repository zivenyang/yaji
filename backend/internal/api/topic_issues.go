package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"yaji/internal/access"
	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/issues"
	"yaji/internal/model"
	"yaji/internal/policy"
	worktopics "yaji/internal/topics"
	"yaji/internal/workstate"
)

// Public links never inherit the viewer's owner, moderation or participant privileges.
func publicTopic(w *model.Work, t *worktopics.Topic) bool {
	return policy.EvaluateTopic(access.Anonymous(), access.IssueWork(w), topicPolicyFacts(t), policy.ActionReadTopic).Allowed
}

func publicIssue(w *model.Work, i *issues.Issue) bool {
	return policy.EvaluateIssue(access.Anonymous(), access.IssueWork(w), issuePolicyFacts(i), policy.ActionReadIssue).Allowed
}

type linkedIssue struct {
	ID             string `json:"id"`
	Number         int    `json:"number"`
	Title          string `json:"title"`
	State          string `json:"state"`
	FixedVersionID string `json:"fixedVersionId,omitempty"`
}

type topicRef struct {
	ID string `json:"id"`
}
type fixRelease struct {
	VersionID   string     `json:"versionId"`
	Semver      string     `json:"semver"`
	Notes       string     `json:"notes"`
	Prerelease  bool       `json:"prerelease"`
	PublishedAt *time.Time `json:"publishedAt"`
}

func (s *Server) topicIssues(ctx context.Context, w *model.Work, t *worktopics.Topic) ([]linkedIssue, error) {
	out := []linkedIssue{}
	if !publicTopic(w, t) {
		return out, nil
	}
	rows, err := db.All[issues.Issue](ctx, s.Store, `select i.id,i.work_id,i.author_id,i.visibility,i.hidden_at,i.deleted_at,
        i.number,i.title,i.state,i.fixed_version_id from work_topic_issues l join issues i on i.id=l.issue_id
        where l.topic_id=$1 and l.work_id=$2 order by i.number`, t.ID, w.ID)
	if err != nil {
		return nil, err
	}
	var ids []string
	for i := range rows {
		if !publicIssue(w, &rows[i]) {
			continue
		}
		item := linkedIssue{ID: rows[i].ID, Number: rows[i].Number, Title: rows[i].Title, State: rows[i].State}
		if rows[i].FixedVersionID != nil {
			item.FixedVersionID = *rows[i].FixedVersionID
			ids = append(ids, item.FixedVersionID)
		}
		out = append(out, item)
	}
	if len(ids) > 0 {
		versions, err := db.All[model.WorkVersion](ctx, s.Store, `select id,work_id,status,license_source,legal_detection,scan_findings,scan_state,dist_sha256
            from work_versions where work_id=$1 and id=any($2)`, w.ID, ids)
		if err != nil {
			return nil, err
		}
		visible := map[string]bool{}
		for i := range versions {
			visible[versions[i].ID] = access.ExposeVersion(w, &versions[i])
		}
		for i := range out {
			if !visible[out[i].FixedVersionID] {
				out[i].FixedVersionID = ""
			}
		}
	}
	return out, nil
}

// Detail and resolve previews must show exactly the same public destinations.
func (s *Server) issueSourceTopics(ctx context.Context, w *model.Work, i *issues.Issue) ([]topicRef, error) {
	if !publicIssue(w, i) {
		return nil, nil
	}
	rows, err := db.All[worktopics.Topic](ctx, s.Store, `select t.id,t.work_id,t.author_id,t.hidden_at from work_topic_issues l
            join work_topics t on t.id=l.topic_id where l.issue_id=$1 and l.work_id=$2 order by l.created_at,t.id`, i.ID, w.ID)
	if err != nil {
		return nil, err
	}
	var refs []topicRef
	for k := range rows {
		if publicTopic(w, &rows[k]) {
			refs = append(refs, topicRef{ID: rows[k].ID})
		}
	}
	return refs, nil
}

func (s *Server) issueFollowUp(r *http.Request, w *model.Work, i *issues.Issue, out *issueDetailResponse) error {
	ctx := r.Context()
	refs, err := s.issueSourceTopics(ctx, w, i)
	if err != nil {
		return err
	}
	out.SourceTopics = refs
	if i.FixedVersionID == nil || i.State != issues.StateClosed || ptrValue(i.StateReason) != issues.ReasonCompleted {
		return nil
	}
	v, err := db.One[model.WorkVersion](ctx, s.Store, `select id,work_id,semver,notes,prerelease,published_at,status,withdrawn_at,
        license_source,legal_detection,scan_findings,scan_state,dist_sha256 from work_versions where work_id=$1 and id=$2`, w.ID, *i.FixedVersionID)
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		return err
	}
	if v == nil || v.Status != workstate.VersionPublished || v.WithdrawnAt != nil || !canReadVersion(s.actor(r), w, v) || (publicIssue(w, i) && !access.ExposeVersion(w, v)) {
		out.Issue.AuthorVerification = nil
		return nil
	}
	out.Fix = &fixRelease{VersionID: v.ID, Semver: v.Semver, Notes: v.Notes, Prerelease: v.Prerelease, PublishedAt: v.PublishedAt}
	return nil
}

type topicIssueInput struct {
	Action           string  `json:"action"`
	Confirmed        bool    `json:"confirmed"`
	IssueID          *string `json:"issueId"`
	Number           *int    `json:"number"`
	Title            *string `json:"title"`
	Body             *string `json:"body"`
	VersionContextID *string `json:"versionContextId"`
}

type topicIssueReceipt struct {
	Action      string `json:"action"`
	TopicID     string `json:"topicId"`
	WorkID      string `json:"workId"`
	IssueID     string `json:"issueId"`
	Number      int    `json:"number"`
	OperationID string `json:"operationId"`
}

func (s *Server) handleTopicIssue(w http.ResponseWriter, r *http.Request) {
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	actor, err := s.requireScope(r, auth.ScopePublish)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	agent, _ := r.Context().Value(agentToolContextKey{}).(bool)
	if !agent && strings.TrimSpace(r.Header.Get("Idempotency-Key")) == "" {
		httpx.WriteError(w, r, s.invalid("请提供 Idempotency-Key"))
		return
	}
	var in topicIssueInput
	if err := httpx.DecodeJSON(r, &in); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !in.Confirmed {
		httpx.WriteError(w, r, s.invalid("请先核对公开范围、话题与问题，再确认本次操作"))
		return
	}
	status := http.StatusOK
	switch in.Action {
	case "create":
		if in.Title == nil || in.Number != nil || in.IssueID != nil || (in.VersionContextID != nil && strings.TrimSpace(*in.VersionContextID) == "") {
			httpx.WriteError(w, r, s.invalid("新建公开问题须提供标题，不能指定已有问题"))
			return
		}
		status = http.StatusCreated
	case "link", "unlink":
		if in.IssueID == nil || *in.IssueID == "" || in.Number == nil || *in.Number < 1 || in.Title != nil || in.Body != nil || in.VersionContextID != nil {
			httpx.WriteError(w, r, s.invalid("请提供核对过的 issueId 和作品内编号，不可同时修改问题"))
			return
		}
	default:
		httpx.WriteError(w, r, s.invalid("action 只能是 create、link 或 unlink"))
		return
	}
	var receipt *topicIssueReceipt
	err = s.Store.InTransaction(r.Context(), func(ctx context.Context) error {
		var err error
		receipt, err = s.changeTopicIssue(r.WithContext(ctx), actor, r.PathValue("topicId"), in)
		return err
	})
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			err = s.notFound()
		}
		if issues.AsError(err) != nil {
			s.writeIssueError(w, r, err)
			return
		}
		httpx.WriteError(w, r, err)
		return
	}
	setOperationResult(r, map[string]any{"topicId": receipt.TopicID, "issueId": receipt.IssueID, "workId": receipt.WorkID, "action": receipt.Action, "number": receipt.Number})
	httpx.WriteJSON(w, status, receipt)
}

// Lock in work -> topic -> issue order. Creating a public Issue, establishing
// its source and recording the audit must succeed or roll back together.
func (s *Server) changeTopicIssue(r *http.Request, a *auth.Actor, topicID string, in topicIssueInput) (*topicIssueReceipt, error) {
	ctx := r.Context()
	work, err := db.One[model.Work](ctx, s.Store, `select w.* from works w join work_topics t on t.work_id=w.id where t.id=$1 for update of w`, topicID)
	if err != nil {
		return nil, err
	}
	topic, err := db.One[worktopics.Topic](ctx, s.Store, `select id,work_id,author_id,hidden_at from work_topics where work_id=$1 and id=$2 for update`, work.ID, topicID)
	if err != nil {
		return nil, err
	}
	if d := s.topicDecision(r, work, topic, policy.ActionManageTopicIssue); !d.Allowed {
		return nil, httpx.Err(d.HTTPStatus, d.ErrorCode, d.Message)
	}
	var issue *issues.Issue
	if in.Action == "create" {
		if d := policy.EvaluateIssue(access.FromActor(a), access.IssueWork(work), policy.IssueFacts{WorkID: work.ID, Visibility: issues.VisibilityPublic}, policy.ActionWriteIssue); !d.Allowed {
			return nil, httpx.Err(d.HTTPStatus, d.ErrorCode, d.Message)
		}
		if in.VersionContextID != nil {
			v, err := s.getVersionInWork(ctx, work.ID, *in.VersionContextID)
			if err != nil {
				return nil, err
			}
			if !access.ExposeVersion(work, v) {
				return nil, s.notFound()
			}
		}
		issue, err = s.issueService().Create(ctx, issues.CreateInput{WorkID: work.ID, ActorID: a.ID(), ActorDisplayName: a.User.DisplayName, Title: *in.Title, Body: ptrValue(in.Body), Visibility: issues.VisibilityPublic, VersionContextID: ptrValue(in.VersionContextID), Now: time.Now().UTC()})
		if err != nil {
			return nil, err
		}
		s.audit(r, "issue.create", "issue", issue.ID, "success", "", map[string]any{"workId": work.ID, "number": issue.Number, "visibility": issue.Visibility})
	} else {
		issue, err = db.One[issues.Issue](ctx, s.Store, `select * from issues where work_id=$1 and id=$2 and number=$3 for update`, work.ID, *in.IssueID, *in.Number)
		if err != nil {
			return nil, err
		}
		if !publicIssue(work, issue) {
			return nil, s.notFound()
		}
	}
	receipt := &topicIssueReceipt{Action: in.Action, WorkID: work.ID, TopicID: topicID, IssueID: issue.ID, Number: issue.Number, OperationID: httpx.OperationID(ctx)}
	sql := `insert into work_topic_issues(topic_id,work_id,issue_id,linked_by) values ($1,$2,$3,$4) on conflict do nothing`
	args := []any{topicID, work.ID, issue.ID, a.ID()}
	verb := "topic.issue.link"
	if in.Action == "unlink" {
		sql = `delete from work_topic_issues where topic_id=$1 and work_id=$2 and issue_id=$3`
		args = args[:3]
		verb = "topic.issue.unlink"
	}
	change, err := s.Store.Exec(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	if change.RowsAffected() != 1 {
		return nil, s.conflict("conflict", "关联已变化，请刷新话题后核对")
	}
	s.audit(r, verb, "topic", topicID, "success", "", map[string]any{"workId": work.ID, "issueId": issue.ID, "number": issue.Number})
	return receipt, nil
}

// A historical receipt contains references even after unlink. Recheck both
// objects without requiring the link itself to still exist or recreating it.
func (s *Server) topicReceiptVisible(ctx context.Context, a *auth.Actor, receipt topicIssueReceipt) bool {
	if a == nil || receipt.WorkID == "" || receipt.IssueID == "" || receipt.TopicID == "" {
		return false
	}
	work, err := s.getWork(ctx, receipt.WorkID)
	if err != nil || work.OwnerID != a.ID() {
		return false
	}
	topic, err := db.One[worktopics.Topic](ctx, s.Store, `select id,work_id,author_id,hidden_at from work_topics where id=$1 and work_id=$2`, receipt.TopicID, work.ID)
	if err != nil || !publicTopic(work, topic) {
		return false
	}
	issue, err := db.One[issues.Issue](ctx, s.Store, `select id,work_id,author_id,visibility,hidden_at,deleted_at,number,state from issues where id=$1 and work_id=$2`, receipt.IssueID, work.ID)
	return err == nil && issue.Number == receipt.Number && publicIssue(work, issue)
}
