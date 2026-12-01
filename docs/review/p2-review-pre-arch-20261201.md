# 雅集 P2 独立预评审：架构 / 权限隐私 / 假 PASS（task-12）

**评审人：** agent-6（reviewer，只读；不改生产代码/测试/配置，不提交 git）
**日期：** 2026-12-01
**工作目录：** `.agents/worktrees/p2-issues-mirror`（分支 `p2-issues-mirror`）
**评审基线：** 契约冻结于 `3d8ef08`；实际评审代码为 **`aff5672`**（评审期间 lead/agent 持续提交：`da3ce5c … 662b9fd … 6c7da6b → fa6e226 → d73dd32 → aff5672 → 2488f76 → eb6c4bd → c450fcd → 3b3cbf5 → 145d020`）。**收尾时 HEAD=`145d020`**：`c450fcd` 修复 A2、部分修复 A4；`3b3cbf5` 修复 A1/A3/B3（含 3 个隔离 DB 集成回归）；`145d020` 补 A1/A3 的 e2e 断言并修迁移演练 PG init 竞态。`2488f76` docs-only、`eb6c4bd`/`145d020` QA 测试。证据目录与 SHA 的对应见 §C1。
**范围：** docs/publish-model-p2-plan.md、docs/api-contract.md、docs/architecture/policy-kernel.md、docs/architecture/policy-exceptions.md、docs/publish-model-p2-handoff.md；`backend/internal/{policy,issues,reports,notifications,mirror}`、`backend/internal/api/{issues_handlers,reports_handlers,notifications_handlers,admin_mirror,mcp_p2_tools,server}.go`、`backend/internal/architecture/*`、`scripts/p2-*.sh`、`docs/verification/p2/**`。

## 结论

**预评审仍为 FAIL（不签署）：代码级 major 已在评审期间修复，但证据链未闭合、A4 守卫残余与 A2/A3 回归缺口仍在。** 在评审基线 `aff5672` 上发现 **5 项 major + 8 项 minor**；至收尾 HEAD `145d020`：A1（publish scope，`3b3cbf5`）、A2（effective public，`c450fcd`）、A3（cursor 隐私，`3b3cbf5`）、B3（举报 decide 作品门禁，`3b3cbf5`）代码已修；A4 仅部分修复；C1 证据链仍开放。**测试绿 ≠ 可签署**：现有 PASS 证据不在当前 SHA，negative-controls 只有旧 SHA 证据，最新 run 的 migration 未通过（§C1）。须在最终 SHA 完整重跑 4 门禁、补 A2 混合态回归并评估 A3 分页截断副作用后，才可进入 task-8 终评。

| 严重度 | 数量 | 编号与状态 |
|---|---|---|
| blocker | 0 | — |
| major | 5 | A1（已修 `3b3cbf5`）、A2/B1（已修 `c450fcd`，缺混合态回归）、A3/B2（已修 `3b3cbf5`，分页截断副作用待评估）、A4（部分修复）、C1（开放：证据） |
| minor | 8 | B3（已修 `3b3cbf5`）、B4、B5、B6、B7、B8、C2（已修复）、C3（部分收敛） |

## A. policy 单一事实源

**入口覆盖（逐函数核对）：** issues/reports/notifications/admin_mirror 的每个 HTTP handler 都先经 `policy.Evaluate*`，未发现 handler 自写 `Cache-Control` 字面量、未发现 handler 直接调用 `workstate.Can*`/`versionpipe.PubliclyExposable`、未发现 handler 自行比较 `visibility/moderation` 做授权（`p2_issues.go` 之外的 P2 handler 仅做 nil/参数判断）。`requireIssueReadable`（`issues_handlers.go:65-73`）、`writePolicyError`（`works_service.go:141-152`）把 Decision 映射为状态/缓存头。MCP P2 工具全部经 `internalCall` 回到同一批 HTTP handler（`mcp_p2_tools.go:218-228`），工具 scope 由 `internal/mcp/handler.go:176` 强制。**结论：入口接线本身合格**；问题在 policy 决策语义与「HTTP 授权 vs MCP scope」一致性。

### A1（major，已修复 `3b3cbf5`）所有者 Issue 管理入口完全不校验 `yaji:publish` scope —— MCP 声明 publish，HTTP 不校验

