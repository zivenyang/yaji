package api

// P3 运营统计 MCP/HTTP 单元测试（无 DB）：
//   - P3Tools 的两个工具名称/scope/inputSchema 与契约 §7 一致；
//   - DispatchP3Tool 的未授权、缺参、未知工具与非法 JSON 边界；
//   - P3ToolStatus/P3ToolNextSteps/P3ErrorNextSteps 的 nextSteps 映射；
//   - 统计输出结构（JSON 字段）不得含个体访客字段。
//
// 真实权限/数字/CSV/DB 语义由 p3_analytics_integration_test.go 与 scripts/p3-e2e.sh 覆盖；
// 本文件不依赖数据库、不跳过，缺失实现即失败。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"yaji/internal/auth"
	"yaji/internal/mcp"
	"yaji/internal/model"
)

func p3ToolNames(tools []mcp.Tool) []string {
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	sort.Strings(names)
	return names
}

func TestP3ToolsDefinition(t *testing.T) {
	s := &Server{}
	tools := s.P3Tools()
	if len(tools) != 2 {
		t.Fatalf("P3 MCP 工具应为 2 个，实际 %d：%v", len(tools), p3ToolNames(tools))
	}
	if got, want := strings.Join(p3ToolNames(tools), ","), "yaji_get_account_analytics,yaji_get_work_analytics"; got != want {
		t.Fatalf("P3 工具集合不符：got=%s want=%s", got, want)
	}
	byName := map[string]mcp.Tool{}
	for _, tool := range tools {
		byName[tool.Name] = tool
		if tool.Scope != auth.ScopeRead {
			t.Fatalf("%s scope 必须为 %s（契约 §7），实际 %q", tool.Name, auth.ScopeRead, tool.Scope)
		}
		if strings.TrimSpace(tool.Description) == "" {
			t.Fatalf("%s 缺少 description", tool.Name)
		}
	}
	// 账户级：range 可选、枚举 7d/30d/90d、无必填字段。
	account := byName["yaji_get_account_analytics"]
	if account.InputSchema["type"] != "object" {
		t.Fatalf("账户统计 inputSchema.type 应为 object：%v", account.InputSchema)
	}
	if _, hasRequired := account.InputSchema["required"]; hasRequired {
		t.Fatalf("账户统计不应有必填参数：%v", account.InputSchema["required"])
	}
	props, _ := account.InputSchema["properties"].(map[string]any)
	rangeSchema, _ := props["range"].(map[string]any)
	enum, _ := rangeSchema["enum"].([]string)
	if strings.Join(enum, ",") != "7d,30d,90d" {
		t.Fatalf("账户统计 range 枚举不符：%v", rangeSchema["enum"])
	}
	// 作品级：workId 必填 + range 可选。
	work := byName["yaji_get_work_analytics"]
	required, _ := work.InputSchema["required"].([]string)
	if len(required) != 1 || required[0] != "workId" {
		t.Fatalf("作品统计 required 必须为 [workId]：%v", work.InputSchema["required"])
	}
	workProps, _ := work.InputSchema["properties"].(map[string]any)
	if workProps["workId"] == nil || workProps["range"] == nil {
		t.Fatalf("作品统计 schema 缺少 workId/range：%v", workProps)
	}
	// P3 输出结构不得含个体访客字段。
	raw, _ := json.Marshal(tools)
	lower := strings.ToLower(string(raw))
	for _, forbidden := range []string{"visitor_key", "visitorkey", "actor_id", "actorid", "useragent", "user-agent"} {
		if strings.Contains(lower, forbidden) {
			t.Fatalf("P3 工具定义泄露个体访客字段 %s：%s", forbidden, string(raw))
		}
	}
}

func TestP3DispatchUnauthorizedAndInvalidArgs(t *testing.T) {
	s := &Server{}
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)

	// 未授权（actor=nil）必须先拒绝，且给出可执行的 nextSteps；不得触碰 Store。
	status, body, terr, handled := s.DispatchP3Tool(req, nil, "yaji_get_account_analytics", json.RawMessage(`{}`))
	if !handled {
		t.Fatal("P3 工具应被 DispatchP3Tool 接管")
	}
	if status != 0 || body != nil || terr == nil {
		t.Fatalf("未授权应只返回 ToolError：status=%d body=%v terr=%+v", status, body, terr)
	}
	if terr.Code != "unauthorized" {
		t.Fatalf("未授权 code 期望 unauthorized，实际 %q", terr.Code)
	}
	if len(terr.NextSteps) == 0 {
		t.Fatal("未授权错误必须带 nextSteps（契约 §7 失败给真实 code + nextSteps）")
	}

	actor := &auth.Actor{User: model.User{ID: "usr_p3_unit", Role: "member", Status: "active"}, AuthType: auth.AuthCookie}

	// 作品统计缺 workId：参数错误，不进入 HTTP 内部调用（无需 DB）。
	status, body, terr, handled = s.DispatchP3Tool(req, actor, "yaji_get_work_analytics", json.RawMessage(`{"range":"7d"}`))
	if !handled || terr == nil || terr.Code != "invalid_params" {
		t.Fatalf("缺 workId 期望 invalid_params：handled=%v status=%d body=%v terr=%+v", handled, status, body, terr)
	}

	// arguments 不是 JSON 对象：invalid_params。
	_, _, terr, handled = s.DispatchP3Tool(req, actor, "yaji_get_account_analytics", json.RawMessage(`[]`))
	if !handled || terr == nil || terr.Code != "invalid_params" {
		t.Fatalf("数组参数期望 invalid_params：handled=%v terr=%+v", handled, terr)
	}
	_, _, terr, handled = s.DispatchP3Tool(req, actor, "yaji_get_account_analytics", json.RawMessage(`"not-json"`))
	if !handled || terr == nil || terr.Code != "invalid_params" {
		t.Fatalf("字符串参数期望 invalid_params：handled=%v terr=%+v", handled, terr)
	}

	// 非 P3 工具不应被接管（交给 P2/P1 链）。
	_, _, terr, handled = s.DispatchP3Tool(req, actor, "yaji_get_work", json.RawMessage(`{"workId":"wk_x"}`))
	if handled || terr != nil {
		t.Fatalf("非 P3 工具不应被 P3 dispatch 接管：handled=%v terr=%+v", handled, terr)
	}
}

