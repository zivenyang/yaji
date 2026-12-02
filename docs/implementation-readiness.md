# 雅集 · 全面评审与落地检查表

> **P1 实施进度（2026-12-01）：** P1「发布与治理模型」已按 `publish-model-redesign.md` v1.5 落地并通过验收：首次公开默认放行（manual 保留）、默认/最新/预发布、归档只读、作品级下架/恢复/申诉、作品级收藏、`@owner/slug` 拼音包标识、类型自动识别、版权协议快照与自动发现、内容寻址 blobs + 确定性 tarball + 只读 Registry、单文件/分片/MCP 上传、原始事件采集、MCP 55 工具、Web 人类入口与迁移 0008/0009。证据：`docs/verification/p1-acceptance.md`（11 节点/质量门禁）、`docs/contract-audit-p1.md`、`docs/review/p1-api-review.md`、`docs/review/p1-registry-review.md`、`docs/verification/p1-migration-drill/`、`docs/verification/p1-docker-bringup.md`、`docs/verification/p1-web-real/`。**仍是原型**：日聚合看板、SPA 专用预览、OIDC 与组织 LDAP/AD 现场、生产 TLS/容量/多架构未完成，不能据此称 GA 完成；Issues/举报/通知与只读镜像见下方 P2 进度。

> **P2 实施进度（2026-12-01）：** Issues / 独立举报 / 站内通知 + 只读镜像 `yaji-mirror` 已按 v1.5 落地：迁移 `0013`（旧 report 迁移后删除 feedback 表）、policy 扩展与静态守卫、HTTP/MCP/Web 同批、旧 feedback 路由/工具/UI 删除。证据见 [publish-model-p2-plan.md](publish-model-p2-plan.md) §11、`docs/verification/p2/20261201T1535-final/`（e2e 101/0/0、镜像 40/0/0、迁移 57/0/0、负控 13/13；runtime 冻结 `834ef75`）、`docs/verification/p2-web/`（1440/390/320、明暗、中英浏览器走查）与 `docs/review/p2-final-review*.md`（独立评审签署）。**仍未完成、不能据此称 GA：** P3 日聚合/看板、P4 GA 收口、完整 Web 镜像、break-glass 私有调查、邮件/Webhook 通知、SPA 专用预览、异步恶意扫描。

> **P3 实施进度（2026-12-02）：** P3「运营统计」已按 2026-12-02 独立评审整改（迁移 `0014` + `0015`）（`analytics_events.recorded_at`、作品/版本/来源日聚合、计数基线、作业状态）、`backend/internal/stats` 聚合/清理 worker 与 `backend/cmd/yaji-analytics`、policy `read_analytics`、账户/作品 HTTP + CSV、MCP 两个读工具、Studio 两个看板与公开安装量门控。**整改后自测门禁（候选 `5c1884a`）：** `make verify` exit 0；architecture strict exit 0；`YAJI_TEST_ISOLATION=1 bash scripts/test-integration.sh` exit 0；`make smoke` PASS 53/0（含 P3 端点）；`bash scripts/docker-smoke.sh` PASS 40/0（含 P3 端点/CSV/healthz）+ 完整 smoke 53/0；`scripts/p3-e2e.sh` PASS 179/0/0；真实 Chrome V1/V2 抽查见 `docs/verification/p3-remediation/`。独立评审 REJECT 的 A1–A7/S1–S4/V1–V4/T1/C1/O1 阻塞项已整改；新的独立复评尚未进行（见 `docs/verification/p3/README.md` §4）。**仍未做：** P4 GA 收口、公开浏览量、实时大屏、第三方 SDK、跨实例遥测。

> **实施进度（2026-11-30）：** 第一批真实链路已在本地实现并复跑：Go + PostgreSQL + RustFS、不可变版本/摘要、反馈修复闭环、OAuth/MCP、Fork、独立预览与撤回、Web 接通。Claude Code 2.1.318 与 Codex CLI 0.171.0-alpha.13.2 **已使用本机自定义模型参数**完成两条独立跨客户端链路（Claude 使用者→Codex 维护者→Claude 复核；Codex 使用者→Claude 维护者→Codex 复核），未使用 Claude/OpenAI 官方账号登录；证据见[双 Agent 端到端验收](agent-e2e-acceptance.md)。仍**未**做私有传输/断线/首次公开审批的模型实测；OIDC、组织 LDAP/AD 现场、可信外部审批、`linux/amd64`、生产 TLS/容量仍未验收。本批已完成 Mock LDAP（真实 LDAPS、45/45）、HTTPS Gitea + 内网 CA（含证书不受信失败）、离线发行包断网冷启动、官方 MCP 边界（确定性客户端）与 PostgreSQL+RustFS 备份恢复；证据见[内网首版验收记录](intranet-release-acceptance.md)。前后端 Docker、Web 中英/黑白主题与复审 P1/P2 修复证据见[Docker 与主题验收记录](docker-i18n-verification.md)和[复审修复验收记录](review-fix-verification.md)。本文第 3 节两条切片的全部现场门槛仍未满足，不能据此称首版完成。

