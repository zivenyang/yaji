# release-ops 复评整改证据（P1-01/P1-02 verify-install/P1-06/P1-07 + nginx 日志）

候选：工作树（未 commit，dirty）；环境 macOS arm64 / Docker 29.9.3 / Compose v5.7.1。
隔离 project：`yaji-p4fix-fresh-*`、`yaji-p4fix-upg-*`（随机端口/独立卷，结束后 `down -v`，未触碰 project yaji）。
测试镜像：复用 review 的候选 `yaji-app/frontend:independent-natead-p4`（revision e04a594）与基线 `independent-natead-baseline`（a674d48）；另构建 `yaji-frontend:p4-redactfix` 供 QA 测 nginx 日志（仅测试）。

## 结果（命令 + 退出码）
| 项 | 命令摘要 | 退出码 | 证据 |
|---|---|---|---|
| 静态门禁 | `make p4-release-verify` | 0（本轮改动前；最终见报告） | — |
| layout-only 包构建 + 自校验 | `release-build.sh --version 0.2.0-p4fix --skip-build --layout-only` | 0（非正式包） | build-layout5.log |
| install 预检 | `install.sh --check`（5 列清单/渲染校验/镜像绑定） | 0 | fresh-install-check.log |
| **同 tag 不同 ID** | 覆盖 `yaji-app:0.2.0-p4fix` 后 install --check | **1（拒绝）** | neg-same-tag-id.log |
| **overlay 替换镜像/劫持卷** | `--overlay` 改 app image / postgres bind | **1/1（拒绝）** | neg-overlay-image.log / neg-overlay-vol.log |
| **损坏介质** | 篡改 README 后 install --check | **1（SHA256SUMS 拒绝）** | neg-corrupt.log |
| 全新隔离安装 | `install.sh --allow-preloaded-images` | 0（4 容器 healthy + runtime image binding PASS） | fresh-install.log |
| verify-install 严格 smoke | `verify-install.sh` | 0（PASS 15/0） | fresh-verify.log |
| **停 S3 负控** | stop rustfs → 真实 API **200/degraded** → verify-install | **1（degraded 不得 PASS）** | verify-degraded-s3.log / degraded-health.json |
| **worker error 负控** | `analytics_job_state.status=error` → verify-install | **1（analytics=0(error)）** | verify-worker-error.log |
| verify-install 自测负控 | `--self-test`（degraded/malformed/503/缺依赖/instance 不匹配） | 0（PASS 12/0，负控全部 FAIL） | verify-install-self-test.log |
| **旧格式升级** | 4 列 manifest + 无 verify-install 的基线包 → `upgrade.sh` | **0**：备份锚点=实际运行 `yaji-app:0.1.0-oldbase`/实际卷，head 15→16，严格 smoke PASS 15/0，运行 Image ID 绑定 PASS | upgrade-run2.log / upgrade-final.log |
| **回滚** | `rollback.sh --from-release-dir` 旧包 | **0**：切回旧镜像，Image ID 绑定旧清单 PASS，legacy smoke 通过，healthz 200/ok | rollback-final.log / health-after-rollback-final.json |
| 备份锚点/证据 | `/tmp/yaji-p4fix-backups/pre-upgrade-final/upgrade-evidence/` | metadata project/appImage=old/head=15 | summary.txt/anchors.txt/backup.txt/migrate-*.json |
| nginx 日志白名单代码 | `nginx -t` + 临时 nginx 容器（QA 另跑 ga-log-redaction） | `nginx -t` 0 | （QA 复跑） |

## 未完成 / BLOCKED（未写 PASS）
1. **完整默认 Alpine `images.tar.gz` 正式包：BLOCKED**。本轮只跑 `--skip-build --layout-only`（VERSION.build_mode=layout-only，不含 images.tar.gz，不是正式包）；未做默认 runtime 构建/镜像库断网 load。
2. **隔离 TLS PostgreSQL public smoke：BLOCKED**（时间盒）。复现：用 `deploy/release/docker-compose.yml` + override 给 postgres `ssl=on`/cert、给 app `YAJI_DATABASE_URL=...sslmode=verify-full&sslrootcert=/etc/yaji/db-ca.pem` + 只读挂载 CA、public mTLS origin/Secure Cookie，再跑 `verify-install.sh`（ready 必须 200+status=ok）。
3. **升级失败自动回滚负控：未执行**（自动回滚代码路径存在：新镜像健康/绑定/smoke 失败→restore env→旧 compose up→健康+镜像绑定+legacy smoke→exit 1；需破镜像包演练）。
4. **manual 审批运行时行为测试：未执行**（模板/compose 已透传 `YAJI_PUBLISH_REVIEW=manual`，静态渲染已验证；端到端首次公开未发生需 QA/产品用例）。
5. **镜像状态正常正向**：`YAJI_MIRROR_STATUS_URL` 已透传且 configured=true 已验证（unhealthy/不可达均 degraded→verify FAIL）；但 host.docker.internal 在容器内不可达，healthy 正向未取得，需同 compose 网络状态服务复测。
6. 浏览器 console/CSP、完整镜像 SBOM/标签最终候选、docker-smoke 仍由 QA 最终 SHA 执行。

## 追加：P1-01 失败自动回退故障注入（2026-12-02T22:07Z）
见 `failure-injection/README.md`：注入 verify-install 受控失败后，`upgrade.sh` exit 1（预期）并自动回退旧镜像/env，`rollback_ok=1`、旧 Image ID 绑定 PASS、healthz 200/ok；head15 v2 备份成功恢复到新 project 只读核对 head=15/表计数一致（首次 restore 因旧 compose rustfs 无 healthcheck 失败，overlay 注入 healthcheck 后通过，均已留证）。
