package api_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestVersionQuality(t *testing.T) {
	type obj = map[string]any
	e := getEnv(t)
	owner, viewer := e.register(t, "周报维护者"), e.register(t, "周报读者")
	guest := e.newClient()
	guest.t = t
	write, _, _ := oauthFlowMCP(t, owner, "http://127.0.0.1:53682/quality-owner", "yaji:read yaji:feedback yaji:publish")
	read, _, _ := oauthFlowMCP(t, viewer, "http://127.0.0.1:53682/quality-viewer", "yaji:read")
	work := owner.createWork("核对周报升级", "site")
	base := "/api/works/" + work
	versions := base + "/versions/"
	old := owner.createVersion(work, "1.0.0", "index.html", htmlDoc("ORIGINAL_BODY"))["id"].(string)
	e.publishPublic(t, owner, nil, work, old)
	create := func(title, visibility string) obj {
		return owner.mustStatus(201, "POST", base+"/issues", obj{"title": title, "body": "ISSUE_BODY", "visibility": visibility, "versionContextId": old})["issue"].(obj)
	}
	a, b, secret := create("缺负责人", "public"), create("缺日期", "public"), create("SECRET_TITLE", "internal")
	create("待跟进", "public")
	create("SECRET_OPEN", "internal")
	target := owner.createVersion(work, "1.1.0", "index.html", htmlDoc("NEW_BODY"))["id"].(string)
	path := versions + target + "/quality"
	owner.mustStatus(404, "GET", path, nil)
	owner.confirmVersionLegal(work, target)
	owner.publish(work, target)
	record := func(issue obj, kind, outcome, task string) {
		args := obj{"harness": "client", "method": "automated", "task": task, "outcome": outcome}
		if kind != "" {
			args["verificationKind"] = kind
		}
		if issue != nil {
			args["number"] = issue["number"]
		}
		owner.mustStatus(201, "POST", versions+target+"/evidence", args)
	}
	record(nil, "", "passed", "历史记录")
	record(nil, "file_check", "passed", "模板含负责人")
	record(nil, "isolated_run", "passed", "旧用例")
	record(nil, "isolated_run", "failed", "输出仍缺负责人")
	record(a, "real_environment", "passed", "ISSUE_TEST")
	record(secret, "isolated_run", "passed", "SECRET_TEST")
	for _, issue := range []obj{a, b, secret} {
		if bad, res := mcpCallTool(t, e.origin, write, "yaji_manage_issue", obj{"action": "resolve", "workId": work, "number": issue["number"], "fixedVersionId": target}, ""); bad {
			t.Fatal(res)
		}
	}
	check := func() obj {
		t.Helper()
		status, report, h := guest.json("GET", path+"?fromVersionId="+old, nil, nil)
		if status != 200 || !strings.Contains(h.Get("Cache-Control"), "no-store") || !strings.Contains(h.Get("Vary"), "Cookie") {
			t.Fatal(status, report, h)
		}
		bad, res := mcpCallTool(t, e.origin, read, "yaji_get_version_quality", obj{"workId": work, "versionId": target, "fromVersionId": old}, "")
		if bad || res["objectId"] != target || !reflect.DeepEqual(report, mcpObject(t, res)) {
			t.Fatalf("HTTP=%v MCP=%v", report, res)
		}
		if !reflect.DeepEqual(report, owner.mustStatus(200, "GET", path+"?fromVersionId="+old, nil)) {
			t.Fatal("author inherited non-public Issue data")
		}
		raw, _ := json.Marshal(report)
		for _, hidden := range []string{"SECRET_", "ISSUE_", "ORIGINAL_BODY", "NEW_BODY", secret["id"].(string), "旧用例"} {
			if strings.Contains(string(raw), hidden) {
				t.Fatal(hidden, report)
			}
		}
		return report
	}
	report := check()
	cmp := report["comparison"].(obj)
	if cmp["fromVersionId"] != old || cmp["modified"].(obj)["paths"].([]any)[0] != "index.html" || report["versionId"] != target {
		t.Fatal(report)
	}
	checks := report["verification"].([]any)
	if len(checks) != 3 || checks[0].(obj)["verificationKind"] != "file_check" || checks[1].(obj)["outcome"] != "failed" || checks[1].(obj)["passed"] != float64(1) || checks[1].(obj)["failed"] != float64(1) || checks[2].(obj)["verificationKind"] != "unspecified" {
		t.Fatal(checks)
	}
	if report["maintenance"].(obj)["status"] != "feedback_open" {
		t.Fatal(report)
	}
	activity := report["maintenance"].(obj)["publicIssues"].(obj)
	fixes := activity["fixes"].([]any)
	if activity["openCount"] != float64(1) || activity["fixedCount"] != float64(2) || len(fixes) != 2 || fixes[0].(obj)["authorVerification"] != nil || fixes[1].(obj)["authorVerification"].(obj)["outcome"] != "passed" {
		t.Fatal(activity)
	}
	owner.mustStatus(200, "PATCH", base+"/issues/1", obj{"state": "open"})
	if act := check()["maintenance"].(obj)["publicIssues"].(obj); act["fixedCount"] != float64(1) || act["openCount"] != float64(2) {
		t.Fatal(act)
	}
	for _, q := range []string{"?fromVersionId=", "?fromVersionId=latest", "?fromVersionId=" + target, "?fromVersionId=" + old + "&fromVersionId=" + old, "?extra=x"} {
		guest.mustStatus(400, "GET", path+q, nil)
	}
	other := owner.createWork("另一个作品", "site")
	private := owner.createVersion(other, "1.0.0", "index.html", htmlDoc("private"))["id"].(string)
	owner.confirmVersionLegal(other, private)
	owner.publish(other, private)
	privPath := "/api/works/" + other + "/versions/" + private + "/quality"
	guest.mustStatus(404, "GET", privPath, nil)
	viewer.mustStatus(404, "GET", privPath, nil)
	if got := owner.mustStatus(200, "GET", privPath, nil); got["comparison"] != nil || len(got["verification"].([]any)) != 0 || got["maintenance"].(obj)["publicIssues"] != nil {
		t.Fatal(got)
	}
	owner.mustStatus(404, "GET", path+"?fromVersionId="+private, nil)
	// Release chronology can disagree with both stable and highest SemVer.
	pre := owner.createVersion(work, "1.0.5-rc.1", "index.html", htmlDoc("prerelease"))["id"].(string)
	owner.confirmVersionLegal(work, pre)
	owner.publish(work, pre)
	if latest := check()["maintenance"].(obj)["latestRelease"].(obj); latest["versionId"] != pre || latest["prerelease"] != true {
		t.Fatal(latest)
	}
	admin := e.register(t, "核对版本管理员")
	e.promoteAdmin(t, admin)
	admin.mustStatus(200, "POST", "/api/admin/works/"+work+"/versions/"+pre+"/takedown", obj{"category": "other", "internalReason": "验证被隔离的预发布版本不再显示"})
	owner.mustStatus(404, "GET", path+"?fromVersionId="+pre, nil)
	guest.mustStatus(404, "GET", versions+pre+"/quality", nil)
	owner.mustStatus(200, "PATCH", base, obj{"issuesVisibility": "internal"})
	if got := check()["maintenance"].(obj); got["publicIssues"] != nil || got["status"] != "feedback_not_public" {
		t.Fatal(got)
	}
	owner.mustStatus(200, "POST", base+"/archive", obj{})
	if got := check()["maintenance"].(obj); got["status"] != "archived" || got["archivedAt"] == nil || got["latestRelease"].(obj)["versionId"] != target {
		t.Fatal(got)
	}
	owner.mustStatus(200, "POST", base+"/unarchive", obj{})
	owner.mustStatus(200, "POST", versions+old+"/withdraw", obj{"reason": "撤回基准"})
	guest.mustStatus(404, "GET", path+"?fromVersionId="+old, nil)
	owner.mustStatus(404, "GET", versions+old+"/quality", nil)
	if bad, res := mcpCallTool(t, e.origin, read, "yaji_get_version_quality", obj{"workId": work, "versionId": target, "fromVersionId": old}, ""); !bad || res["code"] != "version_not_found" {
		t.Fatal(res)
	}
	// More than one page of newer but ineligible releases cannot hide
	// the last version that is actually readable by a public visitor.
	for n := 0; n < 34; n++ {
		insertLegacyPublished(t, e, target, fmt.Sprintf("ver_rc10_legacy_%d", n), fmt.Sprintf("2.0.%d", n), true, false)
	}
	if latest := guest.mustStatus(200, "GET", path, nil)["maintenance"].(obj)["latestRelease"].(obj); latest["versionId"] != target {
		t.Fatal(latest)
	}
}

