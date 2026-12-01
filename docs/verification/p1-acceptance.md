# 雅集 P1 验收记录（进行中）

**目标：** 按 `publish-model-redesign.md` v1.5 与 `publish-model-p1-plan.md` §6 记录 P1 全链路验收证据；只有本文标记 PASS 且附原始命令/证据文件的项目才算通过。**状态以最后一轮复跑为准，不沿用历史快照。**
**分支/worktree：** `p1-publish-model`（`.agents/worktrees/p1-publish-model`）。**开始：** 2026-12-01。

## 0. 验收环境

| 项 | 值 |
|---|---|
| Go / Node / pnpm | go1.27.1 / v24.19.0 / 10.12.4 |
| PostgreSQL | 127.0.0.1:55432（Docker `yaji-postgres-1`） |
| RustFS | 127.0.0.1:59000（Docker `yaji-rustfs-1`） |
| 应用 | 主站 8088 / 预览 8089（本地二进制或 Docker 栈 18080/18081） |
| 迁移 | 0001→0008（0008 sha256 `c071f6e…`，见 `docs/review/0008-migration-review.md`） |

## 1. 交接 §5 十一节点

| # | 节点 | 状态 | 证据/命令 |
|---|---|---|---|
| 1 | 发布：创建（不选类型）→分片上传多文档 ZIP→自动识别 doc/collection→LICENSE 自动发现→预发布/正式版→公开即时生效 | PARTIAL | lead 手工（实例 18090）：POST /api/works 只传 title → 201，`packageName=@linjian/zhou-bao-su-xie-e2e-yan-zheng`、`kind=null/kindStatus=pending`、private；multipart 上传（6MiB→2×5MiB 分片）create 201 → parts 200（X-Part-Sha256 校验）→complete 200，DB `uploads.status=uploaded`、总 sha256/大小一致；归档/治理见节点 3/4。自动识别 doc/collection+LICENSE 发现+发布公开依赖 task-17 版本管线接线，待 e2e 补证。 |
| 2 | 默认版本：v1.2.0 → v1.3.0-beta.1（@latest 仍 v1.2.0/@next=beta）→ v1.3.0（@latest 切换） | PEND | e2e + integration |
| 3 | 归档：详情 200+徽标；预览/下载/Fork/收藏可用；发版/编辑/评论 409；解档恢复 | PARTIAL | lead 手工（seed 库实例 18090，2026-12-01）：归档 weekly-notes → 200 `state=archived`；匿名详情仍 200 且 `archived=true`、默认版 v1.2.0；归档后 publish → 409 `work_archived`；unarchive → 200。归档后的预览/下载/Fork/收藏成功路径待 task-14/task-17 接线后 e2e 补证。 |
| 4 | 治理：总览/内容治理/申诉/隔离可用；默认无审批队列、manual 才显示；管理员直接下架→公开面 410/404、预览/下载/Fork 拒绝；owner 可见理由/申诉；恢复原状态；审计存在 | PARTIAL | lead 手工（实例 18090）：admin 直接下架 ridge → 200 `actionId`；匿名详情 410 `work_taken_down`、Registry 410、发现流移除（16→13 件，含 2 件下架/1 件私有）；owner moderation 200 含 category/reasonPublic/reasonInternal 摘要且 `canAppeal=true`；owner 提交申诉 201；admin appeals 200 含 packageName；restore 200 后详情/Registry 恢复 200；appeal decide accepted → `restored:true`；audit 含 work.takedown / work.restore / work.appeal / appeal.decide success。预览/下载/Fork 拒绝与 manual 实例待 e2e/负向测试补证。 |
| 5 | 收藏：收藏作品后发新版、撤回旧版、转私再公开，收藏仍在 | PEND | task-3 |
| 6 | 包标识：中文标题拼音 slug、重名后缀、`@owner/slug@1.0.0`、改名后旧 slug 308/redirectedTo、首次发布后改 slug 409 | PEND | task-16/task-17 |
| 7 | 类型/法务：多文档无主文件可发布；根 index.html=site；混合包=bundle；清单与 LICENSE 冲突手动优先、原始文件保留 | PEND | task-17 |
| 8 | Agent-only：MCP 上传→确定性 tarball→发布→公开→归档→收藏→统计；失败 nextSteps | PEND | task-15/task-18 |
| 9 | Web 人类入口：公开详情免登录预览；固定版/dist_sha256/协议/格式/验证/精选/归档/下架分开；分享锁固定版；社交可用 | PARTIAL | 样例数据 + mock API 浏览器走查 PASS：1440/390/320、light/dark、zh/en，38 张截图与 auto/manual 报告见 `docs/verification/p1-web-walkthrough/`；归档/仅预发布/无版本/410+申诉/文档集/bundle/协议冲突/Studio 无类型下拉/manual 审批/后台治理均覆盖，overflowX=0、无 console error；浏览器 ZIP→multipart 上传冒烟通过（96 Web 单测）。真实 API/真实 OAuth/MCP 入口待 task-14/task-15 后补跑。 |
| 10 | 存储/Registry：同一文件两次 tarball SHA-256 相同；公开 Registry 可拉 packument/manifest/dist；private/takedown 404/410；旧 `versions/<id>/...` 迁移后删除 | PARTIAL | `go test ./internal/dist` PASS（golden hash）。2026-12-01 lead 实测（seed 库 `yaji_seedtest` + 实例 18090）：`/api/registry/.well-known` 200；packument `distTags.latest=1.2.0,next=1.3.0-rc.1`、`defaultVersionId=v1.2.0`；manifest 200 且 `dist.sha256`/files 前缀规范；dist 200，字节 sha256 `ddfed5…` 与 DB `dist_sha256` 一致、`Content-Type: application/gzip`、ETag 304；private-notes 404、takedown-sample 410；catalog 200；files 200；Cache-Control 30s/300s 正确。旧对象迁移（task-13）与 beta-only/latest 的 `no_stable_version` 错误码仍待补。 |
| 11 | 回归：固定链接、`dist_sha256`、预览票据、Fork、转私/撤回后票据撤销 | PEND | task-3/task-18 |

