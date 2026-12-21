package issues

import (
	"context"
	"errors"
	"time"

	"yaji/internal/db"
)

// AuthorVerification is deliberately narrower than a version evidence record.
// Never project task text, client details or a private task ID into an Issue.
type AuthorVerification struct {
	ID               string    `db:"id" json:"-"`
	IssueID          string    `db:"issue_id" json:"-"`
	VersionID        string    `db:"version_id" json:"versionId"`
	VerificationKind string    `db:"verification_kind" json:"verificationKind"`
	Outcome          string    `db:"outcome" json:"outcome"`
	RecordedAt       time.Time `db:"recorded_at" json:"recordedAt"`
}

// Both the repair gate and the Issue view use the same definition of current
// author evidence. A later result on a different issue or version is unrelated.
const verificationQuery = `select distinct on (e.issue_id) e.id,e.issue_id,e.version_id,e.verification_kind,e.outcome,e.recorded_at
	from version_evidence e
	join issues i on i.id=e.issue_id and i.work_id=e.work_id and i.verification_revision=e.issue_revision
	join works w on w.id=i.work_id and w.owner_id=e.recorded_by
	join work_versions v on v.work_id=w.id and v.id=e.version_id
	where i.deleted_at is null and v.status='published' and v.withdrawn_at is null `

const verificationOrder = ` order by e.issue_id, e.recorded_at desc, e.id desc`

// LatestVerification is also usable before the repair version has been linked.
// Callers must check read access to the Issue before disclosing the result.
func (s *Service) LatestVerification(ctx context.Context, issueID, versionID, ownerID string) (*AuthorVerification, error) {
	v, err := db.One[AuthorVerification](ctx, s.Store, verificationQuery+
		`and e.issue_id=$1 and e.version_id=$2 and e.recorded_by=$3`+verificationOrder, issueID, versionID, ownerID)
	if errors.Is(err, db.ErrNotFound) {
		return nil, nil
	}
	return v, err
}

func (s *Service) hydrateVerifications(ctx context.Context, index map[string]*Issue) error {
	var ids []string
	for _, issue := range index {
		if issue.FixedVersionID != nil && fixedVersionRequiresCompleted(issue) {
			ids = append(ids, issue.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := db.All[AuthorVerification](ctx, s.Store, verificationQuery+
		`and e.issue_id=any($1) and e.version_id=i.fixed_version_id`+verificationOrder, ids)
	if err != nil {
		return err
	}
	for i := range rows {
		issue := index[rows[i].IssueID]
		if *issue.FixedVersionID == rows[i].VersionID {
			issue.AuthorVerification = &rows[i]
		}
	}
	return nil
}

// RecentPublicFixes returns up to five candidates for a release's public
// summary. The caller must enforce current work, version and issue visibility.
func (s *Service) RecentPublicFixes(ctx context.Context, workID, versionID string) ([]Issue, error) {
	rows, err := db.All[Issue](ctx, s.Store, `select id,work_id,number,title,state,state_reason,visibility,fixed_version_id,author_id
   from issues where work_id=$1 and fixed_version_id=$2 and state='closed' and state_reason='completed'
   and visibility='public' and hidden_at is null and deleted_at is null order by closed_at desc nulls last,number desc limit 5`, workID, versionID)
	if err != nil {
		return nil, err
	}
	index := make(map[string]*Issue, len(rows))
	for i := range rows {
		index[rows[i].ID] = &rows[i]
	}
	return rows, s.hydrateVerifications(ctx, index)
}
