package api_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"yaji/internal/api"
	"yaji/internal/auth"
	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/mcp"
	"yaji/internal/oauth"
	"yaji/internal/preview"
	"yaji/internal/storage"
)

// 集成测试需要真实 PostgreSQL 与 S3 兼容对象存储。未设置环境变量时跳过并明确说明，
// 不把跳过当作通过。建议使用专用测试数据库（会被 TRUNCATE）。
var (
	integrationOnce sync.Once
	integrationEnv  *testEnv
	integrationErr  error
	userSeq         int
)

type testEnv struct {
	store       *db.Store
	blob        *storage.S3
	cfg         *config.Config
	apiServer   *httptest.Server
	preview     *httptest.Server
	origin      string
	previewBase string
}

func getEnv(t *testing.T) *testEnv {
	t.Helper()
	dbURL := strings.TrimSpace(os.Getenv("YAJI_TEST_DATABASE_URL"))
	s3Endpoint := strings.TrimSpace(os.Getenv("YAJI_TEST_S3_ENDPOINT"))
	if dbURL == "" || s3Endpoint == "" {
		t.Skip("集成测试需要 YAJI_TEST_DATABASE_URL 与 YAJI_TEST_S3_ENDPOINT；缺少环境时跳过（不冒充通过）")
	}
	integrationOnce.Do(func() {
		integrationEnv, integrationErr = setupIntegration(dbURL, s3Endpoint)
	})
	if integrationErr != nil {
		t.Fatalf("集成测试环境初始化失败: %v", integrationErr)
	}
	integrationEnv.reset(t)
	return integrationEnv
}

func setupIntegration(dbURL, s3Endpoint string) (*testEnv, error) {
	ctx := context.Background()
	store, err := db.Open(ctx, dbURL)
	if err != nil {
		return nil, err
	}
	if err := db.Migrate(ctx, store); err != nil {
		return nil, err
	}
	access := strings.TrimSpace(os.Getenv("YAJI_TEST_S3_ACCESS_KEY"))
	if access == "" {
		access = "yajiadmin"
	}
	secret := strings.TrimSpace(os.Getenv("YAJI_TEST_S3_SECRET_KEY"))
	if secret == "" {
		secret = "yaji-dev-secret-change-me"
	}
	bucket := strings.TrimSpace(os.Getenv("YAJI_TEST_S3_BUCKET"))
	if bucket == "" {
		bucket = "yaji-test"
	}
	blob, err := storage.NewS3(ctx, s3Endpoint, access, secret, bucket, "us-east-1")
	if err != nil {
		return nil, err
	}
	if err := blob.EnsureBucket(ctx); err != nil {
		return nil, err
	}
	cfg := &config.Config{
		DatabaseURL: dbURL, S3Endpoint: s3Endpoint, S3AccessKey: access, S3SecretKey: secret,
		S3Bucket: bucket, S3Region: "us-east-1", SessionSecret: "integration-test-session-secret-32b",
		InstanceID: "yaji-test", Mode: "intranet", RegistrationEnabled: true,
		PreviewEnabled: true, GitAllowFile: true, ApprovalTTL: 24 * time.Hour,
		SessionTTL: 30 * 24 * time.Hour, TicketTTL: 10 * time.Minute, UploadTTL: time.Hour, GitTimeout: 60 * time.Second,
		PublicOrigin: "http://127.0.0.1:1", PreviewBaseURL: "http://127.0.0.1:2",
	}
	previewSrv := preview.New(cfg, store, blob)
	pv := httptest.NewServer(previewSrv.Handler())
	cfg.PreviewBaseURL = pv.URL
	apiSrv := api.New(cfg, store, blob)
	oauthSrv := oauth.New(cfg, store)
	mcpHandler := &mcp.Handler{
		Backend: apiSrv,
		Origin:  "http://127.0.0.1:1",
		Authenticate: func(r *http.Request) (*auth.Actor, *httpx.APIError) {
			actor, ae := apiSrv.Auth.Resolve(r)
			if ae != nil {
				return nil, ae
			}
			if actor == nil {
				return nil, httpx.Err(http.StatusUnauthorized, "invalid_token", "缺少或无法验证的 Bearer 令牌")
			}
			return actor, nil
		},
	}
	root := http.NewServeMux()
	root.Handle("/mcp", mcpHandler)
	root.Handle("/oauth/", oauthSrv.Handler())
	root.Handle("/.well-known/oauth-authorization-server", oauthSrv.Handler())
	root.Handle("/.well-known/oauth-protected-resource", oauthSrv.Handler())
	root.Handle("/", apiSrv.Handler())
	ts := httptest.NewServer(root)
	cfg.PublicOrigin = ts.URL
	mcpHandler.Origin = ts.URL
	return &testEnv{store: store, blob: blob, cfg: cfg, apiServer: ts, preview: pv, origin: ts.URL, previewBase: pv.URL}, nil
}

