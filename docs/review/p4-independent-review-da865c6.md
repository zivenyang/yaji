# 雅集 P4 GA · 独立评审报告（草案）

**评审人：** agent-6（独立只读 reviewer）
**评审时间：** 2026-12-02T17:17+08:00（UTC 09:17）
**评审对象：** 工作树 `.agents/worktrees/p4-ga`，分支 `p4-ga`，`HEAD=da865c664306fa593a6cef300a9492fa485730a0`（评审时工作树 dirty=16；证据目录与部分脚本修复未提交）
**基线：** `main@6ebd651`；工作树起点 `a674d48`（仅交接文档）
**结论：** **REJECT（暂定）** —— 未发现产品代码的 P0/P1 安全/迁移/恢复缺陷；阻塞项集中在**最终 SHA 证据真实性、证据冻结与残余风险签字**。最终 SHA 变化（lead 提交证据/修复）后必须重新评审签字。

> 评审快照说明：评审期间 QA/lead 正在同一工作树持续补跑最终 SHA 证据（17:11–17:17 有新 gate 结果写入）。本报告记录 17:17 时点的状态；任何后续变化需重新核对。
> 只读约束：本评审未修改生产代码/迁移/脚本/部署，除本文件外未写任何文件；未对运行中的 compose 项目 `yaji` 执行迁移/清理/恢复/压测；未打印/提交 secret/Cookie/Bearer 值。

---

## 1. 结论与阻塞项（必须先关闭）

### B1（P1，假 PASS 证据）最终 SHA 的 GA 结果汇总仍含 `PASS + exit=1` 行
- 证据：`docs/verification/p4/20261202T090800Z-final/summary.md` 当前含 3 条 docker-smoke 行，其中第 1 行为
  `docker-smoke | PASS | 1 | ...`；这是**不可能**由正常结果逻辑产生的组合。
- 根因（已确认，且在最终 SHA 中仍存在）：`HEAD:scripts/ga-lib.sh` 的 `ga_gate_finish` 只根据 `GA_FAIL` 决定 status，**忽略传入的 rc**：
  ```sh
  if [[ -z "$status" ]]; then
    if [[ "$GA_FAIL" -gt 0 ]]; then status="FAIL"; else status="PASS"; fi
  fi
  ```
  当 trap 以 `ga_gate_finish "$rc" ""` 收尾且 `rc!=0`、但断言均 PASS 时，会写出 `result=PASS / exitCode=1`。
- 工作树已有修复（未提交）：`scripts/ga-lib.sh` 改为 `if [[ "$rc" -ne 0 || "$GA_FAIL" -gt 0 ]]`；该修复尚未进入任何 commit。
- 另：`scripts/ga-docker-smoke.sh` 仍为 **untracked**；`scripts/ga-load.py` 有未提交修复（并发 publish 标题毫秒碰撞导致偶发 409）。
- **必须：** 提交修复 + 重跑 docker-smoke（及受影响的 load/browser 等）→ 重新生成干净 summary（不保留 false PASS 行，失败历史可另存 `*failures*` 或在备注中说明，但不能留在权威 summary 的 PASS 行中）。

### B2（P1，最终 SHA 证据覆盖）checklist 声称 da865c6 全门禁 PASS，但评审快照时只有部分 gate 在最终 SHA 重跑
- `docs/ga-checklist.md`（未提交修改）把 G01–G20 全部标为 **PASS（da865c6）**；但：
  - `docs/ga-evidence.md`（未提交）仍写**权威批次 = round2 @ 3b2c636 + 未提交 migrate 测试修复**，并仍把 G10/G11/G12 标为 NOT RUN；
  - `docs/verification/p4/20261202T090800Z-final/` 在 17:17 时点已有 make-verify/integration/fresh-e2e/security/browser/load/docker-smoke/govulncheck/pnpm-audit 的最终 SHA 结果（commit 均为 da865c6，`make verify`、integration、fresh-e2e 43/43、security 99/99、browser 301、load 重跑 11/11 均为 PASS）；
  - 但 migration-drill、restore、deploy-fresh/upgrade/rollback **尚未**在最终 SHA 归档；G09/G10/G11 依赖 data-ops-live2（0016 未提交时运行），G12/G16/G17/G18 依赖 lead-integration（3b2c636 时点）。
