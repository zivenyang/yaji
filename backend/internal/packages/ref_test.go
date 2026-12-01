package packages

import (
	"errors"
	"testing"

	"yaji/internal/model"
)

func TestParsePackageRef(t *testing.T) {
	cases := []struct {
		raw      string
		owner    string
		slug     string
		selector string
		tag      string
		exact    string
		wantErr  bool
	}{
		{"@linjian/weekly-notes", "linjian", "weekly-notes", "latest", "latest", "", false},
		{"linjian/weekly-notes", "linjian", "weekly-notes", "latest", "latest", "", false},
		{"@linjian/weekly-notes@latest", "linjian", "weekly-notes", "latest", "latest", "", false},
		{"@linjian/weekly-notes@NEXT", "linjian", "weekly-notes", "next", "next", "", false},
		{"@linjian/weekly-notes@1.0.0+first", "linjian", "weekly-notes", "1.0.0+first", "", "1.0.0+first", false},
		{"@linjian/weekly-notes@v1.0.0+second", "linjian", "weekly-notes", "1.0.0+second", "", "1.0.0+second", false},
		{"@linjian/weekly-notes@", "", "", "", "", "", true},
		{"@linjian/weekly-notes@1.0", "", "", "", "", "", true},
		{"@linjian/weekly-notes@now", "", "", "", "", "", true},
		{"@linjian", "", "", "", "", "", true},
		{"https://example.com/@linjian/weekly-notes", "", "", "", "", "", true},
		{"", "", "", "", "", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.raw, func(t *testing.T) {
			ref, err := ParsePackageRef(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("应返回错误，得到 %+v", ref)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParsePackageRef(%q): %v", tc.raw, err)
			}
			if ref.Owner != tc.owner || ref.Slug != tc.slug || ref.Selector != tc.selector || ref.Tag != tc.tag || ref.Exact != tc.exact {
				t.Fatalf("ParsePackageRef(%q) = %+v", tc.raw, ref)
			}
			if ref.Canonical != "@"+tc.owner+"/"+tc.slug {
				t.Fatalf("Canonical = %q", ref.Canonical)
			}
		})
	}
}

func TestSelectVersionUnified(t *testing.T) {
	versions := []model.WorkVersion{
		{ID: "ver_100_first", Semver: "1.0.0+first", Status: "published"},
		{ID: "ver_100_second", Semver: "1.0.0+second", Status: "published"},
		{ID: "ver_110", Semver: "1.1.0", Status: "published"},
		{ID: "ver_120_pre", Semver: "1.2.0-rc.1", Status: "published", Prerelease: true},
		{ID: "ver_130_suffix_only", Semver: "1.3.0-rc.1", Status: "published", Prerelease: false},
	}
	def := "ver_110"
	cases := []struct {
		selector string
		wantID   string
		wantCode string
	}{
		{"latest", "ver_110", ""},
		{"@latest", "ver_110", ""},
		{"next", "ver_120_pre", ""}, // 只认显式 prerelease
		{"1.0.0+first", "ver_100_first", ""},
		{"v1.0.0+second", "ver_100_second", ""},
		{"1.0.0", "", CodeVersionNotFound}, // 无 build 多义不回落
	}
	for _, tc := range cases {
		got, err := SelectVersion(versions, &def, tc.selector)
		if tc.wantCode != "" {
			var verr *VersionError
			if err == nil || !errors.As(err, &verr) || verr.Code != tc.wantCode {
				t.Fatalf("SelectVersion(%q) err=%v want code %s", tc.selector, err, tc.wantCode)
			}
			continue
		}
		if err != nil || got == nil || got.ID != tc.wantID {
			t.Fatalf("SelectVersion(%q) = %+v/%v want %s", tc.selector, got, err, tc.wantID)
		}
	}
	// 无显式 prerelease 时 next 必须 no_prerelease（1.3.0-rc.1 显式 false 不算）。
	if _, err := SelectVersion(versions[:4], &def, "next"); err != nil {
		t.Fatalf("next 解析失败：%v", err)
	}
	noPre := []model.WorkVersion{versions[4], versions[2]}
	if _, err := SelectVersion(noPre, &def, "next"); err == nil {
		t.Fatalf("无显式预发布应 no_prerelease")
	} else {
		var verr *VersionError
		if !errors.As(err, &verr) || verr.Code != CodeNoPrerelease {
			t.Fatalf("code = %v want %s", err, CodeNoPrerelease)
		}
	}
}
