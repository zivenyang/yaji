package api_test

// AR-5 回归：MCP 同工具同键同参重放必须按已认证 actor 重新授权并返回原结果。
//
// /mcp 不经过通用 authMiddleware，MCP handler 只把 actor 显式传给 CallTool；
// mcpReplayGuard 内的 issue 目标复核通过 s.actor(r) 读取身份。重放守卫必须把
// 已认证 actor 放回请求上下文，否则 MCP issue 工具重放会退化为匿名并返回
// unauthorized（本用例在修复前会失败）。

import (
	"fmt"
	"testing"
	"time"
)

func TestMCPManageIssueResolveReplayUsesAuthenticatedActor(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "AR5 MCP 重放所有者")
	workID := owner.createWork("AR5 MCP 重放作品", "site")
	v1 := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("AR5 replay v1"))
	e.publishPublic(t, owner, owner, workID, v1["id"].(string))
	v2 := owner.createVersion(workID, "v1.0.1", "index.html", htmlDoc("AR5 replay v2"))
	owner.confirmVersionLegal(workID, v2["id"].(string))
	owner.publish(workID, v2["id"].(string))
	token, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/callback", "yaji:read yaji:publish yaji:feedback")

	bad, created := mcpCallTool(t, e.origin, token, "yaji_create_issue", map[string]any{
		"workId": workID, "title": "AR5 MCP 重放 Issue", "body": "AR5 MCP 重放正文",
	}, "")
	if bad {
		t.Fatalf("MCP 创建 Issue 失败: %+v", created)
	}
	obj, _ := created["object"].(map[string]any)
	issue, _ := obj["issue"].(map[string]any)
	issueID, _ := issue["id"].(string)
	number, _ := issue["number"].(float64)
	if issueID == "" || number == 0 {
		t.Fatalf("创建 Issue 响应缺少 issue id/number: %+v", created)
	}
	key := fmt.Sprintf("ar5-mcp-replay-%d", time.Now().UnixNano())
	args := map[string]any{
		"workId": workID, "number": number, "action": "resolve", "fixedVersionId": v2["id"].(string),
	}
	bad, first := mcpCallTool(t, e.origin, token, "yaji_manage_issue", args, key)
	if bad {
		t.Fatalf("MCP resolve 首次调用失败: %+v", first)
	}
	opID, _ := first["operationId"].(string)
	if opID == "" {
		t.Fatalf("MCP resolve 首次结果缺少 operationId: %+v", first)
	}
	// 同键同参重放：必须返回原结果，不得因 /mcp 无 context actor 退化为匿名。
	bad, replay := mcpCallTool(t, e.origin, token, "yaji_manage_issue", args, key)
	if bad {
		t.Fatalf("MCP issue 工具同键同参重放不应返回错误（修复前为 unauthorized）: %+v", replay)
	}
	if replay["idempotentReplayed"] != true {
		t.Fatalf("重放应标记 idempotentReplayed=true: %+v", replay)
	}
	if got, _ := replay["operationId"].(string); got != opID {
		t.Fatalf("重放应返回原 operationId=%s，实际 %s", opID, got)
	}
	if got := countAudit(t, e, "issue.resolve", issueID); got != 1 {
		t.Fatalf("重放不得新增 issue.resolve success 审计，实际 %d", got)
	}
	// 同键异参：只给结构化冲突 + 安全信息，不回显键/hash/历史正文。
	bad, conflict := mcpCallTool(t, e.origin, token, "yaji_manage_issue", map[string]any{
		"workId": workID, "number": number, "action": "resolve", "fixedVersionId": v1["id"].(string),
	}, key)
	if !bad {
		t.Fatalf("同键异参应返回工具错误: %+v", conflict)
	}
	if code, _ := conflict["code"].(string); code != "idempotency_conflict" {
		t.Fatalf("同键异参应 idempotency_conflict，实际 %q: %+v", code, conflict)
	}
	details, _ := conflict["details"].(map[string]any)
	if reason, _ := details["reason"].(string); reason != "payload_mismatch" {
		t.Fatalf("冲突 details.reason 应为 payload_mismatch: %+v", details)
	}
	// 该 MCP 操作摘要没有可复核的 work/version/issue 引用（objectId=operationId）：
	// 按 fail-closed 不得披露 originalOperationId（有目标引用的 create_work 正控由
	// TestIdempotencyConflictDetailsAndOperationRedaction 覆盖）。
	if op, ok := details["originalOperationId"]; ok {
		t.Fatalf("无可复核目标引用时不得披露 originalOperationId: %+v", op)
	}
	for _, banned := range []string{"key", "request_hash", "response_body"} {
		if _, ok := details[banned]; ok {
			t.Fatalf("冲突 details 不得回显 %q: %+v", banned, details)
		}
	}
}
