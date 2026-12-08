package access

import (
	"testing"
	"time"

	"yaji/internal/auth"
	"yaji/internal/model"
	"yaji/internal/policy"
	"yaji/internal/workstate"
)

func TestFromActorMatchesAuthScopeSemantics(t *testing.T) {
	cookieUser := &auth.Actor{User: model.User{ID: "usr_cookie", Role: "user"}, AuthType: auth.AuthCookie}
	cookieAdmin := &auth.Actor{User: model.User{ID: "usr_admin", Role: "admin"}, AuthType: auth.AuthCookie}
	bearerUser := &auth.Actor{User: model.User{ID: "usr_bearer", Role: "user"}, AuthType: auth.AuthBearer,
		Scopes: map[string]bool{auth.ScopeRead: true, auth.ScopeSocial: true}}
	bearerAdmin := &auth.Actor{User: model.User{ID: "usr_bearer_admin", Role: "admin"}, AuthType: auth.AuthBearer,
		Scopes: map[string]bool{auth.ScopeRead: true, auth.ScopeAdmin: true}}
	bearerAdminNoScope := &auth.Actor{User: model.User{ID: "usr_bearer_admin2", Role: "admin"}, AuthType: auth.AuthBearer,
		Scopes: map[string]bool{auth.ScopeRead: true}}

	cases := []struct {
		name  string
		actor *auth.Actor
	}{
		{"anonymous", nil},
		{"cookie user", cookieUser},
		{"cookie admin", cookieAdmin},
		{"bearer user", bearerUser},
		{"bearer admin", bearerAdmin},
		{"bearer admin without admin scope", bearerAdminNoScope},
	}
	scopes := []string{auth.ScopeRead, auth.ScopeSocial, auth.ScopeFeedback, auth.ScopePublish, auth.ScopeAdmin}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			viewer := FromActor(tc.actor)
			for _, scope := range scopes {
				want := tc.actor != nil && tc.actor.HasScope(scope)
				if got := viewer.HasScope(scope); got != want {
					t.Fatalf("scope %s = %v, want %v（viewer=%+v）", scope, got, want, viewer)
				}
			}
			wantAdmin := tc.actor != nil && tc.actor.IsAdmin()
			if viewer.IsAdmin() != wantAdmin {
				t.Fatalf("IsAdmin = %v, want %v", viewer.IsAdmin(), wantAdmin)
			}
			wantAnonymous := tc.actor == nil
			if viewer.Anonymous != wantAnonymous {
				t.Fatalf("Anonymous = %v, want %v", viewer.Anonymous, wantAnonymous)
			}
		})
	}
}

// TestFromActorAdminCookieKeepsAdminScope 防回归：Cookie 管理员必须与
// auth.Actor.HasScope(yaji:admin) 一致；历史上有另一套 viewer 适配把它漏掉，
// 导致重放/票据入口与管理入口判定不一致。
func TestFromActorAdminCookieKeepsAdminScope(t *testing.T) {
	actor := &auth.Actor{User: model.User{ID: "usr_admin", Role: "admin"}, AuthType: auth.AuthCookie}
	if !actor.HasScope(auth.ScopeAdmin) {
		t.Fatal("测试前提失败：Cookie 管理员应具有 admin scope")
	}
	if !FromActor(actor).HasScope(auth.ScopeAdmin) {
		t.Fatal("Cookie 管理员的 policy viewer 缺少 admin scope")
	}
}

func TestTicketUserIsAuthenticatedButScopeless(t *testing.T) {
	viewer := TicketUser("usr_ticket")
	if viewer.Anonymous || viewer.UserID != "usr_ticket" {
		t.Fatalf("票据用户视角错误：%+v", viewer)
	}
	if viewer.HasScope(auth.ScopeRead) {
		t.Fatal("票据只证明用户身份，不应虚构 read scope")
	}
}

