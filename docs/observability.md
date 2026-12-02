# 雅集可观测性（P4 GA 初稿）

**目标：** 单实例 GA 下无需 Prometheus/外部 APM 也能判断“能不能服务、哪里坏了、怎么取证”。所有状态端点均为只读、脱敏、可脚本采集。

## 1. 日志（结构化）

- 日志器：`config.NewLogger()`；`YAJI_LOG_FORMAT=text|json`（**public 默认 json**，intranet 默认 text）；`YAJI_LOG_LEVEL=debug|info|warn|error`（默认 info）。
- 访问日志字段：`msg=http method pattern status ms requestId operationId`；写请求有 `operationId`（响应头 `X-Operation-Id` 同时返回），错误/panic 日志同样携带 `operationId`，可与 `GET /api/operations/{id}` 关联。
- **绝不记录**：query string、完整票据、Cookie、Authorization/Bearer、密码、IP/UA 原文（IP 只在内存参与限流 key 与 analytics visitor HMAC）。
- nginx 层有票据 URL 脱敏 map（`web/nginx.conf`），上游代理需保持同等或更严格配置。
- 依赖/worker/清理失败只记摘要字段与错误类别；不含 SQL/连接串/对象 key。

示例（json）：
```json
{"time":"2026-12-02T08:00:00Z","level":"INFO","msg":"http","method":"POST","pattern":"POST /api/works/{workId}/versions/{versionId}/publish","status":200,"ms":12,"requestId":"req_...","operationId":"op_..."}
```

## 2. `GET /healthz`（主站，支持三种探测模式）

公开、只读、`Cache-Control: no-store`。响应只含聚合状态/延迟/布尔值，不回显错误详情/secret/对象 key/个体数据。

| 请求 | 语义 | HTTP 规则 | 用途 |
|---|---|---|---|
| `GET /healthz` | 兼容摘要 | DB 失败 503；其余异常 200+`status=degraded` | 旧 docker healthcheck/既有脚本 |
| `GET /healthz?mode=live` | liveness | 恒 200（只要进程能响应，不探测依赖） | 容器重启判定，避免 RustFS/DB 抖动误杀 |
| `GET /healthz?mode=ready` | readiness | 仅 `status=ok` 返回 200；`degraded/unhealthy` 一律 503 | verify-install/升级/恢复/接流量门禁 |

`verify-install.sh`、升级回滚脚本、浏览器健康脚本必须读取**顶层 `status`**（或直接用 `?mode=ready` 的 HTTP 码），不得把 `dependencies.*` 子项或 200 单独当 PASS；`status=degraded` 是“可服务但未就绪”，门禁必须失败。liveness 与 readiness 分离：编排层用 liveness 决定是否重启，用 readiness 决定是否接流量。

P4 复评整改后 `deploy/release/verify-install.sh` 已按该语义实现严格解析（degraded/malformed/503/缺依赖/实例不匹配均 FAIL；`--self-test` 12/12），自测证据见 `docs/verification/p4/remediation-backend-*/verify-install-selftest.log`。

```json
{
  "status": "ok|degraded|unhealthy",
  "instance": "yaji-local",
  "mode": "intranet|public",
  "checkedAt": "2026-12-02T08:00:00Z",
  "analytics": {"enabled": true, "status": "ok", "lastAggregatedDay": "2026-12-01", "lastRunAt": "..."},
  "probe": "default",
  "dependencies": {
    "database":      {"ok": true, "latencyMs": 1},
    "objectStorage": {
      "ok": true, "latencyMs": 2,
      "bucket":   {"ok": true, "latencyMs": 1},
      "probeKey": {"ok": true, "latencyMs": 1}
    },
    "analytics":     {"ok": true, "enabled": true, "status": "ok"},
    "mirror":        {"ok": true, "configured": false},
    "migrations":    {"ok": true, "head": 16, "applied": 16, "pending": 0}
  }
}
```

### 200 / 503 规则（冻结）

