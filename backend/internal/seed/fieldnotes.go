package seed

import (
	_ "embed"
	"time"

	"yaji/internal/artifacts"
	"yaji/internal/creation"
	"yaji/internal/ids"
	"yaji/internal/model"
)

//go:embed fireflies.html
var fireflies []byte

//go:embed fireflies.jpg
var firefliesCover []byte

//go:embed botanical.html
var botanical []byte

//go:embed botanical.jpg
var botanicalCover []byte

//go:embed reedjournal.jpg
var journalCover []byte

//go:embed fieldinks.jpg
var inksCover []byte

//go:embed fieldarchive.jpg
var soundCover []byte

//go:embed naturelabel.jpg
var labelCover []byte

//go:embed listening.jpg
var letterCover []byte

// Each part of the collection is an ordinary versioned publication. A fresh
// seed adds the same fixed references to an existing development catalogue.
func fieldNotes(users map[string]model.User, now time.Time) []seedWork {
	file := func(name, text string) artifacts.SourceFile {
		return artifacts.SourceFile{Path: name, Data: []byte(text)}
	}
	ref := func(name, kind string) creation.Relation {
		return creation.Relation{Kind: kind, VersionID: seedVersionID(ids.Stable("wk", name), "v1.0.0")}
	}
	work := func(key, user, title, kind, cover, summary string, hours int, tags []string, files []artifacts.SourceFile, d creation.Declaration) seedWork {
		return seedWork{
			ID: ids.Stable("wk", key), Owner: users[user].ID, OwnerName: user, Title: title, Slug: key,
			Kind: kind, KindSource: "user", Cover: cover, Summary: summary, Environment: "offline",
			Network: "本地文件", Tags: tags, Visibility: "public", AllowFork: true,
			Versions: []seedVersion{{
				Semver: "v1.0.0", Notes: "初版。", License: licenseUnspecified, LicenseSource: "default",
				PublishedAt: now.Add(-time.Duration(hours) * time.Hour), Files: files, Creation: d,
			}},
		}
	}
	inks := work("fieldinks", "hezhi", "野外采色簿", "bundle", "upload:"+sha256Hex(inksCover), "三张印刷色票，记录花、叶与天光。附可直接复用的 CSV 色值表。", 64, []string{"自然", "配色", "版画"}, []artifacts.SourceFile{
		file("01-garden.csv", `名称,颜色,用途,观察笔记
朱槿,#ff5334,花瓣,花刚打开时最亮的部分
蜂蜜,#fbac24,花蕊,午后的花粉
青瓷,#1d6971,叶片,叶面迎光的一侧
松烟,#072e35,轮廓,叶片交叠处
棉纸,#f4e9cb,底色,留出柔和的纸白
`),
		file("02-blue-hour.csv", `名称,颜色,用途,观察笔记
柠黄,#ffbf23,花瓣,暮色里最后的一小块阳光
柿红,#ff7052,花蕊,玻璃上的晚霞
远青,#5289ac,叶片,水边慢慢暗下去的草叶
墨蓝,#071a46,轮廓,入夜的树影
靛青,#203980,底色,抬头看见的蓝调时刻
`),
		file("03-rose.csv", `名称,颜色,用途,观察笔记
石榴,#ed483e,花瓣,半透明的花缘
金橘,#ef9227,花蕊,花心的光点
桑葚,#782c49,叶片,花市的遮阳布
梅紫,#421f43,轮廓,冷却的阴影
粉霞,#f5bfb2,底色,落日在墙上留下的一层粉
`),
		file("README.md", `# 五色套印

先铺底色。用叶片色定下枝条的方向，再铺花瓣。花蕊放到最后一层，偏半个笔尖，让颜色之间透出纸白。

每张表都可独立使用。颜色是根据观察印象调出的屏幕色值，不是实物测色结果。`),
	}, creation.Declaration{})
	inks.Versions[0].PreviewEntry = "01-garden.csv"
	palette := work("paperpalette", "mingjing", "纸上配色师", "plugin", "spectrum", "从三组野外色票中挑出一组，为海报分配五种颜色。", 47, []string{"自然", "配色", "设计"}, []artifacts.SourceFile{
		file("plugin.json", `{"name":"paper-palette","description":"为版画和纸品挑选五色搭配。","version":"1.0.0"}`),
		file("README.md", "# 纸上配色师\n\n在支持此目录格式的客户端中使用 skills/palette/SKILL.md。提供场景和纸张颜色，按主色、强调、辅助、文字、底色的顺序给出一套五色方案。\n\n网页中展示的是作者的示例，未运行插件。"),
		file("skills/palette/SKILL.md", `---
name: paper-palette
description: 根据印刷场景选择五色搭配
---

先确认用户希望表达的时间和氛围。默认用日光色，蓝调或夜晚用晚风色，粉色纸张用粉霞色。按主色、强调、辅助、文字、底色的顺序输出以下一组色值和简短排版建议。

- 日光：#FF5334 #FBAC24 #1D6971 #072E35 #F4E9CB
- 晚风：#FFBF23 #FF7052 #5289AC #071A46 #203980
- 粉霞：#ED483E #EF9227 #782C49 #421F43 #F5BFB2

深色底请使用浅色文字，给出建议时提醒用户在成品上检查可读性。`),
	}, creation.Declaration{Profile: creation.Profile{
		Capability: &creation.Capability{Task: "选择五色印刷方案", Input: "时间、氛围和纸张颜色", Output: "五种色值和一条排版建议", Usage: "在支持技能的客户端中按 skills/palette/SKILL.md 选择一套颜色。"},
		Showcase: &creation.Showcase{Headline: "从晨光到晚风，挑出一张海报的五种颜色", Examples: []creation.Example{
			{Label: "日光花市", Before: "米色卡纸，做一张正午花市的小海报。", After: "主色 #FF5334　强调 #FBAC24\n辅助 #1D6971　文字 #072E35　底色 #F4E9CB\n\n把朱红留给一朵最大的花，其余地方让纸色透出来。"},
			{Label: "蓝调傍晚", Before: "做一张夜间植物展的邀请函，深蓝色背景。", After: "主色 #FFBF23　强调 #FF7052\n辅助 #5289AC　轮廓 #071A46　底色 #203980\n\n用柠黄勾出标题，墨蓝留给花枝，正文反白。"},
			{Label: "粉霞", Before: "想在淡粉色的纸上印一张春日明信片。", After: "主色 #ED483E　强调 #EF9227\n辅助 #782C49　文字 #421F43　底色 #F5BFB2\n\n深梅紫排字，橘色只点在花心。"},
		}}},
		Relations: []creation.Relation{ref("fieldinks", creation.CreatedWith)}})
	palette.Environment = "client"
	palette.Network = "由客户端决定"
	palette.Versions[0].Required = []string{"支持插件目录与 Agent Skills 的客户端"}
	journal := work("reedjournal", "suran", "芦苇岛的三次潮汐", "doc", "upload:"+sha256Hex(journalCover), "晨雾、正午和最后一班渡船。三段沿水而行的笔记。", 55, []string{"自然", "声音", "散文"}, []artifacts.SourceFile{
		file("01-dawn.md", `# 起雾的渡口

第一班船开出去的时候，河面还没有颜色。船头划开一片灰白，水从两边轻轻合拢，像有人慢慢拉上了一条很长的拉链。

## 六点四十，等一声铃响

一个穿雨衣的老人拎着空竹篮，篮子里垫了一张昨天的报纸。他说，岛上今天没有集市，他只是想坐第一班船去吃面。

> 你看不见对岸的时候，先听。风是从芦苇里钻出来的。

汽笛声落下去，一小段生锈的铁栏杆从雾里浮出来。然后才是码头、白墙，还有墙头那只慢慢转过身去的猫。`),
		file("02-noon.md", `# 芦苇的背面

中午的水退得很远。旧船坞边露出一排石头，湿的那一面深绿，干的那一面接近纸白。鞋底踩上去，一粒细沙刚好卡进纹路。

## 十二点一刻，风向变了

整片芦苇几乎同时翻出了叶背。很难说那是什么颜色，银色里有点蓝，又像远远看过去的一场小雨。

我把录音机关掉，在笔记上写了四个字。

> 一阵白光。`),
		file("03-dusk.md", `# 最后一个乘客

太阳落到船厂背后，渡口的小卖部已经关门。早上那位老人又坐在长凳上，竹篮里多了一把小葱。

## 十八点零五，离岸

他把竹篮放在我们中间。船开动时，葱叶跟着引擎的节拍颤动，叶尖在报纸上轻轻扫过。

到对岸才发现，原来这一天里，我记得最清楚的是那张报纸的声音。`),
	}, creation.Declaration{Profile: creation.Profile{Showcase: &creation.Showcase{Headline: "在涨潮与退潮之间，听岛上的一天"}}})
	journal.DocSubtype = "collection"
	journal.Versions[0].PreviewEntry = "01-dawn.md"
	prompt := work("listening", "chenlu", "把声音寄出去", "prompt", "upload:"+sha256Hex(letterCover), "把身边的一段声音写成不超过四行的明信片。", 31, []string{"自然", "书信", "声音"}, []artifacts.SourceFile{file("prompt.md", `# 声音明信片

先问我听见了什么、声音来自哪里、想寄给谁。以拟声词起笔，写一张最多四行的明信片。只写我给出的细节，不补写我们之间的往事。最后一句邀请对方听一听身边的声音。`)}, creation.Declaration{Profile: creation.Profile{
		Capability: &creation.Capability{Task: "写声音明信片", Input: "一段声音、地点与收件人", Output: "最多四行的短笺", Usage: "依照 prompt.md 询问细节，在本地生成一份草稿。"},
		Showcase: &creation.Showcase{Headline: "给想念的人寄一张有声音的明信片", Examples: []creation.Example{
			{Label: "回航", Before: "寄给姐姐。傍晚的渡船，葱叶在报纸上沙沙作响。", After: "沙沙，沙沙。\n姐姐，傍晚的船上，\n一把小葱正轻轻翻着报纸。\n你那边，听得见什么？"},
			{Label: "雨停之后", Before: "寄给阿宁。屋檐滴水，落在倒扣的铁盆上。", After: "叮，叮。\n阿宁，雨停了，\n屋檐还在给铁盆打拍子。\n听听你窗外的最后一滴雨吧。"},
		}}},
		Relations: []creation.Relation{ref("reedjournal", creation.DerivedFrom)}})
	skill := work("naturelabel", "linjian", "自然展签", "skill", "upload:"+sha256Hex(labelCover), "把几行采集笔记整理成博物馆的展签，保留未确定的信息。", 25, []string{"自然", "写作", "展览"}, []artifacts.SourceFile{file("SKILL.md", `---
name: nature-label
description: 将观察笔记整理为四栏自然展签。
---

# 自然展签

从用户提供的笔记中提取观察到的事实。依照 references/format.md 逐项填写，保留原文的时间、颜色和地点。不能推断物种或补写观察者未提及的细节。`), file("references/format.md", `# 展签结构

1. 名称　原文提及的观察对象
2. 地点　记录中的观察地点
3. 记录　写出时间与观察到的现象
4. 待确认　列出缺失或不确定的信息

缺失字段填写待确认。`)}, creation.Declaration{Profile: creation.Profile{
		Capability: &creation.Capability{Task: "从观察笔记中提取四项展签信息", Input: "用户提供的笔记", Output: "名称、地点、记录和待确认", Usage: "阅读 SKILL.md，只摘录已记录的事实。"},
		Showcase: &creation.Showcase{Headline: "让一片叶子也拥有自己的展签", Examples: []creation.Example{
			{Label: "叶背的银光", Before: "中午，旧船坞。风一吹，芦苇叶背泛着银蓝色。忘了记日期。", After: "名称　芦苇\n地点　旧船坞\n记录　正午有风，叶背泛银蓝色\n待确认　观察日期"},
			{Label: "竹篮里的声音", Before: "最后一班渡船上，葱叶擦过旧报纸，像落雨。", After: "名称　葱叶\n地点　渡船\n记录　叶尖摩擦纸面，声似落雨\n待确认　记录时间"},
		}}},
		Relations: []creation.Relation{ref("reedjournal", creation.DerivedFrom)}})
	skill.Environment = "client"
	skill.Network = "本地工作区"
	skill.Versions[0].PreviewEntry = "SKILL.md"
	poster := work("botanical", "hezhi", "花影印刷所", "site", "upload:"+sha256Hex(botanicalCover), "从三套油墨和十二束花中，印出自己的植物明信片。", 8, []string{"自然", "版画", "配色"}, []artifacts.SourceFile{{Path: "index.html", Data: botanical}}, creation.Declaration{Profile: creation.Profile{
		Capability: &creation.Capability{Task: "制作离线植物版画", Input: "纸张、花瓣和叶片的配色偏好", Output: "自包含的交互网页", Usage: "在获授权的本地副本里编辑 index.html 的 palettes，保留色板和换一束两个控件。"},
		Showcase:   &creation.Showcase{Headline: "挑一套油墨，印出今天的花"}}, Relations: []creation.Relation{ref("paperpalette", creation.CreatedWith), ref("fieldinks", creation.CreatedWith)}})
	poster.Featured = true
	archive := work("fieldarchive", "suran", "岛屿声音档案", "mcp", "upload:"+sha256Hex(soundCover), "一份声音档案连接示例，展示如何根据地点检索岛上的录音笔记。", 19, []string{"自然", "声音", "档案"}, []artifacts.SourceFile{
		file("server.json", `{"name":"io.yaji/field-archive","description":"声音档案索引的演示配置，不提供在线服务。","version":"1.0.0","remotes":[{"type":"streamable-http","url":"https://archive.example.invalid/mcp"}]}`),
		file("README.md", `# 岛屿声音档案

这是为展览编写的虚构档案。server.json 使用占位地址，没有运行中的服务器。两份检索示例来自随附的 records.csv。`),
		file("records.csv", `编号,地点,时间,内容
R-01,渡口,06:40,轮船进港前的两声短笛
R-02,旧船坞,12:15,芦苇叶翻动时的沙沙声
R-03,渡口,18:05,竹篮里的葱叶擦过报纸`),
	}, creation.Declaration{Profile: creation.Profile{Showcase: &creation.Showcase{Headline: "沿着渡口的声响，找两条田野记录", Examples: []creation.Example{
		{Label: "渡口", Before: "渡口有哪些声音记录？", After: "R-01　06:40　轮船进港前的两声短笛\nR-03　18:05　竹篮里的葱叶擦过报纸"},
		{Label: "旧船坞", Before: "中午在旧船坞听到了什么？", After: "R-02　12:15　芦苇叶翻动时的沙沙声"},
	}}},
		Relations: []creation.Relation{ref("reedjournal", creation.ShowcaseOf)}})
	archive.Environment = "intranet"
	archive.Network = "仅作配置展示，未接入在线服务"
	archive.Versions[0].Required = []string{"需自行提供可用的 MCP 服务"}
	return []seedWork{inks, palette, journal, prompt, skill, archive, poster}
}

