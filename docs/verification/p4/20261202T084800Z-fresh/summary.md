# P4 GA run 20261202T084800Z-fresh（qa-e2e，权威批次）

- **commit：** `c2b918d`（`docs(p4): 冻结 GA 定义、兼容性政策与验收清单`）；工作树含并发 agent 在途改动（fresh gate `worktreeDirtyFiles=74`、security gate `=79`），**不是最终 SHA 签字**，task-7 必须在冻结 SHA 复跑。
- **分支：** `p4-ga`
- **主机：** Darwin 25.6.0 arm64 / 10 CPU；Docker 29.9.3 / Compose 5.7.1；Go 1.27.1；Node 24.19.0；pnpm 10.12.4；Chrome 158.0.8127.38
- **隔离：** 每个 gate 独立 docker compose project（`yaji-p4-fresh-c7ae599b` / `yaji-p4-security-332f481c`），随机 host 端口、独立命名卷、独立库/桶；结束 `down -v` 且校验 container/volume/network 零残留。未触碰 project `yaji`。
- **迁移：** 空库 0001→`0016_p4_retention.sql`；seed 3 用户 / 16 作品。

| gate | status | exit | 命令 | 证据 |
|---|---|---|---|---|
| fresh-e2e | **PASS** | 0 | `GA_RUN_ID=20261202T084800Z-fresh bash scripts/ga-fresh-e2e.sh` | `fresh-e2e/`（43 断言全 PASS；含 yaji-smoke / p2-e2e / p3-e2e / p2-mirror-e2e / 真实镜像 proxy 链） |
| security | **FAIL** | 1 | `GA_RUN_ID=20261202T084800Z-fresh bash scripts/ga-security.sh` | `security/`（97 PASS / 1 FAIL；唯一 FAIL 为环境缺依赖扫描工具，产品侧安全负控全 PASS） |

## fresh-e2e 子套件（来自各自证据文件）

| 子套件 | 结果 | 证据 |
|---|---|---|
| yaji-smoke（HTTP+MCP） | PASS exit 0 | `fresh-e2e/logs/yaji-smoke.log` |
| p2-e2e（Issue/举报/通知/治理/归档/下架/申诉/MCP/Registry） | PASS exit 0 | `fresh-e2e/sub-suites/p2/fresh/e2e/result.txt` |
| p3-e2e（统计口径/权限/CSV/清理/MCP 统计） | PASS exit 0（179 检查，FAIL=0 SKIP=0） | `fresh-e2e/sub-suites/p3-e2e/` |
| p2-mirror-e2e（proxy/sync/安全/下架/完整性） | PASS exit 0（40 检查） | `fresh-e2e/sub-suites/mirror/fresh/mirror/result.txt` |
| 真实镜像↔源站 proxy 链 | PASS（packument 同构、dist 字节一致、协议头、无 Set-Cookie、purge 401/200） | `fresh-e2e/checks.txt` |

## security 唯一 FAIL

- `SEC-DEPSCAN-TOOL`：本机无 govulncheck / trivy / gitleaks，依赖漏洞扫描 **BLOCKED（环境限制，非产品结论）**。其余 97 项（匿名/私有/下架/隔离/票据/MCP scope/限流/SSRF/上传边界/旧路由旧字段/CSP/CSRF/S3 私有/日志脱敏/配置启动负控/迁移冻结/ZIP 边界）全部 PASS。

## 备注

- 首次 fresh 尝试记录在 `docs/verification/p4/20261202T082600Z-baseline/fresh-e2e/`（FAIL，保留审计），原因是 harness 断言错误（healthz `instance` 实际为字符串、P3 表名为 `work_stats_daily` 系列而非 `analytics_daily`、镜像 purge 需要 JSON body、恢复版本/作品需要 internalReason），均已修复后在本 run 复跑，上表为最终结果。
- 08:33 首次隔离栈启动曾因 backend-platform 在途改动编译失败记 BLOCKED（见 `docs/verification/p4/20261202T082600Z-baseline/isolated-stack-qa/`），非产品缺陷。
