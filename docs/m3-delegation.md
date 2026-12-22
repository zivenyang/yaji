# M3 雅集内置只读委托

**入口默认关闭。** 开启后，并蒂莲后端可在用户首次问“我在雅集有哪些作品？”时直接查询。无需雅集网页会话、既有成员、OAuth 绑定或第二次同意。首次成功兑换只建普通成员。本人尚无作品时返回 `object.items=[]`，依赖故障和授权失败分别报错。

本文对应雅集迁移 [0041](../backend/migrations/0041_delegation.sql) 和工具契约 v16。跨仓依据为同级 oiam 的 `contracts/README.md`（通用 v1、委托核验 v2、`yaji-read-v2`）及 `contracts/m3.json`。[测试副本](../backend/internal/api/testdata/oiam-m3.json)仅含合成数据。M2 网页及第三方接入见[身份与运维](m2-identity.md)。

## 接口与权限

| 路径 | 调用者和信任来源 | 有效性检查 |
| --- | --- | --- |
| Web 登录 | 雅集 `yaji-web`，OIDC code + S256 | v1 `mode=session`，本域 Cookie、CSRF、切换确认不变 |
| 独立 OAuth | 动态注册的公共客户端，网页逐次同意或拒绝、S256、原资源、刷新和撤销 | v1 `mode=subject`，退出某个设备不撤独立授权 |
| 内置申请 | 并蒂莲网关凭专用证书向 oiam 申请。oiam 用自己的证书向雅集内部 `POST /internal/v2/delegation-capabilities` | 仅回显精确登记的 `iss, client_id, resource, profile`。关闭返回 403。此处不回调 oiam |
| 内置兑换 | 网关向公开 `POST /oauth/token` 交 RFC 7523 用户断言与独立 `private_key_jwt` | 雅集用自己的内部证书取 `POST /internal/v2/delegation-jwks`，再调 `POST /internal/v2/access-status`，`mode=delegation, stage=exchange` |
| 内置访问 | 只有本实例 `POST /mcp` 接受该不透明 Bearer | 有界读取完整请求后再核验。包括初始化、通知、ping 和发现，每次调用 v2 `stage=use`。oiam 核实签发记录、委托开关、应用准入和原登录。没有成功缓存或 v1 降级 |

- 表单只接受样例的七个字段，禁止查询串、重复、额外字段、Cookie、Origin 或混合客户端认证。`application_id=yaji`、`client_id=ai-cloud-yaji`、`purpose=read`、`scope=yaji:read` 固定。两个 `aud` 都精确等于公开 HTTPS origin 加 `/oauth/token`，`resource` 为该 origin 加 `/mcp`。代理须保留原始 Host 和端口，不重定向、不改写别名。网关客户端不能走注册、授权页、授权码或刷新。
- 两个 JWT 仅接受 RS256、至少 2048 位 RSA、`typ=JWT` 和各自受信的 `kid`。用户断言绑定 issuer、小写非零主体及平台会话 UUID、两类正版本和当前目标。客户端证明的 `iss=sub=ai-cloud-yaji`。两者最长 60 秒，iat 最多超前 2 秒，过期无宽限。签发端各自生成至少 128 位随机 jti，雅集校验 22–128 位 URL 非保留字符和二者不同。
- 验签后以单条独立提交的 SQL 按用途、签发者和 jti 摘要占用两份证明，保留至各自到期后至少 60 秒。混合重放也会消耗其中的新证明。回查、开户或响应失败均不重取。网关须核实当前互动后另申请并生成新证明。失败按原因返回 `invalid_client`、`invalid_grant`、`invalid_scope`、`invalid_target`、格式错误 `invalid_request` 或依赖不可用 503。
- Web 和 MCP 在同一主体锁内使用 `auth.Member` 和 `users(issuer,subject)` 唯一约束。MCP 不建 Web 会话，不覆盖昵称、封禁或角色。返回且仅返回 `access_token, token_type, expires_in, scope, resource, member_id`。用同一条 SQL 的数据库时间生成起止时间，同时受应用时钟的 300 秒上限和会话期限限制。提交后按两套时钟中更短的剩余整秒返回。`delegation_tokens` 保存访问令牌摘要、成员、平台会话、两个版本、目标和回查必需的用户断言 jti，无刷新令牌。旧版及独立 OAuth、下载兑换入口都不读取此表。
- 继续用 M2 事件去重、撤销墓碑和对账。单设备退出只撤关联会话及内置令牌。停用、改密、删除或版本不符阻断历史凭据。角色撤去或本地封禁在变更事务中撤令牌。仅撤委托时由 oiam 按主体和资源持久推进独立代次，Web 与独立 OAuth 保持有效，恢复后仅新签断言可用。v2 不可用时停止受保护的内置访问，公开匿名读取无需回查。

