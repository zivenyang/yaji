package typedetect_test

import (
	"testing"

	"yaji/internal/typedetect"
)

func files(paths ...string) []typedetect.FileEntry {
	out := make([]typedetect.FileEntry, 0, len(paths))
	for _, p := range paths {
		out = append(out, typedetect.FileEntry{Path: p, Size: 100})
	}
	return out
}

func TestDetectNativeMarkers(t *testing.T) {
	tests := []struct {
		name      string
		files     []typedetect.FileEntry
		wantKind  string
		wantConf  string
		wantEntry string
	}{
		{
			name:      "SKILL.md 根目录",
			files:     files("SKILL.md", "README.md", "scripts/run.sh"),
			wantKind:  typedetect.KindSkill,
			wantConf:  typedetect.ConfidenceHigh,
			wantEntry: "SKILL.md",
		},
		{
			name:      "SKILL.md 子目录",
			files:     files("skills/weekly/SKILL.md", "README.md"),
			wantKind:  typedetect.KindSkill,
			wantConf:  typedetect.ConfidenceMedium,
			wantEntry: "skills/weekly/SKILL.md",
		},
		{
			name:      "MCP server.json",
			files:     files("server.json", "README.md"),
			wantKind:  typedetect.KindMCP,
			wantConf:  typedetect.ConfidenceHigh,
			wantEntry: "server.json",
		},
		{
			name:      "MCP .mcp.json",
			files:     files(".mcp.json"),
			wantKind:  typedetect.KindMCP,
			wantConf:  typedetect.ConfidenceHigh,
			wantEntry: ".mcp.json",
		},
		{
			name:      "插件清单",
			files:     files(".claude-plugin/plugin.json", "commands/run.md"),
			wantKind:  typedetect.KindPlugin,
			wantConf:  typedetect.ConfidenceMedium,
			wantEntry: ".claude-plugin/plugin.json",
		},
		{
			name:      "根 index.html 网页",
			files:     files("index.html", "style.css", "img/logo.png"),
			wantKind:  typedetect.KindSite,
			wantConf:  typedetect.ConfidenceHigh,
			wantEntry: "index.html",
		},
		{
			name:      "包裹目录视为包根",
			files:     files("repo/SKILL.md", "repo/scripts/run.sh"),
			wantKind:  typedetect.KindSkill,
			wantConf:  typedetect.ConfidenceHigh,
			wantEntry: "repo/SKILL.md",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := typedetect.Detect(tt.files, typedetect.Manifest{})
			if d.Kind != tt.wantKind {
				t.Fatalf("Kind = %q, want %q（reason=%s）", d.Kind, tt.wantKind, d.Reason)
			}
			if d.KindSource != typedetect.KindSourceAuto {
				t.Fatalf("KindSource = %q, want auto", d.KindSource)
			}
			if d.KindConfidence != tt.wantConf {
				t.Fatalf("KindConfidence = %q, want %q", d.KindConfidence, tt.wantConf)
			}
			if d.Entry != tt.wantEntry {
				t.Fatalf("Entry = %q, want %q", d.Entry, tt.wantEntry)
			}
			if d.Ambiguous {
				t.Fatalf("不应歧义")
			}
			if d.KindStatus != typedetect.KindStatusResolved {
				t.Fatalf("KindStatus = %q", d.KindStatus)
			}
			if d.Reason == "" {
				t.Fatalf("Reason 不应为空")
			}
		})
	}
}

