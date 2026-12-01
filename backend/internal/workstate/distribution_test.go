package workstate

import "testing"

// TestCanDistributeMatrix 覆盖 P0-02 分发授权矩阵：
// 仅公开未下架 + 版本 published + allowDownload=true 可分发；
// 私有/下架/隔离/撤回/未发布一律不出字节。
func TestCanDistributeMatrix(t *testing.T) {
	published := Version{ID: "ver_1", WorkID: "wk_1", Semver: "1.0.0", Status: VersionPublished}
	withdrawn := Version{ID: "ver_2", WorkID: "wk_1", Semver: "0.9.0", Status: VersionWithdrawn}
	quarantined := Version{ID: "ver_3", WorkID: "wk_1", Semver: "1.1.0", Status: VersionQuarantined}
	ready := Version{ID: "ver_4", WorkID: "wk_1", Semver: "1.2.0", Status: VersionReady}

	cases := []struct {
		name          string
		work          Work
		version       Version
		viewer        Viewer
		allowDownload bool
		wantCode      string
		wantStatus    int
	}{
		{name: "公开活跃已发布允许", work: publicActive, version: published, viewer: guest, allowDownload: true},
		{name: "公开归档已发布允许", work: publicArchived, version: published, viewer: guest, allowDownload: true},
		{name: "公开活跃 owner 允许", work: publicActive, version: published, viewer: owner, allowDownload: true},
		{name: "公开活跃匿名关闭下载拒绝", work: publicActive, version: published, viewer: guest, allowDownload: false, wantCode: CodeDownloadDisabled, wantStatus: 403},
		{name: "公开活跃 owner 关闭下载也拒绝", work: publicActive, version: published, viewer: owner, allowDownload: false, wantCode: CodeDownloadDisabled, wantStatus: 403},
		{name: "公开活跃管理员关闭下载也拒绝", work: publicActive, version: published, viewer: admin, allowDownload: false, wantCode: CodeDownloadDisabled, wantStatus: 403},
		{name: "公开下架匿名拒绝", work: publicTakenDown, version: published, viewer: guest, allowDownload: true, wantCode: CodeWorkTakenDown, wantStatus: 410},
		{name: "公开下架 owner 治理只读拒绝", work: publicTakenDown, version: published, viewer: owner, allowDownload: true, wantCode: CodeWorkTakenDown, wantStatus: 410},
		{name: "公开下架管理员治理只读拒绝", work: publicTakenDown, version: published, viewer: admin, allowDownload: true, wantCode: CodeWorkTakenDown, wantStatus: 410},
		{name: "私有匿名隐藏", work: privateActive, version: published, viewer: guest, allowDownload: true, wantCode: CodeNotFound, wantStatus: 404},
		{name: "私有 owner 也不分发", work: privateActive, version: published, viewer: owner, allowDownload: true, wantCode: CodeDownloadDisabled, wantStatus: 403},
		{name: "私有管理员不可分发", work: privateActive, version: published, viewer: admin, allowDownload: true, wantCode: CodeNotFound, wantStatus: 404},
		{name: "隔离版本匿名不可见", work: publicActive, version: quarantined, viewer: guest, allowDownload: true, wantCode: CodeVersionNotFound, wantStatus: 404},
		{name: "隔离版本 owner 拒绝", work: publicActive, version: quarantined, viewer: owner, allowDownload: true, wantCode: CodeWorkQuarantined, wantStatus: 409},
		{name: "隔离版本管理员拒绝", work: publicActive, version: quarantined, viewer: admin, allowDownload: true, wantCode: CodeWorkQuarantined, wantStatus: 409},
		{name: "撤回版本匿名不可见", work: publicActive, version: withdrawn, viewer: guest, allowDownload: true, wantCode: CodeVersionNotFound, wantStatus: 404},
		{name: "撤回版本 owner 也不可下载", work: publicActive, version: withdrawn, viewer: owner, allowDownload: true, wantCode: CodeVersionNotFound, wantStatus: 404},
		{name: "ready 版本不可分发", work: publicActive, version: ready, viewer: owner, allowDownload: true, wantCode: CodeVersionNotFound, wantStatus: 404},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := CanDistribute(tc.work, tc.version, tc.viewer, tc.allowDownload)
			if tc.wantCode == "" {
				if err != nil {
					t.Fatalf("期望允许分发，实际错误：%v", err)
				}
				if got := CacheControlForDistribution(true); got != CacheControlPublicDist {
					t.Fatalf("允许分发缓存策略 = %q，期望 %q", got, CacheControlPublicDist)
				}
				return
			}
			if err == nil {
				t.Fatalf("期望错误 %s，实际允许分发", tc.wantCode)
			}
			if err.Code != tc.wantCode || err.HTTPStatus != tc.wantStatus {
				t.Fatalf("错误 = %s(%d)，期望 %s(%d)：%s", err.Code, err.HTTPStatus, tc.wantCode, tc.wantStatus, err.Message)
			}
			if got := CacheControlForDistribution(false); got != CacheControlPrivateNoStore {
				t.Fatalf("拒绝分发缓存策略 = %q，期望 %q", got, CacheControlPrivateNoStore)
			}
		})
	}
}

