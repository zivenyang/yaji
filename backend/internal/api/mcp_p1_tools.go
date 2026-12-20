package api

// P1 新增 MCP 工具（task-23）：只新增定义与 dispatch，不改 mcp_backend.go。
// agent-7 在 task-15 中负责：
//   - Tools() append s.P1Tools()；
//   - dispatchTool 在 switch 前先调用 s.DispatchP1Tool(...)，handled=true 时直接返回；
//   - toolNextSteps/toolStatus 的 default 分支接入 P1ToolNextSteps/P1ToolStatus；
//   - errorNextSteps 的 default 分支接入 P1ErrorNextSteps。
//
// 所有工具把参数映射到与 Web/HTTP 完全相同的业务端点（internalCall），
// 因此权限、校验、审计、错误码与 HTTP 一致；路由未注册时保持真实 404，
// 不伪造成功（task-14 注册后自然可用）。

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"yaji/internal/auth"
	"yaji/internal/httpx"
	"yaji/internal/mcp"
)

// P1Tools 返回 P1 新增 MCP 工具的定义（docs/api-contract.md §10.9）。
func (s *Server) P1Tools() []mcp.Tool {
	t := func(name, desc, scope string, schema map[string]any) mcp.Tool {
		return mcp.Tool{Name: name, Description: desc, Scope: scope, InputSchema: schema}
	}
	boolProp := func(desc string) map[string]any { return map[string]any{"type": "boolean", "description": desc} }
	licenseProp := map[string]any{"type": "object", "description": "SPDX/自定义协议声明对象（kind/id/name/url/file/text）"}
	copyrightProp := map[string]any{"type": "object", "description": "版权声明对象（holder/years/notice/files）"}
	takedownCategory := map[string]any{
		"type":        "string",
		"enum":        []string{"illegal", "malware", "security", "privacy", "harassment", "hate", "spam", "copyright", "impersonation", "other"},
		"description": "下架分类",
	}
	return []mcp.Tool{
		// ---- yaji:read ----
		queryTool("yaji_get_package", "按 @owner/slug 读取 packument：owner/visibility/archived/moderation/distTags/defaultVersionId/latestVersion/versions/license/copyright；不泄露私有来源。", auth.ScopeRead, objSchema(map[string]any{
			"owner": strSchema("owner（username，大小写不敏感）"),
			"slug":  strSchema("包 slug"),
		}, "owner", "slug")),
		queryTool("yaji_resolve_package", "解析包引用为固定版本并返回公开下载描述：versionOrTag 接受 latest/next/精确 SemVer；object.download.status=available 时用 url/sha256/size 匿名下载并校验，不再需要下载票据。no_stable_version/no_prerelease/version_not_found 返回真实错误，不回退预发布。", auth.ScopeRead, objSchema(map[string]any{
			"owner":        strSchema("owner（username）"),
			"slug":         strSchema("包 slug"),
			"versionOrTag": strSchema("latest|next|精确 SemVer（可带 v 前缀）"),
		}, "owner", "slug", "versionOrTag")),
		queryTool("yaji_list_licenses", "列出服务端内置的 SPDX/CC 协议（id/name/url/hasText），离线数据，不返回协议正文。", auth.ScopeRead, objSchema(map[string]any{})),
		queryTool("yaji_get_work_stats", "读取作品公开聚合统计：likes/bookmarks/forks/comments/installs/views/installCountVisible；views 为公开聚合，不返回访客明细。", auth.ScopeRead, objSchema(map[string]any{
			"workId": strSchema("作品 ID"),
		}, "workId")),
		queryTool("yaji_list_my_appeals", "列出我作为所有者提交的下架申诉及处理状态。", auth.ScopeRead, objSchema(map[string]any{})),
		queryTool("yaji_get_work_moderation", "读取单作治理摘要与申诉入口（owner/admin）：state/takenDownAt/action/appeal/canAppeal；不返回举报人身份或私有来源。", auth.ScopeRead, objSchema(map[string]any{
			"workId": strSchema("作品 ID"),
		}, "workId")),

		// ---- yaji:social ----
		t("yaji_bookmark_work", "收藏/关注作品（作品级关系，无 versionId；旧 yaji_bookmark_version 已删除）。", auth.ScopeSocial, objSchema(map[string]any{
			"workId":          strSchema("作品 ID"),
			"idempotency_key": idemProp(),
		}, "workId")),

		// ---- yaji:publish ----
		t("yaji_archive_work", "归档作品：只读但保留可读快照，不撤销票据；之后发版/编辑返回 409 work_archived。", auth.ScopePublish, objSchema(map[string]any{
			"workId":          strSchema("作品 ID"),
			"idempotency_key": idemProp(),
		}, "workId")),
		t("yaji_delete_work", "永久删除作品（不可逆）：释放包名占位进入墓碑期；需明确给出标题确认。仅作品所有者可用。", auth.ScopePublish, objSchema(map[string]any{
			"workId":          strSchema("作品 ID"),
			"confirmTitle":    strSchema("必须与作品标题完全一致，防止误删"),
			"idempotency_key": idemProp(),
		}, "workId", "confirmTitle")),
		t("yaji_set_work_slug", "在首次发布前修改作品 slug（包名 @owner/slug 的最后一段）；发布后锁定需走迁移。", auth.ScopePublish, objSchema(map[string]any{
			"workId":          strSchema("作品 ID"),
			"slug":            strSchema("新 slug（小写字母/数字/点/下划线/连字符，≤64）"),
			"idempotency_key": idemProp(),
		}, "workId", "slug")),
		t("yaji_unarchive_work", "解除归档，恢复可编辑；不改可见性与治理状态。", auth.ScopePublish, objSchema(map[string]any{
			"workId":          strSchema("作品 ID"),
			"idempotency_key": idemProp(),
		}, "workId")),
		t("yaji_set_work_settings", "修改作品设置：issuesEnabled/issuesVisibility/allowFork/allowDownload/showInstallCount/visibility。visibility 会单独提交（与其它字段同时给出时先改设置再切可见性）；公开需至少一个已发布版本。", auth.ScopePublish, objSchema(map[string]any{
			"workId":           strSchema("作品 ID"),
			"issuesEnabled":    boolProp("是否启用 Issues"),
			"issuesVisibility": map[string]any{"type": "string", "enum": []string{"public", "internal"}, "description": "Issues 可见性（私有作品只能是 internal）"},
			"allowFork":        boolProp("是否允许 Fork"),
			"allowDownload":    boolProp("是否允许下载"),
			"showInstallCount": boolProp("是否公开安装量"),
			"visibility":       map[string]any{"type": "string", "enum": []string{"public", "private"}, "description": "作品可见性；manual 模式首次公开可能返回 approval_required"},
			"idempotency_key":  idemProp(),
		}, "workId")),
		t("yaji_set_work_kind", "修正自动识别的作品类型与文档集子形态；发布后修改需要 confirm:true 并写审计。", auth.ScopePublish, objSchema(map[string]any{
			"workId":          strSchema("作品 ID"),
			"kind":            map[string]any{"type": "string", "enum": []string{"skill", "site", "doc", "prompt", "mcp", "plugin"}, "description": "作品类型"},
			"docSubtype":      map[string]any{"type": "string", "enum": []string{"single", "collection", "null"}, "description": "仅 doc：single/collection/null"},
			"confirm":         boolProp("发布后修改类型时必须为 true"),
			"idempotency_key": idemProp(),
		}, "workId")),
		t("yaji_set_work_legal_defaults", "设置作品级版权协议默认值（仅用于预填新版本，不改变历史版本）；shape 由服务端按 legalDefaults 校验。", auth.ScopePublish, objSchema(map[string]any{
			"workId":          strSchema("作品 ID"),
			"license":         licenseProp,
			"copyright":       copyrightProp,
			"idempotency_key": idemProp(),
		}, "workId")),
		t("yaji_set_version_legal", "确认/覆盖某版本协议与版权（license/copyright），licenseSource 记为 user；发布后不可改（409 work_published_immutable）。", auth.ScopePublish, objSchema(map[string]any{
			"workId":          strSchema("作品 ID"),
			"versionId":       strSchema("版本 ID"),
			"license":         licenseProp,
			"copyright":       copyrightProp,
			"idempotency_key": idemProp(),
		}, "workId", "versionId")),
		t("yaji_set_version_prerelease", "切换版本正式/预发布标记并重算 default/latest 指针；发布前后都可修改并写审计。", auth.ScopePublish, objSchema(map[string]any{
			"workId":          strSchema("作品 ID"),
			"versionId":       strSchema("版本 ID"),
			"prerelease":      boolProp("true=预发布，false=正式版"),
			"idempotency_key": idemProp(),
		}, "workId", "versionId", "prerelease")),
		t("yaji_submit_appeal", "作者对被下架作品提交申诉（10–4000 字；下架 30 天内且无待处理申诉）；不自动恢复，处理期间下架持续。", auth.ScopePublish, objSchema(map[string]any{
			"workId":          strSchema("作品 ID"),
			"message":         map[string]any{"type": "string", "minLength": 10, "maxLength": 4000, "description": "申诉说明 10–4000 字"},
			"idempotency_key": idemProp(),
		}, "workId", "message")),

		// ---- yaji:admin ----
		t("yaji_admin_takedown_work", "管理员：下架作品（立即生效、撤销票据、直接恢复）。必须提供 category 与 reason；结果返回 actionId/auditId。", auth.ScopeAdmin, objSchema(map[string]any{
			"workId":          strSchema("作品 ID"),
			"category":        takedownCategory,
			"reason":          map[string]any{"type": "string", "minLength": 10, "maxLength": 4000, "description": "内部理由 10–4000 字（不进公开面）"},
			"publicNotice":    map[string]any{"type": "string", "maxLength": 400, "description": "可选的公开通知 ≤400 字"},
			"idempotency_key": idemProp(),
		}, "workId", "category", "reason")),
		t("yaji_admin_restore_work", "管理员：恢复已下架作品（回到下架前可见性/归档状态，不擅自公开）。", auth.ScopeAdmin, objSchema(map[string]any{
			"workId":          strSchema("作品 ID"),
			"actionId":        strSchema("可选：下架动作 ID，省略时取当前生效动作"),
			"reason":          map[string]any{"type": "string", "minLength": 2, "maxLength": 400, "description": "内部理由 2–400 字"},
			"idempotency_key": idemProp(),
		}, "workId", "reason")),
		t("yaji_admin_takedown_version", "管理员：单版隔离（=quarantined，可恢复），立即重算 default/latest 指针并失效票据。必须提供 category 与 reason。", auth.ScopeAdmin, objSchema(map[string]any{
			"workId":          strSchema("作品 ID"),
			"versionId":       strSchema("版本 ID"),
			"category":        takedownCategory,
			"reason":          map[string]any{"type": "string", "minLength": 10, "maxLength": 4000, "description": "内部理由 10–4000 字"},
			"idempotency_key": idemProp(),
		}, "workId", "versionId", "category", "reason")),
		t("yaji_admin_restore_version", "管理员：恢复被隔离/下架的单版为 published 并重算指针。", auth.ScopeAdmin, objSchema(map[string]any{
			"workId":          strSchema("作品 ID"),
			"versionId":       strSchema("版本 ID"),
			"actionId":        strSchema("可选：隔离动作 ID"),
			"reason":          map[string]any{"type": "string", "minLength": 2, "maxLength": 400, "description": "内部理由 2–400 字"},
			"idempotency_key": idemProp(),
		}, "workId", "versionId", "reason")),
		queryTool("yaji_list_appeals", "管理员：列出下架/隔离申诉队列（默认全部，可按 open/accepted/rejected 过滤）。", auth.ScopeAdmin, objSchema(map[string]any{
			"status": map[string]any{"type": "string", "enum": []string{"open", "accepted", "rejected"}, "description": "可选状态过滤"},
		})),
		t("yaji_decide_appeal", "管理员：处理申诉；accepted 会恢复作品，rejected 维持下架。必须给出 decision 与 reason。", auth.ScopeAdmin, objSchema(map[string]any{
			"appealId":        strSchema("申诉 ID"),
			"decision":        map[string]any{"type": "string", "enum": []string{"accepted", "rejected"}, "description": "处理结论"},
			"reason":          map[string]any{"type": "string", "minLength": 2, "maxLength": 400, "description": "理由 2–400 字"},
			"idempotency_key": idemProp(),
		}, "appealId", "decision", "reason")),
		queryTool("yaji_list_admin_works", "管理员：后台作品列表（公开 + 已下架，不含从未公开的私有作品）。", auth.ScopeAdmin, objSchema(map[string]any{
			"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 100, "description": "默认 100"},
		})),
		queryTool("yaji_get_registry_health", "管理员：只读 Registry/分发对象健康度聚合（available/distCount/missingDist/pendingPurges/checkedAt）；不返回对象 key 或私有内容。", auth.ScopeAdmin, objSchema(map[string]any{})),
		t("yaji_feature_work", "管理员：设置/取消作品精选（仅公开且有默认正式版）；必须给出理由，结果返回真实 auditId。", auth.ScopeAdmin, objSchema(map[string]any{
			"workId":          strSchema("作品 ID"),
			"featured":        boolProp("true=设为精选，false=取消精选"),
			"reason":          map[string]any{"type": "string", "minLength": 1, "maxLength": 400, "description": "审计理由 1–400 字"},
			"idempotency_key": idemProp(),
		}, "workId", "featured", "reason")),
		queryTool("yaji_list_members", "管理员：成员列表（id/username/displayName/role/status/sessions 摘要）。", auth.ScopeAdmin, objSchema(map[string]any{})),
		t("yaji_disable_member", "管理员：停用成员并撤销其会话/令牌（不能停用最后一名应急管理员）；返回真实 auditId。", auth.ScopeAdmin, objSchema(map[string]any{
			"userId":          strSchema("成员用户 ID"),
			"reason":          map[string]any{"type": "string", "minLength": 1, "maxLength": 400, "description": "审计理由 1–400 字"},
			"idempotency_key": idemProp(),
		}, "userId", "reason")),
		t("yaji_enable_member", "管理员：启用成员；返回真实 auditId。", auth.ScopeAdmin, objSchema(map[string]any{
			"userId":          strSchema("成员用户 ID"),
			"reason":          map[string]any{"type": "string", "minLength": 1, "maxLength": 400, "description": "审计理由 1–400 字"},
			"idempotency_key": idemProp(),
		}, "userId", "reason")),
		queryTool("yaji_get_admin_moderation", "管理员：治理总览（待处理申诉、隔离版本、下架作品与动作摘要；actionId 用于恢复）。", auth.ScopeAdmin, objSchema(map[string]any{})),
		queryTool("yaji_get_admin_overview", "管理员：后台总览计数（reports/appeals/quarantined/failedJobs/activeMembers；manual 模式含 pendingApprovals；旧 quality 管理队列已按 A-06 移除）。", auth.ScopeAdmin, objSchema(map[string]any{})),
	}
}