func TestDetectStructure(t *testing.T) {
	tests := []struct {
		name          string
		files         []typedetect.FileEntry
		wantKind      string
		wantSubtype   string
		wantConf      string
		wantEntry     string
		wantAmbiguous bool
	}{
		{
			name:        "单 Markdown 文档",
			files:       files("reports/city.md"),
			wantKind:    typedetect.KindDoc,
			wantSubtype: typedetect.DocSubtypeSingle,
			wantConf:    typedetect.ConfidenceHigh,
			wantEntry:   "reports/city.md",
		},
		{
			name:        "单 PDF 文档",
			files:       files("report.pdf"),
			wantKind:    typedetect.KindDoc,
			wantSubtype: typedetect.DocSubtypeSingle,
			wantEntry:   "report.pdf",
		},
		{
			name:        "多文档无主文件（允许）",
			files:       files("a.md", "b.md", "c.pdf"),
			wantKind:    typedetect.KindDoc,
			wantSubtype: typedetect.DocSubtypeCollection,
			wantConf:    typedetect.ConfidenceHigh,
			wantEntry:   "",
		},
		{
			name:        "多文档有 README",
			files:       files("guide/intro.md", "README.md", "cover.png"),
			wantKind:    typedetect.KindDoc,
			wantSubtype: typedetect.DocSubtypeCollection,
			wantEntry:   "README.md",
		},
		{
			name:        "文档 + 图片附件仍是单篇",
			files:       files("README.md", "diagram.png", "photo.jpg"),
			wantKind:    typedetect.KindDoc,
			wantSubtype: typedetect.DocSubtypeSingle,
			wantEntry:   "README.md",
		},
		{
			name:      "提示词扩展名",
			files:     files("weekly.prompt"),
			wantKind:  typedetect.KindPrompt,
			wantConf:  typedetect.ConfidenceHigh,
			wantEntry: "weekly.prompt",
		},
		{
			name:      "提示词文件名",
			files:     files("weekly-prompt.md"),
			wantKind:  typedetect.KindPrompt,
			wantConf:  typedetect.ConfidenceMedium,
			wantEntry: "weekly-prompt.md",
		},
		{
			name:      "纯二进制混合包",
			files:     files("app.bin", "data.db", "assets/logo.psd"),
			wantKind:  typedetect.KindBundle,
			wantConf:  typedetect.ConfidenceLow,
			wantEntry: "",
		},
		{
			name:     "空包兜底",
			files:    nil,
			wantKind: typedetect.KindBundle,
			wantConf: typedetect.ConfidenceLow,
		},
		{
			name:      "纯图片兜底为文件包",
			files:     files("photos/a.jpg", "photos/b.jpg"),
			wantKind:  typedetect.KindBundle,
			wantEntry: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := typedetect.Detect(tt.files, typedetect.Manifest{})
			if d.Kind != tt.wantKind {
				t.Fatalf("Kind = %q, want %q（reason=%s）", d.Kind, tt.wantKind, d.Reason)
			}
			if tt.wantSubtype != "" && d.DocSubtype != tt.wantSubtype {
				t.Fatalf("DocSubtype = %q, want %q", d.DocSubtype, tt.wantSubtype)
			}
			if tt.wantConf != "" && d.KindConfidence != tt.wantConf {
				t.Fatalf("KindConfidence = %q, want %q", d.KindConfidence, tt.wantConf)
			}
			if d.Entry != tt.wantEntry {
				t.Fatalf("Entry = %q, want %q", d.Entry, tt.wantEntry)
			}
			if d.Ambiguous != tt.wantAmbiguous {
				t.Fatalf("Ambiguous = %v, want %v", d.Ambiguous, tt.wantAmbiguous)
			}
		})
	}
}

func TestDetectAmbiguity(t *testing.T) {
	tests := []struct {
		name           string
		files          []typedetect.FileEntry
		wantCandidates int
		wantKinds      []string
	}{
		{
			name:           "多个 SKILL.md",
			files:          files("a/SKILL.md", "b/SKILL.md"),
			wantCandidates: 2,
			wantKinds:      []string{typedetect.KindSkill},
		},
		{
			name:           "Skill 与插件冲突",
			files:          files("SKILL.md", "plugin.json"),
			wantCandidates: 2,
			wantKinds:      []string{typedetect.KindSkill, typedetect.KindPlugin},
		},
		{
			name:           "网页与 MCP 冲突",
			files:          files("index.html", "server.json"),
			wantCandidates: 2,
			wantKinds:      []string{typedetect.KindSite, typedetect.KindMCP},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := typedetect.Detect(tt.files, typedetect.Manifest{})
			if !d.Ambiguous {
				t.Fatalf("应返回歧义结构，got %+v", d)
			}
			if d.Kind != "" {
				t.Fatalf("歧义时 Kind 应为空，got %q", d.Kind)
			}
			if len(d.Candidates) != tt.wantCandidates {
				t.Fatalf("Candidates = %d, want %d", len(d.Candidates), tt.wantCandidates)
			}
			if d.Question == "" {
				t.Fatalf("歧义应返回最小问题")
			}
			if d.KindStatus != typedetect.KindStatusPending {
				t.Fatalf("KindStatus = %q, want pending", d.KindStatus)
			}
			for _, wantKind := range tt.wantKinds {
				found := false
				for _, c := range d.Candidates {
					if c.Kind == wantKind {
						found = true
					}
				}
				if !found {
					t.Fatalf("候选缺少类型 %q：%+v", wantKind, d.Candidates)
				}
			}
			if len(d.Conflicts) == 0 || d.Conflicts[0].Code != typedetect.ConflictMultipleNativeMarkers {
				t.Fatalf("应记录 multiple_native_markers 冲突：%+v", d.Conflicts)
			}
		})
	}
}

