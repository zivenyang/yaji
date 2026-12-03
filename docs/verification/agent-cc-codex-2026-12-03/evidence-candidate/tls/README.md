# TLS 隔离验收证据索引

本目录保存“外层 TLS 终止 → nginx → 生产 yajid”隔离夹具的脱敏证据。

- **候选最终运行（当前证据）**：`final-f5fccd1/`（同候选 HEAD `f5fccd1`）
  - 整体结果：**PASS**，退出码 **0**；up/smoke/down 退出码 `0/0/0`
  - 检查统计：**PASS 20、FAIL 0、SKIP 2、范围外 BLOCKED 1**
  - 构建 HEAD / 产品 diff / yajid 二进制 SHA：见 `final-f5fccd1/build-provenance.txt`
  - 逐项结果：`final-f5fccd1/summary.md`、`result.json`
  - 泄漏扫描全 0：`final-f5fccd1/leak-scan.json`
  - 清理残留全 0、TLS 端口已释放、私钥已删除：`final-f5fccd1/cleanup.txt`
- 历史运行 `20261203T0520Z-final/` 仅作旧候选参考，不作为当前候选证据。

复跑命令：

```bash
MCP_TLS_EXPECT_HEAD=<candidate-head> \
  bash scripts/mcp-tls-proxy.sh run --run-id <new-run-id>
```

夹具配置与安全边界说明见
[`deploy/verify-tls/README.md`](../../../../../deploy/verify-tls/README.md)。
