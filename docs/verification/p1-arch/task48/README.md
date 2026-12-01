# task-48 架构收敛：旧数据/迁移工具清理证据（0012 + legacy 收口 + schema 审计）

**worktree：** `p1-arch`（分支 `p1-arch`，基线 `aa15857`）。**日期：** 2026-12-01。**未 commit。**
**独立性：** 一次性 Docker project `yaji-p1-arch`（PG `127.0.0.1:55492`、RustFS `127.0.0.1:59170`）与恢复 project `yaji-p1-archr`（PG 55502 / RustFS 59180）；未触碰开发栈 `yaji`/`yaji_test` 或共享卷。
**证据命名：** 根目录 `.gitignore` 忽略 `*.log`，本目录原始输出统一为 `.txt`。

## 1. 迁移 0012

文件：`backend/migrations/0012_p1_drop_quality_feedback.sql`

| 动作 | 对象 | 依据 |
|---|---|---|
| 删除数据 | `feedback.kind='quality'` 全部行 | pre-P1 quality 工作流已按 policy-kernel §3 删除；report 兜底保留 |
| 删除列 | `assignee_id`、`resolution_explanation`、`fixed_version_id`、`resolved_at` | quality 专用；report 不读取 |
| 保留列 | `expected/actual/environment/internal_reason/status/title/...` | report 提交/展示当前仍使用（P2 reports 替换时再统一） |
| 保留对象 | `feedback.kind='report'` 行、`version_evidence`、approvals、LDAP/sessions 等 | 当前能力，禁止误删 |

- 迁移由迁移器事务包裹；`delete` + `drop column if exists` 幂等；直接重复执行两次无报错。
- schema 审计文档：[docs/legacy/schema-removed.md](../../legacy/schema-removed.md)（含 0001-0007 建表引用审计、0008/0012 历史删除、明确保留能力）。
- 代码同步（lead 裁决 A）：`model.Feedback` 移除 4 个 quality 字段、`FeedbackView` 移除 `Assignee/Resolution`；`seed.go` 改为 `kind=report` 样例（保留 expected/actual/environment）；`feedback.go` report INSERT 去掉 `assignee_id` 由 agent-2 task-45 完成（本任务未改该文件）。

## 2. 验证结果

### 2.1 迁移测试（独立 scratch DB `yaji_arch_verify`）
- `TestMigration0012DropsQualityFeedback` PASS：存量 quality+report 夹具 → quality 行删除、report 行/字段保留、4 个 quality 列删除、expected/actual/environment/internal_reason/status 保留、0012 直接复跑两次幂等、`model.Feedback`（Lax）读取 report 行成功。
- `TestMigration0012EmptyDatabase` PASS：空库 0001→0012 一次通过，`schema_migrations=12`，feedback 仅 report-only 结构。
- `go test ./internal/migrate -count=1` 全 PASS；日志 [tests-0012.txt](tests-0012.txt)。

### 2.2 新库 0001→0012 + seed
- `cmd/yaji-admin status` 对空库 `yaji_arch_new` 执行迁移 → exit 0，`schema=12`。
- `cmd/yaji-seed` → exit 0（用户 3 / 作品 16 / 版本 19），`feedback` 仅 `report=1`；见 [new-db-migrate.txt](new-db-migrate.txt)、[seed.txt](seed.txt)。

### 2.3 0007 存量夹具 + legacy CLI 升级
- 在独立实例默认库 `yaji` 构造 0007 夹具：2 用户/1 公开作品/1 版本/quality+report 各 1 行/旧 `versions/ver_arch/...` 对象 2 个。
- 显式运行 **LEGACY** `cmd/yaji-backfill-p1 -dry-run=false`（一次性离线工具）→ exit 0：旧对象迁移并删除（`versions/` 对象=0，blobs=2/manifests=1）、schema 自动升级到 12、quality 行 0、report 行保留（expected/actual/environment/internal_reason 保留）、4 个 quality 列 0；见 [legacy-upgrade.txt](legacy-upgrade.txt)、[db-checks.txt](db-checks.txt)。

