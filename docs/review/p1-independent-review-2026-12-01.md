# 雅集 P1 独立评审 · 2026-12-01

**签署：REJECT。不建议合并 `45af72d`，也不建议用它升级有存量的实例或开启公开分发。** 主要门禁的原始计数可重现，但不能证明按设计交付：真实升级把旧归档从匿名 `404` 变成详情与 Registry 可匿名下载；相同 SemVer 优先级的不同构建会拿到错误制品；真实浏览器及 API 证实未确认的冲突协议可以公开，手选之后 Registry 又可能分发旧协议；错误管理员凭据使严格 e2e 跳过治理却仍退出 `0`。另有同源活动内容与授权/缓存边界缺陷，由源码确认，未运行利用。

## 1. 范围、环境与证据口径

- 候选 `p1-publish-model@45af72dc218fc56f71a20e27009dd2dacb0da850`；基线/合并祖先 `a67673c57ef2959c66f659bdaa1731a03bef4d9a`。评审时 `main=c0700d0`，比基线只多独立评审交接文档；`git diff main...HEAD` 与指定祖先的功能差异一致，480 个文件。主仓和 P1 worktree 在评审开始时均无未提交变更。[环境原始记录][env]
- 安全/权限、存储/迁移、API/MCP/契约、Web/UX、测试真实性各有独立子评审，先读设计再对照变更。依据 v1.5 的 24 项决策、P1 计划（含 D-01～D-08）、制品/存储规格、API 契约 §10，使用 readiness 区分历史原型与真实能力。旧验收、五份旧 review、契约审计和迁移 runbook 均作待验证声明，不承接其签署。
- 通过 `git archive HEAD` 建立干净临时副本，不读取开发 `.env` 或复用开发卷；Go 1.27.1、Node 24.19.0、pnpm 10.12.4，锁定依赖离线安装。Docker App/nginx 从候选构建；真实 PostgreSQL 16.15 与 RustFS 1.0.7 使用新建的 `yaji-p1rev-20261201x` 项目、专有网络与卷，宿主端口仅绑定回环。auto UI/API `48180`、预览 `48181`，manual UI/API `48380`、预览 `48381`；应用两模式与集成用不同库和桶。PG/RustFS 回环端口 `48432`/`49007`；集成库 `yaji_p1rev_20261201x_test`、桶 `yaji-p1rev-20261201x-test`。迁移专项另建 `yaji-p1rev-mig-yly7za-*` 私网/卷，无发布宿主端口。没有把门禁指向原运行的开发栈。[主隔离证据][isolation] · [实查库、桶、镜像、网络和卷][db] · [迁移隔离][migiso]
- `PASS` 只对记录里的具体断言有效。`静态` 指控制流/注册/SQL 已核对，不声称运行；`实测` 指隔离环境有原始输出；`风险` 与 `未验证` 不计通过。下文源代码行号指候选树，原始日志均在 `/tmp/yaji-p1-independent-20261201.ylY7za/`，属本机临时证据；不要直接发布原始 JSON、备份或容器日志（见 P1-05）。

## 2. 门禁复跑

### 2.1 构建、集成、冒烟与严格 E2E

