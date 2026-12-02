package api

// /healthz 依赖健康摘要（P4 GA 可观测性）。
//
// 200/503 规则（docs/observability.md）：
//   - HTTP 503 仅当数据库 ping 失败（主站无法提供核心 API）；
//   - S3/worker/mirror/migration 状态单独上报：异常只把顶层 status 置为 "degraded"，
//     仍返回 200，避免容器 healthcheck 因外部依赖抖动反复重启；
//   - 响应只含聚合状态/延迟/布尔值，绝不回显错误详情、连接串、凭据、对象 key 或个体数据；
//   - analytics 顶层字段保持 P3 契约兼容（enabled/status/lastAggregatedDay/lastRunAt），
//     smoke/e2e 依赖该字段。
//
// 依赖探测可被测试通过 healthOverrides 注入（真实实现使用 DB/S3 与可选镜像状态 URL）。

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"yaji/internal/httpx"
	"yaji/internal/stats"
	"yaji/internal/storage"
	migrations "yaji/migrations"
)

const (
	healthProbeTimeout  = 2 * time.Second
	healthProbeMaxBytes = 1 << 20
	// healthS3ProbeKey 是不存在的探针对象：Get 返回 ErrNotFound 即证明桶可读，
	// 不写入任何对象、不产生公共可读路径（storage.Store 未暴露 HeadBucket）。
	healthS3ProbeKey = "healthz/probe-does-not-exist"
)

// healthOverrides 仅测试注入；生产使用真实依赖。
type healthOverrides struct {
	db         func(context.Context) (bool, int64)
	s3         func(context.Context) (bool, int64)
	analytics  func(context.Context) map[string]any
	mirror     func(context.Context) map[string]any
	migrations func(context.Context) map[string]any
}

type healthCheck struct {
	ok        bool
	latencyMs int64
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	now := time.Now().UTC()
	ctx, cancel := context.WithTimeout(r.Context(), healthProbeTimeout+500*time.Millisecond)
	defer cancel()

	var (
		wg        sync.WaitGroup
		dbCheck   healthCheck
		s3Check   healthCheck
		analytics map[string]any
		mirrorDep map[string]any
		migDep    map[string]any
	)
	wg.Add(5)
	go func() {
		defer wg.Done()
		dbCheck = s.healthDB(ctx)
	}()
	go func() {
		defer wg.Done()
		s3Check = s.healthS3(ctx)
	}()
	go func() {
		defer wg.Done()
		analytics = s.healthAnalytics(ctx)
	}()
	go func() {
		defer wg.Done()
		mirrorDep = s.healthMirror(ctx)
	}()
	go func() {
		defer wg.Done()
		migDep = s.healthMigrations(ctx)
	}()
	wg.Wait()

	analyticsDep := map[string]any{"ok": true, "enabled": analytics["enabled"], "status": analytics["status"]}
	if enabled, _ := analytics["enabled"].(bool); enabled {
		switch analytics["status"] {
		case "ok", "idle", "running":
		default:
			analyticsDep["ok"] = false
		}
	}
	migOK, _ := migDep["ok"].(bool)
	mirrorOK, _ := mirrorDep["ok"].(bool)

	status := "ok"
	httpStatus := http.StatusOK
	switch {
	case !dbCheck.ok:
		status = "unhealthy"
		httpStatus = http.StatusServiceUnavailable
	case !s3Check.ok || !analyticsDep["ok"].(bool) || !mirrorOK || !migOK:
		status = "degraded"
	}

	resp := map[string]any{
		"status":    status,
		"instance":  s.instanceID(),
		"mode":      s.mode(),
		"checkedAt": now.Format(time.RFC3339),
		"analytics": analytics,
		"dependencies": map[string]any{
			"database":      map[string]any{"ok": dbCheck.ok, "latencyMs": dbCheck.latencyMs},
			"objectStorage": map[string]any{"ok": s3Check.ok, "latencyMs": s3Check.latencyMs},
			"analytics":     analyticsDep,
			"mirror":        mirrorDep,
			"migrations":    migDep,
		},
	}
	httpx.WriteJSON(w, httpStatus, resp)
}

func (s *Server) instanceID() string {
	if s.Cfg == nil || s.Cfg.InstanceID == "" {
		return "unknown"
	}
	return s.Cfg.InstanceID
}

func (s *Server) mode() string {
	if s.Cfg == nil {
		return "unknown"
	}
	return s.Cfg.Mode
}

// measure 执行探测并记录耗时；耗时只用于观测，不泄漏底层错误。
func measure(fn func() error) healthCheck {
	start := time.Now()
	ok := fn() == nil
	return healthCheck{ok: ok, latencyMs: time.Since(start).Milliseconds()}
}

func (s *Server) healthDB(ctx context.Context) healthCheck {
	if s.health.db != nil {
		ok, latency := s.health.db(ctx)
		return healthCheck{ok: ok, latencyMs: latency}
	}
	if s.Store == nil || s.Store.Pool == nil {
		return healthCheck{ok: false}
	}
	return measure(func() error {
		probeCtx, cancel := context.WithTimeout(ctx, healthProbeTimeout)
		defer cancel()
		return s.Store.Pool.Ping(probeCtx)
	})
}

func (s *Server) healthS3(ctx context.Context) healthCheck {
	if s.health.s3 != nil {
		ok, latency := s.health.s3(ctx)
		return healthCheck{ok: ok, latencyMs: latency}
	}
	if s.Blob == nil {
		return healthCheck{ok: false}
	}
	return measure(func() error {
		probeCtx, cancel := context.WithTimeout(ctx, healthProbeTimeout)
		defer cancel()
		_, err := s.Blob.Get(probeCtx, healthS3ProbeKey)
		// 探针对象本来就不存在：ErrNotFound 证明桶可达/可读。
		if err == nil || errors.Is(err, storage.ErrNotFound) {
			return nil
		}
		return err
	})
}

