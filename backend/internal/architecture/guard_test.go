// Package architecture_test 是 P1 架构收敛的静态守卫（评审任务 task-47）。
//
// 目标（docs/architecture/policy-kernel.md §2/§3/DoD）：
//  1. Cache-Control 只允许出现在 internal/policy 与 internal/httpx；
//  2. workstate.CanReadWork/CanDistribute/CanPreview 与 versionpipe.PubliclyExposable
//     只允许被 policy（及纯领域规则库自身）调用；
//     2b. policy 事实/视角构造与 workstate.Guard* 只允许 internal/access（及 policy/workstate）；
//     通过 AST 解析 import path + selector，import 别名/dot-import 不可绕过；
//  3. handler 禁止直接比较 visibility/moderation 做授权；
//  4. server.go 注册的 /api 路由集合与 docs/api-contract.md 路由集合差集为 0；
//  5. 旧路由（downloads/by-id、quality、track/resolve/dismiss）与旧字段
//     （recommendedVersionId/visibleVersionId/packageSha256/field_removed）出现即失败。
//
// 例外必须显式 allowlist 且写明理由；测试另含自测夹具，证明守卫本身"可失败"。
package architecture_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// ---------- 根目录与文件枚举 ----------

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位守卫测试文件")
	}
	// backend/internal/architecture/guard_test.go → 仓库根 = ../../..
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}

func walkFiles(t *testing.T, root string, relDir string, wantExt string) []string {
	t.Helper()
	base := filepath.Join(root, relDir)
	var files []string
	err := filepath.WalkDir(base, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if name == "vendor" || name == "testdata" || name == "node_modules" || strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, wantExt) {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatalf("遍历 %s 失败: %v", relDir, err)
	}
	sort.Strings(files)
	return files
}

func readFile(t *testing.T, root, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", rel, err)
	}
	return string(b)
}

func isTestFile(rel string) bool { return strings.HasSuffix(rel, "_test.go") }

// ---------- allowlist（每条例外必须写明理由） ----------

// cacheControlAllowlist：Cache-Control 只允许 policy 与 httpx；协议层例外如下。
var cacheControlAllowlist = map[string]string{
	"backend/internal/oauth/oauth.go": "OAuth 2.1 token/register 端点固定 no-store，不承载作品/分发策略",
	"backend/internal/mcp/handler.go": "MCP HTTP 传输固定 no-store；SSE 响应不缓存，不承载作品字节",
}

// domainCallAllowlist：纯领域规则库内部组合允许直接调用；policy 为唯一业务组合点。
var domainCallAllowlist = map[string]string{
	"backend/internal/workstate/exposure.go":   "workstate 内部把 versionpipe 暴露规则组合为 WorkVersion 判定（纯领域规则库，不面向 HTTP）",
	"backend/internal/versionpipe/exposure.go": "versionpipe 自身实现，不在禁止范围（调用点过滤）",
}

// ---------- 规则 1：Cache-Control ----------

func findCacheControlViolations(root string, files []string) []string {
	var out []string
	for _, rel := range files {
		if isTestFile(rel) {
			continue
		}
		if strings.HasPrefix(rel, "backend/internal/policy/") || strings.HasPrefix(rel, "backend/internal/httpx/") {
			continue
		}
		if _, ok := cacheControlAllowlist[rel]; ok {
			continue
		}
		text := readFileRaw(root, rel)
		if strings.Contains(text, "Cache-Control") {
			out = append(out, rel)
		}
	}
	return out
}

// ---------- 规则 2/2b：按 import path + selector 的 AST 守卫 ----------
//
// 不能按 `policy.` / `workstate.` 文本前缀匹配：Go 允许给包起别名
// （`import p "yaji/internal/policy"`），也可以 dot-import。这里解析 Go AST，
// 把 selector 左侧标识符解析回 import path；dot-import 目标包直接判违规，
// 因为无法在不做类型检查的情况下可靠区分未限定符号的来源。
type selectorRule struct {
	path  string
	names map[string]bool
	// literal 为 true 时只匹配复合字面量类型（policy.WorkFacts{...}），
	// 避免把签名中的类型引用 policy.WorkFacts 误判为构造。
	literal bool
}

func (r selectorRule) matches(importPath, name string) bool {
	return r.path == importPath && r.names[name]
}

func nameSet(names ...string) map[string]bool {
	out := make(map[string]bool, len(names))
	for _, name := range names {
		out[name] = true
	}
	return out
}

