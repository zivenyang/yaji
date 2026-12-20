package api_test

import (
	"encoding/json"
	"strings"
	"testing"
)

// A and B share a fix version. A is public, B is internal. Neither the
// version-level result nor a result for the other problem can qualify a repair.
func TestIssueEvidenceScope(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "验证作者")
	visitor := e.register(t, "公开访客")
	token, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/proof", "yaji:read yaji:publish yaji:feedback")
	type obj = map[string]any
	call := func(name string, in obj, wantError bool) obj {
		t.Helper()
		bad, out := mcpCallTool(t, e.origin, token, "yaji_"+name, in, "")
		if bad != wantError {
			t.Fatalf("%s: %+v", name, out)
		}
		if bad {
			return out
		}
		return mcpObject(t, out)
	}
	work := owner.createWork("检查同版多个问题", "site")
	original := owner.createVersion(work, "1.0.0", "index.html", htmlDoc("original"))["id"].(string)
	e.publishPublic(t, owner, nil, work, original)
	path := "/api/works/" + work + "/issues"
	create := func(visibility, title string) obj {
		return owner.mustStatus(201, "POST", path, obj{"title": title, "body": title, "visibility": visibility, "versionContextId": original})["issue"].(obj)
	}
	a := create("public", "模板缺字段")
	b := create("internal", "内部渲染缺负责人")
	c := create("public", "仅关联版本")
	fix := owner.createVersion(work, "1.0.1", "index.html", htmlDoc("fixed"))["id"].(string)
	owner.confirmVersionLegal(work, fix)
	owner.publish(work, fix)
	start := func(issue obj, key string) any {
		return call("start_task", obj{"goal": "repair", "workId": work, "versionId": fix, "number": issue["number"], "idempotency_key": key}, false)["taskId"]
	}
	ta, tb := start(a, "repair-a-start"), start(b, "repair-b-start")
	expect := func(id any, next string) {
		t.Helper()
		got := call("get_task", obj{"taskId": id}, false)
		if got["nextAction"] != next {
			t.Fatalf("want %s: %+v", next, got)
		}
	}
	proof := func(target obj, outcome, kind string) obj {
		target["workId"], target["versionId"], target["harness"] = work, fix, "local-test"
		target["task"], target["outcome"], target["method"] = "验证单条目标", outcome, "automated"
		if kind != "" {
			target["verificationKind"] = kind
		}
		return target
	}
	call("record_version_evidence", proof(obj{}, "passed", ""), false)
	expect(ta, "verify")
	call("record_version_evidence", proof(obj{"taskId": ta, "number": b["number"]}, "passed", "isolated_run"), true)
	call("record_version_evidence", proof(obj{"number": a["number"]}, "passed", ""), true)
	call("record_version_evidence", proof(obj{"number": a["number"]}, "passed", "manual"), true)
	wrongVersion := proof(obj{"taskId": ta}, "passed", "real_environment")
	wrongVersion["versionId"] = original
	call("record_version_evidence", wrongVersion, true)
	ok := call("record_version_evidence", proof(obj{"taskId": ta}, "passed", "file_check"), false)["evidence"].(obj)
	if ok["number"] != a["number"] || ok["taskId"] != ta || ok["verificationKind"] != "file_check" || ok["method"] != "automated" {
		t.Fatal(ok)
	}
	expect(ta, "resolve")
	expect(tb, "verify")
	secret := proof(obj{"number": b["number"], "idempotency_key": "internal-proof"}, "failed", "isolated_run")
	secret["task"] = b["title"]
	call("record_version_evidence", secret, false)
	expect(ta, "resolve")
	expect(tb, "verify")
	call("advance_task", obj{"taskId": tb, "revision": 1, "action": "resolve", "idempotency_key": "resolve-b-rejected"}, true)
	call("advance_task", obj{"taskId": ta, "revision": 1, "action": "resolve", "idempotency_key": "resolve-a-accepted"}, false)
	resolved := visitor.mustStatus(200, "GET", path+"/1", nil)["issue"].(obj)
	verified := resolved["authorVerification"].(obj)
	if verified["outcome"] != "passed" || verified["verificationKind"] != "file_check" || verified["versionId"] != fix || verified["task"] != nil || verified["taskId"] != nil {
		t.Fatal(resolved)
	}
	// Ordinary close + fix remains possible without a passing check.
	link := func(issue obj) obj {
		return call("manage_issue", obj{"action": "resolve", "workId": work, "number": issue["number"], "fixedVersionId": fix}, false)["issue"].(obj)
	}
	failed := link(b)
	if failed["authorVerification"].(obj)["outcome"] != "failed" || failed["state"] != "closed" {
		t.Fatal(failed)
	}
	linked := link(c)
	if linked["authorVerification"] != nil || linked["fixedVersionId"] != fix || linked["state"] != "closed" {
		t.Fatal(linked)
	}
	visitor.mustStatus(404, "GET", path+"/2", nil)
	status, detail := visitor.getWork(work, fix)
	public, _ := json.Marshal(detail)
	if status != 200 || len(detail["version"].(obj)["evidence"].([]any)) != 1 || strings.Contains(string(public), b["title"].(string)) || strings.Contains(string(public), b["id"].(string)) {
		t.Fatalf("public evidence leaked: %s", public)
	}
	// Reopening clears the previous repair link; the same version requires fresh evidence.
	reopened := owner.mustStatus(200, "PATCH", path+"/1", obj{"state": "open"})["issue"].(obj)
	if reopened["authorVerification"] != nil || reopened["fixedVersionId"] != nil {
		t.Fatal(reopened)
	}
	expect(start(a, "repair-a-reopened"), "verify")
	call("record_version_evidence", proof(obj{"number": a["number"]}, "passed", "real_environment"), false)
	owner.mustStatus(200, "PATCH", path+"/1", obj{"body": "修改后的问题"})
	expect(start(a, "repair-a-edited"), "verify")
	owner.mustStatus(204, "DELETE", path+"/2", nil)
	call("record_version_evidence", secret, true)
}
