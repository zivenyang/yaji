# P1 迁移与备份恢复演练（2026-12-01）

**范围：** 旧实例（0007 schema）→ P1（0008 + 0009 + 存量回填）→ 幂等/失败回滚 → PostgreSQL + RustFS 一致性备份 → 新 project 恢复 → 空库迁移 + seed。
**依据：** [p1-migration-runbook.md](../../p1-migration-runbook.md)、[publish-model-redesign.md](../../publish-model-redesign.md) §4.12/§7、[backup-restore.md](../../backup-restore.md)。
**执行：** backend-platform（agent-4）。**结论：PASS（7/7 步通过；演练发现的 R-01 缺陷已在 task-27 修复并复验，见 §4.1）。**
**隔离：** 全部在新 project / 新数据库 / 新 bucket 中执行；**未触碰共享 `yaji` / `yaji_test` / `yaji_seedtest` 库与共享 bucket**。原始输出在 `/tmp/p1-drill/logs/`，本目录为脱敏副本。

## 1. 环境矩阵

| 角色 | Compose project | PostgreSQL | RustFS | 数据库 / bucket |
|---|---|---|---|---|
| 存量演练实例 | `yaji-p1-drill070` | `127.0.0.1:55442` | `127.0.0.1:59100` | DB `yaji`（实例默认库）+ `yaji_p1_drill070` / `yaji_p1_drill_dry` / `yaji_p1_drill_half` / `yaji_p1_drill_empty`；bucket `yaji-p1-drill070`、`yaji-p1-drill-half`、`yaji-p1-drill-empty` |
| 恢复实例 | `yaji-p1-drill070r` | `127.0.0.1:55443` | `127.0.0.1:59110` | 从备份恢复：DB `yaji` + RustFS 卷（含 bucket `yaji-p1-drill070`） |
| 应用侧验证 | 宿主机临时 `yajid`（当前代码） | 连 `55443` | 连 `59110` | 临时端口 28900（主站）/28901（预览站） |

工具：Docker Compose v5.7.1、PostgreSQL 16、RustFS、`backend/cmd/yaji-backfill-p1`、`backend/cmd/yaji-seed`、`scripts/backup.sh`、`scripts/restore.sh`、`minio/mc`（核对对象字节）。

## 2. 步骤与结果

### 2.1 旧库夹具（0007 schema）— PASS

- 新建 `yaji_p1_drill070`，只执行 `0001`–`0007`，并补 `schema_migrations` 1–7（真实旧实例由旧版 `yajid` 记录；手工 psql 回放不会自动写记录，见 §4.3）。
- 存量数据：2 owner、6 作品（公开/私有/归档、中文标题、同名标题、emoji 标题）、7 个已发布版本（含 `v1.1.0-rc.1`）、4 条旧 pending 审批（`work.publish`×2、`version.withdraw`×1、其他×1）、2 点赞、2 条带 `version_id` 的收藏、2 条旧 `feedback`。
- 旧对象：15 个 `versions/<verId>/{package,files/...}` 写入独立 bucket `yaji-p1-drill070`（本地夹具树 `/tmp/p1-drill/legacy070`）。
- 证据：[01-legacy-fixture.txt](01-legacy-fixture.txt)（`users=2 works=6 versions=7 published=7 pending_approvals=4 likes=2 bookmarks=2 feedback=2`，旧对象总数 15）。

### 2.2 dry-run — PASS（回填数据/对象零写入；schema 迁移会落库，见 §4.2）

- 在旧库克隆 `yaji_p1_drill_dry` 上执行 `go run ./cmd/yaji-backfill-p1 -dry-run`（默认 dry-run）。
- 计划：`slug 赋值=6（生成=6 锁时间=6）`、`default/latest 指针更新=6`、`旧对象存储迁移 成功=7 失败=0`；emoji 标题 `🚀` 走兜底 slug `package-09bc` 并 WARN。
- 零写入核对：执行后 `slug_null=6`、`dist_null=7`、bucket 旧对象数=15（与执行前一致）。
- 注意：命令会先执行 `db.Migrate`（0008/0009），因此 `schema_migrations` 由 7→9、`recommended_version_id` 被删除、旧 pending 审批按 0008 首跑清理；这是**迁移写入**，不是回填写入。与 runbook「空跑只计划、不写库」的表述有出入，已作为 §4.2 记录，runbook 由 lead 同步修正。
- 证据：[02-dryrun.txt](02-dryrun.txt)、[02-dryrun-report.json](02-dryrun-report.json)。