// TestCanPreviewMatrix 预览不受 allowDownload 影响，只受可见性/治理/版本状态约束。
func TestCanPreviewMatrix(t *testing.T) {
	published := Version{ID: "ver_1", WorkID: "wk_1", Semver: "1.0.0", Status: VersionPublished}
	quarantined := Version{ID: "ver_3", WorkID: "wk_1", Semver: "1.1.0", Status: VersionQuarantined}
	cases := []struct {
		name     string
		work     Work
		version  Version
		viewer   Viewer
		wantCode string
	}{
		{name: "公开已发布匿名可预览", work: publicActive, version: published, viewer: guest},
		{name: "公开归档可预览", work: publicArchived, version: published, viewer: guest},
		{name: "合并关闭下载仍可预览（allowDownload 不影响）", work: publicActive, version: published, viewer: guest},
		{name: "私有 owner 也不得预览字节", work: privateActive, version: published, viewer: owner, wantCode: CodeNotFound},
		{name: "私有匿名隐藏", work: privateActive, version: published, viewer: guest, wantCode: CodeNotFound},
		{name: "下架 owner 也不可预览", work: publicTakenDown, version: published, viewer: owner, wantCode: CodeWorkTakenDown},
		{name: "隔离 owner 也拒绝字节", work: publicActive, version: quarantined, viewer: owner, wantCode: CodeVersionNotFound},
		{name: "隔离匿名不可见", work: publicActive, version: quarantined, viewer: guest, wantCode: CodeVersionNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := CanPreview(tc.work, tc.version, tc.viewer)
			if tc.wantCode == "" {
				if err != nil {
					t.Fatalf("期望允许预览，实际：%v", err)
				}
				return
			}
			if err == nil || err.Code != tc.wantCode {
				t.Fatalf("期望 %s，实际 %v", tc.wantCode, err)
			}
		})
	}
}

func TestCacheControlForMetadata(t *testing.T) {
	cases := []struct {
		name   string
		work   Work
		viewer Viewer
		want   string
	}{
		{"公开元数据短缓存", publicActive, guest, CacheControlPublicMetadata},
		{"公开归档元数据短缓存", publicArchived, guest, CacheControlPublicMetadata},
		{"公开下架治理只读不缓存", publicTakenDown, admin, CacheControlPrivateNoStore},
		{"公开下架非 owner 不缓存", publicTakenDown, guest, CacheControlPrivateNoStore},
		{"私有 owner 不缓存", privateActive, owner, CacheControlPrivateNoStore},
		{"私有非 owner 不缓存", privateActive, guest, CacheControlPrivateNoStore},
	}
	for _, tc := range cases {
		if got := CacheControlForMetadata(tc.work, tc.viewer); got != tc.want {
			t.Fatalf("%s CacheControlForMetadata = %q，期望 %q", tc.name, got, tc.want)
		}
	}
}