- 证据 1：`backend/internal/policy/p2_issues.go:288-307` `evaluateModerateIssue` 仅判 登录 + owner + 生命周期，**没有任何 `HasScope("yaji:publish")`**。
- 证据 2：HTTP 写入口据此放行：`backend/internal/api/issues_handlers.go:411-421`（`ownerFields` → `ActionModerateIssue`）、`:811-822`（标签 CRUD 的 `requireWorkIssueManage` 同动作）；`grep -n "requireScope\|requireAdmin" internal/api/issues_handlers.go internal/api/reports_handlers.go` 为空。
- 证据 3：MCP 同语义工具声明 publish：`backend/internal/api/mcp_p2_tools.go:108`（`yaji_manage_issue`, `auth.ScopePublish`）、`:119`（`yaji_manage_issue_labels`, publish）；`internal/mcp/handler.go:176` 对不满足 scope 的工具调用返回 `-32003 insufficient_scope`。
- 证据 4：P1 同类 owner 写入口均要求 publish：`backend/internal/api/works_handlers.go:423`（PATCH 作品）、`:1181`（创建版本）、`:1417`（发布版本）；`policy.evaluateWritePublish` 亦在 policy 内校验 `yaji:publish`（`internal/policy/policy.go:307-311`）。
- 影响：一个 **owner 账号** 用只申请了 `yaji:read` 或 `yaji:feedback` 的 OAuth Bearer 令牌（最小权限/第三方委托场景）可直连 HTTP `PATCH /api/works/{id}/issues/{number}` 执行 `locked/labels/assignees/visibility/fixedVersionId/deleted`，并 CRUD 作品标签；同一令牌走 MCP `yaji_manage_issue` 会被 `insufficient_scope` 拒绝。授权面与工具声明不一致，属最小权限绕过（需要 owner 身份，不能越权他人作品）。
- 测试为何没抓到：`backend/internal/policy/p2_issues_test.go:262-282` 的 `TestEvaluateModerateIssueMatrix` 中 `p2Owner()` 只有 `yaji:feedback` scope（`:39`）却断言 owner 允许；无“owner+缺 publish scope”用例；`backend/internal/architecture/p2_policy_matrix_test.go:168-187` 亦未覆盖。e2e 的 OAuth 令牌固定申请全部 scope（`scripts/p2-e2e.sh:2054,2071`），唯一的 scope 负控只测“普通用户 token 调 admin 工具”（`:2211-2231`）。
- 建议：`evaluateModerateIssue` 增加 `yaji:publish` 判定（403 `insufficient_scope`），或在 handler 入口 `requireScope(publish)`；补 policy 单测（read-only/feedback-only owner）与 e2e 负控。
- **收尾状态（已修复 `3b3cbf5` + `145d020`）：** `3b3cbf5` 新增 `requireIssueManageScope`（`actor.HasScope(auth.ScopePublish)`，403 `insufficient_scope`），前置到 ownerFields、所有者删除 Issue、所有者删除他人评论、标签 CRUD；作者本人编辑/关闭自己的 Issue 仍走 `write_issue`（feedback）。配套集成测试 `TestP2IntegrationIssueManageScope`（feedback-only owner → 403 且无副作用；publish → 200；作者 feedback 编辑自己 Issue → 200）与 e2e `M09.11`（`145d020`）。`go build ./...`、`go vet`、`go test ./internal/architecture` 在 `3b3cbf5` 复跑通过。**仍缺**：policy 层是否也应显式判 scope（当前 handler 前置）待 lead 裁决；提交后按最终 SHA 验收。

### A2/B1（major，已修复 `c450fcd`，缺回归测试）`admin_moderate_issue` 未校验作品级 `issues_visibility=public` —— admin 可处置并读取 effective-internal Issue

