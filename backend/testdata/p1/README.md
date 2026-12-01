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
