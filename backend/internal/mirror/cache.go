package mirror

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// 缓存对象种类。
const (
	KindPackument = "packument"
	KindManifest  = "manifest"
	KindDist      = "dist"
	KindFile      = "file"
	KindCatalog   = "catalog"
	KindWellKnown = "wellknown"
)

const (
	indexFileName  = "index.json"
	indexVersion   = 1
	catalogSyncKey = "catalog:sync"
	wellKnownKey   = "wellknown"
)

// ErrIntegrity 表示缓存数据（或即将写入的数据）与预期摘要不一致。
var ErrIntegrity = errors.New("mirror cache integrity error")

// manifestFile 是版本清单里的单个文件摘要。
type manifestFile struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// manifestInfo 是从 yaji/package-manifest/v1 提取的可离线校验信息。
type manifestInfo struct {
	Version    string                  `json:"version"`
	DistSHA256 string                  `json:"distSha256"`
	DistSize   int64                   `json:"distSize"`
	Files      map[string]manifestFile `json:"files"`
}

// Entry 是缓存索引条目。body 以 SHA-256 内容寻址存放在 objects/ 下，索引只记录元数据。
type Entry struct {
	Key         string            `json:"key"`
	Kind        string            `json:"kind"`
	Package     string            `json:"package,omitempty"`
	Version     string            `json:"version,omitempty"`
	FilePath    string            `json:"filePath,omitempty"`
	BodyFile    string            `json:"bodyFile"`
	SHA256      string            `json:"sha256"`
	Size        int64             `json:"size"`
	ContentType string            `json:"contentType,omitempty"`
	ETag        string            `json:"etag,omitempty"`
	Header      map[string]string `json:"header,omitempty"`
	FetchedAt   time.Time         `json:"fetchedAt"`
	ValidatedAt time.Time         `json:"validatedAt"`
	// Quarantined 表示该条目对应的权威判定未能落盘（或缓存清理失败）：
	// 重启后必须先重新确认才能服务，不能因索引里还有旧字节就继续分发。
	Quarantined bool          `json:"quarantined,omitempty"`
	Manifest    *manifestInfo `json:"manifest,omitempty"`
}

func (e Entry) clone() Entry {
	out := e
	if e.Header != nil {
		out.Header = make(map[string]string, len(e.Header))
		for k, v := range e.Header {
			out.Header[k] = v
		}
	}
	if e.Manifest != nil {
		m := *e.Manifest
		m.Files = make(map[string]manifestFile, len(e.Manifest.Files))
		for k, v := range e.Manifest.Files {
			m.Files[k] = v
		}
		out.Manifest = &m
	}
	return out
}

type indexFile struct {
	Version int              `json:"version"`
	Entries map[string]Entry `json:"entries"`
}

// Cache 是文件系统缓存 + JSON 索引；索引与 body 全部原子写，所有读写经互斥锁串行化。
type Cache struct {
	dir string

	mu      sync.RWMutex
	entries map[string]Entry

	now func() time.Time
}

// OpenCache 打开（或初始化）缓存目录；索引损坏时拒绝启动，避免带病提供错误数据。
func OpenCache(dir string) (*Cache, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, errors.New("缓存目录不能为空")
	}
	if err := os.MkdirAll(filepath.Join(dir, "objects"), 0o750); err != nil {
		return nil, fmt.Errorf("创建缓存目录失败: %w", err)
	}
	c := &Cache{dir: dir, entries: map[string]Entry{}, now: time.Now}
	raw, err := os.ReadFile(filepath.Join(dir, indexFileName))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return c, nil
		}
		return nil, fmt.Errorf("读取缓存索引失败: %w", err)
	}
	if len(raw) == 0 {
		return c, nil
	}
	var idx indexFile
	if err := json.Unmarshal(raw, &idx); err != nil {
		return nil, fmt.Errorf("缓存索引损坏（%s）：%w", indexFileName, err)
	}
	if idx.Version != indexVersion {
		return nil, fmt.Errorf("缓存索引版本不支持：%d", idx.Version)
	}
	for key, e := range idx.Entries {
		if key == "" || e.Key != key || e.BodyFile == "" || e.SHA256 == "" || e.Kind == "" {
			return nil, fmt.Errorf("缓存索引条目损坏：%q", key)
		}
		if _, err := bodyPathFromRel(e.BodyFile); err != nil {
			return nil, fmt.Errorf("缓存索引条目 %q 的 body 路径不合法：%w", key, err)
		}
		if !isHexDigest(e.SHA256) {
			return nil, fmt.Errorf("缓存索引条目 %q 的摘要不合法", key)
		}
		c.entries[key] = e
	}
	return c, nil
}

