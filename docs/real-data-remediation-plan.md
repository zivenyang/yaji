# 真实数据问题修复方案

**状态：** 待评审  
**基线：** 2026-12-04 真实 Skill / MCP 导入演练（[演练记录](verification/real-data-import-2026-12-04.md)）  
**范围：** 来源可信度、协议工具、封面与作者展示、版本修正、示例数据隔离；不含多实例/HA、远程 MCP 托管执行、任意图片上传。

## 0. 结论

这次真实数据暴露的不是 9 条孤立的数据问题，而是 5 个能力缺口：

1. **来源不是一等字段。** 上传版本只写死“本地上传”，`source_url/source_commit/source_private` 已存在但上传入口不用；Registry、MCP 和 Web 因此无法一致展示“谁从哪里导入了什么”。
2. **法务工具对真实生态不够用。** SPDX 清单没有 MIT-0；Apache 样板会被当成版权人；作者确认协议后 `licenseConflict` 仍长期为真，缺少“谁、何时、为什么确认”的记录。
3. **发布后无法低成本修正元数据。** `license/copyright/source` 发布后不可变，本次只能手工补发 1.0.1/1.0.2 再撤回旧版；这是正确方向，但流程需要产品化。
4. **展示层没有承接真实导入。** 封面只有类型默认值，作者名在卡片被挤成 1 个字符。
5. **开发样例会污染真实排序。** seed 的固定基准日 + 最多 18 天偏移，在 2026-12-04 会生成 12-05 至 12-07 的“未来发布”样例，真实导入只能排在后面。

建议按 **P0（1 周）→ P1（1 周）→ P2（按需）** 两到三个小迭代完成；所有迁移只增不改历史版本，旧数据读时清洗，不静默改写已发布快照。

**最小修复集（只能投入 1 周）：** A（字段/上传/视图/Registry 读取）+ B（MIT-0）+ C（样板过滤）。这三项保证下一次真实导入不再产生“来源不可追溯、协议误报、伪版权人”；D/E 可以下一轮再做，但当前 9 件作品的 source 补齐需要 E。

**临时处置：** 本次已把 14 件示例作品转私有，公开面暂时只剩真实作品；这是手工操作，不是代码修复，G 要把它变成可重复的隔离/清理流程。

## 1. 修复优先级

| # | 问题 | 影响 | 修复动作 | 优先级 | 估算 |
|---|---|---|---|---|---|
| A | 上传来源丢失 | 归属、审计、Registry/MCP 不可信 | 结构化 `source` 字段贯穿 API/视图/Registry/MCP | P0 | 5–6 人日 |
| B | MIT-0 未收录、误报冲突 | ClawHub 内容不可正确声明 | 内置 MIT-0 文本与别名；补指纹测试 | P0 | 1 人日 |
| C | Apache 样板被识别为版权人 | Registry/API 暴露伪版权人 | 服务端样板过滤 + 读时清洗 | P0 | 1.5 人日 |
| D | 作者确认无记录 | 冲突版本长期显示红字 | `license_confirmation` 记录 + 发布闸门 | P1 | 2 人日 |
| E | 发布后元数据不可修 | 只能手工补版/撤回 | `reissue` 修正版接口 + Studio 入口 | P1 | 3 人日 |
| F | 封面单一、作者名截断 | 真实内容辨识度低 | 封面白名单/选择器 + 卡片两行归属 | P1 | 3 人日 |
| G | seed 未来时间/样例混入 | 真实内容被样例压住 | 过去时间基准 + 样例标记/清理 | P1/P2 | 1–2 人日 |
| H | MCP 清单版本与远端版本漂移 | 用户误判远端能力 | 只读连接检查/证据展示 | P2 | 2–3 人日 |

## 2. P0：来源与法务正确性

### A. 结构化来源（source）

**现状与根因**

- 上传版本在 `backend/internal/api/works_handlers.go:1350` 固定写 `SourceType: "upload", SourceLabel: "本地上传"`。
- `WorkVersion` 已有 `SourceURL/SourceCommit/SourcePrivate`（`backend/internal/model/model.go:172`），但只有 Git 导入写入（`backend/internal/api/git_handlers.go:136`）。
- `VersionSourceView` 只把 URL 以 `urlVisibleToOwner` 暴露给 owner/admin（`backend/internal/api/works_service.go:837`），公开详情、Registry manifest、MCP 都读不到上游。
- `docs/api-contract.md:80` 声称 ready 阶段可改 `source*`，但 `PATCH /versions` 实际只接受 `prerelease/license/copyright`（`backend/internal/api/works_handlers.go:1689`）。这是契约漂移，应一并修。

