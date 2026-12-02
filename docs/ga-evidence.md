# 雅集 P4 GA 验收证据汇总（qa-e2e）

> **口径：** 只有实际执行且通过才写 PASS；SKIP 一律算 FAIL；未执行写 NOT RUN；环境/实现缺失写 BLOCKED 并给原因。每行附命令、退出码、证据目录、对应 SHA。
>
> **最终代码 SHA：** `da865c6`（`feat(p4): GA 验收脚本与 Agent 指南更新`；含依赖升级/Go 1.27.4、migration head 动态化、Dockerfile 离线依赖探测、verify-restore 修复、QA 脚本、Agent kit）。**最终签字前 lead 必须提交 qa-e2e 本轮 QAA 脚本增量**（见文末「未提交 QA 脚本」），产品代码不受影响。
>
> **证据结构：** `docs/verification/p4/<UTC runId>/` 下每个 gate 一个目录：`command.txt`、`metadata.txt`（commit/dirty 数/工具版本/隔离资源）、`run.log`（脱敏）、`result.txt`、`checks.txt`、`logs/`、`artifacts/`；run 级有 `summary.md`、`env.txt`、`commands.txt`。lead 的部署/恢复/nginx 浏览器证据在 `docs/verification/p4/lead-integration-20261202T085019Z/`（本表只读引用）。
>
> **隔离纪律：** 真实 PG/RustFS 只跑在独立 compose project（`yaji-p4-<role>-<hex>` / 集成测试 `yaji-it-*`）或一次性容器；随机端口/独立卷/库/桶，结束删除并校验零残留。**未**对 project `yaji` 做迁移/清理/压测；证据不含 Cookie/Bearer/密码/私钥（gate 结束前泄漏审计+脱敏）。

## 权威批次（最终代码）

- **Run id：** `20261202T090800Z-final`（`docs/verification/p4/20261202T090800Z-final/`）
- **代码：** `HEAD=da865c6`；产品运行时代码与集成测试修复自 `a8cf1db` 后无变更（`git diff a8cf1db..da865c6 -- backend` 为空；`da865c6` 仅 Dockerfile/测试/脚本/文档/agent-kit）。
- **镜像：** `yaji-app:local sha256:64102ea9fe3e…`、`yaji-frontend:local sha256:4c11ea05177e…`（lead 于 08:58Z 从当前工作树构建；backend 运行时代码与最终 SHA 一致）。
- **主机：** macOS arm64（10 CPU / 16GiB）、Docker 29.9.3 / Compose 5.7.1、Go 1.27.4（`/tmp/go1.27.4/bin`）、Node 24.19.0、pnpm 10.12.4、Chrome 158.0.8127.38。
- **迁移 head：** `0016_p4_retention.sql`（空库 0001→0016）。

## 最终门禁表

