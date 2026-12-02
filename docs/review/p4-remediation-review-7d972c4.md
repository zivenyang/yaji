# 雅集 P4 GA · 复评整改最终独立评审（7d972c4）

**评审人：** agent-6（独立只读 reviewer）
**评审时间：** 2026-12-02T22:25+08:00（UTC 14:25）
**候选：**
- **最终 HEAD：** `7d972c47403eaa25c21679c7fe3c5eab31a85425`（`7d972c4` 仅 docs/evidence；相对 `e49f34a` 产品/部署 diff 为空）
- **clean 证据 SHA：** `ae86304f920c16534e7fd11c5fde4bde0263e0fe`（`docs/verification/p4/20261202T2210Z-clean/`）
- **产品代码：** `1c9ca41ea231c67f1aeabad069701ed870a18787`
- **发行脚本：** `e49f34a4f60a76d03b447caee6354bf2f4081a55`
- **基线：** `main@6ebd651` / 工作树起点 `a674d48`；迁移 head `0016`
**上一轮结论：** `docs/review/p4-remediation-review-1c9ca41.md`（REJECT，P0=0/P1=2）。本文件基于新增证据对 P1-01/P1-12 逐项复核，**不沿用旧 REJECT 结论**。

## 结论

**APPROVE（代码/运维 P0=0、P1=0）；G22 仍因数据所有者未签 BLOCKED。**

