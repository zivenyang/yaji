package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/artifacts"
	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/model"
	"yaji/internal/packageid"
	"yaji/internal/semver"
	"yaji/internal/storage"
	"yaji/internal/workstate"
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
	// state=active|archived|taken_down；taken_down 仅管理员可见（契约 §10.4）。
	stateFilter := strings.TrimSpace(q.Get("state"))
	if stateFilter != "" && stateFilter != "active" && stateFilter != "archived" && stateFilter != "taken_down" {
		httpx.WriteError(w, r, s.invalid("state 只能是 active、archived 或 taken_down"))
		return
	}
	if stateFilter == "taken_down" && (actor == nil || !actor.IsAdmin()) {
		// 非管理员过滤下架态：不泄露是否存在，返回空列表。
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"items": []model.WorkCard{}})
		return
	}
	// 归档默认仍展示（带徽标、降权）；state=active 或 includeArchived=false 才排除（设计 §3.4）。
	includeArchived := true
	if raw := strings.TrimSpace(q.Get("includeArchived")); raw != "" {
		parsed, perr := strconv.ParseBool(raw)
		if perr != nil {
			httpx.WriteError(w, r, s.invalid("includeArchived 必须是布尔值"))
			return
		}
		includeArchived = parsed
	}
	args := []any{}
	next := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	sql := `select w.* from works w join users u on u.id = w.owner_id`
	where := []string{}
	switch view {
	case "saved":
		bidx := next(actor.User.ID)
		sql += ` join bookmarks b on b.work_id = w.id and b.user_id = ` + bidx
		where = append(where, `(w.visibility = 'public' or w.owner_id = `+bidx+`)`)
		where = append(where, `w.moderation_state <> 'taken_down'`)
	case "following":
		fidx := next(actor.User.ID)
		sql += ` join user_follows uf on uf.followee_id = w.owner_id and uf.follower_id = ` + fidx
		where = append(where, `w.visibility = 'public'`, `w.moderation_state <> 'taken_down'`)
	default:
		where = append(where, `w.visibility = 'public'`, `w.moderation_state <> 'taken_down'`)
	}
	if stateFilter == "taken_down" {
		// 管理员排他过滤：下架作品可能原本公开或私有，这里只按可见性公开的下架作品列出，
		// 从未公开的私有作品仍不进入管理视图（§3.5.4、§10.6）。
		where = []string{`w.visibility = 'public'`, `w.moderation_state = 'taken_down'`}
	}
	if stateFilter == "active" {
		where = append(where, `w.archived_at is null`)
	} else if stateFilter == "archived" {
		where = append(where, `w.archived_at is not null`)
	} else if stateFilter == "" && !includeArchived {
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
	// 归档作品默认仍展示但降权：活跃作品永远排在归档作品之前（§3.4）。
	switch sortMode {
	case "popular":
		sql += ` order by (w.archived_at is not null), (select count(*) from likes l where l.work_id = w.id) desc, w.published_at desc nulls last, w.id desc`
	case "featured":
		sql += ` order by (w.archived_at is not null), w.featured desc, w.published_at desc nulls last, w.id desc`
	default:
		sql += ` order by (w.archived_at is not null), w.published_at desc nulls last, w.id desc`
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
	// 读权限：公开未下架（含归档）200；下架按实例配置 410/404；私有对无权读者 404。
	if !s.requireReadableWork(w, r, actor, work) {
		return
	}
	query := r.URL.Query()
	selector := strings.TrimSpace(query.Get("version"))
	var version *model.WorkVersion
	if !query.Has("version") {
		// 未指定版本时跟随默认版本指针；无正式版返回 null，不自动选预发布（§3.3.5）。
		version, err = s.visibleVersion(r.Context(), work)
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}
	} else if selector == "" || !(isVersionID(selector) || isSemverSelector(selector)) {
		// 显式 version 只接受版本 ID 或 SemVer；@latest/@next 仅用于包解析入口（裁决 c）。
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "version_not_found", "指定版本不存在"))
		return
	} else if isVersionID(selector) {
		version, err = s.getVersionInWork(r.Context(), work.ID, selector)
		if err != nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "version_not_found", "指定版本不存在"))
			return
		}
	} else {
		// 兼容历史数据与客户端：v1.2.0 与 1.2.0 同优先级（§3.3.5），按规范化结果比较。
		normalized := selector
		if n, nerr := semver.Normalize(selector); nerr == nil {
			normalized = n
		}
		version, err = db.One[model.WorkVersion](r.Context(), s.Store,
			`select * from work_versions where work_id=$1 and (lower(semver)=lower($2) or lower(semver)=lower($3))`,
			work.ID, selector, normalized)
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
	// 固定版本链接不回退：撤回/隔离版本对非所有者一律 404 version_not_found。
	if version != nil && !s.requireReadableVersion(w, r, actor, work, version) {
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
		vv, err := s.buildVersionView(r.Context(), actor, work, version, !agent || kindValue(work.Kind) == "prompt")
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
	// kind 可省略：缺省为 pending，首个版本分析后写入（契约 §10.4）。
	if req.Kind != "" && !artifacts.ValidKind(req.Kind) {
		httpx.WriteError(w, r, s.invalid("作品类型必须是 skill、site、doc、prompt、mcp 或 plugin"))
		return
	}
	if len([]rune(req.Summary)) > 1000 {
		httpx.WriteError(w, r, s.invalid("简介不能超过 1000 个字符"))
		return
	}
	tags, err := validateTags(req.Tags)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	cover, environment, network := defaultWorkDesign(req.Kind)
	now := time.Now().UTC()
	workID := ids.New("wk")
	slug, err := s.uniqueWorkSlug(r.Context(), actor.User.ID, req.Title, workID)
	if err != nil {
		s.logger.Error("生成作品 slug 失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "创建作品失败"))
		return
	}
	var kindPtr *string
	kindSource := "legacy"
	if req.Kind != "" {
		k := req.Kind
		kindPtr = &k
		kindSource = "user"
	}
	work := model.Work{
		ID: workID, OwnerID: actor.User.ID, Title: req.Title, Kind: kindPtr,
		Summary: req.Summary, Visibility: "private", AllowFork: req.AllowFork, Featured: false,
		Tags: tags, Cover: cover, Environment: environment, Network: network,
		Revision: 1, EverPublic: false, CreatedAt: now, UpdatedAt: now,
		KindSource: kindSource, KindConfidence: "high", Slug: &slug,
		ModerationState: "clear", IssuesEnabled: true, IssuesVisibility: "internal",
		AllowDownload: true, ShowInstallCount: true,
	}
	_, err = s.Store.Exec(r.Context(), `insert into works(id,owner_id,title,kind,summary,visibility,allow_fork,featured,
			tags,cover,environment,network,revision,ever_public,created_at,updated_at,slug,kind_source,kind_confidence,
			moderation_state,issues_enabled,issues_visibility,allow_download,show_install_count)
		values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24)`,
		work.ID, work.OwnerID, work.Title, work.Kind, work.Summary, work.Visibility, work.AllowFork, work.Featured,
		work.Tags, work.Cover, work.Environment, work.Network, work.Revision, work.EverPublic,
		work.CreatedAt, work.UpdatedAt, work.Slug, work.KindSource, work.KindConfidence,
		work.ModerationState, work.IssuesEnabled, work.IssuesVisibility, work.AllowDownload, work.ShowInstallCount)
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
	s.audit(r, "work.create", "work", work.ID, "success", "", map[string]any{"kind": kindValue(work.Kind), "slug": slug})
	setOperationResult(r, map[string]any{"workId": work.ID, "status": "private"})
	httpx.WriteJSON(w, http.StatusCreated, cards[0])
}

// handlePatchWork 处理作品元数据与可见性；P1 默认放行（auto 模式 200），manual 保留 202 审批。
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
	var raw map[string]json.RawMessage
	if err := httpx.DecodeJSON(r, &raw); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if len(raw) == 0 {
		httpx.WriteError(w, r, s.invalid("没有可更新的字段"))
		return
	}
	// 旧客户端字段同批删除：显式发送已移除字段返回 field_removed（§5.4、§10.11）。
	for _, removed := range []string{"recommendedVersionId", "visibleVersionId"} {
		if _, ok := raw[removed]; ok {
			httpx.WriteError(w, r, httpx.Err(http.StatusBadRequest, "field_removed", "字段 "+removed+" 已移除，默认版本由服务端按 SemVer 自动维护"))
			return
		}
	}
	if visRaw, ok := raw["visibility"]; ok {
		if len(raw) != 1 {
			httpx.WriteError(w, r, s.invalid("visibility 必须单独提交，不能与其他字段同时修改"))
			return
		}
		s.handlePatchVisibility(w, r, actor, work, visRaw)
		return
	}
	// 内容/设置编辑：归档或下架后停止（§3.4、§3.5）。
	if !s.guardWorkWrite(w, r, actor, work, workstate.ActionEditWork) {
		return
	}
	published, err := s.workHasPublishedVersion(r.Context(), work.ID)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取版本状态失败"))
		return
	}
	confirm := false
	if v, ok := raw["confirm"]; ok {
		if err := json.Unmarshal(v, &confirm); err != nil {
			httpx.WriteError(w, r, s.invalid("confirm 必须是布尔值"))
			return
		}
	}
	args := []any{}
	ph := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	sets := []string{}
	changed := []string{}
	if v, ok := raw["summary"]; ok {
		var str string
		if err := json.Unmarshal(v, &str); err != nil || len([]rune(str)) > 1000 {
			httpx.WriteError(w, r, s.invalid("简介不能超过 1000 个字符"))
			return
		}
		sets = append(sets, "summary = "+ph(str))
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
		sets = append(sets, "tags = "+ph(norm))
		changed = append(changed, "tags")
	}
	for field, dest := range map[string]string{
		"allowFork": "allow_fork", "allowDownload": "allow_download", "showInstallCount": "show_install_count",
		"issuesEnabled": "issues_enabled",
	} {
		v, ok := raw[field]
		if !ok {
			continue
		}
		var b bool
		if err := json.Unmarshal(v, &b); err != nil {
			httpx.WriteError(w, r, s.invalid(field+" 必须是布尔值"))
			return
		}
		sets = append(sets, dest+" = "+ph(b))
		changed = append(changed, field)
	}
	if v, ok := raw["issuesVisibility"]; ok {
		var vis string
		if err := json.Unmarshal(v, &vis); err != nil || (vis != "public" && vis != "internal") {
			httpx.WriteError(w, r, s.invalid("issuesVisibility 只能是 public 或 internal"))
			return
		}
		// 契约 §10.4：私有作品的 Issues 只能是 internal；应用层先校验，避免 DB check 500。
		if vis == "public" && work.Visibility != workstate.VisibilityPublic {
			httpx.WriteError(w, r, s.invalid("私有作品的 issuesVisibility 只能是 internal"))
			return
		}
		sets = append(sets, "issues_visibility = "+ph(vis))
		changed = append(changed, "issuesVisibility")
	}
	kindOrSubtypeChanged := false
	if v, ok := raw["kind"]; ok {
		var kind string
		if err := json.Unmarshal(v, &kind); err != nil || !artifacts.ValidKind(kind) {
			httpx.WriteError(w, r, s.invalid("作品类型必须是 skill、site、doc、prompt、mcp 或 plugin"))
			return
		}
		kindOrSubtypeChanged = true
		sets = append(sets, "kind = "+ph(kind), "kind_source = "+ph("user"), "kind_confidence = "+ph("high"))
		changed = append(changed, "kind")
	}
	if v, ok := raw["docSubtype"]; ok {
		var subtype string
		if err := json.Unmarshal(v, &subtype); err != nil || (subtype != "" && subtype != "single" && subtype != "collection") {
			httpx.WriteError(w, r, s.invalid("docSubtype 只能是 single、collection 或 null"))
			return
		}
		kindOrSubtypeChanged = true
		if subtype == "" {
			sets = append(sets, "doc_subtype = NULL")
		} else {
			sets = append(sets, "doc_subtype = "+ph(subtype))
		}
		changed = append(changed, "docSubtype")
	}
	// 发布后改类型/文档子类型需要显式 confirm 并写审计（契约 §10.4）。
	if kindOrSubtypeChanged && published && !confirm {
		httpx.WriteError(w, r, s.conflict("invalid_state", "发布后修改 kind/docSubtype 需要 confirm:true"))
		return
	}
	var newSlug *string
	if v, ok := raw["slug"]; ok {
		var rawSlug string
		if err := json.Unmarshal(v, &rawSlug); err != nil {
			httpx.WriteError(w, r, s.invalid("slug 必须是字符串"))
			return
		}
		if work.SlugLockedAt != nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "slug_locked", "首次发布后不能修改 slug"))
			return
		}
		normalized, nerr := packageid.NormalizeSlug(rawSlug)
		if nerr != nil {
			httpx.WriteError(w, r, s.invalid("slug 只能包含小写字母、数字、点、下划线与连字符，长度不超过 64"))
			return
		}
		available, aerr := s.slugAvailable(r.Context(), work.OwnerID, normalized, work.ID)
		if aerr != nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "检查 slug 失败"))
			return
		}
		if !available {
			httpx.WriteError(w, r, s.slugTaken(r.Context(), work.OwnerID, normalized))
			return
		}
		newSlug = &normalized
		sets = append(sets, "slug = "+ph(normalized))
		changed = append(changed, "slug")
	}
	if v, ok := raw["legalDefaults"]; ok {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(v, &obj); err != nil || len(v) > 16<<10 {
			httpx.WriteError(w, r, s.invalid("legalDefaults 必须是 JSON 对象且不超过 16KiB"))
			return
		}
		sets = append(sets, "legal_defaults = "+ph([]byte(v)))
		changed = append(changed, "legalDefaults")
	}
	if len(sets) == 0 {
		httpx.WriteError(w, r, s.invalid("没有可更新的字段"))
		return
	}
	updateSQL := `update works set ` + strings.Join(sets, ", ") +
		`, revision = revision + 1, updated_at = now() where id = ` + ph(work.ID) + ` returning *`
	var updated *model.Work
	if newSlug != nil && work.Slug != nil && *work.Slug != *newSlug {
		err = s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
			if _, aerr := tx.Exec(r.Context(), `insert into work_slug_aliases(owner_id,old_slug,work_id,created_at,expires_at)
				values($1,$2,$3,now(),now()+interval '180 days') on conflict do nothing`, work.OwnerID, *work.Slug, work.ID); aerr != nil {
				return aerr
			}
			row, uerr := db.One[model.Work](r.Context(), tx, updateSQL, args...)
			updated = row
			return uerr
		})
	} else {
		updated, err = db.One[model.Work](r.Context(), s.Store, updateSQL, args...)
	}
	if err != nil {
		if db.IsUniqueViolation(err) {
			httpx.WriteError(w, r, s.conflict("slug_taken", "该 slug 已被占用"))
			return
		}
		s.logger.Error("更新作品失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "更新作品失败"))
		return
	}
	cards, _ := s.buildCards(r.Context(), actor, []model.Work{*updated})
	s.audit(r, "work.update", "work", work.ID, "success", "", map[string]any{"fields": changed})
	setOperationResult(r, map[string]any{"workId": work.ID})
	httpx.WriteJSON(w, http.StatusOK, cards[0])
}

