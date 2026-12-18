package policy

import (
	"testing"
	"yaji/internal/workstate"
)

func TestEvaluateTopicVisibilityAndWrites(t *testing.T) {
	topic := TopicFacts{ID: "top_1", WorkID: "wk_1", AuthorID: "usr_reader"}
	reader := p2Viewer()
	cases := []struct {
		name    string
		viewer  Viewer
		work    WorkFacts
		topic   TopicFacts
		action  Action
		allowed bool
		code    string
		public  bool
	}{
		{"访客可读公开话题", GuestViewer(), p2PublicWork(), topic, ActionReadTopics, true, "", true},
		{"普通成员可发言", reader, p2PublicWork(), TopicFacts{}, ActionWriteTopic, true, "", false},
		{"访客不能发言", GuestViewer(), p2PublicWork(), TopicFacts{}, ActionWriteTopic, false, codeUnauthorized, false},
		{"匿名读内部讨论404", GuestViewer(), p2InternalWork(), topic, ActionReadTopics, false, codeTopicNotFound, false},
		{"隐藏话题普通读者404", reader, p2PublicWork(), TopicFacts{ID: "top_1", Hidden: true}, ActionReadTopic, false, codeTopicNotFound, false},
		{"隐藏话题作者可读", p2Owner(), p2PublicWork(), TopicFacts{ID: "top_1", Hidden: true}, ActionReadTopic, true, "", false},
		{"关闭讨论后普通读者404", reader, p2DisabledWork(), topic, ActionReadTopic, false, codeTopicNotFound, false},
		{"归档后禁止回复", reader, p2ArchivedWork(), topic, ActionReplyTopic, false, workstate.CodeWorkArchived, false},
		{"归档后允许举报", reader, p2ArchivedWork(), topic, ActionWriteTopicReport, true, "", false},
		{"管理员缺scope不能治理", p2AdminNoScope(), p2PublicWork(), topic, ActionAdminModerateTopic, false, codeForbidden, false},
		{"管理员可治理公开话题", p2Admin(), p2PublicWork(), topic, ActionAdminModerateTopic, true, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := EvaluateTopic(tc.viewer, tc.work, tc.topic, tc.action)
			if d.Allowed != tc.allowed || d.ErrorCode != tc.code {
				t.Fatalf("decision=%+v want allowed=%v code=%q", d, tc.allowed, tc.code)
			}
			if tc.allowed && d.Cache == CachePublic30s != tc.public {
				t.Fatalf("public cache=%q want public=%v", d.Cache, tc.public)
			}
		})
	}
}
