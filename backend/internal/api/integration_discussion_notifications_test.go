package api_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"yaji/internal/notifications"
	"yaji/internal/topics"
)

const discussionInbox = "/api/me/notifications"

func discussionNotices(t *testing.T, c *testClient, types ...string) []any {
	t.Helper()
	page := c.mustStatus(200, "GET", discussionInbox+"?unreadOnly=1", nil)
	items := page["items"].([]any)
	if len(items) != len(types) || page["unreadCount"] != float64(len(types)) {
		t.Fatalf("want %v, got %+v", types, page)
	}
	for i, typ := range types {
		if items[i].(map[string]any)["type"] != typ {
			t.Fatalf("want %v, got %+v", types, items)
		}
	}
	return items
}

func TestTopicReplyNotifications(t *testing.T) {
	type obj = map[string]any
	e := getEnv(t)
	owner := e.register(t, "作品作者")
	author := e.register(t, "发起人")
	member := e.register(t, "参与人")
	admin := e.register(t, "管理员")
	e.promoteAdmin(t, admin)
	work := owner.createWork("讨论提醒", "site")
	v := owner.createVersion(work, "1.0.0", "index.html", htmlDoc("one"))["id"].(string)
	e.publishPublic(t, owner, nil, work, v)
	tID := author.mustStatus(201, "POST", "/api/works/"+work+"/topics", obj{"body": "不应转发的话题文本"})["topic"].(obj)["id"].(string)
	discussionNotices(t, owner)
	member.mustStatus(200, "PUT", discussionInbox+"/preferences", obj{"muted": []string{"topic_reply"}})
	respond := func(c *testClient) string {
		t.Helper()
		return c.mustStatus(201, "POST", "/api/topics/"+tID+"/replies", obj{"body": "不应转发的回复文本"})["reply"].(obj)["id"].(string)
	}
	first := respond(member)
	discussionNotices(t, member)
	received := discussionNotices(t, owner, "topic_reply")[0].(obj)
	if p := received["payload"].(obj); p["topicId"] != tID || p["replyId"] != first || p["actorDisplayName"] != "参与人" || len(p) != 3 {
		t.Fatal(received)
	}
	respond(owner)
	discussionNotices(t, member) // mute while the event was created
	member.mustStatus(200, "PUT", discussionInbox+"/preferences", obj{"muted": []string{}})
	discussionNotices(t, member)
	reply := respond(author)
	discussionNotices(t, author, "topic_reply", "topic_reply")
	discussionNotices(t, owner, "topic_reply", "topic_reply") // owner also replied
	discussionNotices(t, member, "topic_reply")
	var bad int
	if err := e.store.QueryRow(t.Context(), `select count(*) from notification_outbox where type='topic_reply' and (payload::text like '%不应转发%' or payload ? 'actorDisplayName' or payload ? 'title')`).Scan(&bad); err != nil || bad != 0 {
		t.Fatal(bad, err)
	}
	admin.mustStatus(200, "DELETE", "/api/admin/topics/"+tID+"/replies/"+reply, obj{"reason": "删除后不能继续看到该提醒"})
	discussionNotices(t, member)
	discussionNotices(t, owner, "topic_reply")
	admin.mustStatus(200, "POST", "/api/admin/topics/"+tID+"/moderate", obj{"action": "hide", "reason": "隐藏话题后清理可见提醒"})
	discussionNotices(t, owner) // governance read must not keep an inbox entry visible
	discussionNotices(t, author)
	if got := owner.mustStatus(200, "POST", discussionInbox+"/read", obj{"ids": []any{received["id"]}}); got["updated"] != float64(0) {
		t.Fatal(got)
	}
	admin.mustStatus(200, "POST", "/api/admin/topics/"+tID+"/moderate", obj{"action": "unhide", "reason": "恢复后旧读状态保留"})
	discussionNotices(t, owner, "topic_reply")
	owner.mustStatus(200, "PATCH", "/api/works/"+work, obj{"visibility": "private"})
	discussionNotices(t, author)
	discussionNotices(t, owner)
}

