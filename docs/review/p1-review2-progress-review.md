# P1 二轮整改阶段性复评（task-41 / task-43）

**评审人：** agent-1（reviewer，只读评审）
**状态：** 二轮整改**最终复评已签 P1 PASS（仅 p1-review2 分支，见 `docs/review/p1-review2-review.md`）**；本文件保留为阶段性复评过程记录，最终以终版报告为准。
**基线：** `p1-review2`（基于 `6093923d` 二轮 REJECT）；本文件只记录独立复跑结果，不恢复旧 `p1-remediation-review.md` 的 P1 PASS。
**边界：** 未改生产代码，只写 `docs/review/`。

---

## 1. task-41（内容/包，agent-3）

| ID | 结论 | 独立证据/说明 |
|---|---|---|
| **R-01** 暴露资格纯策略 | **PASS** | `internal/versionpipe/exposure.go` + `ExposureFactsFromVersion`；`go test ./internal/versionpipe ./internal/packages` PASS；`TestR01LegacyUnconfirmedVersionHidden`、`TestR01CrossEntryExposureMatrix`、`TestR01RegistryPublicExposurePolicy`、`TestR02CacheByViewer` 独立真实 PG+RustFS PASS。works/Registry/包 API 共用策略，未确认旧固定版在详情/固定版/包/Registry/票据一致隐藏；确认/未声明/冲突/scan block 覆盖。 |
| **A-08** 统一包解析 | **PASS** | `ParsePackageRef`/`SelectVersion` 纯函数测试 PASS；`TestA08MCPGetWorkPackageTagsAndAlias`、`TestA08MCPDeleteAndSlugTools`、`TestA08MCPProtocolErrorLayering` 独立 PASS（@latest/@next/精确 build/别名/错误分层）。 |
| **A-05** 墓碑占名 | **PASS** | `TestNameClaimTx`（独立 DB）PASS；`TestA05SlugTombstoneClaim` PASS：删除后同 title 重建不复用旧 packageName、旧固定引用 404、改名到墓碑 409+suggestions。`takenSlugs` 已补未过期 tombstones（`works_handlers.go:1039-1070`），handler 创建/改名/Fork 已接。 |
| **S-01** 大包上限 | **PASS（联调终态）** | `TestDefaultLimitsS01`、`TestBlobsPutEmptyFile`/storage 128MiB 读取、`versionpipe` 12.5MiB Prepare PASS；`TestS01MergedPackageUpTo100MiB`、`TestS01LargeMultipartBuildAndRead`（分片→complete→建版→发布→票据/Registry 完整字节）、`TestS01SingleUploadLimitAtSession` 独立 PASS。注意：首次复跑时测试源码正被并发修改，出现 12MiB/8MiB 假失败；源码稳定后最终 **11/11 PASS**，不是产品缺陷。 |

**task-41 复跑：**
```bash
cd backend
go test ./internal/api -run 'Test(R01LegacyUnconfirmedVersionHidden|R02CacheByViewer|R01RegistryPublicExposurePolicy|R01CrossEntryExposureMatrix|A08MCPGetWorkPackageTagsAndAlias|A08MCPDeleteAndSlugTools|A08MCPProtocolErrorLayering|A05SlugTombstoneClaim|S01MergedPackageUpTo100MiB|S01LargeMultipartBuildAndRead|S01SingleUploadLimitAtSession)$' -count=1 -v
# 11/11 PASS（ok 40.156s）→ /tmp/t41-api-final.log
go test ./internal/packages ./internal/versionpipe ./internal/artifacts ./internal/storage ./internal/registry -count=1
# 全 PASS → /tmp/t41-pkg-final.log
go build ./... / go vet ./...  # 当前绿
go test ./internal/... -count=1 # exit 0，全部包 ok → /tmp/t41-internal-all.log
```
独立库：`yaji_review_t41` / bucket `yaji-review-t41`（未使用共享库）。

---

## 2. task-43（Web，agent-5）

