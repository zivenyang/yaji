package packages

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"yaji/internal/model"
)

func pkgStrPtr(s string) *string { return &s }

func exposureFixture() *fakeRepo {
	sk := "pkg"
	return &fakeRepo{
		users: map[string]*model.User{
			"linjian": {ID: "usr_owner", Username: "linjian", DisplayName: "林见", Role: "member", Status: "active"},
		},
		works: []*model.Work{{
			ID: "wk_1", OwnerID: "usr_owner", Title: "R-01", Slug: &sk, Visibility: "public",
			DefaultVersionID: pkgStrPtr("ver_hidden_default"), LatestVersionID: pkgStrPtr("ver_hidden_default"),
		}},
		versions: map[string][]model.WorkVersion{"wk_1": {
			{ID: "ver_hidden_default", WorkID: "wk_1", Semver: "2.0.0", Status: "published", LicenseSource: "",
				LegalDetection: json.RawMessage(`{"license":{"source":"file","confidence":"high","conflict":true}}`)},
			{ID: "ver_scan_blocked", WorkID: "wk_1", Semver: "1.5.0-rc.1", Status: "published", Prerelease: true,
				ScanState: "blocked"},
			{ID: "ver_confirmed", WorkID: "wk_1", Semver: "1.0.0", Status: "published", LicenseSource: "user",
				LegalDetection: json.RawMessage(`{"license":{"source":"file","confidence":"high","conflict":true}}`)},
			{ID: "ver_undeclared", WorkID: "wk_1", Semver: "0.9.0", Status: "published", LicenseSource: "",
				LegalDetection: json.RawMessage(`{"license":{"source":"none","confidence":"low","conflict":false,"suggested":{"kind":"unspecified"},"candidates":[]},"copyright":{"candidates":[]},"needsConfirmation":true}`)},
		}},
	}
}

func TestPubliclyExposableVersionsPackageAPI(t *testing.T) {
	repo := exposureFixture()
	svc := NewWithRepository(repo)
	ctx := context.Background()

	pack, err := svc.PackageByName(ctx, "linjian", "pkg")
	if err != nil {
		t.Fatalf("PackageByName: %v", err)
	}
	ids := map[string]bool{}
	for _, v := range pack.Versions {
		ids[v.ID] = true
	}
	if ids["ver_hidden_default"] || ids["ver_scan_blocked"] {
		t.Fatalf("隐藏版本不应出现在 packument：%v", ids)
	}
	if !ids["ver_confirmed"] || !ids["ver_undeclared"] {
		t.Fatalf("确认/纯未声明版本应保留：%v", ids)
	}
	// default/latest 指针指向隐藏版本时不回退，公开面视为无默认版本。
	if pack.DefaultVersion != nil || pack.LatestVersion != nil {
		t.Fatalf("default/latest 不应回退到其他版本：%+v / %+v", pack.DefaultVersion, pack.LatestVersion)
	}

	// @latest：default 指针指向隐藏版本 → no_stable_version（不回退）。
	if _, err := svc.ResolveVersion(ctx, repo.works[0], "latest"); err == nil {
		t.Fatalf("@latest 不应回退到已确认旧版")
	} else {
		var verr *VersionError
		if !errors.As(err, &verr) || verr.Code != CodeNoStableVersion {
			t.Fatalf("@latest code = %v want %s", err, CodeNoStableVersion)
		}
	}
	// @next：唯一预发布被扫描阻断 → no_prerelease。
	if _, err := svc.ResolveVersion(ctx, repo.works[0], "next"); err == nil {
		t.Fatalf("@next 不应返回扫描阻断版本")
	} else {
		var verr *VersionError
		if !errors.As(err, &verr) || verr.Code != CodeNoPrerelease {
			t.Fatalf("@next code = %v want %s", err, CodeNoPrerelease)
		}
	}
	// 精确隐藏版本 → version_not_found；可见版本 → 命中。
	if _, err := svc.ResolveVersion(ctx, repo.works[0], "2.0.0"); err == nil {
		t.Fatalf("精确命中隐藏版本")
	} else {
		var verr *VersionError
		if !errors.As(err, &verr) || verr.Code != CodeVersionNotFound {
			t.Fatalf("隐藏精确版 code = %v", err)
		}
	}
	if v, err := svc.ResolveVersion(ctx, repo.works[0], "1.0.0"); err != nil || v.ID != "ver_confirmed" {
		t.Fatalf("可见精确版解析失败：%v %v", v, err)
	}
}
