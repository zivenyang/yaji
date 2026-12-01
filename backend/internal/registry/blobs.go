// Package registry 实现雅集 P1 的只读 Registry 与内容寻址分发。
//
// 设计依据：docs/registry-storage-mirror.md §2/§3/§5、docs/api-contract.md §10.5。
// 本包不提供写 HTTP 接口：版本创建/发布由 API 层在事务内调用
// Service.PersistVersionArtifacts 生成确定性 tarball + manifest 并写 blobs。
package registry

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"yaji/internal/db"
	"yaji/internal/storage"
)

// ErrBlobMismatch 表示对象字节与登记摘要/大小不一致（缓存损坏或篡改）。
var ErrBlobMismatch = errors.New("registry: 对象摘要与登记不一致")

// DefaultGCGrace 是引用计数归零后的默认保留期。GC 与 admin Registry 健康视图共用该口径：
// 只有 ref_count<=0 且 created_at 早于保留期的 blob 才计入“待清理”。
const DefaultGCGrace = 24 * time.Hour

// BlobRef 是内容寻址对象引用；SHA256 为 "sha256:<hex>" 规范形式。
type BlobRef struct {
	SHA256 string
	Size   int64
}

// Blobs 负责内容寻址对象的写入、校验、引用计数与清理。
//
// 物理布局：blobs/sha256/<aa>/<bb>/<sha256>、manifests/sha256/<aa>/<bb>/<sha256>.json；
// blobs 表只做去重/引用计数/GC，不存业务可见性（可见性始终由作品/版本元数据决定）。
type Blobs struct {
	store storage.Store
	db    *db.Store
}

// NewBlobs 构造内容寻址对象服务。
func NewBlobs(store storage.Store, database *db.Store) *Blobs {
	return &Blobs{store: store, db: database}
}

