# 雅集 P1 独立交付评审 · 2026-12-01 · 6093923d

**签署：REJECT。不建议合并或发布；本地已出现合并提交，不应据此推送、打发行标签、升级存量实例或开启公开分发。** 主要门禁用 Bash 能重现既有绿色计数，但原结论不成立：未确认协议的旧版仍被 Registry 公开分发；回填和 `-cleanup-only` 都可退出 `0` 而旧对象仍在；严格 E2E 识别出错误实例 ID 后仍登录并写入。另实测带特权字段的登录响应可被共享缓存，源码确认在线 GC 与写入存在删掉即将被引用对象的竞争窗口。

## 1. 范围、隔离与证据

- 候选 `6093923d43f3015bdbb28c17f6d36906bb93da61`；基线 `a67673c57ef2959c66f659bdaa1731a03bef4d9a`。本地 `main` 已等于候选，`git diff main...HEAD` 为空，故用 `git diff a67673c...6093923d`。`7c7fd17` 到候选无 `backend/`、`web/`、`Makefile`、Compose 行为差异，另新增串行门禁脚本。主工作区中同日针对 `45af72d` 的原未跟踪报告保持原样；本报告加候选短 SHA 区分。
- 以设计 v1.5（24 项决策）、P1 计划及实施裁决、Registry/存储规格、API 契约 §10、Readiness 和迁移 runbook 为依据。五个子评审分别从安全权限、存储迁移、API/MCP、Web/UX、测试真实性取证，主评审复跑并核对交叉反例。历史验收、各 review 与 `contract-audit-p1.md` 是待核声明，不作为本轮通过依据。**实测**指隔离栈可观察结果；**静态**指源码已确认但不声称做过故障/并发/代理复现。
- 临时固定检出：`/tmp/yaji-p1-independent-6093923.0jLz4W/src`；原始日志 **`/tmp/yaji-p1-independent-6093923.0jLz4W/logs/`**，下文 `L/` 指该路径，`R/` 指其父目录。日志是本机临时证据；重要原始行节选见下。Go `1.27.1`、Node `24.19.0`、pnpm `10.12.4`、macOS arm64；按锁文件离线安装依赖。未读取主工作区 `.env`，未联系开发库、桶或栈。
- 集成 runner 自建 `yaji-it-91b37d0c` 网络/容器，PG `58650/yaji_it_91b37d0c`、RustFS `58652/yaji-it-91b37d0c`，一次性凭据，`cleanupFailures=0` 且退出后容器/网络无匹配。另建独立 Docker 项目：auto 主站/预览 `19440/19441`、PG/S3 `56440/59440`；旧库源 `19445/19446`、`56445/59445`；新恢复目标 `19450/19451`、`56450/59450`；manual `19455/19456`、`56455/59455`。同名库/桶 `yaji` 位于**各自的物理容器和独立卷**，仅绑定 loopback，使用新生成的凭据（备份→恢复使用相同一次性凭据）。主测在任何写前自行校验项目绑定和会话实例 ID。Compose overlay 和取证辅助命令在 `R/ops/`，没有修改仓库中的门禁、Compose 或代码。`L/environment.txt`、`L/metadata.txt`、`L/*-scope.json`、`L/dock-stack.log`、`L/manual-infra.log` 是隔离及镜像记录。复跑后四个评审项目的容器、命名卷均已清理，开发栈未停止（`L/review-cleanup.log`）。

## 2. 门禁复跑

目录 `R/src`。主栈设 `YAJI_SMOKE_BASE_URL`、`YAJI_BASE_URL` 为 `http://localhost:19440`，`YAJI_PREVIEW_BASE_URL=http://127.0.0.1:19441`，`YAJI_{SMOKE,E2E}_ALLOWED_ORIGINS=http://localhost:19440`，`YAJI_{SMOKE,E2E}_EXPECT_INSTANCE_ID=yaji-audit-6093923-stack-0jlz4w`，注入本轮合成凭据；strict 设独立 `YAJI_E2E_OUT`。Docker 另设 `YAJI_DOCKER_SMOKE_PROJECT=yaji-audit-6093923-stack-0jlz4w`、`YAJI_SMOKE_FULL=1`。DB/桶类命令只执行到上述已核对的资源。

