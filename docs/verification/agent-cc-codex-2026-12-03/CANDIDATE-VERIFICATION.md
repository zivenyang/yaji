# 远程 MCP 候选验证与状态（2026-12-03）

- **基线与候选：** 原基线 `main@d995a51`；试点候选源码 `f5fccd1` / 发行包 `24f74415…`（§2–§5 历史对照）。**GA 收口最终候选：产品提交 `acee7b8`（dirty=0）/ 发行包 `0.2.0-rc2.20261203`（archive `f9f0d4f5…`）/ 迁移 head=19**。另有 [GA 收口报告](GA-CLOSEOUT-REPORT.md) 与 [事前基线](GA-CLOSEOUT-BASELINE.md)。未推送、未部署，生产/GA 数据未访问。
- **唯一实施依据：** [ROOT-CAUSE-AND-FIX-PLAN.md](ROOT-CAUSE-AND-FIX-PLAN.md)；证据门槛见其 §4。
- **说明：** 本文件只记录**实际执行**的候选验证。未执行、被阻塞或只做了部分检查的项一律标 `PENDING`/`BLOCKED`，不写 PASS；历史 [REPORT.md](REPORT.md) 的基线结果不作为候选验收。

## 1. 候选改动摘要

### A. 入口、身份与公开分发

- 新增 `backend/internal/app`：生产 `cmd/yajid` 与隔离集成夹具共用同一公开路由装配（`/mcp`、`/oauth`、`/.well-known`、`/api`、安全头/限流），MCP 使用 `api.MCPAuthenticator`，不再以 `Auth.Resolve` 兜底。
- `0017_remote_mcp` 只增迁移：`oauth_codes.resource`/`oauth_tokens.resource`（NULL=升级前实例 API 资源）；`/mcp` canonical resource = `<PublicOrigin>/mcp`，路径元数据 `/.well-known/oauth-protected-resource/mcp`；授权码/access/refresh 绑定单一资源，交换/刷新显式切换资源返回 `invalid_target`，缺省继承。
- 入口矩阵：`/mcp` 只接受 MCP resource Bearer，`/api` 只接受实例 API Bearer（下载票据兑换路由按票据绑定例外），旧 Agent 字节 PUT 只接实例 Bearer；依赖故障不再伪装成 `invalid_grant`/401；0017 触发器在角色/状态变更事务内持久撤销全部会话、OAuth access/refresh 与未消费授权码，验票侧仅保留防御性兜底——降级期间即使没有任何请求、随后重新升权，旧凭据也不会复活。
- 工具描述符（角色/scope/功能/只读/重放动作）驱动 `tools/list`、`tools/call` 与重放；只列当前凭据满足入口条件的工具；角色/注册客户端/功能拒绝为 `isError:true` 无 challenge，可补授 scope 才返回 403 `insufficient_scope`；`initialize` 只协商支持版本并报告 `_meta.yaji.toolSchemaVersion=2`；错误 Origin 403、无效版本头 400、GET 405、通知不写业务。
- `yaji_resolve_package` 返回服务端 canonical 固定版本 + `object.download{status,url,sha256,size}`（`PublicOrigin` + canonical 包名 + 精确 SemVer）；公开 dist 缓存头改为对象校验成功后写入。
- 镜像：源站明确拒绝（packument/版本 404/410、`403 download_disabled`）持久化并优先于清理，不回退旧字节；代次比较防止迟到回源复活；`sync` 逐版复核、部分成功不刷新全量窗口、恢复逐版确认；判定文件损坏时 fail-closed。
- `whoami` 增补 `auth:{role,scopes,requestableScopes,resource}`。

### B. 上传完整生命周期

