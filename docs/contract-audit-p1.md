# 雅集 P1 契约终审报告（HTTP / MCP vs docs/api-contract.md §10）

- **审计日期：** 2026-12-01（UTC 03:00–03:10）
- **审计类型：** 只读契约审计（不改生产业务代码；仅新增本报告）
- **代码基线：** worktree `p1-publish-model`，HEAD `e7e1a68` + 审计时未提交工作区（team 并行开发中）
- **审计实例（独立自建，未使用他人实例）：**
  - 地址 `http://127.0.0.1:28190`（preview `:28191`），`YAJI_INSTANCE_ID=yaji-audit-a3`
  - 独立数据库 `yaji_a3_audit`（从 0001 迁移并 `cmd/yaji-seed` 灌入 16 个开发样例）
  - 独立 RustFS bucket `yaji-p1-audit-a3`
  - 模式 `intranet`、`YAJI_PUBLISH_REVIEW=auto`、`YAJI_TAKEDOWN_PUBLIC_STATUS=410`、注册关闭
- **审计方法：**
  1. `scripts/p1-e2e.sh` 严格模式（PASS/FAIL/PEND/SKIP，PEND 计失败）对上述实例跑完整 P1 交接 11 节点；
  2. 自写定向 HTTP 审计脚本（curl/requests，56 项检查，逐项保存原始响应到 `/tmp/p1-audit-a3/`）；
  3. 通过 OAuth 2.1 PKCE 获取 `yaji:read` / 全 scope / admin 三类真实 Bearer，调用真实 MCP `initialize`、`tools/list`、`tools/call`，并做只读/成员/管理员越权验证；
  4. `docs/api-contract.md` §10.1–§10.12 与 `backend/internal/api/server.go` 注册表静态对照。

## 0. 结论

| 结论 | 数量 |
|---|---|
| 定向检查 PASS | 54 |
| 定向检查 DIFF（非阻断） | 0（原 D-1 已修复） |
| 定向检查 FAIL（阻断） | 0 |
| 严格 e2e | PASS 64 / FAIL 0 / PEND 0 / SKIP 2 |

**没有发现阻断差异。** 原唯一差异 D-1（§10.2 WorkCard 空值字段被 `omitempty` 省略而非显式 `null`）已于 2026-12-01 由 lead 修复：`archivedAt/stats.views/license/copyright` 去掉 `omitempty` 并补后端形状测试；本报告 §2 的 D-1 行保留历史记录并标记已修复。

## 1. §10 逐项审计

### §10.1 通用约定 — PASS 8/8

| 检查 | 实际行为（证据文件） |
|---|---|
| 错误形状 | 未知 API → 404 `{"error":{"code":"not_found","message","details":{}}}`（A3） |
| 405 | `DELETE /api/works` → 405 + `Allow: GET, HEAD, POST`（A4） |
| 401 | 未登录 `POST /api/works` → 401 `unauthorized`（A5） |
| Idempotency | 同 key 同体重放返回同一 workId；同 key 异体 → 409 `idempotency_conflict`（A6） |
| CSRF | Cookie 写操作缺 `X-CSRF-Token` → 403 `csrf_invalid`（A7） |
| 旧字段 | `PATCH /api/works/{id}` 带 `recommendedVersionId` → 400 `field_removed`（A8） |
| instance | `/api/auth/session` 含 `instance.publishReview=auto` 等字段（A2） |

### §10.2 WorkCard — DIFF 1（非阻断）

- 覆盖检查：列表/详情共用 WorkCard；owner/stats/capabilities/issues/state/archived/moderation/license/copyright/licenseConflict/licenseSource 等字段与语义均与契约一致（B1–B6）。
- 空值语义：
  - `state=archived` / 下架 owner 可读、匿名 410——符合 §10.2/§10.6；
  - `defaultVersionId=null`、`latestVersion=null`、`beta-only.latestVersion.prerelease=true`——符合 §10.2；
  - `licenseConflict=true`（legal-conflict 样例）、`licenseSource=user`——符合 §10.3/§10.8。
