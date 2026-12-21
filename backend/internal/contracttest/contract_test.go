// Package contracttest 是 P4 GA 契约冻结的 golden 守卫。
//
// 与 internal/architecture 的分工：
//   - architecture 守卫路由↔docs/api-contract.md 差集、Cache-Control/授权边界与旧字段文本扫描；
//   - contracttest 冻结“可枚举契约面”的精确集合：HTTP 路由、错误码、MCP 工具/scope、
//     配置项、迁移文件/head、审计字段、Registry 协议常量；任何新增/删除/改名都必须显式更新
//     golden 并同步 docs/p4-contract-inventory.md（契约变更评审点）。
//
// golden 更新（仅限有意变更，必须随 docs 一起提交）：
//
//	YAJI_CONTRACT_UPDATE=1 go test ./internal/contracttest -count=1
//
// 负控：TestContractGuardSelfTest 用合成输入证明比较器/旧值扫描器“可失败”，
// 防止 golden 测试退化为恒真空断言。
package contracttest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"

	"yaji/internal/api"
	"yaji/internal/dist"
	"yaji/internal/mcp"
)

// ---------- 仓库与文件枚举 ----------

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位 contracttest 源文件")
	}
	// backend/internal/contracttest → 仓库根
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}

func readFile(t *testing.T, root, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", rel, err)
	}
	return string(b)
}

