# 雅集远程 MCP · Claude Code / Codex CLI 双客户端验证报告

- 日期：2026-12-03（Asia/Shanghai）
- 仓库：`/Users/yangziwen/workspace/git/zivenyang/yaji`
- 基线：`main@d995a51` = `efd73e9` + 仅文档提交；产品代码未修改。
- 隔离实例：`yaji-p4-mcpverify-e7184d15`，`http://127.0.0.1:55492`
- 根因、实施决定和退出标准：[ROOT-CAUSE-AND-FIX-PLAN.md](ROOT-CAUSE-AND-FIX-PLAN.md)；协议依据：[MCP-COMPLIANCE-REVIEW.md](MCP-COMPLIANCE-REVIEW.md)。本文保留原始现场数据，并标注后续的代码、测试和 CLI 帮助复核；拟议修复尚未实施。
- 现场结论：**有条件通过（Conditional PASS）**。两款客户端均完成“创建→上传→发布→公开→Issue→修复→关闭→治理→申诉恢复”；固定版公开包可匿名下载，MCP 默认引导的票据却不能由 Agent 自行兑换；上传字节实际需要操作员启动独立 OAuth 适配器。此外，非管理员收到不可满足的 scope 挑战。统计为 0 符合已复核的过滤口径，不是分发未记埋点。

## 1. 结论

| 问题 | 结论 |
|---|---|
| Claude Code 是否通过 | 业务主链路 **PASS（使用上传适配器）**；公开固定版下载 **PASS**；票据引导和自主上传未通过；统计结构正确，默认 curl 下载按规则不计入 installs |
| Codex CLI 是否通过 | 同上；现场协议分别是 Codex `2025-06-18` 和 Claude Code `2025-11-25` |
| 失败/降级流程 | 票据匿名 404 后改走公开包 dist；上传由同账号的独立 OAuth 适配器承载；Issue 关闭和关联修复版需要两次调用；非管理员误获 admin scope 挑战，CC 后续会话受影响 |
| 必须用 Web 完成业务 | **0 次**。全部业务由 Agent 调 MCP + Bash + 文件工具完成；未用 Web 上传/发布/Issue/举报/治理/统计 |
| 人工补做 | 无 Web/DB 补做。OAuth 同意按操作者指示由 Agent 自动提交服务端授权表单（非人工点击）；上传字节由操作员身份的适配器承载。这是本轮限制，不计为人工业务补做。 |

## 2. 环境 / 版本 / 协议 / 账号

详细脱敏记录见 [01-environment.md](01-environment.md)。

| 项 | 值 |
|---|---|
| 隔离 compose project | `yaji-p4-mcpverify-e7184d15` |
| 主站/MCP/OAuth | `http://127.0.0.1:55492`；预览 `55493` |
| 独立 PG | 宿主端口 55484；库 `yaji_p4_mcpverify_e7184d15` |
| 独立 RustFS | bucket `yaji-p4-mcpverify-e7184d15` |
| 迁移/seed | head=16；3 用户 / 16 作品 |
| GA 栈 | `http://localhost:18080/mcp` 仅只读探测：未带凭据 `401`；未写入 GA 库/桶 |
| Claude Code | `2.1.318`；MCP 协议 `2025-11-25`；`claude mcp add --transport http --scope local ...` + `mcp login` |
| Codex CLI | `0.173.0`（本轮安装）；MCP 协议 `2025-06-18`；`codex mcp add` + `codex mcp login --oauth-client-registration dcr` |
| 账号角色 | `linjian` member/owner；`mingjing` member/user；`admin` admin |
| 角色 token | 通过不同 MCP 服务器名共存：`yaji` / `yaji-user` / `yaji-admin`（CC 与 Codex 均验证 whoami 分别为 linjian/mingjing/admin） |
| 秘密 | 未记录/未打印密码、Bearer、Cookie、CSRF、模型密钥；下载票据 capability token 在证据中已脱敏。 |

> 收尾：隔离栈已停止，临时客户端 MCP 配置/凭据已移除，临时工作目录已删除；本目录脱敏证据保留。

