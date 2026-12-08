package artifacts

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"yaji/internal/model"
)

func makeZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeZipWithSymlink(t *testing.T, target string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	h := &zip.FileHeader{Name: "link"}
	h.SetMode(os.ModeSymlink | 0o777)
	w, err := zw.CreateHeader(h)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(target)); err != nil {
		t.Fatal(err)
	}
	_ = zw.Close()
	return buf.Bytes()
}

func TestDigestCanonical(t *testing.T) {
	files := []model.FileMeta{
		{Path: "b.txt", Size: 2, SHA256: "sha256:" + strings.Repeat("b", 64)},
		{Path: "a.txt", Size: 1, SHA256: "sha256:" + strings.Repeat("a", 64)},
	}
	got, err := Digest(files)
	if err != nil {
		t.Fatal(err)
	}
	canonical := `{"files":[{"path":"a.txt","sha256":"sha256:` + strings.Repeat("a", 64) + `","size":1},{"path":"b.txt","sha256":"sha256:` + strings.Repeat("b", 64) + `","size":2}]}`
	sum := sha256.Sum256([]byte(canonical))
	want := "sha256:" + hex.EncodeToString(sum[:])
	if got != want {
		t.Fatalf("digest mismatch:\n got %s\nwant %s", got, want)
	}
	// 输入顺序不影响结果。
	rev, _ := Digest([]model.FileMeta{files[1], files[0]})
	if rev != got {
		t.Fatalf("digest 对文件顺序不稳定")
	}
}

func TestBuildZipDeterministic(t *testing.T) {
	a, err := BuildZip([]SourceFile{{Path: "b.txt", Data: []byte("b")}, {Path: "a.txt", Data: []byte("a")}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := BuildZip([]SourceFile{{Path: "a.txt", Data: []byte("a")}, {Path: "b.txt", Data: []byte("b")}})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatalf("BuildZip 不确定")
	}
}

func TestZipSecurity(t *testing.T) {
	limits := DefaultLimits
	cases := []struct {
		name string
		zip  []byte
		code string
	}{
		{"路径穿越", makeZip(t, map[string][]byte{"../evil.txt": []byte("x")}), "unsafe_path"},
		{"绝对路径", makeZip(t, map[string][]byte{"/etc/passwd": []byte("x")}), "unsafe_path"},
		{"反斜杠", makeZip(t, map[string][]byte{`dir\evil.txt`: []byte("x")}), "unsafe_path"},
		{"未规范化", makeZip(t, map[string][]byte{"a//b.txt": []byte("x")}), "unsafe_path"},
		{"空 ZIP", makeZip(t, map[string][]byte{}), "empty_artifact"},
		{"符号链接", makeZipWithSymlink(t, "/etc/passwd"), "symlink"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Analyze(KindDoc, "", tc.zip, "", limits)
			if err == nil {
				t.Fatalf("期望失败")
			}
			fe, ok := err.(*FormatError)
			if !ok || fe.Code != tc.code {
				t.Fatalf("期望 %s，实际 %#v", tc.code, err)
			}
		})
	}
	// 重复路径（大小写不敏感）。zip 允许同名条目，用 create 后手工追加。
	dup := makeZip(t, map[string][]byte{"a.txt": []byte("1")})
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, n := range []string{"A.txt", "a.txt"} {
		w, _ := zw.Create(n)
		_, _ = w.Write([]byte("x"))
	}
	_ = zw.Close()
	dup = buf.Bytes()
	if _, err := Analyze(KindDoc, "", dup, "", limits); err == nil {
		t.Fatalf("重复路径应失败")
	}
	// 文件数与大小限制。
	lim := DefaultLimits
	lim.MaxFiles = 1
	if _, err := Analyze(KindDoc, "", makeZip(t, map[string][]byte{"a.txt": []byte("1"), "b.txt": []byte("2")}), "", lim); err == nil {
		t.Fatalf("超过文件数应失败")
	}
	lim = DefaultLimits
	lim.MaxFileBytes = 1
	if _, err := Analyze(KindDoc, "", makeZip(t, map[string][]byte{"a.txt": []byte("12")}), "", lim); err == nil {
		t.Fatalf("超过单文件大小应失败")
	}
}

