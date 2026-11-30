package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/artifacts"
	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/model"
	"yaji/internal/storage"
)

func (s *Server) handleListWorks(w http.ResponseWriter, r *http.Request) {
	actor := s.actor(r)
	q := r.URL.Query()
	view := q.Get("view")
	if view != "" && view != "public" && view != "saved" && view != "following" {
		httpx.WriteError(w, r, s.invalid("view 只能是 public、saved 或 following"))
		return
	}
	if (view == "saved" || view == "following") && actor == nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusUnauthorized, "unauthorized", "查看个人动态需要登录"))
		return
	}
	limit, err := httpx.QueryInt(r, "limit", 24, 1, 50)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	cursor, err := httpx.DecodeCursor(q.Get("cursor"))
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
	kind := strings.TrimSpace(q.Get("kind"))
	if kind != "" && !artifacts.ValidKind(kind) {
		httpx.WriteError(w, r, s.invalid("不支持的 kind"))
		return
	}
	tagList := []string{}
	for _, t := range strings.Split(q.Get("tags"), ",") {
		if t = strings.TrimSpace(t); t != "" {
			tagList = append(tagList, t)
		}
	}
	env := strings.TrimSpace(q.Get("environment"))
	sortMode := q.Get("sort")
	if sortMode == "" {
		sortMode = "latest"
	}
	if sortMode != "latest" && sortMode != "popular" && sortMode != "featured" {
		httpx.WriteError(w, r, s.invalid("sort 只能是 latest、popular 或 featured"))
		return
	}
	args := []any{}
	next := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	sql := `select w.* from works w join users u on u.id = w.owner_id`
	where := []string{}
	if view == "saved" {
		bidx := next(actor.User.ID)
		sql += ` join bookmarks b on b.work_id = w.id and b.user_id = ` + bidx
		where = append(where, `(w.visibility = 'public' or w.owner_id = `+bidx+`)`)
		// 收藏版本必须仍存在；撤回版由 me/bookmarks 显示状态，这里只列作品。
		where = append(where, `exists (select 1 from work_versions bv where bv.id = b.version_id)`)
	} else if view == "following" {
		fidx := next(actor.User.ID)
		sql += ` join work_versions rv on rv.id = w.recommended_version_id and rv.status = 'published'`
		sql += ` join user_follows uf on uf.followee_id = w.owner_id and uf.follower_id = ` + fidx
		where = append(where, `w.visibility = 'public'`)
		where = append(where, `w.archived_at is null`)
	} else {
		sql += ` join work_versions rv on rv.id = w.recommended_version_id and rv.status = 'published'`
		where = append(where, `w.visibility = 'public'`)
		where = append(where, `w.archived_at is null`)
	}
	if query := strings.TrimSpace(q.Get("q")); query != "" {
		idx := next("%" + query + "%")
		where = append(where, `(w.title ilike `+idx+` or w.summary ilike `+idx+` or u.display_name ilike `+idx+`)`)
	}
	if kind != "" {
		idx := next(kind)
		where = append(where, `w.kind = `+idx)
	}
	if len(tagList) > 0 {
		idx := next(tagList)
		where = append(where, `w.tags && `+idx+`::text[]`)
	}
	if env != "" {
		idx := next(env)
		where = append(where, `w.environment = `+idx)
	}
	if len(where) > 0 {
		sql += ` where ` + strings.Join(where, ` and `)
	}
	switch sortMode {
	case "popular":
		sql += ` order by (select count(*) from likes l where l.work_id = w.id) desc, w.published_at desc nulls last, w.id desc`
	case "featured":
		sql += ` order by w.featured desc, w.published_at desc nulls last, w.id desc`
	default:
		sql += ` order by w.published_at desc nulls last, w.id desc`
	}
	sql += fmt.Sprintf(` limit %s offset %s`, next(limit+1), next(offset))
	var rows []model.Work
	rows, err = db.All[model.Work](r.Context(), s.Store, sql, args...)
	if err != nil {
		s.logger.Error("查询作品列表失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "查询作品列表失败"))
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

func (s *Server) handleGetWork(w http.ResponseWriter, r *http.Request) {
	actor := s.actor(r)
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !canReadWork(actor, work) {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	query := r.URL.Query()
	selector := strings.TrimSpace(query.Get("version"))
	var version *model.Version
	if !query.Has("version") {
		version, err = s.visibleVersion(r.Context(), work)
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}
	} else if selector == "" || !(isVersionID(selector) || semverRe.MatchString(selector)) {
		// 显式 version 参数格式错误绝不回退到推荐版。
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "version_not_found", "指定版本不存在"))
		return
	} else if isVersionID(selector) {
		version, err = s.getVersionInWork(r.Context(), work.ID, selector)
		if err != nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "version_not_found", "指定版本不存在"))
			return
		}
	} else {
		version, err = db.One[model.Version](r.Context(), s.Store,
			`select * from work_versions where work_id=$1 and lower(semver)=lower($2)`, work.ID, selector)
		if err != nil {
			if err == db.ErrNotFound {
				httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "version_not_found", "指定版本不存在"))
			} else {
				httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取版本失败"))
			}
			return
		}
		version.Decode()
	}
	if version != nil && !canReadVersion(actor, work, version) {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "version_not_found", "指定版本不可见"))
		return
	}
	cards, err := s.buildCards(r.Context(), actor, []model.Work{*work})
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "构造作品卡片失败"))
		return
	}
	detail := model.WorkDetail{Work: cards[0], Version: nil}
	if version != nil {
		agent, _ := r.Context().Value(agentToolContextKey{}).(bool)
		vv, err := s.buildVersionView(r.Context(), actor, work, version, !agent || work.Kind == "prompt")
		if err != nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "构造版本视图失败"))
			return
		}
		detail.Version = &vv
	}
	httpx.WriteJSON(w, http.StatusOK, detail)
}

