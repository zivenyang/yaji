# 雅集 · 制品注册与依赖声明

**状态：** 包标识、作品类型、版权与协议规则已确认（2026-11-30）；存储/分发生效（2026-12-01）。**P1 实施中：** 包标识/拼音、类型识别、版权协议发现已落为纯包 `backend/internal/{packageid,typedetect,legaldoc}`；HTTP 解析接口与 Registry 见 `api-contract.md` §10.5。

> **术语：** 本文技术层使用「制品」；用户界面统一叫「作品」，需要精确时用「作品包」或「版本制品」。代码标识 `work`/`artifact` 不随文案改名。
> **分发：** 每个版本对外是确定性 tarball；物理存储与镜像见 [registry-storage-mirror.md](registry-storage-mirror.md)。

## 0. 包标识规范（已确认）

雅集更接近 **npm 包管理器**，而不是 Git 仓库或 Docker Registry：**作品 = 包，版本 = 不可变发布，标识 = 作用域包名 + SemVer**。

### 0.1 三层身份

| 层 | 形态 | 是否可变 | 用途 |
|---|---|---|---|
| 内部 ID | `wk_...` / `ver_...` | 永不变 | 数据库、审计、票据、幂等 |
| 包名 | `@owner/slug` | 首次发布后不变 | Agent 解析、安装、依赖、分享 |
| 版本 | SemVer 2.0 | 不可覆盖 | 固定版本、摘要、回退 |

- 展示标题可中文、可变，不参与身份。
- 一个作品一个包；Fork 生成新包，保留来源。
- `wk_...` / `ver_...` 仍是服务端事实 ID；包名是稳定别名，二者都接受。

### 0.2 语法与示例

```text
owner    := [a-z0-9][a-z0-9._-]{2,31}   // 现有 username，大小写归一
slug     := [a-z0-9][a-z0-9._-]{0,63}
version  := SemVer 2.0，规范形式不带前导 v
package  := "@" owner "/" slug
ref      := package [ "@" (version | "latest" | "next") ]
```

```text
@linjian/weekly-notes
@linjian/weekly-notes@1.2.0
@linjian/weekly-notes@latest
@linjian/weekly-notes@next
@linjian/weekly-notes@1.3.0-rc.1
yaji://yaji-local/@linjian/weekly-notes@1.2.0
```

规则：

- **必须带 owner 作用域**，不支持无作用域的全局包名，避免抢注与冒名。
- `owner` 使用现有 username，大小写不敏感、存储小写；username 应保持不变，若必须改则需别名表，否则旧引用失效。
- `slug` 为 ASCII 小写；作品标题可中文，自动由标题生成：
  - ASCII 标题直接转小写、空格/标点转 `-`；
  - 中文按**内置离线拼音词典**转写，去声调、小写、分隔为 `-`，`ü` 统一写作 `v`；混合文本保留 ASCII 部分。
  - 多音字取词典默认读音；作者可在**首次发布前**修改，也可在编辑时手动覆盖。
  - 中文示例：`周报速写` → `zhou-bao-su-xie`，`城市索引` → `cheng-shi-suo-yin`，`AI 周报` → `ai-zhou-bao`。
- **重名检测**：同一 owner 内 `lower(slug)` 唯一；自动生成冲突时依次追加 `-2`、`-3`…，仍冲突则追加 4 位短哈希；超过 64 字符在词边界截断。不同 owner 可同名；作品标题可重复，不阻断。
- 检测范围包括现有作品、`work_slug_aliases` 与墓碑名；与保留名冲突时返回可用建议。
- 拼音词典/库随服务端离线发布并固定版本，不在运行时联网或按标题下载；词典升级导致候选变化时只提示，不静默改名。实现建议使用成熟 Go 拼音库（如 `github.com/mozillazg/go-pinyin`）并 vendor 到仓库，词典版本随离线发行包固定。
- 保留作用域：`@yaji`、`@admin`、`@system`、`@official`；保留 slug 仅用于平台页面，不分配给用户包。
- 包名与版本均大小写不敏感去重；API 路径用 `/api/packages/{owner}/{slug}`，不直接拼 `@`。

### 0.3 版本与 dist-tags

| 引用 | 解析 |
|---|---|
| `@owner/slug` | 同 `@latest` |
| `@owner/slug@latest` | 最新正式版（`default_version_id`），**永不包括预发布** |
| `@owner/slug@next` | 最新预发布版本；没有则 `404 no_prerelease` |
| `@owner/slug@1.2.0` | 精确版本，不回落 |
| `@owner/slug@1.3.0-rc.1` | 精确预发布版本 |

- `latest` 与 `next` 自动维护，**不开放手动 dist-tag**；后续如需自定义标签另议。
- 没有正式版时 `latest` 返回 `404 no_stable_version`；预发布仍可通过 `next` 或精确版本获取。
- 生成的安装指引必须写**精确版本 + 摘要**，不得写 `latest`/`next`；标签只用于浏览与解析。
- 输入 `v1.2.0` 规范化为 `1.2.0`；展示可带 `v`。构建元数据保留但不参与优先级比较。

