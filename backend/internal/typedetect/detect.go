package typedetect

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

// FileEntry 是类型检测所需的单个文件事实。Content 可选：当前规则只依赖路径/大小，
// 保留 Content 供后续内容级启发式（例如提示词正文识别）使用。
type FileEntry struct {
	Path    string `json:"path"`
	Size    int64  `json:"size,omitempty"`
	Content []byte `json:"-"`
}

// Manifest 是 yaji-package.json 中与类型识别相关的字段（由调用方解析后注入）。
// Present=true 但 Kind 为空时视为缺少类型声明，仍按文件自动识别并记录警告。
type Manifest struct {
	Present    bool   `json:"present"`
	Kind       string `json:"kind,omitempty"`
	DocSubtype string `json:"docSubtype,omitempty"`
}

// Candidate 是歧义时并列展示的一个类型候选（具体标识文件）。
type Candidate struct {
	Kind       string `json:"kind"`
	DocSubtype string `json:"docSubtype,omitempty"`
	Marker     string `json:"marker"`         // 标识文件名，如 SKILL.md / plugin.json / index.html
	Path       string `json:"path"`           // 包内相对路径
	Root       bool   `json:"root,omitempty"` // 是否位于包根（剥掉包裹目录后）
}

// Conflict 是类型识别过程中的冲突/异常证据，不静默丢弃。
type Conflict struct {
	Code    string   `json:"code"`
	Message string   `json:"message"`
	Paths   []string `json:"paths,omitempty"`
}

// Detection 是类型识别结果，字段对应 works.kind / kind_status / kind_source /
// kind_confidence / doc_subtype 与版本视图 entry，便于 handler 直接落库。
type Detection struct {
	Kind           string      `json:"kind"`                 // 识别出的作品类型；歧义/非法时为空
	DocSubtype     string      `json:"docSubtype,omitempty"` // 仅 kind=doc
	KindSource     string      `json:"kindSource"`           // auto / manifest / user / legacy
	KindConfidence string      `json:"kindConfidence"`       // high / medium / low
	Entry          string      `json:"entry,omitempty"`      // 建议的主文件/预览入口，可为空（doc/collection 允许无主文档）
	Reason         string      `json:"reason"`               // 中文可读依据，便于 UI/Agent 解释
	Ambiguous      bool        `json:"ambiguous"`            // 多个冲突标识，未自动选择
	Candidates     []Candidate `json:"candidates,omitempty"` // 歧义候选（不静默选一个）
	Conflicts      []Conflict  `json:"conflicts,omitempty"`  // 声明与文件不一致等证据
	Question       string      `json:"question,omitempty"`   // 歧义时唯一的最小问题
	KindStatus     string      `json:"kindStatus,omitempty"` // 供直接落库：resolved / pending
}

// 新增冲突编码：清单缺少必填 kind。
const ConflictManifestKindMissing = "manifest_kind_missing"

// Detect 按 §3.3.7 的优先级自动识别作品类型（不含优先级 1 的用户显式指定）。
//
// 识别顺序：yaji-package.json → 原生标识文件 → 文件构成 → bundle 兜底。
// 同一层出现多个冲突标识时返回 Ambiguous=true 的候选列表与一个最小问题，
// 由调用方让用户确认；doc/collection 没有主文档不是错误，Entry 为空即可发布。
func Detect(files []FileEntry, manifest Manifest) Detection {
	ctx := buildFileContext(files)
	if manifest.Present && manifest.Kind != "" {
		return detectByManifest(ctx, manifest)
	}
	if d, ok := detectByNativeMarkers(ctx); ok {
		if manifest.Present && manifest.Kind == "" {
			d.Conflicts = append(d.Conflicts, Conflict{
				Code:    ConflictManifestKindMissing,
				Message: "yaji-package.json 缺少必填字段 kind，已按文件自动识别",
			})
		}
		return d
	}
	d := detectByStructure(ctx)
	if manifest.Present && manifest.Kind == "" {
		d.Conflicts = append(d.Conflicts, Conflict{
			Code:    ConflictManifestKindMissing,
			Message: "yaji-package.json 缺少必填字段 kind，已按文件自动识别",
		})
	}
	return d
}