| 命令 / 场景 | exit | 原始结果与判定 | 原始日志 / 实现 |
|---|---:|---|---|
| `env -i HOME=… PATH=… CI=true make verify` | 0 | gofmt、vet、Go build/test、Web typecheck/test/build；22 个有测试 Go 包，Web **122 pass/0 fail/0 skip**；Vite 大 chunk 警告。本门不算集成或浏览器。 | `L/verify.log`、`L/verify.exit`；`Makefile:176–182` |
| `YAJI_TEST_ISOLATION=1 YAJI_TEST_RUN_ID=audit-6093923-0jlz4w make test-integration`（精简环境） | 0 | 真 PG/RustFS；22 个 `ok` 包、355 个顶层 `PASS`（不含子项），3 个显式 SKIP 均为未配置 LDAP 的 Mock LDAP 测试，0 个 P1 场景在本次日志中 SKIP。Agent 全流程、分片、治理、0010、Registry 实际 RUN/PASS；部分迁移子测试对象端是内存，另有下方独立 RustFS 演练。 | `L/integration.log`、`L/metadata.txt`、`L/result.txt`；`scripts/test-integration.sh:113–193`、`backend/internal/migrate/integration_task32_test.go:317–341` |
| `make smoke` | 0 | **52 PASS / 0 FAIL**；含真实 HTTP/OAuth/MCP、安装去重与分发摘要。 | `L/smoke.log`；`Makefile:139–145`、`backend/cmd/yaji-smoke/main.go:57–79` |
| `make docker-smoke`（镜像从候选构建；seed 16 作/19 版） | 0 | **36/0**；内层完整 smoke **52/0**，未跳过；实取 tarball 计算 SHA-256，核对独立预览响应和 nginx 脱敏日志。 | `L/docker-build.log`、`L/dock-stack.log`、`L/docker-smoke.log`；`scripts/docker-smoke.sh:402–448,551–581` |
| `YAJI_E2E_STRICT=1 scripts/p1-e2e.sh`（直接） | 126 | `permission denied`；Git 模式 `100644`。未执行用例。 | `L/e2e-direct.log`、`L/commands-audit.txt` |
| `YAJI_E2E_STRICT=1 bash scripts/p1-e2e.sh` | 0 | **64 PASS / 0 FAIL / 0 PEND / 2 SKIP**。N09.5（P2 Issues/人工视觉）和 N10.5（物理旧对象）仍是 SKIP，不算过；物理盘点与视觉另取样。N10.3/N11.2 实算 SHA；N11.5 不是有效撤票证明，见 Q-02。 | `L/e2e.log`、`L/e2e-artifacts/summary.tsv`；`scripts/p1-e2e.sh:2649–2725` |
| `bash scripts/p1-e2e-negative-controls.sh`、`bash scripts/p1-isolation-negative-controls.sh`（各用其环境键） | 0 / 0 | **5/5、6/6** 符合原脚本的退出/日志断言。错误管理员单跑 1（55/0/0/11，`ADMIN_CREDENTIALS_MISSING`）。**新增错实例 ID 负控也为 1，但成功登录并创建作品，否定隔离承诺。** | `L/e2e-negative.log`、`L/isolation-negative-configured.log`、`L/e2e-wrong-admin.log`、`L/e2e-wrong-id.log` 及 `L/e2e-wrong-id-artifacts/actions/` |
| `R/ops/legacy-tools legacy backfill -dry-run` / `-dry-run=false`；0007 合成夹具的一份旧文件长度相同、SHA 不同 | 1 / 1 | 3 作/4 版、8 个旧对象；dry-run 真实先迁到 0010，未写回填 slug/dist，8 个旧对象保留；1 个旧公开归档转私、两类票据各撤销 1 张。apply 成功/校验 3、删 6、坏版失败 1 而 dist 仍 NULL、该版两旧 key 保留、slug 尚 nullable（**不是整批回滚**）。 | `L/legacy-fixture.log`、`L/migration-{dry-run,apply}-corrupt.log`、`L/migration-state-{dry-run,apply}-corrupt.txt`；`backend/cmd/yaji-backfill-p1/main.go:54–110`、`backend/internal/registry/artifacts.go:281–324` |
| 恢复正确旧字节后 dry-run / apply / 二次 apply；`yaji-gc-blobs -mode reconcile` | 0 / 0 / 0 / 0 | dry-run 不删剩下两 key；apply 成功和回读 1、删 2、剩 0、`slug NOT NULL`；二次完成/删均 0，SQL+对象列表逐字一致；只读对账 12 引用/0 差异/0 缺行。 | `L/migration-{dry-run-repaired,apply-repaired,idempotent,gc-reconcile}.log`、`L/migration-state-*.txt` |
| `psql -v ON_ERROR_STOP=1` 事务执行 `0009`：非法 `BAD` slug / 改 `good` 后两次 | 3 / 0 / 0 | 真 PG：失败后 `works_slug_format_check` 仍为 0、slug 仍 nullable；修复后约束 1、slug 非空，DDL 幂等。 | `L/migration-0009-rollback.log`；`backend/migrations/0009_p1_schema_tighten.sql:20–59` |
| `make backup ENV=… BACKUP_OUT=… OVERLAY=…` → `make restore ENV=… BACKUP=… PROJECT=yaji-audit-6093923-restore-0jlz4w OVERLAY=…` | 0 / 0 | 迁移后真 PG+RustFS 恢复到新项目。3 作/4 版/12 blobs/10 条迁移/1 转换标记。**4/4 版 tarball/manifest SHA-256，tarball 大小、解包 README 原始字节都相符**；固定版 HTTP 字节与桶相同，旧前缀 0，旧归档匿名详情和 Registry 均 404。初次按 runbook 的 `OUT=` 写到默认目录，按指定 `OUT` 恢复 exit 2；改 `BACKUP_OUT=` 成功。 | `L/backup-explicit.log`、`L/restore-explicit.log`、`L/restore-verified.txt`；首次 `L/backup-post.log`、`L/restore-post.log`；`Makefile:10,165–174` |
| 在恢复副本保留一个合成旧 key；`yaji-backfill-p1 -dry-run=false` / `-cleanup-only -dry-run=false` | 0 / 0 | **均报完成，旧 key 都留下。** 复现 DB 已提交而旧清理仍未完成的状态，未运行进程瞬断/DELETE 错误注入。 | `L/migration-cleanup-verified.log`；`backend/cmd/yaji-backfill-p1/main.go:25–34,73`、`backend/internal/migrate/migrate.go:678–690,737–742` |
| 浏览器 + 真实 API；manual/auto 两套实例 | 非 CLI 门禁 | 候选镜像，无 mock，定向抽查见下。 | `L/browser-*.txt`、`L/manual-transitions.log`、`L/manual-takedown-valid.log`、`L/governance-browser-api.txt`；当前浏览器操作时间线 |