| ID | 结论 | 独立证据/说明 |
|---|---|---|
| **W-01** 移动端固定版整包 | **PASS** | 390/320 zh/en/light/dark 有整包入口（aside + 底栏 iconOnly），复用 prerelease 确认 Dialog；浏览器实测 Cancel 后 0 次 /dist 请求、确认下载 776B 且 SHA-256 与 `dist_sha256` 完全一致；截图/报告 `/tmp/p1-review2-web-20261201-1705/`。 |
| **W-02** 法务确认绑定 versionId | **PASS（真后端 409）** | 版本行“确认法务”按明确 versionId 读写法务；新上传只绑定 own id；两 ready 回归 A=3.0.0 确认 user、B=4.0.0 default 不变、临时 C 未进入 A 卡；截图与报告 `final-summary.json`。**最终复评已在 final 栈补真后端 409**：点击 3.0.0 发布，后端 409 后 LegalCard 绑定回 3.0.0/ver_w02conflicta，显示协议冲突，初始 4.0.0/B 未误选；证据 `docs/review/evidence/p1-review2-w02-real409.txt`；mock 不再作为签署依据。 |
| **W-03** SemVer/预发布/关闭下载 | **PASS** | 显式 prerelease false 优先、缺失才后缀推断；v 前缀/build metadata 保留；latest/default 归一化；allowDownload=false 时下载入口 0，README 弹窗走详情内嵌正文只读回退、无 403；`web/tests/api-mapping.test.ts`、`version-file.test.ts` PASS。 |
| **N-01** 窄屏/旧文案 | **PASS** | saved 320 单列卡宽 288、scrollWidth=320；预发页 320 无横溢；旧“推荐版/撤回不回退”文案清零；11 类法律 warning 本地化；390 en 法务卡无中文 warning/横溢；截图 `n01-*`。 |
| **A-06** 旧 quality/auto 审批 UI | **PASS** | admin quality 队列/请求/route search 已删，report 队列保留；auto 模式 `/admin/approvals` 不发 `/api/approvals`，显示 auto 提示；截图 `a06-*`、`a06-report.json`。 |

**task-43 复跑：**
```bash
pnpm --dir web test       # 131 pass / 0 fail
pnpm --dir web typecheck  # exit 0
pnpm --dir web build      # exit 0（仅既有 chunk 警告）
```
证据：`/tmp/t43-web-test.log`、`/tmp/t43-web-typecheck.log`、`/tmp/t43-web-build.log`；浏览器证据 `/tmp/p1-review2-web-20261201-1705/shots/` + `final-summary.json`。

---

## 3. task-38/task-39（发布治理 HTTP + 集成/Registry/MCP，agent-2/7）

