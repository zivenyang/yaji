# AR-3 完整容量 + 实际解包镜像复核（task-5 收口证据）

- **候选：** 提交 `acee7b8e1cce692f7e7c537a6bbf78689f88fbfa`（`candidate/remote-mcp-20261203`），发行包 `0.2.0-rc2.20261203`，archive SHA-256 `f9f0d4f5ad81ea6def32b1df3677ae8b294c00ab66a0c9a436902cfb0abac4af`。
- **run2（最终容量证据）：** `ar3-cap-full2-20261203T135752Z` — **OVERALL=PASS（含 NOTE） PASS=31 / NOTE=13 / FAIL=0，exit 0**。
- **run1（并行改动 BIND 失败证据，保留不覆盖）：** `ar3-cap-full-20261203T132008Z` — 功能检查全部 PASS（含 1800s 长稳），但 3 项 BIND-* FAIL，原因是运行期间其他 agent 修改了 scripts/deploy 且当时新绑定检查存在计数/取值顺序缺陷；不作为产品失败。
- **实际解包镜像复核：** 包栈 `yaji-gapkg-55e08f81`（`ar3-pkg-20261203T131300Z`）— `RESULT=PASS PASS=23 / FAIL=0 / NOTE=1`，包栈 down 后 0 残留。

## 1. run2 绑定证据（严格口径，不跳过检查）

| 检查 | 结果 | 证据 |
|---|---|---|
| BIND-SHA | PASS | 3 个运行栈同一 git SHA `acee7b8e1cce` |
| BIND-TREE | PASS | 3 栈同一产品树 diff SHA `3e662ec89b32…`（backend/scripts/deploy/docker-compose.yml；HEAD + 未提交改动；运行期间保持稳定） |
| BIND-BINARY | PASS | 3 栈 yajid 二进制 SHA-256 完全一致 `6d346f650bbdf5952037705891c98b55e2b66659e958f23b35ef0e10fce85dc0` |
| BIND-DEPLOY / BIND-TEST-SCRIPTS | PASS | deploy/ 与 scripts/ 子集 diff 三栈一致 |
| DB 迁移 head | PASS | 三栈 head=19（capmain/capfloor/capcap 各自 state meta 记录） |
| 隔离清理 | PASS | 三栈 downExit=0、containers=0/volumes=0/networks=0、宿主 yajid 已退出 |
| 凭据扫描 | PASS | 运行前后证据/日志扫描 0 命中，证据已脱敏 |

> run1 的 3 项 BIND-* FAIL 与 run2 的修复说明：run1 运行期间其他 agent 并行修改 `scripts/*` 与 `deploy/*`，且我新增的 BIND-SHA 计数断言与 BIND-BINARY 取值顺序各有脚本缺陷（BIND-BINARY 在 source state 前读取 `GA_BIN_DIR` 导致空值）。run1 之后修正为：BIND-TREE 严格绑定原产品树范围；BIND-SHA 按“每个已有结果栈都必须带 SHA”计数；BIND-BINARY 在 source state 后读取真实构建二进制 SHA；并以短长稳 `ar3-cap-bindtest-20261203T135502Z`（PASS=31/NOTE=13/FAIL=0）验证脚本修复。**未降低任何容量阈值或跳过功能检查。**

## 2. run2 关键功能与预算检查（全部 PASS）

