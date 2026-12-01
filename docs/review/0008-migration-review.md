# 0008 迁移与 model 一致性复审（冻结终审）

**评审人：** agent-1（reviewer，只读评审）
**评审时间：** 2026-12-01 10:15（Asia/Shanghai）· 冻结复跑 10:14
**任务：** task-11（0008 正式复审）· **状态：终审**
**评审对象（冻结）：**
- `backend/migrations/0008_p1_publish_model.sql`：**sha256 `c071f6e91413dd654d57f6d688abf24cdc0805009e99aa1db0bffa08cbc84dd2`，453 行，mtime 10:06**
- `backend/internal/model/model.go`：sha256 `c1966a7fa7e78b09bce195f0cf1dba77f230a07162a950ad74a72a8b95f94277`（807 行，10:01）
- `backend/internal/db/db.go`（迁移执行器）
- 对照：设计 §4.1/§4.2/§4.3/§4.10/§4.12、p1-plan §5、lead 裁决 D-01..D-08、api-contract §10
**边界：** 只读评审；未改代码/迁移/脚本；唯一写入 `docs/review/`。全部 psql 测试在独立 scratch 库执行（`yaji_review_frozen*` / `yaji_review_0008_fixture` / `yaji_review_runner` / `yaji_review_rollback`），**未改动共享 `yaji` 与 lead 的 `yaji_seedtest`**；仅只读 `yaji_migtest2` 做交叉核对。

**冻结说明：** 第一遍复审（10:12，hash 同为 c071f6e）后 lead 宣布 frozen；本文件在冻结哈希上用**全新 scratch 库**复跑全部关键证据，并吸收 lead 在 `yaji_migtest2` 的独立验证；两者一致。

---

## 0. 终审结论

**0008 迁移本体与 model：PASS（可冻结）。** 空库执行、幂等、失败回滚、存量夹具回填、触发器状态机、治理约束、旧字段删除、索引/外键、model 一致性全部通过实测。

**但存在 1 个合并/部署门禁（N1，不属于 0008 SQL 缺陷）：** `backend/internal/api` 仍残留 **2 处**旧列 SQL：
- `backend/internal/api/approvals.go:374`
- `backend/internal/api/admin.go:49`

迁移删列后，这些路径运行时会 `column recommended_version_id does not exist`；`go build ./...` 仍绿（SQL 是字符串）属假绿。**0008 不得在 N1 清零前单独合并/部署**；必须与 task-3 同批或由 task-3 先清零。已即时 message lead。

| 复审维度 | 结论 | 关键证据 |
|---|---|---|
| 空库 0001→0008 | **PASS** | 真实 runner `yaji-admin status` 两次 exit 0；`schema_migrations` 1-8；works 37 列；7 张新表 |
| 0008 重复执行幂等 | **PASS** | 连续执行 2 次 exit 0；不重复建约束/索引/数据；manual pending 审批保留 |
| 失败回滚 | **PASS** | 注入 `select 1/0` 后整文件回滚（prerelease=0 / recommended=1 / slug_idx=0 / blobs=0） |
| 表/列/索引/约束 vs 设计 §4 | **PASS** | §4.1/4.2/4.3/4.10 全部落地；偏差均为 lead 已裁决（D-08）或 INFO |
| 回填正确性 | **PASS（SQL 可回填部分）** | prerelease 正则、issues_visibility、kind_source=legacy、license/scan 默认、slug 保持 nullable、旧审批清理 |
| 旧字段 DB 删除 | **PASS** | 旧列查询 0 行；bookmarks 行保留；FK SET NULL；slug lower 唯一 |
| 旧字段代码清零 | **FAIL（部署门禁 N1）** | 2 处 API SQL 残留（见上） |
| 事务/执行器 | **PASS** | db.go 每文件一事务、成功后写 schema_migrations；失败回滚实测；dry-run 按 D-08 归 P1-02 |
| model 一致性 | **PASS** | `go build ./...`、`go test ./internal/model ./internal/db` 通过；Kind/Slug 指针、WorkVersion 新旧字段正确 |
| B1/B3/B4/B5/bucket_key/config | **FIXED PASS** | 见 §3 状态表 |
| B2 / D-03 治理 FK cascade | **按 lead 裁决保留**（设计 §4.6 DDL 本身即 cascade） | 设计 §4.6 `:1046-1059` |

