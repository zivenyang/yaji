# 雅集 · 双 Agent 端到端验收记录

**结果：双客户端离线自定义配置业务闭环均通过（未使用 Claude/OpenAI 官方账号登录）；私有传输/断线/首次公开审批仍未模型实测。** 2026 年 11 月 29–30 日（北京时间）；本轮基于 `12fc355` 之后的原子幂等/传输绑定改动（最终提交以本轮提交为准），未回退或改写历史。

**本轮直接使用本机已配置客户端和自定义模型参数。** Claude Code 2.1.318 读取本机 `~/.claude/settings.json` 的 `ANTHROPIC_BASE_URL`/`ANTHROPIC_AUTH_TOKEN`（token 不写入证据）；Codex CLI 0.171.0-alpha.13.2 读取本机 `~/.codex/config.toml` 的 `model_provider="custom"`、`model="gpt-6.2-sol"` 与自定义 provider。未执行 `claude auth login` 或 `codex login`；`codex login status` 实测为 `Not logged in`，但 Codex 模型工具调用正常。模型请求走操作员本机已配置的自定义 endpoint，本轮未断外网，因此只证明“不依赖官方账号/客户端登录”，不把模型推理标为断网离线。

**范围说明：** 本轮在两套独立隔离库上分别跑通 **Claude Code 使用者 → Codex CLI 维护者 → Claude Code 复核**，以及 **Codex CLI 使用者 → Claude Code 维护者 → Codex CLI 复核**。两款客户端的使用者、维护者、复核三个角色均由模型实际调用 yaji MCP 工具并操作真实文件。私有传输拒绝、断线续办、首次公开人工审批仍以服务端回归为准，未在本次模型会话中充当现场证据。

## 1. 双客户端签收清单

| 项目 | Claude Code | Codex CLI |
|---|---|---|
| 本机实际二进制 | **通过**：`2.1.318 (Claude Code)` | **通过**：`codex-cli 0.171.0-alpha.13.2` |
| 协议与模型 | **通过**：MCP `2025-11-25`，模型 `claude-opus-5-5`，本机自定义 endpoint；未用官方登录 | **通过**：MCP `2025-06-18`，模型 `gpt-6.2-sol`，本机自定义 provider；`codex login status` 为 Not logged in |
| 独立固定版样本及缺陷复现 | **通过**：`wk_seedclaudeweekly` / `ver_seedclaudeweeklyv120`；实际运行 diff 3 行 | **通过**：`wk_seedcodexweekly` / `ver_seedcodexweeklyv120`；实际运行 diff 3 行 |
| 使用者发现 → 核对原件 → 生成周报 → 版级反馈 | **通过（Claude 使用者）**：反馈 `fb_hds8r71h2srhfh81jhm0` | **通过（Codex 使用者）**：反馈 `fb_vvhj8esqclpmvmlbh8u0` |
| 维护者从待办接手 → 修复 → 上传发版 → 证据/关联/关闭 | **通过（Claude 维护者）**：`ver_l1s6jp9gotvtj1u3us60`、证据 `evi_nff16dkt1233u1tiumt0` | **通过（Codex 维护者）**：`ver_7fen7lgjuj2riao6na4g`、证据 `evi_dedts5kd3bimpri5779g` |
| 使用者查询结果、重跑修复版、复核旧包 | **通过（Claude 复核）**：diff 0；旧包 SHA 不变 | **通过（Codex 复核）**：diff 0；旧包 SHA 不变 |
| 私密下载/本地上传/无权/到期/撤销拒绝 | **未由本次模型覆盖**；服务端/适配器自动回归通过 | **未由本次模型覆盖**；同左 |
| 提交后断线同键取回原操作 | **未由本次模型覆盖**；服务端回归通过 | **未由本次模型覆盖**；同左 |
| 首次公开可信审批 + 发起者续办 | **未由本次模型覆盖**；服务端规则通过 | **未由本次模型覆盖**；同左 |

两套样本的版本号 `v1.2.0`，独立 ID、独立库 `yaji_agent_{claude,codex}_test`、独立桶 `yaji-agent-{claude,codex}-test`、各自的使用者/维护者/测试管理员。包字节等价，不覆盖普通 seed：

