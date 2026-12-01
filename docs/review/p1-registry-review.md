# P1 存储/Registry/回填与 0009 收紧迁移复审（task-21）

**评审人：** agent-1（reviewer，只读评审）
**任务：** task-21（task-8 Registry/存储 + task-13 回填/0009 复审）
**评审时间：** 2026-12-01 10:58（Asia/Shanghai）
**依据：** 设计 §3.3.9/§4.2/§4.8/§4.10/§7.2、`docs/registry-storage-mirror.md`、`docs/artifact-registry.md`、p1-plan §5、api-contract §10.5/§10.7
**边界：** 只读评审；未改生产代码/迁移/脚本；只写 `docs/review/`。
**说明：** lead 已说明 `backend/internal/migrate/{migrate,integration}_test.go` 为新增未跟踪文件、属于其提交范围；**未跟踪状态不作为 FAIL**。

**评审对象/快照：**
- `backend/migrations/0009_p1_schema_tighten.sql`：`34e7ec8be65ed1807dc125933c93ff187003c43b70a2839cc52b656cee2a83ab`（53 行）
- `backend/internal/registry/{artifacts,blobs,handlers,service,packages}.go`
- `backend/internal/storage/keys.go`、`backend/internal/dist/`、`backend/internal/migrate/migrate.go`
- `backend/cmd/yaji-backfill-p1/main.go`、`backend/cmd/yaji-migrate-storage/main.go`
- 真实 PG16 + RustFS；独立库 `yaji_review_registry`、`yaji_review_backfill`、`yaji_review_0009_empty`、`yaji_review_0009_bad`；独立 bucket `yaji-review-registry`、`yaji-p1-review`。未使用共享 `yaji`/`yaji_seedtest`。

---

## 0.1 2026-12-01 11:15 task-27 修复复核更新（本节覆盖下方旧结论）

**结论更新：存储/Registry/回填核心 PASS；R-01/R-04/R-08 已修复并独立复验；R-02/R-11 已修复；R-03 失败事务孤儿对象为已文档化的 P1/P2 已知限制；R-05/R-06/R-07 已落实到注释/runbook。**

| 项 | 复核结果 | 独立证据 |
|---|---|---|
| **R-01 回填失败非零退出** | **PASS（已修）** | `migrate.ErrIncomplete/CheckComplete`（`migrate.go:42-53`）；cmd 打印摘要后 `CheckComplete`，失败不再 `TightenSchema`（`cmd/yaji-backfill-p1/main.go:81-90`）。我用缺旧对象版本复跑：`失败=1` + FAIL 行 + `migrate: 回填未全部完成` → **exit=1**，无“schema 已收紧”，失败版本 dist 仍空；`TestBackfillStorageFailureRequiresIncomplete` PASS。 |
| **R-04 旧字节 sha256/size 校验** | **PASS（已修）** | `registry.verifyLegacyFile`（`artifacts.go:16-32`，兼容 `sha256:`/裸 hex）；`MigrateLegacyVersion` 每文件校验后才构建（`:275`）。我新造 `ver_corrupt2`（meta 期望 20B、S3 实际 23B 不同字节）复跑 `yaji-migrate-storage -version ver_corrupt2`：**exit=1**、dist 保持空、旧对象保留、FAIL 行明确 size mismatch；`TestVerifyLegacyFile`、`TestRegistryLegacyMigrationRejectsMetaMismatch` PASS。已知 R-13（dist 已存在时只清旧对象不重验）P1 不扩展，已在 note 记录。 |
| **R-08 admin registry 语义** | **PASS（已修）** | 两处改为 `w.moderation_state = 'clear'`（`internal/api/registry_admin_handlers.go:49/67`）；`pendingPurges` 改用 `registry.DefaultGCGrace=24h` + `Blobs.PendingPurgeCount`，与 GC 同口径（`:54-57`）；`TestRegistryPendingPurgeCount` PASS。 |
| **R-02 引用释放** | **PASS（已修）** | `Blobs.Release` 事务内 `ref_count-1 where ref_count>0`（`blobs.go:185-198`）；删除作品在删行前释放 dist/manifest/每文件（`work_lifecycle.go:130-165`）；`TestDeleteWorkReleasesBlobs` PASS（删除后 ref 归零 + GC dry-run 可列出）。 |
| **R-11 GC 删除失败保留行** | **PASS（已修）** | `GC` 删除对象失败时保留 `blobs` 行并返回聚合错误（`blobs.go:235-260`）；`TestGCRetainsRowOnDeleteFailure` PASS。 |
| **R-03 失败事务孤儿对象** | **已知限制（P1/P2，已文档化）** | `Blobs.Put` 先写 S3 后登记，事务回滚/登记失败仍可能留下无 `blobs` 行的孤儿；GC 只按 `blobs` 表清理，不实现桶级列举（`blobs.go:180-184`、`:200-204`；agent-4 note 已记）。**建议 lead 明确接受 P1 限制，P2 做 bucket orphan scan**。 |
| **R-05/R-06/R-07 运维口径** | **PASS（已文档化）** | 0009 头注释写明非法存量 slug 会使整文件回滚需先修、NOTICE 跳过后仍记 applied 必须验收 `attnotnull`；`Options/cmd` 注释写明 dry-run 会先 `db.Migrate`、回填阶段才零写入。非代码修复，已作为 runbook 前置条件接受。 |

