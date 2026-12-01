package api

import (
	"net/http"

	"yaji/internal/httpx"
	"yaji/internal/legaldoc"
)

// handleListLicenses 是 GET /api/licenses 的入口（P1-32）：返回内置 SPDX/CC
// 协议清单（id/name/url/hasText），离线数据，不含协议全文。
// 路由注册由 task-14 platform 在 server.routes() 完成。
func (s *Server) handleListLicenses(w http.ResponseWriter, r *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"licenses": legaldoc.Licenses(),
	})
}