// DispatchP1Tool 把 P1 新增工具映射为 internalCall；handled=false 表示不是 P1 工具，
// 调用方（dispatchTool）应继续走旧 switch。
func (s *Server) DispatchP1Tool(r *http.Request, actor *auth.Actor, name string, args json.RawMessage) (status int, body map[string]any, terr *mcp.ToolError, handled bool) {
	if actor == nil {
		return 0, nil, &mcp.ToolError{Code: "unauthorized", Message: "缺少授权", Details: map[string]any{}, NextSteps: []string{"先完成 OAuth 授权"}}, true
	}
	var a map[string]json.RawMessage
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return 0, nil, badToolArgs("arguments 必须是 JSON 对象"), true
		}
	}
	if a == nil {
		a = map[string]json.RawMessage{}
	}
	// get 返回字符串标量；JSON number 也按十进制文本返回（limit/partNo 等在
	// inputSchema 中是 integer，客户端会传 JSON number 而不是字符串）。按字符串
	// 读取会把显式整数参数静默丢弃，导致分页/上限与请求不一致。
	get := func(k string) string {
		raw, ok := a[k]
		if !ok {
			return ""
		}
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			return strings.TrimSpace(s)
		}
		var n json.Number
		if err := json.Unmarshal(raw, &n); err == nil {
			return n.String()
		}
		return ""
	}
	getBool := func(k string) (bool, bool) {
		raw, ok := a[k]
		if !ok {
			return false, false
		}
		var b bool
		if err := json.Unmarshal(raw, &b); err != nil {
			return false, false
		}
		return b, true
	}
	rawValue := func(k string) (json.RawMessage, bool) {
		raw, ok := a[k]
		return raw, ok
	}
	has := func(k string) bool { _, ok := a[k]; return ok }
	required := func(keys ...string) *mcp.ToolError {
		for _, k := range keys {
			if !has(k) || (get(k) == "" && !isNonStringValue(a[k])) {
				return badToolArgs("缺少必填参数 " + k)
			}
		}
		return nil
	}
	do := func(method, path string, body any) (int, map[string]any, *mcp.ToolError) {
		var raw []byte
		switch b := body.(type) {
		case nil:
		case []byte:
			raw = b
		default:
			raw, _ = json.Marshal(b)
		}
		return s.internalCall(r, method, path, raw, "")
	}
	// doAudited 在内部调用成功后附加真实 aud_ auditId（P1-11）；require=true 时审计缺失即失败。
	doAudited := func(requireAudit bool, method, path string, body any) (int, map[string]any, *mcp.ToolError, bool) {
		status, resp, te := do(method, path, body)
		status, resp, te = s.attachRealAuditID(r, requireAudit, status, resp, te)
		return status, resp, te, true
	}
	esc := url.PathEscape

	switch name {
	// ---- read ----
	case "yaji_get_package":
		if err := required("owner", "slug"); err != nil {
			return 0, nil, err, true
		}
		return finishP1(do("GET", "/api/packages/"+esc(get("owner"))+"/"+esc(get("slug")), nil))
	case "yaji_resolve_package":
		if err := required("owner", "slug", "versionOrTag"); err != nil {
			return 0, nil, err, true
		}
		body, te := s.mcpResolvePackage(r.Context(), actor, get("owner"), get("slug"), get("versionOrTag"))
		if te != nil {
			return 400, nil, te, true
		}
		return http.StatusOK, body, nil, true
	case "yaji_list_licenses":
		return finishP1(do("GET", "/api/licenses", nil))
	case "yaji_get_work_stats":
		if err := required("workId"); err != nil {
			return 0, nil, err, true
		}
		return finishP1(do("GET", "/api/works/"+esc(get("workId"))+"/stats", nil))
	case "yaji_list_my_appeals":
		return finishP1(do("GET", "/api/me/appeals", nil))

	// ---- social ----
	case "yaji_bookmark_work":
		if err := required("workId"); err != nil {
			return 0, nil, err, true
		}
		if has("versionId") {
			return 0, nil, badToolArgs("收藏是作品级关系，不再接受 versionId（旧工具 yaji_bookmark_version 已删除）"), true
		}
		return finishP1(do("PUT", "/api/works/"+esc(get("workId"))+"/bookmark", nil))

	// ---- publish ----
	case "yaji_archive_work":
		if err := required("workId"); err != nil {
			return 0, nil, err, true
		}
		return doAudited(false, "POST", "/api/works/"+esc(get("workId"))+"/archive", map[string]any{})
	case "yaji_delete_work":
		if err := required("workId", "confirmTitle"); err != nil {
			return 0, nil, err, true
		}
		// 删除不可逆：MCP 用标题强确认，避免 Agent 误删；HTTP 删除端点仍要求作者/管理员权限。
		work, werr := s.getWork(r.Context(), get("workId"))
		if werr != nil {
			return 0, nil, toolErr("not_found", "作品不存在或不可见", errorNextSteps("not_found")), true
		}
		if strings.TrimSpace(get("confirmTitle")) != work.Title {
			return 0, nil, badToolArgs("confirmTitle 必须与作品标题完全一致"), true
		}
		return doAudited(false, "DELETE", "/api/works/"+esc(get("workId")), nil)
	case "yaji_set_work_slug":
		if err := required("workId", "slug"); err != nil {
			return 0, nil, err, true
		}
		return doAudited(false, "PATCH", "/api/works/"+esc(get("workId")), map[string]any{"slug": get("slug")})
	case "yaji_unarchive_work":
		if err := required("workId"); err != nil {
			return 0, nil, err, true
		}
		return doAudited(false, "POST", "/api/works/"+esc(get("workId"))+"/unarchive", map[string]any{})
	case "yaji_set_work_settings":
		return s.dispatchSetWorkSettings(r, a, get, getBool, has, required, do, doAudited)
	case "yaji_set_work_kind":
		if err := required("workId"); err != nil {
			return 0, nil, err, true
		}
		if !has("kind") && !has("docSubtype") {
			return 0, nil, badToolArgs("至少提供 kind 或 docSubtype"), true
		}
		body := map[string]any{}
		for _, field := range []string{"kind", "docSubtype", "confirm"} {
			if raw, ok := rawValue(field); ok {
				body[field] = raw
			}
		}
		if len(body) == 0 {
			return 0, nil, badToolArgs("至少提供 kind、docSubtype 或 confirm 之一"), true
		}
		return doAudited(false, "PATCH", "/api/works/"+esc(get("workId")), body)
	case "yaji_set_work_legal_defaults":
		if err := required("workId"); err != nil {
			return 0, nil, err, true
		}
		legal := map[string]any{}
		for _, field := range []string{"license", "copyright"} {
			if raw, ok := rawValue(field); ok {
				legal[field] = raw
			}
		}
		if len(legal) == 0 {
			return 0, nil, badToolArgs("license 或 copyright 至少提供一个"), true
		}
		return doAudited(false, "PATCH", "/api/works/"+esc(get("workId")), map[string]any{"legalDefaults": legal})
	case "yaji_set_version_legal":
		if err := required("workId", "versionId"); err != nil {
			return 0, nil, err, true
		}
		body := map[string]any{}
		for _, field := range []string{"license", "copyright"} {
			if raw, ok := rawValue(field); ok {
				body[field] = raw
			}
		}
		if len(body) == 0 {
			return 0, nil, badToolArgs("license 或 copyright 至少提供一个"), true
		}
		return doAudited(false, "PATCH", "/api/works/"+esc(get("workId"))+"/versions/"+esc(get("versionId")), body)
	case "yaji_set_version_prerelease":
		if err := required("workId", "versionId"); err != nil {
			return 0, nil, err, true
		}
		prerelease, ok := getBool("prerelease")
		if !ok {
			return 0, nil, badToolArgs("缺少必填参数 prerelease"), true
		}
		return doAudited(false, "PATCH", "/api/works/"+esc(get("workId"))+"/versions/"+esc(get("versionId")),
			map[string]any{"prerelease": prerelease})

	// ---- admin ----
	case "yaji_admin_takedown_work":
		if err := required("workId", "category", "reason"); err != nil {
			return 0, nil, err, true
		}
		body := map[string]any{"category": get("category"), "internalReason": get("reason")}
		if v := get("publicNotice"); v != "" {
			body["publicNotice"] = v
		}
		return doAudited(true, "POST", "/api/admin/works/"+esc(get("workId"))+"/takedown", body)
	case "yaji_admin_restore_work":
		if err := required("workId", "reason"); err != nil {
			return 0, nil, err, true
		}
		body := map[string]any{"internalReason": get("reason")}
		if v := get("actionId"); v != "" {
			body["actionId"] = v
		}
		return doAudited(true, "POST", "/api/admin/works/"+esc(get("workId"))+"/restore", body)
	case "yaji_admin_takedown_version":
		if err := required("workId", "versionId", "category", "reason"); err != nil {
			return 0, nil, err, true
		}
		body := map[string]any{"category": get("category"), "internalReason": get("reason")}
		return doAudited(true, "POST",
			"/api/admin/works/"+esc(get("workId"))+"/versions/"+esc(get("versionId"))+"/takedown", body)
	case "yaji_admin_restore_version":
		if err := required("workId", "versionId", "reason"); err != nil {
			return 0, nil, err, true
		}
		body := map[string]any{"internalReason": get("reason")}
		if v := get("actionId"); v != "" {
			body["actionId"] = v
		}
		return doAudited(true, "POST",
			"/api/admin/works/"+esc(get("workId"))+"/versions/"+esc(get("versionId"))+"/restore", body)
	case "yaji_list_appeals":
		q := url.Values{}
		if v := get("status"); v != "" {
			q.Set("status", v)
		}
		path := "/api/admin/appeals"
		if encoded := q.Encode(); encoded != "" {
			path += "?" + encoded
		}
		return finishP1(do("GET", path, nil))
	case "yaji_decide_appeal":
		if err := required("appealId", "decision", "reason"); err != nil {
			return 0, nil, err, true
		}
		return doAudited(true, "POST", "/api/admin/appeals/"+esc(get("appealId"))+"/decide",
			map[string]any{"decision": get("decision"), "reason": get("reason")})
	case "yaji_get_work_moderation":
		if err := required("workId"); err != nil {
			return 0, nil, err, true
		}
		return finishP1(do("GET", "/api/works/"+esc(get("workId"))+"/moderation", nil))
	case "yaji_submit_appeal":
		if err := required("workId", "message"); err != nil {
			return 0, nil, err, true
		}
		return doAudited(true, "POST", "/api/works/"+esc(get("workId"))+"/appeals",
			map[string]any{"message": get("message")})
	case "yaji_list_admin_works":
		path := "/api/admin/works"
		if v := get("limit"); v != "" {
			path += "?limit=" + url.QueryEscape(v)
		}
		return finishP1(do("GET", path, nil))
	case "yaji_get_registry_health":
		return finishP1(do("GET", "/api/admin/registry", nil))
	case "yaji_feature_work":
		if err := required("workId", "reason"); err != nil {
			return 0, nil, err, true
		}
		featured, ok := getBool("featured")
		if !ok {
			return 0, nil, badToolArgs("缺少必填参数 featured（布尔值）"), true
		}
		return doAudited(true, "POST", "/api/admin/works/"+esc(get("workId"))+"/feature",
			map[string]any{"featured": featured, "reason": get("reason")})
	case "yaji_list_members":
		return finishP1(do("GET", "/api/admin/members", nil))
	case "yaji_disable_member":
		if err := required("userId", "reason"); err != nil {
			return 0, nil, err, true
		}
		return doAudited(true, "POST", "/api/admin/members/"+esc(get("userId"))+"/disable",
			map[string]any{"reason": get("reason")})
	case "yaji_enable_member":
		if err := required("userId", "reason"); err != nil {
			return 0, nil, err, true
		}
		return doAudited(true, "POST", "/api/admin/members/"+esc(get("userId"))+"/enable",
			map[string]any{"reason": get("reason")})
	case "yaji_get_admin_moderation":
		return finishP1(do("GET", "/api/admin/moderation", nil))
	case "yaji_get_admin_overview":
		// P2：admin overview 已改为 openReports/openIssues/unreadNotifications 等新计数，
		// 旧 quality 字段与 feedback 表均已删除，这里直接返回服务端表示。
		return finishP1(do("GET", "/api/admin/overview", nil))

	default:
		return 0, nil, nil, false
	}
}

