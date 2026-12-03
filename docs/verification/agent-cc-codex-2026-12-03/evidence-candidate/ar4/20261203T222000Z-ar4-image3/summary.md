# AR-4 多入口真实 TLS + 共享缓存矩阵：FAIL

- 生成时间：2026-12-03T13:26:18+00:00
- 结果：PASS=245 FAIL=3 SKIP=0 NOTE=15 BLOCKED=0
- 证据语义：只有真实运行通过才 PASS；SKIP/BLOCKED 不计入 PASS；NOTE 为已声明的窗口/边界。

## 环境与构建（脱敏）

```
generatedAt=2026-12-03T13:21:33Z
runId=20261203T222000Z-ar4-image3
gitHead=acee7b8e1cce692f7e7c537a6bbf78689f88fbfa
gitBranch=candidate/remote-mcp-20261203
gitDirtyFiles=35
scriptSha256=b569fa13ce584e4ac31f0046bfa54438768d203413288f17931b271910df9e29
matrixPySha256=510eded6bea8f3571cb78924495dc61baf207b92bb35c89de8832a17ba626531
yajidSource=package-image:yaji-app:0.2.0-rc2.20261203
yajidSha256=sha256:9c9015112f89d4c0dbfc114d157c2edcc23bf767613cbbf4d0d73a572e4f7cb8
yajidSize=docker-image
appHost=yaji-ar4.test
previewHost=preview.yaji-ar4.test
tlsPort=51124
appDebugPort=51069
previewDebugPort=51070
composeProject=yaji-gapkg-af7a1273
cacheComposeProject=yaji-ar4-cache-0b1413c8
migrationHead=19
migrationCount=19
seedUsers=3
seedWorks=16
tlsCertSha256Fingerprint=33:1B:8F:64:99:5F:EB:22:6E:8E:F3:E9:B8:0D:60:5F:78:E5:9B:90:34:1D:8F:39:75:C1:27:A8:E4:E9:FA:AB
nginxImage=nginx:alpine
nginxImageId=sha256:ef9a6e2b45c23a9693064eb858517632288d5da63bcb9f86c7cef4983290f41e
cacheConfigSha256_16=a6b61461d1be057a edge.conf 787859abe7fd2ba5 frontend.conf 25a2c5d9bcc25406 compose.yml 
cacheZone=yaji_public(max_size=256m,inactive=10m)
originCacheControl=package-dist:public,max-age=60,must-revalidate;registry:public,max-age=30,must-revalidate
packageMode=actual-unpacked-image
packageDir=/Users/yangziwen/workspace/git/zivenyang/yaji/dist/yaji-release-0.2.0-rc2.20261203-arm64
packageVersion=0.2.0-rc2.20261203
packageArch=linux/arm64
packageGitCommit=acee7b8e1cce692f7e7c537a6bbf78689f88fbfa
packageArchiveSha256=f9f0d4f5ad81ea6def32b1df3677ae8b294c00ab66a0c9a436902cfb0abac4af
packageStackProject=yaji-gapkg-af7a1273
packageTlsOrigin=https://127.0.0.1:51072
packageStackEvidence=/Users/yangziwen/workspace/git/zivenyang/yaji/docs/verification/agent-cc-codex-2026-12-03/evidence-ga-closeout/20261203T221500Z-ar4pkg3
cacheTlsOrigin=https://yaji-ar4.test:51124
appPlainUpstreamPort=51069
previewPlainUpstreamPort=51070
packageRunningImage=yaji-app:0.2.0-rc2.20261203	manifest=sha256:9c9015112f89d4c0dbfc114d157c2edcc23bf767613cbbf4d0d73a572e4f7cb8	container=yaji-gapkg-af7a1273-app-1	actual=sha256:9c9015112f89d4c0dbfc114d157c2edcc23bf767613cbbf4d0d73a572e4f7cb8
packageRunningImage=yaji-frontend:0.2.0-rc2.20261203	manifest=sha256:805dabc44dcd79ef2c85a2c5bf330fc25973bd84959a221df41f8aad523e7100	container=yaji-gapkg-af7a1273-frontend-1	actual=sha256:805dabc44dcd79ef2c85a2c5bf330fc25973bd84959a221df41f8aad523e7100
packageRunningImage=postgres:16-alpine@sha256:f4610795587492cd4fb887c2dc3de301b813278bb6f616992061141b5f15ac36	manifest=sha256:c54a696c68013b2f8f42f479e00a2b6ad24c5ef10ee31cdfb8972cec3dad7eb7	container=yaji-gapkg-af7a1273-postgres-1	actual=sha256:c54a696c68013b2f8f42f479e00a2b6ad24c5ef10ee31cdfb8972cec3dad7eb7
packageRunningImage=rustfs/rustfs:1.0.7@sha256:69bd3c4d8d79b74723bfd68c9fbd9085155d4d4b44a5a136d87502f3075cc68c	manifest=sha256:76e467ade73b068c8ff814d870c37e6e4d704c95f9b40e7edca4d0ef06d458c1	container=yaji-gapkg-af7a1273-rustfs-1	actual=sha256:76e467ade73b068c8ff814d870c37e6e4d704c95f9b40e7edca4d0ef06d458c1
```

## 检查明细（prechecks + matrix）