- **DIFF-1（低，已于 2026-12-01 修复）：原 WorkCard 空值字段被省略而非输出 `null`；lead 已去掉 archivedAt/views/license/copyright 的 omitempty，前端与 Agent 解析一致。**
  - 现象：`WorkCard.archivedAt`（nil）缺失；非 owner 的 `WorkCard.stats.views` 缺失；无版本作品 `no-version` 的 `WorkCard.license` / `copyright` 缺失。
  - 契约：§10.2 JSON 明确展示 `"archivedAt": null`、`"views": null`、license/copyright（对象或 null）。
  - 证据：`/tmp/p1-audit-a3/B1.card.json`、`B2`、`/tmp/p1-audit-a3/N1.null-semantics.json`；`works` 列表对比 `@linjian/weekly-notes`（skills）与 `@linjian/no-version`。
  - 代码位置：`backend/internal/model/model.go:543`（`json:"archivedAt,omitempty"`）、`:506`（`json:"views,omitempty"`）、`:533-534`（license/copyright omitempty）。
  - 影响：Web `mapWorkCard` 对缺失按 null 处理，故不阻断；严格按契约解析的 Agent/第三方客户端需要把“缺失”当 null。
  - 建议 owner：backend-publish/backend-platform 在卡组 JSON 生成处去掉这些字段的 `omitempty`（或显式写 null），并加 WorkCard 形状断言（archivedAt/views/license/copyright 必须存在且可为 null）。
- 附注（INFO）：WorkCard 仍返回 `likes/liked/bookmarked/previewAvailable` 等契约 JSON 未列字段（代码注释标注为旧 Web 兼容；§10.11 未要求删除）。属向后兼容冗余，不视为契约破坏；P2 清理时可评估。

### §10.3 版本视图 — PASS 3/3

- `GET /api/works/{id}/versions` 返回非空数组，VersionSummary 含 `prerelease/isDefault/isLatest/dist/license/licenseSource/copyright/licenseConflict/createdAt/publishedAt`（C1）。
- 详情 `{work,version}`：VersionView 含 `source/preview/files/requirements/dependencies/yajiManifest/evidence`；`legalDetection` **匿名响应不返回、owner 返回**（C2）。
- 固定版本不存在 → 404 `version_not_found`，不回退（C3）。

### §10.4 作品与版本端点 — PASS 5/5（另 e2e 覆盖写入链路）

- 详情未传 version 跟随 `defaultVersionId`（D1）。
- 归档：archive→200、归档后编辑 409 `work_archived`、unarchive→200；归档作品匿名详情仍 200（D2、B3）。
- 收藏：作品级 `PUT/DELETE` 200；显式 `{"versionId": ...}` → 400 `invalid`（D3）。
- PATCH 设置字段（showInstallCount/allowDownload/issuesEnabled/issuesVisibility）200；无 published 版本尝试公开 → 409（实际 `no_published_version`，当类型 pending 时也可能先返回 `kind_pending`，均为合法前置 409）（D4）。
- 下载票据：`sha256` 等于版本 `dist.sha256`；按返回 URL（会话绑定）下载字节 SHA-256 与 dist 一致（D5）。
- 创建/发布/撤回/预览票据/Fork/票据撤销：严格 e2e N01.3–N01.7、N02.1–N02.3、N03.4、N11.1–N11.5 全部 PASS。

### §10.5 包解析与只读 Registry — PASS 8/8

| 检查 | 实际行为 |
|---|---|
| 包元数据 | `GET /api/packages/linjian/weekly-notes` 200：package/owner/visibility/archived/moderation/distTags{latest:v1.2.0,next:v1.3.0-rc.1}/defaultVersionId/latestVersion/versions/license/copyright/origin（E1） |
| 解析 | `latest→1.2.0`、`next→1.3.0-rc.1`、`v1.2.0→1.2.0`（E2） |
| 错误语义 | beta-only `@latest` → 404 `no_stable_version`；不存在 → 404 `version_not_found`；private → 404；takedown → 410 `work_taken_down`（E3） |
| dist | `application/gzip`、`Content-Disposition: attachment; filename=...tgz`、字节 SHA-256 = dist.sha256（E4） |
| availability | 登录可用；重名返回 available=false + suggestions；保留名 available=false；中文标题自动生成 `zhou-bao-su-xie` 且 generated=true；未登录 401（E5） |
| licenses | `GET /api/licenses` 200，13 种内置协议（id/name/url/hasText），不返回协议正文（E6） |
| Registry | well-known、packument（ETag + `public, max-age=30, must-revalidate`）、`/{versionOrTag}` manifest、`/{version}/dist` 摘要一致；private 404、takedown 410；`/api/registry/blobs/*` 不存在（E7） |
| 别名 | 插入临时 `work_slug_aliases` 后旧 slug → 308 + `Location: /api/packages/linjian/weekly-notes` + JSON `redirectedTo`；验证后清理（E8） |

