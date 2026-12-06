// Package versionpipe 把「创建版本」所需的纯组合逻辑抽成可测试的纯函数：
// yaji-package.json 校验 → 作品类型识别 → 版权协议发现 → 预发布/入口推导 →
// 文件摘要与确定性分发包（tarball/manifest）生成。
//
// 本包不依赖 handler、数据库、HTTP 或 model：dist 生成结果由调用方（handler）
// 决定如何写入内容寻址存储（例如 registry.PersistVersionArtifacts），本包绝不写存储。
//
// 典型接线（backend-publish task-17）：
//
//	prepared, err := versionpipe.Prepare(versionpipe.Input{
//	    Files:      files, // 解包后的 [{path,data}]
//	    Work:       versionpipe.WorkContext{OwnerUsername: owner.Username, Slug: *work.Slug,
//	                 Kind: work.Kind, DocSubtype: work.DocSubtype, KindSource: work.KindSource,
//	                 KindConfidence: work.KindConfidence},
//	    Semver:     req.Semver,
//	    Prerelease: req.Prerelease,
//	    YajiManifest: yajiManifestBytes,
//	    License:    req.License, Copyright: req.Copyright, LegalDefaults: legalDefaults,
//	    PreviewEntry: req.PreviewEntry,
//	    ConfirmKind: req.ConfirmKind, ConfirmLegal: req.ConfirmLegal,
//	})
//	if err != nil { 按 versionpipe.Error.Code() 映射 HTTP 状态码 }
//	// prepared.FileMetas 的 sha256 带 "sha256:" 前缀，可直接写 work_versions.files
//	// prepared.LicenseJSON/CopyrightJSON/LegalDetection 可直接写对应 jsonb 列
//	// prepared.Tarball/ManifestJSON/DistSHA256/ManifestSHA256 交给存储层写 blobs
//	// prepared.NeedsConfirmation=true 时公开发布前需 409 legal_confirmation_required
package versionpipe

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path"
	"sort"
	"strings"

	"yaji/internal/dist"
	"yaji/internal/legaldoc"
	"yaji/internal/packageid"
	"yaji/internal/pkgmanifest"
	"yaji/internal/semver"
	"yaji/internal/typedetect"
)

// 错误码（映射 docs/api-contract.md §10.1 / 设计 §5.4）。
const (
	// CodeInvalid 请求/包内容不合法（400）。
	CodeInvalid = "invalid"
	// CodeInvalidVersion 版本号不是规范 SemVer（400）。
	CodeInvalidVersion = "invalid_version"
	// CodeInvalidLicense 协议/版权字段不合法（400）。
	CodeInvalidLicense = "invalid_license"
	// CodeKindMismatch 检测到的类型与作品既有类型强冲突（409）。
	CodeKindMismatch = "kind_mismatch"
	// CodeKindPending 类型存在歧义，无法确定 kindStatus=resolved（409）。
	CodeKindPending = "kind_pending"
	// CodeEmptyArtifact 没有可分发文件（400）。
	CodeEmptyArtifact = "empty_artifact"
	// CodeDistFailed 确定性分发包生成失败（500）。
	CodeDistFailed = "dist_failed"
)

// Error 是 versionpipe 的稳定分类错误。调用方用 Code() 映射 §5.4 的 HTTP 状态码。
type Error struct {
	ErrorCode string
	Message   string
	Details   map[string]any
}

// Code 返回稳定错误码（docs/api-contract §10.1）。
func (e *Error) Code() string {
	if e == nil {
		return ""
	}
	return e.ErrorCode
}

// HTTPStatus 返回该错误建议的 HTTP 状态码（handler 可直接使用）。
func (e *Error) HTTPStatus() int {
	switch e.Code() {
	case CodeKindMismatch, CodeKindPending:
		return 409
	case CodeDistFailed:
		return 500
	default:
		return 400
	}
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return "versionpipe: " + e.ErrorCode + ": " + e.Message
	}
	return "versionpipe: " + e.ErrorCode
}