var (
	// 规则 2：handler 直接调用领域 Can*/PubliclyExposable。
	domainSelectorRules = []selectorRule{
		{path: "yaji/internal/workstate", names: nameSet("CanReadWork", "CanDistribute", "CanPreview")},
		{path: "yaji/internal/versionpipe", names: nameSet("PubliclyExposable")},
	}
	// 规则 2b：policy 事实/视角构造只允许 internal/access。
	// 函数构造与复合字面量分开：签名中的 policy.WorkFacts 类型引用不是构造。
	policyInputSelectorRules = []selectorRule{
		{path: "yaji/internal/policy", names: nameSet(
			"WorkFactsFrom", "VersionFactsFrom", "GuestViewer", "UserViewer", "AdminViewer",
		)},
	}
	policyLiteralRules = []selectorRule{
		{path: "yaji/internal/policy", literal: true, names: nameSet(
			"WorkFacts", "VersionFacts", "Viewer",
		)},
	}
	// 规则 2b：workstate 细粒度守卫只允许 internal/access 与 policy。
	domainGuardSelectorRules = []selectorRule{
		{path: "yaji/internal/workstate", names: nameSet("GuardWorkAction", "GuardVersionAction")},
	}
)

func findDirectDomainCalls(root string, files []string) []string {
	return findSelectorViolations(root, files, domainSelectorRules, func(rel string) bool {
		if strings.HasPrefix(rel, "backend/internal/policy/") {
			return true
		}
		_, ok := domainCallAllowlist[rel]
		return ok
	})
}

func findPolicyInputViolations(root string, files []string) []string {
	rules := append(append([]selectorRule{}, policyInputSelectorRules...), policyLiteralRules...)
	return findSelectorViolations(root, files, rules, func(rel string) bool {
		return strings.HasPrefix(rel, "backend/internal/access/") ||
			strings.HasPrefix(rel, "backend/internal/policy/")
	})
}

func findDomainGuardViolations(root string, files []string) []string {
	return findSelectorViolations(root, files, domainGuardSelectorRules, func(rel string) bool {
		return strings.HasPrefix(rel, "backend/internal/access/") ||
			strings.HasPrefix(rel, "backend/internal/policy/") ||
			strings.HasPrefix(rel, "backend/internal/workstate/")
	})
}

// findSelectorViolations 返回违规文件列表（每文件最多一项）。解析失败也按违规处理，
// 避免守卫因语法变化静默失效。
func findSelectorViolations(root string, files []string, rules []selectorRule, allowed func(string) bool) []string {
	var out []string
	seen := map[string]bool{}
	for _, rel := range files {
		if isTestFile(rel) {
			continue
		}
		if allowed != nil && allowed(rel) {
			continue
		}
		text := readFileRaw(root, rel)
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, filepath.Join(root, rel), text, 0)
		if err != nil {
			out = append(out, rel+"（解析失败）")
			continue
		}
		imports := map[string]string{}
		dotImports := map[string]bool{}
		for _, spec := range file.Imports {
			importPath, uerr := strconv.Unquote(spec.Path.Value)
			if uerr != nil {
				continue
			}
			local := path.Base(importPath)
			if spec.Name != nil {
				switch spec.Name.Name {
				case "_":
					continue
				case ".":
					dotImports[importPath] = true
					continue
				default:
					local = spec.Name.Name
				}
			}
			imports[local] = importPath
		}
		hit := false
		for _, rule := range rules {
			if dotImports[rule.path] {
				hit = true
				break
			}
		}
		if !hit {
			ast.Inspect(file, func(n ast.Node) bool {
				if hit {
					return false
				}
				switch node := n.(type) {
				case *ast.CompositeLit:
					sel, ok := node.Type.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					ident, ok := sel.X.(*ast.Ident)
					if !ok {
						return true
					}
					importPath := imports[ident.Name]
					for _, rule := range rules {
						if rule.literal && rule.matches(importPath, sel.Sel.Name) {
							hit = true
							return false
						}
					}
				case *ast.SelectorExpr:
					ident, ok := node.X.(*ast.Ident)
					if !ok {
						return true
					}
					importPath := imports[ident.Name]
					for _, rule := range rules {
						if !rule.literal && rule.matches(importPath, node.Sel.Name) {
							hit = true
							return false
						}
					}
				}
				return true
			})
		}
		if hit && !seen[rel] {
			seen[rel] = true
			out = append(out, rel)
		}
	}
	return out
}

// ---------- 规则 3：handler 直接 visibility/moderation 授权 ----------

