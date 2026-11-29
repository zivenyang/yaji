// Package config 负责读取雅集后端的环境变量配置。
//
// 所有秘密只从环境变量或本地 .env 文件读取；.env 不提交到仓库。
// 本包不会把秘密写入日志或返回给 HTTP 客户端。
package config

import (
	"bufio"
	"fmt"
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
	GitAllowedHosts     []string
	GitAllowFile        bool
	GitAllowInsecure    bool
	GitCAFile           string
	PreviewEnabled      bool
	WebDist             string
	DevSeed             bool
	DevPassword         string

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

// Load 读取 .env（若存在）再读取进程环境变量。已存在的环境变量优先。
func Load() (*Config, error) {
	loadDotEnv()
	return fromGetter(os.Getenv)
}

func fromGetter(get func(string) string) (*Config, error) {
	cfg := &Config{
		Addr:                env(get, "YAJI_ADDR", "127.0.0.1:8088"),
		PreviewAddr:         env(get, "YAJI_PREVIEW_ADDR", "127.0.0.1:8089"),
		PreviewBaseURL:      env(get, "YAJI_PREVIEW_BASE_URL", "http://localhost:8089"),
		PublicOrigin:        env(get, "YAJI_PUBLIC_ORIGIN", "http://127.0.0.1:8088"),
		DatabaseURL:         strings.TrimSpace(get("YAJI_DATABASE_URL")),
		S3Endpoint:          env(get, "YAJI_S3_ENDPOINT", "http://127.0.0.1:59000"),
		S3AccessKey:         strings.TrimSpace(get("YAJI_S3_ACCESS_KEY")),
		S3SecretKey:         strings.TrimSpace(get("YAJI_S3_SECRET_KEY")),
		S3Bucket:            env(get, "YAJI_S3_BUCKET", "yaji"),
		S3Region:            env(get, "YAJI_S3_REGION", "us-east-1"),
		SessionSecret:       strings.TrimSpace(get("YAJI_SESSION_SECRET")),
		CookieSecure:        envBool(get, "YAJI_COOKIE_SECURE", false),
		InstanceID:          env(get, "YAJI_INSTANCE_ID", "yaji-local"),
		Mode:                env(get, "YAJI_MODE", "intranet"),
		RegistrationEnabled: envBool(get, "YAJI_REGISTRATION_ENABLED", true),
		GitAllowFile:        envBool(get, "YAJI_GIT_ALLOW_FILE", false),
		GitAllowInsecure:    envBool(get, "YAJI_GIT_ALLOW_INSECURE", false),
		GitCAFile:           strings.TrimSpace(get("YAJI_GIT_CA_FILE")),
		PreviewEnabled:      envBool(get, "YAJI_PREVIEW_ENABLED", true),
		WebDist:             strings.TrimSpace(get("YAJI_WEB_DIST")),
		DevSeed:             envBool(get, "YAJI_DEV_SEED", false),
		DevPassword:         strings.TrimSpace(get("YAJI_DEV_PASSWORD")),
		SessionTTL:          30 * 24 * time.Hour,
		TicketTTL:           10 * time.Minute,
		UploadTTL:           time.Hour,
		ApprovalTTL:         24 * time.Hour,
		GitTimeout:          90 * time.Second,
	}
	for _, h := range strings.Split(get("YAJI_GIT_ALLOWED_HOSTS"), ",") {
		h = strings.TrimSpace(strings.ToLower(h))
		if h != "" {
			cfg.GitAllowedHosts = append(cfg.GitAllowedHosts, h)
		}
	}
	cfg.PublicOrigin = strings.TrimRight(cfg.PublicOrigin, "/")
	cfg.PreviewBaseURL = strings.TrimRight(cfg.PreviewBaseURL, "/")

	if cfg.Mode != "intranet" && cfg.Mode != "public" {
		return nil, fmt.Errorf("YAJI_MODE 只能是 intranet 或 public，当前为 %q", cfg.Mode)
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
