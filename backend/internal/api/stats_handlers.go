package api

import (
	"context"
	"net/http"

	"yaji/internal/auth"
	"yaji/internal/httpx"
	"yaji/internal/model"
)

// handleWorkStats 是 GET /api/works/{workId}/stats 的入口（contract §10.2/§10.8）。
//
// 公开聚合只返回累计计数，不返回访客明细；views 仅所有者/管理员可见，
// installs 在作者关闭 showInstallCount 时对普通读者隐藏（null）。
// 统计由 analytics 包在首次事件写入时递增 works.view_count/install_count；
// 本接口不触发任何写操作。
func (s *Server) handleWorkStats(w http.ResponseWriter, r *http.Request) {
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	actor := s.actor(r)
	if !s.requireReadableWork(w, r, actor, work) {
		return
	}
	counts, err := s.workStatsCounts(r.Context(), work.ID)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取作品统计失败"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, buildWorkStats(work, workStatsPrivileged(actor, work), counts))
}

// workStatsCounts 是关系表计数（点赞/收藏/Fork 天然去重，无需事件去重表）。
type workStatsCounts struct {
	Likes     int64
	Bookmarks int64
	Forks     int64
}

// workStatsCounts 查询作品级点赞、收藏与 Fork 计数；bookmarks 为作品级（P1 起无 version_id）。
func (s *Server) workStatsCounts(ctx context.Context, workID string) (workStatsCounts, error) {
	var counts workStatsCounts
	err := s.Store.QueryRow(ctx, `
		select
			(select count(*) from likes where work_id = $1),
			(select count(*) from bookmarks where work_id = $1),
			(select count(*) from works where forked_from_work_id = $1)`, workID).
		Scan(&counts.Likes, &counts.Bookmarks, &counts.Forks)
	if err != nil {
		return workStatsCounts{}, err
	}
	return counts, nil
}

// workStatsPrivileged 判断查看者是否可看 views 与关闭公开的 installs。
func workStatsPrivileged(actor *auth.Actor, work *model.Work) bool {
	if actor == nil || work == nil {
		return false
	}
	return actor.IsAdmin() || actor.User.ID == work.OwnerID
}

// workStatsResponse 对齐 api-contract §10.2 的公开聚合形状。
type workStatsResponse struct {
	Likes               int64  `json:"likes"`
	Bookmarks           int64  `json:"bookmarks"`
	Forks               int64  `json:"forks"`
	Installs            *int64 `json:"installs"`
	Views               *int64 `json:"views"`
	InstallCountVisible bool   `json:"installCountVisible"`
}

// buildWorkStats 组装统计响应：
//   - likes/bookmarks/forks 公开；
//   - installs 在作者开启公开安装量或查看者为所有者/管理员时返回，否则 null；
//   - views 仅所有者/管理员返回，否则 null；
//   - installCountVisible 表示当前查看者是否可见安装量。
func buildWorkStats(work *model.Work, privileged bool, counts workStatsCounts) workStatsResponse {
	resp := workStatsResponse{
		Likes:               counts.Likes,
		Bookmarks:           counts.Bookmarks,
		Forks:               counts.Forks,
		InstallCountVisible: work.ShowInstallCount || privileged,
	}
	if resp.InstallCountVisible {
		installs := work.InstallCount
		resp.Installs = &installs
	}
	if privileged {
		views := work.ViewCount
		resp.Views = &views
	}
	return resp
}
