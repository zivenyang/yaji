package api

// P2 新增 MCP 工具（docs/publish-model-p2-plan.md §5 / docs/api-contract.md §7）。
//
// 设计约束：
//   - 全部经 internalCall 映射到与 Web/HTTP 完全相同的业务端点，权限/校验/审计/
//     错误码与 HTTP 一致；不复制业务规则，不伪造成功。
//   - mcp_backend.go 只做接线：Tools() append、dispatch 前置、nextSteps/status 分支。
//   - 旧反馈工具（单条反馈查询、举报驳回、quality 工作流等）在本轮全部删除；
//     yaji_submit_report / yaji_list_my_reports / yaji_list_reports 保留工具名但换新契约。
//
// 工具清单
//   read     yaji_list_my_issues / yaji_list_issues / yaji_get_issue / yaji_list_issue_labels /
//            yaji_list_notifications / yaji_mark_notification_read / yaji_list_my_reports /
//            yaji_get_notification_preferences
//   social   yaji_set_notification_preferences
//   feedback yaji_create_issue / yaji_comment_issue / yaji_update_issue / yaji_submit_report
//   publish  yaji_manage_issue / yaji_manage_issue_labels
//   admin    yaji_list_reports / yaji_admin_decide_report / yaji_admin_moderate_issue /
//            yaji_get_mirror_status

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"yaji/internal/auth"
	"yaji/internal/httpx"
	"yaji/internal/issues"
	"yaji/internal/mcp"
)

// reportCategoryEnum 是举报分类（docs/api-contract.md §6.2）。
var reportCategoryEnum = []string{"illegal", "malware", "privacy", "copyright", "harassment", "hate", "spam", "impersonation", "other"}