- 规则冲突：`docs/compatibility-policy.md` §1.6 与 `docs/ga-checklist.md` 明示「旧 PASS 不可替代最终 SHA 证据」。**必须**：或在最终 SHA 重跑/归档全部 gate；或由 lead 在 `ga-evidence.md` 中逐 gate 说明“运行时 delta 为零”的代码证据（如 `git diff 3b2c636..da865c6 -- backend/internal backend/cmd backend/migrations`）并让 reviewer 明确接受该 delta，不能只改 checklist 状态。

### B3（P1，证据真实性）备份恢复证据：自动 verify-restore 曾失败，但 metadata 写成 PASS/exit 0
- `docs/verification/p4/lead-integration-20261202T085019Z/restore/restore.log` 末尾：
  - `WARN migration_head appliedHead=16 与备份 15 不同（显式允许 drift）`
  - `scripts/verify-restore.sh: line 168: applied�: unbound variable`
  - `恢复后自动核对失败：恢复实例保留现场...`
- 同目录 `metadata.txt` 却写：`verify=first verify-restore PASS (...)`、`exitCode=0`。
- 事实链：首次 restore 的自动核对因 `$applied（` 被 bash 解析成含中文的变量名而崩溃（`set -u`）；随后 `a8cf1db` 修复为 `${applied}`；手工 `verify-restore.log`（同一恢复实例）全 PASS；`smoke.log` 为 `PASS 53 / FAIL 0`。目标 project 为 `yaji-p4-restore-c912be`（非 `yaji`），恢复后自动迁移 head 15→16。
- **必须：** 在最终 SHA 用修复后脚本做一次**干净的** restore → 自动 verify-restore → smoke 全链路，记录真实退出码；或至少把 auto-verify 失败、修复、手工 PASS 的时序在 metadata/ga-evidence 中如实写清，删除“first PASS/exit 0”这种与日志矛盾的表述。

### B4（P1，无证据的 PASS）G16 “全新 compose 部署 + verify-install 10/0”没有对应证据
- `docs/ga-checklist.md` G16 标 PASS 并写 `verify-install 10/0`；但全仓库 `docs/verification/` 中**没有任何 `verify-install` 输出**，也没有 `deploy-fresh/` 证据目录；round2 summary 明写 compose 部署/升级/回滚、docker-smoke 为 NOT RUN。
- `docs/upgrade-deploy.md` §7 自认：本轮隔离演练用同一镜像不同 tag 模拟新旧版本；完整 `images.tar.gz` 未在本机构建。
- **必须：** 要么在隔离 project 用发行包跑 `install.sh` + `verify-install.sh`（10 项，0 SKIP）并归档；要么把 G16 改为 NOT RUN/BLOCKED 并把“未验证跨真实旧包安装/升级”列为明确残余风险，不能以 docker-smoke 的隔离 dev-compose 启动冒充 verify-install 10/0。

### B5（P1，证据含 Cookie）证据目录中 `cookies.*` 保存了**未脱敏的 yaji_session / yaji_csrf 值**
- 文件（同名共 3 个 run，均未提交但计划入库）：
  - `docs/verification/p4/20261202T090800Z-final/fresh-e2e/artifacts/cookies.{admin,linjian,mingjing}`
  - `.../20261202T085000Z-round2/...`、`.../20261202T084800Z-fresh/...`、`.../20261202T082600Z-baseline/...`
- 每文件含 `yaji_csrf` 与 `yaji_session` 各一个 43 字符原值；`ga_redact_gate_dir` 仅处理 `*.log/*.txt/*.md/*.json/*.html`，**扩展名为空的 cookie jar 被跳过**；`ga_secret_leak_audit` 只扫运行时 secret（DB/S3/session secret），不识别 session cookie。
- 这些是隔离栈一次性会话（栈已销毁，令牌失效），但违反「证据不保存 Cookie/Bearer/密码」的 GA 规则；一旦 commit 将永久留在 git 历史。
- **必须：** 删除或改写这些 cookie 文件（保留文件名/长度/哈希摘要即可）；把脱敏与泄漏审计扩展到无扩展名文件与 `yaji_session/yaji_csrf` 形态；重跑泄漏审计后再入库。`login-*.json` 的 csrfToken 已正确脱敏为 `<redacted>`，无需处理。

