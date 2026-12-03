# 远程 MCP GA 收口：范围、基线参数与保护清单

- 记录时点：2026-12-03 20:0x CST（Asia/Shanghai），在开始本轮修复/验收前写入。
- 仓库/分支：`/Users/yangziwen/workspace/git/zivenyang/yaji`，`candidate/remote-mcp-20261203`。
- 起点：工作树 HEAD `dd3d6ae`（仅证据/文档提交）；产品树 = 试点候选 `f5fccd1`（`git diff f5fccd1..HEAD -- backend web deploy docker-compose.yml` 为空）。
- 依据：[GA-CLOSEOUT-PLAN.md](GA-CLOSEOUT-PLAN.md)、[ROOT-CAUSE-AND-FIX-PLAN.md](ROOT-CAUSE-AND-FIX-PLAN.md) §3.1/§4。本文只固定本轮**事前**范围与阈值，不降低主方案退出标准，也不把估计写成实测。

## 1. GA 范围判定（本轮适用/不适用）

| 项 | 判定 | 说明 |
|---|---|---|
| 内网 GA（intranet，单实例自托管） | **本轮适用范围** | 在隔离网络与隔离 TLS 入口上验证；脚本通过不自动切流。 |
| 公网 GA | **BLOCKED（范围外）** | 没有已授权的非生产公网域名与公开受信证书；不得借生产流量或自签证书冒充公网信任链。公网签署需另补授权环境与证据。 |
| 部署目标 | 未获目标生产参数 | 不触碰 `yaji-ga`/生产数据，不推送/合并/部署。 |
| 数据 | 仅合成数据 | 独立项目、随机端口、独立库/桶/卷、独立 run ID；不导出生产数据。 |

## 2. 部署架构与资源（保持边界，不引入外部队列/双写）

`client (Claude Code 2.1.318 / Codex CLI 0.173.0) → TLS 入口(nginx) → frontend nginx → 单实例 yajid → PostgreSQL 16 + 私有 RustFS`；包 Registry 为公开只读分发；预览为独立 origin；镜像/共享缓存是只读副本。升级/恢复期间不允许两个应用进程同时写同一实例。

隔离基线硬件：macOS arm64（10 CPU / 16 GiB），Docker Desktop 29.9.3，Go 1.27.1；容器为 linux/arm64。单对象读取上限 128 MiB；应用连接池 `MaxConns=12`；上传声明预算：每账号有效会话 ≤50、声明字节合计默认 256 MiB（100 MiB–1 GiB 可钳）。**以上是开发/隔离基线，不是目标容量承诺。**

## 3. 事前固定阈值（隔离基线，测试后不得倒推）

所有阈值在测试开始前固定；未达标记 FAIL/PARTIAL，不放宽阈值或超时掩盖。

