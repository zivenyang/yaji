// Package config 负责读取雅集后端的环境变量配置。
//
// 所有秘密只从环境变量或本地 .env 文件读取；.env 不提交到仓库。
// 本包不会把秘密写入日志或返回给 HTTP 客户端。
package config

import (
	"bufio"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"yaji/internal/platform"
)

// Config 是进程级配置。字符串字段中可能包含秘密，禁止整体打印。
type Config struct {
	M5             []*platform.M5Stream
	Writers        map[string]*platform.Writer
	Addr           string
	PreviewAddr    string
	PreviewBaseURL string
	// PreviewHostMode 决定预览 origin：path（/pv/<ticket>/，默认兼容模式）、
	// host（<ticket>.<PreviewWildcardHost>）或 auto（配置通配域时 host，否则 path）。
	PreviewHostMode     string
	PreviewWildcardHost string
	// Office 转换 worker 使用的 LibreOffice 命令与安全上限。
	OfficeConverterBin            string
	OfficeConverterTimeout        time.Duration
	OfficeConverterMaxInputBytes  int64
	OfficeConverterMaxOutputBytes int64
	OfficeConverterMaxPages       int
	PublicOrigin                  string
	// PreviewFrameAncestors 是允许嵌入预览 iframe 的主站 origin 列表。
	// 默认只允许 PublicOrigin；本地 Docker 可同时允许 localhost 与 127.0.0.1。
	PreviewFrameAncestors []string

	DatabaseURL string
	// 数据库 TLS：YAJI_DB_SSLMODE 覆盖/追加 sslmode，YAJI_DB_SSLROOTCERT 追加 CA 路径。
	// 生产（public）必须显式 require/verify-ca/verify-full，不允许驱动回退到明文。
	DatabaseSSLMode     string
	DatabaseSSLROOTCERT string

	S3Endpoint  string
	S3AccessKey string
	S3SecretKey string
	S3Bucket    string
	S3Region    string

	SessionSecret string
	CookieSecure  bool

	InstanceID string
	Mode       string

	// TakedownPublicStatus 是下架作品在公开面返回的 HTTP 状态：410（默认，明确告知已下架）或 404（不泄露存在性）。
	TakedownPublicStatus string
	// PublishReview 是首次公开审核模式：auto（默认，直接公开）或 manual（生成 work.publish 审批）。
	PublishReview string

	Platform         *platform.Client
	LocalLogin       bool
	Registration     bool
	Providers        map[string]*platform.Provider
	GitAllowedHosts  []string
	GitAllowFile     bool
	GitAllowInsecure bool
	GitCAFile        string
	PreviewEnabled   bool
	WebDist          string
	DevSeed          bool

	// AllowInsecurePublicHTTP 是 public 模式下的显式危险开关（仅隔离验收使用）：
	// 允许 http PublicOrigin / CookieSecure=false / DB sslmode=disable，但绝不放宽
	// 弱默认秘密校验。生产必须保持 false。
	AllowInsecurePublicHTTP bool

	// 实例级内存令牌桶（单实例、按进程生效）。0 表示禁用该桶。
	RateLimitEnabled      bool
	RateLimitLoginPerMin  int
	RateLimitUploadPerMin int
	RateLimitMCPPerMin    int
	RateLimitReadPerMin   int
	RateLimitOAuthPerMin  int

	// /healthz 的 analytics worker 健康阈值：启用后超过首次 grace 仍无成功水位，
	// 或最近成功早于 stale 阈值，判定 stale（degraded），不再无限期把 idle 当 ok。
	HealthAnalyticsFirstRunGrace time.Duration
	HealthAnalyticsStaleAfter    time.Duration

	// 结构化日志：LogFormat=text|json（public 默认 json，intranet 默认 text）；
	// LogLevel=debug|info|warn|error（默认 info）。
	LogFormat string
	LogLevel  string

	// TrustedProxyCIDRs 是允许提供 X-Forwarded-For 的反向代理网段（逗号分隔 CIDR）。
	// 默认信任本机与 RFC1918 私网（docker/nginx 同机部署开箱可用）；显式 "none" 关闭。
	// 只有 RemoteAddr 命中这些网段时才解析 XFF，防止外部伪造来源 IP。
	TrustedProxyCIDRs []string

	// StrictSecrets=true 时 intranet 也拒绝 dev 占位秘密（CI/验收可开启）；
	// 默认 false：本地/隔离 compose 栈继续用 dev 默认值启动，但会产生 Warnings。
	StrictSecrets bool
	// Warnings 是启动时收集的非致命安全提示（如 intranet 使用 dev 默认秘密），由入口打印。
	Warnings []string

	// trustedProxyNets 是 TrustedProxyCIDRs 解析结果（Load 时填充）。
	trustedProxyNets []*net.IPNet

	// P3 运营统计 worker：默认随 yajid 启动；失败只记状态/日志，不阻断主业务。
	AnalyticsEnabled                 bool
	AnalyticsInterval                time.Duration
	AnalyticsLookbackDays            int
	AnalyticsEventRetentionDays      int
	AnalyticsAggregateRetentionMonth int
	AnalyticsCleanupInterval         time.Duration

	SessionTTL  time.Duration
	TicketTTL   time.Duration
	UploadTTL   time.Duration
	ApprovalTTL time.Duration
	GitTimeout  time.Duration

	// 远程 MCP 候选：OAuth resource 与工具/上传开关。
	// MCPResource 是 <PublicOrigin>/mcp 的 canonical resource；MCPAllowedOrigins 是
	// 允许出现在 /mcp Origin 头中的可信 origin（默认仅 PublicOrigin）。
	MCPResource       string
	MCPAllowedOrigins []string
	// UploadPutGrantEnabled 默认 false：关闭时新模式不创建、不签发、不接收字节、
	// 不完成、不消费；旧 Web/Agent 上传模式不受影响。
	UploadPutGrantEnabled bool
	// UploadGrantTTL 是 PUT 授权默认有效期，且不超过上传会话与签发 token 剩余有效期。
	UploadGrantTTL time.Duration
	// UploadStateTTL 是完成/消费终态回执索引的保留期限（不缩短既有操作/幂等语义）。
	UploadStateTTL time.Duration
	// UploadCompletionLease 是 complete 冻结代次的短租约；进程崩溃后最多等待该
	// 时长即可被后续 complete 接管；启动时会清退上一进程遗留的冻结代次。
	UploadCompletionLease time.Duration
	// UploadMaxActiveBytesPerOwner 是同一账号有效上传会话声明字节的原子预算。
	UploadMaxActiveBytesPerOwner int64
}

