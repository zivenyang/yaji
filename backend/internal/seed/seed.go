// Package seed 幂等写入开发样例：真实文件字节、确定性 tarball、SHA-256 与格式校验。
// 生产不得自动执行；cmd/yaji-seed 显式调用，或 YAJI_DEV_SEED=true 时由 yajid 启动调用。
//
// P1 起样例覆盖：默认/最新/预发布、类型与文档集、版权协议（含冲突）、归档、下架/申诉、
// 仅预发布、无可用版本、bundle 文件包与作品级收藏。每个版本写入真实确定性 tarball、
// manifest 与文件 blob（content-addressed），Web 预览/下载与 Registry 可直接使用。
package seed

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"yaji/internal/artifacts"
	"yaji/internal/auth"
	"yaji/internal/config"
	"yaji/internal/creation"
	"yaji/internal/db"
	"yaji/internal/dist"
	"yaji/internal/ids"
	"yaji/internal/model"
	"yaji/internal/storage"
	"yaji/internal/workstate"
)

// Summary 汇报创建/跳过数量。
type Summary struct {
	UsersCreated    int
	WorksCreated    int
	VersionsCreated int
	Skipped         int
}

// seedVersion 描述一个开发样例版本。Raw 存在时视为单文件上传；否则用 Files 构造包。
type seedVersion struct {
	Semver       string
	Notes        string
	Filename     string
	Files        []artifacts.SourceFile
	Raw          []byte
	PreviewEntry string
	PublishedAt  time.Time
	Required     []string
	Creation     creation.Declaration
	// P1 字段
	Status         string // 空视为 published
	Prerelease     bool
	License        json.RawMessage
	LicenseSource  string
	Copyright      json.RawMessage
	LegalDetection json.RawMessage
}

type seedTakedown struct {
	Category       string
	InternalReason string
	PublicNotice   string
	AppealMessage  string
}

type seedWork struct {
	ID          string
	Owner       string
	OwnerName   string
	Title       string
	Slug        string
	Kind        string
	KindSource  string
	DocSubtype  string
	Summary     string
	Tags        []string
	AllowFork   bool
	Featured    bool
	Cover       string
	Environment string
	Network     string
	Visibility  string
	ArchivedAt  *time.Time
	Takedown    *seedTakedown
	Versions    []seedVersion
}

// 常用法务快照。
var (
	licenseMIT         = json.RawMessage(`{"kind":"spdx","id":"MIT","name":"MIT License","url":"https://spdx.org/licenses/MIT.html","file":"LICENSE"}`)
	licenseApache      = json.RawMessage(`{"kind":"spdx","id":"Apache-2.0","name":"Apache License 2.0","url":"https://spdx.org/licenses/Apache-2.0.html","file":"LICENSE"}`)
	licenseUnspecified = json.RawMessage(`{"kind":"unspecified"}`)
	copyrightLinjian   = json.RawMessage(`{"holder":"林见","years":"2020-2026","notice":"© 2020-2026 林见","files":["LICENSE"]}`)
	detectMIT          = json.RawMessage(`{"license":{"source":"license_file","confidence":"high","spdxId":"MIT","evidence":["LICENSE"],"conflict":false},"copyright":{"source":"license_file","confidence":"high","notices":["© 2020-2026 林见"],"files":["LICENSE"]}}`)
)

