package reports

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"yaji/internal/db"
	"yaji/internal/ids"
)

// Service 是举报服务层：负责 DB 持久化/状态机/处置留痕，不做 HTTP 与可见性授权。
func nullableTarget(id string) *string {
	if id == "" {
		return nil
	}
	return &id
}

type Service struct {
	Store *db.Store
}

// New 构造举报服务。
func New(store *db.Store) *Service { return &Service{Store: store} }

// Report 是 reports 行 + 管理员/提交者表示所需投影（内部理由只进管理员表示）。
type Report struct {
	ID             string     `db:"id"`
	TargetType     string     `db:"target_type"`
	TargetID       *string    `db:"target_id"`
	TargetTopicID  *string    `db:"target_topic_id"`
	WorkID         string     `db:"work_id"`
	VersionID      *string    `db:"version_id"`
	ReporterID     string     `db:"reporter_id"`
	Category       string     `db:"category"`
	Detail         string     `db:"detail"`
	Status         string     `db:"status"`
	InternalReason *string    `db:"internal_reason"`
	Resolution     *string    `db:"resolution"`
	HandledBy      *string    `db:"handled_by"`
	HandledAt      *time.Time `db:"handled_at"`
	CreatedAt      time.Time  `db:"created_at"`
	UpdatedAt      time.Time  `db:"updated_at"`

	// 投影字段（不落库）。
	ReporterDisplayName  string     `db:"reporter_display_name"`
	HandledByDisplayName *string    `db:"handled_by_display_name"`
	WorkTitle            string     `db:"work_title"`
	WorkOwnerID          string     `db:"work_owner_id"`
	WorkVisibility       string     `db:"work_visibility"`
	WorkModerationState  string     `db:"work_moderation_state"`
	WorkArchivedAt       *time.Time `db:"work_archived_at"`
}

// SubmitInput 是提交举报入参。
type SubmitInput struct {
	WorkID     string
	TargetType string
	TargetID   string
	ReporterID string
	Category   string
	Detail     string
	VersionID  string
	Now        time.Time
}

// Submit 提交举报：校验分类/详情/关联版本属于目标作品后写入（不自动下架/撤回）。
func (s *Service) Submit(ctx context.Context, in SubmitInput) (*Report, error) {
	detail := strings.TrimSpace(in.Detail)
	if err := ValidateSubmit(in.Category, detail); err != nil {
		return nil, err
	}
	if in.VersionID != "" {
		if _, err := versionInWork(ctx, s.Store, in.WorkID, in.VersionID); err != nil {
			return nil, err
		}
	}
	if in.TargetType == "" {
		in.TargetType = "work"
	}
	if in.TargetType != "work" && in.TargetType != "topic" && in.TargetType != "topic_reply" {
		return nil, ErrInvalid("举报目标类型无效")
	}
	if (in.TargetType == "work") != (in.TargetID == "") {
		return nil, ErrInvalid("举报目标 ID 无效")
	}
	report := &Report{
		ID: ids.New("rpt"), WorkID: in.WorkID, TargetType: in.TargetType, TargetID: nullableTarget(in.TargetID), ReporterID: in.ReporterID,
		Category: in.Category, Detail: detail, Status: StatusOpen,
		CreatedAt: in.Now, UpdatedAt: in.Now,
	}
	if in.VersionID != "" {
		v := in.VersionID
		report.VersionID = &v
	}
	insert := func(tx context.Context) error {
		if in.TargetType == "topic" || in.TargetType == "topic_reply" {
			var visibility, moderationState, issuesVisibility string
			var issuesEnabled bool
			if err := s.Store.QueryRow(tx, `select visibility,moderation_state,issues_enabled,issues_visibility from works where id=$1 for share`, in.WorkID).Scan(&visibility, &moderationState, &issuesEnabled, &issuesVisibility); err != nil || visibility != "public" || moderationState == "taken_down" || !issuesEnabled || issuesVisibility != "public" {
				return ErrReportNotFound()
			}
		}
		if in.TargetType == "topic" {
			var targetWorkID string
			if err := s.Store.QueryRow(tx, `select work_id from work_topics where id=$1 and hidden_at is null for share`, in.TargetID).Scan(&targetWorkID); err != nil || targetWorkID != in.WorkID {
				return ErrReportNotOpen("举报目标不可用")
			}
		} else if in.TargetType == "topic_reply" {
			var targetWorkID string
			if err := s.Store.QueryRow(tx, `select t.work_id from work_topic_replies r join work_topics t on t.id=r.topic_id where r.id=$1 and r.deleted_at is null and t.hidden_at is null for share of t,r`, in.TargetID).Scan(&targetWorkID); err != nil || targetWorkID != in.WorkID {
				return ErrReportNotOpen("举报目标不可用")
			}
		}
		_, err := s.Store.Exec(tx, `insert into reports(
			id,work_id,target_type,target_id,version_id,reporter_id,category,detail,status,created_at,updated_at)
		values($1,$2,$3,$4,$5,$6,$7,$8,'open',$9,$9)`,
			report.ID, report.WorkID, report.TargetType, report.TargetID, report.VersionID, report.ReporterID,
			report.Category, report.Detail, report.CreatedAt)
		return err
	}
	if in.TargetType == "work" {
		if err := insert(ctx); err != nil {
			return nil, fmt.Errorf("提交举报失败: %w", err)
		}
	} else if err := s.Store.InTransaction(ctx, insert); err != nil {
		return nil, fmt.Errorf("提交举报失败: %w", err)
	}
	return s.GetByID(ctx, report.ID)
}

