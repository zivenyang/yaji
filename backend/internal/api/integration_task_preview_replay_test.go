package api_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// One public issue originating in a discussion, with a ready fix version.
type discussionRepair struct {
	env                            *testEnv
	owner, moderator               *testClient
	token, work, topic, issue, fix string
}

func newDiscussionRepair(t *testing.T) discussionRepair {
	t.Helper()
	type obj = map[string]any
	e := getEnv(t)
	owner := e.register(t, "维护者")
	admin := e.register(t, "审核员")
	e.promoteAdmin(t, admin)
	token, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/discussion-repair", "yaji:read yaji:publish yaji:feedback")
	work := owner.createWork("关联问题的修复版", "site")
	first := owner.createVersion(work, "1.0.0", "index.html", htmlDoc("old"))["id"].(string)
	e.publishPublic(t, owner, nil, work, first)
	topic := owner.mustStatus(201, "POST", "/api/works/"+work+"/topics", obj{"body": "原讨论"})["topic"].(obj)["id"].(string)
	issue := resumeCall(t, e, token, "manage_topic_issue", obj{
		"action": "create", "confirmed": true, "topicId": topic, "title": "待修复的问题",
		"versionContextId": first, "idempotency_key": "create-repair-issue",
	})["issueId"].(string)
	fix := owner.createVersion(work, "1.0.1", "index.html", htmlDoc("fixed"))["id"].(string)
	owner.confirmVersionLegal(work, fix)
	return discussionRepair{e, owner, admin, token, work, topic, issue, fix}
}

func (f discussionRepair) hideTopic() {
	f.moderator.mustStatus(200, "POST", "/api/admin/topics/"+f.topic+"/moderate", map[string]any{"action": "hide", "reason": "取消公开来源"})
}

func TestTaskReplayRechecksSourceTopics(t *testing.T) {
	type obj = map[string]any
	for _, tool := range []string{"start_task", "advance_task"} {
		t.Run(tool, func(t *testing.T) {
			f := newDiscussionRepair(t)
			start := obj{"workId": f.work, "versionId": f.fix, "number": 1, "goal": "repair", "idempotency_key": "start-source-repair"}
			args := start
			if tool == "start_task" {
				f.owner.publish(f.work, f.fix)
				resumeCall(t, f.env, f.token, "record_version_evidence", obj{
					"workId": f.work, "versionId": f.fix, "number": 1, "task": "检查修复内容", "harness": "test",
					"method": "manual", "verificationKind": "file_check", "outcome": "passed",
				})
			} else {
				// The public evidence API normally runs after publish. Seed a historical
				// record to exercise a publish receipt that already includes resolve.
				if _, err := f.env.store.Exec(t.Context(), `insert into version_evidence
					(id, work_id, version_id, client, outcome, recorded_by, recorded_at, verification_kind, issue_id, issue_revision)
					select 'evi_prior', work_id, $1, 'test', 'passed', $2, now(), 'file_check', id, verification_revision from issues where id=$3`,
					f.fix, f.owner.userID, f.issue); err != nil {
					t.Fatal(err)
				}
				initial := resumeCall(t, f.env, f.token, "start_task", start)
				args = obj{"taskId": initial["taskId"], "revision": initial["revision"], "action": "publish",
					"expectedSnapshot": initial["preview"].(obj)["snapshot"], "idempotency_key": "publish-source-repair"}
			}
			call := func() obj {
				t.Helper()
				failed, out := mcpCallTool(t, f.env.origin, f.token, "yaji_"+tool, args, "")
				if failed {
					t.Fatalf("%s failed: %+v", tool, out)
				}
				return out
			}
			first := call()
			task := mcpObject(t, first)
			preview, _ := task["preview"].(obj)
			snapshot, _ := preview["snapshot"].(string)
			if first["operationId"] == nil || task["taskId"] == nil || preview["action"] != "resolve" || snapshot == "" || !reflect.DeepEqual(preview["sourceTopics"], []any{obj{"id": f.topic}}) {
				t.Fatalf("missing linked preview: %+v", first)
			}
			if unchanged := call(); unchanged["idempotentReplayed"] != true || !reflect.DeepEqual(mcpObject(t, unchanged), task) {
				t.Fatalf("unchanged replay lost the preview: %+v", unchanged)
			}
			f.hideTopic()
			replay := call()
			o := mcpObject(t, replay)
			if replay["idempotentReplayed"] != true || replay["operationId"] != first["operationId"] || o["taskId"] != task["taskId"] || o["revision"] != task["revision"] || !reflect.DeepEqual(o["steps"], task["steps"]) {
				t.Fatalf("lost original receipt: %+v", replay)
			}
			raw, _ := json.Marshal(replay)
			if o["preview"] != nil || strings.Contains(string(raw), f.topic) || strings.Contains(string(raw), snapshot) || !strings.Contains(string(raw), "yaji_get_task") {
				t.Fatalf("stale preview was not discarded: %s", raw)
			}
			current := resumeCall(t, f.env, f.token, "get_task", obj{"taskId": task["taskId"]})
			fresh, _ := current["preview"].(obj)
			if fresh["sourceTopics"] != nil || fresh["snapshot"] == nil || fresh["snapshot"] == snapshot || !reflect.DeepEqual(current["steps"], task["steps"]) {
				t.Fatalf("expected a new snapshot with no hidden source or duplicate step: %+v", current)
			}
		})
	}
}

func TestLinkedDiscussionQueryReceipts(t *testing.T) {
	type obj = map[string]any
	f := newDiscussionRepair(t)
	f.owner.publish(f.work, f.fix)
	f.owner.mustStatus(200, "PATCH", "/api/works/"+f.work+"/issues/1", obj{"state": "closed", "stateReason": "completed", "fixedVersionId": f.fix})
	reader := f.env.register(t, "访客")
	token, _, _ := oauthFlowMCP(t, reader, "http://127.0.0.1:53682/discussion-reader", "yaji:read")
	check := func(kind, id string) obj {
		t.Helper()
		failed, out := mcpCallTool(t, f.env.origin, token, "yaji_get_"+kind, obj{kind + "Id": id}, "")
		if failed || out["objectId"] != id || mcpObject(t, out)[kind].(obj)["id"] != id {
			t.Fatalf("wrong %s query target: %+v", kind, out)
		}
		ref := obj{"operationId": out["operationId"]}
		op := resumeCall(t, f.env, token, "get_operation", ref)
		if op["redacted"] == true || op["result"].(obj)["objectId"] != id {
			t.Fatalf("wrong %s receipt: %+v", kind, op)
		}
		return ref
	}
	topicOp := check("topic", f.topic)
	issueOp := check("issue", f.issue)
	f.hideTopic()
	if op := resumeCall(t, f.env, token, "get_operation", topicOp); op["redacted"] != true || op["result"] != nil {
		t.Fatalf("hidden topic receipt remained visible: %+v", op)
	}
	if op := resumeCall(t, f.env, token, "get_operation", issueOp); op["redacted"] == true || op["result"].(obj)["objectId"] != f.issue {
		t.Fatalf("hiding a topic removed the public issue receipt: %+v", op)
	}
}
