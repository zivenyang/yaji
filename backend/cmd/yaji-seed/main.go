// yaji-seed 幂等写入开发样例；生产模式拒绝执行，避免误写演示账号。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"

	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/seed"
	"yaji/internal/storage"
)

func main() {
	fixture := flag.String("agent-acceptance", "", "seed an isolated claude or codex test workspace")
	flag.Parse()
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(*fixture); err != nil {
		logger.Error("seed 失败", "error", err)
		os.Exit(1)
	}
}

func run(fixture string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if cfg.Mode == "public" {
		return errors.New("YAJI_MODE=public 时拒绝写入开发样例；开发样例仅用于 intranet 本地环境")
	}
	ctx := context.Background()
	if fixture != "" {
		return seed.AgentAcceptance(ctx, cfg, fixture)
	}
	store, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer store.Close()
	if err := db.Migrate(ctx, store); err != nil {
		return err
	}
	blob, err := storage.NewS3(ctx, cfg.S3Endpoint, cfg.S3AccessKey, cfg.S3SecretKey, cfg.S3Bucket, cfg.S3Region)
	if err != nil {
		return err
	}
	if err := blob.EnsureBucket(ctx); err != nil {
		return err
	}
	sum, err := seed.Run(ctx, cfg, store, blob)
	if err != nil {
		return err
	}
	fmt.Printf("开发样例写入完成：用户新增 %d，作品新增 %d，版本新增 %d，跳过 %d\n",
		sum.UsersCreated, sum.WorksCreated, sum.VersionsCreated, sum.Skipped)
	fmt.Println("账号：linjian / mingjing / admin；密码来自 YAJI_DEV_PASSWORD（默认仅开发 yaji-dev-only，不在此打印）。")
	fmt.Println("注意：seed 使用真实字节上传 RustFS 并计算摘要；重复执行幂等，不会覆盖已存在版本。")
	return nil
}
