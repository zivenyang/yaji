# AR-2 跨存储中断与原键续办：进程级证据

> 本 run 使用 **实际解包发行镜像**（package-stack.sh）执行中断/续办与容量 smoke。

- runId：`ar2-pkg-final-20261203T145414Z-cap2`
- 结论：**FAIL**（PASS=9 FAIL=3，共 12 项断言）
- git HEAD：`b67457bb9bda6b1728d3568f7a45f475199143d8`（分支 `candidate/remote-mcp-20261203`；运行期 HEAD + 工作树状态，详见 metadata.txt / git-status.txt；AR-1/AR-6 修复已在 HEAD 提交中）
- 时间：2026-12-03T14:55:01Z → 2026-12-03T14:55:04Z
- 实际运行：**发行包解包镜像**（package-state 模式；无宿主 go build）
  - package/archive：`0.2.0-rc2.20261203` / `f9f0d4f5ad81ea6def32b1df3677ae8b294c00ab66a0c9a436902cfb0abac4af`
  - package git：`acee7b8e1cce692f7e7c537a6bbf78689f88fbfa`（dirty=0）；当前脚本 HEAD：`b67457bb9bda6b1728d3568f7a45f475199143d8`
  - 实际 image：app `sha256:9c9015112f89d4c0dbfc114d157c2edcc23bf767613cbbf4d0d73a572e4f7cb8`；frontend `sha256:805dabc44dcd79ef2c85a2c5bf330fc25973bd84959a221df41f8aad523e7100`；migration head=
  - TLS：`https://127.0.0.1:60159`；CA sha256=`b0270c697ff904d01fef2edb061f92ccf163a8176778bfa73f03b6281404aab1`
- 隔离：独立发行包包栈（随机端口/卷/库/桶 + 自签 CA 的 TLS edge），不接触 yaji-ga/生产数据
- 清理：packageStack=yaji-gapkg-89156d23；packageStackDown=skipped(keep)

## 场景与断言

| 场景 | 说明 | PASS | FAIL |
|---|---|---|---|
| AR2-IMG | 实际运行镜像 ID 与包清单绑定 | 2 | 0 |
| AR2-PKG | 发行包 archive SHA / VERSION 绑定 | 2 | 0 |
| AR2-MIGRATION | 迁移 head=19 绑定 | 1 | 0 |
| AR2-TLS | TLS 入口 healthz/实例绑定 | 1 | 0 |
| AR2-CAP | 实际解包镜像容量 smoke（8 并发混合上传） | 1 | 3 |
| SEC-LEAK | 证据凭据泄漏审计 | 1 | 0 |

## 断言明细

- [PASS] `AR2-IMG-APP-ID` 运行 app 容器 image ID 与包 images.manifest.tsv 一致
- [PASS] `AR2-IMG-FRONTEND-ID` 运行 frontend 容器 image ID 与包 images.manifest.tsv 一致
- [PASS] `AR2-PKG-VERSION` 包 VERSION 绑定（version/git_commit/git_dirty）
- [PASS] `AR2-PKG-ARCHIVE-SHA` 发行包 archive SHA-256 绑定
- [PASS] `AR2-MIGRATION-HEAD` 实际镜像数据库迁移 head=19
- [PASS] `AR2-TLS-HEALTH` TLS 入口 healthz=200 且实例 ID 匹配
- [FAIL] `AR2-CAP-01` 8 并发混合生命周期全部成功、错误率 0、HTTP 5xx=0（harnessExit=0 ok=False success=0 errors=8 http5xx=0）
- [PASS] `AR2-CAP-02` 实际镜像容量 smoke p95 ≤ 15000ms（本机保守阈值）
- [FAIL] `AR2-CAP-03` app 容器 RSS 峰值已采样且 ≤ 2048MiB（docker stats 1s 采样）（rssPeakMiB=0.0 samples=0）
- [FAIL] `AR2-CAP-04` 混合并发分项：4 单包 + 4 个 4 片生命周期均成功（successSingle=0 successMultipart=0）
- [PASS] `AR2-SECRET-SCAN` 证据目录通用凭据模式扫描无残留
- [PASS] `SEC-LEAK` 证据目录无运行时 secret 泄漏

## 证据文件

| 文件 | 内容 |
|---|---|
| `commands.log` / `command.txt` / `commands.txt` | 实际执行命令与退出码 |
| `run.log` | 全量运行日志（脱敏） |
| `metadata.txt` / `git-head.txt` / `git-status.txt` | 绑定 git SHA、工作树状态、环境版本 |
| `scenario-*/db.txt` | 每个场景的 SQL 与 PG 行事实（uploads/upload_slots/upload_orphan_objects/work_versions/idempotency_keys/audit） |
| `scenario-*/objects.txt` | RustFS 对象清单/SHA 证据 |
| `scenario-*/steps.log` | MCP/HTTP 响应摘要（无凭据） |
| `scenario-*/crash.txt` | SIGKILL 的 pid/signal/waitStatus/healthz 与重启记录 |
| `scenario-*/claim-release.txt` | yajid 启动清退遗留完成代次的日志（S1C） |
| `scenario-*/retry-latency.txt` | S1C 旧/新完成代次与重启后立即重试耗时 |
| `backend-diff-stat.txt` | 运行期未提交 backend 修复的 diff stat（绑定工作树） |
| `sanitization.txt` | 凭据模式扫描与脱敏结果 |
| `cleanup.txt` | 隔离 project 清理与残留核对 |
| `logs/yajid.log` | 隔离 yajid 运行日志（结束时归档） |
| `artifacts/harness.py` | 本次运行使用的 RPC 夹具副本（仅标准库；凭据不落证据） |

## 判定口径

- 仅 PASS 计通过；FAIL 逐条列出；BLOCKED/未执行项不写成 PASS。
- 「原键」指相同 `uploadId` + 相同幂等键（MCP `_meta.idempotency_key`）；旧单包 PUT 指相同会话 URL + 同一实例 API Bearer + 相同字节。
- 进程级证据使用真实 HTTP + 真实 PostgreSQL/RustFS（非 httptest、非 fake origin），通过 SIGKILL、DB 事务注错、pg_terminate_backend、客户端断连注入中断。
