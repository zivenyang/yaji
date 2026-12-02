# 雅集 P4 GA · 最终独立评审（签字版）

**评审人：** agent-6（独立只读 reviewer）
**评审时间：** 2026-12-02T17:22+08:00（UTC 09:22）
**最终签字 SHA：** `6d7bebff2cc1e2bdb1968c4c9f14950a267f1790`（`test(p4): 最终 SHA 门禁证据、docker-smoke 假 PASS 修复与 GA 文档`）
**产品代码 SHA：** `da865c6`（父提交；`6d7bebf` 相对其仅含 `docs/`、`scripts/ga-*`、`.gitignore`，**产品运行时代码无变更**，见 §2）
**基线：** `main@6ebd651`；工作树起点 `a674d48`
**结论：** **APPROVE**

- **P0（阻断 GA）：0 项。**
- **P1（GA 前必须修复）：0 项。**
- 评审中曾提出的 P1（docker-smoke false PASS、最终 SHA 证据覆盖、恢复证据矛盾、G16 无证据 PASS、证据 Cookie）已在 `6d7bebf`/其父提交中关闭，复核见 §3。
- 剩余 **P2/P3 共 12 项**（§8），均为文档/证据打包/口径问题，不改变门禁判定；建议 lead 在 G22 签字前修正或明确接受。
- **残余风险**（§7）需 lead/用户按 `docs/ga-checklist.md` §4/§5 签字接受；reviewer 的 APPROVE 不等于替接受人签字。
- 本文件替代预审草案 `docs/review/p4-independent-review-da865c6.md`。

> 只读约束：本次评审未修改生产代码/迁移/脚本/部署，除 `docs/review/` 下文件外未写任何文件；未对运行中的 compose 项目 `yaji` 执行迁移/清理/恢复/压测；未复制/打印任何 secret、Cookie、Bearer 值。

---

## 1. 签字

| 角色 | 结论 | 最终 SHA | 时间 |
|---|---|---|---|
| 独立 reviewer（agent-6） | **APPROVE** | `6d7bebf` | 2026-12-02T17:22+08:00 |

**APPROVE 的前提（流程，不属于代码阻塞）：**
1. lead 在 `docs/ga-checklist.md` §5 与 `docs/ga-evidence.md` 记录 `6d7bebf` 为签字 SHA，并修正 §8 的 P2 文档陈述（尤其 G16 的 `verify-install 10/0` 措辞与 `ga-evidence.md` 的“未提交/最终代码 da865c6”陈述）。
2. lead/安全运维接受人签署 `docs/ga-checklist.md` §4 的残余风险（含三条 `OPEN-ACCEPTED`），才能把状态改为 GA ACCEPTED（G22）。
3. 若为修正文档而产生**任何新提交**（SHA 变化），reviewer 仅对文档 delta 重新签字确认；若产品代码/迁移/脚本再变化，必须重跑受影响门禁。

---

## 2. 冻结 SHA 溯源（已核验）

| 核验项 | 结果 | 命令/证据 |
|---|---|---|
| HEAD | `6d7bebff2cc1e2bdb1968c4c9f14950a267f1790` | `git rev-parse HEAD`（exit 0） |
| `6d7bebf` 非 docs/scripts 变更 | **NONE**（仅 `docs/`、`scripts/ga-*`、`.gitignore`） | `git diff --name-only da865c6..6d7bebf \| grep -vE '^(docs/\|scripts/ga-\|\.gitignore$)'` → 空 |
| 产品代码/部署 diff `da865c6..6d7bebf` | **空**（backend/web/deploy/compose/Makefile 均无变化） | `git diff --stat da865c6..6d7bebf -- backend web deploy docker-compose.yml Makefile` → 空 |
| 运行时 Go 代码 `a8cf1db..6d7bebf` | backend/cmd/migrations/deploy 无变化；仅 `web/public/agent-kit/*`（静态接入包）变化 | `git diff --stat a8cf1db..6d7bebf -- backend web deploy …` |
| 0001–0015 冻结 | 仅新增 0016；16 个迁移 SHA-256 与 `migration_head/migrations.golden` 一致 | `git diff --name-status a674d48..HEAD -- backend/migrations/` → `A 0016…` |
| 0016 内容 | `1e79b16b3927c73e2d80d88be52b920ba36e04abb763ccd5aded8bf9a8130ea7`，与 golden 一致 | `git show HEAD:backend/migrations/0016_p4_retention.sql \| shasum -a 256` |
| 证据运行代码 | 最终门禁证据 `commit=da865c6`；`6d7bebf` 只增加证据/脚本修复，产品代码与 `da865c6` 相同（上两行） | 各 gate `metadata.txt` |

