package api

import (
	"testing"

	"yaji/internal/auth"
	"yaji/internal/model"
)

func statsWork(showInstall bool) *model.Work {
	return &model.Work{
		ID: "wk_1", OwnerID: "usr_owner", Visibility: "public", ModerationState: "clear",
		ShowInstallCount: showInstall, InstallCount: 42, ViewCount: 7,
	}
}

func TestWorkStatsVisibilityMatrix(t *testing.T) {
	work := statsWork(true)
	counts := workStatsCounts{Likes: 3, Bookmarks: 2, Forks: 1, Comments: 4}
	guest := buildWorkStats(work, false, counts)
	if guest.Installs == nil || *guest.Installs != 42 {
		t.Fatalf("公开安装量应可见：%+v", guest)
	}
	if guest.Views == nil || *guest.Views != 7 {
		t.Fatalf("浏览量应对公开访客可见：%+v", guest)
	}
	if guest.Comments != 4 {
		t.Fatalf("讨论计数应返回：%+v", guest)
	}
	if !guest.InstallCountVisible {
		t.Fatalf("installCountVisible 应为 true")
	}

	owner := buildWorkStats(work, true, counts)
	if owner.Views == nil || *owner.Views != 7 || owner.Installs == nil || *owner.Installs != 42 {
		t.Fatalf("所有者应可见 views/installs：%+v", owner)
	}

	// 作者关闭公开安装量：非特权读者看不到数值，所有者仍可见。
	privateWork := statsWork(false)
	guest = buildWorkStats(privateWork, false, counts)
	if guest.Installs != nil || guest.InstallCountVisible {
		t.Fatalf("关闭公开安装量后非特权读者应看不到：%+v", guest)
	}
	owner = buildWorkStats(privateWork, true, counts)
	if owner.Installs == nil || *owner.Installs != 42 || !owner.InstallCountVisible {
		t.Fatalf("所有者应仍可见安装量：%+v", owner)
	}
}

func TestCommentCountScope(t *testing.T) {
	if include, public := commentCountScope(false, true); include || !public {
		t.Fatalf("公开作品/公开 Issues 应只计 public：include=%v public=%v", include, public)
	}
	if include, public := commentCountScope(true, true); !include || public {
		t.Fatalf("owner/admin 应计所有可见 Issue：include=%v public=%v", include, public)
	}
	if include, public := commentCountScope(false, false); include || public {
		t.Fatalf("内部/私有作品不应给公开访客计数：include=%v public=%v", include, public)
	}
}

func TestWorkStatsPrivileged(t *testing.T) {
	work := statsWork(true)
	owner := &auth.Actor{User: model.User{ID: "usr_owner", Role: "member"}}
	admin := &auth.Actor{User: model.User{ID: "usr_admin", Role: "admin"}}
	stranger := &auth.Actor{User: model.User{ID: "usr_other", Role: "member"}}
	if !workStatsPrivileged(owner, work) || !workStatsPrivileged(admin, work) {
		t.Fatalf("所有者/管理员应可看浏览量")
	}
	if workStatsPrivileged(stranger, work) || workStatsPrivileged(nil, work) {
		t.Fatalf("普通读者/匿名不应可看浏览量")
	}
	if workStatsPrivileged(owner, nil) {
		t.Fatalf("nil 作品不应判定为特权")
	}
}
