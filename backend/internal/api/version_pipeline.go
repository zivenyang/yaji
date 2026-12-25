package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path"
	"strings"

	"github.com/jackc/pgx/v5"

	"yaji/internal/artifacts"
	"yaji/internal/dist"
	"yaji/internal/httpx"
	"yaji/internal/legaldoc"
	"yaji/internal/model"
	"yaji/internal/pkgmanifest"
	"yaji/internal/previewplan"
	"yaji/internal/registry"
	"yaji/internal/secretscan"
	"yaji/internal/storage"
	"yaji/internal/typedetect"
	"yaji/internal/versionpipe"
)

// 本文件是 P1 版本内容管线的唯一入口：create_version、Git 导入与后续 MCP 共用。
// 类型识别/协议发现/清单校验/确定性 tarball 的纯逻辑在 internal/versionpipe（task-24），
// 这里只负责：读取包内事实、把作者显式声明映射进管线、回填作品类型、写 blobs 与事务编排。

// VersionPipelineOptions 是作者显式声明与确认开关。
type VersionPipelineOptions struct {
	DeclaredKind       string
	DeclaredSubtype    string
	LicenseJSON        json.RawMessage
	CopyrightJSON      json.RawMessage
	SourceJSON         json.RawMessage
	PreviewEntry       string
	PrereleaseExplicit bool
	// ConfirmKind / ConfirmLegal 允许作者在强冲突/需确认时采用检测结果。
	ConfirmKind  bool
	ConfirmLegal bool
}

// PreparedVersion 是版本内容管线的纯结果（直接来自 versionpipe）。
type PreparedVersion = versionpipe.PreparedVersion

// resolvePackageKind 在 artifacts.Analyze 之前用包内文件名清单识别类型。
//
// kind 尚未解析的作品必须先判断类型，才能让 artifacts.Analyze 按对应格式安全解包校验；
// 已解析作品以作品类型为准，强冲突仍返回 kind_mismatch（与 versionpipe 口径一致）。
func (s *Server) resolvePackageKind(ctx context.Context, work *model.Work, packageBytes []byte,
	filename, declaredKind, declaredSubtype, semver string) (string, pkgmanifest.Result, typedetect.Detection, error) {
	entries, rawManifest, err := listPackageEntries(packageBytes, filename)
	if err != nil {
		return "", pkgmanifest.Result{}, typedetect.Detection{}, err
	}
	ownerName, slug := "", ""
	if work != nil {
		_ = s.Store.QueryRow(ctx, `select username from users where id=$1`, work.OwnerID).Scan(&ownerName)
		if work.Slug != nil {
			slug = *work.Slug
		}
	}
	manifest, merr := pkgmanifest.Parse(rawManifest, pkgmanifest.Options{
		ExpectedOwner: ownerName, ExpectedSlug: slug, ExpectedVersion: semver,
		Files: entryPaths(entries),
	})
	if merr != nil {
		return "", pkgmanifest.Result{}, typedetect.Detection{}, pkgManifestError(merr)
	}
	tdManifest := typedetect.Manifest{
		Present: manifest.Present, Kind: manifest.Manifest.Kind, DocSubtype: manifest.Manifest.DocSubtype,
	}
	userKind := strings.TrimSpace(declaredKind)
	if userKind == "" && work != nil && work.Kind != nil && *work.Kind != "" {
		userKind = *work.Kind
	}
	var detection typedetect.Detection
	if userKind != "" {
		detection = typedetect.DetectWithUser(userKind, entries, tdManifest)
	} else {
		detection = typedetect.Detect(entries, tdManifest)
	}
	kind, kerr := chooseDetectedKind(work, detection, declaredKind)
	if kerr != nil {
		return "", manifest, detection, kerr
	}
	return kind, manifest, detection, nil
}

