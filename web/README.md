# 雅集 · Web 前端

React 19 + TypeScript + Vite、TanStack Router、shadcn/ui（Radix / neutral）。页面结构与视觉沿用评审骨架，数据源已从浏览器内存演示切换到真实 Go 服务：登录、会话、作品、版本、预览票据、反馈、审批与审计都调用 [服务端契约](../docs/api-contract.md) 中的 HTTP API。没有演示身份切换，也不在前端伪造成功结果。

## 开发与验证

```sh
pnpm install --frozen-lockfile
pnpm dev --host 127.0.0.1 --port 4173   # /api 代理到 http://127.0.0.1:8088
pnpm typecheck
pnpm test
pnpm build
```

- `YAJI_API_ORIGIN` 可覆盖开发代理目标（默认 `http://127.0.0.1:8088`）。生产环境由 Go 服务同源托管 `web/dist`，不需要代理。
- 浏览器标题、样式与字体不依赖 CDN；界面使用系统字体，封面只读取实例内置的 `/covers/*.svg`。
- 测试命令使用 Node 的类型剥离运行 `tests/*.test.ts`，不引入测试框架或额外运行时依赖。

## 数据与安全边界

- **会话**：`GET /api/auth/session` 恢复真实登录态；登录/注册调用 `/api/auth/login`、`/api/auth/register`。会话 Cookie 为 HttpOnly，前端只读取可读的 `yaji_csrf`，所有写请求带 `X-CSRF-Token` 与 `credentials: "include"`。
- **401**：除登录/注册外，任何 401 都会通知 `AuthProvider` 清空内存中的用户与 CSRF，并提示重新登录；不会继续显示过期身份。
- **错误**：统一解析 `{"error":{code,message,details,operationId}}`，保留错误代码、详情和操作编号；上传校验失败会展示服务端返回的具体位置。
- **公开数据**：发现流只展示服务端返回的公开可读作品；私有作品、草稿与撤回版不会出现在发现流。所有权限以服务端 `capabilities` 与逐请求鉴权为准，前端只控制入口展示。
- **预览**：作品 HTML 不进入 `srcDoc`，也不在主站执行。详情页与 `/preview/$workId` 都向后端申请 `preview-ticket`，把票据 URL 放进 `sandbox="allow-scripts"`、`referrerPolicy="no-referrer"` 的 iframe，并提供在新窗口打开独立预览站的入口。票据申请失败会区分 401、403、404、409/415、503 与网络错误。
- **固定版**：`?version=` 显式指定时只显示服务端返回的该版本；不存在、格式错误或已撤回都明确提示，绝不自动回退到推荐版。撤回推荐版不会自动改推荐指针。

## 页面

| 路径 | 真实能力 |
|---|---|
| `/` | `GET /api/works` 服务端查询与游标分页：关键词、类型、多选标签、运行条件、排序/精选；滚动与「加载更多」；返回列表保留筛选与滚动位置。`view=saved` 需登录，并区分未登录收藏与无结果。标签选项没有独立分类接口，来自同一公开发现流的前 50 件作品。 |
| `/works/$workId` | `GET /api/works/{id}?version=` 固定版 WorkView；版本下拉仍走显式参数；预览票据 iframe；目录文件经只读文件 API 打开；展示真实依赖、来源、证据、摘要与版本状态。点赞、收藏固定版、Fork、反馈/举报、维护者标签编辑都调用真实 API；Skill/MCP/插件只生成带固定版的交接请求，明确不自动安装。 |
| `/preview/$workId` | 沉浸预览页；只读取固定版并申请票据，展示独立预览站地址，可在新窗口锁定同一版本打开。不再读取前端样例数据，旧 `createPortal` 私有预览逻辑已删除。 |
| `/studio` | 登录后读取 `GET /api/me/works`；新建私有作品；`GET /api/me/feedback/todo` 维护者质量队列（open→tracking→resolved，可关联真实修复版）；`GET /api/me/feedback` 查看自己提交的反馈/举报、回复与修复版链接。首次公开的 202 会显示 `approvalId` 与等待状态，未批准前不显示公开成功。 |
| `/studio/works/$workId` | 维护者上传单文件或 ZIP（≤10 MiB）+ semver/说明，multipart 先 `POST /api/works/{id}/versions` 再显式 publish；可撤回指定版；可保存摘要、公开后允许 Fork、修改推荐版本（均不创建新版本）。Git 导入显示为「第一批未在 Web 接通」，不伪造导入或发布。 |
| `/admin` | 真实 `GET /api/admin/overview`；公开作品列表；精选；单版撤回（理由）；审批队列批准/拒绝；举报处置；成员停用/启用（应急管理员受保护，服务端错误如实显示）；审计查询。`/admin/jobs` 与 `/admin/settings` 明确标注第一批未接入并给出原因。 |