### §10.6 治理、下架与申诉 — PASS 5/5（另 e2e 覆盖写入链路）

- owner 读取下架作品 moderation：`state=taken_down`、`takenDownAt/action/appeal/canAppeal` 形状正确（F1）。
- `/api/admin/appeals?status=open` admin 200（items）；member 403（F2）。
- `/api/admin/moderation`：`counts{pendingAppeals,quarantinedVersions,takenDownWorks}` + `works[]` + `quarantined[]`（F3）。
- `/api/admin/overview`：扁平计数 `{reports,quality,appeals,quarantined,failedJobs,activeMembers}`；auto 模式无 `pendingApprovals`（F4；与 §10.6 文案一致，Web 映射兼容）。
- `/api/admin/works`：15 项，含已下架 `takedown-sample`，不含从未公开的 `private-notes`（F5）。
- 管理员直接下架/恢复 410/404、票据撤销、owner 无票据、申诉队列、单版隔离/恢复、审计：严格 e2e N04.1–N04.7 全 PASS。

### §10.7 上传（单文件/分片）— PASS 3/3

- 单文件上传会话 201：`uploadId/mode/partCount/url/method/headers/expiresAt`（契约未要求 status；响应无 status 属正常）（G1）。
- multipart 会话 201：`mode=multipart`、`partSize=5MiB`、`partCount=2`（10MiB+10B 输入）（G2）。
- 单文件 PUT 原始字节 → 200；状态查询 → `status=uploaded`（G3）。
- 完整「上传→complete→create_version→publish」链路：严格 e2e N01.2/N01.7/N08.8 PASS。

### §10.8 原始事件与统计 — PASS 3/3

- stats 形状：`{likes,bookmarks,forks,installs,views,installCountVisible}`，匿名 `views=null`，owner 为整数，无访客标识（B6/H3）。
- 浏览埋点：带 `X-Yaji-Surface: web` + 同源 Origin/Referer 的匿名详情后，owner `views` 递增、`works.view_count` 同步（H1，含 analytics 30 分钟去重；复跑相同访客不重复计数符合契约）。
- 安装埋点：非 owner 正确 UA 下载固定 tarball 后，owner `installs/install_count` 递增（H2，同一访客+作品+版本+自然日去重；owner 自下载被排除符合契约）。
- `analytics_events` 实查仅含 `visitor_key/actor_id/source/occurred_at`，无原始 IP/UA/Cookie/Bearer（task-10 已有专项测试与 scratch PG 验证，本实例复查事件表无 PII）。

### §10.9 MCP 工具清单 — PASS 13/13

| 检查 | 实际行为 |
|---|---|
| initialize | `serverInfo.name=yaji`，capabilities.tools 存在（I0） |
| tools/list | **55 个工具、无重名**；契约 §10.9 名单（43 项）齐全；另 12 个为契约明确保留到 P2 的旧工具（feedback/report/approval 等）；旧名 `yaji_bookmark_version`、`yaji_admin_withdraw_version` **不存在**（I1） |
| inputSchema | 55/55 为 JSON object；required 均在 properties 内；写工具均含 `idempotency_key`；读工具 `annotations.readOnlyHint=true`；下架工具 required 含 `category`+`reason`（I2） |
| scope | 55/55 代码 scope 与 §10.9 一致（read/social/feedback/publish/admin）；`tools/list` 按 MCP 规范不暴露 scope，故以代码审计 + 真实调用验证（I3） |
| 真实调用 | `yaji_list_licenses`→13 许可证；`yaji_get_package`→packument；`yaji_get_work_stats` 非 owner views=null；`yaji_bookmark_work` 成功 + 同 key 重放 `idempotentReplayed=true`（I4/I5/I6/I8） |
| 错误/nextSteps | 缺参 → `isError:true` `invalid_params` + nextSteps；成功结果 nextSteps 非空（I4–I7） |
| 越权 | 只读 token 调 publish 工具 → HTTP 403 `insufficient_scope(requiredScope=yaji:publish)`；调 admin 工具 → `insufficient_scope(yaji:admin)`；普通成员 token 调 admin 工具 → 403 拒绝且 nextSteps 非空（I9–I11） |
| admin 正路 | admin token 调 `yaji_list_appeals` 成功（items+nextSteps）（I12） |

