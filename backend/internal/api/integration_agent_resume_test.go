package api_test

import (
	"context"
	"testing"
)

func resumeCall(t *testing.T, e *testEnv, token, tool string, args map[string]any) map[string]any {
	t.Helper()
	bad, out := mcpCallTool(t, e.origin, token, "yaji_"+tool, args, "")
	if bad {
		t.Fatalf("%s: %+v", tool, out)
	}
	return mcpObject(t, out)
}

func TestAgentResumeMyIssuesAcrossClients(t *testing.T) {
	type obj = map[string]any
	e := getEnv(t)
	owner := e.register(t, "维护者")
	author := e.register(t, "反馈人")
	first, _, _ := oauthFlowMCP(t, author, "http://127.0.0.1:53682/submit", "yaji:read yaji:feedback")
	second, _, _ := oauthFlowMCP(t, author, "http://127.0.0.1:53682/resume", "yaji:read")
	maintainer, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/maintain", "yaji:read yaji:publish")
	create := func(title string) (string, string, obj) {
		t.Helper()
		work := owner.createWork(title, "site")
		version := owner.createVersion(work, "1.0.0", "index.html", htmlDoc("old"))["id"].(string)
		e.publishPublic(t, owner, owner, work, version)
		issue := resumeCall(t, e, first, "create_issue", obj{
			"workId": work, "versionContextId": version, "title": "说明需要修订", "visibility": "internal", "body": "仅供单条查看的正文",
		})["issue"].(obj)
		return work, version, issue
	}
	work, old, issue := create("第一件作品")
	fix := owner.createVersion(work, "1.0.1", "index.html", htmlDoc("fixed"))["id"].(string)
	owner.confirmVersionLegal(work, fix)
	owner.publish(work, fix)
	resumeCall(t, e, maintainer, "manage_issue", obj{"workId": work, "number": issue["number"], "action": "resolve", "fixedVersionId": fix})
	other, _, sameNumber := create("第二件作品")
	list := func(token string, args obj) obj { return resumeCall(t, e, token, "list_my_issues", args) }
	one := func(page obj) obj {
		t.Helper()
		rows := page["items"].([]any)
		if len(rows) != 1 {
			t.Fatalf("want one item: %+v", page)
		}
		return rows[0].(obj)
	}
	page := list(second, obj{"limit": 1})
	latest := one(page)
	if latest["workId"] != other || latest["id"] != sameNumber["id"] || latest["number"] != issue["number"] || page["nextCursor"] == nil {
		t.Fatalf("wrong most recent issue: %+v", page)
	}
	older := list(second, obj{"role": "author", "cursor": page["nextCursor"], "limit": 1})
	row := one(older)
	if row["workId"] != work || row["id"] != issue["id"] || row["versionContextId"] != old || row["fixedVersionId"] != fix || row["state"] != "closed" || older["nextCursor"] != nil {
		t.Fatalf("lost original feedback or fixed version: %+v", older)
	}
	for _, field := range []string{"body", "comments", "timeline", "author", "hiddenReason", "assignees"} {
		if _, ok := row[field]; ok {
			t.Fatalf("unexpected field %s in summary", field)
		}
	}
	if one(list(maintainer, obj{"role": "owner", "workId": work, "state": "closed"}))["id"] != issue["id"] {
		t.Fatal("owner filter failed")
	}
	if len(list(second, obj{"workId": other, "state": "closed"})["items"].([]any)) != 0 || len(list(maintainer, obj{})["items"].([]any)) != 0 {
		t.Fatal("work, state or account filter not enforced")
	}
	if detail := resumeCall(t, e, second, "get_issue", obj{"issueId": row["id"]})["issue"].(obj); detail["body"] != issue["body"] {
		t.Fatal("cannot recover authorized single-issue detail")
	}
	// An inaccessible page must not hide older entries or leak its cursor.
	owner.mustStatus(200, "PATCH", "/api/works/"+other, obj{"visibility": "private"})
	page = list(second, obj{"limit": 1})
	if one(page)["id"] != issue["id"] || page["nextCursor"] != nil || len(list(second, obj{"workId": other})["items"].([]any)) != 0 {
		t.Fatalf("access loss not respected: %+v", page)
	}
}

