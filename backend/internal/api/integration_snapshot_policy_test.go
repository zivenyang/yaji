package api_test

import "testing"

// Exercise the public MCP endpoint with the same opt-in on every request,
// including reads, so nested task dispatch can't lose or double-apply a guard.
func strictTool(t *testing.T, e *testEnv, token string, name string, in map[string]any, wantCode string) map[string]any {
	t.Helper()
	type obj = map[string]any
	client := e.newClient()
	client.t = t
	status, res, _ := client.json("POST", "/mcp", obj{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": obj{"name": "yaji_" + name, "arguments": in}}, map[string]string{"Authorization": "Bearer " + token, "X-Yaji-Require-Snapshot": "1"})
	result, _ := res["result"].(obj)
	out, _ := result["structuredContent"].(obj)
	if status != 200 || out == nil || result["isError"] != (wantCode != "") || (wantCode != "" && out["code"] != wantCode) {
		t.Fatalf("%s want %q got %d %+v", name, wantCode, status, res)
	}
	return out
}

func TestRequireActionSnapshot(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "预览策略作者")
	token, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/strict", "yaji:read yaji:publish yaji:feedback")
	type obj = map[string]any
	call := func(name string, in obj) obj { t.Helper(); return mcpObject(t, strictTool(t, e, token, name, in, "")) }
	refuse := func(name string, in obj, next string) {
		t.Helper()
		got := strictTool(t, e, token, name, in, "snapshot_required")
		if got["details"].(obj)["nextAction"] != next {
			t.Fatal(got)
		}
	}
	web := func(method, path string, body obj, want int) obj {
		t.Helper()
		status, out, _ := owner.json(method, path, body, map[string]string{"X-Yaji-Require-Snapshot": "1"})
		if status != want || (want == 409 && out["error"].(obj)["code"] != "snapshot_required") {
			t.Fatalf("%s %s: got %d %+v", method, path, status, out)
		}
		return out
	}
	work := owner.createWork("快照遗漏保护", "site")
	path := "/api/works/" + work
	refuse("create_version", obj{"workId": work, "semver": "1.0.0", "publish": true, "files": []obj{{"path": "index.html", "content": "<html>hello</html>"}}}, "create_draft")
	// No partial draft from create-and-publish. The semver is still available.
	first := owner.createVersion(work, "1.0.0", "index.html", htmlDoc("v1"))["id"].(string)
	owner.confirmVersionLegal(work, first)
	v1 := path + "/versions/" + first
	web("POST", v1+"/publish", nil, 409)
	refuse("publish_version", obj{"workId": work, "versionId": first}, "preview")
	refuse("publish_version", obj{"workId": work, "versionId": first, "expectedSnapshot": ""}, "preview")
	task := call("start_task", obj{"workId": work, "versionId": first, "goal": "share", "idempotency_key": "strict-start-1"})
	step := obj{"action": "publish", "taskId": task["taskId"], "revision": 1, "idempotency_key": "strict-publish-1"}
	refuse("advance_task", step, "preview")
	step["expectedSnapshot"] = task["preview"].(obj)["snapshot"]
	published := call("advance_task", step)
	if published["nextAction"] != "share" || published["publiclyVisible"] != false {
		t.Fatal(published)
	}
	call("advance_task", step)
	if countAudit(t, e, "version.publish", first) != 1 {
		t.Fatal("duplicate publication")
	}
	web("POST", v1+"/reissue", obj{}, 409)
	refuse("reissue_version", obj{"workId": work, "versionId": first}, "create_draft")
	refuse("reissue_version", obj{"workId": work, "versionId": first, "publish": true}, "create_draft")
	web("PATCH", path, obj{"visibility": "public"}, 409)
	refuse("set_work_visibility", obj{"workId": work, "visibility": "public"}, "preview")
	share := obj{"taskId": task["taskId"], "revision": 2, "action": "share", "idempotency_key": "strict-share-1"}
	refuse("advance_task", share, "preview")
	share["expectedSnapshot"] = published["preview"].(obj)["snapshot"]
	if shared := call("advance_task", share); shared["publiclyVisible"] != true {
		t.Fatal(shared)
	}
	call("advance_task", obj{"taskId": task["taskId"], "revision": 3, "action": "finish", "idempotency_key": "strict-done-1"})

	for _, title := range []string{"验证修复", "普通关闭"} {
		web("POST", path+"/issues", obj{"title": title, "visibility": "public", "versionContextId": first}, 201)
	}
	draft := strictTool(t, e, token, "reissue_version", obj{"workId": work, "versionId": first, "semver": "1.0.1", "publish": false}, "")
	if draft["status"] != "ready" {
		t.Fatal(draft)
	}
	fix := mcpObject(t, draft)["version"].(obj)["id"].(string)
	v2 := path + "/versions/" + fix
	p := web("GET", v2+"/action-preview?action=publish", nil, 200)
	web("POST", v2+"/publish", obj{"expectedSnapshot": p["snapshot"]}, 200)
	close := obj{"state": "closed", "stateReason": "completed", "fixedVersionId": fix}
	web("PATCH", path+"/issues/1", close, 409)
	refuse("manage_issue", obj{"action": "resolve", "workId": work, "number": 1, "fixedVersionId": fix}, "preview")
	close["expectedSnapshot"] = web("GET", v2+"/action-preview?action=resolve&number=1", nil, 200)["snapshot"]
	web("PATCH", path+"/issues/1", close, 200)
	web("PATCH", path+"/issues/2", obj{"state": "closed", "stateReason": "not_planned"}, 200)
	web("PATCH", path, obj{"visibility": "private"}, 200)
	// Explicit opt-in is per request. An older client still has the original contract.
	if owner.mustStatus(200, "PATCH", path, obj{"visibility": "public"})["visibility"] != "public" {
		t.Fatal("legacy share failed")
	}
	legacy := obj{"workId": work, "versionId": fix, "idempotency_key": "legacy-receipt"}
	failed, original := mcpCallTool(t, e.origin, token, "yaji_publish_version", legacy, "")
	if failed {
		t.Fatal(original)
	}
	replay := strictTool(t, e, token, "publish_version", legacy, "")
	if replay["idempotentReplayed"] != true || replay["operationId"] != original["operationId"] {
		t.Fatal(replay)
	}
	legacy["idempotency_key"] = "different-receipt"
	refuse("publish_version", legacy, "preview")
}

func TestRepairMinimumVerificationKind(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "行为修复作者")
	token, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/behavior", "yaji:read yaji:publish yaji:feedback")
	type obj = map[string]any
	call := func(name string, in obj) obj { t.Helper(); return mcpObject(t, strictTool(t, e, token, name, in, "")) }
	work := owner.createWork("行为修复", "site")
	first := owner.createVersion(work, "1.0.0", "index.html", htmlDoc("v1"))["id"].(string)
	e.publishPublic(t, owner, nil, work, first)
	call("create_issue", obj{"workId": work, "title": "实际输出缺负责人", "versionContextId": first})
	fix := owner.createVersion(work, "1.0.1", "index.html", htmlDoc("v2"))["id"].(string)
	owner.confirmVersionLegal(work, fix)
	owner.publish(work, fix)
	strictTool(t, e, token, "start_task", obj{"workId": work, "versionId": fix, "goal": "publish", "minimumVerificationKind": "file_check", "idempotency_key": "reject-publish"}, "invalid")
	strictTool(t, e, token, "start_task", obj{"workId": work, "versionId": fix, "goal": "repair", "number": 1, "minimumVerificationKind": "automated", "idempotency_key": "reject-method"}, "invalid")
	start := func(kind string) any {
		in := obj{"workId": work, "versionId": fix, "goal": "repair", "number": 1, "idempotency_key": "start-repair-" + kind}
		if kind != "" {
			in["minimumVerificationKind"] = kind
		} else {
			kind = "file_check"
		}
		task := call("start_task", in)
		if task["minimumVerificationKind"] != kind || task["nextAction"] != "verify" {
			t.Fatal(task)
		}
		return task["taskId"]
	}
	legacy, isolated, real := start(""), start("isolated_run"), start("real_environment")
	record := func(kind, outcome string) {
		call("record_version_evidence", obj{"workId": work, "versionId": fix, "taskId": real, "verificationKind": kind, "harness": "local", "task": "核对负责人", "outcome": outcome})
	}
	expect := func(id any, next string) obj {
		t.Helper()
		got := call("get_task", obj{"taskId": id})
		if got["nextAction"] != next {
			t.Fatalf("want %s got %+v", next, got)
		}
		return got
	}
	record("file_check", "passed")
	expect(legacy, "resolve")
	if task := expect(isolated, "verify"); task["authorVerification"].(obj)["verificationKind"] != "file_check" || task["preview"] != nil {
		t.Fatal(task)
	}
	expect(real, "verify")
	record("isolated_run", "passed")
	preview := expect(isolated, "resolve")["preview"].(obj)
	expect(real, "verify")
	advance := obj{"action": "resolve", "taskId": real, "revision": 1, "idempotency_key": "resolve-real"}
	strictTool(t, e, token, "advance_task", advance, "snapshot_required")
	advance["expectedSnapshot"] = preview["snapshot"]
	strictTool(t, e, token, "advance_task", advance, "conflict")
	record("real_environment", "failed")
	expect(isolated, "verify")
	expect(real, "verify")
	record("real_environment", "passed")
	strictTool(t, e, token, "advance_task", advance, "target_changed")
	advance["expectedSnapshot"] = expect(real, "resolve")["preview"].(obj)["snapshot"]
	if done := call("advance_task", advance); done["nextAction"] != "finish" || done["minimumVerificationKind"] != "real_environment" {
		t.Fatal(done)
	}
}