> 事后复核：本轮 `mcp add` 确实进入自动 OAuth 等待，后改用显式登录。本机同为 0.173.0 的 `mcp add --help` 与同版本源码均列出 `--oauth-client-registration`，并注明只用于当次自动登录；`mcp login` 也支持。参数不存在的旧判断不成立，不影响本轮登录等待的事实。

## 3. 矩阵与工具调用

### 3.1 双客户端矩阵

工具调用数为该阶段 MCP 工具调用数（不含 Bash）；“人工”仅列 OAuth/环境（本轮 OAuth 由 Agent 按操作者授权自动完成），Web 业务操作均为 0。

| 场景 | Claude Code | Codex CLI | 关键证据 |
|---|---|---|---|
| OAuth / whoami / tools | **PASS**：3 角色 token 共存；whoami 分别 linjian/mingjing/admin；发现工具 52 个 | **PASS**：3 角色 token 共存；whoami 正确；发现工具 54 个 | `evidence/cc/owner1.sanitized.jsonl`、`evidence/codex/owner1.sanitized.jsonl` |
| 发现 / 固定版下载 / SHA | **PASS（公开 dist）**：固定 v1.0.0；公开包 dist 匿名 200、SHA 一致；MCP 票据匿名兑换 404 | **PASS（公开 dist）**：固定 v1.0.0；匿名 dist 200/792B/SHA 一致；票据匿名 404 | CC user 18 calls；Codex user 20 calls |
| 创建 / 上传 / 发布 / 公开 | **PASS**：私有作品→zip→单文件上传→v1.0.0→public；frontmatter 400 后修正重试；无 202 | **PASS**：同上；v1.0.0→v1.1.0-beta.1；auto 即时公开 | CC owner1 22 calls（3 err）；Codex owner1 21 calls（2 err） |
| Issue / 评论 / 关闭 / 修复版 | **PASS**：user 创建 Issue #1→owner 修复 v1.0.1→close completed→fixedVersion v1.0.1（两步） | **PASS**：同上；fixedVersion v1.0.1 | CC owner2 33 calls；Codex owner2 39 calls |
| 举报 / 通知 / 收藏 / Fork | **PASS**：私密举报、收藏作品、Fork 为私有副本；user 通知 0，owner 下架/申诉相关通知 11 条（本作品 3 条） | **PASS**：举报私密、Fork 私有、通知读取；user 自身 0 条 | CC user 18 / Codex user 20 calls |
| admin 治理 / 统计 | **PASS（统计口径注）**：举报 resolved 且不自动下架；Issue hide/unhide；整作下架 410；v1.0.0 隔离 404→恢复 200；审计/overview 正常；installs 0 归因 curl UA 过滤 | **PASS（统计口径注）**：同上；`report_not_open` 409；版本隔离恢复 | CC admin 30+6 calls；Codex admin 27+17 calls |
| 错误 / scope / 幂等 | **PASS**：`invalid_artifact`、`slug_locked` 409、`work_archived` 409、`report_not_open` 409、`insufficient_scope`；同键重放同 workId、异 body 冲突、get_operation 成功 | 同上；另见 `idempotency_conflict` details 为空 | `evidence/*/admin1.sanitized.jsonl`、owner2 |
| 交叉复核 | **PASS**：CC user 只读核对 Codex 作品，dist SHA `158d22…` 一致 | **PASS**：Codex user 只读核对 CC 作品，dist SHA `42ba7b…` 一致 | 两份 `result-user.json` |

### 3.2 工具调用与耗时

| 客户端 | 会话 | MCP 调用 | MCP 错误 |
|---|---|---|---|
| CC | owner1 / user / owner2 / admin1 / appeal / admin2 | 22 / 18 / 33 / 30 / 6 / 6 | 3 / 1 / 5 / 1 / 0 / 0 |
| CC 合计 | 6 个会话 | **115** | **10** |
| Codex | owner1 / user / owner2 / admin1 / appeal / admin2 | 21 / 20 / 39 / 27 / 7 / 17 | 2 / 1 / 5 / 2 / 0 / 0 |
| Codex 合计 | 6 个会话 | **131** | **10** |

