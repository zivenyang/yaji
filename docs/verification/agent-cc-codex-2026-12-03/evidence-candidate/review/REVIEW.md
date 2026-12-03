# 独立评审（最终复评）：远程 MCP 候选验收证据（task-12 / INDEPENDENT-REVIEW）

- 最终复评时点：2026-12-03 17:23–17:42 CST（Asia/Shanghai）；只读，未改代码/证据，未 git commit。
- 仓库：分支 `candidate/remote-mcp-20261203`，当前 HEAD `a8535e2`（仅证据/文档提交）；**产品提交/发行包仍为 `f5fccd1`**，`git diff f5fccd1..HEAD -- backend web deploy docker-compose.yml` 为空。
- 依据：[ROOT-CAUSE-AND-FIX-PLAN.md §4](../../ROOT-CAUSE-AND-FIX-PLAN.md)、[CANDIDATE-VERIFICATION.md](../../CANDIDATE-VERIFICATION.md)。
- 本轮核对：lead 补齐的 P0 证据（双客户端、feature-switch）、verify-package、文档收口，以及上轮 P1 是否残留。

## 1. 最终结论表

| 项目 | 判定 | 关键依据 |
|---|---|---|
| 集成 run12 | **PASS** | `candidate-final2-20261203082941`：gitCommit=f5fccd1、exit 0、顶层 695 PASS/3 SKIP（仅 LDAP）/0 FAIL、Q-01 31/31（`metadata.txt:3`、`result.txt`）。 |
| 真实 TLS 反代 | **PASS** | `tls/final-f5fccd1/`：buildHead=f5fccd1、productDiffState=clean；20 PASS/2 SKIP/1 范围外 BLOCKED/0 FAIL；SKIP 未写 PASS，已认证路径由同候选 `clients-tls-final` 覆盖；旧 TLS 运行已标历史。 |
| 双客户端 HTTP | **PASS** | `clients-final/`：CC/Codex 各 13/13；`candidate-metadata.json:9` HEAD=f5fccd1、`:20` productClean=true、`:200-202` gitCommit=f5fccd1/gitDirty=0/archive=24f74415；13 项含 put_grant 单包+4 片、发布、匿名 SHA、Issue resolve、无 legacy、未调 admin；凭据扫描 PASS。 |
| 双客户端 TLS | **PASS** | `clients-tls-final/`：CC/Codex 各 13/13；HEAD=f5fccd1、productClean=true、包 24f74415（`candidate-metadata.json:9,20,228-234`）；两客户端 `tls-stack-env.txt:3,6,8` commit/buildHead=f5fccd1、productDiffState=clean；TLSv1.3、CA cafile、匿名 dist `tlsVerified=true`。 |
| 新上传模式默认关闭（feature-switch） | **PASS** | `upgrade-restore/feature-switch-final/`：最终包 24f74415/f5fccd1 隔离安装（`install.out`），容器内 `YAJI_UPLOAD_PUT_GRANT_ENABLED=false`（`result.txt:10`），**23/23 PASS**（`result.txt:3`、`off.json` 23/23）：工具不出现、put_grant 创建/签发/ingress 拒绝、旧 Web/旧 Agent/票据可用；旧 D3 off.json 仅历史。 |
| AR-1 真实入口与身份 | **PASS** | 0017 触发器在角色/状态变更事务内持久撤销 sessions/OAuth token/code（`backend/migrations/0017_remote_mcp.sql:186-206`）；run12 `TestAdminRoleLossRevokesTokenNoRevival` PASS；同候选 TLS + 双客户端 PASS。依赖故障真实 DB 断连仍仅单测（既有残余）。 |
| AR-2 跨存储与可重试 | **PASS** | `interruption/20261203T-final-0852Z/`：68/0 @ f5fccd1；无幂等键 complete SIGKILL→重启清退 claim→**261ms** 重试成功、唯一版本/审计（`retry-latency.txt:3`、`startupReleaseLogCount=0->1:7`）；S1L 已按 2 分钟孤儿 grace 修正断言。 |
| AR-3 运维回收与容量 | **PARTIAL（合理）** | `capacity/capfix/`：20 PASS/0 FAIL/11 NOTE，绑定 efe9d29（产品树=f5fccd1）、混合上传 14/14、0 失败；S3/RustFS 删失败与慢盘、长稳/GC、pprof/APM/共享转录全量未做。 |
| AR-4 公开分发与镜像 | **PARTIAL（合理）** | `mirror-live-final/`：110 PASS/0 FAIL/0 BLOCKED @ f5fccd1（`env.txt:5,7`）；拒绝落盘/重启/清理失败/迟到回源/逐版恢复/sync 部分窗口 PASS；PASS/actual 语义已修；TTL 残余如实 NOTE。works/预览/Registry/票据多入口真实缓存矩阵未重跑。 |
| AR-5 领域与审计 | **PARTIAL（合理）** | ar5fix3 128/0，覆盖 A1–A6、D1–D7（并发审批/撤销/过期/消费/锁序，deadlock 0）；证据为 20489fc+1e33db0 等价（非字面 f5fccd1）；HTTP 混合 PATCH 并发、MCP 工具级同键异参、通知可见性未覆盖。 |
| AR-6 发布与恢复 | **PASS** | 同包 24f74415/f5fccd1/dirty=0、镜像 c7b11759/cea2468f：旧完整包 head16→升级 head17/verify-install 15/0→旧包回滚 exit1→备份/全新恢复/verify-restore 28/28→verify-install 15/0→cutover 5 项（下架/转私/停用/审批 denied/admin_demote）→旧凭据/旧审批/旧管理员负控 20/20→清理；feature-switch 23/23（`feature-switch-final/`）。NOTE：RPO/RTO 未在最终证据记录、restore.sh 自动 verify 用注入 verify-only 会话（NOTE-1/7）。 |
| 干净发行包 | **PASS** | archive 24f74415、VERSION git_commit=f5fccd1/git_dirty=0、SHA256SUMS 18/18、镜像标签 f5fccd1/镜像 ID 与 manifest 一致；`final-same-package/verify-package.log:5-6` 独立 PASS 且末尾 archive=24f74415。 |
| **最终判定** | **候选验收通过（隔离试点，非 GA）；GA 不可发布** | 证据层无 P0；P1 为文档/记录收尾项（见 §3）。 |

