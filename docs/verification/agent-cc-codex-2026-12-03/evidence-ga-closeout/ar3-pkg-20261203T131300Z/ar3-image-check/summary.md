# AR-3 实际解包发行镜像复核（0.2.0-rc2.20261203 / head19）

- **目的：** 在 `scripts/ga-closeout/package-stack.sh` 解包启动的**实际发行镜像**上复核 AR-3 上传对象回收/清理行为，而不是源码重编译或外部二进制。
- **包：** `dist/yaji-release-0.2.0-rc2.20261203-arm64`，archive SHA-256 `f9f0d4f5ad81ea6def32b1df3677ae8b294c00ab66a0c9a436902cfb0abac4af`（与发行 SHA256SUMS/lead 指定一致）。
- **VERSION：** `version=0.2.0-rc2.20261203`、`git_commit=acee7b8e1cce692f7e7c537a6bbf78689f88fbfa`、`git_dirty=0`。
- **实际运行镜像（容器 image ID 与包内 images.manifest.tsv 完全一致）：**
  - app `yaji-app:0.2.0-rc2.20261203` = `sha256:9c9015112f89d4c0dbfc114d157c2edcc23bf767613cbbf4d0d73a572e4f7cb8`
  - frontend = `sha256:805dabc44dcd79ef2c85a2c5bf330fc25973bd84959a221df41f8aad523e7100`
- **隔离包栈：** `yaji-gapkg-55e08f81`（与 lead 的包栈、`yaji-ga`、生产数据无关；随机回环端口 + 自签 CA 的 TLS edge → 实际 frontend → 实际 app → 独立 PG/RustFS 卷）。
- **迁移 head：** 19；`upload_orphan_objects.claimed_at/claim_token` 两列存在（0018 已在镜像内）。
- **结论：** `RESULT=PASS PASS=23 FAIL=0 NOTE=1`（exit 0）；包栈 down 后 `CLEANUP_RESULT=PASS`（容器/卷/网络 0 残留）。唯一 NOTE 为预算边界测试前的隔离夹具清理（非产品问题）。

## 检查明细（`checks.tsv`）

| 检查 | 结果 | 说明 |
|---|---|---|
| PKG-ARCHIVE-SHA | PASS | archive sha 与预期一致 |
| PKG-VERSION / PKG-GIT-COMMIT | PASS | 0.2.0-rc2.20261203 / acee7b8 / dirty=0 |
| IMG-APP-ID / IMG-FRONTEND-ID | PASS | 运行容器 image ID = 包清单 image ID |
| DB-MIGRATION-HEAD-19 | PASS | head=19 |
| DB-0018-CLAIM-COLUMNS | PASS | claimed_at/claim_token 均存在 |
| APP-ADMIN-BINARY | PASS | app 容器内 `/app/yaji-admin` 可执行 |
| DRYRUN-EXIT-0 | PASS | `cleanup-uploads --json --upload-grace 0s --limit 100`（默认 dry-run）exit 0 |
| DRYRUN-DB-ZERO-WRITE | PASS | DB 行数/台账指纹前后完全一致 |
| DRYRUN-S3-ZERO-WRITE | PASS | S3 对象数 before=61/after=61（dev seed 对象的递归计数） |
| DRYRUN-REPORT-DELETED-0 | PASS | 报告 `dryRun=true`，各分类 deleted=0（本次候选 expiredSessions=2 也未删除） |
| ORPHAN-EXECUTE-DELETE | PASS | seed 1 对象+台账后 `--execute`：candidates=1/deleted=1，台账=0，对象已不存在（attempt=1；未与后台 30s 复扫竞争） |
| FAIL-EXIT-NONZERO | PASS | `docker stop rustfs` 后 cleanup exit=1（预期） |
| FAIL-RESPONSIBILITY-KEPT | PASS | attempts=1、claimed_at 空、next_attempt_at 未来、last_error 记录 |
| FAIL-REPORT-FAILED | PASS | `orphanObjects.failed=1` |
| FAIL-S3-RECOVERED | PASS | `docker start rustfs` 后 TLS healthz=200 且 S3 内部探测可用 |
| FAIL-RECOVERED-SETTLED | PASS | 强制到期后再跑 cleanup exit=0，台账行=0 |
| UNKNOWN-EXIT-NONZERO | PASS | `docker pause rustfs` 悬挂对象 I/O；cleanup exit=1（预期） |
| UNKNOWN-BOUNDED-IO | PASS | 命令耗时 **30s** 返回（默认 `uploadgc.DefaultDeleteTimeout=30s`，有界） |
| UNKNOWN-RESPONSIBILITY-KEPT | PASS | attempts=1、claim 清空、last_error 含 timeout/deadline（结果不明不销账） |
| UNKNOWN-RECOVERED-SETTLED | PASS | `docker unpause` + 强制到期后 cleanup exit=0、台账=0 |
| LIMITS-413-429 | PASS | TLS 入口：单包 10MiB+1 → 413 `upload_too_large`；分片 100MiB+1 → 413 `upload_too_large`；3×100MiB 声明 = 201/201/429 `upload_budget_exceeded` |
| LIMITS-BUDGET-PREP | NOTE | 隔离夹具内先使历史 pending/uploaded 会话过期，让预算从 0 声明字节起测（产品配置未改） |