// handlePatchVisibility 处理可见性切换：默认放行（auto 模式 200），manual 模式首次公开 202。
func (s *Server) handlePatchVisibility(w http.ResponseWriter, r *http.Request, actor *auth.Actor, work *model.Work, visRaw json.RawMessage) {
	var vis string
	if err := json.Unmarshal(visRaw, &vis); err != nil {
		httpx.WriteError(w, r, s.invalid("visibility 必须是 public 或 private"))
		return
	}
	switch vis {
	case "public":
		if work.Visibility == "public" {
			// 幂等：已公开直接返回当前卡片，不产生审批。
			s.writeWorkCard(w, r, actor, work)
			return
		}
		if !s.guardWorkWrite(w, r, actor, work, workstate.ActionChangeVisibility) {
			return
		}
		if work.Kind == nil {
			httpx.WriteError(w, r, s.conflict("kind_pending", "作品类型尚未解析，不能公开"))
			return
		}
		versions, err := s.loadWorkVersions(r.Context(), work.ID)
		if err != nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取版本失败"))
			return
		}
		refs := make([]workstate.VersionRef, 0, len(versions))
		for i := range versions {
			refs = append(refs, versionProjection(&versions[i]))
		}
		if err := workstate.PublicVisibilityError(refs); err != nil {
			s.writeWorkstateError(w, r, err)
			return
		}
		if legalConfirmationRequired(versions) {
			httpx.WriteError(w, r, s.conflict("legal_confirmation_required", "公开前需要确认版权协议冲突或低置信度检测结果"))
			return
		}
		if s.Cfg.PublishReview == "manual" {
			s.requestPublicApproval(w, r, actor, work)
			return
		}
		updated, err := db.One[model.Work](r.Context(), s.Store, `update works
			set visibility='public', allow_fork = allow_fork, ever_public=true, revision=revision+1, updated_at=now()
			where id=$1 returning *`, work.ID)
		if err != nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "更新可见性失败"))
			return
		}
		s.audit(r, "work.set_visibility", "work", work.ID, "success", "", map[string]any{"visibility": "public"})
		setOperationResult(r, map[string]any{"workId": work.ID, "visibility": "public"})
		s.writeWorkCard(w, r, actor, updated)
	case "private":
		if !s.guardWorkWrite(w, r, actor, work, workstate.ActionChangeVisibility) {
			return
		}
		alreadyPrivate := work.Visibility == "private"
		updated, err := s.setWorkPrivate(r.Context(), work.ID)
		if err != nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "更新可见性失败"))
			return
		}
		s.audit(r, "work.set_visibility", "work", work.ID, "success", "", map[string]any{"visibility": "private", "alreadyPrivate": alreadyPrivate})
		setOperationResult(r, map[string]any{"workId": work.ID, "visibility": "private"})
		s.writeWorkCard(w, r, actor, updated)
	default:
		httpx.WriteError(w, r, s.invalid("visibility 只能是 public 或 private"))
	}
}

