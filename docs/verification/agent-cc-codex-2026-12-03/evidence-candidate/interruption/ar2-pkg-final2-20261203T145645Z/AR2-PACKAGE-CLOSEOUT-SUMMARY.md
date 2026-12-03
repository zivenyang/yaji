# AR-2 实际解包镜像中断续办复跑 + 实镜像容量 smoke（task-9 收口证据）

- **候选：** `git_commit=acee7b8e1cce692f7e7c537a6bbf78689f88fbfa`（`git_dirty=0`），发行包 `0.2.0-rc2.20261203`，archive SHA-256 `f9f0d4f5ad81ea6def32b1df3677ae8b294c00ab66a0c9a436902cfb0abac4af`。
- **运行方式：** `package-state` 模式，使用 `scripts/ga-closeout/package-stack.sh up` 解包启动的**实际发行镜像容器**（无宿主 go build、无源码重编译）。
- **runId：** `ar2-pkg-final2-20261203T145645Z`（独立包栈 `yaji-gapkg-477e7fc8`）。
- **结论：** **PASS（PASS=73 / FAIL=0，共 73 项断言，exit 0）**；包栈 down 后 `cleanupResult=PASS`（容器/卷/网络 0 残留）。
- **实际运行镜像：** app `sha256:9c9015112f89d4c0dbfc114d157c2edcc23bf767613cbbf4d0d73a572e4f7cb8`、frontend `sha256:805dabc44dcd79ef2c85a2c5bf330fc25973bd84959a221df41f8aad523e7100`（与包内 `images.manifest.tsv` 一致）。
- **数据库迁移 head：** 19；**TLS：** loopback 自签 CA `<tlsOrigin>`（CA sha256=`5c05d80ce5fcdb2529f7875520bbe925eaddfb3a994ebf837f48e1e901fb416b`）；**app 容器内 `/app/yajid` SHA-256：** `b79de02cd5d79cd7aa68cc3eff375dfcba57c0bc38f4583de2ad9c41ee4506cb`。

## 1. package-state 模式适配（脚本改动，产品/镜像未改）

- 跳过 `ga-isolated-stack` 与宿主 `go build`；直接加载包栈 state。
- HTTP/MCP 全部走 `GA_TLS_ORIGIN`，harness/curl 均以 `GA_CA_CERT` **显式校验证书**（不关闭校验）。
- DB 注入/事实查询：`docker exec GA_PG_CONTAINER psql ...`（不经宿主 PG 端口/共享库）。
- yaji-admin：实际 app 容器内 `/app/yaji-admin`（不是宿主二进制）。
- S3 证据：包栈 RustFS 不发布宿主端口，改用 `minio/mc` 容器在包栈网络内执行 ls/stat/cat（`docker run --network <project>_default --entrypoint mc ...`）。
- app 日志：`docker logs <project>-app-1`（`--tail 2000` 刷新到证据 `logs/app.log`）。
- **SIGKILL 等价注入：** `docker kill --signal KILL <app 容器>`，以 `State.ExitCode=137`、`State.Running=false`、TLS healthz!=200 作为崩溃证据。为在容器自动重启前**确定性取得崩溃现场 DB 事实**（S1-04/S1L-02/S1C-03 等），kill 前临时 `docker update --restart=no`；`restart_yajid` 恢复 `restart=unless-stopped` 并 `docker start`，随后校验：新 `StartedAt`、TLS healthz=200、实例 ID 匹配、DB head=19（4 个 AR2-RESTART-* 全部 PASS）。这与宿主 SIGKILL→重启语义等价，仅把“自动重启窗口”改为可控窗口，产品/镜像未改。
- 容量 smoke 放在 S3 revoke / S5 disable 之前执行（这两场景会撤销/停用本账号凭据）。

## 2. 覆盖（73 项断言，全部 PASS）

| 分组 | PASS | 说明 |
|---|---:|---|
| AR2-S1 | 11 | put_grant 槽位登记后、complete 前 kill；原 uploadId+幂等键续办、唯一版本/审计 |
| AR2-S1L | 7 | 旧单包 PUT 写对象后提交事务中 kill；责任台账保留、原 URL/字节重试、清理器复扫 |
| AR2-S1C | 8 | 无幂等键 complete 终态事务中 kill；重启清退遗留 claim（日志 0→1）、83ms 内原 uploadId 重试成功、唯一版本/审计 |
| AR2-S2A | 4 | 消费事务注错 → 同键续办、唯一版本 |
| AR2-S2B | 4 | 消费事务中 DB 后端被终止 → 结果未知 → 同键重试收敛 |
| AR2-S2C | 3 | 消费事务中 kill → 重启同键续办 |
| AR2-S2D | 3 | 消费请求响应丢失 → 同键重试唯一版本 |
| AR2-S3A/B/C | 6 | complete 与撤销竞态（撤销先提交/complete 先提交/消费先提交） |
| AR2-S4 | 3 | 缺片 4xx 不落幂等快照 → 补齐 → 同键 complete |
| AR2-S5 | 3 | complete 与停用竞态；重新启用不复活旧凭据 |
| AR2-CRASH / RESTART | 8 | docker kill（4 次 exitCode=137）+ 重启就绪/新 StartedAt/实例/head=19（4 次） |
| AR2-IMG / PKG / MIGRATION / TLS | 6 | 实际镜像 ID 与包清单、archive SHA、VERSION/git_dirty、head=19、TLS healthz/实例绑定 |
| AR2-CLEANUP / SECRET / SEC-LEAK | 3 | 包栈 down 0 残留、证据脱敏扫描 0 命中 |