## 命令与退出码

完整命令记录见 `commands.log`；关键命令：

```bash
# 起包栈（实际解包镜像；独立 project/随机端口/TLS edge）
bash scripts/ga-closeout/package-stack.sh up \
  --package dist/yaji-release-0.2.0-rc2.20261203-arm64 --run-id ar3-pkg-20261203T131300Z
# exit 0；STATE_FILE=...（临时运行目录，down 后已删除）

# 本复核脚本（使用包栈 state）
bash scripts/ga-closeout/ar3-package-image-check.sh --state <state.env>
# exit 0；RESULT=PASS PASS=23 FAIL=0 NOTE=1

# 清理包栈
bash scripts/ga-closeout/package-stack.sh down --state <state.env>
# exit 0；CLEANUP_RESULT=PASS（edge/compose containers=0，volumes=0）
```

包内 `yaji-admin cleanup-uploads` 关键子命令（均为实际 app 容器内执行）：
- dry-run：`docker exec <project>-app-1 /app/yaji-admin cleanup-uploads --json --upload-grace 0s --limit 100` → exit 0
- execute（孤儿）：`... --execute ...` → exit 0，candidates=1/deleted=1
- 明确失败（rustfs stopped）：`... --execute ...` → exit 1，failed=1；恢复后 → exit 0，row=0
- 结果不明（rustfs paused）：`... --execute ...` → exit 1（30s 有界），attempts=1/claim 清空；恢复后 → exit 0，row=0
- 预算/413：真实 TLS 入口 + Web 会话 `POST /api/transfers/uploads`（见 `upload-limits.json`）

## 产物

- `checks.tsv`、`result.txt`、`commands.log`
- `package-identity.txt`（包 SHA/git/image ID/head/0018 列）
- `dryrun.json`、`orphan-execute-attempt1.json`、`definite-failure.json`、`unknown-result.json`、`upload-limits.json`
- `logs/`（admin/mc/psql/rustfs 停启等命令日志，已脱敏）
- 包栈证据目录（同级）：`package-identity.txt`、`cleanup.txt`、`config/`、`logs/`、`state-file.txt`

## 备注 / 限制

1. 该验证只覆盖**内网隔离包栈**（loopback + 自签 CA）；未使用公网受信证书/生产入口，符合当前 GA 范围约定。
2. `docker stop/pause` 注入对象存储故障是隔离夹具手段；产品侧行为按默认 30s 单对象删除 I/O 超时与持久认领/退避规则验证（与 Go 确定性回归一致）。
3. 运行 `package-stack.sh up` 时该脚本（由 lead 维护，未在本任务范围修改）在收集 `config/env-keys.txt` 的 PYENV heredoc 处打印过一次非致命 `SyntaxError`；包栈本身 healthz/head/镜像绑定均正常，仅该辅助 evidence 文件缺失。已记录供 lead 复核，不影响本复核结论。
