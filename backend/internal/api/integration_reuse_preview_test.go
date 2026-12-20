package api_test

import (
	"encoding/json"
	"maps"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

// Web and an independent read-only OAuth client must see the same proposed
// credits. A preview neither creates a draft nor substitutes for write-time checks.
func TestReusePreview(t *testing.T) {
	type obj = map[string]any
	e := getEnv(t)
	owner, maker := e.register(t, "周报作者"), e.register(t, "创作人")
	anon := e.newClient()
	anon.t = t
	a, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/rc9-ref", "yaji:read yaji:publish")
	b, _, _ := oauthFlowMCP(t, maker, "http://127.0.0.1:53682/rc9-handoff", "yaji:read")
	write, _, _ := oauthFlowMCP(t, maker, "http://127.0.0.1:53682/rc9-return", "yaji:read yaji:publish")
	versionArgs := func(work string, declaration obj) obj {
		return obj{"workId": work, "semver": "1.0.0", "creation": declaration,
			"files": []obj{{"path": "prompt.md", "content": "示范文件正文"}}}
	}
	publish := func(title string, declaration obj) (string, string) {
		t.Helper()
		work := owner.createWork(title, "prompt")
		bad, out := mcpCallTool(t, e.origin, a, "yaji_create_version", versionArgs(work, declaration), "")
		if bad {
			t.Fatal(out)
		}
		v := mcpObject(t, out)["version"].(obj)["id"].(string)
		e.publishPublic(t, owner, nil, work, v)
		return work, v
	}
	capability := obj{"task": "整理周报", "input": "本周进展", "output": "Markdown 摘要", "usage": "方法正文"}
	required, rv := publish("必要依赖", obj{"capability": capability})
	optional, ov := publish("可选依赖", obj{"capability": capability})
	method, mv := publish("周报方法", obj{"capability": capability, "relations": []obj{
		{"kind": "depends_on", "versionId": rv}, {"kind": "depends_on", "versionId": ov, "optional": true},
	}})
	source, sv := publish("周报成果", obj{
		"relations": []obj{{"kind": "created_with", "versionId": mv}, {"kind": "inspired_by", "versionId": rv}},
		"showcase":  obj{"headline": "周报", "examples": []obj{{"label": "研发", "before": "样例输入正文", "after": "样例输出正文"}}},
	})
	result := maker.createWork("新成果", "prompt")
	path := "/api/works/" + source + "/versions/" + sv + "/reuse"
	pin := obj{"origin": e.origin, "workId": source, "versionId": sv, "methodVersionId": mv, "exampleNumber": float64(1)}
	base := path + "/preview?origin=" + url.QueryEscape(e.origin) + "&methodVersionId=" + mv
	call := func(ref obj, expectedErr string) obj {
		t.Helper()
		bad, out := mcpCallTool(t, e.origin, b, "yaji_preview_reuse", obj{"reuse": ref}, "")
		if bad != (expectedErr != "") || (bad && out["code"] != expectedErr) {
			t.Fatalf("preview error %q: %+v", expectedErr, out)
		}
		if bad {
			return out
		}
		if out["objectId"] != ref["versionId"] {
			t.Fatalf("preview operation must point to source: %+v", out)
		}
		return mcpObject(t, out)
	}
	state := func() [5]int {
		t.Helper()
		var n [5]int
		err := e.store.QueryRow(t.Context(), `select (select count(*) from works), (select count(*) from work_versions),
			(select count(*) from agent_tasks), (select count(*) from approvals), (select count(*) from notification_outbox)`).
			Scan(&n[0], &n[1], &n[2], &n[3], &n[4])
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	check := func(required, optional float64) obj {
		t.Helper()
		status, page, headers := anon.json("GET", base+"&exampleNumber=1", nil, nil)
		if status != 200 || !strings.Contains(headers.Get("Cache-Control"), "no-store") || !strings.Contains(headers.Get("Vary"), "Cookie") {
			t.Fatal(status, page, headers)
		}
		if got := call(pin, ""); !reflect.DeepEqual(got, page) || !reflect.DeepEqual(page["reuse"], pin) {
			t.Fatalf("different preview: Web=%v MCP=%v", page, got)
		}
		if page["canReuse"] != (required == 0) || page["missingRequired"] != required || page["missingOptional"] != optional {
			t.Fatal(page)
		}
		m := page["method"].(obj)
		if m["workId"] != method || m["versionId"] != mv || m["task"] != capability["task"] || m["environment"] != "client" || m["license"].(obj)["kind"] == "" {
			t.Fatal(m)
		}
		credits := page["credits"].([]any)
		if len(credits) != 2 {
			t.Fatal(credits)
		}
		inspiration, tool := credits[0].(obj), credits[1].(obj)
		if inspiration["kind"] != "inspired_by" || inspiration["authorId"] != owner.userID || inspiration["versionId"] != sv ||
			inspiration["exampleNumber"] != float64(1) || inspiration["exampleLabel"] != "研发" || tool["kind"] != "created_with" ||
			tool["versionId"] != mv || tool["exampleNumber"] != nil || !reflect.DeepEqual(m["license"], tool["license"]) {
			t.Fatal(credits)
		}
		serialized, _ := json.Marshal(page)
		for _, forbidden := range []string{rv, ov, "必要依赖", "可选依赖", "正文", "prompt.md", "ticket", "usage", "brief"} {
			if strings.Contains(string(serialized), forbidden) {
				t.Fatalf("unexpected preview material %s: %s", forbidden, serialized)
			}
		}
		return page
	}
	before := state()
	approved := check(0, 0)
	self := call(obj{"origin": e.origin, "workId": method, "versionId": mv, "methodVersionId": mv, "part": 1}, "")
	if refs := self["credits"].([]any); len(refs) != 1 || refs[0].(obj)["part"] != float64(1) || refs[0].(obj)["kind"] != "created_with" {
		t.Fatal(refs)
	}
	for _, suffix := range []string{"&brief=secret", "&part=", "&exampleNumber=0", "&part=1&exampleNumber=1", "&exampleNumber=2", "&part=2", "&part=1&part=1", "&origin=other", "&methodVersionId=" + mv} {
		anon.mustStatus(400, "GET", base+suffix, nil)
	}
	for _, tc := range []struct {
		field string
		value any
		code  string
	}{
		{"brief", obj{"changes": "secret"}, "unknown_field"}, {"part", 1, "invalid"}, {"exampleNumber", 2, "invalid"},
		{"origin", "https://other.example", "invalid"}, {"workId", "broken", "invalid"}, {"versionId", "latest", "invalid"},
		{"workId", method, "not_found"}, {"methodVersionId", rv, "not_found"}, {"methodVersionId", "ver_unknown", "not_found"},
	} {
		altered := maps.Clone(pin)
		altered[tc.field] = tc.value
		call(altered, tc.code)
	}
	if after := state(); after != before {
		t.Fatalf("preview changed business objects: %v -> %v", before, after)
	}
	// The handoff remains pinned even if the new default has no method.
	newer := owner.createVersion(method, "1.1.0", "prompt.md", []byte("新默认版"))
	owner.publish(method, newer["id"].(string))
	check(0, 0)
	owner.mustStatus(200, "PATCH", "/api/works/"+optional, obj{"visibility": "private"})
	check(0, 1)
	owner.mustStatus(200, "PATCH", "/api/works/"+required, obj{"visibility": "private"})
	check(1, 1)
	args := versionArgs(result, obj{"reuse": approved["reuse"]})
	if bad, out := mcpCallTool(t, e.origin, write, "yaji_create_version", args, ""); !bad {
		t.Fatal("stale preview permitted a write", out)
	}
	owner.mustStatus(200, "PATCH", "/api/works/"+required, obj{"visibility": "public"})
	allowed := check(0, 1)
	bad, out := mcpCallTool(t, e.origin, write, "yaji_create_version", args, "")
	if bad {
		t.Fatal(out)
	}
	draftID := mcpObject(t, out)["version"].(obj)["id"].(string)
	sources := maker.mustStatus(200, "GET", "/api/works/"+result+"/versions/"+draftID+"/recipe", nil)["sources"].([]any)
	if len(sources) != 2 {
		t.Fatal(sources)
	}
	for i, raw := range sources {
		for _, field := range []string{"kind", "workId", "versionId", "authorId", "exampleNumber", "exampleLabel", "part"} {
			if raw.(obj)[field] != allowed["credits"].([]any)[i].(obj)[field] {
				t.Fatalf("credit %d.%s mismatch: %v", i, field, raw)
			}
		}
	}
	owner.mustStatus(200, "PATCH", "/api/works/"+method, obj{"allowDownload": false})
	call(pin, "not_found")
	owner.mustStatus(404, "GET", base, nil)
	owner.mustStatus(200, "PATCH", "/api/works/"+method, obj{"allowDownload": true})
	owner.mustStatus(200, "PATCH", "/api/works/"+method, obj{"visibility": "private"})
	owner.mustStatus(404, "GET", base, nil)
	call(pin, "not_found")
}
