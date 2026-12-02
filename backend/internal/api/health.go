package api

// /healthz 依赖健康摘要（P4 GA 可观测性 / 复评整改 P1-02）。
//
// 三种探测模式（docs/observability.md）：
//   - 默认 /healthz：兼容旧门禁，DB 失败 → 503；其他依赖异常 → 200 + status=degraded；
//   - /healthz?mode=live（liveness）：进程可响应即 200，不探测依赖/DB，供容器重启判定；
//   - /healthz?mode=ready（readiness）：只有 status=ok 才 200；任一依赖/worker 陈旧/迁移
//     未到 head → 503，供 verify-install/升级/流量接入门禁使用（不得把 degraded 当 PASS）。
//
// 200/503 规则：
//   - 默认模式 HTTP 503 仅当数据库 ping 失败（主站无法提供核心 API）；
//   - S3/worker/mirror/migration 异常只把顶层 status 置为 "degraded"，默认 200；
//   - worker：启用后首轮超过 grace 无成功水位、或最近成功超过 stale 阈值 → status=stale
//     （视为 degraded，不是无限期 ok）；disabled 为 disabled；
//   - S3 区分 bucket 级（HeadBucket 只读探测）与 key 级（不存在 key 的 Get 探针）：
//     bucket 缺失/无权限与 key 探测失败分别上报，不混同；
//   - 响应只含聚合状态/延迟/布尔值，绝不回显错误详情、连接串、凭据、对象 key 或个体数据；
//   - analytics 顶层字段保持 P3 契约兼容（enabled/status/lastAggregatedDay/lastRunAt）。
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
	storage    func(context.Context) map[string]any
	analytics  func(context.Context) map[string]any
	mirror     func(context.Context) map[string]any
	migrations func(context.Context) map[string]any
}

type healthCheck struct {
	ok        bool
	latencyMs int64
}

// healthMode 是 /healthz 的探测模式：默认兼容、liveness、readiness。
type healthMode string

const (
	healthModeDefault   healthMode = ""
	healthModeLiveness  healthMode = "live"
	healthModeReadiness healthMode = "ready"
)