原始输出节选（`PASS` 为脚本计数，不是交付签署）：

```text
ℹ tests 122
ℹ pass 122
ℹ skipped 0
结果：PASS 52 / FAIL 0
结果：PASS 36 / FAIL 0
结果：PASS 64 / FAIL 0 / PEND 0 / SKIP 2（共 66 项）
FAIL N00.1    实例可达 + 夹具存在：实例 ID 不匹配：实际 yaji-audit-6093923-stack-0jlz4w，期望 intentionally-wrong-for-this-disposable-stack（ISOLATION_INSTANCE_MISMATCH）
PASS N00.2    普通用户登录（linjian）
PASS N01.1    创建作品（不传 kind）
旧对象存储迁移：成功=0 已校验=0 删除旧对象=0 失败=0 剩余=0
cleanup-only exit=0 residual:
[2026-12-01 07:53:00 UTC]    76B STANDARD ver_audit_archived/files/README.md
```

### 2.1 浏览器 / API 抽查

| 路径 | 实测结果与边界 |
|---|---|
| 1440 中文深色 → `城市索引` → 章节 | 首屏读到 README；目录打开 `chapters/02-night.md`，显示“夜晚／车站与灯”和固定版 ID；控制台无相关错误。正常下载设置下可用，不外推关闭下载时路径。 |
| 英文浅色，390/320，作者账号收藏 | 操作后按钮有 pressed，真实收藏列表出现所选作品。320 卡片底部 `Document` 和计数图标重叠，390 同一区域文字与计数竞争；不等同于整页横滚。 |
| `仅预发布样例` → 选定固定版；1440/390/320 英文浅色 | 无正式版不自动选预发布，桌面有二次确认；取消返回页面（未抓包证明无请求）；分享给出 `@mingjing/beta-only@0.2.0-beta.1`。**390/320 都无整包入口**；320 详情 `clientWidth=305, scrollWidth=309`。 |
| 创建 → 协议冲突 → 私发 → 公开 → 归档 | 浏览器新建无类型下拉；文件选择工具未把文件注入，改用同栈真实 HTTP 上传（PUT 200、建版 201）；随后 UI 刷新看见候选，未确认版可私发，单版直接公开被拦。加入已确认的干净高正式版后 UI 发布并公开、归档显示 `Archived · read-only`。匿名默认详情 200、旧冲突版详情 404，Registry manifest/dist 200、包字节 SHA 与 DB/ETag 一致并含原始 LICENSE。 |
| 管理员下架归档作品 → 作者申诉 → 驳回 | UI 下架后显示 `Taken down`；作者从详情申诉，仅见公开说明、状态 `Open`。匿名详情和 dist 410。随后真实 API 驳回 200，DB `rejected`、作品仍下架兼归档，**对应审计 0**。接受申诉/恢复有集成和 E2E 抽样，不算浏览器覆盖。 |
| manual/auto | 独立 manual 中版本发布 200，首次公开 202 并有审批 ID；管理员下架 200、匿名 410。留 pending 切 auto 后仍能列出并批准 200，匿名作品 200。auto 总览可见 Registry 健康，隐藏导航并未关闭旧入口。 |

## 3. 发现（级别、证据、影响、修复与补测）

### P0 · 阻断发布