**数据模型（migration 0020，只增）**

`work_versions` 增加：

```sql
source_provider      text not null default '',   -- github / skills.sh / clawhub / mcp-registry / npm / pypi / manual / other
source_ref           text not null default '',   -- branch / tag
source_path          text not null default '',   -- 仓库内子目录
source_author        text not null default '',   -- 上游原作者/组织
source_retrieved_at  timestamptz,
supersedes_version_id text references work_versions(id),
license_confirmation  jsonb
```

保留 `source_type`（`upload|git|fork`）、`source_label`、`source_url`、`source_commit`、`source_private`。`source_private` 为 true 时 **URL、ref、path 仅 owner/admin 可见**；provider、commit、author 可公开用于追溯。新增字段全部可空/空串，旧版本不受影响。

**API 契约**

`POST /api/works/{workId}/versions`（multipart）新增可选字段：

```text
sourceProvider, sourceUrl, sourceRef, sourceCommit, sourcePath,
sourceAuthor, sourceRetrievedAt, sourceVisibility=public|private
```

`PATCH /api/works/{workId}/versions/{versionId}` 在 `ready` 阶段允许同样的 source 字段；`published/withdrawn/quarantined` 仍返回 `409 work_published_immutable`，改用 reissue。

`POST /api/works/{workId}/git-import` 自动填：`sourceType=git`、`sourceProvider=github|gitea|git`、`sourceRef`、`sourcePath`、`sourceCommit`；URL 仍默认 private。

**校验规则**

- `sourceProvider` 必须在内置枚举内；`sourceUrl` 只接受 `https://`（本地开发可配置 http），拒绝 userinfo、超过 2048 字符、非 http(s)；
- `sourceCommit` 7–64 位十六进制；`sourcePath` 必须是包内/仓库相对路径，拒绝 `..`；`sourceAuthor` 1–200 字；
- `sourceVisibility=public` 要求 URL 存在；private 时 URL/ref/path 只对 owner/admin 返回，commit 仍可公开；
- 不在请求时抓取 URL，避免 SSRF；UI 外链统一 `rel="nofollow noopener noreferrer"` 并展示 host。

**输出面**

- `VersionSourceView` 增加 `provider,url,ref,path,author,retrievedAt,private`；`url` 只在公开来源返回，private 仍用 `urlVisibleToOwner` 兼容旧客户端。
- `dist.Manifest`（`backend/internal/dist/manifest.go:18`）增加可选 `source` 对象；新版本 manifest 才变化，旧 manifest 不重写。
- Registry packument/resolve（`backend/internal/registry/packages.go:65`）增加 `source`，与详情同源同构。
- MCP：`yaji_create_version` 增加相同可选参数；`yaji_get_work`/`yaji_resolve_package` 返回 `source`。
- Web 详情“来源”区改为：`来源：GitHub · anthropics/skills · 6e83444 · 原作者 Anthropic, PBC.`，公开时 URL 可点；私有内网来源只显示“私有来源”。

**迁移/回填**

- 旧 Git 版本：从 `source_url` 解析 provider，补 `source_ref/path` 为空；不改 URL 可见性。
- 本次 9 件导入作品：不直接改历史版本；由 reissue 补发一个修正版，或保留为“来源未声明”并在报告中说明。
- 新版本写入 `source_*`；旧版本读时返回空字段，不产生 `null` 差异。

**验收**

- 匿名详情能看到公开 source；匿名看不到 private URL；owner 能看到 `urlVisibleToOwner`。
- Registry manifest、packument、resolve 三处 source 一致；MCP `yaji_get_work` 返回一致结构。
- URL 含凭据、非 https、超长、非法 commit 均 400；私有来源不进入公开 Registry。

### B. MIT-0 进入 SPDX 清单

**现状**

`backend/internal/legaldoc/spdx.go:31` 的内置清单没有 MIT-0；ClawHub 平台默认 MIT-0 只能落到 `custom`，包内 `LICENSE` 又会被指纹匹配成 MIT，触发 `licenseConflict`。

**修复**

