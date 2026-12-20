# RC8 社区协作验收

2026-12-20 · 封板标签 `v0.2.0-rc8.20261220` · [设计与业务规则](../../rc8-community.md)

**源码封板范围**　RC8 在 RC7 的基础上增加话题跟进、回复与修复提醒、固定版本文件比较。功能与评审修复基线为 `e366701`，工具契约为 v14，官方 Skill 为 1.3.0，数据库迁移至 `0039`。本次未制作离线发行包，也未部署。

## 验收范围

| 路径 | 检查内容 | 结果 |
| --- | --- | --- |
| Go、前端与接入包 | `make verify` 包含 Go vet、构建、单测、架构守卫、前端类型检查、测试及构建。接入包的 8 个文件与源逐字节一致，20 个样本的工具名、scope 与输入按契约验证 | 通过，前端 231 项，接入包 3 项 |
| 契约 | 严格检查 HTTP 路由和说明，工具契约 v14，Skill 1.3.0。普通成员获四项授权时 `use / publish / maintain / full` 可见工具数分别为 11 / 35 / 67 / 84 | 通过 |
| HTTP 和 MCP | 同作品关联、无确认拒绝、跨作品同号拒绝、内部问题与隐藏话题过滤、删除回执、同键重放、操作摘要与审计。新增公开关联后旧关闭快照被拒，重新预览后才可关闭 | 通过 |
| 站内通知 | 多重身份去重、操作者排除、静音、延迟投递前删除、解除重连、重开、补修复版及撤回。列表、未读数与标记已读按可见性处理 | 通过 |
| 0036、0038 → 0039 | 历史话题、附卡、同名问题均不推断关联，保留已读、待投递与静音记录。验证新的关联与通知约束。旧关闭键按微秒匹配，前一次关闭不恢复修复入口 | 通过 |
| 双账号 Chrome | 在 1280×900 与 390×844 走完回复定位、核对并新建、回执丢失同键重试、解除重连、关闭前预览、修复回告、文件比较及回原话题。仅余预发布版时仍能跳转，撤回固定版不回退 | [两种视口均通过，无页面异常](web.json) |
| 并蒂莲公开读取（沿用修复前记录） | 通过本机并蒂莲 Python 后端加载隔离实例的官方 Skill，核对样本契约版本，搜索周报并校验公开固定版。示例作品版本为 1.2.0 | [3 个文件通过，未安装、未执行](discovery.json) |

独立 PostgreSQL 和 RustFS 全量测试通过。858 项顶层测试通过，日志检查计入子测试后为 1,570 项通过，0 项失败，[47 项必跑测试](../../../scripts/p1-required-tests.txt)全部通过。3 项 Mock LDAP 测试按环境白名单跳过，未配置独立目录服务。统一普通 Issue 新建和编辑的字符计数后，另行复跑前端类型检查、231 项测试、构建和双视口验收，均通过。

## 评审问题回归

对应 `532c9c7` 的 11 项评审发现。编号沿用评审记录。

| 编号 | 验收结果 | 复跑入口 |
| --- | --- | --- |
| 1、7 | 另一客户端解除关联或问题转内部后，旧决定只能刷新。关闭预览过期时刷新后问题仍为 `open`，无关闭成功提示。重新预览和提交成功后才显示关闭 | [Chrome 双账号](../../../scripts/agent-client-e2e/rc8-web.cjs) |
| 2 | 同次更新指派人和修复版，旧指派人无新提醒。恢复公开并关闭时，话题发起人收到回告。关闭并删除不登记中间状态的回告 | [组合更新](../../../backend/internal/api/integration_resolution_events_test.go) |
| 3、9 | 任务启动和推进的原回执在来源隐藏后保留编号，移除旧预览。话题、问题查询与操作摘要均使用目标自身 ID。隐藏话题后，普通读者仍可查公开问题的摘要 | [任务与查询](../../../backend/internal/api/integration_task_preview_replay_test.go) |
| 4、5 | A → B → A 每次实际改挂都有新提醒，重复 A 无新增。清空重挂后延迟投递仅保留最新事件。服务端时钟领先并用同一时刻重开再关闭，两轮回告仍能区分 | [事件修订和回复顺序](../../../backend/internal/api/integration_resolution_events_test.go) |
| 6 | 关闭事务持有作品锁，确认解除与重连两个请求都已排队再生成回告。两次写入成功，旧提醒仍绑定原关联，发起人无未读，反馈人收到关闭提醒 | [数据库排队](../../../backend/internal/api/integration_topic_relink_test.go) |
| 8 | HTTP PATCH 与 MCP 的删除请求用原键恢复原操作编号，仅一次删除审计。本人可用只读授权查询精简回执，失去所有权后无法再取回结果 | [删除回执](../../../backend/internal/api/rc8_review_integration_test.go) |
| 10、11 | 模拟版本列表一次 500，保留原反馈版链接，重试成功后才能比较。话题跟进和普通问题新建、编辑均按 Unicode 码点校验，含表情或生僻字的 120 字标题和 8,000 字正文能完整保存，超限不截断 | [桌面和手机视口](web.json) |

任务推进测试为覆盖发布后立即出现关闭预览的历史情况，在隔离库预置一条验证记录。正常启动流程通过 MCP 登记证据。升级前的旧关联没有独立标识，历史回告只能按原有时间和去重键匹配。`0039` 起新产生的修复回告按修订和关联标识复核。

## 从仓库根目录复跑

```sh
make verify
(cd backend && YAJI_ARCH_STRICT_ROUTES=1 go test ./internal/architecture ./internal/contracttest -count=1)
YAJI_TEST_ISOLATION=1 bash scripts/test-integration.sh
```

浏览器验收需要 Chrome 和 Node 可加载的 `playwright-core`。在已构建 `web/dist` 后执行以下命令。测试只允许回环地址和本次隔离实例的身份，使用虚构周报及两个测试账号。

```sh
report=$(mktemp -d)
GA_OUT="$report/out" GA_RUNTIME_ROOT="$report/run" bash scripts/ga-isolated-stack.sh run --role rc8web -- node scripts/agent-client-e2e/rc8-web.cjs
```

并蒂莲只读检查复用 [cycle-bingdi.py](../../../scripts/agent-client-e2e/cycle-bingdi.py) 的 `discover` 阶段。服务端用 `ga-isolated-stack.sh run --role intentcycle` 启动，脚本由相邻并蒂莲仓库 `backend/.venv` 执行。输入只需要该实例的 `origin`、`instance` 和 `stage=discover`。测试没有改动并蒂莲，也没有调用外部模型账号。

移动端使用 Chrome 模拟视口。未做手机真机、Claude Code 与 Codex 真实模型交接或离线发行包安装复测。RC7 本机服务和用户数据未参与。
