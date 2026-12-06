# P2 收敛与运营验收

**构建：** `yaji-app:local` / `yaji-frontend:local`（2026-12-06，P2 改动）  
**实例：** `yaji-p0` · http://localhost:28080

## 截图

| 截图 | 验证点 |
|---|---|
| `admin-release-funnel-1440.png` | 后台总览近 30 天发版漏斗：创建作品 → 创建版本 → 发布版本 → 公开作品；后三阶段显示转化率 |
| `version-evidence-preview-1440.png` | Studio 版本详情：执行证据列表 + 已发布版本运行预览 |

## 已落地 P2

- **旧 MCP 工具 deprecation**：`yaji_set_work_tags` → `yaji_update_work`；`yaji_set_version_legal` / `yaji_set_version_prerelease` → `yaji_update_version`；`tools/list` 返回 `deprecated:true` 与 `replacedBy`，工具仍可用。
- **发版漏斗**：`GET /api/admin/overview` 新增 `funnel{days,worksCreated,withVersion,published,public}`，后台总览首屏展示；只做聚合，不返回个体。
- **版本证据/预览**：Studio 版本详情增加执行证据卡；已发布版本内嵌 `WorkPreview`，通过既有预览票据打开。

## 验证

| 检查 | 结果 |
|---|---|
| `make verify` | PASS；Web 156 pass / 0 fail |
| `make p4-gates` | PASS |
| PostgreSQL + RustFS 集成 | PASS：`docs/verification/p1-remediation/integration-runs/p2-full-20261206T042339Z/` |
| 容器 smoke | PASS 40/0；完整 smoke 53/0 |
| strict P1 e2e | PASS 65/0；证据 `docs/verification/p1-e2e/p2-e2e-final-20261206T043014Z/` |

新增测试：`TestP2DeprecatedMCPTools`、`TestP1MCPUpdateWorkSettingsAndLinks`（含 tools/list deprecated 元数据）、后台 funnel 集成断言、Web funnel 映射测试。
