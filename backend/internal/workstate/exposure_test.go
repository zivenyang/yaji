package workstate

import "testing"

// TestExposableR01 覆盖 R-01：只有公开作品 + published + 法务确认 + 扫描未阻断才可暴露。
func TestExposableR01(t *testing.T) {
	published := Version{ID: "v1", WorkID: "w", Semver: "1.0.0", Status: VersionPublished}
	pendingLegal := published
	pendingLegal.LegalNeedsConfirmation = true
	conflict := published
	conflict.LegalConflict = true
	blocked := published
	blocked.ScanBlocked = true
	withdrawn := published
	withdrawn.Status = VersionWithdrawn

	cases := []struct {
		name string
		work Work
		ver  Version
		want bool
	}{
		{"公开已发布合格", publicActive, published, true},
		{"公开归档合格", publicArchived, published, true},
		{"私有不合格", privateActive, published, false},
		{"下架不合格", publicTakenDown, published, false},
		{"待确认法务不合格", publicActive, pendingLegal, false},
		{"协议冲突不合格", publicActive, conflict, false},
		{"扫描阻断不合格", publicActive, blocked, false},
		{"撤回不合格", publicActive, withdrawn, false},
	}
	for _, tc := range cases {
		if got := Exposable(tc.work, tc.ver); got != tc.want {
			t.Fatalf("%s Exposable = %v，期望 %v", tc.name, got, tc.want)
		}
	}
}

// TestSelectExposableVersionsSkipsIneligible R-01：default/latest 跳过未确认旧版，选择已确认新版。
func TestSelectExposableVersionsSkipsIneligible(t *testing.T) {
	oldPending := Version{ID: "old", WorkID: "w", Semver: "2.0.0", Status: VersionPublished, LegalNeedsConfirmation: true}
	newConfirmed := Version{ID: "new", WorkID: "w", Semver: "1.5.0", Status: VersionPublished}
	oldPub := oldPending.PublishedAt
	newPub := newConfirmed.PublishedAt
	_ = oldPub
	_ = newPub
	sel := SelectExposableVersions(publicActive, []VersionRef{oldPending, newConfirmed})
	if sel.Default == nil || sel.Default.ID != "new" || sel.Latest == nil || sel.Latest.ID != "new" {
		t.Fatalf("default/latest 应跳过未确认旧版选择已确认新版: default=%v latest=%v", sel.Default, sel.Latest)
	}
	// 全部不合格时不得回退。
	none := SelectExposableVersions(publicActive, []VersionRef{oldPending})
	if none.Default != nil || none.Latest != nil {
		t.Fatalf("无合格版本时应为空: %+v", none)
	}
}

func TestCacheControlForViewerR02(t *testing.T) {
	cases := []struct {
		name       string
		work       Work
		viewer     Viewer
		privileged bool
		want       string
	}{
		{"匿名公开公共缓存", publicActive, GuestViewer(), false, CacheControlPublicMetadata},
		{"匿名私有禁止缓存", privateActive, GuestViewer(), false, CacheControlPrivateNoStore},
		{"登录用户一律私有", publicActive, UserViewer("usr_1"), false, CacheControlPrivateNoStore},
		{"owner 一律私有", publicActive, UserViewer("owner"), false, CacheControlPrivateNoStore},
		{"admin 一律私有", publicActive, AdminViewer("admin"), false, CacheControlPrivateNoStore},
		{"匿名但含特权字段私有", publicActive, GuestViewer(), true, CacheControlPrivateNoStore},
	}
	for _, tc := range cases {
		if got := CacheControlForViewer(tc.work, tc.viewer, tc.privileged); got != tc.want {
			t.Fatalf("%s = %q，期望 %q", tc.name, got, tc.want)
		}
	}
}
