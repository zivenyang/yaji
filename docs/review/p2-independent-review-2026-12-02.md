# 雅集 P2 独立评审报告（整改复评，2026-12-02）

> **裁决：REJECT；不建议合并。** 候选是独立分支 `p2-remediation@317b71b`，原 `p2-issues-mirror` 仍停在 `5294b62`。新 SHA 的串行门禁总体 exit 0；P1-1 的缺 Docker 零检查路径已能正确 BLOCKED，但直接注入“live 检查数不足”的负控未验证，且 M01.8 动作证据元数据与响应体不匹配。隐藏 Issue 的普通用户 HTTP 重放路径在候选代码和本轮运行断言中看似已修复；但镜像 catalog 并发快照遗漏、purge 写入竞态、external migration drill 对预存数据库的 DROP 仍未闭环。管理员举报重放的目标可见性复查也仍不完整（P2，不是 admin 身份绕过）。**不得用主门禁全绿替代这些风险判断。**

## 1. 评审范围与版本核验

- 原 P2 被拒 SHA：`5294b62f2da04869945819f51aa71d9f9da7497a`。
- 设计基线 `main`：`a2362279475c46c07640c5163d1350c4229a8344`；P2 runtime 冻结：`834ef75b59f1bdffda853140d55a1e5c3b12b158`；证据树：`e7a4527911e54f78133f0b27cedb55477f913fce`。候选整改提交：`317b71bbec4da3c03229eaa9d4721b0e1a6d067c`，parent 为 `5294b62`。
- **双 SHA 与范围核验：** `834ef75..e7a4527` 改动含 `scripts/p2-e2e.sh`，不是纯文档；`e7a4527..5294b62` 有 docs/evidence 与 integration 元数据脚本变化，但 `backend/`、`web/`、migration、deploy/runtime 未变。`5294b62..317b71b` 则含 backend、web、P2 脚本和测试的实质变化，故本复评目标是 `317b71b` 而非冻结 SHA 或旧证据树。
- 本次独立复评目标：`/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation`，HEAD `317b71bbec4da3c03229eaa9d4721b0e1a6d067c`，parent 为 `5294b62`。
- 原分支 `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-issues-mirror` **仍停在 `5294b62`**；整改改动只存在于 `p2-remediation`，不能把两条分支当成同一代码树。
- 对照必读契约：`docs/publish-model-redesign.md` v1.5 §3.7/§4.4/§4.5/§4.10/§4.11/§5/§6/§8、P2 handoff/plan、`docs/registry-storage-mirror.md`、Policy kernel/exceptions、`docs/api-contract.md`、`docs/verification/p2/README.md`；均按待验证声明核对。按安全/Policy、数据/迁移、API/MCP、镜像、Web/后台、测试真实性六条 Agent Teams 工作线并行复核，再由评审负责人收敛。以 `5294b62..317b71b` 实际 diff 为准，检查 P1-1..P1-4、P2-1..P2-10、0013/S5、Policy、MCP、Web 和脚本负控。按只读授权，未改任何生产代码、迁移、测试、脚本、配置；本报告是本 worktree 唯一新增文件。
- 使用 detached scratch clone `HEAD=317b71b` 串行跑门禁；日志与新证据保存在 `/tmp/yaji-p2-rereview-20261202.2UQ9vQ/`。Smoke 使用唯一 Compose project `p2remed-rereview-20261202-2uq9vq`、私有卷和独立随机端口，结束后已清理容器、卷、网络与本轮命名镜像。集成/迁移/E2E 使用独立数据库、bucket、网络和容器；未连接既有业务栈。
- **历史证据绑定不正确：** 本 worktree 内整改记录所列的 4 个 P2 门禁和集成 run 的 `metadata.gitCommit` 均是 `5294b62`，不是候选 `317b71b`。这些记录本身不能证明新提交上的运行时结果。本轮新 scratch 运行日志均记录 `gitCommit=317b71bbec4da3c03229eaa9d4721b0e1a6d067c`，以下门禁结论以新跑结果为准。

## 2. 独立复跑门禁