// chooseDetectedKind 合并“作品已解析类型”和“本次包检测结果”，强冲突返回 kind_mismatch。
func chooseDetectedKind(work *model.Work, detection typedetect.Detection, declaredKind string) (string, error) {
	if detection.Ambiguous || (detection.Kind == "" && detection.KindStatus != typedetect.KindStatusPending) {
		return "", httpx.ErrDetails(http.StatusConflict, "kind_pending", "包内出现冲突的类型标识，需要作者确认", map[string]any{
			"candidates": detection.Candidates, "question": detection.Question, "reason": detection.Reason,
		})
	}
	workKind := ""
	if work != nil && work.Kind != nil {
		workKind = *work.Kind
	}
	switch {
	case workKind != "":
		if detection.Kind != "" && detection.Kind != workKind &&
			(detection.KindSource == typedetect.KindSourceManifest ||
				(detection.KindSource == typedetect.KindSourceAuto && detection.KindConfidence == typedetect.ConfidenceHigh)) {
			return "", httpx.ErrDetails(http.StatusConflict, "kind_mismatch", "版本内容与作品类型不一致", map[string]any{
				"expected": workKind, "detected": detection.Kind, "reason": detection.Reason,
			})
		}
		return workKind, nil
	case declaredKind != "":
		if !artifacts.ValidKind(declaredKind) {
			return "", httpx.Err(http.StatusBadRequest, "invalid", "作品类型必须是 skill、site、doc、prompt、mcp 或 plugin")
		}
		return declaredKind, nil
	case detection.Kind != "":
		return detection.Kind, nil
	default:
		return "", httpx.ErrDetails(http.StatusBadRequest, "invalid", "无法从包内容识别作品类型，请显式指定 kind",
			map[string]any{"reason": detection.Reason})
	}
}

// prepareVersionContent 调用 versionpipe 生成文件的类型/协议/分发结果，并把可写字段回填到 version。
// kind 尚未解析时，同一事务内把识别结果写回 works；dist/blobs 由 writeVersionArtifacts 落库。
func (s *Server) prepareVersionContent(ctx context.Context, tx pgx.Tx, work *model.Work, version *model.WorkVersion,
	analysis *artifacts.Analysis, opts VersionPipelineOptions) (*PreparedVersion, error) {
	files := make([]versionpipe.File, 0, len(analysis.Raw))
	var yajiManifest []byte
	for _, f := range analysis.Raw {
		files = append(files, versionpipe.File{Path: f.Path, Data: f.Data})
		if strings.EqualFold(path.Base(f.Path), "yaji-package.json") {
			yajiManifest = f.Data
		}
	}
	ownerName, slug := "", ""
	if err := tx.QueryRow(ctx, `select username from users where id=$1`, work.OwnerID).Scan(&ownerName); err != nil {
		return nil, err
	}
	if work.Slug != nil {
		slug = *work.Slug
	}
	input := versionpipe.Input{
		Files:        files,
		Work:         versionpipe.WorkContext{OwnerUsername: ownerName, Slug: slug, Kind: work.Kind, DocSubtype: work.DocSubtype, KindSource: work.KindSource, KindConfidence: work.KindConfidence},
		Semver:       version.Semver,
		YajiManifest: yajiManifest,
		PreviewEntry: opts.PreviewEntry,
		Source:       opts.SourceJSON,
		ConfirmKind:  opts.ConfirmKind,
		ConfirmLegal: opts.ConfirmLegal,
	}
	if opts.PrereleaseExplicit {
		prerelease := version.Prerelease
		input.Prerelease = &prerelease
	}
	if len(opts.LicenseJSON) > 0 {
		var lic legaldoc.License
		if err := json.Unmarshal(opts.LicenseJSON, &lic); err != nil {
			return nil, httpx.Err(http.StatusBadRequest, "invalid_license", "license 字段不是合法的协议对象")
		}
		input.License = &lic
	}
	if len(opts.CopyrightJSON) > 0 {
		var cp legaldoc.Copyright
		if err := json.Unmarshal(opts.CopyrightJSON, &cp); err != nil {
			return nil, httpx.Err(http.StatusBadRequest, "invalid", "copyright 字段不是合法的版权对象")
		}
		input.Copyright = &cp
	}
	if len(work.LegalDefaults) > 0 {
		if defaults, derr := legaldoc.ParseDefaults(work.LegalDefaults); derr == nil {
			input.LegalDefaults = &defaults
		}
	}
	prep, err := versionpipe.Prepare(input)
	if err != nil {
		return nil, versionPipeError(err)
	}
	// kind 未解析时回填 works（versionpipe 保证 resolved 或返回 kind_pending）。
	if work.Kind == nil && prep.Kind != "" {
		var subtype *string
		if prep.DocSubtype != "" {
			sub := prep.DocSubtype
			subtype = &sub
		}
		if _, uerr := tx.Exec(ctx, `update works set kind=$2, kind_source=$3, kind_confidence=$4,
			doc_subtype=$5, revision=revision+1, updated_at=now() where id=$1`,
			work.ID, prep.Kind, prep.KindSource, prep.KindConfidence, subtype); uerr != nil {
			return nil, uerr
		}
		kind := prep.Kind
		work.Kind = &kind
		work.KindSource = prep.KindSource
		work.KindConfidence = prep.KindConfidence
		work.DocSubtype = subtype
	}
	// 回填可写字段；dist/blob 由 writeVersionArtifacts 在 version 行插入后落库。
	version.Semver = prep.Semver
	version.Prerelease = prep.Prerelease
	version.Digest = prep.Digest
	filesJSON, _ := json.Marshal(prep.FileMetas)
	version.FilesJSON = filesJSON
	version.License = prep.LicenseJSON
	version.Copyright = prep.CopyrightJSON
	version.LicenseSource = prep.LicenseSource
	version.LegalDetection = prep.LegalDetection
	// P1-04 同步高置信凭据扫描：结果随版本落库；公开暴露时由 handler 阻断 blocked。
	scanFiles := make([]secretscan.File, 0, len(prep.Files))
	for _, f := range prep.Files {
		scanFiles = append(scanFiles, secretscan.File{Path: f.Path, Data: f.Data})
	}
	scan := secretscan.Scan(scanFiles)
	if scan.Findings == nil {
		// 干净文件必须落 "[]" 而不是 "null"：DB 约束要求 scan_findings 是 JSON 数组。
		scan.Findings = []secretscan.Finding{}
	}
	scanJSON, _ := json.Marshal(scan.Findings)
	version.ScanFindings = scanJSON
	switch {
	case scan.Blocked:
		version.ScanState = "blocked"
	case scan.Warned:
		version.ScanState = "warned"
	default:
		version.ScanState = "passed"
	}
	version.Files = make([]model.FileMeta, 0, len(prep.FileMetas))
	for _, fm := range prep.FileMetas {
		version.Files = append(version.Files, model.FileMeta{Path: fm.Path, Size: fm.Size, SHA256: fm.SHA256, ContentType: fm.ContentType})
	}
	if prep.Entry != "" {
		entry := prep.Entry
		version.PreviewEntry = &entry
	} else {
		version.PreviewEntry = nil
	}
	version.DistSHA256 = &prep.DistSHA256
	version.DistSize = &prep.DistSize
	version.ManifestSHA256 = &prep.ManifestSHA256
	version.DistFormat = prep.DistFormat
	return prep, nil
}

