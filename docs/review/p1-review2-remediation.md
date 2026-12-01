# P1 二轮独立评审整改计划（6093923d REJECT）

**状态：** 2026-12-01 外审对本地 `main` 候选 `6093923d` 再次签署 **REJECT**。上一轮 [p1-remediation-review.md](p1-remediation-review.md) 的 P1 PASS 仅对 `8c55235` 前一轮整改有效，**不能覆盖 6093923d 的新发现**；`main` 已存在合并提交但**禁止据此推送、打标签、升级存量或开启公开分发**。本分支 `p1-review2` 从 `6093923d` 起，只做整改，不改写 main。
**证据口令：** 外审临时证据在本机 `/tmp/yaji-p1-independent-6093923.0jLz4W/`（未入库，不复用为 PASS）；下文编号与级别严格按外审报告。修复必须“失败复现（红）→修复→回归”，每个 P0/P1 都要有原始输出/命令与独立复测。

## 1. P0（阻断，未清零不得合并/发布/升级）

| ID | 外审问题 | 修复要求 | 复审证据 |
|---|---|---|---|
| **R-01** | 未确认协议的旧固定版：社区详情 404，但 Registry manifest/dist 仍 200 分发，法务约束未覆盖 Registry 固定版 | 统一“可公开暴露”判定（法务+扫描+版本状态）到 **works 详情/列表/固定版/预览/包 API/Registry manifest/dist/files/票据**；公开切换校验**所有将公开的已发布版本**；不合法版本所有入口一致隐藏（404/410）且不得出现在 tag/default 解析；作者修复后重新公开 | 合成“已发布未确认旧版 + 已确认新版”作品：公开后该旧版在 HTTP/MCP/Registry/包/字节全部不可取；确认/撤回/隔离/恢复各态；manual 审批；作者/匿名/管理员 |
| **R-02** | 作者专属响应（含 `legalDetection`、未发布版本、私有来源）标 `public, max-age=30` 且无 `Vary`，可被共享缓存 | 按身份/字段裁剪缓存：任何 owner/admin/凭证/含特权字段响应 `private, no-store`；匿名表示才可公共缓存；列表按 viewer 分流；`Vary: Cookie, Authorization` 或等效 | 真实缓存/代理两请求顺序：匿名→owner、owner→匿名、登录/未登录、拒绝响应；断言正文/字段/缓存头不互相污染；列表同样 |
| **R-03** | 回填与 `-cleanup-only` 可 exit 0 而旧对象仍在；提交后回读/删除失败被“dist/manifest 非空”误判完成；CLI 解析 `cleanupOnly` 未传入 Options | 持久化“待校验/待清理”状态与游标；完成条件必须“回读字节校验 + 旧 key 实际为 0”；`cleanup-only` 真正接线并支持重试；失败非零且不得收紧 schema；真实 CLI 注入提交后中断、GET/DELETE 失败 | 旧对象残留夹具跑 `-cleanup-only` 必须非零并指出剩余；修复后完成且重复幂等；0007 升级/回填/恢复链 |
| **R-04** | 在线 GC/对账与写入竞赛：Put 先写对象后登记引用，GC 可删掉即将被引用对象；对账先统计后加锁可覆盖新引用 | 引入按摘要/全局一致的锁或两阶段代次：对象写、引用登记/释放、GC/对账互斥；不能在无写者停服保证下删除仍可能被引用的摘要；对账在锁内重读 | 真 PG/RustFS 同步点交错：Put vs GC、reuse-expired vs GC、Release vs Put、Reconcile vs Put；断言最终对象存在/引用计数正确/无丢字节；失败保留行 |
| **R-05** | 严格门禁识别错误实例 ID 后仍登录/创建作品；docker-smoke 外层写前不校验项目/实例；集成测试可误指向共享库 | 所有门禁在**第一条带凭据/写请求前**校验：会话实例 ID、解析后目标 URL、实际库/桶归属、Docker 项目绑定；违规立即停止且零认证/零写；`make verify` 禁止集成；发布强制 Docker 完整 smoke | 错 ID/错正文/错 project/遗留 DSN/解析后错误目标哨兵负控：exit 非零且服务端审计无新增登录/写；正确目标仍通过 |

## 2. P1（必须修复或显式裁决）

