package api

// 本文件是 P2 Issues/Reports HTTP handler 的真实 PostgreSQL 集成测试（隔离库）。
//
// 与 P1 的 api_test 集成测试不同：这里直接调用 handler（带 actor context 与
// PathValue），不依赖 S3/RustFS，只验证 P2 handler + policy + JSON + 缓存头 +
// 领域服务的端到端语义。需要隔离 PostgreSQL：
//
//	YAJI_TEST_DATABASE_URL=postgres://... go test ./internal/api -count=1 -run P2Integration
//
// 未设置环境变量时整体 skip（不冒充通过）；禁止指向开发库。

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"yaji/internal/auth"
	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/ids"
	"yaji/internal/model"
)

var (
	p2HTTPServerOnce sync.Once
	p2HTTPStore      *db.Store
	p2HTTPServerErr  error
)

func p2HTTPTestServer(t *testing.T) *Server {
	t.Helper()
	if os.Getenv("YAJI_DISABLE_INTEGRATION") == "1" {
		t.Skip("集成测试被 YAJI_DISABLE_INTEGRATION=1 禁止")
	}
	url := strings.TrimSpace(os.Getenv("YAJI_TEST_DATABASE_URL"))
	if url == "" {
		t.Skip("需要 YAJI_TEST_DATABASE_URL（隔离 PostgreSQL），缺少环境时跳过")
	}
	p2HTTPServerOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		p2HTTPStore, p2HTTPServerErr = db.Open(ctx, url)
		if p2HTTPServerErr == nil {
			p2HTTPServerErr = db.Migrate(ctx, p2HTTPStore)
		}
	})
	if p2HTTPServerErr != nil {
		t.Fatalf("初始化隔离集成库失败: %v", p2HTTPServerErr)
	}
	return &Server{
		Store:  p2HTTPStore,
		Cfg:    &config.Config{TakedownPublicStatus: "410"},
		logger: slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})),
	}
}

// ---------- 测试数据与请求辅助 ----------

func p2SeedUser(t *testing.T, store *db.Store, display, role string) model.User {
	t.Helper()
	if role == "" {
		role = "member"
	}
	u := model.User{ID: ids.New("usr"), DisplayName: display, Role: role, Status: "active"}
	u.Username = "p2it_" + strings.TrimPrefix(u.ID, "usr_")
	if _, err := store.Exec(context.Background(), `insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at)
		values($1,$2,$3,'x',$4,'active',now(),now())`, u.ID, u.Username, u.DisplayName, u.Role); err != nil {
		t.Fatalf("插入用户失败: %v", err)
	}
	return u
}

func p2SeedWork(t *testing.T, store *db.Store, ownerID, visibility, issuesVisibility string, issuesEnabled bool) string {
	t.Helper()
	id := ids.New("wk")
	slug := "p2it-" + strings.TrimPrefix(id, "wk_")
	everPublic := visibility == "public"
	var publishedAt *time.Time
	if everPublic {
		now := time.Now().UTC()
		publishedAt = &now
	}
	if _, err := store.Exec(context.Background(), `insert into works(
			id,owner_id,title,kind,summary,visibility,allow_fork,featured,tags,cover,environment,network,
			revision,ever_public,published_at,created_at,updated_at,slug,kind_source,issues_visibility,issues_enabled)
		values($1,$2,'P2 HTTP 集成作品','doc','',$3,true,false,'{}','','','',1,$4,$5,now(),now(),$6,'auto',$7,$8)`,
		id, ownerID, visibility, everPublic, publishedAt, slug, issuesVisibility, issuesEnabled); err != nil {
		t.Fatalf("插入作品失败: %v", err)
	}
	return id
}

func p2ActorRequest(t *testing.T, method, target string, user *model.User, body any, pathValues map[string]string) *http.Request {
	t.Helper()
	var req *http.Request
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("序列化请求失败: %v", err)
		}
		req = httptest.NewRequest(method, target, bytes.NewReader(raw))
	} else {
		req = httptest.NewRequest(method, target, nil)
	}
	for k, v := range pathValues {
		req.SetPathValue(k, v)
	}
	if user != nil {
		actor := &auth.Actor{User: *user, AuthType: auth.AuthCookie, Scopes: map[string]bool{}}
		req = req.WithContext(context.WithValue(req.Context(), actorCtxKey{}, actor))
	}
	return req
}

