# 雅集 P4 GA · 复评整改独立评审（1c9ca41 / e49f34a / a97b17c）

**评审人：** agent-6（独立只读 reviewer）
**评审时间：** 2026-12-02T22:20+08:00（UTC 14:20）
**评审对象：**
- **产品代码：** `1c9ca41ea231c67f1aeabad069701ed870a18787`（`fix(p4): OAuth 测试客户端显式注册 scope；GC 按真实引用逐候选 fail-closed`）
- **脚本/发布修复：** `e49f34a4f60a76d03b447caee6354bf2f4081a55`
- **当前 HEAD：** `a97b17cfdd88f4edfcac3e7131ed783308a10ded`（`a97b17c` 仅 docs；HEAD 工作树 clean）
- **上游复评：** `docs/review/p4-independent-review-2026-12-02.md`（Codex，候选 `e04a594`，结论 REJECT）
- **基线：** `main@6ebd651`，工作树起点 `a674d48`；迁移 head `0016`

## 结论：**REJECT**

- **P0 = 0**：上游 P0-01（恢复隔离）/P0-02（public TLS）在本次整改中已有代码+真实隔离负控证据，未再发现 P0。
- **P1 = 2（未闭环）**：
  - **P1-01（升级失败自动回退/旧镜像数据回滚）**：正式升级成功路径已修复并有真实旧包（4 列 manifest、无 `verify-install.sh`）证据；但**升级失败自动回退负控明确未执行**，旧镜像（head 15）数据回滚的核对工具仍未解耦，且状态文档把该项写成“已关闭”。
  - **P1-12（最终 SHA 证据可追溯）**：清理后的 QA 证据批次绑定 `785d18c` + **209 个未提交改动**，`ga-evidence.md` 仍把 clean SHA/隔离集成写成 BLOCKED/NOT RUN；引用的 `20261202T125700Z-remediation-neg-full0/` 目录不存在、MANIFEST 含不可读临时文件、ga-checklist 仍保留旧候选的 PASS 数字。不能把它当作最终 clean SHA 的签字证据。
- **数据层面 blocker（不由 reviewer 签收）**：真实 0015 备份仍有 **22 个被版本引用的缺 blob 行、92 个无 dist/manifest 遗留版本（publicImpact 11 个版本/8 个公开作品）**；`verify-storage` 已 fail-closed 列出（exit 1）。需数据所有者修复/重传/具名接受；reviewer 不代签。
- 其余 P1（P1-02/03/04/05/06/07/08/09/10/11）在代码/证据层面已基本关闭，明细见 §2；剩余 P2/P3 见 §5。

> 只读约束：未修改生产代码/迁移/脚本/部署；除 `docs/review/` 本文件外未写任何文件；未对 project `yaji` 执行迁移/清理/恢复/压测；未打印/复制 secret/Cookie/Bearer。

---

## 1. P1 阻塞项（必须补证/修复后重评）

### P1-01（未闭环）升级失败自动回退与旧镜像数据回滚没有可执行证据
**事实（与状态文档矛盾）：**
- `deploy/release/upgrade.sh` 已实现 `rollback_and_exit`：新镜像 render/up/smoke/Image ID 校验失败 → 恢复 env/旧镜像 → 健康 + 旧镜像绑定 + legacy smoke → `rollback.txt`（`rollback_ok=`）并 exit 1。代码审阅未见明显缺陷。
- 但整改证据 `docs/verification/p4/remediation-release-20261202T133130Z/README.md` 的“未完成 / BLOCKED（未写 PASS）”第 3 条明确写：
  > **升级失败自动回滚负控：未执行**（自动回滚代码路径存在：…需破镜像包演练）。
- 而 `docs/p4-remediation-status.md` 的 P1-01 行写“**失败自动回退**；真实旧包→P4→旧→P4 实测”并标关闭——**关闭声明没有对应证据**。
- 全仓库检索 `rollback_reason`/`rollback_ok`：**0 条证据**；无“备份后旧栈启动失败/新镜像 smoke 失败→自动回退成功”的日志。
- 旧镜像数据回滚：`verify-restore.sh` 依赖容器内 `/app/yaji-admin verify-storage`（P4 CLI）；旧镜像没有该命令，因此“旧镜像 + head 15 恢复”无法用现有工具核对。整改证据只有**新镜像**的 `head 15→16 迁移成功`（`remediation-data-…/result.txt`），没有旧镜像 head15 恢复的等价核对。

