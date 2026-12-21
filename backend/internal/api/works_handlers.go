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

	"yaji/internal/access"
	"yaji/internal/analytics"
	"yaji/internal/artifacts"
	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/dist"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/legaldoc"
	"yaji/internal/model"
	"yaji/internal/packageid"
	"yaji/internal/packages"
	"yaji/internal/policy"
	"yaji/internal/registry"
	"yaji/internal/semver"
	"yaji/internal/storage"
	"yaji/internal/typedetect"
	"yaji/internal/workstate"
)

func (s *Server) handleListWorks(w http.ResponseWriter, r *http.Request) {
	actor := s.actor(r)
	setListCacheHeaders(w, actor)
	q := r.URL.Query()
	creationMode := q.Get("creation")
	if q.Has("creation") {
		httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
		if len(q["creation"]) != 1 || (creationMode != "result" && creationMode != "method") {
			httpx.WriteError(w, r, s.invalid("creation 只能是 result 或 method"))
			return
		}
	}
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
	if cursor["creation"] != nil && creationMode == "" {
		httpx.WriteError(w, r, httpx.Err(http.StatusBadRequest, "invalid_cursor", "游标与创作筛选不匹配"))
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
	if creationMode != "" {
		sql = `select w.*, ` + discoveryRank(sortMode) + ` as discovery_rank
			from works w join users u on u.id=w.owner_id
			join work_versions dv on dv.id=w.default_version_id and dv.work_id=w.id`
	}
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
	if creationMode != "" {
		where = append(where, `w.visibility='public' and w.moderation_state='clear' and w.archived_at is null
			and u.status='active' and dv.status='published' and dv.withdrawn_at is null and not dv.prerelease`)
		if creationMode == "method" {
			where = append(where, `w.allow_download and dv.profile ? 'capability'`)
		} else {
			where = append(where, `(dv.profile ? 'showcase' or jsonb_array_length(dv.relations)>0)`)
		}
	}
	if query := strings.TrimSpace(q.Get("q")); query != "" {
		idx := next("%" + query + "%")
		fields := []string{"w.title", "w.summary", "u.display_name"}
		if creationMode != "" {
			fields = append(fields, `array_to_string(w.tags,' ')`)
			if creationMode == "result" {
				fields = append(fields, `dv.profile->'showcase'->>'headline'`)
			} else {
				fields = append(fields, `dv.profile->'capability'->>'task'`, `dv.profile->'capability'->>'input'`, `dv.profile->'capability'->>'output'`)
			}
		}
		where = append(where, "("+strings.Join(fields, " ilike "+idx+" or ")+" ilike "+idx+")")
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
	if creationMode != "" {
		s.handleCreationDiscovery(w, r, actor, creationMode, sortMode, sql, args, limit, cursor)
		return
	}
	// 归档作品默认仍展示但降权：活跃作品永远排在归档作品之前（§3.4）。
	switch sortMode {
	case "popular":
		sql += ` order by (w.archived_at is not null), (select count(*) from likes l where l.work_id = w.id) desc, w.published_at desc nulls last, w.id desc`
	case "featured":
		sql += ` order by (w.archived_at is not null), (w.default_version_id is null), w.featured desc,
            exists(select 1 from work_versions v where v.id=w.default_version_id and v.preview_entry is not null) desc,
            w.published_at desc nulls last, w.id desc`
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
	// R-02 缓存分层：仅匿名公开表示可短缓存；owner/admin/凭证/特权响应 private, no-store。
	setMetadataCacheHeaders(w, work, actor)
	// 读权限：公开未下架（含归档）200；下架按实例配置 410/404；私有对无权读者 404。
	if !s.requireReadableWork(w, r, actor, work) {
		return
	}
	query := r.URL.Query()
	selector := strings.TrimSpace(query.Get("version"))
	var version *model.WorkVersion
	if !query.Has("version") {
		// 未指定版本时跟随默认版本指针；无正式版返回 null，不自动选预发布（§3.3.5）。
		version, err = s.visibleVersion(r.Context(), work, actor)
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}
	} else if selector == "" || !(isVersionID(selector) || isSemverSelector(selector)) {
		// 显式 version 只接受版本 ID 或 SemVer；@latest/@next 仅用于包解析入口（裁决 c）。
		httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "version_not_found", "指定版本不存在"))
		return
	} else if isVersionID(selector) {
		version, err = s.getVersionInWork(r.Context(), work.ID, selector)
		if err != nil {
			httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
			httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "version_not_found", "指定版本不存在"))
			return
		}
	} else {
		// P0-04：精确版只按完整规范化标识（含 build metadata）严格匹配；
		// 不做优先级兜底、不忽略 build：1.0.0 在 1.0.0+first/+second 并存时返回 404。
		version, err = s.findVersionByExactSemver(r.Context(), work.ID, selector)
		if err != nil {
			if err == db.ErrNotFound {
				httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
				httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "version_not_found", "指定版本不存在"))
			} else {
				httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取版本失败"))
			}
			return
		}
	}
	// 固定版本链接不回退：撤回/隔离/未确认旧版对非所有者一律 404。
	// 缓存头由 requireReadableVersion 的 policy 决策统一写入（拒绝 private,no-store）。
	if version != nil {
		if !s.requireReadableVersion(w, r, actor, work, version) {
			return
		}
	}
	cards, err := s.buildCards(r.Context(), actor, []model.Work{*work})
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "构造作品卡片失败"))
		return
	}
	detail := model.WorkDetail{Work: cards[0], Version: nil}
	versionID := ""
	if version != nil {
		versionID = version.ID
		agent, _ := r.Context().Value(agentToolContextKey{}).(bool)
		vv, err := s.buildVersionView(r.Context(), actor, work, version, !agent || kindValue(work.Kind) == "prompt")
		if err != nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "构造版本视图失败"))
			return
		}
		if vv.EvidenceUnavailable {
			httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
		}
		detail.Version = &vv
	}
	// 浏览统计：仅 X-Yaji-Surface: web 且同源时计数；失败不阻断响应。
	s.recordAnalytics(r, analytics.EventWorkView, work.ID, versionID, work.OwnerID, actor, "web")
	httpx.WriteJSON(w, http.StatusOK, detail)
}

type createWorkRequest struct {
	Title     string   `json:"title"`
	Kind      string   `json:"kind"`
	Summary   string   `json:"summary"`
	Tags      []string `json:"tags"`
	Cover     string   `json:"cover"`
	AllowFork bool     `json:"allowFork"`
}

// setMetadataCacheHeaders 缓存结论只由 policy 产生（handler 不再自行判断身份）。
func setMetadataCacheHeaders(w http.ResponseWriter, work *model.Work, actor *auth.Actor) {
	d := access.ReadWork(access.FromActor(actor), work)
	httpx.SetCache(w, string(d.Cache), d.Vary)
}

