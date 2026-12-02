# P3 门禁执行记录（2026-12-02 UTC）

本目录只记录 lead 实际执行的命令与退出码；未执行的命令不在此登记。

| 门禁 | 命令 | 退出码 | 证据 |
|---|---|---|---|
| 基础质量 | `make verify` | 0 | `make-verify.log` |
| 架构严格路由 | `cd backend && YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1` | 0 | `make-verify.log` 内 |
| 集成（隔离 PG/RustFS） | `YAJI_TEST_ISOLATION=1 bash scripts/test-integration.sh` | 0 | `test-integration.log`；完整输出另见 `docs/verification/p1-remediation/integration-runs/p3-lead2-20261202042346/` |
| 冒烟（seed 实例） | `make smoke` | 0 | `make-smoke.log` |
| Docker 冒烟 | `bash scripts/docker-smoke.sh`（PROJECT=yaji） | 0 | `docker-smoke.log` |
| P3 严格 e2e | `BASE_URL=http://127.0.0.1:28091 YAJI_DATABASE_URL=... bash scripts/p3-e2e.sh` | 0 | `../p3-e2e/final-20261202T041945Z/summary.txt`（176 PASS） |

说明：docker-smoke 的完整 `yaji-smoke` 需要显式 `YAJI_SMOKE_ALLOWED_ORIGINS`/`YAJI_SMOKE_EXPECT_INSTANCE_ID`；首次未设置导致只跑了 35 项容器检查，设置后 36/36 PASS 且完整 smoke 52 PASS。日志保留真实输出。