**必须补测/补证（隔离 project，随机端口/卷，禁止 project yaji）：**
```bash
# 1) 成功路径已有：upgrade-final.log / rollback-final.log
# 2) 自动回退负控（缺）：
#    在隔离旧栈上，准备一个故意失败的新包（坏镜像/健康失败/verify-install 失败/同 tag 不同 ID），
#    执行 upgrade.sh；期望 exit 1，且备份目录 upgrade-evidence/rollback.txt 记录
#    rollback_reason=… rollback_ok=1；旧镜像 Image ID 绑定 PASS、healthz ok、legacy smoke PASS；
#    旧栈仍可用、数据卷未丢；归档 command/run/rollback.txt/health/smoke。
# 3) 备份后服务启动失败负控：备份收尾旧栈启动失败时必须停止在写入前，证据归档。
# 4) 旧镜像 head15 数据回滚核对（缺）：
#    提供与旧版解耦的只读核对（health/表计数/对象 SHA/私有权限），或显式文档化旧镜像的手工核对
#    步骤与实测结果；不得用新 CLI 的“无法读取”当作 PASS/INCOMPLETE。
```

### P1-12（未闭环）最终候选证据不可追溯为 clean SHA
**事实：**
- `docs/verification/p4/20261202T125700Z-remediation/CANDIDATE.txt`：`gitHead=785d18c933…`、`gitDirtyFiles=209`；`EVIDENCE-INDEX.md` 的 1095 文件/MANIFEST 均基于该 dirty 工作树。
- `docs/ga-evidence.md` 仍写：
  - `候选代码：785d18c（工作树含各角色整改未提交改动，git status 208 项；不是 clean 签字 SHA）`；
  - BLOCKED 表：`clean 签字 SHA = BLOCKED`、`隔离集成 = NOT RUN（本轮）`、`其它 owner 的 P0/P1 = BLOCKED`。
- 本次复评冻结的最终候选是 `1c9ca41`（产品）/`e49f34a`（脚本）/`a97b17c`（docs）；QA 批次之后还有 `01f36cd`/`8989e96`/`1c9ca41`/`e49f34a` 等提交，**没有在最终 clean SHA 重新生成一份 CANDIDATE/MANIFEST/全门禁批次**。
- 引用的负控目录 `docs/verification/p4/20261202T125700Z-remediation-neg-full0/` **不存在**（`ga-evidence.md:7,15` 仍引用）；动态 `YAJI_SMOKE_FULL=0` 只在 `gate-selfcheck` 的 `SELF-dynamic-full0` 一条日志里。
- `MANIFEST.sha256` 含 `.MANIFEST.tmp.2044`（1095 行中的第 1 行），`shasum -a 256 -c` 结果 **1094 OK / 1 FAILED（文件不存在）**，exit 1。
- `docs/ga-checklist.md` 的 G12/G13/G16/G17/G18/G19 仍是旧候选数字（security 99/99、docker-smoke 6/6、browser 301、smoke 53/0），未更新为整改证据（security 102、docker-smoke 8、browser 484、verify-install 15/0）。
- 残余风险行仍写“22 个**私有**历史测试作品…不影响公开可分发版本”，与整改证据 `publicImpact=11 versions/8 public works` 不一致。

**必须补证（在冻结的最终 SHA）：**
```bash
# 在 clean 最终 SHA（产品 1c9ca41 / 脚本 e49f34a / HEAD a97b17c）重新生成：
PATH=/tmp/go1.27.4/bin:$PATH make verify
YAJI_TEST_ISOLATION=1 YAJI_TEST_RUN_ID=<UTC>-final bash scripts/test-integration.sh
bash scripts/ga-gate-selfcheck.sh --with-docker
bash scripts/ga-fresh-e2e.sh
bash scripts/ga-security.sh
bash scripts/ga-load.sh
bash scripts/ga-browser.sh
GA_LOG_REDACT_FRONTEND_IMAGE=<final frontend> bash scripts/ga-log-redaction.sh
GA_DOCKER_SMOKE_FRONTEND_IMAGE=<final frontend> bash scripts/ga-docker-smoke.sh
bash scripts/ga-evidence-bundle.sh <UTC>-final
# 生成 CANDIDATE.txt（HEAD/dirty=0/runner SHA256/镜像 ID）与新的 MANIFEST.sha256
# 更新 ga-evidence.md 的 BLOCKED 表；删除/修正缺失的 neg-full0 引用；重建 MANIFEST 不含 .tmp
```
若时间/环境不允许，必须提供 **delta 证据包**：最终 SHA 的 `git diff --stat`（产品/脚本/测试 delta）、每项受影响 gate 的定向重跑结果、镜像 digest，以及 reviewer 可核对的 clean 映射；不能用 209 项 dirty 的候选包代替。

