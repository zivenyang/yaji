// yaji-analytics-cleanup 清理超过保留期的原始事件与去重表（P1-12）。
//
// 设计依据：publish-model-redesign.md §3.8.2「原始事件 30 天；去重表按天清理」。
// 只删除 analytics_events 与 analytics_seen，不触碰作品累计计数（view_count/install_count）。
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	"yaji/internal/analytics"
	"yaji/internal/config"
	"yaji/internal/db"
)

func main() {
	retention := flag.Duration("retention", 30*24*time.Hour, "原始事件/去重表保留期（默认 30 天）")
	flag.Parse()
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg, err := config.Load()
	if err != nil {
		logger.Error("读取配置失败", "error", err)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	store, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("连接 PostgreSQL 失败", "error", err)
		os.Exit(1)
	}
	defer store.Close()
	// 旧命令禁止在已迁移到 P3 的库上运行：它只删 raw/seen，不维护 P3 baseline raw 覆盖/水位。
	var p3 bool
	if err := store.QueryRow(ctx, `select to_regclass('analytics_job_state') is not null`).Scan(&p3); err != nil {
		logger.Error("检查 P3 schema 失败", "error", err)
		os.Exit(1)
	}
	if p3 {
		logger.Error("检测到 P3 schema：旧 yaji-analytics-cleanup 已禁用，请使用 yaji-analytics -mode cleanup（先 -dry-run）")
		os.Exit(2)
	}
	// P3 起推荐 `yaji-analytics -mode cleanup`：它在 worker 聚合后清理，只删已聚合日期的
	// 原始事件，并处理 24 个月日聚合/baseline；本命令保留为 P1 原始事件清理工具，
	// 不要在 worker 长期停机的实例上单独运行，以免先删掉尚未聚合的事件。
	logger.Warn("yaji-analytics-cleanup 仅清理原始事件/去重表；P3 生产请使用 yaji-analytics -mode cleanup（dry-run 可先演练）")
	res, err := analytics.Cleanup(ctx, store.Pool, time.Now().UTC(), *retention)
	if err != nil {
		logger.Error("清理统计事件失败", "error", err)
		os.Exit(1)
	}
	fmt.Printf("统计清理完成：cutoff=%s 删除事件=%d 删除去重行=%d\n",
		res.Cutoff.Format(time.RFC3339), res.EventsDeleted, res.SeenDeleted)
}
