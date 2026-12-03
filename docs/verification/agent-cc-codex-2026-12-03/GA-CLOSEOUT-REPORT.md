# 远程 MCP：GA 收口实施与验收报告（内网范围）

- 报告时点：2026-12-03（Asia/Shanghai）本轮收口完成后。
- 仓库/分支：`/Users/yangziwen/workspace/git/zivenyang/yaji`，`candidate/remote-mcp-20261203`。
- 冻结产品提交：`acee7b8e1cce692f7e7c537a6bbf78689f88fbfa`（`git_dirty=0` 构建）。
- 新候选发行包：`dist/yaji-release-0.2.0-rc2.20261203-arm64`，archive `yaji-release-0.2.0-rc2.20261203-arm64.tar.gz`，**SHA-256 `f9f0d4f5ad81ea6def32b1df3677ae8b294c00ab66a0c9a436902cfb0abac4af`**。
- 依据：[GA-CLOSEOUT-PLAN.md](GA-CLOSEOUT-PLAN.md)、[ROOT-CAUSE-AND-FIX-PLAN.md](ROOT-CAUSE-AND-FIX-PLAN.md) §3.1/§4、[GA-CLOSEOUT-BASELINE.md](GA-CLOSEOUT-BASELINE.md) 事前阈值。
- 范围声明：本轮只做**内网单实例 GA** 的隔离验收；**公网 GA 为 BLOCKED（范围外）**——没有已授权的非生产公网域名与受信证书，不以生产流量或自签证书冒充公网信任链。脚本通过不构成切流批准，本报告不部署、不推送、不合并。

## 1. 结论摘要

| 项 | 判定 | 说明 |
|---|---|---|
| 内网 GA（本轮适用） | **可提请 GA 审批**（独立复评 P0=0/P1=0；残余风险需发布责任人书面接受） | AR-1～AR-6 适用门槛与双客户端均已在最终提交/实际解包镜像上关闭；复评两轮记录见 §8 与 `evidence-ga-closeout/review/`。 |
| 公网 GA | **BLOCKED（范围外）** | 缺授权的非生产公网域名与公开受信证书；未借生产流量验证。 |
| 部署/切流 | **未执行** | 本报告只提交审批材料；部署与切流需另行批准。 |
| 试点包 `f5fccd1` / `24f74415…` | 历史对照，保留不覆盖 | 本轮所有结论绑定 `acee7b8` / `f9f0d4f5…`，不复用旧结果。 |

## 2. 候选与产物身份（实际运行镜像）

| 项 | 值 |
|---|---|
| 产品提交 | `acee7b8e1cce692f7e7c537a6bbf78689f88fbfa`，`git_dirty=0` |
| 发行包版本/架构 | `0.2.0-rc2.20261203` / `linux/arm64` |
| 包 archive SHA-256 | `f9f0d4f5ad81ea6def32b1df3677ae8b294c00ab66a0c9a436902cfb0abac4af` |
| compose sha256 | `5815cb3a4edead38922c6f78d8fa78f8e7ab46afb713cc4f5f42806a235460fe` |
| 迁移 head | **19**（0017 原样未改；0018 upload claim；0019 notification suppression） |
| app 实际镜像 ID | `sha256:9c9015112f89d4c0dbfc114d157c2edcc23bf767613cbbf4d0d73a572e4f7cb8`（与包 `images.manifest.tsv` 一致） |
| frontend 实际镜像 ID | `sha256:805dabc44dcd79ef2c85a2c5bf330fc25973bd84959a221df41f8aad523e7100` |
| PostgreSQL/RustFS | `sha256:c54a696c…` / `sha256:76e467ad…`（包内固定 digest 镜像） |
| 发布构建/复核 | `make release-build` exit 0；`make release-verify PACKAGE=<解包绝对路径>` PASS |
| 代理/缓存配置 | 实镜像内 frontend nginx + 验收 TLS edge / 共享缓存 nginx `proxy_cache`；配置与命中证据见 §7 |

> 双客户端、AR-1 故障注入、AR-6 恢复演练均在**解包后的实际 app/frontend 镜像**上运行（image ID 与包清单逐一比对），不是源码重编译贴包 SHA。

## 3. 本轮实施内容（提交 `acee7b8`）