// CodeOf 返回错误链中的 versionpipe 稳定错误码；不是 *Error 时返回空串。
func CodeOf(err error) string {
	var ve *Error
	if errors.As(err, &ve) {
		return ve.Code()
	}
	return ""
}

func pipeErr(code, msg string, details map[string]any) *Error {
	if details == nil {
		details = map[string]any{}
	}
	return &Error{ErrorCode: code, Message: msg, Details: details}
}

// File 是输入/输出的单个文件。ContentType 为空时按扩展名推导；
// 输出 PreparedVersion.Files 会填充推导后的 ContentType。
type File struct {
	Path        string
	Data        []byte
	ContentType string
}

// WorkContext 是作品既有上下文（调用方从 DB 读取后传入，本包不查库）。
type WorkContext struct {
	OwnerUsername string  // 当前 owner username（包名作用域）
	Slug          string  // 作品 slug（未回填时调用方需先完成回填）
	Kind          *string // 既有作品类型；nil/空表示 kindStatus=pending
	DocSubtype    *string // 既有 docSubtype（仅 kind=doc）
	// KindSource/KindConfidence 可选：作品既有类型来源与置信度，缺省分别按 legacy/high 输出。
	KindSource     string
	KindConfidence string
}

// Input 是一次 create_version 所需的全部纯输入。
type Input struct {
	Files []File

	Work   WorkContext
	Semver string // 原始版本号（可带前导 v）
	// Prerelease 显式覆盖；nil 时按 Semver 预发布后缀推导。
	Prerelease *bool

	// YajiManifest 是包内 yaji-package.json 原始字节（可选；空表示简单上传自动生成）。
	YajiManifest []byte

	// License/Copyright 是作者对本次版本的手动选择；给出即 licenseSource=user 并视为已确认。
	License   *legaldoc.License
	Copyright *legaldoc.Copyright
	// LegalDefaults 是作品级默认值，仅在包内无发现时用于预填（需要确认）。
	LegalDefaults *legaldoc.LegalDefaults

	// PreviewEntry 是请求显式指定的预览入口（可选；doc/collection 可省略）。
	PreviewEntry string

	// ConfirmKind 允许在强冲突时采用检测/清单类型（handler 需更新作品类型并审计）。
	ConfirmKind bool
	// ConfirmLegal 表示作者已确认协议/版权检测结果；显式 License/Copyright 本身即确认。
	ConfirmLegal bool

	// Source 是公开可分发的来源元数据（已脱敏的 JSON 对象）；nil 表示不写入 manifest。
	Source json.RawMessage
}

