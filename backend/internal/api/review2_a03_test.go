package api_test

import (
	"net/http"
	"testing"
)

// TestA03WithdrawnVersionTicketsInvalidated 覆盖 A-03：撤回版本后，旧预览/下载票据
// 都是“先验证字节可用→再撤回→旧 URL 与新签均失效”；撤回事务撤销两类票（URL 不可再兑换）。
func TestA03WithdrawnVersionTicketsInvalidated(t *testing.T) {
	e := getEnv(t)
	fx := setupRegistrySecurityFixture(t, e, "A-03 撤回票据失效")
	anon := e.newClient()
	anon.t = t
	versionPath := "/api/works/" + fx.workID + "/versions/" + fx.versionID

	// 1) 撤回前：预览票可打开、下载票可取字节（先证明本票原本有效）。
	status, previewOut, _ := anon.json(http.MethodPost, versionPath+"/preview-ticket", map[string]any{}, nil)
	if status != http.StatusOK {
		t.Fatalf("撤回前匿名预览票签发失败: %d %+v", status, previewOut)
	}
	previewURL, _ := previewOut["url"].(string)
	if code, _, body := fetchURL(t, previewURL); code != http.StatusOK {
		t.Fatalf("撤回前预览票应可打开，实际 %d %s", code, truncateStr(string(body), 200))
	}
	status, dlOut, _ := anon.json(http.MethodPost, versionPath+"/download-ticket", map[string]any{}, nil)
	if status != http.StatusOK {
		t.Fatalf("撤回前匿名下载票签发失败: %d %+v", status, dlOut)
	}
	downloadURL, _ := dlOut["url"].(string)
	if status, _, data := anon.do(http.MethodGet, downloadURL, nil, "", nil); status != http.StatusOK || len(data) == 0 {
		t.Fatalf("撤回前下载票应可取字节，实际 %d len=%d", status, len(data))
	}

	// 2) 撤回版本：旧 URL 立即失效（不得再出预览/字节），新签也失败。
	fx.owner.mustStatus(http.StatusOK, http.MethodPost, versionPath+"/withdraw",
		map[string]any{"reason": "A-03 撤回后票据失效"})
	if code, _, body := fetchURL(t, previewURL); code != http.StatusNotFound {
		t.Fatalf("撤回后旧预览票期望 404，实际 %d %s", code, truncateStr(string(body), 200))
	}
	if status, _, data := anon.do(http.MethodGet, downloadURL, nil, "", nil); status != http.StatusNotFound {
		t.Fatalf("撤回后旧下载票期望 404，实际 %d %s", status, truncateStr(string(data), 200))
	}
	// 新签：版本已撤回，不可再签发（404 version_not_found；不泄露内部状态）。
	status, body, _ := anon.json(http.MethodPost, versionPath+"/preview-ticket", map[string]any{}, nil)
	if status != http.StatusNotFound {
		t.Fatalf("撤回后新预览票签发期望 404，实际 %d %+v", status, body)
	}
	status, body, _ = anon.json(http.MethodPost, versionPath+"/download-ticket", map[string]any{}, nil)
	if status != http.StatusNotFound {
		t.Fatalf("撤回后新下载票签发期望 404，实际 %d %+v", status, body)
	}
}
