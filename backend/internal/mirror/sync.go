package mirror

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"yaji/internal/httpx"
)

const syncStateFileName = "sync-state.json"

// syncState 是持久化的同步游标与健康状态（status 端点与重启续同步使用）。
type syncState struct {
	LastSyncAt    *time.Time `json:"lastSyncAt,omitempty"`
	LastAttemptAt *time.Time `json:"lastAttemptAt,omitempty"`
	CatalogSince  *time.Time `json:"catalogSince,omitempty"`
	LastError     string     `json:"lastError,omitempty"`
}

func loadSyncState(path string) (syncState, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return syncState{}, nil
		}
		return syncState{}, fmt.Errorf("读取同步状态失败: %w", err)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return syncState{}, nil
	}
	var st syncState
	if err := json.Unmarshal(raw, &st); err != nil {
		return syncState{}, fmt.Errorf("同步状态文件损坏（%s）：%w", filepath.Base(path), err)
	}
	return st, nil
}

func saveSyncState(path string, st syncState) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return fmt.Errorf("编码同步状态失败: %w", err)
	}
	return writeFileAtomic(path, append(raw, '\n'), 0o640)
}

// catalogItem 是 origin 增量目录条目（只保留镜像需要的公开元数据）。
type catalogItem struct {
	Package    string       `json:"package"`
	WorkID     string       `json:"workId"`
	Owner      catalogOwner `json:"owner"`
	Visibility string       `json:"visibility"`
	Archived   bool         `json:"archived"`
	UpdatedAt  time.Time    `json:"updatedAt"`
}

type catalogOwner struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
}

type catalogPage struct {
	Items      []catalogItem `json:"items"`
	NextCursor string        `json:"nextCursor"`
}

type catalogSnapshot struct {
	Items []catalogItem `json:"items"`
}

// SyncSummary 是一轮同步的结果摘要（供日志与测试断言）。
type SyncSummary struct {
	Packages  int `json:"packages"`
	Manifests int `json:"manifests"`
	Dists     int `json:"dists"`
	Files     int `json:"files"`
	Errors    int `json:"errors"`
}

// StartSync 启动 sync 模式后台循环（proxy 模式不启动）。
// 首轮同步由命令入口显式执行，保证 HTTP 就绪前已有可读缓存（失败不阻断启动）。
func (s *Server) StartSync(ctx context.Context) {
	if s.cfg.Mode != ModeSync {
		return
	}
	go func() {
		ticker := time.NewTicker(s.cfg.SyncInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				summary, err := s.SyncNow(ctx)
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					s.logger.Warn("镜像同步未完成", "error", err, "packages", summary.Packages)
				} else {
					s.logger.Info("镜像同步完成", "packages", summary.Packages,
						"manifests", summary.Manifests, "dists", summary.Dists, "files", summary.Files)
				}
			}
		}
	}()
}