// DetectWithUser 处理优先级 1：用户/Agent 显式指定类型。
// 仍按文件做可行性检查：与清单声明或自动识别不一致时保留用户选择并返回冲突证据，
// 由调用方决定“错误或警告”（§3.3.7：不匹配返回错误或警告，不静默改写）。
func DetectWithUser(userKind string, files []FileEntry, manifest Manifest) Detection {
	if !IsValidKind(userKind) {
		return Detection{
			Kind:           "",
			KindSource:     KindSourceUser,
			KindConfidence: ConfidenceLow,
			KindStatus:     KindStatusPending,
			Reason:         "用户指定的作品类型非法，无法采用",
			Conflicts: []Conflict{{
				Code:    ConflictInvalidUserKind,
				Message: "显式指定的 kind 不在 skill|site|doc|prompt|mcp|plugin|bundle 内：" + userKind,
			}},
		}
	}
	ctx := buildFileContext(files)
	auto := Detect(files, manifest)
	d := Detection{
		Kind:           userKind,
		KindSource:     KindSourceUser,
		KindConfidence: ConfidenceHigh,
		KindStatus:     KindStatusResolved,
		Reason:         "用户/Agent 显式指定类型 " + userKind,
	}
	if userKind == KindDoc {
		if manifest.Present && IsValidDocSubtype(manifest.DocSubtype) {
			d.DocSubtype = manifest.DocSubtype
		} else {
			d.DocSubtype = InferDocSubtype(files)
		}
	}
	d.Entry = entryForKind(userKind, ctx)
	if manifest.Present && manifest.Kind != "" && manifest.Kind != userKind {
		d.Conflicts = append(d.Conflicts, Conflict{
			Code:    ConflictManifestKindMismatch,
			Message: "用户指定的类型与 yaji-package.json 的 kind 不一致：用户 " + userKind + "，清单 " + manifest.Kind,
			Paths:   []string{"yaji-package.json"},
		})
	}
	if auto.Ambiguous {
		d.Conflicts = append(d.Conflicts, Conflict{
			Code:    ConflictUserKindMismatch,
			Message: "包内存在多个原生标识，已按用户显式选择采用 " + userKind,
			Paths:   candidatePaths(auto.Candidates),
		})
	} else if auto.Kind != "" && auto.Kind != userKind {
		d.Conflicts = append(d.Conflicts, Conflict{
			Code:    ConflictUserKindMismatch,
			Message: "用户指定类型 " + userKind + " 与自动识别结果 " + auto.Kind + " 不一致，请确认",
			Paths:   conflictPaths(auto),
		})
	}
	return d
}

// detectByManifest 处理优先级 2：yaji-package.json 的 kind 优先。
// 与文件冲突时不改写声明，只返回冲突证据并把置信度降为 medium。
func detectByManifest(ctx []fileCtx, manifest Manifest) Detection {
	kind := manifest.Kind
	if !IsValidKind(kind) {
		return Detection{
			Kind:           "",
			KindSource:     KindSourceManifest,
			KindConfidence: ConfidenceLow,
			KindStatus:     KindStatusPending,
			Reason:         "yaji-package.json 的 kind 非法，无法采用",
			Conflicts: []Conflict{{
				Code:    ConflictInvalidManifestKind,
				Message: "yaji-package.json 的 kind 不是合法枚举值：" + kind,
				Paths:   []string{"yaji-package.json"},
			}},
		}
	}
	d := Detection{
		Kind:           kind,
		KindSource:     KindSourceManifest,
		KindConfidence: ConfidenceHigh,
		KindStatus:     KindStatusResolved,
	}
	if kind == KindDoc {
		switch {
		case IsValidDocSubtype(manifest.DocSubtype):
			d.DocSubtype = manifest.DocSubtype
		default:
			if manifest.DocSubtype != "" {
				d.Conflicts = append(d.Conflicts, Conflict{
					Code:    ConflictDocSubtypeNotAllowed,
					Message: "docSubtype 只能是 single 或 collection，已按文件构成推断：" + manifest.DocSubtype,
					Paths:   []string{"yaji-package.json"},
				})
			}
			d.DocSubtype = InferDocSubtype(fileEntries(ctx))
		}
	} else if manifest.DocSubtype != "" {
		d.Conflicts = append(d.Conflicts, Conflict{
			Code:    ConflictDocSubtypeNotAllowed,
			Message: "docSubtype 仅适用于 kind=doc，已忽略",
			Paths:   []string{"yaji-package.json"},
		})
	}
	d.Entry = entryForKind(kind, ctx)
	markers := collectNativeMarkers(ctx)
	if len(markers) > 1 {
		d.Conflicts = append(d.Conflicts, Conflict{
			Code:    ConflictMultipleNativeMarkers,
			Message: fmt.Sprintf("包内有 %d 个原生标识文件，请确认入口", len(markers)),
			Paths:   candidatePaths(markers),
		})
	}
	var mismatched []Candidate
	for _, m := range markers {
		if m.Kind != kind {
			mismatched = append(mismatched, m)
		}
	}
	if len(mismatched) > 0 {
		d.Conflicts = append(d.Conflicts, Conflict{
			Code:    ConflictNativeMarkerConflict,
			Message: "清单声明类型为 " + kind + "，但包内存在其他原生标识文件；按清单类型保留，请确认",
			Paths:   candidatePaths(mismatched),
		})
	}
	if kind == KindDoc && !hasReadableDocument(ctx) {
		d.Reason = "按 yaji-package.json 声明为 doc，但包内未发现可读文档；doc/collection 允许无主文档，仍可发布"
	} else {
		d.Reason = "按 yaji-package.json 声明的类型 " + kind + " 采用"
	}
	if len(d.Conflicts) > 0 {
		d.KindConfidence = ConfidenceMedium
		d.Reason += "；检测到与文件构成不一致的证据，请确认"
	}
	return d
}

