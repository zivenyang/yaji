# 雅集 · 备份与恢复

**当前快照使用 head45。** 关掉旧读委托并清空 `YAJI_WRITERS_FILE` 和 `YAJI_M5_FILE`。单独保护包外登记和证书。还原在启动前撤销 M5 票、暂停并关闭全部登记、升代并清空对账时间。核对流、登记、事件、证明消费和公钥用途计数，保留连续水位、阻断、绑定历史及 M4 回执。使用 `restore-cutover.sh --schema head45`，核实快照后变更、重新登录、权威补投与对账后，只对再次确认的登记逐条 `m5-resume`。详见 [M5 交接](m5-identity.md)。

**历史 M4 快照使用 head44。** 恢复前清空 `YAJI_WRITERS_FILE` 并关闭两类读委托。备份包含受控步骤、不可变回执、登录墓碑和流序号。恢复在 app 启动前撤销写令牌和登记，核对 reviewed_steps、write_events、write_floors 数量。切换时使用 `restore-cutover.sh --schema head44`。核对快照后在途操作、治理和来源补投，重新登录后才开放新授权。0043 快照先配合旧版在隔离项目恢复。详见 [M4 交接](m4-identity.md)。

> **M3.5** 请按[0043 恢复步骤](m3.5-identity.md#升级恢复与回退)使用 `head43`。历史 0042 快照使用配套旧版和 `head42` 在隔离环境恢复、对账并升级，再复核管理员可登录。恢复前关闭 `YAJI_DIRECT_ENABLED` 和 `YAJI_DELEGATION_ENABLED`，核实快照后凭据与身份变更。

> M3 请按[只读委托恢复步骤](m3-delegation.md#关闭与回退)处理 0041 快照，使用 `--schema head41` 并保留防重放记录。

> M2 请优先按[平台身份与恢复](m2-identity.md)执行。使用 0040 快照和全新项目。旧版演练记录保留作历史参考。恢复后先核对撤销和治理记录，再用新签发的雅集测试会话验收。

**状态：** P4 GA + 远程 MCP 候选 AR-6 收口（2026-12-03）。备份允许**短暂停写**以取得 PostgreSQL
与 RustFS 的一致快照；不承诺跨存储事务或零停机。恢复目标必须是**全新 compose 项目/空卷**。
恢复核对拆为**只读快照阶段**与**授权正负控阶段**；两阶段都完成前不得切流。

## 1. 备份内容与边界

| 内容 | 方式 | 说明 |
|---|---|---|
| PostgreSQL | `pg_dump -Fc` | 账号哈希、作品、版本、P2 Issues/举报/通知、P3 统计、审计等 |
| RustFS 对象 | 停止 rustfs 后对数据卷做 `tar.gz` | dist tarball、manifest、逐文件对象 |
| metadata.json | 脚本生成（formatVersion=2，兼容 v1） | migration head、P2/P3 表计数、对象统计、镜像/digest、两项 SHA-256、停写时间窗 |
| 配置/密钥 | **不在备份中** | `YAJI_DB_PASSWORD`、S3 密钥、`YAJI_SESSION_SECRET`、按需使用的 OIDC 配置、客户端密钥和 mTLS 私钥由运维独立保管 |

备份目录含私有数据：脚本拒绝写入 Git 工作区，目录 700、文件 600。不要把备份、密钥、`.env`
放进 Git 或普通发行包。

## 2. 备份

```sh
# app 镜像解析顺序：--app-image > env YAJI_RELEASE_VERSION > 运行中容器镜像 > YAJI_APP_IMAGE > yaji-app:local
bash scripts/backup.sh --env yaji.env --out /srv/yaji-backup/2026-12-22 --project yaji
# 或 make backup ENV=yaji.env OUT=/srv/yaji-backup/2026-12-22
```

流程：

1. `docker compose stop app frontend`（停写），记录 `writePauseStartedAt`；
2. `pg_dump -U yaji -Fc -d yaji` 导出数据库；
3. 在 postgres 仍运行、应用已停写时采集：migration head/name/appliedCount、表计数
   （works/versions/issues/reports/notifications/audit/analytics/日表/基线/blobs/uploads）、
   对象统计（blobs 行/字节、dist 字节、manifest 版本数）；
4. `docker compose stop rustfs`；对 `${project}_yaji-rustfs` 卷做文件级 tar；
5. 重启 rustfs/app/frontend，等待健康，记录 `writePauseEndedAt`；
6. 计算两项 SHA-256，记录 app/frontend/postgres/rustfs 镜像与 digest，写 `metadata.json` 与 `README.txt`。

**写窗口：** 备份期间 app/frontend 停止，新写入失败，客户端需重试。停写点、最后确认写入、
备份后写入的丢失范围必须记入变更单/演练记录；不得把“相对备份点一致”写成实际零数据损失。

## 3. 恢复（两阶段：只读快照 → 治理/撤销 → 授权正负控）

> 本文件是隔离恢复与切流门禁的 Runbook，不是生产切流批准。恢复实例入口保持隔离；
> 脚本通过也不代替人工切流批准。

### 3.1 阶段 1：恢复到全新实例并做只读快照核对

```sh
bash scripts/restore.sh --env yaji-restore.env --backup /srv/yaji-backup/2026-12-22 \
  --project yaji-restore-<ts> --compose /srv/releases/<matching-release>/docker-compose.yml
# 选项：--preflight-only（只做隔离预检，零写入）、--keep-on-failure（保留失败现场）、
#       --app-image、--overlay、--verify-object-limit
# 已移除：--skip-verify / --owner-cookie-file（传入即拒绝）
```

恢复脚本的隔离与安全顺序（**首次破坏性写入前全部完成**）：

1. 校验备份三项摘要（postgres.dump / rustfs-data.tar.gz / metadata.json），并记录快照；
2. 拒绝 `--project yaji`、与备份来源同名、已有容器/带本项目标签卷、已有同名数据卷；
3. 渲染 compose 并只接受：`postgres`/`rustfs` 各恰好一个 **volume** 挂载、target 分别为
   `/var/lib/postgresql/data` 与 `/data`、卷为**本项目新建 local 命名卷**、无 external、
   无 bind、无 driver/driver_opts、无 name 覆盖、postgres `PGDATA`/`POSTGRES_DB` 为预期值；
   校验渲染后的 app 通过本项目专属网络连接 `postgres:5432/yaji`，禁止通过 DSN 查询参数、其他服务文件或主机映射改写连接目标。恢复时保持 `YAJI_DELEGATION_ENABLED=false`。如有冲突，检查 shell 环境、恢复配置和 overlay 的最终取值。
   任一不满足立即退出，不创建任何容器/卷（`--preflight-only` 可离线跑完整预检）；
4. 启动空 postgres 后**对实际 docker 对象**复核：`docker volume inspect` 的
   Driver=local / Options={} / 本项目 label / Mountpoint 在 DockerRootDir 下；
   `docker inspect` 容器实际挂载 Destination 与卷名；只允许 1 个数据卷；
5. 校验实际 `show data_directory=/var/lib/postgresql/data`、`current_database()=yaji`、
   `pg_database` 仅 yaji、`public` 业务表=0、`schema_migrations` 不存在；
6. `pg_restore --single-transaction --no-owner --no-acl`（**不使用 `--clean/--if-exists`**）；
   失败时单事务整体回滚，目标库仍为空，源备份 SHA 不变；
7. 启动空 RustFS → 实际卷/挂载复核 → **停止 rustfs 再解包**对象快照 → 重启并等待健康
   （避免运行中改写数据目录导致 RustFS 503）；启动 app/frontend 并等待健康；
8. formatVersion>=2 备份自动运行 `verify-restore.sh` 的**只读快照阶段**；失败保留现场并非零退出。

阶段 1 可以独立重跑（只读，不需要也不读取 owner Cookie）：

```sh
bash scripts/verify-restore.sh --env yaji-restore.env --backup <dir> --project <new-project> \
  --compose <release>/docker-compose.yml [--json] [--report /tmp/verify-snapshot.json]
```

### 3.2 阶段 2：治理对账/撤销后的授权正负控

阶段 1 不选择“任意第一条私有作品”，也不读取/复用任何旧 Cookie。私有授权正负控必须在
`restore-cutover.sh` 撤销旧凭据、重放仍生效的治理限制**之后**，用恢复目标上的正常登录接口
新签发短期会话执行：

```sh
bash scripts/verify-restore.sh --env yaji-restore.env --backup <dir> --project <new-project> \
  --compose <release>/docker-compose.yml --auth-verify \
  --private-work-id wk_... --owner-id usr_... \
  --base-url "$YAJI_PUBLIC_ORIGIN" --session-file /run/secrets/recovered.cookies \
  --admin-session-file /run/secrets/recovered-admin.cookies \
  --json --report /run/ar6/verify-auth.json
```

约束（fail-closed）：

- 必须传入 `--private-work-id`、`--owner-id` 和 `--session-file`。授权阶段默认使用配置中的 HTTPS 公开地址，显式指定的 `--base-url` 必须与其一致。
- 属主同时是管理员时可省略 `--admin-session-file`。否则由管理员在恢复实例另行登录，传入第二份 Netscape 会话文件。每份都必须是本人所有的 0600 或 0400 普通文件，不能是符号链接。
- 先核对数据库中该作品的实际 `owner_id == --owner-id`，不匹配/作品不存在即 FAIL；
- 通过恢复目标已启用的登录方式重新登录，`/api/me` 用户必须等于 `--owner-id`；
- 私有作品 owner 访问=200、匿名访问=404；不使用生产 Cookie、不注入数据库会话；
- 管理员必须能访问 `GET /api/admin/overview`。核对后经 `POST /api/auth/logout` 逐一撤销用于演练的会话，并验证原 Cookie 返回 401。
- 凭据不写入证据/报告/标准输出；证据只留 HTTP 码、ID、计数。

### 3.3 恢复后核对矩阵（verify-restore.sh，fail-closed）

| 检查 | 阶段 | 方式 | 失败/不确定处理 |
|---|---|---|---|
| 目标 project | 快照 | 每个容器 `Project` label == `--project` | FAIL |
| 目标卷/挂载 | 快照 | 实际卷 driver/options/label/mountpoint + 容器 Destination | FAIL |
| 实例健康 | 快照/授权 | `GET /healthz` = 200 且**顶层 `status=ok`**；`instance` 与渲染配置一致；database/objectStorage/migrations 依赖 ok | degraded/unhealthy 一律 FAIL（200+degraded 不得 PASS） |
| migration head | 快照/授权 | 容器内 `yaji-admin migrate-status -json`：`appliedHead==metadata.migrationHead`、`pending=0`、无 checksum 异常 | FAIL；升级恢复可显式 `YAJI_RESTORE_ALLOW_MIGRATION_HEAD_DRIFT=1` |
| 全量版本对象 | 快照 | 容器内 `yaji-admin verify-storage -json`：全部 work_versions，分列 missingDist/Manifest/Files、无清单、预算耗尽、SHA/大小、引用漂移；`totalVersions==metadata.workVersions` | FAIL（完整性）/INCOMPLETE（预算/无清单）；均非零 |
| P2 表计数 | 快照 | works/versions/issues/reports/notifications/audit/blobs/uploads 精确等于 metadata | FAIL |
| P3 数据 | 快照 | baseline 精确；原始事件/日聚合 >= 备份；analytics_job_state aggregate/cleanup 存在 | FAIL |
| 对象私有权限 | 快照/授权 | 授权读取由 verify-storage 验 SHA；RustFS 匿名对象 GET 与匿名 LIST 均必须 403/401 | FAIL |
| 管理员登录 | 授权 | 使用恢复目标的管理员新会话访问管理端须返回 200，退出后须返回 401 | FAIL |
| 私有双路径 | **授权** | 显式 workId/owner；正常登录新会话 owner 200、匿名 404；logout 后 Cookie 401 | FAIL/INCOMPLETE；阶段 1 明确标记 DEFERRED，不算 INCOMPLETE，但未完成阶段 2 不得切流 |

阶段 1 退出码：`0=PASS（含授权 DEFERRED）`、`1=FAIL`、`3=INCOMPLETE`、`2=用法/前置错误`；
阶段 2 退出码：`0=PASS`、`1=FAIL`、`3=INCOMPLETE`、`2=用法/前置错误`。
**GA 验收必须完成两阶段；缺任一阶段不得切流，也不得用 `--skip-verify` 兜底。**

### 3.4 切流门禁（restore-cutover.sh）

恢复实例通过阶段 1 后仍不得直接切流。必须先按独立变更/审计记录完成治理对账，再执行：

```sh
bash deploy/release/restore-cutover.sh --env yaji-restore.env --project <new-project> \
  --backup /srv/yaji-backup/2026-12-24 --schema head43 \
  --changes /srv/yaji-cutover/changes.json [--expect-head 43] \
  [--expected-instance <id>] [--base-url http://127.0.0.1:PORT] \
  [--execute] [--json-report /run/ar6/cutover-report.json]
```

- **默认 dry-run，零写库**：只做只读校验并打印将执行 SQL 节选；`--execute` 才在单个
  PostgreSQL 事务内执行撤销+治理重放，任一目标未命中/终态不满足整体回滚；
- **写前绑定备份证据**：`postgres.dump`/`rustfs-data.tar.gz` 的实际 SHA-256 必须等于 metadata；
  当前版本备份的 `migrationHead` 为 43，须与 `--schema`、`--expect-head` 及实际目标一致。历史 M2 快照使用匹配的旧版和 `head40`。
- **写前绑定目标**：compose project label、实际数据卷 driver/options/project label、容器实际挂载、
  `/healthz` 实例 ID、实际 PG head；错项目/错实例/错卷/错 head 在任何写入前拒绝；
- **schema 门禁**：head16 只撤销 head16 存在的表/view，且不得要求 `upload_grants`/
  `notification_outbox` 等 0017 新表；head17/18/19 校验各自迁移标记（0017 表/列，
  0018 `upload_orphan_objects.claimed_at/claim_token`，0019 `notification_outbox.suppressed_at`
  与 status=suppressed 约束）。head40 起核对身份表，head42 起另核对身份、客户端、收件与撤销表，head41 起核对 `delegation_tokens` 与 `delegation_proofs`。head43 额外核对 `user_identities.retired_at`。未登记版本和高于 43 的版本均拒绝。
- **变更单/对账必填**：缺 `--changes`、`reconciliation.missingRecords=true`、空变更集又未
  `verifiedZeroChanges=true` + `evidenceRefs` 一律拒绝；缺记录不等于零变更；
- **结果不明不补做**：`reconciliation.unresolvedOperations` 只登记、不执行；报告
  `unresolvedNotReplayed`；
- 撤销范围：sessions / oauth_tokens / oauth_codes / download_tickets / preview_tickets /
  未完成 uploads。head17 起另撤销 upload_grants，head40 起清除在途 OIDC 事务，head41 起另撤销内置令牌。保留证明去重记录和撤销历史，不手改 `schema_migrations`。
- 重放 kind：`work_takedown`、`work_private`、`work_download_disabled`、`version_takedown`、
  `version_withdraw`、`user_disable`、`admin_demote`、`approval_cancel`；每项必须命中恰好 1 行，
  且重放后仍须有 ≥1 个 `role=admin,status=active` 账号。
- head42 起，本脚本在核验过的 app 容器执行只读 `yaji-admin restore-admin-check`，按当前登记、来源模式、Web 准入、绑定和本地凭据状态判断。预演剔除计划停用和降权的成员，执行时锁表复核，提交后再查。命令缺失或配置与运行登记不符时保持隔离。历史镜像使用同版工具恢复，在升级后执行新检查和阶段 2。通过预检仍需实际验证外部登录。

`changes.json`（最小结构；`backup` 必须与实际备份一致）：

```json
{
  "cutoverId": "2026-12-24T...Z",
  "backup": {"postgresDumpSha256": "…", "rustfsDataSha256": "…", "migrationHead": 43, "createdAt": "…"},
  "reconciliation": {
    "scope": "works/versions/users/approvals/sessions/oauth/delegation_tokens/delegation_proofs/tickets/uploads",
    "recordsSource": "独立审计+变更单",
    "missingRecords": false,
    "verifiedZeroChanges": false,
    "evidenceRefs": ["audit:…", "change-ticket:…"],
    "unresolvedOperations": [{"operationId": "op_…", "reason": "outcome_unknown"}]
  },
  "changes": [{"kind": "work_takedown", "workId": "wk_…", "reason": "…"}]
}
```

执行成功后仍需运行同版 `verify-install.sh` 与阶段 2 授权核对，并由独立评审核对
变更单/审计/镜像 SHA；脚本不切流量、不改 env。

### 3.5 历史两条恢复路径（仅针对旧包，M2 见上文）

| 路径 | 包/数据 | 验证点 |
|---|---|---|
| **A：head16 旧包** | 旧完整包（`0.1.0-oldfull`，head16）安装 → 合成数据/治理 fixture → 旧包 `backup.sh` → 旧包 `restore.sh` 到全新 project → 旧 `verify-install/verify-restore` → repo `restore.sh` 二次恢复（自动快照核对，无 owner Cookie）→ `restore-cutover --schema head16` | head16 不要求 0017 新表；负控（错项目/未知 head/摘要不符/缺证据/错实例）通过；旧凭据/票据/治理不复活 |
| **B：候选包** | 候选包安装（实际 head 17/18/19）→ 合成数据 → 候选 `backup.sh` → 候选 `restore.sh` 到全新 project → repo 快照核对 → `restore-cutover --schema head<实际>` | 撤销/重放按实际 head；已迁移库拒绝旧镜像回滚（实际 head > 旧包可读 16）；新 RC 复跑用同一脚本 |

可复跑演练（只在隔离 project/随机端口/独立卷；证据新 run ID、脱敏；结束清理）：

```sh
bash scripts/ar6-restore-drill.sh head16 --run-id <new-id>
bash scripts/ar6-restore-drill.sh candidate --package /srv/unpacked/yaji-release-<new-rc> --run-id <new-id>
```

head16 路径实测证据：[`ar6-a-20261203T122837Z/result.txt`](verification/agent-cc-codex-2026-12-03/evidence-candidate/upgrade-restore/ar6-a-20261203T122837Z/result.txt)
（旧包安装/备份/恢复/旧 verifier、repo 二次恢复自动快照核对、head16 cutover 正负控与 execute、
阶段 2 授权核对、旧凭据/治理负控、RPO/RTO、清理均 PASS）。

候选路径 head17 调试证据（当前 RC，非最终 head19）：
[`ar6-b-20261203T124030Z/result.txt`](verification/agent-cc-codex-2026-12-03/evidence-candidate/upgrade-restore/ar6-b-20261203T124030Z/result.txt)
（feature switch 23+6+6 PASS、候选 backup/restore、head17 cutover、阶段 2、PUT 授权/旧凭据负控、
已迁移库拒绝旧镜像、清理 residual=0）。**最终结论待 lead 用 head19 新 RC 复跑同一脚本**；
脚本已按实际迁移 head 自适应 `--schema head17|head18|head19`。

新 RC（head19）复跑与预期：

```sh
bash scripts/ar6-restore-drill.sh candidate --package /srv/unpacked/yaji-release-<new-rc> --run-id b-<new-id>
# 预期断言：
# 1) install identity head=19；cutover 自动使用 --schema head19 --expect-head 19；
# 2) cutover 校验 0018 upload_orphan_objects.claimed_at/claim_token、
#    0019 notification_outbox.suppressed_at 与 status 约束含 suppressed；
# 3) backup metadata head=19；rollback-refusal 明确“实际 head=19 高于旧包可读 head16”；
# 4) result.txt=PASS、commands.log 无 FAIL、cleanup residualContainers/Volumes/Networks=0、
#    redaction-scan 实际秘密命中=0。
```

### 3.6 治理对账与“不复活”

- 从**独立保留**的变更单/审计记录核对备份点之后发生的停用、角色/注册权限收窄、下架/转私/
  关下载/隔离/撤回、审批撤销/消费；分别记录“有变更并重放”和“已核实零变更”，
  缺记录不得当零变更；
- 备份后业务写入按 RPO 记入丢失/待对账范围；结果不明的旧操作只登记，不自动重试，
  不改键掩盖不确定性；
- 切流后复核旧 Cookie/OAuth access/refresh/授权码/下载与预览票据/未完成上传/PUT 授权全部失效，
  已撤销/已消费审批不复活，停用/降级账号不能恢复旧权限，且至少保留一个合法活跃管理员。

### 3.7 已知历史数据缺口（不得当 PASS）

历史 0016 之前的备份可能存在 `blobs` 行缺失/引用漂移或“无 dist/manifest 的遗留版本”。
`verify-storage` 现按**全量版本**清单报告（不再只筛选 10/102 个有 dist+manifest 的版本），
遇到以下情况返回 FAIL/INCOMPLETE 并列出受影响版本/公开作品：

- `missingBlobRows` / `refCountDrift`（含低计数共享对象）；
- `missingDist` / `missingManifest` / `missingFiles`（对象缺失或 SHA/大小不符）；
- `noArtifactsVersions`（无清单的遗留版本）；
- `budgetExhausted` / `unverifiedVersions`（覆盖不完整）。

实测（只读恢复到隔离项目重跑本工具，`~/yaji-backups/p4-preupgrade-v2-20261202T085831Z`，
migration head 15→16，隔离 project 已清理，核心表计数 73/102/2/22/2/274 与备份一致）：

| 指标 | 实测 |
|---|---|
| totalVersions | **102**（全量，非仅 10 个有 dist+manifest 的版本） |
| versionsWithArtifacts / WithoutArtifacts | 10 / **92**（无 dist/manifest 的历史遗留版本） |
| objectsChecked | 37（有制品版本的 dist+manifest+files） |
| missingBlobRows / refCountDrift | **22 / 6** |
| publicImpact（公开且已发布且缺清单，按本工具口径） | 11 个版本 / 8 个公开作品 |
| 退出码 | **1（FAIL）**，不得当 PASS |

独立评审记录的“22 个缺行摘要 / 6 个公开作品”与本工具全量清单一致；`noArtifacts` 92 包含无
dist/manifest 的 draft/历史版本，`publicImpact` 按“公开且已发布且缺清单”统计（含多版本作品）。
处理顺序：先离机比对备份与原始 SHA，确认缺失范围；按受控重传/迁移修复对象与 blobs 行，
**不得靠删除对象或伪造计数变绿**。历史公开版本缺口须单独评估公开可访问性并记录接受人。

### 3.8 恢复隔离负控

M3 可在仓库根执行 `python3 -B scripts/test-restore-preflight.py`。需要本机 Docker Compose 和已加载的 `yaji-app:local` 镜像，其他本地镜像可用 `YAJI_TEST_APP_IMAGE` 指定。脚本用合成配置对开发及发行模板分别执行 `--preflight-only`，覆盖正常连接、TLS、错库、错误端口、连接参数覆盖、主机映射和委托误开。全程不启动容器或写入数据库。

| 场景 | 期望 | 实测 |
|---|---|---|
| 正常渲染（基线） | preflight exit 0，零资源 | PASS |
| postgres bind mount | 首次写入前拒绝，无容器/卷 | PASS |
| external 卷 / `name` 覆盖 / driver_opts | 拒绝 | PASS |
| 挂载 target 错误 | 拒绝 | PASS |
| 目标已有同名数据卷 | 拒绝 | PASS |
| 损坏 dump（截断） | restore 非零；单事务回滚后 public 表=0、无 schema_migrations；源备份 SHA 不变 | PASS |
| 停 S3 / healthz degraded | verify 非零（不得 200+degraded PASS） | PASS |
| 缺 `--auth-verify` workId/owner/登录材料 | 阶段 2 退出 2，不得 PASS | PASS |
| 显式 workId 不存在/owner 不匹配 | 阶段 2 FAIL/INCOMPLETE | PASS |
| 无清单遗留版本 / 预算耗尽 | verify-storage INCOMPLETE、非零 | PASS |
| cutover 错目标/未知 head/摘要不符/缺变更单/missingRecords/错实例 | 首次写入前拒绝（exit 2） | AR-6 演练证据 |
| cutover dry-run（显式+auto） | 写入相关表计数/审计签名不变 | AR-6 演练证据 |

可复跑离线负控：`bash scripts/migration-drill.sh --restore-guards`（正常预检 0；bind/external/name/target/已有卷均写入前拒绝且零容器/零卷）。

## 4. 密钥与配置的独立保管（恢复时重新注入）

- `YAJI_DB_PASSWORD`、`YAJI_S3_ACCESS_KEY`、`YAJI_S3_SECRET_KEY`；
- `YAJI_SESSION_SECRET`（轮换使签名的 OAuth state 失效，不撤销数据库中的会话、授权码或 OAuth token）；
- oiam 密钥、Git 服务账号（如导入需要）；
- 内网 CA 私钥与反向代理 TLS 证书私钥；
- 经复核的管理员平台 issuer、UUID 与准入清单。

建议放入组织秘密管理/加密介质，备份目录与应用配置分开授权。

## 5. 失败处置

1. **摘要不匹配/备份损坏**：不要恢复；从离机副本重取，核对 `metadata.json` 两项 SHA-256。
2. **恢复中途失败**：目标项目保留现场；不得对已有卷重复 `restore`（脚本会拒绝）。用新项目名重试，
   或清理该**新项目**专用卷后重来（不得清理现有 yaji）。
3. **快照核对失败**：保留实例与日志；按 FAIL 项处理（最常见：对象快照不完整、head 不一致、
   表计数/哈希不一致）。
4. **授权核对失败**：不得切流；检查显式 workId/owner、fixture 账号状态、恢复实例入口；
   禁止用注入会话/Cookie/`--skip-verify` 伪造 PASS。
5. **cutover 拒绝/回滚**：核对备份摘要/目标 project/实例/实际卷/预期 head/变更单/对账记录；
   保持隔离，修复后重跑 dry-run，再 `--execute`。
6. **恢复实例启动不健康**：检查 postgres/rustfs health、镜像版本与 env；确认公网/源 Gitea
   不可达是验收要求。
7. 恢复与升级不得同时进行；恢复前确认没有进行中的迁移/清理任务。

## 6. RPO/RTO 与演练

- **RPO**：数据回到备份点；备份点之后的业务写入不在快照内。演练必须记录：停写点、
  最后确认写入、备份点、备份后丢失/待对账写入与对账范围。不能用“相对备份点一致”
  写成实际零数据损失。
- **RTO**：分阶段计时——备份、恢复（PG 导入+对象解包+启动）、快照核对、治理/撤销切流、
  授权核对、`verify-install`；给出从停写/故障起点到“可提请切流”的完整 RTO，并单列停写时长。
  不含人工决策/评审时间。实际以隔离演练实测为准。
- **规模基线**：目标量级不足时可按磁盘约束降到 200 作品/200 版本/≥300 对象演练，但必须
  明确标注“隔离基线，非目标容量承诺”；不得用旧小样本冒充目标容量。
- 每次 GA/升级前必须做一次“真实备份 → 全新项目恢复 → 两阶段核对 → cutover 门禁 → smoke”；
  证据放 `docs/verification/` 下新 run ID 目录，不覆盖旧证据。
- 最近 head16 实测（[`ar6-a-20261203T122837Z/rpo-rto.json`](verification/agent-cc-codex-2026-12-03/evidence-candidate/upgrade-restore/ar6-a-20261203T122837Z/rpo-rto.json)）：
  隔离基线 218 作品/221 版本/667 blobs/680 对象；停写窗口 54 次写入尝试、接受 0；
  备份 21.53s、恢复 36.19s、快照核对 4.49s、cutover 1.55s、授权核对 2.73s、verify-install 0.63s；
  从停写/演练起点到可提请切流 **117.5s**；最后确认写入与备份点间隔 17.0s（该窗口无其它已确认写入，RPO 仍以备份点计）；备份后业务写入
  恢复后不存在（只记录、不自动重做）。该数字是本机隔离基线，**不是目标容量/生产 RTO 承诺**。
- 候选新 RC（head 由包决定）复跑 `bash scripts/ar6-restore-drill.sh candidate --package <解包目录> --run-id <new-id>`；
  cutover schema 从实际迁移 head 自适应（head17/18/19），旧镜像回滚仍按实际 head >16 拒绝。
- 定期（至少每季度）演练恢复到全新项目，确认密钥可从独立保管注入。

## 7. 限制

- 文件级卷快照绑定 Docker 卷；非 Docker 存储需改用对象存储级复制并重新验收。
- 不保证与外部 Gitea/oiam 状态一致；不包含源 Gitea 仓库历史。
- 票据行随备份恢复，旧下载/预览票据在切流撤销前可能仍有效。`yaji-admin cleanup` 只处理过期项，
  不能作为即时撤销证明；切流门禁单独撤销并做负控。
- `verify-storage` 默认不限制版本数（全量清单）；`--object-limit` 仅限制对象读取预算并显式
  报告预算耗尽；GA 验收建议 0（不限）或记录覆盖范围。
- 缓存、离线镜像和已下载文件不能被恢复/撤销流程即时追回；按分发/镜像文档的可度量窗口接受。
- 恢复实例的入口必须保持隔离；脚本 PASS 不代替人工切流批准。

## 8. 远程 MCP 候选（0017/0018/0019）恢复补充

- 备份包含 `oauth_tokens.resource`、`oauth_codes.resource`、`uploads`（mode/completion/consumption/
  state 期限）、`upload_slots`、`upload_grants`、`upload_orphan_objects`（0018 加 claim 列）、
  `notification_outbox`（0019 加 suppression 列）。恢复后这些状态与快照一致，但**授权资格
  不得随快照倒退**。
- 切流前在恢复实例执行 `restore-cutover.sh`：撤销全部 OAuth access/refresh、未消费授权码、
  Web 会话、下载/预览票据、未完成上传和未消费 PUT 授权（head17/18/19）；保留操作/审计/
  已提交版本历史。`yaji-admin cleanup` 只处理过期项，不能替代即时撤销。
- 用恢复实例新登录凭据做正、负控：旧 Bearer/Cookie/票据/PUT 授权均失败，新凭据可正常
  读、上传、发布；私有路径必须使用显式 workId/owner 与恢复目标新签发短期会话。
- 从独立保留的变更/审计记录复核快照之后的停用、角色/注册权限收窄、下架/转私/关下载/
  隔离/撤回及审批撤销；无法核实的对象或范围保持关闭，不开放匿名分发或镜像同步。
- 恢复核对完成前不得把 `verify-storage`/`verify-restore` 的 PASS 当成切流许可；证据必须绑定
  恢复实例的实际 head（16/17/18/19）与候选镜像。
- **回归开关演练：** 新上传模式默认关闭 → 启用 → 有在途授权时再次关闭；确认不再接受新写、
  在途授权按契约处置（签发/字节/完成/消费拒绝，状态/回执可读）、旧 Web/Agent 与已发布版本
  不受影响；开关不回退已创建版本、不改 head。
- 具体实测与残余风险见 `docs/verification/agent-cc-codex-2026-12-03/` 下 AR-6 证据目录。
