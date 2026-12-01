# 雅集 P1 实施计划 · 发布、治理、存储、包标识与人类入口

**状态：** 整改中（2026-12-01 独立评审 REJECT；原 PASS 作废，整改计划见 `docs/review/p1-independent-review-remediation.md`）。**依据：** [作品发布与治理模型](publish-model-redesign.md) v1.5（24 项决策已确认）与 [存储布局与镜像代理](registry-storage-mirror.md)。**目标：** 把 P1 拆成可并行、可验收的工程任务；本文不写业务代码。

## 1. P1 范围

### 1.1 纳入 P1

- 首次公开默认放行，移除 `202` 审批路径；保留 `manual` 模式供合规实例。
- 默认版本自动取最高正式版；预发布标记与手动选择；`@latest` / `@next` 解析。
- 作品级下架/恢复/申诉；管理员直接处置，审计、通知、限流。
- 归档只读：仍可发现/预览/下载/Fork，但所有作品写操作停止。
- 作品级收藏：去掉 `bookmarks.version_id`。
- 包标识：`@owner/slug`、拼音 slug、重名检测、首次发布后不可改、别名重定向。
- 类型自动识别：不强制用户选类型；`doc/collection`、`bundle`、`kindStatus`。
- 版权与协议：版本级快照、作品默认值、LICENSE/清单/SPDX 头自动发现、冲突手动优先。
- 上传：单文件 + 分片/续传；Web 文件夹打包；Agent MCP 上传。
- 内容寻址存储、确定性 tarball、只读 Registry API；镜像服务留到 P2。
- 统计：只做**原始事件采集**（浏览/预览/安装/Fork），日聚合与看板留到 P3。
- Web：发现、详情、创建/发布、Studio 设置、后台治理、收藏、用词与错误文案。
- MCP：P1 全部所有者/管理动作、scope、错误码、`nextSteps`。
- 文档/契约/迁移/冒烟测试；原型阶段不做兼容层，允许破坏性变更。

### 1.2 明确不在 P1

- Issues、举报、通知（P2）。
- 日聚合、创作者看板、公开安装量展示（P3）。
- 镜像 proxy/sync 服务、完整只读 Web 镜像（P2）。
- Vue/React 构建产物的专用 SPA 预览（独立 origin/SPA fallback/存储隔离）；P1 只支持单 HTML 与简单相对路径静态站，复杂 SPA 先下载/文件查看。
- Git LFS、OCI Registry 端点、跨实例、协作者/所有权转让。
- 旧客户端兼容、双写、旧字段/旧路由别名。
- 依赖求解、全文搜索、Redis。

## 2. 前置准备（开工前）

| 项 | 内容 | 负责人建议 |
|---|---|---|
| 契约冻结 | 以设计稿 §4/§5 为准，先更新 `docs/api-contract.md` 的字段与错误码 | 后端 |
| 拼音 | 选定并 vendor 离线拼音库（候选 `mozillazg/go-pinyin`），固定词典版本 | 后端 |
| 协议文本 | 内置 SPDX/CC 常用协议文本与归一化指纹，离线可用 | 后端 |
| 迁移夹具 | 准备“空库”和“带存量作品/版本/收藏/反馈”的 PostgreSQL 快照 | DBA/后端 |
| 验收样本 | 单 HTML、简单相对路径静态站、多文档 ZIP、自定义 LICENSE、冲突 LICENSE、无 README 文档集、预发布版本 | 测试 |
| 发布策略 | 确认单批发布、无 feature flag；Web/MCP 同批升级；不保留旧客户端兼容 | 全员 |
| 存储 | 冻结确定性 tarball 规范（排序/mtime/权限/gzip 头）与 `blobs`/manifest schema | 后端 |
| Registry | 冻结只读 Registry 路径、ETag/缓存/下架语义；P1 不做镜像服务 | 后端 |

## 3. 任务拆解

