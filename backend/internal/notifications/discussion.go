package notifications

import (
	"context"
	"encoding/json"
	"time"

	"yaji/internal/access"
	"yaji/internal/db"
	"yaji/internal/model"
	"yaji/internal/policy"
)

const (
	TypeTopicReply    = "topic_reply"
	TypeTopicResolved = "topic_resolved"
	TypeIssueFixed    = "issue_fixed"
)

func IsTopic(kind string) bool { return kind == TypeTopicReply || kind == TypeTopicResolved }

// New discussion events store references only. Display names, issue numbers and
// version labels are projected after authorization, never from cached content.
func eventPayload(kind string, in map[string]any) map[string]any {
	var keys []string
	switch kind {
	case TypeTopicReply:
		keys = []string{"topicId", "replyId"}
	case TypeTopicResolved:
		keys = []string{"topicId", "versionId"}
	case TypeIssueFixed:
		keys = []string{"versionId"}
	default:
		return SanitizePayload(in)
	}
	out := map[string]any{}
	for _, k := range keys {
		if v, ok := in[k].(string); ok && v != "" {
			out[k] = v
		}
	}
	return out
}

// Called after inserting the reply in the same transaction. UNION deduplicates
// recipients who also own the work, started the thread or replied several times.
func EnqueueTopicReply(ctx context.Context, q db.Queryer, workID, topicID, replyID, authorID string) error {
	_, err := q.Exec(ctx, `with audience(user_id) as (
        select owner_id from works where id=$1
        union select author_id from work_topics where id=$2 and work_id=$1
        union select author_id from work_topic_replies where topic_id=$2 and deleted_at is null
    )
    insert into notification_outbox(id,user_id,type,work_id,actor_id,payload,dedupe_key,status,created_at)
    select 'nout_'||replace(gen_random_uuid()::text,'-',''),a.user_id,'topic_reply',$1,$4,
           jsonb_build_object('topicId',$2::text,'replyId',$3::text),
           'topic_reply:'||$3,'pending',statement_timestamp()
    from audience a join users u on u.id=a.user_id and u.status='active'
    where a.user_id<>$4 and not exists(select from community_mutes m where m.user_id=a.user_id and m.type='topic_reply')
    order by a.user_id on conflict (user_id,dedupe_key) do nothing`, workID, topicID, replyID, authorID)
	return err
}

// Atomic resolve already sends issue_closed to the reporter and assignees.
// A fix added later needs its own notification. For either path a participant
// receives at most one notice for a given resolution revision.
func EnqueueFix(ctx context.Context, q db.Queryer, issueID, actorID string, late bool) error {
	_, err := q.Exec(ctx, `with fix as (
        select i.* from issues i where i.id=$1 and i.state='closed' and i.state_reason='completed'
            and i.fixed_version_id is not null and i.deleted_at is null
    ), participants(user_id) as (
        select author_id from fix union select user_id from issue_assignees where issue_id=$1
    ), audience as (
        select user_id,'issue_fixed' as kind,null::text as topic_id,null::bigint as link_id from participants where $3::boolean
        union all
        (select distinct on (t.author_id) t.author_id,'topic_resolved',t.id,link.link_id
        from fix i join work_topic_issues link on link.issue_id=i.id and link.work_id=i.work_id
          join work_topics t on t.id=link.topic_id and t.work_id=i.work_id
          join works w on w.id=i.work_id
        where t.hidden_at is null and i.visibility='public' and i.hidden_at is null
          and w.visibility='public' and w.issues_enabled and w.issues_visibility='public' and w.moderation_state='clear'
          and not exists(select from participants p where p.user_id=t.author_id)
          and not exists(select from community_mutes m where m.user_id=t.author_id and m.type='topic_resolved')
        order by t.author_id,t.id)
    )
    insert into notification_outbox(id,user_id,type,work_id,issue_id,actor_id,payload,dedupe_key,status,created_at,resolution_revision,topic_link_id)
    select 'nout_'||replace(gen_random_uuid()::text,'-',''),a.user_id,a.kind,i.work_id,i.id,$2,
        jsonb_strip_nulls(jsonb_build_object('topicId',a.topic_id,'versionId',i.fixed_version_id)),
        'fixed:'||i.id||':r'||i.resolution_revision,'pending',statement_timestamp(),i.resolution_revision,a.link_id
    from audience a join users u on u.id=a.user_id and u.status='active' cross join fix i
    where a.user_id<>$2 order by a.user_id on conflict(user_id,dedupe_key) do nothing`, issueID, actorID, late)
	return err
}