1. 新增 `backend/internal/legaldoc/spdx_texts/MIT-0.txt`（SPDX 官方文本）。
2. `spdxCatalog` 增加 MIT-0 条目；`licenseAliases` 增加 `mit-0`、`mit no attribution`。
3. 指纹排序：MIT-0 必须精确命中时优先于 MIT；补测试：MIT 文本 → MIT，MIT-0 文本 → MIT-0，二者不 ambiguous。
4. `/api/licenses` 自动多一项；Web 许可选择器无需硬编码。
5. 已有 custom MIT-0 版本保持历史不变；新版本可直接声明 `spdx: MIT-0`，不再产生误报。

**验收**

- ClawHub 的 weather/skill-vetter 用 MIT-0 原生文本发布，`licenseConflict=false`。
- `MIT-0` 在 `/api/licenses` 中 `hasText=true`，可离线校验。

### C. 版权样板过滤

**现状**

`backend/internal/legaldoc/discover.go:733` 的 `ParseCopyrightLines` 会把 Apache-2.0 中的 “Copyright notice that is included in or attached to the work” 当版权持有人。Web 端 `web/src/lib/legal-display.ts:8` 已有展示层清洗，但后端快照、Registry、MCP 仍暴露伪版权人；本次 `frontend-design/pdf/filesystem-mcp` 都中招，1.0.0 的 registry `copyright.holder` 就是这句样板。

**修复**

1. 把样板模式移到后端 `internal/legaldoc/boilerplate.go`（Apache/MPL/BSD 常见说明句、`[yyyy]`、`[name of copyright owner]`、`copyright owner or entity authorized` 等）。
2. `ParseCopyrightLines` 和 `addCandidate` 统一过滤；若过滤后无候选，`Source=none`、不写 `copyright`，不再生成伪持有人。
3. 新增 `legaldoc.SanitizeCopyright`，用于：
   - `buildVersionView` 的 `Copyright` 投影；
   - `registry.packageLegal` / `dist.BuildManifest` 的新版本；
   - 旧版本读时清洗（不改数据库快照）。
4. 补测试：Apache-2.0 全文 → 0 个候选；`Copyright (c) 2024 Anthropic, PBC.` → 保留；混合文本只保留真实行。
5. 一次性治理脚本（可选）：列出仍含样板 holder 的历史版本，管理员确认后补发修正版，不直接 UPDATE。

**验收**

- 用 Apache-2.0 上游包发布，详情/Registry/MCP 都不出现 `notice that is included...`。
- 真正的 `Copyright (c) ...` 仍保留；版权为空时显示“未声明”。

### D. 协议确认记录

**现状**

`licenseSource=user` 可绕过公开闸门（`backend/internal/api/works_handlers.go:888`），但没有记录“确认了什么、为什么”。因此 `licenseConflict` 仍为 true，页面长期红字；Filesystem MCP 就是这样。

**修复**

1. 增加 `license_confirmation jsonb`：`{status:"confirmed", reason, decidedBy, decidedAt, conflict:true, evidence:[...]}`。
2. 新接口 `POST /api/works/{workId}/versions/{versionId}/license-confirmation`，owner 可用，body `{reason}`（2–500 字）；仅当版本需要法务裁决时有意义；写审计 `version.confirm_license`。
3. 发布闸门：冲突版本在**作品首次公开**或**公开作品发版**时要求存在 confirmation；私有草稿发布不强制。`licenseSource=user` 不再单独作为充分条件。旧版本 grandfather，不追溯阻断。
4. `VersionView`/Registry 增加 `licenseConfirmation`（只给状态、理由、时间，不回传完整 `legalDetection`）；Web 显示“作者已确认：理由…”而不是单纯红字。
5. MCP 增加 `yaji_confirm_license` 工具，或在 `yaji_publish_version` 增加 `licenseReason` 可选参数；错误码沿用 `license_conflict` / `legal_confirmation_required`。
6. 兼容开关 `YAJI_REQUIRE_LICENSE_CONFIRMATION`，默认 true；回滚时只影响新发布。

**验收**

- Filesystem MCP 记录理由“上游 MIT→Apache-2.0 过渡，按 README 声明 MIT”，页面显示已确认，Registry 带 confirmation。
- 未确认的冲突版本发布返回 409；确认后成功；审计可查。

## 3. P1：发布体验与展示质量

