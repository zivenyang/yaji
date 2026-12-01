# p1-arch 最终镜像验证证据（架构收敛 / 旧协议清理）

- **日期：** 2026-12-01（Asia/Shanghai）
- **代码基线：** 生产代码内容 = 冻结 `88eaa2d`；实际构建 HEAD = `052ee3b`（`88eaa2d..052ee3b` 仅 report dismiss 注释/旧路由清单文档修正，生产代码无差异）。
- **镜像：** `yaji-app:local c0479316a570`、`yaji-frontend:local e14ea3fb9fcc`（新构建）。
- **栈：** `COMPOSE_PROJECT_NAME=yaji-p1`、无 override、标准端口、`down -v` 后 `up -d --build` 新卷。
- **原始日志：** `/tmp/arch-docker-evidence/`（`00-meta.log`、`02-up.log`、`03-n2-wrong-instance.log`、`04-full-docker-smoke.log` 等）。

## 1. 栈/数据

```text
yaji-p1-app-1        Up (healthy)  127.0.0.1:18088->8088/tcp, 127.0.0.1:18081->8089/tcp
yaji-p1-frontend-1   Up (healthy)  127.0.0.1:18080->80/tcp
yaji-p1-postgres-1   Up (healthy)  127.0.0.1:55432->5432/tcp
yaji-p1-rustfs-1     Up           127.0.0.1:59000->9000/tcp, 127.0.0.1:59001->9001/tcp

schema_migrations: 1..12（含 0012_p1_drop_quality_feedback.sql）
seed: 用户新增 3 / 作品新增 16 / 版本新增 19
works=16；versions=19；feedback kind='quality'=0；kind='report'=1；works.slug is_nullable=NO
session.instance = {id:"yaji-docker", mode:"intranet", publishReview:"auto", previewEnabled:true, registrationEnabled:true}
```

## 2. R-05 N2 错实例负控（零登录/零写）

```sh
YAJI_DOCKER_SMOKE_PROJECT=yaji-p1 YAJI_DOCKER_SMOKE_EXPECT_INSTANCE_ID=wrong-instance \
YAJI_SMOKE_BASE_URL=http://localhost:18080 YAJI_PREVIEW_BASE_URL=http://127.0.0.1:18081 \
YAJI_SMOKE_ALLOWED_ORIGINS=http://localhost:18080 YAJI_SMOKE_EXPECT_INSTANCE_ID=yaji-docker \
YAJI_SMOKE_FULL=1 bash scripts/docker-smoke.sh
```

结果：**exit 2**，`FAIL ISOLATION_INSTANCE_MISMATCH：project yaji-p1 实际实例 yaji-docker，期望 wrong-instance（R-05；未登录/未写）`；期间 app 日志 `POST /api/auth/login`=**0**。日志 `03-n2-wrong-instance.log`。

## 3. 正确 FULL=1 docker-smoke

同一命令将 `YAJI_DOCKER_SMOKE_EXPECT_INSTANCE_ID` 改为 `yaji-docker` → **exit 0**
- 外层容器栈验收：**PASS 36 / FAIL 0**（「容器栈验收通过：http://localhost:18080」）；
- 内层 `cmd/yaji-smoke`（HTTP+OAuth+MCP P1 全链路，tools=62、旧工具名不存在）：**PASS 52 / FAIL 0**；
- 旧 by-id 路由探针：`GET /api/transfers/downloads/by-id/dtk_missing` = **404**（旧协议不再兼容）。
- 原始日志：`/tmp/arch-docker-evidence/04-full-docker-smoke.log`；元信息：`00-meta.log`。

## 4. 结论

架构收敛（policy 单内核）与旧协议/旧工具清理后的最终镜像已在 `88eaa2d`（HEAD `052ee3b` 仅文档）上完成：迁移 1..12、quality 数据清零/report 保留、N2 错实例零写、FULL docker-smoke 36/0+52/0。栈保持运行，未再重建；本文件仅证据，无生产代码改动。
