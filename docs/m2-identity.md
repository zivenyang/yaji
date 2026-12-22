# 雅集 M2 平台身份和独立验收

适用于 RC10 之后的迁移 `0040_platform.sql`。跨服务字段和错误语义以同级 oiam 仓库的 `contracts/README.md` 为准。M2 保留雅集官方 MCP 和 OAuth Server。并蒂莲内置网关的 RFC 7523 兑换留在 M3。

## 成员和权限

并蒂莲处理密码、LDAP、UniGate 及账号绑定。oiam 负责认证、平台会话及应用准入。雅集以 `users(issuer,subject)` 唯一约束定位成员，subject 为并蒂莲已解析的小写非零 UUID。事务内插入冲突后读回原成员。姓名、用户名、邮箱都不作为映射依据。

- 业务关系继续引用 `users.id`。新成员默认 `member`。固定作者标识为 `u` 加 20 个随机小写十六进制字符，满足制品注册规则。公开作者页及包名不含平台 UUID。仅请求 `openid`，不依赖上游资料。个人资料可用 Cookie 和 CSRF 通过 `PATCH /api/me/profile` 修改本站显示名，长度 1–40 个字符。
- 角色、封禁、审批、作品可见性与审计继续由本站控制。登录不会改写这些字段。平台停用对最后一名管理员同样生效。本地管理员保护只约束雅集内的成员管理动作。
- 升级删除密码列及旧身份映射，撤销已有凭据和票据。历史作者保留在不可登录的 `urn:yaji:retired` 命名空间，不能按姓名认领。示例作者位于 `urn:yaji:sample`，不签发登录凭据。先备份，优先使用新库。请勿在旧 seed 库重复导入同名样例。

## 对接清单

| 责任方 | 配置与动作 |
| --- | --- |
| 并蒂莲 | 设置雅集真实 HTTPS origin。点击站内业务链接时导航到该 origin 加 `/api/auth/oidc/start?return_to=` 和编码后的原路径、查询及片段。即使本站已有 Cookie 也走此入口。直接打开公开页面仍可匿名浏览。 |
| oiam | 在固定 HTTPS issuer 注册 `application_id=yaji`、`client_id=yaji-web`，回调逐字匹配 `<主站 origin>/api/auth/oidc/callback`，按试点 UUID 授予准入。使用 `code`、`openid`、`client_secret_basic`、PKCE S256、RS256。回调和事件目的地址分开配置。 |
| 雅集 | 设置 `YAJI_PUBLIC_ORIGIN`、`YAJI_OIAM_ISSUER`、`YAJI_OIAM_INTERNAL_ORIGIN`，均为无尾斜杠的 HTTPS origin。容器部署使用独立可解析的地址。开发 Compose 主站用 `YAJI_DOCKER_PUBLIC_ORIGIN`，发行包用 `YAJI_PUBLIC_ORIGIN`。 |
| 网络与证书 | 雅集、并蒂莲、oiam、预览各用不同主机名。主站和预览上游仅回环监听，HTTPS 由部署代理终止。所有代理日志禁止记录查询串、认证头、凭据和正文。内部端点只经独立网络直连，不挂在公开反向代理。主机时钟差控制在 2 秒内。 |

示例固定版入口为 `/api/auth/oidc/start?return_to=%2Fworks%2Fwk_example%3Fversion%3Dver_example`。站外地址、路径穿越、反斜杠、控制字符、API 和授权路径不能作为业务目标。外层 OAuth 仅通过雅集已验证的授权入口保存原请求。平台与本站主体不一致时，保留原账号并展示切换确认。确认需同源、浏览器事务和原会话一致，且再次核验平台。取消返回首页，不展示新账号数据。

### 密钥和监听

`YAJI_COOKIE_SECURE=true` 为启动前提。开发进程从 backend 目录运行，按 `.env.example` 设置下表中的文件路径。容器把包外的 `YAJI_IDENTITY_DIR` 只读挂载到 `/run/yaji-identity`，发行时建议指定绝对路径。仅授予服务用户读取所需文件的权限。