// setListCacheHeaders 列表响应缓存策略（匿名公开短缓存，登录 private,no-store）。
func setListCacheHeaders(w http.ResponseWriter, actor *auth.Actor) {
	d := access.ListCache(access.FromActor(actor))
	httpx.SetCache(w, string(d.Cache), d.Vary)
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
	if strings.TrimSpace(req.Cover) != "" {
		req.Cover = strings.TrimSpace(req.Cover)
		if !validCoverKey(req.Cover) {
			httpx.WriteError(w, r, s.invalid("cover 必须是内置模板或 title"))
			return
		}
		cover = req.Cover
	}
	now := time.Now().UTC()
	workID := ids.New("wk")
	slug, err := s.uniqueWorkSlug(r.Context(), actor.User.ID, req.Title, workID)
	if err != nil {
		s.logger.Error("生成作品 slug 失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "创建作品失败"))
		return
	}
	var kindPtr *string
	kindSource := "auto"
	kindConfidence := "low"
	if req.Kind != "" {
		k := req.Kind
		kindPtr = &k
		kindSource = "user"
		kindConfidence = "high"
	}
	work := model.Work{
		ID: workID, OwnerID: actor.User.ID, Title: req.Title, Kind: kindPtr,
		Summary: req.Summary, Visibility: "private", AllowFork: req.AllowFork, Featured: false,
		Tags: tags, Cover: cover, Environment: environment, Network: network,
		Revision: 1, EverPublic: false, CreatedAt: now, UpdatedAt: now,
		KindSource: kindSource, KindConfidence: kindConfidence, Slug: &slug,
		ModerationState: "clear", IssuesEnabled: true, IssuesVisibility: "internal",
		AllowDownload: true, ShowInstallCount: true,
	}
	// A-05：创建作品与占名检查同事务；先锁 (owner,slug) 再查墓碑/别名/作品占名，
	// 避免并发创建拿到同一 slug。自动选名已把未过期墓碑计入 taken，正常情况下不会冲突。
	insertWork := func(tx pgx.Tx) error {
		_, ierr := tx.Exec(r.Context(), `insert into works(id,owner_id,title,kind,summary,visibility,allow_fork,featured,
				tags,cover,environment,network,revision,ever_public,created_at,updated_at,slug,kind_source,kind_confidence,
				moderation_state,issues_enabled,issues_visibility,allow_download,show_install_count)
			values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24)`,
			work.ID, work.OwnerID, work.Title, work.Kind, work.Summary, work.Visibility, work.AllowFork, work.Featured,
			work.Tags, work.Cover, work.Environment, work.Network, work.Revision, work.EverPublic,
			work.CreatedAt, work.UpdatedAt, work.Slug, work.KindSource, work.KindConfidence,
			work.ModerationState, work.IssuesEnabled, work.IssuesVisibility, work.AllowDownload, work.ShowInstallCount)
		return ierr
	}
	err = s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
		for attempt := 0; attempt < 5; attempt++ {
			if lerr := packages.LockNameClaimTx(r.Context(), tx, work.OwnerID, slug); lerr != nil {
				return lerr
			}
			claim, cerr := packages.CheckNameClaimTx(r.Context(), tx, work.OwnerID, slug, now)
			if cerr != nil {
				return cerr
			}
			if claim != nil && claim.Taken {
				if len(claim.Suggestions) > 0 {
					slug = claim.Suggestions[0]
					work.Slug = &slug
					continue
				}
				return httpx.ErrDetails(http.StatusConflict, "slug_taken", "该 slug 已被占用",
					map[string]any{"suggestions": claim.Suggestions, "reason": claim.Reason})
			}
			work.Slug = &slug
			return insertWork(tx)
		}
		return httpx.Err(http.StatusConflict, "slug_taken", "无法分配可用 slug，请重试")
	})
	if err != nil {
		if ae, ok := err.(*httpx.APIError); ok {
			httpx.WriteError(w, r, ae)
			return
		}
		if db.IsUniqueViolation(err) {
			httpx.WriteError(w, r, s.conflict("slug_taken", "该 slug 已被占用"))
			return
		}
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
	s.audit(r, "work.create", "work", work.ID, "success", "", map[string]any{"kind": kindValue(work.Kind), "slug": slug, "cover": work.Cover})
	setOperationResult(r, map[string]any{"workId": work.ID, "status": "private"})
	httpx.WriteJSON(w, http.StatusCreated, cards[0])
}