---

## 2. 已核验通过的整改项（证据对照）

| 上游发现 | 整改/证据 | 本次核验 |
|---|---|---|
| **P0-01** 恢复目标可能覆盖旧库 | `restore.sh`：compose 渲染预检（bind/external/name/driver_opts/错 target 拒绝）+ 实际 `docker volume inspect`/容器 mount/Driver/labels/Mountpoint 校验 + 空库（public 表=0、无 `schema_migrations`）+ `pg_restore --single-transaction` 无 `--clean`；`--preflight-only`；`remediation-data-guards-…/restore-guards` 11/11 PASS（baseline 0，bind/external/name/target/existing-volume 全部写入前 exit 1、零资源） | **PASS（代码+真实负控）** |
| **P0-02** 安全 public 无法启动 | `config` 支持 `YAJI_DATABASE_URL`/`YAJI_DB_SSLMODE`/`YAJI_DB_SSLROOTCERT`；public 只接受 require/verify-ca/verify-full（verify 必须有 CA）；release compose 透传并挂载 CA；真实隔离 TLS PG（自签 CA、verify-full）启动 public yajid：`public-tls-healthz.json` `mode=public/status=ok/database+objectStorage+migrations ok`；`sslmode=disable` 负控 exit 1 | **PASS（真实 TLS 启动+负控）** |
| **P1-01** 正式跨版本升级/回滚 | `upgrade.sh`/`rollback.sh` 支持 4 列/5 列 manifest、旧包无 `verify-install.sh`（legacy smoke）、实际镜像/卷锚点、env/镜像 ID 锁定、迁移预检；真实基线包 `0.1.0-oldbase`（4 列、无 verify-install）→ `0.2.0-p4fix`：`upgrade-final.log` PASS 15/0、head 15→16、`rollback-final.log` 回退旧镜像、Image ID 绑定、healthz 200、legacy smoke；同 tag 不同 ID/overlay/损坏介质负控 exit 1 | **成功路径 PASS；失败自动回退/旧镜像恢复核对未证（见 P1-01）** |
| **P1-02** readiness 假绿 | 新增 `/healthz?mode=live|ready`；ready 仅 status=ok 200，degraded 503；`verify-install.sh` 结构化解析顶层 status+dependencies+analytics/migrations；`--self-test` 12/12（degraded/malformed/503/缺依赖/instance 不匹配均 FAIL）；停 S3/worker error 实测 verify-install exit 1 | **PASS（自测 12/12 + 真实负控）** |
| **P1-03** 门禁假 PASS | `ga-lib.sh` 原子 result（temp+mv）、checks 行数/必跑 ID/最少 PASS、脱敏前后审计、SKIP=FAIL、清理后落盘；`ga-docker-smoke.sh` 禁止吞 rc/`--build`/DONE 匹配，固定完整 smoke；`ga-gate-selfcheck.sh` 24/24（empty-checks/early-exit/required-missing/skip/count/cleanup/raw-credential/subprocess-fake/atomic/dynamic-full0 等），动态 `YAJI_SMOKE_FULL=0` 被判失败；全量 result.txt 扫描无 PASS+fail/skip/非零 exit | **PASS（自检套件 24/24）**；证据引用缺陷见 P1-12 |
| **P1-04** 恢复验证范围假绿 | `verify_storage.go` 全量版本清单（含无 dist/manifest）：`totalVersions=102 / withArtifacts=10 / withoutArtifacts=92 / missingBlobRows=22 / refCountDrift=6 / publicImpact=11 versions/8 works`，verdict=FAIL、exit 1；`verify-restore.sh` fail-closed（INCOMPLETE exit 3、owner/匿名双路径、私有 owner 200+匿名 404）；预算耗尽/缺 manifest/无制品均非 PASS | **PASS（代码+真实备份 fail-closed）**；实际数据缺口需数据所有者处置 |
| **P1-05** dry-run 写/GC 误删 | `Release` 在 ref_count 归零时把 `created_at` 更新为**真实归零时间**；GC 在摘要锁内逐候选复核 `ref_count`+真实版本引用+归零时间，异常跳过（fail-closed per candidate）；dry-run 不存在桶 exit 1 且**未创建 bucket**（第二次仍 NoSuchBucket）；drift 对象 execute 后仍在（mc stat）；0016 无新列（沿用 created_at 语义） | **PASS（代码+真实 RustFS 负控）**；最终 1c9ca41 变更的运行证据为 13:38 集成 run（`TestBlobsRelease…` PASS），provenance 见 §4 |
| **P1-06** 完整默认离线包 | `dist/yaji-release-0.1.0-ga-arm64.tar.gz`：archive sha256=`5457fe…` 与 metadata 一致；包内 `images.tar.gz` 336,646,822B、`images.sbom.json` 183 packages、4 镜像 manifest；app image `696f1ebe…` 实测 **Alpine 3.22.8**（默认 runtime）；隔离安装 `install.log` runtime image binding PASS、`verify-install.log` **PASS 15/0**（ready status=ok）；包内 install/upgrade/rollback/verify 脚本 SHA256 与最终仓库一致；`release-build --verify-package` exit 0 | **PASS（完整包+SBOM+隔离安装 15/0）**；provenance dirty 见 §5 |
| **P1-07** 发行 env 丢配置 | release compose 已透传 `YAJI_PUBLISH_REVIEW`/`YAJI_TAKEDOWN_PUBLIC_STATUS`/全部 `YAJI_RATE_LIMIT_*`/`YAJI_MIRROR_STATUS_URL`；manual 首次公开由集成 `TestAgentFirstPublicApproval` PASS 覆盖；mirror healthy 由 fresh mirror e2e 40/0 + 真实 proxy 链覆盖 | **PASS（功能/env）**；发行介质现场组合截图 = P3 覆盖缺口 |
| **P1-08** OAuth/MCP 边界 | MCP 只接受 Bearer（`MCPAuthenticator` 拒绝 Cookie/角色推导）；admin 工具 scope+role 双条件；OAuth grant=请求∩客户端注册∩会话 scope，token/refresh 再取交集；OAuth 注册/授权登录/token 限流；集成 `TestMCPAuthenticatorRejectsCookieAndMissing`/`TestMCPAdminToolRequiresRoleAndScope`/`TestIntersectRequestedScopes`/OAuth 流程 PASS | **PASS（代码+集成）** |
| **P1-09** 日志/证据脱敏 | nginx access log 字段白名单（无 IP/Referer/UA/query；票据/OAuth/预览路径 redacted；error_log crit）；`ga-log-redaction` 9/9（合成 token/cookie/Bearer/XFF 0 命中，脏日志负控可失败）；fresh cookie jar 仅写 700 临时目录；HEAD 证据扫描无 `yaji_session=`/cookie jar/`Set-Cookie: yaji_`/Bearer 原值 | **PASS** |
| **P1-10** 契约/旧 runner/浏览器 | `mcp_schemas.golden`（名/scope/readonly/desc/schema 摘要）加入 contracttest；P1 standalone PASS 65/0/2 SKIP（白名单）、P2 102/0/0、P3 179/0/0、P2 migration-drill 60/0；browser 484/484（58 截图、真实 iframe/Issue 详情/320 组合、CSP/console 0） | **PASS** |
| **P1-11** Agent 下载指南 | `web/public/llms.txt` + Agent kit 改为短时 `url` + 同一授权绑定 + 下载后核对 SHA；ZIP 内 llms/README 与源文件一致（本次核验 zip entry 4、两份均匹配） | **PASS** |
| 继承 Git 导入符号链接逃逸 | `gitimport` 增加 EvalSymlinks 根校验；集成 `TestImportSubdirSymlinkEscape` PASS | **PASS（代码+集成）** |
| 继承统计水位/dry-run 状态 | `stats/cleanup.go` 5 分钟安全窗口 + dry-run 不写错误 job 状态；集成 at `8989e96` PASS | **PASS** |

