# 镜像清单

| 角色 | 镜像 | digest | 架构 |
|---|---|---|---|
| 雅集后端 | yaji-app:0.1.0-intranet-batch2 | sha256:4111dfb22205962346d3cb53e8f0a72e7af772555814b8075bce1f747f018f39 | linux/arm64 |
| 雅集前端 | yaji-frontend:0.1.0-intranet-batch2 | sha256:9ab397698795cfc4c4a5cc297f5b2d6a2668d94dd332dd98ae9a1fc0155249ff | linux/arm64 |
| PostgreSQL | postgres:16-alpine | postgres@sha256:f4610795587492cd4fb887c2dc3de301b813278bb6f616992061141b5f15ac36 | linux/arm64 |
| RustFS | rustfs/rustfs:1.0.7 | rustfs/rustfs@sha256:69bd3c4d8d79b74723bfd68c9fbd9085155d4d4b44a5a136d87502f3075cc68c | linux/arm64 |

构建基础镜像（仅构建端使用，不随包分发）：

- Go：`golang:1.27-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280`
- 后端运行：`alpine:3.22@sha256:49340b346798875b5592e5d420241f2f9cfba5f47e62ebb1446a1b34734e898f`
- Node：`node:24-alpine@sha256:116b800c3754b440ee0aa3ed2f20f5bf3d99a554bfd9adeea09ea8017f6e85f5`
- nginx：`nginx:alpine@sha256:785835ea65db4bba6f021acc0f3be91b0fef76a53fe41f8588c6698d2aed0606`

构建时间（UTC）：2026-11-30T02:42:25Z