- 每阶段墙钟约 3–12 分钟；owner 创建+发布约 6 分钟，user 约 8–10 分钟，修复+治理约 10–15 分钟。不是模型 token 计量。
- 多个会话（CC owner1/admin1/admin2，Codex owner2/admin1/admin2）在业务完成后、最终摘要生成阶段长时间停驻；业务状态均已落库，摘要由转录/DB 重建并标注 `reconstructed`，未伪造结果。此为运行环境/模型长上下文现象，不是雅集业务错误。
- 限流未触发；OAuth token 在 ~40 分钟内未过期/未刷新失败。

### 3.3 错误码与 nextSteps 摘要

| 错误码 | 触发 | nextSteps 是否可执行 | 处理 |
|---|---|---|---|
| `invalid_artifact` / `invalid_skill` | 首包 SKILL.md 无 YAML frontmatter | 是（给出 path/reason，要求修正后重传） | 补最小 frontmatter，新上传+新幂等键成功 |
| `slug_locked`（409） | 发布后改 slug | 是（说明首次发布后不可改） | 记录并停止，不绕过 |
| `work_archived`（409） | 归档后写操作 | 是（提示先解档） | 记录，解档后继续 |
| `report_not_open`（409） | 重复处置已终态举报 | 是（说明终态不可重复处置） | 记录，不再重试 |
| `insufficient_scope` / `Insufficient scope` | 非管理员调用 admin 工具 | **否**：CC 要求 `/mcp` 重授权、Codex 无 code/nextSteps | 记录为 P1 客户端摩擦；未绕过 |
| `idempotency_conflict` | 同键不同 body | 是（保持参数或换 key），但 details 为空 | 记录，换 key 重试 |
| 404/410（版本/下架/私有） | 下架、隔离、固定版错误、私有包 | 是（404 不泄露存在性） | 记录，未回退到其他版本 |

### 3.4 关键对象与 SHA

| 对象 | Claude Code | Codex CLI |
|---|---|---|
| 作品 | `wk_5asnmle0kmoj9f3taopg` / `@linjian/zhou-bao-su-xie` | `wk_ejai6d4omfaso31gunmg` / `@linjian/zhou-bao-su-xie-2` |
| v1.0.0 | `ver_91qfnnf2md5e82omo550`；dist `sha256:42ba7b3c…acae4`，791 B | `ver_r9rtmip68h2d2utcl84g`；dist `sha256:158d225a…8c788`，792 B |
| v1.1.0-beta.1 | `ver_jq43d4gisehaup8flt20`；同 dist；@next | `ver_go95m0gac5dd4ub8ooc0`；同 dist；@next |
| 修复版 v1.0.1 | `ver_ch4vcdiq65pak3dh41n0`；dist `sha256:067c8a5d…6fcc`，760 B | `ver_bf6k94irgbeu3ftq1gm0`；dist `sha256:46bd6d42…1bf5`，734 B |
| Issue | `iss_jf822o2jrboj3ue3eqf0` #1；closed；fixedVersion v1.0.1 | `iss_cjcjn5qovql0vdc225fg` #1；closed；fixedVersion v1.0.1 |
| 举报 | `rpt_m39no97hdkfa5qfag070` resolved | `rpt_t3tl654i8b7spmg0ds9g` resolved |
| Fork | `wk_g43anjopgg1gmu8rq5bg` 私有 | `wk_o54a80g69p01md4lp7t0` 私有 |
| 下架/恢复 | 下架 `wma_obknptv6t56p06tket50`；申诉 `apl_3llg66u78inqs9rmvl6g` accepted | 下架 `wma_uek5r5c3ovff7iqncvjg`；申诉 `apl_nmsf3cmcajd04qdl7b5g` accepted |
| 版本隔离/恢复 | `wma_hml3gjjipnq6svamoabg` / `wma_qefme9d4gp75qlh9u8dg` | `wma_3oilotq77t1njgc1s780` / `wma_ntnc6j5i7idpdtul7ebg` |
| 统计 | dataThrough `2026-12-03`；installs/views/previews/installers 全 0；bookmarks/forks/issues 计数非 0；installs 0 因 `curl` 默认 UA 被 bot 过滤（非 MCP 盲区） | 同左 |
| 最终状态 | public/clear，v1.0.0+v1.0.1 published，beta withdrawn，Issue closed | 同左 |

