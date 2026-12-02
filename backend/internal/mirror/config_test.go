package mirror

import (
	"strings"
	"testing"
	"time"
)

func envMap(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestLoadConfigDefaults(t *testing.T) {
	cfg, err := LoadConfig(envMap(map[string]string{
		"YAJI_MIRROR_ORIGIN": "https://yaji.example.com/registry-prefix/",
	}))
	if err != nil {
		t.Fatalf("读取配置失败: %v", err)
	}
	if cfg.Mode != ModeProxy {
		t.Fatalf("默认 mode = %q，期望 proxy", cfg.Mode)
	}
	if cfg.Addr != ":8089" {
		t.Fatalf("默认 addr = %q", cfg.Addr)
	}
	if cfg.CacheDir != defaultCacheDir {
		t.Fatalf("默认 cacheDir = %q", cfg.CacheDir)
	}
	if cfg.SyncInterval != 5*time.Minute || cfg.HTTPTimeout != 30*time.Second {
		t.Fatalf("默认定时配置 = %v/%v", cfg.SyncInterval, cfg.HTTPTimeout)
	}
	if cfg.MaxBytes != 100<<20 || cfg.StaleMax != 24*time.Hour {
		t.Fatalf("默认大小/上限 = %d/%v", cfg.MaxBytes, cfg.StaleMax)
	}
	if cfg.PackumentTTL != 30*time.Second || cfg.ManifestTTL != 60*time.Second ||
		cfg.DistTTL != 60*time.Second || cfg.FileTTL != 60*time.Second {
		t.Fatalf("默认 TTL = %+v", cfg)
	}
	if cfg.AdminToken != "" {
		t.Fatal("默认 admin token 应留空")
	}
}

func TestLoadConfigOverrides(t *testing.T) {
	cfg, err := LoadConfig(envMap(map[string]string{
		"YAJI_MIRROR_MODE":          "SYNC",
		"YAJI_MIRROR_ORIGIN":        "http://origin.intranet:8088",
		"YAJI_MIRROR_CACHE_DIR":     "/var/lib/yaji-mirror",
		"YAJI_MIRROR_ADDR":          "0.0.0.0:9999",
		"YAJI_MIRROR_ADMIN_TOKEN":   "  token-with-spaces  ",
		"YAJI_MIRROR_SYNC_INTERVAL": "90s",
		"YAJI_MIRROR_HTTP_TIMEOUT":  "45",
		"YAJI_MIRROR_MAX_BYTES":     "2MiB",
		"YAJI_MIRROR_STALE_MAX":     "48h",
	}))
	if err != nil {
		t.Fatalf("读取配置失败: %v", err)
	}
	if cfg.Mode != ModeSync {
		t.Fatalf("mode = %q，期望 sync", cfg.Mode)
	}
	if cfg.Origin != "http://origin.intranet:8088" {
		t.Fatalf("origin = %q", cfg.Origin)
	}
	if cfg.CacheDir != "/var/lib/yaji-mirror" || cfg.Addr != "0.0.0.0:9999" {
		t.Fatalf("cacheDir/addr = %q/%q", cfg.CacheDir, cfg.Addr)
	}
	if cfg.AdminToken != "  token-with-spaces  " {
		t.Fatalf("admin token 不应被裁剪：%q", cfg.AdminToken)
	}
	if cfg.SyncInterval != 90*time.Second || cfg.HTTPTimeout != 45*time.Second || cfg.StaleMax != 48*time.Hour {
		t.Fatalf("时长 = %v/%v/%v", cfg.SyncInterval, cfg.HTTPTimeout, cfg.StaleMax)
	}
	if cfg.MaxBytes != 2<<20 {
		t.Fatalf("maxBytes = %d，期望 %d", cfg.MaxBytes, 2<<20)
	}
}

func TestLoadConfigValidationErrors(t *testing.T) {
	cases := []struct {
		name   string
		values map[string]string
		want   string
	}{
		{
			name:   "缺少 origin",
			values: map[string]string{},
			want:   "YAJI_MIRROR_ORIGIN 必填",
		},
		{
			name:   "非法 mode",
			values: map[string]string{"YAJI_MIRROR_ORIGIN": "http://127.0.0.1:1", "YAJI_MIRROR_MODE": "cache"},
			want:   "必须是 proxy 或 sync",
		},
		{
			name:   "非 http scheme",
			values: map[string]string{"YAJI_MIRROR_ORIGIN": "ftp://127.0.0.1:1"},
			want:   "必须是 http 或 https",
		},
		{
			name:   "origin 含凭据",
			values: map[string]string{"YAJI_MIRROR_ORIGIN": "https://user:pass@origin.example.com"},
			want:   "不允许包含凭据",
		},
		{
			name:   "origin 含 query",
			values: map[string]string{"YAJI_MIRROR_ORIGIN": "https://origin.example.com/?a=1"},
			want:   "不允许包含 query",
		},
		{
			name:   "origin 含空白",
			values: map[string]string{"YAJI_MIRROR_ORIGIN": "https://origin example.com"},
			want:   "不能包含空白",
		},
		{
			name:   "非法时长",
			values: map[string]string{"YAJI_MIRROR_ORIGIN": "http://127.0.0.1:1", "YAJI_MIRROR_SYNC_INTERVAL": "fast"},
			want:   "不是合法时长",
		},
		{
			name:   "非正时长",
			values: map[string]string{"YAJI_MIRROR_ORIGIN": "http://127.0.0.1:1", "YAJI_MIRROR_STALE_MAX": "0s"},
			want:   "必须大于 0",
		},
		{
			name:   "非法大小",
			values: map[string]string{"YAJI_MIRROR_ORIGIN": "http://127.0.0.1:1", "YAJI_MIRROR_MAX_BYTES": "huge"},
			want:   "不合法",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadConfig(envMap(tc.values))
			if err == nil {
				t.Fatal("期望配置错误，实际成功")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("错误信息 = %q，期望包含 %q", err.Error(), tc.want)
			}
		})
	}
}