| 阶段 | 结果 | 检查 | 说明 |
|---|---|---|---|
| PRE | PASS | PRE-TOOLS | docker compose/curl/openssl/python3(botocore)/go 可用 |
| PRE | PASS | PRE-BASELINE | git HEAD=acee7b8e1cce692f7e7c537a6bbf78689f88fbfa branch=candidate/remote-mcp-20261203 dirtyFiles=35 |
| PRE | PASS | PRE-GOFMT | gofmt -l internal/registry internal/mirror 无输出 |
| PRE | PASS | PRE-GOVET | go vet ./internal/registry ./internal/mirror 通过 |
| PRE | PASS | PRE-GOBUILD | go build ./internal/registry ./internal/mirror 通过 |
| PRE | PASS | PRE-ISOLATION | 独立 project=yaji-ar4-cache-0b1413c8 TLS=127.0.0.1:51124 subnet=10.230.31.0/24 |
| PRE | PASS | PRE-PACKAGE-COMMIT | 包 git_commit=acee7b8e1cce692f7e7c537a6bbf78689f88fbfa dirty=0 与冻结工作树一致 |
| PRE | PASS | PRE-PACKAGE-ARCH | 包 arch=linux/arm64 version=0.2.0-rc2.20261203 |
| PRE | PASS | PRE-PACKAGE-ARCHIVE | archive sha256=f9f0d4f5ad81ea6def32b1df3677ae8b294c00ab66a0c9a436902cfb0abac4af size=335098138 |
| PRE | PASS | PRE-PACKAGE-IMAGES | app/frontend/postgres/rustfs 实际 image ID 与 images.manifest.tsv 一致 |
| PRE | PASS | PRE-BINARY | yajid source=package-image:yaji-app:0.2.0-rc2.20261203 image=sha256:9c9015112f89d4c0dbfc114d157c2edcc23bf767613cbbf4d0d73a572e4f7cb8 |
| PRE | PASS | PRE-STACK-UP | 实际包栈就绪 project=yaji-gapkg-af7a1273 TLS=https://127.0.0.1:51072 |
| PRE | PASS | PRE-STACK-ISOLATION | 独立包栈 project=yaji-gapkg-af7a1273（yaji-gapkg- 前缀） |
| PRE | PASS | PRE-STACK-HEAD | 实际包栈迁移 head=19 count=19（候选约定 19） |
| PRE | PASS | PRE-STACK-SEED | 包栈 seed works=16 users=3（合成数据） |
| PRE | PASS | PRE-PACKAGE-INSTANCE | 包栈实例 ID=yaji-gapkg-af7a1273（经包 TLS） |
| PRE | PASS | PRE-S3-PROXY | S3 stream 代理 127.0.0.1:51129 → rustfs:9000（匿名访问 403；bucket=yaji） |
| PRE | PASS | PRE-TLS-CERT | TLS 证书 SAN=yaji-ar4.test,preview.yaji-ar4.test,localhost,127.0.0.1 fp=33:1B:8F:64:99:5… |
| PRE | PASS | PRE-NGINX-T | edge nginx -t 通过 |
| PRE | PASS | PRE-NGINX-T-FRONTEND | frontend nginx -t 通过 |
| PRE | PASS | PRE-TLS-ENTRY | TLS 主入口/预览 origin 均 200（yaji-ar4.test / preview.yaji-ar4.test :51124） |
| PRE | FAIL | MATRIX | 矩阵存在 FAIL（rc=1，见 checks.tsv） |
| PRE | PASS | CLEANUP | 隔离 project/卷/网络/端口已清理且无残留 |
| PRE | PASS | GO-TESTS | api AR-4 缓存/完整性回归 + httpx/registry/mirror（隔离 PG/RustFS）通过 |
| PRE | PASS | REDACTION | 证据脱敏扫描通过（无凭据/令牌值命中） |
| MATRIX | PASS | A-ORIGIN-DIST-CC60 | origin dist Cache-Control public,max-age=60,must-revalidate / public, max-age=60, must-revalidate |
| MATRIX | PASS | A-ORIGIN-DIST-ETAG | ETag 与 dist_sha256 一致 / "sha256:10a478c8c25a2a03ff4160e634120e83687727a2e9596a9e6dc0b28a4cfaf46a" |
| MATRIX | PASS | A-ORIGIN-DIST-SHA | bytes sha/size = dist 10a478c8c25a2a03/395 / 10a478c8c25a2a03/395 |
| MATRIX | PASS | A-PKG-DIST-V1-200 | HTTP 200 / HTTP 200 |
| MATRIX | PASS | A-PKG-DIST-V1-CC60 | public, max-age=60, must-revalidate / public, max-age=60, must-revalidate |
| MATRIX | PASS | A-PKG-DIST-V1-ETAG | ETag=dist sha / "sha256:10a478c8c25a2a03ff4160e634120e83687727a2e9596a9e6dc0b28a4cfaf46a" |
| MATRIX | PASS | A-PKG-DIST-V1-SHA | bytes sha/size = 10a478c8c25a2a03/395 / 10a478c8c25a2a03/395 |
| MATRIX | PASS | A-PKG-DIST-V1-MISS | 首次匿名 GET 回源 MISS / cache=MISS |
| MATRIX | PASS | A-PKG-DIST-V1-HIT | 第二次匿名 GET 命中共享缓存且字节一致 / cache=HIT sha=10a478c8c25a2a03 |
| MATRIX | PASS | A-PKG-DIST-V1-HEAD-200 | HEAD 200 且无响应体 / status=200 body=0 |
| MATRIX | PASS | A-PKG-DIST-V1-HEAD-LEN | HEAD Content-Length=395 / 395 |
| MATRIX | NOTE | A-PKG-DIST-V1-HEAD-CACHE | HEAD cache=MISS（nginx 缓存键含请求方法，HEAD 不复用 GET 条目；因此治理拒绝后 HEAD 立即回源，见 D/E） / HEAD cache=MISS（nginx 缓存键含请求方法，HEAD 不复用 GET 条目；因此治理拒绝后 HEAD 立即回源，见 D/E） |
| MATRIX | PASS | A-PKG-DIST-V1-INM-304 | If-None-Match 命中缓存条目 → 304 + public 头 / status=304 cache=HIT cc=public, max-age=60, must-revalidate |
| MATRIX | PASS | A-PKG-DIST-V2-200-HIT | v1.2.0 dist 200→HIT 且字节/CC 正确 / status=200 cache=HIT cc=public, max-age=60, must-revalidate |
| MATRIX | PASS | A-REG-PACKUMENT-200 | HTTP 200 / HTTP 200 |
| MATRIX | PASS | A-REG-PACKUMENT-CC30 | public, max-age=30, must-revalidate / public, max-age=30, must-revalidate |
| MATRIX | PASS | A-REG-PACKUMENT-ETAG | ETag 存在 / "c27e9950fb34d2621b1d443aaae993d6cad73a07ce0d0911abcfbbb2b728632c" |
| MATRIX | PASS | A-REG-PACKUMENT-PROTO | X-Yaji-Protocol: 1 / 1 |
| MATRIX | PASS | A-REG-PACKUMENT-HIT | 第二次匿名 GET HIT / cache=HIT |
| MATRIX | PASS | A-REG-PACKUMENT-DIST-TAGS | distTags.latest=1.2.0 / {"latest": "1.2.0", "next": "1.3.0-rc.1"} |
| MATRIX | PASS | A-REG-MANIFEST-LATEST-200-HIT | latest manifest 200 + HIT + public30 / status=200 cache=HIT cc=public, max-age=30, must-revalidate |
| MATRIX | PASS | A-REG-MANIFEST-LATEST-VERSION | latest manifest version=1.2.0 schema=v1 / version=1.2.0 schema=yaji/package-manifest/v1 |
| MATRIX | PASS | A-REG-MANIFEST-FILES | manifest 含 SKILL.md 及 sha256 / files=['SKILL.md', 'references/checklist.md', 'references/format.md'] |
| MATRIX | PASS | A-REG-MANIFEST-V1-200 | HTTP 200 / HTTP 200 |
| MATRIX | PASS | A-REG-MANIFEST-V1-HIT | 精确版 manifest 200→HIT + public30 / cache=HIT cc=public, max-age=30, must-revalidate |
| MATRIX | PASS | A-REG-MANIFEST-V1-DIST | manifest dist.sha256 与版本 dist 一致 / sha256:10a478c8c25a2a03ff4160e634120e83687727a2e9596a9e6dc0b28a4cfaf46a |
| MATRIX | PASS | A-REG-MANIFEST-V1-FILES | v1.1.0 manifest 含 SKILL.md sha256 / files=['SKILL.md', 'references/format.md'] |
| MATRIX | PASS | A-REG-MANIFEST-V1-INM-304 | 缓存条目条件请求 → 304 + public 头 / status=304 cache=HIT |
| MATRIX | PASS | A-ORIGIN-MANIFEST-INM-304 | origin 先过策略再 304（Registry 契约） / status=304 cc=public, max-age=30, must-revalidate |
| MATRIX | PASS | A-REG-DIST-V1-200-HIT | Registry dist 200→HIT，字节=dist sha，public30 / status=200 cache=HIT sha=10a478c8c25a2a03 |
| MATRIX | PASS | A-REG-FILE-200-HIT | Registry 文件 200→HIT，字节=v1.1.0 manifest 文件 sha，public30 / status=200 cache=HIT sha=74fdce5e8429a902 |
| MATRIX | PASS | A-REG-FILE-HEADERS | 附件下载 + nosniff + CSP sandbox / cd=attachment; filename=SKILL.md csp=sandbox; default-src 'none'; frame-ances |
| MATRIX | PASS | A-REG-FILE-HEAD | HEAD 200 无响应体且表示头一致 / status=200 body=0 |
| MATRIX | PASS | A-WORKS-FILE-200-HIT | works 文件正文 200→HIT，sha 与 v1.1.0 manifest 一致，public30 / status=200 cache=HIT sha=sha256:74fdce5e8429a cc=public, max-age=30, must-revalidate |
| MATRIX | PASS | A-WORKS-FILE-HEAD | HEAD 200 无响应体 / status=200 body=0 |
| MATRIX | PASS | A-TICKET-V1-EXCHANGE | 票据兑换 200，字节=dist sha，private,no-store / status=200 sha=10a478c8c25a2a03 cc=private, no-store |
| MATRIX | PASS | A-TICKET-V1-NOT-CACHED | 票据路由共享缓存关闭（cache=off，重复请求不命中） / cache1=off cache2=off |
| MATRIX | NOTE | A-TICKET-V1-NO-304 | 票据兑换响应不含 ETag/304 语义（capability 每次重新校验与读字节） / 票据兑换响应不含 ETag/304 语义（capability 每次重新校验与读字节） |
| MATRIX | PASS | A-PREVIEW-200 | 独立 origin 预览 200（内容为 ridge v1.2.0） / status=200 body=1038 |
| MATRIX | PASS | A-PREVIEW-PRIVATE-NOSTORE | 预览 capability 响应 private,no-store / private, no-store |
| MATRIX | PASS | A-PREVIEW-NO-CACHE | 预览 origin 共享缓存关闭，重复请求不命中 / cache1=off cache2=off |
| MATRIX | NOTE | A-PREVIEW-NO-304 | 预览响应无 ETag/304；If-None-Match 不改变表示（capability + no-store） / 预览响应无 ETag/304；If-None-Match 不改变表示（capability + no-store） |
| MATRIX | PASS | B-PRIVATE-DIST-404 | 私有作品 package dist 404 + private,no-store / status=404 cc=private, no-store |
| MATRIX | PASS | B-PRIVATE-DIST-NOT-CACHED | 私有拒绝不进入共享缓存（重复请求不 HIT） / cache=MISS |
| MATRIX | PASS | B-PRIVATE-PACKUMENT-404 | 私有作品 Registry packument 404 + private,no-store / status=404 cc=private, no-store |
| MATRIX | PASS | B-PRIVATE-WORKS-FILE-404-ANON | 匿名读私有作品文件正文 404 + private,no-store / status=404 cc=private, no-store |
| MATRIX | PASS | B-PRIVATE-OWNER-BYTES-403 | owner 读私有作品字节 403 download_disabled + private,no-store + 缓存 BYPASS / status=403 code=download_disabled cc=private, no-store cache=BYPASS |
| MATRIX | PASS | B-PRIVATE-NO-CROSS-IDENTITY-REUSE | owner 响应未污染匿名共享缓存（匿名仍 404、不命中 owner 的拒绝表示） / status=404 cache=MISS code=not_found ownerCode=download_disabled |
| MATRIX | PASS | B-TAKEDOWN-PKG-DIST-410 | 下架入口 410 + private,no-store（无公共缓存头） / status=410 cc=private, no-store code=work_taken_down |
| MATRIX | PASS | B-TAKEDOWN-PKG-DIST-INM-NOT-304 | 带 If-None-Match 的拒绝响应仍 410（不得 304） / status=410 cache=MISS |
| MATRIX | PASS | B-TAKEDOWN-REG-PACKUMENT-410 | 下架入口 410 + private,no-store（无公共缓存头） / status=410 cc=private, no-store code=work_taken_down |
| MATRIX | PASS | B-TAKEDOWN-REG-PACKUMENT-INM-NOT-304 | 带 If-None-Match 的拒绝响应仍 410（不得 304） / status=410 cache=MISS |
| MATRIX | PASS | B-TAKEDOWN-REG-MANIFEST-410 | 下架入口 410 + private,no-store（无公共缓存头） / status=410 cc=private, no-store code=work_taken_down |
| MATRIX | PASS | B-TAKEDOWN-REG-MANIFEST-INM-NOT-304 | 带 If-None-Match 的拒绝响应仍 410（不得 304） / status=410 cache=MISS |
| MATRIX | PASS | B-TAKEDOWN-REG-DIST-410 | 下架入口 410 + private,no-store（无公共缓存头） / status=410 cc=private, no-store code=work_taken_down |
| MATRIX | PASS | B-TAKEDOWN-REG-DIST-INM-NOT-304 | 带 If-None-Match 的拒绝响应仍 410（不得 304） / status=410 cache=MISS |
| MATRIX | PASS | B-TAKEDOWN-REG-FILE-410 | 下架入口 410 + private,no-store（无公共缓存头） / status=410 cc=private, no-store code=work_taken_down |
| MATRIX | PASS | B-TAKEDOWN-REG-FILE-INM-NOT-304 | 带 If-None-Match 的拒绝响应仍 410（不得 304） / status=410 cache=MISS |
| MATRIX | PASS | B-TAKEDOWN-WORKS-FILE-410 | 下架入口 410 + private,no-store（无公共缓存头） / status=410 cc=private, no-store code=work_taken_down |
| MATRIX | PASS | B-TAKEDOWN-WORKS-FILE-INM-NOT-304 | 带 If-None-Match 的拒绝响应仍 410（不得 304） / status=410 cache=MISS |
| MATRIX | PASS | B-WITHDRAWN-MANIFEST-404 | 已撤回版本 manifest 404 version_not_found + private,no-store / status=404 code=version_not_found cc=private, no-store |
| MATRIX | PASS | B-WITHDRAWN-DIST-404 | 已撤回版本 dist 404 / status=404 code=version_not_found |
| MATRIX | PASS | B-WITHDRAWN-PACKUMENT-POLICY | 无可用版本作品元数据按当前策略表达（200 public30 或 404 private,no-store），不得公共缓存拒绝 / status=404 cc=private, no-store |
| MATRIX | PASS | B-ARCHIVED-DIST-200 | 公开归档作品仍可分发（dist 200 public60） / status=200 cc=public, max-age=60, must-revalidate |
| MATRIX | PASS | C-CREDENTIAL-BYPASS | 带 Cookie 的公开 dist 请求绕过共享缓存（BYPASS） / status=200 cache=BYPASS |
| MATRIX | PASS | C-CREDENTIAL-NO-POISON | 凭证请求不改变匿名缓存条目（仍 HIT 原字节） / cache=HIT sha=10a478c8c25a2a03 |
| MATRIX | PASS | C-AUTH-NOT-CACHED | 认证路由 cache=off 且 no-store / cache=off cc=private, no-store |
| MATRIX | PASS | D-PATCH-ALLOW-FALSE | HTTP 200 / HTTP 200 |
| MATRIX | PASS | D-ORIGIN-DIST-V1-403 | origin dist 403 download_disabled + private,no-store（无旧字节） / status=403 code=download_disabled cc=private, no-store |
| MATRIX | PASS | D-ORIGIN-DIST-V1-INM-NOT-304 | 旧 ETag 条件请求在关下载后仍 403（不得错误 304） / status=403 code=download_disabled |
| MATRIX | PASS | D-ORIGIN-DIST-V2-403 | origin dist 403 download_disabled + private,no-store（无旧字节） / status=403 code=download_disabled cc=private, no-store |
| MATRIX | PASS | D-ORIGIN-DIST-V2-INM-NOT-304 | 旧 ETag 条件请求在关下载后仍 403（不得错误 304） / status=403 code=download_disabled |
| MATRIX | PASS | D-ORIGIN-REG-MANIFEST-403 | origin Registry 字节入口 403 download_disabled + private,no-store / status=403 code=download_disabled |
| MATRIX | PASS | D-ORIGIN-REG-DIST-403 | origin Registry 字节入口 403 download_disabled + private,no-store / status=403 code=download_disabled |
| MATRIX | PASS | D-ORIGIN-REG-FILE-403 | origin Registry 字节入口 403 download_disabled + private,no-store / status=403 code=download_disabled |
| MATRIX | PASS | D-ORIGIN-WORKS-FILE-403 | origin works 文件正文 403 download_disabled / status=403 code=download_disabled |
| MATRIX | PASS | D-ORIGIN-TICKET-403 | 旧下载票据在关下载后停止兑换（403，不出旧字节） / status=403 code=download_disabled |
| MATRIX | PASS | D-PACKUMENT-STILL-PUBLIC | 关下载不等于撤包：packument 仍 200 public30 / status=200 cc=public, max-age=30, must-revalidate |
| MATRIX | PASS | D-WITHIN-TTL-WINDOW-DOCUMENTED | TTL 内共享缓存可继续提供旧公开字节（有限窗口，记录不视为通过撤销 SLA） / status=200 cache=HIT sha=10a478c8c25a2a03 |
| MATRIX | NOTE | D-HEAD-CACHED-WINDOW | HEAD 与 GET 使用不同缓存键；先前 HEAD 已缓存的 200 在 TTL 内仍可能返回（status=200 cache=HIT，与 GET 同属有限窗口）；未缓存的 HEAD 立即回源拒绝 / HEAD 与 GET 使用不同缓存键；先前 HEAD 已缓存的 200 在 TTL 内仍可能返回（status=200 cache=HIT，与 GET 同属有限窗口）；未缓存的 HEAD 立即回源拒绝 |
| MATRIX | PASS | D-HEAD-FRESH-NOT-CACHED-DENIED | 从未 HEAD 过的分发路径在关下载后立即 403（HEAD 回源按当前策略） / status=403 cache=MISS |
| MATRIX | NOTE | WINDOW-DOWNLOAD-DISABLED | 治理拒绝后旧缓存窗口上限 60s；实测距上次预热剩余 59.8s（缓存可能继续提供旧 200，边界见 summary.md） / 治理拒绝后旧缓存窗口上限 60s；实测距上次预热剩余 59.8s（缓存可能继续提供旧 200，边界见 summary.md） |
| MATRIX | PASS | D-POST-TTL-DIST-V1-403 | TTL 到期重验后 403 download_disabled；无旧字节/公共缓存头/stale / status=403 cache=EXPIRED code=download_disabled cc=private, no-store stale=- |
| MATRIX | PASS | D-POST-TTL-DIST-V2-403 | TTL 到期重验后 403 download_disabled；无旧字节/公共缓存头/stale / status=403 cache=EXPIRED code=download_disabled cc=private, no-store stale=- |
| MATRIX | PASS | D-POST-TTL-REG-MANIFEST-403 | TTL 到期重验后 403 download_disabled；无旧字节/公共缓存头/stale / status=403 cache=EXPIRED code=download_disabled cc=private, no-store stale=- |
| MATRIX | PASS | D-POST-TTL-REG-DIST-403 | TTL 到期重验后 403 download_disabled；无旧字节/公共缓存头/stale / status=403 cache=EXPIRED code=download_disabled cc=private, no-store stale=- |
| MATRIX | PASS | D-POST-TTL-REG-FILE-403 | TTL 到期重验后 403 download_disabled；无旧字节/公共缓存头/stale / status=403 cache=EXPIRED code=download_disabled cc=private, no-store stale=- |
| MATRIX | PASS | D-POST-TTL-WORKS-FILE-403 | TTL 到期重验后 403 download_disabled；无旧字节/公共缓存头/stale / status=403 cache=EXPIRED code=download_disabled cc=private, no-store stale=- |
| MATRIX | PASS | D-POST-TTL-INM-NOT-304 | 缓存到期后的条件请求不得由旧条目返回 304 / status=403 cache=EXPIRED |
| MATRIX | PASS | D-NO-STALE-FALLBACK | 拒绝后重复请求仍 403（缓存不回退旧字节） / status=403 cache=EXPIRED |
| MATRIX | PASS | D-RECOVERY-PATCH | HTTP 200 / HTTP 200 |
| MATRIX | PASS | D-RECOVERY-ORIGIN-200 | 恢复后 origin 权威 200 + 精确版字节 / status=200 sha=10a478c8c25a2a03 |
| MATRIX | PASS | D-RECOVERY-CACHE-200 | 恢复后缓存重新取权威 200 且字节一致（REVALIDATED/MISS→HIT） / status=200 cache=EXPIRED->HIT sha=10a478c8c25a2a03 |
| MATRIX | PASS | D-RECOVERY-MANIFEST | 恢复后入口 200 / status=200 cache=REVALIDATED |
| MATRIX | PASS | D-RECOVERY-REG-DIST | 恢复后入口 200 / status=200 cache=REVALIDATED |
| MATRIX | PASS | D-RECOVERY-WORKS-FILE | 恢复后入口 200 / status=200 cache=EXPIRED |
| MATRIX | PASS | D-RECOVERY-TICKET | 恢复下载后旧票据按当前权威策略可再次兑换（未被治理撤销） / status=200 sha=10a478c8c25a2a03 |
| MATRIX | PASS | D-RECOVERY-NO-BLANKET | 恢复单个作品不复活下架作品（仍 410） / status=410 |
| MATRIX | PASS | E-QUARANTINE-ADMIN | HTTP 200 / HTTP 200 |
| MATRIX | PASS | E-Q-DIST-V2-404 | 隔离版本 dist 匿名 404 version_not_found / status=404 code=version_not_found cache=EXPIRED |
| MATRIX | PASS | E-Q-DENIAL-PRIVATE-NOSTORE | 隔离版本拒绝响应必须 private,no-store（不得公共缓存） / cc=private, no-store cache=EXPIRED |
| MATRIX | PASS | E-Q-DENIAL-NOT-CACHED | 隔离版本拒绝响应不得进入共享缓存（重复请求不 HIT） / status=404 cache=EXPIRED |
| MATRIX | PASS | E-Q-MANIFEST-V2-404 | 隔离版本 manifest 404 / status=404 code=version_not_found |
| MATRIX | PASS | E-Q-OTHER-VERSION-200 | 同作品其他版本不受单版隔离影响（v1.1.0 200） / status=200 sha=10a478c8c25a2a03 |
| MATRIX | PASS | E-Q-OLD-TICKET-REVOKED | 隔离撤销该版本旧下载票据（404/409） / status=409 code=work_quarantined |
| MATRIX | PASS | E-Q-LATEST-POINTER | 隔离 latest 版本后 latest 指针回退到 1.1.0（不悬空、不回退旧字节） / status=200 version=1.1.0 |
| MATRIX | PASS | E-Q-LATEST-CACHE | TLS 缓存入口 latest 也返回 1.1.0（到期后不返回隔离版） / status=200 cache=EXPIRED version=1.1.0 |
| MATRIX | PASS | E-RESTORE-ADMIN | HTTP 200 / HTTP 200 |
| MATRIX | PASS | E-RESTORE-ORIGIN-200 | 恢复版本后 origin 权威 200 + 原字节 / status=200 sha=ddfed5d100d633a3 |
| MATRIX | PASS | E-RESTORE-BYPASS-200 | 恢复后 bypass 请求取到 200 + 原字节 / status=200 cache=BYPASS |
| MATRIX | PASS | E-RESTORE-CACHE-NOT-STALE | 恢复后匿名共享缓存取到权威 200 + 原字节（旧拒绝未进入公共缓存） / status=200 cache=EXPIRED cc=public, max-age=60, must-revalidate |
| MATRIX | NOTE | E-RESTORE-WINDOW | 隔离期错误响应被共享缓存后的自愈窗口：即使版本恢复，旧 404 最多持续 origin 声明 max-age=30s；本断言在恢复后立即取证。 / 隔离期错误响应被共享缓存后的自愈窗口：即使版本恢复，旧 404 最多持续 origin 声明 max-age=30s；本断言在恢复后立即取证。 |
| MATRIX | PASS | E-RESTORE-LATEST | 恢复后 latest 指针回到 1.2.0 / version=1.2.0 |
| MATRIX | PASS | E-RESTORE-TICKET-STAYS-REVOKED | 已撤销旧票据不因版本恢复而复活（404/409） / status=404 code=not_found |
| MATRIX | PASS | F-BEFORE-PRIVATE-200 | 转私前 dist 200 / status=200 |
| MATRIX | PASS | F-PATCH-PRIVATE | HTTP 200 / HTTP 200 |
| MATRIX | PASS | F-PRIVATE-DIST-404 | 转私后 origin 404 + private,no-store（无旧字节） / status=404 cc=private, no-store code=not_found |
| MATRIX | PASS | F-PRIVATE-DIST-INM-NOT-304 | 旧验证器条件请求仍按当前策略拒绝（不得 304） / status=404 |
| MATRIX | PASS | F-PRIVATE-REG-PACKUMENT-404 | 转私后 origin 404 + private,no-store（无旧字节） / status=404 cc=private, no-store code=not_found |
| MATRIX | PASS | F-PRIVATE-REG-PACKUMENT-INM-NOT-304 | 旧验证器条件请求仍按当前策略拒绝（不得 304） / status=404 |
| MATRIX | PASS | F-PRIVATE-REG-MANIFEST-404 | 转私后 origin 404 + private,no-store（无旧字节） / status=404 cc=private, no-store code=not_found |
| MATRIX | PASS | F-PRIVATE-REG-MANIFEST-INM-NOT-304 | 旧验证器条件请求仍按当前策略拒绝（不得 304） / status=404 |
| MATRIX | PASS | F-PRIVATE-REG-DIST-404 | 转私后 origin 404 + private,no-store（无旧字节） / status=404 cc=private, no-store code=not_found |
| MATRIX | PASS | F-PRIVATE-REG-DIST-INM-NOT-304 | 旧验证器条件请求仍按当前策略拒绝（不得 304） / status=404 |
| MATRIX | PASS | F-PRIVATE-REG-FILE-404 | 转私后 origin 404 + private,no-store（无旧字节） / status=404 cc=private, no-store code=not_found |
| MATRIX | PASS | F-PRIVATE-REG-FILE-INM-NOT-304 | 旧验证器条件请求仍按当前策略拒绝（不得 304） / status=404 |
| MATRIX | PASS | F-PRIVATE-WORKS-FILE-404 | 转私后 origin 404 + private,no-store（无旧字节） / status=404 cc=private, no-store code=not_found |
| MATRIX | PASS | F-PRIVATE-WORKS-FILE-INM-NOT-304 | 旧验证器条件请求仍按当前策略拒绝（不得 304） / status=404 |
| MATRIX | PASS | F-TICKET-V1-REVOKED | 转私后旧票据停止兑换（403/404/410 + private,no-store，不出旧字节） / status=403 code=download_disabled cc=private, no-store |
| MATRIX | PASS | F-TICKET-V2-REVOKED | 转私后旧票据停止兑换（403/404/410 + private,no-store，不出旧字节） / status=403 code=download_disabled cc=private, no-store |
| MATRIX | NOTE | F-WITHIN-TTL-WINDOW | 转私后 TTL 内共享缓存仍可能给旧 200（cache=HIT）；这是已声明的有限窗口 / 转私后 TTL 内共享缓存仍可能给旧 200（cache=HIT）；这是已声明的有限窗口 |
| MATRIX | NOTE | WINDOW-PRIVATE | 治理拒绝后旧缓存窗口上限 60s；实测距上次预热剩余 60.0s（缓存可能继续提供旧 200，边界见 summary.md） / 治理拒绝后旧缓存窗口上限 60s；实测距上次预热剩余 60.0s（缓存可能继续提供旧 200，边界见 summary.md） |
| MATRIX | PASS | F-PRIVATE-DIST-POST-TTL-404 | TTL 到期后共享缓存 404，无旧字节/公共缓存头/stale / status=404 cache=EXPIRED cc=private, no-store |
| MATRIX | PASS | F-PRIVATE-REG-PACKUMENT-POST-TTL-404 | TTL 到期后共享缓存 404，无旧字节/公共缓存头/stale / status=404 cache=EXPIRED cc=private, no-store |
| MATRIX | PASS | F-PRIVATE-REG-MANIFEST-POST-TTL-404 | TTL 到期后共享缓存 404，无旧字节/公共缓存头/stale / status=404 cache=EXPIRED cc=private, no-store |
| MATRIX | PASS | F-PRIVATE-REG-DIST-POST-TTL-404 | TTL 到期后共享缓存 404，无旧字节/公共缓存头/stale / status=404 cache=EXPIRED cc=private, no-store |
| MATRIX | PASS | F-PRIVATE-REG-FILE-POST-TTL-404 | TTL 到期后共享缓存 404，无旧字节/公共缓存头/stale / status=404 cache=EXPIRED cc=private, no-store |
| MATRIX | PASS | F-PRIVATE-WORKS-FILE-POST-TTL-404 | TTL 到期后共享缓存 404，无旧字节/公共缓存头/stale / status=404 cache=EXPIRED cc=private, no-store |
| MATRIX | PASS | F-REPUBLIC-PATCH | HTTP 200 / HTTP 200 |
| MATRIX | PASS | F-REPUBLIC-DIST-200 | 复公开后 dist 200 + public60 + 原字节 / status=200 cache=EXPIRED sha=10a478c8c25a2a03 |
| MATRIX | PASS | F-REPUBLIC-PACKUMENT-200 | 复公开后 packument 200 public30 / status=200 |
| MATRIX | PASS | G-RIDGE-ALLOW-FALSE | HTTP 200 / HTTP 200 |
| MATRIX | PASS | G-PREVIEW-WITH-DOWNLOAD-OFF-200 | 关下载后预览仍合法（200，仅关下载≠关预览） / status=200 body=1038 |
| MATRIX | PASS | G-DOWNLOAD-OFF-DIST-403 | 同一作品下载字节 403 download_disabled / status=403 code=download_disabled |
| MATRIX | PASS | G-DOWNLOAD-OFF-TICKET-403 | 旧下载票据 403 / status=403 code=download_disabled |
| MATRIX | PASS | G-RIDGE-PRIVATE | HTTP 200 / HTTP 200 |
| MATRIX | PASS | G-PREVIEW-PRIVATE-STOPS | 转私后旧预览票据 404 + private,no-store（停止兑换） / status=404 cc=private, no-store |
| MATRIX | PASS | G-PREVIEW-DIRECT-STOPS | 预览 origin 直连同样 404（非仅 TLS 层拦截） / status=404 |
| MATRIX | PASS | G-RIDGE-REPUBLIC | HTTP 200 / HTTP 200 |
| MATRIX | PASS | G-PREVIEW-NEW-TICKET | 复公开后新预览票据 200 / status=200 |
| MATRIX | PASS | G-RIDGE-ALLOW-TRUE | HTTP 200 / HTTP 200 |
| MATRIX | PASS | G-RIDGE-WITHDRAW | HTTP 200 / HTTP 200 |
| MATRIX | PASS | G-PREVIEW-WITHDRAW-STOPS | 撤回版本后旧预览票据 404（能力 URL 停止兑换） / status=404 cc=private, no-store |
| MATRIX | PASS | G-WITHDRAWN-MANIFEST-404 | 撤回版本 manifest 404 / status=404 code=version_not_found |
| MATRIX | PASS | G-LATEST-TAG-MOVED | 撤回 latest 版本后标签指向 1.3.0 / status=200 version=1.3.0 |
| MATRIX | PASS | G-OTHER-VERSION-PREVIEW-200 | 撤回单版不影响同作品其他版本预览（1.3.0 200） / status=200 |
| MATRIX | PASS | G-PREVIEW-NEVER-CACHED | 预览路由共享缓存 off（任何状态都不产生 HIT） / cache-after-private=off cache-new=off |
| MATRIX | PASS | H-TAKEDOWN-ADMIN | HTTP 200 / HTTP 200 |
| MATRIX | PASS | H-ORIGIN-DIST-410 | 下架后 origin 410 + private,no-store（无旧字节） / status=410 cc=private, no-store code=work_taken_down |
| MATRIX | PASS | H-ORIGIN-PACKUMENT-410 | 下架后 origin 410 + private,no-store（无旧字节） / status=410 cc=private, no-store code=work_taken_down |
| MATRIX | PASS | H-ORIGIN-MANIFEST-410 | 下架后 origin 410 + private,no-store（无旧字节） / status=410 cc=private, no-store code=work_taken_down |
| MATRIX | PASS | H-ORIGIN-REG-DIST-410 | 下架后 origin 410 + private,no-store（无旧字节） / status=410 cc=private, no-store code=work_taken_down |
| MATRIX | PASS | H-ORIGIN-REG-FILE-410 | 下架后 origin 410 + private,no-store（无旧字节） / status=410 cc=private, no-store code=work_taken_down |
| MATRIX | PASS | H-ORIGIN-INM-NOT-304 | 旧 ETag 条件请求下架后 410（不得 304） / status=410 |
| MATRIX | PASS | H-TICKET-410 | 下架撤销票据，旧票据兑换 410 / status=410 code=work_taken_down |
| MATRIX | NOTE | WINDOW-TAKEDOWN | 治理拒绝后旧缓存窗口上限 60s；实测距上次预热剩余 60.0s（缓存可能继续提供旧 200，边界见 summary.md） / 治理拒绝后旧缓存窗口上限 60s；实测距上次预热剩余 60.0s（缓存可能继续提供旧 200，边界见 summary.md） |
| MATRIX | PASS | H-POST-TTL-DIST-410 | TTL 到期后共享缓存 410，无旧字节/公共缓存头/stale / status=410 cache=EXPIRED cc=private, no-store |
| MATRIX | PASS | H-POST-TTL-PACKUMENT-410 | TTL 到期后共享缓存 410，无旧字节/公共缓存头/stale / status=410 cache=EXPIRED cc=private, no-store |
| MATRIX | PASS | H-POST-TTL-MANIFEST-410 | TTL 到期后共享缓存 410，无旧字节/公共缓存头/stale / status=410 cache=EXPIRED cc=private, no-store |
| MATRIX | PASS | H-POST-TTL-REG-DIST-410 | TTL 到期后共享缓存 410，无旧字节/公共缓存头/stale / status=410 cache=EXPIRED cc=private, no-store |
| MATRIX | PASS | H-POST-TTL-REG-FILE-410 | TTL 到期后共享缓存 410，无旧字节/公共缓存头/stale / status=410 cache=EXPIRED cc=private, no-store |
| MATRIX | PASS | H-RESTORE-ADMIN | HTTP 200 / HTTP 200 |
| MATRIX | PASS | H-RESTORE-ORIGIN-200 | 恢复后 origin 200 + 原字节 / status=200 sha=e3ca1bed031fee90 |
| MATRIX | PASS | H-RESTORE-CACHE-200 | 恢复后 TLS 缓存入口 200 + public60 + 原字节 / status=200 cache=EXPIRED sha=e3ca1bed031fee90 |
| MATRIX | PASS | H-RESTORE-PACKUMENT-200 | 恢复后 packument 200 public30 / status=200 cache=EXPIRED |
| MATRIX | PASS | I-ALIAS-PKG-308 | 308 到 canonical slug（Location 含 no-version-renamed） / status=308 location=/api/packages/linjian/no-version-renamed |
| MATRIX | PASS | I-ALIAS-PKG-308-POLICY | 别名 308 必须 private, no-store（不得公共缓存） / cache=off cc=private, no-store |
| MATRIX | PASS | I-ALIAS-PKG-308-NOT-CACHED | 别名 308 不得命中共享缓存 / cache=off |
| MATRIX | PASS | I-ALIAS-PKG-DIST-308 | 308 到 canonical slug（Location 含 no-version-renamed） / status=308 location=/api/packages/linjian/no-version-renamed/1.0.0/dist |
| MATRIX | PASS | I-ALIAS-PKG-DIST-308-POLICY | 别名 308 必须 private, no-store（不得公共缓存） / cache=MISS cc=private, no-store |
| MATRIX | PASS | I-ALIAS-PKG-DIST-308-NOT-CACHED | 别名 308 不得命中共享缓存 / cache=MISS |
| MATRIX | PASS | I-ALIAS-REG-308 | 308 到 canonical slug（Location 含 no-version-renamed） / status=308 location=/api/registry/packages/linjian/no-version-renamed |
| MATRIX | PASS | I-ALIAS-REG-308-POLICY | 别名 308 必须 private, no-store（不得公共缓存） / cache=MISS cc=private, no-store |
| MATRIX | PASS | I-ALIAS-REG-308-NOT-CACHED | 别名 308 不得命中共享缓存 / cache=MISS |
| MATRIX | PASS | I-ALIAS-REPEAT-POLICY | 重复别名请求仍 308 + private,no-store + 不命中共享缓存 / status=308 cache=MISS cc=private, no-store |
| MATRIX | PASS | I-ALIAS-TARGET-READABLE | 别名目标可解析（200/404 均按当前策略，无旧字节） / status=404 code=not_found |
| MATRIX | PASS | I-TAG-PRERELEASE-NO-STABLE | 仅预发布作品 latest 标签 404（no_stable_version） / status=404 code=no_stable_version |
| MATRIX | PASS | I-TAG-PRERELEASE-RESOLVE-404 | 包解析 latest 仅预发布 404 / status=404 code=no_stable_version |
| MATRIX | PASS | I-LATEST-RESOLVE | 公开作品 latest 解析到 1.2.0 / status=200 version=1.2.0 |
| MATRIX | PASS | J-BUCKET-ANON-GET-403 | 匿名对象桶直读被拒（401/403）且不返回对象字节 / status=403 body=<?xml version="1.0" encoding="UTF-8"?><Error><Code>AccessDenied</Code><Message>A |
| MATRIX | PASS | J-BUCKET-ANON-MANIFEST-403 | 匿名对象桶直读被拒（401/403）且不返回对象字节 / status=403 body=<?xml version="1.0" encoding="UTF-8"?><Error><Code>AccessDenied</Code><Message>A |
| MATRIX | PASS | J-BUCKET-ANON-LIST-403 | 匿名对象桶直读被拒（401/403）且不返回对象字节 / status=403 body=<?xml version="1.0" encoding="UTF-8"?><Error><Code>AccessDenied</Code><Message>A |
| MATRIX | PASS | J-BUCKET-ANON-HEAD-403 | 匿名 HEAD 对象桶被拒 / status=403 |
| MATRIX | PASS | J-BUCKET-SIGNED-OK | 签名读取对象成功（对照：桶私有而非对象缺失） / sha=10a478c8c25a2a03 size=395 |
| MATRIX | PASS | J-CORRUPT-PKG-DIST-500 | 损坏对象 package dist 500（不返回旧/坏字节） / status=500 body=77 |
| MATRIX | PASS | J-CORRUPT-PKG-DIST-CC | 损坏对象 500 响应必须 private,no-store（不得公共缓存） / cc=private, no-store |
| MATRIX | PASS | J-CORRUPT-PKG-DIST-NOT-CACHED | 500 错误响应不得进入共享缓存 / cache=MISS |
| MATRIX | PASS | J-CORRUPT-REG-DIST-500 | 损坏对象 Registry dist 500 + private,no-store（不返回旧/坏字节） / status=500 cc=private, no-store |
| MATRIX | PASS | J-CORRUPT-REG-DIST-NOT-CACHED | Registry 500 不进入共享缓存 / cache=MISS |
| MATRIX | PASS | J-CORRUPT-INM-NOT-304 | 损坏对象条件请求 500（不得 304） / status=500 |
| MATRIX | PASS | J-CORRUPT-RESTORED-ORIGIN-200 | 恢复对象后 origin 200 + 原字节 / status=200 sha=a24fd92f1d0c3b18 |
| MATRIX | PASS | J-CORRUPT-RESTORED-BYPASS-200 | 恢复后 BYPASS 请求取到 200 + 原字节 / status=200 cache=BYPASS |
| MATRIX | PASS | J-CORRUPT-RESTORED-CACHE | 恢复后匿名共享缓存不得继续返回旧 500（200 + 原字节） / status=200 cache=MISS |
| MATRIX | PASS | J-CORRUPT-REG-FILE-500 | 损坏文件对象 Registry 文件 500 + private,no-store / status=500 cc=private, no-store |
| MATRIX | PASS | J-CORRUPT-WORKS-FILE-500 | 损坏文件对象 works 文件正文应 500 + private,no-store / status=500 cc=private, no-store |
| MATRIX | PASS | J-CORRUPT-WORKS-FILE-CC | works 文件对象错误响应不得带公共缓存头 / cc=private, no-store |
| MATRIX | PASS | J-CORRUPT-WORKS-FILE-NOT-CACHED | works 文件对象错误响应不得进入共享缓存（重复请求不 HIT） / cache=MISS |
| MATRIX | PASS | J-CORRUPT-FILE-RESTORED-200 | 恢复文件对象后 Registry 文件 200 + 原字节 / status=200 sha=bd582052c8f15cda |
| MATRIX | PASS | J-CORRUPT-WORKS-FILE-RESTORED-BYPASS | 恢复后 BYPASS 请求 works 文件正文 200 / status=200 |
| MATRIX | PASS | J-CORRUPT-WORKS-FILE-RESTORED-CACHE | 恢复后匿名共享缓存不得继续返回旧错误（200） / status=200 cache=MISS |
| MATRIX | PASS | J-DENY-PATCH | HTTP 200 / HTTP 200 |
| MATRIX | PASS | J-DENY-BEFORE-MISSING-OBJECT-403 | 关下载时即使对象缺失也返回 403 download_disabled（策略先于对象读取） / status=403 code=download_disabled cc=private, no-store |
| MATRIX | NOTE | J-DENY-BEFORE-MISSING-CACHE-WINDOW | 同一路径此前已缓存的公开 200 在 TTL 内仍可能返回（status=200 cache=HIT），属共享缓存有限窗口；origin 已按当前策略拒绝 / 同一路径此前已缓存的公开 200 在 TTL 内仍可能返回（status=200 cache=HIT），属共享缓存有限窗口；origin 已按当前策略拒绝 |
| MATRIX | PASS | J-DENY-RESTORE | HTTP 200 / HTTP 200 |
| MATRIX | PASS | K-WARM-CACHE | 故障前预热共享缓存（dist HIT、manifest 200） / dist=200/HIT manifest=200 |
| MATRIX | PASS | K-ORIGIN-DOWN | origin 直连不可达且 ctl status=stopped / status=0 ctl=stopped err=TimeoutError: timed out |
| MATRIX | FAIL | K-FRESH-CACHE-DURING-OUTAGE | TTL 内新鲜缓存可继续服务已确认公开字节（HIT，有限窗口） / status=502 cache=EXPIRED sha=61b30d408583991f |
| MATRIX | FAIL | K-FRESH-INM-304 | TTL 内条件请求可由新鲜缓存返回 304 / status=502 cache=EXPIRED |
| MATRIX | NOTE | WINDOW-ORIGIN-DOWN | 治理拒绝后旧缓存窗口上限 60s；实测距上次预热剩余 0.0s（缓存可能继续提供旧 200，边界见 summary.md） / 治理拒绝后旧缓存窗口上限 60s；实测距上次预热剩余 0.0s（缓存可能继续提供旧 200，边界见 summary.md） |
| MATRIX | PASS | K-POST-TTL-DIST-502 | TTL 到期且源站不可达 → 5xx，无 stale/旧字节回退 / status=502 cache=EXPIRED stale=- body=150 |
| MATRIX | PASS | K-POST-TTL-MANIFEST-502 | TTL 到期且源站不可达 → 5xx，无 stale/旧字节回退 / status=502 cache=EXPIRED stale=- body=150 |
| MATRIX | PASS | K-NO-STALE-FALLBACK | 源站不可达期间绝不回退旧 200 / status=502 |
| MATRIX | PASS | K-ORIGIN-RESTART | origin 恢复后 healthz=200 / status=200 |
| MATRIX | PASS | K-RECOVERED-DIST-200 | 恢复后重新取得权威精确版 200 + 原字节，且可再次缓存 / status=200 cache=EXPIRED->HIT sha=10a478c8c25a2a03 |
| MATRIX | NOTE | K-UPSTREAM-FAIL-WINDOW | nginx upstream 默认 max_fails=1/fail_timeout=10s：源站不可达被判定失败后，即使源站恢复，边缘也可能在 ≤10s 内继续返回 502；矩阵在窗口内重试并等待权威 200，不把该窗口误记为永久失败。 / nginx upstream 默认 max_fails=1/fail_timeout=10s：源站不可达被判定失败后，即使源站恢复，边缘也可能在 ≤10s 内继续返回 502；矩阵在窗口内重试并等待权威 200，不把该窗口误记为永久失败。 |
| MATRIX | PASS | K-DENIAL-PERSISTS-RIDGE | 恢复后已撤回版本仍 404（不因源站重启复活） / status=404 code=version_not_found |
| MATRIX | PASS | K-DENIAL-PERSISTS-TAKEDOWN | 下架作品恢复后仍 410 / status=410 |
| MATRIX | PASS | K-DENIAL-PERSISTS-PRIVATE | 私有作品恢复后仍 404 / status=404 |
| MATRIX | PASS | L-CONFIG-CACHE-ZONE | 实际配置含 proxy_cache_path/keys_zone=yaji_public / present=True |
| MATRIX | PASS | L-CONFIG-KEY-ANON-URL | 缓存键只用匿名 URL（method+host+uri，无 Cookie/Authorization/转发头） / proxy_cache_key "$request_method$host$request_uri"; |
| MATRIX | PASS | L-CONFIG-KEY-NO-IDENTITY | 缓存键不含任何身份/请求头变量 / proxy_cache_key "$request_method$host$request_uri"; |
| MATRIX | PASS | L-CONFIG-NO-IGNORE-HEADERS | 未配置 proxy_ignore_headers（origin private/no-store/Set-Cookie/Vary 原样生效） / present=False |
| MATRIX | PASS | L-CONFIG-TICKET-CACHE-OFF | 下载票据兑换 location 显式 proxy_cache off / blockFound=True |
| MATRIX | PASS | L-CONFIG-PREVIEW-CACHE-OFF | 预览 capability location 显式 proxy_cache off / blockFound=True |
| MATRIX | NOTE | L-CACHE-STATUS-SERIES | 观察到的 X-Yaji-Cache 状态分布：{"-": 44, "BYPASS": 5, "EXPIRED": 36, "HIT": 22, "MISS": 60, "REVALIDATED": 3, "off": 65} / 观察到的 X-Yaji-Cache 状态分布：{"-": 44, "BYPASS": 5, "EXPIRED": 36, "HIT": 22, "MISS": 60, "REVALIDATED": 3, "off": 65} |
| MATRIX | NOTE | L-AGE-HEADER-ABSENT | nginx 共享缓存命中响应未新增 Age 头（sent_http_age 为空）；缓存年龄由 origin max-age 与验证器/304、edge access log 的 cache= 状态度量。边界：服务器不提供精确 Age，TTL 窗口按 max-age 计算。 / nginx 共享缓存命中响应未新增 Age 头（sent_http_age 为空）；缓存年龄由 origin max-age 与验证器/304、edge access log 的 cache= 状态度量。边界：服务器不提供精确 Age，TTL 窗口按 max-age 计算。 |
| MATRIX | PASS | L-EDGE-ACCESS-LOG | edge access log 记录 cache=/upstream= 状态 / lines=223 |
| MATRIX | NOTE | L-CACHE-ENTRY-COUNT | edge 缓存卷文件计数=0（ok） / edge 缓存卷文件计数=0（ok） |

