package api

import (
	"context"
	"net/http"
	"time"

	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/registry"
	"yaji/internal/storage"
)

// adminRegistryView 是 GET /api/admin/registry 的只读健康视图（契约 §10.6）：
// 只返回计数、可用性与检查时间；不返回对象 key、版本文件或任何私有内容。
type adminRegistryView struct {
	Available bool `json:"available"`
	// DistCount：公开且未下架作品的已发布版本中，dist_sha256 已生成的版本数。
	DistCount int64 `json:"distCount"`
	// MissingDist：同范围内仍缺确定性分发包的版本数（回填未完成或生成失败）。
	MissingDist int64 `json:"missingDist"`
	// PendingPurges：引用计数为 0、等待 GC 清理的 blob 数（旧对象迁移后由清理任务回收）。
	PendingPurges int64     `json:"pendingPurges"`
	CheckedAt     time.Time `json:"checkedAt"`
}

type registryBlobSample struct {
	DistSHA256  string `db:"dist_sha256"`
	DistSize    *int64 `db:"dist_size"`
	ManifestSHA string `db:"manifest_sha256"`
}

// handleAdminRegistry 报告只读 Registry / 分发对象健康度。管理员鉴权，只读、无副作用。
//
// "available" 的判定：范围内没有缺 dist 的已发布版本，且抽样校验的最新分发包
// blob 存在并与登记的 sha256/size 一致；任一不满足即视为健康度异常（不伪装健康）。
func (s *Server) handleAdminRegistry(w http.ResponseWriter, r *http.Request) {
	if _, err := s.requireAdmin(r); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	ctx := r.Context()
	var distCount, missingDist int64
	if err := s.Store.QueryRow(ctx, `select
			count(*) filter (where v.dist_sha256 is not null) as dist_count,
			count(*) filter (where v.dist_sha256 is null) as missing_dist
		from work_versions v join works w on w.id = v.work_id
		where w.visibility = 'public'
		  and w.moderation_state = 'clear'
		  and v.status = 'published'`).Scan(&distCount, &missingDist); err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取 Registry 健康度失败"))
		return
	}
	// R-08：pendingPurges 与 GC 使用同一口径（ref_count<=0 且超过 DefaultGCGrace）；
	// 不把“刚归零/仍可能被重试引用”的对象算作待清理。P1 限制：失败事务产生的 S3
	// 孤儿对象没有 blobs 行，GC/健康视图不可见（P2 再补列举清理）。
	pendingPurges, err := registry.NewBlobs(s.Blob, s.Store).PendingPurgeCount(ctx, registry.DefaultGCGrace)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取待清理对象计数失败"))
		return
	}
	available := missingDist == 0
	if available && distCount > 0 {
		// 抽样最新 3 个可分发版本，校验 blob 存在、摘要与大小一致；不返回 key/内容。
		samples, err := db.All[registryBlobSample](ctx, s.Store, `select v.dist_sha256, v.dist_size, v.manifest_sha256
			from work_versions v join works w on w.id = v.work_id
			where w.visibility = 'public' and w.moderation_state = 'clear'
			  and v.status = 'published' and v.dist_sha256 is not null
			order by v.published_at desc nulls last, v.id desc limit 3`)
		if err != nil {
			available = false
		} else {
			for _, sample := range samples {
				if sample.DistSize == nil || sample.ManifestSHA == "" || !s.blobReadable(ctx, sample.DistSHA256, *sample.DistSize) {
					available = false
					break
				}
			}
		}
	}
	httpx.WriteJSON(w, http.StatusOK, adminRegistryView{
		Available: available, DistCount: distCount, MissingDist: missingDist,
		PendingPurges: pendingPurges, CheckedAt: time.Now().UTC(),
	})
}

// blobReadable 校验内容寻址 blob 存在且 sha256/size 与登记一致；只抽样少量读取，避免健康检查拖垮存储。
func (s *Server) blobReadable(ctx context.Context, digest string, wantSize int64) bool {
	key, ok := storage.BlobKey(digest)
	if !ok {
		return false
	}
	data, err := s.Blob.Get(ctx, key)
	if err != nil {
		return false
	}
	bare, ok := storage.BareSHA256(digest)
	if !ok || storage.SHA256Hex(data) != bare {
		return false
	}
	return int64(len(data)) == wantSize
}
