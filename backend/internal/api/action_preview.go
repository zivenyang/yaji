package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/access"
	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/issues"
	"yaji/internal/mcp"
	"yaji/internal/model"
	"yaji/internal/policy"
	"yaji/internal/workstate"
)

// One decision concerns one action. A share always affects the whole work,
// even though a fixed version anchors the request and its delivery link.
type actionTarget struct {
	WorkID    string `json:"workId"`
	VersionID string `json:"versionId"`
	Action    string `json:"action"`
	Number    *int   `json:"number,omitempty"`
}

type actionState struct {
	Visibility       string   `json:"visibility"`
	IssuesVisibility string   `json:"issuesVisibility"`
	VersionStatus    string   `json:"versionStatus"`
	PubliclyVisible  bool     `json:"publiclyVisible"`
	PublicVersionIDs []string `json:"publicVersionIds"`
	DefaultVersionID *string  `json:"defaultVersionId"`
	LatestVersionID  *string  `json:"latestVersionId"`
	IssueState       string   `json:"issueState,omitempty"`
	FixedVersionID   string   `json:"fixedVersionId,omitempty"`
}

type actionPreview struct {
	actionTarget
	WorkTitle          string                     `json:"workTitle"`
	IssueUpdatedAt     *time.Time                 `json:"issueUpdatedAt,omitempty"`
	ActorID            string                     `json:"actorId"`
	WorkRevision       int64                      `json:"workRevision"`
	Semver             string                     `json:"semver"`
	Digest             string                     `json:"digest"`
	Extent             string                     `json:"extent"`
	Current            actionState                `json:"current"`
	IfApplied          *actionState               `json:"ifApplied,omitempty"`
	Allowed            bool                       `json:"allowed"`
	Effect             string                     `json:"effect"`
	ApprovalRequired   bool                       `json:"approvalRequired"`
	ReplacesApprovalID string                     `json:"replacesApprovalId,omitempty"`
	Blockers           []string                   `json:"blockers"`
	MissingScopes      []string                   `json:"missingScopes"`
	Snapshot           string                     `json:"snapshot,omitempty"`
	IssueID            string                     `json:"issueId,omitempty"`
	SourceTopics       []topicRef                 `json:"sourceTopics,omitempty"`
	AuthorVerification *issues.AuthorVerification `json:"authorVerification,omitempty"`
}

func previewTool() mcp.Tool {
	return mcp.Tool{Name: "yaji_preview_action", Scope: auth.ScopeRead, ReadOnly: true,
		Description: "只读预览本人固定版发版、整件公开或关联修复并关闭的实际影响。ifApplied 是条件结果。委托后原样回传 snapshot 为 expectedSnapshot，快照不授予权限。",
		InputSchema: objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "versionId": strSchema("固定版本 ID"),
			"action": map[string]any{"type": "string", "enum": []string{"publish", "share", "resolve"}},
			"number": map[string]any{"type": "integer", "minimum": 1, "description": "仅 resolve 必填，作品内 Issue 编号"},
		}, "workId", "versionId", "action")}
}

func snapshotSchema() map[string]any {
	return map[string]any{"type": "string", "pattern": "^[0-9a-f]{64}$", "description": "对应动作最近核对的 snapshot，过期需重新预览"}
}

func (s *Server) handleActionPreview(w http.ResponseWriter, r *http.Request) {
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	if _, err := s.requireScope(r, auth.ScopeRead); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	q := r.URL.Query()
	target := actionTarget{WorkID: r.PathValue("workId"), VersionID: r.PathValue("versionId"), Action: q.Get("action")}
	if q.Has("number") {
		n, _ := strconv.Atoi(q.Get("number"))
		target.Number = &n
	}
	p, err := s.previewAction(r, target)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, p)
}

func projectedState(w *model.Work, v *model.WorkVersion, refs []workstate.VersionRef) actionState {
	state := actionState{Visibility: w.Visibility, IssuesVisibility: w.IssuesVisibility, VersionStatus: v.Status, DefaultVersionID: w.DefaultVersionID, LatestVersionID: w.LatestVersionID, PublicVersionIDs: []string{}}
	for _, ref := range refs {
		if access.ExposeVersionRef(w, ref) {
			state.PublicVersionIDs = append(state.PublicVersionIDs, ref.ID)
			if ref.ID == v.ID {
				state.PubliclyVisible = true
			}
		}
	}
	return state
}

