# AR-3 上传对象回收：持久认领协议与统一生命周期（证据索引）

- **任务：** GA 收口 AR-3（“回收选中对象后、实际删除前写入方并发登记”窗口；API/后台/yaji-admin/stats 生命周期统一）。
- **分支/基线：** `candidate/remote-mcp-20261203`，HEAD `dd3d6ae446f0`（工作树含并行 agent 未提交改动；本证据绑定由 capacity 脚本记录的 productTreeDiffSha）。
- **本目录 run ID：** `20261203T123205Z`（新目录，未覆盖任何既有证据；所有隔离资源已清理，0 残留）。
- **结论：** 确定性两种顺序断言、删除失败/结果不明续办、dry-run 零写、无前台请求时后台推进、短长稳均通过；聚焦 capacity `PASS（含 NOTE）26/14/0`。**完整长稳/floor+cap 预算钳位栈/真实公网入口未在本轮执行**（见“限制”），不据此宣称 AR-3 整体 PASS。

## 1. 交付内容

### 1.1 只增迁移

- `backend/migrations/0018_upload_object_claims.sql`（sha256=`9dcd0bfa087345c18a9953349fd7b5dbeb688e7ffacaf8a27d08da8b5c7b762b`）
  - `upload_orphan_objects` 新增 `claimed_at timestamptz`、`claim_token text`。
  - 部分索引 `upload_orphan_objects_claimable_idx (next_attempt_at) where claimed_at is null`；`upload_orphan_objects_claimed_at_idx (claimed_at) where claimed_at is not null`（租约接管扫描）。
  - 未修改 `0017`；contracttest `migrations.golden` 追加 0018 行、`migration_head.golden` 经并行 AR-5 收口为 19（0019 由 agent-2 追加，本任务只写 0018 行）。
- 关键错误码 `upload_object_reclaimed`（HTTP 409，`details.uploadId`）已登记 `contracttest/testdata/error_codes.golden`。

### 1.2 统一回收包 `backend/internal/uploadgc`

- `Reclaimer.Run(ctx, Options)`：短事务 `select ... for update skip locked` → 复核到期/租约 → 复核**无 slot/旧 part/uploads.storage_key 引用、无活跃 completion claim** → 条件更新持久认领（`claimed_at`/`claim_token`）；事务外做对象 I/O。
- `deleteObject`：**单对象删除有界超时**（`Options.DeleteTimeout`，默认 30s；测试可注入 300ms）——超时/取消按“结果不明”处理，不永久占用认领。
- 成功删除：`delete ... where key=$1 and claim_token=$2` CAS 销账。
- 失败/结果不明：`attempts+1`、指数退避（上限 15m）、`last_error`、清除认领；销账/退避记录使用独立于请求取消的短超时 ctx（`context.WithoutCancel`），客户端断开不丢责任。
- `ReleaseRegistration(ctx, store, key)`：登记事务内 `delete ... where key=$1 and claimed_at is null`，`RowsAffected != 1` 返回 `ErrReclaimed`。
- `ReestablishLateObject`：登记失败后重建/恢复迟到对象责任行（清除被抢注的 claim；行已被删除则插入新的立即到期责任行），保证任意交错下最终有一行未被认领的责任交给复扫。
- `DeleteObjectNow`：替换引用/立即删除路径也走同一“登记→认领→删除→失败退避”规则。
- dry-run：与执行共用同一可认领谓词，只读计数，零写。

### 1.3 协调点与生命周期收敛

- **API 写入登记**（同一事务内检查 `RowsAffected=1`，失败整体回滚，不登记槽位/引用）：
  - `backend/internal/api/uploads_putgrant.go`：`receiveIngressSlot`（put_grant 槽位）、`completePutGrantUpload`（multipart 拼装对象终态事务）。
  - `backend/internal/api/transfers.go`：旧单包 PUT、旧分片 PUT 登记。
  - 冲突返回 409 `upload_object_reclaimed`；迟到对象责任由 `ReestablishLateObject` 重建，由有界复扫删除。
- **API 后台复扫**：`Server.RunUploadLifecycleEvery`（暂存对象复扫 + 过期 PUT 授权 + 终态回执），由 `backend/cmd/yajid/main.go` 每 30s 启动；请求内 create/complete 仍做有界复扫。
- **yaji-admin `cleanup-uploads`**：`backend/cmd/yaji-admin/uploads.go` 的台账类别改用 `uploadgc`；dry-run 只读计数。
- **stats 保留清理**：`backend/internal/stats/retention.go` 上传类别合并台账候选/删除/失败（`orphanCandidates/orphanDeleted/orphanFailed`），dry-run 只读计数，失败保留可重试责任。

