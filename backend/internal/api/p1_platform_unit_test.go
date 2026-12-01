package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"yaji/internal/auth"
	"yaji/internal/config"
	"yaji/internal/model"
)

// 管理员 Registry 健康检查：未登录 401、普通成员 403；管理员路径需要 DB，放到集成测试验证。
func TestAdminRegistryRequiresAdmin(t *testing.T) {
	s := &Server{Cfg: &config.Config{}}
	req := httptest.NewRequest(http.MethodGet, "/api/admin/registry", nil)
	rec := httptest.NewRecorder()
	s.handleAdminRegistry(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("匿名访问 admin registry 期望 401，实际 %d：%s", rec.Code, rec.Body.String())
	}

	member := &auth.Actor{User: model.User{ID: "usr_member", Role: "member", Status: "active"}, AuthType: auth.AuthCookie}
	req = httptest.NewRequest(http.MethodGet, "/api/admin/registry", nil)
	req = req.WithContext(context.WithValue(req.Context(), actorCtxKey{}, member))
	rec = httptest.NewRecorder()
	s.handleAdminRegistry(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("普通成员访问 admin registry 期望 403，实际 %d：%s", rec.Code, rec.Body.String())
	}
}
