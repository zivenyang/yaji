# A6-TLS 证据：真实客户端经隔离 TLS 入口闭环（Claude Code / Codex CLI）

- 任务：`task-5` / `A6-TLS`（远程 MCP 候选分支 `candidate/remote-mcp-20261203`）。
- 时间：2026-12-03 14:25–15:00（+08:00）。
- 结论：**Claude Code 2.1.318 PASS（13/13）**、**Codex CLI 0.173.0 PASS（13/13）**，总结果 PASS。
- 传输边界（每客户端各一套独立夹具）：
  `client --https(自签 CA)--> edge nginx(127.0.0.1:随机端口) --compose 私网--> frontend nginx --> 隔离 yajid`
- 入口事实：edge 只发布 `127.0.0.1:<tls-port> -> 8443/tcp`，frontend 无宿主端口；预览/调试口不经入口；
  同一端口收明文 HTTP 时 nginx 只回 `400`（`preflight.json.plaintextProbe`），不带任何业务内容。
- 证据由 `scripts/agent-client-e2e/run-tls.sh` 生成；汇总见 [`summary.md`](summary.md) / [`summary.json`](summary.json)。

## CA / 主机名信任方式（未关闭证书校验、未改系统信任）

| 项 | 做法 |
|---|---|
| CA | `scripts/mcp-tls-proxy.sh up` 每次运行在 `/tmp` 生成独立自签 CA + 服务器证书（证书链 `openssl verify` OK） |
| 主机名 | TLS canonical origin 为 `https://127.0.0.1:<port>`；证书 SAN 含 `DNS:127.0.0.1, IP:127.0.0.1`，**不改 `/etc/hosts`** |
| 进程注入 | `SSL_CERT_FILE` / `NODE_EXTRA_CA_CERTS` / `CODEX_CA_CERTIFICATE` / `CURL_CA_BUNDLE` / `REQUESTS_CA_BUNDLE` 全部指向本次 CA（cafile） |
| Claude Code（Bun 2.1.318） | 经 `NODE_EXTRA_CA_CERTS` 信任自签 CA，完成 MCP 发现 / DCR / PKCE / token 交换 |
| Codex CLI（native 0.173.0） | 经 `CODEX_CA_CERTIFICATE`（其 http-client 支持的 CA 覆盖变量）信任自签 CA |
| Agent Bash 的 curl | 继承 `CURL_CA_BUNDLE`；命令中未使用 `-k/--insecure`，未出现 `http://127.0.0.1` 明文请求 |
| 负控（每客户端 `tls-stack/preflight.json`） | 去掉 cafile 用系统根时证书校验失败（`unable to get local issuer certificate`）；系统信任库未被修改 |

证据中 `tls-stack/preflight.json` 记录：CA SHA-256、握手版本/套件、SAN、`preflightPass`；
`tls-stack/cert-metadata.txt` / `tls-stack-env.txt` 为公开证书与栈元数据；**无任何私钥**
（私钥仅存在于 `/tmp` 运行目录，`down` 时删除，见各客户端 `tls-stack/tls-down.log`）。

## 客户端与协议

| 客户端 | 版本 | MCP 协议版本 | TLS | OAuth resource | 匿名 dist 下载 |
|---|---|---|---|---|---|
| cc | `2.1.318 (Claude Code)` | `2025-11-25` | TLSv1.3 | `https://127.0.0.1:65326/mcp` | `https` 200，TLSv1.3 校验证书，SHA/大小与 DB 一致 |
| codex | `codex-cli 0.173.0` | `2025-06-18` | TLSv1.3 | `https://127.0.0.1:55437/mcp` | `https` 200，TLSv1.3 校验证书，SHA/大小与 DB 一致 |

## 运行 / 提交绑定（共享工作区 HEAD 在运行期间被协作者推进，如实记录）

| 客户端 | TLS run id | 构建时 `git rev-parse HEAD` | 结果 | 说明 |
|---|---|---|---|---|
| cc | `a6tls-cc-20261203T062503Z` | `8a2ab986`（+ 未提交 AR 修改，dirty=36） | PASS 13/13 | 与任务交接基线一致 |
| codex（首次，归档） | `a6tls-codex-20261203T063522Z` | `3c18e122` | FAIL 12/13（夹具启发式缺口，非产品失败） | 见 `codex-attempt1-put-evidence-heuristic/` |
| codex（最终） | `a6tls-codex-20261203T064855Z` | `968dc392` | PASS 13/13 | 同上 |

- 运行期间协作者把会话开始时**未提交**的 AR-1/AR-6 后端修改提交为 `3c18e12`
  （`backend/internal/auth/auth.go`、`backend/migrations/0017_remote_mcp.sql` 等）；
  这些文件在 CC 运行的工作树中已处于修改状态，因此 CC 栈与 codex 栈的 **yajid 运行时后端内容一致**。
