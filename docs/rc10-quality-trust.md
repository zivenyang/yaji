# RC10 质量与信任 · 采用之前先看版本

2026-12-21 · 封板标签 `v0.2.0-rc10.20261221` · 基于 RC9 · MCP 工具契约 v16 · 官方 Skill 1.5.0 · 沿用数据库 0039

用户正在用 1.0 写周报。看到 1.2 时，想知道升级会动哪些文件、模板里的负责人是否真的出现在输出中，以及遇到问题还能在哪里反馈。在作品页打开「版本与验证」，选择 1.0 作为对比基准。Agent 用同一份只读数据回答。查看到此为止，安装、执行、反馈和切换版本都需要相应委托。

## 三个决定

1. **要不要换版**　目标是当前查看的固定版。用户可以指定同作品另一个已发布版本作为基准，方向始终为基准 → 目标。按路径和 SHA-256 区分新增、修改、移除，改名按移除和新增处理。许可引用包内文件时，还会核对引用文件的摘要。文件名和声明相同、正文不同的版本会标明许可变化。单独检查许可、版权、运行要求、直接依赖、方法和样例声明。文件相同也要看声明。比较不读文件正文，不申请下载票据，不推断行为兼容。
2. **验证覆盖了什么**　版本自测按文件检查、隔离试跑、实际环境、历史未注明分组。每组展示最新记录的用例、环境、方法、时间和结果，保留历史通过与失败次数。不同组互不覆盖。公开问题只展示明确关联本版且以完成关闭的问题，按当前问题修订读取作者最新验证。没有证据时只显示关联。平台格式检查、作者记录、用户个人复验各自独立。
3. **还能否反馈**　展示作品是否归档、最近一次当前可读的发版、公开反馈入口和未关闭公开问题数。按发版时间排序，预发布版单独标识。归档后公开历史可读，停止新增反馈。反馈未公开时省略计数和问题列表，避免把不可见写成零。所有者也只在此看到公开问题。用户可按需进入问题详情。

不生成综合分数、安全认证、响应承诺或基于天数的停维判断。下载、收藏等统计不参与验证结论。

## 客户端契约

通过 `GET /api/works/{workId}/versions/{versionId}/quality` 或 `yaji_get_version_quality(workId, versionId)` 读取。可选 `fromVersionId` 只接受另一个固定版 ID。HTTP 允许匿名读取公开作品。MCP 从 `use` 用途、`yaji:read` 授权即可发现。需要候选版本时用 `yaji_get_work(includeVersions=true)` 或原有 Web 版本列表。工具未发现时保留已有固定版浏览，不能将缺失的数据解释为已通过。

| 字段 | 读取规则 |
| --- | --- |
| `workId / versionId / semver` | 当前目标。核对与请求一致，`formatCheck` 单独展示平台格式检查 |
| `comparison` | 仅指定基准时返回，`fromVersionId / fromSemver` 定位基准。`added / modified / removed` 分别提供总数 `count` 和按路径排序的前 30 条 `paths`。超出时按需读取两版文件清单 |
| `comparison.changed` | 可能包含 `license / copyright / requirements / dependencies / capability / showcase`。`before / after` 提供许可摘要、运行要求和必要及可选直接依赖数。依赖按固定版本和是否可选比较，数量相同也可能换版。不在摘要中披露依赖 ID。需要运行时用 `yaji_resolve_dependencies` 另行检查可用性 |
| `verification[]` | 本版当前作者、自测范围为版本的记录。每个 `verificationKind` 一行，`passed / failed` 为该类累计次数，`outcome` 和其余字段只对应最近一次。按记录时间和记录 ID 倒序取首项。旧记录归 `unspecified`，不能从 `manual / automated` 推断验证种类 |
| `maintenance.status` | `archived` 为只读归档，`archivedAt` 给出时间。其余作品按公开反馈是否开放返回 `feedback_open` 或 `feedback_not_public`，均不推断作者活跃程度 |
| `maintenance.latestRelease` | 按 `publishedAt` 找当前可读的最近发版，带固定版和预发布标记。缺少有效发版时间时省略。不能据此替代默认安装版 |
| `maintenance.publicIssues` | 仅有公开反馈面时返回，归档可保留历史。`openCount` 是整件作品的未关闭公开问题数。`fixedCount` 是关联目标版且按完成关闭的公开问题数。`fixes` 最多显示最近关闭的 5 个，逐项给出编号、标题和可选的 `authorVerification`。无记录时不宣称已验证。重开、重新关联或转内部后按当前状态重查 |

## 失败与恢复

HTTP 和 MCP 在一次只读快照中重查作品、目标和可选基准的读取资格。拒绝跨作品比较、草稿、撤回、隔离和下架。版本失效时提示重新选择，不回退到默认版。私有作品只对有权读取者可见。比对与验证失败时保留错误，不将其解释成没有变化或没有记录。

- 参数错误、同版对比或重复基准返回 `invalid`。作品不可读返回 `not_found`，不可用固定版返回 `version_not_found`。清单不完整、路径重复或摘要异常时返回 `invalid_artifact`。任意一侧缺少 `license.file` 对应文件时，返回同一错误并带 `details.reason=license_file_unavailable`。此项检查使用完整清单，不受展示路径数限制。Web 可清除基准后单独重新查询目标版。
- 版本与问题读取均不创建任务、不标已读、不记录新的验证。MCP 保留正常调用审计。响应采用 `private,no-store`。每次打开比较或版本选择器都会重新获取可见版本。技术详情与完整历史按指定版本重查作品、版本和当前下载设置，展开历史时再次读取，不增加作品浏览量。
- 版本详情或能力详情在验证记录查询失败时保留其他字段和兼容的空数组，额外返回 `evidenceUnavailable=true`。Web 保留文件和许可，展示重试入口。只有读取成功且 `evidence` 为空时才显示暂无记录。

## 从 RC9 升级

- 数据库沿用 `0039`，无新增迁移或回填。已发布作品和原有验证记录保持原样。
- 更新服务端、Web 和官方接入包后，刷新 MCP 工具列表。使用 `use` 和 `yaji:read` 即可发现 `yaji_get_version_quality`。旧客户端仍可查询原有版本详情。接入方应先检查 `evidenceUnavailable`，再解释验证记录。

[接口契约](api-contract.md) · [官方接入样本](../web/public/agent-kit/contract-examples.json) · [隔离验收与复跑](verification/rc10-quality-trust-20261221/README.md)
