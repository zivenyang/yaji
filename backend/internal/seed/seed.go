// Package seed 幂等写入开发样例：真实字节上传 RustFS、真实 SHA-256 与格式校验。
// 生产不得自动执行；cmd/yaji-seed 显式调用，或 YAJI_DEV_SEED=true 时由 yajid 启动调用。
package seed

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"yaji/internal/artifacts"
	"yaji/internal/auth"
	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/ids"
	"yaji/internal/model"
	"yaji/internal/storage"
)

// Summary 汇报创建/跳过数量。
type Summary struct {
	UsersCreated    int
	WorksCreated    int
	VersionsCreated int
	Skipped         int
}

type seedVersion struct {
	Semver       string
	Notes        string
	Filename     string
	Files        []artifacts.SourceFile
	Raw          []byte // 单文件原始字节；为空则用 Files 打 ZIP
	PreviewEntry string
	PublishedAt  time.Time
	Required     []string
	Dependencies []map[string]any
}

type seedWork struct {
	ID          string
	Owner       string
	Title       string
	Kind        string
	Summary     string
	Tags        []string
	AllowFork   bool
	Featured    bool
	Cover       string
	Environment string
	Network     string
	Visibility  string
	Versions    []seedVersion
}

// Run 写入样例。所有对象写入使用真实摘要；同一输入重复运行不会覆盖已存在版本。
func Run(ctx context.Context, cfg *config.Config, store *db.Store, blob storage.Store) (*Summary, error) {
	sum := &Summary{}
	users := map[string]model.User{}
	for _, spec := range []struct {
		username, display, role string
	}{
		{"linjian", "林见", "member"},
		{"mingjing", "明镜", "member"},
		{"admin", "应急管理员", "admin"},
	} {
		u, created, err := ensureUser(ctx, store, cfg.DevPassword, spec.username, spec.display, spec.role)
		if err != nil {
			return nil, err
		}
		if created {
			sum.UsersCreated++
		}
		users[spec.username] = *u
	}
	now := time.Now().UTC()
	works := sampleWorks(users, now)
	for _, sw := range works {
		createdWork, createdVersions, skipped, err := ensureWork(ctx, store, blob, sw, now)
		if err != nil {
			return nil, fmt.Errorf("seed 作品 %s 失败: %w", sw.Title, err)
		}
		if createdWork {
			sum.WorksCreated++
		}
		sum.VersionsCreated += createdVersions
		sum.Skipped += skipped
	}
	if err := seedSocial(ctx, store, users); err != nil {
		return nil, err
	}
	if err := seedFeedback(ctx, store, users, now); err != nil {
		return nil, err
	}
	return sum, nil
}

func ensureUser(ctx context.Context, store *db.Store, password, username, display, role string) (*model.User, bool, error) {
	u, err := db.One[model.User](ctx, store.Pool, `select * from users where lower(username)=lower($1)`, username)
	if err == nil {
		return u, false, nil
	}
	if err != db.ErrNotFound {
		return nil, false, err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return nil, false, err
	}
	now := time.Now().UTC()
	nu := model.User{
		ID: ids.Stable("usr", username), Username: username, DisplayName: display,
		PasswordHash: hash, Role: role, Status: "active", CreatedAt: now, UpdatedAt: now,
	}
	_, err = store.Pool.Exec(ctx, `insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at)
		values($1,$2,$3,$4,$5,$6,$7,$8)`, nu.ID, nu.Username, nu.DisplayName, nu.PasswordHash, nu.Role, nu.Status, nu.CreatedAt, nu.UpdatedAt)
	if err != nil {
		if db.IsUniqueViolation(err) {
			// 并发/竞态：重新读取。
			u2, e2 := db.One[model.User](ctx, store.Pool, `select * from users where lower(username)=lower($1)`, username)
			return u2, false, e2
		}
		return nil, false, err
	}
	return &nu, true, nil
}