### 2.4 迁移后 report 运行时（真实 API）
- 当前代码 `yajid` 连新库 `yaji_arch_new`：登录后 `POST /api/works/{workId}/feedback`（`kind=report`，expected/actual/environment）→ **HTTP 201**，返回 `feedback.kind=report/status=open`；证明 0012 后 report 路径不再依赖 quality 列；见 [report-submit.txt](report-submit.txt)。

### 2.5 备份/恢复 + 运行时旧布局边界
- 升级后 `make backup OUT=/tmp/arch-drill/backup` → exit 0；`make restore` 到新 project `yaji-p1-archr` → exit 0。
- 恢复库校验：`schema=12`、`feedback report=1/quality=0`、quality 列=0、旧 `versions/` 对象=0、blobs=2/manifests=1；见 [backup.txt](backup.txt)、[restore.txt](restore.txt)、[restore-verify.txt](restore-verify.txt)。
- 恢复实例上启动当前 `yajid`（不读取旧布局）：`GET /api/works/wk_arch` 200、Registry packument/dist/files 全 200，dist 字节 SHA-256 与 DB 一致；旧 `versions/` 对象已不存在，证明运行时只读 `blobs/`、`manifests/`；见 [runtime-check.txt](runtime-check.txt)。

## 3. LEGACY 工具收口
- `cmd/yaji-migrate-storage`、`cmd/yaji-backfill-p1`（含 `-cleanup-only`）、`registry.MigrateLegacyVersion`、`internal/migrate` 均加 **LEGACY 一次性工具** 头注释；明确不进入 `yajid` 启动、`make up/seed/run/verify`。
- `Makefile` 的 `p1-backfill` 帮助标注 `[LEGACY 一次性]`，执行前向 stderr 打印 LEGACY 警告；无任何默认目标/启动流程调用它。
- 运行时旧布局**读取/分发**审计：`grep PackageKey/FileKey` 仅命中 legacy 迁移工具/测试、`storage` key 定义，以及 `internal/api` 删除作品后的 legacy cleanup（只 Delete、不读取、不 fallback，见 §3.1 OBS-2）；`internal/api` 读取路径、`internal/registry/handlers.go`、预览/下载/上传均无 `versions/<verId>/...` 读取或 fallback。
- `docs/p1-migration-runbook.md` 增加「LEGACY 边界」章节：旧布局仅离线工具处理，P1 运行时不兼容；升级后必须旧对象=0、状态 done/剩余 0 才启动新后端。

## 3.1 复评 OBS 处置（agent-1 task-48 PASS 后的 2 个非阻断项）

- **OBS-1（DB CHECK 未收紧）**：保留 `feedback.kind` 仍允许 `quality`、`status` 仍允许 `tracking/resolved`。决定：**不新增/不修改 0012 收紧历史 CHECK**——0012 已删除 quality 行/列，当前代码只写 `kind=report`、`status=open/dismissed`；旧 CHECK 值不可达，保留可避免迁移回滚/存量升级窗口被约束阻塞。已在 `docs/legacy/schema-removed.md` §1 明确记录，P2 reports 替换旧表时一并删除。
- **OBS-2（运行时旧 key 清理 dead code）**：`internal/api/work_lifecycle.go` 删除作品后调用 `cleanupVersionObjects`（`works_handlers.go`），仍用 `storage.PackageKey/FileKey` 做旧前缀**删除**（不读取、不 fallback）。决定：task-48 **不改 api 业务文件**（归 agent-2）；已在审计文档 §4 精确标注为 legacy cleanup dead code，运行时读取/分发边界不受影响，后续由 api owner 删除或标 legacy。

## 4. 结论与限制
- task-48 范围内：0012、legacy 工具收口、schema 审计、新库/存量夹具/备份恢复/report 运行时全部通过；未误删 report/approval/LDAP/version_evidence 等当前能力。
- 未 commit；临时 project `yaji-p1-arch`/`yaji-p1-archr` 与 `/tmp/arch-drill` 为验证资源，复核后可清理。
- 全仓 `go build ./...`/`go vet ./...` 在 task-48 验证时为绿；并行 owner（policy/Quality Web/MCP）仍在改动时可能瞬时红，以最终串行门禁为准。
