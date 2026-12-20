package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/artifacts"
	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/gitimport"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/model"
	"yaji/internal/workstate"
)

type gitImportRequest struct {
	Creation     json.RawMessage `json:"creation"`
	URL          string          `json:"url"`
	Ref          string          `json:"ref"`
	Subdir       string          `json:"subdir"`
	Semver       string          `json:"semver"`
	Notes        string          `json:"notes"`
	PreviewEntry string          `json:"previewEntry"`
}

func (s *Server) handleGitImport(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireScope(r, auth.ScopePublish)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var req gitImportRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	req.URL = strings.TrimSpace(req.URL)
	req.Ref = strings.TrimSpace(req.Ref)
	req.Subdir = strings.TrimSpace(req.Subdir)
	req.Notes = strings.TrimSpace(req.Notes)
	req.PreviewEntry = strings.TrimSpace(req.PreviewEntry)
	if req.Semver == "" || !semverRe.MatchString(req.Semver) {
		httpx.WriteError(w, r, s.invalid("semver 格式不正确，例如 v1.2.0"))
		return
	}
	if len([]rune(req.Notes)) > 4000 {
		httpx.WriteError(w, r, s.invalid("版本说明不能超过 4000 个字符"))
		return
	}
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if work.OwnerID != actor.User.ID {
		s.audit(r, "version.git_import", "work", work.ID, "denied", "not_owner", nil)
		httpx.WriteError(w, r, s.forbidden("只有作品所有者可以导入 Git 版本"))
		return
	}
	declaration, declErr := s.parseCreation(r.Context(), req.Creation)
	if declErr != nil {
		httpx.WriteError(w, r, declErr)
		return
	}
	if declaration.Reuse != nil && !s.guardWorkWrite(w, r, actor, work, workstate.ActionCreateVersion) {
		return
	}
	jobID := ids.New("job")
	started := time.Now().UTC()
	_, err = s.Store.Exec(r.Context(), `insert into jobs(id,kind,status,actor_id,target_id,meta,started_at)
		values($1,'git_import','running',$2,$3,$4,$5)`, jobID, actor.User.ID, work.ID,
		mustJSON(map[string]any{"host": gitHost(req.URL), "ref": req.Ref, "subdir": req.Subdir}), started)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "创建导入作业失败"))
		return
	}
	finishJob := func(status, commit, errMsg string) {
		var commitPtr, errPtr *string
		if commit != "" {
			commitPtr = &commit
		}
		if errMsg != "" {
			errPtr = &errMsg
		}
		_, _ = s.Store.Exec(r.Context(), `update jobs set status=$2, commit_sha=$3, error=$4, finished_at=now() where id=$1`,
			jobID, status, commitPtr, errPtr)
	}
	opts := gitimport.Options{
		AllowedHosts: s.Cfg.GitAllowedHosts, AllowFile: s.Cfg.GitAllowFile,
		AllowInsecure: s.Cfg.GitAllowInsecure, CAFile: s.Cfg.GitCAFile,
		Timeout: s.Cfg.GitTimeout, GitBin: "git",
	}
	res, gerr := gitimport.Import(r.Context(), req.URL, req.Ref, req.Subdir, opts)
	if gerr != nil {
		finishJob("failed", "", gerr.Error())
		var ge *gitimport.Error
		code := "git_import_failed"
		if errors.As(gerr, &ge) {
			code = ge.Code
		}
		s.audit(r, "version.git_import", "work", work.ID, "failed", code, map[string]any{"jobId": jobID, "host": gitHost(req.URL)})
		setOperationResult(r, map[string]any{"workId": work.ID, "jobId": jobID, "status": "failed", "code": code})
		httpx.WriteError(w, r, httpx.ErrDetails(http.StatusBadRequest, code, gerr.Error(), map[string]any{"jobId": jobID}))
		return
	}
	// 类型识别先于格式校验：pending 作品从 ZIP 文件清单/清单文件识别类型（与 create_version 一致）。
	resolvedKind, _, _, kindErr := s.resolvePackageKind(r.Context(), work, res.Package, "", "", "", req.Semver)
	if kindErr != nil {
		finishJob("failed", res.Commit, "包内类型冲突或无法识别")
		httpx.WriteError(w, r, kindErr)
		return
	}
	analysis, aerr := artifacts.Analyze(resolvedKind, "", res.Package, req.PreviewEntry, artifacts.DefaultLimits)
	if aerr != nil {
		var fe *artifacts.FormatError
		details := map[string]any{"jobId": jobID}
		msg := "Git 快照格式校验失败"
		if errors.As(aerr, &fe) {
			msg = fe.Message
			details["reason"] = fe.Code
			if fe.Path != "" {
				details["path"] = fe.Path
			}
		}
		finishJob("failed", res.Commit, msg)
		s.audit(r, "version.git_import", "work", work.ID, "failed", "invalid_artifact", map[string]any{"jobId": jobID})
		setOperationResult(r, map[string]any{"workId": work.ID, "jobId": jobID, "status": "failed"})
		httpx.WriteError(w, r, httpx.ErrDetails(http.StatusBadRequest, "invalid_artifact", msg, details))
		return
	}
	now := time.Now().UTC()
	versionID := ids.New("ver")
	commit := res.Commit
	// 与 create_version 共用内容管线：类型/协议/清单/确定性 tarball 全部一致；
	// 不再沿用 legacy license 或直接调 registry.PersistVersionArtifacts。
	version := model.WorkVersion{
		ID: versionID, WorkID: work.ID, Semver: req.Semver, Notes: req.Notes, Status: "ready",
		Digest: analysis.Digest, FormatCheck: analysis.FormatCheck,
		SourceType: "git", PreviewEntry: analysis.PreviewEntry, Files: analysis.Files, CreatedAt: now,
	}
	sourceVisibility := "private"
	if sourceProviderFromURL(req.URL) == "github" {
		sourceVisibility = "public"
	}
	applySourceInput(&version, &sourceInput{
		Provider: sourceProviderFromURL(req.URL), URL: req.URL, Ref: req.Ref, Commit: commit,
		Path: req.Subdir, Visibility: sourceVisibility,
	}, now)
	version.SourceLabel = res.Label
	pipelineOpts := VersionPipelineOptions{PreviewEntry: req.PreviewEntry, SourceJSON: sourceManifestJSON(&version)}
	var prepared *PreparedVersion
	err = s.Store.WithTxContext(r.Context(), func(txCtx context.Context, tx pgx.Tx) error {
		if err := s.applyCreationTx(txCtx, actor, declaration, &version); err != nil {
			return err
		}
		pv, perr := s.prepareVersionContent(r.Context(), tx, work, &version, analysis, pipelineOpts)
		if perr != nil {
			return perr
		}
		prepared = pv
		version.LicenseConfirmationRequired = pv.NeedsConfirmation || pv.LicenseConflict
		version.Requirements = []byte("[]")
		version.Manifest = nil // Git 导入不保留旧 yaji_manifest 快照，分发清单由 pipeline 生成
		if _, ierr := tx.Exec(r.Context(), `insert into work_versions(id,work_id,semver,notes,status,digest,format_check,
				prerelease,license,license_source,copyright,legal_detection,
				source_type,source_label,source_url,source_commit,source_private,
				source_provider,source_ref,source_path,source_author,source_retrieved_at,
				license_confirmation_required,
				preview_entry,files,requirements,relations,yaji_manifest,profile,
				dist_sha256,dist_size,manifest_sha256,dist_format,created_at)
			values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30,$31,$32,$33,$34)`,
			version.ID, version.WorkID, version.Semver, version.Notes, version.Status, version.Digest,
			version.FormatCheck, version.Prerelease, version.License, version.LicenseSource,
			version.Copyright, version.LegalDetection,
			version.SourceType, version.SourceLabel, version.SourceURL, version.SourceCommit, version.SourcePrivate,
			version.SourceProvider, version.SourceRef, version.SourcePath, version.SourceAuthor, version.SourceRetrievedAt,
			version.LicenseConfirmationRequired,
			version.PreviewEntry, version.FilesJSON, nullableJSON(version.Requirements), version.Relations,
			nil, version.Profile,
			version.DistSHA256, version.DistSize, version.ManifestSHA256, version.DistFormat, version.CreatedAt); ierr != nil {
			return ierr
		}
		if perr := persistVersionPreviewPlan(r.Context(), tx, prepared.Kind, &version); perr != nil {
			return perr
		}
		// P1-04：与 create_version 一致，在版本行插入后同事务落库同步凭据扫描结果；
		// 失败必须回滚整个 Git 导入版本。
		if serr := persistVersionScan(r.Context(), tx, &version); serr != nil {
			return serr
		}
		if derr := s.writeVersionArtifacts(r.Context(), tx, prepared); derr != nil {
			return derr
		}
		// 指针按 SemVer 全量重算（Git 导入的版本同样参与 default/latest）。
		if _, _, perr := recomputeVersionPointers(r.Context(), tx, work.ID); perr != nil {
			return perr
		}
		return nil
	})
	if err != nil {
		var ae *httpx.APIError
		if errors.As(err, &ae) {
			finishJob("failed", commit, ae.Message)
			s.audit(r, "version.git_import", "work", work.ID, "failed", ae.Code, map[string]any{"jobId": jobID})
			httpx.WriteError(w, r, ae)
			return
		}
		msg := "创建 Git 导入版本失败"
		if db.IsUniqueViolation(err) {
			msg = "同一作品下该版本号已存在"
			finishJob("failed", commit, msg)
			s.audit(r, "version.git_import", "work", work.ID, "failed", "version_conflict", map[string]any{"jobId": jobID})
			httpx.WriteError(w, r, s.conflict("version_conflict", msg))
			return
		}
		finishJob("failed", commit, msg)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", msg))
		return
	}
	finishJob("succeeded", commit, "")
	vv, _ := s.buildVersionView(r.Context(), actor, work, &version, false)
	job, _ := db.One[model.Job](r.Context(), s.Store, `select * from jobs where id=$1`, jobID)
	s.audit(r, "version.git_import", "version", version.ID, "success", "", map[string]any{
		"workId": work.ID, "commit": commit, "jobId": jobID, "host": gitHost(req.URL),
	})
	setOperationResult(r, map[string]any{"workId": work.ID, "versionId": version.ID, "commit": commit, "jobId": jobID, "status": "ready"})
	resp := map[string]any{
		"version": vv, "commit": commit, "jobId": jobID, "operationId": httpx.OperationID(r.Context()),
		"kind": work.Kind, "kindStatus": work.KindStatus(), "kindSource": work.KindSource,
		"kindConfidence": work.KindConfidence, "docSubtype": work.DocSubtype,
		"license": version.License, "licenseSource": version.LicenseSource, "copyright": version.Copyright,
		"licenseConflict": prepared != nil && prepared.LicenseConflict,
		"legalDetection":  version.LegalDetection, "dist": distView(&version),
	}
	if job != nil {
		resp["job"] = model.JobView{
			ID: job.ID, Kind: job.Kind, Status: job.Status, TargetID: job.TargetID, Commit: job.CommitSHA,
			Error: job.Error, Meta: job.Meta, StartedAt: job.StartedAt, FinishedAt: job.FinishedAt,
		}
	}
	httpx.WriteJSON(w, http.StatusCreated, resp)
}

func gitHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Host)
}