// FileMeta 是写入 work_versions.files 的文件摘要；SHA256 统一带 "sha256:" 前缀。
type FileMeta struct {
	Path        string `json:"path"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	ContentType string `json:"contentType"`
}

// PreparedVersion 是 create_version 可以直接落库/落存储的纯结果。
type PreparedVersion struct {
	PackageName string // @owner/slug
	Semver      string // 规范化 SemVer（不带前导 v，保留 prerelease/build）
	Prerelease  bool

	Kind           string // skill/site/doc/prompt/mcp/plugin/bundle
	DocSubtype     string // 仅 kind=doc
	KindSource     string // auto/manifest/user/legacy
	KindConfidence string // high/medium/low
	KindStatus     string // resolved（本包不返回 pending，歧义直接 kind_pending 错误）

	Entry string // 建议预览入口；doc/collection 与 bundle 可为空

	License           legaldoc.License
	LicenseJSON       json.RawMessage // 可直接写 work_versions.license
	LicenseSource     string          // user/manifest/detected/default/legacy
	Copyright         legaldoc.Copyright
	CopyrightJSON     json.RawMessage // 可直接写 work_versions.copyright
	LegalDetection    json.RawMessage // 可直接写 work_versions.legal_detection
	LicenseConflict   bool
	NeedsConfirmation bool // true → 公开发布前需 409 legal_confirmation_required/license_conflict
	Warnings          []string

	// 文件与确定性分发（不写存储）。
	Files          []File
	FileMetas      []FileMeta
	Digest         string // 文件清单摘要，与原 artifacts.Digest 同算法，带 sha256: 前缀
	Tarball        []byte
	TarballSHA256  string // 裸 hex
	DistSHA256     string // "sha256:<hex>"
	DistSize       int64
	DistFormat     string
	ManifestJSON   []byte
	ManifestSHA256 string // "sha256:<hex>"
}

// Prepare 执行完整纯管线并返回 PreparedVersion；任何失败都返回 *Error。
func Prepare(in Input) (*PreparedVersion, error) {
	// 1) 作品标识与版本规范化。
	if strings.TrimSpace(in.Work.OwnerUsername) == "" || strings.TrimSpace(in.Work.Slug) == "" {
		return nil, pipeErr(CodeInvalid, "作品缺少 owner/slug，无法生成包名", nil)
	}
	pkg, err := packageid.FormatPackageName(in.Work.OwnerUsername, in.Work.Slug)
	if err != nil {
		return nil, pipeErr(CodeInvalid, "作品包名不合法："+err.Error(), nil)
	}
	semverText, err := packageid.NormalizeVersion(in.Semver)
	if err != nil {
		return nil, pipeErr(CodeInvalidVersion, "版本号不合法："+err.Error(), nil)
	}
	parsedSemver, serr := semver.Parse(semverText)
	if serr != nil {
		return nil, pipeErr(CodeInvalidVersion, "版本号不合法："+serr.Error(), nil)
	}
	prerelease := parsedSemver.IsPrerelease()
	if in.Prerelease != nil {
		prerelease = *in.Prerelease
	}

	// 2) 文件规范化（路径/重复/空包）；dist.Build 会再次校验路径安全。
	files, fileMetas, derr := normalizeFiles(in.Files)
	if derr != nil {
		return nil, derr
	}
	filePaths := make([]string, 0, len(files))
	for _, f := range files {
		filePaths = append(filePaths, f.Path)
	}

	// 3) yaji-package.json 校验（可选）。
	pkgResult, err := pkgmanifest.Parse(in.YajiManifest, pkgmanifest.Options{
		ExpectedOwner: in.Work.OwnerUsername, ExpectedSlug: in.Work.Slug,
		ExpectedVersion: semverText, Files: filePaths,
	})
	if err != nil {
		return nil, fromManifestError(err)
	}
	warnings := append([]string(nil), pkgResult.Warnings...)

	// 4) 类型识别 / 既有类型一致性 / 入口推导。
	kindRes, err := resolveKind(in, pkgResult, files)
	if err != nil {
		return nil, err
	}
	warnings = append(warnings, kindRes.Warnings...)
	entry, err := resolveEntry(in, kindRes.Kind, kindRes.DetectedEntry, pkgResult, filePaths)
	if err != nil {
		return nil, err
	}
	if kindRes.Kind == typedetect.KindBundle && entry != "" {
		warnings = append(warnings, "bundle 文件包不提供预览入口，已忽略 entry")
		entry = ""
	}

	// 5) 协议/版权发现与作者选择。
	legal, err := resolveLegal(in, files, pkgResult)
	if err != nil {
		return nil, err
	}
	// 6) 确定性分发包与清单（不写存储）。
	prep := &PreparedVersion{
		PackageName:       pkg,
		Semver:            semverText,
		Prerelease:        prerelease,
		Kind:              kindRes.Kind,
		DocSubtype:        kindRes.DocSubtype,
		KindSource:        kindRes.Source,
		KindConfidence:    kindRes.Confidence,
		KindStatus:        typedetect.KindStatusResolved,
		Entry:             entry,
		License:           legal.License,
		LicenseJSON:       legal.LicenseJSON,
		LicenseSource:     legal.LicenseSource,
		Copyright:         legal.Copyright,
		CopyrightJSON:     legal.CopyrightJSON,
		LegalDetection:    legal.LegalDetection,
		LicenseConflict:   legal.LicenseConflict,
		NeedsConfirmation: legal.NeedsConfirmation,
		Warnings:          dedupeStrings(append(warnings, legal.Warnings...)),
		Files:             files,
		FileMetas:         fileMetas,
		Digest:            digestFileMetas(fileMetas),
	}
	distFiles := make([]dist.File, 0, len(files))
	for _, f := range files {
		distFiles = append(distFiles, dist.File{Path: f.Path, Data: f.Data})
	}
	result, distErr := dist.Build(distFiles)
	if distErr != nil {
		return nil, pipeErr(CodeDistFailed, "生成确定性 tarball 失败："+distErr.Error(), nil)
	}
	manifestBody, manifestHex, mErr := dist.BuildManifest(result, pkg, semverText, prep.Kind, distFiles,
		prep.LicenseJSON, prep.CopyrightJSON, in.Source)
	if mErr != nil {
		return nil, pipeErr(CodeDistFailed, "生成版本清单失败："+mErr.Error(), nil)
	}
	prep.Tarball = result.Tarball
	prep.TarballSHA256 = result.SHA256
	prep.DistSHA256 = "sha256:" + result.SHA256
	prep.DistSize = result.Size
	prep.DistFormat = result.Format
	prep.ManifestJSON = manifestBody
	prep.ManifestSHA256 = "sha256:" + manifestHex
	return prep, nil
}

// kindResult 是类型识别阶段的中间结果。
type kindResult struct {
	Kind          string
	DocSubtype    string
	Source        string
	Confidence    string
	DetectedEntry string
	Warnings      []string
}

// resolveKind 实现 §3.3.7 的类型优先级与既有作品类型一致性：
//   - 作品类型 pending：pkgmanifest（优先级 2）> 原生标识/文件构成；
//   - 作品类型已 resolved：强冲突返回 kind_mismatch；confirmKind 才允许改用检测/清单类型；
//   - 歧义（多个原生标识）返回 kind_pending 并带候选，不静默选一个。
func resolveKind(in Input, pkgResult pkgmanifest.Result, files []File) (kindResult, error) {
	entries := make([]typedetect.FileEntry, 0, len(files))
	for _, f := range files {
		entries = append(entries, typedetect.FileEntry{Path: f.Path, Size: int64(len(f.Data))})
	}
	manifest := typedetect.Manifest{Present: pkgResult.Present}
	if pkgResult.Present {
		manifest.Kind = pkgResult.Manifest.Kind
		manifest.DocSubtype = pkgResult.Manifest.DocSubtype
	}
	auto := typedetect.Detect(entries, manifest)

	existing := ""
	if in.Work.Kind != nil {
		existing = strings.TrimSpace(*in.Work.Kind)
	}
	if existing == "" {
		if auto.Ambiguous {
			return kindResult{}, pipeErr(CodeKindPending,
				"包内存在多个冲突的原生标识，请确认作品类型/入口："+auto.Question,
				map[string]any{
					"detected":   detectedDetails(auto),
					"candidates": auto.Candidates,
					"question":   auto.Question,
				})
		}
		if auto.Kind == "" {
			return kindResult{}, pipeErr(CodeKindPending, "无法自动识别作品类型，请显式指定 kind",
				map[string]any{"detected": detectedDetails(auto)})
		}
		res := kindResult{
			Kind: auto.Kind, DocSubtype: auto.DocSubtype,
			Source: auto.KindSource, Confidence: auto.KindConfidence,
			DetectedEntry: auto.Entry,
		}
		res.Warnings = append(res.Warnings, conflictMessages(auto.Conflicts)...)
		if auto.Kind == typedetect.KindDoc && res.DocSubtype == "" {
			res.DocSubtype = typedetect.InferDocSubtype(entries)
		}
		return res, nil
	}

	// 作品已有类型：强冲突（高/中置信且非 bundle 兜底）必须确认，不静默改写。
	var warnings []string
	strongConflict := auto.Kind != "" && auto.Kind != existing &&
		auto.KindConfidence != typedetect.ConfidenceLow && !auto.Ambiguous
	if strongConflict {
		if !in.ConfirmKind {
			details := map[string]any{
				"existingKind": existing,
				"detected":     detectedDetails(auto),
			}
			return kindResult{}, pipeErr(CodeKindMismatch,
				"版本检测类型 "+auto.Kind+" 与作品既有类型 "+existing+" 强冲突；确认后用 confirmKind 显式改类型", details)
		}
		warnings = append(warnings, "confirmKind 已采用检测类型 "+auto.Kind+"（作品类型需由 handler 更新并审计）")
		source := auto.KindSource
		if pkgResult.Present && pkgResult.Manifest.Kind != "" {
			source = typedetect.KindSourceManifest
		}
		res := kindResult{
			Kind: auto.Kind, DocSubtype: auto.DocSubtype, Source: source,
			Confidence: auto.KindConfidence, DetectedEntry: auto.Entry,
		}
		res.Warnings = append(warnings, conflictMessages(auto.Conflicts)...)
		return res, nil
	}
	if auto.Ambiguous {
		warnings = append(warnings, "包内存在多个原生标识，但作品类型已确定，保留既有类型："+auto.Question)
	} else if auto.Kind != "" && auto.Kind != existing {
		warnings = append(warnings, "弱信号检测到 "+auto.Kind+"，与既有类型 "+existing+" 不同；保留既有类型")
	}
	source := strings.TrimSpace(in.Work.KindSource)
	if source == "" {
		source = typedetect.KindSourceLegacy
	}
	confidence := strings.TrimSpace(in.Work.KindConfidence)
	if confidence == "" {
		confidence = typedetect.ConfidenceHigh
	}
	res := kindResult{
		Kind: existing, Source: source, Confidence: confidence,
		DetectedEntry: auto.Entry, Warnings: warnings,
	}
	if existing == typedetect.KindDoc {
		switch {
		case pkgResult.Present && typedetect.IsValidDocSubtype(pkgResult.Manifest.DocSubtype):
			res.DocSubtype = pkgResult.Manifest.DocSubtype
		case auto.Kind == typedetect.KindDoc && auto.DocSubtype != "":
			res.DocSubtype = auto.DocSubtype
		case in.Work.DocSubtype != nil && typedetect.IsValidDocSubtype(*in.Work.DocSubtype):
			res.DocSubtype = *in.Work.DocSubtype
		default:
			res.DocSubtype = typedetect.InferDocSubtype(entries)
		}
	}
	return res, nil
}

// resolveEntry 选择预览入口：显式 previewEntry > yaji-package.json entry > 检测结果。
func resolveEntry(in Input, kind, detectedEntry string, pkgResult pkgmanifest.Result, filePaths []string) (string, error) {
	explicit := strings.TrimSpace(in.PreviewEntry)
	if explicit != "" {
		cleaned, ok := cleanPackagePath(explicit)
		if !ok || !containsString(filePaths, cleaned) {
			return "", pipeErr(CodeInvalid, "previewEntry 必须是包内已存在的相对路径", map[string]any{"field": "previewEntry"})
		}
		return cleaned, nil
	}
	if pkgResult.Present && strings.TrimSpace(pkgResult.Manifest.Entry) != "" {
		return strings.TrimSpace(pkgResult.Manifest.Entry), nil
	}
	if kind == typedetect.KindSite {
		if detectedEntry == "" {
			return "", pipeErr(CodeInvalid, "site 作品必须包含根 index.html 预览入口", map[string]any{"field": "entry"})
		}
		return detectedEntry, nil
	}
	return detectedEntry, nil
}

// detectedDetails 构造 §5.4 details.detected。
func detectedDetails(d typedetect.Detection) map[string]any {
	out := map[string]any{
		"kind": d.Kind, "docSubtype": d.DocSubtype,
		"kindSource": d.KindSource, "kindConfidence": d.KindConfidence,
		"ambiguous": d.Ambiguous, "reason": d.Reason,
	}
	if len(d.Candidates) > 0 {
		out["candidates"] = d.Candidates
	}
	if len(d.Conflicts) > 0 {
		out["conflicts"] = d.Conflicts
	}
	if d.Question != "" {
		out["question"] = d.Question
	}
	return out
}

// fromManifestError 把 pkgmanifest 错误映射为 versionpipe 稳定错误码。
func fromManifestError(err error) *Error {
	var me *pkgmanifest.Error
	if !errors.As(err, &me) {
		return pipeErr(CodeInvalid, "yaji-package.json 校验失败："+err.Error(), nil)
	}
	details := map[string]any{"field": me.Field, "reason": string(me.Code)}
	code := CodeInvalid
	switch me.Code {
	case pkgmanifest.CodeInvalidVersion, pkgmanifest.CodeVersionMismatch:
		code = CodeInvalidVersion
	case pkgmanifest.CodeInvalidLicense, pkgmanifest.CodeInvalidCopyright:
		code = CodeInvalidLicense
	}
	return pipeErr(code, "yaji-package.json 校验失败："+me.Message, details)
}

// normalizeFiles 去重、排序并校验基础路径；返回带 ContentType 的规范文件与摘要。
// 更严格的 tar 路径规则由 dist.Build 再次校验（错误会映射为 dist_failed/invalid）。
func normalizeFiles(in []File) ([]File, []FileMeta, *Error) {
	if len(in) == 0 {
		return nil, nil, pipeErr(CodeEmptyArtifact, "没有可分发文件，不能创建版本", nil)
	}
	seen := make(map[string]struct{}, len(in))
	files := make([]File, 0, len(in))
	metas := make([]FileMeta, 0, len(in))
	for _, f := range in {
		cleaned, ok := cleanPackagePath(f.Path)
		if !ok {
			return nil, nil, pipeErr(CodeInvalid, "文件路径不合法："+f.Path, map[string]any{"path": f.Path})
		}
		if _, dup := seen[cleaned]; dup {
			return nil, nil, pipeErr(CodeInvalid, "文件路径重复："+cleaned, map[string]any{"path": cleaned})
		}
		seen[cleaned] = struct{}{}
		contentType := strings.TrimSpace(f.ContentType)
		if contentType == "" {
			contentType = ContentTypeFor(cleaned)
		}
		sum := sha256.Sum256(f.Data)
		files = append(files, File{Path: cleaned, Data: f.Data, ContentType: contentType})
		metas = append(metas, FileMeta{
			Path: cleaned, Size: int64(len(f.Data)),
			SHA256: "sha256:" + hex.EncodeToString(sum[:]), ContentType: contentType,
		})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	sort.Slice(metas, func(i, j int) bool { return metas[i].Path < metas[j].Path })
	return files, metas, nil
}

// digestFileMetas 与 internal/artifacts.Digest 保持同一算法：
// sha256("{\"files\":[{\"path\",\"sha256\",\"size\"}...按 path 排序]}")，带 sha256: 前缀。
func digestFileMetas(metas []FileMeta) string {
	sorted := append([]FileMeta(nil), metas...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	type entry struct {
		Path   string `json:"path"`
		SHA256 string `json:"sha256"`
		Size   int64  `json:"size"`
	}
	doc := struct {
		Files []entry `json:"files"`
	}{Files: make([]entry, 0, len(sorted))}
	for _, m := range sorted {
		doc.Files = append(doc.Files, entry{Path: m.Path, SHA256: m.SHA256, Size: m.Size})
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// cleanPackagePath 校验包内相对路径（与 dist.cleanPath 规则一致）。
func cleanPackagePath(p string) (string, bool) {
	if p == "" || strings.ContainsRune(p, '\\') || strings.HasPrefix(p, "/") {
		return "", false
	}
	segments := strings.Split(p, "/")
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			return "", false
		}
	}
	if len(p) > 512 {
		return "", false
	}
	if path.Clean(p) != p {
		return "", false
	}
	return p, true
}

func containsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

func conflictMessages(conflicts []typedetect.Conflict) []string {
	out := make([]string, 0, len(conflicts))
	for _, c := range conflicts {
		if c.Message != "" {
			out = append(out, c.Message)
		}
	}
	return out
}

func dedupeStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	out := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

// ContentTypeFor 按扩展名返回内容类型；与 internal/artifacts.ContentTypeFor 保持一致。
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
