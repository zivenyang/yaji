package issues

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"yaji/internal/db"
	"yaji/internal/ids"
)

// Service 是 Issues 服务层：负责 DB 事务、作品内编号、限流、软删除、标签/指派、
// issue_events 时间线等持久化规则。它不依赖 HTTP，也不做可见性授权——
// 读写权限一律由调用方先经 internal/policy.EvaluateIssue 判定。
type Service struct {
	Store *db.Store
	// Logger 用于通知发送失败等非致命错误日志；为空时使用 slog.Default()。
	Logger *slog.Logger
	patch  *resolutionNotice
}

// New 构造 Issues 服务。
func New(store *db.Store) *Service { return &Service{Store: store, Logger: slog.Default()} }

// UserRef 是 Issue/评论/指派展示需要的用户引用（不含邮箱等隐私字段）。
type UserRef struct {
	ID          string `db:"id"`
	DisplayName string `db:"display_name"`
}

// Label 是作品级 Issue 标签。
type Label struct {
	ID          string    `db:"id"`
	WorkID      string    `db:"work_id"`
	Name        string    `db:"name"`
	Color       string    `db:"color"`
	Description string    `db:"description"`
	CreatedAt   time.Time `db:"created_at"`
}

// Comment 是 Issue 评论（软删除后仍保留行用于审计，列表不返回）。
type Comment struct {
	ID                string     `db:"id"`
	IssueID           string     `db:"issue_id"`
	AuthorID          string     `db:"author_id"`
	Body              string     `db:"body"`
	CreatedAt         time.Time  `db:"created_at"`
	EditedAt          *time.Time `db:"edited_at"`
	DeletedAt         *time.Time `db:"deleted_at"`
	AuthorDisplayName string     `db:"author_display_name"`
}

// Event 是 Issue 时间线事件；Payload 记录动作前后值。
type Event struct {
	ID               string          `db:"id"`
	IssueID          string          `db:"issue_id"`
	ActorID          *string         `db:"actor_id"`
	Type             string          `db:"type"`
	Payload          json.RawMessage `db:"payload"`
	CreatedAt        time.Time       `db:"created_at"`
	ActorDisplayName *string         `db:"actor_display_name"`
}

// Issue 是 issues 行 + 列表/详情所需投影字段。
type Issue struct {
	ID                   string              `db:"id"`
	WorkID               string              `db:"work_id"`
	Number               int                 `db:"number"`
	AuthorID             string              `db:"author_id"`
	Title                string              `db:"title"`
	Body                 string              `db:"body"`
	State                string              `db:"state"`
	StateReason          *string             `db:"state_reason"`
	Visibility           string              `db:"visibility"`
	Locked               bool                `db:"locked"`
	VersionContextID     *string             `db:"version_context_id"`
	FixedVersionID       *string             `db:"fixed_version_id"`
	ResolutionRevision   int64               `db:"resolution_revision" json:"-"`
	VerificationRevision int64               `db:"verification_revision"`
	AuthorVerification   *AuthorVerification `db:"-"`
	HiddenAt             *time.Time          `db:"hidden_at"`
	HiddenBy             *string             `db:"hidden_by"`
	HiddenReason         *string             `db:"hidden_reason"`
	ClosedBy             *string             `db:"closed_by"`
	ClosedAt             *time.Time          `db:"closed_at"`
	EditedAt             *time.Time          `db:"edited_at"`
	DeletedAt            *time.Time          `db:"deleted_at"`
	CreatedAt            time.Time           `db:"created_at"`
	UpdatedAt            time.Time           `db:"updated_at"`

	// 投影字段（不落库）。
	AuthorDisplayName string  `db:"author_display_name"`
	WorkTitle         string  `db:"work_title"`
	CommentCount      int64   `db:"comment_count"`
	Participant       bool    `db:"participant"`
	Labels            []Label `db:"-"`
	Assignees         []UserRef
}

// Deleted 报告 Issue 是否已软删除（policy 事实）。
func (i *Issue) Deleted() bool { return i.DeletedAt != nil }

// Hidden 报告 Issue 是否被管理员隐藏（policy 事实）。
func (i *Issue) Hidden() bool { return i.HiddenAt != nil }

// workRow 是事务内读取的作品网关事实。
type workRow struct {
	ID               string     `db:"id"`
	OwnerID          string     `db:"owner_id"`
	Visibility       string     `db:"visibility"`
	IssuesEnabled    bool       `db:"issues_enabled"`
	IssuesVisibility string     `db:"issues_visibility"`
	ModerationState  string     `db:"moderation_state"`
	ArchivedAt       *time.Time `db:"archived_at"`
}

const takenDownState = "taken_down"

// loadWorkTx 读取作品网关事实。forUpdate 时对 works 行加锁，用于作品内编号串行化。
func (s *Service) loadWorkTx(ctx context.Context, workID string, forUpdate bool) (*workRow, error) {
	q := `select id, owner_id, visibility, issues_enabled, issues_visibility, moderation_state, archived_at
		from works where id=$1`
	if forUpdate {
		q += ` for update`
	}
	w, err := db.One[workRow](ctx, s.Store, q, workID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, ErrWorkNotFound()
		}
		return nil, err
	}
	return w, nil
}

// checkWritable 是服务层的生命周期兜底（主授权已由 policy 判定，这里防止绕过）：
// 归档只读、下架冻结、Issues 关闭后停止新建/评论。
func checkWritable(w *workRow, creatingIssue bool) error {
	if w.ArchivedAt != nil {
		return ErrWorkArchived()
	}
	if w.ModerationState == takenDownState {
		return ErrWorkTakenDown()
	}
	if creatingIssue && !w.IssuesEnabled {
		return ErrIssuesDisabled()
	}
	return nil
}

// loadIssue 读取 Issue 行（含作者显示名、评论数、当前查看者是否参与者）。
// 不按可见性过滤：deleted/hidden 等事实交给 policy 判定。
func (s *Service) loadIssue(ctx context.Context, issueID string, forUpdate bool, viewerID string) (*Issue, error) {
	q := `select i.*, u.display_name as author_display_name,
			(select count(*) from issue_comments c where c.issue_id=i.id and c.deleted_at is null)::bigint as comment_count,
			(i.author_id = $2
			 or exists(select 1 from issue_comments c2 where c2.issue_id=i.id and c2.author_id=$2)
			 or exists(select 1 from issue_assignees a where a.issue_id=i.id and a.user_id=$2)) as participant
		from issues i join users u on u.id=i.author_id
		where i.id=$1`
	if forUpdate {
		q += ` for update of i`
	}
	issue, err := db.One[Issue](ctx, s.Store, q, issueID, viewerID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, ErrIssueNotFound()
		}
		return nil, err
	}
	return issue, nil
}

