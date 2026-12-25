# 雅集 · LDAP 登录与账号绑定（内网首版）

> 历史记录。M2 已删除雅集的 LDAP 连接、独立账号与绑定入口。当前配置和验收请用 [M2 平台身份](m2-identity.md)。

**状态：** 2026-11-30 实现并在 Mock LDAP 上通过真实 LDAPS 协议验收；**没有**与组织 LDAP/AD 联调。本地结果不得写成「组织目录已联调」。

本地开放注册与用户名密码登录保留。LDAP 未配置或暂时不可用时，本地登录、注册与既有会话都不受影响。

## 1. 行为规则

| 场景 | 规则 |
|---|---|
| 目录账号首次登录 | 目录绑定成功且通过准入组后，自动创建**普通成员**账号（不需要本地密码）；不是管理员，不继承任何作品/权限。 |
| 目录账号再次登录 | 按「目录实例标识 + 稳定条目 ID」找到同一雅集账号；不按用户名、邮箱或 DN 查重。 |
| 已有本地账号 | 必须先以原身份（本地密码或已登录会话）登录，在「账号与绑定」中显式提交目录凭据；验证通过才写入绑定。绑定后沿用原 `usr_...` ID、作品、收藏和权限。 |
| 同名/同邮箱 | 不自动合并。目录用户名与本地账号冲突时创建独立账号（派生命名加数字后缀）；相同邮箱不参与匹配。 |
| 同一目录身份绑定两个账号 | 数据库唯一约束拒绝，返回 `409 identity_already_bound`，不做任何合并。 |
| 已绑定账号再绑第二个目录身份 | 首版拒绝 `409 ldap_already_bound`，不提供换绑/解绑。 |
| 目录准入拒绝 | 目录凭据正确但不在准入组：`403 ldap_not_admitted`，不创建账号。 |
| 空密码 | 服务端在连接目录前拒绝（400），绝不触发 LDAP 匿名 bind。 |
| 错误密码 / 不存在用户 | 统一 `401 invalid_credentials`，不区分账号是否存在。 |
| 证书不受信 / 主机名不符 | 直接失败 `503 ldap_tls_failed`，只允许 LDAPS，不降级 HTTP，不回退本地密码。 |
| 目录不可达 | `503 ldap_unavailable`；本地登录仍可用。 |
| 账号禁用 | 本地与 LDAP 新登录都拒绝；已有会话、OAuth 访问/刷新令牌、Agent 授权立即失效（复用现有禁用逻辑）。 |
| LDAP-only 账号 OAuth | OAuth 授权页可选择「使用 LDAP 目录账号（无需本地密码）」；验证目录凭据后授权，不需要创建本地密码。 |

身份识别字段：`identities.provider='ldap'`、`identities.directory=<目录实例标识>`、`identities.subject=<稳定条目 ID>`。`directory` 默认由 `ldaps://host:port/baseDN` 归一化；可用 `YAJI_LDAP_INSTANCE_ID` 固定。`subject` 默认取 `entryUUID`；AD 可用 `objectGUID`（16 字节二进制转标准 GUID 文本）。**条目缺少稳定 ID 时拒绝登录**，不退化为 DN 或用户名。

## 2. 配置

| 变量 | 必填 | 默认 | 说明 |
|---|---|---|---|
| `YAJI_LDAP_ENABLED` | 是 | `false` | 显式开启；false 时端点返回 `503 ldap_not_configured`，本地登录不受影响。 |
| `YAJI_LDAP_URL` | 是 | — | 只能 `ldaps://host[:port]`；测试可显式允许 `ldap://`。 |
| `YAJI_LDAP_CA_FILE` | 建议 | 系统 CA | 内网 CA PEM；证书校验失败即失败。 |
| `YAJI_LDAP_BIND_DN` / `YAJI_LDAP_BIND_PASSWORD` | 建议 | 匿名检索 | 只读服务账号；密码只从部署秘密注入。 |
| `YAJI_LDAP_BASE_DN` | 是 | — | 用户检索根。 |
| `YAJI_LDAP_USER_FILTER` | 否 | `(uid={username})` | 必须含 `{username}`，用户名已做 LDAP filter 转义。 |
| `YAJI_LDAP_USERNAME_ATTR` / `DISPLAY_NAME_ATTR` / `EMAIL_ATTR` | 否 | `uid` / `cn` / `mail` | 只用于展示与派生用户名，不参与身份合并。 |
| `YAJI_LDAP_STABLE_ID_ATTR` | 否 | `entryUUID` | 稳定条目 ID 属性；AD 用 `objectGUID`。 |
| `YAJI_LDAP_GROUP_BASE_DN` / `YAJI_LDAP_GROUP_FILTER` | 否 | 空 | 同时配置才生效；filter 必须含 `{dn}` 或 `{username}`，命中即准入。 |
| `YAJI_LDAP_INSTANCE_ID` | 否 | 由 URL+BaseDN 派生 | 多目录实例时必须各自固定；不能含凭据。 |
| `YAJI_LDAP_ALLOW_INSECURE` | 否 | `false` | 只允许 `ldap://` 测试地址；生产保持 false。 |
| `YAJI_LDAP_TIMEOUT_SECONDS` | 否 | `10` | 连接/检索/bind 超时。 |