| 范围 | 结论 | 独立证据/说明 |
|---|---|---|
| **task-38 R-01** 暴露资格 works 侧 | **PASS** | `TestR01LegacyUnconfirmedVersionHidden`、`TestR01CrossEntryExposureMatrix` 独立真实 PG/RustFS PASS：旧未确认版 ID/SemVer/列表/默认指针/票据/预览/Registry/MCP 一致隐藏，确认版 200 对照；公开切换遍历所有 published。 |
| **task-38 R-02** 缓存分层 | **PASS** | `TestR02CacheByViewer` PASS：匿名公开 30s，owner/admin/凭证/legalDetection/private 拒绝 `private,no-store` + Vary；匿名→owner→匿名顺序无污染。 |
| **task-38 A-01/A-02** | **PASS** | `TestA01SameValueVisibilityGuard`（同值先鉴权/状态）、`TestA02ModerationSummarySplit`（管理员 scope/目标分流）PASS。 |
| **task-38 A-05/A-06** | **PASS** | `TestA05SlugTombstoneClaim`（创建/改名/Fork 墓碑、旧固定包 404）、`TestA06AutoPendingApprovalDisabled`/`TestA06MCPApprovalToolsDisabledInAutoMode`（auto 409 manual_mode_disabled）、quality 路由/计数移除 PASS。 |
| **task-38 S-01 works 侧** | **PASS** | `TestS01MergedPackageUpTo100MiB`、`TestS01SingleUploadLimitAtSession` PASS；12.5MiB 建版/读取；单文件>10MiB 会话 413；不再上传成功后建版 400。 |
| **task-39 R-01/A-08** | **PASS** | `R01RegistryPublicExposurePolicy`、`R01CrossEntryExposureMatrix`、A08 3 个 MCP 用例独立 PASS（Registry 固定版/包/MCP/@latest/@next/build/别名一致）。 |
| **task-39 A-03/A-04/A-07** | **PASS** | `TestA03WithdrawnVersionTicketsInvalidated`（旧票先可用→撤回后 404、新签 404）、`TestA04MCPAppealRejectAudit`（reject 真实 aud_、DB 行匹配、同键重放不新增）、`TestA07HTTPAndMCPOwnTerminalReplay`（自身终态重放首次成功；独立失权/删除/scope 变化 403/404/410；异体 409）PASS。 |
| **task-39 A-06** | **PASS** | `TestA06MCPApprovalToolsDisabledInAutoMode` PASS；`/api/admin/quality` 删除、overview 无 quality，report 队列保留。 |
| **task-39 S-02** | **PASS** | `TestS02CompletePartsSurviveIdempotencyRollback`（旧 409→同键重试 200，分片保留）、`TestS02ExpiredCleanupAdvancesCursor`（45 条三批 20/20/5 推进游标）PASS。 |
| **task-39 S-03** | **PASS** | `TestP1_17RegistryCacheLayering`/`TestP0_01RegistryFileContentIsolation` PASS：公开 manifest/dist/files `30s must-revalidate`、拒绝 `private,no-store`、下架/转私/隔离条件请求不 304。 |
| **task-39 R-05** | **PASS（最终镜像已补证）** | 脚本负控 `scripts/p1-review2-negative-controls.sh` 独立 **6/6**（错实例/目标/project/遗留 DSN/产品错误 SKIP/执行位，哨兵零登录零写）。**最终镜像栈已从冻结内容重建**（`yaji-app:local 55b8fbae74ba`、`yaji-frontend:local 5f5a2751320d`，标准端口/新卷/迁移1..11/seed16/19）：我独立跑 `YAJI_DOCKER_SMOKE_EXPECT_INSTANCE_ID=wrong-instance` → **exit 2 / ISOLATION_INSTANCE_MISMATCH**（未登录未写）；正确 `YAJI_SMOKE_FULL=1` → **exit 0，外层 36/0，内层 yaji-smoke 52/0**（`/tmp/r39-review-n2.log`、`/tmp/r39-review-full.log`）。 |

**task-38/task-39 复跑：**
```bash
# task-38 定向 10/10 + task-39 定向 20/20（真实 PG/RustFS）
go test ./internal/api -run 'Test(R01LegacyUnconfirmedVersionHidden|R02CacheByViewer|A01SameValueVisibilityGuard|A02ModerationSummarySplit|A05SlugTombstoneClaim|A06AutoPendingApprovalDisabled|A06MCPApprovalToolsDisabledInAutoMode|S01MergedPackageUpTo100MiB|S01LargeMultipartBuildAndRead|S01SingleUploadLimitAtSession)$' -count=1 -v
go test ./internal/api -run 'Test(R01LegacyUnconfirmedVersionHidden|R01CrossEntryExposureMatrix|R01RegistryPublicExposurePolicy|A03WithdrawRevokesPreview|A03WithdrawnVersionTicketsInvalidated|A04AppealRejectAudit|A04MCPAppealRejectAudit|A06AutoPendingApprovalDisabled|A06MCPApprovalToolsDisabledInAutoMode|A07HTTPAndMCPOwnTerminalReplay|A08MCPGetWorkPackageTagsAndAlias|A08MCPDeleteAndSlugTools|A08MCPProtocolErrorLayering|S01...|S02...|P1_17...|P0_01...)$' -count=1 -v
# 均 PASS（日志 /tmp/t38-targeted.log、/tmp/t39-targeted.log）
go test ./internal/api -count=1   # exit 0（ok 84.532s）→ /tmp/t39-full.log
go build ./... && go vet ./...   # 绿
bash scripts/p1-review2-negative-controls.sh  # 6/6 PASS → /tmp/t39-negctl.log
```

---

## 3.1 task-40（R-03/R-04/S-04，agent-4）