> 规模：S（≤0.5 天）、M（1–2 天）、L（3–5 天）。时间为粗估，不含评审与等待。

### 3.1 Batch A：数据层与基础服务

| ID | 任务 | 主要改动 | 依赖 | 验收 | 规模 |
|---|---|---|---|---|---|
| P1-01 | 迁移 0008 骨架 | `works` / `work_versions` / `blobs` / `uploads` / 治理/申诉 / 原始事件表；`dist_*`、索引与约束 | 无 | 空库可迁移；表结构符合 §4 | M |
| P1-02 | 存量回填 + 存储迁移 | `prerelease`、`kind_source`、`doc_subtype`、`license`/`copyright`、`slug`、`default`/`latest`；旧版本生成确定性 tarball/manifest 写 blobs，校验后删旧对象 | P1-01 | 开发夹具迁移后数据正确；tarball 可复现；无双写/旧对象 | L |
| P1-03 | 包名服务 | 拼音转 slug、同 owner 去重、`-2` 后缀、墓碑/别名、可用性检查 | P1-02 | 中文/英文/混合标题；冲突建议正确 | M |
| P1-04 | 上传会话 | `uploads.mode`、`uploads.part_size/part_count`、`upload_parts`；complete 合并、清理、临时对象 | P1-01 | 续传、摘要不符、过期清理 | M |
| P1-05 | 事件采集服务 | `analytics_events` / `analytics_seen`、HMAC 访客键、去重、owner 排除 | P1-01 | 30 分钟浏览去重、按天安装去重、无原始 IP | M |
| P1-06 | 存储与 Registry | 确定性 tarball、manifest、blobs 引用计数、只读 Registry API、ETag/缓存 | P1-01/02 | tarball hash 稳定；private/takedown 不可读；mirror 可拉取 | L |

### 3.2 Batch B：领域状态机与业务动作

| ID | 任务 | 主要改动 | 依赖 | 验收 | 规模 |
|---|---|---|---|---|---|
| P1-10 | 有效状态与读权限 | `canReadWork/Version`；公开/私有/归档/下架/隔离组合；票据与 404/410 | P1-01 | 六种有效状态矩阵测试通过 | M |
| P1-11 | 默认放行与公开 | 可见性即时生效；移除默认审批；`manual` 模式保留；公开前置检查 | P1-10 | 不再返回 202；公开后立即进入发现 | M |
| P1-12 | 默认/最新/预发布 | SemVer 比较、指针重算、发布/撤回/隔离/改预发布；固定链接不回退 | P1-10 | `@latest`=最高正式版；`@next`=最高预发布 | L |
| P1-13 | 归档只读 | 归档不撤票据、不隐藏；写操作守卫；发现/用户空间展示 | P1-10 | 归档后 200+徽标；发版/编辑/评论 409 | M |
| P1-14 | 下架/恢复/申诉 | 直接 takedown、恢复、申诉、审计、票据撤销、410/404 | P1-10 | 下架即时生效；恢复回原状态；私有内容边界 | L |
| P1-15 | 作品级收藏 | 删除 `version_id`、API/列表/状态；不做旧请求兼容 | P1-01 | 发版/撤版/转私后收藏仍在 | S |
| P1-16 | 包标识与解析 | `@owner/slug`、别名、`latest/next`、包元数据、availability | P1-03 | 解析/别名/墓碑/首次发布后改 slug 409 | L |
| P1-17 | 类型识别 | `Detect`（清单/签名/文件构成）、`doc/collection`、`bundle`、`kindStatus`、冲突 | P1-10 | 多文档无主文件可发布；根 index.html=site；bundle 下载 | L |
| P1-18 | 版权协议发现 | LICENSE/COPYING/NOTICE/COPYRIGHT、manifest、SPDX 头；冲突手动优先；默认值 | P1-10 | MIT 自动填充；自定义不冒充；冲突选择生效 | L |
| P1-19 | 上传业务动作 | 单文件/分片、MCP 上传、幂等、审计、完成时生成确定性 tarball/manifest | P1-04/06 | Agent 可完成上传→创建版本；tarball 可复现 | M |
| P1-20 | 事件埋点 | 详情浏览、tarball 下载完成、预览兑换、Fork；`X-Yaji-Surface: web` | P1-05/06 | owner 不计入；MCP 不计浏览；失败不阻断主流程 | M |

