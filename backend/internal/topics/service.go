// Package topics implements short public conversations attached to works.
// Topics are separate from Issues: a post is a sentence, not a maintenance ticket.
package topics

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"yaji/internal/access"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/model"
	"yaji/internal/notifications"
)

const (
	BodyMaxRunes = 4000
	RateWindow   = 24 * time.Hour
	TopicLimit   = 20
	ReplyLimit   = 50
)

type Error struct {
	Code    string
	Status  int
	Message string
}

func (e *Error) Error() string     { return e.Code + ": " + e.Message }
func invalid(message string) error { return &Error{Code: "invalid", Status: 400, Message: message} }
func ErrNotFound() error {
	return &Error{Code: "topic_not_found", Status: 404, Message: "话题不存在"}
}
func ErrRateLimited() error {
	return &Error{Code: "rate_limited", Status: 429, Message: "发言过于频繁，请稍后再试"}
}
func AsError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return nil
}

func validateBody(body string) (string, error) {
	body = strings.TrimSpace(body)
	n := utf8.RuneCountInString(body)
	if n < 1 || n > BodyMaxRunes {
		return "", invalid("正文必须为 1–4000 个字符")
	}
	return body, nil
}

type UserRef struct {
	ID          string `db:"id" json:"id"`
	DisplayName string `db:"display_name" json:"displayName"`
}
type SharedWorkCard struct {
	Kind      *string `json:"kind"`
	WorkID    string  `json:"workId"`
	VersionID string  `json:"versionId"`
	Title     string  `json:"title"`
	Author    string  `json:"author"`
	AuthorID  string  `json:"authorId"`
	Cover     string  `json:"cover"`
	Semver    string  `json:"semver"`
}
type CardInput struct {
	WorkID    string `json:"workId"`
	VersionID string `json:"versionId"`
}
type Topic struct {
	ID           string          `db:"id" json:"id"`
	WorkID       string          `db:"work_id" json:"workId"`
	AuthorID     string          `db:"author_id" json:"-"`
	Body         string          `db:"body" json:"body"`
	HiddenAt     *time.Time      `db:"hidden_at" json:"-"`
	HiddenBy     *string         `db:"hidden_by" json:"-"`
	HiddenReason *string         `db:"hidden_reason" json:"-"`
	CreatedAt    time.Time       `db:"created_at" json:"createdAt"`
	UpdatedAt    time.Time       `db:"updated_at" json:"updatedAt"`
	Author       UserRef         `db:"-" json:"author"`
	ReplyCount   int64           `db:"reply_count" json:"replyCount"`
	IsCreator    bool            `db:"is_creator" json:"isCreator"`
	Hidden       bool            `db:"-" json:"hidden"`
	WorkCard     *SharedWorkCard `db:"-" json:"workCard,omitempty"`
}
type Reply struct {
	ID        string          `db:"id" json:"id"`
	TopicID   string          `db:"topic_id" json:"topicId"`
	AuthorID  string          `db:"author_id" json:"-"`
	Body      string          `db:"body" json:"body"`
	CreatedAt time.Time       `db:"created_at" json:"createdAt"`
	Author    UserRef         `db:"-" json:"author"`
	IsCreator bool            `db:"is_creator" json:"isCreator"`
	WorkCard  *SharedWorkCard `db:"-" json:"workCard,omitempty"`
}
type Detail struct {
	Topic   Topic   `json:"topic"`
	Replies []Reply `json:"replies"`
}
type Page struct {
	Items      []Topic `json:"items"`
	NextCursor string  `json:"nextCursor,omitempty"`
}
type ListFilter struct {
	WorkID        string
	Limit         int
	BeforeUpdated *time.Time
	BeforeID      string
	IncludeHidden bool
}
type Service struct{ Store *db.Store }

func New(store *db.Store) *Service { return &Service{Store: store} }

