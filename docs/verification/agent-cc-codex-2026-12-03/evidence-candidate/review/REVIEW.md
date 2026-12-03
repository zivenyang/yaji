# 独立评审：远程 MCP 候选验收证据（task-12 / INDEPENDENT-REVIEW）

- 评审快照：2026-12-03 16:34–16:50 CST（Asia/Shanghai）。评审期间 lead/队友并行补齐了最终 SHA 证据；本文件以 16:48 可见证据为准，未完成项明确标 PENDING，不写 PASS。
- 评审对象：分支 `candidate/remote-mcp-20261203`，HEAD `f5fccd1`；只读评审，未修改产品代码/证据，未 git commit。
- 依据：[ROOT-CAUSE-AND-FIX-PLAN.md §4](../../ROOT-CAUSE-AND-FIX-PLAN.md)、[CANDIDATE-VERIFICATION.md](../../CANDIDATE-VERIFICATION.md)。
- 方法：逐项比对证据路径 ↔ 文档声明 ↔ git SHA；复算发行包 SHA/清单/镜像标签；抽查 0017 触发器与关键测试；对每个 PASS 检查是否带可复现证据、是否把 SKIP/NOTE/旧 SHA 结果写成 PASS。

## 1. 结论表

| 项目 | 判定 | 结论与关键理由 |
|---|---|---|
| 集成 run12（全量 PG+RustFS） | **PASS** | `metadata.txt:3` 绑定 `f5fccd1`；`testExit=0`、`cleanupFailures=0`、`result.txt=PASS`；**顶层测试 695 PASS / 3 SKIP（仅 LDAP）/ 0 FAIL**，Q-01 必跑 31 项全 PASS（`docs/verification/p1-remediation/integration-runs/candidate-final2-20261203082941/{metadata.txt:3,result.txt,run.log:4975}`）；文档已注明断言级日志 `PASS=1361` 的口径差异。 |
| 真实 TLS 反代（同候选复跑） | **PASS（范围：传输层）** | `tls/final-f5fccd1/`：build provenance `buildHead=f5fccd1`、`buildHeadMatchesExpected=1`、`productDiffState=clean`（`build-provenance.txt:1-12`、`env.txt:6-7`）；**20 PASS/2 SKIP/1 范围外 BLOCKED/0 FAIL**（`result.json`、`summary.md:3`）。两个 SKIP 为已认证 MCP ping/通知无写入，明确未写 PASS，交由同候选 `clients-tls-final` 覆盖（`summary.md:3,7`）；非受信明文 ingress 仍为范围外 BLOCKED。 |
| 双客户端 HTTP（CC 2.1.318 / Codex 0.173.0） | **PENDING** | 旧证据各 13/13 PASS 但运行于 `05:19Z/05:28Z`，早于首个候选提交 `8a2ab98`（06:09Z）且未记录 SHA（`clients/cc/run-meta.json:5`、`clients/codex/run-meta.json:5`），不可作为最终证据。同候选复跑 task-13 已启动：`clients-final/candidate-metadata.start.json:9,20` 记录 head=f5fccd1、productClean=true；评审时仅 CC 开始，结果 PENDING（见 P0-1）。 |
| 双客户端 TLS | **PENDING** | 旧证据 CC 栈 `8a2ab98`+dirty36、Codex 栈 `968dc39`+dirty30（`clients-tls/cc/tls-stack/tls-stack-env.txt:3,5`、`clients-tls/codex/tls-stack/tls-stack-env.txt:3,5`），均非 f5fccd1；同候选 `clients-tls-final` 尚在 task-13 范围内进行。 |
| AR-1 真实入口与身份 | **PASS（代码/集成）+ PENDING（双客户端已认证 TLS）** | 权限撤销实现成立：0017 在 `users.role/status` 变更事务内持久撤销 sessions/OAuth token/未消费 code（`backend/migrations/0017_remote_mcp.sql:186-206`），`TestAdminRoleLossRevokesTokenNoRevival` 覆盖“降级期间零请求 → 重新升权仍 401/invalid_grant”（run12 `run.log:1144` PASS）。同候选 TLS 入口矩阵已 PASS（上）；已认证双客户端 TLS 仍待 task-13。 |
| AR-2 跨存储与业务可重试 | **PASS** | 同候选 `interruption/20261203T-final-0852Z/`：**68 PASS/0 FAIL**，HEAD=f5fccd1（`metadata.txt:6`、`result.json`、`result.txt:4-5`）；S1C 8 项（无幂等键 complete SIGKILL→重启清退 claim→125ms 重试成功、唯一版本/审计）；S1L 已按最终代码的 **2 分钟孤儿宽限**更新断言：即时清理不误删 grace 内对象（`checks.txt:24`），测试推进时钟后复扫 `deleted=1`（`:25`），旧模式消费唯一版本/清理（`:26`）。原 `20261203T-final-0848Z` 的 2 FAIL 是旧断言与 grace 不匹配，已由本次复跑脚本修正并 PASS（历史运行不保留为 PASS 证据）。 |
| AR-3 运维回收与容量 | **PARTIAL** | 容量证据绑定 `efe9d29`，且 `git diff efe9d29..HEAD -- backend` 为空——产品树等同 f5fccd1；混合并发上传 14/14 全成功、0 失败（`capacity/capfix/summary.md:3-4`、`result-summary.json` `CAP-MIXED-UPLOAD`）。11 个 NOTE 含 §4 门槛项：S3/RustFS 删失败与慢盘未模拟（`summary.md:42`）、在途孤儿清退谓词未命中（`:32`）、长稳/GC 并发未做（`:41`），故只能 PARTIAL；文档已同步改为 PARTIAL（`CANDIDATE-VERIFICATION.md:67`）。 |
| AR-4 公开分发与镜像 | **PARTIAL** | 同候选 `mirror-live-final/`：**110 PASS/0 FAIL/0 BLOCKED**，HEAD=f5fccd1、expectedHead=f5fccd1（`env.txt:5,7`、`result.json`、`summary.md:4`）；拒绝落盘失败/重启/清理失败/迟到回源/逐版恢复/sync 部分窗口均有断言；TTL 残余照实 NOTE（`result.json` `PROXY-TTL-WINDOW-RESIDUAL`）；旧脚本“PASS 行 actual 显示失败文案”的缺陷已修复并由新证据取代（原 `mirror-live/` 仅作对照）。仍为 PARTIAL：works/预览/Registry/票据多入口缓存矩阵未重跑（文档已同步 `CANDIDATE-VERIFICATION.md:68`）。 |
| AR-5 领域与审计 | **PARTIAL** | ar5fix3 共 128 PASS/0 FAIL，覆盖 A1–A6 并发发布/归档/撤回/下架/隔离/消费与 D1–D7 审批撤销/过期/消费、outbox 去重/重试、幂等并发、MCP 类型化 outcome（`concurrency/ar5fix3/README.md:16-33`）；证据 HEAD 20489fc + 7 个未提交后端文件（=1e33db0 内容），非字面 f5fccd1。文档已按实际覆盖改为 PARTIAL（`CANDIDATE-VERIFICATION.md:70`）；HTTP 混合 PATCH 并发、MCP 工具级同键异参、通知可见性未覆盖。 |
| AR-6 发布与恢复 | **PASS（同包主链路）/ PARTIAL（feature-switch 最终树）** | `upgrade-restore/final-same-package/` 用同一包 `24f74415…`/f5fccd1/dirty=0、镜像 c7b11759/cea2468f 完成：完整旧包（0.1.0-oldfull，head16）安装→升级 head17→verify-install 15/0→旧包回滚 exit1 fail-closed→备份→全新实例恢复→verify-restore 28/28（NOTE-1 注入 verify-only owner 会话）→verify-install 15/0→restore-cutover 5 项（下架/转私/停用/审批 denied/admin_demote）→20/20 旧凭据/旧审批/旧管理员负控→清理（`package-identity.txt:1-7`、`result.txt:3,6-7,19-25,33-39`、`post-cutover-negative-controls.json:105`）。文档已改为 AR-6 PASS（`CANDIDATE-VERIFICATION.md:71`）。**缺口**：feature-switch 默认关闭未在最终包重跑（本 run NOTE-5 显式开启 put_grant；`CANDIDATE-VERIFICATION.md:55` 仍把旧 D3 off.json 写成“PASS（最终树）”），见 P0-2。 |
| 干净发行包（完整性） | **PASS** | 独立复算：archive SHA-256=`24f74415…` 与 summary 一致；`VERSION` 记 `git_commit=f5fccd1`、`git_dirty=0`、0.2.0-rc.20261203；`SHA256SUMS` 18/18 OK（含 images.tar.gz）；`docker image inspect` 显示 app/frontend 标签 revision=f5fccd1 且 image ID 与 `images.manifest.tsv` 一致。 |
| 可发布判定 | **NO-GO（当前快照）** | 同候选 TLS/镜像/AR-2/AR-6 主链路已补齐，但仍缺同候选双客户端 HTTP+TLS 结果（task-13 进行中）、AR-6 feature-switch 最终树复跑，以及文档/证据口径清理。详见 §6。 |