## 只读范围

`initialize` 只声明工具能力，另允许 `notifications/initialized`、`ping`、`tools/list`、`tools/call`。内置请求最多 16 KiB，无论是否有 `X-Yaji-Profile`，发现固定为下表两项。第三方原有 profile 不变。网关先比对工具清单和 `object.user.id == member_id`。

| 工具 | arguments | 结果 |
| --- | --- | --- |
| `yaji_whoami` | `{}` | 本站本人资料、角色、只读范围和资源，省略上游身份和票据 |
| `yaji_list_my_works` | `{}` 或可选整数 `limit`（1–100，默认 50）、上一页原样 `cursor`（1–1024 位字母、数字、下划线或连字符） | 仅查当前成员拥有且可读的作品。按 `updated_at,id` 降序，返回卡片、私稿数量、`defaultVersionId` 和 `latestVersion`，有后页才给 `nextCursor` |

严格拒绝额外、重复、大小写变种、null、错误类型和身份选择参数。游标按实例、成员与用途认证，更换本站会话密钥后须从首页重查。查询在数据库只读快照里重验本地授权，共用 Web 作品查询和版本选择。仅投影本人所需字段，不读取创作者统计或初始化偏好，不进入通用工具分派、操作记录、幂等重放与通知处理。其余工具一律拒绝，包括标已读、首次查询会初始化标签的 `yaji_list_issue_labels`、下载票据、审批、创建、修改和发布。测试遍历全工具表，故意把其他工具标为只读并给 read scope，仍须拒绝。

## 配置、迁移与启动

