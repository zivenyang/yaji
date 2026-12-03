# AR-2 跨存储中断与原键续办：进程级证据索引

本目录保存 **task-7 / AR-2**、**task-11 / AR2-FIX**、**task-16 / AR2-FINAL** 的隔离进程级证据（真实 HTTP + 隔离 PostgreSQL/RustFS + 当前工作树 yajid）。

| 项 | 值 |
|---|---|
| 最新证据（最终候选重跑） | [`20261203T-final-0852Z/`](20261203T-final-0852Z/) |
| 最新结论 | **PASS（PASS=68 / FAIL=0）**：原 57 项 0 回归 + AR2-FIX S1C 10 项 + S1L grace 语义 1 项 |
| 绑定 | `HEAD=f5fccd106fefd7a36384658eecf3f9a8dc84b42b`（`docs(verification): AR-2/AR-3/AR-5 gates pass; only AR-6 residual`），运行期 `backendDirtyFiles=0`；候选包 `dist/yaji-release-0.2.0-rc.20261203-arm64.tar.gz` sha256=`24f74415…`（summary gitCommit=f5fccd1, gitDirty=0）；实际 yajid 二进制 sha256=`5d58f746…` |
| 对照证据 1（AR2-FIX） | [`20261203T-ar2fix-0810Z/`](20261203T-ar2fix-0810Z/)（PASS=67/0，HEAD=cf2cb68） |
| 对照证据 2（修复前基线） | [`20261203T0705Z-ar2/`](20261203T0705Z-ar2/)（PASS=57/0，HEAD=3c18e12） |
| 复跑入口 | `bash scripts/interruption-ar2.sh --run-id <新ID>`；`--only s1c` 单跑 claim 修复用例 |
| 清理 | 最终 run：`project=yaji-p4-ar2int-a7634f1b，composeDownRc=0，containers=0 volumes=0 network=0`（见 `cleanup.txt`）；旧 run 均已清理 |

## 最新 run（20261203T-final-0852Z）

- `checks.txt`：68 项全 PASS；`result.txt`/`result.json` 分组与明细；`metadata.txt` 记录 HEAD/headSubject/backend dirty/候选包/yajid 二进制 SHA。
- `final-run-context.txt`：HEAD、`cf2cb68..f5fccd1` 产品 diff（含 `efe9d29` orphan grace、`1e33db0` 串行化等）、候选包信息、清理与语义变化说明。
- `regression-vs-20261203T0705Z-ar2.txt`：基线 57 个 checkId `missingOrNotPassInFinal=0`、`regressedToFAIL=0`。
- `regression-vs-20261203T-ar2fix-0810Z.txt`：上一轮 67 个 checkId `missingOrNotPassInFinal=0`、`regressedToFAIL=0`；新增仅 `AR2-S1L-05B`。
- S1C（无幂等键 complete 终态事务 SIGKILL）：崩溃前 `pending|ucm_…|117`（短租约 ~2m）→ SIGKILL → 崩溃后遗留 `future` claim → 重启日志 `启动清退遗留上传完成代次 count=1`、DB 立即 `pending|<none>` → 原 uploadId 立即重试 `retryElapsedMs=261` → `uploaded|ucm_oh2…`（新代次）；唯一版本、upload used、审计 `transfer.upload_complete=1`/`version.create=1`，无重复。详见 `scenario-1c-no-idem-complete-kill/{claim-release.txt,retry-latency.txt,db.txt}`。
- S1L（旧单包 PUT 崩溃恢复）适配本候选的 orphan grace 语义：崩溃后 responsibility 台账保留（grace 剩余 111s）；即时 `cleanup-uploads -execute` 不误删（candidates=0/deleted=0/orphans=1，uploaded 不受影响）；测试时钟推进 `next_attempt_at=now()` 后复扫 `deleted=1`、orphans=0、对象仅剩最终 1 个；消费后唯一版本、upload 行/对象清理。详见 `scenario-1l-legacy-kill/`。

## 覆盖（最终 run）

| 任务要求 | 场景 | 证据 |
|---|---|---|
| put_grant 槽位写入后、complete/消费前 SIGKILL；无半登记、原键可重试 | S1 | `.../scenario-1-putgrant-kill/` |
| 旧单包 PUT 写 RustFS 后、业务提交中进程退出；责任不丢、原键重试 | S1L | `.../scenario-1l-legacy-kill/`（grace 语义） |
| create_version 消费：事务注错 / DB 连接中断 / SIGKILL / 响应丢失 | S2A–S2D | `.../scenario-2*/` |
| 无幂等键 complete 终态事务中 SIGKILL → 重启立即原键重试、唯一版本、无重复审计 | S1C | `.../scenario-1c-no-idem-complete-kill/` |
| complete 与撤销/停用竞态 | S3A–S3C、S5 | `.../scenario-3-complete-vs-revoke/`、`.../scenario-5-complete-vs-disable/` |
| 缺片 → 补齐 → 原键 complete | S4 | `.../scenario-4-missing-part/` |

每个场景目录含：`db.txt`（SQL 与 PG 行事实）、`objects.txt`（RustFS key/大小/SHA 核对）、`steps.log`（MCP/HTTP 响应摘要，无凭据）；SIGKILL 场景另含 `crash.txt`。

## 脱敏与边界

- access/refresh token、PUT 授权 token、Cookie、连接串只存在于 `/tmp` 运行目录（chmod 600）；证据只写 uploadId/versionId/SHA/状态/退出码等脱敏摘要；结束运行 `ga_redact_gate_dir` + 通用凭据模式扫描（`residualHits=0`）与 ga-lib 已知 secret 泄漏审计。
- 所有 run 均未修改 `backend/**`、未 `git commit`、未接触 `yaji-ga`/生产数据；最终 run 的产品代码为 HEAD f5fccd1（工作树 backend 0 改动），与候选发行包同 gitCommit/gitDirty=0。
- 旧对照证据（0705Z、0810Z）原样保留。