### AR-3 上传对象回收（持久认领）
- 新增只增迁移 `0018_upload_object_claims.sql`：`upload_orphan_objects.claimed_at/claim_token` + 可认领部分索引；不改 0017。
- 新增 `internal/uploadgc` 统一生命周期：短事务持久认领（复核 slot/part/uploads 引用与活跃 completion claim）→ 事务外有界对象 I/O（默认 30s 删除超时）→ 成功 CAS 销账 / 失败与结果不明 `attempts+1`、退避、清认领保留责任；`ReleaseRegistration` 在登记事务内仅当未被认领时转正（否则回滚并 409 `upload_object_reclaimed`）；`ReestablishLateObject` 重建迟到对象责任。
- API put_grant 槽位登记、multipart complete 终态、旧单包/分片 PUT 登记共用该协调点；yajid 新增 `RunUploadLifecycleEvery`（后台 30s 推进），`yaji-admin cleanup-uploads` 与 `stats/retention` 上传类别共用同一规则；dry-run 零写。
- 确定性回归（新文件 `uploads_reclaim_test.go`）覆盖：登记先提交→对象不删；回收先认领→迟到写入 409 且不登记 slot、责任重建后复扫删除；迟到对象复扫；删除明确失败/结果不明；删除超时；dry-run 零写；无前台请求时后台推进。修复前旧实现失败证据保留在 `ar3-prefix-legacy3`。
- `scripts/capacity-ar3.sh` 扩展确定性回收顺序、慢客户端/读写、删除失败/不明、预算钳位、混合并发、长稳、指标与脱敏扫描。

### AR-4 多入口分发与共享缓存
- 修复“成功元数据先写 public 缓存头、随后拒绝/500 沿用它”的缺陷：`httpx.WriteError` 统一强制 `private, no-store`；works 文件对象缺失/损坏由 404+public 改为 500+private,no-store；包与 Registry 别名 308 统一 `private, no-store`；`registry.handleFile` 策略判定先于对象读取。同步 `docs/api-contract.md` 缓存条款与新增回归测试。
- 新增 `scripts/ar4-cache-matrix.sh` + `deploy/verify-cache/`：真实 TLS edge + nginx `proxy_cache` 共享缓存 + 内层 frontend + 独立 TLS 预览 origin；覆盖包 dist、Registry packument/manifest/dist/files、works 文件正文、下载票据、独立 origin 预览、匿名对象访问；治理态（关下载/转私/下架/隔离/撤回/别名标签/缺失损坏）与 GET/HEAD/If-None-Match/TTL/回源不可达/明确拒绝。
- 修复前矩阵 FAIL=13、修复后源构建矩阵 PASS=243/0；**实际解包镜像矩阵 PASS=248/0**（`yajidSource=package-image`，image ID 绑定一致）。

### AR-5 并发边界与通知可见性
- 通知 `Dispatch` 投递前用读取侧同一 Issue 策略（新 `notifications/issuevis` → `policy.EvaluateIssue`）复核接收者：确定不可读 → 新增只增迁移 `0019_notification_suppression.sql` 的 `suppressed` 终态（不产生通知行/未读侧漏）；依赖故障 → `failed` + 指数退避可重试；合法重投按 dedupe 至多一份；读取侧同步复用同一判定。
- `scripts/concurrency-ar5.sh` 新增 E1–E5：HTTP 混合 PATCH vs 归档/撤回、MCP resolve 并发、MCP 同键同参重放/异参冲突、失权后操作查询与重放负控、通知可见性（投递前抑制/投递后不可见/依赖故障重试）。
- 顺带最小修复（经 lead 授权 scope 例外）：`mcpReplayGuard` 把已认证 actor 注入 request context（修复 /mcp 同键重放误判匿名 401）；`canDiscloseOperation` 在无可复核目标引用时 fail-closed（不披露 originalOperationId）。

### AR-6 恢复、切流与 Runbook
- `scripts/restore.sh`：自动核对改为**只读快照**（head/表计数/全量对象 SHA/引用/桶匿名拒绝），移除 `--skip-verify`/`--owner-cookie-file`（传入即拒绝）。
- `scripts/verify-restore.sh` 两阶段：默认快照核对；显式 `--auth-verify --private-work-id --owner-id --login-user --login-password-file` 在治理对账/撤销后，用恢复目标正常登录的短期会话跑私有 200/匿名 404/owner mismatch 负控，logout 失效；禁止生产 Cookie、DB 注入会话与跳过。
- `deploy/release/restore-cutover.sh`：显式 `--schema head16|head17|head18|head19|auto`；写前绑定备份 `postgresDumpSha256/rustfsDataSha256/metadata head`、目标 project/实例/实际卷/实际 head；head16 不要求 0017 新表，head17/18/19 分别校验 0018/0019 标记；未知更高 head 阻断；缺变更单/缺记录/空变更未声明已核实零变更即拒绝；dry-run 零写；单事务撤销+治理重放+活跃管理员校验，结果不明操作只登记不补做。
- 新增 `scripts/ar6-restore-drill.sh` + `deploy/release/ar6-fixture.py`：head16 旧包路径、候选包路径、feature switch 默认关闭→启用→在途授权再关闭、200+ 作品合成基线、RPO/RTO/停写/对账范围、旧凭据/票据/上传/PUT 授权/停用/降权/审批撤销/下架/转私/关下载负控、清理与脱敏。
- 同步 `docs/upgrade-deploy.md`、`docs/backup-restore.md`、`docs/upgrade-rollback.md`、`deploy/release/README.md` 的 Runbook。