| # | 门禁 | 状态 | 实际命令 | 退出码 | 证据 |
|---|---|---|---|---|---|
| G01 | 静态全量门禁 | **PASS** | `PATH=/tmp/go1.27.4/bin:$PATH make verify` | 0 | `20261202T090800Z-final/make-verify/`（gofmt/vet/build、`go test -short`、`YAJI_ARCH_STRICT_ROUTES=1` 架构守卫、Web typecheck/test/build；09:08:22→09:08:50） |
| G02 | 契约：发现流分页上限 | **PASS** | `docs/api-contract.md` §1 已明确「发现流/用户作品列表默认 24、最大 50」；隔离栈实测 `limit=100 → 400` 与契约一致 | — | `docs/api-contract.md` §1；`20261202T082600Z-baseline/` 调试记录 |
| G03 | 架构 strict routes | **PASS** | 包含在 G01（`internal/architecture` ok） | 0 | 同 G01 `run.log` |
| G04 | 隔离集成（真实 PG/RustFS） | **PASS** | `PATH=/tmp/go1.27.4/bin:$PATH YAJI_TEST_ISOLATION=1 YAJI_TEST_RUN_ID=final-da865c6 bash scripts/test-integration.sh` | 0 | `…/integration/`（637 test PASS / 0 FAIL；09:08:52→09:10:21；Q-01 必跑全部 PASS；规范证据 `docs/verification/p1-remediation/integration-runs/final-da865c6/`） |
| G05 | fresh 全链路（空库→seed→全链路） | **PASS** | `GA_RUN_ID=20261202T090800Z-final bash scripts/ga-fresh-e2e.sh` | 0 | `…/fresh-e2e/`（43/43；yaji-smoke / p2-e2e / p3-e2e(179 检查) / p2-mirror-e2e(40 检查) / 真实镜像 proxy 链全 PASS；head=0016，seed 3 用户 16 作品） |
| G06 | 安全负控（静态+HTTP/MCP+依赖扫描） | **PASS** | `GA_RUN_ID=20261202T090800Z-final bash scripts/ga-security.sh` | 0 | `…/security/`（99/99：匿名/私有/下架/隔离/票据/MCP scope/限流/SSRF/上传边界/旧路由旧字段/CSP/CSRF/S3 私有/日志脱敏/配置启动负控/ZIP 边界 + govulncheck + pnpm audit） |
| G07 | 升级/回滚/dry-run 迁移演练 | **PASS** | `PATH=/tmp/go1.27.4/bin:$PATH YAJI_P4_EVIDENCE_ROOT=<run> YAJI_P4_RUN_ID=migration-drill bash scripts/migration-drill.sh` | 0 | `…/migration-drill/migration/`（PASS=71 FAIL=0 SKIP=0：空库→head、P2/P3 存量 0015→head、`migrate-plan` dry-run 零写、0016 失败整体回滚、幂等重跑、6 条 EXPLAIN 索引） |
| G08 | 容量压测 | **PASS** | `GA_RUN_ID=20261202T090800Z-final bash scripts/ga-load.sh` | 0 | `…/load/`（11 场景 17 断言全 PASS；指标见下表；清理 57 个临时作品）；首次尝试因合成标题并发重复导致 1 次 409（harness bug），已保留 `load-attempt1-duplicate-title/` 并修复后复跑 |
| G09 | 浏览器矩阵（CDP） | **PASS** | `GA_RUN_ID=20261202T090800Z-final bash scripts/ga-browser.sh` | 0 | `…/browser/`（301 断言 PASS；36 张截图 `artifacts/browser-screenshots/`；3 viewport×2 theme×2 lang + 登录后 6 页×2 组合；CSP violation=0、console error=0） |
| G10 | 备份→新实例恢复 | **PASS** | lead/data-ops：`restore.sh` + `verify-restore.sh`（证据 `lead-integration-20261202T085019Z/restore/`） | 0 | 首次 verify-restore PASS（migration 15→16 drift 显式允许、P2/P3 计数、10 个 dist 版本/37 对象 SHA、私有 404、桶私有）；恢复实例 smoke **53/0**；恢复 project 已清理。after-smoke verify 因 smoke 新增数据计数漂移失败，metadata 标注 first run authoritative |
| G11 | 升级当前栈/回滚/再升级 | **PASS** | lead：`lead-integration-20261202T085019Z/{upgrade-current,rollback,reupgrade}/` | 0 | 升级 0015→0016、healthz ok；回滚旧镜像+旧 compose、healthz 200、smoke **53/0**、DB 保持 0016；再升级 healthz ok、head=0016 |
| G12 | docker-smoke | **PASS** | qa-e2e 最终 SHA 隔离栈：`GA_RUN_ID=20261202T090800Z-final bash scripts/ga-docker-smoke.sh`；lead 当前升级栈同项见 `…/docker-smoke/` | 0 | 隔离 compose project（独立 project/实例/端口/卷/网络）：`result=PASS exitCode=0`，6 断言 UP/HEALTHZ/INSTANCE/SEED/RUN/CLEANUP 全 PASS；`docker-smoke.sh` **PASS 40/0** + 完整 yaji-smoke **53/0**；cleanup 零残留。lead 当前栈 docker-smoke 亦 PASS 40/0 + 53/0 |
| G13 | P2/P3 单独入口 | **NOT RUN（已由 G05 子套件覆盖 PASS）** | `bash scripts/p2-e2e.sh` / `p3-e2e.sh` | — | 子套件结果在 `fresh-e2e/sub-suites/`；单独入口非阻塞 |
| G14 | 依赖漏洞扫描 | **PASS** | `cd backend && PATH=/tmp/go1.27.4/bin:$PATH /tmp/p4-bin/govulncheck ./...`；`cd web && pnpm audit --prod` | 0 / 0 | `…/govulncheck/`（No vulnerabilities found；代码可达漏洞 **0**：imports 1 个、modules 19 个但未被调用）；`…/pnpm-audit/`（No known vulnerabilities found） |
| G15 | `make smoke` / nginx 浏览器 CSP | **PASS** | fresh-e2e 内 `yaji-smoke`（HTTP+MCP）；lead nginx 栈浏览器 `browser-current/` | 0 | `fresh-e2e/logs/yaji-smoke.log`；`lead-integration-…/browser-current/`（PASS 294/0、cspViolations=0、consoleErrors=0、36 截图、1440/390/320 明暗中英） |

> NOT RUN 项不构成 GA 通过：当前仅 G13（单独入口）未跑，但等价覆盖已在 G05 子套件中 PASS；无其他未跑门禁。

## G08 容量基线（最终 SHA；hardware=macOS arm64 10CPU/16GiB，单实例本地）

并发 8，每场景 60 请求（issue-create 8、mcp 24；n 为实际完成数）。阈值 = 本机单实例保守基线（可失败），非生产容量承诺。错误率全部 0。