// Put 写入一个内容寻址 blob，并在 q 上累加引用计数。
//
// 相同字节只存一份（key 由摘要决定），重复写入幂等；引用计数只在事务内累加，
// 因此失败回滚时不会留下多余引用。q 为 nil 时只写对象、不记引用（迁移脚本可用）。
func (b *Blobs) Put(ctx context.Context, q db.Queryer, data []byte, contentType string) (BlobRef, error) {
	if len(data) == 0 {
		return BlobRef{}, errors.New("registry: 空对象不能写入内容寻址存储")
	}
	ref := BlobRef{SHA256: "sha256:" + storage.SHA256Hex(data), Size: int64(len(data))}
	key, ok := storage.BlobKey(ref.SHA256)
	if !ok {
		return BlobRef{}, fmt.Errorf("registry: 摘要非法 %q", ref.SHA256)
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	if err := b.store.Put(ctx, key, data, contentType); err != nil {
		return BlobRef{}, fmt.Errorf("registry: 写入 blob 失败: %w", err)
	}
	if q != nil {
		if err := b.reference(ctx, q, ref, contentType); err != nil {
			return BlobRef{}, err
		}
	}
	return ref, nil
}

// PutManifest 写入版本清单对象（manifests/.../<sha256>.json）并累加引用计数。
func (b *Blobs) PutManifest(ctx context.Context, q db.Queryer, body []byte) (BlobRef, error) {
	if len(body) == 0 {
		return BlobRef{}, errors.New("registry: 清单内容为空")
	}
	ref := BlobRef{SHA256: "sha256:" + storage.SHA256Hex(body), Size: int64(len(body))}
	key, ok := storage.ManifestKey(ref.SHA256)
	if !ok {
		return BlobRef{}, fmt.Errorf("registry: 清单摘要非法 %q", ref.SHA256)
	}
	if err := b.store.Put(ctx, key, body, "application/json"); err != nil {
		return BlobRef{}, fmt.Errorf("registry: 写入 manifest 失败: %w", err)
	}
	if q != nil {
		if err := b.reference(ctx, q, ref, "application/json"); err != nil {
			return BlobRef{}, err
		}
	}
	return ref, nil
}

// reference 累加已有 blob 的引用计数；内容寻址对象的 size/content_type 不可变，
// 冲突时只增加计数，避免同字节不同内容类型互相覆盖。
func (b *Blobs) reference(ctx context.Context, q db.Queryer, ref BlobRef, contentType string) error {
	if q == nil {
		return nil
	}
	if _, ok := storage.BareSHA256(ref.SHA256); !ok {
		return fmt.Errorf("registry: 摘要非法 %q", ref.SHA256)
	}
	_, err := q.Exec(ctx, `insert into blobs(sha256,size,content_type,ref_count,created_at)
		values($1,$2,$3,1,now())
		on conflict (sha256) do update set ref_count = blobs.ref_count + 1`,
		ref.SHA256, ref.Size, contentType)
	if err != nil {
		return fmt.Errorf("registry: 登记 blob 引用失败: %w", err)
	}
	return nil
}

// Get 读取 blob 并校验 SHA-256；大小不匹配时返回 ErrBlobMismatch。
// 读取上限由 storage.Store 决定（当前 32MiB），避免异常大对象拖垮进程。
func (b *Blobs) Get(ctx context.Context, digest string) ([]byte, error) {
	data, err := b.readKey(ctx, digest, false)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// GetManifest 读取版本清单并校验 SHA-256。
func (b *Blobs) GetManifest(ctx context.Context, digest string) ([]byte, error) {
	return b.readKey(ctx, digest, true)
}

// GetVerified 读取 blob 并同时校验摘要与期望大小（dist 下载必须校验 size）。
func (b *Blobs) GetVerified(ctx context.Context, digest string, wantSize int64) ([]byte, error) {
	if _, ok := storage.BareSHA256(digest); !ok {
		return nil, fmt.Errorf("registry: 摘要非法 %q", digest)
	}
	data, err := b.readKey(ctx, digest, false)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != wantSize {
		return nil, fmt.Errorf("%w: 大小 %d，登记 %d", ErrBlobMismatch, len(data), wantSize)
	}
	return data, nil
}

func (b *Blobs) readKey(ctx context.Context, digest string, manifest bool) ([]byte, error) {
	bare, ok := storage.BareSHA256(digest)
	if !ok {
		return nil, fmt.Errorf("registry: 摘要非法 %q", digest)
	}
	var key string
	if manifest {
		key, ok = storage.ManifestKey(bare)
	} else {
		key, ok = storage.BlobKey(bare)
	}
	if !ok {
		return nil, fmt.Errorf("registry: 摘要非法 %q", digest)
	}
	data, err := b.store.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	if got := storage.SHA256Hex(data); got != bare {
		return nil, fmt.Errorf("%w: 期望 %s，实际 %s", ErrBlobMismatch, bare, got)
	}
	return data, nil
}

// Exists 报告内容寻址对象是否存在且摘要自洽。
func (b *Blobs) Exists(ctx context.Context, digest string) (bool, error) {
	if _, err := b.Get(ctx, digest); err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// Release 递减一个内容寻址对象的引用计数；ref_count 降到 0 后保留行供 GC 回收。
//
// 容错语义：blob 行不存在或 ref_count 已为 0 时返回 released=false, nil，由调用方
// 记录 missing 计数继续执行（历史数据、迁移前版本或重复删除不应让删除作品失败）。
// P1 限制（R-03）：GC 只处理 blobs 表中 ref_count=0 且超过保留期的对象；事务回滚后
// 已写入对象存储但未登记引用的孤儿对象不在 blobs 表，GC 不感知，P1 不实现桶级孤儿
// 扫描（P2）。删除作品时应在一个事务内对所有版本对象逐一 Release 后再删行。
func (b *Blobs) Release(ctx context.Context, q db.Queryer, digest string) (bool, error) {
	if q == nil {
		return false, nil
	}
	if _, ok := storage.BareSHA256(digest); !ok {
		return false, fmt.Errorf("registry: 摘要非法 %q", digest)
	}
	tag, err := q.Exec(ctx, `update blobs set ref_count = ref_count - 1
		where sha256 = $1 and ref_count > 0`, digest)
	if err != nil {
		return false, fmt.Errorf("registry: 释放 blob 引用失败: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// PendingPurgeCount 返回按 GC 语义当前可清理的 blob 数：
// ref_count<=0 且 created_at 早于 grace（与 GC 的筛选条件一致）。
//
// P1 限制：只统计 blobs 表内对象。失败事务中“先写 S3、登记时事务回滚”的孤儿对象
// 没有 blobs 行，GC 不可见（需人工/后续按前缀列举清理，P2）。
func (b *Blobs) PendingPurgeCount(ctx context.Context, grace time.Duration) (int64, error) {
	if grace < 0 {
		grace = 0
	}
	cutoff := time.Now().UTC().Add(-grace)
	var n int64
	if err := b.db.QueryRow(ctx, `select count(*) from blobs where ref_count <= 0 and created_at < $1`, cutoff).Scan(&n); err != nil {
		return 0, fmt.Errorf("registry: 统计待清理 blob 失败: %w", err)
	}
	return n, nil
}

// GC 清理无引用且超过保留期的 blob。dryRun 为 true 时只返回候选、不删除任何对象与行。
//
// P1 只提供接口与命令，不强制后台任务；撤回/隔离不减少引用计数，
// 因此治理/法务需要保留的对象不会因 GC 被误删（保留标记留待 P3）。
func (b *Blobs) GC(ctx context.Context, dryRun bool, olderThan time.Duration, limit int) ([]string, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	cutoff := time.Now().UTC().Add(-olderThan)
	rows, err := b.db.Query(ctx, `select sha256 from blobs
		where ref_count <= 0 and created_at < $1 order by created_at limit $2`, cutoff, limit)
	if err != nil {
		return nil, fmt.Errorf("registry: 查询待清理 blob 失败: %w", err)
	}
	var digests []string
	for rows.Next() {
		var digest string
		if err := rows.Scan(&digest); err != nil {
			rows.Close()
			return nil, err
		}
		digests = append(digests, digest)
	}
	rows.Close()
	if rows.Err() != nil {
		return nil, rows.Err()
	}
	if dryRun {
		return digests, nil
	}
	// R-11：对象删除失败时保留 blobs 行供下次 GC 重试，不能先删数据库行造成对象永久孤儿。
	removed := make([]string, 0, len(digests))
	var failures []string
	for _, digest := range digests {
		var delErr error
		if key, ok := storage.BlobKey(digest); ok {
			delErr = b.store.Delete(ctx, key) // S3 Delete 对不存在对象幂等。
		}
		if delErr == nil {
			if key, ok := storage.ManifestKey(digest); ok {
				delErr = b.store.Delete(ctx, key)
			}
		}
		if delErr != nil {
			failures = append(failures, digest)
			continue
		}
		if _, err := b.db.Exec(ctx, `delete from blobs where sha256=$1 and ref_count <= 0`, digest); err != nil {
			return removed, fmt.Errorf("registry: 删除 blob 记录失败: %w", err)
		}
		removed = append(removed, digest)
	}
	if len(failures) > 0 {
		return removed, fmt.Errorf("registry: %d 个对象删除失败，已保留 blobs 行待重试: %s",
			len(failures), strings.Join(failures, ","))
	}
	return removed, nil
}
