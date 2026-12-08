// Package previewplan builds the immutable, publish-time description consumed by
// the isolated preview runtime. It only reasons about the version file manifest;
// it never executes package code or reads untrusted file contents.
package previewplan

import (
	"path"
	"sort"
	"strings"

	"yaji/internal/model"
)

const Schema = 1

type Plan struct {
	Schema       int          `json:"schema"`
	Kind         string       `json:"kind"`           // web / document / unsupported
	Mode         string       `json:"mode,omitempty"` // static / spa / document
	Entry        string       `json:"entry,omitempty"`
	SiteRoot     string       `json:"siteRoot,omitempty"`
	Viewer       string       `json:"viewer,omitempty"` // web / markdown / pdf / image / office
	Capabilities []string     `json:"capabilities,omitempty"`
	Documents    []Document   `json:"documents,omitempty"`
	Office       []OfficeFile `json:"office,omitempty"`
	Files        FileSummary  `json:"files"`
	Warnings     []Warning    `json:"warnings"`
	Exposed      []string     `json:"exposed,omitempty"`
}

// AllowsDerivativeSource authorizes a converted Office PDF by the source path
// recorded in the plan's Office section. The source itself is intentionally not
// added to Exposed, so raw Office bytes remain unavailable.
func (p *Plan) AllowsDerivativeSource(path string) bool {
	if p == nil {
		return false
	}
	for _, office := range p.Office {
		if office.SourcePath == path {
			return true
		}
	}
	return p.Exposes(path)
}

// Exposes reports whether a source path survived plan filtering.
func (p *Plan) Exposes(path string) bool {
	if p == nil {
		return false
	}
	for _, exposed := range p.Exposed {
		if exposed == path {
			return true
		}
	}
	return false
}

type Document struct {
	Path   string `json:"path"`
	Title  string `json:"title"`
	Format string `json:"format"`
}

type OfficeFile struct {
	SourcePath     string `json:"sourcePath"`
	Format         string `json:"format"`
	ExpectedViewer string `json:"expectedViewer"`
}

type FileSummary struct {
	Total   int            `json:"total"`
	Exposed int            `json:"exposed"`
	Hidden  int            `json:"hidden"`
	ByType  map[string]int `json:"byType"`
}

type Warning struct {
	Reason  string `json:"code"`
	Path    string `json:"path,omitempty"`
	Message string `json:"message"`
}

var webAssetExts = map[string]bool{
	".html": true, ".htm": true, ".js": true, ".mjs": true, ".cjs": true,
	".css": true, ".json": true, ".svg": true, ".png": true, ".jpg": true,
	".jpeg": true, ".gif": true, ".webp": true, ".avif": true, ".ico": true,
	".woff": true, ".woff2": true, ".ttf": true, ".otf": true, ".wasm": true,
	".txt": true, ".xml": true,
}

var documentExts = map[string]string{
	".md": "markdown", ".markdown": "markdown", ".txt": "text", ".pdf": "pdf",
}

var officeExts = map[string]string{
	".docx": "docx", ".xlsx": "xlsx", ".pptx": "pptx",
}

