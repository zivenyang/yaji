package stats

import (
	"context"
	"log/slog"
	"time"

	"yaji/internal/db"
)

// WorkerConfig 是后台聚合/清理循环的配置（来自环境变量，见 internal/config）。
type WorkerConfig struct {
	Enabled         bool
	Interval        time.Duration
	CleanupInterval time.Duration
	Options         Options
}

func (c WorkerConfig) normalized() WorkerConfig {
	if c.Interval <= 0 {
		c.Interval = 5 * time.Minute
	}
	if c.CleanupInterval <= 0 {
		c.CleanupInterval = 24 * time.Hour
	}
	c.Options = c.Options.normalized()
	return c
}

// Worker 周期性运行日聚合与留存清理。单实例互斥由 advisory lock 保证；
// 任何失败只记日志/作业状态，不 panic、不影响 HTTP 主业务。
type Worker struct {
	Store  *db.Store
	Logger *slog.Logger
	Config WorkerConfig
}

// Start 启动后台循环；ctx 取消后退出。禁用时立即返回。
func (w *Worker) Start(ctx context.Context) {
	if w == nil || w.Store == nil || !w.Config.Enabled {
		return
	}
	cfg := w.Config.normalized()
	logger := w.Logger
	if logger == nil {
		logger = slog.Default()
	}
	go func() {
		logger.Info("统计聚合 worker 启动", "interval", cfg.Interval,
			"cleanupInterval", cfg.CleanupInterval, "lookbackDays", cfg.Options.LookbackDays,
			"eventRetentionDays", cfg.Options.EventRetentionDays,
			"aggregateRetentionMonths", cfg.Options.AggregateRetentionMonths)
		w.runAggregate(ctx, logger, cfg)
		aggTicker := time.NewTicker(cfg.Interval)
		cleanTicker := time.NewTicker(cfg.CleanupInterval)
		defer aggTicker.Stop()
		defer cleanTicker.Stop()
		for {
			select {
			case <-ctx.Done():
				logger.Info("统计聚合 worker 退出")
				return
			case <-aggTicker.C:
				w.runAggregate(ctx, logger, cfg)
			case <-cleanTicker.C:
				w.runCleanup(ctx, logger, cfg)
			}
		}
	}()
}

func (w *Worker) runAggregate(ctx context.Context, logger *slog.Logger, cfg WorkerConfig) {
	runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	res, err := Aggregate(runCtx, w.Store, time.Now().UTC(), cfg.Options)
	if err != nil {
		logger.Warn("统计日聚合失败（已忽略，不影响主业务）", "error", err)
		RecordError(context.Background(), w.Store, "aggregate", err)
		return
	}
	if res.Skipped {
		logger.Debug("统计日聚合已由其他实例执行，跳过本轮")
		return
	}
	logger.Info("统计日聚合完成", "startDay", dayString(res.StartDay), "endDay", dayString(res.EndDay),
		"workRows", res.WorkRows, "versionRows", res.VersionRows, "referrerRows", res.ReferrerRows,
		"reconciled", res.ReconciledWorks, "reconcileSkipped", res.ReconcileSkipped)
	if res.ReconcileError != "" {
		logger.Warn("统计计数对账失败（日聚合已提交）", "error", res.ReconcileError)
	}
}

func (w *Worker) runCleanup(ctx context.Context, logger *slog.Logger, cfg WorkerConfig) {
	runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	res, err := Cleanup(runCtx, w.Store, time.Now().UTC(), cfg.Options, false)
	if err != nil {
		logger.Warn("统计留存清理失败（已忽略，不影响主业务）", "error", err)
		RecordError(context.Background(), w.Store, "cleanup", err)
		return
	}
	if res.Skipped {
		logger.Debug("统计清理已由其他实例执行，跳过本轮")
		return
	}
	logger.Info("统计留存清理完成", "eventsDeleted", res.EventsDeleted, "seenDeleted", res.SeenDeleted,
		"workDailyRows", res.WorkDailyRows, "versionRows", res.VersionRows,
		"referrerRows", res.ReferrerRows, "baselineWorks", res.BaselineWorks)
}

// Status 汇总聚合/清理状态，供 admin 健康检查读取。
type Status struct {
	Aggregate AggregateState `json:"aggregate"`
	Cleanup   AggregateState `json:"cleanup"`
}

// LoadStatus 读取两个作业的状态；缺表/缺行时返回 idle，不报错。
func LoadStatus(ctx context.Context, q db.Queryer) (Status, error) {
	var st Status
	var err error
	if st.Aggregate, err = LoadState(ctx, q, "aggregate"); err != nil {
		return st, err
	}
	if st.Cleanup, err = LoadState(ctx, q, "cleanup"); err != nil {
		return st, err
	}
	return st, nil
}