// Dir 返回缓存根目录。
func (c *Cache) Dir() string { return c.dir }

// Get 返回缓存条目副本。
func (c *Cache) Get(key string) (Entry, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	e, ok := c.entries[key]
	if !ok {
		return Entry{}, false
	}
	return e.clone(), true
}

// Has 报告键是否存在。
func (c *Cache) Has(key string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, ok := c.entries[key]
	return ok
}

// Put 原子写入 body 与索引。调用方必须保证 body 与预期摘要一致（put 会再次校验）。
func (c *Cache) Put(e Entry, body []byte) error {
	if e.Key == "" {
		return errors.New("缓存条目缺少 key")
	}
	if e.Kind == "" {
		return errors.New("缓存条目缺少 kind")
	}
	sum := sha256Hex(body)
	if e.SHA256 == "" {
		e.SHA256 = sum
	}
	e.SHA256 = strings.ToLower(strings.TrimPrefix(e.SHA256, "sha256:"))
	if e.SHA256 != sum {
		return fmt.Errorf("%w: 期望 %s，实际 %s", ErrIntegrity, e.SHA256, sum)
	}
	e.Size = int64(len(body))
	e.BodyFile = bodyRelPath(e.SHA256)
	now := c.now()
	if e.FetchedAt.IsZero() {
		e.FetchedAt = now
	}
	if e.ValidatedAt.IsZero() {
		e.ValidatedAt = now
	}
	e = e.clone()

	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureBodyLocked(e.BodyFile, body); err != nil {
		return err
	}
	c.entries[e.Key] = e
	return c.persistLocked()
}

// Touch 更新条目的最近一次 origin 校验时间（304 后调用）。
func (c *Cache) Touch(key string, validatedAt time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok {
		return nil
	}
	e.ValidatedAt = validatedAt
	c.entries[key] = e
	return c.persistLocked()
}

// Validate 更新条目的最近一次 origin 确认时间，并清除“待重新确认”标记。
func (c *Cache) Validate(key string, validatedAt time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok {
		return nil
	}
	e.ValidatedAt = validatedAt
	e.Quarantined = false
	c.entries[key] = e
	return c.persistLocked()
}

// QuarantineMatching 给满足条件的条目打上“待重新确认”标记并持久化：
// 权威拒绝未能落盘且清理失败时，重启后这些旧字节仍不得直接服务。
func (c *Cache) QuarantineMatching(match func(Entry) bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	changed := false
	for key, e := range c.entries {
		if e.Quarantined || !match(e) {
			continue
		}
		e.Quarantined = true
		c.entries[key] = e
		changed = true
	}
	if !changed {
		return nil
	}
	return c.persistLocked()
}

// UnquarantineMatching 清除满足条件的“待重新确认”标记并持久化：
// 权威精确版允许结果已到达，仍保留的字节可恢复服务（读取时仍做摘要校验）。
func (c *Cache) UnquarantineMatching(match func(Entry) bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	changed := false
	for key, e := range c.entries {
		if !e.Quarantined || !match(e) {
			continue
		}
		e.Quarantined = false
		c.entries[key] = e
		changed = true
	}
	if !changed {
		return nil
	}
	return c.persistLocked()
}

