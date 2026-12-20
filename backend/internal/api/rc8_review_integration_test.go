package api_test

import (
	"reflect"
	"testing"
)

func TestRC8MCPDeletionReceiptReplayAndProjection(t *testing.T) {
	type obj = map[string]any
	e := getEnv(t)
	owner := e.register(t, "删除回执维护者")
	token, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/rc8-delete", "yaji:read yaji:publish yaji:feedback")
	work := owner.createWork("删除回执作品", "site")
	version := owner.createVersion(work, "1.0.0", "index.html", htmlDoc("delete"))["id"].(string)
	e.publishPublic(t, owner, nil, work, version)
	issue := resumeCall(t, e, token, "create_issue", obj{"workId": work, "title": "待删除"})["issue"].(obj)
	args := obj{"workId": work, "number": issue["number"], "deleted": true}
	bad, first := mcpCallTool(t, e.origin, token, "yaji_manage_issue", args, "rc8-delete-replay")
	if bad {
		t.Fatalf("首次删除失败: %+v", first)
	}
	bad, replay := mcpCallTool(t, e.origin, token, "yaji_manage_issue", args, "rc8-delete-replay")
	if bad || replay["idempotentReplayed"] != true || first["operationId"] != replay["operationId"] || !reflect.DeepEqual(first["object"], replay["object"]) {
		t.Fatalf("删除回执重放失败: %+v", replay)
	}
	object, _ := replay["object"].(obj)
	if len(object) != 5 || object["deleted"] != true || object["workId"] != work || object["issueId"] != issue["id"] || object["number"] != issue["number"] || object["operationId"] != replay["operationId"] {
		t.Fatalf("删除回执带出正文: %+v", replay)
	}
	opID, _ := replay["operationId"].(string)
	if opID == "" {
		t.Fatal("删除回执缺少 operationId")
	}
	read, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/rc8-read", "yaji:read")
	if bad, out := mcpCallTool(t, e.origin, read, "yaji_manage_issue", args, "rc8-delete-replay"); !bad || out["object"] != nil {
		t.Fatal("只读凭据不能重放删除", out)
	}
	op := resumeCall(t, e, read, "get_operation", obj{"operationId": opID})
	if op["redacted"] == true || op["result"].(obj)["deleted"] != true {
		t.Fatalf("本人删除操作未投影精简回执: %+v", op)
	}
	if len(op["result"].(obj)) != 4 || countAudit(t, e, "issue.delete", issue["id"].(string)) != 1 {
		t.Fatal(op)
	}
	other := e.register(t, "接手作品的人")
	if _, err := e.store.Exec(t.Context(), `update works set owner_id=$1 where id=$2`, other.userID, work); err != nil {
		t.Fatal(err)
	}
	if bad, out := mcpCallTool(t, e.origin, token, "yaji_manage_issue", args, "rc8-delete-replay"); !bad || out["object"] != nil {
		t.Fatal("失去作品所有权后仍可重放", out)
	}
	if op := resumeCall(t, e, read, "get_operation", obj{"operationId": opID}); op["redacted"] != true || op["result"] != nil {
		t.Fatal(op)
	}
}

func TestIssuePatchDeletionReceipt(t *testing.T) {
	type obj = map[string]any
	f := newResolutionFixture(t)
	e := f.env
	admin := e.register(t, "治理人员")
	e.promoteAdmin(t, admin)
	headers := map[string]string{"Idempotency-Key": "delete-issue-http"}
	in := obj{"deleted": true}
	code, first, h := f.owner.json("PATCH", f.path, in, headers)
	op := h.Get("X-Operation-Id")
	if code != 200 || op == "" || first["operationId"] != op {
		t.Fatal(code, first)
	}
	expected := obj{"deleted": true, "workId": f.work, "issueId": f.issue, "number": float64(1), "operationId": op}
	code, again, h := f.owner.json("PATCH", f.path, in, headers)
	if code != 200 || !reflect.DeepEqual(again, expected) || !reflect.DeepEqual(first, again) || h.Get("Idempotent-Replayed") != "true" || h.Get("X-Operation-Id") != op || countAudit(t, e, "issue.delete", f.issue) != 1 {
		t.Fatal(code, again)
	}
	delete(expected, "operationId")
	path := "/api/operations/" + op
	if receipt := f.owner.mustStatus(200, "GET", path, nil); receipt["redacted"] == true || !reflect.DeepEqual(receipt["result"], expected) {
		t.Fatal(receipt)
	}
	if receipt := admin.mustStatus(200, "GET", path, nil); receipt["redacted"] != true || receipt["result"] != nil {
		t.Fatal(receipt)
	}
	f.reporter.mustStatus(404, "GET", path, nil)
	f.owner.mustStatus(404, "GET", f.path, nil)
}