> **签署：** 0008 迁移与 model 在冻结哈希 `c071f6e…` 上 **PASS**；N1 为 task-3 合并门禁，不改变 0008 冻结结论。

---

## 1. PASS/FAIL 清单（对照 task-11 六项要求）

### 1.1 空库可执行 + 重复执行幂等（PASS）

**E1 真实 runner 空库（冻结哈希）：**
```bash
# 独立库 yaji_review_frozen
YAJI_DATABASE_URL=postgres://yaji:***@127.0.0.1:55432/yaji_review_frozen?sslmode=disable \
YAJI_SESSION_SECRET=*** YAJI_S3_ACCESS_KEY=*** YAJI_S3_SECRET_KEY=*** \
YAJI_S3_ENDPOINT=http://127.0.0.1:59000 go run ./cmd/yaji-admin status
```
实测：run1 exit 0，run2 exit 0；`schema_migrations` 1-8 全记录；`works` 37 列；7 张新表（blobs/upload_parts/work_slug_aliases/work_moderation_actions/work_appeals/analytics_events/analytics_seen）；旧列查询 0。与 lead 在 `yaji_migtest2` 的独立结果（37 列/7 表）一致。

**E2 psql 全链路空库：** 早前独立库 `yaji_review_0008_r1` 0001→0008 全部 OK（10:05 live 文件）；冻结空库以 E1 为准。

**E3 重复执行（冻结）：** fixture 库先应用 0008，插入 manual `work.publish` pending 审批，再连续执行 0008 两次：
```
frozen_repeat_1=0
frozen_repeat_2=0
approvals: apr_keep(other.action)=pending, apr_manual_frozen(work.publish)=pending
counts: works=3, versions=4, bookmarks=2
```
→ 幂等 PASS，B4 修复确认。

### 1.2 表/列/索引/约束逐项对照（PASS）

**设计 §4.1/§4.2/§4.3/§4.10 与 p1-plan §5 逐项通过：**

- `works`：新列 18 个全部存在（`kind_source/kind_confidence/doc_subtype/legal_defaults/moderation_state/taken_down_at/takedown_action_id/issues_enabled/issues_visibility/allow_download/show_install_count/slug/slug_locked_at/default_version_id/latest_version_id/view_count/install_count`，`kind` 可空）；`recommended_version_id` 已删；`issues_visibility` 跨列约束；default/latest FK `on delete set null`；`works_owner_slug_key (owner_id, lower(slug))` 大小写不敏感唯一；`archived_at/allow_fork/featured/published_at` 保留。
- `work_versions`：`prerelease/license/license_source/copyright/legal_detection/dist_sha256/dist_size/manifest_sha256/dist_format/scan_state/scan_findings/scanned_at` 全部存在；状态约束含 `quarantined`；`work_versions_default_idx (work_id,status,prerelease,published_at desc)`；旧包 4 字段已删；不可变触发器覆盖内容/法务/状态机 + dist 一次性回填。
- `bookmarks`：`version_id` 已删；`bookmarks_pkey (user_id, work_id)` 保留；数据保留（fixture 2→2）。
- `blobs`、`uploads.mode/part_size/part_count` + `uploads_mode_check`/`uploads_multipart_check`、`upload_parts`、`work_slug_aliases`（表达式唯一索引等价设计 PK）、`work_moderation_actions`（+scope/action、reason 组合 CHECK）、`work_appeals`、`analytics_events`、`analytics_seen`（bucket_key 主键）全部存在。
- 索引：发现流/我的作品/收藏/版本默认/事件/申诉索引齐全（文件行号见 §2）。
- 未建 P2/P3 表（issues/reports/notifications/日聚合）——符合设计。

