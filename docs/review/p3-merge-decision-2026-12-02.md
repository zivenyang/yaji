# P3 合入主分支决定（2026-12-02）

- **被评审候选：** `704a318`（运行时冻结 `5910f23`）。
- **独立评审结论：** REJECT；报告见 `docs/review/p3-independent-review-2026-12-02.md`。
- **整改候选：** `5c1884a`（证据提交 `73c3a12`）。
- **合入结果：** merge commit `1551c6d`（`main`）。
- **授权：** 用户明确准许合入主分支并清理特性分支；lead 执行，未 push 远端（本地 `main` 领先 `origin/main`）。

## 合入前自测门禁（候选 `5c1884a`）

- `make verify` exit 0。
- `YAJI_TEST_ISOLATION=1 make test-integration` exit 0（`p3-remediation2-final-20261202075214`，gitCommit=`5c1884a`）。
- `scripts/p3-e2e.sh` PASS 179/0/0（`remediation2-final-20261202T075358Z`，testedHead=`5c1884a`）。
- `make smoke` PASS 53/0；`docker-smoke.sh` PASS 40/0 + 完整 smoke 53/0。
- 真实 Chrome V1/V2 抽查见 `docs/verification/p3-remediation/`。

## 未关闭事项

独立评审理应在新 SHA 上重新签署；本轮合入基于用户授权与上述自测，不等于独立评审已 ACCEPT。A1 对 >30 天迟到事件的独立访客/下载者为近似增量、A6 仅覆盖最近 30 天、T1/T2 仍有断言强度缺口、V3/V4 未做全浏览器矩阵；这些边界记录在 `docs/verification/p3-remediation/README.md`。
