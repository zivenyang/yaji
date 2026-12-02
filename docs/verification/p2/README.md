# P2 质量证据（QA / task-6）

本目录保存 **P2 严格 e2e、镜像 e2e、迁移演练、负向控制** 的原始证据。
证据只对记录在 `metadata.txt` 的 `gitCommit` 有效；**旧 run 的 PASS 不复用**，
每次验收必须新 runId、新目录（脚本会拒绝复用已存在目录）。

## 脚本与覆盖

| 脚本 | 模式 | 覆盖 | 隔离 |
|---|---|---|---|
| `scripts/p2-e2e.sh` | live / `--dry-run` / `--self-verify` | HTTP+MCP 10 类场景（公开/内部 Issue、评论、所有者生命周期、管理员治理边界、举报、通知、归档/下架/隔离/申诉、Agent-only MCP、破坏性计数/Web 语义） | 默认拒绝开发实例：必须显式 `YAJI_E2E_BASE_URL`+`YAJI_E2E_EXPECT_INSTANCE_ID`+origin allowlist；或 `YAJI_E2E_ISOLATED=1` 自建一次性 docker PG+RustFS+本地 yajid 随机端口/随机实例 ID |
| `scripts/p2-mirror-e2e.sh` | live / `--dry-run` / `--self-verify` | 受控 origin 下的 proxy 冷/热缓存命中、ETag 304、manifest/dist、写 405、无 Cookie/Authorization 转发、purge 401/200、private/takedown 404/410+purge、origin 不可达 stale、未知包 502、dist 损坏 502、外域重定向 502、sync 增量/tombstone/断网可读、health/status | 受控 origin + 镜像均 127.0.0.1 随机端口，缓存目录在临时目录；不连数据库 |
| `scripts/p2-migration-drill.sh` | live / `--dry-run` / `--self-verify` | P1 库（0001→0012+旧 report fixture）→ 真实迁移器 0013（行数/映射/内部理由/时间戳/feedback drop/DB 约束/触发器/幂等）；空库 0001→0013；pg_dump→pg_restore；0013 失败整体回滚 | 自建一次性 PG（随机端口/随机库 `yaji_p2_drill_*`/结束 `docker rm -fv`）；默认拒绝开发库名 |
| `scripts/p2-negative-controls.sh` | live / `--dry-run` / `--self-test` | 旧路由/旧 MCP 工具、私密泄漏（reporter/internalReason）、镜像转发凭据、迁移漏 drop、P1-only 产品 stub、坏镜像 stub、默认拒绝开发实例/缺参数/复用旧证据、伪造 PASS 审计、负控自身可失败 | 同上；受控 stub 仅监听 127.0.0.1 |

所有门禁默认 **fail-closed**：FAIL/SKIP/BLOCKED 任一存在时严格模式非零；SKIP 永不计 PASS。

## 证据目录结构

```text
docs/verification/p2/<runId>/<tag>/          # tag = e2e|mirror|migration|negative
  run.log            # 原始全量输出（含每条 PASS/FAIL/SKIP 与原因）
  metadata.txt       # gitCommit/启动时间/baseUrl/实例 ID/证据目录/工具版本
  result.txt         # result=PASS|FAIL|SKIP|BLOCKED|SELF-CHECK-PASS|SELF-VERIFY-PASS 等 + 计数
  checks.txt         # 已执行检查 ID（与 result 的 checks 数核对，防漏项）
  actions/*.json|meta  # 每条断言的脱敏响应/状态/路径
  origin-requests.json # 镜像 e2e：受控 origin 记录的回源请求（不含 Cookie/Authorization 值）
```

共享 runId 用法（把同一轮的 4 个门禁放同一目录）：

```bash
YAJI_P2_RUN_ID=20261201T1230-final YAJI_E2E_ISOLATED=1 bash scripts/p2-e2e.sh
YAJI_P2_RUN_ID=20261201T1230-final bash scripts/p2-mirror-e2e.sh
YAJI_P2_RUN_ID=20261201T1230-final bash scripts/p2-migration-drill.sh
YAJI_P2_RUN_ID=20261201T1230-final bash scripts/p2-negative-controls.sh
```

脚本不保存 Cookie/CSRF/Bearer/密码/镜像管理 token 原值；证据响应递归脱敏。

