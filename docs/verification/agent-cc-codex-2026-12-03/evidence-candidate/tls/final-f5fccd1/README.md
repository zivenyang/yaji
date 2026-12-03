# TLS 反代矩阵 — 候选 f5fccd1 最终复跑

本目录是用当前候选 **HEAD `f5fccd1`** 重跑“外层 TLS 终止 → nginx → 生产 yajid”
隔离夹具的脱敏证据。旧运行目录不再作为候选证据。

## 运行

```bash
MCP_TLS_EXPECT_HEAD=f5fccd106fefd7a36384658eecf3f9a8dc84b42b \
  bash scripts/mcp-tls-proxy.sh run --run-id final-f5fccd1
```

| 项 | 值 |
|---|---|
| run id | `final-f5fccd1` |
| 整体结果 | **PASS**，退出码 **0** |
| up / smoke / down 退出码 | `0 / 0 / 0` |
| 检查统计 | **PASS 20、FAIL 0、SKIP 2、范围外 BLOCKED 1** |
| TLS origin | `https://yaji-mcp.test:50117` |
| 隔离 compose project | `yaji-mcp-tls-verify-4c76f67a` |
| 隔离 yajid instance | `yaji-p4-tls-a91e0d79` |

## 构建 provenance（消除旧 SHA/脏树绑定）

详见 `build-provenance.txt` 与 `env.txt`：

| 字段 | 值 |
|---|---|
| 实际构建 HEAD | `f5fccd106fefd7a36384658eecf3f9a8dc84b42b`（`f5fccd1`） |
| 期望候选 HEAD | 同上，`buildHeadMatchesExpected=1`（启动时断言） |
| 产品路径 diff | `backend,web,deploy,docker-compose.yml`：changed=0、untracked=0、**clean** |
| 产品 diff SHA-256 | `e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855`（空 diff 的 SHA-256） |
| yajid 二进制 SHA-256 | `5d58f7466c8ba57e123522ebbf2b1b242d3192fcc647acfe1ca36386599b1632` |
| yajid 二进制大小 | `37278850` bytes |
| yajid 运行形态 | host process（当前工作树 `go build`；**无 app 容器 image**） |
| nginx image digest | `nginx@sha256:785835ea65db4bba6f021acc0f3be91b0fef76a53fe41f8588c6698d2aed0606` |

> 构建输入在 `ga-isolated-stack.sh up` 完成后立即固定；工作树只含证据/脚本类未跟踪文件，
> 产品路径无 diff。证据 `env.txt` 同时记录 commit、dirty 文件数、证书指纹与端口。

## Smoke 结果（20 PASS / 2 SKIP / 1 范围外 BLOCKED）

PASS：TLS 双跳链路与实例一致；受保护 resource 元数据；无凭据 401 challenge 指向
TLS canonical `/mcp`；错误 Origin 403 无 challenge；受信 canonical Origin 不误拒；
GET `/mcp` 405；无效协议版本 400；无 Origin CLI 传输层可达；未认证通知被 401 拒绝；
ingress 仅 PUT / 无凭据被拒；edge 413 / 429 / 慢客户端关闭；内层仅信任 edge；
只发布 TLS 端口；独立 project/库/桶/端口；日志与证据泄漏扫描 0。

**SKIP（不写 PASS）**：

- `CLI-PING-AUTHENTICATED`：合法 MCP resource token 的 ping。
- `MCP-NOTIFICATION-NO-WRITE`：已认证通知无业务写入。

**范围外 BLOCKED（不写 PASS）**：

- `INGRESS-PLAINTEXT-UNTRUSTED-403`：yajid 仅监听 `127.0.0.1`，容器与宿主 loopback
  均被产品视为隔离可信；不放宽监听无法构造非受信明文源，故未验证。

**已认证路径说明**：合法 MCP resource token 的 CLI ping、已认证通知/业务写入等路径
不在本矩阵重复演练，由**同候选 `clients-tls-final` 证据覆盖**；本目录只验证 TLS
传输层与未认证/负例边界。上述两项 SKIP 因此不计为 PASS。

## 证据文件

- `summary.md` / `result.json` / `checks.jsonl`：逐项断言与汇总；
- `build-provenance.txt` / `env.txt`：构建 HEAD、产品 diff、yajid 二进制 SHA、证书与端口元数据；
- `responses/*.json`：状态、白名单响应头、脱敏 body；
- `requests.log`：方法、归一化路径、状态码（不含查询串/凭据头）；
- `logs/*.log`：脱敏后的 edge/frontend/yajid 日志；
- `leak-scan.json`：日志/证据扫描计数（全 0）；
- `cleanup.txt`：残留容器/网络/卷=0、TLS 端口已释放、私钥已删除；
- `stack-gate/`：隔离栈构建/实例/清理门禁。