---

## 3. 预审阻塞项关闭复核

### B1（原 P1）docker-smoke `PASS + exit=1` false PASS —— **已关闭**
- `scripts/ga-lib.sh` 的 `ga_gate_finish` 已改为 `if [[ "$rc" -ne 0 || "$GA_FAIL" -gt 0 ]]; then status="FAIL"`（`HEAD:scripts/ga-lib.sh:199-210`），rc 非零不再能写成 PASS。
- `scripts/ga-docker-smoke.sh` 已提交，EXIT trap 改为单次 `on_exit` + `cleanup_run`（`trap on_exit EXIT`，`cleanup_run` 内做零残留校验），不再由第二层 trap 覆盖。
- 证据已替换：`docs/verification/p4/20261202T090800Z-final/docker-smoke/result.txt` 为 `result=PASS exitCode=0 pass=6 fail=0 skip=0`；`checks.txt` 6/6 UP/HEALTHZ/INSTANCE/SEED/RUN/CLEANUP；`run.log` 含 `PASS 40 / FAIL 0` + 完整 smoke `PASS 53 / FAIL 0`。
- 全量扫描：所有已提交 `result.txt` 中**无** `result=PASS` 且 `exitCode!=0/fail!=0/skip!=0`；所有已提交 summary 表格中**无** `PASS | <非0>` 行。
- 唯一残留是 `metadata.txt` 的 `smokeFailLines=2`（grep 把“结果：PASS … / FAIL 0”计成 FAIL 行）——计数伪影，P3，见 §8。

### B2（原 P1）最终 SHA 证据覆盖 —— **已关闭（附说明）**
- `20261202T090800Z-final` 已归档：make-verify、integration、fresh-e2e、security、browser、load、migration-drill、docker-smoke、govulncheck、pnpm-audit（335 个已跟踪文件），均为最终代码基线。
- lead 证据：G10 恢复（`lead-integration-…/restore/`）、G11 升级/回滚/再升级（`upgrade-current/`、`rollback/`、`reupgrade/`）、G12 docker-smoke/当前栈（`docker-smoke/`、`browser-current/`）已在冻结 SHA 中，引用路径存在且与 gate 内容对应。
- G13（P2/P3 单独入口）如实标 **NOT RUN（由 G05 子套件覆盖 PASS）**，未冒充 PASS。
- 说明：`make-verify/integration/govulncheck/pnpm-audit` 在 git 中只提交了 `metadata.txt`（run.log 被 `.gitignore` 的 `*.log` 排除）；reviewer 在评审时于工作树核对了原始日志，并在冻结 SHA 独立复跑（§6），故不构成阻塞，但作为 P2 证据打包问题记录（§8）。

### B3（原 P1）备份→恢复证据 —— **功能已核验，透明度列为 P2**
- 目标 project `yaji-p4-restore-c912be`（**非** `yaji`）；元数据 `formatVersion=2`、`project=yaji`、`migrationHead=15`，含 `postgresDumpSha256`/`rustfsDataSha256`；`verify-storage.json` 已提交。
- 实测：`verify-restore`（修复后脚本）全 PASS（head drift 15→16 显式允许、works=73/versions=102/issues=2/reports=22/notifications=2/audit=2585/blobs=274/uploads=3、P3 baseline/events/daily、私有 404、bucket 匿名拒绝）；恢复实例 `smoke PASS 53 / 0`。
- 首次 restore 的**自动** verify-restore 曾因 `$applied（` 被 bash 当变量名（`set -u` unbound variable）崩溃；`a8cf1db` 已修 `${applied}`，修复后手工 verify PASS。该失败是一次性脚本 bug，**不是恢复数据完整性问题**，且未提交的 `restore.log`（gitignore）保留在工作树。
- 未提交的失败日志与 metadata 的“first verify-restore PASS”措辞未说明失败历史 → **P2 证据透明性**（§8-3），要求 G22 前补注。

