# AR-5 实际解包镜像复跑：包栈模式与证据绑定

## 包与镜像

- 发行包：`dist/yaji-release-0.2.0-rc2.20261203-arm64`
- archive SHA-256：`f9f0d4f5ad81ea6def32b1df3677ae8b294c00ab66a0c9a436902cfb0abac4af`
- 包内 VERSION：`version=0.2.0-rc2.20261203` / `git_commit=acee7b8e1cce692f7e7c537a6bbf78689f88fbfa` / `git_dirty=0`
- 实际运行 app 镜像 ID：`sha256:9c9015112f89d4c0dbfc114d157c2edcc23bf767613cbbf4d0d73a572e4f7cb8`（与 `images.manifest.tsv` 一致）
- 实际运行 frontend 镜像 ID：`sha256:805dabc44dcd79ef2c85a2c5bf330fc25973bd84959a221df41f8aad523e7100`（与 manifest 一致）
- 迁移 head：`19`（`0019_notification_suppression.sql` 已在包内镜像执行）
- 说明：本地构建镜像在 manifest 中 `repo_digest=-`，无 RepoDigest；因此以 **实际运行容器 Image ID + 包 manifest image_id 一致** 作为 digest 绑定（见 `artifacts/package-identity.txt` 与 `checks.txt::PKG-IMAGE-*`）。

## 实际执行命令（摘要；完整命令与退出码见 metadata.txt 的 invocation= 与 commands.txt）

```bash
# 1) 解包发行镜像的独立包栈（独立 project / 随机回环端口 / 独立卷库桶 / TLS edge）
bash scripts/ga-closeout/package-stack.sh up \
  --package dist/yaji-release-0.2.0-rc2.20261203-arm64 \
  --run-id ar5pkg-run3-20261203T131605Z
# → STATE_FILE=<runtime>/state.env（project=yaji-gapkg-c734217a，TLS origin=https://127.0.0.1:63812）

# 2) AR-5 全量并发/通知在真实镜像 TLS 入口上复跑（CA=GA_CA_CERT，DB 只读=GA_PG_CONTAINER）
bash scripts/concurrency-ar5.sh \
  --package-state <runtime>/state.env \
  --run-id ar5-pkg-final-20261203T131629Z
# → exit 0；PASS=195 FAIL=0；auto=0 manual=0；deadlock=0/0；包栈清理 0 残留
```

## 包栈模式行为（scripts/concurrency-ar5.sh）

- `--package-state <state.env>`：跳过 `ga-isolated-stack` up/down，不构建工作树；HTTP/MCP 走 `GA_TLS_ORIGIN` 的真实 TLS edge，curl/Python 均以 `GA_CA_CERT` 校验证书（`SSL_CERT_FILE`/`CURL_CA_BUNDLE`，未关闭校验）。
- DB 只读/核对走 `docker exec -i GA_PG_CONTAINER psql`（不经过共享库）。
- manual 阶段：不 kill 宿主进程；备份 env → 追加 `YAJI_PUBLISH_REVIEW=manual` → `docker compose -p GA_PROJECT -f GA_COMPOSE_FILE -f GA_OVERLAY up -d --force-recreate app` → TLS health/instance 校验 → 跑 D1–D7；收尾恢复 env 并 force-recreate 回 auto（`PHASE-PKG-MANUAL`/`PHASE-PKG-RESTORE` PASS）。
- 收尾：保存 app（auto/manual/final 阶段）与 PostgreSQL 日志并统计 deadlock；`package-stack.sh down --state <state.env>` 清理包栈，核对 container/volume/network/edge 均 0 残留（`CLEANUP` PASS）。
- 发行包内文件未修改；仅修改 `scripts/concurrency-ar5.sh`（不随包）并新增证据。

## 中间失败 run（保留、不覆盖；非最终结论）

- `ar5-pkg-full-20261203T131334Z`、`ar5-pkg-final-20261203T131457Z`：包栈模式实现的首轮自测失败（`docker exec -T` 参数错误 → psql 读取全失败），已修复为 `docker exec -i` 后重跑；失败证据保留以便复核实现过程。