func (e *testEnv) reset(t *testing.T) {
	t.Helper()
	_, err := e.store.Pool.Exec(context.Background(), `truncate table identities, sessions, oauth_codes, oauth_tokens, oauth_clients,
		feedback, likes, bookmarks, approvals, audit, operations, idempotency_keys, uploads,
		download_tickets, preview_tickets, jobs, work_versions, works, users restart identity cascade`)
	if err != nil {
		t.Fatalf("清空测试库失败: %v", err)
	}
}

// ---------- HTTP 客户端 ----------

type testClient struct {
	t        *testing.T
	base     string
	hc       *http.Client
	csrf     string
	userID   string
	username string
}

func (e *testEnv) newClient() *testClient {
	jar, _ := cookiejar.New(nil)
	return &testClient{t: nil, base: e.origin, hc: &http.Client{Jar: jar, Timeout: 30 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (c *testClient) do(method, path string, body []byte, contentType string, headers map[string]string) (int, http.Header, []byte) {
	c.t.Helper()
	if !strings.HasPrefix(path, "http") {
		path = c.base + path
	}
	req, err := http.NewRequest(method, path, bytes.NewReader(body))
	if err != nil {
		c.t.Fatalf("构造请求失败: %v", err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.csrf != "" && method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s 失败: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		c.t.Fatalf("读取响应失败: %v", err)
	}
	return resp.StatusCode, resp.Header, data
}

func (c *testClient) json(method, path string, payload any, headers map[string]string) (int, map[string]any, http.Header) {
	c.t.Helper()
	var body []byte
	if payload != nil {
		body, _ = json.Marshal(payload)
	}
	status, header, data := c.do(method, path, body, "application/json", headers)
	var out map[string]any
	if len(data) > 0 {
		_ = json.Unmarshal(data, &out)
	}
	return status, out, header
}

func (e *testEnv) register(t *testing.T, display string) *testClient {
	t.Helper()
	userSeq++
	c := e.newClient()
	c.t = t
	c.username = fmt.Sprintf("it%dx%d", time.Now().UnixNano()%1000000, userSeq)
	status, out, _ := c.json(http.MethodPost, "/api/auth/register", map[string]any{
		"username": c.username, "displayName": display, "password": "integration-pass-123",
	}, nil)
	if status != http.StatusCreated {
		t.Fatalf("注册失败: %d %+v", status, out)
	}
	c.csrf, _ = out["csrfToken"].(string)
	if u, ok := out["user"].(map[string]any); ok {
		c.userID, _ = u["id"].(string)
	}
	if c.userID == "" || c.csrf == "" {
		t.Fatalf("注册响应缺少 user/csrf: %+v", out)
	}
	return c
}

func (e *testEnv) promoteAdmin(t *testing.T, c *testClient) {
	t.Helper()
	if _, err := e.store.Pool.Exec(context.Background(), `update users set role='admin' where id=$1`, c.userID); err != nil {
		t.Fatalf("提升管理员失败: %v", err)
	}
}

func (c *testClient) mustStatus(want int, method, path string, payload any) map[string]any {
	c.t.Helper()
	status, out, _ := c.json(method, path, payload, nil)
	if status != want {
		c.t.Fatalf("%s %s 期望 %d，实际 %d：%+v", method, path, want, status, out)
	}
	return out
}

func (c *testClient) createWork(title, kind string) string {
	c.t.Helper()
	out := c.mustStatus(http.StatusCreated, http.MethodPost, "/api/works", map[string]any{
		"title": title, "kind": kind, "summary": "集成测试作品", "tags": []string{"测试"},
	})
	id, _ := out["id"].(string)
	if id == "" {
		c.t.Fatalf("作品 ID 缺失: %+v", out)
	}
	return id
}

func (c *testClient) createVersion(workID, semver, filename string, content []byte) map[string]any {
	c.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("semver", semver)
	_ = mw.WriteField("notes", "集成测试版本 "+semver)
	fw, _ := mw.CreateFormFile("artifact", filename)
	_, _ = fw.Write(content)
	_ = mw.Close()
	status, header, data := c.do(http.MethodPost, "/api/works/"+workID+"/versions", buf.Bytes(), mw.FormDataContentType(), nil)
	if status != http.StatusCreated {
		c.t.Fatalf("创建版本失败: %d %s %v", status, data, header)
	}
	var out map[string]any
	_ = json.Unmarshal(data, &out)
	v, _ := out["version"].(map[string]any)
	if v == nil {
		c.t.Fatalf("版本响应缺失: %s", data)
	}
	return v
}

func (c *testClient) publish(workID, versionID string) map[string]any {
	c.t.Helper()
	out := c.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/versions/"+versionID+"/publish", map[string]any{})
	v, _ := out["version"].(map[string]any)
	return v
}

func (e *testEnv) publishPublic(t *testing.T, owner *testClient, admin *testClient, workID, versionID string) {
	t.Helper()
	owner.publish(workID, versionID)
	out := owner.mustStatus(http.StatusAccepted, http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"})
	approvalID, _ := out["approvalId"].(string)
	if approvalID == "" {
		t.Fatalf("缺少 approvalId: %+v", out)
	}
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/approvals/"+approvalID+"/approve", map[string]any{"reason": "集成测试批准"})
}

func (c *testClient) getWork(workID, version string) (int, map[string]any) {
	c.t.Helper()
	path := "/api/works/" + workID
	if version != "" {
		path += "?version=" + url.QueryEscape(version)
	}
	status, out, _ := c.json(http.MethodGet, path, nil, nil)
	return status, out
}

func htmlDoc(title string) []byte {
	return []byte("<!doctype html><html><head><meta charset=\"utf-8\"><title>" + title + "</title></head><body><h1>" + title + "</h1></body></html>")
}

func countAudit(t *testing.T, e *testEnv, action, target string) int {
	t.Helper()
	var n int
	if err := e.store.Pool.QueryRow(context.Background(),
		`select count(*) from audit where action=$1 and target_id=$2 and result='success'`, action, target).Scan(&n); err != nil {
		t.Fatalf("查询审计失败: %v", err)
	}
	return n
}

// ---------- 契约集成用例 ----------

func TestFixedVersionImmutabilityAndWithdraw(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "所有者")
	admin := e.register(t, "管理员")
	e.promoteAdmin(t, admin)
	anon := e.newClient()
	anon.t = t

	workID := owner.createWork("固定版本作品", "site")
	v1 := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("v1"))
	e.publishPublic(t, owner, admin, workID, v1["id"].(string))

	// 固定版可取，摘要格式正确。
	status, detail := anon.getWork(workID, "v1.0.0")
	if status != http.StatusOK {
		t.Fatalf("固定版读取失败: %d", status)
	}
	version := detail["version"].(map[string]any)
	digest, _ := version["digest"].(string)
	if !strings.HasPrefix(digest, "sha256:") || version["packageSha256"] == nil {
		t.Fatalf("固定版摘要缺失: %+v", version)
	}
	// 显式空 version 不得回退。
	if status, _ := anon.getWork(workID, ""); status != http.StatusOK { // 正常推荐版
		t.Fatalf("无 version 参数应返回推荐版: %d", status)
	}
	status, _, _ = anon.json(http.MethodGet, "/api/works/"+workID+"?version=", nil, nil)
	if status != http.StatusNotFound {
		t.Fatalf("显式空 version 期望 404，实际 %d", status)
	}
	// 同 semver 不同内容必须 409。
	dupStatus, de := owner.createVersionRaw(workID, "v1.0.0", "index.html", htmlDoc("v1 changed"))
	if dupStatus != http.StatusConflict {
		t.Fatalf("同版本不同内容期望 409，实际 %d %+v", dupStatus, de)
	}
	// 数据库触发器阻止内容更新。
	_, err := e.store.Pool.Exec(context.Background(), `update work_versions set digest='sha256:deadbeef' where id=$1`, v1["id"])
	if err == nil {
		t.Fatal("版本内容更新应被数据库触发器拒绝")
	}
	if !strings.Contains(err.Error(), "immutable") {
		t.Fatalf("期望不可变触发器错误，实际: %v", err)
	}
	// 发布 v1.1.0，推荐版保持 v1（发布不自动改推荐）。
	v2 := owner.createVersion(workID, "v1.1.0", "index.html", htmlDoc("v2"))
	owner.publish(workID, v2["id"].(string))
	_, detail = anon.getWork(workID, "")
	if detail["version"].(map[string]any)["id"] != v1["id"] {
		t.Fatalf("推荐版不应被自动改写: %+v", detail["version"])
	}
	if status, _ := anon.getWork(workID, "v1.0.0"); status != http.StatusOK {
		t.Fatalf("旧固定版在发布新版后仍应可取: %d", status)
	}
	// 撤回推荐版：推荐置空，不回退；其他版本仍可取。
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/versions/"+v1["id"].(string)+"/withdraw", map[string]any{"reason": "集成测试撤回"})
	_, detail = anon.getWork(workID, "")
	if detail["version"] != nil {
		t.Fatalf("撤回推荐版后应返回空版本，不回退: %+v", detail["version"])
	}
	if status, _ := anon.getWork(workID, "v1.1.0"); status != http.StatusOK {
		t.Fatalf("未撤回版本应仍可取: %d", status)
	}
	if status, out := anon.getWork(workID, "v1.0.0"); status != http.StatusNotFound {
		t.Fatalf("已撤回版对匿名应 404，实际 %d %+v", status, out)
	}
	// 重复撤回原状态、不报错。
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/versions/"+v1["id"].(string)+"/withdraw", map[string]any{"reason": "重复撤回"})
}

// createVersionRaw 允许预期失败时调用。
func (c *testClient) createVersionRaw(workID, semver, filename string, content []byte) (int, map[string]any) {
	c.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("semver", semver)
	_ = mw.WriteField("notes", "重复版本")
	fw, _ := mw.CreateFormFile("artifact", filename)
	_, _ = fw.Write(content)
	_ = mw.Close()
	status, _, data := c.do(http.MethodPost, "/api/works/"+workID+"/versions", buf.Bytes(), mw.FormDataContentType(), nil)
	var out map[string]any
	_ = json.Unmarshal(data, &out)
	return status, out
}

func TestApprovalOneTimeExpiryAndFeedback(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "审批发起人")
	admin := e.register(t, "审批管理员")
	e.promoteAdmin(t, owner) // 发起人也是管理员，用于验证禁止自批
	e.promoteAdmin(t, admin)
	reporter := e.register(t, "反馈提交者")

	workID := owner.createWork("审批作品", "site")
	v1 := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("审批 v1"))
	owner.publish(workID, v1["id"].(string))
	status, out, _ := owner.json(http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"}, nil)
	if status != http.StatusAccepted {
		t.Fatalf("首次公开期望 202，实际 %d %+v", status, out)
	}
	approvalID, _ := out["approvalId"].(string)
	if approvalID == "" {
		t.Fatalf("缺少 approvalId: %+v", out)
	}
	// 发起人不能自批。
	selfStatus, selfOut, _ := owner.json(http.MethodPost, "/api/approvals/"+approvalID+"/approve", map[string]any{"reason": "自批"}, nil)
	if selfStatus != http.StatusForbidden {
		t.Fatalf("自批期望 403，实际 %d %+v", selfStatus, selfOut)
	}
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/approvals/"+approvalID+"/approve", map[string]any{"reason": "批准首次公开"})
	// 审批只能消费一次。
	secondStatus, secondOut, _ := admin.json(http.MethodPost, "/api/approvals/"+approvalID+"/approve", map[string]any{"reason": "重复"}, nil)
	if secondStatus != http.StatusConflict {
		t.Fatalf("重复批准期望 409，实际 %d %+v", secondStatus, secondOut)
	}
	// 工作已公开。
	anon := e.newClient()
	anon.t = t
	if status, _ := anon.getWork(workID, ""); status != http.StatusOK {
		t.Fatalf("批准后公开读取失败: %d", status)
	}
	// 拒绝路径。
	work2 := owner.createWork("拒绝审批作品", "site")
	v21 := owner.createVersion(work2, "v1.0.0", "index.html", htmlDoc("拒绝 v1"))
	owner.publish(work2, v21["id"].(string))
	out = owner.mustStatus(http.StatusAccepted, http.MethodPatch, "/api/works/"+work2, map[string]any{"visibility": "public"})
	apr2 := out["approvalId"].(string)
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/approvals/"+apr2+"/deny", map[string]any{"reason": "不符合公开条件"})
	status, denyOut, _ := admin.json(http.MethodPost, "/api/approvals/"+apr2+"/approve", map[string]any{"reason": "试图批准已拒绝"}, nil)
	if status != http.StatusConflict {
		t.Fatalf("批准已拒绝审批期望 409，实际 %d %+v", status, denyOut)
	}
	// 过期审批。
	work3 := owner.createWork("过期审批作品", "site")
	v31 := owner.createVersion(work3, "v1.0.0", "index.html", htmlDoc("过期 v1"))
	owner.publish(work3, v31["id"].(string))
	out = owner.mustStatus(http.StatusAccepted, http.MethodPatch, "/api/works/"+work3, map[string]any{"visibility": "public"})
	apr3 := out["approvalId"].(string)
	if _, err := e.store.Pool.Exec(context.Background(), `update approvals set expires_at=now()-interval '1 minute' where id=$1`, apr3); err != nil {
		t.Fatal(err)
	}
	status, expiredOut, _ := admin.json(http.MethodPost, "/api/approvals/"+apr3+"/approve", map[string]any{"reason": "过期"}, nil)
	if status != http.StatusConflict {
		t.Fatalf("过期审批期望 409，实际 %d %+v", status, expiredOut)
	}
	if code, _ := expiredOut["error"].(map[string]any)["code"].(string); code != "approval_expired" {
		t.Fatalf("错误码期望 approval_expired，实际 %v", code)
	}
	// 反馈闭环：提交→跟进→修复版必须更晚发布→解决→提交者可见说明。
	reporter.mustStatus(http.StatusCreated, http.MethodPost, "/api/works/"+workID+"/feedback", map[string]any{
		"versionId": v1["id"], "kind": "quality", "title": "集成测试反馈",
		"expected": "返回空列表", "actual": "返回错误", "environment": "test",
	})
	// 找到反馈 ID（通过提交者列表）。
	var feedbackID string
	list := reporter.mustStatus(http.StatusOK, http.MethodGet, "/api/me/feedback", nil)
	for _, item := range list["items"].([]any) {
		if m, ok := item.(map[string]any); ok && m["title"] == "集成测试反馈" {
			feedbackID, _ = m["id"].(string)
		}
	}
	if feedbackID == "" {
		t.Fatalf("缺少反馈 ID: %+v", list)
	}
	// 未 track 不能直接 resolve。
	owner.mustStatus(http.StatusConflict, http.MethodPost, "/api/feedback/"+feedbackID+"/resolve", map[string]any{"explanation": "未跟进", "fixedVersionId": v1["id"]})
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/feedback/"+feedbackID+"/track", map[string]any{})
	// 同一版本不能作为修复版。
	owner.mustStatus(http.StatusConflict, http.MethodPost, "/api/feedback/"+feedbackID+"/resolve", map[string]any{
		"explanation": "同版修复", "fixedVersionId": v1["id"],
	})
	v2 := owner.createVersion(workID, "v1.1.0", "index.html", htmlDoc("审批 v2"))
	owner.publish(workID, v2["id"].(string))
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/feedback/"+feedbackID+"/resolve", map[string]any{
		"explanation": "v1.1.0 已修复", "fixedVersionId": v2["id"],
	})
	status, fbOut, _ := reporter.json(http.MethodGet, "/api/feedback/"+feedbackID, nil, nil)
	if status != http.StatusOK || fbOut["status"] != "resolved" {
		t.Fatalf("提交者读取状态失败: %d %+v", status, fbOut)
	}
	if fbOut["internalReason"] != nil {
		t.Fatalf("提交者不应看到内部理由: %+v", fbOut)
	}
	res, _ := fbOut["resolution"].(map[string]any)
	if res == nil || res["fixedVersion"] == nil {
		t.Fatalf("解决说明缺少修复版: %+v", fbOut)
	}
}

