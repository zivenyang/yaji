# 雅集 0.2.0 发行说明

**状态：** 发行包已构建并自校验；Git tag `v0.2.0` 已创建并推送；未部署/未切流。  
**产品提交：** `1c3c763`（P2 证据/发行说明）；后端/MCP `2dfb524`，P2 Web `987679c`。  
**迁移 head：** `0021_version_draft_editable.sql`。

## 1. 本版范围

### P0：作品/版本解耦

- Studio 作品页、创建版本向导、版本详情；作品资料与版本资料分离。
- 草稿可改 semver/notes/entry、可删除；发布后不可覆盖。
- HTTP/MCP 支持 title/cover、nextSemver、草稿编辑删除、license confirmation。
- 迁移 `0021` 放宽 ready 草稿元数据，保留发布后不可变。

### P1：体验补齐

- Web Git 导入（上传/Git 双来源；导入后保存或发布）。
- 创建作品时自定义封面上传。
- 工作台 owner-only 草稿徽标。
- 版本列表搜索、未完成上传续传提示/移除。
- MCP `links.studio` / `links.public`；`yaji_update_work` 支持 allowFork/allowDownload。

### P2：收敛与运营

- 旧窄 MCP 工具标注 `deprecated` 与 `replacedBy`，仍兼容；下一大版本移除。
- 后台总览近 30 天发版漏斗：创建作品 → 有版本 → 发布 → 公开，只聚合。
- Studio 版本详情增加执行证据列表与已发布版本运行预览。

## 2. 契约基线

| 项目 | 0.2.0 |
|---|---|
| HTTP routes | **120** |
| MCP tools | **82** |
| Migration head | **21** |
| Web tests | **156 pass** |

## 3. 验证结果

| 检查 | 结果 | 证据 |
|---|---|---|
| `make verify` | PASS；156 Web tests | 本地门禁 |
| `make p4-gates` | PASS | 本地门禁 |
| PostgreSQL + RustFS 集成 | PASS | `docs/verification/p1-remediation/integration-runs/p2-full-20261206T042339Z/` |
| 容器 smoke | PASS 40/0；完整 smoke 53/0 | `docs/verification/p0-runtime/docker-smoke.log` |
| strict P1 e2e | PASS 65/0；2 个白名单 SKIP | `docs/verification/p1-e2e/p2-e2e-final-20261206T043014Z/` |
| UI/证据 | 通过 | `docs/verification/p2-features/` |

## 4. 发行包

- 目录：`dist/yaji-release-0.2.0-arm64/`
- 归档：`dist/yaji-release-0.2.0-arm64.tar.gz`
- 归档 SHA-256：`63c0570328f3cd30ee1b7863ad8407229ad384851d880c455797fdfaee9f50e3`
- 构建模式：`build`，目标 `linux/arm64`
- `git_commit=1c3c7633649478896e54aaffd64aa216d8e3fde8`，`git_dirty=0`
- 镜像：
  - `yaji-app:0.2.0` / `sha256:5ff51a05be85763c65220528a0f0e99439e594e5cae27fe787c61cedaa36dc7b`
  - `yaji-frontend:0.2.0` / `sha256:7157421e3176465b763927a74d54396ebe43a17cf5ccd19e3037de673d25e6b4`
- 包自校验：`PASS 发行包校验通过：version=0.2.0 arch=linux/arm64 images=4`

## 5. 部署与已知限制

- 生产部署前必须备份并演练 `0020`/`0021` 迁移；部署后运行 `verify-install.sh`。
- 公网发布继续走既有安全/合规审批；本版本不自动切流。
- 旧 MCP 窄工具仅标记 deprecated，下一大版本再移除。
- 发版漏斗按当前 `works`/`work_versions` 聚合，不记录历史事件流水。