func TestWorkAndVersionFacts(t *testing.T) {
	archivedAt := time.Now().UTC()
	distSHA := "sha256:abc"
	w := &model.Work{ID: "wk_1", OwnerID: "usr_1", Visibility: "public", ModerationState: "clear",
		ArchivedAt: &archivedAt, AllowDownload: true, AllowFork: true,
		IssuesEnabled: true, IssuesVisibility: "public"}
	facts := Work(w)
	if facts.ID != "wk_1" || facts.OwnerID != "usr_1" || !facts.Archived || !facts.AllowDownload || !facts.AllowFork {
		t.Fatalf("作品事实投影不完整：%+v", facts)
	}
	issueFacts := IssueWork(w)
	if issueFacts.IssuesVisibility != "public" || !issueFacts.IssuesEnabled {
		t.Fatalf("Issue 作品事实未覆盖真实设置：%+v", issueFacts)
	}

	v := &model.WorkVersion{ID: "ver_1", WorkID: "wk_1", Semver: "1.0.0", Status: "published",
		LicenseSource: "user", DistSHA256: &distSHA,
		LegalDetection: []byte(`{"license":{"confidence":"low","conflict":true},"needsConfirmation":true}`)}
	vf := Version(v)
	if vf.ID != "ver_1" || !vf.LegalConflict || !vf.LegalNeeds || vf.LicenseConfidence != "low" || !vf.HasDist {
		t.Fatalf("版本事实投影不完整：%+v", vf)
	}
	ref := VersionRef(v)
	if ref.ID != v.ID || !ref.LegalConflict || !ref.LegalNeedsConfirmation {
		t.Fatalf("版本引用投影不完整：%+v", ref)
	}
}

func TestSelectionFiltersNonExposableVersions(t *testing.T) {
	w := &model.Work{ID: "wk_1", OwnerID: "usr_1", Visibility: "public", ModerationState: "clear"}
	// 1.0.0 已发布；1.1.0 被扫描阻断；1.2.0 状态撤回；1.3.0 用于确认选择仍取最高可暴露版本。
	versions := []model.WorkVersion{
		{ID: "ver_1", WorkID: "wk_1", Semver: "1.0.0", Status: "published", LicenseSource: "user"},
		{ID: "ver_2", WorkID: "wk_1", Semver: "1.1.0", Status: "published", LicenseSource: "user", ScanState: "blocked"},
		{ID: "ver_3", WorkID: "wk_1", Semver: "1.2.0", Status: "withdrawn", LicenseSource: "user"},
		{ID: "ver_4", WorkID: "wk_1", Semver: "1.3.0", Status: "published", LicenseSource: "user"},
	}
	eligible := ExposableVersions(w, versions)
	if len(eligible) != 2 || eligible[0].ID != "ver_1" || eligible[1].ID != "ver_4" {
		t.Fatalf("可暴露版本过滤错误：%+v", eligible)
	}
	sel := Selection(w, versions)
	if sel.Default == nil || sel.Default.ID != "ver_4" || sel.Latest == nil || sel.Latest.ID != "ver_4" {
		t.Fatalf("公开版本选择错误：%+v", sel)
	}
}

func TestWriteWorkUsesAdminChannelForGovernance(t *testing.T) {
	work := &model.Work{ID: "wk_1", OwnerID: "usr_owner", Visibility: "public", ModerationState: "clear"}
	admin := &auth.Actor{User: model.User{ID: "usr_admin", Role: "admin"}, AuthType: auth.AuthCookie}
	owner := &auth.Actor{User: model.User{ID: "usr_owner", Role: "user"}, AuthType: auth.AuthCookie}

	if d := WriteWork(FromActor(admin), work, workstate.ActionAdminTakedownWork); !d.Allowed {
		t.Fatalf("管理员治理动作应允许：%+v", d)
	}
	if d := WriteWork(FromActor(owner), work, workstate.ActionAdminTakedownWork); d.Allowed {
		t.Fatalf("所有者不应获得管理员治理动作：%+v", d)
	}
	if d := WriteWork(FromActor(owner), work, workstate.ActionEditWork); !d.Allowed {
		t.Fatalf("所有者编辑动作应允许：%+v", d)
	}
	if d := WriteWork(FromActor(admin), work, workstate.ActionEditWork); d.Allowed {
		t.Fatalf("管理员不能替作者编辑内容：%+v", d)
	}
}

func TestReadWorkAnonymousPublic(t *testing.T) {
	work := &model.Work{ID: "wk_1", OwnerID: "usr_1", Visibility: "public", ModerationState: "clear"}
	d := ReadWork(Anonymous(), work)
	if !d.Allowed || d.Privileged || d.Cache != policy.CachePublic30s {
		t.Fatalf("匿名公开作品读取结论错误：%+v", d)
	}
	work.Visibility = "private"
	if d := ReadWork(Anonymous(), work); d.Allowed {
		t.Fatalf("匿名不可读私有作品：%+v", d)
	}
}