// writeWorkCard 输出单作品卡片。
func (s *Server) writeWorkCard(w http.ResponseWriter, r *http.Request, actor *auth.Actor, work *model.Work) {
	if work == nil {
		httpx.WriteError(w, r, s.notFound())
		return
	}
	cards, err := s.buildCards(r.Context(), actor, []model.Work{*work})
	if err != nil || len(cards) == 0 {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "构造作品卡片失败"))
		return
	}
	cards[0].OperationID = httpx.OperationID(r.Context())
	httpx.WriteJSON(w, http.StatusOK, cards[0])
}

// setWorkPrivate 在同一事务内完成转私：更新作品、撤销该作品全部未撤销票据、
// 取消该作品相关 pending 审批（作者撤销公开意图），并把 Issues 可见性收敛为 internal。
func (s *Server) setWorkPrivate(ctx context.Context, workID string) (*model.Work, error) {
	var updated *model.Work
	err := s.Store.WithTx(ctx, func(tx pgx.Tx) error {
		row, err := db.One[model.Work](ctx, tx, `update works
			set visibility='private', allow_fork=false,
			    issues_visibility='internal',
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
			)`, workID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// requestPublicApproval 创建首次公开审批（仅 manual 模式）。已公开时直接 200 且不创建审批；
// 旧 pending 在过期、作品修订变化或用户重提时置 cancelled，绝不保留可复用 pending。
func (s *Server) requestPublicApproval(w http.ResponseWriter, r *http.Request, actor *auth.Actor, work *model.Work) {
	if work.Visibility == "public" {
		// 已是公开状态：无需审批。顺带清掉可能残留的 pending，避免后续被误用。
		_, _ = s.Store.Exec(r.Context(), `update approvals set status='cancelled', decision_reason='cancelled', decided_at=now()
			where action='work.publish' and target_id=$1 and status='pending'`, work.ID)
		s.writeWorkCard(w, r, actor, work)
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

// legalConfirmationRequired 判断公开前是否必须由作者确认协议（§3.3.2、lead 裁决 5）。
// 只依据结构化检测字段：默认/最新版本存在协议冲突或低置信度，且作者未手动确认。
func legalConfirmationRequired(versions []model.WorkVersion) bool {
	refs := make([]workstate.VersionRef, 0, len(versions))
	for i := range versions {
		refs = append(refs, versionProjection(&versions[i]))
	}
	sel := workstate.SelectVersions(refs)
	targetID := ""
	switch {
	case sel.Default != nil:
		targetID = sel.Default.ID
	case sel.Latest != nil:
		targetID = sel.Latest.ID
	default:
		return false
	}
	for i := range versions {
		v := &versions[i]
		if v.ID != targetID || v.LicenseSource == "user" {
			continue
		}
		if len(v.LegalDetection) == 0 {
			return false
		}
		var det struct {
			License struct {
				Conflict   bool   `json:"conflict"`
				Confidence string `json:"confidence"`
			} `json:"license"`
		}
		if err := json.Unmarshal(v.LegalDetection, &det); err != nil {
			return false
		}
		return det.License.Conflict || det.License.Confidence == "low"
	}
	return false
}

// workHasPublishedVersion 判断作品是否至少有一个已发布版本（公开完整性检查）。
func (s *Server) workHasPublishedVersion(ctx context.Context, workID string) (bool, error) {
	var exists bool
	err := s.Store.QueryRow(ctx, `select exists(select 1 from work_versions where work_id=$1 and status='published')`, workID).Scan(&exists)
	return exists, err
}

// loadWorkVersions 读取作品全部版本（含撤回/隔离），供指针重算与完整性检查复用。
func (s *Server) loadWorkVersions(ctx context.Context, workID string) ([]model.WorkVersion, error) {
	return db.All[model.WorkVersion](ctx, s.Store,
		`select id,work_id,semver,notes,status,prerelease,published_at,withdrawn_at,created_at from work_versions where work_id=$1`, workID)
}

// uniqueWorkSlug 为作品生成同 owner 内唯一的规范 slug（中文标题走离线拼音转写）。
func (s *Server) uniqueWorkSlug(ctx context.Context, ownerID, title, workID string) (string, error) {
	base, err := packageid.SlugFromTitle(title)
	if err != nil {
		base = packageid.FallbackSlug(workID)
	}
	base, nerr := packageid.NormalizeSlug(base)
	if nerr != nil {
		base = packageid.FallbackSlug(workID)
	}
	taken, err := s.takenSlugs(ctx, ownerID)
	if err != nil {
		return "", err
	}
	if !taken[base] {
		return base, nil
	}
	for i := 2; i <= 99; i++ {
		candidate := withSlugSuffix(base, fmt.Sprintf("-%d", i))
		if packageid.ValidateSlug(candidate) == nil && !taken[candidate] {
			return candidate, nil
		}
	}
	candidate := withSlugSuffix(base, "-"+packageid.ShortHash(workID))
	return candidate, nil
}

// takenSlugs 读取同 owner 已占用的规范 slug（作品 + 改名别名），key 为小写。
func (s *Server) takenSlugs(ctx context.Context, ownerID string) (map[string]bool, error) {
	taken := map[string]bool{}
	rows, err := db.All[struct {
		Slug *string `db:"slug"`
	}](ctx, s.Store, `select slug from works where owner_id=$1 and slug is not null`, ownerID)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row.Slug != nil {
			taken[strings.ToLower(*row.Slug)] = true
		}
	}
	aliases, err := db.All[struct {
		OldSlug string `db:"old_slug"`
	}](ctx, s.Store, `select old_slug from work_slug_aliases where owner_id=$1 and expires_at > now()`, ownerID)
	if err != nil {
		return nil, err
	}
	for _, row := range aliases {
		taken[strings.ToLower(row.OldSlug)] = true
	}
	return taken, nil
}

// slugAvailable 判断规范 slug 是否可分配给该 owner 的作品（排除自身）。
func (s *Server) slugAvailable(ctx context.Context, ownerID, slug, workID string) (bool, error) {
	taken, err := s.takenSlugs(ctx, ownerID)
	if err != nil {
		return false, err
	}
	if !taken[slug] {
		return true, nil
	}
	// 自身当前 slug 不算冲突。
	if work, err := s.getWork(ctx, workID); err == nil && work.Slug != nil && strings.ToLower(*work.Slug) == slug {
		return true, nil
	}
	return false, nil
}

// slugTaken 构造 slug_taken(409)，details.suggestions 给出同 owner 可用候选。
func (s *Server) slugTaken(ctx context.Context, ownerID, slug string) error {
	suggestions := []string{}
	for i := 2; i <= 20 && len(suggestions) < 3; i++ {
		candidate := withSlugSuffix(slug, fmt.Sprintf("-%d", i))
		available, err := s.slugAvailable(ctx, ownerID, candidate, "")
		if err == nil && available && packageid.ValidateSlug(candidate) == nil {
			suggestions = append(suggestions, candidate)
		}
	}
	return httpx.ErrDetails(http.StatusConflict, "slug_taken", "该 slug 已被占用",
		map[string]any{"suggestions": suggestions})
}

// withSlugSuffix 在不超过 64 字符的前提下给 slug 追加后缀。
func withSlugSuffix(base, suffix string) string {
	if len(base)+len(suffix) <= 64 {
		return base + suffix
	}
	cut := 64 - len(suffix)
	if cut < 1 {
		return suffix
	}
	return strings.TrimRight(base[:cut], "-._") + suffix
}

func (s *Server) handleListVersions(w http.ResponseWriter, r *http.Request) {
	actor := s.actor(r)
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.requireReadableWork(w, r, actor, work) {
		return
	}
	rows, err := db.All[model.WorkVersion](r.Context(), s.Store, `select * from work_versions where work_id=$1`, work.ID)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取版本列表失败"))
		return
	}
	// SemVer 倒序（同优先级 published_at/id 兜底），而不是上传/发布时间（§3.3.5）。
	sortVersionsSemverDesc(rows)
	// 以服务端实时选择结果标记 isDefault/isLatest（与指针重算同源，避免读侧漂移）。
	sel := workstate.SelectVersions(versionRefs(rows))
	// 非所有者只看已发布版本；所有者可看全部状态（Studio 需要）。
	visible := make([]model.WorkVersion, 0, len(rows))
	for i := range rows {
		isOwner := actor != nil && actor.User.ID == work.OwnerID
		if !isOwner && rows[i].Status != workstate.VersionPublished {
			continue
		}
		if canReadVersion(actor, work, &rows[i]) {
			visible = append(visible, rows[i])
		}
	}
	virtual := *work
	virtual.DefaultVersionID = nil
	virtual.LatestVersionID = nil
	if sel.Default != nil {
		id := sel.Default.ID
		virtual.DefaultVersionID = &id
	}
	if sel.Latest != nil {
		id := sel.Latest.ID
		virtual.LatestVersionID = &id
	}
	items := make([]model.VersionSummary, 0, len(visible))
	for i := range visible {
		items = append(items, toVersionSummary(&virtual, &visible[i]))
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
	// 创建版本是作品级写操作：归档/下架后停止，非所有者 forbidden（§3.4、§3.5）。
	if !s.guardWorkWrite(w, r, actor, work, workstate.ActionCreateVersion) {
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
	// 发布时规范化 SemVer（去前导 v），避免 v1.2.0 与 1.2.0 并存（§3.3.5）。
	normalizedSemver, semverErr := semver.Normalize(input.Semver)
	if semverErr != nil {
		httpx.WriteError(w, r, s.invalid("semver 格式不正确，例如 v1.2.0"))
		return
	}
	input.Semver = normalizedSemver
	prerelease, preErr := parsePrereleaseFlag(r.FormValue("prerelease"), normalizedSemver)
	if preErr != nil {
		httpx.WriteError(w, r, s.invalid("prerelease 必须是布尔值"))
		return
	}
	licenseJSON, licenseSource, licErr := s.versionLegalInput(r, work, "license")
	if licErr != nil {
		httpx.WriteError(w, r, licErr)
		return
	}
	copyrightJSON, copyErr := parseLegalObjectForm(r.FormValue("copyright"), "copyright", 16<<10)
	if copyErr != nil {
		httpx.WriteError(w, r, copyErr)
		return
	}
	if copyrightJSON == nil {
		// copyright 列 not null；未声明时存空对象，展示层显示「未声明」。
		copyrightJSON = json.RawMessage("{}")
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
	analysis, aerr := artifacts.Analyze(kindValue(work.Kind), input.Filename, input.Package, input.PreviewEntry, artifacts.DefaultLimits)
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
	// TODO(p1): 版本创建必须同批生成确定性 tarball + manifest 并写 blobs
	// （dist_sha256/dist_size/manifest_sha256，P1-06/P1-19）；当前仍写旧 raw package 对象，
	// 待 P1-02 存储迁移后删除，不再作为对外下载来源。
	version := model.WorkVersion{
		ID: versionID, WorkID: work.ID, Semver: input.Semver, Notes: input.Notes, Status: "ready",
		Prerelease: prerelease, License: licenseJSON, LicenseSource: licenseSource, Copyright: copyrightJSON,
		LegalDetection: json.RawMessage("{}"),
		Digest:         analysis.Digest, FormatCheck: analysis.FormatCheck,
		SourceType: "upload", SourceLabel: "本地上传", PreviewEntry: analysis.PreviewEntry,
		Files: analysis.Files, FilesJSON: filesJSON,
		Requirements: input.Requirements, Dependencies: input.Dependencies, Manifest: manifestJSON, TaskSpec: input.TaskSpec,
		CreatedAt: now,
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
		_, err := tx.Exec(r.Context(), `insert into work_versions(id,work_id,semver,notes,status,digest,format_check,
			prerelease,license,license_source,copyright,legal_detection,
			source_type,source_label,preview_entry,files,requirements,dependencies,yaji_manifest,task_spec,created_at)
			values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21)`,
			version.ID, version.WorkID, version.Semver, version.Notes, version.Status, version.Digest,
			version.FormatCheck, version.Prerelease, version.License, version.LicenseSource,
			version.Copyright, version.LegalDetection,
			version.SourceType, version.SourceLabel, version.PreviewEntry,
			filesJSON, nullableJSON(version.Requirements), nullableJSON(version.Dependencies), manifestJSON, nullableJSON(version.TaskSpec),
			version.CreatedAt)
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
	version, err := s.getVersionInWork(r.Context(), work.ID, r.PathValue("versionId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	// 发布：仅所有者、ready→published；归档 409 work_archived、下架 410 work_taken_down。
	if !s.guardVersionWrite(w, r, actor, work, version, workstate.ActionPublishVersion) {
		return
	}
	// 幂等重放：已发布版本直接返回当前结果，不重复写 success 审计。
	if version.Status == workstate.VersionPublished {
		vv, _ := s.buildVersionView(r.Context(), actor, work, version, false)
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"version": vv, "defaultVersionId": work.DefaultVersionID, "latestVersionId": work.LatestVersionID,
			"operationId": httpx.OperationID(r.Context()),
		})
		return
	}
	now := time.Now().UTC()
	var defaultID, latestID *string
	err = s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
		tag, uerr := tx.Exec(r.Context(), `update work_versions
			set status='published', published_at=coalesce(published_at,$2), withdrawn_at=null
			where id=$1 and status in ('ready','published')`, version.ID, now)
		if uerr != nil {
			return uerr
		}
		if tag.RowsAffected() != 1 {
			return errors.New("version state changed")
		}
		// 首次发布后锁定 slug；发布同时刷新作品发布时间与修订号。
		if _, uerr = tx.Exec(r.Context(), `update works set
			published_at = coalesce(published_at, $2),
			slug_locked_at = coalesce(slug_locked_at, $2),
			revision = revision + 1,
			updated_at = $2
			where id=$1`, work.ID, now); uerr != nil {
			return uerr
		}
		// 指针重算与版本状态更新同一事务，且按 SemVer 全量重算（§3.3.5、lead 裁决 d）。
		defaultID, latestID, uerr = recomputeVersionPointers(r.Context(), tx, work.ID)
		return uerr
	})
	if err != nil {
		s.logger.Error("发布版本失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "发布版本失败"))
		return
	}
	version.Status = workstate.VersionPublished
	if version.PublishedAt == nil {
		version.PublishedAt = &now
	}
	version.WithdrawnAt = nil
	vv, _ := s.buildVersionView(r.Context(), actor, work, version, false)
	s.audit(r, "version.publish", "version", version.ID, "success", "", map[string]any{
		"workId": work.ID, "semver": version.Semver, "digest": version.Digest,
		"defaultVersionId": ptrValue(defaultID), "latestVersionId": ptrValue(latestID),
	})
	setOperationResult(r, map[string]any{"workId": work.ID, "versionId": version.ID, "status": "published"})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"version": vv, "defaultVersionId": defaultID, "latestVersionId": latestID,
		"operationId": httpx.OperationID(r.Context()),
	})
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
	version, err := s.getVersionInWork(r.Context(), work.ID, r.PathValue("versionId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	// 撤回仅允许所有者；撤回后指针自动回退，固定版本链接仍 version_not_found（§3.3.5）。
	if !s.guardVersionWrite(w, r, actor, work, version, workstate.ActionWithdrawVersion) {
		return
	}
	// 幂等重放：已撤回版本直接返回当前结果，不重复写 success 审计。
	if version.Status == workstate.VersionWithdrawn {
		vv, _ := s.buildVersionView(r.Context(), actor, work, version, false)
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"version": vv, "defaultVersionId": work.DefaultVersionID, "latestVersionId": work.LatestVersionID,
			"operationId": httpx.OperationID(r.Context()),
		})
		return
	}
	now := time.Now().UTC()
	var defaultID, latestID *string
	err = s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
		tag, uerr := tx.Exec(r.Context(), `update work_versions
			set status='withdrawn', withdrawn_at=coalesce(withdrawn_at,$2)
			where id=$1 and status in ('published','withdrawn')`, version.ID, now)
		if uerr != nil {
			return uerr
		}
		if tag.RowsAffected() != 1 {
			return errors.New("version state changed")
		}
		defaultID, latestID, uerr = recomputeVersionPointers(r.Context(), tx, work.ID)
		return uerr
	})
	if err != nil {
		s.logger.Error("撤回版本失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "撤回版本失败"))
		return
	}
	version.Status = workstate.VersionWithdrawn
	if version.WithdrawnAt == nil {
		version.WithdrawnAt = &now
	}
	vv, _ := s.buildVersionView(r.Context(), actor, work, version, false)
	s.audit(r, "version.withdraw", "version", version.ID, "success", req.Reason, map[string]any{"workId": work.ID, "semver": version.Semver})
	setOperationResult(r, map[string]any{"workId": work.ID, "versionId": version.ID, "status": "withdrawn", "reason": req.Reason})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"version": vv, "defaultVersionId": defaultID, "latestVersionId": latestID,
		"operationId": httpx.OperationID(r.Context()),
	})
}

// handlePatchVersion 修改版本发布元数据：prerelease 发布后仍可改，license/copyright 发布后不可变。
// 改 prerelease 会重算 default/latest（预发布不参与默认版本，§3.3.5）。
func (s *Server) handlePatchVersion(w http.ResponseWriter, r *http.Request) {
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
	version, err := s.getVersionInWork(r.Context(), work.ID, r.PathValue("versionId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.guardWorkWrite(w, r, actor, work, workstate.ActionEditWork) {
		return
	}
	var raw map[string]json.RawMessage
	if err := httpx.DecodeJSON(r, &raw); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if len(raw) == 0 {
		httpx.WriteError(w, r, s.invalid("没有可更新的字段"))
		return
	}
	args := []any{}
	ph := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	sets := []string{}
	changed := []string{}
	var newPrerelease *bool
	if v, ok := raw["prerelease"]; ok {
		var b bool
		if err := json.Unmarshal(v, &b); err != nil {
			httpx.WriteError(w, r, s.invalid("prerelease 必须是布尔值"))
			return
		}
		newPrerelease = &b
		sets = append(sets, "prerelease = "+ph(b))
		changed = append(changed, "prerelease")
	}
	// 发布后 license/copyright 不可变（§4.2、契约 §10.3）。
	immutable := version.Status == workstate.VersionPublished || version.Status == workstate.VersionWithdrawn ||
		version.Status == workstate.VersionQuarantined
	for _, field := range []string{"license", "copyright"} {
		v, ok := raw[field]
		if !ok {
			continue
		}
		if immutable {
			httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "work_published_immutable", "版本发布后不能修改 "+field))
			return
		}
		validated, verr := validateLegalJSONObject(v, field, 16<<10)
		if verr != nil {
			httpx.WriteError(w, r, verr)
			return
		}
		sets = append(sets, field+" = "+ph([]byte(validated)))
		changed = append(changed, field)
	}
	if len(sets) == 0 {
		httpx.WriteError(w, r, s.invalid("没有可更新的字段"))
		return
	}
	var updated *model.WorkVersion
	var defaultID, latestID *string
	err = s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
		row, uerr := db.One[model.WorkVersion](r.Context(), tx, `update work_versions set `+strings.Join(sets, ", ")+
			` where id = `+ph(version.ID)+` returning *`, args...)
		if uerr != nil {
			return uerr
		}
		row.Decode()
		updated = row
		// 预发布标记影响 default 参与资格，发布中的版本变更后必须重算指针。
		if newPrerelease != nil && row.Status == workstate.VersionPublished {
			defaultID, latestID, uerr = recomputeVersionPointers(r.Context(), tx, work.ID)
		}
		return uerr
	})
	if err != nil {
		if db.IsImmutableTrigger(err) {
			httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "work_published_immutable", "版本发布后字段不可变"))
			return
		}
		s.logger.Error("更新版本失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "更新版本失败"))
		return
	}
	if defaultID == nil && updated.Status == workstate.VersionPublished {
		// 未改 prerelease 时不重算，读取现有指针保持响应一致。
		defaultID = work.DefaultVersionID
		latestID = work.LatestVersionID
	}
	vv, _ := s.buildVersionView(r.Context(), actor, work, updated, false)
	s.audit(r, "version.update", "version", version.ID, "success", "", map[string]any{"fields": changed})
	setOperationResult(r, map[string]any{"versionId": version.ID})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"version": vv, "defaultVersionId": defaultID, "latestVersionId": latestID,
		"operationId": httpx.OperationID(r.Context()),
	})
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
	// Fork 是社交写操作，但先按读矩阵判定可见性：下架 410/404、私有 404、隔离/撤回版本 404。
	if !s.requireReadableWork(w, r, actor, work) || !s.requireReadableVersion(w, r, actor, work, version) {
		return
	}
	if work.Visibility != "public" || !work.AllowFork {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "not_found", "作品不存在"))
		return
	}
	if version.Status != workstate.VersionPublished {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "version_not_found", "指定版本不可见"))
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
	// TODO(p1): Fork 应复制/引用确定性 tarball 对象（P1-06），当前仍复制旧 raw package。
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
	slug, err := s.uniqueWorkSlug(r.Context(), actor.User.ID, work.Title, newWorkID)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "生成作品 slug 失败"))
		return
	}
	newWork := model.Work{
		ID: newWorkID, OwnerID: actor.User.ID, Title: work.Title, Kind: work.Kind, Summary: work.Summary,
		Visibility: "private", AllowFork: false, Tags: work.Tags, Cover: work.Cover,
		Environment: work.Environment, Network: work.Network,
		ForkedFromWorkID: &work.ID, ForkedFromVersionID: &version.ID,
		Revision: 1, PublishedAt: &now, CreatedAt: now, UpdatedAt: now,
		Slug: &slug, KindSource: work.KindSource, KindConfidence: work.KindConfidence,
		DocSubtype: work.DocSubtype, LegalDefaults: work.LegalDefaults,
		ModerationState: "clear", IssuesEnabled: true, IssuesVisibility: "internal",
		AllowDownload: work.AllowDownload, ShowInstallCount: true,
	}
	newVersion := model.WorkVersion{
		ID: newVersionID, WorkID: newWorkID, Semver: version.Semver, Notes: version.Notes, Status: "published",
		Digest: version.Digest, FormatCheck: version.FormatCheck, Prerelease: version.Prerelease,
		License: version.License, LicenseSource: version.LicenseSource, Copyright: version.Copyright,
		LegalDetection: version.LegalDetection,
		SourceType:     "fork", SourceLabel: label, SourcePrivate: version.SourcePrivate,
		PreviewEntry: version.PreviewEntry,
		Files:        copyFiles, FilesJSON: filesJSON,
		Requirements: reqJSON, Dependencies: depJSON, Manifest: manifest, TaskSpec: taskJSON,
		CreatedAt: now, PublishedAt: &now,
	}
	err = s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
		var vis string
		var allow bool
		var status string
		var moderation string
		if err := tx.QueryRow(r.Context(), `select w.visibility, w.allow_fork, w.moderation_state, v.status
			from works w join work_versions v on v.work_id=w.id where w.id=$1 and v.id=$2 for update`,
			work.ID, version.ID).Scan(&vis, &allow, &moderation, &status); err != nil {
			return err
		}
		if vis != workstate.VisibilityPublic || !allow || moderation == workstate.ModerationTakenDown || status != workstate.VersionPublished {
			return errForkUnavailable
		}
		tagsJSON, _ := json.Marshal(newWork.Tags)
		_, err = tx.Exec(r.Context(), `insert into works(id,owner_id,title,kind,summary,visibility,allow_fork,featured,
				tags,cover,environment,network,forked_from_work_id,forked_from_version_id,revision,ever_public,
				published_at,created_at,updated_at,slug,kind_source,kind_confidence,doc_subtype,legal_defaults,
				moderation_state,issues_enabled,issues_visibility,allow_download,show_install_count)
			values($1,$2,$3,$4,$5,$6,$7,false,$8,$9,$10,$11,$12,$13,1,false,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26)`,
			newWork.ID, newWork.OwnerID, newWork.Title, newWork.Kind, newWork.Summary, newWork.Visibility, newWork.AllowFork,
			pgTextArray(tagsJSON), newWork.Cover, newWork.Environment, newWork.Network,
			newWork.ForkedFromWorkID, newWork.ForkedFromVersionID, newWork.PublishedAt, newWork.CreatedAt, newWork.UpdatedAt,
			newWork.Slug, newWork.KindSource, newWork.KindConfidence, newWork.DocSubtype, newWork.LegalDefaults,
			newWork.ModerationState, newWork.IssuesEnabled, newWork.IssuesVisibility, newWork.AllowDownload, newWork.ShowInstallCount)
		_ = tagsJSON
		if err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(), `insert into work_versions(id,work_id,semver,notes,status,digest,format_check,
			prerelease,license,license_source,copyright,legal_detection,source_type,source_label,source_private,preview_entry,
			files,requirements,dependencies,yaji_manifest,task_spec,created_at,published_at)
			values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23)`,
			newVersion.ID, newVersion.WorkID, newVersion.Semver, newVersion.Notes, newVersion.Status, newVersion.Digest,
			newVersion.FormatCheck, newVersion.Prerelease, newVersion.License, newVersion.LicenseSource,
			newVersion.Copyright, newVersion.LegalDetection, newVersion.SourceType, newVersion.SourceLabel, newVersion.SourcePrivate,
			newVersion.PreviewEntry,
			newVersion.FilesJSON, nullableJSON(newVersion.Requirements), nullableJSON(newVersion.Dependencies),
			manifest, nullableJSON(newVersion.TaskSpec), newVersion.CreatedAt, newVersion.PublishedAt)
		if err != nil {
			return err
		}
		// Fork 首版的 default/latest 也由同一套 SemVer 规则重算：预发布首版不进 default。
		defID, latestID, ferr := recomputeVersionPointers(r.Context(), tx, newWork.ID)
		if ferr != nil {
			return ferr
		}
		newWork.DefaultVersionID = defID
		newWork.LatestVersionID = latestID
		return nil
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

// isSemverSelector 判断 version 查询参数是否是合法 SemVer（含前导 v）。
func isSemverSelector(selector string) bool {
	_, err := semver.Normalize(selector)
	return err == nil
}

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
