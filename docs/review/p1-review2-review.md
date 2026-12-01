# P1 二轮整改独立复评与最终签署（task-44）

**评审人：** agent-1（reviewer，只读评审）
**日期：** 2026-12-01（Asia/Shanghai）
**代码冻结：** 生产内容 `80d03ac`；复评分支 `p1-review2` HEAD `b2436ec`（仅测试/证据提交）
**最终镜像栈：** `yaji-app:local 55b8fbae74ba`、`yaji-frontend:local 5f5a2751320d`；project `yaji-p1`、标准端口、新卷、迁移 1..11、seed 16 作品/19 版本、实例 `yaji-docker`
**依据：** `docs/review/p1-review2-remediation.md`（二轮 REJECT 整改计划 + lead 裁决）、最终门禁证据 `docs/verification/p1-remediation/final-gates/20261201093208-55641/`
**边界：** 未改生产代码，只写 `docs/review/`；旧 `6093923d/45af72d/8c55235` 的 PASS 不复用。

---

## 0. 最终结论：**P1 PASS（二轮整改后，仅对 `p1-review2` 分支）**

- **P0 R-01～R-05 全部清零 PASS**。
- **P1 A-01～A-08、S-01～S-04、Q-01/Q-02、W-01～W-03 全部 PASS**；P2 N-01/N-03 PASS，N-02 为 P2 验收项、不阻塞 P1。
- **W-02 已补真后端 409 链路**（不再用 mock）：真实 final 栈上点击 3.0.0 冲突版发布，后端 409 后 LegalCard 绑定回 3.0.0/ver_w02conflicta，显示协议冲突，初始指向的 4.0.0/B 未被误选；证据 `docs/review/evidence/p1-review2-w02-real409.txt`。
- 最终门禁全部通过：make verify 0、e2e strict 65/0/0/2、e2e 负控 5/5、二轮负控 6/6、隔离负控 6/6、smoke 52/0、Q-01 注入非零、隔离集成 935 PASS/0 FAIL（必跑 31/31）、docker-smoke 36/0（inner 52/0）。
- **合并边界：** 本 PASS 只覆盖 `p1-review2` 分支；`main` 仍停在对 `6093923d` 的 REJECT 候选，**不得直接推送/打标签/升级 main**，由 lead 决定合并或替换 main。不得用旧 6093923d/45af72d/8c55235 证据替代本复评。

---

## 1. P0 逐项签署（R-01～R-05，全部 PASS）

| ID | 结论 | 关键证据 |
|---|---|---|
| **R-01** 未确认旧版 Registry 分发 | **PASS** | 唯一规则源 `versionpipe.DecidePublicExposure` + `workstate.Exposable`；`TestR01LegacyUnconfirmedVersionHidden`、`TestR01CrossEntryExposureMatrix`、`TestR01RegistryPublicExposurePolicy` 独立真实 PG/RustFS PASS；旧未确认/扫描阻断版在 works 详情/固定版/列表/包 API/Registry manifest/dist/files/票据/预览/MCP @latest 全隐藏，确认版 200 对照；公开切换遍历所有 published。 |
| **R-02** owner 特权响应缓存 | **PASS** | `workstate.CacheControlForViewer`；`TestR02CacheByViewer` PASS：匿名公开 30s，owner/admin/凭证/legalDetection/私有/拒绝 `private,no-store` + Vary；匿名→owner→匿名顺序无污染。 |
| **R-03** 回填/cleanup 假完成 | **PASS** | `0011_p1_legacy_migration_state.sql` 状态机+游标；`TestCleanupOnlyResidualRequiresNonZero`/`IdempotentAfterDone`/`ReadbackFailureNonZero` PASS；真实 CLI 残留旧 key → **exit 1**（失败=1/残留=2），修复后 exit 0（删除=2/旧对象=0/游标持久化）；0007→CLI apply→backup→restore 链 schema=11/state done/旧 versions=0/dist 字节一致。 |
| **R-04** GC/写交错丢对象 | **PASS** | 按摘要 advisory lock（Put/Release/GCRun/Reconcile）覆盖；`TestR04PutVsGCReuseExpired`、`TestR04ReleaseVsPut`、`TestR04ReconcileVsPut` 独立真实 PG/RustFS PASS；最终对象完整、ref 一致、失败保留行。 |
| **R-05** 错实例/错目标写前拒绝 | **PASS** | 二轮负控 `scripts/p1-review2-negative-controls.sh` **6/6**（错实例/错解析目标/错 project/遗留 DSN/产品错误 SKIP/执行位，零认证零写）；最终镜像栈错实例 `wrong-instance` → **exit 2 ISOLATION_INSTANCE_MISMATCH**（零 login/写）；正确 `YAJI_SMOKE_FULL=1` → **exit 0，36/0 + inner 52/0**（reviewer 独立复跑 `/tmp/r39-review-n2.log`、`/tmp/r39-review-full.log`）。 |

