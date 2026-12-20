package api

import (
	"strings"
	"testing"

	"yaji/internal/auth"
	"yaji/internal/mcp"
)

func TestTopicToolsContractAndAgentBoundaries(t *testing.T) {
	s := &Server{}
	tools := s.TopicTools()
	want := map[string]string{
		"yaji_list_work_topics":   auth.ScopeRead,
		"yaji_get_topic":          auth.ScopeRead,
		"yaji_create_topic":       auth.ScopeFeedback,
		"yaji_reply_to_topic":     auth.ScopeFeedback,
		"yaji_manage_topic_issue": auth.ScopePublish,
	}
	if len(tools) != len(want) {
		t.Fatalf("话题 MCP 工具应为 %d 个，实际 %d", len(want), len(tools))
	}
	for _, tool := range tools {
		if want[tool.Name] != tool.Scope {
			t.Fatalf("%s scope=%q want=%q", tool.Name, tool.Scope, want[tool.Name])
		}
		if strings.TrimSpace(tool.Description) == "" || tool.InputSchema["type"] != "object" {
			t.Fatalf("%s 缺少工具描述或对象 schema: %+v", tool.Name, tool)
		}
		props, _ := tool.InputSchema["properties"].(map[string]any)
		if tool.ReadOnly != (tool.Name == "yaji_list_work_topics" || tool.Name == "yaji_get_topic") {
			t.Fatalf("%s 只读标记不正确", tool.Name)
		}
		if tool.Scope == auth.ScopeFeedback {
			if _, ok := props["idempotency_key"]; !ok {
				t.Fatalf("%s 缺少幂等键", tool.Name)
			}
		}
		if tool.Name == "yaji_create_topic" || tool.Name == "yaji_reply_to_topic" {
			if !strings.Contains(tool.Description, "用户明确委托") || !strings.Contains(tool.Description, "不会自动") {
				t.Fatalf("%s 未明确公开发言授权边界: %s", tool.Name, tool.Description)
			}
		}
	}
	if got := TopicToolStatus("yaji_reply_to_topic"); got != "replied" {
		t.Fatalf("reply status=%q", got)
	}
	if len(TopicToolNextSteps("yaji_create_topic", "created")) == 0 || len(TopicErrorNextSteps("topic_not_found")) == 0 {
		t.Fatal("话题工具成功路径或错误路径缺少 nextSteps")
	}
	var report *mcp.Tool
	for i := range s.P2Tools() {
		tool := s.P2Tools()[i]
		if tool.Name == "yaji_submit_report" {
			report = &tool
			break
		}
	}
	if report == nil {
		t.Fatal("缺少 yaji_submit_report")
	}
	reportProps := report.InputSchema["properties"].(map[string]any)
	if _, ok := reportProps["targetType"]; !ok {
		t.Fatal("yaji_submit_report 缺少话题目标类型")
	}
	if _, ok := reportProps["targetId"]; !ok {
		t.Fatal("yaji_submit_report 缺少话题目标 ID")
	}
	if len(errorNextSteps("topic_not_found")) == 0 || len(errorNextSteps("rate_limited")) == 0 {
		t.Fatal("话题错误码未接入 MCP nextSteps")
	}
	all := s.Tools()
	seen := map[string]bool{}
	for _, tool := range all {
		if seen[tool.Name] {
			t.Fatalf("Tools() 中话题工具重复：%s", tool.Name)
		}
		seen[tool.Name] = true
	}
}