type createWorkRequest struct {
	Title     string   `json:"title"`
	Kind      string   `json:"kind"`
	Summary   string   `json:"summary"`
	Tags      []string `json:"tags"`
	AllowFork bool     `json:"allowFork"`
}

func (s *Server) handleCreateWork(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireScope(r, auth.ScopePublish)
	if err != nil {
		s.audit(r, "work.create", "work", "", "denied", "forbidden", nil)
		httpx.WriteError(w, r, err)
		return
	}
	var req createWorkRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		s.audit(r, "work.create", "work", "", "failed", "invalid_request", nil)
		httpx.WriteError(w, r, err)
		return
	}
	req.Title = strings.TrimSpace(req.Title)
	if n := len([]rune(req.Title)); n < 1 || n > 80 {
		httpx.WriteError(w, r, s.invalid("标题必须为 1–80 个字符"))
		return
	}
	if !artifacts.ValidKind(req.Kind) {
		httpx.WriteError(w, r, s.invalid("作品类型必须是 skill、site、doc、prompt、mcp 或 plugin"))
		return
	}
	if len([]rune(req.Summary)) > 1000 {
		httpx.WriteError(w, r, s.invalid("简介不能超过 1000 个字符"))
		return
	}
	if req.AllowFork {
		httpx.WriteError(w, r, s.invalid("新作品默认私有，allowFork 只能在作品公开后设置"))
		return
	}
	tags, err := validateTags(req.Tags)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	cover, environment, network := defaultWorkDesign(req.Kind)
	now := time.Now().UTC()
	work := model.Work{
		ID: ids.New("wk"), OwnerID: actor.User.ID, Title: req.Title, Kind: req.Kind,
		Summary: req.Summary, Visibility: "private", AllowFork: false, Featured: false,
		Tags: tags, Cover: cover, Environment: environment, Network: network,
		Revision: 1, CreatedAt: now, UpdatedAt: now,
	}
	_, err = s.Store.Exec(r.Context(), `insert into works(id,owner_id,title,kind,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,created_at,updated_at)
		values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
		work.ID, work.OwnerID, work.Title, work.Kind, work.Summary, work.Visibility, work.AllowFork, work.Featured,
		work.Tags, work.Cover, work.Environment, work.Network, work.Revision, work.CreatedAt, work.UpdatedAt)
	if err != nil {
		s.audit(r, "work.create", "work", "", "failed", "db_error", nil)
		s.logger.Error("创建作品失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "创建作品失败"))
		return
	}
	cards, err := s.buildCards(r.Context(), actor, []model.Work{work})
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "构造作品卡片失败"))
		return
	}
	s.audit(r, "work.create", "work", work.ID, "success", "", map[string]any{"kind": work.Kind})
	setOperationResult(r, map[string]any{"workId": work.ID, "status": "private"})
	httpx.WriteJSON(w, http.StatusCreated, cards[0])
}

// handlePatchWork 处理作品元数据与首次公开审批。
func (s *Server) handlePatchWork(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireScope(r, auth.ScopePublish)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if work.OwnerID != actor.User.ID {
		s.audit(r, "work.update", "work", work.ID, "denied", "not_owner", nil)
		httpx.WriteError(w, r, s.forbidden("只有作品所有者可以修改"))
		return
	}
	var raw map[string]json.RawMessage
	if err := httpx.DecodeJSON(r, &raw); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	allowed := map[string]bool{"summary": true, "tags": true, "allowFork": true, "recommendedVersionId": true, "visibility": true}
	for k := range raw {
		if !allowed[k] {
			httpx.WriteError(w, r, s.invalid("不支持的字段："+k))
			return
		}
	}
	if visRaw, ok := raw["visibility"]; ok {
		if len(raw) > 1 {
			httpx.WriteError(w, r, s.invalid("visibility 必须单独提交，不能与其他字段同时修改"))
			return
		}
		var vis string
		if err := json.Unmarshal(visRaw, &vis); err != nil {
			httpx.WriteError(w, r, s.invalid("visibility 必须是 public 或 private"))
			return
		}
		switch vis {
		case "public":
			s.requestPublicApproval(w, r, actor, work)
			return
		case "private":
			if work.Visibility == "private" {
				// 即使作品已经是私有，也代表作者撤销公开意图：取消全部 pending 首次公开审批。
				// 同时在事务内撤销该作品所有未撤销票据，避免旧链接在后续公开时被复用。
				updated, err := s.setWorkPrivate(r.Context(), work.ID)
				if err != nil {
					httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "更新可见性失败"))
					return
				}
				cards, _ := s.buildCards(r.Context(), actor, []model.Work{*updated})
				s.audit(r, "work.set_visibility", "work", work.ID, "success", "", map[string]any{"visibility": "private", "alreadyPrivate": true})
				setOperationResult(r, map[string]any{"workId": work.ID, "visibility": "private"})
				httpx.WriteJSON(w, http.StatusOK, cards[0])
				return
			}
			updated, err := s.setWorkPrivate(r.Context(), work.ID)
			if err != nil {
				httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "更新可见性失败"))
				return
			}
			cards, _ := s.buildCards(r.Context(), actor, []model.Work{*updated})
			s.audit(r, "work.set_visibility", "work", work.ID, "success", "", map[string]any{"visibility": "private"})
			setOperationResult(r, map[string]any{"workId": work.ID, "visibility": "private"})
			httpx.WriteJSON(w, http.StatusOK, cards[0])
			return
		default:
			httpx.WriteError(w, r, s.invalid("visibility 只能是 public 或 private"))
			return
		}
	}

	var summary *string
	var tags *[]string
	var allowFork *bool
	recSet := false
	var rec *string
	changed := []string{}
	if v, ok := raw["summary"]; ok {
		var str string
		if err := json.Unmarshal(v, &str); err != nil || len([]rune(str)) > 1000 {
			httpx.WriteError(w, r, s.invalid("简介不能超过 1000 个字符"))
			return
		}
		summary = &str
		changed = append(changed, "summary")
	}
	if v, ok := raw["tags"]; ok {
		var list []string
		if err := json.Unmarshal(v, &list); err != nil {
			httpx.WriteError(w, r, s.invalid("tags 必须是字符串数组"))
			return
		}
		norm, err := validateTags(list)
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		tags = &norm
		changed = append(changed, "tags")
	}
	if v, ok := raw["allowFork"]; ok {
		var b bool
		if err := json.Unmarshal(v, &b); err != nil {
			httpx.WriteError(w, r, s.invalid("allowFork 必须是布尔值"))
			return
		}
		if b && work.Visibility != "public" {
			httpx.WriteError(w, r, s.conflict("work_not_public", "只有公开作品才能允许 Fork"))
			return
		}
		allowFork = &b
		changed = append(changed, "allowFork")
	}
	if v, ok := raw["recommendedVersionId"]; ok {
		recSet = true
		if string(v) == "null" {
			rec = nil
		} else {
			var id string
			if err := json.Unmarshal(v, &id); err != nil || id == "" {
				httpx.WriteError(w, r, s.invalid("recommendedVersionId 必须是版本 ID 或 null"))
				return
			}
			ver, err := s.getVersionInWork(r.Context(), work.ID, id)
			if err != nil || ver.Status != "published" {
				httpx.WriteError(w, r, s.conflict("invalid_recommended_version", "推荐版本必须是本作品已发布的版本"))
				return
			}
			rec = &id
		}
		changed = append(changed, "recommendedVersionId")
	}
	if len(changed) == 0 {
		httpx.WriteError(w, r, s.invalid("没有可更新的字段"))
		return
	}
	updated, err := db.One[model.Work](r.Context(), s.Store, `update works set
			summary = coalesce($2::text, summary),
			tags = coalesce($3::text[], tags),
			allow_fork = coalesce($4::boolean, allow_fork),
			recommended_version_id = case when $5 then $6::text else recommended_version_id end,
			revision = revision + 1,
			updated_at = now()
		where id=$1 returning *`, work.ID, summary, tags, allowFork, recSet, rec)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "更新作品失败"))
		return
	}
	cards, _ := s.buildCards(r.Context(), actor, []model.Work{*updated})
	s.audit(r, "work.update", "work", work.ID, "success", "", map[string]any{"fields": changed})
	setOperationResult(r, map[string]any{"workId": work.ID})
	httpx.WriteJSON(w, http.StatusOK, cards[0])
}

// setWorkPrivate 在同一事务内完成转私：更新作品、撤销该作品全部未撤销票据、
// 取消该作品相关 pending 审批（作者撤销公开意图）。
func (s *Server) setWorkPrivate(ctx context.Context, workID string) (*model.Work, error) {
	var updated *model.Work
	err := s.Store.WithTx(ctx, func(tx pgx.Tx) error {
		row, err := db.One[model.Work](ctx, tx, `update works
			set visibility='private', allow_fork=false,
			    revision = case when visibility='public' then revision+1 else revision end,
			    updated_at=now()
			where id=$1 returning *`, workID)
		if err != nil {
			return err
		}
		updated = row
		if err := revokeWorkTickets(ctx, tx, workID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `update approvals set status='cancelled', decision_reason='cancelled', decided_at=now()
			where status='pending' and (
				(action='work.publish' and target_id=$1)
				or (action='version.withdraw' and payload->>'workId' = $1)
			)`, workID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// requestPublicApproval 创建首次公开审批。已公开时直接 200 且不创建审批；
// 旧 pending 在过期、作品修订变化或用户重提时置 cancelled，绝不保留可复用 pending。
func (s *Server) requestPublicApproval(w http.ResponseWriter, r *http.Request, actor *auth.Actor, work *model.Work) {
	if work.Visibility == "public" {
		// 已是公开状态：无需审批。顺带清掉可能残留的 pending，避免后续被误用。
		_, _ = s.Store.Exec(r.Context(), `update approvals set status='cancelled', decision_reason='cancelled', decided_at=now()
			where action='work.publish' and target_id=$1 and status='pending'`, work.ID)
		cards, err := s.buildCards(r.Context(), actor, []model.Work{*work})
		if err != nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "构造作品卡片失败"))
			return
		}
		httpx.WriteJSON(w, http.StatusOK, cards[0])
		return
	}
	// 旧 pending 不能继续复用：过期或修订不匹配记为 superseded，普通重提记为 cancelled。
	revisionText := fmt.Sprintf("%d", work.Revision)
	if _, err := s.Store.Exec(r.Context(), `update approvals set
			status='cancelled',
			decision_reason = case
				when expires_at < now() then 'superseded'
				when coalesce(payload->>'revision','') <> $2 then 'superseded'
				else 'cancelled' end,
			decided_at=now()
		where action='work.publish' and target_id=$1 and status='pending'`, work.ID, revisionText); err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "更新审批状态失败"))
		return
	}
	now := time.Now().UTC()
	payload, _ := json.Marshal(map[string]any{"visibility": "public", "revision": work.Revision, "title": work.Title})
	approval := model.Approval{
		ID: ids.New("apr"), Action: "work.publish", RequesterID: actor.User.ID,
		TargetType: "work", TargetID: work.ID, Payload: payload, Status: "pending",
		ExpiresAt: now.Add(s.Cfg.ApprovalTTL), CreatedAt: now,
	}
	reason := "作品首次公开"
	approval.Reason = &reason
	_, err := s.Store.Exec(r.Context(), `insert into approvals(id,action,requester_id,target_type,target_id,payload,status,reason,expires_at,created_at)
		values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		approval.ID, approval.Action, approval.RequesterID, approval.TargetType, approval.TargetID, approval.Payload,
		approval.Status, approval.Reason, approval.ExpiresAt, approval.CreatedAt)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "创建审批失败"))
		return
	}
	s.audit(r, "work.request_public", "work", work.ID, "success", "waiting_approval", nil)
	setOperationResult(r, map[string]any{"workId": work.ID, "approvalId": approval.ID, "status": "pending"})
	view, _ := s.approvalView(r.Context(), &approval)
	httpx.WriteJSON(w, http.StatusAccepted, map[string]any{
		"approvalId": approval.ID, "approval": view, "message": "首次公开需要管理员审批",
		"operationId": httpx.OperationID(r.Context()),
	})
}

