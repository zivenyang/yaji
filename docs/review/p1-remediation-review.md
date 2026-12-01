# P1 整改复评记录（DRAFT，等待全部收尾）

**评审人：** agent-1（reviewer）  
**状态：** DRAFT / **P1 整体仍 REJECT**；本文件只记录已完成项的先行复审，不是最终签署。  
**依据：** [p1-independent-review-remediation.md](p1-independent-review-remediation.md)（整改计划、§4 lead 裁决、§5 task-32 签署）。  
**最终报告：** 待 lead 发“全部收尾”信号后，在本文件形成 `docs/review/p1-remediation-review.md` 终版；当前不要据此合并/发布。

---

## 1. 复评状态总表（先行）

| ID | 状态 | 证据/说明 |
|---|---|---|
| P0-01 Registry files 同源内容隔离 | **PASS** | `TestP0_01RegistryFileContentIsolation` 独立真实 PG+RustFS PASS：HTML/SVG/XML/JS/CSS/PDF/WASM 降级、attachment/nosniff/CSP sandbox/`frame-ancestors 'none'`、GET/HEAD/304 表示一致、关闭预览仍仅附件；代码 `handlers.go` 统一安全头。 |
| P0-02 分发授权/缓存/allowDownload | **PASS** | `TestDistributionPolicyP0`（owner/匿名/管理员 × allowDownload/私有/下架/隔离 × 预览独立 × 缓存头）PASS；`TestPackageDistDistributionPolicy` PASS；`TestP1DownloadTicketRevalidatesState` 的 Registry dist/files `download_disabled` 及 `Cache-Control: private,no-store` PASS；代码统一 `workstate.CanDistribute`（票据/包/Registry）。 |
| P0-03 存量归档转私 | **PASS** | task-32 复评：0007 夹具升级→private、票据撤销、清单、幂等、匿名 404/owner 200；OBS-1 已由 lead §4 #10 接受（runbook 人工通知，产品提示 P2）。 |
| P0-04 精确版 build metadata | **PASS** | 独立真实 PG+RustFS：`TestExactSemverBuildMetadataP0`、`TestPackageBuildMetadataExactResolutionHTTP`、`TestP1_10MCPBuildMetadataExactVersion` PASS；`TestSelectVersionExactBuildMetadataStrict`/`TestSelectVersionBuildMetadataStrict` PASS；无 build 多义 404、撤回 first 后 first 404/second 保留、不存在 build 404。works/包 HTTP/Registry/MCP 共用严格匹配。 |
| P1-01 法务公开门禁 | **PASS** | `TestLegalAndSecretPublishGates` 独立 PASS：首版冲突不能公开、确认后公开、公开作品追加冲突版本发布 409 且访客 404、未声明协议正例；新增 `TestManualApprovalLegalStaleP1_01` 独立 PASS（manual pending 审批执行路径遇协议冲突 409 license_conflict，approval 未 approved、作品仍 private）；`approvals.go:349-354` 同一 `legalPublishStatus`。 |
| P1-02 manifest 重建 | **PASS** | task-32：0010 触发器 + `TestPublishManifestRegeneratedP1_02`（tarball 不变、manifest 变化、API 快照一致）+ 发布后改 manifest/dist 拒绝。 |
| P1-03 治理读/break-glass | **PENDING** | 取决于 lead §4 #2 的 P1-03 降级裁决与实现/测试；未在本轮复评。 |
| P1-04 同步凭据扫描 | **PASS** | task-32：`TestLegalAndSecretPublishGates` 命中 AWS token→409 `secret_detected`、响应不含秘密；`internal/secretscan` 全量 PASS；`version_pipeline`/Git 导入同事务 `persistVersionScan`。 |
| P1-05 e2e 门禁 | **PENDING** | agent-6 收尾中。 |
| P1-06 隔离默认 | **PENDING** | agent-6 收尾中。 |
| P1-07 回填完成判定 | **PASS** | task-32：remaining/verified/deleted/failed、`-limit` 剩余 exit=1、`-cleanup-only`、删除失败保留旧对象、不可达；真实 drill 证据。 |
| P1-08 引用/GC | **PASS** | task-32：按出现次数 Release、GC advisory lock/失败保留行、Reconcile、命令；集成测试 PASS。 |
| P1-09 @next/墓碑/Fork 锁 | **PASS** | `TestDeleteTombstoneAndForkSlugLockP1_09` PASS；`TestSelectVersionNextExplicitPrerelease`/`TestNextUsesExplicitPrereleaseField` PASS（显式 prerelease，不靠后缀）；`TestAvailabilityTombstone`、别名 90 天 TTL 测试 PASS。 |
| P1-10 MCP 覆盖 | **PASS** | `TestP1_10MCPGovernanceClosedLoop` 独立 PASS：下架（wma_ actionId + aud_ auditId 与 operation 审计一致）→申诉（apl_+aud_）→作者治理摘要→管理员列表/decide→复核可读；后台作品/Registry 健康/精选/成员停用启用；scope 403/失败 nextSteps。 |
| P1-11 MCP 原子与审计 | **PASS** | `TestP1_11MCPSettingsAtomicAudit`（混合提交 invalid_params 无部分写入、真实 `aud_` auditId、同键异体 409、audit_missing+nextSteps）、`TestGovernanceAuditIDsP1_11` PASS。 |
| P1-12 事件 | **PENDING** | agent-6 收尾中。 |
| P1-13 侧通道 | **PASS** | `TestBookmarkPlaceholderP1_13`（不可读收藏占位/快照、不泄露 summary/指针）、`TestPackageAliasRedirectRequiresTargetReadable`（私有目标 308 前 404）、`TestP1_13IdempotentReplayStateGuards`（重放过角色/状态守卫）PASS。 |
| P1-14 manual 首次 | **PASS** | `TestManualOnlyFirstPublicP1_14`（首次 202+审批、复公开直接 200 无 approvalId）、`TestQualityQueueReadOnlyP1_14`（旧 quality 队列只读、管理员不能处置）、`TestP1_10MCPManualVisibilityFlow`（MCP 首次 public 返回 approvalId/pending_approval/nextSteps；管理员批准后公开；转私再公开 MCP 直接 200 无 approvalId）PASS。 |
| P1-15 运维命令 | **PASS** | task-32：镜像 6 工具、`-skip-storage` 无 S3、`make backup` 默认路径、`make restore` 最新备份到新 project、离线链源/恢复指纹一致、7/7 dist+manifest 一致、旧 `versions/`=0；runbook 旧列 SQL 已修。 |
| P1-16 合法包边界 | **PASS** | task-32：`TestBlobsPutEmptyFile`、`TestBuildEmptyFile`、`TestBuildLongSingleSegmentASCII`/`TestFormatForBoundaries`/`TestBuildBoundaryDeterministic` PASS。 |
| P1-17 缓存分层 | **PASS** | `TestP1_17RegistryCacheLayering` 独立 PASS：latest/next `30s must-revalidate`、精确 manifest/dist/files `immutable`、304 ETag/Cache-Control、下架 410/隔离 404/转私 404 条件请求不返回 304、拒绝响应 `private,no-store`。 |
| P1-18 上传清理 | **PASS** | `TestP1_18ConsumedUploadCleanupAfterCommit`、`TestP1_18ConsumedUploadSweeperPaginationConcurrency`、`TestAgentAtomicRecovery` 独立 PASS；清理延后到幂等事务提交后，回滚丢弃 hooks；分页 20+5/过期/4 路并发覆盖。注：agent-6 的 analytics nil-client panic 属其负责文件，另行收口。 |
| P2-02/03/04 Web | **PASS（视觉证据待最终走查）** | `pnpm --dir web test` **122 pass / 0 fail**；`pnpm --dir web typecheck` exit 0；`pnpm --dir web build` exit 0；agent-5 已有真实浏览器走查（README/证据）。P2-02 的 320px 英文裁切属视觉项，测试无法完全替代最终人工走查，建议最终批次保留一张 320 英文截图。 |