// dispatchSetWorkSettings 处理设置类字段（PATCH 一次提交），visibility 必须单独提交，
// 与其它字段同时给出时先改设置、再切可见性；两步都有真实 HTTP 校验与审计。
func (s *Server) dispatchSetWorkSettings(
	r *http.Request,
	a map[string]json.RawMessage,
	get func(string) string,
	getBool func(string) (bool, bool),
	has func(string) bool,
	required func(...string) *mcp.ToolError,
	do func(string, string, any) (int, map[string]any, *mcp.ToolError),
	doAudited func(bool, string, string, any) (int, map[string]any, *mcp.ToolError, bool),
) (int, map[string]any, *mcp.ToolError, bool) {
	if err := required("workId"); err != nil {
		return 0, nil, err, true
	}
	workPath := "/api/works/" + url.PathEscape(get("workId"))
	body := map[string]any{}
	for _, field := range []string{"issuesEnabled", "allowFork", "allowDownload", "showInstallCount"} {
		if has(field) {
			v, ok := getBool(field)
			if !ok {
				return 0, nil, badToolArgs(field + " 必须是布尔值"), true
			}
			body[field] = v
		}
	}
	if has("issuesVisibility") {
		body["issuesVisibility"] = get("issuesVisibility")
	}
	visibilitySet := has("visibility")
	if len(body) == 0 && !visibilitySet {
		return 0, nil, badToolArgs("至少提供一个设置字段"), true
	}
	// P1-11 原子性：HTTP PATCH 禁止 visibility 与其他设置同批提交；MCP 若混合则直接拒绝，
	// 避免“先写设置、再切可见性”两步造成部分成功。visibility 必须单独调用 yaji_set_work_visibility。
	if visibilitySet && len(body) > 0 {
		return 0, nil, badToolArgs("visibility 必须单独提交（yaji_set_work_visibility），不能与其他设置混合；本次未做任何修改"), true
	}
	if len(body) > 0 {
		return doAudited(false, "PATCH", workPath, body)
	}
	return doAudited(false, "PATCH", workPath, map[string]any{"visibility": get("visibility")})
}

