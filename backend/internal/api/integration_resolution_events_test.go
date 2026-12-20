package api_test

import (
	"slices"
	"testing"
	"time"

	"yaji/internal/issues"
	"yaji/internal/notifications"
	"yaji/internal/topics"
)

// Keep the reporter and the topic starter distinct to exercise both delivery paths.
type resolutionFixture struct {
	env                      *testEnv
	owner, reporter, starter *testClient
	work, issue, path, fix   string
}

func newResolutionFixture(t *testing.T) resolutionFixture {
	t.Helper()
	type obj = map[string]any
	e := getEnv(t)
	owner, reporter, starter := e.register(t, "维护者"), e.register(t, "反馈人"), e.register(t, "发起人")
	work := owner.createWork("修复回告", "site")
	original := owner.createVersion(work, "1.0.0", "index.html", htmlDoc("original"))["id"].(string)
	e.publishPublic(t, owner, nil, work, original)
	fix := owner.createVersion(work, "1.0.1", "index.html", htmlDoc("fix"))["id"].(string)
	owner.confirmVersionLegal(work, fix)
	owner.publish(work, fix)
	path := "/api/works/" + work
	issue := reporter.mustStatus(201, "POST", path+"/issues", obj{"title": "补全负责人", "versionContextId": original, "visibility": "public"})["issue"].(obj)
	topic := starter.mustStatus(201, "POST", path+"/topics", obj{"body": "请跟进"})["topic"].(obj)["id"].(string)
	status, result, _ := owner.json("POST", "/api/topics/"+topic+"/issues", obj{
		"action": "link", "confirmed": true, "number": issue["number"], "issueId": issue["id"],
	}, map[string]string{"Idempotency-Key": "link-" + topic})
	if status != 200 {
		t.Fatal(status, result)
	}
	return resolutionFixture{e, owner, reporter, starter, work, issue["id"].(string), path + "/issues/1", fix}
}