## 4. 体验问题

1. **公开下载被引导到不可自行兑换的票据（P1）。** `yaji_create_download_ticket` 返回的 URL 绑定签发 access token；匿名 curl 为 404，服务端回归也断言同用户另一 token 为 404。两款客户端均已通过现有匿名公开 dist 下载并校验字节；该路径应作为默认指引。私有字节并非当前分发契约。
2. **上传契约要求外部 OAuth 字节载体（P1）。** `yaji_create_upload` 返回非凭据 uploadId；Agent PUT 需同账号持有 `yaji:publish` 的有效 Bearer，且签发 token 仍有效，并非一定要用同一 access token。Agent 拿不到 Bearer，本轮由操作员启动 `agent-e2e-transfer.py`（独立 OAuth 客户端）承载字节。
3. **不可满足的 scope 挑战影响会话（P1）。** 非管理员调用 `yaji_get_admin_overview`：CC 提示 `yaji:admin` 并要求 `/mcp` 重授权，非交互会话无法完成；Codex 只报传输层 `Insufficient scope`。客户端展示方式不同；基线代码和回归均确认服务端 `tools/list` 不按 scope 过滤，而且在角色前检查 scope。
4. **默认 curl 下载不计安装（P2，复核更正）。** owner 读取 7d/30d/90d 均有 `dataThrough`/`lastAggregatedAt`，installs/views/previews/installers 为 0；期间有 4 次匿名 dist 下载、2 次 Issue、likes/bookmarks/forks。dist 的 install 埋点已接通，`analytics.Decide` 排除默认 `curl/`，views 为 0 是因为没有 Web 详情浏览。产品指引不应教 Agent 更换 UA 以计数；下载和统计正对照分开验收。
5. **关闭 Issue + 关联 fixedVersion 非原子（P2）。** `yaji_update_issue` schema 无 `fixedVersionId`；`yaji_manage_issue` 有 fixedVersion 但无 state。必须 close → manage fixedVersion 两步，中间状态 `closed + fixedVersion=null`。本轮两步成功，但不符合“关闭关联固定版”的一次调用契约。
6. **写结果的领域含义不够统一（P2）。** 本轮是 auto，两客户端用匿名 GET 佐证已公开。事后基线集成确认 manual 已返回 `pending_approval` 和 `approvalId`；问题不是缺 HTTP 状态码，而是各工具没有稳定的领域结果契约。
7. **版本字段容易误读（P2）。** `latestVersion` 可为预发布 beta，`distTags.latest`/`defaultVersionId` 指向正式版；两款客户端均识别并避开了该差异。安装应通过选择器解析成固定版本。
8. **OAuth/客户端摩擦（P2）。** 本轮 CC 无 TTY 登录失败，请求了 5 个 scope（含 admin），服务端对非管理员裁剪 admin；Codex `mcp add` 进入自动登录等待。0.173.0 支持 `--oauth-client-registration`（见 §2 事后复核），自动化应分开配置与显式登录。
9. **错误 nextSteps 总体可用。** `invalid_artifact` 给出 path/reason，“补 frontmatter 后重试”一次成功；`slug_locked` 409、`report_not_open` 409、`work_archived` 409 的 nextSteps 可直接执行。`idempotency_conflict` 的 details 为空，缺少可操作的冲突信息。
10. **输出大小/上下文。** CC owner 会话到 70 万字节 stream-json，Codex 到 29 万字节；统计/审计返回对象较大。无 token 泄漏，但长会话更易碰到客户端最终摘要停驻。

## 5. 缺陷分级与最小复现

### P1

**P1-1 公开下载默认指引指向凭据绑定票据**
- 复现（隔离实例，owner token A）：
  1. MCP `yaji_create_download_ticket(workId, versionId)` → `url`。
  2. 不带凭据 `curl -i <url>` → `404 not_found`。
  3. 用同一账号的**不同** OAuth token B GET → `404`（服务端回归 `TestAgentAuthenticatedTransfer` 断言 carrier 404、issuer 200；本轮未单独构造 B token，按该契约记录）。
