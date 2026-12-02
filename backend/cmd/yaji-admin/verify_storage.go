// yaji-admin verify-storage：按数据库中的**全部版本**回读对象存储，生成可审计清单：
// 分列缺 dist、缺 manifest、缺文件对象、无清单（遗留版本）、SHA/大小不一致、
// 预算耗尽、以及 blobs 引用漂移/缺行。
//
// 用途：备份恢复后的“固定版本对象 SHA-256”核对、GA 存储健康巡检、历史对象缺口排查。
// 只读：不写对象、不写数据库、不创建 bucket；失败以非零退出并输出可存档 JSON。
//
// P1-04 整改：不再只筛选“同时有 dist 与 manifest”的版本（历史备份会漏掉 87/102 个版本）。
// 所有 work_versions 都进入清单；没有完整制品记录的遗留版本单独列为 noArtifacts，
// 不得当作 PASS。对象读取预算耗尽时 verdict=INCOMPLETE、非零退出，不能宣称通过。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/model"
	"yaji/internal/storage"
)

// storageVersionRef 是清单中定位一个版本的字段（不含对象字节）。
type storageVersionRef struct {
	VersionID  string `json:"versionId"`
	WorkID     string `json:"workId"`
	WorkSlug   string `json:"workSlug,omitempty"`
	Visibility string `json:"visibility,omitempty"`
	Status     string `json:"status,omitempty"`
	Semver     string `json:"semver,omitempty"`
	Published  bool   `json:"published"`
}

// storageObjectIssue 是单个对象的校验结果。
type storageObjectIssue struct {
	VersionID string `json:"versionId"`
	WorkID    string `json:"workId"`
	Kind      string `json:"kind"` // dist|manifest|file
	Path      string `json:"path,omitempty"`
	Digest    string `json:"digest,omitempty"`
	Reason    string `json:"reason"`
}

// storageVerifyReport 是全量版本存储核对报告（JSON 可存档）。
type storageVerifyReport struct {
	DryRun      bool      `json:"dryRun"`
	GeneratedAt time.Time `json:"generatedAt"`
	// Verdict: OK=全部可判定且通过；FAIL=有对象/引用完整性失败；INCOMPLETE=有未覆盖/无清单/预算耗尽。
	Verdict string `json:"verdict"`
	// VersionFilter 固定为 all：不允许只核对部分版本。
	VersionFilter  string `json:"versionFilter"`
	ObjectLimit    int    `json:"objectLimit"`
	TotalVersions  int    `json:"totalVersions"`
	WithArtifacts  int    `json:"versionsWithArtifacts"`
	NoArtifacts    int    `json:"versionsWithoutArtifacts"`
	ObjectsChecked int    `json:"objectsChecked"`
	// BudgetExhausted=true 表示对象预算用尽，后续对象未校验；verdict 必为 INCOMPLETE。
	BudgetExhausted bool `json:"budgetExhausted"`
	// UnverifiedVersions 是物品清单不完整、未完成对象校验的版本数。
	UnverifiedVersions int `json:"unverifiedVersions"`
	// NoArtifactsVersions 是没有 dist/manifest 记录的遗留版本（含公开已发布版本时需人工修复）。
	NoArtifactsVersions []storageVersionRef  `json:"noArtifactsVersions,omitempty"`
	MissingDist         []storageObjectIssue `json:"missingDist,omitempty"`
	MissingManifest     []storageObjectIssue `json:"missingManifest,omitempty"`
	MissingFiles        []storageObjectIssue `json:"missingFiles,omitempty"`
	ReadErrors          []storageObjectIssue `json:"readErrors,omitempty"`
	SHAMismatches       []storageObjectIssue `json:"shaMismatches,omitempty"`
	// MissingBlobRows 是版本引用但 blobs 表缺行的摘要。
	MissingBlobRows []string `json:"missingBlobRows,omitempty"`
	// RefCountDrift 是 ref_count 与版本实际引用次数不一致（含 0/低计数）。
	RefCountDrift []refCountDiffJSON `json:"refCountDrift,omitempty"`
	// PublicImpact 是上述缺口涉及的公开作品/已发布版本（便于评估公开可访问性）。
	PublicImpact publicImpact `json:"publicImpact"`
	// FailureCount 是对象/引用完整性失败项总数；Failures 为兼容旧 CLI 输出的摘要。
	FailureCount int      `json:"failureCount"`
	Failures     []string `json:"failures,omitempty"`
	// VersionsChecked 与旧版字段兼容（= totalVersions，全量清单）。
	VersionsChecked int `json:"versionsChecked"`
	// RefCountZero 是“被版本引用但 ref_count<=0”的摘要（漂移子集，单独列出）。
	RefCountZero []string `json:"refCountZero,omitempty"`
}

