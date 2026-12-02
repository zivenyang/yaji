# 雅集 P4 GA 独立评审 — 2026-12-02（UTC+08:00）

**结论：REJECT。不建议发布、不建议合并为 GA；G21 不签 APPROVE，G22 未闭环。** 迁移 0016 本身的追加性、空库/代表性存量迁移、单文件失败回滚，以及默认路径下的样本恢复和手工应用回滚，均有独立正向证据。它们不能抵消以下阻断：恢复脚本不能保证目标真是空库；安全 `public` 发行配置无法启动；正式发行脚本不能接续实际旧包格式；门禁能把跳过、降级或未核验内容写成通过。完整默认离线包仍未验证。这不是仅对 docs delta 的复签。

## 1. 范围、身份与操作边界

| 对象 | 独立查验 |
|---|---|
| 候选 `p4-ga` | `e04a594a538a77fa44b65d79732aca3ff2f0881c` |
| 运行时代码 / 主签字 | `da865c664306fa593a6cef300a9492fa485730a0` / `6d7bebff2cc1e2bdb1968c4c9f14950a267f1790`。两者产品、部署、构建文件相同，但后者修改 `ga-docker-smoke.sh`、`ga-lib.sh`、`ga-load.py` 和 `.gitignore`，不能视作相同 QA runner。`6d7bebf → e9fcbd9 → e04a594` 是文档/证据/评审变更。 |
| 合并基线 | `a674d48215554c0228923722499e235560f9759f`，P3 代码基线 `6ebd651`，head `0015`。本机主目录 `main=303f9fd`（额外独立评审交接文档）；没有合并、切换或移动其 HEAD。 |
| 迁移 | 基线到候选只新增 `0016_p4_retention.sql`；0001–0015 字节未变，16/16 校验和与 `backend/internal/contracttest/testdata/migrations.golden` 相符。0016 SHA-256 `1e79b16b3927c73e2d80d88be52b920ba36e04abb763ccd5aded8bf9a8130ea7`。 |

依据：设计 §1.6 / §7 / §8.1 P4 / §9、P4 plan / baseline / checklist / evidence、兼容性与 contract inventory、API/MCP/Registry/网页/Agent 契约、架构守卫及例外、数据生命周期/容量/恢复/升级/安全/降级/runbook，以及对应 `backend/cmd`、迁移、运维和验收脚本。六组（安全、数据/恢复、发布/运维、契约、测试真实性、GA 流程）分别阅读源码与历史原始证据；主评审复跑、复核高风险结论并裁定。历史签字是待验证声明，不是本轮输入结论。

运行使用临时 sparse clone，执行文件来自候选，`git diff HEAD` 无跟踪文件差异。GA wrapper 的 `worktreeDirtyFiles=1` 是先前集成 runner 写入临时 clone 的未跟踪证据目录，`make verify` 起点为 0；新 layout `git_dirty=1` 同因，不宣称 clean 正式包。macOS ARM64，10 CPU / 16 GiB 宿主，Docker 29.9.3 / Compose 5.7.1，Go 1.27.4，Node 24.19.0，pnpm 10.12.4，Chrome 158.0.8127.107。只用随机端口、临时独立 PG/RustFS 网络、数据库和桶，以及独立 `yaji-p4-review-natead-*` Compose 项目。有数据的隔离栈先备份并比对摘要才升级/回滚；未向现有 `yaji`、`ai-cloud` 或其卷执行写入、停止、升级、清理或重启命令。首次手工升级遇 Docker VM 文件系统只读/守护进程断线，原始失败保留；恢复可用后只重试隔离项目，未对共享项目做恢复操作。评审容器、卷、网络最终零残留；三个由 `restore.sh` 直接创建、未被 `compose down -v` 回收的评审 RustFS 卷已按精确名称确认未挂载后清理。未提交、推送或改生产代码/迁移/脚本/配置。

## 2. 门禁账本

**编号使用 `docs/ga-checklist.md`，不是 `ga-evidence.md` 的 QA 编号。** `E` = `/tmp/yaji-p4-independent-20261202.natEAd/evidence`；`R` = `independent-20261202-natEAd`；未另列时执行源码 SHA 为 `e04a594`，GA 批次 `GA_RUN_ID=R GA_OUT=E/ga`。`E` 下保留原始阶段输出及批次元数据；为本机受限临时证据，**未作为正式发布物/CI 归档**。门禁路径以 `E` 为根。GA 原生命令、退出码和计数见 `ga/<gate>/{command.txt,metadata.txt,run.log,result.txt,checks.txt}` 与 `launch/<script>/{command.txt,process.txt}`；下表计数是 PASS/FAIL/SKIP，PEND 若有另列。非 GA runner 的 checks 可能是 `run.log` 的逐行断言、JSON 或正反控阶段，不声称存在缺失的文件。

