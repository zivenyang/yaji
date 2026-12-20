# RC9 创作复用验收

2026-12-21 · 封板标签 `v0.2.0-rc9.20261221` · [复用规则与升级说明](../../rc9-creation-reuse.md)

**源码封板范围**　RC9 基于 RC8 主分支 `dd266f6`，覆盖成果与方法发现、固定版创作交接和成品署名回流。12 月 20 日完成首轮验收，12 月 21 日基于评审修复提交 `7cb5ba2` 复跑。工具契约为 v15，官方 Skill 为 1.4.0，数据库沿用 `0039`。

## 结果

| 检查 | 实际结果 |
| --- | --- |
| `make p4-gates` | Go 格式、vet、构建、单测、严格路由和契约测试通过。接入包 3 项通过，8 个文件与源文件一致，26 组样本通过名称、scope 与输入校验。前端类型检查、240 项测试和构建通过。开发与发行 Compose 渲染、发行脚本静态检查通过 |
| 工具发现 | `TestProfilesAndGuides` 使用普通成员及四项授权。`use / publish / maintain / full` 分别可见 12 / 36 / 68 / 85 个工具。`yaji_preview_reuse` 为只读工具 |
| 隔离 PostgreSQL 与 RustFS | 顶层 867 项通过，含子测试计 1,579 项通过，0 失败。[54 项必跑](../../../scripts/p1-required-tests.txt)全部通过。3 项 Mock LDAP 受环境限制按白名单跳过。临时资源清理成功 |
| 双视口 Chrome | [脱敏结果](web.json)覆盖 1280×900 和 390×844。两种视口各完成 9 次预览，无页面异常、非预期控制台错误、意外 Web 写入或测试笔记外发。模拟方法失效时预期的预览 404 单独核对 |

## 关键场景

- [发现和分页](../../../backend/internal/api/integration_creation_discovery_test.go)覆盖成果与方法交集、只依赖不署名、已失效来源、默认版变化、可选和必要依赖、失活作者及一批超过 64 项的旧制品缺失记录。用同样的条件对照 HTTP、MCP 和原有方法搜索。
- [来源预览](../../../backend/internal/api/integration_reuse_preview_test.go)检查匿名 HTTP 与只读 MCP 一致，样例和文件位置互斥，未知字段、越界、跨实例和无关方法均拒绝。对照预览前后业务对象以及建稿后的实际署名。
- [并发写入](../../../backend/internal/api/integration_creation_write_test.go)用数据库行锁让回流请求排队，再使原作转私、方法或必要依赖停用下载、目标归档或下架。提交均失败，未残留版本。恢复后可创建并核对两条署名。[原有回流验收](../../../backend/internal/api/integration_returns_test.go)继续覆盖 Git 导入、私稿、正式发版、公开和来源可见性。
- [浏览器脚本](../../../scripts/agent-client-e2e/rc9-web.cjs)使用虚构的散步指南和银杏小径。游客按方法输入搜索，进入固定版后返回原筛选。再从成果选择第二组样例，分别交接方案与本地草稿。新浏览器上下文粘贴原指令，核对两条署名并复制回流指令。测试通过 HTTP 模拟另行授权的成品上传，确认私稿署名、他人不可读、原作无公开回响。停用方法下载后不再允许复制。

## 评审修复回归

- [回流与撤回并发](../../../backend/internal/api/integration_creation_write_test.go)时，撤回事务能提交，排队中的建稿请求随后拒绝使用已撤回版本，版本数保持不变。
- [同源判断](../../../backend/internal/api/reuse_preview_test.go)接受主机名大小写不同和省略默认端口的等价地址，拒绝其他主机、带非根路径或查询参数的地址。
- [只读快照](../../../backend/internal/db/integration_migrate_test.go)中，两次读取之间另一事务已提交更新，两次读取仍得到相同值。
- [重新打开来源核对](../../../scripts/agent-client-e2e/rc9-web.cjs)时，若方法已停用下载，界面显示提示并隐藏复制入口。恢复下载后再次核对，复制入口恢复。
- [固定版文件选择](../../../web/tests/experience.test.ts)覆盖有原生预览入口的作品。指定文件时优先展示所选文件，未指定时仍展示原生预览。

## 从仓库根目录复跑

```sh
make p4-gates
YAJI_TEST_ISOLATION=1 bash scripts/test-integration.sh
report=$(mktemp -d)
GA_OUT="$report/out" GA_RUNTIME_ROOT="$report/run" RC9_SHOTS="$report" \
  bash scripts/ga-isolated-stack.sh run --role rc9web -- node scripts/agent-client-e2e/rc9-web.cjs
```

浏览器脚本依赖 Chrome 和 Node 可解析的 `playwright-core`。若 Playwright 在仓库外，设置 `NODE_PATH` 指向其 `node_modules`。截图仅在设置 `RC9_SHOTS` 时写入指定目录。测试拦截网页剪贴板写入，不读取系统剪贴板。手机为模拟视口，本轮未调用外部模型、运行真实 Harness 间交接、制作离线包或升级本机服务。
