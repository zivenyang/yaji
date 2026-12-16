package api_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Follow one brief from the public reference through a private draft, a
// separately authorized release, the creator's inbox and the public result.
func TestCreativeReturn(t *testing.T) {
	e := getEnv(t)
	type obj = map[string]any
	methodOwner, originalOwner, maker := e.register(t, "方法作者"), e.register(t, "灵感作者"), e.register(t, "新作者")
	anon := e.newClient()
	anon.t = t
	token := func(c *testClient) string {
		tok, _, _ := oauthFlowMCP(t, c, "http://127.0.0.1:53682/result", "yaji:read yaji:publish")
		return tok
	}
	methodToken, originalToken, makerToken := token(methodOwner), token(originalOwner), token(maker)
	call := func(tok, name string, args obj) obj {
		t.Helper()
		bad, res := mcpCallTool(t, e.origin, tok, "yaji_"+name, args, "")
		if bad {
			t.Fatal(name, res)
		}
		return res
	}
	args := func(id, ver string, declaration obj) obj {
		return obj{"workId": id, "semver": ver, "files": []obj{{"path": "prompt.md", "content": "夜航手记 " + ver}}, "creation": declaration}
	}
	create := func(tok, id, ver string, declaration obj) string {
		t.Helper()
		raw := call(tok, "create_version", args(id, ver, declaration))
		return mcpObject(t, raw)["version"].(obj)["id"].(string)
	}
	recipe := func(work, version string) obj {
		t.Helper()
		return anon.mustStatus(200, "GET", "/api/works/"+work+"/versions/"+version+"/recipe", nil)
	}
	inbox := func(c *testClient, kinds ...string) {
		t.Helper()
		page := c.mustStatus(200, "GET", "/api/me/notifications", nil)
		items := page["items"].([]any)
		if len(items) != len(kinds) {
			t.Fatal(kinds, page)
		}
		for i, k := range kinds {
			if items[i].(obj)["type"] != k {
				t.Fatal(k, page)
			}
		}
	}
	method := methodOwner.createWork("小诗生成器", "prompt")
	cap := obj{"task": "写诗", "input": "片段", "output": "三行诗", "usage": "秘密说明"}
	mv := create(methodToken, method, "1.0.0", obj{"capability": cap})
	e.publishPublic(t, methodOwner, nil, method, mv)
	original := originalOwner.createWork("夜航", "prompt")
	ov := create(originalToken, original, "1.0.0", obj{"showcase": obj{"headline": "海面", "examples": []obj{{"before": "黄昏", "after": "日落"}, {"label": "夜风", "before": "未公开的创作想法不会放进交接", "after": "灯火"}}}, "relations": []obj{{"kind": "created_with", "versionId": mv}}})
	e.publishPublic(t, originalOwner, nil, original, ov)
	options := anon.mustStatus(200, "GET", "/api/works/"+original+"/versions/"+ov+"/reuse", nil)
	pin := obj{"origin": options["origin"], "workId": options["workId"], "versionId": options["versionId"], "exampleNumber": 2, "methodVersionId": options["methods"].([]any)[0].(obj)["versionId"]}
	if pin["origin"] != e.origin || pin["methodVersionId"] != mv {
		t.Fatal(pin)
	}
	result := maker.createWork("渡口", "prompt")
	reject := func(change obj) {
		t.Helper()
		badRef := obj{}
		for k, v := range pin {
			badRef[k] = v
		}
		for k, v := range change {
			badRef[k] = v
		}
		bad, _ := mcpCallTool(t, e.origin, makerToken, "yaji_create_version", args(result, "9.0.0", obj{"reuse": badRef}), "")
		if !bad {
			t.Fatal("unexpectedly accepted", change)
		}
	}
	unrelated := maker.createWork("独立方法", "prompt")
	other := create(makerToken, unrelated, "1.0.0", obj{"capability": cap})
	e.publishPublic(t, maker, nil, unrelated, other)
	for _, change := range []obj{{"origin": "https://elsewhere.example"}, {"workId": method}, {"methodVersionId": other}, {"exampleNumber": 3}, {"part": 1}, {"brief": obj{"changes": "不可上传"}}} {
		reject(change)
	}
	methodOwner.mustStatus(200, "PATCH", "/api/works/"+method, obj{"allowDownload": false})
	reject(obj{})
	methodOwner.mustStatus(200, "PATCH", "/api/works/"+method, obj{"allowDownload": true})
	// Publishing a new default does not change a pin.
	originalOwner.publish(original, create(originalToken, original, "1.1.0", obj{}))
	decl := obj{"reuse": pin, "showcase": obj{"headline": "一页短诗"}}
	rv := create(makerToken, result, "1.0.0", decl)
	checkPrivate := func() {
		t.Helper()
		inbox(originalOwner)
		inbox(methodOwner, "first_reuse")
		if len(recipe(original, ov)["examples"].([]any)) != 0 {
			t.Fatal("private result leaked")
		}
		anon.mustStatus(404, "GET", "/api/works/"+result+"/versions/"+rv+"/recipe", nil)
	}
	checkPrivate()
	verify := func(data obj) {
		t.Helper()
		refs := data["sources"].([]any)
		if len(refs) != 2 {
			t.Fatal(data)
		}
		src, tool := refs[0].(obj), refs[1].(obj)
		if src["kind"] != "inspired_by" || src["versionId"] != ov || src["exampleNumber"] != float64(2) || src["exampleLabel"] != "夜风" || src["authorId"] != originalOwner.userID || tool["kind"] != "created_with" || tool["versionId"] != mv || tool["exampleNumber"] != nil {
			t.Fatal(refs)
		}
		raw, _ := json.Marshal(data)
		if strings.Contains(string(raw), "未公开") || strings.Contains(string(raw), "秘密说明") {
			t.Fatal(data)
		}
	}
	verify(mcpObject(t, call(makerToken, "get_creation_recipe", obj{"versionId": rv})))
	// Git imports and inline uploads must resolve the same pinned references.
	if _, err := exec.LookPath("git"); err == nil {
		repo := t.TempDir()
		if err := os.WriteFile(filepath.Join(repo, "index.html"), htmlDoc("渡口"), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, argv := range [][]string{{"init", "-q", "-b", "main"}, {"add", "index.html"}, {"-c", "user.name=Test", "-c", "user.email=fixture@example.org", "commit", "-q", "-m", "draft"}} {
			cmd := exec.Command("git", argv...)
			cmd.Dir = repo
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatal(err, string(out))
			}
		}
		gitWork := maker.createWork("渡口网页版", "site")
		gitDraft := mcpObject(t, call(makerToken, "import_git_version", obj{"workId": gitWork, "semver": "1.0.0", "url": "file://" + filepath.ToSlash(repo), "ref": "main", "creation": decl}))
		verify(mcpObject(t, call(makerToken, "get_creation_recipe", obj{"versionId": gitDraft["version"].(obj)["id"]})))
		checkPrivate()
	}
	maker.confirmVersionLegal(result, rv)
	task := mcpObject(t, call(makerToken, "start_task", obj{"goal": "share", "workId": result, "versionId": rv, "idempotency_key": "return-start"}))
	step := func(action string, revision int, public bool) {
		t.Helper()
		out := call(makerToken, "advance_task", obj{"taskId": task["taskId"], "revision": revision, "action": action, "idempotency_key": "return-" + action})
		links := out["links"].(obj)
		expected := e.origin + "/works/" + result + "?version=" + rv
		if (links["public"] == expected) != public || links["work"] != expected || mcpObject(t, out)["publiclyVisible"] != public {
			t.Fatal(out)
		}
	}
	step("publish", 1, false)
	checkPrivate()
	step("share", 2, true)
	step("finish", 3, true)
	verify(recipe(result, rv))
	inbox(originalOwner, "first_reuse")
	inbox(methodOwner, "new_reuse", "first_reuse")
	inbox(maker)
	results := recipe(original, ov)["examples"].([]any)
	if len(results) != 1 || results[0].(obj)["versionId"] != rv || results[0].(obj)["exampleNumber"] != nil {
		t.Fatal(results)
	}
	if hit := originalOwner.mustStatus(200, "GET", "/api/me/impact?workId="+original, nil); hit["summary"].(obj)["works"] != float64(1) || hit["items"].([]any)[0].(obj)["kind"] != "inspired_by" {
		t.Fatal(hit)
	}
	maker.publish(result, create(makerToken, result, "1.1.0", decl))
	inbox(originalOwner, "first_reuse")
	inbox(methodOwner, "new_reuse", "first_reuse")
	if len(recipe(original, ov)["examples"].([]any)) != 1 {
		t.Fatal("new version doubled the outcome")
	}
	maker.mustStatus(200, "PATCH", "/api/works/"+result, obj{"visibility": "private"})
	checkPrivate()
	hidden := call(makerToken, "get_task", obj{"taskId": task["taskId"]})
	if hidden["links"].(obj)["public"] != nil || mcpObject(t, hidden)["publiclyVisible"] != false {
		t.Fatal(hidden)
	}
	maker.mustStatus(200, "PATCH", "/api/works/"+result, obj{"visibility": "public"})
	inbox(originalOwner, "first_reuse")
	originalOwner.mustStatus(200, "PATCH", "/api/works/"+original, obj{"visibility": "private"})
	inbox(originalOwner)
	if len(recipe(result, rv)["sources"].([]any)) != 1 {
		t.Fatal("private reference exposed")
	}
	delete(pin, "exampleNumber")
	pin["workId"] = method
	pin["versionId"] = mv
	pin["part"] = 1
	reject(obj{"part": 2})
	final := create(makerToken, result, "1.2.0", obj{"reuse": pin})
	maker.publish(result, final)
	refs := recipe(result, final)["sources"].([]any)
	if len(refs) != 1 || refs[0].(obj)["part"] != float64(1) || refs[0].(obj)["kind"] != "created_with" {
		t.Fatal(refs)
	}
}