func (s *Service) List(ctx context.Context, f ListFilter) (*Page, error) {
	if f.Limit <= 0 || f.Limit > 100 {
		f.Limit = 20
	}
	args := []any{f.WorkID}
	where := "t.work_id=$1 and ($2::boolean or t.hidden_at is null)"
	args = append(args, f.IncludeHidden)
	if f.BeforeUpdated != nil {
		args = append(args, *f.BeforeUpdated, f.BeforeID)
		where += fmt.Sprintf(" and (t.updated_at,t.id) < ($%d::timestamptz,$%d::text)", len(args)-1, len(args))
	}
	args = append(args, f.Limit+1)
	q := fmt.Sprintf(`select t.*, u.display_name as author_display_name,
		(t.author_id=w.owner_id) as is_creator,
		(select count(*) from work_topic_replies r where r.topic_id=t.id and r.deleted_at is null) as reply_count,
		`+topicCardProjection+`
		from work_topics t join users u on u.id=t.author_id join works w on w.id=t.work_id
		`+topicCardJoins+`
		where %s order by t.updated_at desc,t.id desc limit $%d`, where, len(args))
	rows, err := db.All[topicRow](ctx, s.Store, q, args...)
	if err != nil {
		return nil, fmt.Errorf("读取话题失败: %w", err)
	}
	hasMore := len(rows) > f.Limit
	if hasMore {
		rows = rows[:f.Limit]
	}
	page := &Page{Items: make([]Topic, 0, len(rows))}
	for i := range rows {
		page.Items = append(page.Items, rows[i].topic())
	}
	if hasMore && len(rows) > 0 {
		last := rows[len(rows)-1]
		page.NextCursor = httpx.EncodeCursor(httpx.Cursor{"u": last.UpdatedAt.UTC().Format(time.RFC3339Nano), "id": last.ID})
	}
	return page, nil
}

type topicRow struct {
	Topic
	AuthorDisplayName string `db:"author_display_name"`
	WorkCardFacts
}

func (r topicRow) topic() Topic {
	r.Topic.Author = UserRef{ID: r.Topic.AuthorID, DisplayName: r.AuthorDisplayName}
	r.Topic.Hidden = r.Topic.HiddenAt != nil
	r.Topic.WorkCard = r.WorkCardFacts.resolve()
	return r.Topic
}

const topicCardProjection = `cw.id as visible_card_work_id,cv.id as visible_card_version_id,cw.title as card_title,
	cw.kind as card_kind,cw.cover as card_cover,cw.owner_id as card_author_id,cu.display_name as card_author,
	cv.semver as card_semver,cw.visibility as card_work_visibility,cw.moderation_state as card_work_moderation_state,
	cw.archived_at as card_work_archived_at,cv.status as card_version_status,cv.license_source as card_license_source,
	cv.legal_detection as card_legal_detection,cv.scan_findings as card_scan_findings,cv.scan_state as card_scan_state,
	coalesce(cu.status='active',false) as card_author_active`

const topicCardJoins = `left join works cw on cw.id=t.card_work_id
	left join work_versions cv on cv.id=t.card_version_id and cv.work_id=t.card_work_id
	left join users cu on cu.id=cw.owner_id`

type WorkCardFacts struct {
	StoredWorkID    *string    `db:"card_work_id"`
	StoredVersionID *string    `db:"card_version_id"`
	WorkID          *string    `db:"visible_card_work_id"`
	VersionID       *string    `db:"visible_card_version_id"`
	Title           *string    `db:"card_title"`
	Kind            *string    `db:"card_kind"`
	Cover           *string    `db:"card_cover"`
	AuthorID        *string    `db:"card_author_id"`
	Author          *string    `db:"card_author"`
	Semver          *string    `db:"card_semver"`
	WorkVisibility  *string    `db:"card_work_visibility"`
	WorkModeration  *string    `db:"card_work_moderation_state"`
	WorkArchivedAt  *time.Time `db:"card_work_archived_at"`
	VersionStatus   *string    `db:"card_version_status"`
	LicenseSource   *string    `db:"card_license_source"`
	LegalDetection  []byte     `db:"card_legal_detection"`
	ScanFindings    []byte     `db:"card_scan_findings"`
	ScanState       *string    `db:"card_scan_state"`
	AuthorActive    bool       `db:"card_author_active"`
}

func (r WorkCardFacts) resolve() *SharedWorkCard {
	if r.WorkID == nil || r.VersionID == nil || r.Title == nil || r.AuthorID == nil || r.Author == nil ||
		r.Semver == nil || r.Cover == nil || r.WorkVisibility == nil || r.WorkModeration == nil ||
		r.VersionStatus == nil || r.LicenseSource == nil || r.ScanState == nil || !r.AuthorActive {
		return nil
	}
	w := &model.Work{Visibility: *r.WorkVisibility, ModerationState: *r.WorkModeration, ArchivedAt: r.WorkArchivedAt}
	v := &model.WorkVersion{Status: *r.VersionStatus, LicenseSource: *r.LicenseSource,
		LegalDetection: r.LegalDetection, ScanFindings: r.ScanFindings, ScanState: *r.ScanState}
	if !access.ExposeVersion(w, v) {
		return nil
	}
	return &SharedWorkCard{Kind: r.Kind, WorkID: *r.WorkID, VersionID: *r.VersionID, Title: *r.Title,
		Author: *r.Author, AuthorID: *r.AuthorID, Cover: *r.Cover, Semver: *r.Semver}
}

