package registry

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"yaji/internal/artifacts"
	"yaji/internal/db"
	"yaji/internal/dist"
	"yaji/internal/legaldoc"
	"yaji/internal/model"
	"yaji/internal/storage"
)

// ErrLegacyFileMismatch 表示旧对象字节与 version.Files 记录的大小/SHA-256 不一致。
// 迁移必须先校验再打包/删除旧对象，避免把错误字节当成分发包（R-04）。
var ErrLegacyFileMismatch = errors.New("registry: 旧对象字节与文件元数据不一致")

// ErrLegacyCleanupFailed 表示分发包已写入/校验通过，但旧对象删除失败（重试可续；
// 命令必须非零退出并保留失败清单，不能伪报完成）。
var ErrLegacyCleanupFailed = errors.New("registry: 旧对象清理失败")

// verifyLegacyFile 校验旧对象字节的大小与 SHA-256 与 version.Files 元数据一致。
// meta.SHA256 兼容 "sha256:<hex>" 与裸 hex 两种历史写法；不一致返回 ErrLegacyFileMismatch。
func verifyLegacyFile(meta model.FileMeta, data []byte) error {
	if int64(len(data)) != meta.Size {
		return fmt.Errorf("%w: %s 大小 %d，元数据 %d", ErrLegacyFileMismatch, meta.Path, len(data), meta.Size)
	}
	want, ok := storage.BareSHA256(meta.SHA256)
	if !ok {
		return fmt.Errorf("%w: %s 元数据 sha256 非法 %q", ErrLegacyFileMismatch, meta.Path, meta.SHA256)
	}
	if got := storage.SHA256Hex(data); got != want {
		return fmt.Errorf("%w: %s sha256 %s，元数据 %s", ErrLegacyFileMismatch, meta.Path, got, want)
	}
	return nil
}

// VersionArtifacts 是一次确定性分发产物的生成/写入结果。
type VersionArtifacts struct {
	DistSHA256     string // "sha256:<hex>"，写入 work_versions.dist_sha256
	DistSize       int64
	ManifestSHA256 string // "sha256:<hex>"，写入 work_versions.manifest_sha256
	DistFormat     string
	TarballSHA256  string // 裸 hex，与 manifest 内 dist.sha256 一致
	Manifest       []byte // 规范化 JSON（yaji/package-manifest/v1）
	tarball        []byte // 原始 tarball 字节，仅供同一进程内立即落库使用
}

// Tarball 返回确定性 tarball 字节。
func (a *VersionArtifacts) Tarball() []byte { return a.tarball }

// PackageName 返回 canonical 包名 @owner/slug；slug 尚未回填时返回错误，
// 调用方应把“先回填 slug 再生成分发包”的顺序要求暴露给运维/迁移任务。
func PackageName(username string, slug *string) (string, error) {
	if strings.TrimSpace(username) == "" {
		return "", errors.New("registry: 缺少所有者用户名，无法生成包名")
	}
	if slug == nil || strings.TrimSpace(*slug) == "" {
		return "", errors.New("registry: 作品 slug 为空，需先执行 P1-02 slug 回填再生成分发包")
	}
	return "@" + username + "/" + *slug, nil
}

// kindOf 返回作品类型；pending 时为空串（不能生成清单）。
func kindOf(work *model.Work) string {
	if work == nil || work.Kind == nil {
		return ""
	}
	return *work.Kind
}

// BuildVersionArtifacts 只生成确定性 tarball 与 manifest，不写对象、不写数据库。
// 用于 dry-run、校验与单测；真正落库请用 PersistVersionArtifacts 以保证事务与引用计数。
func (s *Service) BuildVersionArtifacts(ctx context.Context, q db.Queryer, work *model.Work, version *model.WorkVersion, files []dist.File) (*VersionArtifacts, error) {
	owner, err := s.lookupOwnerByID(ctx, q, work.OwnerID)
	if err != nil {
		return nil, err
	}
	pkg, err := PackageName(owner.Username, work.Slug)
	if err != nil {
		return nil, err
	}
	return buildArtifacts(pkg, kindOf(work), version, files)
}

