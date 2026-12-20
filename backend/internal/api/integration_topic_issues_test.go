package api_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// Follow the same public thread through HTTP and MCP, including an audience
// change, a duplicate request, closure, and loss of the public fixed version.
func TestTopicIssueHandoff(t *testing.T) {
	type obj = map[string]any
	e := getEnv(t)
	owner := e.register(t, "话题维护者")
	author := e.register(t, "讨论人")
	moderator := e.register(t, "治理管理员")
	e.promoteAdmin(t, moderator)
	anon := e.newClient()
	anon.t = t
	full, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/community", "yaji:read yaji:publish yaji:feedback yaji:social")
	manage, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/link", "yaji:read yaji:publish")
	createWork := func(title string) (string, string) {
		t.Helper()
		wid := owner.createWork(title, "site")
		vid := owner.createVersion(wid, "1.0.0", "index.html", htmlDoc("1"))["id"].(string)
		e.publishPublic(t, owner, nil, wid, vid)
		return wid, vid
	}
	wid, vid := createWork("待跟进作品")
	other, otherVersion := createWork("另一个作品")
	wrong := author.mustStatus(201, "POST", "/api/works/"+other+"/issues", obj{"visibility": "public", "title": "同号问题"})["issue"].(obj)
	path := "/api/works/" + wid
	topic := author.mustStatus(201, "POST", path+"/topics", obj{"body": "只属于讨论的正文"})["topic"].(obj)
	id := topic["id"].(string)
	url := "/api/topics/" + id
	create := obj{"confirmed": true, "action": "create", "title": "补上负责人", "versionContextId": vid}
	send := func(c *testClient, in obj, key string, want int) obj {
		t.Helper()
		status, out, _ := c.json("POST", url+"/issues", in, map[string]string{"Idempotency-Key": key})
		if status != want {
			t.Fatalf("want %d, got %d: %v", want, status, out)
		}
		return out
	}
	links := func(c *testClient, count int) []any {
		t.Helper()
		out := c.mustStatus(200, "GET", url, nil)
		items := out["linkedIssues"].([]any)
		if len(items) != count || out["topic"].(obj)["body"] != topic["body"] {
			t.Fatal(out)
		}
		return items
	}
	if got := owner.mustStatus(200, "GET", url, nil); got["canManageIssues"] != true {
		t.Fatal(got)
	}
	if got := anon.mustStatus(200, "GET", url, nil); got["canManageIssues"] != false {
		t.Fatal(got)
	}
	send(owner, create, "", 400)
	send(author, create, "author-key", 403)
	send(moderator, create, "moderator-key", 403)
	send(owner, obj{"action": "create", "title": "没有确认"}, "no-confirm", 400)
	send(owner, obj{"action": "create", "confirmed": true, "title": "版本不匹配", "versionContextId": otherVersion}, "not-our-version", 404)
	draft := owner.createVersion(wid, "1.0.1", "index.html", htmlDoc("2"))["id"].(string)
	send(owner, obj{"action": "create", "confirmed": true, "title": "私稿不应暴露", "versionContextId": draft}, "not-published", 404)
	links(anon, 0)
	httpReceipt := send(owner, create, "reviewed-create", 201)
	if httpReceipt["number"] != float64(1) || httpReceipt["workId"] != wid || httpReceipt["topicId"] != id || httpReceipt["action"] != "create" {
		t.Fatal(httpReceipt)
	}
	if again := send(owner, create, "reviewed-create", 201); !reflect.DeepEqual(again, httpReceipt) {
		t.Fatal(again)
	}
	issueID := httpReceipt["issueId"].(string)
	checkOperation := func(op, receipt obj) {
		t.Helper()
		result, ok := op["result"].(obj)
		if !ok || op["redacted"] == true || op["id"] != receipt["operationId"] || op["status"] != "succeeded" {
			t.Fatalf("unavailable receipt: %v", op)
		}
		for _, key := range []string{"workId", "topicId", "issueId", "number", "action"} {
			if result[key] != receipt[key] {
				t.Fatalf("receipt mismatch on %s: %v", key, op)
			}
		}
	}
	checkOperation(owner.mustStatus(200, "GET", "/api/operations/"+httpReceipt["operationId"].(string), nil), httpReceipt)
	if countAudit(t, e, "issue.create", issueID) != 1 || countAudit(t, e, "topic.issue.link", id) != 1 {
		t.Fatal("duplicate or missing audit")
	}
	if links(anon, 1)[0].(obj)["id"] != issueID {
		t.Fatal("wrong link")
	}
	issuePath := path + "/issues/1"
	detail := anon.mustStatus(200, "GET", issuePath, nil)
	if d := detail["issue"].(obj); d["body"] != "" || d["versionContextId"] != vid || d["visibility"] != "public" || detail["sourceTopics"].([]any)[0].(obj)["id"] != id {
		t.Fatal(detail)
	}
	send(owner, obj{"action": "link", "confirmed": true, "issueId": wrong["id"], "number": 1}, "wrong-target", 404)
	link := obj{"confirmed": true, "action": "link", "issueId": issueID, "number": 1}
	send(owner, link, "link-duplicate", 409)
	send(owner, obj{"action": "unlink", "confirmed": true, "issueId": issueID, "number": 1}, "unlink-issue", 200)
	links(anon, 0)
	if again := send(owner, create, "reviewed-create", 201); again["issueId"] != issueID {
		t.Fatal(again)
	}
	links(anon, 0)
	if got := anon.mustStatus(200, "GET", issuePath, nil); got["sourceTopics"] != nil || got["issue"].(obj)["state"] != "open" {
		t.Fatal(got)
	}
	link["topicId"], link["idempotency_key"] = id, "mcp-review-link"
	receipt := resumeCall(t, e, manage, "manage_topic_issue", link)
	if !reflect.DeepEqual(receipt, resumeCall(t, e, manage, "manage_topic_issue", link)) {
		t.Fatal("MCP replay changed")
	}
	if got := resumeCall(t, e, full, "get_topic", obj{"topicId": id}); !reflect.DeepEqual(got["linkedIssues"], links(anon, 1)) {
		t.Fatal(got)
	}
	second := obj{"action": "create", "topicId": id, "title": "另一处建议", "confirmed": true, "idempotency_key": "mcp-review-create"}
	if bad, out := mcpCallTool(t, e.origin, manage, "yaji_manage_topic_issue", second, ""); !bad || out["code"] != "insufficient_scope" {
		t.Fatal(out)
	}
	made := resumeCall(t, e, full, "manage_topic_issue", second)
	if made["number"] != float64(2) {
		t.Fatal(made)
	}
	checkOperation(resumeCall(t, e, full, "get_operation", obj{"operationId": made["operationId"]}), made)
	links(anon, 2)
	owner.mustStatus(200, "PATCH", path+"/issues/2", obj{"visibility": "internal"})
	for _, viewer := range []*testClient{owner, anon, moderator} {
		links(viewer, 1)
	}
	if bad, out := mcpCallTool(t, e.origin, full, "yaji_manage_topic_issue", second, ""); !bad || out["object"] != nil {
		t.Fatal(out)
	}
	if got := owner.mustStatus(200, "GET", path+"/issues/2", nil); got["sourceTopics"] != nil {
		t.Fatal(got)
	}
	if op := resumeCall(t, e, full, "get_operation", obj{"operationId": made["operationId"]}); op["redacted"] != true {
		t.Fatal(op)
	}
	send(owner, obj{"action": "link", "number": 2, "issueId": made["issueId"], "confirmed": true}, "reject-internal", 404)
	// A removed Issue must disappear from the public conversation. A PATCH
	// deletion returns a receipt, never the previous Issue (including its body).
	third := send(owner, obj{"action": "create", "title": "已取消的跟进", "confirmed": true}, "delete-target", 201)
	links(anon, 2)
	deleted := resumeCall(t, e, manage, "manage_issue", obj{
		"workId": wid, "number": third["number"], "deleted": true, "idempotency_key": "remove-issue",
	})
	if deleted["deleted"] != true || deleted["issueId"] != third["issueId"] || deleted["issue"] != nil || deleted["operationId"] == nil {
		t.Fatal(deleted)
	}
	links(anon, 1)
	anon.mustStatus(404, "GET", path+"/issues/3", nil)
	if countAudit(t, e, "issue.delete", third["issueId"].(string)) != 1 {
		t.Fatal("missing delete audit")
	}
	owner.mustStatus(200, "PATCH", path+"/versions/"+draft, obj{"notes": "补齐负责人列"})
	owner.confirmVersionLegal(wid, draft)
	owner.publish(wid, draft)
	previewPath := path + "/versions/" + draft + "/action-preview?action=resolve&number=1"
	before := owner.mustStatus(200, "GET", previewPath, nil)
	if !reflect.DeepEqual(before["sourceTopics"], detail["sourceTopics"]) {
		t.Fatal(before)
	}
	// Changing only the linked discussions changes who could receive a notice.
	// A different thread count must invalidate a prior decision even when the
	// Issue, work revision and fixed version have not changed.
	otherTopic := author.mustStatus(201, "POST", path+"/topics", obj{"body": "这里也需要修复"})["topic"].(obj)["id"]
	resumeCall(t, e, manage, "manage_topic_issue", obj{"topicId": otherTopic, "action": "link", "issueId": issueID,
		"number": 1, "confirmed": true, "idempotency_key": "link-other-topic"})
	close := obj{"state": "closed", "stateReason": "completed", "fixedVersionId": draft, "expectedSnapshot": before["snapshot"]}
	owner.mustStatus(409, "PATCH", issuePath, close)
	if links(anon, 1)[0].(obj)["state"] != "open" || countAudit(t, e, "issue.close", issueID) != 0 {
		t.Fatal("stale preview changed the issue")
	}
	after := resumeCall(t, e, manage, "preview_action", obj{"workId": wid, "number": 1, "action": "resolve", "versionId": draft})
	if len(after["sourceTopics"].([]any)) != 2 || after["snapshot"] == before["snapshot"] {
		t.Fatal(after)
	}
	close["expectedSnapshot"] = after["snapshot"]
	owner.mustStatus(200, "PATCH", issuePath, close)
	if got := links(anon, 1)[0].(obj); got["fixedVersionId"] != draft || got["state"] != "closed" {
		t.Fatal(got)
	}
	mcp := resumeCall(t, e, full, "get_issue", obj{"issueId": issueID})
	fix := mcp["fix"].(obj)
	if fix["notes"] != "补齐负责人列" || fix["versionId"] != draft || fix["semver"] != "1.0.1" || mcp["issue"].(obj)["authorVerification"] != nil || !reflect.DeepEqual(anon.mustStatus(200, "GET", issuePath, nil)["fix"], fix) {
		t.Fatal(mcp)
	}
	owner.mustStatus(200, "POST", path+"/versions/"+draft+"/withdraw", obj{"reason": "撤回后保留讨论"})
	if got := anon.mustStatus(200, "GET", issuePath, nil); got["fix"] != nil || links(anon, 1)[0].(obj)["fixedVersionId"] != nil {
		t.Fatal(got)
	}
	moderator.mustStatus(200, "POST", "/api/admin/topics/"+id+"/moderate", obj{"action": "hide", "reason": "核验隐藏状态"})
	send(owner, create, "reviewed-create", 404)
	if bad, out := mcpCallTool(t, e.origin, manage, "yaji_manage_topic_issue", link, ""); !bad || out["object"] != nil {
		t.Fatal(out)
	}
	if op := owner.mustStatus(200, "GET", "/api/operations/"+httpReceipt["operationId"].(string), nil); op["redacted"] != true {
		t.Fatal(op)
	}
	raw, _ := json.Marshal(anon.mustStatus(200, "GET", issuePath, nil))
	if strings.Contains(string(raw), id) {
		t.Fatal("hidden discussion leaked")
	}
}

func TestTopicNoticePreferencesMCP(t *testing.T) {
	e := getEnv(t)
	reader := e.register(t, "讨论参与者")
	token, _, _ := oauthFlowMCP(t, reader, "http://127.0.0.1:53682/prefs", "yaji:read yaji:social")
	type obj = map[string]any
	in := obj{"muted": []string{"first_reuse", "topic_reply", "topic_resolved"}, "idempotency_key": "keep-existing-pref"}
	resumeCall(t, e, token, "set_notification_preferences", in)
	page := resumeCall(t, e, token, "get_notification_preferences", obj{})
	if len(page["muted"].([]any)) != 3 || !reflect.DeepEqual(page, reader.mustStatus(http.StatusOK, "GET", "/api/me/notifications/preferences", nil)) {
		t.Fatal(page)
	}
	if bad, out := mcpCallTool(t, e.origin, token, "yaji_set_notification_preferences", obj{"muted": []string{"issue_fixed"}}, ""); !bad || out["code"] != "invalid" {
		t.Fatal(out)
	}
	if !reflect.DeepEqual(page, resumeCall(t, e, token, "get_notification_preferences", obj{})) {
		t.Fatal("failed preference update was applied")
	}
}
