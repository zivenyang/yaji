# P4 GA 复评整改 run 20261202T125700Z-remediation

- 候选代码：785d18c + 未提交整改（208 项 dirty；clean SHA 待 lead 冻结）
- 隔离：独立 yaji-p4-* compose project/一次性容器；结束零残留；未触碰 project yaji
- 归档：CANDIDATE.txt / MANIFEST.sha256（1095 文件、89 原始 .log）/ EVIDENCE-INDEX.md
- 正向门禁：make-verify PASS(0)、gate-selfcheck PASS(0，24 检查)、fresh-e2e PASS(0，49)、security PASS(0，102)、load PASS(0，19)、docker-smoke PASS(0，8)、browser PASS(0，484)、log-redaction PASS(0，9)、P1 standalone PASS(0，65/0/0/2SKIP)、P2 standalone PASS(0，102/0/0)、P3 standalone PASS(0，179/0/0)、P2 migration drill PASS(0，60/0/0)
- 动态负控：YAJI_SMOKE_FULL=0 被 docker-smoke 严格校验判失败（neg-full0 run PASS 9/0）
- BLOCKED：clean 签字 SHA（待 lead 提交）；正式介质 frontend 镜像（release-ops 重建，当前用 yaji-frontend:p4-redactfix id 42a4023c… 验证）；本轮 test-integration 未重跑；其它 owner P0/P1 整改证据待复评
