# 雅集 GA Checklist（P4 收口门禁）

**状态：** 2026-12-02 **独立复评 REJECT，整改中**。此前 G01–G22 的 PASS/APPROVE 仅为阶段记录，不是 GA 签字；P0-01/P0-02 与 P1-01~P1-12 关闭并重新独立复评前不得标 GA ACCEPTED。所有门禁以修复后最终 SHA 的真实证据为准，未跑 = NOT RUN，SKIP 算失败。**证据根：** `docs/verification/p4/<UTC run>/`；汇总：`docs/ga-evidence.md`。
**编号映射：** `docs/ga-evidence.md` 使用 QA 批次编号（G01 静态、G02 契约分页、G03 架构、G04 集成、G05 fresh、G06 安全、G07 迁移、G08 容量、G09 浏览器、G10 恢复、G11 升级回滚、G12 docker-smoke、G13 单独入口、G14 依赖、G15 smoke/CSP）；本表 G01=verify（含架构/契约）、G02=架构 strict、G03=契约 golden、G04=集成、G05=smoke、G06=docker-smoke、G07=P3 e2e、G08=P2/mirror、G09=空库迁移、G10=存量升级、G11=失败回滚/dry-run、G12=备份恢复、G13=安全、G14=依赖扫描、G15=容量、G16=全新部署、G17=升级、G18=回滚、G19=浏览器、G20=文档清理、G21=评审、G22=签字。两份文档按各自编号引用同一批证据，不重复跑门禁。

## 0. GA 门禁总表

