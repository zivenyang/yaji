> **2026-12-02 独立评审 REJECT `704a318`：** 本文记录旧候选 final7 历史证据，不能作为当前整改的合并依据；整改后门禁见 [p3-remediation/README.md](p3-remediation/README.md)。

# P3 运营统计验证记录（2026-12-02 最终）

**结论：** P3 严格 e2e 真实通过（**179 PASS / 0 FAIL / 0 SKIP，退出码 0**）；`make verify`、架构严格路由、`make test-integration`（隔离 PG/RustFS）、`make smoke`、`make docker-smoke` 均退出码 0。浏览器证据见 `docs/verification/p3-browser/`；门禁日志见 `docs/verification/p3/gates-20261202T051500Z/`。

- 工作目录：`.agents/worktrees/p3-analytics`（分支 `p3-analytics`）
- 被测提交：`5910f23`（P3 评审整改后；证据提交在其后，仅新增证据/文档）
- e2e 实例：`http://127.0.0.1:28091`（`YAJI_E2E_EXPECT_INSTANCE_ID=yaji-local`，独立库 `yaji_p3_e2e`）
- e2e 证据：`docs/verification/p3-e2e/final7-20261202T052219Z/`（`summary.txt`、`env.txt`、`responses/`、`aggregate*.log`、`cleanup*.log`、`build-cli.log`）
- e2e 时间口径：UTC；`dataThrough` 为最后成功聚合日

## 1. 严格 e2e（`scripts/p3-e2e.sh`）

```bash
BASE_URL=http://127.0.0.1:28091 \
YAJI_DATABASE_URL='postgres://yaji:***@127.0.0.1:55432/yaji_p3_e2e?sslmode=disable' \
YAJI_E2E_EXPECT_INSTANCE_ID=yaji-local \
YAJI_E2E_OUT="$PWD/docs/verification/p3-e2e/final7-20261202T052219Z" \
bash scripts/p3-e2e.sh
# 退出码 0；PASS=179 FAIL=0 SKIP=0 cleanupFail=0
```

覆盖（真实 HTTP/MCP/SQL/CLI，失败即非零，不降级）：

1. 注册/登录 owner、admin、其他用户；admin 由隔离库 SQL 提升并重新登录；OAuth PKCE owner/other/受限 scope Bearer。
2. 创建公开作品 + 固定版本 → 发布 → 公开；另建从未公开 private 作品。
3. 匿名 Web 详情（`X-Yaji-Surface: web` + 同源 Origin/Referer）：A 重复、B、C 共 3 位访客 → `work.view`=3、`viewers`=3；A/search 重复被 30 分钟窗口去重；来源 feed/search/user 各 1。**C 使用 `X-Yaji-Referrer-Source: user` + 详情页自身 Referer**，验证 SPA 真实来源提示覆盖；owner/MCP/Agent 详情不计。
4. 同一 UA 同日下载两次 → `version.install`=1、`installers`=1；owner 下载不计；预览票据首次兑换 → `version.preview`=1；Fork/Issue/评论/点赞/收藏关系写入。
5. CLI `-mode aggregate -now <UTC>` 聚合：日表十项指标、版本表、来源表、`works` 计数对账；幂等重跑一致。
6. `/api/me/analytics` 与 `/api/works/{id}/analytics` 的 7/30/90：series 长度、UTC 连续日、零填充、totals 与 series 求和、`dataThrough`、`private, no-store` + `Vary`；**植入 10 天前版本/来源日数据后断言 range=7d 不含范围外数据**（评审阻塞修复回归）。
7. 迟到事件：SQL 写入 3 天前发生、`recorded_at` 晚于上次聚合的事件 → 回算 views/viewers、`works.view_count` 对账；来源 `external:news.example.com` 只存域名。
8. `showInstallCount=false`：匿名 stats `installs/views=null`、`installCountVisible=false`，公开详情不显示安装量；owner 仍见真实值；恢复开关。
9. 权限矩阵：admin 公开作品 200、从未公开 private 404；owner private 200；其他用户公开 403、private 404；匿名 401；admin `/api/admin/analytics` 200、非管理员拒绝；`/healthz` 只含聚合摘要。
10. CSV：固定 13 列、UTF-8 无 BOM、work_id/day 升序、零填充、权限与 JSON 一致、文件名正确。
11. MCP：tools/list 含两个只读 P3 工具；账户/作品统计与 HTTP 同数字；越权 `forbidden` + `nextSteps`；非法 range `invalid_range`；缺 `yaji:read` 返回 `insufficient_scope` + `nextSteps`。
12. cleanup：dry-run 不删除/不写 baseline；真实执行删除 30 天事件与去重行、保留 40 天日聚合、删除 25 个月日表并在删除前并入 baseline、works 计数不变。
13. 隐私审计：响应/CSV/日志/数据库 P3 表无 `visitor_key/actor_id/IP/UA/原始 URL`；referrers 只含冻结枚举或 `external:<domain>`。0008 既有 `analytics_events` 仍按 P1 schema 保存 HMAC visitor_key 与 actor_id（raw user FK），P3 不新增、任何统计 API/CSV/MCP 不返回。

