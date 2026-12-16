package api_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"yaji/internal/notifications"
)

func TestCommunityReleases(t *testing.T) {
	e := getEnv(t)
	type obj = map[string]any
	ctx := context.Background()
	const inbox = "/api/me/notifications"
	const prefs = inbox + "/preferences"
	owner, author, fan, follower := e.register(t, "原作作者"), e.register(t, "衍生作者"), e.register(t, "读者"), e.register(t, "关注者")
	token, _, _ := oauthFlowMCP(t, author, "http://127.0.0.1:53682/social", "yaji:read yaji:publish")
	ownerToken, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/social", "yaji:read yaji:publish")
	create := func(tok, work, ver, kind, src string) string {
		t.Helper()
		decl := obj{"capability": obj{"task": "写作", "input": "材料", "output": "标题", "usage": "拟题"}}
		if src != "" {
			decl = obj{"relations": []obj{{"kind": kind, "versionId": src}}}
		}
		bad, res := mcpCallTool(t, e.origin, tok, "yaji_create_version", obj{"workId": work, "semver": ver, "creation": decl, "files": []obj{{"path": "prompt.md", "content": "写三个标题。" + ver}}}, "")
		if bad {
			t.Fatal(res)
		}
		return mcpObject(t, res)["version"].(obj)["id"].(string)
	}
	check := func(c *testClient, kinds ...string) []any {
		t.Helper()
		page := c.mustStatus(200, "GET", inbox+"?unreadOnly=1", nil)
		items := page["items"].([]any)
		if len(items) != len(kinds) || page["unreadCount"] != float64(len(kinds)) {
			t.Fatalf("want %v, got %+v", kinds, page)
		}
		for i, k := range kinds {
			if items[i].(obj)["type"] != k {
				t.Fatal(page)
			}
		}
		return items
	}
	const first, related, followed = "first_reuse", "related_release", "followed_release"
	source := owner.createWork("旅行记事", "prompt")
	v1 := create(ownerToken, source, "1.0.0", "", "")
	e.publishPublic(t, owner, nil, source, v1)
	self := owner.createWork("作者自己的作品", "prompt")
	e.publishPublic(t, owner, nil, self, create(ownerToken, self, "1.0.0", "created_with", v1))
	follow := "/api/users/" + author.userID + "/follow"
	bookmark := "/api/works/" + source + "/bookmark"
	likes := "/api/works/" + source + "/likes"
	fan.mustStatus(200, "PUT", bookmark, nil)
	fan.mustStatus(200, "POST", likes, nil)
	dep := author.createWork("依赖", "prompt")
	e.publishPublic(t, author, nil, dep, create(token, dep, "1.0.0", "depends_on", v1))
	for _, c := range []*testClient{owner, fan, follower} {
		c.mustStatus(200, "POST", follow, nil)
		check(c)
	}
	work := author.createWork("河畔记事", "prompt")
	r1 := create(token, work, "1.0.0", "derived_from", v1)
	author.publish(work, r1)
	check(owner)
	check(fan)
	check(follower)
	publish := func(visibility string) {
		t.Helper()
		author.mustStatus(200, "PATCH", "/api/works/"+work, obj{"visibility": visibility})
	}
	publish("public")
	a := check(owner, first)[0].(obj)
	if a["community"].(obj)["source"].(obj)["versionId"] != v1 || a["community"].(obj)["result"].(obj)["versionId"] != r1 {
		t.Fatal(a)
	}
	check(author)
	check(follower, followed)
	check(fan, related)
	agentInbox := func(want int) {
		t.Helper()
		bad, out := mcpCallTool(t, e.origin, ownerToken, "yaji_list_notifications", obj{"unreadOnly": true}, "repeat-inbox")
		if bad || len(mcpObject(t, out)["items"].([]any)) != want {
			t.Fatal(out)
		}
	}
	agentInbox(1)
	author.publish(work, create(token, work, "1.1.0", "created_with", v1))
	check(owner, first)
	check(fan, related)
	check(follower, followed)
	publish("private")
	check(owner)
	check(fan)
	check(follower)
	agentInbox(0)
	if x := owner.mustStatus(200, "POST", inbox+"/read", obj{"all": true}); x["updated"] != float64(0) {
		t.Fatal(x)
	}
	publish("public")
	check(owner, first)
	check(fan, related)
	check(follower, followed)
	fan.mustStatus(200, "PUT", bookmark, nil)
	fan.mustStatus(200, "POST", likes, nil)
	check(fan, related)
	fan.mustStatus(200, "DELETE", bookmark, nil)
	check(fan)
	fan.mustStatus(200, "PUT", bookmark, nil)
	check(fan)
	follower.mustStatus(200, "DELETE", follow, nil)
	check(follower)
	follower.mustStatus(200, "POST", follow, nil)
	check(follower)
	owner.mustStatus(200, "PATCH", "/api/works/"+source, obj{"visibility": "private"})
	check(owner)
	owner.mustStatus(200, "PATCH", "/api/works/"+source, obj{"visibility": "public"})
	check(owner, first)
	for _, bad := range []obj{{}, {"muted": []string{"takedown"}}, {"muted": []string{first, first}}, {"muted": []string{followed}, "other": true}} {
		fan.mustStatus(400, "PUT", prefs, bad)
	}
	fan.mustStatus(200, "PUT", prefs, obj{"muted": []string{related, followed}})
	if v := fan.mustStatus(200, "GET", prefs, nil); len(v["muted"].([]any)) != 2 {
		t.Fatal(v)
	}
	if v := owner.mustStatus(200, "GET", prefs, nil); len(v["muted"].([]any)) != 0 {
		t.Fatal(v)
	}
	// Additional works have a separate mute. Changing a preference does not
	// remove the earlier milestone, or replay credits earned while muted.
	owner.mustStatus(200, "PUT", prefs, obj{"muted": []string{notifications.TypeNewReuse}})
	// A new fixed version of an existing public work adds a first creative edge.
	author.publish(dep, create(token, dep, "1.1.0", "showcase_of", v1))
	check(fan)
	check(owner, first)
	check(follower)
	fan.mustStatus(200, "PUT", prefs, obj{"muted": []string{}})
	owner.mustStatus(200, "PUT", prefs, obj{"muted": []string{}})
	check(owner, first)
	other := author.createWork("又一件新作", "prompt")
	e.publishPublic(t, author, nil, other, create(token, other, "1.0.0", "created_with", v1))
	check(fan, related)
	check(owner, notifications.TypeNewReuse, first)
	check(follower, followed)
	// Walk past a full raw page of inaccessible entries. The cursor must not skip the last visible item.
	if _, err := e.store.Exec(ctx, `insert into notifications(id,user_id,type,work_id,payload,created_at)
        select 'hidden_'||$1::text||i,$1,'related_release',$2,'{}',now() from generate_series(1,102)i`, owner.userID, work); err != nil {
		t.Fatal(err)
	}
	p := owner.mustStatus(200, "GET", inbox+"?limit=1", nil)
	if len(p["items"].([]any)) != 1 || p["nextCursor"] == "" || p["unreadCount"] != float64(2) {
		t.Fatal(p)
	}
	p = owner.mustStatus(200, "GET", inbox+"?limit=1&cursor="+p["nextCursor"].(string), nil)
	if p["nextCursor"] != "" || len(p["items"].([]any)) != 1 || p["items"].([]any)[0].(obj)["id"] != a["id"] {
		t.Fatal(p)
	}
	if v := owner.mustStatus(200, "POST", inbox+"/read", obj{"all": true}); v["updated"] != float64(2) || v["unreadCount"] != float64(0) {
		t.Fatal(v)
	}
}

