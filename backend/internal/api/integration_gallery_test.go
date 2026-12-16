package api_test

import (
	"strings"
	"testing"
)

func TestGalleryPrivacyAndActions(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "作者")
	viewer := e.register(t, "读者")
	anon := e.newClient()
	anon.t = t
	type obj = map[string]any
	create := func(title string) (string, string) {
		t.Helper()
		id := owner.createWork(title, "site")
		v := owner.createVersion(id, "1.0.0", "index.html", htmlDoc(title))["id"].(string)
		owner.confirmVersionLegal(id, v)
		e.publishPublic(t, owner, nil, id, v)
		return id, v
	}
	work, v := create("甲")
	related, _ := create("乙")
	base := "/api/works/" + work + "/versions/" + v
	on := obj{"enabled": true}
	off := obj{"enabled": false}
	anon.mustStatus(401, "GET", "/api/gallery?view=personal", nil)
	anon.mustStatus(400, "GET", "/api/gallery?view=related", nil)
	anon.mustStatus(400, "GET", "/api/gallery?view=personal&versionId="+v, nil)
	_, relatedData, relatedHeaders := anon.json("GET", "/api/gallery?view=related&versionId="+v, nil, nil)
	relatedItems := relatedData["items"].([]any)
	if len(relatedItems) != 1 || relatedItems[0].(obj)["workId"] != related || relatedItems[0].(obj)["reason"] != "tag:测试" || !strings.Contains(relatedHeaders.Get("Cache-Control"), "no-store") {
		t.Fatal(relatedData)
	}
	if themes := anon.mustStatus(200, "GET", "/api/gallery", nil)["themes"].([]any); len(themes) != 1 {
		t.Fatal(themes)
	}
	viewer.mustStatus(403, "PUT", base+"/pick", on)
	owner.mustStatus(400, "PUT", base+"/pick", obj{})
	owner.mustStatus(200, "PUT", base+"/pick", on)
	public := func() obj { return anon.mustStatus(200, "GET", "/api/users/"+owner.userID, nil) }
	if public()["pick"].(obj)["versionId"] != v {
		t.Fatal("wrong pin")
	}
	if result := anon.mustStatus(200, "GET", base+"/recipe", nil); result["picked"] != true || result["thanked"] != nil || result["thanks"] != nil {
		t.Fatal(result)
	}
	token, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/gallery", "yaji:read yaji:social")
	bad, out := mcpCallTool(t, e.origin, token, "yaji_set_representative_work", obj{"workId": work, "versionId": v, "enabled": false}, "remove-pick")
	if bad || mcpObject(t, out)["enabled"] != false || public()["pick"] != nil {
		t.Fatal(out)
	}
	owner.mustStatus(200, "PUT", base+"/pick", on)
	bad, replay := mcpCallTool(t, e.origin, token, "yaji_set_representative_work", obj{"workId": work, "versionId": v, "enabled": false}, "remove-pick")
	if bad || replay["idempotentReplayed"] != true || replay["operationId"] != out["operationId"] || public()["pick"] == nil {
		t.Fatal(replay)
	}
	viewer.mustStatus(200, "PUT", "/api/works/"+work+"/bookmark", obj{})
	_, data, h := viewer.json("GET", "/api/gallery?view=personal", nil, nil)
	items := data["items"].([]any)
	if !strings.Contains(h.Get("Cache-Control"), "no-store") || len(items) != 1 || items[0].(obj)["workId"] != related || items[0].(obj)["reason"] != "tag:测试" {
		t.Fatal(data)
	}
	owner.mustStatus(200, "PUT", base+"/pick", off)
	if public()["pick"] != nil {
		t.Fatal("unpin failed")
	}
	owner.mustStatus(200, "PUT", base+"/pick", on)
	owner.mustStatus(200, "PATCH", "/api/works/"+work, obj{"visibility": "private"})
	if public()["pick"] != nil {
		t.Fatal("private pick disclosed")
	}
	if got := viewer.mustStatus(200, "GET", "/api/gallery?view=personal", nil)["items"].([]any); len(got) > 0 {
		t.Fatal("private signal used", got)
	}
}

