# 真实客户端远程 MCP 端到端验收入口（A6/B4）

> M2 使用[隔离验收](../../docs/m2-identity.md)启动测试 issuer、真实 Chrome 和两款 CLI。单独运行 oauth_login.py 时指定 --session-file，提供仅本人可读的目标雅集测试会话。以下历史 GA 栈和模型环境示例不属于本次 M2 登录验收。

用**真实** Claude Code 2.1.318 与 Codex CLI 0.173.0，各自在独立工作目录、独立隔离栈
（独立 compose project / PostgreSQL / RustFS / 端口 / 库 / 桶 / OAuth 客户端）中完成：

1. 正常 OAuth 同意（DCR + PKCE，`--no-browser` 授权页由脚本按普通用户语义提交）；
2. `yaji_whoami`；
3. 创建作品；
4. 整包 `yaji_create_upload(transferMode="put_grant")` → `yaji_issue_upload_grant` → 客户端
   自己用 Bash/HTTP `PUT /api/transfers/ingress/{uploadId}` → `yaji_complete_upload`；
5. `yaji_create_version` → `yaji_publish_version` → 公开；
6. `yaji_resolve_package` 固定版 → **匿名**下载 dist 并校验 SHA-256/大小；
7. `yaji_create_issue`；
8. 修复版 `multipart` + `put_grant`（>10 MiB，客户端自己切片、逐片签发/`PUT`/`complete`）→
   `yaji_create_version` → `yaji_publish_version`；
9. `yaji_manage_issue(action="resolve")` 原子关闭并关联修复版，`yaji_get_issue` 复核。

字节 `PUT` 由客户端自己的 Bash 完成；OAuth 令牌只存在于客户端自己的凭据存储，脚本不读取、
不导出、不写入环境变量，也不会把操作员适配器当作字节载体。

## 前置

| 依赖 | 说明 |
|---|---|
| Docker | 隔离栈使用独立 compose project，端口/卷/库/桶随机；不接触 `yaji-ga` 生产栈 |
| Go 1.27+ | `ga-isolated-stack.sh` 在当前工作树构建 `yajid` 等二进制 |
| Claude Code `2.1.318` | 默认 `~/.local/bin/claude`，可用 `E2E_CLAUDE_BIN` 覆盖；需要本机已登录模型账号（脚本不读取其凭据） |
| Codex CLI `0.173.0` | 默认 `~/.nvm/versions/node/v24.19.0/bin/codex`，可用 `E2E_CODEX_BIN` 覆盖；需要 `~/.codex/config.toml` 提供模型 provider 配置 |
| Python 3 | 驱动 OAuth 同意、脱敏、独立校验（仅标准库） |
| PostgreSQL 客户端容器 | 独立校验用 `docker exec` 只读查询隔离 PG，不写业务数据 |

## 运行

```bash
# 两款客户端依次各起一套隔离栈、跑完整流程、收尾 down
bash scripts/agent-client-e2e/run.sh

# 只跑 Claude Code（或 Codex）
bash scripts/agent-client-e2e/run.sh --client cc
bash scripts/agent-client-e2e/run.sh --client codex

# 保留隔离栈排障（结束后按打印的 STATE_FILE 手动 down）
bash scripts/agent-client-e2e/run.sh --client cc --keep

# 指定工作目录/证据目录/超时
bash scripts/agent-client-e2e/run.sh --work-root /tmp/e2e --evidence-root /tmp/e2e-evidence --timeout-min 40
```

退出码：`0` 全部 PASS；`1` 存在 FAIL/BLOCKED；`2` 前置或隔离栈启动失败。

### 参数

| 参数 | 默认 | 说明 |
|---|---|---|
| `--client cc\|codex\|both` | `both` | 运行哪些客户端 |
| `--work-root DIR` | `/tmp/yaji-agent-client-e2e-<ts>` | 客户端工作目录/原始转录/临时包 |
| `--evidence-root DIR` | `docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/clients` | 脱敏证据输出根 |
| `--timeout-min N` | `60` | 单个客户端 Agent 运行超时 |
| `--keep` | 关 | 保留隔离栈（打印 `STATE_FILE` 路径） |
| `--keep-auth` | 关 | 保留客户端登录态/隔离 `CODEX_HOME`（默认清理） |

