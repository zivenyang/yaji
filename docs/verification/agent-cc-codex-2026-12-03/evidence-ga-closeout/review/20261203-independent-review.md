# 独立复评记录（未参与实施者，只读）

- 复评对象：最终候选产品提交 `acee7b8e1cce692f7e7c537a6bbf78689f88fbfa`（`git_dirty=0` 构建）、发行包 `0.2.0-rc2.20261203`（archive `f9f0d4f5ad81ea6def32b1df3677ae8b294c00ab66a0c9a436902cfb0abac4af`，head=19）、证据/文档提交 `b67457b` 及其后未提交的复评修复变更。
- 范围：内网 GA；公网 GA 声明 BLOCKED（无授权非生产域名/受信证书）。
- 性质：复评人未参与实施；只读复核，未修改代码/证据，未 git 操作。以下为两轮复评结论摘要（详细逐项表以复评人结构化输出为准）。

## 第一轮（复评为 GA NO-GO，P0=1）

- **P0-1**：AR-2 当时 68/0 证据来自宿主 darwin 工作树 `go build`（`interruption/ar2-final-20261203T131435Z/metadata.txt` 明示未执行发行包；host yajid SHA `6d346f65…` ≠ 包内 `/app/yajid` `b79de02c…`），不满足“最终证据来自实际解包镜像”。
- **P1**：
  - AR-1 的 TLS 负例（错误 Origin/无效版本头/GET 405/Cookie 跨资源/通知不写）未在 RC2 实镜像复跑；
  - AR-3 容量主指标来自宿主同提交构建，实镜像仅 cleanup/limits，且 PG 连接峰值 18>MaxConns=12 仅 NOTE；
  - AR-6 只构造 `approval_cancel`，未构造“审批已消费”，报告“21/21”口径过度；
  - 文档存在“全关闭/绑定实际镜像”过度声明。
- 复评同时确认：发行包/SHA/镜像/head=19/包内脚本/集成 709/0/3/AR-4 248/0/AR-5 195/0/双客户端 13/13 主体证据一致且强；公网 GA BLOCKED。

## 整改（lead + 实施 agent）

1. **AR-2 实镜像**：新增 `interruption/ar2-pkg-final2-20261203T145645Z`，package-stack 实际镜像（appImageId `9c9015…`、head=19、archive SHA、app 内 `/app/yajid` `b79de02c…`）下 docker kill 后重启执行 S1/S1L/S1C/S2A-D/S3/S4/S5，**73 PASS/0 FAIL**；另 8 并发混合生命周期 smoke p95 1457.5ms、RSS 167.8MiB、0 错误/5xx。宿主同提交 68/0 降为对照。
2. **AR-6 审批已消费**：新增 `upgrade-restore/ar6-b-20261203T145325Z`，真实 API approve→consume 后备份/恢复/cutover，仍 `consumed`、重复 approve/deny 均 409 `approval_consumed`、作品状态不回退；负控 **25/25 PASS**；RTO 72.47s/停写 14.33s/RPO 53s。注册权限收窄未构造，保留 NOTE，不写 PASS。
3. **AR-1 实镜像 TLS 负控**：新增 `evidence-ga-closeout/ar1tls-20261203T144802Z/ar1-tls-negatives/`，**14/14 PASS**（TLS1.3 校验、未认证 401 challenge、错误 Origin 403 无 challenge、无效版本头 400、GET 405、Cookie 不能用于 /mcp 但 /api/me 200、ingress 拒绝 Cookie、RustFS 不发布）。通知业务零写仍由集成/双客户端路径覆盖（未单独在实镜像构造，已列为覆盖边界）。
4. **AR-3 口径**：文档明确 30min 长稳/floor-cap/P95 为宿主同提交构建；实镜像另有 `ar3-pkg-20261203T131300Z`（cleanup/孤儿/删除失败/不明/413/429，23/0/1NOTE）与 AR-2 的 8 并发实镜像 smoke；残余列出 PG 18>12 需目标环境复核。
5. **文档**：修正 AR-2/AR-3/AR-6 证据级别与“审批 21/21”口径，AR-1 负数由 13/13 更正为 **14/14**。

## 第二轮（P0=0，P1=0，P2 文档收尾）

- **P0-1 关闭**：AR-2 `ar2-pkg-final2` 73/0 经核实为 package-state 实镜像（无宿主 go build），含 docker kill、restart policy/新 StartedAt/healthz/head=19 校验，清理 0；appImageId/镜像内二进制与包一致。
- **P0-2 关闭**：AR-6 审批已消费 25/25，consumed 状态不回退、重复操作 409。
- **P1 清零**：AR-1 TLS 负控 14/14；AR-6 审批已消费；AR-3 文档区分宿主/实镜像口径且残余列 PG；AR-2 实镜像证据。
- **P2**：AR-1 计数差异（已修 14/14）；通知业务零写仅集成/双客户端覆盖（范围说明，不写实镜像 PASS）；其余为文档/索引收尾。
- **最终结论**：**内网 GA 可提请审批**（残余风险 §6 1–10 需发布责任人书面接受）；**公网 GA BLOCKED**；无不一致产物证据。