### B4（原 P1）G16 `verify-install 10/0` 无证据 —— **降级为 P2（门禁判据已满足，措辞需修正）**
- G16 的通过判据是“健康、smoke、docker-smoke 通过；无公网依赖”；最终 SHA 的 `ga-docker-smoke.sh` 在独立 compose project（独立端口/卷/网络、预载镜像、无公网依赖）完成健康+seed+docker-smoke 40/0+完整 smoke 53/0+零残留，满足判据。
- 但 checklist G16 证据栏额外写 `verify-install 10/0`，全仓库无该命令的输出/证据；发行包完整 `images.tar.gz` 未在本机构建（已登记残余风险）。**该措辞必须删除或补证据**，不能作为已执行事实。
- 发行包 `install.sh/upgrade.sh/rollback.sh` 的完整演练仍是残余风险（§7），由发布构建机闭环。

### B5（原 P1）证据 Cookie 泄漏 —— **已关闭**
- `git ls-tree -r --name-only HEAD | grep -E 'cookies|login-.*json'` → **NONE**；工作树亦无。
- `.gitignore` 已加入 `docs/verification/**/cookies.*`、`login-*.json`、`state.json`。
- 复扫：全部已提交 `docs/verification` JSON 的 579 个 token/secret/cookie/authorization 类字符串字段中，**非脱敏 0 个**；无 `yaji_session=` / `#HttpOnly_…yaji_session`；`login-*.json` 的 `csrfToken` 均为 `<redacted>`。
- 说明：真实值曾存在于未提交的 `cookies.*`（已被删除/不入库），当前冻结 SHA 不含任何会话/CSRF 值。

### B6（流程）残余风险签字 / SHA 冻结 —— **SHA 已冻结；风险签字待 G22**
- `docs/ga-checklist.md` §4 三条 `OPEN-ACCEPTED` 的接受人仍为“lead（待用户确认）”；G21/G22 仍 NOT RUN，等待本次评审与 lead 汇总。
- reviewer 的 APPROVE 是 G21 的技术结论；G22 GA ACCEPTED 仍需 lead/用户完成风险接受与签字。

---

## 4. 安全评审（只读；未发现 P0/P1 产品缺陷）

- **配置弱默认/public**：public 强制强 session secret（≥32/≥10 distinct）、https origin、Secure Cookie、拒绝弱/占位值；`YAJI_ALLOW_INSECURE_PUBLIC_HTTP` 默认 false 且不放宽秘密强度；`YAJI_STRICT_SECRETS` 可收紧 intranet。`internal/config` 测试与安全门禁 `SEC-CONFIG-*` 通过。
- **会话/Cookie/CSRF**：session HttpOnly+SameSite=Lax+Secure(配置)；Cookie 认证的非安全方法做 header/cookie/DB 三方 constant-time 校验；logout 不豁免、OAuth 独立流程豁免；`auth_cookie_test`/安全门禁通过。
- **安全响应头**：Go 中间件覆盖 `/api`、`/healthz`、SPA、`/mcp`、`/oauth`、`/.well-known`；CSP（frame-ancestors none、object-src none、frame-src 仅预览 origin）、nosniff、Referrer-Policy、Permissions-Policy、public+https 才下发 HSTS；nginx 模板对静态 location 重复下发。
- **S3 私有 / 票据**：bucket 匿名 list 403/404；下载/预览票据哈希存储、短 TTL、下架/转私后立即失效；预览站独立 origin + CSP sandbox + no-referrer。
- **OAuth/MCP scope / admin 边界**：PKCE、token 只存哈希、撤销/禁用立即 401；`tools/call` 每工具 scope，admin 工具双条件（admin 角色+scope）；无 break-glass，未知管理路径 404；治理写审计。
- **限流/配额**：login/register/upload/read/mcp 令牌桶，429 `rate_limited`+Retry-After；XFF 仅在可信 CIDR 命中时采信；单实例边界已文档化。
- **SSRF/上传/日志**：gitimport host 白名单、拒绝 userinfo/`file://`、重定向受控；mirror 单 origin、不跟随非白名单重定向、不转发访客凭据；zip 100MiB/10MiB/500 文件/压缩比 200/路径穿越/符号链接校验；mirror admin token constant-time，未配置 purge 404；日志固定字段、不记 query/Cookie/Authorization/IP/UA，nginx 票据脱敏。
- **依赖**：govulncheck（Go1.27.4）代码可达漏洞 0（1 imported/19 modules 不可达）；`pnpm audit --prod` 0 已知漏洞；无 secret 入库/入证据（见 B5）。
- **已接受的残余**：CSP `'unsafe-inline'`；单实例无 HA/分布式限流；intranet 默认 dev 秘密仅告警；RFC1918 可信代理默认（不可信网段暴露 app 可伪造 XFF 绕过限流，不涉及权限）；无 WAF/恶意内容扫描；`/healthz` 对 S3/worker/mirror 故障返回 200+degraded（监控规则已明示必须判 `status!="ok"`）。

