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
	owner.mustStatus(400, "PUT", base+"/thanks", on)
	owner.mustStatus(200, "PUT", base+"/pick", on)
	public := func() obj { return anon.mustStatus(200, "GET", "/api/users/"+owner.userID, nil) }
	if public()["pick"].(obj)["versionId"] != v {
		t.Fatal("wrong pin")
	}
	for i := 0; i < 2; i++ {
		viewer.mustStatus(200, "PUT", base+"/thanks", on)
	}
	if result := anon.mustStatus(200, "GET", base+"/recipe", nil); result["thanks"] != float64(1) || result["thanked"] != false {
		t.Fatal(result)
	}
	if got := viewer.mustStatus(200, "GET", base+"/recipe", nil)["thanked"]; got != true {
		t.Fatal(got)
	}
	token, _, _ := oauthFlowMCP(t, viewer, "http://127.0.0.1:53682/gallery", "yaji:read yaji:social")
	bad, out := mcpCallTool(t, e.origin, token, "yaji_set_gallery_action", obj{"action": "thanks", "workId": work, "versionId": v, "enabled": false}, "remove-thanks")
	if bad || mcpObject(t, out)["enabled"] != false {
		t.Fatal(out)
	}
	if got := owner.mustStatus(200, "GET", "/api/me/works", nil)["thanks"]; got != float64(0) {
		t.Fatal(got)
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