## 证据

`<evidence-root>/<cc|codex>/`：

| 文件 | 内容 |
|---|---|
| `oauth.json` | 客户端版本、`mcp login` 命令、请求 scope、resource、回调 host、各步状态码、退出码；**无 token/授权码/Cookie** |
| `commands.log` | 客户端 Bash 命令与 MCP 工具调用摘要（`X-Yaji-Transfer-Token` 等全部脱敏） |
| `transcript.sanitized.jsonl` | 逐事件脱敏转录（工具名/参数/结果摘要；长文本截断） |
| `tool-calls.json` | MCP 工具调用计数与工具名清单 |
| `agent-final.md` | 客户端最终回复（脱敏） |
| `agent-result.json` | 客户端自述 ID/SHA（脱敏副本；缺失表示客户端未写结果） |
| `result.json` | **独立校验**结果：OAuth/各步骤 PASS/FAIL、DB 事实、匿名下载 SHA、客户端自述与 DB 一致性 |
| `build-facts.txt` | 本次隔离栈实际使用的 `yajid` 二进制 SHA-256/大小/`go version -m` 构建信息、栈 compose 镜像 |
| `prompt.md`、`run.log`、`run-meta.json`、`setup.log`、`oauth-run.log` | 复跑与排障上下文 |
| `<evidence-root>/summary.json` | 两款客户端汇总 |
| `<evidence-root>/candidate-metadata.json`、`candidate-metadata.md` | 候选元数据：git HEAD/分支/工作树产品 diff、运行时镜像、候选发行包 SHA/commit、客户端结果/协议/清理残留 |

脱敏规则见 `sanitize.py`：`Authorization: Bearer`、`access_token`/`refresh_token`/`id_token`、
`Cookie`、`X-Yaji-Transfer-Token`、OAuth `code`/`state`/`code_verifier` 一律替换为 `<redacted>`。
原始未脱敏转录只留在 `--work-root` 临时目录，不进入仓库。

## 工作原理

- **栈**：每个客户端调用一次 `scripts/ga-isolated-stack.sh up --role client<cc|codex>`，
  并带 `YAJI_UPLOAD_PUT_GRANT_ENABLED=true`；`STATE_FILE` 只被脚本 `source` 使用，
  不导出给客户端进程。
- **OAuth**：客户端执行原生 `claude mcp login --no-browser yaji` /
  `codex mcp login yaji --no-browser --oauth-client-registration dcr --scopes ...`，
  自己完成 DCR/PKCE 并启动 loopback 回调监听。`oauth_login.py` 只把打印出的授权 URL
  当浏览器打开，以隔离栈随机开发账号（`linjian`）提交真实服务端同意表单，再把 302
  回调 URL 交给客户端自己的监听器；令牌交换由客户端完成，脚本不接触令牌响应。
- **字节**：提示词要求客户端把 `yaji_issue_upload_grant` 返回的短时 JSON 写入本地
  `chmod 600` 文件，从文件取 `url`/`headers` 用 `curl` `PUT`，随后删除文件；最终 JSON
  与证据中禁止出现该凭据。
- **独立校验**：`validate.py` 只读查询隔离 PG（works/work_versions/uploads/issues），
  并对公开 dist 做一次匿名 HTTP 下载比对 SHA/大小；再与客户端自述 ID/SHA 交叉核对。
  PASS 不采信客户端自述。

## 候选元数据（绑定 HEAD/产品 diff）

每次运行会自动执行 `record_candidate_metadata.py`：