---

## 5. 迁移/备份/清理评审（只读）

- **0001–0015 冻结**：diff 仅新增 0016；16 个迁移 SHA-256 与 golden 逐行一致。
- **0016 只增/幂等**：新增 `retention_job_state`（check 约束 + 初始 4 行 insert on conflict do nothing）+ 5 个部分/表达式索引；不改旧对象；`create … if not exists`、`comment on` 可复跑；与现有清理 SQL 一一对应；单文件事务 + advisory lock + 总超时 + checksum 守卫。
- **迁移演练（最终 SHA）**：`20261202T090800Z-final/migration-drill` PASS 71/71（空库 0001→0016、0015 存量→0016、`migrate-plan` dry-run 零写、0016 注入失败整体回滚且 schema_migrations 不前进、修复后重试、幂等、6 条 EXPLAIN）。
- **备份/恢复**：备份 v2 含 PG dump、RustFS 卷 tar、metadata（head/P2/P3 计数/对象统计/镜像 digest/两项 SHA-256/停写窗口），不含秘密，目录 700/文件 600，拒绝写 Git 工作区；restore 拒绝 `yaji`/同名来源/已有容器或卷/bind/external 卷，校验摘要后恢复到空实例；恢复后 verify + smoke 通过（B3）。
- **升级/回滚**：升级 0015→0016、healthz deps ok、smoke 53/0；回滚旧镜像+旧 compose、healthz 200、smoke 53/0、DB 保持 0016；再升级 head=0016。
- **清理安全红线**：GC/orphans/cleanup 默认 dry-run、`-execute` 才删除；orphans 对“版本仍引用但 blobs 缺行”只报告 `SKIP_REFERENCED`、绝不删除；`yaji-admin cleanup` 审计默认永久、未读通知默认不删、每类独立短事务。实测 dry-run 报告 22 个缺行/6 个 ref_count 漂移/216 孤儿（可删 0），命令非零退出、未误删。
- **22 个私有历史 blobs 缺行**：确认为 **pre-P4 开发栈既有数据**（pre-P4 备份同样存在），仅影响 2 个私有历史测试作品的历史版本下载，不影响公开可分发版本对象；P4 代码/迁移未引入该缺口，orphans 命令拒绝自动删除。**判定：非 P4 新缺陷，不是 P0/P1，不阻断 GA**；但必须作为残余风险由 lead/用户接受，生产升级前必须跑 `verify-storage`，缺失时按备份/重传处理。

---

## 6. 契约冻结评审

- `contracttest` + `YAJI_ARCH_STRICT_ROUTES=1` 架构守卫 exit 0；旧字段/旧路由/旧 MCP 工具在运行时源码零出现（仅 `cmd/yaji-smoke` 负控断言与“已删除”说明文案）。
- golden：routes 112、mcp tools 75（=inventory 22+4+23+22+4）、error codes 92、config keys 70、migrations 16、migration head 16。
- `GET /api/works` 默认 24/最大 50，与 `docs/api-contract.md` §1 一致；通用 `limit 1–100` 仍是其他列表口径。
- 配置键只增不删由 `config_keys.golden` 守卫。

---

## 7. 残余风险（需 lead/接受人签字；reviewer 不代签）

来自 `docs/ga-checklist.md` §4：

