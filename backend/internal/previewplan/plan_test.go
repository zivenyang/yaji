package previewplan

import (
	"strings"
	"testing"

	"yaji/internal/model"
)

func files(paths ...string) []model.FileMeta {
	out := make([]model.FileMeta, 0, len(paths))
	for _, p := range paths {
		out = append(out, model.FileMeta{Path: p})
	}
	return out
}

func TestAnalyzeBuiltWebSiteUsesEntryDirectoryAsRoot(t *testing.T) {
	plan := Analyze("site", files(
		"dist/index.html", "dist/assets/app-abc123.js", "dist/assets/app.css", "dist/assets/logo.svg",
		"dist/.env", "dist/assets/app.js.map", "dist/README.md", "root.txt",
	), ptr("dist/index.html"))
	if plan.Kind != "web" || plan.Viewer != "web" || plan.SiteRoot != "dist" || plan.Mode != "static" {
		t.Fatalf("构建站点计划错误：%+v", plan)
	}
	joined := strings.Join(plan.Exposed, ",")
	for _, want := range []string{"dist/index.html", "dist/assets/app-abc123.js", "dist/assets/app.css", "dist/assets/logo.svg"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("应由 siteRoot 暴露 %s：%v", want, plan.Exposed)
		}
	}
	for _, hidden := range []string{"dist/.env", "dist/assets/app.js.map", "dist/README.md"} {
		if strings.Contains(joined, hidden) {
			t.Fatalf("不应暴露 %s：%v", hidden, plan.Exposed)
		}
	}
	if plan.Files.Total != 8 || plan.Files.Exposed != 4 || plan.Files.Hidden != 4 {
		t.Fatalf("文件摘要错误：%+v", plan.Files)
	}
}

func TestAnalyzeDocumentAndOffice(t *testing.T) {
	doc := Analyze("doc", files("README.md", "docs/guide.md", "assets/cover.png", "notes.txt"), nil)
	if doc.Kind != "document" || doc.Viewer != "markdown" || doc.Entry != "README.md" || doc.SiteRoot != "" {
		t.Fatalf("文档计划错误：%+v", doc)
	}
	if len(doc.Documents) != 3 || len(doc.Office) != 0 {
		t.Fatalf("文档清单错误：%+v", doc.Documents)
	}
	office := Analyze("doc", files("report.docx", "sheet.xlsx", "README.md"), nil)
	if office.Viewer != "markdown" || len(office.Office) != 2 {
		t.Fatalf("Office 应作为派生清单挂在文档计划上：%+v", office)
	}
	if office.Office[0].ExpectedViewer != "pdf" || office.Office[1].Format != "xlsx" {
		t.Fatalf("Office 派生信息错误：%+v", office.Office)
	}
}

func TestAnalyzeMissingExplicitEntryIsUnsupported(t *testing.T) {
	plan := Analyze("site", files("index.html"), ptr("dist/index.html"))
	if plan.Kind != "unsupported" || len(plan.Warnings) == 0 || plan.Exposed != nil {
		t.Fatalf("缺失显式入口应 unsupported：%+v", plan)
	}
	if plan.Files.Hidden != 1 {
		t.Fatalf("unsupported 应隐藏全部文件：%+v", plan.Files)
	}
}

func TestAnalyzeSkipsUnsafeWebPathsAndUnsupportedContent(t *testing.T) {
	plan := Analyze("site", files("index.html", "secrets.env", ".git/config", "src/main.ts"), ptr("index.html"))
	if plan.Kind != "web" || plan.Viewer != "web" {
		t.Fatalf("入口 HTML 应识别为 web：%+v", plan)
	}
	joined := strings.Join(plan.Exposed, ",")
	if strings.Contains(joined, "secrets.env") || strings.Contains(joined, ".git/config") || strings.Contains(joined, "src/main.ts") {
		t.Fatalf("危险/源码路径不应暴露：%v", plan.Exposed)
	}
	bundle := Analyze("bundle", files("bin/tool"), nil)
	if bundle.Kind != "unsupported" {
		t.Fatalf("无预览入口的 bundle 应 unsupported：%+v", bundle)
	}
}

func ptr(s string) *string { return &s }