- `transferMode="put_grant"`（默认关闭）：OAuth 控制面 + 同源限用途 PUT 授权；`uploads` 显式记录 mode/完成代次/消费回执/终态保留期；`upload_slots`、`upload_grants`、`upload_orphan_objects` 责任表。
- 新入口 `PUT /api/transfers/ingress/{uploadId}` 与 `/parts/{partNo}`：只接受 `X-Yaji-Transfer-Token`；先准入（PUT、可信 HTTPS/隔离 loopback、来源粗限流），再验票/声明大小，未授权不读完整 body、不访问 RustFS、不写业务记录；分片/整包分别限额；nginx 关闭请求缓冲并固定脱敏日志。
- 创建会话在账号级 advisory lock 事务内原子核对会话数与声明字节预算并插入；完成代次冻结清单，complete 事务外校验/拼装、终态短事务 CAS；`create_version` 一次性消费（完成代次 CAS），消费回执与版本/used/操作同事务；已消费上传保留回执到明确期限。
- 旧 Web/旧 Agent 模式保持不变；旧字节 PUT 改为每次尝试唯一暂存 key + 引用替换，不再覆写可能被读取的对象；旧 REST 不接受新模式会话。
- 运维：`yaji-admin cleanup-uploads`（dry-run 默认）清退过期会话/消费回执/PUT 授权/孤儿台账；`yaji-admin cleanup` 的上传类别也删除新槽位对象。

### C. 领域命令与发布门禁

- `yaji_manage_issue(action="resolve")`：事务内先锁作品再锁 Issue，重读所有者/可写状态，原子关闭 completed + 关联修复版；HTTP 混合 PATCH 全部字段在同一事务编排，失败整体回滚。
- 发布/可见性/Issue resolve 返回类型化 `outcome{kind:applied|pending_approval,...}`（HTTP 与 MCP 同一投影）；三项工具声明 `outputSchema`。
- `idempotency_conflict` 增补 `details.reason=payload_mismatch`，仅在当前调用者确实有权查看原操作与目标时附 `originalOperationId`；通用幂等不再持久化 4xx（缺片/处理中/限流/暂时故障可续办）。
- 通知：Issue 事件登记到 `notification_outbox`；`resolve` 与业务终态同事务登记，提交后投递，失败按指数退避重试，`(user_id,dedupe_key)` 唯一保证重投不重复。
- complete 崩溃恢复：冻结代次改用短租约 `YAJI_UPLOAD_COMPLETION_LEASE`（默认 2m），启动清退上一进程遗留 claim，后台每 30s 清退过期 claim；无幂等键的 SIGKILL 后原 uploadId 可立即重试（进程级 67/67 PASS）。
- 并发治理：按作品 `pg_advisory_xact_lock` 统一审批/发布/撤回/隔离/下架/转私/归档锁序；死锁/状态竞态映射为类型化 409；首次公开“取消旧 pending + 插入新 pending”同事务，保证最多 1 条 pending（AR-5 128/128 PASS）。
- 在途暂存对象：责任台账给 2 分钟宽限，复扫跳过被槽位/完成引用的 key；失败删除路径立即到期（容量混合上传由 1–4/14 失败降为 0）。
- `GET /api/operations/{id}` 与重放按当前授权/目标事实投影；目标不可见时 `redacted:true`，不返回旧正文/目标引用。
- 迁移/备份/恢复/代理/清理/容量/威胁模型文档与示例环境变量同步；`0017` 只增，不把“只增迁移”当可降级。

## 2. 验证状态（最终冻结树，2026-12-03）

**候选冻结快照：** 候选分支 `candidate/remote-mcp-20261203`，最终候选提交 `f5fccd1`（含 AR-1/AR-2/AR-3/AR-5/AR-6 修复与证据）；`0017_remote_mcp.sql sha256=c44d0288…`；全量集成 `candidate-final2-20261203082941` 绑定 `f5fccd1`（其后仅新增证据/脚本提交）。除 AR-5 证据为 `1e33db0` 等价产品树外，其余“最终”结果均绑定 `f5fccd1` 或最终包 24f74415；AR-5 仍为 PARTIAL。未推送、未部署。D3 迁移 50/50 使用同一 0017（`c44d0288…`），但旧 D3 快照时间为旧运行，仅作历史；最终包升级链已覆盖 head16→17/备份恢复/撤销。

