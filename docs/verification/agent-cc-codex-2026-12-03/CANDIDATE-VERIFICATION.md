# 远程 MCP 候选验证与状态（2026-12-03）

- **基线：** `main@d995a51` + 本目录候选改动（未提交、未推送、未部署；生产/GA 数据未访问）。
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
- `GET /api/operations/{id}` 与重放按当前授权/目标事实投影；目标不可见时 `redacted:true`，不返回旧正文/目标引用。
- 迁移/备份/恢复/代理/清理/容量/威胁模型文档与示例环境变量同步；`0017` 只增，不把“只增迁移”当可降级。

## 2. 验证状态（最终冻结树，2026-12-03）

**候选冻结快照：** 候选分支 `candidate/remote-mcp-20261203`，产品代码提交 `968dc39`（A/B/C 实现 `8a2ab98`，AR-1/AR-6 修复 `3c18e12`，补证 `968dc39`）；最终发行包从其后仅含证据/harness 的干净提交 `0755d40` 构建（`gitDirty=0`，backend tree 与 `968dc39` 相同：`edd826b2…`），`0017_remote_mcp.sql sha256=c44d0288…`；全量集成 `candidate-final-20261203064616` 绑定 `3c18e12`（其后仅新增证据/脚本提交）。所有“最终”结果均绑定该候选；未推送、未部署。D3 迁移 50/50 使用同一 0017（`c44d0288…`），但其快照文件仍记录旧运行时间，发布前需用最终提交重跑一次。

| 门禁 | 状态 | 证据 |
|---|---|---|
| Go 单元测试（非集成） | PASS | `YAJI_DISABLE_INTEGRATION=1 go test ./... -count=1` |
| 架构守卫 + 严格路由 | PASS | `go test ./internal/architecture`；`YAJI_ARCH_STRICT_ROUTES=1` |
| 契约 golden | PASS | `go test ./internal/contracttest`（0017/新路由/新错误码/新工具/schema/config 已显式更新） |
| 隔离 PostgreSQL + RustFS 全量集成 | PASS | `candidate-final-20261203064616`：**exit 0，PASS=693，SKIP=3（仅 LDAP 未配置），FAIL=0**；Q-01 必跑 31 项全 PASS |
| 镜像撤销（包测试 + 真实部署） | PASS | 包测试含故障注入；真实 proxy/sync 补证 `evidence-candidate/mirror-live/`：**110 PASS/0 FAIL/0 BLOCKED**（退出码 0、清理 0 残留、凭据扫描 0）——缓存字节 SHA、源站 403 后停止字节且无 stale、重启/落盘失败/清理失败/迟到回源均不复活、逐版恢复、sync 部分失败不刷新窗口 |
| 产品 nginx 配置语法 | PASS | `web/nginx.conf` 经 envsubst 后 `nginx -t` 成功（含 ingress 关缓冲/分区限额/日志脱敏 location） |
| 真实 TLS 反代（nginx edge → frontend → yajid） | PASS | `evidence-candidate/tls/20261203T0520Z-final/`：**20 PASS/2 SKIP/1 范围外 BLOCKED/0 FAIL**；401 路径元数据、错误 Origin 403 无 challenge、GET 405、无效版本头 400、ingress 405/401、edge 413、内层仅 edge、慢客户端、429、日志/证据秘密扫描 0；资源已清理 |
| 升级/恢复演练 | PASS（必需项） | `evidence-candidate/upgrade-restore/`：迁移 50/50、开关关闭 23/23、备份+恢复 verify-restore 28/28、verify-install 15/15、撤销负控 9/9、正控 8/8、治理重放 9+12；实际 head=17。受限项见 §4 |
| 双真实客户端闭环（HTTP 基线） | PASS | `bash scripts/agent-client-e2e/run.sh --client both` **exit 0**；证据 `evidence-candidate/clients/{cc,codex}` 各 **13/13 PASS、0 FAIL**、凭据扫描 PASS。CC 2.1.318（MCP 2025-11-25）与 Codex 0.173.0（MCP 2025-06-18）各自独立工作目录/隔离栈、正常 OAuth 同意绑定 `/mcp` resource；整包+分片上传、建版/发布/公开、固定版匿名 SHA/大小校验、Issue、`action="resolve"` 关闭；无 legacy 上传、未调用 admin 工具 |
| 双真实客户端闭环（隔离 TLS 入口） | PASS | `evidence-candidate/clients-tls/`：CC 2.1.318 与 Codex 0.173.0 各 **13/13 PASS、0 FAIL**；`https://127.0.0.1` → edge nginx → frontend nginx → yajid，TLSv1.3，自签 CA 经 CA 文件信任（`SSL_CERT_FILE`/`NODE_EXTRA_CA_CERTS`/`CODEX_CA_CERTIFICATE` 等），**未关闭证书校验、未改系统信任/ hosts**；OAuth resource 为 https `/mcp`，匿名 dist 下载 TLS 校验通过，ingress PUT 5/5=200，日志脱敏 0；CC/Codex 各 13 项全 PASS |
| 新上传模式默认关闭演练 | PASS（最终树） | D3 `feature-switch/off.json` 23/23；开启/再次关闭两组未在最终树重跑，标参考（见 §4） |
| 幂等冲突/历史披露 | PASS | `TestIdempotencyConflictDetailsAndOperationRedaction`、`TestRecoverableUploadRejectionNotSnapshotted` |
| 角色撤去不复活 | PASS | `TestAdminRoleLossRevokesTokenNoRevival`：降级后旧 admin token 被持久撤销；重新升回仍 401；新同意才可用 |

