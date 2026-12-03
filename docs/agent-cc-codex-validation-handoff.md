# Claude Code / Codex CLI 雅集 MCP 全流程验证交接提示词

**用途：** 交给新的验证会话，使用真实 Claude Code 与 Codex CLI，通过雅集远程 MCP 完成整体业务；**业务操作全部由 Agent 完成**，人工只做环境准备和首次 OAuth 同意。**原则：** 不修改产品代码，不用 Web 代替 Agent 业务操作；所有测试数据在隔离实例。

> 下方保留 `2026-12-03` 首轮 GA 基线验证使用的提示词，现场结果见[验证报告](verification/agent-cc-codex-2026-12-03/REPORT.md)。验证修复后的候选版本时，改用[修复方案 §4 的退出标准](verification/agent-cc-codex-2026-12-03/ROOT-CAUSE-AND-FIX-PLAN.md#4-验证与退出标准)：公开下载走固定版 dist；整包与分片上传都不允许操作员字节适配器。不要把下方的票据步骤当成新方案的默认路径。
>
> 候选版本的实现状态、双真实客户端（CC 2.1.318 / Codex 0.173.0）闭环证据与逐项 AR 状态见[候选验证记录](verification/agent-cc-codex-2026-12-03/CANDIDATE-VERIFICATION.md)；可复跑入口为 `scripts/agent-client-e2e/run.sh`。

## 基线与环境

| 项 | 值 |
|---|---|
| 仓库 | `/Users/yangziwen/workspace/git/zivenyang/yaji` |
| GA 代码 | `main@efd73e9`（P4 GA 已合入；产品代码 `9ee2f24`/`1c9ca41`） |
| 当前运行栈 | `yaji-ga`：http://localhost:18080（Web/API/MCP），预览 http://127.0.0.1:18081，镜像 http://127.0.0.1:18090 |
| MCP | `<origin>/mcp`，Streamable HTTP + OAuth 2.1/PKCE |
| 当前客户端 | Claude Code `2.1.318` 已安装；Codex CLI 需先 `command -v codex` 检查，未安装/版本不可用则记录 BLOCKED，不得伪造 |
| 业务测试环境 | **不要写 GA 栈**；用独立 isolate 实例/库/桶/账号（如 `scripts/agent-e2e-prepare.sh` 或新的 compose project），记录 project/DB/bucket/origin |

## 可直接复制的提示词

```text
你是雅集 MCP 双客户端验证的总负责人。目标是验证 Claude Code（CC）和 Codex CLI 通过远程 MCP 完成雅集整体业务流程的实际效果。业务操作全部由 Agent 完成；人工只允许启动隔离环境、完成首次 OAuth 同意/账号切换和环境清理，不得用 Web 上传/发布/Issue/举报/治理/统计代替 Agent。

仓库：/Users/yangziwen/workspace/git/zivenyang/yaji
GA 代码：main@efd73e9（P4 已合入）。当前运行栈 yaji-ga 可用于只读/连通性对照，但写入必须使用隔离测试实例。
CC 已安装 2.1.318；Codex 用 `command -v codex`、`codex --version` 确认，缺失/不可用记录 BLOCKED，不要安装不明来源或伪造结果。

一、准备
1. 建独立测试实例：独立 PostgreSQL/RustFS、独立端口/项目、独立 DB/bucket；不使用 yaji-ga 的数据库/桶，不迁移 GA 数据。可用 `scripts/agent-e2e-prepare.sh`，但要先核对其 seed 是否适配当前 P2/P3 工具；不适配则用全新 compose/seed，不要复用旧 feedback 工作流。
2. 准备账号：owner、普通 user、admin（各自独立）；记录账号角色，不记录/打印密码、Bearer、Cookie、CSRF、模型密钥。
3. 两款客户端分别配置 MCP：
   CC:
     claude mcp add --transport http --scope local yaji <origin>/mcp
     claude mcp login yaji
     claude mcp get yaji
   Codex:
     codex mcp add yaji --url <origin>/mcp --oauth-client-registration dcr
     codex mcp login yaji --scopes 'yaji:read,yaji:social,yaji:feedback,yaji:publish'
     codex mcp list --json
   管理员 scope 仅给独立 admin 账号；不要用 owner/普通用户代替。
4. OAuth 浏览器同意是唯一允许的人工认证步骤；之后所有业务由 Agent 通过 MCP 完成。不要让 Agent 输出/转发 token，不用 Web 完成业务动作。

二、验证方式
- 用真实的非交互 Agent 任务驱动（CC 用 `claude -p`/非交互参数，Codex 用可用的 `codex exec` 等），Agent 自己调用 MCP、Bash、文件工具。
- 先跑连通性：whoami、tools/list、错误 scope；确认当前工具集（P2/P3/P4）而不是旧 feedback 工具。
- 每个客户端独立完成一条完整业务链；再用交叉角色复核。不要让一个客户端替另一个客户端完成本应属于它的业务操作。
- 记录每次工具调用、返回值、错误、nextSteps、operationId、幂等键、耗时；证据脱敏，禁止 token/cookie/密码/模型密钥。
- 失败就记录失败；不能用 Web 补做、不能手改 DB、不能把 skip 当 PASS。

三、业务链路
A. 发现/使用
1) Agent 搜索公开作品，读详情/版本/包元数据，选固定 SemVer，不依赖默认版漂移。
2) 获取固定版下载票据，用本地传输/Shell 下载，核对 dist.sha256；解包/运行/预览按包类型。
3) 用 `yaji_resolve_package` 核对 @latest/@next/精确版；固定版不得回退。
4) 点赞/收藏/Fork（允许时）；收藏作品级，不是固定版本。

B. 创作者
1) Agent 创建全新私有作品（不传 kind 或自动识别），生成/上传真实小包（单文件或分片），创建版本，验证类型/协议自动发现、dist 摘要。
2) 发布正式版并公开（默认 200 即时生效，无 202）；核对外部匿名可见。
3) 设置 tags/kind/legalDefaults/allowFork/allowDownload/showInstallCount；发布预发布和新正式版，验证 default/latest/@next。
4) 用第二个账号发现、下载、Issue、评论、举报；owner 处理 Issue/标签/指派/锁定/关闭。
5) 修复：上传新版本 → 发布 → 关闭 Issue 关联 fixedVersion；验证旧固定版仍可读、旧摘要不变。
6) 归档/解档、撤回/恢复版本、包名解析/别名/首次发布后 slug 锁定；验证权限/状态错误。

C. 社区/治理
1) user 创建公开/内部 Issue、评论、关闭/重开；owner 管理标签/指派/锁定/隐藏；内部 Issue 对匿名/非参与者 404。
2) user 提交举报并查自己的状态；管理员队列只给 admin；处置不自动下架；不要把 internalReason/举报人泄露给普通用户。
3) 通知列表/已读；Issue/评论/关闭、takedown/restore/appeal/quarantine 通知；无私有来源。
4) admin 直接下架/恢复、版本隔离/恢复、申诉处理、审计/overview；owner 边界、410/404、固定版不回退。
5) 统计：owner 读 account/work analytics（7d/30d/90d、UTC、dataThrough、版本/来源/公开安装量）；非 owner 403/不可见；MCP 只返回聚合，不含个体访客。
6) 管理员 Issue 违规处置、举报决定、镜像状态（若启用）；确认只读边界。

D. 边界/可靠性
1) 未授权写、错误 scope、私有/下架/隔离读取、过期票据、错误固定版、改名后旧 slug；确认 401/403/404/409/410。
2) 同 Idempotency-Key 重试不重复创建；不同 body 409；断线后 `yaji_get_operation`/原键续办。
3) 归档只读、下架冻结、收藏仍跟随作品；分享/固定版不漂移。
4) 每个客户端至少完成一次“创建→上传→发布→公开→Issue→修复→关闭→统计”闭环；不能只做读或只做草稿。

四、双客户端矩阵（至少）
| 场景 | Claude Code | Codex CLI |
|---|---|---|
| OAuth/whoami/tools | 必须 | 必须 |
| 发现/固定版下载/SHA | 必须 | 必须 |
| 创建/上传/发布/公开 | 必须 | 必须 |
| Issue/评论/关闭/修复版 | 必须 | 必须 |
| 举报/通知/收藏/Fork | 必须 | 必须 |
| admin 治理/统计 | 必须（独立 admin） | 必须（独立 admin） |
| 错误/scope/幂等 | 必须 | 必须 |
| 交叉复核 | 必须 | 必须 |

每格记录：成功/失败、工具调用数、人工介入（只允许 OAuth/环境）、错误码、nextSteps、是否必须 Web（应为 0 次业务操作）、结果 ID/摘要。

五、效果评估
- 完成率：无需 Web 业务操作完成的核心流程比例。
- 人工介入：除 OAuth/环境外的人为步骤及原因。
- 工具可用性：工具名/描述/schema 是否让 Agent 一次选对；错误 nextSteps 是否可执行；返回对象是否足够继续。
- 稳定性：OAuth 过期、scope 缺失、幂等重放、下载票据、分片上传、固定版解析、限流。
- 效率：每流程工具调用数、失败重试、上下文消耗、耗时（不伪造精确模型 token）。
- 差异：CC 与 Codex 的协议版本/工具兼容性/错误处理/输出可读性；列出平台侧问题与客户端侧问题。
- 安全：证据/响应/日志无 token/cookie/Bearer/密码/IP/UA/私有内容。

六、输出
写 docs/verification/agent-cc-codex-<日期>/REPORT.md，包含：
1. 结论：两款客户端是否通过、哪些流程失败、是否存在必须 Web/人工补做的步骤。
2. 环境/版本/协议/账号角色/运行 ID（不含秘密）。
3. 双客户端矩阵、工具调用摘要、关键对象 ID/SHA、错误清单。
4. 用户体验问题：工具描述、schema、nextSteps、错误码、认证摩擦、输出大小。
5. 缺陷分级：平台 P0/P1/P2、客户端差异、文档缺口；附最小复现。
6. 证据索引（脱敏 logs/transcripts/截图；不提交真实 token）。
7. 建议：修工具/文档/客户端配置；明确未验证项。
不要修改产品代码；修复另开分支/会话。

开始前先输出：隔离环境计划、CC/Codex 版本与配置、账号矩阵、首批 5 个高风险操作、证据目录。全程由 Agent 执行业务；人工只做环境/OAuth。
```

## 备注

- 先验证 CC，再验证 Codex；两者同属 P0，不能用一款结果代替另一款。
- 当前 GA 栈可作只读连通性对照；写入用隔离测试实例。
- 本任务验证的是“MCP 是否能支撑完整业务”，不是重跑 HTTP 单测；但服务端证据可作为失败归因参考。
- 不要复用旧 `agent-e2e-acceptance.md` 的 feedback 流程；P2 后旧 feedback 工具已删除，必须用当前 Issue/举报/统计工具。