func (s *Server) handleListVersions(w http.ResponseWriter, r *http.Request) {
	actor := s.actor(r)
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !canReadWork(actor, work) {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	sql := `select * from work_versions where work_id=$1`
	args := []any{work.ID}
	if actor == nil || actor.User.ID != work.OwnerID {
		sql += ` and status='published'`
	}
	sql += ` order by published_at desc nulls last, created_at desc`
	rows, err := db.All[model.Version](r.Context(), s.Store, sql, args...)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取版本列表失败"))
		return
	}
	items := make([]model.VersionSummary, 0, len(rows))
	for i := range rows {
		rows[i].Decode()
		items = append(items, toVersionSummary(&rows[i]))
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

// versionCreateInput 汇总 multipart/uploadId 两种创建路径。
type versionCreateInput struct {
	Semver       string
	Notes        string
	PreviewEntry string
	Filename     string
	ContentType  string
	Package      []byte
	UploadID     string
	Requirements []byte
	Dependencies []byte
	TaskSpec     []byte
}

func (s *Server) handleCreateVersion(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireScope(r, auth.ScopePublish)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if work.OwnerID != actor.User.ID {
		s.audit(r, "version.create", "work", work.ID, "denied", "not_owner", nil)
		httpx.WriteError(w, r, s.forbidden("只有作品所有者可以创建版本"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, httpx.MaxUploadBody)
	if err := r.ParseMultipartForm(httpx.MaxUploadBody); err != nil {
		s.audit(r, "version.create", "work", work.ID, "failed", "multipart_invalid", nil)
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpx.WriteError(w, r, httpx.Err(http.StatusRequestEntityTooLarge, "invalid", "请求体超过 12 MiB 上限"))
		} else {
			httpx.WriteError(w, r, s.invalid("multipart 请求格式不正确"))
		}
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	input := versionCreateInput{
		Semver:       strings.TrimSpace(r.FormValue("semver")),
		Notes:        r.FormValue("notes"),
		PreviewEntry: strings.TrimSpace(r.FormValue("previewEntry")),
		UploadID:     strings.TrimSpace(r.FormValue("uploadId")),
	}
	if input.Semver == "" || !semverRe.MatchString(input.Semver) {
		httpx.WriteError(w, r, s.invalid("semver 格式不正确，例如 v1.2.0"))
		return
	}
	if len([]rune(input.Notes)) > 4000 {
		httpx.WriteError(w, r, s.invalid("版本说明不能超过 4000 个字符"))
		return
	}
	var parseErr error
	input.Requirements, parseErr = parseRequirementsJSON(r.FormValue("requirements"))
	if parseErr != nil {
		httpx.WriteError(w, r, parseErr)
		return
	}
	input.Dependencies, parseErr = parseDependenciesJSON(r.FormValue("dependencies"))
	if parseErr != nil {
		httpx.WriteError(w, r, parseErr)
		return
	}
	input.TaskSpec, parseErr = parseTaskSpecJSON(r.FormValue("taskSpec"))
	if parseErr != nil {
		httpx.WriteError(w, r, parseErr)
		return
	}
	var upload *model.Upload
	if f, hdr, ferr := r.FormFile("artifact"); ferr == nil {
		defer f.Close()
		data, rerr := io.ReadAll(io.LimitReader(f, httpx.MaxUploadBody+1))
		if rerr != nil {
			httpx.WriteError(w, r, s.invalid("读取上传文件失败"))
			return
		}
		if int64(len(data)) > 10<<20 {
			httpx.WriteError(w, r, httpx.Err(http.StatusRequestEntityTooLarge, "invalid", "制品超过 10 MiB 上限"))
			return
		}
		input.Package = data
		input.Filename = normalizeMultipartFilename(hdr.Filename)
		input.ContentType = hdr.Header.Get("Content-Type")
	} else if input.UploadID != "" {
		upload, err = db.One[model.Upload](r.Context(), s.Store, `select * from uploads where id=$1`, input.UploadID)
		if err != nil || upload.OwnerID != actor.User.ID {
			httpx.WriteError(w, r, htpxErr(http.StatusNotFound, "upload_not_found", "上传任务不存在"))
			return
		}
		if upload.AccessTokenID != nil && !s.canUseAgentTransfer(r.Context(), actor, work.OwnerID, upload.AccessTokenID, auth.ScopePublish) {
			httpx.WriteError(w, r, s.notFound())
			return
		}
		if upload.Status != "uploaded" {
			httpx.WriteError(w, r, s.conflict("upload_not_ready", "上传任务未完成或已被使用"))
			return
		}
		if time.Now().UTC().After(upload.ExpiresAt) {
			httpx.WriteError(w, r, s.conflict("upload_expired", "上传任务已过期"))
			return
		}
		data, err := s.Blob.Get(r.Context(), upload.StorageKey)
		if err != nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取上传内容失败"))
			return
		}
		input.Package = data
		input.Filename = upload.Filename
	} else {
		httpx.WriteError(w, r, s.invalid("必须提供 artifact 文件或 uploadId"))
		return
	}
	analysis, aerr := artifacts.Analyze(work.Kind, input.Filename, input.Package, input.PreviewEntry, artifacts.DefaultLimits)
	if aerr != nil {
		var fe *artifacts.FormatError
		details := map[string]any{}
		code := "invalid_artifact"
		msg := "制品校验失败"
		if errors.As(aerr, &fe) {
			code = "invalid_artifact"
			msg = fe.Message
			details["reason"] = fe.Code
			if fe.Path != "" {
				details["path"] = fe.Path
			}
		}
		s.audit(r, "version.create", "work", work.ID, "failed", "invalid_artifact", details)
		httpx.WriteError(w, r, httpx.ErrDetails(http.StatusBadRequest, code, msg, details))
		return
	}
	now := time.Now().UTC()
	versionID := ids.New("ver")
	filesJSON, _ := json.Marshal(analysis.Files)
	manifestJSON, _ := json.Marshal(analysis.Manifest)
	pkgFilename := input.Filename
	pkgContentType := artifacts.PackageContentType(input.Filename, input.ContentType)
	version := model.Version{
		ID: versionID, WorkID: work.ID, Semver: input.Semver, Notes: input.Notes, Status: "ready",
		Digest: analysis.Digest, PackageSHA256: analysis.PackageSHA256, FormatCheck: analysis.FormatCheck,
		SourceType: "upload", SourceLabel: "本地上传", PreviewEntry: analysis.PreviewEntry,
		PackageFilename: &pkgFilename, PackageContentType: &pkgContentType,
		Files: analysis.Files, FilesJSON: filesJSON,
		Requirements: input.Requirements, Dependencies: input.Dependencies, Manifest: manifestJSON, TaskSpec: input.TaskSpec,
		StoragePrefix: "versions/" + versionID, CreatedAt: now,
	}
	// 先写对象，避免数据库出现无对象的 ready 版本；冲突时清理对象。
	if err := s.Blob.Put(r.Context(), storage.PackageKey(versionID), analysis.Package, "application/octet-stream"); err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "保存制品失败"))
		return
	}
	for i, f := range analysis.Files {
		if err := s.Blob.Put(r.Context(), storage.FileKey(versionID, f.Path), analysis.Raw[i].Data, f.ContentType); err != nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "保存文件预览对象失败"))
			return
		}
	}
	err = s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `insert into work_versions(id,work_id,semver,notes,status,digest,package_sha256,format_check,
			source_type,source_label,preview_entry,package_filename,package_content_type,files,requirements,dependencies,yaji_manifest,task_spec,storage_prefix,created_at)
			values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20)`,
			version.ID, version.WorkID, version.Semver, version.Notes, version.Status, version.Digest,
			version.PackageSHA256, version.FormatCheck, version.SourceType, version.SourceLabel, version.PreviewEntry,
			version.PackageFilename, version.PackageContentType,
			filesJSON, nullableJSON(version.Requirements), nullableJSON(version.Dependencies), manifestJSON, nullableJSON(version.TaskSpec),
			version.StoragePrefix, version.CreatedAt)
		if err != nil {
			return err
		}
		if upload != nil {
			tag, err := tx.Exec(r.Context(), `update uploads set status='used', used_at=now() where id=$1 and status='uploaded'`, upload.ID)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return errors.New("upload already used")
			}
		}
		return nil
	})
	if err != nil {
		s.cleanupVersionObjects(r.Context(), version.Files, versionID)
		if db.IsUniqueViolation(err) {
			s.audit(r, "version.create", "work", work.ID, "failed", "version_exists", map[string]any{"semver": input.Semver})
			httpx.WriteError(w, r, s.conflict("version_conflict", "同一作品下该版本号已存在，不能覆盖已发布或已创建版本"))
			return
		}
		s.logger.Error("创建版本失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "创建版本失败"))
		return
	}
	vv, _ := s.buildVersionView(r.Context(), actor, work, &version, false)
	s.audit(r, "version.create", "version", version.ID, "success", "", map[string]any{"workId": work.ID, "semver": version.Semver, "digest": version.Digest})
	setOperationResult(r, map[string]any{"workId": work.ID, "versionId": version.ID, "digest": version.Digest, "status": "ready"})
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"version": vv, "operationId": httpx.OperationID(r.Context())})
}