var authCompareLits = map[string]bool{
	"public": true, "private": true, "taken_down": true, "clear": true, "quarantined": true,
}

// visibilityCompareAllowlist：这些文件中的 visibility/moderation 比较是幂等/审计/审批状态分支，
// 不是授权判定（授权已由 policy 守卫前置）；新增例外必须在 docs/architecture/policy-exceptions.md 登记。
var visibilityCompareAllowlist = map[string]string{
	"backend/internal/api/works_handlers.go": "幂等/审计分支比较 visibility，授权已由 guardWorkWrite 前置 policy 判定",
	"backend/internal/api/approvals.go":      "审批执行状态分支比较 visibility，授权在审批发起/执行前由 policy 判定",
	"backend/internal/api/admin.go":          "feature 作品仅允许公开且未下架；该比较是管理员前置拒绝条件（不授予权限），实际写授权由 policy/admin 校验",
}

var handlerDirs = []string{
	"backend/internal/api/",
	"backend/internal/registry/",
	"backend/internal/preview/",
	"backend/internal/mcp/",
}

func isHandlerPath(rel string) bool {
	for _, p := range handlerDirs {
		if strings.HasPrefix(rel, p) {
			return true
		}
	}
	return false
}

// compareFeature 判断二元比较是否触及 visibility/moderation（字段选择器或命名变量）。
func compareFeature(expr ast.Expr) bool {
	switch e := expr.(type) {
	case *ast.ParenExpr:
		return compareFeature(e.X)
	case *ast.SelectorExpr:
		low := strings.ToLower(e.Sel.Name)
		// 字段与状态常量（如 workstate.VisibilityPublic/ModerationTakenDown）都算状态枚举；
		// 防止 `work.Visibility == workstate.VisibilityPublic` 这类常量比较绕过。
		if strings.HasPrefix(low, "visibility") || strings.HasPrefix(low, "moderation") {
			return true
		}
	case *ast.Ident:
		low := strings.ToLower(e.Name)
		if low == "visibility" || low == "moderation" || low == "moderationstate" {
			return true
		}
	}
	return false
}

// conditionChecksAuth 在 if 条件里寻找 visibility/moderation 比较或字符串枚举比较。
func conditionChecksAuth(expr ast.Expr) bool {
	hit := false
	ast.Inspect(expr, func(n ast.Node) bool {
		if hit {
			return false
		}
		bin, ok := n.(*ast.BinaryExpr)
		if !ok || (bin.Op != token.EQL && bin.Op != token.NEQ) {
			return true
		}
		if !compareFeature(bin.X) && !compareFeature(bin.Y) {
			return true
		}
		// 两侧都是状态特征（字段/常量）时直接视为授权比较。
		if compareFeature(bin.X) && compareFeature(bin.Y) {
			hit = true
			return false
		}
		// 只把与状态枚举比较视为授权；与 nil/空串比较不单独判违规（由 Can* 守卫覆盖）。
		litOK := false
		for _, side := range []ast.Expr{bin.X, bin.Y} {
			if lit, ok := side.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				v := strings.Trim(lit.Value, `"`)
				if authCompareLits[v] {
					litOK = true
				}
			}
		}
		if litOK {
			hit = true
			return false
		}
		return true
	})
	return hit
}

func findVisibilityAuthViolations(root string, files []string) []string {
	var out []string
	fset := token.NewFileSet()
	for _, rel := range files {
		if isTestFile(rel) || !isHandlerPath(rel) {
			continue
		}
		if strings.HasPrefix(rel, "backend/internal/policy/") {
			continue
		}
		if _, ok := visibilityCompareAllowlist[rel]; ok {
			continue
		}
		parsed, err := parser.ParseFile(fset, filepath.Join(root, rel), nil, 0)
		if err != nil {
			out = append(out, rel+"（解析失败）")
			continue
		}
		bad := false
		ast.Inspect(parsed, func(n ast.Node) bool {
			if bad {
				return false
			}
			if ifs, ok := n.(*ast.IfStmt); ok {
				if conditionChecksAuth(ifs.Cond) {
					bad = true
					return false
				}
			}
			return true
		})
		if bad {
			out = append(out, rel)
		}
	}
	return out
}

// ---------- 规则 4：路由集合与契约差集 ----------

var (
	serverRouteRe  = regexp.MustCompile(`HandleFunc\("([A-Z]+)\s+([^"\s]+)"`)
	backtickPathRe = regexp.MustCompile("`([^`]+)`")
	routeParamRe   = regexp.MustCompile(`\{[^}]+\}`)
)