type refCountDiffJSON struct {
	SHA256 string `json:"sha256"`
	Before int64  `json:"before"`
	After  int64  `json:"after"`
}

type publicImpact struct {
	Versions int      `json:"versions"`
	Works    []string `json:"works"`
}

func (r *storageVerifyReport) ok() bool { return r.Verdict == "OK" }

type verifyVersionRow struct {
	ID             string     `db:"id"`
	WorkID         string     `db:"work_id"`
	Semver         string     `db:"semver"`
	Status         string     `db:"status"`
	PublishedAt    *time.Time `db:"published_at"`
	DistSHA256     *string    `db:"dist_sha256"`
	DistSize       *int64     `db:"dist_size"`
	ManifestSHA256 *string    `db:"manifest_sha256"`
	FilesJSON      []byte     `db:"files"`
	WorkSlug       string     `db:"work_slug"`
	Visibility     string     `db:"visibility"`
}

func (r *storageVerifyReport) addRefProblem(ref storageVersionRef) {
	// 公开且已发布版本出现对象缺口时进入 PublicImpact；用于报告“公开作品受影响”。
	if ref.Visibility == "public" && ref.Published {
		r.PublicImpact.Versions++
		found := false
		for _, w := range r.PublicImpact.Works {
			if w == ref.WorkID {
				found = true
				break
			}
		}
		if !found {
			r.PublicImpact.Works = append(r.PublicImpact.Works, ref.WorkID)
		}
	}
}