### 权限/治理/幂等
- **A-01**：同值可见性请求在权限/状态守卫之前走幂等短路（非作者也能拿卡）。先鉴权/状态，再幂等；补 HTTP/MCP 同值、非作者/作者、归档/下架。
- **A-02**：治理摘要未限制从未公开私有目标；MCP `yaji:read` 可复用管理员分支。作者摘要与管理员治理分流；管理员需角色+`yaji:admin`+目标/范围；补三身份矩阵。
- **A-03**：私有 owner 撤回后仍可预览（`CanPreview` 在版本状态前放行；撤回不撤票）。预览要求允许的版本状态；撤回事务撤销两类票据；同授权旧 URL 先验字节，再验拒绝/新签失败。
- **A-04**：驳回申诉无审计（`auditId:""`、DB rejected、审计 0）。接受/驳回都在业务事务内写真实 `aud_`；MCP 不得在状态已改后报 `audit_missing`；审计失败回滚。
- **A-06**：manual 切 auto 后遗留 pending 仍可批准公开；auto 直达旧审批页；旧 quality 管理队列仍在。明确切换 pending 策略并在服务端/MCP/路由/导航同一开关；删除或书面裁决 quality 队列（旧 report 保留）。
- **A-07**：幂等重放被自身成功终态（归档/下架/撤回/隔离）拦截；测试甚至断言已处理申诉返回 `invalid_state`。区分“动作自身终态/之后独立越权变化/票据撤销”；同键重试应返回首次成功（受当前权限约束），不得回放敏感结果。

### 存储/迁移/运维
- **S-01**：multipart 12.5MiB 上传/complete 成功但建版 400（10MiB 上限），读取另有 32MiB 截断。统一会话/合并/消费/读取/Web 上限；超限在建会话即拒绝；实测 >10MiB、>32MiB、公布最大值。
- **S-02**：complete 在幂等外层事务提交前删分片，回滚后分片已丢；过期清理只扫最早 20 条且成功不推进。提交后清理；分页进度/失败重试；真桶造 >2 批。
- **S-03**：固定 dist/files `max-age=31536000, immutable`，下架/转私/关下载后缓存仍可分发（与契约短 TTL 不一致）。内容不可变与授权可撤销分离；服务端策略要求重验/短 TTL，或由 lead 显式接受治理短窗口并同步契约。
- **S-04**：`APPLY=0`/`EXECUTE=0` 仍写、`LIMIT` 未传、`OUT` 不生效；restore 只检查推导卷名，override 挂旧卷仍可能 `pg_restore --clean`。严格参数校验；恢复前核对渲染后实际卷/绑定，哨兵在首次破坏性操作前失败；runbook 停写只停应用不停 PG。
- **A-05**：墓碑不约束创建/改名/Fork；作者删除后可重建同 packageName/新 work。统一占名规则（查询+创建+改名+Fork 事务保护）；墓碑期拒绝且给建议；到期释放；旧固定包引用不得换包。

### MCP/API
- **A-08**：`get_work(packageRef)` 的 `@latest/@next` 走只接受固定版的详情且不走别名；空 default 被当未重算；MCP 缺删作品/首发前改 slug；nextSteps 仍引导去 Studio；RPC 裸错误未分层。统一 tag/alias 解析；区分已重算为空；补动作/工具与可执行 nextSteps；协议/业务错误分层；真实 `/mcp` 正负例。
- **Q-01**：集成产品回归可因 `kind_pending`/`invalid_artifact` 变 SKIP 而 runner 只看退出码。产品错误必须 FAIL；runner 核验必跑测试名与允许的环境型 SKIP；注入产品错误外层非零。
- **Q-02**：STRICT 最终清理判定在 EXIT 清理前，失败来不及计数；公开票据未先证明本票可兑就断言撤回拒绝。清理判定前移；票据同 URL/授权先验字节再验撤回拒绝；补始终拒绝票据的负控。

### Web
- **W-01**：390/320 无固定版整包下载入口（桌面二次确认不能替代）。移动端提供固定版整包按钮并复用确认；取消不请求、确认后 SHA 与 `dist_sha256` 一致。
- **W-02**：法务确认未绑定所选 versionId（只对首个 ready 取法务；临时上传可跨版本回填）。按明确 versionId 读写；发布 409 回到目标版；双 ready 回归。
- **W-03**：Web 固定 SemVer/预发布映射不一致（`v` 前缀、显式 false 被后缀覆盖）；关闭下载时文档集 403 无只读回退。统一前缀/build metadata；只在字段缺失时推断；只读文本与下载授权分离。
- **N-01（P2）**：320 英文收藏卡碰撞、预发页横溢；旧“推荐版本/撤回不回退”文案、未翻译法务提示；修文案并补窄屏矩阵。

### 其他 P2
- **N-02**：预览埋点未传角色/预取，独立预览过滤未验证；补 owner/admin/预取不入账。
- **N-03**：e2e 直接执行 126（执行位/入口）、test-integration 用 `docker rm -f` 而非 `-v`；证据卫生。

## 3. 工作流与写入边界

