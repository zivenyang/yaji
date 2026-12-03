# 远程 MCP TLS 终止 → nginx → yajid 隔离验收夹具

本目录是 `scripts/mcp-tls-proxy.sh` 使用的配置模板。**这里不包含任何私钥或证书**：
每次 `up` 时由脚本在 `/tmp/yaji-mcp-tls/<run-id>/certs/` 生成自签 CA 与服务器证书，
`down` 时删除私钥；私钥不会进入仓库或证据目录。

## 架构

```
curl / 远程 MCP 客户端
  │  TLS（自签 CA，SAN=yaji-mcp.test,127.0.0.1）
  ▼
edge nginx（本 compose project，仅发布 127.0.0.1:<随机TLS端口>）
  │  compose 私网（随机 10.x.y.0/24，静态地址）
  ▼
frontend nginx（不发布宿主端口；只 allow edge 静态 IP）
  │  host.docker.internal:<随机 app 端口>
  ▼
隔离 ga-isolated-stack 的 yajid（PG/RustFS/卷/库/桶均独立）
```

- **TLS 终止在 edge**，edge 只把请求转给 frontend，不直连 yajid；
- **frontend 只信任 edge 的静态 IP**（`allow`/`deny`），直连内层返回 403；
- 预览站、调试直连端口不在本入口路由；edge 不发布明文端口；
- yajid 的 canonical origin 由 `GA_STACK_PUBLIC_ORIGIN=https://<host>:<port>` 注入，
  因此 `WWW-Authenticate` 的 `resource_metadata` 是 TLS 入口的 `/.well-known/.../mcp`。

## 文件

| 文件 | 作用 |
|---|---|
| `compose.yml` | 只含 `frontend` 与 `edge` 两个 nginx；随机私网、静态 IP、无 frontend 宿主端口 |
| `edge.conf.template` | 外层 TLS 终止；安全日志格式；`/mcp` 2 MiB 上限；限流 429；ingress 流式转发 |
| `frontend.conf.template` | 内层受控上一跳；only allow edge IP；代理到宿主 yajid；OAuth 路径脱敏日志 |
| `.gitignore` | 防止误提交本目录下生成的证书/私钥/CSR |

渲染时替换的 token：`@YAJI_TLS_EDGE_IP@`、`@YAJI_TLS_APP_PORT@`。模板中不允许残留
任何 `@TOKEN@`，`scripts/mcp-tls-proxy.sh` 会检查并拒绝启动。

## 使用

在仓库根目录：

```bash
# 启动隔离栈（隔离 PG/RustFS/yajid + edge/frontend），保留运行态
bash scripts/mcp-tls-proxy.sh up --run-id demo-001

# 对运行态执行 smoke，证据写到
# docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/tls/<run-id>/
bash scripts/mcp-tls-proxy.sh smoke --state /tmp/yaji-mcp-tls/demo-001/state.env

# 清理容器/卷/网络/临时私钥；必须可重复执行且残留为 0
bash scripts/mcp-tls-proxy.sh down --state /tmp/yaji-mcp-tls/demo-001/state.env

# 一条命令跑完 up → smoke → down（smoke 失败也会 down）
bash scripts/mcp-tls-proxy.sh run --run-id demo-002
```

可选参数：`--host <name>`（默认 `yaji-mcp.test`）、`--tls-port <port>`（默认随机）、
`--keep`（保留运行目录，但私钥仍会删除）。

`up` 依赖：docker/compose、go（构建当前工作树 yajid）、python3、openssl、curl；
复用 `scripts/ga-isolated-stack.sh` 的隔离构建与清理逻辑。

## Smoke 覆盖

- TLS 链路经 edge+frontend 到达正确隔离实例（双跳响应头 + instance 校验）；
- `/.well-known/oauth-protected-resource/mcp` 与 401 `WWW-Authenticate` 的 resource_metadata 均指向 TLS canonical `/mcp`；
- 错误 Origin → 403 且无 OAuth challenge；受信 canonical Origin → 401（不误拒）；
- GET `/mcp` → 405；无效 `MCP-Protocol-Version` → 400；
- 无 Origin CLI 请求到达 yajid 认证层（传输层可达；不伪造 OAuth token）；
- ingress 入口经 TLS 仅 PUT、无凭据被拒；
- edge 层拒绝超大 JSON（413）、限流（429）、慢客户端超时关闭；
- 内层 nginx 拒绝非 edge 来源直连（403）；
- 日志/证据扫描：凭据头、传输票据头、OAuth token 查询参数与 sentinel 计数为 0；
- 入口只发布 TLS 端口，frontend 无宿主端口；独立 project/库/桶/端口。

## 证据

证据写入 `docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/tls/<run-id>/`：
`summary.md`、`result.json`、`checks.jsonl`、`requests.log`、`responses/*.json`（响应头白名单 +
脱敏 body）、`logs/{edge,frontend,yajid}.log`、`leak-scan.json`、`env.txt`、
`cert-metadata.txt`、`cleanup.txt`、`stack-gate/`（隔离栈构建门禁）。

`SKIP`/`BLOCKED` 不会写成 `PASS`；必需项全部 PASS 且泄漏扫描通过时整体才为 PASS。