// verifyStorage 全量扫描 work_versions；objectLimit<=0 表示不限制读取预算。
func verifyStorage(ctx context.Context, store *db.Store, cfg *config.Config, versionLimitIgnored, objectLimit int) (*storageVerifyReport, error) {
	_ = versionLimitIgnored // 全量清单；旧 -limit 参数不再作为版本过滤器（避免 10/102 假覆盖）
	report := &storageVerifyReport{
		DryRun:        true,
		GeneratedAt:   time.Now().UTC(),
		Verdict:       "OK",
		VersionFilter: "all",
		ObjectLimit:   objectLimit,
	}
	s3, err := storage.NewS3(ctx, cfg.S3Endpoint, cfg.S3AccessKey, cfg.S3SecretKey, cfg.S3Bucket, cfg.S3Region)
	if err != nil {
		return nil, fmt.Errorf("初始化对象存储失败: %w", err)
	}
	rows, err := store.Query(ctx, `
		select v.id, v.work_id, v.semver, v.status, v.published_at,
		       v.dist_sha256, v.dist_size, v.manifest_sha256, v.files,
		       coalesce(w.slug,'') as work_slug, coalesce(w.visibility,'') as visibility
		  from work_versions v
		  left join works w on w.id = v.work_id
		 order by v.created_at, v.id`)
	if err != nil {
		return nil, fmt.Errorf("查询全部版本失败: %w", err)
	}
	defer rows.Close()

	expectedRefs := map[string]int64{}
	budget := objectLimit
	unlimited := objectLimit <= 0 // <=0 表示不限制读取预算；只有显式正数预算才可能耗尽
	for rows.Next() {
		var row verifyVersionRow
		if err := rows.Scan(&row.ID, &row.WorkID, &row.Semver, &row.Status, &row.PublishedAt,
			&row.DistSHA256, &row.DistSize, &row.ManifestSHA256, &row.FilesJSON,
			&row.WorkSlug, &row.Visibility); err != nil {
			return nil, fmt.Errorf("读取版本行失败: %w", err)
		}
		report.TotalVersions++
		ref := storageVersionRef{
			VersionID: row.ID, WorkID: row.WorkID, WorkSlug: row.WorkSlug,
			Visibility: row.Visibility, Status: row.Status, Semver: row.Semver,
			Published: row.PublishedAt != nil && row.Status == "published",
		}
		if row.DistSHA256 == nil || strings.TrimSpace(*row.DistSHA256) == "" ||
			row.ManifestSHA256 == nil || strings.TrimSpace(*row.ManifestSHA256) == "" {
			report.NoArtifacts++
			report.UnverifiedVersions++
			report.NoArtifactsVersions = append(report.NoArtifactsVersions, ref)
			report.addRefProblem(ref)
			if row.FilesJSON != nil {
				// 即使无 dist/manifest，也统计 files 引用，避免引用漂移漏报。
				incrementFileRefs(expectedRefs, row.FilesJSON)
			}
			continue
		}
		report.WithArtifacts++
		expectedRefs[*row.DistSHA256]++
		expectedRefs[*row.ManifestSHA256]++
		if row.FilesJSON != nil {
			incrementFileRefs(expectedRefs, row.FilesJSON)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历版本行失败: %w", err)
	}

	// 第二遍：按版本读取对象字节校验（全量；预算耗尽时明确标记未覆盖）。
	rows2, err := store.Query(ctx, `
		select v.id, v.work_id, v.semver, v.status, v.published_at,
		       v.dist_sha256, v.dist_size, v.manifest_sha256, v.files,
		       coalesce(w.slug,'') as work_slug, coalesce(w.visibility,'') as visibility
		  from work_versions v
		  left join works w on w.id = v.work_id
		 where v.dist_sha256 is not null and v.manifest_sha256 is not null
		 order by v.created_at, v.id`)
	if err != nil {
		return nil, fmt.Errorf("查询可校验版本失败: %w", err)
	}
	defer rows2.Close()
	for rows2.Next() {
		var row verifyVersionRow
		if err := rows2.Scan(&row.ID, &row.WorkID, &row.Semver, &row.Status, &row.PublishedAt,
			&row.DistSHA256, &row.DistSize, &row.ManifestSHA256, &row.FilesJSON,
			&row.WorkSlug, &row.Visibility); err != nil {
			return nil, fmt.Errorf("读取版本行失败: %w", err)
		}
		ref := storageVersionRef{
			VersionID: row.ID, WorkID: row.WorkID, WorkSlug: row.WorkSlug,
			Visibility: row.Visibility, Status: row.Status, Semver: row.Semver,
			Published: row.PublishedAt != nil && row.Status == "published",
		}
		versionComplete := true
		check := func(kind, path, digest string, wantSize *int64) bool {
			if !unlimited {
				if budget <= 0 {
					report.BudgetExhausted = true
					versionComplete = false
					return false
				}
				budget--
			}
			report.ObjectsChecked++
			issue := storageObjectIssue{VersionID: row.ID, WorkID: row.WorkID, Kind: kind, Path: path, Digest: digest}
			bare, ok := storage.BareSHA256(digest)
			if !ok {
				issue.Reason = "摘要格式非法"
				report.SHAMismatches = append(report.SHAMismatches, issue)
				report.FailureCount++
				report.addRefProblem(ref)
				return false
			}
			var key string
			if kind == "manifest" {
				key, ok = storage.ManifestKey(digest)
			} else {
				key, ok = storage.BlobKey(digest)
			}
			if !ok {
				issue.Reason = "无法生成对象 key"
				report.ReadErrors = append(report.ReadErrors, issue)
				report.FailureCount++
				report.addRefProblem(ref)
				return false
			}
			data, gerr := s3.Get(ctx, key)
			if gerr != nil {
				issue.Reason = "对象缺失或不可读"
				if kind == "dist" {
					report.MissingDist = append(report.MissingDist, issue)
				} else if kind == "manifest" {
					report.MissingManifest = append(report.MissingManifest, issue)
				} else {
					report.MissingFiles = append(report.MissingFiles, issue)
				}
				report.FailureCount++
				report.addRefProblem(ref)
				return false
			}
			if got := storage.SHA256Hex(data); got != bare {
				issue.Reason = fmt.Sprintf("SHA-256 不一致 got=%s", got)
				report.SHAMismatches = append(report.SHAMismatches, issue)
				report.FailureCount++
				report.addRefProblem(ref)
				return false
			}
			if wantSize != nil && int64(len(data)) != *wantSize {
				issue.Reason = fmt.Sprintf("大小不一致 got=%d want=%d", len(data), *wantSize)
				report.SHAMismatches = append(report.SHAMismatches, issue)
				report.FailureCount++
				report.addRefProblem(ref)
				return false
			}
			return true
		}
		if row.DistSHA256 != nil {
			if !check("dist", "", *row.DistSHA256, row.DistSize) {
				versionComplete = false
			}
		}
		if row.ManifestSHA256 != nil {
			if !check("manifest", "", *row.ManifestSHA256, nil) {
				versionComplete = false
			}
		}
		var files []model.FileMeta
		if len(row.FilesJSON) > 0 {
			if err := json.Unmarshal(row.FilesJSON, &files); err != nil {
				issue := storageObjectIssue{VersionID: row.ID, WorkID: row.WorkID, Kind: "file", Reason: "files JSON 非法"}
				report.ReadErrors = append(report.ReadErrors, issue)
				report.FailureCount++
				report.addRefProblem(ref)
				versionComplete = false
			}
		}
		for _, f := range files {
			if strings.TrimSpace(f.SHA256) == "" {
				continue
			}
			size := f.Size
			if !check("file", f.Path, f.SHA256, &size) {
				versionComplete = false
			}
		}
		if !versionComplete {
			report.UnverifiedVersions++
		}
	}
	if err := rows2.Err(); err != nil {
		return nil, fmt.Errorf("遍历版本对象失败: %w", err)
	}

	// 全量引用对账：expectedRefs vs blobs.ref_count；缺行也必须报告。
	existing, err := loadBlobCounts(ctx, store)
	if err != nil {
		return nil, err
	}
	for digest, want := range expectedRefs {
		before, ok := existing[digest]
		if !ok {
			report.MissingBlobRows = append(report.MissingBlobRows, digest)
			report.FailureCount++
			continue
		}
		if before != want {
			report.RefCountDrift = append(report.RefCountDrift, refCountDiffJSON{SHA256: digest, Before: before, After: want})
			report.FailureCount++
		}
	}
	sort.Strings(report.MissingBlobRows)
	sort.Slice(report.RefCountDrift, func(i, j int) bool { return report.RefCountDrift[i].SHA256 < report.RefCountDrift[j].SHA256 })
	sort.Strings(report.PublicImpact.Works)

	report.VersionsChecked = report.TotalVersions
	// RefCountZero 是 drift 中“实际有引用但计数为 0/负”的最危险子集。
	for _, diff := range report.RefCountDrift {
		if diff.After > 0 && diff.Before <= 0 {
			report.RefCountZero = append(report.RefCountZero, diff.SHA256)
		}
	}
	sort.Strings(report.RefCountZero)
	if report.FailureCount > 0 {
		report.Failures = append(report.Failures, fmt.Sprintf(
			"对象/引用完整性失败 %d 项（missingDist=%d missingManifest=%d missingFiles=%d shaMismatch=%d readError=%d missingBlobRows=%d refDrift=%d）",
			report.FailureCount, len(report.MissingDist), len(report.MissingManifest), len(report.MissingFiles),
			len(report.SHAMismatches), len(report.ReadErrors), len(report.MissingBlobRows), len(report.RefCountDrift)))
	}
	switch {
	case report.FailureCount > 0:
		report.Verdict = "FAIL"
	case report.BudgetExhausted || report.NoArtifacts > 0 || report.UnverifiedVersions > 0:
		report.Verdict = "INCOMPLETE"
	default:
		report.Verdict = "OK"
	}
	return report, nil
}

func incrementFileRefs(refs map[string]int64, filesJSON []byte) {
	var files []model.FileMeta
	if err := json.Unmarshal(filesJSON, &files); err != nil {
		return
	}
	for _, f := range files {
		if strings.TrimSpace(f.SHA256) != "" {
			refs[f.SHA256]++
		}
	}
}

func loadBlobCounts(ctx context.Context, store *db.Store) (map[string]int64, error) {
	rows, err := store.Query(ctx, `select sha256, ref_count from blobs`)
	if err != nil {
		return nil, fmt.Errorf("查询 blobs 行失败: %w", err)
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var digest string
		var ref int64
		if err := rows.Scan(&digest, &ref); err != nil {
			return nil, err
		}
		out[digest] = ref
	}
	return out, rows.Err()
}