- 证据 1：`backend/internal/policy/p2_issues.go:309-318` 只判 `w.Visibility=="public" && f.Visibility=="public" && !f.Deleted`，**不看 `w.IssuesVisibility`**；而读路径 `:166`、`:183` 明确要求 `w.IssuesVisibility == IssuesVisibilityPublic`，policy 单测也断言“管理员不可读 effective internal（公开作品 issues_visibility=internal）”（`p2_issues_test.go:112`）。
- 证据 2：可达状态：owner PATCH 作品 `issuesVisibility=internal` 只更新 works 行（`backend/internal/api/works_handlers.go:532-544`），**不会级联改写既有 issue.visibility**；0013 的两个触发器（`works` 侧转私时强制 internal、`issues` 侧公开 issue 要求作品 public）都不覆盖“作品 public + issues_visibility=internal + issue 行仍 public”的组合（`backend/migrations/0013_p2_issues_reports_notifications.sql`）。
- 证据 3：admin 入口 `backend/internal/api/reports_handlers.go:344-360` 在 policy 放行后调用 `buildIssueView` 返回完整 IssueView（title/body/author 等），因此 admin 能“处置并读到”它按读策略本应 404 的内容。
- 影响：违反 `docs/api-contract.md:193`“Issue 仅公开作品公开 Issue”、plan §4“admin_moderate_issue … Issue effective public”。属治理可见面越界与内部讨论内容泄漏给管理员角色（管理员角色可信，但契约/最小权限明确禁止）。
- 测试为何没抓到：`p2_issues_test.go:283-307` 的“内部 Issue 404 不可治罪”用例同时使用 `p2InternalWork()`（works 级 internal）**和** `p2InternalIssue()`（issue 级 internal），两个条件一起 internal，无法区分是哪一个条件在拦截；缺“works 级 internal + issue 级 public”混合态。e2e `m05_admin_private_issue_404` 只用私有作品（`scripts/p2-e2e.sh:1566-1579`），未覆盖该混合态。
- 建议：`evaluateAdminModerateIssue` 增加 `w.IssuesVisibility == IssuesVisibilityPublic`（hidden 仍允许以便 unhide）；补 policy 单测 + HTTP/e2e 混合态回归（owner 转 internal 后 admin moderate 期望 404）。
- **收尾状态：** `c450fcd` 已把 `w.IssuesVisibility != IssuesVisibilityPublic` 加入 404 条件（`p2_issues.go:313-318`，代码核对通过），`go test ./internal/architecture` 仍绿。**但该提交未新增任何 policy/HTTP 测试**，C3 所述“双 internal 掩盖混合态”的测试缺口仍在；关闭前应补“works 级 internal + issue 级 public → admin moderate 404”回归，并做一次真实 HTTP 验证。

### A3/B2（major，已修复 `3b3cbf5`+`145d020`，分页截断副作用待评估）匿名列表 `nextCursor` 泄漏被过滤掉的内部/隐藏 Issue 的 id 与 updatedAt

- 证据 1：`backend/internal/api/issues_handlers.go:271-274`：逐条按 policy 过滤后，`NextCursor` 仍取**未经过滤的原始行** `page.Items[len(page.Items)-1]`；即使可见项为 0（`items` 为空）只要 `HasMore` 仍会返回 cursor。
- 证据 2：`backend/internal/issues/service.go:359-424` `List` 明确“不按可见性过滤（含 hidden/未删除全部行），可见性由调用方逐条 policy 过滤”。
- 证据 3：`backend/internal/httpx/httpx.go:204-212` `EncodeCursor` 是无签名/无加密的 `base64.RawURLEncoding(json)`，内容为 `{"u":"<updated_at>","id":"iss_..."}`；任何客户端可解码。
- 影响：匿名（或非参与者登录用户）对“公开作品 + issues_visibility=public + 含 internal/hidden issue”的作品请求 `?limit=1`，即可从 `nextCursor` 解码出内部/隐藏 Issue 的 **ID 与更新时刻**；配合 offset 游标可枚举。内容仍不可读（GET 仍 404），但违反 plan/契约“内部 Issue 不暴露存在性”的隐私目标（`p2_issues.go:136-137` 注释明确“避免用 200+空列表泄露存在性”）。
- 测试为何没抓到：e2e `m10_pagination`（`scripts/p2-e2e.sh:2291-2301`）只断言 `limit=1` 与非法 cursor 400，没有多页 cursor/内部 Issue 混合列表断言；证据 actions 中也没有多页 cursor 样本。
- 建议：cursor 从“最后一条可见 item”构造；若本页可见项为空但还有原始行，应继续扫描到可见项或直接不返回 cursor；更稳妥的是在 SQL 层按 viewer 可见性过滤（或至少不要把 hidden/internal 行的时间戳编进 cursor）。补混合可见性 + limit=1 的匿名回归。
- **收尾状态（已修复 `3b3cbf5` + `145d020`）：** `3b3cbf5` 已将 `handleListIssues`/`handleMyIssues` 的 cursor 改为 `lastVisible`，并新增集成测试 `TestP2IntegrationAnonListCursorVisibility`；`145d020` 增加 e2e `M03.11`（匿名 cursor 不含内部 Issue ID）。**残余风险：** “整页过滤为空 → 不返回 cursor”的 fail-closed 写法会引入分页截断（若一页 raw 行全被过滤且还有更多页，匿名客户端拿不到 cursor，后续可见 Issue 永远不可达；例如 40 条 internal 更新更晚 + 10 条 public、limit=30 时第一页空且无 cursor；集成测试也把“第二页空且无游标”当作期望）。建议改为：内部循环继续取下一批直到找到可见项或无更多数据，或提高单次扫描上限后再编码 lastVisible；并补“混合可见性 + 整页被过滤 + limit<总数”的分页回归。