func TestTopicResolutionNotifications(t *testing.T) {
	type obj = map[string]any
	e := getEnv(t)
	owner := e.register(t, "维护者")
	reporter := e.register(t, "反馈人")
	author := e.register(t, "话题发起者")
	e.promoteAdmin(t, author) // admin access must never broaden the topic notification surface
	muted := e.register(t, "静音用户")
	muted.mustStatus(200, "PUT", discussionInbox+"/preferences", obj{"muted": []string{"topic_resolved"}})
	work := owner.createWork("回告测试", "site")
	path := "/api/works/" + work
	first := owner.createVersion(work, "1.0.0", "index.html", htmlDoc("old"))["id"].(string)
	e.publishPublic(t, owner, nil, work, first)
	fix := owner.createVersion(work, "1.0.1", "index.html", htmlDoc("new"))["id"].(string)
	owner.confirmVersionLegal(work, fix)
	owner.publish(work, fix)
	open := func() obj {
		t.Helper()
		return reporter.mustStatus(201, "POST", path+"/issues", obj{"title": "不可转发标题", "body": "不可转发正文", "versionContextId": first, "visibility": "public"})["issue"].(obj)
	}
	topic := func(c *testClient, issue obj) string {
		t.Helper()
		id := c.mustStatus(201, "POST", path+"/topics", obj{"body": "不可转发话题"})["topic"].(obj)["id"].(string)
		status, out, _ := owner.json("POST", "/api/topics/"+id+"/issues", obj{"action": "link", "confirmed": true, "number": issue["number"], "issueId": issue["id"]}, map[string]string{"Idempotency-Key": "link-" + id})
		if status < 200 || status >= 300 {
			t.Fatal(out)
		}
		return id
	}
	issue := open()
	firstTopic := topic(author, issue)
	secondTopic := topic(author, issue)
	topic(muted, issue)
	topic(reporter, issue)
	discussionNotices(t, author)
	owner.mustStatus(200, "PATCH", path+"/issues/1", obj{"state": "closed", "stateReason": "completed", "fixedVersionId": fix})
	discussionNotices(t, muted)
	notice := discussionNotices(t, author, "topic_resolved")[0].(obj)
	payload := notice["payload"].(obj)
	if notice["issueId"] != issue["id"] || (payload["topicId"] != firstTopic && payload["topicId"] != secondTopic) || payload["versionId"] != fix || payload["semver"] != "1.0.1" || payload["issueNumber"] != issue["number"] {
		t.Fatal(notice)
	}
	if serialized, _ := json.Marshal(notice); strings.Contains(string(serialized), "不可转发") {
		t.Fatal(notice)
	}
	if v := discussionNotices(t, reporter, "issue_closed")[0].(obj)["payload"].(obj); v["versionId"] != fix || v["semver"] != "1.0.1" {
		t.Fatal(v)
	}
	owner.mustStatus(200, "PATCH", path+"/issues/1", obj{"visibility": "internal"})
	discussionNotices(t, author)
	if got := author.mustStatus(200, "POST", discussionInbox+"/read", obj{"all": true}); got["updated"] != float64(0) {
		t.Fatal(got)
	}
	owner.mustStatus(200, "PATCH", path+"/issues/1", obj{"visibility": "public"})
	discussionNotices(t, author, "topic_resolved")
	// Unlinking invalidates an old notice, and a later link must not resurrect it.
	for _, action := range []string{"unlink", "link"} {
		status, out, _ := owner.json("POST", "/api/topics/"+payload["topicId"].(string)+"/issues", obj{"action": action, "confirmed": true, "number": issue["number"], "issueId": issue["id"]}, map[string]string{"Idempotency-Key": "change-topic-" + action})
		if status < 200 || status >= 300 {
			t.Fatal(out)
		}
		discussionNotices(t, author)
	}
	owner.mustStatus(200, "PATCH", path+"/issues/1", obj{"state": "open"})
	discussionNotices(t, author)
	if v := discussionNotices(t, reporter, "issue_closed")[0].(obj)["payload"].(obj); v["versionId"] != nil {
		t.Fatal(v)
	}
	reporter.mustStatus(200, "POST", discussionInbox+"/read", obj{"all": true})
	second := open()
	topic(author, second)
	issuePath := fmt.Sprintf("%s/issues/%.0f", path, second["number"])
	owner.mustStatus(200, "PATCH", issuePath, obj{"state": "closed", "stateReason": "completed"})
	discussionNotices(t, author) // no implied fix without a version
	discussionNotices(t, reporter, "issue_closed")
	reporter.mustStatus(200, "POST", discussionInbox+"/read", obj{"all": true})
	for range 2 {
		owner.mustStatus(200, "PATCH", issuePath, obj{"fixedVersionId": fix})
	}
	discussionNotices(t, author, "topic_resolved")
	if v := discussionNotices(t, reporter, "issue_fixed")[0].(obj)["payload"].(obj); v["versionId"] != fix {
		t.Fatal(v)
	}
	owner.mustStatus(200, "POST", path+"/versions/"+fix+"/withdraw", obj{"reason": "撤回后不能展示修复链接"})
	discussionNotices(t, reporter)
	discussionNotices(t, author)
}

func TestDeferredTopicReplySuppression(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "作者")
	writer := e.register(t, "发言者")
	work := owner.createWork("延迟投递", "site")
	v := owner.createVersion(work, "1.0.0", "index.html", htmlDoc("delayed"))["id"].(string)
	e.publishPublic(t, owner, nil, work, v)
	svc := topics.New(e.store)
	ctx := t.Context()
	topic, err := svc.Create(ctx, topics.CreateInput{WorkID: work, AuthorID: owner.userID, Body: "过期话题", Now: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	reply, err := svc.AddReply(ctx, topics.ReplyInput{TopicID: topic.ID, AuthorID: writer.userID, Body: "投递前被删除", Now: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteReply(ctx, topic.ID, reply.ID, owner.userID, "过期信息", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if sent, failed, err := notifications.Dispatch(ctx, e.store, 50); err != nil || sent != 0 || failed != 0 {
		t.Fatal(sent, failed, err)
	}
	var status string
	if err := e.store.QueryRow(ctx, `select status from notification_outbox where user_id=$1 and payload->>'replyId'=$2`, owner.userID, reply.ID).Scan(&status); err != nil || status != "suppressed" {
		t.Fatal(err, status)
	}
	discussionNotices(t, owner)
}
