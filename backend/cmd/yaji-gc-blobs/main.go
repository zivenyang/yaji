// yaji-gc-blobs 是雅集内容寻址对象存储的 GC / 引用计数对账 / 孤儿对象扫描命令。
//
// 安全护栏：
//   - 默认 dry-run（只列候选/差异，不写库、不删除对象）；必须显式 -execute 才执行；
//   - 执行 GC/对账/孤儿回收时持有 PostgreSQL advisory lock（同一时间只允许一个任务），
//     GC 在事务内按 created_at 顺序锁定候选行：并发写入的 +1 引用会先锁行，
//     GC 看到 ref_count>0 即跳过；对象删除失败保留 blobs 行待下次重试（R-11）；
//   - 执行且 -older-than < 1h 需额外 -force，避免误删刚归零的对象；
//   - -mode reconcile 按 work_versions 实际引用（dist/manifest/files 出现次数）重算 ref_count，
//     被引用但 blobs 表缺行会报 Missing 并非零退出；
//   - -mode orphans 对照 S3 对象列表与 blobs/work_versions（R-03）：
//   - S3 有对象、blobs 缺行 → 显式列出候选；-execute 只删除超过宽限期的孤儿对象；
//   - blobs 有行、对象缺失 / manifest 缺对象 → 只报告、不删除（需备份/修复；
//     列举被 -list-limit 截断时不做缺失判定，避免误报）；
//   - ref_count 与版本引用不符 → 只报告（修复用 -mode reconcile）。
//
// 用法：
//
//	go run ./cmd/yaji-gc-blobs                       # GC dry-run（默认）
//	go run ./cmd/yaji-gc-blobs -execute              # 执行 GC（默认保留期 24h）
//	go run ./cmd/yaji-gc-blobs -mode reconcile       # 对账 dry-run
//	go run ./cmd/yaji-gc-blobs -mode reconcile -execute
//	go run ./cmd/yaji-gc-blobs -mode orphans         # 孤儿/缺失/漂移扫描 dry-run
//	go run ./cmd/yaji-gc-blobs -mode orphans -execute # 删除超过宽限期的孤儿对象
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/registry"
	"yaji/internal/storage"
)