func TestPermissionsForkAndTickets(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "作品所有者")
	admin := e.register(t, "管理员")
	e.promoteAdmin(t, admin)
	forker := e.register(t, "Fork 用户")
	anon := e.newClient()
	anon.t = t

	workID := owner.createWork("Fork 与票据作品", "site")
	v1 := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("fp v1"))
	e.publishPublic(t, owner, admin, workID, v1["id"].(string))
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"allowFork": true})

	// Fork 为独立私有作品。
	status, forkOut, _ := forker.json(http.MethodPost, "/api/works/"+workID+"/versions/"+v1["id"].(string)+"/fork", map[string]any{}, nil)
	if status != http.StatusCreated {
		t.Fatalf("Fork 失败: %d %+v", status, forkOut)
	}
	forkWork, _ := forkOut["work"].(map[string]any)
	forkID, _ := forkWork["id"].(string)
	if forkWork["visibility"] != "private" || forkWork["forkedFrom"] == nil {
		t.Fatalf("Fork 应为独立私有并带来源: %+v", forkWork)
	}
	if status, _ := anon.getWork(forkID, ""); status != http.StatusNotFound {
		t.Fatalf("匿名读取私有 Fork 期望 404，实际 %d", status)
	}
	if status, _ := forker.getWork(forkID, ""); status != http.StatusOK {
		t.Fatalf("所有者读取 Fork 期望 200，实际 %d", status)
	}
	if status, _ := admin.getWork(forkID, ""); status != http.StatusNotFound {
		t.Fatalf("管理员不应借管理身份读私有作品，期望 404，实际 %d", status)
	}
	// 私有作品拒绝。
	privateID := owner.createWork("私有拒绝作品", "site")
	privateV := owner.createVersion(privateID, "v1.0.0", "index.html", htmlDoc("private"))
	owner.publish(privateID, privateV["id"].(string))
	if status, _ := forker.getWork(privateID, ""); status != http.StatusNotFound {
		t.Fatalf("非所有者读取私有作品期望 404，实际 %d", status)
	}
	// 预览票据与下载票据。
	status, pvOut, _ := anon.json(http.MethodPost, "/api/works/"+workID+"/versions/"+v1["id"].(string)+"/preview-ticket", map[string]any{}, nil)
	if status != http.StatusOK {
		t.Fatalf("匿名申请公开预览票据失败: %d %+v", status, pvOut)
	}
	previewURLStr := pvOut["url"].(string)
	resp, err := http.Get(previewURLStr)
	if err != nil {
		t.Fatalf("预览请求失败: %v", err)
	}
	pvBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "sandbox allow-scripts") {
		t.Fatalf("预览响应不合规: %d headers=%v body=%s", resp.StatusCode, resp.Header, pvBody)
	}
	if resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("预览缓存/CORS 头不合规: %v", resp.Header)
	}
	status, dlOut, _ := anon.json(http.MethodPost, "/api/works/"+workID+"/versions/"+v1["id"].(string)+"/download-ticket", map[string]any{}, nil)
	if status != http.StatusOK {
		t.Fatalf("下载票据失败: %d %+v", status, dlOut)
	}
	downloadURL := dlOut["url"].(string)
	status, _, data := anon.do(http.MethodGet, downloadURL, nil, "", nil)
	if status != http.StatusOK || len(data) == 0 {
		t.Fatalf("下载票据读取失败: %d len=%d", status, len(data))
	}
	// 票据过期。
	status, pv2, _ := anon.json(http.MethodPost, "/api/works/"+workID+"/versions/"+v1["id"].(string)+"/preview-ticket", map[string]any{}, nil)
	if status != http.StatusOK {
		t.Fatalf("第二张预览票据失败: %d", status)
	}
	if _, err := e.store.Pool.Exec(context.Background(), `update preview_tickets set expires_at=now()-interval '1 minute' where token_hash=$1`, shaHexToken(pv2["url"].(string))); err != nil {
		t.Fatal(err)
	}
	resp2, _ := http.Get(pv2["url"].(string))
	if resp2.StatusCode != http.StatusNotFound {
		t.Fatalf("过期预览票据期望 404，实际 %d", resp2.StatusCode)
	}
	resp2.Body.Close()
	// 转私后旧票据立即失效。
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "private"})
	resp3, _ := http.Get(previewURLStr)
	if resp3.StatusCode != http.StatusNotFound {
		t.Fatalf("转私后旧预览票据期望 404，实际 %d", resp3.StatusCode)
	}
	resp3.Body.Close()
	if status, _, _ := anon.do(http.MethodGet, downloadURL, nil, "", nil); status != http.StatusNotFound {
		t.Fatalf("转私后旧下载票据期望 404，实际 %d", status)
	}
}

