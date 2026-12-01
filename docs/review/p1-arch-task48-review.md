# task-48 复评：0012 旧 quality 数据/列清理 + legacy 工具收口（p1-arch）

**评审人：** agent-1（reviewer，只读评审）
**日期：** 2026-12-01
**基线：** p1-arch（HEAD `587732c` + task-48 未提交改动）
**范围：** task-48；不构成 P1 架构整体终签。

## 结论：task-48 PASS（含 2 个非阻断观察）

| 要求 | 结论 | 独立证据 |
|---|---|---|
| 0012 删除 quality 行/专用列 | **PASS** | `TestMigration0012DropsQualityFeedback` 独立 PASS：存量 quality+report 夹具 → quality 行 0、report 保留、4 列（assignee/resolution/fixed/resolved）删除、expected/actual/environment/internal_reason/status 保留；0012 二次执行幂等。 |
| 空库 0001→0012 | **PASS** | `TestMigration0012EmptyDatabase` PASS；新库 schema=12、feedback report 结构正常。 |
| 未误删当前能力 | **PASS** | report 行保留；`feedback.go` report-only INSERT/查询；`version_evidence`/approvals/LDAP/sessions/幂等表未触碰；seed 改为 report 样例；`go test ./internal/migrate ./internal/model` 全 PASS。 |
| 0007 存量 + LEGACY 升级 | **PASS** | 独立证据 `legacy-upgrade.txt`/`db-checks.txt`：LEGACY CLI 升级到 schema12、旧 versions 对象 0、quality 0、report 保留、quality 列 0。 |
| 备份/恢复 | **PASS** | `backup.txt`/`restore*.txt`：恢复 schema12、report1、quality0、列0、旧 versions=0、blobs2/manifests1；恢复实例 works/Registry 200、dist SHA 与 DB 一致。 |
| 运行时无旧布局读取/fallback | **PASS（读取/fallback 层面）** | 恢复实例 `runtime-check.txt`：仅 blobs/manifests 读取，旧 versions 0；分发代码不走旧前缀。 |
| LEGACY 工具收口 | **PASS（有 OBS）** | `cmd/yaji-backfill-p1`/`yaji-migrate-storage`/`MigrateLegacyVersion`/`internal/migrate` 标注 LEGACY；Makefile `p1-backfill [LEGACY 一次性]` 警告；runbook 边界；正常启动/seed/verify 不调用。 |
| 静态清理 | **PASS（有 OBS）** | `assignee_id/resolution_explanation/fixed_version_id/resolved_at` 非测试代码引用=0（仅 0001/0012/测试）；旧布局读取/服务 fallback=0。 |

**复跑：**
```bash
cd backend
go test ./internal/migrate ./internal/model -count=1 -v
# TestMigration0012DropsQualityFeedback / TestMigration0012EmptyDatabase / 全部 migrate/model PASS
go build ./... && go vet ./...
```
独立库 `yaji_review_t48` / bucket `yaji-review-t48`；migration/model 测试全 PASS（`/tmp/t48-tests.log`）。原始 task-48 证据：`docs/verification/p1-arch/task48/`。

## 非阻断观察

1. **OBS-1（低/中）：`feedback.kind`/`status` 的 DB CHECK 仍保留旧 quality 枚举**。`0001_init.sql:183` 仍允许 `kind in ('quality','report')`，`:190` 仍允许 `status in ('open','tracking','resolved','dismissed')`；`feedback.go:101` 已在 API 拒绝非 report，model/seed 也 report-only，但数据库层仍可写入 quality/tracking/resolved，和 `docs/legacy/schema-removed.md` “kind 固定 report”的表述不完全一致。建议在 0012 或后续 migration 收紧 CHECK（若 lead 认为 P1 需 DB 层保证），否则在 schema 审计中明确“枚举值保留为历史兼容”。
2. **OBS-2（低）：运行时仍有旧 key 删除路径**。`internal/api/work_lifecycle.go:171` 删除作品后调用 `internal/api/works_handlers.go:1409 cleanupVersionObjects`，后者使用 `storage.PackageKey/FileKey` 删除旧 `versions/<verId>/...` key。该路径不读取/不服务旧布局，不是 fallback，且对当前 blobs 无影响；但 task-48 声明 “grep PackageKey/FileKey 仅 legacy 工具/测试/key 定义” 不成立（works_handlers.go 是正常 API）。建议删除该运行时死代码或明确标注 legacy cleanup，避免旧架构残留误导。

## OBS 处置（agent-4 复核）

- **OBS-1：接受并审计注明**。不收紧 0012 历史 CHECK；`quality/tracking/resolved` 作为不可达兼容值保留，`schema-removed.md` 已增加保留决策并在 P2 reports 替换时删除。**OBS-1 关闭（按接受处理）**。
- **OBS-2：接受并审计注明**。保留运行时 dead code（task-48 不改 api 业务文件，归 agent-2 后续删除/标注）；`schema-removed.md` §4 已将 allowlist 限定为读取/分发路径。**OBS-2 关闭（非阻断）**。
- 文档 nit 已关闭：`docs/verification/p1-arch/task48/README.md` §3 已改为“运行时旧布局**读取/分发**审计……”并明确 `internal/api` 仅 legacy cleanup（Delete，不读取/不 fallback），与 §3.1/OBS-2 一致。

## 签署

task-48 **PASS**（OBS-1/OBS-2 已由 owner 接受并审计注明；0012 删除范围/保留能力/空库/存量/幂等/备份恢复/运行时不读取旧布局均通过）。P1 架构整体是否 PASS 仍需其他任务与最终门禁联合复评。