| 命令 | Exit | 结果 / SKIP | runId / SHA | 原始日志或证据 |
|---|---:|---|---|---|
| `make verify` | 0 | Go vet/build、短测试通过；Web typecheck/build；Web 143/143，无 fail/skip | HEAD `317b71b` | `/tmp/yaji-p2-rereview-20261202.2UQ9vQ/logs/make-verify.log` |
| `go test ./internal/architecture -count=1` | 0 | 通过 | HEAD `317b71b` | `/tmp/yaji-p2-rereview-20261202.2UQ9vQ/logs/architecture-default.log` |
| `YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1` | 0 | 通过；strict route diff 守卫执行 | HEAD `317b71b` | `/tmp/yaji-p2-rereview-20261202.2UQ9vQ/logs/architecture-strict.log` |
| `YAJI_TEST_ISOLATION=1 make test-integration` | 0 | PASS=1115、SKIP=3、FAIL=0、required=31、cleanupFailures=0；唯一 SKIP 为 MockLDAP 环境依赖 | `p2-rereview-20261202000603-68366` / `317b71b` | `/tmp/yaji-p2-rereview-20261202.2UQ9vQ/src/docs/verification/p1-remediation/integration-runs/p2-rereview-20261202000603-68366/{run.log,metadata.txt,result.txt}` |
| `make smoke` | 0 | PASS=52、FAIL=0 | Compose `p2remed-rereview-20261202-2uq9vq` / `317b71b` | `/tmp/yaji-p2-rereview-20261202.2UQ9vQ/logs/make-smoke.log` |
| `make docker-smoke` | 0 | PASS=36、FAIL=0；嵌入 smoke PASS=52、FAIL=0 | 同上 | `/tmp/yaji-p2-rereview-20261202.2UQ9vQ/logs/make-docker-smoke.log` |
| 严格隔离 E2E：`YAJI_E2E_ISOLATED=1 YAJI_E2E_STRICT=1 bash scripts/p2-e2e.sh` | 0 | PASS=102、FAIL=0、SKIP=0、BLOCKED=0；含 M01.8 replay 回归 | `p2-rereview-e2e-20261202001529-74058` / `317b71b` | `/tmp/yaji-p2-rereview-20261202.2UQ9vQ/evidence/p2-rereview-e2e-20261202001529-74058/e2e/{run.log,metadata.txt,result.txt,checks.txt,actions/}` |
| `bash scripts/p2-mirror-e2e.sh` | 0 | PASS=40、FAIL=0、SKIP=0 | `p2-rereview-mirror-20261202001613-76188` / `317b71b` | `/tmp/yaji-p2-rereview-20261202.2UQ9vQ/evidence/p2-rereview-mirror-20261202001613-76188/mirror/{run.log,metadata.txt,result.txt,checks.txt,origin-requests.json}` |
| `bash scripts/p2-migration-drill.sh` | 0 | PASS=60、FAIL=0、SKIP=0；S5 新增 3 项 P2 表恢复检查 | `p2-rereview-migration-20261202001910-78227` / `317b71b` | `/tmp/yaji-p2-rereview-20261202.2UQ9vQ/evidence/p2-rereview-migration-20261202001910-78227/migration/{run.log,metadata.txt,result.txt}` |
| `bash scripts/p2-negative-controls.sh` | 0 | 13/13 按预期、unexpected=0、skip=0 | `p2-rereview-negative-20261202001947-79420` / `317b71b` | `/tmp/yaji-p2-rereview-20261202.2UQ9vQ/evidence/p2-rereview-negative-20261202001947-79420/negative/{run.log,metadata.txt,result.txt}` |
| 缺 Docker 的隔离 E2E 反例 | **3** | `BLOCKED`、PASS=0、checks=0；不再生成 PASS | `rereview-no-docker-002201-82892` / `317b71b` | `/tmp/yaji-p2-rereview-20261202.2UQ9vQ/falsepass-evidence/rereview-no-docker-002201-82892/e2e/{run.log,result.txt}` |
| 强制 `bash -n p2-e2e.sh` 失败的负控自检 | **1** | `SELF-CHECK-FAIL`；日志含 FAIL，不再 exit 0 | `rereview-selfcheck-injected-005128-868` / `317b71b` | `/tmp/yaji-p2-rereview-20261202.2UQ9vQ/falsepass-nc/rereview-selfcheck-injected-005128-868/negative/{run.log,result.txt}` |

集成门禁的三个允许 SKIP 分别是：`TestMockLDAPProtocol` 缺 `YAJI_TEST_LDAP_URL`；`TestMockLDAPRejectsUntrustedCA` 缺 URL 或 `YAJI_TEST_LDAP_WRONG_CA_FILE`；`TestMockLDAPRejectsHostnameMismatch` 缺 `YAJI_TEST_LDAP_HOST_MISMATCH_URL` 或 `YAJI_TEST_LDAP_CA_FILE`。本轮将 DB/S3/LDAP 测试环境变量显式清空后跑隔离模式；未把其他 SKIP 作为通过。

附加脚本自检/自验证（均为 317b71b，不替代主运行门禁）：

| 命令 | Exit / 结果 | SKIP / 计数 | runId | 原始日志 |
|---|---:|---|---|---|
| `bash scripts/p2-e2e.sh --self-check` | 0 / SELF-CHECK-PASS | PASS=8, FAIL=0, SKIP=1（shellcheck 未安装） | `p2-rereview-selfcheck-e2e-002627-85433` | `/tmp/yaji-p2-rereview-20261202.2UQ9vQ/logs/selfcheck-e2e.log` |
| `bash scripts/p2-mirror-e2e.sh --self-check` | 0 / SELF-CHECK-PASS | PASS=9, FAIL=0, SKIP=1（shellcheck 未安装） | `p2-rereview-selfcheck-mirror-002628-85433` | `/tmp/yaji-p2-rereview-20261202.2UQ9vQ/logs/selfcheck-mirror.log` |
| `bash scripts/p2-migration-drill.sh --self-check` | 0 / SELF-CHECK-PASS | PASS=10, FAIL=0, SKIP=1（shellcheck 未安装） | `p2-rereview-selfcheck-migration-002629-85433` | `/tmp/yaji-p2-rereview-20261202.2UQ9vQ/logs/selfcheck-migration.log` |
| `bash scripts/p2-negative-controls.sh --self-check` | 0 / SELF-CHECK-PASS | cases=0；self-check 日志报告 shellcheck 未安装，未作为功能负控 PASS | `p2-rereview-selfcheck-negative-002630-85433` | `/tmp/yaji-p2-rereview-20261202.2UQ9vQ/logs/selfcheck-negative.log` |
| `bash scripts/p2-e2e.sh --self-verify` | 0 / SELF-VERIFY-PASS | 11/11 synthetic cases | `p2-rereview-selfverify-e2e-002657-86135` | `/tmp/yaji-p2-rereview-20261202.2UQ9vQ/logs/selfverify-e2e.log` |
| `bash scripts/p2-mirror-e2e.sh --self-verify` | 0 / SELF-VERIFY-PASS | 10/10 synthetic cases | `p2-rereview-selfverify-mirror-002658-86135` | `/tmp/yaji-p2-rereview-20261202.2UQ9vQ/logs/selfverify-mirror.log` |
| `bash scripts/p2-migration-drill.sh --self-verify` | 0 / SELF-VERIFY-PASS | 9/9 synthetic cases | `p2-rereview-selfverify-migration-002658-86135` | `/tmp/yaji-p2-rereview-20261202.2UQ9vQ/logs/selfverify-migration.log` |

