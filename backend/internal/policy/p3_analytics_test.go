package policy

import "testing"

func p3Work(ownerID, visibility, moderation string) WorkFacts {
	return WorkFactsFrom("wk_p3", ownerID, visibility, moderation, false, true, false)
}

func TestP3AnalyticsPolicyMatrix(t *testing.T) {
	public := p3Work("usr_owner", "public", "clear")
	private := p3Work("usr_owner", "private", "clear")
	owner := UserViewer("usr_owner", nil)
	other := UserViewer("usr_other", nil)
	admin := AdminViewer("usr_admin", []string{"yaji:admin"})
	adminNoScope := AdminViewer("usr_admin", nil)

	tests := []struct {
		name    string
		viewer  Viewer
		work    WorkFacts
		allowed bool
		status  int
		cache   CachePolicy
	}{
		{"匿名拒绝", GuestViewer(), public, false, 401, ""},
		{"owner 私有允许", owner, private, true, 0, CachePrivateNoStore},
		{"owner 公开允许", owner, public, true, 0, CachePrivateNoStore},
		{"普通用户公开 403", other, public, false, 403, ""},
		{"普通用户私有 404", other, private, false, 404, ""},
		{"管理员公开允许", admin, public, true, 0, CachePrivateNoStore},
		{"管理员私有 404", admin, private, false, 404, ""},
		{"管理员缺 scope 拒绝", adminNoScope, public, false, 403, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := EvaluateWorkAnalytics(tt.viewer, tt.work)
			if d.Allowed != tt.allowed {
				t.Fatalf("allowed=%v want %v: %+v", d.Allowed, tt.allowed, d)
			}
			if !tt.allowed && d.HTTPStatus != tt.status {
				t.Fatalf("status=%d want %d", d.HTTPStatus, tt.status)
			}
			if tt.allowed && (d.Cache != CachePrivateNoStore || d.Vary != VaryIdentity) {
				t.Fatalf("统计响应必须 private,no-store + Vary: %+v", d)
			}
		})
	}
}

func TestP3AccountAnalyticsRequiresLogin(t *testing.T) {
	if d := EvaluateAccountAnalytics(GuestViewer()); d.Allowed || d.HTTPStatus != 401 {
		t.Fatalf("匿名账户统计应 401: %+v", d)
	}
	d := EvaluateAccountAnalytics(UserViewer("usr_owner", nil))
	if !d.Allowed || d.Cache != CachePrivateNoStore || d.Vary != VaryIdentity {
		t.Fatalf("登录账户统计应允许且 private,no-store: %+v", d)
	}
}
