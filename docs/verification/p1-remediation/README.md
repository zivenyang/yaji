# QA 整改证据（P1-05 / P1-06 / P1-12）

日期：2026-12-01（UTC）。对应评审：`docs/review/p1-independent-review-remediation.md`。旧 PASS 证据作废，本目录只收录整改后的可重放证据。

## P1-05 e2e 门禁真实性与脱敏

- `scripts/p1-e2e.sh` STRICT 改为 fail-closed：
  - 仅允许 SKIP `N09.5`（Issues/P2）与 `N10.5`（物理旧对象审计）；
  - 缺管理员凭据（`ADMIN_CREDENTIALS_MISSING`）、非白名单 SKIP、PEND、FAIL、证据写失败、动作证据缺失、清理失败，任一即非零；
  - 必须显式 `YAJI_E2E_ALLOWED_ORIGINS` + `YAJI_E2E_EXPECT_INSTANCE_ID`；目标 origin 不在 allowlist / 实例 ID 不符 / 输出目录已存在或不可写，均 exit 2；
  - 每动作一条 `actions/<ID>.json` 脱敏证据；`/pv/<token>` 与 `/api/transfers/downloads/<token>` 整段遮蔽；同时校验票据 `expiresAt` TTL（1s–2h）与撤回后预览/下载票据 404/403。
- 负向控制：`scripts/p1-e2e-negative-controls.sh`，5 个 case 全部按预期非零：
  - wrong-admin-password → `ADMIN_CREDENTIALS_MISSING`；
  - unreachable-target → `实例不可达`；
  - wrong-body-stub → `INSTANCE_SESSION_INVALID`；
  - unwritable-evidence → `EVIDENCE_WRITE_FAILED`；
  - origin-not-allowlisted → `allowlist 拒绝`。
  证据：`negative-controls/<runId>/`。
- 正向：隔离实例 28094/28095（当前 build，全新 DB `yaji_p1_remediation` / bucket `yaji-p1-remediation`）`YAJI_E2E_STRICT=1` →
  **PASS 64 / FAIL 0 / PEND 0 / SKIP 2（66 项），exit 0**；证据 `e2e-run3/`（66 条动作证据）。
- 历史脱敏：清理 4 个含裸票据路径的旧证据文件，详见 `evidence-sanitization.md`；二次扫描无裸 token。

## P1-06 隔离默认

- `scripts/test-integration.sh` 重写：
  - 未显式 `YAJI_TEST_ISOLATION=1` 默认拒绝（exit 2 `ISOLATION_REQUIRED`）；
  - 隔离模式创建一次性 docker project/网络/PostgreSQL/RustFS、随机端口/随机凭据、专属最小权限 DB+bucket，跑完销毁；
  - 建桶、容器创建、清理任一失败均非零；输出目录唯一 `integration-runs/<runId>/`（run.log/metadata/result）。
- `cmd/yaji-smoke`：新增 `YAJI_SMOKE_ALLOWED_ORIGINS` + `YAJI_SMOKE_EXPECT_INSTANCE_ID` preflight；清理失败计 FAIL；只停用 `smoke-*` 临时账号，绝不触碰共享 seed 账号（admin/linjian/mingjing），实测 smoke 52/0 后 admin 仍可登录。
- `scripts/p1-isolation-negative-controls.sh`：6/6 通过（test-integration 默认拒绝、external 缺 allowlist、smoke 缺 allowlist/错 allowlist/错实例 ID、e2e 输出目录复用）；证据 `isolation-negative-controls/`。
- 隔离集成测试实测：临时 project/网络/随机端口/自建 bucket 成功。整改后的最终串行全量（独立库 `yaji_it_final`/桶 `yaji-it-final`）为 **22 包 ok、0 FAIL、exit 0**（见 `lead-final/integration.log`）。

## P1-12 事件维度与留存

- `backend/internal/analytics`：
  - `work.view` 去重固定 work 维度（`analytics_seen.version_id` 恒空；A/A/B 同 30 分钟槽只计 1），原始事件仍保留具体版本；
  - 登录访客键只用 `userId + UTC 日期`（不混 IP/UA）；匿名仍按 IP/UA+日期；
  - `Cleanup(now, retention)` 只删 `analytics_events` / `analytics_seen`，不触碰 works 计数；
  - 单测：`go test ./internal/analytics` 绿（含跨版本去重、登录键、Cleanup 参数/计数）。