// writeVersionArtifacts 把 versionpipe 预生成的确定性 tarball/manifest/文件写入内容寻址 blobs。
// 必须在调用方事务内、version 行插入后调用；不重复生成 tarball（避免双份逻辑）。
func (s *Server) writeVersionArtifacts(ctx context.Context, tx pgx.Tx, prep *versionpipe.PreparedVersion) error {
	if prep == nil {
		return errors.New("versionpipe: 缺少准备好的版本产物")
	}
	blobs := registry.NewBlobs(s.Blob, s.Store)
	if staged, ok := ctx.Value(stagedDraftKey{}).([]string); ok {
		if len(staged) != 3 || len(prep.Files) != 1 || staged[0] != prep.DistSHA256 || staged[1] != prep.ManifestSHA256 || staged[2] != "sha256:"+storage.SHA256Hex(prep.Files[0].Data) {
			return registry.ErrBlobMismatch
		}
		return blobs.ClaimStaged(ctx, tx, staged)
	}
	if _, err := blobs.Put(ctx, tx, prep.Tarball, dist.ContentType); err != nil {
		return err
	}
	if _, err := blobs.PutManifest(ctx, tx, prep.ManifestJSON); err != nil {
		return err
	}
	for _, f := range prep.Files {
		ct := f.ContentType
		if ct == "" {
			ct = artifacts.ContentTypeFor(f.Path)
		}
		if _, err := blobs.Put(ctx, tx, f.Data, ct); err != nil {
			return err
		}
	}
	return nil
}

