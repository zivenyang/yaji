# 雅集 · 发行包升级与回滚（GA Runbook）

**状态：** P4 GA 初稿（2026-12-02）。适用对象：内网离线发行包 `yaji-release-<version>-<arch>`。
配套脚本（均在发行包根目录）：`upgrade.sh`、`rollback.sh`、`backup.sh`、`restore.sh`、`verify-install.sh`。
**核心原则：备份先行；迁移只增；镜像回滚与数据回滚分开决策。**

## 0. 两个层次的回滚（不要混淆）

| 层次 | 内容 | 自动化 | 适用 |
|---|---|---|---|
| 镜像回滚 | `yaji.env` 版本切回旧包 + 旧 compose 启动旧镜像；只读健康/smoke | `rollback.sh` 自动 | P4 迁移只增（新增列/表/索引），旧二进制通常可继续运行 |
| 数据回滚 | 用预升级备份恢复 PostgreSQL + RustFS 到**全新项目**，再切反向代理/端口 | 人工决策 + `restore.sh` | 迁移不兼容、数据损坏、新版本写入导致回退不安全 |

**禁止**在旧实例上直接覆盖数据卷做“试回滚”——会破坏唯一可用的现场。数据回滚一律恢复到新项目，
核对后再切流量；旧实例与备份保留到观察期结束。

## 1. 升级前置条件

1. 新旧两个发行包都已解包并保留：`/srv/releases/yaji-release-<old>`、`/srv/releases/yaji-release-<new>`；
   旧包目录是回滚锚点，**升级稳定前不得删除**。
2. 新包 `docker load -i images.tar.gz` 完成；`install.sh --check` 通过（镜像 ID/架构/SHA256SUMS/弱秘密/compose）。
3. 运维控制位置（不在 Git 工作区、不放到公开共享盘）有足够空间放预升级备份；
   `yaji.env` 中已配置 `YAJI_BACKUP_DIR` 或显式传 `--backup-dir`。
4. 已通知停写窗口：备份脚本会短暂停止 app/frontend（以及快照时的 rustfs），写请求会失败。
5. 记录当前版本与健康基线：`bash verify-install.sh --env yaji.env`（应为 PASS 全绿）。

## 2. 升级顺序（固定，不允许跳步）

```sh
cd /srv/releases/yaji-release-<new>
bash upgrade.sh --env yaji.env \
  --from-release-dir /srv/releases/yaji-release-<old> \
  --backup-dir /srv/yaji-backup/pre-upgrade-$(date -u +%Y%m%dT%H%M%SZ)
```

`upgrade.sh` 内部顺序（失败即中止/自动回滚镜像）：

1. 校验新包 `SHA256SUMS`、VERSION、架构、4 个镜像 image ID/digest；
2. 校验旧包与旧镜像仍在（回滚锚点）；确认 `yaji.env` 版本 == 旧包版本；
3. 用**新镜像**只读执行 `yaji-admin migrate-status -json` 与 `migrate-plan -json`，写入备份目录
   `upgrade-evidence/`（不写库；该能力由 P4 `yaji-admin` 提供，旧/新镜像不支持时会明确警告）；
4. 调用包内 `backup.sh` 生成预升级备份；**备份失败直接退出**，不更新配置、不启动新镜像；
5. 原子更新 `yaji.env` 的 `YAJI_RELEASE_VERSION`（保留 `yaji.env.bak-pre-upgrade-<UTC>`，权限 600）；
6. `docker compose up -d --pull never --no-build`，由 `yajid` 启动时执行只增迁移；
7. 等待 postgres/rustfs/app/frontend 健康；
8. `verify-install.sh` 只读 smoke（10 项，不允许 SKIP）。

预期证据（全部写入报告）：

```text
backup.sh exit 0；备份目录含 postgres.dump/rustfs-data.tar.gz/metadata.json
yaji-admin migrate-plan exit 0（或明确警告不支持）
compose up exit 0；4 容器 healthy
verify-install.sh exit 0：PASS 10 / FAIL 0
```