| 宿主机进程变量 | 挂载文件 | 用途 |
| --- | --- | --- |
| `YAJI_OIAM_SECRET_FILE` | `client-secret` | 静态客户端密钥 |
| `YAJI_OIAM_PUBLIC_CA_FILE` | `public-ca.pem` | 可选的 Discovery、JWKS、换票私有 HTTPS 根。容器变量为 `YAJI_DOCKER_OIAM_PUBLIC_CA_FILE=/run/yaji-identity/public-ca.pem` |
| `YAJI_INTERNAL_CA_FILE` | `ca.pem` | 每环境及实例专用内部信任根 |
| `YAJI_INTERNAL_CERT_FILE`、`YAJI_INTERNAL_KEY_FILE` | `yaji.pem`、`yaji.key` | 双用途 clientAuth 和 serverAuth，包含目标 DNS 或 IP SAN，以及唯一 URI SAN `spiffe://oiam.local/yaji`。对端唯一 URI 为 `spiffe://oiam.local/oiam` |

宿主机独立监听 `YAJI_INTERNAL_ADDR=127.0.0.1:18445`。Compose 映射回环 `YAJI_INTERNAL_PORT` 到容器 8445。oiam 发送至此监听上的 `POST /internal/v1/identity-events`。雅集从内部 origin 请求 `POST /internal/v1/access-status`。使用 TLS 1.3、双向证书、16 KiB 单一 JSON 对象、唯一字段和 `X-Request-ID`。外部代理不得终止这段 mTLS。容器内的 127.0.0.1 指向容器自身。

## 会话、撤销与降级

1. 服务端 `oidc_transactions` 保存 state 与浏览器随机值摘要、nonce、verifier 和目标。事务 10 分钟，切换确认 2 分钟，绑定 `__Host-yaji_flow`，原子一次性消费。换码后验签、issuer、audience、azp、时间、nonce、UUID、platform_sid 和两个正版本。通过回查才签发独立 Secure、HttpOnly、SameSite=Lax 会话，保留 CSRF。浏览器不接收平台令牌。
2. Web 以 `mode=session` 回查，凭据通过成员 ID 关联 issuer 和 subject，保存 platform_sid、subject_version、policy_version。有效期取本地 TTL 与平台期限较早值，此后只能缩短。所有认证请求实时回查，未启用 60 秒状态缓存。平台拒绝、过期、版本不符时旧授权不可用，故障时受保护操作停止，登录可重新发起。匿名公开内容不依赖回查。本站退出仅撤销当前本站会话。
3. 独立客户端在原授权页逐次同意或拒绝。外层 state、S256 挑战、资源和 scope 与 OIDC 独立。授权码兑换、刷新和使用凭据以 `mode=subject` 携带授权版本回查，不携带会话字段。单设备退出不撤销独立 OAuth。MCP 只接受绑定 `<origin>/mcp` 的雅集令牌。签发、使用私有传输票据和上传授权仍需验证凭据。公开作品的匿名能力链接继续遵守作品与版本的实时可见性规则。
4. 事件按 ID 与原报文摘要持久去重。同 ID 内容冲突返回 409 并告警。会话撤销永久记入 `revoked_platform_sessions`，只影响对应引用。主体停用、删除、密码变化或重新启用按版本撤销历史凭据，包含独立 OAuth 族。旧快照返回 stale。版本冲突或跳版时 `platform_subjects.reconcile` 阻断访问，后台每 15 秒回查。未取得有效权威状态时保持阻断。已删除 UUID 不再开户。监控对账积压、事件冲突与平台 503。

## 重建和恢复

本机独立测试不依赖另两个项目的工作树或服务。测试命令使用随机端口、网络、专用 PostgreSQL 和 RustFS，结束时只释放自身资源。常驻开发环境使用不同项目名和空卷，先核对端口、卷标签和数据库目标。请勿把容器内数据库地址指向其他项目。示例中的端口需确认空闲。

