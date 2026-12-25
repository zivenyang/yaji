# 雅集 yaji

**[M5 多受信客户端接入与验收](docs/m5-identity.md)**　迁移 0045。集中和双边可独立登记多个客户端，仅授权本人身份和作品列表。新装留空 `YAJI_M5_FILE` 即可独立运行。管理员可用 `yaji-admin clients` 和 `yaji-admin m5-status` 区分授权类型、查看密钥和对账状态。

**[M4 受控写入交接](docs/m4-identity.md)**　0044 支持集中与双边两种写入登记，默认全部关闭。受控步骤限私稿、社区、私有发版和独立确认的整件公开。需要审批时仍由雅集审批人裁决。

**架构规划**　[独立部署、身份绑定与多客户端授权](docs/architecture/identity-and-delegation.md)说明本地账号、企业 OIDC、并蒂莲直连与可选 oiam 的目标设计。独立安装见 [M3.5 安装与验收](docs/m3.5-identity.md)，多客户端委托见 [M5 联合验收](docs/m5-identity.md#三仓联合验收)。新装可只启用本地账号。

**M3 内置只读委托**　由并蒂莲当前登录直接查询本人作品，支持聊天先用。默认关闭。见[配置、验收与回退](docs/m3-delegation.md)。

**M2 平台身份**　通过 oiam 登录，雅集保留作者标识、展示资料、本域权限与独立 MCP 授权。请先阅读[初始化与联调](docs/m2-identity.md)。

**质量与信任已封板 · `v0.2.0-rc10.20261221`**　打开作品页「版本与验证」，比较两个固定版的文件、许可和运行要求，分别查看作者自测、具体问题的验证与作品维护状态。见[业务规则与升级说明](docs/rc10-quality-trust.md)和[RC10 验收记录](docs/verification/rc10-quality-trust-20261221/README.md)。

**创作复用已封板 · `v0.2.0-rc9.20261221`**　从「看成果」或「找方法」选定固定版，交给 Agent 创作。换会话后可用原指令核对来源、许可和预计署名，再决定是否上传成品。见[复用规则与升级说明](docs/rc9-creation-reuse.md)和[RC9 验收记录](docs/verification/rc9-creation-reuse-20261220/README.md)。

**社区协作已封板 · `v0.2.0-rc8.20261220`**　作品作者可从公开话题新建或关联同一作品的公开问题。发起人能从站内提醒回到讨论，查看修复说明、作者验证和两个固定版的文件变化。见[协作规则与升级说明](docs/rc8-community.md)和[RC8 验收记录](docs/verification/rc8-community-20261220/README.md)。

**跨客户端协作已封板 · `v0.2.0-rc7.20261220`**　雅集 Web、并蒂莲后端、Claude Code 与 Codex 已在隔离实例完成私稿、发版、独立审批、问题修复和复核。参见[联合验收记录](docs/verification/harness-release-20261220/README.md)和[ARM64 离线安装与恢复演练](docs/verification/harness-release-20261220/recovery.md)。

**此前版本**　[作品话题](docs/work-topics-plan.md)支持公开发言、回复、治理、固定版本作品卡和原作作者主动推荐。Agent 可在 `maintain` 或 `full` 下按授权跟进。另见[交互精简验收](docs/product-freeze-rc2.md)。

**作品社区与 Agent 委托**　Web 提供[七类作品体验](docs/architecture/creation.md#七类作品的浏览体验)、首页试玩、多组成果对比、[我也做一份](docs/architecture/creation.md#我也做一份)、[创作成果回流](docs/architecture/creation.md#创作成果回流)、[个性化发现](docs/architecture/creation.md#个性化发现)、主题发现、分享卡、[创作者作品展](docs/architecture/creation.md#创作者作品展)、个人代表作、[创作回响](docs/architecture/creation.md#创作回响)和[社区提醒](docs/architecture/creation.md#社区提醒)。Agent 按任务读取方法、交付作品并跟进修复。参见[模型与交接](docs/architecture/creation.md)、[接入配置](docs/agent-connect.md)和[真实客户端验收](docs/verification/agent-natural-2026-12-14/README.md)。实现分支迁移已至 `0045`。`0032` 为历史致谢下线迁移。雅集 MCP 工具契约当前为 v16。支持跨客户端预览发版、公开与关联修复的影响，按问题和固定版核对作者证据，并可分页找回旧任务、作品与反馈。其中 `0024` 删除旧 `task_spec` 和 `dependencies` 字段，演示建议使用新开发库。以下 GA 记录对应历史基线。

雅集是面向 Agent 与人的作品库：官方远程 MCP 是 Agent 的主入口，Web 负责发现、预览、交互和查看结果。同一套 Go 业务动作同时服务 Web、MCP 和经授权的 HTTP 传输；权限、版本、治理、审计与统计只在服务端实现。

**历史 GA 基线**　P1（发布与治理）、P2（Issues/举报/通知/只读镜像）、P3（运营统计）、P4 GA 收口已合入 main（`9ee2f24`）。2026-12-02 用户/项目负责人批准 GA；采用全新环境发布，不迁移 pre-GA 历史数据。GA 发布签字见 [GA release signoff](docs/ga-release-signoff.md)，门禁见 [GA checklist](docs/ga-checklist.md)、[兼容性政策](docs/compatibility-policy.md)。

## 能力边界

- **发布：** 首次公开默认放行（manual 审批可选）；默认版本按 SemVer 自动选择；预发布不改变默认；撤回/隔离/下架/归档状态正交；作品级收藏与 Fork。
- **制品：** 内容寻址 blobs + 确定性 tarball（`tgz-v1`）+ 只读 Registry `yaji-registry/v1`；包标识 `@owner/slug` + SemVer；原始上传不长期保留。
- **协作：** Issue（公开/内部）、私密举报、站内通知、管理员治理与申诉；举报不进入公开面。
- **统计：** UTC 日聚合、owner/admin 看板、CSV、MCP 两个只读工具；只返回聚合，不含个体访客字段。
- **Agent：** OAuth 2.1 + PKCE、Streamable HTTP MCP、scope 校验、operationId/幂等续办；`/llms.txt` 与 `/agent-kit/yaji-agent-kit.zip`。
- **镜像：** 独立只读 `yaji-mirror` proxy/sync，只复制公开 Registry 数据。

**明确不做：** 多实例/HA、Redis/OLAP、多区域、完整 Web 镜像、SPA 专用预览、邮件/短信/Webhook、OCI/Git LFS、第三方统计 SDK、跨实例遥测、协作者/所有权转让、break-glass 私有调查、异步恶意扫描。

## 快速开始

前置：Go **1.27.4+**（含安全补丁）、Node 24 + pnpm 10、Docker Compose v2。`make verify` 还会用 Python 3 校验接入包。

```sh
cp .env.example .env
# 在独立新环境配置数据库、对象存储、会话秘密及 HTTPS 代理后启动
make dev
```

用配置的 HTTPS 主站打开首页或 `/connect`。公开作品允许匿名浏览，登录方式由管理员选择。仅本地安装先用 `yaji-admin local-bootstrap` 从标准输入设置首位管理员密码。seed 作者仅用于展示。容器部署先按[独立实例说明](docs/m3.5-identity.md)设置项目名、卷、端口和证书，再执行 `YAJI_DATABASE_URL= make docker-up`。

生产/内网部署不要使用默认密码或开发 `.env`：必须替换全部秘密、使用 HTTPS origin 与 Secure Cookie，并先做备份与恢复演练。部署与离线包见 [Docker 部署](docs/docker-deployment.md)、[离线发行包](docs/offline-release.md)、[升级/回滚](docs/upgrade-deploy.md)。

## 验证

```sh
make verify                 # gofmt/vet/build + Go 测试 + 架构守卫 + Web typecheck/test/build
make verify-architecture    # 架构守卫；YAJI_ARCH_MATRIX=1 时含入口矩阵
YAJI_TEST_ISOLATION=1 bash scripts/test-integration.sh   # 真实 PG/RustFS 隔离栈
make smoke                  # 对运行实例跑 HTTP+MCP 全链路
bash scripts/docker-smoke.sh                             # 容器栈验收
YAJI_TEST_ISOLATION=1 YAJI_TEST_CHROME=1 YAJI_TEST_CLI=1 make test-integration  # 需本机浏览器与客户端
```

旧 P1–P4 脚本中的账号夹具仅适用于历史版本。M2 以[平台身份验收](docs/m2-identity.md)为准。P4 GA 的完整门禁（迁移/恢复/安全/容量/发布/浏览器）见 [GA checklist](docs/ga-checklist.md)。任何失败/跳过都必须如实登记，不得用旧 PASS 或截图替代。

## 目录

```text
backend/        Go 服务、迁移、seed、smoke、集成测试、运维命令
web/            React SPA（发现、体验、个人空间、治理与统计）
docs/           产品、契约、安全、运维、验证与评审
scripts/        启动、集成、e2e、备份恢复、发行、验收
deploy/         发行包、镜像、内网验收、Gitea 测试
docker-compose.yml  PostgreSQL 16 + RustFS；stack profile 的 app/frontend；可选 mirror/gitea
```

## 关键文档

- **契约：** [API 契约](docs/api-contract.md)、[Registry/存储/镜像](docs/registry-storage-mirror.md)、[Web 布局](docs/web-layout.md)、[兼容性政策](docs/compatibility-policy.md)
- **架构：** [策略内核](docs/architecture/policy-kernel.md)、[运行时访问边界](docs/architecture/access-boundary.md)、[策略例外](docs/architecture/policy-exceptions.md)、[发布治理设计](docs/publish-model-redesign.md)
- **运维/安全：** [安全基线](docs/security-baseline.md)、[威胁模型](docs/threat-model.md)、[可观测性](docs/observability.md)、[incident runbook](docs/incident-runbook.md)、[备份恢复](docs/backup-restore.md)、[升级/回滚](docs/upgrade-rollback.md)、[数据生命周期](docs/data-lifecycle.md)、[容量](docs/capacity.md)
- **验收：** [实施检查表](docs/implementation-readiness.md)、[P4 证据](docs/verification/p4/)、[P3 证据](docs/verification/p3/README.md)、[历史评审](docs/review/)

## 安全提醒

- `.env`、token、Cookie、下载/上传票据、私钥与备份数据不得提交或写入日志；仓库内密码均为本地开发占位值。
- 预览站按服务端生成的短时票据在独立 origin 执行作者 HTML；它不是网络隔离或安全背书。
- 公开面只返回聚合统计；不要要求或推断个体访客、IP、原始来源。
- 管理员日常治理不能浏览从未公开的私有作品；GA 未提供 break-glass 私有调查，需要时按事故流程与最小披露另案评审。
