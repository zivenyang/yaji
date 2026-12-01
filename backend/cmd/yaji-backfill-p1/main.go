// yaji-backfill-p1 [LEGACY 一次性工具] 执行 P1-02 存量回填（docs/publish-model-redesign.md §4.12 / §7.2）。
// prerelease、kind/docSubtype、slug、旧对象存储迁移到 blobs、default/latest 指针。
//
// 仅用于 pre-P1 存量实例的一次性离线升级；P1 正常运行时不需要也不得自动调用
// （不进入 yajid 启动流程、make up/seed/run/verify）。本工具负责旧布局读取/迁移/清理，
// 与运行时无兼容回退。
//
// 默认 dry-run（只输出回填计划；注意命令仍会先执行 schema 迁移，回填数据/对象零写入）；
// 确认后加 -dry-run=false 执行。非 dry-run 且无失败项、无剩余未迁移版本时才会把 works.slug
// 收紧为 not null（0009 在仍有空 slug 时会跳过该收紧）。report.Failures 非空或 -limit 截断后
// 仍有剩余（未显式 -allow-partial）时命令以非零退出（R-01/P1-07）。
// -skip-storage 完全不连接对象存储（不 NewS3/EnsureBucket），未迁移版本会明确报告“不可发布”。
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
	skipStorage := flag.Bool("skip-storage", false, "只回填元数据：不连接对象存储，也不迁移旧对象（未迁移版本不可发布）")
	allowPartial := flag.Bool("allow-partial", false, "显式允许 -limit 截断后仍有剩余版本时以 0 退出（报告标记 partial，不得签发布完成）")
	cleanupOnly := flag.Bool("cleanup-only", false, "LEGACY：只重试旧 versions/<verId>/... 对象清理（回读校验+删除残留，幂等；仅一次性升级窗口使用）")
	limit := flag.Int("limit", 500, "单次存储迁移最多处理的版本数（1–5000）")
	reportPath := flag.String("report", "", "把回填摘要 JSON 写到指定路径（默认只打印 stdout）")
	flag.Parse()
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(logger, *dryRun, *skipStorage, *allowPartial, *cleanupOnly, *limit, *reportPath); err != nil {
		logger.Error("P1 回填失败", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger, dryRun, skipStorage, allowPartial, cleanupOnly bool, limit int, reportPath string) error {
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
	// 0008 建列、0009 可执行收紧、0010 存量归档转私/墓碑/manifest 触发器；迁移器幂等。
	if err := db.Migrate(ctx, store); err != nil {
		return fmt.Errorf("迁移数据库结构失败（0008/0009/0010）: %w", err)
	}
	// P1-15：-skip-storage 真正不依赖对象存储（不建 S3 客户端、不 EnsureBucket）。
	var blob storage.Store
	if !skipStorage {
		s3, err := storage.NewS3(ctx, cfg.S3Endpoint, cfg.S3AccessKey, cfg.S3SecretKey, cfg.S3Bucket, cfg.S3Region)
		if err != nil {
			return err
		}
		if err := s3.EnsureBucket(ctx); err != nil {
			return err
		}
		// R-03 CLI 负控：仅当显式设置 YAJI_BACKFILL_FAULT 时包装故障注入。
		blob = wrapBackfillFaults(s3)
	} else {
		fmt.Println("WARN -skip-storage：未连接对象存储；仍有未迁移版本时 Registry/下载不可用，不得签发布完成")
	}

	runner := migrate.New(store, blob, cfg, migrate.Options{DryRun: dryRun, SkipStorage: skipStorage, AllowPartial: allowPartial, CleanupOnly: cleanupOnly, Limit: limit})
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
	// P1-07：-limit 截断后仍有剩余且显式 allow-partial 时，报告 PARTIAL 并以 0 退出；
	// 不执行 schema 收紧（未完成不得签发布完成，重跑补齐后再收紧）。
	if report != nil && report.Storage.Remaining > 0 {
		if !allowPartial {
			return fmt.Errorf("%w: 仍有 %d 个版本未完成旧对象迁移（拒绝收紧 schema）", migrate.ErrIncomplete, report.Storage.Remaining)
		}
		fmt.Printf("PARTIAL：仍有 %d 个版本未完成旧对象迁移（-allow-partial 显式允许；未签发布完成，schema 未收紧）\n", report.Storage.Remaining)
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
		fmt.Printf("旧对象存储迁移：已跳过（-skip-storage）剩余未迁移=%d（Registry/下载不可用）\n", report.Storage.Remaining)
	} else {
		fmt.Printf("旧对象存储迁移：成功=%d 已校验=%d 删除旧对象=%d 失败=%d 剩余=%d 旧对象残留=%d 扫描版本=%d 游标=%s\n",
			report.Storage.Migrated, report.Storage.Verified, report.Storage.Deleted,
			report.Storage.Failed, report.Storage.Remaining, report.Storage.Residual,
			report.Storage.CleanupScanned, report.Storage.Cursor)
	}
	if len(report.LegacyArchivedPrivatized) > 0 {
		fmt.Printf("P0-03 存量归档转 private：%d 个 -> %v\n", len(report.LegacyArchivedPrivatized), report.LegacyArchivedPrivatized)
	}
	if report.CleanupOnly {
		fmt.Println("模式：cleanup-only（完成条件=回读字节校验+旧对象实际残留 0；残留不接受 -allow-partial）")
	}
	if report.AllowPartial && report.Storage.Remaining > 0 {
		fmt.Println("报告标记：PARTIAL（allowPartial=true）")
	}
	for _, warning := range report.Warnings {
		fmt.Printf("WARN %s\n", warning)
	}
	for _, failure := range report.Failures {
		fmt.Printf("FAIL %s\n", failure)
	}
}