// A single query checks each page (or one pending event). Public topic events
// are evaluated as an anonymous visitor even if the recipient can moderate.
type discussionRef struct {
	Index    int    `json:"idx"`
	Work     string `json:"work_id"`
	Topic    string `json:"topic_id"`
	Reply    string `json:"reply_id"`
	Issue    string `json:"issue_id"`
	Version  string `json:"version_id"`
	Revision *int64 `json:"revision"`
	Link     *int64 `json:"link_id"`
}

type discussionFacts struct {
	Index           int        `db:"idx"`
	OwnerID         string     `db:"owner_id"`
	Visibility      string     `db:"visibility"`
	Moderation      string     `db:"moderation_state"`
	ArchivedAt      *time.Time `db:"archived_at"`
	Enabled         bool       `db:"issues_enabled"`
	Surface         string     `db:"issues_visibility"`
	Author          string     `db:"reply_author"`
	IssueVisibility string     `db:"issue_visibility"`
	Number          int        `db:"number"`
	Semver          string     `db:"semver"`
	Status          string     `db:"status"`
	LicenseSource   string     `db:"license_source"`
	LegalDetection  []byte     `db:"legal_detection"`
	ScanState       string     `db:"scan_state"`
	ScanFindings    []byte     `db:"scan_findings"`
}