// healthAnalytics 返回 P3 兼容的 analytics 摘要；读取失败降级为 unknown（status=degraded）。
func (s *Server) healthAnalytics(ctx context.Context) map[string]any {
	if s.health.analytics != nil {
		return s.health.analytics(ctx)
	}
	a := map[string]any{"enabled": false, "status": "disabled"}
	if s.Cfg == nil || s.Store == nil {
		return a
	}
	a["enabled"] = s.Cfg.AnalyticsEnabled
	if !s.Cfg.AnalyticsEnabled {
		return a
	}
	loadCtx, cancel := context.WithTimeout(ctx, healthProbeTimeout)
	defer cancel()
	st, err := stats.LoadStatus(loadCtx, s.Store)
	if err != nil {
		a["status"] = "unknown"
		return a
	}
	a["status"] = st.Aggregate.Status
	if st.Aggregate.LastAggregatedDay != nil {
		a["lastAggregatedDay"] = *st.Aggregate.LastAggregatedDay
	}
	runAt := st.Aggregate.LastRunAt
	if runAt == nil {
		runAt = st.Aggregate.LastSuccessAt
	}
	if runAt != nil {
		a["lastRunAt"] = runAt.UTC().Format(time.RFC3339)
	}
	return a
}

// healthMirror 返回镜像依赖摘要（不泄漏 URL/凭据/错误详情）。
// 未配置 YAJI_MIRROR_STATUS_URL 时 configured=false 且不参与降级判定。
func (s *Server) healthMirror(ctx context.Context) map[string]any {
	if s.health.mirror != nil {
		return s.health.mirror(ctx)
	}
	raw := strings.TrimSpace(os.Getenv("YAJI_MIRROR_STATUS_URL"))
	if raw == "" {
		return map[string]any{"ok": true, "configured": false}
	}
	statusURL, ok := normalizeMirrorStatusURL(raw)
	if !ok {
		return map[string]any{"ok": false, "configured": true, "healthy": false}
	}
	probeCtx, cancel := context.WithTimeout(ctx, healthProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, statusURL, nil)
	if err != nil {
		return map[string]any{"ok": false, "configured": true, "healthy": false}
	}
	// 不转发访客 Cookie/Authorization；只读探测使用独立服务地址。
	req.Header.Set("Accept", "application/json")
	resp, err := (&http.Client{Timeout: healthProbeTimeout}).Do(req)
	if err != nil {
		return map[string]any{"ok": false, "configured": true, "healthy": false}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, healthProbeMaxBytes+1))
	if err != nil || len(body) > healthProbeMaxBytes || resp.StatusCode != http.StatusOK {
		return map[string]any{"ok": false, "configured": true, "healthy": false}
	}
	var probe mirrorStatusProbe
	if err := json.Unmarshal(body, &probe); err != nil {
		return map[string]any{"ok": false, "configured": true, "healthy": false}
	}
	out := map[string]any{"ok": probe.Healthy, "configured": true, "healthy": probe.Healthy}
	if probe.Mode != "" {
		out["mode"] = probe.Mode
	}
	return out
}

// healthMigrations 读取 schema_migrations 与内嵌迁移文件计算 head/applied/pending。
// 只读查询；失败只标记 ok=false（degraded），不返回 SQL/连接信息。
func (s *Server) healthMigrations(ctx context.Context) map[string]any {
	if s.health.migrations != nil {
		return s.health.migrations(ctx)
	}
	head, headCount := migrationsHead()
	if head == 0 || headCount == 0 {
		return map[string]any{"ok": false}
	}
	if s.Store == nil {
		return map[string]any{"ok": false, "head": head}
	}
	probeCtx, cancel := context.WithTimeout(ctx, healthProbeTimeout)
	defer cancel()
	var applied int64
	if err := s.Store.QueryRow(probeCtx, `select coalesce(max(version),0) from schema_migrations`).Scan(&applied); err != nil {
		return map[string]any{"ok": false, "head": head}
	}
	pending := migrationsPendingAfter(applied)
	return map[string]any{
		"ok":      applied == head && pending == 0,
		"head":    head,
		"applied": applied,
		"pending": pending,
	}
}

// migrationsHead 返回内嵌迁移的最大版本与文件数。
func migrationsHead() (int64, int) {
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		return 0, 0
	}
	var max int64
	count := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		v, err := migrationVersionFromName(e.Name())
		if err != nil {
			continue
		}
		count++
		if v > max {
			max = v
		}
	}
	return max, count
}

func migrationVersionFromName(name string) (int64, error) {
	i := strings.IndexByte(name, '_')
	if i <= 0 {
		return 0, errors.New("迁移文件名必须以数字前缀开头")
	}
	return strconv.ParseInt(name[:i], 10, 64)
}

// migrationsPendingAfter 统计版本号大于 applied 的内嵌迁移文件数（降级/未来版本返回 1+）。
func migrationsPendingAfter(applied int64) int {
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		return 0
	}
	var pending int
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		v, err := migrationVersionFromName(e.Name())
		if err != nil {
			continue
		}
		if v > applied {
			pending++
		}
	}
	return pending
}

// migrationsVersionList 返回排序后的内嵌迁移版本（contracttest/运维排查复用）。
func migrationsVersionList() []int64 {
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		return nil
	}
	out := make([]int64, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		if v, err := migrationVersionFromName(e.Name()); err == nil {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
