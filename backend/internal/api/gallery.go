package api

import (
	"context"
	"net/http"
	"sort"
	"strings"

	"yaji/internal/access"
	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/mcp"
	"yaji/internal/policy"
)

// A gallery reference is always a specific public version. It never carries
// visitor identities, private examples or an executable preview URL.
type galleryEntry struct {
	Kind      *string `json:"kind"`
	WorkID    string  `json:"workId"`
	VersionID string  `json:"versionId"`
	Title     string  `json:"title"`
	Author    string  `json:"author"`
	Cover     string  `json:"cover"`
	Reason    string  `json:"reason,omitempty"`
}

func (row *catalogRow) entry(reason string) galleryEntry {
	return galleryEntry{Kind: row.Kind, WorkID: row.WorkID, VersionID: row.ID, Title: row.Title, Author: row.Author, Cover: row.Cover, Reason: reason}
}
func (s *Server) pick(ctx context.Context, author string) (*galleryEntry, error) {
	rows, err := s.catalog(ctx, `and w.owner_id=$1 and w.archived_at is null and v.id=(select version_id from gallery_picks where author_id=$1)`, author)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	pick := rows[0].entry("")
	return &pick, nil
}

// Recommend only from deliberate, current signals. Popularity and visitor traces
// are deliberately not inputs. No persistent interest profile is created.
func (s *Server) gallery(ctx context.Context, actor *auth.Actor, personal bool) (map[string]any, error) {
	if personal && actor == nil {
		return nil, httpx.Err(401, "unauthorized", "请先登录")
	}
	type theme struct {
		Tag   string `json:"tag"`
		Count int    `json:"count"`
	}
	counts := map[string]int{}
	entries := []galleryEntry{}
	if personal {
		rows, err := s.catalog(ctx, `and v.id=w.default_version_id and w.archived_at is null and w.owner_id<>$1
   and not exists(select 1 from bookmarks b where b.user_id=$1 and b.work_id=w.id)
   and not exists(select 1 from likes l where l.user_id=$1 and l.work_id=w.id)
   order by w.featured desc,v.published_at desc,v.id limit 200`, actor.ID())
		if err != nil {
			return nil, err
		}
		interests, err := s.catalog(ctx, `and v.id=w.default_version_id and w.archived_at is null and w.id in (select work_id from likes where user_id=$1 union select work_id from bookmarks where user_id=$1) order by v.published_at desc,v.id limit 100`, actor.ID())
		if err != nil {
			return nil, err
		}
		follows, err := db.All[struct {
			ID string `db:"followee_id"`
		}](ctx, s.Store, `select followee_id from user_follows where follower_id=$1`, actor.ID())
		if err != nil {
			return nil, err
		}
		authors := map[string]bool{}
		for _, f := range follows {
			authors[f.ID] = true
		}
		for _, r := range interests {
			for _, tag := range r.Tags {
				counts[tag]++
			}
		}
		type candidate struct {
			score int
			entry galleryEntry
		}
		var ranked []candidate
		for _, r := range rows {
			score := 0
			reason := ""
			for _, tag := range r.Tags {
				if counts[tag] > 0 {
					score += counts[tag]
					if reason == "" {
						reason = "tag:" + tag
					}
				}
			}
			if authors[r.Owner] {
				score += 3
				reason = "following"
			}
			if score > 0 {
				ranked = append(ranked, candidate{score, r.entry(reason)})
			}
		}
		sort.SliceStable(ranked, func(i, j int) bool { return ranked[i].score > ranked[j].score })
		for _, r := range ranked {
			entries = append(entries, r.entry)
			if len(entries) == 6 {
				break
			}
		}
		return map[string]any{"items": entries}, nil
	}
	rows, err := s.catalog(ctx, `and v.id=w.default_version_id and w.archived_at is null order by w.featured desc,v.published_at desc,v.id limit 200`)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		for _, tag := range r.Tags {
			counts[tag]++
		}
	}
	themes := []theme{}
	for tag, n := range counts {
		if n >= 2 {
			themes = append(themes, theme{tag, n})
		}
	}
	sort.Slice(themes, func(i, j int) bool {
		if themes[i].Count == themes[j].Count {
			return themes[i].Tag < themes[j].Tag
		}
		return themes[i].Count > themes[j].Count
	})
	if len(themes) > 8 {
		themes = themes[:8]
	}
	return map[string]any{"themes": themes}, nil
}
func (s *Server) handleGallery(w http.ResponseWriter, r *http.Request) {
	mode := r.URL.Query().Get("view")
	target := r.URL.Query().Get("versionId")
	var result map[string]any
	var err error
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	switch {
	case mode == "related" && target != "":
		result, err = s.relatedGallery(r.Context(), target)
	case (mode == "" || mode == "personal") && target == "":
		result, err = s.gallery(r.Context(), s.actor(r), mode == "personal")
	default:
		httpx.WriteError(w, r, s.invalid("发现方式与版本参数不匹配"))
		return
	}
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, 200, result)
}
func (s *Server) handleGalleryAction(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireScope(r, auth.ScopeSocial)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if err := httpx.DecodeJSON(r, &in); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if in.Enabled == nil {
		httpx.WriteError(w, r, s.invalid("需要 enabled"))
		return
	}
	ctx := r.Context()
	work, v, err := s.readCreation(ctx, actor, r.PathValue("workId"), r.PathValue("versionId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	enabled := *in.Enabled
	if enabled && (!access.ExposeVersion(work, v) || work.ArchivedAt != nil) {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	action := "thanks"
	if strings.HasSuffix(r.URL.Path, "/pick") {
		action = "pick"
		if actor.ID() != work.OwnerID {
			httpx.WriteError(w, r, s.forbidden("只能选择自己的代表作"))
			return
		}
		if enabled {
			_, err = s.Store.Exec(ctx, `insert into gallery_picks(author_id,version_id) values($1,$2) on conflict(author_id) do update set version_id=excluded.version_id,updated_at=now()`, actor.ID(), v.ID)
		} else {
			_, err = s.Store.Exec(ctx, `delete from gallery_picks where author_id=$1 and version_id=$2`, actor.ID(), v.ID)
		}
	} else {
		if actor.ID() == work.OwnerID {
			httpx.WriteError(w, r, s.invalid("不能感谢自己的作品"))
			return
		}
		if enabled {
			_, err = s.Store.Exec(ctx, `insert into version_thanks(user_id,version_id) values($1,$2) on conflict do nothing`, actor.ID(), v.ID)
		} else {
			_, err = s.Store.Exec(ctx, `delete from version_thanks where user_id=$1 and version_id=$2`, actor.ID(), v.ID)
		}
	}
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	s.audit(r, "gallery."+action, "version", v.ID, "success", "", map[string]any{"enabled": enabled})
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	httpx.WriteJSON(w, 200, map[string]any{"workId": work.ID, "versionId": v.ID, "enabled": enabled})
}
func galleryTools() []mcp.Tool {
	return []mcp.Tool{
		{Name: "yaji_get_gallery", Scope: auth.ScopeRead, ReadOnly: true, Description: "读取主题雅集。指定 versionId 看固定版的相关作品，或 personal=true 按关注、点赞和收藏推荐。", InputSchema: objSchema(map[string]any{"personal": map[string]any{"type": "boolean"}, "versionId": strSchema("公开固定版本，与 personal=true 互斥")})},
		{Name: "yaji_set_gallery_action", Scope: auth.ScopeSocial, Idempotent: true, Description: "按本人明确意愿感谢他人作品（thanks），或选择自己的公开代表作（pick）。enabled=false 撤销。", InputSchema: objSchema(map[string]any{"action": map[string]any{"type": "string", "enum": []string{"thanks", "pick"}}, "workId": strSchema("作品 ID"), "versionId": strSchema("固定版本 ID"), "enabled": map[string]any{"type": "boolean"}, "idempotency_key": idemProp()}, "workId", "versionId", "action", "enabled")},
	}
}