func normalizeRoute(path string) string {
	if i := strings.IndexByte(path, '?'); i >= 0 {
		path = path[:i]
	}
	path = routeParamRe.ReplaceAllString(path, "{}")
	if len(path) > 1 {
		path = strings.TrimSuffix(path, "/")
	}
	return path
}

func routeSet(root string) (server, contract map[string]bool) {
	server = map[string]bool{}
	contract = map[string]bool{}
	// server 路由：server.go + Registry 包注册（registry 在 server 内挂载）。
	for _, file := range []string{"backend/internal/api/server.go", "backend/internal/registry/handlers.go"} {
		text := readFileRaw(root, file)
		for _, m := range serverRouteRe.FindAllStringSubmatch(text, -1) {
			p := normalizeRoute(m[2])
			// registry handlers 内路径可能带 mux 前缀，仅收 /api 路径。
			if strings.HasPrefix(p, "/api/") {
				server[m[1]+" "+p] = true
			}
		}
	}

	// contract：表格 + 正文 backtick 路由（含方法组合、路径备选、通配）。
	doc := readFileRaw(root, "docs/api-contract.md")
	for _, rawLine := range strings.Split(doc, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "|") {
			// 表格行：| METHODS | `paths` | ... |
			cells := strings.Split(line, "|")
			if len(cells) < 3 {
				continue
			}
			methods := parseMethods(cells[1])
			if len(methods) == 0 {
				continue
			}
			for _, p := range parseContractPaths(cells[2]) {
				addContract(contract, methods, p)
			}
			continue
		}
		// 正文行：按出现的 "METHODS `path`" 顺序解析；裸路径沿用最近的方法组。
		methodRe := regexp.MustCompile(`\b((?:GET|POST|PATCH|PUT|DELETE|HEAD)(?:/(?:GET|POST|PATCH|PUT|DELETE|HEAD))*)\b`)
		tokenRe := regexp.MustCompile("`([^`]+)`")
		lastMethods := []string(nil)
		pos := 0
		for _, tok := range tokenRe.FindAllStringSubmatchIndex(line, -1) {
			segment := line[pos:tok[0]]
			if mm := methodRe.FindAllStringSubmatch(segment, -1); len(mm) > 0 {
				lastMethods = parseMethods(mm[len(mm)-1][1])
			}
			content := strings.TrimSpace(line[tok[2]:tok[3]])
			if strings.Contains(content, "/api/") {
				if mm := methodRe.FindStringSubmatch(content); mm != nil {
					lastMethods = parseMethods(mm[1])
					content = strings.TrimSpace(strings.TrimPrefix(content, mm[0]))
				}
				if len(lastMethods) > 0 {
					for _, p := range parseContractPaths("`" + content + "`") {
						addContract(contract, lastMethods, p)
					}
				}
			}
			pos = tok[1]
		}
	}
	// 镜像服务（cmd/yaji-mirror）是独立进程，不注册在 server.go；其 /api/mirror/*
	// 端点由 docs/api-contract.md §4.1 单独声明，不参与主站路由差集。
	for key := range contract {
		if strings.Contains(key, " /api/mirror/") {
			delete(contract, key)
		}
	}
	return server, contract
}

func parseMethods(cell string) []string {
	var out []string
	for _, m := range strings.Split(strings.NewReplacer(",", "/", "，", "/").Replace(cell), "/") {
		m = strings.ToUpper(strings.TrimSpace(m))
		switch m {
		case "GET", "POST", "PATCH", "PUT", "DELETE", "HEAD":
			out = append(out, m)
		}
	}
	return out
}