### E. 修正版再发布（reissue）

**现状**

`PATCH /versions` 发布后对 `license/copyright` 返回 `409 work_published_immutable`（`backend/internal/api/works_handlers.go:1661`）。本次只能手工新建 1.0.1/1.0.2、发布、撤回旧版，容易漏步骤。

**方案**

新增 `POST /api/works/{workId}/versions/{versionId}/reissue`：

```json
{
  "semver": "1.0.2",            // 可省略，默认 patch+1
  "notes": "修正来源与版权声明",
  "source": { ... },
  "license": { ... },
  "copyright": { ... },
  "licenseReason": "上游过渡许可",
  "publish": true
}
```

服务端在一个事务内：

1. 校验 owner、旧版本已发布、新 semver 未占用；
2. 复用旧版本的 files/dist（不重新上传字节），用新 metadata 重建 manifest；
3. 插入新 `ready` 版本，`supersedes_version_id` 指向旧版；写 blob 引用；
4. 走正常发布闸门（含 D 的 confirmation）；成功后撤回旧版、重算 default/latest；
5. 写审计 `version.reissue`，返回新版本与旧版本状态。

Web Studio 增加“发布修正版”对话框；详情版本列表显示“修正自 1.0.1”。MCP 增加 `yaji_reissue_version`。

**验收**

- 复用同一 dist，新 manifest 的 source/license 变化，旧版 withdrawn，default 指向新版。
- 非法 semver/重复版本 400/409；非 owner 403；归档/下架作品按状态矩阵拒绝。
- 本次 9 件作品可一条命令补 source/confirmation。

### F. 封面与作者展示

**封面**

- 现状：`defaultWorkDesign`（`backend/internal/api/works_service.go:981`）按 kind 返回固定封面；`createWorkRequest`（`backend/internal/api/works_handlers.go:267`）没有 cover；PATCH 允许字段也没有 cover；Web 只有只读 `WorkCover`。
- 修复：
  - 新增 `internal/design`：内置 9 个 cover key（与 `web/public/covers` 一致：atlas/city/connector/letters/mapkit/notes/ridge/spectrum/tide），按 kind 给候选集。
  - 创建作品接受可选 `cover`；PATCH 允许 owner 修改 `cover`（归档/下架按状态矩阵拒绝）；非法 key 400。
  - 未指定时用 `sha256(workID)` 在 kind 候选集内确定性选择，同一作品稳定、不同作品分散；新增作品不再全部撞同一张图。
  - Web：Studio 草稿/详情增加封面选择器（9 张缩略图，不引入任意图片上传）；详情 owner 菜单可更换。
- 兼容：旧作品保留原 cover；不做静默回填。可提供 `yaji-admin covers rotate --scope legacy` 让所有者主动确认。

**作者名**

- 现状：`web/src/features/community.tsx:719` 把“类型 · 头像 · 作者名”和点赞/收藏/下载放在同一行；右侧统计 `shrink-0`，作者名被压成 1 个字符。
- 修复：卡片 footer 改为两行：
  - 第一行：`kind · @username / displayName`，占满宽度，`truncate` + `title`；
  - 第二行：统计与安装量。
- 320px 与 5 列布局都要保证作者至少显示 `@username` 或完整短名；补组件测试/视觉回归。
- 可选：卡片优先显示 `@username`（稳定、短），详情显示 displayName；导入账号尤其需要。

### G. seed 时间与示例隔离

**现状**

`backend/internal/seed/seed.go:568` 固定 `2026-11-20` 再加 0–18 天；在 2026-12-04 运行时，样例的 `published_at` 落在 12-05 至 12-07，`sort=latest` 会把样例排在真实数据前面。GA 实例的 16 条样例还和真实作品共库。

**修复**

1. **P1：** `base := now.AddDate(0, 0, -30)`，所有偏移仍为过去；新增测试断言全部 `PublishedAt.Before(now)`，且真实导入在 latest 排序中优先。
2. **P2：** `works.is_sample boolean default false`；seed 写入 true，公开发现默认过滤；管理员用 `includeSamples=1` 查看，卡片显示“示例”徽标；新增 `yaji-admin seed-clean`（默认 dry-run，`--confirm` 才删）。
3. 运维：`YAJI_DEV_SEED=true` 时启动日志明确警告；非本地 `YAJI_PUBLIC_ORIGIN` 默认拒绝自动 seed（需显式覆盖）。