### 3.3 Batch C：HTTP / MCP 契约

| ID | 任务 | 主要改动 | 依赖 | 验收 | 规模 |
|---|---|---|---|---|---|
| P1-30 | 作品 API | 创建（kind 可选）、PATCH（visibility 即时、slug/kind/legalDefaults）、列表/详情（all public、空版本）、归档/解档 | P1-11..15 | §5.1 行为与错误码一致 | L |
| P1-31 | 版本 API | 创建（prerelease/license/copyright）、PATCH（法务/预发布）、发布/撤回、默认/最新、dist/tarball 返回 | P1-12/17/18/06 | 类型/协议冲突路径；发布后法务不可改；dist 摘要正确 | L |
| P1-32 | 包/Registry API | 包元数据、`{versionOrTag}`、`dist`、availability、别名、只读 Registry 路由 | P1-16/06 | `@latest`/`@next`/精确版/别名；tarball 可拉取 | M |
| P1-33 | 上传 API | 单文件/分片/complete/状态；限流、配额、过期 | P1-19 | 断点续传与错误码 | M |
| P1-34 | 治理 API | overview 计数、takedown/restore/appeals/moderation/registry 健康/owner 查看；审计 | P1-14/06 | 直接下架、恢复、申诉、私有边界；总览无审批默认 | M |
| P1-35 | 收藏 API | 收藏切换/列表；P1 只做事件采集，不实现公开统计（P3） | P1-15/20 | 收藏作品级；事件去重不泄露访客 | S |
| P1-40 | MCP 工具 | 新增/修改工具、scope、错误、`nextSteps`；上传/包/Registry/治理/类型/法务 | P1-30..35 | 不打开 Web 完成 P1 全流程 | L |
| P1-41 | 幂等/审计/限流 | 写操作 Idempotency-Key、审计、限速、配额 | P1-30..40 | 重放原结果；不同 body 409 | M |

### 3.4 Batch D：Web 人类入口

| ID | 任务 | 主要改动 | 依赖 | 验收 | 规模 |
|---|---|---|---|---|---|
| P1-50 | 发现与详情 | all public（含无版本/仅预发布）、徽标、默认/预发布、类型/文档集、协议、归档/下架 | P1-30/31 | 首屏可体验；固定版/摘要/协议可信 | L |
| P1-51 | 创建/发布流程 | 无类型下拉、上传（单/分片）、识别卡、版权协议卡、slug、预发布、公开 | P1-30/31/33 | 中文标题、多文档、冲突协议、仅预发布 | L |
| P1-52 | Studio 设置/归档 | 作品设置、协议默认值、类型修正、归档/解档、只读态 | P1-30/31 | 归档只读；默认值不影响历史 | M |
| P1-53 | 后台治理 | 总览/内容治理/申诉/隔离/审计；默认无首次公开审批，manual 才显示；不显示私有作品 | P1-34 | 直接下架；队列计数正确；管理员不改作者内容；break-glass 提示 | M |
| P1-54 | 收藏/用词/i18n | 作品级收藏页、错误文案、品牌用词、空状态 | P1-35 | 不再出现“制品”主名词；中英/明暗 | M |

### 3.5 Batch E：验证与交付