| 维度 | 事前阈值 | 测量方式 |
|---|---|---|
| 混合并发 | 8 并发（4 读 2 上传 2 发布/Issue），0 不可解释 5xx；允许明确的 409/429 领域/限流响应 | `capacity-ar3.sh`/`concurrency-ar5.sh` |
| P95 | MCP 读 ≤100 ms；1 MiB 单包 PUT ≤800 ms；15 MiB/4 片 ZIP 生命周期 ≤5000 ms；发布 ≤500 ms；dist 下载 ≤300 ms | 脚本请求计时聚合 |
| 内存 | yajid RSS ≤1 GiB；30 min 长稳内无持续单调增长（末值 ≤ 峰值且增长 ≤10%） | ps/采样 |
| 临时盘 | yajid 临时文件 ≤1.5×最大在途包；结束后无残留（0 个未清临时文件） | lsof/临时目录扫描 |
| 连接池 | 池内 ≤12；接近上限时入口返回 413/429/503 可重试语义，不得 500 或状态损坏；PG 连接等待 p95 ≤200 ms | PG `pg_stat_activity`/应用指标 |
| 回收时限 | 失效对象变孤儿后 p95 ≤10 min 内被回收；故障解除后队列 ≤5 min 回落；删除失败/结果不明不丢责任 | 台账年龄/队列 SQL |
| 撤销窗口 | 控制面：撤销提交后下一次请求即拒绝（0 请求窗口）；源站公开 dist 公共缓存 max-age=60 s；共享缓存 TTL ≤60 s 且策略变更请求必须回源重验；镜像离线无严格撤销 SLA（须显式标注，不作为承诺） | 响应头/缓存命中/票券兑换 |
| RPO | 受限窗口：停写点后不再接受业务写，已确认写入 0 丢失；备份点与停写点之间未确认/迟到写入单独列出对账范围；禁止把“相对备份点一致”写成零损失 | backup metadata/审计对账 |
| RTO | 从演练开始到“可批准切流”≤60 min（合成基线）；分阶段记录恢复/对象核对/撤销治理/验收耗时；单列停写时长 | 计时日志 |
| 数据规模 | 合成基线：作品 200 / 版本 200 / 对象 ≥300 / 备份约 ≤1 GiB；如磁盘不足按实际规模记录并明确标注，不冒充目标容量 | metadata/计数 |
| 长稳 | 30 min 混合负载（可配置）无新增错误、无泄漏 | 采样/日志 |
| 秘密 | 证据/日志/APM/快照/共享转录用合成标记扫描：0 明文凭据（Bearer/Cookie/token/私钥/DB/S3 密码） | 扫描脚本 |

> 这些隔离阈值需在 GA 签署时由发布责任人书面接受为目标容量/撤销窗口/RPO/RTO；未接受则只能作为“可提请 GA 审批”的输入，不能视为生产承诺。

## 4. 保留与保护清单（开跑前核对）

- 既有工作树修改/未跟踪方案保留，不 `git add .`、不重写历史：`CANDIDATE-VERIFICATION.md`、`ROOT-CAUSE-AND-FIX-PLAN.md` 的未提交修改；`GA-CLOSEOUT-PLAN.md`；`evidence-candidate/clients-tls-final/_tls-proxy-runtime/`；`docs/verification/p4/20261203T084429Z-qa/`、`20261203T085254Z-qa/`。
- 旧完整 head16 包：`/tmp/relh/oldfull`（unpacked，VERSION `0.1.0-oldfull`、`git_commit=09f16e8f…`、镜像 `yaji-app:0.1.0-oldfull`/`yaji-frontend:0.1.0-oldfull`），另在 `dist/yaji-release-0.1.0-oldfull-arm64` 留存副本；其归档 SHA-256 记录为 `a0ba8d524e8df2d7b265bf5e63c45f3301256da8e90020718af9448f96802203`（原归档文件当前不在 `dist/`，以 unpacked+记录为准，不伪造原包）。
- 试点候选包：`dist/yaji-release-0.2.0-rc.20261203-arm64`（archive `24f74415…`），保留不覆盖。
- 旧证据目录：`docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/**`、`docs/verification/p1-remediation/integration-runs/**`、`docs/verification/p4/**` 只读；本轮新证据使用新 run ID 子目录。
- `yaji-ga` 5 个容器与生产数据不触碰；隔离资源结束后清理并复核 0 残留。

## 5. 本轮验收产物要求

- 产品 SHA、验证脚本 SHA、发行包 SHA-256、实际运行容器 image ID/digest、迁移 head、架构、代理/缓存配置逐项绑定；镜像进程单独绑定构建产物。
- AR-1～AR-6 与双客户端逐条 PASS/PARTIAL/FAIL/BLOCKED、命令/退出码、关键断言、部署身份、实测值、脱敏证据路径。
- 新 RC 用 `make release-build` 与 `make release-verify PACKAGE=<解包目录绝对路径>`；最终证据必须来自实际解包镜像，不以源码重编译+贴包 SHA 代替。
- 独立复评未完成、任一适用门槛未通过、产物与证据不一致或残余风险未获接受，结论保持 GA NO-GO；全部关闭也只写“可提请 GA 审批”，不自行部署。
