# 雅集 0.2.0-rc4.20261206 发行候选

**状态：** P1 代码与隔离环境验收完成；发行包待生成；未部署。  
**基线：** `main@6c534fb` + `64dbe46`（P1 后端/MCP）、`c6c9b98`（P1 Web）。  
**迁移 head：** `0021_version_draft_editable.sql`（本批无迁移变化）。

## 1. 本批 P1 范围

- **Git 导入**：创建版本向导支持本地上传 / Git 导入双来源；Git URL、ref、subdir；可保存草稿或导入后发布。
- **创建时自定义封面**：新建作品选择本地图片，`blob:` 预览，创建成功后上传；失败可在作品信息中重试。
- **草稿徽标**：`WorkCard` 新增 owner-only `draftVersionCount`；工作台卡片显示「N 个草稿」。
- **版本搜索**：版本号、说明、协议/版权、来源搜索；空结果提供「清除搜索」。
- **续传 UI**：创建版本页展示未完成上传会话、片数、大小，支持移除；重新选择同一文件/文件夹自动续传。
- **MCP 补齐**：写工具结果返回 `links.studio` / `links.public`；`yaji_update_work` 支持 `allowFork`/`allowDownload`。

## 2. 契约

| 项目 | rc3 | 本候选 |
|---|---|---|
| HTTP routes | 120 | **120** |
| MCP tools | 82 | **82** |
| Migration head | 21 | **21** |

仅 MCP `yaji_update_work` InputSchema 扩展与结果新增可选 `links`；无破坏性变更。

## 3. 验证结果

| 检查 | 结果 | 证据 |
|---|---|---|
| `make verify` | PASS；Web 156 pass / 0 fail | 本地门禁 |
| `make p4-gates` | PASS | 本地门禁 |
| PostgreSQL + RustFS 集成 | PASS | `docs/verification/p1-remediation/integration-runs/p1-full-20261206T035052Z/` |
| 容器 smoke | PASS 40/0；完整 smoke 53/0 | `docs/verification/p0-runtime/docker-smoke.log` |
| strict P1 e2e | PASS 65/0；2 个白名单 SKIP | `docs/verification/p1-e2e/p1-e2e-final-20261206T035523Z/` |
| P1 UI 交互 | 通过 | `docs/verification/p1-features/` |

新增测试：`TestMyWorksDraftVersionCountP1`、`TestP1MCPUpdateWorkSettingsAndLinks`、`TestToolLinksForWorkAndVersion`、Web `gitImport` 请求测试。

## 4. 发行包

待本 commit 后构建；构建完成在此补充归档 SHA、镜像 ID 与自校验结果。

## 5. 已知限制

- 发版漏斗统计埋点未做（P1 可选，不阻塞）。
- 旧 MCP 窄工具尚未标记 deprecated（P2）。
- 未做生产迁移演练与部署后 `verify-install.sh`。
- Git 导入遵守实例 `YAJI_GIT_ALLOWED_HOSTS` 白名单；Web 不绕过。