// parseContractPaths 从单元格/反引号内容解析路径，支持 `/a` / `.../b` / `disable|enable` / 通配 `*`。
func parseContractPaths(cell string) []string {
	var out []string
	var lastFull string
	var registryBase string
	for _, tok := range backtickPathRe.FindAllStringSubmatch(cell, -1) {
		raw := strings.TrimSpace(tok[1])
		raw = strings.SplitN(raw, "?", 2)[0]
		variants := []string{raw}
		if i := strings.Index(raw, "|"); i >= 0 {
			// 支持 takedown|restore|feature、disable|enable 多备选。
			base := raw[:strings.LastIndex(raw[:i], "/")+1]
			parts := strings.Split(raw[i:], "|")
			variants = []string{raw[:i]}
			for _, part := range parts[1:] {
				variants = append(variants, base+strings.TrimPrefix(part, "|"))
			}
		}
		for _, v := range variants {
			var resolved string
			switch {
			case strings.HasPrefix(v, "/api/"):
				resolved = v
				lastFull = v
				if strings.HasPrefix(v, "/api/registry/packages/") {
					seg := strings.Split(strings.TrimPrefix(v, "/api/registry/packages/"), "/")
					if len(seg) == 2 {
						registryBase = v
					}
				}
			case strings.HasPrefix(v, ".../"):
				if lastFull == "" {
					continue
				}
				dir := lastFull[:strings.LastIndex(lastFull, "/")+1]
				resolved = dir + strings.TrimPrefix(v, ".../")
				lastFull = resolved
			case strings.HasPrefix(v, "/"):
				// 契约表格的简写：Registry 行 `/catalog`、`/packages/...` 相对 /api/registry；
				// `/{version}/...` 相对上一条 packages 路径。
				if strings.HasPrefix(v, "/{") && registryBase != "" {
					resolved = strings.TrimSuffix(registryBase, "/") + v
				} else if lastFull != "" && strings.HasPrefix(v, "/files") {
					resolved = strings.TrimSuffix(lastFull, "/") + v
				} else if lastFull != "" && strings.Contains(lastFull, "/api/") {
					root := lastFull
					if idx := strings.Index(root, "/api/"); idx >= 0 {
						root = root[idx:]
					}
					parts := strings.Split(strings.Trim(root, "/"), "/")
					// /api/registry/.well-known -> /api/registry
					if len(parts) >= 2 {
						root = "/" + strings.Join(parts[:len(parts)-1], "/")
					}
					resolved = strings.TrimSuffix(root, "/") + v
				} else {
					resolved = v
				}
				lastFull = resolved
			default:
				if lastFull == "" {
					continue
				}
				dir := lastFull[:strings.LastIndex(lastFull, "/")+1]
				resolved = dir + v
			}
			if strings.HasPrefix(resolved, "/api/registry/packages/") {
				seg := strings.Split(strings.TrimPrefix(resolved, "/api/registry/packages/"), "/")
				if len(seg) == 2 {
					registryBase = resolved
				}
			}
			if strings.Contains(resolved, "*") {
				// 通配契约：保留到 contract 前缀形式（如 /api/approvals*）。
				out = append(out, strings.TrimSuffix(normalizeRoute(resolved), "*")+"*")
				continue
			}
			if strings.HasPrefix(resolved, "/api/") {
				out = append(out, normalizeRoute(resolved))
			}
		}
	}
	return out
}

func addContract(contract map[string]bool, methods []string, path string) {
	if path == "" {
		return
	}
	for _, m := range methods {
		contract[m+" "+path] = true
	}
}

// documented 判断 server 路由是否被契约覆盖（精确或通配前缀）。
func documented(contract map[string]bool, method, path string) bool {
	if contract[method+" "+path] {
		return true
	}
	wildcardPrefix := method + " "
	for k := range contract {
		if !strings.HasPrefix(k, wildcardPrefix) {
			continue
		}
		p := strings.TrimPrefix(k, wildcardPrefix)
		if strings.HasSuffix(p, "*") && strings.HasPrefix(path, strings.TrimSuffix(p, "*")) {
			return true
		}
	}
	return false
}

// ---------- 规则 5：旧路由 / 旧字段 ----------

var legacyRouteNeedles = []string{
	"/api/transfers/downloads/by-id/",
	"/api/me/feedback/todo",
	"/feedback/{id}/track",
	"/feedback/{id}/resolve",
	"/api/admin/quality",
	// P2：旧 feedback 举报兜底整体替换为 reports/issues，旧路由不得残留。
	"/api/works/{workId}/feedback",
	"/api/feedback/{id}",
	"/api/me/feedback",
}

// P2：旧 feedback MCP 工具/quality 工具不得出现在运行时源码（测试与 legacy/smoke 负控除外）。
var legacyToolNeedles = []string{
	"yaji_submit_feedback",
	"yaji_list_my_feedback",
	"yaji_track_feedback",
	"yaji_resolve_feedback",
	"yaji_list_feedback_todo",
	"yaji_get_feedback",
	"yaji_dismiss_report",
}

var legacyFieldNeedles = []string{
	"recommendedVersionId",
	"visibleVersionId",
	"packageSha256",
	"field_removed",
}

