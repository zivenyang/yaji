# 雅集 · 存储布局与镜像代理设计

**状态：** P1/P2 已实现，P4 GA 收口（2026-12-02）冻结 `yaji-registry/v1`、`tgz-v1` 与镜像只读契约；迁移 head 为 0016（P4 只新增 0016；0001–0015 未改写）。**决策：** 内容寻址对象存储 + 确定性 tarball + 只读 Registry API + 只读镜像；P1 先落存储/Registry，镜像服务随后。**P1 实现：** 确定性 tarball/manifest 生成器在 `backend/internal/dist`（排序/mtime/权限/uid-gid/gzip 头归一，中文与超长路径用 GNU 长名扩展且保持确定性；golden hash 测试），blob 布局与只读 Registry 由 backend-platform 落 `internal/storage`/`internal/registry`；镜像服务 P2。**原则：** 原型阶段以架构正确性优先，允许破坏性变更，不背兼容包袱。

## 1. 结论

| 层 | 设计 |
|---|---|
| 元数据 | PostgreSQL：作品、版本、包名、可见性、默认版、takedown、license |
| 内容 | RustFS 私有桶，按 SHA-256 内容寻址，不可变 |
| 分发 | 每个版本生成**确定性 tarball**；对外通过只读 Yaji Registry API |
| 镜像 | 只读代理/同步缓存；不复制数据库、用户、社交、统计 |
| 协议 | Yaji Registry v1（npm 思想，不是 npm 协议、不是 Git/Docker） |

**不采用：** 直接镜像对象桶、复制 PostgreSQL、Git 仓库作为存储、Docker Registry 作为用户协议、按 `owner/slug/version` 组织物理对象。

## 2. 对象布局

```text
blobs/sha256/<aa>/<bb>/<sha256>           # 文件、tarball、图片等所有字节
manifests/sha256/<aa>/<bb>/<sha256>.json  # 版本清单
tmp/uploads/<uploadId>/...                # 分片暂存，完成后清理
```

- 物理 key 不含 owner/slug/version：重命名安全、可去重、可安全镜像、无路径穿越。
- 相同字节只存一份；`blobs` 表记录 `sha256,size,content_type,ref_count,created_at`。
- GC 只删除无引用且超过保留期的对象；治理/法务保留标记豁免。
- 浏览器不直连对象存储；只通过应用/Registry API 读取。

## 3. 确定性 tarball

每个版本对外分发的唯一包是确定性 `.tgz`：

- 文件按路径排序，权限归一（文件 0644、目录 0755），mtime 固定为 epoch，uid/gid 为 0，不带 pax 扩展/用户名。
- gzip 头固定（mtime 0、OS 255、固定压缩级别）。
- 不含符号链接、绝对路径、`..`、宿主文件；入口/文件清单由服务端校验。
- tarball 内容只含版本文件；清单由 Registry 单独返回，避免自引用。
- 同一组文件 + 清单 + 工具版本必然得到同一 `dist_sha256`；工具版本变化需在 manifest 记录 `distFormat`，避免静默变更。

版本清单：

```json
{
  "schema": "yaji/package-manifest/v1",
  "package": "@linjian/weekly-notes",
  "version": "1.2.0",
  "kind": "skill",
  "dist": {"sha256": "sha256:...", "size": 456, "contentType": "application/gzip"},
  "files": [{"path": "SKILL.md", "size": 123, "sha256": "sha256:..."}],
  "license": {"kind": "spdx", "id": "MIT"},
  "copyright": {"holder": "林见", "years": "2020-2026"}
}
```

- `digest` 仍是规范化文件清单摘要；`dist_sha256` 是 tarball 摘要；二者都展示。
- 原上传只作为临时输入，校验/生成 tarball 后不保留原始包；需要审计时另存来源元数据，不存字节副本。
- 下载/安装/镜像都使用 tarball；预览文件从 tarball 解出后按内容寻址存为 blob。

## 4. 元数据

- `work_versions` 新增：`dist_sha256`、`dist_size`、`manifest_sha256`、`dist_format`；移除 `package_sha256`/`package_filename`/`package_content_type`/`storage_prefix`。
- `blobs` 新表；`work_versions` 通过 manifest 引用 blob。
- `works`/`work_versions` 保存包名、版本、类型、可见性、默认/最新、归档/下架、license/copyright；镜像不复制这些表。
- 公开可见性、takedown、归档、撤回是**元数据状态**；tarball 本身不可变，下架通过停止分发实现。

## 5. Registry API（只读公开）

```text
GET /api/registry/.well-known
GET /api/registry/catalog?cursor=&since=
GET /api/registry/packages/{owner}/{slug}
GET /api/registry/packages/{owner}/{slug}/{versionOrTag}
GET /api/registry/packages/{owner}/{slug}/{version}/dist
GET /api/registry/packages/{owner}/{slug}/{version}/files/{path}
```

- `packages/{owner}/{slug}` 返回 packument：`dist-tags`、versions、visibility、archived、takedown、license、origin。
- `{versionOrTag}` 解析精确版 / `latest` / `next`；精确版不回落。
- `dist` 返回确定性 tarball；`files` 只读预览。
- 仅公开、未下架内容；private/takedown 返回 404/410，不泄露存在性。
- `ETag` / `If-None-Match`；packument 短 TTL，manifest/dist 可缓存但受 takedown 约束。
- 不提供公共 `/blobs/{hash}` 入口；下载按版本作用域，避免 takedown 后按 hash 绕过。

## 6. 镜像站

### 6.1 模式

