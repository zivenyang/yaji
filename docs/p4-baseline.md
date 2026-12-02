# 雅集 P4 · 基线事实与预升级备份记录

**状态：** 2026-12-02 开工基线。**工作树：** `.agents/worktrees/p4-ga`，分支 `p4-ga`。**代码基线：** `main@6ebd651`（P1/P2/P3 已合并）；工作树起点 `a674d48` 仅比 `6ebd651` 多 `docs/publish-model-p4-handoff.md`，无代码差异。**不重写 0001–0015 迁移。**

## 1. 关键事实修正

| 项目 | 任务提示写法 | 实际事实 | P4 处理 |
|---|---|---|---|
| P3 迁移 head | 0014 | `0014_p3_analytics.sql` + `0015_p3_remediation.sql` | 迁移 head 冻结为 **0015**；P4 新迁移从 **0016** 起 |
| 空库迁移范围 | 0001→0014 | `0001`→`0015` | 空库验收跑 `0001`→head（含 0016+） |
| 迁移历史 | 不重写 0001–0014 | 也不得重写 0015 | 只新增 0016+；如未来要 squash，必须先由用户明确批准并单独立项 |

## 2. 当前运行栈（预升级快照）

采集时间：2026-12-02T08:24:58Z（UTC）。当前是**本地开发/验收栈**（project `yaji`），不是生产数据；仍按生产级流程先备份再升级。

| 项 | 值 |
|---|---|
| Compose project | `yaji` |
| 容器 | `yaji-app-1`（healthy）、`yaji-frontend-1`（healthy）、`yaji-postgres-1`（healthy）、`yaji-rustfs-1`、`yaji-mirror-1`、`yaji-gitea-1` |
| 后端镜像 | `yaji-app:local` = `sha256:df69a4695e26f078c85b0bb5c5a32f183c01c54d736ef95c1cab2dc043fd9096` |
| 前端镜像 | `yaji-frontend:local` = `sha256:50d7db4c67d3463885f296b433bfc2f24b6aedbc0d277169c79b5ab447655953` |
| 数据卷 | `yaji_yaji-postgres`、`yaji_yaji-rustfs`、`yaji_yaji-mirror`、`yaji_yaji-gitea` |
| 迁移记录 | 0001–0015 全部已应用 |
| 业务行数 | works=73、work_versions=102、users=35、issues=2、reports=22、notifications=2、audit=2581、blobs=274、analytics_events=4、work_stats_daily=32 |
| 健康检查 | `GET http://127.0.0.1:18080/healthz` 返回 200，`analytics.status=ok`、`lastAggregatedDay=2026-12-02` |

> 该表只记录非敏感计数；不包含账号、Cookie、token、对象 key 或个人数据。

## 3. 预升级备份（已完成）

**目录：** `~/yaji-backups/p4-preupgrade-20261202T082603Z`（Git 工作区之外，权限 700/600）。

| 文件 | 大小 | SHA-256 |
|---|---|---|
| `postgres.dump`（`pg_dump -Fc`） | 554K | `ab78dfc24783f81b83961da334a498675226540b14db92e10972370737063042` |
| `rustfs-data.tar.gz`（RustFS 数据卷文件级快照） | 847M | `94b16d74c6704e5e443cec9104d2e3ac6f687b01b43bf66a6392e527f278c882` |
| `metadata.json` | 681B | 见文件内摘要字段 |
| `README.txt` | 862B | 恢复/保密说明 |

- 备份时短暂停写：停止 `app/frontend` → `pg_dump` → 停止 `rustfs` → 快照卷 → 重启服务；恢复后前端健康、`/healthz` 200 已验证。
- **踩坑记录：** 仓库根 `.env` 没有 `YAJI_RELEASE_VERSION`，`backup.sh` 由版本变量推导出 `yaji-app:`（空 tag）导致首次失败；显式 `--app-image yaji-app:local` 后成功。P4 修复要求：脚本必须能在无版本变量时从 compose/容器解析镜像，或给出清晰错误与 `--app-image` 提示。
- **密钥不在备份中：** `YAJI_SESSION_SECRET`、DB/S3 密码、LDAP 绑定密码、CA 私钥、管理员密码由运维独立保管；恢复时重新注入。
- 备份包含私有数据，禁止提交 Git、放入发行包或公开传输。

## 4. 备份/恢复计划（P4 执行顺序）

1. **任何迁移/升级/清理/恢复前先备份**；备份后立即核对两个 SHA-256 与 `metadata.json`。
2. 空库/存量升级、迁移失败回滚、数据清理演练全部在**独立 compose project + 独立卷 + 独立库/桶 + 随机端口**执行；不得把测试库/测试卷指向 project `yaji`。
3. 恢复演练目标必须是全新 project（例如 `yaji-restore-<UTC>`）和空卷；`restore.sh` 现有拒绝逻辑保留并加强。
4. 恢复后核对：migration head、P2 表（issues/reports/notifications）、P3 表（work_stats_daily/版本/来源/基线/job state）、固定版本对象 SHA-256、私有作品匿名 404、预览/下载票据、全链路 smoke。
5. 升级现有栈顺序：备份 → 记录当前镜像 digest/migration head → 停写 → 迁移（dry-run 先行）→ 启动新镜像 → `/healthz` + smoke + 关键浏览器路径 → 观察错误率；失败回滚到旧镜像 + 备份，不依赖旧代码兼容路径。
6. RPO/RTO 由备份窗口与恢复演练实测填入 `docs/backup-restore.md`；P4 验收不得用「脚本退出 0」替代恢复后的业务核对。

## 5. P4 事实源与写入边界

- 契约事实源：`backend/internal/api/server.go`、`internal/policy`、`internal/registry`、`internal/mcp`、`internal/preview`、`internal/mirror`、`backend/migrations/`。
- 文档事实源：`docs/api-contract.md`、`registry-storage-mirror.md`、`web-layout.md`、`architecture/policy-kernel.md`、`implementation-readiness.md`。
- 写入边界按 Team task 的 `write_scopes` 执行；同一文件只有一个 owner；lead 拥有契约/GA 文档与最终提交。
- 证据：`docs/verification/p4/`（qa 总目录；data-ops 使用 `data-ops-<UTC>/` 子目录），历史 PASS/REJECT 不改写。
