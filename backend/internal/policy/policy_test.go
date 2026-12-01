package policy

import (
	"testing"
)

func publicWork() WorkFacts {
	return WorkFactsFrom("wk_1", "usr_owner", "public", "clear", false, true, true)
}

func privateWork() WorkFacts {
	return WorkFactsFrom("wk_1", "usr_owner", "private", "clear", false, true, false)
}

func takenDownWork() WorkFacts {
	return WorkFactsFrom("wk_1", "usr_owner", "public", "taken_down", false, true, true)
}

func archivedWork() WorkFacts {
	return WorkFactsFrom("wk_1", "usr_owner", "public", "clear", true, true, true)
}

func published() VersionFacts {
	return VersionFactsFrom("ver_1", "published", "detected", []byte(`{"license":{"confidence":"high","conflict":false},"needsConfirmation":false}`), []byte(`[]`), "passed", true)
}

func unconfirmedLegal() VersionFacts {
	return VersionFactsFrom("ver_1", "published", "detected", []byte(`{"license":{"confidence":"high","conflict":true},"needsConfirmation":true}`), []byte(`[]`), "passed", true)
}

func undeclared() VersionFacts {
	v := versionFactsWithDetection(`{"license":{"source":"none","confidence":"low","conflict":false,"suggested":{"kind":"unspecified"},"candidates":[]},"copyright":{"candidates":[]},"needsConfirmation":true}`)
	return v
}

func versionFactsWithDetection(det string) VersionFacts {
	return VersionFactsFrom("ver_1", "published", "default", []byte(det), []byte(`[]`), "passed", true)
}

func TestReadMetadataExposureAndCache(t *testing.T) {
	owner := UserViewer("usr_owner", nil)
	reader := UserViewer("usr_other", []string{"yaji:read"})
	admin := AdminViewer("usr_admin", []string{"yaji:read", "yaji:admin"})
	cases := []struct {
		name       string
		viewer     Viewer
		work       WorkFacts
		ver        *VersionFacts
		allowed    bool
		code       string
		cache      CachePolicy
		privileged bool
		vary       string
	}{
		{"匿名公开元数据公共缓存", GuestViewer(), publicWork(), nil, true, "", CachePublic30s, false, ""},
		{"登录读公开元数据也必须私有缓存", reader, publicWork(), nil, true, "", CachePrivateNoStore, true, VaryIdentity},
		{"owner 私有作品可读且私有缓存", owner, privateWork(), nil, true, "", CachePrivateNoStore, true, VaryIdentity},
		{"匿名读私有作品 404", GuestViewer(), privateWork(), nil, false, codeNotFound, CachePrivateNoStore, false, VaryIdentity},
		{"公开下架匿名 410", GuestViewer(), takenDownWork(), nil, false, codeWorkTakenDown, CachePrivateNoStore, false, VaryIdentity},
		{"已发布已确认匿名可读", GuestViewer(), publicWork(), ptr(published()), true, "", CachePublic30s, false, ""},
		{"未确认旧版匿名 404", GuestViewer(), publicWork(), ptr(unconfirmedLegal()), false, "version_not_found", CachePrivateNoStore, false, VaryIdentity},
		{"未声明正例匿名可读", GuestViewer(), publicWork(), ptr(undeclared()), true, "", CachePublic30s, false, ""},
		{"owner 看未确认旧版（治理修复）", owner, publicWork(), ptr(unconfirmedLegal()), true, "", CachePrivateNoStore, true, VaryIdentity},
		{"admin 看未确认旧版", admin, publicWork(), ptr(unconfirmedLegal()), true, "", CachePrivateNoStore, true, VaryIdentity},
	}
	for _, tc := range cases {
		d := Evaluate(tc.viewer, tc.work, tc.ver, ActionReadMetadata)
		if d.Allowed != tc.allowed || d.ErrorCode != tc.code {
			t.Fatalf("%s: allowed=%v code=%q，期望 %v/%q", tc.name, d.Allowed, d.ErrorCode, tc.allowed, tc.code)
		}
		if d.Cache != tc.cache || d.Privileged != tc.privileged || d.Vary != tc.vary {
			t.Fatalf("%s: cache=%q privileged=%v vary=%q，期望 %q/%v/%q",
				tc.name, d.Cache, d.Privileged, d.Vary, tc.cache, tc.privileged, tc.vary)
		}
	}
}