## 2. 证据 ↔ SHA 绑定核对（评审快照）

| 证据 | 实际记录 | 绑定结论 |
|---|---|---|
| 全量集成 `candidate-final2-20261203082941` | `metadata.txt:3` gitCommit=f5fccd1 | ✅ |
| TLS `tls/final-f5fccd1` | `build-provenance.txt:1-12` buildHead=f5fccd1、productDiff clean | ✅ |
| 镜像 `mirror-live-final` | `env.txt:5,7` gitHead=expectedHead=f5fccd1 | ✅ |
| 中断 `interruption/20261203T-final-0852Z` | `metadata.txt:6` head=f5fccd1；包绑定 24f74415 | ✅ |
| 容量 `capacity/capfix` | `summary.md:4` gitSha=efe9d29；`efe9d29..HEAD` 无 backend 改动 | ✅ 产品树等价 |
| 并发 `concurrency/ar5fix3` | `metadata.txt:6` head=20489fc + 7 文件未提交（=1e33db0） | ⚠️ 近似 1e33db0 |
| 升级/恢复 `final-same-package` | `package-identity.txt:1-7` archive=24f74415、git=f5fccd1、dirty=0、镜像 ID 与清单一致 | ✅ |
| D3 `upgrade-restore`（旧） | `result.txt:4` gitHead=d995a51、0017 快照 sha=7d48955… | ❌ 仅历史参考（文档已按此口径） |
| release-gate `final-package`（旧） | `summary.json` gitCommit=0755d40、archive=a3ccfafa… | ❌ 老包历史证据；a3ccfafa 已被现 dist 覆盖 |
| 客户端 HTTP/TLS（旧） | 无 SHA / 8a2ab98+dirty36 / 968dc39+dirty30 | ❌ 同候选复跑 PENDING（task-13） |
| `clients-final` | `candidate-metadata.start.json:11-25` head=f5fccd1、productClean=true | ⏳ HTTP 进行中 |

