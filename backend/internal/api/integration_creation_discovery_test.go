package api_test

import (
	"net/url"
	"strings"
	"testing"
)

// Search only the displayed default pin, with the same live source and
// dependency checks for anonymous Web readers and authorized MCP clients.
func TestCreationDiscovery(t *testing.T) {
	type obj = map[string]any
	e := getEnv(t)
	owner := e.register(t, "星河创作社")
	anon := e.newClient()
	anon.t = t
	token, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/discover", "yaji:read yaji:publish")
	reader, _, _ := oauthFlowMCP(t, e.register(t, "读者"), "http://127.0.0.1:53682/browse", "yaji:read")
	create := func(title string, d obj) (string, string) {
		t.Helper()
		work := owner.createWork("星图"+title, "prompt")
		v := resumeCall(t, e, token, "create_version", obj{"workId": work, "semver": "1.0.0", "files": []obj{{"path": "prompt.md", "content": "内部文件内容"}}, "creation": d})["version"].(obj)["id"].(string)
		e.publishPublic(t, owner, nil, work, v)
		return work, v
	}
	capability := obj{"task": "规划流星夜观测", "input": "天文星历", "output": "观星路线", "usage": "内部使用说明"}
	base, bv := create("来源", obj{"capability": capability})
	both, dual := create("兼具展示和能力", obj{"capability": capability, "showcase": obj{"headline": "夏夜路线图"}, "relations": []obj{{"kind": "depends_on", "versionId": bv, "optional": true}}})
	_, credit := create("成果", obj{"relations": []obj{{"kind": "created_with", "versionId": bv}}})
	_, dep := create("依赖", obj{"capability": capability, "relations": []obj{{"kind": "depends_on", "versionId": bv}}})
	page := func(mode, query, extra string) obj {
		t.Helper()
		status, data, h := anon.json("GET", "/api/works?creation="+mode+"&q="+url.QueryEscape(query)+extra, nil, nil)
		if status != 200 || !strings.Contains(h.Get("Cache-Control"), "no-store") {
			t.Fatalf("%s: %d %+v %v", mode, status, data, h)
		}
		return data
	}
	check := func(p obj, want ...string) {
		t.Helper()
		items := p["items"].([]any)
		if len(items) != len(want) || p["nextCursor"] != nil {
			t.Fatalf("want %v, got %v", want, p)
		}
		for i, id := range want {
			if items[i].(obj)["defaultVersionId"] != id {
				t.Fatalf("want %v, got %v", want, p)
			}
		}
	}
	capabilities := func(limit int, want ...string) {
		t.Helper()
		result := resumeCall(t, e, reader, "search_capabilities", obj{"q": "天文星历", "limit": limit})
		items := result["items"].([]any)
		if len(items) != len(want) {
			t.Fatalf("want capabilities %v, got %v", want, items)
		}
		for i, id := range want {
			if items[i].(obj)["versionId"] != id || items[i].(obj)["downloadable"] != true {
				t.Fatalf("want capabilities %v, got %v", want, items)
			}
		}
	}
	check(page("result", "星图", ""), credit, dual)
	check(page("method", "星图", ""), dep, dual, bv)
	check(page("result", "夏夜路线图", "&kind=prompt&tags="+url.QueryEscape("测试")), dual)
	check(page("result", "夏夜路线图", "&kind=doc"))
	check(page("result", "观星路线", ""))
	check(page("method", "夏夜路线图", ""))
	check(page("method", "内部使用说明", ""))
	check(page("method", "内部文件内容", ""))
	for _, q := range []string{"天文星历", "观星路线", "规划流星夜观测", "星河创作社"} {
		check(page("method", q, ""), dep, dual, bv)
	}
	ordinary := anon.mustStatus(200, "GET", "/api/works?q="+url.QueryEscape("观星路线"), nil)
	check(ordinary)
	for _, invalid := range []string{"other", "", "method&creation=result"} {
		anon.mustStatus(400, "GET", "/api/works?creation="+invalid, nil)
	}
	for _, invalid := range []string{"other", ""} {
		if bad, _ := mcpCallTool(t, e.origin, reader, "yaji_search_works", obj{"creation": invalid}, ""); !bad {
			t.Fatal("search ignored invalid mode", invalid)
		}
	}
	for _, sort := range []string{"latest", "featured", "popular"} {
		first := page("method", "观星路线", "&limit=1&sort="+sort)
		items := first["items"].([]any)
		if len(items) != 1 || items[0].(obj)["defaultVersionId"] != dep || items[0].(obj)["methodTask"] != capability["task"] || first["nextCursor"] == nil {
			t.Fatal(first)
		}
		second := resumeCall(t, e, reader, "search_works", obj{"creation": "method", "sort": sort, "q": "观星路线", "cursor": first["nextCursor"], "limit": 2})
		check(second, dual, bv)
		if second["items"].([]any)[0].(obj)["methodTask"] != capability["task"] {
			t.Fatal(second)
		}
		anon.mustStatus(400, "GET", "/api/works?creation=result&cursor="+first["nextCursor"].(string), nil)
		anon.mustStatus(400, "GET", "/api/works?cursor="+first["nextCursor"].(string), nil)
	}
	// More than a complete scan window of legacy pins with public method
	// declarations but no tarball. None may count toward the visible limit.
	if _, err := e.store.Exec(t.Context(), `insert into works(id,owner_id,title,kind,slug,visibility,created_at,updated_at,published_at)
        select 'wk_old'||n,$1,'星图历史方法','prompt','old-'||n,'public',now(),now(),now() from generate_series(1,65) n`, owner.userID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Exec(t.Context(), `insert into work_versions(id,work_id,semver,status,digest,created_at,published_at,profile,license_source)
        select 'ver_old'||n,'wk_old'||n,semver,'published',digest,now(),now(),profile,license_source
        from work_versions cross join generate_series(1,65) n where id=$1`, bv); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Exec(t.Context(), `update works set default_version_id='ver_old'||n,latest_version_id='ver_old'||n
        from generate_series(1,65) n where id='wk_old'||n`); err != nil {
		t.Fatal(err)
	}
	capabilities(1, dep)
	capabilities(3, dep, dual, bv)
	check(page("method", "天文星历", ""), dep, dual, bv)
	legacyPin := obj{"workId": "wk_old1", "versionId": "ver_old1", "methodVersionId": "ver_old1", "origin": e.origin}
	legacyPath := "/api/works/wk_old1/versions/ver_old1"
	if recipe := anon.mustStatus(200, "GET", legacyPath+"/recipe", nil); recipe["canUse"] != false || recipe["canReuse"] != false {
		t.Fatal(recipe)
	}
	if options := anon.mustStatus(200, "GET", legacyPath+"/reuse", nil); len(options["methods"].([]any)) != 0 {
		t.Fatal(options)
	}
	if bad, out := mcpCallTool(t, e.origin, reader, "yaji_preview_reuse", obj{"reuse": legacyPin}, ""); !bad || out["code"] != "not_found" {
		t.Fatal(out)
	}
	if bad, out := mcpCallTool(t, e.origin, token, "yaji_create_version", obj{"workId": both, "semver": "9.0.0", "files": []obj{{"path": "prompt.md", "content": "回流"}}, "creation": obj{"reuse": legacyPin}}, ""); !bad || out["code"] != "invalid" {
		t.Fatal(out)
	}
	// A stale persisted pointer is rejected during card rendering. The first
	// page must still be filled and its cursor must point at the visible row.
	insertLegacyPublished(t, e, dep, "ver_newer", "2.0.0", false, false)
	first := page("method", "天文星历", "&limit=1")
	if len(first["items"].([]any)) != 1 || first["items"].([]any)[0].(obj)["defaultVersionId"] != dual || first["nextCursor"] == nil {
		t.Fatal(first)
	}
	check(page("method", "天文星历", "&limit=1&cursor="+first["nextCursor"].(string)), bv)
	if _, err := e.store.Exec(t.Context(), `update work_versions set status='withdrawn',withdrawn_at=now() where id='ver_newer'`); err != nil {
		t.Fatal(err)
	}
	owner.mustStatus(200, "PATCH", "/api/works/"+base, obj{"allowDownload": false})
	// Newest candidate loses a required dependency. Result count and cursor
	// reflect the remaining eligible methods, including the optional one.
	check(page("method", "星图", "&limit=1"), dual)
	capabilities(1, dual)
	check(page("result", "星图", ""), credit, dual)
	owner.mustStatus(200, "PATCH", "/api/works/"+base, obj{"visibility": "private"})
	check(page("result", "星图", "&limit=1"), dual)
	check(resumeCall(t, e, token, "search_works", obj{"creation": "result", "q": "星图", "limit": 1}), dual)
	owner.mustStatus(200, "POST", "/api/works/"+both+"/archive", obj{})
	check(page("method", "星图", "&includeArchived=true"))
	check(page("result", "星图", ""))
	owner.mustStatus(200, "POST", "/api/works/"+both+"/unarchive", obj{})
	check(page("method", "星图", ""), dual)
	newer := owner.createVersion(both, "2.0.0", "prompt.md", []byte("新内容"))["id"].(string)
	owner.confirmVersionLegal(both, newer)
	owner.publish(both, newer)
	check(page("method", "天文星历", ""))
	check(page("result", "夏夜路线图", ""))
	owner.mustStatus(200, "PATCH", "/api/works/"+base, obj{"visibility": "public"})
	owner.mustStatus(200, "PATCH", "/api/works/"+base, obj{"allowDownload": true})
	capabilities(2, dep, bv)
	check(page("result", "星图", ""), credit)
	if _, err := e.store.Exec(t.Context(), `update users set status='disabled' where id=$1`, owner.userID); err != nil {
		t.Fatal(err)
	}
	check(page("result", "星图", ""))
	capabilities(2)
}
