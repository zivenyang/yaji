# AR-4 多入口缓存缺陷：修复记录（产品 + 夹具）

本文件记录 AR-4 真实 TLS + 共享缓存矩阵暴露的产品缺陷、最小修复点、修复前后证据与回归命令。
矩阵脚本：`scripts/ar4-cache-matrix.sh`；矩阵驱动：`deploy/verify-cache/matrix.py`；
隔离夹具：`deploy/verify-cache/`（TLS edge nginx + `proxy_cache_path` 共享缓存 + 内层 frontend，独立预览 origin）。

## 1. 缺陷与修复

### D1. 公开字节 handler 的错误/拒绝响应沿用 `public, max-age`

- **修复前证据**：`20261203T130500Z-ar4-fifth/`（FAIL=13，含 `defects.md`）。
  隔离版本 dist 404、损坏 dist 500 均带 `Cache-Control: public, max-age=30`；
  nginx 共享缓存实测把该 404/500 写入缓存（`cache=EXPIRED/HIT`），版本恢复/对象恢复后匿名请求仍返回旧拒绝。
- **根因/最小修复点**：
  - `backend/internal/api/packages_handlers.go`：入口虽先写 `private, no-store`，
    但 `requireReadableWork`/`requireReadableVersion`（`backend/internal/api/works_service.go:153-172`）
    会按匿名元数据写入 `public, max-age=30`；后续 `writePackageLookupError`/`WriteError`
    不重置该头，导致 404/500 携带公共缓存头。
  - 修复（central）：`backend/internal/httpx/httpx.go` `WriteError` 统一强制
    `Cache-Control: private, no-store`（保留调用方 Vary）。所有错误/拒绝响应不再保留公共缓存头。
  - 成功路径未变：公开 dist 仍 `public, max-age=60, must-revalidate`；
    Registry/匿名元数据仍 `public, max-age=30, must-revalidate`。
- **回归**：`backend/internal/httpx/httpx_test.go` `TestWriteErrorForcesPrivateNoStore`；
  `backend/internal/api/ar4_cache_integrity_integration_test.go`
  `TestAR4ByteErrorCacheHeadersAndObjectIntegrity`（dist 损坏 500→private,no-store→恢复 200）。

### D2. works 文件正文对象缺失/损坏被映射 404 且保留公共缓存头

- **修复前证据**：`20261203T130500Z-ar4-fifth/`（`J-CORRUPT-WORKS-FILE-*` FAIL）：
  损坏文件对象返回 `404 file_not_found` + `Cache-Control: public, max-age=30`，共享缓存缓存该 404。
- **根因/最小修复点**：`backend/internal/api/works_access.go` `handleVersionFile`：
  `readVersionFileBlob` 的任意错误（对象缺失/摘要不符）都映射 404，且未重置缓存头。
- **修复**：
  - 对象缺失 → `500 internal "文件内容暂不可用"`；摘要/大小/读取校验失败 → `500 internal "文件内容校验失败"`；
    均由 `WriteError` 强制 `private, no-store`。只有文件清单中确实没有该 `path` 才返回 404。
  - 恢复对象后同一请求立即 200（不残留公共错误缓存）。
- **回归**：同上集成用例（works 文件损坏 500→private,no-store→恢复 200）。

### D3. 别名 308 重定向沿用匿名元数据的 `public, max-age`

- **契约/现状核对**：`docs/artifact-registry.md:78` 明确“旧 slug 返回 308 或 redirectedTo；Agent 必须使用
  canonical 包名继续，**不缓存旧名**”。Registry 侧 308 已是 `private, no-store`；
  包 API 侧因 `requireReadableWork` 先写 `public, max-age=30` 而不一致。
- **修复**：
  - `backend/internal/api/packages_handlers.go` `writePackageRedirect`：显式
    `private, no-store` + `Vary: Cookie, Authorization`；
  - `backend/internal/registry/handlers.go` `redirectAlias`：显式 `private, no-store`（JSON/非 JSON 分支一致）；
  - `docs/api-contract.md` 缓存条款补充“别名 308 → private, no-store”，错误/拒绝响应不得沿用公共缓存头。