| Gate | 实际命令 / runId、退出码 | 计数与独立判定 / 日志 |
|---|---|---|
| G01 静态 | `make verify`（`yaji-p4-independent-20261202.natEAd`，Go 1.27.4；此前 `pnpm install --offline --frozen-lockfile` 0）；**0** | **PASS**；gofmt、vet、build、Go `-short`（有意不带集成）、strict routes、Web typecheck/test/build，Web **155/0/0**。Vite 大 chunk 警告不阻断。`make-verify/{command.txt,metadata.txt,run.log,result.txt,checks.txt}`。 |
| G02/G03 strict / golden | `YAJI_ARCH_STRICT_ROUTES=1 YAJI_DISABLE_INTEGRATION=1 go -C backend test -count=1 -v ./internal/architecture ./internal/contracttest`，**0** | **29/0/0** 顶层；路由、旧契约拒绝、错误码、MCP 名/Scope、配置键、迁移与 Registry 静态守卫通过。完整冻结结论**不足**（P1-10）。`targeted-assertions/{contract.log,checks.txt,metadata.txt,result.txt}`。 |
| G04 隔离集成 | `YAJI_TEST_ISOLATION=1 YAJI_TEST_RUN_ID=R bash scripts/test-integration.sh`，外层及 `testExit=0` | **637/0/3** 顶层，必跑项通过，`cleanupFailures=0`，真 PG/RustFS。3 个 Mock LDAP/TLS 环境测试是 **SKIP**，未计 PASS。`integration/{command.txt,metadata.txt,run.log,result.txt,process.txt}`。 |
| G05/G07/G08 smoke、P2/P3 | `bash scripts/ga-fresh-e2e.sh`，**0** | 外层 **43/0/0**、checks 实际 **44** 行（清理事后追加）；HTTP/MCP smoke **53/0**、P2 **102/0/0**、P3 **179/0/0**（含完成断言）、mirror **40/0/0** 及真实 proxy 子链。子套件实跑；P2/P3 单独入口 **NOT RUN**，不另记 PASS。`ga/fresh-e2e/{logs,sub-suites,run.log}`。 |
| G06 容器 smoke | `bash scripts/ga-docker-smoke.sh`，**0**；另 `YAJI_SMOKE_FULL=0 ...`，**0**（应非零） | 正跑外层 **6/0/0**、内层 **40/0**、完整 **53/0**；预载 `:local` 鉴定：app `64102ea9fe3e…`、web `4c11ea05177e…`，无可确认构建 revision，且 HTTP 静态物资产 SHA 交叉核验发现缓存 ZIP 与候选不同。负控外层仍 **6/0/0**、内层 **39/0** 加 **1 SKIP**（完整 smoke 未执行），**确认是假 PASS**。`ga/docker-smoke/logs/docker-smoke.log`、`gate-negative/{process.txt,docker-smoke/}`、`nginx-audit/asset-sha.txt`。 |
| G09–11 迁移 | `YAJI_P4_EVIDENCE_ROOT=E YAJI_P4_RUN_ID=migration-static/migration-live bash scripts/migration-drill.sh --self-check/--live`，**0 / 0**；另隔离 0013/0014 夹具 → 候选 `migrate-plan/status/migrate-status -require-current` | 自检 **9/0/0** 不算 live；live **71/0/0,blocked=0**，空库、0015 存量、计划零写、0016 失败未前进及修复重试、幂等、索引。0013/0014 两路径完成到 0016，测量的计划为零写，0013 P2 行指纹不变，0014 `work_stats_daily` 行结构/标记有既有 0015 预期更新；未作旧日表列值逐列证明或这些分支的实物对象端到端恢复。`migration-{static,live}/migration/`；`historical-schema-paths/{command.txt,metadata.txt,run.log,result.txt}`。 |
| G12 备份、恢复 | `backup.sh` 对隔离 0015/0016，各 **0**；新项目 `restore.sh` 默认自动核对 **0**、显式 `verify-restore` **0**、`verify-storage` **0**、`yaji-smoke` **0** | 0016 样本默认核对 **22/0/0**、显式 **22/0/0**，核对固定 **19 版 / 74 对象**、smoke **53/0**；同一对象先授权验 SHA，再匿名 GET/LIST 各 **403**；同一真实私有作品 owner **200**、匿名 **404**。恢复安全/完整性 gate **不通过**：P0-01/P1-04。0015 v2 → 旧镜像新项目 head `15/15`，自动 verify **exit 1、20/2/0**（旧 CLI 缺检查），其完整业务 smoke **NOT RUN**。`compose-drill/{command.txt,metadata.txt,result.txt,restore-head16.log,verify-restore.json,restore-full-smoke.log}`、`restore-content/`、`restore-guard-offline/`。 |
| G13 安全 | `bash scripts/ga-security.sh` **0**；目标 `go test`（配置/HTTP/日志/限流/健康/URL 防御用例）**0**；额外发行 `public` 配置启动 **1** | 安全外层 **99/0/0**（HTTP **76/0**，checks 实际 **100**）、定向 **19/0/0**、Zip 正则匹配 3 个顶层用例。**仅子项通过，不签安全 gate**；安全发行路径、真实脱敏及 guard 反证见发现表。`ga/security/`、`targeted-assertions/security-health.log`、`public-startup/`、`nginx-audit/`、`evidence-hygiene/`。 |
| G14 依赖/secret | `govulncheck ./...`（Go 1.27.4）、`pnpm audit --prod`，**0 / 0** | Go 可达 **0**，另标 1 个所导入包问题与 19 个模块级问题（不等于全部无漏洞）；pnpm **No known vulnerabilities found**；仅源代码/锁文件范围。发行镜像 SBOM、系统包、镜像层和目标端凭据**未验证**；证据脱敏反证见 P1-09。`ga/security/{command.txt,logs/govulncheck.log,logs/pnpm-audit.log}`。 |
| G15 容量 | `bash scripts/ga-load.sh`（缺省 60/并发 8），**0** | **17/0/0**，11 场景 536 个已执行 HTTP 样本，全部错误率 0，p95 **5.6–80.7 ms**，低于各自阈值。业务语义和生产容量不由此签字。`ga/load/artifacts/metrics.json` 与 `ga/load/logs/load.log`。 |
| G16 新部署/离线 | `make p4-release-verify` **0**；默认 `release-build.sh --version 0.1.0-independent-natead --arch arm64` **130/124**（中断/240s 上限）；替代 runtime `--skip-build --layout-only` + `--verify-package` **0**；用 `--allow-preloaded-images` 新装 + `verify-install.sh` **0/0** | **静态 4 项及预载新装 10/0 有独立正向证据**：无 seed、0 用户、head 16。正式包/冷镜像库/断公网 **BLOCKED / NOT RUN**；安全 `public` 发行 **FAIL**，不得把内网正向结果扩写。`release-static/`、`release-default-full/`、`release-default-full-retry/`、`alternate-images/`、`release-layout/`、`compose-drill/fresh-{layout-install,verify-install,ddb}.log`。 |
| G17/G18 升级、回滚、再升级 | 正式 `upgrade.sh` / `rollback.sh` 对基线包格式 **1/1**；手工旧 Compose → 新 → 原旧 → 新 (`up --pull never --no-build --wait`)，重试后各 **0** | **正式路径 FAIL**；手工步各 smoke **53/0**，升前 head 15、升后/回滚/再升级 head 16，记录实际不同镜像 ID、健康及代表表计数（回滚后旧版健康形状正常，不要求新字段）。首次手工升级受宿主故障 **1**，非产品迁移失败。`compose-drill/{command.txt,metadata.txt,result.txt,*authentic-old-format.log,*head-data.log,*app-image.log,*health.log,*full-smoke.log}`。故障回退的正式脚本闭环 **NOT RUN**。 |
| G19 浏览器 | `bash scripts/ga-browser.sh` **0**；另在恢复的 nginx 上用应用内浏览器实查两页 | 301/0/0（CDP **294/0**、36 截图、console/CSP 0）。发现/详情 1440×900、390×844、320×640 全部明暗中英；登录页组仅 1440 明中、390 暗英。旧/新 runner 的 preview 记图是空态，Issue 只是列表；补测已渲染 **真实、隔离 origin iframe** 和含正文/评论的 **Issue 详情** 各 1，两个页面无 console/CSP 错误；不是补齐全部矩阵。`ga/browser/{logs/browser.log,artifacts/browser-screenshots/}`、`restore-content/browser-positive-sample.log`。 |
| G20 文档/清理 | `git diff --name-status a674d48 e04a594`、对照字节/守卫，静态审阅 | 清理无 P4 迁移重写或误删审计证据；**文档/Agent 契约不通过**（P1-10/11、P2）。独立审阅不是运行门禁，无退出码不冒充 PASS。 |
| G21/G22 审查/签署 | 审阅 `ga-checklist.md` §3–5 与历史主签、addendum | **REJECT / BLOCKED**；未见具名、有授权的用户及运维接受；无命令退出码。 |