| ID | 任务 | 主要改动 | 依赖 | 验收 | 规模 |
|---|---|---|---|---|---|
| P1-60 | Go 单测 | 状态矩阵、SemVer、slug、类型、协议、事件去重、权限 | A/B | 覆盖率覆盖关键分支 | L |
| P1-61 | 集成测试 | 真实 PG/RustFS；发布/下架/归档/收藏/类型/协议/上传/tarball/Registry/事件 | 全部 | 端到端通过 | L |
| P1-62 | Web 测试 | 组件测试 + 1440/390/320、明暗、中英走查 | D | 首屏/分享/社交/治理 | M |
| P1-63 | Smoke | HTTP+MCP 全链路；Agent 无 Web 流程；tarball/Registry；新契约错误 | 全部 | 逐项 PASS | M |
| P1-64 | 文档/契约 | `api-contract.md`、`artifact-registry.md`、`registry-storage-mirror.md`、`web-layout.md`、`llms.txt`、Agent 接入页 | 全部 | 文档与实现一致 | M |
| P1-65 | 迁移/回滚演练 | 空库、开发夹具、失败回滚、备份恢复；旧对象清理 | P1-01/02 | 可重复；无旧对象/旧字段 | M |

## 4. 关键路径与并行

```text
P1-01 → P1-02 → P1-10 → P1-11 → P1-12 → P1-30 → P1-31 → P1-40 → P1-63
                     ↘ P1-13 → P1-34 → P1-53
P1-02 → P1-03 → P1-16 → P1-32
P1-01/02 → P1-06 → P1-32/40
P1-01 → P1-04 → P1-19 → P1-33 → P1-51
P1-02 → P1-17 → P1-31
P1-02 → P1-18 → P1-31
P1-01 → P1-05 → P1-20 → P1-35
P1-30/31/33/34/35 → P1-50..54 → P1-62
```

- **第一批可并行：** 0008 迁移 + 存储/Registry + 包名服务 + 上传会话 + 事件采集。
- **共同阻塞点：** `P1-10` 有效状态/读权限；先定它，后续状态机才不会各写一套。
- **建议顺序：** 迁移 → 读权限/发布状态 → 版本/预发布 → 包名/类型/法务 → 上传 → API/MCP → Web → 测试。
- **不建议**在 P1 同时做 Issues/通知/看板；它们会拖慢发布治理闭环。

## 5. 迁移 0008 清单

- `works`：`moderation_state`、`taken_down_at`、`takedown_action_id`、`issues_enabled`、`issues_visibility`、`allow_download`、`show_install_count`、`slug`、`slug_locked_at`、`kind_source`、`kind_confidence`、`doc_subtype`、`legal_defaults`、`default_version_id`、`latest_version_id`；`kind` 允许 nullable。
- `work_versions`：`prerelease`、`license`、`license_source`、`copyright`、`legal_detection`、`dist_sha256`/`dist_size`/`manifest_sha256`/`dist_format`；同批删除旧包字段。
- `uploads`：`mode`、`part_size`、`part_count`；新表 `upload_parts`、`blobs`。
- 新表：`work_slug_aliases`、`work_moderation_actions`、`work_appeals`、`analytics_events`、`analytics_seen`。
- 索引：`works(owner_id, lower(slug))`、`work_versions(work_id,status,prerelease,published_at desc)`、`analytics_events(work_id,occurred_at)` 等。
- 约束：slug 唯一、外键、状态值、法务 JSONB 校验；发布后法务字段不可变。
- 回填：先 `prerelease`，再 slug/kind/法务，再生成 tarball/manifest 到 blobs，再 default/latest；最后 `slug not null` + 唯一索引。
- 删除：旧 `recommended_version_id`、旧包字段、旧 `versions/<verId>/...` 对象；不双写/双读。

## 6. P1 验收清单

