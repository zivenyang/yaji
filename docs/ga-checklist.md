# 雅集 GA Checklist（P4 收口门禁）

**状态：** 2026-12-02 初始版；所有门禁以最终 SHA 的真实证据为准，未跑 = NOT RUN，SKIP 算失败。**签字规则：** 独立 reviewer 在最终 SHA APPROVE + lead 接受残余风险后，才能把本表状态改为 GA ACCEPTED。**证据根：** `docs/verification/p4/<UTC run>/`；汇总：`docs/ga-evidence.md`。

## 0. GA 门禁总表

| # | 门禁 | 命令/方法 | 通过判据 | 证据 | 状态 |
|---|---|---|---|---|---|
| G01 | 基础质量 | `make verify` | exit 0；gofmt/vet/build/Go 短测/架构 strict/Web typecheck/test/build 全绿 | `<run>/verify/` | NOT RUN |
| G02 | 架构守卫 + strict routes | `cd backend && YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1` | exit 0；路由/契约双向、旧路由/字段零出现 | `<run>/architecture/` | NOT RUN |
| G03 | 契约 golden | `cd backend && go test ./internal/contracttest ./internal/api -run 'Golden|Contract' -count=1` | 路由/错误码/MCP 工具/Registry/旧契约零回归；负控能失败 | `<run>/contract/` | NOT RUN |
| G04 | 隔离集成 | `YAJI_TEST_ISOLATION=1 bash scripts/test-integration.sh` | 真实 PG/RustFS 隔离库/桶；P1/P2/P3/P4 全量；退出 0 | `<run>/integration/` | NOT RUN |
| G05 | 开发栈 smoke | `make smoke` | 对运行实例 PASS/FAIL 计数，FAIL=0，含 P3 端点 | `<run>/smoke/` | NOT RUN |
| G06 | 容器 smoke | `bash scripts/docker-smoke.sh` | 容器内迁移/启动/healthz/HTTP/MCP/预览全绿，FAIL=0 | `<run>/docker-smoke/` | NOT RUN |
| G07 | P3 严格 e2e | `BASE_URL=... YAJI_DATABASE_URL=... bash scripts/p3-e2e.sh` | PASS，FAIL=0，SKIP=0；隔离实例/库 | `<run>/p3-e2e/` | NOT RUN |
| G08 | P2 e2e/镜像回归 | `bash scripts/p2-e2e.sh`（隔离实例）+ mirror 用例 | PASS，FAIL=0，SKIP=0 | `<run>/p2-e2e/` | NOT RUN |
| G09 | 空库迁移 | 空库 0001→head（含 0016+） | 全迁移成功、head 正确、schema 校验；可重复执行 | `<run>/migration-empty/` | NOT RUN |
| G10 | 存量升级 | P2/P3 存量 fixture→P4；P1→P2→P3 路径 | 数据/对象/统计/Issue/通知完整；迁移记录正确 | `<run>/migration-existing/` | NOT RUN |
| G11 | 迁移失败回滚/dry-run | 故障注入 + `-dry-run` | dry-run 零写；失败不推进 schema_migrations；可重试；备份可恢复 | `<run>/migration-failure/` | NOT RUN |
| G12 | 备份→恢复→新实例 | `backup.sh` → `restore.sh` 新 project → 核对 | PG+RustFS+metadata 摘要一致；P2/P3 表/对象/统计/权限核对；新实例 smoke | `<run>/backup-restore/` | NOT RUN |
| G13 | 安全基线 | 配置弱默认/头/Cookie/CSRF/scope/限流/SSRF/zip bomb/脱敏测试 | 回归测试全绿；弱默认值启动失败；无 P0/P1 | `<run>/security/` | NOT RUN |
| G14 | 依赖/secret 扫描 | `govulncheck`/依赖审计 + secret grep/扫描器 | 无未接受的高危；无 secret 入库/入包 | `<run>/scan/` | NOT RUN |
| G15 | 容量压测 | `scripts/ga-load.sh`（发布/上传、下载/tarball、Registry、Issue、MCP、统计） | p50/p95/错误率/吞吐达标；容量表有实测硬件与上限 | `<run>/load/` | NOT RUN |
| G16 | 全新 compose 部署 | 隔离 project/端口/卷 | 健康、smoke、docker-smoke 通过；无公网依赖 | `<run>/deploy-fresh/` | NOT RUN |
| G17 | 升级现有栈 | 备份→旧栈→新镜像/迁移→smoke | 备份先行；升级后 healthz/smoke/关键路径通过 | `<run>/deploy-upgrade/` | NOT RUN |
| G18 | 回滚 | 新版本→旧镜像+备份 | 回滚后健康/smoke 通过；数据不丢/可解释 | `<run>/deploy-rollback/` | NOT RUN |
| G19 | 浏览器矩阵 | 1440/390/320、明/暗、中/英；发现/详情/Studio/统计/治理/Issue/预览 | 关键路径无假成功/无阻塞；截图+断言；覆盖缺口如实记录 | `<run>/browser/` | NOT RUN |
| G20 | 文档/清理 | README/readiness/api-contract/web-layout/registry/P4 plan/llms/Agent kit；死代码 grep | 文档与最终契约一致；旧字段/路由/脚本零残留（legacy/迁移除外） | `<run>/docs-cleanup/` | NOT RUN |
| G21 | 独立评审 | reviewer 在最终 SHA 复跑/抽样 | APPROVE，无 P0/P1；旧 PASS 不可替代 | `docs/review/p4-final-review-<sha>.md` | NOT RUN |
| G22 | 发布签字 | lead 汇总 | GA 完成项/门禁/迁移/恢复/容量/安全/部署/残余风险/接受人齐全 | `docs/ga-evidence.md` | NOT RUN |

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
| 320×720 | 明/暗 | 中/英 | 最窄档；关键操作不溢出/不遮挡；空状态/错误态 |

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

## 5. 签字

| 角色 | 姓名/agent | 结论 | 最终 SHA | 时间 |
|---|---|---|---|---|
| lead | 待填 | 待签 | 待填 | 待填 |
| reviewer | 待填 | 待签 | 待填 | 待填 |
| 安全/运维接受人 | 待填 | 待签 | 待填 | 待填 |