### A4（major，部分修复）架构守卫存在系统性假阴性/假覆盖，不能证明“policy 唯一”

实测 `go test ./internal/architecture -count=1` 与 `YAJI_ARCH_STRICT_ROUTES=1` 均 PASS（`c450fcd` 后复跑仍 PASS），但守卫能力与 plan §9 声称不符；`c450fcd` 已修一部分：

1. **visibility 授权检测（已修 `c450fcd`）**：原 `guard_test.go:192-222` 只认字符串字面量；`c450fcd` 改为 `compareFeature` 识别 `visibility*/moderation*` 常量选择器、两侧皆特征直接判违规，并把 `admin.go:159` 的 deny-only 比较登记到 `visibilityCompareAllowlist` + `docs/architecture/policy-exceptions.md`。仍需补负控 fixture 覆盖“常量比较”形态，否则无法证明新规则可失败。
2. **P2 入口守卫只做文件级子串（未修）**：`guard_test.go:634-651` 仅检查三个文件文本包含 `policy.Evaluate`，不校验“每个入口函数先 Evaluate”，不覆盖 `admin_mirror.go`、`mcp_p2_tools.go`、admin 治理 handler；一个 handler 漏调 policy 不会被发现。`c450fcd` 只扩充了 action 字符串清单。
3. **action allowlist（已修 `c450fcd`）**：现包含 `admin_moderate_issue`、`admin_mirror_read`（`guard_test.go:667-671`）。
4. **mirror（部分修复）**：`internal/mirror/server.go:403-413` 的缓存值已改用 `policy.CachePublic30s/CachePublicPackageDist/CachePublicStale`（c450fcd）；但守卫规则 1 仍只匹配 `Cache-Control` 字面量，任何 handler/mirror 用 `httpx.SetCache(w, "public, max-age=…", "")` 硬编码值仍不会被抓（值而非头部名绕过）；plan §9 所述“入口矩阵覆盖 mirror”仍无对应测试（`p2_policy_matrix_test.go` 只测 policy）。
5. `TestGuardSelfTest`（`guard_test.go:684-737`）仍只构造字符串字面量反例；新增的常量识别没有对应自测，不能证明“守卫可失败”覆盖新规则。

影响：`c450fcd` 之后静态守卫在常量比较与 P2 action 清单上有所加强，但 **“逐入口 Evaluate 调用”和“Cache-Control 值来源”仍未被强制**，CI 绿仍不足以证明“无 handler 自写授权/缓存”；本报告 A1/A2 这类语义漏洞也完全不在静态守卫覆盖内。
残余建议：为每个 P2 handler 建立入口表（文件+函数名）检查 Evaluate 调用；规则 1 增加 `httpx.SetCache(` 第一/第二参数来自 policy 常量的检查（或禁止非 policy 包使用非空缓存值字面量）；为常量比较形态补负控 fixture；补 mirror 入口/sync 的架构或集成矩阵；`admin.go` 的 deny-only 例外继续同步 `policy-exceptions.md`。

## B. 权限/隐私矩阵（代码 + 证据核对）

已核对项（正向结论）：匿名公开 Issue 列表/详情可读且 `public, max-age=30`（`p2_issues.go:180-215`，e2e M01.2/M01.3、M10.4）；内部 Issue 匿名/非参与者 404、参与者（作者/指派人/评论者）可读可评论（`p2_issues.go:172-178,274-278`；e2e M03.1-M03.4）；私有作品不能公开 Issue（policy `:239-241` + domain `issues/service.go:256` + 403/400；e2e M03.7）；转私后旧 URL 失效（e2e M03.9，`workstate.ReadError` 路径）；owner 管理 vs admin 只处置违规（`evaluateModerateIssue` 拒绝 admin、`evaluateAdminModerateIssue` 仅 admin+scope；e2e M05.4-M05.6）；举报提交者视图不含 internalReason/reporter、admin 队列才含（`reports_handlers.go:37-66`；e2e M06.2-M06.5）；通知 payload 白名单（`notifications.go:45-54,103-114` 落库与读取双重裁剪）且只读/标记本人（`notifications.go:249-280` 带 `user_id` 过滤；e2e M07.1-M07.4）；镜像不转发 Cookie/Authorization（`internal/mirror/origin.go:95-130` 仅设固定头；证据 `docs/verification/p2/20261201T1250-final/mirror/origin-requests.json` 全部 `has_cookie:false,has_auth:false,has_forwarded:false`）、不复制私有/下架内容（`ensurePackumentProxy` 404/purge；e2e 证据 mirror `private_denied/private_purged/takedown_denied` PASS）、status 不含凭据（`config.go:262-264` 拒绝 userinfo）。**以下为问题项。**