// healthModeFromQuery 归一化 ?mode= 参数；未知值按默认模式处理（不报错，保持兼容）。
func healthModeFromQuery(raw string) healthMode {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "live", "liveness":
		return healthModeLiveness
	case "ready", "readiness":
		return healthModeReadiness
	default:
		return healthModeDefault
	}
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	now := time.Now().UTC()
	mode := healthModeFromQuery(r.URL.Query().Get("mode"))
	if mode == healthModeLiveness {
		// liveness 不探测依赖：进程能处理请求即存活，避免外部依赖抖动导致容器重启。
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"status": "ok", "mode": s.mode(), "probe": "liveness",
			"instance": s.instanceID(), "checkedAt": now.Format(time.RFC3339),
		})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), healthProbeTimeout+500*time.Millisecond)
	defer cancel()

	var (
		wg         sync.WaitGroup
		dbCheck    healthCheck
		storageDep map[string]any
		analytics  map[string]any
		mirrorDep  map[string]any
		migDep     map[string]any
	)
	wg.Add(5)
	go func() {
		defer wg.Done()
		dbCheck = s.healthDB(ctx)
	}()
	go func() {
		defer wg.Done()
		storageDep = s.healthStorage(ctx)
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

	storageOK, _ := storageDep["ok"].(bool)
	analyticsDep := map[string]any{
		"ok": true, "enabled": analytics["enabled"], "status": analytics["status"],
	}
	if enabled, _ := analytics["enabled"].(bool); enabled {
		switch analytics["status"] {
		case "ok", "idle", "running", "starting":
		default: // stale / unknown / error / 其他未知状态一律降级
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
	case !storageOK || !analyticsDep["ok"].(bool) || !mirrorOK || !migOK:
		status = "degraded"
	}
	probe := "default"
	if mode == healthModeReadiness {
		// readiness：degraded 不是就绪，必须 503（verify-install/升级/接流量门禁用）。
		probe = "readiness"
		if status != "ok" {
			httpStatus = http.StatusServiceUnavailable
		}
	}

	resp := map[string]any{
		"status":    status,
		"instance":  s.instanceID(),
		"mode":      s.mode(),
		"probe":     probe,
		"checkedAt": now.Format(time.RFC3339),
		"analytics": analytics,
		"dependencies": map[string]any{
			"database":      map[string]any{"ok": dbCheck.ok, "latencyMs": dbCheck.latencyMs},
			"objectStorage": storageDep,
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

// healthStorage 区分 S3 bucket 级与 key 级失败：
//   - bucket：BucketHealth（HeadBucket 只读，不创建桶）；
//   - probeKey：对不存在 key 的 Get；ErrNotFound 表示对象读路径正常（key 不存在是预期）；
//   - ok = bucket.ok && probeKey.ok；两者分别上报，缺桶不会被误报成缺 key。
func (s *Server) healthStorage(ctx context.Context) map[string]any {
	if s.health.storage != nil {
		return s.health.storage(ctx)
	}
	if s.Blob == nil {
		return map[string]any{"ok": false, "bucket": map[string]any{"ok": false}, "probeKey": map[string]any{"ok": false}}
	}
	bucket := measure(func() error {
		probeCtx, cancel := context.WithTimeout(ctx, healthProbeTimeout)
		defer cancel()
		return s.Blob.BucketHealth(probeCtx)
	})
	keyProbe := measure(func() error {
		probeCtx, cancel := context.WithTimeout(ctx, healthProbeTimeout)
		defer cancel()
		_, err := s.Blob.Get(probeCtx, healthS3ProbeKey)
		if err == nil || errors.Is(err, storage.ErrNotFound) {
			return nil
		}
		return err
	})
	bucketOK, keyOK := bucket.ok, keyProbe.ok
	reason := ""
	switch {
	case !bucketOK:
		reason = "bucket_unavailable" // 缺桶/无权限/网络，与缺 key 区分
	case !keyOK:
		reason = "key_probe_failed"
	}
	out := map[string]any{
		"ok":        bucketOK && keyOK,
		"latencyMs": bucket.latencyMs + keyProbe.latencyMs,
		"bucket":    map[string]any{"ok": bucketOK, "latencyMs": bucket.latencyMs},
		"probeKey":  map[string]any{"ok": keyOK, "latencyMs": keyProbe.latencyMs},
	}
	if reason != "" {
		out["reason"] = reason
	}
	return out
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
	effective, _ := analyticsHealthStatus(st.Aggregate.Status, runAt, s.startedAt, time.Now().UTC(),
		s.Cfg.HealthAnalyticsFirstRunGrace, s.Cfg.HealthAnalyticsStaleAfter)
	a["status"] = effective
	return a
}

// analyticsHealthStatus 计算 worker 的有效健康状态：
//   - error → error；
//   - 有最近运行/成功水位：超过 staleAfter → stale；否则保留原状态；
//   - 无任何水位：启动未超过 firstRunGrace → starting（允许首轮窗口）；超过 → stale。
//
// idle/running 不会无限期视为 ok；返回 (有效状态, 是否健康)。
func analyticsHealthStatus(status string, lastRunAt *time.Time, startedAt, now time.Time, firstRunGrace, staleAfter time.Duration) (string, bool) {
	status = strings.TrimSpace(status)
	if status == "error" {
		return "error", false
	}
	if lastRunAt != nil {
		if staleAfter > 0 && now.Sub(*lastRunAt) > staleAfter {
			return "stale", false
		}
		return status, true
	}
	if startedAt.IsZero() {
		return "stale", false
	}
	if firstRunGrace > 0 && now.Sub(startedAt) <= firstRunGrace {
		return "starting", true
	}
	return "stale", false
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
