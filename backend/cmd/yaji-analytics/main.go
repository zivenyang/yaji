// yaji-analytics 手动执行 P3 运营统计的聚合、清理与对账演练。
//
// 生产默认由 yajid 内的 stats.Worker 周期执行；本命令用于：
//   - 首次上线/回填后手动触发；
//   - 运维演练：空表、重复运行、迟到事件、30 天清理、24 个月边界；
//   - dry-run 观察将删除/迁移的数量（不写库）。
//
// 示例：
//
//	go run ./cmd/yaji-analytics -mode aggregate -lookback-days 7
//	go run ./cmd/yaji-analytics -mode cleanup -dry-run
//	go run ./cmd/yaji-analytics -mode all -now 2026-12-02T00:00:00Z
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

	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/stats"
)

func main() {
	mode := flag.String("mode", "all", "执行模式：aggregate|cleanup|all")
	dryRun := flag.Bool("dry-run", false, "清理 dry-run：只统计不删除（aggregate 忽略）")
	nowRaw := flag.String("now", "", "模拟当前时间（RFC3339，测试/演练用；空=当前 UTC）")
	lookback := flag.Int("lookback-days", 0, "覆盖最近重算天数（0=配置）")
	eventRetention := flag.Int("event-retention-days", 0, "覆盖原始事件保留天数（0=配置）")
	aggregateRetention := flag.Int("aggregate-retention-months", 0, "覆盖日聚合保留月数（0=配置）")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg, err := config.Load()
	if err != nil {
		logger.Error("读取配置失败", "error", err)
		os.Exit(1)
	}
	now := time.Now().UTC()
	if *nowRaw != "" {
		parsed, perr := time.Parse(time.RFC3339, *nowRaw)
		if perr != nil {
			logger.Error("-now 必须是 RFC3339 时间", "error", perr)
			os.Exit(2)
		}
		now = parsed.UTC()
	}
	if *dryRun && *mode != "cleanup" {
		logger.Error("-dry-run 只允许 -mode cleanup（dry-run 不得执行迁移/聚合）")
		os.Exit(2)
	}
	opts := stats.Options{
		LookbackDays:             cfg.AnalyticsLookbackDays,
		EventRetentionDays:       cfg.AnalyticsEventRetentionDays,
		AggregateRetentionMonths: cfg.AnalyticsAggregateRetentionMonth,
	}
	if *lookback > 0 {
		opts.LookbackDays = *lookback
	}
	if *eventRetention > 0 {
		opts.EventRetentionDays = *eventRetention
	}
	if *aggregateRetention > 0 {
		opts.AggregateRetentionMonths = *aggregateRetention
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	store, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("连接 PostgreSQL 失败", "error", err)
		os.Exit(1)
	}
	defer store.Close()
	if *dryRun {
		// 只读演练：不迁移、不写状态；schema 未就绪时明确失败。
		var ok bool
		if err := store.QueryRow(ctx, `select to_regclass('work_stats_daily') is not null`).Scan(&ok); err != nil || !ok {
			logger.Error("dry-run 需要已迁移的 P3 schema（work_stats_daily 不存在）；先由 yajid 完成迁移", "error", err)
			os.Exit(2)
		}
	} else if err := db.Migrate(ctx, store); err != nil {
		logger.Error("执行迁移失败", "error", err)
		os.Exit(1)
	}

	switch *mode {
	case "aggregate":
		if aerr := runAggregate(ctx, store, now, opts); aerr != nil {
			os.Exit(1)
		}
	case "cleanup":
		if cerr := runCleanup(ctx, store, now, opts, *dryRun, logger); cerr != nil {
			os.Exit(1)
		}
	case "all":
		if aerr := runAggregate(ctx, store, now, opts); aerr != nil {
			os.Exit(1)
		}
		if cerr := runCleanup(ctx, store, now, opts, *dryRun, logger); cerr != nil {
			os.Exit(1)
		}
	default:
		logger.Error("未知 -mode", "mode", *mode, "allowed", "aggregate|cleanup|all")
		os.Exit(2)
	}
}

func runAggregate(ctx context.Context, store *db.Store, now time.Time, opts stats.Options) error {
	res, err := stats.Aggregate(ctx, store, now, opts)
	if err != nil {
		stats.RecordError(ctx, store, "aggregate", err)
		return err
	}
	printJSON("aggregate", res)
	if res.ReconcileError != "" {
		return fmt.Errorf("计数对账失败（日聚合已提交）: %w", errors.New(res.ReconcileError))
	}
	return nil
}

func runCleanup(ctx context.Context, store *db.Store, now time.Time, opts stats.Options, dryRun bool, logger *slog.Logger) error {
	res, err := stats.Cleanup(ctx, store, now, opts, dryRun)
	if err != nil {
		// dry-run 是只读演练：失败只返回错误，不写 job 错误状态。
		if !dryRun {
			stats.RecordError(ctx, store, "cleanup", err)
		}
		return err
	}
	printJSON("cleanup", res)
	if dryRun {
		logger.Info("清理 dry-run：未删除任何数据")
	}
	return nil
}

func printJSON(label string, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		fmt.Printf("%s: %+v\n", label, v)
		return
	}
	fmt.Printf("%s: %s\n", label, data)
}
