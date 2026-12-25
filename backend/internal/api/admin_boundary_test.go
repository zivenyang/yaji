package api

// admin break-glass 边界与 API 404/405 行为测试（P4 安全基线）：
// 首版不提供 break-glass/impersonate/提权后门：未知管理路径必须 404，未认证管理接口 401；
// 同一路径错误方法返回 405 + Allow，不被 /api/ 兜底吞成 404。

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"yaji/internal/config"
)

func newRoutingTestServer(t *testing.T) *Server {
	t.Helper()
	cfg := &config.Config{
		InstanceID:     "routing-test",
		Mode:           "intranet",
		PublicOrigin:   "http://127.0.0.1:8088",
		PreviewBaseURL: "http://127.0.0.1:8089",
		PublishReview:  "auto",
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{}))
	s := &Server{Cfg: cfg, logger: logger, mux: http.NewServeMux()}
	s.routes()
	s.handler = s.middleware(s.mux)
	return s
}

func doRequest(t *testing.T, s *Server, method, path string) (int, http.Header, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handler.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return rec.Code, rec.Header(), body
}

func errorCode(body map[string]any) string {
	errObj, _ := body["error"].(map[string]any)
	code, _ := errObj["code"].(string)
	return code
}

// TestNoBreakGlassAdminRoutes 固化“无 break-glass”边界：任何后门式管理路径都不存在。
func TestNoBreakGlassAdminRoutes(t *testing.T) {
	s := newRoutingTestServer(t)
	for _, path := range []string{
		"/api/admin/break-glass",
		"/api/admin/breakglass",
		"/api/admin/impersonate",
		"/api/admin/impersonate/usr_1",
		"/api/admin/sudo",
		"/api/admin/root",
		"/api/admin/token",
		"/api/admin/backdoor",
	} {
		status, header, body := doRequest(t, s, http.MethodGet, path)
		if status != http.StatusNotFound {
			t.Fatalf("%s 必须 404（无 break-glass 实现），实际 %d %+v", path, status, body)
		}
		if code := errorCode(body); code != "not_found" {
			t.Fatalf("%s 404 错误码应为 not_found，实际 %q", path, code)
		}
		if cc := header.Get("Cache-Control"); cc == "" {
			t.Fatalf("%s 404 响应必须带缓存策略", path)
		}
	}
}

func TestAdminEndpointsRequireAuth(t *testing.T) {
	s := newRoutingTestServer(t)
	for _, path := range []string{
		"/api/admin/overview", "/api/admin/registry", "/api/admin/mirror",
		"/api/admin/reports", "/api/admin/members", "/api/audit", "/api/jobs",
	} {
		status, _, body := doRequest(t, s, http.MethodGet, path)
		if status != http.StatusUnauthorized {
			t.Fatalf("%s 未认证必须 401，实际 %d %+v", path, status, body)
		}
		if code := errorCode(body); code != "unauthorized" {
			t.Fatalf("%s 401 错误码应为 unauthorized，实际 %q", path, code)
		}
	}
}

func TestAPIMethodNotAllowed(t *testing.T) {
	s := newRoutingTestServer(t)
	status, header, body := doRequest(t, s, http.MethodGet, "/api/auth/logout")
	if status != http.StatusMethodNotAllowed {
		t.Fatalf("GET /api/auth/logout 应 405，实际 %d %+v", status, body)
	}
	if allow := header.Get("Allow"); allow != http.MethodPost {
		t.Fatalf("405 必须带 Allow: POST，实际 %q", allow)
	}
	if code := errorCode(body); code != "method_not_allowed" {
		t.Fatalf("405 错误码应为 method_not_allowed，实际 %q", code)
	}
}