### 2.3 apply（0008→0009 + 回填）— PASS

- `go run ./cmd/yaji-backfill-p1 -dry-run=false -report …`（db=`yaji_p1_drill070`，bucket=`yaji-p1-drill070`）。
- 结果：`slug 赋值=6 剩余空=0`、`指针更新=6`、`旧对象存储迁移 成功=7 失败=0`、`schema 已收紧：works.slug NOT NULL`。
- 迁移后核对：
  - `schema_migrations=9`；`works.slug` 全非空且同 owner 无重复；`周报速写→zhou-bao-su-xie`、同名作品 `→zhou-bao-su-xie-2`、`山脊线→shan-ji-xian`、emoji→`package-09bc`；有发布版本的作品 `slug_locked_at` 已写入；`works.slug is_nullable=NO`。
  - `recommended_version_id`、`package_sha256/package_filename/package_content_type/storage_prefix`、`bookmarks.version_id` 列均不存在。
  - `v1.1.0-rc.1 prerelease=true`，其余 false；`default/latest` 指针有效（`wk_drill_notes` default=`v1.0.0`、latest=`v1.1.0-rc.1`），指针非法=0、dist 四字段不一致=0。
  - `blobs` 22 行 / `ref_count` 合计 22 / 无引用 0；旧 `versions/` 对象数=0；新对象：`blobs/sha256` 15、`manifests/sha256` 7。
  - 旧 pending 审批：0008 首跑清理后剩 1 条（其他 action）；收藏变为作品级（2 行）；旧 feedback 保留 2 行（P2 迁移）。
  - `0008` 直接 psql 复跑 exit=0/0 ERROR，且迁移后新插入的 manual `work.publish` pending 审批**仍存在**（首跑守卫生效）。
- 证据：[03-apply.txt](03-apply.txt)、[03-apply-report.json](03-apply-report.json)、[04-verify-sql.txt](04-verify-sql.txt)、[04b-0008-rerun.out](04b-0008-rerun.out)。

### 2.4 幂等 — PASS

- 二次 apply：全部变更 0（prerelease/kind/docSubtype/slug/指针/存储均 0），schema 收紧幂等。
- `0009` 直接 psql `-1` 连续执行 2 次：均 exit 0、0 ERROR；数据计数/指纹不变（works=6、versions=7、blobs=22/ref=22）。
- 证据：[05-idempotent.txt](05-idempotent.txt)、[05-0009-run1.out](05-0009-run1.out)、[05-0009-run2.out](05-0009-run2.out)。

### 2.5 失败回滚 — PASS（含缺陷 R-01）

**A. 迁移失败事务回滚**：在 `yaji_p1_drill_fail` 上注入与 P1 新表冲突的 `blobs(id,note)`，执行迁移+回填 → `0008` 在创建索引时报 `column "ref_count" does not exist`，**exit=1**；回滚后 `schema_migrations=7`、无任何 P1 新列/新表/新约束、注入的 `blobs(id,note)` 原样保留。

**B. 回填存储阶段单版本失败**：`yaji_p1_drill_half` 上先 `-skip-storage` 完成迁移+元数据回填；删除 `ver_drill_nb100` 的一个旧文件对象后执行存储阶段 →
- 输出 `旧对象存储迁移：成功=6 失败=1` + `FAIL 版本 ver_drill_nb100 … 缺少文件对象`；
- **无半状态**：nb100 `dist_sha256/dist_size/manifest_sha256` 全 null、其余 6 版本已迁移、dist 一致性=0 违例、nb100 旧对象保留（2 个）未删除；
- **缺陷 R-01**：该场景命令退出码为 **0**（应非零），且仍执行了 `schema 已收紧` 打印。根因：`Runner` 将 storage 失败记入 `report.Failures` 后继续（避免阻断其它版本），但 `cmd/yaji-backfill-p1` 未据 `Failures` 返回非零。lead 已建 task-27 授权修复；修复后将以「storage 迁移失败 → exit 非零 + 无半状态」复核本场景。
- 证据：[06-failure-rollback.txt](06-failure-rollback.txt)、[06-failure-report.json](06-failure-report.json)。