| 门禁 | 状态 | 证据 |
|---|---|---|
| Go 单元测试（非集成） | PASS | `YAJI_DISABLE_INTEGRATION=1 go test ./... -count=1` |
| 架构守卫 + 严格路由 | PASS | `go test ./internal/architecture`；`YAJI_ARCH_STRICT_ROUTES=1` |
| 契约 golden | PASS | `go test ./internal/contracttest`（0017/新路由/新错误码/新工具/schema/config 已显式更新） |
| 隔离 PostgreSQL + RustFS 全量集成 | PASS | `candidate-final2-20261203082941`：**exit 0，顶层测试 PASS=695，SKIP=3（仅 LDAP），FAIL=0**（断言级日志 PASS=1361，口径不同）；Q-01 必跑 31 项全 PASS |
| 镜像撤销（包测试 + 真实部署） | PASS | 包测试含故障注入；真实 proxy/sync 补证 `evidence-candidate/mirror-live-final/`：**110 PASS/0 FAIL/0 BLOCKED**（退出码 0、清理 0 残留、凭据扫描 0）——缓存字节 SHA、源站 403 后停止字节且无 stale、重启/落盘失败/清理失败/迟到回源均不复活、逐版恢复、sync 部分失败不刷新窗口 |
| 产品 nginx 配置语法 | PASS | `web/nginx.conf` 经 envsubst 后 `nginx -t` 成功（含 ingress 关缓冲/分区限额/日志脱敏 location） |
| 真实 TLS 反代（nginx edge → frontend → yajid） | PASS | `evidence-candidate/tls/final-f5fccd1/`：**20 PASS/2 SKIP/1 范围外 BLOCKED/0 FAIL**（HEAD f5fccd1 产品 clean，yajid binary SHA 记录）；401 路径元数据、错误 Origin 403 无 challenge、GET 405、无效版本头 400、ingress 405/401、edge 413、内层仅 edge、慢客户端、429、日志/证据秘密扫描 0；资源已清理 |
| 升级/恢复演练 | PASS（同包） | `evidence-candidate/upgrade-restore/final-same-package/result.txt`：完整旧包 head16→最终包升级 head17/verify 15/0→回滚拒绝→备份/全新恢复/verify 28/0→restore-cutover 5 项→旧凭据/旧审批/旧管理员负控 20/20；包 SHA 24f74415…。旧 D3 记录仅历史对照 |
| 双真实客户端闭环（HTTP 基线） | PASS | `bash scripts/agent-client-e2e/run.sh --client both` **exit 0**；证据 `evidence-candidate/clients-final/{cc,codex}` 各 **13/13 PASS、0 FAIL**、`productClean=true`、HEAD f5fccd1、包 SHA 24f74415…、凭据扫描 PASS。CC 2.1.318（MCP 2025-11-25）与 Codex 0.173.0（MCP 2025-06-18）各自独立工作目录/隔离栈、正常 OAuth 同意绑定 `/mcp` resource；整包+分片上传、建版/发布/公开、固定版匿名 SHA/大小校验、Issue、`action="resolve"` 关闭；无 legacy 上传、未调用 admin 工具 |
| 双真实客户端闭环（隔离 TLS 入口） | PASS | `evidence-candidate/clients-tls-final/`：CC 2.1.318 与 Codex 0.173.0 各 **13/13 PASS、0 FAIL**（HEAD f5fccd1）；`https://127.0.0.1` → edge nginx → frontend nginx → yajid，TLSv1.3，自签 CA 经 CA 文件信任（`SSL_CERT_FILE`/`NODE_EXTRA_CA_CERTS`/`CODEX_CA_CERTIFICATE` 等），**未关闭证书校验、未改系统信任/ hosts**；OAuth resource 为 https `/mcp`，匿名 dist 下载 TLS 校验通过，ingress PUT 5/5=200，日志脱敏 0；CC/Codex 各 13 项全 PASS |
| 新上传模式默认关闭演练 | PASS（最终包） | `evidence-candidate/upgrade-restore/feature-switch-final/`：最终包 24f74415/f5fccd1 隔离安装，容器内 `YAJI_UPLOAD_PUT_GRANT_ENABLED=false`，**23/23 PASS**——工具不出现、put_grant 创建/签发/ingress 拒绝、旧 Web/旧 Agent/票据可用；原 D3 off.json 仅历史 |
| 幂等冲突/历史披露 | PASS | `TestIdempotencyConflictDetailsAndOperationRedaction`、`TestRecoverableUploadRejectionNotSnapshotted` |
| 角色撤去不复活 | PASS | `TestAdminRoleLossRevokesTokenNoRevival`：降级后旧 admin token 被持久撤销；重新升回仍 401；新同意才可用 |

