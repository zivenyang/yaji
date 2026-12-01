# P1 整改终版复评（task-37，已被二轮外审推翻）

> **⚠️ 2026-12-01 二轮外审 REJECT（候选 6093923d）：本文件的 P1 PASS 仅对上一轮 `8c55235` 有效，已被对合并后 `main` 的独立交付评审推翻。** 新问题（R-01~R-05、A/S/W/Q 系列）与整改见 [p1-review2-remediation.md](p1-review2-remediation.md)；本文件保持历史记录，不得作为合并/发布/升级依据。

**评审人：** agent-1（reviewer，只读评审）
**日期：** 2026-12-01（Asia/Shanghai）
**代码冻结：** `7c7fd17`；最终证据提交：`a6b95e3`
**依据：** `docs/review/p1-independent-review-remediation.md`、lead 2026-12-01 “全部收尾”裁决、最终门禁证据（`docs/verification/p1-remediation/lead-final/`）。
**边界：** 未改生产代码；仅写 `docs/review/`。
**重要：** 旧 [p1-final-review.md](p1-final-review.md) 的 PASS 已被独立评审 REJECT，保持 **VOID**；本文件是整改后的唯一复评签署，**不复用旧 `45af72d` PASS 证据**。

---

## 0. 最终结论：**P1 PASS（整改后）**

- **全部 P0-01/P0-02/P0-03/P0-04 清零（PASS）**。
- **P1-01～P1-18 全部完成/通过**；其中 P1-03 break-glass、P1-04 扫描范围、P1-05 两项白名单 SKIP、P1-08 失败事务孤儿对象由 lead 显式裁决/接受（见 §4）。
- **P2-02/P2-03/P2-04 Web 整改 PASS**，无阻断。
- 最终门禁在新库/新桶/新栈上全部 PASS：`make verify`、全量集成 22 包、smoke 52/0、strict e2e 64/0/0/2（仅白名单 SKIP）、e2e 负控 5/5 非零、隔离负控 6/6、docker-smoke 36/0（内含 52/0）。
- **可合并/发布（整改后 P1 PASS）**：无剩余 P0/P1 阻断；P2/低风险项见 §4，不阻塞。

---

## 1. P0 逐项签署（全部 PASS，零残留）

| ID | 结论 | 关键证据 |
|---|---|---|
| **P0-01** Registry files 同源内容隔离 | **PASS** | `TestP0_01RegistryFileContentIsolation` 独立真实 PG+RustFS PASS：HTML/SVG/XML/JS/CSS/PDF/WASM 降级 `text/plain`/octet-stream、`Content-Disposition: attachment`、`nosniff`、CSP sandbox/`frame-ancestors 'none'`、GET/HEAD/304 安全头一致、关闭预览仍不可内联。 |
| **P0-02** 分发授权/缓存/allowDownload | **PASS** | `TestDistributionPolicyP0` + `TestPackageDistDistributionPolicy` + `TestP1DownloadTicketRevalidatesState` PASS：票据/包/Registry 三入口统一 `workstate.CanDistribute`；allowDownload=false 一律 403 `download_disabled`（owner/admin 不例外）；私有 404、下架 410/404、隔离 409/404、撤回/未发布 404；预览独立；私有/拒绝响应 `private,no-store`；公开元数据 30s、公开分发短缓存。 |
| **P0-03** 存量 0007 归档升级转私 | **PASS** | `TestMigration0010LegacyArchivedPrivatized` PASS：0007 公开归档 → private、下载/预览票据撤销、`p1_legacy_archived_privatized` 清单、0010 重跑幂等、升级后新 auto 归档仍 public；真实 drill 匿名详情/Registry 404、owner 200。OBS-1 已由 lead §4 #10 接受：runbook 人工通知，产品内提示 P2。 |
| **P0-04** 精确版 build metadata | **PASS** | `TestExactSemverBuildMetadataP0`、`TestPackageBuildMetadataExactResolutionHTTP`、`TestP1_10MCPBuildMetadataExactVersion`、`TestSelectVersionExactBuildMetadataStrict`/`TestSelectVersionBuildMetadataStrict` PASS：`1.0.0+first/+second` 逐入口命中正确 versionId/dist.sha256；无 build 多义 404、不存在 build 404；撤回/隔离后固定 build 404，不回退。 |

**P0 失败复现→修复→回归：** 0010 触发器/归档夹具（红→绿）、allowDownload/私有/下架矩阵（红→绿）、build metadata 精确匹配（红→绿）、Registry 内联安全头（红→绿）均已有独立测试和真实 drill/容器证据；旧 PASS 未复用。

