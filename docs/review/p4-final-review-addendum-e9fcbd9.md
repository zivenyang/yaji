# 雅集 P4 GA · 最终独立评审签字 Addendum（`e9fcbd9`）

**评审人：** agent-6（独立只读 reviewer）
**时间：** 2026-12-02T17:25+08:00（UTC 09:25）
**Addendum SHA：** `e9fcbd95e23d0fe0a73fd19d9ae1248e447b6788`（父 `6d7bebf`；`docs(p4): reviewer P2 修订与签字 SHA/残余风险登记`）
**主签字 SHA：** `6d7bebf`（评审 `docs/review/p4-final-review-6d7bebf.md`，结论 APPROVE）
**产品代码 SHA：** `da865c6`（`e9fcbd9`/`6d7bebf` 相对其均无产品运行时代码变更）

## 结论：**APPROVE**（addendum）

- **P0 = 0，P1 = 0。** 主评审结论不变；`e9fcbd9` 为 **docs-only P2 修订**，不改变任何 GA 门禁的判定，不引入新的产品/迁移/脚本/部署变更。
- 已复核 lead 要求的 docs delta：签字 SHA 更正为 `6d7bebf`（产品代码 `da865c6`）、移除“未提交 QA 脚本”错误陈述、G16 的 `verify-install 10/0` 已明确标注“仅 /tmp 日志、未入库、不作为独立证据”、G21/G22 与签字表已按评审更新、残余风险三条仍为“lead（待用户确认）”，**reviewer 未代替用户签署**。
- 仍需用户在 G22 最终接受 §4 残余风险（尤其三条 `OPEN-ACCEPTED`）；在此之前不得宣称用户已接受。
- 已知未修正的 P2/P3（§5，非阻塞）：P4 证据 `run.log` 未入库与证据结构声明不一致、security 计数 100/99、docker-smoke `smokeFailLines=2` 伪影、`imageNote` 不准、final-run summary 残留“未提交”字样。均不影响门禁结果。

---

## 1. Docs delta 清单（已逐项复核）

| 文件 | 变更 | 复核结果 |
|---|---|---|
| `docs/ga-evidence.md` | 最终签字 SHA 改为 `6d7bebf`；声明产品代码 `da865c6`；删除“未提交 QA 脚本（请 lead 提交）”段与对应 P1 行 | **PASS**：`grep "未提交 QA 脚本\|最终代码 SHA"` → 无残留；引用 reviewer 文件与源码 SHA 正确 |
| `docs/ga-checklist.md` | 新增两份文档编号映射；G16 改为“最终 SHA 隔离 compose 部署 + docker-smoke 6/6；verify-install 10/0 仅 /tmp 日志、未入库、不作为独立证据”；浏览器视口 320×720→320×640；G21 PASS 指向 `docs/review/p4-final-review-6d7bebf.md`；G22 标 lead 签字、用户最终接受待确认；签字表填 lead/reviewer/安全运维接受人状态 | **PASS**：G16 不再把无归档证据的 `verify-install` 当独立证据；G21/G22 状态与评审一致；安全/运维接受人仍“待最终确认” |
| `docs/compatibility-policy.md` | 分页口径改为“通用 1–100/默认 20；发现流与用户作品列表默认 24/最大 50；Issue/通知/举报最大 100” | **PASS**：与 `docs/api-contract.md` §1/§3.1 及实现 `QueryInt(...,24,1,50)` 一致 |
| `docs/capacity.md` | 新增 §8 实测压测基线（环境、并发/请求数、11 场景 p50/p95/错误率/吞吐、未测项声明） | **PASS**：数字与 `20261202T090800Z-final/load/artifacts/metrics.json` 记录一致；明确“非生产容量承诺” |
| `docs/upgrade-rollback.md` | 改为“P4 迁移器拒绝未知更高版本；pre-P4 legacy 二进制无守卫、仅可依赖只增迁移做紧急回滚且必须 smoke 验证”；§4.1 措辞同步 | **PASS**：与实测回滚（P3 旧镜像在 head=16 启动、smoke 53/0）一致，不再声称旧二进制一定拒绝 |
| `docs/backup-restore.md` | 新增 P4 实测注意：`${applied}` unbound variable 系脚本 bug（`a8cf1db` 修复），自动核对失败应保留现场、修复后可只读重跑 | **PASS**：失败历史透明化，且与 `a8cf1db` 修复一致 |
| `docs/verification/p4/lead-integration-20261202T085019Z/restore/metadata.txt` | 新增 `autoVerifyNote=first automatic verify-restore failed ... fixed in a8cf1db, then manual verify-restore PASS` | **PASS**：与工作树 `restore.log`（自动核对崩溃）及 `verify-restore.log`（修复后 PASS）时序一致；未伪造数据 |

