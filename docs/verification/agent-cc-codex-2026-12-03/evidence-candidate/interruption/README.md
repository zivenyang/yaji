# AR-2 跨存储中断与原键续办：进程级证据索引

本目录保存 **task-7 / AR-2 跨存储中断与原键续办** 与 **task-11 / AR2-FIX**（complete 短租约与启动清退 claim）的隔离进程级证据。

| 项 | 值 |
|---|---|
| 最新证据（AR2-FIX 复核） | [`20261203T-ar2fix-0810Z/`](20261203T-ar2fix-0810Z/) |
| 最新结论 | **PASS（PASS=67 / FAIL=0）**；原 57 项 0 回归 + S1C 新增 10 项 |
| 绑定 | `HEAD=cf2cb68dbe9d0201ba3cb050a4b80fd688749beb`（`fix(uploads): recover crashed completion claims with short lease`），运行期 `backendDirtyFiles=0`（干净工作树） |
| 基线证据（修复前 57 项） | [`20261203T0705Z-ar2/`](20261203T0705Z-ar2/)（HEAD=3c18e12，PASS=57 / FAIL=0；其 `supplementary-scope-notes.md` 记录的缺口已在 AR2-FIX 中修复并由最新 run 复核） |
| 复跑入口 | `bash scripts/interruption-ar2.sh --run-id <新ID>`；`--only s1c` 可单跑 claim 修复用例 |
| 清理 | 最新 run：`project=yaji-p4-ar2int-c2dd9d74，composeDownRc=0，containers=0 volumes=0 network=0`（见 `cleanup.txt`）；基线 run 同样已清理 |

## 最新 run（20261203T-ar2fix-0810Z）

- `checks.txt`：67 项全 PASS；`result.txt`/`result.json` 含分组与明细；`metadata.txt` 记录 HEAD/headSubject/backend dirty/diff SHA/编排与夹具 SHA。
- `regression-vs-20261203T0705Z-ar2.txt`：基线 57 个 checkId 在新 run 中 `missingOrNotPassInNew=0`、`regressedToFAIL=0`；新增 10 个 checkId 为 S1C（`AR2-S1C-01..08` + `AR2-CRASH-S1C` + `AR2-RESTART-S1C`）。
- `scenario-1c-no-idem-complete-kill/`：**无幂等键 complete** 的终态事务中 SIGKILL →
  - 崩溃前：`pending|ucm_e8110...|117`（短租约剩余约 2m，来自 `YAJI_UPLOAD_COMPLETION_LEASE`）；
  - 崩溃后：`pending|ucm_e8110...|future`（未过期 claim 残留，修复前现场）；
  - 重启 yajid：`启动清退遗留上传完成代次 count=1`（日志计数 0→1），DB 立即变为 `pending|<none>`；
  - 原 uploadId 立即重试（无幂等键，`retryElapsedMs=125`）→ `uploaded|ucm_gilgh...`（新完成代次接管旧 claim）；`retry-latency.txt` 记录旧/新 claim、耗时与启动清退计数；
  - 重复 complete（无幂等键）幂等返回 uploaded；`create_version` 唯一版本 `ver_r9cp...`、upload `used|ver_r9cp...`、MCP 回执一致；`transfer.upload_complete=1`、`version.create=1`，无重复审计。

## 覆盖与证据位置（最新 run）

| 任务要求 | 场景 | 证据 |
|---|---|---|
| 1) put_grant 槽位写入后、complete/消费前 SIGKILL；重启后无半登记、原键可重试 | S1 | `.../scenario-1-putgrant-kill/` |
| 1) 旧单包 PUT 写 RustFS 后、业务提交中进程退出；责任不丢、原键重试 | S1L | `.../scenario-1l-legacy-kill/` |
| 2) create_version 消费事务注错 / DB 连接中断 / SIGKILL / 响应丢失 | S2A–S2D | `.../scenario-2*/` |
| 2/AR2-FIX) 无幂等键 complete 终态事务中 SIGKILL → 重启立即原键重试、唯一版本、无重复审计 | S1C | `.../scenario-1c-no-idem-complete-kill/`（`claim-release.txt`、`retry-latency.txt`） |
| 3) complete 与撤销/停用竞态 | S3A–S3C、S5 | `.../scenario-3-complete-vs-revoke/`、`.../scenario-5-complete-vs-disable/` |
| 4) 缺片 → 补齐 → 原键 complete | S4 | `.../scenario-4-missing-part/` |

每个场景目录含：`db.txt`（SQL 与 PG 行事实）、`objects.txt`（RustFS key/大小/SHA 核对）、`steps.log`（MCP/HTTP 响应摘要，无凭据）；SIGKILL 场景另含 `crash.txt`。

## 脱敏与边界

- access/refresh token、PUT 授权 token、Cookie、连接串只存在于 `/tmp` 运行目录（chmod 600）；证据只写 uploadId/versionId/SHA/状态/退出码等脱敏摘要；结束运行 `ga_redact_gate_dir` + 通用凭据模式扫描（`residualHits=0`）与 ga-lib 已知 secret 泄漏审计。
- 两个 run 均未修改 `backend/**`、未 `git commit`、未接触 `yaji-ga`/生产数据；最新 run 的产品代码即提交 `cf2cb68`（AR-2 修复）。
