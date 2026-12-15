package notifications

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/access"
	"yaji/internal/creation"
	"yaji/internal/db"
	"yaji/internal/model"
)

const (
	TypeCreatorFeatured = "creator_featured"
	TypeFirstReuse      = "first_reuse"
	TypeNewReuse        = "new_reuse"
	TypeFollowedRelease = "followed_release"
	TypeRelatedRelease  = "related_release"
)

func IsCommunity(kind string) bool {
	return kind == TypeCreatorFeatured || kind == TypeFirstReuse || kind == TypeNewReuse || kind == TypeFollowedRelease || kind == TypeRelatedRelease
}

// These fields are projected from current public versions, never saved as
// snapshots in a recipient's inbox or accepted from a notification payload.
type PublicWork struct {
	WorkID    string  `json:"workId"`
	VersionID string  `json:"versionId"`
	Cover     string  `json:"cover"`
	Kind      *string `json:"kind"`
	Title     string  `json:"title"`
	Author    string  `json:"author"`
	AuthorID  string  `json:"authorId"`
	Semver    string  `json:"semver"`
}

type CommunityView struct {
	Note   string      `json:"note,omitempty"`
	Result PublicWork  `json:"result"`
	Source *PublicWork `json:"source,omitempty"`
}

type publicVersion struct {
	model.WorkVersion
	Owner     string     `db:"owner_id"`
	Author    string     `db:"display_name"`
	Title     string     `db:"title"`
	Cover     string     `db:"cover"`
	Kind      *string    `db:"kind"`
	Preferred bool       `db:"preferred"`
	Followed  *time.Time `db:"followed"`
	Liked     *time.Time `db:"liked"`
	Saved     *time.Time `db:"saved"`
}

func (v publicVersion) view() PublicWork {
	return PublicWork{WorkID: v.WorkID, VersionID: v.ID, Author: v.Author, AuthorID: v.Owner, Kind: v.Kind, Cover: v.Cover, Title: v.Title, Semver: v.Semver}
}

// Always use public exposure, even when a recipient owns a source. A private
// original or an inaccessible fixed version cannot surface through a credit.
func publicVersions(ctx context.Context, q db.Queryer, viewer, workID string, versions []string) ([]publicVersion, error) {
	rows, err := db.All[publicVersion](ctx, q, `select v.id,v.work_id,v.semver,v.status,v.license_source,v.legal_detection,v.scan_state,v.scan_findings,
        v.relations,w.owner_id,u.display_name,w.title,w.cover,w.kind,
        coalesce(v.id=coalesce(w.default_version_id,w.latest_version_id),false) as preferred,
        f.created_at as followed,l.created_at as liked,b.created_at as saved
        from work_versions v join works w on w.id=v.work_id join users u on u.id=w.owner_id
        left join user_follows f on f.followee_id=w.owner_id and f.follower_id=$1
        left join likes l on l.work_id=w.id and l.user_id=$1
        left join bookmarks b on b.work_id=w.id and b.user_id=$1
        where w.visibility='public' and w.moderation_state='clear' and w.archived_at is null
        and u.status='active' and v.status='published'
        and (v.work_id=$2 or v.id=any($3::text[])) order by preferred desc, v.published_at desc, v.id`, viewer, workID, versions)
	if err != nil {
		return nil, err
	}
	visible := rows[:0]
	for i := range rows {
		row := &rows[i]
		w := model.Work{ID: row.WorkID, OwnerID: row.Owner, Visibility: "public", ModerationState: "clear"}
		if access.ExposeVersion(&w, &row.WorkVersion) {
			visible = append(visible, *row)
		}
	}
	return visible, nil
}

type credit struct {
	SourceID      string `json:"source_id"`
	SourceVersion string `json:"source_version"`
	Owner         string `json:"owner_id"`
	Version       string `json:"result_version"`
}

