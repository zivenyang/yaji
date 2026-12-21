# RC10 质量与信任验收

2026-12-21 · 本地分支 `codex/rc10-quality-trust` · 基于 RC9 主分支 `e06d540` · [产品规则与字段](../../rc10-quality-trust.md)

## 结果

| 范围 | 检查结果 |
| --- | --- |
| `make verify` | Go 格式、vet、编译、单测、严格路由与契约、前端类型检查、242 项 Web 测试和构建通过。接入包 3 项通过，8 个打包文件与源文件一致，28 组契约样本通过工具、scope 与输入校验 |
| 工具发现 | 工具契约 v16，官方 Skill 1.5.0，数据库 0039。`TestProfilesAndGuides` 的普通成员在四项授权下，`use / publish / maintain / full` 分别可见 13 / 37 / 69 / 86 个工具。新增只读 `yaji_get_version_quality` |
| 一次性 PostgreSQL、RustFS | 最终复跑顶层通过 872 项，含子测试共 1,584 项通过，0 失败。[必跑清单](../../../scripts/p1-required-tests.txt) 56 项全部通过。3 项 Mock LDAP 按环境白名单跳过。临时资源清理成功 |
| Chrome 桌面与模拟手机 | [脱敏结果](web.json)覆盖 1280×900 和 390×844。页面身份、标题、内容、横向溢出和错误遮罩检查通过。各视口发起 13 次质量查询，访客页面写入、页面异常和非预期控制台错误均为 0。撤回基准后的 404 和缺失许可文件的 409 单独核对 |
| RC9 回归 | 复用浏览器测试工具后，返回搜索页的用例曾在地址栏更新后立即操作旧输入框，等待超时。改为等作品卡和筛选入口恢复，再断言搜索词并清空。两种视口复跑通过，各完成 9 次预览，无意外写入或测试笔记外发 |

首次全量运行中，既有统计用例 `TestRemediationLatePartialAndRelations` 的累计浏览量预期为 5，实际为 6。未更改统计代码和断言。该用例在独立 PostgreSQL 上连续 6 次通过，随后全量隔离复跑通过。首次差异原因尚未确定。

## 业务场景

- [文件与声明比较](../../../backend/internal/api/release_comparison_test.go)核对双向增删、修改、摘要格式、直接依赖换版、仅许可和要求变化、路径截取，以及重复路径、空清单和缺失摘要时的拒绝。
- [HTTP 与 MCP](../../../backend/internal/api/integration_version_quality_test.go)对照游客、只读 OAuth 客户端和作品作者的结果。两个公开问题共用修复版，只有一个具备有效验证。内部问题不计数、不出现标题或测试内容。重开、反馈转内部、归档、私有作品、跨作品引用、预发布、隔离、撤回和连续 34 个不可公开的历史版本均有覆盖。
- [浏览器](../../../scripts/agent-client-e2e/rc10-web.cjs)从周报 1.2.0 进入「版本与验证」，选择 1.0.0，展开修改路径并核对新增的 Markdown 要求。文件检查通过，隔离试跑最新一次失败。另一个会话补录实际环境用例后，查看完整历史可见新记录。切换旧版后验证记录清空。基准撤回后对比失败，可单独重查目标。归档后公开问题只读。

## 评审修复回归

| 评审项 | 验证结果 |
| --- | --- |
| 01 许可文件 | 同路径 `terms.md` 改变后，HTTP 与只读 MCP 在两个方向均返回 `changed: ["license"]`，摘要不含许可正文。文件排在前 30 项以外也能识别。任意一侧缺文件时提示无法核对 |
| 02 比较基准 | 读者保留 1.2.0 页面，作者撤回 1.0.0 并发布 2.0.0。重新打开比较后只可选 2.0.0，切版菜单也按新列表标记默认版 |
| 03 作品状态 | 作者关闭下载后打开完整历史，默认版、最新版均指向 2.0.0。1.2.0 仍是查看目标，整包和单文件下载入口均已消失 |
| 04 两个历史入口 | 先补录实际环境失败记录，再从「版本与验证」打开完整历史。随后打开「文件与使用条件」，在展开历史前再补一条。两个入口都能读到各自打开时的新记录 |
| 05 读取失败 | [服务端测试](../../../backend/internal/api/version_evidence_test.go)用关闭的连接池触发查询失败。浏览器测试模拟一次 `evidenceUnavailable=true` 的部分响应，界面保留其他详情并提示重试，未显示空记录提示。重试从隔离服务取回真实记录 |

## 复跑

从仓库根目录执行。浏览器测试依赖本机 Chrome 和可供 Node 解析的 `playwright-core`。本次使用已有依赖，未调整项目依赖。若依赖位于仓库外，可用 `NODE_PATH` 指向其 `node_modules`。省略 `RC10_SHOTS` 即不写截图。

```sh
make verify
YAJI_TEST_ISOLATION=1 bash scripts/test-integration.sh
report=$(mktemp -d)
GA_OUT="$report/out" GA_RUNTIME_ROOT="$report/run" RC10_SHOTS="$report" \
  bash scripts/ga-isolated-stack.sh run --role rc10web -- node scripts/agent-client-e2e/rc10-web.cjs
```

测试使用隔离实例与虚构材料。浏览器通过 Playwright 直接驱动 Chrome，手机为模拟视口。本轮未调用外部模型、试跑第三方作品、制作离线包或升级现有服务。