- 混合并发：MCP 读 60 次 errRate=0 p95=35.9ms；MCP 写 16 次 errRate=0 p95=98.0ms；上传生命周期 14/14 成功（单包 8 + 4 片 6）。
- 上传 P95：单包生命周期 767.5ms；4 片生命周期 2461.6ms（本机保守阈值 15000/30000ms）。
- 预算钳位：默认 256MiB 原子预算 2 成功/4 个 429 `upload_budget_exceeded`；floor 100MiB 下限、cap 1GiB 上限钳位均 PASS；50 有效会话 + 第 51 个 429；传输层 429/Retry-After PASS；单包/分片 413 与 ingress 超声明 413 PASS；慢客户端 61.78s 关闭 PASS。
- dry-run 零写：`cleanup-uploads` dry-run 候选=5、删除=0、DB 行计数不变（PASS）。
- 确定性回收：`CAP-RECLAIM-REG-FIRST`（登记先完成→对象不被删）、`CAP-RECLAIM-LATE-WRITE`（回收先认领→迟到写入 409 `upload_object_reclaimed`、槽位=0）、`CAP-RECLAIM-BACKGROUND`（无前台请求时后台 ticker 4.2s 清除迟到对象）、`CAP-RECLAIM-DELETE-FAILURE`、`CAP-RECLAIM-UNKNOWN` 全部 PASS。
- 临界合法包：10MiB 单包 + 15,730,244B/4 片全生命周期 PASS。
- **长稳（1800s，CAP_SOAK_SECONDS=1800）：** iterations=1678，read 1678/0 失败，生命周期 559 次全部成功（lifecycleFail=0）；`soak_read` errRate=0、p95=16.1ms、p99=90.8ms、max=217.4ms。

## 3. run2 资源指标（main 栈）

| 指标 | 值 |
|---|---|
| yajid RSS 峰值 | 179.7 MiB（样本 1212，1s 采样；本机保守阈值 2048MiB） |
| CPU 峰值 | 119.0%（短时多核构建/压测叠加；非容量门槛） |
| PG 连接峰值 / PG 等待峰值 | 18 / 17（NOTE：含采样连接，未观察到连接耗尽错误） |
| /tmp 可用空间最小值 | 5,573,076 KB（约 5.31 GiB） |
| yajid 临时文件峰值 | 3（put_grant 路径不落本机临时盘；NOTE 未知计数） |
| 对象 I/O（RustFS 容器近似） | netRx 702MB / netTx 571MB / blockWrite 727MB（docker stats 累计） |
| 待清对象最老年龄峰值 | 3600s（NOTE：含探针注入的合成到期行，仅记录） |
| 采样量 | 资源样本 1212、docker stats 606 |

## 4. 实际解包镜像复核（`ar3-pkg-20261203T131300Z/ar3-image-check/`）

- 包 SHA/版本/git：`f9f0d4f5…` / `0.2.0-rc2.20261203` / `acee7b8` + `dirty=0`。
- 实际运行容器 image ID：app `sha256:9c9015112f89…`、frontend `sha256:805dabc44dcd…`（与包内 `images.manifest.tsv` 完全一致）；迁移 head=19；`upload_orphan_objects.claimed_at/claim_token` 存在。
- app 容器内 `/app/yaji-admin cleanup-uploads` 默认 dry-run：exit 0；DB 行指纹/S3 对象数（61/61）零变化；报告 deleted=0。
- seed 孤儿对象+台账后 `--execute`：candidates=1/deleted=1，台账销账、对象删除（attempt=1）。
- 删除明确失败（`docker stop rustfs`）：exit=1，attempts=1、claim 清空、last_error/next_attempt 保留；恢复后 exit=0、台账=0。
- 删除结果不明（`docker pause rustfs`）：**30s 有界返回**（默认 `DefaultDeleteTimeout`），attempts=1、claim 清空、last_error 含 timeout/deadline；unpause 后 exit=0、台账=0。
- 上传边界（真实 TLS 入口 + Web 会话）：单包 10MiB+1 → 413 `upload_too_large`；分片 100MiB+1 → 413 `upload_too_large`；3×100MiB 声明 = 201/201/429 `upload_budget_exceeded`。
- 包栈 down：exit 0，`CLEANUP_RESULT=PASS`（edge/compose containers=0，volumes=0）。

## 5. 命令与退出码

见 `ar3-closeout-commands.log`。摘要：