前三个 self-check 的 shellcheck 静态分析为**未验证**，不把 SKIP 折算为 PASS。Self-verify 仅证明对这些合成错误样本的识别，不替代下文未覆盖的真实并发路径。所有上述 run metadata 的 `gitCommit` 均为 `317b71bbec4da3c03229eaa9d4721b0e1a6d067c`。

本轮隔离 integration 日志还明确记录 `TestP2IssueReadMatrix`、`TestIntegrationIssueNumberingConcurrent`、`TestIntegrationIssueFixedVersion`、`TestIntegrationIssueSoftDelete`、`TestIntegrationIssueTimelineEvents`、`TestMCPP2ToolsFlow` 均 PASS。MCP 工具流走 MCP 调用路径而非 Web UI，覆盖 Issue 建/读/编辑/关闭重开/评论/举报/通知/已读/治理的一组端到端动作；这是自动化 MCP-only 流程证据，不等于完整人工 MCP 客户端验收，也不覆盖管理员 replay、所有 `nextSteps` 或 Web 渲染。具体日志 `/tmp/yaji-p2-rereview-20261202.2UQ9vQ/logs/make-test-integration.log`。

## 3. 发现

P0：无。P1-1 的启动失败零检查路径修复并动态确认；P1-3 并发 catalog 遗漏、P1-4 purge 竞态和 P1-5 migration external 数据破坏路径仍未闭环。普通用户隐藏 Issue replay 的原 P1-2 路径已修复，但证据附件错配与管理员私有举报 stale replay 分别列为 P2。

### P1-1：隔离 E2E 零检查 PASS —— **启动失败路径已修复并验证；完整 finish guard 负控未验证**

- **位置：** `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/scripts/p2-e2e.sh:279-294,2910-2912`。
- **证据：** `start_isolated_stack` 非零通过 `|| exit $?` 传播；live EXIT 处理要求 `CHECK_TOTAL >= len(LIVE_CHECK_IDS)+2` 且 `PASS>0`。本轮无 Docker PATH 反例实际 exit 3，写出 `result=BLOCKED/exitCode=3/pass=0/checks=0`；M01.8 函数在真实隔离 HTTP E2E 中执行：非 owner 创建 Issue，管理员 hide，原 `Idempotency-Key` 重放断言 404 且正文不泄漏；run.log 记该检查 PASS。但其保存的动作包不一致：`M01.8.meta` 记录的是前一步管理员 moderate 200/78 bytes，而 `M01.8.json` 是重放 404 响应（104 bytes，哈希也不符）。因此功能断言按脚本/运行日志记为执行通过，动作包不能作为该请求的自洽原始证据，另列 P2。
- **剩余：** `verify_instance` 的 `if ! verify_instance; then rc=$?` 仍可能把 BLOCKED 分类改为普通 exit 1，但仍 fail-closed；不构成 PASS 绕过。

### P1-3：catalog 同时间戳跨页漏项已修；但分页扫描不是快照，仍有并发高水位遗漏窗口

- **位置：** `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/backend/internal/mirror/sync.go:145-220`；源站每页独立查询 `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/backend/internal/registry/handlers.go:266-281`。
- **已验证修复：** 同一轮固定起始 `since`、仅由复合 cursor 翻页；失败 package/artifact 会阻止提交高水位。`TestSyncSameTimestampAcrossPages` 及本轮 40 项 mirror E2E 通过。
- **未闭环场景：** 源站每页是独立 SELECT，不是同一快照。若第一页之后提交一个 `updated_at` 不晚于当轮最大 cursor/highWater、且排序位置落在已越过位置之前的作品（例如长事务提交、回填/回拨时间），本轮后续页看不到它；本轮仍将最大时间推进，下一轮 `since` 又以严格 `updated_at > highWater` 排除它，可能永久漏包。当前测试只在同步开始前固定 3 个同时间戳 package，未在分页之间变更源目录。
- **影响：** 离线镜像目录在并发写入/回填窗口可能缺项，而 40/0 测试仍能通过。
- **建议：** 用服务端 snapshot/revision cursor；或提交 highWater 时保留重叠区间，并在本地按 `(updatedAt,id)` 幂等合并。补“第一页返回后插入/更新到已越过区间”的测试。

### P1-4：purge 代次保护只覆盖 packument，且 generation bump 与删除之间仍可接入新旧回源

- **位置：** generation/锁 `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/backend/internal/mirror/server.go:93-117,301-320`；packument 防护 `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/backend/internal/mirror/fetch.go:56-136`。
- **证据：** `withPurgeEpoch` 目前只用于 packument 200 Put 与 304 Touch。`refreshManifest/storeManifest` 仍直接 `Touch/Put`（`fetch.go:156-222`），dist/file 回源及文件缓存直接 `Touch/Put`（`fetch.go:237-310`），sync 从 tarball 解出的 files 也直接 `cache.Put`（`sync_files.go:80-95`）；版本作用域 purge 删除 manifest/dist/files。另 `handlePurge` 先 bumpEpoch 后在锁外 `PurgePackage/PurgeVersion`；一个在 bump 后、删除前启动的新请求会拿到新 epoch，若其 origin 响应在实际删除后到达，epoch 检查仍匹配并可重新写入。内部 tombstone `purgePackageQuiet/purgeVersionQuiet` 也直接删，不递增代次。
- **影响：** purge 返回后，版本 manifest/dist/file 或 packument 仍可能被在途回源写回；版本下架/takedown 的版本作用域清理也没有覆盖所有写点。
- **修复：** 将代次/锁覆盖 package 与 version 两级的所有回源缓存写、Touch、sync 文件提取和 tombstone；令“阻止新旧请求、物理删除、返回 purge 成功”具有一个明确线性化点。
- **补测：** 现有 `TestPurgeEpochRejectsInFlightWrite` 仅手工取旧 epoch→bump→调用 helper；它不暂停 origin、不走 cache purge，也不覆盖 manifest/dist/files。镜像 e2e 只做串行 purge。本轮未完成用户要求的“暂停 origin→purge→放行”真实动态交织；此项仍是合并阻断。