| ID | 位置 / 证据 | 影响 | 修复与复审测试 |
|---|---|---|---|
| R-01 **法务约束未覆盖 Registry 固定版** | **实测** `L/browser-fixture-license.txt`、`L/browser-older-license-public.txt`。`backend/internal/api/works_handlers.go:763–783,871–899,1317–1330`：私发可保存冲突，公开切换只验证 default/latest 中的一版；社区读 `backend/internal/workstate/workstate.go:294–305` 隐藏未确认版本；Registry `backend/internal/registry/handlers.go:353–443` 的清单与字节路径使用不同的分发判断（`backend/internal/workstate/distribution.go:34–65`）。低版社区 **404**，同版 Registry manifest/dist **200**，实际 SHA 和包内 LICENSE 已核。 | 作者未确认的快照仍被公开分发，Registry 对外给出未确认协议。 | 公开切换验证所有会公开的已发布版本，或由所有对外入口一致隐藏不合格版本。将法务/扫描分发资格复用到 metadata、固定版、预览和字节路径。补多版本、manual 批准、回退以及 HTTP/MCP/Registry 各表示，验证作者确认前后同一包。 |
| R-02 **作者专属响应可被共享缓存** | **响应头和特权字段实测** `L/owner-cache-headers.txt`：普通 owner 的公开作品详情含 `legalDetection`，仍标 `public, max-age=30, must-revalidate`，无 `Vary: Cookie/Authorization`；列表也标 public。`backend/internal/workstate/distribution.go:83–90` 忽略 viewer；`backend/internal/api/works_handlers.go:186–246,1005–1033`；`backend/internal/api/works_service.go:689–705`、`backend/internal/workstate/workstate.go:294–305` 确认 owner 未发布版可含正文/来源。未运行缓存转发，未称已泄露。 | 共享缓存可存草稿、私有来源或特权统计；匿名缓存也可能反向干扰授权读者。 | 依身份/权限裁剪的响应及拒绝设 `private, no-store`；只共享完全独立的匿名表示。补真实缓存的两个请求顺序，断言正文、非发布列表与私有字段隔离。 |
| R-03 **回填重试把未验证/未清理当完成** | **残留实测** `L/migration-cleanup-verified.log`：两种重跑退 0、残留 1。`backend/internal/registry/artifacts.go:309–325` 先提交 DB 再回读/删除；`backend/internal/migrate/migrate.go:678–690,737–742` 用 `dist/manifest` 非空判完成；`backend/cmd/yaji-backfill-p1/main.go:73` 未把解析的 `cleanupOnly` 传入 Options；`backend/internal/migrate/integration_task32_test.go:395` 直接构造 Runner。 | 完成报告能掩盖提交后回读/清理失败；可能既残留旧对象，也漏签真实不可读的固定版。后者为代码推论，未破坏已迁移 blob。 | 持久化待校验/待清理状态，接通 CLI 参数并支持清理游标，以字节核验及残留为完成条件。真实 CLI 注入提交后中断、GET/DELETE 失败；确认未恢复不得报完成。 |
| R-04 **在线 GC/对账可丢新版本字节** | **静态** `backend/internal/registry/blobs.go:52–107,387–430,467–498`：写入先 PUT 再登记引用；GC 仅对老的零引用行加锁。重用超期的同摘要时，PUT 与登记之间可被 GC 删掉对象；对账先统计再锁写，也可用旧统计覆盖新引用。`TestBlobsReleaseByOccurrenceAndGC` 实跑，但不覆盖交错。 | 版本和正引用已提交却无物理字节，固定版传输失败；不同于已允许的未登记孤儿对象。 | 修前只准停尽写入（包括离线任务）执行删除和写回。用共同锁把对象写、引用登记/释放、GC/对账保护到提交。真 PG/RustFS 加同步点验证两种交错、引用及实际摘要。 |
| R-05 **隔离门禁没有在第一次写前拒绝错误目标** | **实测** `L/e2e-wrong-id.log`：错 ID 后仍有成功登录和创建，最终 exit 1；`scripts/p1-e2e.sh:552–575,2555–2566`。**静态** `Makefile:176–182` 继承环境，`backend/internal/api/integration_test.go:58–101,143–152` 遗留测试地址会触发迁移/TRUNCATE，`backend/internal/migrate/integration_test.go:31–53` 只需 DB DSN。`scripts/docker-smoke.sh:25–49,266–278,551–577` 外层写前没校验项目是否对应目标 URL/实例 ID，完整模式也可跳过。未用开发环境测试这些边界。 | 误配置可能向错误实例提供凭据、修改数据或触碰开发库；脚本最后非零不等于拒绝。 | 在第一条带凭据/写请求前校验会话、传输目标和渲染后实际库桶归属，违规立即停止；`verify` 禁止进集成，测试自身校验一次性标记；发布强制 Docker 完整模式。补错 ID/正文、错 project/本机端口、遗留 DSN、解析后错误目标的哨兵负控，断言零后续认证、零写。 |

### P1 · 必须修复