func TestPersonalDiscovery(t *testing.T) {
	e := getEnv(t)
	type obj = map[string]any
	original, creator, reader, outsider := e.register(t, "摄影师"), e.register(t, "插画师"), e.register(t, "读者"), e.register(t, "诗人")
	login := func(c *testClient) string {
		tok, _, _ := oauthFlowMCP(t, c, "http://127.0.0.1:53682/discovery", "yaji:read yaji:publish")
		return tok
	}
	authorToken, creditToken, readerToken := login(original), login(creator), login(reader)
	create := func(c *testClient, title, tag string) string {
		t.Helper()
		return c.mustStatus(201, "POST", "/api/works", obj{"title": title, "kind": "prompt", "summary": title, "tags": []string{tag}})["id"].(string)
	}
	version := func(token, id, semver, source string) string {
		t.Helper()
		declaration := obj{"capability": obj{"task": "写作", "input": "照片", "output": "配文", "usage": "写一句配文"}}
		if source != "" {
			declaration = obj{"relations": []obj{{"kind": "derived_from", "versionId": source}}}
		}
		bad, res := mcpCallTool(t, e.origin, token, "yaji_create_version", obj{"workId": id, "semver": semver, "creation": declaration, "files": []obj{{"path": "prompt.md", "content": "描述画面。" + semver}}}, "")
		if bad {
			t.Fatal(res)
		}
		return mcpObject(t, res)["version"].(obj)["id"].(string)
	}
	source := create(original, "春天的底片", "光影")
	old := version(authorToken, source, "1.0.0", "")
	e.publishPublic(t, original, nil, source, old)
	latest := version(authorToken, source, "2.0.0", "")
	original.publish(source, latest)
	work := create(creator, "雨天插图", "绘本")
	result := version(creditToken, work, "1.0.0", old)
	e.publishPublic(t, creator, nil, work, result)
	const shelf = "/api/gallery?view=personal"
	reader.mustStatus(400, "GET", "/api/gallery?cards=1", nil)
	get := func(c *testClient, path string) []any {
		t.Helper()
		status, page, headers := c.json("GET", path, nil, nil)
		if status != 200 || !strings.Contains(headers.Get("Cache-Control"), "no-store") || !strings.Contains(headers.Get("Vary"), "Cookie") {
			t.Fatal(status, page, headers)
		}
		return page["items"].([]any)
	}
	check := func(reason string) {
		t.Helper()
		refs := get(reader, shelf)
		cards := get(reader, shelf+"&cards=1")
		bad, res := mcpCallTool(t, e.origin, readerToken, "yaji_get_gallery", obj{"personal": true}, "same-discovery")
		if bad {
			t.Fatal(res)
		}
		tools := mcpObject(t, res)["items"].([]any)
		if len(cards) != len(refs) || len(tools) != len(refs) {
			t.Fatal(cards, refs, tools)
		}
		if reason == "" {
			if len(refs) != 0 {
				t.Fatal(refs)
			}
			return
		}
		if len(refs) != 1 {
			t.Fatal(refs)
		}
		card := cards[0].(obj)
		if card["work"].(obj)["id"] != work || card["work"].(obj)["defaultVersionId"] != result || card["reason"] != reason {
			t.Fatal(card)
		}
		for _, entry := range []obj{refs[0].(obj), tools[0].(obj)} {
			if entry["workId"] != work || entry["versionId"] != result || entry["reason"] != reason || entry["work"] != nil || (entry["sourceTitle"] == "春天的底片") != (reason == "inspired") {
				t.Fatal(entry)
			}
		}
	}
	check("")
	reader.mustStatus(200, "PUT", "/api/works/"+source+"/bookmark", nil)
	check("inspired")
	if others := get(outsider, shelf); len(others) > 0 {
		t.Fatal(others)
	}
	reader.mustStatus(200, "DELETE", "/api/works/"+source+"/bookmark", nil)
	check("")
	reader.mustStatus(200, "POST", "/api/works/"+source+"/likes", nil)
	check("inspired")
	original.mustStatus(200, "PATCH", "/api/works/"+source, obj{"visibility": "private"})
	check("")
	original.mustStatus(200, "PATCH", "/api/works/"+source, obj{"visibility": "public"})
	check("inspired")
	original.mustStatus(200, "POST", "/api/works/"+source+"/versions/"+old+"/withdraw", obj{"reason": "已更新样例"})
	check("")
	reader.mustStatus(200, "POST", "/api/users/"+creator.userID+"/follow", nil)
	check("following")
	reader.mustStatus(200, "PUT", "/api/works/"+work+"/bookmark", nil)
	check("")
	reader.mustStatus(200, "DELETE", "/api/works/"+work+"/bookmark", nil)
	check("following")
	creator.mustStatus(200, "PATCH", "/api/works/"+work, obj{"visibility": "private"})
	check("")
}

func TestAgentPrivateCopy(t *testing.T) {
	e := getEnv(t)
	owner, reader := e.register(t, "发布者"), e.register(t, "读者")
	work := owner.createWork("可独立复制的作品", "site")
	version := owner.createVersion(work, "1.0.0", "index.html", htmlDoc("original"))["id"].(string)
	e.publishPublic(t, owner, nil, work, version)
	owner.mustStatus(200, "PATCH", "/api/works/"+work, map[string]any{"allowFork": true})
	token, _, _ := oauthFlowMCP(t, reader, "http://127.0.0.1:53682/agent-copy", "yaji:read yaji:social")
	args := map[string]any{"workId": work, "versionId": version}
	bad, first := mcpCallTool(t, e.origin, token, "yaji_fork_version", args, "private-copy")
	if bad || first["status"] != "private" {
		t.Fatal(first)
	}
	bad, replay := mcpCallTool(t, e.origin, token, "yaji_fork_version", args, "private-copy")
	if bad || replay["idempotentReplayed"] != true || replay["operationId"] != first["operationId"] {
		t.Fatal(replay)
	}
}