func (s *Server) cleanupVersionObjects(ctx context.Context, files []model.FileMeta, versionID string) {
	_ = s.Blob.Delete(ctx, storage.PackageKey(versionID))
	for _, f := range files {
		_ = s.Blob.Delete(ctx, storage.FileKey(versionID, f.Path))
	}
}

func (s *Server) handlePublishVersion(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireScope(r, auth.ScopePublish)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if work.OwnerID != actor.User.ID {
		s.audit(r, "version.publish", "version", r.PathValue("versionId"), "denied", "not_owner", nil)
		httpx.WriteError(w, r, s.forbidden("只有作品所有者可以发布版本"))
		return
	}
	version, err := s.getVersionInWork(r.Context(), work.ID, r.PathValue("versionId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if version.Status == "published" {
		vv, _ := s.buildVersionView(r.Context(), actor, work, version, false)
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"version": vv, "operationId": httpx.OperationID(r.Context())})
		return
	}
	if version.Status != "ready" {
		httpx.WriteError(w, r, s.conflict("invalid_state", "只有 ready 版本可以发布"))
		return
	}
	now := time.Now().UTC()
	err = s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `update work_versions set status='published', published_at=$2 where id=$1 and status='ready'`, version.ID, now)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errors.New("version state changed")
		}
		_, err = tx.Exec(r.Context(), `update works set
			recommended_version_id = coalesce(recommended_version_id, $2),
			published_at = $3,
			revision = revision + 1,
			updated_at = $3
			where id=$1`, work.ID, version.ID, now)
		return err
	})
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "发布版本失败"))
		return
	}
	version.Status = "published"
	version.PublishedAt = &now
	vv, _ := s.buildVersionView(r.Context(), actor, work, version, false)
	s.audit(r, "version.publish", "version", version.ID, "success", "", map[string]any{"workId": work.ID, "semver": version.Semver, "digest": version.Digest})
	setOperationResult(r, map[string]any{"workId": work.ID, "versionId": version.ID, "status": "published"})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"version": vv, "operationId": httpx.OperationID(r.Context())})
}

