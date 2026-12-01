package config

import (
	"reflect"
	"testing"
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