| 风险 | 级别/影响 | 状态 | reviewer 说明 |
|---|---|---|---|
| 单实例、无 HA/多区域 | 实例故障即不可用 | OPEN（待签） | 已文档化；备份恢复 RTO/runbook/监控缓解 |
| 预览/下载票据 TTL 内仍可能有效 | 短窗口访问 | OPEN（待签） | 短 TTL、状态重验、下架/转私立即停止新兑换 |
| 统计 bot 过滤尽力而为 | 安装量可能被刷 | OPEN（待签） | 去重、不用于唯一排序 |
| RustFS 卷级快照绑定 Docker | 存储迁移需另案 | OPEN（待签） | 恢复演练/对象 SHA 核对 |
| OIDC/真实 LDAP/外部审批未现场验收 | 部署需现场配置 | OPEN（待签） | 默认关闭、真实错误 |
| 浏览器矩阵未完全交叉 | 个别组合未验 | OPEN（待签） | 36 图覆盖主要组合；缺口已记录 |
| **22 个私有历史 blobs 缺行** | 私有测试版本下载可能 404；不影响公开可分发版本 | **OPEN-ACCEPTED（lead 待用户确认）** | 非 P4 新缺陷；见 §5；生产升级必须 verify-storage |
| **完整 `images.tar.gz` 未本机构建** | 发行包只做 layout-only + 预载镜像演练 | **OPEN-ACCEPTED（lead 待用户确认）** | 发布构建机必须实跑完整包并归档 SHA256SUMS |
| **本机 app 镜像 user-env 运行时替代 alpine** | 与发行默认运行时不同，二进制/vendor/Go1.27.4 相同 | **OPEN-ACCEPTED（lead 待用户确认）** | 发布构建机用默认 Alpine 重建并跑 docker-smoke |

**reviewer 判断：** 上述 OPEN 项均为 GA 已知边界或部署侧责任，无“未接受的高危安全/数据完整性缺口”；三条 OPEN-ACCEPTED 的接受人尚未最终签字，是 G22 的前置条件，不是 G21（本评审）的代码阻塞。

---

## 8. P2/P3 建议（不阻断 APPROVE；G22 前修正或由 lead 明确接受）

| 级别 | 项 | 位置/说明 | 建议 |
|---|---|---|---|
| P2-1 | G16 `verify-install 10/0` 无证据 | `docs/ga-checklist.md` G16 行；全仓库无 verify-install 输出 | 删除该措辞或补归档；G16 实质判据由最终 SHA 隔离 docker-smoke 覆盖；发行包安装演练保留为残余风险 |
| P2-2 | `ga-evidence.md` 仍写“最终代码 SHA=da865c6”“未提交 QA 脚本请 lead 提交” | `docs/ga-evidence.md:5,72,76-78`；实际 `6d7bebf` 已提交 | 改为“签字 SHA=6d7bebf；产品代码=da865c6；QA 脚本/证据已在 6d7bebf 提交” |
| P2-3 | 恢复证据未记录首次自动 verify 失败 | `lead-integration-…/restore/metadata.txt` 写“first verify-restore PASS”；失败日志被 gitignore | 补注“自动 verify 曾因 `${applied}` 脚本 bug 失败（a8cf1db 已修），修复后手工 verify PASS”；或归档脱敏失败日志 |
| P2-4 | P4 证据 run.log 未入库，与证据结构声明不符 | `.gitignore` `*.log`；final-run 已跟踪 335 文件中 log=0；`ga-evidence.md:7` 称含 run.log | 二选一：提交脱敏后的关键日志，或更新证据结构说明“原始日志保留在验收主机、仓库只存 checks/result/metadata” |
| P2-5 | 回滚 runbook 与实测不一致 | `docs/upgrade-rollback.md:9,57` 称旧二进制遇更高 DB head 会拒绝；实测 P3 旧镜像在 head=16 正常启动（0016 只增） | 区分“P3 旧镜像无 head 守卫、依赖只增迁移”与“P4+ 迁移器拒绝未知版本” |
| P2-6 | 分页口径文档不一致 | `docs/compatibility-policy.md:26` 1–100/默认 20 vs `docs/api-contract.md` 发现流 24/50（实现一致） | 在 compatibility-policy 注明端点可声明更严上限，以 api-contract 为准 |
| P2-7 | 容量文档仍未落实测 | `docs/capacity.md:76-81` 仍是未勾选“待补实测”，未写硬件/上限 | 把 G08 的硬件（10CPU/16GiB、单实例本机）、阈值/实测 p95 填入，注明非生产容量承诺 |
| P2-8 | 浏览器视口不一致 | checklist §2 写 320×720；实际/证据为 320×640 | 统一为 320×640 或补 720 实测 |
| P2-9 | 两份文档 gate 编号不一致 | `ga-evidence.md` G10=恢复/G11=升级/G12=docker-smoke；`ga-checklist.md` G12=恢复/G16=全新部署/G17=升级/G18=回滚 | 统一编号或加映射表，避免签字歧义 |
| P2-10 | checklist 仍按产品 SHA da865c6 标注 | G01–G20 证据列写 da865c6 | 标注“产品代码 da865c6 / 证据与脚本提交 6d7bebf”；G21 指向本文件 |
| P3-1 | security checks 100 行 vs result pass=99 | `ISO-STACK-CLEANUP` 在 result 落盘后由 trap 追加 | 清理检查前移或 result 后补汇总 |
| P3-2 | docker-smoke `smokeFailLines=2` 计数伪影 | grep `FAIL ` 命中“结果：PASS … / FAIL 0” | 改为 `^FAIL` 或直接用结果计数 |
| P3-3 | docker-smoke `imageNote` 不准确 | 写“bac6966..da865c6 无 backend/deploy 变更”，但 a8cf1db 改过 `backend/Dockerfile`；镜像构建于最终提交前 | 改为“运行时源码等价于 3b2c636；Dockerfile 变更仅构建期”或最终 SHA 重建镜像 |
| P3-4 | `summary.md` 残留“未提交”字样 | final-run summary 顶部仍写“未提交：ga-docker-smoke.sh…” | 更新为已提交，避免与冻结 SHA 矛盾 |

