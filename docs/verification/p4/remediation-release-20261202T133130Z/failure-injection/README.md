# P1-01 升级失败自动回退（故障注入）证据

时间：2026-12-02T22:07Z 左右；隔离 project：`yaji-p4fix-fi-*`（旧栈）、`yaji-p4fix-rb-*`（恢复只读核对）；未触碰 project yaji。

## 故障注入方法
- 复制候选布局包 `yaji-release-0.2.0-p4fix` 为 `dist/yaji-release-0.2.1-smokefail-arm64`；
- 在 `verify-install.sh` 顶部注入受控失败（`FAIL INJECTED_SMOKE_FAILURE` + `exit 1`），见 `fault-verify-install.sh`；
- VERSION 版本改为 `0.2.1-smokefail`，manifest app/frontend 重新 tag（image ID 与候选一致），**重算 SHA256SUMS**；
- 旧包仍为基线 4 列 manifest、无 verify-install.sh；旧镜像 `yaji-app:0.1.0-oldbase`（ID `sha256:84d20fd17da5…`）、`yaji-frontend:0.1.0-oldbase`（`sha256:1d0ab359e6af…`），旧栈启动 DB head=15。
- 命令：`upgrade.sh --env <old env> --from-release-dir dist/yaji-release-0.1.0-oldbase-arm64 --backup-dir /tmp/yaji-p4fix-fi-backups/pre-upgrade-smokefail`

## 结果
- 迁移预检通过（head=16/appliedHead=15/pending=1）；
- 新栈启动+健康+运行 Image ID 绑定通过后，严格 smoke 被注入失败 → upgrade 自动回退；
- **upgrade exit 1（预期）**；`upgrade-evidence/rollback.txt`：`rollback_reason=verify-install 严格 smoke 失败`、`rollback_ok=1`；
- 回退后：env 版本 `0.1.0-oldbase`；运行 app Image ID `sha256:84d20fd17da5…`、frontend `sha256:1d0ab359e6af…`（与旧清单一致）；`/healthz` HTTP 200/status=ok；
- DB head 保持 16（0016 只增已应用；旧镜像可运行在新增 schema 上；数据层回滚需用 head15 v2 备份恢复到新项目，见下）。
- 日志：`yaji-p4fix-fi-upgrade.log`（含 INJECTED/回退/rollback_ok 行）、`yaji-p4fix-fi-health.json`。

## head15 v2 备份 + 旧镜像新 project 只读核对
- 备份由 upgrade 在旧栈 head15 时生成：`metadata.json` 记录 `migrationHead=0015/appliedCount=15`、`tableCounts` 全 0（空样本库）。
- 首次 `restore.sh` 到新 project 失败：旧 baseline compose 的 rustfs **没有 healthcheck**，restore.sh 等待 rustfs 健康超时并清理（`yaji-p4fix-fi-restore.log`，如实保留）。
- 用 **overlay 注入 rustfs `/health` healthcheck** 后重跑成功：`restore.sh --skip-verify` exit 0；只读核对 `restored_head=15`、`/healthz` 200、tableCounts 与 metadata 一致（恢复库为空样本）；按要求未使用 P4 verify-storage。证据 `yaji-p4fix-fi-restore2.log`、`restore-readonly-check.txt`、`yaji-p4fix-rb-overlay.yml`。