// An ordinary outcome of selecting the print studio's credited color method.
// Use the same expansion as an Agent returning a verified reference.
func summerLetter(users map[string]model.User, now time.Time) seedWork {
	source := seedVersionID(ids.Stable("wk", "botanical"), "v1.0.0")
	method := seedVersionID(ids.Stable("wk", "paperpalette"), "v1.0.0")
	credits := creation.Reuse{VersionID: source, MethodVersionID: method}.Credits()
	return seedWork{
		ID: ids.Stable("wk", "fireflies"), Owner: users["chenlu"].ID, OwnerName: "chenlu", Title: "萤火来信", Slug: "fireflies",
		Kind: "site", KindSource: "user", Cover: "upload:" + sha256Hex(firefliesCover), Summary: "把花影印刷所的日光换成蓝调傍晚。每点一下，萤火虫都会捎来一句晚安。",
		Environment: "offline", Network: "本地文件", Tags: []string{"自然", "配色", "书信"}, Visibility: "public", AllowFork: true,
		Versions: []seedVersion{{Semver: "v1.0.0", Notes: "第一封夏夜来信。", PublishedAt: now.Add(-3 * time.Hour), License: licenseUnspecified, LicenseSource: "default", PreviewEntry: "index.html",
			Files:    []artifacts.SourceFile{{Path: "index.html", Data: fireflies}},
			Creation: creation.Declaration{Relations: credits, Profile: creation.Profile{Showcase: &creation.Showcase{Headline: "轻点夜色，放飞一群萤火虫"}}},
		}},
	}
}