func TestReadBytesDistribution(t *testing.T) {
	off := publicWork()
	off.AllowDownload = false
	cases := []struct {
		name    string
		viewer  Viewer
		work    WorkFacts
		ver     VersionFacts
		allowed bool
		code    string
		cache   CachePolicy
	}{
		{"匿名公开已确认可取字节", GuestViewer(), publicWork(), published(), true, "", CachePublicDist},
		{"allowDownload=false 匿名 403", GuestViewer(), off, published(), false, codeDownloadDisabled, CachePrivateNoStore},
		{"allowDownload=false owner 也 403", UserViewer("usr_owner", nil), off, published(), false, codeDownloadDisabled, CachePrivateNoStore},
		{"私有 owner 不分发", UserViewer("usr_owner", nil), privateWork(), published(), false, codeDownloadDisabled, CachePrivateNoStore},
		{"下架 410", GuestViewer(), takenDownWork(), published(), false, codeWorkTakenDown, CachePrivateNoStore},
		{"未确认旧版不可分发", GuestViewer(), publicWork(), unconfirmedLegal(), false, codeVersionNotFound, CachePrivateNoStore},
		{"撤回不可分发", GuestViewer(), publicWork(), func() VersionFacts { v := published(); v.Status = "withdrawn"; return v }(), false, codeVersionNotFound, CachePrivateNoStore},
		{"owner 看未确认版本可取字节？否（公开分发必须已确认）", UserViewer("usr_owner", nil), publicWork(), unconfirmedLegal(), false, codeVersionNotFound, CachePrivateNoStore},
	}
	for _, tc := range cases {
		d := Evaluate(tc.viewer, tc.work, &tc.ver, ActionReadBytes)
		if d.Allowed != tc.allowed || d.ErrorCode != tc.code || d.Cache != tc.cache {
			t.Fatalf("%s: allowed=%v code=%q cache=%q，期望 %v/%q/%q", tc.name, d.Allowed, d.ErrorCode, d.Cache, tc.allowed, tc.code, tc.cache)
		}
	}
}

func TestPreview(t *testing.T) {
	withdrawn := published()
	withdrawn.Status = "withdrawn"
	cases := []struct {
		name    string
		viewer  Viewer
		work    WorkFacts
		ver     VersionFacts
		allowed bool
		code    string
	}{
		{"匿名公开预览", GuestViewer(), publicWork(), published(), true, ""},
		{"私有 owner 也不得预览字节", UserViewer("usr_owner", nil), privateWork(), published(), false, codeNotFound},
		{"私有 owner 撤回后预览 404", UserViewer("usr_owner", nil), privateWork(), withdrawn, false, codeNotFound},
		{"下架 410", GuestViewer(), takenDownWork(), published(), false, codeWorkTakenDown},
		{"未确认旧版匿名预览 404", GuestViewer(), publicWork(), unconfirmedLegal(), false, codeVersionNotFound},
	}
	for _, tc := range cases {
		d := Evaluate(tc.viewer, tc.work, &tc.ver, ActionPreview)
		if d.Allowed != tc.allowed || d.ErrorCode != tc.code {
			t.Fatalf("%s: allowed=%v code=%q，期望 %v/%q", tc.name, d.Allowed, d.ErrorCode, tc.allowed, tc.code)
		}
	}
}