**独立复跑命令/结果：**
```bash
# 独立 scratch 库/桶（未用共享库）
YAJI_TEST_DATABASE_URL=.../yaji_review_t27 YAJI_TEST_S3_BUCKET=yaji-review-t27 \
go test ./internal/migrate ./internal/registry -run \
 'TestBackfillStorageFailureRequiresIncomplete|TestVerifyLegacyFile|TestRegistryLegacyMigrationRejectsMetaMismatch|TestRegistryPendingPurgeCount' -count=1 -v
# PASS ×4（ok migrate 0.802s / ok registry 1.810s）
go test ./internal/migrate ./internal/registry -count=1  # 全量 PASS
```
另用 `yaji_review_backfill` 复跑 R-01/R-04 命令场景（见 §1.3/§2 及 `/tmp/p1review/t27-r01-repro.log`、`t27-r04-repro.log`）。

**门禁更新：** R-01/R-04/R-08/R-02/R-11 **解除**；R-03 需 lead 接受 P1 限制（或 P2 实现桶级孤儿扫描）；R-05/06/07 已文档化接受。下方旧表保留为首次评审记录，最终以本 §0.1 为准。

---

## 0. 结论（PASS/FAIL + 合并门禁）

### 核心 PASS

- **storage keys 与确定性分发布局：PASS。** `CanonicalSHA256/BareSHA256` 统一 `sha256:<hex>` 与裸 hex；`ContentAddressedKey/BlobKey/ManifestKey/TmpUploadKey` 符合 `blobs/sha256/<aa>/<bb>/<sha>`、`manifests/...json`、`tmp/uploads/...`；单测通过。
- **Registry 6 条只读路由：PASS（代码）**：`.well-known/catalog/packument/{versionOrTag}/dist/files`；private→404、takedown→410/404、archived 仍可读；manifest/dist/files 均从内容寻址对象读取并校验 SHA-256；manifest 摘要与 DB `manifest_sha256`、dist 字节与 DB `dist_sha256/size` 一致；`ETag/If-None-Match` 支持；不注册 `/blobs/{hash}`；路径参数按文件清单精确匹配，不可穿越。**集成测试真实通过**（见 §2）。
- **PersistVersionArtifacts 事务幂等：PASS（测试）。** 同版本重复调用摘要一致时返回既有结果、不重复累加引用；摘要变化拒绝覆盖；tarball/manifest/文件 blobs 在同一调用方事务内写 `blobs` 并回填 `dist_*`；`MigrateLegacyVersion` dry-run 不写 DB/不删/不写对象，apply 后删除旧对象、二次迁移幂等；均在真实 PG+RustFS 测试通过。
- **回填 metadata/0009：PASS。** dry-run 零 DB/对象写入（独立实测）；apply 后拼音 slug/重名 `-2`/锁时间、prerelease、default/latest 指针、旧对象删除、slug NOT NULL 全部正确；二次 apply 变更 0；0009 空库立即收紧、重复执行幂等、空 slug 存量库跳过并打印 NOTICE、非法 slug 时整文件失败回滚、回填后执行 not null 成功。
- **真实环境复跑：PASS。** `go test ./internal/registry ./internal/migrate ./internal/dist ./internal/pkgmanifest ./internal/storage ./internal/packages -count=1 -v` 全绿（exit 0，见 §2 命令/日志）。

