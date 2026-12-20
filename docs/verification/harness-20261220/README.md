# 跨客户端协作验收 · 2026-12-20

在 `main@25599ea` 上应用本次工作区改动，使用工具契约 v13、迁移 `0035_issue_evidence.sql`。验收只在临时实例上执行，未部署到共享环境。

## Claude Code 交给 Codex

[真实运行的脱敏记录](handoff.json)包含六项检查结果。Claude Code 2.1.318 和 Codex CLI 0.173.0 使用同一临时雅集账号、不同 OAuth 客户端，两端均使用 `publish` 用途。两份委托包含同一份官方 Skill。第二个客户端没有第一个工作目录、原对话或任何目标 ID。

| 检查 | 实际结果 |
| --- | --- |
| `draft`、`registered` | Claude Code 读取官方指南，创建虚构周报的私有 1.0.0 草稿，登记一个仅发版任务。此时只有 `start` 步骤 |
| `separateOAuth`、`rediscovered` | 清理第一个目录后，Codex 独立登录，查询本人任务列表、单条任务和动作预览，随后调用一次推进工具 |
| `sameTask`、`private` | 作品、固定版本、摘要和任务均保持一致。推进后只有 `start`、`publish`。同一操作有发版成功和任务快照校验审计。作品保持私有，未申请公开，匿名访问固定版本返回 404 |

报告中的 `calls` 来自共享实例截至各阶段结束时的成功操作，因此 Codex 的列表包含首阶段的六次调用。判定第二阶段时脚本只核对新增调用。任务按委托停在发版后，不自动结束。临时实例已清理。

首次三轮 Claude Code 登录和发现成功，但没有执行雅集业务调用，未产生交接目标。最终验收限定了 Claude Code 的可用工具，显式加载官方 Skill 并指明先核对身份，使用客户端自己的工具完成全部业务操作。记录反映一次成功交接，不能据此推断其他模型配置的首次成功率。可按[真实客户端验收入口](../../../scripts/agent-client-e2e/README.md#一个私有任务由两款客户端接力)复跑。脱敏报告不保留凭据、正文或原始转录。

## 本地检查

- `make verify` 通过，含接入包一致性、Go 编译和静态检查、契约与架构守卫、Web 类型检查、217 项 Web 测试和构建。`python3 -B scripts/agent-client-e2e/test_handoff.py` 的两项离线判定测试通过。
- `YAJI_TEST_ISOLATION=1 bash scripts/test-integration.sh` 通过，运行编号 `20261220021521-89937`，隔离 PostgreSQL 与 RustFS 清理正常。运行日志中有 834 项顶层 Go 测试通过。未配置独立 LDAP 环境，三项 Mock LDAP 协议测试跳过。迁移验证包括从 0034 升级后保留旧版证据且不推断问题归属。
- `TestActionPreviewHandoff` 对比 HTTP 会话和两个 OAuth 客户端的实际返回，覆盖两版私有发版、首次公开审批、公开作品发版、审批替换、修改后拒绝、失败证据与普通关闭、转私后旧链接失效。`TestActionPreviewApprovalDrift` 验证审批期间扫描结果改变时拒绝生效。
- Playwright 使用临时 Vite 与模拟 API 核对 Web 交互，覆盖私稿发版、409 后重新核对、整件公开待审提示、无效修复版禁用、普通关闭后保留失败记录。三类请求都携带快照和幂等键。浏览器未连接真实服务。并蒂莲的安装、个人用例和离线恢复不在本次雅集验收范围内。
