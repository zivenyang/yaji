# 远程 MCP TLS 隔离夹具 smoke — final-f5fccd1

- 结果: **PASS**（退出码 0）
- TLS canonical origin: `https://yaji-mcp.test:50117`
- 隔离 compose project: `yaji-mcp-tls-verify-4c76f67a`；yajid instance: `yaji-p4-tls-a91e0d79`
- 架构: 自签 TLS edge → 内层 frontend nginx（仅 allow edge IP）→ 隔离 yajid
- 已认证 MCP 路径（合法 resource token 的 CLI ping、已认证通知无写入）由同候选 `clients-tls-final` 证据覆盖；本 smoke 只验证 TLS 传输层与未认证/负例边界，相关 SKIP 不写 PASS。

| 结果 | 检查 | 说明 |
|---|---|---|
| PASS | CHAIN-HEALTH | TLS 入口经 edge+frontend 两跳到达隔离 yajid（instance=yaji-p4-tls-a91e0d79）；status=200 edgeHop=1 frontendHop=1 |
| PASS | MCP-PROTECTED-RESOURCE | 受保护的 /mcp resource 元数据指向 TLS canonical origin；resource=https://yaji-mcp.test:50117/mcp |
| PASS | MCP-401-CHALLENGE | 无凭据 → 401，WWW-Authenticate.resource_metadata 指向 https://yaji-mcp.test:50117/mcp；status=401 error=invalid_token |
| PASS | MCP-ORIGIN-CANONICAL | 受信 canonical Origin 未被误拒（401 而非 403）；status=401 |
| PASS | MCP-ORIGIN-DENY | 错误 Origin → 403 且无 WWW-Authenticate（不诱导重授权）；status=403 error=origin_not_allowed |
| PASS | MCP-GET-405 | GET /mcp → 405 且 Allow: POST；status=405 allow=POST |
| PASS | MCP-PROTOCOL-VERSION | 无效 MCP-Protocol-Version → 400；status=400 error=unsupported_protocol_version |
| PASS | CLI-PING-NO-ORIGIN | 无 Origin CLI 请求穿过 TLS/nginx 到达 yajid 认证层（401 为预期；鉴权未演练）；status=401 contentType=application/json |
| SKIP | CLI-PING-AUTHENTICATED | 合法 MCP resource access token 的 ping（本轮不伪造/不复制 OAuth 凭据）；按 lead 指示仅验证传输层可达；未创建真实 OAuth MCP token，故不写 PASS |
| PASS | MCP-NOTIFICATION-UNAUTH | 未认证通知被 401 拒绝，未进入通知/业务写入路径；status=401 error=invalid_token |
| SKIP | MCP-NOTIFICATION-NO-WRITE | 已认证通知不产生业务写入（需合法 MCP resource token）；未创建真实 OAuth MCP token，无法验证已认证通知路径；未伪造凭据，故不写 PASS |
| PASS | INGRESS-GET-405 | ingress 字节入口经 TLS 仅接受 PUT（GET → 405）；status=405 allow=PUT |
| PASS | INGRESS-PUT-NO-CRED | ingress 字节入口无凭据 PUT 被拒绝（401/403，不是 2xx）；status=401 |
| BLOCKED | INGRESS-PLAINTEXT-UNTRUSTED-403 | 非受信明文直连 ingress 期望 403；（范围外，不计入本轮必需项）yajid 仅监听 127.0.0.1，容器/宿主 loopback 均被产品视为隔离可信；无法在不放宽监听的前提下构造非受信明文源，故未验证 |
| PASS | PROXY-413-OVERSIZE | 超大 JSON 在 edge 代理层被 413 拒绝（未进入内层/yajid）；status=413 edgeHop=1 frontendHop=<none> |
| PASS | INNER-HOP-ONLY | 内层 frontend 拒绝非 edge 来源直连（403）；network=yaji-mcp-tls-verify-4c76f67a_tls |
| PASS | PROXY-SLOW-CLIENT | 慢客户端（部分请求头）被 edge 超时关闭，未拖住代理；elapsed=12.0s recvBytes=0 closed=True |
| PASS | PROXY-RATE-LIMIT-429 | edge /mcp 限流触发 429，其余请求仍按 401 处理；responses401=60 responses429=60 |
| PASS | LEAK-LOGS | edge/frontend/yajid 日志不含凭据头、OAuth token 查询参数或 sentinel；scanned=3 credential=0 transfer=0 queryAt=0 queryRt=0 sentinels=0 |
| PASS | LEAK-LOG-FORMAT | edge access log 使用归一化路径，OAuth 路径脱敏；oauthPathRedacted=1 |
| PASS | ENTRY-ONLY-TLS | 只发布 edge 的 TLS 端口；frontend 无宿主端口；预览/调试口不经入口；edge=8443/tcp -> 127.0.0.1:50117 frontend=<none> |
| PASS | ISOLATION-FACTS | 独立 compose project、独立库/桶、随机端口；未使用共享 GA 资源；project=yaji-mcp-tls-verify-4c76f67a gaProject=yaji-p4-tls-a91e0d79 db=yaji_p4_tls_a91e0d79 bucket=yaji-p4-tls-a91e0d79 tlsPort=50117 appPort=50158 |
| PASS | LEAK-EVIDENCE | 证据目录不含凭据头/传输票据头/OAuth token 查询参数/sentinel；credential=0 transfer=0 queryAt=0 queryRt=0 sentinels=0 |

> SKIP/BLOCKED 项不计为 PASS；必需项全部 PASS 时整体才为 PASS。