| # | 门禁 | 命令/方法 | 通过判据 | 证据 | 状态 |
|---|---|---|---|---|---|
| G01 | 基础质量 | `make verify` | exit 0；gofmt/vet/build/Go 短测/架构 strict/Web typecheck/test/build 全绿 | `<run>/verify/` | **PASS**（2026-12-02，da865c6，Go1.27.4；`docs/verification/p4/20261202T090800Z-final/`） |
| G02 | 架构守卫 + strict routes | `cd backend && YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1` | exit 0；路由/契约双向、旧路由/字段零出现 | `<run>/architecture/` | **PASS**（strict routes exit 0，da865c6） |
| G03 | 契约 golden | `cd backend && go test ./internal/contracttest ./internal/api -run 'Golden|Contract' -count=1` | 路由/错误码/MCP 工具/Registry/旧契约零回归；负控能失败 | `<run>/contract/` | **PASS**（contracttest + 负控 exit 0） |
| G04 | 隔离集成 | `YAJI_TEST_ISOLATION=1 bash scripts/test-integration.sh` | 真实 PG/RustFS 隔离库/桶；P1/P2/P3/P4 全量；退出 0 | `<run>/integration/` | **PASS**（隔离 PG/RustFS，637 tests，`integration-runs/final-da865c6/`） |
| G05 | 开发栈 smoke | `make smoke` | 对运行实例 PASS/FAIL 计数，FAIL=0，含 P3 端点 | `<run>/smoke/` | **PASS**（smoke 53/0，升级后当前栈） |
| G06 | 容器 smoke | `bash scripts/docker-smoke.sh` | 容器内迁移/启动/healthz/HTTP/MCP/预览全绿，FAIL=0 | `<run>/docker-smoke/` | **PASS**（docker-smoke 40/0 + full smoke 53/0） |
| G07 | P3 严格 e2e | `BASE_URL=... YAJI_DATABASE_URL=... bash scripts/p3-e2e.sh` | PASS，FAIL=0，SKIP=0；隔离实例/库 | `<run>/p3-e2e/` | **PASS**（P3 e2e 179/0/0，fresh 子套件） |
| G08 | P2 e2e/镜像回归 | `bash scripts/p2-e2e.sh`（隔离实例）+ mirror 用例 | PASS，FAIL=0，SKIP=0 | `<run>/p2-e2e/` | **PASS**（P2 e2e + mirror 40/0，fresh 子套件） |
| G09 | 空库迁移 | 空库 0001→head（含 0016+） | 全迁移成功、head 正确、schema 校验；可重复执行 | `<run>/migration-empty/` | **PASS**（空库 0001→0016，migration-drill PASS=71） |
| G10 | 存量升级 | P2/P3 存量 fixture→P4；P1→P2→P3 路径 | 数据/对象/统计/Issue/通知完整；迁移记录正确 | `<run>/migration-existing/` | **PASS**（P2/P3 存量 0015→0016、失败回滚、dry-run 零写；migration-drill） |
| G11 | 迁移失败回滚/dry-run | 故障注入 + `-dry-run` | dry-run 零写；失败不推进 schema_migrations；可重试；备份可恢复 | `<run>/migration-failure/` | **PASS**（迁移失败回滚/重试由 migration-drill 覆盖） |
| G12 | 备份→恢复→新实例 | `backup.sh` → `restore.sh` 新 project → 核对 | PG+RustFS+metadata 摘要一致；P2/P3 表/对象/统计/权限核对；新实例 smoke | `<run>/backup-restore/` | **PASS**（备份 v2→全新 project 恢复；verify-restore 首次 PASS，恢复实例 smoke 53/0） |
| G13 | 安全基线 | 配置弱默认/头/Cookie/CSRF/scope/限流/SSRF/zip bomb/脱敏测试 | 回归测试全绿；弱默认值启动失败；无 P0/P1 | `<run>/security/` | **PASS**（security 99/99；配置/头/Cookie/CSRF/scope/限流/SSRF/上传/旧契约负控） |
| G14 | 依赖/secret 扫描 | `govulncheck`/依赖审计 + secret grep/扫描器 | 无未接受的高危；无 secret 入库/入包 | `<run>/scan/` | **PASS**（govulncheck Go1.27.4 exit 0，0 code-reachable；pnpm audit --prod 0） |
| G15 | 容量压测 | `scripts/ga-load.sh`（发布/上传、下载/tarball、Registry、Issue、MCP、统计） | p50/p95/错误率/吞吐达标；容量表有实测硬件与上限 | `<run>/load/` | **PASS**（ga-load 11 场景 17 断言，错误率 0，p95 11–70ms） |
| G16 | 全新 compose 部署 | 隔离 project/端口/卷 | 健康、smoke、docker-smoke 通过；无公网依赖 | `<run>/deploy-fresh/` | **PASS**（最终 SHA 隔离 compose 全新部署 + docker-smoke 6/6；release-ops 本机 verify-install 10/0 仅有 /tmp 日志、未入库，不作为独立证据） |
| G17 | 升级现有栈 | 备份→旧栈→新镜像/迁移→smoke | 备份先行；升级后 healthz/smoke/关键路径通过 | `<run>/deploy-upgrade/` | **PASS**（当前栈 0015→0016 升级，healthz deps ok，smoke 53/0） |
| G18 | 回滚 | 新版本→旧镜像+备份 | 回滚后健康/smoke 通过；数据不丢/可解释 | `<run>/deploy-rollback/` | **PASS**（旧镜像+旧 compose 回滚，healthz 200，smoke 53/0，DB 保持 0016） |
| G19 | 浏览器矩阵 | 1440/390/320、明/暗、中/英；发现/详情/Studio/统计/治理/Issue/预览 | 关键路径无假成功/无阻塞；截图+断言；覆盖缺口如实记录 | `<run>/browser/` | **PASS**（隔离 301 断言 36 图 + 当前 nginx 栈 294 断言 36 图；cspViolations=0） |
| G20 | 文档/清理 | README/readiness/api-contract/web-layout/registry/P4 plan/llms/Agent kit；死代码 grep | 文档与最终契约一致；旧字段/路由/脚本零残留（legacy/迁移除外） | `<run>/docs-cleanup/` | **PASS**（README/api-contract/web-layout/registry/llms/Agent kit/cleanup audit 完成；旧二进制已删） |
| G21 | 独立评审 | reviewer 在最终 SHA 复跑/抽样 | APPROVE，无 P0/P1；旧 PASS 不可替代 | `docs/review/p4-independent-review-2026-12-02.md` | **REJECT / BLOCKED**（P0-01/P0-02、P1-01~P1-12；旧 APPROVE 仅历史记录） |
| G22 | 发布签字 | lead 汇总 | GA 完成项/门禁/迁移/恢复/容量/安全/部署/残余风险/接受人齐全 | `docs/ga-evidence.md` | **BLOCKED**（复评 REJECT；整改后新 SHA 重新签字，用户/运维具名接受残余风险） |

## 1. 安全负控（必须能失败）

| 负控 | 期望 |
|---|---|
| 弱 `YAJI_SESSION_SECRET`/dev 占位 + public 模式 | 启动失败/明确报错，不静默降级 |
| 匿名/非 owner 访问 private、archived 写、takedown 分发、quarantined 预览 | 404/410/409/403 按契约，不泄漏存在性 |
| 缺 CSRF 的写请求 | 拒绝；Cookie 会话不能绕过 |
| MCP 缺 scope / 旧工具名 / 越权 admin | `insufficient_scope`/unknown tool/403；不执行写 |
| 上传路径穿越/zip bomb/超大包/SSRF 重定向 | 400/413/拒绝，不执行/不读内网 |
| 镜像 admin token 未配置/错误 | 404/401；不泄露缓存/源站内容 |
| 日志/响应含 secret/Cookie/Bearer/IP/UA | 测试失败（脱敏断言） |
| 限流阈值 | 超限 429 `rate_limited` + Retry-After；正常 e2e 不被误伤 |
| 清理 dry-run | 零删除/零写；执行需显式 `-execute` |
| 迁移失败注入 | schema_migrations 不前进；库可重试/可恢复 |