**R-01 修复复验（task-27，2026-12-01）**：修复后在同一 `yaji_p1_drill_half` 场景（ver_drill_nb100 仍缺 `docs/format.md`）重跑 → 仍输出 `失败=1` + FAIL 行，随后 `migrate: 回填未全部完成`，**exit=1**，且不再打印「schema 已收紧」（未执行 TightenSchema）；失败版本 `dist_sha256/dist_size/manifest_sha256` 仍全空、其余 6 版本已迁移、dist 一致性=0 违例、nb100 旧对象保留 2 个。证据：[12-r01-fix-reverify.txt](12-r01-fix-reverify.txt)、[12-r01-fix-report.json](12-r01-fix-report.json)。

### 2.6 一致性备份 → 新 project 恢复 — PASS

- 备份（`scripts/backup.sh`，独立 project/卷）：停写 app/frontend → `pg_dump -Fc` → 停 RustFS 做文件级卷快照 → 恢复服务；生成 `postgres.dump`（98 KiB，29 个 TABLE DATA 条目）、`rustfs-data.tar.gz`、`metadata.json`（含 SHA-256、镜像 ID、停写说明；不含密钥）。
- 恢复（`scripts/restore.sh`，新 project `yaji-p1-drill070r`，新卷/新端口）：校验备份 SHA-256 → 起空 PostgreSQL → `pg_restore` → 恢复 RustFS 卷 → 起 app/frontend，等待 healthy。
- 恢复一致性验证：
  - 源/目标计数与指纹完全一致：`works=6 / versions=7 / users=2 / blobs=22 / ref_total=22 / schema_version=9 / slug_null=0`；版本指纹 `md5(...)=a35b7c49d92f4a383fa7a3f6b5709fd3` 相同。
  - 恢复 bucket：`blobs=15 / manifests=7 / versions(旧)=0`；**7/7 版本**的 tarball 与 manifest 字节 SHA-256、dist 大小与 DB `dist_sha256/dist_size/manifest_sha256` 逐一一致。
  - 应用侧（当前代码 + 恢复库/bucket）：公开详情 200（`packageName=@drilllin/zhou-bao-su-xie`、`state=active`、默认版本正确）；固定版本 200（`v1.1.0-rc.1`、`prerelease=true`、`dist.sha256` 与 DB 一致）；私有作品匿名 404；Registry packument `distTags={latest:1.0.0,next:1.1.0-rc.1}`、manifest/dist/files 200 且摘要与 DB 一致；预览票据 200、预览 URL 200 且内容正确（旧版本 `preview_entry` 为空，按 §4.5 临时补元数据后验证并还原）。
- 证据：[07-backup.txt](07-backup.txt)、[07-backup-metadata.json](07-backup-metadata.json)、[08-restore.txt](08-restore.txt)、[09-restore-verify.txt](09-restore-verify.txt)、[10-restore-read.txt](10-restore-read.txt)。

### 2.7 空库迁移 + seed — PASS

- 新库 `yaji_p1_drill_empty` + 新 bucket `yaji-p1-drill-empty`，执行 `go run ./cmd/yaji-seed`（内部 `db.Migrate` 0001→0009 后写入 P1 样例）。
- 结果：`schema_version=9`、`works.slug is_nullable=NO`、`works=16 / slug_null=0 / kind_pending=0`、`versions=19 / 缺 dist=0`、`blobs=61 / ref_total=74`。seed 输出「用户/作品/版本」创建成功（见日志）。
- 证据：[11-empty-db.txt](11-empty-db.txt)。

### 2.8 `make p1-backfill` 命令目标验证（reviewer M-1）— PASS

- 背景：final review 发现旧 `Makefile` 的 `p1-backfill` 在 `APPLY=1` 时传 `-apply`，而 cmd 未定义该 flag（`flag provided but not defined: -apply`），会让 runbook 的 APPLY 指引直接失败。
- 现状：`Makefile` 已在 commit `7232c80` 修正为 `$(if $(APPLY),-dry-run=false,-dry-run)`；本演练在独立 drill 实例（PG 55442/RustFS 59100，空库 `yaji_p1_m1_verify` + bucket `yaji-p1-m1`）实测：
  - `make p1-backfill APPLY=1` → exit=0，输出 APPLY 摘要并收紧 `works.slug NOT NULL`，`schema_migrations=9`、`is_nullable=NO`；
  - `make p1-backfill`（默认） → exit=0，输出 DRY-RUN 摘要；
  - 旧错误用法 `go run ./cmd/yaji-backfill-p1 -apply` 仍如 reviewer 所述报 `flag provided but not defined: -apply`，证明 Makefile 修正生效且无需 cmd 增加兼容别名。
