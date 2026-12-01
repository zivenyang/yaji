package api_test

import (
	"context"
	"net/http"
	"testing"
)

// TestWorkArchiveUnarchiveAndDelete 覆盖 P1 归档语义：公开页仍 200 + 只读、仍在发现/用户空间展示、
// 内容写操作 409 work_archived、归档不撤票据、解档恢复写操作、归档态可删除（§3.4）。
func TestWorkArchiveUnarchiveAndDelete(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "生命周期作者")
	admin := e.register(t, "生命周期管理员")
	viewer := e.register(t, "生命周期访客")
	e.promoteAdmin(t, admin)

	workID := owner.createWork("可归档作品", "site")
	version := owner.createVersion(workID, "1.0.0", "index.html", htmlDoc("可归档作品"))
	versionID := version["id"].(string)
	e.publishPublic(t, owner, admin, workID, versionID)

	if status, _ := viewer.getWork(workID, ""); status != http.StatusOK {
		t.Fatalf("公开作品初始应可读，实际 %d", status)
	}
	// 只有所有者可以归档/删除。
	viewer.mustStatus(http.StatusForbidden, http.MethodPost, "/api/works/"+workID+"/archive", map[string]any{})
	viewer.mustStatus(http.StatusForbidden, http.MethodDelete, "/api/works/"+workID, nil)

	archived := owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/archive", map[string]any{})
	if archived["archived"] != true || archived["state"] != "archived" {
		t.Fatalf("归档响应应为 WorkCard + archived/state: %+v", archived)
	}
	// 归档后公开读仍 200，并带只读徽标字段。
	if status, detail := viewer.getWork(workID, ""); status != http.StatusOK {
		t.Fatalf("归档后公开读应 200，实际 %d", status)
	} else if detail["work"].(map[string]any)["state"] != "archived" {
		t.Fatalf("归档作品卡片 state 应为 archived: %+v", detail["work"])
	}
	// 归档后写操作停止，删除/解档除外。
	status, body, _ := owner.json(http.MethodPatch, "/api/works/"+workID, map[string]any{"summary": "改简介"}, nil)
	if status != http.StatusConflict || body["error"].(map[string]any)["code"] != "work_archived" {
		t.Fatalf("归档后编辑期望 409 work_archived，实际 %d %+v", status, body)
	}
	status, body, _ = owner.json(http.MethodPost, "/api/works/"+workID+"/versions/"+versionID+"/publish", map[string]any{}, nil)
	if status != http.StatusConflict || body["error"].(map[string]any)["code"] != "work_archived" {
		t.Fatalf("归档后发版期望 409 work_archived，实际 %d %+v", status, body)
	}
	// 归档不撤销已签发票据：新票据仍可签发。
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/versions/"+versionID+"/download-ticket", nil)
	// 我的作品与用户空间均保留归档项。
	mine := owner.mustStatus(http.StatusOK, http.MethodGet, "/api/me/works", nil)
	foundArchived := false
	for _, raw := range mine["items"].([]any) {
		card := raw.(map[string]any)
		if card["id"] == workID {
			foundArchived = card["state"] == "archived"
		}
	}
	if !foundArchived {
		t.Fatalf("我的作品应保留归档项并标 state=archived: %+v", mine)
	}
	userWorks := viewer.mustStatus(http.StatusOK, http.MethodGet, "/api/users/"+owner.userID+"/works", nil)
	foundInUserSpace := false
	for _, raw := range userWorks["items"].([]any) {
		if raw.(map[string]any)["id"] == workID {
			foundInUserSpace = true
		}
	}
	if !foundInUserSpace {
		t.Fatalf("用户空间应展示归档作品: %+v", userWorks)
	}
	activeUserWorks := viewer.mustStatus(http.StatusOK, http.MethodGet, "/api/users/"+owner.userID+"/works?state=active", nil)
	for _, raw := range activeUserWorks["items"].([]any) {
		if raw.(map[string]any)["id"] == workID {
			t.Fatalf("state=active 不应包含归档作品")
		}
	}
	// 默认发现流包含归档（降权），state=active 排除。
	publicFeed := viewer.mustStatus(http.StatusOK, http.MethodGet, "/api/works?view=public", nil)
	seen := false
	for _, raw := range publicFeed["items"].([]any) {
		if raw.(map[string]any)["id"] == workID {
			seen = true
		}
	}
	if !seen {
		t.Fatalf("默认发现流应包含归档作品: %+v", publicFeed)
	}
	activeFeed := viewer.mustStatus(http.StatusOK, http.MethodGet, "/api/works?state=active", nil)
	for _, raw := range activeFeed["items"].([]any) {
		if raw.(map[string]any)["id"] == workID {
			t.Fatalf("state=active 不应包含归档作品: %+v", activeFeed)
		}
	}

	// 解档恢复写操作。
	unarchived := owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/unarchive", map[string]any{})
	if unarchived["archived"] != false || unarchived["state"] != "active" {
		t.Fatalf("解档响应错误: %+v", unarchived)
	}
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"summary": "解档后可以改简介"})
	if status, _ := viewer.getWork(workID, ""); status != http.StatusOK {
		t.Fatalf("恢复后公开作品应可读，实际 %d", status)
	}

	// 归档态允许删除（设计 §3.4：仅解档/删除）。
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/archive", map[string]any{})
	deleted := owner.mustStatus(http.StatusOK, http.MethodDelete, "/api/works/"+workID, nil)
	if deleted["deleted"] != true {
		t.Fatalf("删除响应错误: %+v", deleted)
	}
	if status, _ := owner.getWork(workID, ""); status != http.StatusNotFound {
		t.Fatalf("删除后作品应 404，实际 %d", status)
	}
	var versions int
	if err := e.store.Pool.QueryRow(context.Background(), `select count(*) from work_versions where work_id=$1`, workID).Scan(&versions); err != nil {
		t.Fatalf("查询版本失败: %v", err)
	}
	if versions != 0 {
		t.Fatalf("删除作品后版本应级联清理，剩余 %d", versions)
	}
}