## 2. 浏览器矩阵

| 视口 | 主题 | 语言 | 必查页面 |
|---|---|---|---|
| 1440×900 | 明/暗 | 中/英 | 发现、作品详情、Studio/统计、管理、Issue 列表/详情、预览 |
| 390×844 | 明/暗 | 中/英 | 发现、详情、Studio、统计、Issue、导航/抽屉 |
| 320×640 | 明/暗 | 中/英 | 最窄档；关键操作不溢出/不遮挡；空状态/错误态 |

**判定：** 每页有可核对截图/断言；无「假成功」按钮；错误态给下一步；窄屏主操作可达；语言/主题无未翻译硬编码。覆盖组合不必全交叉，但缺口必须文档化，不能拿部分截图冒充全矩阵。

## 3. P0/P1 判定

- **P0（阻断 GA）：** 数据丢失/不可恢复、越权读写/私有泄漏、迁移不可回滚、备份不可恢复、部署后不可用、secret 泄漏、审计/合规数据被误删。
- **P1（GA 前修复）：** 契约破坏、无鉴权写、限流缺失导致可滥用、健康检查假绿、清理误删仍被引用对象、关键浏览器路径不可用、假 PASS 证据。
- **P2/P3：** 可文档化并由接受人签字；不得静默放过。

## 4. 残余风险登记（最终填写）

| 风险 | 影响 | 缓解 | 接受人 | 状态 |
|---|---|---|---|---|
| 单实例，无 HA/多区域 | 实例故障即不可用 | 备份恢复 RTO、runbook、监控 | 待签 | OPEN |
| 预览/下载票据 TTL 内可能仍有效 | 短窗口访问 | 短 TTL、状态重验、下架/转私立即停止新兑换 | 待签 | OPEN |
| 统计 bot 过滤尽力而为 | 安装量可能被刷 | 去重、不用于唯一排序、公开口径说明 | 待签 | OPEN |
| RustFS 卷级快照绑定 Docker | 迁移存储需另案 | 恢复演练、对象 SHA 核对、文档 | 待签 | OPEN |
| OIDC/真实 LDAP/外部审批未现场验收 | 部署需现场配置 | 默认关闭、真实错误、部署前检查表 | 待签 | OPEN |
| 浏览器矩阵覆盖不完全交叉 | 个别组合未验 | 记录缺口、后续补测 | 待签 | OPEN |
| 真实 0015 备份存在 22 个被版本引用的缺 blob 行、92 个无 dist/manifest 遗留版本（publicImpact=11 版本/8 个公开作品，含 seed 测试作品；4 个已发布公开版本缺少归档 CAS 预览入口） | 这些版本的文件下载/预览可能 404；不能写成“仅私有、不影响公开” | `yaji-admin verify-storage` 已 fail-closed 全量列出（`remediation-data-*`）；不得自动删除/补行；生产升级前必须由数据所有者修复/重传/下架，或具名接受；`verify-restore` 对历史备份会 FAIL/INCOMPLETE | 用户/数据所有者（待签） | OPEN |
| 完整 `images.tar.gz` 未在本机生成（Docker Hub/Alpine CDN 不可达、磁盘不足） | 发行包只做了 layout-only + 预载镜像安装/升级/回滚演练 | release-build 脚本已硬化；发布构建机必须实跑一次完整包并归档 SHA256SUMS | lead（待用户确认） | OPEN-ACCEPTED |
| 本机 app 验证镜像使用 user-env 运行时（默认 alpine 包下载被网络阻断） | 与发行包默认 alpine 运行时不同，但二进制/vendor/Go1.27.4 相同 | 发行构建机用默认 Alpine runtime 重建并跑 docker-smoke；Dockerfile 已做依赖探测 | lead（待用户确认） | OPEN-ACCEPTED |

## 5. 签字

| 角色 | 姓名/agent | 结论 | 最终 SHA | 时间 |
|---|---|---|---|---|
| lead | agent（P4 总负责人） | **REJECT 接受整改**（撤回此前阶段签字） | `e04a594` | 2026-12-02T20:47+08:00 |
| reviewer（复评） | Codex（独立只读） | **REJECT**（P0-01/P0-02、P1-01~P1-12） | `e04a594` | 2026-12-02T20:47+08:00 |
| 安全/运维接受人 | 用户/项目负责人 | 待最终确认（残余风险 §4） | — | — |
