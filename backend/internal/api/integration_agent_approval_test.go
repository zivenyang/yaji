package api_test

import (
	"context"
	"net/http"
	"testing"
)

// Exercises the existing identity/scope/decision contract. It is deliberately
// NOT evidence that a human or an organization approval channel was present.
func TestAgentFirstPublicApproval(t *testing.T) {
	e := getEnv(t)
	// P1 默认 auto 放行；本用例专门验证 manual 模式审批身份/scope/状态机。
	e.setPublishReview(t, "manual")
	owner := e.register(t, "首次公开发起人")
	e.promoteAdmin(t, owner) // self-approval must fail even with admin scope
	approver := e.register(t, "独立审批者")
	e.promoteAdmin(t, approver)
	const cb = "http://127.0.0.1:53682/callback"
	ownerToken, _, _ := oauthFlowMCP(t, owner, cb, "yaji:read yaji:publish yaji:admin")
	adminToken, _, _ := oauthFlowMCP(t, approver, cb, "yaji:read yaji:admin")
	viewer := e.newClient()
	viewer.t = t
	work := owner.createWork("首次公开待验作品", "site")
	v := owner.createVersion(work, "v1.0.0", "index.html", htmlDoc("first public"))
	owner.confirmVersionLegal(work, v["id"].(string))
	owner.publish(work, v["id"].(string))

	call := func(token, name, key string, args map[string]any, want string) map[string]any {
		t.Helper()
		failed, out := mcpCallTool(t, e.origin, token, name, args, key)
		if failed != (want != "") || (failed && out["code"] != want) {
			t.Fatalf("%s: want error %q, got %+v", name, want, out)
		}
		return out
	}
	visibility := map[string]any{"workId": work, "visibility": "public"}
	request := func(key string) string {
		t.Helper()
		out := call(ownerToken, "yaji_set_work_visibility", key, visibility, "")
		if out["status"] != "pending_approval" {
			t.Fatalf("expected pending, got %+v", out)
		}
		if status, _ := viewer.getWork(work, ""); status != 404 {
			t.Fatalf("pending work exposed: HTTP %d", status)
		}
		return out["object"].(map[string]any)["approvalId"].(string)
	}
	approve := func(token, id, key, want string) map[string]any {
		t.Helper()
		return call(token, "yaji_approve_action", key, map[string]any{"approvalId": id, "reason": "仅测试合成样本首次公开"}, want)
	}
	state := func(id, want string) {
		t.Helper()
		out := call(ownerToken, "yaji_get_approval", "", map[string]any{"approvalId": id}, "")
		if out["object"].(map[string]any)["status"] != want {
			t.Fatalf("approval %s: want %s, got %+v", id, want, out)
		}
	}

	stale := request("public-request-stale")
	state(stale, "pending")
	approve(ownerToken, stale, "public-self-approval", "approval_self")
	call(ownerToken, "yaji_set_work_tags", "public-edit-revision", map[string]any{"workId": work, "tags": []string{"修订"}}, "")
	approve(adminToken, stale, "public-approval-stale", "stale")
	state(stale, "cancelled")
	expired := request("public-request-expired")
	if _, err := e.store.Exec(context.Background(), `update approvals set expires_at=now()-interval '1 second' where id=$1`, expired); err != nil {
		t.Fatal(err)
	}
	state(expired, "expired")
	list := call(adminToken, "yaji_list_pending_approvals", "", map[string]any{"status": "expired"}, "")
	rows := mcpObject(t, list)["items"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["id"] != expired {
		t.Fatal(list)
	}
	overview := call(adminToken, "yaji_get_admin_overview", "", map[string]any{}, "")
	if mcpObject(t, overview)["pendingApprovals"] != float64(0) {
		t.Fatalf("已到期的审批不得计入待办: %+v", overview)
	}
	var stored string
	if err := e.store.QueryRow(context.Background(), `select status from approvals where id=$1`, expired).Scan(&stored); err != nil || stored != "pending" {
		t.Fatalf("查询应只投影审批过期状态，实际 %q (%v)", stored, err)
	}
	approve(adminToken, expired, "public-approval-expired", "approval_expired")
	state(expired, "expired")
	pending := request("public-request-final")
	out := approve(adminToken, pending, "public-approval-final", "")
	state(pending, "consumed")
	approve(adminToken, pending, "public-approval-repeat", "approval_consumed")
	if status, _ := viewer.getWork(work, ""); status != http.StatusOK {
		t.Fatalf("approved work unavailable: HTTP %d", status)
	}
	result := call(ownerToken, "yaji_get_work", "", map[string]any{"workId": work}, "")
	if result["object"].(map[string]any)["work"].(map[string]any)["visibility"] != "public" {
		t.Fatal("requester cannot observe public result")
	}
	t.Logf("work=%s stale=%s expired=%s consumed=%s approvalOperation=%s", work, stale, expired, pending, out["operationId"])
}