func TestDetectManifest(t *testing.T) {
	t.Run("清单声明优先", func(t *testing.T) {
		d := typedetect.Detect(files("SKILL.md"), typedetect.Manifest{Present: true, Kind: typedetect.KindDoc})
		if d.Kind != typedetect.KindDoc || d.KindSource != typedetect.KindSourceManifest {
			t.Fatalf("清单声明应优先：%+v", d)
		}
		if d.Entry != "SKILL.md" {
			t.Fatalf("SKILL.md 作为可读文档可作 doc 主文件，Entry = %q", d.Entry)
		}
		if len(d.Conflicts) == 0 || d.Conflicts[0].Code != typedetect.ConflictNativeMarkerConflict {
			t.Fatalf("应记录清单与文件冲突：%+v", d.Conflicts)
		}
		if d.KindConfidence != typedetect.ConfidenceMedium {
			t.Fatalf("有冲突时置信度应为 medium，got %q", d.KindConfidence)
		}
	})

	t.Run("清单 docSubtype", func(t *testing.T) {
		d := typedetect.Detect(files("a.md", "b.md"), typedetect.Manifest{
			Present: true, Kind: typedetect.KindDoc, DocSubtype: typedetect.DocSubtypeSingle,
		})
		if d.DocSubtype != typedetect.DocSubtypeSingle {
			t.Fatalf("应保留清单 docSubtype，got %q", d.DocSubtype)
		}
	})

	t.Run("清单 doc 推断 docSubtype", func(t *testing.T) {
		d := typedetect.Detect(files("a.md", "b.md", "c.md"), typedetect.Manifest{Present: true, Kind: typedetect.KindDoc})
		if d.DocSubtype != typedetect.DocSubtypeCollection {
			t.Fatalf("3 个文档应推断 collection，got %q", d.DocSubtype)
		}
		if d.Entry != "" {
			t.Fatalf("无主文档时 Entry 应为空")
		}
	})

	t.Run("非 doc 带 docSubtype 冲突", func(t *testing.T) {
		d := typedetect.Detect(files("index.html"), typedetect.Manifest{
			Present: true, Kind: typedetect.KindSite, DocSubtype: typedetect.DocSubtypeSingle,
		})
		found := false
		for _, c := range d.Conflicts {
			if c.Code == typedetect.ConflictDocSubtypeNotAllowed {
				found = true
			}
		}
		if !found {
			t.Fatalf("应记录 doc_subtype_not_allowed：%+v", d.Conflicts)
		}
	})

	t.Run("清单 kind 非法", func(t *testing.T) {
		d := typedetect.Detect(files("a.md"), typedetect.Manifest{Present: true, Kind: "video"})
		if d.Kind != "" || d.KindConfidence != typedetect.ConfidenceLow {
			t.Fatalf("非法 kind 不应采用：%+v", d)
		}
		if len(d.Conflicts) == 0 || d.Conflicts[0].Code != typedetect.ConflictInvalidManifestKind {
			t.Fatalf("应记录 invalid_manifest_kind：%+v", d.Conflicts)
		}
	})

	t.Run("清单缺少 kind", func(t *testing.T) {
		d := typedetect.Detect(files("a.md"), typedetect.Manifest{Present: true})
		if d.Kind != typedetect.KindDoc {
			t.Fatalf("缺少 kind 时按文件识别，got %q", d.Kind)
		}
		found := false
		for _, c := range d.Conflicts {
			if c.Code == typedetect.ConflictManifestKindMissing {
				found = true
			}
		}
		if !found {
			t.Fatalf("应记录 manifest_kind_missing：%+v", d.Conflicts)
		}
	})
}