- **回归**：`packages_handlers_unit_test.go` `TestPackageAliasRedirect`；
  `registry/ar4_denial_test.go` `TestRegistryAliasRedirectPrivateNoStore`。

### D4. Registry 文件入口先读对象后判策略（本任务 scope 内修复）

- **问题**：`backend/internal/registry/handlers.go` `handleFile` 先 `Blobs.Get` 再
  `distributionError`；关下载/隔离/撤回 + 对象缺失时会返回 500（泄露对象状态），且拒绝前读取对象。
- **修复**：分发策略判定前移（与 manifest/dist 入口一致）；新增
  `backend/internal/registry/ar4_denial_test.go` `TestRegistryFileDenialPrecedesObjectRead`
  （删除真实对象后断言先返回策略拒绝）。
- **回归**：隔离 PG/RustFS `go test ./internal/registry`。

## 2. 修复前后证据

| 证据 run | 状态 | 说明 |
|---|---|---|
| `20261203T130500Z-ar4-fifth` | FAIL（13 FAIL / 243 PASS） | 修复前：D1/D2/D3 缺陷实测 + 别名期望错误；`defects.md` 记录缺陷。 |
| `20261203T134000Z-ar4-final` | PASS（243 PASS / 0 FAIL / 0 SKIP / 15 NOTE） | 修复后最终矩阵；同一工作树、隔离 TLS + `proxy_cache` 夹具。 |
| `20261203T135500Z-ar4-package` | 见该目录 result.txt | `--package` 解包二进制复跑（记录 yajidSource=external + sha256）。 |

关键 PASS 检查（final 基线，检查 ID 可在 `checks.tsv` 检索）：
`E-RESTORE-CACHE-NOT-STALE`、`J-CORRUPT-PKG-DIST-NOT-CACHED`、`J-CORRUPT-RESTORED-CACHE`、
`J-CORRUPT-WORKS-FILE-500`、`J-CORRUPT-WORKS-FILE-NOT-CACHED`、`J-CORRUPT-WORKS-FILE-RESTORED-CACHE`、
`I-ALIAS-PKG-308-POLICY`、`I-ALIAS-REG-308-POLICY`、`K-RECOVERED-DIST-200`、`GO-TESTS`。

## 3. 回归命令

```bash
# 1) 快检（无需隔离资源）
cd backend
gofmt -l internal/api internal/registry internal/httpx
go vet ./internal/api ./internal/registry ./internal/httpx
go test -count=1 ./internal/httpx ./internal/architecture ./internal/contracttest

# 2) 受影响包 + api AR-4 回归（独立隔离 PG/RustFS）
bash scripts/ga-isolated-stack.sh run --role ar4api -- bash -c '
  cd /path/to/repo/backend || exit 2
  YAJI_TEST_DATABASE_URL="$GA_DATABASE_URL" YAJI_TEST_S3_ENDPOINT="$GA_S3_ENDPOINT" \
  YAJI_TEST_S3_ACCESS_KEY="$GA_S3_ACCESS_KEY" YAJI_TEST_S3_SECRET_KEY="$GA_S3_SECRET_KEY" \
  YAJI_TEST_S3_BUCKET="$GA_S3_BUCKET" YAJI_TEST_S3_REGION=us-east-1 \
  go test -count=1 -run TestAR4ByteErrorCacheHeadersAndObjectIntegrity -v ./internal/api &&
  go test -count=1 ./internal/httpx ./internal/registry ./internal/mirror
'

# 3) 完整多入口 TLS + 共享缓存矩阵（约 8–10 分钟；自动清理隔离资源）
bash scripts/ar4-cache-matrix.sh                                  # 当前工作树
bash scripts/ar4-cache-matrix.sh --package /path/to/unpacked-rc   # 解包镜像 bin/yajid
```

## 4. 注意

- 证据目录按新 run ID 创建，不覆盖既有证据；`20261203T125500Z-ar4-fourth-INVALID` 是脚本中止时
  旧 finalize 误写 PASS 的无效产物（已由 finalize 守卫修复，勿引用）。
- 本文件只描述修复与证据；`CANDIDATE-VERIFICATION.md` / `GA-CLOSEOUT-PLAN.md` /
  `ROOT-CAUSE-AND-FIX-PLAN.md` 由 lead 统一收口。