### B6（流程）残余风险接受人未签 + 最终签字 SHA 未冻结
- `docs/ga-checklist.md` §4 三条 `OPEN-ACCEPTED`（22 个私有历史 blobs 缺行、完整 `images.tar.gz` 未本机构建、user-env 运行时替代）接受人仍是「lead（待用户确认）」；G21/G22 为 NOT RUN。
- 评审时工作树 dirty=16、HEAD=da865c6，但证据/修复未提交；提交后 SHA 必然变化。
- **必须：** 用户/接受人明确签字接受三条残余风险；lead 冻结最终 SHA（包含全部证据与脚本修复）；reviewer 在新 SHA 重新核对并签字。

---

## 2. 已核验通过项（评审时点）

| 项 | 结果 | 证据/命令 |
|---|---|---|
| 0001–0015 冻结 | **PASS**：`git diff --name-status a674d48..HEAD -- backend/migrations/` 仅 `A 0016_p4_retention.sql`；16 个文件 SHA-256 与 `migrations.golden` 逐行一致（0016=`1e79b16b…`） | 实际命令，见 §7 |
| 迁移 head | **PASS**：`migration_head.golden=16`；drill 记录 0016 sha256=`1e79b16b…`，与 HEAD 文件一致（虽 drill 元数据 commit 早于 0016 提交，见 §4.7） | `docs/verification/p4/data-ops-live2/migration/run.log` |
| 基础质量 | **PASS**：`make verify` exit 0（gofmt/vet/build、Go 短测、架构 strict、Web typecheck、155 前端测试、vite build） | 本评审实际运行 |
| 架构守卫/strict routes | **PASS**：exit 0 | 本评审实际运行 |
| 契约 golden | **PASS**：exit 0；routes golden 112 行、mcp tools golden 75 行（与 inventory 的 22+4+23+22+4 一致）、error codes 92 行 | 本评审实际运行 |
| 依赖扫描 | **PASS**：govulncheck（Go1.27.4）exit 0，代码可达 0（1 imported/19 modules 不可达）；`pnpm audit --prod` exit 0，无已知漏洞 | 本评审实际运行 + 最终 SHA 证据 |
| 发行包静态门禁 | **PASS**：`make p4-release-verify` exit 0；`make release-verify PACKAGE=dist/yaji-release-0.1.0-p4test-a-arm64` exit 0（SHA256SUMS/白名单/镜像清单/compose 渲染） | 本评审实际运行 |
| 最终 SHA 隔离集成 | **PASS**：`docs/verification/p1-remediation/integration-runs/final-da865c6/metadata.txt` commit=da865c6、`testExit=0`、`cleanupFailures=0`；run.log 末尾 `Q-01 门禁通过`，日志检查 PASS=1272/SKIP=3/FAIL=0 | 未重跑（原因见 §6），核对原始日志 |
| 最终 SHA fresh-e2e/security/browser | **PASS**：fresh 43/43；security 99/99；browser 301 断言、36 截图、CSP/console=0 | `20261202T090800Z-final/{fresh-e2e,security,browser}/` |
| 最终 SHA load | **PASS（重跑）**：首跑 publish 1/56 请求 409（并发标题毫秒碰撞，errRate 1.79%→FAIL），重跑 11/11、错误率 0；`ga-load.py` 已加随机后缀修复（未提交） | `.../load/result.txt`（PASS）+ summary 保留 FAIL 行 |
| 安全代码面（抽样） | **未发现 P0/P1**：见 §5 | 代码+测试+security gate |
| 迁移/备份代码面（抽样） | **未发现 P0/P1**：见 §6 | 代码+drill+restore 证据 |
| 契约冻结 | **PASS**：运行时源码旧字段/旧路由/旧 MCP 名零出现（仅负控断言与“已删除”说明文案）；`GET /api/works` 默认 24、最大 50，与 `docs/api-contract.md` §1 一致 | grep + 代码 + contracttest |

---

## 3. 证据真实性/一致性核验（逐项）