| 模式 | 行为 | 场景 |
|---|---|---|
| `proxy` | 本地未命中时向 origin 拉取；packument 短 TTL；manifest/dist 缓存 | 在线内网镜像 |
| `sync` | 按 catalog 增量同步；可断网读 | 离线/隔离网 |

- 镜像只读：写操作 405/403；不转发 Cookie/Bearer；不镜像私有内容、用户、社交、统计、审计。
- 建议独立 `yaji-mirror` 容器，复用 Registry 客户端/校验逻辑；本地对象缓存 + 轻量索引（SQLite 或 Postgres）。
- 配置：`YAJI_MIRROR_MODE=proxy|sync`、`YAJI_MIRROR_ORIGIN`、`YAJI_MIRROR_CACHE_DIR`、`YAJI_MIRROR_ADMIN_TOKEN`（未配置 purge 404）。
- 响应头：`X-Yaji-Origin`、`X-Yaji-Mirror`、`X-Yaji-Protocol: 1`；packument 含 canonical `origin`。
- 源站不可达：已缓存公开包可标记 stale 继续提供；未知包失败；不回源到其他实例。

### 6.2 缓存与下架

> 远程 MCP 候选已实现[分发撤销规则](verification/agent-cc-codex-2026-12-03/ROOT-CAUSE-AND-FIX-PLAN.md#21-公开下载固定版-dist-是默认路径p1-1)：镜像区分源站明确拒绝与不可达，拒绝按作品/字节/精确版本持久化并优先于缓存清理；已缓存的 manifest/dist/files 在拒绝后不得回退，恢复只认拒绝之后的精确版允许结果。离线复制仍不视为实时撤销，缓存窗口内/已下载副本不能即时收回。

| 内容 | 缓存 |
|---|---|
| packument | 30–60 秒，必须 revalidate |
| manifest | 60s revalidate，禁止 immutable（下架可撤销） |
| dist/files（版本作用域） | 60s revalidate/本地 allowlist 校验，不用长期 immutable |
| 通用 blob | 不对外；仅镜像内部去重 |

- 下架/转私/撤回：origin packument 变 410/404；镜像停止新请求、失效本地 packument、purge 版本作用域 dist/files。
- 外部 CDN/代理可能缓存到 TTL 结束；提供 purge hook，或声明 takedown 窗口。
- `sync` 必须同步 tombstone/`updatedAt`；否则离线镜像会继续提供已下架内容。

### 6.3 完整 Web 镜像

P1 只做包 Registry 镜像。完整只读 Web（发现、预览、Issue 只读）涉及鉴权、票据、社交边界，后置；不要顺手把用户/会话复制到镜像。

## 7. 迁移与清理

- 原型阶段允许破坏性迁移：不双写、不保留旧 `versions/<verId>/...` 路径、不兼容旧下载字段。
- 一次性任务：读取现有版本文件 → 生成确定性 tarball → 写 blobs/manifest → 校验 → 删除旧对象。
- 开发库可直接重建并重新 seed；不要求存量数据保真；迁移脚本仍要幂等、可 dry-run。
- 旧 `package_sha256`/`package_filename`/`package_content_type`/`storage_prefix` 和旧下载路由在同一批删除；Web/MCP/测试同步更新。
- 镜像 P2 再实现；P1 先把 Registry API 和内容寻址打稳。

## 8. 安全与运维

- Origin 只允许配置的镜像源；TLS 校验；禁止重定向到非白名单；限制包/分片大小。
- 镜像校验 manifest/dist 的 SHA-256；缓存损坏拒绝服务。
- 源站/镜像都只读公开包；私有内容永不进入镜像。
- 限流、缓存命中/失效、同步失败指标；不记录访客身份。
- 许可证随 tarball/清单保留；镜像不改变许可或所有权。

## 9. 待落地任务

- P1：`blobs`/manifest 表、确定性 tarball、Registry API、旧对象一次性迁移、Web/MCP/测试更新。
- P2：`yaji-mirror` proxy/sync、catalog 增量、takedown purge、镜像验收。
- 后续：CDN、签名、完整 Web 镜像、npm 兼容 facade（非必须）。

## 10. P4 GA 收口（2026-12-02）

P4 不改变对象布局、确定性 tarball 或 Registry 端点，只冻结与硬化：

- **契约冻结：** `yaji-registry/v1`、manifest `yaji/package-manifest/v1`、dist `tgz-v1`、`X-Yaji-Protocol: 1`、packument/manifest/dist/files 字段与 404/410 语义进入冻结基线，见 `docs/compatibility-policy.md`。GA 后变更必须升 schema/协议版本并写迁移/评审。
- **生命周期：** `blobs.ref_count` 与版本引用的对账、GC 默认 dry-run、24h 宽限期、单次 limit、advisory lock 与“对象删除失败保留 blobs 行待重试”规则保留；P4 增加孤儿对象扫描（对象存在但 `blobs` 缺行、ref_count 不符、manifest 缺失必须显式报告，默认只报告不删除），详见 `docs/data-lifecycle.md`。
- **镜像安全：** `YAJI_MIRROR_ADMIN_TOKEN` 未配置时 purge 返回 404，错误 token 401；镜像不转发 Cookie/Authorization，只复制公开 Registry 数据，dist 校验 SHA-256；`sync` 必须处理 takedown/tombstone。
- **备份恢复：** 对象数据以 RustFS 卷快照 + PostgreSQL 元数据一致备份；恢复后必须核对固定版本 `dist_sha256`/对象字节与私有权限，见 `docs/backup-restore.md`。
- **容量：** 单实例容量、S3 并发、上传包大小（单文件 10MiB、multipart 合并 100MiB）与镜像缓存上限见 `docs/capacity.md`；不做 CDN/多区域/跨实例同步。