> **P4 GA 收口进度（2026-12-02）：** P4 本地门禁与阶段评审曾通过，但 **2026-12-02 独立复评 REJECT**，当前处于整改中，不得称 GA 完成：兼容性基线冻结（`docs/compatibility-policy.md`、`docs/ga-checklist.md`、contract golden）、迁移 head 0016（0016 只增/幂等，0001–0015 未改写）、迁移 dry-run/失败回滚/空库+存量升级、数据保留清理与孤儿扫描、安全基线（弱默认校验/安全头/CSRF/scope/限流/日志脱敏/依赖扫描）、`/healthz` 依赖摘要、备份→全新实例恢复（P2/P3 表/对象 SHA/私有权限/smoke）、单实例容量压测、发布硬化（compose/离线包/升级/回滚/全新部署）与浏览器 1440/390/320 明暗中英。证据索引：`docs/ga-evidence.md`、`docs/verification/p4/`（fresh/round2/final/lead-integration/data-ops）、`docs/verification/p1-remediation/integration-runs/final-da865c6/`。**复评阻断**：恢复目标隔离、public 安全配置、正式旧包升级/回滚、readiness、门禁假 PASS、恢复验证范围、dry-run 写、镜像绑定、发行 env、OAuth/MCP、日志脱敏、契约/Agent/证据等，见 `docs/review/p4-independent-review-2026-12-02.md` 与 GA checklist；整改后必须在新 SHA 重新独立复评。


**评审日期：** 2026 年 11 月 29 日。**范围：** 产品方案、Agent 产品契约、制品规范、Web 骨架与后台。现有项目只有 React 演示与方案文档；本轮没有接入真实身份服务、Git、对象存储、官方 MCP 或生产预览服务。

## 1. 评审结论：骨架够用，先打通两条真实切片

不需要再加一轮视觉设计。P0 的交付标准是：**用户用 Claude Code（先验收）和 Codex CLI（同属首版）能按委托做完一次固定版本的发现、使用、反馈、修复和发布；管理员也能按授权完成处置。Web 提供可看、可试、可交接和可追溯的入口，不是业务必经步骤。** 同一套系统在内网离线与公网分别验收；「离线」不等于承诺云模型不联网。

| 优先级 | 目前最容易遗漏的缺口 | 必须拿到的证据 |
|---|---|---|
| **P0：客户端与授权** | 「支持远程 MCP」不等于能在目标环境完成 OAuth 建联、续期、撤销、从本地传文件或经可信审批继续。两代 MCP 生命周期并存，文档有能力不代表试点安装的版本已实现。 | 固定实际客户端版本与协议组合，先跑通 Claude Code，再用 Codex CLI 同场景验证。留存不包含凭据的建联及续期结果、实传文件及摘要、撤销后拒绝、审批后只执行一次记录。 |
| **P0：自动执行预览** | `srcDoc` 只验证自带样例。原型独立窗口不继承当前后台状态，不能验证撤回、私有隔离、缓存或真实静态产物加载。 | 独立预览站点以固定版授权交付，验收 HTML 和已打包 SPA；撤回/转私后新窗口、直接资源地址及后续读取均被拒绝。上线前完成浏览器隔离检查与全实例应急停止预览演练。 |
| **P0：不可变制品** | 现在的发布只写字段；没有真实制品、摘要、原生规范校验、增量发布或依赖读取。原型 Fork 只复制示例数据。 | 从本地和 Gitea 得到可单独获取的快照；同版本不同内容拒绝；推荐回退不改历史；独立 Fork 经上游改变后仍可核验，权限与来源声明正确。 |
| **P0：最小治理闭环** | 回报、处置、撤回、停用和重试必须遵循同一业务规则，不能把「后台点成功」当成状态真的改变，也不能因管理权限默认看私有内容。 | 关联具体版次和理由；提交者可查结果；无权限、重复或状态过期的提交不会再次变更，失败状态与成功审计分清。应急管理员不会被常规操作锁死。 |
| **P0：交付与恢复** | 内网能启动不等于系统全链路不访问公网；出问题不能把修复寄托在源仓库还存在。 | 用同一发行包按两套配置安装，隔断公网验证内网场景；从备份启动独立恢复实例，旧版对象与数据库引用一致、摘要可核对、可预览。 |