### 3.1 最终 run（`20261202T090800Z-final`）
- 结论：**当时正在补跑中**。17:17 快照已完成的 gate 均 `commit=da865c6`，计数一致（例外见下）；但 `summary.md` 混杂历史失败行，且 restore/deploy/migration-drill 不在该 run。
- `docker-smoke`：`result.txt` PASS/exit 0/pass 6；run.log 显示 `PASS 40 / FAIL 0` + 完整 smoke `PASS 53 / FAIL 0`。**但** summary 含 false PASS 行（B1），且 `metadata.txt` 的 `smokeFailLines=2` 是 grep `FAIL ` 误配「结果：PASS 53 / FAIL 0」的计数伪影（非真实失败），建议修正统计口径。
- `security`：checks.txt 有 **100 行 PASS**，`result.txt` 写 `pass=99`。原因是 `ISO-STACK-CLEANUP` 在 `== RESULT ... ==` 之后、由 trap 清理时写入 checks.txt（result 先落盘）。不影响“无失败”，但属于证据自洽缺陷（P3），应把清理检查前移或 result 后补汇总。
- `browser`：301 断言与 36 截图；截图像素核验为 1440×900×14、390×844×14、320×640×8，与断言矩阵一致；抽查 320-dark-en 发现页（英文/暗色/无横向溢出）、1440-light-zh 管理后台、390-dark-en 预览页（如实显示“no preview entry”空态）均与断言相符。预览截图是空态而非内容渲染（真实票据 200 + CSP sandbox 由独立断言覆盖），属覆盖缺口而非假成功。
- `load`：首跑 FAIL（publish 1 次非 2xx）、重跑 PASS；summary 同时保留 FAIL 与 PASS 行（保留失败历史是诚实的，但权威结论行需唯一/可判定）。
- `make-verify`/`integration`：只有 metadata.txt + run.log，无 `result.txt`/`checks.txt`（非 ga-lib 生成）；run-level `env.txt.tmp` 残留、无 `env.txt`。建议补齐统一结构或注明“手工记录”。

### 3.2 round2（`20261202T085000Z-round2`）
- summary 明确写 `HEAD=3b2c636` + 未提交 migrate 修复；fresh 43/43、security 99/99、integration-round2b 637 tests、migration-drill 71/71、load 17/17、browser 301、govulncheck/pnpm PASS。
- `integration/result.txt` 为 `FAIL`（首次尝试），`integration-round2b/` 为 PASS——保留失败结果、未删除，属正确做法。
- 该批次不是最终 SHA；checklist 不能直接用它支撑 da865c6 的 PASS（B2）。

### 3.3 备份→恢复证据（`lead-integration-.../restore/`）
- 目标 project：`yaji-p4-restore-c912be`（**不是** `yaji`）；`restore.log` 显示“卷校验通过”“备份摘要校验通过”、创建空 PG、`pg_restore --clean --if-exists --no-owner --no-acl`、RustFS 卷解包、健康等待。
- 备份：`~/yaji-backups/p4-preupgrade-v2-20261202T085831Z`，`formatVersion=2`、`project=yaji`、`migrationHead=15`、含 `postgresDumpSha256`/`rustfsDataSha256`，权限 700（目录）/600（文件），不在 Git 工作区。
- 手工 `verify-restore.log`：健康、head drift（显式允许）、对象 10 版本/37 对象、works=73/versions=102/issues=2/reports=22/notifications=2/audit=2585/blobs=274/uploads=3、P3 baseline=72/events≥5/daily≥33、私有作品匿名 404、bucket 匿名拒绝，全 PASS。
- 恢复后 `smoke.log`：PASS 53 / FAIL 0。
- 问题：自动核对崩溃 + metadata 矛盾（B3）；`verify-storage` 只覆盖 10/102 版本（WARN），已知 22 个缺 blobs 行可能不在抽样内，`verify-restore` 的 `object_sha256` PASS 不能解释为“22 个缺口已验证通过”（文档已把它列为残余风险，但证据日志应避免误导）。