func shaHexToken(previewURLStr string) string {
	u, _ := url.Parse(previewURLStr)
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 {
		return ""
	}
	sum := sha256.Sum256([]byte(parts[1]))
	return hex.EncodeToString(sum[:])
}

func TestIdempotencyAuditAndAccountDisable(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "幂等用户")
	body := map[string]any{"title": "幂等作品", "kind": "site", "summary": "同 key 同体"}
	headers := map[string]string{"Idempotency-Key": "it-idem-key-0001"}
	status, first, _ := owner.json(http.MethodPost, "/api/works", body, headers)
	if status != http.StatusCreated {
		t.Fatalf("首次创建失败: %d %+v", status, first)
	}
	firstID := first["id"].(string)
	status, replay, hdr := owner.json(http.MethodPost, "/api/works", body, headers)
	if status != http.StatusCreated || replay["id"] != firstID || hdr.Get("Idempotent-Replayed") != "true" {
		t.Fatalf("幂等重放失败: %d id=%v replay=%v", status, replay["id"], hdr.Get("Idempotent-Replayed"))
	}
	// 重放不得重复写成功审计。
	if n := countAudit(t, e, "work.create", firstID); n != 1 {
		t.Fatalf("幂等重放写入 %d 条成功审计，期望 1", n)
	}
	status, conflict, _ := owner.json(http.MethodPost, "/api/works", map[string]any{"title": "不同体", "kind": "site"}, headers)
	if status != http.StatusConflict {
		t.Fatalf("同 key 不同体期望 409，实际 %d %+v", status, conflict)
	}
	// 成员越权动作写 denied 审计。
	admin := e.register(t, "管理员")
	e.promoteAdmin(t, admin)
	status, denied, _ := owner.json(http.MethodPost, "/api/admin/works/"+firstID+"/feature", map[string]any{"featured": true, "reason": "越权"}, nil)
	if status != http.StatusForbidden {
		t.Fatalf("成员精选期望 403，实际 %d %+v", status, denied)
	}
	var deniedCount int
	_ = e.store.Pool.QueryRow(context.Background(),
		`select count(*) from audit where action='work.feature' and target_id=$1 and result='denied'`, firstID).Scan(&deniedCount)
	if deniedCount != 1 {
		t.Fatalf("denied 审计数量期望 1，实际 %d", deniedCount)
	}
	// 最后一名应急管理员保护。
	status, lastAdminOut, _ := admin.json(http.MethodPost, "/api/admin/members/"+admin.userID+"/disable", map[string]any{"reason": "自锁"}, nil)
	if status != http.StatusConflict {
		t.Fatalf("停用最后管理员期望 409，实际 %d %+v", status, lastAdminOut)
	}
	// 禁用普通成员：会话立即失效、登录返回 account_disabled。
	target := e.register(t, "将被禁用")
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/members/"+target.userID+"/disable", map[string]any{"reason": "测试禁用"})
	status, _, _ = target.json(http.MethodGet, "/api/me", nil, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("禁用后旧会话期望 401，实际 %d", status)
	}
	fresh := e.newClient()
	fresh.t = t
	status, loginOut, _ := fresh.json(http.MethodPost, "/api/auth/login", map[string]any{"username": target.username, "password": "integration-pass-123"}, nil)
	if status != http.StatusForbidden {
		t.Fatalf("禁用账号登录期望 403，实际 %d %+v", status, loginOut)
	}
}