// GetByID 读取举报（含内部理由；调用方必须先经 policy.EvaluateReport 授权，
// 并且只把内部理由放进管理员表示）。
func (s *Service) GetByID(ctx context.Context, reportID string) (*Report, error) {
	report, err := s.load(ctx, `where r.id=$1`, reportID)
	if err != nil {
		return nil, err
	}
	return report, nil
}

func (s *Service) load(ctx context.Context, cond string, args ...any) (*Report, error) {
	q := `select r.*, ru.display_name as reporter_display_name,
			hu.display_name as handled_by_display_name,
			w.title as work_title, w.owner_id as work_owner_id,
			w.visibility as work_visibility, w.moderation_state as work_moderation_state,
			w.archived_at as work_archived_at,
		case when r.target_type='topic' then r.target_id
		     when r.target_type='topic_reply' then (select topic_id from work_topic_replies where id=r.target_id)
		     else null end as target_topic_id
		from reports r
		join users ru on ru.id=r.reporter_id
		left join users hu on hu.id=r.handled_by
		join works w on w.id=r.work_id ` + cond
	report, err := db.One[Report](ctx, s.Store, q, args...)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, ErrReportNotFound()
		}
		return nil, err
	}
	return report, nil
}

// ListFilter 是举报列表过滤条件。
type ListFilter struct {
	ReporterID    string // 非空：只查该提交者（GET /api/me/reports）
	Status        string
	Category      string
	WorkID        string
	Limit         int
	BeforeCreated *time.Time
	BeforeID      string
}

// Page 是举报分页结果。
type Page struct {
	Items   []Report
	HasMore bool
}

