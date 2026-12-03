# TLS 隔离验收证据索引

本目录保存“外层 TLS 终止 → nginx → 生产 yajid”隔离夹具的脱敏证据。

- **最终运行**：`20261203T0520Z-final/`（`run` 一条命令完成 up → smoke → down）
  - 整体结果：**PASS**，退出码 **0**；up/smoke/down 退出码 `0/0/0`
  - 检查统计：PASS 20、FAIL 0、SKIP 2（合法 MCP resource token 未演练；已认证通知无写入未验证）、
    BLOCKED 1（范围外：非受信明文 ingress 403 无法在不放宽监听的前提下构造）
  - 逐项结果见 `20261203T0520Z-final/summary.md` 与 `result.json`
  - 泄漏扫描计数全 0：`20261203T0520Z-final/leak-scan.json`
  - 清理残留全 0、TLS 端口已释放、私钥已删除：`20261203T0520Z-final/cleanup.txt`

复跑命令：

```bash
bash scripts/mcp-tls-proxy.sh run --run-id <new-run-id>
```

夹具配置与安全边界说明见
[`deploy/verify-tls/README.md`](../../../../../deploy/verify-tls/README.md)。