// detectByNativeMarkers 处理优先级 3：原生标识文件。
// 返回 ok=false 表示没有原生标识，需要继续按文件构成识别。
func detectByNativeMarkers(ctx []fileCtx) (Detection, bool) {
	markers := collectNativeMarkers(ctx)
	if len(markers) == 0 {
		return Detection{}, false
	}
	if len(markers) == 1 {
		m := markers[0]
		confidence := ConfidenceHigh
		// 非根目录的标识文件置信度降为中，避免把示例/子工程误当入口。
		if !m.Root {
			confidence = ConfidenceMedium
		}
		return Detection{
			Kind:           m.Kind,
			DocSubtype:     m.DocSubtype,
			KindSource:     KindSourceAuto,
			KindConfidence: confidence,
			KindStatus:     KindStatusResolved,
			Entry:          m.Path,
			Reason:         "检测到原生标识文件 " + m.Path + "，识别为 " + m.Kind,
		}, true
	}
	// 多个冲突标识：不自动选一个，返回候选与最小问题。
	distinct := map[string]struct{}{}
	for _, m := range markers {
		distinct[m.Kind] = struct{}{}
	}
	var question string
	if len(distinct) == 1 {
		question = fmt.Sprintf("包内有 %d 个 %s 标识文件，请确认哪一个作为入口或合并为一个包。", len(markers), markers[0].Kind)
	} else {
		question = fmt.Sprintf("包内同时存在 %s 等多种原生标识，请确认作品类型。", strings.Join(kindNames(distinct), "、"))
	}
	return Detection{
		Kind:           "",
		KindSource:     KindSourceAuto,
		KindConfidence: ConfidenceLow,
		KindStatus:     KindStatusPending,
		Reason:         fmt.Sprintf("检测到 %d 个冲突的原生标识文件，未自动选择类型", len(markers)),
		Ambiguous:      true,
		Candidates:     markers,
		Question:       question,
		Conflicts: []Conflict{{
			Code:    ConflictMultipleNativeMarkers,
			Message: "多个原生标识文件会造成类型歧义，需用户确认",
			Paths:   candidatePaths(markers),
		}},
	}, true
}