- 证据：[13-m1-makefile-verify.txt](13-m1-makefile-verify.txt)。

### 2.9 task-32 整改复跑：P0-03 / P1-07 / P1-08 / P1-15 / P1-02（2026-12-01）— PASS

独立评审 REJECT 后按 `docs/review/p1-independent-review-remediation.md` 复跑，仍使用独立 drill 实例（PG 55452 / RustFS 59120）与新 project（PG 55453 / RustFS 59130），未触碰共享库：

- **离线工具镜像**：`docker build ... -t yaji-app:p1-t32 backend` 成功；镜像 `/app` 含 `yajid/yaji-seed/yaji-admin/yaji-backfill-p1/yaji-migrate-storage/yaji-gc-blobs` 六个二进制（P1-15）。
- **旧库 0007 夹具**（实例默认库 `yaji`）：6 作品/7 版本/4 旧 pending 审批/1 个公开归档作品/15 个 `versions/` 旧对象。
- **P0-03**：`-limit=2` 首轮迁移即执行 0010：输出 `P0-03 存量归档转 private：1 个 -> [wk_drill_archived]`；完整 apply 后清单 1 条、该作品 `visibility=private`（详见 §2.1 同源夹具与 §2.9 恢复验证）。
- **P1-07**：`-limit=2` → `成功=2 已校验=2 删除旧对象=4 剩余=5`，**exit=1** 且拒绝收紧 schema；完整 apply → `成功=5 验证=5 删除=11 剩余=0`，exit=0，`works.slug NOT NULL`、旧 `versions/` 对象清零、新 blobs=15/manifests=7。
- **P1-08**：`make p1-gc`（dry-run）候选 0；`make p1-gc-reconcile` 检查引用 22、差异 0、缺行 0；`EXECUTE=1` 两种模式均 exit=0。共享摘要按次数 Release/GC 删对象/失败保留行/advisory lock 由集成测试覆盖（`TestBlobsReleaseByOccurrenceAndGC` 等）。
- **P1-15 离线备份→迁移→校验→恢复**：`make backup` 默认路径（`~/yaji-backups/<UTC>`）成功（迁移前/迁移后各一次）；`make restore` 默认取最新备份，恢复到新 project 成功。迁移后备份恢复结果：源/恢复计数与版本指纹完全一致（`6/7/22/schema10/0/md5=a35b7c49…`）；7/7 版本 dist+manifest 字节 SHA-256/size 一致；旧 `versions/` 对象 0；恢复实例匿名访问转私归档作品 **404**、owner 会话 **200**、Registry 该包 **404**；公开作品详情 200、Registry `distTags={latest:1.0.0,next:1.1.0-rc.1}`、dist 字节与 DB 一致。
- **P1-02 触发器**：0010 前 ready→published 同事务改 manifest 被拒（红）；0010 后同事务成功且 tarball 摘要/大小不变；发布后再改 manifest / 改 dist 仍被拒（`TestMigration0010AllowsManifestRebuildOnPublish`）。
- **P1-16**：`Blobs.Put` 已放行 0 字节文件（空串 SHA-256 `e3b0c442…`；refcount/GetVerified 正常，`TestBlobsPutEmptyFile`）。
- **Makefile 修正**：`make backup` 首次失败暴露脚本默认 compose 指向 `scripts/docker-compose.yml`；已在 Makefile 显式传 `--compose "$(CURDIR)/docker-compose.yml"`，且默认 OUT 改为仓库外 `~/yaji-backups/<UTC>`（脚本拒绝写 Git 工作区）。
- 证据：[14-t32-backup.txt](14-t32-backup.txt)、[14-t32-backup-post.txt](14-t32-backup-post.txt)、[14-t32-migrate-limit.txt](14-t32-migrate-limit.txt)、[14-t32-migrate-apply.txt](14-t32-migrate-apply.txt)、[14-t32-gc.txt](14-t32-gc.txt)、[14-t32-restore.txt](14-t32-restore.txt)、[14-t32-restore-post.txt](14-t32-restore-post.txt)、[14-t32-restore-verify.txt](14-t32-restore-verify.txt)、[14-t32-restore-read.txt](14-t32-restore-read.txt)。