### B3（minor，已修复 `3b3cbf5`）管理员对“举报所属作品已转私/从未公开”的 decide 未按队列规则复核

`reports_handlers.go:237-247` 的队列对每条举报复用了 `policy.Evaluate(..., ActionReadMetadata)`（私有作品被过滤，符合契约“队列仅公开/已下架”）；但 `handleAdminDecideReport`（`:259-301`）只过 `admin_report` 门槛与 report 自身状态，**不复核作品可读性**。公开作品提交的举报在作品转私后，admin 直接 POST decide 仍可看到/返回 `reporter/internalReason/resolution`。对比 `admin.go:78-81` 的 overview 计数已正确排除私有作品，说明这是遗漏。影响限于管理员角色，但违反 `docs/api-contract.md:193`“举报队列仅公开/已下架作品/从未公开 private 不读”。建议 decide 前复用 `reportWorkFacts + ActionReadMetadata`，或把 work facts 并入 `EvaluateReport`。
- **收尾状态（已修复 `3b3cbf5`）：** `reports_handlers.go` 已在 decide 前加 `policy.Evaluate(..., reportWorkFacts(rp), ActionReadMetadata)` 门禁，并新增集成回归 `TestP2IntegrationAdminDecideReportPrivateWorkGate`（private 举报 404 且状态不变）。待最终 SHA 验收。

### B4（minor）P2 写响应未统一 `private, no-store`

plan §3.1（`docs/publish-model-p2-plan.md:300`）要求“写响应恒 no-store”，但成功响应多数未设置 Cache-Control：`issues_handlers.go:311-313`（创建 Issue）、`:600-602`（PATCH Issue）、`:675-677`（创建评论）、`:847-849`（创建标签）、`reports_handlers.go:299-301`（举报处置）、`:358-360`（admin hide/unhide）。仅 DELETE 路径显式设置了 no-store（如 `issues_handlers.go:630-632`）。POST/PATCH 默认不可缓存、风险低，但契约漂移且依赖浏览器/代理行为。建议统一由 policy helper 设置写响应缓存头。

### B5（minor）先写公共缓存头、后执行可失败查询：错误响应可能带 `public, max-age=30`

`requireIssueReadable` 在 policy 放行后立即 `httpx.SetCache(w, ...)`（`issues_handlers.go:65-73`），随后 `serveIssueDetail` 才查评论/时间线（`:348-373`）；若后两步 500，`httpx.WriteError` 不重置 Cache-Control（`internal/httpx/httpx.go:111-131`），匿名公开 Issue 的 500 会带 `public, max-age=30`。概率低但违反“拒绝/错误响应 private,no-store”。建议成功写响应前再设缓存头，或 `WriteError` 统一覆盖为 no-store。

### B6（minor）下架作品的 Issue：admin 详情可读（200）但列表 404，治理读口径不一致

`p2_issues.go:183-187` 允许 admin 读“公开作品（含归档/已下架）”的单条公开 Issue（policy 单测 `p2_issues_test.go:110` 也这样断言），但 `issueListDecision` 的 publicSurface 要求 `!state.IsTakenDown()`（`:205-210`），admin 又不是 owner/participant → `GET /api/works/{id}/issues` 404。同一治理对象“能按 ID 读、不能列”，影响后台处置可用性且与 plan “管理员治理读下架作品”不一致。建议列表决策对 admin 生效（private,no-store）。

### B7（minor）管理员角色 + 仅 `yaji:read` scope 仍可读隐藏 Issue 与 hiddenReason

`p2_issues.go:163-170`、`:183-187` 的 admin 分支只判 `viewer.IsAdmin()`（角色）不判 `yaji:admin` scope；`issues_handlers.go:127-130` 对 `actor.IsAdmin()` 即返回 `hiddenReason`。对比：admin 处置要求 scope（`:310`）、admin 读举报要求 scope（`:328`）、作品治理摘要明确要求 `yaji:admin`（`admin.go:764-770` A-02）。因此 admin 角色账号签发的低权限 OAuth 令牌（如第三方仅申请 `yaji:read`）可读隐藏 Issue 全文/hiddenReason。测试只覆盖带 scope 的 admin（`p2_issues_test.go:108`），未用 `p2AdminNoScope()` 测 read_issue。建议 read_issue 的 admin 分支同样要求 `yaji:admin`（或说明这是有意例外并登记）。

