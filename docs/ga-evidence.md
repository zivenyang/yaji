# 雅集 P4 GA 复评整改证据（qa-e2e / task-12）

> 本文件只登记 **本轮复评整改在独立隔离栈上重新产生** 的证据；不复用旧 PASS。SKIP 不计 PASS；未执行写 NOT RUN；环境/实现缺失写 BLOCKED。
>
> **候选代码：** `785d18c`（工作树含各角色整改未提交改动，`git status` 208 项；**不是 clean 签字 SHA**，clean SHA 由 lead 提交后冻结）。全部运行使用独立 `yaji-p4-*` compose project 或一次性 PG/容器；未触碰 project `yaji`；运行结束零残留。
>
> **Run：** `docs/verification/p4/20261202T125700Z-remediation/`；归档清单 `CANDIDATE.txt`（Git/runner SHA256/镜像 ID）、`MANIFEST.sha256`（1095 文件/89 个原始 .log，可用 `shasum -a 256 -c` 复核）、`EVIDENCE-INDEX.md`。负控 run：`20261202T125700Z-remediation-neg-full0/`。

## 门禁结果（本轮整改后重跑）

| 门禁 | 状态 | 退出码 | 命令 | 证据 |
|---|---|---|---|---|
| G01 `make verify` | **PASS** | 0 | `PATH=/tmp/go1.27.4/bin:$PATH make verify` | `make-verify/`（13:28:40 完成；Go 1.27.4） |
| gate-selfcheck（P1-03 负控） | **PASS** | 0 | `bash scripts/ga-gate-selfcheck.sh --with-docker` | `gate-selfcheck/`（24/24：空 checks/提前退出/必跑缺失/SKIP/计数伪造/清理失败/原始凭据/子进程假 PASS/原子落盘/静态禁止吞失败 + **真实 docker 动态负控**） |
| 动态负控 `YAJI_SMOKE_FULL=0` | **PASS（负控检出）** | 0 | `GA_DOCKER_SMOKE_NEG_FULL0=1 bash scripts/ga-docker-smoke.sh` | `20261202T125700Z-remediation-neg-full0/docker-smoke/`（`DOCKER-SMOKE-NEG-FULL0`/`DOCKER-SMOKE-INNER` PASS：FULL=0 的 SKIP 输出被严格校验判失败） |
| fresh 全链路 | **PASS** | 0 | `GA_RUN_ID=… bash scripts/ga-fresh-e2e.sh` | `fresh-e2e/`（49/49；p2/p3/mirror 子套件按 result/summary 计数校验；head=0016；leak pre/post=0） |
| 安全负控+依赖扫描 | **PASS** | 0 | `PATH=/tmp/go1.27.4/bin:$PATH bash scripts/ga-security.sh` | `security/`（102/102；govulncheck 0 可达、pnpm audit 0；HTTP 负控 76/0） |
| 容量压测 | **PASS** | 0 | `bash scripts/ga-load.sh` | `load/`（19/19；11 场景 SUMMARY pass=11 fail=0 校验） |
| docker-smoke | **PASS** | 0 | `GA_DOCKER_SMOKE_FRONTEND_IMAGE=yaji-frontend:p4-redactfix bash scripts/ga-docker-smoke.sh` | `docker-smoke/`（8/8；真实 rc=0 + 40/0 + 完整 smoke 53/0 + 无 SKIP；镜像 app=`yaji-app:local`、frontend=`yaji-frontend:p4-redactfix` id 42a4023c… revision 785d18c） |
| 浏览器矩阵 | **PASS** | 0 | `bash scripts/ga-browser.sh` | `browser/`（484/484；58 截图；0 CSP/console；真实 iframe：frame/OOPIF/隐藏前后截图差分 + ticket 直接渲染；Issue 详情含已知正文/评论；1440/390/320 × 明暗 × 中英 + 320 认证页组合 + Studio 新建对话框） |
| nginx/app 日志脱敏 | **PASS** | 0 | `GA_LOG_REDACT_FRONTEND_IMAGE=yaji-frontend:p4-redactfix bash scripts/ga-log-redaction.sh` | `log-redaction/`（9/9：合成 token/code/cookie/Bearer/Referer/UA/XFF 在 nginx access/error 与 app/preview/oauth 日志 0 命中；旧格式脏日志负控被检出；11 条白名单 access 行；502 错误路径无请求内容） |
| P1 独立 runner | **PASS（SKIP=2 明示）** | 0 | `YAJI_E2E_STRICT=1 YAJI_E2E_OUT=… bash scripts/p1-e2e.sh` | `p1-standalone/`：PASS 65 / FAIL 0 / PEND 0 / **SKIP 2（白名单 N09.5/N10.5，不计 PASS）**；N08.4 旧工具要求已删除、N11.5 撤回后票据失效真实通过 |
| P2 独立 runner | **PASS** | 0 | `YAJI_E2E_STRICT=1 … bash scripts/p2-e2e.sh` | `p2-standalone-final/`（PASS=102 FAIL=0 SKIP=0；证据 OAuth state 落盘前脱敏） |
| P3 独立 runner | **PASS** | 0 | `YAJI_E2E_STRICT=1 … bash scripts/p3-e2e.sh` | `p3-standalone/`（PASS=179 FAIL=0 SKIP=0；OAuth 按实际 scope 注册客户端） |
| P2 迁移 drill | **PASS** | 0 | `bash scripts/p2-migration-drill.sh` | `p2-migration-drill/migration/`（PASS=60 FAIL=0；硬编码 0013 head 改为从 migrations 动态计算） |

