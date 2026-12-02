# 雅集 P2 最终独立复评与门禁签署（task-8）

**评审人：** agent-6（reviewer，只读；不修改生产代码/测试/配置，不提交 git）
**日期：** 2026-12-01
**任务：** task-8 新 SHA 最终独立复评与门禁签署
**runtime 冻结 SHA：** `834ef75`（lead 冻结）
**证据树 SHA：** `e7a4527`（QA 最终脚本/回归断言提交；相对 834ef75 仅 `scripts/p2-e2e.sh` 变化，backend/web 运行时无差异）
**评审收尾时 HEAD：** `98e6011`（e7a4527 之后仅证据/文档/测试脚本提交；`git diff --stat 834ef75..98e6011 -- backend web deploy docker-compose.yml Makefile llms.txt` 为空）
**QA 最终 runId：** `20261201T1535-final`
**独立复跑证据：** `docs/review/evidence/p2-final-review-20261201T125428Z/`
**交叉核验：** agent-7 独立复评 `docs/review/p2-final-review-agent7.md`（结论一致：PASS）

## 1. 签署结论

**PASS（无 blocker）。** 在 runtime `834ef75` / 证据树 `e7a4527` 上，reviewer 独立串行复跑 P2 四门禁（严格 e2e、镜像 e2e、迁移演练、负向控制）全部真实断言通过、0 FAIL、0 SKIP；架构守卫（含 `YAJI_ARCH_STRICT_ROUTES=1`）、`go vet`/`go build`、`make verify` 独立通过；QA 最终证据 `20261201T1535-final` 四门禁 + 自检/负控自检齐全且 `metadata.gitCommit=e7a4527`；lead 侧 `make test-integration`（run `20261201125526-93678`）与 smoke/docker-smoke 已报通过（原始日志见 §5 残余说明）。

**签署条件（均已在本报告记录）：**
1. 双 SHA 必须同时记录：**runtime=834ef75 / evidence tree=e7a4527**（避免误认为证据直接跑在 834ef75；两者 backend 无差异）。
2. 集成 run 的 3 个 SKIP 为 MockLDAP 环境型，**环境豁免**（非产品错误 SKIP）。
3. A4 静态守卫残余、A3 游标 fail-closed 分页截断、B4/B5/B6/B8 均列为 **接受残余 / 建议 P3**（§4）。
4. lead 侧 smoke/docker-smoke 原始日志未入库，建议在最终答复附命令+日志路径（§5 残余 3）。

## 2. 门禁结果（reviewer 独立执行 + QA/lead 证据交叉）

reviewer 于 `e7a4527` 工作树、HEAD 干净状态下**串行**执行（12:54:28Z–12:57:26Z，不与 QA 并发；docker 隔离栈/一次性 PG 随机端口、结束清理）：

| 门禁 | 命令 | reviewer 独立结果 | QA 最终结果（20261201T1535-final） |
|---|---|---|---|
| 严格 e2e（HTTP+MCP 10 类场景） | `YAJI_E2E_ISOLATED=1 bash scripts/p2-e2e.sh` | **PASS** 101/101，FAIL 0，SKIP 0，blocked 0 | PASS 101/0/0（checks=101） |
| 镜像 e2e（proxy/sync） | `bash scripts/p2-mirror-e2e.sh` | **PASS** 40/40，FAIL 0，SKIP 0 | PASS 40/0/0（checks=40） |
| 迁移演练 | `bash scripts/p2-migration-drill.sh` | **PASS** 57/57，FAIL 0，SKIP 0 | PASS 57/0/0（checks=57） |
| 负向控制 | `bash scripts/p2-negative-controls.sh` | **PASS** 13/13 按预期，unexpected 0，skipped 0 | PASS 13/13，skipped=0 |
| 自检（四脚本 `--dry-run`） | `--self-check` | 未重复跑（QA 已入库） | PASS 4/4（skip=1 仅 shellcheck 未安装） |
| 负控自检 | `--self-verify` | reviewer 早前版本实测 11/11、10/10 | PASS：e2e 11 类、mirror 10 类、migration 9 类（真实 PG） |
| 架构静态守卫 | `go test ./internal/architecture -count=1` | **PASS** | — |
| 架构严格路由 | `YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1` | **PASS**（`TestServerRoutesMatchContract` 真实执行未 SKIP） | — |
| vet/build | `go vet ./internal/policy ./internal/api ./internal/issues ./internal/reports ./internal/notifications ./internal/mirror && go build ./...` | **PASS** | — |
| make verify | `make verify` | **PASS**（RC=0，含 go vet/build、后端单测、架构严格、Web test/build） | lead 报 PASS |
| 隔离集成 | `make test-integration` | 未由 reviewer 重跑（lead 负责） | PASS：run `20261201125526-93678`，metadata `gitCommit=428cb77`，`testExit=0`，`PASS=1106 SKIP=3 FAIL=0`；3 SKIP 均 MockLDAP 环境型（豁免，见 §5-2） |
| smoke / docker-smoke | `make smoke` / `make docker-smoke` | 未由 reviewer 重跑（lead 负责） | lead 报 smoke 52/0、docker-smoke 36/0（含完整 smoke 52/0，见 §5-3） |