## 4. P2：MCP 版本漂移与可观测

**现状**

Context7 的 `server.json` 声明 4.0.3，远端 `initialize` 返回 `serverInfo.version=4.9.3`。当前没有结构化位置展示这个差异，只能写在 evidence 文本里。

**方案**

- 先做低成本：详情页在 MCP 版本旁标注“清单版本，不代表远端运行版本”；evidence 保留实际 serverInfo。
- 如确有必要，增加只读 `yaji_check_mcp_connection`：
  - 只对 `remotes` 中 https 地址生效；拒绝私网/IP、重定向、超 5s/64KB；
  - 发 `initialize`，记录 `serverInfo.name/version` 与 `protocolVersion` 到结构化 evidence；
  - 不执行工具、不保存凭据；失败也记录 failed。
- UI 显示“清单 4.0.3 / 远端 4.9.3（2026-12-04 检查）”；Registry 不自动写入运行版本，避免把一次探测当永久事实。

## 5. 迁移、兼容与回滚

- **迁移：** 新 `0020_real_data_metadata.sql` 只增列/索引；`source_*`、`supersedes_version_id`、`license_confirmation`、`is_sample`（P2）均可空/有默认值。重复启动幂等。
- **契约：** 新字段均为可选；`VersionSourceView`/`VersionView` 加字段属于向后兼容；manifest 加可选 `source` 不升 schema，旧客户端忽略未知字段。
- **严格 JSON：** 新字段加入各 handler 的 `rejectUnknownFields`；旧请求不变。
- **回滚：** 代码回滚后新列保留但不读；旧版本仍可发布/下载；`YAJI_REQUIRE_LICENSE_CONFIRMATION=false` 可临时关闭新闸门。
- **数据：** 不回写历史 `license/copyright/source` 快照；读时清洗 + reissue 生成新版本；所有 backfill 默认 dry-run 并写审计。

## 6. 交付顺序

| 批次 | 内容 | 产出 | 依赖 |
|---|---|---|---|
| PR1 | migration 0020 + source 模型/校验/视图/Registry/MCP schema | A + 契约更新 | — |
| PR2 | MIT-0 + 样板过滤 + 读时清洗 + 测试 | B + C | — |
| PR3 | license_confirmation + 发布闸门 + UI | D | PR2 |
| PR4 | reissue 接口 + Studio 入口 + 审计 | E | PR1/PR3 |
| PR5 | 封面白名单/选择器 + 卡片两行 + 测试 | F | — |
| PR6 | seed 过去时间 + 样例标记/清理 | G | — |
| PR7（可选） | MCP 连接检查与漂移展示 | H | PR1 |

建议 PR1–PR3 同一迭代发布（P0），PR4–PR6 下一迭代（P1），PR7 按运营需要排期。

## 6.1 当前 9 件作品的处置

修复代码上线前不改历史版本；上线后按批次处理，避免再次手工补版：

| 对象 | 当前状态 | 处置 |
|---|---|---|
| 9 件作品的 source | 上传入口未写结构化来源，仅包内 `SOURCE.md`/版本说明有上游 | 用 `reissue` 批量补 source（provider/url/ref/commit/author，公开 OSS 默认 public），生成修正版；旧版撤回 |
| Filesystem MCP | `licenseConflict=true`，上游 MIT→Apache-2.0 过渡 | 用 D 记录确认理由，随修正版发布；Registry 显示 confirmation |
| Frontend/PDF/TDD/Review/Weather/Skill Vetter | 许可已正确；TDD/Review/PDF/Frontend 已有 1.0.1，Weather 1.0.1，Vetter 1.0.2 | 只在补 source/封面时再 reissue 一次，不重复补许可 |
| 9 件作品的封面 | 默认封面重复（notes/connector） | 通过 F 的封面选择器逐一指定；或在 Studio 批量脚本中按 owner 选择 |
| 14 件示例作品 | 已由所有者转为私有，公开面不可见 | 产品确认后：保留为 demo 数据并打 `is_sample`，或 `yaji-admin seed-clean --confirm` 删除；不直接 SQL 清理 |

建议在 PR1–PR4 合并后执行一次批量修正，不要在 PR 之间零散 reissue，避免版本号膨胀。

## 6.2 人力与并行