// versionPipeError 把 versionpipe.Error 映射为 APIError（code/status/details 直接来自纯包）。
func versionPipeError(err error) error {
	var ve *versionpipe.Error
	if errors.As(err, &ve) {
		return httpx.ErrDetails(ve.HTTPStatus(), ve.Code(), ve.Message, ve.Details)
	}
	return err
}

// listPackageEntries 仅读取包内文件名/大小与 yaji-package.json 内容用于类型识别。
// 路径安全/大小上限/格式校验仍由 artifacts.Analyze 与 versionpipe 完成。
func listPackageEntries(packageBytes []byte, filename string) ([]typedetect.FileEntry, []byte, error) {
	if isZipPackage(packageBytes) {
		zr, err := zip.NewReader(bytes.NewReader(packageBytes), int64(len(packageBytes)))
		if err != nil {
			return nil, nil, httpx.Err(http.StatusBadRequest, "invalid_artifact", "ZIP 结构损坏："+err.Error())
		}
		entries := make([]typedetect.FileEntry, 0, len(zr.File))
		var manifest []byte
		for _, zf := range zr.File {
			name := path.Clean(strings.ReplaceAll(zf.Name, "\\", "/"))
			if name == "." || strings.HasPrefix(name, "../") || strings.HasPrefix(name, "/") {
				continue
			}
			if zf.FileInfo().IsDir() {
				continue
			}
			entries = append(entries, typedetect.FileEntry{Path: name, Size: int64(zf.UncompressedSize64)})
			if strings.EqualFold(path.Base(name), "yaji-package.json") && zf.UncompressedSize64 <= 256<<10 {
				rc, oerr := zf.Open()
				if oerr != nil {
					return nil, nil, httpx.Err(http.StatusBadRequest, "invalid_artifact", "读取 yaji-package.json 失败")
				}
				manifest, _ = io.ReadAll(io.LimitReader(rc, 256<<10+1))
				_ = rc.Close()
			}
		}
		return entries, manifest, nil
	}
	name := path.Base(strings.ReplaceAll(strings.TrimSpace(filename), "\\", "/"))
	if name == "" || name == "." {
		return nil, nil, httpx.Err(http.StatusBadRequest, "invalid_artifact", "单文件制品缺少文件名")
	}
	entries := []typedetect.FileEntry{{Path: name, Size: int64(len(packageBytes))}}
	if strings.EqualFold(name, "yaji-package.json") {
		return entries, packageBytes, nil
	}
	return entries, nil, nil
}

func entryPaths(entries []typedetect.FileEntry) []string {
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		out = append(out, entry.Path)
	}
	return out
}

func isZipPackage(data []byte) bool {
	return len(data) >= 4 && data[0] == 'P' && data[1] == 'K'
}

// pkgManifestError 把 yaji-package.json 校验错误映射为 400 invalid，并带稳定 reason。
func pkgManifestError(err error) error {
	var pe *pkgmanifest.Error
	if errors.As(err, &pe) {
		return httpx.ErrDetails(http.StatusBadRequest, "invalid", "yaji-package.json 校验失败："+pe.Message,
			map[string]any{"reason": string(pe.Code), "field": pe.Field})
	}
	return httpx.Err(http.StatusBadRequest, "invalid", "yaji-package.json 校验失败："+err.Error())
}