> 说明：`docs/ga-checklist.md` G16 仍提到“release-ops 本机 verify-install 10/0 仅有 /tmp 日志”，该句已明确**不作为独立证据**，G16 PASS 依据是最终 SHA 隔离 compose 部署 + docker-smoke 6/6（可归档证据）。若追求零歧义，可后续删除该半句或补归档输出（P3 建议，不阻塞）。

---

## 2. 产品代码未变声明（已核验）

| 核验 | 命令 | 退出码/结果 |
|---|---|---|
| 产品/部署/构建 diff 为空 | `git diff --stat 6d7bebf..e9fcbd9 -- backend web deploy docker-compose.yml Makefile` | exit 0，**输出为空** |
| 严格 quiet 校验 | `git diff --quiet 6d7bebf..e9fcbd9 -- backend web deploy docker-compose.yml Makefile` | **exit 0** |
| 非 docs 变更 | `git diff --name-only 6d7bebf..e9fcbd9 \| grep -vE '^docs/'` | **NONE** |
| 变更范围 | `git diff --name-status 6d7bebf..e9fcbd9` | 7 个文件全部 `docs/`（ga-evidence/ga-checklist/compatibility-policy/capacity/upgrade-rollback/backup-restore/restore metadata） |
| 迁移未改写 | `git diff --name-status 6d7bebf..e9fcbd9 -- backend/migrations/` | **空** |
| 0016 内容未变 | `git show HEAD:backend/migrations/0016_p4_retention.sql \| shasum -a 256` | `1e79b16b3927c73e2d80d88be52b920ba36e04abb763ccd5aded8bf9a8130ea7`（与 golden 一致） |

**产品运行时代码与 `da865c6`/`6d7bebf` 完全一致**，因此主评审在 `6d7bebf` 上执行的 `make verify`/架构/契约/依赖扫描等结果对 `e9fcbd9` 继续有效；`e9fcbd9` 不可能改变运行时行为、迁移或安全面。

---

## 3. 残余风险与接受人（提醒，reviewer 不代签）

`docs/ga-checklist.md` §4 复核（`e9fcbd9`）：

- **6 项 `OPEN` 仍“待签”**：单实例无 HA、票据 TTL、bot 过滤、RustFS 卷快照绑定、OIDC/真实 LDAP 未现场、浏览器矩阵不完全交叉。
- **3 项 `OPEN-ACCEPTED` 接受人仍为“lead（待用户确认）”**：
  1. 当前开发栈 22 个被 2 个私有历史测试作品引用的 blobs 行缺失（pre-P4 既有，不影响公开可分发版本；生产升级必须跑 `verify-storage`）；
  2. 完整 `images.tar.gz` 未在本机构建（发布构建机必须实跑并归档 SHA256SUMS）；
  3. 本机 app 验证镜像使用 user-env 运行时替代默认 alpine（发布构建机需用默认 runtime 重建并跑 docker-smoke）。
- 签字表：lead 记“APPROVE（残余风险提议接受，待用户最终确认）”；reviewer（agent-6）APPROVE；**安全/运维接受人仍“待最终确认”**。
- **要求：** 用户/项目负责人对上述 3 项 `OPEN-ACCEPTED`（及其余 OPEN 项）完成最终接受后，G22 才算闭环；在此之前 `docs/ga-checklist.md` 不得改称 GA ACCEPTED。

---

## 4. 复跑/核验命令与退出码（本次 addendum 评审）

