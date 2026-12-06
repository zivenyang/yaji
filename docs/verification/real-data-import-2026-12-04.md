# 真实 Skill / MCP 导入演练（2026-12-04）

## 目的

验证雅集在“非示例数据”下的完整链路：从公开生态获取真实 Skill / MCP 制品，按原生格式打包，通过创建作品 → 上传版本 → 发布 → 公开的功能链路进入作品库，并检查 Web、Registry 与官方 MCP 的读取效果。

本演练写入运行中的 `yaji-ga` 容器实例（Web `http://localhost:18080`，API `http://127.0.0.1:18088`），不改代码、不改迁移。示例作品通过所有者账号转为私有，未删除；公开发现流中不再出现 `wk_seed*`。

## 来源与快照

| 渠道 | 上游 | 快照 | 许可 |
|---|---|---|---|
| skills.sh | `anthropics/skills` | commit `6e83444fface`（2026-12-01） | Apache-2.0 |
| skills.sh | `mattpocock/skills` | commit `e4d08bbd9e96`（2026-12-04） | MIT |
| skills.sh | `emilkowalski/skills` | commit `f2a50de0df80`（2026-12-02） | MIT |
| ClawHub | `@steipete/weather` | 1.0.0 | MIT-0（平台默认） |
| ClawHub | `@spclaudehome/skill-vetter` | 1.0.0 | MIT-0（平台默认） |
| GitHub / MCP Registry | `modelcontextprotocol/servers` | commit `b502fd9fc711`（2026-11-27） | MIT（仓库处于 MIT→Apache-2.0 过渡） |
| GitHub / MCP Registry | `upstash/context7` | commit `87db9cee348f`（2026-12-03） | MIT |

## 已发布作品

所有作品所有者分别为 `@skills-sh-import`、`@clawhub-import`、`@mcp-registry-import`，均为本次演练创建的导入账号。

| 作品 | 包 | 类型 | 当前版本 | 许可 | 文件数 | 证据 |
|---|---|---|---|---|---|---|
| Frontend Design | `@skills-sh-import/frontend-design` | skill | 1.0.1 | Apache-2.0 | 3 | — |
| PDF | `@skills-sh-import/pdf` | skill | 1.0.1 | Apache-2.0 | 13 | — |
| TDD | `@skills-sh-import/tdd` | skill | 1.0.1 | MIT | 6 | — |
| Review Animations | `@skills-sh-import/review-animations` | skill | 1.0.1 | MIT | 4 | — |
| Weather | `@clawhub-import/weather` | skill | 1.0.1 | MIT-0 | 4 | 1 条 passed |
| Skill Vetter | `@clawhub-import/skill-vetter` | skill | 1.0.2 | MIT-0 | 4 | — |
| Filesystem MCP | `@mcp-registry-import/filesystem-mcp` | mcp | 2.4.1 | MIT | 4 | 1 条 passed |
| Git MCP | `@mcp-registry-import/git-mcp` | mcp | 2026.11.27 | MIT | 4 | 1 条 passed |
| Context7 MCP | `@mcp-registry-import/context7-mcp` | mcp | 4.0.3 | MIT | 4 | 1 条 passed |

每个包都包含上游原生描述（`SKILL.md` 或 `server.json`）与新增的 `SOURCE.md` 来源说明；ClawHub 包通过 `MIT-0.txt` 附带许可正文。雅集版本号是导入版本；上游未声明技能版本时使用 1.0.0/1.0.1。

## 验证结果

- 公开发现流 9 件作品，`kind=skill` 6 件、`kind=mcp` 3 件；搜索 `Context7`、`Anthropic` 与标签筛选均命中。
- 9 件作品的详情、版本列表、Registry packument 全部返回 200。
- Registry dist 下载与声明的 `sha256`、`size` 一致（例如 Frontend Design 8269 字节 / `sha256:5431cf...`）。
- 官方 MCP：OAuth 2.1 + PKCE 授权（`yaji:read`）后调用 `yaji_search_works` 返回真实 MCP 作品；`yaji_resolve_package` 返回固定版本与匿名 tarball URL，下载后摘要与声明一致。
- 场景证据：Weather 按 `SKILL.md` 的 Open-Meteo 回退路径实际查询上海天气（18.6°C / 10.3km/h）；Filesystem、Git、Context7 分别通过 stdio 探测与远端点 `initialize` 记录 passed。
- 版本治理：根据演练暴露的许可/版权问题，补发 1.0.1（TDD、Review Animations、PDF、Frontend Design、Weather）与 1.0.2（Skill Vetter），并撤回旧版本。

## 真实数据暴露的问题

1. **上传路径没有结构化上游来源。** 页面显示“来源：本地上传”，上游 URL 只能写入版本说明和 `SOURCE.md`；Git 导入才有 commit 级来源，但当前实例只允许内网 Git host。
2. **封面只有类型默认值。** 9 件真实作品只出现“notes / connector”两类封面；创建/上传 API 不能指定封面，导入内容在发现流里辨识度低。
3. **卡片作者名被截断。** 导入账号的显示名在卡片尾部退化为 `s` / `C`，完整名称只在详情页可见。
4. **MIT-0 不在内置 SPDX 清单。** ClawHub 默认 MIT-0 只能声明为 custom；若包内文件名使用 `LICENSE`，指纹会被识别成 MIT 并触发 `licenseConflict`。本次通过 `MIT-0.txt` + 内联 custom 声明规避。
5. **Apache/过渡许可样板干扰版权识别。** Apache-2.0 样板中的 “notice that is included…” 会被自动识别为版权持有人；1.0.1 已用作者确认的显式版权覆盖。Filesystem MCP 因上游 MIT→Apache-2.0 过渡文本仍保留 `licenseConflict=true`，需要人工裁决。
6. **MCP 版本漂移。** Context7 上游 `server.json` 声明 4.0.3，但远端 `/mcp` 的 `serverInfo.version` 返回 4.9.3；导入版本仍以清单为准，证据中记录了该差异。

## 恢复示例数据

示例作品未删除，仅由所有者转为私有（归档样例已先取消归档）。`/tmp/yaji-real/hidden-samples.json` 记录了 14 个作品的 ID 与所有者；用对应所有者登录后 `PATCH /api/works/{workId}` 提交 `{"visibility":"public"}` 即可恢复。导入账号密码保存在本地 `/tmp/yaji-real/accounts.json`，未写入仓库。