reviewer 独立 e2e 证据关键片段（`docs/review/evidence/p2-final-review-20261201T125428Z/.../e2e/run.log`）：`PASS=101 FAIL=0 SKIP=0（检查 101 项）`、`严格 e2e 通过：10 类场景全部真实断言通过（SKIP=0）`；含本轮新增的 `M03.11 匿名列表 cursor 不泄漏内部 Issue ID`、`M04.17 HTTP owner 管理 scope 边界（feedback-only 403 无副作用；publish 成功）`、`M05.9 管理员不能治理 effective-internal Issue`、`M05.10 work issues_visibility=internal 管理员治理 404`、`M05.11 role=admin+仅 yaji:read 读 hidden Issue 404`、`M06.13 private 作品举报 decide 404 且不误处置`、`M09.11 owner 管理需 yaji:publish scope` 全部 PASS。

## 3. C1 证据链核对（不复用旧 PASS）

1. **QA 最终证据齐全**：`docs/verification/p2/20261201T1535-final/{e2e,mirror,migration,negative}` 四门禁 result 全 PASS；`checks.txt` 分别 101/40/57 行；`run.log` 原始输出完整（e2e 101 项、镜像 proxy+sync 冷/热/ETag/stale/purge/断网、迁移 P1→0013/空库/备份恢复/失败回滚、负控 13 用例）；四门禁 `metadata.gitCommit` 全部为 `e7a4527`，`finishedAt` 与 runId 一致；`skip=0`。
2. **自检/负控自检已入库**：`20261201T1535-selfcheck`（4/4 PASS）与 `20261201T1535-selfverify`（e2e 11/10、mirror 10、migration 9 类合成错误全部检出）均在 `e7a4527` 上执行。
3. **旧 runId 已从树中删除**：`git ls-tree HEAD docs/verification/p2/` 仅含 `20261201T1535-final`、`-selfcheck`、`-selfverify`、README；历史 1230/1245/1250/1300/1315/1420/1500 等 runId 不再作为最终证据存在。
4. **README 当前基线已更新**：`docs/verification/p2/README.md` 记录 runtime=834ef75 / evidence gitCommit=e7a4527 / 四门禁计数 / 复跑方式 / 旧 runId 作废声明。
5. **脚本可复现**：`scripts/p2-e2e.sh`、`p2-mirror-e2e.sh`、`p2-migration-drill.sh`、`p2-negative-controls.sh` 工作区 hash 与 HEAD 一致（无未提交改动）；`git diff 834ef75..e7a4527` 仅 `scripts/p2-e2e.sh`（新增断言），`git diff 834ef75..HEAD -- backend web deploy docker-compose.yml Makefile llms.txt` 为空 → 证据树与 runtime 冻结 SHA 等价。
6. **reviewer 独立证据**：`docs/review/evidence/p2-final-review-20261201T125428Z/` 为本次新 run（runId `p2-final-20261201T125428Z`），未复用任何历史 PASS。运行期间 lead 提交证据/文档导致 HEAD 前移，my evidence `metadata.gitCommit` 分别为 `e7a4527`（e2e）、`428cb77`（migration/negative）、`abec3bb`（mirror）；已核验该区间 **gate 脚本与 runtime 均未变化**，不影响结论；该并发提交现象建议在引用时一并说明。
7. **lead 隔离集成**：`docs/verification/p1-remediation/integration-runs/20261201125526-93678/result.txt`：`result=PASS`、`gitCommit=428cb77`、`testExit=0`、`cleanupFailures=0`（runtime 与 834ef75 相同）；agent-7 交叉复核原始输出 `docs/review/evidence/p2-final-agent7-20261201/integration-run-20261201125526-93678.txt`。