---

## 2. 本轮独立验证命令/证据

```bash
# API 先行用例（真实 PG+RustFS，独立 scratch 库 yaji_review_pre / bucket yaji-review-pre）
go test ./internal/api -run 'Test(LegalAndSecretPublishGates|ExactSemverBuildMetadataP0|DeleteTombstoneAndForkSlugLockP1_09|ManualOnlyFirstPublicP1_14|BookmarkPlaceholderP1_13|QualityQueueReadOnlyP1_14|GovernanceAuditIDsP1_11|P1_11MCPSettingsAtomicAudit|P1_13IdempotentReplayStateGuards|PackageBuildMetadataExactResolutionHTTP|PackageAliasRedirectRequiresTargetReadable)$' -count=1 -v
# 11/11 PASS (ok yaji/internal/api 31.535s) → /tmp/p1review/pre-review-api.log
# P1-01 补测：go test ./internal/api -run TestManualApprovalLegalStaleP1_01 → PASS (/tmp/p1review/pre-p1_01-manual.log)

# task-34 P0-01/P1-10/P1-17/P1-18 + P0-02 cache 补测（独立库 yaji_review_r34 / bucket yaji-review-r34）
go test ./internal/api -run 'Test(P0_01RegistryFileContentIsolation|P1_10MCPGovernanceClosedLoop|P1_17RegistryCacheLayering|P1_18ConsumedUploadCleanupAfterCommit|P1_18ConsumedUploadSweeperPaginationConcurrency|AgentAtomicRecovery|P1DownloadTicketRevalidatesState)$' -count=1 -v
# 7/7 PASS (ok yaji/internal/api 4.081s) → /tmp/p1review/r34-focused.log
# agent-7 补测：MCP 精确版/manual + Registry 缓存（独立 PASS）
go test ./internal/api -run 'Test(P1_10MCPBuildMetadataExactVersion|P1_10MCPManualVisibilityFlow|P1DownloadTicketRevalidatesState|P1_17RegistryCacheLayering)$' -count=1 -v
# 4/4 PASS → /tmp/p1review/r34-gap-tests.log
# 全量 API 独立复跑：go test ./internal/api -count=1 → exit 0（ok 46.415s）→ /tmp/p1review/pre-full-api.log

# P0-02 三入口（票据/包/Registry）独立
go test ./internal/api -run 'Test(DistributionPolicyP0|PackageDistDistributionPolicy)$' -count=1 -v
# PASS → /tmp/p1review/pre-distribution.log

go test ./internal/packages ./internal/registry -run 'Test(SelectVersionNextExplicitPrerelease|SelectVersionExactBuildMetadataStrict|PackageName)' -count=1 -v
# PASS → /tmp/p1review/pre-packages-registry.log

go test ./internal/packages -count=1 -v
# 全 PASS（含 TestAvailabilityTombstone / TestPackageNameTTLConstants / TestNextUsesExplicitPrereleaseField）→ /tmp/p1review/pre-packages-full.log

pnpm --dir web test        # 122 pass / 0 fail
pnpm --dir web typecheck   # exit 0
pnpm --dir web build       # exit 0（仅既有 chunk 警告）

# 最终 Docker 栈（HEAD 7c7fd17，标准端口/新卷）官方 docker-smoke 独立复跑
YAJI_DOCKER_SMOKE_PROJECT=yaji-p1 YAJI_SMOKE_BASE_URL=http://localhost:18080 \
YAJI_PREVIEW_BASE_URL=http://127.0.0.1:18081 YAJI_SMOKE_ALLOWED_ORIGINS=http://localhost:18080 \
YAJI_SMOKE_EXPECT_INSTANCE_ID=yaji-docker bash scripts/docker-smoke.sh
# exit 0：容器栈 PASS 36 / FAIL 0；内层 yaji-smoke PASS 52 / FAIL 0
# /tmp/p1review/final-docker-smoke-reviewer.log
```

