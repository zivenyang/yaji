# 雅集 P4 GA 验收证据（GA ACCEPTED）

> **GA 决定（2026-12-02）：** 用户/项目负责人批准 GA；全新环境发布，不迁移 pre-GA 历史数据。GA 代码 `main@9ee2f24`，产品运行时代码 `1c9ca41`，P4 主签字 `7d972c4`；详见 [ga-release-signoff.md](ga-release-signoff.md)。
>
> **clean 证据候选：`ae86304`**（产品代码 `1c9ca41`；`896faec → ae86304` 仅 docs historical-data-remediation）；工作树源码 clean（QA 证据/脚本增量不计源码 dirty，见 `CANDIDATE.txt`：`gitHead=ae86304`、`productSha=1c9ca41`、`gitStatus=clean`）。
>
> **Run：** `docs/verification/p4/20261202T2210Z-clean/`。归档：`CANDIDATE.txt`（Git/runner SHA256/镜像 ID）、`MANIFEST.sha256`（**442 文件**，`shasum -a 256 -c` **exit 0**，无 `.tmp`/缺失文件）、`EVIDENCE-INDEX.md`；原始 `.log`（76 个）已由 `docs/verification/p4/.gitignore` 反向包含、可直接入库。
>
> **镜像：** app `sha256:696f1ebe26d95029b7b79adc59d4463cef02489bf0b814b7e7cc9b3c1f5178ff`；frontend `sha256:c2836410b991ddacb1ed05ee0a1e1a3449642b2611d795248ebb315a9572263a`（两镜像无 revision label，实际 ID 记录在 CANDIDATE）。全部运行只使用独立 `yaji-p4-*` compose project / 一次性容器；结束零残留，未触碰 project `yaji`。
>
> 本表只登记 **本轮 clean run** 的数字；不复用旧 PASS，SKIP 不计 PASS。

## 门禁结果（clean 候选 ae86304）

| # | 门禁 | 状态 | 退出码 | 计数/说明 | 证据 |
|---|---|---|---|---|---|
| G01 | 静态全量门禁 | **PASS** | 0 | `PATH=/tmp/go1.27.4/bin:$PATH make verify`：gofmt/vet/build、`go test -short`、strict routes、Web typecheck/test/build | `make-verify/` |
| G02/G03 | 契约 golden + 架构 strict routes | **PASS** | 0 | 包含在 G01 的 `go test ./... -short`（contracttest/architecture） | `make-verify/run.log` |
| G04 | 隔离集成（真实 PG/RustFS） | **PASS** | 0 | `YAJI_TEST_ISOLATION=1 YAJI_TEST_RUN_ID=clean-896faec bash scripts/test-integration.sh`：**652 test PASS / 0 FAIL**，Q-01 必跑全通过 | `integration/`（规范脚本证据 `docs/verification/p1-remediation/integration-runs/clean-896faec/`） |
| G05/G07/G08 | fresh 全链路 + smoke/P2/P3 | **PASS** | 0 | `ga-fresh-e2e` **49/49**；yaji-smoke **53/0**、p2-e2e **102/0/0**、p3-e2e **179/0/0**、mirror e2e **40/0/0**；head=0016；leak pre/post=0 | `fresh-e2e/` |
| G06 | docker-smoke（真实 nginx 前端） | **PASS** | 0 | 8/8；内层 docker-smoke **40/0** + 完整 yaji-smoke **53/0** + 无 SKIP；真实 rc=0；cleanup 零残留 | `docker-smoke/` |
| G09–G11 | 迁移（空库/存量/失败回滚/dry-run/幂等/索引） | **PASS** | 0 | data-ops `migration-drill.sh` **71/0/0/0**；P2 drill **60/0/0**（head 动态） | `migration-drill/migration/`、`p2-migration-drill/migration/` |
| G13 | 安全负控 + 配置/权限/滥用边界 | **PASS** | 0 | `ga-security` **102/102**（HTTP 76/0；匿名/私有/下架/隔离/票据/MCP scope/限流/SSRF/上传/旧路由旧字段/CSP/CSRF/S3 私有/日志脱敏/配置启动负控/ZIP） | `security/` |
| G14 | 依赖/secret 扫描 | **PASS** | 0 | govulncheck：代码可达漏洞 **0**；`pnpm audit --prod`：0 漏洞 | `security/logs/govulncheck.log`、`security/logs/pnpm-audit.log` |
| G15 | 容量基线 | **PASS** | 0 | `ga-load` **19/19**；11 场景 SUMMARY pass=11 fail=0；错误率 0；p95 见 `load/artifacts/metrics.json` | `load/` |
| G19 | 浏览器矩阵 | **PASS** | 0 | **484/484**；58 截图；0 CSP violation/console error；1440/390/320 × 明暗 × 中英 + 登录后 Studio/统计/管理/治理/Issue 详情/真实 iframe 预览 + 320 认证组合 | `browser/` |
| P1-09 | nginx/app/preview/oauth 日志脱敏 | **PASS** | 0 | **9/9**：合成 token/code/cookie/Bearer/Referer/UA/XFF 在真实 nginx+app 日志 0 命中；旧格式脏日志负控被检出；502 错误路径干净 | `log-redaction/` |
| G20 | 文档/证据归档 | **PASS** | 0 | CANDIDATE clean + MANIFEST `shasum -c` exit 0（442 文件，无 `.tmp`/缺失）；原始 .log 入库规则生效 | `CANDIDATE.txt`、`MANIFEST.sha256`、`EVIDENCE-INDEX.md` |
| G12 | 备份→新实例恢复 | **PASS（代码/脚本）** | 0 | `remediation-data-*` 隔离 source 备份→新 project restore→verify-restore PASS（全量 18 版本/71 对象、owner 200/匿名 404、bucket 私有）；历史 0015 备份不纳入全新 GA | `remediation-data-20261202T131113Z/` |
| G16 | 正式离线发行/镜像绑定 | **PASS** | 0 | `dist/yaji-release-0.1.0-ga-arm64.tar.gz` 319MB（SHA `5457fe…`）；隔离 install + verify-install **15/0**；默认 Alpine 3.22.8、SBOM 183 packages、运行 Image ID 绑定 PASS | `remediation-1c9ca41/release-package/` |
| G17 | 旧包升级/失败回退 | **PASS** | 1（预期失败） | 真实故障注入：新包 smoke 失败→自动回退旧镜像/env，`rollback_ok=1`、旧 Image ID、health 200、head16（只增）；旧 head15 备份恢复只读核对 PASS | `remediation-release-*/failure-injection/` |
| G18 | 应用回滚/再升级 | **PASS** | 0 | 旧包→P4→旧→P4 成功路径与失败自动回退均有隔离证据，旧镜像绑定/health/legacy smoke PASS | 同 G17 + `remediation-release-*` |
| G21/G22 | 独立评审/GA 签署 | **PASS / GA ACCEPTED** | — | 最终复评 APPROVE（P0/P1=0）；用户/项目负责人 2026-12-02 接受残余风险；全新环境不迁移历史数据 | `docs/review/p4-remediation-review-7d972c4.md`、`docs/ga-release-signoff.md` |

