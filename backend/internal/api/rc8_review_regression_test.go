package api

import (
	"encoding/json"
	"testing"
)

func TestRC8MCPQueryObjectIDUsesNestedTarget(t *testing.T) {
	issueID := "iss_target"
	topicID := "top_target"
	if got := toolObjectID("yaji_get_issue", map[string]any{
		"issue":        map[string]any{"id": issueID},
		"sourceTopics": []any{map[string]any{"id": topicID}},
		"fix":          map[string]any{"versionId": "ver_fix"},
	}); got != issueID {
		t.Fatalf("get_issue objectId = %q, want %q", got, issueID)
	}
	if got := toolObjectID("yaji_get_topic", map[string]any{
		"topic":        map[string]any{"id": topicID},
		"linkedIssues": []any{map[string]any{"id": issueID}},
	}); got != topicID {
		t.Fatalf("get_topic objectId = %q, want %q", got, topicID)
	}
}

func TestRC8DeletionReceiptRejectsExpandedIssueBody(t *testing.T) {
	receipt := map[string]any{
		"workId": "wk_work", "issueId": "iss_issue", "number": 3,
		"deleted": true, "operationId": "op_delete",
	}
	raw, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := deletionReceipt(raw); !ok || got.IssueID != "iss_issue" || got.Number != 3 {
		t.Fatalf("valid compact receipt rejected: %+v %v", got, ok)
	}
	receipt["issue"] = map[string]any{"id": "iss_issue", "body": "private"}
	raw, _ = json.Marshal(receipt)
	if _, ok := deletionReceipt(raw); ok {
		t.Fatal("expanded issue response accepted as deletion receipt")
	}
}
