package api_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"strings"
	"testing"
)

func TestCreationGraph(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "方法作者")
	maker := e.register(t, "成果作者")
	token := func(c *testClient) string {
		tok, _, _ := oauthFlowMCP(t, c, "http://127.0.0.1:53682/callback", "yaji:read yaji:publish")
		return tok
	}
	authorToken, makerToken := token(owner), token(maker)
	type obj = map[string]any
	call := func(token, name string, args obj) obj {
		t.Helper()
		bad, out := mcpCallTool(t, e.origin, token, "yaji_"+name, args, "")
		if bad {
			t.Fatalf("%s: %+v", name, out)
		}
		return mcpObject(t, out)
	}
	files := []obj{{"path": "prompt.md", "content": "请整理以下记录，并逐项确认信息。"}}
	create := func(tok, id string, creation obj) string {
		t.Helper()
		out := call(tok, "create_version", obj{"workId": id, "semver": "1.0.0", "files": files, "creation": creation})
		return out["version"].(obj)["id"].(string)
	}
	method := owner.createWork("写作素材", "prompt")
	mv := create(authorToken, method, obj{"capability": obj{"task": "整理航海手记", "input": "当日记录", "output": "Markdown", "usage": "阅读 prompt.md"}, "showcase": obj{"headline": "从日志到手记", "examples": []obj{{"before": "日记", "after": "手记"}, {"label": "返航", "before": "归港记录", "after": "返航手记"}}}})
	fixed := obj{"versionId": mv}
	if bad, _ := mcpCallTool(t, e.origin, makerToken, "yaji_get_capability", fixed, ""); !bad {
		t.Fatal("draft exposed")
	}
	e.publishPublic(t, owner, nil, method, mv)
	if out := call(makerToken, "search_capabilities", obj{"q": "航海"}); len(out["items"].([]any)) != 1 {
		t.Fatalf("search %+v", out)
	}
	if out := call(makerToken, "get_capability", fixed); out["capability"].(obj)["output"] != "Markdown" {
		t.Fatal(out)
	}
	if out := call(makerToken, "get_capability", obj{"versionId": mv, "path": "prompt.md"}); out["untrustedText"] != files[0]["content"] {
		t.Fatal(out)
	}
	owner.mustStatus(200, "PATCH", "/api/works/"+method, obj{"allowDownload": false})
	if bad, _ := mcpCallTool(t, e.origin, makerToken, "yaji_get_capability", obj{"versionId": mv, "path": "prompt.md"}, ""); !bad {
		t.Fatal("read with downloads disabled")
	}
	if out := call(makerToken, "search_capabilities", obj{"q": "航海"}); len(out["items"].([]any)) != 0 {
		t.Fatal("unavailable method recommended", out)
	}
	owner.mustStatus(200, "PATCH", "/api/works/"+method, obj{"allowDownload": true})
	alternative := owner.createWork("另一种记录法", "prompt")
	av := create(authorToken, alternative, obj{"capability": obj{"task": "整理航海手记", "input": "当日记录", "output": "Markdown", "usage": "阅读 prompt.md"}})
	e.publishPublic(t, owner, nil, alternative, av)
	for _, tc := range []struct{ outcome, want string }{{"passed", mv}, {"failed", av}} {
		call(authorToken, "record_version_evidence", obj{"workId": method, "versionId": mv, "task": "核对模板", "harness": "local-test", "outcome": tc.outcome})
		results := call(makerToken, "search_capabilities", obj{"q": "航海", "limit": 1})["items"].([]any)
		if len(results) != 1 || results[0].(obj)["versionId"] != tc.want {
			t.Fatal(tc, results)
		}
	}
	owner.mustStatus(200, "PATCH", "/api/works/"+alternative, obj{"visibility": "private"})
	result := maker.createWork("航海手记样例", "prompt")
	rv := create(makerToken, result, obj{"relations": []obj{{"kind": "created_with", "versionId": mv}, {"kind": "depends_on", "versionId": mv}}})
	path := "/api/works/" + method + "/versions/" + mv + "/recipe"
	anon := e.newClient()
	anon.t = t
	checkExamples := func(count int) {
		t.Helper()
		status, data, h := anon.json("GET", path, nil, nil)
		if status != 200 || len(data["examples"].([]any)) != count || !strings.Contains(h.Get("Cache-Control"), "no-store") {
			t.Fatalf("reverse links: %d %+v", status, data)
		}
	}
	checkCredit := func(count int) {
		t.Helper()
		out := call(authorToken, "list_my_works", obj{})
		if len(out["credits"].([]any)) != count {
			t.Fatalf("expected %d public credits, got %+v", count, out["credits"])
		}
	}
	// Fixed samples load independently of the card's single-example projection.
	showPath := "/api/works/" + method + "/versions/" + mv + "/showcase"
	show := anon.mustStatus(200, "GET", showPath, nil)
	if len(show["examples"].([]any)) != 2 || show["examples"].([]any)[1].(obj)["label"] != "返航" {
		t.Fatal(show)
	}
	card := anon.mustStatus(200, "GET", "/api/works/"+method, nil)["work"].(obj)["showcase"].(obj)
	if len(card["examples"].([]any)) != 1 || card["exampleCount"] != float64(2) {
		t.Fatal(card)
	}
	anon.mustStatus(404, "GET", "/api/works/"+result+"/versions/"+mv+"/showcase", nil)
	related := func(id string) []any {
		return anon.mustStatus(200, "GET", "/api/gallery?view=related&versionId="+id, nil)["items"].([]any)
	}
	if items := related(mv); len(items) != 0 {
		t.Fatal("unpublished result leaked", items)
	}
	checkCredit(0)
	checkExamples(0)
	e.publishPublic(t, maker, nil, result, rv)
	if items := related(mv); len(items) != 1 || items[0].(obj)["versionId"] != rv || items[0].(obj)["reason"] != "result" {
		t.Fatal(items)
	}
	checkExamples(1)
	checkCredit(1)
	ref := obj{"versionId": rv}
	recipe := call(makerToken, "get_creation_recipe", ref)
	if len(recipe["sources"].([]any)) != 1 || recipe["sources"].([]any)[0].(obj)["versionId"] != mv {
		t.Fatalf("sources %+v", recipe)
	}
	deps := call(makerToken, "resolve_dependencies", ref)
	if len(deps["items"].([]any)) != 1 || deps["missingRequired"] != float64(0) {
		t.Fatalf("dependencies %+v", deps)
	}
	newer := owner.createVersion(method, "1.1.0", "prompt.md", []byte("newer"))
	owner.publish(method, newer["id"].(string))
	if out := call(makerToken, "search_capabilities", obj{"q": "航海"}); len(out["items"].([]any)) != 0 {
		t.Fatalf("stale default %+v", out)
	}
	if out := call(makerToken, "resolve_dependencies", ref); out["items"].([]any)[0].(obj)["versionId"] != mv {
		t.Fatalf("version drift %+v", out)
	}
	if items := call(makerToken, "get_gallery", obj{"versionId": rv})["items"].([]any); len(items) != 1 || items[0].(obj)["versionId"] != mv || items[0].(obj)["reason"] != "source" {
		t.Fatal(items)
	}
	owner.mustStatus(200, "PATCH", "/api/works/"+method, obj{"visibility": "private"})
	if st, _, _ := anon.json("GET", path, nil, nil); st != 404 {
		t.Fatalf("private HTTP status %d", st)
	}
	if items := related(rv); len(items) != 0 {
		t.Fatal("private source linked", items)
	}
	owner.mustStatus(404, "GET", "/api/gallery?view=related&versionId="+mv, nil)
	anon.mustStatus(404, "GET", showPath, nil)
	checkCredit(0)
	hidden := call(makerToken, "get_creation_recipe", ref)
	raw, _ := json.Marshal(hidden)
	if strings.Contains(string(raw), mv) || strings.Contains(string(raw), method) || hidden["dependencies"].(obj)["missingRequired"] != float64(1) {
		t.Fatalf("private link %+v", hidden)
	}
	if bad, _ := mcpCallTool(t, e.origin, makerToken, "yaji_create_version", obj{"workId": result, "semver": "2.0.0", "files": files, "creation": obj{"relations": []obj{{"kind": "created_with", "versionId": mv}}}}, ""); !bad {
		t.Fatal("private target accepted")
	}
}

