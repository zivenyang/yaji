# 雅集 P1 验收记录（历史快照，已作废）

> **⚠️ 2026-12-01 更正：本文的 PASS 签署已被独立评审推翻（候选 45af72d，签署 REJECT）。** 已确认 P0-01～04 与多项 P1 缺陷；本文件仅作历史证据，不再作为合并/发布依据。整改与复评见 [p1-independent-review-remediation.md](../review/p1-independent-review-remediation.md) 与 `docs/review/p1-remediation-review.md`（待产出）。

**目标：** 按 `publish-model-redesign.md` v1.5 与 `publish-model-p1-plan.md` §6 记录 P1 全链路验收证据；只有本文标记 PASS 且附原始命令/证据文件的项目才算通过。**状态以最后一轮复跑为准，不沿用历史快照。**
**分支/worktree：** `p1-publish-model`（`.agents/worktrees/p1-publish-model`）。**开始：** 2026-12-01。

## 0. 验收环境

| 项 | 值 |
|---|---|
| Go / Node / pnpm | go1.27.1 / v24.19.0 / 10.12.4 |
| PostgreSQL | 127.0.0.1:55432（Docker `yaji-postgres-1`） |
| RustFS | 127.0.0.1:59000（Docker `yaji-rustfs-1`） |
| 应用 | 主站 8088 / 预览 8089（本地二进制或 Docker 栈 18080/18081） |
| 迁移 | 0001→0008（0008 sha256 `c071f6e…`，见 `docs/review/0008-migration-review.md`） |

## 1. 交接 §5 十一节点