| ID | 位置 / 证据 / 影响 | 修复与补测 |
|---|---|---|
| A-01 **下架入口的权限旁路** | **实测** `L/contract-check.log`：同值可见性请求由非作者提交，仍 200 返回下架卡片及简介；不会更改下架状态。`backend/internal/api/works_handlers.go:591–599` 在 owner/状态检查之前返回，同值也可能绕过归档守卫。 | 先验权限和状态再走幂等短路；补 HTTP/MCP 同值、非作者/作者、归档/下架用例，断言无卡片、无写入。 |
| A-02 **治理摘要未约束私有目标及委托 scope** | **静态** `backend/internal/api/admin.go:712–747` 只分 owner/admin，没限制日常管理员的私有目标；`backend/internal/api/mcp_p1_tools.go:54,398–403` 接受 `yaji:read` 复用该分支。从未公开私有作品的存在性有暴露风险，有治理记录时范围更大。 | 作者摘要与管理员治理分流，后者验证 scope、角色和目标；同一管理员分别使用会话/只读 Bearer/管理 Bearer，覆盖从未公开、下架、可读目标和内部理由。 |
| A-03 **私有撤回后仍可预览** | **静态** `backend/internal/workstate/distribution.go:93–118` 私有 owner 在版本状态前放行；签发 `backend/internal/api/works_access.go:302–370`、兑换 `backend/internal/preview/server.go:138–171` 共用；撤回 `backend/internal/api/works_handlers.go:1450–1463` 不撤票。绑定会话仍有效时，私有版撤回不能阻止其旧预览票或新签；公开状态测试不能代替。 | 两处校验都要求允许的版本状态，在撤回事务撤两类票据；同授权上下文、同一旧 URL 先验真实字节，再验撤回拒绝/新签失败/恢复不复活旧票。 |
| A-04 **驳回申诉无审计** | **实测** 浏览器申诉后管理员驳回 HTTP 200、`auditId:""`、DB `rejected`、审计计数 0，作品仍下架（`L/governance-browser-api.txt`）。`backend/internal/api/admin.go:833–877` 过早返回；MCP 可在状态已改变后报 `audit_missing`（`mcp_p1_tools.go:502–523`，静态）。 | 两种决定同事务写审计，仅接受才恢复。补 HTTP/MCP 驳回/接受、真实审计 ID、审计失败仍 open、同键不新增动作。 |
| A-05 **墓碑不约束写入** | **实测** `L/tombstone-check-verified.txt` 作者创建/删除 → availability `false`/墓碑期 → 重建 201、同 packageName、新 work ID。`backend/internal/packages/packages.go:287–308` 查墓碑；`backend/internal/api/works_handlers.go:922–970` 的分配/改名只查作品与别名。再发同 SemVer 会让旧固定包引用指给别的内容（未实测再发）。 | 查询、创建、改名、Fork 共用占名规则并在事务保护；测试墓碑期拒绝/建议、跨 owner、到期释放及旧固定包引用不换包。 |
| A-06 **manual 切 auto 后遗留审批仍可公开；旧质量队列仍在** | **实测** `L/manual-transitions.log`：manual pending 切 auto 仍可列出，批准 200 后匿名 200。`backend/internal/api/approvals.go:40–80,108–126,168–235`、`web/src/main.tsx:40–44`、`web/src/features/admin-layout.tsx:36–41`；auto 主要是隐藏导航。旧质量队列静态可达：`backend/internal/api/server.go:159–160`、`web/src/features/admin.tsx:410–447`；不是允许的旧 **report** 兜底。API §10.6 仍列 `quality` 计数，与本次无旧队列要求不一致。 | 明确切换后的 pending 策略；路由/执行对 auto 同一门禁。移除或书面裁决旧质量队列，修正契约与总览。补 manual 留 pending 切 auto，核对直达页、后台、MCP 与 report 保留；下架不受影响。 |
| A-07 **同键重试被操作自己的成功终态拦截** | **静态** `backend/internal/api/idempotency.go:177–235`、`backend/internal/api/mcp_backend.go:246–313` 泛用当前归档/下架/撤回/隔离状态拦截历史成功；`backend/internal/api/remediation_p1_test.go:978–990` 甚至断言已处理申诉同键返回 `invalid_state`，违背 `docs/api-contract.md:298`。 | 区分动作自身终态、之后的独立越权变化和票据撤销。模拟首次提交后响应丢失，核对重放 operationId/审计计数；确实已失权时仍不得回放敏感结果。 |
| A-08 **MCP 数量不代表全动作；版本、错误和指引不一致** | **实测工具 63；缺口静态** `backend/internal/api/mcp_backend.go:53–63,551–585` 将 `get_work(packageRef)` 的 `@latest/@next` 交给只接受固定版的详情路径，且不走别名；`works_handlers.go:1587–1605` 把重算后的空 default 当未重算，PATCH/MCP 可返回旧值。MCP 注册未覆盖删作品及首发前改 slug（HTTP `server.go:112–115`、`works_handlers.go:505–531`）。`backend/internal/api/mcp_p1_tools.go:688–693` 仍引导去 Studio，未知工具/参数的 RPC 裸错误为 `backend/internal/mcp/handler.go:152–186`。 | 统一 tag/alias 解析，区分已重算为空；冻结动作对照表，补工具和可执行 `nextSteps`，明确协议错误与业务错误的不同形状。真实 `/mcp` 按动作跑正/负例，不只数工具。 |
| S-01 **multipart 上报成功但不能创建版本** | **实测** `L/upload-large.log`：`12,583,184` B 合成 ZIP，3 片 PUT 与 complete 均 200、摘要正确，建版 **400 `invalid_artifact`（10 MiB 上限）**。`backend/internal/api/transfers.go:45–48,130–146`、`works_handlers.go:1159`、`backend/internal/artifacts/artifacts.go:56–62`；`backend/internal/storage/storage.go:104–109` 另有静态 32 MiB 读取截断边界。 | 用同一上限约束会话/合并/消费/读取/Web；不支持的大小在建会话拒绝。实测 >10 MiB、>32 MiB 和公布的最大值，核建版与下载完整字节。 |
| S-02 **分片回滚与过期清理不完整** | **静态** `backend/internal/api/transfers.go:781–810` 在幂等外层事务（`idempotency.go:40–85`）提交前删分片，回滚至 pending 时原片已丢；`transfers.go:198–204,281–318` 只扫最早 20 条，成功不推进，第 21 条后可永远没机会。已消费清理的整改不是这两路。 | 提交后清理；维护过期分页进度和失败重试。注入 complete 结果落库失败后用同键重试，并用真桶造超过两批带对象的会话。 |
| S-03 **源站拒绝不等于缓存及时停发** | **响应头实测** `L/browser-older-license-public.txt` 固定 dist `public,max-age=31536000,immutable`。`backend/internal/registry/handlers.go:134–140,390–460` 使用同策略；`docs/api-contract.md:456` 明定 dist/files 短 TTL。未实测缓存复用；条件请求直达源站不覆盖仍新鲜的缓存。 | 把内容不可变与授权可撤销分开；要求重验，或明确接受可治理的短窗口。真实缓存先暖，转私/下架/隔离/关下载后不强刷仍应拒绝；不承诺追回已下载的离线副本。 |
| S-04 **运维入口参数和恢复目标不安全** | **实测/Make 展开** `L/commands-audit.txt`：`APPLY=0 ALLOW_PARTIAL=0 LIMIT=17` 仍写且不传 `-limit`，`EXECUTE=0` 仍写；实际 `OUT=` 不生效。`docs/p1-migration-runbook.md:19–27,47–53` 与 `Makefile:69–79,165–174` 不符。**静态** `scripts/restore.sh:45–87` 只检查推导卷名，override 实际挂着旧卷时仍可能走 `pg_restore --clean`；未运行错误卷负控。 | 严格验证写开关和 LIMIT，统一变量，示范仅停止写服务不停止备份所需的 PG；恢复依据渲染后实际挂载拒绝旧卷/绑定。一次性哨兵验证在首次破坏性操作前停止。 |
| W-01 **移动端预发布下载入口消失** | **实测** §2.1；`web/src/features/work-detail.tsx:463–495` 通用下载 `lg` 以下隐藏，静态站移动条只保留预览与收藏。桌面的二次确认不能证明移动端修复。 | 390/320 有固定版整包按钮并复用确认；检查取消不请求、确认后 SHA 与 `dist_sha256` 相同，覆盖中英。 |
| W-02 **法务确认没有绑定所选版本** | **静态** `web/src/features/studio.tsx:284–288,447–449,455–495` 只对首个 ready 取法务，但多个版本可点发布；临时上传结果可能跨版本回填候选。当前浏览器只证实单 ready 刷新显示证据。 | 以明确的 versionId 读写法务；发布 409 回到目标版确认。两个不同候选的 ready，刷新后先确认低版、断言高版未改。 |
| W-03 **Web 固定 SemVer/预发布映射不一致，关闭下载会打断文档体验** | **静态** `web/src/lib/api-mapping.ts:317,448,577,1248–1257` 用原串拒绝被 API 正常规范化的 `v` 前缀，显式 `false` 可被后缀推断覆盖。`web/src/lib/version-file.ts:43–57` 公开版优先 Registry，禁下载导致 403 时不走只读文本回退；`web/src/features/work-files.tsx:24–32` 对作者仍可能呈现无效下载入口。 | 前缀统一且保留 build metadata；只在字段缺失时推断。只读文本与下载授权分离。覆盖带/不带 `v`、同优先级不同 build、显式 false、只许读不许下载的公开文档集。 |
| Q-01 **集成产品回归可变 SKIP** | **静态** `backend/internal/api/mcp_flow_p1_test.go:201–211` 在真 PG/RustFS 已就绪时仍会因 `kind_pending`/`invalid_artifact`/`unsupported*` 跳过，`scripts/test-integration.sh:185–193` 只看退出码。**本轮该用例实际通过**，三条真实 SKIP 并非 P1。 | 产品错误应 fail；runner 核验必跑测试名和允许的环境型 SKIP；注入产品错误，外层门禁必须非零。 |
| Q-02 **STRICT 仍可误判已清理、已撤票** | **静态** `scripts/p1-e2e.sh:122–137,2699–2725` 最终检查在 EXIT 清理前，失败计数来不及生效。`2431–2497` 对公开票据未先证明本票可兑，撤回后还遗失原会话，始终拒绝也可满足。**不否定**确实验下载摘要的 N10.3/N11.2。 | 把清理判定放在退出前；补清理失败和始终拒绝票据的负控。同 URL/授权上下文对照撤回或转私前的字节和操作后的拒绝。 |