func TestAgentResumePastFirstPage(t *testing.T) {
	type obj = map[string]any
	e := getEnv(t)
	owner := e.register(t, "跨端作者")
	first, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/create", "yaji:read yaji:publish")
	second, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/resume", "yaji:read")
	work := owner.createWork("旧草稿", "site")
	version := owner.createVersion(work, "1.0.0", "index.html", htmlDoc("private"))["id"]
	task := resumeCall(t, e, first, "start_task", obj{"workId": work, "versionId": version, "goal": "publish", "idempotency_key": "resume-first"})["taskId"]
	// A full first page and a tie at the page boundary for both lists.
	if _, err := e.store.Exec(context.Background(), `insert into works(id,owner_id,title,kind,slug,created_at,updated_at)
		select 'wk_new'||n,$1,'其他作品','site','new-'||n,now(),now() from generate_series(1,51) n`, owner.userID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Exec(context.Background(), `insert into agent_tasks(id,actor_id,work_id,version_id,goal,revision,work_revision,version_digest,target_fingerprint,status)
		select 'task_new'||n,actor_id,work_id,version_id,goal,revision,work_revision,version_digest,target_fingerprint,'active'
		from agent_tasks cross join generate_series(1,21) n where id=$1`, task); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tool, field string
		limit       int
		want        any
	}{
		{"get_task", "taskId", 20, task}, {"list_my_works", "id", 50, work},
	} {
		page := resumeCall(t, e, second, tc.tool, obj{})
		items := page["items"].([]any)
		if len(items) != tc.limit || page["nextCursor"] == nil {
			t.Fatalf("%s first page: %d items, cursor %v", tc.tool, len(items), page["nextCursor"])
		}
		next := resumeCall(t, e, second, tc.tool, obj{"limit": 2, "cursor": page["nextCursor"]})
		last := next["items"].([]any)
		if len(last) != 2 || last[1].(obj)[tc.field] != tc.want || next["nextCursor"] != nil {
			t.Fatalf("%s last page: %+v", tc.tool, next)
		}
		seen := map[any]bool{}
		for _, raw := range append(items, last...) {
			row := raw.(obj)
			if seen[row[tc.field]] || row["steps"] != nil || row["preview"] != nil {
				t.Fatalf("duplicate or expanded list entry: %+v", row)
			}
			seen[row[tc.field]] = true
		}
		for _, invalid := range []obj{{"limit": 0}, {"limit": 101}, {"cursor": "bad!"}} {
			if bad, _ := mcpCallTool(t, e.origin, second, "yaji_"+tc.tool, invalid, ""); !bad {
				t.Fatalf("%s accepted %+v", tc.tool, invalid)
			}
		}
	}
	for _, filter := range []obj{{"status": "completed"}, {"workId": "wk_new1"}} {
		if len(resumeCall(t, e, second, "get_task", filter)["items"].([]any)) != 0 {
			t.Fatalf("task filter ignored: %v", filter)
		}
	}
	if detail := resumeCall(t, e, second, "get_task", obj{"taskId": task}); detail["versionId"] != version || len(detail["steps"].([]any)) != 1 {
		t.Fatalf("task no longer locates the original draft: %+v", detail)
	}
}

func TestAgentResumeIssueOperationRedaction(t *testing.T) {
	type obj = map[string]any
	e := getEnv(t)
	owner := e.register(t, "回执维护者")
	author := e.register(t, "回执提交者")
	work := owner.createWork("可见作品", "site")
	version := owner.createVersion(work, "1.0.0", "index.html", htmlDoc("receipt"))["id"].(string)
	e.publishPublic(t, owner, owner, work, version)
	token, _, _ := oauthFlowMCP(t, author, "http://127.0.0.1:53682/resume", "yaji:read yaji:feedback")
	input := obj{"workId": work, "title": "仅供本人查看的反馈", "body": "内部正文", "visibility": "internal", "idempotency_key": "resume-issue"}
	issue := resumeCall(t, e, token, "create_issue", input)["issue"].(obj)
	id := issue["id"].(string)
	if replay := resumeCall(t, e, token, "create_issue", input)["issue"].(obj); replay["id"] != id {
		t.Fatal("authorized replay lost the Issue")
	}
	comment := obj{"issueId": id, "body": "内部评论", "idempotency_key": "resume-comment"}
	commentID := resumeCall(t, e, token, "comment_issue", comment)["comment"].(obj)["id"].(string)
	author.mustStatus(204, "DELETE", "/api/issues/"+id+"/comments/"+commentID, nil)
	if bad, out := mcpCallTool(t, e.origin, token, "yaji_comment_issue", comment, ""); !bad || out["object"] != nil {
		t.Fatalf("deleted comment was replayed: %+v", out)
	}
	path := "/api/works/" + work + "/issues/1"
	update := author.mustStatus(200, "PATCH", path, obj{"body": "已编辑的内部正文"})
	ref := obj{"operationId": update["operationId"]}
	if op := resumeCall(t, e, token, "get_operation", ref); op["redacted"] == true || op["result"].(obj)["issueId"] != id {
		t.Fatalf("authorized receipt unavailable: %+v", op)
	}
	status, _, headers := owner.json("DELETE", path, nil, nil)
	if status != 204 {
		t.Fatalf("issue deletion failed: %d", status)
	}
	if receipt := owner.mustStatus(200, "GET", "/api/operations/"+headers.Get("X-Operation-Id"), nil); receipt["redacted"] == true {
		t.Fatal("the owner's own deletion receipt must remain visible")
	}
	if op := resumeCall(t, e, token, "get_operation", ref); op["redacted"] != true || op["result"] != nil || op["targetId"] != nil {
		t.Fatalf("deleted Issue leaked through an earlier operation: %+v", op)
	}
	if bad, out := mcpCallTool(t, e.origin, token, "yaji_create_issue", input, ""); !bad || out["object"] != nil {
		t.Fatalf("deleted Issue was replayed: %+v", out)
	}
}