## 4. 逐门槛结果（最终候选）

| 门槛 | 状态 | 关键断言与证据 |
|---|---|---|
| **AR-1 真实入口与身份** | **PASS** | 实镜像 TLS edge→frontend→yajid：smoke 11/11（TLS1.3、healthz/instance、未认证 /mcp 401 challenge+resource_metadata、edge 头、ingress 限额、RustFS 不发布、匿名包拒绝）；双客户端实镜像 TLS 13/13；依赖故障负控 11/11（停 PG 后带会话 `/api/me`=500 `internal` 无 invalid_token/challenge、healthz=503 unhealthy；恢复后同会话 200、MCP challenge 回归）；实镜像 TLS 负控 14/14（错误 Origin 403 无 challenge、无效 `MCP-Protocol-Version` 400、GET /mcp 405、Web Cookie 不能用于 /mcp 但对 /api/me 200、ingress 拒绝 Cookie、RustFS 无宿主发布端口、TLS1.3 证书校验开启）；OAuth 撤销/角色撤去不复活由最终集成 `TestAdminRoleLossRevokesTokenNoRevival` 等 PASS；通知业务零写由最终集成/双客户端路径覆盖（未单独在实镜像构造，属覆盖边界）。 |
| **AR-2 跨存储与业务可重试** | **PASS** | **实际解包镜像** `interruption/ar2-pkg-final2-20261203T145645Z`：**73 PASS/0 FAIL**（package-stack 实镜像；app image `9c9015…`、head=19、archive SHA 绑定；`docker kill -s KILL` 后按 restart policy 重启、S1/S1L/S1C/S2A-D/S3/S4/S5；唯一版本/审计、无幂等键 complete 恢复、缺片补齐、撤销/停用竞态；8 并发生命周期 smoke p95 1457.5ms、RSS 167.8MiB、0 错误/5xx）。宿主同提交 `interruption/ar2-final-20261203T131435Z` 68/0 保留为补充对照。 |
| **AR-3 运维回收与容量** | **PASS** | 确定性回归 7 项（先证旧实现失败）；完整容量 `ar3-cap-full2-20261203T135752Z` **PASS=31/FAIL=0/NOTE=13**（3 栈同一 git SHA `acee7b8`/产品树 diff/yajid 二进制 SHA，属宿主同提交构建；1800s 长稳 iterations=1678、失败 0；floor 100MiB/cap 1GiB 钳位、混合并发 14/14、临界合法包、确定性回收两种顺序、删除明确失败/结果不明责任保留与恢复、后台无前台推进 4.2s、dry-run 零写、413/429、50 会话均 PASS）；实镜像复核 `ar3-pkg-20261203T131300Z` **PASS=23/0/1NOTE**（cleanup dry-run DB 指纹+S3 61→61 零写、孤儿 seed 后 execute 删除销账、停 RustFS 明确失败保责任+恢复销账、pause RustFS 结果不明 30s 有界+恢复销账、TLS 入口 413/429 预算边界）；指标 RSS 峰值 179.7MiB、P95 单包 767.5ms/4 片 2461.6ms/MCP 读 35.9ms/写 98.0ms、长稳 0 失败；三栈与包栈清理 0 残留。**证据级别说明**：30min 长稳/floor-cap/P95 来自宿主进程（同冻结提交构建），实镜像另有 upload 生命周期/限值复核与 8 并发容量 smoke（p95 1457.5ms、RSS 167.8MiB，见 AR-2 实镜像证据）；两者合读，不把宿主指标冒充容器级。 |
| **AR-4 公开分发与镜像** | **PASS** | 产品缓存头缺陷已修（修复前 FAIL=13 → 修复后源构建 PASS=243/0）；实镜像矩阵 `ar4-image5` PASS=248/0/SKIP=0/NOTE=15（240 请求、4×304；包栈与缓存清理 PASS）：dist/Registry/works/票据/预览/匿名对象多入口，GET/HEAD/If-None-Match，关下载/转私/下架/隔离/撤回/别名标签/缺失损坏，拒绝后无错误 304/公共缓存头/旧字节，旧票据停止兑换，TTL/到期重验/回源不可达/恢复；`mirror-live` 真实 proxy/sync 撤销核心保留为对照。 |
| **AR-5 领域与审计** | **PASS** | 源构建全量 `ar5-closeout-final-20261203T120747Z` PASS=193/0；**实镜像全量 `ar5-pkg-final2-20261203T132213Z` PASS=195/0**（deadlock 0/0、无 500、E1–E5、manual 阶段注入/恢复）；DB 集成通知可见性 2/2、目标 API 集成 3/3；E3 重放/冲突、E4 失权查询/重放、E5 suppressed/未读/重试至多一份。 |
| **AR-6 发布与恢复** | **PASS** | **head19 候选路径** `ar6-b-20261203T131351Z`：head=19、cutover `--schema head19 --expect-head 19`、备份 head=19、0018/0019 列与约束实测、旧镜像回滚拒绝（19>16）、错目标/未知更高 head/摘要/缺变更单/缺记录/错 schema 负控、dry-run 零写、execute（active creds 0、activeAdmins=1、unresolved 不补做）、owner mismatch 实跑负控、feature switch 23+6+6、旧凭据/治理负控 21/21；RTO 84.92s / 停写 21.41s / RPO 60s（含演练操作，218 作品/221 版本/667 blobs/680 对象）。**head16 旧包路径** `ar6-a-20261203T131812Z` PASS：旧包安装/备份/恢复/旧 verify、repo 新 restore.sh 快照自动核对（无 Cookie）、head16 cutover、auth 正负控、RTO 114.37s / 停写 15.61s / RPO 17s；清理 0 残留。**审批状态矩阵补充**（`ar6-b-20261203T145325Z`，最终包复跑）：pending approval_cancel→denied 与**审批已消费**（真实 API approve→consume）在备份/恢复/cutover 后仍为 `consumed`、再次 approve/deny 均 409 `approval_consumed`、作品状态未回退；负控 25/25 PASS，RTO 72.47s / 停写 14.33s / RPO 53s；注册权限收窄未单独构造（NOTE，不写 PASS）。 |
| **双客户端（真实二进制）** | **PASS** | 实际解包镜像 TLS 入口：Claude Code 2.1.318 与 Codex CLI 0.173.0 各 **13/13 PASS**，独立工作目录、正常 OAuth 同意、整包+4 分片 put_grant、建版/发布/公开、固定版匿名 HTTPS 下载 SHA/大小校验、Issue + resolve；edge 日志记录 ingress PUT 200（cc 5 次；codex 日志 10 次为同一 edge 累计，含前序 cc 的 5 次，独立校验按各自 uploadId/SHA/DB 归属）；未用操作员适配器/Web 代做/凭据复制；证据扫描 0 凭据。 |
| **发行包/静态/集成** | **PASS** | `make release-build` + `make release-verify` PASS；`make verify` PASS（gofmt/vet/build/单测/架构/web）；`make p4-release-verify` PASS；最终隔离集成 `ga-final-20261203T131031Z` **709 PASS/0 FAIL/3 SKIP（仅 LDAP）**，Q-01 必跑全 PASS、cleanupFailures=0；发布包内 restore/verify-restore/restore-cutover/backup 与冻结提交逐文件 SHA 一致。 |