### 失败即非零（负控）

| 场景 | 结果 |
|---|---|
| 严格模式缺 `BASE_URL`/`YAJI_DATABASE_URL` | 打印 SKIP + 退出码 **2**（不产生 PASS） |
| 非严格模式缺环境 | 明确 SKIP，退出码 0，PASS=0 |
| `YAJI_E2E_EXPECT_INSTANCE_ID` 不匹配 | 打印实际/期望实例，退出码 **1** |
| 任一步 HTTP/SQL/JSON/CSV 断言不符 | `die` 打印步骤、请求、脱敏响应后退出码 **1** |

## 2. 全量门禁结果

| 命令 | 结果 | 证据 |
|---|---|---|
| `make verify` | exit 0 | `gates-20261202T051500Z/make-verify.log` |
| `YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture` | exit 0 | `make-verify.log` |
| `YAJI_TEST_ISOLATION=1 bash scripts/test-integration.sh` | exit 0（Q-01 全 PASS） | `gates-.../test-integration.log`；完整输出 `docs/verification/p1-remediation/integration-runs/p3-final4-20261202051707/`（gitCommit=5910f23） |
| `make smoke`（seed 实例 28093） | exit 0，PASS 53 / FAIL 0 | `gates-.../make-smoke.log` |
| `bash scripts/docker-smoke.sh`（PROJECT=yaji） | exit 0，容器检查 40 / FAIL 0 + 完整 smoke 53 / FAIL 0 | `gates-.../docker-smoke.log` |
| `bash scripts/p3-e2e.sh` | exit 0，PASS 179 / FAIL 0 / SKIP 0 | `docs/verification/p3-e2e/final7-20261202T052219Z/` |
| `cd web && pnpm test` | 155/155 pass（含 P3 analytics/view-source 单测） | `make-verify.log` |

## 3. 浏览器与真实来源链路

- 截图 14 张：1440/390/320、明暗、中英、空状态、公开安装量隐藏/显示，见 `docs/verification/p3/README.md` 与 `docs/verification/p3-browser/`。
- 真实浏览器（CDP，普通 Chrome UA、禁用缓存、匿名）从 `/?q=P3` 点击作品卡进入详情：详情请求携带 `x-yaji-surface: web` + `x-yaji-referrer-source: search`，数据库事件 `work.view|search`；随后打开 `/works/{id}/issues` 不增加 views。证据：`docs/verification/p3-browser/source-tracking.md`。

## 4. 残余风险 / 未覆盖

- 浏览器截图不是全交叉：320 仅浅色英文、390 仅深色中文；未做真实屏幕阅读器、Safari/Firefox、公网 HTTPS 走查。
- P3 日表只保留 24 个月；对更早的迟到事件，worker 不再回算（设计取舍，原始事件 30 天/日表 24 个月）。
- 关系表计数按聚合时快照；7 天前日期上的 hidden/deleted 变更不会追溯改写（与「按天聚合」一致）。
- e2e `cleanup` 是全局清理，只能对隔离库运行；脚本默认拒绝非 localhost DB。
- 未做 P4 GA、SPA 专用预览、实时大屏、第三方 SDK、跨实例遥测、公开浏览量。