> PASS 仅指对应范围和证据；不替代 §4 未覆盖项，也不等于可发布。

## 3. AR-1～AR-6（按主方案 §4）

| 门禁 | 状态 | 已覆盖 | 未覆盖/阻塞 |
|---|---|---|---|
| AR-1 真实入口与身份 | **PASS（含权限变更持久撤销）** | 生产/集成共用装配；TLS→nginx→yajid；无 Origin/错误 Origin、无效版本头、GET 405、通知；MCP/实例/票据/旧 Agent resource 矩阵；refresh/revoke/停用/角色撤去；0017 触发器在角色/状态变更事务内持久撤销会话/token/未消费授权码；`TestAdminRoleLossRevokesTokenNoRevival` 在降级期间零请求、随后升权，旧 access/refresh/code 仍全部 401/invalid_grant（run7 通过）；依赖故障 500 不伪装 invalid_token | 依赖故障真实 DB 断连未做端到端（单测覆盖）；隔离 TLS 双客户端复跑 13/13（clients-tls-final，HEAD f5fccd1）见 §2 |
| AR-2 跨存储与业务可重试 | **PASS** | 进程级证据 `evidence-candidate/interruption/20261203T-final-0852Z/`：**68 PASS/0 FAIL** @ f5fccd1——槽位后/旧 PUT 事务中 SIGKILL 后原 uploadId 续办、RustFS 对象 SHA、孤儿台账清理；消费事务注错/终止 DB 连接/消费中 SIGKILL/响应丢失同键重试始终 1 版本；撤销/停用竞态；缺片补齐；**无幂等键 complete 在终态事务中被 SIGKILL → 重启清退遗留 claim → 原 uploadId 261ms 内重试成功、唯一版本/审计**（短租约 2m、启动清退、30s 后台清退） | 30s 后台清退未单独等待触发（启动清退与同进程过期租约测试覆盖）；多实例部署不适用当前“单实例启动清退”假设 |
| AR-3 运维回收与容量 | **PARTIAL** | `evidence-candidate/capacity/capfix/`：20 PASS/0 FAIL/11 NOTE，预算/会话/413/429/慢客户端/cleanup dry-run/RSS/CPU 与凭据扫描/清理通过，混合并发 14/14 成功 | 评审要求：S3/RustFS 删失败与慢盘未模拟、长稳/GC 并发未做、无 pprof；这些仍是 §4 未覆盖项，不能整体 PASS |
| AR-4 公开分发与镜像 | **PARTIAL** | MCP 固定版/匿名 SHA/缓存头通过；真实 proxy/sync `mirror-live-final` 110 PASS/0 FAIL（脚本证据语义已修）覆盖拒绝落盘/重启/清理失败/迟到回源/逐版恢复/sync 部分窗口 | 评审要求：works/预览/Registry/票据多入口缓存矩阵未重跑；源站 TTL 窗口内仍可能读旧字节（NOTE）；不能整体 PASS |
| AR-5 领域与审计 | **PARTIAL** | 原子 resolve/混合 PATCH、类型化 outcome、幂等冲突/历史脱敏、outbox 通过；`concurrency/ar5fix3` 128 PASS/0 FAIL，并发发布/归档/撤回/隔离/消费、审批撤销/过期/消费、锁序/重复 pending 已修 | 评审要求：HTTP 混合 PATCH 并发版本、MCP 工具级同键异参、通知可见性复核未覆盖；不能整体 PASS |
| AR-6 发布与恢复 | **PASS** | 最终同包 `24f74415…`/`gitCommit=f5fccd1`/`gitDirty=0`：完整旧包安装 head16→升级 head17/verify-install 15/0→旧包回滚拒绝→备份/全新恢复/verify-restore 28/0→`restore-cutover` 5 项（下架/转私/停用/审批 denied/admin_demote）PASS→旧凭据/旧审批/旧管理员负控 20/20→切流后 verify 15/0；证据 [`final-same-package/`](evidence-candidate/upgrade-restore/final-same-package/) | NOTE：restore.sh 自动 verify 的私有 owner 核验用了注入 verify-only 会话；fixture 将唯一 admin 降级（生产需另有管理员）；未单独重跑 claim 崩溃场景（AR-2 已有专项）；feature-switch 默认关闭已由 final 包 23/23 覆盖；D3 旧证据仅作历史参考 |
| 双客户端 | **PASS（隔离试点）** | 见 §2：CC 2.1.318 / Codex 0.173.0 在 HTTP 和隔离 TLS 各 13/13，使用正常 OAuth 和独立目录/栈，无凭据复制 | 隔离 TLS 以候选源码构建 `yajid`，不是正式解包镜像运行证明；尚无目标公网信任链证据。客户端版本固定为本次二进制。 |

