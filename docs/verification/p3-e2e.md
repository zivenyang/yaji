# P3 运营统计验证记录（2026-12-02）

**结论：** P3 严格 e2e 真实通过（**176 PASS / 0 FAIL / 0 SKIP，退出码 0**）；架构守卫、P3 单测、P3 HTTP/MCP 集成测试、stats 聚合/清理集成测试、Web 单测与 typecheck 均真实通过。

- 工作目录：`.agents/worktrees/p3-analytics`（分支 `p3-analytics`）
- 目标实例：`http://127.0.0.1:28091`（`YAJI_E2E_EXPECT_INSTANCE_ID=yaji-local`，独立库 `yaji_p3_e2e`）
- 证据目录：`docs/verification/p3-e2e/final-20261202T041945Z/`
  - `summary.txt`（逐项 PASS）、`env.txt`（不含任何凭据/密码）、`responses/`（脱敏 API/MCP/CSV）、`aggregate*.log`、`cleanup*.log`、`build-cli.log`
- 时间口径：`YAJI_E2E_NOW=2026-12-02T04:19:45Z`（UTC）

## 1. 严格 e2e（`scripts/p3-e2e.sh`）

```bash
BASE_URL=http://127.0.0.1:28091 \
YAJI_DATABASE_URL='postgres://yaji:***@127.0.0.1:55432/yaji_p3_e2e?sslmode=disable' \
YAJI_E2E_EXPECT_INSTANCE_ID=yaji-local \
YAJI_E2E_OUT="$PWD/docs/verification/p3-e2e/final-20261202T041945Z" \
bash scripts/p3-e2e.sh
# 退出码 0；PASS=176 FAIL=0 SKIP=0 cleanupFail=0
```

覆盖（均为真实 HTTP/MCP/SQL/CLI，非法断言不降级）：

1. 登录/注册 owner、admin、其他用户；admin 由隔离库 SQL 提升并重新登录。
2. 创建公开作品 + 固定版本 → 发布 → 公开；另建从未公开 private 作品。
3. 匿名 Web 详情（`X-Yaji-Surface: web` + 同源 Origin/Referer）：A 重复、B、C 共 3 位访客 → `work.view`=3、`viewers`=3；A/search 重复被 30 分钟窗口去重；来源 feed/search/user 各 1。
4. owner 打开详情不计、MCP `yaji_get_work` 与 `X-Yaji-Surface: agent` 详情不计；owner 下载不计 install。
5. 同一 UA 同日下载两次 → `version.install`=1、`installers`=1；预览票据首次兑换 → `version.preview`=1。
6. Fork/Issue/评论/点赞/收藏关系写入；CLI `-mode aggregate -now <UTC>` 聚合：日表十项指标 `3|3|1|1|1|1|1|1|1|1`、版本表、来源表、`works` 计数对账。
7. 幂等重跑结果一致；`/api/me/analytics` 7/30/90 与 `/api/works/{id}/analytics` 7/30/90 均校验 series 长度、UTC 连续日、零填充、`totals` 与 series 求和一致、`dataThrough`=UTC 今日、缓存头 `private, no-store` + `Vary`。
8. 迟到事件：SQL 直接写入 3 天前发生、`recorded_at` 晚于上次聚合的事件 → 重新聚合回算 views 4、viewers 4、`works.view_count`=4，来源 `external:news.example.com`（只存域名，无 URL）。
9. `showInstallCount=false`：匿名 `/stats` `installs=null`、`views=null`、`installCountVisible=false`，公开详情不显示安装量；owner 仍见 `installs=1`、`views=4`。
10. 权限矩阵：admin 公开作品 200、从未公开 private 404；owner private 200；其他用户公开 403、private 404；匿名 401；admin `/api/admin/analytics` 200、非管理员 403/401；`/healthz` 只含聚合摘要。
11. CSV：固定 13 列、UTF-8 无 BOM、按 work_id/day 升序、账户 14 行 + 表头、作品 7 行 + 表头、`Content-Disposition: yaji-analytics-7d.csv`、权限与 JSON 一致。
12. MCP：OAuth 2.1 PKCE（owner/other/仅 `yaji:social`）；tools/list 含两个只读 P3 工具；账户/作品统计与 HTTP 同数字；越权 `forbidden` + `nextSteps`；非法 range `invalid_range`；缺 `yaji:read` 返回 `insufficient_scope` + `nextSteps`。
13. cleanup：`-mode cleanup -dry-run` 不删除 40 天事件/25 个月日表、不写 baseline；真实执行后 30 天事件与去重行删除、40 天日聚合保留、25 个月日表删除且 views=6 并入 baseline、works 计数不变。
14. 隐私审计：16 份响应/CSV 与聚合/清理日志无 `visitor_key/actor_id/UserAgent/IP/原始 URL`；DB `analytics*` 表无 IP/UA/Referer/URL 列；referrers 只含冻结枚举或 `external:<domain>`。

