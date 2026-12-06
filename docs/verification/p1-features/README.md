# 作品/版本 P1 体验补齐验收

**构建：** `yaji-frontend:local` / `yaji-app:local`（2026-12-06，P1 改动）  
**实例：** `yaji-p0` · http://localhost:28080

## 截图

| 截图 | 验证点 |
|---|---|
| `create-custom-cover-1440.png` | 新建作品选择本地图片，预览为 `blob:`，提交后封面来自 `/api/works/{id}/cover` |
| `dashboard-draft-1440.png` | 工作台卡片 owner-only「1 个草稿」徽标 |
| `new-version-git-1440.png` | 创建版本切换 Git 导入；URL 未填时下一步禁用；检查页显示 Git URL 与「导入并保存/导入并发布」 |
| `upload-resume-1440.png` | 本地未完成分片上传列表、已收片数/总片数、移除入口 |
| `version-search-1440.png` | 版本列表按版本号/说明搜索，空结果有「清除搜索」 |

## 验证结果

| 检查 | 结果 |
|---|---|
| `make verify` | PASS；Web 156 pass / 0 fail |
| `make p4-gates` | PASS |
| 完整集成（PostgreSQL + RustFS） | PASS：`docs/verification/p1-remediation/integration-runs/p1-full-20261206T035052Z/` |
| 容器 smoke | PASS 40/0；完整 smoke 53/0 |
| strict P1 e2e | PASS 65/0；证据 `docs/verification/p1-e2e/p1-e2e-final-20261206T035523Z/` |

新增测试：`TestMyWorksDraftVersionCountP1`、`TestP1MCPUpdateWorkSettingsAndLinks`、`TestToolLinksForWorkAndVersion`、Web `gitImport` 请求测试。

## 本轮 P1 范围

- 创建作品时自定义封面上传（创建成功后上传，失败可在作品信息中重试）。
- Web Git 导入（上传/Git 双来源，导入后可保存草稿或尝试发布）。
- 工作台草稿数徽标（`draftVersionCount` 仅 owner 返回）。
- 版本列表搜索 + 清除搜索。
- 上传会话续传提示与移除（同文件/文件夹重新选择时底层自动续传）。
- MCP：写工具结果返回 `links.studio` / `links.public`；`yaji_update_work` 支持 `allowFork` / `allowDownload`。

**未做（不阻塞）**：发版漏斗统计埋点。旧 MCP 工具 deprecation 仍按 P2 计划。