func ResolveDiscussion(ctx context.Context, q db.Queryer, user string, items []View) ([]View, error) {
	refs := make([]discussionRef, 0)
	for i, item := range items {
		version, _ := item.Payload["versionId"].(string)
		if !IsTopic(item.Type) && item.Type != TypeIssueFixed && (item.Type != TypeIssueClosed || version == "") {
			continue
		}
		ref := discussionRef{Index: i, Version: version, Revision: item.resolutionRevision, Link: item.topicLinkID}
		if item.Work != nil {
			ref.Work = item.Work.ID
		}
		if item.IssueID != nil {
			ref.Issue = *item.IssueID
		}
		ref.Topic, _ = item.Payload["topicId"].(string)
		ref.Reply, _ = item.Payload["replyId"].(string)
		refs = append(refs, ref)
	}
	if len(refs) == 0 {
		return items, nil
	}
	data, err := json.Marshal(refs)
	if err != nil {
		return nil, err
	}
	rows, err := db.All[discussionFacts](ctx, q, `select a.idx,w.owner_id,w.visibility,w.moderation_state,
        w.archived_at,w.issues_enabled,w.issues_visibility,
        coalesce(author.display_name,'') as reply_author,coalesce(i.visibility,'') as issue_visibility,
        coalesce(i.number,0) as number,coalesce(v.semver,'') as semver,coalesce(v.status,'') as status,
        coalesce(v.license_source,'') as license_source,v.legal_detection,coalesce(v.scan_state,'') as scan_state,v.scan_findings
    from jsonb_to_recordset($1::jsonb) as a(idx int,work_id text,topic_id text,reply_id text,issue_id text,version_id text,revision bigint,link_id bigint)
    join works w on w.id=a.work_id join users owner on owner.id=w.owner_id and owner.status='active'
    left join work_topics t on t.id=a.topic_id and t.work_id=w.id and t.hidden_at is null
    left join work_topic_replies r on r.id=a.reply_id and r.topic_id=t.id and r.deleted_at is null
    left join users author on author.id=r.author_id and author.status='active'
    left join issues i on i.id=a.issue_id and i.work_id=w.id and i.state='closed' and i.state_reason='completed'
        and i.deleted_at is null and i.hidden_at is null and i.resolution_revision=a.revision
    left join work_versions v on v.id=i.fixed_version_id and v.id=a.version_id and v.work_id=w.id and v.withdrawn_at is null
    where (author.id is not null and r.author_id<>$2 and (
            w.owner_id=$2 or t.author_id=$2 or exists(select from work_topic_replies p
                where p.topic_id=t.id and p.author_id=$2 and p.deleted_at is null
                  and (p.reply_order<r.reply_order or (p.reply_order is null and (r.reply_order is not null or p.created_at<=r.created_at))))))
        or (v.id is not null and (a.topic_id='' or (t.author_id=$2 and exists(
            select from work_topic_issues link where link.issue_id=i.id and link.topic_id=t.id
              and link.work_id=w.id and link.link_id=a.link_id))))`, data, user)
	if err != nil {
		return nil, err
	}
	valid := make(map[int]discussionFacts, len(rows))
	for _, row := range rows {
		valid[row.Index] = row
	}
	keep := make([]bool, len(items))
	for _, ref := range refs {
		item := &items[ref.Index]
		if item.Type == TypeIssueClosed {
			delete(item.Payload, "versionId")
		}
		f, ok := valid[ref.Index]
		if !ok {
			continue
		}
		work := &model.Work{
			ID: ref.Work, OwnerID: f.OwnerID, Visibility: f.Visibility, ModerationState: f.Moderation,
			IssuesEnabled: f.Enabled, IssuesVisibility: f.Surface, ArchivedAt: f.ArchivedAt,
		}
		if IsTopic(item.Type) {
			if !policy.EvaluateTopic(access.Anonymous(), access.IssueWork(work), policy.TopicFacts{ID: ref.Topic, WorkID: ref.Work}, policy.ActionReadTopic).Allowed {
				continue
			}
		}
		if item.Type == TypeTopicReply {
			if ref.Reply == "" || f.Author == "" {
				continue
			}
			item.Payload["actorDisplayName"] = f.Author
		} else {
			issue := policy.IssueFacts{ID: ref.Issue, WorkID: ref.Work, Visibility: f.IssueVisibility}
			if item.Type == TypeTopicResolved && !policy.EvaluateIssue(access.Anonymous(), access.IssueWork(work), issue, policy.ActionReadIssue).Allowed {
				continue
			}
			version := &model.WorkVersion{
				ID: ref.Version, WorkID: ref.Work, Status: f.Status, LicenseSource: f.LicenseSource,
				LegalDetection: f.LegalDetection, ScanState: f.ScanState, ScanFindings: f.ScanFindings,
			}
			if !access.ExposeVersion(work, version) {
				continue
			}
			item.Payload["issueNumber"] = f.Number
			item.Payload["versionId"] = ref.Version
			item.Payload["semver"] = f.Semver
		}
		keep[ref.Index] = true
	}
	out := items[:0]
	for i, item := range items {
		if keep[i] || (!IsTopic(item.Type) && item.Type != TypeIssueFixed) {
			out = append(out, item)
		}
	}
	return out, nil
}

func discussionSuppressed(ctx context.Context, q *db.Store, row *OutboxRow, payload map[string]any) (bool, string, error) {
	if row.WorkID == nil {
		return true, "target_not_found", nil
	}
	var enabled bool
	err := q.QueryRow(ctx, `select exists(select from users u where u.id=$1 and u.status='active'
        and not exists(select from community_mutes where user_id=u.id and type=$2))`, row.UserID, row.Type).Scan(&enabled)
	if err != nil || !enabled {
		return true, "recipient_unavailable", err
	}
	if row.Type == TypeIssueFixed {
		if suppress, reason, err := issueDeliverable(ctx, q, row); err != nil || suppress {
			return suppress, reason, err
		}
	}
	items, err := ResolveDiscussion(ctx, q, row.UserID, []View{{
		Type: row.Type, Work: &WorkRef{ID: *row.WorkID}, IssueID: row.IssueID, Payload: eventPayload(row.Type, payload),
		resolutionRevision: row.ResolutionRevision, topicLinkID: row.TopicLinkID,
	}})
	return len(items) == 0, "discussion_unavailable", err
}