func env(get func(string) string, key, def string) string {
	if v := strings.TrimSpace(get(key)); v != "" {
		return v
	}
	return def
}

func envBool(get func(string) string, key string, def bool) bool {
	v := strings.TrimSpace(get(key))
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def
	}
	return b
}

func envInt(get func(string) string, key string, def int) int {
	v := strings.TrimSpace(get(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func envDuration(get func(string) string, key string, def time.Duration) time.Duration {
	v := strings.TrimSpace(get(key))
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return def
	}
	return d
}

// Load 读取 .env（若存在）再读取进程环境变量。已存在的环境变量优先。
func Load() (*Config, error) {
	loadDotEnv()
	return fromGetter(os.Getenv)
}

func fromGetter(get func(string) string) (*Config, error) {
	cfg := &Config{
		Addr:                             env(get, "YAJI_ADDR", "127.0.0.1:8088"),
		PreviewAddr:                      env(get, "YAJI_PREVIEW_ADDR", "127.0.0.1:8089"),
		PreviewBaseURL:                   env(get, "YAJI_PREVIEW_BASE_URL", "http://localhost:8089"),
		PreviewHostMode:                  strings.ToLower(strings.TrimSpace(env(get, "YAJI_PREVIEW_HOST_MODE", "path"))),
		PreviewWildcardHost:              strings.Trim(strings.ToLower(strings.TrimSpace(get("YAJI_PREVIEW_WILDCARD_HOST"))), "."),
		OfficeConverterBin:               env(get, "YAJI_OFFICE_CONVERTER_BIN", "soffice"),
		OfficeConverterTimeout:           envDuration(get, "YAJI_OFFICE_CONVERTER_TIMEOUT", 60*time.Second),
		OfficeConverterMaxInputBytes:     int64(envInt(get, "YAJI_OFFICE_CONVERTER_MAX_INPUT_BYTES", 25<<20)),
		OfficeConverterMaxOutputBytes:    int64(envInt(get, "YAJI_OFFICE_CONVERTER_MAX_OUTPUT_BYTES", 100<<20)),
		OfficeConverterMaxPages:          envInt(get, "YAJI_OFFICE_CONVERTER_MAX_PAGES", 200),
		PublicOrigin:                     env(get, "YAJI_PUBLIC_ORIGIN", "http://127.0.0.1:8088"),
		DatabaseURL:                      strings.TrimSpace(get("YAJI_DATABASE_URL")),
		DatabaseSSLMode:                  strings.TrimSpace(get("YAJI_DB_SSLMODE")),
		DatabaseSSLROOTCERT:              strings.TrimSpace(get("YAJI_DB_SSLROOTCERT")),
		S3Endpoint:                       env(get, "YAJI_S3_ENDPOINT", "http://127.0.0.1:59000"),
		S3AccessKey:                      strings.TrimSpace(get("YAJI_S3_ACCESS_KEY")),
		S3SecretKey:                      strings.TrimSpace(get("YAJI_S3_SECRET_KEY")),
		S3Bucket:                         env(get, "YAJI_S3_BUCKET", "yaji"),
		S3Region:                         env(get, "YAJI_S3_REGION", "us-east-1"),
		SessionSecret:                    strings.TrimSpace(get("YAJI_SESSION_SECRET")),
		CookieSecure:                     envBool(get, "YAJI_COOKIE_SECURE", false),
		InstanceID:                       env(get, "YAJI_INSTANCE_ID", "yaji-local"),
		Mode:                             env(get, "YAJI_MODE", "intranet"),
		TakedownPublicStatus:             env(get, "YAJI_TAKEDOWN_PUBLIC_STATUS", "410"),
		PublishReview:                    env(get, "YAJI_PUBLISH_REVIEW", "auto"),
		GitAllowFile:                     envBool(get, "YAJI_GIT_ALLOW_FILE", false),
		GitAllowInsecure:                 envBool(get, "YAJI_GIT_ALLOW_INSECURE", false),
		GitCAFile:                        strings.TrimSpace(get("YAJI_GIT_CA_FILE")),
		PreviewEnabled:                   envBool(get, "YAJI_PREVIEW_ENABLED", true),
		WebDist:                          strings.TrimSpace(get("YAJI_WEB_DIST")),
		DevSeed:                          envBool(get, "YAJI_DEV_SEED", false),
		AllowInsecurePublicHTTP:          envBool(get, "YAJI_ALLOW_INSECURE_PUBLIC_HTTP", false),
		RateLimitEnabled:                 envBool(get, "YAJI_RATE_LIMIT_ENABLED", true),
		RateLimitLoginPerMin:             envInt(get, "YAJI_RATE_LIMIT_LOGIN_PER_MIN", 60),
		RateLimitUploadPerMin:            envInt(get, "YAJI_RATE_LIMIT_UPLOAD_PER_MIN", 240),
		RateLimitMCPPerMin:               envInt(get, "YAJI_RATE_LIMIT_MCP_PER_MIN", 600),
		RateLimitReadPerMin:              envInt(get, "YAJI_RATE_LIMIT_READ_PER_MIN", 6000),
		RateLimitOAuthPerMin:             envInt(get, "YAJI_RATE_LIMIT_OAUTH_PER_MIN", 60),
		StrictSecrets:                    envBool(get, "YAJI_STRICT_SECRETS", false),
		TrustedProxyCIDRs:                splitCSV(get("YAJI_TRUSTED_PROXY_CIDRS")),
		AnalyticsEnabled:                 envBool(get, "YAJI_ANALYTICS_ENABLED", true),
		AnalyticsInterval:                envDuration(get, "YAJI_ANALYTICS_INTERVAL", 5*time.Minute),
		AnalyticsLookbackDays:            envInt(get, "YAJI_ANALYTICS_LOOKBACK_DAYS", 7),
		AnalyticsEventRetentionDays:      envInt(get, "YAJI_ANALYTICS_EVENT_RETENTION_DAYS", 30),
		AnalyticsAggregateRetentionMonth: envInt(get, "YAJI_ANALYTICS_AGGREGATE_RETENTION_MONTHS", 24),
		AnalyticsCleanupInterval:         envDuration(get, "YAJI_ANALYTICS_CLEANUP_INTERVAL", 24*time.Hour),
		HealthAnalyticsFirstRunGrace:     envDuration(get, "YAJI_HEALTH_ANALYTICS_FIRST_RUN_GRACE", 10*time.Minute),
		HealthAnalyticsStaleAfter:        envDuration(get, "YAJI_HEALTH_ANALYTICS_STALE_AFTER", 30*time.Minute),
		SessionTTL:                       30 * 24 * time.Hour,
		TicketTTL:                        10 * time.Minute,
		UploadTTL:                        time.Hour,
		ApprovalTTL:                      24 * time.Hour,
		GitTimeout:                       90 * time.Second,
		MCPAllowedOrigins:                splitCSV(get("YAJI_MCP_ALLOWED_ORIGINS")),
		UploadPutGrantEnabled:            envBool(get, "YAJI_UPLOAD_PUT_GRANT_ENABLED", false),
		UploadGrantTTL:                   envDuration(get, "YAJI_UPLOAD_GRANT_TTL", 5*time.Minute),
		UploadStateTTL:                   envDuration(get, "YAJI_UPLOAD_STATE_TTL", 24*time.Hour),
		UploadCompletionLease:            envDuration(get, "YAJI_UPLOAD_COMPLETION_LEASE", 2*time.Minute),
		UploadMaxActiveBytesPerOwner:     int64(envInt(get, "YAJI_UPLOAD_MAX_ACTIVE_BYTES_PER_OWNER", 256<<20)),
	}
	for _, h := range strings.Split(get("YAJI_GIT_ALLOWED_HOSTS"), ",") {
		h = strings.TrimSpace(strings.ToLower(h))
		if h != "" {
			cfg.GitAllowedHosts = append(cfg.GitAllowedHosts, h)
		}
	}
	cfg.PublicOrigin = strings.TrimRight(cfg.PublicOrigin, "/")
	cfg.PreviewBaseURL = strings.TrimRight(cfg.PreviewBaseURL, "/")
	if cfg.PreviewHostMode == "" {
		cfg.PreviewHostMode = "path"
	}
	// MCP canonical resource 由受信配置确定，不从 Host/转发头推导。
	cfg.MCPResource = cfg.PublicOrigin + "/mcp"
	normalizedOrigins := make([]string, 0, len(cfg.MCPAllowedOrigins)+1)
	for _, raw := range append([]string{cfg.PublicOrigin}, cfg.MCPAllowedOrigins...) {
		origin := strings.TrimRight(strings.TrimSpace(raw), "/")
		if origin == "" {
			continue
		}
		u, err := url.Parse(origin)
		if err != nil || u.Scheme == "" || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return nil, fmt.Errorf("MCP allowed origin 必须是纯 origin（scheme://host[:port]），当前为 %q", raw)
		}
		if u.Scheme != "https" {
			host := strings.ToLower(u.Hostname())
			if !(u.Scheme == "http" && (host == "localhost" || host == "127.0.0.1" || host == "::1" || strings.HasPrefix(host, "127."))) {
				return nil, fmt.Errorf("MCP allowed origin 只允许 https 或隔离 loopback http，当前为 %q", raw)
			}
		}
		seen := false
		for _, existing := range normalizedOrigins {
			if existing == origin {
				seen = true
				break
			}
		}
		if !seen {
			normalizedOrigins = append(normalizedOrigins, origin)
		}
	}
	cfg.MCPAllowedOrigins = normalizedOrigins
	if cfg.UploadGrantTTL < time.Minute {
		cfg.UploadGrantTTL = time.Minute
	}
	if cfg.UploadGrantTTL > time.Hour {
		cfg.UploadGrantTTL = time.Hour
	}
	if cfg.UploadCompletionLease < time.Minute {
		cfg.UploadCompletionLease = time.Minute
	}
	if cfg.UploadCompletionLease > 15*time.Minute {
		cfg.UploadCompletionLease = 15 * time.Minute
	}
	if cfg.UploadMaxActiveBytesPerOwner < 100<<20 {
		cfg.UploadMaxActiveBytesPerOwner = 100 << 20
	}
	if cfg.UploadMaxActiveBytesPerOwner > 1<<30 {
		cfg.UploadMaxActiveBytesPerOwner = 1 << 30
	}
	frameAncestors, err := parseFrameAncestors(strings.TrimSpace(get("YAJI_PREVIEW_FRAME_ANCESTORS")), cfg.PublicOrigin)
	if err != nil {
		return nil, err
	}
	cfg.PreviewFrameAncestors = frameAncestors

	if cfg.Mode != "intranet" && cfg.Mode != "public" {
		return nil, fmt.Errorf("YAJI_MODE 只能是 intranet 或 public，当前为 %q", cfg.Mode)
	}
	// 结构化日志：生产（public）默认 JSON，开发/内网默认 text；显式值必须合法。
	cfg.LogFormat = strings.ToLower(strings.TrimSpace(get("YAJI_LOG_FORMAT")))
	if cfg.LogFormat == "" {
		if cfg.Mode == "public" {
			cfg.LogFormat = "json"
		} else {
			cfg.LogFormat = "text"
		}
	}
	if cfg.LogFormat != "text" && cfg.LogFormat != "json" {
		return nil, fmt.Errorf("YAJI_LOG_FORMAT 只能是 text 或 json，当前为 %q", cfg.LogFormat)
	}
	cfg.LogLevel = strings.ToLower(strings.TrimSpace(get("YAJI_LOG_LEVEL")))
	if cfg.LogLevel == "" {
		cfg.LogLevel = "info"
	}
	switch cfg.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return nil, fmt.Errorf("YAJI_LOG_LEVEL 只能是 debug/info/warn/error，当前为 %q", cfg.LogLevel)
	}
	// 下架公开面状态与首次公开审核模式：只接受设计 §5.4/§3.3.3 约定的值，避免拼错时静默降级。
	if cfg.TakedownPublicStatus != "410" && cfg.TakedownPublicStatus != "404" {
		return nil, fmt.Errorf("YAJI_TAKEDOWN_PUBLIC_STATUS 只能是 410 或 404，当前为 %q", cfg.TakedownPublicStatus)
	}
	if cfg.PublishReview != "auto" && cfg.PublishReview != "manual" {
		return nil, fmt.Errorf("YAJI_PUBLISH_REVIEW 只能是 auto 或 manual，当前为 %q", cfg.PublishReview)
	}
	// P3 统计 worker：数值型配置做下限/上限裁剪，避免 0 或异常值导致空转/过度重算。
	if cfg.AnalyticsInterval < 10*time.Second {
		cfg.AnalyticsInterval = 10 * time.Second
	}
	if cfg.AnalyticsCleanupInterval < time.Minute {
		cfg.AnalyticsCleanupInterval = time.Minute
	}
	if cfg.HealthAnalyticsFirstRunGrace < time.Minute {
		cfg.HealthAnalyticsFirstRunGrace = time.Minute
	}
	if cfg.HealthAnalyticsFirstRunGrace > 24*time.Hour {
		cfg.HealthAnalyticsFirstRunGrace = 24 * time.Hour
	}
	if cfg.HealthAnalyticsStaleAfter < time.Minute {
		cfg.HealthAnalyticsStaleAfter = time.Minute
	}
	if cfg.HealthAnalyticsStaleAfter > 7*24*time.Hour {
		cfg.HealthAnalyticsStaleAfter = 7 * 24 * time.Hour
	}
	if cfg.AnalyticsLookbackDays < 1 {
		cfg.AnalyticsLookbackDays = 1
	}
	if cfg.AnalyticsLookbackDays > 30 {
		cfg.AnalyticsLookbackDays = 30
	}
	if cfg.AnalyticsEventRetentionDays < 1 {
		cfg.AnalyticsEventRetentionDays = 1
	}
	// 重算窗口必须小于等于原始事件保留期，否则整日 rebuild 会用已清理事件覆盖旧日聚合。
	if cfg.AnalyticsEventRetentionDays < cfg.AnalyticsLookbackDays {
		cfg.AnalyticsEventRetentionDays = cfg.AnalyticsLookbackDays
	}
	if cfg.AnalyticsAggregateRetentionMonth < 1 {
		cfg.AnalyticsAggregateRetentionMonth = 1
	}
	if cfg.AnalyticsAggregateRetentionMonth > 120 {
		cfg.AnalyticsAggregateRetentionMonth = 120
	}
	// 不安全组合：日聚合保留期短于 raw 保留期 + 重算窗口时，已归档到 baseline 的
	// 事件仍留在 raw，下一轮可能被重新补算，造成 lifetime 重复入账。
	if cfg.AnalyticsAggregateRetentionMonth*28 < cfg.AnalyticsEventRetentionDays+cfg.AnalyticsLookbackDays {
		return nil, fmt.Errorf("YAJI_ANALYTICS_AGGREGATE_RETENTION_MONTHS=%d 太短：必须覆盖 EVENT_RETENTION_DAYS=%d + LOOKBACK_DAYS=%d",
			cfg.AnalyticsAggregateRetentionMonth, cfg.AnalyticsEventRetentionDays, cfg.AnalyticsLookbackDays)
	}
	if cfg.DatabaseURL == "" {
		return nil, fmt.Errorf("缺少 YAJI_DATABASE_URL；可参考仓库根目录 .env.example")
	}
	if cfg.SessionSecret == "" {
		return nil, fmt.Errorf("缺少 YAJI_SESSION_SECRET；可参考仓库根目录 .env.example")
	}
	if len(cfg.SessionSecret) < 32 {
		return nil, fmt.Errorf("YAJI_SESSION_SECRET 至少需要 32 个字符")
	}
	if cfg.S3AccessKey == "" || cfg.S3SecretKey == "" {
		return nil, fmt.Errorf("缺少 YAJI_S3_ACCESS_KEY / YAJI_S3_SECRET_KEY；可参考仓库根目录 .env.example")
	}
	trusted, err := parseTrustedProxies(strings.TrimSpace(get("YAJI_TRUSTED_PROXY_CIDRS")))
	if err != nil {
		return nil, err
	}
	cfg.TrustedProxyCIDRs = trusted.raw
	cfg.trustedProxyNets = trusted.nets
	if err := cfg.applyDatabaseTLS(); err != nil {
		return nil, err
	}
	if err := cfg.validateSecurity(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// ---------- 可信代理与真实客户端 IP（限流/幂等/统计去重共用） ----------

// defaultTrustedProxyCIDRs 是内网/容器默认反代网段：本机回环 + RFC1918 私网。
// 生产应按实际反代网段收紧（例如只保留 nginx 所在 /32 或 docker 网段）。
const defaultTrustedProxyCIDRs = "127.0.0.1/32,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16"

type trustedProxyConfig struct {
	raw  []string
	nets []*net.IPNet
}

// parseTrustedProxies 解析逗号分隔 CIDR；值 "none"（大小写不敏感）表示不信任任何代理。
// 未配置（空）时使用内网/容器默认网段；单个 IP 自动按 /32 或 /128 处理。
func parseTrustedProxies(raw string) (trustedProxyConfig, error) {
	raw = strings.TrimSpace(raw)
	if strings.EqualFold(raw, "none") {
		return trustedProxyConfig{}, nil
	}
	if raw == "" {
		raw = defaultTrustedProxyCIDRs
	}
	var out trustedProxyConfig
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		cidr := part
		if !strings.Contains(cidr, "/") {
			if ip := net.ParseIP(cidr); ip != nil {
				if ip.To4() != nil {
					cidr = part + "/32"
				} else {
					cidr = part + "/128"
				}
			}
		}
		_, network, err := net.ParseCIDR(cidr)
		if err != nil {
			return trustedProxyConfig{}, fmt.Errorf("YAJI_TRUSTED_PROXY_CIDRS 含无效 CIDR %q", part)
		}
		out.raw = append(out.raw, network.String())
		out.nets = append(out.nets, network)
	}
	return out, nil
}

func splitCSV(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// IsTrustedProxy 报告 ip 是否来自已配置的反向代理网段。
func (c *Config) IsTrustedProxy(ip net.IP) bool {
	if c == nil || ip == nil {
		return false
	}
	nets := c.trustedProxyNets
	if nets == nil && len(c.TrustedProxyCIDRs) > 0 {
		// 直接构造 Config（测试/嵌入）时按原始 CIDR 惰性解析；Load 路径已预解析。
		if parsed, err := parseTrustedProxies(strings.Join(c.TrustedProxyCIDRs, ",")); err == nil {
			nets = parsed.nets
		}
	}
	for _, network := range nets {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

// ClientIP 解析真实客户端 IP：
//   - RemoteAddr 不可解析时原样返回（调用方只把它当内存 key/哈希输入，不写日志）；
//   - RemoteAddr 不在可信代理网段时，忽略 X-Forwarded-For（防伪造）；
//   - 可信代理链从右向左跳过可信代理，返回第一个不可信跳；全链可信时退回直连地址。
func (c *Config) ClientIP(remoteAddr, forwardedFor string) string {
	remote := hostFromAddr(remoteAddr)
	if remote == "" {
		return remoteAddr
	}
	remoteIP := net.ParseIP(remote)
	if remoteIP == nil {
		return remote
	}
	if c == nil || !c.IsTrustedProxy(remoteIP) {
		return remoteIP.String()
	}
	hops := []string{}
	for _, part := range strings.Split(forwardedFor, ",") {
		if part = strings.TrimSpace(part); part != "" {
			hops = append(hops, part)
		}
	}
	hops = append(hops, remote)
	leftmost := remoteIP
	for i := len(hops) - 1; i >= 0; i-- {
		ip := parseIPWithOptionalPort(hops[i])
		if ip == nil {
			continue
		}
		if i == 0 {
			leftmost = ip
		}
		// 从右向左跳过可信代理；第一个不可信跳就是真实客户端。
		if !c.IsTrustedProxy(ip) {
			return ip.String()
		}
	}
	// 整条链都在可信网段（内网客户端经内网反代）：返回最左一跳。
	return leftmost.String()
}

// hostFromAddr 去掉 host:port（兼容 IPv6 方括号）只保留 host。
func hostFromAddr(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return strings.Trim(host, "[]")
	}
	// 无端口：可能是裸 IPv4/IPv6。
	return strings.Trim(addr, "[]")
}

// parseIPWithOptionalPort 解析 XFF/RemoteAddr 中的 IP（可带端口、IPv6 方括号）。
func parseIPWithOptionalPort(raw string) net.IP {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.EqualFold(raw, "unknown") {
		return nil
	}
	if ip := net.ParseIP(strings.Trim(raw, "[]")); ip != nil {
		return ip
	}
	if host, _, err := net.SplitHostPort(raw); err == nil {
		return net.ParseIP(strings.Trim(host, "[]"))
	}
	return nil
}

// ---------- 安全启动校验（P4 GA） ----------

// 已知弱占位值：public 模式下出现即拒绝启动（alpha/beta 时代 compose/.env.example 的默认值）。
var knownWeakSecrets = []string{
	"dev-only-session-secret-change-me-32bytes",
	"dev-only-session-secret-change-me",
	"dev-only-session-secret",
	"yaji-dev-only",
	"yaji-dev-secret-change-me",
	"yaji-dev-secret",
	"yajiadmin",
	"minioadmin",
	"test-secret-key",
	"test-access-key",
	"0123456789abcdef0123456789abcdef",
}

// 明显未填写占位片段：所有模式都拒绝（dev 默认值不含这些下划线/连写形式）。
var placeholderSecretFragments = []string{
	"change_me", "changeme", "replace_me", "replaceme", "placeholder",
}

// public 模式额外拒绝的弱值片段：dev 占位值只允许出现在 intranet/本地开发。
var publicWeakSecretFragments = []string{
	"dev-only", "yaji-dev", "change-me", "replace-me", "example-secret",
}

// public 模式下的秘密强度下限。
const (
	publicSessionSecretMinLen  = 32
	publicSessionSecretMinDist = 10
)

// applyDatabaseTLS 把 YAJI_DB_SSLMODE / YAJI_DB_SSLROOTCERT 合并进 DatabaseURL：
//   - YAJI_DB_SSLMODE 非空时覆盖 URL 中的 sslmode；否则沿用 URL 值；
//   - YAJI_DB_SSLROOTCERT 非空时追加 sslrootcert，并校验文件存在且为普通文件；
//   - 只接受 libpq 认可的 sslmode；非法值启动失败。
func (c *Config) applyDatabaseTLS() error {
	mode := strings.ToLower(strings.TrimSpace(c.DatabaseSSLMode))
	ca := strings.TrimSpace(c.DatabaseSSLROOTCERT)
	u, err := url.Parse(c.DatabaseURL)
	if err != nil || u.Host == "" || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		// 交给 validateSecurity 给出统一的 URL 错误；这里不提前误报。
		return nil
	}
	q := u.Query()
	envMode := mode
	if mode == "" {
		mode = strings.ToLower(strings.TrimSpace(q.Get("sslmode")))
	} else {
		q.Set("sslmode", mode)
	}
	if err := validateSSLMode(mode); err != nil {
		return err
	}
	if ca != "" {
		st, statErr := os.Stat(ca)
		if statErr != nil || st.IsDir() {
			return fmt.Errorf("YAJI_DB_SSLROOTCERT 文件不可用（%s）：必须是可读 PEM 文件", ca)
		}
		q.Set("sslrootcert", ca)
	}
	if envMode != "" || ca != "" {
		u.RawQuery = q.Encode()
		c.DatabaseURL = u.String()
	}
	c.DatabaseSSLMode = mode
	if recorded := strings.TrimSpace(q.Get("sslrootcert")); recorded != "" {
		c.DatabaseSSLROOTCERT = recorded
	}
	return nil
}

// validateSSLMode 校验 libpq sslmode 取值（含空=驱动默认，仅内网允许）。
func validateSSLMode(mode string) error {
	switch mode {
	case "", "disable", "allow", "prefer", "require", "verify-ca", "verify-full":
		return nil
	default:
		return fmt.Errorf("YAJI_DB_SSLMODE 非法：%q（可选 disable|allow|prefer|require|verify-ca|verify-full）", mode)
	}
}

// validateSecurity 是 P4 启动安全基线：非 public 模式保持既有本地/测试兼容，
// public 模式要求 HTTPS 对外地址、Secure Cookie 与强秘密；明显占位值在所有模式拒绝。
func (c *Config) validateSecurity() error {
	switch c.PreviewHostMode {
	case "", "path", "host", "auto":
	default:
		return fmt.Errorf("YAJI_PREVIEW_HOST_MODE 必须是 path、host 或 auto，当前 %q", c.PreviewHostMode)
	}
	if c.PreviewHostMode == "host" && c.PreviewWildcardHost == "" {
		return fmt.Errorf("YAJI_PREVIEW_HOST_MODE=host 时必须配置 YAJI_PREVIEW_WILDCARD_HOST")
	}
	if c.PreviewWildcardHost != "" && (strings.ContainsAny(c.PreviewWildcardHost, "/:@ \t\r\n") || strings.Contains(c.PreviewWildcardHost, "*")) {
		return fmt.Errorf("YAJI_PREVIEW_WILDCARD_HOST 只能是通配域后缀（如 pv.example.com），不能包含 scheme、端口或 *")
	}
	for _, key := range c.rateLimitSettings() {
		if key.value < 0 {
			return fmt.Errorf("%s 不能为负数", key.name)
		}
		if key.value > 100000 {
			return fmt.Errorf("%s 过大（上限 100000）", key.name)
		}
	}

	// DB URL scheme 与可解析性（所有模式）。
	dbURL, err := url.Parse(c.DatabaseURL)
	if err != nil || dbURL.Host == "" || (dbURL.Scheme != "postgres" && dbURL.Scheme != "postgresql") {
		return fmt.Errorf("YAJI_DATABASE_URL 必须是 postgres:// 或 postgresql:// 形式的有效地址")
	}

	if !c.IsProductionLike() {
		// intranet/本地默认部署保留 dev 占位（docker compose stack 依赖）：
		// 默认只告警不阻断；CI/验收可显式 YAJI_STRICT_SECRETS=true 收紧。
		if weakFields := c.weakSecretFields(); len(weakFields) > 0 {
			if c.StrictSecrets {
				return fmt.Errorf("YAJI_STRICT_SECRETS=true 时禁止开发默认秘密：%s 仍是占位值", strings.Join(weakFields, "、"))
			}
			c.Warnings = append(c.Warnings, "检测到开发默认秘密（"+strings.Join(weakFields, "、")+"）：仅限本地/隔离验收，生产必须替换为强随机值")
		}
		return nil
	}

	// ---- public 模式 ----
	for _, v := range []struct{ name, value string }{
		{"YAJI_SESSION_SECRET", c.SessionSecret},
		{"YAJI_S3_SECRET_KEY", c.S3SecretKey},
		{"YAJI_S3_ACCESS_KEY", c.S3AccessKey},
	} {
		if fragment, ok := containsSecretPlaceholder(v.value); ok {
			return fmt.Errorf("%s 含未替换的占位片段 %q，请填写真实秘密", v.name, fragment)
		}
	}
	if c.AllowInsecurePublicHTTP {
		// 显式危险开关：允许 http/CookieSecure=false/sslmode=disable；秘密强度仍必须达标。
	} else {
		if c.CookieSecure != true {
			return fmt.Errorf("YAJI_MODE=public 时 YAJI_COOKIE_SECURE 必须为 true（仅隔离验收可设置 YAJI_ALLOW_INSECURE_PUBLIC_HTTP=true）")
		}
		switch c.DatabaseSSLMode {
		case "require", "verify-ca", "verify-full":
		default:
			return fmt.Errorf("YAJI_MODE=public 时数据库必须显式启用 TLS：YAJI_DB_SSLMODE 或 YAJI_DATABASE_URL 的 sslmode 必须为 require/verify-ca/verify-full（推荐 verify-full + YAJI_DB_SSLROOTCERT；当前 %q）；仅隔离验收可设置 YAJI_ALLOW_INSECURE_PUBLIC_HTTP=true", c.DatabaseSSLMode)
		}
		if (c.DatabaseSSLMode == "verify-ca" || c.DatabaseSSLMode == "verify-full") && c.DatabaseSSLROOTCERT == "" {
			dbURL, _ := url.Parse(c.DatabaseURL)
			if dbURL.Query().Get("sslrootcert") == "" {
				return fmt.Errorf("YAJI_MODE=public 且 sslmode=%s 时必须提供 YAJI_DB_SSLROOTCERT（或 YAJI_DATABASE_URL 中的 sslrootcert），避免使用不校验服务端证书的 TLS", c.DatabaseSSLMode)
			}
		}
	}
	publicOrigin, err := url.Parse(c.PublicOrigin)
	if err != nil || publicOrigin.Host == "" || (publicOrigin.Scheme != "http" && publicOrigin.Scheme != "https") ||
		publicOrigin.User != nil || publicOrigin.RawQuery != "" || publicOrigin.Fragment != "" {
		return fmt.Errorf("YAJI_MODE=public 时 YAJI_PUBLIC_ORIGIN 必须是有效的 http(s) origin")
	}
	if publicOrigin.Scheme != "https" && !c.AllowInsecurePublicHTTP {
		return fmt.Errorf("YAJI_MODE=public 时 YAJI_PUBLIC_ORIGIN 必须使用 https（仅隔离验收可设置 YAJI_ALLOW_INSECURE_PUBLIC_HTTP=true）")
	}
	if previewOrigin, err := url.Parse(c.PreviewBaseURL); err == nil && previewOrigin.Host != "" &&
		previewOrigin.Scheme == "http" && !c.AllowInsecurePublicHTTP {
		return fmt.Errorf("YAJI_MODE=public 时 YAJI_PREVIEW_BASE_URL 必须使用 https（仅隔离验收可设置 YAJI_ALLOW_INSECURE_PUBLIC_HTTP=true）")
	}
	if c.DevSeed {
		return fmt.Errorf("YAJI_MODE=public 时禁止 YAJI_DEV_SEED=true（开发样例只能用于本地）")
	}
	if reason, weak := weakPublicSecret(c.SessionSecret); weak {
		return fmt.Errorf("YAJI_MODE=public 时 YAJI_SESSION_SECRET 不安全：%s；请使用至少 %d 字符的高熵随机值（如 openssl rand -base64 48）",
			reason, publicSessionSecretMinLen)
	}
	if c.SessionSecret == c.S3SecretKey {
		return fmt.Errorf("YAJI_MODE=public 时 YAJI_SESSION_SECRET 不能与其他秘密（S3）相同")
	}
	for _, v := range []struct{ name, value string }{
		{"YAJI_S3_SECRET_KEY", c.S3SecretKey},
		{"YAJI_S3_ACCESS_KEY", c.S3AccessKey},
	} {
		for _, weak := range knownWeakSecrets {
			if strings.EqualFold(strings.TrimSpace(v.value), weak) {
				return fmt.Errorf("YAJI_MODE=public 时 %s 仍是已知弱默认值，请替换为真实凭据", v.name)
			}
		}
	}
	return nil
}

type rateLimitSetting struct {
	name  string
	value int
}

func (c *Config) rateLimitSettings() []rateLimitSetting {
	return []rateLimitSetting{
		{"YAJI_RATE_LIMIT_LOGIN_PER_MIN", c.RateLimitLoginPerMin},
		{"YAJI_RATE_LIMIT_UPLOAD_PER_MIN", c.RateLimitUploadPerMin},
		{"YAJI_RATE_LIMIT_MCP_PER_MIN", c.RateLimitMCPPerMin},
		{"YAJI_RATE_LIMIT_READ_PER_MIN", c.RateLimitReadPerMin},
		{"YAJI_RATE_LIMIT_OAUTH_PER_MIN", c.RateLimitOAuthPerMin},
	}
}

// weakSecretFields 返回仍使用已知 dev 弱默认值的字段名（不含秘密本身，可安全写日志）。
func (c *Config) weakSecretFields() []string {
	var out []string
	for _, v := range []struct{ name, value string }{
		{"YAJI_SESSION_SECRET", c.SessionSecret},
		{"YAJI_S3_SECRET_KEY", c.S3SecretKey},
		{"YAJI_S3_ACCESS_KEY", c.S3AccessKey},
	} {
		low := strings.ToLower(strings.TrimSpace(v.value))
		if low == "" {
			continue
		}
		for _, weak := range knownWeakSecrets {
			if low == weak || strings.HasPrefix(low, weak) {
				out = append(out, v.name)
				break
			}
		}
	}
	return out
}

// containsSecretPlaceholder 返回命中的占位片段（大小写不敏感）。
func containsSecretPlaceholder(v string) (string, bool) {
	low := strings.ToLower(strings.TrimSpace(v))
	if low == "" {
		return "", false
	}
	for _, fragment := range placeholderSecretFragments {
		if strings.Contains(low, fragment) {
			return fragment, true
		}
	}
	return "", false
}

// weakPublicSecret 判定 public 模式的会话秘密是否过弱；返回原因供启动错误提示（不打印秘密本身）。
func weakPublicSecret(secret string) (string, bool) {
	secret = strings.TrimSpace(secret)
	if len(secret) < publicSessionSecretMinLen {
		return "长度不足", true
	}
	lowSecret := strings.ToLower(secret)
	for _, weak := range knownWeakSecrets {
		if strings.EqualFold(secret, weak) || strings.HasPrefix(lowSecret, weak) {
			return "是已知弱默认值", true
		}
	}
	for _, fragment := range publicWeakSecretFragments {
		if strings.Contains(lowSecret, fragment) {
			return "含弱默认值片段 " + fragment, true
		}
	}
	distinct := map[rune]int{}
	for _, r := range secret {
		distinct[r]++
	}
	if len(distinct) < publicSessionSecretMinDist {
		return "字符多样性不足（熵过低）", true
	}
	// 单一字符占比超过 50% 视为低熵。
	maxCount := 0
	for _, n := range distinct {
		if n > maxCount {
			maxCount = n
		}
	}
	if maxCount*2 > len([]rune(secret)) {
		return "单一字符占比过高（熵过低）", true
	}
	// 常见顺序字符串（键盘行/字母表/数字串）不算高熵。
	sequences := []string{
		"0123456789", "abcdefghijklmnopqrstuvwxyz", "qwertyuiop", "asdfghjkl", "zxcvbnm",
	}
	for _, seq := range sequences {
		if strings.Contains(seq, strings.ToLower(secret)) {
			return "是常见顺序字符串", true
		}
	}
	return "", false
}

// loadDotEnv 从当前工作目录或上一级目录读取 .env。只补充未设置的环境变量。
func loadDotEnv() {
	candidates := []string{".env", filepath.Join("..", ".env")}
	for _, name := range candidates {
		f, err := os.Open(name)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			line = strings.TrimPrefix(line, "export ")
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			k = strings.TrimSpace(k)
			v = strings.TrimSpace(v)
			v = strings.Trim(v, `"'`)
			if k == "" {
				continue
			}
			if _, exists := os.LookupEnv(k); !exists {
				_ = os.Setenv(k, v)
			}
		}
		_ = f.Close()
		return
	}
}

// IsProductionLike 用于提示 demo 限制；首版没有单独生产模式。
// PreviewMode returns the effective origin mode. "auto" chooses host only when
// a wildcard host is configured; path remains the safe fallback.
func (c *Config) PreviewMode() string {
	mode := strings.ToLower(strings.TrimSpace(c.PreviewHostMode))
	if mode == "" {
		return "path"
	}
	if mode == "auto" {
		if c.PreviewWildcardHost != "" {
			return "host"
		}
		return "path"
	}
	return mode
}

// PreviewHostPort returns the optional port used by host-mode preview tickets.
// Production wildcard origins have no port; local/isolated stacks may expose one.
func (c *Config) PreviewHostPort() string {
	if u, err := url.Parse(c.PreviewBaseURL); err == nil && u.Port() != "" {
		return ":" + u.Port()
	}
	return ""
}

// PreviewOriginScheme follows the configured preview/public origin; public
// deployments are validated to use https, while local tests may use http.
func (c *Config) PreviewOriginScheme() string {
	for _, raw := range []string{c.PreviewBaseURL, c.PublicOrigin} {
		if u, err := url.Parse(raw); err == nil && u.Scheme == "https" {
			return "https"
		}
	}
	return "http"
}

func (c *Config) IsProductionLike() bool { return c.Mode == "public" }

// NewLogger 按配置构造进程日志器：text（开发默认）/ json（public 默认）。
//
// 安全基线：调用方只记录结构化字段（method/pattern/status/ms/requestId/operationId 等），
// 禁止把 Cookie、Authorization、Bearer、完整票据或带 query 的 URL 写入日志。
func (c *Config) NewLogger() *slog.Logger {
	format, level := "text", slog.LevelInfo
	if c != nil {
		if c.LogFormat != "" {
			format = c.LogFormat
		}
		switch c.LogLevel {
		case "debug":
			level = slog.LevelDebug
		case "warn":
			level = slog.LevelWarn
		case "error":
			level = slog.LevelError
		}
	}
	opts := &slog.HandlerOptions{Level: level}
	var handler slog.Handler
	if format == "json" {
		handler = slog.NewJSONHandler(os.Stderr, opts)
	} else {
		handler = slog.NewTextHandler(os.Stderr, opts)
	}
	return slog.New(handler)
}

// parseFrameAncestors 解析 CSP frame-ancestors 白名单。
// 允许用空格或逗号分隔；只接受 http(s) origin，拒绝路径、查询串、凭据和片段，
// 避免把配置值直接拼进 CSP 造成注入。空值回退到主站 origin。
func parseFrameAncestors(raw, publicOrigin string) ([]string, error) {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	if len(parts) == 0 {
		return defaultFrameAncestors(publicOrigin), nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		u, err := url.Parse(part)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
			u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
			return nil, fmt.Errorf("YAJI_PREVIEW_FRAME_ANCESTORS 包含无效 origin：%q（只接受 http(s)://host[:port]）", part)
		}
		origin := u.Scheme + "://" + u.Host
		if !seen[origin] {
			seen[origin] = true
			out = append(out, origin)
		}
	}
	return out, nil
}