// P2Tools 返回 P2 新增 MCP 工具定义。
func (s *Server) P2Tools() []mcp.Tool {
	t := func(name, desc, scope string, schema map[string]any) mcp.Tool {
		return mcp.Tool{Name: name, Description: desc, Scope: scope, InputSchema: schema}
	}
	issueState := map[string]any{"type": "string", "enum": []string{"open", "closed"}, "description": "Issue 状态"}
	issueVisibility := map[string]any{"type": "string", "enum": []string{"public", "internal"}, "description": "Issue 可见性；private 作品不能创建 public Issue"}
	strArray := func(desc string) map[string]any {
		return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
	}
	return []mcp.Tool{
		// ---- yaji:read ----
		queryTool("yaji_list_my_issues", "跨作品查本人提交或负责的 Issue 摘要及反馈版、修复版引用。无正文和评论，按需用 yaji_get_issue 查单条。", auth.ScopeRead, objSchema(map[string]any{
			"role":   map[string]any{"type": "string", "enum": []string{"author", "owner"}, "description": "author（默认）我提交的，owner 我维护的作品下的"},
			"workId": strSchema("可选作品 ID"), "state": issueState,
			"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 100, "default": 30},
			"cursor": strSchema("同一筛选条件下上一页的 nextCursor"),
		})),
		queryTool("yaji_list_issues", "列出作品 Issues：匿名仅 effective public；内部 Issue 仅参与者/所有者可见；返回 {items,nextCursor?}。", auth.ScopeRead, objSchema(map[string]any{
			"workId": strSchema("作品 ID"),
			"state":  map[string]any{"type": "string", "enum": []string{"open", "closed"}, "description": "可选状态筛选"},
			"label":  strSchema("可选标签名或 labelId"),
			"author": strSchema("可选作者 userId"),
			"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
			"cursor": strSchema("上一页返回的 nextCursor"),
		}, "workId")),
		queryTool("yaji_get_issue", "读取 Issue 详情 {issue,comments,timeline,sourceTopics?,fix?}，fix 是当前可读的修复版及说明：给 workId+number 或 issueId；内部非参与者/private 返回 404，下架按 410/404。", auth.ScopeRead, objSchema(map[string]any{
			"workId":  strSchema("作品 ID（与 number 搭配）"),
			"number":  map[string]any{"type": "integer", "minimum": 1, "description": "作品内 Issue 编号（与 workId 搭配）"},
			"issueId": strSchema("Issue ID（与 workId+number 二选一）"),
		})),
		t("yaji_list_issue_labels", "列出作品级 Issue 标签（首次读取懒初始化 bug/enhancement/question）。", auth.ScopeRead, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "idempotency_key": idemProp(),
		}, "workId")),
		queryTool("yaji_get_notification_preferences", "读取本人已静音的社区提醒类型，不修改已读状态。", auth.ScopeRead, objSchema(map[string]any{})),
		t("yaji_set_notification_preferences", "经本人明确授权，全量替换静音列表。先读现有设置并保留其他选项。仅影响未来提醒，不能静音维护或治理通知。", auth.ScopeSocial, objSchema(map[string]any{
			"muted":           map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": []string{"topic_reply", "topic_resolved", "first_reuse", "new_reuse", "followed_release", "related_release", "creator_featured"}}, "uniqueItems": true},
			"idempotency_key": idemProp(),
		}, "muted")),
		queryTool("yaji_list_notifications", "列出当前账号通知：unreadOnly/limit/cursor；返回 {items,nextCursor,unreadCount}。", auth.ScopeRead, objSchema(map[string]any{
			"unreadOnly": map[string]any{"type": "boolean", "description": "只看未读"},
			"limit":      map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
			"cursor":     strSchema("上一页返回的 nextCursor"),
		})),
		t("yaji_mark_notification_read", "此操作改变已读状态，查进度时不得自动执行。把当前账号的通知标记已读：提供 ids 或 all=true；只能标记自己的通知。", auth.ScopeRead, objSchema(map[string]any{
			"ids":             strArray("要标记的通知 ID 列表（最多 200）"),
			"all":             map[string]any{"type": "boolean", "description": "全部未读标记已读"},
			"idempotency_key": idemProp(),
		})),
		queryTool("yaji_list_my_reports", "列出我提交的举报及状态；不含 internalReason/举报人（保留旧工具名，契约已换新）。", auth.ScopeRead, objSchema(map[string]any{
			"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
			"cursor": strSchema("上一页返回的 nextCursor"),
		})),

		// ---- yaji:feedback ----
		t("yaji_create_issue", "在作品上创建 Issue：{title(2–120),body(≤8000),visibility?,versionContextId?}；private 作品不能创建 public Issue。", auth.ScopeFeedback, objSchema(map[string]any{
			"workId":           strSchema("作品 ID"),
			"title":            strSchema("标题 2–120 字"),
			"body":             strSchema("正文 ≤8000 字"),
			"visibility":       issueVisibility,
			"versionContextId": strSchema("可选：同作品的上下文版本 ID"),
			"idempotency_key":  idemProp(),
		}, "workId", "title")),
		t("yaji_comment_issue", "评论 Issue：{body ≤4000}；锁定后仅作品所有者/管理员可评论。", auth.ScopeFeedback, objSchema(map[string]any{
			"issueId":         strSchema("Issue ID"),
			"body":            strSchema("评论正文 ≤4000 字"),
			"idempotency_key": idemProp(),
		}, "issueId", "body")),
		t("yaji_update_issue", "作者编辑/关闭/重开自己的 Issue：{title?,body?} 编辑；{state:\"closed\",stateReason} 关闭；{state:\"open\"} 重开。", auth.ScopeFeedback, objSchema(map[string]any{
			"workId":          strSchema("作品 ID"),
			"number":          map[string]any{"type": "integer", "minimum": 1, "description": "作品内 Issue 编号"},
			"title":           strSchema("可选：新标题 2–120"),
			"body":            strSchema("可选：新正文 ≤8000"),
			"state":           issueState,
			"stateReason":     map[string]any{"type": "string", "enum": []string{"completed", "not_planned", "duplicate", "invalid"}, "description": "关闭原因（state=closed 必填）"},
			"idempotency_key": idemProp(),
		}, "workId", "number")),
		t("yaji_submit_report", "私密举报作品/版本/话题/回复：{category,detail(10–4000),versionId?,targetType?,targetId?}；话题目标必须可见且属于 workId；不自动隐藏内容。", auth.ScopeFeedback, objSchema(map[string]any{
			"workId":          strSchema("作品 ID"),
			"category":        map[string]any{"type": "string", "enum": reportCategoryEnum, "description": "举报分类"},
			"detail":          strSchema("举报详情 10–4000 字"),
			"versionId":       strSchema("可选：目标版本 ID（必须属于该作品）"),
			"targetType":      map[string]any{"type": "string", "enum": []string{"work", "topic", "topic_reply"}, "description": "可选举报目标类型；省略时默认 work"},
			"targetId":        strSchema("targetType=topic/topic_reply 时必填的目标 ID"),
			"idempotency_key": idemProp(),
		}, "workId", "category", "detail")),

		// ---- yaji:publish ----
		t("yaji_manage_issue", "作品所有者管理 Issue：action=resolve 原子关闭并关联 fixedVersionId（只接受 workId/number/fixedVersionId/reason/expectedSnapshot）；其它管理动作为 locked/labels/assignees/visibility/fixedVersionId/deleted（PATCH 所有者管理字段）。", auth.ScopePublish, objSchema(map[string]any{
			"expectedSnapshot": snapshotSchema(),
			"workId":           strSchema("作品 ID"),
			"action":           map[string]any{"type": "string", "enum": []string{"resolve"}, "description": "resolve：原子关闭为 completed 并关联修复版本"},
			"reason":           strSchema("resolve 可选：固定为 completed"),
			"number":           map[string]any{"type": "integer", "minimum": 1, "description": "作品内 Issue 编号"},
			"locked":           map[string]any{"type": "boolean", "description": "可选：锁定/解锁"},
			"labels":           strArray("可选：标签 ID 全量列表"),
			"assignees":        strArray("可选：指派人 userId 全量列表"),
			"visibility":       issueVisibility,
			"fixedVersionId":   map[string]any{"type": []string{"string", "null"}, "description": "可选：关闭为 completed 时关联的已发布版本 ID；显式 null 清空"},
			"deleted":          map[string]any{"type": "boolean", "description": "可选：软删除（true）"},
			"idempotency_key":  idemProp(),
		}, "workId", "number")),
		t("yaji_manage_issue_labels", "作品所有者管理 Issue 标签：action=create/update/delete；create 需 name/color，update/delete 需 labelId。", auth.ScopePublish, objSchema(map[string]any{
			"workId":          strSchema("作品 ID"),
			"action":          map[string]any{"type": "string", "enum": []string{"create", "update", "delete"}, "description": "标签动作"},
			"labelId":         strSchema("update/delete 的标签 ID"),
			"name":            strSchema("名称 1–30 字"),
			"color":           strSchema("6 位十六进制颜色，如 d73a4a"),
			"description":     strSchema("可选描述"),
			"idempotency_key": idemProp(),
		}, "workId", "action")),

		// ---- yaji:admin ----
		queryTool("yaji_list_reports", "管理员：举报队列（仅公开/已下架作品），含 internalReason/reporter；支持 status/category/workId/limit/cursor。", auth.ScopeAdmin, objSchema(map[string]any{
			"status":   map[string]any{"type": "string", "enum": []string{"open", "reviewing", "resolved", "dismissed"}, "description": "可选状态筛选"},
			"category": map[string]any{"type": "string", "enum": reportCategoryEnum, "description": "可选分类筛选"},
			"workId":   strSchema("可选作品筛选"),
			"limit":    map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
			"cursor":   strSchema("上一页返回的 nextCursor"),
		})),
		t("yaji_admin_decide_report", "管理员处置举报：{decision:reviewing|resolved|dismissed,internalReason,resolution?}；终态再次处置 409 report_not_open；不自动下架内容。", auth.ScopeAdmin, objSchema(map[string]any{
			"reportId":        strSchema("举报 ID"),
			"decision":        map[string]any{"type": "string", "enum": []string{"reviewing", "resolved", "dismissed"}, "description": "处置决定"},
			"internalReason":  strSchema("内部理由 1–400（不进入提交者可见回复）"),
			"resolution":      strSchema("提交者可见结论 1–400（resolved/dismissed 必填）"),
			"idempotency_key": idemProp(),
		}, "reportId", "decision", "internalReason")),
		t("yaji_admin_moderate_issue", "管理员违规处置：action=hide/unhide（POST moderate），或 delete_comment 删除违规评论（需 commentId）。", auth.ScopeAdmin, objSchema(map[string]any{
			"issueId":         strSchema("Issue ID"),
			"action":          map[string]any{"type": "string", "enum": []string{"hide", "unhide", "delete_comment"}, "description": "处置动作"},
			"reason":          strSchema("处置理由 1–400"),
			"commentId":       strSchema("delete_comment 时的评论 ID"),
			"idempotency_key": idemProp(),
		}, "issueId", "action", "reason")),
		queryTool("yaji_get_mirror_status", "管理员：源站后台镜像健康摘要 {configured,url,healthy,mode,staleItems,lastSyncAt,lastError,checkedAt}；未配置 configured=false。", auth.ScopeAdmin, objSchema(map[string]any{})),
	}
}

