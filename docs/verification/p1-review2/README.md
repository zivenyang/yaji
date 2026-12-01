# P1 二轮整改 QA 门禁证据（R-05 / Q-01 / Q-02 / N-03）

日期：2026-12-01（UTC）。依据：`docs/review/p1-review2-remediation.md`（外审 REJECT `6093923d`）。
本目录只收录二轮整改后的可重放证据；上一轮 PASS 不复用。

## R-05 写前拒绝（P0）

- `scripts/p1-e2e.sh`：
  - 在任何带凭据/写请求前执行 preflight：严格解析 `YAJI_BASE_URL`（拒绝 userinfo、路径、query、fragment、非 http(s)），按解析后 origin 校验 `YAJI_E2E_ALLOWED_ORIGINS`，无凭据请求 `GET /api/auth/session` 校验 `instance.id == YAJI_E2E_EXPECT_INSTANCE_ID`；
  - 失败立即 `exit 2`，不登录、不创建/上传；错目标/错实例均有明确标记（`TARGET_PARSE_REJECTED` / `ISOLATION_INSTANCE_MISMATCH` / `SESSION_UNREADABLE` / `TARGET_REDIRECTED`）。
- `scripts/docker-smoke.sh`：
  - 强制 `YAJI_DOCKER_SMOKE_PROJECT` + `YAJI_DOCKER_SMOKE_EXPECT_INSTANCE_ID`；
  - 用 `docker port ${project}-frontend-1 80/tcp` / `-app-1 8089/tcp` 与实际 BASE/PREVIEW URL 端口比对；
  - 首条带凭据请求前无凭据读 session 校验实例；错 project/错端口/错实例均 exit 2 且零 HTTP 写；
  - `YAJI_SMOKE_FULL=auto` 无 Go 时改为 FAIL（正式门禁不允许 SKIP 冒充）。
- `Makefile verify`：scrub 全部 `YAJI_TEST_*` DSN 环境并设置 `YAJI_DISABLE_INTEGRATION=1`，禁止 verify 跑集成；集成统一走 `scripts/test-integration.sh` 一次性隔离栈。

### 红→绿证据（哨兵，零认证/零写）

- RED（修复前）：`red/wrong-instance-e2e.log` + 哨兵记录显示错实例 ID 下仍发生 **2× POST /api/auth/login、11× POST /api/works**。
- GREEN（修复后）：`green/`/`negative-controls/<runId>/e2e-wrong-instance/` 显示 exit 2，仅 1 个无凭据 `GET /api/auth/session`，POST/login=0。
- 负控脚本：`scripts/p1-review2-negative-controls.sh` 6/6 PASS：
  1. e2e 错实例 ID：exit 2，零 POST/login；
  2. e2e 解析后错误目标（带路径）：零请求拒绝；
  3. docker-smoke 错 project：哨兵零请求；
  4. test-integration 仅遗留 `YAJI_TEST_DATABASE_URL`（无 isolation）：exit 2，DSN 哨兵零连接；
  5. Q-01 产品错误 SKIP/必跑缺失：外层非零；
  6. 脚本执行位/直接入口。

## Q-01 集成门禁真实性

- `scripts/p1-test-log-check.py` + `scripts/p1-required-tests.txt` + `scripts/p1-allowed-env-skips.txt`：
  - 必跑测试名必须出现 `--- PASS`，缺失/被 SKIP → 非零；
  - 非白名单 SKIP → 非零；
  - `--- SKIP/FAIL` 中出现 `kind_pending` / `invalid_artifact` / `unsupported_kind` / `no_stable_version` / `未接线` / `PENDING` → 非零；
  - 空日志/无 PASS 行 → 非零；`--selftest` 覆盖 clean/missing/required-skip/product-error-skip/unknown-skip/allowed-env-skip。
