# P1 历史证据脱敏清理（P1-05）

- 清理时间：2026-12-01T05:15Z（UTC）
- 范围：docs/verification/** 下可能含票据 URL/凭据的 JSON/meta/txt/md/log
- 规则：`/api/transfers/downloads/<token>`、`/pv/<token>/…`、query token 参数整段替换为 `<redacted>`；敏感 JSON key 值同步脱敏。

清理文件数：4

- docs/verification/intranet-acceptance-20261130/restore-results.json（1 处）
- docs/verification/p1-web-real/final-ui-report.json（1 处）
- docs/verification/p1-e2e/N11.3-last.json（1 处）
- docs/verification/p1-e2e/N11.2-last.json（1 处）

> 旧 PASS 证据已按评审作废；本清理只保留脱敏后的历史材料，不作为验收依据。