### 0.4 不可变、改名与删除

- `slug` 仅在**首次发布版本之前**可改；首次发布后不可改。展示标题、简介、标签可改。
- 作品改名不改变包名；否则 Agent 的固定引用会指向另一个包。
- 例外改名只用于迁移/安全处置：旧包名进入别名表，重定向 90 天；不静默把旧包名分配给其他作品。
- 解析旧 slug 时返回 308 或 JSON `redirectedTo` + 新包引用；Agent 必须使用 canonical 包名继续，不缓存旧名。
- 删除作品后包名进入墓碑期（建议 90 天，可配置），期间不可被他人复用；管理员可提前释放。

### 0.5 清单文件 `yaji-package.json`

- 可选：简单单文件上传由服务端自动生成；复杂包可随源提供，服务端校验后作为该版本的雅集声明。
- 原生清单仍是格式权威（`SKILL.md`、MCP `server.json`、插件 manifest 等）；`yaji-package.json` 只补充雅集侧身份、入口、依赖与权限。
- 必填：`name`、`version`、`kind`；`kind` 取 `skill|site|doc|prompt|mcp|plugin|bundle`，`doc` 可带 `docSubtype: single|collection`；其余可选。
- 校验：`name` 必须等于 `@owner/slug`；`version` 必须等于发布版本；`kind` 必须等于作品类型；`entry` 必须在文件清单内；`files` 由服务端计算，作者声明只作提示。
- 分发：服务端生成确定性 tarball，清单返回 `dist: {sha256,size,format}`；作者不能自定义 tarball 字节或摘要。
- 版权与协议：可选 `license`（SPDX ID / `custom` / `all-rights-reserved` / `unspecified`）与 `copyright`（`holder`、`years`、`notice`）；服务端同时从 `LICENSE*`、`COPYING*`、`NOTICE`、`COPYRIGHT`、SPDX 头和原生清单自动发现；冲突时**以作者手动选择为准**，记录冲突证据，原始文件保留。规则见 [publish-model-redesign.md](publish-model-redesign.md) §3.3.8。
- `dependencies.yaji` 只接受固定版本引用，首版不支持范围求解；外部依赖单独声明，不自动安装。
- 禁止或忽略 `scripts`、`postinstall` 等生命周期脚本；平台永不执行包脚本。
- `repository` 可声明来源；私有地址仅在所有者/管理员视图显示。

