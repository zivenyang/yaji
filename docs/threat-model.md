# 雅集威胁模型（P4 GA 初稿）

**范围：** 单实例雅集（主站 + 独立预览站 + 只读镜像 + PostgreSQL + RustFS）在内网/私有云/公网（`YAJI_MODE=public`）的部署。**方法：** 资产 → 信任边界 → 威胁 → 缓解 → 残余风险，关联测试/文档。

## 1. 资产

| 资产 | 说明 | 保护目标 |
|---|---|---|
| 账号与会话 | 密码哈希（Argon2id）、`sessions`/CSRF、LDAP 绑定身份 | 机密性/完整性 |
| OAuth/MCP 令牌 | access/refresh、授权码（只存哈希） | 机密性；撤销及时性 |
| 作品内容与制品 | 版本、dist tarball、blobs、预览票据 | 完整性/可用性；私密/下架隔离 |
| 治理数据 | reports（举报人身份）、appeals、审计、通知 | 机密性；不可篡改 |
| 运营统计 | 聚合计数、原始事件（30 天，无 IP/UA 原文） | 完整性；不含个体 |
| 秘密 | DB/S3/session/OAuth/LDAP/mirror admin token | 机密性 |
| 基础设施 | DB、对象存储、镜像缓存、备份 | 可用性；恢复能力 |

## 2. 参与者与信任边界

- 匿名访客（公开发现/包/Registry/预览票据链接）
- 已登录成员（owner/participant）
- Agent/CLI（OAuth Bearer + MCP，scope 受限）
- 管理员（治理；无 break-glass/impersonate）
- 部署运维（秘密、备份、升级；可访问宿主/DB/对象存储）
- 外部系统：LDAP、Git 源（白名单）、上游源站（镜像 origin）、反向代理/nginx

边界：浏览器↔nginx↔Go 应用↔PostgreSQL/RustFS；独立预览站 origin；独立镜像进程；备份介质。

## 3. 主要威胁与缓解

| # | 威胁 | 缓解（代码/测试） | 残余风险 |
|---|---|---|---|
| T1 | 弱默认秘密/错误公网配置导致接管 | public 模式强制强 secret、HTTPS origin、CookieSecure、拒绝 dev 占位；启动告警/失败（`config` 测试） | intranet 默认 dev 占位仅告警 |
| T2 | 会话窃取 / CSRF | HttpOnly/Lax/Secure Cookie；CSRF 三方校验覆盖写请求；禁用账号撤销全部凭证 | XSS 可读取 CSRF Cookie（需先 XSS） |
| T3 | XSS / 点击劫持 | React 转义、无第三方脚本；CSP（`frame-ancestors 'none'`、`object-src 'none'`）；预览站 sandbox iframe + 独立 origin | CSP 含 `'unsafe-inline'` |
| T4 | 越权读私有/内部/下架内容 | `internal/policy` 单一策略内核；handler 禁止自行比较 visibility/moderation（architecture 守卫）；私有→404、下架→410/404、隔离→409 | 回归依赖测试覆盖矩阵 |
| T5 | 预览站 XSS 影响主站 | 独立 origin + `CSP sandbox allow-scripts` + `frame-ancestors` 白名单 + `no-referrer`；票据短时、绑定查看者/版本、每次重校验 | 浏览器 sandbox 兼容差异 |
| T6 | 凭据/票据泄漏 | Bearer/票据只存哈希；日志不记 query/Cookie/Authorization；nginx 日志脱敏票据；错误不回显秘密 | 宿主/备份介质泄露 |
| T7 | 暴力破解/爬取/滥用 | 登录/注册/上传/MCP/Registry 实例级限流（429+Retry-After）；Issue/评论领域配额；审计失败登录 | 单实例限流可被分布式来源稀释；无账号锁定/验证码 |
| T8 | OAuth token 滥用/重放/委托越权 | PKCE、token 哈希、refresh 复用撤销 family、revoke、账号禁用全撤销；MCP 仅 Bearer（Cookie 拒绝）；grant 与客户端注册 scope/会话 scope 交集；注册/授权登录/token 入口限流 | 无 DPoP/mTLS；单实例入口限流可被分布式来源稀释 |
| T9 | SSRF/路径逃逸（Git 导入/镜像/状态探测） | 单 host/origin 白名单、重定向白名单、禁止 userinfo、超时/大小上限、不转发访客凭据；Git subdir EvalSymlinks 封闭符号链接根逃逸（合成文件负控） | 白名单配置过宽由运维负责；启用 Git 导入的部署仍需按来源可信度评估 |
| T10 | 恶意包（zip bomb/路径穿越/超大文件） | 100 MiB 包/10 MiB 单文件/解压总量/文件数上限、路径规范化、重复文件拒绝、符号链接拒绝、内容寻址存储 | 不解码/不执行内容；无杀毒扫描 |
| T11 | SQL 注入/存储注入 | 全部参数化 SQL；对象 key 由服务端生成 | — |
| T12 | 管理越权/审计缺失 | admin+scope 双条件；治理动作写审计；无 break-glass；管理员不能改作者内容 | 管理员角色被攻陷 |
| T13 | 迁移/升级破坏数据 | 0001–head 校验和冻结；单文件事务 + advisory lock；备份先行；contracttest 迁移守卫 | 迁移器增强由 data-ops 落地 |
| T14 | 备份泄露/恢复污染 | 备份不含秘密、权限收紧、恢复目标必须全新项目（禁止复用生产卷）；恢复核对脚本 | 备份介质加密由部署方负责 |
| T15 | 依赖/供应链 | 依赖锁定（go.mod/go.sum、pnpm lock）、离线发行包 SHA256SUMS、镜像 digest | 无自动 CVE 扫描门禁（P5） |
| T16 | 日志注入/敏感信息 | 结构化日志固定字段；异常输入不拼接进日志；MCP 日志只记 userId/协议版本 | 上游代理日志格式由部署负责 |