**已知偏差（按裁决接受）：**

| 偏差 | 说明/裁决 |
|---|---|
| `slug` 仍 nullable，not null 未在 0008 完成 | lead D-08：0008 做 schema，P1-02 回填后由后续迁移/命令收紧；PASS（按裁决），P1 验收「slug not null」挂 P1-02/0009 |
| `default_version_id/latest_version_id` 未回填 | 同上，P1-02 用 SemVer 计算回填 |
| `version_scans` 历史扫描表未建 | 设计 §4.2 写「建议独立表」；P1 只存最新汇总，INFO |
| `work_slug_aliases` 用唯一表达式索引 | 语义等价设计 PK，文件内已注释；PASS |
| `analytics_seen` 用 `bucket_key` + `bucket_date` | 与 lead D-05 一致；PASS |

### 1.3 旧字段/旧表删除与外键级联（DB PASS；代码 FAIL=N1）

**DB 侧 PASS（冻结库实测）：**
```sql
select count(*) from information_schema.columns where table_schema='public' and (
 (table_name='works' and column_name='recommended_version_id') or
 (table_name='work_versions' and column_name in ('package_sha256','package_filename','package_content_type','storage_prefix')) or
 (table_name='bookmarks' and column_name='version_id'));
-- 0
```
- `bookmarks` 主键与两行数据保留；`feedback` 行保留；仅 pending `work.publish`/`version.withdraw` 被删，`other.action` 保留。
- FK：`works_default_version_fk/works_latest_version_fk/works_takedown_action_fk` = SET NULL（实测删除版本/治理动作后指针变 NULL）；`work_versions.work_id` = CASCADE。
- `slug` 大小写不敏感唯一实测：`Frozen-Slug` 与 `frozen-slug` 冲突被 `works_owner_slug_key` 拒绝。

**代码侧 FAIL（N1）：**
```
backend/internal/api/approvals.go:374   update works set recommended_version_id = ...
backend/internal/api/admin.go:49        join work_versions rv on rv.id=w.recommended_version_id ...
```
前者在 version.withdraw 审批执行路径，后者是 `/api/admin/works` 列表（活跃接口）。迁移后运行必 500；`go build` 不报错。→ **合并/部署门禁**；已 message lead。task-11 的「旧字段引用清零」按仓库 grep 未通过，但归 task-3 在途范围。

### 1.4 回填正确性（PASS，SQL 可回填部分）

冻结 fixture（0001-0007 + 3 作品/4 版本/2 收藏/3 审批/1 feedback）应用 0008 后：

| 检查 | 结果 |
|---|---|
| `prerelease` | `v1.1.0-rc.1 → true`；其余 false（正则 `^[vV]?[0-9]+\.[0-9]+\.[0-9]+-`）PASS |
| `issues_visibility` | public→public，private→internal，归档 public→public PASS |
| `kind_source` | 既有作品全部 legacy，kind 原值保留 PASS |
| `license/license_source` | unspecified / legacy PASS |
| `dist_format/scan_state` | tgz-v1 / passed；`dist_sha256` 仍 NULL（待 P1-02）PASS |
| `moderation_state/计数/开关` | clear / 0 / true PASS |
| `slug` | 全部 NULL（未过早 not null）PASS |
| 旧审批 | 仅删 pending work.publish/version.withdraw；other.action 保留 PASS |
| `feedback` | 保留 PASS |
| analytics PII | `analytics_events` 仅 8 列，无 IP/UA/Cookie/Bearer PASS |

**延后项（D-08 / P1-02，不能算 0008 PASS 项）：** slug 拼音去重、kind/doc_subtype 修正、license/copyright 自动发现快照、default/latest 指针计算、旧版本 tarball/manifest 写 blobs、旧 `versions/<verId>/...` 清理、slug not null 收紧。0008 文件头 `:9-12` 已明确声明只做 schema/可 SQL 回填。

### 1.5 事务/迁移执行器（PASS；dry-run 按 D-08 不在 0008）

