# AR-4 多入口真实 TLS + 共享缓存矩阵：FAIL

- 生成时间：2026-12-03T12:05:24+00:00
- 结果：PASS=19 FAIL=1 SKIP=0 NOTE=0 BLOCKED=0
- 证据语义：只有真实运行通过才 PASS；SKIP/BLOCKED 不计入 PASS；NOTE 为已声明的窗口/边界。

## 环境与构建（脱敏）

```
generatedAt=2026-12-03T12:05:11Z
runId=20261203T123000Z-ar4-second
gitHead=dd3d6ae446f00fd187a9430edb84b82e4e328a2a
gitBranch=candidate/remote-mcp-20261203
gitDirtyFiles=55
scriptSha256=55c5370a24fed4beb055caa2fef6042b238c847372fc122fcb70930c63b56737
matrixPySha256=ad103cb92d1a33255902c6c903121418101c1b6cb7843e2a14d588fd3fc797a0
yajidSource=worktree-build
yajidSha256=7b0373fa9ac7901bbcae8dc41381f63cbdde552552eb64d2b9690aebe826ea6d
yajidSize=37336114
appHost=yaji-ar4.test
previewHost=preview.yaji-ar4.test
tlsPort=51199
appDebugPort=51425
previewDebugPort=51426
composeProject=yaji-p4-ar4cache-e47a9e80
cacheComposeProject=yaji-ar4-cache-f8aed06d
migrationHead=19
migrationCount=19
seedUsers=3
seedWorks=16
tlsCertSha256Fingerprint=4C:70:CF:9A:79:60:CB:27:9B:92:79:D9:17:4E:3D:85:87:3A:BA:30:38:8F:55:36:EC:71:DB:A6:D1:7B:39:8A
nginxImage=nginx:alpine
nginxImageId=sha256:ef9a6e2b45c23a9693064eb858517632288d5da63bcb9f86c7cef4983290f41e
cacheConfigSha256_16=ff5ac3f465361faa edge.conf 1cbee229b0d1204c frontend.conf 25a2c5d9bcc25406 compose.yml 
cacheZone=yaji_public(max_size=256m,inactive=10m)
originCacheControl=package-dist:public,max-age=60,must-revalidate;registry:public,max-age=30,must-revalidate
```

## 检查明细（prechecks + matrix）

| 阶段 | 结果 | 检查 | 说明 |
|---|---|---|---|
| PRE | PASS | PRE-TOOLS | docker compose/curl/openssl/python3(botocore)/go 可用 |
| PRE | PASS | PRE-BASELINE | git HEAD=dd3d6ae446f00fd187a9430edb84b82e4e328a2a branch=candidate/remote-mcp-20261203 dirtyFiles=55 |
| PRE | PASS | PRE-GOFMT | gofmt -l internal/registry internal/mirror 无输出 |
| PRE | PASS | PRE-GOVET | go vet ./internal/registry ./internal/mirror 通过 |
| PRE | PASS | PRE-GOBUILD | go build ./internal/registry ./internal/mirror 通过 |
| PRE | PASS | PRE-ISOLATION | 独立 project=yaji-ar4-cache-f8aed06d TLS=127.0.0.1:51199 subnet=10.222.151.0/24 |
| PRE | PASS | PRE-TLS-CERT | TLS 证书 SAN=yaji-ar4.test,preview.yaji-ar4.test,localhost,127.0.0.1 fp=4C:70:CF:9A:79:6… |
| PRE | PASS | PRE-STACK-UP | 隔离 compose project=yaji-p4-ar4cache-e47a9e80 app=51425 preview=51426 |
| PRE | PASS | PRE-STACK-ISOLATION | 独立 project（非 yaji/yaji-ga） |
| PRE | PASS | PRE-STACK-HEAD | 迁移 head=19 count=19 |
| PRE | PASS | PRE-STACK-SEED | seed works=16 users=3 |
| PRE | PASS | PRE-BINARY | yajid source=worktree-build sha256=7b0373fa9ac7901b… size=37336114 |
| PRE | PASS | PRE-YAJID | yajid 以 TLS canonical origin 重启：pid=99296 instance=yaji-p4-ar4cache-e47a9e80 previewHealth=200 |
| PRE | PASS | PRE-NGINX-T | edge nginx -t 通过 |
| PRE | PASS | PRE-NGINX-T-FRONTEND | frontend nginx -t 通过 |
| PRE | PASS | PRE-TLS-ENTRY | TLS 主入口/预览 origin 均 200（yaji-ar4.test / preview.yaji-ar4.test :51199） |
| PRE | PASS | MATRIX | 多入口矩阵全部必需检查通过（明细见 checks.tsv/summary.md） |
| PRE | PASS | CLEANUP | 隔离 project/卷/网络/端口已清理且无残留 |
| PRE | FAIL | GO-TESTS | go test 未通过（见 go-tests/run.log） |
| PRE | PASS | REDACTION | 证据脱敏扫描通过（无凭据/令牌值命中） |