type cardFacts struct {
	WorkID         string     `db:"work_id"`
	VersionID      string     `db:"version_id"`
	Visibility     string     `db:"visibility"`
	Moderation     string     `db:"moderation_state"`
	ArchivedAt     *time.Time `db:"archived_at"`
	Status         string     `db:"status"`
	LicenseSource  string     `db:"license_source"`
	LegalDetection []byte     `db:"legal_detection"`
	ScanFindings   []byte     `db:"scan_findings"`
	ScanState      string     `db:"scan_state"`
	OwnerActive    bool       `db:"owner_active"`
}

func validateCard(ctx context.Context, store *db.Store, input *CardInput) (*CardInput, error) {
	if input == nil {
		return nil, nil
	}
	input.WorkID = strings.TrimSpace(input.WorkID)
	input.VersionID = strings.TrimSpace(input.VersionID)
	if input.WorkID == "" || input.VersionID == "" || strings.ContainsRune(input.WorkID+input.VersionID, '\x00') {
		return nil, invalid("作品卡必须指定作品和固定版本")
	}
	facts, err := db.One[cardFacts](ctx, store, `select w.id as work_id,v.id as version_id,w.visibility,w.moderation_state,w.archived_at,
		v.status,v.license_source,v.legal_detection,v.scan_findings,v.scan_state,(u.status='active') as owner_active
		from works w join work_versions v on v.work_id=w.id join users u on u.id=w.owner_id
		where w.id=$1 and v.id=$2`, input.WorkID, input.VersionID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, invalid("请选择当前公开且可见的已发布版本")
		}
		return nil, err
	}
	w := &model.Work{Visibility: facts.Visibility, ModerationState: facts.Moderation, ArchivedAt: facts.ArchivedAt}
	v := &model.WorkVersion{ID: facts.VersionID, WorkID: facts.WorkID, Status: facts.Status, LicenseSource: facts.LicenseSource,
		LegalDetection: facts.LegalDetection, ScanFindings: facts.ScanFindings, ScanState: facts.ScanState}
	if !facts.OwnerActive || !access.ExposeVersion(w, v) {
		return nil, invalid("请选择当前公开且可见的已发布版本")
	}
	return input, nil
}

// ValidateCard rechecks that a previously saved fixed-version card is still
// eligible for a public response. Callers must discard the cached card on error.
func (s *Service) ValidateCard(ctx context.Context, input *CardInput) (*CardInput, error) {
	return validateCard(ctx, s.Store, input)
}

func cardWorkID(card *CardInput) any {
	if card == nil {
		return nil
	}
	return card.WorkID
}

func cardVersionID(card *CardInput) any {
	if card == nil {
		return nil
	}
	return card.VersionID
}

func (s *Service) Get(ctx context.Context, topicID string) (*Detail, error) {
	row, err := db.One[topicRow](ctx, s.Store, `select t.*,u.display_name as author_display_name,
		(t.author_id=w.owner_id) as is_creator,
		(select count(*) from work_topic_replies r where r.topic_id=t.id and r.deleted_at is null) as reply_count,
		`+topicCardProjection+`
		from work_topics t join users u on u.id=t.author_id join works w on w.id=t.work_id
		`+topicCardJoins+` where t.id=$1`, topicID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, ErrNotFound()
		}
		return nil, err
	}
	replies, err := db.All[replyRow](ctx, s.Store, `select r.id,r.topic_id,r.author_id,r.body,r.created_at,u.display_name as author_display_name,
		(r.author_id=w.owner_id) as is_creator,`+topicCardProjection+` from work_topic_replies r join users u on u.id=r.author_id
		join work_topics t on t.id=r.topic_id join works w on w.id=t.work_id
		`+replyCardJoins+`
		where r.topic_id=$1 and r.deleted_at is null order by r.created_at asc,r.id asc`, topicID)
	if err != nil {
		return nil, err
	}
	out := &Detail{Topic: row.topic(), Replies: make([]Reply, 0, len(replies))}
	for i := range replies {
		out.Replies = append(out.Replies, replies[i].reply())
	}
	return out, nil
}

