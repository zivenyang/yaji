# 雅集 M4 受控写入交接

2026-12-24 · 雅集接收端 · PostgreSQL 0044 · 本机联合验收通过 · 默认停写

## 基线与证据边界

开工时雅集 `1762732c44ad7daac63652927df5f2ad7ca97ab2`、并蒂莲 `6892cbea` 的工作树干净，迁移分别为 0043 和 045。oiam 是 `b79e113d9549e1d29b1c5cd663aa6c8719ad932b`、011，冻结文件在其工作树内。核对了 `contracts/m4.sha256` 的全部 10 项。开发期间并蒂莲独立推进到 `d36fe5ea`、046 兼容基线，另有开发中的网关文件。以上为独立开发时的历史基线。后续联调使用并蒂莲 046、雅集 0044、oiam 011，收尾版本见文末所列联合报告。

雅集只携带下列两个合成测试向量。复制后用 `cmp` 和 SHA-256 核对，`TestM4Frozen` 离线复核摘要、操作表、各流程快照和父回执请求摘要。运行、构建和测试均无需兄弟仓。

| 文件 | SHA-256 |
| --- | --- |
| [集中与业务](../backend/internal/platform/testdata/m4/m4.json) | `e6d5cac63f083a10a622a5698260852205984144a012e8475dd045b968e9995c` |
| [双边](../backend/internal/platform/testdata/m4/m4-direct.json) | `0c8d1d939901ad2b3cee2199ae4f9b8745c5e6e3384a69ee6319303b7d32526c` |

## 开关与证书

本地登录、注册、独立 OAuth、企业 OIDC 和原有两种只读授权沿用 [M3.5 登记](m3.5-identity.md)。清空 `YAJI_WRITERS_FILE` 即关闭所有新写入口。独立安装不需要外部证书。读登记不会自动获得写权限。写客户端不能用于动态 OAuth。普通企业 OP 仅登录，不给它配置写信任。

从 [两种静态登记](../deploy/release/writers.example.json) 中选出需要的数组元素。替换示例域名、来源、主体和文件路径，保存到包外的 `YAJI_IDENTITY_DIR` 下。配置 `YAJI_WRITERS_FILE=/run/yaji-identity/writers.json` 并重新创建 app。证书私钥和签名私钥不得进入示例或日志。按来源、客户端、本站精确 `/mcp` 资源、主体白名单和 `families` 逐类开放。示例只开 draft。`prebound` 只匹配现有绑定，`allowlisted-member` 仅允许获准的首建私稿兑换原子建立普通成员。按来源与字节精确的 `(issuer,sub)` 匹配，禁止按人名、邮箱等合并。

| 关系 | 雅集登记及监听 | 双向 TLS 身份 |
| --- | --- | --- |
| M4.1 `yaji-reviewed-write-v3` | 在现有 oiam 登记与 `YAJI_DELEGATION_ENABLED=true` 基础上增配 `ai-cloud-yaji`。沿用平台私网监听及 `YAJI_GATEWAY_JWKS_FILE`。网关和 oiam 指向同一个雅集私网 origin | 证书各有唯一 URI SAN，`spiffe://oiam.local/yaji`、`spiffe://oiam.local/oiam`、`spiffe://oiam.local/ai-cloud-yaji`。客户端密钥由网关持有，用户公钥通过平台 v2 delegation-jwks 取回 |
| M4.2 `yaji-direct-reviewed-write-v1` | [direct.example.json](../deploy/release/direct.example.json) 登记源的 issuer、subjects 和 provision 必须兼容。写客户端示例为 `lotus-writer`。单独监听 `0.0.0.0:8446`，Compose 通过 `YAJI_WRITE_PORT` 映射回环。核对实际 Host 含端口与 receiver_origin 相同 | 独立 TLS 1.3 CA，来源、雅集、网关依次只允许 source_origin 主机、receiver_origin 主机、gateway_dns 的唯一 DNS SAN。用户与客户端各配单独静态 RSA JWKS，均与读、TLS 及集中网关分离 |

两种监听要求双 EKU 和受信证书链，服务端证书包含准确目标主机。使用独立 CA 和可验证 DNS，禁止代理转授及公网转发。若两类关系并存，原双边读示例与集中监听都用 8445，需为其中一个改端口和 Compose 映射。双边写需要来源登记，可不启用读客户端，不加载平台配置。密钥轮换先发布新公钥，旧公钥保留至末签后至少 10 分钟且旧证明全过期。泄露立即停用并重登。

## 请求和回执

内部集中前缀 `/internal/v3/`，双边前缀 `/internal/direct/write/v1/`。只收 POST 单一 UTF-8 JSON 对象，至多 16 KiB，单一 `X-Request-ID`。禁止查询串、重复键、未知字段、Cookie、Origin、Authorization 和压缩。响应为 JSON 并带 `Cache-Control: no-store`。