**补充证据及失败保留：** P1 单独 `YAJI_E2E_STRICT=1 bash scripts/p1-e2e.sh` 在独立恢复栈 **exit 1**（63 PASS、1 FAIL、1 PEND、2 SKIP，`p1-standalone/run.log`）：N08.4 仍要求已移除的工具；N11.5 在撤回前 TTL 测试就中止，留存响应有到期字段，未证明实际撤销回归，需刷新 runner 再证。P2 历史 `p2-migration-drill.sh --live` **exit 1，57/3/0**（`p2-baseline-migration/`），3 项硬编码“无 >0013 / head=13 / 13 条”与当前嵌入的 16 冲突；0013 兼容/失败数据夹具断言仍实际执行。不能把两者写作通过，也不据此恢复被删除的旧契约。恢复额外 SQL 首次因本评审写错来源表名 **exit 1**，第二个全新恢复项目以 `work_stats_daily_referrers` 查核成功；独立匿名 HTTP 状态提取首轮解析失败、修正后同对象 **403/403**。读访问后的审计行数 105→106 使另一次严格表数对账中止；不当作恢复成功证据或丢失事故。历史 load 首跑（合成并发标题重复，1/56、1.79%>1%）、早期 fresh/security/迁移失败与本轮每次失败均保留，不覆盖。

## 3. 发现（按优先级；路径相对候选根）

