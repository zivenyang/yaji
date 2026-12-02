package analytics

import "testing"

func TestClassifyReferrer(t *testing.T) {
	const origin = "https://yaji.example.com"
	tests := []struct {
		name    string
		referer string
		want    string
	}{
		{"空 Referer", "", "direct"},
		{"同源首页", origin + "/", "feed"},
		{"同源首页 q", origin + "/?q=agent", "search"},
		{"同源搜索", origin + "/search?q=x", "search"},
		{"同源用户页", origin + "/users/usr_1", "user"},
		{"同源作品页", origin + "/works/wk_1", "direct"},
		{"同源 Studio", origin + "/studio", "direct"},
		{"外站域名", "https://news.example.org/post/1?a=1", "external:news.example.org"},
		{"外站带端口", "https://News.Example.org:8443/post", "external:news.example.org"},
		{"外站非法域名", "https://bad host/path", "direct"},
		{"外站 IPv4 不落域名", "https://203.0.113.9/a", "direct"},
		{"外站 IPv6 不落域名", "https://[2001:db8::1]/a", "direct"},
		{"外站无 host", "not a url", "direct"},
		{"http 与 https 不同源", "http://yaji.example.com/", "external:yaji.example.com"},
		{"同源子路径", origin + "/users/usr_1/works", "user"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ClassifyReferrer(tt.referer, origin); got != tt.want {
				t.Fatalf("ClassifyReferrer(%q) = %q, want %q", tt.referer, got, tt.want)
			}
			if !IsValidReferrerSource(tt.want) {
				t.Fatalf("分类结果不满足来源表约束: %q", tt.want)
			}
		})
	}
}

func TestClassifyReferrerNeverLeaksPathOrQuery(t *testing.T) {
	got := ClassifyReferrer("https://external.example.com/a/b?token=secret#frag", "https://yaji.example.com")
	if got != "external:external.example.com" {
		t.Fatalf("外站来源只应保留域名，实际 %q", got)
	}
}

func TestReferrerSourceRejectsIPLiterals(t *testing.T) {
	for _, source := range []string{"external:203.0.113.9", "external:[2001:db8::1]", "external:2001:db8::1"} {
		if IsValidReferrerSource(source) {
			t.Fatalf("来源白名单不得接受 IP 字面量: %q", source)
		}
	}
	if !IsValidReferrerSource("external:news.example.org") {
		t.Fatal("合法外站域名应通过")
	}
}
