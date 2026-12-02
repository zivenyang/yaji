# 雅集 P2 独立评审整改记录（第二轮，2026-12-02）

**评审输入：** `docs/review/p2-independent-review-2026-12-01.md` 与 `docs/review/p2-independent-review-2026-12-02.md` 的 REJECT 结论。**整改基线：** `p2-issues-mirror@5294b62`。**第二轮候选：** `p2-remediation@7783949`。**说明：** 本记录只描述整改与证据，不自我宣告 PASS；是否合并由新的独立复评决定。

## 0. 第二轮整改结论

第二轮针对复评提出的 P1-3（catalog 非快照）、P1-4（purge 写入竞态）、P1-5（external DB DROP）、P2-1..P2-10 与 P2-N1..P2-N4 逐项修复，并补了可复现回归。**未发现新增 P0。**

## 1. 阻断项

### P1-1 E2E 零检查 PASS

- `start_isolated_stack || exit $?` 保留原始退出码；live `finish()` 校验 `CHECK_TOTAL >= len(LIVE_CHECK_IDS)+2` 且 `PASS>0`。
- 无 Docker 反例实测 `exit 3 / BLOCKED / pass=0 / checks=0`。
- M01.8 改为非 owner 创建→管理员 hide→同 Idempotency-Key 重放，必须 404 且无旧正文；证据 meta 增加 `storedBytes/storedSha256`，与实际 JSON 自洽。

### P1-2 隐藏 Issue/评论重放

- `replay_issue.go`：HTTP/MCP 重放前按当前 `read_issue` 重新授权；评论目标另查软删。
- 覆盖 `/api/issues/{id}`、评论路径、works Issue 路径、创建 Issue 的响应目标；MCP `manage_issue` 的 `number` 也解析目标。
- 新增 action-specific scope：owner 管理动作要求 `yaji:publish`，作者/评论要求 `yaji:feedback`，撤销 scope 后不再回放。
- 回归：`TestP2ReplayHiddenIssueTargetDenied`、`TestP2ReplayDeletedCommentTargetDenied`、`TestP2ReplayMCPManageIssueNumberSoftDeleted`、`TestP2ReplayOwnerActionRequiresPublishScope`、E2E M01.8。

### P1-3 catalog 非快照漏项

- 源站 `GET /api/registry/catalog?snapshot=1` 在**单条 SQL 语句快照**中返回全部公开包；镜像 sync 不再跨页推进 `since`，每次做全量一致性对账。
- 失败 package/artifact 不提交高水位；404/410 tombstone 正常清理。
- 回归：`TestSyncSameTimestampAcrossPages`、镜像 e2e 改为断言 `snapshot=1`，40/0。

### P1-4 purge 与所有缓存写竞态

- 增加 `beginPurge/endPurge` 门：purge 期间新回源等待；旧代次响应拒绝写入。
- 代次保护覆盖 packument、manifest、dist、file、sync tarball 解包、`purgeVersionsNotIn` 与 quiet tombstone。
- 真实动态测试 `TestPurgeRacesInFlightPackument`：暂停 origin 响应→purge→放行，旧 packument 不能复活；另有 `TestPurgeGateBlocksNewFetchUntilDelete`。
- 镜像 e2e 40/0；剩余规模性风险见 §4。

### P1-5 external migration 预存库 DROP

- `scripts/p2-migration-drill.sh` 的 `create_database` 在 external 模式发现同名库时**直接失败**，不再 `DROP DATABASE`；只允许本轮新库。
- 该路径为代码审查确认；未对任何既有业务库执行。

## 2. 其他发现