// detectByStructure 处理优先级 4/5：文件构成 → doc/prompt，兜底 bundle。
func detectByStructure(ctx []fileCtx) Detection {
	var docs []fileCtx
	for _, f := range ctx {
		if isReadableDocumentExt(f.ext) || f.ext == ".prompt" {
			docs = append(docs, f)
		}
	}
	switch {
	case len(docs) == 1:
		f := docs[0]
		if isPromptFile(f) {
			return Detection{
				Kind:           KindPrompt,
				KindSource:     KindSourceAuto,
				KindConfidence: promptConfidence(f),
				KindStatus:     KindStatusResolved,
				Entry:          f.entry.Path,
				Reason:         "检测到唯一提示词文件 " + f.entry.Path + "，识别为提示词",
			}
		}
		return Detection{
			Kind:           KindDoc,
			DocSubtype:     DocSubtypeSingle,
			KindSource:     KindSourceAuto,
			KindConfidence: ConfidenceHigh,
			KindStatus:     KindStatusResolved,
			Entry:          f.entry.Path,
			Reason:         "检测到 1 个可读文档 " + f.entry.Path + "，识别为文档 · 单篇",
		}
	case len(docs) > 1:
		if allPromptFiles(docs) {
			return Detection{
				Kind:           KindPrompt,
				KindSource:     KindSourceAuto,
				KindConfidence: ConfidenceMedium,
				KindStatus:     KindStatusResolved,
				Entry:          promptMain(docs),
				Reason:         fmt.Sprintf("检测到 %d 个提示词文件，识别为提示词", len(docs)),
			}
		}
		readable := make([]fileCtx, 0, len(docs))
		for _, f := range docs {
			if isReadableDocumentExt(f.ext) {
				readable = append(readable, f)
			}
		}
		entry := mainDocument(readable)
		reason := fmt.Sprintf("检测到 %d 个可读文档，识别为文档 · 文档集", len(readable))
		if entry == "" {
			reason += "；无 README/index 主文档，按生成的文档目录展示（允许发布）"
		} else {
			reason += "；主文档 " + entry
		}
		return Detection{
			Kind:           KindDoc,
			DocSubtype:     DocSubtypeCollection,
			KindSource:     KindSourceAuto,
			KindConfidence: ConfidenceHigh,
			KindStatus:     KindStatusResolved,
			Entry:          entry,
			Reason:         reason,
		}
	default:
		reason := fmt.Sprintf("包内 %d 个文件均无文档/网页/Skill/MCP/插件语义，按文件包（bundle）兜底", len(ctx))
		if len(ctx) == 0 {
			reason = "包内没有文件，按文件包（bundle）兜底"
		}
		return Detection{
			Kind:           KindBundle,
			KindSource:     KindSourceAuto,
			KindConfidence: ConfidenceLow,
			KindStatus:     KindStatusResolved,
			Reason:         reason,
		}
	}
}

// fileCtx 是清洗后的文件事实：rel 为相对“包根”的路径（自动剥掉单一包裹目录）。
type fileCtx struct {
	entry FileEntry
	rel   string // 小写敏感的原路径（相对包根）
	base  string // 小写 basename
	ext   string // 小写扩展名
	root  bool   // 是否位于包根
}

func buildFileContext(files []FileEntry) []fileCtx {
	cleaned := make([]string, 0, len(files))
	entries := make([]FileEntry, 0, len(files))
	for _, f := range files {
		p := cleanPackagePath(f.Path)
		if p == "" {
			continue
		}
		cleaned = append(cleaned, p)
		entries = append(entries, f)
	}
	wrapper := commonWrapper(cleaned)
	ctx := make([]fileCtx, 0, len(entries))
	for i, p := range cleaned {
		rel := strings.TrimPrefix(p, wrapper)
		ctx = append(ctx, fileCtx{
			entry: entries[i],
			rel:   rel,
			base:  strings.ToLower(path.Base(rel)),
			ext:   strings.ToLower(path.Ext(rel)),
			root:  !strings.Contains(rel, "/"),
		})
	}
	sort.Slice(ctx, func(i, j int) bool { return ctx[i].rel < ctx[j].rel })
	return ctx
}

// cleanPackagePath 统一分隔符、去掉 ./ 与根斜杠，返回包内相对路径；无法安全使用的路径返回空。
func cleanPackagePath(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	if p == "" || strings.HasSuffix(p, "/") {
		return ""
	}
	for strings.HasPrefix(p, "./") {
		p = p[2:]
	}
	p = strings.TrimPrefix(p, "/")
	if p == "" || p == "." {
		return ""
	}
	p = path.Clean(p)
	if p == "." || p == ".." || strings.HasPrefix(p, "../") {
		return ""
	}
	return p
}