> PASS 仅指对应范围和证据；不替代 §4 未覆盖项，也不等于可发布。

## 3. AR-1～AR-6（按主方案 §4）

| 门禁 | 状态 | 已覆盖 | 未覆盖/阻塞 |
|---|---|---|---|
| AR-1 真实入口与身份 | **PASS（含权限变更持久撤销）** | 生产/集成共用装配；TLS→nginx→yajid；无 Origin/错误 Origin、无效版本头、GET 405、通知；MCP/实例/票据/旧 Agent resource 矩阵；refresh/revoke/停用/角色撤去；0017 触发器在角色/状态变更事务内持久撤销会话/token/未消费授权码；`TestAdminRoleLossRevokesTokenNoRevival` 在降级期间零请求、随后升权，旧 access/refresh/code 仍全部 401/invalid_grant（run7 通过）；依赖故障 500 不伪装 invalid_token | 依赖故障真实 DB 断连未做端到端（单测覆盖）；隔离 TLS 双客户端复跑 13/13 见 §2 |
| AR-2 跨存储与业务可重试 | **PARTIAL** | 新增进程级证据 `evidence-candidate/interruption/20261203T0705Z-ar2/`：**57 PASS/0 FAIL/0 SKIP**——槽位后/旧 PUT 事务中 SIGKILL 后原 uploadId+原幂等键续办、RustFS 对象 SHA、孤儿台账清理；消费事务注错/终止 DB 连接/消费中 SIGKILL/响应丢失四种情况同键重试始终 1 版本；撤销/停用竞态；缺片补齐原键 complete；均 PASS | 发现一个未关闭缺口：`complete` **未带 `_meta.idempotency_key`** 时，若在 claim 短事务提交后终态事务中被 SIGKILL，`completion_id` 会占用到 lease 过期，同参重试返回 `processing`，且无启动/后台清退过期 claim；带幂等键路径可立即重试。需另立修复（强制 complete 幂等键或清扫超期 claim）后再判 AR-2 PASS。 |
| AR-3 运维回收与容量 | **PARTIAL** | 未授权不读 body/不写 uploads/ops/idem/audit/slots；来源限流；预算原子；TLS 413/429/慢客户端；清理命令；槽位/孤儿台账；日志扫描 0 | 目标负载 P95/内存/临时盘/连接池/对象 I/O、慢链路临界包、APM 快照/共享转录扫描、cleanup dry-run 零写证据未完整执行 |
| AR-4 公开分发与镜像 | **PASS** | MCP 固定版+匿名 SHA/大小；关下载无 URL/403；缓存头在对象校验后；真实 proxy/sync 部署 110/0 覆盖拒绝落盘、重启、清理失败、迟到回源、逐版恢复、sync 部分失败窗口 | 未把 works 文件/预览/Registry/票据多入口真实缓存矩阵作为候选证据重跑；源站 TTL 窗口内、镜像下一次权威检查前仍可能读到旧字节（已记录 NOTE，观察到 403 后无回退） |

| AR-5 领域与审计 | **PARTIAL** | 原子 resolve + HTTP 混合 PATCH 回滚；类型化 outcome；幂等冲突 details/历史脱敏；通知 outbox 失败重试幂等；auto/manual 既有回归 | 未单独构造并发撤回/归档与审批撤销/消费竞态；通知投递仅注入单类失败 |
| AR-6 发布与恢复 | **PARTIAL** | 0016→0017 迁移 50/50、部分失败后重试、旧二进制拒绝 17；备份恢复 28+15；恢复后撤销/正负控；下架/转私/停用重放不复活；`upgrade.sh`/`rollback.sh` 已加实际 head 兼容门禁；`restore-cutover.sh` 实测 PASS/失败回滚/缺证据拒绝；**干净候选包**（`gitCommit=0755d40`、`gitDirty=0`、archive SHA `a3ccfafa…`/镜像 ID 记录）在全新旧栈升级成功（head17，verify-install 15/0），并用**完整旧发行包**（含 images.tar.gz）验回滚拒绝；证据 [`release-gate/`](evidence-candidate/upgrade-restore/release-gate/) | 审批撤销、角色降级恢复场景未在恢复演练构造；独立评审尚未完成；迁移/备份证据部分仍指向旧快照运行，需要用最终包同 SHA 重跑一轮 D3 才能作为最终发行证据。 |
| 双客户端 | **PASS** | 见 §2：CC 2.1.318 / Codex 0.173.0 各 13/13，正常 OAuth 资源绑定、put_grant 单包+分片、发布、匿名下载 SHA、Issue resolve；独立目录/独立栈；token 未复制 | 运行期间属隔离 loopback HTTP，不是 TLS+公网 origin；客户端版本固定为本次二进制 |

