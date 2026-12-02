// yaji-admin verify-storage：按数据库里的固定版本记录回读对象存储，校验
// dist tarball / manifest / 文件对象的 SHA-256 与大小，并检查 blobs 行与引用计数。
//
// 用途：备份恢复后的“固定版本对象 SHA-256”核对、GA 存储健康巡检、对象缺失/漂移排查。
// 只读：不写对象、不写数据库；失败以非零退出并输出可直接存档的 JSON。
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

type storageVerifyVersion struct {
	ID          string   `json:"id"`
	WorkID      string   `json:"workId"`
	DistSHA256  string   `json:"distSha256,omitempty"`
	ManifestSHA string   `json:"manifestSha256,omitempty"`
	Checked     int      `json:"checkedObjects"`
	Failures    []string `json:"failures,omitempty"`
}

type storageVerifyReport struct {
	DryRun          bool                   `json:"dryRun"`
	GeneratedAt     time.Time              `json:"generatedAt"`
	VersionLimit    int                    `json:"versionLimit"`
	ObjectLimit     int                    `json:"objectLimit"`
	VersionsChecked int                    `json:"versionsChecked"`
	ObjectsChecked  int                    `json:"objectsChecked"`
	Failures        []string               `json:"failures,omitempty"`
	MissingBlobRows []string               `json:"missingBlobRows,omitempty"`
	RefCountZero    []string               `json:"refCountZero,omitempty"`
	Versions        []storageVerifyVersion `json:"versions,omitempty"`
}

func (r *storageVerifyReport) ok() bool {
	return len(r.Failures) == 0 && len(r.MissingBlobRows) == 0 && len(r.RefCountZero) == 0
}

type verifyVersionRow struct {
	ID             string  `db:"id"`
	WorkID         string  `db:"work_id"`
	DistSHA256     *string `db:"dist_sha256"`
	DistSize       *int64  `db:"dist_size"`
	ManifestSHA256 *string `db:"manifest_sha256"`
	FilesJSON      []byte  `db:"files"`
}

