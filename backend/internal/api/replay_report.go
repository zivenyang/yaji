package api

import (
	"context"
	"net/http"
	"strings"

	"yaji/internal/access"
	"yaji/internal/auth"
	"yaji/internal/httpx"
	"yaji/internal/mcp"
	"yaji/internal/policy"
)

// replayReportGuardHTTP 在管理员举报处置幂等重放前，重新检查举报所属作品的
// 当前可见性。public→private 后不得用旧幂等键返回含 reporter/internalReason 的缓存体。
func (s *Server) replayReportGuardHTTP(ctx context.Context, r *http.Request, reportID string) error {
	if strings.TrimSpace(reportID) == "" {
		return httpx.Err(http.StatusNotFound, "report_not_found", "举报不存在")
	}
	rp, err := s.reportService().GetByID(ctx, reportID)
	if err != nil {
		return httpx.Err(http.StatusNotFound, "report_not_found", "举报不存在")
	}
	d := policy.EvaluateReport(access.FromActor(s.actor(r)), reportPolicyFacts(rp), policy.ActionAdminReport)
	if !d.Allowed {
		return httpx.Err(d.HTTPStatus, d.ErrorCode, d.Message)
	}
	return nil
}

func (s *Server) replayReportGuardMCP(ctx context.Context, r *http.Request, actor *auth.Actor, reportID string) *mcp.ToolError {
	if reportID == "" {
		return nil
	}
	rp, err := s.reportService().GetByID(ctx, reportID)
	if err != nil {
		return toolErr("report_not_found", "举报不存在", errorNextSteps("report_not_found"))
	}
	d := policy.EvaluateReport(access.FromActor(actor), reportPolicyFacts(rp), policy.ActionAdminReport)
	if !d.Allowed {
		return toolErr(d.ErrorCode, d.Message, errorNextSteps(d.ErrorCode))
	}
	return nil
}