## 4. 残余风险与裁决（不影响 PASS）

### 4.1 A4 静态守卫残余 —— **接受残余 / 建议 P3**
现状：`c450fcd`/`2c6f1a0` 已修复状态常量比较识别、P2 action 清单、mirror 缓存值收口 policy 常量，并为常量比较补了守卫自测；但以下仍未强制：
- P2 入口守卫仍为**文件级** `Contains("policy.Evaluate")`，不校验每个入口函数都先 Evaluate；
- 规则 1 仍只匹配 `Cache-Control` 字面量，`httpx.SetCache(w, "public, max-age=…")` 这类硬编码**值**不会被抓；
- `internal/mirror` 无架构/入口矩阵测试（其缓存值已来自 policy 常量）。

**接受理由：** ①本轮已由 reviewer 逐入口人工核对 issues/reports/notifications/admin_mirror 全部 handler 均经 `policy.Evaluate*`，未发现 handler 自写授权/缓存；②行为层由本轮新增 e2e（M03.11/M04.17/M05.9/M05.10/M05.11/M06.13/M09.11）与负控覆盖，P2 四门禁在冻结 SHA 全绿；③残余是**未来回归的检测能力**风险，而非当前产品绕过；④建议 P3 实现“入口函数表 AST 检查 + SetCache 值来源检查 + mirror 入口矩阵/负控 fixture”，届时可把守卫提升为完整保证。

### 4.2 A3 游标 fail-closed 分页截断 —— **接受残余 / 建议 P3**
`3b3cbf5` 后匿名 `nextCursor` 只编码可见项，且整页被过滤时不返回 cursor（不泄漏内部/隐藏 Issue 存在性）；该行为已写入 `docs/api-contract.md`（IssueView 段“fail closed”说明）。残余：若一页 raw 行全被过滤且还有后续可见项，客户端拿不到 cursor、后续可见项不可达（功能性 UX 损失，非安全问题）。**接受理由：** 契约已显式裁决；安全侧收益（不泄漏存在性）优先；建议 P3 改为“内部循环继续扫描到可见项”或 SQL 层 viewer 过滤。

### 4.3 其他接受残余（P2 预评审 minor，非阻塞）
- **B4 写响应 no-store**：P2 创建/编辑类成功响应仍多数未显式 `private, no-store`（POST/PATCH 默认不可缓存，风险低）。
- **B5 缓存头时序**：Issue 详情先写 public 缓存头、后查评论/时间线，理论 500 会带 public 头（概率极低）。
- **B6 下架作品 admin 列表口径**：admin 可按 ID 读下架作品公开 Issue，但列表 404（治理口径不一致，非安全）。
- **B8 idempotency 重放目标态**：`/api/issues/{id}/comments` 等重放仅校验身份/scope，不复核目标态（只返回首次成功结果，不产生新写）。
以上均建议 P3 清理，不构成发布阻断。

## 5. 残余 minor（签署口径，需明确记录）