func TestSkillValidation(t *testing.T) {
	good := makeZip(t, map[string][]byte{
		"SKILL.md":             []byte("---\nname: weekly-notes\ndescription: 生成周报\nlicense: MIT\n---\n\n# Weekly\n"),
		"references/format.md": []byte("# 格式\n"),
	})
	a, err := Analyze(KindSkill, "", good, "", DefaultLimits)
	if err != nil {
		t.Fatalf("合法 Skill 应通过: %v", err)
	}
	if a.PreviewEntry == nil || *a.PreviewEntry != "SKILL.md" {
		t.Fatalf("预览入口错误")
	}
	if !strings.Contains(string(a.ManifestJSON(t)), `"name":"weekly-notes"`) {
		t.Fatalf("manifest 缺少 skill name: %s", string(a.ManifestJSON(t)))
	}
	bad := makeZip(t, map[string][]byte{"SKILL.md": []byte("# no frontmatter\n")})
	if _, err := Analyze(KindSkill, "", bad, "", DefaultLimits); err == nil {
		t.Fatalf("缺少 frontmatter 应失败")
	}
	badName := makeZip(t, map[string][]byte{"SKILL.md": []byte("---\nname: Bad Name\ndescription: x\n---\n")})
	if _, err := Analyze(KindSkill, "", badName, "", DefaultLimits); err == nil {
		t.Fatalf("非法 name 应失败")
	}
	badDesc := makeZip(t, map[string][]byte{"SKILL.md": []byte("---\nname: ok-name\n---\n")})
	if _, err := Analyze(KindSkill, "", badDesc, "", DefaultLimits); err == nil {
		t.Fatalf("缺少 description 应失败")
	}
}