| 场景 | n | p50 | p95 | p99 | 吞吐 (rps) | 阈值 p95 |
|---|---|---|---|---|---|---|
| health | 56 | 3.9ms | 14.0ms | 14.8ms | 1360 | ≤500ms |
| discovery | 56 | 7.7ms | 21.0ms | 24.0ms | 755 | ≤800ms |
| detail | 56 | 9.2ms | 10.8ms | 11.1ms | 869 | ≤800ms |
| registry | 56 | 2.7ms | 6.5ms | 7.0ms | 2261 | ≤800ms |
| tarball | 56 | 6.0ms | 10.3ms | 10.6ms | 1215 | ≤2000ms |
| analytics | 56 | 5.2ms | 9.0ms | 9.1ms | 1377 | ≤1000ms |
| issues | 56 | 4.1ms | 6.3ms | 7.1ms | 1839 | ≤1000ms |
| mcp (tools/call) | 24 | 8.0ms | 11.3ms | 11.6ms | 828 | ≤1500ms |
| publish（创建作品） | 56 | 15.3ms | 27.8ms | 29.1ms | 464 | ≤1500ms |
| upload（会话+PUT） | 56 | 19.3ms | 37.1ms | 37.6ms | 369 | ≤2000ms |
| issue-create | 8 | 38.4ms | 56.5ms | 56.5ms | 139 | ≤1500ms |

原始指标：`…/load/artifacts/metrics.json`。首轮失败尝试（合成标题重复 → 1 次 409）保留在 `…/load-attempt1-duplicate-title/`，修复标题唯一性后复跑 PASS；阈值未放宽。

## G09 浏览器矩阵

- 发现/详情：3 viewport（1440×900 / 390×844 / 320×640）× light/dark × zh-CN/en-US = 24 张；登录后 Studio/统计/管理/治理/Issue/预览：1440-light-zh + 390-dark-en = 12 张；共 36 张。
- 每张断言：渲染、`html lang`、`html.dark` 主题、无横向溢出、路由保持、console/uncaught=0、CSP violation=0、页面 API 无 4xx/5xx。
- 认证：Node 真实 `/api/auth/login` 取 Cookie 后 `Network.setCookie` 注入（登录协议由 G04/G05 的 HTTP/MCP 套件覆盖；本门禁聚焦会话后页面）。真实预览票据验证 200 + CSP sandbox + nosniff。
- 工具：Chrome 158 headless + CDP（Node 24 内置 WebSocket，无 Playwright）；截图在 `…/browser/artifacts/browser-screenshots/`。

## 残余风险 / 待办

| 级别 | 项 | 说明 | 处置 |
|---|---|---|---|
| P1（流程） | qa-e2e 本轮脚本增量未提交（`scripts/ga-docker-smoke.sh` 新增；`ga-lib.sh` rc→FAIL 修复；`ga-load.py` 标题唯一性；`ga-security.sh` 实跑依赖扫描；`ga-browser*`/`ga-fresh*` 小修；`docs/ga-evidence.md` 更新） | 产品代码不受影响；最终证据由这些脚本产出 | lead 统一提交后再冻结签字 SHA（或单独提交 QA 工具增量） |
| P2（覆盖） | 压测为小规模本机基线，不含长稳/峰值/连接池耗尽 | G08 | GA 后按 docs/capacity.md 制定生产容量验证计划 |
| P3（方法） | 浏览器认证页为 Cookie 注入（非 UI 点击登录）；登录协议本身由集成/e2e 覆盖 | G09 | 下一轮可补 UI 登录对话框点击路径（非阻塞） |

## 未提交 QA 脚本（请 lead 提交）

`scripts/ga-docker-smoke.sh`、`scripts/ga-lib.sh`、`scripts/ga-load.py`、`scripts/ga-security.sh`、`scripts/ga-security-checks.py`、`scripts/ga-browser-cdp.mjs`、`scripts/ga-browser.sh`、`scripts/ga-fresh-e2e.sh`、`scripts/ga-isolated-stack.sh`、`scripts/ga-load.sh`、`docs/ga-evidence.md`（其余为本 run 未跟踪证据目录）。

## 复跑命令

```bash
export PATH=/tmp/go1.27.4/bin:$PATH

make verify
YAJI_TEST_ISOLATION=1 YAJI_TEST_RUN_ID=$(date -u +%Y%m%dT%H%M%SZ) bash scripts/test-integration.sh
GA_RUN_ID=$(date -u +%Y%m%dT%H%M%SZ)-qa bash scripts/ga-fresh-e2e.sh
GA_RUN_ID=$(date -u +%Y%m%dT%H%M%SZ)-qa bash scripts/ga-security.sh
GA_RUN_ID=$(date -u +%Y%m%dT%H%M%SZ)-qa bash scripts/ga-load.sh
GA_RUN_ID=$(date -u +%Y%m%dT%H%M%SZ)-qa bash scripts/ga-browser.sh
GA_RUN_ID=$(date -u +%Y%m%dT%H%M%SZ)-qa bash scripts/ga-docker-smoke.sh
YAJI_P4_EVIDENCE_ROOT=$(pwd)/docs/verification/p4/<run> YAJI_P4_RUN_ID=migration-drill bash scripts/migration-drill.sh
```