// loadIssueFull 在事务/连接内读取 Issue 并填充标签/指派人（写动作响应需要完整表示）。
func (s *Service) loadIssueFull(ctx context.Context, issueID, viewerID string) (*Issue, error) {
	issue, err := s.loadIssue(ctx, issueID, false, viewerID)
	if err != nil {
		return nil, err
	}
	issue.Labels = []Label{}
	issue.Assignees = []UserRef{}
	if err := s.hydrate(ctx, []*Issue{issue}); err != nil {
		return nil, err
	}
	return issue, nil
}

// GetByID 按 ID 读取 Issue（同一权限由 policy 判定，调用方须先 EvaluateIssue）。
func (s *Service) GetByID(ctx context.Context, issueID, viewerID string) (*Issue, error) {
	issue, err := s.loadIssue(ctx, issueID, false, viewerID)
	if err != nil {
		return nil, err
	}
	if err := s.hydrate(ctx, []*Issue{issue}); err != nil {
		return nil, err
	}
	return issue, nil
}

// GetByNumber 按作品内编号读取 Issue。
func (s *Service) GetByNumber(ctx context.Context, workID string, number int, viewerID string) (*Issue, error) {
	row, err := db.One[struct {
		ID string `db:"id"`
	}](ctx, s.Store, `select id from issues where work_id=$1 and number=$2`, workID, number)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, ErrIssueNotFound()
		}
		return nil, err
	}
	return s.GetByID(ctx, row.ID, viewerID)
}

// CreateInput 是新建 Issue 的入参。
type CreateInput struct {
	WorkID           string
	ActorID          string
	ActorDisplayName string
	Title            string
	Body             string
	Visibility       string // 空表示继承作品 issues_visibility
	VersionContextID string
	Now              time.Time
}

