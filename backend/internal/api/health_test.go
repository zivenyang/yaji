package api

// /healthz 依赖摘要测试（P4 故障注入）：
//   - DB 失败 → 503 status=unhealthy；
//   - S3/worker/mirror/migration 失败 → 200 status=degraded（容器 healthcheck 不反复重启）；
//   - 响应不含错误详情/连接串/secret，analytics 兼容字段保持；
//   - nil Store/Blob 不 panic。

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"yaji/internal/config"
	"yaji/internal/storage"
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
		db: func(context.Context) (bool, int64) { return true, 1 },
		storage: func(context.Context) map[string]any {
			return map[string]any{"ok": true, "bucket": map[string]any{"ok": true}, "probeKey": map[string]any{"ok": true}}
		},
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
		{"S3 失败", func(o *healthOverrides) {
			o.storage = func(context.Context) map[string]any {
				return map[string]any{"ok": false, "bucket": map[string]any{"ok": false}, "probeKey": map[string]any{"ok": true}, "reason": "bucket_unavailable"}
			}
		}, "objectStorage"},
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
	o.storage = func(context.Context) map[string]any { return map[string]any{"ok": false} }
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

// fakeProbeStore 只用于 healthz bucket 区分测试：Get 恒 ErrNotFound（key 不存在是预期），
// BucketHealth 由测试控制。
type fakeProbeStore struct{ bucketErr error }

func (f fakeProbeStore) EnsureBucket(context.Context) error { return nil }
func (f fakeProbeStore) BucketHealth(context.Context) error { return f.bucketErr }
func (f fakeProbeStore) Put(context.Context, string, []byte, string) error {
	return nil
}
func (f fakeProbeStore) Get(context.Context, string) ([]byte, error) { return nil, storage.ErrNotFound }
func (f fakeProbeStore) Delete(context.Context, string) error        { return nil }
func (f fakeProbeStore) Copy(context.Context, string, string, string) error {
	return nil
}

func TestHealthStorageDistinguishesBucketAndKey(t *testing.T) {
	// 缺桶：bucket.ok=false，probeKey.ok=true（key 不存在仍是预期）。
	s := &Server{Cfg: &config.Config{}, Blob: fakeProbeStore{bucketErr: errors.New("NoSuchBucket")}}
	dep := s.healthStorage(context.Background())
	if ok, _ := dep["ok"].(bool); ok {
		t.Fatalf("缺桶必须 ok=false: %+v", dep)
	}
	bucket, _ := dep["bucket"].(map[string]any)
	key, _ := dep["probeKey"].(map[string]any)
	if bucket["ok"] != false || key["ok"] != true {
		t.Fatalf("缺桶应区分 bucket=false/probeKey=true: %+v", dep)
	}
	if dep["reason"] != "bucket_unavailable" {
		t.Fatalf("缺桶 reason 应为 bucket_unavailable: %+v", dep)
	}
	// 桶正常：整体 ok。
	okDep := (&Server{Cfg: &config.Config{}, Blob: fakeProbeStore{}}).healthStorage(context.Background())
	if ok, _ := okDep["ok"].(bool); !ok {
		t.Fatalf("桶正常应 ok=true: %+v", okDep)
	}
}

func TestHealthzReadinessAndLiveness(t *testing.T) {
	o := healthyOverrides()
	o.storage = func(context.Context) map[string]any {
		return map[string]any{"ok": false, "reason": "bucket_unavailable"}
	}
	s := newHealthTestServer(o)
	// readiness：degraded 必须 503（verify-install/接流量门禁）。
	rec := httptest.NewRecorder()
	s.handleHealthz(rec, httptest.NewRequest(http.MethodGet, "/healthz?mode=ready", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("readiness degraded 应 503，实际 %d（body=%s）", rec.Code, rec.Body.String())
	}
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body["status"] != "degraded" || body["probe"] != "readiness" {
		t.Fatalf("readiness 响应字段错误: %+v", body)
	}
	// 默认模式保持 200/degraded（兼容旧 healthcheck）。
	code, def := readHealth(t, s)
	if code != http.StatusOK || def["status"] != "degraded" {
		t.Fatalf("默认模式应 200/degraded，实际 %d %+v", code, def)
	}
	// liveness：不探测依赖，恒 200。
	rec = httptest.NewRecorder()
	s.handleHealthz(rec, httptest.NewRequest(http.MethodGet, "/healthz?mode=live", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("liveness 应 200，实际 %d", rec.Code)
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body["probe"] != "liveness" || body["status"] != "ok" {
		t.Fatalf("liveness 响应字段错误: %+v", body)
	}
}

func TestAnalyticsHealthStatus(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	recent := now.Add(-2 * time.Minute)
	old := now.Add(-2 * time.Hour)
	startedFresh := now.Add(-1 * time.Minute)
	startedOld := now.Add(-2 * time.Hour)
	cases := []struct {
		name    string
		status  string
		runAt   *time.Time
		started time.Time
		grace   time.Duration
		stale   time.Duration
		want    string
		wantOK  bool
	}{
		{"error 永远不健康", "error", &recent, startedOld, 10 * time.Minute, 30 * time.Minute, "error", false},
		{"首轮窗口内 idle=starting", "idle", nil, startedFresh, 10 * time.Minute, 30 * time.Minute, "starting", true},
		{"首轮超过 grace=stale", "idle", nil, startedOld, 10 * time.Minute, 30 * time.Minute, "stale", false},
		{"最近成功=ok", "ok", &recent, startedOld, 10 * time.Minute, 30 * time.Minute, "ok", true},
		{"最近成功超过 stale=stale", "ok", &old, startedOld, 10 * time.Minute, 30 * time.Minute, "stale", false},
		{"无启动时间不假绿", "idle", nil, time.Time{}, 10 * time.Minute, 30 * time.Minute, "stale", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := analyticsHealthStatus(tc.status, tc.runAt, tc.started, now, tc.grace, tc.stale)
			if got != tc.want || ok != tc.wantOK {
				t.Fatalf("analyticsHealthStatus=%q/%v，期望 %q/%v", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}
