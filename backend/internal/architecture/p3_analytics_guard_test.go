package architecture_test

// P3 运营统计架构守卫（docs/publish-model-p3-plan.md §4/§6/§9）：
//
//  1. P3 HTTP 路由与 docs/api-contract.md 一致（server.go 注册 ⇄ 契约声明，双向）；
//  2. policy 必须声明 read_analytics，且作品级/账户级统计的权限判定只经 policy；
//  3. analytics HTTP handler / MCP P3 工具不得输出个体访客字段（visitor_key/actor_id/
//     UserAgent/IP/原始 URL）——只允许聚合指标；
//  4. 统计 worker 任何聚合/清理失败只记日志/状态，不 panic、不阻断 HTTP 主流程；
//  5. CSV 列与契约冻结顺序一致。
//
// 与 guard_test.go 共用 routeSet/readFileRaw 等解析器；本文件每个守卫都带负控自测，
// 证明"守卫本身可失败"，避免静态门禁变成永远绿的空转。

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"yaji/internal/policy"
)

// p3FrozenRoutes 是 docs/api-contract.md §3.3 冻结的 P3 路由（method + path）。
var p3FrozenRoutes = []string{
	"GET /api/me/analytics",
	"GET /api/me/analytics/export.csv",
	"GET /api/works/{workId}/analytics",
	"GET /api/works/{workId}/analytics/export.csv",
	"GET /api/admin/analytics",
}

// p3RouteViolations 双向校验 P3 路由：server 注册必须被契约文档覆盖，契约中的
// analytics 路由也必须真实注册。返回违规描述（空 = 通过）。
func p3RouteViolations(server, contract map[string]bool) []string {
	var out []string
	for _, raw := range p3FrozenRoutes {
		parts := strings.SplitN(raw, " ", 2)
		method, path := parts[0], normalizeRoute(parts[1])
		if !server[method+" "+path] {
			out = append(out, "server.go 未注册 "+method+" "+path)
		}
		if !documented(contract, method, path) {
			out = append(out, "api-contract.md 未声明 "+method+" "+path)
		}
	}
	// 反向：契约里的任何 analytics 路由都必须在 server 注册；server 里的任何 analytics
	// 路由都必须被契约覆盖（防止只加一方或方法写错）。
	for key := range contract {
		if !strings.Contains(key, "/analytics") || strings.Contains(key, " ") == false {
			continue
		}
		if !server[key] {
			out = append(out, "契约声明但 server 未注册 "+key)
		}
	}
	for key := range server {
		if !strings.Contains(key, "/analytics") {
			continue
		}
		parts := strings.SplitN(key, " ", 2)
		if !documented(contract, parts[0], parts[1]) {
			out = append(out, "server 注册但契约未声明 "+key)
		}
	}
	return out
}

func TestP3RoutesMatchContract(t *testing.T) {
	root := repoRoot(t)
	server, contract := routeSet(root)
	if len(server) == 0 {
		t.Fatal("未从 server.go 解析到 /api 路由（解析器失效，守卫不能空转）")
	}
	if len(contract) == 0 {
		t.Fatal("未从 docs/api-contract.md 解析到路由（解析器失效，守卫不能空转）")
	}
	if v := p3RouteViolations(server, contract); len(v) > 0 {
		t.Fatalf("P3 路由与 api-contract.md 不一致：\n  %s", strings.Join(v, "\n  "))
	}
	// 负控：删掉任一 P3 路由必须被识别（证明守卫可失败）。
	delete(server, "GET /api/me/analytics")
	delete(contract, "GET /api/works/{}/analytics/export.csv")
	negative := p3RouteViolations(server, contract)
	if len(negative) < 2 {
		t.Fatalf("路由守卫负控失败：缺失路由未被识别（%v）", negative)
	}
}