## P1-03 关闭要点（门禁不能再把未执行写成 PASS）

- `ga-lib.sh`：`ga_gate_finish` 统一做 ①脱敏前审计（原始 cookie/token/CSRF/Bearer → FAIL）②全文件脱敏 ③脱敏后复核 ④空 checks 硬失败 ⑤checks 行数 vs 计数以文件为唯一事实源重算 ⑥必跑 ID/最少 PASS 校验 ⑦清理后 `result.txt` 临时文件+mv 原子落盘；`ga_stack_down` 的 cleanup PASS/FAIL 在最终落盘前计入。
- `ga-docker-smoke.sh`：删除 `--build` 吞失败与 `DONE` 匹配；`YAJI_SMOKE_FULL` 固定为 1；内层日志必须真实出现 40/0 + 53/0 + “完整 yaji-smoke 通过”且无 SKIP；失败 rc 显式捕获；BLOCKED 不再被 trap 覆盖。
- `ga-fresh-e2e.sh`/`ga-security.sh`/`ga-load.sh`/`ga-browser.sh`：子命令真实 rc + 证据文件计数（fail=0/skip=0/pass≥min）双重校验；最终 PASS 前先 cleanup；必需 ID/最少 checks。
- `scripts/ga-gate-selfcheck.sh` 为上述行为的固定负控套件，并含真实 `YAJI_SMOKE_FULL=0` docker 动态负控。

## P1-09 关闭要点（证据/日志脱敏）

- fresh 的 cookie jar/登录响应只写 700 运行临时目录，gate 结束删除；证据只留非敏感 username/id 摘要。
- 后处理覆盖 cookie jar（Netscape 格式）、`Set-Cookie`、`X-CSRF-Token`、`Authorization Bearer`、query token/ticket/code/state、JSON csrfToken/access_token 等，并排除已 `<redacted>` 占位。
- 子 runner 证据源头脱敏：p2-e2e actions `path` 的 OAuth state/code 落盘前 `<redacted>`。
- nginx 白名单测试真实跑通（release-ops `yaji-frontend:p4-redactfix`，revision 785d18c）；旧格式脏日志负控证明扫描器可失败。

## BLOCKED / NOT RUN（不得写 PASS）

| 项 | 状态 | 原因/处置 |
|---|---|---|
| clean 签字 SHA | **BLOCKED** | 候选 `785d18c` + 208 项未提交改动（其他角色整改）；需 lead 提交后冻结 clean SHA，并在该 SHA 复跑 make verify/integration/全门禁 |
| 正式介质 frontend 镜像 | **BLOCKED（release-ops）** | `yaji-frontend:local` 仍是旧 nginx 模板（redaction/旧日志）；本轮用 `yaji-frontend:p4-redactfix`（id 42a4023c…）验证配置正确，最终介质需 release-ops 在 clean SHA 重新构建并给 digest |
| 隔离集成（test-integration） | **NOT RUN（本轮）** | 时间盒内未重跑；da865c6 曾 PASS 637/0/3SKIP，整改后需在 clean SHA 复跑（重点：migrate 测试/新 OAuth 收紧） |
| 其它 owner 的 P0/P1 | **BLOCKED（非 qa-e2e 范围）** | P0-01/P0-02/P1-01/P1-02/P1-04/P1-05/P1-06/P1-07/P1-08/P1-11 由 data-ops/release-ops/backend-platform 整改，需其证据与复评 |

## 复跑命令

```bash
export PATH=/tmp/go1.27.4/bin:$PATH
GA_RUN_ID=$(date -u +%Y%m%dT%H%M%SZ)-qa
bash scripts/ga-gate-selfcheck.sh --with-docker
bash scripts/ga-fresh-e2e.sh
bash scripts/ga-security.sh
bash scripts/ga-load.sh
GA_DOCKER_SMOKE_FRONTEND_IMAGE=yaji-frontend:p4-redactfix bash scripts/ga-docker-smoke.sh
bash scripts/ga-browser.sh
GA_LOG_REDACT_FRONTEND_IMAGE=yaji-frontend:p4-redactfix bash scripts/ga-log-redaction.sh
bash scripts/ga-evidence-bundle.sh "$GA_RUN_ID"
```