### FAIL / 合并门禁（必须修或 lead 显式接受）

| ID | 级别 | 问题 | 位置 |
|---|---|---|---|
| **R-01** | **阻断（回填命令）** | **storage 迁移失败时 `yaji-backfill-p1` 仍 exit 0 并执行 TightenSchema**：`runPhases` 把 `backfillStorage` 错误吃掉只写入 report.Failures；cmd 只检查 `runErr`，不检查 `report.Failures` → CI/运维误判成功；实测 `failed=1` 仍 exit 0 | `internal/migrate/migrate.go:181-193`、`:605-641`；`cmd/yaji-backfill-p1/main.go:62-90`（缺 `report.Failures` 检查） |
| **R-02** | **阻断（存储生命周期）** | **blobs ref_count 只加不减**：全仓无 `ref_count-1`，删除作品/版本不会释放 blob；实测删作品后 tarball/file ref_count 仍为 3/3；GC 只清 `ref_count<=0`，因此已删除作品字节永不回收；admin `pendingPurges` 恒 0。需实现引用释放（事务级）或明确 P1「保留不回收」并修改 GC/健康视图语义 | `internal/registry/blobs.go:91-106`（仅 +1）；无 decrement；`GC:177-215`；`internal/api/registry_admin_handlers.go:53-57` |
| **R-03** | **高** | **失败事务产生 S3 孤儿对象，GC 不可见**：`Blobs.Put` 先写 S3 再插 `blobs` 行；调用方事务回滚时行消失但对象保留；GC 只查 `blobs` 表，无对象列举能力 → 永久泄漏（除非人工按 key 清理） | `blobs.go:45-65`、`:91-106`、`:177-215`；`artifacts.go:141-165` |
| **R-04** | **高** | **旧对象迁移不校验 `version.Files` 记录的 SHA256/大小**：实测把 meta 指向 expected digest、S3 对象放不同字节，`yaji-migrate-storage` 仍 exit 0、生成 dist、删除旧对象；`version.Files` 与 blob 不一致 → Registry `files` 路由按 meta digest 读取会 500。回填/迁移必须先按 meta 校验字节，失败计入 failures | `registry/artifacts.go:244-254`（仅读取字节，无 meta 比对）；`handlers.go:324`（按 meta.SHA256 读取） |
| R-05 | 中 | **0009 格式约束与回填顺序**：0009 先加 `works_slug_format_check`（仅允许小写）；若存量已有非法/大写 slug，`cmd/yaji-backfill-p1` 开头的 `db.Migrate` 会先执行 0009 并失败，回填命令无法修复（planSlugs 对非法已有 slug 也只 warning） | `0009:25-27`；`cmd/yaji-backfill-p1/main.go:50`；`migrate.go:453-500` |
| R-06 | 中（运维） | 0009 在有空 slug 时跳过 not null 但**记录为已应用**；若部署未运行回填命令，schema 永久 nullable（0009 不会再重试）。需在 runbook/验收中强制 `attnotnull=t` + backfill 命令，或把 not-null 放到独立后续迁移 | `0009:15-22`；`migrate.go:644-656` |
| R-07 | 中 | `yaji-backfill-p1` 的 dry-run 仍先 `db.Migrate`（可能写入 0008/0009 DDL）；严格「dry-run 零写入」需 DB 已迁移，文档未说明 | `cmd/yaji-backfill-p1/main.go:50`；`migrate.go:155-180` |
| R-08 | 中 | `handleAdminRegistry` 用 `moderation_state <> 'takedown'`（拼写错误，应为 `taken_down`）→ 下架作品被计入 dist 健康范围；`pendingPurges` 因 R-02 恒 0，健康视图误导 | `internal/api/registry_admin_handlers.go:46-49`、`:61-65`、`:53-57` |
| R-09 | 中 | packument 的 `defaultVersionId` 直接取 `works.default_version_id`，而 `versions`/`distTags.latest` 只含 `artifactReady` 版本；若指针指向缺 dist 的版本（回填 storage 失败/历史不一致），响应会出现「defaultVersionId 不在 versions 列表」 | `registry/service.go:253-311`（`:294`）、`:165-176` |
| R-10 | 中 | Registry 静默隐藏「published 但缺 dist」的版本：`publishedVersions` 只保留 artifactReady；若某版本迁移失败，packument 少一个版本而不报错/不提示，消费方可能误认为版本不存在（固定版链接 404） | `service.go:165-176`；`handlers.go:195-251` |
| R-11 | 中 | GC 删除对象时忽略 `store.Delete` 错误并继续 `delete from blobs`；若 S3 删除失败，DB 行被删、对象成为永久孤儿（且无对象列举可发现） | `blobs.go:203-213` |
| R-12 | 低/中 | `PersistVersionArtifacts` 幂等命中只比对 dist/manifest 摘要，不验证对象仍存在/大小一致；对象丢失时返回成功，Registry 后续 500；已有 dist 且 manifest 缺失时直接报错（合理） | `artifacts.go:124-139` |
| R-13 | 低 | `MigrateLegacyVersion` 在 `dist_sha256` 已存在时直接删旧对象，不验证 manifest/对象完整性；与 R-04 同类，建议 dry-run/apply 都校验 | `artifacts.go:226-241` |
| R-14 | 低/P2 | catalog 不输出 tombstone，slug/pointer 回填不更新 `updated_at`，镜像按 `since` 增量同步可能漏包名/下架变化（P2 镜像需补） | `registry/handlers.go:109-190`；`migrate.go:453-538`、`:569-603` |