按 2 名后端 + 1 名前端并行估算：A/B/C 是一个“P0 周”，D/E/F/G 是一个“P1 周”；E 依赖 A/D，其他可并行。单人串行约 3–4 周。

## 6.3 风险与缓解

| 风险 | 触发点 | 缓解 |
|---|---|---|
| 公开来源 URL 被用于钓鱼/冒充 | A 的 `sourceUrl` | 不抓取、只展示 host + provider；外链 `nofollow noopener noreferrer`；owner 确认后才公开；管理员可隐藏；不把 URL 当验证结论 |
| 内网来源泄漏 | A 的 private source | `source_private` 同时收敛 URL/ref/path；view 层加匿名/owner 双侧测试；缓存头沿用 private,no-store；Registry 不输出私有字段 |
| reissue 伪造/覆盖历史 | E 的修正版 | 只允许 owner；旧版只 withdrawn 不删除；`supersedes_version_id` 单向；审计记录理由；不修改旧 tarball/manifest |
| confirmation 被当成“免死金牌” | D 的许可裁决 | reason 必填 2–500 字；审计 + 管理员可见；确认不改变 `licenseConflict` 事实，只改变“是否放行/展示”；可配置回滚 |
| MIT-0 与 MIT 指纹混淆 | B 的指纹排序 | 加入官方 MIT-0 文本；MIT/MIT-0 双向测试；ambiguous 时要求作者确认而不是自动选 |
| manifest 加字段影响旧客户端 | A 的 `source` | 只对**新版本**写可选字段，旧 manifest 不重算；schema 仍 `v1`；消费者必须忽略未知字段；如发现破坏再升 schema |
| 封面回填改变既有作品 | F 的 default 分散 | 只对新作品生效；旧作品保持原 cover；批量调整必须 owner 主动执行 |
| seed 清理误删真实数据 | G 的 `seed-clean` | 默认 dry-run；按 `is_sample`/确定性 `wk_seed*` 双重匹配；`--confirm` 二次确认；先备份；写审计 |
| 旧版权快照仍含样板 | C 的读时清洗 | 展示/Registry/MCP 统一走 sanitize；提供只读审计清单；修正走 reissue，不静默 UPDATE |

## 7. 回归验收矩阵

以本次 9 件真实制品为固定样本（可重新从上游下载）：

| 场景 | 输入 | 期望 |
|---|---|---|
| 公开来源 | Anthropic PDF + source URL/commit/author/public | 详情/Registry/MCP 一致显示，匿名可见 URL |
| 私有来源 | 内网 Git 导入 | 匿名只见“私有来源”，owner 可见 URL；无缓存泄漏 |
| MIT-0 | ClawHub weather 原生 `LICENSE` | 识别 MIT-0，`licenseConflict=false` |
| Apache 样板 | 仅含 Apache LICENSE 的 skill | copyright 为空或真实行，无样板持有人 |
| 许可裁决 | Filesystem MCP 过渡许可 | 未确认 409；确认理由后发布，页面/Registry 有记录 |
| 修正版 | 对 1.0.0 补 source/license | 新 1.0.1 复用 dist，旧版 withdrawn，default 指向新版 |
| 封面 | 导入 9 件作品 | 可分别选 9 张封面；未选时按 workID 分散 |
| 长作者名 | `skills.sh 社区导入` 等 | 卡片显示至少 `@username`，不再单字符 |
| seed 排序 | 重新 seed + 导入真实作品 | 所有样例 `published_at` 在过去，latest 首屏是真实作品 |

## 8. 已确认决策（2026-12-05）

产品负责人已确认以下方向，方案按此执行：

1. **公开来源 URL 默认可见。** 导入公开 OSS 时 `sourceVisibility` 默认 `public`；内网/私有来源必须显式切到 `private`，private 时 URL/ref/path 仅 owner/admin 可见。
2. **封面允许上传，默认内置模板，标题自动生成。** 首版同时支持：
   - 内置模板（现有 9 张 cover，可继续扩充）；
   - 作者上传封面图片（服务端校验尺寸/类型/大小，生成受控缩略图）；
   - 未上传且未选模板时，按作品标题生成确定性排版封面（同标题稳定、不同标题分散）。
   默认优先级：显式上传 > 显式模板 > 标题自动生成 > 类型兜底。
