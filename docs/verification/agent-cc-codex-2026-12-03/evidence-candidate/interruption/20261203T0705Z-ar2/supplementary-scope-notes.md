# 补充观察（任务范围外）：complete 在途进程退出后的完成代次占用

- 观察时间：2026-12-03 07:40–07:45 UTC（提交 `3c18e122c534f1491e38aa6d98d9374d3299990b`，与本次正式证据同一 HEAD）
- 隔离方式：同一 `ga-isolated-stack.sh`/`ga-lib.sh` 隔离栈（独立 compose project，随机端口/卷/库/桶），SIGKILL 后重启同一实例；两套临时栈均已 `down -v`，container/volume/network 无残留。
- 与正式证据的关系：**本文件不属于 task-7 的四项必跑断言，未计入 `checks.txt`/`result.json`**；正式证据仍为 `result.txt` 的 PASS=57/FAIL=0。此处仅登记读取代码与手工复现发现的残余风险，供 lead 决定是否另立任务。

## 现象

1. **带 MCP `_meta.idempotency_key` 调用 complete（常规写路径）**：整个工具执行被包在幂等事务中。在 complete 的最终 `uploads → uploaded` 事务中 SIGKILL yajid，重启后 DB 中 `uploads` 仍为 `pending`、`completion_id` 为空（claim 与终态未提交一起回滚），同一 uploadId + 同一幂等键重试成功。与正式证据 S2C（消费在途 SIGKILL）行为一致。
2. **不带幂等键调用 complete**（工具 schema 中 `idempotency_key` 为可选）：complete 先提交 claim 短事务（写入 `completion_id` + `completion_expires_at = now + YAJI_UPLOAD_TTL`，默认 1h），随后在最终终态事务中被 SIGKILL。重启后复现：
   - DB：`pending|ucm_912a42k462m10h08m5e0|2026-12-03 07:44:21.848983+00`（claim 已提交、终态未提交）；
   - 同 uploadId 重试 complete（同参数、无幂等键）：MCP 返回 `isError=true, code="processing"`（“另一个 complete 正在处理中，请先查状态”）；
   - 该占用直到 `completion_expires_at` 到期（默认 1h）前不会自动释放；代码中没有启动时/后台回收对 `completion_id` 超期件的清理（`completePutGrantUpload` 只在请求内错误路径 `releaseClaim`）。
   - 客户端可先 `yaji_get_upload_status` 观察到 pending/处理中，但无法立即续办。

## 判定

- task-7 明确要求的是「**上传完成槽位后、complete/消费前**杀掉 yajid」，该场景正式证据 PASS；上述窗口是 complete 已进入处理之后，属**范围外残余风险**，不改变本次 PASS 结论。
- 但 ROOT-CAUSE-AND-FIX-PLAN §2.2/§4 AR-2 的「complete/消费在途」「请求取消后未提交的代次可安全接管」在**不带幂等键**路径上值得 lead 裁决：可考虑（a）要求新模式 complete 必须带幂等键，或（b）启动/后台清扫超过处理期或完成代次租约的 `completion_id`，并补一条进程级回归。
- 复现命令要点：隔离栈 + `complete` 不带 `_meta.idempotency_key` + 在 `update uploads set status='uploaded'` 前注入 `pg_sleep`，SIGKILL；重启后同参数重试。全过程只使用已脱敏的 uploadId/UCID，无凭据写入。

## 后续（2026-12-03 07:55Z，task-11/AR2-FIX）

上述缺口已由 lead 在工作树修复：`uploads_putgrant.go` 使用短租约 `YAJI_UPLOAD_COMPLETION_LEASE`（默认 2m）；`app.Build` 启动时 `ReleaseAllCompletionClaims` 清退上一进程遗留 claim；`cmd/yajid` 每 30s 清退过期 claim。进程级复核见 [`20261203T-ar2fix-0810Z/`](../20261203T-ar2fix-0810Z/)：S1C 在真实隔离栈上复现“无幂等键 complete 终态事务中 SIGKILL”，重启后启动清退日志 `count=1`、DB 立即 `pending|<none>`、原 uploadId 立即重试成功、唯一版本、`transfer.upload_complete=1`/`version.create=1` 无重复审计；原 57 项 0 回归（67 PASS / 0 FAIL）。
