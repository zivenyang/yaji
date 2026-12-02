# 雅集事故处置 Runbook（P4 GA 初稿）

**原则：** 先止损（可用性/数据完整性）→ 保留证据（日志/操作 ID/时间线）→ 按最小变更恢复 → 复盘。任何迁移/恢复/清理前先备份；禁止把测试库/测试卷指向生产 `yaji` 项目。**不伪造 PASS：** 未验证的动作必须标注未验证。

## 0. 通用首查（5 分钟）

```bash
# 1) 实例与依赖健康（status!=ok 即异常；503=DB 不可用）
curl -fsS http://127.0.0.1:8088/healthz
# 2) 容器与日志（compose 栈）
docker compose ps
docker compose logs --tail=200 app
# 3) 最近失败作业/操作
curl -fsS -H "Cookie: yaji_session=$SESSION" -H "X-CSRF-Token: $CSRF" http://127.0.0.1:8088/api/admin/overview
# 4) 宿主资源
df -h; free -h 2>/dev/null || vm_stat
```

记录：故障开始 UTC 时间、`status`/`dependencies`、requestId/operationId 样本、最近一次成功备份路径、最近一次迁移版本（`/healthz.dependencies.migrations`）。

## 1. 数据库不可用（/healthz 503，`database.ok=false`）

1. 检查 PostgreSQL 容器/进程、连接数、磁盘；`pg_isready`、`docker compose logs postgres`。
2. 应用侧会快速失败并返回 500/503；**不要**在 DB 未恢复时重启应用迁移。
3. 恢复 DB；等待 `/healthz` 200 且 `migrations.applied==head`。
4. 如数据损坏：按 `docs/backup-restore.md` 恢复到**全新项目**，核对 migration head/P2/P3 数据/对象 SHA-256，再切流量。
5. 事后：确认无未提交的写操作/幂等记录异常；检查 `operations` 失败率与 `jobs` failed。

## 2. 对象存储不可用（S3 探针失败，`status=degraded`）

1. `/healthz` 仍 200；下载/发布/Registry 分发会失败。先公告“上传/下载/包分发不可用”。
2. 检查 RustFS 容器、卷空间、凭据是否被轮换、bucket 是否被删/改私有策略。
3. 恢复后验证：`GET /api/admin/registry` 的 `available=true`；抽样下载固定版本 dist 并核对 SHA-256。
4. 若 bucket 被误删：用备份恢复对象（`scripts/backup.sh` 的 RustFS 部分），再跑 GC/对账（data-ops）。

## 3. analytics worker 卡住/失败（`analytics.status=error|unknown`）

1. `/api/admin/overview.analytics.lastError` 与日志 `统计日聚合失败`；确认是否 advisory lock 竞争（单实例应无）。
2. 检查 `analytics_job_state` 的 `status/last_error/detail`；修复根因（DB 慢/索引/磁盘）后等待下一周期或手动跑 `yaji-analytics`（data-ops CLI）。
3. 清理任务失败不影响主业务；确认 `retention_job_state`（0016）状态与最近成功时间。
4. 若 `lastAggregatedDay` 落后 >2 天，按 data-ops 文档重跑并核对 lifetime baseline，避免重复入账。

## 4. 只读镜像不可用（`mirror.healthy=false`）

1. 主站不受影响；`GET /api/admin/mirror.lastError` 查看代理/镜像状态。
2. 检查 mirror 容器、`YAJI_MIRROR_ORIGIN` 连通性、缓存目录空间；proxy 模式回源失败会尝试 stale（24h 内）。
3. 恢复后 smoke：packument/manifest/dist 三件套 + `X-Yaji-Stale` 是否消失；必要时 purge 单包（`YAJI_MIRROR_ADMIN_TOKEN`，未配置 404）。

## 5. 秘密泄漏（session/OAuth/S3/DB/mirror token）

1. **立即轮换**：session secret（所有会话/CSRF 失效，全员重登）、OAuth token（禁用账号或撤销 family）、S3 凭据、DB 密码、mirror admin token。
2. session secret 轮换：更新 env → 重启应用；说明“全员重新登录”。审计近期异常登录/写操作（`/api/audit`）。
3. S3/DB 轮换顺序：先加新凭据并验证，再切应用，最后吊销旧凭据；备份回滚窗口内不要删旧凭据。
4. 若 secret 进入 Git/发行包：按 leak 流程清理历史 + 重新发布；不得只删当前文件。
5. 记录：泄漏时间、范围、轮换完成时间、需通知的账号。

## 6. 账号/令牌被盗用

1. 管理员禁用账号：`POST /api/admin/members/{userId}/disable` → 自动撤销全部会话/OAuth token；预览/下载票据随版本状态失效。
2. 检查 `sessions`/`oauth_tokens` 撤销状态与近期审计；必要时全局轮换 session secret（§5）。
3. 若涉及治理误操作：按审计回滚（恢复下架/隔离），不删除审计记录。

## 7. 滥用/暴力破解（429 激增）

1. 按 pattern 统计 429（`rate_limited`）：登录桶 60/min/IP、MCP 600/min、读 6000/min。
2. 确认 `YAJI_TRUSTED_PROXY_CIDRS` 正确，否则所有请求共用反代 IP 桶（`/healthz` 不会体现，需看日志 pattern/限流命中）。
3. 临时缓解：边缘封禁来源 IP/限速；不要直接把 `YAJI_RATE_LIMIT_*` 设 0 作为生产默认（会移除 abuse 边界）。
4. 检查是否伴随异常登录成功；按 §6 处置。

## 8. 迁移失败/升级回滚

1. 失败迁移单文件事务回滚，`schema_migrations` 不前进；应用启动失败会退出（不会带病运行）。
2. 保持旧镜像可回滚；执行 `docs/upgrade-rollback.md`（data-ops）：备份 → 迁移 dry-run → 应用 → 验证 `migrations.applied==head` → 失败回滚镜像 + 恢复备份（如需）。
3. 禁止手工改 `schema_migrations` 或重写已执行迁移（contracttest 校验和守卫会失败）。

## 9. 磁盘/容量

1. 检查 PostgreSQL 卷、RustFS 卷、镜像缓存、备份目录、容器日志。
2. 清理只允许 dry-run 先行（`make p1-gc EXECUTE=0`、analytics cleanup、data-ops 保留清理）；执行需显式 `-execute`。
3. 备份目录满会直接导致备份失败；优先扩容/轮转旧备份，不要删除唯一可用备份。
4. 容量边界/阈值见 `docs/capacity.md`（data-ops）。

## 10. 备份/恢复事故

1. 恢复目标**必须是全新 compose project + 独立卷/端口/库/桶**；禁止复用/覆盖生产 `yaji`。
2. 按 `docs/backup-restore.md`：恢复 → 校验 migration head/表行数/对象 SHA-256/私有权限 → 跑 smoke/关键链路 → 再切换。
3. 恢复后立即重设全部秘密引用（备份不含秘密），并确认 Cookie Secure/HTTPS origin 配置正确。

## 11. 沟通与复盘模板

- 时间线（UTC）：发现 / 止损 / 恢复 / 验证。
- 影响：不可用接口、数据完整性、受影响账号/作品范围。
- 证据：`/healthz` JSON、关键日志（脱敏）、operationId、备份路径、迁移版本。
- 根因与修复、回归测试/文档更新、残余风险与 owner。