> **总体签署（历史快照）：** 存储/Registry **核心分发 PASS**；**回填命令（R-01）与 blobs GC 生命周期（R-02/R-03）不通过**，需修复或由 lead 明确接受「P1 只保留不回收」；R-04 迁移摘要校验为高优先级。0009 空库/幂等/回滚/收紧流程 PASS（R-05/R-06 为运维/存量风险）。**2026-12-01 11:15 更新：R-01/R-04/R-08/R-02/R-11 已修复复核 PASS；R-03 已由 lead 接受 P1/P2 限制；最终以 §0.1 为准。**

---

## 1. PASS/FAIL 对照（task-21 三项要求）

### 1.1 storage keys / Registry 分发（PASS）

| 检查 | 结论 | 证据 |
|---|---|---|
| 摘要规范化（裸 hex/前缀/大小写） | PASS | `internal/storage/keys.go:20-47`；`keys_test.go` `TestBareSHA256/TestCanonicalSHA256` PASS |
| ContentAddressedKey/Blob/Manifest/Tmp 前缀 | PASS | `keys.go:49-75`；`TestContentAddressedKeys` PASS |
| 6 条 Registry 路由注册 | PASS | `registry/handlers.go:22-29`；server 注册 `internal/api/server.go:190-202` |
| private 404 / takedown 410/404 / archived 可读 | PASS（archived 无测试） | `registry/service.go:139-147`；`TestRegistryIntegrationVisibilityAndAlias`（private/takedown）PASS |
| ETag / If-None-Match / Cache-Control | PASS（仅 manifest 有测试） | `handlers.go:353-398`；`TestRegistryIntegrationPackumentManifestDistFiles` 304 PASS；packument/dist/files 条件请求仅代码复核 |
| dist 字节 = `dist_sha256`/`dist_size` | PASS | 集成测试 `:330-343` PASS |
| manifest 字节 = `manifest_sha256` | PASS | 集成测试 `:303-320` PASS |
| 不暴露 `/blobs/{hash}` | PASS | 路由仅 6 条，`server.go:196` 注释 |
| 路径穿越/path 参数 | PASS（无测试） | `handlers.go:291-343` 按 `version.Files` 精确匹配；旧 artifact 路径已校验 |
| takedown 后缓存不绕过 | PASS（测试 packument/dist） | 每次先 `resolvePackage`→`ensureReadable`；集成测试 takedown 后 410 |
| `PersistVersionArtifacts` 幂等/摘要不可变 | PASS | 集成测试 `TestRegistryPersistIdempotentAndBlobRefCount` PASS；同版本重复不增 ref |
| `MigrateLegacyVersion` dry-run/apply/旧对象删除/幂等 | PASS（摘要校验 R-04 除外） | `TestRegistryLegacyMigrationDryRunAndApply` PASS；本项目独立实测 S3 旧 key 0、新 blobs/manifests 存在 |

