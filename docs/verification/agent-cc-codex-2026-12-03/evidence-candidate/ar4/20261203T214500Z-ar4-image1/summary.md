# AR-4 多入口真实 TLS + 共享缓存矩阵：BLOCKED

- 生成时间：2026-12-03T13:14:20+00:00
- 结果：PASS=14 FAIL=0 SKIP=0 NOTE=0 BLOCKED=0
- 证据语义：只有真实运行通过才 PASS；SKIP/BLOCKED 不计入 PASS；NOTE 为已声明的窗口/边界。

## 检查明细（prechecks + matrix）

| 阶段 | 结果 | 检查 | 说明 |
|---|---|---|---|
| PRE | PASS | PRE-TOOLS | docker compose/curl/openssl/python3(botocore)/go 可用 |
| PRE | PASS | PRE-BASELINE | git HEAD=acee7b8e1cce692f7e7c537a6bbf78689f88fbfa branch=candidate/remote-mcp-20261203 dirtyFiles=18 |
| PRE | PASS | PRE-GOFMT | gofmt -l internal/registry internal/mirror 无输出 |
| PRE | PASS | PRE-GOVET | go vet ./internal/registry ./internal/mirror 通过 |
| PRE | PASS | PRE-GOBUILD | go build ./internal/registry ./internal/mirror 通过 |
| PRE | PASS | PRE-ISOLATION | 独立 project=yaji-ar4-cache-1daaff5f TLS=127.0.0.1:61357 subnet=10.223.78.0/24 |
| PRE | PASS | PRE-PACKAGE-COMMIT | 包 git_commit=acee7b8e1cce692f7e7c537a6bbf78689f88fbfa dirty=0 与冻结工作树一致 |
| PRE | PASS | PRE-PACKAGE-ARCH | 包 arch=linux/arm64 version=0.2.0-rc2.20261203 |
| PRE | PASS | PRE-PACKAGE-ARCHIVE | archive sha256=f9f0d4f5ad81ea6def32b1df3677ae8b294c00ab66a0c9a436902cfb0abac4af size=335098138 |
| PRE | PASS | PRE-PACKAGE-IMAGES | app/frontend/postgres/rustfs 实际 image ID 与 images.manifest.tsv 一致 |
| PRE | PASS | PRE-BINARY | yajid source=package-image:yaji-app:0.2.0-rc2.20261203 image=sha256:9c9015112f89d4c0dbfc114d157c2edcc23bf767613cbbf4d0d73a572e4f7cb8 |
| PRE | PASS | PRE-STACK-UP | 实际包栈就绪 project=yaji-gapkg-2c751610 TLS=https://127.0.0.1:59676 |
| PRE | PASS | PRE-STACK-ISOLATION | 独立包栈 project=yaji-gapkg-2c751610（yaji-gapkg- 前缀） |
| PRE | PASS | CLEANUP | 隔离 project/卷/网络/端口已清理且无残留 |

## 缓存 / 时间语义与边界

- 共享缓存：edge nginx `proxy_cache_path /var/cache/nginx/ar4 ... keys_zone=yaji_public`；缓存键 `$request_method$host$request_uri`（仅匿名 URL）；带 Cookie/Authorization 的请求 BYPASS 且不落盘；票据/预览/上传/OAuth/MCP 路由 `proxy_cache off`。
- TTL：包 dist 与分发字节 origin `public, max-age=60, must-revalidate`；Registry/匿名元数据 `public, max-age=30, must-revalidate`。`proxy_cache_revalidate on`：到期用 If-None-Match 回源重验；未启用 `proxy_cache_use_stale`，源站明确拒绝/不可达时不回退旧字节。
- 旧缓存窗口：治理拒绝前的已缓存 200 在 TTL 内仍可能被共享缓存返回（WINDOW-* 行实测剩余秒数），到期后必须回源并按当前策略拒绝（D/F/H 阶段断言）；nginx 不为缓存响应补 Age 头，窗口按 origin max-age 度量。
- 预览：独立 origin（`YAJI_PREVIEW_BASE_URL` 指向 TLS 预览主机），capability 响应 `private, no-store`、共享缓存 off；仅关下载不影响预览，转私/撤回后旧预览票据停止兑换（G 阶段）。
- 匿名对象桶：RustFS 私有 bucket，匿名 GET/HEAD/List 均拒绝；合成对象损坏只用于隔离 bucket，恢复后逐字节核对（J 阶段）。

## 清理与残留

```
==> 清理 TLS edge 与发行包 project yaji-gapkg-2c751610
CLEANUP_RESULT=PASS
compose/stack cleanup failures=0
residual containers/volumes/networks/ports=0
isolated project=yaji-ar4-cache-1daaff5f
```