| 后缀 | 调用方向与总时限 | 验证 |
| --- | --- | --- |
| delegation-capabilities | 权威端 → 雅集，1 秒 | 仅回显精确的 profile、iss、client_id、resource、operation、scope。只查静态启用能力，不查业务库，不回调 |
| review-facts | 网关 → 雅集，4 秒 | 原首步 operation、target、适用 revision、decision_id，双边另有 profile、client_id、resource。kind=preview 返回 member_id、basis，kind=result 带原步骤 idempotency_key 和可选 operation_id |
| review-status | 雅集 → 权威端，集中 3 秒，双边 2 秒 | 回查原决定和首步。获准预览不等于已确认。只读一致快照不建档或标已读。仅 draft.create 预览可返回空 member_id |
| review-receipt | 权威端 → 雅集，1 秒 | 主体、登记、previous_key、子步 constraints，核实父操作、不可变回执、快照、产物和成员，肯定时仅回 active、checked_at、request_hash。无回调 |
| access-status | 雅集 → 权威端，集中 3 秒，双边 2 秒 | 以保存的签发声明、原 assertion_jti、exchange 或 use 回查，不发送令牌。精确核对回显和时钟，不缓存肯定响应 |
| identity-events / reconcile | 双边来源 → 雅集 / 雅集 → 来源，各 2 秒 | 按写关系从 1 连号。启动、缺口和每分钟对账。重投同件返回 duplicate，冲突隔离。集中继续使用原 v1 两跳事件 |

网关须先让认证后端绑定设备登录、工作区、对话、轮次和活跃连接，再创建决定。只有本人在原互动确认后才申请签发。集中由 oiam 调用并蒂莲 decision-status，双边由并蒂莲本地验证。雅集无法独立验证工作区选择、符号链接、用户点击、断线和登录方式，须由并蒂莲在确认、签发、兑换、使用和交付时核验。文件需同一路径、内容和许可。网关不可将 JWT、令牌或内部引用交给模型。

每步单独申请签发和兑换。`POST /oauth/token` 使用单一表单，七项为 grant_type、client_assertion_type、client_id、resource、scope、assertion、client_assertion。两类证明均 RS256，精确 aud 为本站 HTTPS origin 加 `/oauth/token`。客户端证明须绑定同 profile 和 user_jti。双证明独立事务去重，失败不会退还。短票仅存摘要，最多 60 秒且不超过两证明、决定及实时会话期限，不能刷新。集中使用 platform_sid、delegation_generation、write_generation、write_epoch，双边使用 login_sid、generation、family_generation、issuer_epoch、interaction_hash。禁止跨关系使用。

写 MCP 使用 Bearer 和 `MCP-Protocol-Version: 2025-06-18`，仅 initialize、notifications/initialized、ping、tools/list 和 tools/call。只发现本步骤的一个工具。调用 params 仅 name 与 arguments，禁 _meta、额外工具或 profile。调用最多 1 MiB，握手及发现最多 16 KiB。每次 use，实际执行再作最终 use。返回 `structuredContent={member_id,state,receipt}`，receipt 仅本步 operationId 和规定字段。通用读取、下载、上传、自动发版、直接改可见性、审批、repair、标签、证据和通知操作均拒绝。

## 业务裁决

| 类别 | 工具与允许范围 | 停止条件 |
| --- | --- | --- |
| draft | create → yaji_create_work，version → yaji_create_version。私有 doc、allowFork=false，单个非隐藏 Markdown，UTF-8 上限 128 KiB，许可只允许保留所有权利或 MIT，调用 v1.0.0，库内 1.0.0，唯一 ready | 首步由雅集复算 work 的 intent，网关保管包含文件的完整 payload。第二步须使用首步回执生成的 work_id 和 operation_id，复算原作品、文件、清单和许可。失败保留空作品 |
| community | issue、comment、topic、reply 对应 yaji_create_issue、yaji_comment_issue、yaji_create_topic、yaji_reply_to_topic，仅 yaji:feedback | 绑定固定版和讨论修订，核实实际发言权、可见范围、正文、问题上下文或公开作品卡。回复可能通知参与者 |
| publish | start 用 yaji_start_task，advance、finish、cancel 用 yaji_advance_task。私有 ready → 私有 published | 只允许本人、明确版本、无阻断且生效即时。检查默认版变化、预览 snapshot、goal、action、任务修订及实际 agent_steps |
| share | 与发布使用相同任务工具，必须另行确认。私有已发布固定版，整件公开仅影响该版 | 展示两态、默认版、问题区、完整 affectedIssues 及替换审批。公开影响无法完整列出时拒绝。manual 首次只提交 waiting 和 approval_id。独立管理员批准时重新核对作品、版本、申请人和讨论影响 |