## 4. 未覆盖/受限项（不得写成 PASS）

1. **AR-3 残余观察**：长稳、S3/RustFS 慢盘与删失败、连接池耗尽、APM/共享转录全量未做；PG 连接峰值含后台 worker/采样连接；无 pprof 未直采 goroutine；对象 I/O 为容器近似。AR-2 启动清退依赖单实例部署假设，多实例前需改为租约心跳/所有者令牌。
2. **AR-4 残余**：真实 proxy/sync 拒绝/重启/清理失败/迟到回源/逐版恢复已由 `mirror-live-final` 覆盖；works 文件、预览、Registry、票据多入口缓存矩阵未重跑；源站 TTL 窗口内、镜像下一次权威检查前仍可能读到旧字节（NOTE），观察到 403 后无回退。
3. **AR-5 残余**：HTTP 混合 PATCH 的并发版本、MCP 工具级同键异参、通知可见性复核未在本 run；专项证据其余项 128/128。
4. **AR-6 残余/限制**：最终同包主链路与 feature-switch 默认关闭（23/23）已 PASS；RPO/RTO 仅在旧 D3 小数据集记录，final-same-package 未重复采样；`restore.sh` 自动 verify 因私有作品 owner 与核验 Cookie 不匹配失败，需注入 verify-only owner 会话后独立 verify 28/28；fixture 将唯一管理员降级，生产变更单须确保另有活跃管理员；旧 D3 迁移只作为历史，最终包升级链已覆盖 head16→17/备份恢复/撤销。
5. **TLS SKIP/BLOCKED**：已认证 MCP token ping/通知无写入由同候选双客户端 TLS 覆盖；非受信明文 ingress 因 yajid 仅 loopback 无法在不放宽监听下构造，保持范围外 BLOCKED。
6. **双客户端**：同候选 HTTP 与隔离 TLS（自签 CA）各 13/13；仍未在公网/受信证书生产 origin 复跑，不得外推到公网客户端行为。
7. **未部署/未推送/未访问生产**；最终包 `0.2.0-rc.20261203`（archive 24f74415…）已在 dist 生成并通过 verify-package；独立评审已完成复评（[REVIEW.md](evidence-candidate/review/REVIEW.md)）：候选验收通过（仅隔离试点），GA NO-GO。

## 5. 残余风险与发布条件