- 静态：`db.go:183-260` 每文件一个事务（Begin → 整文件 → insert schema_migrations → Commit；错误 Rollback），advisory lock 防并发，已应用版本跳过。PASS。
- 动态（冻结）：复制 0008 + `select 1/0`，`psql -1` 在 0001-0007 库执行 → exit 3；事后 `prerelease_col=0, recommended_col=1, slug_idx=0, blobs=0` → 整文件回滚 PASS。
- dry-run：runner 无；lead D-08 明确由 P1-02 命令提供 `-dry-run`；0008 按裁决 N/A。
- 备注：迁移 `do $$ ... current_schema()`；非默认 `search_path` 部署需复验（当前 public 通过）。

### 1.6 model 与迁移一致性（PASS）

- `model.Work.Kind/Slug/DocSubtype/DefaultVersionID/LatestVersionID/TakedownActionID` 等为指针，NULL 可扫描；`model.WorkVersion` 新字段齐全、旧包字段无 db tag；`model_test.go` 守护 works/work_versions 列集合。PASS。
- `go build ./...` exit 0；`go test ./internal/model ./internal/db -count=1` → `ok yaji/internal/model`；`yaji/internal/db [no test files]`。PASS。
- 但仓库整体旧 SQL 引用未清零（N1）→ 部署一致性 FAIL（见 §1.3）。`go build` 绿不等于可部署。

---

## 2. 设计/任务清单逐项对照（摘要 + 文件行号）

| 设计项 | 0008 位置（冻结文件行号） | 结论 |
|---|---|---|
| §4.1 works 新列 + 约束 + 索引 | `:40-137`（kind 可空、18 列、check、drop recommended、FK、slug 索引、discovery index） | PASS |
| §4.1 删除 `recommended_version_id` | `:108-109` | PASS（DB） |
| §4.1 `work_slug_aliases` | `:351-361` | PASS |
| §4.2 prerelease + 回填 | `:143-158`（DO 守卫生成列并回填） | PASS |
| §4.2 法务/扫描/dist 字段 | `:160-181` | PASS |
| §4.2 触发器（状态机/法务/dist） | `:183-239` | PASS（实测 §4）；dist 一次性回填 `:209-220` |
| §4.2 status 加 quarantined | `:243-246` | PASS |
| §4.2 旧包字段删除 | `:287-290` | PASS |
| §4.3 bookmarks 去 version_id | `:294-298` | PASS |
| §4.10 blobs/uploads/upload_parts | `:300-343` | PASS |
| §4.6 治理/申诉表 + 约束 | `:363-415`（scope/action `:382-388`、reason `:389-394`、FK `:417-420`） | PASS |
| §4.8 索引 | `:134-137`、`:283-285`、`:296`、`analytics :430-452` | PASS（旧 0007 partial 索引 N5） |
| §4.12 步骤 1（表/列） | 全文件 | PASS |
| §4.12 步骤 2-4（回填/指针/旧对象/not null） | 文件头 `:9-12` 明确留给 P1-02 | PASS（按 D-08）；P1 验收挂 P1-02/0009 |
| 不建 P2/P3 表 | 无 issues/reports/notifications/日聚合 | PASS |

---

## 3. 新发现问题与终审门禁

### 3.1 B 系列状态（相对 gap review）