| 优先级 / 问题 | 证据及影响 | 修复建议与必须补测 |
|---|---|---|
| **P0-01 · 恢复目标可能覆盖旧库**（P4 哨兵漏检；静态流程 + 只读反证，未对真实旧卷执行） | `scripts/restore.sh:63–100,130–151` 声称只用新卷，却只比较挂载的逻辑名；没有验证实际目录、卷驱动选项、挂载目标和 `PGDATA`。提取原哨兵对 5 个内存渲染件复验：普通卷 0、直接 bind/external 拒绝；封装的命名挂载和错误目标各 **0，期望 1**（`restore-guard-offline/run.log`）。新卷名不能保证后端数据目录新；随后 `pg_restore --clean` 能删除已有数据库对象。对合规数据是覆盖风险，并非已观察到数据丢失。 | 只准包含预期目标的真实新建本地卷，核验 `PGDATA`、实际挂载和空数据库；拒绝复用/自定义驱动选项；空库导入使用单事务且不 `--clean`。用一次性废弃哨兵数据验证在首次写入前拒绝且源库/RustFS SHA 不变。 |
| **P0-02 · 按发行模板不能启动安全 `public`**（P4 回归；仅内网发行不是此故障的受影响模式） | `deploy/release/docker-compose.yml:16–34` 和 `docker-compose.yml:14` 固定 DB `sslmode=disable`、无 env 覆盖；`backend/internal/config/config.go:578–598` 主动拒绝。对候选 Compose 用强合成秘密、HTTPS 双 origin、Secure Cookie、危险开关关闭渲染后，候选 `yajid` **exit 1**，明确指向 DSN（`public-startup/run.log`）。该模式是被测 GA 范围；发行 README 自称首版内网并不能作为用户签署缩围。 | 提供受支持且真正验证 TLS 的数据库/CA 配置（不是驱动可回退的非强制模式）；统一安装/升级/回滚的有效配置；在最终介质上验证 TLS 正向启动及分项拒启。若需要内网限定 GA，须由用户书面收窄并把公网显式列为 BLOCKED，本表其余阻断不消失。 |
| **P1-01 · 正式跨版本升级/回滚不可用** | `deploy/release/upgrade.sh:65–70,99–127` 按 5 列读 `a674d48:scripts/release-build.sh:79–84` 的 4 列旧清单，把角色当架构；`deploy/release/rollback.sh:57–59` 要求旧包提供旧仓库未交付的 `verify-install.sh`。以基线源码、原 compose/清单格式重建最小旧包，两个命令实际 **1/1**。`upgrade.sh:137–173` 又用新 Compose 做备份，迁移预检错误继续；`scripts/backup.sh:59–89,153–168` 由默认名字推导 RustFS 源卷，收尾用 `up` 重新配置旧栈、忽略恢复失败。v2→旧镜像虽落在 head 15，`verify-restore.sh:152–204` 的 P4 专用 CLI 无法核对，实测两条 FAIL。手工应用回滚通过不是发布脚本通过。 | 接受经校验的真实旧格式及可信旧版校验器，或提供经实测的过渡步骤；用运行中旧容器的镜像与实际卷/旧 compose 做快照，失败必须停止，切换前锁定并校验 env/镜像/回滚点；数据回滚验收工具与旧镜像解耦。用真实旧介质和存量数据复跑（加入自动回退、备份后服务启动失败、旧 head 15 恢复验证和再升级）。修正 `docs/upgrade-deploy.md:95–115` 漏 `--project` 及 `\|\| true`。 |
| **P1-02 · 安装/升级/恢复就绪判定假绿** | `deploy/release/verify-install.sh:90–101` 把首个 JSON `status` 当顶层。停隔离 RustFS：真实 API **200/degraded**、`objectStorage.ok=false`，验证器却将健康子项判 PASS；总退出 **1 仅因 RustFS 容器停止检查**，不能写成这次整体 0。结构化离线反证说明容器仍 healthy、依赖字段降级时健康项可假绿；顶层 `ok`、analytics `disabled/running` 也可能假红。`upgrade.sh:240–242` 用其结果决定回退。`verify-restore.sh:140–168` 只验 200，不验目标实例/顶层；`backend/internal/api/health.go:93–112,167–183` 将无限期 idle/旧成功视作正常（真实夹具清空聚合时间仍 200/ok），缺桶与缺 key 可能因 `storage.go:96–106` 的通用 404 归一而混同（仅静态）。 | 按结构解析顶层/依赖/实例/迁移身份，并将 readiness 与 liveness 分开；worker 设有界首轮与陈旧阈值、缺桶和缺 key 区分。保留允许的 **200+degraded**，门禁和告警却应失败。补容器仍运行但依赖失败、disabled/运行中、 malformed、缺桶和正常新实例的正反控。 |
| **P1-03 · 门禁能把未执行写成 PASS** | `scripts/ga-docker-smoke.sh:39–54,130–136,212–224` + `scripts/docker-smoke.sh:631–665`：`YAJI_SMOKE_FULL=0` 动态实证外层 **PASS/exit 0/skip 0**，内层明示 SKIP；`--build` 吞实际退出、匹配一条 `DONE` 即可继续，清理 fail 可能结果 FAIL、进程仍 0。`ga-fresh-e2e.sh:255–260` / `ga-security.sh:152–166,255–260` 先写 PASS 再由 `ga-lib.sh:663–672` 清理，实测 43≠44、99≠100；HTTP 子进程一般非零或 checks 缺失不强制失败。本次正跑确有实测，不推翻其中真实断言。 | 验确切子命令退出、必跑 ID/数量、无 skip、清理及脱敏后一次性原子落结果；负控包含显式 SKIP、提前退出/空 checks、失败构建仍有成功行、清理失败。进程/结果/计数/镜像须一致。恢复脚本的 SKIP 与非空报告也纳入同一原则。 |
| **P1-04 · 恢复验证范围假绿，历史对象缺口不是“仅私有”** | `backend/cmd/yaji-admin/verify_storage.go:77–81,91–105,175–203` 只核对有 dist **且** manifest 的版本及正引用计数，非全部版本/精确引用；增大 limit 不能改变筛选。历史 10/102 版、37 对象恰是该备份内符合筛选的部分。数据组只读对照 pre-P4 原档：22 个缺行摘要涉及 **87 个版本、55 个私有和 6 个公开作品**；4 个具备公开预览资格的已发布历史版本（3 个作品、2 个默认版本）在归档缺 CAS 预览入口，只有旧布局副本；运行时不回退（`backend/internal/preview/server.go:185`）。未在历史栈请求，未认定是 0016 引起。`verify-restore.sh:182–208,244–269,289–299` 可用一项不确定的匿名 404/整段字符串匹配，或在 SKIP 时出口 0。 | 按备份生成覆盖全部固定/遗留版本的对象清单，分列缺件、无清单、超预算、真实引用漂移；同一对象先授权 SHA，再验匿名 GET/LIST，私有作品先(owner) 200 再匿名 404。对历史公开版本先离线比对原始 SHA，再走受控修复/重传和新项目复验。生产不得以「历史私有」风险单代替实查。 |
| **P1-05 · 清理 dry-run 有写入；真实引用不应信失真的计数** | `backend/cmd/yaji-gc-blobs/main.go:99–110` + `storage.go:58–72`：真实隔离 RustFS 上，候选 `-mode orphans` 未带 `-execute`，不存在桶的查询先 exit 1，扫描后虽 exit 1、桶已存在（复查 exit 0，无生产桶）。`registry/blobs.go:493–543` GC 锁内重查的是 `ref_count`，不核真实版本引用，宽限又按对象创建时间；旧备份 6 个低计数漂移中存在两组共享对象有误删条件（未执行 GC 删除）。这不是新发现对象已经被 P4 删除。 | 去除所有 dry-run 创建/更新动作；对账异常时暂停 `-execute`；真删除前在同摘要锁内查实际引用、按实际归零时间施加宽限。补不存在桶零写与过低共享引用的隔离负控；真实 RustFS 分片/对象删除失败应可重试、不丢记录。 |
| **P1-06 · G16 正式离线物料和实际运行产物未绑定** | `ga-checklist.md:25` 的“无公网依赖”不能用 dev Compose smoke、预载 layout、脚本语法替代。本轮默认 Alpine 构建未完成（APK CDN IO/慢和本机 Docker 异常，未产生正式包，不认定整个功能必然坏）；`ga-docker-smoke.sh:124–136` 记录镜像 SHA 早于构建且仅本机 tag 备注；实测 `:local` 中 Agent Kit ZIP SHA 与候选不同。`deploy/release/install.sh:176–209` 校验清单后只渲染 overlay，未绑定服务实际启动镜像；升级/回滚也未做运行后 Image ID 复核。 | 归档默认 runtime、最终仓源码及 build/SBOM/revision、包 SHA256SUMS 和镜像 digest，校验渲染与实际运行对应的 ID。隔离全新镜像库断公网执行 load、check、install、verify、应用 smoke 和真实 Agent Kit 文件 SHA；按真实支持架构补测。补 overlay/同 tag 不同 ID/缺包/损坏介质的拒绝。 |
| **P1-07 · 发行 env 静默丢配置** | `deploy/release/yaji.env.example:69–78` 声称可覆盖 P4 限流，`deploy/release/docker-compose.yml:16–64` 未透传；同处未透传 `YAJI_MIRROR_STATUS_URL`，P4 镜像健康在标准发行路径常 `configured=false`；`YAJI_PUBLISH_REVIEW`、`YAJI_TAKEDOWN_PUBLIC_STATUS` 属继承缺口：在发行 env 设置 manual/替代状态不等于后端使用。 | 明确待支持的 env 和默认值，覆盖正式模板，校验有效运行配置（不要写出秘密）；补小预算 429/Retry-After、已配置镜像故障降级，以及显式 manual 下首次公开未发生、须审批的测试。 |
| **P1-08 · OAuth/MCP 认证授权与限流边界不足**（基线入口遗留，P4 声称安全闭合而未覆盖） | `backend/cmd/yajid/main.go:100–121` 用通用 `Auth.Resolve` 接 MCP；`backend/internal/auth/auth.go:67–80` 的 Cookie scope 从角色推导，有效管理员 Web 会话满足角色不等于持有独立 OAuth admin 授权，**非匿名越权/非 CSRF 绕过**。`backend/internal/oauth/oauth.go:330–342,385–418` 受限 Bearer 能进入授权决定，grant 未与调用源 scope 及注册值相交；管理员角色过滤本身存在，不能掩盖委托边界。OAuth 授权登录与动态注册绕开 P4 API 限流（`backend/internal/api/ratelimit.go:77–94`）；非 HA 的接受不等同于接受无入口限流。 | MCP 明确令牌类型和角色+真实 grant，OAuth 同意要求浏览器会话/重认证、校验范围，OAuth 登录/动态注册使用可审计预算。补两种单条件拒绝、正确双条件允许/撤销失效、不同入口耗尽预算无额外写。只做防御性隔离负控。 |
| **P1-09 · 前端日志/验收产物不满足脱敏保证** | `web/nginx.conf:35–45` 非传输路由记录完整 query、Referer、UA 及对端 IP；本轮候选 nginx 用无秘密合成标记实测 **3/3 出现在日志**，不声称真实密码/Bearer 已泄漏。`scripts/ga-fresh-e2e.sh:78–84` 将 Cookie jar 写入 evidence，`ga-lib.sh:240–299` 的后处理不覆盖该格式；本轮计数发现 **3 个原始会话值**，只保留数量，已清理会话文件并销毁隔离会话栈。历史签字 Git 归档此次未见此类 jar。`.gitignore` 不是运行期脱敏。 | 用日志字段白名单覆盖 nginx、预览/代理、OAuth 及错误日志；会话只放权限隔离运行目录且必清理。证据只写已脱敏的输出，使用合成秘密正反控、证据格式覆盖和受控可取回归档。 |
| **P1-10 · 冻结范围、老门禁和浏览器证据不符** | `docs/compatibility-policy.md:34` 宣称冻结 MCP schema/描述/readOnlyHint；`backend/internal/contracttest/contract_test.go:173–197,295–306,452–491` 主要守名/Scope/路由文本/协议存在，不全面断言真实 schema、OAuth/根 MCP、错误码到 HTTP 状态和 Registry 响应形状。旧 P1/P2 严格 runner 实跑失败，原因/范围见 §2。`scripts/ga-browser-cdp.mjs:244–271,291–318` 可用任何有文字的空态作为正向预览；历史截图确为空，Node 的票据 HTTP 响应不是浏览器 iframe。两页独立补样正向通过，不等于原 runner 正确、也不是确认 UI 故障。 | URL/Schema/已支持行为用真实请求/单点变异负控冻结；换掉老 runner 的过期假设、保留有意义的负控；浏览器用固定可预览版本/真实 Iframe 响应和已知 Issue 详情，明确 320 关键动作及语言/暗色欠账。 |
| **P1-11 · 随发行物交付的 Agent 下载指南失效** | `web/public/llms.txt:76` / Agent Kit 还要读 `downloadId`，`backend/internal/api/works_access.go:275–281` 返回 `url`，`backend/internal/api/transfers.go:1073–1079` 要同一授权凭据；`scripts/agent-e2e-transfer.py:169–177` 自行 OAuth，指南没有保证延续同一授权。旧措辞在基线已有，但 P4 作为 current-only GA 重新发。两份 llms/ZIP 与源文件比对一致不证明指南正确；重建 nginx HTTP ZIP 与候选一致，而历史预载 ZIP 不同。 | 同步 API/MCP nextSteps、公开 llms、Kit ZIP 与转运指南，且不恢复旧 by-id、不放松绑定。同一客户端完成固定版下载、校验 SHA；另一授权应拒绝，真实 Claude Code / Codex 按交付物复核。 |
| **P1-12 · G22 把阶段签字当发布签字，历史证据部分错绑** | `docs/ga-checklist.md:31,64–84` 列 G22 PASS，但 6 OPEN + 3 OPEN-ACCEPTED 全未最终确认。历史 QA `20261202T090800Z-final` 的 metadata 是 `da865c6`、GA 组 dirty 达 15–16（若干 shell 跑 Go 1.27.1），不是 clean `6d7bebf/e04a594`。Git 内最终批次 **335 文件、0 个 .log**，本机另有 **61 个 .log**；`.gitignore:2` 切断干净 checkout 的原始追溯，lead 批次多仅镜像 ID。不能用源码等价、口头批准或手工摘录替代关门证据。 | G22 标 BLOCKED；归档候选 Git/runner/实际镜像的可追溯签名摘要、真实命令/版本/runId/结果与脱敏原始日志；失效的签字显式保留但标旧，补具名用户/运维签署。 |

