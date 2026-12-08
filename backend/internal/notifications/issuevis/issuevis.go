// Package issuevis 提供「Issue 当前可见性」的唯一事实读取与策略判定。
//
// 背景（AR-5）：通知在登记事务里保存接收者与 issue/work 引用；投递前必须用
// 读取侧同一策略复核接收者“当前”能否读该 Issue，而不是沿用登记时的快照。
// 本包只做两件事：
//   - 从 issues/works/issue_assignees/issue_comments 读取与 Issue 读取授权相同的
//     issue/work 事实（作者、可见性、隐藏、软删除、参与者、作品治理状态）；
//   - 调用 internal/policy.EvaluateIssue(ActionReadIssue) 产出唯一授权结论。
//
// 通知投递（notifications.Dispatch）与通知读取（api.filterReadableIssueNotifications）
// 共用本包，禁止各自复制一份可见性判定。本包不依赖 HTTP，也不写任何业务数据。
package issuevis

import (
	"context"
	"errors"
	"time"

	"yaji/internal/access"
	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/policy"
)

// ErrNotFound 表示 Issue 或所属作品行已不存在：确定不可读（不是依赖故障）。
var ErrNotFound = errors.New("issuevis: Issue/作品不存在")

// UserFacts 是接收者当前账号事实（只取可见性判定需要的列）。
type UserFacts struct {
	ID     string `db:"id"`
	Role   string `db:"role"`
	Status string `db:"status"`
}

// ViewerForUser 用接收者当前持久账号事实构造 policy.Viewer（“当前资格”视角）。
//
// 通知投递没有请求级 token，因此按账号当前角色/状态推导：active 账号具备
// read/social/feedback/publish 资格；管理员角色额外具备 admin 治理读资格
// （与 Web 会话 HasScope(yaji:admin) 语义一致）。账号不存在或非 active 时
// active=false，调用方必须抑制投递（确定不可读）。
func ViewerForUser(ctx context.Context, q db.Queryer, userID string) (viewer policy.Viewer, active bool, err error) {
	user, uerr := db.One[UserFacts](ctx, q, `select id, role, status from users where id=$1`, userID)
	if errors.Is(uerr, db.ErrNotFound) {
		return access.Anonymous(), false, nil
	}
	if uerr != nil {
		return access.Anonymous(), false, uerr
	}
	if user.Status != "active" {
		return access.Anonymous(), false, nil
	}
	scopes := []string{
		auth.ScopeRead, auth.ScopeSocial, auth.ScopeFeedback, auth.ScopePublish,
	}
	if user.Role == "admin" {
		scopes = append(scopes, auth.ScopeAdmin)
		return access.Admin(user.ID, scopes), true, nil
	}
	return access.User(user.ID, scopes), true, nil
}

type issueRow struct {
	ID          string     `db:"id"`
	WorkID      string     `db:"work_id"`
	AuthorID    string     `db:"author_id"`
	Visibility  string     `db:"visibility"`
	State       string     `db:"state"`
	Locked      bool       `db:"locked"`
	HiddenAt    *time.Time `db:"hidden_at"`
	DeletedAt   *time.Time `db:"deleted_at"`
	Participant bool       `db:"participant"`
}

type workRow struct {
	ID               string     `db:"id"`
	OwnerID          string     `db:"owner_id"`
	Visibility       string     `db:"visibility"`
	ModerationState  string     `db:"moderation_state"`
	ArchivedAt       *time.Time `db:"archived_at"`
	AllowDownload    bool       `db:"allow_download"`
	AllowFork        bool       `db:"allow_fork"`
	IssuesEnabled    bool       `db:"issues_enabled"`
	IssuesVisibility string     `db:"issues_visibility"`
}

// Evaluate 读取 Issue/作品当前事实并返回读取侧同一策略判定。
//
// 返回值为 policy.Decision；error 只表示事实读取依赖故障（调用方可重试），
// Issue/作品行不存在返回 ErrNotFound（确定不可读，调用方应抑制）。
func Evaluate(ctx context.Context, q db.Queryer, viewer policy.Viewer, issueID string) (policy.Decision, error) {
	issue, err := db.One[issueRow](ctx, q, `select i.id, i.work_id, i.author_id, i.visibility, i.state, i.locked,
			i.hidden_at, i.deleted_at,
			(i.author_id = $2
			 or exists(select 1 from issue_assignees a where a.issue_id=i.id and a.user_id=$2)
			 or exists(select 1 from issue_comments c where c.issue_id=i.id and c.author_id=$2)) as participant
		from issues i where i.id=$1`, issueID, viewer.UserID)
	if errors.Is(err, db.ErrNotFound) {
		return policy.Decision{}, ErrNotFound
	}
	if err != nil {
		return policy.Decision{}, err
	}
	work, err := db.One[workRow](ctx, q, `select id, owner_id, visibility, moderation_state, archived_at,
			allow_download, allow_fork, issues_enabled, issues_visibility
		from works where id=$1`, issue.WorkID)
	if errors.Is(err, db.ErrNotFound) {
		return policy.Decision{}, ErrNotFound
	}
	if err != nil {
		return policy.Decision{}, err
	}
	workFacts := policy.WorkFactsForIssues(
		access.WorkFacts(work.ID, work.OwnerID, work.Visibility, work.ModerationState,
			work.ArchivedAt != nil, work.AllowDownload, work.AllowFork),
		work.IssuesEnabled, work.IssuesVisibility)
	issueFacts := policy.IssueFacts{
		ID: issue.ID, WorkID: issue.WorkID, AuthorID: issue.AuthorID,
		Visibility: issue.Visibility, State: issue.State,
		Locked: issue.Locked, Deleted: issue.DeletedAt != nil, Hidden: issue.HiddenAt != nil,
		Participant: issue.Participant,
	}
	return policy.EvaluateIssue(viewer, workFacts, issueFacts, policy.ActionReadIssue), nil
}