// ManifestJSON 便于断言。
func (a *Analysis) ManifestJSON(t *testing.T) []byte {
	t.Helper()
	b, err := json.Marshal(a.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSiteKinds(t *testing.T) {
	html := []byte(`<!doctype html><html><body><h1>hi</h1></body></html>`)
	a, err := Analyze(KindSite, "index.html", html, "", DefaultLimits)
	if err != nil {
		t.Fatalf("单 HTML 应通过: %v", err)
	}
	if a.PreviewEntry == nil || *a.PreviewEntry != "index.html" {
		t.Fatalf("预览入口错误")
	}
	external := []byte(`<!doctype html><html><head><script src="https://cdn.example.com/x.js"></script></head></html>`)
	if _, err := Analyze(KindSite, "index.html", external, "", DefaultLimits); err == nil {
		t.Fatalf("外部资源应拒绝")
	}
	spa := makeZip(t, map[string][]byte{
		"index.html":    []byte(`<html><link rel="stylesheet" href="./a.css"></html>`),
		"assets/a.css":  []byte("body{}"),
		"assets/app.js": []byte("console.log(1)"),
	})
	a, err = Analyze(KindSite, "", spa, "", DefaultLimits)
	if err != nil {
		t.Fatalf("SPA 应通过: %v", err)
	}
	if *a.PreviewEntry != "index.html" {
		t.Fatalf("SPA 入口错误: %v", *a.PreviewEntry)
	}
	noIndex := makeZip(t, map[string][]byte{"main.html": []byte("<html></html>"), "style.css": []byte("body{}")})
	if _, err := Analyze(KindSite, "", noIndex, "", DefaultLimits); err == nil {
		t.Fatalf("SPA 缺少 index.html 应失败")
	}
	// 显式 previewEntry 必须是包内路径。
	if _, err := Analyze(KindSite, "", spa, "missing.html", DefaultLimits); err == nil {
		t.Fatalf("不存在 previewEntry 应失败")
	}
}

func TestOtherKinds(t *testing.T) {
	doc := []byte("# 文档\n")
	a, err := Analyze(KindDoc, "README.md", doc, "", DefaultLimits)
	if err != nil || *a.PreviewEntry != "README.md" {
		t.Fatalf("doc 失败: %v", err)
	}
	prompt := []byte("请把输入改写为三段。\n")
	if _, err := Analyze(KindPrompt, "prompt.md", prompt, "", DefaultLimits); err != nil {
		t.Fatalf("prompt 失败: %v", err)
	}
	mcpDoc := []byte(`{"name":"io.yaji/demo","description":"demo","remotes":[{"type":"streamable-http","url":"http://127.0.0.1:1/mcp"}]}`)
	if _, err := Analyze(KindMCP, "server.json", mcpDoc, "", DefaultLimits); err != nil {
		t.Fatalf("mcp 失败: %v", err)
	}
	if _, err := Analyze(KindMCP, "server.json", []byte(`{"description":"x"}`), "", DefaultLimits); err == nil {
		t.Fatalf("MCP 缺少 name 应失败")
	}
	plugin := makeZip(t, map[string][]byte{".claude-plugin/plugin.json": []byte(`{"name":"demo","version":"0.1.0"}`)})
	if _, err := Analyze(KindPlugin, "", plugin, "", DefaultLimits); err != nil {
		t.Fatalf("plugin 失败: %v", err)
	}
	if _, err := Analyze(KindPlugin, "", makeZip(t, map[string][]byte{"README.md": []byte("x")}), "", DefaultLimits); err == nil {
		t.Fatalf("plugin 缺少 manifest 应失败")
	}
	if _, err := Analyze("unknown", "x", []byte("x"), "", DefaultLimits); err == nil {
		t.Fatalf("未知 kind 应失败")
	}
}

func TestPackageTooLarge(t *testing.T) {
	lim := DefaultLimits
	lim.MaxPackageBytes = 8
	zipBytes := makeZip(t, map[string][]byte{"a.txt": []byte("0123456789")})
	if _, err := Analyze(KindDoc, "", zipBytes, "", lim); err == nil {
		t.Fatalf("超过包大小应失败")
	}
}

func TestPackageContentType(t *testing.T) {
	cases := []struct{ filename, provided, want string }{
		{"index.html", "application/octet-stream", "text/html"},
		{"index.html", "", "text/html"},
		{"index.html", "text/html; charset=utf-8", "text/html; charset=utf-8"},
		{"bundle.zip", "application/octet-stream", "application/zip"},
		{"bundle.zip", "", "application/zip"},
		{"data.bin", "application/x-custom", "application/x-custom"},
		{"data.bin", "", "application/octet-stream"},
		{"data.bin", "not-a-media-type", "application/octet-stream"},
	}
	for _, tc := range cases {
		if got := PackageContentType(tc.filename, tc.provided); got != tc.want {
			t.Fatalf("PackageContentType(%q,%q)=%q，期望 %q", tc.filename, tc.provided, got, tc.want)
		}
	}
}

func TestRawOfficeFileStaysSingleOpaqueArtifact(t *testing.T) {
	office := makeZip(t, map[string][]byte{
		"[Content_Types].xml": []byte(`<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"></Types>`),
		"word/document.xml":   []byte(`<?xml version="1.0"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body/></w:document>`),
	})
	a, err := Analyze(KindDoc, "report.docx", office, "", DefaultLimits)
	if err != nil {
		t.Fatalf("raw docx 应按单文件接受: %v", err)
	}
	if len(a.Files) != 1 || a.Files[0].Path != "report.docx" || a.PreviewEntry == nil || *a.PreviewEntry != "report.docx" {
		t.Fatalf("Office 文件不应被当作 ZIP 解包: %+v", a.Files)
	}
	if !strings.Contains(a.Files[0].ContentType, "wordprocessingml") {
		t.Fatalf("Office MIME 错误: %s", a.Files[0].ContentType)
	}
	if _, err := Analyze(KindDoc, "bad.docx", []byte("PK\x03\x04broken"), "", DefaultLimits); err == nil {
		t.Fatal("损坏的 Office 容器应失败")
	}
	missingPart := makeZip(t, map[string][]byte{
		"[Content_Types].xml": []byte(`<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"></Types>`),
	})
	if _, err := Analyze(KindDoc, "missing.docx", missingPart, "", DefaultLimits); err == nil {
		t.Fatal("缺少 word/document.xml 的 Office 容器应失败")
	}
	withMacro := makeZip(t, map[string][]byte{
		"[Content_Types].xml": []byte(`<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"></Types>`),
		"word/document.xml":   []byte(`<?xml version="1.0"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body/></w:document>`),
		"word/vbaProject.bin": []byte("macro"),
	})
	if _, err := Analyze(KindDoc, "macro.docx", withMacro, "", DefaultLimits); err == nil {
		t.Fatal("带 VBA 宏的 Office 容器应失败")
	}
}