- `--phase start`（启动任何隔离栈之前）：记录 `git rev-parse HEAD`、分支、HEAD 提交说明、
  工作树完整脏文件清单，并单独计算 **产品路径**（`backend/ web/ deploy/ go.mod go.sum
  Makefile docker-compose*` 等）的差异条目数与 diff SHA-256；同时记录运行时镜像
  （`postgres:16-alpine`、`rustfs/rustfs:1.0.7`、`nginx:alpine` 的 image ID/digest）与
  `dist/yaji-release-*.tar.gz` 发行包 SHA-256、`summary.json` 中的 gitCommit/gitDirty/version。
- 每个客户端隔离栈启动后：`build-facts.txt` 记录栈内实际 `yajid` 二进制 SHA-256、大小、
  `go version -m`（含 `vcs.revision`/`vcs.modified`）与 compose 镜像清单。
- `--phase final`：汇总各客户端 `result.json`（结果/版本/MCP 协议/13 项检查）与清理残留，
  写 `candidate-metadata.json` 和 `candidate-metadata.md`。

`candidate-metadata.md` 明确区分「产品树 clean 与否」与「docs/scripts/证据等非产品脏文件」；
证据发布前应核对产品 diff 为空且 HEAD 与候选一致。

## 清理

每个客户端跑完后还会执行 `scan_secrets.py` 扫描证据目录；发现疑似凭据直接 FAIL。
之后默认 `down` 其隔离栈（删除独立卷），并清理客户端侧登录态：
Claude Code 执行 `claude mcp logout yaji` + `claude mcp remove yaji -s local`；
Codex 删除隔离 `CODEX_HOME`。`--keep` 只保留栈，`--keep-auth` 才保留登录态。

## TLS 变体（A6-TLS）

在隔离 **TLS 入口**上复跑同一套闭环（`scripts/mcp-tls-proxy.sh up`：自签 TLS edge →
内层 frontend nginx → 隔离 yajid，canonical origin 为 `https://...`）：

```bash
# 两款客户端各起一套独立 TLS 夹具，并用 CA 环境变量让客户端/Python/curl 信任自签 CA
bash scripts/agent-client-e2e/run-tls.sh --client both
# 只跑单个客户端 / 保留栈排障
bash scripts/agent-client-e2e/run-tls.sh --client cc
bash scripts/agent-client-e2e/run-tls.sh --client codex --keep
```

- 客户端 MCP URL、OAuth authorization/token 端点、匿名 dist 下载全部为 `https`；
  **不关闭证书校验、不改系统信任、不改 `/etc/hosts`**。CA 只经进程环境注入：
  `SSL_CERT_FILE`、`NODE_EXTRA_CA_CERTS`（Claude Code / Bun）、`CODEX_CA_CERTIFICATE`
  （Codex native）、`CURL_CA_BUNDLE`（Agent Bash 里的 curl）、`REQUESTS_CA_BUNDLE`。
- 默认 TLS 主机名 `127.0.0.1`（自签证书含 `DNS:127.0.0.1, IP:127.0.0.1` SAN，无需改 hosts）。
- 证据默认写到 `docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/clients-tls/`：
  除与明文基线相同的 `oauth.json`/`commands.log`/`transcript.sanitized.jsonl`/`result.json` 外，
  另有 `tls-stack/`（CA SHA-256、TLS 握手版本、两跳头、无 CA/明文负控、edge access log 与
  POST `/mcp`、PUT ingress、匿名 GET dist 计数）、`build-facts.txt` 及 `summary.json`/`summary.md`；
  证据根下同样生成 `candidate-metadata.json`/`candidate-metadata.md`（含 TLS 预检/CA/入口流量）。
- 每个客户端各用一套独立 TLS 夹具；结束时 `down` 两个 compose project（edge/frontend 与
  隔离 yajid/PG/RustFS），并在 `cleanup-verification.txt` 记录残留容器/网络/卷为 0。

## 已知限制与残余风险

- **模型可见短时 PUT 凭据**：按验收方案属已接受残余风险；证据严格脱敏，原始转录留在
  `/tmp`，不提交仓库。