type reasonRequest struct {
	Reason string `json:"reason"`
}

func validateReason(v string, min int) error {
	n := len([]rune(strings.TrimSpace(v)))
	if n < min || n > 400 {
		return httpx.Err(http.StatusBadRequest, "invalid", fmt.Sprintf("理由必须为 %d–400 个字符", min))
	}
	return nil
}

func (s *Server) handleWithdrawVersion(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireScope(r, auth.ScopePublish)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var req reasonRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	req.Reason = strings.TrimSpace(req.Reason)
	if err := validateReason(req.Reason, 2); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if work.OwnerID != actor.User.ID {
		s.audit(r, "version.withdraw", "version", r.PathValue("versionId"), "denied", "not_owner", nil)
		httpx.WriteError(w, r, s.forbidden("只有作品所有者可以撤回版本"))
		return
	}
	version, err := s.getVersionInWork(r.Context(), work.ID, r.PathValue("versionId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if version.Status == "withdrawn" {
		vv, _ := s.buildVersionView(r.Context(), actor, work, version, false)
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"version": vv, "operationId": httpx.OperationID(r.Context())})
		return
	}
	if version.Status != "published" {
		httpx.WriteError(w, r, s.conflict("invalid_state", "只有已发布版本可以撤回"))
		return
	}
	now := time.Now().UTC()
	err = s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `update work_versions set status='withdrawn', withdrawn_at=$2 where id=$1 and status='published'`, version.ID, now)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errors.New("version state changed")
		}
		_, err = tx.Exec(r.Context(), `update works set
			recommended_version_id = case when recommended_version_id=$2 then null else recommended_version_id end,
			revision = revision + 1, updated_at=$3
			where id=$1`, work.ID, version.ID, now)
		return err
	})
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "撤回版本失败"))
		return
	}
	version.Status = "withdrawn"
	version.WithdrawnAt = &now
	vv, _ := s.buildVersionView(r.Context(), actor, work, version, false)
	s.audit(r, "version.withdraw", "version", version.ID, "success", req.Reason, map[string]any{"workId": work.ID, "semver": version.Semver})
	setOperationResult(r, map[string]any{"workId": work.ID, "versionId": version.ID, "status": "withdrawn", "reason": req.Reason})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"version": vv, "operationId": httpx.OperationID(r.Context())})
}