### P2 · 建议（不单独阻断）

| ID | 证据与影响 | 建议 / 补测 |
|---|---|---|
| N-01 窄屏及旧文案 | §2.1 的 320 英文收藏卡碰撞及预发页横溢；`web/src/lib/i18n-messages.ts:1917–1918,2060–2066` 留有“推荐版本/撤回不回退”和管理员旧审批叙述（Studio 实见旧文案）；英文法务页仍有未翻译提示。 | 320/390 中英深浅下补无重叠测试及用语矩阵；不是 W-01 功能缺失的替代修复。 |
| N-02 预览埋点过滤 | `backend/internal/preview/server.go:178–185,224–238` 未填 `ActorAdmin/Purpose`；`backend/internal/analytics/visitor.go:175–196` 依靠这些字段过滤。主站负控不覆盖独立预览，代理日志留存未验证。 | 传入角色与预取信息、成功返回后计数；真预览站测 owner/admin/预取不入账，普通访客按日；独立核对代理日志留存。 |
| N-03 环境与证据卫生 | 直接执行 e2e exit 126；Bash 能运行。`scripts/test-integration.sh:59–70` 用 `docker rm -f` 而非 `-v`，两基础镜像都有 `VOLUME`，`cleanupFailures=0` 不等于清尽匿名卷。 | 对齐交接命令/执行位；记录本次卷 ID 并定向核验回收，不做全局 prune；稳定保存脱敏证据。 |

