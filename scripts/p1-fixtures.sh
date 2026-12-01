#!/usr/bin/env bash
# =============================================================================
# 用途：离线、可重复生成雅集 P1 验收夹具（backend/testdata/p1/）。
#
# 覆盖 P1 验收矩阵（docs/publish-model-p1-plan.md §2 验收样本、
# docs/publish-model-redesign.md §8.2）要求的样本：
#   - single-html          单个自包含 HTML（预发布样本载体）
#   - static-site          简单相对路径静态站（ZIP 内含一层目录）
#   - doc-collection       多文档 ZIP，无 README/index 主文件
#   - site-root-index      ZIP 根目录直接含 index.html 的网页
#   - mixed-bundle         混合二进制/多文件包，无文档语义
#   - licenses/mit         MIT LICENSE + package.json(license=MIT)，双证据
#   - licenses/custom      无法匹配 SPDX 的自定义 LICENSE
#   - licenses/conflict    package.json 声明 MIT + LICENSE 实际 Apache-2.0
#   - prerelease           预发布版本元数据与 @latest/@next 期望样本
#
# 依赖：bash、zip、unzip、shasum；不联网、不调用 Go/Node。
# 生成物：backend/testdata/p1/（脚本会先清空该目录再重建，可重复执行）。
#   - 源目录保留（便于人工查看）
#   - zips/*.zip 为确定性 ZIP：文件按路径排序、mtime 固定为 2026-01-01T00:00:00Z、
#     权限归一（文件 0644、可执行文件 0755、目录 0755），zip -X 去除额外字段；
#     同一脚本重复执行得到的 SHA-256 相同（脚本自检会验证）。
#   - fixtures.json 为机器可读索引（e2e 与各 owner 使用）
#
# 用法：
#   bash scripts/p1-fixtures.sh           # 生成/刷新夹具
#   bash scripts/p1-fixtures.sh --check   # 复核已生成夹具与脚本是否一致（不一致非零）
#   bash scripts/p1-fixtures.sh --list    # 列出夹具索引（不写盘）
#
# 写入边界：只写 backend/testdata/p1/，不触碰生产代码与其他目录。
# =============================================================================
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
OUT="$ROOT/backend/testdata/p1"
FIXED_MTIME="202601010000" # UTC 2026-01-01 00:00:00，确定性 ZIP 的时间基准
MODE="generate"

usage() {
  sed -n '2,30p' "$0" | sed 's/^# \{0,1\}//'
}

while (($# > 0)); do
  case "$1" in
    --check) MODE="check" ;;
    --list) MODE="list" ;;
    -h | --help) usage; exit 0 ;;
    *) echo "未知参数：$1" >&2; usage >&2; exit 2 ;;
  esac
  shift
done

command -v zip >/dev/null 2>&1 || { echo "缺少 zip 命令" >&2; exit 1; }
command -v unzip >/dev/null 2>&1 || { echo "缺少 unzip 命令" >&2; exit 1; }
command -v shasum >/dev/null 2>&1 || { echo "缺少 shasum 命令" >&2; exit 1; }

# 目录守卫：只允许清理固定的 backend/testdata/p1。
guard_out() {
  local resolved
  resolved="$(cd "$(dirname "$OUT")" 2>/dev/null && pwd)/$(basename "$OUT")"
  if [[ "$resolved" != "$ROOT/backend/testdata/p1" || "$ROOT" == "/" ]]; then
    echo "拒绝写入意外路径：$resolved" >&2
    exit 1
  fi
}

sha256_file() { shasum -a 256 "$1" | awk '{print $1}'; }

# 临时目录清理：全局变量避免函数内 local 在 EXIT trap 时已失效。
CLEANUP_DIR=""
cleanup() {
  if [[ -n "$CLEANUP_DIR" && -d "$CLEANUP_DIR" ]]; then rm -rf -- "$CLEANUP_DIR"; fi
  return 0
}
trap cleanup EXIT