// finishP1 把 do 的三返回值转成 DispatchP1Tool 的四返回值（known tool）。
func finishP1(status int, body map[string]any, terr *mcp.ToolError) (int, map[string]any, *mcp.ToolError, bool) {
	return status, body, terr, true
}

// attachRealAuditID 按本次 operationId 查询 audit 表的真实 `aud_` 行并写入结果（P1-11）。
//
// 审计与治理动作必须同事务（HTTP handler 负责）；这里即使 HTTP 已成功，只要查不到审计行
// 也不得把工具结果伪装成成功：require=true 时返回 audit_missing 错误，调用方可查
// yaji_search_audit/operationId 核对。require=false 用于普通写工具，查不到时保持原响应。
func (s *Server) attachRealAuditID(r *http.Request, require bool, status int, body map[string]any, terr *mcp.ToolError) (int, map[string]any, *mcp.ToolError) {
	if terr != nil || body == nil || status < 200 || status >= 300 {
		return status, body, terr
	}
	if existing, ok := body["auditId"].(string); ok && existing != "" {
		return status, body, terr
	}
	opID := httpx.OperationID(r.Context())
	if opID == "" {
		if require {
			return status, nil, toolErr("audit_missing", "操作已执行但缺少 operationId，无法确认审计，不能视为完成", []string{"用 yaji_search_audit 按对象 ID 核对，必要时联系管理员"})
		}
		return status, body, terr
	}
	var auditID string
	if err := s.Store.QueryRow(r.Context(), `select id from audit where operation_id=$1 order by created_at asc limit 1`, opID).Scan(&auditID); err != nil || auditID == "" {
		if require {
			return status, nil, toolErr("audit_missing", "操作已执行但未找到对应审计记录，不能视为完成", []string{"用 yaji_search_audit 按 operationId 核对；审计失败需人工复核对象状态"})
		}
		return status, body, terr
	}
	body["auditId"] = auditID
	return status, body, terr
}

