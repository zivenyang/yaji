package api_test

import (
	"context"
	"reflect"
	"testing"
)

func TestActionPreviewHandoff(t *testing.T) {
	e := getEnv(t)
	e.setPublishReview(t, "manual")
	owner := e.register(t, "预览作者")
	reviewer := e.register(t, "独立审核员")
	e.promoteAdmin(t, reviewer)
	a, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/a", "yaji:read yaji:publish yaji:feedback")
	b, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/b", "yaji:read yaji:publish yaji:feedback")
	reader, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/reader", "yaji:read")
	type obj = map[string]any
	call := func(token, name string, in obj, expectedError string) obj {
		t.Helper()
		bad, out := mcpCallTool(t, e.origin, token, "yaji_"+name, in, "")
		if bad != (expectedError != "") || (bad && out["code"] != expectedError) {
			t.Fatalf("%s want %q got %+v", name, expectedError, out)
		}
		if bad {
			return out
		}
		return mcpObject(t, out)
	}
	work := owner.createWork("交接预览", "site")
	path := "/api/works/" + work
	create := func(semver string) string {
		t.Helper()
		id := owner.createVersion(work, semver, "index.html", htmlDoc(semver))["id"].(string)
		owner.confirmVersionLegal(work, id)
		return id
	}
	preview := func(action, id string) obj {
		t.Helper()
		in := obj{"workId": work, "versionId": id, "action": action}
		route := path + "/versions/" + id + "/action-preview?action=" + action
		p := owner.mustStatus(200, "GET", route, nil)
		for _, token := range []string{a, b} {
			if got := call(token, "preview_action", in, ""); !reflect.DeepEqual(got, p) {
				t.Fatalf("Web/MCP differ: %+v %+v", p, got)
			}
		}
		if p["actorId"] != owner.userID || p["allowed"] != true || p["snapshot"] == nil {
			t.Fatal(p)
		}
		return p
	}
	first := create("1.0.0")
	reviewer.mustStatus(404, "GET", path+"/versions/"+first+"/action-preview?action=publish", nil)
	restricted := call(reader, "preview_action", obj{"workId": work, "versionId": first, "action": "publish"}, "")
	if restricted["allowed"] != false || !reflect.DeepEqual(restricted["missingScopes"], []any{"yaji:publish"}) || restricted["snapshot"] != nil {
		t.Fatal(restricted)
	}
	p := preview("publish", first)
	after := p["ifApplied"].(obj)
	if p["extent"] != "version" || p["effect"] != "immediate" || after["publiclyVisible"] != false || after["defaultVersionId"] != first {
		t.Fatal(p)
	}
	var counts [3]int
	if err := e.store.QueryRow(context.Background(), `select (select count(*) from agent_tasks),(select count(*) from work_versions),(select count(*) from approvals)`).Scan(&counts[0], &counts[1], &counts[2]); err != nil || counts != [3]int{0, 1, 0} {
		t.Fatal(counts, err)
	}
	owner.mustStatus(200, "PATCH", path+"/versions/"+first, obj{"notes": "由其他客户端改过"})
	publish := obj{"workId": work, "versionId": first, "expectedSnapshot": p["snapshot"], "idempotency_key": "publish-preview-a"}
	call(a, "publish_version", publish, "target_changed")
	publish["expectedSnapshot"] = preview("publish", first)["snapshot"]
	if call(b, "publish_version", publish, "")["defaultVersionId"] != first {
		t.Fatal("publish")
	}
	call(b, "publish_version", publish, "")
	if countAudit(t, e, "version.publish", first) != 1 {
		t.Fatal("repeated publish")
	}
	second := create("1.1.0")
	// A second client changes the set of published versions while the owner reviews share.
	share := obj{"workId": work, "versionId": first, "visibility": "public", "expectedSnapshot": preview("share", first)["snapshot"]}
	owner.mustStatus(200, "POST", path+"/versions/"+second+"/publish", obj{"expectedSnapshot": preview("publish", second)["snapshot"]})
	call(b, "set_work_visibility", share, "target_changed")
	third := create("1.2.0")
	privateDecision := preview("publish", third)
	p = preview("share", first)
	if p["extent"] != "work" || p["effect"] != "pending_approval" || p["approvalRequired"] != true || len(p["ifApplied"].(obj)["publicVersionIds"].([]any)) != 2 {
		t.Fatal(p)
	}
	share["expectedSnapshot"] = p["snapshot"]
	bad, raw := mcpCallTool(t, e.origin, a, "yaji_set_work_visibility", share, "share-preview-one")
	pending := mcpObject(t, raw)
	links, _ := raw["links"].(obj)
	if bad || pending["outcome"].(obj)["kind"] != "pending_approval" || links["public"] != nil || pending["approvalId"] == nil {
		t.Fatal(raw)
	}
	call(b, "set_work_visibility", share, "target_changed")
	if got := preview("share", first); got["current"].(obj)["publiclyVisible"] != false || got["replacesApprovalId"] != pending["approvalId"] {
		t.Fatal(got)
	}
	reviewer.mustStatus(200, "POST", "/api/approvals/"+pending["approvalId"].(string)+"/approve", obj{"reason": "审核确认公开"})
	owner.mustStatus(409, "POST", path+"/versions/"+third+"/publish", obj{"expectedSnapshot": privateDecision["snapshot"]})
	p = preview("publish", third)
	if p["current"].(obj)["publiclyVisible"] != false || p["ifApplied"].(obj)["publiclyVisible"] != true || p["ifApplied"].(obj)["defaultVersionId"] != third {
		t.Fatal(p)
	}
	task := call(a, "start_task", obj{"workId": work, "versionId": third, "goal": "publish", "idempotency_key": "handoff-start"}, "")
	resuming := call(b, "get_task", obj{"taskId": task["taskId"]}, "")
	if !reflect.DeepEqual(resuming["preview"], p) {
		t.Fatal(resuming)
	}
	step := obj{"taskId": task["taskId"], "revision": resuming["revision"], "expectedSnapshot": privateDecision["snapshot"], "action": "publish", "idempotency_key": "handoff-publish"}
	call(b, "advance_task", step, "target_changed")
	step["expectedSnapshot"] = p["snapshot"]
	if applied := call(b, "advance_task", step, ""); applied["nextAction"] != "finish" || applied["publiclyVisible"] != true {
		t.Fatal(applied)
	}

	issue := call(a, "create_issue", obj{"workId": work, "title": "输出有误", "versionContextId": first}, "")["issue"].(obj)
	in := obj{"workId": work, "versionId": third, "action": "resolve", "number": issue["number"]}
	closePreview := call(b, "preview_action", in, "")
	if closePreview["authorVerification"] != nil || closePreview["ifApplied"].(obj)["fixedVersionId"] != third {
		t.Fatal(closePreview)
	}
	close := obj{"workId": work, "number": issue["number"], "fixedVersionId": third, "action": "resolve", "expectedSnapshot": closePreview["snapshot"]}
	owner.mustStatus(200, "PATCH", path+"/issues/1", obj{"title": "问题描述已变"})
	call(a, "manage_issue", close, "target_changed")
	close["expectedSnapshot"] = call(b, "preview_action", in, "")["snapshot"]
	call(b, "record_version_evidence", obj{"workId": work, "number": issue["number"], "versionId": third, "harness": "integration", "task": "校验输出", "verificationKind": "isolated_run", "outcome": "failed"}, "")
	call(a, "manage_issue", close, "target_changed")
	close["expectedSnapshot"] = call(b, "preview_action", in, "")["snapshot"]
	if body := call(a, "manage_issue", close, ""); body["issue"].(obj)["state"] != "closed" || body["issue"].(obj)["authorVerification"].(obj)["outcome"] != "failed" {
		t.Fatal(body)
	}
	if stale := call(b, "preview_action", in, ""); stale["allowed"] != false || stale["effect"] != "blocked" || stale["snapshot"] != nil {
		t.Fatal(stale)
	}

	owner.mustStatus(200, "PATCH", path, obj{"visibility": "private"})
	bad, receipt := mcpCallTool(t, e.origin, b, "yaji_advance_task", step, "")
	replayLinks, _ := receipt["links"].(obj)
	if bad || receipt["idempotentReplayed"] != true || replayLinks["public"] != nil || mcpObject(t, receipt)["publiclyVisible"] != false {
		t.Fatal(receipt)
	}
	if p := preview("share", third); p["effect"] != "immediate" || p["approvalRequired"] != false {
		t.Fatal(p)
	}
}