```sh
# 先在独立配置文件中填写上表中的平台配置与专用数据库、对象存储秘密
export COMPOSE_PROJECT_NAME=yaji-m2-local
export YAJI_POSTGRES_PORT=55442 YAJI_RUSTFS_PORT=59100 YAJI_RUSTFS_CONSOLE_PORT=59101
export YAJI_WEB_PORT=18180 YAJI_APP_DEBUG_PORT=18188 YAJI_PREVIEW_PORT=18181
export YAJI_INTERNAL_PORT=18445
YAJI_DATABASE_URL= docker compose --env-file .env --profile stack up -d --build
```

开发 Compose 的 TLS 代理需指向实际 `YAJI_WEB_PORT`。示例 origin `https://yaji.localhost:18481` 与契约参考端口 18081 不同，避免和默认预览映射冲突。三方必须登记同一个实际地址。编译后直接运行可改用 `make dev`，此时 `YAJI_DATABASE_URL` 和 `YAJI_S3_ENDPOINT` 需指向上述专用宿主端口。

### 管理员初始化或恢复

确认指定 UUID 是已知的试点用户，issuer 与环境配置逐字相同。两种部署按需选用一条命令。命令只授予本站角色，写入 operations 和 audit。实际登录仍需平台准入、有效会话和本地未封禁。首位登录者没有管理权限。

```sh
# 宿主进程，从仓库根执行，先设置正确的测试数据库环境
(cd backend && go run ./cmd/yaji-admin bootstrap -issuer "$YAJI_OIAM_ISSUER" -subject "$PLATFORM_UUID")
# 离线包目录
bash admin-init.sh --env yaji.env --issuer "$YAJI_OIAM_ISSUER" --subject "$PLATFORM_UUID"
```

### 离线安装与恢复核对

按[离线包说明](offline-release.md)校验外层 SHA、镜像清单和包内文件，预载镜像。首次安装运行 `install.sh` 和 `verify-install.sh`。备份包含私有作品、用户、授权和审计信息，限制访问并独立保管身份密钥。

在全新项目和空卷使用同版 `restore.sh`。0040 恢复会在服务启动前清理在途登录、撤销历史会话、OAuth 授权码、令牌与票据。待投递通知可能在启动后入库，恢复脚本在启动前精确核对通知数。随后核验对象与治理记录，核对 oiam 的版本、撤销和未投递事件，执行 `restore-cutover.sh --schema head40` 的预演及受控撤销。不得将旧镜像直接接入 0040 库。需要回退时使用升级前独立备份和兼容版本。