func TestOAuthPKCERefreshRevokeAndMCP(t *testing.T) {
	e := getEnv(t)
	user := e.register(t, "OAuth 用户")
	redirect := "http://127.0.0.1:53682/callback"
	access, refresh, clientID := oauthFlow(t, user, redirect)
	_ = refresh
	_ = clientID
	// MCP 初始化 + 工具列表。
	initStatus, initOut, headers := mcpPost(t, e.origin, access, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": "2026-07-28"},
	})
	if initStatus != http.StatusOK || initOut["result"] == nil {
		t.Fatalf("MCP initialize 失败: %d %+v", initStatus, initOut)
	}
	_ = headers
	toolsStatus, toolsOut, _ := mcpPost(t, e.origin, access, map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list"})
	if toolsStatus != http.StatusOK {
		t.Fatalf("tools/list 失败: %d", toolsStatus)
	}
	tools := toolsOut["result"].(map[string]any)["tools"].([]any)
	if len(tools) < 30 {
		t.Fatalf("工具数量不足: %d", len(tools))
	}
	// 成员 token 调用治理工具返回 403 + insufficient_scope。
	denyStatus, _, denyHeaders := mcpPost(t, e.origin, access, map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "tools/call",
		"params": map[string]any{"name": "yaji_search_audit", "arguments": map[string]any{"q": "x"}},
	})
	if denyStatus != http.StatusForbidden || !strings.Contains(denyHeaders.Get("WWW-Authenticate"), "insufficient_scope") {
		t.Fatalf("scope 不足期望 403+insufficient_scope，实际 %d %q", denyStatus, denyHeaders.Get("WWW-Authenticate"))
	}
	// 刷新 token；旧 refresh 重放应撤销整个 family。
	newAccess, _, _ := refreshToken(t, e.origin, clientID, refresh)
	if newAccess == "" {
		t.Fatal("refresh 未返回新 access token")
	}
	reuseStatus, _, _ := postForm(t, e.origin, "/oauth/token", url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {clientID},
	})
	if reuseStatus != http.StatusBadRequest {
		t.Fatalf("旧 refresh 重放期望 400，实际 %d", reuseStatus)
	}
	oldFamilyStatus, _, _ := mcpPost(t, e.origin, newAccess, map[string]any{"jsonrpc": "2.0", "id": 4, "method": "ping"})
	if oldFamilyStatus != http.StatusUnauthorized {
		t.Fatalf("family 撤销后 access 期望 401，实际 %d", oldFamilyStatus)
	}
	// 重新授权并 revoke。
	access2, refresh2, client2 := oauthFlow(t, user, redirect)
	revokeStatus, _, _ := postForm(t, e.origin, "/oauth/revoke", url.Values{"token": {access2}, "client_id": {client2}})
	if revokeStatus != http.StatusOK {
		t.Fatalf("revoke 失败: %d", revokeStatus)
	}
	revokedStatus, _, _ := mcpPost(t, e.origin, access2, map[string]any{"jsonrpc": "2.0", "id": 5, "method": "ping"})
	if revokedStatus != http.StatusUnauthorized {
		t.Fatalf("撤销后 access 期望 401，实际 %d", revokedStatus)
	}
	_ = refresh2
}