### P1-5：显式 external DB 演练模式会 DROP 调用方传入的已有数据库

- **位置：** `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/scripts/p2-migration-drill.sh:281-295,301-336,628-632`。
- **证据：** `start_isolated_pg` external 分支验证 allowlist 与 `yaji_p2_drill_*` 名称后明示“**不删除库**”，但 S1 将传入的 `MAIN_DB` 直接交给 `create_database`；该 helper 对任何已存在同名 DB 无条件 `DROP DATABASE` 后重建。S4/S5/S6 对派生名也调用相同 helper。
- **受控探测（非 PASS）：** 仅对本轮一次性 PostgreSQL 容器/临时库尝试。脚本日志显示 external 模式进入 S1，迁移器至 0013 成功；代码路径会先对已存在的主库执行 `DROP DATABASE` 再重建（见位置），但之后临时 PG 报 `could not fsync ... pg_wal ... I/O error`，演练 exit 1，S4/S5/S6 未完成。`sentinel_rows_before=1`；因容器重启，`sentinel_table_after` 未能查询，故**未动态确认 sentinel 删除后的状态**，动态探测不计 PASS；从未连接或删除既有业务库。日志 `/tmp/yaji-p2-rereview-20261202.2UQ9vQ/logs/external-db2-drill.log`、`external-db-control2.meta`。
- **影响：** 若 CI/操作者把含数据的 allowlisted `yaji_p2_drill_*` DB 传入，脚本会静默摧毁它，与外部模式承诺相反。
- **修复：** external 模式遇到预存主库一律拒绝，不得先 drop；使用带 runId 的全新 DB 名并核验不存在。S4/S5/S6 只管理本轮成功创建的 DB，清理时校验 namespace 与 owner。
- **补测：** 在 disposable PostgreSQL 预置 sentinel 表/行，运行 external 模式后断言 sentinel 仍在，或在库存在时脚本在任何 SQL 写入前拒绝。

### P2-1：MCP `manage_issue` 幂等重放没有解析 `number`，软删后仍可返回旧 Issue

- **位置：** schema `mcp_p2_tools.go:108-118`；目标提取 `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/backend/internal/api/replay_issue.go:156-177`；调用 `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/backend/internal/api/mcp_backend.go:303-307`。
- **证据：** `yaji_manage_issue` 目标只给 `workId+number`；`replayIssueMCPTarget` 只从 args 取 `issueId`，numeric fallback 仅处理 `yaji_update_issue`，随后 `issueID==""` 返回 nil。`mcpReplayGuard` 虽调用该函数，但不会重查已 soft-delete 的 Issue。
- **影响：** `yaji_manage_issue(deleted:true)` 首次成功后，同键重放仍可返回首次 Issue 体，违反软删读 404。回归只测 HTTP 被软删评论，不测 MCP manage Issue。
- **修复/补测：** 对 manage Issue 的 `number` 也解析并用 work scope 查询；首次成功→软删→MCP 同键重放应拒绝且不返回旧体。

### P2-2：Issue replay scope 检查以 `feedback OR publish` 代替当前动作所需 scope

- **位置：** `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/backend/internal/api/idempotency.go:381-390`；目标 replay 只检查 read policy `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/backend/internal/api/replay_issue.go:134-150`。
- **证据：** 作者编辑/评论与 owner 管理字段被同一 `replayScopes` 分支接受任一 scope；重放时之后只做 `ActionReadIssue`，不重验原动作的 current write scope/ownership。一个原先有 `yaji:publish` 的 owner token 即使后来只剩 `yaji:feedback`，仍可能用原 Idempotency-Key 重放 owner 锁定/指派/删除等旧成功体。
- **影响：** 授权撤销后，受限写请求的旧成功体仍可被读出；不一定产生第二次写，但违反按当前 action 授权重放的设计。
- **修复/补测：** 从 path+request body 判别 action 及所有者管理字段，逐路由检查当前 scope/ownership，再检查 Issue readable；测试 publish scope 撤销、feedback scope 撤销两种组合。

### P2-3：举报处置存在 work visibility 检查与写事务之间的 TOCTOU

- **位置：** `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/backend/internal/api/reports_handlers.go:288-310`；领域事务 `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/backend/internal/reports/service.go:213-249`。
- **证据：** handler 先读取 report/work facts 并确认可处置，再调用 `reports.Service.Decide`；事务只 `SELECT reports ... FOR UPDATE`，不在同一事务重新锁定/校验所属作品可见性。检查通过后并发把公开 work 转 private，处置仍可能更新 report。
- **影响：** P2 明确要求 private report 不可由 admin 处置；顺序测试“先转私再请求”通过，无法覆盖这一并发窗口。
- **修复/补测：** 在同一事务中锁/重查 work 和 report，按统一顺序避免死锁；并发交错把 work 转私与 decide，验证 private 状态胜出时处置不落库。

### P2-4：全量分页遇 cursor 环时被静默当作完整结果；参与者 Issue 计数仍少算

