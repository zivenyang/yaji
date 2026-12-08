// Package artifacts 处理上传制品的解包、安全校验、逐文件摘要、规范化 digest 与格式识别。
//
// 安全边界：ZIP 拒绝路径穿越、绝对路径、符号链接、重复路径、超大/过多文件与压缩炸弹；
// 从不执行制品中的代码。格式校验只证明结构符合首版约定，不证明安全或客户端兼容。
package artifacts

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"path"
	"sort"
	"strings"
	"unicode/utf8"

	"yaji/internal/model"
)

// 作品类型。首版固定集合，新增类型必须同时更新校验器与文档。
const (
	KindSkill  = "skill"
	KindSite   = "site"
	KindDoc    = "doc"
	KindPrompt = "prompt"
	KindMCP    = "mcp"
	KindPlugin = "plugin"
	// KindBundle 是混合内容包：不下发预览入口，发布为确定性 tarball 供下载。
	KindBundle = "bundle"
)

var Kinds = []string{KindSkill, KindSite, KindDoc, KindPrompt, KindMCP, KindPlugin, KindBundle}

func ValidKind(k string) bool {
	for _, x := range Kinds {
		if x == k {
			return true
		}
	}
	return false
}

// Limits 是制品安全上限。
type Limits struct {
	MaxPackageBytes int64
	MaxFiles        int
	MaxFileBytes    int64
	MaxTotalBytes   int64
	MaxPathLength   int
	MaxRatio        int64
}

// DefaultLimits 是制品安全上限（S-01 裁决：多分片合并 ≤100 MiB 可建版、
// 单文件 ≤10 MiB）。MaxPackageBytes/MaxTotalBytes 与传输/会话上限一致，
// 避免“上传/complete 成功但建版 400”；MaxFileBytes 对齐单文件上传上限。
var DefaultLimits = Limits{
	MaxPackageBytes: 100 << 20,
	MaxFiles:        500,
	MaxFileBytes:    10 << 20,
	MaxTotalBytes:   100 << 20,
	MaxPathLength:   400,
	MaxRatio:        200,
}

// SourceFile 是解包后的单个文件（用于 BuildZip 与测试）。
type SourceFile struct {
	Path string
	Data []byte
}

// Analysis 是一次成功校验的结果。
type Analysis struct {
	Files         []model.FileMeta
	Digest        string
	PackageSHA256 string
	Package       []byte
	PreviewEntry  *string
	Manifest      map[string]any
	FormatCheck   string
	Raw           []SourceFile
}

// FormatError 表示制品格式不通过。API 将其映射为 400 invalid_artifact。
type FormatError struct {
	Code    string
	Message string
	Path    string
}

func (e *FormatError) Error() string { return e.Message }

func formatErr(code, p, msg string) *FormatError {
	return &FormatError{Code: code, Message: msg, Path: p}
}

// ContentTypeFor 根据扩展名返回安全的内容类型。未知二进制为 application/octet-stream。
func ContentTypeFor(p string) string {
	switch strings.ToLower(path.Ext(p)) {
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".md", ".markdown":
		return "text/markdown; charset=utf-8"
	case ".txt", ".text", ".prompt":
		return "text/plain; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".js", ".mjs", ".cjs":
		return "text/javascript; charset=utf-8"
	case ".json":
		return "application/json; charset=utf-8"
	case ".yaml", ".yml":
		return "text/yaml; charset=utf-8"
	case ".xml":
		return "application/xml; charset=utf-8"
	case ".csv":
		return "text/csv; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".avif":
		return "image/avif"
	case ".ico":
		return "image/x-icon"
	case ".pdf":
		return "application/pdf"
	case ".docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case ".xlsx":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case ".pptx":
		return "application/vnd.openxmlformats-officedocument.presentationml.presentation"
	case ".woff2":
		return "font/woff2"
	case ".woff":
		return "font/woff"
	case ".ttf":
		return "font/ttf"
	case ".wasm":
		return "application/wasm"
	default:
		return "application/octet-stream"
	}
}

