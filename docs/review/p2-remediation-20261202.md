# 雅集 P2 独立评审整改记录（2026-12-02）

**评审输入：** `docs/review/p2-independent-review-2026-12-01.md` 的 REJECT 结论。**整改基线：** `p2-issues-mirror@5294b62`。**本记录：** 修复项、回归测试、门禁证据与残余风险；最终是否合并仍需独立复评。

## 0. 结论

P1-1..P1-4、P2-1..P2-10 已逐项处理，新增回归测试覆盖可复现路径；最终门禁在本工作树全绿。**不自我宣告 PASS**：P1-4 的完整并发交织（暂停 origin 响应后再 purge）仍以代次机制单测 + 镜像 e2e 覆盖，最终签署应由独立评审在新 SHA 上复跑。

## 1. 阻断项

### P1-1/E2E 零检查 PASS

- `scripts/p2-e2e.sh` 启动改为 `start_isolated_stack || exit $?`，保留 Docker/Go/fixture 原始退出码。
- `finish()` 对 live 运行校验 `CHECK_TOTAL >= len(LIVE_CHECK_IDS)+2` 且 `PASS>0`，零检查不再写 PASS。
- 复现：无 Docker PATH 下运行隔离 E2E → exit 3、result=BLOCKED、pass=0/checks=0；不再 exit 0/PASS。
- 新增 M01.8 真实 HTTP 回归：非 owner 创建 Issue → 管理员 hide → 同 Idempotency-Key 重放必须 404 且不返回旧正文。

### P1-2 隐藏 Issue 幂等重放泄漏

- 新增 `replay_issue.go`：HTTP/MCP 重放前按当前 `ActionReadIssue` 重新授权 Issue；评论目标另查软删。
- 覆盖 `/api/issues/{id}`、`/api/issues/{id}/comments/{cid}`、`/api/works/{id}/issues/{number}`、创建 Issue 的响应体目标；MCP 同名工具走同一检查。
- 回归：`TestP2ReplayHiddenIssueTargetDenied`、`TestP2ReplayDeletedCommentTargetDenied`、E2E M01.8。

### P1-3 镜像 catalog 跨页漏包

- sync 整轮固定起始 `since`，只用复合 cursor 翻页；高水位只在 catalog/包/制品全部成功后推进。
- 暂时失败的 packument 不推进高水位，下一轮从原 since 重试；404/410 tombstone 仍视为成功清理。
- 回归：`TestSyncSameTimestampAcrossPages`（3 包同 UpdatedAt、pageSize=2）；镜像 e2e 40/0。

### P1-4 purge 与在途回源竞态

- Server 增加包级 purge 代次；purge 先递增代次再删缓存。
- packument 200/304 写入用 `withPurgeEpoch` 原子校验；旧代次响应丢弃并重试，不能把下架前表示写回。
- 回归：`TestPurgeEpochRejectsInFlightWrite`。完整“暂停 origin→purge→放行”的动态交织未在本轮做，留待复评补强。

## 2. 其他发现

| 项 | 修复 |
|---|---|
| P2-1 通知泄漏隐藏 Issue | 通知列表按 Issue 当前读权限过滤；不可读整条丢弃；回归 `TestP2NotificationsHideAfterIssueLoss` |
| P2-2 私有举报 admin-owner/cursor | `ReportFacts` 增加目标作品状态；private 不能写/管理员读/处置；队列 cursor 只取实际可见行；回归策略测试 + `TestP2PrivateReportAdminOwnerBoundary` |
| P2-3 Issue 举报目标不清 | 入口文案改为「举报此作品/版本」；不再暗示 Issue 级目标（Issue 违规由管理员 moderate 处理） |
| P2-4 列表只取第一页 | Studio/后台 API 分页拉全量（带游标环检测）；Issue 列表返回服务端完整 open/closed 计数，去掉 limit=100 推导 |
| P2-5 openIssues 口径 | admin overview/WorkCard SQL 增加 issues_enabled、issues_visibility、hidden/deleted、takedown 过滤；policy `issueEffectivePublic` 同步 |
| P2-6 自检吞错 | 负控自检改为 `if ! self_check; then exit 1; fi`；注入 bash -n 失败实测 exit 1 |
| P2-7 假 PASS 审计不足 | 审计要求 result/exitCode/pass/checks 一致、checks 唯一、run.log PASS 行与 checks 双向集合一致 |
| P2-8 MCP label/清空 | label 名称解析为 ID；title/body 保留原文；fixedVersionId 支持显式 null；空文本/错误提示修正 |
| P2-9 sync 状态写失败仍 healthy | 状态持久化失败写入内存 LastError；回归 `TestSyncStateSaveFailureUnhealthy` |
| P2-10 nextSteps/镜像状态 | report_not_found 指向举报列表；镜像 unconfigured/unhealthy 由真实 body 传播，nextSteps 可达 |
| 备份恢复未覆盖 P2 核心表 | migration drill S5 写入并校验 Issue/fixedVersion/软删评论/通知 payload；57→60 项 |

## 3. 最终门禁（本工作树）

| 门禁 | 结果 | 证据 |
|---|---|---|
| `make verify` | Go vet/build/短测试全绿；Web typecheck/build；Web 143/143（Web 因本 worktree 复用只读 node_modules，另行执行） | `/tmp` 日志；本记录 |
| `go test ./internal/architecture` + strict routes | PASS | 本工作树 |
| `YAJI_TEST_ISOLATION=1 make test-integration` | PASS=1115 SKIP=3 FAIL=0；runId `20261201234659-53346`，cleanupFailures=0 | `docs/verification/p1-remediation/integration-runs/20261201234659-53346/` |
| 严格 E2E | PASS=102 FAIL=0 SKIP=0 | `docs/verification/p2/20261201T234327Z-45519-e2e/` |
| 镜像 E2E | PASS=40 FAIL=0 SKIP=0 | `docs/verification/p2/20261201T234350Z-47504-mirror/` |
| 迁移/备份恢复 | PASS=60 FAIL=0 SKIP=0 | `docs/verification/p2/20261201T234534Z-48969-migration/` |
| 负控 | 13/13 按预期，unexpected=0 | `docs/verification/p2/20261201T234548Z-49937-negative/` |
| 零检查复现 | 无 Docker → exit 3、BLOCKED、pass=0/checks=0 | `/tmp/p2fix-e2e2` |
| 负控自检注入 | bash -n 失败 → exit 1，不写 SELF-CHECK-PASS | `/tmp/p2fix-selfcheck` |

## 4. 残余/待复评

- P1-4 的“暂停 origin 响应→purge→放行”动态并发交织未做；当前以 purge 代次单测和镜像 e2e 覆盖，建议复评补一条故障注入测试。
- P2-4 的浏览器端全量分页/后台筛选组合未做完整浏览器走查；API 分页循环已加环检测，Web 143 tests/typecheck 通过。
- P2-3 采用“举报作品/版本”文案，未新增 Issue 作为举报目标字段；如产品要求 Issue 级举报目标，需要另做 schema/后台跳转。
- 原评审已接受的三项 MockLDAP 环境 SKIP、A3/A4 残余、P3 看板等仍按原边界记录。

**复核要求：** 在新 SHA 上独立重跑四门禁、架构守卫、隔离集成、smoke/docker-smoke，并验证 P1-1/P1-2/P1-3/P1-4 的负控；通过后再合并 `p2-issues-mirror`。