---

## 3. 独立复跑/核验命令与退出码（本评审实际执行）

```bash
cd /Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p4-ga
git rev-parse HEAD
# a97b17cfdd88f4edfcac3e7131ed783308a10ded；git status clean

git diff --name-status a674d48..HEAD -- backend/migrations/
# A backend/migrations/0016_p4_retention.sql（0001–0015 未改写）
git show HEAD:backend/migrations/0016_p4_retention.sql | shasum -a 256
# 1e79b16b3927c73e2d80d88be52b920ba36e04abb763ccd5aded8bf9a8130ea7（= golden）

PATH=/tmp/go1.27.4/bin:$PATH make verify
# exit 0（gofmt/vet/build/short tests/架构 strict/Web typecheck+155 tests+build）

cd backend && go test ./internal/contracttest -count=1
# exit 0

bash deploy/release/verify-install.sh --self-test
# PASS 12 / FAIL 0，exit 0

bash scripts/release-build.sh --verify-package dist/yaji-release-0.1.0-ga-arm64
# PASS 发行包校验通过：version=0.1.0-ga arch=linux/arm64 images=4；exit 0

shasum -a 256 dist/yaji-release-0.1.0-ga-arm64.tar.gz
# 5457fe166e210faf7b0cc73b6b0455e963e8108c677bf1d24d01ce64c8586ad3（= metadata）

cd dist/yaji-release-0.1.0-ga-arm64 && shasum -a 256 -c SHA256SUMS
# 全部 OK，exit 0

docker image inspect yaji-app:0.1.0-ga
# ID=sha256:696f1ebe…；docker run … cat /etc/alpine-release → 3.22.8（默认 Alpine runtime）

# 证据真实性扫描：
# 所有已提交 result.txt 中 PASS+fail/skip/nonzero-exit：0 条
# HEAD 证据中 yaji_session=/cookie jar/Set-Cookie yaji_/raw Bearer：0 条
# docs/verification 已跟踪原始 .log：208 个
cd docs/verification/p4/20261202T125700Z-remediation && shasum -a 256 -c MANIFEST.sha256
# 1094 OK / 1 FAILED（.MANIFEST.tmp.2044 不存在），exit 1（见 P1-12/P3）
```

