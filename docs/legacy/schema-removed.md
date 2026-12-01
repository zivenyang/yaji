# 旧 schema / 旧对象布局清理审计（P1 架构收敛）

**依据：** [policy-kernel.md §3](../architecture/policy-kernel.md)（2026-12-01，不再兼容 pre-P1 运行时）。
**分支：** `p1-arch`（从二轮整改 `aa15857` 起）。**范围：** `backend/migrations/0001-0012`、`internal/`、`cmd/`。
**原则：** 运行时不保留 pre-P1 兼容分支；历史数据只由一次性离线 legacy 工具处理；只删除已确认无当前代码引用的对象，不误删当前能力。

## 1. 0012 实际删除对象（feedback quality 工作流）

| 对象 | 处理 | 依据 |
|---|---|---|
| `feedback` 中 `kind='quality'` 行 | **删除** | 旧 quality HTTP/MCP/Web 工作流已按 §3 删除；`kind=report` 举报兜底保留（D-04） |
| `feedback.assignee_id` | **删除** | quality 归维护者（owner）专用；report 不设置 assignee |
| `feedback.resolution_explanation` | **删除** | 旧 quality resolve（tracking→resolved）专用；report dismiss 只用 `internal_reason` |
| `feedback.fixed_version_id` | **删除** | 旧 quality resolve 关联修复版专用 |
| `feedback.resolved_at` | **删除** | 旧 quality resolve 时间专用 |
| `feedback.kind='quality'` 枚举写入 | **代码删除** | task-45/task-46 删除 quality HTTP/MCP；0012 后库内无 quality 行 |
| DB CHECK `feedback.kind in ('quality','report')` / `status in ('open','tracking','resolved','dismissed')` | **保留（审计注明）** | OBS-1：0012 不收紧历史 CHECK，避免迁移回滚/旧数据窗口被约束阻塞；当前代码只写 `kind=report`、`status=open/dismissed`，quality/tracking/resolved 为不可达兼容值，P2 reports 替换旧表时一并删除 |

**保留（report 当前仍使用，P2 reports 替换时再统一）：**

| 列 | report 用途（证据） |
|---|---|
| `kind` | 固定为 `report`（举报兜底） |
| `work_id/version_id/reporter_id/title` | 举报目标与标题 |
| `expected/actual/environment` | 当前 report 提交/展示复用反馈字段（`internal/api/feedback.go` handleSubmitFeedback/feedbackView；契约 `POST /api/works/{workId}/feedback`） |
| `internal_reason` | 管理员 dismiss 举报的内部理由（不进入公开回复） |
| `status` | report 使用 `open/dismissed`；旧 `tracking/resolved` 仅 quality 使用，P2 reports 替换时再收紧枚举 |
| `created_at/updated_at` | 排序/审计 |

**0012 之后 `feedback` 表不再保留 quality 专用结构；report 兜底继续可用。** 代码侧同步：`model.Feedback` 移除 `AssigneeID/ResolutionExpl/FixedVersionID/ResolvedAt`，`FeedbackView` 移除 `Assignee/Resolution`；`seed.go` 改为 report 样例；`feedback.go` 的 report INSERT 已由 agent-2 去掉 `assignee_id`（见 task-45）。

## 2. 由更早迁移删除的旧 schema（0008-0011，供追溯，不在 0012 重复）

| 对象 | 迁移 | 说明 |
|---|---|---|
| `works.recommended_version_id` | 0008 | 由 default/latest 指针替代 |
| `work_versions.package_sha256/package_filename/package_content_type/storage_prefix` | 0008 | 由确定性 dist_sha256/dist_size/manifest_sha256/dist_format 替代 |
| `bookmarks.version_id` | 0008 | 收藏改为作品级 |
| 旧包对象前缀 `versions/<verId>/...` | 0008 后回填 | 内容寻址 blobs/manifests 替代，旧前缀仅离线迁移工具读取 |
| `feedback` quality 专用列（本次） | 0012 | 见 §1 |

## 2.1 0001-0007 建表审计（2026-12-01）

对 `0001_init.sql`–`0007_work_archive.sql` 建的表按“非测试 Go 代码/SQL 引用文件数”审计（`grep -rIl` internal/cmd，排除 `_test.go`）：

| 表 | 引用文件数 | 结论 |
|---|---|---|
| `works` / `work_versions` / `users` / `audit` | 41 / 26 / 21 / 16 | 当前核心能力，保留 |
| `feedback` | 12 | report 兜底保留；quality 行/列由 0012 清理（§1） |
| `bookmarks` / `likes` / `uploads` | 11 / 11 / 8 | 当前能力，保留 |
| `approvals` | 6 | 治理/审批能力，保留 |
| `sessions` / `operations` / `identities` / `oauth_tokens` | 5 / 4 / 4 / 4 | 登录/授权/幂等，保留 |
| `jobs` | 3 | 异步任务，保留 |
| `download_tickets` / `preview_tickets` / `oauth_codes` / `user_follows` | 2 / 2 / 2 / 2 | 当前能力，保留 |
| `idempotency_keys` / `oauth_clients` / `version_evidence` | 1 / 1 / 1 | 当前能力（幂等/OAuth/版本证据），保留 |