func oauthFlow(t *testing.T, c *testClient, redirect string) (access, refresh, clientID string) {
	t.Helper()
	status, regOut, _ := c.json(http.MethodPost, "/oauth/register", map[string]any{
		"client_name": "integration", "redirect_uris": []string{redirect}, "token_endpoint_auth_method": "none",
	}, nil)
	if status != http.StatusCreated {
		t.Fatalf("OAuth 注册失败: %d %+v", status, regOut)
	}
	clientID = regOut["client_id"].(string)
	verifier := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("a", 43)))
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	state := "integration-state"
	query := url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect},
		"state": {state}, "code_challenge": {challenge}, "code_challenge_method": {"S256"},
		"scope": {"yaji:read yaji:social yaji:feedback yaji:publish"},
	}
	status, _, body := c.do(http.MethodGet, "/oauth/authorize?"+query.Encode(), nil, "", nil)
	if status != http.StatusOK {
		t.Fatalf("授权页失败: %d", status)
	}
	m := regexp.MustCompile(`name="state_token" value="([^"]+)"`).FindSubmatch(body)
	if m == nil {
		t.Fatalf("授权页缺少 state_token")
	}
	form := url.Values{"state_token": {string(m[1])}, "decision": {"approve"}}
	status, headers, _ := c.do(http.MethodPost, "/oauth/authorize", []byte(form.Encode()), "application/x-www-form-urlencoded", nil)
	if status != http.StatusFound {
		t.Fatalf("授权提交期望 302，实际 %d", status)
	}
	loc, _ := url.Parse(headers.Get("Location"))
	code := loc.Query().Get("code")
	if code == "" {
		t.Fatalf("授权回调缺少 code: %s", headers.Get("Location"))
	}
	status, tokenOut, _ := postForm(t, c.base, "/oauth/token", url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect},
		"client_id": {clientID}, "code_verifier": {verifier},
	})
	if status != http.StatusOK {
		t.Fatalf("token 交换失败: %d %+v", status, tokenOut)
	}
	access, _ = tokenOut["access_token"].(string)
	refresh, _ = tokenOut["refresh_token"].(string)
	if access == "" || refresh == "" {
		t.Fatalf("token 响应缺少 access/refresh: %+v", tokenOut)
	}
	return access, refresh, clientID
}

