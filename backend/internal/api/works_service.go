package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/model"
	"yaji/internal/storage"
)

var semverRe = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`)

// getWork 读取作品；不检查可见性。
func (s *Server) getWork(ctx context.Context, id string) (*model.Work, error) {
	w, err := db.One[model.Work](ctx, s.Store, `select * from works where id=$1`, id)
	if err != nil {
		if err == db.ErrNotFound {
			return nil, httpx.Err(http.StatusNotFound, "not_found", "作品不存在")
		}
		return nil, err
	}
	return w, nil
}

// getVersion 读取版本并解析文件清单。
func (s *Server) getVersion(ctx context.Context, id string) (*model.Version, error) {
	v, err := db.One[model.Version](ctx, s.Store, `select * from work_versions where id=$1`, id)
	if err != nil {
		if err == db.ErrNotFound {
			return nil, httpx.Err(http.StatusNotFound, "not_found", "版本不存在")
		}
		return nil, err
	}
	v.Decode()
	return v, nil
}

func (s *Server) getVersionInWork(ctx context.Context, workID, versionID string) (*model.Version, error) {
	v, err := db.One[model.Version](ctx, s.Store, `select * from work_versions where id=$1 and work_id=$2`, versionID, workID)
	if err != nil {
		if err == db.ErrNotFound {
			return nil, httpx.Err(http.StatusNotFound, "version_not_found", "版本不存在")
		}
		return nil, err
	}
	v.Decode()
	return v, nil
}

// canReadWork：公开作品所有人可读；私有作品仅所有者。管理员不能借管理身份读私有作品。
func canReadWork(actor *auth.Actor, w *model.Work) bool {
	if w == nil {
		return false
	}
	if w.ArchivedAt != nil {
		return actor != nil && actor.User.ID == w.OwnerID
	}
	if w.Visibility == "public" {
		return true
	}
	return actor != nil && actor.User.ID == w.OwnerID
}

// canReadVersion：所有者可读自己作品的任意状态；其他人只能读公开作品已发布版本。
// 已撤回版本不对其他用户提供（即使旧链接），避免把撤回当回退。
func canReadVersion(actor *auth.Actor, w *model.Work, v *model.Version) bool {
	if w == nil || v == nil {
		return false
	}
	if actor != nil && actor.User.ID == w.OwnerID {
		return true
	}
	if w.ArchivedAt != nil {
		return false
	}
	return w.Visibility == "public" && v.Status == "published"
}

func (s *Server) requireWorkVisible(r *http.Request, w *model.Work) error {
	if !canReadWork(s.actor(r), w) {
		return httpx.Err(http.StatusNotFound, "not_found", "作品不存在")
	}
	return nil
}

// visibleVersion 返回对外可见（已发布）的版本指针；推荐指针无效时返回 nil，不回退。
func (s *Server) visibleVersion(ctx context.Context, w *model.Work) (*model.Version, error) {
	if w.RecommendedVersionID == nil {
		return nil, nil
	}
	v, err := s.getVersion(ctx, *w.RecommendedVersionID)
	if err != nil {
		if ae, ok := err.(*httpx.APIError); ok && ae.HTTPStatus == http.StatusNotFound {
			return nil, nil
		}
		return nil, err
	}
	if v.WorkID != w.ID || v.Status != "published" {
		return nil, nil
	}
	return v, nil
}

type cardOwner struct {
	ID          string `db:"id"`
	DisplayName string `db:"display_name"`
}

type cardVersion struct {
	ID           string  `db:"id"`
	WorkID       string  `db:"work_id"`
	Status       string  `db:"status"`
	PreviewEntry *string `db:"preview_entry"`
}

type cardForkSrc struct {
	ID      string `db:"id"`
	Title   string `db:"title"`
	OwnerID string `db:"owner_id"`
}

type likeCountRow struct {
	WorkID string `db:"work_id"`
	Count  int64  `db:"count"`
}

// buildCards 批量补全 WorkCard 所需关联数据，避免发现流对每个作品逐条查询。
func (s *Server) buildCards(ctx context.Context, actor *auth.Actor, works []model.Work) ([]model.WorkCard, error) {
	out := make([]model.WorkCard, 0, len(works))
	if len(works) == 0 {
		return out, nil
	}
	ownerIDs := make([]string, 0, len(works))
	recIDs := make([]string, 0, len(works))
	workIDs := make([]string, 0, len(works))
	forkIDs := make([]string, 0, len(works))
	recSet := map[string]bool{}
	for _, w := range works {
		ownerIDs = append(ownerIDs, w.OwnerID)
		workIDs = append(workIDs, w.ID)
		if w.RecommendedVersionID != nil && !recSet[*w.RecommendedVersionID] {
			recIDs = append(recIDs, *w.RecommendedVersionID)
			recSet[*w.RecommendedVersionID] = true
		}
		if w.ForkedFromWorkID != nil {
			forkIDs = append(forkIDs, *w.ForkedFromWorkID)
		}
	}
	owners := map[string]string{}
	if rows, err := db.All[cardOwner](ctx, s.Store, `select id,display_name from users where id = any($1)`, uniq(ownerIDs)); err == nil {
		for _, r := range rows {
			owners[r.ID] = r.DisplayName
		}
	}
	recs := map[string]cardVersion{}
	if len(recIDs) > 0 {
		if rows, err := db.All[cardVersion](ctx, s.Store, `select id,work_id,status,preview_entry from work_versions where id = any($1)`, recIDs); err == nil {
			for _, r := range rows {
				recs[r.ID] = r
			}
		}
	}
	likes := map[string]int64{}
	if rows, err := db.All[likeCountRow](ctx, s.Store, `select work_id, count(*) as count from likes where work_id = any($1) group by work_id`, workIDs); err == nil {
		for _, r := range rows {
			likes[r.WorkID] = r.Count
		}
	}
	liked := map[string]bool{}
	bookmarked := map[string]bool{}
	if actor != nil {
		if rows, err := db.All[struct {
			WorkID string `db:"work_id"`
		}](ctx, s.Store, `select work_id from likes where user_id=$1 and work_id = any($2)`, actor.User.ID, workIDs); err == nil {
			for _, r := range rows {
				liked[r.WorkID] = true
			}
		}
		if rows, err := db.All[struct {
			WorkID string `db:"work_id"`
		}](ctx, s.Store, `select work_id from bookmarks where user_id=$1 and work_id = any($2)`, actor.User.ID, workIDs); err == nil {
			for _, r := range rows {
				bookmarked[r.WorkID] = true
			}
		}
	}
	forked := map[string]cardForkSrc{}
	if len(forkIDs) > 0 {
		if rows, err := db.All[cardForkSrc](ctx, s.Store, `select id,title,owner_id from works where id = any($1)`, uniq(forkIDs)); err == nil {
			forkOwnerIDs := []string{}
			for _, r := range rows {
				forked[r.ID] = r
				forkOwnerIDs = append(forkOwnerIDs, r.OwnerID)
			}
			if len(forkOwnerIDs) > 0 {
				if orows, err := db.All[cardOwner](ctx, s.Store, `select id,display_name from users where id = any($1)`, uniq(forkOwnerIDs)); err == nil {
					for _, or := range orows {
						owners[or.ID] = or.DisplayName
					}
				}
			}
		}
	}
	for _, w := range works {
		card := model.WorkCard{
			ID: w.ID, Title: w.Title, Kind: w.Kind, Summary: w.Summary,
			Owner:      model.UserRef{ID: w.OwnerID, DisplayName: owners[w.OwnerID]},
			Visibility: w.Visibility, AllowFork: w.AllowFork, Featured: w.Featured,
			Tags: w.Tags, Cover: w.Cover, Environment: w.Environment, Network: w.Network,
			PublishedAt: w.PublishedAt, Archived: w.ArchivedAt != nil, Likes: likes[w.ID], Liked: liked[w.ID], Bookmarked: bookmarked[w.ID],
		}
		if card.Tags == nil {
			card.Tags = []string{}
		}
		if w.RecommendedVersionID != nil {
			if rv, ok := recs[*w.RecommendedVersionID]; ok && rv.Status == "published" && rv.WorkID == w.ID {
				rid := rv.ID
				card.RecommendedVersionID = &rid
				card.VisibleVersionID = &rid
				card.PreviewAvailable = rv.PreviewEntry != nil && *rv.PreviewEntry != ""
			}
		}
		if w.ForkedFromWorkID != nil && w.ForkedFromVersionID != nil {
			if src, ok := forked[*w.ForkedFromWorkID]; ok {
				card.ForkedFrom = &model.ForkedFromView{
					WorkID: src.ID, VersionID: *w.ForkedFromVersionID, Title: src.Title, Author: owners[src.OwnerID],
				}
			}
		}
		isOwner := actor != nil && actor.User.ID == w.OwnerID
		card.Capabilities = model.Capabilities{
			CanFork: actor != nil && card.VisibleVersionID != nil && w.Visibility == "public" && w.AllowFork,
			CanEdit: isOwner, CanPublish: isOwner,
		}
		out = append(out, card)
	}
	return out, nil
}

func uniq(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// buildVersionView 构造详情视图。includeText 为 true 时按上限读取文本文件内容。
func (s *Server) buildVersionView(ctx context.Context, actor *auth.Actor, w *model.Work, v *model.Version, includeText bool) (model.VersionView, error) {
	var req, deps, manifest, task any
	if len(v.Requirements) > 0 {
		_ = json.Unmarshal(v.Requirements, &req)
	}
	if len(v.Dependencies) > 0 {
		_ = json.Unmarshal(v.Dependencies, &deps)
	}
	if len(v.Manifest) > 0 {
		_ = json.Unmarshal(v.Manifest, &manifest)
	}
	if len(v.TaskSpec) > 0 {
		_ = json.Unmarshal(v.TaskSpec, &task)
	}
	if req == nil {
		req = []any{}
	}
	if deps == nil {
		deps = []any{}
	}
	if manifest == nil {
		manifest = map[string]any{}
	}
	files := make([]model.FileView, 0, len(v.Files))
	var textBudget int64 = 512 << 10
	for _, f := range v.Files {
		fv := model.FileView{Path: f.Path, Size: f.Size, SHA256: f.SHA256, ContentType: f.ContentType}
		if includeText && textBudget > 0 && f.Size <= 256<<10 && f.Size <= textBudget {
			if data, err := s.Blob.Get(ctx, storage.FileKey(v.ID, f.Path)); err == nil {
				fv.Text = string(data)
				textBudget -= int64(len(data))
			}
		}
		files = append(files, fv)
	}
	src := model.VersionSourceView{Type: v.SourceType, Label: v.SourceLabel, Commit: v.SourceCommit}
	agent, _ := ctx.Value(agentToolContextKey{}).(bool)
	if !agent && v.SourceURL != nil && actor != nil && (actor.User.ID == w.OwnerID || actor.IsAdmin()) {
		src.URLVisibleToOwner = v.SourceURL
	}
	preview := model.VersionPreviewView{Kind: artifactsPreviewKind(w.Kind), EntryPath: v.PreviewEntry}
	if includeText {
		// 详情视图不直接发预览票据；Web 按需调用 preview-ticket。
	}
	return model.VersionView{
		ID: v.ID, WorkID: v.WorkID, Semver: v.Semver, Notes: v.Notes, Status: v.Status,
		Digest: v.Digest, PackageSHA256: v.PackageSHA256, FormatCheck: v.FormatCheck,
		CreatedAt: v.CreatedAt, PublishedAt: v.PublishedAt, WithdrawnAt: v.WithdrawnAt,
		Source: src, Preview: preview, Files: files, Requirements: req, Dependencies: deps,
		YajiManifest: manifest, TaskSpec: task, Evidence: s.loadEvidence(ctx, v.ID),
	}, nil
}

// artifactsPreviewKind 避免 api 包直接重复字符串映射。
func artifactsPreviewKind(kind string) string {
	switch kind {
	case "site":
		return "web"
	case "doc":
		return "document"
	default:
		return "file"
	}
}

// summarizeTags 校验并规范化标签。
func validateTags(tags []string) ([]string, error) {
	if len(tags) > 5 {
		return nil, httpx.Err(http.StatusBadRequest, "invalid", "标签最多 5 个")
	}
	out := make([]string, 0, len(tags))
	seen := map[string]bool{}
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if len([]rune(t)) > 20 {
			return nil, httpx.Err(http.StatusBadRequest, "invalid", "单个标签不能超过 20 个字符")
		}
		if seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out, nil
}

// defaultWorkDesign 根据类型返回封面与环境默认值。
func defaultWorkDesign(kind string) (cover, environment, network string) {
	switch kind {
	case "site":
		return "ridge", "offline", "本地静态资源"
	case "doc":
		return "atlas", "offline", "只读"
	case "prompt":
		return "letters", "client", "本地工作区"
	case "mcp":
		return "connector", "client", "按声明连接"
	case "plugin":
		return "spectrum", "client", "按声明安装"
	default:
		return "notes", "client", "本地工作区"
	}
}

// toVersionSummary 转换版本摘要。
func toVersionSummary(v *model.Version) model.VersionSummary {
	return model.VersionSummary{
		ID: v.ID, WorkID: v.WorkID, Semver: v.Semver, Notes: v.Notes, Status: v.Status,
		Digest: v.Digest, PackageSHA256: v.PackageSHA256, CreatedAt: v.CreatedAt,
		PublishedAt: v.PublishedAt, WithdrawnAt: v.WithdrawnAt,
	}
}

// listWorkIDs 辅助测试/统计。
func listWorkIDs(works []model.Work) []string {
	out := make([]string, 0, len(works))
	for _, w := range works {
		out = append(out, w.ID)
	}
	return out
}

// requireWorkOwner 检查作品所有者。
func (s *Server) requireWorkOwner(r *http.Request, actor *auth.Actor, w *model.Work) error {
	if actor == nil || actor.User.ID != w.OwnerID {
		return httpx.Err(http.StatusForbidden, "forbidden", "只有作品所有者可以执行此操作")
	}
	return nil
}

// parseVersionSelector 接受 semver 或 ver_ ID。
func isVersionID(s string) bool { return strings.HasPrefix(s, "ver_") }

// normalizeMultipartFilename 只保留基础名并限制长度。
func normalizeMultipartFilename(name string) string {
	name = strings.TrimSpace(strings.ReplaceAll(name, "\\", "/"))
	name = path.Base(name)
	if len(name) > 200 {
		name = name[:200]
	}
	return name
}

// ensure upload stored key.
func uploadStorageKey(uploadID string) string { return storage.UploadKey(uploadID) }

// nullTimeString 仅用于日志/审计元数据，不用于 API 输出。
func timePtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC().Format(time.RFC3339)
}

// sortStrings 供确定输出。
func sortStrings(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

var _ = fmt.Sprintf
var _ = ids.New
