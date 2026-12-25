// yajid 是雅集主站、API、OAuth、MCP 与独立预览站的入口。
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"yaji/internal/app"
	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/notifications"

	"yaji/internal/platform"
	"yaji/internal/preview"
	"yaji/internal/seed"
	"yaji/internal/stats"
	"yaji/internal/storage"
)

func main() {
	// 日志格式/级别由 YAJI_LOG_FORMAT / YAJI_LOG_LEVEL 决定（public 默认 JSON）；
	// 配置加载失败时也使用可用日志器，不打印配置值/秘密。
	cfg, loadErr := config.Load()
	logger := cfg.NewLogger()
	if loadErr != nil {
		logger.Error("启动失败", "error", loadErr)
		os.Exit(1)
	}
	for _, warning := range cfg.Warnings {
		logger.Warn("启动安全警告", "warning", warning)
	}
	if err := run(cfg, logger); err != nil {
		logger.Error("启动失败", "error", err)
		os.Exit(1)
	}
}

func run(cfg *config.Config, logger *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := cfg.ConfigurePlatform(); err != nil {
		return err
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
	if cfg.DevSeed {
		logger.Warn("YAJI_DEV_SEED=true：写入开发样例（仅本地开发）")
		sum, err := seed.Run(ctx, cfg, store, blob)
		if err != nil {
			return fmt.Errorf("开发样例写入失败: %w", err)
		}
		logger.Info("开发样例已就绪", "usersCreated", sum.UsersCreated, "worksCreated", sum.WorksCreated,
			"versionsCreated", sum.VersionsCreated, "skipped", sum.Skipped)
	}

	// 生产与集成共用同一公开入口装配（/mcp、/oauth、/.well-known、/api）。
	application := app.Build(cfg, store, blob, logger)
	if err := application.API.Auth.SyncSources(ctx); err != nil {
		return err
	}

	if err := application.API.Auth.StartWriters(ctx); err != nil {
		return err
	}
	// P3 统计 worker：默认随主站启动；失败只写 analytics_job_state/日志，不阻断主业务。
	analyticsWorker := &stats.Worker{
		Store: store, Logger: logger,
		Config: stats.WorkerConfig{
			Enabled:         cfg.AnalyticsEnabled,
			Interval:        cfg.AnalyticsInterval,
			CleanupInterval: cfg.AnalyticsCleanupInterval,
			Options: stats.Options{
				LookbackDays:             cfg.AnalyticsLookbackDays,
				EventRetentionDays:       cfg.AnalyticsEventRetentionDays,
				AggregateRetentionMonths: cfg.AnalyticsAggregateRetentionMonth,
			},
		},
	}
	analyticsWorker.Start(ctx)
	// 事务性通知待投递：Issue resolve 等在业务事务内登记，后台按退避重试。
	go notifications.DispatchEvery(ctx, store, 5*time.Second)
	// 清退超过短租约的上传完成冻结代次（进程未重启但完成处理者已消失）。
	go application.API.ReleaseCompletionClaimsEvery(ctx, 30*time.Second)
	// 无前台请求时也推进上传生命周期：暂存对象持久认领/复扫、过期授权与终态回执清理。
	go application.API.RunUploadLifecycleEvery(ctx, 30*time.Second)

	// 主站全局安全响应头覆盖 /api、/healthz、/mcp、/oauth 与 SPA；
	// nginx 直接提供的 SPA HTML 需在 nginx 层重复配置（docs/security-baseline.md）。
	mainHTTP := &http.Server{
		Addr:              cfg.Addr,
		Handler:           application.Root,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	pvSrv := preview.New(cfg, store, blob)
	previewHTTP := &http.Server{
		Addr:              cfg.PreviewAddr,
		Handler:           pvSrv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	errCh := make(chan error, 3+len(cfg.Providers)+len(cfg.Writers))
	var servers []*http.Server
	serveInternal := func(addr string, handler http.Handler, tc *tls.Config) {
		internal := &http.Server{Addr: addr, Handler: handler, TLSConfig: tc, ReadTimeout: 3 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
		servers = append(servers, internal)
		go func() {
			if err := internal.ListenAndServeTLS("", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- err
			}
		}()
	}
	svc := application.API.Auth
	if writer := cfg.Writers[platform.GatewayID]; writer != nil {
		serveInternal(os.Getenv("YAJI_INTERNAL_ADDR"), application.API.ReviewInternal(writer), writer.ServerTLS)
	} else if cfg.Platform != nil {
		serveInternal(os.Getenv("YAJI_INTERNAL_ADDR"), http.HandlerFunc(svc.Internal), cfg.Platform.ServerTLS)
	}
	for _, p := range cfg.Providers {
		if p.Direct != nil {
			serveInternal(p.Direct.Addr, svc.DirectEvents(p), p.ServerTLS)
			go svc.ReconcileDirect(ctx, p)
		}
	}
	for _, writer := range cfg.Writers {
		if writer.Direct() {
			serveInternal(writer.Listen, application.API.ReviewInternal(writer), writer.ServerTLS)
			go svc.ReconcileWrites(ctx, writer)
		}
	}
	for _, st := range cfg.M5 {
		// A private listener failure must not take down unrelated sources.
		// SyncSources has already cleared this stream's readiness.
		ln, err := net.Listen("tcp", st.Listen)
		if err != nil {
			st.Offline.Store(true)
			logger.Error("M5 监听不可用，已隔离该来源", "stream", st.ID)
			continue
		}
		srv := &http.Server{Handler: svc.M5Internal(st), TLSConfig: st.ServerTLS, ReadTimeout: 3 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
		servers = append(servers, srv)
		streamCtx, cancel := context.WithCancel(ctx)
		go svc.ReconcileM5(streamCtx, st)
		go func() {
			defer cancel()
			if err := srv.ServeTLS(ln, "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
				st.Offline.Store(true)
				cancel()
				_, _ = store.Exec(ctx, `update m5_streams set checked_at=null where stream=$1`, st.ID)
				logger.Error("M5 监听中断，已隔离该来源", "stream", st.ID)
			}
		}()
	}
	go svc.Reconcile(ctx)
	go func() {
		logger.Info("雅集主站已启动", "addr", cfg.Addr, "instance", cfg.InstanceID, "mode", cfg.Mode,
			"previewEnabled", cfg.PreviewEnabled, "webDist", cfg.WebDist)
		if err := mainHTTP.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("主站监听失败: %w", err)
		}
	}()
	go func() {
		logger.Info("预览站已启动", "addr", cfg.PreviewAddr, "baseUrl", cfg.PreviewBaseURL, "enabled", cfg.PreviewEnabled)
		if err := previewHTTP.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("预览站监听失败: %w", err)
		}
	}()

	select {
	case <-ctx.Done():
		logger.Info("收到退出信号，准备关闭")
	case err := <-errCh:
		stop()
		if err != nil {
			return err
		}
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, srv := range servers {
		_ = srv.Shutdown(shutdownCtx)
	}
	_ = mainHTTP.Shutdown(shutdownCtx)
	_ = previewHTTP.Shutdown(shutdownCtx)
	return nil
}