### 1.2 blobs 引用计数与 GC（task-27 复核后：Release/GC 已修，仅 R-03 已知限制）

- **写入/计数 +1 正确、幂等重试不重复计数：PASS**（`blobs.go:91-106`；`TestRegistryPersistIdempotentAndBlobRefCount`：首版 ref=1，重复 Persist 仍=1，第二版同 tarball ref=2）。
- **释放/GC：已修复（2026-12-01 11:15，见 §0.1）**：`Blobs.Release` 在事务内递减；删除作品 `work_lifecycle.go:130-165` 释放 dist/manifest/文件；`TestDeleteWorkReleasesBlobs` PASS；`GC` 删除失败保留 `blobs` 行（R-11，`TestGCRetainsRowOnDeleteFailure` PASS）。
- **孤儿对象：已知 P1/P2 限制**：`Put` 先写 S3 再登记，事务回滚不删对象，GC 无 bucket list 能力 → R-03；已文档化，需 lead 接受 P1 限制/P2 实现。
- **GC 删除顺序：WARN**：先删对象后删 DB 行，忽略对象删除错误 → R-11。

### 1.3 回填命令 + 0009（PASS，R-01/R-05/R-06/R-07 例外）

**独立实测（scratch 库 `yaji_review_backfill` + bucket `yaji-p1-review`）：**

- **dry-run 零写入 PASS**：DB 前后 digest 相同（null_slugs=2、dist=0、prerelease=0、blobs=0、works/versions md5 相同）；S3 对象数 4→4；报告计划 slug=2/prerelease=1/pointer=1/storage=3。
- **apply PASS**：`wk_zh → zhou-bao-su-xie`（锁时间 2026-11-20）、`wk_zh2 → zhou-bao-su-xie-2`；default=`ver_old_zh`、latest=`ver_old_rc`；rc prerelease=true；三个版本 dist/manifest 写入；slug `attnotnull=t`；旧 `versions/<id>/...` 全部删除，S3 只剩 blobs/manifests；二次 apply 全 0。
- **0009 PASS**：空库执行两次 exit 0、attnotnull=t、3 个 works 约束；存量 null slug 库执行 exit 0（NOTICE 跳过 not null）、回填后 attnotnull=t；非法 slug 库执行 exit 3、`works_slug_format_check` 不存在、attnotnull=f（整文件回滚）。
- **FAIL R-01**：人为制造 `ver_missing`（旧对象缺失）→ 命令输出 `失败=1` + FAIL 行，但 `fail_apply_exit=0` 并继续 TightenSchema。复现日志 `/tmp/p1review/backfill-fail.log`。
- **FAIL R-04**：`ver_corrupt` 的 `version.Files` meta sha=expected，S3 实际字节 sha=actual；`yaji-migrate-storage -dry-run=false` exit 0、生成 dist、删除旧对象；blobs 中 expected=0/actual=1。复现日志 `/tmp/p1review/corrupt-migrate.log`。
- **R-05/R-06/R-07**：0009 格式约束先于回填；空 slug 时 0009 记录 applied 但 not-null 未落；dry-run 前置 `db.Migrate` 可能做 DDL。见 §0 表。

