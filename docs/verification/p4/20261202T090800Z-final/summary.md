# P4 GA run 20261202T090800Z-final（最终代码 da865c6）

- **SHA：** `da865c6`（产品运行时代码自 `a8cf1db` 起无变更；da865c6 仅 Dockerfile/测试/脚本/文档/agent-kit）。镜像 `yaji-app:local sha256:64102ea9fe3e…` / `yaji-frontend:local sha256:4c11ea05177e…`，backend 运行时代码与最终 SHA 一致。
- **主机：** macOS arm64 10CPU/16GiB；Docker 29.9.3 / Compose 5.7.1；Go 1.27.4（/tmp/go1.27.4）；Node 24.19.0；pnpm 10.12.4；Chrome 158.0.8127.38。
- **隔离：** 每个 gate 独立 `yaji-p4-<role>-<hex>` compose project 或 `yaji-it-*` 一次性容器；随机端口/独立卷/库桶；结束删除并校验零残留；未触碰 project yaji。
- **未提交：** `scripts/ga-docker-smoke.sh`（新增）、`scripts/ga-lib.sh`（rc→FAIL 修复）、`scripts/ga-load.py`（标题唯一性）、`docs/ga-evidence.md`；产品代码未改。

| gate | status | exit | 命令 | 证据 |
|---|---|---|---|---|
| G01 make-verify | **PASS** | 0 | `PATH=/tmp/go1.27.4/bin:$PATH make verify` | `make-verify/` |
| G02 契约分页上限 | **PASS** | — | docs/api-contract.md §1 明确发现流最大 50；实测一致 | docs/api-contract.md |
| G03 架构 strict routes | **PASS** | 0 | 包含于 G01 | `make-verify/run.log` |
| G04 隔离集成 | **PASS** | 0 | `YAJI_TEST_ISOLATION=1 YAJI_TEST_RUN_ID=final-da865c6 bash scripts/test-integration.sh` | `integration/`（637 PASS / 0 FAIL） |
| G05 fresh 全链路 | **PASS** | 0 | `bash scripts/ga-fresh-e2e.sh` | `fresh-e2e/`（43/43；含 smoke/p2/p3/mirror/真实镜像链） |
| G06 安全负控+依赖扫描 | **PASS** | 0 | `bash scripts/ga-security.sh` | `security/`（99/99） |
| G07 迁移升级/回滚/dry-run | **PASS** | 0 | `bash scripts/migration-drill.sh` | `migration-drill/migration/`（71/71） |
| G08 容量压测 | **PASS** | 0 | `bash scripts/ga-load.sh` | `load/`（11 场景 17 断言；错误率 0） |
| G09 浏览器矩阵 | **PASS** | 0 | `bash scripts/ga-browser.sh` | `browser/`（301 断言；36 截图；0 CSP/console） |
| G10 备份→恢复 | **PASS** | 0 | lead/data-ops `restore.sh`+`verify-restore.sh` | `docs/verification/p4/lead-integration-20261202T085019Z/restore/`（verify-restore PASS、smoke 53/0） |
| G11 升级/回滚/再升级 | **PASS** | 0 | lead `upgrade-current/rollback/reupgrade` | `lead-integration-…/{upgrade-current,rollback,reupgrade}/`（head 16、healthz ok、smoke 53/0） |
| G12 docker-smoke | **PASS** | 0 | `bash scripts/ga-docker-smoke.sh`（最终 SHA 独立 compose project）；lead 当前栈同项 | `docker-smoke/`（6 断言全 PASS；docker-smoke 40/0 + full smoke 53/0 + cleanup 零残留）；`lead-integration-…/docker-smoke/` |
| G13 P2/P3 单独入口 | **NOT RUN（由 G05 子套件覆盖）** | — | `p2-e2e.sh` / `p3-e2e.sh` | `fresh-e2e/sub-suites/` |
| G14 依赖扫描 | **PASS** | 0/0 | `/tmp/p4-bin/govulncheck ./...`；`pnpm audit --prod` | `govulncheck/`（0 可达）；`pnpm-audit/`（0） |
| G15 smoke/nginx CSP | **PASS** | 0 | fresh-e2e 内 yaji-smoke；lead `browser-current/` | `fresh-e2e/logs/yaji-smoke.log`；`lead-integration-…/browser-current/`（294/0、0 CSP） |

## 备注

- G08 首次尝试因并发合成标题重复触发 1 次 409（harness bug），保留 `load-attempt1-duplicate-title/`；修复标题唯一性后复跑 PASS，阈值未放宽。
- docker-smoke 脚本已按 lead 要求修复：trap 只 finalize 一次、`compose config --quiet`、失败 rc 显式捕获；本轮 `result=PASS exitCode=0`，checks 含 UP/HEALTHZ/INSTANCE/SEED/RUN/CLEANUP。
- 浏览器认证页为真实登录 Cookie 注入后截图；登录协议由 G04/G05 HTTP/MCP 套件覆盖。