- **Codex 模型配置**：隔离 `CODEX_HOME` 由本机 `~/.codex/config.toml` 派生（保留模型
  provider 配置，去除其它 MCP server），仅用于让真实客户端可运行；不复制任何雅集 OAuth
  凭据，运行结束删除。
- **Claude Code 模型登录**：`CLAUDE_CONFIG_DIR` 隔离会丢失本机模型登录态，因此使用默认
  客户端配置 + 项目级（local scope）MCP 条目；工作目录独立、服务器名 `yaji`，运行后删除
  该项目条目并 logout，雅集 OAuth 客户端仍是本次 DCR 新建的独立客户端。
- 大包分片（18 MiB 随机内容）用于真实多片链路，不是性能/容量压测；容量与慢链路另见
  `scripts/ga-load.sh` 等。
- 本夹具只覆盖 MCP 正常路径；管理员工具过滤、错误 Origin、TLS 反代等由其它验收项覆盖。

## 六个自然语言场景

`natural.py` 使用虚构的云杉小队记录和开发样例，每个客户端在独立实例连续完成发现、复用、创建、发布、维护与只读运营。脚本只给出自然语言委托。它通过临时工作目录中的文件、只读 SQL 与匿名 HTTP 检查结果。运行会调用实际模型，使用客户端配置的额度。请准备 Python 3.11+、Docker、Go、可从 PATH 调用的客户端及相应模型配置。

```sh
reports=$(mktemp -d)
python3 scripts/agent-client-e2e/natural.py --client cc --report "$reports/cc.json"
python3 scripts/agent-client-e2e/natural.py --client codex --report "$reports/codex.json"
```

报告写入新文件，退出时清理临时实例。只提交经过检查的脱敏结果，避免保存原始会话、OAuth 日志和客户端配置。判定标准与边界见[本轮记录](../../docs/verification/agent-natural-2026-12-14/README.md)。只检查接入包和本地样例可单独运行 `python3 scripts/agent-client-e2e/test_agent_kit.py`。

## 一个私有任务由两款客户端接力

可选的 `handoff` 场景只启动一个临时实例。Claude Code 为虚构的《云杉交接周报》创建私有文档草稿，登记仅发版的任务后退出。脚本清理第一个工作目录，再让 Codex 用同一用户和独立的 OAuth 客户端登录。第二份委托只提供作品名、版本号和本次发版条件，不传第一段会话、文件、任务 ID 或批准记录。

```sh
reports=$(mktemp -d)
python3 scripts/agent-client-e2e/natural.py --client handoff --report "$reports/handoff.json"
```

两端都用 `publish` 工具视图，委托附带本仓库公开的官方 Skill。Claude Code 限制本地内置工具，并以核对雅集身份为第一步。Codex 仅申请 `yaji:read` 和 `yaji:publish`，Claude Code 沿用客户端原生登录。真实运行会使用两端的模型额度。脚本检查同一用户的两次独立 OAuth 授权，核对查询、预览和推进的顺序。数据库中的任务、作品、版本与摘要必须和交接前一致，步骤仅增加一次 `publish`，发版与快照校验必须有同一操作的成功审计。作品须始终私有，无公开审批，匿名请求固定版应返回 404。

[本轮交接记录](../../docs/verification/harness-20261220/README.md)说明了核对方式与验证范围。只校验判定逻辑时，运行 `python3 scripts/agent-client-e2e/test_handoff.py`。该测试使用模拟记录，不调用模型，也不能替代上述真实客户端验收。

## 同一隔离实例的跨端协作验收

`cycle.py` 复用上面的自然语言驱动、OAuth 及临时栈。它使用两端已配置的模型账号，会消耗额度。发给模型的任务材料只有虚构周报、两条合成反馈、官方指引和隔离实例的相关业务结果。一次只执行一个全新实例，真实用户和共享开发服务不参与。

需要已构建的雅集 Web、Node 可加载的 `playwright-core`、Chrome、带 `.venv` 的并蒂莲后端及支持 v13 决定与验证规则的网关。发现阶段按实例接入样本核对官方 Skill 的工具契约版本。可先运行下列离线检查。

