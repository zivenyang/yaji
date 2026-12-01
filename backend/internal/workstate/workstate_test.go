package workstate

import (
	"errors"
	"testing"
)

const (
	testOwnerID = "usr_owner"
	testOtherID = "usr_other"
	testAdminID = "usr_admin"
)

var (
	guest = GuestViewer()
	other = UserViewer(testOtherID)
	owner = UserViewer(testOwnerID)
	admin = AdminViewer(testAdminID)
)

func makeWork(visibility string, archived bool, moderation string) Work {
	return Work{
		ID:              "wk_test",
		OwnerID:         testOwnerID,
		Visibility:      visibility,
		Archived:        archived,
		ModerationState: moderation,
	}
}

var (
	publicActive     = makeWork(VisibilityPublic, false, ModerationClear)
	publicArchived   = makeWork(VisibilityPublic, true, ModerationClear)
	publicTakenDown  = makeWork(VisibilityPublic, false, ModerationTakenDown)
	privateActive    = makeWork(VisibilityPrivate, false, ModerationClear)
	privateArchived  = makeWork(VisibilityPrivate, true, ModerationClear)
	privateTakenDown = makeWork(VisibilityPrivate, false, ModerationTakenDown)
)

func TestEffectiveState(t *testing.T) {
	cases := []struct {
		name string
		work Work
		want State
	}{
		{name: "公开-活跃-正常", work: publicActive, want: StatePublicActive},
		{name: "公开-归档-正常", work: publicArchived, want: StatePublicArchived},
		{name: "公开-活跃-下架", work: publicTakenDown, want: StatePublicTakenDown},
		{name: "公开-归档-下架（下架覆盖归档）", work: makeWork(VisibilityPublic, true, ModerationTakenDown), want: StatePublicTakenDown},
		{name: "私有-活跃-正常", work: privateActive, want: StatePrivateActive},
		{name: "私有-归档-正常", work: privateArchived, want: StatePrivateArchived},
		{name: "私有-活跃-下架", work: privateTakenDown, want: StatePrivateTakenDown},
		{name: "私有-归档-下架（下架覆盖归档）", work: makeWork(VisibilityPrivate, true, ModerationTakenDown), want: StatePrivateTakenDown},
		{name: "空可见性按私有失败关闭", work: Work{OwnerID: testOwnerID}, want: StatePrivateActive},
		{name: "未知可见性按私有失败关闭", work: makeWork("unlisted", false, ModerationClear), want: StatePrivateActive},
		{name: "未知治理状态按下架失败关闭", work: makeWork(VisibilityPublic, false, "paused"), want: StatePublicTakenDown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := EffectiveState(tc.work); got != tc.want {
				t.Fatalf("EffectiveState() = %q，期望 %q", got, tc.want)
			}
		})
	}
}

func TestStatePredicates(t *testing.T) {
	cases := []struct {
		state       State
		public      bool
		archived    bool
		takenDown   bool
		readOnly    bool
		publicShown bool
	}{
		{StatePublicActive, true, false, false, false, true},
		{StatePublicArchived, true, true, false, true, true},
		{StatePublicTakenDown, true, false, true, true, false},
		{StatePrivateActive, false, false, false, false, false},
		{StatePrivateArchived, false, true, false, true, false},
		{StatePrivateTakenDown, false, false, true, true, false},
	}
	for _, tc := range cases {
		if got := tc.state.IsPublic(); got != tc.public {
			t.Fatalf("%q.IsPublic() = %v，期望 %v", tc.state, got, tc.public)
		}
		if got := tc.state.IsArchived(); got != tc.archived {
			t.Fatalf("%q.IsArchived() = %v，期望 %v", tc.state, got, tc.archived)
		}
		if got := tc.state.IsTakenDown(); got != tc.takenDown {
			t.Fatalf("%q.IsTakenDown() = %v，期望 %v", tc.state, got, tc.takenDown)
		}
		if got := tc.state.IsReadOnly(); got != tc.readOnly {
			t.Fatalf("%q.IsReadOnly() = %v，期望 %v", tc.state, got, tc.readOnly)
		}
		if got := tc.state.IsPublicVisible(); got != tc.publicShown {
			t.Fatalf("%q.IsPublicVisible() = %v，期望 %v", tc.state, got, tc.publicShown)
		}
	}
}