// Run 写入样例。所有对象写入使用真实摘要；同一输入重复运行不会覆盖已存在版本。
func Run(ctx context.Context, cfg *config.Config, store *db.Store, blob storage.Store) (*Summary, error) {
	sum := &Summary{}
	users := map[string]model.User{}
	for _, spec := range []struct {
		username, display, role string
	}{
		{"linjian", "林见", "member"},
		{"mingjing", "明镜", "member"},
		{"suran", "苏苒", "member"},
		{"hezhi", "贺知", "member"},
		{"chenlu", "陈鹿", "member"},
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
	for _, cover := range [][]byte{postcardCover, botanicalCover, firefliesCover, inksCover, soundCover, journalCover, labelCover, letterCover} {
		if err := blob.Put(ctx, "covers/"+sha256Hex(cover), cover, "image/jpeg"); err != nil {
			return nil, fmt.Errorf("保存样例封面: %w", err)
		}
	}
	works := append(sampleWorks(users, now), impactWorks(users, now)...)
	works = append(works, fieldNotes(users, now)...)
	works = append(works, summerLetter(users, now))
	created := map[string]bool{}
	for _, sw := range works {
		createdWork, createdVersions, skipped, err := ensureWork(ctx, store, blob, sw, now)
		if err != nil {
			return nil, fmt.Errorf("seed 作品 %s 失败: %w", sw.Title, err)
		}
		if createdWork {
			created[sw.ID] = true
			sum.WorksCreated++
		}
		sum.VersionsCreated += createdVersions
		sum.Skipped += skipped
	}
	if err := seedExhibitions(ctx, store, users, created); err != nil {
		return nil, err
	}
	if err := seedThanks(ctx, store, users, created, now); err != nil {
		return nil, err
	}
	if err := seedSocial(ctx, store, users, created, now); err != nil {
		return nil, err
	}
	if err := seedReports(ctx, store, users, now); err != nil {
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
	_, err := db.One[model.Work](ctx, store.Pool, `select * from works where id=$1`, sw.ID)
	if err == db.ErrNotFound {
		kindArg := any(nil)
		if sw.Kind != "" {
			kindArg = sw.Kind
		}
		kindSource := sw.KindSource
		if kindSource == "" {
			kindSource = "auto"
		}
		docSubtype := any(nil)
		if sw.DocSubtype != "" {
			docSubtype = sw.DocSubtype
		}
		issuesVisibility := "internal"
		if sw.Visibility == "public" {
			issuesVisibility = "public"
		}
		var firstPublished *time.Time
		for _, sv := range sw.Versions {
			if seedStatus(sv) != workstate.VersionPublished {
				continue
			}
			if firstPublished == nil || sv.PublishedAt.Before(*firstPublished) {
				p := sv.PublishedAt
				firstPublished = &p
			}
		}
		publishedAt := any(nil)
		if firstPublished != nil {
			publishedAt = *firstPublished
		}
		slugLockedAt := any(nil)
		if firstPublished != nil {
			slugLockedAt = *firstPublished
		}
		archivedAt := any(nil)
		if sw.ArchivedAt != nil {
			archivedAt = *sw.ArchivedAt
		}
		_, err = store.Pool.Exec(ctx, `insert into works(
				id,owner_id,title,kind,kind_source,kind_confidence,doc_subtype,summary,visibility,allow_fork,
				featured,tags,cover,environment,network,revision,ever_public,published_at,archived_at,created_at,updated_at,
				slug,slug_locked_at,legal_defaults,moderation_state,issues_enabled,issues_visibility,allow_download,show_install_count,is_sample)
			values($1,$2,$3,$4,$5,'high',$6,$7,$8,$9,$10,$11,$12,$13,$14,1,($8='public'),$15,$16,$17,$18,$19,$20,'{}'::jsonb,'clear',true,$21,true,true,true)`,
			sw.ID, sw.Owner, sw.Title, kindArg, kindSource, docSubtype, sw.Summary, sw.Visibility, sw.AllowFork,
			sw.Featured, sw.Tags, sw.Cover, sw.Environment, sw.Network, publishedAt, archivedAt, now, now,
			sw.Slug, slugLockedAt, issuesVisibility)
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
		if err := ensureVersion(ctx, store, blob, sw, sv, versionID, now); err != nil {
			return created, createdVersions, skipped, err
		}
		createdVersions++
	}

	// 指针与归档/治理状态每次都按全量版本重算，保证幂等且能修复半成品数据。
	if err := refreshPointers(ctx, store, sw.ID, now); err != nil {
		return created, createdVersions, skipped, err
	}
	if err := ensureGovernance(ctx, store, sw, now); err != nil {
		return created, createdVersions, skipped, err
	}
	return created, createdVersions, skipped, nil
}

// ensureVersion 写出确定性 tarball、manifest 与文件 blob，并插入版本行。
func ensureVersion(ctx context.Context, store *db.Store, blob storage.Store, sw seedWork, sv seedVersion, versionID string, now time.Time) error {
	files := seedFiles(sv)
	if len(files) == 0 {
		return fmt.Errorf("样例版本 %s %s 没有文件", sw.Title, sv.Semver)
	}
	distFiles := make([]dist.File, 0, len(files))
	for _, f := range files {
		distFiles = append(distFiles, dist.File{Path: f.Path, Data: f.Data})
	}
	res, err := dist.Build(distFiles)
	if err != nil {
		return fmt.Errorf("样例 %s %s 生成确定性 tarball 失败: %w", sw.Title, sv.Semver, err)
	}
	kind := sw.Kind
	if kind == "" {
		kind = "bundle"
	}
	ownerName := sw.OwnerName
	if ownerName == "" {
		ownerName = "linjian"
	}
	pkg := "@" + ownerName + "/" + sw.Slug
	license := sv.License
	if len(license) == 0 {
		license = licenseUnspecified
	}
	licenseSource := sv.LicenseSource
	if licenseSource == "" {
		licenseSource = "legacy"
	}
	copyright := sv.Copyright
	if len(copyright) == 0 {
		copyright = json.RawMessage(`{}`)
	}
	detection := sv.LegalDetection
	if len(detection) == 0 {
		detection = json.RawMessage(`{}`)
	}
	manifestJSON, manifestSHA, err := dist.BuildManifest(res, pkg, strings.TrimPrefix(strings.ToLower(sv.Semver), "v"), kind, distFiles, license, copyright)
	if err != nil {
		return fmt.Errorf("样例 %s %s 生成版本清单失败: %w", sw.Title, sv.Semver, err)
	}
	metas := make([]model.FileMeta, 0, len(files))
	for _, f := range distFiles {
		metas = append(metas, model.FileMeta{
			Path: f.Path, Size: int64(len(f.Data)), SHA256: "sha256:" + sha256Hex(f.Data), ContentType: artifacts.ContentTypeFor(f.Path),
		})
	}
	digest, err := artifacts.Digest(metas)
	if err != nil {
		return err
	}
	// 写内容寻址对象：tarball、manifest、每个文件（预览从 blob 读取）。
	if err := putBlob(ctx, store, blob, res.SHA256, res.Tarball, dist.ContentType, now); err != nil {
		return err
	}
	if err := putObject(ctx, store, blob, manifestKey(manifestSHA), manifestSHA, manifestJSON, "application/json", now); err != nil {
		return err
	}
	for i, f := range distFiles {
		if err := putBlob(ctx, store, blob, metas[i].SHA256, f.Data, metas[i].ContentType, now); err != nil {
			return err
		}
	}
	filesJSON, _ := json.Marshal(metas)
	reqJSON, _ := json.Marshal(sv.Required)

	if sv.Required == nil {
		reqJSON = []byte("[]")
	}

	status := seedStatus(sv)
	previewEntry := any(nil)
	if entry := seedPreviewEntry(sv, metas); entry != "" {
		previewEntry = entry
	}
	licenseJSON := json.RawMessage(license)
	if err := json.Unmarshal(licenseJSON, &struct{}{}); err != nil {
		return fmt.Errorf("样例 %s 协议 JSON 非法: %w", sw.Title, err)
	}
	distSize := res.Size
	_, err = store.Pool.Exec(ctx, `insert into work_versions(
			id,work_id,semver,notes,status,digest,format_check,prerelease,
			license,license_source,copyright,legal_detection,
			dist_sha256,dist_size,manifest_sha256,dist_format,scan_state,scan_findings,scanned_at,
			source_type,source_label,preview_entry,files,requirements,relations,profile,yaji_manifest,created_at,published_at,withdrawn_at)
		values($1,$2,$3,$4,$5,$6,'passed',$7,$8,$9,$10,$11,$12,$13,$14,$15,'passed','[]',$16,
			'upload','本地上传',$17,$18,$19,$20,$21,'{}'::jsonb,$22,$23,$24)`,
		versionID, sw.ID, sv.Semver, sv.Notes, status, digest, sv.Prerelease,
		license, licenseSource, copyright, detection,
		"sha256:"+res.SHA256, distSize, "sha256:"+manifestSHA, res.Format, now,
		previewEntry, filesJSON, reqJSON, sv.Creation.Relations, sv.Creation.Profile, now, sv.PublishedAt, withdrawnAt(status, sv))
	if err != nil {
		return fmt.Errorf("插入样例版本 %s %s 失败: %w", sw.Title, sv.Semver, err)
	}
	return nil
}

func seedStatus(sv seedVersion) string {
	if sv.Status == "" {
		return workstate.VersionPublished
	}
	return sv.Status
}

func withdrawnAt(status string, sv seedVersion) any {
	if status == workstate.VersionWithdrawn {
		return sv.PublishedAt
	}
	return nil
}

func seedPreviewEntry(sv seedVersion, metas []model.FileMeta) string {
	if sv.PreviewEntry != "" {
		return sv.PreviewEntry
	}
	// 有主文档时选主文档；文档集没有主文档时留空，由详情页生成目录。
	for _, candidate := range []string{"README.md", "index.md", "index.html"} {
		for _, m := range metas {
			if m.Path == candidate {
				return candidate
			}
		}
	}
	if len(metas) == 1 && (strings.HasSuffix(metas[0].Path, ".html") || strings.HasSuffix(metas[0].Path, ".md")) {
		return metas[0].Path
	}
	return ""
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// putBlob 写 content-addressed 对象并累计引用计数。相同字节只存一份。
func putBlob(ctx context.Context, store *db.Store, blob storage.Store, sha string, data []byte, contentType string, now time.Time) error {
	return putObject(ctx, store, blob, blobKey(sha), sha, data, contentType, now)
}

// putObject 写对象存储并把同一摘要计入 blobs 引用计数。
func putObject(ctx context.Context, store *db.Store, blob storage.Store, key, sha string, data []byte, contentType string, now time.Time) error {
	if err := blob.Put(ctx, key, data, contentType); err != nil {
		return fmt.Errorf("写入 blob %s 失败: %w", sha, err)
	}
	canonical := sha
	if !strings.HasPrefix(canonical, "sha256:") {
		canonical = "sha256:" + canonical
	}
	_, err := store.Pool.Exec(ctx, `insert into blobs(sha256,size,content_type,ref_count,created_at)
		values($1,$2,$3,1,$4)
		on conflict (sha256) do update set ref_count = blobs.ref_count + 1`,
		canonical, len(data), contentType, now)
	if err != nil {
		return fmt.Errorf("记录 blob %s 失败: %w", sha, err)
	}
	return nil
}

func blobKey(sha string) string {
	sha = strings.TrimPrefix(strings.ToLower(sha), "sha256:")
	if len(sha) < 4 {
		return "blobs/sha256/invalid/" + sha
	}
	return "blobs/sha256/" + sha[:2] + "/" + sha[2:4] + "/" + sha
}

func manifestKey(sha string) string {
	sha = strings.TrimPrefix(strings.ToLower(sha), "sha256:")
	if len(sha) < 4 {
		return "manifests/sha256/invalid/" + sha + ".json"
	}
	return "manifests/sha256/" + sha[:2] + "/" + sha[2:4] + "/" + sha + ".json"
}

// refreshPointers 按全量已发布版本重算 default/latest，保证样例与生产语义一致。
func refreshPointers(ctx context.Context, store *db.Store, workID string, now time.Time) error {
	rows, err := store.Pool.Query(ctx, `select id,work_id,semver,status,prerelease,published_at from work_versions where work_id=$1`, workID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var refs []workstate.VersionRef
	for rows.Next() {
		var ref workstate.VersionRef
		var publishedAt *time.Time
		if err := rows.Scan(&ref.ID, &ref.WorkID, &ref.Semver, &ref.Status, &ref.Prerelease, &publishedAt); err != nil {
			return err
		}
		ref.PublishedAt = publishedAt
		refs = append(refs, ref)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	sel := workstate.SelectVersions(refs)
	var publishedAt any
	if sel.Latest != nil && sel.Latest.PublishedAt != nil {
		publishedAt = *sel.Latest.PublishedAt
	}
	_, err = store.Pool.Exec(ctx, `update works set default_version_id=$2, latest_version_id=$3,
		published_at=coalesce($4, published_at), updated_at=$5 where id=$1`,
		workID, nullableID(sel.DefaultID()), nullableID(sel.LatestID()), publishedAt, now)
	return err
}

func nullableID(id string) any {
	if id == "" {
		return nil
	}
	return id
}

// ensureGovernance 写入下架动作、申诉与归档状态；重复执行保持幂等。
func ensureGovernance(ctx context.Context, store *db.Store, sw seedWork, now time.Time) error {
	if sw.ArchivedAt != nil {
		if _, err := store.Pool.Exec(ctx, `update works set archived_at=coalesce(archived_at,$2) where id=$1`, sw.ID, *sw.ArchivedAt); err != nil {
			return err
		}
	}
	if sw.Takedown == nil {
		return nil
	}
	actionID := ids.Stable("wma", sw.Slug)
	_, err := store.Pool.Exec(ctx, `insert into work_moderation_actions(
			id,work_id,scope,action,category,reason_internal,reason_public,actor_id,created_at)
		values($1,$2,'work','takedown',$3,$4,$5,$6,$7) on conflict (id) do nothing`,
		actionID, sw.ID, sw.Takedown.Category, sw.Takedown.InternalReason, sw.Takedown.PublicNotice,
		ids.Stable("usr", "admin"), now)
	if err != nil {
		return err
	}
	_, err = store.Pool.Exec(ctx, `update works set moderation_state='taken_down',
		taken_down_at=coalesce(taken_down_at,$2), takedown_action_id=$3 where id=$1`,
		sw.ID, now, actionID)
	if err != nil {
		return err
	}
	if sw.Takedown.AppealMessage != "" {
		appealID := ids.Stable("wap", sw.Slug)
		_, err = store.Pool.Exec(ctx, `insert into work_appeals(id,work_id,action_id,owner_id,message,status,created_at)
			values($1,$2,$3,$4,$5,'open',$6) on conflict (id) do nothing`,
			appealID, sw.ID, actionID, sw.Owner, sw.Takedown.AppealMessage, now)
		if err != nil {
			return err
		}
	}
	return nil
}

func seedVersionID(workID, semver string) string {
	slug := strings.NewReplacer(".", "", "-", "", "+", "").Replace(semver)
	workSlug := strings.TrimPrefix(workID, "wk_seed")
	return ids.Stable("ver", workSlug+slug)
}

func seedSocial(ctx context.Context, store *db.Store, users map[string]model.User, created map[string]bool, now time.Time) error {
	linjian := users["linjian"]
	mingjing := users["mingjing"]
	since := now.AddDate(0, 0, -32)
	for _, pair := range []struct {
		user, work     string
		like, bookmark bool
	}{
		{mingjing.ID, "weeklynotes", true, true}, {mingjing.ID, "ridge", true, false},
		{linjian.ID, "trailspa", true, false}, {mingjing.ID, "wenjibundle", false, true}, {linjian.ID, "ridge", false, true},
	} {
		work := ids.Stable("wk", pair.work)
		if !created[work] {
			continue
		}
		if pair.like {
			if _, err := store.Exec(ctx, `insert into likes(user_id,work_id,created_at) values($1,$2,$3) on conflict do nothing`, pair.user, work, since); err != nil {
				return err
			}
		}
		if pair.bookmark {
			if _, err := store.Exec(ctx, `insert into bookmarks(user_id,work_id,created_at) values($1,$2,$3) on conflict do nothing`, pair.user, work, since); err != nil {
				return err
			}
		}
	}
	if created[ids.Stable("wk", "riversounds")] {
		if _, err := store.Exec(ctx, `insert into user_follows(follower_id,followee_id,created_at) values($1,$2,$3) on conflict do nothing`, linjian.ID, users["suran"].ID, since); err != nil {
			return err
		}
	}
	return seedInbox(ctx, store, created)
}

func seedReports(ctx context.Context, store *db.Store, users map[string]model.User, now time.Time) error {
	id := ids.Stable("rpt", "weeklynotes")
	workID := ids.Stable("wk", "weeklynotes")
	versionID := seedVersionID(workID, "v1.2.0")
	// 0013 后旧 feedback 表已删除；seed 写入 P2 私密 reports（仅管理员可见内部理由）。
	_, err := store.Pool.Exec(ctx, `insert into reports(id,work_id,version_id,reporter_id,category,detail,status,created_at,updated_at)
		values($1,$2,$3,$4,'other',$5,'open',$6,$6) on conflict (id) do nothing`,
		id, workID, versionID, users["mingjing"].ID,
		"当输入里没有负责人时，v1.2.0 周报的「负责人」与下周计划可能不准确。样例举报用于后台举报队列演示。",
		now)
	return err
}

func seedFiles(sv seedVersion) []artifacts.SourceFile {
	if len(sv.Files) > 0 {
		return sv.Files
	}
	if len(sv.Raw) > 0 {
		filename := sv.Filename
		if filename == "" {
			filename = "index.html"
		}
		return []artifacts.SourceFile{{Path: filename, Data: sv.Raw}}
	}
	return nil
}

// sampleWorks 生成开发样例内容。所有字节均在此构造，seed 上传的正是这些字节。
func sampleWorks(u map[string]model.User, now time.Time) []seedWork {
	linjian := u["linjian"].ID
	mingjing := u["mingjing"].ID
	base := now.AddDate(0, 0, -30)
	archivedAt := base.Add(12 * 24 * time.Hour)
	skillV1 := skillPackage("weekly-notes", "把零散工作记录整理成结构化周报。", "v1.1 版：输出摘要、完成项与风险。", false)
	skillV2 := skillPackage("weekly-notes", "把零散工作记录整理成结构化周报，按进展、负责人、下周计划、风险四栏输出。", "v1.2 版：新增负责人和下周计划校验。", true)
	ridgeV12 := ridgeHTML("1.2.0", "#6b8e7b")
	ridgeV13 := postcard
	spa := spaPackage()
	cityDocs := []artifacts.SourceFile{
		{Path: "README.md", Data: []byte("# 城市索引\n\n一份按步行时间组织城市观察的文档。\n")},
		{Path: "chapters/01-morning.md", Data: []byte("# 早晨\n\n市场与街角。\n")},
		{Path: "chapters/02-night.md", Data: []byte("# 夜晚\n\n车站与灯。\n")},
	}
	prompt := "# 标题助手\n\n输入一段工作记录，输出不超过 12 个字的标题。\n\n要求：\n1. 保留具体名词；\n2. 不使用夸张形容词；\n3. 同时给出一个备选标题。\n"
	walkPrompt := "# 城市漫步\n\n给出一段 20 分钟步行观察路线，包含三个具体地点。\n"
	mitLicense := "MIT License\n\nCopyright (c) 2026 林见\n\nPermission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the \"Software\"), to deal in the Software without restriction.\n"
	apacheLicense := "Apache License\nVersion 2.0, January 2004\nhttp://www.apache.org/licenses/\n\nCopyright 2026 林见\n"
	conflictPackage := "{\n  \"name\": \"legal-conflict\",\n  \"version\": \"1.0.0\",\n  \"license\": \"MIT\"\n}\n"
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
		{Path: "plugin.json", Data: []byte(`{
  "name": "palette-lab",
  "version": "0.1.0",
  "description": "取色与配色实验插件样例；仅用于核对分发结构，未在真实客户端验收。"
}
`)},
		{Path: "README.md", Data: []byte("# Palette Lab\n\n插件样例。首版只登记、核对与获取，不自动安装。\n")},
		{Path: "skills/palette/SKILL.md", Data: []byte("---\nname: palette\ndescription: 从一张描述生成配色草案。\n---\n\n# Palette\n\n给出主色、辅色与对比度建议。\n")},
	}
	bundleFiles := []artifacts.SourceFile{
		{Path: "data/east.csv", Data: []byte("city,minutes\n苏州河,18\n武康路,25\n")},
		{Path: "assets/palette.bin", Data: []byte{0x00, 0x01, 0x02, 0xff, 0x10, 0x20, 0x30}},
		{Path: "notes.md", Data: []byte("# 混合文件包\n\n无明确文档/网页/Skill 语义，按文件包分发。\n")},
	}
	privateSkill := skillPackage("private-notes", "仅用于验证私有资源拒绝访问的样例。", "私有版本。", false)
	return []seedWork{
		{
			ID: ids.Stable("wk", "autumnletter"), Owner: u["chenlu"].ID, OwnerName: "chenlu", Title: "寄一封有落叶的信", Slug: "autumn-letter", Kind: "prompt",
			Summary: "从一片叶子的纹路开始，写一封给远方朋友的信。", Tags: []string{"书信", "自然"}, Cover: "letters", Environment: "offline", Visibility: "public",
			Versions: []seedVersion{{Semver: "v1.0.0", Notes: "初版。", Filename: "prompt.md", PublishedAt: now.AddDate(0, 0, -3), License: licenseUnspecified, LicenseSource: "default",
				Raw: []byte(`请问我在哪里捡到这片落叶、它摸起来像什么、我想起了谁。用我的三个回答给那个人写一封短信。

从当时听见的一个声音写起。中间留一句只有我们两人才懂的话，结尾邀请对方也捡一片叶子寄来。不捏造共同经历。`)}},
		},
		{
			ID: ids.Stable("wk", "smallpress"), Owner: mingjing, OwnerName: "mingjing", Title: "小报排版手记", Slug: "small-press", Kind: "doc", DocSubtype: "single",
			Summary: "如何把一页街坊小报排得清楚好读。", Tags: []string{"设计", "排版"}, Cover: "atlas", Environment: "offline", Visibility: "public",
			Versions: []seedVersion{{Semver: "v1.0.0", Notes: "初版。", Filename: "index.md", PublishedAt: now.AddDate(0, 0, -4), License: licenseUnspecified, LicenseSource: "default",
				Raw: []byte(`# 小报排版手记

## 先折一下纸

把 A4 纸沿长边对折，左边留给一段采访，右边放图片和三则短讯。中间空出一指宽，折痕不会吃掉文字。

## 退后三步

把样张贴在墙上。先看见的应该是头条和照片。如果抢眼的是日期和栏目名，就把它们的字号再降一级。

## 在柜台边试读

拿给买早饭的邻居看。等他收好零钱，问他记住了哪句话，把那句话移到第一段。`)}},
		},
		{
			ID: ids.Stable("wk", "weeklynotes"), Owner: linjian, OwnerName: "linjian", Title: "周报速写", Slug: "weekly-notes", Kind: "skill",
			Summary: "把零散工作记录整理成结构化周报，适合内网与离线环境。",
			Tags:    []string{"工作效率", "周报"}, AllowFork: true, Featured: true,
			Cover: "notes", Environment: "client", Network: "本地工作区", Visibility: "public",
			Versions: []seedVersion{
				{Semver: "v1.1.0", Notes: "首版周报结构。", Files: skillV1, PublishedAt: base, License: licenseMIT, LicenseSource: "detected", Copyright: copyrightLinjian, LegalDetection: detectMIT},
				{Semver: "v1.2.0", Notes: "新增负责人与下周计划校验。", Creation: creation.Declaration{Profile: creation.Profile{
					Capability: &creation.Capability{Task: "将工作记录整理成结构化周报", Input: "本地项目记录、负责人和日期", Output: "包含进展、负责人、下周计划和风险的 Markdown 周报", Usage: "使用包内 SKILL.md 和 references/format.md，保留缺失字段供用户确认。"},
					Showcase: &creation.Showcase{Headline: "把三条零散记录，整理成一页周报", Examples: []creation.Example{
						{Label: "搜索上线", Before: "周一，搜索上线了。\n周二，小陈跟进试用反馈。\n周五，移动端下周三前改完，另有两款旧机型没测。", After: "进展　新版搜索已上线\n负责人　小陈跟进试用反馈\n下周计划　周三前完成移动端适配\n风险　两款旧机型仍待验证"},
						{Label: "展览筹备", Before: "周二，林舟定下了 12 件展品。下周印手册，印厂还没给交期。", After: "进展　已选定 12 件展品\n负责人　林舟完成选品\n下周计划　印制展览手册\n风险　印厂交期待确认"},
						{Label: "小组调研", Before: "回收了 18 份问卷。小何下周约三位读者访谈，时间还没敲定。", After: "进展　收回 18 份问卷\n负责人　小何跟进访谈\n下周计划　约访 3 位读者\n风险　访谈时间待确认"},
					}},
				}}, Files: skillV2, PublishedAt: base.Add(5 * 24 * time.Hour),
					Required: []string{"支持 Agent Skills 的客户端", "无需公网"}, License: licenseMIT, LicenseSource: "detected", Copyright: copyrightLinjian, LegalDetection: detectMIT},
				{Semver: "v1.3.0-rc.1", Notes: "预发布：调整校验顺序。", Files: skillV2, PublishedAt: base.Add(6 * 24 * time.Hour), Prerelease: true, License: licenseMIT, LicenseSource: "detected", Copyright: copyrightLinjian, LegalDetection: detectMIT},
			},
		},
		{
			ID: ids.Stable("wk", "ridge"), Owner: mingjing, OwnerName: "mingjing", Title: "山脊线", Slug: "ridge", Kind: "site",
			Summary: "单文件交互山脊线生成器，只用包内资源。",
			Tags:    []string{"可视化", "实验"}, AllowFork: true, Featured: true,
			Cover: "upload:" + sha256Hex(postcardCover), Environment: "offline", Network: "本地静态资源", Visibility: "public",
			Versions: []seedVersion{
				{Semver: "v1.2.0", Notes: "调整山脊密度。", Filename: "index.html", Raw: ridgeV12, PublishedAt: base.Add(2 * 24 * time.Hour), License: licenseUnspecified, LicenseSource: "default"},
				{Semver: "v1.3.0", Notes: "新增配色切换。", Creation: creation.Declaration{Profile: creation.Profile{
					Capability: &creation.Capability{Task: "生成可交互的山景网页", Input: "天空与山脊配色", Output: "离线 HTML 明信片", Usage: "在授权的本地副本中调整色板并预览 index.html。"}, Showcase: &creation.Showcase{Headline: "把一天的光，画成一张山景明信片"}}}, Filename: "index.html", Raw: ridgeV13, PublishedAt: base.Add(8 * 24 * time.Hour), License: licenseUnspecified, LicenseSource: "default"},
			},
		},
		{
			ID: ids.Stable("wk", "designweekly"), Owner: mingjing, OwnerName: "mingjing", Title: "设计周刊 · 第 12 期", Slug: "design-weekly", Kind: "doc", DocSubtype: "single",
			Summary: "用周报速写梳理了设计评审的结论、负责人和下一步。", Tags: []string{"设计", "周报"}, Cover: "atlas", Environment: "offline", Visibility: "public",
			Versions: []seedVersion{{Semver: "v1.0.0", Notes: "整理本周设计评审。", Filename: "index.md", Raw: []byte(`# 设计周刊 · 第 12 期

## 本周定下来的事情

夜间配色已通过评审。我们保留了雾绿背景，降低了辅助线的亮度，让长时间阅读更舒适。

## 下周三，图标评审

小雨会展示两套图标。请大家先在手机上试一试，记录第一眼没认出来的图标。

## 还需要确认

旧机型上的文字对比度仍待复核。
`), PublishedAt: base.Add(17 * 24 * time.Hour), License: licenseUnspecified, LicenseSource: "default", Creation: creation.Declaration{Relations: []creation.Relation{{Kind: creation.CreatedWith, VersionID: seedVersionID(ids.Stable("wk", "weeklynotes"), "v1.2.0")}}}}},
		},
		{
			ID: ids.Stable("wk", "trailspa"), Owner: linjian, OwnerName: "linjian", Title: "步道 SPA", Slug: "trail-spa", Kind: "site",
			Summary: "打包 SPA 样例，入口与资源均来自包内。",
			Tags:    []string{"可视化", "地图"}, AllowFork: true, Featured: false,
			Cover: "mapkit", Environment: "offline", Network: "本地静态资源", Visibility: "public",
			Versions: []seedVersion{
				{Semver: "v1.0.0", Notes: "可独立打开的打包 SPA。", Files: spa, PublishedAt: base.Add(3 * 24 * time.Hour), License: licenseUnspecified, LicenseSource: "default"},
			},
		},
		{
			ID: ids.Stable("wk", "cityindex"), Owner: linjian, OwnerName: "linjian", Title: "城市索引", Slug: "city-index", Kind: "doc", DocSubtype: "collection",
			Summary: "按步行时间组织城市观察的多文档集。",
			Tags:    []string{"阅读", "城市"}, AllowFork: false, Featured: false,
			Cover: "mapkit", Environment: "offline", Network: "只读", Visibility: "public",
			Versions: []seedVersion{
				{Semver: "v1.0.0", Notes: "初版文档集。", Creation: creation.Declaration{Relations: []creation.Relation{{Kind: creation.CreatedWith, VersionID: seedVersionID(ids.Stable("wk", "titlehelper"), "v1.0.0")}}}, Files: cityDocs, PublishedAt: base.Add(4 * 24 * time.Hour), License: licenseUnspecified, LicenseSource: "default"},
			},
		},
		{
			ID: ids.Stable("wk", "titlehelper"), Owner: linjian, OwnerName: "linjian", Title: "标题助手", Slug: "title-helper", Kind: "prompt",
			Summary: "给工作记录起一个克制、具体的标题。",
			Tags:    []string{"写作", "提示词"}, AllowFork: false, Featured: false,
			Cover: "letters", Environment: "client", Network: "本地工作区", Visibility: "public",
			Versions: []seedVersion{
				{Semver: "v1.0.0", Notes: "提示词初版。", Creation: creation.Declaration{Profile: creation.Profile{
					Showcase: &creation.Showcase{Headline: "给一段工作记录拟两个短标题", Examples: []creation.Example{
						{Label: "图书馆", Before: "这周把图书馆的借阅机搬到了南门。读者在闭馆后也可以还书了。", After: "南门新增夜间还书点\n备选　闭馆后也能还书了"},
						{Label: "社区花园", Before: "志愿者周末在社区花园栽了十棵桂花树，秋天经过这里就能闻到花香。", After: "社区花园添十棵桂花树\n备选　周末种下十棵桂花树"},
						{Label: "产品更新", Before: "本周把离线阅读功能加到了移动端，用户可以在没有网络时继续看收藏的文章。", After: "手机支持离线阅读\n备选　收藏文章可离线看"},
					}},
					Capability: &creation.Capability{Task: "给工作记录拟标题", Input: "工作记录", Output: "短标题", Usage: "读取 prompt.md，在本地对用户指定的材料试用。"}}}, Filename: "prompt.md", Raw: []byte(prompt), PublishedAt: base.Add(6 * 24 * time.Hour), License: licenseUnspecified, LicenseSource: "default"},
			},
		},
		{
			ID: ids.Stable("wk", "knowledge"), Owner: linjian, OwnerName: "linjian", Title: "内网知识库连接", Slug: "knowledge", Kind: "mcp",
			Summary: "MCP 连接描述样例：只登记描述与风险，不托管远程服务。",
			Tags:    []string{"MCP", "内网"}, AllowFork: false, Featured: false,
			Cover: "connector", Environment: "intranet", Network: "受控内网端点", Visibility: "public",
			Versions: []seedVersion{
				{Semver: "v1.0.0", Notes: "Streamable HTTP 连接描述。", Filename: "server.json", Raw: []byte(mcpDoc), PublishedAt: base.Add(7 * 24 * time.Hour), License: licenseUnspecified, LicenseSource: "default"},
			},
		},
		{
			ID: ids.Stable("wk", "palettelab"), Owner: mingjing, OwnerName: "mingjing", Title: "配色实验室", Slug: "palette-lab", Kind: "plugin", KindSource: "manifest",
			Summary: "插件分发结构样例；未在真实客户端验收，不自动安装。",
			Tags:    []string{"插件", "配色"}, AllowFork: false, Featured: false,
			Cover: "spectrum", Environment: "client", Network: "按声明安装", Visibility: "public",
			Versions: []seedVersion{
				{Semver: "v0.1.0", Notes: "结构样例。", Files: pluginFiles, PublishedAt: base.Add(9 * 24 * time.Hour), License: licenseUnspecified, LicenseSource: "default"},
			},
		},
		{
			ID: ids.Stable("wk", "privatenotes"), Owner: linjian, OwnerName: "linjian", Title: "私有周报草稿", Slug: "private-notes", Kind: "skill",
			Summary: "私有作品，用于验证拒绝访问。",
			Tags:    []string{"私有"}, AllowFork: false, Featured: false,
			Cover: "notes", Environment: "client", Network: "本地工作区", Visibility: "private",
			Versions: []seedVersion{
				{Semver: "v1.0.0", Notes: "私有版本。", Files: privateSkill, PublishedAt: base.Add(10 * 24 * time.Hour), License: licenseUnspecified, LicenseSource: "default"},
			},
		},
		{
			ID: ids.Stable("wk", "citywalk"), Owner: linjian, OwnerName: "linjian", Title: "城市漫步", Slug: "cheng-shi-man-bu", Kind: "prompt",
			Summary: "用二十分钟走过三个街角，沿途观察光线、声音和人。",
			Tags:    []string{"城市", "提示词"}, AllowFork: false, Featured: false,
			Cover: "city", Environment: "client", Network: "本地工作区", Visibility: "public",
			Versions: []seedVersion{
				{Semver: "v1.0.0", Notes: "首版。", Creation: creation.Declaration{Profile: creation.Profile{
					Capability: &creation.Capability{Task: "设计一条步行观察路线", Input: "街区和想观察的主题", Output: "一份包含三站的 20 分钟观察计划", Usage: "按 prompt.md 处理用户提供的地点，先核实路线与开放条件。"},
					Showcase: &creation.Showcase{Headline: "沿着傍晚的灯光散步二十分钟", Examples: []creation.Example{
						{Label: "傍晚灯光", Before: "想在河边的老街散散步。附近有一家书店、一座石桥和一个电车站。", After: "前 5 分钟　书店橱窗，找第一盏亮起的灯。\n接着 8 分钟　沿河走到石桥，观察水里的倒影。\n最后 7 分钟　在电车站看车窗里的街景。"},
						{Label: "雨后街道", Before: "刚下过雨，想在菜场、梧桐巷和屋檐画廊附近慢慢走，听听雨声。", After: "前 6 分钟　在菜场听雨滴敲打棚顶。\n接着 9 分钟　沿梧桐巷听树叶滴水。\n最后 5 分钟　在画廊檐下听脚步声。"},
						{Label: "清晨色彩", Before: "附近有花店、面包房和小公园，想在晨光里找三种颜色。", After: "前 5 分钟　花店门前，找一抹新绿。\n接着 7 分钟　面包房外，看看焦糖色。\n最后 8 分钟　走进小公园，抬头找天蓝。"},
					}},
				}}, Filename: "prompt.md", Raw: []byte(walkPrompt), PublishedAt: base.Add(11 * 24 * time.Hour), License: licenseUnspecified, LicenseSource: "default"},
			},
		},
		{
			ID: ids.Stable("wk", "wenjibundle"), Owner: mingjing, OwnerName: "mingjing", Title: "混合文件包", Slug: "mixed-files", Kind: "bundle", KindSource: "user",
			Summary: "无明确文档/网页/Skill 语义的混合文件包，下载为主。",
			Tags:    []string{"文件"}, AllowFork: false, Featured: false,
			Cover: "files", Environment: "offline", Network: "只读", Visibility: "public",
			Versions: []seedVersion{
				{Semver: "v1.0.0", Notes: "文件包样例。", Files: bundleFiles, PublishedAt: base.Add(12 * 24 * time.Hour), License: licenseUnspecified, LicenseSource: "default"},
			},
		},
		{
			ID: ids.Stable("wk", "legalmit"), Owner: linjian, OwnerName: "linjian", Title: "协议样例 MIT", Slug: "legal-mit", Kind: "prompt",
			Summary: "从 LICENSE 自动发现 MIT 的样例。",
			Tags:    []string{"法务"}, AllowFork: false, Featured: false,
			Cover: "notes", Environment: "client", Network: "本地工作区", Visibility: "public",
			Versions: []seedVersion{
				{Semver: "v1.0.0", Notes: "MIT 样例。", Files: []artifacts.SourceFile{{Path: "prompt.md", Data: []byte(prompt)}, {Path: "LICENSE", Data: []byte(mitLicense)}}, PublishedAt: base.Add(13 * 24 * time.Hour), License: licenseMIT, LicenseSource: "detected", Copyright: copyrightLinjian, LegalDetection: detectMIT},
			},
		},
		{
			ID: ids.Stable("wk", "legalconflict"), Owner: linjian, OwnerName: "linjian", Title: "协议冲突样例", Slug: "legal-conflict", Kind: "prompt",
			Summary: "清单声明 MIT、LICENSE 为 Apache-2.0；作者手动选择 Apache-2.0 为准，原始文件保留。",
			Tags:    []string{"法务", "冲突"}, AllowFork: false, Featured: false,
			Cover: "files", Environment: "client", Network: "本地工作区", Visibility: "public",
			Versions: []seedVersion{
				{Semver: "v1.0.0", Notes: "冲突选择样例。", Files: []artifacts.SourceFile{
					{Path: "prompt.md", Data: []byte(prompt)},
					{Path: "package.json", Data: []byte(conflictPackage)},
					{Path: "LICENSE", Data: []byte(apacheLicense)},
				}, PublishedAt: base.Add(14 * 24 * time.Hour), License: licenseApache, LicenseSource: "user", Copyright: copyrightLinjian,
					LegalDetection: json.RawMessage(`{"license":{"source":"manifest","confidence":"high","spdxId":"MIT","evidence":["package.json","LICENSE"],"conflict":true},"copyright":{"source":"license_file","confidence":"medium","notices":["Copyright 2026 林见"],"files":["LICENSE"]}}`)},
			},
		},
		{
			ID: ids.Stable("wk", "archivedsample"), Owner: linjian, OwnerName: "linjian", Title: "归档样例", Slug: "archived-sample", Kind: "doc",
			Summary: "已归档作品：公开可读、只读，发版/编辑停止。",
			Tags:    []string{"归档"}, AllowFork: true, Featured: false,
			Cover: "tide", Environment: "offline", Network: "只读", Visibility: "public", ArchivedAt: &archivedAt,
			Versions: []seedVersion{
				{Semver: "v1.0.0", Notes: "归档前最后一版。", Filename: "README.md", Raw: []byte(cityDocs[0].Data), PublishedAt: base.Add(15 * 24 * time.Hour), License: licenseUnspecified, LicenseSource: "default"},
			},
		},
		{
			ID: ids.Stable("wk", "takedownsample"), Owner: linjian, OwnerName: "linjian", Title: "下架样例", Slug: "takedown-sample", Kind: "site",
			Summary: "已被管理员下架：公开面 410/404，owner 可见通知与申诉。",
			Tags:    []string{"治理"}, AllowFork: true, Featured: false,
			Cover: "ridge", Environment: "offline", Network: "本地静态资源", Visibility: "public",
			Takedown: &seedTakedown{
				Category: "copyright", InternalReason: "权利方投诉：样例页面包含未授权素材。",
				PublicNotice: "该作品因版权投诉暂停分发。", AppealMessage: "已替换素材，请复核并恢复。",
			},
			Versions: []seedVersion{
				{Semver: "v1.0.0", Notes: "下架前版本。", Filename: "index.html", Raw: ridgeV12, PublishedAt: base.Add(16 * 24 * time.Hour), License: licenseUnspecified, LicenseSource: "default"},
			},
		},
		{
			ID: ids.Stable("wk", "betaonly"), Owner: mingjing, OwnerName: "mingjing", Title: "仅预发布样例", Slug: "beta-only", Kind: "site",
			Summary: "只有预发布版本的公开作品：进入发现流，但默认版本为空。",
			Tags:    []string{"预发布"}, AllowFork: true, Featured: false,
			Cover: "ridge", Environment: "offline", Network: "本地静态资源", Visibility: "public",
			Versions: []seedVersion{
				{Semver: "v0.2.0-beta.1", Notes: "首个预发布。", Filename: "index.html", Raw: ridgeV13, PublishedAt: base.Add(17 * 24 * time.Hour), Prerelease: true, License: licenseUnspecified, LicenseSource: "default"},
			},
		},
		{
			ID: ids.Stable("wk", "noversion"), Owner: linjian, OwnerName: "linjian", Title: "暂无可用版本样例", Slug: "no-version", Kind: "doc",
			Summary: "公开作品但所有版本已撤回：可被发现，不提供安装。",
			Tags:    []string{"空状态"}, AllowFork: false, Featured: false,
			Cover: "atlas", Environment: "offline", Network: "只读", Visibility: "public",
			Versions: []seedVersion{
				{Semver: "v1.0.0", Notes: "已撤回版本。", Filename: "README.md", Raw: []byte("# 已撤回\n"), PublishedAt: base.Add(18 * 24 * time.Hour), Status: workstate.VersionWithdrawn, License: licenseUnspecified, LicenseSource: "default"},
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
		files[0].Data = []byte(skill + "完成后逐项核对 references/checklist.md。\n")
		files[1].Data = []byte("# 周报结构\n\n1. 进展\n2. 负责人\n3. 下周计划\n4. 风险\n")
		files = append(files, artifacts.SourceFile{Path: "references/checklist.md", Data: []byte("# 校验清单\n\n- 缺失的负责人、日期或计划写待确认，不猜测或套用其他事项的负责人。\n- 区分已完成与计划中的工作。\n")})
	}
	return files
}

//go:embed postcard.jpg
var postcardCover []byte

//go:embed postcard.html
var postcard []byte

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