func refreshToken(t *testing.T, origin, clientID, refresh string) (string, string, map[string]any) {
	t.Helper()
	status, out, _ := postForm(t, origin, "/oauth/token", url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {clientID},
	})
	if status != http.StatusOK {
		t.Fatalf("refresh 失败: %d %+v", status, out)
	}
	return out["access_token"].(string), out["refresh_token"].(string), out
}

func postForm(t *testing.T, origin, path string, vals url.Values) (int, map[string]any, http.Header) {
	t.Helper()
	resp, err := http.PostForm(origin+path, vals)
	if err != nil {
		t.Fatalf("POST %s 失败: %v", path, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(data, &out)
	return resp.StatusCode, out, resp.Header
}

func mcpPost(t *testing.T, origin, token string, payload map[string]any) (int, map[string]any, http.Header) {
	t.Helper()
	body, _ := json.Marshal(payload)
	req, _ := http.NewRequest(http.MethodPost, origin+"/mcp", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("MCP 请求失败: %v", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(data, &out)
	return resp.StatusCode, out, resp.Header
}

func TestGitImportFileRepo(t *testing.T) {
	e := getEnv(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("需要 git 命令，跳过 Git 导入集成测试")
	}
	owner := e.register(t, "Git 导入用户")
	repo := t.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	runGit("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "index.html"), htmlDoc("git v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-q", "-m", "init")
	workID := owner.createWork("Git 导入作品", "site")
	repoURL := "file://" + filepath.ToSlash(repo)
	status, out, _ := owner.json(http.MethodPost, "/api/works/"+workID+"/git-import", map[string]any{
		"url": repoURL, "ref": "main", "semver": "v1.0.0", "notes": "从本地 Git 导入",
	}, nil)
	if status != http.StatusCreated {
		t.Fatalf("Git 导入失败: %d %+v", status, out)
	}
	version := out["version"].(map[string]any)
	if version["status"] != "ready" {
		t.Fatalf("Git 导入应生成 ready 版本: %+v", version)
	}
	commit, _ := out["commit"].(string)
	if len(commit) != 40 {
		t.Fatalf("commit 解析错误: %s", commit)
	}
	var jobStatus string
	if err := e.store.Pool.QueryRow(context.Background(), `select status from jobs where id=$1`, out["jobId"]).Scan(&jobStatus); err != nil || jobStatus != "succeeded" {
		t.Fatalf("作业记录错误: %s %v", jobStatus, err)
	}
	// 未配置 host 的 https 来源拒绝。
	status, badOut, _ := owner.json(http.MethodPost, "/api/works/"+workID+"/git-import", map[string]any{
		"url": "https://evil.example.com/repo.git", "ref": "main", "semver": "v1.0.1",
	}, nil)
	if status != http.StatusBadRequest {
		t.Fatalf("不在白名单的 Git host 期望 400，实际 %d %+v", status, badOut)
	}
}

// ---------- 未使用但保留：避免未来集成测试扩展时重复造轮子 ----------

func mustJSONBody(t *testing.T, s string) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		t.Fatalf("JSON 解析失败: %v", err)
	}
	return out
}

var _ = context.Background
var _ = mustJSONBody
var _ = db.ErrNotFound