## 2. 需要先冻结的产品规则

| 对象 | 首版建议 / 约束 |
|---|---|
| **身份与管理边界** | 访客仅访问公开的可用版本；用户看自己的私有作品、草稿、收藏和提交记录；维护者处理自己作品的质量问题。日常后台处理公开作品和收到的举报，不能借「管理员」身份浏览私有作品全文、来源地址或附件。若试点确需私有内容调查，另设最小披露/独立审批机制；不把紧急调阅默认为管理员权限。可见性是作品维度；下架是平台停止提供该作品，不代替作者的可见性选择；撤回只影响指定版。 |
| **账号与委托** | 首版开放注册并支持 LDAP；OAuth2/OIDC 绑定到雅集自己的稳定账号 ID，不按同邮箱合并。身份绑定、关键角色变更需本人验证或受信审批。账号禁用时同时拒绝所有绑定方式新登录，撤销已有会话与 Agent 委托。Git 克隆凭据、第三方 MCP 凭据、雅集登录状态和 Agent 委托不共用。 |
| **发布与审批** | 有效预授权内可由 Agent 直接完成，如限定实例、作品和受众的私有增量发布。首次公开、扩大可见范围、允许 Fork、封禁和关键实例策略变化必须有明确授权；哪些动作强制独立审批由试点方确认。审批绑定对象、版本/修订、操作者、动作和有效期，提交时重新检查；无可靠通道就返回待授权，不假装完成，不能让 Agent 用聊天中的「已批准」作凭证。 |
| **制品与版本** | 用实例、命名空间、包名与固定版本识别发布物；作品展示名和推荐指针不参与身份解析。**原生包 + 不可变雅集版本声明 + 可变作品/治理状态**三者分开。公开来源信息不含私有仓库地址或凭据。标签在作品层，最多 5 个、可不填、多选命中任一；修改标签不发新版本。撤回版保留内部记录，显式旧链接不得默默回退。 |
| **依赖、许可与 Fork** | P0 只核对直接固定依赖；必要依赖不可取便说明缺项，不跨实例回落或擅自联网。公开制品不能暴露私有依赖。开放下载不等于允许 Fork 或再发布；许可、署名按版本快照保留。副本复制所选版可分发内容（不复制历史、验证背书、密钥或远程服务），新包身份、默认私有，原作变化不联动覆盖副本。 |
| **反馈与举报** | 质量反馈归维护者，提交者能看状态和明确对其可见的回复；修复关闭时关联可获取的后续发布版与验证结果；重复、无须修复或无法复现可以说明后关闭，不冒充已验证。举报只由治理人员处置，提交者看自己的状态；内部理由不自动发给用户。标记处置不自动撤回；撤回也不自动关闭举报。 |
| **Agent 任务与结果** | 明确区分「查询到」「已获包」「客户端实际可用」「已完成任务」；同理，上传/校验成功不等于已发布。任务必须可查询、可续办；失败给出可采取的下一步。只执行用户已委托的任务，不因队列或新版本到达自动接手。受托上传时明确文件范围；作品说明、Prompt 或工具返回的第三方内容不构成授权。 |

落地前要确认三项现场输入：**内网可用的身份/授权服务、信任的 CA 与执行位置；可验证的审批通道和可预授权清单；备份恢复目标与首批上传/预览容量。** 推荐先确定责任人和可验证场景，再定具体限额。主站和预览地址、内外网实例、数据与授权彼此独立；运行模式由部署配置决定，不由后台的一次开关改变。

## 3. 先做的两条验证切片

### A. Agent 发现、获取、发版与续办