// TestCanReadWork 覆盖有效状态 6 组合 × 读者角色（匿名/登录/所有者/管理员）。
func TestCanReadWork(t *testing.T) {
	cases := []struct {
		name string
		work Work
		// 匿名、其他登录用户、所有者、管理员的期望结果
		guest, other, owner, admin bool
	}{
		{name: "公开-活跃-正常", work: publicActive, guest: true, other: true, owner: true, admin: true},
		{name: "公开-归档-正常", work: publicArchived, guest: true, other: true, owner: true, admin: true},
		{name: "公开-下架（管理员治理只读）", work: publicTakenDown, guest: false, other: false, owner: true, admin: true},
		{name: "私有-活跃", work: privateActive, guest: false, other: false, owner: true, admin: false},
		{name: "私有-归档", work: privateArchived, guest: false, other: false, owner: true, admin: false},
		{name: "私有-下架", work: privateTakenDown, guest: false, other: false, owner: true, admin: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			checks := []struct {
				viewer Viewer
				want   bool
				label  string
			}{
				{guest, tc.guest, "匿名访客"},
				{other, tc.other, "其他登录用户"},
				{owner, tc.owner, "所有者"},
				{admin, tc.admin, "管理员"},
			}
			for _, check := range checks {
				if got := CanReadWork(tc.work, check.viewer); got != check.want {
					t.Fatalf("%s CanReadWork = %v，期望 %v", check.label, got, check.want)
				}
			}
		})
	}
}

func TestReadError(t *testing.T) {
	cases := []struct {
		name       string
		work       Work
		viewer     Viewer
		wantCode   string
		wantStatus int
	}{
		{name: "公开正常可读", work: publicActive, viewer: guest},
		{name: "公开归档可读", work: publicArchived, viewer: guest},
		{name: "公开下架访客 410", work: publicTakenDown, viewer: guest, wantCode: CodeWorkTakenDown, wantStatus: 410},
		{name: "公开下架登录用户 410", work: publicTakenDown, viewer: other, wantCode: CodeWorkTakenDown, wantStatus: 410},
		{name: "公开下架管理员治理只读放行", work: publicTakenDown, viewer: admin},
		{name: "公开下架所有者可读", work: publicTakenDown, viewer: owner},
		{name: "私有正常访客 404", work: privateActive, viewer: guest, wantCode: CodeNotFound, wantStatus: 404},
		{name: "私有正常其他用户 404", work: privateActive, viewer: other, wantCode: CodeNotFound, wantStatus: 404},
		{name: "私有正常管理员 404（不能日常读私有作品）", work: privateActive, viewer: admin, wantCode: CodeNotFound, wantStatus: 404},
		{name: "私有正常所有者可读", work: privateActive, viewer: owner},
		{name: "私有归档其他用户 404", work: privateArchived, viewer: other, wantCode: CodeNotFound, wantStatus: 404},
		{name: "私有下架其他用户 404（不泄露存在性）", work: privateTakenDown, viewer: other, wantCode: CodeNotFound, wantStatus: 404},
		{name: "私有下架管理员 404", work: privateTakenDown, viewer: admin, wantCode: CodeNotFound, wantStatus: 404},
		{name: "私有下架所有者可读", work: privateTakenDown, viewer: owner},
		{name: "未知治理状态失败关闭", work: makeWork(VisibilityPublic, false, "paused"), viewer: guest, wantCode: CodeWorkTakenDown, wantStatus: 410},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertGuard(t, ReadError(tc.work, tc.viewer), tc.wantCode, tc.wantStatus)
		})
	}
}