- `968dc39` 仅新增 docs/evidence（`git diff 3c18e12..968dc39 -- backend/` 为空），不影响产品代码。
- 每次 TLS 栈的 `commit=` 记录在对应 `<client>/tls-stack/tls-stack-env.txt`。

## 13 项独立校验（`validate.py`，PASS 不采信客户端自述）

1. `oauth-normal-consent`：真实 OAuth 正常同意，resource/authorize 端点均为 https；
2. `mcp-whoami`；3. `create-work-and-public`；
4. `upload-single-put-grant`（整包 put_grant，DB `used`/consumed 对齐 v1.0.0）；
5. `version-v100-published`；6. `resolve-and-anonymous-download-sha`（**匿名 HTTPS** 下载 SHA/大小 + 客户端自述交叉）；
7. `issue-created`；8. `upload-multipart-put-grant`（4 片 put_grant；TLS 模式要求 edge 日志中 200 ingress PUT ≥ partCount）；
9. `version-v101-published`；10. `issue-resolve-atomic`；11. `agent-claim-vs-db`；
12. `no-legacy-upload`；13. `admin-tools-not-called`。

每客户端独立 TLS edge 访问日志还直接证明流量确实经过 TLS 入口（见各客户端 `tls-stack/edge-request-counts.json`）：

| 客户端 | POST /mcp（200） | PUT ingress（200） | 匿名 GET dist（200） | OAuth GET |
|---|---|---|---|---|
| cc | 29（23） | 5（5） | 3（3） | 1 |
| codex | 23（22） | 5（5） | 1（1） | 1 |

## 证据结构（本目录）

```
cc/  codex/                         # 最终 PASS 证据（oauth.json、commands.txt、transcript.sanitized.jsonl、
                                    #   result.json、agent-result.json、scan-secrets.txt、run-meta.json…）
  tls-stack/preflight.json          # CA SHA/握手/两跳/负控/入口暴露
  tls-stack/healthz.headers|curl    # 经 TLS 的 healthz 200 + sslVerifyResult=0
  tls-stack/protected-resource.json # https resource metadata
  tls-stack/edge-request-counts.json# edge 日志脱敏后的方法/路径/状态计数
  tls-stack/edge-access.txt         # edge 访问日志脱敏副本（.txt 便于入库；同内容另有 .log）
  tls-stack/cleanup-verification.txt# 残留容器/网络/卷=0、端口释放
  tls-stack/tls-stack-env.txt       # 栈元数据（commit/端口/db/bucket/证书 SHA）
  tls-stack/tls-down.log            # down 输出（CLEANUP_RESULT=PASS …）
codex-attempt1-put-evidence-heuristic/  # 首次 Codex 运行（FAIL 12/13）保留与原因说明
summary.md / summary.json          # 汇总（CA 信任方式、协议版本、13/13、TLS 事实、清理）
```

TLS 栈自身的 `up.txt` / `env.txt` / `cert-metadata.txt` / `cleanup.txt` 已分别复制为各客户端的
`tls-stack/tls-stack-up.txt`、`tls-stack-env.txt`、`cert-metadata.txt`、`tls-stack-cleanup.txt`；
`tls/a6tls-*` 运行期临时目录在证据固化后已清理（不入库）。
仓库 `.gitignore` 忽略 `*.log`，因此 `commands.log`、`edge-access.log` 同时提供 `.txt` 副本。

## 复跑

```bash
# 两款客户端各起一套独立 TLS 夹具（需要本机已登录的 Claude Code / Codex 模型配置）
bash scripts/agent-client-e2e/run-tls.sh --client both --timeout-min 60
# 单客户端 / 保留排障
bash scripts/agent-client-e2e/run-tls.sh --client codex
bash scripts/agent-client-e2e/run-tls.sh --client cc --keep
# 只按已有证据重生成 summary
bash scripts/agent-client-e2e/run-tls.sh --summarize-only
```

退出码：`0` 全部 PASS；`1` 存在 FAIL/BLOCKED；`2` 前置或 TLS 夹具启动失败。
每次运行结束（默认）执行 `mcp-tls-proxy.sh down`，同时清理 edge/frontend compose 与隔离
yajid/PG/RustFS，删除 `/tmp` 运行目录中的私钥；证据目录另有 `cleanup-verification.txt` 记录残留为 0。

## 说明

- 首次 Codex 运行的唯一失败项 `upload-multipart-put-grant` 是**夹具证据启发式缺口**：Agent 把字节
  PUT 写进 `put-grant.sh` 后调用脚本，旧启发式不识别脚本调用；独立 edge 日志已记录 5 次
  `PUT /api/transfers/ingress/... 200`。`validate.py` 已增加 `--edge-log` 交叉校验（并要求 200 PUT
  ≥ partCount），随后在全新 TLS 夹具上重跑 Codex 得到最终 PASS。首次证据原样归档，未删除/篡改。
- 全流程未修改 `backend/**` 产品代码、未操作 `yaji-ga`/生产数据、未 `git commit`。
