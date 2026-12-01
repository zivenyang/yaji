// yaji-backfill-p1 执行 P1-02 存量回填（docs/publish-model-redesign.md §4.12 / §7.2）：
// prerelease、kind/docSubtype、slug、旧对象存储迁移到 blobs、default/latest 指针。
//
// 默认 dry-run（只输出回填计划；注意命令仍会先执行 0008/0009 schema 迁移，回填数据/对象零写入）；
// 确认后加 -dry-run=false 执行。非 dry-run 且无失败项时才会把 works.slug 收紧为 not null
// （0009 在仍有空 slug 时会跳过该收紧）。report.Failures 非空时命令以非零退出（R-01）。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"

	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/migrate"
	"yaji/internal/storage"
)

func main() {
	dryRun := flag.Bool("dry-run", true, "只输出回填计划（仍会先执行 0008/0009 迁移；回填数据/对象零写入）；执行时传 -dry-run=false")
	skipStorage := flag.Bool("skip-storage", false, "只回填元数据，不迁移旧对象存储")
	limit := flag.Int("limit", 500, "单次存储迁移最多处理的版本数（1–5000）")
	reportPath := flag.String("report", "", "把回填摘要 JSON 写到指定路径（默认只打印 stdout）")
	flag.Parse()
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(logger, *dryRun, *skipStorage, *limit, *reportPath); err != nil {
		logger.Error("P1 回填失败", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger, dryRun, skipStorage bool, limit int, reportPath string) error {
	if limit < 1 || limit > 5000 {
		return fmt.Errorf("limit 必须在 1–5000 之间")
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
	// 0008 建列、0009 做可执行的收紧；迁移器幂等，重复运行安全。
	if err := db.Migrate(ctx, store); err != nil {
		return fmt.Errorf("迁移数据库结构失败（0008/0009）: %w", err)
	}
	blob, err := storage.NewS3(ctx, cfg.S3Endpoint, cfg.S3AccessKey, cfg.S3SecretKey, cfg.S3Bucket, cfg.S3Region)
	if err != nil {
		return err
	}
	if err := blob.EnsureBucket(ctx); err != nil {
		return err
	}

	runner := migrate.New(store, blob, cfg, migrate.Options{DryRun: dryRun, SkipStorage: skipStorage, Limit: limit})
	runErr := runner.Run(ctx)
	report := runner.Report()
	if report != nil {
		printSummary(report)
		if reportPath != "" {
			body, jerr := json.MarshalIndent(report, "", "  ")
			if jerr != nil {
				return fmt.Errorf("序列化回填摘要失败: %w", jerr)
			}
			if werr := os.WriteFile(reportPath, body, 0o644); werr != nil {
				return fmt.Errorf("写入回填摘要 %s 失败: %w", reportPath, werr)
			}
			fmt.Printf("回填摘要已写入 %s\n", reportPath)
		}
	}
	if runErr != nil {
		return runErr
	}
	// R-01：单个版本存储迁移失败只进入 report.Failures（不阻断其它版本），命令必须非零退出，
	// 且不得继续 TightenSchema 伪装成功。
	if err := migrate.CheckComplete(report); err != nil {
		return err
	}
	if dryRun {
		return nil
	}
	// 回填完成后收紧 slug：0009 在仍有空 slug 时会跳过，命令负责最终 not null。
	if err := migrate.TightenSchema(ctx, store); err != nil {
		return err
	}
	fmt.Println("schema 已收紧：works.slug NOT NULL")
	return nil
}

func printSummary(report *migrate.Report) {
	mode := "APPLY"
	if report.DryRun {
		mode = "DRY-RUN"
	}
	fmt.Printf("=== P1 回填摘要（%s）===\n", mode)
	fmt.Printf("prerelease 变更=%d kind 变更=%d docSubtype 变更=%d\n",
		report.Metadata.Prerelease.Changed, report.Metadata.Kinds.Changed, report.Metadata.DocSubtype.Changed)
	fmt.Printf("slug 赋值=%d（生成=%d 归一=%d 锁时间=%d）剩余空 slug=%d\n",
		report.Metadata.Slugs.Assigned, report.Metadata.Slugs.Generated,
		report.Metadata.Slugs.Normalized, report.Metadata.Slugs.Locked, report.Metadata.NullSlugsRemaining)
	fmt.Printf("default/latest 指针更新=%d（清空=%d）\n",
		report.Metadata.Pointers.Updated, report.Metadata.Pointers.Cleared)
	if report.Storage.Skipped {
		fmt.Println("旧对象存储迁移：已跳过（-skip-storage）")
	} else {
		fmt.Printf("旧对象存储迁移：成功=%d 失败=%d\n", report.Storage.Migrated, report.Storage.Failed)
	}
	for _, warning := range report.Warnings {
		fmt.Printf("WARN %s\n", warning)
	}
	for _, failure := range report.Failures {
		fmt.Printf("FAIL %s\n", failure)
	}
}