### B8（minor）idempotency 重放对 P2 目标态复核不足

`backend/internal/api/idempotency.go:181-240`：`/api/issues/{issueId}/comments` 这类路径 `replayTarget` 解析不到 workID（`:306-338`），重放只校验身份与 `replayScopes`（feedback/publish，`:369-378`），**不复核 Issue/作品当前状态**；`/api/works/{id}/issues` 等路径的 feedback 动作也只按 `ActionReadMetadata` 复核（`:239-256`），不重跑写 policy。P1-13 注释声称“禁止绕过归档/下架等后续状态变化”（`:219-224`），对 P2 写动作未完全兑现。实际影响低（返回的是首次成功结果，不产生新写），但若按注释目标应统一：author 编辑/评论重放至少复核 issue locked/deleted/visibility 与作品 taken_down。

## C. 假 PASS / 证据链

### C1（major）证据与当前 SHA 不对应、latest run 缺 negative/存在失败或未完成，当前不能作为签署依据

实测证据清单（`docs/verification/p2/*/result.txt` 与 `metadata.txt`）：

| runId | gitCommit | e2e | migration | mirror | negative |
|---|---|---|---|---|---|
| 20261201T1230-final | 3d8ef08（negative 目录为 da3ce5c） | **FAIL**（pass=91 fail=1 failedIds=M04.15，`e2e/result.txt`；M04.15 为 fixedVersion 组合关闭） | PASS 57/57 | PASS 40/40 | PASS 13/13（但 SHA=da3ce5c，且与 e2e 不同 SHA） |
| 20261201T1245-final | 662b9fd | PASS 92/92 | PASS 57/57 | PASS 40/40 | **无 negative 目录** |
| 20261201T1250-final | fa6e226 | PASS 92/92 | PASS 57/57 | PASS 40/40 | **无 negative 目录** |
| 20261201T1300-final | d73dd32 | PASS 92/92 | PASS 57/57 | PASS 40/40 | **无 negative 目录** |
| 20261201T1315-final | eb6c4bd | PASS 94/94 | **REFUSED(2)，run.log 实为 FAIL（隔离 PostgreSQL 未就绪，计数 0）** | 写作时仍在运行 | **无 negative 目录** |

- 当前 HEAD 已到 `145d020`（`c450fcd` A2/守卫/镜像常量；`3b3cbf5` A1/A3/B3 修复 + 3 个集成回归；`145d020` e2e 回归与迁移演练 PG init 竞态修复），**没有任何一轮四门禁证据在 `c450fcd/3b3cbf5/145d020` 上**；`20261201T1300-final`（`d73dd32`）、`20261201T1315-final`（`eb6c4bd`）均已被后续修复提交超越。
- **negative-controls 只有在 `da3ce5c` 的旧证据**（`20261201T1230-final/negative/result.txt`：cases=13 asExpected=13），从未在 `662b9fd/fa6e226/d73dd32/eb6c4bd/c450fcd` 上跑过；而 plan §9 要求严格 e2e + 镜像 e2e + 迁移演练 + 负控同批证据。
- `docs/verification/p2/README.md`（`eb6c4bd` 已提交）仍写“待填写：20261201T1230-final 各门禁结果”，与上表不符；证据目录本身全部 untracked（`?? docs/verification/p2/20261201T1230-final/` 等），未随代码提交。
- 同一 runId `20261201T1230-final` 混用了两个 SHA（e2e/migration/mirror 3d8ef08，negative da3ce5c），不满足“证据只对 metadata.gitCommit 有效”的自述规则。
- 评审收尾时 QA 的 `20261201T1315-final`（`eb6c4bd`，e2e/migration/mirror 并行）：`e2e` PASS 94/94（新增 openCount 检查）、`migration` 落 `result=REFUSED exitCode=2` 但 run.log 打印“FAIL 隔离 PostgreSQL 未就绪”且计数 pass/fail 均为 0（`migration/result.txt`、`migration/run.log` 首部；根因 PG init 竞态，`145d020` 已修迁移演练脚本，待重跑验证）、`mirror` PASS 40/40。即最新已落盘 run 的 4 门禁仍未全绿，且 `REFUSED(2)/FAIL` 状态与计数对应关系会让证据读者误判（脚本把 rc=2 一律映射 REFUSED，而该失败并非“缺参数/拒绝运行”）；终评应串行重跑并核对 run.log 与 result.txt 一致。
- 结论：现有 PASS 是真实跑出来的（e2e 还在 3d8ef08 抓到了真实 M04.15 bug，见 C3 正向项），**但不是当前 SHA 的证据**；终评必须 commit QA 脚本/证据并在最终 SHA 上完整重跑 4 门禁，禁止复用本表任何 PASS。