// p3SourceStringLeaks 扫描 Go 源码里的字符串字面量与 JSON tag，报告可能输出
// 个体访客字段的字面量。注释不参与扫描（契约说明可在注释里提到这些字段名）。
func p3SourceStringLeaks(root, rel string) []string {
	var out []string
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, filepath.Join(root, rel), nil, 0)
	if err != nil {
		return []string{rel + "（解析失败）"}
	}
	needles := []string{
		"visitor_key", "visitorKey", "actor_id", "actorId",
		"user-agent", "useragent", "user_agent",
		"remote_addr", "remoteaddr", "client_ip", "clientip",
		"raw_url", "rawurl", "raw url",
	}
	ast.Inspect(parsed, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		lower := strings.ToLower(strings.Trim(lit.Value, "`\""))
		for _, needle := range needles {
			if strings.Contains(lower, needle) {
				out = append(out, rel+" 字符串字面量含个体访客字段 "+needle)
				return true
			}
		}
		return true
	})
	return out
}

// p3AnalyticsOutputFiles 是 P3 新增/修改的对外输出入口（只查非测试源码）。
var p3AnalyticsOutputFiles = []string{
	"backend/internal/api/analytics_handlers.go",
	"backend/internal/api/mcp_p3_tools.go",
	"backend/internal/api/stats_handlers.go",
}

func TestP3AnalyticsOutputsDoNotLeakVisitors(t *testing.T) {
	root := repoRoot(t)
	var violations []string
	for _, rel := range p3AnalyticsOutputFiles {
		if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
			t.Fatalf("P3 输出入口文件缺失 %s：%v", rel, err)
		}
		violations = append(violations, p3SourceStringLeaks(root, rel)...)
	}
	if len(violations) > 0 {
		t.Fatalf("统计接口/MCP 不得输出个体访客字段（只返回聚合）：\n  %s", strings.Join(violations, "\n  "))
	}
	// 负控：临时文件含 json:"visitor_key" 必须被识别。
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.go")
	if err := os.WriteFile(bad, []byte("package api\n\ntype leak struct {\n\tVisitorKey string `json:\"visitor_key\"`\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := p3SourceStringLeaks(dir, "bad.go"); len(got) == 0 {
		t.Fatal("个体访客字段守卫负控失败：含 visitor_key 的文件未被识别")
	}
}

// p3CSVFrozenColumns 是 api-contract.md §3.3 冻结的 CSV 列顺序。
var p3CSVFrozenColumns = []string{
	"work_id", "work_title", "day", "views", "viewers", "previews", "installs",
	"installers", "forks", "likes", "bookmarks", "issues_opened", "comments",
}

var p3CSVColumnRe = regexp.MustCompile(`"([a-z_]+)"`)

// p3CSVHeaderViolations 从 analyticsCSVHeader 声明中提取列名并逐项比对冻结顺序；
// 返回违规（空 = 通过）。负控证明列名/顺序被篡改时必定失败。
func p3CSVHeaderViolations(text string) []string {
	const decl = "analyticsCSVHeader = []string{"
	start := strings.Index(text, decl)
	if start < 0 {
		return []string{"未找到 analyticsCSVHeader 声明"}
	}
	start += len(decl)
	end := strings.Index(text[start:], "}")
	if end < 0 {
		return []string{"analyticsCSVHeader 声明未闭合"}
	}
	header := text[start : start+end]
	matches := p3CSVColumnRe.FindAllStringSubmatch(header, -1)
	if len(matches) != len(p3CSVFrozenColumns) {
		return []string{"CSV 表头列数不符：契约 = " + strings.Join(p3CSVFrozenColumns, ",")}
	}
	var out []string
	for i, m := range matches {
		if m[1] != p3CSVFrozenColumns[i] {
			out = append(out, "CSV 列顺序不符：第 "+m[1]+" 列应为 "+p3CSVFrozenColumns[i])
		}
	}
	return out
}

func TestP3CSVColumnsFrozen(t *testing.T) {
	root := repoRoot(t)
	text := readFile(t, root, "backend/internal/api/analytics_handlers.go")
	if v := p3CSVHeaderViolations(text); len(v) > 0 {
		t.Fatalf("CSV 列与契约 §3.3 冻结列不一致：\n  %s", strings.Join(v, "\n  "))
	}
	if !strings.Contains(text, `yaji-analytics-`) {
		t.Fatal("CSV Content-Disposition 文件名必须为 yaji-analytics-<range>.csv")
	}
	// 负控：篡改表头列名/顺序必须被识别。
	tampered := strings.Replace(text, `"installers", "forks"`, `"installer_count", "forks"`, 1)
	if v := p3CSVHeaderViolations(tampered); len(v) == 0 {
		t.Fatal("CSV 列守卫负控失败：篡改列名未被识别")
	}
	tampered = strings.Replace(text, `"views", "viewers"`, `"viewers", "views"`, 1)
	if v := p3CSVHeaderViolations(tampered); len(v) == 0 {
		t.Fatal("CSV 列守卫负控失败：列顺序被篡改未被识别")
	}
}