| ID | 状态 | 证据 |
|---|---|---|
| B1 缺 `prerelease` | **FIXED PASS** | `:145-157` DO 块；空库/夹具实测通过；rc 回填正确 |
| B2 治理 FK cascade | **裁决保留** | lead 确认设计 §4.6 DDL 即 cascade；不再计冲突；INFO 风险保留 |
| B3 触发器阻止 dist 回填 | **FIXED PASS** | `:209-220`：`old.dist_sha256 is null` 允许一次性写，生成后 4 字段不可变；实测 first UPDATE 1 / second ERROR |
| B4 重复执行误删 manual 审批 | **FIXED PASS** | 仅保留 `:21-33` 首跑守卫删除；无第二个无条件 delete；重复执行 2 次 manual 审批保留 |
| B5 治理动作组合无约束 | **FIXED PASS** | `:382-394` 两个 CHECK；3 例非法插入被拒、2 例合法通过 |
| bucket_key（D-05） | **FIXED PASS** | `:441-453`；PK 含 bucket_key；同 key 重复被拒、不同 key 通过 |
| B6/D-07 恢复指针 | **裁决 + app gate** | migration 仅 FK SET NULL；restore 需 app 同事务清 pointer/state（N3） |
| B7 旧 partial 索引 | **OPEN INFO** | 0007 `works_public_active_idx` 未处理（N5） |
| B8 license custom 校验 | **OPEN INFO** | 仅 kind 枚举；custom 字段由 app 校验（N7） |
| B9 blobs ref_count/GC | **OPEN（P1-06）** | `:303-311`；非 0008 |
| B10 重复执行验证 | **CLOSED** | 冻结重复执行 2 次 PASS |

### 3.2 当前剩余问题

| ID | 级别 | 问题 | 证据 | 处理 |
|---|---|---|---|---|
| **N1** | **阻塞合并/部署** | API 仍 2 处 `recommended_version_id` SQL；迁移后运行时 500；build 假绿 | `approvals.go:374`、`admin.go:49`；grep 计数=2 | task-3 清零；合并前 grep=0；0008 不单独上线 |
| N2 | WARN | `analytics_seen.bucket_key text not null default ''`：漏填会静默少计 | 冻结文件 `:448` | 建议去 default 或加 `check (btrim(bucket_key) <> '')`；P1-05 测试保证格式（view=30 分钟槽 / preview·install=日期） |
| N3 | WARN | 删除治理动作后 `works.takedown_action_id` SET NULL，但 `moderation_state` 仍 `taken_down` | 冻结实测；FK `:417-420` | task-3 restore/删除动作同事务写 state；建议负向测试（D-07） |
| N4 | WARN | dist_* 一次性回填：第一次 UPDATE 未写全四字段则无法补写 | 触发器 `:209-220`；实测 second ERROR | P1-02 runbook 要求一条 UPDATE 写 `dist_sha256/dist_size/manifest_sha256/dist_format`；回填测试覆盖 |
| N5 | INFO | 0007 partial 索引与「归档默认可见」语义不匹配 | `0007_work_archive.sql:4`；0008 `:134-137` | 后续迁移 drop/替换或注释用途；不阻塞 0008 |
| N6 | INFO | `version_scans` 历史表未建（设计「建议」） | 设计 §4.2 `:938` | P1 只存汇总；P2/later |
| N7 | INFO | `license` custom 字段未做 DB 级校验 | 0008 `:255-259` | `internal/legaldoc` + handler 测试保证；必要时后续补 CHECK |
| N8 | WARN | `YAJI_ADMIN_TAKEDOWN_APPROVAL` 在 api-contract §10.12 有，但 `config.go` 未实现（`PublishReview`/`TakedownPublicStatus` 已实现） | api-contract `:518`；`config.go:136-137` grep 无 AdminTakedown | task-3/P1-41 补 config 或删契约承诺；不阻塞 0008 |

---

## 4. 关键证据（冻结复跑，2026-12-01 10:14）

**库：** `yaji_review_frozen`（runner 空库）、`yaji_review_frozen_fixture`（存量夹具）、`yaji_review_frozen_rollback`（回滚）；只读交叉 `yaji_migtest2`。原始输出另见 `docs/review/evidence/0008-frozen-evidence.txt`。