---

## 2. P1 逐项签署

| ID | 结论 | 关键证据/口径 |
|---|---|---|
| **P1-01** 法务公开门禁 | **PASS** | `TestLegalAndSecretPublishGates`（首版冲突 409、确认后公开、公开作品追加冲突版 409、未声明正例）+ `TestManualApprovalLegalStaleP1_01`（manual 审批遇冲突 409，approval 未 approved、作品仍 private）PASS；版本投影含 `license_source/legal_detection`，manual 执行与公开切换共用守卫。 |
| **P1-02** manifest 一致性 | **PASS** | 0010 触发器允许 ready→published 同事务重建 manifest（tarball dist 不变），发布后改 manifest/dist 仍拒绝；`TestMigration0010AllowsManifestRebuildOnPublish`、`TestPublishManifestRegeneratedP1_02`、`TestRegenerateManifestAfterLegalChangeKeepsDist` PASS。 |
| **P1-03** 治理读/break-glass | **PASS（显式裁决）** | 作者 `GET /api/works/{id}/moderation` 仅返回公开理由摘要，不返回 `reasonInternal`；管理员保留内部理由；匿名 404；管理员治理读需 admin 角色（Agent 需 `yaji:admin`）；break-glass P1 不实现、契约/验收显式记录 P2，未静默降级。`TestGovernanceTakedownRestoreAppeal` PASS。 |
| **P1-04** 同步凭据扫描 | **PASS** | `TestLegalAndSecretPublishGates` 命中 AWS token→409 `secret_detected` 且响应不含秘密原文；`internal/secretscan` 全量 PASS；create_version/Git 导入同事务 `persistVersionScan`；私有警告/公开阻断共用扫描。 |
| **P1-05** e2e 门禁真实性 | **PASS（2 个白名单 SKIP）** | strict e2e **64 PASS / 0 FAIL / 0 PEND / 2 SKIP，exit 0**；SKIP 仅 N09.5（Issues/P2+人工视觉）与 N10.5（旧对象物理审计，已由迁移 drill 覆盖）；错误 admin 负控 5/5 非零、`ADMIN_CREDENTIALS_MISSING`；证据一动作一文件、票据路径脱敏、TTL/撤销校验；负控 5/5 已由 reviewer 独立复跑 PASS。 |
| **P1-06** 隔离默认 | **PASS** | `test-integration` 未显式 `YAJI_TEST_ISOLATION=1` 默认拒绝；smoke 强制 allowlist/实例 ID；隔离负控 **6/6**（reviewer 独立复跑 PASS）；最终隔离集成 `yaji_it_final`/`yaji-it-final` 22 包 ok、0 FAIL、exit 0；清理失败非零、不碰共享 seed 账号。 |
| **P1-07** 回填完成判定 | **PASS** | 报告 remaining/migrated/verified/deleted/failed；`-limit` 有剩余 exit=1 且拒绝收紧；`-cleanup-only` 幂等、删除失败保留旧对象、对象不可达失败；drill `-limit=2` 剩余=5 exit=1、完整 apply remaining=0；`TestBackfillRemainingAndCleanupFailure` 等 PASS。 |
| **P1-08** 引用与 GC | **PASS（R-03 限制已接受）** | 按出现次数 `ReleaseVersionReferences`、同摘要跨版本 ref=2、释放 8 次归零；GC advisory lock/失败保留行/`ReconcileRefCounts`；`TestBlobsReleaseByOccurrenceAndGC`/`TestBlobsReconcileRefCounts` PASS；失败事务 S3 孤儿对象桶级扫描 P1 不做（P2，lead 接受）。 |
| **P1-09** @next/墓碑/Fork 锁 | **PASS** | `@next` 只看显式 `prerelease`（`TestSelectVersionNextExplicitPrerelease`/`TestNextUsesExplicitPrereleaseField`）；删除写 90 天 `work_slug_tombstones`、availability 墓碑；Fork 已发布锁 slug 409（`TestDeleteTombstoneAndForkSlugLockP1_09`）；别名 TTL 90 天单测 PASS。 |
| **P1-10** MCP 覆盖 | **PASS** | `TestP1_10MCPGovernanceClosedLoop` PASS：下架（wma_ actionId + aud_ auditId 与 operation 审计一致）→申诉（apl_+aud_）→作者治理摘要→管理员列表/decide→复核可读；新增工具/后台作品/Registry 健康/精选/成员处置；scope 403/nextSteps；tools/list 最终 63。 |
| **P1-11** MCP 原子与审计 | **PASS** | `TestP1_11MCPSettingsAtomicAudit`（混合提交 invalid_params 无部分写入、真实 `aud_` auditId、同键异体 409、audit_missing+nextSteps）+ `TestGovernanceAuditIDsP1_11`（审计注入回滚）PASS。 |
| **P1-12** 事件 | **PASS** | `internal/analytics` 全量 PASS；`TestP1_12RegistryDistInstallEvent`、`TestP1InstallEventThreeEntrances/NegativeSemantics`、`TestP1ViewDedupWorkDimensionCrossVersion`、`TestP1ViewVisitorKeyLoginIgnoresIPUA`、`TestP1AnalyticsExclusionsAndWriteFailure` 独立 PASS；30 天清理命令 `yaji-analytics-cleanup` 与运行检查证据；HEAD/304/失败/owner/admin/Agent 语义覆盖。 |
| **P1-13** 侧通道 | **PASS** | `TestBookmarkPlaceholderP1_13`（不可读收藏最小占位/快照，不泄露 summary/协议/统计/指针）、`TestPackageAliasRedirectRequiresTargetReadable`（私有目标 308 前 404）、`TestP1_13IdempotentReplayStateGuards`（重放过角色/状态守卫）PASS。 |
| **P1-14** manual 首次语义 | **PASS** | `TestManualOnlyFirstPublicP1_14`（首次 202+approvalId、复公开直接 200 无 approvalId、quality 队列只读）、`TestP1_10MCPManualVisibilityFlow`（MCP 首次 pending_approval→管理员批准→公开；复公开直接 200）PASS；HTTP/MCP/导航同一 `publishReview` 开关。 |
| **P1-15** 运维命令 | **PASS** | 镜像 6 工具（admin/backfill/migrate-storage/gc/seed/yajid）；`-skip-storage` 不连接 S3；`make backup` 默认路径、`make restore` 最新备份到新 project；离线链源/恢复指纹一致、7/7 版本 dist+manifest 字节一致、旧 `versions/`=0；runbook 旧列 SQL 修复，`make p1-backfill APPLY=1` 实测可用。 |
| **P1-16** 合法包边界 | **PASS** | `Blobs.Put` 0 字节（`sha256:e3b0c442…`）、dist 空文件、长 ASCII 单段/USTAR 边界/中英文路径/确定性测试 PASS（`TestBlobsPutEmptyFile`、`TestBuildEmptyFile`、`TestBuildLongSingleSegmentASCII` 等）。 |
| **P1-17** 缓存分层 | **PASS** | `TestP1_17RegistryCacheLayering` PASS：latest/next 30s must-revalidate、精确 manifest/dist/files immutable、304 条件请求、下架 410/转私 404/隔离 404 不返回 304、拒绝响应 private/no-store；条件请求先过可见性+CanDistribute。 |
| **P1-18** 上传清理 | **PASS** | `TestP1_18ConsumedUploadCleanupAfterCommit`、`TestP1_18ConsumedUploadSweeperPaginationConcurrency`、`TestAgentAtomicRecovery` PASS；清理 hooks 延后至幂等事务提交后，回滚丢弃；分页 20+5/过期/4 路并发；失败保留行可重试。 |
| **P2-02/P2-03/P2-04** Web | **PASS（视觉低风险）** | `pnpm --dir web test` **122 pass / 0 fail**、typecheck/build exit 0；真实浏览器走查证据（含 320/390、明暗、中英、发布全流程）已落 `docs/verification/p1-web-real/`；P2-02 320px 英文建议最终人工截图复核，不影响 P1。 |