```bash
# run2（最终容量，30min 长稳，严格 BIND）
CAP_SOAK_SECONDS=1800 bash scripts/capacity-ar3.sh --run-id ar3-cap-full2-20261203T135752Z   # exit 0, PASS31/NOTE13/FAIL0

# run1（并行改动导致 BIND 失败；功能检查 PASS；保留为证据）
CAP_SOAK_SECONDS=1800 bash scripts/capacity-ar3.sh --run-id ar3-cap-full-20261203T132008Z    # exit 1, PASS27/NOTE14/FAIL3(BIND-*)

# 脚本修复后的短长稳验证
CAP_SOAK_SECONDS=5 bash scripts/capacity-ar3.sh --run-id ar3-cap-bindtest-20261203T135502Z   # exit 0, PASS31/NOTE13/FAIL0

# 实际解包镜像复核
bash scripts/ga-closeout/package-stack.sh up --package dist/yaji-release-0.2.0-rc2.20261203-arm64 --run-id ar3-pkg-20261203T131300Z   # exit 0
bash scripts/ga-closeout/ar3-package-image-check.sh --state <state.env>                    # exit 0, PASS23/NOTE1/FAIL0
bash scripts/ga-closeout/package-stack.sh down --state <state.env>                         # exit 0, CLEANUP_RESULT=PASS
```

## 6. 如实保留的 NOTE / 残余风险

1. `CAP-EDGE-PROXY`：容量验证为隔离 loopback 直连应用层，未在真实 nginx/TLS 入口复测 413/429/慢客户端与请求缓冲（沿用 TLS 证据，不替代生产入口）。
2. `CAP-RES-PG`：PG 连接峰值 18 高于 pgxpool MaxConns=12 账面值（样本含后台 worker/采样连接），未观察到连接耗尽错误；建议 Linux 专项复核。
3. `CAP-RES-PG-WAIT`：PG 等待会话峰值 17（含采样自身），不作 PASS 依据。
4. `CAP-RES-TMP` / `CAP-OBJECT-IO` / `CAP-RES-GOROUTINES`：临时文件计数含未知系统文件；对象 I/O 为容器累计近似，无对象级计数器；进程未暴露 pprof，未直采 goroutine。
5. `CAP-ORPHAN-AGE`：采样含探针注入的合成到期行，仅记录不作 PASS；真实待清对象年龄在回收顺序/后台检查中为 0s。
6. `CAP-S3-SLOW`：RustFS 删失败/恢复后推进已由 `CAP-RECLAIM-DELETE-FAILURE/UNKNOWN` 覆盖；慢盘、容量耗尽、对象级 I/O 计数器仍未测。
7. `CAP-LONG-SOAK`：已执行 1800s 单栈长稳；多实例/连接池耗尽/百万级事件专项未覆盖（当前产品为单实例部署假设）。
8. `CAP-APM`：无 APM/快照；共享转录仅扫描本证据目录与栈日志，未扫描客户端/其他会话转录。
9. 实际镜像复核为内网隔离包栈（loopback + 自签 CA），不是公网受信证书/生产环境。
10. 运行 `package-stack.sh up` 时该脚本（lead 维护，本任务未改）在收集 `config/env-keys.txt` 的 PYENV heredoc 处打印过一次非致命 `SyntaxError`；包栈 healthz/镜像绑定/head 均正常，仅该辅助 evidence 文件缺失，建议 lead 复核脚本版本。

## 7. 结论

- **A) 源码冻结完整容量：PASS**（run2，FAIL=0，含 1800s 长稳、floor/cap 预算钳位、混合并发、临界合法包、确定性回收顺序、删除失败/不明、后台推进、dry-run 零写、413/429、50 会话；严格 BIND 三栈 SHA/产品树/二进制一致）。
- **B) 实际解包镜像复核：PASS**（实际 image ID/digest、包 SHA、迁移 head=19 绑定；dry-run 零写、真实清理、删除失败/不明责任保留与恢复、预算 429/413 边界）。
- 残余风险与 NOTE 见 §6；不将未测的多实例/慢盘/公网入口写成 PASS。