## 4. 未覆盖/受限项（不得写成 PASS）

1. **AR-2 剩余缺口**：`complete` 无 `_meta.idempotency_key` 时，终态事务中进程崩溃会留下未清退的 completion claim（重试 `processing` 到 lease 过期）；需强制幂等键或后台清退后再关闭 AR-2。RustFS 慢盘/删除结果不明跨进程、目标负载与临界包、代理连接池/临时盘预算仍未实测（AR-3）。
2. **AR-4 镜像真实部署**：仅包级故障注入；真实源站→proxy/sync 的拒绝落盘失败/重启/删除失败/迟到回源、多入口缓存矩阵未在候选镜像上跑。
3. **AR-5 并发/审批**：并发撤回/归档、审批撤销、通知多类失败未构造独立证据。
4. **AR-6 发行包与审批/角色恢复**：未生成 `images.tar.gz`/SHA256SUMS/镜像 digest 绑定；旧镜像拒绝仅用旧二进制证明；审批撤销与角色降级重放无 fixture；恢复撤销/治理重放仍需人工脚本，未内置 restore.sh。
5. **TLS SKIP/BLOCKED**：已认证 MCP token ping 依赖真实 OAuth（由双客户端覆盖）；非受信明文 ingress 因 jajid 仅 loopback 无法在不放宽监听下构造，保持 BLOCKED。
6. **双客户端**：已完成隔离 loopback HTTP 与隔离 TLS（自签 CA）两轮，均 13/13；仍未在公网/受信证书生产 origin 复跑，不得外推到公网客户端行为。
7. **未部署/未推送/未访问生产**；候选镜像与发行包未生成，发布需用同一 SHA 重新构建并重跑门槛。

## 5. 残余风险与发布条件

- 短时 PUT 凭据对终端/宿主/模型转录本地可见；证据与日志已扫描无泄漏，但不能承诺本地不可见。
- 缓存/离线镜像不能即时撤销；已下载副本不可追回；sync 离线无严格撤销 SLA。
- 单实例容量；complete 仍整包进内存；无多实例 HA。
- 经备份回退存在 RPO；恢复必须撤销旧凭据并重放备份后的治理限制，否则会复活旧状态（D3 已实测该风险）。
- **结论：核心 A/B/C 产品行为与双真实客户端闭环已落地并验证；但按 §4 全套退出标准，AR-2/AR-3/AR-5/AR-6 仍有上述 PARTIAL 项，且未产出绑定 digest 的发行包/独立评审。因此当前不具备正式发布/GA 条件；可用于继续隔离试点与补齐验收，不能宣称全部 AR 门槛通过。**

## 6. 关键证据索引

- 候选集成（最终树）：`docs/verification/p1-remediation/integration-runs/candidate-final-20261203064616/`（run.log/result.txt/metadata.txt）
- TLS 反代：`evidence-candidate/tls/20261203T0520Z-final/`（summary.md/result.json/leak-scan.json/cleanup.txt）
- 升级/恢复：`evidence-candidate/upgrade-restore/result.txt` 及 migration/feature-switch/backup-restore/revocation/governance 子目录、`candidate-snapshot.txt`
- 双客户端（HTTP 基线）：`evidence-candidate/clients/cc/`、`.../codex/`（oauth.json、result.json、commands.log、transcript.sanitized.jsonl、agent-result.json）
- 双客户端（隔离 TLS）：`evidence-candidate/clients-tls/{cc,codex}/` + `summary.md`/`summary.json`（CA 信任模式、TLSv1.3 握手、匿名 HTTPS 下载、edge 流量、脱敏扫描）
- 镜像：`go test ./internal/mirror/...`（含 revocation_test.go 故障注入组）；真实部署补证 `evidence-candidate/mirror-live/`（110 PASS/0 FAIL）
- 跨存储中断：`evidence-candidate/interruption/20261203T0705Z-ar2/`（57 PASS/0 FAIL/0 SKIP；含无幂等键 complete 的未关闭观察）
- 发布脚本门禁：`evidence-candidate/upgrade-restore/release-gate/`（head 拒绝、完整包升级成功、restore-cutover PASS/回滚）
- 契约/架构：`backend/internal/contracttest/testdata/*.golden`、`backend/internal/architecture` 测试