---

## 3. 最终门禁证据（整改后新库/新桶/新栈）

| 门禁 | 结果 | 证据 |
|---|---|---|
| `make verify`（gofmt/vet/build/Go 单测/Web） | **exit 0**（Web 122/122、typecheck/build；reviewer 独立复跑也 exit 0） | `docs/verification/p1-remediation/lead-final/verify-final.log`；`/tmp/p1review/final37-verify.log` |
| 全量集成（独立 `yaji_it_final`/`yaji-it-final`，无并发） | **exit 0，22 包 ok，0 FAIL** | `lead-final/integration.log` |
| 全量 API + analytics（reviewer 独立 `yaji_review_final37`/`yaji-review-final37`） | **exit 0**（API 28.261s / analytics 1.130s）；定向 P1-03/P1-12 全 PASS | `/tmp/p1review/final37-api-analytics.log`、`final37-focused.log` |
| `make smoke`（8098 新实例/新库/新桶） | **PASS 52 / FAIL 0，exit 0** | `lead-final/smoke.log` |
| `YAJI_E2E_STRICT=1`（allowlist+实例 ID+新证据目录） | **PASS 64 / FAIL 0 / PEND 0 / SKIP 2，exit 0**；SKIP 仅 N09.5/N10.5 | `lead-final/e2e-summary.txt` |
| e2e 负控 | **5/5 按预期非零**（含 `ADMIN_CREDENTIALS_MISSING`） | `lead-final/negative-controls.log`；reviewer 在最终栈独立复跑 5/5 PASS（`/tmp/p1review/final37-negctl.log`） |
| 隔离负控（test-integration/smoke/e2e） | **6/6 拒绝共享/未授权目标** | `docs/verification/p1-remediation/isolation-negative-controls/`；reviewer 独立复跑 6/6 PASS（`/tmp/p1review/final37-isonctl.log`） |
| `docker-smoke`（最终栈 HEAD `7c7fd17`，镜像 `453076ee13eb`/`5a7d767b2b63`） | **PASS 36 / FAIL 0（内含 yaji-smoke 52/0）** | `lead-final/docker-smoke.log`；reviewer 独立复跑 PASS（`/tmp/p1review/final-docker-smoke-reviewer.log`） |

