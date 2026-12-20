# RC8 社区协作验收

2026-12-20 · 本地功能分支 `codex/rc8-community` · [设计与业务规则](../../rc8-community.md)

## 验收范围

| 路径 | 检查内容 | 结果 |
| --- | --- | --- |
| Go、前端与接入包 | `make verify` 包含 Go vet、构建、单测、架构守卫、前端类型检查、测试及构建。接入包的 8 个文件与源逐字节一致，20 个样本的工具名、scope 与输入按契约验证 | 通过，前端 227 项，接入包 3 项 |
| 契约 | 严格检查 HTTP 路由和说明，工具契约 v14，Skill 1.3.0。普通成员获四项授权时 `use / publish / maintain / full` 可见工具数分别为 11 / 35 / 67 / 84 | 通过 |
| HTTP 和 MCP | 同作品关联、无确认拒绝、跨作品同号拒绝、内部问题与隐藏话题过滤、删除回执、同键重放、操作摘要与审计。新增公开关联后旧关闭快照被拒，重新预览后才可关闭 | 通过 |
| 站内通知 | 多重身份去重、操作者排除、静音、延迟投递前删除、解除重连、重开、补修复版及撤回。列表、未读数与标记已读按可见性处理 | 通过 |
| 0036 → 0038 | 历史话题、附卡、同名问题均不推断关联，保留已读、待投递与静音记录。验证新的关联与通知约束 | 通过 |
| 双账号 Chrome | 在 1280×900 与 390×844 走完回复定位、核对并新建、回执丢失同键重试、解除重连、关闭前预览、修复回告、文件比较及回原话题。仅余预发布版时仍能跳转，撤回固定版不回退 | [两种视口均通过，无页面异常](web.json) |
| 并蒂莲公开读取 | 通过本机并蒂莲 Python 后端加载隔离实例的官方 Skill，核对样本契约版本，搜索周报并校验公开固定版。示例作品版本为 1.2.0 | [3 个文件通过，未安装、未执行](discovery.json) |

最终一次在独立 PostgreSQL 和 RustFS 上运行全量集成测试。846 项顶层测试通过，日志检查计入子测试后为 1,556 项通过，0 项失败，37 项必跑测试全部通过。3 项 Mock LDAP 测试按环境白名单跳过，未配置独立目录服务。此前路由表和接入包未同步时的失败已在更新文档和样本后复测。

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