// isNonStringValue 判断原始 JSON 参数是否存在且不是空字符串（用于 bool/object 必填校验）。
func isNonStringValue(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return false
	}
	if strings.HasPrefix(trimmed, `"`) && trimmed == `""` {
		return false
	}
	return true
}

// P1ToolNextSteps 返回 P1 新增工具成功后的可执行 nextSteps。
// agent-7 在 toolNextSteps 的 default 分支调用：if s := P1ToolNextSteps(name,status); len(s)>0 { return s }。
func P1ToolNextSteps(name, status string) []string {
	switch name {
	case "yaji_get_package":
		return []string{"用 yaji_resolve_package 解析固定版本后再下载 tarball；安装指引必须写精确版本与摘要", "private/takedown 对无权读者不暴露存在性"}
	case "yaji_resolve_package":
		return []string{"用返回的精确 version + dist.sha256 下载并核对摘要；不要缓存 latest/next 作为固定引用", "tarballUrl 指向 /api/packages/{owner}/{slug}/{version}/dist"}
	case "yaji_list_licenses":
		return []string{"协议正文随服务端离线内置；如需自定义协议使用 kind=custom 并给出 name+file/text"}
	case "yaji_get_work_stats":
		return []string{"统计只返回聚合值，不含访客标识", "安装量口径为「成功取走固定版本包」，不等于已安装启用"}
	case "yaji_list_my_appeals":
		return []string{"申诉处理期间下架持续；用 yaji_get_work 查看当前状态"}
	case "yaji_get_work_moderation":
		return []string{"canAppeal=true 时可用 yaji_submit_appeal 提交申诉；恢复由管理员处理", "治理动作含 actionId/理由摘要与 auditId；不要假设申诉会自动恢复"}
	case "yaji_submit_appeal":
		return []string{"用 yaji_get_work_moderation 查询申诉状态与 canAppeal", "申诉处理期间下架持续；决定后向管理员/作者回报理由（owner 可用 yaji_list_my_appeals 复核）"}
	case "yaji_bookmark_work":
		return []string{"作品级收藏；发版/撤回/默认版本切换不影响收藏关系"}
	case "yaji_archive_work":
		return []string{"归档后作品只读：发版/编辑/转私返回 409 work_archived；用 yaji_unarchive_work 解档", "归档不撤销已签发票据"}
	case "yaji_delete_work":
		return []string{"删除不可逆且进入墓碑期：旧包名短时间不换包，重新创建同名包需等墓碑到期", "删除后旧固定包引用必须 404；如需保留请先归档而非删除"}
	case "yaji_set_work_slug":
		return []string{"改 slug 仅允许首次发布前；发布后返回 409 slug_locked，需走迁移流程", "改后旧包名别名只在有效期内 308，新工具/浏览器应使用新 @owner/slug"}
	case "yaji_unarchive_work":
		return []string{"解档后恢复可编辑；可见性与治理状态保持原样"}
	case "yaji_set_work_settings":
		return []string{"公开要求至少一个已发布版本；manual 模式首次公开需等待独立管理员审批", "visibility 变更单独生效；如返回 pending_approval，用 yaji_get_approval 查询"}
	case "yaji_set_work_kind":
		return []string{"发布后修改类型需 confirm:true 并写审计；类型不匹配文件返回 kind_mismatch", "kindStatus=pending 时先创建版本让服务端自动识别"}
	case "yaji_set_work_legal_defaults":
		return []string{"legalDefaults 只预填新版本，不改变历史版本快照", "确认作者的实际权利与委托后，用 yaji_update_version 修改草稿许可"}
	case "yaji_set_version_legal":
		return []string{"发布后协议/版权不可改（409 work_published_immutable）；licenseSource=user 表示作者确认", "冲突时保留候选与证据，不要静默覆盖"}
	case "yaji_set_version_prerelease":
		return []string{"切换后 default/latest 指针会重算；@latest 永不包括预发布", "分享固定版链接时使用精确 SemVer，不要用 latest/next"}
	case "yaji_admin_takedown_work":
		return []string{"下架立即生效并撤销票据；owner 仍可读详情并申诉", "恢复用 yaji_admin_restore_work；审计与申诉历史保留"}
	case "yaji_admin_restore_work":
		return []string{"恢复回到下架前可见性/归档状态，不擅自公开或解档"}
	case "yaji_admin_takedown_version":
		return []string{"单版隔离=quarantined：default/latest 指针立即重算回退，旧票据失效", "恢复需携带返回的 actionId 调用 yaji_admin_restore_version"}
	case "yaji_admin_restore_version":
		return []string{"恢复为 published 并重算指针；固定版本链接仍以精确版为准"}
	case "yaji_list_appeals":
		return []string{"用 yaji_decide_appeal 处理；accepted 会恢复作品，rejected 维持下架"}
	case "yaji_decide_appeal":
		return []string{"accepted 已恢复作品；用 yaji_get_work 复核状态并向申诉人回报理由"}
	case "yaji_list_admin_works":
		return []string{"用 yaji_admin_takedown_work / restore 处置下架作品；用 yaji_get_admin_moderation 查申诉与隔离", "后台列表只含公开+已下架作品，不含从未公开的私有作品"}
	case "yaji_get_registry_health":
		return []string{"available=false 时检查 missingDist/pendingPurges 并交运维处理；健康视图只读、无副作用", "不返回对象 key 或私有内容；发布/回填后重新查询"}
	case "yaji_feature_work":
		return []string{"精选只影响发现流展示，不改变可见性/版本；操作已写审计（auditId）", "取消精选用 featured=false；非公开或无正式版作品会被拒绝"}
	case "yaji_list_members":
		return []string{"处置成员前核对 role/status；不能停用最后一名应急管理员", "停用/启用成员需要理由并返回真实 auditId"}
	case "yaji_disable_member":
		return []string{"停用会立即撤销目标成员的会话与 OAuth 令牌；用 yaji_list_members 复核 status", "不能停用最后一名应急管理员；操作写审计并返回真实 auditId"}
	case "yaji_enable_member":
		return []string{"启用后成员需重新登录/授权；用 yaji_list_members 复核 status", "操作写审计并返回真实 auditId"}
	case "yaji_get_admin_moderation":
		return []string{"恢复单版必须使用返回的 actionId，不得为空占位", "治理动作必须带理由、操作者、operationId 与 auditId"}
	case "yaji_get_admin_overview":
		return []string{"manual 模式才含 pendingApprovals；默认首次公开不走审批"}
	default:
		return nil
	}
}

