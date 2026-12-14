package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestCreatorImpact(t *testing.T) {
	e := getEnv(t)
	owner, reader, second := e.register(t, "原作者"), e.register(t, "读者甲"), e.register(t, "读者乙")
	anon := e.newClient()
	anon.t = t
	type obj = map[string]any
	const path = "/api/me/impact"
	anon.mustStatus(401, "GET", path, nil)
	owner.mustStatus(400, "GET", path+"?range=90d", nil)
	owner.mustStatus(400, "GET", path+"?page=0", nil)
	empty := owner.mustStatus(200, "GET", path, nil)
	if len(empty["items"].([]any)) != 0 || empty["pages"] != float64(0) {
		t.Fatal(empty)
	}
	login := func(c *testClient) string {
		tok, _, _ := oauthFlowMCP(t, c, "http://127.0.0.1:53682/impact", "yaji:read yaji:publish")
		return tok
	}
	authorToken, readerToken := login(owner), login(reader)
	create := func(token, workID, semver string, links ...obj) string {
		t.Helper()
		declaration := obj{}
		if len(links) == 0 {
			declaration["capability"] = obj{"task": "写作", "input": "材料", "output": "标题", "usage": "按原文拟题"}
		} else {
			declaration["relations"] = links
		}
		bad, res := mcpCallTool(t, e.origin, token, "yaji_create_version", obj{"workId": workID, "semver": semver, "creation": declaration, "files": []obj{{"path": "prompt.md", "content": "给故事起一个名字。" + semver}}}, "")
		if bad {
			t.Fatal(res)
		}
		return mcpObject(t, res)["version"].(obj)["id"].(string)
	}
	work := owner.createWork("起名册", "prompt")
	v1 := create(authorToken, work, "1.0.0")
	e.publishPublic(t, owner, nil, work, v1)
	v2 := create(authorToken, work, "1.1.0")
	owner.publish(work, v2)
	reader.mustStatus(404, "GET", path+"?workId="+work, nil)
	if bad, _ := mcpCallTool(t, e.origin, readerToken, "yaji_get_creator_impact", obj{"workId": work}, ""); !bad {
		t.Fatal("other creator’s impact readable")
	}

	ack := func(client *testClient, version string, on bool) {
		t.Helper()
		client.mustStatus(200, "PUT", "/api/works/"+work+"/versions/"+version+"/thanks", obj{"enabled": on})
	}
	ack(reader, v1, true)
	ack(reader, v2, true)
	ack(second, v2, true)
	check := func(report obj, thanks, thankers, creators, works int) {
		t.Helper()
		totals := report["summary"].(obj)
		for k, want := range map[string]int{"thanks": thanks, "thankers": thankers, "creators": creators, "works": works} {
			if totals[k] != float64(want) {
				t.Fatalf("%s want %d, got %+v", k, want, report)
			}
		}
	}
	_, report, h := owner.json("GET", path, nil, nil)
	check(report, 3, 2, 0, 0)
	raw, _ := json.Marshal(report)
	if strings.Contains(string(raw), "creatorId") || !strings.Contains(h.Get("Cache-Control"), "no-store") || len(report["items"].([]any)) != 2 || strings.Contains(string(raw), reader.userID) || strings.Contains(string(raw), "读者乙") {
		t.Fatal(report, h)
	}
	ack(second, v2, false)
	if _, err := e.store.Exec(context.Background(), `update version_thanks set created_at=now()-interval '10 days' where version_id=$1`, v1); err != nil {
		t.Fatal(err)
	}
	check(owner.mustStatus(200, "GET", path+"?range=7d", nil), 1, 1, 0, 0)
	check(owner.mustStatus(200, "GET", path+"?range=30d", nil), 2, 1, 0, 0)
	result := reader.createWork("微小说", "prompt")
	source := obj{"kind": "created_with", "versionId": v1}
	r1 := create(readerToken, result, "1.0.0", source)
	check(owner.mustStatus(200, "GET", path, nil), 2, 1, 0, 0)
	e.publishPublic(t, reader, nil, result, r1)
	reader.publish(result, create(readerToken, result, "1.0.1", obj{"kind": "derived_from", "versionId": v2}))
	dep := reader.createWork("运行依赖", "prompt")
	e.publishPublic(t, reader, nil, dep, create(readerToken, dep, "1.0.0", obj{"kind": "depends_on", "versionId": v1}))
	self := owner.createWork("自己的新作", "prompt")
	e.publishPublic(t, owner, nil, self, create(authorToken, self, "1.0.0", source))
	check(owner.mustStatus(200, "GET", path, nil), 2, 1, 1, 1)
	bad, res := mcpCallTool(t, e.origin, authorToken, "yaji_get_creator_impact", obj{"workId": work, "range": "all", "page": 1}, "creator-first")
	if bad {
		t.Fatal(res)
	}
	detail := mcpObject(t, res)
	check(detail, 2, 1, 1, 1)
	first := detail["items"].([]any)[0].(obj)
	if first["creatorId"] != reader.userID || first["source"].(obj)["versionId"] != v1 || first["result"].(obj)["versionId"] != r1 || detail["sources"] != nil {
		t.Fatal(detail)
	}
	reader.mustStatus(200, "PATCH", "/api/works/"+result, obj{"visibility": "private"})
	bad, res = mcpCallTool(t, e.origin, authorToken, "yaji_get_creator_impact", obj{"workId": work, "range": "all", "page": 1}, "creator-first")
	if bad {
		t.Fatal(res)
	}
	check(mcpObject(t, res), 2, 1, 0, 0)
	owner.mustStatus(200, "PATCH", "/api/works/"+work, obj{"visibility": "private"})
	owner.mustStatus(404, "GET", path+"?workId="+work, nil)
	check(owner.mustStatus(200, "GET", path, nil), 0, 0, 0, 0)
}