1. 在独立空库或 M2 隔离副本上操作，先备份。准备专用 PostgreSQL、对象桶、`YAJI_SESSION_SECRET`、`YAJI_COOKIE_SECURE=true` 和[原 M2 身份配置](m2-identity.md#密钥和监听)。关闭样例导入 `YAJI_DEV_SEED=false`。用不同的浏览器主机名，三个内部监听分别直连 mTLS。公开域名使用独立 HTTPS 信任根，禁止把内部接口代理到公开路径。
2. oiam 使用迁移 010，启动时固定唯一委托资源，登记 `yaji-web` 及精确回调并给合成 UUID 授予 yaji 准入。`OIAM_DELEGATION_ORIGIN` 与 `YAJI_PUBLIC_ORIGIN` 逐字一致，无路径、默认端口、查询、片段或尾斜杠。雅集和 oiam 的内部证书分别为 `spiffe://oiam.local/yaji`、`spiffe://oiam.local/oiam`，须有双 EKU 和唯一 URI SAN。网关 `ai-cloud-yaji` 和认证后端 `ai-cloud-auth` 各自持独立证书，不能调用雅集内部接口。
3. 静态配置 `YAJI_DELEGATION_ENABLED=true` 和 `YAJI_GATEWAY_JWKS_FILE`。宿主进程填网关公钥文件路径，Compose 在 `YAJI_IDENTITY_DIR` 放 `gateway-jwks.json`，只读挂载到 `/run/yaji-identity/gateway-jwks.json`。网关独立生成签名私钥，雅集只接收 `{"keys":[…]}`，每项仅含 `kty=RSA, kid, alg=RS256, use=sig, n, e`。启用但文件无效会阻止启动。不要将网关私钥、委托签名私钥或认证后端证书私钥交给雅集。
4. 先部署两端接收方，再启用雅集、oiam 委托，最后给并蒂莲网关开启 `delegated_read` 和合成试点。禁止旧绑定兜底。凭据只在后端传递，禁用正文、认证头、Cookie、完整查询串、SQL 绑定值和追踪载荷采集。不给浏览器、模型、工具参数或用户容器传入凭据。

在仓库根运行，先按上文注入隔离测试配置。`yajid` 启动自动迁移，`0041` 只新增两张表、索引和成员撤销触发器。以下最后一条在另一终端执行。

```sh
export YAJI_DELEGATION_ENABLED=true
export YAJI_GATEWAY_JWKS_FILE="$PWD/identity/gateway-jwks.json"
(cd backend && go run ./cmd/yaji-admin migrate-plan)
(cd backend && go run ./cmd/yajid)
(cd backend && go run ./cmd/yaji-admin migrate-status -require-current)
```

**容量**　当前网关每次查询和续页都单独兑换。默认 `YAJI_RATE_LIMIT_OAUTH_PER_MIN=60`，同一出口 IP 还与其他 OAuth 请求共用额度。试点扩容前核对网关及代理出口，按峰值和回查能力测算配额。保留入口限流。

**轮换**　网关先交付新旧两把公钥，使用不同 kid，重启雅集加载后再切签名。末次旧签名至少 10 分钟后移除旧键并重启。oiam 运行 `oiam-admin rotate-delegation`，旧公钥保留 10 分钟。雅集每次兑换从内部独立 JWKS 取键，未知 kid 拒绝。OIDC 使用独立发现和密钥，不能将其公钥或 TLS 证书当作任一 JWT 信任源。

## 关闭与回退

- 单人仅停内置访问时，在对应的 oiam 隔离环境执行 `oiam-admin revoke-delegation "$PLATFORM_UUID"`。确认禁用原因解除后才运行 `oiam-admin restore-delegation "$PLATFORM_UUID"`。两者均由 oiam 审计。核对在途断言、旧令牌和其他设备均失效，原网页与第三方授权仍能用。
- 全局停用先停网关并排空请求，关闭 oiam 委托申请，将雅集所有实例 `YAJI_DELEGATION_ENABLED=false` 后重启。关闭模式启动时持久撤销全部内置令牌，能力接口返回 403。用 `select count(*) from delegation_tokens where revoked_at is null and expires_at>now();` 核对为 0。保留去重表和 M2 撤销记录。重新开启前至少等末次断言超过最长接受窗口（60 秒加时钟余量），核对平台撤销、版本和事件积压。
- 回退功能可直接保留 0041 并关开关。若要回退二进制，停写并在独立实例恢复升级前配套的版本和快照，核对升级后新增数据，禁止直接降级原库。恢复 0041 先关闭委托，确认 app 连接本项目 `postgres:5432/yaji`，按[备份恢复流程](backup-restore.md)使用 `restore.sh` 及 `restore-cutover.sh --schema head41`。恢复会撤本域和内置凭据，保留去重记录。重新登录并确认失效凭据未复活后再放行。

## 本机验收与复跑（2026-12-22）

**通过独立验收和三方合成联调。** 基线为雅集 `423ce1c`、oiam `5fe8d6e`、并蒂莲 `6f4c2879` 加各自当时的本地 M3 工作树，未发布。最终比对的 oiam `contracts/README.md` SHA-256 前 12 位为 `cabb311e9145`，`m3.json` 为 `5d17f68fab13`。后者与仓内测试副本逐字节相同。v2 强制使用 `mode=delegation`，平台会话必须为小写带连字符非零 UUID。oiam 内部再按会话反查并蒂莲。已按更新后的夹具重跑双 jti 的短值反例，未发现待兼容的雅集协议差异。

### 独立验收

仓库根可用 `make verify`、`make p4-release-verify`。隔离测试使用 Go 1.27.1、PostgreSQL 16 和 RustFS 1.0.7。准备 Node 24、可由 Node 解析的 `@modelcontextprotocol/sdk`（本次 1.32.2）、`playwright-core`、Chrome、Codex 和 Claude Code。依赖在隔离目录时把相应的 `node_modules` 放入 `NODE_PATH`。常规复跑可用仓库的一次性 Docker 栈。

```sh
python3 -B scripts/test-restore-preflight.py
cmp ../oiam/contracts/m3.json backend/internal/api/testdata/oiam-m3.json
YAJI_TEST_ISOLATION=1 YAJI_TEST_MCP_SDK=1 YAJI_TEST_CHROME=1 YAJI_TEST_CLI=1 make test-integration
```

本轮实际使用两个临时容器，数据库目录和对象目录挂在 tmpfs，随机回环端口及随机凭据。给专用空库和空桶注入 `YAJI_TEST_DATABASE_URL`、`YAJI_TEST_S3_ENDPOINT`、`YAJI_TEST_S3_BUCKET`、`YAJI_TEST_S3_ACCESS_KEY`、`YAJI_TEST_S3_SECRET_KEY`。**集成测试会清空测试表，严禁指定开发库或生产库。** 全量执行各包须串行。以下日志变量指向权限受限的临时文件，交接仅保存汇总。

```sh
export YAJI_TEST_MCP_SDK=1 YAJI_TEST_CHROME=1 YAJI_TEST_CLI=1 YAJI_ARCH_STRICT_ROUTES=1
mkdir -p tmp
TEST_LOG=$(mktemp "$PWD/tmp/m3-test.XXXXXXXX")
(cd backend && go test ./... -count=1 -v -p 1) >"$TEST_LOG" 2>&1
python3 scripts/p1-test-log-check.py "$TEST_LOG"
(cd backend && go test -race -count=1 -p 1 -run '^TestDelegation' ./internal/auth ./internal/api)
(cd backend && go test ./internal/db -run TestMigrate -count=1)
```

| 实测项目 | 结果 |
| --- | --- |
| `make verify`、后续 `go vet ./...`、`go build ./...`、严格架构检查、`make p4-release-verify`、`bash -n scripts/restore.sh` | 通过。Web 类型检查、242 项测试及构建通过。Compose 渲染与脚本语法通过 |
| 全量 Go、Q-01 | 审查修复后 880 项顶层测试通过，0 跳过，含子项 1589 项，必跑 69 项全部通过 |
| M3 竞态检查 | 11 项通过。先用、并发首用、8 路同一兑换恰好一次成功、两个证明分别重放、重建授权服务和连接池后拒重、回查失败后拒重、错误实例、签名、过期、版本、会话上限与收短、撤销、封禁及降权 |
| 实际 MCP SDK 和真实数据库 | `initialize`、`notifications/initialized`、`ping`、`tools/list`、身份与空作品查询逐次回查。MCP 首用前用户数为 0，查询后 Web 会话、独立授权及通用操作记录为 0。再通过 Web 创建两份本人作品和另一作者私稿，验证隔离、固定版本、分页和跨成员游标拒绝 |
| 第三方及网页 | 真实 Chrome 同意、拒绝、固定版、切换与移动端回归通过。Codex CLI 0.173.0 与 Claude Code 2.1.318 各自完成独立授权。刷新、撤销、单设备退出、主体失效、乱序对账、匿名可用与受保护读取 503 通过 |
| 迁移和恢复 | 空库、旧版本升级、失败回滚及带有效会话和独立令牌的 0040 升级通过。对合成活跃令牌和证明记录，在事务中分别执行 `restore.sh` 的撤销 SQL 及 `restore-cutover.sh` 生成的 head41 SQL，核实旧令牌已撤销、证明记录仍在，随后回滚测试事务 |

独立 Go 测试用测试专用 CA 和 HTTPS/mTLS 对端模拟 OIDC、签发记录与授权状态。真实雅集处理兑换、数据库约束、工具执行和事件。首次全跑发现四个迁移断言仍期望 0040，已修正并补测。重复使用测试库时，另一次统计保留测试发现旧的 `uploads/running` 残留。最终全量使用新库及新桶通过，未改统计逻辑。

### 独立审查修复复验

- 真实 PostgreSQL 16 下，`TestDelegationClockSkew` 给应用端时间分别偏移 ±1.5 秒，验证长会话、短会话及已过期证明。保留迁移 0041 的原期限约束。
- `TestDelegationRevokedWhileReading` 在请求正文两段之间撤销委托。修复前返回 200，修复后返回 401，且只做一次 v2 使用回查。`TestDelegationVisibleDefaultVersion` 在新版受限、数据库指针尚未更新时验证 Web 和内置 MCP 一致返回可见的旧版 ID。两个用例均先复现失败，再修复并通过竞态测试。
- `python3 -B scripts/test-restore-preflight.py` 在两个 Compose 模板共跑 22 项预检，均符合预期。两份手册中的变更单样例均通过 `restore-cutover.sh` 的 head41 校验并生成撤销内置令牌的 SQL。未实际切流或恢复整卷。

### 三方联调

[联调脚本](../scripts/m3-joint.sh)需要同级 oiam 已构建的 M3 `bin/oiamd`、`bin/oiam-admin`、`scripts/m2-certs.sh`，并蒂莲 `backend/.venv` 和 `backend/tests/verify_yaji_joint.py`，以及本机 PostgreSQL 服务端工具、OpenSSL 和 rsync。脚本仅在雅集 `tmp` 下暂存所需源码、程序和临时证书。使用单独的 Unix socket 数据库，不接已有实例。跑完仅移除自身临时目录。

```sh
PATH="/opt/homebrew/opt/postgresql@14/bin:$PATH" bash scripts/m3-joint.sh
```

- 本机 PostgreSQL 14.17，三个隔离数据库，迁移 044、009、0041。5/5 通过，另有两条 pyasn1 弃用警告。本地密码、LDAP、UniGate 各执行一次聊天首用，本地密码另跑网页先用和并发首用。并蒂莲真实聊天后端和工具构造、实际网关、oiam 与雅集进行 HTTPS/mTLS 交互。首问先得到空列表，再写入合成作品，结果只含本人私稿，网页成员和平台会话一致。仅撤委托后网关 403、Web 正常，恢复后新查询成功。依赖停机查询 503，并蒂莲登录、聊天列表和分享查询可用。
- 另用一次性联调副本在本地密码路径执行 `oiam-admin rotate-delegation`，下一次查询成功。随后关闭、再开启雅集委托并分别重启服务。旧内置令牌全部撤销、证明记录仍在，原网页会话有效，关闭时网关 503，重新开启后新查询成功。这项附加演练未改同级仓库。
- 试验使用合成目录资料、模拟 LDAP 凭据核实、UniGate 身份声明与交接、进程内聊天连接及 Agent 替身。工具调用由测试直接驱动。三方脚本中对象存储仅模拟启动探测，网页用 HTTP 客户端走跳转。真实 Chrome 和 RustFS 在雅集独立测试中验证。

### 改动索引

以下 Go 路径相对 `backend/internal/`，其余路径相对仓库根。原有 `docs/m2-identity.md` 和其他本地 M2 材料保留。

| 范围 | 文件 |
| --- | --- |
| 认证与授权 | `platform/{client,delegation,proofs}.go`、`auth/{auth,oidc,events,delegation}.go`、`oauth/{oauth,delegation}.go`、`httpx/httpx.go`、`config/config.go`、`backend/cmd/yajid/main.go` |
| 只读执行 | `mcp/{handler,delegation}.go`、`api/{mcp_auth,mcp_backend,mcp_delegation,works_access,works_service}.go` |
| 数据与契约 | `backend/migrations/0041_delegation.sql`、`contracttest/testdata/{config_keys,migration_head,migrations}.golden`、`api/testdata/oiam-m3.json` |
| 测试与联调 | `platform/proofs_test.go`、`auth/delegation_test.go`、`db/{migrate,integration_migrate}_test.go`、`api/integration_test.go`、`api/integration_{platform,delegation,delegation_limits,delegation_peer}_test.go`、`scripts/agent-client-e2e/m3-read.cjs`、`scripts/m3-joint.sh`、`scripts/p1-{allowed-env-skips,required-tests}.txt` |
| 部署与恢复 | `.env.example`、`docker-compose.yml`、`scripts/restore.sh`、`scripts/test-restore-preflight.py`、`deploy/release/{docker-compose.yml,yaji.env.example,restore-cutover.sh,README.md}` |
| 交接 | `README.md`、`docs/{m3-delegation,api-contract,backup-restore,p4-contract-inventory}.md` |

### 后续验证

在试点代理和持久卷上联合复测三种登录、绑定同一主体和换号，加入真实模型选工具、用户容器隔离及代理日志脱敏检查。用组织 LDAP、UniGate 核对停用传播时延。演练静态网关新旧密钥切换、备份整卷恢复、故障期间事件补投和旧版数据回退，再决定是否扩大试点。本轮未做这些现场验证，未触及生产。
