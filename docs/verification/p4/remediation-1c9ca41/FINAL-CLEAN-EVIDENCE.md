# 整改候选 clean SHA 证据说明

- 产品代码：`1c9ca41`
- 发布脚本修复：`e49f34a`
- 文档/状态：`a97b17c`
- 本文件所在证据目录：`docs/verification/p4/remediation-1c9ca41/`

## 已验证（本轮）

- `make verify`（Go 1.27.4）：PASS exit 0
- `YAJI_TEST_ISOLATION=1 test-integration`：PASS（`docs/verification/p1-remediation/integration-runs/remediation-final/`）
- `ga-docker-smoke.sh`：PASS 8/8（本目录 `docker-smoke/`）
- 完整默认 Alpine 离线包：`dist/yaji-release-0.1.0-ga-arm64.tar.gz`（319MB，SHA256 `5457fe…`）；隔离安装 + `verify-install.sh` PASS 15/0（本目录 `release-package/`）
- 发行 compose + TLS PostgreSQL（verify-full）public readiness：PASS 200（本目录 `public-tls-healthz.json`、`public-tls-release-compose.log`）

## 未完成/避免误读

- 原 QA 大数据批 `20261202T125700Z-remediation/` 的 `CANDIDATE.txt` 记录的是整改中 dirty 工作树；本文件是 clean 候选的 delta 说明，不重写原批次。
- P1-01 升级失败自动回退的隔离故障注入仍未执行；成功路径旧包→P4→旧→P4 有证据。
- 历史 0015 备份的 22 缺 blob/92 无制品/11 公开影响版本仍需数据所有者处置；`verify-storage` 已 fail-closed 列出。
- manual 审批与 mirror healthy 已由 `TestAgentFirstPublicApproval` 与 `p2-mirror-e2e` 覆盖；发行介质现场组合未单独截图。