type replyRow struct {
	Reply
	AuthorDisplayName string `db:"author_display_name"`
	WorkCardFacts
}

func (r replyRow) reply() Reply {
	r.Reply.Author = UserRef{ID: r.Reply.AuthorID, DisplayName: r.AuthorDisplayName}
	r.Reply.WorkCard = r.WorkCardFacts.resolve()
	return r.Reply
}

const replyCardJoins = `left join works cw on cw.id=r.card_work_id
	left join work_versions cv on cv.id=r.card_version_id and cv.work_id=r.card_work_id
	left join users cu on cu.id=cw.owner_id`

type CreateInput struct {
	WorkID, AuthorID, Body string
	WorkCard               *CardInput
	Now                    time.Time
}

func (s *Service) Create(ctx context.Context, in CreateInput) (*Topic, error) {
	body, err := validateBody(in.Body)
	if err != nil {
		return nil, err
	}
	var out *Topic
	err = s.Store.InTransaction(ctx, func(tx context.Context) error {
		if err := lockWritableWork(tx, s.Store, in.WorkID); err != nil {
			return err
		}
		card, err := validateCard(tx, s.Store, in.WorkCard)
		if err != nil {
			return err
		}
		var count int
		if err := s.Store.QueryRow(tx, `select count(*) from work_topics where work_id=$1 and author_id=$2 and created_at >= $3`, in.WorkID, in.AuthorID, in.Now.Add(-RateWindow)).Scan(&count); err != nil {
			return err
		}
		if count >= TopicLimit {
			return ErrRateLimited()
		}
		id := ids.New("top")
		if _, err := s.Store.Exec(tx, `insert into work_topics(id,work_id,author_id,body,created_at,updated_at,card_work_id,card_version_id) values($1,$2,$3,$4,$5,$5,$6,$7)`, id, in.WorkID, in.AuthorID, body, in.Now, cardWorkID(card), cardVersionID(card)); err != nil {
			return err
		}
		row, err := db.One[topicRow](tx, s.Store, `select t.*,u.display_name as author_display_name,(t.author_id=w.owner_id) as is_creator,0::bigint as reply_count,`+topicCardProjection+` from work_topics t join users u on u.id=t.author_id join works w on w.id=t.work_id `+topicCardJoins+` where t.id=$1`, id)
		if err != nil {
			return err
		}
		topic := row.topic()
		out = &topic
		return nil
	})
	return out, err
}

type ReplyInput struct {
	TopicID, AuthorID, Body string
	WorkCard                *CardInput
	Now                     time.Time
}

func (s *Service) AddReply(ctx context.Context, in ReplyInput) (*Reply, error) {
	body, err := validateBody(in.Body)
	if err != nil {
		return nil, err
	}
	var out *Reply
	err = s.Store.InTransaction(ctx, func(tx context.Context) error {
		var workID string
		if err := s.Store.QueryRow(tx, `select work_id from work_topics where id=$1 and hidden_at is null`, in.TopicID).Scan(&workID); err != nil {
			return ErrNotFound()
		}
		if err := lockWritableWork(tx, s.Store, workID); err != nil {
			return err
		}
		if err := s.Store.QueryRow(tx, `select work_id from work_topics where id=$1 and hidden_at is null for update`, in.TopicID).Scan(&workID); err != nil {
			return ErrNotFound()
		}
		card, err := validateCard(tx, s.Store, in.WorkCard)
		if err != nil {
			return err
		}
		var count int
		if err := s.Store.QueryRow(tx, `select count(*) from work_topic_replies r join work_topics t on t.id=r.topic_id where t.work_id=$1 and r.author_id=$2 and r.created_at >= $3`, workID, in.AuthorID, in.Now.Add(-RateWindow)).Scan(&count); err != nil {
			return err
		}
		if count >= ReplyLimit {
			return ErrRateLimited()
		}
		id := ids.New("trp")
		if _, err := s.Store.Exec(tx, `insert into work_topic_replies(id,topic_id,author_id,body,created_at,card_work_id,card_version_id) values($1,$2,$3,$4,$5,$6,$7)`, id, in.TopicID, in.AuthorID, body, in.Now, cardWorkID(card), cardVersionID(card)); err != nil {
			return err
		}
		if _, err := s.Store.Exec(tx, `update work_topics set updated_at=$2 where id=$1`, in.TopicID, in.Now); err != nil {
			return err
		}
		row, err := db.One[replyRow](tx, s.Store, `select r.id,r.topic_id,r.author_id,r.body,r.created_at,u.display_name as author_display_name,(r.author_id=w.owner_id) as is_creator,`+topicCardProjection+` from work_topic_replies r join users u on u.id=r.author_id join work_topics t on t.id=r.topic_id join works w on w.id=t.work_id `+replyCardJoins+` where r.id=$1`, id)
		if err != nil {
			return err
		}
		reply := row.reply()
		out = &reply
		return notifications.EnqueueTopicReply(tx, s.Store, workID, in.TopicID, id, in.AuthorID)
	})
	return out, err
}