// SyncNow 执行一轮完整同步：
//  1. 按 catalog since/cursor 增量拉取，逐包条件重验 packument；
//  2. 重验所有已缓存但不在本页 catalog 的 packument（不依赖 catalog tombstone）；
//  3. 为缓存 packument 补齐/校验 manifest、dist 与文件（可离线读）；
//  4. 清理 origin 已不再公开的版本与包；持久化 catalog 快照与状态。
func (s *Server) SyncNow(ctx context.Context) (SyncSummary, error) {
	var summary SyncSummary
	if s.cfg.Mode != ModeSync {
		return summary, errors.New("proxy 模式不执行 catalog 同步")
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	s.stateMu.Lock()
	since := s.state.CatalogSince
	s.stateMu.Unlock()

	var errs []string
	recordErr := func(scope string, err error) {
		summary.Errors++
		errs = append(errs, scope+": "+err.Error())
		s.logger.Warn("镜像同步单项失败", "scope", scope, "error", err)
	}

	snapshot := s.loadCatalogSnapshot()
	catalogPackages := map[string]bool{}

	// 1. catalog 增量（固定本轮 since + cursor 分页）。
	// 分页期间绝不能推进 since：同一 UpdatedAt 可能跨页，源站以
	// updated_at > since 过滤，推进会永久漏掉同时间戳的下一页条目。
	cursor := ""
	var highWater *time.Time
	for page := 0; ; page++ {
		if page > 10000 {
			recordErr("catalog", errors.New("分页超过上限"))
			break
		}
		query := url.Values{}
		if since != nil {
			query.Set("since", since.UTC().Format(time.RFC3339Nano))
		}
		if cursor != "" {
			query.Set("cursor", cursor)
		}
		resp, err := s.origin.get(ctx, "/api/registry/catalog", query, "")
		if err != nil {
			recordErr("catalog", err)
			break
		}
		if resp.Status != http.StatusOK {
			recordErr("catalog", fmt.Errorf("origin 状态 %d", resp.Status))
			break
		}
		var cp catalogPage
		if err := json.Unmarshal(resp.Body, &cp); err != nil {
			recordErr("catalog", fmt.Errorf("%w: catalog JSON 解析失败: %v", errUpstreamPayload, err))
			break
		}
		for _, item := range cp.Items {
			owner, slug, ok := splitPackageName(item.Package)
			if !ok {
				recordErr("catalog", fmt.Errorf("非法包名 %q", item.Package))
				continue
			}
			pkg := packageKey(owner, slug)
			catalogPackages[pkg] = true
			pr, rerr := s.refreshPackument(ctx, owner, slug)
			if rerr != nil {
				var osr *originStatusResult
				if errors.As(rerr, &osr) {
					// 包已不可分发：refreshPackument 已清理缓存；快照移除该包。
					delete(snapshot, pkg)
					continue
				}
				recordErr("packument:"+pkg, rerr)
				continue
			}
			snapshot[pkg] = syncSnapshotItem(item)
			summary.Packages++
			s.ensureArtifacts(ctx, owner, slug, pr, &summary, recordErr)
		}
		for _, item := range cp.Items {
			if item.UpdatedAt.IsZero() {
				continue
			}
			if highWater == nil || item.UpdatedAt.After(*highWater) {
				t := item.UpdatedAt.UTC()
				highWater = &t
			}
		}
		if cp.NextCursor == "" {
			break
		}
		cursor = cp.NextCursor
	}
	// 只有整轮 catalog/包/制品都成功后才推进高水位。任何暂时失败都会让下一轮
	// 从原 since 重试，避免“失败包被跳过且永不回补”；404/410 tombstone 是成功清理。
	if summary.Errors == 0 {
		if cerr := s.commitCatalogProgress(highWater); cerr != nil {
			recordErr("state", cerr)
		}
	} else if highWater != nil {
		s.logger.Warn("catalog 存在失败项，保留旧 since 以便重试", "since", since, "highWater", highWater)
	}

	// 2. 每轮重验所有已缓存 packument（不依赖 catalog tombstone；私有/下架包会 404/410）。
	cachedPackuments := make([]Entry, 0)
	for _, e := range s.cache.Entries() {
		if e.Kind == KindPackument {
			cachedPackuments = append(cachedPackuments, e)
		}
	}
	sort.Slice(cachedPackuments, func(i, j int) bool { return cachedPackuments[i].Package < cachedPackuments[j].Package })
	for _, e := range cachedPackuments {
		if catalogPackages[e.Package] {
			continue
		}
		owner, slug, ok := splitPackageName(e.Package)
		if !ok {
			continue
		}
		pr, rerr := s.refreshPackument(ctx, owner, slug)
		if rerr != nil {
			var osr *originStatusResult
			if errors.As(rerr, &osr) {
				delete(snapshot, e.Package)
				continue
			}
			// origin 暂不可达：保留缓存与快照（离线可读），但记录本轮失败。
			recordErr("packument:"+e.Package, rerr)
			continue
		}
		if item, ok := snapshot[e.Package]; ok {
			item.UpdatedAt = pr.doc.UpdatedAt
			snapshot[e.Package] = item
		} else {
			snapshot[e.Package] = snapshotFromPackument(pr.doc)
		}
		s.ensureArtifacts(ctx, owner, slug, pr, &summary, recordErr)
	}

	// 3. well-known 每轮刷新（公开协议发现信息）。
	if _, err := s.refreshRawEntry(ctx, wellKnownKey, KindWellKnown, "/api/registry/.well-known", nil); err != nil {
		recordErr("well-known", err)
	}

	// 4. 持久化 catalog 快照（过滤掉已无 packument 的包）。
	s.storeCatalogSnapshot(snapshot)

	// 5. 状态：catalog 高水位已由 commitCatalogProgress 在完整成功时推进；
	// 这里只记录本轮结果。任何单项失败都不更新 lastSyncAt。
	now := s.now()
	s.stateMu.Lock()
	s.state.LastAttemptAt = &now
	if len(errs) == 0 {
		s.state.LastSyncAt = &now
		s.state.LastError = ""
	} else {
		s.state.LastError = truncateMessage(strings.Join(errs, "；"), 800)
	}
	stateErr := saveSyncState(s.statePath, s.state)
	lastError := s.state.LastError
	s.stateMu.Unlock()
	if stateErr != nil {
		// 状态文件无法持久化本身也必须反映到内存健康；否则 Status() 会
		// 继续报告 healthy=true，尽管本轮 SyncNow 已失败。
		stateMsg := truncateMessage("state: "+stateErr.Error(), 800)
		s.stateMu.Lock()
		s.state.LastError = stateMsg
		s.stateMu.Unlock()
		recordErr("state", stateErr)
		if lastError == "" {
			lastError = stateMsg
		}
	}
	if len(errs) > 0 {
		return summary, errors.New(lastError)
	}
	return summary, nil
}

// commitCatalogProgress 只在一轮 catalog 完整成功（含包/制品）后推进高水位。
func (s *Server) commitCatalogProgress(since *time.Time) error {
	if since == nil {
		return nil
	}
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	copied := *since
	s.state.CatalogSince = &copied
	now := s.now()
	s.state.LastAttemptAt = &now
	if err := saveSyncState(s.statePath, s.state); err != nil {
		s.logger.Error("持久化同步游标失败", "error", err)
		return fmt.Errorf("持久化同步游标失败: %w", err)
	}
	return nil
}

// ensureArtifacts 为某个已刷新 packument 补齐 manifest/dist/files 并清理已撤回版本。
func (s *Server) ensureArtifacts(ctx context.Context, owner, slug string, pr *packumentResult, summary *SyncSummary, recordErr func(string, error)) {
	pkg := packageKey(owner, slug)
	for _, v := range pr.doc.Versions {
		canonical := v.Semver
		var expectedDist *distView
		if v.Dist != nil {
			expectedDist = v.Dist
		}
		manifestEntry, ok := s.cache.Get(manifestKey(pkg, canonical))
		if !ok || manifestEntry.Manifest == nil || !sameVersion(manifestEntry.Manifest.Version, canonical) {
			fetched, err := s.refreshManifest(ctx, owner, slug, canonical, expectedDist)
			if err != nil {
				var osr *originStatusResult
				if errors.As(err, &osr) {
					// 版本在枚举后被撤回：refreshManifest 已清理该版本缓存。
					continue
				}
				recordErr("manifest:"+pkg+"@"+canonical, err)
				continue
			}
			manifestEntry = fetched
			summary.Manifests++
		}
		info := manifestEntry.Manifest
		if info == nil || info.DistSHA256 == "" {
			recordErr("manifest:"+pkg+"@"+canonical, errors.New("manifest 缺少 dist 摘要"))
			continue
		}
		distPath := distKey(pkg, canonical)
		cachedDist, hasDist := s.cache.Get(distPath)
		if !hasDist || cachedDist.SHA256 != info.DistSHA256 {
			fetched, err := s.refreshVersionBlob(ctx, KindDist, owner, slug, canonical, "", manifestFile{Size: info.DistSize, SHA256: info.DistSHA256})
			if err != nil {
				var osr *originStatusResult
				if errors.As(err, &osr) {
					continue
				}
				recordErr("dist:"+pkg+"@"+canonical, err)
				continue
			}
			cachedDist = fetched
			summary.Dists++
		}
		added, err := s.ensureFilesFromDist(ctx, owner, slug, canonical, info, cachedDist)
		if err != nil {
			recordErr("files:"+pkg+"@"+canonical, err)
			continue
		}
		summary.Files += added
	}
}

// loadCatalogSnapshot 读取上一轮的本地 catalog 快照（不存在时返回空）。
func (s *Server) loadCatalogSnapshot() map[string]catalogItem {
	out := map[string]catalogItem{}
	e, ok := s.cache.Get(catalogSyncKey)
	if !ok {
		return out
	}
	body, err := s.cache.ReadBody(e)
	if err != nil {
		s.logger.Warn("读取本地 catalog 快照失败，按空快照继续", "error", err)
		_, _ = s.cache.Delete(catalogSyncKey)
		return out
	}
	var snap catalogSnapshot
	if err := json.Unmarshal(body, &snap); err != nil {
		s.logger.Warn("本地 catalog 快照损坏，按空快照继续", "error", err)
		_, _ = s.cache.Delete(catalogSyncKey)
		return out
	}
	for _, item := range snap.Items {
		if item.Package == "" {
			continue
		}
		out[strings.ToLower(item.Package)] = item
	}
	return out
}

// storeCatalogSnapshot 把本地 catalog 快照写入缓存（按 updatedAt/package 稳定排序）。
func (s *Server) storeCatalogSnapshot(items map[string]catalogItem) {
	kept := make([]catalogItem, 0, len(items))
	for pkg, item := range items {
		owner, slug, ok := splitPackageName(pkg)
		if !ok {
			continue
		}
		if !s.cache.Has(packumentKey(owner, slug)) {
			continue
		}
		item.Package = "@" + owner + "/" + slug
		if item.UpdatedAt.IsZero() {
			if e, ok := s.cache.Get(packumentKey(owner, slug)); ok {
				if pr, err := s.packumentDocFromEntry(e); err == nil {
					item.UpdatedAt = pr.UpdatedAt
				}
			}
		}
		kept = append(kept, item)
	}
	sort.Slice(kept, func(i, j int) bool {
		if kept[i].UpdatedAt.Equal(kept[j].UpdatedAt) {
			return kept[i].Package < kept[j].Package
		}
		return kept[i].UpdatedAt.Before(kept[j].UpdatedAt)
	})
	body, err := json.Marshal(catalogSnapshot{Items: kept})
	if err != nil {
		s.logger.Error("编码 catalog 快照失败", "error", err)
		return
	}
	entry := Entry{Key: catalogSyncKey, Kind: KindCatalog, ContentType: "application/json; charset=utf-8"}
	if err := s.cache.Put(entry, body); err != nil {
		s.logger.Error("写入 catalog 快照失败", "error", err)
	}
}

// serveSyncCatalog 用本地快照提供 catalog：支持 since/cursor 增量语义，不依赖 origin。
func (s *Server) serveSyncCatalog(w http.ResponseWriter, r *http.Request) {
	e, ok := s.cache.Get(catalogSyncKey)
	if !ok {
		s.writeMirrorError(w, r, errNotFound())
		return
	}
	body, err := s.cache.ReadBody(e)
	if err != nil {
		s.dropCorruptEntry(e, err)
		s.writeMirrorError(w, r, errIntegrityError())
		return
	}
	var snap catalogSnapshot
	if err := json.Unmarshal(body, &snap); err != nil {
		s.dropCorruptEntry(e, err)
		s.writeMirrorError(w, r, errIntegrityError())
		return
	}
	var since time.Time
	if raw := strings.TrimSpace(r.URL.Query().Get("since")); raw != "" {
		t, perr := time.Parse(time.RFC3339, raw)
		if perr != nil {
			s.writeMirrorError(w, r, errInvalidRequest())
			return
		}
		since = t.UTC()
	}
	var after *catalogCursor
	if raw := strings.TrimSpace(r.URL.Query().Get("cursor")); raw != "" {
		cur, cerr := decodeCatalogCursor(raw)
		if cerr != nil {
			s.writeMirrorError(w, r, errInvalidRequest())
			return
		}
		after = cur
	}
	items := make([]catalogItem, 0, len(snap.Items))
	for _, item := range snap.Items {
		if !since.IsZero() && !item.UpdatedAt.After(since) {
			continue
		}
		if after != nil {
			if item.UpdatedAt.Before(after.UpdatedAt) {
				continue
			}
			if item.UpdatedAt.Equal(after.UpdatedAt) && item.Package <= after.Package {
				continue
			}
		}
		items = append(items, item)
	}
	const pageSize = 100
	nextCursor := ""
	if len(items) > pageSize {
		last := items[pageSize-1]
		nextCursor = encodeCatalogCursor(catalogCursor{UpdatedAt: last.UpdatedAt, Package: last.Package})
		items = items[:pageSize]
	}
	respBody, err := marshalJSON(struct {
		Items      []catalogItem `json:"items"`
		NextCursor string        `json:"nextCursor,omitempty"`
	}{Items: items, NextCursor: nextCursor})
	if err != nil {
		s.writeMirrorError(w, r, errOriginUnavailable())
		return
	}
	etag := `"` + sha256Hex(respBody) + `"`
	s.serveBytes(w, r, KindCatalog, "application/json; charset=utf-8", etag, respBody, nil, s.syncDataStale())
}

type catalogCursor struct {
	UpdatedAt time.Time
	Package   string
}

func encodeCatalogCursor(c catalogCursor) string {
	return httpx.EncodeCursor(httpx.Cursor{
		"t":  c.UpdatedAt.UTC().Format(time.RFC3339Nano),
		"id": c.Package,
	})
}

func decodeCatalogCursor(raw string) (*catalogCursor, error) {
	cur, err := httpx.DecodeCursor(raw)
	if err != nil {
		return nil, err
	}
	tsRaw, _ := cur["t"].(string)
	idRaw, _ := cur["id"].(string)
	if tsRaw == "" || idRaw == "" {
		return nil, errors.New("游标缺少字段")
	}
	t, err := time.Parse(time.RFC3339Nano, tsRaw)
	if err != nil {
		return nil, err
	}
	return &catalogCursor{UpdatedAt: t.UTC(), Package: idRaw}, nil
}

// splitPackageName 把 "@owner/slug" 拆成 owner/slug。
func splitPackageName(pkg string) (string, string, bool) {
	pkg = strings.TrimSpace(pkg)
	pkg = strings.TrimPrefix(pkg, "@")
	parts := strings.Split(pkg, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	if !validOwner(parts[0]) || !validSlug(parts[1]) {
		return "", "", false
	}
	return strings.ToLower(parts[0]), strings.ToLower(parts[1]), true
}

func syncSnapshotItem(item catalogItem) catalogItem {
	item.Package = strings.ToLower(item.Package)
	item.UpdatedAt = item.UpdatedAt.UTC()
	return item
}

func snapshotFromPackument(doc *packumentDoc) catalogItem {
	owner := strings.ToLower(doc.Owner.Username)
	slug := ""
	if strings.HasPrefix(doc.Package, "@") {
		if parts := strings.SplitN(strings.TrimPrefix(doc.Package, "@"), "/", 2); len(parts) == 2 {
			owner = strings.ToLower(parts[0])
			slug = strings.ToLower(parts[1])
		}
	}
	return catalogItem{
		Package: "@" + owner + "/" + slug,
		Owner: catalogOwner{
			ID:          doc.Owner.ID,
			Username:    doc.Owner.Username,
			DisplayName: doc.Owner.DisplayName,
		},
		Visibility: doc.Visibility,
		Archived:   doc.Archived,
		UpdatedAt:  doc.UpdatedAt,
	}
}

func truncateMessage(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "…（已截断）"
}
