package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// TestA04MCPAppealRejectAudit 覆盖 A-04：reject 申诉必须在业务事务内写真实 aud_，
// MCP 返回该 auditId；同键重放（A-07）返回首次成功且审计不新增。
func TestA04MCPAppealRejectAudit(t *testing.T) {
	e := getEnv(t)
	fx := setupRegistrySecurityFixture(t, e, "A-04 申诉驳回审计")
	const cb = "http://127.0.0.1:53682/callback"
	ownerToken, _, _ := oauthFlowScope(t, fx.owner, cb, "yaji:read yaji:publish")
	adminToken, _, _ := oauthFlowScope(t, fx.admin, cb, "yaji:read yaji:admin")

	td := fx.admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+fx.workID+"/takedown",
		map[string]any{"category": "security", "internalReason": "A-04 驳回审计测试"})
	actionID, _ := td["actionId"].(string)
	bad, appealOut := mcpCallTool(t, e.origin, ownerToken, "yaji_submit_appeal", map[string]any{
		"workId": fx.workID, "message": "A-04 申诉：请复核该下架决定（测试）",
	}, "a04-appeal-1")
	if bad {
		t.Fatalf("提交申诉失败: %+v", appealOut)
	}
	appealID, _ := mcpObject(t, appealOut)["id"].(string)
	bad, rejected := mcpCallTool(t, e.origin, adminToken, "yaji_decide_appeal", map[string]any{
		"appealId": appealID, "decision": "rejected", "reason": "A-04 驳回并写真实审计",
	}, "a04-decide-reject-1")
	if bad {
		t.Fatalf("驳回申诉失败: %+v", rejected)
	}
	obj := mcpObject(t, rejected)
	auditID, _ := obj["auditId"].(string)
	if !strings.HasPrefix(auditID, "aud_") {
		t.Fatalf("A-04：驳回申诉必须返回真实 aud_ auditId，实际 %+v", obj)
	}
	if obj["status"] != "rejected" || obj["restored"] != false {
		t.Fatalf("驳回结果形状错误: %+v", obj)
	}
	// 审计行必须存在且就是返回的 id。
	var n int
	if err := e.store.QueryRow(context.Background(), `select count(*) from audit where id=$1 and action='appeal.decide' and target_id=$2`,
		auditID, appealID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("A-04：驳回审计行缺失或不匹配: n=%d err=%v", n, err)
	}
	// 作品保持下架（rejected 不恢复）。
	var state string
	if err := e.store.QueryRow(context.Background(), `select moderation_state from works where id=$1`, fx.workID).Scan(&state); err != nil || state != "taken_down" {
		t.Fatalf("A-04：rejected 后作品应保持 taken_down，实际 %q err=%v", state, err)
	}
	// A-07：同键重放返回首次成功（审计不新增）。
	bad, replay := mcpCallTool(t, e.origin, adminToken, "yaji_decide_appeal", map[string]any{
		"appealId": appealID, "decision": "rejected", "reason": "A-04 驳回并写真实审计",
	}, "a04-decide-reject-1")
	if bad {
		t.Fatalf("A-07：驳回申诉自身终态重放应返回首次成功: %+v", replay)
	}
	if replayed, _ := replay["idempotentReplayed"].(bool); !replayed {
		t.Fatalf("A-07：驳回重放应标记 idempotentReplayed: %+v", replay)
	}
	replayObj := mcpObject(t, replay)
	if replayObj["auditId"] != auditID {
		t.Fatalf("A-07：重放不得新增 auditId（期望 %s，实际 %+v）", auditID, replayObj["auditId"])
	}
	var audits int
	if err := e.store.QueryRow(context.Background(), `select count(*) from audit where action='appeal.decide' and target_id=$1`, appealID).Scan(&audits); err != nil || audits != 1 {
		t.Fatalf("A-07：重放后审计应仍为 1 条，实际 %d err=%v", audits, err)
	}
	_ = actionID
}

// TestA06MCPApprovalToolsDisabledInAutoMode 覆盖 A-06：publishReview=auto 时审批列表/批准
// 工具统一 409 manual_mode_disabled（与 HTTP 同一开关），不得静默成功。
func TestA06MCPApprovalToolsDisabledInAutoMode(t *testing.T) {
	e := getEnv(t)
	admin := e.register(t, "A-06 自动模式管理员")
	e.promoteAdmin(t, admin)
	const cb = "http://127.0.0.1:53682/callback"
	adminToken, _, _ := oauthFlowScope(t, admin, cb, "yaji:read yaji:admin")
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"yaji_list_pending_approvals", map[string]any{}},
		{"yaji_approve_action", map[string]any{"approvalId": "apr_missing", "reason": "A-06 auto 模式应拒绝"}},
		{"yaji_deny_action", map[string]any{"approvalId": "apr_missing", "reason": "A-06 auto 模式应拒绝"}},
	} {
		bad, out := mcpCallTool(t, e.origin, adminToken, tc.tool, tc.args, "")
		if !bad {
			t.Fatalf("A-06：auto 模式下 %s 不应成功: %+v", tc.tool, out)
		}
		if code, _ := out["code"].(string); code != "manual_mode_disabled" {
			t.Fatalf("A-06：%s 错误码期望 manual_mode_disabled，实际 %q %+v", tc.tool, code, out)
		}
	}
}