| 工作流 | owner | 主要文件 | 首轮重点 |
|---|---|---|---|
| 发布/治理 HTTP | backend-publish（agent-2） | `works_handlers.go`、`works_service.go`、`works_access.go`、`admin.go`、`approvals.go`、`workstate`（与 agent-3 协调） | R-01/R-02、A-01/A-02/A-03/A-04/A-06、S-01 works 侧、W 后端配合 |
| 集成/Registry/MCP | backend-integration（agent-7） | `registry/handlers.go`、`transfers.go`、`mcp_*.go`、`idempotency.go`、`server.go` | R-01 Registry、R-05 docker-smoke 侧、A-03 票据/预览、A-04 MCP、A-07、A-08、S-01/S-02/S-03 |
| 平台/迁移/GC/运维 | backend-platform（agent-4） | `migrate/`、`registry/blobs.go`、`cmd/yaji-backfill-p1`、`cmd/yaji-gc-blobs`、`Makefile`、`scripts/backup.sh`、`restore.sh`、runbook | R-03、R-04、S-04 |
| 内容/包 | backend-content（agent-3） | `internal/packages`、`versionpipe`、`legaldoc`、`semver`、A-05 | A-05、A-08 tag/alias 解析、R-01 纯策略 |
| QA/门禁 | qa（agent-6） | `scripts/p1-e2e.sh`、`docker-smoke.sh`、`test-integration.sh`、`p1-final-gates.sh`、负控 | R-05 e2e、Q-01、Q-02、N-03 |
| Web | frontend（agent-5） | `web/src`、`web/tests` | W-01/W-02/W-03、N-01 |
| 复评 | reviewer（agent-1） | `docs/review/` | 新 SHA 逐项红→绿、真实故障注入 |

**规则：** 先失败复现（红）再修；禁止复用 `45af72d`/`8c55235` 旧 PASS；P0 未清零不得跑“最终签收”；设计取舍（S-03 缓存窗口、A-06 pending 策略、A-07 幂等语义）由 lead 在任务中显式裁决并同步契约；不 commit（lead 统一提交）；隔离资源不碰开发栈。

## 4. Lead 裁决（二轮，整改前冻结；复审可挑战）

1. **S-01 上限**：单文件 PUT 仍 ≤10 MiB（设计 §3.7.1/契约 §10.7）；multipart 分片 5–10 MiB、**合并后版本包总大小 ≤100 MiB**（契约 §10.7 的合并内存上限），消费/读取/Web 同一 100 MiB；单文件超 10 MiB 在创建会话即拒绝，multipart 超 100 MiB 在创建/complete 即拒绝；不得出现“上传成功、建版 400”。>100 MiB 流式能力留后续。
2. **S-03 缓存**：Registry **manifest/dist/files 一律 `Cache-Control: public, max-age=30, must-revalidate`**（公开时），不使用 `immutable`/一年缓存；下架/转私/隔离/关下载后源站 410/404/403，且缓存最多 30s 内重验停止分发。精确版身份仍由 ETag/摘要保证；按凭证/owner/admin 响应 `private, no-store`。内容寻址不等于授权永久有效；契约 §10.5 同步修改。
3. **A-06 manual→auto**：`publishReview=auto` 时**遗留 pending 审批不可执行**（approve/deny 返回 `409 manual_mode_disabled`），管理审批列表在 auto 下不可用；服务端、MCP、Web 路由/导航统一。旧 **quality 管理队列删除**（路由/UI/契约计数移除），历史数据表保留只读，旧 `feedback.kind=report` 举报治理队列按 P1 兜底保留。
4. **A-07 幂等重放**：同 actor+同 key+同请求体：若首次操作已成功，重放返回**首次成功结果**（operationId/auditId 不新增），不因动作自身终态（已归档/已下架/已撤回/已处理）再次拒绝；若之后发生**独立越权变化**（actor 失权、目标删除/转移、scope 被撤销、票据撤销），按当前权限返回 403/404/410 且不回放敏感载荷；不同请求体 409；审计只记首次成功。
5. **R-02 缓存**：任何 owner/admin/凭证请求或包含 `legalDetection`/未发布版本/私有来源的响应一律 `private, no-store`（含列表、拒绝响应）；只有完全匿名、无特权字段的表示可用公共短缓存。契约 §10.5 同步。
6. **R-01 暴露资格**：一个纯函数作为唯一事实源（工作可见性/治理状态 + 版本发布状态 + 法务确认 + 扫描状态），works 详情/列表/固定版/预览/包 API/Registry manifest/dist/files/票据全部调用；公开切换校验所有将公开的已发布版本；任何入口不允许“另一个入口仍公开”。
