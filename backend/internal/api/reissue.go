package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/access"
	"yaji/internal/dist"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/legaldoc"
	"yaji/internal/model"
	"yaji/internal/registry"
	"yaji/internal/semver"
	"yaji/internal/storage"
	"yaji/internal/versionpipe"
	"yaji/internal/workstate"
)

// reissueRequest 用旧版本的文件与 tarball 生成一个修正版；只允许修改发布元数据，
// 不接受新制品字节。默认创建 ready 后立即发布并撤回旧版。
type reissueRequest struct {
	Semver        string          `json:"semver"`
	Notes         string          `json:"notes"`
	License       json.RawMessage `json:"license"`
	Copyright     json.RawMessage `json:"copyright"`
	LicenseReason string          `json:"licenseReason"`
	Publish       *bool           `json:"publish"`
}

// handleReissueVersion 生成修正版：复用旧版本 dist/files，按新 source/license/copyright
// 重建 manifest；成功后发布新版本并撤回旧版。任何一步失败都不静默修改旧版本。
func (s *Server) handleReissueVersion(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireScope(r, "yaji:publish")
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.guardWorkWrite(w, r, actor, work, workstate.ActionEditWork) {
		return
	}
	old, err := s.getVersionInWork(r.Context(), work.ID, r.PathValue("versionId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if old.Status != workstate.VersionPublished {
		httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "invalid_state", "只有已发布版本可以生成修正版"))
		return
	}

	var raw map[string]json.RawMessage
	if err := httpx.DecodeJSON(r, &raw); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if err := rejectUnknownFields(raw, "semver", "notes", "license", "copyright", "licenseReason", "publish",
		"sourceProvider", "sourceUrl", "sourceRef", "sourceCommit", "sourcePath",
		"sourceAuthor", "sourceVisibility", "sourceRetrievedAt"); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var req reissueRequest
	if err := json.Unmarshal(mustJSON(raw), &req); err != nil {
		httpx.WriteError(w, r, s.invalid("修正版参数无效"))
		return
	}
	publish := req.Publish == nil || *req.Publish
	if publish {
		if err := checkSnapshotRequirement(r, nil, true); err != nil {
			httpx.WriteError(w, r, err)
			return
		}
	}
	newSemver, serr := nextReissueSemver(old.Semver, req.Semver)
	if serr != nil {
		httpx.WriteError(w, r, s.invalid(serr.Error()))
		return
	}
	var exists bool
	if err := s.Store.QueryRow(r.Context(), `select exists(select 1 from work_versions where work_id=$1 and lower(semver)=lower($2))`,
		work.ID, newSemver).Scan(&exists); err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "检查版本号失败"))
		return
	}
	if exists {
		httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "version_conflict", "目标版本号已存在"))
		return
	}

	licenseJSON := old.License
	licenseSource := old.LicenseSource
	if len(req.License) > 0 && string(req.License) != "null" {
		var lic legaldoc.License
		if err := json.Unmarshal(req.License, &lic); err != nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusBadRequest, "invalid_license", "license 必须是协议对象"))
			return
		}
		lic = legaldoc.NormalizeLicense(lic)
		if err := legaldoc.ValidateLicense(lic); err != nil {
			httpx.WriteError(w, r, httpx.Err(http.StatusBadRequest, "invalid_license", "协议字段不合法："+err.Error()))
			return
		}
		licenseJSON, _ = json.Marshal(lic)
		licenseSource = "user"
	}
	copyrightJSON := old.Copyright
	if len(req.Copyright) > 0 && string(req.Copyright) != "null" {
		var cp legaldoc.Copyright
		if err := json.Unmarshal(req.Copyright, &cp); err != nil {
			httpx.WriteError(w, r, s.invalid("copyright 必须是版权对象"))
			return
		}
		cp = legaldoc.NormalizeCopyright(cp)
		if err := legaldoc.ValidateCopyright(cp); err != nil {
			httpx.WriteError(w, r, s.invalid("版权字段不合法："+err.Error()))
			return
		}
		copyrightJSON, _ = json.Marshal(cp)
	}
	var lic legaldoc.License
	if len(licenseJSON) > 0 {
		if err := json.Unmarshal(licenseJSON, &lic); err != nil {
			httpx.WriteError(w, r, s.invalid("旧版本协议快照不合法"))
			return
		}
	}
	var cp legaldoc.Copyright
	if len(copyrightJSON) > 0 {
		_ = json.Unmarshal(copyrightJSON, &cp)
	}

	now := time.Now().UTC()
	newVersion := &model.WorkVersion{
		ID: ids.New("ver"), WorkID: work.ID, Semver: newSemver,
		Notes: strings.TrimSpace(req.Notes), Status: workstate.VersionReady,
		Digest: old.Digest, FormatCheck: old.FormatCheck, Prerelease: old.Prerelease,
		License: licenseJSON, LicenseSource: licenseSource, Copyright: copyrightJSON,
		LegalDetection: old.LegalDetection, CreatedAt: now,
		SourceType: old.SourceType, SourceLabel: old.SourceLabel, SourceURL: old.SourceURL,
		SourceCommit: old.SourceCommit, SourcePrivate: old.SourcePrivate,
		SourceProvider: old.SourceProvider, SourceRef: old.SourceRef, SourcePath: old.SourcePath,
		SourceAuthor: old.SourceAuthor, SourceRetrievedAt: old.SourceRetrievedAt,
		PreviewEntry: old.PreviewEntry, Files: old.Files, FilesJSON: old.FilesJSON,
		Requirements: old.Requirements, Relations: old.Relations, Profile: old.Profile,
		DistSHA256: old.DistSHA256, DistSize: old.DistSize, DistFormat: old.DistFormat,
		ScanState: old.ScanState, ScanFindings: old.ScanFindings, ScannedAt: old.ScannedAt,
		LicenseConfirmation:         old.LicenseConfirmation,
		LicenseConfirmationRequired: old.LicenseConfirmationRequired,
		SupersedesVersionID:         &old.ID,
	}
	if newVersion.Notes == "" {
		newVersion.Notes = old.Notes
	}
	sourceRaw := raw
	if hasSourceFields(raw) {
		sourceRaw = withSourceDefaults(raw, old)
	}
	if source, perr := parseSourceJSON(sourceRaw); perr != nil {
		httpx.WriteError(w, r, perr)
		return
	} else if source != nil {
		applySourceInput(newVersion, source, now)
	}
	if len(req.License) > 0 && legalDetectionConflict(old.LegalDetection) {
		newVersion.LicenseConfirmationRequired = true
	}
	if strings.TrimSpace(req.LicenseReason) != "" {
		reason := strings.TrimSpace(req.LicenseReason)
		if n := len([]rune(reason)); n < 2 || n > 500 {
			httpx.WriteError(w, r, s.invalid("licenseReason 必须为 2–500 个字符"))
			return
		}
		conflict := false
		if needs, c, _ := legalStatusForVersion(newVersion); needs {
			conflict = c
		}
		confirmation, _ := json.Marshal(map[string]any{
			"status": "confirmed", "reason": reason, "conflict": conflict,
			"decidedBy": actor.User.ID, "decidedAt": now,
		})
		newVersion.LicenseConfirmation = confirmation
		newVersion.LicenseConfirmationRequired = true
	}
	if access.ReadWork(access.Anonymous(), work).Allowed {
		if needs, conflict, details := legalStatusForVersion(newVersion); needs {
			code := "legal_confirmation_required"
			if conflict {
				code = "license_conflict"
			}
			httpx.WriteError(w, r, httpx.ErrDetails(http.StatusConflict, code,
				"公开作品的修正版仍需协议确认；请在 licenseReason 中说明", details))
			return
		}
	}

	var ownerName string
	if err := s.Store.QueryRow(r.Context(), `select username from users where id=$1`, work.OwnerID).Scan(&ownerName); err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取所有者失败"))
		return
	}
	if work.Slug == nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "slug_missing", "作品缺少包 slug"))
		return
	}
	if old.DistSHA256 == nil || old.DistSize == nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "no_dist", "旧版本缺少确定性 tarball，不能 reissue"))
		return
	}
	fileRefs := make([]versionpipe.FileMeta, 0, len(old.Files))
	for _, f := range old.Files {
		fileRefs = append(fileRefs, versionpipe.FileMeta{Path: f.Path, Size: f.Size, SHA256: f.SHA256, ContentType: f.ContentType})
	}
	regen, rerr := versionpipe.RegenerateManifest(versionpipe.ManifestRegenInput{
		PackageName: "@" + ownerName + "/" + *work.Slug,
		Version:     newSemver,
		Kind:        kindValue(work.Kind),
		DistSHA256:  *old.DistSHA256,
		DistSize:    *old.DistSize,
		DistFormat:  old.DistFormat,
		Files:       fileRefs,
		License:     lic,
		Copyright:   cp,
		Source:      sourceManifestJSON(newVersion),
	})
	if rerr != nil {
		httpx.WriteError(w, r, versionPipeError(rerr))
		return
	}
	newVersion.Manifest = regen.ManifestJSON
	sha := regen.ManifestSHA256
	newVersion.ManifestSHA256 = &sha

	err = s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
		if err := lockWorkTx(r.Context(), tx, work.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `insert into work_versions(
				id,work_id,semver,notes,status,digest,format_check,prerelease,
				license,license_source,copyright,legal_detection,
				source_type,source_label,source_url,source_commit,source_private,
				source_provider,source_ref,source_path,source_author,source_retrieved_at,
				license_confirmation_required,license_confirmation,supersedes_version_id,
				preview_entry,files,requirements,relations,yaji_manifest,profile,
				scan_state,scan_findings,scanned_at,
				dist_sha256,dist_size,manifest_sha256,dist_format,created_at)
			values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30,$31,$32,$33,$34,$35,$36,$37,$38,$39)`,
			newVersion.ID, newVersion.WorkID, newVersion.Semver, newVersion.Notes, newVersion.Status,
			newVersion.Digest, newVersion.FormatCheck, newVersion.Prerelease,
			newVersion.License, newVersion.LicenseSource, newVersion.Copyright, newVersion.LegalDetection,
			newVersion.SourceType, newVersion.SourceLabel, newVersion.SourceURL, newVersion.SourceCommit, newVersion.SourcePrivate,
			newVersion.SourceProvider, newVersion.SourceRef, newVersion.SourcePath, newVersion.SourceAuthor, newVersion.SourceRetrievedAt,
			newVersion.LicenseConfirmationRequired, newVersion.LicenseConfirmation, newVersion.SupersedesVersionID,
			newVersion.PreviewEntry, newVersion.FilesJSON, nullableJSON(newVersion.Requirements), newVersion.Relations,
			nullableJSON(newVersion.Manifest), newVersion.Profile,
			newVersion.ScanState, newVersion.ScanFindings, newVersion.ScannedAt,
			newVersion.DistSHA256, newVersion.DistSize, newVersion.ManifestSHA256, newVersion.DistFormat, newVersion.CreatedAt); err != nil {
			return err
		}
		if perr := persistVersionPreviewPlan(r.Context(), tx, workKind(work), newVersion); perr != nil {
			return perr
		}
		// 复用旧版本的 tarball/文件对象，只写新 manifest；引用计数由 Blobs 统一累加。
		blobs := registry.NewBlobs(s.Blob, s.Store)
		if _, err := blobs.PutManifest(r.Context(), tx, regen.ManifestJSON); err != nil {
			return err
		}
		blobKey, ok := storage.BlobKey(*old.DistSHA256)
		if !ok {
			return httpx.Err(http.StatusConflict, "no_dist", "旧版本 dist 摘要不合法")
		}
		data, gerr := s.Blob.Get(r.Context(), blobKey)
		if gerr != nil {
			return gerr
		}
		if _, perr := blobs.Put(r.Context(), tx, data, dist.ContentType); perr != nil {
			return perr
		}
		for _, f := range old.Files {
			data, gerr := s.readVersionFileBlob(r.Context(), f)
			if gerr != nil {
				return gerr
			}
			if _, perr := blobs.Put(r.Context(), tx, data, f.ContentType); perr != nil {
				return perr
			}
		}
		return nil
	})
	if err != nil {
		s.logger.Error("创建修正版失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "创建修正版失败"))
		return
	}

	var defaultID, latestID *string
	if publish {
		if access.ReadWork(access.Anonymous(), work).Allowed {
			if needs, conflict, details := legalStatusForVersion(newVersion); needs {
				code := "legal_confirmation_required"
				if conflict {
					code = "license_conflict"
				}
				httpx.WriteError(w, r, httpx.ErrDetails(http.StatusConflict, code, "修正版需要协议确认", details))
				return
			}
		}
		defaultID, latestID, err = s.publishVersionTx(r.Context(), work, newVersion)
		if err != nil {
			s.logger.Error("发布修正版失败", "error", err)
			httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "publish_failed", "修正版已创建但发布失败，请稍后重试发布"))
			return
		}
		if _, _, werr := s.withdrawVersionTx(r.Context(), work, old); werr != nil {
			s.logger.Error("撤回旧版本失败", "error", werr)
			httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "withdraw_failed", "修正版已发布但旧版本撤回失败，请手动撤回"))
			return
		}
	}
	vv, _ := s.buildVersionView(r.Context(), actor, work, newVersion, false)
	s.audit(r, "version.reissue", "version", newVersion.ID, "success", "",
		map[string]any{"workId": work.ID, "supersedes": old.ID, "semver": newVersion.Semver, "published": publish})
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{
		"version": vv, "supersedesVersionId": old.ID,
		"defaultVersionId": defaultID, "latestVersionId": latestID,
		"operationId": httpx.OperationID(r.Context()),
	})
}

func nextReissueSemver(old, requested string) (string, error) {
	if strings.TrimSpace(requested) != "" {
		return semver.Normalize(requested)
	}
	v, err := semver.Parse(old)
	if err != nil {
		return "", errors.New("旧版本号不合法，请显式提供 semver")
	}
	v.Patch++
	v.Pre = nil
	v.Build = nil
	return v.String(), nil
}