// TestA07HTTPAndMCPOwnTerminalReplay 覆盖 A-07：同 actor/key/body 首次成功后，动作自身
// 终态（已归档/已撤回）重放返回首次成功、不新增 operationId/auditId；独立变化仍拒绝。
func TestA07HTTPAndMCPOwnTerminalReplay(t *testing.T) {
	e := getEnv(t)
	fx := setupRegistrySecurityFixture(t, e, "A-07 自身终态重放")
	const cb = "http://127.0.0.1:53682/callback"
	// HTTP：归档成功后同键重放 → 200 + Idempotent-Replayed。
	key := "a07-http-archive-1"
	status, out, hdr := fx.owner.json(http.MethodPost, "/api/works/"+fx.workID+"/archive", map[string]any{},
		map[string]string{"Idempotency-Key": key})
	if status != http.StatusOK {
		t.Fatalf("首次归档失败: %d %+v", status, out)
	}
	status, out, hdr = fx.owner.json(http.MethodPost, "/api/works/"+fx.workID+"/archive", map[string]any{},
		map[string]string{"Idempotency-Key": key})
	if status != http.StatusOK || hdr.Get("Idempotent-Replayed") != "true" {
		t.Fatalf("A-07：归档自身终态重放期望 200+Idempotent-Replayed，实际 %d hdr=%v %+v", status, hdr, out)
	}

	// MCP：撤回版本自身终态重放 → 返回首次结果且不新增审计（独立作品，避免归档态影响发版）。
	fxW := setupRegistrySecurityFixture(t, e, "A-07 撤回重放")
	ownerWToken, _, _ := oauthFlowScope(t, fxW.owner, cb, "yaji:read yaji:publish")
	v := fxW.owner.createVersion(fxW.workID, "v1.2.0", "index.html", htmlDoc("A-07 撤回版本"))
	vID, _ := v["id"].(string)
	fxW.owner.confirmVersionLegal(fxW.workID, vID)
	fxW.owner.publish(fxW.workID, vID)
	bad, first := mcpCallTool(t, e.origin, ownerWToken, "yaji_withdraw_version", map[string]any{
		"workId": fxW.workID, "versionId": vID, "reason": "A-07 撤回用于自身终态重放",
	}, "a07-mcp-withdraw-1")
	if bad {
		t.Fatalf("首次撤回失败: %+v", first)
	}
	firstObj := mcpObject(t, first)
	firstOp, _ := firstObj["operationId"].(string)
	bad, replay := mcpCallTool(t, e.origin, ownerWToken, "yaji_withdraw_version", map[string]any{
		"workId": fxW.workID, "versionId": vID, "reason": "A-07 撤回用于自身终态重放",
	}, "a07-mcp-withdraw-1")
	if bad {
		t.Fatalf("A-07：撤回版本自身终态重放应返回首次成功: %+v", replay)
	}
	if replayed, _ := replay["idempotentReplayed"].(bool); !replayed {
		t.Fatalf("A-07：撤回重放应标记 idempotentReplayed: %+v", replay)
	}
	if replayObj := mcpObject(t, replay); replayObj["operationId"] != firstOp {
		t.Fatalf("A-07：重放不得新增 operationId（期望 %s，实际 %+v）", firstOp, replayObj["operationId"])
	}
	var audits int
	if err := e.store.QueryRow(context.Background(), `select count(*) from audit where action='version.withdraw' and target_id=$1`, vID).Scan(&audits); err != nil || audits != 1 {
		t.Fatalf("A-07：撤回重放后审计应仍为 1 条，实际 %d err=%v", audits, err)
	}

	// MCP：归档自身终态重放（使用新作品，避免上一个已归档影响）。
	fx2 := setupRegistrySecurityFixture(t, e, "A-07 MCP 归档重放")
	owner2Token, _, _ := oauthFlowScope(t, fx2.owner, cb, "yaji:read yaji:publish")
	bad, a1 := mcpCallTool(t, e.origin, owner2Token, "yaji_archive_work", map[string]any{
		"workId": fx2.workID,
	}, "a07-mcp-archive-1")
	if bad {
		t.Fatalf("首次归档失败: %+v", a1)
	}
	bad, a2 := mcpCallTool(t, e.origin, owner2Token, "yaji_archive_work", map[string]any{
		"workId": fx2.workID,
	}, "a07-mcp-archive-1")
	if bad {
		t.Fatalf("A-07：归档自身终态重放应返回首次成功: %+v", a2)
	}
	if replayed, _ := a2["idempotentReplayed"].(bool); !replayed {
		t.Fatalf("A-07：归档重放应标记 idempotentReplayed: %+v", a2)
	}
}
