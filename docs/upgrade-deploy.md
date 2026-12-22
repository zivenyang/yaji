# 雅集 · 发行包升级与回滚（GA Runbook）

> M2 请优先按[平台身份与恢复](m2-identity.md)执行。使用 0040 快照和全新项目。旧版演练记录保留作历史参考。恢复后先核对撤销和治理记录，再用新签发的雅集测试会话验收。

**状态：** P4 GA 初稿（2026-12-02）。适用对象：内网离线发行包 `yaji-release-<version>-<arch>`。
配套脚本（在发行包根目录）：`upgrade.sh`、`rollback.sh`、`backup.sh`、`restore.sh`、`verify-restore.sh`、`verify-install.sh`。
**核心原则：备份先行；迁移只增；镜像回滚与数据回滚分开决策。**

## 0. 两个层次的回滚（不要混淆）

| 层次 | 内容 | 自动化 | 适用 |
|---|---|---|---|
| 镜像回滚 | `yaji.env` 版本切回旧包 + 旧 compose 启动旧镜像；只读健康/smoke | `rollback.sh` 自动尝试 | 仅当实际迁移 head 与目标旧包兼容；只增迁移也不保证旧二进制可以启动 |
| 数据回滚 | 用预升级备份恢复 PostgreSQL + RustFS 到**全新项目**，再切反向代理/端口 | 人工决策 + `restore.sh` | 迁移不兼容、数据损坏、新版本写入导致回退不安全 |

**禁止**在旧实例上直接覆盖数据卷做“试回滚”——会破坏唯一可用的现场。数据回滚一律恢复到新项目，
核对后再切流量；旧实例与备份保留到观察期结束。

## 1. 升级前置条件

1. 新旧两个发行包都已解包并保留：`/srv/releases/yaji-release-<old>`、`/srv/releases/yaji-release-<new>`；
   旧包目录是回滚锚点，**升级稳定前不得删除**。
2. 新包 `docker load -i images.tar.gz` 完成；`install.sh --check` 通过（镜像 ID/架构/SHA256SUMS/弱秘密/compose）。
3. 运维控制位置（不在 Git 工作区、不放到公开共享盘）有足够空间放预升级备份；
   `yaji.env` 中已配置 `YAJI_BACKUP_DIR` 或显式传 `--backup-dir`。
4. 已通知并设置停写窗口：备份期间 app/frontend 停止，RustFS 在快照时停止；备份脚本会重启服务。升级期间应由入口维护门禁继续阻止公开写入，直至候选校验通过。
5. 记录当前版本与健康基线：`bash verify-install.sh --env yaji.env`（应为 PASS 全绿）。

## 2. 升级顺序（固定，不允许跳步）

```sh
cd /srv/releases/yaji-release-<new>
bash upgrade.sh --env yaji.env \
  --from-release-dir /srv/releases/yaji-release-<old> \
  --backup-dir /srv/yaji-backup/pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ)
```

`upgrade.sh` 内部顺序（失败即中止；自动换回镜像不等于自动回滚数据）：

1. 校验新包 `SHA256SUMS`、VERSION、架构、4 个镜像 image ID/digest；
2. 校验旧包与旧镜像仍在（回滚锚点）；确认 `yaji.env` 版本 == 旧包版本；
3. 用**新镜像**只读执行 `yaji-admin migrate-status -json` 与 `migrate-plan -json`；预检失败即中止。通过后将证据保存到备份目录的 `upgrade-evidence/`；
4. 调用包内 `backup.sh` 生成预升级备份；**备份失败直接退出**，不更新配置、不启动新镜像；
5. 原子更新 `yaji.env` 的 `YAJI_RELEASE_VERSION`（保留 `yaji.env.bak-pre-upgrade-<UTC>`，权限 600）；
6. `docker compose up -d --pull never --no-build`，由 `yajid` 启动时执行只增迁移；
7. 等待 postgres/rustfs/app/frontend 健康；
8. 使用同版 `verify-install.sh` 做严格只读 smoke，任何失败或未核对项均不算通过。

