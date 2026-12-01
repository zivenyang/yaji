// Package mirror 实现雅集只读 Registry 镜像（P2 §7）：
//
//   - proxy 模式：按请求回源、短 TTL 重验、origin 不可达时在 STALE_MAX 内提供
//     已缓存的公开对象（X-Yaji-Stale + Warning: 110）；
//   - sync 模式：按 /api/registry/catalog 增量（since/cursor）同步，每轮重验已缓存
//     packument（不依赖 catalog tombstone），本地缓存可离线读；
//   - 缓存：文件系统 + JSON 索引，内容寻址 body、原子写（tmp+rename），并发安全；
//   - 安全：仅回源配置的单一 origin 白名单、不跟随非白名单重定向、不转发访客
//     Cookie/Authorization、不记录访客身份、限制响应大小与超时；
//   - 完整性：manifest/dist/files 的 SHA-256 校验，坏缓存删除并拒绝服务。
//
// 本包只依赖标准库与内部无状态 httpx（不含数据库、不含源站写路径）。
package mirror

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Mode 是镜像运行模式。
type Mode string

const (
	// ModeProxy 按请求回源并在本地缓存。
	ModeProxy Mode = "proxy"
	// ModeSync 按 catalog 增量同步，可离线读。
	ModeSync Mode = "sync"
)

// 配置默认值（契约 §7.1）。
const (
	defaultAddr           = ":8089"
	defaultCacheDir       = ".yaji-mirror-cache"
	defaultSyncInterval   = 5 * time.Minute
	defaultHTTPTimeout    = 30 * time.Second
	defaultMaxBytes       = int64(100 << 20) // 100 MiB
	defaultStaleMax       = 24 * time.Hour
	defaultPackumentTTL   = 30 * time.Second
	defaultManifestTTL    = 60 * time.Second
	defaultDistTTL        = 60 * time.Second
	defaultFileTTL        = 60 * time.Second
	defaultCatalogTTL     = 30 * time.Second
	defaultWellKnownTTL   = 60 * time.Second
	maxRedirectsPerOrigin = 5
)

// Config 是 yaji-mirror 的进程配置。
//
// Origin 必须是单个 http(s) origin（可带路径前缀），不允许包含 userinfo/query/fragment；
// 镜像只向该 origin 回源，不把访客请求头转发出去。
type Config struct {
	Mode       Mode
	Origin     string
	CacheDir   string
	Addr       string
	AdminToken string

	SyncInterval time.Duration
	HTTPTimeout  time.Duration
	MaxBytes     int64
	StaleMax     time.Duration

	// 以下 TTL 是协议级本地缓存新鲜度；默认取契约值，测试可覆盖。
	PackumentTTL time.Duration
	ManifestTTL  time.Duration
	DistTTL      time.Duration
	FileTTL      time.Duration
	CatalogTTL   time.Duration
	WellKnownTTL time.Duration
}

// ConfigFromEnv 从进程环境读取配置（yaji-mirror 不依赖数据库配置）。
func ConfigFromEnv() (Config, error) { return LoadConfig(os.Getenv) }