func TestDetectWithUser(t *testing.T) {
	t.Run("用户指定优先", func(t *testing.T) {
		d := typedetect.DetectWithUser(typedetect.KindPrompt, files("README.md"), typedetect.Manifest{})
		if d.Kind != typedetect.KindPrompt || d.KindSource != typedetect.KindSourceUser {
			t.Fatalf("用户指定应优先：%+v", d)
		}
		if d.KindConfidence != typedetect.ConfidenceHigh {
			t.Fatalf("用户指定置信度应为 high")
		}
		found := false
		for _, c := range d.Conflicts {
			if c.Code == typedetect.ConflictUserKindMismatch {
				found = true
			}
		}
		if !found {
			t.Fatalf("应记录与自动识别不一致：%+v", d.Conflicts)
		}
	})

	t.Run("用户指定 doc 子形态", func(t *testing.T) {
		d := typedetect.DetectWithUser(typedetect.KindDoc, files("a.md", "b.md"), typedetect.Manifest{})
		if d.DocSubtype != typedetect.DocSubtypeCollection {
			t.Fatalf("DocSubtype = %q, want collection", d.DocSubtype)
		}
	})

	t.Run("用户指定非法类型", func(t *testing.T) {
		d := typedetect.DetectWithUser("video", files("a.md"), typedetect.Manifest{})
		if d.Kind != "" || d.KindConfidence != typedetect.ConfidenceLow {
			t.Fatalf("非法用户类型不应采用：%+v", d)
		}
		if len(d.Conflicts) == 0 || d.Conflicts[0].Code != typedetect.ConflictInvalidUserKind {
			t.Fatalf("应记录 invalid_user_kind")
		}
	})
}

func TestKindsHelpers(t *testing.T) {
	for _, kind := range typedetect.ValidKinds() {
		if !typedetect.IsValidKind(kind) {
			t.Fatalf("%q 应为合法类型", kind)
		}
	}
	if typedetect.IsValidKind("video") || typedetect.IsValidKind("") {
		t.Fatalf("未知类型应非法")
	}
	if !typedetect.IsValidDocSubtype(typedetect.DocSubtypeSingle) ||
		!typedetect.IsValidDocSubtype(typedetect.DocSubtypeCollection) ||
		typedetect.IsValidDocSubtype("multi") {
		t.Fatalf("IsValidDocSubtype 判断错误")
	}
}

func TestPreviewKind(t *testing.T) {
	tests := []struct {
		kind    string
		subtype string
		want    string
	}{
		{typedetect.KindSite, "", typedetect.PreviewWeb},
		{typedetect.KindDoc, typedetect.DocSubtypeSingle, typedetect.PreviewDocument},
		{typedetect.KindDoc, typedetect.DocSubtypeCollection, typedetect.PreviewCollection},
		{typedetect.KindBundle, "", typedetect.PreviewFile},
		{typedetect.KindSkill, "", typedetect.PreviewDocument},
		{typedetect.KindPrompt, "", typedetect.PreviewDocument},
	}
	for _, tt := range tests {
		if got := typedetect.PreviewKind(tt.kind, tt.subtype); got != tt.want {
			t.Fatalf("PreviewKind(%q,%q) = %q, want %q", tt.kind, tt.subtype, got, tt.want)
		}
	}
}

func TestInferDocSubtype(t *testing.T) {
	tests := []struct {
		name  string
		files []typedetect.FileEntry
		want  string
	}{
		{"无文件", nil, typedetect.DocSubtypeCollection},
		{"单文档", files("a.md"), typedetect.DocSubtypeSingle},
		{"多文档", files("a.md", "b.md"), typedetect.DocSubtypeCollection},
		{"文档加图片", files("a.md", "img.png"), typedetect.DocSubtypeSingle},
		{"单图片", files("img.png"), typedetect.DocSubtypeSingle},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := typedetect.InferDocSubtype(tt.files); got != tt.want {
				t.Fatalf("InferDocSubtype = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDetectPathNormalization(t *testing.T) {
	d := typedetect.Detect([]typedetect.FileEntry{
		{Path: ".\\SKILL.md"},
		{Path: "./scripts/run.sh"},
	}, typedetect.Manifest{})
	if d.Kind != typedetect.KindSkill {
		t.Fatalf("反斜杠/./ 路径应归一，got %+v", d)
	}
}

func TestDetectManifestPlusAmbiguousMarkers(t *testing.T) {
	d := typedetect.Detect(files("SKILL.md", "plugin.json"), typedetect.Manifest{
		Present: true, Kind: typedetect.KindSkill,
	})
	if d.Kind != typedetect.KindSkill {
		t.Fatalf("清单类型应优先于歧义：%+v", d)
	}
	codes := map[string]bool{}
	for _, c := range d.Conflicts {
		codes[c.Code] = true
	}
	if !codes[typedetect.ConflictMultipleNativeMarkers] || !codes[typedetect.ConflictNativeMarkerConflict] {
		t.Fatalf("应同时记录多个标识与清单冲突：%+v", d.Conflicts)
	}
}