func TestResolutionPatchRecipients(t *testing.T) {
	type obj = map[string]any
	f := newResolutionFixture(t)
	previous, next := f.env.register(t, "原指派人"), f.env.register(t, "新指派人")
	// Assignment and resolution are separate notices with no guaranteed order.
	checkAssigned := func(c *testClient, kind string) {
		t.Helper()
		page := c.mustStatus(200, "GET", discussionInbox+"?unreadOnly=1", nil)
		var kinds []string
		for _, item := range page["items"].([]any) {
			kinds = append(kinds, item.(obj)["type"].(string))
		}
		slices.Sort(kinds)
		if !slices.Equal(kinds, []string{"issue_assigned", kind}) {
			t.Fatal(kinds)
		}
		c.mustStatus(200, "POST", discussionInbox+"/read", obj{"all": true})
	}
	f.owner.mustStatus(200, "PATCH", f.path, obj{"state": "closed", "stateReason": "completed", "assignees": []string{previous.userID}})
	checkAssigned(previous, "issue_closed")
	f.owner.mustStatus(200, "PATCH", f.path, obj{"assignees": []string{next.userID}, "fixedVersionId": f.fix})
	discussionNotices(t, previous)
	checkAssigned(next, "issue_fixed")
	discussionNotices(t, f.starter, "topic_resolved")
	f.starter.mustStatus(200, "POST", discussionInbox+"/read", obj{"all": true})

	f.owner.mustStatus(200, "PATCH", f.path, obj{"state": "open", "visibility": "internal"})
	f.owner.mustStatus(200, "PATCH", f.path, obj{"state": "closed", "stateReason": "completed", "fixedVersionId": f.fix, "visibility": "public"})
	discussionNotices(t, f.starter, "topic_resolved")
	discussionNotices(t, next, "issue_closed")
	discussionNotices(t, previous)

	// Closing and deleting together must not even enqueue an intermediate resolution.
	f.owner.mustStatus(200, "PATCH", f.path, obj{"state": "open"})
	queued := func() int {
		t.Helper()
		var count int
		if err := f.env.store.QueryRow(t.Context(), "select count(*) from notification_outbox where issue_id=$1", f.issue).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	before := queued()
	out := f.owner.mustStatus(200, "PATCH", f.path, obj{"state": "closed", "stateReason": "completed", "fixedVersionId": f.fix, "deleted": true})
	if out["deleted"] != true || queued() != before {
		t.Fatal("删除操作产生了中间状态的回告", out)
	}
	discussionNotices(t, f.starter)
	discussionNotices(t, f.reporter)
}

func TestFixNotificationRevisions(t *testing.T) {
	type obj = map[string]any
	f := newResolutionFixture(t)
	other := f.owner.createVersion(f.work, "1.0.2", "index.html", htmlDoc("other"))["id"].(string)
	f.owner.confirmVersionLegal(f.work, other)
	f.owner.publish(f.work, other)
	f.owner.mustStatus(200, "PATCH", f.path, obj{"state": "closed", "stateReason": "completed"})
	f.reporter.mustStatus(200, "POST", discussionInbox+"/read", obj{"all": true})
	expectFix := func(version string) {
		t.Helper()
		for recipient, kind := range map[*testClient]string{f.starter: "topic_resolved", f.reporter: "issue_fixed"} {
			item := discussionNotices(t, recipient, kind)[0].(obj)
			if item["payload"].(obj)["versionId"] != version {
				t.Fatal(item)
			}
			recipient.mustStatus(200, "POST", discussionInbox+"/read", obj{"all": true})
		}
	}
	// Replaying the first A after B must not reapply A or create another notice.
	setFirst := func() string {
		t.Helper()
		status, out, _ := f.owner.json("PATCH", f.path, obj{"fixedVersionId": f.fix}, map[string]string{"Idempotency-Key": "initial-fix"})
		op, _ := out["operationId"].(string)
		if status != 200 || op == "" {
			t.Fatal(status, out)
		}
		return op
	}
	initial := setFirst()
	expectFix(f.fix)
	f.owner.mustStatus(200, "PATCH", f.path, obj{"fixedVersionId": other})
	expectFix(other)
	if setFirst() != initial || f.owner.mustStatus(200, "GET", f.path, nil)["fix"].(obj)["versionId"] != other {
		t.Fatal("同键重放改变了操作编号或当前修复版")
	}
	discussionNotices(t, f.reporter)
	discussionNotices(t, f.starter)
	// A new change back to A has its own unread notice, a no-op does not.
	f.owner.mustStatus(200, "PATCH", f.path, obj{"fixedVersionId": f.fix})
	expectFix(f.fix)
	f.owner.mustStatus(200, "PATCH", f.path, obj{"fixedVersionId": f.fix})
	discussionNotices(t, f.reporter)
	discussionNotices(t, f.starter)

	// Exercise delayed delivery: both enqueued events name the same version.
	// Only the event after the last clear is still valid.
	ctx := t.Context()
	svc := issues.New(f.env.store)
	for _, version := range []string{"", f.fix, "", f.fix} {
		if _, err := svc.SetFixedVersion(ctx, f.issue, f.owner.userID, version, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
	}
	if sent, failed, err := notifications.Dispatch(ctx, f.env.store, 50); err != nil || failed != 0 || sent != 2 {
		t.Fatal(sent, failed, err)
	}
	var suppressed int
	if err := f.env.store.QueryRow(ctx, "select count(*) from notification_outbox where issue_id=$1 and status='suppressed'", f.issue).Scan(&suppressed); err != nil || suppressed != 2 {
		t.Fatal(err, suppressed)
	}
	expectFix(f.fix)
}

func TestResolutionEventIdentity(t *testing.T) {
	type obj = map[string]any
	f := newResolutionFixture(t)
	ctx := t.Context()
	svc := issues.New(f.env.store)
	// Use a single application timestamp ahead of PostgreSQL for both closures.
	now := time.Now().UTC().Add(time.Minute)
	resolve := func() {
		t.Helper()
		if _, err := svc.ResolveIssue(ctx, issues.ResolveIssueInput{WorkID: f.work, IssueID: f.issue, ActorID: f.owner.userID, FixedVersionID: f.fix, Now: now}); err != nil {
			t.Fatal(err)
		}
		if sent, failed, err := notifications.Dispatch(ctx, f.env.store, 50); err != nil || failed != 0 || sent != 2 {
			t.Fatal(sent, failed, err)
		}
	}
	resolve()
	first := discussionNotices(t, f.reporter, "issue_closed")[0].(obj)
	if first["payload"].(obj)["versionId"] != f.fix {
		t.Fatal(first)
	}
	oldTopic := discussionNotices(t, f.starter, "topic_resolved")[0].(obj)
	if _, err := svc.ChangeState(ctx, issues.StateChangeInput{IssueID: f.issue, ActorID: f.owner.userID, IsOwner: true, Target: issues.StateOpen, Now: now}); err != nil {
		t.Fatal(err)
	}
	discussionNotices(t, f.starter)
	resolve()
	if item := discussionNotices(t, f.starter, "topic_resolved")[0].(obj); item["id"] == oldTopic["id"] {
		t.Fatal("重开后恢复了上一轮回告")
	}
	for _, raw := range discussionNotices(t, f.reporter, "issue_closed", "issue_closed") {
		item := raw.(obj)
		version := item["payload"].(obj)["versionId"]
		if (item["id"] == first["id"] && version != nil) || (item["id"] != first["id"] && version != f.fix) {
			t.Fatal(item)
		}
	}
}

func TestTopicReplyParticipantOrder(t *testing.T) {
	type obj = map[string]any
	e := getEnv(t)
	owner, member := e.register(t, "发起人"), e.register(t, "参与人")
	work := owner.createWork("回复顺序", "site")
	version := owner.createVersion(work, "1.0.0", "index.html", htmlDoc("topic"))["id"].(string)
	e.publishPublic(t, owner, nil, work, version)
	topic := owner.mustStatus(201, "POST", "/api/works/"+work+"/topics", obj{"body": "讨论"})["topic"].(obj)["id"].(string)
	ctx := t.Context()
	svc := topics.New(e.store)
	now := time.Now().UTC()
	reply := func(c *testClient, at time.Time) string {
		t.Helper()
		result, err := svc.AddReply(ctx, topics.ReplyInput{TopicID: topic, AuthorID: c.userID, Body: "参与讨论", Now: at})
		if err != nil {
			t.Fatal(err)
		}
		return result.ID
	}
	// A participant can have a later timestamp than the reply they preceded.
	first := reply(member, now.Add(time.Minute))
	second := reply(owner, now)
	if _, failed, err := notifications.Dispatch(ctx, e.store, 50); err != nil || failed != 0 {
		t.Fatal(err, failed)
	}
	if notice := discussionNotices(t, member, "topic_reply")[0].(obj); notice["payload"].(obj)["replyId"] != second {
		t.Fatal(notice)
	}
	if err := svc.DeleteReply(ctx, topic, first, owner.userID, "移除先前的参与记录", now); err != nil {
		t.Fatal(err)
	}
	discussionNotices(t, member)
	reply(member, now.Add(-time.Minute))
	discussionNotices(t, member) // A later reply cannot restore prior participation.
}