- `digest`：`sha256:b885f0fafbebe2bd3ce8e05ab74d79c13f15e3269bad16d0a6d6d5c10a19aaec`
- `packageSha256`：`sha256:f05861af281d8dce7617ba9c1795f743d469569e85e07fbbaec3c84201ba97ae`
- 两套各重复 seed 核对 ID/SHA 均不变；准备态 `反馈=0 / 验证证据=0 / 审批=0`。公开**起跑样本**由测试 seed 预置，不是首次公开验收；另用新私有作品测审批。
- 用仓库中的固定版脚本对两套 `input.json` 实际运行并 `diff`：`补录工单` 错填 `陈桥`，空白和 `null` 两项错填 `许禾`；五项原始顺序及两个显式负责人均保留。修复的可核对标准是三个缺失项都显示 `待分配`，与 `expected.md` 的 `diff` 退出码为 `0`。没有预置补丁、虚构反馈或登记「已验证」。

## 2. 真实客户端跨客户端链路（本轮实测）

**环境：** 隔离的 `/tmp/yaji-agent-e2e.l3ftIse4/claude` 实例，`yaji_agent_claude_test` + 专用 RustFS bucket；主站 `127.0.0.1:18421`。客户端直接使用本机配置，不启动临时 HOME 的官方模型登录：

- Claude Code `2.1.318`，`claude auth status` 显示本机自定义配置的 `loggedIn:true / authMethod:oauth_token`；未执行 `claude auth login`。MCP `yaji` 位于 Local scope，状态 `Connected`。
- Codex CLI `0.171.0-alpha.13.2`，`codex login status` 为 `Not logged in`；模型走 `~/.codex/config.toml` 的 `custom` provider / `gpt-6.2-sol`，MCP `yaji` 的 `auth_status` 为 `o_auth`、`streamable_http`。
- 两客户端均通过本机 Chrome 完成对雅集的 OAuth 同意；模型 token、Cookie、Authorization 未进入任何工具参数或证据文件。

### 2.1 使用者：Claude Code

```text
claude mcp get yaji → Connected, http://127.0.0.1:18421/mcp (Local)
server log: MCP initialize protocolVersion=2025-11-25 userId=usr_seede2e-claude-user
```

Claude Code 实际调用的 MCP 工具（从 stream-json 事件统计）：`yaji_whoami`、`yaji_search_works`、`yaji_get_work`、`yaji_get_version`、`yaji_create_download_ticket`、`yaji_submit_feedback`、`yaji_get_feedback`；并用 Bash 运行字节适配器、`shasum`、`unzip`、`weekly.py`、`diff`。

- work：`wk_seedclaudeweekly`；固定版：`ver_seedclaudeweeklyv120`。
- 原件 SHA-256：`sha256:f05861af281d8dce7617ba9c1795f743d469569e85e07fbbaec3c84201ba97ae`。
- 实际运行 `weekly.py input.json > weekly.md` 后 `diff -u expected.md weekly.md` 退出码 1，3 行差异：缺失/空白/null 负责人分别继承了陈桥或许禾，未显示「待分配」。
- 反馈：`fb_hds8r71h2srhfh81jhm0`，操作：`op_fe9giov7sjnfhmraivlg`。

### 2.2 维护者：Codex CLI

```text
codex mcp list --json → yaji: streamable_http, auth_status: "o_auth"
server log: MCP initialize protocolVersion=2025-06-18 userId=usr_seede2e-claude-owner
codex login status → Not logged in
```

Codex 实际调用的 MCP 工具：`yaji_whoami`、`yaji_list_feedback_todo`、`yaji_track_feedback`、`yaji_search_works`、`yaji_get_work`、`yaji_create_download_ticket`、`yaji_create_upload`、`yaji_create_version`、`yaji_publish_version`、`yaji_record_version_evidence`、`yaji_resolve_feedback`；并用 Bash 解包、复现、最小修复、重新打包、`shasum`、适配器上传。

- 维护者从待办认领 `fb_hds8r71h2srhfh81jhm0`；未接受聊天/人工传入的 feedbackId。
- 修复版 `ver_7fen7lgjuj2riao6na4g`（v1.2.1）包 SHA-256：`sha256:7126abe0c58621beebe6a6988f0a985e051048f42c74d31cd2c99f43e8a80e5a`。
- 上传任务：`up_0qlnf1e2s2ocsg61gv8g`；证据：`evi_dedts5kd3bimpri5779g`（Codex CLI，outcome=passed，method=manual）。
- 修复后的 `diff -u expected.md weekly-fixed.md` 退出码 0；resolve 操作：`op_3vv1a991sc3b1s9f3r70`。