// commonWrapper 返回所有文件共同的唯一顶层目录前缀（如 "repo/"），没有则返回空。
// Git 导入的仓库常带一层目录，识别时按包根处理；证据仍用调用方原始路径。
func commonWrapper(cleaned []string) string {
	if len(cleaned) == 0 {
		return ""
	}
	prefix := ""
	for i, p := range cleaned {
		parts := strings.SplitN(p, "/", 2)
		if len(parts) < 2 {
			return ""
		}
		cand := parts[0] + "/"
		if i == 0 {
			prefix = cand
			continue
		}
		if !strings.HasPrefix(p, prefix) {
			return ""
		}
	}
	return prefix
}

// collectNativeMarkers 收集原生标识文件，按类型与路径稳定排序。
func collectNativeMarkers(ctx []fileCtx) []Candidate {
	var markers []Candidate
	for _, f := range ctx {
		switch {
		case strings.EqualFold(f.base, "skill.md"):
			markers = append(markers, Candidate{Kind: KindSkill, Marker: "SKILL.md", Path: f.entry.Path, Root: f.root})
		case f.base == "plugin.json":
			markers = append(markers, Candidate{Kind: KindPlugin, Marker: "plugin.json", Path: f.entry.Path, Root: f.root})
		case f.root && isMCPDescriptor(f.base):
			markers = append(markers, Candidate{Kind: KindMCP, Marker: f.base, Path: f.entry.Path, Root: true})
		case f.root && (f.base == "index.html" || f.base == "index.htm"):
			markers = append(markers, Candidate{Kind: KindSite, Marker: "index.html", Path: f.entry.Path, Root: true})
		}
	}
	sort.SliceStable(markers, func(i, j int) bool {
		if kindOrder[markers[i].Kind] != kindOrder[markers[j].Kind] {
			return kindOrder[markers[i].Kind] < kindOrder[markers[j].Kind]
		}
		return markers[i].Path < markers[j].Path
	})
	return markers
}

func isMCPDescriptor(base string) bool {
	switch base {
	case "server.json", "mcp.json", ".mcp.json":
		return true
	}
	return false
}

func isReadableDocumentExt(ext string) bool {
	switch ext {
	case ".md", ".markdown", ".txt", ".pdf", ".html", ".htm", ".rst", ".docx", ".xlsx", ".pptx":
		return true
	}
	return false
}

func isPreviewableAttachmentExt(ext string) bool {
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".bmp", ".avif":
		return true
	}
	return false
}

// isPromptFile 依据文件名/扩展名判断提示词文件：.prompt 高置信；
// 文件名含 prompt/提示词/指令 的文本文件按中置信处理（作者可改类型）。
func isPromptFile(f fileCtx) bool {
	if f.ext == ".prompt" {
		return true
	}
	if f.ext != ".md" && f.ext != ".markdown" && f.ext != ".txt" {
		return false
	}
	stem := strings.ToLower(strings.TrimSuffix(f.base, f.ext))
	for _, marker := range []string{"prompt", "sysprompt", "system-prompt", "提示词", "指令"} {
		if strings.Contains(stem, marker) {
			return true
		}
	}
	return false
}

func promptConfidence(f fileCtx) string {
	if f.ext == ".prompt" {
		return ConfidenceHigh
	}
	return ConfidenceMedium
}

func allPromptFiles(docs []fileCtx) bool {
	if len(docs) == 0 {
		return false
	}
	for _, f := range docs {
		if !isPromptFile(f) {
			return false
		}
	}
	return true
}

// mainDocument 选取文档集主文档：优先包根 README.md / index.md / index.html，
// 其次任意层级的同名文件；都没有时返回空（允许无主文档）。
func mainDocument(docs []fileCtx) string {
	if len(docs) == 0 {
		return ""
	}
	preferred := []string{"readme.md", "readme.markdown", "readme.txt", "index.md", "index.markdown", "index.html", "index.htm"}
	for _, name := range preferred {
		for _, f := range docs {
			if f.root && f.base == name {
				return f.entry.Path
			}
		}
	}
	for _, name := range preferred {
		for _, f := range docs {
			if f.base == name {
				return f.entry.Path
			}
		}
	}
	return ""
}

// promptMain 选取提示词主文件：优先文件名带提示词标记的根文件，其次 README/index，最后第一个文件。
func promptMain(docs []fileCtx) string {
	for _, f := range docs {
		if f.root && isPromptFile(f) {
			return f.entry.Path
		}
	}
	for _, f := range docs {
		if isPromptFile(f) {
			return f.entry.Path
		}
	}
	if main := mainDocument(docs); main != "" {
		return main
	}
	if len(docs) > 0 {
		return docs[0].entry.Path
	}
	return ""
}

