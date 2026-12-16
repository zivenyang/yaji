package api_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"strings"
	"testing"
)

func TestCreatorExhibition(t *testing.T) {
	type obj = map[string]any
	e := getEnv(t)
	owner, artist, other := e.register(t, "策展人"), e.register(t, "改编者"), e.register(t, "其他作者")
	anon := e.newClient()
	anon.t = t
	login := func(c *testClient) string {
		token, _, _ := oauthFlowMCP(t, c, "http://127.0.0.1:53682/exhibit", "yaji:read yaji:publish yaji:social")
		return token
	}
	tok, artTok := login(owner), login(artist)
	makeWork := func(c *testClient, token, title, source string) (string, string) {
		t.Helper()
		w := c.createWork(title, "prompt")
		decl := obj{"capability": obj{"task": "写作", "input": "素材", "output": "标题", "usage": "拟题"}}
		if source != "" {
			decl = obj{"relations": []obj{{"kind": "derived_from", "versionId": source}}}
		}
		bad, out := mcpCallTool(t, e.origin, token, "yaji_create_version", obj{"workId": w, "semver": "1.0.0", "creation": decl, "files": []obj{{"path": "prompt.md", "content": "分享你喜欢的颜色"}}}, "")
		if bad {
			t.Fatal(out)
		}
		version := mcpObject(t, out)["version"].(obj)["id"].(string)
		e.publishPublic(t, c, nil, w, version)
		return w, version
	}
	source, v1 := makeWork(owner, tok, "春天的树", "")
	result, v2 := makeWork(artist, artTok, "树下的新芽", v1)
	public := "/api/users/" + owner.userID + "/exhibition"
	mine := "/api/me/exhibition"
	path := "/api/me/curations/" + v2
	inbox := "/api/me/notifications"
	anon.mustStatus(401, "PUT", path, obj{"enabled": true})
	anon.mustStatus(401, "PATCH", mine, obj{"bio": "匿名"})
	owner.mustStatus(400, "PATCH", mine, obj{"displayed": []string{"creators_10"}})
	owner.mustStatus(400, "PATCH", mine, obj{"avatar": "javascript:alert(1)"})
	owner.mustStatus(400, "PATCH", mine, obj{"banner": "data:image/jpeg;base64,NOT_VALID"})
	owner.mustStatus(400, "PATCH", mine, obj{"bio": strings.Repeat("风", 121)})
	var photo bytes.Buffer
	if err := jpeg.Encode(&photo, image.NewRGBA(image.Rect(0, 0, 128, 128)), nil); err != nil {
		t.Fatal(err)
	}
	owner.mustStatus(200, "PATCH", mine, obj{"bio": "微风拂面", "banner": "night", "avatar": "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(photo.Bytes()), "displayed": []string{"published"}})
	owner.mustStatus(200, "PATCH", mine, obj{"bio": "读一本书"})
	status, view, h := anon.json("GET", public, nil, nil)
	if status != 200 || view["avatar"] != "custom" || view["bio"] != "读一本书" || view["banner"] != "night" || len(view["displayed"].([]any)) != 1 || view["milestones"] != nil || !strings.Contains(h.Get("Cache-Control"), "no-store") || view["inspired"] != float64(1) || len(view["connections"].([]any)) != 1 {
		t.Fatal(view, h)
	}
	if v := owner.mustStatus(200, "GET", path, nil); len(v["sources"].([]any)) != 1 {
		t.Fatal(v)
	}
	on := obj{"enabled": true, "sourceVersionId": v1, "note": "把四月留在了枝头"}
	artist.mustStatus(400, "PUT", path, on)
	other.mustStatus(400, "PUT", path, on)
	owner.mustStatus(400, "PUT", path, obj{"enabled": true, "sourceVersionId": v2})
	owner.mustStatus(400, "PUT", path, obj{"enabled": true, "note": strings.Repeat("a", 121)})
	other.mustStatus(200, "PUT", path, obj{"enabled": true})
	check := func(n int, note string) {
		t.Helper()
		items := anon.mustStatus(200, "GET", public, nil)["curations"].([]any)
		feed := artist.mustStatus(200, "GET", inbox, nil)
		if len(items) != n || feed["unreadCount"] != float64(n) {
			t.Fatal(items, feed)
		}
		if n > 0 && (items[0].(obj)["note"] != note || feed["items"].([]any)[0].(obj)["community"].(obj)["note"] != note) {
			t.Fatal(items, feed)
		}
		achievements, _ := json.Marshal(artist.mustStatus(200, "GET", "/api/users/"+artist.userID+"/exhibition", nil)["milestones"])
		if strings.Contains(string(achievements), "featured") != (n > 0) {
			t.Fatal(string(achievements))
		}
	}
	check(0, "")
	owner.mustStatus(200, "PUT", path, on)
	check(1, "把四月留在了枝头")
	if bad, _ := mcpCallTool(t, e.origin, tok, "yaji_set_curation", obj{"confirmed": false, "versionId": v2, "enabled": false}, ""); !bad {
		t.Fatal("unconfirmed curation")
	}
	if bad, out := mcpCallTool(t, e.origin, tok, "yaji_set_curation", obj{"confirmed": true, "enabled": true, "versionId": v2, "sourceVersionId": v1, "note": "新芽"}, "curation-retry"); bad {
		t.Fatal(out)
	}
	check(1, "新芽")
	if bad, out := mcpCallTool(t, e.origin, tok, "yaji_edit_exhibition", obj{"confirmed": true, "bio": "风与树"}, "exhibition-retry"); bad {
		t.Fatal(out)
	}
	if bad, out := mcpCallTool(t, e.origin, tok, "yaji_get_exhibition", obj{}, ""); bad || mcpObject(t, out)["bio"] != "风与树" {
		t.Fatal(out)
	}
	owner.mustStatus(200, "PATCH", "/api/works/"+source, obj{"visibility": "private"})
	check(0, "")
	if view := anon.mustStatus(200, "GET", public, nil); view["unavailable"] != nil || len(view["connections"].([]any)) != 0 || len(view["displayed"].([]any)) != 0 {
		t.Fatal(view)
	}
	owner.mustStatus(200, "PATCH", "/api/works/"+source, obj{"visibility": "public"})
	check(1, "新芽")
	owner.mustStatus(200, "PUT", path, obj{"enabled": false})
	if bad, out := mcpCallTool(t, e.origin, tok, "yaji_set_curation", obj{"confirmed": true, "enabled": true, "versionId": v2, "sourceVersionId": v1, "note": "新芽"}, "curation-retry"); bad {
		t.Fatal(out)
	}
	owner.mustStatus(200, "PATCH", mine, obj{"bio": "树与风"})
	if bad, out := mcpCallTool(t, e.origin, tok, "yaji_edit_exhibition", obj{"confirmed": true, "bio": "风与树"}, "exhibition-retry"); bad {
		t.Fatal(out)
	}
	if current := anon.mustStatus(200, "GET", public, nil); current["bio"] != "树与风" {
		t.Fatal(current)
	}
	check(0, "")
	owner.mustStatus(200, "PUT", path, on)
	check(1, "把四月留在了枝头")
	artist.mustStatus(200, "PATCH", "/api/works/"+result, obj{"visibility": "private"})
	check(0, "")
	owner.mustStatus(404, "PUT", path, on)
	owner.mustStatus(200, "PUT", path, obj{"enabled": false})
	artist.mustStatus(200, "PATCH", "/api/works/"+result, obj{"visibility": "public"})
	check(0, "")
}
