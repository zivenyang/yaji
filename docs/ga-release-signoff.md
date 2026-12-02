# 雅集 GA 发布签字（2026-12-02）

**决定：** **GA ACCEPTED。** 用户/项目负责人于 2026-12-02 明确同意发布 GA；采用**全新环境**，不检索、不迁移 pre-GA 历史数据。

## 发布基线

| 项 | 值 |
|---|---|
| GA 代码 SHA | `main@9ee2f24`（P4 合并） |
| 产品运行时代码 | `1c9ca41`（P4 最终复评口径） |
| P4 主签字 SHA | `7d972c4`（clean 证据 `ae86304`） |
| 迁移 head | `0016_p4_retention.sql` |
| 发布形态 | 全新 compose 项目 `yaji-ga`，不导入 pre-GA 数据 |
| 地址 | Web/API http://localhost:18080；预览 http://127.0.0.1:18081；镜像 http://127.0.0.1:18090 |
| 数据 | 新 PostgreSQL/RustFS 卷；旧 `yaji` 开发卷不参与 GA |
| 验证 | 全新栈 seed 后 `docker-smoke` **40/0** + 完整 `yaji-smoke` **53/0** |

## 历史数据决定

- 用户确认：**没有 pre-GA 历史数据需要检索/迁移；全部为全新环境。**
- 因此不执行 0015 历史备份的数据修复/重传，不把 22 缺 blob/92 无制品的历史 dev 缺口带入 GA。
- 旧 `yaji` 项目停止但保留开发卷；GA 使用独立 `yaji-ga` 项目，不复用旧库/桶。
- `verify-storage` 的历史 FAIL 不再是 GA 阻断；全新环境以空库→0016 + seed 后验证为准。

## 残余风险接受

用户/项目负责人接受 `docs/ga-checklist.md` §4 的 6 项 OPEN：

1. 单实例无 HA/多区域
2. 预览/下载票据 TTL 窗口
3. 统计 bot 过滤尽力而为
4. RustFS 卷快照绑定 Docker
5. OIDC/真实 LDAP/外部审批未现场验收
6. 浏览器矩阵未完全交叉

GA 不承诺多区域/HA/生产级性能上限；运维按 `docs/capacity.md`、`docs/backup-restore.md`、`docs/upgrade-rollback.md` 执行。

## 签字

| 角色 | 结论 | 依据 |
|---|---|---|
| lead（P4 总负责人） | GA ACCEPTED | `9ee2f24`；P4 checkpoint/G22 |
| 独立 reviewer（Codex/agent-6） | APPROVE（代码/运维 P0=0/P1=0；G22 数据项由用户决定） | `docs/review/p4-remediation-review-7d972c4.md` |
| 用户/项目负责人 | **GA ACCEPTED；全新环境；接受残余风险** | 2026-12-02 本轮确认 |
| 安全/运维接受人 | **ACCEPTED** | 随用户 GA 决定 |

## 重新部署/重启命令

当前 GA 项目为 `yaji-ga`。由于仓库 `.env` 同时服务本地 dev，容器重启/重建时必须显式覆盖容器内 DB 地址，不能使用 dev 的宿主机 URL：

```bash
cd /Users/yangziwen/workspace/git/zivenyang/yaji
YAJI_DATABASE_URL='postgres://yaji:yaji-dev-only@postgres:5432/yaji?sslmode=disable' \
YAJI_INSTANCE_ID=yaji-ga \
docker compose -p yaji-ga --profile stack --profile mirror up -d
COMPOSE_PROJECT_NAME=yaji-ga bash scripts/docker-wait.sh
```

发布后验证：

```bash
YAJI_SMOKE_BASE_URL=http://localhost:18080 \
YAJI_PREVIEW_BASE_URL=http://127.0.0.1:18081 \
YAJI_SMOKE_ALLOWED_ORIGINS=http://localhost:18080 \
YAJI_SMOKE_EXPECT_INSTANCE_ID=yaji-ga \
YAJI_DOCKER_SMOKE_PROJECT=yaji-ga \
YAJI_DOCKER_SMOKE_EXPECT_INSTANCE_ID=yaji-ga \
YAJI_SMOKE_FULL=1 bash scripts/docker-smoke.sh
```

> `.env` 中的 `YAJI_DATABASE_URL`/`YAJI_S3_ENDPOINT`/`YAJI_PUBLIC_ORIGIN` 是本地 dev 值；生产/容器发布应使用发行包的 `yaji.env` 或上述显式覆盖，避免把宿主地址带进容器。

## 证据

- `docs/ga-checklist.md` G22
- `docs/ga-evidence.md` clean 批次
- `docs/review/p4-remediation-review-7d972c4.md`
- 本次全新环境：`docs/verification/ga-20261202-local/`（project/instance/端口/head/结果）、`docker compose -p yaji-ga ps`、`curl http://localhost:18080/healthz`、`/tmp/yaji-ga-smoke.log`
