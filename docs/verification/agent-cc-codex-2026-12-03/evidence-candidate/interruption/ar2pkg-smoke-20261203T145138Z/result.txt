# AR-2 跨存储中断与原键续办：进程级证据

> 本 run 使用 **实际解包发行镜像**（package-stack.sh）执行中断/续办与容量 smoke。

- runId：`ar2pkg-smoke-20261203T145138Z`
- 结论：**PASS**（PASS=22 FAIL=0，共 22 项断言）
- git HEAD：`b67457bb9bda6b1728d3568f7a45f475199143d8`（分支 `candidate/remote-mcp-20261203`；运行期 HEAD + 工作树状态，详见 metadata.txt / git-status.txt；AR-1/AR-6 修复已在 HEAD 提交中）
- 时间：2026-12-03T14:52:04Z → 2026-12-03T14:52:16Z
- 实际运行：**发行包解包镜像**（package-state 模式；无宿主 go build）
  - package/archive：`0.2.0-rc2.20261203` / `f9f0d4f5ad81ea6def32b1df3677ae8b294c00ab66a0c9a436902cfb0abac4af`
  - package git：`acee7b8e1cce692f7e7c537a6bbf78689f88fbfa`（dirty=0）；当前脚本 HEAD：`b67457bb9bda6b1728d3568f7a45f475199143d8`
  - 实际 image：app `sha256:9c9015112f89d4c0dbfc114d157c2edcc23bf767613cbbf4d0d73a572e4f7cb8`；frontend `sha256:805dabc44dcd79ef2c85a2c5bf330fc25973bd84959a221df41f8aad523e7100`；migration head=
  - TLS：`https://127.0.0.1:58929`；CA sha256=`82c46ea959f25548bed62dac3bb4de8543d3375e3567eb5199c5da394e263e23`
- 隔离：独立发行包包栈（随机端口/卷/库/桶 + 自签 CA 的 TLS edge），不接触 yaji-ga/生产数据
- 清理：packageStack=yaji-gapkg-b0891df8；packageStackDownRc=0；containers=0 edgeContainers=0 volumes=0 network=0

## 场景与断言

| 场景 | 说明 | PASS | FAIL |
|---|---|---|---|
| AR2-S1 | S1 put_grant 槽位登记后/complete 前 SIGKILL，重启原键续办 | 11 | 0 |
| AR2-CRASH | SIGKILL/docker kill 证据 | 1 | 0 |
| AR2-RESTART | 重启就绪/实例/head 匹配证据 | 1 | 0 |
| AR2-IMG | 实际运行镜像 ID 与包清单绑定 | 2 | 0 |
| AR2-PKG | 发行包 archive SHA / VERSION 绑定 | 2 | 0 |
| AR2-MIGRATION | 迁移 head=19 绑定 | 1 | 0 |
| AR2-TLS | TLS 入口 healthz/实例绑定 | 1 | 0 |
| AR2-CLEANUP | 隔离栈/包栈清理无残留 | 1 | 0 |
| SEC-LEAK | 证据凭据泄漏审计 | 1 | 0 |

## 断言明细

- [PASS] `AR2-IMG-APP-ID` 运行 app 容器 image ID 与包 images.manifest.tsv 一致
- [PASS] `AR2-IMG-FRONTEND-ID` 运行 frontend 容器 image ID 与包 images.manifest.tsv 一致
- [PASS] `AR2-PKG-VERSION` 包 VERSION 绑定（version/git_commit/git_dirty）
- [PASS] `AR2-PKG-ARCHIVE-SHA` 发行包 archive SHA-256 绑定
- [PASS] `AR2-MIGRATION-HEAD` 实际镜像数据库迁移 head=19
- [PASS] `AR2-TLS-HEALTH` TLS 入口 healthz=200 且实例 ID 匹配
- [PASS] `AR2-S1-01` 槽位已登记、暂存对象责任台账无孤立项
- [PASS] `AR2-S1-02` RustFS 暂存对象存在且 SHA-256 与声明一致
- [PASS] `AR2-S1-03` kill 前无版本、未写完成审计
- [PASS] `AR2-CRASH-S1` docker kill --signal KILL 生效（exitCode=137，healthz=000）
- [PASS] `AR2-S1-04` 崩溃后无半登记（pending + 槽位 1 + 无孤立/版本 + 对象在）
- [PASS] `AR2-RESTART-S1` 实际镜像 app 容器重启就绪（新 StartedAt；healthz=200；instance/head=19 匹配）
- [PASS] `AR2-S1-05` 重启后状态/槽位/对象保持（原键可续办）
- [PASS] `AR2-S1-06` 重启后 MCP 状态查询为 pending（可续办）
- [PASS] `AR2-S1-07` 原 uploadId + 原幂等键 complete 成功且只写一次审计
- [PASS] `AR2-S1-08` create_version 成功：唯一版本、upload used、回执 versionId 一致
- [PASS] `AR2-S1-09` 同键重放返回原版本（idempotentReplayed=true），没有第二个版本
- [PASS] `AR2-S1-10` 重复 complete 幂等重放，不重复写审计
- [PASS] `AR2-S1-11` 消费后暂存对象回收、无孤立台账、回执行不再持有字节引用
- [PASS] `AR2-CLEANUP` 实际解包包栈 down 清理完成，container/volume/network 无残留（yaji-gapkg-b0891df8）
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
