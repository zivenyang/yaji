# 内置协议文本来源说明（legaldoc/spdx_texts）

本目录的 `*.txt` 是 SPDX License List 的协议原文（纯文本版本），用于离线归一化指纹匹配，
运行时不会联网下载协议文本。

- 来源：SPDX License List Data 仓库 <https://github.com/spdx/license-list-data> 的 `text/` 目录
- 获取方式：`https://raw.githubusercontent.com/spdx/license-list-data/main/text/<ID>.txt`
  （GPL-2.0 / GPL-3.0 / AGPL-3.0 / LGPL-2.1 使用 SPDX 现行 ID `*-only` 的文本文件，
  仓库内文件名按雅集内置 ID 命名）
- 获取日期：2026-12-01
- 内容未做改写；仅在匹配时对空白、大小写、版权行做归一化，原始文件逐字节保留在仓库内。

## 内置协议清单（13 种）

| 雅集 license ID | 文件 | SPDX 页面 |
|---|---|---|
| AGPL-3.0 | AGPL-3.0.txt | https://spdx.org/licenses/AGPL-3.0.html |
| Apache-2.0 | Apache-2.0.txt | https://spdx.org/licenses/Apache-2.0.html |
| BSD-2-Clause | BSD-2-Clause.txt | https://spdx.org/licenses/BSD-2-Clause.html |
| BSD-3-Clause | BSD-3-Clause.txt | https://spdx.org/licenses/BSD-3-Clause.html |
| CC-BY-4.0 | CC-BY-4.0.txt | https://spdx.org/licenses/CC-BY-4.0.html |
| CC0-1.0 | CC0-1.0.txt | https://spdx.org/licenses/CC0-1.0.html |
| GPL-2.0 | GPL-2.0.txt | https://spdx.org/licenses/GPL-2.0.html |
| GPL-3.0 | GPL-3.0.txt | https://spdx.org/licenses/GPL-3.0.html |
| ISC | ISC.txt | https://spdx.org/licenses/ISC.html |
| LGPL-2.1 | LGPL-2.1.txt | https://spdx.org/licenses/LGPL-2.1.html |
| MIT | MIT.txt | https://spdx.org/licenses/MIT.html |
| MPL-2.0 | MPL-2.0.txt | https://spdx.org/licenses/MPL-2.0.html |
| Unlicense | Unlicense.txt | https://spdx.org/licenses/Unlicense.html |

## 说明

- 协议文本的著作权归各协议发布方；本仓库仅内置原文用于离线识别与展示，不改写、不重新许可。
- 全文本总大小约 180 KiB，随二进制离线发布。
- 升级协议文本必须更新本文件（来源、日期、清单），并保证指纹匹配测试仍能命中。
- `GPL-2.0` 等是 SPDX 已弃用 ID 的简写；匹配时也会识别 `GPL-2.0-only`、`GPL-2.0-or-later`
  等别名并归一到内置 ID（首版不做复杂 SPDX 表达式）。