// List 查询举报列表。管理员队列（ReporterID 为空）只返回曾公开作品（ever_public）上的
// 举报作为候选；逐条“公开/已下架”判定仍由调用方用作品读守卫完成。
func (s *Service) List(ctx context.Context, f ListFilter) (*Page, error) {
	if f.Limit <= 0 || f.Limit > 100 {
		f.Limit = 30
	}
	where := []string{"true"}
	args := []any{}
	add := func(cond string, val any) {
		args = append(args, val)
		where = append(where, fmt.Sprintf(cond, len(args)))
	}
	if f.ReporterID != "" {
		add("r.reporter_id=$%d", f.ReporterID)
	} else {
		where = append(where, "w.ever_public = true")
	}
	if f.Status != "" {
		if !ValidStatus(f.Status) {
			return nil, ErrInvalid("status 只能是 open/reviewing/resolved/dismissed")
		}
		add("r.status=$%d", f.Status)
	}
	if f.Category != "" {
		if !ValidCategory(f.Category) {
			return nil, ErrInvalid("category 不合法")
		}
		add("r.category=$%d", f.Category)
	}
	if f.WorkID != "" {
		add("r.work_id=$%d", f.WorkID)
	}
	if f.BeforeCreated != nil {
		args = append(args, *f.BeforeCreated, f.BeforeID)
		where = append(where, fmt.Sprintf("(r.created_at, r.id) < ($%d::timestamptz, $%d::text)", len(args)-1, len(args)))
	}
	args = append(args, f.Limit+1)
	q := fmt.Sprintf(`select r.*, ru.display_name as reporter_display_name,
			hu.display_name as handled_by_display_name,
			w.title as work_title, w.owner_id as work_owner_id,
			w.visibility as work_visibility, w.moderation_state as work_moderation_state,
			w.archived_at as work_archived_at,
		case when r.target_type='topic' then r.target_id
		     when r.target_type='topic_reply' then (select topic_id from work_topic_replies where id=r.target_id)
		     else null end as target_topic_id
		from reports r
		join users ru on ru.id=r.reporter_id
		left join users hu on hu.id=r.handled_by
		join works w on w.id=r.work_id
		where %s order by r.created_at desc, r.id desc limit $%d`,
		strings.Join(where, " and "), len(args))
	rows, err := db.All[Report](ctx, s.Store, q, args...)
	if err != nil {
		return nil, err
	}
	hasMore := len(rows) > f.Limit
	if hasMore {
		rows = rows[:f.Limit]
	}
	return &Page{Items: rows, HasMore: hasMore}, nil
}

// DecideInput 是管理员处置举报入参。
type DecideInput struct {
	ReportID       string
	ActorID        string
	Decision       string
	InternalReason string
	Resolution     string
	Now            time.Time
}

// Decide 执行举报状态机迁移并记录内部理由/处置结果/处置人。
// 不自动下架、撤回或关闭关联 Issue/作品。
func (s *Service) Decide(ctx context.Context, in DecideInput) (*Report, error) {
	internalReason := strings.TrimSpace(in.InternalReason)
	resolution := strings.TrimSpace(in.Resolution)
	if err := ValidateDecision(in.Decision, internalReason, resolution); err != nil {
		return nil, err
	}
	var out *Report
	err := s.Store.InTransaction(ctx, func(txCtx context.Context) error {
		current, err := loadForUpdate(txCtx, s.Store, in.ReportID)
		if err != nil {
			return err
		}
		// 在同一事务内锁定作品并复核当前可见性：防止 handler 检查 public 后、
		// 事务提交前作品被转私，仍处置 private 作品举报。
		var workVisibility string
		if err := s.Store.QueryRow(txCtx, `select visibility from works where id=$1 for update`, current.WorkID).Scan(&workVisibility); err != nil {
			if errors.Is(err, db.ErrNotFound) {
				return ErrReportNotFound()
			}
			return err
		}
		if workVisibility != "public" {
			return ErrReportNotFound()
		}
		newStatus, err := Transition(current.Status, in.Decision)
		if err != nil {
			return err
		}
		var resolutionPtr *string
		if newStatus == StatusResolved || newStatus == StatusDismissed {
			resolutionPtr = &resolution
		}
		if _, err := s.Store.Exec(txCtx, `update reports set status=$2, internal_reason=$3,
				resolution=$4, handled_by=$5, handled_at=$6, updated_at=$6 where id=$1`,
			in.ReportID, newStatus, internalReason, resolutionPtr, in.ActorID, in.Now); err != nil {
			return fmt.Errorf("处置举报失败: %w", err)
		}
		out, err = s.GetByID(txCtx, in.ReportID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// loadForUpdate 在事务内锁定举报行，防止并发处置绕过状态机。
func loadForUpdate(ctx context.Context, q db.Queryer, reportID string) (*Report, error) {
	report, err := db.One[Report](ctx, q, `select * from reports where id=$1 for update`, reportID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, ErrReportNotFound()
		}
		return nil, err
	}
	return report, nil
}

func versionInWork(ctx context.Context, q db.Queryer, workID, versionID string) (*struct {
	ID     string `db:"id"`
	WorkID string `db:"work_id"`
}, error) {
	v, err := db.One[struct {
		ID     string `db:"id"`
		WorkID string `db:"work_id"`
	}](ctx, q, `select id, work_id from work_versions where id=$1 and work_id=$2`, versionID, workID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, ErrVersionNotFound()
		}
		return nil, err
	}
	return v, nil
}