用恢复实例重新登录生成专用的 0600 Netscape Cookie 文件，仅供本次测试。运行[授权核对](backup-restore.md#32-阶段-2治理对账撤销后的授权正负控)，指定恢复目标 HTTPS origin、私有作品 ID 和真实业务成员 ID。核对作者 200、匿名 404、退出后原 Cookie 401。禁止使用原环境 Cookie 或向数据库插入会话。

## 独立验收

```sh
make verify
make verify-architecture
make p4-release-verify
# Node 可解析 playwright-core，已安装 Chrome、Claude Code 和 Codex CLI
YAJI_TEST_ISOLATION=1 YAJI_TEST_CHROME=1 YAJI_TEST_CLI=1 make test-integration
```

`TestPlatformLifecycle` 和 `TestPlatformValidation` 覆盖并发建档、同名隔离、多设备、撤销乱序与对账、签名声明、浏览器绑定和重放。`TestPlatformBrowser` 覆盖真实登录交互、固定版本、切换、OAuth 同意及拒绝，并跑 RC8、RC9、RC10 的桌面和手机视口。`TestPlatformClients` 在隔离客户端目录中使用 Codex 动态注册及 Claude Code 显式预注册的回调和客户端 ID，检查两个独立的 MCP 授权。测试 issuer 只编译进测试二进制，使用临时 CA、签名令牌和独立 mTLS。

运行中实例的 `make smoke` 要求 `YAJI_SMOKE_BASE_URL`、`YAJI_SMOKE_ALLOWED_ORIGINS`、`YAJI_SMOKE_EXPECT_INSTANCE_ID` 和 `YAJI_SMOKE_{OWNER,OTHER,ADMIN}_SESSION_FILE` 三份专用会话。私有 HTTPS 根可设 `YAJI_SMOKE_CA_FILE`。Docker 冒烟另需项目名、外层实例 ID、独立预览地址及验收成员自己的作品。`scripts/agent-e2e-prepare.sh` 使用 `YAJI_OIAM_ISSUER`、`YAJI_AGENT_OWNER_SUBJECT` 和 `YAJI_AGENT_APPROVER_SUBJECT` 建立专用夹具，不能使用展示样例代替测试账户。

独立验收模拟并蒂莲已解析的主体和会话。三服务本地联调另外验证了并蒂莲实际登录、完成码交接、三方证书与策略以及真实事件投递。并蒂莲当前的链接包装器仅覆盖首页及作品详情并保留查询参数。私稿、个人空间、话题及带片段链接需来源端也使用 start 入口。旧 GA、P1–P4 的独立密码脚本和历史现场证据不作为 M2 通过依据。

### 断公网现场验收

`make intranet-acceptance` 是另一个需要现场拓扑的检查。其 `YAJI_ACCEPTANCE_SSO` 指向现场提供的可执行测试适配器，参数依次为阶段、隔离项目名、测试会话目录。`login` 阶段把测试 issuer 和 HTTPS 代理接入项目的 internal 网络，代理 `yaji.intranet.test` 到 frontend，代理 `app-badca.intranet.test` 到独立 Git CA 负例服务。经正常 OIDC 流程生成 `owner.cookies`、`admin.cookies`、`other.cookies`、`other-device.cookies`、`badca.cookies`。其中 other 两个设备共用同一平台主体。`restore` 阶段在独立恢复网络重新登录并替换 owner 会话。`down` 阶段释放相应测试设施。使用环境专用 `YAJI_ADMIN_SUBJECT`、oiam 配置和身份目录，公开 TLS 根为 `public-ca.pem`。此现场检查没有在 M2 独立验收中执行。

## 本机验收结果（2026-12-22）

| 检查 | 结果 |
| --- | --- |
| `make verify`、`make verify-architecture`、`make p4-release-verify` | 通过。Web 类型检查、242 项测试、生产构建通过 |
| PostgreSQL 16、RustFS、隔离 OIDC 与 mTLS | 866 项顶层 Go 测试通过，零跳过，必跑清单通过 |
| 真实 Chrome | 匿名、自动登录、固定版本、切换和取消、同意与拒绝、换票及 MCP initialize 通过。RC8、RC9、RC10 在桌面和手机视口通过。一次 RC9 返回列表清空搜索时键盘焦点变化，改用提交按钮后全量复跑通过 |
| 真实 CLI | Claude Code 2.1.318 和 Codex CLI 0.173.0 两个独立客户端各完成一次 OAuth，未请求模型推理 |
| 本地 arm64 发行包 `m2-local-1797900762` | 4 个镜像，包校验通过。由 RC10 合并基线上的未提交工作树构建，仅用于本机验证。安装和恢复后检查各 19/19 |
| 数据与权限 | 32 个作品、34 个版本、117 行 blobs、129 个对象完整性核验通过。备份后无治理变更，head40 撤销事务通过。旧会话 401，重新登录成员 ID 一致，私有作品本人 200、匿名 404，退出后 401。独立 HTTP/OAuth/MCP 冒烟 53/53 |

本机使用预载镜像及临时 HTTPS 代理。未发布标签、切换真实流量或触碰其他两个项目的运行环境。完整模型任务和组织身份源仍需现场验证。

## 三服务本地联调（2026-12-22）

雅集 `423ce1c`、oiam `5fe8d6e` 和并蒂莲 `6f4c2879` 通过空库建档、并发首次登录、同显示名隔离、固定版本、换号、管理员初始化及平台停用检查。验证了两跳撤销、依赖故障时的 503 和恢复补投。第三方 MCP 授权仍需独立同意，单设备退出保留授权，主体停用后旧访问与刷新凭据失效。

本轮使用 PostgreSQL 14、临时 RustFS、真实 Chrome 和并蒂莲本地模拟上游。联调记录见 oiam 仓库 `docs/verification/m2-joint-20261222/README.md`，浏览器复跑入口为 `scripts/m2-joint.mjs`。