## 5. 实测数据摘要

- AR-3 完整容量 `ar3-cap-full2-20261203T135752Z`：PASS=31/FAIL=0/NOTE=13；1800s 长稳 iterations=1678 失败 0；RSS 峰值 179.7MiB；P95 单包 767.5ms、4 片 2461.6ms、MCP 读 35.9ms、写 98.0ms；floor/cap 预算钳位 PASS。实镜像 `ar3-pkg-20261203T131300Z`：PASS=23/0/1NOTE（dry-run 零写、孤儿复扫、删除失败/不明有界责任、413/429）。run1 `ar3-cap-full-20261203T132008Z` 保留为“并行脚本改动导致 BIND 失败”的证据，不写成 PASS。
- AR-2 实镜像中断/续办：PASS=73/0；8 并发混合上传 smoke p95=1457.5ms、RSS 峰值 167.8MiB、0 错误/5xx；宿主同提交 68/0 为对照。
- AR-5 实镜像：PASS=195/0，app/PG deadlock=0/0，E1–E5 全 PASS。
- AR-4 实镜像（`20261203T225000Z-ar4-image5`）：PASS=248/FAIL=0/SKIP=0/NOTE=15；拒绝响应 `private, no-store`；旧票据撤销后 404/409；缓存窗口上限 60s（dist）/30s（Registry 元数据）如实记录。
- AR-6 RPO/RTO：head19 完整 RTO 84.92s、停写 21.41s、RPO 60s；审批补充复跑 RTO 72.47s、停写 14.33s、RPO 53s；head16 RTO 114.37s、停写 15.61s、RPO 17s；停写窗口内写入接受均为 0；备份后受控写入在恢复快照中不存在，单独列为需对账/丢失项，不自动补做。
- 双客户端：各 13/13；包 SHA/实际 image ID/迁移 head/TLS CA 均绑定在证据中。
- AR-1 实镜像 TLS 负控：14/14 PASS（错误 Origin/无效版本头/GET 405/Cookie 路由隔离/ingress Cookie 拒绝/RustFS 不发布端口/TLS 校验）。

