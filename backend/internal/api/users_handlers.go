package api

import (
	"context"
	"net/http"
	"strings"

	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/model"
	"yaji/internal/policy"
)

// getActiveUser 返回可公开访问的用户；停用账号按不存在处理，避免暴露目录状态。
func (s *Server) getActiveUser(ctx context.Context, id string) (*model.User, error) {
	user, err := db.One[model.User](ctx, s.Store, `select * from users where id=$1`, id)
	if err != nil {
		if err == db.ErrNotFound {
			return nil, s.notFound()
		}
		return nil, httpx.Err(http.StatusInternalServerError, "internal", "读取用户失败")
	}
	if user.Status != "active" {
		return nil, s.notFound()
	}
	return user, nil
}

func (s *Server) handleGetUser(w http.ResponseWriter, r *http.Request) {
	actor := s.actor(r)
	user, err := s.getActiveUser(r.Context(), r.PathValue("userId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var counts struct {
		Followers   int64 `db:"followers"`
		Following   int64 `db:"following"`
		PublicWorks int64 `db:"public_works"`
	}
	if err := s.Store.QueryRow(r.Context(), `select
		(select count(*) from user_follows where followee_id=$1) as followers,
		(select count(*) from user_follows where follower_id=$1) as following,
		-- P1：作者公开作品含仅预发布/暂无可用版本与归档作品；下架作品不计入公开面。
		(select count(*) from works w
		 where w.owner_id=$1 and w.visibility='public' and w.moderation_state <> 'taken_down') as public_works`,
		user.ID).Scan(&counts.Followers, &counts.Following, &counts.PublicWorks); err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取用户社交信息失败"))
		return
	}
	followed := false
	if actor != nil && actor.User.ID != user.ID {
		if err := s.Store.QueryRow(r.Context(), `select exists(select 1 from user_follows where follower_id=$1 and followee_id=$2)`,
			actor.User.ID, user.ID).Scan(&followed); err != nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取关注状态失败"))
			return
		}
	}
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	pick, err := s.pick(r.Context(), user.ID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	art, err := s.presentation(r.Context(), user.ID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, struct {
		Avatar   string `json:"avatar"`
		Revision int64  `json:"artRevision"`
		model.UserProfileView
		Pick *galleryEntry `json:"pick"`
	}{Avatar: art.Avatar, Revision: art.Revision, Pick: pick, UserProfileView: model.UserProfileView{
		UserView: user.View(), Followers: counts.Followers, Following: counts.Following,
		PublicWorks: counts.PublicWorks, FollowedByMe: followed, IsSelf: actor != nil && actor.User.ID == user.ID,
	}})
}

func (s *Server) handleListUserWorks(w http.ResponseWriter, r *http.Request) {
	actor := s.actor(r)
	user, err := s.getActiveUser(r.Context(), r.PathValue("userId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	limit, err := httpx.QueryInt(r, "limit", 24, 1, 50)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	cursor, err := httpx.DecodeCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	offset := 0
	if cursor != nil {
		if f, ok := cursor["o"].(float64); ok && f >= 0 {
			offset = int(f)
		}
	}
	// 与发现流同口径：公开且未下架，默认含归档（降权），state=active/includeArchived=false 可排除。
	where := []string{`w.owner_id=$1`, `w.visibility='public'`, `w.moderation_state <> 'taken_down'`}
	switch strings.TrimSpace(r.URL.Query().Get("state")) {
	case "archived":
		where = append(where, `w.archived_at is not null`)
	case "active":
		where = append(where, `w.archived_at is null`)
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("includeArchived")); raw == "false" {
		where = append(where, `w.archived_at is null`)
	}
	rows, err := db.All[model.Work](r.Context(), s.Store, `select w.* from works w
		where `+strings.Join(where, ` and `)+`
		order by (w.archived_at is not null), w.published_at desc nulls last, w.id desc
		limit $2 offset $3`, user.ID, limit+1, offset)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取用户作品失败"))
		return
	}
	hasNext := len(rows) > limit
	if hasNext {
		rows = rows[:limit]
	}
	cards, err := s.buildCards(r.Context(), actor, rows)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "构造作品卡片失败"))
		return
	}
	resp := map[string]any{"items": cards}
	if hasNext {
		resp["nextCursor"] = httpx.EncodeCursor(httpx.Cursor{"o": offset + limit})
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// handleFollowUser 处理 POST /follow 与 DELETE /follow。重复关注/取关是幂等的。
func (s *Server) handleFollowUser(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireScope(r, auth.ScopeSocial)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	target, err := s.getActiveUser(r.Context(), r.PathValue("userId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if target.ID == actor.User.ID {
		httpx.WriteError(w, r, s.invalid("不能关注自己"))
		return
	}
	followed := false
	switch r.Method {
	case http.MethodPost:
		if _, err := s.Store.Exec(r.Context(), `insert into user_follows(follower_id,followee_id,created_at)
			values($1,$2,now()) on conflict do nothing`, actor.User.ID, target.ID); err != nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "关注失败"))
			return
		}
		followed = true
		s.audit(r, "user.follow", "user", target.ID, "success", "", nil)
	case http.MethodDelete:
		if _, err := s.Store.Exec(r.Context(), `delete from user_follows where follower_id=$1 and followee_id=$2`, actor.User.ID, target.ID); err != nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "取消关注失败"))
			return
		}
		s.audit(r, "user.unfollow", "user", target.ID, "success", "", nil)
	default:
		httpx.WriteError(w, r, httpx.Err(http.StatusMethodNotAllowed, "method_not_allowed", "不支持的请求方法"))
		return
	}
	var followers int64
	if err := s.Store.QueryRow(r.Context(), `select count(*) from user_follows where followee_id=$1`, target.ID).Scan(&followers); err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取关注者数量失败"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"followed": followed, "followers": followers, "operationId": httpx.OperationID(r.Context()),
	})
}

func (s *Server) handleMyFollowing(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireUser(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	rows, err := db.All[model.FollowingUserView](r.Context(), s.Store, `select u.id, u.username, u.display_name, u.role, f.created_at as followed_at
		from user_follows f join users u on u.id = f.followee_id
		where f.follower_id=$1 and u.status='active'
		order by f.created_at desc, u.id desc
		limit 200`, actor.User.ID)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取关注列表失败"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": rows})
}