| 级别 / 其他发现 | 证据与影响 / 建议补测 |
|---|---|
| **P2-01 · 恢复/离线 runbook 对发行布局有错误** | `deploy/release/README.md:35–43,96–97` 在解包后校验外层归档并吞非零；候选 `release-build.sh:316–317` 写的是仅十六进制摘要，不能直接作为 `sha256sum -c` 输入。包内 `backup.sh:19`、`restore.sh:15`、`verify-restore.sh:28` 默认指向上一级 Compose，但包将三脚本与 Compose 放同目录。本轮均显式传 `--compose` 才核验了数据路径。修正同目录默认与解包前强制校验，按文档原样在干净目录重跑。 |
| **P2-02 · retention 与配置/安装边界** | `backend/internal/stats/retention.go:365–406` 无上传候选的执行分支可能留下运行态；票据 limit 分别施加于两张表。空批/失败/分片重试需真实 RustFS 补测；审计默认不删，极少数场景显式 `-execute` + 365d 最小值，仍需把合规保留批准、离机备份纳入 runbook。`deploy/release/admin-init.sh:57–63,94–101` 的 0600/0400 绑定在本机 Docker Desktop 非 root 快测可读（宿主 UID 501、容器所有者/进程 UID 997），**未证实本机故障**；Linux 若无 UID 映射仍须实测首次管理员初始化。 |
| **P2-03 · 文档漂移** | `docs/registry-storage-mirror.md:3,95–105` 的旧 head、变量名和缓存措辞；`docs/api-contract.md:258–272` 将多资源预览票写为单次兑换且仍称 P4 未纳入；`docs/web-layout.md:105–115` 将脚本采集的备份/保留状态描述成管理 API；`docs/implementation-readiness.md:3,89–148` 混合历史入口和现行状态；`README.md:38` 的部署和密钥说明不能替代公网页的 TLS 配置。刷新当前事实、归档旧版本；不删除审计/法务/历史迁移，不复活旧字段/路由。清理审计的误提交二进制已移除、源码一次性工具仍在；非功能引用不要当作兼容 shim。 |
| **P2-04 · 指标语义与浏览器组合** | `scripts/ga-load.py:264–301,344–376` 仅按 HTTP 状态计错误；MCP 未检查业务 `isError`，`publish` 实际是建作品，`upload` 缺 URL 时可只算签会话。请求数会按并发整除，最小样本不是宣称的每场景 60。现行小压测和部分登录矩阵可以作为有限基线，不是生产容量/功能全覆盖；修订指标语义、补已知快照大小、错误态、操作可达性和按终端硬件验收。 |