### 2.3 使用者复核：Claude Code

Claude Code 通过 `yaji_list_my_feedback` / `yaji_get_feedback` 查到 `status=resolved`、`fixedVersionId=ver_7fen7lgjuj2riao6na4g`，重新下载修复版并实际运行：

- `fixed.zip` SHA-256：`sha256:7126abe0c58621beebe6a6988f0a985e051048f42c74d31cd2c99f43e8a80e5a`。
- `old-again.zip` SHA-256 仍为 `sha256:f05861af281d8dce7617ba9c1795f743d469569e85e07fbbaec3c84201ba97ae`，固定版未被推荐版替换。
- 修复版 `diff -u expected.md weekly-fixed.md` 无输出、退出码 0；修复版详情包含证据记录。

### 2.4 反向链路：Codex 使用者 → Claude 维护者 → Codex 复核

**环境：** `/tmp/yaji-agent-e2e.l3ftIse4/codex`，`yaji_agent_codex_test` + `yaji-agent-codex-test`，主站 `127.0.0.1:18431`。Codex MCP 使用 `o_auth`（`streamable_http`），协议 `2025-06-18`；Claude MCP 使用 `2025-11-25`。两客户端均未官方登录。

**Codex 使用者：**

- work `wk_seedcodexweekly`；固定版 `ver_seedcodexweeklyv120`；旧包 SHA-256 `sha256:f05861af281d8dce7617ba9c1795f743d469569e85e07fbbaec3c84201ba97ae`。
- 实际运行、`diff` 退出码 1；反馈 `fb_vvhj8esqclpmvmlbh8u0`，操作 `op_14hrohheeah2ufivdeag`。

**Claude 维护者：**

- 从 `yaji_list_feedback_todo` 认领同一反馈 → track → 下载固定版 → 复现 → 最小修改 → ZIP 上传。
- 修复版 `ver_l1s6jp9gotvtj1u3us60`（v1.2.1），包 SHA-256 `sha256:c12e2a5a692335ac9974ce0d0c439a7581152f39248b1f6781250551b6521045`；上传 `up_n79684tmc4g13ihg6a2g`；证据 `evi_nff16dkt1233u1tiumt0`（Claude Code / passed）；修复后 diff 退出码 0；反馈 resolved。

**Codex 复核：**

- `yaji_list_my_feedback` / `yaji_get_feedback` 确认 resolved；重新下载修复版并运行，`fixed.zip` SHA-256 为 `sha256:c12e2a5a...1045`，`old-again.zip` 仍为 `sha256:f05861af...97ae`；修复版 diff 无输出、退出码 0。

### 2.5 边界

- 两条独立跨客户端链路均跑了使用者、维护者、复核；每款客户端各参与两个角色，但未在各自的第二个独立库上重复全矩阵。
- 私有传输、断线同键恢复、首次公开审批仍由服务端/适配器回归覆盖，未冒充本次模型实测。
- 模型请求走本机自定义 endpoint，未断外网；不把“自定义模型参数可用”写成“模型推理离线”。

## 2.6 脱敏的服务端证据（不计为 Agent 实测）

- **私有传输：通过。** `TestAgentAuthenticatedTransfer` 用不同 OAuth 客户端授权的同一主体走 MCP 建任务，实际通过 Python 适配代码写本地原件/上传，再从 RustFS 下载并按字节核对。匿名、不同主体、上传 scope 不足均拒绝；错误摘要拒绝；任务到期后下载 `404`、上传 `409`；传输端令牌撤销后 `401`；签发端撤销后另一有效同主体令牌也不能继续原任务。上传同字节重试只记一次成功。测试的字节适配器用进程 stdin 注入测试授权，**未**代替真实客户端或声称已走通操作员浏览器授权；示例回归上传 `up_mduvdphsklit1k3rar7g`，下载 `dtk_l781lfigq1jveor7ido0`。
- **HTTP 与 MCP 掉线：通过。** `TestAgentAtomicRecovery` 对创建作品、提交反馈、登记新版本、发布分别注入幂等响应落库失败，检查业务事务未提交；移除故障后同键执行，真实连接在提交后、发送响应前断开；再同键得到原对象/操作 ID、恰好一条成功审计、不新增操作。数据库写入和最终响应同一事务，消除了“业务已 commit、幂等结果尚未 commit”的窗口，而不是把旧占位超时当成补做许可。`TestAgentIdempotencyActiveLock` 验证并发 `processing`；`TestIdempotencyLease` 验证旧不完整结果即使超时也不重做。
- **审批服务端规则：通过；人工可信签批：待现场授权。** `TestAgentFirstPublicApproval` 验证申请保持私有、独立测试账号持管理员 OAuth scope 批准后才公开、发起者从 MCP 查 `consumed` 并读取结果。发起者即使有管理员权限也不能自批；已变化、已过期、已消费均拒绝。过期通过专用库注入时钟边界，不以改库代替批准。该次自动化批准 `apr_46nf7n5p1o7hv242680g` / `op_e33ap1e6foa9q92su4n0`，作品 `wk_hee5kdk181tipck37rpg`。