## 自检 / 负控（不依赖产品实现）

```bash
bash scripts/p2-e2e.sh --dry-run            # 语法/依赖/92 项检查清单均已实现
bash scripts/p2-e2e.sh --self-verify        # 11 类合成错误（旧路由/旧工具/隐私/假 PASS…）必须被检出
bash scripts/p2-mirror-e2e.sh --dry-run
bash scripts/p2-mirror-e2e.sh --self-verify # 10 类镜像错误（转发凭据/写未拒绝/ETag/…）必须被检出
bash scripts/p2-migration-drill.sh --dry-run
bash scripts/p2-migration-drill.sh --self-verify   # 真实 PG：漏 drop/漏迁移必须被检出
bash scripts/p2-negative-controls.sh --dry-run
bash scripts/p2-negative-controls.sh        # 13 个负控用例全部按预期
```

## 当前基线（P2 最终验收）

- **runId：** `20261201T1535-final`
- **证据 gitCommit：** `e7a4527911e54f78133f0b27cedb55477f913fce`（QA 最终脚本提交；四个门禁与自检均在此提交上运行）
- **runtime 冻结 SHA：** `834ef75`（lead 冻结；e7a4527 相对 834ef75 仅 `scripts/p2-e2e.sh` 变化，
  `git diff --stat 834ef75..e7a4527 -- backend/internal/api backend/internal/issues backend/internal/reports backend/internal/policy backend/internal/mirror backend/cmd web/src` 为空）
- 旧 runId（1230/1245/1250/1300/1315/1420/1500 等）已全部作废并删除，不作为最终证据。

| 门禁 | 目录 | 结果 | PASS | FAIL | SKIP/BLOCKED | 说明 |
|---|---|---|---|---|---|---|
| 严格 e2e（隔离栈 HTTP+MCP 10 类场景） | `20261201T1535-final/e2e/` | **PASS** | 101 | 0 | 0 | 含 openCount 值断言、owner 管理 scope（HTTP feedback-only 403 无副作用 / publish 成功）、匿名 cursor 隐私 fail-closed、private 作品举报 decide 404、admin hidden/effective-internal 治理 404 |
| 镜像 e2e（受控 origin proxy/sync） | `20261201T1535-final/mirror/` | **PASS** | 40 | 0 | 0 | 冷/热缓存、ETag 304、stale、private/takedown purge、写 405、不转发 Cookie/Authorization、sync 增量/tombstone/断网可读、health/status |
| 迁移演练（一次性隔离 PG） | `20261201T1535-final/migration/` | **PASS** | 57 | 0 | 0 | P1 库→0013、空库 0001→0013、备份恢复、0013 失败整体回滚 |
| 负向控制（13 用例） | `20261201T1535-final/negative/` | **PASS** | 13/13 按预期 | 0 | 0 | 旧路由/工具、私密泄漏、镜像转发凭据、迁移漏 drop、P1-only/坏镜像 stub、默认拒绝、伪造 PASS 审计、负控自身可失败 |
| 自检（四脚本 `--dry-run`） | `20261201T1535-selfcheck/` | **PASS** | 4/4 | 0 | — | 语法/依赖/实现清单 |
| 负控自检（`--self-verify`） | `20261201T1535-selfverify/` | **PASS** | 检出 11/10/9 类 | 0 | — | e2e 11 类合成错误、mirror 10 类、migration 9 类（真实 PG） |

复跑方式：`git checkout e7a4527`（runtime 代码与 834ef75 相同）后按上文命令执行；证据目录
`<runId>/<tag>/` 已含 `run.log`/`metadata.txt`/`result.txt`/`checks.txt`/`actions/`。

## 已知偏差/裁决记录

- 治理通知（takedown/restored/quarantined/appeal_decided）：由 `1526eaf` 补齐通知触发。
- 严格 JSON 未知字段：由 `ac33a5a` 全局映射 `400 unknown_field`。
- `fixedVersionId`：lead 裁决与 P1 固定版语义一致（不存在/不属于本作品 → `404 version_not_found`；存在但不合格 → `409 invalid_state`），契约已同步。
- WorkCard Issues 字段：lead 裁决以嵌套 `issues{enabled,visibility,openCount}` 为准（P2 破坏性变更），`docs/api-contract.md` 已同步。