// Create 在事务内串行化作品编号并写入 Issue：先 select works ... for update，
// 再取 max(number)+1；禁止仅依赖 unique 冲突重试。
func (s *Service) Create(ctx context.Context, in CreateInput) (*Issue, error) {
	title := strings.TrimSpace(in.Title)
	if err := ValidateTitle(title); err != nil {
		return nil, err
	}
	if err := ValidateBody(in.Body); err != nil {
		return nil, err
	}
	if in.Visibility != "" && !ValidVisibility(in.Visibility) {
		return nil, ErrInvalid("visibility 只能是 public 或 internal")
	}
	var out *Issue
	var workOwnerID string
	err := s.Store.InTransaction(ctx, func(txCtx context.Context) error {
		work, err := s.loadWorkTx(txCtx, in.WorkID, true)
		if err != nil {
			return err
		}
		workOwnerID = work.OwnerID
		if err := checkWritable(work, true); err != nil {
			return err
		}
		visibility := in.Visibility
		if visibility == "" {
			visibility = inheritableVisibility(work)
		}
		if visibility == VisibilityPublic && !(work.Visibility == "public" && work.IssuesVisibility == VisibilityPublic) {
			return ErrInvalid("只有公开作品且作品 Issues 设置为公开时才能创建公开 Issue")
		}
		if in.VersionContextID != "" {
			if _, err := versionInWork(txCtx, s.Store, work.ID, in.VersionContextID); err != nil {
				return err
			}
		}
		count, err := countIssuesInWindow(txCtx, s.Store, work.ID, in.ActorID)
		if err != nil {
			return err
		}
		if err := CheckIssueRateLimit(count); err != nil {
			return err
		}
		var maxNumber int
		if err := s.Store.QueryRow(txCtx, `select coalesce(max(number),0) from issues where work_id=$1`, work.ID).
			Scan(&maxNumber); err != nil {
			return fmt.Errorf("读取作品内 Issue 最大编号失败: %w", err)
		}
		number := NextNumber(maxNumber)
		issue := &Issue{
			ID: ids.New("iss"), WorkID: work.ID, Number: number, AuthorID: in.ActorID,
			Title: title, Body: in.Body, State: StateOpen,
			Visibility: visibility, Locked: false,
			CreatedAt: in.Now, UpdatedAt: in.Now,
		}
		if in.VersionContextID != "" {
			v := in.VersionContextID
			issue.VersionContextID = &v
		}
		if _, err := s.Store.Exec(txCtx, `insert into issues(
				id,work_id,number,author_id,title,body,state,visibility,locked,version_context_id,created_at,updated_at)
			values($1,$2,$3,$4,$5,$6,'open',$7,false,$8,$9,$9)`,
			issue.ID, issue.WorkID, issue.Number, issue.AuthorID, issue.Title, issue.Body,
			issue.Visibility, issue.VersionContextID, issue.CreatedAt); err != nil {
			return fmt.Errorf("写入 Issue 失败: %w", err)
		}
		if err := appendEvent(txCtx, s.Store, issue.ID, in.ActorID, EventOpened, map[string]any{
			"number": number, "visibility": visibility,
		}, in.Now); err != nil {
			return err
		}
		loaded, err := s.loadIssueFull(txCtx, issue.ID, in.ActorID)
		if err != nil {
			return err
		}
		out = loaded
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.notifyIssueOpened(ctx, out, workOwnerID, in.ActorID, in.ActorDisplayName)
	return out, nil
}

// inheritableVisibility 返回单条 Issue 的默认可见性：继承作品设置；私有作品强制 internal。
func inheritableVisibility(w *workRow) string {
	if w.Visibility == "public" && w.IssuesVisibility == VisibilityPublic {
		return VisibilityPublic
	}
	return VisibilityInternal
}

// WorkParticipant 判定用户是否已参与该作品的任意 Issue：
// 作者、被指派人，或评论过（含已软删除评论的作者）。用于列表入口的参与者事实。
func (s *Service) WorkParticipant(ctx context.Context, workID, userID string) (bool, error) {
	if userID == "" {
		return false, nil
	}
	var participant bool
	err := s.Store.QueryRow(ctx, `select
			exists(select 1 from issues i where i.work_id=$1 and i.author_id=$2)
		 or exists(select 1 from issue_assignees a join issues i2 on i2.id=a.issue_id
		           where i2.work_id=$1 and a.user_id=$2)
		 or exists(select 1 from issue_comments c join issues i3 on i3.id=c.issue_id
		           where i3.work_id=$1 and c.author_id=$2)`, workID, userID).Scan(&participant)
	if err != nil {
		return false, err
	}
	return participant, nil
}

// ListFilter 是 Issue 列表过滤条件（游标由 API 层编码后传 before 值）。
type ListFilter struct {
	WorkID        string
	State         string
	Label         string // 标签 ID 或名称
	AuthorID      string
	ViewerID      string
	Limit         int
	BeforeUpdated *time.Time
	BeforeID      string
}

// ListPage 是列表分页结果。
type ListPage struct {
	Items   []Issue
	HasMore bool
}

// List 返回作品内 Issue 列表（不含软删除；可见性由调用方逐条 policy 过滤）。
func (s *Service) List(ctx context.Context, f ListFilter) (*ListPage, error) {
	if f.Limit <= 0 || f.Limit > 100 {
		f.Limit = 30
	}
	where := []string{"i.work_id=$1", "i.deleted_at is null"}
	args := []any{f.WorkID}
	add := func(cond string, val any) {
		args = append(args, val)
		where = append(where, fmt.Sprintf(cond, len(args)))
	}
	if f.State != "" {
		if !ValidState(f.State) {
			return nil, ErrInvalid("state 只能是 open 或 closed")
		}
		add("i.state=$%d", f.State)
	}
	if f.AuthorID != "" {
		add("i.author_id=$%d", f.AuthorID)
	}
	// 直接筛选已关联的标签，避免为按名称查进度触发 ListLabels 的默认标签初始化。
	if strings.HasPrefix(f.Label, "lbl_") {
		add("exists(select 1 from issue_label_links x where x.issue_id=i.id and x.label_id=$%d)", f.Label)
	} else if f.Label != "" {
		add(`exists(select 1 from issue_label_links x join issue_labels l on l.id=x.label_id
                       where x.issue_id=i.id and l.work_id=i.work_id and lower(l.name)=lower($%d))`, f.Label)
	}
	if f.BeforeUpdated != nil {
		args = append(args, *f.BeforeUpdated, f.BeforeID)
		where = append(where, fmt.Sprintf("(i.updated_at, i.id) < ($%d::timestamptz, $%d::text)", len(args)-1, len(args)))
	}
	args = append(args, f.Limit+1)
	q := fmt.Sprintf(`select i.*, u.display_name as author_display_name, w.title as work_title,
			(select count(*) from issue_comments c where c.issue_id=i.id and c.deleted_at is null)::bigint as comment_count,
			(i.author_id = $%d
			 or exists(select 1 from issue_comments c2 where c2.issue_id=i.id and c2.author_id=$%d)
			 or exists(select 1 from issue_assignees a where a.issue_id=i.id and a.user_id=$%d)) as participant
		from issues i join users u on u.id=i.author_id join works w on w.id=i.work_id
		where %s order by i.updated_at desc, i.id desc limit $%d`,
		len(args)+1, len(args)+1, len(args)+1, strings.Join(where, " and "), len(args))
	args = append(args, f.ViewerID)
	rows, err := db.All[Issue](ctx, s.Store, q, args...)
	if err != nil {
		return nil, err
	}
	hasMore := len(rows) > f.Limit
	if hasMore {
		rows = rows[:f.Limit]
	}
	ptrs := make([]*Issue, 0, len(rows))
	for i := range rows {
		rows[i].Labels = []Label{}
		rows[i].Assignees = []UserRef{}
		ptrs = append(ptrs, &rows[i])
	}
	if err := s.hydrate(ctx, ptrs); err != nil {
		return nil, err
	}
	return &ListPage{Items: rows, HasMore: hasMore}, nil
}

// MyIssueFilter 是 /api/me/issues 的过滤条件：role=author（我提交的）或 owner（我作品的待办）。
type MyIssueFilter struct {
	UserID        string
	Role          string
	WorkID        string
	State         string
	Limit         int
	BeforeUpdated *time.Time
	BeforeID      string
}

// MyIssues 返回我提交的 / 我作品下的 Issue；可见性仍由调用方逐条 policy 过滤。
func (s *Service) MyIssues(ctx context.Context, f MyIssueFilter) (*ListPage, error) {
	if f.Role == "" {
		f.Role = "author"
	}
	if f.Role != "author" && f.Role != "owner" {
		return nil, ErrInvalid("role 只能是 author 或 owner")
	}
	if f.Limit <= 0 || f.Limit > 100 {
		f.Limit = 30
	}
	where := []string{"i.deleted_at is null"}
	args := []any{f.UserID}
	if f.Role == "author" {
		where = append(where, "i.author_id=$1")
	} else {
		where = append(where, "w.owner_id=$1")
	}
	if f.WorkID != "" {
		args = append(args, f.WorkID)
		where = append(where, fmt.Sprintf("i.work_id=$%d", len(args)))
	}
	if f.State != "" {
		if !ValidState(f.State) {
			return nil, ErrInvalid("state 只能是 open 或 closed")
		}
		args = append(args, f.State)
		where = append(where, fmt.Sprintf("i.state=$%d", len(args)))
	}
	if f.BeforeUpdated != nil {
		args = append(args, *f.BeforeUpdated, f.BeforeID)
		where = append(where, fmt.Sprintf("(i.updated_at, i.id) < ($%d::timestamptz, $%d::text)", len(args)-1, len(args)))
	}
	args = append(args, f.Limit+1, f.UserID)
	q := fmt.Sprintf(`select i.*, u.display_name as author_display_name, w.title as work_title,
			(select count(*) from issue_comments c where c.issue_id=i.id and c.deleted_at is null)::bigint as comment_count,
			(i.author_id = $%d
			 or exists(select 1 from issue_comments c2 where c2.issue_id=i.id and c2.author_id=$%d)
			 or exists(select 1 from issue_assignees a where a.issue_id=i.id and a.user_id=$%d)) as participant
		from issues i join users u on u.id=i.author_id join works w on w.id=i.work_id
		where %s order by i.updated_at desc, i.id desc limit $%d`,
		len(args), len(args), len(args), strings.Join(where, " and "), len(args)-1)
	rows, err := db.All[Issue](ctx, s.Store, q, args...)
	if err != nil {
		return nil, err
	}
	hasMore := len(rows) > f.Limit
	if hasMore {
		rows = rows[:f.Limit]
	}
	ptrs := make([]*Issue, 0, len(rows))
	for i := range rows {
		rows[i].Labels = []Label{}
		rows[i].Assignees = []UserRef{}
		ptrs = append(ptrs, &rows[i])
	}
	if err := s.hydrate(ctx, ptrs); err != nil {
		return nil, err
	}
	return &ListPage{Items: rows, HasMore: hasMore}, nil
}

// hydrate 批量填充标签、指派人和修复版验证摘要，避免列表 N+1。
func (s *Service) hydrate(ctx context.Context, items []*Issue) error {
	if len(items) == 0 {
		return nil
	}
	idsList := make([]string, 0, len(items))
	index := make(map[string]*Issue, len(items))
	for _, it := range items {
		idsList = append(idsList, it.ID)
		index[it.ID] = it
	}
	type labelLink struct {
		IssueID string    `db:"issue_id"`
		ID      string    `db:"id"`
		WorkID  string    `db:"work_id"`
		Name    string    `db:"name"`
		Color   string    `db:"color"`
		Desc    string    `db:"description"`
		Created time.Time `db:"created_at"`
	}
	links, err := db.All[labelLink](ctx, s.Store, `select x.issue_id, l.id, l.work_id, l.name, l.color, l.description, l.created_at
		from issue_label_links x join issue_labels l on l.id=x.label_id
		where x.issue_id = any($1) order by lower(l.name)`, idsList)
	if err != nil {
		return err
	}
	for _, l := range links {
		if it := index[l.IssueID]; it != nil {
			it.Labels = append(it.Labels, Label{ID: l.ID, WorkID: l.WorkID, Name: l.Name,
				Color: l.Color, Description: l.Desc, CreatedAt: l.Created})
		}
	}
	type assigneeLink struct {
		IssueID     string `db:"issue_id"`
		ID          string `db:"id"`
		DisplayName string `db:"display_name"`
	}
	assignees, err := db.All[assigneeLink](ctx, s.Store, `select a.issue_id, u.id, u.display_name
		from issue_assignees a join users u on u.id=a.user_id
		where a.issue_id = any($1) order by u.display_name`, idsList)
	if err != nil {
		return err
	}
	for _, a := range assignees {
		if it := index[a.IssueID]; it != nil {
			it.Assignees = append(it.Assignees, UserRef{ID: a.ID, DisplayName: a.DisplayName})
		}
	}
	return s.hydrateVerifications(ctx, index)
}

// EditContentInput 是标题/正文编辑入参。
type EditContentInput struct {
	IssueID string
	ActorID string
	IsOwner bool
	Title   *string
	Body    *string
	Now     time.Time
}

// EditContent 编辑标题/正文并记录 edited 事件（保留 edited_at 与前后值）。
func (s *Service) EditContent(ctx context.Context, in EditContentInput) (*Issue, error) {
	if in.Title == nil && in.Body == nil {
		return nil, ErrInvalid("至少需要提供 title 或 body")
	}
	var title, body *string
	if in.Title != nil {
		t := strings.TrimSpace(*in.Title)
		if err := ValidateTitle(t); err != nil {
			return nil, err
		}
		title = &t
	}
	if in.Body != nil {
		if err := ValidateBody(*in.Body); err != nil {
			return nil, err
		}
		body = in.Body
	}
	var out *Issue
	err := s.Store.InTransaction(ctx, func(txCtx context.Context) error {
		issue, err := s.loadIssue(txCtx, in.IssueID, true, in.ActorID)
		if err != nil {
			return err
		}
		if issue.DeletedAt != nil {
			return ErrIssueNotFound()
		}
		if !CanEditContent(issue.AuthorID, in.ActorID, in.IsOwner) {
			return ErrForbidden("只有 Issue 提交者或作品所有者可以编辑")
		}
		work, err := s.loadWorkTx(txCtx, issue.WorkID, false)
		if err != nil {
			return err
		}
		if err := checkWritable(work, false); err != nil {
			return err
		}
		from := map[string]any{}
		to := map[string]any{}
		if title != nil {
			from["title"] = issue.Title
			to["title"] = *title
			issue.Title = *title
		}
		if body != nil {
			from["body"] = issue.Body
			to["body"] = *body
			issue.Body = *body
		}
		if _, err := s.Store.Exec(txCtx, `update issues set title=$2, body=$3, edited_at=$4, updated_at=$4,
			verification_revision=verification_revision+1 where id=$1`,
			issue.ID, issue.Title, issue.Body, in.Now); err != nil {
			return fmt.Errorf("更新 Issue 失败: %w", err)
		}
		if err := appendEvent(txCtx, s.Store, issue.ID, in.ActorID, EventEdited, map[string]any{
			"from": from, "to": to,
		}, in.Now); err != nil {
			return err
		}
		out, err = s.loadIssueFull(txCtx, issue.ID, in.ActorID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// StateChangeInput 是关闭/重开入参。
type StateChangeInput struct {
	IssueID          string
	ActorID          string
	ActorDisplayName string
	IsOwner          bool
	Target           string
	Reason           *string
	Now              time.Time
}

// ChangeState 执行 open<->closed 状态机迁移并写时间线事件。
func (s *Service) ChangeState(ctx context.Context, in StateChangeInput) (*Issue, error) {
	var out *Issue
	err := s.Store.InTransaction(ctx, func(txCtx context.Context) error {
		issue, err := s.loadIssue(txCtx, in.IssueID, true, in.ActorID)
		if err != nil {
			return err
		}
		if issue.DeletedAt != nil {
			return ErrIssueNotFound()
		}
		if !CanChangeState(issue.AuthorID, in.ActorID, in.IsOwner) {
			return ErrForbidden("只有 Issue 提交者或作品所有者可以关闭/重开")
		}
		work, err := s.loadWorkTx(txCtx, issue.WorkID, false)
		if err != nil {
			return err
		}
		if err := checkWritable(work, false); err != nil {
			return err
		}
		newState, newReason, err := Transition(issue.State, in.Target, in.Reason)
		if err != nil {
			return err
		}
		if newState == StateClosed {
			if _, err := s.Store.Exec(txCtx, `update issues set state='closed', state_reason=$2,
					closed_by=$3, closed_at=$4, updated_at=$4, resolution_revision=resolution_revision+1 where id=$1`,
				issue.ID, newReason, in.ActorID, in.Now); err != nil {
				return fmt.Errorf("关闭 Issue 失败: %w", err)
			}
			payload := map[string]any{"stateReason": nil}
			if newReason != nil {
				payload["stateReason"] = *newReason
			}
			if err := appendEvent(txCtx, s.Store, issue.ID, in.ActorID, EventClosed, payload, in.Now); err != nil {
				return err
			}
		} else {
			if _, err := s.Store.Exec(txCtx, `update issues set state='open', state_reason=null,
				closed_by=null, closed_at=null, updated_at=$2, fixed_version_id=null, resolution_revision=resolution_revision+1,
				verification_revision=verification_revision+1 where id=$1`, issue.ID, in.Now); err != nil {
				return fmt.Errorf("重开 Issue 失败: %w", err)
			}
			if err := appendEvent(txCtx, s.Store, issue.ID, in.ActorID, EventReopened, map[string]any{}, in.Now); err != nil {
				return err
			}
		}
		out, err = s.loadIssueFull(txCtx, issue.ID, in.ActorID)
		if err == nil && out.State == StateClosed {
			return s.notifyResolution(txCtx, out, in.ActorID, in.ActorDisplayName, false)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// SetLocked 锁定/解锁 Issue 并写 locked/unlocked 事件。
func (s *Service) SetLocked(ctx context.Context, issueID, actorID string, locked bool, now time.Time) (*Issue, error) {
	var out *Issue
	err := s.Store.InTransaction(ctx, func(txCtx context.Context) error {
		issue, err := s.loadIssue(txCtx, issueID, true, actorID)
		if err != nil {
			return err
		}
		if issue.DeletedAt != nil {
			return ErrIssueNotFound()
		}
		work, err := s.loadWorkTx(txCtx, issue.WorkID, false)
		if err != nil {
			return err
		}
		if err := checkWritable(work, false); err != nil {
			return err
		}
		if issue.Locked == locked {
			out = issue
			return nil
		}
		if _, err := s.Store.Exec(txCtx, `update issues set locked=$2, updated_at=$3 where id=$1`, issue.ID, locked, now); err != nil {
			return fmt.Errorf("更新锁定状态失败: %w", err)
		}
		evt := EventUnlocked
		if locked {
			evt = EventLocked
		}
		if err := appendEvent(txCtx, s.Store, issue.ID, actorID, evt, map[string]any{"locked": locked}, now); err != nil {
			return err
		}
		out, err = s.loadIssueFull(txCtx, issue.ID, actorID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// SetVisibility 修改单条 Issue 可见性（私有作品不能公开，DB 触发器兜底）。
func (s *Service) SetVisibility(ctx context.Context, issueID, actorID, visibility string, now time.Time) (*Issue, error) {
	if !ValidVisibility(visibility) {
		return nil, ErrInvalid("visibility 只能是 public 或 internal")
	}
	var out *Issue
	err := s.Store.InTransaction(ctx, func(txCtx context.Context) error {
		issue, err := s.loadIssue(txCtx, issueID, true, actorID)
		if err != nil {
			return err
		}
		if issue.DeletedAt != nil {
			return ErrIssueNotFound()
		}
		work, err := s.loadWorkTx(txCtx, issue.WorkID, false)
		if err != nil {
			return err
		}
		if err := checkWritable(work, false); err != nil {
			return err
		}
		if visibility == VisibilityPublic && !(work.Visibility == "public" && work.IssuesVisibility == VisibilityPublic) {
			return ErrInvalid("只有公开作品且作品 Issues 设置为公开时才能把单条 Issue 设为公开")
		}
		if issue.Visibility == visibility {
			out = issue
			return nil
		}
		if _, err := s.Store.Exec(txCtx, `update issues set visibility=$2, updated_at=$3 where id=$1`, issue.ID, visibility, now); err != nil {
			if dbErr := asConstraintViolation(err); dbErr != nil {
				return dbErr
			}
			return fmt.Errorf("更新 Issue 可见性失败: %w", err)
		}
		if err := appendEvent(txCtx, s.Store, issue.ID, actorID, EventEdited, map[string]any{
			"from": map[string]any{"visibility": issue.Visibility},
			"to":   map[string]any{"visibility": visibility},
		}, now); err != nil {
			return err
		}
		out, err = s.loadIssueFull(txCtx, issue.ID, actorID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// SetFixedVersion 关联修复版本（仅 closed/completed；必须同作品、已发布、未撤回、晚于上下文版本）。
func (s *Service) SetFixedVersion(ctx context.Context, issueID, actorID, versionID string, now time.Time) (*Issue, error) {
	var out *Issue
	err := s.Store.InTransaction(ctx, func(txCtx context.Context) error {
		issue, err := s.loadIssue(txCtx, issueID, true, actorID)
		if err != nil {
			return err
		}
		if issue.DeletedAt != nil {
			return ErrIssueNotFound()
		}
		work, err := s.loadWorkTx(txCtx, issue.WorkID, false)
		if err != nil {
			return err
		}
		if err := checkWritable(work, false); err != nil {
			return err
		}
		if versionID == "" {
			if issue.FixedVersionID == nil {
				out, err = s.loadIssueFull(txCtx, issue.ID, actorID)
				return err
			}
			if _, err := s.Store.Exec(txCtx, `update issues set fixed_version_id=null, updated_at=$2, resolution_revision=resolution_revision+1 where id=$1`, issue.ID, now); err != nil {
				return err
			}
			if err := appendEvent(txCtx, s.Store, issue.ID, actorID, EventEdited, map[string]any{
				"from": map[string]any{"fixedVersionId": issue.FixedVersionID},
				"to":   map[string]any{"fixedVersionId": nil},
			}, now); err != nil {
				return err
			}
			out, err = s.loadIssueFull(txCtx, issue.ID, actorID)
			return err
		}
		if issue.State != StateClosed || issue.StateReason == nil || *issue.StateReason != ReasonCompleted {
			return ErrInvalidState("只有关闭原因为 completed 的 Issue 才能关联修复版本")
		}
		candidate, err := versionInWork(txCtx, s.Store, work.ID, versionID)
		if err != nil {
			return err
		}
		var contextVersion *VersionRef
		if issue.VersionContextID != nil {
			contextVersion, err = versionInWork(txCtx, s.Store, work.ID, *issue.VersionContextID)
			if err != nil {
				return err
			}
		}
		if err := ValidateFixedVersion(work.ID, candidate, contextVersion); err != nil {
			return err
		}
		if issue.FixedVersionID != nil && *issue.FixedVersionID == candidate.ID {
			out, err = s.loadIssueFull(txCtx, issue.ID, actorID)
			return err
		}
		if _, err := s.Store.Exec(txCtx, `update issues set fixed_version_id=$2, updated_at=$3, resolution_revision=resolution_revision+1 where id=$1`, issue.ID, candidate.ID, now); err != nil {
			return fmt.Errorf("更新 fixedVersionId 失败: %w", err)
		}
		if err := appendEvent(txCtx, s.Store, issue.ID, actorID, EventEdited, map[string]any{
			"from": map[string]any{"fixedVersionId": issue.FixedVersionID},
			"to":   map[string]any{"fixedVersionId": candidate.ID},
		}, now); err != nil {
			return err
		}
		out, err = s.loadIssueFull(txCtx, issue.ID, actorID)
		if err != nil {
			return err
		}
		return s.notifyResolution(txCtx, out, actorID, "", true)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// SetLabels 覆盖式设置 Issue 标签（校验标签属于作品、记录 labeled/unlabeled 事件）。
func (s *Service) SetLabels(ctx context.Context, issueID, actorID string, labelIDs []string, now time.Time) (*Issue, error) {
	labelIDs = uniqStrings(labelIDs)
	var out *Issue
	err := s.Store.InTransaction(ctx, func(txCtx context.Context) error {
		issue, err := s.loadIssue(txCtx, issueID, true, actorID)
		if err != nil {
			return err
		}
		if issue.DeletedAt != nil {
			return ErrIssueNotFound()
		}
		work, err := s.loadWorkTx(txCtx, issue.WorkID, false)
		if err != nil {
			return err
		}
		if err := checkWritable(work, false); err != nil {
			return err
		}
		if len(labelIDs) > 0 {
			found, err := db.All[Label](txCtx, s.Store, `select id, work_id, name, color, description, created_at
				from issue_labels where work_id=$1 and id = any($2)`, work.ID, labelIDs)
			if err != nil {
				return err
			}
			if len(found) != len(labelIDs) {
				return ErrLabelNotFound()
			}
		}
		current, err := db.All[struct {
			LabelID string `db:"label_id"`
			Name    string `db:"name"`
		}](txCtx, s.Store, `select x.label_id, l.name from issue_label_links x
			join issue_labels l on l.id=x.label_id where x.issue_id=$1`, issue.ID)
		if err != nil {
			return err
		}
		currentSet := map[string]string{}
		for _, c := range current {
			currentSet[c.LabelID] = c.Name
		}
		want := make(map[string]bool, len(labelIDs))
		for _, id := range labelIDs {
			want[id] = true
		}
		for _, id := range labelIDs {
			if _, ok := currentSet[id]; ok {
				continue
			}
			if _, err := s.Store.Exec(txCtx, `insert into issue_label_links(issue_id,label_id) values($1,$2)
				on conflict do nothing`, issue.ID, id); err != nil {
				return err
			}
		}
		for id, name := range currentSet {
			if want[id] {
				continue
			}
			if _, err := s.Store.Exec(txCtx, `delete from issue_label_links where issue_id=$1 and label_id=$2`, issue.ID, id); err != nil {
				return err
			}
			if err := appendEvent(txCtx, s.Store, issue.ID, actorID, EventUnlabeled, map[string]any{
				"labelId": id, "name": name,
			}, now); err != nil {
				return err
			}
		}
		for _, id := range labelIDs {
			if _, ok := currentSet[id]; ok {
				continue
			}
			var name string
			if err := s.Store.QueryRow(txCtx, `select name from issue_labels where id=$1`, id).Scan(&name); err != nil {
				return err
			}
			if err := appendEvent(txCtx, s.Store, issue.ID, actorID, EventLabeled, map[string]any{
				"labelId": id, "name": name,
			}, now); err != nil {
				return err
			}
		}
		if _, err := s.Store.Exec(txCtx, `update issues set updated_at=$2 where id=$1`, issue.ID, now); err != nil {
			return err
		}
		out, err = s.loadIssueFull(txCtx, issue.ID, actorID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// SetAssignees 覆盖式设置指派人（active 用户；重复指派幂等；记录 assigned/unassigned 事件）。
func (s *Service) SetAssignees(ctx context.Context, issueID, actorID, actorDisplayName string, userIDs []string, now time.Time) (*Issue, error) {
	userIDs = uniqStrings(userIDs)
	var out *Issue
	added := make([]string, 0, len(userIDs))
	err := s.Store.InTransaction(ctx, func(txCtx context.Context) error {
		issue, err := s.loadIssue(txCtx, issueID, true, actorID)
		if err != nil {
			return err
		}
		if issue.DeletedAt != nil {
			return ErrIssueNotFound()
		}
		work, err := s.loadWorkTx(txCtx, issue.WorkID, false)
		if err != nil {
			return err
		}
		if err := checkWritable(work, false); err != nil {
			return err
		}
		if len(userIDs) > 0 {
			found, err := db.All[UserRef](txCtx, s.Store, `select id, display_name from users
				where id = any($1) and status='active'`, userIDs)
			if err != nil {
				return err
			}
			if len(found) != len(userIDs) {
				return ErrInvalid("被指派用户不存在或不可用")
			}
		}
		current, err := db.All[struct {
			UserID string `db:"user_id"`
		}](txCtx, s.Store, `select user_id from issue_assignees where issue_id=$1`, issue.ID)
		if err != nil {
			return err
		}
		currentSet := map[string]bool{}
		for _, c := range current {
			currentSet[c.UserID] = true
		}
		want := make(map[string]bool, len(userIDs))
		for _, id := range userIDs {
			want[id] = true
			if currentSet[id] {
				continue
			}
			if _, err := s.Store.Exec(txCtx, `insert into issue_assignees(issue_id,user_id,assigned_at)
				values($1,$2,$3) on conflict do nothing`, issue.ID, id, now); err != nil {
				return err
			}
			added = append(added, id)
			if err := appendEvent(txCtx, s.Store, issue.ID, actorID, EventAssigned, map[string]any{
				"userId": id,
			}, now); err != nil {
				return err
			}
		}
		for id := range currentSet {
			if want[id] {
				continue
			}
			if _, err := s.Store.Exec(txCtx, `delete from issue_assignees where issue_id=$1 and user_id=$2`, issue.ID, id); err != nil {
				return err
			}
			if err := appendEvent(txCtx, s.Store, issue.ID, actorID, EventUnassigned, map[string]any{
				"userId": id,
			}, now); err != nil {
				return err
			}
		}
		if _, err := s.Store.Exec(txCtx, `update issues set updated_at=$2 where id=$1`, issue.ID, now); err != nil {
			return err
		}
		out, err = s.loadIssueFull(txCtx, issue.ID, actorID)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.notifyIssueAssigned(ctx, out, added, actorID, actorDisplayName)
	return out, nil
}

// SetHidden 管理员隐藏/恢复 Issue；隐藏理由只落库（hidden_reason），不写入公开时间线 payload。
func (s *Service) SetHidden(ctx context.Context, issueID, actorID string, hidden bool, reason string, now time.Time) (*Issue, error) {
	reason = strings.TrimSpace(reason)
	if hidden {
		if n := RuneLen(reason); n < 1 || n > HiddenReasonMaxRunes {
			return nil, ErrInvalid("隐藏理由必须为 1–400 个字符")
		}
	}
	var out *Issue
	err := s.Store.InTransaction(ctx, func(txCtx context.Context) error {
		issue, err := s.loadIssue(txCtx, issueID, true, actorID)
		if err != nil {
			return err
		}
		if issue.DeletedAt != nil {
			return ErrIssueNotFound()
		}
		if hidden == issue.Hidden() {
			out = issue
			return nil
		}
		if hidden {
			if _, err := s.Store.Exec(txCtx, `update issues set hidden_at=$2, hidden_by=$3, hidden_reason=$4, updated_at=$2 where id=$1`,
				issue.ID, now, actorID, reason); err != nil {
				return fmt.Errorf("隐藏 Issue 失败: %w", err)
			}
			if err := appendEvent(txCtx, s.Store, issue.ID, actorID, EventHidden, map[string]any{}, now); err != nil {
				return err
			}
		} else {
			if _, err := s.Store.Exec(txCtx, `update issues set hidden_at=null, hidden_by=null, hidden_reason=null, updated_at=$2 where id=$1`,
				issue.ID, now); err != nil {
				return fmt.Errorf("恢复 Issue 失败: %w", err)
			}
			if err := appendEvent(txCtx, s.Store, issue.ID, actorID, EventUnhidden, map[string]any{}, now); err != nil {
				return err
			}
		}
		out, err = s.loadIssueFull(txCtx, issue.ID, actorID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// SoftDelete 软删除 Issue（公开面 404、列表不出现，审计保留）。
func (s *Service) SoftDelete(ctx context.Context, issueID, actorID string, now time.Time) error {
	return s.Store.InTransaction(ctx, func(txCtx context.Context) error {
		issue, err := s.loadIssue(txCtx, issueID, true, actorID)
		if err != nil {
			return err
		}
		if issue.DeletedAt != nil {
			return nil
		}
		if _, err := s.Store.Exec(txCtx, `update issues set deleted_at=$2, updated_at=$2 where id=$1`, issue.ID, now); err != nil {
			return fmt.Errorf("删除 Issue 失败: %w", err)
		}
		return appendEvent(txCtx, s.Store, issue.ID, actorID, EventDeleted, map[string]any{}, now)
	})
}

// ---------- 评论 ----------

// AddCommentInput 是发表评论入参。
type AddCommentInput struct {
	IssueID          string
	ActorID          string
	ActorDisplayName string
	IsOwner          bool
	IsAdmin          bool
	Body             string
	Now              time.Time
}

// AddComment 发表评论：事务内校验锁定/归档/下架/限流并更新 Issue 活跃时间。
func (s *Service) AddComment(ctx context.Context, in AddCommentInput) (*Comment, error) {
	body := strings.TrimSpace(in.Body)
	if err := ValidateCommentBody(body); err != nil {
		return nil, err
	}
	var out *Comment
	err := s.Store.InTransaction(ctx, func(txCtx context.Context) error {
		issue, err := s.loadIssue(txCtx, in.IssueID, true, in.ActorID)
		if err != nil {
			return err
		}
		if issue.DeletedAt != nil {
			return ErrIssueNotFound()
		}
		work, err := s.loadWorkTx(txCtx, issue.WorkID, false)
		if err != nil {
			return err
		}
		if err := checkWritable(work, false); err != nil {
			return err
		}
		if !CommentAllowed(issue.Locked, in.IsOwner, in.IsAdmin) {
			return ErrIssueLocked()
		}
		count, err := countCommentsInWindow(txCtx, s.Store, issue.WorkID, in.ActorID)
		if err != nil {
			return err
		}
		if err := CheckCommentRateLimit(count); err != nil {
			return err
		}
		comment := &Comment{ID: ids.New("cmt"), IssueID: issue.ID, AuthorID: in.ActorID,
			AuthorDisplayName: in.ActorDisplayName, Body: body, CreatedAt: in.Now}
		if _, err := s.Store.Exec(txCtx, `insert into issue_comments(id,issue_id,author_id,body,created_at)
			values($1,$2,$3,$4,$5)`, comment.ID, comment.IssueID, comment.AuthorID, comment.Body, comment.CreatedAt); err != nil {
			return fmt.Errorf("写入评论失败: %w", err)
		}
		if _, err := s.Store.Exec(txCtx, `update issues set updated_at=$2 where id=$1`, issue.ID, in.Now); err != nil {
			return err
		}
		out = comment
		return nil
	})
	if err != nil {
		return nil, err
	}
	if loaded, err := s.loadIssueFull(ctx, in.IssueID, in.ActorID); err == nil {
		if work, werr := s.loadWorkTx(ctx, loaded.WorkID, false); werr == nil {
			s.notifyIssueCommented(ctx, loaded, out.ID, work.OwnerID, in.ActorID, in.ActorDisplayName)
		}
	}
	return out, nil
}

// ListComments 返回未删除评论（按创建时间升序）。
func (s *Service) ListComments(ctx context.Context, issueID string) ([]Comment, error) {
	rows, err := db.All[Comment](ctx, s.Store, `select c.*, u.display_name as author_display_name
		from issue_comments c join users u on u.id=c.author_id
		where c.issue_id=$1 and c.deleted_at is null order by c.created_at asc, c.id asc`, issueID)
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// GetComment 读取评论（含已软删除行，调用方按 DeletedAt 判断）。
func (s *Service) GetComment(ctx context.Context, issueID, commentID string) (*Comment, error) {
	c, err := db.One[Comment](ctx, s.Store, `select c.*, u.display_name as author_display_name
		from issue_comments c join users u on u.id=c.author_id
		where c.issue_id=$1 and c.id=$2`, issueID, commentID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, ErrCommentNotFound()
		}
		return nil, err
	}
	return c, nil
}

// EditCommentInput 是编辑评论入参。
type EditCommentInput struct {
	IssueID   string
	CommentID string
	ActorID   string
	Body      string
	Now       time.Time
}

// EditComment 编辑自己的评论（保留 edited_at）。
func (s *Service) EditComment(ctx context.Context, in EditCommentInput) (*Comment, error) {
	body := strings.TrimSpace(in.Body)
	if err := ValidateCommentBody(body); err != nil {
		return nil, err
	}
	var out *Comment
	err := s.Store.InTransaction(ctx, func(txCtx context.Context) error {
		issue, err := s.loadIssue(txCtx, in.IssueID, false, in.ActorID)
		if err != nil {
			return err
		}
		if issue.DeletedAt != nil {
			return ErrIssueNotFound()
		}
		comment, err := s.GetComment(txCtx, in.IssueID, in.CommentID)
		if err != nil {
			return err
		}
		if comment.DeletedAt != nil {
			return ErrCommentNotFound()
		}
		if comment.AuthorID != in.ActorID {
			return ErrForbidden("只有评论作者可以编辑评论")
		}
		work, err := s.loadWorkTx(txCtx, issue.WorkID, false)
		if err != nil {
			return err
		}
		if err := checkWritable(work, false); err != nil {
			return err
		}
		if _, err := s.Store.Exec(txCtx, `update issue_comments set body=$2, edited_at=$3 where id=$1`,
			comment.ID, body, in.Now); err != nil {
			return fmt.Errorf("更新评论失败: %w", err)
		}
		updated, err := s.GetComment(txCtx, in.IssueID, in.CommentID)
		if err != nil {
			return err
		}
		out = updated
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteCommentInput 是软删除评论入参。
type DeleteCommentInput struct {
	IssueID   string
	CommentID string
	ActorID   string
	IsOwner   bool
	IsAdmin   bool
	Now       time.Time
}

// DeleteComment 软删除评论：评论作者、作品所有者或（管理员处置入口传入的）管理员。
func (s *Service) DeleteComment(ctx context.Context, in DeleteCommentInput) error {
	return s.Store.InTransaction(ctx, func(txCtx context.Context) error {
		issue, err := s.loadIssue(txCtx, in.IssueID, false, in.ActorID)
		if err != nil {
			return err
		}
		if issue.DeletedAt != nil {
			return ErrIssueNotFound()
		}
		comment, err := s.GetComment(txCtx, in.IssueID, in.CommentID)
		if err != nil {
			return err
		}
		if comment.DeletedAt != nil {
			return ErrCommentNotFound()
		}
		if !CommentAllowed(issue.Locked, in.IsOwner, in.IsAdmin) {
			return ErrIssueLocked()
		}
		if !CanDeleteComment(comment.AuthorID, in.ActorID, in.IsOwner) && !in.IsAdmin {
			return ErrForbidden("只有评论作者或作品所有者可以删除评论")
		}
		if _, err := s.Store.Exec(txCtx, `update issue_comments set deleted_at=$2 where id=$1`, comment.ID, in.Now); err != nil {
			return fmt.Errorf("删除评论失败: %w", err)
		}
		if _, err := s.Store.Exec(txCtx, `update issues set updated_at=$2 where id=$1`, issue.ID, in.Now); err != nil {
			return err
		}
		return nil
	})
}

// ---------- 时间线 ----------

// ListEvents 返回 Issue 时间线（按创建时间升序）。
func (s *Service) ListEvents(ctx context.Context, issueID string) ([]Event, error) {
	rows, err := db.All[Event](ctx, s.Store, `select e.id, e.issue_id, e.actor_id, e.type, e.payload, e.created_at,
			u.display_name as actor_display_name
		from issue_events e left join users u on u.id=e.actor_id
		where e.issue_id=$1 order by e.created_at asc, e.id asc`, issueID)
	if err != nil {
		return nil, err
	}
	return rows, nil
}

func appendEvent(ctx context.Context, q *db.Store, issueID, actorID string, eventType EventType, payload map[string]any, now time.Time) error {
	var actor *string
	if actorID != "" {
		a := actorID
		actor = &a
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("序列化 Issue 事件失败: %w", err)
	}
	if raw == nil {
		raw = []byte("{}")
	}
	if _, err := q.Exec(ctx, `insert into issue_events(id,issue_id,actor_id,type,payload,created_at)
		values($1,$2,$3,$4,$5,$6)`, ids.New("evt"), issueID, actor, string(eventType), raw, now); err != nil {
		return fmt.Errorf("写入 Issue 事件失败: %w", err)
	}
	return nil
}

// ---------- 标签 ----------

// ListLabels 返回作品标签；作品还没有任何标签时懒初始化 bug/enhancement/question。
func (s *Service) ListLabels(ctx context.Context, workID string) ([]Label, error) {
	var labels []Label
	err := s.Store.InTransaction(ctx, func(txCtx context.Context) error {
		var count int
		if err := s.Store.QueryRow(txCtx, `select count(*) from issue_labels where work_id=$1`, workID).Scan(&count); err != nil {
			return err
		}
		if count == 0 {
			for _, t := range DefaultLabels() {
				if _, err := s.Store.Exec(txCtx, `insert into issue_labels(id,work_id,name,color,description,created_at)
					values($1,$2,$3,$4,$5,now()) on conflict do nothing`,
					ids.New("lbl"), workID, t.Name, t.Color, t.Description); err != nil {
					return fmt.Errorf("初始化默认标签失败: %w", err)
				}
			}
		}
		rows, err := db.All[Label](txCtx, s.Store, `select id, work_id, name, color, description, created_at
			from issue_labels where work_id=$1 order by lower(name)`, workID)
		if err != nil {
			return err
		}
		labels = rows
		return nil
	})
	if err != nil {
		return nil, err
	}
	if labels == nil {
		labels = []Label{}
	}
	return labels, nil
}

// CreateLabel 新建作品标签（作品内大小写不敏感唯一）。
func (s *Service) CreateLabel(ctx context.Context, workID, name, color, description string) (*Label, error) {
	name = strings.TrimSpace(name)
	color = strings.TrimSpace(color)
	description = strings.TrimSpace(description)
	if err := ValidateLabel(name, color, description); err != nil {
		return nil, err
	}
	label := &Label{ID: ids.New("lbl"), WorkID: workID, Name: name,
		Color: NormalizeColor(color), Description: description, CreatedAt: time.Now().UTC()}
	if _, err := s.Store.Exec(ctx, `insert into issue_labels(id,work_id,name,color,description,created_at)
		values($1,$2,$3,$4,$5,$6)`, label.ID, label.WorkID, label.Name, label.Color, label.Description, label.CreatedAt); err != nil {
		if db.IsUniqueViolation(err) {
			return nil, ErrLabelExists()
		}
		return nil, fmt.Errorf("新建标签失败: %w", err)
	}
	return label, nil
}

// UpdateLabelInput 是标签部分更新入参（nil 表示不修改）。
type UpdateLabelInput struct {
	WorkID      string
	LabelID     string
	Name        *string
	Color       *string
	Description *string
}

// UpdateLabel 编辑作品标签。
func (s *Service) UpdateLabel(ctx context.Context, in UpdateLabelInput) (*Label, error) {
	label, err := db.One[Label](ctx, s.Store, `select id, work_id, name, color, description, created_at
		from issue_labels where id=$1 and work_id=$2`, in.LabelID, in.WorkID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, ErrLabelNotFound()
		}
		return nil, err
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if n := RuneLen(name); n < 1 || n > LabelNameMaxRunes {
			return nil, ErrInvalid("标签名必须为 1–30 个字符")
		}
		label.Name = name
	}
	if in.Color != nil {
		color := strings.TrimSpace(*in.Color)
		if !validHexColor(color) {
			return nil, ErrInvalid("标签颜色必须是 6 位十六进制颜色值（如 d73a4a）")
		}
		label.Color = NormalizeColor(color)
	}
	if in.Description != nil {
		description := strings.TrimSpace(*in.Description)
		if RuneLen(description) > LabelDescriptionMaxRunes {
			return nil, ErrInvalid("标签描述不能超过 200 个字符")
		}
		label.Description = description
	}
	if _, err := s.Store.Exec(ctx, `update issue_labels set name=$2, color=$3, description=$4 where id=$1`,
		label.ID, label.Name, label.Color, label.Description); err != nil {
		if db.IsUniqueViolation(err) {
			return nil, ErrLabelExists()
		}
		return nil, fmt.Errorf("更新标签失败: %w", err)
	}
	return label, nil
}

// DeleteLabel 删除作品标签（关联链接级联删除）。
func (s *Service) DeleteLabel(ctx context.Context, workID, labelID string) error {
	tag, err := s.Store.Exec(ctx, `delete from issue_labels where id=$1 and work_id=$2`, labelID, workID)
	if err != nil {
		return fmt.Errorf("删除标签失败: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrLabelNotFound()
	}
	return nil
}

// ---------- 内部辅助 ----------

func versionInWork(ctx context.Context, q db.Queryer, workID, versionID string) (*VersionRef, error) {
	v, err := db.One[struct {
		ID          string     `db:"id"`
		WorkID      string     `db:"work_id"`
		Status      string     `db:"status"`
		PublishedAt *time.Time `db:"published_at"`
		WithdrawnAt *time.Time `db:"withdrawn_at"`
	}](ctx, q, `select id, work_id, status, published_at, withdrawn_at from work_versions
		where id=$1 and work_id=$2`, versionID, workID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, ErrVersionNotFound()
		}
		return nil, err
	}
	return &VersionRef{ID: v.ID, WorkID: v.WorkID, Status: v.Status,
		PublishedAt: v.PublishedAt, WithdrawnAt: v.WithdrawnAt}, nil
}

func countIssuesInWindow(ctx context.Context, q db.Queryer, workID, authorID string) (int, error) {
	var count int
	err := q.QueryRow(ctx, `select count(*) from issues
		where work_id=$1 and author_id=$2 and created_at > now() - interval '24 hours'`, workID, authorID).Scan(&count)
	return count, err
}

func countCommentsInWindow(ctx context.Context, q db.Queryer, workID, authorID string) (int, error) {
	var count int
	err := q.QueryRow(ctx, `select count(*) from issue_comments c join issues i on i.id=c.issue_id
		where i.work_id=$1 and c.author_id=$2 and c.created_at > now() - interval '24 hours'`, workID, authorID).Scan(&count)
	return count, err
}

func uniqStrings(in []string) []string {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// asConstraintViolation 把 DB check 触发（23514，如私有作品公开 Issue 的兜底触发器）
// 翻译为领域 invalid 错误，避免 500。
func asConstraintViolation(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23514" {
		return ErrInvalid("私有作品不能有公开 Issue")
	}
	return nil
}