### 3.4 升级/回滚证据（`lead-integration-.../{upgrade-current,rollback,reupgrade}`）
- upgrade：新镜像 `sha256:64102ea…`/`4c11ea0…`，DB head 16，healthz `status=ok`（deps database/objectStorage/migrations ok，mirror unconfigured），smoke 53/0。
- rollback：旧镜像 `sha256:df69a46…`/`50d7db4…`，healthz HTTP 200、analytics ok，smoke 53/0，DB 保持 head 16。
- 观察：旧镜像 healthz 为 P3 形态（无 `dependencies`，`instance=yaji-docker`），说明**旧二进制并未拒绝 head=16**；这与 `docs/upgrade-rollback.md` §1/§4.1「数据库 head 高于二进制支持版本时拒绝运行」的描述不符（0016 只增、旧代码忽略是实际安全原因）。属 P2 文档/期望错误，见 §8。
- upgrade/rollback 均在 dev 栈（project `yaji`）执行，不是发行包 `install.sh/upgrade.sh/rollback.sh` 全链路；`docs/upgrade-deploy.md` §7 已自认 tag 模拟，需在 GA 风险中保持醒目。

### 3.5 其他 run
- `20261202T082600Z-baseline`、`20261202T084800Z-fresh`：早期 run，含失败/调试记录，未冒充最终证据；其中同样存在 `cookies.*`（B5）。
- `data-ops-live2`：drill PASS 71/71（空库→head、0015→head、dry-run 零写、0016 注入失败整体回滚且 schema_migrations 不前进、修复后重试、幂等、6 条 EXPLAIN）。但 `metadata.txt` 的 `gitCommit=c2b918d` 时 0016 尚不存在（`git show c2b918d:backend/migrations/0016...` 为空），README 写“执行时 HEAD a674d48”，两处与 run.log 记录的 0016 sha256=`1e79b16b…` 不一致——**内容**与最终一致，**元数据**失真（P3，建议补存 drill 时 0016 的 sha256 断言并修正 commit 说明）。

---

## 4. 安全评审（只读）

结论：**未发现 P0/P1 产品安全缺陷**；发现项均为已在文档登记的残余风险或 P2/P3 改进。

- **弱默认/public 模式**：`config.go` 对 public 强制强 session secret（≥32/≥10 distinct）、https origin、Secure Cookie、拒绝已知弱 secret/占位值；`YAJI_STRICT_SECRETS` 可收紧 intranet；危险开关 `YAJI_ALLOW_INSECURE_PUBLIC_HTTP` 默认 false 且不放宽秘密强度。测试 `TestPublicModeRejectsWeakSecurity` 等通过。
- **Cookie/CSRF**：session HttpOnly+SameSite=Lax+Secure(配置)；CSRF Cookie 可读；Cookie 认证的非安全方法做 header/cookie/DB 三方 **constant-time** 比对；logout 不豁免；OAuth 路径独立流程豁免。`TestAccessLogRedaction`、`auth_cookie_test` 通过。
- **CSP/HSTS/nosniff/Referrer/Permissions**：Go 中间件覆盖 `/api`、`/healthz`、SPA、`/mcp`、`/oauth`、`/.well-known`；HSTS 仅 public+https；nginx 模板对静态 location 重复下发（release-ops 已落地）。
- **S3 私有**：security gate `SEC-S3-PRIVATE` 匿名 list 403/404；代码不生成公开 URL。
- **mirror token**：未配置 `YAJI_MIRROR_ADMIN_TOKEN` → purge 404（不暴露管理面）；错误 token → 401；正确比较为 `subtle.ConstantTimeCompare`。
- **OAuth/MCP scope**：tools/call 每工具校验 scope；admin 工具要求 `IsAdmin()+ScopeAdmin`；缺 scope 返回 `insufficient_scope`（security gate + 单测覆盖）。
- **admin 边界**：`TestNoBreakGlassAdminRoutes`/`TestAdminEndpointsRequireAuth`/`TestAPIMethodNotAllowed`；治理动作写审计；管理员不能改作者可见性（gate `SEC-ADMIN-CANNOT-EDIT`）。
- **限流/配额**：login/register/upload/read/mcp 进程内令牌桶；429 + `rate_limited` + Retry-After；trusted proxy 仅在 `RemoteAddr` 命中 CIDR 时解析 XFF（防伪造 IP 绕过限流）；单实例边界已文档化。security gate 实测登录 429。
- **SSRF/重定向**：gitimport 单 host 白名单、拒绝 userinfo、`AllowInsecure=false` 默认、`file://` 拒绝；mirror 单一 origin、不跟随非白名单重定向、不转发访客 Cookie/Authorization；gate 实测云元数据地址/file:// 被拒。
- **zip bomb/路径**：`artifacts.DefaultLimits` 100MiB 包/10MiB 单文件/500 文件/100MiB 展开/路径长度/压缩比 200；符号链接/重复路径/穿越拒绝；单测 `zipboundary` 通过。
- **日志脱敏**：访问日志固定字段，不记 query/Cookie/Authorization/IP/UA；nginx 票据脱敏 map；gate `SEC-LOG-REDACTION` + `SEC-LEAK` 通过。
- **依赖**：见 §2（govulncheck 0 可达、pnpm 0）。
- **已知残余（需接受）**：CSP `'unsafe-inline'`；单实例无分布式限流/HA；intranet 默认 dev 秘密仅告警；`TRUSTED_PROXY_CIDRS` 默认含 RFC1918（若 app 端口暴露给不可信内网可伪造 XFF 绕过限流，不涉及权限）；无 WAF/恶意内容扫描；健康检查对 S3/worker/mirror 故障返回 200+degraded（监控必须判 `status!="ok"` 或 `dependencies.*.ok=false`，否则会“绿着坏”）。