func TestWriteActions(t *testing.T) {
	owner := UserViewer("usr_owner", []string{"yaji:publish"})
	other := UserViewer("usr_other", []string{"yaji:publish"})
	admin := AdminViewer("usr_admin", []string{"yaji:admin"})
	adminNoScope := AdminViewer("usr_admin", []string{"yaji:read"})
	cases := []struct {
		name    string
		viewer  Viewer
		work    WorkFacts
		action  Action
		allowed bool
		code    string
	}{
		{"owner 活跃作品可写", owner, publicWork(), ActionWritePublish, true, ""},
		{"非 owner 不可写", other, publicWork(), ActionWritePublish, false, codeForbidden},
		{"匿名不可写", GuestViewer(), publicWork(), ActionWritePublish, false, codeForbidden},
		{"归档写 409", owner, archivedWork(), ActionWritePublish, false, codeWorkArchived},
		{"下架写 410", owner, takenDownWork(), ActionWritePublish, false, codeWorkTakenDown},
		{"管理员+scope 治理", admin, publicWork(), ActionWriteGovernance, true, ""},
		{"管理员缺 admin scope 拒绝", adminNoScope, publicWork(), ActionWriteGovernance, false, codeForbidden},
		{"admin_read 从未公开私有 404", admin, privateWork(), ActionAdminRead, false, codeNotFound},
		{"admin_read 下架治理读允许", admin, takenDownWork(), ActionAdminRead, true, ""},
		{"admin_read 公开通过", admin, publicWork(), ActionAdminRead, true, ""},
		{"匿名社交读私有 404", GuestViewer(), privateWork(), ActionWriteSocial, false, codeForbidden},
	}
	for _, tc := range cases {
		d := Evaluate(tc.viewer, tc.work, nil, tc.action)
		if d.Allowed != tc.allowed || d.ErrorCode != tc.code {
			t.Fatalf("%s: allowed=%v code=%q，期望 %v/%q", tc.name, d.Allowed, d.ErrorCode, tc.allowed, tc.code)
		}
	}
}

func ptr[T any](v T) *T { return &v }

func TestEvaluatePackageVersionReadAndDistCache(t *testing.T) {
	public := publicWork()
	published := VersionFacts{ID: "ver_1", Status: "published", LicenseSource: "user", HasDist: true}
	blocked := published
	blocked.ScanBlocked = true

	// 包 dist：匿名/登录/管理员均为 public 60s（同一不可变字节）。
	for _, v := range []Viewer{GuestViewer(), UserViewer("usr_1", nil), AdminViewer("usr_admin", []string{"yaji:admin"})} {
		d := EvaluateBytesPackage(v, public, published)
		if !d.Allowed || string(d.Cache) != string(CachePublicPackageDist) || d.Vary != "" {
			t.Fatalf("包 dist 缓存/结论错误 viewer=%+v: %+v", v, d)
		}
	}
	// 包元数据：匿名 public30；登录/owner/admin 均 private no-store；scan-blocked 一律拒绝。
	if d := EvaluatePackageVersionRead(GuestViewer(), public, published); !d.Allowed || string(d.Cache) != string(CachePublic30s) {
		t.Fatalf("匿名包元数据应 public30：%+v", d)
	}
	for _, v := range []Viewer{UserViewer("usr_stranger", nil), UserViewer(public.OwnerID, nil), AdminViewer("usr_admin", []string{"yaji:admin"})} {
		d := EvaluatePackageVersionRead(v, public, published)
		if !d.Allowed || string(d.Cache) != string(CachePrivateNoStore) || d.Vary == "" {
			t.Fatalf("登录包元数据应 private+vary viewer=%+v: %+v", v, d)
		}
	}
	for _, v := range []Viewer{GuestViewer(), UserViewer(public.OwnerID, nil), AdminViewer("usr_admin", []string{"yaji:admin"})} {
		d := EvaluatePackageVersionRead(v, public, blocked)
		if d.Allowed || d.ErrorCode != "version_not_found" {
			t.Fatalf("scan-blocked 包元数据必须拒绝 viewer=%+v: %+v", v, d)
		}
	}
}