func (s *Server) handleForkVersion(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireScope(r, auth.ScopeSocial)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	version, err := s.getVersionInWork(r.Context(), work.ID, r.PathValue("versionId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if work.Visibility != "public" || !work.AllowFork {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "not_found", "作品不存在"))
		return
	}
	if version.Status != "published" {
		httpx.WriteError(w, r, s.conflict("invalid_state", "只能 Fork 已发布版本"))
		return
	}
	// 源作品与版本在事务中再次确认，防止检查后被撤回/转私。
	newWorkID := ids.New("wk")
	newVersionID := ids.New("ver")
	now := time.Now().UTC()
	label := fmt.Sprintf("Fork 自 %s 的 %s %s", work.OwnerID, work.Title, version.Semver)
	var filesJSON []byte = version.FilesJSON
	var manifest []byte = version.Manifest
	copyFiles := version.Files
	var reqJSON, depJSON, taskJSON []byte = version.Requirements, version.Dependencies, version.TaskSpec
	if err := s.Blob.Copy(r.Context(), storage.PackageKey(version.ID), storage.PackageKey(newVersionID), "application/octet-stream"); err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "复制制品包失败"))
		return
	}
	for i, f := range copyFiles {
		if err := s.Blob.Copy(r.Context(), storage.FileKey(version.ID, f.Path), storage.FileKey(newVersionID, f.Path), f.ContentType); err != nil {
			s.logger.Error("复制预览对象失败", "error", err, "index", i)
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "复制文件对象失败"))
			return
		}
	}
	newWork := model.Work{
		ID: newWorkID, OwnerID: actor.User.ID, Title: work.Title, Kind: work.Kind, Summary: work.Summary,
		Visibility: "private", AllowFork: false, Tags: work.Tags, Cover: work.Cover,
		Environment: work.Environment, Network: work.Network,
		ForkedFromWorkID: &work.ID, ForkedFromVersionID: &version.ID,
		Revision: 1, PublishedAt: &now, CreatedAt: now, UpdatedAt: now,
	}
	newVersion := model.Version{
		ID: newVersionID, WorkID: newWorkID, Semver: version.Semver, Notes: version.Notes, Status: "published",
		Digest: version.Digest, PackageSHA256: version.PackageSHA256, FormatCheck: version.FormatCheck,
		SourceType: "fork", SourceLabel: label, SourcePrivate: version.SourcePrivate,
		PreviewEntry: version.PreviewEntry, PackageFilename: version.PackageFilename, PackageContentType: version.PackageContentType,
		Files: copyFiles, FilesJSON: filesJSON,
		Requirements: reqJSON, Dependencies: depJSON, Manifest: manifest, TaskSpec: taskJSON,
		StoragePrefix: "versions/" + newVersionID, CreatedAt: now, PublishedAt: &now,
	}
	err = s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
		var vis string
		var allow bool
		var status string
		if err := tx.QueryRow(r.Context(), `select w.visibility, w.allow_fork, v.status from works w join work_versions v on v.work_id=w.id where w.id=$1 and v.id=$2 for update`,
			work.ID, version.ID).Scan(&vis, &allow, &status); err != nil {
			return err
		}
		if vis != "public" || !allow || status != "published" {
			return errForkUnavailable
		}
		tagsJSON, _ := json.Marshal(newWork.Tags)
		_, err = tx.Exec(r.Context(), `insert into works(id,owner_id,title,kind,summary,visibility,allow_fork,featured,tags,cover,environment,network,forked_from_work_id,forked_from_version_id,revision,ever_public,published_at,created_at,updated_at)
			values($1,$2,$3,$4,$5,$6,$7,false,$8,$9,$10,$11,$12,$13,1,false,$14,$15,$16)`,
			newWork.ID, newWork.OwnerID, newWork.Title, newWork.Kind, newWork.Summary, newWork.Visibility, newWork.AllowFork,
			pgTextArray(tagsJSON), newWork.Cover, newWork.Environment, newWork.Network,
			newWork.ForkedFromWorkID, newWork.ForkedFromVersionID, newWork.PublishedAt, newWork.CreatedAt, newWork.UpdatedAt)
		_ = tagsJSON
		if err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(), `insert into work_versions(id,work_id,semver,notes,status,digest,package_sha256,format_check,
			source_type,source_label,source_private,preview_entry,package_filename,package_content_type,files,requirements,dependencies,yaji_manifest,task_spec,storage_prefix,created_at,published_at)
			values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22)`,
			newVersion.ID, newVersion.WorkID, newVersion.Semver, newVersion.Notes, newVersion.Status, newVersion.Digest,
			newVersion.PackageSHA256, newVersion.FormatCheck, newVersion.SourceType, newVersion.SourceLabel, newVersion.SourcePrivate,
			newVersion.PreviewEntry, newVersion.PackageFilename, newVersion.PackageContentType,
			newVersion.FilesJSON, nullableJSON(newVersion.Requirements), nullableJSON(newVersion.Dependencies),
			manifest, nullableJSON(newVersion.TaskSpec), newVersion.StoragePrefix, newVersion.CreatedAt, newVersion.PublishedAt)
		if err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(), `update works set recommended_version_id=$2 where id=$1`, newWork.ID, newVersion.ID)
		return err
	})
	if err != nil {
		s.cleanupVersionObjects(r.Context(), copyFiles, newVersionID)
		if errors.Is(err, errForkUnavailable) {
			httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "not_found", "作品不存在"))
			return
		}
		s.logger.Error("创建 Fork 失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "创建 Fork 失败"))
		return
	}
	cards, _ := s.buildCards(r.Context(), actor, []model.Work{newWork})
	s.audit(r, "work.fork", "work", newWork.ID, "success", "", map[string]any{"sourceWorkId": work.ID, "sourceVersionId": version.ID})
	setOperationResult(r, map[string]any{"workId": newWork.ID, "sourceWorkId": work.ID, "sourceVersionId": version.ID})
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"work": cards[0], "operationId": httpx.OperationID(r.Context())})
}

var errForkUnavailable = errors.New("fork unavailable")

// pgTextArray 将 tags JSON 转为 PostgreSQL text[] 参数；空数组合法。
func pgTextArray(tagsJSON []byte) any {
	var tags []string
	_ = json.Unmarshal(tagsJSON, &tags)
	return tags
}

func nullableJSON(b []byte) any {
	if len(b) == 0 || string(b) == "null" {
		return nil
	}
	return b
}

func htpxErr(status int, code, msg string) error {
	return httpx.Err(status, code, msg)
}
