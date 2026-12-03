# A6-TLS 真实客户端经隔离 TLS 入口闭环 — 汇总

- 生成时间：`2026-12-03T07:02:14Z`
- 总结果：**PASS**（每客户端 13 项独立校验全部 PASS 才记 PASS）
- 传输边界：`client --https(自签CA)--> edge nginx --> frontend nginx --> 隔离 yajid`
- CA 信任方式：cafile 经 `SSL_CERT_FILE`/`NODE_EXTRA_CA_CERTS`/`CODEX_CA_CERTIFICATE`/`CURL_CA_BUNDLE`/`REQUESTS_CA_BUNDLE` 注入；未关闭证书校验、未改系统信任、未改 `/etc/hosts`。

| 客户端 | 结果 | 版本 | MCP 协议 | 检查 | TLS 握手 | CA SHA-256 | 清理 |
|---|---|---|---|---|---|---|---|
| cc | **PASS** | 2.1.318 (Claude Code) | 2025-11-25 | 13/13 | TLSv1.3 | `edc1a64203014f03bb70d776f1e2e3c827f6c6085602b64f2b2fb74f0666be09` | PASS |
| codex | **PASS** | codex-cli 0.173.0 | 2025-06-18 | 13/13 | TLSv1.3 | `ef3833327601d76275b24d26ba5e93ba97b6fcae127640bb3bc312cce3f15741` | PASS |

- `cc` TLS origin：`https://127.0.0.1:65326`；握手：TLSv1.3 / TLS_AES_256_GCM_SHA384；TLS 预检：PASS
- `cc` 匿名 HTTPS 下载：{"urlScheme": "https", "tlsVerified": true, "tlsVersion": "TLSv1.3", "status": 200}
- `cc` edge 流量：POST /mcp=29（200=23），PUT ingress=5（200=5），匿名 GET dist=3（200=3），OAuth GET=1；日志脱敏命中=0
- `cc` 证据目录：`cc`

- `codex` TLS origin：`https://127.0.0.1:55437`；握手：TLSv1.3 / TLS_AES_256_GCM_SHA384；TLS 预检：PASS
- `codex` 匿名 HTTPS 下载：{"urlScheme": "https", "tlsVerified": true, "tlsVersion": "TLSv1.3", "status": 200}
- `codex` edge 流量：POST /mcp=23（200=22），PUT ingress=5（200=5），匿名 GET dist=1（200=1），OAuth GET=1；日志脱敏命中=0
- `codex` 证据目录：`codex`

> SKIP/BLOCKED 不计为 PASS；脱敏扫描见各客户端 `scan-secrets.txt`；清理残留计数见
> 各客户端 `tls-stack/cleanup-verification.txt`。