## 2. 确定性回归（先失败、后通过）

新文件 `backend/internal/api/uploads_reclaim_test.go`（隔离 PG + RustFS；顺序控制仅用测试侧对象存储包装器/上传行锁，不改产品路径）：

| 测试 | 覆盖 |
|---|---|
| `TestUploadReclaimRegistrationFirstKeepsCommittedObject` | A：登记先完成→注入到期台账+触发复扫后对象不得被删（complete 成功、槽位=1、台账未被认领） |
| `TestUploadReclaimClaimBeforeLateRegistrationRejected` | B：回收已认领、`Blob.Delete` 未完成窗口→迟到写入 409 `upload_object_reclaimed`、槽位=0、授权未被消费；迟到对象责任重建并由复扫销账 |
| `TestUploadReclaimLateObjectTrackedAndRescanned` | 回收完全结束后迟到字节才落盘→不得登记、责任行重建、有界复扫删除 |
| `TestUploadReclaimDeleteFailureKeepsResponsibility`（明确失败/结果不明两个子测） | 删除失败/结果不明→attempts+1、退避、claim 清除、last_error；退避期内不重复删除；恢复后销账 |
| `TestUploadReclaimDeleteTimeoutBounded` | 对象 I/O 悬挂时 300ms 注入超时→按失败保留责任（不需要等 5m 租约），恢复后销账 |
| `TestUploadReclaimDryRunZeroWrite` | dry-run 只读计数：不认领、不删对象、不写台账；execute 对照能推进 |
| `TestUploadReclaimBackgroundAdvancesWithoutFrontendRequests` | 无任何前台请求，仅后台 ticker 复扫清除迟到对象 |

- **修复前失败证据（旧实现开关，仅用于验证，已从工作树移除）：** `docs/verification/p1-remediation/integration-runs/ar3-prefix-legacy3-20261203T115903Z/`
  - 预期失败 2 项：`TestUploadReclaimClaimBeforeLateRegistrationRejected`（迟到写入得到 200 而非 409）、`TestUploadReclaimLateObjectTrackedAndRescanned`（回收后迟到写入仍登记成功）。其余 5 项通过。
  - 复现命令带临时环境变量 `YAJI_AR3_LEGACY_REGISTRATION=1`（已移除，当前源码无该开关）。
- **修复后通过证据：** `docs/verification/p1-remediation/integration-runs/ar3-postfix2-20261203T122010Z/`（8 个顶层/子测试全部 PASS，exit 0）。
- **上传/传输回归（旧 Web/旧 Agent/put_grant/并发/中断）：** `docs/verification/p1-remediation/integration-runs/ar3-uploadreg-20261203T122240Z/`（PASS，exit 0）。

## 3. 容量/故障聚焦子集（本次新 run）

- 证据目录：`docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/capacity/ar3-cap-final4-20261203T123205Z/`
- 命令：`bash scripts/capacity-ar3.sh --run-id ar3-cap-final4-20261203T123205Z --focus reclaim --soak-seconds 25`（exit 0）
- 判定：`OVERALL=PASS（含 NOTE） PASS=26 / NOTE=14 / FAIL=0`；清理 0 残留；运行前后凭据扫描 0 命中。
- 关键检查：
  - `CAP-RECLAIM-REG-FIRST`：登记先完成→复扫不删已引用对象（complete 成功、槽位=1）。
  - `CAP-RECLAIM-LATE-WRITE`：回收先认领（Blob.Delete 未完成的确定性窗口）→迟到写入 409、槽位=0。
  - `CAP-RECLAIM-BACKGROUND`：无前台请求时后台 ticker 2.1s 清除迟到对象（预算 75s）。
  - `CAP-RECLAIM-DELETE-FAILURE`：`KeyTooLongError` 真实 400→责任保留（attempts=1、退避、claim 清空、last_error），失败不阻塞同批其它责任行，修复 key 后复扫推进。
  - `CAP-RECLAIM-UNKNOWN`：`docker pause` 悬挂对象 I/O + 客户端短超时→认领/责任保留，依赖恢复后同一复扫销账。
  - `CAP-BOUNDARY-LEGAL`：10MiB 临界单包 + 15.7MB/4 片合法包全生命周期通过。
  - `CAP-CLEANUP-DRYRUN`：cleanup-uploads dry-run 候选=5、删除=0、行计数不变（零写）。
  - `CAP-SOAK`：25s 短长稳 24 迭代、0 失败；`CAP-LONG-SOAK` 注明完整长稳未执行。
  - 指标：RSS 峰值 175.5MiB、CPU 峰值 74.9%、PG 连接峰值 18（NOTE：含采样连接，未耗尽）、PG 等待峰值 17、/tmp 最小可用 ~6.97GB、对象 I/O 容器近似（netRx 407MB/netTx 280MB）、待清对象年龄峰值 0s（NOTE）。
  - NOTE（不写 PASS）：`CAP-BUDGET-SKIPPED`（focus 未起 floor/cap 预算钳位栈）、`CAP-EDGE-PROXY`、`CAP-RES-PG`、`CAP-RES-TMP`、`CAP-RES-GOROUTINES`（无 pprof）、`CAP-OBJECT-IO`、`CAP-S3-SLOW`（慢盘/容量耗尽未测）、`CAP-APM`。
