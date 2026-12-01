# task-49 复评：Web 旧架构清理（p1-arch）

**评审人：** agent-1（reviewer，只读评审）
**日期：** 2026-12-01
**基线：** p1-arch（HEAD `587732c` + task-49 未提交 Web 改动）
**范围：** 仅 task-49 Web 旧架构清理；不构成 P1 架构整体终签。

## 结论：task-49 PASS

| 要求 | 结论 | 独立证据 |
|---|---|---|
| Studio quality tab / QualityTodoCard / 待我处理统计 / quality 文案删除 | **PASS** | `grep -RIn "quality" web/src/features web/src/lib/api.ts web/src/lib/domain.ts web/src/lib/sample-data.ts` 仅剩 admin overview 的正常说明文案 “No aggregate quality score”，无 quality tab/card/请求/旧流程；Studio 统计只保留全部/公开/私有；`quality` i18n keys 已移除。 |
| `meFeedbackTodo`/`meFeedback`/`trackFeedback`/`resolveFeedback`/`dismissFeedback`/`ResolveFeedbackInput` 删除 | **PASS** | `api.ts` 仅保留 `myReports`（report-only `/api/me/feedback` 过滤）与 `dismissReport`（report 处置）、`adminReports`；旧方法/类型 grep=0。 |
| 举报入口保留 | **PASS** | work detail 更多操作 → “Report this version”；Studio Submitted 为 report-only；admin report 队列；`submitFeedback` 保留。浏览器 390 en dark `arch-390-en-dark-report-entry.png` 可见。 |
| 旧字段/旧文案删除 | **PASS** | `recommendedVersionId|visibleVersionId|packageSha256|field_removed|meFeedbackTodo|meFeedback|trackFeedback|resolveFeedback|dismissFeedback|studio.quality` 在 `web/src`+`web/tests` grep=0；旧 i18n keys 删除；`git diff --check -- web`=0。 |
| 严格 PATCH/unknown_field | **PASS** | `web/src/lib/work-patch.ts` 白名单当前字段；未知/旧字段在 fetch 前抛 `ApiError(400,'unknown_field')`；`work-patch.test.ts` 当前字段通过/旧字段拒绝，`api-client.test.ts` 旧字段 **zero fetch**；`api-errors.ts` 中英 `unknown_field` 文案；浏览器拦截 400 后 390 en dark 显示英文提示（`arch-390-en-dark-unknown-field.png`）。 |
| typecheck/test/build/any | **PASS** | `pnpm test` **133 pass / 0 fail**；typecheck exit 0；build exit 0；`any` grep=0。 |

**复跑：**
```bash
cd p1-arch
pnpm --dir web test        # 133 pass / 0 fail
pnpm --dir web typecheck   # exit 0
pnpm --dir web build       # exit 0
git diff --check -- web    # exit 0
```
证据：`/tmp/t49-web-test.log`、`/tmp/t49-web-typecheck.log`、`/tmp/t49-web-build.log`；浏览器 `/tmp/p1-arch-web-20261201-1854/shots/` + `final-summary.json`（副本 `docs/review/evidence/p1-arch-task49-final-summary.json`）。

## 非阻断观察

1. `work-patch.ts` 从 `api.ts` 导入 `ApiError`，而 `api.ts` 又静态导入 `decodeWorkPatch`，形成循环引用。当前 tests/build/browser 均通过（错误只在调用时引用 ApiError），但建议后续把 `ApiError` 抽到无依赖错误模块或让 decoder 接收 error factory，降低打包/初始化顺序风险。
2. `decodeWorkPatch` 仅校验字段名白名单，不做值形状校验（类型系统 + 后端负责）；符合本任务“旧字段拒绝”的范围。
3. 浏览器证据使用兼容的已 seed 实例 18094/18095，未在最终架构后端栈上重跑；task-49 仅 Web 清理，最终架构联调由整体门禁覆盖。

## 签署

task-49 **PASS**；旧 quality/旧字段/旧文案清理与 strict unknown_field 行为均已验证。P1 架构整体是否 PASS 仍需其他任务/最终门禁联合复评。
