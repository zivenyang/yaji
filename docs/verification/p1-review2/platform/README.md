# task-40 二轮整改平台证据（R-03 / R-04 / S-04）

**候选基线（红）：** `6093923`（二轮外审 REJECT）。**整改分支：** `p1-review2`（未 commit）。**日期：** 2026-12-01。
**独立性：** 使用一次性 Docker project `yaji-p1-r2`（PG `127.0.0.1:55462`、RustFS `127.0.0.1:59140`，DB `yaji_p1_r2_verify`、bucket `yaji-p1-r2`）与恢复 project `yaji-p1-r2r`（PG 55472 / RustFS 59150）；未触碰开发栈 `yaji`/`yaji_test`/18080。红证据在 `/tmp/r2-base`（`6093923` 的 git worktree）用同一组测试/CLI 跑出。
**证据命名：** 根目录 `.gitignore` 忽略 `*.log`，本目录原始输出统一为 `.txt`（内容未改，仅扩展名）。

## 1. R-03：回填 / `-cleanup-only` 假完成（P0）

### 修复
- 新增迁移 `0011_p1_legacy_migration_state.sql`：
  - `p1_legacy_migration_state(version_id, status, attempts, last_error, dist_sha256, manifest_sha256, legacy_keys_total/remaining, cursor, verified_at, cleaned_at)`，状态 `pending/verified/cleanup_pending/done/failed`；
  - `p1_migration_progress(name,cursor,run_id)` 持久化批次游标。
- `cmd/yaji-backfill-p1` 真正把 `-cleanup-only` 传入 `migrate.Options.CleanupOnly`（旧代码解析未接线）。
- `internal/migrate`：
  - 完成判定 = 「状态机全部 done + **回读 dist/manifest/每个文件字节校验** + **旧 key 实际为 0**」，不再以 `dist_sha256 is not null` 误判；
  - `cleanup-only` 扫描**所有已有 dist 的版本**（包括无状态行的历史残留）；
  - 残留 / GET 失败 / DELETE 失败一律非零且不收紧 schema；`-allow-partial` 不豁免 cleanup-only 残留；
  - `RemovedLegacy` 只统计确实存在并删除成功的 key（S3 Delete 对不存在对象幂等，不虚增）。
- 新增 CLI 故障注入钩子 `YAJI_BACKFILL_FAULT=delete:<substr>|get:<substr>`（仅测试负控，生产不得设置）。

### 红（baseline 6093923）
- CLI：将已迁移版本重新放回 2 个旧 key（`versions/ver_red/package`、`.../files/README.md`）后执行 `-cleanup-only -dry-run=false` → **exit=0**，输出 `成功=0 已校验=0 删除=0 失败=0 剩余=0`，旧对象仍 2 个，随后还打印 `schema 已收紧`。见 [red-baseline-cleanup.txt](red-baseline-cleanup.txt)（首跑迁移见 [red-baseline-migrate.txt](red-baseline-migrate.txt)）。

### 绿（修复后）
- 同一残留 + 注入 `delete:versions/...`：`cleanup-only` **exit=1**，`失败=1 剩余=1 旧对象残留=2`，报 `旧对象清理失败`；状态 `cleanup_pending/failed`。见 [green-cli-delete-fail.txt](green-cli-delete-fail.txt)。
- 去掉注障重试：`exit=0`，`已校验=1 删除旧对象=2 失败=0 剩余=0 残留=0`，状态 `done`、游标持久化、旧对象 0。见 [green-cli-cleanup-retry.txt](green-cli-cleanup-retry.txt)。
- 注入 `get:blobs/sha256/`（提交后回读失败）：`exit=1`、`失败=1 剩余=1 残留=2`，报 `回读 tarball ... 失败`。见 [cli-get-fail.txt](cli-get-fail.txt)；恢复后重跑成功见 [cli-get-retry.txt](cli-get-retry.txt)。
- 0007 升级/回填/恢复链：0007 夹具 → CLI apply（退出 0、state done/0、旧对象 0）→ `make backup OUT=/tmp/r2-drill/chain-backup` → `make restore` 到新 project `yaji-p1-r2r` → 恢复库 `schema=11 / state done=1 / residual=0 / 旧 versions/=0 / blobs/manifests 在 / dist 字节 SHA-256 与 DB 一致`，恢复实例上 `cleanup-only` 幂等 exit 0。见 [chain-apply.txt](chain-apply.txt)、[chain-restore-verify.txt](chain-restore-verify.txt)。
- 自动化测试（真实 PG/RustFS，独立 scratch）：`TestCleanupOnlyResidualRequiresNonZero`、`TestCleanupOnlyIdempotentAfterDone`、`TestCleanupOnlyReadbackFailureNonZero` 全 PASS；`internal/migrate`/`internal/registry` 全量 PASS。见 [green-tests.txt](green-tests.txt)。

## 2. R-04：GC / 对账与写入竞争（P0）

