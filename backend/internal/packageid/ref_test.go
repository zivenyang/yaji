package packageid_test

import (
	"strings"
	"testing"

	"yaji/internal/packageid"
)

func TestParseRefValid(t *testing.T) {
	tests := []struct {
		name        string
		raw         string
		wantOwner   string
		wantSlug    string
		wantVersion string
		wantTag     string
		wantString  string
	}{
		{name: "仅包名", raw: "@linjian/weekly-notes", wantOwner: "linjian", wantSlug: "weekly-notes", wantString: "@linjian/weekly-notes"},
		{name: "latest", raw: "@linjian/weekly-notes@latest", wantOwner: "linjian", wantSlug: "weekly-notes", wantTag: "latest", wantString: "@linjian/weekly-notes@latest"},
		{name: "next", raw: "@linjian/weekly-notes@next", wantOwner: "linjian", wantSlug: "weekly-notes", wantTag: "next", wantString: "@linjian/weekly-notes@next"},
		{name: "精确版本", raw: "@linjian/weekly-notes@1.2.0", wantOwner: "linjian", wantSlug: "weekly-notes", wantVersion: "1.2.0", wantString: "@linjian/weekly-notes@1.2.0"},
		{name: "预发布版本", raw: "@linjian/weekly-notes@1.3.0-rc.1", wantOwner: "linjian", wantSlug: "weekly-notes", wantVersion: "1.3.0-rc.1", wantString: "@linjian/weekly-notes@1.3.0-rc.1"},
		{name: "构建元数据", raw: "@linjian/weekly-notes@1.2.0+build.5", wantOwner: "linjian", wantSlug: "weekly-notes", wantVersion: "1.2.0+build.5"},
		{name: "去前导v", raw: "@linjian/weekly-notes@v1.2.0", wantOwner: "linjian", wantSlug: "weekly-notes", wantVersion: "1.2.0", wantString: "@linjian/weekly-notes@1.2.0"},
		{name: "大写归一", raw: "@LinJian/Weekly-Notes@V1.2.0", wantOwner: "linjian", wantSlug: "weekly-notes", wantVersion: "1.2.0"},
		{name: "大写标签", raw: "@LinJian/Weekly-Notes@NEXT", wantOwner: "linjian", wantSlug: "weekly-notes", wantTag: "next"},
		{name: "首尾空白", raw: "  @linjian/weekly-notes@1.0.0  ", wantOwner: "linjian", wantSlug: "weekly-notes", wantVersion: "1.0.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ref, err := packageid.ParseRef(tt.raw)
			if err != nil {
				t.Fatalf("ParseRef(%q) error: %v", tt.raw, err)
			}
			if ref.Owner != tt.wantOwner || ref.Slug != tt.wantSlug {
				t.Fatalf("owner/slug = %q/%q, want %q/%q", ref.Owner, ref.Slug, tt.wantOwner, tt.wantSlug)
			}
			if ref.Version != tt.wantVersion {
				t.Fatalf("Version = %q, want %q", ref.Version, tt.wantVersion)
			}
			if ref.Tag != tt.wantTag {
				t.Fatalf("Tag = %q, want %q", ref.Tag, tt.wantTag)
			}
			if tt.wantString != "" && ref.String() != tt.wantString {
				t.Fatalf("String() = %q, want %q", ref.String(), tt.wantString)
			}
			if ref.PackageName() != "@"+tt.wantOwner+"/"+tt.wantSlug {
				t.Fatalf("PackageName() = %q", ref.PackageName())
			}
		})
	}
}

func TestRefVersionOrTag(t *testing.T) {
	tests := []struct {
		raw  string
		want string
	}{
		{"@linjian/weekly-notes", "latest"},
		{"@linjian/weekly-notes@latest", "latest"},
		{"@linjian/weekly-notes@next", "next"},
		{"@linjian/weekly-notes@1.2.0", "1.2.0"},
	}
	for _, tt := range tests {
		ref, err := packageid.ParseRef(tt.raw)
		if err != nil {
			t.Fatalf("ParseRef(%q) error: %v", tt.raw, err)
		}
		if got := ref.VersionOrTag(); got != tt.want {
			t.Fatalf("%q VersionOrTag() = %q, want %q", tt.raw, got, tt.want)
		}
	}
	ref, _ := packageid.ParseRef("@linjian/weekly-notes")
	if !ref.IsStable() {
		t.Fatalf("无版本引用应默认 latest/stable")
	}
	ref, _ = packageid.ParseRef("@linjian/weekly-notes@next")
	if !ref.IsPrereleaseTag() {
		t.Fatalf("@next 应标记为预发布标签")
	}
}