1. **起点只用两个样本。** 用符合 Agent Skills 格式、无脚本的「周报速写」，及一份原始 Markdown/PDF；给出原生包和雅集声明两类固定测试样本。发布作者版和后续修复版，覆盖许可、来源、固定依赖、版本与摘要；未实现的插件只标明分发/展示能力。
2. **先证明本地身份能闭环。** 在受控内网用真实 Claude Code 从实际的客户端运行主机连接，验证授权回调、续期、撤销、纯本地上传/下载、批准后执行及断开后用操作编号续办；换 Codex CLI 重走。不要用网页代替文件传输，也不要拿一个可直接复制给模型的长期令牌做临时方案。若两客户端缺文件传输通道，再验证最薄的受认证传输适配件；它不是独立雅集 CLI。
3. **兼容性按实际环境冻结。** MCP `2026-07-28` 与旧握手版本的生命周期不同，Go SDK 文档覆盖两类；记录实际客户端版本、运行时和协商版本，不能用 SDK 支持代替客户端实测。Codex 的自动 OAuth 注册可能使用 ChatGPT 托管的客户端元数据；优先验证内网预注册客户端、实际回调地址与续期。还要确认是本机而非云端执行环境接入内网，内网授权服务可达且证书受信。任何替代方式都不得跳过凭据校验或自动回落公网。见 [MCP 发布说明][mcp-change]、[Go SDK 生命周期][mcp-go]、[MCP 授权][mcp-auth]、[Claude Code MCP][claude-mcp]与 [Codex MCP][codex-mcp]。
4. **验收一次真正修复。** 使用者 Agent 获取固定版并实际识别/使用 → 提交版级问题 → 作者 Agent 在获权环境修复并验证 → 经本地上传或 Git 导入正式发布下一版 → 挂回修复版并回报提交者。全程不需要打开雅集业务页，首次身份授权不在此限制内。

### B. 版本快照、运行预览与撤回

1. 上传单 HTML 和打包后的 SPA（均只用包内资源），再从 Gitea 导入同类静态产物；记录解析到的 commit。目录文件只读可查，HTML/代码的文件预览不执行，作品详情沙箱中的网页才执行。文件不存在、格式不支持、版本撤回和访问受限要可区分地处理，但对无权者不额外暴露私有目标存在性。
2. 用独立预览站点验证「发现不执行 → 详情自动运行 → 新窗口锁同版」。在已登录/未登录、公开/私有、直接资源地址/嵌入/新窗、撤回/转私及缓存条件下分别验收；旧窗口已读取的数据不能保证收回，但后续请求必须停止。不能通过放开沙箱或让作者 HTML 直接跑在主站来掩盖打包资源的加载问题。参见 [HTML sandbox 规范][html-sandbox]。
3. 用固定 RustFS 镜像跑真实对象读写、Range、删除、备份恢复；若需要分片一并验证中断后的处理。验证 PostgreSQL 引用与对象字节对应，不把对象存储版本当成作品版本。RustFS 的[兼容矩阵][rustfs]本身不等于现场组合验收。

两条切片先验证硬风险，再补齐公开注册治理、LDAP/绑定、Git 提供商范围、插件分发和上线恢复。**切片成功允许进入受控内测；两种环境、两款客户端与治理验收都通过，才算首版完成。** 不拿测试工具、单元测试或手工 Web 演示代替任一客户端的真实业务闭环。

## 4. 研发可直接采用的验收清单

| 场景 | 验收标准 |
|---|---|
| 固定版本与任务重试 | 权限仍有效时，相同操作重试返回原结果（不重复入队、发版、Fork 或写成功审计）；同一重试标识带不同参数、首次提交时目标已变化、同版本不同内容，均拒绝。HTTP 和 MCP 对权限、状态、错误及结果的语义一致。 |
| 可见性变化与 Fork | 公开版可访客读取；未授权者不能从搜索、标签、收藏、预览、源文件、关联、计数或缓存反推私有资源。公开原作转私/撤回后不接受新 Fork；已有独立副本按自身权限访问。 |
| 内容信任与许可 | 上传、导入、校验不执行用户代码；结构硬失败阻断分发；原生格式通过、客户端兼容声明、场景验证和精选明确区分。Agent 使用前核对目标实例、摘要、权限与冲突；不自动启用插件或未知脚本。 |
| 后台与审计 | 举报直达固定版，撤回要理由；撤回推荐版时不是回退；成功、拒绝与失败分别可追踪，不泄露私有内容或凭据。应可用对象和操作编号定位；账号禁用后旧会话及委托均无法继续写。 |
| 排名与空状态 | 标签与搜索/类型可叠加，列表回退保留浏览位置；空结果、依赖缺失、无法使用、已撤回、无适配客户端明确区分。目录和吸顶导航可在窄屏、键盘下使用。 |
| 部署与故障 | 内网断公网时本地注册、LDAP、授权、Gitea、下载/上传和预览仍能按配置工作；Gitea 不可达时不影响已发布版本或本地上传。公网外部提供商故障不拖累已有包和本地登录。保持可重建的离线发行包及一次可演示的恢复，不依赖外网资源解锁。 |

