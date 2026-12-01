# P1 Web 浏览器走查证据（样例数据 + Mock API）

**日期：** 2026-12-01。**执行：** frontend（agent-5），lead 归档。**范围：** P1 Web 状态与响应式走查；此时后端真实 API 尚在接线（task-14 未完成），页面使用仓库内样例数据 + 本地 mock API 驱动，**不用于证明真实接口联通**；真实 API 走查在 `docs/verification/p1-acceptance.md` 节点 9 完成前补跑。

## 覆盖

- 视口：1440 / 390 / 320；主题：light / dark；语言：zh / en。
- 状态：发现流（归档徽标/仅预发布/暂无可用版本/隐藏已归档）、作品详情（默认版/预发布二次确认/文档集目录/bundle 文件清单/协议冲突/固定版与 dist）、归档只读、下架 410 与 owner 申诉、Studio（无类型下拉/识别卡/版权协议卡/slug/归档只读/版本默认与最新徽标/manual 审批）、后台（auto 无审批队列、manual 审批队列、内容治理含已下架、隔离队列、申诉、Registry 健康）。
- 上传冒烟：2×3MiB 文件 → Store ZIP 6144KiB → multipart createUpload（5MiB part）→ 2 片 `X-Part-Sha256` → complete → createVersion({uploadId})，进度/成功提示可见。
- 自动化：38 张截图、`auto-report.json` / `manual-report.json`（auto/manual 两态检查结果）；全部页面 `overflowX=0`，无 console error（410 页面网络日志为预期）。

## 文件

- `shots/`：截图与报告（编号与状态对应见文件名）。
- `shoot.mjs`：Chrome CDP 截图脚本（需本机 Chrome；mock API 由 `mock-server.mjs` 提供）。
- `mock-server.mjs`：本地样例数据 mock API，仅用于 UI 走查，不写入仓库外的真实实例。
- `upload-smoke.mjs`：浏览器上传链路冒烟脚本。

## 已知限制

1. 断点续传只覆盖单测；浏览器只跑了成功链路，未注入刷新续传/失败重试。
2. 未覆盖真实登录、真实 OAuth/MCP、真实 Registry 下载；这些在 `scripts/p1-e2e.sh` 与最终 `docs/verification/p1-acceptance.md` 记录。
3. 截图中的账号与作品均为开发样例，不含凭据。
