package config

import (
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseFrameAncestors(t *testing.T) {
	tests := []struct {
		name   string
		raw    string
		public string
		want   []string
	}{
		{"default loopback", "", "http://127.0.0.1:8088", []string{"http://127.0.0.1:8088", "http://localhost:8088"}},
		{"default non-loopback", "", "https://yaji.example.com", []string{"https://yaji.example.com"}},
		{"space and comma", "http://localhost:18080, http://127.0.0.1:18080 http://localhost:18080/", "http://localhost:18080", []string{"http://localhost:18080", "http://127.0.0.1:18080"}},
		{"https", "https://yaji.example.com", "https://yaji.example.com", []string{"https://yaji.example.com"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseFrameAncestors(tc.raw, tc.public)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestParseFrameAncestorsRejectsInjectionAndPaths(t *testing.T) {
	for _, raw := range []string{
		"http://localhost:8080; script-src *",
		"http://localhost:8080/path",
		"ftp://localhost:8080",
		"http://user:pass@localhost:8080",
		"http://localhost:8080?x=1",
	} {
		if _, err := parseFrameAncestors(raw, "http://127.0.0.1:8088"); err == nil {
			t.Errorf("expected %q to be rejected", raw)
		}
	}
}

// p1TestGetter 用固定键值模拟环境变量读取；用于验证 P1 配置默认值与非法值拒绝。
func p1TestGetter(overrides map[string]string) func(string) string {
	base := map[string]string{
		"YAJI_DATABASE_URL":   "postgres://yaji@127.0.0.1:5432/yaji",
		"YAJI_SESSION_SECRET": "0123456789abcdef0123456789abcdef",
		"YAJI_S3_ACCESS_KEY":  "test-access-key",
		"YAJI_S3_SECRET_KEY":  "test-secret-key",
	}
	for k, v := range overrides {
		base[k] = v
	}
	return func(key string) string { return base[key] }
}

func TestP1PublishConfigDefaults(t *testing.T) {
	cfg, err := fromGetter(p1TestGetter(nil))
	if err != nil {
		t.Fatalf("默认配置应可加载: %v", err)
	}
	if cfg.TakedownPublicStatus != "410" {
		t.Fatalf("YAJI_TAKEDOWN_PUBLIC_STATUS 默认=410，实际 %q", cfg.TakedownPublicStatus)
	}
	if cfg.PublishReview != "auto" {
		t.Fatalf("YAJI_PUBLISH_REVIEW 默认=auto，实际 %q", cfg.PublishReview)
	}
}

func TestP1PublishConfigOverrides(t *testing.T) {
	cfg, err := fromGetter(p1TestGetter(map[string]string{
		"YAJI_TAKEDOWN_PUBLIC_STATUS": "404",
		"YAJI_PUBLISH_REVIEW":         "manual",
	}))
	if err != nil {
		t.Fatalf("合法覆盖配置应可加载: %v", err)
	}
	if cfg.TakedownPublicStatus != "404" || cfg.PublishReview != "manual" {
		t.Fatalf("覆盖配置未生效: takedown=%q publishReview=%q", cfg.TakedownPublicStatus, cfg.PublishReview)
	}
}

func TestP1PublishConfigRejectsInvalid(t *testing.T) {
	for key, value := range map[string]string{
		"YAJI_TAKEDOWN_PUBLIC_STATUS": "403",
		"YAJI_PUBLISH_REVIEW":         "always",
	} {
		if _, err := fromGetter(p1TestGetter(map[string]string{key: value})); err == nil {
			t.Errorf("%s=%q 应被拒绝", key, value)
		}
	}
}

func TestP3AnalyticsConfigDefaults(t *testing.T) {
	cfg, err := fromGetter(p1TestGetter(nil))
	if err != nil {
		t.Fatalf("默认配置应可加载: %v", err)
	}
	if !cfg.AnalyticsEnabled || cfg.AnalyticsInterval < 10*time.Second ||
		cfg.AnalyticsLookbackDays != 7 || cfg.AnalyticsEventRetentionDays != 30 ||
		cfg.AnalyticsAggregateRetentionMonth != 24 || cfg.AnalyticsCleanupInterval < time.Minute {
		t.Fatalf("P3 统计默认配置错误: %+v", cfg)
	}
}

func TestP3AnalyticsConfigClamps(t *testing.T) {
	cfg, err := fromGetter(p1TestGetter(map[string]string{
		"YAJI_ANALYTICS_INTERVAL":                   "1s",
		"YAJI_ANALYTICS_CLEANUP_INTERVAL":           "1s",
		"YAJI_ANALYTICS_LOOKBACK_DAYS":              "99",
		"YAJI_ANALYTICS_EVENT_RETENTION_DAYS":       "0",
		"YAJI_ANALYTICS_AGGREGATE_RETENTION_MONTHS": "999",
	}))
	if err != nil {
		t.Fatalf("非法数值应按默认/边界裁剪而不是拒绝: %v", err)
	}
	if cfg.AnalyticsInterval != 10*time.Second || cfg.AnalyticsCleanupInterval != time.Minute {
		t.Fatalf("周期下限未生效: interval=%v cleanup=%v", cfg.AnalyticsInterval, cfg.AnalyticsCleanupInterval)
	}
	if cfg.AnalyticsLookbackDays != 30 || cfg.AnalyticsEventRetentionDays != 30 ||
		cfg.AnalyticsAggregateRetentionMonth != 120 {
		t.Fatalf("数值边界未生效: lookback=%d eventRetention=%d aggRetention=%d",
			cfg.AnalyticsLookbackDays, cfg.AnalyticsEventRetentionDays, cfg.AnalyticsAggregateRetentionMonth)
	}
}

func TestP3AnalyticsRejectsUnsafeRetention(t *testing.T) {
	if _, err := fromGetter(p1TestGetter(map[string]string{
		"YAJI_ANALYTICS_AGGREGATE_RETENTION_MONTHS": "1",
		"YAJI_ANALYTICS_EVENT_RETENTION_DAYS":       "60",
	})); err == nil {
		t.Fatal("raw 60d + 日聚合 1 个月必须拒绝")
	}
}

// publicTestGetter 构造合法 public 基线（强秘密 + HTTPS + Secure Cookie + DB TLS）。
func publicTestGetter(overrides map[string]string) func(string) string {
	base := map[string]string{
		"YAJI_MODE":             "public",
		"YAJI_PUBLIC_ORIGIN":    "https://yaji.example.com",
		"YAJI_PREVIEW_BASE_URL": "https://preview.example.com",
		"YAJI_COOKIE_SECURE":    "true",
		"YAJI_DATABASE_URL":     "postgres://yaji:strong-db-pass@db.example.com:5432/yaji?sslmode=require",
		"YAJI_SESSION_SECRET":   "Zx9_qL2mVb7Rt4Yp1Wc8Nf3Hk6Js0Da5Go2Eu8Ir",
		"YAJI_S3_ACCESS_KEY":    "AKIAEXAMPLEACCESS",
		"YAJI_S3_SECRET_KEY":    "rJ8+vQ2nXw5Lz9Kp4Tb7Yc1Md6Fh3Gs0Ua2Ee5Io",
	}
	for k, v := range overrides {
		base[k] = v
	}
	return func(key string) string { return base[key] }
}

func TestPublicModeAcceptsStrongBaseline(t *testing.T) {
	cfg, err := fromGetter(publicTestGetter(nil))
	if err != nil {
		t.Fatalf("合法 public 基线应可加载: %v", err)
	}
	if cfg.Mode != "public" || !cfg.CookieSecure {
		t.Fatalf("public 基线字段错误: mode=%q cookieSecure=%v", cfg.Mode, cfg.CookieSecure)
	}
}

// TestPublicModeRejectsWeakSecurity 是 P4 安全负控：弱默认值/不安全传输必须启动失败。
func TestPublicModeRejectsWeakSecurity(t *testing.T) {
	cases := []struct {
		name      string
		overrides map[string]string
	}{
		{"compose 弱 session secret", map[string]string{"YAJI_SESSION_SECRET": "dev-only-session-secret-change-me-32bytes"}},
		{"弱 s3 secret", map[string]string{"YAJI_S3_SECRET_KEY": "yaji-dev-secret-change-me"}},
		{"弱 s3 access key", map[string]string{"YAJI_S3_ACCESS_KEY": "yajiadmin"}},
		{"CookieSecure=false", map[string]string{"YAJI_COOKIE_SECURE": "false"}},
		{"http public origin", map[string]string{"YAJI_PUBLIC_ORIGIN": "http://yaji.example.com"}},
		{"http preview origin", map[string]string{"YAJI_PREVIEW_BASE_URL": "http://preview.example.com"}},
		{"DB sslmode=disable", map[string]string{"YAJI_DATABASE_URL": "postgres://yaji:pw@db:5432/yaji?sslmode=disable"}},
		{"dev seed 开启", map[string]string{"YAJI_DEV_SEED": "true"}},
		{"短 session secret", map[string]string{"YAJI_SESSION_SECRET": "short-secret"}},
		{"低熵 session secret", map[string]string{"YAJI_SESSION_SECRET": strings.Repeat("a", 48)}},
		{"CHANGE_ME 占位", map[string]string{"YAJI_SESSION_SECRET": "CHANGE_ME_SESSION_SECRET_AT_LEAST_32_CHARS"}},
		{"非法 DB scheme", map[string]string{"YAJI_DATABASE_URL": "mysql://u:p@db:3306/yaji"}},
		{"重复 session=s3 secret", map[string]string{"YAJI_SESSION_SECRET": "rJ8+vQ2nXw5Lz9Kp4Tb7Yc1Md6Fh3Gs0Ua2Ee5Io"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := fromGetter(publicTestGetter(tc.overrides)); err == nil {
				t.Fatalf("%s 必须启动失败", tc.name)
			}
		})
	}
}

// TestInsecurePublicSwitch 验证显式危险开关只放宽传输条件、不放宽秘密强度。
func TestInsecurePublicSwitch(t *testing.T) {
	if _, err := fromGetter(publicTestGetter(map[string]string{
		"YAJI_ALLOW_INSECURE_PUBLIC_HTTP": "true",
		"YAJI_PUBLIC_ORIGIN":              "http://127.0.0.1:8088",
		"YAJI_PREVIEW_BASE_URL":           "http://127.0.0.1:8089",
		"YAJI_COOKIE_SECURE":              "false",
		"YAJI_DATABASE_URL":               "postgres://yaji:pw@127.0.0.1:5432/yaji?sslmode=disable",
	})); err != nil {
		t.Fatalf("显式危险开关下隔离 public 栈应可加载: %v", err)
	}
	if _, err := fromGetter(publicTestGetter(map[string]string{
		"YAJI_ALLOW_INSECURE_PUBLIC_HTTP": "true",
		"YAJI_SESSION_SECRET":             "dev-only-session-secret-change-me-32bytes",
	})); err == nil {
		t.Fatal("危险开关不得放宽弱 session secret 拒绝")
	}
}

// TestIntranetKeepsDevDefaults 验证本地/测试配置（intranet + dev 占位）不被破坏。
func TestIntranetKeepsDevDefaults(t *testing.T) {
	if _, err := fromGetter(p1TestGetter(nil)); err != nil {
		t.Fatalf("intranet dev 默认值必须保持可加载: %v", err)
	}
	if _, err := fromGetter(p1TestGetter(map[string]string{
		"YAJI_MODE":             "intranet",
		"YAJI_SESSION_SECRET":   "dev-only-session-secret-change-me-32bytes",
		"YAJI_S3_ACCESS_KEY":    "yajiadmin",
		"YAJI_S3_SECRET_KEY":    "yaji-dev-secret-change-me",
		"YAJI_PUBLIC_ORIGIN":    "http://localhost:18080",
		"YAJI_PREVIEW_BASE_URL": "http://127.0.0.1:18081",
		"YAJI_COOKIE_SECURE":    "false",
	})); err != nil {
		t.Fatalf("docker compose dev 配置必须保持可加载: %v", err)
	}
}

func TestRateLimitConfigDefaultsAndOverrides(t *testing.T) {
	cfg, err := fromGetter(p1TestGetter(nil))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.RateLimitEnabled || cfg.RateLimitLoginPerMin != 60 || cfg.RateLimitReadPerMin != 6000 {
		t.Fatalf("限流默认值错误: enabled=%v login=%d read=%d", cfg.RateLimitEnabled, cfg.RateLimitLoginPerMin, cfg.RateLimitReadPerMin)
	}
	cfg, err = fromGetter(p1TestGetter(map[string]string{
		"YAJI_RATE_LIMIT_ENABLED":        "false",
		"YAJI_RATE_LIMIT_LOGIN_PER_MIN":  "5",
		"YAJI_RATE_LIMIT_MCP_PER_MIN":    "0",
		"YAJI_RATE_LIMIT_UPLOAD_PER_MIN": "7",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RateLimitEnabled || cfg.RateLimitLoginPerMin != 5 || cfg.RateLimitMCPPerMin != 0 || cfg.RateLimitUploadPerMin != 7 {
		t.Fatalf("限流覆盖值未生效: %+v", cfg)
	}
	if _, err := fromGetter(p1TestGetter(map[string]string{"YAJI_RATE_LIMIT_LOGIN_PER_MIN": "-1"})); err == nil {
		t.Fatal("负限流值应被拒绝")
	}
}

func TestLogFormatDefaults(t *testing.T) {
	intranet, err := fromGetter(p1TestGetter(nil))
	if err != nil {
		t.Fatal(err)
	}
	if intranet.LogFormat != "text" || intranet.LogLevel != "info" {
		t.Fatalf("intranet 日志默认值应为 text/info，实际 %q/%q", intranet.LogFormat, intranet.LogLevel)
	}
	public, err := fromGetter(publicTestGetter(nil))
	if err != nil {
		t.Fatal(err)
	}
	if public.LogFormat != "json" {
		t.Fatalf("public 日志默认值应为 json，实际 %q", public.LogFormat)
	}
	for _, tc := range []struct{ key, value string }{
		{"YAJI_LOG_FORMAT", "yaml"},
		{"YAJI_LOG_LEVEL", "verbose"},
	} {
		if _, err := fromGetter(p1TestGetter(map[string]string{tc.key: tc.value})); err == nil {
			t.Fatalf("%s=%q 应被拒绝", tc.key, tc.value)
		}
	}
	override, err := fromGetter(publicTestGetter(map[string]string{"YAJI_LOG_FORMAT": "text", "YAJI_LOG_LEVEL": "debug"}))
	if err != nil {
		t.Fatal(err)
	}
	if override.LogFormat != "text" || override.LogLevel != "debug" {
		t.Fatalf("日志覆盖值未生效: %q/%q", override.LogFormat, override.LogLevel)
	}
}

func TestNewLoggerProducesJSON(t *testing.T) {
	cfg, err := fromGetter(publicTestGetter(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.NewLogger() == nil {
		t.Fatal("NewLogger 不能返回 nil")
	}
	if (*Config)(nil).NewLogger() == nil {
		t.Fatal("nil Config 也应返回可用的 text 日志器")
	}
}

// TestIntranetDevSecretsWarnOnly 验证 compose 默认值在 intranet 下可启动但产生 warning；
// 显式 YAJI_STRICT_SECRETS=true 时收紧为启动失败（CI/验收可选用）。
func TestIntranetDevSecretsWarnOnly(t *testing.T) {
	dev := map[string]string{
		"YAJI_SESSION_SECRET": "dev-only-session-secret-change-me-32bytes",
		"YAJI_S3_ACCESS_KEY":  "yajiadmin",
		"YAJI_S3_SECRET_KEY":  "yaji-dev-secret-change-me",
	}
	cfg, err := fromGetter(p1TestGetter(dev))
	if err != nil {
		t.Fatalf("intranet + compose 默认秘密必须能启动: %v", err)
	}
	if len(cfg.Warnings) == 0 || !strings.Contains(strings.Join(cfg.Warnings, ","), "生产必须替换") {
		t.Fatalf("intranet dev 秘密应产生生产替换 warning，实际 %v", cfg.Warnings)
	}
	if _, err := fromGetter(p1TestGetter(map[string]string{
		"YAJI_STRICT_SECRETS": "true",
		"YAJI_S3_ACCESS_KEY":  "yajiadmin",
	})); err == nil {
		t.Fatal("YAJI_STRICT_SECRETS=true 时 dev 弱默认值应拒绝启动")
	}
}

func TestTrustedProxyClientIP(t *testing.T) {
	cfg, err := fromGetter(p1TestGetter(nil))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		remote string
		xff    string
		want   string
	}{
		{"公网直连忽略 XFF 伪造", "203.0.113.9:1234", "198.51.100.77", "203.0.113.9"},
		{"本机可信代理采信 XFF", "127.0.0.1:8088", "198.51.100.7", "198.51.100.7"},
		{"多级可信链取最左不可信", "172.17.0.2:5555", "198.51.100.7, 10.1.2.3", "198.51.100.7"},
		{"docker 私网代理", "192.168.1.10:5555", "2001:db8::7", "2001:db8::7"},
		{"IPv6 环回+方括号", "[::1]:8088", "[2001:db8::9]:4444", "2001:db8::9"},
		{"非法 XFF 回退直连", "10.0.0.5:1234", "not-an-ip", "10.0.0.5"},
		{"空 XFF 回退直连", "10.0.0.5:1234", "", "10.0.0.5"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cfg.ClientIP(tc.remote, tc.xff); got != tc.want {
				t.Fatalf("ClientIP(%q,%q)=%q，期望 %q", tc.remote, tc.xff, got, tc.want)
			}
		})
	}
	// 显式 none：不信任任何代理，XFF 一律忽略。
	strict, err := fromGetter(p1TestGetter(map[string]string{"YAJI_TRUSTED_PROXY_CIDRS": "none"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := strict.ClientIP("127.0.0.1:8088", "198.51.100.7"); got != "127.0.0.1" {
		t.Fatalf("none 模式必须忽略 XFF，实际 %q", got)
	}
	// 非法 CIDR 必须启动失败。
	if _, err := fromGetter(p1TestGetter(map[string]string{"YAJI_TRUSTED_PROXY_CIDRS": "10.0.0.0/33"})); err == nil {
		t.Fatal("非法 CIDR 应被拒绝")
	}
	// 单 IP 自动 /32。
	one, err := fromGetter(p1TestGetter(map[string]string{"YAJI_TRUSTED_PROXY_CIDRS": "10.9.8.7"}))
	if err != nil {
		t.Fatal(err)
	}
	if !one.IsTrustedProxy(net.ParseIP("10.9.8.7")) || one.IsTrustedProxy(net.ParseIP("10.9.8.8")) {
		t.Fatal("单 IP 可信代理应仅信任该地址")
	}
}

// TestPublicDatabaseTLS 是 P0-02 整改：public 模式必须能显式启用 TLS DB，
// 且只接受 require/verify-ca/verify-full；不允许驱动回退/明文。
func TestPublicDatabaseTLS(t *testing.T) {
	// 正向：URL 带 sslmode=require 即可启动。
	if cfg, err := fromGetter(publicTestGetter(nil)); err != nil || cfg.DatabaseSSLMode != "require" {
		t.Fatalf("public + sslmode=require 应可启动: mode=%q err=%v", cfg.DatabaseSSLMode, err)
	}
	// 正向：YAJI_DB_SSLMODE 覆盖 URL 中的 disable（发行模板形状）。
	cfg, err := fromGetter(publicTestGetter(map[string]string{
		"YAJI_DATABASE_URL": "postgres://yaji:strong@db.example.com:5432/yaji?sslmode=disable",
		"YAJI_DB_SSLMODE":   "require",
	}))
	if err != nil {
		t.Fatalf("YAJI_DB_SSLMODE=require 覆盖 disable 应可启动: %v", err)
	}
	if cfg.DatabaseSSLMode != "require" || !strings.Contains(cfg.DatabaseURL, "sslmode=require") {
		t.Fatalf("DB SSL 模式未生效: mode=%q url=%q", cfg.DatabaseSSLMode, cfg.DatabaseURL)
	}
	// 正向：verify-full + CA 文件。
	caFile := filepath.Join(t.TempDir(), "db-ca.pem")
	if err := os.WriteFile(caFile, []byte("-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = fromGetter(publicTestGetter(map[string]string{
		"YAJI_DATABASE_URL":   "postgres://yaji:strong@db.example.com:5432/yaji",
		"YAJI_DB_SSLMODE":     "verify-full",
		"YAJI_DB_SSLROOTCERT": caFile,
	}))
	if err != nil {
		t.Fatalf("verify-full + CA 应可启动: %v", err)
	}
	if cfg.DatabaseSSLMode != "verify-full" || !strings.Contains(cfg.DatabaseURL, "sslrootcert=") {
		t.Fatalf("verify-full/CA 未合并进 DSN: mode=%q url=%q", cfg.DatabaseSSLMode, cfg.DatabaseURL)
	}
	// 负向分项：缺省/可回退模式、verify 无 CA、CA 不存在、非法值。
	cases := []struct {
		name      string
		overrides map[string]string
	}{
		{"public 缺省 sslmode（驱动可回退）", map[string]string{"YAJI_DATABASE_URL": "postgres://yaji:strong@db.example.com:5432/yaji"}},
		{"public prefer", map[string]string{"YAJI_DB_SSLMODE": "prefer"}},
		{"public allow", map[string]string{"YAJI_DB_SSLMODE": "allow"}},
		{"verify-full 无 CA", map[string]string{"YAJI_DB_SSLMODE": "verify-full"}},
		{"verify-ca 无 CA", map[string]string{"YAJI_DB_SSLMODE": "verify-ca"}},
		{"CA 文件不存在", map[string]string{
			"YAJI_DB_SSLMODE": "verify-full", "YAJI_DB_SSLROOTCERT": filepath.Join(t.TempDir(), "missing.pem"),
		}},
		{"非法 sslmode", map[string]string{"YAJI_DB_SSLMODE": "tls-required"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := fromGetter(publicTestGetter(tc.overrides)); err == nil {
				t.Fatalf("%s 必须启动失败", tc.name)
			}
		})
	}
	// intranet 保持 sslmode=disable 可启动（本地 compose）。
	if _, err := fromGetter(p1TestGetter(map[string]string{
		"YAJI_DATABASE_URL": "postgres://yaji:pw@127.0.0.1:55432/yaji?sslmode=disable",
	})); err != nil {
		t.Fatalf("intranet sslmode=disable 必须保持可启动: %v", err)
	}
}

func TestRateLimitOAuthConfig(t *testing.T) {
	cfg, err := fromGetter(p1TestGetter(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RateLimitOAuthPerMin != 60 {
		t.Fatalf("OAuth 限流默认值应为 60，实际 %d", cfg.RateLimitOAuthPerMin)
	}
	if _, err := fromGetter(p1TestGetter(map[string]string{"YAJI_RATE_LIMIT_OAUTH_PER_MIN": "-1"})); err == nil {
		t.Fatal("负 OAuth 限流值应被拒绝")
	}
}

func TestPreviewHostModeDefaultsAndOverrides(t *testing.T) {
	cfg, err := fromGetter(p1TestGetter(nil))
	if err != nil {
		t.Fatalf("default: %v", err)
	}
	if cfg.PreviewMode() != "path" || cfg.PreviewOriginScheme() != "http" {
		t.Fatalf("默认应为 path/http：mode=%s scheme=%s", cfg.PreviewMode(), cfg.PreviewOriginScheme())
	}

	cfg, err = fromGetter(p1TestGetter(map[string]string{
		"YAJI_PREVIEW_HOST_MODE":     "host",
		"YAJI_PREVIEW_WILDCARD_HOST": "pv.example.com",
		"YAJI_PREVIEW_BASE_URL":      "https://preview.example.com",
	}))
	if err != nil {
		t.Fatalf("host: %v", err)
	}
	if cfg.PreviewMode() != "host" || cfg.PreviewOriginScheme() != "https" || cfg.PreviewWildcardHost != "pv.example.com" || cfg.PreviewHostPort() != "" {
		t.Fatalf("host 配置错误：%+v", cfg)
	}

	cfg, err = fromGetter(p1TestGetter(map[string]string{
		"YAJI_PREVIEW_HOST_MODE":     "auto",
		"YAJI_PREVIEW_WILDCARD_HOST": "pv.example.com.",
	}))
	if err != nil {
		t.Fatalf("auto with wildcard: %v", err)
	}
	if cfg.PreviewMode() != "host" || cfg.PreviewWildcardHost != "pv.example.com" {
		t.Fatalf("auto+wildcard 应选择 host 并规范化：%+v", cfg)
	}

	cfg, err = fromGetter(p1TestGetter(map[string]string{"YAJI_PREVIEW_HOST_MODE": "auto"}))
	if err != nil {
		t.Fatalf("auto without wildcard: %v", err)
	}
	if cfg.PreviewMode() != "path" {
		t.Fatalf("auto 未配置通配域应回退 path：%s", cfg.PreviewMode())
	}
}

func TestPreviewHostModeRejectsInvalidConfiguration(t *testing.T) {
	for _, override := range []map[string]string{
		{"YAJI_PREVIEW_HOST_MODE": "wildcard"},
		{"YAJI_PREVIEW_HOST_MODE": "host"},
		{"YAJI_PREVIEW_HOST_MODE": "host", "YAJI_PREVIEW_WILDCARD_HOST": "https://pv.example.com"},
		{"YAJI_PREVIEW_HOST_MODE": "host", "YAJI_PREVIEW_WILDCARD_HOST": "pv.example.com:8443"},
	} {
		if _, err := fromGetter(p1TestGetter(override)); err == nil {
			t.Errorf("非法预览 origin 配置应被拒绝：%v", override)
		}
	}
}