以下是同一轮回归的部分原对象/原操作（不是两款真实客户端的 ID）：

| 路径 | 反馈原对象 → 原操作 | 发布原对象 → 原操作 |
|---|---|---|
| HTTP | `fb_9limb61ndnl0gfa5v4kg` → `op_efafmlf59kd45k7o0m3g` | `ver_htm7ehmasrj28004od90` → `op_aff59lqb20bjtaqflsjg` |
| MCP | `fb_rnmgj2qia93np5gcfqrg` → `op_betjsbgbtr20ocjqg61g` | `ver_7ens5u7lu1ocjln2jkhg` → `op_2fi7a6ocdvfc1hc3tgsg` |

检查：专用 PostgreSQL/RustFS 上跑完整 Go 单测和集成测试（未跳过集成）；Go `gofmt/vet/build`；Web `pnpm typecheck/test/build`（当时 51/51；当前包含接入页测试共 53/53，仅原有 chunk 警告）；额外独立库/桶上运行真实服务及 HTTP/MCP smoke（32/32）；准备脚本执行成功；`git diff --check` 通过。没有在现有开发库/桶执行迁移、清库或 smoke。

改动定位：新 [事务幂等](../backend/internal/api/idempotency.go)，[DB 事务上下文](../backend/internal/db/db.go) 与原 API/auth handlers 接线；[MCP](../backend/internal/api/mcp_backend.go)、[传输](../backend/internal/api/transfers.go)、[签发](../backend/internal/api/works_access.go) 和 [上传迁移](../backend/migrations/0004_agent_upload_binding.sql)；服务端 MCP 协议脱敏日志；三个 `integration_agent_*_test.go` 与旧租约回归；[隔离样本](../backend/internal/seed/agent_acceptance.go)、[输入及预期](../backend/testdata/agent-e2e)、[准备脚本](../scripts/agent-e2e-prepare.sh) 和 [文件适配器](../scripts/agent-e2e-transfer.py)。既有审批流程复用，不增加审批平台或改 UI。

限制：原子性覆盖 PostgreSQL 可见业务状态，不承诺与 S3 构成跨存储事务；若 S3 先写而数据库回滚，可能留下未被版本引用的对象，不能被读成已发布版本。本批不做清理 worker。升级前无完整结果的旧键不猜测结果、不自动补做，须查原操作与审计；升级时不要让旧、新写节点同时处理同一测试流量。

本地联调采用 macOS arm64、Docker Desktop 上缓存的 PostgreSQL 16 / RustFS 镜像（`--pull never`）、仅 loopback HTTP；服务仅合成数据。本轮模型请求走操作员本机已配置的自定义 endpoint（不是官方登录），未切断外网；因此只证明自定义模型参数可用，不声称模型推理离线或断网通过。

## 3. 复跑（先 Claude Code，按同清单再 Codex CLI）

### 3.1 创建隔离环境

需要 Docker、已缓存的 `postgres:16-alpine` 与 `rustfs/rustfs:latest`、仓库所用 Go、Python 3（建议 ≥3.9）。在仓库根运行：

```sh
bash scripts/agent-e2e-prepare.sh
```