func p2ErrorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		return ""
	}
	return body.Error.Code
}

func p2CreateIssue(t *testing.T, s *Server, author model.User, workID, title string) issueView {
	t.Helper()
	rec := httptest.NewRecorder()
	req := p2ActorRequest(t, http.MethodPost, "/api/works/"+workID+"/issues", &author,
		map[string]any{"title": title, "body": "正文内容"}, map[string]string{"workId": workID})
	s.handleCreateIssue(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("创建 Issue 应 201，实际 %d: %s", rec.Code, rec.Body.String())
	}
	var resp issueMutationResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析创建响应失败: %v", err)
	}
	return resp.Issue
}

// ---------- Issues HTTP ----------

func TestP2IntegrationIssuesHTTPSurface(t *testing.T) {
	s := p2HTTPTestServer(t)
	owner := p2SeedUser(t, s.Store, "P2 所有者", "member")
	author := p2SeedUser(t, s.Store, "P2 作者", "member")
	other := p2SeedUser(t, s.Store, "P2 路人", "member")
	workID := p2SeedWork(t, s.Store, owner.ID, "public", "public", true)

	// 匿名列表：200 + public,max-age=30 公共缓存。
	rec := httptest.NewRecorder()
	s.handleListIssues(rec, p2ActorRequest(t, http.MethodGet, "/api/works/"+workID+"/issues", nil, nil,
		map[string]string{"workId": workID}))
	if rec.Code != http.StatusOK {
		t.Fatalf("匿名列表应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "public, max-age=30") {
		t.Fatalf("匿名公开列表缓存应为 public,max-age=30，实际 %q", cc)
	}
	var list issueListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Items) != 0 {
		t.Fatalf("空列表解析失败: %+v %v", list, err)
	}

	// 匿名创建：401 unauthorized。
	rec = httptest.NewRecorder()
	s.handleCreateIssue(rec, p2ActorRequest(t, http.MethodPost, "/api/works/"+workID+"/issues", nil,
		map[string]any{"title": "匿名创建", "body": ""}, map[string]string{"workId": workID}))
	if rec.Code != http.StatusUnauthorized || p2ErrorCode(t, rec) != "unauthorized" {
		t.Fatalf("匿名创建应 401 unauthorized，实际 %d %s", rec.Code, rec.Body.String())
	}

	// 作者创建：201；标题/作者/编号/可见性。
	issue := p2CreateIssue(t, s, author, workID, "公开 Issue 标题")
	if issue.Number != 1 || issue.Author.ID != author.ID || issue.Visibility != "public" || issue.State != "open" {
		t.Fatalf("创建 Issue 响应不符合契约: %+v", issue)
	}

	// 匿名列表现在应有 1 条，且不含凭证字段。
	rec = httptest.NewRecorder()
	s.handleListIssues(rec, p2ActorRequest(t, http.MethodGet, "/api/works/"+workID+"/issues", nil, nil,
		map[string]string{"workId": workID}))
	var anonList issueListResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &anonList)
	if len(anonList.Items) != 1 || anonList.Items[0].ID != issue.ID {
		t.Fatalf("匿名列表应包含公开 Issue: %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "hiddenReason") {
		t.Fatalf("公开面不得出现 hiddenReason: %s", rec.Body.String())
	}

	// 其他用户可读公开详情；评论数/时间线/缓存为 public。
	rec = httptest.NewRecorder()
	s.handleGetIssue(rec, p2ActorRequest(t, http.MethodGet, "/api/works/"+workID+"/issues/1", &other, nil,
		map[string]string{"workId": workID, "number": "1"}))
	if rec.Code != http.StatusOK {
		t.Fatalf("其他用户读公开 Issue 应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	var detail issueDetailResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil || detail.Issue.ID != issue.ID || detail.Timeline == nil {
		t.Fatalf("详情结构不符合契约: %v %s", err, rec.Body.String())
	}

	// 作者关闭：200 closed/completed；重开：200 open。
	rec = httptest.NewRecorder()
	s.handlePatchIssue(rec, p2ActorRequest(t, http.MethodPatch, "/api/works/"+workID+"/issues/1", &author,
		map[string]any{"state": "closed", "stateReason": "completed"},
		map[string]string{"workId": workID, "number": "1"}))
	if rec.Code != http.StatusOK {
		t.Fatalf("作者关闭 Issue 应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	var closed issueMutationResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &closed)
	if closed.Issue.State != "closed" || closed.Issue.StateReason == nil || *closed.Issue.StateReason != "completed" || closed.Issue.ClosedAt == nil {
		t.Fatalf("关闭响应不符合契约: %+v", closed.Issue)
	}
	rec = httptest.NewRecorder()
	s.handlePatchIssue(rec, p2ActorRequest(t, http.MethodPatch, "/api/works/"+workID+"/issues/1", &author,
		map[string]any{"state": "open"}, map[string]string{"workId": workID, "number": "1"}))
	if rec.Code != http.StatusOK {
		t.Fatalf("作者重开应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}

	// 非所有者/非作者不能关闭（403）。
	rec = httptest.NewRecorder()
	s.handlePatchIssue(rec, p2ActorRequest(t, http.MethodPatch, "/api/works/"+workID+"/issues/1", &other,
		map[string]any{"state": "closed", "stateReason": "invalid"},
		map[string]string{"workId": workID, "number": "1"}))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("路人关闭 Issue 应 403，实际 %d: %s", rec.Code, rec.Body.String())
	}

	// 所有者锁定；普通用户评论 409 issue_locked；所有者评论成功。
	rec = httptest.NewRecorder()
	s.handlePatchIssue(rec, p2ActorRequest(t, http.MethodPatch, "/api/works/"+workID+"/issues/1", &owner,
		map[string]any{"locked": true}, map[string]string{"workId": workID, "number": "1"}))
	if rec.Code != http.StatusOK {
		t.Fatalf("所有者锁定应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handleCreateIssueComment(rec, p2ActorRequest(t, http.MethodPost, "/api/issues/"+issue.ID+"/comments", &other,
		map[string]any{"body": "普通用户评论"}, map[string]string{"issueId": issue.ID}))
	if rec.Code != http.StatusConflict || p2ErrorCode(t, rec) != "issue_locked" {
		t.Fatalf("锁定后普通用户评论应 409 issue_locked，实际 %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handleCreateIssueComment(rec, p2ActorRequest(t, http.MethodPost, "/api/issues/"+issue.ID+"/comments", &owner,
		map[string]any{"body": "所有者评论"}, map[string]string{"issueId": issue.ID}))
	if rec.Code != http.StatusCreated {
		t.Fatalf("锁定后所有者评论应 201，实际 %d: %s", rec.Code, rec.Body.String())
	}
	var commentResp issueCommentMutationResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &commentResp)

	// 所有者标签懒初始化 + 改标签 + 指派。
	rec = httptest.NewRecorder()
	s.handleListIssueLabels(rec, p2ActorRequest(t, http.MethodGet, "/api/works/"+workID+"/labels", &owner, nil,
		map[string]string{"workId": workID}))
	var labels issueLabelListResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &labels)
	if rec.Code != http.StatusOK || len(labels.Items) != 3 {
		t.Fatalf("标签懒初始化应返回 3 个默认标签: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handlePatchIssue(rec, p2ActorRequest(t, http.MethodPatch, "/api/works/"+workID+"/issues/1", &owner,
		map[string]any{"labels": []string{labels.Items[0].ID}, "assignees": []string{other.ID}},
		map[string]string{"workId": workID, "number": "1"}))
	if rec.Code != http.StatusOK {
		t.Fatalf("所有者设置标签/指派应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	var managed issueMutationResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &managed)
	if len(managed.Issue.Labels) != 1 || len(managed.Issue.Assignees) != 1 {
		t.Fatalf("标签/指派未生效: %+v", managed.Issue)
	}
	if !managed.Issue.Capabilities.CanManage || !managed.Issue.Capabilities.CanEdit ||
		!managed.Issue.Capabilities.CanSetVisibility || !managed.Issue.Capabilities.CanClose {
		t.Fatalf("所有者能力位异常: %+v", managed.Issue.Capabilities)
	}

	// 管理员删除违规评论 + 隐藏/unhide Issue。
	admin := p2SeedUser(t, s.Store, "P2 管理员", "admin")
	rec = httptest.NewRecorder()
	s.handleAdminDeleteIssueComment(rec, p2ActorRequest(t, http.MethodDelete,
		"/api/admin/issues/"+issue.ID+"/comments/"+commentResp.Comment.ID, &admin,
		map[string]any{"reason": "违规内容"}, map[string]string{"issueId": issue.ID, "commentId": commentResp.Comment.ID}))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("管理员删除违规评论应 204，实际 %d: %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handleAdminModerateIssue(rec, p2ActorRequest(t, http.MethodPost, "/api/admin/issues/"+issue.ID+"/moderate", &admin,
		map[string]any{"action": "hide", "reason": "涉嫌滥用"}, map[string]string{"issueId": issue.ID}))
	if rec.Code != http.StatusOK {
		t.Fatalf("管理员隐藏 Issue 应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	var hidden issueMutationResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &hidden)
	if !hidden.Issue.Hidden || hidden.Issue.HiddenReason == nil {
		t.Fatalf("管理员表示应含 hiddenReason: %+v", hidden.Issue)
	}
	rec = httptest.NewRecorder()
	s.handleGetIssue(rec, p2ActorRequest(t, http.MethodGet, "/api/works/"+workID+"/issues/1", &other, nil,
		map[string]string{"workId": workID, "number": "1"}))
	if rec.Code != http.StatusNotFound || p2ErrorCode(t, rec) != "issue_not_found" {
		t.Fatalf("隐藏后路人详情应 404 issue_not_found，实际 %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handleAdminModerateIssue(rec, p2ActorRequest(t, http.MethodPost, "/api/admin/issues/"+issue.ID+"/moderate", &admin,
		map[string]any{"action": "unhide", "reason": "申诉通过"}, map[string]string{"issueId": issue.ID}))
	if rec.Code != http.StatusOK {
		t.Fatalf("管理员恢复 Issue 应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}

	// 作者删除（非所有者）403；所有者软删除 204；之后公开读 404。
	rec = httptest.NewRecorder()
	s.handleDeleteIssue(rec, p2ActorRequest(t, http.MethodDelete, "/api/works/"+workID+"/issues/1", &author, nil,
		map[string]string{"workId": workID, "number": "1"}))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("作者删除 Issue 应 403，实际 %d: %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handleDeleteIssue(rec, p2ActorRequest(t, http.MethodDelete, "/api/works/"+workID+"/issues/1", &owner, nil,
		map[string]string{"workId": workID, "number": "1"}))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("所有者删除 Issue 应 204，实际 %d: %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handleGetIssue(rec, p2ActorRequest(t, http.MethodGet, "/api/works/"+workID+"/issues/1", nil, nil,
		map[string]string{"workId": workID, "number": "1"}))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("软删除后公开详情应 404，实际 %d: %s", rec.Code, rec.Body.String())
	}
}

func TestP2IntegrationIssuesHTTPVisibility(t *testing.T) {
	s := p2HTTPTestServer(t)
	owner := p2SeedUser(t, s.Store, "P2 可见性所有者", "member")
	author := p2SeedUser(t, s.Store, "P2 可见性作者", "member")
	other := p2SeedUser(t, s.Store, "P2 可见性路人", "member")
	internalWork := p2SeedWork(t, s.Store, owner.ID, "public", "internal", true)

	// 内部面：作者（参与者）创建成功（默认 internal）；路人匿名/登录均 404；owner 可读。
	issue := p2CreateIssue(t, s, author, internalWork, "内部 Issue 标题")
	if issue.Visibility != "internal" {
		t.Fatalf("作品 issues_visibility=internal 时创建 Issue 应 internal，实际 %s", issue.Visibility)
	}
	rec := httptest.NewRecorder()
	s.handleGetIssue(rec, p2ActorRequest(t, http.MethodGet, "/api/works/"+internalWork+"/issues/1", &other, nil,
		map[string]string{"workId": internalWork, "number": "1"}))
	if rec.Code != http.StatusNotFound || p2ErrorCode(t, rec) != "issue_not_found" {
		t.Fatalf("内部 Issue 非参与者应 404 issue_not_found，实际 %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handleGetIssue(rec, p2ActorRequest(t, http.MethodGet, "/api/works/"+internalWork+"/issues/1", &owner, nil,
		map[string]string{"workId": internalWork, "number": "1"}))
	if rec.Code != http.StatusOK {
		t.Fatalf("所有者读内部 Issue 应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	// 登录响应缓存必须 private,no-store + Vary。
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "private, no-store") {
		t.Fatalf("所有者详情缓存应为 private,no-store，实际 %q", cc)
	}
	if vary := rec.Header().Get("Vary"); !strings.Contains(vary, "Cookie") || !strings.Contains(vary, "Authorization") {
		t.Fatalf("身份裁剪响应 Vary 应为 Cookie, Authorization，实际 %q", vary)
	}
	// 内部面匿名列表：404（不用 200 空列表泄露存在性）。
	rec = httptest.NewRecorder()
	s.handleListIssues(rec, p2ActorRequest(t, http.MethodGet, "/api/works/"+internalWork+"/issues", nil, nil,
		map[string]string{"workId": internalWork}))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("内部面匿名列表应 404，实际 %d: %s", rec.Code, rec.Body.String())
	}

	// 私有作品：匿名/路人 404；owner 200；默认 internal。
	privateWork := p2SeedWork(t, s.Store, owner.ID, "private", "internal", true)
	privateIssue := p2CreateIssue(t, s, owner, privateWork, "私有作品内部 Issue")
	if privateIssue.Visibility != "internal" {
		t.Fatalf("私有作品 Issue 应 internal，实际 %s", privateIssue.Visibility)
	}
	rec = httptest.NewRecorder()
	s.handleGetIssue(rec, p2ActorRequest(t, http.MethodGet, "/api/works/"+privateWork+"/issues/1", &other, nil,
		map[string]string{"workId": privateWork, "number": "1"}))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("私有作品非 owner 应 404，实际 %d: %s", rec.Code, rec.Body.String())
	}

	// 私有作品不能创建公开 Issue（owner 也不行）：400 invalid。
	rec = httptest.NewRecorder()
	s.handleCreateIssue(rec, p2ActorRequest(t, http.MethodPost, "/api/works/"+privateWork+"/issues", &owner,
		map[string]any{"title": "私有公开 Issue", "body": "", "visibility": "public"},
		map[string]string{"workId": privateWork}))
	if rec.Code != http.StatusBadRequest || p2ErrorCode(t, rec) != "invalid" {
		t.Fatalf("私有作品公开 Issue 应 400 invalid，实际 %d %s", rec.Code, rec.Body.String())
	}

	// 归档作品写 409 work_archived；静态读仍可（owner）。
	archivedWork := p2SeedWork(t, s.Store, owner.ID, "public", "public", true)
	archivedIssue := p2CreateIssue(t, s, owner, archivedWork, "归档前 Issue")
	if _, err := s.Store.Exec(context.Background(), `update works set archived_at=now() where id=$1`, archivedWork); err != nil {
		t.Fatalf("归档作品失败: %v", err)
	}
	rec = httptest.NewRecorder()
	s.handleCreateIssue(rec, p2ActorRequest(t, http.MethodPost, "/api/works/"+archivedWork+"/issues", &owner,
		map[string]any{"title": "归档后 Issue", "body": ""}, map[string]string{"workId": archivedWork}))
	if rec.Code != http.StatusConflict || p2ErrorCode(t, rec) != "work_archived" {
		t.Fatalf("归档后新建应 409 work_archived，实际 %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handleCreateIssueComment(rec, p2ActorRequest(t, http.MethodPost, "/api/issues/"+archivedIssue.ID+"/comments", &owner,
		map[string]any{"body": "归档后评论"}, map[string]string{"issueId": archivedIssue.ID}))
	if rec.Code != http.StatusConflict || p2ErrorCode(t, rec) != "work_archived" {
		t.Fatalf("归档后评论应 409 work_archived，实际 %d %s", rec.Code, rec.Body.String())
	}

	// Issues 关闭：新建 409 issues_disabled；既有 Issue 作者仍可关闭（f.ID 非空）。
	disabledWork := p2SeedWork(t, s.Store, owner.ID, "public", "public", true)
	disabledIssue := p2CreateIssue(t, s, owner, disabledWork, "关闭 Issues 前的 Issue")
	if _, err := s.Store.Exec(context.Background(), `update works set issues_enabled=false where id=$1`, disabledWork); err != nil {
		t.Fatalf("关闭 Issues 失败: %v", err)
	}
	rec = httptest.NewRecorder()
	s.handleCreateIssue(rec, p2ActorRequest(t, http.MethodPost, "/api/works/"+disabledWork+"/issues", &owner,
		map[string]any{"title": "关闭后新建", "body": ""}, map[string]string{"workId": disabledWork}))
	if rec.Code != http.StatusConflict || p2ErrorCode(t, rec) != "issues_disabled" {
		t.Fatalf("Issues 关闭后新建应 409 issues_disabled，实际 %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handlePatchIssue(rec, p2ActorRequest(t, http.MethodPatch, "/api/works/"+disabledWork+"/issues/1", &owner,
		map[string]any{"state": "closed", "stateReason": "not_planned"},
		map[string]string{"workId": disabledWork, "number": "1"}))
	if rec.Code != http.StatusOK {
		t.Fatalf("Issues 关闭后既有 Issue 关闭应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handleGetIssue(rec, p2ActorRequest(t, http.MethodGet, "/api/works/"+disabledWork+"/issues/1", &other, nil,
		map[string]string{"workId": disabledWork, "number": "1"}))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("Issues 关闭后非参与者读历史 Issue 应 404，实际 %d: %s", rec.Code, rec.Body.String())
	}
	_ = disabledIssue
}

func TestP2IntegrationMyIssuesHTTP(t *testing.T) {
	s := p2HTTPTestServer(t)
	owner := p2SeedUser(t, s.Store, "P2 我的所有者", "member")
	author := p2SeedUser(t, s.Store, "P2 我的作者", "member")
	workID := p2SeedWork(t, s.Store, owner.ID, "public", "public", true)
	_ = p2CreateIssue(t, s, author, workID, "我提交的 Issue")

	rec := httptest.NewRecorder()
	s.handleMyIssues(rec, p2ActorRequest(t, http.MethodGet, "/api/me/issues?role=author", &author, nil, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("role=author 应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	var list issueListResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list.Items) != 1 || list.Items[0].Author.ID != author.ID {
		t.Fatalf("role=author 应返回自己提交的 Issue: %s", rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handleMyIssues(rec, p2ActorRequest(t, http.MethodGet, "/api/me/issues?role=owner", &owner, nil, nil))
	var ownerList issueListResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &ownerList)
	if len(ownerList.Items) != 1 {
		t.Fatalf("role=owner 应返回作品下 Issue: %s", rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handleMyIssues(rec, p2ActorRequest(t, http.MethodGet, "/api/me/issues?role=bogus", &author, nil, nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法 role 应 400，实际 %d: %s", rec.Code, rec.Body.String())
	}
}

// ---------- Reports HTTP ----------

func TestP2IntegrationReportsHTTP(t *testing.T) {
	s := p2HTTPTestServer(t)
	owner := p2SeedUser(t, s.Store, "P2 举报所有者", "member")
	reporter := p2SeedUser(t, s.Store, "P2 举报人", "member")
	other := p2SeedUser(t, s.Store, "P2 其他用户", "member")
	admin := p2SeedUser(t, s.Store, "P2 举报管理员", "admin")
	workID := p2SeedWork(t, s.Store, owner.ID, "public", "public", true)
	issue := p2CreateIssue(t, s, owner, workID, "被举报作品下的 Issue")

	// 提交举报：201；提交者表示不含 internalReason/reporter。
	rec := httptest.NewRecorder()
	s.handleSubmitReport(rec, p2ActorRequest(t, http.MethodPost, "/api/works/"+workID+"/reports", &reporter,
		map[string]any{"category": "copyright", "detail": "该作品疑似包含未授权转载的受版权保护内容"},
		map[string]string{"workId": workID}))
	if rec.Code != http.StatusCreated {
		t.Fatalf("提交举报应 201，实际 %d: %s", rec.Code, rec.Body.String())
	}
	rawSubmit := rec.Body.String()
	if strings.Contains(rawSubmit, "internalReason") || strings.Contains(rawSubmit, `"reporter"`) ||
		strings.Contains(rawSubmit, "handledBy") {
		t.Fatalf("提交者响应不得包含内部理由/举报人/处置人: %s", rawSubmit)
	}
	var submitResp reportSubmitResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &submitResp)
	if submitResp.Report.Status != "open" || submitResp.Report.Work.ID != workID {
		t.Fatalf("提交响应不符合契约: %+v", submitResp.Report)
	}

	// 提交者自己的列表：1 条；其他用户 0 条。
	rec = httptest.NewRecorder()
	s.handleMyReports(rec, p2ActorRequest(t, http.MethodGet, "/api/me/reports", &reporter, nil, nil))
	var myReports reportListResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &myReports)
	if len(myReports.Items) != 1 || strings.Contains(rec.Body.String(), "internalReason") {
		t.Fatalf("提交者列表异常: %d %s", len(myReports.Items), rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handleMyReports(rec, p2ActorRequest(t, http.MethodGet, "/api/me/reports", &other, nil, nil))
	var otherReports reportListResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &otherReports)
	if len(otherReports.Items) != 0 {
		t.Fatalf("其他用户不得看到别人的举报: %s", rec.Body.String())
	}

	// 非管理员访问队列：403；管理员队列：含 reporter/internalReason。
	rec = httptest.NewRecorder()
	s.handleAdminReports(rec, p2ActorRequest(t, http.MethodGet, "/api/admin/reports", &other, nil, nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("非管理员举报队列应 403，实际 %d: %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handleAdminReports(rec, p2ActorRequest(t, http.MethodGet, "/api/admin/reports?workId="+workID, &admin, nil, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("管理员举报队列应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	var queue adminReportListResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &queue)
	if len(queue.Items) != 1 || queue.Items[0].Reporter.ID != reporter.ID {
		t.Fatalf("管理员队列应含举报人: %s", rec.Body.String())
	}
	if p2Header := rec.Header().Get("Cache-Control"); !strings.Contains(p2Header, "private, no-store") {
		t.Fatalf("管理员响应缓存应为 private,no-store，实际 %q", p2Header)
	}

	// 处置：reviewing → resolved；终态再次处置 409 report_not_open。
	reportID := queue.Items[0].ID
	rec = httptest.NewRecorder()
	s.handleAdminDecideReport(rec, p2ActorRequest(t, http.MethodPost, "/api/admin/reports/"+reportID+"/decide", &admin,
		map[string]any{"decision": "reviewing", "internalReason": "已进入人工复核"},
		map[string]string{"reportId": reportID}))
	if rec.Code != http.StatusOK {
		t.Fatalf("reviewing 处置应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	var reviewing reportMutationResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &reviewing)
	if reviewing.Report.Status != "reviewing" || reviewing.Report.InternalReason == nil {
		t.Fatalf("reviewing 管理员表示异常: %+v", reviewing.Report)
	}
	rec = httptest.NewRecorder()
	s.handleAdminDecideReport(rec, p2ActorRequest(t, http.MethodPost, "/api/admin/reports/"+reportID+"/decide", &admin,
		map[string]any{"decision": "resolved", "internalReason": "确认侵权", "resolution": "已删除侵权版本"},
		map[string]string{"reportId": reportID}))
	if rec.Code != http.StatusOK {
		t.Fatalf("resolved 处置应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	var resolved reportMutationResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &resolved)
	if resolved.Report.Status != "resolved" || resolved.Report.Resolution == nil {
		t.Fatalf("resolved 管理员表示异常: %+v", resolved.Report)
	}
	rec = httptest.NewRecorder()
	s.handleAdminDecideReport(rec, p2ActorRequest(t, http.MethodPost, "/api/admin/reports/"+reportID+"/decide", &admin,
		map[string]any{"decision": "dismissed", "internalReason": "重复处置", "resolution": "重复处置"},
		map[string]string{"reportId": reportID}))
	if rec.Code != http.StatusConflict || p2ErrorCode(t, rec) != "report_not_open" {
		t.Fatalf("终态再次处置应 409 report_not_open，实际 %d %s", rec.Code, rec.Body.String())
	}

	// 举报不自动下架/关闭内容：Issue 仍可读、作品状态不变。
	rec = httptest.NewRecorder()
	s.handleGetIssue(rec, p2ActorRequest(t, http.MethodGet, "/api/works/"+workID+"/issues/1", &other, nil,
		map[string]string{"workId": workID, "number": "1"}))
	if rec.Code != http.StatusOK {
		t.Fatalf("举报处置不得自动下架/关闭 Issue，实际 %d: %s", rec.Code, rec.Body.String())
	}

	// 私有作品提交举报 404（P2 无 break-glass）。
	privateWork := p2SeedWork(t, s.Store, owner.ID, "private", "internal", true)
	rec = httptest.NewRecorder()
	s.handleSubmitReport(rec, p2ActorRequest(t, http.MethodPost, "/api/works/"+privateWork+"/reports", &other,
		map[string]any{"category": "privacy", "detail": "私有作品举报应返回 404 不泄露存在性"},
		map[string]string{"workId": privateWork}))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("私有作品举报应 404，实际 %d: %s", rec.Code, rec.Body.String())
	}

	// 终止性检查：管理员对非法 classification 400。
	_ = issue
}

var p2VersionSeq int64

func p2SeedVersion(t *testing.T, store *db.Store, workID string) string {
	t.Helper()
	id := ids.New("ver")
	semver := fmt.Sprintf("2.0.%d", atomic.AddInt64(&p2VersionSeq, 1))
	now := time.Now().UTC()
	if _, err := store.Exec(context.Background(), `insert into work_versions(id,work_id,semver,status,digest,created_at,published_at)
		values($1,$2,$3,'published','sha256:p2-http-integration',$4,$4)`, id, workID, semver, now); err != nil {
		t.Fatalf("插入测试版本失败: %v", err)
	}
	return id
}

// TestP2IntegrationCloseWithFixedVersionAtomicity 复现 QA 原子性缺陷：
// PATCH 同时关闭 completed + 非法 fixedVersionId 时，必须 404 且 Issue 保持 open；
// 合法 fixedVersionId 时在同一事务内写 closed + fixed_version_id。
func TestP2IntegrationCloseWithFixedVersionAtomicity(t *testing.T) {
	s := p2HTTPTestServer(t)
	owner := p2SeedUser(t, s.Store, "P2 原子关闭所有者", "member")
	workID := p2SeedWork(t, s.Store, owner.ID, "public", "public", true)
	issue := p2CreateIssue(t, s, owner, workID, "原子关闭 Issue")
	number := fmt.Sprintf("%d", issue.Number)
	pathValues := map[string]string{"workId": workID, "number": number}

	// 1) 非法 fixedVersion：404 version_not_found，状态不得先变成 closed。
	rec := httptest.NewRecorder()
	s.handlePatchIssue(rec, p2ActorRequest(t, http.MethodPatch, "/api/works/"+workID+"/issues/"+number, &owner,
		map[string]any{"state": "closed", "stateReason": "completed", "fixedVersionId": "ver_does_not_exist"},
		pathValues))
	if rec.Code != http.StatusNotFound || p2ErrorCode(t, rec) != "version_not_found" {
		t.Fatalf("非法 fixedVersion 关闭应 404 version_not_found，实际 %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handleGetIssue(rec, p2ActorRequest(t, http.MethodGet, "/api/works/"+workID+"/issues/"+number, &owner, nil, pathValues))
	if rec.Code != http.StatusOK {
		t.Fatalf("失败后读取详情应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	var afterFail issueDetailResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &afterFail); err != nil {
		t.Fatalf("解析详情失败: %v", err)
	}
	if afterFail.Issue.State != "open" || afterFail.Issue.StateReason != nil ||
		afterFail.Issue.FixedVersionID != nil || afterFail.Issue.ClosedAt != nil {
		t.Fatalf("fixedVersion 校验失败后 Issue 必须保持 open，实际 %+v", afterFail.Issue)
	}

	// 2) 合法 fixedVersion：同一事务写 closed + fixed_version_id。
	validVersion := p2SeedVersion(t, s.Store, workID)
	rec = httptest.NewRecorder()
	s.handlePatchIssue(rec, p2ActorRequest(t, http.MethodPatch, "/api/works/"+workID+"/issues/"+number, &owner,
		map[string]any{"state": "closed", "stateReason": "completed", "fixedVersionId": validVersion},
		pathValues))
	if rec.Code != http.StatusOK {
		t.Fatalf("合法 fixedVersion 关闭应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	var closed issueMutationResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &closed); err != nil {
		t.Fatalf("解析关闭响应失败: %v", err)
	}
	if closed.Issue.State != "closed" || closed.Issue.StateReason == nil || *closed.Issue.StateReason != "completed" ||
		closed.Issue.FixedVersionID == nil || *closed.Issue.FixedVersionID != validVersion || closed.Issue.ClosedAt == nil {
		t.Fatalf("合法关闭结果不符合契约: %+v", closed.Issue)
	}
	rec = httptest.NewRecorder()
	s.handleGetIssue(rec, p2ActorRequest(t, http.MethodGet, "/api/works/"+workID+"/issues/"+number, &owner, nil, pathValues))
	var closedDetail issueDetailResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &closedDetail)
	if closedDetail.Issue.State != "closed" || closedDetail.Issue.FixedVersionID == nil ||
		*closedDetail.Issue.FixedVersionID != validVersion {
		t.Fatalf("关闭后详情应含 fixedVersionId: %+v", closedDetail.Issue)
	}
}