| ID | 结论 | 独立证据/说明 |
|---|---|---|
| **R-03** 回填完成/清理状态 | **PASS** | `0011_p1_legacy_migration_state.sql` 状态机+游标；`TestCleanupOnlyResidualRequiresNonZero`、`TestCleanupOnlyIdempotentAfterDone`、`TestCleanupOnlyReadbackFailureNonZero` 独立 PASS；green CLI：dist 已写+2 旧 key 残留 `-cleanup-only` **exit 1**、残留=2/失败=1；修复后 exit 0、删除=2、旧对象=0、游标持久化；0007→CLI apply→backup→restore 链 schema=11/state done/0/旧 versions/=0/dist 字节一致（`chain-*.txt`）。 |
| **R-04** 引用并发锁 | **PASS** | `TestR04PutVsGCReuseExpired`、`TestR04ReleaseVsPut`、`TestR04ReconcileVsPut` 独立真实 PG/RustFS PASS（GC/Release/Reconcile 在 Put 持锁期间不完成，最终 ref=1/字节完整）；baseline 红证据 `red-baseline-r04.txt`。 |
| **S-04** 运维入口/恢复哨兵 | **PASS** | Makefile `APPLY/EXECUTE/ALLOW_PARTIAL/SKIP_STORAGE` 仅 0/1、LIMIT 正整数、OUT 生效；我独立验证 `APPLY=2`/`EXECUTE=2` exit 2；restore 在首次破坏性操作前拒绝 external/旧卷/已有卷/已有容器（`restore-sentinel-*.txt`）；备份 project/env 不一致停写前拒绝。`restore-sentinel-good.txt` 已用唯一端口 overlay（PG 55482/RustFS 59160）复核：卷校验通过、进入 `pg_restore` 并按 fake dump 预期失败，无端口冲突/旧卷；`chain-restore-verify.txt` 真实恢复链 PASS。 |

**task-40 复跑：**
```bash
go test ./internal/migrate ./internal/registry -count=1 -v
# 全 PASS（含 R03 3 例 + R04 3 例）→ /tmp/t40-tests.log
go build ./... / go vet ./...   # 绿
make p1-backfill APPLY=2        # exit 2
make p1-gc EXECUTE=2            # exit 2
```
独立库：`yaji_review_t40` / bucket `yaji-review-t40`；platform 证据目录 `docs/verification/p1-review2/platform/`。

---

## 4. 阶段性结论

- **task-38：PASS**（R-01/R-02/A-01/A-02/A-05/A-06/S-01 works 侧独立通过；全量 API 84.5s exit 0）。
- **task-39：PASS**：R-01/A-08/A-03/A-04/A-07/A-06/S-01/S-02/S-03 定向全 PASS，二轮负控 6/6，全量 API 84.5s exit 0；最终镜像重建后 N2 错实例 exit 2 零写、正确 FULL docker-smoke exit 0（36/0 + 52/0），R-05 caveat 关闭。
- **task-41：PASS**（R-01/A-08/A-05/S-01 全部独立通过；A-05/S-01 的联调缺口已由 agent-2/7 接线后复跑通过）。
- **task-43：PASS**（Web 131 tests/typecheck/build 绿；W-01/W-02/W-03/N-01/A-06 通过；W-02 已补真后端 409，证据 `evidence/p1-review2-w02-real409.txt`）。
- **task-40：PASS（R-03/R-04/S-04）**：R-03 3 例 + R-04 3 例独立真实 PG/RustFS PASS；green CLI 残留 exit 1/修复后 exit 0+游标；S-04 参数 0/1、restore 破坏性操作前卷校验、备份 project/env 校验；`restore-sentinel-good` 唯一端口 overlay 复核通过，`chain-restore-verify` 恢复链 PASS。
- **task-42：PASS**：final gates 9 项全绿（verify/e2e 65-0-0-2/负控 5/6、Q-01 injection 非零、隔离集成 935 PASS/必跑31、smoke 52/0、docker-smoke 36/0）；详见终版 `p1-review2-review.md`。
- **P1 二轮整体：PASS（仅 p1-review2 分支）**。P0 清零、P1/Q 门禁通过；`main` 仍为 6093923d REJECT，合并/替换由 lead 决定。最终签署见 [p1-review2-review.md](p1-review2-review.md)。