结论：达到“同一候选 SHA”的有 run12、TLS、mirror、AR-2、final-same-package 与容量（产品树等价）；双客户端与旧 D3 仍需按上表处理。

## 3. P0（发布阻断）

| ID | 问题 | 证据/位置 | 修复要求 |
|---|---|---|---|
| **P0-1** | 同候选双客户端 HTTP+TLS 证据尚未产出：旧 HTTP 证据无 SHA 且早于 8a2ab98；旧 TLS 证据为 8a2ab98/968dc39。task-13 已启动（head=f5fccd1、productClean=true），评审时仅 CC HTTP 开始。 | `clients/cc/run-meta.json:5`、`clients/codex/run-meta.json:5`；`clients-tls/*/tls-stack/tls-stack-env.txt:3,5`；`clients-final/candidate-metadata.start.json:9,20`；§4“同一候选 SHA” | 完成 clients-final 与 clients-tls-final：各 13/13、0 FAIL，metadata 记录 HEAD/产品 diff/包/协议/结果；旧证据只作对照。 |
| **P0-2** | AR-6 feature-switch 默认关闭未在最终包/树复跑：`CANDIDATE-VERIFICATION.md:55` 仍称 D3 `off.json` 为“PASS（最终树）”，但 D3 为 d995a51+未提交工作树；`final-same-package` 的 NOTE-5 明确显式 `YAJI_UPLOAD_PUT_GRANT_ENABLED=true`。§4 AR-6 要求“开关关闭阻止新模式写入”。 | `CANDIDATE-VERIFICATION.md:55`；`final-same-package/result.txt:37`（NOTE-5）；`upgrade-restore/result.txt:4-8,19`；`ROOT-CAUSE-AND-FIX-PLAN.md:206` | 用 f5fccd1/24f74415 包重跑 feature-switch 默认关闭 23 项（及开关开启/再次关闭参考项），或按残余风险正式记录并接受。 |
| **P0-3** | 文档/证据口径尚未收敛：§4 仍与 §2/§3 矛盾——`:77` 称 AR-4“仅包级故障注入…未在候选镜像上跑”（实际已有 mirror-live-final 110/0），`:79` 称“未生成 images.tar.gz/SHA256SUMS/镜像 digest 绑定”（实际同包已验证），`:82` 称“候选镜像与发行包未生成”；`:41` 的“所有最终结果均绑定该候选”在双客户端复跑完成前不成立。 | `CANDIDATE-VERIFICATION.md:41,77,79,82` vs `:49,51,68,71` | 以最终事实重写 §2/§4/§6：区分同候选 PASS、历史参考、PENDING；把 task-13/feature-switch 状态如实写入。 |