// rejectUnknownFields 执行严格 JSON：PATCH 只接受显式 allowlist 字段，否则
// 400 unknown_field（旧字段不再特殊识别/兼容）。
func rejectUnknownFields(raw map[string]json.RawMessage, allowed ...string) error {
	known := make(map[string]bool, len(allowed))
	for _, f := range allowed {
		known[f] = true
	}
	for field := range raw {
		if !known[field] {
			return httpx.ErrDetails(http.StatusBadRequest, "unknown_field", "未知字段："+field, map[string]any{"field": field})
		}
	}
	return nil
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
	if vis, ok := raw["visibility"]; ok {
		var target string
		if json.Unmarshal(vis, &target) == nil && target == "public" {
			if err := checkSnapshotRequirement(r, raw["expectedSnapshot"], false); err != nil {
				httpx.WriteError(w, r, err)
				return
			}
		}
	}
	if snapshot, ok := raw["expectedSnapshot"]; ok {
		var versionID, vis string
		if len(raw) != 3 || json.Unmarshal(raw["versionId"], &versionID) != nil || versionID == "" || json.Unmarshal(raw["visibility"], &vis) != nil || vis != "public" {
			httpx.WriteError(w, r, s.invalid("公开预览仅适用于 visibility=public 和预览时的 versionId"))
			return
		}
		s.reviewedAction(w, r, actionTarget{WorkID: work.ID, VersionID: versionID, Action: "share"}, snapshot, func(w http.ResponseWriter, r *http.Request) {
			live, err := s.getWork(r.Context(), work.ID)
			if err != nil {
				httpx.WriteError(w, r, err)
				return
			}
			s.handlePatchVisibility(w, r, actor, live, raw["visibility"], "")
		})
		return
	}
	// 严格 JSON：未知字段（含已删除的旧字段）一律 400 unknown_field，不保留旧错误码兼容。
	if err := rejectUnknownFields(raw, "visibility", "issuesVisibility", "confirm", "title", "cover", "summary", "tags",
		"allowFork", "allowDownload", "showInstallCount", "issuesEnabled", "kind", "docSubtype",
		"slug", "legalDefaults"); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if visRaw, ok := raw["visibility"]; ok {
		// 可见性可单独提交，也可与 issuesVisibility 同批提交：后者用于首次公开时显式保留 internal。
		explicitIssues := ""
		for key := range raw {
			switch key {
			case "visibility":
			case "issuesVisibility":
				var vis string
				if err := json.Unmarshal(raw[key], &vis); err != nil || (vis != "public" && vis != "internal") {
					httpx.WriteError(w, r, s.invalid("issuesVisibility 只能是 public 或 internal"))
					return
				}
				explicitIssues = vis
			default:
				httpx.WriteError(w, r, s.invalid("visibility 只能与 issuesVisibility 一起提交，不能同时修改其他字段"))
				return
			}
		}
		s.handlePatchVisibility(w, r, actor, work, visRaw, explicitIssues)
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
	if v, ok := raw["title"]; ok {
		var str string
		if err := json.Unmarshal(v, &str); err != nil {
			httpx.WriteError(w, r, s.invalid("title 必须是字符串"))
			return
		}
		str = strings.TrimSpace(str)
		if n := len([]rune(str)); n < 1 || n > 80 {
			httpx.WriteError(w, r, s.invalid("标题必须为 1–80 个字符"))
			return
		}
		sets = append(sets, "title = "+ph(str))
		changed = append(changed, "title")
	}
	if v, ok := raw["cover"]; ok {
		var str string
		if err := json.Unmarshal(v, &str); err != nil {
			httpx.WriteError(w, r, s.invalid("cover 必须是字符串"))
			return
		}
		str = strings.TrimSpace(str)
		if !validCoverKey(str) {
			httpx.WriteError(w, r, s.invalid("cover 必须是内置模板或 title"))
			return
		}
		sets = append(sets, "cover = "+ph(str))
		changed = append(changed, "cover")
	}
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
		if err := json.Unmarshal(v, &kind); err != nil || !typedetect.IsValidKind(kind) {
			httpx.WriteError(w, r, s.invalid("作品类型必须是 skill、site、doc、prompt、mcp、plugin 或 bundle"))
			return
		}
		kindOrSubtypeChanged = true
		sets = append(sets, "kind = "+ph(kind), "kind_source = "+ph("user"), "kind_confidence = "+ph("high"))
		changed = append(changed, "kind")
	}
	if v, ok := raw["docSubtype"]; ok {
		var subtype string
		if err := json.Unmarshal(v, &subtype); err != nil || (subtype != "" && !typedetect.IsValidDocSubtype(subtype)) {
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
		// 用 legaldoc 做形状/长度/SPDX 校验与规范化，避免把非法默认值写库。
		defaults, derr := legaldoc.ParseDefaults(v)
		if derr != nil {
			httpx.WriteError(w, r, s.invalid("legalDefaults 不合法："+derr.Error()))
			return
		}
		normalized, nerr := legaldoc.NormalizeDefaults(defaults)
		if nerr != nil {
			httpx.WriteError(w, r, s.invalid("legalDefaults 不合法："+nerr.Error()))
			return
		}
		body, _ := json.Marshal(normalized)
		sets = append(sets, "legal_defaults = "+ph(body))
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
			// A-05：改名先对 (owner, slug) 取事务级 advisory lock 并复查占用
			//（works/未过期别名/未过期墓碑），避免先查后写的并发复用。
			if lerr := packages.LockNameClaimTx(r.Context(), tx, work.OwnerID, *newSlug); lerr != nil {
				return lerr
			}
			claim, cerr := packages.CheckNameClaimTx(r.Context(), tx, work.OwnerID, *newSlug, time.Now().UTC())
			if cerr != nil {
				return cerr
			}
			if claim != nil && claim.Taken {
				return httpx.ErrDetails(http.StatusConflict, "slug_taken", "该 slug 已被占用", map[string]any{
					"suggestions": claim.Suggestions, "reason": claim.Reason, "releasableAt": claim.ReleasableAt,
				})
			}
			if _, aerr := tx.Exec(r.Context(), `insert into work_slug_aliases(owner_id,old_slug,work_id,created_at,expires_at)
				values($1,$2,$3,now(),now()+interval '90 days') on conflict do nothing`, work.OwnerID, *work.Slug, work.ID); aerr != nil {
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
		if ae, ok := err.(*httpx.APIError); ok {
			httpx.WriteError(w, r, ae)
			return
		}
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
func (s *Server) handlePatchVisibility(w http.ResponseWriter, r *http.Request, actor *auth.Actor, work *model.Work, visRaw json.RawMessage, explicitIssues string) {
	var vis string
	if err := json.Unmarshal(visRaw, &vis); err != nil {
		httpx.WriteError(w, r, s.invalid("visibility 必须是 public 或 private"))
		return
	}
	switch vis {
	case "public":
		// A-01：先鉴权/状态守卫，再判断同值幂等；非作者不能通过同值请求拿到卡片，
		// 归档/下架也必须返回 409/410 而不是 200。
		if !s.guardWorkWrite(w, r, actor, work, workstate.ActionChangeVisibility) {
			return
		}
		if work.Visibility == "public" {
			// 幂等：已公开直接返回当前卡片，不产生审批。
			s.writeWorkCardOutcome(w, r, actor, work, domainOutcome("applied", map[string]any{
				"visibility": "public", "workId": work.ID, "alreadyVisible": true,
			}))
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
			refs = append(refs, access.VersionRef(&versions[i]))
		}
		if err := workstate.PublicVisibilityError(refs); err != nil {
			httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
			httpx.WriteError(w, r, httpx.Err(err.HTTPStatus, err.Code, err.Message))
			return
		}
		if !s.guardPublicRelease(w, r, versions, nil) {
			return
		}
		// P1-14：manual 仅对“从未公开过”的首次公开生效；复公开直接生效。
		if s.Cfg.PublishReview == "manual" && !work.EverPublic {
			s.requestPublicApproval(w, r, actor, work, explicitIssues, versions)
			return
		}
		var updated *model.Work
		err = s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
			if err := lockWorkTx(r.Context(), tx, work.ID); err != nil {
				return err
			}
			var updateErr error
			updated, updateErr = makeWorkPublicTx(r.Context(), tx, work.ID, explicitIssues)
			return updateErr
		})
		if err != nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "更新可见性失败"))
			return
		}
		s.audit(r, "work.set_visibility", "work", work.ID, "success", "", map[string]any{"visibility": "public"})
		setOperationResult(r, map[string]any{"workId": work.ID, "visibility": "public"})
		s.writeWorkCardOutcome(w, r, actor, updated, domainOutcome("applied", map[string]any{
			"visibility": "public", "workId": work.ID,
		}))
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
		s.writeWorkCardOutcome(w, r, actor, updated, domainOutcome("applied", map[string]any{
			"visibility": "private", "workId": work.ID, "alreadyVisible": alreadyPrivate,
		}))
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

// writeWorkCardOutcome 在作品卡片上附带类型化领域结果（可见性等）。
func (s *Server) writeWorkCardOutcome(w http.ResponseWriter, r *http.Request, actor *auth.Actor, work *model.Work, outcome map[string]any) {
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
	cards[0].Outcome = outcome
	httpx.WriteJSON(w, http.StatusOK, cards[0])
}

// setWorkPrivate 在同一事务内完成转私：更新作品、撤销该作品全部未撤销票据、
// 取消该作品相关 pending 审批（作者撤销公开意图），并把 Issues 可见性收敛为 internal。
func (s *Server) setWorkPrivate(ctx context.Context, workID string) (*model.Work, error) {
	var updated *model.Work
	err := s.Store.WithTx(ctx, func(tx pgx.Tx) error {
		if err := lockWorkTx(ctx, tx, workID); err != nil {
			return err
		}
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
func (s *Server) requestPublicApproval(w http.ResponseWriter, r *http.Request, actor *auth.Actor, work *model.Work, explicitIssues string, versions []model.WorkVersion) {
	if work.Visibility == "public" {
		// 已是公开状态：无需审批。顺带清掉可能残留的 pending，避免后续被误用。
		_, _ = s.Store.Exec(r.Context(), `update approvals set status='cancelled', decision_reason='cancelled', decided_at=now()
			where action='work.publish' and target_id=$1 and status='pending'`, work.ID)
		s.writeWorkCard(w, r, actor, work)
		return
	}
	// 旧 pending 不能继续复用：过期或修订不匹配记为 superseded，普通重提记为 cancelled。
	// 取消旧审批与创建新审批必须同事务并按作品串行化，避免并发首次公开留下两条 pending。
	revisionText := fmt.Sprintf("%d", work.Revision)
	now := time.Now().UTC()
	published := make([]model.WorkVersion, 0, len(versions))
	for i := range versions {
		if versions[i].Status == workstate.VersionPublished {
			published = append(published, versions[i])
		}
	}
	snapshot, err := releaseSnapshot(work, published)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	payloadMap := map[string]any{"visibility": "public", "revision": work.Revision, "title": work.Title, "releaseSnapshot": snapshot}
	if explicitIssues != "" {
		payloadMap["issuesVisibility"] = explicitIssues
	}
	payload, _ := json.Marshal(payloadMap)
	approval := model.Approval{
		ID: ids.New("apr"), Action: "work.publish", RequesterID: actor.User.ID,
		TargetType: "work", TargetID: work.ID, Payload: payload, Status: "pending",
		ExpiresAt: now.Add(s.Cfg.ApprovalTTL), CreatedAt: now,
	}
	reason := "作品首次公开"
	approval.Reason = &reason
	err = s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
		if err := lockWorkTx(r.Context(), tx, work.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `update approvals set
				status='cancelled',
				decision_reason = case
					when expires_at < now() then 'superseded'
					when coalesce(payload->>'revision','') <> $2 then 'superseded'
					else 'cancelled' end,
				decided_at=now()
			where action='work.publish' and target_id=$1 and status='pending'`, work.ID, revisionText); err != nil {
			return err
		}
		_, err := tx.Exec(r.Context(), `insert into approvals(id,action,requester_id,target_type,target_id,payload,status,reason,expires_at,created_at)
			values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
			approval.ID, approval.Action, approval.RequesterID, approval.TargetType, approval.TargetID, approval.Payload,
			approval.Status, approval.Reason, approval.ExpiresAt, approval.CreatedAt)
		return err
	})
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
		"outcome": domainOutcome("pending_approval", map[string]any{
			"approvalId": approval.ID, "visibility": "public", "workId": work.ID,
		}),
	})
}

// legalConfirmationRequired 判断公开前是否必须由作者确认协议（§3.3.2、lead 裁决 5）。
func legalConfirmationRequired(versions []model.WorkVersion) bool {
	needs, _, _ := legalPublishStatus(versions)
	return needs
}

// legalPublishStatus 返回公开前法务确认状态：needs 表示需要确认，conflict 表示协议冲突
// （对应 409 license_conflict；否则 409 legal_confirmation_required），details 给候选/证据。
func legalPublishStatus(versions []model.WorkVersion) (needs, conflict bool, details map[string]any) {
	refs := make([]workstate.VersionRef, 0, len(versions))
	for i := range versions {
		refs = append(refs, access.VersionRef(&versions[i]))
	}
	sel := workstate.SelectVersions(refs)
	targetID := ""
	switch {
	case sel.Default != nil:
		targetID = sel.Default.ID
	case sel.Latest != nil:
		targetID = sel.Latest.ID
	default:
		return false, false, nil
	}
	for i := range versions {
		if versions[i].ID == targetID {
			return legalStatusForVersion(&versions[i])
		}
	}
	return false, false, nil
}

// legalStatusForVersion 判断单个版本是否因协议冲突/低置信度需要作者确认。
// licenseSource=user 表示作者已手动确认；「未声明协议」不阻断（设计 §3.3.2/§3.3.8）。
func legalStatusForVersion(v *model.WorkVersion) (needs, conflict bool, details map[string]any) {
	if v == nil {
		return false, false, nil
	}
	// 新版本在创建时标记是否需要确认；旧版本 grandfather，不追溯阻断。
	if len(v.LicenseConfirmation) > 0 {
		return false, false, nil
	}
	if !v.LicenseConfirmationRequired && v.LicenseSource == "user" {
		return false, false, nil
	}
	if len(v.LegalDetection) == 0 {
		if v.LicenseConfirmationRequired {
			return true, false, map[string]any{"versionId": v.ID, "licenseConflict": false}
		}
		return false, false, nil
	}
	var det struct {
		NeedsConfirmation bool `json:"needsConfirmation"`
		License           struct {
			Source     string           `json:"source"`
			Conflict   bool             `json:"conflict"`
			Confidence string           `json:"confidence"`
			Candidates []map[string]any `json:"candidates"`
			Evidence   []string         `json:"evidence"`
			Suggested  struct {
				Kind string `json:"kind"`
			} `json:"suggested"`
		} `json:"license"`
		Copyright struct {
			Candidates []map[string]any `json:"candidates"`
		} `json:"copyright"`
	}
	if err := json.Unmarshal(v.LegalDetection, &det); err != nil {
		return false, false, nil
	}
	// §3.3.8/§8.2：包内没有任何协议文件/声明的「未声明」只作提示，不阻塞公开；
	// 只有冲突、低置信度候选或多持有人等需作者裁决的情况才阻塞。
	unspecifiedNoDiscovery := det.License.Source == "none" &&
		det.License.Suggested.Kind == "unspecified" && len(det.License.Candidates) == 0 &&
		len(det.Copyright.Candidates) <= 1
	if !unspecifiedNoDiscovery {
		needs = det.NeedsConfirmation || det.License.Conflict || det.License.Confidence == "low"
	}
	if v.LicenseConfirmationRequired {
		needs = true
	}
	if !needs {
		return false, false, nil
	}
	return true, det.License.Conflict, map[string]any{
		"versionId": v.ID, "licenseConflict": det.License.Conflict,
		"candidates": det.License.Candidates, "evidenceFiles": det.License.Evidence,
		"legalDetection": json.RawMessage(v.LegalDetection),
	}
}

// scanBlockFindings 返回版本凭据扫描命中项（P1-04），details 只给 path/line/code，不含秘密。
func scanBlockFindings(v *model.WorkVersion) (blocked bool, findings []map[string]any) {
	if v == nil {
		return false, nil
	}
	if len(v.ScanFindings) > 0 {
		var items []struct {
			Code     string `json:"code"`
			Severity string `json:"severity"`
			Path     string `json:"path"`
			Line     int    `json:"line"`
		}
		if err := json.Unmarshal(v.ScanFindings, &items); err == nil {
			for _, item := range items {
				if item.Severity != "block" {
					continue
				}
				blocked = true
				findings = append(findings, map[string]any{"code": item.Code, "path": item.Path, "line": item.Line})
			}
		}
	}
	if v.ScanState == "blocked" {
		blocked = true
	}
	return blocked, findings
}

// scanBlockedStatus 检查一组版本中是否存在凭据扫描阻断；onlyPublished=true 时只看已发布版本。
func scanBlockedStatus(versions []model.WorkVersion, onlyPublished bool) (blocked bool, details map[string]any) {
	for i := range versions {
		v := &versions[i]
		if onlyPublished && v.Status != workstate.VersionPublished {
			continue
		}
		if b, findings := scanBlockFindings(v); b {
			return true, map[string]any{"versionId": v.ID, "findings": findings}
		}
	}
	return false, nil
}

// guardPublicRelease 对“公开切换/公开作品发版”执行完整法务+凭据扫描守卫（P1-01/P1-04）。
// versions 为作品版本全集；target 非空表示只守卫该将发布版本，nil 表示守卫当前已发布集合。
func (s *Server) guardPublicRelease(w http.ResponseWriter, r *http.Request, versions []model.WorkVersion, target *model.WorkVersion) bool {
	if err := publicReleaseError(versions, target); err != nil {
		httpx.WriteError(w, r, err)
		return false
	}
	return true
}

// Preview, publication and approval must check the same set of versions.
func publicReleaseError(versions []model.WorkVersion, target *model.WorkVersion) *httpx.APIError {
	var needs, conflict bool
	var details map[string]any
	message := "公开前需要确认版权协议检测结果"
	if target != nil {
		needs, conflict, details = legalStatusForVersion(target)
		message = "公开发布前需要确认版权协议检测结果"
	} else {
		// R-01：公开切换必须校验**所有将公开的已发布版本**，不能只看 default/latest；
		// 否则“旧未确认 published + 新已确认”的作品会整体公开后仍暴露未确认旧版。
		for i := range versions {
			if versions[i].Status != workstate.VersionPublished {
				continue
			}
			needs, conflict, details = legalStatusForVersion(&versions[i])
			if needs {
				break
			}
		}
	}
	if needs {
		code := "legal_confirmation_required"
		if conflict {
			code = "license_conflict"
			message = "结构化协议与包内协议文件冲突，公开前需要作者确认"
		}
		return httpx.ErrDetails(http.StatusConflict, code, message, details)
	}
	check := versions
	if target != nil {
		check = []model.WorkVersion{*target}
	}
	if blocked, details := scanBlockedStatus(check, target == nil); blocked {
		return httpx.ErrDetails(http.StatusConflict, "secret_detected", "版本包含疑似凭据，不能公开", details)
	}
	return nil
}

// workHasPublishedVersion 判断作品是否至少有一个已发布版本（公开完整性检查）。
func (s *Server) workHasPublishedVersion(ctx context.Context, workID string) (bool, error) {
	var exists bool
	err := s.Store.QueryRow(ctx, `select exists(select 1 from work_versions where work_id=$1 and status='published')`, workID).Scan(&exists)
	return exists, err
}

// loadWorkVersions 读取作品全部版本（含撤回/隔离），供指针重算与完整性检查复用。
func (s *Server) loadWorkVersions(ctx context.Context, workID string) ([]model.WorkVersion, error) {
	return db.All[model.WorkVersion](ctx, s.Store, `select * from work_versions where work_id=$1 order by id`, workID)
}

// uniqueWorkSlug 为作品生成同 owner 内唯一的规范 slug（中文标题走离线拼音转写）。
// 保留名、已占用名与超长截断由 packageid.Deduplicate 统一处理（§5.1）。
func (s *Server) uniqueWorkSlug(ctx context.Context, ownerID, title, workID string) (string, error) {
	base, err := packageid.SlugFromTitle(title)
	if err != nil {
		base = packageid.FallbackSlug(title + "-" + workID)
	}
	taken, err := s.takenSlugs(ctx, ownerID)
	if err != nil {
		return "", err
	}
	list := make([]string, 0, len(taken))
	for slug := range taken {
		list = append(list, slug)
	}
	result, derr := packageid.Deduplicate(base, packageid.DedupOptions{Taken: list})
	if derr != nil {
		return "", derr
	}
	return result.Slug, nil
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
	// A-05：未过期墓碑（默认 90 天）同样占名，自动 dedupe/建议候选不得给出墓碑 slug。
	tombstones, err := db.All[struct {
		Slug string `db:"slug"`
	}](ctx, s.Store, `select slug from work_slug_tombstones where owner_id=$1 and expires_at > now()`, ownerID)
	if err != nil {
		return nil, err
	}
	for _, row := range tombstones {
		taken[strings.ToLower(row.Slug)] = true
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
	setMetadataCacheHeaders(w, work, actor)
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
	// R-01：default/latest 在公开表示中只解析可公开暴露版本（授权结论由 policy 给出）。
	sel := access.Selection(work, rows)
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
	response := map[string]any{"items": items}
	// nextSemver 只给 owner：非 owner 的版本列表会隐藏草稿，返回它会通过
	// 「被占用的版本号」泄露尚未公开的草稿存在性。
	if actor != nil && actor.User.ID == work.OwnerID {
		response["nextSemver"] = suggestNextSemver(rows)
	}
	httpx.WriteJSON(w, http.StatusOK, response)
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
			httpx.WriteError(w, r, httpx.Err(http.StatusRequestEntityTooLarge, "invalid", fmt.Sprintf("请求体超过 %d MiB 上限", httpx.MaxUploadBody>>20)))
		} else {
			httpx.WriteError(w, r, s.invalid("multipart 请求格式不正确"))
		}
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	// 发布时规范化 SemVer（去前导 v），避免 v1.2.0 与 1.2.0 并存（§3.3.5）。
	normalizedSemver, semverErr := semver.Normalize(strings.TrimSpace(r.FormValue("semver")))
	if semverErr != nil {
		httpx.WriteError(w, r, s.invalid("semver 格式不正确，例如 v1.2.0"))
		return
	}
	notes := r.FormValue("notes")
	if len([]rune(notes)) > 4000 {
		httpx.WriteError(w, r, s.invalid("版本说明不能超过 4000 个字符"))
		return
	}
	prereleaseRaw := strings.TrimSpace(r.FormValue("prerelease"))
	prerelease, preErr := parsePrereleaseFlag(prereleaseRaw, normalizedSemver)
	if preErr != nil {
		httpx.WriteError(w, r, s.invalid("prerelease 必须是布尔值"))
		return
	}
	requirements, parseErr := parseRequirementsJSON(r.FormValue("requirements"))
	if parseErr != nil {
		httpx.WriteError(w, r, parseErr)
		return
	}
	if r.Form.Has("dependencies") || r.Form.Has("taskSpec") {
		httpx.WriteError(w, r, s.invalid("请使用 creation 声明能力、样例与固定版关系"))
		return
	}
	declaration, declErr := s.parseCreation(r.Context(), []byte(r.FormValue("creation")))
	if declErr != nil {
		httpx.WriteError(w, r, declErr)
		return
	}
	licenseJSON, licErr := parseLegalObjectForm(r.FormValue("license"), "license", 16<<10)
	if licErr != nil {
		httpx.WriteError(w, r, licErr)
		return
	}
	copyrightJSON, copyErr := parseLegalObjectForm(r.FormValue("copyright"), "copyright", 16<<10)
	if copyErr != nil {
		httpx.WriteError(w, r, copyErr)
		return
	}
	source, sourceErr := parseSourceForm(r)
	if sourceErr != nil {
		httpx.WriteError(w, r, sourceErr)
		return
	}
	previewEntry := strings.TrimSpace(r.FormValue("previewEntry"))
	uploadID := strings.TrimSpace(r.FormValue("uploadId"))

	var upload *model.Upload
	var packageBytes []byte
	filename := ""
	contentType := ""
	if f, hdr, ferr := r.FormFile("artifact"); ferr == nil {
		defer f.Close()
		data, rerr := io.ReadAll(io.LimitReader(f, httpx.MaxUploadBody+1))
		if rerr != nil {
			httpx.WriteError(w, r, s.invalid("读取上传文件失败"))
			return
		}
		// S-01：合并后版本包上限与 artifacts/传输一致（100 MiB）；单文件 ≤10 MiB 由
		// artifacts 校验与上传会话限制，不能在这里用过期的 10 MiB 硬编码误拒。
		if int64(len(data)) > artifacts.DefaultLimits.MaxPackageBytes {
			httpx.WriteError(w, r, httpx.Err(http.StatusRequestEntityTooLarge, "invalid",
				fmt.Sprintf("制品超过 %d MiB 上限", artifacts.DefaultLimits.MaxPackageBytes>>20)))
			return
		}
		packageBytes = data
		filename = normalizeMultipartFilename(hdr.Filename)
		contentType = hdr.Header.Get("Content-Type")
	} else if uploadID != "" {
		upload, packageBytes, err = s.LoadCompletedUpload(r.Context(), actor, uploadID)
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		filename = upload.Filename
	} else {
		httpx.WriteError(w, r, s.invalid("必须提供 artifact 文件或 uploadId"))
		return
	}
	_ = contentType

	// 类型识别先于格式校验：kind=pending 的作品必须先从文件名/清单判断格式。
	resolvedKind, _, _, kindErr := s.resolvePackageKind(r.Context(), work, packageBytes, filename, "", "", normalizedSemver)
	if kindErr != nil {
		s.audit(r, "version.create", "work", work.ID, "failed", "kind_conflict", nil)
		httpx.WriteError(w, r, kindErr)
		return
	}
	analysis, aerr := artifacts.Analyze(resolvedKind, filename, packageBytes, previewEntry, artifacts.DefaultLimits)
	if aerr != nil {
		var fe *artifacts.FormatError
		details := map[string]any{}
		code := "invalid_artifact"
		msg := "制品校验失败"
		if errors.As(aerr, &fe) {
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
	version := model.WorkVersion{
		ID: versionID, WorkID: work.ID, Semver: normalizedSemver, Notes: notes, Status: "ready",
		Prerelease: prerelease, Digest: analysis.Digest, FormatCheck: analysis.FormatCheck,
		SourceType: "upload", SourceLabel: "本地上传", PreviewEntry: analysis.PreviewEntry,
		Files: analysis.Files, CreatedAt: now,
	}
	applySourceInput(&version, source, now)
	pipelineOpts := VersionPipelineOptions{
		LicenseJSON: licenseJSON, CopyrightJSON: copyrightJSON, SourceJSON: sourceManifestJSON(&version),
		PreviewEntry: previewEntry, PrereleaseExplicit: prereleaseRaw != "",
	}
	var prepared *PreparedVersion
	err = s.Store.WithTxContext(r.Context(), func(txCtx context.Context, tx pgx.Tx) error {
		if err := s.applyCreationTx(txCtx, actor, declaration, &version); err != nil {
			return err
		}
		pv, perr := s.prepareVersionContent(r.Context(), tx, work, &version, analysis, pipelineOpts)
		if perr != nil {
			return perr
		}
		prepared = pv
		// 未声明协议按设计 §3.3.2「不阻断」处理；只有检测到具体协议/版权需要确认、
		// 或结构化声明与包内文件冲突时才要求确认。
		version.LicenseConfirmationRequired = pv.LicenseConflict || (pv.NeedsConfirmation && pv.License.Kind != legaldoc.LicenseKindUnspecified)
		filesJSON, _ := json.Marshal(analysis.Files)
		version.FilesJSON = filesJSON
		version.Requirements = requirements
		version.Manifest = prepared.ManifestJSON
		if _, ierr := tx.Exec(r.Context(), `insert into work_versions(id,work_id,semver,notes,status,digest,format_check,
				prerelease,license,license_source,copyright,legal_detection,
				source_type,source_label,source_url,source_commit,source_private,
				source_provider,source_ref,source_path,source_author,source_retrieved_at,
				license_confirmation_required,
				preview_entry,files,requirements,relations,yaji_manifest,profile,
				dist_sha256,dist_size,manifest_sha256,dist_format,created_at)
			values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30,$31,$32,$33,$34)`,
			version.ID, version.WorkID, version.Semver, version.Notes, version.Status, version.Digest,
			version.FormatCheck, version.Prerelease, version.License, version.LicenseSource,
			version.Copyright, version.LegalDetection,
			version.SourceType, version.SourceLabel, version.SourceURL, version.SourceCommit, version.SourcePrivate,
			version.SourceProvider, version.SourceRef, version.SourcePath, version.SourceAuthor, version.SourceRetrievedAt,
			version.LicenseConfirmationRequired,
			version.PreviewEntry,
			filesJSON, nullableJSON(version.Requirements), version.Relations,
			nullableJSON(version.Manifest), version.Profile,
			version.DistSHA256, version.DistSize, version.ManifestSHA256, version.DistFormat,
			version.CreatedAt); ierr != nil {
			return ierr
		}
		if perr := persistVersionPreviewPlan(r.Context(), tx, prepared.Kind, &version); perr != nil {
			return perr
		}
		// P1-04：同步凭据扫描结果与版本同事务落库，失败回滚。
		if serr := persistVersionScan(r.Context(), tx, &version); serr != nil {
			return serr
		}
		// 确定性 tarball/manifest/文件写入内容寻址 blobs（纯包已生成，不重复 Build）。
		if derr := s.writeVersionArtifacts(r.Context(), tx, prepared); derr != nil {
			return derr
		}
		if upload != nil {
			if cerr := s.consumeUploadInTx(r.Context(), tx, actor, upload, version.ID); cerr != nil {
				return cerr
			}
		}
		return nil
	})
	if err != nil {
		var ae *httpx.APIError
		if errors.As(err, &ae) {
			s.audit(r, "version.create", "work", work.ID, "failed", ae.Code, nil)
			httpx.WriteError(w, r, ae)
			return
		}
		if db.IsUniqueViolation(err) {
			s.audit(r, "version.create", "work", work.ID, "failed", "version_exists", map[string]any{"semver": normalizedSemver})
			httpx.WriteError(w, r, s.conflict("version_conflict", "同一作品下该版本号已存在，不能覆盖已发布或已创建版本"))
			return
		}
		s.logger.Error("创建版本失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "创建版本失败"))
		return
	}
	// P1-18：commit 后清理已消费的原始上传；失败只告警（sweeper 会重试），不阻断 201。
	if upload != nil {
		if cerr := s.CleanupConsumedUpload(context.WithoutCancel(r.Context()), upload.ID); cerr != nil {
			s.logger.Warn("清理已消费上传失败（可重试）", "uploadId", upload.ID, "error", cerr)
		}
	}
	vv, _ := s.buildVersionView(r.Context(), actor, work, &version, false)
	s.audit(r, "version.create", "version", version.ID, "success", "", map[string]any{
		"workId": work.ID, "semver": version.Semver, "digest": version.Digest,
		"distSha256": ptrValue(version.DistSHA256), "kind": kindValue(work.Kind),
	})
	setOperationResult(r, map[string]any{"workId": work.ID, "versionId": version.ID, "digest": version.Digest, "status": "ready"})
	resp := map[string]any{
		"version": vv, "operationId": httpx.OperationID(r.Context()),
		"kind": work.Kind, "kindStatus": work.KindStatus(), "kindSource": work.KindSource,
		"kindConfidence": work.KindConfidence, "docSubtype": work.DocSubtype,
		"license": version.License, "licenseSource": version.LicenseSource, "copyright": version.Copyright,
		"licenseConflict": prepared != nil && prepared.LicenseConflict,
		"legalDetection":  version.LegalDetection, "dist": distView(&version),
	}
	httpx.WriteJSON(w, http.StatusCreated, resp)
}

func (s *Server) cleanupVersionObjects(ctx context.Context, files []model.FileMeta, versionID string) {
	_ = s.Blob.Delete(ctx, storage.PackageKey(versionID))
	for _, f := range files {
		_ = s.Blob.Delete(ctx, storage.FileKey(versionID, f.Path))
	}
}

func (s *Server) handlePublishVersion(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ExpectedSnapshot json.RawMessage `json:"expectedSnapshot"`
	}
	if r.Body != nil && r.Body != http.NoBody && r.ContentLength != 0 {
		if err := httpx.DecodeJSON(r, &req); err != nil {
			httpx.WriteError(w, r, err)
			return
		}
	}
	if err := checkSnapshotRequirement(r, req.ExpectedSnapshot, false); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if req.ExpectedSnapshot != nil {
		s.reviewedAction(w, r, actionTarget{WorkID: r.PathValue("workId"), VersionID: r.PathValue("versionId"), Action: "publish"}, req.ExpectedSnapshot, s.publishVersion)
		return
	}
	s.publishVersion(w, r)
}

func (s *Server) publishVersion(w http.ResponseWriter, r *http.Request) {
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
	// P1-01/P1-04：公开作品上的每次发版都对将公开版本执行完整法务+凭据扫描守卫。
	if version.Status == workstate.VersionReady && work.Visibility == workstate.VisibilityPublic {
		versions, verr := s.loadWorkVersions(r.Context(), work.ID)
		if verr != nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取版本失败"))
			return
		}
		if !s.guardPublicRelease(w, r, versions, version) {
			return
		}
	}
	// 幂等重放：已发布版本直接返回当前结果，不重复写 success 审计。
	if version.Status == workstate.VersionPublished {
		vv, _ := s.buildVersionView(r.Context(), actor, work, version, false)
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"version": vv, "defaultVersionId": work.DefaultVersionID, "latestVersionId": work.LatestVersionID,
			"operationId": httpx.OperationID(r.Context()),
			"outcome": domainOutcome("applied", map[string]any{
				"versionId": version.ID, "workId": work.ID, "status": "published", "idempotentReplay": true,
			}),
		})
		return
	}
	var defaultID, latestID *string
	defaultID, latestID, err = s.publishVersionTx(r.Context(), work, version)
	if err != nil {
		if ae := httpx.AsAPIError(err); ae.HTTPStatus < http.StatusInternalServerError {
			httpx.WriteError(w, r, ae)
			return
		}
		if isSerializationFailure(err) {
			httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "processing", "版本正在被并发修改，请重试"))
			return
		}
		s.logger.Error("发布版本失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "发布版本失败"))
		return
	}
	vv, _ := s.buildVersionView(r.Context(), actor, work, version, false)
	s.audit(r, "version.publish", "version", version.ID, "success", "", map[string]any{
		"workId": work.ID, "semver": version.Semver, "digest": version.Digest,
		"defaultVersionId": ptrValue(defaultID), "latestVersionId": ptrValue(latestID),
	})
	setOperationResult(r, map[string]any{"workId": work.ID, "versionId": version.ID, "status": "published"})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"version": vv, "defaultVersionId": defaultID, "latestVersionId": latestID,
		"operationId": httpx.OperationID(r.Context()),
		"outcome": domainOutcome("applied", map[string]any{
			"versionId": version.ID, "workId": work.ID, "status": "published",
		}),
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
	var defaultID, latestID *string
	defaultID, latestID, err = s.withdrawVersionTx(r.Context(), work, version)
	if err != nil {
		if ae := httpx.AsAPIError(err); ae.HTTPStatus < http.StatusInternalServerError {
			httpx.WriteError(w, r, ae)
			return
		}
		if isSerializationFailure(err) {
			httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "processing", "版本正在被并发修改，请重试"))
			return
		}
		s.logger.Error("撤回版本失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "撤回版本失败"))
		return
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
	if err := rejectUnknownFields(raw, "semver", "notes", "previewEntry", "prerelease", "license", "copyright",
		"sourceProvider", "sourceUrl", "sourceRef", "sourceCommit", "sourcePath",
		"sourceAuthor", "sourceVisibility", "sourceRetrievedAt"); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	args := []any{}
	ph := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	sets := []string{}
	changed := []string{}
	draftMetadata := false
	if _, ok := raw["semver"]; ok {
		draftMetadata = true
	}
	if _, ok := raw["notes"]; ok {
		draftMetadata = true
	}
	if _, ok := raw["previewEntry"]; ok {
		draftMetadata = true
	}
	if draftMetadata && version.Status != workstate.VersionReady {
		httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "work_published_immutable", "只有草稿版本可以修改版本号、说明或预览入口"))
		return
	}
	semverChanged := false
	if v, ok := raw["semver"]; ok {
		var rawSemver string
		if err := json.Unmarshal(v, &rawSemver); err != nil {
			httpx.WriteError(w, r, s.invalid("semver 必须是字符串"))
			return
		}
		normalized, nerr := semver.Normalize(strings.TrimSpace(rawSemver))
		if nerr != nil {
			httpx.WriteError(w, r, s.invalid("semver 格式不正确，例如 v1.2.0"))
			return
		}
		var existingID string
		qerr := s.Store.QueryRow(r.Context(),
			`select id from work_versions where work_id=$1 and lower(semver)=lower($2) and id<>$3`,
			work.ID, normalized, version.ID).Scan(&existingID)
		if qerr == nil {
			httpx.WriteError(w, r, s.conflict("version_conflict", "同一作品下该版本号已存在，不能覆盖已发布或已创建版本"))
			return
		}
		if !errors.Is(qerr, pgx.ErrNoRows) {
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "检查版本号失败"))
			return
		}
		version.Semver = normalized
		sets = append(sets, "semver = "+ph(normalized))
		changed = append(changed, "semver")
		semverChanged = true
	}
	if v, ok := raw["notes"]; ok {
		var notes string
		if err := json.Unmarshal(v, &notes); err != nil {
			httpx.WriteError(w, r, s.invalid("notes 必须是字符串"))
			return
		}
		if len([]rune(notes)) > 4000 {
			httpx.WriteError(w, r, s.invalid("版本说明不能超过 4000 个字符"))
			return
		}
		sets = append(sets, "notes = "+ph(notes))
		changed = append(changed, "notes")
	}
	if v, ok := raw["previewEntry"]; ok {
		var entry string
		if err := json.Unmarshal(v, &entry); err != nil {
			httpx.WriteError(w, r, s.invalid("previewEntry 必须是字符串"))
			return
		}
		entry = strings.TrimSpace(entry)
		if entry == "" {
			sets = append(sets, "preview_entry = NULL")
		} else {
			valid := false
			for _, f := range version.Files {
				if f.Path == entry {
					valid = true
					break
				}
			}
			if !valid {
				httpx.WriteError(w, r, httpx.ErrDetails(http.StatusBadRequest, "invalid_preview_entry",
					"预览入口必须是版本文件清单中的相对路径", map[string]any{"previewEntry": entry}))
				return
			}
			sets = append(sets, "preview_entry = "+ph(entry))
		}
		changed = append(changed, "previewEntry")
	}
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
	// 发布后 license/copyright/source 不可变（§4.2、契约 §10.3）；修正走 reissue。
	immutable := version.Status == workstate.VersionPublished || version.Status == workstate.VersionWithdrawn ||
		version.Status == workstate.VersionQuarantined
	if immutable && hasSourceFields(raw) {
		httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "work_published_immutable",
			"版本发布后不能修改来源，请使用修正版（reissue）"))
		return
	}
	if hasSourceFields(raw) {
		raw = withSourceDefaults(raw, version)
	}
	source, sourceErr := parseSourceJSON(raw)
	if sourceErr != nil {
		httpx.WriteError(w, r, sourceErr)
		return
	}
	if source != nil {
		applySourceInput(version, source, time.Now().UTC())
		sets = append(sets,
			"source_type = "+ph(version.SourceType),
			"source_label = "+ph(version.SourceLabel),
			"source_url = "+ph(version.SourceURL),
			"source_commit = "+ph(version.SourceCommit),
			"source_private = "+ph(version.SourcePrivate),
			"source_provider = "+ph(version.SourceProvider),
			"source_ref = "+ph(version.SourceRef),
			"source_path = "+ph(version.SourcePath),
			"source_author = "+ph(version.SourceAuthor),
			"source_retrieved_at = "+ph(version.SourceRetrievedAt))
		changed = append(changed, "source")
	}
	for _, field := range []string{"license", "copyright"} {
		v, ok := raw[field]
		if !ok {
			continue
		}
		if immutable {
			httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "work_published_immutable", "版本发布后不能修改 "+field))
			return
		}
		if field == "license" {
			// 作者手动确认协议：校验/规范化后以 licenseSource=user 落库，冲突证据保留在 legalDetection。
			var lic legaldoc.License
			if err := json.Unmarshal(v, &lic); err != nil {
				httpx.WriteError(w, r, httpx.Err(http.StatusBadRequest, "invalid_license", "license 必须是协议对象"))
				return
			}
			lic = legaldoc.NormalizeLicense(lic)
			if err := legaldoc.ValidateLicense(lic); err != nil {
				httpx.WriteError(w, r, httpx.Err(http.StatusBadRequest, "invalid_license", "协议字段不合法："+err.Error()))
				return
			}
			body, _ := json.Marshal(lic)
			sets = append(sets, "license = "+ph(body), "license_source = 'user'")
			changed = append(changed, "license", "licenseSource")
			continue
		}
		var cp legaldoc.Copyright
		if err := json.Unmarshal(v, &cp); err != nil {
			httpx.WriteError(w, r, s.invalid("copyright 必须是版权对象"))
			return
		}
		cp = legaldoc.NormalizeCopyright(cp)
		if err := legaldoc.ValidateCopyright(cp); err != nil {
			httpx.WriteError(w, r, s.invalid("版权字段不合法："+err.Error()))
			return
		}
		body, _ := json.Marshal(cp)
		sets = append(sets, "copyright = "+ph(body))
		changed = append(changed, "copyright")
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
		// 草稿改版本号后需要按新 SemVer 重建 manifest；tarball/dist 不变，只替换
		// manifest blob 与摘要。第二次 UPDATE 仍在同一事务内，触发器允许 ready→ready。
		if semverChanged && row.Status == workstate.VersionReady {
			if merr := s.regeneratePublishManifest(r.Context(), tx, work, row); merr != nil {
				return merr
			}
			var manifestSHA any
			if row.ManifestSHA256 != nil {
				manifestSHA = *row.ManifestSHA256
			}
			if _, merr := tx.Exec(r.Context(), `update work_versions set yaji_manifest=$2, manifest_sha256=$3 where id=$1`,
				row.ID, nullableJSON(row.Manifest), manifestSHA); merr != nil {
				return merr
			}
		}
		updated = row
		// 预发布标记影响 default 参与资格，发布中的版本变更后必须重算指针。
		if newPrerelease != nil && row.Status == workstate.VersionPublished {
			defaultID, latestID, uerr = recomputeVersionPointers(r.Context(), tx, work.ID)
		}
		return uerr
	})
	if err != nil {
		if ae := httpx.AsAPIError(err); ae.HTTPStatus < http.StatusInternalServerError {
			httpx.WriteError(w, r, ae)
			return
		}
		if db.IsUniqueViolation(err) {
			httpx.WriteError(w, r, s.conflict("version_conflict", "同一作品下该版本号已存在，不能覆盖已发布或已创建版本"))
			return
		}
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

// handleDeleteVersionDraft 删除 ready 草稿。已发布/撤回/隔离版本不可删除，
// 必须走撤回或修正版；删除与 blob 引用释放同事务，提交后清理旧存储键。
func (s *Server) handleDeleteVersionDraft(w http.ResponseWriter, r *http.Request) {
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
	if version.Status != workstate.VersionReady {
		httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "version_not_draft", "只有草稿版本可以删除"))
		return
	}
	released, missing := 0, 0
	err = s.Store.InTransaction(r.Context(), func(ctx context.Context) error {
		blobs := registry.NewBlobs(s.Blob, s.Store)
		rel, miss, rerr := blobs.ReleaseVersionReferences(ctx, s.Store, version)
		if rerr != nil {
			return rerr
		}
		released, missing = rel, miss
		tag, derr := s.Store.Exec(ctx, `delete from work_versions where id=$1 and work_id=$2 and status='ready'`, version.ID, work.ID)
		if derr != nil {
			return derr
		}
		if tag.RowsAffected() != 1 {
			return httpx.Err(http.StatusConflict, "invalid_state", "版本状态已变化，请刷新后重试")
		}
		return nil
	})
	if err != nil {
		if ae := httpx.AsAPIError(err); ae.HTTPStatus < http.StatusInternalServerError {
			httpx.WriteError(w, r, ae)
			return
		}
		s.logger.Error("删除草稿版本失败", "error", err, "workId", work.ID, "versionId", version.ID)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "删除草稿版本失败"))
		return
	}
	s.cleanupVersionObjects(context.Background(), version.Files, version.ID)
	if missing > 0 {
		s.logger.Warn("删除草稿时存在缺失/已归零的 blob 引用（已尽力释放）",
			"workId", work.ID, "versionId", version.ID, "released", released, "missing", missing)
	}
	s.audit(r, "version.delete_draft", "version", version.ID, "success", "", map[string]any{
		"workId": work.ID, "semver": version.Semver, "releasedBlobRefs": released, "missingBlobRefs": missing,
	})
	setOperationResult(r, map[string]any{"workId": work.ID, "versionId": version.ID, "status": "deleted"})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"deleted": true, "workId": work.ID, "versionId": version.ID,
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
	if !access.AllowsFork(work) {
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

	// Fork 按内容寻址读取源版本文件，再为新版本生成确定性 tarball（同内容自动去重）。
	forkFiles := make([]dist.File, 0, len(version.Files))
	for _, f := range version.Files {
		data, rerr := s.readVersionFileBlob(r.Context(), f)
		if rerr != nil {
			s.logger.Error("读取 Fork 源文件失败", "error", rerr, "versionId", version.ID, "path", f.Path)
			httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "源版本文件对象不可用"))
			return
		}
		forkFiles = append(forkFiles, dist.File{Path: f.Path, Data: data})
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
		// Fork 首版立即 published：slug 自创建即锁定，改 slug 返回 409 slug_locked。
		Slug: &slug, SlugLockedAt: &now,
		KindSource: work.KindSource, KindConfidence: work.KindConfidence,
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
		Requirements: version.Requirements, Relations: version.Relations, Manifest: manifest, Profile: version.Profile,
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
		// A-05：Fork 生成的新 slug 同样先锁 (owner,slug) 并复查墓碑/别名/作品占名，
		// 墓碑期内不得复用旧包名；冲突返回 409 + suggestions。
		if lerr := packages.LockNameClaimTx(r.Context(), tx, actor.User.ID, slug); lerr != nil {
			return lerr
		}
		claim, cerr := packages.CheckNameClaimTx(r.Context(), tx, actor.User.ID, slug, now)
		if cerr != nil {
			return cerr
		}
		if claim != nil && claim.Taken {
			return httpx.ErrDetails(http.StatusConflict, "slug_taken", "该 slug 已被占用", map[string]any{
				"suggestions": claim.Suggestions, "reason": claim.Reason, "releasableAt": claim.ReleasableAt,
			})
		}
		tagsJSON, _ := json.Marshal(newWork.Tags)
		_, err = tx.Exec(r.Context(), `insert into works(id,owner_id,title,kind,summary,visibility,allow_fork,featured,
				tags,cover,environment,network,forked_from_work_id,forked_from_version_id,revision,ever_public,
				published_at,created_at,updated_at,slug,slug_locked_at,kind_source,kind_confidence,doc_subtype,legal_defaults,
				moderation_state,issues_enabled,issues_visibility,allow_download,show_install_count)
			values($1,$2,$3,$4,$5,$6,$7,false,$8,$9,$10,$11,$12,$13,1,false,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27)`,
			newWork.ID, newWork.OwnerID, newWork.Title, newWork.Kind, newWork.Summary, newWork.Visibility, newWork.AllowFork,
			pgTextArray(tagsJSON), newWork.Cover, newWork.Environment, newWork.Network,
			newWork.ForkedFromWorkID, newWork.ForkedFromVersionID, newWork.PublishedAt, newWork.CreatedAt, newWork.UpdatedAt,
			newWork.Slug, newWork.SlugLockedAt, newWork.KindSource, newWork.KindConfidence, newWork.DocSubtype, newWork.LegalDefaults,
			newWork.ModerationState, newWork.IssuesEnabled, newWork.IssuesVisibility, newWork.AllowDownload, newWork.ShowInstallCount)
		_ = tagsJSON
		if err != nil {
			return err
		}
		_, err = tx.Exec(r.Context(), `insert into work_versions(id,work_id,semver,notes,status,digest,format_check,
			prerelease,license,license_source,copyright,legal_detection,source_type,source_label,source_private,preview_entry,
			files,requirements,relations,yaji_manifest,profile,created_at,published_at)
			values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23)`,
			newVersion.ID, newVersion.WorkID, newVersion.Semver, newVersion.Notes, newVersion.Status, newVersion.Digest,
			newVersion.FormatCheck, newVersion.Prerelease, newVersion.License, newVersion.LicenseSource,
			newVersion.Copyright, newVersion.LegalDetection, newVersion.SourceType, newVersion.SourceLabel, newVersion.SourcePrivate,
			newVersion.PreviewEntry,
			newVersion.FilesJSON, nullableJSON(newVersion.Requirements), newVersion.Relations,
			manifest, newVersion.Profile, newVersion.CreatedAt, newVersion.PublishedAt)
		if err != nil {
			return err
		}
		if perr := persistVersionPreviewPlan(r.Context(), tx, workKind(&newWork), &newVersion); perr != nil {
			return perr
		}
		// 新版本写入内容寻址 blobs 并回填 dist_*/manifest_sha256，再重算指针。
		svc := registry.New(s.Cfg, s.Store, s.Blob)
		if _, derr := svc.PersistVersionArtifacts(r.Context(), tx, &newWork, &newVersion, forkFiles); derr != nil {
			return derr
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
		if errors.Is(err, errForkUnavailable) {
			httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "not_found", "作品不存在"))
			return
		}
		s.logger.Error("创建 Fork 失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "创建 Fork 失败"))
		return
	}
	cards, _ := s.buildCards(r.Context(), actor, []model.Work{newWork})
	s.recordAnalytics(r, analytics.EventWorkFork, work.ID, version.ID, work.OwnerID, actor, "fork")
	s.audit(r, "work.fork", "work", newWork.ID, "success", "", map[string]any{"sourceWorkId": work.ID, "sourceVersionId": version.ID})
	setOperationResult(r, map[string]any{"workId": newWork.ID, "sourceWorkId": work.ID, "sourceVersionId": version.ID})
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{"work": cards[0], "operationId": httpx.OperationID(r.Context())})
}

var errForkUnavailable = errors.New("fork unavailable")

// findVersionByExactSemver 按完整规范化标识精确匹配版本（含 prerelease/build），
// 不做 SemVer 优先级兜底；多义（同规范标识多行、异常数据）或不存在一律 version_not_found。
func (s *Server) findVersionByExactSemver(ctx context.Context, workID, selector string) (*model.WorkVersion, error) {
	canonical, ok := semver.CanonicalExact(selector)
	if !ok {
		return nil, db.ErrNotFound
	}
	rows, err := db.All[model.WorkVersion](ctx, s.Store, `select * from work_versions where work_id=$1`, workID)
	if err != nil {
		return nil, err
	}
	var match *model.WorkVersion
	for i := range rows {
		candidate, cok := semver.CanonicalExact(rows[i].Semver)
		if !cok || candidate != canonical {
			continue
		}
		if match != nil {
			// 同规范标识多行属于脏数据：精确版不猜，按不存在处理。
			return nil, db.ErrNotFound
		}
		clone := rows[i]
		match = &clone
	}
	if match == nil {
		return nil, db.ErrNotFound
	}
	match.Decode()
	return match, nil
}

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