- 短时 PUT 凭据对终端/宿主/模型转录本地可见；证据与日志已扫描无泄漏，但不能承诺本地不可见。
- 缓存/离线镜像不能即时撤销；已下载副本不可追回；sync 离线无严格撤销 SLA。
- 单实例容量；complete 仍整包进内存；无多实例 HA。
- 经备份回退存在 RPO；恢复必须撤销旧凭据并重放备份后的治理限制，否则会复活旧状态（final-same-package 已实测该风险）。
- **结论：独立评审复评（P0=0）确认候选验收通过：AR-1/AR-2、AR-4 镜像核心、AR-6 同包升级/恢复/撤销+feature-switch、双客户端 HTTP+TLS、发行包完整性均绑定 f5fccd1/24f74415，可用于隔离试点。GA 仍 NO-GO：AR-3/AR-4（多入口缓存矩阵）/AR-5 为 PARTIAL；AR-6 的 RPO/RTO 记录、restore.sh verify-only runbook、缓存/离线撤销 SLA、单实例容量、complete 整包内存等残余风险未关闭；未在公网受信证书 origin 复跑、未部署/未访问生产。**

## 6. 关键证据索引

- 候选集成（最终树）：`docs/verification/p1-remediation/integration-runs/candidate-final2-20261203082941/`（run.log/result.txt/metadata.txt）
- TLS 反代：`evidence-candidate/tls/final-f5fccd1/`（HEAD f5fccd1 构建 provenance、summary/result/leak-scan/cleanup）
- 升级/恢复：`evidence-candidate/upgrade-restore/result.txt` 及 migration/feature-switch/backup-restore/revocation/governance 子目录、`candidate-snapshot.txt`
- 双客户端（HTTP 基线）：`evidence-candidate/clients-final/`（HEAD f5fccd1，productClean；oauth/result/commands/transcript/agent-result）
- 双客户端（隔离 TLS）：`evidence-candidate/clients-tls-final/` + `summary.md`/`summary.json`/`candidate-metadata.json`（HEAD f5fccd1，productClean；CA 信任模式、TLSv1.3、匿名 HTTPS 下载、edge 流量、脱敏扫描）
- 镜像：`go test ./internal/mirror/...`（含 revocation_test.go 故障注入组）；真实部署补证 `evidence-candidate/mirror-live-final/`（110 PASS/0 FAIL，HEAD f5fccd1）
- 跨存储中断：`evidence-candidate/interruption/20261203T-final-0852Z/`（68 PASS/0 FAIL @ f5fccd1；含无幂等键 complete SIGKILL→重启→261ms 恢复）
- 发布脚本门禁：最终同包证据 `evidence-candidate/upgrade-restore/final-same-package/`（含 `verify-package.log`）；`release-gate/` 与旧 D3 仅历史对照
- 契约/架构：`backend/internal/contracttest/testdata/*.golden`、`backend/internal/architecture` 测试

## 7. GA 收口（2026-12-03，最终候选）

> 本节是最终候选 `acee7b8` / `0.2.0-rc2.20261203` 的 GA 收口状态；§1–§6 保留试点候选 `f5fccd1` / `24f74415…` 的历史证据，不能替代本节。汇总报告见 [GA-CLOSEOUT-REPORT.md](GA-CLOSEOUT-REPORT.md)。

- **范围：** 内网 GA（单实例）适用；公网 GA **BLOCKED**（无授权非生产域名/受信证书，未借生产流量验证）。
- **产物绑定：** archive SHA-256 `f9f0d4f5ad81ea6def32b1df3677ae8b294c00ab66a0c9a436902cfb0abac4af`；`make release-build`/`make release-verify` PASS；实际运行 app `sha256:9c901511…`、frontend `sha256:805dabc4…`、postgres `sha256:c54a696c…`、rustfs `sha256:76e467ad…`，与包 `images.manifest.tsv` 一致；架构 linux/arm64；迁移 head=19（0018/0019 实测列与约束）。