- **P0 = 0，P1 = 0（代码/运维）**：上一轮两项 P1 已补齐可执行证据（P1-01 故障注入自动回退、P1-12 clean-SHA 全量证据）；其余 P1-02~P1-11 的修复与证据保持有效。
- **G22 仍 BLOCKED**：真实 0015 备份的历史数据缺口（22 缺 blob/92 无制品/11 publicImpact 公开版本/8 公开作品，均为 seed/dev 夹具）需**数据所有者**按 `docs/historical-data-remediation.md` 选择修复重传/隔离下架/**具名接受**；reviewer 不代签、不把该风险写成已接受。
- 另需在 G22 前修正若干 **P2 证据登记/文档一致性**问题（见 §6），不影响代码/运维 P0/P1=0 的结论。

> 只读约束：未修改生产代码/迁移/脚本/部署；除本文件外未写任何文件；未对 project `yaji` 执行迁移/清理/恢复/压测；未打印/复制 secret/Cookie/Bearer。

---

## 1. P1-01（原阻塞）已闭环：升级失败自动回退 + 旧镜像数据回滚

**证据：** `docs/verification/p4/remediation-release-20261202T133130Z/failure-injection/`（15 个文件，已入库）。

| 验证点 | 证据/结果 |
|---|---|
| 故障注入方法 | 复制候选布局包为 `0.2.1-smokefail`，在 `verify-install.sh` 注入受控 `FAIL INJECTED_SMOKE_FAILURE; exit 1`；重算 SHA256SUMS；旧包仍为基线 **4 列 manifest、无 verify-install.sh** |
| 升级执行 | `upgrade.sh` 在隔离旧栈（旧镜像 `84d20fd1…`/`1d0ab359…`，head=15）执行；迁移预检、备份、新栈健康/Image ID 绑定通过后，严格 smoke 被注入失败 |
| 自动回退 | `yaji-p4fix-fi-upgrade.log` 含 `INJECTED_SMOKE_FAILURE`、`开始自动回退`、旧镜像 Image ID 绑定 PASS、legacy smoke PASS；`rollback.txt`：`rollback_reason=verify-install 严格 smoke 失败`、**`rollback_ok=1`**；upgrade **exit 1（预期）** |
| 回退后状态 | env 版本回到 `0.1.0-oldbase`；运行 app/frontend Image ID = 旧清单；`yaji-p4fix-fi-health.json`：HTTP 200/`status=ok`；DB head 保持 16（0016 只增，旧镜像可运行） |
| 旧 head15 v2 备份 + 旧镜像新 project 只读核对 | `backup-metadata.json`：`formatVersion=2`、`migrationHead=0015/appliedCount=15`、tableCounts 全 0（空样本）；首次 restore 因旧 baseline compose 的 rustfs 无 healthcheck 超时失败（如实保留 `yaji-p4fix-fi-restore.log`），用 `yaji-p4fix-rb-overlay.yml` 注入 healthcheck 后 `restore.sh --skip-verify` exit 0；`restore-readonly-check.txt`：`restored_head=15`、`health=200`、`tableCounts` 与 metadata 一致（空样本） |

**评审判断：** 上一轮“自动回退负控未执行/旧镜像恢复未核对”的缺口已闭环；代码路径、真实旧包、故障注入、回退后旧镜像绑定/健康/legacy smoke 均有可复核证据。覆盖深度限制（空样本、`--skip-verify`、未做对象 SHA/私有权限）列 §6-P2，不改变“未执行”缺口已关闭的结论。

---

## 2. P1-12（原阻塞）已闭环：clean SHA 证据可追溯

**证据：** `docs/verification/p4/20261202T2210Z-clean/`（442 个已入库文件；CANDIDATE/MANIFEST/EVIDENCE-INDEX/原始 log 76 个）。

| 验证点 | 结果 |
|---|---|
| 候选元数据 | `CANDIDATE.txt`：`gitHead=ae86304f…`、`productSha=1c9ca41`、`gitSourceDirtyFiles=0`、`gitStatus=clean`（7 个 dirty 均为 docs/evidence/`scripts/ga-evidence-bundle.sh`，非源码） |
| MANIFEST 完整性 | 442 行；`shasum -a 256 -c MANIFEST.sha256` → **442 OK / 0 FAILED，exit 0**（本次评审实际运行）；无 `.tmp`/缺失文件 |
| make verify | clean 证据 `make-verify/metadata.txt`：`gitHead=ae86304`、`exitCode=0`；本次评审在 `7d972c4` 复跑 **exit 0** |
| 隔离集成 | `integration/metadata.txt`：`gitHead=ae86304`、`exitCode=0`；run.log 末尾 Q-01 全 PASS；summary 报 **652 test PASS / 0 FAIL**（原始日志 1302 条 PASS 行含子测试） |
| fresh/security/load/browser/docker-smoke/log-redaction | `fresh-e2e` 49/0、`security` 102/0、`load` 19/0、`browser` 484/0（58 截图、0 CSP/console）、`docker-smoke` 8/0（40/0 + 完整 smoke 53/0）、`log-redaction` 9/0；全部 `exitCode=0`、`fail=0`、`skip=0` |
| 迁移 | `migration-drill` 71/0、`p2-migration-drill` 60/0；0016 sha256=`1e79b16b…` 与 golden 一致；0001–0015 未改写 |
| 证据真实性扫描 | 全部 clean `result.txt` 无 `PASS + fail/skip/非零 exit`；clean 证据无 `yaji_session`/cookie jar/`Set-Cookie`/raw Bearer；76 个原始 .log 已入库 |
| 产品/脚本同一性 | `git diff --stat e49f34a..7d972c4 -- backend web deploy docker-compose.yml Makefile` **为空**；`ae86304..7d972c4` 仅 docs/evidence（+ 证据打包脚本） |

**评审判断：** 上一轮“CANDIDATE dirty=209 / MANIFEST 含 .tmp / 缺 clean 批次”的缺口已闭环。clean 批次覆盖 make verify、集成、fresh、security、load、browser、docker-smoke、log-redaction、迁移 drill；产品代码与发行脚本同 `1c9ca41`/`e49f34a`，可追溯到 `ae86304`/`7d972c4`。

---

## 3. 其余 P1 复核（保持关闭）

| 发现 | 证据 | 结论 |
|---|---|---|
| P0-01 恢复隔离 | `restore.sh` 渲染+实际卷/PGDATA/空库校验、`--single-transaction` 无 `--clean`；guards 11/11（bind/external/name/target/existing-volume 写入前拒绝且零资源）；损坏 dump 负控 exit1 且源备份 SHA 不变 | **关闭** |
| P0-02 public TLS | `YAJI_DATABASE_URL`/`YAJI_DB_SSLMODE`/`YAJI_DB_SSLROOTCERT`；真实隔离 TLS PG public yajid `mode=public/status=ok`；`sslmode=disable` 负控 exit1；release compose/env 已透传 | **关闭** |
| P1-02 readiness | `/healthz?mode=ready` 仅 status=ok 200；verify-install 结构化解析；`--self-test` 12/12；停 S3/worker error 实测 FAIL | **关闭** |
| P1-03 门禁假 PASS | `ga-gate-selfcheck` 24/24（SKIP/空 checks/计数伪造/清理失败/动态 `YAJI_SMOKE_FULL=0` 等）；clean 证据无 PASS+fail/skip；原子落盘/SKIP=FAIL | **关闭** |
| P1-04 恢复验证范围 | verify-storage 全量清单：真实 0015 备份 `102/10/92/22/6/publicImpact 11 versions/8 works`，verdict FAIL、exit1；verify-restore fail-closed/owner+匿名双路径 | **关闭**（历史数据本身另列 §5） |
| P1-05 dry-run/GC | `Release` 归零时更新真实归零时间；GC 锁内逐候选真实引用复核、异常跳过；dry-run 缺桶两次均 exit1 且未创建 bucket；drift 对象 execute 后仍在；集成 `TestBlobsRelease…` PASS | **关闭** |
| P1-06 完整默认离线包 | `dist/yaji-release-0.1.0-ga-arm64.tar.gz`（archive SHA `5457fe…`）；包内 336MB `images.tar.gz`、SBOM 183 packages、4 镜像；app image **Alpine 3.22.8**；隔离 install + verify-install **15/0**；SHA256SUMS 全 OK；包内脚本 SHA=最终仓库 | **关闭** |
| P1-07 发行 env/覆盖 | compose 已透传 `YAJI_PUBLISH_REVIEW`/`YAJI_TAKEDOWN_PUBLIC_STATUS`/限流/`YAJI_MIRROR_STATUS_URL`；manual 首次公开集成 PASS；mirror 40/0 | **关闭**（发行介质现场截图=P3） |
| P1-08 OAuth/MCP | MCP 仅 Bearer；OAuth grant=请求∩注册∩会话；admin scope+role 双条件；集成测试 PASS | **关闭** |
| P1-09 日志/证据脱敏 | nginx access 字段白名单（无 IP/Referer/UA/query）；log-redaction 9/9；clean 证据无 raw cookie/token；76 log 入库 | **关闭** |
| P1-10 契约/runner/浏览器 | mcp_schemas.golden；P1 65/0/2SKIP、P2 102/0、P3 179/0；browser 484/484、真实 iframe/Issue 详情/320 | **关闭** |
| P1-11 Agent 指南 | llms/Agent Kit 使用短时 `url`+同授权+SHA；zip 与源文件一致 | **关闭** |
| 继承 Git symlink / stats 水位 | `TestImportSubdirSymlinkEscape` PASS；clean 集成覆盖 stats cleanup；5 分钟安全窗口 | **关闭** |

---

## 4. 本次评审实际执行的命令与退出码

```bash
cd /Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p4-ga
git rev-parse HEAD                      # 7d972c47403eaa25c21679c7fe3c5eab31a85425
git status --short                      # 仅本 review 文件（写后）；HEAD 工作树 clean

git diff --stat e49f34a..HEAD -- backend web deploy docker-compose.yml Makefile   # 空
git diff --stat ae86304..HEAD                                                    # 仅 docs/evidence
git diff --name-status a674d48..HEAD -- backend/migrations/                      # 仅 A 0016
git show HEAD:backend/migrations/0016_p4_retention.sql | shasum -a 256
# 1e79b16b…（= migrations.golden）

PATH=/tmp/go1.27.4/bin:$PATH make verify                                         # exit 0
bash deploy/release/verify-install.sh --self-test                                # PASS 12 / FAIL 0，exit 0
bash scripts/release-build.sh --verify-package dist/yaji-release-0.1.0-ga-arm64  # exit 0
shasum -a 256 dist/yaji-release-0.1.0-ga-arm64.tar.gz                            # 5457fe…（= metadata）
cd dist/yaji-release-0.1.0-ga-arm64 && shasum -a 256 -c SHA256SUMS                # 全部 OK，exit 0
cd docs/verification/p4/20261202T2210Z-clean && shasum -a 256 -c MANIFEST.sha256 # 442 OK / 0 FAILED，exit 0
# docker image inspect/run yaji-app:0.1.0-ga → Alpine 3.22.8（默认 runtime）
# 全量结果扫描：PASS+fail/skip/非零 exit=0；CANDIDATE 源码 dirty=0；clean 证据 cookie/Bearer 原值=0
```

未重跑（时间/写边界）：全量 `test-integration`、`install.sh` 现场安装、`upgrade.sh` 故障注入——均已有 clean/隔离证据并在本报告核对；本次只读复核未写 evidence 目录。

---

## 5. 数据层 blocker（reviewer 不代签）

- 真实 0015 备份（`~/yaji-backups/p4-preupgrade-v2-20261202T085831Z`）：
  - `totalVersions=102`，`withArtifacts=10`，**`withoutArtifacts=92`**；
  - **`missingBlobRows=22`**、`refCountDrift=6`；
  - **`publicImpact=11 versions / 8 public works`**（均为 `linjian`/`mingjing` 的 seed/dev 样例；含 4 个已发布公开版本缺归档 CAS 预览入口）。
- `verify-storage` 已 fail-closed（verdict=FAIL、exit1）；`docs/historical-data-remediation.md` 给出 A 修复重传/B 隔离下架/C 具名接受三种处置，禁止自动删/补行、缺口未处置前禁止 `yaji-gc-blobs -execute`。
- **G22 BLOCKED**：需数据所有者按 A/B/C 选择并具名签字；reviewer 不代签、不把该风险写成“已接受”。**代码/运维 P0/P1=0 不等于 GA 可发布**。
- 另：`docs/ga-checklist.md` §4 中“完整 images.tar.gz 未生成”“user-env 运行时替代”两条 OPEN-ACCEPTED 已被本轮证据推翻（完整默认 Alpine 包+15/0 已产生），应在 G22 前更新/关闭；其余 6 条 OPEN（单实例、票据 TTL、bot、RustFS 卷、OIDC/LDAP、浏览器交叉）仍需用户/运维签字。

---

## 6. 证据登记/文档一致性（P2/P3；不改变代码/运维 P0/P1=0）

| 级别 | 发现 | 建议 |
|---|---|---|
| P2 | `docs/verification/p4/20261202T2210Z-clean/summary.md` 仍把 G12/G16/G17/G18 标 **BLOCKED**（“clean SHA 未重跑/前序证据不能替代”），与 `docs/ga-evidence.md` 新登记的 G12/G16/G17/G18 **PASS** 矛盾 | 在该 clean summary 加“本文件为 clean run 快照；G12/G16/G17/G18 的闭环证据见 ga-evidence 引用（跨 SHA，产品/脚本同一性已核）”说明，或重新生成 |
| P2 | `docs/ga-evidence.md` 同时存在 G17/G18 **PASS** 行与旧的 `G17/G18 … BLOCKED/NOT RUN` 行 | 删除旧 BLOCKED 行，避免签字时歧义 |
| P2 | `docs/ga-checklist.md` 的 G12/G13/G16/G17/G18/G19 仍为旧候选数字（99/99、6/6、301、53/0）与旧证据路径；G21 仍指旧 Codex REJECT 报告 | 更新为 final 证据（102/484/8/15/0 等）与本次 review 路径，G21 待 lead 改 APPROVE |
| P2 | `docs/p4-remediation-status.md` 仍写“当前 HEAD 0925f8f”，且“最终独立复评”段未指向 `ae86304/7d972c4` | 更新 SHA 与状态 |
| P2 | 旧 head15 恢复只读核对为**空样本**（tableCounts 全 0）、用 `restore.sh --skip-verify`、未跑 verify-storage/对象 SHA/私有双路径；Codex 原要求“真实存量数据” | G22 前用非空 v2 备份或明确记录“仅验证旧镜像可启动/head15/health/counts，对象与业务校验未覆盖” |
| P2 | 故障注入包 `fault-VERSION` 记录 `git_commit=785d18c`、`git_dirty=1`；发行包 `VERSION` 记录 `git_commit=0d129de`、`git_dirty=1`，app/frontend revision label 为空 | 记录 dirty 仅为 docs/脚本增量或从 clean SHA 重建发行介质，补 revision/SBOM 与 clean 标记 |
| P3 | 发行介质上的 manual/mirror 现场组合未单独截图（功能/env 已由集成+mirror e2e 覆盖） | 保留为已知覆盖缺口，后续补测 |
| P3 | CANDIDATE `gitDirtyFiles=7` 与 `gitSourceDirtyFiles=0` 并存 | 元数据说明 7 个 dirty 为 docs/evidence/证据打包脚本，非源码；已核 diff 为空 |

---

## 7. G22 关闭条件（reviewer 不代签）

1. 数据所有者对历史数据缺口（22/92/11 publicImpact）按 `docs/historical-data-remediation.md` A/B/C 处置并**具名签字**；更新 `ga-checklist.md` §4（含删除/更正两条已过时 OPEN-ACCEPTED）。
2. 用户/安全运维接受其余 OPEN 残余风险（单实例、票据 TTL、bot、RustFS 卷、OIDC/LDAP、浏览器交叉）。
3. 修正 §6 的 P2/P3 证据登记问题，G21 更新为指向本 review（`docs/review/p4-remediation-review-7d972c4.md`），G22 由 lead/用户签署；旧 APPROVE/REJECT 不复用。

---

## 8. 签字

| 角色 | 结论 | 候选 SHA | 时间 |
|---|---|---|---|
| 独立 reviewer（agent-6） | **APPROVE（代码/运维 P0=0/P1=0）**；**G22 仍因数据所有者未签 BLOCKED** | `7d972c4`（clean 证据 `ae86304`，产品 `1c9ca41`，发行脚本 `e49f34a`） | 2026-12-02T22:25+08:00 |

**边界：** 本 APPROVE 仅覆盖代码/运维整改项（含 P1-01/P1-12 关闭）；不构成 GA 发布签字，不代表 reviewer 接受历史数据缺口或任何残余风险。G22 必须由数据所有者及用户/运维具名完成，之后才能把 `ga-checklist.md` 置为 GA ACCEPTED。
