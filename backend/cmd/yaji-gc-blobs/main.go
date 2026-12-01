// yaji-gc-blobs 是 P1 可执行的对象存储 GC / 引用计数对账命令。
//
// 安全护栏：
//   - 默认 dry-run（只列候选/差异，不写库、不删对象）；必须显式 -execute 才执行；
//   - 执行 GC 时持有 PostgreSQL advisory lock（同一时间只允许一个 GC），并在事务内
//     按 created_at 顺序 `for update skip locked` 锁定候选行：并发写入的 +1 引用会先锁行，
//     GC 看到 ref_count>0 即跳过；对象删除失败保留 blobs 行待下次重试（R-11）；
//   - 执行且 -older-than < 1h 需额外 -force，避免误删刚归零的对象；
//   - -mode reconcile 按 work_versions 实际引用（dist/manifest/files 出现次数）重算 ref_count，
//     被引用但 blobs 表缺行会报 Missing 并非零退出。
//
// 用法：
//
//	go run ./cmd/yaji-gc-blobs                      # GC dry-run（默认）
//	go run ./cmd/yaji-gc-blobs -execute             # 执行 GC（默认保留期 24h）
//	go run ./cmd/yaji-gc-blobs -mode reconcile      # 对账 dry-run
//	go run ./cmd/yaji-gc-blobs -mode reconcile -execute
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/registry"
	"yaji/internal/storage"
)

func main() {
	execute := flag.Bool("execute", false, "真正执行（默认 dry-run）；GC 会删除对象与 blobs 行，对账会写 ref_count")
	mode := flag.String("mode", "gc", "gc=清理 ref_count<=0 且超保留期对象；reconcile=按版本引用重算 ref_count")
	olderThan := flag.Duration("older-than", registry.DefaultGCGrace, "GC 保留期：ref_count 归零后超过该时长才清理（默认 24h）")
	limit := flag.Int("limit", 200, "单次 GC 最多处理的 blob 数（1–1000）")
	force := flag.Bool("force", false, "允许 -older-than < 1h 的危险组合")
	reportPath := flag.String("report", "", "把结果 JSON 写到指定路径")
	flag.Parse()
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(logger, *mode, *execute, *olderThan, *limit, *force, *reportPath); err != nil {
		logger.Error("blob GC/对账失败", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger, mode string, execute bool, olderThan time.Duration, limit int, force bool, reportPath string) error {
	if mode != "gc" && mode != "reconcile" {
		return fmt.Errorf("mode 必须是 gc 或 reconcile")
	}
	if limit < 1 || limit > 1000 {
		return fmt.Errorf("limit 必须在 1–1000 之间")
	}
	if olderThan < 0 {
		return fmt.Errorf("older-than 不能为负")
	}
	if execute && olderThan < time.Hour && !force {
		return fmt.Errorf("拒绝执行：-older-than %s < 1h 需要 -force（避免误删刚归零对象）", olderThan)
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

	// dry-run 不需要对象存储；只有执行 GC 才连接 S3。
	var blobStore storage.Store
	if execute && mode == "gc" {
		s3, err := storage.NewS3(ctx, cfg.S3Endpoint, cfg.S3AccessKey, cfg.S3SecretKey, cfg.S3Bucket, cfg.S3Region)
		if err != nil {
			return err
		}
		if err := s3.EnsureBucket(ctx); err != nil {
			return err
		}
		blobStore = s3
	}
	blobs := registry.NewBlobs(blobStore, store)

	switch mode {
	case "gc":
		result, err := blobs.GCRun(ctx, !execute, olderThan, limit)
		if err != nil {
			return err
		}
		fmt.Printf("=== blob GC（%s，older-than=%s，limit=%d）===\n", modeLabel(execute), olderThan, limit)
		fmt.Printf("候选=%d 已删除=%d 失败=%d\n", len(result.Candidates), len(result.Removed), len(result.Failed))
		for _, digest := range result.Candidates {
			fmt.Printf("CANDIDATE %s\n", digest)
		}
		for _, digest := range result.Removed {
			fmt.Printf("REMOVED %s\n", digest)
		}
		for _, digest := range result.Failed {
			fmt.Printf("FAIL %s（对象删除失败，blobs 行已保留待重试）\n", digest)
		}
		if reportPath != "" {
			if err := writeReport(reportPath, result); err != nil {
				return err
			}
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
	}
	return nil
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
