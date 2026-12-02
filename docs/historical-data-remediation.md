# 历史数据缺口处置（0015 备份实测）

**来源：** `~/yaji-backups/p4-preupgrade-v2-20261202T085831Z` 恢复后的 0015 库（或只读审计库 `yaji_p4_audit`）。**不要在生产升级前自动删除/补行。**

## 1. 实测缺口

`yaji-admin verify-storage -json` 对真实 0015 备份（head15，102 versions）结果：

- `totalVersions=102`，`versionsWithArtifacts=10`，`versionsWithoutArtifacts=92`
- `missingBlobRows=22`（被 work_versions 的 dist/manifest/files 引用，但 blobs 表缺行）
- `refCountDrift=6`
- `publicImpact={versions:11, works:8}`

**受影响公开作品（均为 seed/dev 账号 `linjian`/`mingjing` 的样例作品，非真实生产用户）：**

| workId | 标题 | 公开无制品版本数 |
|---|---|---:|
| `wk_jqb4b1vmesm3lopqg0e0` | 山脊 Gitea 快照 | 2 |
| `wk_seedcityindex` | 城市索引 | 1 |
| `wk_seedknowledge` | 内网知识库连接 | 1 |
| `wk_seedpalettelab` | 配色实验室 | 1 |
| `wk_seedridge` | 山脊线 | 2 |
| `wk_seedtitlehelper` | 标题助手 | 1 |
| `wk_seedtrailspa` | 步道 SPA | 1 |
| `wk_seedweeklynotes` | 周报速写 | 3 |

其中 `ver_seedcityindexv100`、`ver_seedknowledgev100`、`ver_seedpalettelabv010`、`ver_seedridgev120`、`ver_seedtitlehelperv100`、`ver_seedtrailspav100`、`ver_seedweeklynotesv120`、`ver_rbtab65blp2aqbhb4ql0` 等为公开可分发/预览影响版本；旧布局对象可能仍存在，但运行时不回退到旧路径，因此固定版下载/预览可能 404。

## 2. 处置选项（需数据所有者/用户签字）

| 选项 | 操作 | 影响 |
|---|---|---|
| A 修复重传 | 所有者按原 semver 内容重新上传/发布新 patch 版本（不改历史版本），更新默认/最新指针；旧版本仍标记不可用 | 保留历史引用；需作者配合 |
| B 隔离下架 | 对影响版本下架/隔离/撤回（带理由与审计）；公开面 410/404；必要时通知 owner/提交者 | 立即消除公开 404/预览缺口；不回填历史字节 |
| C 具名接受 | 在 GA checklist §4 记录具体版本/作品、影响、接受人、期限；不运行 GC，不自动补行 | 接受公开预览/下载缺口；仅适合确认是 seed/演示数据 |

**禁止：** 自动删除 blobs 行“修复”对账；自动补空对象；在缺口未处置前执行 `yaji-gc-blobs -execute`。

## 3. 生产升级门禁

1. 升级前备份，执行 `yaji-admin verify-storage -json -limit 5000`，保存报告；
2. `verdict != PASS` 时停止升级，按 A/B/C 决策；B 操作需审计/通知；
3. 升级后用同一报告复核；恢复演练使用 `verify-restore.sh`（含 owner cookie）并接受历史缺口为 INCOMPLETE/FAIL，不得伪造 PASS。

> 本文件的 8 个公开作品来自 **seed/dev 夹具**；生产实例必须用实际 `verify-storage` 输出替换本表，不可直接套用。


## 4. 执行记录：B 方案（2026-12-02，用户选择 b）

- **前置备份**：`$HOME/yaji-backups/p4-preb-takedown-20261202T142514Z`，PG SHA `d7931623…`、RustFS SHA `8c149272…`，head=16。
- **范围**：8 个公开作品（11 个历史无制品/缺对象版本，均为 seed/dev 夹具）全部作品级下架；不删除任何数据/对象/审计。
- **动作**：`POST /api/admin/works/{id}/takedown`，category=other，内部理由“P4 GA 复评 B 方案：历史制品缺失导致固定版本下载/预览不可用…”，publicNotice“因历史制品缺失，本作品暂停公开访问。”
- **结果**：8/8 HTTP 200；每个都有 `actionId`/`auditId`/`operationId`；`moderation_state=taken_down`；匿名 `GET /api/works/{id}` 8/8 **410**；`audit` 8 条 success；下架后 `make smoke` **PASS 53/0**。
- **证据**：`docs/verification/p4/historical-takedown-20261202T142951Z/`（work-states/audit-rows/anonymous-access/verify-storage-after/smoke）。
- **剩余**：`verify-storage` 仍会因 22 缺 blob/92 无制品返回 FAIL；这些版本已不在公开面，数据所有者仍需决定修复重传/永久归档/接受；不得自动删/补。**