```bash
cd /Users/yangziwen/workspace/git/zivenyang/yaji/.agents/worktrees/p4-ga

git diff --stat 6d7bebf..e9fcbd9 -- backend web deploy docker-compose.yml Makefile
# exit 0，输出为空

git diff --quiet 6d7bebf..e9fcbd9 -- backend web deploy docker-compose.yml Makefile
# exit 0

git diff --name-only 6d7bebf..e9fcbd9 | grep -vE '^docs/'    # → NONE
git diff --name-status 6d7bebf..e9fcbd9 -- backend/migrations/  # → 空
git show HEAD:backend/migrations/0016_p4_retention.sql | shasum -a 256
# 1e79b16b3927c73e2d80d88be52b920ba36e04abb763ccd5aded8bf9a8130ea7

grep -n "未提交 QA 脚本\|最终代码 SHA" docs/ga-evidence.md   # → 无残留
grep -nE "^\| G(16|21|22) " docs/ga-checklist.md             # → 见 §1
sed -n '/## 4. 残余风险登记/,/## 5. 签字/p' docs/ga-checklist.md
sed -n '/## 5. 签字/,$p' docs/ga-checklist.md

cd backend && YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture -count=1
# ARCH_EXIT=0 → ok
cd backend && go test ./internal/contracttest -count=1
# CONTRACT_EXIT=0 → ok
```

另：主评审在 `6d7bebf` 上已实际运行 `make verify` exit 0、govulncheck exit 0、`pnpm audit --prod` exit 0、`make p4-release-verify` exit 0、`release-verify` exit 0，并对证据/密钥/false-PASS 做了全量扫描（结果见 `docs/review/p4-final-review-6d7bebf.md` §3/§9）；因 `e9fcbd9` 产品代码 diff 为空，上述结果无需重跑即继续适用。

---

## 5. 已知未修正项（非阻塞，记录备查）

| 级别 | 项 | 现状/建议 |
|---|---|---|
| P2 | P4 证据 `run.log` 未入库（`.gitignore` `*.log`），与 `ga-evidence.md` 证据结构声明不一致 | 建议二选一：提交脱敏关键日志，或更新声明为“原始日志保留在验收主机、仓库只存 checks/result/metadata”；不影响已归档 checks/result/metadata |
| P3 | `security` checks.txt 100 PASS vs `result.txt` pass=99（cleanup 在 result 后写入） | 挪动清理检查或补汇总 |
| P3 | `docker-smoke/metadata.txt` `smokeFailLines=2` 为 grep 计数伪影 | 改用 `^FAIL`/结果计数 |
| P3 | `docker-smoke/metadata.txt` `imageNote` 写“bac6966..da865c6 无 backend/deploy 变更”不准确（a8cf1db 改过 Dockerfile） | 改为“运行时源码等价、Dockerfile 变更仅构建期” |
| P3 | `20261202T090800Z-final/summary.md` 顶部仍留“未提交：scripts/ga-docker-smoke.sh…”字样 | 更新为已提交（`6d7bebf`） |
| P3 | G16 仍保留“verify-install 10/0 仅 /tmp 日志”半句 | 已声明不作证据；如需零歧义可删除或补归档 |

---

## 6. 对 lead 的提交提醒

1. 请将以下 3 个评审文件一并提交（否则 G21 对 `p4-final-review-6d7bebf.md` 的引用悬空，addendum 亦无法自证）：
   - `docs/review/p4-final-review-6d7bebf.md`
   - `docs/review/p4-final-review-addendum-e9fcbd9.md`（本文件）
   - `docs/review/p4-independent-review-da865c6.md`（预审草案，可选保留作历史）
2. `e9fcbd9` 之上若仅有 docs/评审文件提交，reviewer 视为 docs-only delta，APPROVE 继续有效；若出现任何 `backend/web/deploy/docker-compose.yml/Makefile/scripts/` 变更，需重跑受影响门禁并重新签字。
3. G22 完成条件：用户/安全运维接受人签署 §4 残余风险（含 3 条 `OPEN-ACCEPTED`）后，将 checklist 状态置为 GA ACCEPTED。

---

## 7. 签字

| 角色 | 结论 | 主签字 SHA | Addendum SHA | 时间 |
|---|---|---|---|---|
| 独立 reviewer（agent-6） | **APPROVE**（P0=0/P1=0；P2/P3 已列） | `6d7bebf` | `e9fcbd9`（docs-only） | 2026-12-02T17:25+08:00 |

**APPROVE 边界：** 本 addendum 仅覆盖 `e9fcbd9` 相对 `6d7bebf` 的 docs-only delta；产品代码仍为 `da865c6`。残余风险的用户接受、G22 GA ACCEPTED 状态由 lead/用户完成，不属于 reviewer 代签范围。