// PackageContentType 计算下载原始包应使用的内容类型。ZIP 包固定为 application/zip；
// 单文件优先使用上传方声明的具体类型，缺失或过于笼统时按文件名推断。
// 返回规范化后的类型，避免把未经解析的上传头原样写进响应头。
func PackageContentType(filename, provided string) string {
	fn := strings.TrimSpace(filename)
	if strings.EqualFold(path.Ext(fn), ".zip") {
		return "application/zip"
	}
	if mt, params, err := mime.ParseMediaType(strings.TrimSpace(provided)); err == nil {
		if mt != "" && mt != "application/octet-stream" && strings.Contains(mt, "/") {
			if out := mime.FormatMediaType(mt, params); out != "" {
				return out
			}
			return mt
		}
	}
	if ct := ContentTypeFor(fn); ct != "application/octet-stream" {
		// 推断出的类型只保留裸 media type（如 text/html），便于下载响应精确断言。
		if mt, _, err := mime.ParseMediaType(ct); err == nil {
			return mt
		}
		return ct
	}
	return "application/octet-stream"
}

// IsTextContentType 判断是否可按文本只读展示。
func IsTextContentType(ct string) bool {
	if strings.HasPrefix(ct, "text/") {
		return true
	}
	switch ct {
	case "application/json; charset=utf-8", "application/xml; charset=utf-8", "image/svg+xml":
		return true
	}
	return false
}

// IsTextPath 补充根据扩展名判断文本（用于上限 256KiB 的只读文件接口）。
func IsTextPath(p string) bool { return IsTextContentType(ContentTypeFor(p)) }