- `scripts/test-integration.sh` 在 go test 后强制运行日志检查；`YAJI_TEST_INJECT_PRODUCT_ERROR=1` 注入产品错误 SKIP 时外层必须非零。
- 首次隔离集成捕获真实失败 `TestP1UploadQuotaAndExpiredObjectCleanup`（清理后 409/404 语义），owner（agent-7）按 S-02 修正；随后捕获 `TestNameClaimTx`（A-05 测试夹具时钟），owner（agent-3）修正。
- 最新隔离集成：`integration-runs/review2-full6-<ts>/` **go test PASS + Q-01 门禁 PASS**（PASS=935，SKIP=3 均为 LDAP 环境型白名单，FAIL=0；必跑 31 个全部 PASS）。

## Q-02 STRICT 清理判定与票据负控

- 清理判定前移：`finalize_cleanup` 在严格汇总/退出前执行，清理失败计入 `CLEANUP_FAILED`，不再被 EXIT trap 吞掉。
- N11.5：公开票据先以**同 URL/同 Cookie/同授权**证明预览与下载均可兑（200 + 有字节），再撤回，再用同 URL/授权验证 404/403。
- N11.6：新增“无效/伪造票据始终拒绝”真实负控（预览 `/pv/<bogus>` 与下载 `/downloads/<bogus>` 均 404/403）。

## N-03 入口/卷清理/证据卫生

- e2e/docker-smoke/test-integration 增加执行位；final gates 直接执行 `./scripts/p1-e2e.sh`。
- `test-integration.sh` 使用 `docker rm -fv`，记录容器匿名卷并在清理后逐一核验删除；清理失败/残留 → 非零。
- e2e 收尾扫描证据目录中的裸票据路径/查询 token/敏感 key，命中即 `EVIDENCE_FAIL`；文件权限固定 0644/0755；历史未脱敏材料只保留脱敏后副本。

## 最终门禁（代码冻结，2026-12-01 09:32Z，全绿）

- 冻结代码：HEAD `c882d82`（生产内容=`80d03ac`）；一次性 Docker project `yaji-p1`，新卷/迁移 1..11/seed 16 作品 19 版本，实例 `yaji-docker`；镜像 `yaji-app:local 55b8fbae74ba`、`yaji-frontend:local 5f5a2751320d`。
- 串行脚本：`bash scripts/p1-final-gates.sh`；证据目录：`docs/verification/p1-remediation/final-gates/20261201093208-55641/`

| 门禁 | 原始结果 | 日志 |
|---|---|---|
| make verify | PASS / exit 0；Go vet/build/test 全过；Web tests 131/131 + typecheck + build | `verify.log` |
| e2e strict | **PASS 65 / FAIL 0 / PEND 0 / SKIP 2（67 项），exit 0**；67 条动作脱敏证据 | `e2e.log` + `e2e/` |
| e2e 负控（错误 admin/错误正文/证据不可写/不可达/未授权 origin） | 5/5 按预期非零 | `e2e-negative.log` |
| 二轮负控（R-05 错实例/错目标/错 project/遗留 DSN/产品错误/Q-01 注入） | 6/6 按预期拒绝，零认证/零写 | `review2-negative.log` |
| 隔离默认负控 | 6/6 拒绝共享/未授权目标 | `isolation-negative.log` |
| smoke | **PASS 52 / FAIL 0 / exit 0** | `smoke.log` |
| Q-01 注入产品错误 | **非零（exit 1）符合预期**，日志门禁判 FAIL | `q01-injection.log` |
| isolated test-integration | **PASS / exit 0**；Q-01 必跑 31 个全 PASS，PASS=935，SKIP=3（LDAP 环境型白名单），FAIL=0 | `integration.log` + `integration-runs/final-20261201093208-55641/` |
| docker-smoke（FULL=1，最终镜像） | **PASS 36 / FAIL 0（内含 yaji-smoke 52/0），exit 0** | `docker-smoke.log` |

补充：Q-01 首次隔离集成曾真实捕获产品/测试问题（上传过期语义、`TestNameClaimTx` 夹具时钟），分别由 agent-7/agent-3 修正后复跑绿；N04.3 按 A-06 新契约接受 auto 模式审批队列 409 `manual_mode_disabled`。

> 不得复用 45af72d/8c55235/6093923 旧 PASS。