// buildArtifacts 是纯生成逻辑：同一组文件 + 清单 + 工具版本必然得到同一结果。
func buildArtifacts(pkg, kind string, version *model.WorkVersion, files []dist.File) (*VersionArtifacts, error) {
	if strings.TrimSpace(pkg) == "" {
		return nil, errors.New("registry: 缺少包名，不能生成版本清单")
	}
	if kind == "" {
		return nil, errors.New("registry: 作品类型尚未解析（kindStatus=pending），不能生成版本清单")
	}
	if version == nil || version.Semver == "" {
		return nil, errors.New("registry: 版本号为空，不能生成版本清单")
	}
	if len(files) == 0 {
		return nil, dist.ErrNoFiles
	}
	result, err := dist.Build(files)
	if err != nil {
		return nil, fmt.Errorf("registry: 生成确定性 tarball 失败: %w", err)
	}
	manifestBody, manifestHex, err := dist.BuildManifest(result, pkg, version.Semver, kind, files,
		version.License, legaldoc.SanitizeCopyrightJSON(version.Copyright), sourceManifestJSON(version))
	if err != nil {
		return nil, fmt.Errorf("registry: 生成版本清单失败: %w", err)
	}
	return &VersionArtifacts{
		DistSHA256:     "sha256:" + result.SHA256,
		DistSize:       result.Size,
		ManifestSHA256: "sha256:" + manifestHex,
		DistFormat:     result.Format,
		TarballSHA256:  result.SHA256,
		Manifest:       manifestBody,
		tarball:        result.Tarball,
	}, nil
}

// PersistVersionArtifacts 在调用方事务 q 内完成：
//  1. 生成确定性 tarball + manifest；
//  2. 写入 tarball、manifest 与每个文件的内容寻址 blob，并累加 blobs 引用计数；
//  3. 回填 work_versions.dist_sha256/dist_size/manifest_sha256/dist_format。
//
// 幂等：若版本已生成过分发包且摘要一致，直接返回既有结果、不重复累加引用；
// 摘要不一致说明内容/工具版本发生变化，返回冲突错误而不是静默覆盖。
func (s *Service) PersistVersionArtifacts(ctx context.Context, q db.Queryer, work *model.Work, version *model.WorkVersion, files []dist.File) (*VersionArtifacts, error) {
	if q == nil {
		return nil, errors.New("registry: PersistVersionArtifacts 必须在事务内调用")
	}
	// 先锁版本行，避免并发重复写入与重复计数。
	row, err := db.One[struct {
		DistSHA256     *string `db:"dist_sha256"`
		DistSize       *int64  `db:"dist_size"`
		ManifestSHA256 *string `db:"manifest_sha256"`
		DistFormat     string  `db:"dist_format"`
	}](ctx, q, `select dist_sha256,dist_size,manifest_sha256,dist_format
		from work_versions where id=$1 for update`, version.ID)
	if err != nil {
		return nil, fmt.Errorf("registry: 读取版本分发状态失败: %w", err)
	}

	built, err := s.BuildVersionArtifacts(ctx, q, work, version, files)
	if err != nil {
		return nil, err
	}
	if row.DistSHA256 != nil {
		existing, ok := storage.BareSHA256(*row.DistSHA256)
		if !ok || existing != built.TarballSHA256 {
			return nil, fmt.Errorf("registry: 版本 %s 已生成不同的分发包（%s ≠ %s），拒绝覆盖",
				version.ID, *row.DistSHA256, built.DistSHA256)
		}
		if row.ManifestSHA256 == nil {
			return nil, fmt.Errorf("registry: 版本 %s 已有 dist 但缺少 manifest_sha256，状态不一致", version.ID)
		}
		if existingManifest, ok := storage.BareSHA256(*row.ManifestSHA256); !ok || existingManifest != built.TarballManifestHex() {
			return nil, fmt.Errorf("registry: 版本 %s 已生成不同的版本清单，拒绝覆盖", version.ID)
		}
		// 已落库：回写内存模型后直接返回，不重复写对象/计数。
		applyArtifactsToVersion(version, built)
		return built, nil
	}

	tarballRef, err := s.Blobs.Put(ctx, q, built.tarball, dist.ContentType)
	if err != nil {
		return nil, err
	}
	// 自检：写入引用的摘要必须与生成结果一致，防止编码/路径错误静默改变分发摘要。
	if bare, _ := storage.BareSHA256(tarballRef.SHA256); bare != built.TarballSHA256 {
		return nil, fmt.Errorf("registry: tarball 摘要不一致（%s ≠ %s）", tarballRef.SHA256, built.DistSHA256)
	}
	manifestRef, err := s.Blobs.PutManifest(ctx, q, built.Manifest)
	if err != nil {
		return nil, err
	}
	if manifestRef.SHA256 != built.ManifestSHA256 {
		return nil, fmt.Errorf("registry: manifest 摘要不一致（%s ≠ %s）", manifestRef.SHA256, built.ManifestSHA256)
	}
	for _, f := range files {
		if _, err := s.Blobs.Put(ctx, q, f.Data, artifacts.ContentTypeFor(f.Path)); err != nil {
			return nil, fmt.Errorf("registry: 写入文件 blob %s 失败: %w", f.Path, err)
		}
	}
	if _, err := q.Exec(ctx, `update work_versions
		set dist_sha256=$2, dist_size=$3, manifest_sha256=$4, dist_format=$5
		where id=$1`, version.ID, built.DistSHA256, built.DistSize, built.ManifestSHA256, built.DistFormat); err != nil {
		return nil, fmt.Errorf("registry: 回填版本分发摘要失败: %w", err)
	}
	applyArtifactsToVersion(version, built)
	return built, nil
}

