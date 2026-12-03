# AR-5 收口：产品代码 / 迁移 / DB 测试补充证据

- 绑定源码工作树：分支 `candidate/remote-mcp-20261203`，HEAD `dd3d6ae446f00fd187a9430edb84b82e4e328a2a` + 运行期未提交工作树（并行协作者改动见本目录 `git-status-before/after.txt`、`backend-diff-after.txt`）；未 git add/commit/checkout/stash/reset/clean。
- 迁移 head：`19`（`0019_notification_suppression.sql`，只增；未改 `0017`/`0018`；`0018` 由 AR-3 交付，本 run 的隔离栈实际按 0001→0019 执行）。
- 所有 DB/栈均为一次性隔离资源（随机 compose project / 随机容器名 / 随机端口 / 独立库 / 独立桶 / 独立卷），用后清理并核对 0 残留；未接触 `yaji-ga` 或生产数据。

## 1. 静态与单元（本机源码工作树）

| 命令 | 退出码 | 结果 |
|---|---|---|
| `gofmt -l <本任务改动文件>` | 0 | 无输出（已格式化） |
| `go vet ./internal/notifications/... ./internal/api/ ./internal/issues/ ./internal/db/ ./internal/architecture ./internal/contracttest` | 0 | 无告警 |
| `go build ./...` | 0 | 全部包编译通过 |
| `YAJI_DISABLE_INTEGRATION=1 YAJI_ARCH_STRICT_ROUTES=1 go test ./... -count=1` | 0 | 全部非集成包 `ok`（含 architecture 严格路由守卫、contracttest golden） |

## 2. DB 集成（一次性隔离 PostgreSQL 16 容器）

每次运行使用随机容器名/随机端口/独立库/随机密码，DSN 只存在于运行进程环境，证据不写凭据；用后 `docker rm -fv` 删除容器与匿名卷（exit 0）。

命令（模板，`<...>` 为随机值）：

```
YAJI_TEST_DATABASE_URL=postgres://yaji:<random>@127.0.0.1:<random>/yaji_it_ar5_<random>?sslmode=disable \
  go test ./internal/issues -run 'TestIntegrationNotificationDispatch' -count=1 -v
```

退出码 **0**，PASS=2 / FAIL=0：

- `TestIntegrationNotificationDispatchSuppressesUnreadableIssue`：投递前失权→`suppressed` 终态（`suppressed_at`/`last_error` 可审计）、无 `notifications` 行、未读计数 0；恢复可见后历史事件不批量重投。
- `TestIntegrationNotificationDispatchRetriesDependencyFailure`：可见性事实读取依赖故障→`failed + attempts + 退避` 且不投递；恢复后合法投递恰一份，重复 `Dispatch` 不重复。

迁移在隔离库实际执行 0001→0019（head=19），验证 `0019` 的 `suppressed_at` 列与 `status='suppressed'` 约束可用。

## 3. 目标 API 集成（隔离 PostgreSQL + RustFS，`scripts/test-integration.sh`）

- runId：`ar5-regress2-20261203T120729Z`（证据：`docs/verification/p1-remediation/integration-runs/ar5-regress2-20261203T120729Z/`）
- `testExit=0`、`cleanupFailures=0`；PASS=3 / FAIL=0：
  - `TestMCPManageIssueResolveReplayUsesAuthenticatedActor` PASS（新增回归：`/mcp` 同工具同键同参重放返回原结果；同键异参只给安全冲突；无目标引用时不披露 `originalOperationId`）。
  - `TestIdempotencyConflictDetailsAndOperationRedaction` PASS（有 `workId` 目标引用的 `yaji_create_work` 正控仍披露受权 `originalOperationId`；删除目标后操作查询 redacted）。
  - `TestIssueResolveNotificationOutboxRetry` PASS（通知投递失败不回滚业务、重试后每接收方至多一份）。

## 4. 并发 / 通知端到端证据（本目录即最终 run）

- runId：`ar5-closeout-final-20261203T120747Z`
- 全量场景 A1–A6 / B1–B3 / C1–C2 / D1–D7 / E1–E5：**PASS=193 / FAIL=0**；auto/manual 阶段退出码均 0。
- deadlock 计数：yajid 日志 0 / 隔离 PostgreSQL 日志 0（`E-GLOBAL-NO-DEADLOCK`、`OBS-DEADLOCK`、`OBS-PG-DEADLOCK`）。
- 隔离 project 清理：containers=0 / volumes=0 / network=0；证据脱敏扫描 RESULT=PASS。
- 命令/退出码/断言明细：`commands.txt`、`run.log`、`checks.txt`、`result.json`；场景级 HTTP/MCP/SQL 摘要：`scenario-*/`。

## 5. scope 例外（已获 lead 批准的最小修复）

1. `backend/internal/api/mcp_backend.go`：`mcpReplayGuard` 在 actor 非空后把已认证 actor 注入 request context。原因：`/mcp` 不经过通用 `authMiddleware`，`mcpReplayGuard` 内 `replayIssueTarget/replayIssueScopeError` 通过 `s.actor(r)` 取身份；不注入则 MCP Issue 工具同键重放退化为匿名并返回 `unauthorized`（E3-REPLAY 修复前失败）。改动 1 行 + 注释。
2. `backend/internal/api/operation_projection.go`：`canDiscloseOperation` 在 `operationRefs` 全空时 fail-closed 返回 false。原因：部分 MCP 操作摘要只存 `objectId=operationId`（无 work/version/issue 引用），无法按当前授权与目标事实确认可披露；修复前会在目标转私后仍给 `originalOperationId`（E3-CONFLICT-AFTER-PRIVATE 修复前失败）。有目标引用的 `create_work` 正控不受影响（已由第 3 节用例确认）。

其余改动均在本任务写入范围：`backend/internal/notifications/`（含新 `issuevis` 子包）、`backend/internal/api/notifications_handlers.go`、`backend/internal/api/concurrency_ar5_test.go`、`backend/internal/issues/notification_visibility_integration_test.go`、`backend/migrations/0019_notification_suppression.sql`、`scripts/concurrency-ar5.sh`，以及迁移 head 连带更新的 `backend/internal/db/{migrate_test.go,integration_migrate_test.go}` 与 `backend/internal/contracttest/testdata/{migrations.golden,migration_head.golden}`（0019 行由本任务在 AR-3 的 0018 行后追加，未改 0018）。