// Announce is called in the publication transaction. On first exposure all
// published versions are candidates. Later releases can introduce new credits.
// Keep milestones even if nobody follows the work yet or inbox rows expire.
func Announce(ctx context.Context, tx pgx.Tx, workID, versionID string) error {
	var rows []publicVersion
	var err error
	if versionID == "" {
		rows, err = publicVersions(ctx, tx, "", workID, nil)
	} else {
		rows, err = publicVersions(ctx, tx, "", "", []string{versionID})
	}
	if err != nil || len(rows) == 0 {
		return err
	}
	lead := rows[0]
	if lead.WorkID != workID {
		return nil
	}
	targets := []string{}
	for _, row := range rows {
		for _, ref := range row.Relations {
			if creation.IsCredit(ref.Kind) {
				targets = append(targets, ref.VersionID)
			}
		}
	}
	sources := map[string]publicVersion{}
	if len(targets) > 0 {
		refs, err := publicVersions(ctx, tx, "", "", targets)
		if err != nil {
			return err
		}
		for _, ref := range refs {
			if ref.Owner != lead.Owner {
				sources[ref.ID] = ref
			}
		}
	}
	credits := []credit{}
	seen := map[string]bool{}
	for _, row := range rows {
		for _, link := range row.Relations {
			ref, ok := sources[link.VersionID]
			if !ok || !creation.IsCredit(link.Kind) || seen[ref.WorkID] {
				continue
			}
			seen[ref.WorkID] = true
			credits = append(credits, credit{ref.WorkID, ref.ID, ref.Owner, row.ID})
		}
	}
	if versionID != "" && len(credits) == 0 {
		return nil
	}
	raw, err := json.Marshal(credits)
	if err != nil {
		return err
	}
	// Only the transaction that claimed a milestone gets its recipients.
	// Prefer a personal milestone over a derivative, then a follow notice.
	_, err = tx.Exec(ctx, `with edges as (
        select * from jsonb_to_recordset($4::jsonb) as e(source_id text,source_version text,owner_id text,result_version text)
    ), claims as (
        insert into publication_milestones(work_id,milestone)
        select $1,'debut' where $5::boolean
        union all select $1,'credit:'||source_id from edges
        order by 2 on conflict do nothing returning milestone
    ), fresh as (
        select e.* from edges e join claims c on c.milestone='credit:'||e.source_id
    ), firsts as (
        insert into publication_milestones(work_id,milestone)
        select source_id,'first_reuse' from fresh order by source_id
        on conflict do nothing returning work_id
    ), audience as (
        select e.owner_id as recipient,case when x.work_id is null then 'new_reuse' else 'first_reuse' end as kind,
               e.result_version as version_id,e.source_version,case when x.work_id is null then 1 else 0 end as priority
        from fresh e left join firsts x on x.work_id=e.source_id
        union all
        select f.follower_id,'followed_release',$2,null,3 from user_follows f
        where f.followee_id=$3 and exists(select 1 from claims where milestone='debut')
        union all
        select fans.user_id,'related_release',e.result_version,e.source_version,2 from fresh e
        join lateral (select user_id from likes where work_id=e.source_id union select user_id from bookmarks where work_id=e.source_id) fans on true
        where fans.user_id<>e.owner_id
    ), selected as (
        select distinct on (a.recipient) a.* from audience a join users u on u.id=a.recipient
        where a.recipient<>$3 and u.status='active'
        and not exists(select 1 from community_mutes m where m.user_id=a.recipient and m.type=a.kind)
        order by a.recipient,a.priority,a.source_version
    )
    insert into notification_outbox(id,user_id,type,work_id,actor_id,payload,dedupe_key,status,created_at)
    select 'nout_'||replace(gen_random_uuid()::text,'-',''),recipient,kind,$1,$3,
        jsonb_strip_nulls(jsonb_build_object('versionId',version_id,'sourceVersionId',source_version)),
        'publication:'||$1||':'||version_id,'pending',statement_timestamp() from selected
    on conflict (user_id,dedupe_key) do nothing`, workID, lead.ID, lead.Owner, raw, versionID == "")
	return err
}