## 4. P1（发布前应处理）

| ID | 问题 | 证据/位置 | 修复要求 |
|---|---|---|---|
| **P1-1** | 新包缺少独立 `release-build --verify-package` 日志：现有 `release-gate/final-package/verify-package.log` 是 0755d40/a3ccfafa 老包；新包只有 dist summary。本次评审手工复核 18/18 SHA256SUMS、VERSION、镜像标签，但不能替代脚本证据。 | `dist/yaji-release-0.2.0-rc.20261203-arm64.summary.json`；`release-gate/final-package/verify-package.log` | 对新包落盘 `release-build --verify-package dist/yaji-release-0.2.0-rc.20261203-arm64` 日志。 |
| **P1-2** | release-gate 旧证据易误读：README:52 标题“HEAD 09f16e8”但包 `gitCommit=0755d40`；旧 archive a3ccfafa 已被现 dist 覆盖。 | `release-gate/README.md:52-60`；`release-gate/final-package/summary.json` | 明确标注“旧包历史证据/不可复现”，最终包证据指向 `final-same-package/`。 |
| **P1-3** | D3 迁移 50/50 与部分失败注入仍绑定 8a2ab98 工作树（0017 内容 c44d0288 一致，整树不同）；RPO/RTO 数字只在旧 D3。 | `upgrade-restore/migration/result.txt:1,21`；`migration/inputs.txt:2-3`；`upgrade-restore/result.txt:4-8` | 如以 final-same-package 升级链替代，需在文档明确覆盖范围与 RPO/RTO 记录；否则补同树迁移/故障注入。 |
| **P1-4** | `restore.sh` 自动 verify-restore 因私有作品 owner 与核验 Cookie 不匹配以非零退出；注入 verify-only owner 会话后独立 verify-restore 才 28/28（NOTE-1/NOTE-7）。 | `final-same-package/result.txt:33,39`；`restore.out`、`verify-owner-fixture-note.json` | 修正 verify-restore 私有作品/owner 选择，或把注入核验会话写成标准 runbook 并重跑；避免“一键恢复”误报失败。 |
| **P1-5** | 数字/口径：指派口径“TLS 15 PASS”与证据 20 PASS 不符；旧文档的 RSS 159MiB/CPU 72.7% 已从 AR-3 行移除（capfix 实际 182.0MiB/63.4%，`summary.md:36,62`）。 | 指派消息；`CANDIDATE-VERIFICATION.md:67`；`capacity/capfix/summary.md:36,62` | 对外统一 20 PASS/2 SKIP/1 BLOCKED；如需保留资源数字按 capfix 实际值。 |
| **P1-6** | AR-3/AR-4/AR-5 仍是 PARTIAL（文档已同步），发布需显式接受残余或补齐：AR-3 S3 删失败/慢盘/长稳/GC，AR-4 多入口缓存矩阵，AR-5 HTTP 混合 PATCH 并发/MCP 工具级同键/通知可见性。 | `CANDIDATE-VERIFICATION.md:67-70`；`capacity/capfix/summary.md:32,41-42`；`concurrency/ar5fix3/README.md:16-33` | 发布说明列出接受项与责任人；或补证后改 PASS。 |
| **P1-7** | 旧 `mirror-live/` 证据仍含“PASS ... actual=失败/未就绪”行；已被 `mirror-live-final/` 取代，但保留目录易误读。 | `mirror-live/checks.txt:6,14,28,43,53,58,69,73,84,96`；`mirror-live-final/result.json` | 在旧目录加 HISTORICAL/被取代说明，或移出最终证据索引。 |
| **P1-8** | `interruption/20261203T-final-0848Z/` 的 2 FAIL（S1L-05/06）是旧断言与 2 分钟 grace 不匹配，后续 0852Z 已修正并 68/0；旧运行残留易被误引。 | 老 run 已被删除/不再保留；`result.txt:56-58` 新证据 | 保留说明：最终 AR-2 只引用 `20261203T-final-0852Z`。 |

