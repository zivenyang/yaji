# P4 GA run 20261202T085000Z-round2（qa-e2e 第二轮，最终代码）

- **HEAD：** `3b2c636`（依赖升级）；另含 data-ops 未提交的 migrate 测试修复（`currentMigrationHead`），最终签字 SHA 必须包含该提交。
- **主机：** macOS arm64 10CPU/16GiB；Docker 29.9.3 / Compose 5.7.1；Go 1.27.4（/tmp/go1.27.4）；Node 24.19.0；pnpm 10.12.4；Chrome 158.0.8127.38。
- **隔离：** `yaji-p4-<role>-<hex>` 独立 compose project（随机端口/独立卷/库桶；结束 down -v + 零残留校验）或集成测试 `yaji-it-*`；未触碰 project yaji。

| gate | status | exit | 命令 | 证据 |
|---|---|---|---|---|
| make-verify | **PASS** | 0 | `PATH=/tmp/go1.27.4/bin:$PATH make verify` | `make-verify/` |
| fresh-e2e | **PASS** | 0 | `GA_RUN_ID=20261202T085000Z-round2 bash scripts/ga-fresh-e2e.sh` | `fresh-e2e/`（43/43；含 smoke/p2/p3/mirror） |
| security | **PASS** | 0 | `GA_RUN_ID=20261202T085000Z-round2 bash scripts/ga-security.sh` | `security/`（99/99，含 govulncheck + pnpm audit） |
| integration | **PASS** | 0 | `PATH=… YAJI_TEST_ISOLATION=1 YAJI_TEST_RUN_ID=round2b bash scripts/test-integration.sh` | `integration-round2b/`（637 PASS / 0 FAIL） |
| migration-drill | **PASS** | 0 | `YAJI_P4_EVIDENCE_ROOT=<run> YAJI_P4_RUN_ID=migration-drill bash scripts/migration-drill.sh` | `migration-drill/migration/`（71/71） |
| load | **PASS** | 0 | `GA_RUN_ID=20261202T085000Z-round2 bash scripts/ga-load.sh` | `load/`（11 场景 17 断言；metrics.json） |
| browser | **PASS** | 0 | `GA_RUN_ID=20261202T085000Z-round2 bash scripts/ga-browser.sh` | `browser/`（301 断言；36 截图；0 CSP/console 错误） |
| govulncheck（独立） | **PASS** | 0 | `/tmp/p4-bin/govulncheck ./...`（Go 1.27.4） | `govulncheck/`（代码可达漏洞 0） |
| pnpm-audit（独立） | **PASS** | 0 | `cd web && pnpm audit --prod` | `pnpm-audit/`（0 漏洞） |
| backup/restore | **NOT RUN** | — | 待 lead 完成当前栈升级后执行 data-ops `restore.sh`+`verify-restore.sh` | 按 lead 指示未触碰 project yaji |
| compose 部署/升级/回滚、docker-smoke | **NOT RUN（release-ops 门禁）** | — | 由 lead/release-ops 在最终 SHA 提供 | Alpine CDN 不可达，改用本地 runtime image |

## 备注

- 浏览器认证页通过真实 `/api/auth/login` Cookie 注入后截图（登录协议本身由集成/e2e 套件覆盖）；CSP violation 与 console 错误均为 0。
- 压测为小规模本机基线（并发 8、每场景 60 请求），阈值保守、可失败；不是生产容量承诺。
- 迁移演练由 qa-e2e 调用 data-ops `scripts/migration-drill.sh`（未重写脚本），覆盖空库/存量升级/dry-run 零写/失败回滚/幂等/EXPLAIN。
