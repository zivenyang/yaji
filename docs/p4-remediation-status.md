# P4 GA 复评整改状态（2026-12-02）

**结论：** 独立复评 `REJECT`（候选 `e04a594`，报告 `docs/review/p4-independent-review-2026-12-02.md`）的 P0/P1 已大部分关闭；**但仍有 BLOCKED 项，当前不得宣布 GA**。整改候选产品代码 `1c9ca41`；最终独立复评尚未进行。

## 1. 关闭项与证据

| 发现 | 整改 | 证据 |
|---|---|---|
| P0-01 恢复目标可能覆盖旧库 | `restore.sh` 渲染+实际 Docker 对象双重校验（local 命名卷、target、无 driver_opts/external/name 覆盖）、实际 PGDATA/空库校验、`pg_restore --single-transaction` 无 `--clean`、源备份 SHA 复核、失败清理；新增 `--preflight-only` | `docs/verification/p4/remediation-data-*`、`remediation-data-guards-*` |
| P0-02 安全 public 无法启动 | 后端支持 `YAJI_DATABASE_URL`/`YAJI_DB_SSLMODE`/`YAJI_DB_SSLROOTCERT`，public 只接受 require+；真实隔离 TLS PostgreSQL（自签 CA、verify-full）启动 public yajid 成功，disable 负控 exit1 | `docs/verification/p4/remediation-backend-20261202T130325Z/` |
| P1-01 正式升级/回滚不兼容旧包 | upgrade/rollback 兼容基线与 5 列 manifest、旧包无 verify-install、实际运行镜像/卷锚点、env+镜像锁定、失败自动回退；真实旧包→P4→旧→P4 实测 | `docs/verification/p4/remediation-release-20261202T133130Z/` |
| P1-02 readiness 假绿 | `/healthz?mode=ready`，verify-install 解析顶层 status/dependencies；停 S3/worker error/malformed 均 FAIL；`--self-test` 12/12 | 同上；`remediation-data-*` |
| P1-03 门禁假 PASS | ga-lib 统一原子 finish/计数/必跑 ID/无 SKIP；ga-docker-smoke 禁止吞失败；YAJI_SMOKE_FULL=0 负控被判失败；新增 gate-selfcheck 24/24 | `docs/verification/p4/20261202T125700Z-remediation/` |
| P1-04 恢复验证范围假绿 | verify-storage 全量版本清单（含无 dist/manifest）、缺件/预算/漂移/publicImpact；verify-restore fail-closed、owner/匿名双路径；历史缺口如实报告 | `remediation-data-*` |
| P1-05 dry-run 写/GC 误删风险 | dry-run 不建桶；GC/孤儿删除前同锁核实际版本引用与真实归零时间，异常逐候选跳过；真实 RustFS 负控 | `remediation-data-*` |
| P1-08 OAuth/MCP 边界 | MCP 仅 Bearer；Cookie 拒绝；OAuth grant=请求∩注册∩会话；注册/授权登录/token 限流；admin scope+role 双条件；集成测试通过 | `backend/internal/api/mcp_auth*`、`oauth/scope_test.go`、integration evidence |
| P1-09 日志/证据脱敏 | nginx access log 字段白名单（无 IP/Referer/UA/query），错误日志降噪；QA 合成秘密 9/9 无泄漏；证据 cookie jar 不再入库 | `remediation-release-*`、QA `log-redaction/` |
| P1-10 契约/老 runner/浏览器 | MCP schema+readOnly golden；P1/P2/P3 standalone 实跑 PASS；浏览器真实 iframe/Issue 详情/320 组合 484 断言 | `docs/verification/p4/20261202T125700Z-remediation/` |
| P1-11 Agent 指南下载协议 | llms/Agent kit 改为 `url` + 绑定当前授权 + 核对 SHA；zip 重建 | `web/public/llms.txt`、Agent kit |
| P1-12 证据可追溯 | 证据目录 `.gitignore` 允许原始 log；CANDIDATE/MANIFEST/EVIDENCE-INDEX；最终候选 clean SHA 待复评冻结 | `20261202T125700Z-remediation/EVIDENCE-INDEX.md` |
| 继承：Git 导入符号链接逃逸 | EvalSymlinks 根校验 + 合成文件负控 | `backend/internal/gitimport/` |
| 继承：统计水位/dry-run 写状态 | 清理额外 5 分钟安全窗口；dry-run 失败不写 job 状态 | `backend/internal/stats/cleanup.go`、`cmd/yaji-analytics` |

## 2. 仍 BLOCKED（不得写 PASS）

> **P1-07 覆盖说明：** manual 审批已由最终集成测试 `TestAgentFirstPublicApproval`（manual 模式）PASS 覆盖；mirror healthy 由 fresh e2e 的 `p2-mirror-e2e` 40/0 与真实 proxy 链覆盖；发行 compose/env 已透传 `YAJI_PUBLISH_REVIEW`/`YAJI_MIRROR_STATUS_URL`。剩余仅为“发行介质上的现场组合”未单独截图，不再列为 P1。

1. **历史数据缺口**：真实 0015 备份仍有 22 个被版本引用的缺 blob 行、92 个无 dist/manifest 的遗留版本（publicImpact 11 版本/8 个公开作品，含 seed/dev 夹具）；`verify-storage` 已 fail-closed 并列出，需数据所有者按 `docs/historical-data-remediation.md` 修复/重传/下架/具名接受，不得自动删除。
2. **最终独立复评**：候选 `ae86304`（产品 `1c9ca41`）已具备 clean 证据、完整离线包、失败自动回退与 TLS public；G21/G22 仍需新的独立复评签字，旧 APPROVE/REJECT 不可复用。

## 3. 当前状态

- 产品代码：`1c9ca41`（后续提交为脚本/文档/证据）；最终整改证据：`docs/verification/p4/remediation-1c9ca41/`（docker-smoke PASS 8/8；完整离线包 `dist/yaji-release-0.1.0-ga-arm64.tar.gz` 已构建并隔离安装 verify-install PASS 15/0；发行 compose + TLS PG public readiness PASS）；integration PASS 见 `docs/verification/p1-remediation/integration-runs/remediation-final/`。
- 当前 HEAD `7d972c4` 为 docs/证据；产品代码 `1c9ca41`。独立复评 `docs/review/p4-remediation-review-7d972c4.md` 结论 **代码/运维 P0=0/P1=0 APPROVE**；G22 仍因历史数据所有者未签 BLOCKED。
- `make verify` PASS、`test-integration` PASS；`ga-docker-smoke` 最终镜像待重跑。
- 不允许把本文件或历史 APPROVE 当作 GA 签字；用户/运维具名接受残留风险后才可关闭 G22。
