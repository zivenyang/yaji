# oiam 的纯 Go OIDC 服务端选型与工作量

2026-12-21 · 技术评审 · 配套[接入与生产回退方案](oiam-plan.md)和[编译依赖明细](oiam-go-oidc-modules.csv)

## 结论

**oiam 已选定 [ZITADEL/oidc v3.55.1](https://github.com/zitadel/oidc/tree/v3.55.1) 的 `pkg/op`。** 雅集使用 `coreos/go-oidc/v3` v3.22.0 作为依赖方。只引入独立的 Go 协议库，平台身份和会话由 oiam 管理，无需采购或部署完整 ZITADEL 平台。

决策优先考虑长期维护、稳定版本线以及团队接手成本。上游[支持政策](https://github.com/zitadel/oidc/blob/v3.55.1/SECURITY.md)明确支持 v3。相较 luikyv，预计网页服务端多投入 3–4 人日，主要用于存储、客户端及授权请求适配。保留其他方案的对比和[Hydra 历史核验](oiam-hydra-review.md)，首版只维护一个服务端实现。

并蒂莲沿用已有三种登录和账号绑定。雅集继续用自己的 OAuth 服务签发限定本实例 MCP 的短时令牌，平台网页登录和后台用户委托分别验证。

## 服务端选型对比

| 固定版本和实际导入点 | 主许可 | 基础构建 / 加 PostgreSQL 的 Go 模块数 | 工程判断 |
| --- | --- | --- | --- |
| [zitadel/oidc v3.55.1](https://github.com/zitadel/oidc/tree/v3.55.1) · `pkg/op` | Apache-2.0，附 NOTICE | 18 / 23 | 上游明确维护 3.x。存储接口更广，包含令牌、用户信息、客户端、密钥等，需补 Client 和 AuthRequest 适配。采用 NewProvider，逐项限定授权端点与发现文档 |
| [luikyv/go-oidc v0.25.0](https://github.com/luikyv/go-oidc/tree/v0.25.0) · `pkg/provider` | MIT | 3 / 9 | 认证策略可以暂停和恢复授权流程，适合回并蒂莲复用已有登录。可明确限制 code 和 S256。需自建持久化，0.x 更新要做兼容验证 |
| [libraz/go-oidc-provider v1.5.0](https://github.com/libraz/go-oidc-provider/tree/v1.5.0) · `op` | Apache-2.0，附 NOTICE | 23 / 29 | 具备第一方客户端配置和独立 SQL 适配器，附带更多登录、交互和表结构约定。需先跑通外部登录转接。上游标注独立维护，ID-JAG 尚为实验能力 |
| [ory/fosite v0.49.0](https://github.com/ory/fosite/tree/v0.49.0) · `compose` | Apache-2.0 | 53 / 58 | 适合自行组合协议处理器。页面、路由、发现、会话和存储需要更多组装。本次构建实际含两个 HashiCorp MPL-2.0 模块。独立发布版本与 Hydra 仓库内的 Fosite 分开评估 |

[CoreOS go-oidc](https://github.com/coreos/go-oidc/tree/v3.22.0) 是依赖方工具，适合雅集做发现与验证。单独使用 OAuth2 客户端、JOSE 或 JWT 库也无法覆盖 OIDC 服务端职责。认证记录应按具体实现、配置和版本解释，不能沿用上游认证声称 oiam 整体已认证。

### 编译证据和许可边界

在临时 Go 模块中以 Go 1.27.1 对每个候选各建两份最小程序，第一份只导入表中服务端包，第二份加入 pgx/v5/stdlib v5.11.0。libraz 第二份另引入 `op/storeadapter/sql` v1.5.0。第二组使用 JOSE v4 的候选统一选用 v4.1.9，Fosite 仍使用其依赖的 v3。两组分别用 `CGO_ENABLED=0` 编译 Linux amd64 和 arm64，共 16 次构建均成功。

计数取 `go version -m` 的不同 dep 模块，包含服务端库自身，排除临时 main 与 Go 标准库。每个组合的两个架构模块集合一致。空白导入用于统一衡量基础依赖，无法推断实际应用的二进制大小、延迟或维护质量。没有启动 Linux 产物或连接真实数据库。

已核对 ZITADEL 加 PostgreSQL 最小构建中 23 个模块的固定版本根许可。按主要文本分类，8 项 MIT、8 项 Apache-2.0、6 项 BSD-3-Clause、1 项 Unlicense。交付时保留 ZITADEL 的 [LICENSE](https://github.com/zitadel/oidc/blob/v3.55.1/LICENSE) 和 [NOTICE](https://github.com/zitadel/oidc/blob/v3.55.1/NOTICE)，并按清单处理其他模块的附加声明。这次核对不覆盖最终镜像、所有源码文件或商业合同。

## ZITADEL 与雅集客户端的协议互通验证

本机使用 Go 1.27.1、`CGO_ENABLED=0` 和临时 TLS 回环服务。服务端为 ZITADEL v3.55.1 的 `op.NewProvider`，采用上游示例的内存存储及合成账号。客户端为 CoreOS v3.22.0，配合 x/oauth2 v0.38.0 和 go-jose v4.1.9。仅以单次正常流程验证协议兼容。

| 验证环节 | 实测结果 |
| --- | --- |
| 登录转接 | 通过。发现服务端配置、创建授权请求、模拟用户完成登录、恢复 oiam 回调，核对雅集回调和 state |
| 授权码 | 通过。以 HTTP Basic 和 PKCE S256 完成换码，本次仅申请 openid，未收到 refresh token |
| 身份校验 | 通过。CoreOS 从 JWKS 验签并校验签发者、受众及有效期。测试额外比对了 sub、nonce 和自定义 platform_sid |

**联调发现**　最初的临时适配器只追加 `platform_sid`，导致 `sub` 与预期 UUID 不匹配。该版本的 [SetUserInfo](https://github.com/zitadel/oidc/blob/v3.55.1/pkg/oidc/token.go#L158) 会用回调提供的 Subject 更新令牌。在 `SetUserinfoFromRequest` 中先将 Subject 显式设为已核验的请求主体，再追加会话标识，复测通过。此项应写入正式回归测试。

尚未验证真实并蒂莲登录、浏览器 Cookie、PostgreSQL 并发、密钥轮换、退出事件、MCP 委托或完整 OpenID 一致性。示例存储与凭据仅供临时测试，生产使用自有适配器。此前 luikyv 的独立模拟流程也通过，仅保留为历史对照。

## 自己封装的范围

推荐让协议库处理发现、授权请求解析、准入后的协议响应、PKCE、授权码流程、令牌格式、签名与 JWKS。只在 `internal/oidcop` 中引用上游类型，不把它们当作跨服务接口或稳定数据库格式。域名和平台主体长期不变，替换协议库时不重建业务用户。

1. **接入已有身份。** 使用 `op.NewProvider`、固定 issuer 和预注册 `yaji-web`。在 `CreateAuthRequest` 中明确要求授权码模式、S256 和非空挑战值、state、nonce 以及精确回调。通过 `Client.LoginURL` 关联并蒂莲登录，确认主体后转回 `op.AuthCallbackURL`，由协议库返回雅集。检查发现文档和实际放行的端点与授权类型保持一致。
2. **持久化与声明。** 适配 [op.Storage](https://github.com/zitadel/oidc/blob/v3.55.1/pkg/op/storage.go) 的 23 个必需方法，以及 `op.Client`、`op.AuthRequest` 和签名密钥。通过 `op.CanSetUserinfoFromRequest` 扩展 ID Token。授权码按摘要索引，校验通过后原子完成消费和签发状态更新，不能只依赖事后删除请求。未启用的可选授权接口不挂载。
3. **会话与签名。** 分开应用准入、主体状态、平台会话和雅集操作权限。真实登录时间来自并蒂莲。采用独立的 OIDC 与委托密钥，轮换期间保留必要的旧公钥。持久化退出、停用和重置事件，丢失通知时做状态复核。
4. **MCP 继续独立。** 通过已有网关认证当前互动用户，oiam 只签发限时委托，雅集按原规则兑换并限制到本实例 /mcp。内置委托无需先打开网页。不要因为库支持其他授权模式就扩大首版协议范围。第三方 CLI 保留雅集 OAuth 同意和 PKCE。
5. **部署。** oiam 只有一套服务及自有数据库，迁移与应用同仓。开发、验收和生产分离 issuer 和密钥。发布前验证断网、事件积压恢复、回退和跨端账号一致性。

## 工作量估计

以下为一位熟悉 Go、PostgreSQL 和 OIDC 的工程师的有效人日，按现有系统可复用、单平台签发者、一个预注册的网页客户端估计。按独立任务估计工程投入，不含审批排期、现场等待、正式认证、迁移生产用户目录或大量第三方接入。原型已包含在同一路线的灰度估算里。

| 方案 | 仅网页原型 | 仅网页服务端达到可灰度 | 主要工作 |
| --- | --- | --- | --- |
| luikyv 封装 | 1–2 | 8–14 | 自定义策略、持久化、签名管理、会话关联、端点配置与测试 |
| ZITADEL 封装 | 2–4 | 11–18 | 较多强制接口与授权配置适配，测试对外声明与实际行为 |
| libraz 封装 | 2–4 | 9–16 | 利用 SQL 适配器，验证外部登录接入、会话和迁移边界 |
| Fosite 组装 | 3–6 | 15–25 | 更多协议端点、授权流程、存储和一致性验证 |
| 只基于 net/http、JOSE、pgx 自建有限 OIDC 服务端 | 4–7 | 25–45 | 自行维护协议状态机、回调、错误响应、密钥、退出及跨客户端兼容。后续标准变更和安全维护另计 |

ZITADEL 网页服务端的 11–18 人日包括登录转接与客户端配置 2–3 人日、存储和请求接口及并发控制 4–6 人日、会话与密钥管理 2–4 人日、服务端测试与发布演练 3–5 人日。

| 按已选方案交付 | 增量人日 | 累计人日 |
| --- | --- | --- |
| oiam 网页身份服务端 | 11–18 | 11–18 |
| 并蒂莲兼容登录会话、账号状态和退出事件，雅集空库开户及 Web 和 CLI 登录接入 | 6–10 | 17–28 |
| oiam 用户委托、雅集换票、并蒂莲网关及只读工具限制 | 4–7 | 21–35 |
| 写入确认与授权约束、跨服务撤销联调、离线交付与并蒂莲版本回退演练 | 6–10 | **27–45** |

第一轮原型计入上述投入。用真实 PostgreSQL 验证并发下同一次授权只能成功兑换一次，使用并蒂莲测试会话和浏览器完成中转，确认切号不会沿用旧主体，重启后仍能保留正确的事务和撤销状态。