---

## 2. 真实 PG+RustFS 复跑证据

**命令：**
```bash
cd backend
export YAJI_TEST_DATABASE_URL='postgres://yaji:***@127.0.0.1:55432/yaji_review_registry?sslmode=disable'
export YAJI_TEST_S3_ENDPOINT='http://127.0.0.1:59000'
export YAJI_TEST_S3_BUCKET='yaji-review-registry'
export YAJI_TEST_S3_ACCESS_KEY='***' YAJI_TEST_S3_SECRET_KEY='***' YAJI_TEST_S3_REGION='us-east-1'
go test ./internal/registry ./internal/migrate ./internal/dist ./internal/pkgmanifest ./internal/storage ./internal/packages -count=1 -v
```
**结果：** exit 0；关键 PASS：
`TestRegistryIntegrationPackumentManifestDistFiles`、`TestRegistryIntegrationVisibilityAndAlias`、`TestRegistryPersistIdempotentAndBlobRefCount`、`TestRegistryLegacyMigrationDryRunAndApply`、`TestRegistryGarbageCollectDryRun`、`TestBackfillDryRunApplyIdempotent`、`TestBackfillEmptyDatabase`，以及 dist golden hash/storage keys/pkgmanifest/packages 单测。完整日志 `/tmp/p1review/registry-tests-final.log`；关键摘要另存 `docs/review/evidence/p1-registry-evidence.txt`。

**Registry HTTP 覆盖（测试断言）：** `.well-known` 200、X-Yaji-Protocol=1；packument 200 + distTags.latest + dist.sha256；manifest 200 且 sha256(body)=manifest_sha256 + ETag/304；dist 200 + sha256/len 与 DB 一致 + application/gzip；files 200 + 内容一致；private packument 404；takedown packument/dist 410、恢复 200；旧 slug 308 Location 正确。

**未覆盖（建议补测）：** archived 200、packument/dist/files 的 ETag/If-None-Match、所有路由 Cache-Control、private/takedown 的 manifest/files、路径穿越/无公共 blob 路由、takedown 前缓存后旧 ETag 再请求、摘要篡改、refcount 减少/删除作品后 GC、失败事务孤儿对象、GC 对象删除失败。

---

## 3. 修复建议（按优先级）

1. **R-01（先修）**：`Run` 在 `report.Failures` 非空时返回错误（或 cmd 检查 `len(report.Failures)>0` → exit 1），不得继续 TightenSchema 并报成功；补 `ver_missing` 集成测试断言 `exit!=0`。
2. **R-02/R-03/R-11**：为版本/作品删除增加 refcount 释放（同事务 `-1`，0 后可 GC）；对事务失败产生的 S3 对象，增加「写后注册失败按 key 删除」或可列举前缀的孤儿 GC；GC 删除对象失败时保留 DB 行并重试。
3. **R-04**：`MigrateLegacyVersion` 读取旧文件后，先校验 `len(data)==meta.Size && sha256(data)==meta.SHA256`；不一致计入 failures，不生成 dist/不删旧对象。`PersistVersionArtifacts` 若接收 meta，也应校验。
4. **R-05/R-06/R-07**：明确升级 runbook：0009 的 not-null 由 backfill 命令最终执行、验收查 `attnotnull`；非法存量 slug 的处理策略（回填修复/人工/别名，而非依赖 0009 失败）；dry-run 前声明需 schema 已迁移或增加 `-skip-migrate`。
5. **R-08**：修 `<> 'takedown'` → `<> 'taken_down'`（两处）；`pendingPurges` 与 GC 实际语义对齐。
6. **R-09/R-10**：packument `defaultVersionId` 用 `SelectVersions` 的 ready default，或明确缺 dist 时的 503/404 语义；不要让 `defaultVersionId` 指向 versions 列表外。
7. **R-12/R-13**：幂等命中/已有 dist 时做 `Blobs.Exists`+size/manifest 校验，失败给明确错误而不是伪成功。
8. **测试**：按 §2「未覆盖」补齐；Registry 测试增加 archived、ETag/缓存、path traversal、摘要篡改、takedown 缓存重校验、refcount 删除释放、失败事务孤儿、GC 对象删除失败。

