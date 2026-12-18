package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"yaji/internal/auth"
	"yaji/internal/config"
	"yaji/internal/httpx"
	"yaji/internal/mcp"
	"yaji/internal/model"
)

func TestProfilesAndGuides(t *testing.T) {
	actor := &auth.Actor{User: model.User{Role: "member"}, AuthType: auth.AuthBearer, Scopes: map[string]bool{auth.ScopeRead: true, auth.ScopePublish: true, auth.ScopeFeedback: true, auth.ScopeSocial: true}}
	h := mcp.Handler{Backend: &Server{Cfg: &config.Config{UploadPutGrantEnabled: true}}, Authenticate: func(_ *http.Request) (*auth.Actor, *httpx.APIError) { return actor, nil }}
	request := func(mode, method, params string) (int, map[string]any) {
		t.Helper()
		r := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":`+params+`}`))
		r.Header.Set(mcp.ProfileHeader, mode)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var out struct {
			Result map[string]any `json:"result"`
		}
		if json.Unmarshal(w.Body.Bytes(), &out) != nil || w.Code != 200 {
			t.Fatalf("%s: %s", method, w.Body.String())
		}
		return w.Body.Len(), out.Result
	}
	prev := 0
	for _, mode := range []string{"use", "publish", "maintain", "full"} {
		size, result := request(mode, "tools/list", "{}")
		tools := result["tools"].([]any)
		names := map[string]bool{}
		for _, item := range tools {
			m := item.(map[string]any)
			names[m["name"].(string)] = true
		}
		t.Logf("%s: %d tools, %d bytes", mode, len(tools), size)
		if size <= prev || !names["yaji_get_guide"] || !names["yaji_get_capability"] || names["yaji_approve_action"] || names["yaji_create_version"] != (mode != "use") || names["yaji_manage_issue"] != (mode == "maintain" || mode == "full") || names["yaji_get_creator_impact"] != (mode == "maintain" || mode == "full") {
			t.Fatalf("profile %s: %v", mode, names)
		}
		for _, name := range []string{"yaji_list_notifications", "yaji_mark_notification_read", "yaji_get_exhibition", "yaji_edit_exhibition", "yaji_set_curation", "yaji_set_representative_work", "yaji_fork_version", "yaji_list_work_topics", "yaji_get_topic", "yaji_create_topic", "yaji_reply_to_topic"} {
			if names[name] != (mode == "maintain" || mode == "full") {
				t.Fatalf("%s: unexpected visibility for %s", mode, name)
			}
		}
		prev = size
	}
	_, out := request("use", "resources/list", "{}")
	if len(out["resources"].([]any)) != 4 {
		t.Fatal(out)
	}
	_, out = request("use", "resources/read", `{"uri":"yaji://guides/resume"}`)
	if !strings.Contains(out["contents"].([]any)[0].(map[string]any)["text"].(string), "yaji_advance_task") {
		t.Fatal(out)
	}
	_, out = request("maintain", "resources/read", `{"uri":"yaji://guides/maintain"}`)
	maintainGuide := out["contents"].([]any)[0].(map[string]any)["text"].(string)
	for _, want := range []string{"yaji_list_work_topics", "yaji_reply_to_topic", "targetType=topic|topic_reply", "没有 Topic↔Issue"} {
		if !strings.Contains(maintainGuide, want) {
			t.Fatalf("动态 maintain 指引缺少话题 Agent 规则 %q: %s", want, maintainGuide)
		}
	}
}
