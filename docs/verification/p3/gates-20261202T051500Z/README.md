# P3 最终门禁执行记录（2026-12-02 UTC）

被测提交：`5f39aa4`（P3 评审整改后）。本目录日志由 lead 实际执行并原样保存；日志中不含 Cookie/CSRF/Bearer/密码/个体访客字段。

| 门禁 | 命令 | 退出码 | 日志 |
|---|---|---|---|
| 基础质量 | `make verify` | 0 | `make-verify.log` |
| 架构严格路由 | `YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1` | 0 | `make-verify.log` |
| 集成（隔离 PG/RustFS） | `YAJI_TEST_ISOLATION=1 bash scripts/test-integration.sh` | 0 | `test-integration.log`；完整输出 `docs/verification/p1-remediation/integration-runs/p3-final3-20261202051000/`（metadata gitCommit=5f39aa4） |
| 冒烟（seed 实例） | `make smoke` | 0（PASS 53/FAIL 0） | `make-smoke.log` |
| Docker 冒烟 | `bash scripts/docker-smoke.sh`（PROJECT=yaji） | 0（容器 40/0 + 完整 smoke 53/0） | `docker-smoke.log` |
| P3 严格 e2e | `bash scripts/p3-e2e.sh` | 0（PASS 178/FAIL 0/SKIP 0） | `../p3-e2e/final6-20261202T051206Z/summary.txt` |