## 6. 残余风险与需发布责任人书面接受的事项

1. **公网 GA 未验证/未授权**：本轮只覆盖内网 GA；公网需授权非生产域名、受信证书与目标代理环境补证，否则保持 BLOCKED。
2. **隔离基线 ≠ 目标容量**：200+ 作品/版本、单宿主 10C/16GiB 的 P95/RSS/RTO 不代表生产目标；上线前需在目标硬件按同一脚本复测并由责任人接受容量/时长上限。
3. **缓存与离线撤销窗口**：共享缓存/reverse proxy/镜像在 TTL（dist 60s、Registry/元数据 30s）内可能继续返回已确认的公开旧字节；离线镜像不承诺严格撤销 SLA；已下载副本不可追回。
4. **单实例假设**：上传完成 claim 的启动清退/回收推进依赖单实例部署；多实例前需改为租约心跳/所有者令牌；无 HA。
5. **complete 仍将整包合并在内存**（峰值≈整包），未改流式拼装；容量预算按实测接受。
6. **短时 PUT 凭据本地可见性**：纯 shell 直传时凭据对终端/宿主/模型转录本地可见；证据/日志已扫描无泄漏，但不承诺本地不可见。
7. **错误语义**：依赖故障时认证路径返回 500 `internal`（暂时性、无 challenge、恢复后同会话有效）；未改为 503 类型化错误，接受为当前语义。
8. **AR-6 限制**：审批“已消费”已补真实 API fixture 并复跑 PASS；注册权限收窄未单独构造 fixture（NOTE，不写 PASS）；RPO/RTO 为隔离基线；旧包冻结 verifier 仍按 order-by-id + 备份前真实登录 Cookie（属旧包自身行为，新包已改为只读快照）。
9. **AR-3 观测缺口与环境**：未接入 APM/pprof，goroutine/对象级 I/O 计数器与临时盘计数为近似；长稳为 30 min 级、容量主指标来自宿主进程同提交构建（实镜像另做 upload 生命周期/限值与容量 smoke）；PG 连接峰值 18 高于 pgxpool MaxConns=12 账面值（含后台 worker/采样连接，未耗尽），需 Linux/目标环境专项复核。
10. **AR-5 残余**：非 Issue 通知沿用既有投递语义；Issue 隐藏但作品可读时 HTTP 操作投影只复核作品级可读（无正文，含 issueId/workId/number 摘要）；已如实登记，不豁免泄漏负控。

上述 1–10 需在 GA 审批时由发布责任人逐项接受；任何一项不接受，则该项对应适用范围仍为 NO-GO。

## 7. 证据索引（新 run ID，未覆盖旧证据）