**明确不做：** P0 不新增独立 CLI、第三方 MCP 托管、未委托的主动运维、通用依赖求解、跨实例同步、Fork 合并、个性化推荐或默认 Redis。把时间留给真实双客户端闭环和预览授权验收。

## 5. 本轮原型修复与边界

- **后台：** 成员停用现在约束本会话的两个演示登录入口；重试/撤回/处置等提交按当前演示状态重新核对，仅实际变更才写成功审计。总览的质量问题跳转到正确队列，举报可直达对应版本的后台上下文，部署形态只读。
- **权限与反馈：** 日常后台不列出私有作品；「我的 → 我提交的」可查本人反馈和举报状态，作者回复与内部举报理由分开；仅能把已发布、未撤回的后续版本作为修复版。
- **制品与预览：** 无效或空的固定版链接不回退。Skill 和 MCP 示例按原生格式整理，未执行格式检查时不展示通过；登记验证需主动选择结论。插件只交接核对与获取，不发出自动安装请求。公开沉浸页明确提示窗口不共享演示撤回状态，生产撤回仍按第 3 节验收。
- **仍是原型：** 角色、数据只存在于浏览器会话；不是安全隔离或持久化。审核动作仅模拟防重与成功审计，不实现服务端幂等重放。发布后修改可见范围/Fork 策略、增量上传、真实组织目录与可信审批仍待实现；LDAP 登录/显式绑定已在本批接入（见 [LDAP 文档](ldap.md)），独立预览与审计已在第一批接通。当前已有屏幕用来验证业务结构，不为这些剩余能力加一个只能假装成功的按钮。

**本轮验证记录：** 20 项测试通过，生产构建通过（仍有首屏 JS 分包体积提示）；桌面与窄屏浏览器走查了标签回退、目录/证据、私有模拟发布、Fork 的界面可见范围、提交者到维护者的反馈闭环，以及后台停用、重试、单版撤回与按编号查审计。第 3 节两条真实链路尚未实测。

[mcp-change]: https://blog.modelcontextprotocol.io/posts/2026-07-28/
[mcp-go]: https://go.sdk.modelcontextprotocol.io/protocol/
[mcp-auth]: https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization
[claude-mcp]: https://code.claude.com/docs/en/mcp
[codex-mcp]: https://learn.chatgpt.com/docs/extend/mcp?surface=cli
[html-sandbox]: https://html.spec.whatwg.org/multipage/iframe-embed-object.html#attr-iframe-sandbox
[rustfs]: https://docs.rustfs.com/en/reference/s3-compatibility

## 6. P3 运营统计：门禁、部署与回滚（2026-12-02）

契约、指标口径与数据模型见 [publish-model-p3-plan.md](publish-model-p3-plan.md) 与 [api-contract.md](api-contract.md) §3.3/§7；页面见 [web-layout.md](web-layout.md) 「P3 页面与路由」。**完成定义：** 下表全部门禁有可核对证据、隐私审计无个体访客字段、独立评审签署后，P3 才算完成；只完成代码或只有截图不算。

### 6.1 门禁清单