## 第一批未接通 / 明确占位

- **Git 导入（Web）**：契约已有 `POST /api/works/{id}/git-import`，但 Web 第一批不提供导入表单，避免把「记录来源」误当成真实导入。页面显示未接通提示；可使用本地上传，或等待后续接入并单独验收内网 Gitea。
- **异步作业与重试**：第一批 Git 导入为同步流程，没有独立 worker、重试或取消端点。`/admin/jobs` 只读展示 `GET /api/jobs`，不提供会显示成功的重试按钮。
- **实例策略 / LDAP / OIDC**：身份绑定与实例策略写接口不在第一批；`/admin/settings` 只读展示 session 中的实例状态，并说明 LDAP/OIDC 为什么未接入（501），没有假保存开关。
- **场景验证登记**：第一批契约只有读取版本的 `evidence`，没有登记写接口。详情页只展示服务端返回的证据，不提供模拟登记。
- **推荐版调整（后台）**：第一批后台动作只有精选与单版撤回，没有管理员改推荐指针的接口；因此后台不提供该按钮。
- **下载按钮**：typed client 已封装 `download-ticket`，但详情页第一批未放「获取原始包」按钮；作品交接入口仍可把固定版引用交给 Agent。后续在确认下载票据的验收路径后再补 UI。
- **审批通知**：首次公开 202 后，工作台显示 `approvalId` 与等待状态；工作台还会通过 `GET /api/approvals?status=pending` 读取当前用户自己的待审批事项，刷新后仍能看到。管理员在 `/admin/approvals` 批准/拒绝。

## 契约偏差与实现假设

1. **响应包封**：列表统一按 `{items,nextCursor}` 读取，同时兼容裸数组和 `works/versions/feedback/...` 键；WorkView 按 `{work,version}` 读取，也兼容扁平 `WorkCard + version`。这些是防御性解析，不改变契约语义。
2. **202 首次公开**：按后端确认的平铺结构 `{code:"approval_required",approvalId,approval}` 解析；只有服务端返回 2xx 并真正执行后才显示成功。
3. **标签查询**：URL 保存规范化后的标签键用于选择状态；请求服务端时尽量换成展示标签（大小写与原始写法更接近服务端数据）。第一批没有独立标签分类接口。
4. **预览地址**：忽略 `VersionView.preview.url` 作为票据来源，始终按需 `POST .../preview-ticket`；这符合「详情页按需申请」。
5. **上传上限**：前端提示 10 MiB，最终以服务端限制与校验为准；客户端 semver 校验只是早期提示，服务端是唯一发布事实来源。
6. **旧演示模块**：`src/lib/demo-store.tsx`、`sample-data.ts`、`preview-fixtures.ts` 与 `admin-actions.ts` 的纯逻辑仍保留给既有单元测试，但没有任何真实页面导入它们，UI 不再暴露演示身份或演示数据。

布局取舍见 [Web 页面骨架](../docs/web-layout.md)；接口字段以 [服务端契约](../docs/api-contract.md) 为准，验收门槛见 [落地检查表](../docs/implementation-readiness.md)。