- **HTTP 503 + `status=unhealthy`**：仅当 **DB ping 失败**（主站无法提供核心 API）。
- **HTTP 200 + `status=degraded`**：DB 正常，但任一依赖异常——S3 bucket/probeKey 失败、analytics worker `status=error|stale|unknown`、mirror 配置了但不可达/不健康、migration 未到 head/查询失败。
- **HTTP 200 + `status=ok`**：以上全部正常。
- **S3 缺桶 vs 缺 key 区分**：`objectStorage.bucket` 来自只读 `BucketHealth`（S3 HeadBucket，不创建桶）；`objectStorage.probeKey` 来自对不存在探针对象的 Get（`ErrNotFound` 属预期=读路径正常）。缺桶/无权限时 `bucket.ok=false`、`reason=bucket_unavailable`，不会与“缺 key”混同；`ok = bucket.ok && probeKey.ok`。
- **analytics worker 首轮/陈旧阈值**：启用后若从未有成功/运行水位，启动后 `YAJI_HEALTH_ANALYTICS_FIRST_RUN_GRACE`（默认 10m）内为 `starting`（健康），超过则为 `stale`（degraded）；最近运行/成功超过 `YAJI_HEALTH_ANALYTICS_STALE_AFTER`（默认 30m）同样 `stale`。`idle`/`running` 不会被无限期当作 ok；`disabled` 属正常。
- 设计理由：容器 healthcheck 用 `/healthz==200` 判活，避免 RustFS/worker/镜像抖动导致容器反复重启；**告警应判 `status!="ok"` 或 `dependencies.*.ok=false`**，不要只判 200。
- 超时：每个依赖探针 ≤2s，并发执行；S3 使用**只读、不存在对象的 Get 探针**（`ErrNotFound` 即桶可达，不写对象、不产生公共 URL；storage.Store 未暴露 HeadBucket）。
- analytics 顶层字段保持 P3 契约兼容（smoke/e2e 断言 `analytics.enabled`）。
- migration 摘要：`head` 来自内嵌迁移文件最大版本，`applied` 来自 `schema_migrations.max(version)`，`pending` 为未应用文件数（data-ops 的迁移器增强/`PlanMigrations` 就绪后可切换同一字段语义）。

## 3. 运维状态采集（无新端点）

| 状态 | 端点/命令 | 权限 | 备注 |
|---|---|---|---|
| 存活/依赖 | `GET /healthz`（默认/degraded） | 公开 | 见 §2 |
| 就绪门禁 | `GET /healthz?mode=ready` | 公开 | 仅 `status=ok` 为 200；verify-install/升级/恢复必须用此或判顶层 status |
| 存活 | `GET /healthz?mode=live` | 公开 | 编排层重启判定 |
| 后台作业失败数、待办治理 | `GET /api/admin/overview` | admin+yaji:admin | `failedJobs`、`analytics.status`、举报/Issue/申诉计数 |
| Registry 健康 | `GET /api/admin/registry` | admin | `available/distCount/missingDist/pendingPurges`，抽样校验 blob |
| 镜像健康 | `GET /api/admin/mirror` | admin | `configured/healthy/mode/staleItems/lastSyncAt/lastError` |
| 作业列表（MCP/Git 导入等） | `GET /api/jobs` | admin | 最近 50 条 `running/succeeded/failed` |
| 操作审计状态 | `GET /api/operations/{id}` | actor/admin | 与 `operationId` 关联 |
| 统计 worker | `/healthz.analytics`、`/api/admin/overview.analytics` | 公开/admin | 聚合/清理状态、最后聚合日 |
| 保留清理（P4 0016） | `retention_job_state`（yaji-admin 只读命令/data-ops 脚本） | 运维 | notifications/audit/tickets/uploads |
| 备份/恢复 | `scripts/backup.sh` / `scripts/restore.sh` 输出与备份目录 manifest | 运维 | 见 `docs/backup-restore.md` |

采集示例：
```bash
# 健康与依赖（jq 可选）
curl -fsS http://127.0.0.1:8088/healthz | tee /tmp/healthz.json
curl -fsS -H "Cookie: yaji_session=$SESSION" -H "X-CSRF-Token: $CSRF" \
  http://127.0.0.1:8088/api/admin/overview
# 非 200/degraded 告警
status=$(curl -fsS http://127.0.0.1:8088/healthz | jq -r .status); [ "$status" != ok ] && echo "ALERT status=$status"
```

## 4. 建议告警规则（单实例）

| 级别 | 条件 | 处置 |
|---|---|---|
| P0 | `/healthz` HTTP 503 或 `dependencies.database.ok=false` | `incident-runbook.md` §DB |
| P1 | `status=degraded` 持续 >5m；`dependencies.objectStorage.ok=false`（`bucket.ok=false` 优先按缺桶/权限处理） | §S3；暂停发布/下载公告 |
| P1 | `analytics.status=stale`（首轮超 grace/最近成功超 stale） | §worker |
| P1 | `analytics.status=error` 持续 >2 个周期；`lastAggregatedDay` 落后 >2 天 | §worker |
| P1 | `/api/admin/registry.available=false` 或 `pendingPurges` 激增 | §存储 |
| P2 | mirror `healthy=false` 持续 >10m | §mirror（不阻断主站） |
| P2 | 429 `rate_limited` 突增（按 pattern 统计） | 检查扫描/暴力破解 |
| P2 | 磁盘/卷使用率 >80%（宿主监控） | 容量/清理 |
| P2 | 备份失败或最近成功备份 >RPO | `docs/backup-restore.md` |

## 5. 日志/指标缺口（P4 已知限制）

- 无内建 Prometheus `/metrics`、无请求直方图/错误率时间序列；需要时在边缘（nginx/宿主）采集或用日志聚合。
- 无跨实例遥测；单实例日志即事实源。
- 请求 ID 为进程内生成；跨 nginx→app 的关联需 nginx 日志带 `$request_id`（部署可选）。