---

## 5. 迁移/备份评审（只读）

- **0001–0015**：diff 仅新增 0016；16 个文件 SHA-256 与 `backend/internal/contracttest/testdata/migrations.golden` 完全一致。**PASS**。
- **0016**：只新增 `retention_job_state` + 5 个索引，`create table/index if not exists`、`insert ... on conflict do nothing`、`comment on`，无删改旧对象；索引与现有清理 SQL 一一对应；单文件事务由迁移器保证。**PASS（代码审阅）**。
- **迁移器**：固定 key advisory lock、总超时、按文件事务、checksum 回填/拒绝改写历史、`migrate-plan` 只读 dry-run、未知/未来版本拒绝（`internal/db/migrate.go:195`）；integration tests `TestMigrateEmptyAndPlanReadOnly`/`From0015AndFailureRollback`/`RejectsRewrittenHistory` 在最终 SHA 的隔离集成中执行通过。**PASS**。
- **drill**：71/71，覆盖空库/存量/dry-run 零写/失败回滚/重试/幂等/EXPLAIN；0016 内容 sha256 与 HEAD 一致。**PASS（内容层面）**；元数据 commit 失真见 §3.5。
- **备份 v2**：PG `pg_dump -Fc` + RustFS 卷 tar + metadata v2（head/P2/P3 计数/对象统计/镜像 digest/两项 SHA-256/停写窗口），不含秘密，权限 700/600，拒绝写入 Git 工作区。**PASS（代码+元数据）**。
- **恢复**：拒绝 `--project yaji`、与备份来源同名、已有容器/卷、bind mount/external 卷；校验 metadata 摘要；`pg_restore --clean` 到空实例；自动 verify-restore；恢复实例 smoke 通过。**PASS（安全控制）**，但证据时序问题=B3。
- **回滚**：旧镜像 + 旧 compose 启动，healthz 200、smoke 53/0、DB 保持 0016；符合「迁移只增、旧二进制可运行」的设计，但与 runbook 的“拒绝更高 head”表述冲突（P2，见 §8）。
- **清理安全边界**：`yaji-gc-blobs` 三类模式默认 dry-run、`-execute` 才删除、`older-than<1h` 需 `-force`；orphans 对“版本仍引用但 blobs 缺行”只报告 `SKIP_REFERENCED`、绝不删除；`yaji-admin cleanup` 每类独立短事务、审计默认永久、未读通知默认不删。实测 dry-run 报告 22 个缺行/6 个 ref_count 漂移/216 孤儿（可删 0），命令非零退出——**未误删**。**PASS（安全红线）**。

---

## 6. 契约冻结评审

- contracttest + strict routes exit 0；旧字段 `recommendedVersionId/visibleVersionId/packageSha256/packageFilename/packageContentType/storagePrefix/feedbackSubmitted`、旧路由 `downloads/by-id`/`admin/quality`/`me/feedback`、旧 MCP 工具名在**运行时源码**零出现（仅 `cmd/yaji-smoke` 负控断言与“已删除”说明文案）。
- `docs/api-contract.md` §1 写明 `GET /api/works` 默认 24/最大 50；代码 `works_handlers.go:48` `QueryInt(r,"limit",24,1,50)` 一致；通用 `limit 1–100` 语义保留给其他列表。**PASS**。
- `docs/compatibility-policy.md:26` 仍写泛化「limit 1–100（默认 20）」未注明端点更严上限，与 api-contract/实现的“发现流 24/50”存在文档层不一致（P2，见 §8）。
- golden：`api_routes=112`、`mcp_tools=75`（与 `p4-contract-inventory.md` 的 22+4+23+22+4 一致）、`error_codes=92`、`config_keys=70`、`migrations=16`、`migration_head=16`。**PASS**。