- **位置：** 全量分页 `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/web/src/lib/api.ts:604-619,636-649,755-767`；计数 `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/backend/internal/api/issues_handlers.go:308-320`；可见性策略 `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/backend/internal/policy/p2_issues.go:196-212`。
- **证据：** `allMyIssues/allMyReports/allAdminReports` 发现重复 cursor 后 `break`，最终返回 `nextCursor:null`，调用方无法区分“确已全量完成”和“cursor 环后截断”。Issue counts 只把 owner 当作可见 internal/hidden 的例外；策略允许非 owner 的参与者读取 internal 列表，但 SQL 只数 `visibility='public'`，因此参与者可看见内部 Issue 时 open/closed count 仍少算。当前 143 Web 单测未覆盖 cursor 环/真实多页，也无参与者内部计数矩阵。
- **修复/补测：** cursor 环应返回明确错误而不是完整页；计数查询传入参与者事实，或按同一 policy-visible 集合做统计。测试>100 页、重复 cursor、筛选切换、非 owner participant 读取 internal Issue。

### P2-5：隐藏 Issue 通知过滤后，`unreadCount` 与 `nextCursor` 仍来自未过滤分页

- **位置：** `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/backend/internal/api/notifications_handlers.go:40-50`；分页元数据由 `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/backend/internal/notifications/notifications.go:230-242` 生成。
- **证据：** handler 只替换 `page.Items`，直接透传 service 的 `page.UnreadCount/page.NextCursor`；service 在当前 Issue 可见性过滤前计算两者。`TestP2NotificationsHideAfterIssueLoss` 只核 items 内无 id/title，没有核计数或游标。
- **影响：** 用户可能看到空列表却还有未读数；被过滤通知的 cursor 仍能影响后续页/暴露分页元数据。
- **修复/补测：** 按可见通知集合计算 unreadCount/cursor，或在 DB 查询/分页前 join 当前权限可见性；测试隐藏通知前后 all/unread 翻页、徽标与游标。

### P2-6：MCP `fixedVersionId:null` 运行时能解析，但工具 schema 仍不允许 null

- **位置：** `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/backend/internal/api/mcp_p2_tools.go:108-118,198-210`；nullable HTTP request `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/backend/internal/api/issues_p2_types.go:125-143`。
- **证据：** MCP dispatch 增加 `getNullableText` 处理 null，但 `yaji_manage_issue` inputSchema 仍以 `strSchema` 声明 `fixedVersionId`；遵循 schema 的客户端无法合法表达清除值。当前 MCP tests 没有对 schema 与显式 null 往返作端到端断言。
- **修复/补测：** schema 表达 string|null（或定义清晰的 clear 操作），通过 tools/list 与 MCP replay 测试确认合法清除及缺省 no-op。

### P2-7：S5 backup/restore 夹具和断言不足以证明合法 fixedVersion 状态完整恢复

- **位置：** `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/scripts/p2-migration-drill.sh:697-745`；业务约束 `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/backend/internal/issues/close_fixed.go:76-126`。
- **证据：** S5 手工插入 `state='open'` 的 Issue 同时设置 `fixed_version_id`；业务服务仅允许 `closed + completed` 关联 fixed version。恢复断言只比对 Issue ID/fixedVersion/visibility，不核验合法 state/stateReason/number/work/author 或 fixedVersion 同作品关系；评论和通知亦只核验少数字段。因此本轮迁移门禁 60/0 证明 dump/restore 命令成功及部分字段仍在，不证明 P2 核心对象完整合法恢复。
- **修复/补测：** 用领域服务/真实合法 SQL 造 closed/completed + 同作品已发布 fixedVersion 的 Issue；恢复后逐项比对 stateReason、number、work/author、评论 parent/body/author/deletedAt、通知 user/work/type/read/dedupe/payload。

### P2-8：负控的 auditor 新断言没有被对应负控验证，清理失败不一定扣分

- **位置：** auditor `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/scripts/p2-negative-controls.sh:393-439`；唯一 fake fixture `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/scripts/p2-negative-controls.sh:512-535`；E2E teardown `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/scripts/p2-e2e.sh:687-699`；migration teardown `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/scripts/p2-migration-drill.sh:245-253`。
- **证据：** auditor 现在有 `exitCode/pass/checks`、唯一 ID、PASS/checks 双向比较，但 fake 输入只含一个显式 FAIL 行，会在 :420-422 提前被拒，未运行这些新增检查；auditor 也不读取/校验 `metadata.txt` 的 gitCommit/runId。E2E teardown 的 `docker rm/network rm` 状态被忽略且不增加 `CLEANUP_FAIL`；migration 只写 `WARN` 后返回 0。
- **影响：** 13/13 证明显式 FAIL 日志被拒，不证明重复 ID/计数、元数据错误或清理失败不会被当作合格证据。真实 gate 通过但资源清理失败时可能遗留容器/网络。
- **修复/补测：** 为每条新审计规则各自注入只含该缺陷的 fixture；校验 metadata 与实际 SHA/runId；清理错误必须计入最终非零结果。

### P2-N1（新增）：管理员幂等重放缺少举报目标当前可见性复查

- **位置：** HTTP `backend/internal/api/idempotency.go:203-227`；MCP `backend/internal/api/mcp_backend.go:241-263`；首次处置边界 `backend/internal/api/reports_handlers.go:274-321`。
- **证据：** HTTP/MCP 重放确实重新校验调用者仍有 admin 身份和 `yaji:admin` scope；这不是管理员身份绕过，也没有普通用户串读管理员缓存响应的证据。但无 `workID` 的管理举报路由在 admin 身份检查后早退，没有重新加载 report 并按 report 所属 work 当前可见性检查。首次处置则明确对 private work 返回 404；缓存的管理响应包括 reporter 与 internalReason。故同一仍有效管理员在作品从 public 转 private 后，可用相同幂等键取回之前缓存的举报结果。
- **影响/级别：** 违反 P2 “private 作品举报不可由 admin 读取/处置”的既定边界，但访问者必须仍是此前获准访问该报告的管理员；未发现越权提权或跨用户串读，故列 P2，不沿用原 P1-2 的“普通参与者读回隐藏 Issue”严重度。
- **修复/补测：** HTTP 与 MCP replay 从存储响应关联 report/work，再执行当前 report/work policy；测试 public report 首次处置→work 转 private→同管理员同键重放，响应为 404 且不含 reporter/internalReason。Issue moderation replay 需按明确的 deleted/hidden admin policy 单独定契约，不将其未经确认地等同于私有 report。

