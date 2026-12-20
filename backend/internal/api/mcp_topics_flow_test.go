package api_test

import (
	"net/http"
	"testing"
)

func TestMCPTopicsAgentWorkflow(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "MCP 话题作品作者")
	writer := e.register(t, "MCP 话题参与者")
	admin := e.register(t, "MCP 话题管理员")
	e.promoteAdmin(t, admin)
	const redirect = "http://127.0.0.1:53683/callback"
	ownerToken, _, _ := oauthFlowMCP(t, owner, redirect, "yaji:read yaji:feedback yaji:publish")
	writerToken, _, _ := oauthFlowMCP(t, writer, redirect, "yaji:read yaji:feedback")
	readOnlyToken, _, _ := oauthFlowMCP(t, writer, redirect, "yaji:read")

	workID := owner.createWork("MCP 话题主作品", "site")
	version := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("mcp topic host"))
	e.publishPublic(t, owner, admin, workID, version["id"].(string))
	cardWorkID := owner.createWork("MCP 话题分享作品", "doc")
	cardVersion := owner.createVersion(cardWorkID, "v1.0.0", "README.md", []byte("# shared fixed version"))
	e.publishPublic(t, owner, admin, cardWorkID, cardVersion["id"].(string))

	call := func(token, name string, args map[string]any) map[string]any {
		t.Helper()
		isErr, result := mcpCallTool(t, e.origin, token, name, args, "")
		if isErr {
			t.Fatalf("%s failed: %+v", name, result)
		}
		return result
	}

	createdArgs := map[string]any{"workId": workID, "body": "我用 MCP 分享一段体验。", "workCard": map[string]any{
		"workId": cardWorkID, "versionId": cardVersion["id"],
	}}
	isErr, created := mcpCallTool(t, e.origin, ownerToken, "yaji_create_topic", createdArgs, "mcp-topic-create-01")
	if isErr {
		t.Fatalf("create topic failed: %+v", created)
	}
	createdObject := p2MCPObject(t, created)
	topic := createdObject["topic"].(map[string]any)
	topicID := topic["id"].(string)
	if topic["body"] != createdArgs["body"] || topic["workCard"].(map[string]any)["versionId"] != cardVersion["id"] {
		t.Fatalf("话题正文/固定版本卡未正确写入: %+v", topic)
	}
	_, replay := mcpCallTool(t, e.origin, ownerToken, "yaji_create_topic", createdArgs, "mcp-topic-create-01")
	if p2MCPObject(t, replay)["topic"].(map[string]any)["id"] != topicID || replay["idempotentReplayed"] != true {
		t.Fatalf("相同幂等键未安全重放: %+v", replay)
	}

	listed := p2MCPObject(t, call(writerToken, "yaji_list_work_topics", map[string]any{"workId": workID, "limit": 10}))
	if items := listed["items"].([]any); len(items) != 1 || items[0].(map[string]any)["id"] != topicID {
		t.Fatalf("列表不包含公开话题: %+v", listed)
	}
	detail := p2MCPObject(t, call(writerToken, "yaji_get_topic", map[string]any{"topicId": topicID}))
	if detail["topic"].(map[string]any)["id"] != topicID || len(detail["replies"].([]any)) != 0 {
		t.Fatalf("详情未返回话题及回复: %+v", detail)
	}
	if isErr, rejected := mcpCallTool(t, e.origin, readOnlyToken, "yaji_create_topic", map[string]any{"workId": workID, "body": "没有反馈 scope 不应写入"}, ""); !isErr || rejected["code"] != "forbidden" || rejected["details"].(map[string]any)["requiredScope"] != "yaji:feedback" {
		t.Fatalf("read-only token 写话题应因缺 feedback scope 被拒: isErr=%v %+v", isErr, rejected)
	}

	replyArgs := map[string]any{"topicId": topicID, "body": "谢谢，我补上固定版本。", "workCard": map[string]any{
		"workId": cardWorkID, "versionId": cardVersion["id"],
	}}
	isErr, replied := mcpCallTool(t, e.origin, writerToken, "yaji_reply_to_topic", replyArgs, "mcp-topic-reply-01")
	if isErr {
		t.Fatalf("reply failed: %+v", replied)
	}
	reply := p2MCPObject(t, replied)["reply"].(map[string]any)
	replyID := reply["id"].(string)
	if reply["topicId"] != topicID || reply["workCard"].(map[string]any)["versionId"] != cardVersion["id"] {
		t.Fatalf("回复/作品卡结果不正确: %+v", reply)
	}
	_, replyReplay := mcpCallTool(t, e.origin, writerToken, "yaji_reply_to_topic", replyArgs, "mcp-topic-reply-01")
	if replyReplay["idempotentReplayed"] != true {
		t.Fatalf("相同幂等键应重放原回复: %+v", replyReplay)
	}

	// workCard is optional across the MCP adapter for both topic and reply.
	noCardTopicResult := call(ownerToken, "yaji_create_topic", map[string]any{"workId": workID, "body": "MCP 无卡片话题回归检查。"})
	noCardTopic := p2MCPObject(t, noCardTopicResult)["topic"].(map[string]any)
	if noCardTopic["workCard"] != nil {
		t.Fatalf("未附卡的话题不应返回作品卡: %+v", noCardTopic)
	}
	noCardReplyResult := call(writerToken, "yaji_reply_to_topic", map[string]any{"topicId": noCardTopic["id"], "body": "MCP 无卡片回复回归检查。"})
	noCardReply := p2MCPObject(t, noCardReplyResult)["reply"].(map[string]any)
	if noCardReply["workCard"] != nil {
		t.Fatalf("未附卡的回复不应返回作品卡: %+v", noCardReply)
	}

	// The generic replay snapshot must not leak a now-private fixed card.
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+cardWorkID, map[string]any{"visibility": "private"})
	if isErr, rejected := mcpCallTool(t, e.origin, writerToken, "yaji_reply_to_topic", replyArgs, "mcp-topic-reply-01"); !isErr || rejected["code"] != "not_found" {
		t.Fatalf("卡片失效后不得重放旧回复: isErr=%v %+v", isErr, rejected)
	}

	// Reporting supports topic and reply targets through the existing private queue.
	for _, target := range []struct{ kind, id string }{{"topic", topicID}, {"topic_reply", replyID}} {
		isErr, reportResult := mcpCallTool(t, e.origin, writerToken, "yaji_submit_report", map[string]any{
			"workId": workID, "targetType": target.kind, "targetId": target.id,
			"category": "harassment", "detail": "请管理员检查这条话题内容是否违反社区规则。",
		}, "")
		if isErr {
			t.Fatalf("submit report target=%s failed: %+v", target.kind, reportResult)
		}
		report := p2MCPObject(t, reportResult)["report"].(map[string]any)
		if report["targetType"] != target.kind || report["targetId"] != target.id {
			t.Fatalf("举报目标未回传: %+v", report)
		}
	}

	// A reply notifies the author once but never opens an Issue.
	issues := p2MCPObject(t, call(ownerToken, "yaji_list_issues", map[string]any{"workId": workID}))
	if len(issues["items"].([]any)) != 0 {
		t.Fatalf("话题不应自动创建 Issue: %+v", issues)
	}
	notifs := p2MCPObject(t, call(ownerToken, "yaji_list_notifications", map[string]any{"unreadOnly": true}))
	if notifs["unreadCount"] != float64(2) || len(notifs["items"].([]any)) != 2 {
		t.Fatal(notifs)
	}
	seen := map[string]bool{}
	for _, raw := range notifs["items"].([]any) {
		item := raw.(map[string]any)
		payload := item["payload"].(map[string]any)
		if item["type"] != "topic_reply" || len(payload) != 3 || payload["actorDisplayName"] != "MCP 话题参与者" {
			t.Fatal(item)
		}
		seen[payload["replyId"].(string)] = true
		if payload["replyId"] == replyID && payload["topicId"] != topicID {
			t.Fatal(item)
		}
	}
	if !seen[replyID] || !seen[noCardReply["id"].(string)] {
		t.Fatal(notifs)
	}
}