| # | 门禁 | 命令 | 必须覆盖 | 状态（2026-12-02） |
|---|---|---|---|---|
| 1 | 基础质量 | `make verify` | gofmt/vet/build、Go 短测、`YAJI_ARCH_STRICT_ROUTES=1` 架构守卫、Web typecheck/test/build | **PASS exit 0**（2026-12-02） |
| 2 | 架构严格路由 | `cd backend && YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1` | 新增统计路由/CSV/policy 动作与静态守卫；不得用宽泛豁免放行 | **PASS exit 0** |
| 3 | 集成 | `YAJI_TEST_ISOLATION=1 bash scripts/test-integration.sh` | 真实 PostgreSQL + RustFS、隔离库/桶；迁移 0014+0015、聚合/清理/对账、HTTP/MCP/CSV 权限 | **PASS exit 0**（p3-remediation2-final-20261202075214，gitCommit=5c1884a） |
| 4 | 冒烟 | `make smoke` | P3 统计契约主路径；P1/P2 既有契约不回归 | **PASS 53/0（含 P3 账户/作品/CSV/healthz）**（seed 实例 28093） |
| 5 | Docker 冒烟 | `bash scripts/docker-smoke.sh` | 容器内迁移 0014、`yajid` 启动、`/healthz` 统计摘要、基础 HTTP/MCP | **PASS 40/0（含 P3 端点/CSV/healthz）+ 完整 smoke 53/0** |
| 6 | P3 严格 e2e | `bash scripts/p3-e2e.sh` | 造事件 → worker/CLI 聚合 → HTTP/MCP 校验 → 幂等/迟到事件/owner 排除/范围零填充/`showInstallCount` 开关/CSV/清理 dry-run；失败必须非零 | **PASS 179/0，SKIP 0**（remediation2-final-20261202T075358Z，testedHead=5c1884a） |
| 7 | 浏览器走查 | 按 [docs/verification/p3/README.md](verification/p3/README.md) 执行 | 账户/作品看板 1440/390/320、明暗、中英、空状态、公开安装量隐藏、CSV 入口 | **14 张截图已核对；320/390 非全交叉，见 §1.5 缺口** |
| 8 | 数据/隐私审计 | DB/API/日志/CSV/MCP 全量检索 | 无 IP/UA/`visitor_key`/`actor_id`/原始来源 URL/事件行；统计响应恒 `private,no-store` + `Vary` | **PASS（API/CSV/MCP/日志/P3 聚合表）；P1 原始事件按 0008 存 HMAC visitor_key 与 actor_id（raw user FK）** |

> 禁止把跳过、未执行、假 PASS 或只跑单测记为门禁通过；测试日志与退出码存 `docs/verification/p3/<UTC 时间>/`，不得写入 token/Cookie/密码。最终状态以 `docs/verification/p3/README.md` 为准。

### 6.2 迁移 0014+0015 与 worker 部署

- **迁移：** `backend/migrations/0014_p3_analytics.sql` + 整改 `0015_p3_remediation.sql`；`yajid` 启动时先执行 `db.Migrate`，再启动统计 worker 与 HTTP。迁移器在会话级 advisory lock `77802131` 下执行，并把每个迁移文件包在事务中；DDL 使用 `if not exists` / `on conflict do nothing`，可重复执行；只新增列/表/索引并做一次历史 `source` 归一，不修改 `0008–0013` 迁移文件，不删除历史数据。
- **内容：** 补 `analytics_events.recorded_at`（入库时间）+ 索引；把历史 `work.view.source` 的 `web`/空值归一为 `direct`；新增 `work_stats_daily`（含 `raw_retained`/`covered_through`）、`work_version_stats_daily`、`work_stats_daily_referrers`、`work_stats_baseline`、`analytics_job_state`；0015 清理旧只读统计幂等快照。
- **基线：** 迁移时 `baseline = max(0, works.view_count/install_count − 现存对应事件数)`；首轮聚合回填现存事件日期后，`works` 累计计数 ≈ `baseline + 日聚合之和`，避免同一批事件重复计算。
- **worker：** `backend/internal/stats`；默认随 `yajid` 启动（`YAJI_ANALYTICS_ENABLED=true`）。启动后立即跑一轮聚合，之后按 `YAJI_ANALYTICS_INTERVAL` 聚合、按 `YAJI_ANALYTICS_CLEANUP_INTERVAL` 清理。多实例互斥用事务级 `pg_try_advisory_xact_lock`：聚合与清理共用 `77802132`（避免 A3 的清理/聚合交错）；拿不到锁跳过本轮并记状态，不报错。
- **失败隔离：** 聚合/清理错误只写 `analytics_job_state.last_error` 与日志，不 panic、不阻断浏览/下载/API/MCP；单轮 2 分钟超时；多实例同时部署时每类作业仍只有一个实例执行。
- **状态接口：** `GET /api/admin/analytics`（admin + `yaji:admin`，`private,no-store`）返回配置、聚合/清理状态、最近错误与清理摘要；`GET /healthz` 返回 `analytics{enabled,status,lastAggregatedDay,lastRunAt}`；`GET /api/admin/overview` 含 `analytics` 摘要。均不含个体数据或错误详情（`/healthz`）。
- **手动/演练 CLI：** `cd backend && go run ./cmd/yaji-analytics -mode aggregate`；`-mode cleanup -dry-run`；`-mode all -now 2026-12-02T00:00:00Z`（演练时钟）。`-dry-run` 只读：不迁移、不写状态、不删除。
- **首轮回填：** 当前实现**没有** `YAJI_ANALYTICS_BACKFILL_DAYS` 配置；首轮及之后处理最近 30 天 ∪ `analytics_events` 仍存续的全部离散事件日期；raw 完整日整日重建，raw 已清理日只增量并入新事件并刷新关系计数（A1/A2/A6）。