// P1ToolStatus 返回 P1 新增工具的对外状态；agent-7 在 toolStatus 的 default 分支
// 调用：if s := P1ToolStatus(name,body); s != "" { return s }（body 内已有 status 时优先）。
func P1ToolStatus(name string, body map[string]any) string {
	if v, ok := body["status"].(string); ok && v != "" {
		return v
	}
	switch name {
	case "yaji_bookmark_work":
		return "bookmarked"
	case "yaji_archive_work":
		return "archived"
	case "yaji_delete_work":
		return "deleted"
	case "yaji_set_work_slug":
		return "ok"
	case "yaji_unarchive_work":
		return "active"
	case "yaji_admin_takedown_work":
		return "taken_down"
	case "yaji_admin_restore_work":
		return "restored"
	case "yaji_admin_takedown_version":
		return "quarantined"
	case "yaji_admin_restore_version":
		return "published"
	case "yaji_decide_appeal":
		return "decided"
	case "yaji_get_package", "yaji_resolve_package", "yaji_list_licenses", "yaji_get_work_stats",
		"yaji_list_my_appeals", "yaji_list_appeals", "yaji_get_admin_moderation", "yaji_get_admin_overview":
		return "ok"
	case "yaji_set_work_settings", "yaji_set_work_kind", "yaji_set_work_legal_defaults",
		"yaji_set_version_legal", "yaji_set_version_prerelease",
		"yaji_list_admin_works", "yaji_get_registry_health", "yaji_list_members",
		"yaji_get_work_moderation":
		return "ok"
	case "yaji_submit_appeal":
		return "open"
	case "yaji_feature_work":
		if featured, ok := body["featured"].(bool); ok && featured {
			return "featured"
		}
		return "unfeatured"
	case "yaji_disable_member":
		return "disabled"
	case "yaji_enable_member":
		return "active"
	default:
		return ""
	}
}