- 影响：默认票据步骤不可自行完成；公开且可分发的包已能通过匿名固定版 dist 下载。修复工作流而非放宽私有分发或票据绑定。
- 证据：`evidence/codex/user.sanitized.jsonl`（ticket anonymous 404）、`evidence/cc/user.sanitized.jsonl`；服务端实现 `ticketBindingMatchesActor`。

**P1-2 Agent 上传依赖外部 OAuth 字节载体**
- 行为（代码路径）：MCP `yaji_create_upload` → `uploadId`；Agent 分支只返回 OAuth 模式 URL，`authorizeUploadRequest` 要求同账号有效 Bearer，无凭据 PUT 返回 404；Agent 没有 token，必须由操作员启动独立 OAuth 适配器才能写入字节。本轮实际使用适配器完成字节。
- 影响：Agent 无法自主创建版本；“完整业务闭环”依赖人工/操作员适配器。
- 证据：`evidence/cc/owner1.sanitized.jsonl`、`evidence/codex/owner1.sanitized.jsonl`；传输适配器日志 `evidence/server/adapter-serve.log`。

**P1-3 不可获得的 scope 被暴露并触发错误的重授权**
- 复现：owner 账号调用 `yaji_get_admin_overview`；CC 输出 “MCP server yaji needs additional permissions ... run /mcp to re-authenticate”；后续同服务器调用可能失败，非交互会话无法 `/mcp` 重授权。Codex 仅得到 `Insufficient scope`，无 code/nextSteps。
- 归因：服务端全量发现，调用先查 scope 后查角色；member 无法补授 admin 却收到挑战。保留可补授 scope 的 step-up，拟议错误与工具发现规范见主方案 §2.3。
- 影响：Agent 探索工具时的普通错误会升级为会话级认证摩擦；错误不可恢复。
- 证据：`evidence/cc/owner1.sanitized.jsonl`、`evidence/codex/owner1.sanitized.jsonl`；合规分析见 `MCP-COMPLIANCE-REVIEW.md` §2.1。

### P2

- P2-0 统计 installs 0：`curl/` UA 被 `analytics.Decide` 过滤；dist 安装埋点已接线。按真实下载与独立统计正对照分别验收（主方案 §2.4）。
- P2-1 Issue close+fixedVersion 非原子（见 §4.5）。
- P2-2 写结果的领域契约不够统一（见 §4.6）。
- P2-3 容易把 `latestVersion` 误当稳定安装标签（见 §4.7）。
- P2-4 配置与 OAuth 自动登录混在同一步；CC 无 TTY 失败、scope 请求与授予不同（见 §4.8）。
- P2-5 `idempotency_conflict` details 为空，缺少可操作的冲突信息。
- 原 P2-6：现场未验证分片字节闭环，现并入 P1-2 的上传验收，不独立提出修复。

### 客户端差异

| 项 | Claude Code 2.1.318 | Codex CLI 0.173.0 |
|---|---|---|
| MCP 协议 | 2025-11-25 | 2025-06-18 |
| 工具发现 | 懒加载 `ToolSearch`，工具名 `mcp__<server>__<tool>` | 直接暴露，多服务器同名工具用 server 字段区分 |
| scope 拒绝 | 提示需重授权，服务器状态可能变为 unauthenticated | 传输层 `Insufficient scope`，无结构化错误 |
| 登录 | 本轮无 TTY 登录失败；请求 5 个 scope（含 admin），非管理员授予时裁剪 | `mcp add` 可自动尝试登录；`add` 和 `login` 都支持 `--oauth-client-registration dcr`，分别只影响当次登录 |
| 会话稳定性 | 多个长上下文会话在最终摘要停驻 | 同样有停驻；但业务调用完成 |
| 输出可读性 | stream-json 易解析，事件多 | JSON 事件紧凑，部分内置工具（js/node_repl）混入需过滤 |

## 6. 脱敏证据索引