---

## 2. P1 逐项签署

### A（权限/治理/幂等）

| ID | 结论 | 关键证据 |
|---|---|---|
| **A-01** 同值可见性先鉴权 | **PASS** | `TestA01SameValueVisibilityGuard`：非作者同值请求不再返回卡片；权限/状态先于幂等短路。 |
| **A-02** 治理摘要 scope/目标 | **PASS** | `TestA02ModerationSummarySplit`：作者摘要无 `reasonInternal`，管理员保留；管理员需角色+admin scope，私有/从未公开目标受控；break-glass 显式 P2。 |
| **A-03** 私有撤回后预览/票据 | **PASS** | `TestA03WithdrawnVersionTicketsInvalidated`/`TestA03WithdrawRevokesPreview`：撤回前旧票先验可用，撤回后同 URL 404、新签 404，两类票据撤销。 |
| **A-04** 驳回申诉审计 | **PASS** | `TestA04AppealRejectAudit`/`TestA04MCPAppealRejectAudit`：reject/accepted 真实 `aud_` 与 DB audit 行匹配、作品保持下架；同键重放不新增审计，不再假的 `audit_missing`。 |
| **A-05** 墓碑占名 | **PASS** | `TestNameClaimTx` + `TestA05SlugTombstoneClaim`：创建/改名/Fork 事务 lock+check，墓碑期不复用旧 packageName、旧固定包 404、改名 409+suggestions；`takenSlugs` 已含 tombstones。 |
| **A-06** manual→auto/quality | **PASS** | `TestA06AutoPendingApprovalDisabled`/`TestA06MCPApprovalToolsDisabledInAutoMode`：auto 下 list/approve/deny 统一 409 `manual_mode_disabled`；`/api/admin/quality` 删除、overview 无 quality，report 队列保留。 |
| **A-07** 幂等重放 | **PASS** | `TestA07HTTPAndMCPOwnTerminalReplay`/`TestP1_13IdempotentReplayStateGuards`：同 actor/key/body 自身终态重放返回首次成功（operationId/auditId 不新增）；独立失权/删除/scope/票据变化 403/404/410，不回放敏感载荷；异体 409。 |
| **A-08** MCP 解析/动作 | **PASS** | `TestA08MCPGetWorkPackageTagsAndAlias` / `DeleteAndSlugTools` / `ProtocolErrorLayering`：@latest/@next/精确 build/别名/墓碑 404/空 default reason；delete/slug 工具；真实 `/mcp` 协议错误 vs tool isError vs 401；tools/list 65。 |

### S（存储/迁移/运维）

| ID | 结论 | 关键证据 |
|---|---|---|
| **S-01** 大包上限 | **PASS** | `TestS01MergedPackageUpTo100MiB`、`TestS01LargeMultipartBuildAndRead`（37.7MiB 上传→建版→发布→下载/Registry 完整 37,755,520B、SHA 一致）、`TestS01SingleUploadLimitAtSession` PASS；单文件>10MiB 建会话 413，multipart>100MiB 拒绝，>32MiB 读取完整。 |
| **S-02** 分片回滚/过期清理 | **PASS** | `TestS02CompletePartsSurviveIdempotencyRollback`（旧 409→同键重试 200、分片保留）、`TestS02ExpiredCleanupAdvancesCursor`（45 条三批 20/20/5 推进游标）PASS；清理在提交后执行，失败可重试。 |
| **S-03** 缓存停发 | **PASS** | `TestP1_17RegistryCacheLayering`：公开 manifest/dist/files `30s must-revalidate`（无 immutable），下架 410/转私 404/隔离 404 条件请求不 304，拒绝 `private,no-store`；`TestP0_01RegistryFileContentIsolation` PASS。 |
| **S-04** 运维/恢复参数安全 | **PASS** | Makefile `APPLY/EXECUTE/ALLOW_PARTIAL/SKIP_STORAGE` 仅 0/1、LIMIT 正整数、OUT 生效；restore preflight 拒绝 external/旧卷/已有卷/已有容器，唯一端口 overlay 复核 `restore-sentinel-good` 通过（fake dump 按预期失败）；backup project/env 不一致停写前拒绝；`chain-restore-verify` 恢复链 PASS。 |

### Q（QA 门禁）

| ID | 结论 | 关键证据 |
|---|---|---|
| **Q-01** 集成门禁真实性 | **PASS** | `scripts/p1-test-log-check.py` + 必跑/白名单；产品错误 SKIP/必跑缺失非零，环境型白名单 SKIP 才允许；Q-01 注入产品错误最终 **exit 1**（`q01-injection.log`）；隔离集成必跑 31/31 PASS、935 PASS/0 FAIL/3 LDAP 环境 SKIP。 |
| **Q-02** STRICT 清理/票据 | **PASS** | e2e `finalize_cleanup` 前移；N11.5 先以同 URL/授权证明票据可兑再撤回，撤回后拒绝；N11.6 伪造票据始终 404/403。**strict e2e 65/0/0/2，exit 0**（仅白名单 N09.5/N10.5）。 |