---

## 9. 我实际运行的命令与退出码（最终 SHA `6d7bebf`）

| 命令 | 退出码 | 结果摘要 |
|---|---|---|
| `git rev-parse HEAD` / `git log --oneline -2` / `git status --short` | 0 | HEAD=6d7bebf；工作树仅 reviewer 的 `docs/review/` 文件 |
| `git diff --name-only da865c6..6d7bebf \| grep -vE '^(docs/\|scripts/ga-\|\.gitignore$)'` | 0 | **空**（仅 docs/scripts/.gitignore） |
| `git diff --stat da865c6..6d7bebf -- backend web deploy docker-compose.yml Makefile` | 0 | **空**（产品代码无变更） |
| `git diff --name-status a674d48..HEAD -- backend/migrations/` | 0 | 仅 `A 0016_p4_retention.sql` |
| `git show HEAD:backend/migrations/0016_p4_retention.sql \| shasum -a 256` | 0 | `1e79b16b3927…`（与 golden 一致） |
| `PATH=/tmp/go1.27.4/bin:$PATH make verify` | **0** | gofmt/vet/build/short tests/架构 strict/Web typecheck+155 tests+build 全绿 |
| `cd backend && YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1` | **0** | ok |
| `cd backend && go test ./internal/contracttest -count=1` | **0** | ok |
| `cd backend && PATH=/tmp/go1.27.4/bin:$PATH /tmp/p4-bin/govulncheck ./...` | **0** | `No vulnerabilities found`；代码可达 0（1 imported/19 modules 不可达） |
| `cd web && pnpm audit --prod` | **0** | `No known vulnerabilities found` |
| `make p4-release-verify` | **0** | compose 渲染/脚本语法/release-build 入口 PASS |
| `make release-verify PACKAGE=dist/yaji-release-0.1.0-p4test-a-arm64`（更早于 da865c6 运行；release 脚本未变） | **0** | SHA256SUMS/白名单/镜像清单/compose PASS |
| `git ls-tree -r --name-only HEAD \| grep -E 'cookies\|login-.*json'` | 0 | **NONE**（无 Cookie/Bearer 文件） |
| 已提交证据 JSON token 字段复扫（python，递归 579 个字段） | 0 | 非脱敏 **0**；无 `yaji_session` / cookie jar |
| 全量已提交 `result.txt`/summary 扫描 `PASS+非0 exit/fail/skip`、`PASS \| 非0` | 0 | **无** false PASS；无 SKIP 冒充 PASS |
| 只读证据核验（read/cat/grep/find/python3；`docker ps`/`docker image inspect`/`docker volume ls` 只读） | 0 | 见 §3–§6；p4/it 容器/卷/网络零残留 |
| 截图抽查 `read_image`（320-dark-en 发现、1440-light-zh 管理、390-dark-en 预览） | 0 | 与断言一致；预览为空态（覆盖说明见 ga-evidence） |