| 路径 | 内容 |
|---|---|
| [01-environment.md](01-environment.md) | 环境、版本、协议、账号角色 |
| [ROOT-CAUSE-AND-FIX-PLAN.md](ROOT-CAUSE-AND-FIX-PLAN.md) | 已知缺陷代码级根因、修复方案、测试与兼容策略 |
| [MCP-COMPLIANCE-REVIEW.md](MCP-COMPLIANCE-REVIEW.md) | 两款客户端所用 MCP 版本的合规与互操作边界 |
| `evidence/cc/owner1.sanitized.jsonl` | CC 创建/上传/发布/公开/beta/票据/scope 边界 |
| `evidence/cc/owner2.sanitized.jsonl` | CC 修复 v1.0.1、Issue 关闭、统计、归档、slug、幂等 |
| `evidence/cc/user.sanitized.jsonl` | CC 下载/SHA、运行/diff、Issue、社交、举报、边界、交叉复核 |
| `evidence/cc/admin1.sanitized.jsonl` | CC 举报处置、Issue hide/unhide、版本隔离/恢复、下架 410 |
| `evidence/cc/appeal.sanitized.jsonl` | CC 申诉提交、410 证据 |
| `evidence/cc/admin2.sanitized.jsonl` | CC 申诉 accepted、恢复、审计 |
| `evidence/codex/*.sanitized.jsonl` | Codex 对应六个阶段 |
| `evidence/cc/result-*.json`、`evidence/codex/result-*.json` | Agent 结果；`reconstructed` 标记者为会话停驻后由转录/DB 重建 |
| `artifacts/cc-v1.0.0.tgz`、`codex-v1.0.0.tgz` | 两客户端 v1.0.0 分发包 |
| `artifacts/cc-v1.0.1.zip`、`codex-v1.0.1.zip` | 修复包 |
| `artifacts/input.json`、`expected.md`、`*-diff.patch`、`*-buggy-weekly.md` | 复现输入/期望/差异 |
| `/tmp/yaji-agent-verify-2026-12-03/logs/*` | 原始会话（未提交；收尾清理时已删除，保留本目录脱敏证据） |
| `/var/folders/.../yaji-ga/stack-yaji-p4-mcpverify-e7184d15/` | 隔离栈 state（含密码；收尾清理时已删除，未提交） |

脱敏：所有 capability URL 的 token 已替换为 `<capability-token-redacted>`；OAuth authorize URL/Cookie/Bearer/密码/模型密钥未进入证据；私有 Issue 内容未导出。对 `evidence/*/*.jsonl` 扫描 `access_token|refresh_token|eyJhbGci|/api/transfers/downloads/[A-Za-z0-9_-]{20,}|oauth/authorize\?response_type` 为空。

## 7. 未验证项与建议

未验证：
- 分片上传的完整字节闭环（创建/取 part 指令有工具，但适配器只支持整包 PUT）。
- 下载票据过期/撤销后的字节行为（本轮只验证匿名/异 token 404，未测自然过期）。
- 作品预览站/`yaji_create_preview_ticket` 的浏览器预览；本轮只验证 skill 包解包/运行。
- 首次公开 manual 审批（实例为 auto；202/审批未现场触发）。
- 管理员成员停用/启用、精选、镜像健康（只读了部分队列/overview）。
- 举报 `reviewing`/`dismissed` 分支与申诉 rejected 分支（本轮只走 resolved/accepted）。
- 限流、OAuth refresh 过期、断线中途重放（只测了同键重放/冲突）。
- 别名 308（只测首次发布后 slug 锁定 409）。

**后续：** 以上是现场范围；[整体架构复评](ROOT-CAUSE-AND-FIX-PLAN.md#0-整体架构复评)中的跨服务结论是后续代码审核，不是本轮现场观察。定向基线复核和候选版本门槛分别见[主方案 §4](ROOT-CAUSE-AND-FIX-PLAN.md#4-验证与退出标准)。后续各客户端/角色使用隔离工作目录（本轮 CC owner2 发现过 Codex 预置 zip，未使用）；允许正常用户 OAuth 同意，不允许用操作员字节适配器或 Web 补做来通过新方案验收。
