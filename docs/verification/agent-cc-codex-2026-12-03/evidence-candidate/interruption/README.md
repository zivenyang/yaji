# AR-2 跨存储中断与原键续办：进程级证据索引

本目录保存任务 **task-7 / AR-2 跨存储中断与原键续办** 的隔离进程级证据。

| 项 | 值 |
|---|---|
| 最终证据 | [`20261203T0705Z-ar2/`](20261203T0705Z-ar2/) |
| 结论 | **PASS（PASS=57 / FAIL=0）**，见 `result.txt` / `result.json` |
| 绑定 SHA | `3c18e122c534f1491e38aa6d98d9374d3299990b`（`candidate/remote-mcp-20261203`，AR-1/AR-6 修复已在该提交中；`backend/**` 工作树 0 改动） |
| 复跑入口 | `bash scripts/interruption-ar2.sh --run-id <新ID>`（固定/复用 `scripts/ga-isolated-stack.sh` 隔离保证） |
| 清理 | 本次全部隔离 project 已 `down -v`，container/volume/network 无残留（见 `cleanup.txt`） |

## 覆盖与证据位置

| 任务要求 | 场景 | 证据 |
|---|---|---|
| 1) put_grant 写入槽位后、complete/消费前 kill yajid；重启后查 `upload_slots`/`upload_orphan_objects`/对象，验证无半登记、原键可重试 | S1 | `20261203T0705Z-ar2/scenario-1-putgrant-kill/`（crash.txt、db.txt、objects.txt、steps.log） |
| 1) 旧单包 PUT 写 RustFS 成功后、业务提交前进程退出；重启后责任不丢、原键可重试 | S1L | `.../scenario-1l-legacy-kill/`（含 `admin-cleanup.json` 复扫证据） |
| 2) create_version 消费时 DB 事务失败 | S2A | `.../scenario-2a-consume-tx-error/` |
| 2) create_version 消费时 DB 连接中断（`pg_terminate_backend`） | S2B | `.../scenario-2b-db-connection/` |
| 2) create_version 消费时 SIGKILL yajid，重启后同键续办 | S2C | `.../scenario-2c-process-kill-consume/` |
| 2) 提交结果未知（请求已发送、响应丢失）后同键重试 | S2D | `.../scenario-2d-response-lost/` |
| 3) complete 与撤销竞态（撤销先提交/complete 先提交/消费先提交后撤销） | S3A/S3B/S3C | `.../scenario-3-complete-vs-revoke/` |
| 3) complete 与停用竞态；重新启用不复活旧凭据 | S5 | `.../scenario-5-complete-vs-disable/` |
| 4) 缺片 → 补齐 → 原键 complete 成功 | S4 | `.../scenario-4-missing-part/` |

每个场景目录均含：`db.txt`（SQL 与 PG 行事实）、`objects.txt`（RustFS 对象 key/大小/SHA 核对）、`steps.log`（MCP/HTTP 响应摘要，无凭据）；SIGKILL 场景另含 `crash.txt`（pid/signal/waitStatus/healthz/重启记录）。

## 阅读顺序

1. `20261203T0705Z-ar2/result.txt`：结论与 57 条断言明细。
2. `20261203T0705Z-ar2/metadata.txt`：git SHA、分支、`backendDirtyFiles`、编排脚本/夹具 SHA、隔离栈元数据。
3. 各场景 `db.txt` + `objects.txt` + `steps.log`：原始行事实与重试响应摘要。
4. `20261203T0705Z-ar2/sanitization.txt` 与 `cleanup.txt`：凭据扫描结果、清理与残留核对。

## 脱敏与边界

- access/refresh token、PUT 授权 token、Cookie、连接串只存在于 `/tmp` 运行目录（chmod 600），证据只写 uploadId/versionId/SHA/状态/退出码等脱敏摘要；结束后运行 `ga_redact_gate_dir` + 通用凭据模式扫描（`residualHits=0`）与 ga-lib 已知 secret 泄漏审计。
- 未修改 `backend/**`，未 `git commit`，未接触 `yaji-ga`/生产数据。
- `20261203T0705Z-ar2/supplementary-scope-notes.md` 记录的「complete 在途、且调用未带幂等键时完成代次占用至 `completion_expires_at`」属于**任务范围外观察**，未计入 PASS/FAIL，供 lead 裁决是否另立任务。