// regeneratePublishManifest 在发布事务内用版本最终法务重生成 manifest 并写 blob（P1-02）。
//
// 只重建 manifest（tarball 字节与 dist_* 不变）；旧 manifest blob 引用在同事务内释放，
// 新摘要回填 version，供随后“单条 UPDATE status=published + manifest_sha256”一次落库。
func (s *Server) regeneratePublishManifest(ctx context.Context, tx pgx.Tx, work *model.Work, version *model.WorkVersion) error {
	if version.DistSHA256 == nil || version.DistSize == nil || work.Slug == nil {
		// 历史版本没有确定性 dist：跳过重生成，保持兼容（新版本均有 dist）。
		return nil
	}
	ownerName := ""
	if err := tx.QueryRow(ctx, `select username from users where id=$1`, work.OwnerID).Scan(&ownerName); err != nil {
		return err
	}
	var lic legaldoc.License
	if len(version.License) > 0 {
		if err := json.Unmarshal(version.License, &lic); err != nil {
			return httpx.Err(http.StatusBadRequest, "invalid_license", "版本协议快照不合法")
		}
	}
	var cp legaldoc.Copyright
	if len(version.Copyright) > 0 {
		_ = json.Unmarshal(version.Copyright, &cp)
	}
	files := make([]versionpipe.FileMeta, 0, len(version.Files))
	for _, f := range version.Files {
		files = append(files, versionpipe.FileMeta{Path: f.Path, Size: f.Size, SHA256: f.SHA256, ContentType: f.ContentType})
	}
	res, err := versionpipe.RegenerateManifest(versionpipe.ManifestRegenInput{
		PackageName: "@" + ownerName + "/" + *work.Slug,
		Version:     version.Semver,
		Kind:        kindValue(work.Kind),
		DistSHA256:  *version.DistSHA256,
		DistSize:    *version.DistSize,
		DistFormat:  version.DistFormat,
		Files:       files,
		License:     lic,
		Copyright:   cp,
		Source:      sourceManifestJSON(version),
	})
	if err != nil {
		return versionPipeError(err)
	}
	blobs := registry.NewBlobs(s.Blob, s.Store)
	if version.ManifestSHA256 != nil && *version.ManifestSHA256 == res.ManifestSHA256 {
		// 法务未变化：manifest 摘要一致，不重复 +1（否则引用计数翻倍、删除后无法归零）。
		version.Manifest = res.ManifestJSON
		return nil
	}
	if version.ManifestSHA256 != nil {
		if _, rerr := blobs.Release(ctx, tx, *version.ManifestSHA256); rerr != nil {
			return rerr
		}
	}
	if _, perr := blobs.PutManifest(ctx, tx, res.ManifestJSON); perr != nil {
		return perr
	}
	sha := res.ManifestSHA256
	version.ManifestSHA256 = &sha
	version.Manifest = res.ManifestJSON
	return nil
}

// persistVersionScan 在版本行插入后落库同步凭据扫描结果（P1-04）。
// 由 create_version 与 Git 导入在同一事务内调用；失败必须回滚整个版本创建。
func persistVersionScan(ctx context.Context, tx pgx.Tx, version *model.WorkVersion) error {
	state := version.ScanState
	if state == "" {
		state = "passed"
	}
	findings := bytes.TrimSpace(version.ScanFindings)
	if len(findings) == 0 || bytes.Equal(findings, []byte("null")) {
		findings = []byte("[]")
	}
	_, err := tx.Exec(ctx, `update work_versions set scan_state=$2, scan_findings=$3, scanned_at=now() where id=$1`,
		version.ID, state, findings)
	return err
}

// persistVersionPreviewPlan derives a deterministic plan from the immutable
// file manifest and writes it in the same transaction as the version row.
// Failure keeps the version and plan consistent (both roll back).
func persistVersionPreviewPlan(ctx context.Context, tx pgx.Tx, kind string, version *model.WorkVersion) error {
	if version == nil {
		return nil
	}
	plan := previewplan.Analyze(kind, version.Files, version.PreviewEntry)
	data, err := json.Marshal(plan)
	if err != nil {
		return err
	}
	status := "ready"
	switch {
	case plan.Kind == "unsupported":
		status = "unsupported"
	case len(plan.Warnings) > 0:
		status = "partial"
	}
	_, err = tx.Exec(ctx, `insert into version_preview_plans(version_id,schema,status,plan,computed_at,computed_by)
		values($1,$2,$3,$4,now(),'pipeline')
		on conflict (version_id) do update set schema=excluded.schema,status=excluded.status,plan=excluded.plan,
			computed_at=now(),computed_by='pipeline'`,
		version.ID, plan.Schema, status, data)
	if err != nil {
		return err
	}
	for _, file := range plan.Office {
		if _, err := tx.Exec(ctx, `insert into version_preview_derivatives(version_id,source_path,format,status)
			values($1,$2,$3,'pending') on conflict (version_id,source_path) do nothing`, version.ID, file.SourcePath, file.Format); err != nil {
			return err
		}
	}
	return nil
}

func workKind(work *model.Work) string {
	if work == nil || work.Kind == nil {
		return ""
	}
	return *work.Kind
}
