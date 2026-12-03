# Codex 第一次 TLS 运行（保留，非最终结果）

- 时间：2026-12-03T06:38Z–06:47Z（UTC），独立 TLS 夹具，OAuth/业务闭环实际完成。
- 结果：`result.json` 为 FAIL（12/13），唯一失败项 `upload-multipart-put-grant`。
- 失败原因（**夹具证据启发式缺口，不是产品/客户端失败**）：
  Codex Agent 把字节 PUT 写入 `put-grant.sh` 脚本后调用 `/bin/bash ./put-grant.sh`，
  `commands.log` 中可见的命令只是脚本调用；旧启发式 `putCommandEvidence` 只看
  `-X PUT`/`urllib.request` 等字面量，未命中。独立 TLS edge 访问日志明确记录
  5 次 `PUT /api/transfers/ingress/... 200`，DB `upload_slots=4`、`grants=4`、
  v1.0.1 已发布，字节链路实际成功。
- 处置：validate.py 增加 `--edge-log`，把 edge 日志中每个 200 ingress PUT 计入
  客户端侧字节证据，并要求 200 PUT 次数 ≥ partCount；随后在全新 TLS 夹具上重跑
  Codex，最终结果见同级 `../codex/` 与 `../summary.md`。