func TestP3ToolStatusAndNextSteps(t *testing.T) {
	for _, name := range []string{"yaji_get_account_analytics", "yaji_get_work_analytics"} {
		if got := P3ToolStatus(name, map[string]any{}); got != "ok" {
			t.Fatalf("%s 成功状态应为 ok，实际 %q", name, got)
		}
		if steps := P3ToolNextSteps(name, "ok"); len(steps) == 0 {
			t.Fatalf("%s 必须返回下一步建议", name)
		}
	}
	if got := P3ToolStatus("unknown", map[string]any{}); got != "" {
		t.Fatalf("未知工具状态应为空，实际 %q", got)
	}
	if steps := P3ToolNextSteps("unknown", ""); steps != nil {
		t.Fatalf("未知工具 nextSteps 应为 nil，实际 %v", steps)
	}
}

func TestP3ErrorNextSteps(t *testing.T) {
	// P3 专属提示只覆盖 invalid_range；其余错误码走通用 errorNextSteps
	// （mcp_backend.go），不得返回空 nextSteps（契约 §7：失败给真实 code + nextSteps）。
	steps := P3ErrorNextSteps("invalid_range")
	if len(steps) == 0 || !strings.Contains(strings.Join(steps, " "), "7d") {
		t.Fatalf("invalid_range 必须提示合法 7d/30d/90d，实际 %v", steps)
	}
	if steps := P3ErrorNextSteps("totally_unknown"); steps != nil {
		t.Fatalf("未知错误码 P3 专属提示应为 nil，实际 %v", steps)
	}
	// 通用 nextSteps 覆盖统计工具的 forbidden/not_found/unauthorized（MCP 失败响应）。
	for _, code := range []string{"forbidden", "not_found", "unauthorized", "insufficient_scope"} {
		got := errorNextSteps(code)
		if len(got) == 0 {
			t.Fatalf("错误码 %s 经通用 nextSteps 也必须可执行（契约 §7），实际为空", code)
		}
	}
	if got := strings.Join(errorNextSteps("forbidden"), " "); !strings.Contains(got, "所有者") && !strings.Contains(got, "授权") {
		t.Fatalf("forbidden nextSteps 应说明所有权/scope：%v", got)
	}
}

// TestP3AnalyticsResponseShapesDoNotLeakVisitors 锁定两份响应结构体 JSON 字段：
// 只允许聚合指标与 work 元数据，出现 visitor/actor/IP/UA 字段即失败。
func TestP3AnalyticsResponseShapesDoNotLeakVisitors(t *testing.T) {
	shapes := []any{
		DailyMetrics{},
		analyticsPoint{},
		analyticsConversion{},
		accountWorkItem{},
		accountAnalyticsResponse{},
		workAnalyticsWork{},
		workVersionAnalytics{},
		workReferrerAnalytics{},
		workAnalyticsResponse{},
	}
	for _, shape := range shapes {
		raw, err := json.Marshal(shape)
		if err != nil {
			t.Fatalf("序列化响应结构失败：%v", err)
		}
		lower := strings.ToLower(string(raw))
		for _, forbidden := range []string{"visitor", "actor_id", "actorid", "useragent", "user-agent", "ip_address", "raw_url"} {
			if strings.Contains(lower, forbidden) {
				t.Fatalf("统计响应结构 %T 出现个体访客字段 %s：%s", shape, forbidden, raw)
			}
		}
	}
	// 每日指标必须且只能有契约的十项 + day，防止字段漂移。
	raw, _ := json.Marshal(DailyMetrics{})
	var metrics map[string]any
	if err := json.Unmarshal(raw, &metrics); err != nil {
		t.Fatalf("DailyMetrics JSON 非法：%v", err)
	}
	want := []string{"bookmarks", "comments", "forks", "installers", "installs", "issuesOpened", "likes", "previews", "viewers", "views"}
	keys := make([]string, 0, len(metrics))
	for key := range metrics {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	if strings.Join(keys, ",") != strings.Join(want, ",") {
		t.Fatalf("DailyMetrics 字段与契约不符：got=%v want=%v", keys, want)
	}
}

func TestSafeCSVTextFormulaInjection(t *testing.T) {
	cases := map[string]string{
		"正常作品":       "正常作品",
		"=1+1":       "'=1+1",
		"+cmd":       "'+cmd",
		"-2":         "'-2",
		"@SUM(A1)":   "'@SUM(A1)",
		"\tlead tab": "'\tlead tab",
		"中文=尾":       "中文=尾",
	}
	for in, want := range cases {
		if got := safeCSVText(in); got != want {
			t.Fatalf("safeCSVText(%q)=%q，期望 %q", in, got, want)
		}
	}
}