## 缓存 / 时间语义与边界

- 共享缓存：edge nginx `proxy_cache_path /var/cache/nginx/ar4 ... keys_zone=yaji_public`；缓存键 `$request_method$host$request_uri`（仅匿名 URL）；带 Cookie/Authorization 的请求 BYPASS 且不落盘；票据/预览/上传/OAuth/MCP 路由 `proxy_cache off`。
- TTL：包 dist 与分发字节 origin `public, max-age=60, must-revalidate`；Registry/匿名元数据 `public, max-age=30, must-revalidate`。`proxy_cache_revalidate on`：到期用 If-None-Match 回源重验；未启用 `proxy_cache_use_stale`，源站明确拒绝/不可达时不回退旧字节。
- 旧缓存窗口：治理拒绝前的已缓存 200 在 TTL 内仍可能被共享缓存返回（WINDOW-* 行实测剩余秒数），到期后必须回源并按当前策略拒绝（D/F/H 阶段断言）；nginx 不为缓存响应补 Age 头，窗口按 origin max-age 度量。
- 预览：独立 origin（`YAJI_PREVIEW_BASE_URL` 指向 TLS 预览主机），capability 响应 `private, no-store`、共享缓存 off；仅关下载不影响预览，转私/撤回后旧预览票据停止兑换（G 阶段）。
- 匿名对象桶：RustFS 私有 bucket，匿名 GET/HEAD/List 均拒绝；合成对象损坏只用于隔离 bucket，恢复后逐字节核对（J 阶段）。

