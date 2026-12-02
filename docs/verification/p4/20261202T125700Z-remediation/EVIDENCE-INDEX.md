# P4 GA 证据索引（20261202T125700Z-remediation）

- 候选元数据：`CANDIDATE.txt`（Git HEAD/dirty、runner SHA256、镜像 ID）
- 文件清单：`MANIFEST.sha256`（含原始 .log/截图，可用 `shasum -a 256 -c` 复核）
- 生成时间：2026-12-02T13:29:39Z

| gate | result | exitCode | pass | fail | checksLines | evidence |
|---|---|---|---|---|---|---|
| browser | PASS | 0 | 484 | 0 | 484 | `browser/` |
| docker-smoke | PASS | 0 | 8 | 0 | 8 | `docker-smoke/` |
| fresh-e2e | PASS | 0 | 49 | 0 | 49 | `fresh-e2e/` |
| gate-selfcheck | PASS | 0 | 24 | 0 | 24 | `gate-selfcheck/` |
| isolated-stack-p1 | FAIL | 0 | 4 | 1 | 5 | `isolated-stack-p1/` |
| isolated-stack-p1b | PASS | 0 | 5 | 0 | 5 | `isolated-stack-p1b/` |
| isolated-stack-p2final | PASS | 0 | 5 | 0 | 5 | `isolated-stack-p2final/` |
| load | PASS | 0 | 19 | 0 | 19 | `load/` |
| log-redaction | PASS | 0 | 9 | 0 | 9 | `log-redaction/` |
| security | PASS | 0 | 102 | 0 | 102 | `security/` |

## 关键原始日志（已入库或可按 MANIFEST SHA 取回）
- `browser/logs/browser.log`
- `browser/logs/docker-compose.log`
- `browser/logs/web-build.log`
- `browser/logs/yajid.log`
- `browser/run.log`
- `docker-smoke/logs/compose-up.log`
- `docker-smoke/logs/docker-compose-ps.log`
- `docker-smoke/logs/docker-compose.log`
- `docker-smoke/logs/docker-smoke.log`
- `docker-smoke/logs/inner-validation.log`
- `docker-smoke/logs/seed.log`
- `docker-smoke/run.log`
- `fresh-e2e/logs/docker-compose.log`
- `fresh-e2e/logs/live-mirror.log`
- `fresh-e2e/logs/p2-e2e.log`
- `fresh-e2e/logs/p2-mirror-e2e.log`
- `fresh-e2e/logs/p3-e2e.log`
- `fresh-e2e/logs/yaji-smoke.log`
- `fresh-e2e/logs/yajid.log`
- `fresh-e2e/run.log`
- `fresh-e2e/sub-suites/mirror/fresh/mirror/run.log`
- `fresh-e2e/sub-suites/p2/fresh/e2e/cleanup.log`
- `fresh-e2e/sub-suites/p2/fresh/e2e/run.log`
- `fresh-e2e/sub-suites/p3-e2e/aggregate-idempotent.log`
- `fresh-e2e/sub-suites/p3-e2e/aggregate-late-idempotent.log`
- `fresh-e2e/sub-suites/p3-e2e/aggregate-late.log`
- `fresh-e2e/sub-suites/p3-e2e/aggregate.log`
- `fresh-e2e/sub-suites/p3-e2e/build-cli.log`
- `fresh-e2e/sub-suites/p3-e2e/cleanup-dry-run.log`
- `fresh-e2e/sub-suites/p3-e2e/cleanup.log`
- `gate-selfcheck/logs/cases.log`
- `gate-selfcheck/logs/neg-full0.log`
- `gate-selfcheck/run.log`
- `isolated-stack-p1/run.log`
- `isolated-stack-p1b/run.log`
- `isolated-stack-p2final/run.log`
- `load/logs/docker-compose.log`
- `load/logs/load.log`
- `load/logs/yajid.log`
- `load/run.log`
- `log-redaction/logs/app-scan.log`
- `log-redaction/logs/app.log`
- `log-redaction/logs/compose-up.log`
- `log-redaction/logs/docker-compose.log`
- `log-redaction/logs/errorpath-scan.log`
- `log-redaction/logs/frontend-all.log`
- `log-redaction/logs/frontend-errorpath.log`
- `log-redaction/logs/frontend-scan.log`
- `log-redaction/logs/frontend.log`
- `log-redaction/run.log`
- `make-verify/run.log`
- `p1-p1.log`
- `p1-standalone/cleanup.log`
- `p1-standalone/run.log`
- `p2-migration-drill/migration/run.log`
- `p2-migration-drill/migration/sql/fixtures.log`
- `p2-migration-drill/migration/sql/migrate-0013-rerun.log`
- `p2-migration-drill/migration/sql/migrate-0013.log`
- `p2-migration-drill/migration/sql/migrate-base.log`
- `p2-migration-drill/migration/sql/migrate-empty.log`
- `p2-migration-drill/migration/sql/migrate-fail.log`
- `p2-migration-drill/migration/sql/migrate-restored.log`
- `p2-migration-drill/migration/sql/psql.log`
- `p2-standalone-final/run.log`
- `p2-standalone.log`
- `p3-standalone-attempt1.log`
- `p3-standalone-attempt1/build-cli.log`
- `p3-standalone.log`
- `p3-standalone/aggregate-idempotent.log`
- `p3-standalone/aggregate-late-idempotent.log`
- `p3-standalone/aggregate-late.log`
- `p3-standalone/aggregate.log`
- `p3-standalone/build-cli.log`
- `p3-standalone/cleanup-dry-run.log`
- `p3-standalone/cleanup.log`
- `security/logs/SEC-CONFIG-NO-DB.log`
- `security/logs/SEC-CONFIG-PUBLIC-INSECURE.log`
- `security/logs/SEC-CONFIG-SHORT-SESSION.log`
- `security/logs/docker-compose.log`
- `security/logs/govulncheck.log`
- `security/logs/pnpm-audit.log`
- `security/logs/security-http.log`
- `security/logs/yajid.log`
- `security/logs/zipboundary.log`
- `security/run.log`
- `standalone-p2-final/p2/e2e/cleanup.log`
- `standalone-p2-final/p2/e2e/run.log`
- `standalone/p2/e2e/cleanup.log`
- `standalone/p2/e2e/run.log`
