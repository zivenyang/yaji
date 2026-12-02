# P4 data-ops 验证证据（2026-12-02）

工作树：`p4-ga`（基线 main@6ebd651 + P4 交接），执行时 HEAD `a674d48`。

## 1. 迁移演练（`scripts/migration-drill.sh`）

- **live2（有效）**：`YAJI_P4_RUN_ID=data-ops-live2 bash scripts/migration-drill.sh` → **exit 0，PASS=71 FAIL=0 SKIP=0 BLOCKED=0**
  - 证据：`migration/result.txt`、`migration/run.log`、`migration/metadata.txt`、`migration/sql/`、`migration/explain/`
  - 场景：空库 0001→head；P2/P3 存量 0001→0015→head；`migrate-plan` dry-run 零写；0016 失败（预置冲突表）整体回滚且 `schema_migrations` 不前进；修复后重试成功；迁移器重跑与 0016 SQL 手工复跑幂等；6 条 EXPLAIN 确认索引可用（5 个 0016 新索引 + 既有 audit_created_idx）。
- **live1（无效，已修）**：脚本断言里 `$(...) + $(...)` 被当字符串拼接，导致 `upgrade_tickets`/`s4_p2p3_intact` 误报 3 FAIL；已改为算术表达式并在 live2 复跑通过。保留该目录仅用于说明失败历史，不作为通过证据。

## 2. 定向集成测试（隔离 PostgreSQL，随机端口/库名，容器跑完删除）

命令（容器内注入 `YAJI_TEST_DATABASE_URL`；registry 用例只需 DB，S3 endpoint 为占位）：

```sh
go test ./internal/db -run 'TestMigrate' -count=1
go test ./internal/stats -run 'TestRetentionCleanup' -count=1
go test ./internal/registry -run 'TestScanOrphansNeverDeletesReferencedObjects' -count=1
```

结果：db=0、stats=0、registry=0；日志 `integration/go-test-*.log`，元数据 `integration/metadata.txt`。

覆盖：
- `TestMigrateEmptyAndPlanReadOnly`：空库迁移/计划只读零写/16 版本/checksum/幂等。
- `TestMigrateFrom0015AndFailureRollback`：0015 存量升级 0016、旧库 checksum 回填、失败回滚不前进、修复后重试、0016 手工复跑幂等。
- `TestMigrateRejectsRewrittenHistory`：已应用迁移被改写时拒绝继续。
- `TestRetentionCleanup`：dry-run 零写/execute 精确删除/未读通知保护/审计默认关闭/过期票据/过期上传对象/`retention_job_state`/幂等重跑。
- `TestScanOrphansNeverDeletesReferencedObjects`：S3 有对象+blobs 缺行+版本仍引用 → 报告 `SKIP_REFERENCED`、execute 后对象仍在；只删除无引用且超宽限的孤儿对象。

## 3. 构建/静态检查

| 命令 | 退出码 |
|---|---|
| `cd backend && go build ./...` | 0 |
| `go vet ./internal/db ./internal/stats ./internal/registry ./cmd/yaji-admin ./cmd/yaji-gc-blobs` | 0 |
| `YAJI_DISABLE_INTEGRATION=1 go test ./internal/db ./internal/stats ./internal/registry -short` | 0 |
| `bash -n scripts/{backup,restore,verify-restore,migration-drill}.sh` | 0 |
| `bash scripts/{backup,restore,verify-restore}.sh --help` | 0 |

## 4. 未完成（task-4 阻塞项）

- 真实“备份→全新隔离 compose 项目恢复→verify-restore→smoke”演练未执行：按 lead 指示不触碰 project `yaji`，且 15 分钟时间盒内未起独立 compose 栈。
- 建议执行命令与验收：
  1. `bash scripts/backup.sh --env <isolated.env> --out <外部目录> --project yaji-p4-bak-<rand>`（隔离栈，不碰 yaji）
  2. `bash scripts/restore.sh --env <restore.env> --backup <目录> --project yaji-p4-restore-<rand>`
  3. 期望 restore 自动调用 verify-restore.sh：health/migration head/P2P3 计数/verify-storage SHA-256/私有权限全 PASS，exit 0；再跑 smoke 关键链路。
- `healthz` 迁移状态由 backend-platform 接线 `db.ReadMigrationStatus`（本任务未改 `internal/api`）。
