# TLS 隔离夹具验收证据（远程 MCP 候选）

本目录保存 `scripts/mcp-tls-proxy.sh` 的脱敏运行证据。夹具架构与使用方式见
[`deploy/verify-tls/README.md`](../../../../../../deploy/verify-tls/README.md)。

## 最终运行

| 项 | 值 |
|---|---|
| run id | `20261203T0520Z-final` |
| 命令 | `bash scripts/mcp-tls-proxy.sh run --run-id 20261203T0520Z-final` |
| 整体结果 | `PASS`，退出码 `0` |
| up / smoke / down 退出码 | `0 / 0 / 0` |
| TLS origin | `https://yaji-mcp.test:56507` |
| 隔离 compose project | `yaji-mcp-tls-verify-7977d060` |
| 隔离 yajid instance | `yaji-p4-tls-491fc425` |
| 检查统计 | PASS 20、FAIL 0、BLOCKED 1（范围外）、SKIP 2 |
| cleanup | 容器/网络/卷残留均为 0；TLS 端口已释放；私钥已删除 |

证据文件：

- `summary.md`：逐项结果与说明；
- `result.json` / `checks.jsonl`：机器可读结果与断言明细；
- `responses/*.json`：每个断言的响应状态、白名单响应头、脱敏 body；
- `requests.log`：只含 id、方法、归一化路径（不含查询串）与状态码；
- `logs/{edge-access,frontend-access,yajid}.log`：脱敏后的代理/服务日志；
- `leak-scan.json`：日志与证据扫描计数（仅计数，不回显命中内容）；
- `env.txt`：commit、工具版本、project/实例/端口/证书指纹等脱敏元数据；
- `cert-metadata.txt`：证书 subject/SAN/有效期/指纹，**无私钥**；
- `cleanup.txt`：compose/隔离栈 down 结果与残留核验；
- `stack-gate/`：`ga-isolated-stack.sh up` 的独立栈构建/实例/清理门禁记录。

## 必需 smoke 项结果

| 检查 | 结果 | 证据 |
|---|---|---|
| 无凭据 POST `/mcp` → 401，`resource_metadata` 指向 TLS 入口 `/mcp` 元数据 | PASS | `responses/MCP-401-CHALLENGE.json` |
| 错误 Origin → 403 且无 OAuth challenge | PASS | `responses/MCP-ORIGIN-DENY.json` |
| GET `/mcp` → 405 且 `Allow: POST` | PASS | `responses/MCP-GET-405.json` |
| 无效 `MCP-Protocol-Version` → 400 | PASS | `responses/MCP-PROTOCOL-VERSION.json` |
| 无 Origin 的 CLI ping 传输层可达（401 为预期，鉴权未演练） | PASS | `responses/CLI-PING-NO-ORIGIN.json` |
| 未认证通知被 401 拒绝，不进入通知/业务写入路径 | PASS | `responses/MCP-NOTIFICATION-UNAUTH.json` |
| 代理拒绝超大 JSON → 413（edge 层拦截） | PASS | `responses/PROXY-413-OVERSIZE.json` |
| 日志/证据不含凭据头、传输票据头、OAuth token 查询参数或 sentinel | PASS | `leak-scan.json` |

附加链路/边界检查：TLS 经 edge+frontend 双跳到正确隔离实例、受保护 resource 元数据、
受信 canonical Origin 不被误拒、ingress 仅 PUT 且无凭据被拒、内层拒绝非 edge 直连、
限流 429、慢客户端超时关闭、只发布 TLS 端口、独立 project/库/桶/端口，均为 PASS。

## SKIP / BLOCKED（未写 PASS）

- **SKIP `CLI-PING-AUTHENTICATED`**：合法 MCP resource access token 的 ping。按 lead 指示
  本轮不创建/复制 OAuth 凭据，只验证无 Origin 的传输层可达，故不写 PASS。
- **SKIP `MCP-NOTIFICATION-NO-WRITE`**：已认证通知不产生业务写入需要合法 MCP resource token；
  本轮不创建/复制 OAuth 凭据，未验证已认证通知路径，故不写 PASS。
- **BLOCKED（范围外）`INGRESS-PLAINTEXT-UNTRUSTED-403`**：yajid 只监听 `127.0.0.1`，
  容器与宿主 loopback 均被产品视为隔离可信；在不放宽监听/不引入非受信明文源的前提下
  无法构造该负例，故标注 BLOCKED 并说明原因，未写 PASS。该项不计入本轮必需检查。
- 早期调试运行曾因夹具未开启新上传模式得到 `409 put_grant_disabled`；改为
  `YAJI_UPLOAD_PUT_GRANT_ENABLED=1` 复跑后 ingress 无凭据 PUT 为 401，最终运行通过。
  该调试运行不保留为本证据。

## 复跑

```bash
bash scripts/mcp-tls-proxy.sh run --run-id <new-run-id>
```

或分步：

```bash
bash scripts/mcp-tls-proxy.sh up --run-id <id>
bash scripts/mcp-tls-proxy.sh smoke --state /tmp/yaji-mcp-tls/<id>/state.env
bash scripts/mcp-tls-proxy.sh down --state /tmp/yaji-mcp-tls/<id>/state.env
```

客户端访问使用 `curl --cacert <runtime>/certs/ca.crt --resolve yaji-mcp.test:<port>:127.0.0.1 https://yaji-mcp.test:<port>/...`；
自签 CA 仅存在于该次运行的 `/tmp` 目录，`down` 后删除。
