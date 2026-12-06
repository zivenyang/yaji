# P0 作品/版本解耦 · Docker/RustFS 验收记录

**日期：** 2026-12-06  
**实例：** 隔离 compose project `yaji-p0`，实例 ID `yaji-p0`  
**Web：** http://localhost:28080 · **预览：** http://127.0.0.1:28081  
**隔离资源：** PostgreSQL 16 `127.0.0.1:65432`、RustFS `127.0.0.1:39000`  
**镜像：** 本次构建的 `yaji-app:local`、`yaji-frontend:local`

## 1. 真实 DB/RustFS 集成测试

```sh
YAJI_TEST_ISOLATION=1 bash scripts/test-integration.sh
```

- 结果：**PASS**（`go test ./... -count=1 -p 1`，隔离 PostgreSQL + RustFS + 专属 bucket，结束后销毁）
- 证据：`docs/verification/p1-remediation/integration-runs/p0-20261206T022718Z/`
- 最近一次耗时：约 **144s**（日志首末时间戳 02:27:26 → 02:29:50 UTC）
- 覆盖：迁移 0001→0021（含草稿触发器）、HTTP/MCP、上传/确定性 tarball、Registry、治理、统计、Issue/举报/通知。

## 2. 容器 smoke

```sh
YAJI_DOCKER_SMOKE_PROJECT=yaji-p0 \
YAJI_DOCKER_SMOKE_EXPECT_INSTANCE_ID=yaji-p0 \
YAJI_SMOKE_BASE_URL=http://localhost:28080 \
YAJI_PREVIEW_BASE_URL=http://127.0.0.1:28081 \
YAJI_SMOKE_ALLOWED_ORIGINS=http://localhost:28080 \
YAJI_SMOKE_EXPECT_INSTANCE_ID=yaji-p0 \
bash scripts/docker-smoke.sh
```

- 结果：**PASS 40 / FAIL 0**；完整 `yaji-smoke` **PASS 53 / FAIL 0**
- 日志：[`docker-smoke.log`](docker-smoke.log)
- 耗时（含完整 smoke）：**7.32s**（`/usr/bin/time -p`）
- 覆盖：前端静态/SPA、登录/seed、固定版本/包解析、tarball/预览票据、Registry、MCP 代理、OAuth/MCP 全链路、归档/下架/申诉/隔离、统计与治理。

## 3. P1 strict e2e

```sh
YAJI_BASE_URL=http://localhost:28080 \
YAJI_PREVIEW_BASE_URL=http://127.0.0.1:28081 \
YAJI_E2E_ALLOWED_ORIGINS=http://localhost:28080 \
YAJI_E2E_EXPECT_INSTANCE_ID=yaji-p0 \
YAJI_E2E_STRICT=1 \
YAJI_E2E_OUT=docs/verification/p1-e2e/<run-id> \
bash scripts/p1-e2e.sh
```

- 结果：**PASS 65 / FAIL 0 / PEND 0 / SKIP 2**（严格模式允许的 SKIP：N09.5 Issues/视觉走查、N10.5 旧对象物理审计）
- 证据：`docs/verification/p1-e2e/p0-e2e-20261206T023132Z/`；UI 优化后复跑：`docs/verification/p1-e2e/p0-e2e-ui-20261206T031504Z/`
- 耗时：**17.76s**；UI 优化后复跑 **14.02s**（`/usr/bin/time -p`）
- 覆盖：Agent OAuth/MCP 创建→上传→tarball→发布→公开→归档→收藏→统计，HTTP 固定版本/预览/Fork/票据撤销，Registry。

## 4. 本次验收暴露并修复的问题

1. **未声明协议被误判为必须确认**：新版本 `license_confirmation_required` 对 `unspecified` 也置 true，导致既有公开流程 409。已按设计「未声明不阻断」修正，只有冲突/具体低置信协议才要求确认。
2. **测试 harness 的 OAuth resource 绑定**：`yaji-smoke` 与 `p1-e2e` 只申请 MCP resource token，却用同一 token 调实例 API 上传；已分别申请 `/mcp` 与实例 API 两个 Bearer，并在确认端点接受幂等 200。
3. **tools/list scope 过滤后的旧期望**：owner token 不应看到 admin 工具；已从 harness 的 owner 期望中移除 admin 工具，管理员 token 单独验证。
4. **容器 app 误用宿主机 DB URL**：隔离栈显式使用 `postgres:5432` 内部地址，避免 `.env` 中的 `127.0.0.1:55432` 覆盖。

## 5. 环境清理

```sh
docker compose -p yaji-p0 --profile stack down
# 如需删除验收数据卷：加 -v（不可恢复）
```

> `yaji-ga` 旧栈未改动；本次只新增隔离 project `yaji-p0`。
