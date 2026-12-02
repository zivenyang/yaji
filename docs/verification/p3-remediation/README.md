# P3 独立评审整改证据（2026-12-02）

## 结论

- 独立评审对象：`704a318`（运行时冻结 `5910f23`）。
- 独立评审结论：**REJECT**，列 A1–A7、S1–S4、V1–V4、T1/T2、C1、O1。
- 本整改候选：`5c1884a`（代码/测试/文档；证据随后提交）。
- 本目录只记录**整改后自测门禁**；**不是**独立复评签署，合并前仍需由独立评审重放并重新签署。

## 逐项整改

| 编号 | 整改 | 回归证据 |
|---|---|---|
| A1 | 聚合只处理**离散**最近 30 天 ∪ 仍存续 raw 日期；新增 `raw_retained`/`covered_through`。raw 已清理的 work/day 只增量并入 `covered_through` 后新事件并刷新关系计数；cleanup 删除 raw 前先置 `raw_retained=false`，且只删 `recorded_at` 早于最近成功聚合 run 开始的事件。 | `TestRemediationLatePartialAndRelations`、`TestCleanupKeepsLateEventRecordedAfterLastAggregate` |
| A2 | 不再依赖“上次聚合开始后新事件”水位；最近 30 天 ∪ 所有仍存续 raw 日期均重算，长事务提交后的旧日事件下一轮可见。 | `TestRemediationLatePartialAndRelations` 的 watermark-only 日 |
| A3 | 聚合/清理共用 advisory lock `77802132`；cleanup 的日表转移改为 `delete ... returning` 同一批行入 baseline；状态与删除同事务。 | `TestAggregateAndCleanupShareLock`、`TestCleanupRetentionAndBaseline` |
| A4 | 配置拒绝“日聚合保留期 < raw + lookback”的不安全组合；旧 `yaji-analytics-cleanup` 不再迁移，检测到 P3 schema 退出 2。 | `TestP3AnalyticsRejectsUnsafeRetention`；旧 CLI 实测 exit 2 |
| A5 | `-dry-run` 跳过迁移，`stats.Cleanup` 只读事务、不写 job 状态；raw/s表均不改。 | `TestCleanupRetentionAndBaseline` dry-run + CLI 实测 |
| A6 | 每轮固定覆盖最近 30 天关系日；raw 完整时整日重建、raw 已清理时刷新关系计数，P2 存量/隐藏/删除可收敛。 | `TestRemediationLatePartialAndRelations` |
| A7 | 日表/版本/来源与成功水位同一事务提交；状态写失败整体回滚（`TestAggregateRollsBackDailyWhenStateWriteFails`）；对账失败只降级状态、不假 ok。 | 上述测试 + CLI 失败演练 |
| S1 | P3 JSON/CSV 统一要求 `yaji:read`；social-only Bearer 403；Cookie owner 规则不变。 | P3 API 集成测试 social token 三入口 |
| S2 | 匿名先鉴权再查作品；登录非 owner 的 private 与不存在统一 404 同一 message。 | P3 API 集成测试 private/missing 对照 |
| S3 | 外站来源拒绝 IPv4/IPv6 字面量；聚合 SQL 把旧坏值归一 direct；nginx 对统计路由关闭 access log。 | `TestReferrerSourceRejectsIPLiterals`；容器日志实测无统计路由行 |
| S4 | 两个统计 MCP 工具绕过写幂等/快照；0015 清理旧候选已写入的幂等行。 | P3 API 集成测试同键换参数、MCP 数字 range invalid_params |
| V1 | 计浏览的详情读取强制 `cache:no-store`；真实 Chrome 非 owner 从 Issue 返回详情，请求携带 `x-yaji-surface:web`，raw `work.view` 0→1；单独 Issue 访问 0。 | `browser/notes.md`、`browser/v1-issue-detail.mjs` |
| V2 | Studio 作品设置新增真实“公开安装量”控件，PATCH `showInstallCount`；真实 Chrome 切换后 API `showInstallCount=false`，UI 显示“仅自己/管理员可见”，随后恢复。 | `studio-show-install-count-1440.png`、`browser/notes.md` |
| V3 | 只有点击目标为 `/works/$workId` 同 tab 详情时才保存待消费来源；Studio/Issue/出站/新窗口/中键清空；直达回退 direct。 | `web/tests/view-source.test.ts` |
| V4 | 总览文案明确“按日去重后求和”；空状态改为“数据截至”；图表峰值取真实最大值；移除前端 SemVer 重排并保留服务端排序；拒绝非 JSON 统计包络。 | `web/tests` 155 PASS；typecheck/build |
| T1 | e2e 强校验 `YAJI_E2E_STRICT` 只能 0/1；拒绝复用已有证据目录；校验连接库名与 P3 schema；空响应目录不再算通过；补 IPv6 审计。 | `YAJI_E2E_STRICT=typo` 实测 exit 2；final e2e |
| T2 | 统计错误矩阵改用真实匿名 client；MCP 数字 range 断言 invalid_params；CSV 标题公式注入单测；MCP 统计 objectId 取 work.id。 | P3 API 集成测试 |
| C1 | 鉴权早退补 `private,no-store`+`Vary`；MCP range 只接受字符串；CSV 危险前缀前置 `'`；objectId 修正。 | 集成/单测；`TestSafeCSVTextFormulaInjection` |
| O1 | 后端镜像构建并安装 `/app/yaji-analytics`；实测容器内可执行。 | `docker exec yaji-app-1 /app/yaji-analytics -h` |

## 门禁（候选 `5c1884a`）

| 门禁 | 结果 | 证据 |
|---|---|---|
| `make verify` | exit 0；Go/严格路由/Web 155/155 | `gates-20261202T0754Z/make-verify.log` |
| `YAJI_TEST_ISOLATION=1 make test-integration` | exit 0；隔离 PG/RustFS；清理 0 | `gates-.../test-integration.log`；`../p1-remediation/integration-runs/p3-remediation2-final-20261202075214/`（gitCommit=5c1884a） |
| `bash scripts/p3-e2e.sh` | exit 0；**PASS 179 / FAIL 0 / SKIP 0** | `../p3-e2e/remediation2-final-20261202T075358Z/`（testedHead=5c1884a） |
| `make smoke` | PASS 53/0 | `gates-.../make-smoke.log` |
| `bash scripts/docker-smoke.sh` | 容器 40/0 + 完整 smoke 53/0 | `gates-.../docker-smoke.log` |
| CLI dry-run / 旧命令 | dry-run exit 0 且只读；旧命令 P3 schema exit 2 | 本文件/CLI 实测 |
| 镜像内 CLI | `/app/yaji-analytics -h` 可执行 | 本目录说明 |

## 未完成 / 风险（不得写成 PASS）

- **独立复评未进行**；本目录不能替代独立签署。
- A1 对“raw 已清理后 >30 天迟到事件”的 viewers/installers 采用新增 raw 的 distinct 近似，可能与历史访客重叠而**略高**；精确去重需要更长 seen/访问者账本，本轮未做。事件数、版本/来源、works lifetime 仍按增量并入。
- A6 仅保证最近 30 天；更早历史关系变化不会自动回溯。
- T2 仍有断言强度缺口（真实代理链路、完整 CSV 每格、MCP 错误矩阵），T1 的“服务端构建 SHA”仍靠外部记录，不是脚本内自证。
- V3 仅有单元/静态覆盖；真实浏览器前进/后退、修饰键、外站返回未全矩阵。
- V4 未做 320/390 × 主题 × 语言全交叉截图；V2 仅桌面 1440 截图。