// p3WorkerFailureViolations 检查统计包/主站启动路径：失败只记日志/状态，不得
// panic、os.Exit、log.Fatal 或让 HTTP 启动依赖聚合成功。
func p3WorkerFailureViolations(t *testing.T, root string) []string {
	var out []string
	for _, rel := range walkFiles(t, root, "backend/internal/stats", ".go") {
		if isTestFile(rel) {
			continue
		}
		text := readFile(t, root, rel)
		for _, fatal := range []string{"panic(", "os.Exit(", "log.Fatal"} {
			if strings.Contains(text, fatal) {
				out = append(out, rel+" 含致命调用 "+fatal+"（统计失败不得终止进程）")
			}
		}
	}
	worker := readFile(t, root, "backend/internal/stats/worker.go")
	for _, want := range []string{
		"已忽略，不影响主业务",  // 聚合/清理失败降级日志
		"RecordError", // 失败写 analytics_job_state
		"go func()",   // 后台运行，不阻塞主线程
	} {
		if !strings.Contains(worker, want) {
			out = append(out, "worker.go 缺少失败隔离标志 "+want)
		}
	}
	// yajid 启动：worker.Start 不得返回值/阻塞 HTTP 启动；失败由 worker 内部兜底。
	mainText := readFileRaw(root, "backend/cmd/yajid/main.go")
	if mainText == "" {
		out = append(out, "backend/cmd/yajid/main.go 缺失或不可读")
	}
	if !strings.Contains(mainText, "analyticsWorker.Start(ctx)") {
		out = append(out, "yajid 未启动统计 worker")
	}
	if strings.Contains(mainText, "analyticsWorker.Start(ctx)\n\tif err") {
		out = append(out, "yajid 把 worker 启动错误当致命错误（应只记日志）")
	}
	// 采集侧：详情/下载记录事件必须走 SafeRecord，且 handler 不因统计失败返回错误。
	service := readFileRaw(root, "backend/internal/api/works_service.go")
	if service == "" {
		out = append(out, "backend/internal/api/works_service.go 缺失或不可读")
	}
	if !strings.Contains(service, "analytics.SafeRecord") {
		out = append(out, "works_service.go 未使用 SafeRecord（统计失败需降级日志）")
	}
	if strings.Contains(service, "recordAnalytics(r *http.Request") &&
		!strings.Contains(service, "if s.Store == nil || s.Cfg == nil") {
		out = append(out, "recordAnalytics 缺少 Store/Cfg 空值保护（单元测试/故障时可能 panic）")
	}
	return out
}