### 2.1 升级后人工核对（在 smoke 之外）

- 管理员登录 → 工作台 → 既有作品/版本仍在；固定版本 ID 可查询、下载。
- P2/P3 数据：Issue、举报、通知、统计页面可打开且数字非空（用备份前记录的行数核对，
  `metadata.json` 的 tableCounts 由 data-ops backup.sh 提供）。
- 预览站：主站详情页 iframe 可加载预览（CSP `frame-src` 与预览站 `frame-ancestors` 都需允许）。
- 浏览器 console 无 CSP violation、无 4xx/5xx 资源；`/healthz` `status=ok`。
- 观察期建议 ≥ 一个业务日；期间保留旧包目录与预升级备份。

## 3. 镜像回滚（首选，自动）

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

P4 迁移只增，理论上旧镜像可运行在新增 schema 上；出现以下情况才做数据回滚：

- 新镜像启动时迁移失败且无法前滚；
- 新版本写入导致旧版本无法正确读取（字段语义变化、数据被改写）；
- 备份/迁移校验和异常，需要回到已知良好状态。

步骤（恢复到全新项目，不覆盖原实例）：

```sh
# 1) 停写/停旧栈（保留卷作为现场证据，不要 down -v）
cd /srv/releases/yaji-release-<current>
docker compose --env-file yaji.env -p yaji -f docker-compose.yml stop app frontend

# 2) 为新恢复实例准备独立配置（新 project/端口/实例 ID；不得复用 yaji 与旧卷）
cp yaji.env yaji-restore.env && chmod 600 yaji-restore.env
# 修改：YAJI_COMPOSE_PROJECT、YAJI_INSTANCE_ID、YAJI_WEB_PORT、YAJI_PREVIEW_PORT、
#       YAJI_APP_DEBUG_PORT、YAJI_PUBLIC_ORIGIN/PREVIEW_BASE_URL（切流量前可暂用临时端口）

# 3) 恢复到全新项目（restore.sh 拒绝覆盖已有容器/卷）
bash restore.sh --env yaji-restore.env \
  --backup /srv/yaji-backup/pre-upgrade-<UTC> \
  --project yaji-restore-<UTC> \
  --compose ./docker-compose.yml

# 4) 只读核对（data-ops 的 verify-restore.sh；若包内提供）
bash verify-restore.sh --env yaji-restore.env --backup /srv/yaji-backup/pre-upgrade-<UTC> 2>/dev/null || true
bash verify-install.sh --env yaji-restore.env --project yaji-restore-<UTC>

# 5) 人工核对 migration head、P2/P3 表行数、固定版本对象 SHA-256、私有权限
# 6) 通过后把反向代理/TLS 切到恢复实例；旧实例停写保留，观察期后处置
```

**密钥/CA/会话密钥不在备份内**：恢复实例由运维重新注入同一套密钥引用；不要从旧 `.env` 复制到公开位置。

## 5. 失败处置矩阵

| 失败点 | 现象 | 处置 |
|---|---|---|
| 新包校验失败 | SHA256SUMS/image ID/架构不一致 | 重新 `docker load` / 更换介质；不得绕过校验 |
| 旧包缺失/旧镜像被清理 | rollback 锚点不可用 | 立即停止升级，先恢复旧包介质；否则只能依赖备份恢复 |
| migration-plan/status 失败 | 新镜像不支持或 DB 不可达 | 明确警告继续（升级由 yajid 执行迁移）；若 DB 不可达先修 DB |
| 备份失败 | 无预升级备份 | 升级中止；修复空间/权限后重跑，禁止 `--skip-backup`（仅演练） |
| 启动失败 | compose up 非零 | 自动镜像回滚；看 `docker compose logs`，保留备份 |
| 健康超时 | 容器 unhealthy/restarting | 自动镜像回滚；记录 `/healthz`/日志，按 incident runbook 排查 |
| smoke FAIL | verify-install 非零 | 自动镜像回滚；若旧版本也失败，走数据回滚 |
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