## 5. 已核对通过/可确认的点（避免误伤）

1. **AR-1 撤销不依赖请求**：0017 触发器在角色/状态变更事务内持久撤销 sessions/oauth_tokens/oauth_codes（`backend/migrations/0017_remote_mcp.sql:186-206`）；`TestAdminRoleLossRevokesTokenNoRevival` 降级期间零请求、随后升权仍 401/invalid_grant（run12 `run.log:1144`）。
2. **AR-2 同候选 PASS**：68/68，S1C 无幂等键 SIGKILL 恢复 125ms、唯一版本/审计；S1L 已覆盖最终代码的 grace 语义（即时不删 + 到期删除）。
3. **TLS 同候选 PASS**：buildHead=f5fccd1、productDiff clean、20 PASS/2 SKIP/1 BLOCKED；SKIP 未写 PASS。
4. **AR-4 镜像同候选 PASS（核心范围）**：110 PASS/0 FAIL/0 BLOCKED、TTL 残余如实 NOTE、验收脚本 expected/actual 语义已修。
5. **AR-3 容量绑定与混合上传**：产品树等同 f5fccd1；14/14 混合上传成功、0 失败；NOTE 未计入 PASS。
6. **AR-5 审批与锁序**：128/128 覆盖 A1–A6、D1–D7；deadlock 日志 0；文档已按残余改 PARTIAL。
7. **AR-6 同包主链路**：24f74415/f5fccd1 完整包安装→升级→回滚拒绝→备份/恢复→切流撤销审批/角色/下架/转私/停用→20/20 负控→清理；`yaji-ga` 未动。
8. **发行包完整性**：archive 24f74415、VERSION f5fccd1/dirty=0、SHA256SUMS 18/18、镜像标签 revision=f5fccd1、镜像 ID 与 manifest 一致。
9. **SKIP/NOTE 未被冒充 PASS**：TLS 2 SKIP、容量 11 NOTE、run12 3 个 LDAP SKIP 均单列；这一点符合 §4。

## 6. 可发布判定

**NO-GO（当前快照，不可发布/不得宣称 GA）。** 与 `CANDIDATE-VERIFICATION.md:90` 一致。与上一快照相比，TLS、镜像、AR-2、AR-6 同包主链路已由最终 SHA/包证据补齐，剩余阻断为：

1. 同候选双客户端 HTTP+TLS 结果未完成（task-13 进行中）；旧证据为旧 SHA/无 SHA（P0-1）。
2. AR-6 feature-switch 默认关闭未在最终包/树复跑，文档仍把旧 D3 写成“最终树” PASS（P0-2）。
3. 文档 §2/§4/§6 与最终证据仍未对齐，存在自相矛盾与过期结论（P0-3）。
4. AR-3/AR-4/AR-5 为 PARTIAL，需在发布说明中明确接受或补证（P1-6）。
5. 发布包 `--verify-package` 日志、restore.sh runbook、旧证据标注等 P1 项未清。

**关闭条件（建议顺序）**：完成 task-13 双客户端 13/13（HTTP+TLS）→ 重跑/接受 feature-switch 默认关闭 → 补 AR-3/AR-4/AR-5 接受项或证据 → 修文档/证据口径与 P1 项 → 独立评审复核并给出最终可发布结论。本文件即为该复核的当前结论：**不可发布**。