func ensureWork(ctx context.Context, store *db.Store, blob storage.Store, sw seedWork, now time.Time) (bool, int, int, error) {
	created := false
	skipped := 0
	existing, err := db.One[model.Work](ctx, store.Pool, `select * from works where id=$1`, sw.ID)
	if err == db.ErrNotFound {
		latest := sw.Versions[len(sw.Versions)-1].PublishedAt
		_, err = store.Pool.Exec(ctx, `insert into works(id,owner_id,title,kind,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,published_at,created_at,updated_at)
			values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,1,($6='public'),$13,$14,$15)`,
			sw.ID, sw.Owner, sw.Title, sw.Kind, sw.Summary, sw.Visibility, sw.AllowFork, sw.Featured, sw.Tags,
			sw.Cover, sw.Environment, sw.Network, latest, now, now)
		if err != nil {
			return false, 0, 0, err
		}
		created = true
	} else if err != nil {
		return false, 0, 0, err
	}
	createdVersions := 0
	for _, sv := range sw.Versions {
		versionID := seedVersionID(sw.ID, sv.Semver)
		var exists bool
		if err := store.Pool.QueryRow(ctx, `select exists(select 1 from work_versions where id=$1)`, versionID).Scan(&exists); err != nil {
			return created, createdVersions, skipped, err
		}
		if exists {
			skipped++
			continue
		}
		pkgBytes := sv.Raw
		filename := sv.Filename
		if len(pkgBytes) == 0 {
			z, err := artifacts.BuildZip(sv.Files)
			if err != nil {
				return created, createdVersions, skipped, err
			}
			pkgBytes = z
			filename = ""
		}
		analysis, err := artifacts.Analyze(sw.Kind, filename, pkgBytes, sv.PreviewEntry, artifacts.DefaultLimits)
		if err != nil {
			return created, createdVersions, skipped, fmt.Errorf("样例 %s %s 格式校验失败: %w", sw.Title, sv.Semver, err)
		}
		if err := blob.Put(ctx, storage.PackageKey(versionID), analysis.Package, "application/octet-stream"); err != nil {
			return created, createdVersions, skipped, err
		}
		for i, f := range analysis.Files {
			if err := blob.Put(ctx, storage.FileKey(versionID, f.Path), analysis.Raw[i].Data, f.ContentType); err != nil {
				return created, createdVersions, skipped, err
			}
		}
		filesJSON, _ := json.Marshal(analysis.Files)
		manifestJSON, _ := json.Marshal(analysis.Manifest)
		reqJSON, _ := json.Marshal(sv.Required)
		depJSON, _ := json.Marshal(sv.Dependencies)
		if sv.Required == nil {
			reqJSON = []byte("[]")
		}
		if sv.Dependencies == nil {
			depJSON = []byte("[]")
		}
		published := sv.PublishedAt
		pkgFilename := sv.Filename
		if strings.TrimSpace(pkgFilename) == "" {
			pkgFilename = fmt.Sprintf("%s-%s.zip", sw.Title, sv.Semver)
		}
		pkgContentType := artifacts.PackageContentType(pkgFilename, "")
		_, err = store.Pool.Exec(ctx, `insert into work_versions(id,work_id,semver,notes,status,digest,package_sha256,format_check,
			source_type,source_label,preview_entry,package_filename,package_content_type,files,requirements,dependencies,yaji_manifest,storage_prefix,created_at,published_at)
			values($1,$2,$3,$4,'published',$5,$6,'passed','upload','本地上传',$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
			versionID, sw.ID, sv.Semver, sv.Notes, analysis.Digest, analysis.PackageSHA256,
			analysis.PreviewEntry, pkgFilename, pkgContentType, filesJSON, reqJSON, depJSON, manifestJSON, "versions/"+versionID, published, published)
		if err != nil {
			if db.IsUniqueViolation(err) {
				skipped++
				continue
			}
			return created, createdVersions, skipped, err
		}
		createdVersions++
	}
	latestID := seedVersionID(sw.ID, sw.Versions[len(sw.Versions)-1].Semver)
	latestPub := sw.Versions[len(sw.Versions)-1].PublishedAt
	if existing == nil || existing.RecommendedVersionID == nil {
		_, err = store.Pool.Exec(ctx, `update works set recommended_version_id=$2, published_at=$3, updated_at=$4 where id=$1`,
			sw.ID, latestID, latestPub, now)
		if err != nil {
			return created, createdVersions, skipped, err
		}
	}
	return created, createdVersions, skipped, nil
}

func seedVersionID(workID, semver string) string {
	slug := strings.NewReplacer(".", "", "-", "", "+", "").Replace(semver)
	workSlug := strings.TrimPrefix(workID, "wk_seed")
	return ids.Stable("ver", workSlug+slug)
}

func seedSocial(ctx context.Context, store *db.Store, users map[string]model.User) error {
	linjian := users["linjian"]
	mingjing := users["mingjing"]
	stmts := []struct {
		sql  string
		args []any
	}{
		{`insert into likes(user_id,work_id,created_at) values($1,$2,now()) on conflict do nothing`, []any{mingjing.ID, ids.Stable("wk", "weeklynotes")}},
		{`insert into likes(user_id,work_id,created_at) values($1,$2,now()) on conflict do nothing`, []any{mingjing.ID, ids.Stable("wk", "ridge")}},
		{`insert into likes(user_id,work_id,created_at) values($1,$2,now()) on conflict do nothing`, []any{linjian.ID, ids.Stable("wk", "trailspa")}},
		{`insert into bookmarks(user_id,work_id,version_id,created_at) values($1,$2,$3,now()) on conflict (user_id,work_id) do nothing`,
			[]any{mingjing.ID, ids.Stable("wk", "weeklynotes"), seedVersionID(ids.Stable("wk", "weeklynotes"), "v1.1.0")}},
	}
	for _, st := range stmts {
		if _, err := store.Pool.Exec(ctx, st.sql, st.args...); err != nil {
			return err
		}
	}
	return nil
}

func seedFeedback(ctx context.Context, store *db.Store, users map[string]model.User, now time.Time) error {
	id := ids.Stable("fb", "weeklynotes")
	var exists bool
	if err := store.Pool.QueryRow(ctx, `select exists(select 1 from feedback where id=$1)`, id).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return nil
	}
	workID := ids.Stable("wk", "weeklynotes")
	versionID := seedVersionID(workID, "v1.2.0")
	owner := users["linjian"].ID
	_, err := store.Pool.Exec(ctx, `insert into feedback(id,work_id,version_id,kind,reporter_id,assignee_id,title,expected,actual,environment,status,created_at,updated_at)
		values($1,$2,$3,'quality',$4,$5,$6,$7,$8,$9,'open',$10,$10)`,
		id, workID, versionID, users["mingjing"].ID, owner,
		"缺少负责人字段时会生成错误周报",
		"周报应包含负责人和下周计划两节",
		"当输入里没有负责人时，v1.2.0 会把「负责人」写成上一位成员，且下周计划为空。",
		"客户端 Claude Code / 内网；最小复现仅含 3 条工作记录",
		now)
	return err
}

// sampleWorks 生成开发样例内容。所有字节均在此构造，seed 上传的正是这些字节。
func sampleWorks(u map[string]model.User, now time.Time) []seedWork {
	linjian := u["linjian"].ID
	mingjing := u["mingjing"].ID
	base := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	skillV1 := skillPackage("weekly-notes", "把零散工作记录整理成结构化周报。", "v1.1 版：输出摘要、完成项与风险。", false)
	skillV2 := skillPackage("weekly-notes", "把零散工作记录整理成结构化周报，支持负责人、下周计划与风险三节。", "v1.2 版：新增负责人和下周计划校验。", true)
	ridgeV12 := ridgeHTML("1.2.0", "#6b8e7b")
	ridgeV13 := ridgeHTML("1.3.0", "#5d7f9c")
	spa := spaPackage()
	city := "# 城市索引\n\n一份按步行时间组织城市观察的文档。\n\n## 结构\n\n- 早晨：市场与街角\n- 午后：图书馆与河岸\n- 夜晚：车站与灯\n"
	prompt := "# 标题助手\n\n输入一段工作记录，输出不超过 12 个字的标题。\n\n要求：\n1. 保留具体名词；\n2. 不使用夸张形容词；\n3. 同时给出一个备选标题。\n"
	mcpDoc := `{
  "name": "io.yaji/knowledge",
  "description": "内网知识库 MCP 连接描述（仅登记分发，不托管远程服务行为）。",
  "version": "1.0.0",
  "remotes": [
    {"type": "streamable-http", "url": "http://127.0.0.1:9100/mcp"}
  ]
}
`
	pluginFiles := []artifacts.SourceFile{
		{Path: ".claude-plugin/plugin.json", Data: []byte(`{
  "name": "palette-lab",
  "version": "0.1.0",
  "description": "取色与配色实验插件样例；仅用于核对分发结构，未在真实客户端验收。"
}
`)},
		{Path: "README.md", Data: []byte("# Palette Lab\n\n插件样例。首版只登记、核对与获取，不自动安装。\n")},
		{Path: "skills/palette/SKILL.md", Data: []byte("---\nname: palette\ndescription: 从一张描述生成配色草案。\n---\n\n# Palette\n\n给出主色、辅色与对比度建议。\n")},
	}
	privateSkill := skillPackage("private-notes", "仅用于验证私有资源拒绝访问的样例。", "私有版本。", false)
	return []seedWork{
		{
			ID: ids.Stable("wk", "weeklynotes"), Owner: linjian, Title: "周报速写", Kind: "skill",
			Summary: "把零散工作记录整理成结构化周报，适合内网与离线环境。",
			Tags:    []string{"工作效率", "周报"}, AllowFork: true, Featured: true,
			Cover: "notes", Environment: "client", Network: "本地工作区", Visibility: "public",
			Versions: []seedVersion{
				{Semver: "v1.1.0", Notes: "首版周报结构。", Files: skillV1, PublishedAt: base},
				{Semver: "v1.2.0", Notes: "新增负责人与下周计划校验。", Files: skillV2, PublishedAt: base.Add(5 * 24 * time.Hour),
					Required: []string{"支持 Agent Skills 的客户端", "无需公网"}},
			},
		},
		{
			ID: ids.Stable("wk", "ridge"), Owner: mingjing, Title: "山脊线", Kind: "site",
			Summary: "单文件交互山脊线生成器，只用包内资源。",
			Tags:    []string{"可视化", "实验"}, AllowFork: true, Featured: true,
			Cover: "ridge", Environment: "offline", Network: "本地静态资源", Visibility: "public",
			Versions: []seedVersion{
				{Semver: "v1.2.0", Notes: "调整山脊密度。", Filename: "index.html", Raw: ridgeV12, PublishedAt: base.Add(2 * 24 * time.Hour)},
				{Semver: "v1.3.0", Notes: "新增配色切换。", Filename: "index.html", Raw: ridgeV13, PublishedAt: base.Add(8 * 24 * time.Hour)},
			},
		},
		{
			ID: ids.Stable("wk", "trailspa"), Owner: linjian, Title: "步道 SPA", Kind: "site",
			Summary: "打包 SPA 样例，入口与资源均来自包内。",
			Tags:    []string{"可视化", "地图"}, AllowFork: true, Featured: false,
			Cover: "mapkit", Environment: "offline", Network: "本地静态资源", Visibility: "public",
			Versions: []seedVersion{
				{Semver: "v1.0.0", Notes: "可独立打开的打包 SPA。", Files: spa, PublishedAt: base.Add(3 * 24 * time.Hour)},
			},
		},
		{
			ID: ids.Stable("wk", "cityindex"), Owner: linjian, Title: "城市索引", Kind: "doc",
			Summary: "按步行时间组织城市观察的文档。",
			Tags:    []string{"阅读", "城市"}, AllowFork: false, Featured: false,
			Cover: "city", Environment: "offline", Network: "只读", Visibility: "public",
			Versions: []seedVersion{
				{Semver: "v1.0.0", Notes: "初版。", Filename: "README.md", Raw: []byte(city), PublishedAt: base.Add(4 * 24 * time.Hour)},
			},
		},
		{
			ID: ids.Stable("wk", "titlehelper"), Owner: linjian, Title: "标题助手", Kind: "prompt",
			Summary: "给工作记录起一个克制、具体的标题。",
			Tags:    []string{"写作", "提示词"}, AllowFork: false, Featured: false,
			Cover: "letters", Environment: "client", Network: "本地工作区", Visibility: "public",
			Versions: []seedVersion{
				{Semver: "v1.0.0", Notes: "提示词初版。", Filename: "prompt.md", Raw: []byte(prompt), PublishedAt: base.Add(6 * 24 * time.Hour)},
			},
		},
		{
			ID: ids.Stable("wk", "knowledge"), Owner: linjian, Title: "内网知识库连接", Kind: "mcp",
			Summary: "MCP 连接描述样例：只登记描述与风险，不托管远程服务。",
			Tags:    []string{"MCP", "内网"}, AllowFork: false, Featured: false,
			Cover: "connector", Environment: "intranet", Network: "受控内网端点", Visibility: "public",
			Versions: []seedVersion{
				{Semver: "v1.0.0", Notes: "Streamable HTTP 连接描述。", Filename: "server.json", Raw: []byte(mcpDoc), PublishedAt: base.Add(7 * 24 * time.Hour)},
			},
		},
		{
			ID: ids.Stable("wk", "palettelab"), Owner: mingjing, Title: "配色实验室", Kind: "plugin",
			Summary: "插件分发结构样例；未在真实客户端验收，不自动安装。",
			Tags:    []string{"插件", "配色"}, AllowFork: false, Featured: false,
			Cover: "spectrum", Environment: "client", Network: "按声明安装", Visibility: "public",
			Versions: []seedVersion{
				{Semver: "v0.1.0", Notes: "结构样例。", Files: pluginFiles, PublishedAt: base.Add(9 * 24 * time.Hour)},
			},
		},
		{
			ID: ids.Stable("wk", "privatenotes"), Owner: linjian, Title: "私有周报草稿", Kind: "skill",
			Summary: "私有作品，用于验证拒绝访问。",
			Tags:    []string{"私有"}, AllowFork: false, Featured: false,
			Cover: "notes", Environment: "client", Network: "本地工作区", Visibility: "private",
			Versions: []seedVersion{
				{Semver: "v1.0.0", Notes: "私有版本。", Files: privateSkill, PublishedAt: base.Add(10 * 24 * time.Hour)},
			},
		},
	}
}

func skillPackage(name, description, body string, withChecklist bool) []artifacts.SourceFile {
	skill := "---\nname: " + name + "\ndescription: " + description + "\nlicense: MIT\n---\n\n# " + name + "\n\n" + body + "\n\n## 使用\n\n读取 `references/format.md`，按其中的结构输出。\n"
	files := []artifacts.SourceFile{
		{Path: "SKILL.md", Data: []byte(skill)},
		{Path: "references/format.md", Data: []byte("# 周报结构\n\n1. 摘要\n2. 完成项\n3. 风险\n")},
	}
	if withChecklist {
		files = append(files, artifacts.SourceFile{Path: "references/checklist.md", Data: []byte("# 校验清单\n\n- 负责人非空\n- 下周计划非空\n")})
	}
	return files
}

func ridgeHTML(version, color string) []byte {
	return []byte(`<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><title>山脊线 ` + version + `</title>
<style>
html,body{margin:0;height:100%;background:#f4f1e9;overflow:hidden}
canvas{display:block;width:100%;height:100%}
.label{position:fixed;left:20px;bottom:18px;font:14px system-ui,sans-serif;color:#33403a;letter-spacing:.08em}
</style></head><body>
<canvas id="c" aria-label="山脊线生成图"></canvas><div class="label">RIDGE ` + version + `</div>
<script>
const c=document.getElementById('c'),x=c.getContext('2d');
function draw(){c.width=innerWidth;c.height=innerHeight;const g=x.createLinearGradient(0,0,0,c.height);g.addColorStop(0,'#f4f1e9');g.addColorStop(1,'#dfe5dd');x.fillStyle=g;x.fillRect(0,0,c.width,c.height);
for(let l=0;l<7;l++){x.beginPath();x.moveTo(0,c.height*.55+l*18);for(let i=0;i<=c.width;i+=8){const y=c.height*.55+l*18+Math.sin(i*.006+l*1.7)*26+Math.sin(i*.013+l)*12;x.lineTo(i,y)}x.strokeStyle='` + color + `';x.globalAlpha=.25+l*.09;x.lineWidth=1.4;x.stroke()}}
addEventListener('resize',draw);draw();
</script></body></html>
`)
}

func spaPackage() []artifacts.SourceFile {
	index := `<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><title>步道</title>
<link rel="stylesheet" href="./assets/style.css"></head>
<body><main><h1>步道</h1><p id="meta">正在读取包内资源…</p><canvas id="trail" width="720" height="360"></canvas></main>
<script src="./assets/app.js"></script></body></html>
`
	css := `body{margin:0;background:#eef1ea;font-family:system-ui,sans-serif;color:#26352d}
main{max-width:760px;margin:6vh auto;padding:24px;background:#fff;border-radius:16px;box-shadow:0 10px 40px rgba(0,0,0,.08)}
h1{letter-spacing:.12em;font-weight:600}canvas{width:100%;height:auto;border-radius:10px;background:#f7f5ee}`
	js := `document.getElementById('meta').textContent='所有资源均来自包内 /assets';
const c=document.getElementById('trail'),x=c.getContext('2d');
x.strokeStyle='#6b8e7b';x.lineWidth=2;x.beginPath();
for(let i=0;i<=720;i+=6){const y=180+Math.sin(i*.012)*40+Math.sin(i*.031)*12;x.lineTo(i,y)}x.stroke();`
	return []artifacts.SourceFile{
		{Path: "index.html", Data: []byte(index)},
		{Path: "assets/style.css", Data: []byte(css)},
		{Path: "assets/app.js", Data: []byte(js)},
	}
}