// TestCanReadVersion 覆盖作品 6 状态 × 版本 6 状态 × 非所有者读者；
// 所有者始终可读自己作品的任意版本。
func TestCanReadVersion(t *testing.T) {
	workStates := []struct {
		name string
		work Work
	}{
		{"公开-活跃", publicActive},
		{"公开-归档", publicArchived},
		{"公开-下架", publicTakenDown},
		{"私有-活跃", privateActive},
		{"私有-归档", privateArchived},
		{"私有-下架", privateTakenDown},
	}
	statuses := []string{
		VersionDraft, VersionValidating, VersionReady,
		VersionPublished, VersionWithdrawn, VersionQuarantined,
	}
	nonOwnerReadable := func(work Work, status string) bool {
		state := EffectiveState(work)
		publiclyReadable := state == StatePublicActive || state == StatePublicArchived
		return publiclyReadable && status == VersionPublished
	}
	for _, ws := range workStates {
		for _, status := range statuses {
			t.Run(ws.name+"/"+status, func(t *testing.T) {
				ver := Version{ID: "ver_test", WorkID: ws.work.ID, Semver: "1.0.0", Status: status}
				if !CanReadVersion(ws.work, ver, owner) {
					t.Fatal("所有者应可读自己作品的任意版本")
				}
				want := nonOwnerReadable(ws.work, status)
				state := EffectiveState(ws.work)
				// 管理员治理只读：公开下架作品的已发布版本可读（用于治理详情/文件清单）。
				adminWant := want || (state == StatePublicTakenDown && status == VersionPublished)
				for _, tcViewer := range []struct {
					name string
					v    Viewer
					want bool
				}{{"匿名", guest, want}, {"登录用户", other, want}, {"管理员", admin, adminWant}} {
					if got := CanReadVersion(ws.work, ver, tcViewer.v); got != tcViewer.want {
						t.Fatalf("%s CanReadVersion = %v，期望 %v", tcViewer.name, got, tcViewer.want)
					}
				}
			})
		}
	}
	// 已发布的预发布版本对公开读者可读（设计 §3.3.5）。
	pre := Version{ID: "ver_pre", WorkID: publicActive.ID, Semver: "1.1.0-rc.1", Status: VersionPublished, Prerelease: true}
	if !CanReadVersion(publicActive, pre, guest) {
		t.Fatal("公开作品的已发布预发布版本应可读")
	}
}

func TestVersionReadError(t *testing.T) {
	makeVer := func(work Work, status string) Version {
		return Version{ID: "ver_test", WorkID: work.ID, Semver: "1.0.0", Status: status}
	}
	cases := []struct {
		name       string
		work       Work
		status     string
		viewer     Viewer
		wantCode   string
		wantStatus int
	}{
		{name: "公开正常已发布可读", work: publicActive, status: VersionPublished, viewer: guest},
		{name: "公开正常已发布预发布可读", work: publicActive, status: VersionPublished, viewer: guest},
		{name: "公开正常已撤回 version_not_found", work: publicActive, status: VersionWithdrawn, viewer: guest, wantCode: CodeVersionNotFound, wantStatus: 404},
		{name: "公开正常已隔离 version_not_found", work: publicActive, status: VersionQuarantined, viewer: guest, wantCode: CodeVersionNotFound, wantStatus: 404},
		{name: "公开正常 ready 不可读", work: publicActive, status: VersionReady, viewer: other, wantCode: CodeVersionNotFound, wantStatus: 404},
		{name: "公开归档已发布可读", work: publicArchived, status: VersionPublished, viewer: guest},
		{name: "公开下架透传 work_taken_down", work: publicTakenDown, status: VersionPublished, viewer: guest, wantCode: CodeWorkTakenDown, wantStatus: 410},
		{name: "私有透传 not_found", work: privateActive, status: VersionPublished, viewer: other, wantCode: CodeNotFound, wantStatus: 404},
		{name: "所有者可读草稿", work: privateActive, status: VersionDraft, viewer: owner},
		{name: "所有者可读隔离版本", work: privateTakenDown, status: VersionQuarantined, viewer: owner},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ver := makeVer(tc.work, tc.status)
			assertGuard(t, VersionReadError(tc.work, ver, tc.viewer), tc.wantCode, tc.wantStatus)
		})
	}
}

func TestViewerHelpers(t *testing.T) {
	if !guest.IsAnonymous() || guest.IsOwner(publicActive) {
		t.Fatal("匿名访客判定错误")
	}
	if !owner.IsOwner(publicActive) {
		t.Fatal("所有者判定错误")
	}
	if other.IsOwner(publicActive) {
		t.Fatal("非所有者不应判定为所有者")
	}
	if guest.IsOwner(Work{OwnerID: ""}) {
		t.Fatal("空所有者与匿名读者不能互相匹配")
	}
	if !admin.IsAdmin() || admin.IsAnonymous() {
		t.Fatal("管理员判定错误")
	}
}

func TestErrorIsByCode(t *testing.T) {
	err := ReadError(publicTakenDown, guest)
	if err == nil {
		t.Fatal("期望下架错误")
	}
	if !errors.Is(err, &Error{Code: CodeWorkTakenDown}) {
		t.Fatalf("errors.Is 应按错误码匹配：%v", err)
	}
	if errors.Is(err, &Error{Code: CodeWorkArchived}) {
		t.Fatal("不同错误码不应匹配")
	}
}