| 证据 | 命令/操作 | 结果 |
|---|---|---|
| E1 空库 runner | `go run ./cmd/yaji-admin status` ×2 | exit 0/0；schema_migrations 1-8；works 37 列；7 新表；旧列 0 |
| E2 交叉核对 | lead `yaji_migtest2` 只读查询 | works 37 列；7 新表；与 E1 一致 |
| E3 存量夹具 | 0001-0007 + fixture → 0008 | exit 0；prerelease rc=true；issues_visibility 正确；kind_source=legacy；bookmarks 2；feedback 1；旧列 0 |
| E4 重复执行 | 0008 ×2（先插入 manual pending 审批） | exit 0/0；manual 审批保留；无重复数据 |
| E5 失败回滚 | 0008 + `select 1/0`（psql -1） | exit 3；prerelease=0/recommended=1/slug_idx=0/blobs=0 |
| E6 状态机 | published↔quarantined、published→ready、withdrawn→published、legal/digest/prerelease、scan_state | 允许/拒绝全部符合设计 |
| E7 治理约束 | scope/version/action、reason、issues_visibility、slug lower 唯一、bucket_key 去重 | 非法均被拒；合法通过 |
| E8 FK SET NULL | 删版本/治理动作 | default/latest/takedown_action → NULL |
| E9 model/编译 | `go build ./...`；`go test ./internal/model ./internal/db` | build ok；model ok |
| E10 旧字段 grep | `grep recommended_version_id/package_* backend --include='*.go'` | 旧包字段 0；recommended 2（N1） |

---

## 5. 终审签署与合并门禁

**签署：** 0008 迁移 + model 在冻结哈希 `c071f6e91413dd654d57f6d688abf24cdc0805009e99aa1db0bffa08cbc84dd2` 上 **PASS**；本文件为 task-11 终审交付。

**0008 可合并的硬条件：**
1. **N1 清零**：`grep -rn "recommended_version_id" backend --include='*.go' | grep -v vendor` = 0（当前 2）；或 lead 明确「0008 随 task-3 同批、不单独合并/部署」，并在交付说明记录。
2. task-3 的 `approvals.go/admin.go` 改完后，`go build ./...` + `go test ./internal/api`（真实 PG/RustFS）通过；`/api/admin/works` 与 version.withdraw 审批路径回归。
3. N2/N3 在 P1-05/task-3 落地前作为已知风险跟踪（建议纳入下一轮 API 权限复审门禁）。

**0008 之后（不在本次签署）：** P1-02 应用侧回填（slug pinyin/default-latest/tarball/旧对象）与 slug not null 收紧，需要独立证据；P1 验收「无旧字段/无旧对象」必须引用 P1-02 结果，不能引用 0008。

---

## 6. 复跑命令（终审/后续回归）

```bash
# 冻结哈希
shasum -a 256 backend/migrations/0008_p1_publish_model.sql
# 期望 c071f6e91413dd654d57f6d688abf24cdc0805009e99aa1db0bffa08cbc84dd2

# 空库真实 runner（独立库；勿用 yaji/yaji_seedtest）
docker exec yaji-postgres-1 psql -U yaji -d postgres -c "drop database if exists yaji_review_frozen"
docker exec yaji-postgres-1 psql -U yaji -d postgres -c "create database yaji_review_frozen"
cd backend && YAJI_DATABASE_URL='postgres://yaji:***@127.0.0.1:55432/yaji_review_frozen?sslmode=disable' \
  YAJI_SESSION_SECRET=*** YAJI_S3_ACCESS_KEY=*** YAJI_S3_SECRET_KEY=*** \
  YAJI_S3_ENDPOINT='http://127.0.0.1:59000' go run ./cmd/yaji-admin status
docker exec -i yaji-postgres-1 psql -U yaji -d yaji_review_frozen \
  -c "select version,name from schema_migrations order by version"

# 旧字段代码门禁（必须=0 才可单独合并 0008）
grep -rn "recommended_version_id\|package_sha256\|package_filename\|package_content_type\|storage_prefix" \
  backend --include='*.go' | grep -v vendor | grep -v _test

# 重复执行 0008（psql -1 两次）
psql ... -v ON_ERROR_STOP=1 -1 -f backend/migrations/0008_p1_publish_model.sql
```

---

**终审签署：** agent-1（reviewer）· 2026-12-01 10:15
**状态：** 0008 PASS（冻结哈希）；N1 为 task-3 合并门禁，已 message lead；下一步待命复审 task-3 API 权限与安全。
