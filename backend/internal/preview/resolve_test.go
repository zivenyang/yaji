package preview

import (
	"testing"

	"yaji/internal/model"
)

func previewFiles(paths ...string) []model.FileMeta {
	files := make([]model.FileMeta, 0, len(paths))
	for _, p := range paths {
		files = append(files, model.FileMeta{Path: p})
	}
	return files
}

func previewEntry(value string) *string { return &value }

func TestResolvePreviewPathRootAssetsUnderEntryDir(t *testing.T) {
	files := previewFiles("dist/index.html", "dist/assets/app.js", "dist/assets/app.css", "root.js")
	got, ok := resolvePreviewPath("", files, previewEntry("dist/index.html"), true)
	if !ok || got.Path != "dist/index.html" || got.Fallback {
		t.Fatalf("根路径应返回入口：%+v ok=%v", got, ok)
	}
	got, ok = resolvePreviewPath("assets/app.js", files, previewEntry("dist/index.html"), false)
	if !ok || got.Path != "dist/assets/app.js" || got.Fallback {
		t.Fatalf("根路径资产应映射到 siteRoot：%+v ok=%v", got, ok)
	}
	// A raw package path remains available as a fallback for old versions.
	got, ok = resolvePreviewPath("root.js", files, previewEntry("dist/index.html"), false)
	if !ok || got.Path != "root.js" {
		t.Fatalf("清单内原始路径应可读：%+v ok=%v", got, ok)
	}
}

func TestResolvePreviewPathDirectoryAndExtensionless(t *testing.T) {
	files := previewFiles("site/index.html", "site/about/index.html", "site/guide.html", "site/docs/readme.md")
	entry := previewEntry("site/index.html")
	got, ok := resolvePreviewPath("about/", files, entry, true)
	if !ok || got.Path != "site/about/index.html" {
		t.Fatalf("目录结尾应回退 index.html：%+v ok=%v", got, ok)
	}
	got, ok = resolvePreviewPath("about", files, entry, true)
	if !ok || got.Path != "site/about/index.html" {
		t.Fatalf("无扩展名应尝试 index.html：%+v ok=%v", got, ok)
	}
	got, ok = resolvePreviewPath("guide", files, entry, true)
	if !ok || got.Path != "site/guide.html" {
		t.Fatalf("无扩展名应尝试 .html：%+v ok=%v", got, ok)
	}
}

func TestResolvePreviewPathSPAFallbackOnlyForDocuments(t *testing.T) {
	files := previewFiles("dist/index.html", "dist/assets/app.js")
	entry := previewEntry("dist/index.html")
	got, ok := resolvePreviewPath("settings/profile", files, entry, true)
	if !ok || got.Path != "dist/index.html" || !got.Fallback {
		t.Fatalf("SPA 路由应回退入口：%+v ok=%v", got, ok)
	}
	if _, ok := resolvePreviewPath("settings/profile", files, entry, false); ok {
		t.Fatalf("非 HTML 请求不得回退入口")
	}
	if _, ok := resolvePreviewPath("assets/missing.js", files, entry, true); ok {
		t.Fatalf("带扩展名的缺失资产不得回退入口")
	}
}

func TestResolvePreviewPathNeverExposesUnknownFiles(t *testing.T) {
	files := previewFiles("index.html", "assets/app.js")
	for _, request := range []string{"../secret.txt", "assets/../../secret.txt", "assets/missing.js", "\\secret"} {
		if got, ok := resolvePreviewPath(request, files, previewEntry("index.html"), true); ok {
			t.Fatalf("越界/未知文件不应解析：request=%q got=%+v", request, got)
		}
	}
}

func TestResolvePreviewPathWithoutEntryRequiresExactOrIndex(t *testing.T) {
	files := previewFiles("docs/README.md", "docs/index.html")
	got, ok := resolvePreviewPath("docs/", files, nil, true)
	if !ok || got.Path != "docs/index.html" {
		t.Fatalf("无入口时目录仍应 index：%+v ok=%v", got, ok)
	}
	if _, ok := resolvePreviewPath("", files, nil, true); ok {
		t.Fatalf("无入口时根路径不应解析")
	}
}

func TestFilterPlanFilesKeepsOnlyWhitelist(t *testing.T) {
	files := previewFiles("dist/index.html", "dist/assets/app.js", "dist/secret.env")
	got := filterPlanFiles(files, []string{"dist/index.html", "dist/assets/app.js"})
	if len(got) != 2 || got[0].Path != "dist/index.html" || got[1].Path != "dist/assets/app.js" {
		t.Fatalf("计划白名单过滤错误：%+v", got)
	}
	if got := filterPlanFiles(files, nil); len(got) != 0 {
		t.Fatalf("空白名单不应暴露任何文件：%+v", got)
	}
}

func TestPreviewHostToken(t *testing.T) {
	for _, tc := range []struct {
		host, wildcard, want string
		ok                   bool
	}{
		{"AbC123.pv.example.com:8089", "pv.example.com", "abc123", true},
		{"abc.pv.example.com", "pv.example.com", "abc", true},
		{"abc.pv.example.com.", "pv.example.com", "abc", true},
		{"abc.pv.example.com.evil.test", "pv.example.com", "", false},
		{"pv.example.com", "pv.example.com", "", false},
		{"abc.def.pv.example.com", "pv.example.com", "", false},
		{"abc.pv.example.com", "", "", false},
	} {
		got, ok := previewHostToken(tc.host, tc.wildcard)
		if got != tc.want || ok != tc.ok {
			t.Fatalf("previewHostToken(%q,%q)=(%q,%v)，期望 (%q,%v)", tc.host, tc.wildcard, got, ok, tc.want, tc.ok)
		}
	}
}