func TestNewServerRejectsInvalidConfig(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
	}{
		{name: "非法 mode", cfg: Config{Mode: Mode("cache"), Origin: "http://127.0.0.1:1", CacheDir: t.TempDir()}},
		{name: "缺少 origin", cfg: Config{Mode: ModeProxy, CacheDir: t.TempDir()}},
		{name: "非白名单 scheme", cfg: Config{Mode: ModeProxy, Origin: "file:///etc/passwd", CacheDir: t.TempDir()}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewServer(tc.cfg, nil); err == nil {
				t.Fatal("期望构造失败")
			}
		})
	}
}

func TestParseBytes(t *testing.T) {
	cases := map[string]int64{
		"1024":    1024,
		"1KiB":    1 << 10,
		"2MiB":    2 << 20,
		"3GiB":    3 << 30,
		"10MB":    10 * 1000 * 1000,
		"100 KiB": 100 << 10,
	}
	for input, want := range cases {
		got, err := parseBytes(input)
		if err != nil {
			t.Fatalf("parseBytes(%q) 失败: %v", input, err)
		}
		if got != want {
			t.Fatalf("parseBytes(%q) = %d，期望 %d", input, got, want)
		}
	}
	if _, err := parseBytes("-1"); err == nil {
		t.Fatal("负数应报错")
	}
}

func TestStatusWithoutSyncState(t *testing.T) {
	f := newFakeOrigin(t)
	srv, _ := newTestMirror(t, ModeProxy, f.URL(), nil)
	status := srv.Status()
	if status.LastSyncAt != nil || status.LastError != "" {
		t.Fatalf("proxy 初始状态 = %+v", status)
	}
	if !status.Healthy {
		t.Fatal("proxy 初始应健康")
	}
}