- install 语义（评审裁决）：仅完整 200 GET 成功写出字节才计数；206/304/HEAD/4xx/5xx/写失败不计；去重 visitor+work+version+UTC 自然日；owner/admin 排除。
  - 三入口（票据 / 包 dist / Registry dist）与 Range/304/写失败不阻断分发测试：
    `backend/internal/api/p1_analytics_integration_test.go`（待 agent-7 接线后转绿）。
- 清理命令：`backend/cmd/yaji-analytics-cleanup`（lead 批准位置），默认 `-retention 30d`；
  运行测试 `scripts/p1-analytics-cleanup-check.sh`（一次性 PG，插入 40 天前/今天数据，断言旧删新留、works 不变），证据 `analytics-cleanup-runs/<runId>/`。

## 最终门禁（2026-12-01 05:51Z，全部绿）

一次性串行执行脚本：`bash scripts/p1-final-gates.sh`（隔离 Docker project `yaji-p1`，实例 `yaji-docker`，不触碰共享库/开发实例）。
证据目录：`docs/verification/p1-remediation/final-gates/20261201055128-52405/`

| 门禁 | 原始结果 | 日志 |
|---|---|---|
| `make verify` | PASS / exit 0；Go vet/build/test 全过；Web tests 122/122 | `verify.log` |
| e2e strict | **PASS 64 / FAIL 0 / PEND 0 / SKIP 2（66 项），exit 0**；66 条动作脱敏证据 | `e2e.log` + `e2e/` |
| e2e 负控（错误 admin/错误正文/证据不可写/未授权 origin） | 5/5 按预期非零 | `e2e-negative.log` + `e2e-negative-controls/` |
| 隔离默认负控（共享目标/错误实例/输出复用） | 6/6 拒绝 | `isolation-negative.log` |
| smoke | **PASS 52 / FAIL 0 / exit 0** | `smoke.log` |
| isolated test-integration | **PASS / exit 0**（一次性 docker project/独立网络/随机端口/专属 DB+bucket，21 包 ok；含 P1-12 三入口与 304/写失败语义） | `integration.log` |
| docker-smoke（重建后的 P1 栈） | **PASS 36 / FAIL 0（内含 yaji-smoke PASS 52/0），exit 0** | `docker-smoke.log` |

额外运行测试：
- `YAJI_TEST_ISOLATION=1 bash scripts/p1-analytics-cleanup-check.sh` → PASS（40 天前删、今天留、works 不变），证据 `analytics-cleanup-runs/`；
- 历史证据脱敏：`evidence-sanitization.md`，二次扫描无裸 token；
- 修复前红 → 修复后绿对照：隔离集成首跑 7 个非 QA 用例红（P0-02/WIP 中间态，`integration-runs/` 首跑日志），最终门禁全绿。

> 说明：最终 e2e 运行在一次性 `yaji-p1` Docker 栈（标准端口/新卷/seed 16 作品 19 版本）上；此前的本地 DB 曾被他方清理脚本误删（环境操作，非产品缺陷），因此最终证据统一落在一次性栈上，不再依赖本地 scratch DB。原始日志均保留，旧 PASS 不复用。

## 最终门禁（lead，整改冻结后）

冻结 commit：`7c7fd17`（代码）+ 最终证据提交。全部命令在新库/新桶/新栈执行，旧 PASS 不复用。

| 门禁 | 结果 | 证据 |
|---|---|---|
| `make verify` | **exit 0**（Go 全包；Web 122/122、typecheck、build） | `lead-final/verify-final.log` |
| 全量集成（独立 `yaji_it_final`/`yaji-it-final`，无并发测试） | **exit 0，22 包 ok** | `lead-final/integration.log` |
| `make smoke`（8098 新实例/新库/新桶） | **PASS 52 / FAIL 0，exit 0** | `lead-final/smoke.log` |
| `YAJI_E2E_STRICT=1`（allowlist+实例 ID+新证据目录） | **PASS 64 / FAIL 0 / PEND 0 / SKIP 2，exit 0**（仅白名单 N09.5/N10.5） | `lead-final/e2e-summary.txt` |
| `p1-e2e-negative-controls.sh`（错误 admin 等 5 例） | **5/5 均按预期非零**（含 `ADMIN_CREDENTIALS_MISSING`） | `lead-final/negative-controls.log` |
| `docker-smoke`（整改后重建镜像 `453076ee13eb`/`5a7d767b2b63`，project `yaji-p1`） | **PASS 36 / FAIL 0**（内含 yaji-smoke 52/0），exit 0 | `lead-final/docker-smoke.log`；`p1-docker-bringup.md §8` |
| 隔离负控（test-integration/smoke/e2e） | **6/6 通过** | `isolation-negative-controls/` |
