# P4 GA clean run 20261202T2210Z-clean

- 签字候选：**ae86304**（产品代码 1c9ca41；896faec→ae86304 仅 docs historical-data-remediation）；工作树源码 clean（证据/QA 脚本增量不计源码 dirty，见 CANDIDATE.txt）
- 运行环境：macOS arm64 10CPU、Go 1.27.4、Node 24.19.0、pnpm 10.12.4、Docker 29.9.3/Compose 5.7.1、Chrome 158.0.8127.107
- 镜像：app `sha256:696f1ebe26d9…`、frontend `sha256:c2836410b991…`（镜像无 revision label，已在 CANDIDATE.txt 记录实际 ID）
- 隔离：全部独立 yaji-p4-* project/一次性容器；结束零残留；未触碰 project yaji
- 归档：CANDIDATE.txt / MANIFEST.sha256（442 文件，shasum -c exit 0，无 .tmp/缺失）/ EVIDENCE-INDEX.md；原始 .log 76 个已允许入库

| gate | result | exit | counts | evidence |
|---|---|---|---|---|
| G01 make verify | PASS | 0 | gofmt/vet/build/-short/arch/Web | make-verify/ |
| G02/G03 contract+arch strict | PASS | 0 | 含于 G01 | make-verify/run.log |
| G04 integration（真 PG/RustFS） | PASS | 0 | 652 test PASS / 0 FAIL | integration/（规范：p1-remediation/integration-runs/clean-896faec/） |
| G05/G07/G08 fresh+smoke+P2/P3 | PASS | 0 | 49/49；smoke 53/0、p2 102/0、p3 179/0、mirror 40/0 | fresh-e2e/ |
| G06 docker-smoke | PASS | 0 | 8/8；40/0 + 完整 smoke 53/0 | docker-smoke/ |
| G09–G11 迁移 | PASS | 0 | data-ops drill 71/0；P2 drill 60/0 | migration-drill/migration/、p2-migration-drill/migration/ |
| G13 security + G14 deps | PASS | 0 | 102/102；govulncheck 0 可达、pnpm 0 | security/ |
| G15 capacity | PASS | 0 | 19/19；11 场景 SUMMARY pass=11 fail=0 | load/ |
| G19 browser | PASS | 0 | 484/484；58 截图；0 CSP/console | browser/ |
| P1-09 log redaction | PASS | 0 | 9/9（nginx/app/preview/oauth 合成标记 0 命中） | log-redaction/ |
| G20 文档/证据归档 | PASS | 0 | CANDIDATE clean + MANIFEST shasum -c 0 | CANDIDATE.txt/MANIFEST.sha256 |
| G12 备份→恢复 | PASS（代码/脚本） | 0 | 隔离 source 备份→新 project restore→verify-restore PASS（18 版本/71 对象，owner 200/匿名 404，bucket 私有）；历史 0015 数据缺口另列 BLOCKED | `remediation-data-20261202T131113Z/` |
| G16 正式发行 | PASS | 0 | 完整 Alpine 包 319MB（SHA 5457fe…）+ SBOM + 隔离 install/verify-install 15/0 | `remediation-1c9ca41/release-package/` |
| G17/G18 升级·失败回退 | PASS | 1（预期失败） | 故障注入 smoke 失败→自动回退旧镜像/env，rollback_ok=1、旧 Image ID、health 200、head16；旧 head15 备份恢复只读核对 PASS | `remediation-release-*/failure-injection/` |
| G21 代码/运维复评 | APPROVE | — | P0=0/P1=0；`docs/review/p4-remediation-review-7d972c4.md` | — |
| G22 数据/用户签署 | BLOCKED | — | 历史数据 22 缺/92 无制品/11 公开影响需数据所有者 A/B/C；用户/运维具名接受 | `docs/historical-data-remediation.md` |