var legacyAllowlist = map[string]string{
	// 迁移/历史文档允许提及旧字段；不得出现在运行时 Go/Web 源码。
	"backend/migrations/":      "历史迁移 SQL 必须保留旧列名（离线迁移/回滚需要）",
	"backend/internal/legacy/": "legacy 一次性迁移工具，非运行时兼容",
	"backend/cmd/yaji-smoke/":  "QA 冒烟工具：断言旧字段不得出现在响应/或严格 JSON 拒绝旧字段（负向测试，不是生产兼容）",
	"docs/legacy/":             "历史契约归档",
}

func findLegacyViolations(root string, backendFiles, webFiles []string) []string {
	var out []string
	for _, rel := range backendFiles {
		if isTestFile(rel) {
			continue
		}
		if allowedPath(rel) {
			continue
		}
		text := readFileRaw(root, rel)
		for _, needle := range legacyFieldNeedles {
			if strings.Contains(text, needle) {
				out = append(out, rel+" 含旧字段 "+needle)
			}
		}
		for _, needle := range legacyToolNeedles {
			if strings.Contains(text, needle) {
				out = append(out, rel+" 含旧工具 "+needle)
			}
		}
	}
	server := readFileRaw(root, "backend/internal/api/server.go")
	for _, needle := range legacyRouteNeedles {
		if strings.Contains(server, needle) {
			out = append(out, "backend/internal/api/server.go 含旧路由 "+needle)
		}
	}
	for _, rel := range webFiles {
		if allowedPath(rel) || strings.Contains(rel, "tests/") {
			continue
		}
		text := readFileRaw(root, rel)
		for _, needle := range legacyFieldNeedles {
			if strings.Contains(text, needle) {
				out = append(out, rel+" 含旧字段 "+needle)
			}
		}
	}
	return out
}

func allowedPath(rel string) bool {
	for p := range legacyAllowlist {
		if strings.HasPrefix(rel, p) {
			return true
		}
	}
	return false
}

// ---------- 测试 ----------

func TestCacheControlOnlyInPolicyOrHTTPX(t *testing.T) {
	root := repoRoot(t)
	files := walkFiles(t, root, "backend", ".go")
	v := findCacheControlViolations(root, files)
	if len(v) > 0 {
		t.Fatalf("Cache-Control 只允许 internal/policy 与 internal/httpx（例外需 allowlist）：\n  %s", strings.Join(v, "\n  "))
	}
}

func TestHandlersMustNotCallDomainCanFunctions(t *testing.T) {
	root := repoRoot(t)
	files := walkFiles(t, root, "backend", ".go")
	v := findDirectDomainCalls(root, files)
	if len(v) > 0 {
		t.Fatalf("handler 禁止直接调用 workstate.Can*/versionpipe.PubliclyExposable，应经 internal/policy：\n  %s", strings.Join(v, "\n  "))
	}
}

func TestPolicyInputsOnlyBuiltInAccess(t *testing.T) {
	root := repoRoot(t)
	files := walkFiles(t, root, "backend", ".go")
	v := findPolicyInputViolations(root, files)
	if len(v) > 0 {
		t.Fatalf("policy 事实/视角只允许 internal/access 构造（其余入口应引用 access）：\n  %s", strings.Join(v, "\n  "))
	}
}

func TestDomainGuardsOnlyInAccessOrPolicy(t *testing.T) {
	root := repoRoot(t)
	files := walkFiles(t, root, "backend", ".go")
	v := findDomainGuardViolations(root, files)
	if len(v) > 0 {
		t.Fatalf("workstate.Guard* 只允许 internal/access 与 policy 调用：\n  %s", strings.Join(v, "\n  "))
	}
}

func TestHandlersMustNotAuthorizeByVisibilityOrModeration(t *testing.T) {
	root := repoRoot(t)
	files := walkFiles(t, root, "backend", ".go")
	v := findVisibilityAuthViolations(root, files)
	if len(v) > 0 {
		t.Fatalf("handler 禁止直接比较 visibility/moderation 做授权，应经 internal/policy：\n  %s", strings.Join(v, "\n  "))
	}
}

