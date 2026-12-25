# 雅集 M5 离线安装

本包使用迁移 `0045_multi_delegation.sql`。新装模板显式启用本地登录，默认关闭注册、oiam、集中委托和直连委托。先替换数据库、对象存储和会话秘密，配置主站与预览 HTTPS、独立项目和端口。仅本地部署无需外部身份目录或证书。安装后从受保护的标准输入初始化管理员。`--create` 只建普通账号，`--reset` 只重置已有本地凭据，撤销相关会话与 OAuth。

~~~sh
bash admin-init.sh --env yaji.env --local curator < /受控目录/首次密码
bash admin-init.sh --env yaji.env --local author --create < /受控目录/作者密码
bash admin-init.sh --env yaji.env --local author --reset < /受控目录/更新密码
~~~

外部接入时，将 `enterprise.example.json` 或 `direct.example.json` 中的数组按需合并，替换端点、主体、证书和公钥文件路径，放入包外的 `YAJI_IDENTITY_DIR`，由 `YAJI_PROVIDERS_FILE=/run/yaji-identity/providers.json` 引用。`cloud-pairing.example.json` 仅供双方管理员逐项核对。公开回调为主站 HTTPS origin 加 `/api/auth/oidc/callback`。多个网页登录源共用回调须支持响应 iss。仅委托的来源不计入。只允许企业登录时将 `YAJI_LOCAL_LOGIN=false`。外部管理员由可信运维人员核验后在 app 容器执行 `/app/yaji-admin bootstrap -provider company -subject "$VERIFIED_SUB"`。

同一 issuer 和 subject 在普通 OIDC 与直连之间迁移时，先停签、停服、备份，核实成员及目标登记。在加载目标配置的管理容器内逐条运行 `/app/yaji-admin transition-identity -member "$MEMBER" -provider "$PROVIDER" -issuer "$ISSUER" -subject "$VERIFIED_SUB" -from oidc -to direct`。反向迁移对调模式。保留原成员及停用状态，撤销旧绑定授权，旧授权不会随回退恢复。仅开关委托时无需迁移。

双边直连使用独立 CA、唯一 DNS SAN 和双 EKU，内部监听 8445 需映射到选定回环端口并经受控网络直连，禁止公开代理。核实双方登记后才设置 `YAJI_DIRECT_ENABLED=true`。只开放本人身份和作品查询。停止时设为 false 并重启，恢复和改密钥后留出 62 秒断言失效窗口。恢复 0045 使用 `head45`，保持两个委托开关关闭，核查管理员登录、来源、撤销水位和快照后变更。0041 至 0044 备份先用匹配版本恢复并完成对账，再升级。

## 可选 M5 多客户端只读

`YAJI_M5_FILE` 默认空。按需取 `m5.example.json` 的一个或多个 streams，保存为包外 `YAJI_IDENTITY_DIR/m5.json`，替换所有域名、端口、证书和主体。每一项对应独立签发者，实例 ID 和本站公开 /mcp 地址保持一致。按双方核实的清单逐个开启 enabled。只读授权固定为 yaji-read-1 和 yaji:read。prebound 要求已核实绑定，allowlisted-member 可按白名单首次建立普通成员。禁止用邮箱或昵称合并。独立 OAuth 和 M4 登记分别管理。

集中权威和资源证书 URI 分别为 spiffe://oiam.local/oiam 和 spiffe://oiam.local/m5/resource/art。双边使用独立 CA、spiffe://direct.local/authority 和 spiffe://direct.local/resource/art。art 换成实际实例 ID。每张证书要求双 EKU、唯一 URI SAN 和目标 DNS/IP SAN。双边每个来源独占 CA 和监听。每个调用方提供独立的 RSA 验签 JWKS。设置容器路径 `YAJI_M5_FILE=/run/yaji-identity/m5.json`。通过 YAJI_M5_CENTRAL_PORT、YAJI_M5_DIRECT_PORT 将 8447、8448 映射到合适的回环端口，填入权威端实际访问的 internal 地址。其他端口使用 Compose 叠加文件。重建 app 后检查对账、成员及作品。

在 app 中运行 `/app/yaji-admin m5-status`，按输出的 route 执行 `m5-suspend -route "$ROUTE"` 或 `m5-resume -route "$ROUTE"`。核实本人后可用 `m5-bind -member "$MEMBER" -issuer "$ISSUER" -subject "$SUB"` 绑定双边来源，解绑改为 m5-unbind。客户端轮换先放双公钥，切签后旧公钥保留至少十分钟并覆盖旧票。

恢复前清空 YAJI_M5_FILE、YAJI_WRITERS_FILE 并关闭旧委托。恢复后逐笔核对快照之后的授权、禁用、回执和事件。保留水位、证明消费记录和停用状态，重建登记并对账后仅对已再次核准的关系逐条 resume，等签发时间越过两秒时钟保护再发新票。禁止无条件批量解封。

