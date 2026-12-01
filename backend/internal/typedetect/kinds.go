package typedetect

// 作品类型，与 docs/publish-model-redesign.md §4.9 的 works.kind 枚举一致。
// backend 集成时由调用方映射到 model/数据库字段，本包不 import model。
const (
	KindSkill  = "skill"
	KindSite   = "site"
	KindDoc    = "doc"
	KindPrompt = "prompt"
	KindMCP    = "mcp"
	KindPlugin = "plugin"
	KindBundle = "bundle"
)

// doc 子形态。
const (
	DocSubtypeSingle     = "single"
	DocSubtypeCollection = "collection"
)

// kindStatus：首个版本分析前为 pending，分析后 resolved。
const (
	KindStatusPending  = "pending"
	KindStatusResolved = "resolved"
)

// kindSource：类型来源（§4.9）。
const (
	KindSourceAuto     = "auto"     // 由原生标识/文件构成自动识别
	KindSourceManifest = "manifest" // yaji-package.json 声明
	KindSourceUser     = "user"     // 用户/Agent 显式指定
	KindSourceLegacy   = "legacy"   // 历史数据回填
)

// kindConfidence：类型识别置信度（§3.3.7），UI 据此决定是否展示“请确认”。
const (
	ConfidenceHigh   = "high"
	ConfidenceMedium = "medium"
	ConfidenceLow    = "low"
)

// preview.kind 映射值（§4.9）：web / document / collection / file。
const (
	PreviewWeb        = "web"
	PreviewDocument   = "document"
	PreviewCollection = "collection"
	PreviewFile       = "file"
)

// 检测冲突/异常的稳定编码，供 handler 决定错误码与提示文案。
const (
	// ConflictInvalidManifestKind 清单里的 kind 不在枚举内。
	ConflictInvalidManifestKind = "invalid_manifest_kind"
	// ConflictInvalidUserKind 用户显式指定的 kind 不在枚举内。
	ConflictInvalidUserKind = "invalid_user_kind"
	// ConflictDocSubtypeNotAllowed kind 不是 doc 却带 docSubtype。
	ConflictDocSubtypeNotAllowed = "doc_subtype_not_allowed"
	// ConflictNativeMarkerConflict 清单声明类型与包内原生标识不一致。
	ConflictNativeMarkerConflict = "native_marker_conflict"
	// ConflictMultipleNativeMarkers 包内有多个/多种原生标识。
	ConflictMultipleNativeMarkers = "multiple_native_markers"
	// ConflictUserKindMismatch 用户指定类型与自动识别/清单不一致。
	ConflictUserKindMismatch = "user_kind_mismatch"
	// ConflictManifestKindMismatch 用户指定类型与 yaji-package.json 声明不一致。
	ConflictManifestKindMismatch = "manifest_kind_mismatch"
)

// kinds 是合法作品类型集合（bundle 为兜底，不进入创建页选项）。
var kinds = map[string]struct{}{
	KindSkill:  {},
	KindSite:   {},
	KindDoc:    {},
	KindPrompt: {},
	KindMCP:    {},
	KindPlugin: {},
	KindBundle: {},
}

// kindOrder 用于稳定排序候选与冲突列表。
var kindOrder = map[string]int{
	KindSkill:  1,
	KindSite:   2,
	KindMCP:    3,
	KindPlugin: 4,
	KindPrompt: 5,
	KindDoc:    6,
	KindBundle: 7,
}

// IsValidKind 判断作品类型是否合法。
func IsValidKind(kind string) bool {
	_, ok := kinds[kind]
	return ok
}

// ValidKinds 返回合法作品类型（按固定顺序，不含重复）。
func ValidKinds() []string {
	return []string{KindSkill, KindSite, KindDoc, KindPrompt, KindMCP, KindPlugin, KindBundle}
}

// IsValidDocSubtype 判断文档子形态是否合法。
func IsValidDocSubtype(subtype string) bool {
	return subtype == DocSubtypeSingle || subtype == DocSubtypeCollection
}

// InferDocSubtype 根据文件构成推断 doc 子形态：
// 多个可读文档 → collection；恰好一个 → single；没有可读文档时按可预览文件数兜底
// （1 个 → single，其余 → collection），保证 doc 可以没有主文档。
func InferDocSubtype(files []FileEntry) string {
	var docs, previewable int
	for _, f := range files {
		ext := extOf(f.Path)
		if isReadableDocumentExt(ext) {
			docs++
		}
		if isReadableDocumentExt(ext) || isPreviewableAttachmentExt(ext) {
			previewable++
		}
	}
	switch {
	case docs > 1:
		return DocSubtypeCollection
	case docs == 1:
		return DocSubtypeSingle
	case previewable == 1:
		return DocSubtypeSingle
	default:
		return DocSubtypeCollection
	}
}

// PreviewKind 把作品类型映射为 VersionView.preview.kind（§4.9）。
// doc/collection → collection，bundle → file；skill/prompt/mcp/plugin 以文档视图展示元信息。
func PreviewKind(kind, docSubtype string) string {
	switch kind {
	case KindSite:
		return PreviewWeb
	case KindDoc:
		if docSubtype == DocSubtypeCollection {
			return PreviewCollection
		}
		return PreviewDocument
	case KindBundle:
		return PreviewFile
	case KindSkill, KindPrompt, KindMCP, KindPlugin:
		return PreviewDocument
	default:
		return ""
	}
}
