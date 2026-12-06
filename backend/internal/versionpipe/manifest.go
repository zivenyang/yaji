package versionpipe

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"

	"yaji/internal/dist"
	"yaji/internal/legaldoc"
	"yaji/internal/packageid"
	"yaji/internal/typedetect"
)

// ManifestRegenInput 是“按最终法务重生成版本清单”的全部纯输入。
//
// 关键约束（P1-02 / review）：只重算 manifest，**不重建 tarball、不写存储**。
// DistSHA256/DistSize/DistFormat 来自既有确定性 tarball；Files 来自既有版本文件清单。
// 发布事务由 handler 负责：写 manifest blob → 同一事务/单条 UPDATE 更新
// work_versions.manifest_sha256（0010 触发器只在 ready→published 且 dist 不变时放行）。
type ManifestRegenInput struct {
	PackageName string // @owner/slug（canonical）
	Version     string // 规范 SemVer（可带前导 v）
	Kind        string // skill/site/doc/prompt/mcp/plugin/bundle

	DistSHA256 string // 既有 tarball 摘要，接受 sha256: 前缀或裸 hex
	DistSize   int64
	DistFormat string // 空则默认 dist.Format（tgz-v1）

	Files []FileMeta // path/size/sha256（"sha256:<hex>"）；顺序任意，内部按 path 排序

	License   legaldoc.License   // 最终法务（作者确认/发布时快照）
	Copyright legaldoc.Copyright // 最终版权

	// Source 是公开可分发的来源元数据（已脱敏 JSON）；nil 表示不写入清单。
	Source json.RawMessage
}

// ManifestRegenResult 是可直接交给 handler 落库/落 blob 的清单结果。
type ManifestRegenResult struct {
	Manifest       dist.Manifest // 结构化清单（含 files/dist/license/copyright）
	ManifestJSON   []byte        // 确定性 JSON（可直接写 storage.ManifestKey）
	ManifestSHA256 string        // "sha256:<hex>"，写 work_versions.manifest_sha256
}