func TestParseRefErrors(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		code packageid.ErrorCode
	}{
		{"空输入", "", packageid.CodeEmptyInput},
		{"缺少at", "linjian/weekly-notes", packageid.CodeInvalidRef},
		{"缺少slug", "@linjian", packageid.CodeInvalidRef},
		{"多余路径段", "@linjian/weekly/notes", packageid.CodeInvalidRef},
		{"owner过短", "@ab/weekly-notes", packageid.CodeInvalidOwner},
		{"非法owner", "@lin jian/weekly-notes", packageid.CodeInvalidOwner},
		{"中文slug", "@linjian/周报", packageid.CodeInvalidSlug},
		{"空版本", "@linjian/weekly-notes@", packageid.CodeInvalidVersion},
		{"非法版本", "@linjian/weekly-notes@1.2", packageid.CodeInvalidVersion},
		{"范围表达式", "@linjian/weekly-notes@^1.2.0", packageid.CodeInvalidVersion},
		{"自定义标签", "@linjian/weekly-notes@beta", packageid.CodeInvalidVersion},
		{"重复at", "@linjian/weekly-notes@1.2.0@x", packageid.CodeInvalidVersion},
		{"URL形式", "yaji://yaji-local/@linjian/weekly-notes@1.2.0", packageid.CodeUnsupportedScheme},
		{"超长", "@linjian/" + strings.Repeat("a", 300), packageid.CodeInvalidRef},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := packageid.ParseRef(tt.raw)
			if err == nil {
				t.Fatalf("ParseRef(%q) 应返回错误", tt.raw)
			}
			if got := packageid.CodeOf(err); got != tt.code {
				t.Fatalf("错误分类 = %q, want %q（err=%v）", got, tt.code, err)
			}
		})
	}
}

func TestVersionHelpers(t *testing.T) {
	if v, err := packageid.NormalizeVersion("v1.2.0"); err != nil || v != "1.2.0" {
		t.Fatalf("NormalizeVersion = %q, %v", v, err)
	}
	if !packageid.IsValidVersion("0.0.1") || packageid.IsValidVersion("01.2.0") {
		t.Fatalf("IsValidVersion 判断错误")
	}
	if packageid.VersionKey("1.2.0-RC.1") != "1.2.0-rc.1" {
		t.Fatalf("VersionKey 应大小写不敏感")
	}
}

func TestParsePackageName(t *testing.T) {
	for _, raw := range []string{"@linjian/weekly-notes", "linjian/weekly-notes"} {
		owner, slug, err := packageid.ParsePackageName(raw)
		if err != nil || owner != "linjian" || slug != "weekly-notes" {
			t.Fatalf("ParsePackageName(%q) = %q/%q, %v", raw, owner, slug, err)
		}
	}
	if _, _, err := packageid.ParsePackageName("@linjian/weekly-notes@1.0.0"); err == nil ||
		packageid.CodeOf(err) != packageid.CodeInvalidRef {
		t.Fatalf("带版本包名应返回 invalid_ref，err=%v", err)
	}
	if _, _, err := packageid.ParsePackageName("linjian"); err == nil {
		t.Fatalf("缺少 slug 应报错")
	}
	if name, err := packageid.FormatPackageName("LinJian", "Weekly-Notes"); err != nil || name != "@linjian/weekly-notes" {
		t.Fatalf("FormatPackageName = %q, %v", name, err)
	}
	if _, err := packageid.FormatPackageName("../x", "notes"); err == nil {
		t.Fatalf("非法 owner 应报错")
	}
}
