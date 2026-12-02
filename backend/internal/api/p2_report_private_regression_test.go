package api

// P2 独立评审 P2-2 回归：private 作品举报不能因 admin 同时是 owner 而进入治理队列/被处置。
import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestP2PrivateReportAdminOwnerBoundary(t *testing.T) {
	s := p2HTTPTestServer(t)
	adminOwner := p2SeedUser(t, s.Store, "私有作品管理员所有者", "admin")
	reporter := p2SeedUser(t, s.Store, "私有作品举报者", "member")
	workID := p2SeedWork(t, s.Store, adminOwner.ID, "public", "public", true)

	rec := httptest.NewRecorder()
	s.handleSubmitReport(rec, p2ActorRequest(t, http.MethodPost, "/api/works/"+workID+"/reports", &reporter,
		map[string]any{"category": "other", "detail": "这是用于私密举报边界回归的说明"}, map[string]string{"workId": workID}))
	if rec.Code != http.StatusCreated {
		t.Fatalf("公开作品举报应 201，实际 %d %s", rec.Code, rec.Body.String())
	}
	var submitted reportSubmitResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &submitted); err != nil {
		t.Fatalf("解析举报失败: %v", err)
	}
	if _, err := s.Store.Exec(t.Context(), `update works set visibility='private', issues_visibility='internal' where id=$1`, workID); err != nil {
		t.Fatalf("转私失败: %v", err)
	}

	rec = httptest.NewRecorder()
	s.handleAdminReports(rec, p2ActorRequest(t, http.MethodGet, "/api/admin/reports?workId="+workID, &adminOwner, nil, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("管理员队列应 200，实际 %d %s", rec.Code, rec.Body.String())
	}
	var page adminReportListResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &page)
	if len(page.Items) != 0 {
		t.Fatalf("private 作品举报不应进入管理员队列: %s", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	s.handleAdminDecideReport(rec, p2ActorRequest(t, http.MethodPost, "/api/admin/reports/"+submitted.Report.ID+"/decide", &adminOwner,
		map[string]any{"decision": "dismissed", "internalReason": "不应允许", "resolution": "不应允许"},
		map[string]string{"reportId": submitted.Report.ID}))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("admin-owner 处置 private 举报应 404，实际 %d %s", rec.Code, rec.Body.String())
	}
}

func TestP2AdminReportReplayRechecksPrivateVisibility(t *testing.T) {
	s := p2HTTPTestServer(t)
	owner := p2SeedUser(t, s.Store, "举报重放所有者", "member")
	admin := p2SeedUser(t, s.Store, "举报重放管理员", "admin")
	reporter := p2SeedUser(t, s.Store, "举报重放提交者", "member")
	workID := p2SeedWork(t, s.Store, owner.ID, "public", "public", true)
	rec := httptest.NewRecorder()
	s.handleSubmitReport(rec, p2ActorRequest(t, http.MethodPost, "/api/works/"+workID+"/reports", &reporter,
		map[string]any{"category": "other", "detail": "这是用于管理员重放可见性回归的说明"}, map[string]string{"workId": workID}))
	if rec.Code != http.StatusCreated {
		t.Fatalf("举报提交失败: %d %s", rec.Code, rec.Body.String())
	}
	var submitted reportSubmitResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &submitted); err != nil {
		t.Fatalf("解析举报失败: %v", err)
	}
	rec = httptest.NewRecorder()
	s.handleAdminDecideReport(rec, p2ActorRequest(t, http.MethodPost, "/api/admin/reports/"+submitted.Report.ID+"/decide", &admin,
		map[string]any{"decision": "reviewing", "internalReason": "首次处置"}, map[string]string{"reportId": submitted.Report.ID}))
	if rec.Code != http.StatusOK {
		t.Fatalf("首次处置失败: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := s.Store.Exec(t.Context(), `update works set visibility='private', issues_visibility='internal' where id=$1`, workID); err != nil {
		t.Fatalf("转私失败: %v", err)
	}
	req := p2ActorRequest(t, http.MethodPost, "/api/admin/reports/"+submitted.Report.ID+"/decide", &admin,
		map[string]any{"decision": "reviewing", "internalReason": "首次处置"}, map[string]string{"reportId": submitted.Report.ID})
	if err := s.replayReportGuardHTTP(req.Context(), req, submitted.Report.ID); err == nil {
		t.Fatal("private 举报的管理员重放仍被允许")
	}
}
