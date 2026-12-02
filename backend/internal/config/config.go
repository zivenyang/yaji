// Package config 负责读取雅集后端的环境变量配置。
//
// 所有秘密只从环境变量或本地 .env 文件读取；.env 不提交到仓库。
// 本包不会把秘密写入日志或返回给 HTTP 客户端。
package config

import (
	"bufio"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config 是进程级配置。字符串字段中可能包含秘密，禁止整体打印。
type Config struct {
	Addr           string
	PreviewAddr    string
	PreviewBaseURL string
	PublicOrigin   string
	// PreviewFrameAncestors 是允许嵌入预览 iframe 的主站 origin 列表。
	// 默认只允许 PublicOrigin；本地 Docker 可同时允许 localhost 与 127.0.0.1。
	PreviewFrameAncestors []string

	DatabaseURL string

	S3Endpoint  string
	S3AccessKey string
	S3SecretKey string
	S3Bucket    string
	S3Region    string

	SessionSecret string
	CookieSecure  bool

	InstanceID          string
	Mode                string
	RegistrationEnabled bool

	// TakedownPublicStatus 是下架作品在公开面返回的 HTTP 状态：410（默认，明确告知已下架）或 404（不泄露存在性）。
	TakedownPublicStatus string
	// PublishReview 是首次公开审核模式：auto（默认，直接公开）或 manual（生成 work.publish 审批）。
	PublishReview string

	// LDAP 仅在 YAJI_LDAP_ENABLED=true 时启用；未配置或暂时不可用不影响本地登录。
	LDAPEnabled       bool
	LDAPURL           string
	LDAPCAFile        string
	LDAPBindDN        string
	LDAPBindPassword  string
	LDAPBaseDN        string
	LDAPUserFilter    string
	LDAPUsernameAttr  string
	LDAPDisplayAttr   string
	LDAPEmailAttr     string
	LDAPStableIDAttr  string
	LDAPGroupBaseDN   string
	LDAPGroupFilter   string
	LDAPInstanceID    string
	LDAPAllowInsecure bool
	LDAPTimeout       time.Duration

	GitAllowedHosts  []string
	GitAllowFile     bool
	GitAllowInsecure bool
	GitCAFile        string
	PreviewEnabled   bool
	WebDist          string
	DevSeed          bool
	DevPassword      string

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
		PublicOrigin:                     env(get, "YAJI_PUBLIC_ORIGIN", "http://127.0.0.1:8088"),
		DatabaseURL:                      strings.TrimSpace(get("YAJI_DATABASE_URL")),
		S3Endpoint:                       env(get, "YAJI_S3_ENDPOINT", "http://127.0.0.1:59000"),
		S3AccessKey:                      strings.TrimSpace(get("YAJI_S3_ACCESS_KEY")),
		S3SecretKey:                      strings.TrimSpace(get("YAJI_S3_SECRET_KEY")),
		S3Bucket:                         env(get, "YAJI_S3_BUCKET", "yaji"),
		S3Region:                         env(get, "YAJI_S3_REGION", "us-east-1"),
		SessionSecret:                    strings.TrimSpace(get("YAJI_SESSION_SECRET")),
		CookieSecure:                     envBool(get, "YAJI_COOKIE_SECURE", false),
		InstanceID:                       env(get, "YAJI_INSTANCE_ID", "yaji-local"),
		Mode:                             env(get, "YAJI_MODE", "intranet"),
		RegistrationEnabled:              envBool(get, "YAJI_REGISTRATION_ENABLED", true),
		TakedownPublicStatus:             env(get, "YAJI_TAKEDOWN_PUBLIC_STATUS", "410"),
		PublishReview:                    env(get, "YAJI_PUBLISH_REVIEW", "auto"),
		LDAPEnabled:                      envBool(get, "YAJI_LDAP_ENABLED", false),
		LDAPURL:                          strings.TrimSpace(get("YAJI_LDAP_URL")),
		LDAPCAFile:                       strings.TrimSpace(get("YAJI_LDAP_CA_FILE")),
		LDAPBindDN:                       strings.TrimSpace(get("YAJI_LDAP_BIND_DN")),
		LDAPBindPassword:                 strings.TrimSpace(get("YAJI_LDAP_BIND_PASSWORD")),
		LDAPBaseDN:                       strings.TrimSpace(get("YAJI_LDAP_BASE_DN")),
		LDAPUserFilter:                   env(get, "YAJI_LDAP_USER_FILTER", "(uid={username})"),
		LDAPUsernameAttr:                 env(get, "YAJI_LDAP_USERNAME_ATTR", "uid"),
		LDAPDisplayAttr:                  env(get, "YAJI_LDAP_DISPLAY_NAME_ATTR", "cn"),
		LDAPEmailAttr:                    env(get, "YAJI_LDAP_EMAIL_ATTR", "mail"),
		LDAPStableIDAttr:                 env(get, "YAJI_LDAP_STABLE_ID_ATTR", "entryUUID"),
		LDAPGroupBaseDN:                  strings.TrimSpace(get("YAJI_LDAP_GROUP_BASE_DN")),
		LDAPGroupFilter:                  strings.TrimSpace(get("YAJI_LDAP_GROUP_FILTER")),
		LDAPInstanceID:                   strings.TrimSpace(get("YAJI_LDAP_INSTANCE_ID")),
		LDAPAllowInsecure:                envBool(get, "YAJI_LDAP_ALLOW_INSECURE", false),
		LDAPTimeout:                      time.Duration(envInt(get, "YAJI_LDAP_TIMEOUT_SECONDS", 10)) * time.Second,
		GitAllowFile:                     envBool(get, "YAJI_GIT_ALLOW_FILE", false),
		GitAllowInsecure:                 envBool(get, "YAJI_GIT_ALLOW_INSECURE", false),
		GitCAFile:                        strings.TrimSpace(get("YAJI_GIT_CA_FILE")),
		PreviewEnabled:                   envBool(get, "YAJI_PREVIEW_ENABLED", true),
		WebDist:                          strings.TrimSpace(get("YAJI_WEB_DIST")),
		DevSeed:                          envBool(get, "YAJI_DEV_SEED", false),
		DevPassword:                      strings.TrimSpace(get("YAJI_DEV_PASSWORD")),
		AnalyticsEnabled:                 envBool(get, "YAJI_ANALYTICS_ENABLED", true),
		AnalyticsInterval:                envDuration(get, "YAJI_ANALYTICS_INTERVAL", 5*time.Minute),
		AnalyticsLookbackDays:            envInt(get, "YAJI_ANALYTICS_LOOKBACK_DAYS", 7),
		AnalyticsEventRetentionDays:      envInt(get, "YAJI_ANALYTICS_EVENT_RETENTION_DAYS", 30),
		AnalyticsAggregateRetentionMonth: envInt(get, "YAJI_ANALYTICS_AGGREGATE_RETENTION_MONTHS", 24),
		AnalyticsCleanupInterval:         envDuration(get, "YAJI_ANALYTICS_CLEANUP_INTERVAL", 24*time.Hour),
		SessionTTL:                       30 * 24 * time.Hour,
		TicketTTL:                        10 * time.Minute,
		UploadTTL:                        time.Hour,
		ApprovalTTL:                      24 * time.Hour,
		GitTimeout:                       90 * time.Second,
	}
	for _, h := range strings.Split(get("YAJI_GIT_ALLOWED_HOSTS"), ",") {
		h = strings.TrimSpace(strings.ToLower(h))
		if h != "" {
			cfg.GitAllowedHosts = append(cfg.GitAllowedHosts, h)
		}
	}
	cfg.PublicOrigin = strings.TrimRight(cfg.PublicOrigin, "/")
	cfg.PreviewBaseURL = strings.TrimRight(cfg.PreviewBaseURL, "/")
	frameAncestors, err := parseFrameAncestors(strings.TrimSpace(get("YAJI_PREVIEW_FRAME_ANCESTORS")), cfg.PublicOrigin)
	if err != nil {
		return nil, err
	}
	cfg.PreviewFrameAncestors = frameAncestors

	if cfg.Mode != "intranet" && cfg.Mode != "public" {
		return nil, fmt.Errorf("YAJI_MODE 只能是 intranet 或 public，当前为 %q", cfg.Mode)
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
	if cfg.LDAPEnabled {
		u, err := url.Parse(cfg.LDAPURL)
		if err != nil || u.Host == "" {
			return nil, fmt.Errorf("YAJI_LDAP_ENABLED=true 时 YAJI_LDAP_URL 必须是有效地址")
		}
		if u.Scheme != "ldaps" && !(cfg.LDAPAllowInsecure && u.Scheme == "ldap") {
			return nil, fmt.Errorf("YAJI_LDAP_URL 必须是 ldaps://；仅测试可设置 YAJI_LDAP_ALLOW_INSECURE=true 使用 ldap://")
		}
		if cfg.LDAPBaseDN == "" {
			return nil, fmt.Errorf("YAJI_LDAP_ENABLED=true 时 YAJI_LDAP_BASE_DN 不能为空")
		}
		if (cfg.LDAPGroupBaseDN == "") != (cfg.LDAPGroupFilter == "") {
			return nil, fmt.Errorf("YAJI_LDAP_GROUP_BASE_DN 与 YAJI_LDAP_GROUP_FILTER 必须同时配置或同时留空")
		}
		if cfg.LDAPTimeout <= 0 {
			cfg.LDAPTimeout = 10 * time.Second
		}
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
	if cfg.DevPassword == "" {
		// 仅开发 seed 使用；生产不要显式调用 seed。
		cfg.DevPassword = "yaji-dev-only"
	}
	return cfg, nil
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
func (c *Config) IsProductionLike() bool { return c.Mode == "public" }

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