// RegenerateManifest 用既有 tarball 摘要 + 既有文件清单 + 最终法务重生成 manifest。
//
// 与 dist.BuildManifest 的字节格式完全一致（同一 EncodeManifest/字段顺序），但不需要
// tarball 字节，也不会重新打包：tarball SHA-256/大小保持不变，因此满足 review
// “ready 改 MIT→Apache/版权后发布，tarball 字节不变，manifest/摘要同事务更新”。
func RegenerateManifest(in ManifestRegenInput) (*ManifestRegenResult, error) {
	owner, slug, err := packageid.ParsePackageName(strings.TrimSpace(in.PackageName))
	if err != nil {
		return nil, pipeErr(CodeInvalid, "manifest packageName 不合法："+err.Error(), map[string]any{"field": "packageName"})
	}
	pkg := "@" + owner + "/" + slug
	version, err := packageid.NormalizeVersion(in.Version)
	if err != nil {
		return nil, pipeErr(CodeInvalidVersion, "manifest version 不合法："+err.Error(), map[string]any{"field": "version"})
	}
	kind := strings.TrimSpace(in.Kind)
	if !typedetect.IsValidKind(kind) {
		return nil, pipeErr(CodeInvalid, "manifest kind 不合法："+kind, map[string]any{"field": "kind"})
	}
	if len(in.Files) == 0 {
		return nil, pipeErr(CodeInvalid, "manifest 至少需要一个文件引用", map[string]any{"field": "files"})
	}
	bareDist, ok := canonicalSHA256(in.DistSHA256)
	if !ok {
		return nil, pipeErr(CodeInvalid, "distSHA256 必须是 sha256:<64hex>", map[string]any{"field": "distSHA256"})
	}
	if in.DistSize < 0 {
		return nil, pipeErr(CodeInvalid, "distSize 不能为负", map[string]any{"field": "distSize"})
	}
	format := strings.TrimSpace(in.DistFormat)
	if format == "" {
		format = dist.Format
	}

	refs := make([]dist.FileRef, 0, len(in.Files))
	seen := make(map[string]struct{}, len(in.Files))
	for _, m := range in.Files {
		cleaned, ok := cleanPackagePath(strings.TrimSpace(m.Path))
		if !ok {
			return nil, pipeErr(CodeInvalid, "文件路径不合法："+m.Path, map[string]any{"field": "files.path", "path": m.Path})
		}
		if _, dup := seen[cleaned]; dup {
			return nil, pipeErr(CodeInvalid, "文件路径重复："+cleaned, map[string]any{"field": "files.path", "path": cleaned})
		}
		seen[cleaned] = struct{}{}
		if m.Size < 0 {
			return nil, pipeErr(CodeInvalid, "文件大小不能为负："+cleaned, map[string]any{"field": "files.size", "path": cleaned})
		}
		sha, ok := canonicalSHA256Prefixed(m.SHA256)
		if !ok {
			return nil, pipeErr(CodeInvalid, "文件 sha256 必须是 sha256:<64hex>："+cleaned, map[string]any{"field": "files.sha256", "path": cleaned})
		}
		refs = append(refs, dist.FileRef{Path: cleaned, Size: m.Size, SHA256: sha})
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].Path < refs[j].Path })

	license := legaldoc.NormalizeLicense(in.License)
	if err := legaldoc.ValidateLicense(license); err != nil {
		return nil, pipeErr(CodeInvalidLicense, "最终协议不合法："+err.Error(), map[string]any{"field": "license"})
	}
	copyright, _ := legaldoc.SanitizeCopyright(in.Copyright)
	copyright = legaldoc.NormalizeCopyright(copyright)
	if err := legaldoc.ValidateCopyright(copyright); err != nil {
		return nil, pipeErr(CodeInvalidLicense, "最终版权不合法："+err.Error(), map[string]any{"field": "copyright"})
	}
	licenseJSON, err := json.Marshal(license)
	if err != nil {
		return nil, pipeErr(CodeInvalidLicense, "序列化协议失败："+err.Error(), nil)
	}
	copyrightJSON, err := json.Marshal(copyright)
	if err != nil {
		return nil, pipeErr(CodeInvalidLicense, "序列化版权失败："+err.Error(), nil)
	}

	manifest := dist.Manifest{
		Schema:  dist.ManifestSchema,
		Package: pkg,
		Version: version,
		Kind:    kind,
		Dist: dist.DistRef{
			SHA256:      "sha256:" + bareDist,
			Size:        in.DistSize,
			ContentType: dist.ContentType,
			Format:      format,
		},
		Files:     refs,
		License:   licenseJSON,
		Copyright: copyrightJSON,
		Source:    in.Source,
		Tool:      dist.ToolVersion,
	}
	body, err := dist.EncodeManifest(manifest)
	if err != nil {
		return nil, pipeErr(CodeDistFailed, "编码版本清单失败："+err.Error(), nil)
	}
	sum := sha256.Sum256(body)
	return &ManifestRegenResult{
		Manifest:       manifest,
		ManifestJSON:   body,
		ManifestSHA256: "sha256:" + hex.EncodeToString(sum[:]),
	}, nil
}

// canonicalSHA256 返回规范化的裸小写 hex（接受 sha256: 前缀）。
func canonicalSHA256(raw string) (string, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, "sha256:")
	if len(s) != 64 {
		return "", false
	}
	if _, err := hex.DecodeString(s); err != nil {
		return "", false
	}
	return s, true
}

// canonicalSHA256Prefixed 返回统一带 "sha256:" 前缀的文件摘要。
func canonicalSHA256Prefixed(raw string) (string, bool) {
	bare, ok := canonicalSHA256(raw)
	if !ok {
		return "", false
	}
	return "sha256:" + bare, true
}