# 归一化目录内文件 mtime 与权限，保证 ZIP 确定性。
normalize_tree() {
  local dir="$1"
  (cd "$dir" && find . -type d -exec chmod 0755 {} +)
  (cd "$dir" && find . -type f ! -perm -u+x -exec chmod 0644 {} +)
  (cd "$dir" && find . -type f -perm -u+x -exec chmod 0755 {} +)
  (cd "$dir" && TZ=UTC find . -exec touch -t "$FIXED_MTIME" {} +)
}

# make_zip <源目录> <输出 zip>：从目录根部打包（顶层文件在 ZIP 根，不额外包一层）。
make_zip() {
  local src="$1" dest="$2"
  normalize_tree "$src"
  mkdir -p "$(dirname "$dest")"
  rm -f "$dest"
  # 文件按路径排序后从 stdin 传入（zip -@），条目顺序与目录枚举顺序无关，跨机器可复现。
  (cd "$src" && find . -type f | sed 's|^\./||' | LC_ALL=C sort | TZ=UTC zip -X -q -9 "$dest" -@)
}

write_readme() {
  cat >"$OUT/README.md" <<'EOF'
# P1 验收夹具（自动生成，勿手改）

由 `scripts/p1-fixtures.sh` 生成；重复执行结果一致。ZIP 的 mtime/权限/排序已归一，
因此同一脚本生成的 `zips/*.zip` SHA-256 稳定。机器可读索引见 `fixtures.json`。

| 夹具 | 形态 | 预期识别/行为 |
|---|---|---|
| `single-html/hello.html` | 单 HTML 文件 | `site`；自包含，仅包内资源 |
| `zips/static-site.zip` | ZIP（内含 `static-site/` 一层目录） | `site`；相对路径静态站，根目录含 `index.html` |
| `zips/doc-collection.zip` | ZIP（根为 `docs/`、`notes/`） | `doc/collection`；无 README/index 主文件，可发布并生成目录 |
| `zips/site-root-index.zip` | ZIP（根直接含 `index.html`） | `site`；根 `index.html` 即网页入口 |
| `zips/mixed-bundle.zip` | ZIP（二进制 + 配置 + 可执行脚本） | `bundle`；无文档语义，仅文件清单与下载 |
| `licenses/mit/LICENSE` + `zips/license-mit.zip` | LICENSE + package.json | SPDX `MIT`；证据指向 `LICENSE` 与 `package.json` 两个文件 |
| `licenses/custom/LICENSE` + `zips/license-custom.zip` | 自定义 LICENSE | `kind=custom`；不冒充 MIT/Apache，保留原文 |
| `licenses/conflict/` + `zips/license-conflict.zip` | 清单 MIT + LICENSE Apache-2.0 | `licenseConflict=true`；未确认前公开发布 409；手动选择优先且原文保留 |
| `prerelease/metadata.json` | JSON | `@latest`/`@next`/默认版本期望；含仅预发布场景 |
| `prerelease/version-sample.json` | JSON | 预发布版本创建样本（`1.3.0-beta.1`） |

## 使用示例

```bash
bash scripts/p1-fixtures.sh                    # 生成
bash scripts/p1-fixtures.sh --check            # 校验已生成文件与脚本一致
curl -b cookies -H "X-CSRF-Token: $CSRF" \
  -F semver=1.0.0 -F notes=夹具 -F artifact=@backend/testdata/p1/zips/doc-collection.zip \
  http://127.0.0.1:8088/api/works/$WORK/versions
```

## 边界

- 只用于测试与验收；不含真实凭据、私有来源、生产数据。
- `conflict` 夹具的 Apache-2.0 文本仅用于协议识别测试，版权行按样本声明。
EOF
}

