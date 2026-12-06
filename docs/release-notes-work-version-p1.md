# 雅集 0.2.0-rc4.20261206 发行候选

**状态：** P1 代码与隔离环境验收完成；发行包已构建并自校验；Git tag 已创建并推送；未部署。  
**基线：** `main@8f91cac`（P1 后端/MCP `64dbe46`、Web `c6c9b98`、验收证据 `8f91cac`）。  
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

- 目录：`dist/yaji-release-0.2.0-rc4.20261206-arm64/`
- 归档：`dist/yaji-release-0.2.0-rc4.20261206-arm64.tar.gz`
- 归档 SHA-256：`1ea30c74a1d06b4d76a32fd00157c20894f33a9ede961fa29cd0c99256f2c501`
- 构建模式：`build`，目标 `linux/arm64`
- `git_commit=8f91cac58c72e19998a27dd421915a8ed061f9fb`，`git_dirty=0`
- 镜像：
  - `yaji-app:0.2.0-rc4.20261206` / `sha256:5260ea93c090ad06216a4aea87a9e69ef7043a6bb50911ad63d028f432b5b750`
  - `yaji-frontend:0.2.0-rc4.20261206` / `sha256:325b6070092e57d3bba4239c08bb5a49916c4e36b28a430fddac721d1676d81b`
- 包自校验：`PASS 发行包校验通过：version=0.2.0-rc4.20261206 arch=linux/arm64 images=4`

## 5. 已知限制

- 发版漏斗统计埋点未做（P1 可选，不阻塞）。
- 旧 MCP 窄工具尚未标记 deprecated（P2）。
- 未做生产迁移演练与部署后 `verify-install.sh`。
- Git 导入遵守实例 `YAJI_GIT_ALLOWED_HOSTS` 白名单；Web 不绕过。