1. **双 SHA 标注**：runtime=`834ef75`，evidence tree=`e7a4527`（QA 四门禁 metadata 均为 e7a4527）。二者 backend/web 无差异；e7a4527 仅 `scripts/p2-e2e.sh`。
2. **MockLDAP 3 SKIP（环境豁免）**：集成 run `20261201125526-93678` 的 3 个 SKIP 为 `TestMockLDAPProtocol`/`…UntrustedCA`/`…HostnameMismatch`，依赖外部 MockLDAP 环境；脚本判定“无产品错误 SKIP”，非产品功能失败，签署豁免。P2 四门禁本身 SKIP=0。
3. **smoke/docker-smoke 原始证据**：lead 报 `make verify` PASS、`make smoke` 52/0、`make docker-smoke` 36/0（含完整 smoke 52/0），但 reviewer/agent-7 均未独立捕获原始日志且仓库未入库；建议 lead 在最终答复附命令与日志路径。该两项不在 P2 四门禁之内（P2 门禁为四脚本），不改变 PASS 结论。
4. **reviewer 独立证据目录**已被 lead 纳入 `98e6011`；工作区仍有该目录 mirror 的少量后写差异（finish 时间/清理 `.last-*` 等），不影响断言结果，建议最终收口时 `git add -A` 或以其 run.log 为准。
5. **复核范围**：reviewer 未重跑 `make test-integration`/`make smoke`/`make docker-smoke`（lead 负责，证据如上）；已独立重跑四门禁 + architecture(+strict) + vet/build + make verify。

## 6. 预评审问题关闭情况（task-12 → 834ef75）

| 编号 | 结论 |
|---|---|
| A1 owner 管理缺 `yaji:publish` scope | **已修复** `3b3cbf5`（requireIssueManageScope + 集成测试 + e2e M04.17/M09.11） |
| A2/B1 admin moderate 缺 works.issues_visibility=public | **已修复** `c450fcd` + `834ef75`（混合态矩阵 + M05.9/M05.10） |
| A3/B2 匿名 cursor 泄漏内部 Issue | **已修复** `3b3cbf5` + `145d020`（M03.11 + 集成回归；fail-closed 契约化，残余见 §4.2） |
| A4 守卫假覆盖 | **部分修复**（`c450fcd`/`2c6f1a0`）；残余接受/建议 P3（§4.1） |
| B3 举报 decide 未按作品状态过滤 | **已修复** `3b3cbf5`（M06.13 + 集成回归） |
| B7 admin 读 hidden 需 yaji:admin scope | **已修复** `834ef75`（M05.11 + policy 单测） |
| C1 证据链/假 PASS | **已关闭**：最终 runId 四门禁 + 自检/负控自检全绿、SKIP=0、旧 runId 删除、README 更新、脚本已提交、runtime 冻结核对为空（§3） |
| C2 result.txt/退出码顺序假 PASS | **已修复** `eb6c4bd`，最终证据由修复后脚本产生 |
| C3 覆盖缺口 | 主要缺口已补（低 scope、cursor、private report decide、effective-internal、admin scope、openCount 值断言）；A2 混合态已由 `834ef75` policy 矩阵+ e2e M05.9/M05.10 覆盖 |

## 7. 复现命令摘要

```bash
cd /Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p2-issues-mirror
git checkout e7a4527   # runtime 与 834ef75 相同
# reviewer 独立四门禁（串行、隔离；证据写 docs/review/evidence/...）
YAJI_P2_EVIDENCE_ROOT=docs/review/evidence/p2-final-review-<ts> YAJI_P2_RUN_ID=p2-final-<ts> YAJI_E2E_ISOLATED=1 bash scripts/p2-e2e.sh
YAJI_P2_EVIDENCE_ROOT=docs/review/evidence/p2-final-review-<ts> YAJI_P2_RUN_ID=p2-final-<ts> bash scripts/p2-mirror-e2e.sh
YAJI_P2_EVIDENCE_ROOT=docs/review/evidence/p2-final-review-<ts> YAJI_P2_RUN_ID=p2-final-<ts> bash scripts/p2-migration-drill.sh
YAJI_P2_EVIDENCE_ROOT=docs/review/evidence/p2-final-review-<ts> YAJI_P2_RUN_ID=p2-final-<ts> bash scripts/p2-negative-controls.sh
# 静态/构建
(cd backend && go test ./internal/architecture -count=1)
(cd backend && YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1)
(cd backend && go vet ./internal/policy ./internal/api ./internal/issues ./internal/reports ./internal/notifications ./internal/mirror && go build ./...)
make verify
```

## 8. 签署

**PASS。** runtime=`834ef75`，evidence tree=`e7a4527`，QA runId=`20261201T1535-final`；reviewer 独立四门禁 + 架构/构建/`make verify` 通过，无 blocker。残余风险均已在 §4/§5 明确接受并给出 P3 建议；本文件为 task-8 签署结论，可被 lead 在最终答复中引用。