**未重跑：**
- `YAJI_TEST_ISOLATION=1 bash scripts/test-integration.sh`：该脚本会写入 `docs/verification/p1-remediation/integration-runs/<runId>/`，在冻结 SHA 上制造新证据目录会违反“只写 docs/review”与“冻结 SHA 不被污染”；且已归档 `integration-runs/final-da865c6/`（`metadata commit=da865c6`、`testExit=0`、`cleanupFailures=0`、`result=PASS`、Q-01 PASS、日志检查 PASS=1272/SKIP=3/FAIL=0），而 `6d7bebf` 相对 `da865c6` 的产品代码 diff 为空，故直接采用该证据并复核原始日志。
- 任何对 project `yaji` 的迁移/清理/恢复/压测；任何修改非 `docs/review/` 文件的命令。
- 发行包完整 `images.tar.gz` 构建/安装（环境限制已登记 OPEN-ACCEPTED，未在本机执行）。

---

## 10. 复跑命令（供 lead/后续审计）

```bash
export PATH=/tmp/go1.27.4/bin:$PATH

make verify
cd backend && YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1
cd backend && go test ./internal/contracttest -count=1
cd backend && /tmp/p4-bin/govulncheck ./...
cd web && pnpm audit --prod
make p4-release-verify

# 关键负控：确认不再出现 PASS+非零退出 / Cookie
git ls-tree -r --name-only HEAD | grep -E 'cookies|login-.*json'   # 期望 NONE
for f in $(git ls-files 'docs/verification/**/result.txt'); do
  git show HEAD:$f | grep -E '^result=PASS$' && git show HEAD:$f | grep -E '^exitCode=(?!0)' ;
done

# 真实隔离门禁（会写 docs/verification/...，需在非冻结工作树或指定 RUN_ID 执行）
YAJI_TEST_ISOLATION=1 YAJI_TEST_RUN_ID=<UTC> bash scripts/test-integration.sh
GA_RUN_ID=<UTC>-qa bash scripts/ga-fresh-e2e.sh
GA_RUN_ID=<UTC>-qa bash scripts/ga-security.sh
GA_RUN_ID=<UTC>-qa bash scripts/ga-load.sh
GA_RUN_ID=<UTC>-qa bash scripts/ga-browser.sh
GA_RUN_ID=<UTC>-qa bash scripts/ga-docker-smoke.sh
YAJI_P4_EVIDENCE_ROOT=$(pwd)/docs/verification/p4/<run> YAJI_P4_RUN_ID=migration-drill bash scripts/migration-drill.sh

# 备份恢复（全新 project，禁止 project yaji）
bash scripts/backup.sh --env <isolated.env> --out <外部目录> --project yaji-p4-bak-<hex>
bash scripts/restore.sh --env <restore.env> --backup <目录> --project yaji-p4-restore-<hex>
bash scripts/verify-restore.sh --env <restore.env> --backup <目录> --project yaji-p4-restore-<hex>
```

---

## 11. 结论

**APPROVE（`6d7bebf`）**：GA 门禁在最终 SHA 上有真实、可复核的证据；无 P0/P1 产品安全/迁移/恢复缺陷；docker-smoke false PASS、证据 Cookie、最终 SHA 覆盖、恢复证据等预审阻塞项已关闭。剩余 P2/P3 为文档/证据打包瑕疵，建议在 G22 前修正或由 lead 明确接受；三条 OPEN-ACCEPTED 及其它残余风险必须由 lead/用户签字接受后，才可将 `docs/ga-checklist.md` 置为 GA ACCEPTED。