> **P0-03 复评注记（2026-12-01，lead 已裁决）**：独立 reviewer 签署「P0-03 PASS（后端/迁移）」，OBS-1 为产品内暂无“该作品因 0010 被转私”的专属 API/UI 提示，当前仅通用 archived 状态 + `p1_legacy_archived_privatized` 运维清单 + runbook 人工通知。**lead 裁决：接受 runbook 人工通知，P0-03 按 PASS 收口；产品内提示列为 P2 后续 UI 待办，不重开 P1 API/Web。**

## 3. 关键结论

| # | 结论 | 证据 |
|---|---|---|
| 1 | 0007 旧库可一次迁移到 0009 并完成 slug/指针/prerelease/dist/旧对象回填 | §2.3 |
| 2 | 回填数据/对象 dry-run 零写入；apply 可重复执行（二次全 0） | §2.2/§2.4 |
| 3 | 迁移/单版本回填失败均不留半状态；迁移失败退出非零 | §2.5A |
| 4 | 备份/恢复到全新 project 后计数、指纹、dist/manifest 字节完全一致，旧对象不存在 | §2.6 |
| 5 | 恢复实例详情/Registry/预览可读，私有权限保持 | §2.6 |
| 6 | 空库 0001→0009 + seed 一次通过，slug NOT NULL 生效 | §2.7 |
| 7 | 缺陷 R-01（storage 失败 exit 0）已由 task-27 修复并复验：非零退出、无半状态、旧对象保留 | §2.5B/§4.1 |
| 8 | 独立评审 P0-03/P1-07/P1-08/P1-15/P1-02 整改复跑通过（离线镜像迁移→备份→恢复、归档转私、GC/对账） | §2.9 |

## 4. 执行中发现与说明

1. **R-01（已修复并复验，task-27）**：原缺陷为 `yaji-backfill-p1` 在仅存储阶段失败时 exit=0。修复：新增 `migrate.CheckComplete(report)`（Failures>0 返回 `ErrIncomplete`），cmd 打印摘要后调用；失败时不再执行 TightenSchema。复验见 §2.5B 末段：exit=1、无半状态、旧对象保留。
2. **dry-run 会执行迁移**：`yaji-backfill-p1` 无论 `-dry-run` 与否都先 `db.Migrate`，因此 dry-run 会写入 0008/0009（列/表/旧审批清理），只有回填阶段零写入。runbook 需明确「空跑前应先备份；dry-run 的零写入指回填数据/对象」。
3. **手工回放迁移不写 `schema_migrations`**：直接用 psql 执行 0001–0007 建出的“旧库”没有迁移记录，随后 `db.Migrate` 会从 0001 重放并因 `0004` 列已存在而失败；真实旧实例由旧版 `yajid` 迁移，会写记录。演练已在夹具构建时补 1–7 记录。建议 runbook 预检包含 `schema_migrations` 版本。
4. **bucket 名一致性**：仓库 `docker-compose.yml` 的 backend env anchor 把 `YAJI_S3_BUCKET` 固定为 `yaji`；演练按任务要求用独立 bucket `yaji-p1-drill070` 执行业务命令，因此恢复后的数据用“当前代码 + `YAJI_S3_BUCKET=yaji-p1-drill070`”验证（真实部署应保证实例 env 与迁移命令的 bucket 一致）。
5. **旧版本无 `preview_entry`**：存量 0007 数据没有预览入口字段；迁移不臆造入口（正确）。为验证恢复后的预览读取链路，演练临时禁用不可变触发器补 `preview_entry='README.md'`，验证 200 后还原；正式迁移后作者可在发新版时提供入口。
6. **恢复实例容器镜像**：`backup.sh`/`restore.sh` 使用现有 `yaji-app:local` 镜像做卷快照与健康检查；P1 API 行为验证使用当前代码（宿主机临时 `yajid` 连恢复库/bucket）。
7. **证据文件扩展名**：根 `.gitignore` 忽略 `*.log`，为让原始输出随仓库提交，本目录日志统一以 `.txt` 保存（内容为脱敏后的原始输出）。
8. **备份目录**：`/tmp/p1-drill/backup` 为演练临时备份（含私有数据，未提交）；本目录仅保存日志/摘要/元数据，不含数据库 dump 与对象字节；日志已脱敏（DB 密码/S3 secret/session secret 替换为 `<redacted-*>`）。

## 5. 证据文件