generate() {
  guard_out
  rm -rf -- "$OUT"
  mkdir -p "$OUT"

  # ---------- 1. 单个自包含 HTML ----------
  mkdir -p "$OUT/single-html"
  cat >"$OUT/single-html/hello.html" <<'EOF'
<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>P1 单 HTML 夹具</title>
  <style>
    body{font-family:system-ui,sans-serif;margin:2rem;line-height:1.6}
    .card{border:1px solid #ddd;border-radius:8px;padding:1rem;max-width:40rem}
    button{cursor:pointer}
  </style>
</head>
<body>
  <main class="card">
    <h1>P1 单 HTML 夹具</h1>
    <p>该页面自包含：CSS/JS 内联，仅使用包内资源，无外部请求。</p>
    <p id="hits">点击次数：0</p>
    <button id="hit" type="button">点我</button>
  </main>
  <script>
    (function () {
      var n = 0;
      document.getElementById('hit').addEventListener('click', function () {
        n += 1;
        document.getElementById('hits').textContent = '点击次数：' + n;
      });
    })();
  </script>
</body>
</html>
EOF

  # ---------- 2. 简单相对路径静态站（ZIP 内一层目录） ----------
  mkdir -p "$OUT/static-site/assets" "$OUT/static-site/pages"
  cat >"$OUT/static-site/index.html" <<'EOF'
<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8">
  <title>静态站首页</title>
  <link rel="stylesheet" href="assets/style.css">
</head>
<body>
  <header><h1>静态站首页</h1></header>
  <nav><a href="pages/about.html">关于</a></nav>
  <main><p>所有资源使用相对路径，仅依赖包内文件。</p></main>
  <script src="assets/app.js"></script>
</body>
</html>
EOF
  cat >"$OUT/static-site/pages/about.html" <<'EOF'
<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8">
  <title>关于本站</title>
  <link rel="stylesheet" href="../assets/style.css">
</head>
<body>
  <h1>关于本站</h1>
  <p><a href="../index.html">返回首页</a></p>
</body>
</html>
EOF
  cat >"$OUT/static-site/assets/style.css" <<'EOF'
body { font-family: system-ui, sans-serif; margin: 2rem; }
header h1 { color: #334155; }
nav a { margin-right: 1rem; }
EOF
  cat >"$OUT/static-site/assets/app.js" <<'EOF'
document.addEventListener('DOMContentLoaded', function () {
  var el = document.querySelector('main p');
  if (el) { el.setAttribute('data-ready', 'true'); }
});
EOF

  # ---------- 3. 多文档 ZIP：无 README/index 主文件 ----------
  mkdir -p "$OUT/doc-collection/docs/guide" "$OUT/doc-collection/docs/reference" "$OUT/doc-collection/notes"
  cat >"$OUT/doc-collection/docs/guide/01-introduction.md" <<'EOF'
# 简介

这是多文档文档集的第一篇；仓库内没有 README.md、index.md 或 index.html，
因此不应存在唯一主文件，服务端应生成文档目录。
EOF
  cat >"$OUT/doc-collection/docs/guide/02-install.md" <<'EOF'
# 安装

1. 取得固定版本 tarball
2. 核对 `dist_sha256`
3. 解压并阅读文档
EOF
  cat >"$OUT/doc-collection/docs/reference/api.md" <<'EOF'
# API 参考

- `GET /api/works/{workId}`：作品详情
- `GET /api/packages/{owner}/{slug}/{version}`：解析固定版本
EOF
  cat >"$OUT/doc-collection/notes/meeting-notes.md" <<'EOF'
# 会议记录

- 决定：多文档无主文件仍可发布，展示目录而非伪造主文档。
EOF

  # ---------- 4. ZIP 根目录 index.html ----------
  mkdir -p "$OUT/site-root-index/assets" "$OUT/site-root-index/pages"
  cat >"$OUT/site-root-index/index.html" <<'EOF'
<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8">
  <title>根目录网页</title>
  <link rel="stylesheet" href="assets/site.css">
</head>
<body>
  <main>
    <h1>根目录 index.html</h1>
    <p>该 ZIP 的根目录直接含 index.html，应被识别为网页（site）。</p>
    <a href="pages/guide.html">指南</a>
  </main>
</body>
</html>
EOF
  cat >"$OUT/site-root-index/assets/site.css" <<'EOF'
body { font-family: system-ui, sans-serif; background: #f8fafc; margin: 2rem; }
h1 { color: #0f172a; }
EOF
  cat >"$OUT/site-root-index/pages/guide.html" <<'EOF'
<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><title>指南</title></head>
<body><h1>指南</h1><p><a href="../index.html">返回首页</a></p></body></html>
EOF

  # ---------- 5. 混合二进制 bundle ----------
  mkdir -p "$OUT/mixed-bundle/bin" "$OUT/mixed-bundle/data" "$OUT/mixed-bundle/config"
  cat >"$OUT/mixed-bundle/bin/convert.sh" <<'EOF'
#!/usr/bin/env bash
# 夹具内的示例可执行文件（平台永不执行包脚本，仅用于文件清单/权限校验）。
set -euo pipefail
input="${1:?用法: convert.sh <file>}"
printf 'converted: %s\n' "$input"
EOF
  chmod 0755 "$OUT/mixed-bundle/bin/convert.sh"
  # 确定性二进制样本：固定魔数 + 0..255 字节。
  {
    printf 'P1BUNDLE\000'
    i=0
    while ((i < 256)); do
      printf "\\$(printf '%03o' "$i")"
      i=$((i + 1))
    done
  } >"$OUT/mixed-bundle/data/sample.bin"
  cat >"$OUT/mixed-bundle/config/app.toml" <<'EOF'
[app]
name = "mixed-bundle-fixture"
mode = "offline"
EOF
  cat >"$OUT/mixed-bundle/README.txt" <<'EOF'
混合包夹具：包含二进制、配置与可执行脚本，没有 README.md/index，不构成文档语义，
应识别为 bundle（仅提供文件清单与下载，不执行内容）。
EOF

  # ---------- 6. MIT LICENSE（LICENSE + package.json 双证据） ----------
  mkdir -p "$OUT/licenses/mit"
  cat >"$OUT/licenses/mit/LICENSE" <<'EOF'
MIT License

Copyright (c) 2026 林见

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
EOF
  cat >"$OUT/licenses/mit/package.json" <<'EOF'
{
  "name": "mit-license-fixture",
  "version": "1.0.0",
  "license": "MIT",
  "description": "P1 协议自动发现夹具：LICENSE 与 package.json 均为 MIT。"
}
EOF
  cat >"$OUT/licenses/mit/content.md" <<'EOF'
# MIT 协议夹具

该包同时包含 MIT `LICENSE` 文件与 `package.json` 的 `license: MIT` 字段；
自动发现应得到 `MIT`，证据指向两个文件，且原始 `LICENSE` 保留在包内。
EOF

  # ---------- 7. 自定义 LICENSE ----------
  mkdir -p "$OUT/licenses/custom"
  cat >"$OUT/licenses/custom/LICENSE" <<'EOF'
雅集内部使用许可 v1.0

Copyright (c) 2026 林见。保留所有权利。

1. 仅限获得授权的内网环境使用本作品及其文件。
2. 不得对外分发、转售或以本作品为基础提供商业服务。
3. 本许可未经 OSI 认证，不属于 MIT、Apache-2.0 或其他 SPDX 标准协议。

THE WORK IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND.
EOF
  cat >"$OUT/licenses/custom/content.md" <<'EOF'
# 自定义协议夹具

`LICENSE` 为自定义文本，无法匹配 SPDX 标准协议；服务端应标记 `kind=custom`，
展示文件与首段标题，不冒充 MIT/Apache，作者手动确认后才可发布。
EOF

  # ---------- 8. 协议冲突：package.json MIT + LICENSE Apache-2.0 ----------
  mkdir -p "$OUT/licenses/conflict"
  cat >"$OUT/licenses/conflict/package.json" <<'EOF'
{
  "name": "license-conflict-fixture",
  "version": "1.0.0",
  "license": "MIT",
  "description": "P1 协议冲突夹具：清单声明 MIT，但 LICENSE 文件为 Apache-2.0。"
}
EOF
  cat >"$OUT/licenses/conflict/LICENSE" <<'EOF'
                                 Apache License
                           Version 2.0, January 2004
                        http://www.apache.org/licenses/

   TERMS AND CONDITIONS FOR USE, REPRODUCTION, AND DISTRIBUTION

   1. Definitions.

      "License" shall mean the terms and conditions for use, reproduction,
      and distribution as defined by Sections 1 through 9 of this document.

      "Licensor" shall mean the copyright owner or entity authorized by
      the copyright owner that is granting the License.

      "Legal Entity" shall mean the union of the acting entity and all
      other entities that control, are controlled by, or are under common
      control with that entity. For the purposes of this definition,
      "control" means (i) the power, direct or indirect, to cause the
      direction or management of such entity, whether by contract or
      otherwise, or (ii) ownership of fifty percent (50%) or more of the
      outstanding shares, or (iii) beneficial ownership of such entity.

      "You" (or "Your") shall mean an individual or Legal Entity
      exercising permissions granted by this License.

      "Source" form shall mean the preferred form for making modifications,
      including but not limited to software source code, documentation
      source, and configuration files.

      "Object" form shall mean any form resulting from mechanical
      transformation or translation of a Source form, including but
      not limited to compiled object code, generated documentation,
      and conversions to other media types.

      "Work" shall mean the work of authorship, whether in Source or
      Object form, made available under the License, as indicated by a
      copyright notice that is included in or attached to the work
      (an example is provided in the Appendix below).

      "Derivative Works" shall mean any work, whether in Source or Object
      form, that is based on (or derived from) the Work and for which the
      editorial revisions, annotations, elaborations, or other modifications
      represent, as a whole, an original work of authorship.

   2. Grant of Copyright License. Subject to the terms and conditions of
      this License, each Contributor hereby grants to You a perpetual,
      worldwide, non-exclusive, no-charge, royalty-free, irrevocable
      copyright license to reproduce, prepare Derivative Works of,
      publicly display, publicly perform, sublicense, and distribute the
      Work and such Derivative Works in Source or Object form.

   3. Grant of Patent License. Subject to the terms and conditions of
      this License, each Contributor hereby grants to You a perpetual,
      worldwide, non-exclusive, no-charge, royalty-free, irrevocable
      (except as stated in this section) patent license to make, have made,
      use, offer to sell, sell, import, and otherwise transfer the Work.

   4. Redistribution. You may reproduce and distribute copies of the
      Work or Derivative Works thereof in any medium, with or without
      modifications, and in Source or Object form, provided that You
      meet the following conditions:

      (a) You must give any other recipients of the Work or
          Derivative Works a copy of this License; and

      (b) You must cause any modified files to carry prominent notices
          stating that You changed the files; and

      (c) You must retain, in the Source form of any Derivative Works
          that You distribute, all copyright, patent, trademark, and
          attribution notices from the Source form of the Work.

   5. Submission of Contributions. Unless You explicitly state otherwise,
      any Contribution intentionally submitted for inclusion in the Work
      by You to the Licensor shall be under the terms and conditions of
      this License, without any additional terms or conditions.

   6. Trademarks. This License does not grant permission to use the trade
      names, trademarks, service marks, or product names of the Licensor.

   7. Disclaimer of Warranty. Unless required by applicable law or
      agreed to in writing, Licensor provides the Work (and each
      Contributor provides its Contributions) on an "AS IS" BASIS,
      WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or
      implied, including, without limitation, any warranties or conditions
      of TITLE, NON-INFRINGEMENT, MERCHANTABILITY, or FITNESS FOR A
      PARTICULAR PURPOSE.

   8. Limitation of Liability. In no event and under no legal theory,
      whether in tort (including negligence), contract, or otherwise,
      unless required by applicable law (such as deliberate and grossly
      negligent acts) or agreed to in writing, shall any Contributor be
      liable to You for damages.

   9. Accepting Warranty or Additional Liability. While redistributing
      the Work or Derivative Works thereof, You may choose to offer,
      and charge a fee for, acceptance of support, warranty, indemnity,
      or other liability obligations and/or rights consistent with this
      License. However, in accepting such obligations, You may act only
      on Your own behalf and on Your sole responsibility.

   END OF TERMS AND CONDITIONS

   Copyright 2026 林见

   Licensed under the Apache License, Version 2.0 (the "License");
   you may not use this file except in compliance with the License.
   You may obtain a copy of the License at

       http://www.apache.org/licenses/LICENSE-2.0

   Unless required by applicable law or agreed to in writing, software
   distributed under the License is distributed on an "AS IS" BASIS,
   WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
   See the License for the specific language governing permissions and
   limitations under the License.
EOF
  cat >"$OUT/licenses/conflict/content.md" <<'EOF'
# 协议冲突夹具

该包同时包含：
- `package.json` 的 `license: "MIT"`
- `LICENSE` 文件（Apache-2.0 文本）

公开发布前应返回 `409 legal_confirmation_required` / `license_conflict` 并并列展示候选；
作者手动选择后以 `source=user` 为准，原始 `LICENSE` 文件保留在包内。
EOF

  # ---------- 9. 预发布元数据样本 ----------
  mkdir -p "$OUT/prerelease"
  cat >"$OUT/prerelease/version-sample.json" <<'EOF'
{
  "purpose": "P1 预发布版本创建样本：用于 create_version 的 prerelease/license/copyright 参数",
  "semver": "1.3.0-beta.1",
  "prerelease": true,
  "notes": "预发布样本：不改变 @latest，只出现在 @next。",
  "license": {"kind": "spdx", "id": "MIT"},
  "copyright": {"holder": "林见", "years": "2026", "notice": "© 2026 林见"},
  "artifact": "backend/testdata/p1/single-html/hello.html"
}
EOF
  cat >"$OUT/prerelease/metadata.json" <<'EOF'
{
  "purpose": "预发布版本元数据样本：@latest/@next 与默认版本计算期望（SemVer 2.0）",
  "versions": [
    {"semver": "1.1.0", "prerelease": false, "stable": true},
    {"semver": "1.2.0", "prerelease": false, "stable": true},
    {"semver": "1.3.0-beta.1", "prerelease": true, "stable": false},
    {"semver": "1.3.0-rc.1", "prerelease": true, "stable": false},
    {"semver": "1.3.0", "prerelease": false, "stable": true}
  ],
  "cases": [
    {
      "name": "只有正式版",
      "published": ["1.1.0", "1.2.0"],
      "defaultVersion": "1.2.0",
      "latest": "1.2.0",
      "next": null
    },
    {
      "name": "发布预发布后 latest 不变",
      "published": ["1.2.0", "1.3.0-beta.1"],
      "defaultVersion": "1.2.0",
      "latest": "1.2.0",
      "next": "1.3.0-beta.1"
    },
    {
      "name": "发布正式版后 latest 自动切换",
      "published": ["1.2.0", "1.3.0-beta.1", "1.3.0"],
      "defaultVersion": "1.3.0",
      "latest": "1.3.0",
      "next": "1.3.0-beta.1"
    },
    {
      "name": "仅预发布",
      "published": ["1.3.0-beta.1"],
      "defaultVersion": null,
      "latest": null,
      "latestError": "no_stable_version",
      "next": "1.3.0-beta.1"
    },
    {
      "name": "撤回默认正式版后回退",
      "published": ["1.1.0", "1.2.0", "1.3.0"],
      "withdrawn": ["1.3.0"],
      "defaultVersion": "1.2.0",
      "latest": "1.2.0"
    }
  ]
}
EOF

  # ---------- 10. 打包 ZIP（确定性） ----------
  # static-site：保留一层目录名，覆盖“ZIP 内含顶层目录”的上传形态。
  rm -rf "$OUT/zips"
  mkdir -p "$OUT/zips"
  tmp_site="$OUT/.tmp-static-site"
  rm -rf "$tmp_site"
  mkdir -p "$tmp_site"
  cp -R "$OUT/static-site" "$tmp_site/static-site"
  make_zip "$tmp_site" "$OUT/zips/static-site.zip"
  rm -rf "$tmp_site"

  make_zip "$OUT/doc-collection" "$OUT/zips/doc-collection.zip"
  make_zip "$OUT/site-root-index" "$OUT/zips/site-root-index.zip"
  make_zip "$OUT/mixed-bundle" "$OUT/zips/mixed-bundle.zip"
  make_zip "$OUT/licenses/mit" "$OUT/zips/license-mit.zip"
  make_zip "$OUT/licenses/custom" "$OUT/zips/license-custom.zip"
  make_zip "$OUT/licenses/conflict" "$OUT/zips/license-conflict.zip"

  # ---------- 11. 机器可读索引 ----------
  local doc_zip site_zip bundle_zip mit_zip custom_zip conflict_zip static_zip
  doc_zip="$(sha256_file "$OUT/zips/doc-collection.zip")"
  static_zip="$(sha256_file "$OUT/zips/static-site.zip")"
  site_zip="$(sha256_file "$OUT/zips/site-root-index.zip")"
  bundle_zip="$(sha256_file "$OUT/zips/mixed-bundle.zip")"
  mit_zip="$(sha256_file "$OUT/zips/license-mit.zip")"
  custom_zip="$(sha256_file "$OUT/zips/license-custom.zip")"
  conflict_zip="$(sha256_file "$OUT/zips/license-conflict.zip")"

  cat >"$OUT/fixtures.json" <<EOF
{
  "generatedBy": "scripts/p1-fixtures.sh",
  "note": "mtime/权限/排序已归一，zips/*.zip 可重复生成且 SHA-256 稳定；sha256 为小写十六进制。",
  "fixtures": [
    {
      "name": "single-html",
      "type": "file",
      "path": "single-html/hello.html",
      "expected": {"kind": "site", "docSubtype": null, "notes": "自包含单 HTML，仅包内资源"}
    },
    {
      "name": "static-site",
      "type": "zip",
      "path": "zips/static-site.zip",
      "sha256": "$static_zip",
      "expected": {"kind": "site", "docSubtype": null, "notes": "ZIP 内一层 static-site/ 目录，相对路径资源"}
    },
    {
      "name": "doc-collection",
      "type": "zip",
      "path": "zips/doc-collection.zip",
      "sha256": "$doc_zip",
      "expected": {"kind": "doc", "docSubtype": "collection", "notes": "多文档且无 README/index 主文件"}
    },
    {
      "name": "site-root-index",
      "type": "zip",
      "path": "zips/site-root-index.zip",
      "sha256": "$site_zip",
      "expected": {"kind": "site", "docSubtype": null, "notes": "ZIP 根目录直接含 index.html"}
    },
    {
      "name": "mixed-bundle",
      "type": "zip",
      "path": "zips/mixed-bundle.zip",
      "sha256": "$bundle_zip",
      "expected": {"kind": "bundle", "docSubtype": null, "notes": "二进制+配置+脚本，无文档语义"}
    },
    {
      "name": "license-mit",
      "type": "zip",
      "path": "zips/license-mit.zip",
      "sha256": "$mit_zip",
      "expected": {"license": {"kind": "spdx", "id": "MIT"}, "licenseSource": "auto", "notes": "LICENSE 与 package.json 双证据"}
    },
    {
      "name": "license-custom",
      "type": "zip",
      "path": "zips/license-custom.zip",
      "sha256": "$custom_zip",
      "expected": {"license": {"kind": "custom"}, "licenseSource": "auto", "notes": "自定义协议不冒充 SPDX"}
    },
    {
      "name": "license-conflict",
      "type": "zip",
      "path": "zips/license-conflict.zip",
      "sha256": "$conflict_zip",
      "expected": {"licenseConflict": true, "licenseSource": "auto", "notes": "package.json MIT + LICENSE Apache-2.0；公开前需确认"}
    },
    {
      "name": "prerelease-metadata",
      "type": "json",
      "path": "prerelease/metadata.json",
      "expected": {"notes": "@latest 只指向正式版，@next 只指向预发布；见 cases"}
    },
    {
      "name": "prerelease-version-sample",
      "type": "json",
      "path": "prerelease/version-sample.json",
      "expected": {"semver": "1.3.0-beta.1", "prerelease": true}
    }
  ]
}
EOF

  write_readme
}

list_fixtures() {
  [[ -f "$OUT/fixtures.json" ]] || { echo "夹具尚未生成，先运行 bash scripts/p1-fixtures.sh" >&2; exit 1; }
  python3 - "$OUT/fixtures.json" <<'PY'
import json, sys
with open(sys.argv[1], encoding="utf-8") as fh:
    data = json.load(fh)
for item in data["fixtures"]:
    print(f'{item["name"]:<26} {item["path"]}')
PY
}

# 自检：两次生成到临时目录，比较文件清单与 SHA-256 是否一致。
self_check_repeatable() {
  local tmp
  tmp="$(mktemp -d)"
  CLEANUP_DIR="$tmp"
  # 用脚本自身生成到临时输出：通过复制脚本并替换 OUT 的方式不安全，改为直接比对当前生成结果。
  # 这里把 OUT 指向临时目录，调用同一 generate；用子 shell 覆盖 ROOT/OUT。
  (
    ROOT="$tmp/repo"
    OUT="$ROOT/backend/testdata/p1"
    mkdir -p "$ROOT/backend/testdata"
    # shellcheck disable=SC2034
    generate
    (cd "$OUT" && find . -type f | sort | while IFS= read -r f; do printf '%s  %s\n' "$(sha256_file "$f")" "$f"; done) >"$tmp/manifest-a.txt"
    generate
    (cd "$OUT" && find . -type f | sort | while IFS= read -r f; do printf '%s  %s\n' "$(sha256_file "$f")" "$f"; done) >"$tmp/manifest-b.txt"
  )
  if diff -q "$tmp/manifest-a.txt" "$tmp/manifest-b.txt" >/dev/null 2>&1; then
    echo "自检通过：两次生成的夹具 SHA-256 完全一致"
  else
    echo "自检失败：两次生成结果不一致" >&2
    diff "$tmp/manifest-a.txt" "$tmp/manifest-b.txt" >&2 || true
    exit 1
  fi
}

case "$MODE" in
  list)
    list_fixtures
    ;;
  check)
    [[ -d "$OUT" ]] || { echo "夹具目录不存在：${OUT}；先运行 bash scripts/p1-fixtures.sh" >&2; exit 1; }
    tmp="$(mktemp -d)"
    CLEANUP_DIR="$tmp"
    cp -R "$OUT" "$tmp/before"
    generate
    if diff -r "$tmp/before" "$OUT" >/dev/null 2>&1; then
      echo "校验通过：已生成夹具与脚本一致（${OUT}）"
    else
      echo "校验失败：已生成夹具与脚本不一致，差异如下（左=旧，右=新）：" >&2
      diff -r "$tmp/before" "$OUT" >&2 || true
      exit 1
    fi
    ;;
  generate)
    generate
    self_check_repeatable
    echo "已生成 P1 验收夹具：$OUT"
    echo "ZIP 摘要："
    (cd "$OUT" && shasum -a 256 zips/*.zip)
    echo "索引：backend/testdata/p1/fixtures.json（可用 bash scripts/p1-fixtures.sh --list 查看）"
    ;;
esac
