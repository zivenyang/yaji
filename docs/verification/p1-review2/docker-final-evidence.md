# R-05 最终镜像验证证据（二轮整改复评）

- **日期：** 2026-12-01（Asia/Shanghai）
- **代码基线：** 生产代码内容 = 冻结提交 `80d03ac`；实际构建 HEAD=`ca28ed2`（`80d03ac..ca28ed2` 仅证据/文档提交，`git diff --stat 80d03ac..ca28ed2` 无生产代码差异）。
- **镜像：** `yaji-app:local 55b8fbae74ba`、`yaji-frontend:local 5f5a2751320d`（新构建，未复用 6093923/旧栈镜像）。
- **栈：** `COMPOSE_PROJECT_NAME=yaji-p1`、无 override、标准端口、**新卷**（`down -v` 后 `up -d --build`）。
- **原始日志（本机）：** `/tmp/r39-docker-evidence/`（`00-meta.log`、`02-up.log`、`03-ps.log`、`04-seed.log`、`05-db.log`、`06-session.json`、`07-n2-wrong-instance.log`、`08-full-docker-smoke.log`）。

## 1. 栈/数据

```text
yaji-p1-app-1        Up (healthy)  127.0.0.1:18088->8088/tcp, 127.0.0.1:18081->8089/tcp
yaji-p1-frontend-1   Up (healthy)  127.0.0.1:18080->80/tcp
yaji-p1-postgres-1   Up (healthy)  127.0.0.1:55432->5432/tcp
yaji-p1-rustfs-1     Up           127.0.0.1:59000->9000/tcp, 127.0.0.1:59001->9001/tcp

schema_migrations：1..11（含 0011_p1_legacy_migration_state.sql）
seed：用户新增 3 / 作品新增 16 / 版本新增 19（重复执行幂等）
works=16；versions=19；works.slug is_nullable=NO；versions_without_dist=0
session.instance = {id:"yaji-docker", mode:"intranet", publishReview:"auto", previewEnabled:true, registrationEnabled:true}
```

## 2. R-05 N2 负控：错实例 ID（零登录/零写）

```sh
YAJI_DOCKER_SMOKE_PROJECT=yaji-p1 \
YAJI_DOCKER_SMOKE_EXPECT_INSTANCE_ID=wrong-instance \
YAJI_SMOKE_BASE_URL=http://localhost:18080 YAJI_PREVIEW_BASE_URL=http://127.0.0.1:18081 \
YAJI_SMOKE_ALLOWED_ORIGINS=http://localhost:18080 YAJI_SMOKE_EXPECT_INSTANCE_ID=yaji-docker \
YAJI_SMOKE_FULL=1 bash scripts/docker-smoke.sh
```

结果：**exit 2**，`FAIL ISOLATION_INSTANCE_MISMATCH：project yaji-p1 实际实例 yaji-docker，期望 wrong-instance（R-05；未登录/未写）`；期间 app 日志 `POST /api/auth/login` 计数 **0**。日志：`/tmp/r39-docker-evidence/07-n2-wrong-instance.log`。

## 3. 正确配置：完整 docker-smoke（FULL=1）

```sh
YAJI_DOCKER_SMOKE_PROJECT=yaji-p1 \
YAJI_DOCKER_SMOKE_EXPECT_INSTANCE_ID=yaji-docker \
YAJI_SMOKE_BASE_URL=http://localhost:18080 YAJI_PREVIEW_BASE_URL=http://127.0.0.1:18081 \
YAJI_SMOKE_ALLOWED_ORIGINS=http://localhost:18080 YAJI_SMOKE_EXPECT_INSTANCE_ID=yaji-docker \
YAJI_SMOKE_FULL=1 YAJI_DEV_PASSWORD=yaji-dev-only bash scripts/docker-smoke.sh
```

结果：**exit 0**
- 容器栈外层：**PASS 36 / FAIL 0**（"容器栈验收通过：http://localhost:18080"）；
- 内层完整 `cmd/yaji-smoke`（HTTP+OAuth+MCP P1 全链路）：**PASS 52 / FAIL 0**；
- 原始日志：`/tmp/r39-docker-evidence/08-full-docker-smoke.log`；元信息汇总：`/tmp/r39-docker-evidence/00-meta.log`。

## 4. 结论

R-05 要求的“最终镜像重建 + 错实例负控零写 + 正确 FULL docker-smoke”已在冻结代码内容（`80d03ac`）的新镜像上完成；栈保持运行，未再重建。此文件仅记录验证证据，不含生产代码改动。
