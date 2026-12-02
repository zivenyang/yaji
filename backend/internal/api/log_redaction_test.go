package api

// 访问日志脱敏测试（P4 安全基线）：
//   - 日志只记 method/pattern/status/ms/requestId/operationId；
//   - 不记录 query string、Cookie、Authorization、Bearer、完整票据；
//   - 请求日志可关联 requestId（写请求另有 operationId）。

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"yaji/internal/config"
)

func newLoggingTestServer(buf *bytes.Buffer) *Server {
	logger := slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	cfg := &config.Config{
		InstanceID:     "log-test",
		Mode:           "intranet",
		PublicOrigin:   "http://127.0.0.1:8088",
		PreviewBaseURL: "http://127.0.0.1:8089",
		PublishReview:  "auto",
	}
	s := &Server{Cfg: cfg, logger: logger, mux: http.NewServeMux()}
	s.routes()
	s.handler = s.middleware(s.mux)
	return s
}

func TestAccessLogRedaction(t *testing.T) {
	var buf bytes.Buffer
	s := newLoggingTestServer(&buf)
	req := httptest.NewRequest(http.MethodGet,
		"/api/packages/availability?ticket=super-secret-ticket&Authorization=Bearer%20tok", nil)
	req.Header.Set("Authorization", "Bearer super-secret-bearer")
	req.Header.Set("Cookie", "yaji_session=super-secret-cookie")
	rec := httptest.NewRecorder()
	s.handler.ServeHTTP(rec, req)

	out := buf.String()
	if !strings.Contains(out, "pattern=") || !strings.Contains(out, "requestId=") {
		t.Fatalf("访问日志缺少 method/pattern/requestId 结构字段: %s", out)
	}
	for _, secret := range []string{
		"super-secret-ticket", "super-secret-bearer", "super-secret-cookie",
		"Authorization=Bearer", "yaji_session=", "?ticket=",
	} {
		if strings.Contains(out, secret) {
			t.Fatalf("访问日志泄漏敏感信息 %q: %s", secret, out)
		}
	}
}

var _ = io.Discard