### P2-N2（新增）：M01.8 证据包把 moderate 请求元数据与 replay 响应体拼在一起

- **位置：** 候选 `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/scripts/p2-e2e.sh:1109-1127`；本轮证据 `/tmp/yaji-p2-rereview-20261202.2UQ9vQ/evidence/p2-rereview-e2e-20261202001529-74058/e2e/actions/M01.8.{meta,json}`。
- **证据：** M01.8 中隐藏动作调用 `http_req` 会设置全局动作元数据；之后重放通过裸 `curl` 写入 `$BODY` 并断言 HTTP 404/无敏感正文，却没有刷新该元数据。`save_evidence` 因而将上一请求 `/api/admin/issues/{id}/moderate` 的 HTTP 200、78 bytes、SHA 放入 M01.8.meta，同时将当前 replay JSON（404 body）放入 M01.8.json。本轮 JSON 实际 104 bytes、SHA-256 为 `feae50f3deb7793ea3f83a97ae60c1042b3453faaaf3decced9ad7055a1a9acd`，与 meta 声明不一致。run.log 和函数断言仍显示该逻辑检查执行通过；问题是归档证据不可自洽，未据此推翻整个 E2E exit 0。
- **影响：** 审计者无法仅凭动作包确认被记录的 404 正是原幂等重放的 HTTP 请求/响应；按用户要求的测试真实性及证据关联性，不能称此动作证据完整 PASS。
- **修复/补测：** 在 `curl` 重放后显式记录 replay method/path/status/headers/bytes/hash，并让 evidence validator 校验实际 body 大小/哈希；对 M01.8 回归验证 meta/status=404 且 JSON 字节数和 SHA 一致。

### P2-N3（新增）：通知 Web 页面固定只取 50 条且没有继续分页操作

- **位置：** `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/web/src/features/notifications.tsx:34-37,79-86`。
- **证据：** 页面请求固定 `limit:50`；有 `nextCursor` 时只显示“更多可用”说明文字，没有 load-more、cursor 请求或分页按钮。API 支持 cursor，但 UI 用户无法查看第 51 条及之后的通知。
- **影响/级别：** 通知历史超过 50 条时被截断，通知中心无法完成“查看通知历史”的核心任务；列 P2。尚未用浏览器验证视觉/交互。
- **修复/补测：** 增加明确的“加载更多”/分页操作并透传 cursor；测试第 51 条、切换全部/未读筛选后的 cursor 重置、加载失败重试。

### P2-N4（新增，低风险）：Studio 汇总在列表仍加载/失败时显示为 0

- **位置：** `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-remediation/web/src/features/studio.tsx:80-101,117-128`。
- **证据：** query data 未到时以空数组计算 `works/todo/submitted` 和统计值，顶部直接显示 0；列表区之后才展示 loading/error。此处未发现 action success 假提示，但汇总可能在网络失败时呈现为“确无数据”。
- **影响/级别：** 统计口径短暂误导作者；列低风险 P2，静态发现，未做浏览器网络故障复现。
- **修复/补测：** 统计按 loading/error 采用骨架/错误状态，只有成功响应后才显示 0；覆盖 API 超时与恢复。

## 4. 整改项状态汇总

| 原整改项 | 独立复评 |
|---|---|
| P1-1 E2E 零检查 PASS | **确认启动失败路径修复**：无 Docker 反例 exit 3 / BLOCKED / checks=0，不再 PASS；M01.8 函数断言运行通过但 evidence meta/body 不配对，且 live 检查数下限守卫无直接假 PASS 负控。 |
| P1-2 隐藏 Issue replay | **代码/运行断言显示普通非 owner HTTP create replay 已修复**；但 M01.8 证据 meta/body 不配对，不能把动作包当自洽证据。另发现同管理员私有举报 replay 仍缺当前可见性检查（P2-N1）；MCP `manage_issue.number` 未识别见 P2-1。 |
| P1-3 catalog 跨页 since | **部分修复**：同一静态 catalog 的并列时间戳测试通过；未处理分页扫描期间的非快照源变更窗口。 |
| P1-4 purge 竞态 | **未闭环**：测试只验证旧 epoch helper，不是实际 origin→purge→write 交织；manifest/dist/files、quiet tombstone 与 version purge 写点未被保护，且 purge 与删除非原子。 |
| P2-1 通知隐藏后泄漏 | **部分修复**：条目 payload 已过滤；`unreadCount/nextCursor` 仍是过滤前值。 |
| P2-2 private report admin-owner | **部分修复**：顺序测试与基本策略阻断通过；并发转私 TOCTOU 和全页被过滤 cursor 缺失未覆盖。 |
| P2-3 Issue 举报文案 | **确认修复**：改成作品/版本举报的明确文案，未引入 Issue 目标字段；若产品仍要求 Issue 级举报，需另立 schema/后台需求。 |
| P2-4 分页 | **部分修复**：拉全量函数和 cursor 环检测已加；重复 cursor 被 `break` 后仍返回“完成”，且 participant Issue counts 错。无全量浏览器筛选走查。 |
| P2-5 effective public counts | **代码基本修复**；缺少 hidden/deleted/disabled/internal/takedown 的全量计数矩阵回归，不能仅据 `make verify` 宣称此矩阵 PASS。 |
| P2-6 self-check 吞错 | **确认修复**：故意注入 `bash -n` 失败，exit 1、result `SELF-CHECK-FAIL`。 |
| P2-7 false-PASS auditor | **实现增强但验证不足**：auditor 有新断言，现有 fake case 没覆盖新断言且不核 metadata。 |
| P2-8 MCP label/text/null | **部分修复**：label 名称解析与原文适配存在；`fixedVersionId` schema 仍不是 nullable。 |
| P2-9 sync status save failure | **确认实现与针对性单测**：`TestSyncStateSaveFailureUnhealthy` PASS；未涵盖 snapshot/purge persistence error 的健康传播。 |
| P2-10 nextSteps/mirror status | **基本修复**：status helper 测试断言 unconfigured/unhealthy；本轮全流程只断言部分 nextSteps 内容，plan/API 文档仍需同步核验。 |
| S5 备份恢复 | **部分覆盖**：60 项迁移门禁通过，但 Issue fixture 不是应用合法 fixedVersion 状态，字段/关系断言不足。 |
| 新增 Web 发现 | **未验证浏览器**：通知超过 50 项无法继续翻页（P2-N3）；Studio 汇总在 pending/error 时可显示 0（低风险 P2-N4）。 |