// TarballManifestHex 返回 manifest 摘要的裸 hex（与 dist.BuildManifest 一致）。
func (a *VersionArtifacts) TarballManifestHex() string {
	return strings.TrimPrefix(a.ManifestSHA256, "sha256:")
}

func applyArtifactsToVersion(version *model.WorkVersion, built *VersionArtifacts) {
	if version == nil || built == nil {
		return
	}
	distSHA, distSize, manifestSHA, format := built.DistSHA256, built.DistSize, built.ManifestSHA256, built.DistFormat
	version.DistSHA256 = &distSHA
	version.DistSize = &distSize
	version.ManifestSHA256 = &manifestSHA
	version.DistFormat = format
}

// LegacyMigrationReport 记录旧对象迁移的计划或结果。
type LegacyMigrationReport struct {
	VersionID      string
	WorkID         string
	DryRun         bool
	FileCount      int
	DistSHA256     string
	DistSize       int64
	ManifestSHA256 string
	DistFormat     string
	// LegacyKeys 是迁移成功后可删除的旧对象 key（versions/<verId>/...）。
	LegacyKeys []string
	// Verified 表示删除旧对象前已回读校验 dist/manifest/文件字节与元数据一致。
	Verified bool
	// RemovedLegacy 是实际删除成功的旧对象数（不是计划数；删除失败会返回 ErrLegacyCleanupFailed）。
	RemovedLegacy int
	Warnings      []string
}

