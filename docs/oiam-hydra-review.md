# oiam 选型核验 · Ory Hydra 开源版

核验日期为 2026-12-21。适用对象是 Ory Hydra OSS v26.2.0 的源码及下列两个官方 Linux 发布包。配合[接入与生产回退方案](oiam-plan.md)阅读。

**备选方案**　经[纯 Go 协议库选型](oiam-go-oidc-selection.md)，当前主方案已选择内嵌 OIDC 库。以下仅适用于未来考虑独立部署 Hydra 时的复核。oiam 以 Go 独立实现，Hydra 仅作为 OIDC 服务进程。保留雅集原有 MCP 资源校验。首批验证无需采购企业版，生产采用前需验证维护和升级能力。给外部客户交付离线安装包有额外的分发义务，本记录不能作为整包零风险保证或合同法律意见。

## 协议和信任边界

| 需求 | 已核实的能力或限制 | 对 oiam、并蒂莲和雅集的影响 |
| --- | --- | --- |
| 三种账号登录后进入雅集 | 固定版包含 OIDC 授权码、PKCE 和自定义登录、同意接口 | 并蒂莲继续验证账号、LDAP、UniGate。oiam 在登录挑战中提交已核验的用户 UUID。对首批受信应用使用 public subject，保证雅集 OIDC 和委托看到相同的 iss 与 sub |
| 第一次访问也免弹窗 | 没有可复用的 Hydra 登录会话时强制 `prompt=none` 会返回 login_required。没有可复用同意时也可能失败 | 正常顶层授权码跳转，由 oiam 核验当前并蒂莲登录并自动完成第一方同意。仅允许预登记的雅集客户端、精确回调和必要权限。遇到账号冲突、会话失效或无准入权时停止自动进入 |
| 内置 MCP 后台调用 | Hydra 带 RFC 7523 处理器，但 Ory 官方说明该开源版本缺少 OAuth 资源指示器，其示例没有提供完整的 MCP 资源受众校验 | oiam 生成限用途用户断言，并蒂莲网关单独证明客户端身份。雅集兑换并签发只适用于本实例 `/mcp` 的短期令牌。用户断言、客户端断言和 Web ID Token 分开处理。第三方客户端仍需明确同意 |
| 单一设备退出、换号和禁用 | Hydra 删除登录会话不会直接撤销令牌。按 subject 删除时也不触发前后通道退出 | 平台撤销通过 oiam 自有持久事件与状态校验传播，明确关联并蒂莲会话、oiam 会话、Hydra 会话和雅集授权族。不得以 Hydra 退出成功代替跨端验收 |