**结论：0001-0007 建的表没有“确认无代码引用”的整表可删对象**；0012 只清理 `feedback` 的 quality 行/专用列。`version_evidence`、report/审批/LDAP/幂等表均明确保留。列级审计以实际 `grep`（如下）为准，禁止凭历史经验删除。

```bash
cd backend
# 表引用审计
for t in $(grep -ho 'create table if not exists [a-z_]*' migrations/000[1-7]_*.sql | awk '{print $NF}' | sort -u); do
  echo "$t $(grep -rIl "\b$t\b" --include='*.go' internal cmd | grep -v _test.go | wc -l)"
done
# quality 专用列/旧字段引用（0012 后应只剩 legacy 工具/文档/测试）
grep -rn 'assignee_id\|resolution_explanation\|fixed_version_id\|resolved_at' --include='*.go' internal cmd | grep -v _test || true
# 旧布局 key 引用允许清单：storage/key 定义、legacy 工具/测试、api 删除后 legacy cleanup（仅 Delete，OBS-2）
```

## 3. 明确保留、不清理的当前能力（0012 未触碰）

- `version_evidence` / `approvals` / `work_moderation_actions` / `work_appeals`：治理、证据、审批能力。
- `feedback.kind='report'` 举报兜底（P1 明确保留，P2 reports 替换）。
- `identities` / `sessions` / `oauth_tokens` / LDAP 相关列：登录、Agent 授权。
- `analytics_events` / `analytics_seen`、`work_slug_aliases`、`work_slug_tombstones`、`blobs`、`uploads`、`upload_parts`、`jobs`、`audit` 等：当前 P1 运行时能力。
- legacy 旧对象迁移能力（`cmd/yaji-migrate-storage`、`cmd/yaji-backfill-p1 -cleanup-only`、`registry.MigrateLegacyVersion`）：保留但标注一次性 LEGACY，不进入启动/默认流程（见 §4）。

## 4. 旧对象布局 `versions/<verId>/...` 运行时边界

**代码审计（2026-12-01，p1-arch）：**

```bash
cd backend
# 旧布局 key 读取/删除只允许 legacy 迁移工具/测试使用：
grep -rn 'PackageKey\|FileKey' --include='*.go' internal cmd | grep -v _test
# 结果仅：
#  internal/migrate/migrate.go          （legacy 回填 CLI）
#  internal/registry/artifacts.go       （MigrateLegacyVersion，仅 legacy 工具调用）
#  internal/storage/storage.go          （key 定义）
#  cmd/yaji-migrate-storage/main.go     （legacy 一次性工具）
#  cmd/yaji-backfill-p1                  （legacy 一次性回填 CLI）
```

- `yajid`/`internal/api`/`internal/registry/handlers.go`/预览/下载/上传等**正常运行时入口不读取旧前缀**；所有分发字节只从 `blobs/sha256/...`、`manifests/sha256/...` 读取。
- `MigrateLegacyVersion` 仅由 `cmd/yaji-migrate-storage` 与 `cmd/yaji-backfill-p1`（legacy 回填）调用，不进入 `main`/`make up`/`make seed`/`make run`/`make verify`。
- **OBS-2（运行时旧 key 清理残留）**：`internal/api/work_lifecycle.go` 删除作品后调用 `cleanupVersionObjects`（`works_handlers.go`），后者用 `storage.PackageKey/FileKey` 对旧前缀做**删除**（仅 Delete、不读取、不 fallback），属于历史遗留的尽力清理死代码；不影响运行时读取边界，但 §4 的“`PackageKey/FileKey` 仅 legacy 工具/测试/key 定义”应理解为**读取/分发路径**。该 dead code 归 api owner 后续删除或显式标注 legacy cleanup（task-48 不改 api 业务文件）。
- 旧布局的读取/删除只允许离线窗口执行；P1 运行时不提供回退（无双读、无 fallback）。

## 5. 验证口径（task-48 执行）

1. 新库 `0001→0012`：`db.Migrate` 一次通过；`cmd/yaji-seed` 可正常写入（seed 样例已改为 `kind=report`，保留 expected/actual/environment，删除 quality/assignee 样例）。
2. 0007 存量夹具：由 `cmd/yaji-backfill-p1`（LEGACY）一次性升级，0012 随后清理 quality 行/列；report 行保留。
3. 执行 `0012` 两次幂等；空库/存量夹具均无报错。
4. 备份/恢复：迁移后备份 → 新 project 恢复 → 校验 schema=12、quality 行 0、report 保留、旧 `versions/` 对象 0。
5. 静态检查：`grep` 旧列/旧布局引用除 `docs/legacy/`、迁移文件、legacy 工具/测试外应为 0。