## 2. 两个 P0 是否关闭（结论：均已关闭）

1. **P0-1 双客户端同候选证据：已关闭。**
   - HTTP `clients-final/`：HEAD f5fccd1、productClean=true、包 24f74415；CC/Codex 各 13/13。
   - TLS `clients-tls-final/`：HEAD f5fccd1、productClean=true、包 24f74415；各 13/13；TLSv1.3/CA cafile/匿名 TLS 下载校验；per-client `tls-stack-env.txt:3,6,8` 均为 f5fccd1 clean。
   - 旧 `clients/`、`clients-tls/`、`tls/20261203T0520Z-final/` 已分别标历史，不再作为最终证据。
2. **P0-2 feature-switch 默认关闭：已关闭。**
   - `feature-switch-final/`：最终包 24f74415/f5fccd1 在隔离栈安装（`install.out`），容器内 env=false（`result.txt:10`），head=17；23/23 PASS（`result.txt:3`、`off.json`）：tools/list 隐藏 grant、put_grant 创建/签发/ingress 均拒绝，旧 Web/旧 Agent/下载预览票据可用；**未把旧 D3 结果当最终**（§2:55 已改为 feature-switch-final）。
3. **P0-3 文档收口：已关闭。**
   - `CANDIDATE-VERIFICATION.md` §4 已重写：AR-3/AR-4/AR-5 收紧 PARTIAL（`:67,:68,:70`），AR-6 改 PASS（`:71`），旧 D3/release-gate 标历史；§2 feature-switch 指向最终证据（`:55`）。

