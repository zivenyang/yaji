# task-15：镜像验收脚本语义修复 + 同候选复跑说明

本目录是 `scripts/mirror-live-verify.sh` 修复 `require(expected/actual)` 语义后，
在候选 HEAD `f5fccd1` 上对真实隔离源站重跑 proxy/sync 镜像撤销的最终证据。
原 `../mirror-live/` 证据保留作对照（本次未改写，git 工作区干净）。

## 1. 修复内容（仅 `scripts/mirror-live-verify.sh`）

**问题（评审 P1-2）**：`require(name, ok, expected, actual)` 的 `actual` 在若干
BLOCKED/失败分支被写成失败提示，导致 PASS 行自相矛盾，例如：

- 旧：`PASS API-LOGIN :: expected=linjian 登录成功 actual=登录失败（BLOCKED）`
- 旧：`PASS PROXY-START :: expected=healthz=200 actual=healthz 未就绪`
- 旧：`PASS PROXY-RESTART-HEALTHZ :: expected=重启后 healthz=200 actual=healthz 未就绪`

**修复**：`require` 拆分为 `expected` / `actual` / `fail_detail` 三个语义：

- PASS 行 `actual` 只允许实测值或空字符串，绝不写失败提示；
- 仅 FAIL/BLOCKED 行才使用 `fail_detail` 作为诊断；
- 新增 `require_mirror_start` / `require_mirror_health` 辅助函数，启动/重启断言
  PASS 记录 `healthz=200 pid=<pid>`，失败才记录“未就绪”；
- `API-LOGIN` PASS 记录 `HTTP 200/会话已建立`，失败才记录 `登录失败（BLOCKED）`。
- 新增保护：证据目录已存在时默认拒绝覆盖（`MIRROR_LIVE_EVIDENCE_REPLACE=1`
  才允许同目录重跑），避免误毁原对照证据；可用 `MIRROR_LIVE_EXPECT_HEAD`
  绑定候选 HEAD，不匹配则拒绝运行（本次绑定 `f5fccd1`）。

修复后对应行示例：

- `PASS API-LOGIN :: expected=linjian 登录成功 actual=HTTP 200/会话已建立`
- `PASS PROXY-START :: expected=healthz=200 actual=healthz=200 pid=46780`
- `PASS SYNC-RESTART-HEALTHZ :: expected=重启后 healthz=200 actual=healthz=200 pid=52306`

与旧 `../mirror-live/checks.txt` 对比：110 项检查的判定结果全部不变；差异仅为
实测值（pid/时间戳）、隔离 project id、镜像二进制 SHA 等运行环境字段，
以及上述语义修复行。未改动任何撤销/恢复/同步断言。

## 2. 代码与基线绑定

- 运行时刻 HEAD：`f5fccd106fefd7a36384658eecf3f9a8dc84b42b`
  （`env.txt` 的 `gitHead` 与 `expectedHead` 一致；`commands.log` 首行亦记录）。
- 运行时刻 dirtyFiles=10（`env.txt` 的 `gitDirtyFiles`；主要是并行验收脚本/
  证据与本脚本修改），未修改 `backend/**`：`git status --porcelain -- backend`
  为空。
- `git diff 8a2ab98..HEAD -- backend/internal/mirror backend/cmd/yaji-mirror`
  为空：镜像产品代码仍等于任务基线（镜像服务代码最后一次变更是 `8a2ab98`）。
- 镜像由当前工作树构建：`go build ./cmd/yaji-mirror` 退出码 0，二进制 SHA-256
  见 `env.txt` 的 `mirrorBinarySha256`（本次为 `b90dd24a5fcdd03b…`）。
- 源站为 `scripts/ga-isolated-stack.sh` 起的独立 compose project
  `yaji-p4-mirlive-784dc1e9`（真实 PG + RustFS + 当前工作树 yajid，head=17，
  seed 16 works，随机端口/口令/卷；见 `env.txt`）。

## 3. 结果（110 PASS / 0 FAIL / 0 BLOCKED）

- `checks.txt` / `result.json`：**PASS 110 / FAIL 0 / BLOCKED 0**；
  验证器退出码 0，脱敏扫描 hits=0（4 个隔离栈凭据值均未出现在证据中）。
- `cleanup.txt`：本次 project down rc=0，containers/volumes/network=0，
  yajid 进程 dead，5 个镜像实例端口清理后不可连接，`cleanupOk=1`。
- **TTL NOTE**：`result.json` 的 `notes` 与 `summary.md`「备注 / 已知残余窗口」
  记录 `PROXY-TTL-WINDOW-RESIDUAL`：源站 dist `public, max-age=30` 且镜像自身
  packument 30s / manifest·dist 60s TTL；关闭下载后、镜像下一次权威检查前，
  已缓存 dist 实测仍可 200（如实记录、不计 PASS）；镜像观察到
  `403 download_disabled` 后即停止全部字节、不回退缓存/stale，重启后仍拒绝。
- 原 `../mirror-live/` 证据未改写（`git status --porcelain -- .../mirror-live`
  为空），可逐项对照；差异仅限运行环境字段与上述语义修复行。

## 4. 运行命令与清理

```sh
MIRROR_LIVE_EVIDENCE="$PWD/docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/mirror-live-final" \
MIRROR_LIVE_EXPECT_HEAD=f5fccd106fefd7a36384658eecf3f9a8dc84b42b \
bash scripts/mirror-live-verify.sh
```

- 隔离 project：`yaji-p4-mirlive-784dc1e9` 已 `down --state`（downRc=0），
  容器/卷/网络 0 残留；运行目录含隔离栈随机凭据/缓存，已在证据落盘与扫描后删除。
- 未触碰 `yaji-ga`/生产数据；未修改 `backend/**`；未 git commit。

## 5. 证据索引

- `env.txt`：HEAD/expectedHead/dirtyFiles、构建 SHA、隔离栈与 seed 信息。
- `commands.log`：118 条命令（栈启动、go build、curl、API、gate、sleep）及退出码/HTTP 状态。
- `checks.txt` / `result.json`：110 项检查与 TTL NOTE。
- `gate/request-log.jsonl`：278 个镜像回源请求（无凭据头值）。
- `origin/`、`proxy-basic/`、`proxy-persist-fail/`、`proxy-cleanup-fail/`、
  `proxy-late/`、`sync-main/`：脱敏响应头、字节 SHA、缓存 index、
  `distribution-decisions.json`、镜像日志、重启前后 status/decisions 快照。
- `cleanup.txt`、`scan-secrets.txt`、`summary.md`、`verifier.log`。
