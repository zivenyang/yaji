package api_test

import (
	"context"
	"net/http"
	"testing"
)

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
	if archived["archived"] != true {
		t.Fatalf("归档响应错误: %+v", archived)
	}
	if status, _ := viewer.getWork(workID, ""); status != http.StatusNotFound {
		t.Fatalf("归档后非所有者应 404，实际 %d", status)
	}
	ownerWork := owner.mustStatus(http.StatusOK, http.MethodGet, "/api/works/"+workID, nil)
	if ownerWork["work"].(map[string]any)["archived"] != true {
		t.Fatalf("所有者应能看到 archived 标记: %+v", ownerWork)
	}
	mine := owner.mustStatus(http.StatusOK, http.MethodGet, "/api/me/works", nil)
	foundArchived := false
	for _, raw := range mine["items"].([]any) {
		card := raw.(map[string]any)
		if card["id"] == workID {
			foundArchived = card["archived"] == true
		}
	}
	if !foundArchived {
		t.Fatalf("我的作品应保留归档项: %+v", mine)
	}
	profile := viewer.mustStatus(http.StatusOK, http.MethodGet, "/api/users/"+owner.userID, nil)
	if profile["publicWorks"] != float64(0) {
		t.Fatalf("归档作品不应计入公开作品数: %+v", profile)
	}
	publicFeed := viewer.mustStatus(http.StatusOK, http.MethodGet, "/api/works?view=public", nil)
	for _, raw := range publicFeed["items"].([]any) {
		if raw.(map[string]any)["id"] == workID {
			t.Fatalf("归档作品不应进入发现流: %+v", publicFeed)
		}
	}

	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/unarchive", map[string]any{})
	if status, _ := viewer.getWork(workID, ""); status != http.StatusOK {
		t.Fatalf("恢复后公开作品应可读，实际 %d", status)
	}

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
