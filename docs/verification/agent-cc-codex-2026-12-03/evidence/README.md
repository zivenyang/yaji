# 证据说明

- `cc/`、`codex/`：各六个阶段的脱敏 stream-json/JSONL 转录，以及 Agent 结果 JSON。
  - `*.sanitized.jsonl`：工具名、参数、返回/错误摘要；capability URL 已脱敏；不含 Bearer/Cookie/密码。
  - `result-*.reconstructed.json`：业务完成后客户端在最终摘要阶段停驻，未写结果文件；由转录 + DB 只读查询重建，文件内 `reconstructed:true`。
- `server/adapter-serve.log`：上传适配器启动/就绪日志（仅字节载体，不含凭据）。
- `../artifacts/`：v1.0.0/v1.0.1 包、输入/期望、diff、修复包，可用于最小复现。
- 原始未脱敏会话与隔离栈 state 仅在 `/tmp/yaji-agent-verify-2026-12-03/` 与隔离栈目录，未提交。
- 脱敏检查（仅证据 JSONL）：`grep -rlE 'access_token|refresh_token|eyJhbGci|/api/transfers/downloads/[A-Za-z0-9_-]{20,}|oauth/authorize\?response_type' docs/verification/agent-cc-codex-2026-12-03/evidence/*/*.jsonl` 应为空。