### 失败即非零（负控）

| 场景 | 结果 |
|---|---|
| 严格模式缺 `BASE_URL`/`YAJI_DATABASE_URL` | `SKIP ...` + 退出码 **2**（不产生 PASS） |
| 非严格模式缺环境 | 明确 SKIP，退出码 0，PASS=0（不冒充通过） |
| `YAJI_E2E_EXPECT_INSTANCE_ID` 不匹配 | 打印实际/期望实例与响应上下文，退出码 **1** |
| 任一步 HTTP/SQL/JSON/CSV 断言不符 | `die` 打印步骤、请求、脱敏响应后退出码 **1** |

## 2. 门禁命令真实结果

| 命令 | 结果 |
|---|---|
| `cd web && pnpm test` | 151 tests / 151 pass / 0 fail / 0 skip（含 `tests/analytics.test.ts` 8 项） |
| `cd web && pnpm typecheck` | exit 0 |
| `cd backend && go test ./internal/architecture ./internal/api -run "P3\|TestServerRoutesMatchContract" -count=1` | exit 0（无 DB 环境时既有 `TestP3AnalyticsHTTPAndMCP` 显式 SKIP） |
| `YAJI_TEST_DATABASE_URL=... YAJI_TEST_S3_ENDPOINT=http://127.0.0.1:59000 go test ./internal/api -run TestP3AnalyticsHTTPAndMCP -count=1` | PASS（0.77s，真实 PG + S3） |
| `YAJI_TEST_DATABASE_URL=... go test ./internal/stats -run "TestAggregateAndReconcile\|TestCleanupRetentionAndBaseline" -count=1` | 2/2 PASS |
| `YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1` | exit 0（P3 路由与契约差集 0） |
| `bash -n scripts/p3-e2e.sh` | exit 0 |
| `make verify` | exit 0（gofmt/go vet/go build/short tests/strict architecture/web typecheck/web tests 全通过） |

## 3. P3 新增测试

- `scripts/p3-e2e.sh`：严格端到端门禁（缺环境/缺工具严格非零；先校验实例 ID 再发凭据；默认拒绝非 localhost 数据库；证据脱敏）。
- `web/tests/analytics.test.ts`：range 白名单、null→`—` 百分比、UTC 日期、recent 倒序、来源 external 标签、空状态、转换率、数字格式化。
- `backend/internal/architecture/p3_analytics_guard_test.go`：P3 路由 ⇄ 契约双向一致、`read_analytics` 策略与权限矩阵、统计输出无个体访客字段、CSV 列冻结、stats worker 失败不 panic/不阻断；每项带负控自测。
- `backend/internal/api/p3_analytics_unit_test.go`：P3Tools 名称/scope/schema、DispatchP3Tool 未授权/缺参/未知工具、P3ErrorNextSteps 与通用 nextSteps、响应结构无个体访客字段。

浏览器证据由 P3 Web 负责人另外提供：`docs/verification/p3-browser/`（账户/作品看板 1440/390/320、明暗、中英、空状态、公开安装量隐藏）。

## 4. 未由本轮覆盖

- 完整 `make test-integration` / `make smoke` / `make docker-smoke`：本轮只直接运行了 P3 相关真实集成测试（`TestP3AnalyticsHTTPAndMCP`、stats 聚合/清理），未重建整套 docker 隔离栈。
- 浏览器视觉走查截图不是本脚本产物，见上方 `p3-browser/`。

## 5. 残余风险

- 严格 e2e 会执行全局 `cleanup`（删除库内 >30 天事件、>24 个月日聚合）并写入测试用户/作品/审计/OAuth client；只能对隔离/一次性库运行（脚本默认拒绝非 localhost DB）。
- e2e 依赖实例已启用 `registration`（或提供 `YAJI_E2E_USER/ADMIN/OTHER`）、analytics worker/CLI 配置、preview 服务与 S3；本记录使用 28091 独立栈（预览 28092）。
- `cleanup` 为跨作品全局操作；在与其他测试共享的库上运行前需确认无他人 >30 天测试数据。
- Web 单测只覆盖纯函数；页面视觉/交互（1440/390/320、明暗、中英）仍由独立浏览器证据负责。