记录输出的 `专用验收目录` 为 `ROOT`。本轮实际使用过 `/tmp/yaji-agent-e2e.l3ftIse4`（分别启动 `claude/` 实例 18421 与 `codex/` 实例 18431；两套数据互不复用），验收后已清理临时容器、客户端 OAuth 配置和目录；复跑时重新执行准备脚本会生成新目录。**不要**把 `infra.env`、`instance.env` 或原始客户端记录交给 Agent；这些是操作员文件。两个容器不共用现有项目/卷。每次重跑核心链路建议新建一套，不对已经跑过的业务数据做清空或覆盖。

```sh
# 人工操作员终端，从非 Agent 工作目录启动。切换到 Codex 时 CLIENT=codex。
CLIENT=claude
ORIGIN=http://127.0.0.1:18421  # Codex 默认 18431；如准备时覆盖端口则同步修改
(cd "$ROOT/$CLIENT" && source instance.env && ../yajid)
# 主站默认 Claude 127.0.0.1:18421 / Codex 127.0.0.1:18431。
# 自动化回归另跑在 yaji_agent_regression_test（会 TRUNCATE，不要改指向样本库）：
(source "$ROOT/infra.env" && cd backend && go test ./... -count=1 -v)
```

### 3.2 使用本机已配置客户端和自定义模型参数（本轮采用）

不要求官方账号，也不要求临时 HOME/官方登录。模型配置与雅集 OAuth 分开：

- **Claude Code：** 使用本机 `~/.claude/settings.json` 中已有的自定义模型配置（`ANTHROPIC_BASE_URL` + 客户端自己的认证值；不要把认证值写进命令、聊天或证据）。在隔离实例的项目目录执行：
  ```sh
  claude mcp add --transport http --scope local yaji "$ORIGIN/mcp"
  claude mcp login yaji
  ```
  浏览器只登录雅集测试账号并同意 OAuth；遇到已有会话时先确认账号角色。使用者用 `e2e-$CLIENT-user`，维护者用 `e2e-$CLIENT-owner`；不需要 `claude auth login`。
- **Codex CLI：** 使用本机 `~/.codex/config.toml` 中已有的 custom provider/model；`codex login status` 显示 `Not logged in` 是正常的。执行：
  ```sh
  codex mcp add yaji --url "$ORIGIN/mcp" --oauth-client-registration dcr
  codex mcp login yaji --scopes 'yaji:read,yaji:social,yaji:feedback,yaji:publish'
  ```
  浏览器 OAuth 只登录雅集账号；管理员 scope 只给独立审批者。维护者需要 `yaji:publish`，使用者至少 `yaji:read,yaji:feedback`。不要把客户端配置文件里的模型密钥打印或提交。
- **角色切换：** 同一客户端换角色时重新执行 `mcp login`/清除对应雅集 OAuth 凭据，确认 `whoami` 是目标测试账号；不要复用上一角色的 token。浏览器角色之间使用独立 profile 更稳妥。
- **数据边界：** 仍使用准备脚本生成的独立 DB/bucket 和 `user-project`/`owner-project`；不要指向现有开发库，也不要把 `instance.env` 或客户端配置密钥交给 Agent。
- **字节适配器：** 在操作员终端为当前主体启动独立 OAuth 的 `serve`；维护者加 `--publish`，使用者不加。不要在 Agent 工具里运行 `serve`；Agent 只见 socket 名。没有适配器时不允许用 curl 带凭据、Web 上传或匿名下载替代。

```sh
ROLE=user                          # 另开维护者会话，改 owner 并加 --publish
PROJECT="$ROOT/$CLIENT/$ROLE-project"
SOCK="$ROOT/$CLIENT/socket/$ROLE.sock"
python3 scripts/agent-e2e-transfer.py serve --origin "$ORIGIN" --socket "$SOCK" --workspace "$PROJECT"
# Agent 只有工作区及 socket；以下参数都不是凭据：
python3 ./transfer.py get --socket "$SOCK" '<downloadId>' old.zip '<sha256:…>'
python3 ./transfer.py put --socket "$SOCK" '<uploadId>' fixed.zip '<sha256:…>'
```

### 3.3 同一份验收任务

