package api_test

import "testing"

func TestAgentTaskResume(t *testing.T) {
	e := getEnv(t)
	e.setPublishReview(t, "manual")
	author := e.register(t, "任务作者")
	other := e.register(t, "独立审核")
	e.promoteAdmin(t, other)
	first, _, _ := oauthFlowMCP(t, author, "http://127.0.0.1:53682/first", "yaji:read yaji:publish yaji:feedback")
	second, _, _ := oauthFlowMCP(t, author, "http://127.0.0.1:53682/second", "yaji:read yaji:publish yaji:feedback")
	admin, _, _ := oauthFlowMCP(t, other, "http://127.0.0.1:53682/third", "yaji:read yaji:publish yaji:admin")
	type obj = map[string]any
	call := func(token, name string, in obj, wantError bool) obj {
		t.Helper()
		bad, out := mcpCallTool(t, e.origin, token, "yaji_"+name, in, "")
		if bad != wantError {
			t.Fatalf("%s got %+v", name, out)
		}
		if bad {
			return out
		}
		return mcpObject(t, out)
	}
	work := author.createWork("跨会话发布", "site")
	version := author.createVersion(work, "1.0.0", "index.html", htmlDoc("original"))["id"].(string)
	author.confirmVersionLegal(work, version)
	task := call(first, "start_task", obj{"workId": work, "versionId": version, "goal": "share", "idempotency_key": "task-start-1"}, false)
	id := task["taskId"]
	step := func(id any, rev int, action, key string, bad bool) obj {
		t.Helper()
		return call(second, "advance_task", obj{"taskId": id, "revision": rev, "action": action, "idempotency_key": key}, bad)
	}
	expect := func(out obj, next string) {
		t.Helper()
		if out["nextAction"] != next {
			t.Fatalf("want %s got %+v", next, out)
		}
	}
	expect(task, "publish")
	call(admin, "get_task", obj{"taskId": id}, true)
	if items := call(second, "get_task", obj{}, false)["items"].([]any); len(items) != 1 {
		t.Fatal(items)
	}
	step(id, 1, "share", "share-too-soon", true)
	expect(step(id, 1, "publish", "publish-one", false), "share")
	expect(step(id, 1, "publish", "publish-one", false), "share")
	step(id, 1, "publish", "publish-dup", true)
	waiting := step(id, 2, "share", "share-one", false)
	expect(waiting, "wait_approval")
	step(id, 3, "finish", "finish-too-soon", true)
	call(admin, "approve_action", obj{"approvalId": waiting["approvalId"], "reason": "同意公开隔离测试样本"}, false)
	expect(call(first, "get_task", obj{"taskId": id}, false), "finish")
	done := step(id, 3, "finish", "finish-one", false)
	if done["status"] != "completed" || len(done["steps"].([]any)) != 4 {
		t.Fatal(done)
	}
	issue := call(first, "create_issue", obj{"workId": work, "title": "完善说明", "body": "需要修复说明文字", "visibility": "public"}, false)["issue"].(obj)
	fix := author.createVersion(work, "1.0.1", "index.html", htmlDoc("fixed"))["id"].(string)
	author.confirmVersionLegal(work, fix)
	repair := call(first, "start_task", obj{"workId": work, "versionId": fix, "number": issue["number"], "goal": "repair", "idempotency_key": "repair-start"}, false)["taskId"]
	expect(step(repair, 1, "publish", "publish-repair", false), "verify")
	step(repair, 2, "resolve", "no-proof", true)
	call(first, "record_version_evidence", obj{"workId": work, "versionId": fix, "task": "核对修复文本", "harness": "local-test", "outcome": "passed"}, false)
	expect(call(second, "get_task", obj{"taskId": repair}, false), "verify")
	step(repair, 2, "resolve", "version-only", true)
	call(first, "record_version_evidence", obj{"workId": work, "versionId": fix, "taskId": repair, "verificationKind": "file_check", "task": "核对修复文本", "harness": "local-test", "outcome": "passed"}, false)
	expect(step(repair, 2, "resolve", "with-proof", false), "finish")
	expect(step(repair, 3, "finish", "end-repair", false), "none")
	another := call(second, "start_task", obj{"workId": work, "versionId": fix, "goal": "publish", "idempotency_key": "new-task-goal"}, false)["taskId"]
	author.mustStatus(200, "PATCH", "/api/works/"+work, obj{"title": "其他客户端已更新"})
	expect(call(first, "get_task", obj{"taskId": another}, false), "changed")
	step(another, 1, "finish", "changed-ref", true)
	expect(step(another, 1, "cancel", "cancel-ref", false), "none")
	draft := author.createVersion(work, "1.1.0", "index.html", htmlDoc("draft"))["id"].(string)
	taskID := call(first, "start_task", obj{"workId": work, "versionId": draft, "goal": "publish", "idempotency_key": "task-draft-1"}, false)["taskId"]
	author.mustStatus(200, "PATCH", "/api/works/"+work+"/versions/"+draft, obj{"notes": "另一个客户端更改了说明"})
	expect(call(second, "get_task", obj{"taskId": taskID}, false), "changed")
	step(taskID, 1, "publish", "stale-draft", true)
}
