# 远程 MCP：根因与修复方案

- 基线：`main@d995a51`。真实客户端为 Claude Code 2.1.318（MCP `2025-11-25`）与 Codex CLI 0.173.0（MCP `2025-06-18`）。
- 状态（2026-12-03 更新）：**GA 收口最终候选 `acee7b8` / `0.2.0-rc2.20261203`（archive `f9f0d4f5…`，head=19）已完成本轮实施与实镜像验收；内网 GA 待独立复评签署，公网 GA BLOCKED（无授权非生产域名/受信证书）**。汇总见 [GA-CLOSEOUT-REPORT.md](GA-CLOSEOUT-REPORT.md)，逐项证据见[候选验证 §7](CANDIDATE-VERIFICATION.md#7-ga-收口2026-12-03最终候选)与[事前基线](GA-CLOSEOUT-BASELINE.md)。历史试点 `f5fccd1` / `24f74415…` 与 [REPORT.md](REPORT.md) 保留为对照。本文仍是实施决策和退出标准的依据。
- 目标：完成正常 OAuth 登录/同意后，两款 Agent 能自行上传、发布并下载可公开分发的固定版本；不需要第二套 OAuth 凭据、操作员字节适配器或 Web 业务补做。私有制品导出、预览协议改造和统计口径变更不在本期范围内。

## 0. 整体架构复评

**判定：保留单体架构；按下列约束实施，当前不具备上线条件。** 公开下载默认走固定版、上传控制权与字节写入权分开、领域授权留在服务端。各入口共享的是同一条领域规则，不是同一套凭据或响应投影。下列缺口已纳入设计；“代码确认”不表示候选版本已修复或通过验证。

| 上线阻断项 | 基线 `d995a51` 的代码缺口（历史） | 收敛位置 |
|---|---|---|
| AR-1 入口与身份 | [MCP 生产入口](../../../backend/cmd/yajid/main.go#L103)与[集成装配](../../../backend/internal/api/integration_test.go#L121)不同，后者把 Cookie 也交给通用认证；[MCP 内部调用](../../../backend/internal/api/mcp_backend.go#L993)绕过 HTTP 中间件。现有 OAuth 元数据有 `resource`，授权签名、签发和验票却没有成套的资源绑定机制。 | §0.1、§2.3、§2.8 |
| AR-2 上传与消费 | [上传分片](../../../backend/internal/api/transfers.go#L676)原地覆盖，[建版事务](../../../backend/internal/api/works_handlers.go#L1324)将对象写入和 `uploaded → used` 混在一起。[通用幂等](../../../backend/internal/api/idempotency.go#L76)还会持久化 4xx，不能直接用于“缺片 → 补齐 → 原键完成”。 | §2.2、§2.9 |
| AR-3 回收、运行预算 | 请求内回收、[运维回收](../../../backend/internal/stats/retention.go#L363)和[正式对象 GC](../../../backend/internal/registry/blobs.go#L925)边界不同，后者不扫描上传临时对象。[通用操作](../../../backend/internal/api/server.go#L441)和[幂等](../../../backend/internal/api/idempotency.go#L88)中间件分别能在业务授权前建记录、读请求体；[限流](../../../backend/internal/api/ratelimit.go#L75)只匹配上传创建，不限字节 PUT。 | §2.2、§2.10 |
| AR-4 撤销与缓存 | [源站 dist](../../../backend/internal/api/packages_handlers.go#L197)在对象校验前设置公共缓存头。[镜像](../../../backend/internal/mirror/origin.go#L112)会把 `403 download_disabled` 当回源失败，可能回退缓存；[sync](../../../backend/internal/mirror/sync.go#L293)还可能只复用已有制品，不重新确认下载已关闭。 | §2.1 |
| AR-5 领域副作用 | [Issue 关闭事务](../../../backend/internal/issues/close_fixed.go#L91)锁 Issue，但作品/修复版和通知有各自的边界。[操作查询](../../../backend/internal/api/admin.go#L1311)和重放使用不同的授权路径；只改重放仍可能从查询读到旧结果。 | §2.5、§2.6、§2.9 |
| AR-6 上线与恢复 | [迁移器](../../../backend/internal/db/migrate.go#L186)拒绝旧二进制连接更高迁移 head，[升级脚本当前仍尝试换旧镜像](../../../deploy/release/upgrade.sh#L404)。备份不仅会带回旧凭据，也会带回旧角色、审批和公开状态，不能只轮换应用密钥。 | §3.1 |

### 0.0 实施状态与已确认偏差（2026-12-03）

- **已落地：** 生产/集成共用 `internal/app` 公开装配；OAuth resource 绑定与兼容矩阵；工具描述符驱动的发现/调用/挑战/重放；固定版匿名 dist 描述；镜像拒绝持久化与逐版恢复；`transferMode="put_grant"` 上传完整生命周期（默认关闭）；Issue `action="resolve"` 原子命令与 HTTP 混合 PATCH 同事务；类型化 `outcome`；幂等冲突/历史结果披露；`0017` 只增迁移；nginx ingress 限额与脱敏；`yaji-admin cleanup-uploads`。
- **实现中确认的边界（与本文一致，未放宽）：**
  - 升级前无 `resource` 的授权码/凭据只按实例 API 资源解释；`/mcp` 挑战指向路径级元数据，缺省请求资源仍为实例 API。
  - `yaji_issue_upload_grant` 不属于通用幂等：每次签发新短时凭据，禁止幂等键与通用重放；上传会话绑定用户 + OAuth 客户端 + 授权族 + MCP 资源，PUT 授权额外绑定签发 access token、槽位、大小与 SHA。
  - 旧字节 PUT 仍要求实例 API Bearer，且现在每次尝试使用唯一暂存 key 并替换引用，不覆写可能正被读取的对象；旧单包 PUT 仍是“上传即完成”。
  - 通用幂等不再持久化 4xx：缺片/处理中/限流/暂时依赖故障可在前置条件恢复后同键续办；2xx 仍按原快照重放。
- **已知残余/未在本期扩展：** complete 仍将整包合并进内存；操作历史投影覆盖 work/version/issue/upload 引用，report/approval 等非内容对象只按操作所有权控制。已有双客户端与隔离 TLS 证据；剩余项见[GA 收口实施方案](GA-CLOSEOUT-PLAN.md)，不豁免写授权、回收或泄漏测试。

### 0.1 服务边界与唯一事实源

保留 **nginx/TLS 入口 → `yajid` 单进程 → PostgreSQL + 私有 RustFS**，预览仍是独立 origin，镜像仍是公开 Registry 的只读副本。不增加独立 transfer 服务、Redis、队列中间件、公网对象存储或 Agent OAuth 代理。

| 边界 | 唯一职责 | 不应承担的职责 |
|---|---|---|
| 入口与身份（nginx、组装入口、`auth/oauth`） | 可信 origin、协议、身份、实际授予和可补授权限；组装同一套 HTTP/MCP 中间件供生产与集成使用 | 不用客户端名或 `Host` 猜权限；不把 OAuth token 转交字节载体 |
| 领域接入（HTTP/MCP 适配与共享应用用例） | 解析和验证输入，然后调用同一包查询、上传和 Issue 命令；执行、重放、审计和持久化策略按命令声明 | 不为新能力经 `httptest.ResponseRecorder` 调自己的路由来推断业务；不一次重写所有存量工具 |
| 策略内核与数据（`policy`、PostgreSQL、RustFS） | 策略内核判资源与缓存；PG 拥有会话、授权、操作和对象引用的状态；RustFS 只存受控字节；回收同用一套生命周期 | 不从对象“存在”或客户端已看到工具推出权限，不从 HTTP 响应码推导数据库已提交 |
| 分发（包 API、Registry、镜像） | 源站统一执行当前分发策略；镜像只缓存已校验公开字节及最近一次权威授权结果 | 不让镜像知晓私有制品、上传凭据、账号或会话，不把公开 TTL 当成全网撤销 SLA |

架构改动只收敛本次涉及的用例。旧适配可逐项迁移，但新用例不得在 `tools/list`、`tools/call`、HTTP 或重放各写一份权限或默认值；用仓库的[横切策略内核与静态守卫](../../architecture/policy-kernel.md)约束实现。

## 1. 结论与优先级

| 编号 | 确认的根因 | 拟实施决定 |
|---|---|---|
| P1-1 公开下载安装 | MCP 默认引导 Agent 使用绑定签发凭据的下载票据；匿名公开包 dist 已可用，票据并非公开下载的必要前置 | 默认使用固定版公开 dist，不改变下载/预览票据绑定 |
| P1-2 字节上传 | OAuth token 留在客户端；整包与分片的 Agent PUT 都要求有效 Bearer，现场靠独立适配器完成整包 | 复用上传会话，拆分 OAuth 控制面和限用途 PUT 授权；整包与分片同一期交付 |
| P1-3 工具权限 | 服务端全量列工具；调用先查 scope 再查角色，普通成员收到永远无法满足的管理员授权挑战 | 发现与调用使用同一份授权定义；只有可补授的 scope 才触发 step-up |
| P2-0 统计 | dist 埋点已接通；默认 `curl/` 被排除，未产生 Web 详情浏览 | 验收下载与计数分别判断，不引导伪装 UA |
| P2-1 Issue | MCP 将关闭状态和 `fixedVersionId` 分开，底层其实支持原子动作 | `yaji_manage_issue(action="resolve")`，复用关闭并关联修复版的服务 |
| P2-2 写响应 | 已有审批状态，但成功包络靠通用状态和零散字段表达，各工具不一致 | 先为发布、可见性和修复 Issue 声明类型化领域结果 |
| P2-3 版本选择 | 历史字段 `latestVersion` 表示最高已发布 SemVer，可能是预发布；不是 `@latest` | 统一使用已有解析器与 dist tag，不增加同义字段 |
| P2-4 客户端接入 | 自动 OAuth 与显式登录被混在一个流程中；原报告对 Codex 参数的判断有误 | 分离配置与登录，按可执行文件版本核对帮助与接入样例 |
| P2-5 幂等冲突 | 同键异参没有结构化冲突细节 | 返回可执行的冲突信息，只披露调用者当前有权查看的操作引用 |

原报告的 P2-6（分片未经真实客户端验证）是 P1-2 的一个验收项，不再另立解决方案。

## 2. 设计决策

### 2.1 公开下载：固定版 dist 是默认路径（P1-1）

[`yaji_resolve_package`](../../../backend/internal/api/mcp_p1_tools.go#L262) 已能返回固定版、`tarballUrl` 和 `dist.sha256`；[双客户端均已实测匿名 dist 成功并校验 SHA](REPORT.md)。问题是 Agent 被引导到了要求签发凭据的票据，而不是缺少下载端点。现有解析响应中的 `tarballUrl` 只表示已生成 dist，下载开关等条件在[字节端点](../../../backend/internal/api/packages_handlers.go#L188)单独校验。

- 提取 HTTP/MCP 共用的公开包查询：先按公开视角校验作品可读及别名目标，再解析版本，不能通过 `no_stable_version` / 未发布版本 / 别名泄露私有或下架作品。HTTP 保持现有 308 契约；MCP 在服务端得到 canonical 目标，不跟随客户端提供的 URL。作品治理者的额外元数据可见性不能用于构建匿名下载描述。
- MCP 解析结果的 `object.download` 返回 `{status: "available", url, sha256, size}`；只有元数据可公开但按策略不可下载时返回 `{status: "unavailable", reason}`，不包含 `download.url`。旧 REST 字段不改义。描述按匿名公开策略和合法、完整的 dist 元数据生成，不探测全包，也不承诺字节在下一次请求仍可取。URL 只用 `PublicOrigin`、canonical 包名和经过编码的**精确 SemVer**；客户端无凭据下载并核对 SHA/size，`resource_link` 仅作展示增强。
- 公共缓存只用于通过当前策略、可验证的公开字节成功表示；S3 缺失、超时、摘要/大小不符、拒绝响应均不缓存。Registry 的条件请求也必须先过策略再返回 304；禁止用旧缓存或其他版本替代拒绝结果。私有、下架、隔离、撤回、关下载仍由原策略给出各自的状态码。
- 保留 `yaji_create_download_ticket` 和既有 Web/认证传输端的兑换规则。修正旧 `downloadId` 文案，明确用返回的 URL、原签发凭据与分发包摘要，不把票据作为 Agent 普通下载的默认步骤。**不引入 `capability` / `same_user` 下载模式，不改 `download_tickets` 或 `preview_tickets`。** [分发策略](../../../backend/internal/workstate/distribution.go#L38) 明确拒绝私有字节，包括所有者；需要私有导出时另行设计。
- **关下载不等于收回所有公开访问。** works 的[文件正文](../../../backend/internal/api/works_access.go#L172)与下载票据、包 dist、Registry 字节仍使用分发策略；文件清单是元数据。独立 origin 的[预览](../../../backend/internal/workstate/distribution.go#L104)不以 `AllowDownload` 为开关，Fork 仍按其独立授权。本期不改这两种能力，不承诺已公开的预览内容或已产生的副本不可读；转私、下架、隔离、撤回仍须阻止新预览和旧票据兑换。验收不以「扔掉 tarball」代替逐入口核对，禁止对象桶提供匿名直路径。
- 镜像把**内容摘要**和**最近一次权威分发判定**分别记录，proxy/sync 的 manifest、dist、files 共用后者。可信源站的 packument 明确 `404/410` 是作品级拒绝，精确版 manifest 的 `404/410` 是该版本拒绝；匿名字节请求的 `403 download_disabled` 停止该作品所有已缓存版本的字节，不删除仍可公开的 packument。单文件缺失、别名或标签未命中不等于整版撤销；歧义时不回退这次请求，复核 canonical 作品/版本。普通网关 403、协议错误或校验失败也不算可续供的离线故障。只有真正的源站不可用且没有已知拒绝或未确认状态时才能沿离线规则续供。
- 拒绝先于文件清理生效，复用镜像已有[失效代次](../../../backend/internal/mirror/server.go#L97)并持久化。能改变分发判定的回源检查先记录待确认代次；结果若无法落盘，重启后仍须重验方可服务，不能只靠进程内标记。清理失败不解除拒绝；较早的在途响应不能恢复缓存。作品重新公开/开启下载时，只有**拒绝之后的权威精确版允许结果**才能恢复该版本字节，不因 packument 200 或 SHA 相同批量恢复。sync 用已有条件 manifest 请求复核上轮仍可服务的版本；按版本记进度，部分成功不能刷新全量窗口，并用目标规模验证回源成本。
- 验收区分**源站下一次请求拒绝**、源站包 dist 的 **60 秒公共缓存**、Registry 自身短缓存和**独立镜像**窗口。proxy 回退仍受其 `STALE_MAX` 限制，按最后一次权威确认计时；下游 `max-age` 不得刷新剩余窗口。sync 断网只知道最近一次已确认结果，离线模式没有可承诺的撤销上限，不纳入有严格撤销 SLA 的分发链。缓存窗口内和已在途的响应不能即时撤回，已下载文件不能追回。候选发布须列出实际代理、镜像版本与配置，并清除受影响的旧缓存或摘除不满足门槛的镜像；不能单独升级源站就宣称分发修复完成。旧票据继续测试同凭据、过期及撤销契约。

### 2.2 上传：共享应用服务，收敛字节与会话生命周期（P1-2，含分片）

保留 `uploads` / `upload_parts` 为会话和已收分片的事实源，抽出同进程上传应用服务供 HTTP、MCP、版本消费及运维清理共用。**不再把新模式藏在通用授权函数里**：[当前授权](../../../backend/internal/api/transfers.go#L503)还保护查询和 complete；[当前 MCP 幂等](../../../backend/internal/api/mcp_backend.go#L187)保存完整结果，秘密不能从该路径透出。旧 Web Cookie+CSRF、旧 Agent OAuth 和新模式通过**互斥的模式**选择授权，已签发的旧会话不被迁移或自动升级。

| 调用 | 拟定契约 |
|---|---|
| `yaji_create_upload` | 新模式需显式 `transferMode="put_grant"`；`mode=single|multipart` 仍描述字节布局。返回 `uploadId`、布局、大小/摘要、过期时间等无秘密信息，原键可重放。未指定新模式时仍走已有 OAuth 路径。 |
| `yaji_get_upload_status(uploadId)` | `yaji:publish` + 会话归属，虽然需写权限但动作只读；返回未完成/完成中/已准备/已消费或已失效、收到/缺少的槽位及当前可见的完成/消费回执引用。无通用幂等快照、不写业务操作记录。超时先查状态。 |
| `yaji_issue_upload_grant(uploadId, partNo?, sha256?)` | OAuth 控制面动作；整包用预声明大小/摘要，分片必须传片号和 SHA，大小由布局导出。只返回一份敏感 JSON 文本（`url`、`method`、`headers`、`expiresAt`）；禁止传入普通或 `_meta` 幂等键，不参与通用结果重放。需要续传时重新鉴权签发，替换目标上旧的授权。 |
| 字节 PUT | 新模式使用独立的同源 `/api/transfers/ingress/{uploadId}` 和 `…/parts/{partNo}`，只在 PUT 接受 `X-Yaji-Transfer-Token`。两条路由与旧入口共享同一上传服务，不共享凭据选择；拒绝混用 OAuth/Cookie/旧查询票据，旧传输入口不处理新会话。校验实际大小与 SHA；分片还校验 `X-Part-Sha256`。不能用 PUT 授权查状态、补领、完成、建版或发布。 |
| `yaji_complete_upload` → `yaji_create_version` → `yaji_publish_version` | 新模式整包和分片均显式 complete，校验整包后才可一次性消费并创建 `ready` 版本；不改变法务、扫描、版本发布及作品公开各自的门槛。旧模式仍保留现行契约，包括 Web 分片可重新写入、旧单包 PUT 即完成；共用服务在某一完成代次内不允许任何模式改动其冻结清单。旧模式完成因错误整包失败时可解冻后按旧契约更正分片。 |

旧 `yaji_upload_part` 仍只给旧 OAuth 分片请求的描述，不接收字节，也不为新模式签发权限。试点指引在新模式不可用时明确报未启用，不静默换到需要外部适配器的旧模式。

**授权与撤销。** 新会话绑定用户 + OAuth 客户端 + 授权族 + 雅集资源，不绑单次 access token。PUT 授权绑定本实例、upload ID、方法、目标槽位、大小、SHA 和签发的 access token；有效期默认 5 分钟，且不超过会话及签发 token 有效期。已验收相同字节的重试不重复落库；同目标换发不影响其他分片。接收前及提交登记前均重验账号活跃、当前授权、会话状态和到期；最终登记、完成和消费在短事务内与换发、停用、撤销、关功能有确定先后，不能只在事务外再次 SELECT。已提交的版本不因后续撤销而回退；撤销先提交则迟到请求不得增加可消费引用。正常刷新可续同族，不延长已发凭据；撤销旧 access token 使其 PUT 授权失效，撤销整个族使控制面也失权。重新登录或 step-up 得到新族不能接管旧会话，须用本地包重建。

**持久状态和跨存储恢复。** 模式/归属和完成协调放到上传附表；`upload_grants` 对凭据哈希唯一，同一目标最多一个当前授权，索引覆盖换发、外键与到期批处理。不扩展旧 `uploads` 状态枚举。以无秘密的操作/幂等结果保留完成、消费事实（含 `operationId` 与已创建的 `versionId`），状态查询所需的终态索引按明确期限保留；现有长期操作/幂等语义不因此缩短。会话临时对象回收后仍能用原键查有权查看的已提交结果，但绝不能用回执复活上传。所有新建会话显式写入模式；仅升级前的已知旧行可按旧规则归类，没有新模式标记的异常行不得猜成 Web。新会话不继承旧上传绑定单次 access token 的级联删除关系；授权记录清退不能把尚有待清对象的引用级联丢掉。

| 边界 | 事务与失败语义 |
|---|---|
| 接收与登记 | 先在短事务预留有大小预算的暂存引用，使用不可复用对象 key 写 RustFS；再在同一会话协调点提交槽位摘要/对象引用。新模式每槽只接受同摘要重试；旧模式覆盖也通过替换引用，而非覆写正在被读的对象。拒绝、换发、超时或进程退出时，未选定对象仍可追踪回收。 |
| complete | 短事务冻结完整清单并分配有期限的完成代次；缺片不冻结。事务外校验/拼装，各代次使用独立对象。终态短事务核对代次、当前授权，提交最终引用、`uploaded`、操作、审计和无秘密幂等结果。失败不丢接收事实；暂时错误可以续办；已知总摘要不符在新模式重建会话。晚到旧代次不能覆盖、登记或删除赢家对象。 |
| `create_version` 消费 | 版本管线保持 `artifacts`/`versionpipe` 的结构、类型、法务、扫描与确定性 dist 校验。重 I/O 在上传/作品的短事务之外准备；正式对象先通过共享的摘要保护与暂存引用防止 GC，然后在短事务按当前作品状态、修订与消费代次复核，原子提交内容引用、`ready` 版本、`uploaded → used`、操作与成功审计/幂等结果。不能并发消费两次；失败保留可重试上传，不留半成品版本；不能用 `uploadId` 缺失让已提交版本的原键重放失败。保留既有内容寻址与发布语义，不另建 Agent 版本存储。 |
| 过期、已消费、孤立暂存 | 清理命令和服务端使用一个上传回收器（独立于统计 worker）；请求提交后可以提示回收而非依赖该次请求成功执行。先认领、在事务中确认无活跃读写/完成代次和现行引用，再于事务外删对象，成功后收行；失败保留可重试记录且可分页越过失败项。选择并清理的 key 永不复用；过期写入者晚到也不能登记，延迟复扫清除孤立对象。无活跃保护时才可回收，不能用 TTL 批删整个目录。 |

使用同一套幂等/命令协调小组件，不叠套现有 HTTP 与 MCP 幂等中间件形成两个事务或两份审计。短事务给出确定锁顺序和超时；跨存储 I/O 不持会话、作品或长事务锁。请求取消后未提交的代次可安全接管，已提交的返回原结果。记录在途/过期代次、无引用暂存与回收失败并设修复 runbook，不承诺 PostgreSQL 和 RustFS 有分布式事务。新上传对象也不能借用 `blobs` 正式分发前缀绕过这套生命周期。

发布门禁要把正式对象的 GC 与上传回收一起验证：复用 Registry 摘要锁协调“保护登记、引用提交、GC 最终复核”；对可复用的正式 key，最后一次复核与实际删除之间须保留互斥，不能只在删前查一次。允许持摘要级锁做有时限的单对象删除，不跨对象 I/O 持上传/作品行锁。上传暂存 key 每尝试唯一，保留可重试清理记录或有界复扫，删除结果不明不得丢失清理责任。清退、扫描和对账都不能靠加长宽限避免竞态。实现只改动受本链路影响的对象写入/引用路径，不重做所有制品存储。

签发响应不缓存，只在同一可信 HTTPS origin 发送字节，不跟随带凭据跳转；审计区分签发账号与匿名字节承载者。明文不得进入 `_meta`、普通结果、审计、日志、快照、共享转录或证据，也不得被当作身份写入。**纯 shell 直传仍会让模型/客户端转录接触短时 PUT 凭据**；不承诺本地不可见，产品要求隐藏该凭据时改用客户端原生传输或受控 helper。OAuth token 保留在 MCP 客户端与授权服务的正常连接中，不交给 shell。入口资源预算与日志门禁见 §2.10。

### 2.3 工具发现、授权与挑战使用同一判定（P1-3）

[`tools/list` 全量返回](../../../backend/internal/mcp/handler.go#L133)，[`tools/call` 先检查 scope、后检查 admin 角色](../../../backend/internal/mcp/handler.go#L195)。普通成员因此可能先收到永远无法满足的 `yaji:admin` 挑战。两款客户端展示或加载工具的方式不同，不能据此断言服务端已过滤。

1. **同一工具定义驱动发现、调用和重放。** 描述符显式包含可用条件（角色、scope、功能开关）、输入/输出、只读/写入、幂等与敏感结果策略。列表仅展示当前凭据满足入口条件的工具；当前对象能否操作由领域策略判定，不能由显示列表推断。所有管理员动作按权限定义过滤，包括不同名字前缀；缓存旧列表仍要重新授权。资源 gate 与重放也用该描述符，不在 `mcpReplayGuard` 维护第二份动作归类表。
2. **职责分层。** 无效/过期凭据 → HTTP 401 challenge；认证/授权数据源故障 → 暂时性服务错误，不伪装成 `invalid_token` 或 `not_found` 诱导反复授权。角色拒绝、注册客户端不可补授或实例功能关闭 → `isError:true` 业务拒绝，不发 OAuth challenge。当前角色与当前注册客户端确实能补授且只是缺 scope → 保留 403 `insufficient_scope`，建议保留继续操作所需的现有权限。对象拒绝由应用层返回领域 `forbidden`/`not_found` 等语义；不是 step-up 的理由，也不带私有对象细节。未知工具和 JSON-RPC 信封错误仍走协议错误，声明为通知的请求不能触发工具写入。
3. **实际权限与可申请权限共用来源。** `auth/oauth` 计算有效 scope（已授予与注册范围、角色上限交集）和 `requestableScopes`；发现、调用、OAuth 同意、refresh 及 `whoami` 使用同一事实。`whoami` 增补 `auth: {role, scopes, requestableScopes}`，仍需 `yaji:read`，不泄露其他账号权限。初始 challenge 提示最小 read；接入指南按工作流说明登录时如何申请业务 scope，不能指望一个隐藏工具被调用后才完成首次补授。管理员用独立接入配置，变更后重新发现（必要时重连）；不引入服务端 MCP 会话或列表推送。
4. **明确 OAuth resource 合同。** 保留内建授权服务器；`PublicOrigin + /mcp` 是 MCP 的 canonical resource，`PublicOrigin` 为既有实例 API 资源。`/mcp` challenge 指向 `/.well-known/oauth-protected-resource/mcp`，其中 `resource` 与请求、存储和验票的 canonical 值一致；根元数据保留实例用途。OAuth 签名状态、授权码与 access/refresh 都存储或绑定单一 canonical resource；多值、错实例或交换/刷新切换资源拒绝。资源由受信配置与明确请求确定，不从 `Host` 或转发头推导。HTTP/MCP 传已验证 actor 调用同进程应用服务，不把 Bearer 重发给内部 HTTP 或其他服务。

   现有未绑定的码与凭据只按实例 API 资源处理；无 `resource` 的授权请求保持实例 API 缺省。换码/刷新省略参数时只沿用原资源，不提供提权或跨资源选择。两款客户端须以正常同意获取 MCP 资源票据，并验证 refresh。若固定客户端不能取得明确绑定的授权，用实测支持的配置解决或阻止发布，不按客户端名猜测资源、不放开双向接受。

   授权族用 PostgreSQL 中稳定的状态作为并发协调点，首次签发、refresh rotation、revoke、refresh 重用处置及上传终态遵循同一锁顺序或等价原子更新。不可只批量撤销当时存在的 token 行，让并发刷新补出仍有效的子 token。停用或撤去的权限不能因重新启用/升回角色自动复活；通过持久撤销或缩窄原授权实现，重新获权需新同意。OAuth 依赖故障不得伪装成 `invalid_grant`，已知凭据的撤销未确认落库不得报告成功。

| 入口 | 提交的凭据与限制 |
|---|---|
| `/mcp` | 只接受 MCP resource Bearer，不接受实例 Bearer、Cookie、PUT 授权；两种上传模式的 MCP 控制动作均走共享上传服务，但分别校验归属。 |
| 一般 `/api`，含旧上传控制与建版 | 既有 Web Cookie/CSRF 和实例 API Bearer；旧 Web 传输票据仅按原端点契约使用。旧 REST 不得查询、完成或消费 `put_grant` 会话；新模式控制/消费在 MCP 入口经共享应用服务完成。 |
| 旧 Agent 字节 PUT | 只接旧上传模式；接收同账号、有效且有 `yaji:publish` 的**实例 API Bearer**，并查询签发令牌是否仍有效、当前可发布。签发令牌可以来自升级后 MCP，同进程查其授权事实，不把该令牌交给适配器。 |
| 既有下载票据 GET | 此路径显式属于同源服务的两个资源面，但只执行票据兑换。登录签发的票据必须与此次认证的**同一 Cookie 会话或同一签发 access token**匹配，并校验有效期、撤销及分发策略。只在该路由按票据绑定接受对应的 Bearer audience，通用 `/api` 不回退；保持匿名票据和预览的既有契约。 |
| 新字节 ingress PUT | 只接新会话和专用 PUT 授权；不接受 OAuth Bearer、Cookie 或查询票据，也不选择任何 OAuth audience。 |

验收覆盖以上全矩阵，特别是新 MCP 授权创建旧模式会话后，旧字节适配器能继续上传且 MCP 能完成、消费；旧实例 Bearer 不能通过 MCP。普通成员调用未列出的管理工具无 challenge 且会话继续可用；可补授才发 challenge，管理员角色不替代 admin scope。降级/缩权后旧 token 和旧列表不能越权，恢复原角色也不复活授权；refresh/revoke/停用竞态有确定结果。交互补授与无人值守的“需要人工授权”提示分别验收。

### 2.4 统计与验收口径（P2-0）

[`writePackageDist`](../../../backend/internal/api/packages_handlers.go#L229) 的完整 GET 成功路径已记录下载安装事件；[`analytics.Decide`](../../../backend/internal/analytics/visitor.go#L157) 排除默认 `curl/`、HEAD、预取、owner/admin 等请求。Web 浏览有独立入口和同源条件，MCP 读取元数据不是 Web 浏览。现场 installs/views 为 0 不能推出分发没接线。

不改数仓口径，也不在产品指南推荐替换 UA 来计数。验收明示这两项独立：默认 curl 成功并校验 SHA、按现行规则不计；仅在隔离测试用正常受众请求作正对照，核对 UTC 日桶、去重与聚合更新。若产品要度量 Agent 使用，另行定义可验证且去重的指标，不能信任自报 `X-Yaji-Surface`，也不把成功下载等同于真正安装。

### 2.5 将“标记已修复”建模为单一 Issue 命令（P2-1）

复用 [`CloseWithFixedVersion`](../../../backend/internal/issues/close_fixed.go#L76)。在 `yaji_manage_issue` 增加 `action="resolve"` 分支，输入 `workId`、`number`、非空 `fixedVersionId` 和可选幂等键，固定为 `closed/completed`，不接受同次锁定、指派、标签、可见性、删除等其他字段。未传 `action` 保持原管理语义；作者用 `yaji_update_issue` 的既有流程不变。

新命令明确执行 **作品 owner + `yaji:publish`** 的管理权限。不能只把 `state` 透传当前通用 PATCH：当 owner 也是 Issue 作者时，[既有分支](../../../backend/internal/api/issues_handlers.go#L485) 会走作者的 `yaji:feedback` 校验。HTTP 的关闭并关联路径与 MCP resolve 调同一个用例；既有 HTTP PATCH 若同时更新其他合法字段，保持各字段权限，并在同一事务内编排，不能先提交 resolve 再返回整次 PATCH 失败。应用用例在事务内按与版本治理一致的顺序锁定或等价串行化作品、修复版本与 Issue，重新读取归属、可写状态和修复版资格；不能凭事务外计算的 `IsOwner` 或快照放行。若随后修复版被撤回/隔离，保留“当时关联的版本”作为历史事实，不自动重开 Issue，也不向无权查看者暴露其字节或特权字段。

Issue 状态、修复版关联、事件、成功审计、操作与幂等终态一起提交。由同事务登记的待投递事件驱动现有站内通知，按事件 ID + 接收方去重；投递时复核可见性，失败可恢复，历史事件不批量重投。不要求新增通知系统。测试 publish-only 的 owner 关闭自己和他人的 Issue、非 owner 拒绝、HTTP 混合更新失败整体不落库、非法/跨作品/并发撤回候选版，以及提交后通知失败、重投、原键重放不重复产生副作用。

### 2.6 结果契约表达领域状态，不表达 HTTP 状态（P2-2）

基线已经区分 `pending_approval` 并返回 `approvalId`，也已有 `idempotentReplayed`，并非缺少对 200/202 的判断能力。问题是通用 `toolStatus` 与对象内字段并不构成稳定、按工具可校验的领域契约。[manual 基线测试](../../../backend/internal/api/remediation_p1_test.go#L1066) 可作回归对照。

先给发布、作品可见性和 Issue resolve 定义类型化结果：应用层一次产生 `outcome.kind`（`applied` 或 `pending_approval`）及适用的 `approvalId`、`visibility`、版本或 Issue 引用；HTTP 200/202、MCP `structuredContent` 和无秘密的操作回执都由它投影，不从内部 HTTP 状态或随意提取 JSON 字段反推领域结果。保留旧 `status`、`object`、`operationId`、`idempotentReplayed`；重放返回原操作结果，不冒充当前审批状态，查询现状用 `yaji_get_approval`。`outputSchema` 覆盖原管理分支、历史幂等结果和结构化业务错误；历史结果不能无歧义转换时按已声明的历史结果结构返回，不重做原动作。非敏感结果提供一致的 JSON text；HTTP 状态只作传输映射和诊断，不成为模型业务判断字段。

### 2.7 版本契约使用已有选择器（P2-3）

[`packages.SelectVersionForRef`](../../../backend/internal/packages/version.go#L47) 已定义：`latest` 按 `defaultVersionId` 只选正式版，`next` 选最高预发布，精确版不回退。`latestVersion` 是最高已发布 SemVer（可能预发布），不是发布时间或稳定分发标签。保留现有字段和语义，不增加 `newestVersion` / `latestStableVersion`。工具说明和接入示例统一“解析 `latest`/`next` → 固定版本 + 摘要”，覆盖只有预发布、正式版与更高 beta 并存、精确版本含 build metadata 等场景。

### 2.8 客户端接入：配置与登录分开（P2-4）

- Codex CLI 0.173.0 的本机 CLI 帮助和同版本源码均确认：`mcp add` 支持 `--oauth-client-registration`，**仅影响当次自动登录**；`mcp login` 也接受该参数。本轮过去确实中止了自动登录，但不得把 Ctrl-C 当成标准接入流程。
- 接入指南优先用现有 `codex.config.toml` 样例预置 `[mcp_servers.yaji]` 的 URL，然后显式运行 `codex mcp login yaji --oauth-client-registration dcr --scopes 'yaji:read,yaji:social,yaji:feedback,yaji:publish'`；示例按用例缩小 scope，管理员使用单独账号及配置。OAuth 仍需正常用户同意。
- Claude Code 2.1.318 本轮无 TTY 登录失败、按发现结果请求了 5 个 scope；不要写成所有版本不可改变的行为。`--no-browser` 仍有显式用户交互，不视为无人值守。验收记录两个实际二进制版本、参数帮助、初始请求 scope 与最终授予 scope。
- 服务端目前 [init 回显客户端提议](../../../backend/internal/mcp/handler.go#L253) 不等于已实现该版本。只协商实际支持的版本，未知提议返回支持集合中的版本；后续显式携带无效或不支持的 `MCP-Protocol-Version` 返回 400。无版本头的存量客户端使用单独测试过的共同子集兼容路径，不据此宣称支持另一日期版本。`GET /mcp` 无 SSE 时允许 405；Streamable HTTP 的 Origin、Accept、请求大小、通知与错误分层通过生产入口和代理复核，具体见 §2.10。不宣称因默认字符串而支持 `2026-07-28`。MCP 日期版本与雅集工具契约独立。

### 2.9 幂等冲突只返回可安全使用的信息（P2-5）

[`runIdempotent`](../../../backend/internal/api/idempotency.go#L52) 对同键异参只返回 `idempotency_conflict`。保留现有冲突码和重放语义；增加 `details.reason="payload_mismatch"`，`originalOperationId` 仅在当前调用者按现行规则确实有权查看原操作和目标时给出。通用层不直接回显幂等键、请求哈希或历史响应体。

`nextSteps` 先说明核对旧操作；重试原动作须用原参数和原键，确认是不同动作才改用新键。`outcome_unknown` 仍只建议查询和核对，不推断旧动作未执行。明确提交前后的处理：缺片、处理中、限流、暂时依赖故障不是完成的终态，同键可在前置条件恢复后续办；丢响应且已提交则返回原回执。不能让[通用幂等记录](../../../backend/internal/api/idempotency.go#L76)的 4xx 快照把可恢复状态永久卡住。

新用例按认证主体（含上传归属）、动作和语义请求校验键；先按各入口鉴权，再检查主体和请求指纹，HTTP/MCP 共用动作记录，但不静默重解释旧键命名空间。**重放、冲突提示和 `GET /api/operations/{id}` / `yaji_get_operation` 共用历史结果披露规则**：按当前授权和目标事实投影；只有操作所有权不代表仍有权看原对象。当前不能披露时不得返回旧正文或目标引用；保留 `operationId` 给仍有权查看者查询。已消费上传能凭可见回执判断原操作已提交，不因临时行回收而重做；授权族失效或功能关闭不能借回执恢复写权限。

旧下载票据签发的 HTTP/MCP 重放也须重验绑定、有效期、撤销和分发资格，不返回错凭据、过期或已撤销的原 URL。含秘密的旧通用快照先检查现行绑定才可使用，不把明文复制到新回执或日志；新 PUT 签发不在通用幂等表保存秘密。测试同参/异参、跨主体、失权后按 ID 查不到旧目标结果、旧记录兼容和冲突无新副作用。

### 2.10 代理、资源预算与可观测性（P1 上线条件）

- **生产入口一致。** 提取 `yajid` 的真实公开路由装配；集成夹具也使用同一 `MCPAuthenticator`、路由、代理语义和限流配置，不用 `Auth.Resolve` 代替。配置 canonical HTTPS origin；校验存在的 MCP `Origin`，错误值 403（不带 OAuth challenge），无 Origin 的 CLI 仍逐请求验票。明确外层 TLS 终止代理重写转发头、内层 nginx 仅信任受控上一跳、应用只信配置的实际代理网段；不以客户端声明的 `X-Forwarded-Proto` 决定是否安全。公网及正式内网只经受信 HTTPS 签发和接收新 PUT，仅隔离 loopback 可明文测试；直连调试口、预览及镜像不得代理此入口。
- **先准入，后占资源。** 外层 TLS 代理和内层 nginx 均约束体积、速率、连接和请求体超时，验票前不把完整请求体缓冲到临时盘。应用按实际路由把字节入口放在通用写操作及幂等中间件之前；新入口只执行专用准入，不因附带 `Idempotency-Key` 而读取请求体或回放。应用先做来源粗限流/实例预算，再验凭据和声明大小，尚未授权不读完整 body、不碰 RustFS、不写业务记录；通过后按账号、会话与实例原子预留在途字节、操作次数和临时存储，计入待清理对象。限制不可信 key 数；固定声明与实际流量均有上限，不用 `Content-Length` 替代计数。明确代理、应用与对象存储时限及 413/429/过期重试语义，不全局调大 JSON/MCP body 上限。
- **全过程容量。** 保留整包 10 MiB、单片 5–10 MiB（尾片可小于下限）、分片合计 100 MiB 现有上限。分片不意味着 complete、解包、dist 构建或下载内存恒定。流式校验/拼装优先；仍用缓冲的步骤需按峰值内存、并发、对象 I/O 计预算，并用慢链路与临界包实测。长处理用有期限的代次恢复，不靠更大的全局代理超时。客户端遇到截止或超时先查状态再续办。
- **秘密与运行信号。** nginx 增补 ingress 脱敏及专用限额；边缘/TLS、应用、审计、APM、错误日志、转录导出均检查请求/响应不捕获秘密。出具授权拒绝、换发/过期、限流、完成耗时、回收债务及依赖故障的聚合信号；标签只用有限枚举，凭据、原始 IP/UA、上传 ID 不进指标标签。`requestId`/`operationId` 追到业务操作，错误探针不得执行写入；readiness 如实区分核心存储故障和可选上传能力关闭/降级。新入口准入、上限与故障通过真实 nginx → `yajid` 验证，而非仅 `httptest`。

## 3. 实施与发布顺序

| 阶段 | 交付与依赖 |
|---|---|
| A：入口、OAuth 与公开分发 | §0.1、§2.1、§2.3、§2.7、§2.8 及 §2.10 的入口部分：共享生产装配、资源绑定、工具权限和固定版查询；同步修正镜像和接入说明。先用两款固定客户端验资源迁移、旧适配器与公开下载，未通过不进入上传试点。 |
| B：上传生命周期 | §2.2、§2.10、§2.9 的上传部分：旧模式回归、专用字节入口、控制面、版本消费与统一回收整套交付。先默认关闭新模式并演练故障、容量与恢复，再为试点开启。 |
| C：领域契约与总验收 | §2.4–§2.6、§2.9 的剩余部分：Issue 原子命令、类型化结果、历史重放复核，完成 §4 全链路门禁。 |

阶段是实施顺序，不是三个独立 GA 承诺。按 [GA 兼容策略](../../compatibility-policy.md#3-变更规则ga-后)发布雅集 MCP **工具契约 schema 2**：工具发现、授权资源和错误形状变化不能当作只加字段。独立评审、契约/golden、接入迁移及 §4 齐备后，在原 `/mcp` 一次切换，初始化 `_meta` 报告雅集 schema 版本；不长期维护两套 MCP 授权路径。MCP 日期版本和 Registry 的 `X-Yaji-Protocol: 1` 不因工具升级改变；兼容矩阵只保留当前 GA 中仍在使用的 Web、实例 API 与旧传输，不恢复已经删除的路由。候选包同步 [`api-contract`](../../api-contract.md)、[`agent-connect`](../../agent-connect.md)、`/connect`、两份 `llms.txt` 及 Agent Kit README/ZIP；源站、前端 nginx、镜像及脚本均绑定可识别构建，线上指引只推荐已启用能力。

### 3.1 迁移、停用、回滚与恢复

- **只前滚迁移。** 基线 head `0016`；已应用文件原样保留，OAuth 资源与上传状态分开只增。准备 schema 与启用功能分离，空库和真实存量验证 plan、逐文件失败、重跑、约束/索引与版本混用拒绝；不在启动迁移里批量清理临时对象或凭据。迁移、readiness、发版脚本共用实际 head 和校验和门禁。
- **维护窗口与功能开关是两道门。** 升级备份冻结 Web/MCP/API 写入、后台完成者及运维回收，PG/RustFS 取同一停写点；即使 `backup.sh` 自动重启旧栈，也不能在快照后到候选检查结束前恢复公开写入。新上传功能默认关闭；启用前验证端到端可用，关闭只停新模式的创建、签发、字节、完成和消费，不发挑战，仍允许按当前权限读状态/回执及运维清退。排空或作废在途代次；开关不回退已创建版本，也不改变 head。
- **看实际 head 决策。** 只有实际 head、迁移历史和已写数据都兼容才换回旧镜像。迁移按文件提交，后续文件失败也可能留下旧包不认识的 head；无法确认兼容一律不自动换回。优先在同 head 关闭功能并前滚修复；必须退回时才用升级前一致的 PG/RustFS 备份和匹配旧包恢复到**新隔离实例**。不手改 `schema_migrations`，不把清退会话、`compose up` 或失败的 verifier 当回滚成功。
- **切流前分两阶段校验。** 先在隔离中核对只读快照（head、表计数、版本对象、引用），再执行安全恢复和授权烟测。撤销备份中的 OAuth access/refresh、未消费授权码、Web 会话、下载/预览票据、未完成上传和 PUT 授权；保留历史记录，待核对完再回收。存库哈希不靠更换 `YAJI_SESSION_SECRET` 失效；私有路径用恢复实例上新签发的核验身份，不能依赖生产 Cookie，不能让新登录留下的审计误报为快照不一致。此流程须能在匹配旧 head 的恢复栈执行，不依赖该旧程序不认识的新迁移。
- **数据可以回到备份点，撤销不得倒退。** 从独立保留的变更/审计记录核对备份后发生的停用、角色和注册权限收窄、下架/转私/关下载/隔离/撤回以及审批撤销或消费；重放仍应生效的限制，无法核实的对象、账号或范围保持关闭，不开放匿名分发、镜像同步或相关写入。最后用目标 HTTPS origin 和新凭据做正、负控，证明旧凭据及迟到代次不能写入，已撤销内容未复活，缓存切换遵循 §2.1。备份后写入单独记 RPO 并对账；丢失的原键从快照本身无法判定是否执行过，恢复时不自动重试不明操作，也不改键掩盖不确定性。旧实例保留停写现场。
- **运维交付同发布。** 清理器、恢复与对账、发版/回滚脚本、配置样例、nginx、健康与告警都纳入候选。随实现同步 [`upgrade-deploy`](../../upgrade-deploy.md)、[`upgrade-rollback`](../../upgrade-rollback.md)、[`backup-restore`](../../backup-restore.md)、[`data-lifecycle`](../../data-lifecycle.md)、[`capacity`](../../capacity.md)、[`threat-model`](../../threat-model.md) 和[镜像部署](../../../deploy/mirror/README.md)，不把本设计当成运行中已生效行为。

## 4. 验证与退出标准

以下均为**同一候选 SHA 对应的发行镜像和脚本**的阻断门槛；既有测试结果只能当对照。跨入口矩阵按资源类别与权限设计预期，不要求公开与治理投影字段相同。

| 门槛 | 必须通过的正例、负例与故障注入 |
|---|---|
| AR-1 真实入口与身份 | TLS → nginx → 生产 `yajid`；无 Origin 的 CLI 正例、错误 Origin 403，显式无效版本头、通知无写入、Cookie/错资源或跨实例凭据拒绝；验证 §2.3 的新旧兼容矩阵。refresh 与 revoke/停用交错，降级后恢复角色也不复活旧权限；依赖故障无重授权，可补授仍有 403 challenge。 |
| AR-2 跨存储与业务可重试 | 整包和大于 10 MiB 的有效多片制品；缺片后**原键**成功；同片重试与错误内容拒绝；并发 PUT/complete、complete/消费、重放/消费、换发/停用/撤销对在途操作、DB 提交结果未知、RustFS 写入后进程退出、迟到代次。断言没有重复完成、版本、审计或错误地消费上传。 |
| AR-3 运维回收与容量 | 无效凭据即使附带幂等键也不能读满请求、写业务记录或访问 RustFS；测伪造转发头、明文直连、错方法、真实代理 413/429 与慢客户端。回收与在途写、续办、消费、GC 并发；S3 删除失败/结果不明后可重试且队列持续推进；dry-run 零写。目标负载下按事前约定的 P95、内存、临时盘、连接池、对象 I/O、配额和清理时限验收；应用/边缘/APM/快照/共享转录用合成标记验证无凭据残留。 |
| AR-4 公开分发与镜像 | MCP → canonical 固定版 → 匿名校验 SHA/大小；关下载（多版本）、转私、下架、隔离、撤回、别名/标签、单文件缺失、对象缺/损坏，按契约测试包 API、Registry、works 文件、下载/预览票据、匿名对象访问与真实缓存。proxy/sync 均验证拒绝落盘失败/重启、删除失败及迟到回源不复活旧字节；仍可读的 packument 不受影响，恢复逐版确认，部分同步不延长窗口；无凭据转发。 |
| AR-5 领域与审计 | 原子关闭 + 修复版，HTTP/MCP 同权限，同时覆盖 HTTP 混合 PATCH、并发撤回/归档、通知失败与重投；auto/manual 审批和历史结果 schema。按操作 ID 查询、同键重放与冲突提示均无越权披露；统计仍按 §2.4，审计/操作与数据库终态一致。 |
| AR-6 发布和恢复 | 空库/存量迁移、部分提交后失败、开关关闭阻止新模式写入；已迁移库不会误跑旧镜像。新栈分别验证快照和恢复后授权；模拟备份后的下架/转私、停用/降级及审批撤销，切流前不复活；新凭据可正常操作。记录真实 head、健康、对象核对、RPO/RTO 与待对账事项；同版文档和脚本可执行，证据不足不切流。 |
| 双客户端 | Claude Code 2.1.318、Codex CLI 0.173.0 均用明确资源和正常 OAuth 同意，各在独立工作目录/隔离环境跑完整包 + 分片上传、建版/发布/公开、固定版下载校验、修复并关闭 Issue；拒绝的管理员调用不影响普通工具。禁止操作员字节适配器、复制 OAuth 凭据和 Web 业务补做。 |

架构守卫、契约 golden、隔离 PG/RustFS、真实反代、两款真实客户端和独立评审缺任一项都不能关闭相应门槛；`SKIP`、旧证据、只验证成功路径均不算通过。已识别且拟接受的残余风险包括短时 PUT 的宿主本地可见性、缓存/离线镜像不能即时撤销、单实例容量与经备份回退的 RPO；它们需要发布时明确接受；新发现的缺口单独登记并评审，不能以残余风险为由豁免写授权、回收或泄漏测试。无需为本计划扩展到多实例 HA、外部 IdP 或私有分发；这些变化需新评审。

**已跑的基线（不是候选代码验收）：** 2026-12-03 在 `d995a51` 的前次复核通过定向 Go 单测及 11 条隔离集成。本次架构复评再跑严格路由下的 `architecture/contracttest/mcp/oauth/mirror` 五个包和 12 条 PostgreSQL/RustFS 定向用例（大包分片、回收、重放、Issue 原子关闭等），均通过，隔离资源已清理。

**候选代码验收（2026-12-03，冻结树 = `d995a51` + 未提交改动，未部署）：**
- 单元/契约/架构守卫全量通过；隔离 PostgreSQL + RustFS 全量集成 `candidate-pass2-20261203051052` exit 0（PASS=693，SKIP=3 仅 LDAP 未配置，FAIL=0）。
- 新增候选门禁：入口/resource 矩阵、OAuth 资源交换与刷新、MCP 固定版下载描述、Issue 原子 resolve/混合 PATCH、幂等冲突与历史脱敏、put_grant 单包/分片/并发/撤销/故障恢复、功能开关、通知 outbox 重试、角色撤去不复活。
- 角色撤销在权限变更事务内由 0017 触发器持久撤销全部会话/OAuth token/未消费授权码；验票侧仅防御性兜底。测试覆盖“降级期间零请求→重新升权”（access/refresh/code 均不复活）。
- 发布门禁：`upgrade.sh` 与 `rollback.sh` 在启动旧镜像前用旧镜像只读探测实际 DB head，高于旧包或无法探测即 fail-closed；新增同版 `restore-cutover.sh`（dry-run 默认）强制撤销旧凭据并按备份后变更单重放治理状态，缺证据/目标不命中即拒绝切流。
- 真实 TLS 反代：`evidence-candidate/tls/20261203T0520Z-final/` PASS（20 PASS/2 SKIP/1 范围外 BLOCKED/0 FAIL）。
- 升级/恢复：`evidence-candidate/upgrade-restore/result.txt` 必需项 PASS（head=0017；迁移 50/50、备份恢复 28+15、撤销负控 9/正控 8、治理重放 9+12），受限项见该文件。
- 双客户端：Claude Code 2.1.318、Codex CLI 0.173.0 各 13/13 PASS（详见 `evidence-candidate/clients/`）。
- 逐项 AR 状态、PARTIAL/BLOCKED 项和发布结论以 `CANDIDATE-VERIFICATION.md` 为准；未完成项不得用本条替代。