// MigrateLegacyVersion [LEGACY 一次性工具] 把一个旧版本从 versions/<verId>/... 迁移为内容寻址 blobs：
// 读取旧文件对象 → 生成确定性 tarball + manifest → 事务内写 blobs 并回填 dist 字段 →
// 成功后删除旧对象。dryRun 只计算计划，不写数据库、不写/删对象。
//
// 仅供离线 legacy 迁移工具（cmd/yaji-migrate-storage、cmd/yaji-backfill-p1）调用；
// P1 运行时（HTTP/Registry/预览/下载/上传）不读取旧布局，也没有 fallback 双读。
func (s *Service) MigrateLegacyVersion(ctx context.Context, versionID string, dryRun bool) (*LegacyMigrationReport, error) {
	report := &LegacyMigrationReport{VersionID: versionID, DryRun: dryRun}
	if strings.TrimSpace(versionID) == "" {
		return nil, errors.New("registry: 版本 ID 为空")
	}
	version, err := db.One[model.WorkVersion](ctx, s.Store, `select * from work_versions where id=$1`, versionID)
	if err != nil {
		return nil, fmt.Errorf("registry: 读取版本 %s 失败: %w", versionID, err)
	}
	version.Decode()
	report.WorkID = version.WorkID
	if len(version.Files) == 0 {
		return nil, fmt.Errorf("registry: 版本 %s 没有文件清单，无法生成确定性 tarball", versionID)
	}
	work, err := db.One[model.Work](ctx, s.Store, `select * from works where id=$1`, version.WorkID)
	if err != nil {
		return nil, fmt.Errorf("registry: 读取作品 %s 失败: %w", version.WorkID, err)
	}
	report.FileCount = len(version.Files)

	if version.DistSHA256 != nil {
		// 分发包已存在：只需清理可能残留的旧对象，保证不双读。
		report.DistSHA256 = *version.DistSHA256
		if version.DistSize != nil {
			report.DistSize = *version.DistSize
		}
		if version.ManifestSHA256 != nil {
			report.ManifestSHA256 = *version.ManifestSHA256
		}
		report.DistFormat = version.DistFormat
		report.LegacyKeys = legacyKeys(version)
		report.Warnings = append(report.Warnings, "版本分发包已存在，仅清理旧对象")
		if !dryRun {
			// P1-07：删旧对象前回读校验 dist/manifest/文件，避免把不可用对象当已完成。
			if err := s.verifyVersionArtifacts(ctx, version.ID); err != nil {
				return report, err
			}
			report.Verified = true
			removed, failures := s.removeLegacyObjects(ctx, report)
			report.RemovedLegacy = removed
			if len(failures) > 0 {
				return report, fmt.Errorf("%w: %s", ErrLegacyCleanupFailed, strings.Join(failures, "; "))
			}
		}
		return report, nil
	}

	files := make([]dist.File, 0, len(version.Files))
	for _, meta := range version.Files {
		data, err := s.Blobs.store.Get(ctx, storage.FileKey(version.ID, meta.Path))
		if err != nil {
			if errors.Is(err, storage.ErrNotFound) {
				return nil, fmt.Errorf("registry: 旧版本 %s 缺少文件对象 %s", version.ID, meta.Path)
			}
			return nil, fmt.Errorf("registry: 读取旧版本文件 %s 失败: %w", meta.Path, err)
		}
		// R-04：打包/删除旧对象前先按 version.Files 的 sha256/size 校验字节；
		// 不一致直接失败，不生成 dist、不删除旧对象（调用方计入 failures 并非零退出）。
		if err := verifyLegacyFile(meta, data); err != nil {
			return nil, fmt.Errorf("registry: 旧版本 %s 文件校验失败: %w", version.ID, err)
		}
		files = append(files, dist.File{Path: meta.Path, Data: data})
	}
	built, err := s.BuildVersionArtifacts(ctx, s.Store, work, version, files)
	if err != nil {
		return nil, err
	}
	report.DistSHA256 = built.DistSHA256
	report.DistSize = built.DistSize
	report.ManifestSHA256 = built.ManifestSHA256
	report.DistFormat = built.DistFormat
	report.LegacyKeys = legacyKeys(version)
	if dryRun {
		return report, nil
	}
	if err := s.Store.InTransaction(ctx, func(txCtx context.Context) error {
		_, err := s.PersistVersionArtifacts(txCtx, s.Store, work, version, files)
		return err
	}); err != nil {
		return nil, err
	}
	// P1-07：写入完成后先回读校验（tarball/manifest/每个文件），再删除旧对象。
	if err := s.verifyVersionArtifacts(ctx, version.ID); err != nil {
		return report, fmt.Errorf("registry: 版本 %s 迁移后校验失败（旧对象保留）: %w", version.ID, err)
	}
	report.Verified = true
	removed, failures := s.removeLegacyObjects(ctx, report)
	report.RemovedLegacy = removed
	if len(failures) > 0 {
		return report, fmt.Errorf("%w: %s", ErrLegacyCleanupFailed, strings.Join(failures, "; "))
	}
	return report, nil
}