## 可选 M4 写入

默认清空 YAJI_WRITERS_FILE。先部署 0045 并验证独立 Web、OAuth 和原只读。按需从 writers.example.json 选一项或两项，放在包外登记目录，容器引用 /run/yaji-identity/writers.json。集中模式沿用已启用的集中读登记。内部网关证书唯一 URI 为 spiffe://oiam.local/ai-cloud-yaji，仅限 review-facts。双边写入沿用 direct.example.json 同一来源，另配写客户端、独立双 JWKS、专用 CA 和三个唯一 DNS 名，监听 8446 经 YAJI_WRITE_PORT 仅转到回环。与集中并存时双边读需另选无冲突端口。接收端只开启双方核对过的 subjects 和 families，依次验证 draft、community、publish、share。禁止向公开代理暴露内部路由。

重启废止旧写令牌，已有写登记等待 302 秒，双边须另等对账通过。用 /app/yaji-admin write-status 检查登记和水位。停写时先停签升代、核对原业务键，再移除对应类别或清空文件路径并重启。恢复时停读停写，保留回执、双证明去重及事件，核对快照之后的变更再放行。正式发版仍需真实网关与签发端验收。

## 选用 M2 平台身份时

设置 `YAJI_OIAM_ENABLED=true`。

请在独立项目和空卷安装。将 YAJI_IDENTITY_DIR 指向包外的绝对目录，放置 client-secret、ca.pem、yaji.pem、yaji.key。仅 app 运行用户应可读私钥和密钥。内部证书须有 clientAuth、serverAuth、目标 DNS/IP SAN 和唯一 URI SAN spiffe://oiam.local/yaji，oiam 使用同根且唯一 URI 为 spiffe://oiam.local/oiam。内部监听映射到回环 YAJI_INTERNAL_PORT，通过受控网络直连，禁止经公开代理转发。私有 HTTPS 根另放 public-ca.pem，配置 YAJI_DOCKER_OIAM_PUBLIC_CA_FILE=/run/yaji-identity/public-ca.pem。

配置容器可访问的 YAJI_OIAM_ISSUER 和 YAJI_OIAM_INTERNAL_ORIGIN。在 oiam 注册 yaji / yaji-web 与精确 HTTPS 主站 origin 加 /api/auth/oidc/callback，开通用户 UUID。恢复只接受 0040 起的快照，会清除旧授权和在途登录。恢复后对账并重新登录。旧版回退应使用升级前的独立实例和备份，不能原地降级。

M3 新增 0041。内置委托默认关闭。启用前把网关仅含公钥的 RSA JWKS 放在 `YAJI_IDENTITY_DIR/gateway-jwks.json`，配置 `YAJI_DELEGATION_ENABLED=true`，确认 oiam 的委托 origin 与雅集一致。停网关后设为 false 并重启 app 可撤销存量委托。恢复时先关闭委托，保留证明去重记录，与平台对账。恢复 0041 用 `head41`，旧 0040 快照用对应版本隔离恢复。

# 雅集离线发行包（GA）

本目录是离线包的内容布局；实际包由 `scripts/release-build.sh` 生成到 `dist/`。
所有命令在解包目录（或本目录）执行；目标端不需要 Go/Node/公网。

## 包含

| 文件 | 用途 |
|---|---|
| `images.tar.gz` | 预打包运行镜像（app、frontend、PostgreSQL、RustFS）；目标端 `docker load` 后使用 |
| `images.manifest.tsv` | 镜像清单：tag、**image ID**、RepoDigest、`linux/<arch>`、角色；install.sh 逐个核对 |
| `images.manifest.md` | 可读镜像清单与固定构建基础镜像 digest |
| `docker-compose.yml` | 仅使用预载镜像；全部服务 `pull_policy: never`；不构建、不 seed；最小权限 |
| `yaji.env.example` | 无秘密配置模板（仅 CHANGE_ME 占位）；复制为 yaji.env 填写 |
| `install.sh` | 全量预检（SHA256SUMS/架构/镜像 ID/弱秘密/compose config）后启动并等待健康 |
| `verify-install.sh` | 安装后只读 smoke：容器健康、/healthz=ok、SPA、session 实例 ID、预览站、旧登录接口已移除 |
| `admin-init.sh` | 受控本地初始化、开户、重置或平台管理员登记 |
| `backup.sh` / `restore.sh` | 短暂停写的一致备份与空实例恢复；恢复后自动跑**只读快照核对**，不再读取 owner Cookie/不使用 `--skip-verify` |
| `verify-restore.sh` | 恢复核对（两阶段）：默认只读快照；治理/撤销后用 `--auth-verify` 正常登录新短期会话跑授权正负控 |
| `upgrade.sh` | 升级：校验新旧包 → 只读 migration 记录 → **备份先行** → 切版本 → 健康+smoke；失败时先探测实际 DB head，仅当旧镜像认识该 head 才自动回退，否则保持现场要求用备份恢复到新实例 |
| `rollback.sh` | 回滚镜像到旧包 + 健康/smoke 复核；切换前用旧镜像探测实际迁移 head，高于旧包 head 时拒绝启动旧镜像；数据回滚按 `docs/upgrade-deploy.md` 用备份恢复 |
| `restore-cutover.sh` | 恢复后切流门禁：`--schema head45`；写前绑定备份摘要/目标 project/实例/实际卷/预期 head；撤销旧会话/OAuth/票据/未完成上传/PUT 授权并按变更单重放下架/转私/关下载/隔离/撤回/停用/降权/审批撤销；缺证据/缺记录/未知更高 head 阻断；dry-run 零写默认 |
| `ca/empty-ca.pem` | 未配置内网 CA 时的空占位；真实 CA 由运维放入 `ca/` |
| `VERSION` | 版本、架构、build_mode、git commit/dirty、built_at、compose_sha256 |
| `SHA256SUMS` | 包内全部文件（除自身）的 SHA-256；install.sh 启动前强制校验 |