> 与宿主版原 68 项相比：全部 S1/S1L/S1C/S2A-D/S3/S4/S5 场景断言均保留并通过；原 `ISO-STACK-*`（ga-isolated-stack 启动/空库/种子）5 项由 6 项包镜像身份/迁移/TLS 绑定检查替代；新增 4 项容量 smoke。共 73 项。

## 3. 实镜像容量 smoke（AR2-CAP，经 TLS edge）

- 8 并发混合上传生命周期：**4 单包 + 4 个 4 片（5MiB/片，合法 ZIP 包）全部成功**；错误率 0；HTTP 5xx=0。
- **p95 = 1457.5ms**（p50=1255.8ms，max=1576.5ms；本机保守阈值 15000ms）。
- **app 容器 RSS 峰值 = 167.8MiB**（`docker stats` 采样；≤2048MiB 检查项；本轮 smoke 历时很短，采样数 1，属短时观测，不替代 30min 宿主容量证据）。
- 所有请求经 `https://127.0.0.1:<tls>` TLS edge → 实际 frontend → 实际 app；CA 真校验。

## 4. 命令与退出码

```bash
# 起实际解包包栈（独立 project/随机端口/TLS edge）
bash scripts/ga-closeout/package-stack.sh up \
  --package dist/yaji-release-0.2.0-rc2.20261203-arm64 --run-id ar2-pkg-final2-20261203T145645Z
# exit 0；project=yaji-gapkg-477e7fc8 head=19

# 实际镜像 AR-2 全量（73 项断言 + 容量 smoke；结束时脚本自动 down 包栈）
bash scripts/interruption-ar2.sh --package-state <state.env> \
  --run-id ar2-pkg-final2-20261203T145645Z
# exit 0；PASS=73 FAIL=0；packageStackDownRc=0；cleanupResult=PASS
```

**迭代记录（开发期 harness 自检，非产品失败；均使用新 run ID，未覆盖旧证据）：**
- `--only cap,s1`：S1 通过 22 项；CAP 因脚本 `local` 变量求值顺序报 unbound，修复。
- `-cap`：CAP 4 个 multipart 建版 `invalid_artifact`——15MiB 单 HTML 超过单文件 10MiB 上限；改用合法 ZIP 包（index.html+assets）。
- `-cap2`：重复容量 smoke 因 run tag 截断导致幂等键复用冲突；改为每次唯一 tag，修复。
- `-cap3`：容量单测通过（8/8，p95/ RSS PASS）。
- 全量尝试 1：PASS=69 FAIL=4，CAP 在 S5 停用账号后执行导致 `invalid_token`；把 CAP 移到 S3/S5 之前，最终 run 全 PASS。

## 5. 证据文件

- `checks.txt` / `result.txt` / `result.json` / `README.md`
- `metadata.txt`（包 SHA、VERSION/git、实际 image ID、frontend ID、app binary SHA、DB 容器、head、TLS CA SHA、restart policy 记录）
- `package-mode.txt`（tlsOrigin / CA sha）
- `scenario-*/`: `db.txt` / `objects.txt` / `steps.log` / `crash.txt` / `claim-release.txt` / `retry-latency.txt`
- `scenario-capacity-smoke/`: `capacity.json` / `capacity-summary.txt` / `rss-samples.txt` / `capacity.err`
- `logs/app.log`（docker logs 刷新归档）、`logs/package-stack-down.log`
- `commands.log`、`cleanup.txt`、`sanitization.txt`

包栈侧证据：`docs/verification/agent-cc-codex-2026-12-03/evidence-ga-closeout/ar2-pkg-final2-20261203T145645Z/`
（`package-identity.txt`、`cleanup.txt` cleanupResult=PASS、`config/`、`logs/`）。

## 6. 残余风险 / 限制（如实保留，不写成 PASS）

1. **崩溃注入机制差异：** 容器版以 `docker kill --signal KILL` + 临时 `restart=no`（重启阶段恢复并以 `docker start` 启动）来取得确定性崩溃现场；对应用户态 SIGKILL→重启，但不是“完全由 restart policy 自动拉起”的原样路径。4 次重启均实测新 StartedAt、healthz=200、实例匹配、head=19。
2. **容量 smoke 是短时补充，不替代 30min 宿主容量证据**：仅 8 个并发生命周期，p95 1457.5ms、RSS 167.8MiB（sampling 1 次）；30min 长稳/floor/cap 预算矩阵见 task-5 的 `ar3-cap-full2-20261203T135752Z`（31 PASS/13 NOTE/0 FAIL）——该 run 为宿主 build，本 run 补实际镜像运行时证据。
3. **TLS 为隔离 loopback + 自签 CA**，不是公网受信证书/生产入口；客户端为脚本夹具（harness），不是双真实客户端。
4. **对象存储证据**经 minio/mc 容器（RustFS 不发布宿主端口）获取；对象级 I/O 计数器未测。
5. DB 注入（trigger/sleep/pg_terminate_backend）在隔离包栈 DB 上执行，归属运行实例但不改产品代码/镜像。
6. 单实例部署假设；未覆盖多实例/连接池耗尽/百万级事件。
7. `--only cap,s1`/`-cap*` 为开发期迭代证据目录，最终结论以本 run（`ar2-pkg-final2-20261203T145645Z`）为准。