func TestP3StatsWorkerFailureIsolation(t *testing.T) {
	root := repoRoot(t)
	if v := p3WorkerFailureViolations(t, root); len(v) > 0 {
		t.Fatalf("统计 worker 失败隔离不满足（不得 panic/阻断主业务）：\n  %s", strings.Join(v, "\n  "))
	}
	// 负控：临时 stats 文件含 panic 必须被识别。
	dir := t.TempDir()
	mk := func(rel, content string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mk("backend/internal/stats/worker.go", "package stats\n\nfunc bad() {\n\tpanic(\"boom\")\n}\n")
	if got := p3WorkerFailureViolations(t, dir); len(got) == 0 {
		t.Fatal("worker 失败隔离守卫负控失败：panic 未被识别")
	}
}

func TestP3PolicyReadAnalytics(t *testing.T) {
	root := repoRoot(t)
	policyText := ""
	for _, rel := range walkFiles(t, root, "backend/internal/policy", ".go") {
		if isTestFile(rel) {
			continue
		}
		policyText += readFile(t, root, rel)
	}
	for _, want := range []string{
		"ActionReadAnalytics", `"read_analytics"`,
		"func EvaluateWorkAnalytics(", "func EvaluateAccountAnalytics(",
	} {
		if !strings.Contains(policyText, want) {
			t.Fatalf("policy 缺少 P3 冻结动作/入口 %q", want)
		}
	}
	// P3 handler 必须经 policy 判定，不得自行按 owner/admin 写授权分支。
	handlerText := readFile(t, root, "backend/internal/api/analytics_handlers.go")
	if !strings.Contains(handlerText, "policy.EvaluateAccountAnalytics(") {
		t.Fatal("analytics handler 必须经 policy.EvaluateAccountAnalytics 授权，禁止自写权限分支")
	}
	// 作品统计可经 access.WorkAnalytics（policy.EvaluateWorkAnalytics 的访问边界封装）。
	if !strings.Contains(handlerText, "policy.EvaluateWorkAnalytics(") &&
		!strings.Contains(handlerText, "access.WorkAnalytics(") {
		t.Fatal("analytics handler 必须经 policy/access 的作品统计判定，禁止自写权限分支")
	}
	if strings.Contains(handlerText, `visibility == "public"`) || strings.Contains(handlerText, `visibility == "private"`) {
		t.Fatal("analytics handler 不得直接比较 visibility 做授权（应经 policy）")
	}
}

func TestP3AnalyticsPolicyMatrix(t *testing.T) {
	guest := policy.GuestViewer()
	member := policy.UserViewer("usr_member", []string{"yaji:read"})
	ownerViewer := policy.UserViewer("usr_owner", []string{"yaji:read", "yaji:publish"})
	adminViewer := policy.AdminViewer("usr_admin", []string{"yaji:read", "yaji:admin"})
	publicWork := policy.WorkFactsFrom("wk_p3", "usr_owner", "public", "clear", false, true, true)
	privateWork := policy.WorkFactsFrom("wk_p3", "usr_owner", "private", "clear", false, true, true)

	assert := func(name string, d policy.Decision, allowed bool, code string) {
		t.Helper()
		if d.Allowed != allowed {
			t.Fatalf("%s: allowed 期望 %v，实际 %v（code=%s）", name, allowed, d.Allowed, d.ErrorCode)
		}
		if code != "" && d.ErrorCode != code {
			t.Fatalf("%s: 错误码期望 %s，实际 %s", name, code, d.ErrorCode)
		}
		if !allowed {
			if d.Cache != policy.CachePrivateNoStore || d.Vary != policy.VaryIdentity {
				t.Fatalf("%s: 拒绝响应必须 private,no-store + Vary：%q/%q", name, d.Cache, d.Vary)
			}
			return
		}
		if d.Cache != policy.CachePrivateNoStore || d.Vary != policy.VaryIdentity {
			t.Fatalf("%s: 统计允许响应必须 private,no-store + Vary：%q/%q", name, d.Cache, d.Vary)
		}
	}

	assert("匿名作品统计 401", policy.EvaluateWorkAnalytics(guest, publicWork), false, "unauthorized")
	assert("非 owner 公开作品 403", policy.EvaluateWorkAnalytics(member, publicWork), false, "forbidden")
	assert("非 owner private 404", policy.EvaluateWorkAnalytics(member, privateWork), false, "not_found")
	assert("owner private 允许", policy.EvaluateWorkAnalytics(ownerViewer, privateWork), true, "")
	assert("owner public 允许", policy.EvaluateWorkAnalytics(ownerViewer, publicWork), true, "")
	assert("admin 公开作品允许", policy.EvaluateWorkAnalytics(adminViewer, publicWork), true, "")
	assert("admin 从未公开 private 404", policy.EvaluateWorkAnalytics(adminViewer, privateWork), false, "not_found")
	// 角色是 admin 但缺少 yaji:admin scope：仍按非 owner 规则（公开 403、private 404）。
	adminNoScope := policy.AdminViewer("usr_admin2", []string{"yaji:read"})
	assert("admin 无 admin scope 公开作品 403", policy.EvaluateWorkAnalytics(adminNoScope, publicWork), false, "forbidden")
	assert("admin 无 admin scope private 404", policy.EvaluateWorkAnalytics(adminNoScope, privateWork), false, "not_found")
	// 账户级：匿名 401；登录用户只读自己的作品（范围由查询限定），恒 private,no-store。
	assert("匿名账户统计 401", policy.EvaluateAccountAnalytics(guest), false, "unauthorized")
	assert("登录账户统计允许", policy.EvaluateAccountAnalytics(member), true, "")
}