## 5. 与既有 P2 独立评审（2026-12-01）的差异

以 `/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-issues-mirror/docs/review/p2-independent-review-2026-12-01.md` 的 REJECT 为对照；其历史运行结果仍只属于 `5294b62`。

| 既有结论 | 本轮独立复评 |
|---|---|
| P1-1 零检查 E2E PASS | **已修正并部分动态证实**：缺 Docker 现在 exit 3 / BLOCKED / checks=0；直接注入结束阶段检查数不足的反例仍未验证。 |
| P1-2 普通参与者隐藏 Issue 后同键 replay 泄漏正文 | **修复路径与实际函数断言被本轮运行日志支持**；M01.8 的归档 meta/body 不匹配（P2-N2），所以证据包本身不通过自洽性核验。当前另见 P2-N1 管理员访问私有举报的陈旧 replay；它不是普通用户越权，也不推翻原普通用户路径的修复。 |
| P1-3 catalog 固定 since / 并列时间戳跨页永久漏包 | **原并列时间戳缺陷已修**：`TestSyncSameTimestampAcrossPages` 与 40 项 mirror E2E 通过；**新/仍存残余**：分页期间源表变化无 snapshot，符合条件的旧时间戳提交可能被 cursor 越过并永久被 highWater 排除。 |
| P1-4 purge 后旧 packument 复活 | **只部分修**：新增包级 epoch helper 拦旧代次 packument 写，但未保护 manifest/dist/file/sync extraction、quiet purge，bump 与物理 delete 之间仍可交错。只测 helper，不等于此前要求的暂停 origin→purge→放行。 |
| P2-1 通知中隐藏 Issue 元数据 | **部分修**：不可读 notification item 会被过滤；`unreadCount/nextCursor` 仍源自过滤前页。 |
| P2-2 私有举报 owner/admin-owner 与队列 cursor | **部分修**：新增 target facts 与基础顺序测试；并发转 private 的 TOCTOU 和整页 private 过滤后的 cursor 缺口仍在。 |
| P2-3 Issue 举报目标不清 | **按作品/版本举报文案修复**；没有 Issue 级 report target 字段。按当前 P2 plan 的报告对象，不将其升级；若产品另要求 Issue 作为 report target，需新增 schema/治理跳转。 |
| P2-4 列表仅第一页/计数静默少算 | **拉全量分页和 open/closed server counts 已加**；cursor 环仍静默结束返回部分数据，participant 可见 internal Issue 未计入数量；完整浏览器多页流程未验证。 |
| P2-5 effective public openIssues 计数 | **过滤逻辑已扩充**；没有覆盖 hidden/deleted/disabled/internal/takedown 全矩阵，故实现确认不等于全矩阵 PASS。 |
| P2-6 负控 self-check 吞错 | **修复并实注入**：`bash -n` 失败 exit 1 / SELF-CHECK-FAIL。 |
| P2-7 fake-PASS auditor 断言不足 | **实现加强、负控不足**：有计数/ID 集合比较，但 fake fixture 在显式 FAIL 检查处已退出，没独立击中新断言；metadata SHA/runId 不在 auditor 校验范围。 |
| P2-8 MCP label/text/null | **部分修复**：label/text 行为改进；fixedVersionId dispatch 识别 null，但工具 schema 仍未声明 nullable。 |
| P2-9 sync 状态持久化失败误报 healthy | **state file 保存失败已有 targeted test 修复**；snapshot 和 quiet purge 持久化错误仍未故障注入。 |
| P2-10 nextSteps / mirror unconfigured | **基本修复但只有部分具体 nextSteps 断言**；全流程与合同同步未全覆盖。 |
| 备份恢复只验证旧对象 | **新增 P2 表恢复断言，门禁从 57 增至 60 项**；Issue fixture 的 `open + fixed_version_id` 不符合领域约束，字段/关系断言仍不足，完整合法状态恢复未验证。 |
| A3/A4 与 B4/B5/B6 已接受残余 | **未把原已接受边界冒充新发现**：A3 的 fail-closed cursor 截断、A4 文件级静态守卫粒度以及原低风险缓存/列表残余仍按既有 P3/低风险接受；新发现的 Web cursor 环“伪完整”与 admin 报告过滤后 cursor 是不同问题。 |
| B8 “幂等重放无副作用，接受 P3” | **部分证实/需收窄**：普通参与者隐藏 Issue 的明文泄漏路径已由 replay guard 修补；但本轮没有把“无第二次写入”当成足以安全回放的理由，因私有举报同管理员仍可拿到陈旧敏感响应（P2-N1）。这不是普通用户权限升级。 |
| 旧 feedback 路由 / MCP 工具 | 当前路由、工具清单及旧路径 404 的架构/集成负控检查仍支持“已移除”；本轮 `strict routes` 与 negative controls 通过。未把迁移说明或注释误判为旧入口。 |
| Agent-only MCP 主链 | **有自动化 MCP-only 覆盖**：`TestMCPP2ToolsFlow` 在本轮 integration log PASS，包含 Issue、report、notification 操作；但并非人工独立客户端完整流程，且失败 `nextSteps` 和管理员 replay 未覆盖。 |
| P3/P4 范围外 | 日聚合/看板、GA、SPA 专用预览、异步恶意扫描、完整 Web 镜像均仍不作为本轮 P2 缺陷；镜像是包 Registry，写操作 405 符合设计。 |