// DispatchP2Tool 把 P2 工具参数映射为 HTTP 内部调用。
// handled=false 表示不是 P2 工具，交由既有 dispatch 分支处理。
func (s *Server) DispatchP2Tool(r *http.Request, actor *auth.Actor, name string, args json.RawMessage) (status int, body map[string]any, terr *mcp.ToolError, handled bool) {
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
	// get 返回字符串标量；JSON number 也按十进制文本返回（issue number/limit 等
	// 在 schema 中是 integer，MCP 客户端会传 JSON number 而不是字符串）。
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
	getText := func(k string) string {
		raw, ok := a[k]
		if !ok {
			return ""
		}
		var text string
		if err := json.Unmarshal(raw, &text); err != nil {
			return ""
		}
		return text
	}
	getNullableText := func(k string) (any, bool) {
		raw, ok := a[k]
		if !ok {
			return nil, false
		}
		if string(raw) == "null" {
			return nil, true
		}
		var text string
		if err := json.Unmarshal(raw, &text); err != nil {
			return nil, false
		}
		return text, true
	}
	has := func(k string) bool { _, ok := a[k]; return ok }
	getBool := func(k string) (bool, bool, *mcp.ToolError) {
		raw, ok := a[k]
		if !ok {
			return false, false, nil
		}
		var b bool
		if err := json.Unmarshal(raw, &b); err != nil {
			return false, true, badToolArgs(k + " 必须是布尔值")
		}
		return b, true, nil
	}
	getStrings := func(k string) ([]string, bool, *mcp.ToolError) {
		raw, ok := a[k]
		if !ok {
			return nil, false, nil
		}
		var xs []string
		if err := json.Unmarshal(raw, &xs); err != nil {
			return nil, true, badToolArgs(k + " 必须是字符串数组")
		}
		return xs, true, nil
	}
	required := func(keys ...string) *mcp.ToolError {
		for _, k := range keys {
			if !has(k) || get(k) == "" {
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
	esc := url.PathEscape
	issuePath := func() (string, *mcp.ToolError) {
		if err := required("workId"); err != nil {
			return "", err
		}
		number := get("number")
		if number == "" {
			return "", badToolArgs("缺少必填参数 number")
		}
		return "/api/works/" + esc(get("workId")) + "/issues/" + esc(number), nil
	}

	switch name {
	// ---- read ----
	case "yaji_list_my_issues":
		q := url.Values{"summary": {"true"}}
		for _, k := range []string{"role", "workId", "state", "limit", "cursor"} {
			if v := get(k); v != "" {
				q.Set(k, v)
			}
		}
		status, body, terr = do("GET", "/api/me/issues?"+q.Encode(), nil)
	case "yaji_list_issues":
		if err := required("workId"); err != nil {
			return 0, nil, err, true
		}
		q := url.Values{}
		for _, k := range []string{"state", "author", "label", "limit", "cursor"} {
			if v := get(k); v != "" {
				q.Set(k, v)
			}
		}
		path := "/api/works/" + esc(get("workId")) + "/issues"
		if len(q) > 0 {
			path += "?" + q.Encode()
		}
		status, body, terr = do("GET", path, nil)
	case "yaji_get_issue":
		if issueID := get("issueId"); issueID != "" {
			status, body, terr = do("GET", "/api/issues/"+esc(issueID), nil)
		} else {
			path, perr := issuePath()
			if perr != nil {
				return 0, nil, perr, true
			}
			status, body, terr = do("GET", path, nil)
		}
	case "yaji_list_issue_labels":
		if err := required("workId"); err != nil {
			return 0, nil, err, true
		}
		status, body, terr = do("GET", "/api/works/"+esc(get("workId"))+"/labels", nil)
	case "yaji_get_notification_preferences":
		status, body, terr = do("GET", "/api/me/notifications/preferences", nil)
	case "yaji_set_notification_preferences":
		status, body, terr = do("PUT", "/api/me/notifications/preferences", map[string]any{"muted": a["muted"]})
	case "yaji_list_notifications":
		q := url.Values{}
		if unreadOnly, ok, berr := getBool("unreadOnly"); berr != nil {
			return 0, nil, berr, true
		} else if ok && unreadOnly {
			q.Set("unreadOnly", "1")
		}
		for _, k := range []string{"limit", "cursor"} {
			if v := get(k); v != "" {
				q.Set(k, v)
			}
		}
		path := "/api/me/notifications"
		if len(q) > 0 {
			path += "?" + q.Encode()
		}
		status, body, terr = do("GET", path, nil)
	case "yaji_mark_notification_read":
		ids, _, ierr := getStrings("ids")
		if ierr != nil {
			return 0, nil, ierr, true
		}
		all, _, berr := getBool("all")
		if berr != nil {
			return 0, nil, berr, true
		}
		if len(ids) == 0 && !all {
			return 0, nil, badToolArgs("必须提供 ids 或 all=true"), true
		}
		payload := map[string]any{"all": all}
		if len(ids) > 0 {
			payload["ids"] = ids
		}
		status, body, terr = do("POST", "/api/me/notifications/read", payload)
	case "yaji_list_my_reports":
		q := url.Values{}
		for _, k := range []string{"limit", "cursor"} {
			if v := get(k); v != "" {
				q.Set(k, v)
			}
		}
		path := "/api/me/reports"
		if len(q) > 0 {
			path += "?" + q.Encode()
		}
		status, body, terr = do("GET", path, nil)

	// ---- feedback ----
	case "yaji_create_issue":
		if err := required("workId", "title"); err != nil {
			return 0, nil, err, true
		}
		payload := map[string]any{"title": getText("title")}
		if has("body") {
			payload["body"] = getText("body")
		}
		if v := get("visibility"); v != "" {
			payload["visibility"] = v
		}
		if v := get("versionContextId"); v != "" {
			payload["versionContextId"] = v
		}
		status, body, terr = do("POST", "/api/works/"+esc(get("workId"))+"/issues", payload)
	case "yaji_comment_issue":
		if err := required("issueId", "body"); err != nil {
			return 0, nil, err, true
		}
		status, body, terr = do("POST", "/api/issues/"+esc(get("issueId"))+"/comments", map[string]any{"body": getText("body")})
	case "yaji_update_issue":
		path, perr := issuePath()
		if perr != nil {
			return 0, nil, perr, true
		}
		payload := map[string]any{}
		for _, k := range []string{"title", "body"} {
			if has(k) {
				payload[k] = getText(k)
			}
		}
		if v := get("state"); v != "" {
			payload["state"] = v
		}
		if v := get("stateReason"); v != "" {
			payload["stateReason"] = v
		}
		if len(payload) == 0 {
			return 0, nil, badToolArgs("至少提供 title/body/state 之一"), true
		}
		status, body, terr = do("PATCH", path, payload)
	case "yaji_submit_report":
		if err := required("workId", "category", "detail"); err != nil {
			return 0, nil, err, true
		}
		payload := map[string]any{"category": get("category"), "detail": get("detail")}
		for _, k := range []string{"versionId", "targetType", "targetId"} {
			if v := get(k); v != "" {
				payload[k] = v
			}
		}
		status, body, terr = do("POST", "/api/works/"+esc(get("workId"))+"/reports", payload)

	// ---- publish ----
	case "yaji_manage_issue":
		if has("expectedSnapshot") && get("action") != "resolve" {
			return 0, nil, badToolArgs("问题预览只适用于 resolve"), true
		}
		if action := get("action"); action != "" {
			if action != "resolve" {
				return 0, nil, badToolArgs("action 只支持 resolve"), true
			}
			if err := required("workId", "number", "fixedVersionId"); err != nil {
				return 0, nil, err, true
			}
			for _, k := range []string{"locked", "labels", "assignees", "visibility", "deleted"} {
				if has(k) {
					return 0, nil, badToolArgs("action=resolve 不接受其它管理字段：" + k), true
				}
			}
			reason := get("reason")
			if reason == "" {
				reason = "completed"
			}
			if reason != "completed" {
				return 0, nil, badToolArgs("resolve 只接受 closed/completed"), true
			}
			workID := get("workId")
			number, nerr := strconv.Atoi(get("number"))
			if nerr != nil || number < 1 {
				return 0, nil, badToolArgs("number 必须是正整数"), true
			}
			if has("expectedSnapshot") {
				status, body, terr = do("PATCH", "/api/works/"+esc(workID)+"/issues/"+strconv.Itoa(number), map[string]any{"state": "closed", "stateReason": reason, "fixedVersionId": get("fixedVersionId"), "expectedSnapshot": a["expectedSnapshot"]})
				return status, body, terr, true
			}
			work, werr := s.getWork(r.Context(), workID)
			if werr != nil {
				return 0, nil, toolErr("not_found", "作品不存在或不可见", errorNextSteps("not_found")), true
			}
			issue, ierr := s.resolveIssue(r, work.ID, get("number"))
			if ierr != nil {
				return 0, nil, issueToolError(ierr), true
			}
			if actor == nil || actor.User.ID != work.OwnerID {
				return 0, nil, toolErr("forbidden", "resolve 需要作品所有者与 yaji:publish", errorNextSteps("forbidden")), true
			}
			updated, rerr := s.issueService().ResolveIssue(r.Context(), issues.ResolveIssueInput{
				WorkID: work.ID, IssueID: issue.ID, ActorID: actor.User.ID,
				ActorDisplayName: actor.User.DisplayName, FixedVersionID: get("fixedVersionId"),
				Reason: reason, Now: time.Now().UTC(),
			})
			if rerr != nil {
				return 0, nil, issueToolError(rerr), true
			}
			s.audit(r, "issue.resolve", "issue", issue.ID, "success", "", map[string]any{
				"workId": work.ID, "number": issue.Number, "stateReason": reason,
				"fixedVersionId": get("fixedVersionId"), "command": "resolve",
			})
			view := s.buildIssueView(r, work, updated)
			body := map[string]any{
				"issue": view,
				"outcome": map[string]any{
					"kind": "applied", "issueId": updated.ID, "workId": work.ID,
					"state": updated.State, "stateReason": reason, "fixedVersionId": get("fixedVersionId"),
				},
			}
			if op := httpx.OperationID(r.Context()); op != "" {
				body["operationId"] = op
			}
			setOperationResult(r, map[string]any{"issueId": updated.ID, "workId": work.ID, "status": "closed"})
			return http.StatusOK, body, nil, true
		}
		path, perr := issuePath()
		if perr != nil {
			return 0, nil, perr, true
		}
		payload := map[string]any{}
		if locked, ok, berr := getBool("locked"); berr != nil {
			return 0, nil, berr, true
		} else if ok {
			payload["locked"] = locked
		}
		if deleted, ok, berr := getBool("deleted"); berr != nil {
			return 0, nil, berr, true
		} else if ok {
			payload["deleted"] = deleted
		}
		if v := get("visibility"); v != "" {
			payload["visibility"] = v
		}
		if v, ok := getNullableText("fixedVersionId"); ok {
			payload["fixedVersionId"] = v
		}
		if labels, ok, serr := getStrings("labels"); serr != nil {
			return 0, nil, serr, true
		} else if ok {
			payload["labels"] = labels
		}
		if assignees, ok, serr := getStrings("assignees"); serr != nil {
			return 0, nil, serr, true
		} else if ok {
			payload["assignees"] = assignees
		}
		if len(payload) == 0 {
			return 0, nil, badToolArgs("至少提供 locked/labels/assignees/visibility/fixedVersionId/deleted 之一"), true
		}
		status, body, terr = do("PATCH", path, payload)
	case "yaji_manage_issue_labels":
		if err := required("workId", "action"); err != nil {
			return 0, nil, err, true
		}
		base := "/api/works/" + esc(get("workId")) + "/labels"
		switch action := get("action"); action {
		case "create":
			if err := required("name"); err != nil {
				return 0, nil, err, true
			}
			payload := map[string]any{"name": get("name")}
			if v := get("color"); v != "" {
				payload["color"] = v
			}
			if v := get("description"); v != "" {
				payload["description"] = v
			}
			status, body, terr = do("POST", base, payload)
		case "update":
			if err := required("labelId"); err != nil {
				return 0, nil, err, true
			}
			payload := map[string]any{}
			for _, k := range []string{"name", "color", "description"} {
				if v := get(k); v != "" {
					payload[k] = v
				}
			}
			if len(payload) == 0 {
				return 0, nil, badToolArgs("update 至少提供 name/color/description 之一"), true
			}
			status, body, terr = do("PATCH", base+"/"+esc(get("labelId")), payload)
		case "delete":
			if err := required("labelId"); err != nil {
				return 0, nil, err, true
			}
			status, body, terr = do("DELETE", base+"/"+esc(get("labelId")), nil)
		default:
			return 0, nil, badToolArgs("action 必须是 create/update/delete"), true
		}

	// ---- admin ----
	case "yaji_list_reports":
		q := url.Values{}
		for _, k := range []string{"status", "category", "workId", "limit", "cursor"} {
			if v := get(k); v != "" {
				q.Set(k, v)
			}
		}
		path := "/api/admin/reports"
		if len(q) > 0 {
			path += "?" + q.Encode()
		}
		status, body, terr = do("GET", path, nil)
	case "yaji_admin_decide_report":
		if err := required("reportId", "decision", "internalReason"); err != nil {
			return 0, nil, err, true
		}
		payload := map[string]any{"decision": get("decision"), "internalReason": get("internalReason")}
		if v := get("resolution"); v != "" {
			payload["resolution"] = v
		}
		status, body, terr = do("POST", "/api/admin/reports/"+esc(get("reportId"))+"/decide", payload)
	case "yaji_admin_moderate_issue":
		if err := required("issueId", "action", "reason"); err != nil {
			return 0, nil, err, true
		}
		switch action := get("action"); action {
		case "hide", "unhide":
			status, body, terr = do("POST", "/api/admin/issues/"+esc(get("issueId"))+"/moderate",
				map[string]any{"action": action, "reason": get("reason")})
		case "delete_comment":
			if err := required("commentId"); err != nil {
				return 0, nil, err, true
			}
			status, body, terr = do("DELETE",
				"/api/admin/issues/"+esc(get("issueId"))+"/comments/"+esc(get("commentId")),
				map[string]any{"reason": get("reason")})
		default:
			return 0, nil, badToolArgs("action 必须是 hide/unhide/delete_comment"), true
		}
	case "yaji_get_mirror_status":
		status, body, terr = do("GET", "/api/admin/mirror", nil)

	default:
		return 0, nil, nil, false
	}
	if terr != nil {
		return status, nil, terr, true
	}
	return status, body, nil, true
}

// P2ToolStatus 返回 P2 工具对外状态（body 内显式 status 优先，由 toolStatus 处理）。
func P2ToolStatus(name string, body map[string]any) string {
	switch name {
	case "yaji_create_issue", "yaji_submit_report":
		if issue, ok := body["issue"].(map[string]any); ok {
			if state, ok := issue["state"].(string); ok && state != "" {
				return state
			}
		}
		return "open"
	case "yaji_comment_issue":
		return "commented"
	case "yaji_update_issue":
		return "updated"
	case "yaji_manage_issue", "yaji_manage_issue_labels", "yaji_admin_moderate_issue":
		return "ok"
	case "yaji_mark_notification_read":
		return "read"
	case "yaji_admin_decide_report":
		if report, ok := body["report"].(map[string]any); ok {
			if status, ok := report["status"].(string); ok && status != "" {
				return status
			}
		}
		return "decided"
	case "yaji_get_mirror_status":
		if configured, ok := body["configured"].(bool); ok && !configured {
			return "unconfigured"
		}
		if healthy, ok := body["healthy"].(bool); ok && !healthy {
			return "unhealthy"
		}
		return "ok"
	case "yaji_get_notification_preferences", "yaji_set_notification_preferences", "yaji_list_my_issues", "yaji_list_issues", "yaji_get_issue", "yaji_list_issue_labels", "yaji_list_notifications",
		"yaji_list_my_reports", "yaji_list_reports":
		return "ok"
	default:
		return ""
	}
}

// P2ToolNextSteps 返回 P2 工具的下一步建议（§5 nextSteps 冻结映射）。
func P2ToolNextSteps(name, status string) []string {
	switch name {
	case "yaji_list_my_issues":
		return []string{"按 id 调用 yaji_get_issue(issueId)，同号不同作品需先核对 workId", "只有个人材料和实际复验结果才能说明本人复验情况"}
	case "yaji_list_issues":
		return []string{"用 yaji_get_issue 按 workId+number 读取详情", "公开 Issue 匿名可读；内部 Issue 仅参与者/所有者可见"}
	case "yaji_get_issue":
		return []string{"用 yaji_comment_issue 参与讨论；作者用 yaji_update_issue 编辑/关闭/重开", "锁定 Issue 仅所有者/管理员可评论"}
	case "yaji_list_issue_labels":
		return []string{"所有者用 yaji_manage_issue_labels 增删改标签，再用 yaji_manage_issue 关联标签"}
	case "yaji_get_notification_preferences":
		return []string{"仅在本人授权后，用 yaji_set_notification_preferences 提交保留其他选项的完整列表"}
	case "yaji_set_notification_preferences":
		return []string{"用 yaji_get_notification_preferences 核对静音设置，已有通知仍保留"}
	case "yaji_list_notifications":
		return []string{"查询到此为止。仅在用户授权标记已读后用 yaji_mark_notification_read", "notification payload 不含举报人/内部理由/私有来源"}
	case "yaji_mark_notification_read":
		return []string{"用 yaji_list_notifications?unreadOnly=true 复核未读数"}
	case "yaji_list_my_reports":
		return []string{"举报处置状态由管理员决定；提交者视角不含 internalReason", "新举报用 yaji_submit_report（参数为 category/detail）"}
	case "yaji_create_issue":
		return []string{"用 yaji_get_issue 读取新 Issue；匿名可见性取决于作品与 Issue visibility", "内部 Issue 需要参与者身份才能被读取"}
	case "yaji_comment_issue":
		return []string{"用 yaji_get_issue 查看时间线；锁定后只有所有者/管理员可评论"}
	case "yaji_update_issue":
		return []string{"关闭需 stateReason；重开清空 stateReason", "用 yaji_get_issue 复核状态"}
	case "yaji_submit_report":
		return []string{"用 yaji_list_my_reports 查询举报状态；话题/回复举报需提供 targetType 与 targetId", "举报不会自动隐藏内容；提交者只看到 resolution，不含 internalReason"}
	case "yaji_manage_issue":
		return []string{"用 yaji_get_issue 复核 locked/labels/assignees/visibility/fixedVersionId", "管理员违规处置走 yaji_admin_moderate_issue，不能替作者做产品决策"}
	case "yaji_manage_issue_labels":
		return []string{"用 yaji_list_issue_labels 复核标签列表；标签名大小写不敏感唯一"}
	case "yaji_list_reports":
		return []string{"用 yaji_admin_decide_report 处置；终态不能重复处置", "举报治理不自动下架/撤回/关闭 Issue"}
	case "yaji_admin_decide_report":
		return []string{"用 yaji_list_reports 复核状态；internalReason 不进入提交者可见回复", "如涉及违规内容，另走 yaji_admin_takedown_work 并保留审计"}
	case "yaji_admin_moderate_issue":
		return []string{"用 yaji_get_issue 复核 hidden 状态；管理员不能关闭/重开/加标签/改可见性", "删除评论保留审计；所有者可读内部/隐藏 Issue"}
	case "yaji_get_mirror_status":
		if status == "unconfigured" {
			return []string{"配置 YAJI_MIRROR_STATUS_URL 后才能探测镜像健康"}
		}
		return []string{"healthy=false 时检查 lastError 与镜像 /api/mirror/status", "镜像不可达时 origin_unavailable：先确认镜像部署与网络"}
	default:
		return nil
	}
}

// P2ErrorNextSteps 为 P2 错误码补充可执行 nextSteps（§5 冻结映射 + 具体修复动作）。
func P2ErrorNextSteps(code string) []string {
	switch code {
	case "unauthorized":
		return []string{"先调用 yaji_whoami 确认身份", "需要新授权时重新 OAuth 授权（不要复用过期令牌）"}
	case "insufficient_scope", "forbidden":
		return []string{"检查所需 scope：issue/举报写操作需 yaji:feedback，所有者管理需 yaji:publish，治理需 yaji:admin", "确认当前账号角色与资源所有权"}
	case "report_not_found":
		return []string{"用 yaji_list_my_reports 查自己的举报；管理员用 yaji_list_reports 复核", "私有/已删除举报对无权者不暴露存在性"}
	case "issue_not_found", "comment_not_found", "not_found":
		return []string{"用 yaji_list_issues 或 yaji_get_work 核对对象 ID 与可见性", "私有/内部/已删除资源对无权者不暴露存在性"}
	case "issue_locked":
		return []string{"Issue 已锁定：仅作品所有者/管理员可评论", "所有者用 yaji_manage_issue 解锁后重试"}
	case "issues_disabled":
		return []string{"作品已关闭 Issues：所有者需在作品设置中重新启用", "只读历史 Issue 仍可按可见性读取"}
	case "report_not_open":
		return []string{"举报已是终态，不能重复处置", "用 yaji_list_reports 查看最新状态"}
	case "work_archived":
		return []string{"作品已归档只读：先 yaji_unarchive_work 再写", "归档不撤销已签发票据"}
	case "work_taken_down":
		return []string{"作品已下架：用 yaji_get_work_moderation 查看治理状态", "下架期间写操作全部拒绝；恢复需管理员"}
	case "work_quarantined":
		return []string{"版本已隔离：用 yaji_get_work_moderation 查看隔离动作", "恢复需管理员携带 actionId"}
	case "rate_limited":
		return []string{"同一用户同一作品 24h 新建 Issue ≤10、评论 ≤50；避免重复提交", "稍后再试或让所有者先处理既有 Issue"}
	case "invalid_cursor":
		return []string{"使用上一页返回的 nextCursor 原样请求；不要自行构造游标"}
	case "invalid":
		return []string{"检查参数：标题 2–120、正文 ≤8000、评论 ≤4000、举报 detail 10–4000", "可见性只能 public/internal；私有作品不能创建公开 Issue"}
	case "invalid_state":
		return []string{"刷新对象状态后按允许的动作重试（报错不代表已成功）", "用 yaji_get_issue / yaji_list_reports 复核当前状态"}
	case "origin_unavailable":
		return []string{"镜像不可用：用 yaji_get_mirror_status 检查 configured/healthy/lastError", "确认 YAJI_MIRROR_ORIGIN 与镜像部署后重试"}
	case "mirror_integrity_error":
		return []string{"镜像缓存损坏：用 yaji_get_mirror_status 查看 staleItems/lastError 并通知运维 purge", "不得把损坏字节当作有效内容返回"}
	case "method_not_allowed", "invalid_mirror_token":
		return []string{"镜像只读：写请求返回 405；purge 需要 YAJI_MIRROR_ADMIN_TOKEN Bearer"}
	default:
		return nil
	}
}