- [ ] 公开不再返回 202；公开后立即进入发现流。
- [ ] 默认版本 = 最高正式版；`@latest` 不指向预发布；`@next` 只指针预发布。
- [ ] 预发布必须手动选择并二次确认；固定链接不漂移。
- [ ] 作品级下架即时生效；公开面 410/404；owner 看到原因/申诉；恢复回原状态。
- [ ] 归档后详情 200+徽标；预览/下载/Fork/收藏可用；发版/编辑/评论 409。
- [ ] 收藏跟随作品；发版/撤版/转私再公开后仍在。
- [ ] `@owner/slug` 解析、拼音、重名、首次发布后锁定、别名重定向。
- [ ] 多文档 ZIP → `doc/collection`；无主文档可发布；根 `index.html` → 网页；混合包 → `bundle`。
- [ ] `LICENSE`/清单/SPDX 头自动发现；冲突时作者手动选择为准；原始文件保留。
- [ ] 上传支持单文件/分片/续传/过期清理；完成时生成确定性 tarball；Agent 可完成上传→发版。
- [ ] 确定性 tarball 可复现；只读 Registry 公开可拉、private/takedown 不可读；事件采集去重、排除 owner、MCP 不计浏览。
- [ ] Web 首屏可体验；固定版/摘要/协议/状态可信；社交/分享/运营入口可用。
- [ ] 不打开 Web，Agent 经 MCP 完成创建→发布→归档→统计；Issue/通知在 P2 补；失败有 `nextSteps`。
- [ ] 固定链接/`dist_sha256` 正确；预览票据、Fork、转私/撤回行为符合新契约；旧客户端失效可接受。
- [ ] 空库/开发夹具迁移通过；无旧字段/旧对象；备份恢复演练通过。

## 7. 风险与应对

| 风险 | 应对 |
|---|---|
| 存量 slug 冲突 | 迁移生成 `-2` 后缀并记录清单；首次发布后锁定；别名表兜底 |
| 拼音多音字/词典依赖 | vendor + 固定版本；作者可在首次发布前改；不静默改名 |
| 协议识别误判 | 只高置信预填；冲突/自定义必须确认；原始文件保留；手动选择优先 |
| 旧客户端不兼容 | 原型阶段接受；Web/MCP/测试同批升级；不双写、不保留旧字段 |
| 上传大包/断点 | 分片 5–10 MiB；摘要/大小校验；过期清理；限流；tarball 生成失败不创建版本 |
| tarball 不可复现 | 固定排序/mtime/权限/gzip 头；golden hash 测试；工具版本写入 manifest |
| 统计事件热写 | 仅原始事件 + 去重；聚合 P3；失败不阻断 |
| 下架误伤 | 理由分类、审计、通知、申诉；可选双人审批配置 |
| 归档语义变化 | 已有归档先转私有或通知 owner；新语义从本批生效 |

## 8. 开工顺序建议

1. **Sprint 1（数据/存储与状态）：** P1-01/02/03/04/05/06 → P1-10/11/12。
2. **Sprint 2（包与内容）：** P1-13/14/15/16/17/18/19/20 → P1-30..35（含 Registry）。
3. **Sprint 3（双入口）：** P1-40/41 → P1-50..54。
4. **Sprint 4（验证）：** P1-60..65，按 §6 清单验收。

**完成定义：** 迁移可重复、状态机有单测、固定链接不漂移、Agent 无 Web 全流程、Web 首屏可信可体验、文档与实现一致。

## 9. 后置事项

- Vue/React 构建产物的专用 SPA 预览：独立预览 origin、SPA fallback、localStorage 隔离、wildcard DNS/TLS、构建产物校验。
- 触发条件：底座文档稳定、预览基础设施可支持独立 origin 后单独立项；不阻塞 P1。

## 10. P1 实施裁决（2026-12-01，lead 记录）

> 以下为评审中发现的设计空白/矛盾的具体裁决；设计事实源仍是 `publish-model-redesign.md` v1.5，本节只补实施口径。