## 3. 剩余 P0 / P1 / P2

### P0（阻断候选验收/GA）

**无。** 本轮未发现核心 PASS 缺最终 SHA 证据、SKIP/NOTE 冒充 PASS、包 SHA/镜像/VERSION 不一致。

### P1（不阻断候选验收；签署文本/GA 前应修正）

| ID | 问题 | 位置 | 要求 |
|---|---|---|---|
| **P1-1** | AR-2 数字口径仍是旧的 125ms，最终证据为 **261ms**。 | `CANDIDATE-VERIFICATION.md:66`；`interruption/20261203T-final-0852Z/scenario-1c-no-idem-complete-kill/retry-latency.txt:3` | 改为 261ms（或“<5000ms，本次 261ms”）。 |
| **P1-2** | §2 与 §6 镜像证据仍指向旧 `mirror-live/`（3c18e12+脏树），而最终是 `mirror-live-final/`。 | `CANDIDATE-VERIFICATION.md:49,99` | 改指 `mirror-live-final/`；旧目录标历史。 |
| **P1-3** | §6 索引仍指向旧/历史证据：`:96` 旧 D3 `upgrade-restore/result.txt`，`:100` 旧 `0705Z-ar2`（57 PASS），`:101` 已标历史的 `release-gate/`。 | `CANDIDATE-VERIFICATION.md:96,100,101` | 改为 `final-same-package/`、`interruption/20261203T-final-0852Z/`；release-gate 标注历史。 |
| **P1-4** | `:41` 仍称“所有‘最终’结果均绑定该候选”，但 AR-5 为 1e33db0 等价且 PARTIAL、AR-3/4 为 PARTIAL；应限定为“核心 PASS/双客户端/AR-6 绑定 f5fccd1，PARTIAL 项见 §4”。 | `CANDIDATE-VERIFICATION.md:41` | 按实际分类改写。 |
| **P1-5** | AR-6 最终证据未记录 RPO/RTO（§4 AR-6 要求记录 RPO/RTO 与待对账事项）；RPO/RTO 数字只在旧 D3（d995a51）中。 | `final-same-package/result.txt`（无 RPO/RTO）；`upgrade-restore/result.txt:29-32` | 在 final-same-package 或文档补 RPO/RTO（可用备份/恢复窗口与数据量），或明确“候选阶段不承诺、GA 前补”。 |
| **P1-6** | `restore.sh` 自动 verify 因私有作品 owner 与核验 Cookie 不匹配以非零退出；注入 verify-only owner 会话后才 28/28（NOTE-1/7）。 | `final-same-package/result.txt:33,39`；`CANDIDATE-VERIFICATION.md:79` | 修正 verify-restore 选择逻辑，或把注入会话写成标准 runbook 并重跑，避免“一键恢复”误报失败。 |
| **P1-7** | §5 结论 `:90` 仍写“独立评审最终签署仍未完成”；本复评已完成，可更新为“候选验收通过（隔离试点）、GA 不可发布”。 | `CANDIDATE-VERIFICATION.md:90` | 按本文件更新结论与残余清单。 |

### P2（交付卫生，不阻断）

- `clients-tls-final/_tls-proxy-runtime/` 仍 untracked（104K，已扫描无凭据/私钥 0 命中；README 引用其作为 TLS 夹具证据）——若以 git 交付需纳入或明确排除。
- `final-same-package/result.txt` 未索引 `verify-package.log`（日志本身 PASS、SHA=24f74415）。
- §2 的 Go 单元/架构守卫/契约 golden/nginx 语法四行只有命令或断言、无日志路径（可由 run12/CI 日志补证）。
- §3 AR-5 行前有空行，Markdown 表可能断行（格式）。
- `feature-switch-final/result.txt` 记录运行期 HEAD d14f819，当前 HEAD a8535e2（仅证据提交、后端 diff 空）；建议在 result 中注明“产品仍为 f5fccd1”。
- 旧 `mirror-live/`（PASS/actual 矛盾行）与旧 D3 已由新证据取代，建议统一加“历史/被取代”说明。