除 community 外 scope 均为 yaji:publish。start 和其派生 advance 共用一个决定及快照，后者固定 revision=1 和回执中的 task_id、operation_id。已有任务单独 advance 的 basis 和 payload 另含 taskId、revision。finish 和 cancel 各需新决定，等待审批不能 finish，取消任务不撤销审批。禁止跟随 nextAction 自动继续。等待审批的 committed 仅指办理步骤已保存。

## 幂等、撤销与恢复

使用冻结向量定义的紧凑 UTF-8 排序 JSON 哈希 H。业务键为 `m4-` 加 `H([decision_id,operation])`，与签发申请键、两份 jti、请求号独立。初次提交前保存受保护的身份、来源、原选择、约束和参数摘要。私稿非公开对象按摘要零引用登记、写入和回读。最终 use 时不占数据库连接，之后使用 1 秒短事务，锁等待上限 150 毫秒；锁内复查登记、撤销、成员、目标、审批、快照、实际参数及截止。相同事务内记录业务、对象引用、操作、任务步骤、审批或通知、幂等索引及不可变回执。失败对象由现有零引用宽限 GC 处理。最后一次远端肯定之后的在途请求仍可能提交，原互动失效时禁止交付，禁止补偿删除。

- committed 只重放原回执。pending 表示正在办理。failed 表示已确定未提交，原决定仍有效时才允许同键同参继续。unknown 表示无确定记录或办理超时未能判定，不能自动重做。
- 断线、超时或丢包先用原首步和原步骤业务键查账。旧决定已过期时可用同一来源、绑定和目标的新预览上下文查旧键。身份、可见性、审批或授权边界不明即转雅集人工审计。不要清理 reviewed_steps、写事件和撤销水位。
- 停某类时先冻结网关和签发，推进对应类别代次，核对在途记录，再移除双方对应 families。总撤权须同步撤读写两条关系。双边按登录、主体、策略、总授权、分类及签发实例分别撤销。缺口先应用失效，待连续水位追平且对账成功才可放行。冲突或倒退须保全两端事件并人工核对，禁止填水位。
- 本轮采用单实例启动策略。每次启动废止全部历史写短票并推进本站代次，已有写关系另留 302 秒隔离期，覆盖旧决定和时钟误差。此期间静态能力仍代表配置，不能据此判断可兑换。使用 `yaji-admin write-status` 查各关系登记、代次、阻断、连续/最高序号及待核对数。管理命令不推进代次。
- 从 0043 升级，先停签、备份数据库、对象和包外秘密，用 `yaji-admin migrate-plan` 确认只有 0044 待应用。保持写配置为空启动接收端，执行 `migrate-status -require-current`，验证 Web、独立 OAuth、M3 和 M3.5 只读，再依次开接收、签发和网关，每类单验。
- 恢复使用相同版本、隔离空项目和空卷。清空写登记路径、关闭两类只读，按[恢复手册](backup-restore.md)做预检、导入和 `restore-cutover.sh --schema head44`。核对数据库、全量对象、历史回执、失效事件和快照之后的业务及治理记录。未核实的原键停办。重新登录，确认旧票失效，完成对账后恢复新决定。若仅停写，保留 0044。若需退版本，另存当前现场，使用 0043 配套程序和升级前快照在新环境恢复并重放限制，核对增量后再切换。禁止修改已验收迁移或让旧程序接管新库。

## 自动化证据与复跑

本轮使用 Go 1.27、Node 24、pnpm、Python 3、Docker Compose、隔离 PostgreSQL 16 与 RustFS。Chrome、Claude Code、Codex 及 Node 可解析的 playwright-core、@modelcontextprotocol/sdk 用于已有入口回归。若模块装在独立目录，将其 node_modules 加到 NODE_PATH。隔离脚本会清空测试库，不要传入开发库、共享库或生产地址。

~~~sh
make verify
make p4-release-verify
python3 -B scripts/test-restore-preflight.py
export YAJI_TEST_ISOLATION=1 YAJI_TEST_PRIVATE_LOGS=1
YAJI_TEST_MCP_SDK=1 YAJI_TEST_CHROME=1 YAJI_TEST_CLI=1 make test-integration
YAJI_TEST_RACE=1 YAJI_TEST_SKIP_LOG_CHECK=1 YAJI_TEST_PATTERN='^Test(M4|Delegation|M35)' bash scripts/test-integration.sh
YAJI_TEST_RACE=1 YAJI_TEST_SKIP_LOG_CHECK=1 YAJI_TEST_PATTERN='^TestM4' bash scripts/test-integration.sh
VERSION="m4-check-$(date +%s)-$$"
bash scripts/release-build.sh --version "$VERSION" --layout-only
python3 -B scripts/test-m35-restore.py "dist/yaji-release-$VERSION-arm64"
~~~

