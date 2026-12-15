package api_test

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestReuseOptions(t *testing.T) {
	e := getEnv(t)
	author := e.register(t, "方法作者")
	maker := e.register(t, "策展人")
	anon := e.newClient()
	anon.t = t
	type obj = map[string]any
	getToken := func(c *testClient) string {
		tok, _, _ := oauthFlowMCP(t, c, "http://127.0.0.1:53682/reuse", "yaji:read yaji:publish")
		return tok
	}
	authorToken, makerToken := getToken(author), getToken(maker)
	method := obj{"task": "给故事写标题", "input": "故事梗概", "output": "两个标题", "usage": "internal_method_body"}
	create := func(token, work string, d obj) string {
		t.Helper()
		bad, res := mcpCallTool(t, e.origin, token, "yaji_create_version", obj{"workId": work, "semver": "1.0.0", "creation": d, "files": []obj{{"path": "prompt.md", "content": "internal_prompt_file"}}}, "")
		if bad {
			t.Fatal(res)
		}
		return mcpObject(t, res)["version"].(obj)["id"].(string)
	}
	base := author.createWork("基础方法", "prompt")
	bv := create(authorToken, base, obj{"capability": method})
	e.publishPublic(t, author, nil, base, bv)
	linked := author.createWork("有依赖的方法", "prompt")
	lv := create(authorToken, linked, obj{"capability": method, "relations": []obj{{"kind": "depends_on", "versionId": bv}}})
	e.publishPublic(t, author, nil, linked, lv)
	work := maker.createWork("微故事", "prompt")
	v := create(makerToken, work, obj{"capability": method, "showcase": obj{"headline": "示范", "examples": []obj{{"before": "日出", "after": "早晨"}, {"label": "入夜", "before": "日落", "after": "傍晚"}}}, "relations": []obj{
		{"kind": "created_with", "versionId": lv}, {"kind": "showcase_of", "versionId": lv}, {"kind": "derived_from", "versionId": bv}, {"kind": "depends_on", "optional": true, "versionId": bv},
	}})
	path := "/api/works/" + work + "/versions/" + v + "/reuse"
	anon.mustStatus(404, "GET", path, nil)
	maker.mustStatus(404, "GET", path, nil)
	e.publishPublic(t, maker, nil, work, v)
	anon.mustStatus(404, "GET", "/api/works/"+linked+"/versions/"+v+"/reuse", nil)
	check := func(ids ...string) obj {
		t.Helper()
		status, info, h := anon.json("GET", path, nil, nil)
		if status != 200 || info["workId"] != work || info["versionId"] != v || info["fileCount"] != float64(1) || !strings.Contains(h.Get("Cache-Control"), "no-store") || !strings.Contains(h.Get("Vary"), "Cookie") {
			t.Fatal(status, info, h)
		}
		raw, _ := json.Marshal(info)
		if strings.Contains(string(raw), "internal_") || strings.Contains(string(raw), bv) || strings.Contains(string(raw), "sha256") || strings.Contains(string(raw), "prompt.md") {
			t.Fatal(string(raw))
		}
		if examples := info["examples"].([]any); len(examples) != 2 || examples[1].(obj)["label"] != "入夜" {
			t.Fatal(info)
		}
		methods := info["methods"].([]any)
		recipe := anon.mustStatus(200, "GET", strings.TrimSuffix(path, "/reuse")+"/recipe", nil)
		if recipe["canReuse"] != (len(ids) > 0) {
			t.Fatalf("recipe and available methods disagree: %v / %v", recipe, ids)
		}
		if len(methods) != len(ids) {
			t.Fatal(info)
		}
		for i, id := range ids {
			m := methods[i].(obj)
			if m["versionId"] != id || m["kind"] != "prompt" || m["input"] != "故事梗概" || m["output"] != "两个标题" {
				t.Fatal(m)
			}
		}
		return info
	}
	check(v, lv)
	newer := author.createVersion(linked, "1.1.0", "prompt.md", []byte("另一个版本"))
	author.publish(linked, newer["id"].(string))
	info := check(v, lv)

	// Follow a visitor's handoff through the same read-only MCP tools named
	// in the brief, even after the credited work changed its default version.
	reader := e.register(t, "读者")
	readToken, _, _ := oauthFlowMCP(t, reader, "http://127.0.0.1:53682/reuse", "yaji:read")
	read := func(name string, args obj) obj {
		t.Helper()
		bad, res := mcpCallTool(t, e.origin, readToken, "yaji_"+name, args, "")
		if bad {
			t.Fatal(name, res)
		}
		return mcpObject(t, res)
	}
	pin := obj{"versionId": info["versionId"]}
	version := read("get_version", obj{"workId": info["workId"], "versionId": info["versionId"]})["version"].(obj)
	second := version["showcase"].(obj)["examples"].([]any)[1].(obj)
	if second["after"] != info["examples"].([]any)[1].(obj)["after"] || version["files"].([]any)[0].(obj)["path"] != "prompt.md" {
		t.Fatal("different reference order", version)
	}
	selected := info["methods"].([]any)[1].(obj)
	source := read("get_creation_recipe", pin)["sources"].([]any)[0].(obj)
	if source["versionId"] != selected["versionId"] || source["canUse"] != true {
		t.Fatal("method missing from recipe", source)
	}
	methodPin := obj{"versionId": selected["versionId"]}
	if got := read("get_capability", methodPin); got["versionId"] != lv || got["capability"].(obj)["task"] != selected["task"] {
		t.Fatal(got)
	}
	if got := read("resolve_dependencies", methodPin); got["items"].([]any)[0].(obj)["versionId"] != bv {
		t.Fatal(got)
	}
	author.mustStatus(200, "PATCH", "/api/works/"+base, obj{"visibility": "private"})
	check(v)
	if got := read("resolve_dependencies", methodPin); got["missingRequired"] != float64(1) {
		t.Fatal(got)
	}
	author.mustStatus(200, "PATCH", "/api/works/"+base, obj{"visibility": "public"})
	check(v, lv)
	maker.mustStatus(200, "PATCH", "/api/works/"+work, obj{"allowDownload": false})
	check(lv)
	// This method is still public, but can no longer run without its dependency.
	author.mustStatus(200, "PATCH", "/api/works/"+base, obj{"visibility": "private"})
	check()
	author.mustStatus(200, "PATCH", "/api/works/"+base, obj{"visibility": "public"})
	check(lv)
	author.mustStatus(200, "PATCH", "/api/works/"+linked, obj{"visibility": "private"})
	check()
	maker.mustStatus(200, "PATCH", "/api/works/"+work, obj{"visibility": "private"})
	maker.mustStatus(404, "GET", path, nil)
}