预期证据（全部写入报告）：

```text
backup.sh exit 0；备份目录含 postgres.dump/rustfs-data.tar.gz/metadata.json
yaji-admin migrate-plan exit 0（或明确警告不支持）
compose up exit 0；4 容器 healthy
verify-install.sh exit 0：报告所有同版检查，无 FAIL 或 SKIP
```

### 2.1 升级后人工核对（在 smoke 之外）

- 管理员登录 → 工作台 → 既有作品/版本仍在；固定版本 ID 可查询、下载。
- P2/P3 数据：Issue、举报、通知、统计页面可打开且数字非空（用备份前记录的行数核对，
  `metadata.json` 的 tableCounts 由 data-ops backup.sh 提供）。
- 预览站：主站详情页 iframe 可加载预览（CSP `frame-src` 与预览站 `frame-ancestors` 都需允许）。
- 浏览器 console 无 CSP violation、无 4xx/5xx 资源；`/healthz` `status=ok`。
- 观察期建议 ≥ 一个业务日；期间保留旧包目录与预升级备份。

## 3. 仅镜像回滚（迁移 head 兼容时）

先按 [迁移与回滚 Runbook §4](upgrade-rollback.md#4-回滚) 确认实际 head。P4 迁移器拒绝目标二进制未内置的已应用版本；发现此情形直接前滚修复或转第 4 节，不尝试在新库反复启动旧镜像。

```sh
cd /srv/releases/yaji-release-<current>
bash rollback.sh --env yaji.env \
  --from-release-dir /srv/releases/yaji-release-<old> \
  --backup /srv/yaji-backup/pre-upgrade-<UTC>
```

行为：
1. 校验旧包 SHA256SUMS + 旧镜像 image ID/架构；
2. 校验旧 compose 可渲染；检查备份文件存在（仅引用，不自动恢复）；
3. `yaji.env` 版本切回旧版本（保留 `.bak-pre-rollback-<UTC>`）；
4. 旧 compose `up -d --pull never --no-build`，等待健康；
5. `verify-install.sh` 复核（`--skip-smoke` 只能用于演练，不能作为 PASS 证据）。

若回滚后 smoke FAIL：保留现场，走第 4 节数据回滚，不要继续反复重启。

## 4. 数据回滚（迁移不兼容/数据损坏，人工决策）

只增迁移不等于可降级。无法在当前 head 上启动旧包而又必须退回，或数据需要恢复到已知良好状态时，走数据回滚。例如：

- 新迁移已提交，旧包拒绝当前 head，且无法用同 head 的修复镜像前滚；
- 新镜像启动时迁移失败且无法前滚；
- 新版本写入导致旧版本无法正确读取（字段语义变化、数据被改写）；
- 备份/迁移校验和异常，需要回到已知良好状态。

恢复到全新项目，不覆盖原实例。将入口置于维护状态，按实际 project 停写；不要执行 `down -v`。新恢复项目使用独立卷、端口和实例 ID，并绑定与备份 head 匹配的发行包版本/compose；确认调试口、后台运维任务和公网入口不会写入或访问恢复目标。

**分支判定：** 先用旧镜像/迁移器只读探测实际 DB head。实际 head 兼容旧包（如 head16 旧包 vs
head16 库）才允许“同 head 镜像回退”；已迁移到 17/18/19 或无法确认兼容时，只能按升级前备份
恢复到**新隔离实例**并绑定匹配旧包的发行物；未知更高 head 一律阻断。

现行脚本的**两阶段恢复 + 切流门禁**示例（变量由变更单指定；全部在隔离 project/随机端口/
独立卷执行，不覆盖原实例）：

```sh
# 阶段 1：恢复到全新项目（自动跑只读快照核对；不读取 owner Cookie）
bash "$RECOVERY_TOOLS/restore.sh" --env "$RESTORE_ENV" --backup "$BACKUP_DIR" \
  --project "$RESTORE_PROJECT" --compose "$MATCHING_RELEASE/docker-compose.yml" --keep-on-failure
bash "$RECOVERY_TOOLS/verify-restore.sh" --env "$RESTORE_ENV" --backup "$BACKUP_DIR" \
  --project "$RESTORE_PROJECT" --compose "$MATCHING_RELEASE/docker-compose.yml" \
  --json --report /run/ar6/verify-snapshot.json

# 独立变更/审计对账：生成 changes.json（backup 摘要/head、reconciliation、changes、
# unresolvedOperations）。缺记录/缺证据保持隔离，不得当零变更。
bash "$RECOVERY_TOOLS/restore-cutover.sh" --env "$RESTORE_ENV" --project "$RESTORE_PROJECT" \
  --backup "$BACKUP_DIR" --schema head40 \
  --changes /run/ar6/changes.json --json-report /run/ar6/cutover-dryrun.json
bash "$RECOVERY_TOOLS/restore-cutover.sh" ... --execute --json-report /run/ar6/cutover-report.json

# 阶段 2：治理对账/撤销后，用恢复目标正常登录新签发的短期会话跑授权正负控
bash "$RECOVERY_TOOLS/verify-restore.sh" --env "$RESTORE_ENV" --backup "$BACKUP_DIR" \
  --project "$RESTORE_PROJECT" --compose "$MATCHING_RELEASE/docker-compose.yml" --auth-verify \
  --private-work-id wk_... --owner-id usr_... \
  --base-url "$YAJI_PUBLIC_ORIGIN" --session-file /run/secrets/recovered.cookies --json --report /run/ar6/verify-auth.json
bash "$MATCHING_RELEASE/verify-install.sh" --env "$RESTORE_ENV" --project "$RESTORE_PROJECT"
```

任一步 `FAIL`/`INCOMPLETE` 都不能继续切流；缺少核验材料保持隔离，不能跳过，也不能用
`--skip-verify`、注入数据库会话或生产 Cookie 兜底。密钥/CA 不在备份内，由运维受控注入；
旧 `.env`/Cookie 不进共享目录。切流门禁默认 dry-run 零写，`--execute` 在单事务内撤销旧凭据
并重放仍生效的治理限制；错目标/未知 head/摘要不符/缺变更单/缺记录一律在首次写入前拒绝。
具体见[远程 MCP 候选的恢复门槛](verification/agent-cc-codex-2026-12-03/ROOT-CAUSE-AND-FIX-PLAN.md#31-迁移停用回滚与恢复)
与 [backup-restore.md](backup-restore.md)。

## 5. 失败处置矩阵

| 失败点 | 现象 | 处置 |
|---|---|---|
| 新包校验失败 | SHA256SUMS/image ID/架构不一致 | 重新 `docker load` / 更换介质；不得绕过校验 |
| 旧包缺失/旧镜像被清理 | rollback 锚点不可用 | 立即停止升级，先恢复旧包介质；否则只能依赖备份恢复 |
| migration-plan/status 失败 | 新镜像不支持、迁移历史异常或 DB 不可达 | 升级中止，修复原因后重新预检；不修改运行配置 |
| 备份失败 | 无预升级备份 | 升级中止；修复空间/权限后重跑，禁止 `--skip-backup`（仅演练） |
| 启动失败 | compose up 非零 | 查实际迁移 head 和日志，保留备份；仅 head 兼容才回滚镜像，否则前滚或数据恢复 |
| 健康超时 | 容器 unhealthy/restarting | 记录 `/healthz`/日志，按 incident runbook 判定依赖或 head 问题；不循环换镜像 |
| smoke FAIL | verify-install 非零 | 阻止切流，按实际 head 决策；不能把未完成的自动回退当成功 |
| 迁移失败且旧版本不兼容 | 新版本起不来、旧版本数据异常 | 数据回滚（第 4 节），不要反复 up |

## 6. 证据与记录

每次升级/回滚在变更单记录：新旧版本与 image ID、git commit、备份路径与 `metadata.json`、
`upgrade-evidence/summary.txt` + `migrate-plan.json`、四条命令的退出码、`verify-install.sh` 输出、
人工核对结果、观察期结束时间与签字人。证据不含任何密码/Cookie/Bearer/私钥。

## 7. 已知限制（P4 GA 签署时必须一并说明）

- 本轮隔离演练使用**同一镜像的不同 tag** 模拟新旧版本（布局/流程验证），未验证跨真实旧版本
  的 schema 迁移；迁移演练由 data-ops/qa-e2e 的 P2→P3→P4 fixture 覆盖。
- 因构建机磁盘/时间限制，本轮未生成含 `images.tar.gz` 的完整发行包；`release-build.sh`
  的镜像打包路径需在发布构建机（有足够磁盘）实跑一次并留存 SHA256SUMS。
- nginx CSP 已实测响应头、`nginx -t` 与 envsubst 精确 `frame-src`；**浏览器 console 无 CSP violation
  的实测**仍需在 QA 浏览器矩阵补做（含预览 iframe、Studio 内联样式）。升级旧包时注意：frontend
  镜像必须随新包重建（nginx 配置为模板），旧 frontend 镜像不能直接配新 compose。
- 数据回滚依赖 data-ops 的 `verify-restore.sh` 与恢复核对；本文件不替代其恢复演练证据。

## P1-01 复评整改记录（2026-12-02）

- `upgrade.sh` 兼容基线 **4 列** `images.manifest.tsv`（4 列 RepoDigest 形式明确标记“不可验证”，app/frontend 必须为 sha256 image ID 才继续）与**旧包无 verify-install.sh**。
- 备份锚点改为**实际运行容器镜像 + 实际数据卷**（app/frontend image ID、postgres/rustfs 真实卷），用旧 compose+旧镜像调用 backup.sh，并在备份后校验旧栈恢复/镜像未变。
- 迁移预检（新镜像 `migrate-status/migrate-plan`）**失败即停止**；旧库 `unrecordedChecksums` 按“旧库预期、启动迁移自动回填”处理（否则 P2/P3 老库无法升级）；checksum/name mismatch、unknownApplied、migration lock 继续阻断。
- 切换前锁定 env 哈希与新旧 image ID；启动后核对实际运行 Image ID；任一失败自动回退 env+旧镜像，并用旧 verifier 或内置 legacy smoke 验证回退；回退失败明确要求按备份恢复。
- 实测：基线格式包（head 15）→ 候选（head 16）升级 exit 0、严格 smoke PASS 15/0；回滚 exit 0、旧 Image ID 绑定 PASS、healthz 200/ok。证据 `docs/verification/p4/remediation-release-20261202T133130Z/`。
- 未完成：自动回滚失败演练、完整 `images.tar.gz`、隔离 TLS PostgreSQL public smoke（见同目录 README 的 BLOCKED 与复现步骤）。

## 8. 远程 MCP 候选（0017/0018/0019）升级、恢复与启用门禁

- **候选迁移 head 由包决定，当前候选范围为 17/18/19。** 0017（resource 绑定/上传新模式）、
  0018（上传对象回收 claim 字段，只加列）、0019（通知抑制列/状态，只加列与约束）均只前滚；
  旧包（内置 head 16）连接 17/18/19 库会被迁移器拒绝，不能仅凭“只增迁移”换回旧镜像。
  失败时按实际 head 前滚修复，或用升级前备份恢复到**新隔离实例**并绑定匹配旧包的发行物。
- **新上传模式默认关闭（`YAJI_UPLOAD_PUT_GRANT_ENABLED=false`）。** 升级本身不开启试点；
  候选验收通过后由变更单显式开启。关闭只停新模式创建/签发/字节/完成/消费，读状态/回执与
  旧 Web/旧 Agent 模式保留；开关不回退已创建版本、不改 head。
- **升级前预检：** 新镜像 `yaji-admin migrate-plan -json` 的 `pending` 必须覆盖包内实际待应用
  迁移（0017/0018/0019 按实际包），无 checksum/name/unknown 异常；预检失败即中止。升级前
  备份必须包含 PG 与 RustFS，并覆盖 `uploads`/`upload_grants`/`upload_orphan_objects`
  （含 0018 claim 列）/`notification_outbox`（含 0019 suppression 列）相关状态。
- **代理与限额同发布：** 外层 TLS 终止、内层 nginx 必须随候选 frontend 镜像提供 ingress
  专用 location（关闭 `proxy_request_buffering`，分片 10m/整包 100m，固定脱敏日志）；
  仅升级源站不构成分发修复完成。
- **启用前演练：** 隔离实例分别跑功能关闭 → 开启 → 有在途授权时再次关闭：关闭/再关闭时
  创建/签发/字节/完成/消费拒绝，状态/回执可读，旧 Web/Agent 与已发布版本可用；开启后
  单包+分片、撤销/停用、消费一次性、回收与清理命令 dry-run/execute 均符合契约。
- **回滚决策（候选起强制 head 门禁）：** `upgrade.sh` 在自动回退前用旧镜像只读
  `yaji-admin migrate-status -json` 探测实际 DB head；只有 `actual_head <= old_known_head`
  才允许启动旧镜像。实际 head 高于旧包或无法探测时 **fail-closed**，不启动旧镜像，保留现场
  并要求用匹配旧包的预升级备份恢复到新隔离实例；`rollback.sh` 同样在切换前执行该门禁。
  任意更高/未知 head 都不得按“兼容”处理。
- **恢复切流门禁（两阶段）：** 恢复实例通过快照核对后仍不得直接切流。必须提供
  `restore-cutover.sh --backup <dir> --schema head40 --changes <变更单>`
  （默认 dry-run 零写，`--execute` 单事务撤销+治理重放）；head16 路径不要求 0017 新表，
  head17/18/19 路径校验各自迁移标记列。变更单必须绑定备份摘要/head、包含独立对账记录；
  缺变更单、`missingRecords=true`、空变更集未声明 `verifiedZeroChanges+evidenceRefs` 一律拒绝；
  结果不明操作只登记不补做。执行后跑同版 `verify-install.sh` 与阶段 2 授权正负控
  （显式 workId/owner、恢复目标正常登录新短期会话、logout 撤销），并由独立评审核对证据。
- **RPO/RTO 与证据：** 记录停写点、最后确认写入、备份点、备份后丢失/待对账范围、恢复各阶段
  耗时、完整 RTO 与停写时长；200 作品/200 版本等缩小规模必须标注“隔离基线，非目标容量承诺”。
  证据使用新 run ID 目录、脱敏、不覆盖旧证据；资源清理可复核。
- **发行包绑定：** 最终演练/发布必须用同一候选提交构建的完整 `images.tar.gz` 发行包
  （VERSION/SHA256SUMS/image ID/RepoDigest/digest），不得用本地 layout-only 或宿主旧二进制
  替代；拒绝路径需用完整旧发行包验证。新 RC 的 B 路径复跑命令：
  `bash scripts/ar6-restore-drill.sh candidate --package <解包目录> --run-id <new-id>`；
  脚本从实际迁移 head 自适应 `--schema head<实际>` 并断言旧镜像回滚拒绝。
- **已跑证据（head17 调试包，非最终 head19）：**
  [`ar6-b-20261203T124030Z/result.txt`](verification/agent-cc-codex-2026-12-03/evidence-candidate/upgrade-restore/ar6-b-20261203T124030Z/result.txt)
  ——feature switch 23+6+6 PASS、候选 backup/restore、head17 cutover 负控+dry-run 零写+execute、
  阶段 2 授权核对、旧 Cookie/OAuth/票据/PUT 授权负控、已迁移库拒绝旧镜像、清理 residual=0。
  head16 路径证据见 [`ar6-a-20261203T122837Z`](verification/agent-cc-codex-2026-12-03/evidence-candidate/upgrade-restore/ar6-a-20261203T122837Z/result.txt)。
  **最终结论以 head19 新 RC 复跑同一脚本为准。**
