# AR-4 观察到的 api 层缓存头缺陷（本任务 scope 外，只报告不改）

## D1 包 dist 错误响应保留元数据公共缓存头 → 共享缓存缓存 404/500

- 相关检查：E-Q-DENIAL-PUBLIC-CACHE-DEFECT, E-RESTORE-CACHE-STALE-REJECT-DEFECT, J-CORRUPT-PKG-DIST-CACHED-DEFECT, J-CORRUPT-PKG-DIST-CC-DEFECT, J-CORRUPT-RESTORED-CACHE-DEFECT
- 文件/行：`backend/internal/api/packages_handlers.go:271`（入口 private,no-store）、`:295`（requireReadableWork 覆盖为 public, max-age=30）、`:318/:323/:328/:336`（错误路径 WriteError 未重置缓存头）；覆盖点 `backend/internal/api/works_service.go:153-162`。
- 复现：隔离版本/撤回版本请求固定版 dist → 404，响应 `Cache-Control: public, max-age=30`；nginx 共享缓存按 origin max-age 缓存该 404（实测 cache=EXPIRED/HIT）；恢复版本后匿名请求仍命中旧 404（E-RESTORE-CACHE-STALE-REJECT-DEFECT）。损坏 dist 对象 → 500 public30 且被缓存（J-CORRUPT-PKG-DIST-CACHED-DEFECT）。
- 最小修复点：字节 handler 在 `requireReadableWork`/`requireReadableVersion` 后重新置 `private, no-store`，只在策略通过且字节校验成功后写最终公共 TTL；或为字节 handler 使用不写元数据缓存头的只读权限检查；错误/拒绝路径统一 private,no-store。

## D2 works 文件正文对象读取失败被映射 404 且保留公共缓存头

- 相关检查：J-CORRUPT-WORKS-FILE-500, J-CORRUPT-WORKS-FILE-CC-DEFECT, J-CORRUPT-WORKS-FILE-RESTORED-CACHE-DEFECT
- 文件/行：`backend/internal/api/works_access.go:161`（requireReadableWork 写 public30）、`:202-205`（readVersionFileBlob 任意错误—含对象缺失/摘要不符—映射 404 file_not_found）。
- 复现：损坏/删除文件对象后请求 `/api/works/{id}/versions/{vid}/file` → 404 + `Cache-Control: public, max-age=30`，共享缓存缓存该 404；恢复对象后匿名请求仍命中旧 404。
- 最小修复点：对象读取/摘要校验失败返回 500（对象暂不可用/完整性失败）+ private,no-store；仅文件清单中确实不存在该 path 时才 404。

## 本任务 scope 内已修复（backend/internal/registry）

- `backend/internal/registry/handlers.go` handleFile：先 `distributionError` 再读对象，避免关下载/隔离/撤回时因对象缺失返回 500 泄漏对象状态；新增 `backend/internal/registry/ar4_denial_test.go` 回归用例（隔离 PG+RustFS 实测通过）。