| # | 节点 | 状态 | 证据/命令 |
|---|---|---|---|
| 1 | 发布：创建（不选类型）→分片上传多文档 ZIP→自动识别 doc/collection→LICENSE 自动发现→预发布/正式版→公开即时生效 | PASS | 真实浏览器发布全流程（agent-5，seed 实例）：创建不选类型（slug `@linjian/zou-cha-zhou-bao`）→3 文件 Store ZIP→multipart 分片→complete→版本 201 自动识别 `doc/collection` high→LICENSE 检测 MIT→作者确认 `licenseSource=user`→发布 1.0.0（default/latest）→公开即时生效→1.1.0-rc.1 预发布（default 仍 1.0.0、latest=rc）。截图与报告 `docs/verification/p1-web-real/`；独立实例严格 e2e 亦 PASS（agent-3：64 PASS/0 FAIL/0 PEND/2 SKIP）。 |
| 2 | 默认版本：v1.2.0 → v1.3.0-beta.1（@latest 仍 v1.2.0/@next=beta）→ v1.3.0（@latest 切换） | PASS | agent-3 严格 e2e N02 PASS；集成 `TestP1DefaultLatestPrereleaseResolution`/`TestFixedVersionImmutabilityAndWithdraw`/`TestVersionQuarantineAndRestore`；`@latest` 不回退预发布、`@next` 指向 beta、撤回/隔离自动回退均覆盖。 |
| 3 | 归档：详情 200+徽标；预览/下载/Fork/收藏可用；发版/编辑/评论 409；解档恢复 | PASS | lead 手工：归档 200 `state=archived`；匿名详情 200；发版 409 `work_archived`；解档 200。agent-2 集成 `TestArchiveReadOnlyAndBookmark`/`TestWorkArchiveUnarchiveAndDelete` 覆盖归档票据不撤/Fork/收藏/删除；前端真实走查归档只读与 owner 解档正常。 |
| 4 | 治理：总览/内容治理/申诉/隔离可用；默认无审批队列、manual 才显示；管理员直接下架→公开面 410/404、预览/下载/Fork 拒绝；owner 可见理由/申诉；恢复原状态；审计存在 | PASS | lead 手工：takedown 200 actionId、匿名 410、Registry 410、发现流移除；owner moderation 含理由摘要+canAppeal；申诉 201；admin appeals + decide accepted `restored:true`；restore 后 200；audit 记录齐全。agent-3 严格 e2e 覆盖默认无审批队列/manual、单版隔离/恢复、410/404 配置、管理员治理只读；reviewer task-19 8/8 负向 PASS。 |
| 5 | 收藏：收藏作品后发新版、撤回旧版、转私再公开，收藏仍在 | PASS | 集成 `TestArchiveReadOnlyAndBookmark`/`TestP1WorkLevelBookmarkPersistence`；agent-3 严格 e2e N05.4；显式 versionId → 400 invalid。 |
| 6 | 包标识：中文标题拼音 slug、重名后缀、`@owner/slug@1.0.0`、改名后旧 slug 308/redirectedTo、首次发布后改 slug 409 | PASS | lead 手工创建「周报速写 E2E 验证」→ `@linjian/zhou-bao-su-xie-e2e-yan-zheng`；task-16 单测 + agent-3 严格 e2e N06 覆盖重名 -2、availability、别名 308/redirectedTo、slug_locked 409；Registry/包解析实测 latest/next/精确版。 |
| 7 | 类型/法务：多文档无主文件可发布；根 index.html=site；混合包=bundle；清单与 LICENSE 冲突手动优先、原始文件保留 | PASS | 集成 `TestP1KindDetectionFixtures`（doc/collection、site、bundle）与 `TestP1LegalDetectionAndConflict`（MIT/custom/冲突手选优先、原文保留）；agent-3 严格 e2e N07；versionpipe 17 组表驱动测试；真实浏览器发布流程自动识别 doc/collection + MIT 检测。 |
| 8 | Agent-only：MCP 上传→确定性 tarball→发布→公开→归档→收藏→统计；失败 nextSteps | PASS | agent-7 `TestP1MCPAgentFullFlow` PASS（无 Skip，真实 PG/RustFS）；agent-3 严格 e2e N08.7–9 PASS；MCP tools/list 55 工具、旧名不存在、scope/nextSteps/错误结构审计 PASS（`docs/contract-audit-p1.md`）。 |
| 9 | Web 人类入口：公开详情免登录预览；固定版/dist_sha256/协议/格式/验证/精选/归档/下架分开；分享锁固定版；社交可用 | PASS | 真实 API 浏览器走查（agent-5，seed 实例）：57 张截图（36 状态/响应式 + 21 发布流程），1440/390/320、light/dark、zh/en、匿名/owner/admin；公开详情免登录预览、归档/仅预发布/无版本/410+申诉、文档集/bundle、固定版与 dist/协议/状态分开展示；Web 103 tests + typecheck/build 绿、无 any；证据 `docs/verification/p1-web-real/` 与 `p1-web-walkthrough/`。 |
| 10 | 存储/Registry：同一文件两次 tarball SHA-256 相同；公开 Registry 可拉 packument/manifest/dist；private/takedown 404/410；旧 `versions/<id>/...` 迁移后删除 | PASS | `internal/dist` golden hash PASS；lead 实测 Registry packument/manifest/dist/ETag 304/private 404/takedown 410/catalog/files；迁移演练（`docs/verification/p1-migration-drill/`）旧对象 15→0、新 blobs/manifests 齐、dist/manifest 字节一致、恢复实例可读；reviewer task-21 复审 PASS（R-01/R-04 门禁修复后复验）。 |
| 11 | 回归：固定链接、`dist_sha256`、预览票据、Fork、转私/撤回后票据撤销 | PASS | 集成 `TestTicketBindingAndRevocation`/`TestPermissionsForkAndTickets`/`TestWorksFileAndPreviewBlob`/`TestP1TarballAndRegistry`；agent-3 严格 e2e N11.2（dist_sha256+票据字节核对）；lead 实测 preview 兑换与归档放行、ready 版本拒绝。 |