// entryForKind 按作品类型推导建议主文件/预览入口；找不到时返回空（doc/collection 允许）。
func entryForKind(kind string, ctx []fileCtx) string {
	switch kind {
	case KindSite:
		for _, f := range ctx {
			if f.root && (f.base == "index.html" || f.base == "index.htm") {
				return f.entry.Path
			}
		}
		for _, f := range ctx {
			if f.base == "index.html" || f.base == "index.htm" {
				return f.entry.Path
			}
		}
	case KindSkill:
		return findPreferred(ctx, func(f fileCtx) bool { return strings.EqualFold(f.base, "skill.md") })
	case KindPlugin:
		// 优先根 plugin.json，其次 .claude-plugin / .codex-plugin 清单。
		if p := findPreferred(ctx, func(f fileCtx) bool { return f.root && f.base == "plugin.json" }); p != "" {
			return p
		}
		return findPreferred(ctx, func(f fileCtx) bool { return f.base == "plugin.json" })
	case KindMCP:
		for _, name := range []string{"server.json", "mcp.json", ".mcp.json"} {
			if p := findPreferred(ctx, func(f fileCtx) bool { return f.root && f.base == name }); p != "" {
				return p
			}
		}
	case KindDoc:
		var docs []fileCtx
		for _, f := range ctx {
			if isReadableDocumentExt(f.ext) {
				docs = append(docs, f)
			}
		}
		if main := mainDocument(docs); main != "" {
			return main
		}
		if len(docs) == 1 {
			return docs[0].entry.Path
		}
		// 没有可读文档时，单张图片可作为文档主文件（作者显式指定 doc 的场景）。
		var attachments []fileCtx
		for _, f := range ctx {
			if isPreviewableAttachmentExt(f.ext) {
				attachments = append(attachments, f)
			}
		}
		if len(attachments) == 1 {
			return attachments[0].entry.Path
		}
	case KindPrompt:
		return promptMain(func() []fileCtx {
			var docs []fileCtx
			for _, f := range ctx {
				if isReadableDocumentExt(f.ext) {
					docs = append(docs, f)
				}
			}
			return docs
		}())
	}
	return ""
}

// findPreferred 返回满足条件且最浅、路径序最前的文件路径。
func findPreferred(ctx []fileCtx, match func(fileCtx) bool) string {
	var best *fileCtx
	for i := range ctx {
		f := ctx[i]
		if !match(f) {
			continue
		}
		if best == nil {
			best = &ctx[i]
			continue
		}
		if relDepth(f.rel) < relDepth(best.rel) || (relDepth(f.rel) == relDepth(best.rel) && f.rel < best.rel) {
			best = &ctx[i]
		}
	}
	if best == nil {
		return ""
	}
	return best.entry.Path
}

func relDepth(rel string) int { return strings.Count(rel, "/") }

func hasReadableDocument(ctx []fileCtx) bool {
	for _, f := range ctx {
		if isReadableDocumentExt(f.ext) {
			return true
		}
	}
	return false
}

func candidatePaths(cands []Candidate) []string {
	out := make([]string, 0, len(cands))
	for _, c := range cands {
		out = append(out, c.Path)
	}
	return out
}

func conflictPaths(d Detection) []string {
	var out []string
	for _, c := range d.Conflicts {
		out = append(out, c.Paths...)
	}
	return out
}

func kindNames(set map[string]struct{}) []string {
	names := make([]string, 0, len(set))
	for k := range set {
		names = append(names, k)
	}
	sort.Slice(names, func(i, j int) bool { return kindOrder[names[i]] < kindOrder[names[j]] })
	return names
}

// fileEntries 把清洗后的上下文还原成 FileEntry（供 InferDocSubtype 使用）。
func fileEntries(ctx []fileCtx) []FileEntry {
	out := make([]FileEntry, 0, len(ctx))
	for _, f := range ctx {
		out = append(out, f.entry)
	}
	return out
}

// extOf 返回路径的小写扩展名，供包级辅助函数使用。
func extOf(p string) string {
	return strings.ToLower(path.Ext(cleanPackagePath(p)))
}