## 4. 对既有评审的核验差异

| 原声明或规格范围 | 已证实 / 推翻 / 未验证 |
|---|---|
| `p1-acceptance.md`、`p1-final-review.md` 的旧签署；`p1-remediation-review.md:90–98` 最新签署 | 旧文件自身注明作废。本轮复现最新的主要绿色计数（Bash 入口）与两组负控的退出断言，**不恢复历史签署，也不认同最新“无阻断”**。错 ID 后继续写、程序可把产品失败变 SKIP、撤票/清理断言空洞分别见 R-05/Q-01/Q-02。`p1-gap-review.md` 提到的“verify 存在集成 Skip”不等于本轮 `test-integration` 没真跑；反过来 `verify` 无环境时不能替代专用集成门。 |
| `p1-registry-review.md` / 整改 P0-01、P0-02、P1-17：只读、字节、权限、缓存 | `L/integration.log` 的 `TestP0_01RegistryFileContentIsolation` 实跑（`backend/internal/api/remediation_p1_test.go:124–221`），检查活动内容下载头；E2E N10.1–N10.4 核只读入口、同输入同摘要、源站私有/下架和下载字节；注册中无公共 blobs 枚举。**凭证表示缓存、长缓存停止分发、法务/源站统一资格被推翻**。真实外部代理未验证。 |
| `0008-migration-review.md`、`p1-independent-review-remediation.md` task-32 / P0-03、P1-07/08/15/16 | 真 PG 0007→0009→0010；0009 字段和约束 rollback；归档转私加两票据撤销；回填基本干跑/失败版保留/常规幂等；迁移后备份恢复及 4 版字节实证。`TestBlobsPutEmptyFile`、`TestBuildIsDeterministic` 与 `TestPublishManifestRegeneratedP1_02` 确实运行。**部分存储 PASS 超出证据**：普通修复路径是真的，提交后补清理假完成、GC 并发与运维入口未闭合。 |
| `p1-api-review.md` / `contract-audit-p1.md` §10.2–10.7：默认版、类型、包名、法务、旧字段/路由 | E2E N02–N07 抽样正式/预发布标签和回退、包名拼音/重名/别名/首发锁、`doc/collection`、`site`、`bundle`、LICENSE/自定义、手选保留原文件；`TestExactSemverBuildMetadataP0`、`TestP1_10MCPBuildMetadataExactVersion` 实跑。旧管理员版本 withdraw 真请求 404、`recommendedVersionId` 400 `field_removed`、旧收藏 versionId 400。**墓碑写入、旧版法务、Web 固定选择及 auto 遗留审批**不符合。没有逐个实跑所有旧字段/路由、包名到期/并发、全量 SPDX 头与多样化源码包。 |
| §10.6 / `p1-remediation-review.md` 治理全链、后台及角色 | `TestEffectiveState` 等六态纯函数、真实下架/隔离/恢复用例均执行。实证 manual 首发 202 与直接下架 200、auto 首发现场可见、作者摘要不含内部理由。管理员日常无权改作者内容的通用守卫存在；**特定入口的非作者同值请求、治理 scope、驳回审计及 auto 残留队列**不在原断言覆盖内。未做所有状态×角色×入口。 |
| `contract-audit-p1.md:109–122`／计划的 55 MCP 工具 | 真实 OAuth E2E N08.4 计 **63**；是候选新增 8 工具，不因数量不同就算缺陷。`L/integration.log` 的 `TestP1MCPToolListAndScope` 核无重名、两个旧名缺席、关键 scope/nextSteps；`TestP1MCPAgentFullFlow` 实跑。**全动作、错误、tag、幂等的总声明不成立**（A-02/A-07/A-08）；未逐一调用全量工具或独立客户端。 |
| 事件 / Web 人类入口 | smoke 与集成采样实际验证浏览 30 分钟、安装按日去重、owner 排除、MCP 不计浏览和失败不阻断；`backend/internal/analytics/visitor.go:41–82`、`record.go:43–80` 不写原始 IP/UA。未验证真实日志留存、全部事件边界；预览过滤仍有静态缺口。浏览器证实文档集、收藏、归档、下架/申诉及桌面预发确认，但推翻窄屏下载及无裁切的宽泛结论。 |