// defaultFrameAncestors 默认只允许配置的主站 origin；当它是本机回环地址时，
// 同时允许 localhost 与 127.0.0.1 的同一端口，避免本地 Docker/开发时因
// 浏览器地址栏写法不同导致 iframe 被 CSP frame-ancestors 拒绝。
func defaultFrameAncestors(publicOrigin string) []string {
	base := strings.TrimRight(publicOrigin, "/")
	out := []string{base}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return out
	}
	var alias string
	switch strings.ToLower(u.Hostname()) {
	case "localhost":
		alias = "127.0.0.1"
	case "127.0.0.1":
		alias = "localhost"
	default:
		return out
	}
	host := alias
	if port := u.Port(); port != "" {
		host += ":" + port
	}
	origin := u.Scheme + "://" + host
	if origin != base {
		out = append(out, origin)
	}
	return out
}

func (c *Config) ConfigurePlatform() error {
	c.Writers = nil
	c.M5 = nil
	if err := c.configureSources(); err != nil {
		return err
	}
	var err error
	c.Writers, err = platform.LoadWriters(os.Getenv("YAJI_WRITERS_FILE"), c.PublicOrigin, c.Platform, c.Providers)
	if err == nil {
		c.M5, err = platform.LoadM5(os.Getenv("YAJI_M5_FILE"), c.PublicOrigin, c.Platform, c.Providers, c.Writers)
	}
	return err
}
func (c *Config) configureSources() error {
	get := os.Getenv
	c.Platform = nil
	if !c.CookieSecure || !platform.Origin(c.PublicOrigin) {
		return fmt.Errorf("身份服务要求 HTTPS origin 和 YAJI_COOKIE_SECURE=true")
	}
	var err error
	c.Providers, err = platform.LoadProviders(get("YAJI_PROVIDERS_FILE"), c.PublicOrigin)
	if err != nil {
		return err
	}
	c.LocalLogin = get("YAJI_LOCAL_LOGIN") == "true"
	c.Registration = get("YAJI_LOCAL_REGISTRATION") == "true"
	for _, k := range []string{"YAJI_LOCAL_LOGIN", "YAJI_LOCAL_REGISTRATION", "YAJI_OIAM_ENABLED", "YAJI_DIRECT_ENABLED", "YAJI_DELEGATION_ENABLED"} {
		if v := get(k); v != "" && v != "true" && v != "false" {
			return fmt.Errorf("%s 只能为 true 或 false", k)
		}
	}
	if c.Registration && !c.LocalLogin {
		return fmt.Errorf("注册要求启用本地登录")
	}
	if get("YAJI_DIRECT_ENABLED") != "true" {
		for _, p := range c.Providers {
			p.Readers = nil
		}
	} else if !c.DelegationEnabled() {
		return fmt.Errorf("直连委托需要至少一个受信客户端")
	}
	enabled := get("YAJI_OIAM_ENABLED")
	// Older deployments select oiam by providing its issuer.
	if enabled == "false" || enabled == "" && get("YAJI_OIAM_ISSUER") == "" {
		if enabled == "" && (get("YAJI_OIAM_INTERNAL_ORIGIN") != "" || get("YAJI_OIAM_SECRET_FILE") != "") {
			return fmt.Errorf("oiam 配置不完整")
		}
		if get("YAJI_DELEGATION_ENABLED") == "true" {
			return fmt.Errorf("集中委托要求启用 oiam")
		}
		if !c.LocalLogin && c.WebProviderCount() == 0 {
			return fmt.Errorf("请明确启用登录来源")
		}
		return nil
	}
	if c.Provider(get("YAJI_OIAM_ISSUER")) != nil {
		return fmt.Errorf("重复登记 issuer")
	}
	if get("YAJI_INTERNAL_ADDR") == "" {
		return fmt.Errorf("请设置 YAJI_COOKIE_SECURE=true 和独立 YAJI_INTERNAL_ADDR")
	}
	client, err := platform.New(c.PublicOrigin, get("YAJI_OIAM_ISSUER"), get("YAJI_OIAM_INTERNAL_ORIGIN"), get("YAJI_OIAM_SECRET_FILE"), get("YAJI_OIAM_PUBLIC_CA_FILE"), get("YAJI_INTERNAL_CA_FILE"), get("YAJI_INTERNAL_CERT_FILE"), get("YAJI_INTERNAL_KEY_FILE"))
	if err != nil {
		return err
	}
	switch get("YAJI_DELEGATION_ENABLED") {
	case "true":
		if err := client.EnableDelegation(get("YAJI_GATEWAY_JWKS_FILE")); err != nil {
			return err
		}
	case "", "false":
	default:
		return fmt.Errorf("YAJI_DELEGATION_ENABLED 只能为 true 或 false")
	}
	c.Platform = client
	return nil
}

// WebProviderCount excludes local login and delegation-only providers.
func (c *Config) WebProviderCount() int {
	count := 0
	if c.Platform != nil {
		count++
	}
	for _, p := range c.Providers {
		if p.WebEnabled() {
			count++
		}
	}
	return count
}

func (c *Config) Provider(issuer string) *platform.Provider {
	for _, p := range c.Providers {
		if p.Issuer == issuer {
			return p
		}
	}
	return nil
}
func (c *Config) Trusted(id string) *platform.Reader {
	for _, p := range c.Providers {
		if r := p.Readers[id]; r != nil {
			return r
		}
	}
	return nil
}
func (c *Config) DelegationEnabled() bool {
	if c.Platform.DelegationEnabled() {
		return true
	}
	for _, p := range c.Providers {
		if len(p.Readers) > 0 {
			return true
		}
	}
	return false
}

func (c *Config) M5Enabled() bool {
	for _, st := range c.M5 {
		for _, r := range st.Clients {
			if r.Enabled {
				return true
			}
		}
	}
	return false
}