---

## 7. 我实际运行的命令与退出码

| 命令 | 退出码 | 结果摘要 |
|---|---|---|
| `git rev-parse HEAD` / `git log --oneline -8` / `git status --short` / `git diff --stat a674d48..HEAD` | 0 | HEAD=da865c6，dirty=16（评审时），diff 418 files |
| `git diff --name-status a674d48..HEAD -- backend/migrations/` | 0 | 仅 `A 0016_p4_retention.sql` |
| `shasum -a 256 backend/migrations/*.sql` 对比 `migrations.golden` | 0 | 16/16 一致 |
| `PATH=/tmp/go1.27.4/bin:$PATH make verify` | **0** | gofmt/vet/build/short tests/architecture/web typecheck+155 tests+build 全绿 |
| `cd backend && YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1` | **0** | ok |
| `cd backend && go test ./internal/contracttest -count=1` | **0** | ok |
| `PATH=/tmp/go1.27.4/bin:$PATH /tmp/p4-bin/govulncheck ./...` | **0** | `No vulnerabilities found`；1 imported/19 modules 不可达 |
| `cd web && pnpm audit --prod` | **0** | `No known vulnerabilities found` |
| `make p4-release-verify` | **0** | compose 渲染/脚本语法/release-build 入口 PASS |
| `make release-verify PACKAGE=dist/yaji-release-0.1.0-p4test-a-arm64` | **0** | SHA256SUMS/白名单/镜像清单/compose PASS |
| 只读证据核验（`cat`/`grep`/`find`/`python3` 读日志/JSON/截图尺寸；`docker ps`/`docker image inspect` 只读） | 0 | 见 §3–§6 |
| 截图抽查 `read_image`（320-dark-en、1440-light-zh、390-dark-en 预览） | 0 | 与断言一致；预览为空态 |

未运行（并说明原因）：
- `YAJI_TEST_ISOLATION=1 bash scripts/test-integration.sh`：该脚本会把证据写到 `docs/verification/p1-remediation/integration-runs/<runId>/`，超出本 reviewer 的「只允许写 docs/review」写边界；改为核对最终 SHA 已有的 `integration-runs/final-da865c6/`（commit 精确为 da865c6、`testExit=0`、cleanupFailures=0、Q-01 PASS）。
- 任何对 project `yaji` 的迁移/清理/恢复/压测；任何会修改生产代码/迁移/脚本/部署的命令。

---

## 8. 其他发现（P2/P3，非阻塞但 GA 前应修）