## 5. 设计认可限制与未覆盖项

- **属于 P2/P3，不报为 P1 缺陷：** Issues/新举报/通知（P1 旧 `feedback.kind=report` 兜底，P1 计划 D-04）；break-glass（API §10.1 明确后置，日常管理入口仍不能越权）；镜像 proxy/sync/完整 Web 镜像；复杂 SPA 专用预览；异步恶意扫描引擎（P1 仅状态/API/队列，D-06）；双人下架；日聚合和看板。对 0010 归档转换由 runbook 人工通知 owner 的裁决不另报缺陷，但现场通知未验证。限量的高置信秘密扫描不承诺覆盖所有秘密/PII。
- **已文档化不是已验证：** 既有报告的“R-03”是回滚后无 DB 行的 S3 孤儿不做桶级扫描（runbook §3、整改 §4）；不是本报告 R-03/R-04 的已登记/迁移数据问题。`dry-run` 先落 DDL/0010、只回滚后续回填在 runbook §2 已披露，不把它当新增 bug；备份参数示例和停写手册仍有 S-04 缺陷。
- **未验证：** 迁移前备份实际恢复到旧镜像并访问旧固定版、恢复后 owner 登录和独立预览（早期夹具没有可登录旧凭据/网页样例）；存量组织真实数据、远程 Git、LDAP/OIDC、生产 TLS/容量/多架构；代理/CDN 缓存命中、全角色矩阵及并发撤票、在线 GC 交错、恢复错挂载负控、真实对象存储瞬断；全部 MCP 工具逐一正负调用、全部浏览器主题/语言/断点组合、确认下载后的真实浏览器文件摘要。未覆盖的条目不标 PASS。

## 6. 最终签署及复审项

**REJECT；不允许按设计交付，不建议合并、发布或升级。** 本地 `main` 已有候选合并提交，本评审不会回退分支、推送或改实现。复审必须用新的确切 SHA：

1. 修 R-01～R-05 的公开资格/缓存、迁移重跑、GC 与写前隔离；先修护栏，再跑含真实失败注入的回归。未修前暂停线上 GC/写回对账和存量升级。
2. 独立复跑同一正常门禁；为拒绝写入、强制流水线、已解析真实库桶、禁用核心用例 SKIP、新旧票据同授权对照补证。不能只以退出 0 或个数签字。
3. 修权限、审批、墓碑、审计、幂等、MCP/分片以及 Web 的固定版、窄屏下载、读与下载分离；在真 PG/RustFS/真实浏览器对所有相关 P1 负例复审。
4. 重新演练 0007 升级和迁移前后双向恢复：展示实际固定版、敏感状态、字节/摘要和旧对象盘点；覆盖受影响页面的 1440/390/320、明暗、中英。

**任务时间线（2026-12-01，Asia/Shanghai）：** 在本地 Codex 雅集项目当前聊天记录签署与待复审项，聊天标题已标为「雅集 P1 独立评审：REJECT（6093923d）」；未找到可识别的专用 Agent Teams 任务板/既有 P1 跟踪条目。未在公开 GitHub 建单、评论或发布证据。主工作区只新增本报告，不改同日旧报告、代码、迁移、脚本或测试。
