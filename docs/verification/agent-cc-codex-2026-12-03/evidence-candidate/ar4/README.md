# AR-4 多入口真实 TLS + 共享缓存矩阵（evidence）

本目录是 AR-4 GA 收口证据：真实 TLS 入口 + 计划部署形态的 nginx `proxy_cache` 共享缓存，
覆盖包 dist、Registry（packument/manifest/dist/files）、works 文件正文、下载票据兑换、
独立 origin 预览、匿名对象桶直读，以及关下载（多版本）、转私、下架、单版隔离/恢复、撤回、
别名/标签、缺失/损坏对象、源站不可达等治理/故障态。

## 1. 运行方式

```bash
# 当前工作树（默认：新 run ID、证据写入本目录、结束清理隔离 project/卷/网络）
bash scripts/ar4-cache-matrix.sh

# 最终解包镜像复跑（绝对路径的 bin/yajid 或 yajid）
bash scripts/ar4-cache-matrix.sh --package /path/to/unpacked-rc

# 直接指定二进制 + 绑定源码 HEAD（拒绝错绑证据）
bash scripts/ar4-cache-matrix.sh --yajid-binary /path/to/yajid --expect-head "$(git rev-parse HEAD)"

# 调试：保留 /tmp 运行目录（隔离 docker 资源仍会清理）
bash scripts/ar4-cache-matrix.sh --keep
```

**实际解包镜像模式**（task-6：AR-4 收敛到真实镜像证据）：

```bash
# 1) 用发行包内实际镜像起独立包栈（自签 TLS edge + 随机端口/独立卷/库/桶）
bash scripts/ga-closeout/package-stack.sh up \
  --package dist/yaji-release-0.2.0-rc2.20261203-arm64 \
  --run-id 20261203T223000Z-ar4pkg4          # 输出 STATE_FILE=<state.env>

# 2) 在该包栈之前叠加真实 TLS edge + nginx proxy_cache 共享缓存层并跑同一矩阵
bash scripts/ar4-cache-matrix.sh \
  --package-state <STATE_FILE> \
  --expect-package-sha f9f0d4f5ad81ea6def32b1df3677ae8b294c00ab66a0c9a436902cfb0abac4af \
  --run-id 20261203T225000Z-ar4-image5
```

`--package-state` 模式跳过自建 `ga-isolated-stack`/工作树 yajid：先校验包 `VERSION`
（`git_commit`/`git_dirty`/arch）、tar.gz SHA-256、`images.manifest.tsv` 与实际运行容器的
image ID、迁移 head=19、seed 计数与实例 ID，然后复用包栈的 app/frontend/preview 宿主端口；
矩阵仍由本脚本提供 TLS edge + `proxy_cache` 共享缓存（`deploy/verify-cache` 不随发行包发布，
属于计划部署的缓存层夹具）。为覆盖对象桶匿名拒绝/缺失损坏，脚本在包栈私网内起一个
nginx stream 代理到 rustfs:9000（只发布 127.0.0.1 随机端口，结束删除）；源站不可达阶段
停止包栈 frontend 入口（秒级、app/DB 保持运行），恢复后按权威精确版结果重新取字节；
结束同时 `package-stack.sh down` 清理实际镜像 project/卷/网络/runtime。

源码/二进制模式会启动独立 `ga-isolated-stack`（PG + RustFS + 当前工作树/指定二进制 yajid，
随机端口/库/桶/卷）与独立 TLS/缓存 compose project（自签 CA 仅存 /tmp），
结束后 `down -v` 并核对无容器/卷/网络/端口残留。
退出码：`0 PASS / 1 FAIL / 2 BLOCKED / 3 夹具失败`。

## 2. 关键 run

| run 目录 | 状态 | 用途 |
|---|---|---|
| `20261203T130500Z-ar4-fifth` | **FAIL**（PASS=243 FAIL=13 NOTE=15） | 修复前证据：api 错误响应公共缓存头导致共享缓存缓存 404/500；`defects.md` 记录缺陷与最小修复点。 |
| `20261203T134000Z-ar4-final` | **PASS**（PASS=243 / FAIL=0 / SKIP=0 / NOTE=15） | 产品修复后最终矩阵：拒绝响应不落缓存、恢复后 200、别名 308 private,no-store、源站恢复/拒绝语义。 |
| `20261203T135500Z-ar4-package` | **PASS**（同检查集） | `--package` 复跑钩子验证：以解包目录布局（`bin/yajid`）启动外部二进制，`env.txt` 绑定 `yajidSource=external` 与 sha256（源码构建产物，非发行镜像）。 |
| `20261203T225000Z-ar4-image5` | **PASS**（PASS=248 / FAIL=0 / SKIP=0 / NOTE=15） | **最终实际解包镜像证据**：冻结提交 `acee7b8`、发行包 `0.2.0-rc2.20261203`（archive SHA-256 `f9f0d4f5…`、head=19）。`env.txt`/`package/running-images.txt` 绑定 app image ID `sha256:9c9015…`、frontend image ID `sha256:805dab…`、postgres/rustfs 实际 image ID 与 `images.manifest.tsv` 一致；`env.txt` 绑定脚本/驱动 SHA；矩阵在其 TLS/缓存入口实测，包栈与缓存 project 清理均为 PASS。 |
| `20261203T223500Z-ar4-image4` | PASS（同检查集） | 同一矩阵的较早实际镜像 run（脚本修订前的 cleanup 证据拷贝缺陷，结果一致）；仅作对照，以 `*-image5` 为准。 |