func main() {
	execute := flag.Bool("execute", false, "真正执行（默认 dry-run）")
	mode := flag.String("mode", "gc", "gc=清理 ref_count<=0 且超保留期对象；reconcile=按版本引用重算 ref_count；orphans=孤儿对象/缺失对象/引用漂移扫描")
	olderThan := flag.Duration("older-than", registry.DefaultGCGrace, "保留期/宽限期：对象超期后才处理（默认 24h）")
	limit := flag.Int("limit", 200, "单次最多处理的 blob/孤儿数（1–1000）")
	listLimit := flag.Int("list-limit", 50000, "orphans 模式每个前缀最多列举的对象数")
	manifestLimit := flag.Int("manifest-limit", 1000, "orphans 模式最多核对的版本 manifest 引用数")
	force := flag.Bool("force", false, "允许 -older-than < 1h 的危险组合")
	reportPath := flag.String("report", "", "把结果 JSON 写到指定路径")
	flag.Parse()
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(logger, *mode, *execute, *olderThan, *limit, *listLimit, *manifestLimit, *force, *reportPath); err != nil {
		logger.Error("blob GC/对账/孤儿扫描失败", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger, mode string, execute bool, olderThan time.Duration, limit, listLimit, manifestLimit int, force bool, reportPath string) error {
	switch mode {
	case "gc", "reconcile", "orphans", "orphan-scan":
	default:
		return fmt.Errorf("mode 必须是 gc、reconcile 或 orphans")
	}
	if mode == "orphan-scan" {
		mode = "orphans"
	}
	if limit < 1 || limit > 1000 {
		return fmt.Errorf("limit 必须在 1–1000 之间")
	}
	if listLimit < 1 || listLimit > 1000000 {
		return fmt.Errorf("list-limit 必须在 1–1000000 之间")
	}
	if manifestLimit < 1 || manifestLimit > 1000000 {
		return fmt.Errorf("manifest-limit 必须在 1–1000000 之间")
	}
	if olderThan < 0 {
		return fmt.Errorf("older-than 不能为负")
	}
	if execute && olderThan < time.Hour && !force {
		return fmt.Errorf("拒绝执行：-older-than %s < 1h 需要 -force（避免误删刚归零/刚创建对象）", olderThan)
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx := context.Background()
	store, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer store.Close()

	// dry-run 的 gc/reconcile 不需要对象存储；orphans 模式即使 dry-run 也需要列举对象。
	var blobStore storage.Store
	var lister registry.ObjectLister
	if (execute && mode == "gc") || mode == "orphans" {
		s3store, err := storage.NewS3(ctx, cfg.S3Endpoint, cfg.S3AccessKey, cfg.S3SecretKey, cfg.S3Bucket, cfg.S3Region)
		if err != nil {
			return err
		}
		// P1-05：命令绝不 EnsureBucket/CreateBucket——dry-run 必须零写；
		// execute 也不创建桶，桶不存在时如实失败，避免“扫描顺带建桶”。
		blobStore = s3store
	}
	if mode == "orphans" {
		lister, err = newS3Lister(ctx, cfg, listLimit)
		if err != nil {
			return err
		}
	}
	blobs := registry.NewBlobs(blobStore, store)

	switch mode {
	case "gc":
		result, err := blobs.GCRun(ctx, !execute, olderThan, limit)
		if result == nil {
			return err
		}
		fmt.Printf("=== blob GC（%s，older-than=%s，limit=%d）===\n", modeLabel(execute), olderThan, limit)
		fmt.Printf("候选=%d 已删除=%d 失败=%d 暂停漂移=%d 缺引用行=%d\n",
			len(result.Candidates), len(result.Removed), len(result.Failed), len(result.DriftPaused), len(result.MissingRefRows))
		fmt.Printf("宽限口径：%s\n", result.ZeroedAt)
		for _, digest := range result.Candidates {
			fmt.Printf("CANDIDATE %s\n", digest)
		}
		for _, digest := range result.Removed {
			fmt.Printf("REMOVED %s\n", digest)
		}
		for _, digest := range result.Failed {
			fmt.Printf("FAIL %s（对象删除失败，blobs 行已保留待重试）\n", digest)
		}
		for _, diff := range result.DriftPaused {
			fmt.Printf("DRIFT %s before=%d after=%d\n", diff.SHA256, diff.Before, diff.After)
		}
		for _, digest := range result.MissingRefRows {
			fmt.Printf("MISSING_REF_ROW %s（被版本引用但 blobs 缺行）\n", digest)
		}
		if reportPath != "" {
			if werr := writeReport(reportPath, result); werr != nil {
				return werr
			}
		}
		if err != nil {
			return err
		}
		if len(result.Failed) > 0 {
			return fmt.Errorf("%d 个对象删除失败，已保留 blobs 行待重试", len(result.Failed))
		}
		return nil
	case "reconcile":
		result, err := blobs.ReconcileRefCounts(ctx, !execute)
		if err != nil {
			return err
		}
		fmt.Printf("=== 引用计数对账（%s）===\n", modeLabel(execute))
		fmt.Printf("已检查引用=%d 需变更=%d 缺行=%d\n", result.Checked, len(result.Changed), len(result.Missing))
		for _, diff := range result.Changed {
			fmt.Printf("DIFF %s before=%d after=%d\n", diff.SHA256, diff.Before, diff.After)
		}
		for _, digest := range result.Missing {
			fmt.Printf("MISSING %s（被版本引用但 blobs 表缺行）\n", digest)
		}
		if reportPath != "" {
			if err := writeReport(reportPath, result); err != nil {
				return err
			}
		}
		if len(result.Missing) > 0 {
			return fmt.Errorf("%d 个摘要被版本引用但缺少 blobs 行（需检查存储/迁移）", len(result.Missing))
		}
		return nil
	case "orphans":
		result, err := blobs.ScanOrphans(ctx, lister, registry.OrphanScanOptions{
			DryRun:             !execute,
			Grace:              olderThan,
			ListLimit:          listLimit,
			DeleteLimit:        limit,
			ManifestCheckLimit: manifestLimit,
		})
		if result == nil {
			return err
		}
		printOrphanResult(result, execute)
		if reportPath != "" {
			if werr := writeReport(reportPath, result); werr != nil {
				return werr
			}
		}
		if err != nil {
			return err
		}
		// R-03：完整性缺口必须显式非零，不能静默当成成功。
		var problems []string
		if len(result.MissingObjects) > 0 {
			problems = append(problems, fmt.Sprintf("%d 个 blobs 行在对象存储中缺对象（需备份/修复，本命令不删 DB 行）", len(result.MissingObjects)))
		}
		if len(result.MissingManifests) > 0 {
			problems = append(problems, fmt.Sprintf("%d 个版本 manifest 在 blobs 表缺行", len(result.MissingManifests)))
		}
		if len(result.ManifestObjectMissing) > 0 {
			problems = append(problems, fmt.Sprintf("%d 个版本 manifest 对象缺失", len(result.ManifestObjectMissing)))
		}
		if len(result.RefCountMissing) > 0 {
			problems = append(problems, fmt.Sprintf("%d 个摘要被版本引用但 blobs 缺行", len(result.RefCountMissing)))
		}
		if len(result.RefCountDrift) > 0 {
			problems = append(problems, fmt.Sprintf("%d 个摘要 ref_count 与版本引用不符（用 -mode reconcile 修复）", len(result.RefCountDrift)))
		}
		if len(result.Failed) > 0 {
			problems = append(problems, fmt.Sprintf("%d 个孤儿对象删除失败（下次重试）", len(result.Failed)))
		}
		if len(result.SkippedReferenced) > 0 {
			problems = append(problems, fmt.Sprintf("%d 个孤儿对象仍被版本/manifest 引用（未删除，需人工修复/对账）", len(result.SkippedReferenced)))
		}
		if len(result.UnexpectedKeys) > 0 {
			problems = append(problems, fmt.Sprintf("%d 个对象 key 不符合内容寻址布局（未删除，人工确认）", len(result.UnexpectedKeys)))
		}
		if len(problems) > 0 {
			return fmt.Errorf("%s", joinProblems(problems))
		}
		return nil
	}
	return nil
}

func printOrphanResult(result *registry.OrphanScanResult, execute bool) {
	fmt.Printf("=== 孤儿对象扫描（%s，grace=%s，list-limit=%d，delete-limit=%d）===\n",
		modeLabel(execute), result.Grace, result.ListLimit, result.DeleteLimit)
	fmt.Printf("列举：blobs=%d manifests=%d 截断=%t\n", result.ListedBlobs, result.ListedManifests, result.ListTruncated)
	fmt.Printf("孤儿对象=%d（可删除=%d，已删除=%d，失败=%d）缺失对象=%d 缺 manifest 行=%d 缺 manifest 对象=%d 引用漂移=%d 缺引用行=%d\n",
		len(result.Orphans), countDeletable(result.Orphans), len(result.Deleted), len(result.Failed),
		len(result.MissingObjects), len(result.MissingManifests), len(result.ManifestObjectMissing),
		len(result.RefCountDrift), len(result.RefCountMissing))
	for _, orphan := range result.Orphans {
		fmt.Printf("ORPHAN %s size=%d deletable=%t %s\n", orphan.Key, orphan.Size, orphan.Deletable, orphan.Reason)
	}
	for _, key := range result.Deleted {
		fmt.Printf("REMOVED %s\n", key)
	}
	for _, key := range result.Failed {
		fmt.Printf("FAIL %s（对象删除失败，下次重试）\n", key)
	}
	for _, digest := range result.MissingObjects {
		fmt.Printf("MISSING_OBJECT %s\n", digest)
	}
	for _, digest := range result.MissingManifests {
		fmt.Printf("MISSING_MANIFEST_ROW %s\n", digest)
	}
	for _, digest := range result.ManifestObjectMissing {
		fmt.Printf("MISSING_MANIFEST_OBJECT %s\n", digest)
	}
	for _, diff := range result.RefCountDrift {
		fmt.Printf("REFCOUNT_DRIFT %s before=%d after=%d\n", diff.SHA256, diff.Before, diff.After)
	}
	for _, digest := range result.RefCountMissing {
		fmt.Printf("REFCOUNT_MISSING %s\n", digest)
	}
	for _, digest := range result.SkippedReferenced {
		fmt.Printf("SKIP_REFERENCED %s（仍被版本引用，未删除）\n", digest)
	}
	for _, key := range result.UnexpectedKeys {
		fmt.Printf("UNEXPECTED_KEY %s\n", key)
	}
	for _, warning := range result.Warnings {
		fmt.Printf("WARN %s\n", warning)
	}
}

func countDeletable(orphans []registry.OrphanObject) int {
	n := 0
	for _, orphan := range orphans {
		if orphan.Deletable {
			n++
		}
	}
	return n
}

func joinProblems(problems []string) string {
	out := ""
	for i, p := range problems {
		if i > 0 {
			out += "；"
		}
		out += p
	}
	return "孤儿扫描发现数据完整性问题：" + out
}

// newS3Lister 用与 storage.NewS3 相同的配置列举对象（ListObjectsV2，按前缀分页）。
// 返回 truncated=true 表示达到调用方 cap 或 S3 分页未完成即截断。
func newS3Lister(ctx context.Context, cfg *config.Config, cap int) (registry.ObjectLister, error) {
	if cap <= 0 {
		cap = 50000
	}
	region := cfg.S3Region
	if region == "" {
		region = "us-east-1"
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx,
		awsconfig.WithRegion(region),
		awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(cfg.S3AccessKey, cfg.S3SecretKey, "")),
	)
	if err != nil {
		return nil, fmt.Errorf("初始化 S3 列举配置失败: %w", err)
	}
	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		o.BaseEndpoint = awsString(cfg.S3Endpoint)
		o.UsePathStyle = true
	})
	return func(ctx context.Context, prefix string) ([]registry.ObjectInfo, bool, error) {
		paginator := s3.NewListObjectsV2Paginator(client, &s3.ListObjectsV2Input{
			Bucket:  awsString(cfg.S3Bucket),
			Prefix:  awsString(prefix),
			MaxKeys: awsInt32(1000),
		})
		var out []registry.ObjectInfo
		for paginator.HasMorePages() {
			page, err := paginator.NextPage(ctx)
			if err != nil {
				return nil, false, err
			}
			for _, obj := range page.Contents {
				out = append(out, registry.ObjectInfo{
					Key:          awsStringValue(obj.Key),
					Size:         awsInt64Value(obj.Size),
					LastModified: awsTimeValue(obj.LastModified),
				})
				if len(out) >= cap {
					return out, true, nil
				}
			}
		}
		return out, false, nil
	}, nil
}

func awsString(v string) *string { return &v }
func awsStringValue(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}
func awsInt32(v int32) *int32 { return &v }
func awsInt64Value(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}
func awsTimeValue(v *time.Time) time.Time {
	if v == nil {
		return time.Time{}
	}
	return *v
}

func modeLabel(execute bool) string {
	if execute {
		return "EXECUTE"
	}
	return "DRY-RUN"
}

func writeReport(path string, value any) error {
	body, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化结果失败: %w", err)
	}
	if err := os.WriteFile(path, body, 0o644); err != nil {
		return fmt.Errorf("写入 %s 失败: %w", path, err)
	}
	fmt.Printf("结果已写入 %s\n", path)
	return nil
}

// errNotImplemented 保留给未来对象存储后端；当前不会返回。
var _ = errors.New
