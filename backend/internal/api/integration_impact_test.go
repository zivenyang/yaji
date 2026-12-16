package api_test

import (
	"strings"
	"testing"
)

func TestCreatorImpact(t *testing.T) {
	e := getEnv(t)
	owner, reader := e.register(t, "原作者"), e.register(t, "读者甲")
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

	check := func(report obj, creators, works int) {
		t.Helper()
		totals := report["summary"].(obj)
		if len(totals) != 2 {
			t.Fatal(totals)
		}
		for k, want := range map[string]int{"creators": creators, "works": works} {
			if totals[k] != float64(want) {
				t.Fatalf("%s want %d, got %+v", k, want, report)
			}
		}
	}
	reader.mustStatus(200, "POST", "/api/works/"+work+"/likes", nil)
	reader.mustStatus(200, "PUT", "/api/works/"+work+"/bookmark", nil)
	_, report, h := owner.json("GET", path, nil, nil)
	check(report, 0, 0)
	if !strings.Contains(h.Get("Cache-Control"), "no-store") || len(report["items"].([]any)) != 0 {
		t.Fatal(report, h)
	}
	result := reader.createWork("微小说", "prompt")
	source := obj{"kind": "created_with", "versionId": v1}
	r1 := create(readerToken, result, "1.0.0", source)
	check(owner.mustStatus(200, "GET", path, nil), 0, 0)
	e.publishPublic(t, reader, nil, result, r1)
	reader.publish(result, create(readerToken, result, "1.0.1", obj{"kind": "derived_from", "versionId": v2}))
	dep := reader.createWork("运行依赖", "prompt")
	e.publishPublic(t, reader, nil, dep, create(readerToken, dep, "1.0.0", obj{"kind": "depends_on", "versionId": v1}))
	self := owner.createWork("自己的新作", "prompt")
	e.publishPublic(t, owner, nil, self, create(authorToken, self, "1.0.0", source))
	check(owner.mustStatus(200, "GET", path, nil), 1, 1)
	for _, period := range []string{"7d", "30d"} {
		check(owner.mustStatus(200, "GET", path+"?range="+period, nil), 1, 1)
	}
	bad, res := mcpCallTool(t, e.origin, authorToken, "yaji_get_creator_impact", obj{"workId": work, "range": "all", "page": 1}, "creator-first")
	if bad {
		t.Fatal(res)
	}
	detail := mcpObject(t, res)
	check(detail, 1, 1)
	first := detail["items"].([]any)[0].(obj)
	if first["creatorId"] != reader.userID || first["source"].(obj)["versionId"] != v1 || first["result"].(obj)["versionId"] != r1 || detail["sources"] != nil {
		t.Fatal(detail)
	}
	reader.mustStatus(200, "PATCH", "/api/works/"+result, obj{"visibility": "private"})
	bad, res = mcpCallTool(t, e.origin, authorToken, "yaji_get_creator_impact", obj{"workId": work, "range": "all", "page": 1}, "creator-first")
	if bad {
		t.Fatal(res)
	}
	check(mcpObject(t, res), 0, 0)
	owner.mustStatus(200, "PATCH", "/api/works/"+work, obj{"visibility": "private"})
	owner.mustStatus(404, "GET", path+"?workId="+work, nil)
	check(owner.mustStatus(200, "GET", path, nil), 0, 0)
}
