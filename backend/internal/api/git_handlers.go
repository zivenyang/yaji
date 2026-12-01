package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/artifacts"
	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/dist"
	"yaji/internal/gitimport"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/model"
	"yaji/internal/registry"
	"yaji/internal/semver"
)

type gitImportRequest struct {
	URL          string `json:"url"`
	Ref          string `json:"ref"`
	Subdir       string `json:"subdir"`
	Semver       string `json:"semver"`
	Notes        string `json:"notes"`
	PreviewEntry string `json:"previewEntry"`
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
	analysis, aerr := artifacts.Analyze(kindValue(work.Kind), "", res.Package, req.PreviewEntry, artifacts.DefaultLimits)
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
	filesJSON, _ := json.Marshal(analysis.Files)
	manifestJSON, _ := json.Marshal(analysis.Manifest)
	sourceURL := req.URL
	commit := res.Commit
	// 预发布标记按 SemVer 后缀推导（契约 §10.4；作者可在发布前通过 PATCH 版本修改）。
	prerelease := false
	if parsed, perr := semver.Parse(req.Semver); perr == nil {
		prerelease = parsed.IsPrerelease()
	}
	// TODO(p1): 待 task-17 版本管线 helper 接入类型/法务发现（backend-publish 计划签名，同包可直接调用）：
	//   func (s *Server) ResolveWorkKindAndLegal(ctx context.Context, tx pgx.Tx, work *model.Work,
	//       version *model.WorkVersion, analysis *artifacts.Analysis, userKind string,
	//       explicitLicense, explicitCopyright json.RawMessage) (typedetect.Detection, legaldoc.Detection, error)
	//   func (s *Server) PersistVersionDist(ctx context.Context, tx pgx.Tx, work *model.Work,
	//       version *model.WorkVersion, analysis *artifacts.Analysis) (*registry.VersionArtifacts, error)
	// 替换点：① insert 版本前调用 ResolveWorkKindAndLegal 填 kind/docSubtype/license/copyright/legal_detection；
	//        ② 下面 `distByService.PersistVersionArtifacts(...)` 一行替换为 `s.PersistVersionDist(...)`。
	// 在其落地前，Git 导入沿用作品已解析 kind 与 DB 默认 license={"kind":"unspecified"}、
	// license_source=legacy；不伪造检测结果、不硬编码 MIT。
	// 确定性分发：该版本不写旧 raw package/versions/<id>/... 对象，只写 content-addressed
	// blobs；tarball/manifest 生成失败则整个事务回滚，不创建版本（契约 §10.7）。
	version := model.WorkVersion{
		ID: versionID, WorkID: work.ID, Semver: req.Semver, Notes: req.Notes, Status: "ready",
		Prerelease: prerelease,
		Digest:     analysis.Digest, FormatCheck: analysis.FormatCheck,
		SourceType: "git", SourceLabel: res.Label, SourceURL: &sourceURL, SourceCommit: &commit, SourcePrivate: true,
		PreviewEntry: analysis.PreviewEntry,
		Files:        analysis.Files, FilesJSON: filesJSON,
		Requirements: []byte("[]"), Dependencies: []byte("[]"), Manifest: manifestJSON,
		CreatedAt: now,
	}
	distFiles := make([]dist.File, 0, len(analysis.Raw))
	for _, f := range analysis.Raw {
		distFiles = append(distFiles, dist.File{Path: f.Path, Data: f.Data})
	}
	// TODO(p1/task-17)：insert 之后改为调用 `s.PersistVersionDist(ctx, tx, work, &version, analysis)`；
	// 当前直接复用 task-8 的 registry.PersistVersionArtifacts（同一事务、同一幂等语义）。
	distByService := registry.New(s.Cfg, s.Store, s.Blob)
	err = s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `insert into work_versions(id,work_id,semver,notes,status,digest,format_check,
			prerelease,source_type,source_label,source_url,source_commit,source_private,preview_entry,files,requirements,dependencies,yaji_manifest,created_at)
			values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`,
			version.ID, version.WorkID, version.Semver, version.Notes, version.Status, version.Digest,
			version.FormatCheck, version.Prerelease, version.SourceType, version.SourceLabel,
			version.SourceURL, version.SourceCommit, version.SourcePrivate, version.PreviewEntry,
			filesJSON, []byte("[]"), []byte("[]"), manifestJSON, version.CreatedAt); err != nil {
			return err
		}
		if _, err := distByService.PersistVersionArtifacts(r.Context(), tx, work, &version, distFiles); err != nil {
			return fmt.Errorf("生成确定性分发包失败: %w", err)
		}
		return nil
	})
	if err != nil {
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
	resp := map[string]any{"version": vv, "commit": commit, "jobId": jobID, "operationId": httpx.OperationID(r.Context())}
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