不包含：真实密钥、目录密码、管理员密码、测试 CA/私钥、数据库/对象备份数据、开发样例账号、
任何 `.env`、token、Cookie、私钥。`release-build.sh` 用**文件白名单 + 秘密扫描**拒绝意外文件。

`VERSION.build_mode`：
- `build`：正常发行包（含 `images.tar.gz`），唯一可用于正式分发的模式；
- `reuse`：复用构建端已有镜像 tag 的正式包（同样含 images.tar.gz，CI 可复现打包流程）；
- `layout-only`：**仅验证用途**，不含 `images.tar.gz`，install.sh 默认拒绝，需显式
  `--allow-preloaded-images`；不得作为正式交付物。

## 目标端安装（无公网）

```sh
tar xzf yaji-release-<version>-<arch>.tar.gz
cd yaji-release-<version>-<arch>
sha256sum -c yaji-release-<version>-<arch>.tar.gz.sha256 2>/dev/null || true  # 介质层校验

# 1) 预载镜像（唯一需要“外部介质”的步骤；之后不再联网）
docker load -i images.tar.gz

# 2) 配置（秘密由运维从受控渠道注入；YAJI_RELEASE_VERSION 必须等于 VERSION.version）
cp yaji.env.example yaji.env
chmod 600 yaji.env
vi yaji.env     # 替换全部 CHANGE_ME；填实际 origin 和已选来源的配置

# 3) 预检（不启动）：SHA256SUMS/架构/镜像 ID/弱秘密/compose config
bash install.sh --env yaji.env --check

# 4) 启动（不构建、不拉取、不装依赖、不 seed）
bash install.sh --env yaji.env

# 5) 安装后只读 smoke（全部 PASS 才算部署成功）
bash verify-install.sh --env yaji.env

# 6) 仅本地示例，平台模式改用 --issuer 和 --subject
bash admin-init.sh --env yaji.env --local curator < /受控目录/首次密码
```

正式环境必须由反向代理/负载均衡提供 TLS；`YAJI_PUBLIC_ORIGIN`、`YAJI_PREVIEW_BASE_URL`
必须与浏览器实际地址一致，且主站与预览站不同 host。

## 升级（备份先行）

```sh
# 新包解包后，保留旧包目录作为回滚锚点
bash upgrade.sh --env yaji.env \
  --from-release-dir /srv/releases/yaji-release-<old> \
  --backup-dir /srv/yaji-backup/pre-upgrade-<UTC>
```

顺序：校验新/旧包与镜像 → 只读 `yaji-admin migrate-status/migrate-plan`（不写库）→
调用 `backup.sh` 预升级备份 → 原子更新 yaji.env 版本（保留 `.bak`）→ `up -d`（yajid 启动执行只增迁移）
→ 等健康 → `verify-install.sh`。任一步失败自动回滚镜像并提示备份位置。

## 回滚

```sh
bash rollback.sh --env yaji.env --from-release-dir /srv/releases/yaji-release-<old> \
  --backup /srv/yaji-backup/pre-upgrade-<UTC>
```

- 自动部分：切回旧镜像 + 健康/smoke；P4 迁移只增，旧版本通常可运行在新增 schema 上。
- 数据回滚（人工决策）：按 `docs/upgrade-deploy.md` 用预升级备份恢复到**全新项目**，
  再把反向代理/端口切过去；不要覆盖当前现场卷。

## 备份 / 恢复

