# P2 lead 侧最终门禁证据（2026-12-01）

**runtime 冻结 SHA：** `834ef75`。**证据提交：** QA `e7a4527` / 证据树 `abec3bb`；最终独立评审 HEAD `98e6011`（runtime 目录 diff 为空）。

| 门禁 | 命令 | 结果 | 原始日志 |
|---|---|---|---|
| make verify | `make verify` | PASS（gofmt/vet/build/Go 单测/Web typecheck+test+build） | `make-verify.log` |
| 隔离集成 | `YAJI_TEST_ISOLATION=1 bash scripts/test-integration.sh` | PASS：1106 PASS / 3 SKIP / 0 FAIL（required 31 全过）；runId=20261201125526-93678，metadata gitCommit=428cb77 | `docs/verification/p1-remediation/integration-runs/20261201125526-93678/` |
| 容器栈 smoke | `docker-smoke`（一次性 project `yaji-p2smoke`，镜像按 834ef75 重建） | PASS：容器断言 36/0 + 完整 yaji-smoke 52/0 | `docker-smoke.log` |
| 本地 smoke | `go run ./cmd/yaji-smoke`（隔离 allowlist，P2 开发库/桶） | PASS 52 / FAIL 0 | 注：容器栈 smoke 内已含同一 binary 52/0；本地 run 输出见最终答复 |
| 严格 e2e / 镜像 / 迁移 / 负控 | `scripts/p2-*.sh`（QA 隔离栈） | e2e 101/0/0、mirror 40/0/0、migration 57/0/0、negative 13/13；selfcheck 4/4、selfverify 11/11+10/10+9/9 | `docs/verification/p2/20261201T1535-{final,selfcheck,selfverify}/` |

**SKIP 豁免：** 集成测试 3 个 SKIP 均为 Mock LDAP 环境型用例（`TestMockLDAP*`，需要 `YAJI_TEST_LDAP_*` 外部服务，P2 范围外）；P2 业务用例 0 SKIP。旧 runId（1230/1245/1250/1300/1315/1420/1500 等）已删除，不复用。

**浏览器走查：** `docs/verification/p2-web/`（20 张截图，1440/390/320、明暗、中英；Runtime.exceptionThrown=0）。