修复内容、文件/行与回归命令见 [`FIXES.md`](FIXES.md)。

> 更早的 run（`*-first` / `*-second` / `*-third` / `*-fourth-INVALID` / `*-image1` /
> `*-image2` / `*-image3`）是脚本/夹具开发迭代，不用于验收结论；`*-image4` 与最终
> `*-image5` 结果一致，但 image5 绑定了最终脚本 SHA 与完整清理证据：
> `*-fourth-INVALID` 是脚本中止时旧 finalize 误写 PASS 的无效产物（finalize 已加
> “矩阵未执行 → BLOCKED”守卫）；image1 在包栈前置阶段中止；image2/image3 因 TTL 边界
> 与源站故障注入时序（stop 过慢）导致 K 阶段 FAIL，已修复为“按 origin 不可达快速注入 +
> 固定 TTL 边界余量”后得到 image4/image5 PASS。请只引用 `*-final` / `*-image5`。

## 3. 证据内容

每个 run 目录：

- `result.txt` / `status.txt` / `summary.md`：最终状态、逐项检查、窗口/边界与清理结果；
- `prechecks.tsv`：夹具/构建/清理/Go 回归等前置检查；
- `checks.tsv`：矩阵逐项断言（PASS/FAIL/SKIP/NOTE；NOTE 是已声明的窗口或边界，不是失败）；
- `headers.jsonl`：每次请求的脱敏响应头（ETag/Cache-Control/X-Yaji-Cache/Content-Length 等）、
  字节 SHA-256/大小、状态、cache 状态；tarball 只留摘要不落字节；
- `bodies/`：公开 JSON/HTML/文本响应（已脱敏，便于核对策略/表示）；
- `config/`：实际渲染的 edge/frontend nginx 配置、nginx -t、go vet/build 日志；
- `cache/edge-access.log` + `cache/entries.txt`：nginx 访问日志（方法/归一化 URI/状态/
  `cache=`/`upstream=`，无 Cookie/Bearer/查询串）与缓存卷条目计数；
- `commands.log`：运行命令、退出码与关键步骤（无凭据）；
- `cleanup.log`：隔离 project/卷/网络/端口清理与残留核对；
- `go-tests/run.log` + `command.log`：受影响包与 api AR-4 回归（隔离 PG/RustFS，含 `-v` 实际用例）；
- `env.txt`：脱敏环境（git HEAD、脚本/驱动 SHA、yajid SHA、迁移 head、镜像/配置摘要、端口）；
- `defects.md`：仅失败 run 生成（存在失败的产品缺陷时）；
- `package/`（实际解包镜像 run）：`VERSION`、`images.manifest.tsv`、`SHA256SUMS`、
  `package-identity.txt`（包栈身份）、`running-images.txt`（manifest vs 实际容器 image ID）、
  `identity-summary.txt`（归档 SHA/commit/head/镜像 ID/PASS 计数汇总）。

## 4. 已声明的边界（NOTE）

- **共享缓存窗口**：治理拒绝前已缓存的公开 200 在 TTL 内仍可能被返回（dist 60s、Registry/元数据 30s；
  `WINDOW-*` 行记录实测剩余秒数）。到期后由 `proxy_cache_revalidate` 回源，按当前策略拒绝；
  未启用 `proxy_cache_use_stale`，源站明确拒绝/不可达时不得回退旧字节。
- **HEAD 缓存**：nginx 以请求方法参与缓存键，已缓存的 HEAD 响应在 TTL 内同样可能返回旧 200；
  未缓存的 HEAD 立即回源并按当前策略拒绝（`D-HEAD-*`）。
- **Age 头**：nginx `proxy_cache` 默认不为命中响应补 `Age`；缓存年龄由 origin `max-age`、
  ETag/304 重验与 edge `cache=` 日志度量，不提供精确 Age（`L-AGE-HEADER-ABSENT`）。
- **源站恢复窗口**：nginx upstream 默认 `max_fails=1/fail_timeout=10s`，源站恢复后边缘最多约 10s
  仍可能 502；矩阵在窗口内重试至权威精确版 200（`K-UPSTREAM-FAIL-WINDOW`）。
- **不可即时撤回**：共享缓存窗口内的在途响应与已下载文件无法追回；旧票据在治理撤销后停止兑换，
  但不承诺已取走字节不可读。镜像/离线窗口与 `STALE_MAX` 语义见 `mirror-live-final` 证据。
- **实际镜像模式的源站故障注入**：停止包栈 frontend 入口（nginx 秒级停止，app/DB 保持运行），
  使缓存回源路径连接失败；这与“源站不可达”的缓存语义一致，且避免 app 优雅停机耗时吞掉 60s
  缓存 TTL 观测窗口（`K-ORIGIN-DOWN`/`K-FRESH-*`/`K-POST-TTL-*` 均实测）。
- **匿名对象桶**：RustFS bucket 私有，匿名 GET/HEAD/List 均拒绝；损坏/缺失对象仅对隔离 bucket 合成并恢复。

## 5. 与既有证据的关系

- 镜像 proxy/sync 的拒绝、重启、清理失败、迟到回源、逐版恢复由
  `../mirror-live-final/` 覆盖；本目录验证的是**源站 + TLS 入口 + 共享缓存**多入口矩阵与票据/预览语义。
- 本目录只提交证据，不修改 `CANDIDATE-VERIFICATION.md` / `GA-CLOSEOUT-PLAN.md` /
  `ROOT-CAUSE-AND-FIX-PLAN.md`；AR 状态与 GA 结论由 lead 统一收口。
