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
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/model"
	"yaji/internal/reports"
	worktopics "yaji/internal/topics"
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
	if _, err := store.Exec(context.Background(), `insert into users(id,username,display_name,issuer,subject,role,status,created_at,updated_at)
		values($1,$2,$3,'https://test.invalid',gen_random_uuid(),$4,'active',now(),now())`, u.ID, u.Username, u.DisplayName, u.Role); err != nil {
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

func p2RequestWithActor(t *testing.T, method, target string, actor *auth.Actor, body any, pathValues map[string]string) *http.Request {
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
	if actor != nil {
		req = req.WithContext(context.WithValue(req.Context(), actorCtxKey{}, actor))
	}
	return req
}

// p2CookieActor 模拟 Web 会话（Cookie 隐含全部非 admin scope）。
func p2CookieActor(user model.User) *auth.Actor {
	return &auth.Actor{User: user, AuthType: auth.AuthCookie, Scopes: map[string]bool{}}
}

// p2BearerActor 模拟 OAuth Bearer 令牌（只带显式 scopes，用于 scope 授权测试）。
func p2BearerActor(user model.User, scopes ...string) *auth.Actor {
	set := map[string]bool{}
	for _, s := range scopes {
		set[s] = true
	}
	return &auth.Actor{User: user, AuthType: auth.AuthBearer, Scopes: set}
}

func p2ActorRequest(t *testing.T, method, target string, user *model.User, body any, pathValues map[string]string) *http.Request {
	t.Helper()
	var actor *auth.Actor
	if user != nil {
		actor = p2CookieActor(*user)
	}
	return p2RequestWithActor(t, method, target, actor, body, pathValues)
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

// TestP2IntegrationIssueManageScope 验证所有者 Issue 管理 HTTP 入口强制 yaji:publish：
// 只带 feedback 的 Bearer 所有者不能 PATCH locked/DELETE/labels；作者本人编辑自己
// 的 Issue 仍只需 feedback；所有者关闭他人 Issue 需要 publish。
func TestP2IntegrationIssueManageScope(t *testing.T) {
	s := p2HTTPTestServer(t)
	owner := p2SeedUser(t, s.Store, "P2 scope 所有者", "member")
	author := p2SeedUser(t, s.Store, "P2 scope 作者", "member")
	workID := p2SeedWork(t, s.Store, owner.ID, "public", "public", true)
	issue := p2CreateIssue(t, s, author, workID, "scope 测试 Issue")
	number := fmt.Sprintf("%d", issue.Number)
	pathValues := map[string]string{"workId": workID, "number": number}
	issuePath := "/api/works/" + workID + "/issues/" + number

	feedbackOnly := p2BearerActor(owner, auth.ScopeRead, auth.ScopeFeedback)
	withPublish := p2BearerActor(owner, auth.ScopeRead, auth.ScopeFeedback, auth.ScopePublish)

	// 1) owner 仅 feedback scope PATCH locked → 403 insufficient_scope。
	rec := httptest.NewRecorder()
	s.handlePatchIssue(rec, p2RequestWithActor(t, http.MethodPatch, issuePath, feedbackOnly,
		map[string]any{"locked": true}, pathValues))
	if rec.Code != http.StatusForbidden || p2ErrorCode(t, rec) != "insufficient_scope" {
		t.Fatalf("feedback-only owner PATCH locked 应 403 insufficient_scope，实际 %d %s", rec.Code, rec.Body.String())
	}
	// 确认未生效。
	rec = httptest.NewRecorder()
	s.handleGetIssue(rec, p2ActorRequest(t, http.MethodGet, issuePath, &owner, nil, pathValues))
	var detail issueDetailResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &detail)
	if detail.Issue.Locked {
		t.Fatalf("403 后锁定状态不得生效: %s", rec.Body.String())
	}

	// 2) owner publish+feedback PATCH locked → 200。
	rec = httptest.NewRecorder()
	s.handlePatchIssue(rec, p2RequestWithActor(t, http.MethodPatch, issuePath, withPublish,
		map[string]any{"locked": true}, pathValues))
	if rec.Code != http.StatusOK {
		t.Fatalf("publish+feedback owner PATCH locked 应 200，实际 %d %s", rec.Code, rec.Body.String())
	}

	// 3) 作者本人仅 feedback 编辑自己的 Issue → 200（作者路径不走 publish）。
	rec = httptest.NewRecorder()
	s.handlePatchIssue(rec, p2RequestWithActor(t, http.MethodPatch, issuePath, p2BearerActor(author, auth.ScopeRead, auth.ScopeFeedback),
		map[string]any{"title": "作者自己改的标题"}, pathValues))
	if rec.Code != http.StatusOK {
		t.Fatalf("作者 feedback-only 编辑自己 Issue 应 200，实际 %d %s", rec.Code, rec.Body.String())
	}

	// 4) 所有者关闭他人 Issue：feedback-only → 403；publish → 200。
	otherIssue := p2CreateIssue(t, s, author, workID, "关闭他人 Issue 测试")
	closePath := "/api/works/" + workID + "/issues/" + fmt.Sprintf("%d", otherIssue.Number)
	closeValues := map[string]string{"workId": workID, "number": fmt.Sprintf("%d", otherIssue.Number)}
	rec = httptest.NewRecorder()
	s.handlePatchIssue(rec, p2RequestWithActor(t, http.MethodPatch, closePath, feedbackOnly,
		map[string]any{"state": "closed", "stateReason": "not_planned"}, closeValues))
	if rec.Code != http.StatusForbidden || p2ErrorCode(t, rec) != "insufficient_scope" {
		t.Fatalf("feedback-only owner 关闭他人 Issue 应 403 insufficient_scope，实际 %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handlePatchIssue(rec, p2RequestWithActor(t, http.MethodPatch, closePath, withPublish,
		map[string]any{"state": "closed", "stateReason": "not_planned"}, closeValues))
	if rec.Code != http.StatusOK {
		t.Fatalf("publish owner 关闭他人 Issue 应 200，实际 %d %s", rec.Code, rec.Body.String())
	}

	// 5) DELETE / labels CRUD 同样要求 publish。
	rec = httptest.NewRecorder()
	s.handleDeleteIssue(rec, p2RequestWithActor(t, http.MethodDelete, issuePath, feedbackOnly, nil, pathValues))
	if rec.Code != http.StatusForbidden || p2ErrorCode(t, rec) != "insufficient_scope" {
		t.Fatalf("feedback-only owner DELETE Issue 应 403 insufficient_scope，实际 %d %s", rec.Code, rec.Body.String())
	}
	labelPath := "/api/works/" + workID + "/labels"
	rec = httptest.NewRecorder()
	s.handleCreateIssueLabel(rec, p2RequestWithActor(t, http.MethodPost, labelPath, feedbackOnly,
		map[string]any{"name": "scope-label", "color": "123456", "description": ""}, map[string]string{"workId": workID}))
	if rec.Code != http.StatusForbidden || p2ErrorCode(t, rec) != "insufficient_scope" {
		t.Fatalf("feedback-only owner 新建标签应 403 insufficient_scope，实际 %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handleCreateIssueLabel(rec, p2RequestWithActor(t, http.MethodPost, labelPath, withPublish,
		map[string]any{"name": "scope-label", "color": "123456", "description": ""}, map[string]string{"workId": workID}))
	if rec.Code != http.StatusCreated {
		t.Fatalf("publish owner 新建标签应 201，实际 %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handleDeleteIssue(rec, p2RequestWithActor(t, http.MethodDelete, issuePath, withPublish, nil, pathValues))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("publish owner DELETE Issue 应 204，实际 %d %s", rec.Code, rec.Body.String())
	}
}

// TestP2IntegrationAnonListCursorVisibility 验证匿名列表 nextCursor 只编码实际返回的
// 可见 Issue：被过滤掉的 internal Issue 的 id/updatedAt 不得进入游标；整页被过滤时
// 不返回 nextCursor（fail closed），翻页不重复。
func TestP2IntegrationAnonListCursorVisibility(t *testing.T) {
	s := p2HTTPTestServer(t)
	owner := p2SeedUser(t, s.Store, "P2 游标所有者", "member")
	author := p2SeedUser(t, s.Store, "P2 游标作者", "member")
	workID := p2SeedWork(t, s.Store, owner.ID, "public", "public", true)

	// 先创建 internal（较早），再创建 public（较新）：按 updated_at desc 扫描时
	// public 在前、internal 在后，旧实现会把 internal 放进 nextCursor。
	rec := httptest.NewRecorder()
	s.handleCreateIssue(rec, p2ActorRequest(t, http.MethodPost, "/api/works/"+workID+"/issues", &author,
		map[string]any{"title": "内部 Issue 不得泄漏", "body": "", "visibility": "internal"},
		map[string]string{"workId": workID}))
	if rec.Code != http.StatusCreated {
		t.Fatalf("创建 internal Issue 应 201，实际 %d %s", rec.Code, rec.Body.String())
	}
	var internalResp issueMutationResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &internalResp)
	internalID := internalResp.Issue.ID

	publicIssue := p2CreateIssue(t, s, author, workID, "公开 Issue")
	if publicIssue.Visibility != "public" {
		t.Fatalf("公开 Issue 可见性异常: %s", publicIssue.Visibility)
	}

	// 匿名 limit=1：只返回公开 Issue；nextCursor 只含公开 Issue 的 id/updatedAt。
	rec = httptest.NewRecorder()
	s.handleListIssues(rec, p2RequestWithActor(t, http.MethodGet,
		"/api/works/"+workID+"/issues?limit=1", nil, nil, map[string]string{"workId": workID}))
	if rec.Code != http.StatusOK {
		t.Fatalf("匿名列表应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	rawBody := rec.Body.String()
	if strings.Contains(rawBody, internalID) {
		t.Fatalf("匿名列表响应不得包含 internal Issue id: %s", rawBody)
	}
	var page1 issueListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &page1); err != nil {
		t.Fatalf("解析列表失败: %v", err)
	}
	if len(page1.Items) != 1 || page1.Items[0].ID != publicIssue.ID {
		t.Fatalf("匿名列表应只返回公开 Issue: %+v", page1.Items)
	}
	if page1.NextCursor == "" {
		t.Fatalf("仍有未返回数据时应给出 nextCursor")
	}
	cursor, err := httpx.DecodeCursor(page1.NextCursor)
	if err != nil || cursor == nil {
		t.Fatalf("nextCursor 应可解析: %v", err)
	}
	if id, _ := cursor["id"].(string); id != publicIssue.ID || id == internalID {
		t.Fatalf("nextCursor 必须编码最后一条可见 Issue（public=%s），实际 %v", publicIssue.ID, cursor)
	}
	wantUpdated := publicIssue.UpdatedAt.UTC().Format(time.RFC3339Nano)
	if u, _ := cursor["u"].(string); u != wantUpdated {
		t.Fatalf("nextCursor 的 updatedAt 应为可见 Issue 的时间 %q，实际 %v", wantUpdated, cursor)
	}

	// 第二页：剩余 internal 被过滤 → items 为空且不返回 nextCursor（fail closed）。
	rec = httptest.NewRecorder()
	s.handleListIssues(rec, p2RequestWithActor(t, http.MethodGet,
		"/api/works/"+workID+"/issues?limit=1&cursor="+page1.NextCursor, nil, nil,
		map[string]string{"workId": workID}))
	if rec.Code != http.StatusOK {
		t.Fatalf("第二页应 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), internalID) {
		t.Fatalf("第二页响应不得包含 internal Issue id: %s", rec.Body.String())
	}
	var page2 issueListResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &page2)
	if len(page2.Items) != 0 || page2.NextCursor != "" {
		t.Fatalf("整页被过滤时应 items 空且无 nextCursor（fail closed），实际 %+v", page2)
	}
}

// TestP2IntegrationAdminDecideReportPrivateWorkGate 验证管理员不能凭 reportId 直接处置
// private/从未公开作品上的举报：decide 前按作品状态过滤，返回 404 且举报状态不变。
func TestP2IntegrationAdminDecideReportPrivateWorkGate(t *testing.T) {
	s := p2HTTPTestServer(t)
	owner := p2SeedUser(t, s.Store, "P2 私有举报所有者", "member")
	admin := p2SeedUser(t, s.Store, "P2 私有举报管理员", "admin")
	reporter := p2SeedUser(t, s.Store, "P2 私有举报人", "member")
	privateWork := p2SeedWork(t, s.Store, owner.ID, "private", "internal", true)

	privateReport, err := reports.New(s.Store).Submit(context.Background(), reports.SubmitInput{
		WorkID: privateWork, ReporterID: reporter.ID, Category: "other",
		Detail: "私有作品的举报不应被管理员凭 ID 直接处置", Now: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("写入私有作品举报失败: %v", err)
	}
	rec := httptest.NewRecorder()
	s.handleAdminDecideReport(rec, p2ActorRequest(t, http.MethodPost,
		"/api/admin/reports/"+privateReport.ID+"/decide", &admin,
		map[string]any{"decision": "reviewing", "internalReason": "尝试处置私有作品举报"},
		map[string]string{"reportId": privateReport.ID}))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("private 作品举报 decide 应 404，实际 %d %s", rec.Code, rec.Body.String())
	}
	after, err := reports.New(s.Store).GetByID(context.Background(), privateReport.ID)
	if err != nil {
		t.Fatalf("读取举报失败: %v", err)
	}
	if after.Status != reports.StatusOpen || after.InternalReason != nil {
		t.Fatalf("404 后举报不得被处置: %+v", after)
	}
}

func TestP2IntegrationWorkTopicsReportAndModeration(t *testing.T) {
	s := p2HTTPTestServer(t)
	owner := p2SeedUser(t, s.Store, "话题作品作者", "member")
	author := p2SeedUser(t, s.Store, "话题发起人", "member")
	cardOwner := p2SeedUser(t, s.Store, "分享作品作者", "member")
	admin := p2SeedUser(t, s.Store, "话题治理管理员", "admin")
	workID := p2SeedWork(t, s.Store, owner.ID, "public", "public", true)
	cardWorkID := p2SeedWork(t, s.Store, cardOwner.ID, "public", "public", true)
	cardVersionID := ids.New("ver")
	if _, err := s.Store.Exec(context.Background(), `insert into work_versions(id,work_id,semver,status,digest,created_at,published_at)
		values($1,$2,'1.2.0','published','sha256:topic-card',now(),now())`, cardVersionID, cardWorkID); err != nil {
		t.Fatalf("插入分享作品版本失败: %v", err)
	}

	createdRec := httptest.NewRecorder()
	createdReq := p2ActorRequest(t, http.MethodPost, "/api/works/"+workID+"/topics", &author,
		map[string]any{"body": "这个配色很舒服。", "workCard": map[string]string{"workId": cardWorkID, "versionId": cardVersionID}}, map[string]string{"workId": workID})
	s.handleCreateTopic(createdRec, createdReq)
	if createdRec.Code != http.StatusCreated {
		t.Fatalf("创建话题应 201，得到 %d: %s", createdRec.Code, createdRec.Body.String())
	}
	var created topicMutationResponse
	if err := json.Unmarshal(createdRec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Topic.Body != "这个配色很舒服。" || created.Topic.IsCreator || created.Topic.WorkCard == nil ||
		created.Topic.WorkCard.WorkID != cardWorkID || created.Topic.WorkCard.VersionID != cardVersionID ||
		created.Topic.WorkCard.Semver != "1.2.0" || created.Topic.WorkCard.AuthorID != cardOwner.ID {
		t.Fatalf("创建的话题投影错误: %+v", created.Topic)
	}
	var curationCount int
	if err := s.Store.QueryRow(context.Background(), `select count(*) from creator_curations where curator_id=$1 and work_id=$2`, owner.ID, cardWorkID).Scan(&curationCount); err != nil {
		t.Fatalf("检查附卡未自动推荐失败: %v", err)
	}
	if curationCount != 0 {
		t.Fatal("单纯附上作品卡不得自动写入作品展推荐")
	}

	guestList := httptest.NewRecorder()
	s.handleListTopics(guestList, p2ActorRequest(t, http.MethodGet, "/api/works/"+workID+"/topics", nil, nil, map[string]string{"workId": workID}))
	var page worktopics.Page
	if guestList.Code != http.StatusOK || json.Unmarshal(guestList.Body.Bytes(), &page) != nil || len(page.Items) != 1 {
		t.Fatalf("公开访客应读到话题: status=%d body=%s", guestList.Code, guestList.Body.String())
	}
	if !strings.Contains(guestList.Header().Get("Cache-Control"), "public, max-age=30") {
		t.Fatalf("公开话题列表缓存错误: %q", guestList.Header().Get("Cache-Control"))
	}

	replyRec := httptest.NewRecorder()
	s.handleCreateTopicReply(replyRec, p2ActorRequest(t, http.MethodPost, "/api/topics/"+created.Topic.ID+"/replies", &owner,
		map[string]any{"body": "谢谢喜欢，我会继续完善。", "workCard": map[string]string{"workId": cardWorkID, "versionId": cardVersionID}}, map[string]string{"topicId": created.Topic.ID}))
	if replyRec.Code != http.StatusCreated {
		t.Fatalf("作者回复应 201，得到 %d: %s", replyRec.Code, replyRec.Body.String())
	}
	var createdReply topicReplyMutationResponse
	if err := json.Unmarshal(replyRec.Body.Bytes(), &createdReply); err != nil {
		t.Fatal(err)
	}
	if !createdReply.Reply.IsCreator || createdReply.Reply.WorkCard == nil || createdReply.Reply.WorkCard.VersionID != cardVersionID {
		t.Fatalf("作品作者标识丢失: %+v", createdReply.Reply)
	}
	if _, err := s.Store.Exec(context.Background(), `update works set visibility='private' where id=$1`, cardWorkID); err != nil {
		t.Fatalf("隐藏被分享作品失败: %v", err)
	}
	detailAfterPrivate, err := s.topicService().Get(context.Background(), created.Topic.ID)
	if err != nil {
		t.Fatalf("话题作品卡失效后读取详情失败: %v", err)
	}
	if detailAfterPrivate.Topic.WorkCard != nil || len(detailAfterPrivate.Replies) != 1 || detailAfterPrivate.Replies[0].WorkCard != nil {
		t.Fatalf("私有作品卡仍出现在公开对话中: %+v", detailAfterPrivate)
	}
	hostWork, err := s.getWork(context.Background(), workID)
	if err != nil {
		t.Fatalf("读取话题所属作品失败: %v", err)
	}
	replayReq := p2ActorRequest(t, http.MethodPost, "/api/works/"+workID+"/topics", &author, nil, map[string]string{"workId": workID})
	replayBody := `{"topic":{"id":"` + created.Topic.ID + `","workCard":{"workId":"` + cardWorkID + `","versionId":"` + cardVersionID + `"}}}`
	if err := s.replayTopicHTTPGuard(context.Background(), replayReq, hostWork, replayBody); err == nil {
		t.Fatal("被分享作品转私后，不得幂等重放旧作品卡")
	}
	invalidCardRec := httptest.NewRecorder()
	s.handleCreateTopic(invalidCardRec, p2ActorRequest(t, http.MethodPost, "/api/works/"+workID+"/topics", &author,
		map[string]any{"body": "不应附上私有作品。", "workCard": map[string]string{"workId": cardWorkID, "versionId": cardVersionID}}, map[string]string{"workId": workID}))
	if invalidCardRec.Code != http.StatusBadRequest {
		t.Fatalf("附加私有版本应拒绝，得到 %d: %s", invalidCardRec.Code, invalidCardRec.Body.String())
	}

	reportRec := httptest.NewRecorder()
	s.handleSubmitReport(reportRec, p2ActorRequest(t, http.MethodPost, "/api/works/"+workID+"/reports", &author, map[string]any{
		"targetType": "topic_reply", "targetId": createdReply.Reply.ID, "category": "harassment", "detail": "请管理员检查这条话题回复。",
	}, map[string]string{"workId": workID}))
	if reportRec.Code != http.StatusCreated {
		t.Fatalf("举报话题回复应 201，得到 %d: %s", reportRec.Code, reportRec.Body.String())
	}
	var submitted reportSubmitResponse
	if err := json.Unmarshal(reportRec.Body.Bytes(), &submitted); err != nil {
		t.Fatal(err)
	}
	if submitted.Report.TargetType != "topic_reply" || submitted.Report.TargetID == nil || *submitted.Report.TargetID != createdReply.Reply.ID || submitted.Report.TargetTopicID == nil || *submitted.Report.TargetTopicID != created.Topic.ID {
		t.Fatalf("举报目标未保留: %+v", submitted.Report)
	}

	// workCard is optional for both topics and replies; the left-joined card
	// projection must remain nullable-safe when no card is attached.
	noCardTopicRec := httptest.NewRecorder()
	s.handleCreateTopic(noCardTopicRec, p2ActorRequest(t, http.MethodPost, "/api/works/"+workID+"/topics", &author,
		map[string]any{"body": "没有附作品卡的话题也应该正常发布。"}, map[string]string{"workId": workID}))
	if noCardTopicRec.Code != http.StatusCreated {
		t.Fatalf("创建无作品卡话题应 201，得到 %d: %s", noCardTopicRec.Code, noCardTopicRec.Body.String())
	}
	var noCardTopic topicMutationResponse
	if err := json.Unmarshal(noCardTopicRec.Body.Bytes(), &noCardTopic); err != nil || noCardTopic.Topic.WorkCard != nil {
		t.Fatalf("无作品卡话题响应错误: %+v err=%v", noCardTopic, err)
	}
	noCardReplyRec := httptest.NewRecorder()
	s.handleCreateTopicReply(noCardReplyRec, p2ActorRequest(t, http.MethodPost, "/api/topics/"+noCardTopic.Topic.ID+"/replies", &owner,
		map[string]any{"body": "没有附作品卡的回复也应该正常发布。"}, map[string]string{"topicId": noCardTopic.Topic.ID}))
	if noCardReplyRec.Code != http.StatusCreated {
		t.Fatalf("创建无作品卡回复应 201，得到 %d: %s", noCardReplyRec.Code, noCardReplyRec.Body.String())
	}
	var noCardReply topicReplyMutationResponse
	if err := json.Unmarshal(noCardReplyRec.Body.Bytes(), &noCardReply); err != nil || noCardReply.Reply.WorkCard != nil {
		t.Fatalf("无作品卡回复响应错误: %+v err=%v", noCardReply, err)
	}

	hideRec := httptest.NewRecorder()
	s.handleAdminModerateTopic(hideRec, p2ActorRequest(t, http.MethodPost, "/api/admin/topics/"+created.Topic.ID+"/moderate", &admin, map[string]any{"action": "hide", "reason": "经核实违反社区规则"}, map[string]string{"topicId": created.Topic.ID}))
	if hideRec.Code != http.StatusOK {
		t.Fatalf("管理员隐藏话题应 200，得到 %d: %s", hideRec.Code, hideRec.Body.String())
	}
	guestDetail := httptest.NewRecorder()
	s.handleGetTopic(guestDetail, p2ActorRequest(t, http.MethodGet, "/api/topics/"+created.Topic.ID, nil, nil, map[string]string{"topicId": created.Topic.ID}))
	if guestDetail.Code != http.StatusNotFound || p2ErrorCode(t, guestDetail) != "topic_not_found" {
		t.Fatalf("隐藏话题访客应 404: %d %s", guestDetail.Code, guestDetail.Body.String())
	}
	ownerDetail := httptest.NewRecorder()
	s.handleGetTopic(ownerDetail, p2ActorRequest(t, http.MethodGet, "/api/topics/"+created.Topic.ID, &owner, nil, map[string]string{"topicId": created.Topic.ID}))
	var detail worktopics.Detail
	if ownerDetail.Code != http.StatusOK || json.Unmarshal(ownerDetail.Body.Bytes(), &detail) != nil || !detail.Topic.Hidden || len(detail.Replies) != 1 {
		t.Fatalf("作者应保留隐藏内容治理可见性: %d %s", ownerDetail.Code, ownerDetail.Body.String())
	}

	deleteRec := httptest.NewRecorder()
	s.handleAdminDeleteTopicReply(deleteRec, p2ActorRequest(t, http.MethodDelete, "/api/admin/topics/"+created.Topic.ID+"/replies/"+createdReply.Reply.ID, &admin, map[string]any{"reason": "确认该回复违规"}, map[string]string{"topicId": created.Topic.ID, "replyId": createdReply.Reply.ID}))
	if deleteRec.Code != http.StatusOK {
		t.Fatalf("管理员删除违规回复应 200，得到 %d: %s", deleteRec.Code, deleteRec.Body.String())
	}
}

func TestP2IntegrationTopicCardVisibilityMatrix(t *testing.T) {
	s := p2HTTPTestServer(t)
	host := p2SeedUser(t, s.Store, "话题卡可见性作者", "member")
	writer := p2SeedUser(t, s.Store, "话题卡可见性参与者", "member")
	cardOwner := p2SeedUser(t, s.Store, "固定版本卡作者", "member")
	hostWork := p2SeedWork(t, s.Store, host.ID, "public", "public", true)
	cardWork := p2SeedWork(t, s.Store, cardOwner.ID, "public", "public", true)
	cardVersion := ids.New("ver")
	if _, err := s.Store.Exec(context.Background(), `insert into work_versions(id,work_id,semver,status,digest,created_at,published_at,license_source,scan_state,scan_findings,legal_detection)
		values($1,$2,'1.0.0','published','sha256:topic-card-matrix',now(),now(),'user','passed','[]','{}')`, cardVersion, cardWork); err != nil {
		t.Fatalf("插入基准作品卡版本失败: %v", err)
	}
	card := map[string]string{"workId": cardWork, "versionId": cardVersion}

	topicRec := httptest.NewRecorder()
	s.handleCreateTopic(topicRec, p2ActorRequest(t, http.MethodPost, "/api/works/"+hostWork+"/topics", &writer,
		map[string]any{"body": "固定版本可见性矩阵。", "workCard": card}, map[string]string{"workId": hostWork}))
	if topicRec.Code != http.StatusCreated {
		t.Fatalf("创建带卡话题失败: %d %s", topicRec.Code, topicRec.Body.String())
	}
	var topicResp topicMutationResponse
	if err := json.Unmarshal(topicRec.Body.Bytes(), &topicResp); err != nil {
		t.Fatal(err)
	}
	topicID := topicResp.Topic.ID

	replyRec := httptest.NewRecorder()
	s.handleCreateTopicReply(replyRec, p2ActorRequest(t, http.MethodPost, "/api/topics/"+topicID+"/replies", &host,
		map[string]any{"body": "回复也附上同一固定版。", "workCard": card}, map[string]string{"topicId": topicID}))
	if replyRec.Code != http.StatusCreated {
		t.Fatalf("创建带卡回复失败: %d %s", replyRec.Code, replyRec.Body.String())
	}

	hostWorkModel, err := s.getWork(context.Background(), hostWork)
	if err != nil {
		t.Fatal(err)
	}
	replayReq := p2ActorRequest(t, http.MethodPost, "/api/works/"+hostWork+"/topics", &writer, nil, map[string]string{"workId": hostWork})
	replayBody, err := json.Marshal(map[string]any{"topic": map[string]any{"id": topicID, "workCard": card}})
	if err != nil {
		t.Fatal(err)
	}

	mutateTo := func(sql string, args ...any) {
		t.Helper()
		if _, err := s.Store.Exec(context.Background(), sql, args...); err != nil {
			t.Fatalf("切换固定版本公开状态失败: %v", err)
		}
	}
	assertHidden := func(label string) {
		t.Helper()
		page, err := s.topicService().List(context.Background(), worktopics.ListFilter{WorkID: hostWork, Limit: 100})
		if err != nil || len(page.Items) == 0 {
			t.Fatalf("%s: 公开话题列表读取失败: page=%+v err=%v", label, page, err)
		}
		var listed worktopics.Topic
		for _, item := range page.Items {
			if item.ID == topicID {
				listed = item
				break
			}
		}
		if listed.ID == "" || listed.WorkCard != nil {
			t.Fatalf("%s: 列表仍暴露失效固定版卡: %+v", label, listed)
		}
		detail, err := s.topicService().Get(context.Background(), topicID)
		if err != nil || detail.Topic.WorkCard != nil || len(detail.Replies) != 1 || detail.Replies[0].WorkCard != nil {
			t.Fatalf("%s: 话题/回复详情仍暴露失效固定版卡: detail=%+v err=%v", label, detail, err)
		}
		if err := s.replayTopicHTTPGuard(context.Background(), replayReq, hostWorkModel, string(replayBody)); err == nil {
			t.Fatalf("%s: 幂等重放仍允许返回失效固定版卡", label)
		}
		newRec := httptest.NewRecorder()
		s.handleCreateTopic(newRec, p2ActorRequest(t, http.MethodPost, "/api/works/"+hostWork+"/topics", &writer,
			map[string]any{"body": "失效版本不应新附加。", "workCard": card}, map[string]string{"workId": hostWork}))
		if newRec.Code != http.StatusBadRequest {
			t.Fatalf("%s: 失效固定版仍可新附加，status=%d body=%s", label, newRec.Code, newRec.Body.String())
		}
	}
	reset := func() {
		t.Helper()
		mutateTo(`update works set visibility='public',moderation_state='clear',taken_down_at=null,takedown_action_id=null,archived_at=null where id=$1`, cardWork)
		mutateTo(`update work_versions set status='published',scan_state='passed',scan_findings='[]'::jsonb where id=$1`, cardVersion)
	}

	cases := []struct {
		name string
		sql  string
		args []any
	}{
		{"转私", `update works set visibility='private' where id=$1`, []any{cardWork}},
		{"作品下架", `update works set moderation_state='taken_down',taken_down_at=now() where id=$1`, []any{cardWork}},
		{"版本隔离", `update work_versions set status='quarantined' where id=$1`, []any{cardVersion}},
		{"扫描状态阻断", `update work_versions set scan_state='blocked' where id=$1`, []any{cardVersion}},
		{"扫描明细阻断", `update work_versions set scan_findings='[{"severity":"block"}]'::jsonb where id=$1`, []any{cardVersion}},
		{"版本撤回", `update work_versions set status='withdrawn' where id=$1`, []any{cardVersion}},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mutateTo(tc.sql, tc.args...)
			assertHidden(tc.name)
			if i < len(cases)-1 {
				reset()
			}
		})
	}

	// Legal facts are immutable after publication, so legal/confirmation blocks
	// must be rejected at attachment time rather than simulated as later edits.
	legalCases := []struct {
		name       string
		licenseSrc string
		legal      string
	}{
		{"法务冲突", "detected", `{"license":{"source":"detected","confidence":"high","conflict":true}}`},
		{"低置信待确认", "detected", `{"license":{"source":"detected","confidence":"low"},"needsConfirmation":true}`},
	}
	for i, tc := range legalCases {
		version := ids.New("ver")
		if _, err := s.Store.Exec(context.Background(), `insert into work_versions(id,work_id,semver,status,digest,created_at,published_at,license_source,scan_state,scan_findings,legal_detection)
			values($1,$2,$3,'published',$4,now(),now(),$5,'passed','[]',$6::jsonb)`, version, cardWork,
			fmt.Sprintf("1.%d.0", i+1), fmt.Sprintf("sha256:topic-legal-%d", i), tc.licenseSrc, tc.legal); err != nil {
			t.Fatalf("插入%s版本失败: %v", tc.name, err)
		}
		if _, err := s.topicService().ValidateCard(context.Background(), &worktopics.CardInput{WorkID: cardWork, VersionID: version}); err == nil {
			t.Fatalf("%s版本不应能新附加", tc.name)
		}
		newRec := httptest.NewRecorder()
		s.handleCreateTopic(newRec, p2ActorRequest(t, http.MethodPost, "/api/works/"+hostWork+"/topics", &writer,
			map[string]any{"body": "法务/扫描阻断版本不应能新附加。", "workCard": map[string]string{"workId": cardWork, "versionId": version}},
			map[string]string{"workId": hostWork}))
		if newRec.Code != http.StatusBadRequest {
			t.Fatalf("%s版本应由 HTTP 创建入口拒绝，status=%d body=%s", tc.name, newRec.Code, newRec.Body.String())
		}
	}
}

func TestP2IntegrationTopicCardHasNoSocialSideEffectsAndCurationDedupe(t *testing.T) {
	s := p2HTTPTestServer(t)
	curator := p2SeedUser(t, s.Store, "话题原作品作者", "member")
	cardAuthor := p2SeedUser(t, s.Store, "分享作品作者", "member")
	topicWork := p2SeedWork(t, s.Store, curator.ID, "public", "public", true)
	sourceVersion := ids.New("ver")
	if _, err := s.Store.Exec(context.Background(), `insert into work_versions(id,work_id,semver,status,digest,created_at,published_at,relations,license_source,scan_state,scan_findings,legal_detection)
		values($1,$2,'1.0.0','published','sha256:topic-credit-source',now(),now(),'[]','user','passed','[]','{}')`, sourceVersion, topicWork); err != nil {
		t.Fatalf("插入 credit 来源版本失败: %v", err)
	}
	plainCardWork := p2SeedWork(t, s.Store, cardAuthor.ID, "public", "public", true)
	plainVersion := ids.New("ver")
	if _, err := s.Store.Exec(context.Background(), `insert into work_versions(id,work_id,semver,status,digest,created_at,published_at,relations,license_source,scan_state,scan_findings,legal_detection)
		values($1,$2,'1.0.0','published','sha256:topic-card-no-credit',now(),now(),'[]','user','passed','[]','{}')`, plainVersion, plainCardWork); err != nil {
		t.Fatalf("插入无 credit 分享版本失败: %v", err)
	}
	plainCard := map[string]string{"workId": plainCardWork, "versionId": plainVersion}

	beforeRelations := ""
	if err := s.Store.QueryRow(context.Background(), `select relations::text from work_versions where id=$1`, plainVersion).Scan(&beforeRelations); err != nil {
		t.Fatal(err)
	}
	create := httptest.NewRecorder()
	s.handleCreateTopic(create, p2ActorRequest(t, http.MethodPost, "/api/works/"+topicWork+"/topics", &curator,
		map[string]any{"body": "分享固定版本，不隐式建立创作关系。", "workCard": plainCard}, map[string]string{"workId": topicWork}))
	if create.Code != http.StatusCreated {
		t.Fatalf("创建分享话题失败: %d %s", create.Code, create.Body.String())
	}
	var created topicMutationResponse
	if err := json.Unmarshal(create.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	reply := httptest.NewRecorder()
	s.handleCreateTopicReply(reply, p2ActorRequest(t, http.MethodPost, "/api/topics/"+created.Topic.ID+"/replies", &cardAuthor,
		map[string]any{"body": "回复附同一作品卡。", "workCard": plainCard}, map[string]string{"topicId": created.Topic.ID}))
	if reply.Code != http.StatusCreated {
		t.Fatalf("创建分享回复失败: %d %s", reply.Code, reply.Body.String())
	}
	afterRelations := ""
	if err := s.Store.QueryRow(context.Background(), `select relations::text from work_versions where id=$1`, plainVersion).Scan(&afterRelations); err != nil {
		t.Fatal(err)
	}
	if beforeRelations != afterRelations || afterRelations != "[]" {
		t.Fatalf("附卡不得改写版本创作关系: before=%q after=%q", beforeRelations, afterRelations)
	}
	var curations, sideEffects int
	if err := s.Store.QueryRow(context.Background(), `select count(*) from creator_curations where curator_id=$1 and work_id=$2`, curator.ID, plainCardWork).Scan(&curations); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.QueryRow(context.Background(), `select count(*) from notification_outbox where work_id=$1 and type in ('creator_featured','first_reuse','new_reuse','related_release')`, plainCardWork).Scan(&sideEffects); err != nil {
		t.Fatal(err)
	}
	if curations != 0 || sideEffects != 0 {
		t.Fatalf("单纯附卡不得自动推荐或发社区提醒: curations=%d outbox=%d", curations, sideEffects)
	}
	noCreditCuration := httptest.NewRecorder()
	s.handleCuration(noCreditCuration, p2ActorRequest(t, http.MethodPut, "/api/me/curations/"+plainVersion, &curator,
		map[string]any{"enabled": true, "sourceVersionId": sourceVersion, "note": "没有真实 credit 不应推荐"},
		map[string]string{"versionId": plainVersion}))
	if noCreditCuration.Code != http.StatusBadRequest {
		t.Fatalf("无真实 credit 不应进入推荐: %d %s", noCreditCuration.Code, noCreditCuration.Body.String())
	}

	// A separate, explicitly credited result can be featured by the source-work
	// curator; repeat/edit/remove/re-enable still yields one creator_featured.
	realCreditWork := p2SeedWork(t, s.Store, cardAuthor.ID, "public", "public", true)
	resultVersion := ids.New("ver")
	if _, err := s.Store.Exec(context.Background(), `insert into work_versions(id,work_id,semver,status,digest,created_at,published_at,relations,license_source,scan_state,scan_findings,legal_detection)
		values($1,$2,'1.0.0','published','sha256:topic-credit-result',now(),now(),$3::jsonb,'user','passed','[]','{}')`, resultVersion, realCreditWork,
		fmt.Sprintf(`[{"kind":"inspired_by","versionId":%q}]`, sourceVersion)); err != nil {
		t.Fatalf("插入真实 credit 分享版本失败: %v", err)
	}

	curate := func(enabled bool, note string) *httptest.ResponseRecorder {
		t.Helper()
		body := map[string]any{"enabled": enabled, "note": note}
		if enabled {
			body["sourceVersionId"] = sourceVersion
		}
		rec := httptest.NewRecorder()
		s.handleCuration(rec, p2ActorRequest(t, http.MethodPut, "/api/me/curations/"+resultVersion, &curator, body, map[string]string{"versionId": resultVersion}))
		if rec.Code != http.StatusOK {
			t.Fatalf("作品展推荐 enabled=%v 失败: %d %s", enabled, rec.Code, rec.Body.String())
		}
		return rec
	}
	curate(true, "从话题分享中的固定版本主动推荐")
	curate(true, "编辑推荐语")
	curate(false, "")
	curate(true, "再次推荐")

	var curationCount, featuredCount int
	if err := s.Store.QueryRow(context.Background(), `select count(*) from creator_curations where curator_id=$1 and work_id=$2 and version_id=$3 and source_version_id=$4`, curator.ID, realCreditWork, resultVersion, sourceVersion).Scan(&curationCount); err != nil {
		t.Fatal(err)
	}
	if err := s.Store.QueryRow(context.Background(), `select count(*) from notification_outbox where user_id=$1 and work_id=$2 and type='creator_featured' and payload->>'versionId'=$3 and payload->>'sourceVersionId'=$4`, cardAuthor.ID, realCreditWork, resultVersion, sourceVersion).Scan(&featuredCount); err != nil {
		t.Fatal(err)
	}
	if curationCount != 1 || featuredCount != 1 {
		t.Fatalf("推荐应固定结果/来源版本且提醒去重: curations=%d creator_featured=%d", curationCount, featuredCount)
	}
}
