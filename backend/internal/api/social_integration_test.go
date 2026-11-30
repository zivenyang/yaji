package api_test

import (
	"net/http"
	"testing"
)

func TestUserSpaceFollowAndFollowingFeed(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "关注目标作者")
	viewer := e.register(t, "关注者")
	admin := e.register(t, "社交管理员")
	e.promoteAdmin(t, admin)

	workID := owner.createWork("关注流作品", "site")
	version := owner.createVersion(workID, "1.0.0", "index.html", htmlDoc("关注流作品"))
	e.publishPublic(t, owner, admin, workID, version["id"].(string))

	// 未关注时，公开资料与关注流都应为空。
	profile := viewer.mustStatus(http.StatusOK, http.MethodGet, "/api/users/"+owner.userID, nil)
	if profile["followers"] != float64(0) || profile["following"] != float64(0) {
		t.Fatalf("初始社交计数错误: %+v", profile)
	}
	if profile["publicWorks"] != float64(1) || profile["followedByMe"] != false || profile["isSelf"] != false {
		t.Fatalf("初始用户资料错误: %+v", profile)
	}
	works := viewer.mustStatus(http.StatusOK, http.MethodGet, "/api/users/"+owner.userID+"/works", nil)
	if items, _ := works["items"].([]any); len(items) != 1 {
		t.Fatalf("用户公开作品数量错误: %+v", works)
	}
	following := viewer.mustStatus(http.StatusOK, http.MethodGet, "/api/works?view=following", nil)
	if items, _ := following["items"].([]any); len(items) != 0 {
		t.Fatalf("未关注时关注流应为空: %+v", following)
	}

	// 关注幂等、计数和 followedByMe 同步。
	follow := viewer.mustStatus(http.StatusOK, http.MethodPost, "/api/users/"+owner.userID+"/follow", map[string]any{})
	if follow["followed"] != true || follow["followers"] != float64(1) {
		t.Fatalf("关注结果错误: %+v", follow)
	}
	viewer.mustStatus(http.StatusOK, http.MethodPost, "/api/users/"+owner.userID+"/follow", map[string]any{})
	profile = viewer.mustStatus(http.StatusOK, http.MethodGet, "/api/users/"+owner.userID, nil)
	if profile["followers"] != float64(1) || profile["followedByMe"] != true {
		t.Fatalf("关注后资料错误: %+v", profile)
	}
	followingUsers := viewer.mustStatus(http.StatusOK, http.MethodGet, "/api/me/following", nil)
	if items, _ := followingUsers["items"].([]any); len(items) != 1 || items[0].(map[string]any)["username"] != owner.username {
		t.Fatalf("关注用户列表错误: %+v", followingUsers)
	}
	following = viewer.mustStatus(http.StatusOK, http.MethodGet, "/api/works?view=following", nil)
	items, _ := following["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("关注流作品数量错误: %+v", following)
	}
	card, _ := items[0].(map[string]any)
	if card["title"] != "关注流作品" {
		t.Fatalf("关注流返回了错误作品: %+v", card)
	}

	// 访客不可查看关注流，也不能自关注。
	anon := e.newClient()
	anon.t = t
	if status, _, _ := anon.json(http.MethodGet, "/api/works?view=following", nil, nil); status != http.StatusUnauthorized {
		t.Fatalf("访客关注流应为 401，实际 %d", status)
	}
	if status, _, _ := anon.json(http.MethodGet, "/api/me/following", nil, nil); status != http.StatusUnauthorized {
		t.Fatalf("访客关注列表应为 401，实际 %d", status)
	}
	owner.mustStatus(http.StatusBadRequest, http.MethodPost, "/api/users/"+owner.userID+"/follow", map[string]any{})

	// 取关幂等，关注流和计数归零。
	unfollow := viewer.mustStatus(http.StatusOK, http.MethodDelete, "/api/users/"+owner.userID+"/follow", nil)
	if unfollow["followed"] != false || unfollow["followers"] != float64(0) {
		t.Fatalf("取关结果错误: %+v", unfollow)
	}
	following = viewer.mustStatus(http.StatusOK, http.MethodGet, "/api/works?view=following", nil)
	if items, _ := following["items"].([]any); len(items) != 0 {
		t.Fatalf("取关后关注流应为空: %+v", following)
	}
	followingUsers = viewer.mustStatus(http.StatusOK, http.MethodGet, "/api/me/following", nil)
	if items, _ := followingUsers["items"].([]any); len(items) != 0 {
		t.Fatalf("取关后关注列表应为空: %+v", followingUsers)
	}
}