| 核对项 | 2026-12-24 结果 |
| --- | --- |
| 构建和静态门禁 | Go 格式、vet、构建、单测、架构守卫、Web 类型及构建通过。Web 242 项通过。开发和发行 Compose 渲染、脚本检查和恢复预检通过 |
| 全量隔离 | 初次 5 个浏览器或 SDK 用例找不到 Node 模块。补齐 NODE_PATH 后原 5 项及完整 Q-01 均通过。全量运行记录 902 个顶层 PASS、0 FAIL、0 SKIP。包括旧登录、个人 OAuth、只读委托、浏览器、CLI 和携带读记录的 0043 → 0044 重复迁移 |
| 竞态专项 | M3/M3.5/M4 组合 23 项通过，另有 4 项依赖浏览器或 SDK 的测试按环境开关跳过，这 4 项在上述全量运行中通过。补充测试后单独运行 M4，8 项通过，0 跳过。专项仅关闭全量必跑名单检查 |
| 实际安装和恢复 | ARM64 预载镜像演练包通过校验。两个随机项目和空卷演练安装、初始化、私有发版、快照、对象完整性、head44 切换、最后管理员保护、原会话拒绝、重新登录及匿名隔离。另一次注入合成的已提交回执、事件与水位，恢复后保留且写登记停用。未制作正式镜像归档 |

**真实组件。** [M4 测试](../backend/internal/api/integration_m4_test.go)使用雅集真实 Go 公开入口、内部处理器、TLS/mTLS、短期测试证书、RSA 签名、PostgreSQL、RustFS、原业务与审批入口。测试覆盖两模式四类、首次无成员、同名不同主体、双边 Web/读/写一致、两种任务推进方式、取消和完成、即时公开与待审批、替换和等待中增加评论拒批、双设备、停用恢复、最终拒绝、原键查账、混合关系隔离、故障、重启、事件乱序与冲突。响应丢失通过丢弃调用结果再查原键模拟。文件边界另有单测。

**雅集单仓测试的边界。** M4 权威端、网关、签发记录、用户决定和外部身份提供方为合成替身。没有执行真实并蒂莲聊天、真实 oiam v3 签发或跨服务事件补投。未模拟 PostgreSQL 在 COMMIT 时物理断电、RustFS 节点损坏、生产证书轮换、多副本滚动升级、真实组织目录停用时延和生产反向代理。两个产品同时离线后的跨库恢复须另做联合演练。

## 并蒂莲对接与联合验收

并蒂莲侧核对 `mode`、`target`、`receiver_origin`、`users`（本站用户到类别）、`client_id`、`client_kid`、`client_key_file` 和网关证书。target 为雅集公开 origin，接收地址为私网 origin。双边另核对 `source_origin`、`gateway_dns`、写 CA、认证后端证书和用户签名密钥。并蒂莲用户 UUID 经来源映射后对应雅集允许的原始 sub，勿把 UUID 硬套到不透明标识。证书验证、源端登录、确认卡片、文件复读和工作区访问范围须各自验证。先握手、再发现、只调用获批的工具，核对响应 id、isError、member_id 和回执字段。原键与确认记录需在发包前持久化。

- **M4.1 集中模式通过。** 实际使用 oiam 011 的 v3 签发与并蒂莲 046 决定回查。每组在雅集暂停时退出，恢复后核对两跳接收和未到期写票撤销，再允许下一次受保护访问。
- **M4.2 双边模式通过。** 两端直接登记和核验，未启动 oiam 或创建平台库。每组写事件 6 发 6 收，活动通道无积压。分类停写保留查询，总撤权同时阻断读写。

两种模式各验人工与自动审批。首条私稿从并蒂莲 Chrome 确认卡和 WSS 进入，核实首次开户、唯一首版及 MinIO 文件内容。后续操作由后端驱动。私有发版后匿名读取返回 404，人工组用独立管理员经雅集 Web API 批准，重复审批返回 409，匿名读取固定版返回 200。还验证了部分提交、原键查账、跨设备拒绝、撤回与重复确认。

在同级 oiam 仓执行 `make m4-joint MODE=all`，完整记录见该仓库的 `docs/verification/m4-joint-20261224/README.md`。工具选择固定，LDAP 和 UniGate 上游使用替身。生产前另验真实模型和目录、切源混跑、多实例与密钥轮换、审批期间业务变化、正式代理和跨库恢复。