在恢复配置中清空 `YAJI_WRITERS_FILE` 并设置 `YAJI_DELEGATION_ENABLED=false` 和 `YAJI_DIRECT_ENABLED=false`。清除源实例的 `YAJI_DATABASE_URL` 覆盖，确认最终渲染的 app 仅连接目标项目的 `postgres:5432/yaji`。可先给下方恢复命令添加 `--preflight-only` 检查配置。切流前完成撤销与对账，核对无误后再启用委托。

```sh
bash backup.sh --env yaji.env --out /srv/yaji-backup/2026-12-22
bash restore.sh --env yaji-restore.env --backup /srv/yaji-backup/2026-12-22 \
  --project yaji-restore --compose /srv/releases/<matching-release>/docker-compose.yml
```

恢复预演会按当前登录策略检查变更后仍能登录的管理员。实际执行在事务内和提交后复查。若无法读取相同版本的管理员检查命令，保持隔离。

授权核对使用 `verify-restore.sh --auth-verify --base-url "$YAJI_PUBLIC_ORIGIN" --private-work-id "$WORK_ID" --owner-id "$OWNER_ID" --session-file "$SESSION_FILE"`，同时传入与快照核对相同的 `--env`、`--backup` 和 `--project`。会话文件必须是恢复实例重新登录后的 0600 Netscape Cookie 文件。属主非管理员时另传 `--admin-session-file` 指定管理员新会话，两份文件只允许本人所有的 0600 或 0400 普通文件。脚本验证管理端返回 200，并退出所有验证会话。

备份包含数据库与对象数据，属于敏感数据；密钥和平台接入配置单独保管，恢复时由运维重新注入。
恢复后自动执行只读快照核对（head/表计数/全量对象 SHA/引用/桶匿名拒绝）；私有授权正负控
在治理对账/撤销后用 `verify-restore.sh --auth-verify --private-work-id ... --owner-id ...
--session-file /受控目录/恢复实例新会话.cookies` 执行，禁止注入数据库会话/生产 Cookie/`--skip-verify`。

### 恢复后切流门禁（候选起）

恢复实例 `verify-restore.sh` 快照阶段与 `verify-install.sh` 通过后**仍不得直接切流**。
必须准备绑定备份摘要/head、独立对账记录和备份后治理变更的 `changes.json`，执行：

```sh
cat > /srv/yaji-cutover/changes.json <<'JSON'
{
  "cutoverId": "2026-12-22T...Z",
  "backup": {"postgresDumpSha256": "…", "rustfsDataSha256": "…", "migrationHead": 44, "createdAt": "…"},
  "reconciliation": {
    "scope": "works/versions/users/approvals/sessions/oauth/delegation_tokens/delegation_proofs/tickets/uploads",
    "recordsSource": "独立审计+变更单",
    "missingRecords": false, "verifiedZeroChanges": false,
    "evidenceRefs": ["audit:…", "change-ticket:…"],
    "unresolvedOperations": [{"operationId": "op_…", "reason": "outcome_unknown"}]
  },
  "changes": [
    {"kind":"work_takedown","workId":"wk_...","reason":"变更单/审计依据"},
    {"kind":"work_private","workId":"wk_..."},
    {"kind":"user_disable","userId":"usr_..."}
  ]
}
JSON
# dry-run（零写）核对将执行的 SQL
bash restore-cutover.sh --env yaji-restore.env --project yaji-restore --backup /srv/yaji-backup/2026-12-22 \
  --schema head45 --changes /srv/yaji-cutover/changes.json
# 审核后执行；任一项未命中/状态未达成即整体回滚并非零退出
bash restore-cutover.sh ... --execute
```

门禁写前校验备份摘要/target project/实例/实际卷/预期 head；head41 起另撤销内置委托，head40 起同时撤销 PUT 授权、清理未完成的 OIDC 事务并核对主体和会话表；未知更高 head、缺变更单、`missingRecords=true`、
目标不命中均拒绝。执行后复核活动凭据归零、治理终态与至少一个活跃管理员；结果不明操作只登记
不补做。成功后仍需阶段 2 授权核对、同版 `verify-install.sh` 与独立评审才可切流。

## 断网证据

`docker load` 与容器启动成功不等于断网。验收记录（见交付文档）会在隔离 Docker 网络中阻断服务端与验收端的公网访问，并保留 `ip route` / DNS / 外部请求失败证据，以及内网 DNS、CA 与测试服务可达证据。

## 已知边界

- 首版内网交付；公网 Git、外部 OAuth2/OIDC 绑定、真实组织 LDAP/AD 联调、真实模型客户端现场审批仍待后续/现场验收。
- 预览站与主站必须不同 host；本地回环地址的自动别名仅用于开发。
- oiam 凭据文件权限、备份目录权限与 CA 私钥保管由运维负责。
- 包内 `SHA256SUMS` 防传输损坏/误替换；镜像签名/GPG 签名不在首版范围。