// verifyStorage 只读核对最近 versionLimit 个固定版本的存储对象与 blobs 行。
// objectLimit 限制本次最多回读的对象数（含 dist/manifest/files），避免大实例巡检过久。
func verifyStorage(ctx context.Context, store *db.Store, cfg *config.Config, versionLimit, objectLimit int) (*storageVerifyReport, error) {
	if versionLimit <= 0 {
		versionLimit = 50
	}
	if versionLimit > 5000 {
		versionLimit = 5000
	}
	if objectLimit <= 0 {
		objectLimit = 500
	}
	report := &storageVerifyReport{
		DryRun: true, GeneratedAt: time.Now().UTC(),
		VersionLimit: versionLimit, ObjectLimit: objectLimit,
	}
	s3, err := storage.NewS3(ctx, cfg.S3Endpoint, cfg.S3AccessKey, cfg.S3SecretKey, cfg.S3Bucket, cfg.S3Region)
	if err != nil {
		return nil, fmt.Errorf("初始化对象存储失败: %w", err)
	}
	rows, err := db.All[verifyVersionRow](ctx, store, `
		select id, work_id, dist_sha256, dist_size, manifest_sha256, files
		  from work_versions
		 where dist_sha256 is not null and manifest_sha256 is not null
		 order by created_at desc, id desc limit $1`, versionLimit)
	if err != nil {
		return nil, fmt.Errorf("查询固定版本失败: %w", err)
	}
	digests := map[string]bool{}
	addDigest := func(digest string) {
		if strings.TrimSpace(digest) != "" {
			digests[digest] = true
		}
	}
	objectBudget := objectLimit
	checkObject := func(key, digest string, wantSize *int64, version *storageVerifyVersion) {
		if objectBudget <= 0 {
			return
		}
		objectBudget--
		report.ObjectsChecked++
		version.Checked++
		data, err := s3.Get(ctx, key)
		if err != nil {
			if err == storage.ErrNotFound {
				version.Failures = append(version.Failures, fmt.Sprintf("对象缺失: %s", digest))
			} else {
				version.Failures = append(version.Failures, fmt.Sprintf("回读对象 %s 失败: %v", digest, err))
			}
			return
		}
		bare, ok := storage.BareSHA256(digest)
		if !ok {
			version.Failures = append(version.Failures, fmt.Sprintf("摘要非法: %q", digest))
			return
		}
		if got := storage.SHA256Hex(data); got != bare {
			version.Failures = append(version.Failures, fmt.Sprintf("SHA-256 不一致: %s got=%s want=%s", digest, got, bare))
		}
		if wantSize != nil && int64(len(data)) != *wantSize {
			version.Failures = append(version.Failures, fmt.Sprintf("大小不一致: %s got=%d want=%d", digest, len(data), *wantSize))
		}
	}
	for i := range rows {
		row := &rows[i]
		report.VersionsChecked++
		version := storageVerifyVersion{ID: row.ID, WorkID: row.WorkID}
		if row.DistSHA256 != nil {
			version.DistSHA256 = *row.DistSHA256
		}
		if row.ManifestSHA256 != nil {
			version.ManifestSHA = *row.ManifestSHA256
		}
		if row.DistSHA256 != nil {
			if key, ok := storage.BlobKey(*row.DistSHA256); ok {
				addDigest(*row.DistSHA256)
				checkObject(key, *row.DistSHA256, row.DistSize, &version)
			} else {
				version.Failures = append(version.Failures, fmt.Sprintf("dist 摘要非法: %q", *row.DistSHA256))
			}
		}
		if row.ManifestSHA256 != nil {
			if key, ok := storage.ManifestKey(*row.ManifestSHA256); ok {
				addDigest(*row.ManifestSHA256)
				checkObject(key, *row.ManifestSHA256, nil, &version)
			} else {
				version.Failures = append(version.Failures, fmt.Sprintf("manifest 摘要非法: %q", *row.ManifestSHA256))
			}
		}
		var files []model.FileMeta
		if len(row.FilesJSON) > 0 {
			if err := json.Unmarshal(row.FilesJSON, &files); err != nil {
				version.Failures = append(version.Failures, fmt.Sprintf("files JSON 非法: %v", err))
			}
		}
		for _, f := range files {
			if objectBudget <= 0 {
				version.Failures = append(version.Failures, fmt.Sprintf("对象预算用尽（objectLimit=%d），剩余文件未校验", objectLimit))
				break
			}
			if strings.TrimSpace(f.SHA256) == "" {
				continue
			}
			key, ok := storage.BlobKey(f.SHA256)
			if !ok {
				version.Failures = append(version.Failures, fmt.Sprintf("文件 %s 摘要非法: %q", f.Path, f.SHA256))
				continue
			}
			addDigest(f.SHA256)
			size := f.Size
			checkObject(key, f.SHA256, &size, &version)
		}
		if len(version.Failures) > 0 {
			report.Failures = append(report.Failures, version.Failures...)
		}
		report.Versions = append(report.Versions, version)
	}

	// blobs 行与引用计数：对象被固定版本引用时必须有行且 ref_count>0。
	if len(digests) > 0 {
		keys := make([]string, 0, len(digests))
		for digest := range digests {
			keys = append(keys, digest)
		}
		sort.Strings(keys)
		counts, err := db.All[struct {
			SHA256   string `db:"sha256"`
			RefCount int64  `db:"ref_count"`
		}](ctx, store, `select sha256, ref_count from blobs where sha256 = any($1)`, keys)
		if err != nil {
			return nil, fmt.Errorf("查询 blobs 行失败: %w", err)
		}
		found := map[string]int64{}
		for _, c := range counts {
			found[c.SHA256] = c.RefCount
		}
		for _, digest := range keys {
			ref, ok := found[digest]
			if !ok {
				report.MissingBlobRows = append(report.MissingBlobRows, digest)
				report.Failures = append(report.Failures, fmt.Sprintf("固定版本引用但 blobs 表缺行: %s", digest))
				continue
			}
			if ref <= 0 {
				report.RefCountZero = append(report.RefCountZero, digest)
				report.Failures = append(report.Failures, fmt.Sprintf("固定版本引用但 ref_count=%d: %s", ref, digest))
			}
		}
	}
	return report, nil
}
