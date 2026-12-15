package api

import (
	"context"
	"hash/fnv"
	"sort"
	"time"

	"yaji/internal/auth"
	"yaji/internal/creation"
	"yaji/internal/db"
	"yaji/internal/model"
)

const recommendationLimit = 6

// Likes and bookmarks follow a work. Thanks apply to the exact version. When a
// candidate credits an older version, check its exposure separately from the
// default so a withdrawal can never leave a stale attribution on the shelf.
func (s *Server) personalGallery(ctx context.Context, actor *auth.Actor, cards bool) (map[string]any, error) {
	const active = ` and u.status='active' and w.archived_at is null `
	candidates, err := s.publicRows(ctx, `,w.tags,v.relations`, active+`
        and v.id=w.default_version_id and w.owner_id<>$1
        and not exists(select from likes where user_id=$1 and work_id=w.id)
        and not exists(select from bookmarks where user_id=$1 and work_id=w.id)
        and not exists(select from version_thanks t join work_versions thanked on thanked.id=t.version_id
            where t.user_id=$1 and thanked.work_id=w.id and thanked.status='published')
        order by v.published_at desc,v.id limit 200`, actor.ID())
	if err != nil {
		return nil, err
	}
	var references, owners []string
	for i := range candidates {
		owners = append(owners, candidates[i].Owner)
		for _, link := range candidates[i].Relations {
			if creation.IsCredit(link.Kind) {
				references = append(references, link.VersionID)
			}
		}
	}
	// Resolve public facts in batches. Never load other readers' behavior.
	signals, err := s.publicRows(ctx, `,w.tags`, active+` and w.owner_id<>$1 and (
        v.id in (select version_id from version_thanks where user_id=$1)
        or ((v.id=w.default_version_id or v.id=any($2::text[])) and w.id in (
            select work_id from likes where user_id=$1 union select work_id from bookmarks where user_id=$1)))
        order by v.published_at desc,v.id limit 100`, actor.ID(), references)
	if err != nil {
		return nil, err
	}
	authors, err := db.All[struct {
		ID string `db:"followee_id"`
	}](ctx, s.Store, `select followee_id from user_follows
        where follower_id=$1 and followee_id=any($2::text[])`, actor.ID(), owners)
	if err != nil {
		return nil, err
	}
	following := map[string]bool{}
	for _, author := range authors {
		following[author.ID] = true
	}
	day := time.Now().UTC().Format(time.DateOnly)
	items := rankGallery(candidates, signals, following, actor.ID()+day)
	if !cards || len(items) == 0 {
		return map[string]any{"items": items}, nil
	}
	return s.recommendationCards(ctx, actor, items)
}

// The API and MCP share this compact ranking. Keep a stable order within each
// score, then spread opportunities across authors before allowing seconds.
func rankGallery(candidates, signals []catalogRow, following map[string]bool, seed string) []galleryEntry {
	choices := []galleryEntry{}
	seenWorks := map[string]bool{}
	knownAuthors := map[string]bool{}
	appreciated := map[string]int{}
	sources := map[string]*catalogRow{}
	tags := map[string]int{}
	for i := range signals {
		row := &signals[i]
		sources[row.ID] = row
		knownAuthors[row.Owner] = true
		if seenWorks[row.WorkID] {
			continue
		}
		seenWorks[row.WorkID] = true
		appreciated[row.Owner]++
		for _, tag := range row.Tags {
			tags[tag]++
		}
	}
	type match struct {
		entry  galleryEntry
		author string
		score  int
	}
	var matches []match
	var explore []*catalogRow
	for i := range candidates {
		row := &candidates[i]
		if seenWorks[row.WorkID] {
			continue
		}
		entry := row.entry("")
		score := 0
		for _, tag := range row.Tags {
			if tags[tag] > score {
				score = tags[tag]
				entry.Reason = "tag:" + tag
			}
		}
		score = min(score, 3)
		if appreciated[row.Owner] >= 2 && !following[row.Owner] {
			score = max(score, 3)
			entry.Reason = "creator"
		}
		if following[row.Owner] {
			score += 4
			entry.Reason = "following"
		}
		for _, link := range row.Relations {
			source := sources[link.VersionID]
			if source == nil || source.Owner == row.Owner || !creation.IsCredit(link.Kind) {
				continue
			}
			score += 8
			entry.Reason = "inspired"
			entry.SourceTitle = source.Title
			break
		}
		if score > 0 {
			matches = append(matches, match{entry, row.Owner, score})
			knownAuthors[row.Owner] = true
		} else {
			explore = append(explore, row)
		}
	}
	if len(matches) == 0 {
		return choices
	}
	// Prefer an author outside both the user's signals and the matched works.
	var wildcard *catalogRow
	var best uint64
	for _, row := range explore {
		if knownAuthors[row.Owner] {
			continue
		}
		hash := fnv.New64a()
		_, _ = hash.Write([]byte(seed + row.WorkID))
		if value := hash.Sum64(); wildcard == nil || value > best {
			wildcard = row
			best = value
		}
	}
	sort.SliceStable(matches, func(i, j int) bool { return matches[i].score > matches[j].score })
	counts := map[string]int{}
	for pass := 0; pass < 2; pass++ {
		for _, m := range matches {
			if seenWorks[m.entry.WorkID] || counts[m.author] != pass {
				continue
			}
			choices = append(choices, m.entry)
			seenWorks[m.entry.WorkID] = true
			counts[m.author]++
			if len(choices) == 2 && wildcard != nil {
				choices = append(choices, wildcard.entry("explore"))
			}
			if len(choices) == recommendationLimit {
				return choices
			}
		}
	}
	if len(choices) == 1 && wildcard != nil {
		choices = append(choices, wildcard.entry("explore"))
	}
	return choices
}

// The web rail needs preview and author controls even for works outside the
// loaded public feed. Resolve cards in one batch and keep them out of MCP.
func (s *Server) recommendationCards(ctx context.Context, actor *auth.Actor, items []galleryEntry) (map[string]any, error) {
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = items[i].WorkID
	}
	works, err := db.All[model.Work](ctx, s.Store, `select * from works where id=any($1) and visibility='public' and archived_at is null and moderation_state='clear'`, ids)
	if err != nil {
		return nil, err
	}
	cards, err := s.buildCards(ctx, actor, works)
	if err != nil {
		return nil, err
	}
	type pick struct {
		Work        model.WorkCard `json:"work"`
		Reason      string         `json:"reason"`
		SourceTitle string         `json:"sourceTitle,omitempty"`
	}
	result := make([]pick, 0, len(items))
	for _, item := range items {
		for _, card := range cards {
			if card.ID == item.WorkID && card.DefaultVersionID != nil && *card.DefaultVersionID == item.VersionID {
				result = append(result, pick{card, item.Reason, item.SourceTitle})
				break
			}
		}
	}
	return map[string]any{"items": result}, nil
}