### C2（minor，评审期间已修复 `eb6c4bd`，待用新脚本重跑证据）已提交版 `scripts/p2-e2e.sh` 曾存在“result.txt 先写、退出码后降级”的假 PASS 记录缺陷

`git show 9dcf58c:scripts/p2-e2e.sh` 的 `finish()` 先 `write_result "$rc" "$status"`，再根据 `FAIL/SKIP/BLOCKED/EVIDENCE_FAIL/CLEANUP_FAIL` 把 `rc` 降为 1。后果：live 非严格模式下若仅 `EVIDENCE_FAIL/CLEANUP_FAIL` 触发降级，`result.txt` 可能记录 `result=PASS exitCode=0` 而脚本实际 exit 1；严格模式主路径不受影响（strict_verdict 会先非零）。评审期间 `eb6c4bd`（2026-12-01 20:41）已把降级块移到 `write_result` 之前，并补了 runId/WorkCard openCount 相关断言，工作区已无脚本改动；但**现有证据（≤1300-final）仍由修复前/中间版本脚本产生**，终评必须在 `eb6c4bd+` 的 committed 脚本上重跑全部 4 门禁。`p2-mirror-e2e.sh` 的 actions 清理改动也已随该提交落地。

### C3（minor→major 覆盖缺口）测试“绿”未覆盖本报告关键风险

- `p2_issues_test.go:262-282`：owner 只有 feedback scope 仍断言 moderate 允许 → A1 的 scope 维度从未被测试。
- `p2_issues_test.go:283-307`：“内部 Issue 404 不可治罪”把 works 级与 issue 级 internal 同时设为 internal，掩盖 A2 的混合态。
- e2e pagination 只测 limit 与非法 cursor（`scripts/p2-e2e.sh:2291-2301`），不测多页 cursor 内容 → A3 未覆盖。
- e2e OAuth 固定申请全部 scope（`:2054,2071`），唯一 scope 负控是“普通用户调 admin 工具”（`:2211-2231`）→ A1/B7 的“低 scope 令牌”未覆盖。
- e2e `m05_admin_private_issue_404` 只用 private 作品（`:1566-1579`）→ A2 未覆盖。
- 小问题：`m10_issue_view_public` 空列表分支先 `skip_check` 再 `return 0`，`run_check` 会再 `pass_check` 同一 ID（双重计数，严格模式下 SKIP 仍会失败，故不构成假 PASS，但计数不干净）。

**正向（这些不算假 PASS）：** `scripts/p2-e2e.sh --self-verify` 实测 11/11 检出（旧路由/旧工具/隐私/缓存头/假 PASS/SKIP 计数/漏项）；`p2-mirror-e2e.sh --self-verify` 10/10 检出；`p2-negative-controls.sh --self-test` 按设计以 1 退出（假门禁被判失败）；3d8ef08 的 e2e FAIL 是真实契约回归（M04.15），662b9fd 才修复，说明严格 e2e 有真实失败能力。
**收尾时新增回归（已提交 `3b3cbf5`/`145d020`）：** `p2_handlers_integration_test.go` 新增 `TestP2IntegrationIssueManageScope`、`TestP2IntegrationAnonListCursorVisibility`、`TestP2IntegrationAdminDecideReportPrivateWorkGate`（分别覆盖 A1/A3/B3，需隔离 DB，由 `make test-integration` 类命令执行）；`scripts/p2-e2e.sh` 增加 `M03.11`（cursor 不泄漏内部 ID）与 `M09.11`（owner 管理缺 publish scope → 403 且无副作用）。**A2 的“works internal + issue public”混合态 policy/e2e 回归仍缺**，建议补；e2e 全量重跑仍待最终 SHA。

## D. 抽跑命令与结果（reviewer 独立执行）

均在 `backend/` 下执行；基础 SHA 为 `aff5672`，修复提交 `c450fcd`、`3b3cbf5` 后复跑 architecture/vet/build（`3b3cbf5` 上 architecture 两种模式、build、vet、policy/mirror 单测均通过）；未使用开发库/共享实例：