状态：PASS / FAIL / PARTIAL / PEND（未实现接口）/ SKIP（有意不做，必须写原因）。

## 2. 质量门禁

| 门禁 | 状态 | 证据 |
|---|---|---|
| `make verify`（gofmt/vet/build/Go 单测/Web typecheck/test/build） | PASS | 2026-12-01 commit `f66ce62` 快照：`make verify` exit 0（gofmt/vet/build/Go 全部 internal 包测试通过；Web typecheck + node tests + vite build 通过，仅 >500kB chunk 提示）。最终交付前需在全部批次合入后重跑。 |
| `make test-integration`（真实 PG+RustFS） | PEND | 基线旧库可跑；P1 场景由 task-18 补 |
| `make smoke`（新契约 HTTP+MCP） | PEND | task-18 |
| `make docker-smoke` | PEND | task-18 |
| `scripts/p1-e2e.sh` 严格模式（HTTP+MCP 11 节点） | PEND | task-18；基线 24 PASS/36 PEND |
| 浏览器走查 1440/390/320、明暗、中英 | PARTIAL | 样例数据/mock API 走查 PASS（见节点 9 证据）；真实 API 实例走查待 task-14 完成后补跑。 |
| 迁移演练：空库/开发夹具/旧对象清理/备份恢复 | PARTIAL | 0008 空库+幂等+回填约束已 PASS；0009/旧对象/备份恢复待 task-13 |

## 3. 已知风险与 P1 例外（必须随最终交付说明）

1. 设计 §3.3.4 要求默认放行前举报/通知同批；P1 沿用旧 `feedback.kind=report` 队列 + 下架/申诉兜底，Issues/举报/通知 P2 同批替换——验收时按此差异标注，不冒充已满足。
2. P1 不实现异步恶意扫描器；只交付 `quarantined` 状态、隔离/恢复 API、队列计数与模拟命中路径（D-06）。
3. `YAJI_ADMIN_TAKEDOWN_APPROVAL` 双人审批留 P2；P1 管理员直接处置（D-02）。
4. 治理/申诉记录随作品/用户删除 cascade（设计 §4.6 原样）；`audit` 以 target_id 留痕，P2 再评估保留策略（D-03）。
5. Vue/React 专用 SPA 预览后置；P1 只验证单 HTML 与简单相对路径静态站，复杂 SPA 标「后续支持」并提供下载（不伪造可运行预览）。
6. 镜像 proxy/sync 在 P2；P1 只做只读 Registry。