| 命令 / 入口 | exit | 原始计数及结论边界 | 原始证据 |
|---|---:|---|---|
| `pnpm install --offline --frozen-lockfile`；`make verify` | 0 / 0 | gofmt、vet、build、无集成环境的 Go 测试 21 包 `ok`；Web typecheck、103/103（0 skip）、build 完成，Vite 有 >500 kB chunk 告警。不能用本行证明 Go 集成执行。 [Makefile:153–159](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/Makefile#L153) | [依赖][pnpm] · [verify][verify] |
| `make test-integration`，显式 `YAJI_TEST_*` + 外部白名单 `docker` wrapper | 0 | 21 包 `ok`；295 顶层 PASS + 451 子项，0 FAIL、3 SKIP，皆为未配置的非 P1 Mock LDAP。API/Registry 实走真 PG、RustFS 和 HTTP handler；`internal/migrate` 的 Go fixture 用真 PG + 内存对象存储，真实迁移见 2.2。未修改仓库脚本；只把其固定 `yaji_default` 的建桶动作重定向到评审网络，验证桶确实创建。 [脚本:6–36](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/scripts/test-integration.sh#L6) · [迁移测试:165](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/migrate/integration_test.go#L165) | [集成][integration] · [建桶][bootstrap] |
| `YAJI_SMOKE_BASE_URL=http://localhost:48180 YAJI_PREVIEW_BASE_URL=http://127.0.0.1:48181 make smoke` | 0 | 52 PASS / 0 FAIL；真实 OAuth+MCP、固定下载字节和同日重复下载，非全角色/入口矩阵。 [Go 冒烟:53–85](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/cmd/yaji-smoke/main.go#L53) | [smoke][smoke] |
| 同 URL，显式评审 Compose 配置与 `YAJI_SMOKE_FULL=1 make docker-smoke` | 0 | 外层 36/0（含 1 条内层汇总），内层同一 Go 程序 52/0；不是 88 项独立规格。真实 nginx，核对 SPA 回退、静态文件、票据路径日志脱敏及下载 SHA。 [docker-smoke:385–420,539–566](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/scripts/docker-smoke.sh#L385) | [构建/seed][stack] · [docker-smoke][docker-smoke] |
| `YAJI_E2E_STRICT=1 scripts/p1-e2e.sh`（直接执行） | **126** | 候选文件 mode `100644`，`permission denied`；本次直接入口未启动，不是业务断言失败。`make p1-e2e` 和计划末尾的 Bash 写法是可运行入口。 | [直接入口][e2e-direct] · [Git mode][static] |
| `YAJI_BASE_URL=http://localhost:48180 YAJI_E2E_STRICT=1 YAJI_E2E_OUT=<临时证据目录> bash scripts/p1-e2e.sh` | 0 | **64 PASS / 0 FAIL / 0 PEND / 2 SKIP / 66 项**。N09.5 混合了 P2 Issues 与 P1 人工视觉，分别记为不在范围、另有浏览器证据；N10.5 物理旧对象不由 HTTP e2e 判定，另查迁移。均不转记为 e2e PASS。 [入口与退出条件:2340–2467](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/scripts/p1-e2e.sh#L2340) | [严格 Bash][e2e] · [TSV][summary-tsv] |
| 同一严格命令，仅 `YAJI_E2E_ADMIN_PASSWORD` 设为错误夹具值 | **0（门禁假绿）** | **55 / 0 / 0 / 11**。额外跳过管理登录 N00.3、治理 N04.1–7、管理员 OAuth N08.2，仍打印“严格验收通过”。这是受控负向对照，不表示正确凭据的那轮未运行。 [登录与退出:434–445,2452–2467](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/scripts/p1-e2e.sh#L434) | [负向对照][no-admin] |
| `python3 probes/normal-api.py auto-manual`（两套模式）；`manual-reopen` | 0 / **1** | 两模式版本发布均 200、下架直达 200/匿名 410、恢复同一版本。首次公开 auto=200 且无队列记录，manual=202/pending、审批前匿名 404、审批后 200；总览 `pendingApprovals` 仅 manual。曾公开转私后重新公开，manual 又返回 202（设计限定首次）。 | [普通发布与下架][auto-manual] · [复公开][manual-reopen] · [复跑代码][probes] |
| `python3 probes/normal-api.py legal`、`exact-and-browse` | **1 / 1** | 手选法务与 Registry 不一致；固定构建及同槽浏览去重见 P0-04/P1-02/P1-12。探针按预期识别到真实偏差，非环境失败。`exact-and-browse` 初试第二个夹具类型不匹配，换同类型的不同字节后才计证据。 | [法务][legal] · [初试][exact-first] · [正式对照][exact] |

复跑时先从指定提交归档到新的空目录；用 [Compose 隔离覆盖文件][overlay] 的同等配置创建不同项目/新卷/回环端口，生成**本次**凭据，构建候选并 seed。集成必须显式设置测试 DSN（目标不能是应用库）、S3 endpoint/桶/钥，并用 [建桶 wrapper][guard] 或独立等价的网络护栏；不要在开发环境裸跑脚本。smoke 用同一 `PUBLIC_ORIGIN` 的 URL；e2e 显式给新目录，脚本会清空其内容。取证机上的实例已清理，复跑需重建而非请求已停止的端口。日志 `exit=` 是命令本身，不把 shell 取证进程的 exit 当成被测命令。[隔离栈清理][cleanup]

### 2.2 真实迁移、恢复与对象边界

| 命令 / 流程（仅隔离夹具） | exit | 实际结果 | 原始证据 |
|---|---:|---|---|
| 基线 `a67673c` 起到 `0007`，API 造存量；用发行布局 `scripts/backup.sh --compose …` 做迁移前备份；`scripts/restore.sh --compose … --project <新项目>` 恢复 | 0 / 0 / 0；向同一非空目标再次 restore **1（符合预期）** | 5 作品/6 版本/1 收藏/1 feedback、待审批与历史，并有旧公开归档；恢复到旧二进制后固定 ID、下载和私有预览字节一致。真实备份是 PG dump + RustFS 卷归档。 [backup:63–81](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/scripts/backup.sh#L63) · [restore:53–75](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/scripts/restore.sh#L53) | [旧夹具][m01] · [备份][m02] · [恢复/拒绝覆盖][m07] |
| `yaji-backfill-p1 -dry-run -report …` 两次（第一次从 0007）；`-dry-run=false`；同命令再跑，另跑 `yaji-migrate-storage` | 0 / 0 / 0 / 0 / 0 | 首次 dry-run 实际落 0008/0009 DDL/SQL 数据迁移；应用回填本身回滚。第二次 dry-run 的 DB 与 S3 快照不变；正式回填补 5 slug、4 组指针、6 dist，`slug NOT NULL`、引用计数合计 22（13 个不同摘要），旧 `versions/` 从 16 到 0；重复补 0 slug/0 指针/0 dist，物理对象不变。旧列删除、收藏/feedback 保留、旧 pending 删除。 [CLI:24–27,50–90](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/cmd/yaji-backfill-p1/main.go#L50) · [迁移事务:170–213](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/migrate/migrate.go#L170) | [第一次 dry-run][m03] · [第二次快照][m04] · [正式快照][m05] · [重跑][m06] · [执行脚本][m-normal] |
| 迁移失败对照：0009 约束冲突；旧对象摘要冲突；S3 已写、Postgres 版本更新处故障；修复夹具后重跑 | **1 / 1 / 0**（前两次预期非零） | 0009 失败事务不落该迁移。两个存储失败均保留旧对象，失败版无 dist；故障时其余 4/6 已迁移、slug/指针仍可提交，故**不是整批回滚**。事务外 S3 孤儿可见，符合已声明 R-03；恢复输入后迁移可继续；没有注入真实 S3 `Delete` 故障。另见残留旧对象的假清理 P1-07。 | [逐步退出码、SQL/物理证据][m09] · [故障演练入口][m-fault] |
| P1 后 `backup.sh` → `restore.sh` 到新隔离卷；另在空库 `0001→0009` 后 seed、比较重跑 | 备份/恢复 **0/0**；迁移及两次 seed **0/0/0**；严格快照比较 **1**，排除时间戳后 **0** | 迁移后恢复重验 6 份 tarball+manifest、3 份物理 tgz、13 摘要/22 引用、固定包和私有预览字节；旧归档重新公开也被恢复后复现，故**恢复成功不代表权限正确**。空库 16 作品/19 版本、61 对象/74 引用；重跑仅刷新 16 个 `works.updated_at`，对象/引用稳定，不是字面零写入。 | [P1 备份恢复/旧归档][m10] · [空库][m11] · [空库比较][m11b] |
| `boundaries.sh`（Registry）、`final_probes.sh`（上传/GC/打包/运维）各阶段探针 | Registry 0；上传 0；引用探针 0（记录缺陷）；tar 1；运维见备注 | Registry 源站下架对旧 ETag 回 410 而非 304；同时发现动态标签长缓存、`allowDownload=false` 三入口仍可下载。真实两片 5,243,124 B，缺片/错误摘要和过期拒绝，成功消费后合并对象未删；多版重复内容删除产生 refcount 泄漏；ZIP 中空文件/长 ASCII 文件名返回 500；另有 checkout `make backup/restore` 各 exit 2、S3 离线 `-skip-storage` exit 1。 | [Registry][m12] · [上传][m13] · [引用][m14] · [tarball 边界][m15] · [运维入口][m16] |

### 2.3 真实浏览器 / API

Chromium `158.0.8127.38` 使用评审 nginx 和真实 API、隔离 owner/reader/admin/guest 会话。取证命令 `node review.mjs auto verified`、`auto completion verified`、`auto focus completion focused`、`auto edges focus edge`、`auto final edges final`、`manual compare`（均以 `node review.mjs` 起头）；进程 exit `0` 是**取证完成**，不能当功能门禁绿。早期查错 `textarea`/`alertdialog` 选择器、匹配到别的申诉夹具引起的超时未计入产品失败或覆盖，后来按目标 ID 重验。看 [命令脚本][web-script]、[JSON 汇总][web-summary] 与 [最终浏览器日志][web-final]。

| 抽查 | 实际结果 / 边界 |
|---|---|
| 1440×900 / 390×844 / 320×720 × 中英 × 明暗 | 发现页、稳定文档集与固定预发布网页共 **12 组合、36 首屏**；无空白壳或框架错误浮层，**4 个 320px 英文详情溢出**（文档集 `scrollWidth=352`/网页 `356`）。另抽查 390 作者和读者/申诉、320 管理治理，并操作移动菜单切语言/主题、刷新仍保留。非全浏览器矩阵。 |
| 创建发布、固定版和文档集 | 无类型下拉；自建文档集识别、逐文件预览、正常公开 200、发现可见。分享复制 `versionId` 固定链接；常规固定版保留，撤回来访 404。下载、包和 Registry 对同一正常样本核对 2702B、同 SHA、原始 LICENSE 实际字节；build metadata 的反例另见 P0-04。明确主文档/无主入口提示失真，低位正式版成功文案谎称默认。静态网页 iframe 与 CSS/JS 相对路径、页内跳转已实际读取。 |
| 归档、治理、预发布、社交 | 新归档仍公开可读，可 Fork 出独立私有副本；编辑 409，解档恢复；真实 UI 整体下架（匿名/Registry 410）、作者申诉 201、管理员接受并恢复**原公开归档状态**和原默认版；单版隔离/恢复实走。作品级收藏、点赞、再收藏及跨发版/撤回/可见性变化关系保留。仅预发布不自动选版；Skill Agent 安装确认有效，但网页整包下载没确认、默认空版页无收藏入口。关注流/个人页只读抽查。 |
| 协议冲突与 manual | 作者可在 ready 手选并落版本 API；但真实未确认首版 `publish=200 → public=200 → guest=200 → 修协议 409`，已公开作品追加冲突版同样 200 并成为默认。manual 初次审批的 UI/票据实际走通；auto 隐藏导航和计数，直达旧审批页面仍可打开。 [后续版原始结果][web-edges] · [manual][web-manual] |

## 3. 确认发现与修复门禁

### P0 · 阻断

| ID | 位置 / 证据 | 触发、影响 | 修复与必须补测 |
|---|---|---|---|
| **P0-01 Registry 活动内容绕过预览隔离** | [registry/handlers.go:294–342,367–379](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/registry/handlers.go#L294)、[nginx.conf:87–100](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/web/nginx.conf#L87)；[安全源码复核][security-source]（静态） | 公开版本文件按原生 MIME 在主站同源内联，未强制附件或 sandbox；关闭独立预览也不关此路径。上传内容若为活动文档且被浏览器打开，破坏主站隔离与会话信任边界。未运行利用。 | 主站返回惰性内容或附件；活动预览只经独立无会话 origin 和沙箱。用无害 HTML/SVG 断言 Content-Type/Disposition、沙箱/主站隔离、关预览行为，HTTP/HEAD/条件请求一致。 |
| **P0-02 主站分发授权与缓存不闭合** | [packages_handlers.go:108–168](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/packages_handlers.go#L108)、[works_access.go:241–261,340–374](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/works_access.go#L241)、[registry/handlers.go:253–287](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/registry/handlers.go#L253)；[源码][security] · [真实对照][m12] | 包 API 直出复用详情读守卫，允许 owner 的私有响应却固定 `Cache-Control: public, max-age=300`，且静态控制流允许治理可读的已下架版本继续出 tarball（与票据拒绝下架不一致）。没有声称已经重用共享缓存。另实测 `allowDownload=false` 回读成功，Registry、包直出、票据及兑换仍都返回完整 205B。 | 元数据读与分发字节分权；三入口统一状态、`allowDownload`、会话与缓存判定，私有/按凭证响应 `private, no-store`。分别补 anon/owner/stranger/admin/Agent、下架/转私/恢复、关闭开关与条件请求的真实 PG/RustFS 断言；若设计不提供该权限，要去掉开关和能力宣称。 |
| **P0-03 存量归档升级时静默重新公开** | [设计:1622](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/docs/publish-model-redesign.md#L1622)、[workstate.go:252–259](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/workstate/workstate.go#L252)、[runbook 预检:15–30](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/docs/p1-migration-runbook.md#L15)；[同路径旧 404、新 200][m12] · [恢复后 Registry 同样出包][m10]（实测） | `0007` 旧归档保留 `visibility=public` 但匿名不可读。使用 runbook 主流程升级，未转换/拦截既有归档；同一固定详情现匿名 200，新 Registry packument 和 dist 200、真实返回 205B。不推断用户环境必有此类存量。 | 迁移一次性先把既有公开归档转私并保留归档/撤销旧票据，或预检硬失败要求处置，不能仅发通知。补基线 0007 归档、升级匿名/API/Registry 与 Studio 提示，同时验证升级后**新**归档仍按设计公开只读。 |
| **P0-04 固定版会静默取另一份制品** | [packages/version.go:76–100](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/packages/version.go#L76)、[registry/service.go:184–217](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/registry/service.go#L184)；[两个不同摘要的正常发布对照][exact]（实测） | 同发 `1.0.0+first`、`1.0.0+second`，Registry 请求 `first` 返回 `second`；撤回 `first` 后作品详情正确 404，但包 API 与 Registry 仍 200 `second`。SemVer 优先级比较忽略 build，不能用作精确身份。固定下载和镜像消费者可得到非指定字节。 | 精确版只按完整规范化标识（仅允许明确的前导 `v` 规则）匹配，不走优先级回退；区分只接受固定版的文件/下载路径与动态标签。补并存、找不到、撤回、隔离、恢复，逐入口断言返回版本 ID、sha256 和实际字节。 |

### P1 · 必须修复

| ID | 位置 / 证据 | 触发、影响 | 修复与补测 |
|---|---|---|---|
| **P1-01 协议冲突确认不是公开门禁** | [works_handlers.go:611–632,775–849,1227–1279](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/works_handlers.go#L611)；[首版][web-final]、[后续版][web-edges]（实测） | auto 读版本的投影没取 `license_source`/`legal_detection`；校验函数又只看默认/最新的单版，已公开作品的发布不调用该守卫。冲突首版和追加版都能被访客读取；发布后 409 不允许再改，作者无法直接纠正。未确认且真的没有声明的版本与冲突版不是同一类。 | 在公开切换（auto/manual 执行）及公开作品发版时，对将公开的所有版本使用同一完整法务守卫；处理旧冲突版本的隔离/替代路径。补首版、非默认版、追加版、manual 审批、未声明正例、确认后发布及发布后不可改。 |
| **P1-02 Registry 仍传播旧版权/协议** | [versionpipe.go:266–315](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/versionpipe/versionpipe.go#L266)、[works_handlers.go:1435–1496](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/works_handlers.go#L1435)、[Registry manifest:235–250](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/registry/handlers.go#L235)；[API 实测][legal] | 创建时生成清单。作者在 ready 明确从 MIT 改为 Apache-2.0 并改版权；公开详情和包解析是新值，Registry manifest 还是 MIT/旧版权。tarball/原 LICENSE 的实际字节及 304 正常，不能靠 SHA 校验发现协议错配。 | 在变更后或发布事务中重建并原子更新 manifest/引用，保持 tarball 内容不变；对既有候选清单做修复策略。测试 API、下载说明、Registry/MCP 的同版本快照一致，原文件 hash 不变；另补 ready 后首发前改 slug 的清单 canonical 名（静态风险，未单独复跑）。 |
| **P1-03 私有/治理读缺少 scope 和受控调查** | [works_service.go:70–81](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/works_service.go#L70)、[admin.go:393,641–668](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/admin.go#L641)、[契约:298](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/docs/api-contract.md#L298)；[安全源码][security]（静态） | 普通管理员角色被映射为治理读者，即便其 Agent 委托只有 `read`；作品 `moderation` 用角色而非 admin scope/案件授权，存在私有状态差异，并把完整内部理由给作者而非摘要。未发现 P1 承诺的限时限目标 break-glass 路由、审计及后台提示。正常私有详情仍拒绝非 owner；没证实普通成员可发管理写。 | 分离普通读、治理读、案件调查与对作者摘要；管理员角色 **且** `yaji:admin`，私有再限目标/理由/期限/审计和只读范围（通知可按 P2 例外）。补 Cookie 与 read-only/admin Bearer 六状态矩阵，断言未授权不可区分存在性、审计记录真实。 |
| **P1-04 默认公开缺同步凭据门禁** | [设计:264–275,306–313,1720](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/docs/publish-model-redesign.md#L264)、[pipeline:143–179](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/version_pipeline.go#L143)、[发布:1243–1279](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/works_handlers.go#L1243)、[0008:168–170](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/migrations/0008_p1_publish_model.sql#L168)；[检索原文][static]（静态） | 有格式和结构校验、隔离状态；但 `scan_state` 预设 `passed`，未找到真实同步高置信凭据检测入库或公开守卫。它不同于明确后置的异步恶意软件引擎。未用真实凭据做测试。 | 为上传、Git 导入和现有版本的公开转换共用同步检测；私有给位置和警告，公开阻断且不吐秘密。用合成无效夹具断言告警/阻断、发布与恢复负向及审计。直至实现或正式裁决，不签公开放行。 |
| **P1-05 严格 e2e 假绿、证据错绑与路径票据未脱敏** | [p1-e2e.sh:188–219,369–409,434–445,2452–2467](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/scripts/p1-e2e.sh#L188)；[无 admin 对照][no-admin] · [票据只报计数][token-count] · [测试审计][qa]（实测/静态） | `STRICT` 不看关键 SKIP、Fork 前置亦可跳；直接入口 126；管理队列多只看 200。N08.2–N08.7 的 `last` 元数据在各轮复用管理员 OAuth 回包，不能证明逐步 MCP；预览仅 200/CSP/no-store、不验正文。脚本说明不落票据，但新旧 N11.2/N11.3 各留一个未脱敏 URL 路径票据，仅报告计数、不展示值。 | 严格入口统一且 fail closed，仅白名单允许 N09.5/N10.5；缺凭据/夹具、证据错误即非零。每个动作单独落脱敏路径、状态、字节摘要；禁密钥 xtrace，清理历史脱敏问题，验证票据 TTL/撤销。用错误管理员凭据、错误状态/正文、输出失败等负向控制测试门禁。 |
| **P1-06 集成/冒烟默认入口可能操作开发数据** | [test-integration.sh:6–36](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/scripts/test-integration.sh#L6)、[integration_test.go:56–99](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/integration_test.go#L56)、[smoke:1978,2086–2115](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/cmd/yaji-smoke/main.go#L1978)；[测试审计][qa] · [实际隔离重定向][bootstrap] | 集成只要求库名包含 `test`，fixture 会迁移、TRUNCATE；建桶的网络固定且错误被吞，单改 DSN/S3 URL 不能证明隔离。e2e 默认 8088 且清证据目录；smoke 实际向 seed admin 发停用并忽略清理结果。独立评审没触及开发资源。 | 要求带一次性隔离项目/网络、专属最小权限凭据、显式 allowlist 与唯一输出目录；拒绝可碰既有资源的默认值。严格校验建桶和清理；用脚本测试拒绝共享目标、未授权停用、失效依赖与重跑隔离。 |
| **P1-07 批回填可以成功退出但并未处理完** | [migrate.go:170–213,613–657](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/migrate/migrate.go#L170)、[registry/artifacts.go:246–261,292–317](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/registry/artifacts.go#L246)、[migrate-storage CLI:63–110](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/cmd/yaji-migrate-storage/main.go#L63)；[故障矩阵][m09]（实测/静态） | `-limit 1` 在仍有缺 dist 的版本时就 exit 0、宣布 schema 收紧；作为中断残留对照人工放回的一个旧 key，被下次常规回填跳过（exit 0），只对指定版本重跑可清，`removedLegacyObjects` 以计划 key 数计，dry-run 报 16、实物仍 16（[JSON 对照][m-dry-report]）。指定已带 dist 的版本走“仅清理”，不回验新对象完整性（R-13，旧 review 已记，不是已接受的 R-03）。普通存储失败也只做单版回滚，不能把整批写成原子回滚。 | 单列 `remaining/migrated/verified/deleted/failed` 与可重试清理清单；只有全验完且实际旧 key 为 0 才签署。删旧前实际回读验证 dist/manifest/文件，处理存量已有 dist、注入删除失败/分页与对象不可达，证明失败时不丢最后可恢复的副本。 |
| **P1-08 引用失衡，日常 GC 交付不闭环** | [work_lifecycle.go:130–165](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/work_lifecycle.go#L130)、[registry/blobs.go:94–106,221–267](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/registry/blobs.go#L94)、[迁移 CLI:24–28](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/cmd/yaji-migrate-storage/main.go#L24)；[PG/RustFS 已实测引用差异][m14] | 写入以每个版本/文件计数，删作品却对整作品只减同摘要一次：实测三个共享摘要应 `1`、实际为 `3`。不是 R-03「未登记对象」。runbook 指向的命令 `-h` 没有 GC 模式。另候选选择与 S3 删除之间无防止新引用的锁/代次，属于未施压验证的并发丢对象风险。 | 对引用定义统一基数，提供重算/对账与有护栏的 GC 命令；合适互斥或两阶段回收。补跨版本/跨路径同内容、删除顺序、归零实删、写入/GC 并发、短失败保留行。 |
| **P1-09 安装/解析的标签与包名生命周期不一致** | [packages/version.go:31–38](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/packages/version.go#L31)、[mcp_backend.go:466–491](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/mcp_backend.go#L466)、[works_handlers.go:562–568,874–897,1585–1627](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/works_handlers.go#L562)；[契约检索][contract-source]（静态） | 包 `@next` 用 SemVer 后缀兜底，可能与显式 `prerelease=false` 和 Registry 分叉；MCP `get_work(packageRef)` 不按同一方式解析标签、旧别名。删除后没有墓碑，availability 只查当前/有效别名；新 Fork 已写 `published` 却不锁 slug；普通改名 180 天与文档例外 90 天未统一。 | 共用规范解析器，显式标记优先；占用、删除、别名、锁定统一事务策略。补 `@latest/@next` 跨入口、带标签旧别名、删后墓碑不能复用、Fork 改名 409 与过期测试；精确路径另见 P0-04。 |
| **P1-10 MCP 55 个，不等于动作全量** | [server.go:108–119,168–186](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/server.go#L108)、[mcp_p1_tools.go:69–78,107–144](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/mcp_p1_tools.go#L69)、[静态工具/dispatch 表][tool-inventory]（静态，真实 tools/list 证实计数） | 55 个唯一名都有 dispatch，`read=15/social=4/feedback=4/publish=18/admin=14`，但无 owner 提交申诉/删除作品/读单作治理等工具，后台作品列表、Registry 健康、精选/成员处置未映射；settings 无 summary/首次发布前的 slug。E2E N08.4 只断言 14 个指定名。没有明显“去 Web”文案不等于能在 MCP 办完。 | 建立 HTTP 与 MCP 的动作/角色/scope 对照，补契约承诺的入口；以 OAuth 真实工具跑下架→作者申诉→管理员处置→作者复核，包括不足 scope、失败 nextSteps、无 UI 流程。 |
| **P1-11 MCP 状态失败仍可能改数据，auditId 不是真审计** | [mcp_p1_tools.go:399–434](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/mcp_p1_tools.go#L399)、[idempotency.go:72–79](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/idempotency.go#L72)、[server.go:492–515](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/server.go#L492)；[契约源码][contract-source]（静态） | `set_work_settings` 先提交设置再切可见性，第二步 4xx 时即便带 key 仍可能提交第一步并缓存失败；治理包装把 `wma_` actionId 回填成 `auditId`，真正审计是 `aud_`，写失败路径只记日志。现有测试只看不为空。 | 一个原子领域操作或明确禁止混合；返回可定位的真实审计 ID、事务内联结治理与审计。补失败后状态不变、成功审计不新增、同键异体 409，并按 `auditId` 回查真实行/注入写审计故障。 |
| **P1-12 事件维度及采集入口有缺口** | [analytics/record.go:42–74](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/analytics/record.go#L42)、[visitor.go:45–56](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/analytics/visitor.go#L45)、[preview/server.go:211–225](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/preview/server.go#L211)、[transfers.go:954](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/transfers.go#L954)；[同槽 A/A/B 实测][exact] · [静态][security] | 同一账号同作品同 30 分钟槽读 A/A/B，浏览实际 +2（应 +1）。登录 HMAC 仍混入 IP/UA；事件表的确不落原始 IP/UA/Cookie，仍有 `actor_id`。安装只在票据入口写，直出/Registry 漏计；预览过滤/短写不全；仓内未找到 30 天原始事件及 seen 到期清理。MCP 工具实际无 Web 浏览头，不能外推任何 Bearer 请求不计。 | 将每种去重维度和事件归因分开；统一成功兑换/直出采集，明确 Range/304/失败语义、去重/留存任务。补同槽跨版、跨日/入口、owner/admin/Agent、预取、写失败仍服务、到期删除。 |
| **P1-13 权限改变后侧面元数据仍暴露** | [works_access.go:500–526](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/works_access.go#L500)、[packages.go:191–208,283–298](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/packages/packages.go#L191)、[works_handlers.go:599–605](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/works_handlers.go#L599)；[安全源码][security]（静态） | 作品收藏标 `readable=false` 却返回实时完整卡片，转私后新摘要/新版本线索不会被遮蔽；包解析先匹配私有别名/版本再鉴权；已公开位的幂等返回在 owner/状态守卫前，下架作品卡片可因此暴露。这里只确认读边界，不推断可写。 | 返回不可读占位或公开时快照，所有入口先鉴权后处理别名/版本，幂等分支也过角色/状态守卫。补同响应体不可区分、转私后新增信息不出现、下架后新互动拒绝但仍可清理收藏。 |
| **P1-14 manual 与审批/质量入口未完全收口** | [works_handlers.go:598–639](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/works_handlers.go#L598)、[admin-layout.tsx:17](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/web/src/features/admin-layout.tsx#L17)、[admin.tsx:413–448](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/web/src/features/admin.tsx#L413)、[server.go:150–165](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/server.go#L150)；[复开放][manual-reopen] · [Web][web-summary] | `manual` 未按 `ever_public` 限定首次，复公开仍 202；auto 导航和计数正确，但直达管理审批页仍渲染，审批 HTTP/MCP 注册也不按模式裁剪。保留旧 report 治理兜底是允许的；旧 `quality` 管理 tab/API 在候选仍存在。§10.6 保留 `quality` 计数、与本评审要求「无旧质量队列」不是一回事；不要把维护者历史反馈全部误报。 | 确认首次与复公开规则，服务端、MCP、路由、导航同一开关；旧审批审计历史与可操作队列分离。删旧管理质量队列或明确裁决仅保留只读兼容页；保留旧 report，补两模式的直达/队列/权限/历史回归。 |
| **P1-15 存量运维命令不能按 Runbook 原样使用** | [Makefile:143–151](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/Makefile#L143)、[backend/Dockerfile:27–32,58](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/Dockerfile#L27)、[回填:50–62](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/cmd/yaji-backfill-p1/main.go#L50)、[runbook:15–52,73–79](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/docs/p1-migration-runbook.md#L15)；[运维实测][m16] | checkout 的 `make backup`/`make restore` 默认找 `scripts/docker-compose.yml`，皆 exit 2；传显式 `--compose` 的发行拓扑实际恢复成功。`-skip-storage` 仍先连 S3/EnsureBucket，S3 不可用时实测 exit 1；容器 app 不打包两个迁移工具；旧列验证 SELECT 无法把“列已删除”当通过。原有内网验收仍读取 `packageSha256` 且期望 auto 首次 202（静态，未跑）。 | 提供完整离线路径和正确 wrapper/默认路径，按原样连跑并验证摘要恢复；让 skip 真的不依赖 S3 并明确不能发布，修 SQL 及内网验收，补旧版备份→迁移→校验→恢复。 |
| **P1-16 可用包被内部错误拒绝** | [registry/blobs.go:50–53](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/registry/blobs.go#L50)、[dist.go:201–214](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/dist/dist.go#L201)；[真实归档样本][m15] | 合法 ZIP 带一个空文件，管线进 blob 写入返回 500；合法 105 字节 ASCII 单段名错误选择 USTAR，也返回 `500 dist_failed`。同样的文件形状可能使迁移报错；不属于路径穿越、符号链接或超限拒绝。 | 允许写合法空文件 blob，或定义并早验拒绝条件；按 USTAR 实际可编码边界选择确定性 GNU 扩展并明确格式。补零字节、长段/多段、中英文路径、tarball 字节与低风险错误码矩阵。 |
| **P1-17 动态 Registry URL 被缓存成不可变一年** | [registry/handlers.go:225–250](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/registry/handlers.go#L225)；[实际响应头/下架条件请求][m12] | `latest` 等走与精确版同样 `max-age=31536000, immutable`；`latest` 本身会换版本，缓存可保持旧默认/下架前清单。源站下架后对旧 ETag 正确返回 410，不证明浏览器/共享缓存会回源。不是“镜像 P2”的问题。 | 动态标签短 TTL/重验，安全状态敏感的现有缓存时窗做清除或声明；按标签/精确版/manifest/dist/files 分层。补真实缓存代理的升级/下架/转私/隔离与 ETag 条件请求。 |
| **P1-18 已消费上传的原始包不会被回收** | [works_handlers.go:1172–1208](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/works_handlers.go#L1172)、[transfers.go:276–291](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/transfers.go#L276)；[PG + 实际桶快照][m13] | 真实 5,243,124 B ZIP 两片合并成功，版本消费 201，二次消费 409，分片已删；把会话置过期后触发现有清理，未用对象从 1→0、`used` 的合并对象仍 1。清理还反复选最旧未标清理行，存在常驻窗口不前进风险（静态）。原上传不长期保存的约定失效，扩大桶、备份与隐私存量。 | 在版本提交后做可重试清理并记录完成，不反复占前 20 条；避免失去幂等证据。补真 S3 消费/到期/分页和并发消费测试；对齐传输、S3 读取与可发布大小上限（32/100 MiB 未测）。 |

### P2 · 建议（不单独阻断，但不能记全过）

| ID | 位置 / 证据 | 触发、影响 | 修复与补测 |
|---|---|---|---|
| **P2-01 票据并发撤销覆盖未知** | [works_access.go:241,380](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/works_access.go#L241)、[transfers_p1_test.go:585–588](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/transfers_p1_test.go#L585)；[安全源码][security] | 正常兑换按状态拒绝；撤回是终态。签发判断和 INSERT 分离，可能与批量 revoke 交错；恢复测试实际上签新票，没有证明旧 URL 永久失效。该竞态只静态见到窗口，并发复现**未验证**。 | 锁内重验/引入授权代次；同一旧 URL 跨转私→再公开、下架/隔离→恢复，以及签发/治理并发验证；所有角色与预览/下载并行各自检查。 |
| **P2-02 320px 英文详情裁切；低位版本 Toast 假成功** | [work-detail.tsx:164–187](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/web/src/features/work-detail.tsx#L164)、[studio.tsx:385–394](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/web/src/features/studio.tsx#L385)；[矩阵][web-summary] · [Toast 截图][web-toast] | 4 个 320 英文样本横向溢出；先发 2.0.0 再发 1.0.0，API 仍以 2.0.0 为默认，Studio 却提示 1.0.0 成为默认。 | 版本/工具栏可收缩换行；用返回的 `defaultVersionId` 决定文案。补 320 英文长标题/版本、明暗和补发低位版本断言。 |
| **P2-03 文档集入口/预发布/收藏文案不可信** | [work-detail.tsx:92,415–431,474,514–523](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/web/src/features/work-detail.tsx#L415)、[preview-sample.tsx:113–122](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/web/src/features/preview-sample.tsx#L113)、[i18n:186,1447,1559](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/web/src/lib/i18n-messages.ts#L1447)；[Web 实测][web-summary] | 有显式主文档却提示没有；无主文档的“新窗预览”进 409；预发布网页整包无二次确认（Skill 安装有）；仅预发布默认空版页无收藏入口；登录门槛中英仍说收藏固定版本。归档旧反馈表单允许填，到提交才拒绝 409。 | 按服务端入口和能力驱动 UI，文档集无主入口走目录沉浸视图或不提供死路；统一预发布确认、作品级收藏与归档只读。用真实浏览器断言确认前无下载、无主/显式入口、归档隐藏写表单、收藏留存。 |
| **P2-04 Studio 的候选、作品法务默认值和后续设置** | [api-mapping.ts:259–280](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/web/src/lib/api-mapping.ts#L259)、[studio.tsx:443–448,922 起](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/web/src/features/studio.tsx#L922)、[legaldoc/discover.go:724–773](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/legaldoc/discover.go#L724)；[Web 实测][web-summary] | 只有预填项而非并列候选，刷新丢证据；样本版权误把 Apache 正文当持有人。Web 设置没有作品级协议/版权默认值控制，测试卡仅摘要/Fork。 | 将检测结构从版本详情重新载入并展示完整候选/证据；修版权匹配；接作品默认设置且不改历史。补刷新前后、自动填与作者明示分离、多版权行、修改默认后只影响新版本。 |
| **P2-05 回包、旧字段拒绝、类型及文档不一致** | [api-contract.md:199,219–222,502,515](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/docs/api-contract.md#L502)、[mcp_backend.go:258–265](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/mcp_backend.go#L258)、[works_access.go:72–82](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/works_access.go#L72)、[works_handlers.go:480–508,840–843](/Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p1-publish-model/backend/internal/api/works_handlers.go#L480)；[契约源核对][contract-source]（静态） | MCP 成功封装实际 `object/objectId/status`；未知工具/RPC 参数与业务错误需区分，不能都声称有 nextSteps；收藏的旧 `versionId` 仅在字符串非空拒绝，P1 D-01 是显式出现即拒绝。作品仅按当前有 `published` 判定类型确认，撤完可规避；未校验合并后 `kind/docSubtype`。历史 §5/§6、制品文档仍列旧名/`dist.tarball`；旧生产路由声明实际已删。 | 冻结线协议与业务、RPC、OAuth 错误三层；清除旧契约样例，按字段存在拒绝，类型确认以曾发布为准、校验最终组合；补旧请求、全撤回和跨入口错误语义。 |

## 4. 对原评审的复核与差异

| 待验证声明 | 本次判定与证据 |
|---|---|
| `verification/p1-acceptance.md:20–30,67–78` / `review/p1-final-review.md:13–23,142–153`：门禁计数、功能签署 | **计数重现；总体签署推翻。** `verify`、真集成、两个 smoke、Bash E2E 正常轮与原报数一致，裸执行 126，负控 11 跳过仍 0。新的独立反证为 P0-01～04、P1-01～02 等。不是指历史日志造假；原 `/tmp/p1-final-*` 的历史执行条件未独立认证。 |
| 原验收把 N03/N04/N06/N08/N10 当成完整验收场景 | **具体覆盖声明被推翻。** N03.4 未兑换票据/未 Fork，N03.5 主要测编辑；N04 多队列只验 200，不实际跑 manual/单版隔离，拒签处任意非 2xx 可满足；N06.3 没请求旧别名；N08.5 又看工具清单，N08.7–9 真跑单文件链路，不是 Agent 多片续传；N10.4 只测 private，N10.3/N11.2 确实查到下载字节 SHA，不能整体称“只看 200”。具体入口、行号及逐项原始计数见 [测试审计][qa]。本轮另用真集成/浏览器覆盖了其中一些，不回填进 E2E 分数。 |
| `review/0008-migration-review.md:27–41,90–137`：DDL、旧列/审批删除、收藏和回填范围 | **核心夹具复验。** 0008 [实算 SHA-256][sql-hashes] 与冻结 `c071f6e9…` 一致；本轮有 0007、0009 和事务失败前后快照；旧列 6→0，旧 pending 去除、收藏/feedback 保留、slug 最终 NOT NULL，正常重复执行不改对象。旧报告单独手工执行 0008 两遍后保留新 manual 行的历史操作未原样复跑；本轮重复的是当前迁移器/回填，不能把它混称为单 SQL 全分支。 |
| `review/p1-gap-review.md:147–195,260–302`：预审的假通过、风险与批次收口 | **部分成立、部分已修。** `verify` 在无依赖时跳过集成、部分弱断言、忽略清理错误仍在；本次实际集成三个 skip 均为 LDAP，没有 P1 大面积跳过。原“缺预览候选 Docker 静默跳过”在当前入口已收紧；当次 Docker 全量 smoke 显式启用。迁移非零/同名旧 SQL 列的早期阻塞已修，不消除新样本的旧归档、批量与引用问题。 |
| `review/p1-api-review.md:53–78` 及 `review/p1-final-review.md:56–81,119–126`：治理/票据/固定版/空值 | **普通路由部分证实，不能泛化。** 原 `TestWorkCardNullShape`（显式可空字段）和重点 API 回归在 [本轮集成][integration] 确实执行；默认发布、常规 SemVer、会话票据兑换、归档和治理正常链路重现。固定身份跨 build 被反例推翻，管理写的角色/scope不能外推所有治理读或直出；无 action 的 `quarantinedAt` 查询回退 `coalesce(a.created_at,v.created_at)`，不是文档所称固定为 null，无 action 脏数据端到端仍未验证。 |
| `review/p1-registry-review.md:19–33,100–120` / 终审 R-01、R-03、R-04、R-02、R-11 | **R-01/R-04 单版失败非零、源旧文件不删；R-03 确为已记录例外。** Registry 基础 ETag、公开/私有/下架及正常 byte/digest 有真证据。旧“引用释放已收口”对多版重复摘要不成立；R-11 的受控删除失败保留行测试跑了，生产 GC 执行与并发没因此证明。R-13 虽已记为低风险，本次不接受它作为删最后一份旧源前不校验的理由。 |
| `contract-audit-p1.md:73–122,129–138,159–169`：Registry/事件/MCP 契约无阻断差异 | **表面形状和 55 数量可核实；全量无阻断推翻。** §10.9 表是 46（43 常规 + 3 manual），另外 9，不是表外 12；46 个声明 scope 匹配并不代表全部领域动作可用。增量实测推翻固定构建、同槽跨版去重、法务快照；静态发现 scope 和幂等/审计差异。旧路径注册撤回与旧响应字段的代表样本确实删除，不把文档陈旧误称旧接口仍注册。 |
| `p1-migration-runbook.md:15–52,65–79,100–116` 及旧迁移/浏览器“全 PASS” | **正常迁移和两方向恢复做实； runbook 不完整。** dry-run 前的 schema 真实落库，本来就有说明；按命令跑的 `make backup/restore` 与 skip-storage 离线行为失败；小批部分提交、残留、归档重新公开与合法对象边界需修。浏览器正常链路成立，但 4 个 320px 英文样本、冲突和其它 UI 反例使“全 PASS”不成立。旧截图/历史运行未被当作新证据。 |

## 5. 范围内必查点：已证边界与未验证

| 必查点 | 本轮承认的证据；不承认的外推 |
|---|---|
| 1–2 发布、默认/预发布 | 普通 auto/manual 正常路径及下架不走审批，用 [两模式 API][auto-manual] 和独立浏览器；真集成 `TestP1DefaultLatestPrereleaseResolution`、`TestVersionQuarantineAndRestore` 与 N02 普通版覆盖默认/回退/仅预发布基础。复公开、标签跨入口、固定 build、获取确认有反证。 |
| 3–5 包名、类型、法务 | 单测/集成/HTTP 有拼音、重名、availability、常规锁定，真 Registry 别名夹具和包 API 单元别名；无类型下拉，抽样 single/collection/site/bundle、原文件、默认和 SPDX 管线。墓碑/Fork 锁名、显式标签、候选/两类法务失败不签。**未验证：**实际安全改名的审批/通知、别名 TTL 跨日、所有 SPDX/NOTICE 边界和源码包变种。 |
| 6–7 存储、Registry、上传 | `TestGoldenHash`/`TestTarballStructure`、[旧/新对象摘要账本][m-ledger]、实际 tarball 解包与字节、正常 304、读边界和无公共全局 blob 路由；真 PG/RustFS `TestP1UploadMultipartResumeAndComplete`（缺片/乱序/续传）、`TestP1UploadSingleChecksumAndReplay`、`TestP1UploadExpiredAndCrossSubject`、`TestP1UploadQuotaAndExpiredObjectCleanup` + [存储上传对照][m13]。完成上传不等于已发布制品，真正 dist 在完成上传后创建 ready 版本时读回验证，未观察到缺片即可成版。P0-01/02/04 与 P1-07/08/16–18 仍未收口。**未验证：**生产容量、32/100 MiB 与超时全边界、并发 multipart 重试、录入/回收竞争。 |
| 8–9 治理、后台与六状态 | 状态单测覆盖三个公开、三个私有有效状态；真集成 `TestGovernanceTakedownRestoreAppeal`、`TestAdminGovernanceReadTakenDown`、`TestAdminAppealsAndModerationShape`、`TestP1DownloadTicketRevalidatesState` 及浏览器核实典型角色与写边界：owner/stranger/anon/admin，公开归档、下架/恢复、申诉、隔离。404 配置在集成里改 config 有抽样，不是完整 404 独立部署全路由矩阵。**未验证：**六状态×每类 scoped Bearer×全部入口、全部并发、全部申诉拒绝/超期组合。正式 break-glass 缺，不是只欠跑。 |
| 10–11 MCP 与事件 | 真实 OAuth、tools/list、单文件 Agent 主线、普通 scope 拒绝及真 `TestP1MCPAgentFullFlow`；成功下载同日重复、同版同槽/owner 排除样本有 `TestP1AnalyticsDedupAndOwnerExclusion`/smoke，与 A/A/B 反例并存。真正 MCP handler 不标 Web 有静态证据。**未验证：**两个真实宿主 Agent 客户端、角色动作穷举、跨日/跨客户端真实流量、真实 DB 事件故障注入、代理下的访客分桶。 |
| 12–14 Web、回归、测试真实性 | §2.3 的实际桌面/移动样本、旧对象物理 16→0 的正常演练、Bash 两轮与 smoke 真执行。常规下载摘要、转私/撤回与顺序票据护栏由指定集成/HTTP抽查；不能外推相同票据的撤销跨恢复和竞争。**未验证：**跨浏览器/无障碍组合、关注写入、生产网络共享缓存实际重用、正式内网 `make intranet-acceptance`、大规模存量和真实生产库治理历史。 |

## 6. 已知限制与残余风险

- **认可且已在设计或裁决标注：** P2 Issues/新举报/通知，用旧 `feedback.kind=report` 与治理/申诉作为兜底；P2 镜像 proxy/sync；P1 预览只保证单 HTML/简单相对路径静态站（本次有正例）；异步恶意扫描引擎不做但状态/API/队列本轮有实证；双人下架审批不做；P3 日聚合与完整运营看板；开发库可清空重建、无旧客户端兼容。`YAJI_ADMIN_TAKEDOWN_APPROVAL` 在历史配置清单还会出现，但在验收 P2 说明及 §10 配置区可辨；不把功能缺失当 P1 缺陷。旧管理质量入口与同步高置信凭据检查不在这些豁免中。
- **R-03 已如实标注**：版本写 S3 后 PG 回滚可留下未登记孤儿，实测符合；P1 不做桶级扫描。与 P1-08 已登记的引用计数失衡、GC 缺运维入口和 P1-07 失败后的旧 key 残留不同。迁移前后备份正常 fixture 成功，生产级容量、运维故障、并发 GC、长时间巡回备份、外部 LDAP/TLS、离线多架构与 CDN 不在本轮通过范围。
- **部分标注或未如实标注：** runbook 说明了 dry-run 的 schema 写入、批量 limit、已记录 R-13 等，却容易让退出 0 被理解为全部完成；「旧归档转私或通知 owner」不能替代设计里的先转私；`-skip-storage` 的无存储运维说明不成立。没有找到强制统计留存、有效 break-glass 或包名墓碑的发布限制说明。`make -n p1-backfill APPLY=0` 仍展开真实写入参数，虽然 `APPLY=1` 与无参两条文档命令已正确，[参数取证][m-apply-flag]；建议只接受显式 1，并让错误值非零。真正的高风险假成功另见 P1-05/P1-07。

## 7. 最终签署与时间线

**独立签署：REJECT，禁止以本报告签合并/部署。** 首次复审至少需要：

1. **先阻断四个 P0。** 复核分发授权、缓存响应、同源隔离；用 0007 旧归档做升级前后匿名对照；对每个固定 URL 断言完整 SemVer、ID、实际字节和 SHA。静态边界需补防御性负向测试，不做利用演练。
2. **按 P1 计划完成必须修复项**：法务全公开守卫及一致 manifest、scope/break-glass、同步凭据门禁、MCP 动作/幂等与真实审计、包名/事件与后台口径、批迁移完成判定/旧 key、refcount/上传清理与可执行恢复手册，并部署候选版重新核验。任何删减需由交付负责人明确裁决、同步契约并在复审重新签署，不能把它静默并入 P2。
3. **证明验收能变红。** 原样可运行且隔离的 `make verify`、真 PG/RustFS 集成、两种 smoke、严格 E2E 白名单，另保存错误 admin 负控的非零/明确缺项；比对真实响应、旧票据及二进制。复跑 §2.2 的预迁移/后迁移恢复、失败对照和 §2.3 的 320/390/1440 中英明暗关键操作。未重新通过不转签。

**时间线记录（北京时间 2026-12-01）**：12:01 开始、冻结候选与五线分工；12:07–12:19 完成隔离构建/门禁，得到严格 e2e 管理员负向反证；随后确认真实升级、固定版本和版权法务反例、浏览器缺陷；12:40 前后两组隔离栈完成清理（[主栈][cleanup] / [迁移栈][m-cleanup]）；12:57 独立评审签署 **REJECT / 不合并 / 等待修复后独立复审**。评审运行期间及最终结论在当前评审会话时间线记载；原 Agent Teams 的 `team_task_*` 任务板未在本会话暴露，仓库未找到对应可写 task board，未声称同步到原任务板，也未更新其他任务的状态。生产代码、迁移、脚本、测试以及旧报告未改动。

---

### 原始证据索引

下列为机器本地路径；命令使用一次性评审凭据，不含值。迁移可从 [分阶段命令目录][m-commands] 重建，其中 `normal.sh`、`fault-run.sh`、`old-backup.sh`/`old-restore.sh` 与 `p1_backup_restore.sh` 对应上表；`18-evidence-ledger` 对比 DB/对象摘要；[存储专项][m-report] 另列每条阶段退出码、夹具和容量限制。安全边界来自 [专项命令原文][security-source]；API/MCP 来自 [库存与原始源码对照][tool-inventory]，测试真实性另有 [命令、行号、断言索引][qa]。不在仓库复制原始工件。
[env]: /tmp/yaji-p1-independent-20261201.ylY7za/logs/preflight.log
[pnpm]: /tmp/yaji-p1-independent-20261201.ylY7za/logs/pnpm-install.log
[isolation]: /tmp/yaji-p1-independent-20261201.ylY7za/logs/isolated-infra.log
[db]: /tmp/yaji-p1-independent-20261201.ylY7za/logs/verify-isolated-db-and-buckets.log
[migiso]: /tmp/yaji-p1-independent-20261201.ylY7za/storage/logs/isolation-source.log
[verify]: /tmp/yaji-p1-independent-20261201.ylY7za/logs/make-verify.log
[integration]: /tmp/yaji-p1-independent-20261201.ylY7za/logs/make-test-integration.log
[bootstrap]: /tmp/yaji-p1-independent-20261201.ylY7za/logs/integration-bootstrap.log
[smoke]: /tmp/yaji-p1-independent-20261201.ylY7za/logs/make-smoke.log
[docker-smoke]: /tmp/yaji-p1-independent-20261201.ylY7za/logs/make-docker-smoke.log
[stack]: /tmp/yaji-p1-independent-20261201.ylY7za/logs/docker-stack.log
[e2e-direct]: /tmp/yaji-p1-independent-20261201.ylY7za/logs/p1-e2e-strict.log
[e2e]: /tmp/yaji-p1-independent-20261201.ylY7za/logs/p1-e2e-strict-bash.log
[summary-tsv]: /tmp/yaji-p1-independent-20261201.ylY7za/e2e/summary.tsv
[no-admin]: /tmp/yaji-p1-independent-20261201.ylY7za/logs/p1-e2e-strict-no-admin.log
[auto-manual]: /tmp/yaji-p1-independent-20261201.ylY7za/logs/probe-auto-manual.log
[manual-reopen]: /tmp/yaji-p1-independent-20261201.ylY7za/logs/probe-manual-reopen.log
[legal]: /tmp/yaji-p1-independent-20261201.ylY7za/logs/probe-legal.log
[exact-first]: /tmp/yaji-p1-independent-20261201.ylY7za/logs/probe-exact-and-browse.log
[exact]: /tmp/yaji-p1-independent-20261201.ylY7za/logs/probe-exact-and-browse-r2.log
[probes]: /tmp/yaji-p1-independent-20261201.ylY7za/probes/normal-api.py
[static]: /tmp/yaji-p1-independent-20261201.ylY7za/logs/static-and-gate-index.log
[overlay]: /tmp/yaji-p1-independent-20261201.ylY7za/private/compose.isolation.yml
[guard]: /tmp/yaji-p1-independent-20261201.ylY7za/private/bin/docker
[cleanup]: /tmp/yaji-p1-independent-20261201.ylY7za/logs/cleanup-main-lab.log
[token-count]: /tmp/yaji-p1-independent-20261201.ylY7za/logs/e2e-artifact-token-count.log
[m01]: /tmp/yaji-p1-independent-20261201.ylY7za/storage/logs/01-old-fixture.log
[m02]: /tmp/yaji-p1-independent-20261201.ylY7za/storage/logs/02-old-backup.log
[m03]: /tmp/yaji-p1-independent-20261201.ylY7za/storage/logs/03-first-dry.log
[m04]: /tmp/yaji-p1-independent-20261201.ylY7za/storage/logs/04-second-dry-snapshot.log
[m05]: /tmp/yaji-p1-independent-20261201.ylY7za/storage/logs/05-apply-snapshot.log
[m06]: /tmp/yaji-p1-independent-20261201.ylY7za/storage/logs/06-repeat.log
[m07]: /tmp/yaji-p1-independent-20261201.ylY7za/storage/logs/07-old-restore.log
[m09]: /tmp/yaji-p1-independent-20261201.ylY7za/storage/logs/09-faults.log
[m10]: /tmp/yaji-p1-independent-20261201.ylY7za/storage/logs/10-p1-backup-restore.log
[m11]: /tmp/yaji-p1-independent-20261201.ylY7za/storage/logs/11-empty.log
[m11b]: /tmp/yaji-p1-independent-20261201.ylY7za/storage/logs/11b-empty-compare-clean.log
[m12]: /tmp/yaji-p1-independent-20261201.ylY7za/storage/logs/12-registry-boundaries.log
[m13]: /tmp/yaji-p1-independent-20261201.ylY7za/storage/logs/13-upload-boundaries.log
[m14]: /tmp/yaji-p1-independent-20261201.ylY7za/storage/logs/14-gc-boundaries.log
[m15]: /tmp/yaji-p1-independent-20261201.ylY7za/storage/logs/15-tar-boundaries.log
[m16]: /tmp/yaji-p1-independent-20261201.ylY7za/storage/logs/16-ops-boundaries.log
[m-normal]: /tmp/yaji-p1-independent-20261201.ylY7za/storage/commands/normal.sh
[m-fault]: /tmp/yaji-p1-independent-20261201.ylY7za/storage/commands/fault-run.sh
[m-ledger]: /tmp/yaji-p1-independent-20261201.ylY7za/storage/logs/18-evidence-ledger.log
[m-apply-flag]: /tmp/yaji-p1-independent-20261201.ylY7za/storage/logs/19-offline-cli-comparisons.log
[m-commands]: /tmp/yaji-p1-independent-20261201.ylY7za/storage/commands
[web-script]: /tmp/yaji-p1-independent-20261201.ylY7za/webux/review.mjs
[web-summary]: /tmp/yaji-p1-independent-20261201.ylY7za/webux/evidence/summary.json
[web-final]: /tmp/yaji-p1-independent-20261201.ylY7za/webux/evidence/auto-final/run.jsonl
[web-edges]: /tmp/yaji-p1-independent-20261201.ylY7za/webux/evidence/auto-edges/run.jsonl
[web-manual]: /tmp/yaji-p1-independent-20261201.ylY7za/webux/evidence/manual-compare/run.jsonl
[web-toast]: /tmp/yaji-p1-independent-20261201.ylY7za/webux/evidence/auto-verified/09-lower-stable-toast-1440-zh-light.png
[security]: /tmp/yaji-p1-independent-20261201.ylY7za/security/findings.md
[security-source]: /tmp/yaji-p1-independent-20261201.ylY7za/security/source-checks.txt
[qa]: /tmp/yaji-p1-independent-20261201.ylY7za/testaudit/p1-test-audit.md
[contract-source]: /tmp/yaji-p1-independent-20261201.ylY7za/contract/04-source-evidence.txt
[tool-inventory]: /tmp/yaji-p1-independent-20261201.ylY7za/contract/02-tool-inventory.txt
[m-report]: /tmp/yaji-p1-independent-20261201.ylY7za/storage/REPORT.md
[m-cleanup]: /tmp/yaji-p1-independent-20261201.ylY7za/storage/logs/17-cleanup.log
[m-dry-report]: /tmp/yaji-p1-independent-20261201.ylY7za/storage/logs/19b-report-summary.log
[sql-hashes]: /tmp/yaji-p1-independent-20261201.ylY7za/logs/sql-hashes.log