**复跑口径：** 所有独立复跑均使用隔离 PG/RustFS/容器栈（`yaji_review_final37`/`yaji-review-final37`、`yaji_review_r34`、最终 `yaji-p1` 栈），未使用共享 `yaji`/`yaji_test`/`yaji_seedtest`，未复用旧 45af72d 的 PASS 日志。

---

## 4. 显式裁决/已知限制（不阻塞）

1. **P0-03 OBS-1**：lead 裁决接受 runbook 人工通知 owner（设计 §7.2 允许“转私有或通知 owner”二选一）；0010 已转私+撤票+清单，产品内专属提示列 P2。
2. **P1-03 break-glass**：P1 不实现；管理员治理读仅公开/已下架且 ever_public，不做从未公开私有作品的 break-glass；契约/验收显式记录 P2。
3. **P1-05 白名单 SKIP**：N09.5（Issues/P2+人工视觉）、N10.5（旧对象物理审计，已由迁移 drill 覆盖）；strict 模式不把 SKIP 计 PASS，缺 key/critical SKIP 非零。
4. **P1-08 R-03**：失败事务已写 S3 但未登记 `blobs` 的孤儿对象，P1 不做桶级列举清理（P2）；refcount 释放/GC 保留行/对账已通过。
5. **P1-04 扫描范围**：按 lead 裁决的最小高置信模式（私钥/AWS/GitHub/GitLab/Slack/通用高熵），P1 不承诺完整秘密管理/PII 扫描。
6. **P2-02 视觉**：320px 英文裁切已修并有真实浏览器截图；最终批次可再做一张人工复核，不阻塞 P1。
7. **P2 范围**：Issues/举报/通知、镜像 proxy/sync、break-glass、产品内 0010 提示等 P2，不在 P1 验收冒充。

---

## 5. 合并/发布结论

**P1 PASS（整改后）**。P0 全部清零，P1 必改项全部完成或经 lead 显式裁决接受，最终门禁（verify/集成/smoke/strict e2e/负控/隔离/docker-smoke）全部通过；旧 `p1-final-review.md` PASS 保持 VOID，不得恢复。

**QA 串行门禁 corroboration：** QA 用 `scripts/p1-final-gates.sh` 在一次性隔离 Docker 栈串行复跑 **7/7 PASS**（`docs/verification/p1-remediation/final-gates/20261201055128-52405/summary.tsv`，证据提交 `1419703`）：make verify 0/122 tests、strict e2e 64/0/0/2（仅白名单 N09.5/N10.5）、e2e 负控 5/5、隔离负控 6/6、smoke 52/0、隔离集成 22 包、docker-smoke 36/0。与 lead-final 及本 reviewer 独立复跑一致，无负控/白名单 SKIP 差异，不改变 **P1 PASS** 结论。

**可合并/发布的边界：** 使用冻结代码 `7c7fd17` + 证据 `a6b95e3` 对应的最终制品；不得用旧 45af72d 证据替代；P2/§4 已接受项按计划后续处理。若冻结后代码有任何生产行为改动，必须重新跑 §3 全部门禁并重新签署。

**签署：** agent-1，2026-12-01，task-37。