// P1ErrorNextSteps 为 P1 新错误码补充可执行 nextSteps；agent-7 在 errorNextSteps 的
// default 分支调用：if s := P1ErrorNextSteps(code); len(s)>0 { return s }。
func P1ErrorNextSteps(code string) []string {
	switch code {
	case "no_stable_version":
		return []string{"该包没有正式版：用 next 或精确预发布版本；不要假设 latest 可用", "作者需发布正式版后才能被 @latest 解析"}
	case "no_prerelease":
		return []string{"该包没有预发布版本：改用 latest 或精确版本；不要伪造 next"}
	case "kind_pending":
		return []string{"作品类型尚未确定：先创建首个版本让服务端自动识别，或显式指定 kind"}
	case "kind_mismatch":
		return []string{"用户指定类型与包内标识不一致：确认类型或调整文件后重试；不要静默改写声明"}
	case "legal_confirmation_required":
		return []string{"公开发布前需作者确认协议/版权：选择检测候选、自定义或明确「未声明」", "冲突时以作者手动选择为准，原始文件保留"}
	case "license_conflict":
		return []string{"结构化协议与 LICENSE 文件不一致：并列查看候选与证据后由作者确认", "作者选择后记录 licenseSource=user，不自动覆盖"}
	case "slug_taken":
		return []string{"使用 availability 返回的候选（-2/-3…）或更换 slug；不要复用其他作品包名"}
	case "slug_locked":
		return []string{"slug 首次发布后不可改；异常改名只能由管理员走别名重定向"}
	case "work_archived":
		return []string{"作品已归档只读：先 yaji_unarchive_work 再编辑/发版"}
	case "work_taken_down":
		return []string{"作品已下架：公开面返回 410/404；owner 可查看理由并提交申诉，恢复需管理员"}
	case "work_published_immutable":
		return []string{"已发布版本的协议/版权不可改；如需变更请发布新版本"}
	case "no_published_version":
		return []string{"公开要求至少一个已发布版本。发版前用 yaji_preview_action 核对影响和委托"}
	case "invalid_state":
		return []string{"当前状态不允许该操作：刷新对象状态后按允许的动作重试"}
	case "audit_missing":
		return []string{"操作可能已执行但未找到审计记录：用 yaji_search_audit 按 operationId/对象 ID 核对后再决定是否重试", "审计失败需人工复核对象状态，不能把工具错误当作未执行"}
	case "download_disabled":
		return []string{"作品已关闭下载（allowDownload=false）：owner 可调用 yaji_set_work_settings 打开 allowDownload 后重试；治理读不能绕过分发策略"}
	default:
		return nil
	}
}
