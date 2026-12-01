package main

import (
	"io"
	"log/slog"
	"testing"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{}))
}

// TestRunRejectsInvalidMode 验证配置非法时启动失败（mode 非法必须失败）。
func TestRunRejectsInvalidMode(t *testing.T) {
	t.Setenv("YAJI_MIRROR_MODE", "cache")
	t.Setenv("YAJI_MIRROR_ORIGIN", "http://127.0.0.1:1")
	if err := run(discardLogger()); err == nil {
		t.Fatal("非法 mode 应导致启动失败")
	}
}

// TestRunRejectsMissingOrigin 验证 origin 必填。
func TestRunRejectsMissingOrigin(t *testing.T) {
	t.Setenv("YAJI_MIRROR_MODE", "proxy")
	t.Setenv("YAJI_MIRROR_ORIGIN", "")
	if err := run(discardLogger()); err == nil {
		t.Fatal("缺少 origin 应导致启动失败")
	}
}