## 与整改批次的差异（可追溯）

- P1-03（门禁假 PASS）修复保留：`ga-gate-selfcheck.sh` 负控套件（含真实 `YAJI_SMOKE_FULL=0` 动态负控）在整改 run PASS；clean run 中 `ga-docker-smoke` 仍执行严格 40/0+53/0+完整 smoke 校验、`ga-lib` 原子落盘/计数一致/必跑 ID/SKIP=FAIL。
- P1-09（脱敏）修复保留：fresh cookie jar 仅写临时目录；后处理覆盖 cookie/CSRF/Bearer/query/JSON；clean run 的 fresh `leak pre/post=0`、log-redaction 9/0。
- P1-10：P1/P2/P3 独立 runner 已在整改 run 修复并 PASS（clean run 未重跑独立入口；G04 集成与 fresh 子套件覆盖）；浏览器真实 iframe/Issue 详情/320 组合在 clean run PASS。
- P1-12：clean 候选元数据 + MANIFEST 自校验 + 原始 .log 入库规则闭环（G20）。

## GA 决定后的关闭项

1. **历史数据缺口：** 用户确认没有 pre-GA 历史数据需要检索；全部全新环境。旧 `yaji` 开发卷保留但不参与 GA，0015 历史备份不迁移/不修复，`verify-storage` 历史 FAIL 不再是 GA 阻断。
2. **G21/G22：** 最终复评 `7d972c4` 为 APPROVE（代码/运维 P0=0/P1=0）；用户/项目负责人于 2026-12-02 批准 GA 并接受 `docs/ga-checklist.md` §4 的 6 项 OPEN 风险。G22 为 **PASS — GA ACCEPTED**。
3. 集成证据目录名沿用 `clean-896faec`（metadata gitHead=ae86304），仅为目录名，不是 SHA 不一致。
4. GA 部署为全新 compose 项目 `yaji-ga`，head=0016；未迁移旧 `yaji` 数据。