task-32 的 7 项复评证据见 [p1-independent-review-remediation.md](p1-independent-review-remediation.md) §5。

---

## 3. 先行发现（非 P0 阻断，供最终报告收敛）

1. **P1-01（已关闭）**：manual 审批路径调用同一法务守卫（`approvals.go:349-354`）；`TestManualApprovalLegalStaleP1_01` 独立 PASS（409 license_conflict，approval 未 approved、作品仍 private）。
2. **P0-04（已关闭）**：MCP 精确版用例 `TestP1_10MCPBuildMetadataExactVersion` 独立 PASS（first/second 正确 versionId+dist.sha256、无 build 多义 404、不存在 build 404）。
3. **P1-14（已关闭）**：MCP manual 用例 `TestP1_10MCPManualVisibilityFlow` 独立 PASS（首次 pending_approval/管理员批准/复公开直接 200 无 approvalId）。
4. **P2-02**：320px 英文裁切是视觉问题，单测不能完全证明；保留最终人工走查截图（agent-5 已有历史证据，最终批次复核）。
5. **P0-02**：三入口状态矩阵/allowDownload/预览独立测试通过；Registry dist/files 的拒绝响应 `private, no-store` 已补断言（`TestP1DownloadTicketRevalidatesState`），P0-02 缓存头缺口关闭；条件请求矩阵可继续由最终 e2e 补强。
6. **P1-18（已关闭）**：task-34 定向清理/并发/幂等恢复测试 PASS；全量 `go test ./internal/api -count=1` 独立复跑 **exit 0（ok 46.415s）**，此前 analytics nil-client panic 已随 agent-6 修复消失。
7. **P1-03**：等待 lead 对 §4 #2 的降级口径落地/复评；本轮未签。

---

## 4. 当前结论

**P1 整体：REJECT 未变。** 已先行确认 **P0-01/P0-02/P0-03/P0-04/P1-01/P1-02/P1-04/P1-07/P1-08/P1-09/P1-10/P1-11/P1-13/P1-14/P1-15/P1-16/P1-17/P1-18** 的实现/测试通过（个别低风险测试缺口已标注）；**P1-03/P1-05/P1-06/P1-12** 待对应 owner/lead 收尾后整体复评。最终 `docs/review/p1-remediation-review.md` 的 PASS 只能在全部 P0/P1 清零、且旧 PASS 证据不复用的前提下签发。