| 门禁 | 状态 | 本轮证据（绑定最终提交/实际镜像） |
|---|---|---|
| AR-1 真实入口与身份 | **PASS** | 实镜像 TLS smoke 11/11；实镜像 TLS 负控 14/14（错误 Origin 403 无 challenge、无效版本头 400、GET 405、Cookie 不可用于 /mcp 但 /api/me 200、ingress 拒绝 Cookie、RustFS 不发布、TLS1.3 校验）；双客户端 13/13；依赖故障负控 11/11（停 PG：带会话 `/api/me`=500 internal 无 invalid_token/challenge、healthz=503；恢复同会话 200）；OAuth 撤销/角色撤去不复活见最终集成。 |
| AR-2 跨存储与业务可重试 | **PASS** | 实际解包镜像 `interruption/ar2-pkg-final2-20261203T145645Z` 73/0（docker kill 后容器重启、S1/S1L/S1C/S2A-D/S3/S4/S5、唯一版本/审计、缺片补齐、撤销/停用；8 并发 smoke p95 1457.5ms/RSS 167.8MiB）；宿主同提交 `ar2-final-20261203T131435Z` 68/0 对照。 |
| AR-3 运维回收与容量 | **PASS** | 确定性回归 7 项；完整容量 `ar3-cap-full2-20261203T135752Z` 31 PASS/0 FAIL/13 NOTE（3 栈同一 `acee7b8`+yajid SHA，**30min 长稳/floor-cap/P95 为宿主同提交构建**；1800s 长稳 iterations=1678 失败 0；floor/cap 钳位、混合并发、临界包、删除失败/结果不明、后台推进、dry-run 零写、413/429）；实镜像 `ar3-pkg-20261203T131300Z` 23 PASS/0 FAIL/1 NOTE（dry-run DB/S3 零写、孤儿复扫、删除失败/不明 30s 有界责任、TLS 413/429）；实镜像另有 AR-2 的 8 并发 smoke（p95 1457.5ms/RSS 167.8MiB），PG 18>MaxConns=12 见残余。 |
| AR-4 公开分发与镜像 | **PASS** | 缓存头缺陷已修（修复前 FAIL=13 → 修复后源构建 243/0）；实镜像矩阵 `ar4-image5` 248/0/SKIP=0。 |
| AR-5 领域与审计 | **PASS** | 源构建全量 193/0；实镜像全量 `ar5-pkg-final2` 195/0（deadlock 0/0、无 500）；通知可见性 0019 与 E1–E5。 |
| AR-6 发布与恢复 | **PASS** | head19 主链路 `ar6-b-20261203T131351Z`：schema head19、0018/0019 实测、回滚拒绝、owner mismatch、feature switch、RTO 84.92s/停写 21.41s；审批已消费补充 `ar6-b-20261203T145325Z` 25/25（consumed 不复活的 409）与 RTO 72.47s/停写 14.33s；head16 `ar6-a-20261203T131812Z` RTO 114.37s/停写 15.61s；RPO 与对账范围见证据。 |
| 双客户端 | **PASS** | Claude Code 2.1.318 / Codex 0.173.0 各 13/13，经实际解包镜像 TLS 入口；独立目录、正常 OAuth、整包+分片、发布、匿名 SHA、Issue resolve；凭据扫描 0。 |
| 发行包/静态/集成 | **PASS** | release-build/verify PASS；`make verify`、`make p4-release-verify` PASS；最终隔离集成 `ga-final-20261203T131031Z` 709 PASS/0 FAIL/3 SKIP（LDAP）。 |
| 独立复评 | **PASS（两轮，P0=0/P1=0）** | 第一轮 P0：AR-2 证据须为实镜像；整改后 AR-2 `ar2-pkg-final2` 73/0、AR-6 审批已消费 25/25、AR-1 TLS 负控 14/14；第二轮 P0=0/P1=0，仅 P2 文档收尾（已更正计数）。记录：[review/20261203-independent-review.md](../../evidence-ga-closeout/review/20261203-independent-review.md)。 |

- **结论：** AR-1～AR-6 适用门槛与双客户端在最终提交/实际镜像上均已 PASS；独立复评两轮后 P0=0/P1=0（仅 P2 文档收尾已修），**内网 GA 可提请审批**（残余风险需发布责任人书面接受）；公网 GA 仍 BLOCKED，部署/切流另行审批。
