# 雅集 M5 多受信客户端接入与验收

2026-12-25 · 迁移 0045 · 单实例 · 新登记默认关闭

**雅集已通过 M5 双边与集中两种模式的[本机联合验收](#三仓联合验收)。** 冻结的 `m5-read-1` 只允许本人查询。并蒂莲四类写入走原 M4 专用登记，参考助手写入关闭。生产接入仍需单独验收。

## 基线和交付范围

| 仓库 | 独立配对时的分支与 HEAD | 当时的迁移及工作树 |
| --- | --- | --- |
| yaji | codex/m2-oiam · `63d147d22a4ff5fbb2fbf8d33939f3c85ff1d0a1` | 开工时干净，0044。本次变更在本地工作树，新增 [0045](../backend/migrations/0045_multi_delegation.sql) |
| ai-cloud | feat/resource-connectors · `e97289fbb7c3c01249ec2b61e3f021e6dfbdf544` | 已从 M4 的 046 前进到 047。配对读取 HEAD 源码归档 |
| oiam | codex/m2-web-sso · `540eea96c3181adf18a5b514e3b0ae90347e8b20` | 提交为 011，冻结文件、参考端与 012 代码在未提交工作树。集中配对从该工作树构建 |

对照同级 oiam 的 `docs/m5.md`、`contracts/m5/protocol.md` 与七文件清单 `contracts/m5.sha256`。清单摘要 `f6799654b1cb16cd7fd0c5e452c54f321b966b182ff5a3d58d014d37ff22c336`。[向量副本](../backend/internal/api/testdata/oiam-m5.json)逐字节一致，摘要 `dff9b541526ba86211f878d6f186b74a358fa63ee1fd4ffab1b7809a726c80f5`。向量以知识库举例，生产雅集只接受 yaji-read-1。契约变更需复核字段、拒绝条件、登记与版本，再同步副本和摘要。

## 选择部署方式

| 入口 | 管理员选择 | 成员和能力 |
| --- | --- | --- |
| 独立安装 | 本地登录，按需开放注册。所有委托开关关闭，两个登记文件路径留空 | 可开户、管理、创作、发布及独立 MCP OAuth。无需加载外部证书、并蒂莲或 oiam |
| 企业 OIDC / 平台 Web | 沿用 [M3.5](m3.5-identity.md) 的 providers 与平台 RP 配置 | 网页授权码与 PKCE 只建立本站会话。普通 OAuth 仍需本人同意，原刷新和撤销入口不变 |
| 旧集中与双边读取 | [M3](m3-delegation.md) 的 ai-cloud-yaji 或 M3.5 的已登记 Reader | 各自验证、投影、游标和撤销语义不变。trusted_clients 与 M5 分开 |
| M5 集中 | oiam 012 及受信来源登记，客户端各有独立证明键 | 同一平台主体可用 ai-cloud 和 example-assistant 分别访问。M5 不要求同时开通雅集的 oiam 网页登录 |
| M5 双边 | 各认证后端独立充当权威，分别配置私网回查、证书及客户端公钥 | 单独运作，无平台库或平台调用。不同来源可经明确核验绑定到同一成员 |
| [M4 受控写入](m4-identity.md) | 原 YAJI_WRITERS_FILE、网关证书、来源登记和类别开关 | draft、community、publish、share。本人互动和确认、单步证明、参数、目标、影响快照、幂等、审批及受限查账原样保留 |

一个雅集进程和数据库对应一个公开资源实例。第二个独立实例使用独立数据、origin、实例名、证书和密钥。不可将同一数据库轮流挂到多个站点。并蒂莲 047 新连接器不允许占用其 builtin-yaji 的公开根，配对用新实例，原站点读写仍按旧登记运行。

## 接入一台新客户端

1. 先在独立模式验证本地管理员和 OAuth。在 [m5.example.json](../deploy/release/m5.example.json) 选择所需 streams，移除不用的示例。每个签发权威一个流，流内可设多个客户端。原生启动使用 `YAJI_M5_FILE=/etc/yaji/m5.json`，文件中的路径也使用原生绝对路径。Compose 通过 `YAJI_IDENTITY_DIR` 只读挂载，设置 `YAJI_M5_FILE=/run/yaji-identity/m5.json`。未指定文件不创建 M5 监听。
2. 逐字核对 version、mode、iss、instance_id、resource。这五项称为 Q。resource 必须等于本站 HTTPS origin 加 /mcp。authority 是权威私网 HTTPS 根，internal 是权威访问雅集的私网 HTTPS 根，listen 为本机绑定地址。各根小写规范化，省略默认端口，不带路径、查询、尾斜线和凭据。存量流禁止原位改指。Compose 示例 8447 和 8448 映射到回环，设置对应的 `YAJI_M5_CENTRAL_PORT`、`YAJI_M5_DIRECT_PORT`。多个双边源另配独立私网监听和映射，保留准确 Host。公网反代只发布主站，不转发 /internal/。
3. 内部 TLS 最低 1.2，验证信任链、期限、目标主机、双 EKU 和唯一 URI SAN。集中权威为 `spiffe://oiam.local/oiam`，资源为 `spiffe://oiam.local/m5/resource/art`。双边分别为 `spiffe://direct.local/authority` 和 `spiffe://direct.local/resource/art`。替换 art 为实际实例名。不同流的 CA 公钥不得交叠，尤其双边权威 URI 相同。私钥、真实准入清单及证书目录仅交给相应服务和管理员。结构、证书或历史登记冲突需修正后再启动。单个 M5 监听端口占用只隔离该来源，修复端口后重启。
4. 在 clients 增加独立的 client_id、display_name、client_jwks、subjects、provision、enabled、profile 和 scope。Q 加 client_id、profile 和 scope 为 T。只支持 `yaji-read-1`、`yaji:read`，参数均为空对象。身份来源由所在流限定，组织归属由管理员核实的签发者和实例确定。新客户端先设 enabled=false。每项都需明确非空白名单与独立公钥。证书角色、来源和业务客户端各自核验。禁止用 OAuth 注册结果、JWT 的地址或 kid 添加信任。
5. 集中模式在 oiam 开启 OIAM_M5，分别登记 m5-client、m5-instance、m5-capability、m5-edge、应用 grant 和逐主体 m5-policy，分别启用对应状态。来源核实本人及当前互动，B 由本人在并蒂莲同源确认页交接一次性码。双边在本地权威完成这些核验，无代签接口。先开资源接收，再开签发与调用。只回显精确登记，流阻断或有缺口时拒绝。每次兑换仍要求对账成功及实时授权。
6. 公开 POST /oauth/token 使用精确七字段表单，客户端先验，每次按 Q 从固定 mTLS 地址获取委托 JWKS。双 RS256 JWT 的受众为本站 /oauth/token，客户端绑定 user_jti，禁止同 jti。验证后按流、用途、签发者和 jti 摘要独立提交消费，后续失败不能重用。exchange 和每次 MCP 的 use 均需核对原 U、时间及 stage，不跨出站持锁。短票只存摘要，最长 60 秒，取两证明及回查截止的最短值，无刷新。
7. MCP 使用 2025-06-18、Bearer 和 `Accept: application/json, text/event-stream`。初始化、通知、ping、发现和调用均回查。只读快照复核成员，交付前再加锁复查。只发现 yaji_whoami 和 yaji_list_my_works。核对 user.id 与兑换 member_id 后读取本人首 50 件，按更新时间和 ID 倒序，只返回 id、title。复用 myWorkPage 和可见性裁决。拒绝游标、_meta、批量、额外工具、下载票、普通 API、决定和回执。失败不得伪造空列表或自动切换模式。

## 成员绑定与操作命令

本站稳定 users.id 拥有作品。精确 (iss,sub) 在 user_identities 只允许一条当前绑定，首次开户与旧身份入口共用事务锁。集中 sub 为非零小写 UUID，双边保留可见 ASCII 原值及大小写。prebound 只接受已有启用绑定，allowlisted-member 可为白名单主体首次建立普通成员。不同签发者下的相同 UUID、姓名或邮件不合并。集中使用既有平台映射。第二个双边来源需要指向已有成员时，先用 prebound，核实双方本人和目标成员后显式绑定，防止提前产生另一个成员。已有映射不得改指。解绑保留绑定历史且保护最后登录方式。OIDC 与旧 direct 模式变化沿用 transition-identity。

以下命令由可信管理员在相同配置和数据库环境内运行。容器内程序路径为 /app/yaji-admin。省略的变量由管理员从经核验的登记和状态输出取得。

~~~sh
yaji-admin clients
yaji-admin m5-status
yaji-admin write-status
yaji-admin m5-bind -issuer "$ISSUER" -member "$MEMBER" -subject "$SUB"
yaji-admin m5-unbind -issuer "$ISSUER" -member "$MEMBER" -subject "$SUB"
yaji-admin m5-suspend -route "$ROUTE"
yaji-admin m5-resume -route "$ROUTE"
~~~

clients 区分 oauth、read、reviewed_write、m5_read。m5-status 每条登记一行，含 route、stream、展示名、范围、enabled、suspended、epoch、客户端 kids、最近一次已验签的 issuer_kids、active_tokens 和对账信息。enabled 表示文件登记，suspended 为持久人工暂停，ready 表示本地条件，签发端准入和本人登录仍需实时核验。暂停只影响选定 route，若同一个客户端在多个来源登记，按实际影响逐条操作。批量关闭需同时停止签发并清空登记路径、重启接收端，历史标识仍保留。仅停止签发不能替代核对在途和事件。

## 撤销和故障矩阵

| 操作 | 失效范围与处理 | 保留 |
| --- | --- | --- |
| 单设备退出、换号 | 权威撤该登录对应的全部签发，每个 jti 一件。本站退出只撤当前 Web 会话 | 其他设备和独立同意 |
| 单客户端撤销 | 本站按 route 暂停并立即升代撤票。集中全停另用 m5-client-state | 其余客户端、其他登记 |
| 单类别停写 | 先在权威升代并停止该 family，再缩减 Writer 的 families | 其他类别与读取，重启仍受原 M4 窗口限制 |
| 来源停用或解绑 | 停该来源所有登记或禁用精确绑定，停用触发原绑定与 M5 票失效 | 未关联来源及作品归属 |
| 单资源关系撤销 | 集中 m5-edge-state 或主体 m5-policy，双边按目标撤销。雅集可独立暂停对应 route | 其他实例与关系 |
| 主体停用、改密或删除 | 权威撤全部关联登录、授权和未过期签发，实时回查及事件共同拦截。本站改密只撤本地凭据族 | 无关联主体和独立权威 |
| 雅集成员停用 | 本站状态检查和数据库触发器撤销该成员跨绑定短票，原管理入口撤销 Web、OAuth 等凭据 | 其他成员 |
| 客户端换钥 | 更新该客户端 JWKS 并重启，指纹变化升代，旧票作废 | 其他 M5 客户端的代次和凭据 |
| 单个权威不可用 | 对应来源无法回查，拒绝受保护访问。无肯定缓存 | 本地、普通 OAuth 与独立可用来源 |
| 单流异常与恢复 | 启动、缺口、每分钟对账，失败独立退避。缺口补齐并确认再开，冲突和倒退保持阻断 | 其他 Q 不受影响 |

**共享流的边界。** 冻结事件不带客户端或设备号，集中同一 Q 内的客户端共享连续序号。单笔事件只撤对应 jti，缺口和冲突会临时阻断该 Q 的所有客户端。不可虚构逐客户端水位或根据 sub 推断设备。按 seq 与 event_id 两重唯一，在回复前持久保存撤销，即使事件早于兑换也生效。重复原件返回 duplicate，冲突 409。received 是连续水位，head 是已知最高序号，next_missing 是缺失起点。结合 attempted_at、checked_at、blocked、签发端待投队列和请求号定位。超过 125 秒未确认，对应授权停止。故障处理保全两侧原件和备份，先停发，核对历史并恢复可信权威，禁止直接修改水位或解除冲突标记。日志以登记和流摘要、主体受保护摘要、jti 摘要、阶段、代次与耗时关联，不输出原证明和令牌。

**轮换。** 新旧公钥不同 kid，先发布双键、再切签，旧验证键保留至最后一次签发后至少十分钟且覆盖全部旧票。客户端键按目标静态分发，签发键逐次拉取。常规轮换与重授均需重新互动。变更后新断言 iat 要越过本站两秒时钟保护，按秒取整建议等三秒。泄露先停用、撤签、排查并换钥，再逐条恢复。证书续期保持角色，身份或端点变化另建实例。配置重载需要重启，按 M4 核对写入的 302 秒保护期。

## 升级和恢复

- 从 0044 停签并排空旧进程，同一时点备份数据库、对象、外置密钥、登记与待投队列。用 yaji-admin migrate-plan 确认只新增 0045，空 M5 配置启动后运行 yaji-admin migrate-status -require-current。历史迁移未修改。旧写路由由 profile、issuer、client_id、resource 决定。reviewed_steps 按 (route,business_key) 唯一，父步、重试、提交和结果查询均带 route。跨关系查询他人原键仍拒绝，保留原回执和批准关联。write_tokens 按随机票摘要唯一并核验 route，write_floors 继续按 route 隔离。
- [恢复手册](backup-restore.md)要求独立空项目和空卷。关闭两类旧读、清空 YAJI_M5_FILE 和 YAJI_WRITERS_FILE。恢复前置检查拦截开启委托的配置。恢复和 head45 切换都撤票、升代、暂停登记、清空对账时间。核对 m5Streams、m5Registrations、m5Events、m5Proofs、m5KeyUses、M4 回执和事件计数。保留永久消费及撤销记录，数据库容量规划需包含这些表。
- 补核快照后的封禁、解绑、退役、撤权、在途操作及业务变更。先恢复接收并对账，再核实双方状态和新登录，只对明确核准的关系 resume。旧票、决定、失败业务键不得因恢复或切换模式重做。需要关闭 M5 时保留 0045 清空路径重启。旧程序不可直连新库，回退 0044 使用对应程序和升级前快照在隔离环境恢复，补录限制并核对增量。

## 本地验证与复跑

从仓库根运行。隔离栈会清空测试库，仅用脚本创建的专属项目。最小验收不需要兄弟仓。

~~~sh
YAJI_TEST_ISOLATION=1 YAJI_TEST_PRIVATE_LOGS=1 YAJI_TEST_SKIP_LOG_CHECK=1 \
  YAJI_TEST_PATTERN='^TestM5' bash scripts/test-integration.sh
~~~

全量需要 Go 1.27、Node 24、pnpm、Docker、Chrome、Codex、Claude Code，以及 Node 能解析 playwright-core 和 @modelcontextprotocol/sdk。模块置于独立目录时通过 NODE_PATH 引入。保留 [M3.5](m3.5-identity.md) 与 [M4](m4-identity.md) 的原测试入口。

~~~sh
make verify
make p4-release-verify
python3 -B scripts/test-restore-preflight.py
export YAJI_TEST_ISOLATION=1 YAJI_TEST_PRIVATE_LOGS=1
export YAJI_TEST_MCP_SDK=1 YAJI_TEST_CHROME=1 YAJI_TEST_CLI=1
make test-integration
YAJI_TEST_RACE=1 YAJI_TEST_SKIP_LOG_CHECK=1 \
  YAJI_TEST_PATTERN='^Test(M4|M5|M35|Delegation)' bash scripts/test-integration.sh
bash scripts/test-m5-peers.sh
VERSION="m5-check-$(date +%s)-$$"
bash scripts/release-build.sh --version "$VERSION" --layout-only
python3 -B scripts/test-m35-restore.py "dist/yaji-release-$VERSION-arm64"
~~~

[实际配对脚本](../scripts/test-m5-peers.sh)另需同级仓、并蒂莲 backend/.venv、uv 离线依赖缓存和 PostgreSQL 服务端工具。可设 PG_BINDIR 指向完整 bin 目录。脚本只读同级源码，在临时目录使用独立数据库、回环 TLS、一次性密钥和测试账号。参考端实际位置为 oiam/examples/example-assistant.py。

[配对用例](../scripts/m5_pair.py)调用并蒂莲真实本地登录、聊天轮次、连接器和参考助手的签发、兑换、发现及查询函数，使用实际 yajid、yaji-admin 和 PostgreSQL。集中组运行真实 oiam 012，通过同源确认接口交接。双边组不启动 oiam、无平台数据库，使用两个独立签发来源，助手经 m5-bind 明确关联，另模拟第三个私网监听被占用。两组均验证并蒂莲首次建档、同成员独立授权、两方读取同一私有作品、助手撤销与原票拒绝、并蒂莲继续读取、本站单客户端暂停与重授。

[单仓测试](../backend/internal/api/integration_m5_test.go)使用真实 HTTPS、mTLS、RSA、PostgreSQL 16、RustFS 和雅集业务入口，外部权威和调用方为合成替身。覆盖并发开户、旧写入与新读取共用成员、拒绝助手读决定或回执及执行写入、独立 OAuth、跨来源同名主体、密钥替换、错配及重放、回查中撤销、乱序和倒退、离线和恢复。升级用例保留 0044 已提交回执、阻断和水位，验证不同写路由可存相同原键。安装恢复使用 ARM64 预载镜像演练包、两个独立 Compose 项目、真实对象数据和合成历史授权记录。

### 2026-12-25 实测记录

| 检查 | 结果 |
| --- | --- |
| 冻结契约 | 七文件清单、两端向量 cmp、Go 校验器、Python 校验器通过。Python 覆盖 24 个拒绝场景和两组状态轨迹 |
| make verify | Go 格式、vet、构建、短单测和架构守卫通过。Web 类型、242 项测试和构建通过 |
| 全量隔离 | 运行 20261225002528-66793，913 个顶层 PASS，0 FAIL，0 SKIP，Q-01 通过。含 0044 升级、独立 OAuth、浏览器、SDK、命令行、M3.5 和 M4 四类业务 |
| 竞态专项 | 运行 20261225002800-67972，37 个顶层 PASS，0 FAIL，0 SKIP。两轮隔离清理失败数均为 0 |
| 实际配对 | direct 和 central 均通过，pytest 报告 2 条警告。数据库核对助手签发的 jti 摘要、对应事件和原票撤销，撤销后并蒂莲继续读取 |
| 部署及恢复 | 两套 Compose 渲染、脚本门禁、恢复预检通过。演练包 m5-check-1798158479-67944，linux/arm64，四个预载镜像。安装、私有发版、对象完整性、历史回执和事件、登记隔离、head45 切换及最后管理员保护通过。旧会话 401，重新登录本人 200，匿名 404 |

**配对范围。** 单仓配对使用合成聊天帧、容器和模型夹具。私稿直接装入测试库，对象存储仅应答启动检查。参考助手通过函数调用，完整终端交接另见下文。

## 三仓联合验收

2026-12-25 收尾代码为雅集 `de13a9dc`（0045）、并蒂莲 `e97289fb`（047）及可选 oiam `1edc5d1b`（012）。并蒂莲和参考助手成功读取同一雅集成员的私稿。双边使用显式账号绑定，集中通过并蒂莲同源确认组件和终端交接。撤销助手后，原票在恢复授权后仍然失效，并蒂莲继续可读。另验了两个参考知识库、按设备退出、主体停用与恢复、实例故障和离线补投。

双边 23/23、集中 20/20。每组含 4 项独立回归及回退证据。完整结果和重新生成配套证据的步骤见同级 oiam 仓库的 `docs/verification/m5-joint-20261225/README.md`。真实模型、正式目录、跨主机部署、多副本、灾备和生产镜像未验。0045 的关闭和恢复按本文升级步骤执行。
