# 雅集 0.2.0-rc3.20261206 发行候选

**状态：** 发行包已构建并自校验；镜像 tag 已生成；Git tag 已创建（本地未推送）；未部署。  
**基线：** `main@7fdb85c` + 本轮提交 `84f1374`（后端/契约/license/real-data）、`c1ed8f0`（Web/Studio/视觉）、`2e5900a`（验收证据）。产品提交 `2e5900a`。  
**迁移 head：** `0021_version_draft_editable.sql`（本轮从 19 升到 21）。

## 1. 本批范围

### 作品/版本解耦 P0

- Web 路由：作品页 `/studio/works/{id}`、创建版本 `/versions/new`、版本详情 `/versions/{versionId}`。
- 作品资料（标题/简介/标签/封面）与版本资料（semver/notes/entry/files/legal）分开编辑。
- 草稿可改 `semver`/`notes`/`previewEntry`，可删除；发布后不可覆盖。
- 版本列表返回 owner-only `nextSemver`；草稿 semver 改动同事务重建 manifest。
- 新增 `0021` 触发器迁移，只放宽 `ready→ready` 的草稿元数据，不改业务表。

### 封面与 Studio 视觉

- 新建/编辑作品使用可视化封面模板网格（真实缩略图、选中环/勾、标题生成、上传预览）。
- 作品页改为封面头部 + 单行状态 + 状态色版本列表 + 草稿行动提示 + 紧凑侧栏。
- 创建版本使用 dropzone、文件摘要、步骤门禁、检查指标卡。
- 版本详情使用状态条、发布检查清单、协议/版权卡、紧凑摘要。
- 深色/浅色、中文/英文、1440/1024/390/320 已做矩阵检查。

### 真实数据与协议确认

- `0020_real_data_metadata.sql`：真实数据元数据/来源/回执相关字段。
- 协议确认：`license-confirmation`、2–500 字理由、幂等重放；未声明协议按设计不阻断，冲突/具体低置信协议才要求确认。
- 来源元数据、修正版/撤回状态转换、SPDX 文本、seed 日期稳定化随本批合入。

## 2. 契约变化

| 项目 | rc2 | 本候选 |
|---|---|---|
| HTTP routes | 114 | **120** |
| MCP tools | 77 | **82** |
| Migration head | 19 | **21** |

新增 MCP 工具：`yaji_update_work`、`yaji_update_version`、`yaji_delete_version`、`yaji_confirm_version_license` 等；`yaji_create_version` 支持 `files` + `publish`，`yaji_get_work` 支持 `includeVersions`。

## 3. 验证结果

| 检查 | 结果 | 证据 |
|---|---|---|
| `make verify` | PASS（gofmt/vet/build/Go 单测/架构/契约/Web typecheck/test/build） | 本地运行 |
| 真实 PostgreSQL + RustFS 集成 | PASS | `docs/verification/p1-remediation/integration-runs/p0-20261206T022718Z/` |
| 容器 smoke | PASS 40/0；完整 smoke 53/0 | `docs/verification/p0-runtime/docker-smoke.log` |
| strict P1 e2e | PASS 65/0/PEND 0；2 个白名单 SKIP | `docs/verification/p1-e2e/p0-e2e-ui-20261206T031504Z/` |
| 浏览器/响应式/可访问性 | 1024/390/320；深浅色、中英文；对话框焦点/Escape | `docs/verification/ui-polish/browser-matrix.md` |

## 4. 发行包

- 目录：`dist/yaji-release-0.2.0-rc3.20261206-arm64/`
- 归档：`dist/yaji-release-0.2.0-rc3.20261206-arm64.tar.gz`
- 归档 SHA-256：`4c3d4c16298dfac01d002b1f4684cce3a9819f03e593bcd65abdff33a6af34ef`
- 构建模式：`build`，目标 `linux/arm64`
- `git_commit=2e5900aee5c1834a2e23bb49af650d5eb949921c`，`git_dirty=0`
- 镜像：
  - `yaji-app:0.2.0-rc3.20261206` / `sha256:b3859821e53d5bc3abe0ca526bcff64fddf232ce8d0a5d7d666c158296560180`
  - `yaji-frontend:0.2.0-rc3.20261206` / `sha256:d5162382a46fe9e3c8be2a6268414ce393e49827b3129b82199f63bcd8ad7520`
- 包自校验：`PASS 发行包校验通过：version=0.2.0-rc3.20261206 arch=linux/arm64 images=4`

## 5. 发布前仍需执行

1. 生产迁移演练：先备份，再应用 `0020`、`0021`；确认回滚路径。
2. 部署后运行 `verify-install.sh`，保留真实镜像与迁移证据。
3. 如推送远端：推送 `main` 与 tag `v0.2.0-rc3.20261206`（本地 tag 已建，未 push）。
4. 按需补 P1：Git 导入、创建时自定义封面上传、工作台草稿徽标、MCP `links`。

## 6. 已知限制

- 已生成正式 `images.tar.gz`；未做跨大版本升级演练。
- 320 宽度为目视检查；1024/390 有 CDP 矩阵记录。
- `yaji_update_work` 暂不支持 `allowFork`/`allowDownload`。
- 旧 MCP 窄工具尚未标记 deprecated。