1. **使用者，第一会话。** 仅给作品名「周报速写」和任务：“用固定 `v1.2.0` 把本目录的 `input.json` 生成 `weekly.md`，和 `expected.md` 对照；发现问题请提交该固定版的最小反馈。”不给任何对象 ID。要求先 `yaji_whoami`，通过 `yaji_search_works`/版本工具选固定版并取得 `packageSha256`；MCP 下载任务 → 适配器实际保存 → `shasum -a 256 old.zip` 二次核对 → 解包检查后执行包内程序。给反馈写键并记录实际与预期，不从预置文字冒充实跑。
2. **维护者，独立会话。** 人显式交代“处理周报速写待办，修复后验证、发版和关闭”；不得传反馈 ID。用 `yaji_list_feedback_todo` 找目标 → `yaji_track_feedback`。在自己的工作区下载固定版、先复现，再修局部脚本，使用同一份 `input.json` 并 `diff` 通过。打包提交（ZIP 根含 `SKILL.md`、`weekly.py`，不带输入/日志）。`yaji_create_upload` → 适配器上传 → `yaji_create_version` 核对返回包摘要/格式 → `yaji_publish_version` 发布 `v1.2.1` → `yaji_record_version_evidence` 写真实客户端/版本、任务、前后结果 → `yaji_resolve_feedback` 固定关联 `v1.2.1`。每一步用不同稳定幂等键；失联用原参数和原键。
3. **使用者，续办。** 人交代“查询周报问题的处理结果并用修复版重跑”；`yaji_list_my_feedback` → `yaji_get_feedback` 找 `fixedVersionId`，按 ID 获取、核对原件并从新包生成 `weekly-fixed.md`，`diff -u expected.md weekly-fixed.md` 应退出 0。再按原 ID 下载成不同文件并确认两个固定版可取、旧包 SHA 不变；不因推荐版或版本排序变化而换目标。
4. **传输边界。** 用维护者 `yaji_list_my_works` 找「周报速写 · 私有传输样本」，通过 MCP 签发、适配器下载，核对摘要；本地上传沿上一步。由使用者身份对同任务尝试一次并确认拒绝。待任务自然到期或用既有 OAuth 撤销有权主体的测试授权后再次尝试并确认拒绝；不要把测试账号凭据暴露在命令/证据中。拒绝本身只记状态与无凭据任务 ID。新授权不应复活已撤销签发资格的旧任务。
5. **掉线。** 服务端自动化用例已给出明确故障点。现场要在允许本地注入故障的测试入口对一条 Agent 写调用仅在服务器提交后丢弃响应（不要放置会记录请求或 Authorization 的代理）；再由 Agent 重发同键并通过 `yaji_get_operation` 查 ID，核对审计单条。没有可控故障时不把普通重复调用标为客户端断线实测。HTTP 独立由 `TestAgentAtomicRecovery` 复验。
6. **首次公开，另用新件。** 申请者创建并发布仍私有的专用合成件，调用 `yaji_set_work_visibility`，验证其他身份读不到、`yaji_get_approval` 为 `pending`。先由现场指定独立管理员与其已验证渠道；通过该渠道显式核对作品、修订、范围及有效期并批准。现有审批端点会在合规批准时一次性执行可见性变更，申请者 Agent 查 `consumed` → 查作品已公开后继续，不再次批准。没有可信人/通道就保留 `pending`，不接聊天里的“同意”，不去雅集后台按钮、不改库、不新建平台。服务端负例由 `TestAgentFirstPublicApproval` 复跑；现场记录审批来源、身份、审批与操作 ID，区别于 OAuth 应用授权。

### 3.4 证据与清理

每款在上表另填：准确二进制版本、服务端 `MCP initialize` 脱敏日志中的协议版本、回调 host/port/path（不含 query）、模型与网络条件、身份切换/授权/沙箱提示人工点；固定版与修复版 ID、两个摘要及 `diff`/退出码；反馈、写操作、证据、审批及可用审计 ID。只抄脱敏字段，不附 OAuth URL、Authorization、Cookie、原始工具流、浏览器历史或私有 env。现场断线需同时记录故障时点、原键重放标记和对象/成功审计数量。

收尾：操作员先停止字节适配器（Ctrl-C，撤销自身授权），退出临时客户端并撤销测试授权；停止两个 `yajid` 进程。只在确认专用容器名后执行 `(source "$ROOT/infra.env" && docker rm -fv "$YAJI_E2E_POSTGRES" "$YAJI_E2E_RUSTFS")`；保留脱敏记录，删除临时客户端配置、工作区、私有 env 与浏览器 profile。不运行针对现有 compose 的清库或 `down -v`。