// verifyVersionArtifacts 回读版本分发包与文件对象，校验 SHA-256/大小与元数据一致；
// 任一缺失/不一致返回错误，调用方不得删除旧对象。
func (s *Service) verifyVersionArtifacts(ctx context.Context, versionID string) error {
	version, err := db.One[model.WorkVersion](ctx, s.Store, `select * from work_versions where id=$1`, versionID)
	if err != nil {
		return fmt.Errorf("registry: 读取版本 %s 失败: %w", versionID, err)
	}
	version.Decode()
	if version.DistSHA256 == nil || version.DistSize == nil || version.ManifestSHA256 == nil {
		return fmt.Errorf("registry: 版本 %s 分发包字段不完整", versionID)
	}
	if _, err := s.Blobs.GetVerified(ctx, *version.DistSHA256, *version.DistSize); err != nil {
		return fmt.Errorf("registry: 回读 tarball %s 失败: %w", *version.DistSHA256, err)
	}
	if _, err := s.Blobs.GetManifest(ctx, *version.ManifestSHA256); err != nil {
		return fmt.Errorf("registry: 回读 manifest %s 失败: %w", *version.ManifestSHA256, err)
	}
	for _, meta := range version.Files {
		data, err := s.Blobs.Get(ctx, meta.SHA256)
		if err != nil {
			return fmt.Errorf("registry: 回读文件 %s 失败: %w", meta.Path, err)
		}
		if int64(len(data)) != meta.Size {
			return fmt.Errorf("registry: 文件 %s 大小 %d 与元数据 %d 不一致: %w",
				meta.Path, len(data), meta.Size, ErrLegacyFileMismatch)
		}
	}
	return nil
}

// legacyKeys 返回旧存储布局下该版本的所有对象 key。
func legacyKeys(version *model.WorkVersion) []string {
	keys := make([]string, 0, len(version.Files)+1)
	keys = append(keys, storage.PackageKey(version.ID))
	for _, f := range version.Files {
		keys = append(keys, storage.FileKey(version.ID, f.Path))
	}
	return keys
}

// removeLegacyObjects 删除旧对象并返回实际删除数/失败清单；删除失败由调用方计入
// ErrLegacyCleanupFailed 并保留重试语义（数据库已指向 blobs，重跑只重试清理）。
func (s *Service) removeLegacyObjects(ctx context.Context, report *LegacyMigrationReport) (int, []string) {
	removed := 0
	failures := make([]string, 0)
	for _, key := range report.LegacyKeys {
		// “实际删除数”只统计确实存在并删除成功的 key；S3 Delete 对不存在对象是
		// 幂等成功，不能据此虚增删除计数（R-03 完成判定/报告要求）。
		if _, gerr := s.Blobs.store.Get(ctx, key); gerr != nil {
			if errors.Is(gerr, storage.ErrNotFound) {
				continue
			}
			msg := fmt.Sprintf("检查旧对象 %s 失败: %v", key, gerr)
			report.Warnings = append(report.Warnings, msg)
			failures = append(failures, msg)
			continue
		}
		if err := s.Blobs.store.Delete(ctx, key); err != nil {
			msg := fmt.Sprintf("删除旧对象 %s 失败: %v", key, err)
			report.Warnings = append(report.Warnings, msg)
			failures = append(failures, msg)
			continue
		}
		removed++
	}
	return removed, failures
}
