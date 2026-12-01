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
	"hash/fnv"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/db"
	"yaji/internal/model"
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

// digestAdvisoryKey 把内容摘要映射为 PostgreSQL advisory lock 的 bigint key。
// 使用 FNV-1a（稳定、无随机化），同一摘要的所有写/引用/GC/对账操作取同一把锁。
func digestAdvisoryKey(digest string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("yaji:blob:" + digest))
	return int64(h.Sum64())
}

func uniqueSortedDigests(digests []string) []string {
	seen := make(map[string]bool, len(digests))
	out := make([]string, 0, len(digests))
	for _, d := range digests {
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

// withDigestLocks 在对象写/引用登记/释放/GC/对账期间持有按摘要的 advisory lock：
//   - q 为事务（如 pgx.Tx）时使用事务级 advisory lock（随事务提交/回滚释放）；
//   - q 为连接池/Store 或 nil 时从 b.db 取独立连接使用会话级 advisory lock；
//   - 多个摘要按排序后顺序加锁，避免交叉顺序死锁。
//
// R-04：Put 必须先持锁再写 S3、最后登记引用；GC/Release/Reconcile 持同一把锁，
// 从而不会删除“即将被引用”的对象，也不会在统计后覆盖并发新增引用。
func (b *Blobs) withDigestLocks(ctx context.Context, q db.Queryer, digests []string, fn func() error) error {
	keys := uniqueSortedDigests(digests)
	if len(keys) == 0 {
		return fn()
	}
	switch q.(type) {
	case *db.Store, nil:
		if b.db == nil {
			return fn()
		}
		conn, err := b.db.Pool.Acquire(ctx)
		if err != nil {
			return fmt.Errorf("registry: 获取摘要锁连接失败: %w", err)
		}
		locked := make([]int64, 0, len(keys))
		for _, digest := range keys {
			key := digestAdvisoryKey(digest)
			if _, err := conn.Exec(ctx, `select pg_advisory_lock($1)`, key); err != nil {
				for i := len(locked) - 1; i >= 0; i-- {
					_, _ = conn.Exec(context.Background(), `select pg_advisory_unlock($1)`, locked[i])
				}
				conn.Release()
				return fmt.Errorf("registry: 获取摘要锁失败: %w", err)
			}
			locked = append(locked, key)
		}
		defer func() {
			for i := len(locked) - 1; i >= 0; i-- {
				_, _ = conn.Exec(context.Background(), `select pg_advisory_unlock($1)`, locked[i])
			}
			conn.Release()
		}()
	default:
		for _, digest := range keys {
			if _, err := q.Exec(ctx, `select pg_advisory_xact_lock($1)`, digestAdvisoryKey(digest)); err != nil {
				return fmt.Errorf("registry: 获取摘要锁失败: %w", err)
			}
		}
	}
	return fn()
}

// Put 写入一个内容寻址 blob，并在 q 上累加引用计数。
//
// 相同字节只存一份（key 由摘要决定），重复写入幂等；引用计数只在事务内累加，
// 因此失败回滚时不会留下多余引用。q 为 nil 时只写对象、不记引用（迁移脚本可用）。
func (b *Blobs) Put(ctx context.Context, q db.Queryer, data []byte, contentType string) (BlobRef, error) {
	// P1-16：合法包允许 0 字节文件（dist 会打包空条目）；内容寻址存储对空字节同样可用，
	// 摘要为 sha256(空串)，不能因为 len(data)==0 拒绝合法文件。
	ref := BlobRef{SHA256: "sha256:" + storage.SHA256Hex(data), Size: int64(len(data))}
	key, ok := storage.BlobKey(ref.SHA256)
	if !ok {
		return BlobRef{}, fmt.Errorf("registry: 摘要非法 %q", ref.SHA256)
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	// R-04：持摘要锁后“写对象→登记引用”，GC/Release 无法在中间删除该对象。
	if err := b.withDigestLocks(ctx, q, []string{ref.SHA256}, func() error {
		if err := b.store.Put(ctx, key, data, contentType); err != nil {
			return fmt.Errorf("registry: 写入 blob 失败: %w", err)
		}
		if q != nil {
			if err := b.reference(ctx, q, ref, contentType); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return BlobRef{}, err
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
	if err := b.withDigestLocks(ctx, q, []string{ref.SHA256}, func() error {
		if err := b.store.Put(ctx, key, body, "application/json"); err != nil {
			return fmt.Errorf("registry: 写入 manifest 失败: %w", err)
		}
		if q != nil {
			if err := b.reference(ctx, q, ref, "application/json"); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return BlobRef{}, err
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
	var released bool
	if err := b.withDigestLocks(ctx, q, []string{digest}, func() error {
		ok, err := b.releaseLocked(ctx, q, digest)
		released = ok
		return err
	}); err != nil {
		return false, err
	}
	return released, nil
}

// releaseLocked 在已持有摘要锁的前提下递减引用计数。
func (b *Blobs) releaseLocked(ctx context.Context, q db.Queryer, digest string) (bool, error) {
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

// versionRefDigests 返回一个版本按“引用出现次数”统计的内容寻址摘要：
// dist(1) + manifest(1) + files 中每个文件（按出现次数，不去重）。与 Blobs.Put 的
// 累加次数一一对应，供删除作品时按次数 Release，避免同摘要跨版本/跨文件泄漏引用。
func versionRefDigests(version *model.WorkVersion) []string {
	if version == nil {
		return nil
	}
	digests := make([]string, 0, len(version.Files)+2)
	if version.DistSHA256 != nil && strings.TrimSpace(*version.DistSHA256) != "" {
		digests = append(digests, *version.DistSHA256)
	}
	if version.ManifestSHA256 != nil && strings.TrimSpace(*version.ManifestSHA256) != "" {
		digests = append(digests, *version.ManifestSHA256)
	}
	for _, f := range version.Files {
		if strings.TrimSpace(f.SHA256) != "" {
			digests = append(digests, f.SHA256)
		}
	}
	return digests
}

// ReleaseVersionReferences 按引用出现次数释放一个版本的对象引用。
// 返回 released/missing 计数；缺失或已归零的引用计入 missing，不报错（历史数据容错）。
// 调用方必须与删除 works 行放在同一事务内，保证“先减引用、后删作品”原子。
func (b *Blobs) ReleaseVersionReferences(ctx context.Context, q db.Queryer, version *model.WorkVersion) (released, missing int, err error) {
	digests := versionRefDigests(version)
	if q == nil {
		return 0, len(digests), nil
	}
	// R-04：一次持有该版本全部摘要锁（排序），避免与 Put/GC 交叉顺序死锁。
	err = b.withDigestLocks(ctx, q, digests, func() error {
		for _, digest := range digests {
			ok, rerr := b.releaseLocked(ctx, q, digest)
			if rerr != nil {
				return rerr
			}
			if ok {
				released++
			} else {
				missing++
			}
		}
		return nil
	})
	return released, missing, err
}

// ErrGCBusy 表示已有另一个 GC 进程持有全局 advisory lock；调用方应稍后重试。
var ErrGCBusy = errors.New("registry: 另一个 blob GC 正在运行")

// gcAdvisoryLockKey 是 GC/对账共用的 advisory lock key（跨进程串行化，避免两个 GC 同时删同一对象）。
const gcAdvisoryLockKey int64 = 0x59414A4947432026

// GCResult 是一次可执行 GC 的结果。
type GCResult struct {
	DryRun     bool     `json:"dryRun"`
	OlderThan  string   `json:"olderThan"`
	Limit      int      `json:"limit"`
	Candidates []string `json:"candidates,omitempty"`
	Removed    []string `json:"removed,omitempty"`
	Failed     []string `json:"failed,omitempty"`
}

// GCRun 是可执行版 GC：持有全局 advisory lock，在事务内按 created_at 顺序锁定候选行
// （for update skip locked），删除对象成功后删除 blobs 行；对象删除失败保留行待重试。
// 行锁 + advisory lock 保证与并发写入的竞态：新引用会先锁同一 blob 行再 +1，
// GC 拿到行锁后看到 ref_count>0 会跳过；dryRun 只列候选、不加锁、不删除。
func (b *Blobs) GCRun(ctx context.Context, dryRun bool, olderThan time.Duration, limit int) (*GCResult, error) {
	if b.db == nil {
		return nil, errors.New("registry: GC 缺少数据库连接")
	}
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	if olderThan < 0 {
		olderThan = 0
	}
	result := &GCResult{DryRun: dryRun, OlderThan: olderThan.String(), Limit: limit}
	cutoff := time.Now().UTC().Add(-olderThan)
	conn, err := b.db.Pool.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("registry: 获取 GC 连接失败: %w", err)
	}
	defer conn.Release()
	var locked bool
	if err := conn.QueryRow(ctx, `select pg_try_advisory_lock($1)`, gcAdvisoryLockKey).Scan(&locked); err != nil {
		return nil, fmt.Errorf("registry: 获取 GC advisory lock 失败: %w", err)
	}
	if !locked {
		return nil, ErrGCBusy
	}
	defer func() { _, _ = conn.Exec(context.Background(), `select pg_advisory_unlock($1)`, gcAdvisoryLockKey) }()

	if dryRun {
		rows, err := conn.Query(ctx, `select sha256 from blobs
			where ref_count <= 0 and created_at < $1 order by created_at, sha256 limit $2`, cutoff, limit)
		if err != nil {
			return nil, fmt.Errorf("registry: 查询 GC 候选失败: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var digest string
			if err := rows.Scan(&digest); err != nil {
				return nil, err
			}
			result.Candidates = append(result.Candidates, digest)
		}
		return result, rows.Err()
	}
	if b.store == nil {
		return nil, errors.New("registry: 执行 GC 需要对象存储")
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("registry: 开启 GC 事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	rows, err := tx.Query(ctx, `select sha256 from blobs
		where ref_count <= 0 and created_at < $1
		order by created_at, sha256 limit $2`, cutoff, limit)
	if err != nil {
		return nil, fmt.Errorf("registry: 锁定 GC 候选失败: %w", err)
	}
	for rows.Next() {
		var digest string
		if err := rows.Scan(&digest); err != nil {
			rows.Close()
			return nil, err
		}
		result.Candidates = append(result.Candidates, digest)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for _, digest := range result.Candidates {
		// R-04：对每个候选摘要持锁后重新读取 ref_count；Put/Release 持同一把锁，
		// 因此“GC 选中后有人复用该摘要”会被这里看到并跳过，不会删掉即将被引用的字节。
		if err := b.withDigestLocks(ctx, tx, []string{digest}, func() error {
			var ref int64
			if err := tx.QueryRow(ctx, `select ref_count from blobs where sha256=$1`, digest).Scan(&ref); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return nil
				}
				return fmt.Errorf("registry: 重新读取 GC 候选引用失败: %w", err)
			}
			if ref > 0 {
				return nil
			}
			deleteObject := func() error {
				if key, ok := storage.BlobKey(digest); ok {
					if err := b.store.Delete(ctx, key); err != nil { // S3 删除不存在对象幂等
						return err
					}
				}
				if key, ok := storage.ManifestKey(digest); ok {
					if err := b.store.Delete(ctx, key); err != nil {
						return err
					}
				}
				return nil
			}
			if err := deleteObject(); err != nil {
				result.Failed = append(result.Failed, digest)
				return nil
			}
			tag, err := tx.Exec(ctx, `delete from blobs where sha256=$1 and ref_count <= 0`, digest)
			if err != nil {
				return fmt.Errorf("registry: 删除 blob 行失败: %w", err)
			}
			if tag.RowsAffected() == 1 {
				result.Removed = append(result.Removed, digest)
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("registry: 提交 GC 事务失败: %w", err)
	}
	return result, nil
}

// RefCountDiff 描述一次对账中单个摘要引用计数的变化。
type RefCountDiff struct {
	SHA256 string `json:"sha256"`
	Before int64  `json:"before"`
	After  int64  `json:"after"`
}

// ReconcileResult 是一次引用计数对账结果。
type ReconcileResult struct {
	DryRun  bool           `json:"dryRun"`
	Checked int            `json:"checked"`
	Changed []RefCountDiff `json:"changed,omitempty"`
	Missing []string       `json:"missing,omitempty"`
}

// ReconcileRefCounts 以 work_versions 的实际引用（dist/manifest/files 出现次数）重算 blobs.ref_count：
// 只修改与目标值不同的行；被引用但 blobs 表缺行的摘要进入 Missing（调用方应判失败）。
// dryRun=true 时只计算差异与 Missing，不写库。持 GC advisory lock，避免与 GC/删除并发改写。
func (b *Blobs) ReconcileRefCounts(ctx context.Context, dryRun bool) (*ReconcileResult, error) {
	if b.db == nil {
		return nil, errors.New("registry: 对账缺少数据库连接")
	}
	result := &ReconcileResult{DryRun: dryRun}
	conn, err := b.db.Pool.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("registry: 获取对账连接失败: %w", err)
	}
	defer conn.Release()
	var locked bool
	if err := conn.QueryRow(ctx, `select pg_try_advisory_lock($1)`, gcAdvisoryLockKey).Scan(&locked); err != nil {
		return nil, fmt.Errorf("registry: 获取对账 advisory lock 失败: %w", err)
	}
	if !locked {
		return nil, ErrGCBusy
	}
	defer func() { _, _ = conn.Exec(context.Background(), `select pg_advisory_unlock($1)`, gcAdvisoryLockKey) }()
	tx, err := conn.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	// R-04：先在锁外预读一次确定锁集合；真正计算必须在锁内重读，
	// 避免“统计后被并发 Put/Release 覆盖”。
	preRefs, err := queryReferenceCounts(ctx, tx)
	if err != nil {
		return nil, err
	}
	preBlobs, err := queryBlobCounts(ctx, tx)
	if err != nil {
		return nil, err
	}
	lockSet := make([]string, 0, len(preRefs)+len(preBlobs))
	for digest := range preRefs {
		lockSet = append(lockSet, digest)
	}
	for digest := range preBlobs {
		lockSet = append(lockSet, digest)
	}
	if err := b.withDigestLocks(ctx, tx, lockSet, func() error {
		refs, err := queryReferenceCounts(ctx, tx)
		if err != nil {
			return err
		}
		existing, err := queryBlobCounts(ctx, tx)
		if err != nil {
			return err
		}
		result.Checked = len(refs)
		for digest := range refs {
			if _, ok := existing[digest]; !ok {
				result.Missing = append(result.Missing, digest)
			}
		}
		for digest, before := range existing {
			after := refs[digest]
			if after == before {
				continue
			}
			if !dryRun {
				if _, err := tx.Exec(ctx, `update blobs set ref_count=$2 where sha256=$1`, digest, after); err != nil {
					return fmt.Errorf("registry: 更新 blob 引用计数失败: %w", err)
				}
			}
			result.Changed = append(result.Changed, RefCountDiff{SHA256: digest, Before: before, After: after})
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if dryRun {
		return result, nil
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	sort.Slice(result.Missing, func(i, j int) bool { return result.Missing[i] < result.Missing[j] })
	sort.Slice(result.Changed, func(i, j int) bool { return result.Changed[i].SHA256 < result.Changed[j].SHA256 })
	return result, nil
}

// queryBlobCounts 读取 blobs 表的摘要与当前引用计数（对账锁内重读用）。
func queryBlobCounts(ctx context.Context, q db.Queryer) (map[string]int64, error) {
	rows, err := q.Query(ctx, `select sha256, ref_count from blobs`)
	if err != nil {
		return nil, fmt.Errorf("registry: 读取 blobs 失败: %w", err)
	}
	defer rows.Close()
	counts := map[string]int64{}
	for rows.Next() {
		var digest string
		var count int64
		if err := rows.Scan(&digest, &count); err != nil {
			return nil, err
		}
		counts[digest] = count
	}
	return counts, rows.Err()
}

// queryReferenceCounts 按出现次数统计 work_versions 引用的摘要（dist+manifest+files）。
func queryReferenceCounts(ctx context.Context, q db.Queryer) (map[string]int64, error) {
	rows, err := q.Query(ctx, `select sha256, sum(cnt)::bigint from (
		select dist_sha256 as sha256, 1 as cnt from work_versions where dist_sha256 is not null and dist_sha256 <> ''
		union all
		select manifest_sha256, 1 from work_versions where manifest_sha256 is not null and manifest_sha256 <> ''
		union all
		select f->>'sha256', 1
		  from work_versions v
		  cross join lateral jsonb_array_elements(coalesce(v.files, '[]'::jsonb)) f
		 where coalesce(f->>'sha256','') <> ''
	) t group by sha256`)
	if err != nil {
		return nil, fmt.Errorf("registry: 统计版本引用失败: %w", err)
	}
	defer rows.Close()
	counts := map[string]int64{}
	for rows.Next() {
		var digest string
		var count int64
		if err := rows.Scan(&digest, &count); err != nil {
			return nil, err
		}
		counts[digest] = count
	}
	return counts, rows.Err()
}