```text
go test ./internal/architecture -count=1                                  → ok（aff5672 与 c450fcd 各一次）
YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1        → ok（aff5672 与 c450fcd 各一次）
go vet ./internal/policy ./internal/api ./internal/issues ./internal/reports ./internal/notifications → 无输出（通过；c450fcd 后复跑 policy/api）
go build ./...                                                            → 无输出（通过；aff5672 与 3b3cbf5 后各一次）
go test ./internal/policy ./internal/issues ./internal/reports ./internal/notifications ./internal/mirror -count=1 → 全部 ok
go test ./internal/api -run TestP2 -count=1                               → ok（3b3cbf5 后）
YAJI_P2_EVIDENCE_ROOT=/tmp/p2-review-evidence bash scripts/p2-e2e.sh --self-verify → exit 0，11/11
YAJI_P2_EVIDENCE_ROOT=/tmp/p2-review-evidence bash scripts/p2-e2e.sh --dry-run     → PASS=8 FAIL=0 SKIP=1（shellcheck 未安装）
YAJI_P2_EVIDENCE_ROOT=/tmp/p2-review-evidence bash scripts/p2-mirror-e2e.sh --self-verify → exit 0，10/10
YAJI_P2_EVIDENCE_ROOT=/tmp/p2-review-evidence bash scripts/p2-negative-controls.sh --self-test → exit 1（按设计：假门禁被判失败）
```

注：reviewer **未**独立起隔离实例复跑 live e2e/镜像/迁移（QA 正在并发重跑，避免与其证据目录冲突）；live 证据仅做读取核对（§C1），终评（task-8）必须独立重跑，不可复用本表或 QA 的旧 PASS。

## 修复优先级（建议）

**评审期间已落修复：** `c450fcd`（A2 effective public、A4 部分：常量比较识别/action 清单/mirror 缓存常量、`admin.go` 例外登记）、`3b3cbf5`（A1 publish scope、A3 cursor 隐私、B3 举报 decide 作品门禁，含 3 个隔离 DB 集成回归）、`145d020`（A1/A3 e2e 断言、迁移演练 PG init 竞态修复）。

**必须（终评前关闭）**
1. A1：**已修 `3b3cbf5`**；待最终 SHA 的 e2e `M09.11` + 集成测试验收；policy 层是否也应显式判 scope 建议 lead 裁决。
2. A2/B1：**已修 `c450fcd`**；补“works 级 internal + issue 级 public → admin moderate 404”policy/HTTP/e2e 回归后关闭（当前 3 个新集成测试未覆盖此混合态）。
3. A3/B2：**已修 `3b3cbf5`**；评估并消除“整页被过滤 → 无 cursor”导致的分页截断（建议继续扫描到可见项），补对应分页回归。
4. C1：纳入/提交证据目录，更新 README 当前基线，并在最终 SHA 上**串行**完整重跑 e2e + mirror + migration + negative 四门禁，核对 run.log 与 result.txt（含 REFUSED/FAIL 语义）一致；现有 1315-final 的 migration 仍是 REFUSED/FAIL。
5. A4：残余守卫缺口（逐入口 Evaluate、`SetCache` 非 policy 值、mirror 入口矩阵、常量负控 fixture）——否则 CI 绿不构成架构证据。

**建议（不阻塞合并，但应登记）**
- B3（admin decide 作品状态）、B4（写响应 no-store）、B5（先设缓存后失败）、B6（下架作品 admin 列表口径）、B7（admin 读隐藏 Issue 的 scope）、B8（P2 幂等重放目标态）。
- e2e `m10_issue_view_public` 双重计数清理；证据目录纳入提交或明确 gitignore。

## 限制与说明

- 本预评审以静态代码 + 已落盘证据核对为主；未在隔离实例上 live 复现 A1/A2/A3（均给出可达代码路径与测试缺口），终评应以真实 HTTP 回归复现/关闭。
- 迁移 0013 顺序/幂等/FK/旧 report 映射与旧契约清理由 task-13 reviewer 独立覆盖；本报告仅在 A2 可达性处引用 0013 触发器行为。
- Web 走查/UI 语义不在本报告范围；MCP 工具名/nextSteps 仅核对与 HTTP 授权一致性。
- 评审期间仓库持续推进提交（`662b9fd → aff5672 → 2488f76 → eb6c4bd → c450fcd → 3b3cbf5 → 145d020`）。本报告结论以 `aff5672` 基线代码 + 评审期间已提交修复（`c450fcd`/`3b3cbf5`/`145d020`）为准；若最终 SHA 有进一步改动，需按新 SHA 复核 A2/A3/A4 与证据链。