未重跑（写边界/时间原因，且已有隔离证据）：`YAJI_TEST_ISOLATION=1 test-integration.sh` 全量、release `install.sh` 现场安装、`upgrade.sh` 失败注入。前两项已有最终候选/隔离证据并在上表核对；**失败注入是 P1-01 缺口，需由 lead 补跑**。

---

## 4. 证据真实性/一致性发现（除 P1 外的 P2/P3）

| 级别 | 发现 | 影响/建议 |
|---|---|---|
| P2 | `docs/ga-evidence.md` 的 BLOCKED 表仍写 clean SHA BLOCKED、integration NOT RUN、其它 P0/P1 BLOCKED；与本次冻结候选/证据不一致 | 更新为最终 SHA 状态或明确该文件是“QA 批次快照”；G22 依据需单一权威状态 |
| P2 | `20261202T125700Z-remediation-neg-full0/` 目录不存在，但 ga-evidence 两处引用 | 恢复该 run 证据或在 ga-evidence/自检日志中改为引用 `gate-selfcheck` 的 `SELF-dynamic-full0` |
| P2 | MANIFEST.sha256 第 1 行为 `.MANIFEST.tmp.2044`（不存在），导致 SHA 校验 exit 1 | 重新生成 MANIFEST（排除 .tmp），保持 1095→实际文件一致 |
| P2 | `docs/ga-checklist.md` G12/G13/G16/G17/G18/G19 仍为旧候选数字（99/99、6/6、301、53/0），未更新为整改证据（102、8、484、15/0） | 更新 gate 表与证据路径，避免签字时引用旧数字 |
| P2 | 残余风险行仍写“22 个**私有**历史测试作品、不影响公开可分发版本”，但真实备份 `publicImpact=11 versions/8 public works`、92 个无制品版本 | 风险登记必须按证据更新（私有/公开影响、92 个遗留版本）；由数据所有者决定修复/重传/接受 |
| P2 | 发行包 `VERSION`：`git_commit=0d129de…`、`git_dirty=1`、`build_mode=reuse`；app/frontend image revision label 为空 | 包内容已验证（脚本哈希=最终仓库、app 默认 Alpine），但正式发行介质应从 clean 最终 SHA 重建并记录 revision/SBOM 与 clean 标记；或书面说明 dirty 仅为 release 脚本修复并给出哈希等价证明 |
| P2 | `docs/upgrade-deploy.md` 数据回滚段仍保留 `verify-restore.sh ... \|\| true`（line 111） | 会吞掉核对失败；改为失败即停/显式记录，与 fail-closed 一致 |
| P2 | `docs/p4-remediation-status.md` 写“当前 HEAD 0925f8f”，实际 HEAD a97b17c | 更新状态文档的 SHA |
| P3 | `remediation-1c9ca41/docker-smoke` 的 `worktreeDirtyFiles=5`；`remediation-final` integration metadata `gitCommit=8989e96`（最终 GC/OAuth 改动在 1c9ca41） | 证据 provenance 是 dirty/前序 commit；本次评审已核对代码/测试日志，建议在最终 SHA 重跑并绑定 clean metadata |
| P3 | P1-07 发行介质上的 manual/mirror 现场组合未单独截图 | 功能/env 已由集成（manual approval PASS）+ mirror e2e 40/0 覆盖；作为覆盖缺口记录即可 |
| P3 | `gate-selfcheck` 的 `SELF-dynamic-full0` 是进程内负控，不是独立 run 目录 | 与缺失 neg-full0 目录一并修正证据引用 |

