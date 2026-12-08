package api

import (
	"context"
	"net/http"

	"yaji/internal/auth"
	"yaji/internal/httpx"
	"yaji/internal/model"
	"yaji/internal/policy"
)

// handleWorkStats 是 GET /api/works/{workId}/stats 的入口（contract §10.2/§10.8）。
//
// 公开聚合只返回累计计数，不返回访客明细；views 为公开聚合，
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
	privileged := workStatsPrivileged(actor, work)
	commentPrivileged := actor != nil && actor.User.ID == work.OwnerID
	viewerID := ""
	if actor != nil {
		viewerID = actor.User.ID
	}
	counts, err := s.workStatsCounts(r.Context(), work, privileged, commentPrivileged, viewerID)
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "读取作品统计失败"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, buildWorkStats(work, privileged, counts))
}

// workStatsCounts 是关系表计数（点赞/收藏/Fork 天然去重，无需事件去重表）。
type workStatsCounts struct {
	Likes     int64
	Bookmarks int64
	Forks     int64
	Comments  int64
}

// workStatsCounts 查询作品级点赞、收藏与 Fork 计数；bookmarks 为作品级（P1 起无 version_id）。
func (s *Server) workStatsCounts(ctx context.Context, work *model.Work, privileged, commentPrivileged bool, viewerID string) (workStatsCounts, error) {
	var counts workStatsCounts
	// 讨论计数按 Issue 可见性裁剪：owner 全部；参与者可计内部讨论；
	// 其他登录/匿名用户只计 effective public；admin 非参与者不能探测内部讨论。
	_, publicIssues := commentCountScope(false, policy.IssuesPublicSurface(work.Visibility, work.IssuesEnabled, work.IssuesVisibility))
	err := s.Store.QueryRow(ctx, `
		select
			(select count(*) from likes where work_id = $1),
			(select count(*) from bookmarks where work_id = $1),
			(select count(*) from works where forked_from_work_id = $1),
			(select count(*)
			   from issue_comments c
			   join issues i on i.id = c.issue_id
			  where i.work_id = $1
			    and i.deleted_at is null
			    and i.hidden_at is null
			    and c.deleted_at is null
			    and (
			      $2::boolean
			      or ($3::boolean and i.visibility = 'public')
			      or ($4::text <> '' and (
			        i.author_id = $4
			        or exists (select 1 from issue_assignees a where a.issue_id = i.id and a.user_id = $4)
			        or exists (select 1 from issue_comments pc where pc.issue_id = i.id and pc.author_id = $4 and pc.deleted_at is null)
			      ))
			    ))`,
		work.ID, commentPrivileged, publicIssues, viewerID).
		Scan(&counts.Likes, &counts.Bookmarks, &counts.Forks, &counts.Comments)
	if err != nil {
		return workStatsCounts{}, err
	}
	return counts, nil
}

// commentCountScope 把讨论计数裁剪成两个 SQL 布尔条件：
// includeInternal=true 计所有可见 Issue；否则只在 publicIssues=true 时计 public Issue。
func commentCountScope(privileged, workIssuesPublic bool) (includeInternal, publicIssues bool) {
	if privileged {
		return true, false
	}
	return false, workIssuesPublic
}

// workStatsPrivileged 判断查看者是否可看关闭公开的 installs。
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
	Comments            int64  `json:"comments"`
	Installs            *int64 `json:"installs"`
	Views               *int64 `json:"views"`
	InstallCountVisible bool   `json:"installCountVisible"`
}

// buildWorkStats 组装统计响应：
//   - likes/bookmarks/forks 公开；
//   - installs 在作者开启公开安装量或查看者为所有者/管理员时返回，否则 null；
//   - views 为公开聚合；installs 受 showInstallCount 控制；
//   - installCountVisible 表示当前查看者是否可见安装量。
func buildWorkStats(work *model.Work, privileged bool, counts workStatsCounts) workStatsResponse {
	views := work.ViewCount
	resp := workStatsResponse{
		Likes:               counts.Likes,
		Bookmarks:           counts.Bookmarks,
		Forks:               counts.Forks,
		Comments:            counts.Comments,
		Views:               &views,
		InstallCountVisible: work.ShowInstallCount || privileged,
	}
	if resp.InstallCountVisible {
		installs := work.InstallCount
		resp.Installs = &installs
	}
	return resp
}