// Analyze 校验一个上传制品。packageBytes 是上传的原始字节（单文件或 ZIP）。
// filename 仅对单文件制品有意义；ZIP 内文件名优先。
func Analyze(kind, filename string, packageBytes []byte, previewEntry string, limits Limits) (*Analysis, error) {
	if limits.MaxPackageBytes == 0 {
		limits = DefaultLimits
	}
	if int64(len(packageBytes)) == 0 {
		return nil, formatErr("empty_artifact", "", "制品不能为空")
	}
	if int64(len(packageBytes)) > limits.MaxPackageBytes {
		return nil, formatErr("package_too_large", "", fmt.Sprintf("制品大小超过 %d MiB 上限", limits.MaxPackageBytes>>20))
	}
	var files []SourceFile
	if !isOfficeFile(filename) && isZipBytes(packageBytes) {
		var err error
		files, err = extractZip(packageBytes, limits)
		if err != nil {
			return nil, err
		}
	} else {
		p := strings.TrimSpace(filename)
		if p == "" {
			return nil, formatErr("invalid_filename", "", "单文件制品缺少文件名")
		}
		p = strings.ReplaceAll(p, "\\", "/")
		if strings.Contains(p, "/") {
			p = path.Base(p)
		}
		if err := validateRelPath(p, limits.MaxPathLength); err != nil {
			return nil, err
		}
		if int64(len(packageBytes)) > limits.MaxFileBytes {
			return nil, formatErr("file_too_large", p, "单文件超过大小上限")
		}
		if err := checkUTF8IfText(p, packageBytes); err != nil {
			return nil, err
		}
		if isOfficeFile(p) {
			if err := validateOfficePackage(packageBytes, p, limits); err != nil {
				return nil, err
			}
		}
		files = []SourceFile{{Path: p, Data: packageBytes}}
	}
	if len(files) == 0 {
		return nil, formatErr("empty_artifact", "", "ZIP 中没有可分发文件")
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	metas := make([]model.FileMeta, 0, len(files))
	for _, f := range files {
		sum := sha256.Sum256(f.Data)
		metas = append(metas, model.FileMeta{
			Path:        f.Path,
			Size:        int64(len(f.Data)),
			SHA256:      "sha256:" + hex.EncodeToString(sum[:]),
			ContentType: ContentTypeFor(f.Path),
		})
	}
	digest, err := Digest(metas)
	if err != nil {
		return nil, err
	}
	pkgSum := sha256.Sum256(packageBytes)
	a := &Analysis{
		Files:         metas,
		Digest:        digest,
		PackageSHA256: "sha256:" + hex.EncodeToString(pkgSum[:]),
		Package:       packageBytes,
		FormatCheck:   "passed",
		Raw:           files,
	}
	if kind == KindDoc && len(metas) == 1 && strings.EqualFold(path.Ext(metas[0].Path), ".pdf") &&
		!bytes.HasPrefix(packageBytes, []byte("%PDF-")) {
		return nil, formatErr("invalid_format", metas[0].Path, "PDF 文件头无效")
	}
	if err := ValidateWebResources(kind, metas, files); err != nil {
		return nil, err
	}
	native, err := ValidateContentJSON(kind, files, previewEntry)
	if err != nil {
		return nil, err
	}
	if err := Finalize(kind, a, previewEntry, native); err != nil {
		return nil, err
	}
	return a, nil
}

// Finalize 在 Analyze 之后执行类型相关的格式校验，补全 previewEntry 与 yajiManifest。
// 单独导出便于 Git 导入在内存文件集上复用同一校验。
func Finalize(kind string, a *Analysis, previewEntry string, native map[string]any) error {
	if !ValidKind(kind) {
		return formatErr("unsupported_kind", "", "不支持的作品类型："+kind)
	}
	entry, props, err := validateFormat(kind, a.Files, previewEntry)
	if err != nil {
		return err
	}
	a.PreviewEntry = entry
	filesManifest := make([]map[string]any, 0, len(a.Files))
	for _, f := range a.Files {
		filesManifest = append(filesManifest, map[string]any{"path": f.Path, "size": f.Size, "sha256": f.SHA256})
	}
	manifest := map[string]any{
		"schema":      "yaji.dev/artifact/v1",
		"kind":        kind,
		"entry":       nil,
		"formatCheck": "passed",
		"detector":    "yaji-artifacts/1",
		"files":       filesManifest,
	}
	if entry != nil {
		manifest["entry"] = *entry
	}
	mergeMeta := func(src map[string]any) {
		for k, v := range src {
			if old, ok := manifest[k].(map[string]any); ok {
				if nv, ok := v.(map[string]any); ok {
					merged := map[string]any{}
					for mk, mv := range old {
						merged[mk] = mv
					}
					for mk, mv := range nv {
						merged[mk] = mv
					}
					manifest[k] = merged
					continue
				}
			}
			manifest[k] = v
		}
	}
	mergeMeta(props)
	mergeMeta(native)
	a.Manifest = manifest
	return nil
}

// Digest 实现契约中的规范化摘要：
//
//	sha256("{\"files\":[{\"path\":...,\"sha256\":...,\"size\":...}...按 path 排序]}")
//
// 文件 sha256 使用公开展示的 "sha256:<hex>" 形式。
func Digest(files []model.FileMeta) (string, error) {
	sorted := append([]model.FileMeta(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	type entry struct {
		Path   string `json:"path"`
		SHA256 string `json:"sha256"`
		Size   int64  `json:"size"`
	}
	doc := struct {
		Files []entry `json:"files"`
	}{Files: make([]entry, 0, len(sorted))}
	for _, f := range sorted {
		doc.Files = append(doc.Files, entry{Path: f.Path, SHA256: f.SHA256, Size: f.Size})
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return "", fmt.Errorf("序列化摘要失败: %w", err)
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// BuildZip 生成确定性 ZIP（用于 seed 与 Git 导入快照）。
func BuildZip(files []SourceFile) ([]byte, error) {
	sorted := append([]SourceFile(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range sorted {
		if err := validateRelPath(f.Path, DefaultLimits.MaxPathLength); err != nil {
			return nil, err
		}
		h := &zip.FileHeader{Name: f.Path, Method: zip.Deflate}
		h.SetModTime(fixedZipTime())
		w, err := zw.CreateHeader(h)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(f.Data); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// validateOfficePackage checks the OOXML package skeleton and an internal
// uncompressed-size budget before the converter is allowed to see the file.
// It is a container guard, not a full Office parser or malware scanner.
func validateOfficePackage(data []byte, filename string, limits Limits) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return formatErr("invalid_format", filename, "Office 文件不是有效的 OOXML 容器")
	}
	required := map[string]bool{"[Content_Types].xml": false}
	switch strings.ToLower(path.Ext(filename)) {
	case ".docx":
		required["word/document.xml"] = false
	case ".xlsx":
		required["xl/workbook.xml"] = false
	case ".pptx":
		required["ppt/presentation.xml"] = false
	default:
		return formatErr("invalid_format", filename, "不支持的 Office 容器类型")
	}
	var total uint64
	for _, entry := range zr.File {
		if entry.FileInfo().IsDir() {
			continue
		}
		if err := validateRelPath(entry.Name, limits.MaxPathLength); err != nil {
			return formatErr("invalid_path", filename, "Office 包内路径非法")
		}
		if entry.UncompressedSize64 > uint64(limits.MaxFileBytes) {
			return formatErr("office_entry_too_large", filename, "Office 包内单个部件超过大小上限")
		}
		lowerName := strings.ToLower(entry.Name)
		if strings.Contains(lowerName, "vbaproject.bin") || strings.Contains(lowerName, "activex/") ||
			strings.Contains(lowerName, "embeddings/") || strings.Contains(lowerName, "oleobject") {
			return formatErr("office_active_content", filename, "Office 包包含宏、ActiveX 或嵌入对象")
		}
		if strings.HasSuffix(lowerName, ".rels") {
			body, err := entry.Open()
			if err != nil {
				return formatErr("invalid_format", filename, "读取 Office 关系部件失败")
			}
			raw, rerr := io.ReadAll(io.LimitReader(body, 256<<10))
			_ = body.Close()
			if rerr != nil {
				return formatErr("invalid_format", filename, "读取 Office 关系部件失败")
			}
			if bytes.Contains(raw, []byte(`TargetMode="External"`)) || bytes.Contains(raw, []byte(`TargetMode='External'`)) {
				return formatErr("office_external_link", filename, "Office 包包含外部链接")
			}
		}
		total += entry.UncompressedSize64
		if total > uint64(limits.MaxTotalBytes) {
			return formatErr("office_uncompressed_too_large", filename, "Office 包解压后超过总大小上限")
		}
		if _, ok := required[entry.Name]; ok {
			required[entry.Name] = true
		}
	}
	for part, found := range required {
		if !found {
			return formatErr("invalid_format", filename, "Office 包缺少必要部件: "+part)
		}
	}
	return nil
}

// isOfficeFile reports a raw Office container. A .docx/.xlsx/.pptx is itself a
// ZIP, so it must bypass package extraction and stay one opaque source file.
func isOfficeFile(filename string) bool {
	switch strings.ToLower(path.Ext(filename)) {
	case ".docx", ".xlsx", ".pptx":
		return true
	}
	return false
}

func isZipBytes(b []byte) bool {
	return len(b) >= 4 && b[0] == 'P' && b[1] == 'K' &&
		((b[2] == 0x03 && b[3] == 0x04) || (b[2] == 0x05 && b[3] == 0x06) || (b[2] == 0x07 && b[3] == 0x08))
}

func validateRelPath(p string, maxLen int) error {
	if p == "" || p == "." || p == ".." {
		return formatErr("unsafe_path", p, "制品包含非法路径")
	}
	if !utf8.ValidString(p) {
		return formatErr("unsafe_path", p, "制品文件名不是有效 UTF-8")
	}
	if len(p) > maxLen {
		return formatErr("unsafe_path", p, "文件路径过长")
	}
	if strings.Contains(p, "\\") {
		return formatErr("unsafe_path", p, "文件路径不能包含反斜杠")
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return formatErr("unsafe_path", p, "文件路径包含控制字符")
		}
	}
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, "./") {
		return formatErr("unsafe_path", p, "文件路径不能是绝对路径或 ./ 开头")
	}
	if path.Clean(p) != p {
		return formatErr("unsafe_path", p, "文件路径必须已规范化（不允许 . 或 .. 段、空段）")
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return formatErr("unsafe_path", p, "文件路径包含非法段")
		}
	}
	return nil
}

func checkUTF8IfText(p string, data []byte) error {
	if !IsTextPath(p) {
		return nil
	}
	if !utf8.Valid(data) {
		return formatErr("invalid_text", p, "文本文件不是有效 UTF-8")
	}
	return nil
}