源码依据为 [Hydra 注册的协议处理器](https://github.com/ory/hydra/blob/v26.2.0/fositex/config.go#L52-L70)、[首次登录判断](https://github.com/ory/hydra/blob/v26.2.0/consent/strategy_default.go#L210-L215)、[登录会话撤销语义](https://github.com/ory/hydra/blob/v26.2.0/consent/handler.go#L255-L267)、[Ory 开源版 MCP 指南](https://www.ory.com/docs/guides/mcp/hydra-oauth-oss)和 [RFC 7523](https://www.rfc-editor.org/rfc/rfc7523.html)。

## 商用与闭源

[该版本 LICENSE](https://github.com/ory/hydra/blob/v26.2.0/LICENSE) 为 Apache-2.0。依据[许可正文第 2–4、6–9 条](https://www.apache.org/licenses/LICENSE-2.0)，允许商用、部署、修改与有条件的再分发。接口集成不要求公开独立业务代码。保留版权和适用声明，说明修改过的文件。商标使用限于合理的来源说明或另行获得的许可，避免将 oiam 描述为 Ory 官方产品。专利授权有范围和终止条件，许可无不侵权担保。

[Ory 服务条款第 1.2、2.2 节](https://www.ory.com/legal/tos)区分开源和专有组件。采用公开 OSS 源码或经核对的公开发行包。Ory Enterprise License、托管服务、订阅渠道的软件及其他专有组件逐项核对协议，不纳入此次判断。

| 使用方式 | 落地判断 |
| --- | --- |
| 同一组织内部系统、服务器留在本组织 | 允许商业生产使用。仅供组织内部运行，不因 Apache-2.0 或 MPL-2.0 公开业务源码。建议保留依赖记录和许可文本 |
| 自营服务仅经网络提供给外部用户 | 单纯使用服务端功能通常不构成向用户分发服务端副本。另行交付给用户的 SDK、客户端、下载包按实际内容复核 |
| 给客户、合作方或其他独立组织交付二进制、镜像、虚拟机或离线包 | 视为分发场景处理。即使只部署在客户内网，也要处理各组件的分发义务。单独部署或另一个仓库并不能免除随包分发义务 |
| 采购要求所有组件均为宽松许可或拒绝提供任何第三方源码 | 当前官方二进制包含 MPL-2.0，不能标注为纯宽松许可包。若要求严格，优先对接客户已有且符合契约的 OIDC 提供方，并对新组件另行核验 |

[MPL-2.0 第 3 节](https://www.mozilla.org/en-US/MPL/2.0/)和[Mozilla 官方 FAQ](https://www.mozilla.org/en-US/MPL/2.0/FAQ/)说明了文件级义务。向外分发可执行形式时，须告知接收方如何取得 MPL 覆盖的对应源码，包含对覆盖文件的修改，保留其许可、声明及接收方权利。建议离线包直接附上匹配版本的源码和说明。独立编写、未包含这些受保护代码的 oiam、并蒂莲、雅集文件可以继续闭源。

## 生产维护成本

Ory 的[开源发布和安全维护政策](https://www.ory.com/blog/doubling-down-on-open-source-release-cadence)允许生产使用开源版，修复随开源版本提供，缺少合同约定的补丁时限。其连续安全补丁订阅 CSL 为付费可选项。建议在平台团队中明确维护负责人，确认上线后允许的修复时间和升级窗口。若客户要求固定补丁时限，先确认自维护能力或取得匹配的支持条款，费用和分发权单独评估。核验版本用于确定证据范围，上线选版时再复核当前维护状态。

## 已核验的构建证据

从 [Hydra v26.2.0 发布页](https://github.com/ory/hydra/releases/tag/v26.2.0) 获取公开 Linux 压缩包、checksums.txt 和两个 CycloneDX 清单。逐包对照上游 SHA-256，并用 `go version -m` 读取内嵌构建信息，没有执行下载的程序。两个文件的构建提交均为 `0b84568fffccf151dc5e6c7955fdfb738555bf4b`。校验值与同一发布渠道相符，未另行验证发布者签名。

| 文件 | 架构 | SHA-256 |
| --- | --- | --- |
| `hydra_26.2.0-linux_64bit.tar.gz` | amd64 | `88f5112cfa594968592eb4bbba9a0b0274790f4fec909ee5874ae080506cf890` |
| `hydra_26.2.0-linux_arm64.tar.gz` | arm64 | `4a66a98473030c13cbcc0650ecc7b99a6bc3654b57ca34daac2945013add8616` |

两种架构各有 180 个 Go 依赖模块，构建清单一致。见[模块核对明细](oiam-hydra-v26.2.0-modules.csv)。表中将上游自动识别的许可和本次直接核验区分开，空白表示未逐项读到许可原文。检查到以下情况。

- 两个程序都实际链接了 [go-sql-driver/mysql v1.9.3](https://github.com/go-sql-driver/mysql/blob/v1.9.3/LICENSE)、[go-cleanhttp v0.5.2](https://github.com/hashicorp/go-cleanhttp/blob/v0.5.2/LICENSE) 和 [go-retryablehttp v0.7.8](https://github.com/hashicorp/go-retryablehttp/blob/v0.7.8/LICENSE)。三者对应版本的许可原文均为 MPL-2.0。运行时选择 PostgreSQL 不会从现成程序中删除 MySQL 驱动。
- 官方 `hydra_26.2.0_linux_arm64_v8.0.bom.json` 元数据将 GOARCH 写为 amd64。实际 arm64 程序为 arm64。分架构验收请以实际构建为准。官方 checksums.txt 未列本次两个 SBOM 文件。
- [go.mod](https://github.com/ory/hydra/blob/v26.2.0/go.mod) 中两个本地替换指向 `./internal/httpclient` 和 `./oryx`，不能只按模块名和版本判断许可。前者的生成代码在清单中未标许可，按发行源码进一步核对生成来源及声明。后者根目录采用 Apache-2.0，reqlog 子目录有独立 MIT 声明。
- 上游清单另有两项空白，已核实 [hyrumtoken](https://github.com/ssoready/hyrumtoken/blob/v1.0.0/LICENSE) 和 [murmur3](https://github.com/twmb/murmur3/blob/v1.1.8/LICENSE) 的许可。清单将 go-digest 标为 CC-BY-SA-4.0，[上游说明](https://github.com/opencontainers/go-digest/tree/v1.0.0#copyright-and-license)区分了 Apache-2.0 代码及另行许可的文档，复制文档时按 LICENSE.docs 复核。

## 上线与对外交付前的检查

1. 内部验证应覆盖无历史 Hydra 会话首次跳转、相同平台用户三种登录、跨账号切换、MCP 先于 Web 开户、撤销、断网运行与恢复。确认支持的 CPU 架构、升级责任人、可接受的补丁时效和回退路径。
2. 固定实际使用的 OSS 源码提交、构建参数、目标架构和最终镜像摘要。对最终 oiam 和 Hydra 镜像补查 Go 静态依赖、基础镜像和系统软件包，复核标注缺失或冲突项。每次换版本或切换发行渠道均重新判断。
3. 对外安装包增加第三方归属清单、许可全文、适用 NOTICE、修改说明、MPL 覆盖的准确源文件及获取说明。确认交付合同对第三方源码和再分发权利有相应保留，客户内网能离线读取这些材料。
4. 本次不覆盖尚未构建的镜像和 oiam 自身依赖、所有 180 个模块的逐文件法律审查、客户合同及真实生产联调。涉及再分发保证、特殊采购限制或专利赔偿时，由法务依据最终包与合同复核。
