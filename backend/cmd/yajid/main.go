// yajid 是雅集主站、API、OAuth、MCP 与独立预览站的入口。
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"yaji/internal/api"
	"yaji/internal/auth"
	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/mcp"
	"yaji/internal/oauth"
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

	apiSrv := api.New(cfg, store, blob)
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
	oauthSrv := oauth.New(cfg, store)
	if apiSrv.LDAP != nil {
		// 授权页提供目录账号登录；与主站登录共用同一套开户/禁用规则。
		oauthSrv.SetDirectoryLogin(apiSrv.DirectoryLogin)
	}
	var mcpLimiter *httpx.RateLimiter
	if cfg.RateLimitEnabled {
		mcpLimiter = httpx.NewRateLimiter(cfg.RateLimitMCPPerMin)
	}
	mcpHandler := &mcp.Handler{
		Backend:     apiSrv,
		Origin:      cfg.PublicOrigin,
		Logger:      logger,
		RateLimiter: mcpLimiter,
		Authenticate: func(r *http.Request) (*auth.Actor, *httpx.APIError) {
			actor, ae := apiSrv.Auth.Resolve(r)
			if ae != nil {
				return nil, ae
			}
			if actor == nil {
				return nil, httpx.Err(http.StatusUnauthorized, "invalid_token", "缺少或无法验证的 Bearer 访问令牌")
			}
			return actor, nil
		},
	}
	root := http.NewServeMux()
	root.Handle("/mcp", api.MCPRequestRateLimit(cfg, mcpHandler))
	root.Handle("/oauth/", oauthSrv.Handler())
	root.Handle("/.well-known/oauth-authorization-server", oauthSrv.Handler())
	root.Handle("/.well-known/oauth-protected-resource", oauthSrv.Handler())
	root.Handle("/", apiSrv.Handler())

	// 主站全局安全响应头覆盖 /api、/healthz、/mcp、/oauth 与 SPA；
	// nginx 直接提供的 SPA HTML 需在 nginx 层重复配置（docs/security-baseline.md）。
	mainHTTP := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.SecurityHeaders(cfg, root),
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
	errCh := make(chan error, 2)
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
			logger.Error("服务监听错误", "error", err)
		}
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = mainHTTP.Shutdown(shutdownCtx)
	_ = previewHTTP.Shutdown(shutdownCtx)
	return nil
}