// LoadConfig 从 getenv 读取并校验配置；mode 非法或 origin 缺失即返回错误，
// 保证命令启动失败而不是带病运行。
func LoadConfig(getenv func(string) string) (Config, error) {
	get := func(key string) string { return strings.TrimSpace(getenv(key)) }

	cfg := Config{
		Mode:         ModeProxy,
		CacheDir:     defaultCacheDir,
		Addr:         defaultAddr,
		SyncInterval: defaultSyncInterval,
		HTTPTimeout:  defaultHTTPTimeout,
		MaxBytes:     defaultMaxBytes,
		StaleMax:     defaultStaleMax,
		PackumentTTL: defaultPackumentTTL,
		ManifestTTL:  defaultManifestTTL,
		DistTTL:      defaultDistTTL,
		FileTTL:      defaultFileTTL,
		CatalogTTL:   defaultCatalogTTL,
		WellKnownTTL: defaultWellKnownTTL,
		AdminToken:   getenv("YAJI_MIRROR_ADMIN_TOKEN"), // token 按原文使用，不做裁剪
	}

	if raw := get("YAJI_MIRROR_MODE"); raw != "" {
		mode := Mode(strings.ToLower(raw))
		if mode != ModeProxy && mode != ModeSync {
			return Config{}, fmt.Errorf("YAJI_MIRROR_MODE 必须是 proxy 或 sync（当前 %q）", raw)
		}
		cfg.Mode = mode
	}
	cfg.Origin = get("YAJI_MIRROR_ORIGIN")
	if cfg.Origin == "" {
		return Config{}, errors.New("YAJI_MIRROR_ORIGIN 必填：镜像只回源配置的单一 origin 白名单")
	}
	if raw := get("YAJI_MIRROR_CACHE_DIR"); raw != "" {
		cfg.CacheDir = raw
	}
	if raw := get("YAJI_MIRROR_ADDR"); raw != "" {
		cfg.Addr = raw
	}

	var err error
	if cfg.SyncInterval, err = parseDuration("YAJI_MIRROR_SYNC_INTERVAL", get("YAJI_MIRROR_SYNC_INTERVAL"), defaultSyncInterval); err != nil {
		return Config{}, err
	}
	if cfg.HTTPTimeout, err = parseDuration("YAJI_MIRROR_HTTP_TIMEOUT", get("YAJI_MIRROR_HTTP_TIMEOUT"), defaultHTTPTimeout); err != nil {
		return Config{}, err
	}
	if cfg.StaleMax, err = parseDuration("YAJI_MIRROR_STALE_MAX", get("YAJI_MIRROR_STALE_MAX"), defaultStaleMax); err != nil {
		return Config{}, err
	}
	if raw := get("YAJI_MIRROR_MAX_BYTES"); raw != "" {
		cfg.MaxBytes, err = parseBytes(raw)
		if err != nil {
			return Config{}, fmt.Errorf("YAJI_MIRROR_MAX_BYTES 不合法：%w", err)
		}
		if cfg.MaxBytes <= 0 {
			return Config{}, errors.New("YAJI_MIRROR_MAX_BYTES 必须为正整数")
		}
	}
	if err := cfg.validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// validate 校验配置并规范化 origin；NewServer 也会对直接构造的 Config 调用。
func (c Config) validate() error {
	switch c.Mode {
	case ModeProxy, ModeSync:
	case "":
		return errors.New("镜像模式不能为空（proxy 或 sync）")
	default:
		return fmt.Errorf("镜像模式 %q 不合法（proxy 或 sync）", c.Mode)
	}
	if _, err := parseOrigin(c.Origin); err != nil {
		return err
	}
	if strings.TrimSpace(c.CacheDir) == "" {
		return errors.New("YAJI_MIRROR_CACHE_DIR 不能为空")
	}
	if strings.TrimSpace(c.Addr) == "" {
		return errors.New("YAJI_MIRROR_ADDR 不能为空")
	}
	if c.SyncInterval <= 0 {
		return errors.New("YAJI_MIRROR_SYNC_INTERVAL 必须大于 0")
	}
	if c.HTTPTimeout <= 0 {
		return errors.New("YAJI_MIRROR_HTTP_TIMEOUT 必须大于 0")
	}
	if c.MaxBytes <= 0 {
		return errors.New("YAJI_MIRROR_MAX_BYTES 必须大于 0")
	}
	if c.StaleMax <= 0 {
		return errors.New("YAJI_MIRROR_STALE_MAX 必须大于 0")
	}
	return nil
}

// withDefaults 填充零值 TTL 与 mode 默认值，返回可直接使用的配置。
func (c Config) withDefaults() Config {
	if c.Mode == "" {
		c.Mode = ModeProxy
	}
	if c.SyncInterval <= 0 {
		c.SyncInterval = defaultSyncInterval
	}
	if c.HTTPTimeout <= 0 {
		c.HTTPTimeout = defaultHTTPTimeout
	}
	if c.MaxBytes <= 0 {
		c.MaxBytes = defaultMaxBytes
	}
	if c.StaleMax <= 0 {
		c.StaleMax = defaultStaleMax
	}
	if c.CacheDir == "" {
		c.CacheDir = defaultCacheDir
	}
	if c.Addr == "" {
		c.Addr = defaultAddr
	}
	if c.PackumentTTL <= 0 {
		c.PackumentTTL = defaultPackumentTTL
	}
	if c.ManifestTTL <= 0 {
		c.ManifestTTL = defaultManifestTTL
	}
	if c.DistTTL <= 0 {
		c.DistTTL = defaultDistTTL
	}
	if c.FileTTL <= 0 {
		c.FileTTL = defaultFileTTL
	}
	if c.CatalogTTL <= 0 {
		c.CatalogTTL = defaultCatalogTTL
	}
	if c.WellKnownTTL <= 0 {
		c.WellKnownTTL = defaultWellKnownTTL
	}
	return c
}

// ttlFor 返回某类缓存对象的本地 TTL。
func (c Config) ttlFor(kind string) time.Duration {
	switch kind {
	case KindPackument:
		return c.PackumentTTL
	case KindManifest:
		return c.ManifestTTL
	case KindDist:
		return c.DistTTL
	case KindFile:
		return c.FileTTL
	case KindCatalog:
		return c.CatalogTTL
	case KindWellKnown:
		return c.WellKnownTTL
	default:
		return c.ManifestTTL
	}
}

// parseOrigin 解析并校验单一 origin 白名单。
func parseOrigin(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("YAJI_MIRROR_ORIGIN 必填")
	}
	if strings.ContainsAny(raw, " \t\r\n") {
		return nil, errors.New("YAJI_MIRROR_ORIGIN 不能包含空白字符")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("YAJI_MIRROR_ORIGIN 不是合法 URL：%w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("YAJI_MIRROR_ORIGIN 必须是 http 或 https（当前 %q）", u.Scheme)
	}
	if u.Host == "" {
		return nil, errors.New("YAJI_MIRROR_ORIGIN 缺少主机名")
	}
	if u.User != nil {
		return nil, errors.New("YAJI_MIRROR_ORIGIN 不允许包含凭据（userinfo）")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("YAJI_MIRROR_ORIGIN 不允许包含 query 或 fragment")
	}
	u.Scheme = scheme
	u.Path = strings.TrimSuffix(u.Path, "/")
	u.RawPath = ""
	return u, nil
}

// parseDuration 解析时长：支持 Go duration（30s/5m/24h）与纯整数秒。
func parseDuration(name, raw string, def time.Duration) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return def, nil
	}
	if d, err := time.ParseDuration(raw); err == nil {
		if d <= 0 {
			return 0, fmt.Errorf("%s 必须大于 0（当前 %q）", name, raw)
		}
		return d, nil
	}
	if secs, err := strconv.ParseInt(raw, 10, 64); err == nil {
		if secs <= 0 {
			return 0, fmt.Errorf("%s 必须大于 0（当前 %q）", name, raw)
		}
		return time.Duration(secs) * time.Second, nil
	}
	return 0, fmt.Errorf("%s 不是合法时长（示例：30s、5m、24h）", name)
}

// parseBytes 解析字节数：纯整数（字节）或带 KiB/MiB/GiB 后缀（1MiB=1<<20）。
func parseBytes(raw string) (int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, errors.New("空值")
	}
	upper := strings.ToUpper(raw)
	units := []struct {
		suffix string
		mul    int64
	}{
		{"GIB", 1 << 30}, {"MIB", 1 << 20}, {"KIB", 1 << 10},
		{"GB", 1000 * 1000 * 1000}, {"MB", 1000 * 1000}, {"KB", 1000},
	}
	mul := int64(1)
	for _, u := range units {
		if strings.HasSuffix(upper, u.suffix) {
			mul = u.mul
			upper = strings.TrimSuffix(upper, u.suffix)
			break
		}
	}
	n, err := strconv.ParseInt(strings.TrimSpace(upper), 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%q 不是合法字节数", raw)
	}
	if n > (1<<62)/mul {
		return 0, errors.New("数值过大")
	}
	return n * mul, nil
}