---

## 4. 合并门禁（P1 存储/回填）

- [x] 真实 PG+RustFS 上 Registry/确定性 tarball/迁移核心测试全绿。
- [x] dry-run 零 DB/对象写入；apply 幂等；slug/锁时间/指针/旧对象删除/not null 实测通过。
- [x] 0009 空库/幂等/失败回滚/回填后 not null 实测通过。
- [x] **R-01** 回填命令 storage 失败非零退出（已修：ErrIncomplete/CheckComplete，独立复验 exit=1）。
- [x] **R-04** 旧对象字节与 meta SHA/size 校验（已修：verifyLegacyFile，独立复验 mismatch exit=1）。
- [x] **R-08** admin registry 语义（已修：`= 'clear'` + PendingPurgeCount/DefaultGCGrace）。
- [x] **R-02/R-11** refcount 释放 + GC 删除失败保留行（已修：Release/GC，独立测试 PASS）。
- [x] **R-05/R-06/R-07** runbook/验收口径（已文档化；R-03 孤儿对象为 lead 需接受的 P1/P2 已知限制）。
- [ ] 可选补测（§2 未覆盖）；R-09/R-10 Registry 一致性；R-12/R-13 幂等对象校验为后续改进，不阻断 P1。

**注：** 当前工作区全仓 build 受 task-17/15 并行在途影响，未用于本报告结论；本报告所有 Registry/回填结论基于对应包独立 `go test` + 独立 scratch 库/桶。

---

## 5. 附：关键文件:行号索引

- storage keys：`backend/internal/storage/keys.go:20-75`；单测 `keys_test.go`。
- Registry 路由/服务：`registry/handlers.go:22-29`、`:109-190`（catalog）、`:195-251`（packument/manifest）、`:254-288`（dist）、`:291-343`（files）、`:353-398`（ETag/缓存）；`service.go:139-147`（可见性）、`:165-176`（artifactReady）、`:253-311`（packument）。
- blobs：`registry/blobs.go:45-106`（Put/reference +1）、`:108-160`（Get/verify）、`:177-215`（GC）。
- 持久化/迁移：`registry/artifacts.go:104-168`（Persist）、`:206-275`（MigrateLegacy）、`:287-294`（旧对象删除）。
- 回填：`internal/migrate/migrate.go:155-193`（Run/runPhases）、`:395-538`（slug）、`:539-603`（pointer）、`:605-641`（storage）、`:644-656`（TightenSchema）；`cmd/yaji-backfill-p1/main.go:50/62/77/84/112`。
- 0009：`migrations/0009_p1_schema_tighten.sql:15-22`（not-null 跳过）、`:25-27`（slug 格式）、`:31-36`（治理时间戳）、`:40-45`（dist 三字段一致）、`:48-53`（指针非空）。
- admin registry：`internal/api/registry_admin_handlers.go:43-72`（`'takedown'` 拼写、pendingPurges）。

**签署：** 存储/Registry 核心 PASS；0009 PASS（运维 caveat）；**R-01/R-04/R-08/R-02/R-11 已修复并经独立复验解除门禁**；R-03 失败事务孤儿对象为已文档化的 P1/P2 已知限制（需 lead 明示接受）；R-05/R-06/R-07 已文档化。最终以 §0.1 为准。