## 4. AR-3/4/5 PARTIAL 是否合理（结论：合理）

- **AR-3 PARTIAL**：容量主链路 20/0 与混合上传 14/14 通过，但 S3 删失败/慢盘、长稳/GC、pprof/APM/共享转录未覆盖；符合 §4“未覆盖不得写 PASS”。
- **AR-4 PARTIAL**：mirror-live-final 覆盖真实 proxy/sync 核心撤销与缓存行为（110/0），TTL 窗口残余如实 NOTE；works 文件/预览/Registry/票据多入口真实缓存矩阵未重跑，故不能整体 PASS。
- **AR-5 PARTIAL**：128/128 覆盖并发审批/撤销/消费/锁序与 outbox；但 HTTP 混合 PATCH 并发、MCP 工具级同键异参、通知可见性未覆盖，且证据绑定 1e33db0 等价而非字面 f5fccd1，PARTIAL 是恰当口径。

## 5. AR-6 同包证据是否足以 PASS（结论：是，附 NOTE）

同包 24f74415/f5fccd1 证据已足以证明 AR-6 主链路：旧完整包安装（head16）→升级（head17/镜像 ID/verify 15/0）→旧包回滚拒绝→备份→全新恢复→verify-restore 28/28、verify-install 15/0→restore-cutover 5 项（审批 denied/admin_demote/user_disable/下架/转私）→旧凭据/旧审批/旧管理员负控 20/20→切流后 verify 15/0→清理；`verify-package.log` 独立 PASS；feature-switch 23/23 已补。

保留 NOTE：RPO/RTO 未在最终证据记录（P1-5）、restore.sh 自动 verify 需注入会话（P1-6）；不构成“伪造 PASS”，但 GA 前需补记录/runbook。

## 6. 最终判定

1. **候选验收：通过（仅限隔离试点/非 GA）。** A/B/C 核心行为、真实 TLS 入口、双客户端 HTTP+TLS、AR-2、AR-4 镜像核心、AR-6 同包升级/恢复/撤销、feature-switch、发行包完整性均已绑定 f5fccd1/24f74415；AR-3/AR-4/AR-5 以 PARTIAL 明示残余，可作为候选阶段风险接受。
2. **GA：不可发布（NO-GO）。** 阻断/未闭合项：
   - AR-3/AR-4/AR-5 PARTIAL 残余（S3 删失败/慢盘、长稳/GC、多入口缓存矩阵、HTTP 混合 PATCH 并发/MCP 工具同键/通知可见性）；
   - AR-6 的 RPO/RTO 记录与 restore.sh runbook；
   - 缓存/离线镜像撤销 SLA、单实例容量、complete 整包内存等残余风险需发布时正式接受；
   - 未部署/未推送/未访问生产，未在公网受信证书 origin 复跑客户端/入口；
   - P1-1～P1-7 文档/口径收尾（不改变证据结论，但签署文本必须一致）。
3. **P0 数量：0。** 两个 lead 指定的 P0（双客户端、feature-switch）及文档 P0-3 均关闭；剩余为 P1/P2 收尾项。

**签署建议文本**：候选版本 `f5fccd1` / 发行包 `yaji-release-0.2.0-rc.20261203-arm64.tar.gz`（archive `24f74415…`）通过隔离验收（AR-1/AR-2/AR-4 核心、AR-6 同包主链路、双客户端、feature-switch、发行包），可用于隔离试点；因 AR-3/AR-4/AR-5 残余、AR-6 RPO/RTO/runbook 及生产未部署，不具备 GA 发布条件。