---

## 5. 已知数据层 blocker（reviewer 不代签）

- 真实 0015 备份（`~/yaji-backups/p4-preupgrade-v2-20261202T085831Z`）：
  - **22 个被版本引用但 `blobs` 表缺行的摘要**；
  - **92 个无 dist/manifest 的遗留版本**（`withoutArtifacts=92`）；
  - **publicImpact = 11 个版本 / 8 个公开作品**（含 seed 作品）；
  - `verify-storage` 已 fail-closed（verdict=FAIL、exit 1），`restore.sh` 对真实备份的自动 verify 也会因此失败；这是**数据完整性/数据所有者决策**，不是 P4 0016 迁移引入的代码缺陷。
- **处置要求（G22 前）：** 由数据所有者/用户决定：从原始来源重新上传缺失对象、修复 legacy 版本记录，或**具名书面接受**该风险；更新 `docs/ga-checklist.md` §4 的残余风险行（当前只写 22 个私有、未写 92/11 publicImpact）。reviewer 未接受、也不能代替数据所有者接受该风险。
- 另：发行介质上 manual/mirror 现场组合未单独截图（P3），功能/env 已由集成+mirror e2e 覆盖。

---

## 6. 结论与后续

**REJECT**：P0=0，但 **P1-01（失败自动回退/旧镜像数据回滚未证）** 与 **P1-12（最终 SHA clean 证据不可追溯/引用缺失）** 未闭环；另有数据层 blocker 需数据所有者处置。

**关闭条件（建议顺序）：**
1. 在隔离 project/真实旧包上补“升级失败自动回退”与“备份后旧栈启动失败”负控，归档 `rollback.txt`（`rollback_ok=1`）、旧镜像 Image ID/health/legacy smoke；补旧镜像 head15 数据回滚的只读核对（与旧版解耦）。
2. 在最终 clean SHA（产品 `1c9ca41`、脚本 `e49f34a`、HEAD `a97b17c` 或重冻 SHA）重跑受影响 gate / 生成 CANDIDATE+MANIFEST；或提供 reviewer 可核对的 delta 证据包；修正 ga-evidence/ga-checklist/缺失 neg-full0/MANIFEST/风险登记/SHA 引用。
3. 数据所有者对 22 缺行/92 无制品/11 publicImpact 做出修复/重传/具名接受；G22 由用户/运维签署，reviewer 不代签。
4. 完成后再发新 SHA 给 reviewer 复核；本次结论不覆盖任何后续提交。

**签字：** 独立 reviewer（agent-6）**REJECT**；最终 SHA `a97b17c`（产品 `1c9ca41`），时间 2026-12-02T22:20+08:00。