## 缓存 / 时间语义与边界

- 共享缓存：edge nginx `proxy_cache_path /var/cache/nginx/ar4 ... keys_zone=yaji_public`；缓存键 `$request_method$host$request_uri`（仅匿名 URL）；带 Cookie/Authorization 的请求 BYPASS 且不落盘；票据/预览/上传/OAuth/MCP 路由 `proxy_cache off`。
- TTL：包 dist 与分发字节 origin `public, max-age=60, must-revalidate`；Registry/匿名元数据 `public, max-age=30, must-revalidate`。`proxy_cache_revalidate on`：到期用 If-None-Match 回源重验；未启用 `proxy_cache_use_stale`，源站明确拒绝/不可达时不回退旧字节。
- 旧缓存窗口：治理拒绝前的已缓存 200 在 TTL 内仍可能被共享缓存返回（WINDOW-* 行实测剩余秒数），到期后必须回源并按当前策略拒绝（D/F/H 阶段断言）；nginx 不为缓存响应补 Age 头，窗口按 origin max-age 度量。
- 预览：独立 origin（`YAJI_PREVIEW_BASE_URL` 指向 TLS 预览主机），capability 响应 `private, no-store`、共享缓存 off；仅关下载不影响预览，转私/撤回后旧预览票据停止兑换（G 阶段）。
- 匿名对象桶：RustFS 私有 bucket，匿名 GET/HEAD/List 均拒绝；合成对象损坏只用于隔离 bucket，恢复后逐字节核对（J 阶段）。

## FAIL 明细

- PRE GO-TESTS：go test 未通过（见 go-tests/run.log）

## 清理与残留

```
 Container yaji-ar4-cache-f8aed06d-edge-1 Stopping 
 Container yaji-ar4-cache-f8aed06d-edge-1 Stopped 
 Container yaji-ar4-cache-f8aed06d-edge-1 Removing 
 Container yaji-ar4-cache-f8aed06d-edge-1 Removed 
 Container yaji-ar4-cache-f8aed06d-frontend-1 Stopping 
 Container yaji-ar4-cache-f8aed06d-frontend-1 Stopped 
 Container yaji-ar4-cache-f8aed06d-frontend-1 Removing 
 Container yaji-ar4-cache-f8aed06d-frontend-1 Removed 
 Volume yaji-ar4-cache-f8aed06d_cacheremain Removing 
 Network yaji-ar4-cache-f8aed06d_cache Removing 
 Volume yaji-ar4-cache-f8aed06d_cacheremain Removed 
 Network yaji-ar4-cache-f8aed06d_cache Removed 
清理完成 rc=0
compose/stack cleanup failures=0
residual containers/volumes/networks/ports=0
isolated project=yaji-ar4-cache-f8aed06d
```