**继承问题与范围裁定（不算成 0016 回归）：** 安全组确认 `backend/internal/gitimport/gitimport.go:277–326` 的词法根路径保护未封闭全部符号链接分量；默认不启用可达来源时不触发，未验证任何敏感文件实际泄漏。对启用 Git 导入且允许可控来源的部署视为**条件性 P0 风险**；GA 前应修复目录根的强隔离，或有记录地禁用该能力。不要用真实敏感文件作验证。已有 Git URL/协议/host 与镜像重定向测试不证明这项文件边界。数据组另发现 `stats/stats.go:101`、`stats/cleanup.go:105–109` 与 0014 `recorded_at` 的水位判定，在跨聚合快照提交时可能把未处理事件当已覆盖；以及 `backend/cmd/yaji-analytics/main.go:128–132` 的失败 dry-run 仍可落作业错误状态，均为基线遗留。P3 正常 30d/24m、锁和晚到事件测试仍有效。未做并发反例运行，须补两连接可控时序并证明 raw/seen/日表/来源和 baseline 恰好一次；未找到对具体缺陷的签收，不把用户已接受的「bot 尽力而为」扩展成接受丢计数。默认内网 dev secret 告警、票据 TTL 内有效、`unsafe-inline` 本身不重开为 P1。

## 4. 与既有 APPROVE / 证据的差异

| 既有声明 | 本轮裁决 |
|---|---|
| `p4-final-review-6d7bebf.md`：P0=0/P1=0、docker 假 PASS 已关闭 | **推翻其推广结论**。保留历史正跑 40/0 和 53/0，本轮也真实复现；同一候选明确 SKIP 仍能给外层 0。恢复目标、公网配置与发布路径另有独立阻断。 |
| `p4-final-review-addendum-e9fcbd9.md`：只做文档差异、产品未变，恢复历史已透明 | **证实范围，推翻首次 PASS 口径**。历史 `lead-integration-20261202T085019Z/restore/restore.log:36–45` 首次自动核对中止，修复后手工同项目 22/0/0，smoke 53/0；smoke 后原始报告 3 条 FAIL，其中 uploads 3→1，汇总 `failures=1` 是布尔标志。阶段不能混称。独立本轮在全新 0016 夹具项目确实默认自动通过，不反写原历史。 |
| G11（QA 编号）/ G17–18（checklist）：升级/回滚闭环 | **确认手工路径、反证正式脚本兼容**。历史旧 Compose 字节和基线一致；复跑重新建立不同镜像、实际留数据卷，回滚头 16、再升级并补每步 smoke。正式旧包兼容实跑 exit 1/1，不能依此签 G17/18。 |
| G16：`verify-install 10/0`、无公网依赖 | 历史 `10/0` **未找到对应原始阶段日志**；历史包 VERSION 为 dirty `c2b918d`、`layout-only`，`make p4-release-verify` 只是静态。**本轮新产生的**预载 `10/0` 可独立追溯，不补写历史，不验证默认 Alpine / `images.tar.gz` / 冷镜像库断网。 |
| 安全/容量/浏览器/契约证据已齐 | **证实**列出的真实子测试/样本；**推翻**广义无秘密、关键页正向矩阵、健壮 gate、冻结所有响应的外推。旧 QA 的分页 `limit=100→400` 有实现/文档支持但无原始 HTTP 留档，本轮未将其单列为 PASS。 |
| G22 lead/reviewer 已签、历史 blobs 只影响少数私有作品 | **未闭环 / 部分推翻**。明确公开历史预览缺口，不混同公开 tarball 可读和公开预览可读；风险登记重新核定，reviewer 不代签。 |