### 0.6 解析接口

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/packages/{owner}/{slug}` | 包元数据、latest/next、版本列表 |
| GET | `/api/packages/availability?slug=...` | 首次发布前检查 slug 可用性并返回建议（重名/保留名/墓碑） |
| GET | `/api/packages/{owner}/{slug}/{versionOrTag}` | 解析精确版本或标签 |
| GET | `/api/packages/{owner}/{slug}/{version}/dist.tarball` | 获取固定版本包（票据） |
| MCP | `yaji_get_package` / `yaji_resolve_package` | Agent 解析与取包 |
| MCP | `yaji_get_work` 接受 `packageRef` | 兼容现有作品读取 |

解析结果包含 `package`、`version`、`versionId`、`prerelease`、`digest`、`integrity`、`dist`、`tarballUrl`、`license`、`licenseSource`、`copyright`、`licenseConflict`；不包含私有来源或凭据。

### 0.7 已确认（2026-11-30）

1. 包名采用 **owner 作用域** `@owner/slug`，不支持全局无作用域包名。
2. 首次发布后 `slug` **不可改名**；异常改名只走别名重定向。
3. dist-tag 只保留自动 `latest` / `next`，不开放自定义标签。
4. 中文标题采用**拼音转换**生成 slug，并做**重名检测**；冲突自动加数字后缀，作者可在首次发布前修改（本轮由“短 ID 回退”调整为拼音）。
5. 清单文件名使用 `yaji-package.json`，简单上传可自动生成。

## 1. 原生制品与雅集声明分开

雅集是发现社区，也是版本化的制品注册仓。**原生规范决定制品如何被使用，雅集声明决定它如何被查找、引用、分发和核对。** 雅集不重写原生清单，不创造另一种 Skill 或插件格式。发布者可以随源提供雅集声明，也可以上传或从 Git 导入后，由雅集从原生清单预填、发布者或其 Agent 确认。每个已发布版本都保存可机器读取的声明；雅集声明若与原生格式中的使用条件冲突，提示发布者解决，不静默覆盖。用户可单独获取原生制品；雅集导出包随附该版声明，脱离原站仍可检查来源、版本和条件。

| 类型 | 首版采用的约定 |
|---|---|
| Skill | 按 [Agent Skills 规范][skills]校验 `SKILL.md` 与包结构；目标客户端和实测结果另列。 |
| MCP / 连接器 | 采用 [MCP Registry 的描述格式][mcp]记录本地分发包或远程端点。锁定的是连接描述或明确随包分发的文件，不是远程服务行为；内网端点不需要登记到官方 Registry。 |
| 插件 | 按声明的原生格式校验，支持范围以 Claude Code 和 Codex CLI 验收为准。可采用[面向多客户端的 Agent Plugins 规范][plugins]；特定客户端的格式分别遵循[Claude Code][claude]或 [Codex][codex] 文档，不能仅凭格式合规标记为跨客户端兼容。 |
| 提示词、静态网页、文档和图片 | 允许原文或原件发布。提示词声明输入，网页标记已构建的预览入口，文档和图片标记格式与主文件；不为一个 PDF 或一段提示词强制创建插件工程。 |
| 文档集 | 多个文档的 ZIP/包归 `doc/collection`；有 `README.md`/`index.md`/`index.html` 时作为主文档，否则生成文档目录；不强制主文件。 |
| 文件包 | 无明确文档/网页/Skill/MCP/插件语义的混合二进制/多文件包归 `bundle`；只提供文件清单与下载，不执行内容。 |

雅集**不要求用户先选类型**：类型由 `yaji-package.json`、原生标识文件和文件构成自动判定，规则见 [publish-model-redesign.md](publish-model-redesign.md) §3.3.7；用户只在歧义时回答一个最小问题，并可修正识别结果。

不符合所声明规范的包不能标成可安装制品；不因格式能解析就认定兼容、安全或已实测。能否改作普通附件，仍须按附件自身的格式和发布规则检查。

实现时固定各类型接受的规范及校验器版本，随离线包提供。包内或声明中的 `$schema` 是识别信息，验证不应在运行时按作者给的地址联网下载。Web 内置样例只用于显示与交互，不是格式校验结果。

## 2. 声明要回答什么

- **它是谁、是哪一版。** 实例、命名空间、包名、发布版本与原生制品的内容摘要。作品展示名可以改，不能使已有引用指向另一个包。同一包的已发布版本及其声明不可覆盖，默认版本（`latest`）不是固定引用。可安装制品的雅集版本采用 SemVer 2.0；原生版本若有则原样保留并注明对应关系。声明格式可单独演进，与制品版本不是一回事。
- **怎么用、需要什么。** 制品类型、原生格式、入口、支持的客户端、运行和网络条件、需要用户提供的配置项、实际依赖与许可。作者声明、平台校验和场景实测分开；凭据只声明需求，不保存真实值。可见性、是否允许 Fork、撤回或精选是可变的实例状态，不跟原件写死。
- **哪些关系会影响安装。** 必需依赖和可选依赖分开；雅集依赖以实例、包和固定版本引用，Python/Node、外部包源、模型或远程服务另列为运行条件或外部依赖。把「没有依赖」和「依赖还不清楚」分开。网页「由某 Skill 制作」、演示、推荐和 Fork 来源只是关联，不会被自动下载或安装。

## 3. 首版到哪里，哪些以后做

[npm 的包声明][npm]与[安装锁定结果][npm-lock]分开。雅集首版先做**注册、校验和按版本取包**：读取声明，检查直接引用的固定版雅集依赖，让 Agent 能说明哪些可取、缺失、不可访问或已知不兼容。必要依赖不可用时明确报告阻塞，不换同名包、不默默连公网。是否启用或运行仍由用户委托及客户端权限决定。

**公开与离线边界：** 首版建议公开的可安装制品只引用公开的必需雅集包；私有引用不出现在公开声明或安装指引里。依赖后来转私或被撤回，标明不可用，不自动换版本。需要外部服务授权可以如实声明，不算可直接调用；需要出公网也不标为可离线。只有所需制品、环境与依赖确实可在内网取得或已预载，才算通过离线验证。

**后续再做**版本范围求解、传递依赖解析、锁定文件以及多包安装、升级和卸载的编排。已有的单包使用仍按委托执行。首版不替代 npm、pip，也不因发布而后台运行制品。

**与 Fork 的关系：** 新副本有自己的雅集包身份，保留原作和固定版本的来源；原生文件和依赖声明按所选版本快照。Fork 不复制整个依赖树，也不授予访问原作、私有依赖或远程服务的权限。

**一条验收场景：** 让 Agent 发现某个周报 Skill 的固定版。它能在下载前读到支持的客户端与依赖，获取该版原生包并核对摘要；断公网后，缺少某个依赖时报告具体缺项而不是另找替代。另上传一个单文件 PDF，确认作者不用写清单也能发布，而 Agent 仍能识别格式和固定版本。

[skills]: https://agentskills.io/specification
[mcp]: https://github.com/modelcontextprotocol/registry/blob/main/docs/reference/server-json/generic-server-json.md
[plugins]: https://agent-plugins.org/specification
[claude]: https://code.claude.com/docs/en/plugins/manifest-reference
[codex]: https://developers.openai.com/plugins/build/plugins
[npm]: https://docs.npmjs.com/cli/configuring-npm/package-json/
[npm-lock]: https://docs.npmjs.com/cli/v11/configuring-npm/package-lock-json/
