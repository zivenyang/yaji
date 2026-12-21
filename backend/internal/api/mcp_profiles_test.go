package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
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
	server := &Server{Cfg: &config.Config{UploadPutGrantEnabled: true}}
	h := mcp.Handler{Backend: server, Authenticate: func(_ *http.Request) (*auth.Actor, *httpx.APIError) { return actor, nil }}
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
	byProfile := map[string]map[string]bool{}
	prev := 0
	for _, mode := range []string{"use", "publish", "maintain", "full"} {
		size, result := request(mode, "tools/list", "{}")
		tools := result["tools"].([]any)
		names := map[string]bool{}
		for _, item := range tools {
			m := item.(map[string]any)
			name := m["name"].(string)
			names[name] = true
			meta := m["_meta"].(map[string]any)["yaji"].(map[string]any)
			scope := meta["requiredScope"].(string)
			if !actor.HasScope(scope) || meta["hostOnly"] != (name == "yaji_issue_upload_grant" || name == "yaji_create_download_ticket") {
				t.Fatalf("%s: invalid discovery metadata %v", name, meta)
			}
			readOnly := m["annotations"].(map[string]any)["readOnlyHint"].(bool)
			if mode == "use" && !readOnly {
				t.Fatalf("use should expose only queries, got %s", name)
			}
			wantReadOnly := name != "yaji_mark_notification_read" && name != "yaji_list_issue_labels"
			if scope == auth.ScopeRead && readOnly != wantReadOnly {
				t.Fatalf("%s: readOnlyHint=%v", name, readOnly)
			}
		}
		byProfile[mode] = names
		if !names["yaji_get_version_quality"] {
			t.Errorf("profile %s must include version quality", mode)
		}
		if !names["yaji_preview_reuse"] {
			t.Errorf("profile %s must expose the read-only reuse preview", mode)
		}
		t.Logf("%s: %d tools, %d bytes", mode, len(tools), size)
		if size <= prev || !names["yaji_get_guide"] || !names["yaji_get_capability"] || names["yaji_approve_action"] || names["yaji_preview_action"] != (mode != "use") || names["yaji_create_version"] != (mode != "use") || names["yaji_manage_issue"] != (mode == "maintain" || mode == "full") || names["yaji_get_creator_impact"] != (mode == "maintain" || mode == "full") {
			t.Fatalf("profile %s: %v", mode, names)
		}
		for _, name := range []string{"yaji_get_notification_preferences", "yaji_set_notification_preferences", "yaji_manage_topic_issue", "yaji_list_my_issues", "yaji_submit_report", "yaji_list_my_reports", "yaji_list_notifications", "yaji_mark_notification_read", "yaji_get_exhibition", "yaji_edit_exhibition", "yaji_set_curation", "yaji_set_representative_work", "yaji_fork_version", "yaji_list_work_topics", "yaji_get_topic", "yaji_create_topic", "yaji_reply_to_topic"} {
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
	// 每一份指南在推荐用途和完整角色授权下都必须可执行。resume 为指南主题，沿用 publish 的清单。
	toolName := regexp.MustCompile("yaji_[a-z0-9_]+")
	guideText := map[string]string{}
	for _, topic := range topics {
		mode := topic
		if topic == "resume" {
			mode = "publish"
		}
		_, res := request(mode, "resources/read", `{"uri":"yaji://guides/`+topic+`"}`)
		guideText[topic] = res["contents"].([]any)[0].(map[string]any)["text"].(string)
		_, guide, err := server.dispatchGuide(t.Context(), actor, mustJSON(map[string]string{"topic": topic}))
		if err != nil || guide["guide"] != guideText[topic] {
			t.Fatalf("%s: resource and tool disagree: %v", topic, err)
		}
		for _, name := range toolName.FindAllString(guideText[topic], -1) {
			if !byProfile[mode][name] {
				t.Errorf("%s 指引中的 %s 在 %s 未发现", topic, name, mode)
			}
		}
	}
	if !strings.Contains(guideText["resume"], "yaji_advance_task") {
		t.Fatal(guideText["resume"])
	}
	maintainGuide := guideText["maintain"]
	for _, want := range []string{"yaji_list_work_topics", "yaji_reply_to_topic", "yaji_submit_report", "targetType=topic|topic_reply", "yaji_manage_topic_issue", "仅限公开"} {
		if !strings.Contains(maintainGuide, want) {
			t.Fatalf("动态 maintain 指引缺少话题 Agent 规则 %q: %s", want, maintainGuide)
		}
	}

	actor.Scopes = map[string]bool{auth.ScopeRead: true}
	_, out = request("maintain", "tools/list", "{}")
	queries := map[string]bool{}
	for _, item := range out["tools"].([]any) {
		m := item.(map[string]any)
		if m["_meta"].(map[string]any)["yaji"].(map[string]any)["requiredScope"] != auth.ScopeRead {
			t.Errorf("未授权的工具出现在清单中 %s", m["name"])
		}
		queries[m["name"].(string)] = true
	}
	for _, name := range []string{"yaji_get_task", "yaji_get_approval", "yaji_get_operation", "yaji_list_my_issues", "yaji_list_notifications", "yaji_list_my_reports", "yaji_preview_action", "yaji_preview_reuse"} {
		if !queries[name] {
			t.Errorf("进度查询不应要求发布权限 %s", name)
		}
	}
	_, denied := request("maintain", "tools/call", `{"name":"yaji_submit_report","arguments":{}}`)
	if denied["isError"] != true || denied["structuredContent"].(map[string]any)["code"] != "forbidden" {
		t.Fatalf("缺少 feedback 时不得接受举报: %+v", denied)
	}
	server.Cfg.UploadPutGrantEnabled = false
	actor.Scopes[auth.ScopePublish] = true
	_, out = request("publish", "tools/list", "{}")
	for _, item := range out["tools"].([]any) {
		if item.(map[string]any)["name"] == "yaji_issue_upload_grant" {
			t.Fatal("实例未启用的票据工具不应出现")
		}
	}
	actor.User.Role = "admin"
	actor.Scopes[auth.ScopeAdmin] = true
	for _, review := range []string{"manual", "auto"} {
		server.Cfg.PublishReview = review
		_, out = request("full", "tools/list", "{}")
		names := map[string]bool{}
		for _, item := range out["tools"].([]any) {
			names[item.(map[string]any)["name"].(string)] = true
		}
		for _, name := range []string{"yaji_list_pending_approvals", "yaji_approve_action", "yaji_deny_action"} {
			if names[name] != (review == "manual") {
				t.Errorf("%s 下 %s 发现与执行不一致", review, name)
			}
		}
	}
	_, disabled := request("full", "tools/call", `{"name":"yaji_list_pending_approvals","arguments":{}}`)
	if disabled["isError"] != true || disabled["structuredContent"].(map[string]any)["code"] != "manual_mode_disabled" {
		t.Fatal(disabled)
	}
}