## 5. 专项独立结论

- **迁移：** 0016 新表/四条种子/五个索引为追加；实库证据确认空 `0001→0016`、0015 混合夹具、单文件失败无 head 前进、修复重试及幂等。额外 0013/0014 SQL 夹具证明迁移路径可达，受既有 0015 的 `raw_retained/covered_through` 更新影响，不是对象数据端到端证明。`migrate-plan` 无测得库写；迁移失败注入在 0016 前段，不证明后段 DDL/种子故障测试，也不证明迁移器事务外 checksum 补记为零写。EXPLAIN 关 seqscan 只证索引可选，不承诺生产计划。
- **数据/恢复：** 两次隔离备份均取得 PostgreSQL + RustFS + metadata 两个实物摘要；配置只记录引用，测试配置由独立文件重注入，未验真实密管/CA/现场配置完整性。样本备份的 `writePause` 元数据窗口分别为 **11 s / 22 s**，不是端到端恢复 RTO。0015 备份 `18 works / 21 versions / 1 Issue / 2 reports / 1 notification / 61 blobs`；0016 样本 `18/21/1/2/1/123`，审计 105、P3 raw 2、日表 5、baseline 1；重恢复另验 `issue_comments=1`、`issue_events=0`、`analytics_seen=1`、版本日表 1、来源 1、retention 状态 4。私有与同对象 SHA 独立核验见 §2。旧镜像 v2 数据恢复元数据/head 成立，自动校验失败，不能算同版本回滚闭合。历史 GC dry-run 候选 0 不代表可安全真删；历史 orphans/reconcile 原始日志均报错，不能借 lifecycle metadata 单一 `exitCode=0` 放行。评审与风险处置应在删除前；没有操作历史卷或修补其数据。
- **安全：** 实际覆盖 HttpOnly/SameSite、缺/错 CSRF、私有 404、归档/下架/票据/预览 sandbox、只读镜像和错误 token、OAuth PKCE/缺 scope、上传体积/分片、登录 429、CSP；HSTS/public Secure 有源码及定向单测，不等于 TLS 入口现场通过。SSRF HTTP 负控为默认配置下的拒绝，不能证明实际跳转链/DNS/受信来源路径都封闭；受控镜像负控与文件导入是不同链。`TestAnalyze12Point5MiBZip` 是合法 ZIP 正控，不是 zip-bomb 拒绝；真实 ZIP 路径/类型/体积检查有定向测试，定量压缩比与资源耗尽不能用这行替代。无 break-glass 端点属于已设计边界；不能用 Web Cookie 推导 scope 替代 Bearer 授权证明。没有发现评审样本桶公开或确认的生产凭据泄漏；有已复现的日志字段/临时 Cookie 产物缺陷，历史文本扫描不足以覆盖截图/镜像层/外部留存。
- **发布/运维：** 全新预载内网包 + `verify-install` 10 项真实通过；样本手工三步通过（不是正式跨包脚本）。停 DB 得 **503/unhealthy**；停 S3 得 **200/degraded**；设置 worker error 得 **200/degraded**，idle 未有时间边界而可 **200/ok**；显式配置合成镜像状态端点，健康/故障/不可达分别 **200 ok/degraded/degraded**（`mirror-readiness/`），不能证明标准发行 env 或真实告警已接线。不把容器存活 200 当 readiness。守护进程恢复后只读观察共享 `yaji` 为 5 个运行容器；Gitea 为 `Exited (255)`，比评审开始少一个。没有对其发出启停命令，未尝试修复共享栈，不能把该项计入本轮 GA 断言；如需恢复本地 Gitea，应由栈所有者另行处理。
- **容量：** 本轮并发 8；9 个场景各 56、MCP 24、Issue 写 8。以下为独立小样本，不是 p99 承诺、SLO 或生产容量，小库/短批量不能证明慢盘、长稳、连接池/备份窗口/对象增长。

| 场景 | n | p50 / p95 / p99 ms | rps | p95 阈值 ms |
|---|---:|---:|---:|---:|
| health | 56 | 4.0 / 16.7 / 18.8 | 1170.5 | 500 |
| discovery | 56 | 7.4 / 20.9 / 22.3 | 842.8 | 800 |
| detail | 56 | 8.8 / 11.1 / 11.6 | 887.9 | 800 |
| registry | 56 | 3.5 / 5.6 / 5.9 | 2114.3 | 800 |
| tarball | 56 | 5.7 / 11.6 / 11.6 | 1206.6 | 2000 |
| analytics | 56 | 5.5 / 8.7 / 9.1 | 1355.7 | 1000 |
| issues | 56 | 3.6 / 8.5 / 9.1 | 1783.4 | 1000 |
| MCP HTTP | 24 | 7.1 / 12.9 / 13.0 | 908.7 | 1500 |
| 创建作品 | 56 | 14.7 / 28.7 / 29.5 | 485.8 | 1500 |
| upload | 56 | 23.2 / 33.9 / 34.6 | 313.3 | 2000 |
| issue-create | 8 | 56.3 / 80.7 / 80.7 | 97.5 | 1500 |

**证据锚点：** `alternate-images/metadata.txt` 中，本轮用于可追溯手工/恢复样本的旧 app/web `84d20fd17da5… / 1d0ab359e6af…`，新 app/web `3a31a3c0858e… / 33f31816ff3e…`，构建标签分别绑定基线/候选；app 使用已明确记录的本机替代 `user-env-base`、不是默认 Alpine。旧/新 Compose SHA-256 `51a07f7a5867739f40f2a8d48d5b40ac6df8031dfba86c0cb60302639a00675e` / `33b1578bf8d33cbc51a6c20d4c857409b162309d7c36e47a27426ddf684c51d2`。独立备份 SHA-256：