func TestActionPreviewApprovalDrift(t *testing.T) {
	e := getEnv(t)
	e.setPublishReview(t, "manual")
	author := e.register(t, "核对公开版本")
	reviewer := e.register(t, "独立复核")
	e.promoteAdmin(t, reviewer)
	type obj = map[string]any
	work := author.createWork("核对版本内容", "site")
	v := author.createVersion(work, "1.0.0", "index.html", htmlDoc("version"))["id"].(string)
	author.confirmVersionLegal(work, v)
	author.publish(work, v)
	path := "/api/works/" + work
	p := author.mustStatus(200, "GET", path+"/versions/"+v+"/action-preview?action=share", nil)
	pending := author.mustStatus(202, "PATCH", path, obj{"visibility": "public", "versionId": v, "expectedSnapshot": p["snapshot"]})
	// A later scan changes the decision without changing the work revision.
	if _, err := e.store.Exec(t.Context(), `update work_versions set scan_state='blocked',scanned_at=now() where id=$1`, v); err != nil {
		t.Fatal(err)
	}
	refused := reviewer.mustStatus(409, "POST", "/api/approvals/"+pending["approvalId"].(string)+"/approve", obj{"reason": "测试修订漂移"})
	if refused["error"].(obj)["code"] != "stale" {
		t.Fatal(refused)
	}
	after := author.mustStatus(200, "GET", path+"/versions/"+v+"/action-preview?action=share", nil)
	if after["current"].(obj)["visibility"] != "private" {
		t.Fatal(after)
	}
}