- 基线与方案：`GA-CLOSEOUT-BASELINE.md`、`GA-CLOSEOUT-PLAN.md`、`ROOT-CAUSE-AND-FIX-PLAN.md`。
- 发行包/身份：`dist/yaji-release-0.2.0-rc2.20261203-arm64/{VERSION,images.manifest.tsv,SHA256SUMS}`；`evidence-ga-closeout/gates/{release-verify.log,make-verify.log,p4-release-verify.log,script-hashes.txt,archive-identity.txt}`。
- 集成/静态：`docs/verification/p1-remediation/integration-runs/ga-final-20261203T131031Z/`。
- 实镜像入口与配置：`evidence-ga-closeout/final-pkg-20261203T124935Z/`（package-identity/config/smoke/clients）、`evidence-ga-closeout/depcheck-20261203T131246Z/`（AR-1 依赖故障 + TLS/nginx 配置证据）、`evidence-ga-closeout/ar1tls-20261203T144802Z/ar1-tls-negatives/`（AR-1 实镜像 TLS 负控 14/14）。
- AR-2：`evidence-candidate/interruption/ar2-pkg-final2-20261203T145645Z/`（实镜像 73/0；73 = 72 分组断言 + 未归组 `AR2-SECRET-SCAN`；metadata 的 `HEAD=b67457b` 是运行期脚本/证据 HEAD，发行包产品仍为 `acee7b8`/dirty=0）、`ar2-final-20261203T131435Z/`（宿主同提交 68/0，对照）。
- AR-3：`evidence-candidate/capacity/ar3-cap-full2-20261203T135752Z/`（PASS）、`ar3-cap-full-20261203T132008Z/`（并行改动 BIND 失败，保留）、`evidence-ga-closeout/ar3-pkg-20261203T131300Z/ar3-image-check/`、`backend/internal/api/uploads_reclaim_test.go`、`p1-remediation/integration-runs/ar3-*`。
- AR-4：`evidence-candidate/ar4/20261203T225000Z-ar4-image5/`（实镜像 PASS=248/0；248 = 25 项 precheck + 223 项 matrix 断言）、`20261203T130500Z-ar4-fifth`（修复前 FAIL=13 + defects.md）、`README.md/FIXES.md`、`scripts/ar4-cache-matrix.sh`、`deploy/verify-cache/`。
- AR-5：`evidence-candidate/concurrency/ar5-pkg-final2-20261203T132213Z/`（实镜像 195/0）、`ar5-closeout-final-20261203T120747Z/`（源构建 193/0）、`ar5-isolated-regress-20261203T131741Z/`。
- AR-6：`evidence-candidate/upgrade-restore/ar6-b-20261203T145325Z/`（最终包 head19 + 审批已消费 25/25）、`ar6-b-20261203T131351Z/`（head19 主链路；其 result.txt 事后追加了“未构造 consumed”的边界说明并指向新 run，最终口径以 `145325Z` 为准）、`ar6-a-20261203T131812Z/`（head16）、`ar6-head19-schema-20261203T132342Z/`、`ar6-attempts/`（失败迭代，不写成 PASS）。
- 双客户端：`evidence-ga-closeout/final-pkg-20261203T124935Z/clients/{cc,codex}/`（result/oauth/transcript/sanitize/scan/edge-access）。
- 独立复评：`evidence-ga-closeout/review/20261203-independent-review.md`（两轮结论、P0/P1 整改）。
- 旧对照（不替代本轮）：`evidence-candidate/tls/final-f5fccd1/`、`clients-tls-final/`、`mirror-live-final/`、`upgrade-restore/final-same-package/`。
- 脚本/包哈希：`evidence-ga-closeout/gates/script-hashes.txt`（最终值以收口提交时重算为准）。

## 8. 独立复评与下一步

- 独立复评（未参与实施者，只读）已执行两轮，记录见 [`evidence-ga-closeout/review/20261203-independent-review.md`](evidence-ga-closeout/review/20261203-independent-review.md)：
  - 第一轮结论 **GA NO-GO（P0=1）**：AR-2 证据来自宿主工作树构建而非实际解包镜像；另有 AR-1 TLS 负例未实镜像复跑、AR-3 容量证据级别、AR-6 审批已消费未构造、文档口径过度的 P1。
  - 整改：AR-2 实镜像中断/续办 **73/0**（+8 并发容量 smoke）；AR-6 审批已消费 **25/25**；AR-1 实镜像 TLS 负控 **14/14**；AR-3 文档区分宿主/实镜像证据级别并在残余列出 PG 18>12；文档计数/索引修正。
  - 第二轮结论：**P0=0、P1=0**，仅 P2 文档/口径收尾（AR-1 计数已更正为 14/14；通知业务零写仍由集成/双客户端覆盖，属范围说明）；**内网 GA 可提请审批，公网 GA BLOCKED**。
- 限制：复评只读、未重新执行全部压测；其结论依赖证据与产物一致性抽查。若后续重建发行包（image ID/archive SHA 变化），须按同一脚本重跑并重新复评。
- 部署、合并、推送与切流均需另行审批；本报告与脚本不会自动切流。