### 修复
- `internal/registry/blobs.go` 增加按摘要 PostgreSQL advisory lock：
  - 事务传入（`pgx.Tx`）用 `pg_advisory_xact_lock`；连接池/Store 用独立连接的会话锁；多摘要排序加锁避免交叉死锁；
  - `Put`/`PutManifest`：**先持摘要锁 → 写对象 → 登记引用**；
  - `Release`/`ReleaseVersionReferences`：持同一批摘要锁按出现次数递减；
  - `GCRun`：GC 全局锁 + 逐候选摘要锁，**锁内重读 `ref_count`** 后才删对象；失败保留 blobs 行；
  - `ReconcileRefCounts`：先收集锁集合 → 逐摘要加锁 → **锁内重读** `work_versions` 引用与 `blobs` 行 → 计算/写回（dry-run 不写）。

### 红（baseline 6093923，同测试）
- `Put` 持锁/暂停在对象写前时，GC 直接删除了该对象（`Candidates/Removed` 含该 digest）→ `TestR04PutVsGCReuseExpired` FAIL；
- `Release` 未被阻塞直接完成 → `TestR04ReleaseVsPut` FAIL；
- `Reconcile` 未阻塞并写回 `99→1`（覆盖并发引用）→ `TestR04ReconcileVsPut` FAIL。见 [red-baseline-r04.txt](red-baseline-r04.txt)。

### 绿（修复后）
- `TestR04PutVsGCReuseExpired`：GC 在 Put 持摘要锁期间被阻塞，最终 `Removed=0`、ref_count=1、对象字节完整；
- `TestR04ReleaseVsPut`：Release 阻塞至 Put 完成，最终 ref_count=1、对象存在；
- `TestR04ReconcileVsPut`：Reconcile 阻塞并锁内重读，最终 ref_count=1、对象存在。
- 三个测试 + `internal/migrate`/`internal/registry` 全量 PASS（见 [green-tests.txt](green-tests.txt)）。

## 3. S-04：Makefile / backup / restore 参数安全

### 修复
- Makefile：`APPLY`/`EXECUTE`/`ALLOW_PARTIAL`/`SKIP_STORAGE` 仅接受 `0|1`（默认 0），非法值在**运行命令前** exit 2；`LIMIT` 必须正整数并真正传 `-limit`；`OUT` 变量生效（`BACKUP_OUT=$(if $(OUT),$(OUT),~/yaji-backups/<UTC>)`）；`p1-backfill` 传 `-skip-storage`/`-allow-partial`/`-limit`；`p1-gc`/`p1-gc-reconcile` 的 `EXECUTE=1` 才传 `-execute`，`OLDER_THAN` 校验格式。
- `scripts/restore.sh`：**首次破坏性操作前**（任何 compose up / pg_restore / 卷写入）渲染 compose JSON，核对 postgres/rustfs 的**实际运行期卷名**必须等于 `${PROJECT}_yaji-postgres` / `${PROJECT}_yaji-rustfs`；拒绝 bind mount、external 卷、非本项目卷、与备份来源相同 project、已有容器、已有目标卷。
- `scripts/backup.sh`：project 字符校验；`--project` 与 env `YAJI_COMPOSE_PROJECT` 不一致时在停写前拒绝；脚本默认 compose 路径修正为仓库根 `../docker-compose.yml`。
- `docs/p1-migration-runbook.md`：停写步骤改为**只停 app/frontend（或 yajid/预览进程），不停 PostgreSQL/RustFS**；备份默认路径在仓库外；说明 restore 卷哨兵。

### 负控证据（exit 非零且首次破坏前停止）
- `make p1-backfill APPLY=2` / `make p1-gc EXECUTE=2` / `make p1-gc LIMIT=abc` / `SKIP_STORAGE=2` / `make restore PROJECT=yaji` → 均 exit 2，未执行 go/docker；见 [s04-negative.txt](s04-negative.txt)。
- `backup.sh --project` 与 env 不一致 → exit 1，rustfs 仍在运行（未停写）；见 [backup-project-mismatch.txt](backup-project-mismatch.txt)。
- restore override 挂 external 旧卷 → exit 1，`containers=0 volumes=0`；见 [restore-sentinel-bad.txt](restore-sentinel-bad.txt)。
- restore 目标已有卷 → exit 1（`已有数据卷；恢复只允许空实例`），零容器；见 [restore-sentinel-existing.txt](restore-sentinel-existing.txt)。
- 正常项目专属卷渲染 → `卷校验通过`（**已用唯一端口 55482/59160 复核**，preflight 通过后进入 `pg_restore`，因 fake dump 按预期失败；无端口冲突、未挂旧卷）；见 [restore-sentinel-good.txt](restore-sentinel-good.txt)。
- `make backup OUT=/tmp/r2-drill/out-evidence` → exit 0，备份写入指定 OUT；见 [s04-backup-out.txt](s04-backup-out.txt)。

## 4. 总结与限制
- R-03/R-04 均为“baseline 红 → 修复绿”，红证据来自 `6093923` 同测试/同 CLI；S-04 参数/哨兵负控均在首次破坏性操作前非零退出。
- 真实验证命令：`go build ./...`、`go vet ./...`（当前 exit 0）、`go test ./internal/migrate ./internal/registry`（独立 scratch 库/桶）全 PASS；CLI 故障注入、0007 升级→备份→恢复链已跑通。
- 未 commit；本目录只含脱敏命令输出（不含 DB dump/对象字节/密钥）。演练 project `yaji-p1-r2`/`yaji-p1-r2r` 与 `/tmp/r2-drill` 为临时资源，复核后可清理。