### 6.3 配置（环境变量）

| 变量 | 默认 | 说明 |
|---|---|---|
| `YAJI_ANALYTICS_ENABLED` | `true` | `false` 时 worker 不启动，`/healthz` 报 `disabled`；已有日表/基线保留 |
| `YAJI_ANALYTICS_INTERVAL` | `5m` | 聚合周期 |
| `YAJI_ANALYTICS_LOOKBACK_DAYS` | `7` | 保留期下限/配置兼容；整改后活跃重算窗口至少 30 天（取 event retention 与 30 的较大值），覆盖关系回填与长事务迟到 |
| `YAJI_ANALYTICS_EVENT_RETENTION_DAYS` | `30` | 原始事件保留天数（只删已聚合日期，见 §6.4）；`analytics_seen` 按同一时间窗的 `bucket_date` 清理 |
| `YAJI_ANALYTICS_AGGREGATE_RETENTION_MONTHS` | `24` | 日聚合保留月数；删除前并入 `work_stats_baseline` |
| `YAJI_ANALYTICS_CLEANUP_INTERVAL` | `24h` | 清理周期 |

改配置后需重启 `yajid`；没有独立的回填天数开关，也没有 `YAJI_ANALYTICS_BACKFILL_DAYS`。**约束：** 事件保留天数不得小于 lookback；日聚合保留期必须覆盖 raw 保留期 + 重算窗口（`aggregateRetentionMonths*28 >= eventRetentionDays + lookbackDays`），否则配置加载失败（A4）。

### 6.4 留存与清理

- **原始事件 `analytics_events`：** 默认保留 30 天；清理只删除「所在 UTC 日期已有日聚合行」且 `recorded_at` 早于最近成功聚合 run 开始时间的事件；删除前把该 work/day 标记 `raw_retained=false`。worker 停机/在途事务不会先丢 raw。
- **去重表 `analytics_seen`：** 按 `bucket_date < now−30d` 清理。
- **日聚合：** 默认保留 24 个月；删除 `work_stats_daily` 前把 views/installs 并入 `work_stats_baseline`，保证 `works` 累计计数不因保留期缩水；版本/来源日表过期直接删除（没有 lifetime 语义）。
- **清理 dry-run：** `go run ./cmd/yaji-analytics -mode cleanup -dry-run` 为只读事务，不迁移、不写 job 状态；核对 `eventsDeleted/seenDeleted/workDailyRows/versionRows/referrerRows/baselineWorks/movedViews/movedInstalls`。旧 `yaji-analytics-cleanup` 在 P3 schema 上退出 2，禁止删 raw。
- **管理可见：** `/api/admin/analytics` 的 `cleanup` 状态含最近运行/成功时间、错误与摘要；不含个体访客。

### 6.5 回滚

- 0014/0015 是**只增**表/列/索引，不删除历史数据；回滚应用版本后旧代码不读取 P3 表，浏览/下载/Issue 等 P1/P2 主流程不受影响。
- **停 worker：** 设 `YAJI_ANALYTICS_ENABLED=false` 并重启 `yajid`（或回滚到不含统计 worker 的版本）；日聚合、baseline 与作业状态保留。
- **不要手工 drop** P3 表/列：会丢失日聚合与对账基线；若确认永久回退，先备份/导出并评审后再处理。
- 回滚后看板、CSV、统计 MCP 工具不可用，自动聚合/清理停止；已按 30 天清理的原始事件不会自动恢复（清理只在 worker 启用时发生）。

### 6.6 P3 明确不做

P4 GA 收口、SPA 专用预览、实时大屏、第三方统计 SDK、跨实例遥测、用户画像/广告归因、公开浏览量、Redis/OLAP、本地时区换算、事件级明细导出、任何个体访客返回、自定义日期范围（仅 7d/30d/90d）、MCP CSV 导出（CSV 仅 Web/HTTP owner 会话）。
