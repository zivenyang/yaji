// yaji-mirror 是雅集只读 Registry 镜像服务（P2 §7）：
// proxy 模式按请求回源缓存；sync 模式按 catalog 增量同步，可离线读。
//
// 只复制公开包 Registry 数据（packument/manifest/dist/files），不复制数据库、
// 用户、社交、统计、审计或私有内容；不转发访客 Cookie/Authorization，不记录访客身份。
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"yaji/internal/mirror"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(logger); err != nil {
		logger.Error("yaji-mirror 启动失败", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := mirror.ConfigFromEnv()
	if err != nil {
		return err
	}
	srv, err := mirror.NewServer(cfg, logger)
	if err != nil {
		return err
	}
	defer func() { _ = srv.Close() }()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// sync 模式：先做一轮有界启动同步，失败不阻断 HTTP 就绪（离线镜像以已有缓存提供服务）。
	// catalog 游标按页持久化，超时中断后下一轮可续传。
	if srv.Mode() == mirror.ModeSync {
		startupCtx, cancel := context.WithTimeout(ctx, startupSyncTimeout(cfg))
		summary, syncErr := srv.SyncNow(startupCtx)
		cancel()
		if syncErr != nil {
			logger.Warn("启动同步未完成，继续以现有缓存提供服务", "error", syncErr, "packages", summary.Packages)
		} else {
			logger.Info("启动同步完成", "packages", summary.Packages,
				"manifests", summary.Manifests, "dists", summary.Dists, "files", summary.Files)
		}
	}
	srv.StartSync(ctx)

	httpSrv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		// 大 tarball 写出可能较慢；以 origin 超时 + 余量作为写超时。
		WriteTimeout: cfg.HTTPTimeout * 2,
		IdleTimeout:  120 * time.Second,
	}
	serveErr := make(chan error, 1)
	go func() {
		logger.Info("yaji-mirror 启动",
			"addr", cfg.Addr, "mode", cfg.Mode, "origin", cfg.Origin, "cacheDir", cfg.CacheDir)
		serveErr <- httpSrv.ListenAndServe()
	}()

	select {
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	logger.Info("yaji-mirror 已停止")
	return nil
}

// startupSyncTimeout 给启动同步一个明确上界，避免 origin 不可达时无限阻塞启动。
func startupSyncTimeout(cfg mirror.Config) time.Duration {
	timeout := cfg.HTTPTimeout * 2
	if timeout < 30*time.Second {
		timeout = 30 * time.Second
	}
	return timeout
}