| 编号 | 问题 | 裁决 |
|---|---|---|
| D-01 | 收藏旧 `versionId` | 显式发送 `versionId` 返回 `400 invalid`，不忽略、不映射；请求体可省略 |
| D-02 | 管理员单版下架语义 | 单版下架 = `quarantined`（可恢复）；`withdrawn` 只属于所有者撤回，不可复活 |
| D-03 | 治理/申诉 FK 级联 | 按设计 §4.6 保留 `on delete cascade`；作品/用户存在期间不得删除治理记录；`audit` 以 target_id 留痕 |
| D-04 | P1 举报渠道 | 沿用现有 `feedback.kind=report` 管理队列；下架通知/申诉走 `/api/works/{id}/moderation`；P2 由 Issues/Reports/通知同批替换并标注 |
| D-05 | 浏览 30 分钟去重 | `analytics_seen` 增加 `bucket_key`：浏览=30 分钟槽，预览/安装=日期；`bucket_date` 只用于按天清理 |
| D-06 | 异步扫描/隔离 | P1 只交付 `quarantined` 状态、管理员隔离/恢复 API、对外不可见与队列计数；异步扫描器、通知 P2 补，验收用模拟命中 |
| D-07 | `takedown_action_id` 恢复 | 恢复时置空；历史动作只通过 `work_moderation_actions` 查询 |
| D-08 | 迁移 dry-run 与 slug not null | `0008` 只做 schema（slug nullable、旧字段删除、约束）；`P1-02` 回填命令提供 `-dry-run` 并重复执行；回填完成后由 `0009` 收紧 `slug not null` 与唯一索引（列入 P1-02 交付，不改变 0008 编号承诺） |

**确定性 tarball：** 由 lead 交付 `backend/internal/dist`（golden hash + 中文路径测试）；存储/Registry 直接复用，不重复实现。

**风险保留：** 设计 §3.3.4 要求默认放行前举报/通知同批可用，与 P1 范围（举报/通知 P2）存在张力；P1 以旧 feedback 举报队列 + 下架/申诉兜底，并在验收记录标注该差异，不把它当成已满足。


## 11. 实施结果（2026-12-01，已作废，待整改）

P1 已按本计划与设计 v1.5 完成，验收证据与命令见 [P1 验收记录](verification/p1-acceptance.md)。关键结果：

- **迁移**：0008（schema/回填基础）+ 0009（slug NOT NULL/一致性 CHECK）+ `yaji-backfill-p1`（拼音 slug/去重/指针/旧对象迁移/dry-run/失败非零）；空库、存量夹具、幂等、失败回滚、备份恢复演练通过（`verification/p1-migration-drill/`）。
- **发布治理**：默认放行 200（manual 202 保留）、默认/最新/预发布与指针重算、归档只读、作品级下架/恢复/申诉/单版隔离、作品级收藏、管理员治理只读、审计与幂等。
- **包/类型/法务**：`@owner/slug` 拼音与去重、别名 308、availability/licenses；`typedetect` 自动识别 doc/collection、site、bundle；`legaldoc` 13 种 SPDX 离线指纹与冲突手动优先；未声明协议不阻断公开。
- **存储/分发**：content-addressed blobs/manifests、确定性 tarball（golden hash）、只读 Registry（ETag/缓存/private 404/takedown 410）、旧 `versions/<id>/...` 迁移删除；镜像 proxy/sync 仍 P2。
- **上传/事件/MCP/Web**：单文件/分片/续传/MCP 上传；原始事件去重与 owner 排除；MCP 55 工具（含 Agent-only 全流程）；Web 103 tests + 真实浏览器 57 张走查截图。
- **验收命令**：`make verify`、`make smoke`（52/0）、`YAJI_E2E_STRICT=1 bash scripts/p1-e2e.sh`（64 PASS/0 FAIL/0 PEND/2 SKIP）、`make test-integration`、`make docker-smoke` 的最终结果记录在验收文档；`make smoke` 与严格 e2e 已在最终实例（新库/新桶）复跑。
- **未纳入/已知限制**：Issues/举报/通知、镜像、日聚合看板、SPA 专用预览、OIDC/组织 LDAP、生产 TLS/容量/多架构；失败事务产生的 S3 孤儿对象不做桶级扫描（P2）。详见验收文档 §3。