// Analyze builds a deterministic plan from the immutable version manifest.
// explicitEntry wins when present; a missing explicit entry is reported instead
// of silently selecting a different file.
func Analyze(workKind string, files []model.FileMeta, explicitEntry *string) Plan {
	sorted := append([]model.FileMeta(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	byPath := make(map[string]model.FileMeta, len(sorted))
	for _, file := range sorted {
		byPath[file.Path] = file
	}
	plan := Plan{
		Schema:   Schema,
		Warnings: []Warning{},
		Files: FileSummary{
			Total:  len(sorted),
			ByType: map[string]int{},
		},
	}
	for _, file := range sorted {
		ext := strings.ToLower(path.Ext(file.Path))
		if ext == "" {
			ext = "other"
		} else {
			ext = strings.TrimPrefix(ext, ".")
		}
		plan.Files.ByType[ext]++
	}

	if workKind == "bundle" {
		plan.Kind = "unsupported"
		plan.Files.Hidden = len(sorted)
		plan.Warnings = append(plan.Warnings, Warning{Reason: "unsupported_kind", Message: "bundle 只提供下载，不提供预览"})
		return plan
	}
	entry := ""
	if explicitEntry != nil {
		entry = strings.TrimSpace(*explicitEntry)
	}
	if entry != "" && !isManifestFile(entry, byPath) {
		plan.Warnings = append(plan.Warnings, Warning{Reason: "entry_missing", Path: entry, Message: "声明的预览入口不在版本文件中"})
		plan.Kind = "unsupported"
		plan.Files.Hidden = len(sorted)
		return plan
	}
	if entry == "" {
		entry = chooseEntry(sorted)
	}
	if entry == "" {
		plan.Kind = "unsupported"
		plan.Files.Hidden = len(sorted)
		plan.Warnings = append(plan.Warnings, Warning{Reason: "no_preview_entry", Message: "版本中没有可识别的预览入口"})
		return plan
	}
	plan.Entry = entry
	if strings.EqualFold(path.Ext(entry), ".html") || strings.EqualFold(path.Ext(entry), ".htm") {
		plan.Kind = "web"
		plan.Mode = "static"
		plan.SiteRoot = cleanDir(path.Dir(entry))
		plan.Viewer = "web"
		plan.Capabilities = []string{"web", "code"}
		plan.Exposed = exposedWebFiles(sorted, plan.SiteRoot)
	} else if viewer := documentViewer(entry); viewer != "" {
		plan.Kind = "document"
		plan.Mode = "document"
		plan.Viewer = viewer
		plan.Capabilities = []string{viewer, "code"}
		plan.Documents = collectDocuments(sorted)
		plan.Exposed = exposedDocumentFiles(sorted)
	} else if _, ok := officeExts[strings.ToLower(path.Ext(entry))]; ok {
		plan.Kind = "document"
		plan.Mode = "document"
		plan.Viewer = "office"
		plan.Capabilities = []string{"office"}
	} else {
		plan.Kind = "unsupported"
		plan.Warnings = append(plan.Warnings, Warning{Reason: "unsupported_entry", Path: entry, Message: "入口类型没有只读预览能力"})
	}

	if plan.Kind != "web" {
		plan.Office = collectOffice(sorted)
		if len(plan.Office) > 0 && plan.Viewer == "" {
			plan.Kind = "document"
			plan.Mode = "document"
			plan.Viewer = "office"
			plan.Capabilities = []string{"office"}
			plan.Exposed = nil
		}
	}
	if plan.Kind == "unsupported" {
		plan.Files.Hidden = len(sorted)
	}
	if plan.Exposed != nil {
		plan.Files.Exposed = len(plan.Exposed)
		plan.Files.Hidden = len(sorted) - plan.Files.Exposed
	}
	if len(plan.Warnings) == 0 {
		plan.Warnings = nil
	}
	return plan
}

func chooseEntry(files []model.FileMeta) string {
	preferred := []string{"index.html", "dist/index.html", "build/index.html", "README.md", "SKILL.md", "prompt.md"}
	for _, candidate := range preferred {
		for _, file := range files {
			if file.Path == candidate {
				return candidate
			}
		}
	}
	// First HTML, then first document, then an office file. Sorted input keeps this stable.
	for _, file := range files {
		if strings.EqualFold(path.Ext(file.Path), ".html") || strings.EqualFold(path.Ext(file.Path), ".htm") {
			return file.Path
		}
	}
	for _, file := range files {
		if documentViewer(file.Path) != "" {
			return file.Path
		}
	}
	for _, file := range files {
		if _, ok := officeExts[strings.ToLower(path.Ext(file.Path))]; ok {
			return file.Path
		}
	}
	return ""
}

func documentViewer(p string) string {
	format, ok := documentExts[strings.ToLower(path.Ext(p))]
	if !ok {
		return ""
	}
	switch format {
	case "markdown":
		return "markdown"
	case "pdf":
		return "pdf"
	default:
		return "text"
	}
}

func collectDocuments(files []model.FileMeta) []Document {
	docs := make([]Document, 0)
	for _, file := range files {
		format, ok := documentExts[strings.ToLower(path.Ext(file.Path))]
		if !ok {
			continue
		}
		docs = append(docs, Document{Path: file.Path, Title: documentTitle(file.Path), Format: format})
	}
	return docs
}

func collectOffice(files []model.FileMeta) []OfficeFile {
	office := make([]OfficeFile, 0)
	for _, file := range files {
		format, ok := officeExts[strings.ToLower(path.Ext(file.Path))]
		if !ok {
			continue
		}
		office = append(office, OfficeFile{SourcePath: file.Path, Format: format, ExpectedViewer: "pdf"})
	}
	return office
}

func exposedWebFiles(files []model.FileMeta, siteRoot string) []string {
	exposed := make([]string, 0)
	for _, file := range files {
		if !underRoot(file.Path, siteRoot) || !webAssetExts[strings.ToLower(path.Ext(file.Path))] || unsafeWebPath(file.Path) {
			continue
		}
		exposed = append(exposed, file.Path)
	}
	return exposed
}

func exposedDocumentFiles(files []model.FileMeta) []string {
	exposed := make([]string, 0)
	for _, file := range files {
		ext := strings.ToLower(path.Ext(file.Path))
		if documentExts[ext] != "" || webAssetExts[ext] {
			if !unsafeWebPath(file.Path) {
				exposed = append(exposed, file.Path)
			}
		}
	}
	return exposed
}

func underRoot(p, root string) bool {
	if root == "" {
		return true
	}
	return p == root || strings.HasPrefix(p, root+"/")
}

func unsafeWebPath(p string) bool {
	base := path.Base(p)
	if strings.HasPrefix(base, ".") || strings.Contains(p, "/.") {
		return true
	}
	lower := strings.ToLower(p)
	if strings.HasSuffix(lower, ".map") || strings.HasSuffix(lower, ".zip") || strings.HasSuffix(lower, ".tar") || strings.HasSuffix(lower, ".gz") {
		return true
	}
	_, office := officeExts[strings.ToLower(path.Ext(p))]
	return office
}

func documentTitle(p string) string {
	base := path.Base(p)
	if base == "README.md" || base == "SKILL.md" || base == "prompt.md" {
		return base
	}
	return strings.TrimSuffix(base, path.Ext(base))
}

func cleanDir(dir string) string {
	if dir == "." || dir == "/" {
		return ""
	}
	return strings.TrimPrefix(dir, "/")
}

func isManifestFile(p string, files map[string]model.FileMeta) bool {
	_, ok := files[p]
	return ok
}
