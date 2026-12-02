# P4 清理审计（旧命令/字段/路由/脚本/配置）

**状态：** 2026-12-02 审计；原则：**先证明无引用再删**，保留迁移、审计、合规数据与历史验证/评审证据；不篡改旧 PASS/REJECT。

## 1. 已删除

| 对象 | 原因 | 验证 |
|---|---|---|
| `backend/yaji-backfill-p1`（仓库内误提交的 Mach-O 二进制） | 运行时/镜像均不应依赖仓库二进制；一次性工具源码 `backend/cmd/yaji-backfill-p1` 保留，由 `go run`/镜像构建使用 | `git ls-files` 无其他二进制；Makefile/Dockerfile/文档引用源码命令，不引用该文件；提交 `a2b7632` 删除 |
| 旧运行时字段/路由/MCP 工具（P1/P2 已删，不保留 shim） | 设计 §1.6/§5.3：pre-GA 无兼容层 | `backend/internal/contracttest` 的 `TestLegacyContractZeroOccurrences`、`YAJI_ARCH_STRICT_ROUTES=1`；旧字段 `recommendedVersionId/visibleVersionId/packageSha256/field_removed`、旧路由 by-id/quality、旧 MCP feedback 工具在运行时源码零出现（legacy/迁移/历史文档/测试断言除外） |
| 旧 `yaji-analytics-cleanup` 的默认运行路径 | P3 schema 上已禁用；生产统一 `yaji-analytics -mode cleanup` | 命令保留为**显式 tombstone**：检测到 `analytics_job_state` 即退出 2，禁止删 raw；文档与 P1 验证脚本保留，避免旧实例被静默清理 |

## 2. 明确保留（不是死代码/死配置）

| 对象 | 保留理由 |
|---|---|
| `backend/migrations/0001–0016` | 迁移历史不可重写；contracttest 记录 0001–0016 校验和；P4 只新增 0016 |
| `backend/cmd/yaji-backfill-p1`、`yaji-migrate-storage`、`yaji-analytics-cleanup` | LEGACY 一次性/墓碑工具；不进入 `yajid` 启动、`make up/seed/run/verify` 默认路径；用于 pre-P1/P2 实例的受控升级窗口 |
| `docs/legacy/`、`docs/verification/**`、`docs/review/**` | 历史契约归档与验收/评审证据；P4 不篡改旧结论 |
| `p1_legacy_migration_state`、`p1_legacy_archived_privatized`、`audit`、`operations` 等表/数据 | 迁移状态、合规与审计追溯；P4 清理不删除仍被引用/法务保留的数据 |
| `scripts/p1-*.sh`、`scripts/p2-*.sh`、`scripts/p3-*.sh` | 历史验证与回归脚本仍可复跑；P4 新门禁在 `scripts/ga-*`，不删除旧证据入口 |
| `YAJI_MIRROR_STATUS_URL` 等运维配置 | 由 healthz/mirror 使用；config golden 冻结键名；未发现无引用键 |

## 3. 静态检查命令

```sh
cd backend
YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1
go test ./internal/contracttest -count=1
# 旧字段/旧路由/旧工具（运行时源码；排除测试/legacy/迁移）
rg -n 'recommendedVersionId|visibleVersionId|packageSha256|field_removed|downloads/by-id|/api/admin/quality' \
  --glob '!**/*_test.go' --glob '!docs/**' --glob '!backend/internal/legacy/**' .
```

## 4. 结论

- 未发现仍在运行时使用的旧字段/旧路由/旧 MCP 工具；契约守卫可失败（负控 self-test）。
- 未删除迁移/审计/合规数据；未删除仍被引用的一次性工具与验证脚本。
- 后续若确认 pre-P1/P2 升级窗口永久关闭，可另案删除 `cmd/yaji-backfill-p1`/`cmd/yaji-analytics-cleanup` 与对应 P1 脚本；P4 不静默删除。
