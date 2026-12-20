package notifications

import (
	"reflect"
	"testing"
)

func TestDiscussionPayload(t *testing.T) {
	raw := map[string]any{"topicId": "top_1", "replyId": "rep_1", "versionId": "ver_1", "issueNumber": 5, "title": "问题标题", "body": "正文", "actorDisplayName": "显示名", "semver": "9.9.9", "internalReason": "内部理由"}
	for _, tt := range []struct {
		kind string
		want map[string]any
	}{
		{TypeTopicReply, map[string]any{"topicId": "top_1", "replyId": "rep_1"}},
		{TypeTopicResolved, map[string]any{"topicId": "top_1", "versionId": "ver_1"}},
		{TypeIssueFixed, map[string]any{"versionId": "ver_1"}},
	} {
		if err := ValidateEvent(Event{Type: tt.kind, UserID: "usr_1"}); err != nil {
			t.Fatal(err)
		}
		got := eventPayload(tt.kind, raw)
		if !reflect.DeepEqual(got, tt.want) {
			t.Fatalf("%s got %+v", tt.kind, got)
		}
	}
	if len(eventPayload(TypeTopicReply, map[string]any{"topicId": raw})) != 0 {
		t.Fatal("embedded payload accepted")
	}
}
