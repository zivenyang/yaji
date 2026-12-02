package api

// P3 运营统计 MCP 工具（docs/publish-model-p3-plan.md §7）。
//
// 与 HTTP 完全同一实现：通过 internalCall 调用 /api/me/analytics 与
// /api/works/{workId}/analytics，权限/范围校验/缓存/错误码一致；不返回个体访客。
import (
	"encoding/json"
	"net/http"
	"net/url"

	"yaji/internal/auth"
	"yaji/internal/mcp"
)

// P3Tools 返回 P3 新增 MCP 工具定义。
func (s *Server) P3Tools() []mcp.Tool {
	t := func(name, desc, scope string, schema map[string]any) mcp.Tool {
		return mcp.Tool{Name: name, Description: desc, Scope: scope, InputSchema: schema}
	}
	rangeProp := map[string]any{
		"type":        "string",
		"enum":        []string{"7d", "30d", "90d"},
		"description": "统计范围（UTC 自然日，默认 30d）",
	}
	return []mcp.Tool{
		t("yaji_get_account_analytics",
			"读取当前账号的运营统计总览：range=7d|30d|90d，UTC 日聚合、按作品排序；只返回聚合，不返回访客标识。",
			auth.ScopeRead, objSchema(map[string]any{"range": rangeProp})),
		t("yaji_get_work_analytics",
			"读取单作品运营统计（owner/admin）：趋势、版本分布、来源 Top10、最近 30 天明细；owner-only，不返回访客标识。",
			auth.ScopeRead, objSchema(map[string]any{
				"workId": strSchema("作品 ID"),
				"range":  rangeProp,
			}, "workId")),
	}
}

// IsReadOnlyAnalyticsTool 标记只读 P3 统计工具：不进入写幂等/结果持久化，
// 避免删除作品或留存清理后仍能重放旧聚合。
func IsReadOnlyAnalyticsTool(name string) bool {
	switch name {
	case "yaji_get_account_analytics", "yaji_get_work_analytics":
		return true
	default:
		return false
	}
}

// DispatchP3Tool 把 P3 工具参数映射为 HTTP 内部调用。
func (s *Server) DispatchP3Tool(r *http.Request, actor *auth.Actor, name string, args json.RawMessage) (status int, body map[string]any, terr *mcp.ToolError, handled bool) {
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
	get := func(k string) string {
		raw, ok := a[k]
		if !ok {
			return ""
		}
		var v string
		if err := json.Unmarshal(raw, &v); err != nil {
			return ""
		}
		return v
	}
	rangeParam := url.Values{}
	if raw, ok := a["range"]; ok {
		var v string
		if err := json.Unmarshal(raw, &v); err != nil {
			return 0, nil, badToolArgs("range 必须是字符串 7d/30d/90d"), true
		}
		if v != "" {
			rangeParam.Set("range", v)
		}
	}
	switch name {
	case "yaji_get_account_analytics":
		path := "/api/me/analytics"
		if len(rangeParam) > 0 {
			path += "?" + rangeParam.Encode()
		}
		status, body, terr = s.internalCall(r, http.MethodGet, path, nil, "")
		return status, body, terr, true
	case "yaji_get_work_analytics":
		workID := get("workId")
		if workID == "" {
			return 0, nil, badToolArgs("缺少必填参数 workId"), true
		}
		path := "/api/works/" + url.PathEscape(workID) + "/analytics"
		if len(rangeParam) > 0 {
			path += "?" + rangeParam.Encode()
		}
		status, body, terr = s.internalCall(r, http.MethodGet, path, nil, "")
		return status, body, terr, true
	default:
		return 0, nil, nil, false
	}
}

// P3ToolStatus 返回 P3 工具的对外状态。
func P3ToolStatus(name string, body map[string]any) string {
	switch name {
	case "yaji_get_account_analytics", "yaji_get_work_analytics":
		return "ok"
	default:
		return ""
	}
}

// P3ToolNextSteps 返回 P3 工具的下一步建议。
func P3ToolNextSteps(name, status string) []string {
	switch name {
	case "yaji_get_account_analytics":
		return []string{"用返回的 works[].workId 调用 yaji_get_work_analytics 查看单作品趋势/版本/来源", "统计为 UTC 日聚合，页面/结果中的 dataThrough 是最后聚合日，不是实时值"}
	case "yaji_get_work_analytics":
		return []string{"用 range=7d/30d/90d 切换窗口；recent 固定最近 30 天", "导出 CSV 用 Web owner 会话；MCP 不返回个体访客，导出也仅聚合"}
	default:
		return nil
	}
}

// P3ErrorNextSteps 为统计相关错误码提供可执行下一步。
func P3ErrorNextSteps(code string) []string {
	switch code {
	case "invalid_range":
		return []string{"range 只接受 7d、30d、90d；省略时默认 30d"}
	default:
		// forbidden/not_found/unauthorized 由通用 nextSteps 处理，避免影响非统计工具。
		return nil
	}
}