func TestVersionQualityLicenseFile(t *testing.T) {
	type obj = map[string]any
	e := getEnv(t)
	owner, viewer := e.register(t, "许可作者"), e.register(t, "许可读者")
	read, _, _ := oauthFlowMCP(t, viewer, "http://127.0.0.1:53682/quality-license", "yaji:read")
	work := owner.createWork("文件许可比较", "doc")
	root := "/api/works/" + work + "/versions/"
	publish := func(semver, terms string) string {
		t.Helper()
		files := map[string][]byte{"README.md": []byte("# 团队周报")}
		if terms != "" {
			files["terms.md"] = []byte(terms)
		}
		id := owner.createVersion(work, semver, "example.zip", mustZip(t, files))["id"].(string)
		version := owner.mustStatus(200, "PATCH", root+id, obj{
			"license":   obj{"kind": "custom", "name": "使用约定", "file": "terms.md"},
			"copyright": obj{"holder": "验收", "years": "2026", "notice": "© 2026 验收"},
		})["version"].(obj)
		if version["licenseConfirmationRequired"] == true {
			owner.confirmLicense(work, id, "确认隔离验收许可")
		}
		if semver == "1.0.0" {
			e.publishPublic(t, owner, nil, work, id)
		} else {
			owner.publish(work, id)
		}
		return id
	}
	one := publish("1.0.0", "允许团队共享")
	two := publish("2.0.0", "仅限个人使用")
	three := publish("3.0.0", "")
	for _, pair := range [][2]string{{one, two}, {two, one}, {one, three}, {three, one}} {
		from, to := pair[0], pair[1]
		path := root + to + "/quality?fromVersionId=" + from
		failed, response := mcpCallTool(t, e.origin, read, "yaji_get_version_quality", obj{"workId": work, "versionId": to, "fromVersionId": from}, "")
		if from == three || to == three {
			webErr := viewer.mustStatus(409, "GET", path, nil)["error"].(obj)
			if !failed || response["code"] != "invalid_artifact" || webErr["code"] != response["code"] || webErr["details"].(obj)["reason"] != "license_file_unavailable" || response["details"].(obj)["reason"] != "license_file_unavailable" {
				t.Fatal(response, webErr)
			}
			continue
		}
		web := viewer.mustStatus(200, "GET", path, nil)
		if failed || !reflect.DeepEqual(web, mcpObject(t, response)) {
			t.Fatal(web, response)
		}
		diff := web["comparison"].(obj)
		if !reflect.DeepEqual(diff["changed"], []any{"license"}) || !reflect.DeepEqual(diff["modified"].(obj)["paths"], []any{"terms.md"}) {
			t.Fatal(diff)
		}
		raw, _ := json.Marshal(web)
		if strings.Contains(string(raw), "允许团队共享") || strings.Contains(string(raw), "仅限个人使用") {
			t.Fatal("许可正文不应出现在摘要中")
		}
	}
}