## FAIL 明细

- PRE MATRIX：矩阵存在 FAIL（rc=1，见 checks.tsv）
- MATRIX K-FRESH-CACHE-DURING-OUTAGE：TTL 内新鲜缓存可继续服务已确认公开字节（HIT，有限窗口） | status=502 cache=EXPIRED sha=61b30d408583991f
- MATRIX K-FRESH-INM-304：TTL 内条件请求可由新鲜缓存返回 304 | status=502 cache=EXPIRED

## 清理与残留

```
 Container yaji-ar4-cache-0b1413c8-edge-1 Stopping 
 Container yaji-ar4-cache-0b1413c8-edge-1 Stopped 
 Container yaji-ar4-cache-0b1413c8-edge-1 Removing 
 Container yaji-ar4-cache-0b1413c8-edge-1 Removed 
 Container yaji-ar4-cache-0b1413c8-frontend-1 Stopping 
 Container yaji-ar4-cache-0b1413c8-frontend-1 Stopped 
 Container yaji-ar4-cache-0b1413c8-frontend-1 Removing 
 Container yaji-ar4-cache-0b1413c8-frontend-1 Removed 
 Volume yaji-ar4-cache-0b1413c8_cacheremain Removing 
 Network yaji-ar4-cache-0b1413c8_cache Removing 
 Volume yaji-ar4-cache-0b1413c8_cacheremain Removed 
 Network yaji-ar4-cache-0b1413c8_cache Removed 
yaji-ar4-cache-0b1413c8-s3proxy
==> 清理 TLS edge 与发行包 project yaji-gapkg-af7a1273
CLEANUP_RESULT=PASS
compose/stack cleanup failures=0
residual containers/volumes/networks/ports=0
isolated project=yaji-ar4-cache-0b1413c8
```