状态：PASS / FAIL / PARTIAL / PEND（未实现接口）/ SKIP（有意不做，必须写原因）。

## 2. 质量门禁

| 门禁 | 状态 | 证据 |
|---|---|---|
| `make verify`（gofmt/vet/build/Go 单测/Web typecheck/test/build） | PASS | 最终重跑 exit 0（`/tmp/p1-final-verify2.log`）；Web 103 tests/typecheck/build 绿。 |
| `make test-integration`（真实 PG+RustFS） | PASS | 最终串行 exit 0（21 包 ok，`/tmp/p1-final-integration2.log`）；`internal/api` 全量 P1/MCP/治理/上传/Registry 场景通过。 |
| `make smoke`（新契约 HTTP+MCP） | PASS | 最终实例 8088：PASS 52 / FAIL 0 / exit 0（`/tmp/p1-final-smoke.log`）；qa 独立实例同 52/0。 |
| `make docker-smoke` | PASS | 最终栈 18080/18081：PASS 36 / FAIL 0（内含 yaji-smoke 52/0），exit 0（`/tmp/p1qa/final-docker-smoke.log`）。 |
| `scripts/p1-e2e.sh` 严格模式（HTTP+MCP 11 节点） | PASS | 最终实例：PASS 64 / FAIL 0 / PEND 0 / SKIP 2，exit 0（`/tmp/p1-final-e2e.log`，证据 `docs/verification/p1-e2e/`）。 |
| 浏览器走查 1440/390/320、明暗、中英 | PASS | 真实 API 走查（agent-5）：57 张截图（36 状态/响应式 + 21 发布流程），1440/390/320、light/dark、zh/en、匿名/owner/admin；证据 `docs/verification/p1-web-real/`；另有样例/mock 走查 38 张存档 `p1-web-walkthrough/`。 |
| 迁移演练：空库/开发夹具/旧对象清理/备份恢复 | PASS | `docs/verification/p1-migration-drill/` 7/7 步 PASS（0007→0009+回填、dry-run/幂等/失败回滚、backup→restore、空库 seed、R-01 复验）。 |

## 3. 已知风险与 P1 例外（必须随最终交付说明）

1. 设计 §3.3.4 要求默认放行前举报/通知同批；P1 沿用旧 `feedback.kind=report` 队列 + 下架/申诉兜底，Issues/举报/通知 P2 同批替换——验收时按此差异标注，不冒充已满足。
2. P1 不实现异步恶意扫描器；只交付 `quarantined` 状态、隔离/恢复 API、队列计数与模拟命中路径（D-06）。
3. `YAJI_ADMIN_TAKEDOWN_APPROVAL` 双人审批留 P2；P1 管理员直接处置（D-02）。
4. 治理/申诉记录随作品/用户删除 cascade（设计 §4.6 原样）；`audit` 以 target_id 留痕，P2 再评估保留策略（D-03）。
5. Vue/React 专用 SPA 预览后置；P1 只验证单 HTML 与简单相对路径静态站，复杂 SPA 标「后续支持」并提供下载（不伪造可运行预览）。
6. 镜像 proxy/sync 在 P2；P1 只做只读 Registry。
7. **R-03（lead 明示接受）**：事务回滚后已写入 S3、但未登记 `blobs` 的孤儿对象不在 GC 视野；P1 不做桶级列举清理（P2 补）。`blobs.ref_count` 归零对象由 `Blobs.GC` 回收（删除失败保留行重试）。
8. **已知低风险**：admin moderation 的 `quarantinedAt` 在无 active action 的脏数据下为 null（已改 `*time.Time` 防御）；Registry 对 published-but-missing-dist 版本静默不出现在可解析列表（P1 数据路径保证不出现）。

## 4. 最终验收运行记录

（按时间追加，保留原始输出文件路径与退出码；失败项不得删除。）