### W（Web）与 P2

| ID | 结论 | 关键证据 |
|---|---|---|
| **W-01** 移动端整包下载 | **PASS** | 390/320 zh/en/light/dark 入口；Cancel 后 0 次 `/dist` 请求；确认下载 776B、SHA-256 与 `dist_sha256` 一致；截图/`final-summary.json`。 |
| **W-02** 法务目标绑定 | **PASS（真后端 409）** | 真实 final 栈：点击 3.0.0/ver_w02conflicta 发布，后端 POST 409（app 日志 request `req_42upo…`, status=409），LegalCard 绑定回 3.0.0/ver_w02conflicta 并显示冲突，初始 4.0.0/B 未被误选；无 mock。临时夹具已删除，证据 `docs/review/evidence/p1-review2-w02-real409.txt`。 |
| **W-03** 映射/只读回退 | **PASS** | 显式 prerelease 优先、缺失才后缀推断；v/build metadata 保留；allowDownload=false 下载入口 0，README 弹窗走详情内嵌正文只读回退、无 403；Web tests PASS。 |
| **N-01/N-03** | **PASS（P2）** | 320/390 无横溢、旧文案/法务 warning 本地化；执行位、`docker rm -fv` 匿名卷核验、证据裸票据扫描 PASS。 |
| **N-02** | P2 后续 | 预览埋点角色/预取过滤属 P2，不单独阻断 P1；未冒充已验证。 |

---

## 3. 最终门禁证据

| 门禁 | 结果 | 证据 |
|---|---|---|
| `make verify` | **exit 0**（Go vet/build/test；Web 131/131 + typecheck/build） | lead-final `verify.log`；reviewer 独立 `/tmp/t44-verify.log` |
| full `go test ./internal/api`（独立库） | **exit 0**（lead 161.1s；reviewer 独立 ok 47.611s） | `final-gates/.../integration.log`；`/tmp/t44-full-api.log` |
| Q-01 隔离集成 | **exit 0**；必跑 31/31、935 PASS、0 FAIL、3 LDAP 环境 SKIP | `integration.log` + `integration-runs/final-.../` |
| strict e2e | **65 PASS / 0 FAIL / 0 PEND / 2 SKIP（67 项），exit 0**；SKIP 仅 N09.5/N10.5 | `e2e.log`；reviewer 独立 `/tmp/t44-e2e.log` |
| e2e 负控 | **5/5 按预期非零** | `e2e-negative.log` |
| 二轮负控（R-05/Q-01） | **6/6 拒绝，零登录/写** | `review2-negative.log`；reviewer 独立 `/tmp/t44-negctl.log` |
| 隔离负控 | **6/6** | `isolation-negative.log` |
| smoke | **PASS 52 / FAIL 0** | `smoke.log` |
| Q-01 注入产品错误 | **exit 1（符合预期）** | `q01-injection.log` |
| docker-smoke（最终镜像） | **PASS 36 / FAIL 0（inner 52/0），exit 0** | `docker-smoke.log`；reviewer 独立 `/tmp/r39-review-full.log` |
| R-05 N2 错实例 | **exit 2 / ISOLATION_INSTANCE_MISMATCH，零 login/写** | `/tmp/r39-review-n2.log`、`07-n2-wrong-instance.log` |

---

## 4. 已知限制/显式裁决（不阻塞二轮 P1 PASS）

1. **P2 N-02**：独立预览埋点的角色/预取过滤仍属 P2，不阻塞 P1。
2. **P2/P3 设计范围**：Issues/举报/通知、break-glass、镜像 proxy/sync、异步恶意扫描、双人下架、日聚合等 P2/P3；契约/验收显式记录，未冒充完成。
3. **W-02** 的真后端 409 已用真实 final 栈复验；旧 mock 仅作为历史证据，不再作为签署依据。
4. **R-05** 最终镜像为冻结内容 `80d03ac` + 证据提交 `b2436ec`；`main` 仍停在 6093923d，合并/替换由 lead 决定。
5. 旧 `p1-final-review.md`、`p1-remediation-review.md`、6093923d 的 PASS 均不得复用；本签署仅对 `p1-review2` 分支。

---

## 5. 合并/发布结论

**P1 PASS（二轮整改后）— 仅 `p1-review2` 分支。** 全部 P0 清零，P1 必改项完成/显式裁决，Q-01/Q-02 门禁通过；最终镜像栈和门禁证据可重放。**不建议直接推送/替换 `main`**，由 lead 决定合并策略；旧 main 6093923d 保持 REJECT。

**签署：** agent-1，2026-12-01，task-44。
