# yaji-mirror 部署说明

`yaji-mirror` 是雅集 P2 的**只读** Registry 镜像：只复制公开包数据
（packument / manifest / dist / files），不访问数据库，不复制用户、社交、统计、
审计或私有内容；源站无需改动。

## 构建与启动（compose profile `mirror`，默认不启动）

```sh
# 只启动镜像（前提：origin 可达；默认指向同一 compose 网络的 app:8088）
docker compose --profile mirror up -d --build mirror

# 或同时启动源站容器栈 + 镜像
docker compose --profile stack --profile mirror up -d --build
```

镜像地址：`http://127.0.0.1:${YAJI_MIRROR_PORT:-18090}`（仅绑定 127.0.0.1，
生产由内网反向代理暴露）。健康检查：`GET /healthz`。

独立构建（上下文为 `backend/`，复用 vendor，不新增依赖）：

```sh
docker build -f deploy/mirror/Dockerfile -t yaji-mirror:local backend
docker run --rm -p 127.0.0.1:18090:8089 \
  -e YAJI_MIRROR_MODE=proxy \
  -e YAJI_MIRROR_ORIGIN=https://yaji.example.com \
  -v yaji-mirror-data:/var/lib/yaji-mirror \
  yaji-mirror:local
```

配置项见 [env.example](env.example)；生产秘密（`YAJI_MIRROR_ADMIN_TOKEN`）
必须由受控渠道注入，不得提交到版本库。

## 模式

| 模式 | 行为 |
|---|---|
| `proxy`（默认） | 按请求回源并在本地缓存；packument 30s revalidate，manifest/dist/files 60s；origin 不可达时已缓存公开对象在 `YAJI_MIRROR_STALE_MAX` 内以 `X-Yaji-Stale: 1` + `Warning: 110` 提供，未知包返回 502 `origin_unavailable`。 |
| `sync` | 按 `/api/registry/catalog` 的 `since/cursor` 增量同步；每轮重验已缓存 packument（不依赖 catalog tombstone），404/410 即清理；本地缓存可离线读。 |

两种模式只读：非 GET/HEAD 返回 `405 method_not_allowed` + `Allow`；
绝不转发访客 Cookie/Authorization，也不记录访客身份。

## 端点

`GET /healthz`、`GET /api/mirror/status`、`GET /api/registry/*`
（与源站同构的 `.well-known` / `catalog` / `packument` / `manifest` / `dist` / `files`），
以及 `POST /api/mirror/purge`（需 `Authorization: Bearer $YAJI_MIRROR_ADMIN_TOKEN`；
未配置 token 时该端点返回 404）。

```sh
# 立即清理某包（或某版本）的本地缓存，用于处置窗口内主动失效
curl -sS -X POST http://127.0.0.1:18090/api/mirror/purge \
  -H "Authorization: Bearer $YAJI_MIRROR_ADMIN_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"owner":"linjian","slug":"weekly-notes","version":"1.2.0"}'
```

## 运维要点

> **候选（2026-12-03）已实现撤销门禁：** 源站明确拒绝（packument 404/410、精确版 manifest 404/410、匿名字节 `403 download_disabled`）优先于缓存清理持久化；拒绝后不回退缓存/旧字节，重启后仍生效；恢复只认拒绝之后对该精确版本的权威允许结果。普通网关 403/5xx/超时仍按不可用处理，只有无已知拒绝时才按 `STALE_MAX` 离线续供；`sync` 离线模式仍不承诺严格撤销 SLA。发布时须核对镜像构建、缓存窗口与回源状态，不能只升级源站。

- 缓存目录为文件系统 + JSON 索引（原子写）；命名卷 `yaji-mirror` 持久化，
  删除卷会丢失缓存（不影响源站）。
- `sync` 模式启动时先做一轮有界同步（失败不阻断 HTTP 就绪，后台按
  `YAJI_MIRROR_SYNC_INTERVAL` 重试）；catalog 游标按页持久化，可断点续传。
- 镜像只回源 `YAJI_MIRROR_ORIGIN` 单一白名单；不跟随非白名单重定向；
  响应体大小受 `YAJI_MIRROR_MAX_BYTES` 限制。
- dist/files 逐字节校验 SHA-256；缓存损坏会删除条目并返回 502
  `mirror_integrity_error`，不会返回坏字节。
- 撤销判定持久化在缓存目录的 `distribution-decisions.json`（原子写）；文件损坏时镜像 fail-closed，不带未知撤销状态继续服务。拒绝按作品/字节/精确版本三级记录；`403 download_disabled` 停该作品所有已缓存版本字节但保留仍公开的 packument。
- 回源提交带清理代次与判定代次比较：较早的在途响应不能复活较新的拒绝；清理失败不解除拒绝。`sync` 每轮对上一轮可服务的版本用条件 manifest 复核，按版本记进度；部分成功不刷新全量窗口。恢复逐版确认，不因 packument 200 或 SHA 相同批量恢复。