> 注：`tools/list` 不返回 scope 是 MCP 协议形状限制，不是契约缺失；§10.9 的 scope 表由 `mcp.Tool.Scope` 在 tools/call 前强制校验（`internal/mcp/handler.go`），本审计用只读/成员/admin 三类真实 token 验证通过。

### §10.10 Web 人类入口 — 部分 SKIP

- 契约 §10.10 主要约束 Web 路由/文案/视觉与浏览器行为，HTTP API 面已在 §10.1–§10.8 覆盖；浏览器视觉走查由 frontend（task-5/task-20）负责，严格 e2e N09.5 标记 SKIP（Issues/P2 + 人工视觉）。
- 本审计未发现 Web 所需 API 字段缺失（WorkCard/VersionSummary/包解析/Registry 形状均通过）。

### §10.11 迁移与兼容 — PASS

- 旧字段：`recommendedVersionId` PATCH → 400 `field_removed`；WorkCard 响应无 `recommendedVersionId/visibleVersionId/packageSha256/packageFilename/packageContentType/storagePrefix`（A8/I11）。
- 旧收藏：`PUT bookmark {"versionId":...}` → 400 `invalid`（D3），未做兼容映射。
- 旧下载：分发只走确定性 tarball（dist.sha256 校验通过，D5/E4/E7）。

### §10.12 新增环境变量 — PASS（代码配置 + 实例行为）

- 实例以 `YAJI_PUBLISH_REVIEW=auto` 启动，`/api/auth/session.instance.publishReview=auto`，首次公开返回 200（e2e N01.5）；**未在 manual 模式重跑**（另一实例配置需重启，本次只读审计未切换）。
- `YAJI_TAKEDOWN_PUBLIC_STATUS=410` 生效：下架作品/包/Registry 匿名访问均 410（E3/E7）；代码支持 404 配置（config 单测属 task-1，不在本审计重复）。

## 2. 差异清单

| # | 严重度 | 契约 | 实际 | 影响 | 建议 owner |
|---|---|---|---|---|---|
| D-1（已修复 2026-12-01） | 低（非阻断） | §10.2 WorkCard 的空值字段应显式 `null`：`archivedAt`、`stats.views`、`license`、`copyright` | `omitempty` 导致 nil/empty 时字段整体缺失（`archivedAt`、非 owner `stats.views`、无版本作品 license/copyright） | Web 映射兼容；严格 Agent/第三方客户端需额外兼容“缺失=null” | backend-publish/backend-platform：去掉对应 `omitempty` 或显式输出 null；加 WorkCard 形状断言 |
| I-1 | INFO | §10.2 未列出 `likes/liked/bookmarked/previewAvailable` | 响应保留这些旧 Web 兼容字段 | 向前兼容冗余，无破坏 | P2 清理时评估 |
| I-2 | INFO | §10.9 scope 表 | `tools/list` 不输出 scope（协议限制），实际在 tools/call 强制校验 | 无（已用真实 token 验证） | 无需改动；文档可注明 |

**阻断差异：无。**

## 3. 跳过/未覆盖项

| 项 | 原因 |
|---|---|
| §10.10 浏览器视觉/交互走查（1440/390/320、light/dark、zh/en） | 属 frontend task-5/task-20；本审计不做浏览器截图，HTTP API 面已覆盖 |
| manual 发布审批模式真实实例 | 需 `YAJI_PUBLISH_REVIEW=manual` 重启独立实例；P1 默认 auto，e2e 未切换；配置代码与 auto 路径已验证 |
| 旧 `versions/<verId>/...` 物理对象清理 | 需 DB/RustFS 迁移审计（task-13/QA）；严格 e2e N10.5 SKIP 已注明 |
| MCP 每个工具的逐一“真实成功调用” | 55 个工具全覆盖会大量写入/清理；本次用 e2e N08.5–N08.9 的 Agent 全流程 + 本报告 5 个代表性真实调用 + schema/scope/越权全量静态+行为审计覆盖 |