func TestCommunityApprovalAndOutbox(t *testing.T) {
	e := getEnv(t)
	e.setPublishReview(t, "manual")
	ctx := context.Background()
	type obj = map[string]any
	author, fan, admin := e.register(t, "主理人"), e.register(t, "关心的人"), e.register(t, "审批管理员")
	e.promoteAdmin(t, admin)
	fan.mustStatus(200, "POST", "/api/users/"+author.userID+"/follow", nil)
	work := author.createWork("画展", "site")
	v := author.createVersion(work, "v1.0.0", "index.html", htmlDoc("画展"))["id"].(string)
	author.confirmVersionLegal(work, v)
	author.publish(work, v)
	count := func(n int) {
		t.Helper()
		out := fan.mustStatus(200, "GET", "/api/me/notifications", nil)
		if out["unreadCount"] != float64(n) {
			t.Fatal(out)
		}
	}
	rollback := errors.New("rollback")
	err := e.store.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `update works set visibility='public',ever_public=true where id=$1`, work); err != nil {
			return err
		}
		if err := notifications.Announce(ctx, tx, work, ""); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `select count(*) from notification_outbox where work_id=$1`, work).Scan(&n); err != nil || n != 1 {
			t.Fatal(n, err)
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	count(0)
	res := author.mustStatus(202, "PATCH", "/api/works/"+work, obj{"visibility": "public"})
	count(0)
	admin.mustStatus(200, "POST", "/api/approvals/"+res["approvalId"].(string)+"/approve", obj{"reason": "同意公开样例"})
	count(1)
	if err := notifications.Enqueue(ctx, e.store, notifications.Event{Type: notifications.TypeFollowedRelease, UserID: fan.userID, WorkID: &work, ActorID: &author.userID, Payload: obj{"versionId": v}, DedupeKey: "delayed"}); err != nil {
		t.Fatal(err)
	}
	if err := notifications.SetMuted(ctx, e.store, fan.userID, []string{notifications.TypeFollowedRelease}); err != nil {
		t.Fatal(err)
	}
	count(1)
	var status string
	if err := e.store.QueryRow(ctx, `select status from notification_outbox where user_id=$1 and dedupe_key='delayed'`, fan.userID).Scan(&status); err != nil || status != "suppressed" {
		t.Fatal(status, err)
	}
}