// Bind the decision to impact, not view counts, caller tokens or wall time.
// Relations are not marshalled by WorkVersion and must be included separately.
func releaseSnapshot(w *model.Work, versions []model.WorkVersion) (string, error) {
	metadata := *w
	metadata.ViewCount, metadata.InstallCount, metadata.UpdatedAt = 0, 0, time.Time{}
	hash := sha256.New()
	enc := json.NewEncoder(hash)
	if err := enc.Encode(metadata); err != nil {
		return "", err
	}
	for i := range versions {
		v := &versions[i]
		if err := enc.Encode(v); err != nil {
			return "", err
		}
		if err := enc.Encode(v.Relations); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func (s *Server) previewAction(r *http.Request, t actionTarget) (*actionPreview, error) {
	a := s.actor(r)
	if a == nil || t.WorkID == "" || t.VersionID == "" || (t.Action != "publish" && t.Action != "share" && t.Action != "resolve") || (t.Number != nil) != (t.Action == "resolve") || (t.Number != nil && *t.Number < 1) {
		return nil, s.invalid("需要作品、固定版本和动作，仅 resolve 需提供正整数 Issue 编号")
	}
	ctx := r.Context()
	w, err := s.getWork(ctx, t.WorkID)
	if err != nil {
		return nil, err
	}
	if w.OwnerID != a.ID() || !canReadWork(a, w) {
		return nil, s.notFound()
	}
	versions, err := db.All[model.WorkVersion](ctx, s.Store, `select * from work_versions where work_id=$1 and (status='published' or id=$2) order by id`, w.ID, t.VersionID)
	if err != nil {
		return nil, err
	}
	refs := make([]workstate.VersionRef, len(versions))
	index := -1
	for i := range versions {
		refs[i] = access.VersionRef(&versions[i])
		if versions[i].ID == t.VersionID {
			index = i
		}
	}
	if index < 0 || !canReadVersion(a, w, &versions[index]) {
		return nil, s.notFound()
	}
	v := &versions[index]
	p := &actionPreview{actionTarget: t, WorkTitle: w.Title, ActorID: a.ID(), WorkRevision: w.Revision, Semver: v.Semver, Digest: v.Digest, Current: projectedState(w, v, refs), Effect: "immediate", MissingScopes: []string{}, Blockers: []string{}}
	viewer := access.FromActor(a)
	var issue *issues.Issue
	var decision policy.Decision
	var problem *httpx.APIError
	after, version := *w, *v
	switch t.Action {
	case "publish":
		p.Extent = "version"
		decision = access.WriteVersion(viewer, w, v, workstate.ActionPublishVersion)
		if v.Status == workstate.VersionPublished {
			p.Effect = "unchanged"
			break
		}
		if access.PubliclyVisible(w) {
			problem = publicReleaseError(versions, v)
		}
		version.Status = workstate.VersionPublished
		if version.PublishedAt == nil {
			now := time.Now().UTC()
			version.PublishedAt = &now
		}
		refs[index] = access.VersionRef(&version)
		sel := workstate.SelectVersions(refs)
		after.DefaultVersionID, after.LatestVersionID = nil, nil
		if sel.Default != nil {
			after.DefaultVersionID = &sel.Default.ID
		}
		if sel.Latest != nil {
			after.LatestVersionID = &sel.Latest.ID
		}
	case "share":
		p.Extent = "work"
		decision = access.WriteWork(viewer, w, workstate.ActionChangeVisibility)
		if v.Status != workstate.VersionPublished {
			p.Blockers = append(p.Blockers, "version_not_published")
		}
		if access.PubliclyVisible(w) {
			p.Effect = "unchanged"
			break
		}
		if w.Kind == nil {
			p.Blockers = append(p.Blockers, "kind_pending")
		}
		if e := workstate.PublicVisibilityError(refs); e != nil {
			p.Blockers = append(p.Blockers, e.Code)
		}
		problem = publicReleaseError(versions, nil)
		after.Visibility = workstate.VisibilityPublic
		if !w.EverPublic {
			after.IssuesVisibility = issues.VisibilityPublic
		}
		p.ApprovalRequired = s.manualApprovalsEnabled() && !w.EverPublic
		if p.ApprovalRequired {
			p.Effect = "pending_approval"
			if err = s.Store.QueryRow(ctx, `select coalesce((select id from approvals where target_id=$1 and requester_id=$2 and action='work.publish' and status='pending' and expires_at>now() order by created_at desc limit 1),'')`, w.ID, a.ID()).Scan(&p.ReplacesApprovalID); err != nil {
				return nil, err
			}
		}
	case "resolve":
		p.Extent = "issue"
		issue, err = s.resolveIssue(r, w.ID, strconv.Itoa(*t.Number))
		if err != nil || !s.issueDecision(r, w, issue, policy.ActionReadIssue).Allowed {
			return nil, s.notFound()
		}
		decision = s.issueDecision(r, w, issue, policy.ActionModerateIssue)
		p.IssueID = issue.ID
		p.IssueUpdatedAt = &issue.UpdatedAt
		// Link changes and topic moderation take the same work lock as resolve.
		// Include public destinations in the snapshot even when the Issue itself is unchanged.
		p.SourceTopics, err = s.issueSourceTopics(ctx, w, issue)
		if err != nil {
			return nil, err
		}
		p.Current.IssueState = issue.State
		p.Current.FixedVersionID = ptrValue(issue.FixedVersionID)
		if issue.State != issues.StateOpen {
			p.Blockers = append(p.Blockers, "issue_closed")
		}
		if e := s.issueService().CheckFixedVersion(ctx, issue.ID, v.ID, true); e != nil {
			if issues.AsError(e) == nil {
				return nil, e
			}
			p.Blockers = append(p.Blockers, "invalid_fixed_version")
		}
		p.AuthorVerification, err = s.issueService().LatestVerification(ctx, issue.ID, v.ID, a.ID())
		if err != nil {
			return nil, err
		}
	}
	if !decision.Allowed {
		p.Blockers = append(p.Blockers, decision.ErrorCode)
	}
	if problem != nil {
		p.Blockers = append(p.Blockers, problem.Code)
	}
	if !a.HasScope(auth.ScopePublish) {
		p.MissingScopes = append(p.MissingScopes, auth.ScopePublish)
	}
	p.Allowed = len(p.Blockers) == 0 && len(p.MissingScopes) == 0
	if len(p.Blockers) > 0 {
		p.Effect = "blocked"
		return p, nil
	}
	applied := projectedState(&after, &version, refs)
	if issue != nil {
		applied.IssueState = issues.StateClosed
		applied.FixedVersionID = v.ID
	}
	p.IfApplied = &applied
	if !p.Allowed {
		return p, nil
	}
	release, err := releaseSnapshot(w, versions)
	if err != nil {
		return nil, err
	}
	facts := []any{p, release}
	if issue != nil {
		facts = append(facts, issue.VerificationRevision, issue.UpdatedAt, issue.VersionContextID, issue.Visibility, issue.HiddenAt, issue.Title, issue.Body)
	}
	data, err := json.Marshal(facts)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	p.Snapshot = hex.EncodeToString(sum[:])
	return p, nil
}

// Match the task/evidence lock order. Keep all reviewed versions stable until
// the underlying handler and its audit record commit in the same transaction.
func (s *Server) lockActionTarget(ctx context.Context, actorID string, t actionTarget) error {
	if err := lockWorkTx(ctx, s.Store, t.WorkID); err != nil {
		return err
	}
	var id string
	if err := s.Store.QueryRow(ctx, `select id from works where id=$1 and owner_id=$2 for update`, t.WorkID, actorID).Scan(&id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return s.notFound()
		}
		return err
	}
	if _, err := s.Store.Exec(ctx, `select id from work_versions where work_id=$1 and (id=$2 or status='published') order by id for update`, t.WorkID, t.VersionID); err != nil {
		return err
	}
	if t.Number != nil {
		if err := s.Store.QueryRow(ctx, `select id from issues where work_id=$1 and number=$2 for update`, t.WorkID, *t.Number).Scan(&id); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return s.notFound()
			}
			return err
		}
	}
	return nil
}