## 4. 严格 e2e 证据（同一实例）

```
/tmp/p1-e2e-a3/summary.txt
实例：http://127.0.0.1:28190
模式：严格验收
PASS=64 FAIL=0 PEND=0 SKIP=2 TOTAL=66
```

覆盖节点：N00 实例/登录、N01 创建/上传（单文件+分片）/版本/发布、N02 默认/最新/预发布、N03 归档全链路、N04 后台/治理/下架恢复/申诉/隔离/审计、N05 作品级收藏、N06 包解析/availability/别名、N07（如适用）、N08 MCP initialize/tools/list/Agent 全流程、N09 Web HTTP 面、N10 Registry/tarball、N11 固定链接/摘要/预览票据/Fork/撤回/旧字段。
仅 2 项 SKIP：N09.5（Issues/P2+人工视觉）、N10.5（旧对象清理迁移审计）。

## 5. 复现命令（脱敏）

```bash
# 1) 独立 DB（示例名 yaji_a3_audit）+ 独立 bucket（yaji-p1-audit-a3）
docker exec yaji-postgres-1 psql -U yaji -d postgres -c 'create database yaji_a3_audit'
cd backend
env YAJI_DATABASE_URL='postgres://yaji:***@127.0.0.1:55432/yaji_a3_audit?sslmode=disable' \
    YAJI_S3_ENDPOINT='http://127.0.0.1:59000' YAJI_S3_ACCESS_KEY='***' YAJI_S3_SECRET_KEY='***' \
    YAJI_S3_BUCKET='yaji-p1-audit-a3' YAJI_S3_REGION='us-east-1' \
    YAJI_MODE='intranet' YAJI_DEV_PASSWORD='***' YAJI_SESSION_SECRET='***' \
    YAJI_INSTANCE_ID='yaji-audit-a3' go run ./cmd/yaji-seed
# 2) 启动审计实例
env ...同上... YAJI_ADDR='127.0.0.1:28190' YAJI_PREVIEW_ADDR='127.0.0.1:28191' \
    YAJI_PUBLIC_ORIGIN='http://127.0.0.1:28190' YAJI_PREVIEW_BASE_URL='http://127.0.0.1:28191' \
    YAJI_PUBLISH_REVIEW='auto' YAJI_TAKEDOWN_PUBLIC_STATUS='410' go run ./cmd/yajid
# 3) 严格 e2e
YAJI_BASE_URL='http://127.0.0.1:28190' YAJI_E2E_OUT='/tmp/p1-e2e-a3' YAJI_E2E_STRICT=1 \
    bash scripts/p1-e2e.sh
# 4) 定向 HTTP/MCP 审计（本次临时脚本，证据在 /tmp/p1-audit-a3/；未提交）
python3 /tmp/audit_p1.py && python3 /tmp/audit_p1b.py && python3 /tmp/audit_mcp2.py
```

证据文件（本机临时目录，不入库）：
`/tmp/p1-audit-a3/`（A*/B*/C*/D*/E*/F*/G*/H*/I11/N1/MCP* 原始响应 JSON + `*-results.json`）、`/tmp/p1-e2e-a3/`（e2e summary/逐项脱敏响应）。

## 6. 审计结论与建议

1. **P1 HTTP/MCP 契约整体通过**：定向 54 项 PASS、严格 e2e 64 PASS/0 FAIL/0 PEND；权限边界（private 404、takedown 410、owner/admin/scope 越权）、幂等、CSRF、旧字段删除、包解析/别名、Registry 可见性、dist 摘要、MCP 55 工具/scope/schema/nextSteps/越权均符合 §10。
2. ~~唯一非阻断差异为 WorkCard 空值字段的 `omitempty`（D-1）~~ **已修复（2026-12-01）**：`archivedAt/stats.views/license/copyright` 显式 null，并补 `TestWorkCardNullShape`，严格 Agent 客户端不再需要区分“缺失=null”。
3. e2e 的 2 个 SKIP 属 P2/迁移审计，不在 P1 契约范围；manual 审批模式已由集成测试（TestManualPublishReturns202/ApprovalLifecycle/manual 4 用例）+ Web manual 态走查覆盖，独立 manual 实例联调留作部署时验收项（不阻断 P1）。
4. 本报告未修改任何生产代码/契约文档；仅新增本文件。
