# M2 平台身份部署前提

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
| `admin-init.sh` | 受控首次管理员初始化（指定平台 issuer 和 UUID，记录审计） |
| `backup.sh` / `restore.sh` | 短暂停写的一致备份与空实例恢复；恢复后自动跑**只读快照核对**，不再读取 owner Cookie/不使用 `--skip-verify` |
| `verify-restore.sh` | 恢复核对（两阶段）：默认只读快照；治理/撤销后用 `--auth-verify` 正常登录新短期会话跑授权正负控 |
| `upgrade.sh` | 升级：校验新旧包 → 只读 migration 记录 → **备份先行** → 切版本 → 健康+smoke；失败时先探测实际 DB head，仅当旧镜像认识该 head 才自动回退，否则保持现场要求用备份恢复到新实例 |
| `rollback.sh` | 回滚镜像到旧包 + 健康/smoke 复核；切换前用旧镜像探测实际迁移 head，高于旧包 head 时拒绝启动旧镜像；数据回滚按 `docs/upgrade-deploy.md` 用备份恢复 |
| `restore-cutover.sh` | 恢复后切流门禁：`--schema head41`；写前绑定备份摘要/目标 project/实例/实际卷/预期 head；撤销旧会话/OAuth/票据/未完成上传/PUT 授权并按变更单重放下架/转私/关下载/隔离/撤回/停用/降权/审批撤销；缺证据/缺记录/未知更高 head 阻断；dry-run 零写默认 |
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
vi yaji.env     # 替换全部 CHANGE_ME；填真实 origin/CA/oiam/Git

# 3) 预检（不启动）：SHA256SUMS/架构/镜像 ID/弱秘密/compose config
bash install.sh --env yaji.env --check

# 4) 启动（不构建、不拉取、不装依赖、不 seed）
bash install.sh --env yaji.env

# 5) 安装后只读 smoke（全部 PASS 才算部署成功）
bash verify-install.sh --env yaji.env

# 6) 显式指定准入主体，仅授予本地角色
bash admin-init.sh --env yaji.env --issuer https://oiam.intranet.example --subject "$PLATFORM_UUID"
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

在恢复配置中设置 `YAJI_DELEGATION_ENABLED=false`。清除源实例的 `YAJI_DATABASE_URL` 覆盖，确认最终渲染的 app 仅连接目标项目的 `postgres:5432/yaji`。可先给下方恢复命令添加 `--preflight-only` 检查配置。切流前完成撤销与对账，核对无误后再启用委托。

```sh
bash backup.sh --env yaji.env --out /srv/yaji-backup/2026-12-22
bash restore.sh --env yaji-restore.env --backup /srv/yaji-backup/2026-12-22 \
  --project yaji-restore --compose /srv/releases/<matching-release>/docker-compose.yml
```

授权核对使用 `verify-restore.sh --auth-verify --base-url "$YAJI_PUBLIC_ORIGIN" --private-work-id "$WORK_ID" --owner-id "$OWNER_ID" --session-file "$SESSION_FILE"`，同时传入与快照核对相同的 `--env`、`--backup` 和 `--project`。会话文件必须是恢复实例重新登录后的 0600 Netscape Cookie 文件。脚本会退出该会话。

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
  "backup": {"postgresDumpSha256": "…", "rustfsDataSha256": "…", "migrationHead": 41, "createdAt": "…"},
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
  --schema head41 --changes /srv/yaji-cutover/changes.json
# 审核后执行；任一项未命中/状态未达成即整体回滚并非零退出
bash restore-cutover.sh ... --execute
```

门禁写前校验备份摘要/target project/实例/实际卷/预期 head；head41 另撤销内置委托，head40 起同时撤销 PUT 授权、清理未完成的 OIDC 事务并核对主体和会话表；未知更高 head、缺变更单、`missingRecords=true`、
目标不命中均拒绝。执行后复核活动凭据归零、治理终态与至少一个活跃管理员；结果不明操作只登记
不补做。成功后仍需阶段 2 授权核对、同版 `verify-install.sh` 与独立评审才可切流。

## 断网证据

`docker load` 与容器启动成功不等于断网。验收记录（见交付文档）会在隔离 Docker 网络中阻断服务端与验收端的公网访问，并保留 `ip route` / DNS / 外部请求失败证据，以及内网 DNS、CA 与测试服务可达证据。

## 已知边界

- 首版内网交付；公网 Git、外部 OAuth2/OIDC 绑定、真实组织 LDAP/AD 联调、真实模型客户端现场审批仍待后续/现场验收。
- 预览站与主站必须不同 host；本地回环地址的自动别名仅用于开发。
- oiam 凭据文件权限、备份目录权限与 CA 私钥保管由运维负责。
- 包内 `SHA256SUMS` 防传输损坏/误替换；镜像签名/GPG 签名不在首版范围。