// Delete 删除若干条目并回收不再被引用的 body。
func (c *Cache) Delete(keys ...string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	removed := 0
	for _, key := range keys {
		if _, ok := c.entries[key]; ok {
			delete(c.entries, key)
			removed++
		}
	}
	if removed == 0 {
		return 0, nil
	}
	c.gcBodiesLocked()
	return removed, c.persistLocked()
}

// PurgePackage 删除某包的全部缓存（packument/manifest/dist/files）。
func (c *Cache) PurgePackage(pkg string) (int, error) {
	return c.DeleteMatching(func(e Entry) bool { return e.Package != "" && e.Package == pkg })
}

// PurgeVersion 删除某包某版本的版本作用域缓存（manifest/dist/files），保留 packument。
func (c *Cache) PurgeVersion(pkg, version string) (int, error) {
	return c.DeleteMatching(func(e Entry) bool {
		if e.Package != pkg || e.Version != version {
			return false
		}
		switch e.Kind {
		case KindManifest, KindDist, KindFile:
			return true
		default:
			return false
		}
	})
}

// PurgePackageBytes 删除某包全部版本作用域字节（manifest/dist/files），保留 packument。
// 用于匿名分发 403 download_disabled：停止该作品所有已缓存版本的字节，
// 但保留仍可公开的 packument。
func (c *Cache) PurgePackageBytes(pkg string) (int, error) {
	return c.DeleteMatching(func(e Entry) bool {
		if e.Package != pkg {
			return false
		}
		switch e.Kind {
		case KindManifest, KindDist, KindFile:
			return true
		default:
			return false
		}
	})
}

// DeleteMatching 删除满足条件的条目并回收不再被引用的 body；索引原子落盘。
func (c *Cache) DeleteMatching(match func(Entry) bool) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	removed := 0
	for key, e := range c.entries {
		if match(e) {
			delete(c.entries, key)
			removed++
		}
	}
	if removed == 0 {
		return 0, nil
	}
	c.gcBodiesLocked()
	return removed, c.persistLocked()
}

// Entries 返回全部条目副本（sync 遍历用）。
func (c *Cache) Entries() []Entry {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]Entry, 0, len(c.entries))
	for _, e := range c.entries {
		out = append(out, e.clone())
	}
	return out
}

// ReadBody 读取并校验缓存 body；摘要或大小不一致返回 ErrIntegrity（调用方应删除该条目）。
func (c *Cache) ReadBody(e Entry) ([]byte, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	current, ok := c.entries[e.Key]
	if !ok {
		return nil, fmt.Errorf("%w: 条目已不存在", ErrIntegrity)
	}
	rel, err := bodyPathFromRel(current.BodyFile)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrIntegrity, err)
	}
	data, err := os.ReadFile(filepath.Join(c.dir, rel))
	if err != nil {
		return nil, fmt.Errorf("%w: 读取 body 失败: %v", ErrIntegrity, err)
	}
	if int64(len(data)) != current.Size {
		return nil, fmt.Errorf("%w: body 大小 %d，期望 %d", ErrIntegrity, len(data), current.Size)
	}
	if sha256Hex(data) != current.SHA256 {
		return nil, fmt.Errorf("%w: body 摘要与索引不一致", ErrIntegrity)
	}
	return data, nil
}

// CacheStats 是缓存对象计数。
type CacheStats struct {
	Packuments int
	Manifests  int
	Dists      int
	Files      int
	Stale      int
}

// Stats 统计各类对象数量；stale 由调用方给出的每类 TTL 计算“已过期未重验”条目。
func (c *Cache) Stats(now time.Time, ttl func(kind string) time.Duration) CacheStats {
	c.mu.RLock()
	defer c.mu.RUnlock()
	var s CacheStats
	for _, e := range c.entries {
		switch e.Kind {
		case KindPackument:
			s.Packuments++
		case KindManifest:
			s.Manifests++
		case KindDist:
			s.Dists++
		case KindFile:
			s.Files++
		}
		if ttl != nil && now.Sub(e.ValidatedAt) > ttl(e.Kind) {
			s.Stale++
		}
	}
	return s
}

