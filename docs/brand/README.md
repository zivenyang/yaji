# 雅集「聚八仙」· 品牌定版 v1.0.0

**定版日期：2026-11-30。** 这是后续 UI 的品牌基线，不是新版 UI 的视觉稿。本版锁定花标、字标、品牌色、口号和社区应用样张；产品页面与中性明暗主题不因定版而改变。

> **因AI相聚，共赴雅集**  
> 八花相聚，各有所作。

![雅集品牌定版图版：左为聚八仙与中英文字标，右为一枝两叶、白花围着粟金花蕊的琼花](identity.png)

## 从这里取用

| 你要做什么 | 用哪份资源 |
| --- | --- |
| 开始设计产品页面 | [UI 设计基础](ui-foundation.md)：页面用色、字号、组件状态、响应式与验收清单。 |
| 选 Logo、看规范 | 下方的[花标选用表](#花标怎么用)与[品牌用色](#纸墨与花谱)。网页直接用 `/brand/` 下的正式文件。 |
| 做品牌展陈或线下物料 | [品牌图版 SVG](identity.svg) · [琼花插画 SVG](../../web/public/brand/garden.svg)。花枝是插画，不替代花标。 |
| 做活动海报或作品封面 | [口号海报](examples/ai-gathering.html) · [一席新作](examples/open-studio.html) · [接写手记封面](examples/field-notes.svg)。 |
| 修改母版、核对或交接 | [Logo 母版](master.svg) · [品牌色和字体 CSS](../../web/public/brand/tokens.css) · [文件清单](manifest.json) · [定版校验和](SHA256SUMS)。 |

## 从昆山的一朵花说起

昆山市花琼花又称「聚八仙」。从远处看是一簇花，走近才看出，外面常有八朵大白花，里面还有许多细小的花。花标取的是**花与花相聚**，不是把一朵花画成八瓣。[昆山的琼花](https://www.ks.gov.cn/kss/qzkx/202604/62b462cf64294fb3ae7d4c001e2e5f82.shtml) · [中科院武汉植物园：琼花的花序](https://wbg.cas.cn/KPPJ/kpdt/202005/t20200511_5577469.html)

元末顾瑛在昆山邀友相聚，诗作互有唱和；不在一处，也可寄诗相答。[南开学报：玉山雅集后期形态与顾瑛晚年诗学观念的演变](https://xuebao.nankai.edu.cn/jss/CN/abstract/abstract735.shtml)。今天的雅集借的是这种来往：一人起笔，AI 帮着整理，另一位创作者接着校订、试用，或者做出自己的版本。花形来自昆山，创作方式取意于雅集；琼花并不是玉山雅集的历史徽记。

**定版插画只有一个版本：第一版「一枝两叶」＋略加粗的主枝。** 八朵舒展的琼白边花环绕粟金细花，两枚芽青叶承住下半幅，保留原来的留白。不沿用后来的写实双簇或剪纸双簇。粗的是主枝，细花梗和其他线条不动。这是写意插画，不是植物图鉴；植物形态另见[植物智：琼花](https://www.iplant.cn/bk/F96630D73318388E)。

## 花标怎么用

中文品牌名为**雅集**，英文为 **YAJI**；「聚八仙」是花标名。八朵外围花各有朝向，中央留给作品。不要用内外圈区分人和 AI，也不要另画一个「AI 居中」的标志。

| 场合 | 正式资产 | 选用规则 |
| --- | --- | --- |
| 展板、出版物、官网介绍 | [中英标准组合](../../web/public/brand/yaji.svg) | 建议宽 ≥144 px，配琼白或浅净底。 |
| 社区头像、专题签名，花标 ≥48 px | [独立花标](../../web/public/brand/mark.svg) · [琼白＋粟金独立花标](../../web/public/brand/mark-on-jade.svg) | 前者配浅底；双色版专配叶墨深底。 |
| 中英文产品导航 | [中文横式](../../web/public/brand/yaji-zh.svg) · [英文横式](../../web/public/brand/yaji-en.svg) | 高 32 px 用完整横式；28 px 用五点小花标和对应语言字标组合；极窄屏仅留花标，首页链接仍有读屏名称。 |
| 16–31 px | [五点小花标](../../web/public/brand/mark-small.svg) · [小标签页图标](../../web/public/brand/favicon.svg) | 八朵外围花、五粒大小不一的花心点，最大一粒落在右下。不要对称排点，也不要缩放标准版来代替。 |
| 32–47 px | [紧凑花标](../../web/public/brand/mark-compact.svg) · [常规标签页图标](../../web/public/brand/favicon-compact.svg) | 保留独立的紧凑版；不把五点小花标放大替换。 |
| 单色印刷、反白 | [纯黑组合](../../web/public/brand/yaji-mono.svg) · [反白组合](../../web/public/brand/yaji-reverse.svg) | 用导出文件，不加投影、描边、渐变或外圈。 |

从标志最外沿算起，建议留出花标直径的 **1/4**，如 48 px 的花标留 12 px；导航按控件边界留白。不得拉伸、重排、重新打字替代字标。不裁切完整 Logo；栏目封面确有需要时，可裁切辅助插画的局部，不能切掉字标或把插画当产品图标。

## 纸、墨与花谱

| 品牌墨色 | sRGB | 用法 |
| --- | --- | --- |
| 叶墨 | `#183F36` | 主标和编辑长文正文；也作为琼白花冠的深底。 |
| 琼白 | `#F8F5E9` | 大面积纸面、反白字标、花冠。 |
| 粟金 | `#E9CA78` | 花心、短题签和主题字。在《因AI相聚，共赴雅集》中点出「AI」；不在浅底写小字。 |
| 芽青 | `#ADC7A7` | 两叶、栏目书衣和手记封面；上面用叶墨排字。 |
| 丹实 | `#B85E4D` | 少量印记或装饰色签；不作正文或错误状态。 |

一张招贴用一深一浅定底与字，再选一种主点色。宋体给篇名、引言；系统无衬线给正文和交互；等宽体只排版本、编号与命令。标志里的中文基于思源宋体 CN Bold，英文是另绘字标，均转为矢量轮廓，不用在线字体。[字体授权](../../web/public/licenses/source-han-serif-OFL.txt)。网页的状态色另走产品语义 token，品牌色不改变成功、警告或错误的含义。

**让作品先开口。** 「因AI相聚，共赴雅集」是品牌邀请，「八花相聚，各有所作」是花谱题签；它们不替代「搜索」「发布」「连接 MCP」等功能文案。描述协作时，写清谁做了什么，如「林舟｜选题与校订」「AI 助手｜整理索引初稿」，不要写成无法核对的「AI 赋能」。

## 定版样张与交接

- **海报 01 · 一席新作**：[海报页](examples/open-studio.html) · [高清 PNG](examples/open-studio.png) · [SVG](examples/open-studio.svg)。保留邀请语与左上角的 28 px 五点花标。
- **海报 02 · 因AI相聚，共赴雅集**：[海报页](examples/ai-gathering.html) · [高清 PNG](examples/ai-gathering.png) · [SVG](examples/ai-gathering.svg)。粟金「AI」和花蕊呼应，「共赴雅集」是主句。
- **作品书衣 · 接写手记**：[SVG](examples/field-notes.svg)。署名和版本仅作排版示例；不当作平台真实数据。

**源文件与历史分开。** Logo 只编辑 `docs/brand/master.svg`，从母版生成 `/brand/` 的 Logo 和 favicon；`web/public/brand/garden.svg` 是定版插画本体，图版与海报各嵌入一份，不从 PNG 反描。`web/public/brand/tokens.css` 维护正式品牌色值。旧四套试稿留在仓库 `docs/ui-prototypes/`，历史验收图留在 `docs/verification/`；`web/public/covers/` 是产品的作品封面，不是官方品牌素材。不把这些资源装入定版包，也不删除历史稿。

在仓库根目录操作：

```sh
python3 scripts/brand-exports.py --check    # 对照母版，只读检查导出的 Logo 与 favicon
python3 scripts/brand-package.py           # 校验定版清单并生成 dist/yaji-brand-v1.0.0.zip
```

ZIP 解压后从根目录 `README.md` 进入；保留目录结构即可本地打开海报页，不依赖网络。也可在解压后的包根目录用 `shasum -a 256 -c docs/brand/SHA256SUMS` 核对文件。已定版的包不覆盖。以后如获确认需更换品牌资产，先改源文件，运行 `python3 scripts/brand-exports.py` 更新标志导出，并同步相关样张；更新 `manifest.json` 的版本、日期与说明后，再运行 `python3 scripts/brand-package.py --write-checksums` 记录新版本。新增 UI 场景不必改 Logo、海报和花谱。
