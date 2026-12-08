package artifacts

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"yaji/internal/model"
)

var (
	externalHTMLRef = regexp.MustCompile(`(?i)(?:src|href)\s*=\s*["']\s*(?:https?:)?//`)
	cssExternalRef  = regexp.MustCompile(`(?i)url\(\s*["']?\s*(?:https?:)?//`)
	skillNameRe     = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,62}[a-z0-9])?$`)
)

func fileByName(files []model.FileMeta) map[string]model.FileMeta {
	m := make(map[string]model.FileMeta, len(files))
	for _, f := range files {
		m[f.Path] = f
	}
	return m
}

// findEntry 在文件集中定位指定路径；找不到或格式不支持时返回 FormatError。
func findEntry(files []model.FileMeta, wanted string) (*model.FileMeta, error) {
	if wanted == "" {
		return nil, nil
	}
	if strings.HasPrefix(wanted, "/") || path.Clean(wanted) != wanted {
		return nil, formatErr("invalid_preview_entry", wanted, "预览入口必须是包内相对路径")
	}
	for i := range files {
		if files[i].Path == wanted {
			return &files[i], nil
		}
	}
	return nil, formatErr("invalid_preview_entry", wanted, "预览入口不在文件清单中")
}

// validateFormat 返回默认预览入口与类型相关元数据。
func validateFormat(kind string, files []model.FileMeta, previewEntry string) (*string, map[string]any, error) {
	if kind == "" {
		return nil, nil, formatErr("unsupported_kind", "", "缺少作品类型")
	}
	if previewEntry != "" {
		if _, err := findEntry(files, previewEntry); err != nil {
			return nil, nil, err
		}
	}
	switch kind {
	case KindSkill:
		return validateSkill(files, previewEntry)
	case KindSite:
		// 对外统一为 site；内部按结构识别单 HTML 与打包 SPA（含 index.html）。
		if len(files) == 1 && (strings.EqualFold(path.Ext(files[0].Path), ".html") || strings.EqualFold(path.Ext(files[0].Path), ".htm")) {
			return validateWeb(files, previewEntry)
		}
		return validateSPA(files, previewEntry)
	case KindDoc:
		return validateDoc(files, previewEntry)
	case KindPrompt:
		return validatePrompt(files, previewEntry)
	case KindMCP:
		return validateMCP(files, previewEntry)
	case KindPlugin:
		return validatePlugin(files, previewEntry)
	case KindBundle:
		// 混合内容包没有可预览主入口，只保证文件清单安全后按 tarball 分发。
		return nil, map[string]any{"bundle": true}, nil
	default:
		return nil, nil, formatErr("unsupported_kind", "", "不支持的作品类型："+kind)
	}
}

func entryOr(previewEntry string, def *string) *string {
	if previewEntry != "" {
		e := previewEntry
		return &e
	}
	return def
}

func checkNoExternalResources(files []model.FileMeta, data map[string][]byte) error {
	for _, f := range files {
		lower := strings.ToLower(path.Ext(f.Path))
		var content []byte
		if lower == ".html" || lower == ".htm" || lower == ".css" {
			content = data[f.Path]
		}
		if content == nil {
			continue
		}
		if externalHTMLRef.Match(content) || cssExternalRef.Match(content) {
			return formatErr("external_resource", f.Path, "网页制品只能使用包内资源，拒绝加载外部 http(s) 资源")
		}
	}
	return nil
}

func dataMap(files []model.FileMeta, raw []SourceFile) map[string][]byte {
	m := make(map[string][]byte, len(raw))
	for _, f := range raw {
		m[f.Path] = f.Data
	}
	return m
}

func validateWeb(files []model.FileMeta, previewEntry string) (*string, map[string]any, error) {
	if len(files) != 1 {
		return nil, nil, formatErr("invalid_format", "", "单 HTML 作品只能包含一个文件；需要包内资源请使用打包 SPA 类型")
	}
	f := files[0]
	ext := strings.ToLower(path.Ext(f.Path))
	if ext != ".html" && ext != ".htm" {
		return nil, nil, formatErr("invalid_format", f.Path, "单 HTML 作品的主文件必须是 .html/.htm")
	}
	if previewEntry != "" && previewEntry != f.Path {
		return nil, nil, formatErr("invalid_preview_entry", previewEntry, "单 HTML 作品的预览入口必须是该文件")
	}
	return entryOr(previewEntry, &f.Path), map[string]any{"web": map[string]any{"entry": f.Path, "subtype": "single-html"}}, nil
}

func validateSPA(files []model.FileMeta, previewEntry string) (*string, map[string]any, error) {
	if len(files) < 1 {
		return nil, nil, formatErr("invalid_format", "", "打包 SPA 不能为空")
	}
	var candidates []string
	for _, f := range files {
		if strings.EqualFold(path.Base(f.Path), "index.html") {
			candidates = append(candidates, f.Path)
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		di := strings.Count(candidates[i], "/")
		dj := strings.Count(candidates[j], "/")
		if di != dj {
			return di < dj
		}
		return candidates[i] < candidates[j]
	})
	if len(candidates) == 0 {
		return nil, nil, formatErr("invalid_format", "", "打包 SPA 必须包含 index.html 入口")
	}
	def := candidates[0]
	if previewEntry != "" {
		ext := strings.ToLower(path.Ext(previewEntry))
		if ext != ".html" && ext != ".htm" {
			return nil, nil, formatErr("invalid_preview_entry", previewEntry, "SPA 预览入口必须是 HTML 文件")
		}
	}
	return entryOr(previewEntry, &def), map[string]any{"web": map[string]any{"entry": *entryOr(previewEntry, &def), "subtype": "spa"}}, nil
}

// checkWebResources 在 Analyze 之外检查 HTML/CSS 外部资源；调用方传入原始文件字节。
func checkWebResources(files []model.FileMeta, raw []SourceFile) error {
	return checkNoExternalResources(files, dataMap(files, raw))
}

// ValidateWebResources 供 Analyze 调用：web/spa 类型执行外部资源检查。
func ValidateWebResources(kind string, files []model.FileMeta, raw []SourceFile) error {
	if kind == KindSite {
		return checkWebResources(files, raw)
	}
	return nil
}

func validateSkill(files []model.FileMeta, previewEntry string) (*string, map[string]any, error) {
	var candidates []string
	for _, f := range files {
		if f.Path == "SKILL.md" || strings.HasSuffix(f.Path, "/SKILL.md") {
			candidates = append(candidates, f.Path)
		}
	}
	if len(candidates) != 1 {
		return nil, nil, formatErr("invalid_skill", "", "Skill 包必须且只能包含一个 SKILL.md")
	}
	entry := candidates[0]
	if previewEntry != "" {
		entry = previewEntry
	}
	return &entry, map[string]any{}, nil
}

func validateDoc(files []model.FileMeta, previewEntry string) (*string, map[string]any, error) {
	allowed := map[string]bool{".md": true, ".markdown": true, ".txt": true, ".pdf": true, ".html": true, ".htm": true, ".csv": true, ".docx": true, ".xlsx": true, ".pptx": true}
	if len(files) == 1 {
		ext := strings.ToLower(path.Ext(files[0].Path))
		if !allowed[ext] {
			return nil, nil, formatErr("invalid_format", files[0].Path, "文档主文件类型不支持（支持 md/txt/pdf/html/csv）")
		}
		return entryOr(previewEntry, &files[0].Path), map[string]any{"document": map[string]any{"mainFile": files[0].Path}}, nil
	}
	var main string
	if previewEntry != "" {
		main = previewEntry
	} else {
		for _, prefer := range []string{"README.md", "readme.md", "index.md", "index.html"} {
			for _, f := range files {
				if f.Path == prefer || path.Base(f.Path) == prefer {
					main = f.Path
					break
				}
			}
			if main != "" {
				break
			}
		}
		if main == "" {
			for _, f := range files {
				ext := strings.ToLower(path.Ext(f.Path))
				if ext == ".md" || ext == ".markdown" || ext == ".pdf" || ext == ".txt" || ext == ".docx" || ext == ".xlsx" || ext == ".pptx" {
					main = f.Path
					break
				}
			}
		}
	}
	if main == "" {
		return nil, nil, formatErr("invalid_format", "", "文档包中找不到可预览的主文件；请指定 previewEntry")
	}
	ext := strings.ToLower(path.Ext(main))
	if !allowed[ext] {
		return nil, nil, formatErr("invalid_preview_entry", main, "文档预览入口类型不支持")
	}
	return entryOr(previewEntry, &main), map[string]any{"document": map[string]any{"mainFile": main}}, nil
}

func validatePrompt(files []model.FileMeta, previewEntry string) (*string, map[string]any, error) {
	allowed := map[string]bool{".md": true, ".markdown": true, ".txt": true, ".json": true, ".yaml": true, ".yml": true, ".prompt": true, ".xml": true}
	var main string
	if len(files) == 1 {
		main = files[0].Path
	} else if previewEntry != "" {
		main = previewEntry
	} else {
		for _, f := range files {
			if allowed[strings.ToLower(path.Ext(f.Path))] {
				main = f.Path
				break
			}
		}
	}
	if main == "" {
		return nil, nil, formatErr("invalid_format", "", "提示词包中找不到主文件；请指定 previewEntry")
	}
	if !allowed[strings.ToLower(path.Ext(main))] {
		return nil, nil, formatErr("invalid_format", main, "提示词主文件类型不支持")
	}
	// 主文件非空且文本有效（Analyze 已校验 UTF-8）。
	for _, f := range files {
		if f.Path == main && f.Size == 0 {
			return nil, nil, formatErr("empty_artifact", main, "提示词主文件不能为空")
		}
	}
	return entryOr(previewEntry, &main), map[string]any{"prompt": map[string]any{"mainFile": main}}, nil
}

func validateMCP(files []model.FileMeta, previewEntry string) (*string, map[string]any, error) {
	var candidate *model.FileMeta
	if previewEntry != "" {
		c, err := findEntry(files, previewEntry)
		if err != nil {
			return nil, nil, err
		}
		candidate = c
	}
	if candidate == nil {
		for i := range files {
			if strings.EqualFold(path.Ext(files[i].Path), ".json") {
				candidate = &files[i]
				break
			}
		}
	}
	if candidate == nil {
		return nil, nil, formatErr("invalid_format", "", "MCP 描述必须是 JSON 文件")
	}
	// 原始内容在 Analyze 阶段未保留在 Analysis；由 ValidateContent 在调用链上补充。
	entry := candidate.Path
	return &entry, map[string]any{"mcp": map[string]any{"manifest": candidate.Path}}, nil
}

func validatePlugin(files []model.FileMeta, previewEntry string) (*string, map[string]any, error) {
	preferred := []string{"plugin.json", ".claude-plugin/plugin.json", ".codex-plugin/plugin.json"}
	var manifest *model.FileMeta
	m := fileByName(files)
	for _, p := range preferred {
		if f, ok := m[p]; ok {
			ff := f
			manifest = &ff
			break
		}
	}
	if manifest == nil {
		for i := range files {
			if strings.HasSuffix(files[i].Path, "/plugin.json") {
				manifest = &files[i]
				break
			}
		}
	}
	if manifest == nil && len(files) == 1 && strings.EqualFold(path.Ext(files[0].Path), ".json") {
		manifest = &files[0]
	}
	if manifest == nil {
		return nil, nil, formatErr("invalid_format", "", "插件包必须包含 plugin.json（或 .claude-plugin/plugin.json / .codex-plugin/plugin.json）")
	}
	entry := manifest.Path
	return &entry, map[string]any{"plugin": map[string]any{"manifest": manifest.Path}}, nil
}

// ValidateContentJSON 对 Skill 的 SKILL.md、MCP/插件 manifest 做内容级校验，并返回提取的元数据。
// 必须在 Analyze 之后、Finalize 之前调用；raw 是解包后的原始文件。
func ValidateContentJSON(kind string, raw []SourceFile, previewEntry string) (map[string]any, error) {
	data := map[string][]byte{}
	for _, f := range raw {
		data[f.Path] = f.Data
	}
	switch kind {
	case KindSkill:
		var skillPath string
		for _, f := range raw {
			if f.Path == "SKILL.md" || strings.HasSuffix(f.Path, "/SKILL.md") {
				if skillPath != "" {
					return nil, formatErr("invalid_skill", f.Path, "Skill 包只能有一个 SKILL.md")
				}
				skillPath = f.Path
			}
		}
		if skillPath == "" {
			return nil, formatErr("invalid_skill", "", "Skill 包必须包含 SKILL.md")
		}
		root := ""
		if idx := strings.LastIndex(skillPath, "/"); idx > 0 {
			root = skillPath[:idx]
			for _, f := range raw {
				if !strings.HasPrefix(f.Path, root+"/") {
					return nil, formatErr("invalid_skill", f.Path, "SKILL.md 位于子目录时，包内所有文件必须位于该目录下")
				}
			}
		}
		name, desc, license, err := parseSkillFrontmatter(string(data[skillPath]))
		if err != nil {
			return nil, formatErr("invalid_skill", skillPath, err.Error())
		}
		if name == "" || !skillNameRe.MatchString(name) {
			return nil, formatErr("invalid_skill", skillPath, "SKILL.md frontmatter 的 name 缺失或不合法（小写字母开头，可含数字与连字符）")
		}
		if len(desc) < 1 || len(desc) > 1024 {
			return nil, formatErr("invalid_skill", skillPath, "SKILL.md frontmatter 的 description 必须为 1–1024 字符")
		}
		meta := map[string]any{"name": name, "description": desc, "skillFile": skillPath}
		if license != "" {
			meta["license"] = license
		}
		return map[string]any{"skill": meta}, nil
	case KindMCP:
		manifestPath, _ := mcpOrPluginManifest(kind, raw, previewEntry)
		if manifestPath == "" {
			return nil, formatErr("invalid_format", "", "找不到 MCP 描述 JSON")
		}
		var doc map[string]any
		if err := json.Unmarshal(data[manifestPath], &doc); err != nil {
			return nil, formatErr("invalid_format", manifestPath, "MCP 描述不是有效 JSON")
		}
		name, _ := doc["name"].(string)
		if strings.TrimSpace(name) == "" {
			return nil, formatErr("invalid_format", manifestPath, "MCP 描述缺少 name")
		}
		_, hasDesc := doc["description"]
		_, hasPackages := doc["packages"]
		_, hasRemotes := doc["remotes"]
		_, hasVersion := doc["version"]
		if !hasDesc && !hasPackages && !hasRemotes && !hasVersion {
			return nil, formatErr("invalid_format", manifestPath, "MCP 描述至少需要 description/packages/remotes/version 之一")
		}
		// 字段存在不等于结构合法：类型错误必须拒绝，不能因此判定 formatCheck=passed。
		if v, ok := doc["description"]; ok {
			if _, isStr := v.(string); !isStr {
				return nil, formatErr("invalid_format", manifestPath, "MCP 描述的 description 必须是字符串")
			}
		}
		if v, ok := doc["version"]; ok {
			if _, isStr := v.(string); !isStr {
				return nil, formatErr("invalid_format", manifestPath, "MCP 描述的 version 必须是字符串")
			}
		}
		if v, ok := doc["remotes"]; ok {
			list, isArr := v.([]any)
			if !isArr {
				return nil, formatErr("invalid_format", manifestPath, "MCP 描述的 remotes 必须是数组")
			}
			for i, item := range list {
				obj, isObj := item.(map[string]any)
				if !isObj {
					return nil, formatErr("invalid_format", manifestPath, fmt.Sprintf("remotes[%d] 必须是对象", i))
				}
				typ, isStr := obj["type"].(string)
				if !isStr || strings.TrimSpace(typ) == "" {
					return nil, formatErr("invalid_format", manifestPath, fmt.Sprintf("remotes[%d].type 必须是非空字符串", i))
				}
				remoteURL, isStr := obj["url"].(string)
				if !isStr || !validMCPRemoteURL(remoteURL) {
					return nil, formatErr("invalid_format", manifestPath, fmt.Sprintf("remotes[%d].url 必须是合法的 http/https 地址且不含凭据", i))
				}
			}
		}
		if v, ok := doc["packages"]; ok {
			list, isArr := v.([]any)
			if !isArr {
				return nil, formatErr("invalid_format", manifestPath, "MCP 描述的 packages 必须是数组")
			}
			for i, item := range list {
				if _, isObj := item.(map[string]any); !isObj {
					return nil, formatErr("invalid_format", manifestPath, fmt.Sprintf("packages[%d] 必须是对象", i))
				}
			}
		}
		return map[string]any{"mcp": map[string]any{"name": name, "manifest": manifestPath}}, nil
	case KindPlugin:
		manifestPath, _ := mcpOrPluginManifest(kind, raw, previewEntry)
		if manifestPath == "" {
			return nil, formatErr("invalid_format", "", "找不到插件 manifest")
		}
		var doc map[string]any
		if err := json.Unmarshal(data[manifestPath], &doc); err != nil {
			return nil, formatErr("invalid_format", manifestPath, "插件 manifest 不是有效 JSON")
		}
		name, _ := doc["name"].(string)
		if strings.TrimSpace(name) == "" {
			return nil, formatErr("invalid_format", manifestPath, "插件 manifest 缺少 name")
		}
		meta := map[string]any{"name": name, "manifest": manifestPath}
		if v, ok := doc["version"].(string); ok {
			meta["version"] = v
		}
		return map[string]any{"plugin": meta}, nil
	}
	return nil, nil
}

// validMCPRemoteURL 校验 MCP remotes.url：必须是 http/https 绝对地址且不含凭据。
func validMCPRemoteURL(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Host == "" || u.Hostname() == "" {
		return false
	}
	return u.Scheme == "http" || u.Scheme == "https"
}

func mcpOrPluginManifest(kind string, raw []SourceFile, previewEntry string) (string, *SourceFile) {
	if previewEntry != "" {
		for i := range raw {
			if raw[i].Path == previewEntry {
				return previewEntry, &raw[i]
			}
		}
	}
	preferred := []string{"plugin.json", ".claude-plugin/plugin.json", ".codex-plugin/plugin.json"}
	for _, p := range preferred {
		for i := range raw {
			if raw[i].Path == p {
				return p, &raw[i]
			}
		}
	}
	for i := range raw {
		if strings.EqualFold(path.Ext(raw[i].Path), ".json") {
			return raw[i].Path, &raw[i]
		}
	}
	return "", nil
}

// parseSkillFrontmatter 解析 SKILL.md 的 YAML frontmatter 的最小子集（name/description/license）。
// 不联网、不执行 YAML 标签；仅供结构校验。
func parseSkillFrontmatter(content string) (name, description, license string, err error) {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	if !strings.HasPrefix(content, "---\n") {
		return "", "", "", fmt.Errorf("SKILL.md 必须以 YAML frontmatter（---）开头")
	}
	rest := content[4:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return "", "", "", fmt.Errorf("SKILL.md frontmatter 缺少结束 ---")
	}
	block := rest[:end]
	lines := strings.Split(block, "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k != "name" && k != "description" && k != "license" {
			continue
		}
		if v == ">" || v == ">-" || v == "|" || v == "|-" {
			var parts []string
			for i+1 < len(lines) {
				next := lines[i+1]
				if next != "" && !strings.HasPrefix(next, " ") && !strings.HasPrefix(next, "\t") {
					break
				}
				parts = append(parts, strings.TrimSpace(next))
				i++
			}
			v = strings.TrimSpace(strings.Join(parts, " "))
		}
		v = strings.TrimSpace(strings.Trim(v, `"'`))
		switch k {
		case "name":
			name = v
		case "description":
			description = v
		case "license":
			license = v
		}
	}
	if !utf8.ValidString(name) || !utf8.ValidString(description) {
		return "", "", "", fmt.Errorf("SKILL.md frontmatter 不是有效 UTF-8")
	}
	return name, description, license, nil
}

// PreviewKind 返回 VersionView.preview.kind。
func PreviewKind(kind string) string {
	switch kind {
	case KindSite:
		return "web"
	case KindDoc:
		return "document"
	default:
		return "file"
	}
}