| 来源 head | `postgres.dump` | `rustfs-data.tar.gz` |
|---|---|---|
| 0015 | `e808b88184c92fe6d4033b1a921a917846ab12e88aff8bb0828da63695f7787e` | `cc4e0a53e849929891bc3ba8fd8ed4049d703e68eb5abc35e22e9814f796e439` |
| 0016 | `06199d95765e7f2c6e99dd0da7ec194b53f2ac1ea9485046512c22a79e47555e` | `73bcc489d13c278e4ec70eceba669af5f086c9e8ba8c99558b35097faa3cf70b` |

## 6. 残余风险与接受人

`docs/ga-checklist.md:64–84` 的 6 OPEN、3 OPEN-ACCEPTED 均无最终用户签字。下列是**所需角色，不是已经具名或获授权的接受人**。任何接受应写明具体人、角色/授权、候选 SHA、环境范围、时间、缓解、负责人与复核期限。旧 P1/P2/P3 签署不迁移到 P4。

| 风险 | 所需接受人及当前状态 |
|---|---|
| 单实例，无 HA / 多区域 | **用户/项目负责人 + 运维**；OPEN。单实例故障窗口合理，但须本地验证 RPO/RTO 和演练责任。 |
| 预览/下载票据 TTL | **用户/产品 + 安全/运维**；OPEN。记录有效窗口、下架重验和响应处置；不扩大至跨凭据兑换。 |
| 统计 bot 过滤尽力而为 | **产品负责人**；OPEN。签统计使用口径，不代替清理准确性。 |
| RustFS 卷快照绑定 Docker | **数据运维**；OPEN。签目标拓扑及脱困路线，不接受覆盖旧库。 |
| OIDC / 真实 LDAP / 外部审批未现场验证 | **用户/部署安全负责人**；OPEN。范围外不要求新实现；承诺支持的目标环境不得把现场依赖签作已验证。 |
| 浏览器覆盖不完全交叉 | **产品/前端验收负责人**；OPEN。只能接受明确列出的组合/功能缺口，不接受把空态计为预览。 |
| 历史缺 blobs | **用户/数据所有者 + 数据运维**；历史仅 lead 提议 `OPEN-ACCEPTED`。先修订范围，公开预览与私有历史分别处理；真实生产不允许未对账即升级或 GC。 |
| 本机未出完整 `images.tar.gz` | **发布运维**补实物/验收，**用户**可签延期或缩围但不能签为实测通过；历史 `OPEN-ACCEPTED` 不是证据。 |
| 验证 app 使用替代 user-env runtime | **发布运维/安全**补默认 runtime、平台与镜像扫描，**用户**可接受本轮受限结论而不能签其等价；历史 `OPEN-ACCEPTED` 未完成。 |

## 7. 未验证，不计 PASS

- 最终默认 Alpine `images.tar.gz`、空镜像库离线 `save/load` 与服务/验收客户端断公网、`amd64` 和目标 Linux 文件权限、SBOM/容器包/镜像层扫描、正式首管理员完整初始化与现场 TLS/HSTS/Secure Cookie。两次构建尝试不是离线部署结果。
- 正式旧包自动失败回退、回退后业务内容级全量比对、旧镜像从 0015 v2 恢复后的完整 smoke、真实 P2/P3 目标规模备份、生产 RTO 及外部密码/CA 管理恢复、历史旧 CAS/预览公开链路现场核验、真实合规备份调度与告警投递。小夹具已核查子项不外推。
- 默认栈已有桶策略异常、缺桶健康、Git 受控来源 SSRF/DNS 与文件边界的专门实测、OAuth/MCP 双条件与撤销全矩阵、真实目录认证、观测数据脱敏全覆盖；3 个 LDAP 环境用例是 SKIP。P1 standalone 未通过，P2/P3 standalone 未执行（明确区分 fresh 子套件）；真实 Agent 严格按最终介质指南运行未验证。
- 320 下所有认证页/关键交互的明暗中英、所有错误态和正式浏览器矩阵；真实生产性能、长稳、容量上限、可用性/SLA，不由本地主机结果证明。

## 8. 重开 GA 的条件与签署

1. 先关闭 P0 恢复隔离及安全公网发行阻断；如正式范围明确只内网，必须由用户更新范围并标 public 不可用，而非开启不安全开关。禁止以签风险代替事实验证。Git 导入条件性文件边界须在启用前防御性验证或显式禁用。
2. 修复正式升级/回滚的真实旧包兼容、镜像实际 ID 绑定、备份/恢复 fail-closed、真实对象全量/历史范围和清理安全。使用已验证备份，分别跑完整新装、旧包→P4→旧→P4、与旧 head 的新项目数据回滚；保留失败并对照正常/异常健康。
3. 修复 SKIP、清理、解析、脱敏、授权/限流、契约/Agent/浏览器门禁。最终候选上归档实际发行物/镜像及每个门禁的 `command/metadata/run.log/result/checks`（或等价、可按 SHA 取回的受控产物）；旧审核归档不覆盖，P2/P3 接受只针对明示边界。
4. 由新的独立复评验证关闭 P0/P1 并签候选 SHA（变更运行时/脚本须复跑受影响门禁）。项目负责人及安全/运维具名接受 §6 后才可关闭 G22、标 GA ACCEPTED。若只审未来 docs delta，必须声明其范围，不能重用为运行时签字。非 GA 合并也须另获明确决定；本轮没有执行合并或部署。

**独立评审负责人（本轮）：Codex，2026-12-02（UTC+08:00），候选 `e04a594`，签署结论 `REJECT`。** 仅签评审判断；不代表用户、发布运维或安全负责人接受任何残余风险。
