package api

// /healthz 依赖摘要测试（P4 故障注入）：
//   - DB 失败 → 503 status=unhealthy；
//   - S3/worker/mirror/migration 失败 → 200 status=degraded（容器 healthcheck 不反复重启）；
//   - 响应不含错误详情/连接串/secret，analytics 兼容字段保持；
//   - nil Store/Blob 不 panic。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"yaji/internal/config"
)

func newHealthTestServer(overrides healthOverrides) *Server {
	return &Server{
		Cfg: &config.Config{
			InstanceID:       "health-test",
			Mode:             "intranet",
			AnalyticsEnabled: true,
		},
		health: overrides,
	}
}

func readHealth(t *testing.T, s *Server) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	s.handleHealthz(rec, req)
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("healthz 响应不是 JSON: %v（body=%s）", err, rec.Body.String())
	}
	return rec.Code, body
}

func healthyOverrides() healthOverrides {
	return healthOverrides{
		db:        func(context.Context) (bool, int64) { return true, 1 },
		s3:        func(context.Context) (bool, int64) { return true, 2 },
		analytics: func(context.Context) map[string]any { return map[string]any{"enabled": true, "status": "ok"} },
		mirror:    func(context.Context) map[string]any { return map[string]any{"ok": true, "configured": false} },
		migrations: func(context.Context) map[string]any {
			return map[string]any{"ok": true, "head": int64(15), "applied": int64(15), "pending": 0}
		},
	}
}

func TestHealthzHealthy(t *testing.T) {
	code, body := readHealth(t, newHealthTestServer(healthyOverrides()))
	if code != http.StatusOK || body["status"] != "ok" {
		t.Fatalf("全部健康应 200/ok，实际 %d %+v", code, body)
	}
	if body["instance"] != "health-test" || body["mode"] != "intranet" {
		t.Fatalf("实例字段错误: %+v", body)
	}
	analytics, _ := body["analytics"].(map[string]any)
	if analytics["enabled"] != true || analytics["status"] != "ok" {
		t.Fatalf("analytics 兼容字段错误: %+v", analytics)
	}
	deps, _ := body["dependencies"].(map[string]any)
	for _, name := range []string{"database", "objectStorage", "analytics", "mirror", "migrations"} {
		dep, _ := deps[name].(map[string]any)
		if dep == nil {
			t.Fatalf("缺少依赖摘要 %s: %+v", name, deps)
		}
		if ok, _ := dep["ok"].(bool); !ok {
			t.Fatalf("依赖 %s 应 ok: %+v", name, dep)
		}
	}
}

func TestHealthzDatabaseFailureIs503(t *testing.T) {
	o := healthyOverrides()
	o.db = func(context.Context) (bool, int64) { return false, 0 }
	code, body := readHealth(t, newHealthTestServer(o))
	if code != http.StatusServiceUnavailable || body["status"] != "unhealthy" {
		t.Fatalf("DB 失败应 503/unhealthy，实际 %d %+v", code, body)
	}
	deps, _ := body["dependencies"].(map[string]any)
	db, _ := deps["database"].(map[string]any)
	if db["ok"] != false {
		t.Fatalf("database.ok 应为 false: %+v", db)
	}
}

func TestHealthzDegradedDependenciesStay200(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*healthOverrides)
		dep    string
	}{
		{"S3 失败", func(o *healthOverrides) { o.s3 = func(context.Context) (bool, int64) { return false, 0 } }, "objectStorage"},
		{"worker error", func(o *healthOverrides) {
			o.analytics = func(context.Context) map[string]any { return map[string]any{"enabled": true, "status": "error"} }
		}, "analytics"},
		{"mirror 不可达", func(o *healthOverrides) {
			o.mirror = func(context.Context) map[string]any {
				return map[string]any{"ok": false, "configured": true, "healthy": false}
			}
		}, "mirror"},
		{"迁移待应用", func(o *healthOverrides) {
			o.migrations = func(context.Context) map[string]any {
				return map[string]any{"ok": false, "head": int64(16), "applied": int64(15), "pending": 1}
			}
		}, "migrations"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := healthyOverrides()
			tc.mutate(&o)
			code, body := readHealth(t, newHealthTestServer(o))
			if code != http.StatusOK || body["status"] != "degraded" {
				t.Fatalf("%s 应 200/degraded，实际 %d %+v", tc.name, code, body)
			}
			deps, _ := body["dependencies"].(map[string]any)
			dep, _ := deps[tc.dep].(map[string]any)
			if ok, _ := dep["ok"].(bool); ok {
				t.Fatalf("%s 的依赖 %s 应 ok=false: %+v", tc.name, tc.dep, dep)
			}
			if tc.dep == "analytics" {
				compat, _ := body["analytics"].(map[string]any)
				if compat["status"] != "error" {
					t.Fatalf("worker error 时 analytics.status 应为 error: %+v", compat)
				}
			}
		})
	}
}

func TestHealthzDoesNotLeakSecrets(t *testing.T) {
	o := healthyOverrides()
	o.db = func(context.Context) (bool, int64) { return false, 0 }
	o.s3 = func(context.Context) (bool, int64) { return false, 0 }
	rec := httptest.NewRecorder()
	s := newHealthTestServer(o)
	s.Cfg.DatabaseURL = "postgres://yaji:supersecret@db:5432/yaji"
	s.Cfg.S3SecretKey = "s3-super-secret"
	s.handleHealthz(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	body := rec.Body.String()
	for _, needle := range []string{"supersecret", "s3-super-secret", "postgres://", "connection refused", "panic"} {
		if strings.Contains(body, needle) {
			t.Fatalf("healthz 不得泄漏 %q: %s", needle, body)
		}
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Fatalf("healthz 必须 no-store，实际 %q", cc)
	}
}

func TestHealthzNilDependenciesDoNotPanic(t *testing.T) {
	s := &Server{Cfg: &config.Config{}}
	code, body := readHealth(t, s)
	if code != http.StatusServiceUnavailable {
		t.Fatalf("无 DB 时应 503，实际 %d", code)
	}
	if body["status"] != "unhealthy" {
		t.Fatalf("无 DB 时 status=unhealthy，实际 %+v", body["status"])
	}
}