部署示例见仓库根 `.env.example`；正式配置不要把目录密码写进 Git 或发行包。

## 3. HTTP 端点

| 方法 | 路径 | 说明 |
|---|---|---|
| `POST` | `/api/auth/ldap` | `{username,password}`；成功设置会话与 CSRF Cookie，响应形状与本地登录一致。 |
| `GET` | `/api/auth/ldap` | `{enabled,provider:"ldap"}`，不含目录地址/BaseDN。 |
| `GET` | `/api/me/identities` | 本地 + 已绑定目录身份摘要；未绑定时返回 `available` 状态。 |
| `POST` | `/api/me/identities/ldap/bind` | 已登录 Cookie 会话 + CSRF：`{username,password}`，验证并绑定到当前账号。 |
| `GET` | `/api/auth/session` | `instance.ldapEnabled` 表示目录登录是否已配置（不表示当前可达）。 |

`POST /api/auth/ldap` 与本地登录一样免 CSRF；绑定端点必须带 `X-CSRF-Token`，且只接受 Cookie 会话（不接受 Agent Bearer）。

## 4. 界面上限

- 登录弹窗：保留本地登录/注册；配置 LDAP 时显示「使用 LDAP 目录账号登录」复选项。没有演示身份切换。
- 账号菜单 →「账号与绑定」：展示本地/目录身份；本地账号可显式提交目录用户名密码完成绑定。绑定成功只提示身份变化，不显示凭据。
- OAuth 授权页：配置 LDAP 时显示目录登录复选项，供 MCP 客户端在没有本地密码时完成授权。
- 不做：换绑/解绑、管理员代绑、按邮箱匹配、OIDC（后续批次）。

## 5. Mock LDAP（仅验收）

`deploy/ldap-test/` 构建 Alpine OpenLDAP 镜像，只监听 LDAPS；`scripts/test-ca.sh` 生成测试 CA 与 `ldap.intranet.test` 证书。合成账号：`alice`、`binder`、`linjian`（与本地同名）、`mirror`（与本地同邮箱），均属准入组；`bob` 不在准入组。密码只用于本地测试，见 compose override。

```sh
bash scripts/test-ca.sh
bash scripts/ldap-test-up.sh      # 独立项目 yaji-ldaptest、端口 18180/18181/18188
python3 scripts/ldap-acceptance.py
bash scripts/ldap-test-down.sh    # 仅清理该项目容器与卷
```

验收结果（2026-11-30，macOS arm64）：`Mock LDAP 验收：PASS 45 / FAIL 0`，覆盖首次开户、重复登录、显式绑定、同名/同邮箱不合并、错误/空密码、准入拒绝、绑定冲突、LDAP-only OAuth + 续期 + 撤销、禁用账号、目录不可达与本地登录兜底。

另对同一 Mock LDAP 容器跑真实 LDAPS 客户端测试：

```sh
cd backend
YAJI_TEST_LDAP_URL=ldaps://127.0.0.1:11637 \
YAJI_TEST_LDAP_CA_FILE=$PWD/../deploy/test-ca/ca.crt \
YAJI_TEST_LDAP_WRONG_CA_FILE=$PWD/../deploy/test-ca/wrong-ca.crt \
YAJI_TEST_LDAP_HOST_MISMATCH_URL=ldaps://localhost:11637 \
YAJI_TEST_LDAP_USER_PASSWORD=mock-ldap-user-pass-123 \
go test ./internal/ldap -run TestMockLDAP -v -count=1
```

覆盖 `entryUUID` 稳定性、错误/空密码、非准入、错误 CA、主机名不符；两次 TLS 负例均返回 `KindTLS`，证明不回落明文。

## 6. 未覆盖 / 待现场

- 真实组织 LDAP / Active Directory 的 schema、`objectGUID` 编码、准入组、网络与容量：**待现场验收**，本轮只证明 Mock LDAP。
- 目录并发/限速/锁定策略、服务账号最小权限：需现场确认。
- OAuth 授权页目录登录未在真实 Claude Code / Codex CLI 浏览器授权流程中重跑（两款客户端的官方 MCP 链路上一批已验收，本批新增的目录入口由确定性客户端覆盖）。
- `local_password_not_set` 的目录-only 账号暂不能在 Web 修改本地密码；首版只保留目录登录。