```sh
python3 -B scripts/agent-client-e2e/test_handoff.py
python3 -B scripts/agent-client-e2e/test_cycle.py
node --check scripts/agent-client-e2e/cycle-web.cjs
node -p 'require.resolve("playwright-core")'
```

在仓库根目录运行真实验收。若 Playwright 由其他项目提供，先将 `NODE_PATH` 指向相应的 `node_modules` 目录。

```sh
reports=$(mktemp -d)
python3 -B scripts/agent-client-e2e/cycle.py \
  --bingdi-backend ../ai-cloud/backend --report "$reports/cycle.json"
```

| 阶段 | 独立检查 |
| --- | --- |
| `discover` | 并蒂莲官方接入包和公共 Registry 实际读取，核对周报技能的固定版本、许可、运行依赖、下载大小和摘要。不安装、不执行 |
| `draft`、`publish` | Claude Code 创建私稿并登记任务，Codex 在新目录以同一账号独立授权、找回和核对快照后发版。以数据库和匿名 404 判断结果 |
| `web` | Playwright 在真实 Web 通过作者提交整件作品公开申请，核对 202 和匿名 404，再用不同浏览器上下文中的测试管理员批准，核对固定版摘要。登录使用测试 API，会话由浏览器持有 |
| `feedback` | 并蒂莲网关独立登录反馈人账号，按标题查找，分别提交一条公开和一条内部反馈，均绑定 1.0.0 |
| `releaseFix`、`repair`、`resolve` | Claude Code 预览并发布 1.0.1。宿主从公开固定版核对文件大小和 SHA-256，另开 CLI 会话按实际正文分别记录两项文件检查。Codex 重新发现两项修复任务，使用各自快照关联并关闭。按原任务、操作、审批、证据与审计判断 |
| `recheck` | 并蒂莲以只读授权从头分页查找两条反馈，验证修复版、作者证据和内部可见性。按文件摘要核对两版差异，检查结果不回传 |

并蒂莲阶段调用真实的 Python 服务与网关，测试夹具负责隔离账号授权和确认输入，不启动并蒂莲整套 UI。两款 CLI 在各自全新目录运行。登录和实际工具调用携带相同的 Profile 与快照请求头。遇到无调用、超时或证据不全时脚本失败并清理，不能把工具已连接、模型文字或单次成功用于推断稳定性。`calls` 只包含本阶段成功操作。脚本不自动重试失去回执的写入。

## RC8 社区协作浏览器验收

`rc8-web.cjs` 用同一隔离实例上的两个测试账号，在桌面和手机视口核对公开话题、通知定位、问题关联、回执丢失、修复回告及撤回后的固定版行为。同时检查从话题跟进、普通问题新建及编辑的 Unicode 输入边界、关联冲突或转内部后的刷新、过期预览不误报关闭，以及版本列表临时失败后的原版定位和重试。该脚本只使用 Chrome 和本地 HTTP 服务。复跑命令与结果见[社区协作验收](../../docs/verification/rc8-community-20261220/README.md)。

## RC9 创作复用

`rc9-web.cjs` 使用隔离 Chrome 验证公开搜索和返回、固定版交接、跨会话署名预览、私稿来源与失效阻断。脚本拦截浏览器剪贴板写入，用测试账号模拟单独授权的私稿上传，不调用外部模型。见[运行方式与结果](../../docs/verification/rc9-creation-reuse-20261220/README.md)。

## RC10 质量与信任

`rc10-web.cjs` 在一次性实例中创建多版虚构的周报模板和公开问题。Chrome 访客检查文件和运行要求变化、验证历史、问题证据范围、跨版本切换、基准撤回和归档。另覆盖同路径许可变化、缺少引用文件、跨端发版与下载设置变化、两个历史入口和验证查询失败后的重试。RC9 和 RC10 复用 `web-fixture.cjs` 的隔离会话和界面检查。见[运行方式与结果](../../docs/verification/rc10-quality-trust-20261221/README.md)。