| 级别 | 项 | 位置/说明 | 建议 |
|---|---|---|---|
| P2 | 回滚 runbook 与实测行为不一致 | `docs/upgrade-rollback.md` §1/§4.1 称旧二进制遇到更高 DB head 会拒绝；实测 P3 旧镜像在 head=16 正常启动（0016 只增，旧代码忽略） | 区分“P3 旧镜像无 head 守卫、依赖只增迁移”与“P4+ 新迁移器拒绝未知版本”；修正 runbook |
| P2 | 分页契约文档不一致 | `docs/compatibility-policy.md:26`（1–100/默认20） vs `docs/api-contract.md`（发现流 24/50、代码一致） | 在 compatibility-policy 注明“端点可声明更严上限，以 api-contract 为准” |
| P2 | 容量文档未落实测 | `docs/capacity.md` §7 仍是未勾选“待补实测”，未记录实测硬件/上限；G15 却标 PASS | 把 load 证据的硬件（10CPU/16GiB、单实例本机）、场景阈值/实测 p95 填入 §1/§7，并注明非生产容量承诺 |
| P2 | 浏览器矩阵视口不一致 | checklist §2 写 320×720；实际截图 320×640（与 ga-evidence 一致） | 统一为 320×640（或补 720 实测） |
| P2 | GA checklist G21 证据文件名 | 写 `docs/review/p4-final-review-<sha>.md`，本任务要求 `p4-independent-review-<sha>.md` | 统一命名，签字时填实际文件 |
| P3 | security 结果计数不一致 | checks.txt 100 PASS vs result pass=99（cleanup 在 result 后写） | 清理检查前移或 result 汇总后写 |
| P3 | docker-smoke 计数伪影 | `smokeFailLines=2` 来自 `FAIL 0` 文本误配 | 用 `^FAIL`/结果计数替代 grep |
| P3 | final run 结构不齐 | 手工 gate 无 result/checks；`env.txt.tmp` 残留；summary 含历史失败行 | 统一 ga-lib 生成或明确标注；summary 增加“最终结论行” |
| P3 | drill 元数据 commit 失真 | `data-ops-live2/migration/metadata.txt` commit=c2b918d（0016 当时未提交）；README 又写 a674d48 | 记录运行时的 0016 sha256（已可从 run.log 证明）与真实代码状态 |
| P3 | docker-smoke 镜像 provenance 说明不准确 | `imageNote=…bac6966..da865c6 无 backend/deploy 变更`，但 a8cf1db 改了 `backend/Dockerfile`；镜像构建于 08:58Z（a8cf1db 之前） | 改成“运行时源码等价于 3b2c636；Dockerfile 变更仅构建期”，或在最终 SHA 重建镜像 |
| P3 | 预览截图覆盖缺口 | 390-dark-en 预览截图为 “no preview entry” 空态 | 保留空态截图，另补一张有内容的预览截图或文档注明 |

---

## 9. GA 前必须完成清单（给 lead）

1. **提交**（进入最终 SHA）：`scripts/ga-lib.sh` rc 修复、`scripts/ga-load.py` 并发标题修复、`scripts/ga-docker-smoke.sh`、`docs/ga-checklist.md`、`docs/ga-evidence.md`、`docs/p4-cleanup-audit.md`、`docs/implementation-readiness.md`、`docs/verification/` 证据。提交前先处理 B5 Cookie。
2. **清理证据**：删除/脱敏 `cookies.*`；扩展脱敏/泄漏审计覆盖无扩展名文件与 `yaji_session/yaji_csrf`；删除 `env.txt.tmp`；重写 `summary.md` 使每个 gate 有唯一最终结论（可另存 `failures/` 历史）。
3. **最终 SHA 重跑**：修复后重跑 docker-smoke（确认无 PASS/exit=1）与 load；补齐 migration-drill/restore/deploy（或按 B2 给出逐 gate delta 说明并请 reviewer 明确接受）。
4. **干净的恢复演练**：新 project 从 v2 备份 restore → 自动 verify-restore → smoke，保存真实退出码；metadata 如实记录 head drift 15→16 和抽样范围；如保留旧记录，改成“auto-verify 曾因脚本 bug 失败，修复后手工 PASS”。
5. **G16 闭环**：用发行包在隔离 project 跑 `install.sh --check` + `verify-install.sh`（10 项 0 SKIP）并归档；做不到则 G16=NOT RUN/BLOCKED，并写入残余风险。
6. **文档修正**：§8 的 P2（回滚 runbook、分页、capacity、浏览器视口、G21 路径）。
7. **残余风险签字**：用户/接受人确认三条 OPEN-ACCEPTED（22 blobs、images.tar.gz、user-env runtime）及其它既有残余。
8. **冻结 SHA 后通知 reviewer**：在新 SHA 重新核对后，把本文件更新为最终签字版（`p4-independent-review-<final-sha>.md`），并在 `ga-checklist.md` G21 填 APPROVE。

---

## 10. 签字

**当前状态：** NOT APPROVED（草案）。本报告不构成 GA 通过；在 B1–B6 关闭、最终 SHA 冻结并由 reviewer 复评前，不得把 `docs/ga-checklist.md` 改为 GA ACCEPTED。

| 角色 | 结论 | 最终 SHA | 时间 |
|---|---|---|---|
| 独立 reviewer（agent-6） | **REJECT（暂定）** | da865c6（dirty，待冻结） | 2026-12-02T17:17+08:00 |
| lead | 待签 | 待冻结 | — |