func (s *Server) checkActionSnapshot(r *http.Request, t actionTarget, expected json.RawMessage) error {
	var value string
	if json.Unmarshal(expected, &value) != nil || len(value) != 64 {
		return s.invalid("expectedSnapshot 必须是本次预览返回的快照")
	}
	p, err := s.previewAction(r, t)
	if err != nil {
		return err
	}
	if !p.Allowed || p.Snapshot != value {
		return httpx.ErrDetails(http.StatusConflict, "target_changed", "版本、受众、审批或问题已变化，请重新核对后决定", map[string]any{"action": t.Action, "nextAction": "preview", "blockers": p.Blockers})
	}
	return nil
}

// Hold the response until commit. An existing operation/idempotency context
// is preserved by InTransaction, including when entered from MCP.
func (s *Server) reviewedAction(w http.ResponseWriter, r *http.Request, t actionTarget, expected json.RawMessage, apply http.HandlerFunc) {
	a, err := s.requireScope(r, auth.ScopePublish)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	rec := httptest.NewRecorder()
	failed := errors.New("action failed")
	err = s.Store.InTransaction(r.Context(), func(ctx context.Context) error {
		inner := r.WithContext(ctx)
		if e := s.lockActionTarget(ctx, a.ID(), t); e != nil {
			return e
		}
		if e := s.checkActionSnapshot(inner, t, expected); e != nil {
			return e
		}
		apply(rec, inner)
		if rec.Code >= 400 {
			return failed
		}
		return nil
	})
	if err != nil && !errors.Is(err, failed) {
		httpx.WriteError(w, r, err)
		return
	}
	for k, v := range rec.Header() {
		w.Header()[k] = v
	}
	w.WriteHeader(rec.Code)
	_, _ = w.Write(rec.Body.Bytes())
}