type ModerateInput struct {
	TopicID, ActorID, Reason string
	Hidden                   bool
	Now                      time.Time
}

func (s *Service) Moderate(ctx context.Context, in ModerateInput) error {
	reason := strings.TrimSpace(in.Reason)
	if n := utf8.RuneCountInString(reason); n < 1 || n > 400 {
		return invalid("治理理由必须为 1–400 个字符")
	}
	var hiddenAt any
	var hiddenBy any
	var hiddenReason any
	if in.Hidden {
		hiddenAt = in.Now
		hiddenBy = in.ActorID
		hiddenReason = reason
	}
	return s.Store.InTransaction(ctx, func(tx context.Context) error {
		var workID string
		if err := s.Store.QueryRow(tx, `select work_id from work_topics where id=$1`, in.TopicID).Scan(&workID); err != nil {
			return ErrNotFound()
		}
		if err := lockModerationWork(tx, s.Store, workID); err != nil {
			return err
		}
		_, err := s.Store.Exec(tx, `update work_topics set hidden_at=$2,hidden_by=$3,hidden_reason=$4,updated_at=$5 where id=$1`, in.TopicID, hiddenAt, hiddenBy, hiddenReason, in.Now)
		return err
	})
}
func (s *Service) DeleteReply(ctx context.Context, topicID, replyID, actorID, reason string, now time.Time) error {
	reason = strings.TrimSpace(reason)
	if n := utf8.RuneCountInString(reason); n < 1 || n > 400 {
		return invalid("治理理由必须为 1–400 个字符")
	}
	return s.Store.InTransaction(ctx, func(tx context.Context) error {
		var workID string
		if err := s.Store.QueryRow(tx, `select t.work_id from work_topic_replies r join work_topics t on t.id=r.topic_id where r.id=$1 and r.topic_id=$2 and r.deleted_at is null`, replyID, topicID).Scan(&workID); err != nil {
			return ErrNotFound()
		}
		if err := lockModerationWork(tx, s.Store, workID); err != nil {
			return err
		}
		tag, err := s.Store.Exec(tx, `update work_topic_replies set deleted_at=$3,deleted_by=$4,deleted_reason=$5 where id=$1 and topic_id=$2 and deleted_at is null`, replyID, topicID, now, actorID, reason)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound()
		}
		return nil
	})
}

type workFacts struct {
	Visibility       string     `db:"visibility"`
	ModerationState  string     `db:"moderation_state"`
	IssuesEnabled    bool       `db:"issues_enabled"`
	IssuesVisibility string     `db:"issues_visibility"`
	ArchivedAt       *time.Time `db:"archived_at"`
}

func lockWritableWork(ctx context.Context, store *db.Store, workID string) error {
	f, err := db.One[workFacts](ctx, store, `select visibility,moderation_state,issues_enabled,issues_visibility,archived_at from works where id=$1 for update`, workID)
	if err != nil {
		return err
	}
	if f.Visibility != "public" || !f.IssuesEnabled || f.IssuesVisibility != "public" {
		return ErrNotFound()
	}
	if f.ModerationState == "taken_down" {
		return &Error{Code: "work_taken_down", Status: 410, Message: "作品已下架"}
	}
	if f.ArchivedAt != nil {
		return &Error{Code: "work_archived", Status: 409, Message: "作品已归档，不能继续交流"}
	}
	return nil
}
func lockModerationWork(ctx context.Context, store *db.Store, workID string) error {
	f, err := db.One[workFacts](ctx, store, `select visibility,moderation_state,issues_enabled,issues_visibility,archived_at from works where id=$1 for update`, workID)
	if err != nil {
		return ErrNotFound()
	}
	if f.Visibility != "public" || f.IssuesVisibility != "public" || !f.IssuesEnabled {
		return ErrNotFound()
	}
	return nil
}
