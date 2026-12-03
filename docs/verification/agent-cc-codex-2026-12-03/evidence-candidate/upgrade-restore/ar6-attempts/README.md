# AR-6 演练调试阶段证据（非最终结论）

本目录保留 head16 路径在最终 PASS 之前的失败/中止尝试（新 run ID，未覆盖旧证据），
用于说明修复迭代与失败原因，均**不得当作 PASS**。最终 head16 PASS 证据在
`../ar6-a-20261203T122837Z/`；候选包最终结论以新 RC 复跑目录为准。

主要失败点（按时间顺序，已全部修复）：

1. `put_http_403`：fixture 旧式上传 PUT 缺少 CSRF 头（已加）。
2. `oauth token form`：fixture HTTP 客户端未实现 form 编码（已加）。
3. `manual 模式发布不产生审批`：manual 的 work.publish 审批在“首次公开”而非版本发布；
   fixture 改为 publish + PATCH visibility public（已修）。
4. `停写窗口仍接受写入`：旧统计把备份脚本重启应用后的成功写入算进停写窗口；
   改为以应用容器 `StartedAt` 为窗口边界（停写期接受=0，重启后另记 RPO 丢失项）。
5. `oldTicket=404`：登录签发票据需同会话 Cookie 兑换；fixture 改用 owner Cookie 观察。
6. `未知 head 负控 grep`：篡改 head 值时先把 99 写成 18 导致报错文案不同；已改为 99。
7. `preview ticket=200`：预览票据必须在预览 origin 兑换；fixture 增加 preview base。
8. `NEG.disabled_login`/元组解包：fixture 负控代码缺陷（已修）。

候选包（head17 调试）尝试同样保留在本目录：

- `ar6-b-20261203T123300Z` / `ar6-b-20261203T123422Z`：早期 fixture 变量未加花括号/元组解包问题，安装后即中止。
- `ar6-b-20261203T123540Z`：全部检查 PASS，但清理顺序导致 TLS 边车占用的 2 个
  网络在 `network rm` 时未删；已在最终脚本改为先删 TLS 容器再删网络，并由
  `../ar6-b-20261203T124030Z/` 重跑确认 residualNetworks=0。

head19 新 RC（acee7b8）首次尝试：`ar6-b-20261203T131026Z` 在候选 restore 时仍传
`--owner-cookie-file`，新包已移除该参数而 fail-closed 拒绝（exit 2）。已按新包行为改为
只读快照自动核对、不再传 owner cookie；重跑 `../ar6-b-20261203T131351Z/` PASS。

task-10 已消费审批负控调试：`ar6-b-20261203T144852Z` 首次加入 consumed 审批后，
负控响应体错误码按顶层 `code` 解析而实际为 `{"error":{"code":...}}`，且作品可见性
读取未解 `work` 包；3 项 FAIL 后修正 fixture（仅解析层），重跑
`../ar6-b-20261203T145325Z/` PASS（负控 25/25，含 approval_cancel 与 approval_consumed）。
