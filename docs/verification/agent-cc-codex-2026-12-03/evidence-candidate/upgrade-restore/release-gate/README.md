# AR-6 发布脚本 head 门禁与恢复切流门禁（候选补证）

- 时间：2026-12-03 14:0x–14:3x CST。
- 代码：候选工作区（`candidate/remote-mcp-20261203`，含未提交 AR-1/AR-6 修复）；**不是**最终发行包证据，最终必须用同 SHA 完整包重跑。
- 隔离资源：本目录测试只用了临时 compose project `yaji-relh`（旧 layout 包 + 旧镜像，head16）与已存在的 `yaji-p4-cand6` 隔离栈；结束后未触碰 `yaji-ga`。

## 1. 升级失败后旧镜像兼容门禁（`upgrade.sh`）

夹具：
- 旧包：`dist/yaji-release-0.1.0-oldtest-arm64`（layout-only，镜像为 GA head16 镜像 retag）。
- 旧栈：project=yaji-relh，安装后 DB head=16。
- 人为把候选 0017 SQL 应用到该 DB，并写入正确的 schema_migrations checksum，使实际 DB head=17（模拟“新版本已迁移、但随后启动/验收失败”）。
- 新包：`dist/yaji-release-0.2.0-gatetest-arm64`，app 镜像为候选 yajid（认识 head17），`verify-install.sh` 被人为改为 exit 1 以触发升级失败后的回退路径。

执行：`YAJI_UPGRADE_HEALTH_TIMEOUT=30 bash upgrade.sh --env ... --from-release-dir ... --project yaji-relh --skip-backup`

结果：`exit 1`。新 app 启动并健康、verify-install 失败后，脚本用旧镜像探测实际 head=17、旧包可读 head=16，**拒绝启动旧镜像**并提示用匹配旧包备份恢复到新实例；日志见 `upgrade-head-refusal.log`。门禁生效前该路径会直接 `docker compose up` 旧镜像。

## 2. 手工回滚门禁（`rollback.sh`）

在同一 DB（head=17）+ 旧包（head=16）上执行：
`bash rollback.sh --env ... --from-release-dir /tmp/relh/old --project yaji-relh --skip-smoke`

结果：`exit 1`，在切换 env/启动旧镜像前 fail-closed：
`数据库实际 head=17 高于旧包可读 head=16；旧镜像不兼容新库，禁止回滚。`
日志见 `rollback-head-refusal.log`。

## 3. 恢复后切流门禁（`restore-cutover.sh`）

在 head=17 的隔离栈 `yaji-p4-cand6` 上：
- `--execute` 对一个 public 测试作品执行 `work_private`：退出 0，撤销后 sessions/tokens/codes/download/preview/PUT grants 活动数均为 0，作品终态复核通过（`cutover-pass.log`）。
- 构造 `[有效 work_private, 不存在 workId]`：退出 2，事务整体回滚，有效作品仍保持 public；证明缺目标/无法对账时不切流（`cutover-fail.log`）。
- dry-run 不写库，缺 `--changes`、未知 kind、空变更集均拒绝。

## 结论/限制

- 以上只证明脚本门禁逻辑在本候选上生效，不能替代“同一候选提交构建的完整发行包 + 镜像 digest + 完整旧包”演练。
- 未覆盖：完整旧发行包（非 layout-only）拒绝路径、镜像 digest 绑定、审批撤销/角色降级恢复场景；这些仍为 AR-6 未关闭项。

## 4. 完整候选包升级成功 + 拒绝回滚（2026-12-03 14:30 CST）

- 同一候选工作树构建的完整包：`yaji-release-0.2.0-candtest-arm64`（含 images.tar.gz；`gitCommit=8a2ab98`，`gitDirty=1`，archiveSha256=`79bb68cb…`）。**dirty 包只用于流程演练，不是最终发行证据；最终必须从干净候选提交重建。**
- 夹具：全新旧栈 project `yaji-relh2`（旧 layout 包 head16 镜像）；预升级备份 `/tmp/relh/backup1`。
- `upgrade.sh`：退出 0，实际 head=17，运行镜像 `yaji-app:0.2.0-candtest`，verify-install 15 PASS/0 FAIL；日志 `full-package-upgrade-success.log`。
- 升级后 `rollback.sh` 到旧包：退出 1，head 门禁拒绝启动旧镜像；日志 `full-package-rollback-refusal.log`。
- 包摘要与镜像 ID 见 `test-package-summary.json`；仍缺：从干净候选提交重建、`upgrade.sh` 自带的完整旧包拒绝路径（当前用“同一旧包 + 人为推进 head”覆盖逻辑）、审批/角色恢复。

## 5. 结论

候选脚本门禁逻辑与完整包（dirty 测试构建）升级链路均可用；但 AR-6 的“最终发行包/镜像 digest 绑定”和审批/角色恢复场景仍未关闭，不能作为 GA 证据。
