# 候选证据元数据（机器生成）

- 生成时间（UTC）：`2026-12-03T09:02:37Z`；阶段：`final`；传输：`tls`
- 证据根：`/Users/yangziwen/workspace/git/zivenyang/yaji/docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/clients-tls-final`
- Git HEAD：`f5fccd106fefd7a36384658eecf3f9a8dc84b42b`（`f5fccd1`，分支 `candidate/remote-mcp-20261203`）
- HEAD 提交：docs(verification): AR-2/AR-3/AR-5 gates pass; only AR-6 residual
- 工作树脏文件数：21；**产品树 clean：True**（backend/web/deploy/go.mod 等；产品 diff SHA-256 `空`）
- 非产品（scripts/docs/其它）脏文件（不改变运行时产品代码）：
  - `M` `scripts/agent-client-e2e/README.md`
  - `M` `scripts/agent-client-e2e/run-tls.sh`
  - `M` `scripts/agent-client-e2e/run.sh`
  - `M` `scripts/interruption-ar2.sh`
  - `M` `scripts/mcp-tls-proxy.sh`
  - `M` `scripts/mirror-live-verify.sh`
  - `??` `scripts/agent-client-e2e/record_candidate_metadata.py`
  - `??` `scripts/d3-final-fixture.sh`
  - `M` `docs/verification/agent-cc-codex-2026-12-03/CANDIDATE-VERIFICATION.md`
  - `M` `docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/interruption/README.md`
  - `M` `docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/tls/README.md`
  - `M` `docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/upgrade-restore/release-gate/README.md`
  - `??` `docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/clients-final/`
  - `??` `docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/interruption/20261203T-final-0852Z/`
  - `??` `docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/mirror-live-final/`
  - `??` `docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/review/`
  - `??` `docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/tls/final-f5fccd1/`
  - `??` `docs/verification/agent-cc-codex-2026-12-03/evidence-candidate/upgrade-restore/final-same-package/`
  - `??` `docs/verification/p1-remediation/integration-runs/candidate-final2-20261203082941/`
  - `??` `docs/verification/p4/20261203T084429Z-qa/`
  - `??` `docs/verification/p4/20261203T085254Z-qa/`

## 验收脚本（本次实际执行版本）
- `scripts/agent-client-e2e/run.sh`：SHA-256 `f936532269b6550bbf396f33a1c76c8ef916dcb89dcdb30f547a9977323c175b`（15236 字节）
- `scripts/agent-client-e2e/run-tls.sh`：SHA-256 `cc913155e2c014a840096e1430c0da10b04dafd512d74be343a2f62fb255c002`（34522 字节）
- `scripts/agent-client-e2e/prompt.md`：SHA-256 `680798cbe4e8e23d24b82112319fa957a804b5147793a80eb6592bde0a49a8d5`（8173 字节）
- `scripts/agent-client-e2e/oauth_login.py`：SHA-256 `51f30c9a187e36ccbd2186d4d484e1b67201d4f1fc030ac65d309b80967a9b51`（12557 字节）
- `scripts/agent-client-e2e/validate.py`：SHA-256 `fd78ec5951f2f6adaf81f44e24e8aa3e9033176f9fb20ca6e916aa776460313c`（24490 字节）
- `scripts/agent-client-e2e/sanitize.py`：SHA-256 `8766914b7b6aacf72f50f4454abba1495b8fc0aaf77fc8ee09fc8dca8e9a1786`（12974 字节）
- `scripts/agent-client-e2e/scan_secrets.py`：SHA-256 `84138b58957a0a863b0a4e50cbdcbee3a3870cb148e2eb18be950e04e9538d92`（3220 字节）
- `scripts/agent-client-e2e/record_candidate_metadata.py`：SHA-256 `dbc36abad7cb55c2a734cb6e1cd026d592b8bee6ce4d33d643d63d5420bac247`（20299 字节）
- `scripts/ga-lib.sh`：SHA-256 `f726ad3f2e3c2ee11874571a861996e0feef7681d7ad919ad0c52f32752ba38c`（39927 字节）
- `scripts/ga-isolated-stack.sh`：SHA-256 `0200ff08cba6cd351340ba541c28671191d5466fe8363845ecbba562d6c0cfd8`（4561 字节）
- `scripts/mcp-tls-proxy.sh`：SHA-256 `865d68f5e6df03be3d565a60ce334af389166f3b46b4bc211f0cb27941e1eba3`（65976 字节）

## 运行时构建（隔离栈）
- `postgres:16-alpine`：`sha256:c54a696c68013b2f8f42f479e00a2b6ad24c5ef10ee31cdfb8972cec3dad7eb7`；digest `postgres@sha256:f4610795587492cd4fb887c2dc3de301b813278bb6f616992061141b5f15ac36`
- `rustfs/rustfs:1.0.7`：`sha256:76e467ade73b068c8ff814d870c37e6e4d704c95f9b40e7edca4d0ef06d458c1`；digest `rustfs/rustfs@sha256:69bd3c4d8d79b74723bfd68c9fbd9085155d4d4b44a5a136d87502f3075cc68c`
- `nginx:alpine`：`sha256:ef9a6e2b45c23a9693064eb858517632288d5da63bcb9f86c7cef4983290f41e`；digest `nginx@sha256:785835ea65db4bba6f021acc0f3be91b0fef76a53fe41f8588c6698d2aed0606`
- `cc` yajid 二进制：SHA-256 `5d58f7466c8ba57e123522ebbf2b1b242d3192fcc647acfe1ca36386599b1632`，37278850 字节；栈内 compose images：`postgres:16-alpine`, `rustfs/rustfs:1.0.7`
  - `	build	vcs.revision=f5fccd106fefd7a36384658eecf3f9a8dc84b42b`
  - `	build	vcs.modified=true`
- `codex` yajid 二进制：SHA-256 `5d58f7466c8ba57e123522ebbf2b1b242d3192fcc647acfe1ca36386599b1632`，37278850 字节；栈内 compose images：`postgres:16-alpine`, `rustfs/rustfs:1.0.7`
  - `	build	vcs.revision=f5fccd106fefd7a36384658eecf3f9a8dc84b42b`
  - `	build	vcs.modified=true`

## 候选发行包
- archive：`dist/yaji-release-0.2.0-rc.20261203-arm64.tar.gz`（335007681 字节）
- archive SHA-256：`24f74415de23cdcba1f88ec4c278fead4e8b4288119315a3156e9239f2ac6917`；summary gitCommit=`f5fccd106fefd7a36384658eecf3f9a8dc84b42b`，gitDirty=`0`，version=`0.2.0-rc.20261203`
- 与当前 HEAD 一致：`true`

## 客户端结果

| 客户端 | 版本 | MCP 协议 | 结果 | 检查 | TLS 预检 | ingress 200 | 清理残留 |
|---|---|---|---|---|---|---|---|
| cc | 2.1.318 (Claude Code) | 2025-11-25 | **PASS** | 13/13 | PASS | 5 | 0 |
| codex | codex-cli 0.173.0 | 2025-06-18 | **PASS** | 13/13 | PASS | 5 | 0 |
- `cc` 清理残留：containers=0 networks=0 volumes=0（instance `yaji-p4-tls-3af8d50e`）
- `codex` 清理残留：containers=0 networks=0 volumes=0（instance `yaji-p4-tls-63f16aab`）

> 本文件由 `scripts/agent-client-e2e/record_candidate_metadata.py` 生成；只含 git/docker/go 本地事实与脱敏结果摘要。