## 4. 攻击面清单（运行时）

- HTTP：`/api/*`、`/healthz`、`/mcp`、`/oauth/*`、`/.well-known/*`、SPA 静态。
- 独立预览：`/pv/{ticket}/{path...}`。
- 独立镜像：`/api/registry/*`、`/api/mirror/status|purge`。
- 出站：Git 导入（白名单）、镜像回源（单 origin）、镜像状态探测（可选 URL，剥离凭据）、S3/DB/LDAP。
- 运维命令：`yaji-admin`、GC、analytics、migrate、backup/restore（dry-run 默认，执行需显式 `-execute`）。

## 5. Top 风险与接受建议

1. **单实例无 HA/无分布式限流**：GA 口径接受；OAuth/MCP/API 入口限流均为进程内，重启清零、不跨实例；容量与告警见 `docs/observability.md`/`docs/capacity.md`。
2. **CSP `'unsafe-inline'` 与无 WAF**：接受为 P4 残余，P5 可加 nonce/哈希与边缘防护。
3. **无恶意内容扫描**：上传按不可信隔离（sandbox 预览、不执行），接受并在 UI/文档提示。
4. **intranet dev 默认秘密**：靠启动 warning + 发行 install.sh 拒绝 CHANGE_ME + public 强制拒绝；部署评审必须确认。
5. **审计/通知无外部 SIEM 外送**：单实例自持，备份与保留策略见 data-ops 文档。
6. **public 模式依赖 DB TLS/CA 的正确部署**：后端只接受显式 require/verify-ca/verify-full 并强制 CA（verify 模式）；证书轮换/CA 分发由部署方负责，错误配置会启动失败（fail-closed）。

> 结论：P4 无已知未缓解的 P0 安全缺陷；上述残余风险需 lead/评审在 GA 签署时明确接受。

## 远程 MCP 候选威胁边界补充

- **OAuth resource 分离：** `/mcp` 令牌绑定 `<PublicOrigin>/mcp`，实例 API 令牌绑定 `PublicOrigin`；两者不可互换。下载票据兑换是唯一按票据绑定接受对应 Bearer 的显式例外。
- **PUT 授权：** 同源限用途凭据，非 OAuth token；绑定上传/槽位/大小/SHA/签发 access token/客户端/授权族/MCP 资源，默认 5 分钟，一次性目标；不接受 Cookie/Bearer/查询票据替代，也不能查状态/完成/发布。终端/宿主本地仍可能看到短时凭据，这是已知残余风险；证据与日志禁止捕获。
- **入口：** 错误 Origin 403（无 challenge）、显式无效协议版本 400、通知不写业务；角色/对象拒绝不发 OAuth challenge，仅可补授 scope 发 403。
- **回收：** 未授权请求不读完整 body、不访问对象存储、不写业务记录；拒绝失败保留可重试责任，不让迟到回源/迟到代次复活旧字节。
- **镜像：** 源站明确拒绝（含 `403 download_disabled`）不得回退缓存；拒绝代次持久化，普通网关 403/5xx 不算拒绝；恢复仅由拒绝之后的精确版允许结果驱动。