// ensureBodyLocked 写入内容寻址 body；已存在且摘要一致则复用。
func (c *Cache) ensureBodyLocked(bodyFile string, body []byte) error {
	rel, err := bodyPathFromRel(bodyFile)
	if err != nil {
		return err
	}
	path := filepath.Join(c.dir, rel)
	if existing, err := os.ReadFile(path); err == nil {
		if int64(len(existing)) == int64(len(body)) && sha256Hex(existing) == sha256Hex(body) {
			return nil
		}
	}
	if err := writeFileAtomic(path, body, 0o640); err != nil {
		return fmt.Errorf("写入缓存对象失败: %w", err)
	}
	return nil
}

// gcBodiesLocked 删除不再被任何索引条目引用的 body 文件（调用方持写锁）。
func (c *Cache) gcBodiesLocked() {
	referenced := make(map[string]struct{}, len(c.entries))
	for _, e := range c.entries {
		referenced[e.BodyFile] = struct{}{}
	}
	objectsDir := filepath.Join(c.dir, "objects")
	shards, err := os.ReadDir(objectsDir)
	if err != nil {
		return
	}
	for _, shard := range shards {
		if !shard.IsDir() {
			continue
		}
		shardDir := filepath.Join(objectsDir, shard.Name())
		files, err := os.ReadDir(shardDir)
		if err != nil {
			continue
		}
		for _, f := range files {
			if f.IsDir() {
				continue
			}
			rel := "objects/" + shard.Name() + "/" + f.Name()
			if _, ok := referenced[rel]; ok {
				continue
			}
			_ = os.Remove(filepath.Join(shardDir, f.Name()))
		}
	}
}

func (c *Cache) persistLocked() error {
	idx := indexFile{Version: indexVersion, Entries: c.entries}
	raw, err := json.Marshal(idx)
	if err != nil {
		return fmt.Errorf("编码缓存索引失败: %w", err)
	}
	raw = append(raw, '\n')
	return writeFileAtomic(filepath.Join(c.dir, indexFileName), raw, 0o640)
}

var digestRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

func isHexDigest(s string) bool { return digestRe.MatchString(s) }

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// normalizeDigest 把 "sha256:<hex>" 或裸 hex 规范化为小写裸 hex。
func normalizeDigest(raw string) (string, error) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	raw = strings.TrimPrefix(raw, "sha256:")
	if !isHexDigest(raw) {
		return "", fmt.Errorf("摘要格式不合法：%q", raw)
	}
	return raw, nil
}

func bodyRelPath(digest string) string {
	return "objects/" + digest[:2] + "/" + digest
}

var bodyRelRe = regexp.MustCompile(`^objects/[0-9a-f]{2}/[0-9a-f]{64}$`)

// bodyPathFromRel 校验索引里的相对 body 路径（索引文件被篡改时防止路径穿越）。
func bodyPathFromRel(rel string) (string, error) {
	if !bodyRelRe.MatchString(rel) {
		return "", fmt.Errorf("非法 body 路径 %q", rel)
	}
	base := filepath.Clean(rel)
	if strings.HasPrefix(base, "..") || filepath.IsAbs(base) {
		return "", fmt.Errorf("非法 body 路径 %q", rel)
	}
	return base, nil
}

// cacheKey 辅助函数（包内共享，保证 proxy/sync 与 purge 使用一致键）。

func packageKey(owner, slug string) string {
	return "@" + strings.ToLower(owner) + "/" + strings.ToLower(slug)
}

func packumentKey(owner, slug string) string { return KindPackument + ":" + packageKey(owner, slug) }

func manifestKey(pkg, version string) string { return KindManifest + ":" + pkg + "@" + version }

func distKey(pkg, version string) string { return KindDist + ":" + pkg + "@" + version }

func fileKey(pkg, version, path string) string {
	return KindFile + ":" + pkg + "@" + version + ":" + path
}

func catalogQueryKey(query string) string { return KindCatalog + ":" + query }
