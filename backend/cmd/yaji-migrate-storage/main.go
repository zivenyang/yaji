// yaji-migrate-storage [LEGACY 一次性工具] 把旧 versions/<verId>/... 对象迁移为内容寻址 blobs。
//
// 仅用于 pre-P1 存量实例的一次性离线升级；P1 正常运行时不读取旧布局、不调用本命令。
// 不得进入 yajid 启动流程、make up/seed/run/verify 或任何自动迁移；升级窗口结束即可不再使用。
//
// 行为：读取旧文件对象 → 生成确定性 tarball + manifest → 写 blobs 并回填
// work_versions.dist_*/manifest_sha256 → 删除旧对象前缀。
// 默认 dry-run（只打印计划，不写库、不写/删对象）；确认后加 -dry-run=false 执行。
//
// 完整存量回填（slug/拼音、default/latest 指针、kind/docSubtype、法务快照）由
// backend/cmd/yaji-backfill-p1（task-13）组装；本命令只负责存储布局迁移。
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"

	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/registry"
	"yaji/internal/storage"
)

func main() {
	dryRun := flag.Bool("dry-run", true, "只打印迁移计划，不写数据库/对象；执行时传 -dry-run=false")
	limit := flag.Int("limit", 200, "单次最多处理的版本数（1–1000）")
	only := flag.String("version", "", "只迁移指定版本 ID")
	flag.Parse()
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(logger, *dryRun, *limit, *only); err != nil {
		logger.Error("存储迁移失败", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger, dryRun bool, limit int, only string) error {
	if limit < 1 || limit > 1000 {
		return fmt.Errorf("limit 必须在 1–1000 之间")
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
	// 存储迁移依赖 0008 之后的表结构（dist_* 与 blobs）；重复执行迁移是幂等的。
	if err := db.Migrate(ctx, store); err != nil {
		return fmt.Errorf("迁移数据库结构失败: %w", err)
	}
	blob, err := storage.NewS3(ctx, cfg.S3Endpoint, cfg.S3AccessKey, cfg.S3SecretKey, cfg.S3Bucket, cfg.S3Region)
	if err != nil {
		return err
	}
	if err := blob.EnsureBucket(ctx); err != nil {
		return err
	}
	svc := registry.New(cfg, store, blob)

	versionIDs, err := pendingVersionIDs(ctx, store, only, limit)
	if err != nil {
		return err
	}
	if len(versionIDs) == 0 {
		fmt.Println("没有待迁移版本（dist_sha256/manifest_sha256 均已就绪）")
		return nil
	}
	if dryRun {
		fmt.Printf("DRY-RUN：将处理 %d 个版本，不写数据库/对象\n", len(versionIDs))
	}
	failures := 0
	for _, versionID := range versionIDs {
		report, err := svc.MigrateLegacyVersion(ctx, versionID, dryRun)
		if err != nil {
			failures++
			fmt.Printf("FAIL  version=%s error=%v\n", versionID, err)
			continue
		}
		status := "OK   "
		if dryRun {
			status = "PLAN "
		}
		fmt.Printf("%s version=%s work=%s files=%d dist=%s size=%d manifest=%s format=%s\n",
			status, report.VersionID, report.WorkID, report.FileCount,
			report.DistSHA256, report.DistSize, report.ManifestSHA256, report.DistFormat)
		if !dryRun && len(report.LegacyKeys) > 0 {
			fmt.Printf("     已删除旧对象 %d 个（versions/%s/...）\n", len(report.LegacyKeys), report.VersionID)
		}
		for _, warning := range report.Warnings {
			fmt.Printf("     WARN %s\n", warning)
		}
	}
	fmt.Printf("汇总：total=%d failures=%d dryRun=%v\n", len(versionIDs), failures, dryRun)
	if failures > 0 {
		return fmt.Errorf("有 %d 个版本迁移失败，详见上方 FAIL 行（未静默跳过）", failures)
	}
	return nil
}

// pendingVersionIDs 返回尚未生成确定性分发产物的版本 ID（按创建时间升序）。
func pendingVersionIDs(ctx context.Context, store *db.Store, only string, limit int) ([]string, error) {
	if only != "" {
		return []string{only}, nil
	}
	rows, err := store.Query(ctx, `select id from work_versions
		where dist_sha256 is null or manifest_sha256 is null
		order by created_at asc, id asc limit $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("查询待迁移版本失败: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