func TestServerRoutesMatchContract(t *testing.T) {
	// lead 裁决（2026-12-01）：P1-only 契约提交前，路由权威用 server.go；
	// 默认只验证旧路由清理（见 TestLegacyRoutesAndFieldsRemoved）。契约收敛后用
	// YAJI_ARCH_STRICT_ROUTES=1 启用完整差集=0 门禁。
	if os.Getenv("YAJI_ARCH_STRICT_ROUTES") != "1" {
		t.Skip("完整路由差集待 lead 提交 P1-only docs/api-contract.md；设置 YAJI_ARCH_STRICT_ROUTES=1 启用")
	}
	root := repoRoot(t)
	server, contract := routeSet(root)
	if len(server) == 0 {
		t.Fatal("未从 server.go 解析到 /api 路由（解析器失效）")
	}
	var missing, extra []string
	for r := range server {
		parts := strings.SplitN(r, " ", 2)
		if len(parts) != 2 || !documented(contract, parts[0], parts[1]) {
			missing = append(missing, r)
		}
	}
	for r := range contract {
		parts := strings.SplitN(r, " ", 2)
		if len(parts) != 2 || strings.Contains(parts[1], "*") {
			continue
		}
		if !server[r] {
			extra = append(extra, r)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 || len(extra) > 0 {
		t.Fatalf("server.go /api 路由与 docs/api-contract.md 差集必须为 0：\n server 未文档化（%d）：\n  %s\n 文档未注册（%d）：\n  %s",
			len(missing), strings.Join(missing, "\n  "), len(extra), strings.Join(extra, "\n  "))
	}
}

// P2：新入口（Issues/Reports/Notifications）必须经 policy.Evaluate*；旧 feedback handler 删除；
// policy 必须声明冻结的 P2 动作（字符串形式与 Go 常量一一对应）。
func TestP2EntrypointsMustUsePolicy(t *testing.T) {
	root := repoRoot(t)
	handlers := []string{
		"backend/internal/api/issues_handlers.go",
		"backend/internal/api/reports_handlers.go",
		"backend/internal/api/notifications_handlers.go",
	}
	for _, rel := range handlers {
		text, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("P2 入口文件缺失 %s：%v", rel, err)
		}
		if !strings.Contains(string(text), "policy.Evaluate") {
			t.Fatalf("%s 必须通过 policy.Evaluate* 获取授权/缓存/Vary 结论，禁止 handler 自写", rel)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "backend/internal/api/feedback.go")); err == nil {
		t.Fatal("旧 feedback handler 必须删除：P2 由 issues/reports 替换，不保留旧兼容")
	}
	// P2 action 常量允许放在 policy 包的独立文件（如 p2_issues.go），这里汇总该包非测试源码。
	policyText := ""
	for _, rel := range walkFiles(t, root, "backend/internal/policy", ".go") {
		if isTestFile(rel) {
			continue
		}
		policyText += readFileRaw(root, rel)
	}
	for _, action := range []string{
		"read_issue", "write_issue", "write_comment", "moderate_issue", "admin_moderate_issue",
		"read_report", "write_report", "admin_report", "read_notification", "admin_mirror_read",
	} {
		if !strings.Contains(policyText, `"`+action+`"`) {
			t.Fatalf("policy 缺少冻结的 P2 动作 %q", action)
		}
	}
}

func TestLegacyRoutesAndFieldsRemoved(t *testing.T) {
	root := repoRoot(t)
	backend := walkFiles(t, root, "backend", ".go")
	web := walkFiles(t, root, "web/src", ".ts")
	web = append(web, walkFiles(t, root, "web/src", ".tsx")...)
	v := findLegacyViolations(root, backend, web)
	if len(v) > 0 {
		t.Fatalf("旧路由/旧字段必须清零（legacy/迁移工具除外，需 allowlist）：\n  %s", strings.Join(v, "\n  "))
	}
}

// ---------- 自测：守卫必须能失败 ----------

func TestGuardSelfTest(t *testing.T) {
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
	// 允许：policy 内 Cache-Control / 直接调用；非法：handler 内出现全部违规。
	mk("backend/internal/policy/cache.go", `package policy
const H="Cache-Control"
`)
	mk("backend/internal/api/bad.go", `package api
import "yaji/internal/workstate"
const H="Cache-Control"
func f(visibility string) bool { if visibility == "public" { return true }; return false }
func g() { _ = workstate.CanReadWork }
`)
	// 状态常量比较（work.Visibility == workstate.VisibilityPublic）也必须被识别，
	// 防止用常量替代字符串枚举绕过授权守卫。
	mk("backend/internal/api/admin_constant.go", `package api
import "yaji/internal/workstate"
func h(w workstate.Work) bool { if w.Visibility == workstate.VisibilityPublic { return true }; return false }
`)
	mk("backend/internal/api/server.go", `package api
func (s *S) routes(m *M) { m.HandleFunc("GET /api/transfers/downloads/by-id/{id}", s.h) }
`)
	mk("backend/internal/access/facts.go", `package access
import "yaji/internal/policy"
func f() { _ = policy.GuestViewer() }
`)
	mk("backend/internal/api/bad_policy_input.go", `package api
import "yaji/internal/policy"
func f() { _ = policy.WorkFactsFrom("", "", "", "", false, false, false) }
`)
	mk("backend/internal/api/bad_policy_literal.go", `package api
import "yaji/internal/policy"
func f() { _ = policy.VersionFacts{} }
`)
	mk("backend/internal/api/bad_domain_guard.go", `package api
import "yaji/internal/workstate"
func f() { _ = workstate.GuardWorkAction(workstate.Work{}, "work.edit", workstate.Viewer{}) }
`)
	mk("backend/internal/api/bad_alias_policy_input.go", `package api
import p "yaji/internal/policy"
func f() { _ = p.GuestViewer() }
`)
	mk("backend/internal/api/bad_dot_policy_input.go", `package api
import . "yaji/internal/policy"
func f() { _ = GuestViewer() }
`)
	mk("backend/internal/api/bad_alias_domain_guard.go", `package api
import state "yaji/internal/workstate"
func f() { _ = state.GuardWorkAction(state.Work{}, "work.edit", state.Viewer{}) }
`)
	mk("backend/internal/api/bad_alias_domain_call.go", `package api
import state "yaji/internal/workstate"
func f() { _ = state.CanReadWork }
`)
	mk("backend/internal/access/alias_allowed.go", `package access
import p "yaji/internal/policy"
func f() { _ = p.GuestViewer() }
`)
	mk("backend/internal/api/policy_type_ref_ok.go", `package api
import "yaji/internal/policy"
func passthrough(f policy.WorkFacts) policy.WorkFacts { return f }
`)
	mk("docs/api-contract.md", "| GET | `/api/new` | x |\n")
	files := walkFiles(t, dir, "backend", ".go")
	if got := findCacheControlViolations(dir, files); len(got) != 1 || !strings.Contains(got[0], "api/bad.go") {
		t.Fatalf("Cache-Control 守卫自测失败：%v", got)
	}
	if got := findDirectDomainCalls(dir, files); len(got) != 2 ||
		!strings.Contains(strings.Join(got, ","), "api/bad.go") ||
		!strings.Contains(strings.Join(got, ","), "api/bad_alias_domain_call.go") {
		t.Fatalf("领域调用守卫自测失败（默认/别名 import 都应被识别）：%v", got)
	}
	if got := findPolicyInputViolations(dir, files); len(got) != 4 ||
		!strings.Contains(strings.Join(got, ","), "api/bad_policy_input.go") ||
		!strings.Contains(strings.Join(got, ","), "api/bad_policy_literal.go") ||
		!strings.Contains(strings.Join(got, ","), "api/bad_alias_policy_input.go") ||
		!strings.Contains(strings.Join(got, ","), "api/bad_dot_policy_input.go") {
		t.Fatalf("policy 输入守卫自测失败（构造/字面量/别名/dot-import 都应被识别）：%v", got)
	}
	if got := findDomainGuardViolations(dir, files); len(got) != 2 ||
		!strings.Contains(strings.Join(got, ","), "api/bad_domain_guard.go") ||
		!strings.Contains(strings.Join(got, ","), "api/bad_alias_domain_guard.go") {
		t.Fatalf("领域守卫边界自测失败（默认/别名 import 都应被识别）：%v", got)
	}
	if got := findVisibilityAuthViolations(dir, files); len(got) < 2 ||
		!strings.Contains(strings.Join(got, ","), "api/bad.go") ||
		!strings.Contains(strings.Join(got, ","), "api/admin_constant.go") {
		t.Fatalf("visibility 授权守卫自测失败（字符串+常量比较都应被识别）：%v", got)
	}
	server, contract := routeSet(dir)
	if len(server) == 0 || len(contract) == 0 {
		t.Fatalf("路由解析自测失败：server=%v contract=%v", server, contract)
	}
	legacy := findLegacyViolations(dir, files, nil)
	if len(legacy) == 0 {
		t.Fatalf("旧路由守卫自测失败：未发现旧路由")
	}
	fmt.Println("P1 architecture guard selftest: OK")
}

// readFileRaw 供守卫函数使用（失败返回空串，避免解析阶段 panic）。
func readFileRaw(root, rel string) string {
	b, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		return ""
	}
	return string(b)
}