- 2026-12-01 严格 e2e（agent-3 独立实例 28190：DB `yaji_a3_audit`、bucket `yaji-p1-audit-a3`，auto 模式）：`YAJI_E2E_STRICT=1` → **PASS 64 / FAIL 0 / PEND 0 / SKIP 2**（SKIP：N09.5 Issues/P2+人工视觉、N10.5 旧对象迁移审计）。证据 `/tmp/p1-audit-a3/` 与 `docs/contract-audit-p1.md`。
- 2026-12-01 契约审计（agent-3）：定向 56 项 **PASS 54 / DIFF 1 / FAIL 0**；DIFF 为 WorkCard null 字段 omitempty（已由 lead 修 model.go）；无阻断差异。
- 2026-12-01 Docker 部署栈（agent-7，独立 project `yaji-p1` 新卷）：迁移 1→9、seed 16 作品/19 版本、slug NOT NULL、dist 齐全；HTTP 23/23、OAuth PKCE+MCP 12/12、预览 8/8；`docs/verification/p1-docker-bringup.md`。
- 2026-12-01 迁移/备份恢复演练（agent-4）：旧库 0007→0009+回填、dry-run/幂等/失败回滚、backup→restore、空库 seed 全部 PASS；`docs/verification/p1-migration-drill/`。
- 2026-12-01 Web 真实 API 走查（agent-5）：发布全流程 + 57 张截图、103 Web tests；`docs/verification/p1-web-real/`。

### 4.1 最终门禁运行（2026-12-01，commit e0314ba + docs 7232c80）

| 门禁 | 结果 | 证据 |
|---|---|---|
| `make verify` | **PASS（exit 0）** | gofmt/vet/build/Go 单测全绿；Web 103 tests、typecheck、build 绿；`/tmp/p1-final-verify.log` |
| `make smoke`（最终实例 8088，新库 `yaji_p1_final`/新桶 `yaji-p1-final`） | **PASS 52 / FAIL 0（exit 0）** | `/tmp/p1-final-smoke.log`；覆盖默认公开/默认与最新/预发布/包解析/类型/法务/分片上传/tarball/Registry/治理/收藏/事件/MCP 治理 |
| `YAJI_E2E_STRICT=1 scripts/p1-e2e.sh`（同最终实例） | **PASS 64 / FAIL 0 / PEND 0 / SKIP 2（exit 0）** | `/tmp/p1-final-e2e.log`；证据 `docs/verification/p1-e2e/`；2 SKIP 为 Issues/人工视觉（P2）与旧对象物理审计（由迁移演练覆盖） |
| `make test-integration`（真实 PG+RustFS，串行、无并发 agent） | **PASS（exit 0，21 包 ok）** | `/tmp/p1-final-integration2.log`；`internal/api` 全量 P1/MCP/治理/上传/Registry 集成通过 |
| `make docker-smoke`（最终栈 18080/18081，project yaji-p1、镜像 ae7831d2/f207845） | **PASS 36 / FAIL 0（exit 0；内含 yaji-smoke 52/0）** | `/tmp/p1qa/final-docker-smoke.log`；覆盖 SPA/缓存、llms/agent-kit、session.publishReview、WorkCard 新字段/旧字段消失、固定版 404、@latest、归档默认可见、tarball sha256=dist_sha256、预览 CSP/no-store、Registry/private/takedown、MCP 401+resource_metadata、nginx 票据日志脱敏 |
| 浏览器走查（真实 API） | **PASS** | `docs/verification/p1-web-real/`（57 张截图+报告）；Web 103 tests |
| 迁移/备份恢复演练 | **PASS** | `docs/verification/p1-migration-drill/`（7/7 步，R-01 修复后复验） |
| Docker 部署栈（最终重建） | **PASS** | `docs/verification/p1-docker-bringup.md` §7：标准端口、新卷、seed 16/19、HTTP 23/23、MCP 12/12、预览 8/8、全量 api 集成 0 FAIL |