| 文件 | 内容 |
|---|---|
| [01-legacy-fixture.txt](01-legacy-fixture.txt) | 旧库 0001–0007 + 存量夹具 + 15 个旧对象 |
| [02-dryrun.txt](02-dryrun.txt) / [02-dryrun-report.json](02-dryrun-report.json) | dry-run 计划与零写入核对 |
| [03-apply.txt](03-apply.txt) / [03-apply-report.json](03-apply-report.json) | apply 输出与摘要 |
| [04-verify-sql.txt](04-verify-sql.txt) / [04b-0008-rerun.out](04b-0008-rerun.out) | 迁移后 SQL/对象校验、0008 复跑 |
| [05-idempotent.txt](05-idempotent.txt) / [05-0009-run1.out](05-0009-run1.out) / [05-0009-run2.out](05-0009-run2.out) | 二次 apply 与 0009 两次执行 |
| [06-failure-rollback.txt](06-failure-rollback.txt) / [06-failure-report.json](06-failure-report.json) | 迁移失败回滚 + 存储单版本失败 |
| [07-backup.txt](07-backup.txt) / [07-backup-metadata.json](07-backup-metadata.json) | 一致性备份 |
| [08-restore.txt](08-restore.txt) | 恢复到新 project |
| [09-restore-verify.txt](09-restore-verify.txt) | 计数/指纹/dist+manifest 字节一致性 |
| [10-restore-read.txt](10-restore-read.txt) | 恢复实例详情/Registry/预览可读 |
| [11-empty-db.txt](11-empty-db.txt) | 空库 0001→0009 + seed |
| [12-r01-fix-reverify.txt](12-r01-fix-reverify.txt) / [12-r01-fix-report.json](12-r01-fix-report.json) | R-01 修复后失败场景复验（exit=1、无半状态） |
| [13-m1-makefile-verify.txt](13-m1-makefile-verify.txt) | `make p1-backfill APPLY=1` / dry-run 命令目标验证（M-1） |
| [14-t32-backup.txt](14-t32-backup.txt) / [14-t32-backup-post.txt](14-t32-backup-post.txt) | P1-15 迁移前/后 `make backup` 默认路径 |
| [14-t32-migrate-limit.txt](14-t32-migrate-limit.txt) / [14-t32-migrate-apply.txt](14-t32-migrate-apply.txt) | 镜像内 `-limit` 剩余非零 / 完整 apply + P0-03 清单 |
| [14-t32-gc.txt](14-t32-gc.txt) | `make p1-gc` / `p1-gc-reconcile`（dry-run + execute） |
| [14-t32-restore.txt](14-t32-restore.txt) / [14-t32-restore-post.txt](14-t32-restore-post.txt) | `make restore` 默认最新备份到新 project |
| [14-t32-restore-verify.txt](14-t32-restore-verify.txt) / [14-t32-restore-read.txt](14-t32-restore-read.txt) | 恢复计数/指纹/7 版本字节/P0-03 权限 |
| [15-t32-tests.txt](15-t32-tests.txt) | task-32 定向+全量集成测试（独立 scratch 库/桶） |

## 6. 复现与清理

复现要点（完整命令见各日志首行与执行记录）：
1. 独立 project：`docker compose --env-file /tmp/p1-drill/drill070.env -p yaji-p1-drill070 -f docker-compose.yml -f /tmp/p1-drill/drill.override.yml up -d postgres rustfs`；
2. 旧库：psql 执行 0001–0007 + 补 `schema_migrations` 1–7 + 夹具 SQL + 上传 `versions/` 旧对象；
3. `go run ./cmd/yaji-backfill-p1`（默认 dry-run）→ `-dry-run=false`；
4. `bash scripts/backup.sh --env … --out /tmp/p1-drill/backup --project yaji-p1-drill070 …`；
5. `bash scripts/restore.sh --env … --backup /tmp/p1-drill/backup --project yaji-p1-drill070r …`。

清理（演练结束后释放端口，保留卷便于复核）：
```bash
docker compose --env-file /tmp/p1-drill/drill070.env -p yaji-p1-drill070 -f docker-compose.yml -f /tmp/p1-drill/drill.override.yml down
docker compose --env-file /tmp/p1-drill/restore070.env -p yaji-p1-drill070r -f docker-compose.yml -f /tmp/p1-drill/restore.override.yml down
# 如需彻底删除演练数据：上述命令加 -v（会删除独立卷），并删除 /tmp/p1-drill/backup
```