// ResolveCommunity filters and decorates a batch on both delivery and read.
// Subscribing again must not revive events from a previous subscription.
func ResolveCommunity(ctx context.Context, q db.Queryer, user string, items []View) ([]View, error) {
	var ids, featured []string
	for _, item := range items {
		if !IsCommunity(item.Type) {
			continue
		}
		v, _ := item.Payload["versionId"].(string)
		src, _ := item.Payload["sourceVersionId"].(string)
		ids = append(ids, v, src)
		if item.Type == TypeCreatorFeatured {
			featured = append(featured, v)
		}
	}
	if len(ids) == 0 {
		return items, nil
	}
	rows, err := publicVersions(ctx, q, user, "", ids)
	if err != nil {
		return nil, err
	}
	refs := map[string]publicVersion{}
	for _, row := range rows {
		refs[row.ID] = row
	}
	notes := map[[2]string]string{}
	if len(featured) > 0 {
		rows, err := db.All[struct {
			Version string `db:"version_id"`
			Source  string `db:"source_version_id"`
			Note    string `db:"note"`
		}](ctx, q, `select c.version_id,c.source_version_id,c.note from creator_curations c
            join work_versions v on v.id=c.source_version_id join works w on w.id=v.work_id
            where w.owner_id=c.curator_id and c.version_id=any($1)`, featured)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			notes[[2]string{r.Version, r.Source}] = r.Note
		}
	}
	out := make([]View, 0, len(items))
	for _, item := range items {
		if !IsCommunity(item.Type) {
			out = append(out, item)
			continue
		}
		id, _ := item.Payload["versionId"].(string)
		result, ok := refs[id]
		if !ok || (result.Owner == user) != (item.Type == TypeCreatorFeatured) || item.Work == nil || item.Work.ID != result.WorkID {
			continue
		}
		active := func(since *time.Time) bool { return since != nil && !since.After(item.CreatedAt) }
		detail := CommunityView{Result: result.view()}
		payload := map[string]any{"versionId": id, "actorDisplayName": result.Author}
		if item.Type == TypeFollowedRelease {
			if !active(result.Followed) {
				continue
			}
		} else {
			sourceID, _ := item.Payload["sourceVersionId"].(string)
			source, ok := refs[sourceID]
			if !ok || source.Owner == result.Owner {
				continue
			}
			linked := false
			for _, link := range result.Relations {
				if link.VersionID == sourceID && creation.IsCredit(link.Kind) {
					linked = true
					break
				}
			}
			if !linked {
				continue
			}
			if item.Type == TypeCreatorFeatured {
				note, ok := notes[[2]string{id, sourceID}]
				if !ok {
					continue
				}
				detail.Note = note
				payload["actorDisplayName"] = source.Author
			}
			if (item.Type == TypeFirstReuse || item.Type == TypeNewReuse) && source.Owner != user {
				continue
			}
			if item.Type == TypeRelatedRelease && (source.Owner == user || (!active(source.Liked) && !active(source.Saved))) {
				continue
			}
			ref := source.view()
			detail.Source = &ref
			payload["sourceVersionId"] = sourceID
		}
		item.Community = &detail
		item.Work = &WorkRef{ID: result.WorkID, Title: result.Title}
		item.Payload = payload
		out = append(out, item)
	}
	return out, nil
}

func communitySuppressed(ctx context.Context, q db.Queryer, row *OutboxRow, payload map[string]any) (bool, string, error) {
	if row.WorkID == nil {
		return true, "target_not_found", nil
	}
	var enabled bool
	err := q.QueryRow(ctx, `select exists(select 1 from users u where u.id=$1 and u.status='active'
        and not exists(select 1 from community_mutes where user_id=u.id and type=$2))`, row.UserID, row.Type).Scan(&enabled)
	if err != nil || !enabled {
		return true, "recipient_unavailable", err
	}
	items, err := ResolveCommunity(ctx, q, row.UserID, []View{{Type: row.Type, Work: &WorkRef{ID: *row.WorkID}, Payload: payload, CreatedAt: row.CreatedAt}})
	return len(items) == 0, "community_unavailable", err
}