| 项 | 修复 |
|---|---|
| P2-N1 私有举报 admin replay | HTTP/MCP 重放按 report 所属作品当前 visible 复核；public→private 后 404；回归 `TestP2AdminReportReplayRechecksPrivateVisibility` |
| P2-2 私有举报/授权 | `ReportFacts` 增加目标作品状态；private 不能写/管理员读/处置；队列 cursor 只用可见行；`Decide` 事务内锁作品并复核 visibility |
| P2-2 action scope | 重放按 owner/author/comment 动作检查当前 scope；测试 publish scope 撤销 |
| P2-3 Issue 举报 | 入口文案改为「举报此作品/版本」；不新增 Issue target schema，Issue 违规由管理员 moderate 处理 |
| P2-4 分页/计数 | cursor 环改为显式错误；参与者内部 Issue 计入 open/closed 计数；回归测试 |
| P2-5 通知元数据 | 通知按当前 Issue 权限过滤；`unreadCount` 按可见未读全集计算；cursor 有过滤时从可见行重编码 |
| P2-6 自检/审计 | self-check 失败 exit 1；audit 校验 exitCode/pass/checks/唯一 ID/日志集合；新增重复 ID/计数不符 fake case；清理失败计入 CLEANUP_FAIL |
| P2-7 S5 合法恢复 | S5 改为 closed/completed + 同作品 fixedVersion，校验 state/stateReason/number/author/评论软删/通知 payload |
| P2-8 MCP | label 名称解析 ID；文本保留原文；fixedVersionId schema 支持 string/null；可清空 |
| P2-9 sync 健康 | 状态文件保存失败置 `LastError` 并 unhealthy；回归测试 |
| P2-10 nextSteps | report_not_found 指向举报列表；镜像 unconfigured/unhealthy 由真实 body 传播 |
| P2-N3 通知页 | 增加 cursor“加载更多”，第 51 条可访问 |
| P2-N4 Studio | loading/error 统计显示 `—`，不再显示假 0 |
| P2-N2 M01.8 证据 | meta 记录实际 replay method/path/status/bytes/sha，并记录存储 JSON 的 storedBytes/storedSha256 |

## 3. 最终门禁（7783949）

| 门禁 | 结果 | 证据 |
|---|---|---|
| `make verify` | exit 0；Go vet/build/短测试、Web typecheck、143/143 测试、build 全通过 | 本工作树 |
| 架构守卫 + strict routes | PASS | 本工作树 |
| 隔离集成 | PASS=1121 SKIP=3 FAIL=0；runId `20261202024751-76823` | `docs/verification/p1-remediation/integration-runs/20261202024751-76823/` |
| 严格 E2E | PASS=102 FAIL=0 SKIP=0 | `docs/verification/p2/20261202T024444Z-69381-e2e/` |
| 镜像 E2E | PASS=40 FAIL=0 SKIP=0 | `docs/verification/p2/20261202T024510Z-71411-mirror/` |
| 迁移/备份恢复 | PASS=60 FAIL=0 SKIP=0 | `docs/verification/p2/20261202T024721Z-75437-migration/` |
| 负控 | 13/13 按预期，unexpected=0 | `docs/verification/p2/20261202T024655Z-72887-negative/` |
| 零检查复现 | 无 Docker → exit 3、BLOCKED、checks=0 | 本轮 `/tmp` 日志 |
| 自检注入 | bash -n 失败 → exit 1 | 本轮 `/tmp` 日志 |

## 4. 残余/待复评

- catalog snapshot 每次全量返回，未做分页/流式；大目录的传输成本/上限需在复评或后续优化中评估。
- P1-4 的 purge 门已有真实暂停 origin 测试；但 manifest/dist/file 的动态暂停未各做一条，依赖统一 `beginFetch/withPurgeEpoch` 代码路径与镜像 e2e。
- P1-5 external 模式为代码审查/负路径确认，未用既有业务库做破坏性验证（也不应做）。
- P2-3 选择“举报作品/版本”文案；如产品要求 Issue 级举报目标，需新增 schema/后台跳转。
- P2-4 未做完整浏览器多页后台/Studio 走查；API 分页和计数有集成/单测。
- 3 个 MockLDAP 环境型 SKIP 仍存在；shellcheck 未安装，四脚本自检各 SKIP 一项静态检查。
- 通知 Emit 仍是业务事务后 best-effort；设计未定义可靠投递 SLA。

**复评要求：** 以 `p2-remediation@7783949` 为新候选，独立重跑 verify/架构/隔离集成/E2E/镜像/迁移/负控，并复核上述残余；通过后再合并。