func walkGoFiles(t *testing.T, root, relDir string, includeTests bool) []string {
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
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		if !includeTests && strings.HasSuffix(path, "_test.go") {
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

// ---------- golden 比较 ----------

func updateGolden() bool { return os.Getenv("YAJI_CONTRACT_UPDATE") == "1" }

// compareGolden 比较“行集合”（排序、去重、忽略空行）；golden 缺失/不一致都失败。
func compareGolden(t *testing.T, root, name string, gotLines []string) {
	t.Helper()
	got := normalizeLines(gotLines)
	path := filepath.Join(root, "backend/internal/contracttest/testdata", name+".golden")
	if updateGolden() {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(strings.Join(got, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("缺少 golden %s（契约变更请设置 YAJI_CONTRACT_UPDATE=1 生成并同步 docs/p4-contract-inventory.md）: %v", name, err)
	}
	want := normalizeLines(strings.Split(string(raw), "\n"))
	missing, extra := diffLines(want, got)
	if len(missing) == 0 && len(extra) == 0 {
		return
	}
	t.Fatalf("golden %s 不一致（契约变更必须显式更新 golden + docs/p4-contract-inventory.md）：\n  缺失(%d):\n    %s\n  新增(%d):\n    %s",
		name, len(missing), strings.Join(missing, "\n    "), len(extra), strings.Join(extra, "\n    "))
}

func normalizeLines(lines []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimRight(line, "\r")
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		if seen[line] {
			continue
		}
		seen[line] = true
		out = append(out, line)
	}
	sort.Strings(out)
	return out
}

func diffLines(want, got []string) (missing, extra []string) {
	wantSet := map[string]bool{}
	for _, line := range want {
		wantSet[line] = true
	}
	gotSet := map[string]bool{}
	for _, line := range got {
		gotSet[line] = true
	}
	for _, line := range want {
		if !gotSet[line] {
			missing = append(missing, line)
		}
	}
	for _, line := range got {
		if !wantSet[line] {
			extra = append(extra, line)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	return missing, extra
}

// ---------- 路由 ----------

var (
	routeRe     = regexp.MustCompile(`HandleFunc\("([A-Z]+)\s+([^"\s]+)"`)
	mirrorCase  = regexp.MustCompile(`case escaped == "([^"]+)":\s*\n\s*s\.require(GET|POST)`)
	pathParamRe = regexp.MustCompile(`\{[^}]+\}`)
)

// apiRoutes 从 server.go 与 registry/handlers.go 提取主站 API 路由（method + 原始 pattern）。
func apiRoutes(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	for _, rel := range []string{"backend/internal/api/server.go", "backend/internal/registry/handlers.go"} {
		for _, m := range routeRe.FindAllStringSubmatch(readFile(t, root, rel), -1) {
			out = append(out, m[1]+" "+m[2])
		}
	}
	return out
}

func previewRoutes(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	for _, m := range routeRe.FindAllStringSubmatch(readFile(t, root, "backend/internal/preview/server.go"), -1) {
		out = append(out, m[1]+" "+m[2])
	}
	return out
}

// mirrorRoutes 从手写 switch 路由提取镜像端点（前缀分发单独登记）。
func mirrorRoutes(t *testing.T, root string) []string {
	t.Helper()
	src := readFile(t, root, "backend/internal/mirror/server.go")
	var out []string
	for _, m := range mirrorCase.FindAllStringSubmatch(src, -1) {
		out = append(out, m[2]+" "+m[1])
	}
	if strings.Contains(src, `strings.HasPrefix(escaped, "/api/registry/packages/")`) {
		out = append(out, "GET /api/registry/packages/{owner}/{slug}[/{versionOrTag}|/{version}/dist|/{version}/files/{path...}]")
	}
	return out
}

func TestGoldenAPIRoutes(t *testing.T) {
	root := repoRoot(t)
	routes := apiRoutes(t, root)
	if len(routes) < 100 {
		t.Fatalf("路由解析器可能失效：只解析到 %d 条", len(routes))
	}
	compareGolden(t, root, "api_routes", routes)
}

func TestGoldenPreviewRoutes(t *testing.T) {
	compareGolden(t, repoRoot(t), "preview_routes", previewRoutes(t, repoRoot(t)))
}

func TestGoldenMirrorRoutes(t *testing.T) {
	compareGolden(t, repoRoot(t), "mirror_routes", mirrorRoutes(t, repoRoot(t)))
}

// ---------- 错误码 ----------

var codePatterns = []*regexp.Regexp{
	regexp.MustCompile(`httpx\.(?:Err|ErrDetails)\([^,\n]+,\s*"([a-z][a-z0-9_]+)"`),
	regexp.MustCompile(`\bcode[A-Za-z0-9]*\s*(?::=|=)\s*"([a-z][a-z0-9_]+)"`),
	regexp.MustCompile(`\bCode[A-Za-z0-9]*\s*(?::=|=)\s*"([a-z][a-z0-9_]+)"`),
	regexp.MustCompile(`\bCode:\s*"([a-z][a-z0-9_]+)"`),
	regexp.MustCompile(`\bcode:\s*"([a-z][a-z0-9_]+)"`),
	regexp.MustCompile(`\.(?:conflict|invalid|forbidden|notFound)\(\s*"([a-z][a-z0-9_]+)"`),
}

var validCodeRe = regexp.MustCompile(`^[a-z][a-z0-9_]*[a-z0-9]$`)

// sourceErrorCodes 扫描运行时源码中的错误码字面量。动态拼接的码（如 "http_"+status）
// 会被 validCodeRe 过滤；新增错误码必须更新 golden 与 docs。
func sourceErrorCodes(t *testing.T, root string) []string {
	t.Helper()
	set := map[string]bool{}
	for _, rel := range walkGoFiles(t, root, "backend/internal", false) {
		src := readFile(t, root, rel)
		for _, rx := range codePatterns {
			for _, m := range rx.FindAllStringSubmatch(src, -1) {
				code := m[1]
				if strings.HasSuffix(code, "_") || !validCodeRe.MatchString(code) {
					continue
				}
				set[code] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for code := range set {
		out = append(out, code)
	}
	sort.Strings(out)
	return out
}

func TestGoldenErrorCodes(t *testing.T) {
	root := repoRoot(t)
	codes := sourceErrorCodes(t, root)
	if len(codes) < 50 {
		t.Fatalf("错误码解析器可能失效：只解析到 %d 个", len(codes))
	}
	compareGolden(t, root, "error_codes", codes)

	// docs/api-contract.md §1.1 冻结的 API 错误码必须都在运行时词汇表内。
	doc := readFile(t, root, "docs/api-contract.md")
	i := strings.Index(doc, "### 1.1 错误码")
	if i < 0 {
		t.Fatal("docs/api-contract.md 缺少 §1.1 错误码章节")
	}
	section := doc[i:]
	if j := strings.Index(section, "\n## "); j >= 0 {
		section = section[:j]
	}
	known := map[string]bool{}
	for _, code := range codes {
		known[code] = true
	}
	docCodeRe := regexp.MustCompile("`([a-z][a-z0-9_]+)`")
	for _, m := range docCodeRe.FindAllStringSubmatch(section, -1) {
		if !known[m[1]] {
			t.Fatalf("docs/api-contract.md §1.1 声明的错误码 %q 未在运行时源码中找到（契约与实现脱节）", m[1])
		}
	}
}

// ---------- MCP 工具 / scope ----------

func TestGoldenMCPTools(t *testing.T) {
	root := repoRoot(t)
	s := &api.Server{}
	tools := s.Tools()
	if len(tools) < 60 {
		t.Fatalf("MCP 工具数量异常：%d", len(tools))
	}
	lines := make([]string, 0, len(tools))
	for _, tool := range tools {
		lines = append(lines, tool.Name+" "+tool.Scope)
	}
	compareGolden(t, root, "mcp_tools", lines)

	// scope 只能来自冻结集合。
	allowedScopes := map[string]bool{
		"yaji:read": true, "yaji:social": true, "yaji:feedback": true,
		"yaji:publish": true, "yaji:admin": true,
	}
	for _, tool := range tools {
		if !allowedScopes[tool.Scope] {
			t.Fatalf("MCP 工具 %s 使用未冻结 scope %q", tool.Name, tool.Scope)
		}
	}
}

// 运行时和工具样本使用 mcp.ToolSchemaVersion。接入包与文档随版本一起更新。
func TestMCPVersionReferences(t *testing.T) {
	root := repoRoot(t)
	for file, pattern := range map[string]string{
		"docs/api-contract.md":               "当前工具契约 v%d**",
		"README.md":                          "雅集 MCP 工具契约当前为 v%d。",
		"web/public/agent-kit/README.md":     "工具契约 v%d",
		"web/public/agent-kit/yaji/SKILL.md": "tool-schema-version: \"%d\"",
	} {
		expected := fmt.Sprintf(pattern, mcp.ToolSchemaVersion)
		if !strings.Contains(readFile(t, root, file), expected) {
			t.Errorf("%s 缺少 %q", file, expected)
		}
	}
}

func TestAgentKitContractExamples(t *testing.T) {
	var samples struct {
		ToolSchemaVersion int `json:"toolSchemaVersion"`
		Examples          map[string]struct {
			Name      string          `json:"name"`
			Scope     string          `json:"scope"`
			Arguments json.RawMessage `json:"arguments"`
		} `json:"examples"`
	}
	if err := json.Unmarshal([]byte(readFile(t, repoRoot(t), "web/public/agent-kit/contract-examples.json")), &samples); err != nil {
		t.Fatal(err)
	}
	if samples.ToolSchemaVersion != mcp.ToolSchemaVersion {
		t.Fatalf("example contract v%d", samples.ToolSchemaVersion)
	}
	tools := map[string]mcp.Tool{}
	for _, tool := range (&api.Server{}).Tools() {
		tools[tool.Name] = tool
	}
	for _, key := range []string{
		"fixed", "dependencies", "privatePublish", "publicPublish", "shareForApproval", "pending", "resolve", "changed", "readOnly", "complete", "unknown", "limited",
		"versionQuality", "unavailableBaseline", "discoverResult", "discoverMethod", "previewReuse", "blockedReuse", "returnDraft", "checkCredits",
		"topicIssueCreate", "topicIssueLink", "topicIssueUnlink", "topicFollowUp", "issueFix", "discussionNotifications", "notificationPreferences", "setNotificationPreferences",
	} {
		if _, ok := samples.Examples[key]; !ok {
			t.Errorf("missing client example %s", key)
		}
	}
	for key, sample := range samples.Examples {
		tool, ok := tools[sample.Name]
		if !ok || tool.Scope != sample.Scope || tool.HostOnly {
			t.Errorf("%s: unexpected tool or scope", key)
			continue
		}
		if err := mcp.ValidateArguments(&tool, sample.Arguments); err != nil {
			t.Errorf("%s: %v", key, err)
		}
	}
}

func TestGoldenMCPToolSchemas(t *testing.T) {
	root := repoRoot(t)
	tools := (&api.Server{}).Tools()
	lines := []string{fmt.Sprintf("toolSchemaVersion=%d", mcp.ToolSchemaVersion)}
	for _, tool := range tools {
		if strings.TrimSpace(tool.Description) == "" {
			t.Fatalf("MCP 工具 %s 缺少描述（冻结 Schema/描述的一部分）", tool.Name)
		}
		if tool.InputSchema["type"] != "object" {
			t.Fatalf("MCP 工具 %s 的 inputSchema 必须是 object，实际 %#v", tool.Name, tool.InputSchema["type"])
		}
		schemaJSON, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatalf("MCP 工具 %s schema 无法序列化: %v", tool.Name, err)
		}
		descHash := sha256.Sum256([]byte(tool.Description))
		schemaHash := sha256.Sum256(schemaJSON)
		lines = append(lines, fmt.Sprintf("%s scope=%s readonly=%t desc=%s schema=%s",
			tool.Name, tool.Scope, tool.ReadOnly, hex.EncodeToString(descHash[:8]), hex.EncodeToString(schemaHash[:8])))
	}
	compareGolden(t, root, "mcp_schemas", lines)
}

// ---------- 配置项 ----------

var configKeyRe = regexp.MustCompile(`"(YAJI_[A-Z0-9_]+)"`)

func sourceConfigKeys(t *testing.T, root string) []string {
	t.Helper()
	set := map[string]bool{}
	for _, rel := range walkGoFiles(t, root, "backend/internal", false) {
		for _, m := range configKeyRe.FindAllStringSubmatch(readFile(t, root, rel), -1) {
			key := m[1]
			if strings.HasSuffix(key, "_") {
				continue // 前缀常量（如 YAJI_AGENT_）
			}
			set[key] = true
		}
	}
	out := make([]string, 0, len(set))
	for key := range set {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

func TestGoldenConfigKeys(t *testing.T) {
	root := repoRoot(t)
	keys := sourceConfigKeys(t, root)
	if len(keys) < 60 {
		t.Fatalf("配置项解析器可能失效：只解析到 %d 个", len(keys))
	}
	compareGolden(t, root, "config_keys", keys)
	// 秘密类配置必须出现在清单中（防止清理时误删安全开关）。
	for _, required := range []string{
		"YAJI_SESSION_SECRET", "YAJI_COOKIE_SECURE", "YAJI_PUBLIC_ORIGIN",
		"YAJI_ALLOW_INSECURE_PUBLIC_HTTP", "YAJI_STRICT_SECRETS",
		"YAJI_RATE_LIMIT_ENABLED", "YAJI_LOG_FORMAT",
	} {
		found := false
		for _, key := range keys {
			if key == required {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("安全配置项 %s 缺失", required)
		}
	}
}

// ---------- 迁移链路（0001–0015 冻结 + head） ----------

type migrationFile struct {
	Version int64
	Name    string
	SHA256  string
}

func readMigrations(t *testing.T, root string) []migrationFile {
	t.Helper()
	dir := filepath.Join(root, "backend/migrations")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读取 migrations 失败: %v", err)
	}
	var out []migrationFile
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatalf("读取迁移 %s 失败: %v", e.Name(), err)
		}
		var version int64
		if _, err := fmt.Sscanf(e.Name(), "%d_", &version); err != nil {
			t.Fatalf("迁移文件名 %s 必须以数字前缀开头: %v", e.Name(), err)
		}
		sum := sha256.Sum256(data)
		out = append(out, migrationFile{Version: version, Name: e.Name(), SHA256: hex.EncodeToString(sum[:])})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out
}

func TestGoldenMigrations(t *testing.T) {
	root := repoRoot(t)
	files := readMigrations(t, root)
	if len(files) < 15 {
		t.Fatalf("迁移数量异常：%d（P1–P3 至少 0001–0015）", len(files))
	}
	lines := make([]string, 0, len(files))
	for _, f := range files {
		lines = append(lines, fmt.Sprintf("%04d %s %s", f.Version, f.Name, f.SHA256))
	}
	compareGolden(t, root, "migrations", lines)

	// 版本必须从 0001 连续递增（禁止改号/插队/重写历史）。
	for i, f := range files {
		want := int64(i + 1)
		if f.Version != want {
			t.Fatalf("迁移版本必须从 0001 连续递增：第 %d 个为 %04d（期望 %04d）", i+1, f.Version, want)
		}
	}
	head := files[len(files)-1].Version
	compareGolden(t, root, "migration_head", []string{fmt.Sprintf("%d", head)})
	// 已执行历史不可重写：0001–0015 的校验和必须与 golden 一致（由上面整体比较保证）。
	if head < 15 {
		t.Fatalf("migration head 不能低于 0015（当前 %d）", head)
	}
}

// ---------- 审计字段 ----------

var auditInsertRe = regexp.MustCompile(`insert into audit\(([^)]+)\)`)

func TestGoldenAuditFields(t *testing.T) {
	root := repoRoot(t)
	src := readFile(t, root, "backend/internal/api/server.go")
	m := auditInsertRe.FindStringSubmatch(src)
	if m == nil {
		t.Fatal("server.go 中找不到 audit insert 字段列表（审计写入被改动？）")
	}
	var columns []string
	for _, col := range strings.Split(m[1], ",") {
		columns = append(columns, "audit."+strings.TrimSpace(col))
	}
	compareGolden(t, root, "audit_fields", columns)
}

// ---------- Registry 协议常量 ----------

func TestRegistryProtocolFrozen(t *testing.T) {
	root := repoRoot(t)
	if dist.Format != "tgz-v1" {
		t.Fatalf("dist 分发格式必须冻结为 tgz-v1，当前 %q", dist.Format)
	}
	handlers := readFile(t, root, "backend/internal/registry/handlers.go")
	for _, needle := range []string{`"schema":   "yaji-registry/v1"`, `"distFormat": "tgz-v1"`} {
		if !strings.Contains(handlers, needle) {
			t.Fatalf("Registry 协议常量缺失/被改动：%s", needle)
		}
	}
	// 包名与 SemVer 规则由领域包守卫（packageid / semver 测试）；这里只冻结对外协议标识。
	if !strings.Contains(readFile(t, root, "docs/registry-storage-mirror.md"), "yaji-registry/v1") {
		t.Fatal("docs/registry-storage-mirror.md 必须记录 yaji-registry/v1")
	}
}

// ---------- 旧路由/旧字段/旧工具零出现 ----------

var legacyRoutes = []string{
	"/api/transfers/downloads/by-id/",
	"/api/admin/quality",
	"/api/works/{workId}/feedback",
	"/api/feedback/{id}",
	"/api/me/feedback",
	"/feedback/{id}/track",
	"/feedback/{id}/resolve",
	"/api/me/feedback/todo",
}

var legacyFields = []string{
	"recommendedVersionId",
	"visibleVersionId",
	"packageSha256",
	"field_removed",
}

var legacyMCPTools = []string{
	"yaji_submit_feedback",
	"yaji_list_my_feedback",
	"yaji_track_feedback",
	"yaji_resolve_feedback",
	"yaji_list_feedback_todo",
	"yaji_get_feedback",
	"yaji_dismiss_report",
	"yaji_admin_withdraw_version",
}

// legacyAllowlist 只允许负控测试/历史迁移/legacy 工具提及旧值。
var legacyAllowlist = []string{
	"backend/cmd/yaji-smoke/",
	"backend/internal/architecture/",
	"backend/internal/contracttest/",
	"backend/migrations/",
	"backend/internal/legacy/",
}

func allowedLegacyPath(rel string) bool {
	for _, prefix := range legacyAllowlist {
		if strings.HasPrefix(rel, prefix) {
			return true
		}
	}
	return false
}

func findLegacyOccurrences(root string) []string {
	var out []string
	var goFiles []string
	goFiles = append(goFiles, walkGoFilesNoT(root, "backend/internal")...)
	goFiles = append(goFiles, walkGoFilesNoT(root, "backend/cmd")...)
	for _, rel := range goFiles {
		if allowedLegacyPath(rel) {
			continue
		}
		src := readFileNoFail(root, rel)
		for _, needle := range append(append([]string{}, legacyRoutes...), legacyFields...) {
			if strings.Contains(src, needle) {
				out = append(out, rel+" 含旧契约值 "+needle)
			}
		}
	}
	// MCP 旧工具：以运行时 Tools() 清单为准（注释里说明“旧工具已删除”不算回归）。
	for _, tool := range (&api.Server{}).Tools() {
		for _, legacy := range legacyMCPTools {
			if tool.Name == legacy {
				out = append(out, "MCP tools/list 仍暴露旧工具 "+legacy)
			}
		}
	}
	// 旧路由不得出现在路由注册源码。
	for _, rel := range []string{"backend/internal/api/server.go", "backend/internal/registry/handlers.go"} {
		src := readFileNoFail(root, rel)
		for _, legacy := range legacyRoutes {
			if strings.Contains(src, legacy) {
				out = append(out, rel+" 注册旧路由 "+legacy)
			}
		}
	}
	return out
}

func walkGoFilesNoT(root, relDir string) []string {
	var files []string
	_ = filepath.WalkDir(filepath.Join(root, relDir), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if d != nil && d.IsDir() && (d.Name() == "vendor" || d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			rel, relErr := filepath.Rel(root, path)
			if relErr == nil {
				files = append(files, filepath.ToSlash(rel))
			}
		}
		return nil
	})
	sort.Strings(files)
	return files
}

func readFileNoFail(root, rel string) string {
	b, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		return ""
	}
	return string(b)
}

func TestLegacyContractZeroOccurrences(t *testing.T) {
	if violations := findLegacyOccurrences(repoRoot(t)); len(violations) > 0 {
		t.Fatalf("旧路由/旧字段/旧 MCP 工具必须零出现（负控/迁移/legacy 工具除外）：\n  %s",
			strings.Join(violations, "\n  "))
	}
}

// ---------- 负控：守卫必须能失败 ----------

func TestContractGuardSelfTest(t *testing.T) {
	// 1) golden 比较器必须能发现缺失/新增。
	missing, extra := diffLines([]string{"a", "b"}, []string{"a", "c"})
	if len(missing) != 1 || missing[0] != "b" || len(extra) != 1 || extra[0] != "c" {
		t.Fatalf("diffLines 负控失败: missing=%v extra=%v", missing, extra)
	}
	if len(normalizeLines([]string{" a ", "", "# x", "a"})) != 1 {
		t.Fatalf("normalizeLines 负控失败")
	}

	// 2) 路由解析器必须能识别新增路由（用合成源码验证，不依赖仓库文件）。
	synthetic := `func routes(m *M) { m.HandleFunc("GET /api/new", h); m.HandleFunc("POST /api/works/{id}", h) }`
	got := routeRe.FindAllStringSubmatch(synthetic, -1)
	if len(got) != 2 || got[0][1] != "GET" || got[1][2] != "/api/works/{id}" {
		t.Fatalf("路由解析器负控失败: %v", got)
	}

	// 3) 错误码解析器必须能从合成源码识别新码。
	var codes []string
	for _, rx := range codePatterns {
		for _, m := range rx.FindAllStringSubmatch(`httpx.Err(400, "brand_new_code", "")`, -1) {
			codes = append(codes, m[1])
		}
	}
	if len(codes) == 0 || codes[0] != "brand_new_code" {
		t.Fatalf("错误码解析器负控失败: %v", codes)
	}
	if validCodeRe.MatchString("http_") {
		t.Fatal("动态拼接前缀不应被当作错误码")
	}

	// 4) 旧值扫描器必须能在合成目录中命中。
	dir := t.TempDir()
	bad := filepath.Join(dir, "backend/internal/api/bad.go")
	if err := os.MkdirAll(filepath.Dir(bad), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad, []byte(`package api
const legacy = "recommendedVersionId"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	hits := findLegacyOccurrences(dir)
	if len(hits) == 0 || !strings.Contains(strings.Join(hits, ","), "bad.go") {
		t.Fatalf("旧值扫描器负控失败: %v", hits)
	}

	// 5) go/parser 可用性自检（防止后续扩展为 AST 守卫时静默失效）。
	if _, err := parser.ParseFile(token.NewFileSet(), bad, nil, 0); err != nil {
		t.Fatalf("go/parser 自检失败: %v", err)
	}
}