- 脚本扩展（`scripts/capacity-ar3.sh`）：新增确定性回收顺序、删除失败/结果不明、后台推进、临界合法包、可配长稳（`--soak-seconds`/`CAP_SOAK_SECONDS`）与 `--focus reclaim` 聚焦模式；采样新增 PG 等待/待清对象年龄/临时盘可用；保留既有混合并发、慢客户端、dry-run、429/413/预算/会话边界与脱敏扫描。

## 4. 验证命令与退出码

见 `commands.txt`（本轮实际执行）。摘要：
- `YAJI_DISABLE_INTEGRATION=1 go test ./... -count=1` → 0
- `YAJI_DISABLE_INTEGRATION=1 go test ./internal/architecture ./internal/contracttest -count=1` → 0
- `go vet ./internal/api ./internal/uploadgc ./internal/stats ./cmd/yaji-admin ./cmd/yajid ./internal/app` → 0
- `go build ./...` → 0；`gofmt -l`（受影响包）→ 无输出
- 隔离集成（`scripts/test-integration.sh`，`YAJI_TEST_ISOLATION=1`）：修复后回收回归 exit 0；上传/传输回归 exit 0；修复前旧实现开关运行 exit 1（预期 2 项失败，作为回归有效性证明）
- 聚焦容量（`--focus reclaim --soak-seconds 25`）exit 0

## 5. 限制与待办（不写 PASS）

1. **完整容量矩阵未重跑**：本轮为聚焦子集（仅 main 栈）；floor/cap 预算钳位（100MiB/1GiB 钳位）需去掉 `--focus` 完整运行。
2. **完整长稳未做**：脚本已支持 `CAP_SOAK_SECONDS=<秒>`；本轮仅 25s 短长稳。多实例/连接池耗尽/百万级事件/对象级 I/O 计数器仍未测（脚本记录 NOTE）。
3. **真实入口未重跑**：容量验证为隔离 loopback 直连应用层，未覆盖真实 TLS/nginx 入口的 413/429/慢客户端（沿用既有 TLS 证据，不替代本轮）。
4. **stats 保留清理 execute 路径**未单独做隔离集成（dry-run 零写与共用 uploadgc 规则已由单测/容量 cleanup dry-run 覆盖）；建议随最终候选全量集成一并跑。
5. **`docs/api-contract.md` §1.1** 尚未列 `upload_object_reclaimed`（契约测试只校验文档→源码方向，当前不失败；该文档正由并行 agent 修改，未在本任务范围内写入，建议 lead 统一补一行）。
6. **scope 外必要改动**：`backend/cmd/yajid/main.go` 新增 2 行启动 `RunUploadLifecycleEvery`（“无前台请求时后台推进”所必需；其余交付文件均在任务写范围内）。
7. 运行期使用合成数据与独立 compose project/随机端口/独立库/桶/卷；证据仅含脱敏聚合结果，无 OAuth token、PUT 授权、Cookie、DB/S3 密码。

## 6. 证据文件

- `capacity-checks.txt`、`capacity-result-summary.json`、`capacity-driver-main.log`
- `go-reclaim-regression-result.txt`、`go-reclaim-regression-metadata.txt`、`post-fix-test-list.txt`
- `go-upload-regression-result.txt`
- `pre-fix-expected-failures.txt`（旧实现开关下的 2 项预期失败）
- `commands.txt`
- 完整 canonical 证据仍在上述 integration-runs / capacity 目录（未覆盖旧证据）。