func TestVersionCoverFromAgent(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "封面创作者")
	other := e.register(t, "另一位作者")
	login := func(c *testClient) string {
		token, _, _ := oauthFlowMCP(t, c, "http://127.0.0.1:53682/callback", "yaji:read yaji:publish")
		return token
	}
	token := login(owner)
	work := owner.createWork("插画", "site")
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 180, 128))); err != nil {
		t.Fatal(err)
	}
	bad, res := mcpCallTool(t, e.origin, token, "yaji_create_version", map[string]any{"workId": work, "semver": "1.0.0", "files": []map[string]any{
		{"path": "index.html", "content": string(htmlDoc("cover"))}, {"path": "poster.png", "content": base64.StdEncoding.EncodeToString(buf.Bytes()), "encoding": "base64"},
	}}, "")
	if bad {
		t.Fatal(res)
	}
	id := mcpObject(t, res)["version"].(map[string]any)["id"]
	args := map[string]any{"workId": work, "versionId": id, "path": "poster.png"}
	for _, invalid := range []string{"", "not-a-sha", strings.Repeat("0", 64)} {
		if invalid != "" {
			args["sha256"] = invalid
		}
		if bad, _ := mcpCallTool(t, e.origin, token, "yaji_set_work_cover", args, ""); !bad {
			t.Fatal("accepted incorrect digest", invalid)
		}
	}
	if status, _, _ := owner.do("GET", "/api/works/"+work+"/cover", nil, "", nil); status != 404 {
		t.Fatal("cover changed after failed validation", status)
	}
	args["sha256"] = fmt.Sprintf("sha256:%x", sha256.Sum256(buf.Bytes()))
	if bad, _ := mcpCallTool(t, e.origin, login(other), "yaji_set_work_cover", args, ""); !bad {
		t.Fatal("unauthorized change")
	}
	if bad, out := mcpCallTool(t, e.origin, token, "yaji_set_work_cover", args, "agent-cover-set"); bad {
		t.Fatal(out)
	}
	status, h, data := owner.do("GET", "/api/works/"+work+"/cover", nil, "", nil)
	if status != 200 || !bytes.Equal(data, buf.Bytes()) || !strings.Contains(h.Get("Cache-Control"), "no-store") {
		t.Fatalf("cover status=%d cache=%s", status, h.Get("Cache-Control"))
	}
}
