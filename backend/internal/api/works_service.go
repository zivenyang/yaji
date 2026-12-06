package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"yaji/internal/analytics"
	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/legaldoc"
	"yaji/internal/model"
	"yaji/internal/policy"
	"yaji/internal/registry"
	"yaji/internal/semver"
	"yaji/internal/storage"
	"yaji/internal/typedetect"
	"yaji/internal/versionpipe"
	"yaji/internal/workstate"
)

var semverRe = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`)

// getWork 读取作品；不检查可见性。
func (s *Server) getWork(ctx context.Context, id string) (*model.Work, error) {
	w, err := db.One[model.Work](ctx, s.Store, `select * from works where id=$1`, id)
	if err != nil {
		if err == db.ErrNotFound {
			return nil, httpx.Err(http.StatusNotFound, "not_found", "作品不存在")
		}
		return nil, err
	}
	return w, nil
}

// getVersion 读取版本并解析文件清单。
func (s *Server) getVersion(ctx context.Context, id string) (*model.WorkVersion, error) {
	v, err := db.One[model.WorkVersion](ctx, s.Store, `select * from work_versions where id=$1`, id)
	if err != nil {
		if err == db.ErrNotFound {
			return nil, httpx.Err(http.StatusNotFound, "not_found", "版本不存在")
		}
		return nil, err
	}
	v.Decode()
	return v, nil
}

func (s *Server) getVersionInWork(ctx context.Context, workID, versionID string) (*model.WorkVersion, error) {
	v, err := db.One[model.WorkVersion](ctx, s.Store, `select * from work_versions where id=$1 and work_id=$2`, versionID, workID)
	if err != nil {
		if err == db.ErrNotFound {
			return nil, httpx.Err(http.StatusNotFound, "version_not_found", "版本不存在")
		}
		return nil, err
	}
	v.Decode()
	return v, nil
}

// ---------- P1 发布治理：workstate 适配与写守卫 ----------

// workstateViewer 是旧调用点的兼容适配；新代码只允许调用 policy.Evaluate。
func workstateViewer(actor *auth.Actor) workstate.Viewer {
	if actor == nil {
		return workstate.GuestViewer()
	}
	if actor.IsAdmin() {
		return workstate.AdminViewer(actor.User.ID)
	}
	return workstate.UserViewer(actor.User.ID)
}

// workProjection 把作品行投影为 workstate.Work（仅供选择算法等非授权路径使用）。
func workProjection(w *model.Work) workstate.Work {
	if w == nil {
		return workstate.Work{}
	}
	return workstate.Work{ID: w.ID, OwnerID: w.OwnerID, Visibility: w.Visibility,
		Archived: w.ArchivedAt != nil, ModerationState: w.ModerationState}
}

// versionProjection 把版本行投影为 workstate.VersionRef（仅供选择算法等非授权路径使用）。
func versionProjection(v *model.WorkVersion) workstate.VersionRef {
	if v == nil {
		return workstate.VersionRef{}
	}
	f := versionpipe.ExposureFactsFromVersion(v.Status, v.LicenseSource, v.LegalDetection, v.ScanFindings, v.ScanState)
	return workstate.VersionRef{ID: v.ID, WorkID: v.WorkID, Semver: v.Semver, Status: v.Status,
		Prerelease: v.Prerelease, PublishedAt: v.PublishedAt, LicenseSource: v.LicenseSource,
		LegalConflict: f.LegalConflict, LegalNeedsConfirmation: f.LegalNeedsConfirmation,
		LicenseConfidence: f.LicenseConfidence, ScanBlocked: f.ScanBlocked}
}

// policyViewer 把请求身份映射为策略内核视角（唯一授权入口）。
func policyViewer(actor *auth.Actor) policy.Viewer {
	if actor == nil {
		return policy.GuestViewer()
	}
	scopes := make([]string, 0, 4)
	for _, scope := range []string{auth.ScopeRead, auth.ScopeSocial, auth.ScopePublish, auth.ScopeFeedback, auth.ScopeAdmin} {
		if actor.HasScope(scope) {
			scopes = append(scopes, scope)
		}
	}
	if actor.IsAdmin() {
		return policy.AdminViewer(actor.User.ID, scopes)
	}
	return policy.UserViewer(actor.User.ID, scopes)
}

// policyWork 把作品行投影为策略事实。
func policyWork(w *model.Work) policy.WorkFacts {
	if w == nil {
		return policy.WorkFacts{}
	}
	return policy.WorkFactsFrom(w.ID, w.OwnerID, w.Visibility, w.ModerationState,
		w.ArchivedAt != nil, w.AllowDownload, w.AllowFork)
}

// policyVersion 把版本行投影为策略事实（法务/扫描由 versionpipe 唯一解析）。
func policyVersion(v *model.WorkVersion) policy.VersionFacts {
	if v == nil {
		return policy.VersionFacts{}
	}
	return policy.VersionFactsFrom(v.ID, v.Status, v.LicenseSource, v.LegalDetection,
		v.ScanFindings, v.ScanState, v.DistSHA256 != nil)
}

// writePolicyError 输出策略拒绝：状态码由 policy 给出，下架公开面按实例配置降级 404；
// 拒绝响应一律 private,no-store（缓存由 policy 结论决定，不在这里自行判断）。
func (s *Server) writePolicyError(w http.ResponseWriter, r *http.Request, d policy.Decision) {
	httpx.SetCache(w, string(d.Cache), d.Vary)
	status := d.HTTPStatus
	if d.ErrorCode == workstate.CodeWorkTakenDown && s.Cfg.TakedownPublicStatus == "404" {
		status = http.StatusNotFound
	}
	if d.Message == "" {
		d.Message = "请求不被允许"
	}
	httpx.WriteError(w, r, httpx.Err(status, d.ErrorCode, d.Message))
}

// requireReadableWork 校验作品读权限（policy 唯一授权）；成功时写入策略缓存头。
func (s *Server) requireReadableWork(w http.ResponseWriter, r *http.Request, actor *auth.Actor, work *model.Work) bool {
	d := policy.Evaluate(policyViewer(actor), policyWork(work), nil, policy.ActionReadMetadata)
	if !d.Allowed {
		s.writePolicyError(w, r, d)
		return false
	}
	httpx.SetCache(w, string(d.Cache), d.Vary)
	return true
}

// requireReadableVersion 校验版本读权限（固定版/列表共用 policy）。
func (s *Server) requireReadableVersion(w http.ResponseWriter, r *http.Request, actor *auth.Actor, work *model.Work, version *model.WorkVersion) bool {
	ver := policyVersion(version)
	d := policy.Evaluate(policyViewer(actor), policyWork(work), &ver, policy.ActionReadMetadata)
	if !d.Allowed {
		s.writePolicyError(w, r, d)
		return false
	}
	httpx.SetCache(w, string(d.Cache), d.Vary)
	return true
}

// canReadWork/ canReadVersion 是内部判定包装（policy 决策），不直接调用 workstate。
func canReadWork(actor *auth.Actor, w *model.Work) bool {
	return policy.EvaluateWork(policyViewer(actor), policyWork(w), policy.ActionReadMetadata).Allowed
}

func canReadVersion(actor *auth.Actor, w *model.Work, v *model.WorkVersion) bool {
	ver := policyVersion(v)
	return policy.EvaluateVersion(policyViewer(actor), policyWork(w), ver, policy.ActionReadMetadata).Allowed
}

// writeWorkstateError 输出旧调用点的 workstate 错误（新代码应走 writePolicyError）。
func (s *Server) writeWorkstateError(w http.ResponseWriter, r *http.Request, err *workstate.Error) {
	if err == nil {
		httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
		httpx.WriteError(w, r, s.notFound())
		return
	}
	status := err.HTTPStatus
	if err.Code == workstate.CodeWorkTakenDown && s.Cfg.TakedownPublicStatus == "404" {
		status = http.StatusNotFound
	}
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	httpx.WriteError(w, r, httpx.Err(status, err.Code, err.Message))
}

// guardWorkWrite 校验作品级写操作：先 policy 授权/生命周期，再 workstate 细粒度动作状态机。
func (s *Server) guardWorkWrite(w http.ResponseWriter, r *http.Request, actor *auth.Actor, work *model.Work, action workstate.Action) bool {
	viewer := policyViewer(actor)
	var d policy.Decision
	switch action {
	case workstate.ActionAdminTakedownWork, workstate.ActionAdminRestoreWork:
		d = policy.EvaluateAdminWrite(viewer, policyWork(work), nil, action)
	case workstate.ActionCreateIssue, workstate.ActionCommentIssue:
		// Issue/反馈是登录读者可执行的社交写动作，不是 owner-only 发布写。
		d = policy.Evaluate(viewer, policyWork(work), nil, policy.ActionWriteSocial)
		if d.Allowed {
			if err := workstate.GuardWorkAction(workProjection(work), action, workstateViewer(actor)); err != nil {
				// 归档/下架等状态错误必须原样透传（如 409 work_archived），不能降级成 owner-only 403。
				s.writeWorkstateError(w, r, err)
				return false
			}
		}
	default:
		d = policy.EvaluateDomainWorkWrite(viewer, policyWork(work), action)
	}
	if d.Allowed {
		return true
	}
	s.writePolicyError(w, r, d)
	return false
}

// guardVersionWrite 校验版本级写操作：policy 授权 + workstate 版本状态机。
func (s *Server) guardVersionWrite(w http.ResponseWriter, r *http.Request, actor *auth.Actor, work *model.Work, version *model.WorkVersion, action workstate.Action) bool {
	ver := policyVersion(version)
	viewer := policyViewer(actor)
	var d policy.Decision
	switch action {
	case workstate.ActionAdminQuarantineVersion, workstate.ActionAdminRestoreVersion:
		d = policy.EvaluateAdminWrite(viewer, policyWork(work), &ver, action)
	default:
		d = policy.EvaluateDomainVersionWrite(viewer, policyWork(work), ver, action)
	}
	if d.Allowed {
		return true
	}
	s.writePolicyError(w, r, d)
	return false
}

// requireWorkVisible 保留旧调用点语义：不可读统一 404，不泄露私有作品。
func (s *Server) requireWorkVisible(r *http.Request, w *model.Work) error {
	d := policy.Evaluate(policyViewer(s.actor(r)), policyWork(w), nil, policy.ActionReadMetadata)
	if d.Allowed {
		return nil
	}
	return httpx.Err(http.StatusNotFound, "not_found", "作品不存在")
}

// visibleVersion 返回作品的默认版本：已发布正式版中 SemVer 最高者，由服务端维护。
// 指针无效或指向非正式版时返回 nil，不回退到预发布/旧推荐字段（§3.3.5）。
func (s *Server) visibleVersion(ctx context.Context, w *model.Work, actor *auth.Actor) (*model.WorkVersion, error) {
	rows, err := db.All[model.WorkVersion](ctx, s.Store, `select * from work_versions where work_id=$1`, w.ID)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]*model.WorkVersion, len(rows))
	for i := range rows {
		rows[i].Decode()
		byID[rows[i].ID] = &rows[i]
	}
	work := workProjection(w)
	privileged := actor != nil && (actor.User.ID == w.OwnerID || actor.IsAdmin())
	// R-01：公开表示的默认指针若指向未确认/被阻断/撤回的旧版，不得公开暴露；
	// owner/admin 治理视图与私有作品 Studio 保留原始指针（响应 private,no-store）。
	if w.DefaultVersionID != nil {
		if v := byID[*w.DefaultVersionID]; v != nil && !v.Prerelease {
			if privileged || policy.ExposeVersion(policyWork(w), policyVersion(v)) {
				return v, nil
			}
		}
	}
	if privileged && !workstate.EffectiveState(work).IsPublicVisible() {
		// 私有作品没有公开受众，保持服务端指针语义供 Studio 使用。
		return nil, nil
	}
	sel := exposableSelection(w, rows)
	if sel.Default == nil {
		return nil, nil
	}
	if v := byID[sel.Default.ID]; v != nil {
		return v, nil
	}
	return nil, nil
}

// recomputeVersionPointers 在调用方事务内按 SemVer 全量重算 default/latest 指针（§3.3.5）。
//
// 必须先锁定作品行再读取版本，保证发布/撤回/隔离/改预发布标记并发时不会基于旧指针
// 增量更新（lead 裁决 d）；default 只考虑 prerelease=false 的已发布版本，
// latest 考虑全部已发布版本，二者都由 workstate.SelectVersions 一次性算出。
// 返回重算后的指针，供响应体带出 defaultVersionId/latestVersionId。
func recomputeVersionPointers(ctx context.Context, q db.Queryer, workID string) (defaultID, latestID *string, err error) {
	var locked string
	if err = q.QueryRow(ctx, `select id from works where id=$1 for update`, workID).Scan(&locked); err != nil {
		return nil, nil, err
	}
	rows, err := db.All[model.WorkVersion](ctx, q,
		`select id,work_id,semver,status,prerelease,published_at from work_versions where work_id=$1`, workID)
	if err != nil {
		return nil, nil, err
	}
	refs := make([]workstate.VersionRef, 0, len(rows))
	for i := range rows {
		refs = append(refs, versionProjection(&rows[i]))
	}
	sel := workstate.SelectVersions(refs)
	var defaultArg, latestArg any
	if sel.Default != nil {
		id := sel.Default.ID
		defaultID = &id
		defaultArg = id
	}
	if sel.Latest != nil {
		id := sel.Latest.ID
		latestID = &id
		latestArg = id
	}
	if _, err = q.Exec(ctx, `update works set default_version_id=$2, latest_version_id=$3,
		revision=revision+1, updated_at=now() where id=$1`, workID, defaultArg, latestArg); err != nil {
		return nil, nil, err
	}
	return defaultID, latestID, nil
}

// versionRefs 批量投影版本为 workstate.VersionRef，供指针选择与版本列表复用。
func versionRefs(versions []model.WorkVersion) []workstate.VersionRef {
	refs := make([]workstate.VersionRef, 0, len(versions))
	for i := range versions {
		refs = append(refs, versionProjection(&versions[i]))
	}
	return refs
}

// ptrValue 返回字符串指针的值；nil 返回空串，仅用于审计/日志元数据。
func ptrValue(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// validateLegalJSONObject 校验版本级 license/copyright 的 JSON 对象形状（深度校验由 legaldoc 接线）。
func validateLegalJSONObject(raw json.RawMessage, field string, maxBytes int) (json.RawMessage, error) {
	if len(raw) > maxBytes {
		return nil, httpx.Err(http.StatusBadRequest, "invalid", field+" 字段过大")
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, httpx.Err(http.StatusBadRequest, "invalid", field+" 必须是 JSON 对象")
	}
	return raw, nil
}

// parsePrereleaseFlag 解析预发布标记：省略时按 SemVer 后缀推导，显式传值时以作者为准（§3.3.5）。
func parsePrereleaseFlag(raw, normalizedSemver string) (bool, error) {
	derived := false
	if v, err := semver.Parse(normalizedSemver); err == nil {
		derived = v.IsPrerelease()
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return derived, nil
	}
	return strconv.ParseBool(raw)
}

// parseLegalObjectForm 校验 multipart 中传入的 JSON 对象字段（license/copyright）。
func parseLegalObjectForm(raw, field string, maxBytes int) (json.RawMessage, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return nil, nil
	}
	if len(raw) > maxBytes {
		return nil, httpx.Err(http.StatusBadRequest, "invalid", field+" 字段过大")
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return nil, httpx.Err(http.StatusBadRequest, "invalid", field+" 必须是 JSON 对象")
	}
	return json.RawMessage(raw), nil
}

// versionLegalInput 取得新版本的协议声明：作者显式传入优先，否则继承作品级 legalDefaults。
// 结构化协议/版权的深度校验由 legaldoc 包接线（lead 裁决 5），这里只保证形状合法。
func (s *Server) versionLegalInput(r *http.Request, work *model.Work, field string) (json.RawMessage, string, error) {
	raw, err := parseLegalObjectForm(r.FormValue(field), field, 16<<10)
	if err != nil {
		return nil, "", err
	}
	if raw != nil {
		return raw, "user", nil
	}
	if len(work.LegalDefaults) > 0 {
		var defs struct {
			License   json.RawMessage `json:"license"`
			Copyright json.RawMessage `json:"copyright"`
		}
		if err := json.Unmarshal(work.LegalDefaults, &defs); err == nil {
			if field == "license" && len(defs.License) > 0 {
				return defs.License, "default", nil
			}
			if field == "copyright" && len(defs.Copyright) > 0 {
				return defs.Copyright, "default", nil
			}
		}
	}
	if field == "license" {
		return json.RawMessage(`{"kind":"unspecified"}`), "legacy", nil
	}
	return json.RawMessage("{}"), "legacy", nil
}

// sortVersionsSemverDesc 按 SemVer 优先级降序排列版本，同优先级按 published_at/id 兜底（§3.3.5）。
// suggestNextSemver 为作品计算下一个可用版本号（规范 SemVer，不含前导 v）。
//
// 规则（设计 §4.3 / §6.5）：
//   - 基准优先取已发布正式版；没有正式版取已发布版本；再没有取全部版本；
//   - 基准为预发布且没有正式版时，先建议同核心版本的正式版；
//   - 否则 patch+1；候选被任何版本（含草稿）占用时继续 patch+1；
//   - 完全没有版本时返回 1.0.0。
//
// 只用于 owner 的「创建版本」预填；调用方不得把它当作已发布版本事实。
func suggestNextSemver(versions []model.WorkVersion) string {
	existing := map[string]bool{}
	var highestStable, highestPublished, highestAny *semver.Version
	maxVersion := func(current *semver.Version, v semver.Version) *semver.Version {
		if current == nil || semver.Compare(v, *current) > 0 {
			copy := v
			return &copy
		}
		return current
	}
	for i := range versions {
		v, err := semver.Parse(versions[i].Semver)
		if err != nil {
			continue
		}
		existing[strings.ToLower(v.String())] = true
		highestAny = maxVersion(highestAny, v)
		if versions[i].Status == workstate.VersionPublished {
			highestPublished = maxVersion(highestPublished, v)
			if !v.IsPrerelease() {
				highestStable = maxVersion(highestStable, v)
			}
		}
	}
	if highestAny == nil {
		return "1.0.0"
	}
	var candidate semver.Version
	switch {
	case highestStable != nil:
		candidate = semver.Version{Major: highestStable.Major, Minor: highestStable.Minor, Patch: highestStable.Patch + 1}
	case highestPublished != nil && highestPublished.IsPrerelease():
		// 只有预发布：优先建议同核心正式版，便于把 rc 收敛为正式版。
		candidate = semver.Version{Major: highestPublished.Major, Minor: highestPublished.Minor, Patch: highestPublished.Patch}
	case highestPublished != nil:
		candidate = semver.Version{Major: highestPublished.Major, Minor: highestPublished.Minor, Patch: highestPublished.Patch + 1}
	default:
		candidate = semver.Version{Major: highestAny.Major, Minor: highestAny.Minor, Patch: highestAny.Patch + 1}
	}
	for existing[strings.ToLower(candidate.String())] {
		candidate.Patch++
	}
	return candidate.String()
}

func sortVersionsSemverDesc(versions []model.WorkVersion) {
	keys := make([]semver.Ref, len(versions))
	order := make([]int, len(versions))
	for i := range versions {
		keys[i] = semver.Ref{Version: versions[i].Semver, PublishedAt: versions[i].PublishedAt, ID: versions[i].ID}
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return semver.LessRef(keys[order[a]], keys[order[b]]) })
	sorted := make([]model.WorkVersion, len(versions))
	for i, idx := range order {
		sorted[i] = versions[idx]
	}
	copy(versions, sorted)
}

type cardOwner struct {
	ID          string `db:"id"`
	Username    string `db:"username"`
	DisplayName string `db:"display_name"`
}

type cardVersion struct {
	ID             string          `db:"id"`
	WorkID         string          `db:"work_id"`
	Status         string          `db:"status"`
	Semver         string          `db:"semver"`
	Prerelease     bool            `db:"prerelease"`
	PublishedAt    *time.Time      `db:"published_at"`
	PreviewEntry   *string         `db:"preview_entry"`
	License        json.RawMessage `db:"license"`
	Copyright      json.RawMessage `db:"copyright"`
	LicenseSource  string          `db:"license_source"`
	LegalDetection json.RawMessage `db:"legal_detection"`
	ScanState      string          `db:"scan_state"`
	ScanFindings   json.RawMessage `db:"scan_findings"`
}

type cardForkSrc struct {
	ID      string `db:"id"`
	Title   string `db:"title"`
	OwnerID string `db:"owner_id"`
}

type likeCountRow struct {
	WorkID string `db:"work_id"`
	Count  int64  `db:"count"`
}

// buildCards 批量补全 WorkCard 所需关联数据，避免发现流对每个作品逐条查询。
//
// TODO(p1): 作品卡仍保留 likes/liked/bookmarked 旧字段以兼容现有 Web；
// P1-15 改为作品级收藏并统一到 stats 后由 backend-publish 清理。
func (s *Server) buildCards(ctx context.Context, actor *auth.Actor, works []model.Work) ([]model.WorkCard, error) {
	out := make([]model.WorkCard, 0, len(works))
	if len(works) == 0 {
		return out, nil
	}
	ownerIDs := make([]string, 0, len(works))
	versionIDs := make([]string, 0, len(works)*2)
	workIDs := make([]string, 0, len(works))
	forkIDs := make([]string, 0, len(works))
	versionSet := map[string]bool{}
	for _, w := range works {
		ownerIDs = append(ownerIDs, w.OwnerID)
		workIDs = append(workIDs, w.ID)
		for _, id := range []*string{w.DefaultVersionID, w.LatestVersionID} {
			if id != nil && !versionSet[*id] {
				versionIDs = append(versionIDs, *id)
				versionSet[*id] = true
			}
		}
		if w.ForkedFromWorkID != nil {
			forkIDs = append(forkIDs, *w.ForkedFromWorkID)
		}
	}
	// P2：作品卡 Issues openCount。匿名/非 owner 只计 effective public 的 open Issue；
	// owner 额外计本作品的内部 open Issue（owner 视角恒 private,no-store）。
	openByWork := map[string]openIssueCount{}
	if rows, err := db.All[openIssueCount](ctx, s.Store, `select i.work_id,
			count(*) filter (where i.visibility='public' and w.visibility='public'
				and w.issues_enabled and w.issues_visibility='public'
				and w.moderation_state <> 'taken_down') as public_open,
			count(*) as owner_open
		from issues i join works w on w.id=i.work_id
		where i.work_id = any($1) and i.state='open' and i.deleted_at is null and i.hidden_at is null
		group by i.work_id`, uniq(workIDs)); err == nil {
		for _, r := range rows {
			openByWork[r.WorkID] = r
		}
	}
	owners := map[string]cardOwner{}
	if rows, err := db.All[cardOwner](ctx, s.Store, `select id,username,display_name from users where id = any($1)`, uniq(ownerIDs)); err == nil {
		for _, r := range rows {
			owners[r.ID] = r
		}
	}
	versions := map[string]cardVersion{}
	if len(versionIDs) > 0 {
		if rows, err := db.All[cardVersion](ctx, s.Store, `select id,work_id,status,semver,prerelease,published_at,preview_entry,
			license,copyright,license_source,legal_detection,scan_state,scan_findings from work_versions where id = any($1)`, versionIDs); err == nil {
			for _, r := range rows {
				versions[r.ID] = r
			}
		}
	}
	// R-01：卡片的 default/latest/协议/预览必须来自“可公开暴露”的版本集合，
	// 不得仅凭 DB 指针把未确认法务或被扫描阻断的版本暴露给匿名/社区。
	publishedByWork := map[string][]cardVersion{}
	if rows, err := db.All[cardVersion](ctx, s.Store, `select id,work_id,status,semver,prerelease,published_at,preview_entry,
		license,copyright,license_source,legal_detection,scan_state,scan_findings
		from work_versions where work_id = any($1) and status='published'`, workIDs); err == nil {
		for _, r := range rows {
			publishedByWork[r.WorkID] = append(publishedByWork[r.WorkID], r)
		}
	}
	draftCounts := map[string]int64{}
	if actor != nil {
		if rows, err := db.All[likeCountRow](ctx, s.Store, `select work_id, count(*) as count
			from work_versions where work_id = any($1) and status='ready' group by work_id`, workIDs); err == nil {
			for _, r := range rows {
				draftCounts[r.WorkID] = r.Count
			}
		}
	}
	likes := map[string]int64{}
	if rows, err := db.All[likeCountRow](ctx, s.Store, `select work_id, count(*) as count from likes where work_id = any($1) group by work_id`, workIDs); err == nil {
		for _, r := range rows {
			likes[r.WorkID] = r.Count
		}
	}
	bookmarkCounts := map[string]int64{}
	if rows, err := db.All[likeCountRow](ctx, s.Store, `select work_id, count(*) as count from bookmarks where work_id = any($1) group by work_id`, workIDs); err == nil {
		for _, r := range rows {
			bookmarkCounts[r.WorkID] = r.Count
		}
	}
	forkCounts := map[string]int64{}
	if len(workIDs) > 0 {
		if rows, err := db.All[likeCountRow](ctx, s.Store, `select forked_from_work_id as work_id, count(*) as count
			from works where forked_from_work_id = any($1) group by forked_from_work_id`, workIDs); err == nil {
			for _, r := range rows {
				forkCounts[r.WorkID] = r.Count
			}
		}
	}
	openAppeals := map[string]bool{}
	if len(workIDs) > 0 {
		if rows, err := db.All[struct {
			WorkID string `db:"work_id"`
		}](ctx, s.Store, `select distinct work_id from work_appeals where work_id = any($1) and status='open'`, workIDs); err == nil {
			for _, r := range rows {
				openAppeals[r.WorkID] = true
			}
		}
	}
	liked := map[string]bool{}
	bookmarked := map[string]bool{}
	if actor != nil {
		if rows, err := db.All[struct {
			WorkID string `db:"work_id"`
		}](ctx, s.Store, `select work_id from likes where user_id=$1 and work_id = any($2)`, actor.User.ID, workIDs); err == nil {
			for _, r := range rows {
				liked[r.WorkID] = true
			}
		}
		if rows, err := db.All[struct {
			WorkID string `db:"work_id"`
		}](ctx, s.Store, `select work_id from bookmarks where user_id=$1 and work_id = any($2)`, actor.User.ID, workIDs); err == nil {
			for _, r := range rows {
				bookmarked[r.WorkID] = true
			}
		}
	}
	forked := map[string]cardForkSrc{}
	if len(forkIDs) > 0 {
		if rows, err := db.All[cardForkSrc](ctx, s.Store, `select id,title,owner_id from works where id = any($1)`, uniq(forkIDs)); err == nil {
			forkOwnerIDs := []string{}
			for _, r := range rows {
				forked[r.ID] = r
				forkOwnerIDs = append(forkOwnerIDs, r.OwnerID)
			}
			if len(forkOwnerIDs) > 0 {
				if orows, err := db.All[cardOwner](ctx, s.Store, `select id,username,display_name from users where id = any($1)`, uniq(forkOwnerIDs)); err == nil {
					for _, or := range orows {
						owners[or.ID] = or
					}
				}
			}
		}
	}
	for _, w := range works {
		owner := owners[w.OwnerID]
		card := model.WorkCard{
			ID: w.ID, PackageName: packageName(owner.Username, w.Slug), Title: w.Title,
			Kind: w.Kind, KindStatus: w.KindStatus(), KindSource: w.KindSource,
			KindConfidence: w.KindConfidence, DocSubtype: w.DocSubtype,
			Summary:    w.Summary,
			Owner:      model.UserRef{ID: w.OwnerID, DisplayName: owner.DisplayName},
			Visibility: w.Visibility, State: workState(&w), AllowFork: w.AllowFork, Featured: w.Featured,
			DefaultVersionID: w.DefaultVersionID,
			Issues: model.WorkIssuesView{
				Enabled: w.IssuesEnabled, Visibility: w.IssuesVisibility,
				OpenCount: issueOpenCount(w, actor, openByWork),
			},
			Tags: w.Tags, Cover: w.Cover, CoverURL: coverURLFor(&w), Environment: w.Environment, Network: w.Network,
			PublishedAt: w.PublishedAt, Archived: w.ArchivedAt != nil, ArchivedAt: w.ArchivedAt,
			Moderation:    model.WorkModerationView{State: w.ModerationState},
			AllowDownload: w.AllowDownload, ShowInstallCount: w.ShowInstallCount,
			Likes: likes[w.ID], Liked: liked[w.ID], Bookmarked: bookmarked[w.ID],
			Stats: model.WorkStatsView{
				Installs: w.InstallCount, Likes: likes[w.ID],
				Bookmarks: bookmarkCounts[w.ID], Forks: forkCounts[w.ID],
			},
		}
		// 安装量按作品设置对非作者/管理员隐藏（契约 §10.2：统计可关闭）。
		if !w.ShowInstallCount && (actor == nil || (actor.User.ID != w.OwnerID && !actor.IsAdmin())) {
			card.Stats.Installs = 0
		}
		if card.Tags == nil {
			card.Tags = []string{}
		}
		if actor != nil && actor.User.ID == w.OwnerID {
			card.DraftVersionCount = int(draftCounts[w.ID])
		}
		if actor != nil && (actor.User.ID == w.OwnerID || actor.IsAdmin()) {
			views := w.ViewCount
			card.Stats.Views = &views
		}
		// TODO(p1): 收藏数/Fork 数聚合与 30 分钟浏览去重由 P1-05 统计服务接线，当前保持 0。
		// R-01：default/latest 只能解析到可公开暴露的版本；不合格旧版不得出现在卡片。
		refs := make([]workstate.VersionRef, 0, len(publishedByWork[w.ID]))
		for i := range publishedByWork[w.ID] {
			r := &publishedByWork[w.ID][i]
			refs = append(refs, cardVersionRef(r))
		}
		var sel workstate.Selection
		if workstate.EffectiveState(workProjection(&w)).IsPublicVisible() {
			sel = exposableCardSelection(&w, publishedByWork[w.ID])
		} else {
			// 私有/下架作品没有公开受众（读取已由作品守卫限制），保留服务端指针语义，
			// 避免 owner Studio 看不到 default/latest；响应仍 private,no-store（R-02）。
			sel = workstate.SelectVersions(refs)
		}
		card.DefaultVersionID = nil
		card.LatestVersion = nil
		if sel.Default != nil {
			if dv, ok := versions[sel.Default.ID]; ok {
				card.DefaultVersionID = &dv.ID
				card.License = dv.License
				card.Copyright = dv.Copyright
				card.LicenseSource = dv.LicenseSource
				if card.LicenseSource == "" {
					card.LicenseSource = "legacy"
				}
				card.LicenseConflict = legalDetectionConflict(dv.LegalDetection)
				card.PreviewAvailable = dv.PreviewEntry != nil && *dv.PreviewEntry != ""
			}
		}
		if sel.Latest != nil {
			card.LatestVersion = &model.LatestVersionView{ID: sel.Latest.ID, Semver: sel.Latest.Semver, Prerelease: sel.Latest.Prerelease}
		}
		if w.ForkedFromWorkID != nil && w.ForkedFromVersionID != nil {
			if src, ok := forked[*w.ForkedFromWorkID]; ok {
				card.ForkedFrom = &model.ForkedFromView{
					WorkID: src.ID, VersionID: *w.ForkedFromVersionID, Title: src.Title, Author: owners[src.OwnerID].DisplayName,
				}
			}
		}
		isOwner := actor != nil && actor.User.ID == w.OwnerID
		state := workstate.EffectiveState(workProjection(&w))
		writable := isOwner && !state.IsReadOnly()
		// 预发布版本也可 Fork/固定链接（§3.3.5）：只要存在任意已发布版本即可，不要求有正式版。
		canFork := actor != nil && w.Visibility == workstate.VisibilityPublic && w.AllowFork &&
			!state.IsTakenDown() && card.LatestVersion != nil
		card.Capabilities = model.Capabilities{
			CanFork:         canFork,
			CanEdit:         writable,
			CanPublish:      writable,
			CanArchive:      writable,
			CanManageIssues: writable,
			// 申诉入口：所有者 + 已下架 + 尚无待处理申诉（批量查询避免 N+1）。
			CanAppeal: isOwner && state.IsTakenDown() && !openAppeals[w.ID],
		}
		out = append(out, card)
	}
	return out, nil
}

// cardVersionRef 把卡片用的轻量版本投影为 workstate.VersionRef（R-01 暴露资格）。
func cardVersionRef(v *cardVersion) workstate.VersionRef {
	ref := workstate.VersionRef{
		ID: v.ID, WorkID: v.WorkID, Semver: v.Semver, Status: v.Status,
		Prerelease: v.Prerelease, PublishedAt: v.PublishedAt, LicenseSource: v.LicenseSource,
	}
	facts := versionpipe.ExposureFactsFromVersion(v.Status, v.LicenseSource, v.LegalDetection, v.ScanFindings, v.ScanState)
	ref.LegalConflict = facts.LegalConflict
	ref.LegalNeedsConfirmation = facts.LegalNeedsConfirmation
	ref.LicenseConfidence = facts.LicenseConfidence
	ref.ScanBlocked = facts.ScanBlocked
	return ref
}

// exposableCardSelection 是卡片批量查询的暴露过滤版本选择（policy 授权）。
func exposableCardSelection(w *model.Work, cards []cardVersion) workstate.Selection {
	wf := policyWork(w)
	refs := make([]workstate.VersionRef, 0, len(cards))
	for i := range cards {
		ref := cardVersionRef(&cards[i])
		if policy.ExposeVersion(wf, policyVersionFromRef(ref)) {
			refs = append(refs, ref)
		}
	}
	return workstate.SelectVersions(refs)
}

// policyVersionFromRef 把 workstate.VersionRef 映射回 policy.VersionFacts（仅包装，不复制规则）。
func policyVersionFromRef(ref workstate.VersionRef) policy.VersionFacts {
	return policy.VersionFacts{ID: ref.ID, Status: ref.Status, LicenseSource: ref.LicenseSource,
		LegalConflict: ref.LegalConflict, LegalNeeds: ref.LegalNeedsConfirmation,
		LicenseConfidence: ref.LicenseConfidence, ScanBlocked: ref.ScanBlocked}
}

// exposableSelection 在 policy 暴露资格过滤后的版本集合上重算 default/latest/@next。
// 排序算法复用 workstate.SelectVersions；授权/暴露判定只走 policy。
func exposableSelection(w *model.Work, versions []model.WorkVersion) workstate.Selection {
	wf := policyWork(w)
	eligible := make([]model.WorkVersion, 0, len(versions))
	for i := range versions {
		if policy.ExposeVersion(wf, policyVersion(&versions[i])) {
			eligible = append(eligible, versions[i])
		}
	}
	return workstate.SelectVersions(versionRefs(eligible))
}

// packageName 由 owner username + 作品 slug 组成对外包名（§5.1）；slug 回填完成前可能为空。
func packageName(username string, slug *string) string {
	if slug == nil || *slug == "" || username == "" {
		return ""
	}
	// 包名 owner 统一小写（artifact-registry §0.2：owner 大小写不敏感、存储小写）。
	return "@" + strings.ToLower(username) + "/" + *slug
}

// workState 返回 WorkCard.state 派生展示枚举：active|archived|taken_down（契约 §10.2）。
// 下架优先覆盖归档；三轴事实仍是 visibility、archivedAt、moderation.state。
func workState(w *model.Work) string {
	switch workstate.EffectiveState(workProjection(w)) {
	case workstate.StatePublicTakenDown, workstate.StatePrivateTakenDown:
		return "taken_down"
	case workstate.StatePublicArchived, workstate.StatePrivateArchived:
		return "archived"
	default:
		return "active"
	}
}

// kindValue 返回作品类型；pending 时返回空串，调用方按“未知类型”处理。
func kindValue(kind *string) string {
	if kind == nil {
		return ""
	}
	return *kind
}

// legalDetectionConflict 读取自动发现结果中的协议冲突标记。
func legalDetectionConflict(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var det struct {
		License struct {
			Conflict bool `json:"conflict"`
		} `json:"license"`
	}
	if err := json.Unmarshal(raw, &det); err != nil {
		return false
	}
	return det.License.Conflict
}

func uniq(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// buildVersionView 构造详情视图。includeText 为 true 时按上限读取文本文件内容。
func (s *Server) buildVersionView(ctx context.Context, actor *auth.Actor, w *model.Work, v *model.WorkVersion, includeText bool) (model.VersionView, error) {
	var req, deps, manifest, task any
	if len(v.Requirements) > 0 {
		_ = json.Unmarshal(v.Requirements, &req)
	}
	if len(v.Dependencies) > 0 {
		_ = json.Unmarshal(v.Dependencies, &deps)
	}
	if len(v.Manifest) > 0 {
		_ = json.Unmarshal(v.Manifest, &manifest)
	}
	if len(v.TaskSpec) > 0 {
		_ = json.Unmarshal(v.TaskSpec, &task)
	}
	if req == nil {
		req = []any{}
	}
	if deps == nil {
		deps = []any{}
	}
	if manifest == nil {
		manifest = map[string]any{}
	}
	files := make([]model.FileView, 0, len(v.Files))
	var textBudget int64 = 512 << 10
	for _, f := range v.Files {
		fv := model.FileView{Path: f.Path, Size: f.Size, SHA256: f.SHA256, ContentType: f.ContentType}
		if includeText && textBudget > 0 && f.Size <= 256<<10 && f.Size <= textBudget {
			if data, err := s.readVersionFileBlob(ctx, f); err == nil {
				fv.Text = string(data)
				textBudget -= int64(len(data))
			}
		}
		files = append(files, fv)
	}
	agent, _ := ctx.Value(agentToolContextKey{}).(bool)
	src := sourceView(actor, w, v, !agent)
	preview := model.VersionPreviewView{Kind: typedetect.PreviewKind(kindValue(w.Kind), ptrValue(w.DocSubtype)), EntryPath: v.PreviewEntry}
	if includeText {
		// 详情视图不直接发预览票据；Web 按需调用 preview-ticket。
	}
	view := model.VersionView{
		ID: v.ID, WorkID: v.WorkID, Semver: v.Semver, Notes: v.Notes, Status: v.Status,
		Prerelease: v.Prerelease, Digest: v.Digest, Dist: distView(v), FormatCheck: v.FormatCheck,
		License: v.License, LicenseSource: v.LicenseSource, Copyright: legaldoc.SanitizeCopyrightJSON(v.Copyright),
		LicenseConflict: legalDetectionConflict(v.LegalDetection),
		CreatedAt:       v.CreatedAt, PublishedAt: v.PublishedAt, WithdrawnAt: v.WithdrawnAt,
		Source: src, LicenseConfirmation: v.LicenseConfirmation,
		LicenseConfirmationRequired: v.LicenseConfirmationRequired, SupersedesVersionID: v.SupersedesVersionID,
		Preview: preview, Files: files, Requirements: req, Dependencies: deps,
		YajiManifest: manifest, TaskSpec: task, Evidence: s.loadEvidence(ctx, v.ID),
	}
	// legalDetection 只对所有者/Agent 返回；管理员预览不计入统计，但仍可按治理需要查看证据。
	if agent || (actor != nil && (actor.User.ID == w.OwnerID || actor.IsAdmin())) {
		view.LegalDetection = v.LegalDetection
	}
	return view, nil
}

// ---------- P1 统计埋点（失败不阻断主流程，§3.8） ----------

// sameOriginRequest 判断详情请求的 Origin/Referer 是否与实例同源。
// 只用于统计判定，不作为鉴权依据。
func sameOriginRequest(r *http.Request, publicOrigin string) bool {
	if r == nil {
		return false
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		origin = strings.TrimSpace(r.Header.Get("Referer"))
	}
	if origin == "" || publicOrigin == "" {
		return false
	}
	target, err := url.Parse(publicOrigin)
	if err != nil {
		return false
	}
	ref, err := url.Parse(origin)
	if err != nil || ref.Host == "" {
		return false
	}
	return strings.EqualFold(ref.Scheme, target.Scheme) && strings.EqualFold(ref.Host, target.Host)
}

// analyticsEvent 构造一次统计事件；IP/UA 只在内存参与 visitor key 计算，不写库。
func (s *Server) analyticsEvent(r *http.Request, eventType, workID, versionID, ownerID string, actor *auth.Actor, source string) analytics.Event {
	// P3 来源：浏览事件只存分类/域名（feed/search/user/direct/external:<domain>），
	// 不存 Referer 路径/query/完整 URL。下载/预览/Fork 保留各自短值。
	//
	// SPA 详情页的 API 请求 Referer 可能是详情页自身（pushState 之后才渲染），
	// 因此 Web 详情入口可传只含短分类的 X-Yaji-Referrer-Source；服务端仍做白名单
	// 校验（该头只影响统计，不作为权限依据，可伪造但只能刷自己的浏览数）。
	if eventType == analytics.EventWorkView {
		source = analytics.ClassifyReferrer(r.Referer(), s.Cfg.PublicOrigin)
		if hint := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Yaji-Referrer-Source"))); hint != "" && analytics.IsValidReferrerSource(hint) {
			source = hint
		}
	}
	ev := analytics.Event{
		Type: eventType, WorkID: workID, VersionID: versionID, OwnerID: ownerID,
		IP: s.realClientIP(r), UserAgent: r.UserAgent(), Method: r.Method,
		Purpose: r.Header.Get("Sec-Purpose") + " " + r.Header.Get("Purpose"),
		Surface: r.Header.Get("X-Yaji-Surface"), SameOrigin: sameOriginRequest(r, s.Cfg.PublicOrigin),
		Source: source,
	}
	if actor != nil {
		ev.ActorID = actor.User.ID
		ev.ActorAdmin = actor.IsAdmin()
	}
	return ev
}

// recordAnalytics 记录统计事件；失败只记日志，不阻断主流程。
func (s *Server) recordAnalytics(r *http.Request, eventType, workID, versionID, ownerID string, actor *auth.Actor, source string) {
	// 单元测试/无统计依赖的 handler 可能不注入 Store/Cfg；统计不能因此阻断主流程或 panic。
	if s.Store == nil || s.Cfg == nil {
		return
	}
	ev := s.analyticsEvent(r, eventType, workID, versionID, ownerID, actor, source)
	analytics.SafeRecord(r.Context(), s.Store, s.Cfg.SessionSecret, ev, s.logger)
}

// recordDownloadInstallEvent 供 transfers 下载成功路径调用（同一 api 包）。
func (s *Server) recordDownloadInstallEvent(r *http.Request, work *model.Work, version *model.WorkVersion, actor *auth.Actor) {
	if work == nil || version == nil {
		return
	}
	s.recordAnalytics(r, analytics.EventVersionInstall, work.ID, version.ID, work.OwnerID, actor, "download")
}

// readVersionFileBlob 读取版本文件正文：P1 分发文件存于内容寻址 blobs，按文件 sha256 读取。
// 旧版本（迁移前）没有文件 sha256 时返回 storage.ErrNotFound，由调用方降级处理。
func (s *Server) readVersionFileBlob(ctx context.Context, meta model.FileMeta) ([]byte, error) {
	if meta.SHA256 == "" {
		return nil, storage.ErrNotFound
	}
	blobs := registry.NewBlobs(s.Blob, s.Store)
	return blobs.Get(ctx, meta.SHA256)
}

// distView 把版本 tarball 摘要转成对外视图；尚未生成确定性 tarball 时为 nil。
func distView(v *model.WorkVersion) *model.DistView {
	if v == nil || v.DistSHA256 == nil || *v.DistSHA256 == "" {
		return nil
	}
	size := int64(0)
	if v.DistSize != nil {
		size = *v.DistSize
	}
	return &model.DistView{SHA256: *v.DistSHA256, Size: size, Format: v.DistFormat}
}

// summarizeTags 校验并规范化标签。
func validateTags(tags []string) ([]string, error) {
	if len(tags) > 5 {
		return nil, httpx.Err(http.StatusBadRequest, "invalid", "标签最多 5 个")
	}
	out := make([]string, 0, len(tags))
	seen := map[string]bool{}
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if len([]rune(t)) > 20 {
			return nil, httpx.Err(http.StatusBadRequest, "invalid", "单个标签不能超过 20 个字符")
		}
		if seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out, nil
}

// defaultWorkDesign 根据类型返回封面与环境默认值。
func defaultWorkDesign(kind string) (cover, environment, network string) {
	switch kind {
	case "site":
		return "ridge", "offline", "本地静态资源"
	case "doc":
		return "atlas", "offline", "只读"
	case "prompt":
		return "letters", "client", "本地工作区"
	case "mcp":
		return "connector", "client", "按声明连接"
	case "plugin":
		return "spectrum", "client", "按声明安装"
	default:
		return "notes", "client", "本地工作区"
	}
}

// toVersionSummary 转换版本摘要；isDefault/isLatest 由作品指针判定（§5.1）。
func toVersionSummary(w *model.Work, v *model.WorkVersion) model.VersionSummary {
	return model.VersionSummary{
		ID: v.ID, WorkID: v.WorkID, Semver: v.Semver, Notes: v.Notes, Status: v.Status,
		Prerelease: v.Prerelease, Digest: v.Digest, Dist: distView(v),
		License: v.License, LicenseSource: v.LicenseSource, Copyright: legaldoc.SanitizeCopyrightJSON(v.Copyright),
		LicenseConflict:     legalDetectionConflict(v.LegalDetection),
		LicenseConfirmation: v.LicenseConfirmation, Source: v.PublicSourceMeta(),
		IsDefault: w != nil && w.DefaultVersionID != nil && *w.DefaultVersionID == v.ID,
		IsLatest:  w != nil && w.LatestVersionID != nil && *w.LatestVersionID == v.ID,
		CreatedAt: v.CreatedAt, PublishedAt: v.PublishedAt, WithdrawnAt: v.WithdrawnAt,
	}
}

// listWorkIDs 辅助测试/统计。
func listWorkIDs(works []model.Work) []string {
	out := make([]string, 0, len(works))
	for _, w := range works {
		out = append(out, w.ID)
	}
	return out
}

// requireWorkOwner 检查作品所有者。
func (s *Server) requireWorkOwner(r *http.Request, actor *auth.Actor, w *model.Work) error {
	if actor == nil || actor.User.ID != w.OwnerID {
		return httpx.Err(http.StatusForbidden, "forbidden", "只有作品所有者可以执行此操作")
	}
	return nil
}

// parseVersionSelector 接受 semver 或 ver_ ID。
func isVersionID(s string) bool { return strings.HasPrefix(s, "ver_") }

// normalizeMultipartFilename 只保留基础名并限制长度。
func normalizeMultipartFilename(name string) string {
	name = strings.TrimSpace(strings.ReplaceAll(name, "\\", "/"))
	name = path.Base(name)
	if len(name) > 200 {
		name = name[:200]
	}
	return name
}

// ensure upload stored key.
func uploadStorageKey(uploadID string) string { return storage.UploadKey(uploadID) }

// nullTimeString 仅用于日志/审计元数据，不用于 API 输出。
func timePtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC().Format(time.RFC3339)
}

// sortStrings 供确定输出。
func sortStrings(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

var _ = fmt.Sprintf
var _ = ids.New

// openIssueCount 是作品卡 Issues 计数的批量查询行。
type openIssueCount struct {
	WorkID     string `db:"work_id"`
	PublicOpen int64  `db:"public_open"`
	OwnerOpen  int64  `db:"owner_open"`
}

// issueOpenCount 返回 WorkCard 上对当前 actor 可见的 open Issue 数。
// 非 owner 只公开面计数；owner 含内部 Issue；两者都排除 hidden/soft-deleted。
func issueOpenCount(w model.Work, actor *auth.Actor, counts map[string]openIssueCount) int64 {
	c := counts[w.ID]
	if actor != nil && actor.User.ID == w.OwnerID {
		return c.OwnerOpen
	}
	return c.PublicOpen
}