3. **许可确认新版本强制，旧版本 grandfather。** 新发布的冲突版本必须记录 confirmation（理由 2–500 字）才能公开；已发布/已存在的旧版本不追溯阻断，只在页面标记“历史版本，未记录确认理由”。
4. **修正走 reissue。** 已发布版本的 source/license/copyright 修正通过 reissue 生成新版本并撤回旧版；不修改旧 tarball/manifest。
5. **示例数据只作为测试数据。** 不在正式环境内置 seed；`YAJI_DEV_SEED` 只在显式测试/本地环境生效。当前实例的 14 件样例按测试数据处理，不作为正式内容；正式环境启动时默认拒绝 seed。

### 对原方案的影响

- A：`sourceVisibility` 默认值从 private 改为 public；只有显式 private 才隐藏 URL/ref/path。API/CLI/Web 都要在发布时明示“来源将公开”。
- D：新接口与闸门只对**新版本**强制；迁移前已发布的版本记录 `legacy` 状态，不阻断现有公开。
- F：从“只允许内置封面”扩展为“上传 + 模板 + 标题生成”，需要新增封面对象存储、图片校验、缩略图与回退链；该项从 P1 3 人日调整为 5–6 人日，独立 PR。
- G：从“is_sample 隐藏”改为“正式环境不内置”；新增启动守卫、测试环境显式开关和 `seed-clean`，不再把样例当作可展示的正式内容。
- 其余 P0/P1 顺序不变；最小修复集仍是 A+B+C。

## 9. 不做什么

- 不为来源 URL 做服务端抓取/截图/自动校验；不引入 SSRF 面。
- 不支持 SPDX 复杂表达式（`MIT OR Apache-2.0`）的自动裁决；首版用人工 confirmation 记录，表达式支持另立评审。
- 不因为格式能解析就宣称安全或客户端兼容；验证证据仍只代表一次真实执行。
- 不重写已发布版本的 tarball/manifest；修正必须产生新版本。

## 10. 本轮实施状态（2026-12-05）

已完成并通过 `make verify` 的部分：

- **A 结构化来源：** migration `0020` 新增 provider/ref/path/author/retrievedAt/supersedes/license_confirmation 字段；上传、Git 导入、ready 阶段 PATCH、版本视图、Registry manifest/packument/resolve、MCP `yaji_create_version` 与 Web 上传表单均已接线。公开来源默认 `public`；私有来源 URL/ref/path 对匿名隐藏。
- **B MIT-0：** `spdx_texts/MIT-0.txt`、SPDX 清单与别名、指纹测试；ClawHub 包不再因 MIT-0 误报。
- **C 版权样板：** 服务端 `boilerplate.go` 过滤 Apache/协议正文误命中，并在 API/Registry/manifest 读取时清洗旧快照。
- **D 许可确认：** `license_confirmation_required` + `license_confirmation`、`POST /license-confirmation`、发布闸门（新版本强制，旧版本 grandfather）、审计与 Web 展示字段。
- **F 封面：** `POST/PATCH/GET /api/works/{workId}/cover`；JPEG/PNG/GIF 上传 5 MiB、尺寸校验；9 个内置模板；`title` 标题生成封面；Studio 封面选择器；`WorkCard.coverUrl`。
- **G seed：** 基准日改为 `now-30d`，样例全部落在过去；seed 写入 `is_sample=true`；新增过去时间测试。正式 `public` 模式继续由配置拒绝 `YAJI_DEV_SEED`。
- **E reissue：** `POST /versions/{id}/reissue` 复用旧 dist/files，重建 manifest，支持 source/license/copyright/licenseReason/semver/notes；默认发布新版本并撤回旧版；MCP `yaji_reissue_version` 与 Studio 入口已接线。

尚未完成：

- **F 打磨：** 上传封面暂无删除/回收策略，标题生成封面暂无自定义字体/配色；按 P1 后续处理。
- **H MCP 漂移：** 只读连接检查尚未实现。
- **契约清单：** `docs/p4-contract-inventory.md` 的冻结计数尚未同步（本文件不是 P4 契约冻结件，`contracttest` golden 已更新）。

验证：`make verify` 通过（Go 单测/vet/build、架构守卫、Web typecheck/test/build）；在独立测试库 `yaji_fix_test` 上手工验证了公开/私有来源、ready PATCH、发布后不可变、许可确认、封面上传/读取和 seed 过去时间。