## 6. 残余风险与未覆盖面

- **整改记录自带门禁证据 SHA 过期。** 已提交 evidence metadata 中，E2E/mirror/migration/negative 及集成日志都记录 `gitCommit=5294b62`，而整改代码 HEAD 为 `317b71b`。这些历史记录不能替 317 签署；本轮在 317 上的 scratch 日志与 runId 列于 §2。
- **独立隔离 PG 依赖 SKIP：** 本轮 integration 的 3 个 SKIP 只为缺 MockLDAP URL/CA 的环境型场景，允许豁免；这并不验证 LDAP/TLS 行为。其他 P2 live gate SKIP=0。
- **Web/UI 未验证：** 这轮未做浏览器多页、管理员筛选/空状态、P2 通知以及 1440/390/320 多主题/语言的完整 rendered walk-through。`make verify` 的 143/143 是 Web 单元测试，不是 UI E2E。Studio、举报、通知与后台组合交互/筛选无假成功均明确记为**未验证**，不得写 PASS。
- **E2E teardown 清理状态未进入 result：** 本轮实际 `cleanupFailures=0`（integration）、测试容器已清；但 E2E/migration 脚本代码仍可能吞清理命令失败，不能由本次成功清理推导出故障路径可靠。
- **sync health 除 state file 外尚有错误吞吐：** `storeCatalogSnapshot` 失败只记日志，不反馈 `SyncNow` 的 `errs`；quiet package/version purge 失败也只记日志。若索引持久化/删除失败，catalog/tombstone 成功与 `healthy` 可能不匹配。对应路径未故障注入。
- **运行态通知仍 best-effort：** 业务事务后 Emit 失败只记日志，不回滚/重试；本轮没有数据库短暂故障时的 outbox/补偿测试。设计未明确 SLA，列为可靠性待决，不把它和已复现的隐私过滤问题混为一谈。Issue opened/commented/closed 常用路径有集成测试；takedown/restore/appeal/quarantine 各类通知的去重与故障重试未逐一在本次独立复跑中验证。
- **Agent-only MCP 覆盖边界：** 本轮 integration 的 `TestMCPP2ToolsFlow` 直接走 MCP 工具调用路径且 PASS，覆盖 Issue/评论/关闭重开/举报/通知/查询/治理的自动化子流，不依赖 Web；但未做单独人工 MCP client session，也未覆盖完整失败 `nextSteps`、所有通知事件类别及管理员 replay，不能把这些未覆盖面记为 PASS。
- **自检工具 SKIP：** 四脚本 `--self-check` 都 exit 0，但每项各有 `shellcheck 未安装` 的一个 SKIP；本复评不把 shellcheck 当 PASS。主 gate 的唯一 SKIP 仍是 3 个允许的 MockLDAP 场景。

## 7. 最终签署与合并条件

**最终裁决：REJECT，不建议合并。** Candidate `317b71b` 的复跑门禁总体 exit 0，三个允许的 MockLDAP SKIP 被如实列出；但复评确认 P1 catalog 非快照漏项、P1 purge 竞态及 external migration drill 预存库 DROP 风险仍未闭环。另有 P2 私有举报陈旧 replay、M01.8 证据包错配，以及通知 metadata/游标、分页截断、S5 合法状态恢复等问题。原分支 `p2-issues-mirror` 仍停 `5294b62`，整改提交位于另一个 `p2-remediation` 分支；不可把报告/门禁结果当作已合并该分支的证据。

**合并前必须：**

1. 修复私有举报 admin HTTP/MCP replay 的目标可见性复查；修 MCP manage_issue number 重放与 action-specific scope；M01.8 动作 evidence 必须记录实际 replay 请求/响应并校验哈希。
2. 让包级/版本级 purge 与所有缓存写（packument/manifest/dist/files/sync extraction）在同一失效代次下线性化；补“暂停 origin→purge→放行”真实竞争测试，并验证 404/410 tombstone 与 purge 存储错误不推进健康/游标。
3. 使 catalog 扫描对分页期间的并发改动无遗漏；补在 page1/page2 之间新增/更新的测试；游标状态持久化失败不得在内存或后续保存中前进。
4. 修 external DB 演练模式：已有目标库必须拒绝或仅用经独立确认的 disposable DB；不能按“不删除库”的注释接受 `DROP DATABASE`。修 S5 为合法闭合 completed Issue，并完整核对关系/状态。
5. 修全量列表 cursor 环为显式错误，修 participant counts、通知未读数/游标过滤、MCP nullable schema、通知 Web 第 51 条之后不可达与 Studio pending/error 计数；补多页 UI/API 回归和契约更新。
6. 扩充 fake-PASS auditor 负控，使新的 pass/check/ID/metadata 断言各自有独立反例；把 E2E/migration teardown 失败计入最终非零结果。
7. 修复后把代码合入实际候选分支，在一个新的干净 SHA 上重新串行跑全部门禁，并补足浏览器 1440/390/320、多语言/主题、Studio/admin/report/notification 分页走查。完成前不建议合并。

**独立复评签署：雅集 P2 独立评审负责人**
**日期：2026-12-02**
