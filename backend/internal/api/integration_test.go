package api_test

import (
	"bytes"
	"context"
	cryptorand "crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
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
	"strings"
	"sync"
	"testing"
	"time"

	"yaji/internal/api"
	"yaji/internal/app"
	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/ids"
	"yaji/internal/legaldoc"
	"yaji/internal/preview"
	"yaji/internal/registry"
	"yaji/internal/storage"
	"yaji/internal/workstate"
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
	op          *testProvider
	store       *db.Store
	blob        *storage.S3
	cfg         *config.Config
	srv         *api.Server
	apiServer   *httptest.Server
	preview     *httptest.Server
	origin      string
	previewBase string
}

func getEnv(t *testing.T) *testEnv {
	t.Helper()
	if os.Getenv("YAJI_DISABLE_INTEGRATION") == "1" {
		t.Skip("verify 门禁禁止集成测试（YAJI_DISABLE_INTEGRATION=1；集成请用 scripts/test-integration.sh 隔离栈）")
	}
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
		WebDist: "web/dist", InstanceID: "yaji-m2-browser-" + ids.HexToken(6), Mode: "intranet",
		PreviewEnabled: true, GitAllowFile: true, ApprovalTTL: 24 * time.Hour,
		SessionTTL: 30 * 24 * time.Hour, TicketTTL: 10 * time.Minute, UploadTTL: time.Hour, GitTimeout: 60 * time.Second,
		PublishReview: "auto", TakedownPublicStatus: "410",
		PublicOrigin: "http://127.0.0.1:1", PreviewBaseURL: "http://127.0.0.1:2",
	}
	previewSrv := preview.New(cfg, store, blob)
	pv := httptest.NewServer(previewSrv.Handler())
	cfg.PreviewBaseURL = pv.URL
	// 与 cmd/yajid 使用同一个生产入口装配：同一 MCPAuthenticator、路由、中间件与限流。
	application := app.Build(cfg, store, blob, nil)
	ts := httptest.NewUnstartedServer(application.Root)
	op := &testProvider{}
	cfg.CookieSecure = true
	if err := op.start(ts, application.API.Auth); err != nil {
		return nil, err
	}
	ts.StartTLS()
	application.RebindOrigin(ts.URL)
	return &testEnv{op: op, store: store, blob: blob, cfg: cfg, srv: application.API, apiServer: ts, preview: pv, origin: ts.URL, previewBase: pv.URL}, nil
}

func (e *testEnv) reset(t *testing.T) {
	t.Helper()
	_, err := e.store.Pool.Exec(context.Background(), `truncate table m5_streams,m5_key_uses,write_registrations,reviewed_steps,delegation_tokens,delegation_proofs,oidc_transactions,oauth_decisions,identity_events,revoked_platform_sessions,platform_subjects, sessions, oauth_codes, oauth_tokens, oauth_clients,
		notifications, issue_events, issue_label_links, issue_assignees, issue_comments, issue_labels, issues,
		reports, likes, bookmarks, user_follows, approvals, audit, operations, idempotency_keys, uploads,
		download_tickets, preview_tickets, jobs, version_evidence, analytics_job_state, work_stats_daily, work_version_stats_daily, work_stats_daily_referrers, work_stats_baseline, analytics_events, analytics_seen, work_versions, works, users restart identity cascade`)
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

// confirmVersionLegal 在版本 ready（未发布）阶段由作者显式确认协议/版权，
// 使 licenseSource=user，满足首次公开前的 legal 守卫。发布后法务不可变。
func (c *testClient) confirmVersionLegal(workID, versionID string) {
	c.t.Helper()
	out := c.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID+"/versions/"+versionID, map[string]any{
		"license":   map[string]any{"kind": "unspecified"},
		"copyright": map[string]any{"holder": "集成测试", "years": "2026", "notice": "© 2026 集成测试"},
	})
	version, _ := out["version"].(map[string]any)
	if required, _ := version["licenseConfirmationRequired"].(bool); required {
		c.confirmLicense(workID, versionID, "集成测试作者确认协议快照")
	}
}

// confirmLicense 记录作者对协议冲突/低置信度检测的确认（2–500 字理由）。
func (c *testClient) confirmLicense(workID, versionID, reason string) {
	c.t.Helper()
	status, out, _ := c.json(http.MethodPost,
		"/api/works/"+workID+"/versions/"+versionID+"/license-confirmation",
		map[string]any{"reason": reason}, nil)
	if status != http.StatusCreated && status != http.StatusOK {
		c.t.Fatalf("记录协议确认失败: 期望 201/200，实际 %d %+v", status, out)
	}
}

func (c *testClient) publish(workID, versionID string) map[string]any {
	c.t.Helper()
	out := c.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/versions/"+versionID+"/publish", map[string]any{})
	v, _ := out["version"].(map[string]any)
	return v
}

// publishPublic 默认 auto 模式首次公开：立即 200 返回 WorkCard，不产生审批（契约 §10.1）。
func (e *testEnv) publishPublic(t *testing.T, owner *testClient, admin *testClient, workID, versionID string) {
	t.Helper()
	_ = admin
	version := owner.publish(workID, versionID)
	confirmed := false
	if c, ok := version["licenseConfirmation"]; ok && c != nil {
		confirmed = true
	}
	if required, _ := version["licenseConfirmationRequired"].(bool); required && !confirmed {
		owner.confirmLicense(workID, versionID, "集成测试发布前确认协议")
	}
	out := owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"})
	if out["visibility"] != "public" {
		t.Fatalf("首次公开应立即生效: %+v", out)
	}
	if out["approvalId"] != nil {
		t.Fatalf("默认模式不应返回 approvalId: %+v", out)
	}
}

// versionHasDist 判断版本是否已生成确定性 tarball 的 dist 摘要。
// P1-06/task-8 接线前为 false；下载兑换相关断言在 tarball 接线后启用（task-17 复核）。
func versionHasDist(t *testing.T, c *testClient, workID, versionID string) bool {
	t.Helper()
	status, detail, _ := c.json(http.MethodGet, "/api/works/"+workID+"?version="+url.QueryEscape(versionID), nil, nil)
	if status != http.StatusOK {
		t.Fatalf("读取版本失败: %d", status)
	}
	version, _ := detail["version"].(map[string]any)
	if version == nil {
		return false
	}
	_, ok := version["dist"].(map[string]any)
	return ok
}

// setPublishReview 临时切换实例首次公开模式，用于 manual 审批用例。
func (e *testEnv) setPublishReview(t *testing.T, mode string) {
	t.Helper()
	old := e.cfg.PublishReview
	e.cfg.PublishReview = mode
	t.Cleanup(func() { e.cfg.PublishReview = old })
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

	// 固定版可取，摘要格式正确；旧 packageSha256 字段已删除。
	status, detail := anon.getWork(workID, "v1.0.0")
	if status != http.StatusOK {
		t.Fatalf("固定版读取失败: %d", status)
	}
	version := detail["version"].(map[string]any)
	digest, _ := version["digest"].(string)
	if !strings.HasPrefix(digest, "sha256:") {
		t.Fatalf("固定版摘要缺失: %+v", version)
	}
	if _, ok := version["packageSha256"]; ok {
		t.Fatalf("旧 packageSha256 字段应已删除: %+v", version)
	}
	// 无 version 跟随默认版本；显式空 version 不得回退。
	if status, _ := anon.getWork(workID, ""); status != http.StatusOK {
		t.Fatalf("无 version 参数应返回默认版: %d", status)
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
	// 发布 v1.1.0：SemVer 更高，自动成为默认/最新版本（默认放行，无人工推荐指针）。
	v2 := owner.createVersion(workID, "v1.1.0", "index.html", htmlDoc("v2"))
	pub := owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/versions/"+v2["id"].(string)+"/publish", map[string]any{})
	if pub["defaultVersionId"] != v2["id"] || pub["latestVersionId"] != v2["id"] {
		t.Fatalf("发布新正式版后指针应指向它: %+v", pub)
	}
	_, detail = anon.getWork(workID, "")
	if detail["version"].(map[string]any)["id"] != v2["id"] {
		t.Fatalf("默认版本应为更高 SemVer: %+v", detail["version"])
	}
	if status, _ := anon.getWork(workID, "v1.0.0"); status != http.StatusOK {
		t.Fatalf("旧固定版在发布新版后仍应可取: %d", status)
	}
	// 撤回旧版 v1.0.0：不是默认版，指针保持 v1.1.0。
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/versions/"+v1["id"].(string)+"/withdraw", map[string]any{"reason": "集成测试撤回"})
	_, detail = anon.getWork(workID, "")
	if detail["version"].(map[string]any)["id"] != v2["id"] {
		t.Fatalf("撤回非默认版不应改变默认指针: %+v", detail["version"])
	}
	if status, _ := anon.getWork(workID, "v1.0.0"); status != http.StatusNotFound {
		t.Fatalf("已撤回版对匿名应 404（不回退），实际 %d", status)
	}
	// 撤回默认版 v1.1.0：没有其他正式版，default 置空；固定链接仍 404。
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/versions/"+v2["id"].(string)+"/withdraw", map[string]any{"reason": "撤回默认版"})
	_, detail = anon.getWork(workID, "")
	if detail["version"] != nil {
		t.Fatalf("撤回默认版后应返回空版本，不回退: %+v", detail["version"])
	}
	if d := detail["work"].(map[string]any)["defaultVersionId"]; d != nil {
		t.Fatalf("没有正式版时 defaultVersionId 应为 null: %v", d)
	}
	// 重复撤回原状态、不报错。
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/versions/"+v2["id"].(string)+"/withdraw", map[string]any{"reason": "重复撤回"})
}

// TestDefaultPublishImmediateAndUnknownField 验证默认放行与严格 JSON 未知字段（§10.1）。
func TestDefaultPublishImmediateAndFieldRemoved(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "默认放行作者")
	workID := owner.createWork("默认放行作品", "site")
	v1 := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("p1"))
	owner.publish(workID, v1["id"].(string))
	out := owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"})
	if out["visibility"] != "public" || out["approvalId"] != nil {
		t.Fatalf("默认公开应即时生效且无审批: %+v", out)
	}
	// 首次公开同事务把 Issues 默认可见性置为 public（私有阶段强制 internal）。
	if issues, _ := out["issues"].(map[string]any); issues == nil || issues["visibility"] != "public" {
		t.Fatalf("首次公开后 issues.visibility 应为 public: %+v", out["issues"])
	}
	// 公开后立即出现在发现流。
	list := owner.mustStatus(http.StatusOK, http.MethodGet, "/api/works?limit=50", nil)
	found := false
	for _, item := range list["items"].([]any) {
		if item.(map[string]any)["id"] == workID {
			found = true
		}
	}
	if !found {
		t.Fatalf("公开作品应立即进入发现流: %+v", list["items"])
	}
	// 严架构清理：旧字段不再特殊识别，按严格 JSON 返回 400 unknown_field。
	for _, field := range []string{"recommendedVersionId", "visibleVersionId"} {
		status, body, _ := owner.json(http.MethodPatch, "/api/works/"+workID, map[string]any{field: "ver_x"}, nil)
		if status != http.StatusBadRequest {
			t.Fatalf("旧字段 %s 期望 400，实际 %d %+v", field, status, body)
		}
		if code := body["error"].(map[string]any)["code"]; code != "unknown_field" {
			t.Fatalf("旧字段 %s 期望 unknown_field，实际 %v", field, code)
		}
	}
}

// TestArchiveReadOnlyAndBookmark 验证归档只读、归档仍在发现流、作品级收藏（§3.4/§3.6）。
func TestArchiveReadOnlyAndBookmark(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "归档作者")
	viewer := e.register(t, "归档访客")
	workID := owner.createWork("归档只读作品", "site")
	v1 := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("arch v1"))
	owner.publish(workID, v1["id"].(string))
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"})

	// 归档成功返回 WorkCard，带 archived/state。
	archived := owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/archive", map[string]any{})
	if archived["archived"] != true || archived["state"] != "archived" {
		t.Fatalf("归档响应错误: %+v", archived)
	}
	// 归档后公开读仍 200。
	if status, detail := viewer.getWork(workID, ""); status != http.StatusOK || detail["work"].(map[string]any)["archived"] != true {
		t.Fatalf("归档作品公开读应 200 + archived: %d %+v", status, detail)
	}
	// 默认发现流包含归档作品；state=active 排除。
	list := viewer.mustStatus(http.StatusOK, http.MethodGet, "/api/works?limit=50", nil)
	found := false
	for _, item := range list["items"].([]any) {
		if item.(map[string]any)["id"] == workID {
			found = true
		}
	}
	if !found {
		t.Fatalf("默认发现流应包含归档作品（降权展示）")
	}
	activeList := viewer.mustStatus(http.StatusOK, http.MethodGet, "/api/works?state=active&limit=50", nil)
	for _, item := range activeList["items"].([]any) {
		if item.(map[string]any)["id"] == workID {
			t.Fatalf("state=active 不应包含归档作品")
		}
	}
	// 归档后写操作 409 work_archived。
	status, body, _ := owner.json(http.MethodPatch, "/api/works/"+workID, map[string]any{"summary": "改简介"}, nil)
	if status != http.StatusConflict || body["error"].(map[string]any)["code"] != "work_archived" {
		t.Fatalf("归档后编辑期望 409 work_archived，实际 %d %+v", status, body)
	}
	status, body, _ = owner.json(http.MethodPost, "/api/works/"+workID+"/versions/"+v1["id"].(string)+"/publish", map[string]any{}, nil)
	if status != http.StatusConflict || body["error"].(map[string]any)["code"] != "work_archived" {
		t.Fatalf("归档后发布期望 409 work_archived，实际 %d %+v", status, body)
	}
	// 归档不撤票据：已发布版本的下载/预览票据仍可签发。
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/versions/"+v1["id"].(string)+"/download-ticket", nil)
	// 作品级收藏：PUT 可省略 body；显式 versionId 返回 400 invalid。
	viewer.mustStatus(http.StatusOK, http.MethodPut, "/api/works/"+workID+"/bookmark", nil)
	status, body, _ = viewer.json(http.MethodPut, "/api/works/"+workID+"/bookmark", map[string]any{"versionId": v1["id"]}, nil)
	if status != http.StatusBadRequest || body["error"].(map[string]any)["code"] != "invalid" {
		t.Fatalf("显式 versionId 期望 400 invalid，实际 %d %+v", status, body)
	}
	bookmarks := viewer.mustStatus(http.StatusOK, http.MethodGet, "/api/me/bookmarks", nil)
	if len(bookmarks["items"].([]any)) != 1 {
		t.Fatalf("收藏列表应包含作品: %+v", bookmarks)
	}
	// 解档后恢复写操作。
	unarchived := owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/unarchive", map[string]any{})
	if unarchived["archived"] != false || unarchived["state"] != "active" {
		t.Fatalf("解档响应错误: %+v", unarchived)
	}
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"summary": "解档后可以改简介"})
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

// TestApprovalOneTimeExpiryAndFeedback 覆盖 manual 模式审批生命周期与 P2 举报闭环。
func TestApprovalOneTimeExpiryAndFeedback(t *testing.T) {
	e := getEnv(t)
	e.setPublishReview(t, "manual")
	owner := e.register(t, "审批发起人")
	admin := e.register(t, "审批管理员")
	e.promoteAdmin(t, owner) // 发起人也是管理员，用于验证禁止自批
	e.promoteAdmin(t, admin)
	reporter := e.register(t, "反馈提交者")

	workID := owner.createWork("审批作品", "site")
	v1 := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("审批 v1"))
	owner.confirmVersionLegal(workID, v1["id"].(string))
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
	owner.confirmVersionLegal(work2, v21["id"].(string))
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
	owner.confirmVersionLegal(work3, v31["id"].(string))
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
	// P2：旧 feedback 举报兜底路由整体删除；举报改走 /api/works/{workId}/reports。
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/works/" + workID + "/feedback"},
		{http.MethodGet, "/api/me/feedback"},
		{http.MethodPost, "/api/feedback/fb_missing/dismiss"},
	} {
		if status, _, _ := reporter.json(tc.method, tc.path, map[string]any{}, nil); status != http.StatusNotFound {
			t.Fatalf("旧 feedback 路由 %s %s 期望 404，实际 %d", tc.method, tc.path, status)
		}
	}
	report := reporter.mustStatus(http.StatusCreated, http.MethodPost, "/api/works/"+workID+"/reports", map[string]any{
		"versionId": v1["id"], "category": "other", "detail": "举报兜底保留：违规内容描述",
	})
	reportID := report["report"].(map[string]any)["id"].(string)
	// 提交者只能看到自己的举报状态，且响应不含 internalReason/reporter。
	myReports := reporter.mustStatus(http.StatusOK, http.MethodGet, "/api/me/reports", nil)
	if items := myReports["items"].([]any); len(items) != 1 {
		t.Fatalf("我提交的举报应 1 条: %+v", myReports)
	}
	// 管理员处置（dismissed 必须给 internalReason + resolution）。
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/reports/"+reportID+"/decide", map[string]any{
		"decision": "dismissed", "internalReason": "举报不成立", "resolution": "内容符合社区规范",
	})
	// 旧 quality track/resolve 路由仍不存在（负控）。
	for _, path := range []string{"/api/feedback/" + reportID + "/track", "/api/feedback/" + reportID + "/resolve"} {
		if status, _, _ := owner.json(http.MethodPost, path, map[string]any{}, nil); status != http.StatusNotFound {
			t.Fatalf("旧 quality 路由 %s 期望 404，实际 %d", path, status)
		}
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
	// 预览是 capability：policy 结论为 private,no-store + Vary（不再是裸 no-store）。
	if resp.Header.Get("Cache-Control") != "private, no-store" || resp.Header.Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("预览缓存/CORS 头不合规: %v", resp.Header)
	}
	if vary := resp.Header.Get("Vary"); !strings.Contains(vary, "Cookie") || !strings.Contains(vary, "Authorization") {
		t.Fatalf("预览响应 Vary 不合规: %q", vary)
	}
	hasDist := versionHasDist(t, anon, workID, v1["id"].(string))
	var downloadURL string
	if hasDist {
		status, dlOut, _ := anon.json(http.MethodPost, "/api/works/"+workID+"/versions/"+v1["id"].(string)+"/download-ticket", map[string]any{}, nil)
		if status != http.StatusOK {
			t.Fatalf("下载票据失败: %d %+v", status, dlOut)
		}
		downloadURL = dlOut["url"].(string)
		status, _, data := anon.do(http.MethodGet, downloadURL, nil, "", nil)
		if status != http.StatusOK || len(data) == 0 {
			t.Fatalf("下载票据读取失败: %d len=%d", status, len(data))
		}
	} else {
		t.Log("P1-06 确定性 tarball 尚未接线（task-8/task-17），跳过下载兑换断言")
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
	if hasDist {
		if status, _, _ := anon.do(http.MethodGet, downloadURL, nil, "", nil); status != http.StatusNotFound {
			t.Fatalf("转私后旧下载票据期望 404，实际 %d", status)
		}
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
	var sub string
	if err := e.store.QueryRow(context.Background(), "select subject::text from users where id=$1", target.userID).Scan(&sub); err != nil {
		t.Fatal(err)
	}
	status, _, loginOut := fresh.signIn("/api/auth/oidc/start", sub, "newdevice")
	if status != http.StatusForbidden {
		t.Fatalf("禁用账号登录期望 403，实际 %d %+v", status, loginOut)
	}
}

func TestOAuthPKCERefreshRevokeAndMCP(t *testing.T) {
	e := getEnv(t)
	user := e.register(t, "OAuth 用户")
	redirect := "http://127.0.0.1:53682/callback"
	access, refresh, clientID := oauthFlowMCP(t, user, redirect, "yaji:read yaji:social yaji:feedback yaji:publish")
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
	// 普通成员调用管理工具：角色拒绝是工具级 isError，不发 challenge。
	denyStatus, denyOut, denyHeaders := mcpPost(t, e.origin, access, map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "tools/call",
		"params": map[string]any{"name": "yaji_search_audit", "arguments": map[string]any{"q": "x"}},
	})
	if denyStatus != http.StatusOK || denyHeaders.Get("WWW-Authenticate") != "" {
		t.Fatalf("角色拒绝应为 200 且无 challenge，实际 %d %q", denyStatus, denyHeaders.Get("WWW-Authenticate"))
	}
	denyResult, _ := denyOut["result"].(map[string]any)
	if denyResult["isError"] != true {
		t.Fatalf("角色拒绝应 isError=true: %+v", denyOut)
	}
	// 可补授 scope（只读 token 调 publish 工具）仍返回 403 challenge。
	readToken, _, _ := oauthFlowMCPRequestable(t, user, redirect, "yaji:read yaji:social yaji:feedback yaji:publish", "yaji:read")
	scopeStatus, _, scopeHeaders := mcpPost(t, e.origin, readToken, map[string]any{
		"jsonrpc": "2.0", "id": 31, "method": "tools/call",
		"params": map[string]any{"name": "yaji_create_work", "arguments": map[string]any{"title": "x"}},
	})
	if scopeStatus != http.StatusForbidden || !strings.Contains(scopeHeaders.Get("WWW-Authenticate"), "insufficient_scope") {
		t.Fatalf("可补授 scope 期望 403 challenge，实际 %d %q", scopeStatus, scopeHeaders.Get("WWW-Authenticate"))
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
	access2, refresh2, client2 := oauthFlowMCP(t, user, redirect, "yaji:read yaji:social yaji:feedback yaji:publish")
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
	return oauthFlowScope(t, c, redirect, "yaji:read yaji:social yaji:feedback yaji:publish")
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
	if strings.HasPrefix(token, "ym5_") {
		req.Header.Set("MCP-Protocol-Version", "2025-06-18")
		req.Header.Set("Accept", "application/json, text/event-stream")
	}
	if strings.HasPrefix(token, "yd1_") || strings.HasPrefix(token, "yw4_") {
		req.Header.Set("MCP-Protocol-Version", "2025-06-18")
	}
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
	// Git 导入与 create_version 共用内容管线：类型/法务/确定性 tarball 均落库。
	if out["kind"] != "site" || out["kindStatus"] != "resolved" {
		t.Fatalf("Git 导入应解析作品类型: %+v", out)
	}
	dist, _ := version["dist"].(map[string]any)
	if dist == nil || !strings.HasPrefix(dist["sha256"].(string), "sha256:") || dist["format"] != "tgz-v1" {
		t.Fatalf("Git 导入应生成确定性 tarball dist: %+v", version)
	}
	if _, ok := version["license"].(map[string]any); !ok {
		t.Fatalf("Git 导入应写入协议快照: %+v", version)
	}
	if version["licenseSource"] == "" {
		t.Fatalf("Git 导入 licenseSource 不应为空: %+v", version)
	}
	// pending 作品经 Git 导入应自动解析类型（site: 根 index.html）。
	pendingID := owner.createWork("Git 无类型作品", "")
	status, pendingOut, _ := owner.json(http.MethodPost, "/api/works/"+pendingID+"/git-import", map[string]any{
		"url": repoURL, "ref": "main", "semver": "v1.0.0", "notes": "pending 自动识别",
	}, nil)
	if status != http.StatusCreated {
		t.Fatalf("pending 作品 Git 导入失败: %d %+v", status, pendingOut)
	}
	if pendingOut["kind"] != "site" || pendingOut["kindSource"] != "auto" {
		t.Fatalf("pending 作品 Git 导入应自动识别 site/auto: %+v", pendingOut)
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

// TestPublicRequiresPublishedVersion 验证公开完整性检查：没有已发布版本 → 409 no_published_version。
func TestPublicRequiresPublishedVersion(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "无版本作者")
	workID := owner.createWork("无版本作品", "site")
	status, body, _ := owner.json(http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"}, nil)
	if status != http.StatusConflict {
		t.Fatalf("无已发布版本公开期望 409，实际 %d %+v", status, body)
	}
	if code := body["error"].(map[string]any)["code"]; code != "no_published_version" {
		t.Fatalf("错误码期望 no_published_version，实际 %v", code)
	}
	// 只有 ready 版本仍不满足。
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("ready only"))
	status, body, _ = owner.json(http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"}, nil)
	if status != http.StatusConflict || body["error"].(map[string]any)["code"] != "no_published_version" {
		t.Fatalf("只有 ready 版本公开期望 no_published_version，实际 %d %+v", status, body)
	}
	_ = v
}

// TestManualPublishReturns202 验证 manual 模式仍返回 202 + approvalId（默认模式已由其它用例覆盖 200）。
func TestManualPublishReturns202(t *testing.T) {
	e := getEnv(t)
	e.setPublishReview(t, "manual")
	owner := e.register(t, "Manual 作者")
	admin := e.register(t, "Manual 管理员")
	e.promoteAdmin(t, admin)
	workID := owner.createWork("Manual 作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("manual"))
	owner.confirmVersionLegal(workID, v["id"].(string))
	owner.publish(workID, v["id"].(string))
	out := owner.mustStatus(http.StatusAccepted, http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"})
	approval, _ := out["approval"].(map[string]any)
	if out["approvalId"] == nil || approval == nil || approval["status"] != "pending" {
		t.Fatalf("manual 模式首次公开应 202 + pending approvalId: %+v", out)
	}
	if status, _ := owner.getWork(workID, ""); status != http.StatusOK {
		t.Fatalf("待审批作品作者仍应可读: %d", status)
	}
	aprID := out["approvalId"].(string)
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/approvals/"+aprID+"/approve", map[string]any{"reason": "集成测试批准 manual"})
	anon := e.newClient()
	anon.t = t
	if status, _ := anon.getWork(workID, ""); status != http.StatusOK {
		t.Fatalf("批准后公开读取失败: %d", status)
	}
}

// TestGovernanceTakedownRestoreAppeal 验证作品级下架/恢复/申诉主链路（§3.5、§10.6）。
func TestGovernanceTakedownRestoreAppeal(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "治理链路作者")
	admin := e.register(t, "治理链路管理员")
	e.promoteAdmin(t, admin)
	anon := e.newClient()
	anon.t = t

	workID := owner.createWork("治理链路作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("governance"))
	vID := v["id"].(string)
	e.publishPublic(t, owner, admin, workID, vID)

	// 下架：管理员直接生效，返回 actionId。
	takedown := admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/takedown", map[string]any{
		"category": "security", "internalReason": "集成测试安全下架理由不少于十个字", "publicNotice": "因安全原因下架",
	})
	actionID, _ := takedown["actionId"].(string)
	if actionID == "" || takedown["state"] != "taken_down" {
		t.Fatalf("下架响应缺少 actionId/state: %+v", takedown)
	}
	// 公开面 410（默认配置）；发现流移除；owner 仍可读；票据签发拒绝。
	if status, body, _ := anon.json(http.MethodGet, "/api/works/"+workID, nil, nil); status != http.StatusGone {
		t.Fatalf("下架作品匿名读期望 410，实际 %d %+v", status, body)
	}
	list := anon.mustStatus(http.StatusOK, http.MethodGet, "/api/works?limit=50", nil)
	for _, item := range list["items"].([]any) {
		if item.(map[string]any)["id"] == workID {
			t.Fatalf("下架作品不应出现在发现流")
		}
	}
	ownerDetail := owner.mustStatus(http.StatusOK, http.MethodGet, "/api/works/"+workID, nil)
	if ownerDetail["work"].(map[string]any)["state"] != "taken_down" {
		t.Fatalf("owner 应能看到下架状态: %+v", ownerDetail["work"])
	}
	for _, actor := range []*testClient{anon, owner} {
		status, body, _ := actor.json(http.MethodPost, "/api/works/"+workID+"/versions/"+vID+"/download-ticket", map[string]any{}, nil)
		if status != http.StatusGone || body["error"].(map[string]any)["code"] != "work_taken_down" {
			t.Fatalf("下架作品票据签发期望 410 work_taken_down，实际 %d %+v", status, body)
		}
	}
	// 申诉：30 天内、仅 owner；不自动恢复。
	owner.mustStatus(http.StatusCreated, http.MethodPost, "/api/works/"+workID+"/appeals", map[string]any{
		"message": "集成测试申诉说明不少于十个字符",
	})
	appeals := owner.mustStatus(http.StatusOK, http.MethodGet, "/api/me/appeals", nil)
	if len(appeals["items"].([]any)) != 1 {
		t.Fatalf("我的申诉应有 1 条: %+v", appeals)
	}
	mod := owner.mustStatus(http.StatusOK, http.MethodGet, "/api/works/"+workID+"/moderation", nil)
	if mod["state"] != "taken_down" || mod["canAppeal"] != false {
		t.Fatalf("治理摘要状态或 canAppeal 错误: %+v", mod)
	}
	if action, ok := mod["action"].(map[string]any); ok {
		if _, leaked := action["reasonInternal"]; leaked {
			t.Fatalf("P1-03：作者治理摘要不得返回内部理由: %+v", action)
		}
		if action["reasonPublic"] == nil {
			t.Fatalf("P1-03：作者治理摘要应返回公开理由: %+v", action)
		}
	}
	if adminMod := admin.mustStatus(http.StatusOK, http.MethodGet, "/api/works/"+workID+"/moderation", nil); true {
		if action, ok := adminMod["action"].(map[string]any); !ok || action["reasonInternal"] == nil {
			t.Fatalf("P1-03：管理员治理读应返回内部理由: %+v", adminMod)
		}
	}
	if status, _, _ := anon.json(http.MethodGet, "/api/works/"+workID+"/moderation", nil, nil); status != http.StatusNotFound {
		t.Fatalf("匿名读治理摘要期望 404，实际 %d", status)
	}
	// 管理员恢复：回到原 visible + archived 状态（此处原为公开未归档）。
	restored := admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/restore", map[string]any{
		"actionId": actionID, "internalReason": "集成测试恢复理由",
	})
	if restored["state"] != "active" || restored["visibility"] != "public" {
		t.Fatalf("恢复后应回到原公开活跃状态: %+v", restored)
	}
	if status, _ := anon.getWork(workID, ""); status != http.StatusOK {
		t.Fatalf("恢复后匿名读应 200，实际 %d", status)
	}
	// 下架 404 配置变体。
	e.cfg.TakedownPublicStatus = "404"
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/takedown", map[string]any{
		"category": "privacy", "internalReason": "集成测试隐私下架理由不少于十个字",
	})
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/restore", map[string]any{
		"internalReason": "集成测试恢复理由",
	})
	if status, _, _ := anon.json(http.MethodGet, "/api/works/"+workID, nil, nil); status != http.StatusOK {
		t.Fatalf("恢复后匿名读应 200，实际 %d", status)
	}
	e.cfg.TakedownPublicStatus = ""
	// 非管理员不能下架。
	owner.mustStatus(http.StatusForbidden, http.MethodPost, "/api/admin/works/"+workID+"/takedown", map[string]any{
		"category": "other", "internalReason": "越权下架理由不少于十个字",
	})
}

// TestVersionQuarantineAndRestore 验证单版隔离/恢复：只允许 published、恢复回 published、指针重算、票据拒绝。
func TestVersionQuarantineAndRestore(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "隔离作者")
	admin := e.register(t, "隔离管理员")
	e.promoteAdmin(t, admin)
	anon := e.newClient()
	anon.t = t

	workID := owner.createWork("隔离作品", "site")
	v1 := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("q v1"))
	e.publishPublic(t, owner, admin, workID, v1["id"].(string))
	v2 := owner.createVersion(workID, "v2.0.0", "index.html", htmlDoc("q v2"))
	owner.publish(workID, v2["id"].(string))
	v2ID := v2["id"].(string)

	quarantined := admin.mustStatus(http.StatusOK, http.MethodPost,
		"/api/admin/works/"+workID+"/versions/"+v2ID+"/takedown", map[string]any{
			"category": "malware", "internalReason": "集成测试恶意软件隔离理由",
		})
	if quarantined["status"] != "quarantined" {
		t.Fatalf("单版隔离状态错误: %+v", quarantined)
	}
	actionID, _ := quarantined["actionId"].(string)
	if actionID == "" {
		t.Fatalf("隔离响应缺少 actionId: %+v", quarantined)
	}
	// 隔离默认版后指针回退到 v1.0.0。
	if quarantined["defaultVersionId"] != v1["id"] {
		t.Fatalf("隔离默认版后指针应回退: %+v", quarantined)
	}
	// 公开固定链接 404；owner 可读文件清单；owner 票据 409 work_quarantined。
	if status, _ := anon.getWork(workID, "v2.0.0"); status != http.StatusNotFound {
		t.Fatalf("隔离版本固定链接期望 404，实际 %d", status)
	}
	owner.mustStatus(http.StatusOK, http.MethodGet, "/api/works/"+workID+"/versions/"+v2ID+"/files", nil)
	status, body, _ := owner.json(http.MethodPost, "/api/works/"+workID+"/versions/"+v2ID+"/download-ticket", map[string]any{}, nil)
	if status != http.StatusConflict || body["error"].(map[string]any)["code"] != "work_quarantined" {
		t.Fatalf("隔离版本票据期望 409 work_quarantined，实际 %d %+v", status, body)
	}
	// 管理端治理列表包含 actionId。
	mod := admin.mustStatus(http.StatusOK, http.MethodGet, "/api/admin/moderation", nil)
	found := false
	for _, raw := range mod["quarantined"].([]any) {
		item := raw.(map[string]any)
		if item["versionId"] == v2ID {
			found = item["actionId"] == actionID && item["category"] == "malware"
		}
	}
	if !found {
		t.Fatalf("admin moderation 隔离条目缺少 actionId/category: %+v", mod["quarantined"])
	}
	// 恢复：quarantined→published 并重算指针。
	restored := admin.mustStatus(http.StatusOK, http.MethodPost,
		"/api/admin/works/"+workID+"/versions/"+v2ID+"/restore", map[string]any{
			"actionId": actionID, "internalReason": "集成测试恢复版本理由",
		})
	if restored["status"] != "published" || restored["defaultVersionId"] != v2ID {
		t.Fatalf("恢复隔离版本后应 published 并成为默认版: %+v", restored)
	}
	if status, _ := anon.getWork(workID, "v2.0.0"); status != http.StatusOK {
		t.Fatalf("恢复后固定版本应可读，实际 %d", status)
	}
	// withdrawn 版本不可恢复（D-02）。
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/versions/"+v1["id"].(string)+"/withdraw", map[string]any{"reason": "撤回旧版"})
	status, body, _ = admin.json(http.MethodPost, "/api/admin/works/"+workID+"/versions/"+v1["id"].(string)+"/restore", map[string]any{
		"internalReason": "尝试恢复撤回版本",
	}, nil)
	if status != http.StatusConflict {
		t.Fatalf("恢复 withdrawn 版本期望 409，实际 %d %+v", status, body)
	}
}

// TestReportsAllowedWhenArchivedAndIssueWritesBlocked 验证 P2 归档语义：
// 归档作品只读——新建 Issue 等写操作 409 work_archived，但举报仍允许（§2.1/§2.2）。
func TestReportsAllowedWhenArchivedAndIssueWritesBlocked(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "归档语义作者")
	reporter := e.register(t, "归档语义提交者")
	workID := owner.createWork("归档语义作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("report archive"))
	owner.publish(workID, v["id"].(string))
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"})
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/archive", map[string]any{})
	// 归档后新建 Issue 必须 409 work_archived。
	status, body, _ := reporter.json(http.MethodPost, "/api/works/"+workID+"/issues", map[string]any{
		"title": "归档后 Issue", "body": "不应创建",
	}, nil)
	if status != http.StatusConflict || body["error"].(map[string]any)["code"] != "work_archived" {
		t.Fatalf("归档后新建 Issue 期望 409 work_archived，实际 %d %+v", status, body)
	}
	// 归档作品仍允许举报（治理通道不因归档关闭）。
	report := reporter.mustStatus(http.StatusCreated, http.MethodPost, "/api/works/"+workID+"/reports", map[string]any{
		"versionId": v["id"], "category": "other", "detail": "归档作品仍允许举报的说明",
	})
	if report["report"].(map[string]any)["status"] != "open" {
		t.Fatalf("归档作品举报应创建为 open: %+v", report)
	}
}

// TestGovernanceNegativeGuards 覆盖 reviewer 要求的负向断言与数据一致性（D-02、D-07）。
func TestGovernanceNegativeGuards(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "负向断言作者")
	admin := e.register(t, "负向断言管理员")
	e.promoteAdmin(t, admin)
	stranger := e.register(t, "负向断言路人")
	anon := e.newClient()
	anon.t = t

	// (1) withdrawn 版本不可恢复（D-02）：withdraw 后 restore 期望 409。
	workA := owner.createWork("不可复活作品", "site")
	vA1 := owner.createVersion(workA, "v1.0.0", "index.html", htmlDoc("nw v1"))
	e.publishPublic(t, owner, admin, workA, vA1["id"].(string))
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workA+"/versions/"+vA1["id"].(string)+"/withdraw",
		map[string]any{"reason": "负向断言撤回"})
	status, body, _ := admin.json(http.MethodPost, "/api/admin/works/"+workA+"/versions/"+vA1["id"].(string)+"/restore",
		map[string]any{"internalReason": "尝试恢复撤回版本"}, nil)
	if status != http.StatusConflict {
		t.Fatalf("withdrawn restore 期望 409，实际 %d %+v", status, body)
	}

	// (2) ready 版本不允许隔离：单版处置只允许 published。
	workB := owner.createWork("ready 隔离作品", "site")
	vB := owner.createVersion(workB, "v1.0.0", "index.html", htmlDoc("ready only"))
	status, body, _ = admin.json(http.MethodPost, "/api/admin/works/"+workB+"/versions/"+vB["id"].(string)+"/takedown",
		map[string]any{"category": "malware", "internalReason": "负向断言隔离 ready 版本"}, nil)
	if status != http.StatusConflict {
		t.Fatalf("ready quarantine 期望 409，实际 %d %+v", status, body)
	}

	// (3) restore 传错 actionId：指向其他作品的治理动作必须被拒绝。
	workC := owner.createWork("错 actionId 作品", "site")
	vC := owner.createVersion(workC, "v1.0.0", "index.html", htmlDoc("action id"))
	e.publishPublic(t, owner, admin, workC, vC["id"].(string))
	takedownC := admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workC+"/takedown", map[string]any{
		"category": "other", "internalReason": "负向断言下架动作归属理由",
	})
	actionC, _ := takedownC["actionId"].(string)
	workD := owner.createWork("恢复目标作品", "site")
	vD := owner.createVersion(workD, "v1.0.0", "index.html", htmlDoc("target"))
	e.publishPublic(t, owner, admin, workD, vD["id"].(string))
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workD+"/takedown", map[string]any{
		"category": "other", "internalReason": "负向断言目标作品下架理由",
	})
	status, body, _ = admin.json(http.MethodPost, "/api/admin/works/"+workD+"/restore",
		map[string]any{"actionId": actionC, "internalReason": "错误 actionId 恢复"}, nil)
	if status != http.StatusConflict {
		t.Fatalf("错归属 actionId restore 期望 409，实际 %d %+v", status, body)
	}
	// 恢复目标作品自己的 action 后，再用同 actionId 恢复一次应 409（已 revoked）。
	restoredD := admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workD+"/restore",
		map[string]any{"internalReason": "正确恢复目标作品"})
	_ = restoredD
	status, body, _ = admin.json(http.MethodPost, "/api/admin/works/"+workD+"/restore",
		map[string]any{"actionId": actionC, "internalReason": "重复使用已撤销动作"}, nil)
	if status != http.StatusConflict {
		t.Fatalf("已撤销 actionId 恢复期望 409，实际 %d %+v", status, body)
	}
	// 恢复 workC 并做 DB 断言：moderation_state/taken_down_at/takedown_action_id 三字段清零（D-07）。
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workC+"/restore", map[string]any{
		"internalReason": "负向断言恢复作品 C",
	})
	var moderationState string
	var takenDownAt *time.Time
	var takedownActionID *string
	if err := e.store.Pool.QueryRow(context.Background(),
		`select moderation_state, taken_down_at, takedown_action_id from works where id=$1`, workC).
		Scan(&moderationState, &takenDownAt, &takedownActionID); err != nil {
		t.Fatalf("读取 works 治理字段失败: %v", err)
	}
	if moderationState != "clear" || takenDownAt != nil || takedownActionID != nil {
		t.Fatalf("恢复后 works 治理字段未清零: state=%q takenDownAt=%v actionId=%v", moderationState, takenDownAt, takedownActionID)
	}

	// (4) 私有作品 issuesVisibility=public → 400 invalid（不能靠 DB check 500）。
	workP := owner.createWork("私有 issues 作品", "site")
	status, body, _ = owner.json(http.MethodPatch, "/api/works/"+workP, map[string]any{"issuesVisibility": "public"}, nil)
	if status != http.StatusBadRequest {
		t.Fatalf("私有作品 issuesVisibility=public 期望 400，实际 %d %+v", status, body)
	}
	if code := body["error"].(map[string]any)["code"]; code != "invalid" {
		t.Fatalf("错误码期望 invalid，实际 %v", code)
	}

	// (5) 下架后旧票据兑换拒绝；归档不撤票据、旧票据仍可兑换。
	workT := owner.createWork("票据治理作品", "site")
	vT := owner.createVersion(workT, "v1.0.0", "index.html", htmlDoc("ticket governance"))
	vTID := vT["id"].(string)
	e.publishPublic(t, owner, admin, workT, vTID)
	downloadTicket := owner.mustStatus(http.StatusOK, http.MethodPost,
		"/api/works/"+workT+"/versions/"+vTID+"/download-ticket", nil)
	previewTicket := owner.mustStatus(http.StatusOK, http.MethodPost,
		"/api/works/"+workT+"/versions/"+vTID+"/preview-ticket", nil)
	downloadURL, _ := downloadTicket["url"].(string)
	previewURL, _ := previewTicket["url"].(string)
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workT+"/takedown", map[string]any{
		"category": "security", "internalReason": "负向断言票据下架治理理由",
	})
	if status, _, _ := anon.do(http.MethodGet, previewURL, nil, "", nil); status != http.StatusGone {
		t.Fatalf("下架后旧预览票据期望 410，实际 %d", status)
	}
	if status, _, _ := anon.do(http.MethodGet, downloadURL, nil, "", nil); status != http.StatusGone {
		t.Fatalf("下架后旧下载票据期望 410，实际 %d", status)
	}
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workT+"/restore", map[string]any{
		"internalReason": "负向断言恢复票据作品",
	})
	// 归档：旧票据仍可兑换，归档不撤票据。
	e.publishPublic(t, owner, admin, workT, vTID)
	archiveTicket := owner.mustStatus(http.StatusOK, http.MethodPost,
		"/api/works/"+workT+"/versions/"+vTID+"/preview-ticket", nil)
	archiveURL, _ := archiveTicket["url"].(string)
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workT+"/archive", map[string]any{})
	if status, _, _ := anon.do(http.MethodGet, archiveURL, nil, "", nil); status != http.StatusOK {
		t.Fatalf("归档后旧预览票据应仍可兑换，实际 %d", status)
	}
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workT+"/unarchive", map[string]any{})

	// (6) 非 owner 读下架作品 410/404；owner 200 且含治理/申诉信息。
	workO := owner.createWork("读边界作品", "site")
	vO := owner.createVersion(workO, "v1.0.0", "index.html", htmlDoc("read boundary"))
	vOID := vO["id"].(string)
	e.publishPublic(t, owner, admin, workO, vOID)
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workO+"/takedown", map[string]any{
		"category": "harassment", "internalReason": "负向断言读边界下架理由",
	})
	if status, _, _ := stranger.json(http.MethodGet, "/api/works/"+workO, nil, nil); status != http.StatusGone {
		t.Fatalf("非 owner 读下架作品期望 410，实际 %d", status)
	}
	ownerDetail := owner.mustStatus(http.StatusOK, http.MethodGet, "/api/works/"+workO, nil)
	if ownerDetail["work"].(map[string]any)["moderation"].(map[string]any)["state"] != "taken_down" {
		t.Fatalf("owner 读取下架作品应含 moderation 信息: %+v", ownerDetail["work"])
	}
	owner.mustStatus(http.StatusCreated, http.MethodPost, "/api/works/"+workO+"/appeals", map[string]any{
		"message": "负向断言申诉说明不少于十个字符",
	})
	mod := owner.mustStatus(http.StatusOK, http.MethodGet, "/api/works/"+workO+"/moderation", nil)
	if mod["action"] == nil || mod["appeal"] == nil || mod["canAppeal"] != false {
		t.Fatalf("owner 治理摘要应含 action/appeal 且已有申诉不可再申诉: %+v", mod)
	}
}

// TestWorksFileAndPreviewBlob 验证内容寻址改造后 works 文件正文与预览站票据兑换（B/C）。
func TestWorksFileAndPreviewBlob(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "文件预览作者")
	anon := e.newClient()
	anon.t = t
	workID := owner.createWork("文件预览作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("blob preview"))
	vID := v["id"].(string)
	e.publishPublic(t, owner, nil, workID, vID)

	// works 文件正文：files 列表 200 后按 path 读取应 200 且内容一致。
	owner.mustStatus(http.StatusOK, http.MethodGet, "/api/works/"+workID+"/versions/"+vID+"/files", nil)
	status, out, _ := anon.json(http.MethodGet, "/api/works/"+workID+"/versions/"+vID+"/file?path=index.html", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("文件正文读取失败: %d %+v", status, out)
	}
	if text, _ := out["text"].(string); !strings.Contains(text, "blob preview") {
		t.Fatalf("文件正文内容错误: %+v", out)
	}
	// 下载票据 sha256/size 必须与版本 dist_* 一致（U-5）。
	detail := anon.mustStatus(http.StatusOK, http.MethodGet, "/api/works/"+workID+"?version="+url.QueryEscape(vID), nil)
	dist, _ := detail["version"].(map[string]any)["dist"].(map[string]any)
	dlTicket := owner.mustStatus(http.StatusOK, http.MethodPost,
		"/api/works/"+workID+"/versions/"+vID+"/download-ticket", nil)
	if dist == nil || dlTicket["sha256"] != dist["sha256"] || dlTicket["size"] != dist["size"] {
		t.Fatalf("下载票据 sha256/size 应与 dist 一致: dist=%+v ticket=%+v", dist, dlTicket)
	}
	// 预览票据签发后预览站按 blob 读取 index.html 应 200。
	ticket := owner.mustStatus(http.StatusOK, http.MethodPost,
		"/api/works/"+workID+"/versions/"+vID+"/preview-ticket", nil)
	urlStr, _ := ticket["url"].(string)
	code, _, body := fetchURL(t, urlStr)
	if code != http.StatusOK || !strings.Contains(string(body), "blob preview") {
		t.Fatalf("预览站读取 blob 失败: %d body=%s", code, body)
	}
}

// TestExplicitVersionSemverPrefixAndNotFound 验证固定版带/不带 v 均可命中，且显式不存在必须 404（D）。
func TestExplicitVersionSemverPrefixAndNotFound(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "固定版语义作者")
	anon := e.newClient()
	anon.t = t
	workID := owner.createWork("固定版语义作品", "site")
	v := owner.createVersion(workID, "v1.3.0-rc.1", "index.html", htmlDoc("rc"))
	vID := v["id"].(string)
	owner.publish(workID, vID)
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"})
	// canonical 存储不带 v；请求带/不带 v 都应命中（历史 v 前缀数据由 SQL ltrim 兼容）。
	for _, selector := range []string{"v1.3.0-rc.1", "1.3.0-rc.1"} {
		status, detail, _ := anon.json(http.MethodGet, "/api/works/"+workID+"?version="+url.QueryEscape(selector), nil, nil)
		if status != http.StatusOK || detail["version"] == nil || detail["version"].(map[string]any)["id"] != vID {
			t.Fatalf("固定版 selector=%q 期望命中原版本，实际 %d %+v", selector, status, detail["version"])
		}
	}
	// 显式不存在/非法版本必须 404 version_not_found，绝不 200+null。
	for _, selector := range []string{"9.9.9", "not-a-version"} {
		status, body, _ := anon.json(http.MethodGet, "/api/works/"+workID+"?version="+url.QueryEscape(selector), nil, nil)
		if status != http.StatusNotFound || body["error"].(map[string]any)["code"] != "version_not_found" {
			t.Fatalf("selector=%q 期望 404 version_not_found，实际 %d %+v", selector, status, body)
		}
	}
}

// TestAdminGovernanceReadTakenDown 管理员治理上下文可读已下架作品/版本/文件；普通用户 410（A）。
func TestAdminGovernanceReadTakenDown(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "治理读作者")
	admin := e.register(t, "治理读管理员")
	e.promoteAdmin(t, admin)
	stranger := e.register(t, "治理读路人")
	workID := owner.createWork("治理读作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("admin read"))
	vID := v["id"].(string)
	e.publishPublic(t, owner, admin, workID, vID)
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/takedown", map[string]any{
		"category": "other", "internalReason": "管理员治理只读断言理由",
	})
	// admin：详情 200 + moderation、版本列表 200、文件清单 200（治理只读）。
	detail := admin.mustStatus(http.StatusOK, http.MethodGet, "/api/works/"+workID, nil)
	if detail["work"].(map[string]any)["moderation"].(map[string]any)["state"] != "taken_down" {
		t.Fatalf("管理员读下架作品应含 moderation: %+v", detail["work"])
	}
	versions := admin.mustStatus(http.StatusOK, http.MethodGet, "/api/works/"+workID+"/versions", nil)
	if len(versions["items"].([]any)) == 0 {
		t.Fatalf("管理员读下架作品版本列表应非空: %+v", versions)
	}
	admin.mustStatus(http.StatusOK, http.MethodGet, "/api/works/"+workID+"/versions/"+vID+"/files", nil)
	// 普通用户仍 410；票据仍拒绝（治理只读不能变成分发）。
	if status, _, _ := stranger.json(http.MethodGet, "/api/works/"+workID, nil, nil); status != http.StatusGone {
		t.Fatalf("普通用户读下架作品期望 410，实际 %d", status)
	}
	admin.mustStatus(http.StatusGone, http.MethodPost, "/api/works/"+workID+"/versions/"+vID+"/download-ticket", map[string]any{})
}

// TestDeleteWorkReleasesBlobs 删除作品递减版本 blob 引用，GC dry-run 可列出（R-02/R-03）。
func TestDeleteWorkReleasesBlobs(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "引用释放作者")
	workID := owner.createWork("引用释放作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("ref release"))
	vID := v["id"].(string)
	owner.publish(workID, vID)
	var distSHA, manifestSHA, fileSHA string
	if err := e.store.Pool.QueryRow(context.Background(),
		`select coalesce(dist_sha256,''), coalesce(manifest_sha256,''), coalesce(files->0->>'sha256','')
		 from work_versions where id=$1`, vID).Scan(&distSHA, &manifestSHA, &fileSHA); err != nil {
		t.Fatalf("读取版本 dist 摘要失败: %v", err)
	}
	if distSHA == "" || manifestSHA == "" || fileSHA == "" {
		t.Fatalf("版本应生成 dist/manifest/文件 blob 摘要: dist=%q manifest=%q file=%q", distSHA, manifestSHA, fileSHA)
	}
	refCount := func(digest string) int64 {
		var n int64
		if err := e.store.Pool.QueryRow(context.Background(), `select coalesce(max(ref_count),0) from blobs where sha256=$1`, digest).Scan(&n); err != nil {
			t.Fatalf("读取 blob 引用失败: %v", err)
		}
		return n
	}
	named := []struct{ name, digest string }{{"dist", distSHA}, {"manifest", manifestSHA}, {"file", fileSHA}}
	before := map[string]int64{}
	for _, item := range named {
		before[item.digest] = refCount(item.digest)
		if before[item.digest] <= 0 {
			t.Fatalf("删除前 blob 引用应大于 0: %s", item.digest)
		}
	}
	owner.mustStatus(http.StatusOK, http.MethodDelete, "/api/works/"+workID, nil)
	for _, item := range named {
		if got := refCount(item.digest); got != 0 {
			t.Fatalf("删除后 %s blob 引用应归零: %s ref_count=%d（删除前=%d）", item.name, item.digest, got, before[item.digest])
		}
	}
	// GC dry-run 应能列出删除后的 dist 候选（保留行、ref_count=0）。
	blobs := registry.NewBlobs(e.blob, e.store)
	candidates, err := blobs.GC(context.Background(), true, 0, 1000)
	if err != nil {
		t.Fatalf("GC dry-run 失败: %v", err)
	}
	found := false
	for _, digest := range candidates {
		if digest == distSHA {
			found = true
		}
	}
	if !found {
		t.Fatalf("GC dry-run 应列出已归零的 dist blob %s: %v", distSHA, candidates)
	}
}

// TestAdminAppealsAndModerationShape 对齐后台契约字段（E）。
func TestAdminAppealsAndModerationShape(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "后台形状作者")
	admin := e.register(t, "后台形状管理员")
	e.promoteAdmin(t, admin)
	workID := owner.createWork("后台形状作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("shape"))
	vID := v["id"].(string)
	e.publishPublic(t, owner, admin, workID, vID)
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/takedown", map[string]any{
		"category": "other", "internalReason": "后台形状断言下架理由",
	})
	owner.mustStatus(http.StatusCreated, http.MethodPost, "/api/works/"+workID+"/appeals", map[string]any{
		"message": "后台形状断言申诉说明不少于十个字符",
	})
	appeals := admin.mustStatus(http.StatusOK, http.MethodGet, "/api/admin/appeals?status=open", nil)
	items := appeals["items"].([]any)
	if len(items) == 0 {
		t.Fatalf("管理员申诉队列应含待处理申诉")
	}
	item := items[0].(map[string]any)
	workObj, _ := item["work"].(map[string]any)
	ownerObj, _ := workObj["owner"].(map[string]any)
	if ownerObj["id"] == nil || ownerObj["displayName"] == nil || ownerObj["displayName"] == "" {
		t.Fatalf("admin appeals work.owner 需含 id/displayName: %+v", workObj)
	}
	if workObj["packageName"] == nil || workObj["packageName"] == "" {
		t.Fatalf("admin appeals work.packageName 不应为空: %+v", workObj)
	}
	mod := admin.mustStatus(http.StatusOK, http.MethodGet, "/api/admin/moderation", nil)
	works := mod["works"].([]any)
	if len(works) == 0 {
		t.Fatalf("admin moderation works 应含下架作品")
	}
	latest, _ := works[0].(map[string]any)["latestAction"].(map[string]any)
	if latest == nil {
		t.Fatalf("admin moderation works[].latestAction 缺失: %+v", works[0])
	}
	for _, key := range []string{"id", "scope", "action", "category", "reasonInternal", "createdAt", "actor"} {
		if latest[key] == nil {
			t.Fatalf("admin moderation latestAction 缺字段 %s: %+v", key, latest)
		}
	}
	if actor := latest["actor"].(map[string]any); actor["displayName"] == nil || actor["displayName"] == "" {
		t.Fatalf("admin moderation latestAction.actor.displayName 不应为空: %+v", actor)
	}
}

// TestForkPrereleaseOnly 仅预发布的作品也允许 Fork（U-4，§3.3.5）。
func TestForkPrereleaseOnly(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "仅预发布 Fork 作者")
	forker := e.register(t, "仅预发布 Fork 用户")
	workID := owner.createWork("仅预发布作品", "site")
	v := owner.createVersion(workID, "v2.0.0-rc.1", "index.html", htmlDoc("pre only"))
	vID := v["id"].(string)
	owner.publish(workID, vID)
	out := owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"})
	if out["defaultVersionId"] != nil {
		t.Fatalf("仅预发布作品 defaultVersionId 应为 null: %+v", out)
	}
	if latest, _ := out["latestVersion"].(map[string]any); latest == nil || latest["prerelease"] != true {
		t.Fatalf("仅预发布作品 latestVersion 应指向预发布: %+v", out["latestVersion"])
	}
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"allowFork": true})
	status, forkOut, _ := forker.json(http.MethodPost, "/api/works/"+workID+"/versions/"+vID+"/fork", map[string]any{}, nil)
	if status != http.StatusCreated {
		t.Fatalf("仅预发布版本也应允许 Fork，实际 %d %+v", status, forkOut)
	}
}

// failingDeleteStore 模拟对象存储删除失败，用于验证 GC 保留 blobs 行（R-11）。
type failingDeleteStore struct{ storage.Store }

func (f failingDeleteStore) Delete(ctx context.Context, key string) error {
	return errors.New("injected delete failure")
}

// TestGCRetainsRowOnDeleteFailure GC 删除对象失败时保留 blobs 行供重试（R-11）。
func TestGCRetainsRowOnDeleteFailure(t *testing.T) {
	e := getEnv(t)
	digest := "sha256:" + strings.Repeat("c", 64)
	if _, err := e.store.Pool.Exec(context.Background(), `insert into blobs(sha256,size,content_type,ref_count,created_at)
		values($1, 8, 'application/octet-stream', 0, now()-interval '2 days')`, digest); err != nil {
		t.Fatalf("写入 GC 夹具失败: %v", err)
	}
	failing := registry.NewBlobs(failingDeleteStore{e.blob}, e.store)
	if _, err := failing.GC(context.Background(), false, time.Hour, 10); err == nil {
		t.Fatal("对象删除失败时 GC 应返回错误")
	}
	var n int
	if err := e.store.Pool.QueryRow(context.Background(), `select count(*) from blobs where sha256=$1`, digest).Scan(&n); err != nil || n != 1 {
		t.Fatalf("删除失败后 blobs 行应保留: n=%d err=%v", n, err)
	}
	// 正常存储重试后行被清理。
	okBlobs := registry.NewBlobs(e.blob, e.store)
	if _, err := okBlobs.GC(context.Background(), false, time.Hour, 10); err != nil {
		t.Fatalf("重试 GC 失败: %v", err)
	}
	if err := e.store.Pool.QueryRow(context.Background(), `select count(*) from blobs where sha256=$1`, digest).Scan(&n); err != nil || n != 0 {
		t.Fatalf("重试 GC 后 blobs 行应删除: n=%d err=%v", n, err)
	}
}

// TestFirstPublishIssuesVisibility 首次公开默认 issues_visibility=public；显式 internal 保留（U-3）。
func TestFirstPublishIssuesVisibility(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "Issues 可见性作者")
	admin := e.register(t, "Issues 可见性管理员")
	e.promoteAdmin(t, admin)
	makePublic := func(title string, extra map[string]any) map[string]any {
		workID := owner.createWork(title, "site")
		v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc(title))
		owner.publish(workID, v["id"].(string))
		payload := map[string]any{"visibility": "public"}
		for k, val := range extra {
			payload[k] = val
		}
		return owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, payload)
	}
	defaultPublic := makePublic("默认公开 Issues", nil)
	if issues := defaultPublic["issues"].(map[string]any); issues["visibility"] != "public" {
		t.Fatalf("首次公开默认 issues 应为 public: %+v", defaultPublic["issues"])
	}
	explicitInternal := makePublic("显式 Internal Issues", map[string]any{"issuesVisibility": "internal"})
	if issues := explicitInternal["issues"].(map[string]any); issues["visibility"] != "internal" {
		t.Fatalf("显式 internal 应保留: %+v", explicitInternal["issues"])
	}
	// 转私强制 internal（契约 §10.4）。
	workID := explicitInternal["id"].(string)
	privateOut := owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "private"})
	if issues := privateOut["issues"].(map[string]any); issues["visibility"] != "internal" {
		t.Fatalf("转私后 issues 必须 internal: %+v", privateOut["issues"])
	}
}

// TestDistributionPolicyP0 覆盖 P0-02：票据签发矩阵、allowDownload 关闭、私有/下架/隔离、
// 预览不受 allowDownload 影响、元数据/凭证缓存策略。
func TestDistributionPolicyP0(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "分发作弊作者")
	admin := e.register(t, "分发作弊管理员")
	e.promoteAdmin(t, admin)
	anon := e.newClient()
	anon.t = t

	// 1) 公开活跃作品：默认 allowDownload=true，匿名可签发下载/预览票据。
	workID := owner.createWork("分发策略公开作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("dist policy"))
	vID := v["id"].(string)
	e.publishPublic(t, owner, admin, workID, vID)

	if got := detailCacheControl(t, anon, "/api/works/"+workID); got != workstate.CacheControlPublicMetadata {
		t.Fatalf("公开详情 Cache-Control = %q，期望 %q", got, workstate.CacheControlPublicMetadata)
	}
	mustCacheControl(t, anon, http.MethodPost, "/api/works/"+workID+"/versions/"+vID+"/download-ticket", nil, workstate.CacheControlPrivateNoStore)
	anon.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/versions/"+vID+"/preview-ticket", nil)

	// 2) allowDownload=false：下载票据一律 403 download_disabled（含 owner）；预览不受影响。
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"allowDownload": false})
	for name, client := range map[string]*testClient{"匿名": anon, "owner": owner, "管理员": admin} {
		status, body, _ := client.json(http.MethodPost, "/api/works/"+workID+"/versions/"+vID+"/download-ticket", map[string]any{}, nil)
		if status != http.StatusForbidden || body["error"].(map[string]any)["code"] != "download_disabled" {
			t.Fatalf("%s 关闭下载后期望 403 download_disabled，实际 %d %+v", name, status, body)
		}
	}
	// 预览仍可签发并兑换（allowDownload 不影响）。
	previewTicket := anon.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/versions/"+vID+"/preview-ticket", nil)
	if code, _, body := fetchURL(t, previewTicket["url"].(string)); code != http.StatusOK || !strings.Contains(string(body), "dist policy") {
		t.Fatalf("关闭下载后预览应仍可兑换: %d body=%s", code, body)
	}
	// 恢复 allowDownload 供后续矩阵。
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"allowDownload": true})

	// 3) 归档作品仍公开可分发。
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/archive", map[string]any{})
	anon.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/versions/"+vID+"/download-ticket", nil)
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/unarchive", map[string]any{})

	// 4) 私有作品：匿名 404 隐藏存在性；owner 也不能分发（403 download_disabled）；元数据 private/no-store。
	privateID := owner.createWork("分发策略私有作品", "site")
	pv := owner.createVersion(privateID, "v1.0.0", "index.html", htmlDoc("private bytes"))
	pvID := pv["id"].(string)
	owner.publish(privateID, pvID)
	if status, _, _ := anon.json(http.MethodPost, "/api/works/"+privateID+"/versions/"+pvID+"/download-ticket", map[string]any{}, nil); status != http.StatusNotFound {
		t.Fatalf("私有作品匿名下载票据期望 404，实际 %d", status)
	}
	status, body, _ := owner.json(http.MethodPost, "/api/works/"+privateID+"/versions/"+pvID+"/download-ticket", map[string]any{}, nil)
	if status != http.StatusForbidden || body["error"].(map[string]any)["code"] != "download_disabled" {
		t.Fatalf("私有作品 owner 下载票据期望 403 download_disabled，实际 %d %+v", status, body)
	}
	if got := detailCacheControl(t, owner, "/api/works/"+privateID); got != workstate.CacheControlPrivateNoStore {
		t.Fatalf("私有详情 Cache-Control = %q，期望 %q", got, workstate.CacheControlPrivateNoStore)
	}
	if got := detailCacheControl(t, anon, "/api/works/"+privateID); got != workstate.CacheControlPrivateNoStore {
		t.Fatalf("私有 404 响应 Cache-Control = %q，期望 %q", got, workstate.CacheControlPrivateNoStore)
	}

	// 5) 下架：owner/admin 治理读可读元数据，但票据签发一律 work_taken_down 410。
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/takedown", map[string]any{
		"category": "other", "internalReason": "分发策略下架断言理由",
	})
	for name, client := range map[string]*testClient{"匿名": anon, "owner": owner, "管理员": admin} {
		status, body, _ := client.json(http.MethodPost, "/api/works/"+workID+"/versions/"+vID+"/download-ticket", map[string]any{}, nil)
		if status != http.StatusGone || body["error"].(map[string]any)["code"] != "work_taken_down" {
			t.Fatalf("%s 下架作品下载票据期望 410 work_taken_down，实际 %d %+v", name, status, body)
		}
	}
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/restore", map[string]any{
		"internalReason": "分发策略恢复理由",
	})

	// 6) 隔离版本：owner/admin 409 work_quarantined；匿名固定链接 404 version_not_found。
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/versions/"+vID+"/takedown", map[string]any{
		"category": "other", "internalReason": "分发策略隔离断言理由",
	})
	status, body, _ = owner.json(http.MethodPost, "/api/works/"+workID+"/versions/"+vID+"/download-ticket", map[string]any{}, nil)
	if status != http.StatusConflict || body["error"].(map[string]any)["code"] != "work_quarantined" {
		t.Fatalf("隔离版本 owner 票据期望 409 work_quarantined，实际 %d %+v", status, body)
	}
	if status, _, _ := anon.json(http.MethodPost, "/api/works/"+workID+"/versions/"+vID+"/download-ticket", map[string]any{}, nil); status != http.StatusNotFound {
		t.Fatalf("隔离版本匿名票据期望 404，实际 %d", status)
	}
}

// detailCacheControl 读取 GET 响应的 Cache-Control（用于缓存策略断言）。
func detailCacheControl(t *testing.T, c *testClient, path string) string {
	t.Helper()
	status, _, hdr := c.json(http.MethodGet, path, nil, nil)
	_ = status
	return hdr.Get("Cache-Control")
}

// mustCacheControl 断言某请求响应的 Cache-Control。
func mustCacheControl(t *testing.T, c *testClient, method, path string, payload any, want string) {
	t.Helper()
	status, out, hdr := c.json(method, path, payload, nil)
	if status != http.StatusOK {
		t.Fatalf("%s %s 期望 200，实际 %d %+v", method, path, status, out)
	}
	if got := hdr.Get("Cache-Control"); got != want {
		t.Fatalf("%s %s Cache-Control = %q，期望 %q", method, path, got, want)
	}
}

// TestLegalAndSecretPublishGates 覆盖 P1-01/P1-04：公开切换与公开作品发版的法务/凭据门禁。
func TestLegalAndSecretPublishGates(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "门禁作者")
	admin := e.register(t, "门禁管理员")
	e.promoteAdmin(t, admin)
	anon := e.newClient()
	anon.t = t

	// 构造站点包：package.json 声明 MIT + LICENSE 为 Apache-2.0 → 协议冲突。
	apacheText, ok := legaldoc.LicenseText("Apache-2.0")
	if !ok {
		t.Fatal("缺少 Apache-2.0 协议文本")
	}
	conflictZip := mustZip(t, map[string][]byte{
		"index.html":   htmlDoc("conflict page"),
		"package.json": []byte(`{"name":"conflict-sample","version":"1.0.0","license":"MIT"}`),
		"LICENSE":      []byte(apacheText),
	})
	// 场景 A：首版协议冲突不能公开（发布在私有态，公开切换被门禁拦截）。
	workID := owner.createWork("法务门禁作品", "site")
	vConflict := owner.createVersion(workID, "v1.0.0", "bundle.zip", conflictZip)
	vConflictID := vConflict["id"].(string)
	owner.publish(workID, vConflictID)
	status, body, _ := owner.json(http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"}, nil)
	if status != http.StatusConflict {
		t.Fatalf("协议冲突作品公开期望 409，实际 %d %+v", status, body)
	}
	code := body["error"].(map[string]any)["code"]
	if code != "license_conflict" && code != "legal_confirmation_required" {
		t.Fatalf("协议冲突公开错误码期望 license_conflict/legal_confirmation_required，实际 %v", code)
	}
	// 作者修复路径：另建版本（ready 阶段）显式确认协议，再发布并公开。
	confirmedWork := owner.createWork("已确认协议作品", "site")
	vConfirmed := owner.createVersion(confirmedWork, "v1.0.0", "bundle.zip", conflictZip)
	vConfirmedID := vConfirmed["id"].(string)
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+confirmedWork+"/versions/"+vConfirmedID,
		map[string]any{"license": map[string]any{"kind": "spdx", "id": "MIT"}})
	owner.confirmLicense(confirmedWork, vConfirmedID, "结构化声明 MIT 与包内 Apache-2.0 冲突，按 MIT 确认")
	owner.publish(confirmedWork, vConfirmedID)
	published := owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+confirmedWork, map[string]any{"visibility": "public"})
	if published["visibility"] != "public" {
		t.Fatalf("确认协议后应可公开: %+v", published)
	}
	if status, _ := anon.getWork(confirmedWork, vConfirmedID); status != http.StatusOK {
		t.Fatalf("确认后冲突版本对访客应可读，实际 %d", status)
	}

	// 公开作品中追加冲突版本：发布必须 409，且不能对访客可见。
	cleanWork := owner.createWork("追加发版作品", "site")
	vClean := owner.createVersion(cleanWork, "v1.0.0", "index.html", htmlDoc("clean"))
	e.publishPublic(t, owner, admin, cleanWork, vClean["id"].(string))
	v2 := owner.createVersion(cleanWork, "v1.1.0", "bundle.zip", conflictZip)
	v2ID := v2["id"].(string)
	status, body, _ = owner.json(http.MethodPost, "/api/works/"+cleanWork+"/versions/"+v2ID+"/publish", map[string]any{}, nil)
	if status != http.StatusConflict {
		t.Fatalf("公开作品追加冲突版发布期望 409，实际 %d %+v", status, body)
	}
	if status, _ := anon.getWork(cleanWork, v2ID); status != http.StatusNotFound {
		t.Fatalf("未发布冲突版对访客应 404，实际 %d", status)
	}
	// 确认后再次发布成功。
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+cleanWork+"/versions/"+v2ID,
		map[string]any{"license": map[string]any{"kind": "spdx", "id": "MIT"}})
	owner.confirmLicense(cleanWork, v2ID, "结构化声明 MIT 与包内 Apache-2.0 冲突，按 MIT 确认")
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+cleanWork+"/versions/"+v2ID+"/publish", map[string]any{})

	// 凭据扫描阻断：公开作品发版命中 block → 409 secret_detected，details 不含秘密片段。
	secretWork := owner.createWork("凭据门禁作品", "site")
	vSecretClean := owner.createVersion(secretWork, "v1.0.0", "index.html", htmlDoc("secret clean"))
	e.publishPublic(t, owner, admin, secretWork, vSecretClean["id"].(string))
	secretHTML := []byte("<!doctype html><title>leak</title><script>const k='AKIAIOSFODNN7EXAMPLE';</script>")
	vBlocked := owner.createVersion(secretWork, "v1.1.0", "index.html", secretHTML)
	vBlockedID := vBlocked["id"].(string)
	status, body, _ = owner.json(http.MethodPost, "/api/works/"+secretWork+"/versions/"+vBlockedID+"/publish", map[string]any{}, nil)
	if status != http.StatusConflict || body["error"].(map[string]any)["code"] != "secret_detected" {
		t.Fatalf("公开作品发版命中凭据期望 409 secret_detected，实际 %d %+v", status, body)
	}
	rawBody, _ := json.Marshal(body)
	if strings.Contains(string(rawBody), "AKIAIOSFODNN7EXAMPLE") {
		t.Fatalf("secret_detected 响应不得包含秘密原文: %s", rawBody)
	}
}

// TestExactSemverBuildMetadataP0 覆盖 P0-04：build metadata 精确匹配，不按优先级兜底。
func TestExactSemverBuildMetadataP0(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "Build 精确作者")
	anon := e.newClient()
	anon.t = t
	workID := owner.createWork("Build 精确作品", "site")
	first := owner.createVersion(workID, "1.0.0+first", "index.html", htmlDoc("first build"))
	second := owner.createVersion(workID, "1.0.0+second", "index.html", htmlDoc("second build"))
	firstID, secondID := first["id"].(string), second["id"].(string)
	owner.publish(workID, firstID)
	owner.publish(workID, secondID)
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"})

	for selector, wantID := range map[string]string{
		"1.0.0+first":  firstID,
		"v1.0.0+first": firstID,
		"1.0.0+second": secondID,
	} {
		status, detail, _ := anon.json(http.MethodGet, "/api/works/"+workID+"?version="+url.QueryEscape(selector), nil, nil)
		if status != http.StatusOK || detail["version"] == nil || detail["version"].(map[string]any)["id"] != wantID {
			t.Fatalf("精确版 %q 期望命中 %s，实际 %d %+v", selector, wantID, status, detail["version"])
		}
	}
	// 无 build 输入在多义时必须 404，不按优先级/时间选一个。
	status, body, _ := anon.json(http.MethodGet, "/api/works/"+workID+"?version="+url.QueryEscape("1.0.0"), nil, nil)
	if status != http.StatusNotFound || body["error"].(map[string]any)["code"] != "version_not_found" {
		t.Fatalf("无 build 多义期望 404 version_not_found，实际 %d %+v", status, body)
	}
	// 撤回 first 后仍精确匹配 second；first 固定链接 404。
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/versions/"+firstID+"/withdraw", map[string]any{"reason": "撤回 build first"})
	if status, _ := anon.getWork(workID, "1.0.0+first"); status != http.StatusNotFound {
		t.Fatalf("撤回后 first build 应 404，实际 %d", status)
	}
	if status, _ := anon.getWork(workID, "1.0.0+second"); status != http.StatusOK {
		t.Fatalf("second build 应仍可读，实际 %d", status)
	}
}

// TestPublishManifestRegeneratedP1_02 发布时按最终法务重建 manifest，tarball/dist 不变。
func TestPublishManifestRegeneratedP1_02(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "Manifest 重生成作者")
	workID := owner.createWork("Manifest 重生成作品", "site")
	mitText, _ := legaldoc.LicenseText("MIT")
	zipData := mustZip(t, map[string][]byte{
		"index.html": htmlDoc("manifest regen"),
		"LICENSE":    []byte(mitText),
	})
	v := owner.createVersion(workID, "v1.0.0", "bundle.zip", zipData)
	vID := v["id"].(string)
	var distBefore, manifestBefore string
	if err := e.store.Pool.QueryRow(context.Background(),
		`select coalesce(dist_sha256,''), coalesce(manifest_sha256,'') from work_versions where id=$1`, vID).
		Scan(&distBefore, &manifestBefore); err != nil {
		t.Fatal(err)
	}
	// ready 阶段作者改协议为 Apache-2.0；发布事务应重建 manifest（tarball 不变）。
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID+"/versions/"+vID,
		map[string]any{"license": map[string]any{"kind": "spdx", "id": "Apache-2.0"}})
	owner.publish(workID, vID)
	var distAfter, manifestAfter string
	if err := e.store.Pool.QueryRow(context.Background(),
		`select coalesce(dist_sha256,''), coalesce(manifest_sha256,'') from work_versions where id=$1`, vID).
		Scan(&distAfter, &manifestAfter); err != nil {
		t.Fatal(err)
	}
	if distAfter != distBefore {
		t.Fatalf("发布不应重建 tarball: dist %q → %q", distBefore, distAfter)
	}
	if manifestAfter == "" || manifestAfter == manifestBefore {
		t.Fatalf("发布应重建 manifest 摘要: before=%q after=%q", manifestBefore, manifestAfter)
	}
	// API 详情的协议快照为作者最终选择。
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"})
	anon := e.newClient()
	anon.t = t
	status, detail, _ := anon.json(http.MethodGet, "/api/works/"+workID+"?version="+url.QueryEscape(vID), nil, nil)
	if status != http.StatusOK {
		t.Fatalf("发布后读取详情失败: %d", status)
	}
	version := detail["version"].(map[string]any)
	license, _ := version["license"].(map[string]any)
	if license["id"] != "Apache-2.0" || version["licenseSource"] != "user" {
		t.Fatalf("版本协议快照应为作者最终选择 Apache-2.0/user: %+v", version)
	}
}

// TestDeleteTombstoneAndForkSlugLockP1_09 删除写 90 天墓碑；Fork 已发布作品 slug 锁定。
func TestDeleteTombstoneAndForkSlugLockP1_09(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "墓碑作者")
	forker := e.register(t, "Fork slug 用户")
	workID := owner.createWork("墓碑作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("tombstone"))
	vID := v["id"].(string)
	e.publishPublic(t, owner, nil, workID, vID)
	var slug string
	if err := e.store.Pool.QueryRow(context.Background(), `select slug from works where id=$1`, workID).Scan(&slug); err != nil || slug == "" {
		t.Fatalf("读取 slug 失败: %q %v", slug, err)
	}
	// Fork：新作品首版即 published，slug 必须锁定。
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"allowFork": true})
	status, forkOut, _ := forker.json(http.MethodPost, "/api/works/"+workID+"/versions/"+vID+"/fork", map[string]any{}, nil)
	if status != http.StatusCreated {
		t.Fatalf("Fork 失败: %d %+v", status, forkOut)
	}
	forkWork := forkOut["work"].(map[string]any)
	forkID := forkWork["id"].(string)
	status, body, _ := forker.json(http.MethodPatch, "/api/works/"+forkID, map[string]any{"slug": "fork-renamed"}, nil)
	if status != http.StatusConflict || body["error"].(map[string]any)["code"] != "slug_locked" {
		t.Fatalf("Fork 已发布作品改 slug 期望 409 slug_locked，实际 %d %+v", status, body)
	}
	// 删除作品写 90 天墓碑（0010 已部署）。
	owner.mustStatus(http.StatusOK, http.MethodDelete, "/api/works/"+workID, nil)
	var expiresAt time.Time
	if err := e.store.Pool.QueryRow(context.Background(),
		`select expires_at from work_slug_tombstones where owner_id=$1 and slug=lower($2)`,
		owner.userID, slug).Scan(&expiresAt); err != nil {
		t.Fatalf("删除后应写 slug 墓碑: %v", err)
	}
	if time.Until(expiresAt) < 80*24*time.Hour {
		t.Fatalf("墓碑有效期应约 90 天，实际 %v", time.Until(expiresAt))
	}
}

// TestGovernanceAuditIDsP1_11 治理动作返回真实 aud_ ID 且审计与业务同事务（失败回滚）。
func TestGovernanceAuditIDsP1_11(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "审计 ID 作者")
	admin := e.register(t, "审计 ID 管理员")
	e.promoteAdmin(t, admin)
	workID := owner.createWork("审计 ID 作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("audit id"))
	vID := v["id"].(string)
	e.publishPublic(t, owner, nil, workID, vID)

	takedown := admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/takedown", map[string]any{
		"category": "other", "internalReason": "审计 ID 下架断言理由",
	})
	auditID, _ := takedown["auditId"].(string)
	if !strings.HasPrefix(auditID, "aud_") {
		t.Fatalf("下架响应应返回真实 aud_ auditId: %+v", takedown)
	}
	var auditCount int
	if err := e.store.Pool.QueryRow(context.Background(), `select count(*) from audit where id=$1 and action='work.takedown' and result='success'`, auditID).Scan(&auditCount); err != nil || auditCount != 1 {
		t.Fatalf("审计行应存在且成功: count=%d err=%v", auditCount, err)
	}
	// restore 返回 WorkCard（契约形状），审计 ID 走响应头。
	status, _, hdr := admin.json(http.MethodPost, "/api/admin/works/"+workID+"/restore", map[string]any{
		"internalReason": "审计 ID 恢复断言理由",
	}, nil)
	if status != http.StatusOK || !strings.HasPrefix(hdr.Get("X-Yaji-Audit-Id"), "aud_") {
		t.Fatalf("恢复作品应返回审计头: status=%d auditId=%q", status, hdr.Get("X-Yaji-Audit-Id"))
	}
	// 申诉创建/处理均返回 auditId。
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/takedown", map[string]any{
		"category": "other", "internalReason": "审计 ID 再下架断言理由",
	})
	appeal := owner.mustStatus(http.StatusCreated, http.MethodPost, "/api/works/"+workID+"/appeals", map[string]any{
		"message": "审计 ID 申诉说明不少于十个字符",
	})
	if id, _ := appeal["auditId"].(string); !strings.HasPrefix(id, "aud_") {
		t.Fatalf("申诉创建应返回 aud_ auditId: %+v", appeal)
	}
	appealID, _ := appeal["id"].(string)
	decide := admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/appeals/"+appealID+"/decide", map[string]any{
		"decision": "accepted", "reason": "审计 ID 受理理由",
	})
	if id, _ := decide["auditId"].(string); !strings.HasPrefix(id, "aud_") {
		t.Fatalf("申诉处理应返回 aud_ auditId: %+v", decide)
	}

	// 审计写失败时业务必须回滚：注入触发器拒绝 work.takedown 审计。
	if _, err := e.store.Pool.Exec(context.Background(), `create or replace function yaji_test_reject_audit() returns trigger language plpgsql as $$
		begin
			if new.action = 'work.takedown' then raise exception 'injected audit failure'; end if;
			return new;
		end $$`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Pool.Exec(context.Background(), `drop trigger if exists yaji_test_reject_audit on audit`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.store.Pool.Exec(context.Background(), `create trigger yaji_test_reject_audit before insert on audit
		for each row execute function yaji_test_reject_audit()`); err != nil {
		t.Fatal(err)
	}
	status, body, _ := admin.json(http.MethodPost, "/api/admin/works/"+workID+"/takedown", map[string]any{
		"category": "other", "internalReason": "注入审计失败下架理由",
	}, nil)
	if status != http.StatusInternalServerError {
		t.Fatalf("审计写失败时期望 500，实际 %d %+v", status, body)
	}
	var state string
	if err := e.store.Pool.QueryRow(context.Background(), `select moderation_state from works where id=$1`, workID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != "clear" {
		t.Fatalf("审计失败必须回滚下架状态，实际 moderation_state=%q", state)
	}
	if _, err := e.store.Pool.Exec(context.Background(), `drop trigger if exists yaji_test_reject_audit on audit`); err != nil {
		t.Fatal(err)
	}
}

// TestManualOnlyFirstPublicP1_14 manual 仅 ever_public=false 首次公开生效；复公开直接 200。
func TestManualOnlyFirstPublicP1_14(t *testing.T) {
	e := getEnv(t)
	e.setPublishReview(t, "manual")
	owner := e.register(t, "Manual 首次作者")
	admin := e.register(t, "Manual 首次管理员")
	e.promoteAdmin(t, admin)
	workID := owner.createWork("Manual 首次作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("manual first"))
	vID := v["id"].(string)
	owner.publish(workID, vID)
	first := owner.mustStatus(http.StatusAccepted, http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"})
	approvalID, _ := first["approvalId"].(string)
	if approvalID == "" {
		t.Fatalf("首次公开在 manual 模式应 202 + approvalId: %+v", first)
	}
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/approvals/"+approvalID+"/approve", map[string]any{"reason": "首次公开批准"})
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "private"})
	// 已 ever_public=true：复公开直接 200，不再走审批。
	again := owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"})
	if again["approvalId"] != nil || again["visibility"] != "public" {
		t.Fatalf("复公开应直接生效且无 approvalId: %+v", again)
	}
}

// TestBookmarkPlaceholderP1_13 不可读收藏只返回最小占位，不泄露实时内容。
func TestBookmarkPlaceholderP1_13(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "收藏占位作者")
	viewer := e.register(t, "收藏占位访客")
	anon := e.newClient()
	anon.t = t
	workID := owner.createWork("收藏占位作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("bookmark placeholder"))
	vID := v["id"].(string)
	e.publishPublic(t, owner, nil, workID, vID)
	viewer.mustStatus(http.StatusOK, http.MethodPut, "/api/works/"+workID+"/bookmark", nil)
	// 作者转私后，收藏者只能看到占位/快照，不得看到最新 summary/协议/统计/版本指针。
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "private"})
	list := viewer.mustStatus(http.StatusOK, http.MethodGet, "/api/me/bookmarks", nil)
	items := list["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("收藏项数量错误: %+v", list)
	}
	bv := items[0].(map[string]any)
	if bv["readable"] != false || bv["unavailableReason"] == nil {
		t.Fatalf("不可读收藏应标 readable=false + 原因: %+v", bv)
	}
	card := bv["work"].(map[string]any)
	if card["summary"] != "" || card["defaultVersionId"] != nil || card["latestVersion"] != nil {
		t.Fatalf("不可读收藏不得返回实时完整卡片: %+v", card)
	}
	if card["title"] == "" || card["state"] == nil {
		t.Fatalf("占位/快照应保留 id/title/state: %+v", card)
	}
}

// TestLegacyFeedbackWorkflowRemoved 覆盖 P2 清理：旧 quality 与旧 feedback 举报兜底
// 路由全部删除；举报改走 /api/works/{workId}/reports + /api/admin/reports/{id}/decide。
func TestLegacyFeedbackWorkflowRemoved(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "反馈清理作者")
	admin := e.register(t, "反馈清理管理员")
	reporter := e.register(t, "反馈清理提交者")
	e.promoteAdmin(t, admin)
	workID := owner.createWork("反馈清理作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("feedback removed"))
	vID := v["id"].(string)
	e.publishPublic(t, owner, admin, workID, vID)
	// 旧 quality 管理/工作流路由不存在（含旧 feedback 提交/查询/我的/驳回）。
	for _, path := range []string{
		"/api/admin/quality", "/api/me/feedback/todo", "/api/feedback/fb_x/track", "/api/feedback/fb_x/resolve",
		"/api/works/" + workID + "/feedback", "/api/feedback/fb_x", "/api/me/feedback", "/api/feedback/fb_x/dismiss",
	} {
		if status, _, _ := admin.json(http.MethodGet, path, nil, nil); status != http.StatusNotFound && status != http.StatusMethodNotAllowed {
			t.Fatalf("旧 feedback/quality 路由 %s 期望 404，实际 %d", path, status)
		}
	}
	// P2 举报提交→管理员处置。
	report := reporter.mustStatus(http.StatusCreated, http.MethodPost, "/api/works/"+workID+"/reports", map[string]any{
		"versionId": vID, "category": "other", "detail": "举报兜底保留：违规内容描述",
	})
	reportID := report["report"].(map[string]any)["id"].(string)
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/reports/"+reportID+"/decide", map[string]any{
		"decision": "dismissed", "internalReason": "清理后统一走 P2 处置", "resolution": "内容符合规范",
	})
	// 终态再次处置必须 409 report_not_open。
	status, body, _ := admin.json(http.MethodPost, "/api/admin/reports/"+reportID+"/decide", map[string]any{
		"decision": "resolved", "internalReason": "重复处置", "resolution": "重复",
	}, nil)
	if status != http.StatusConflict || body["error"].(map[string]any)["code"] != "report_not_open" {
		t.Fatalf("终态重复处置期望 409 report_not_open，实际 %d %+v", status, body)
	}
}

// TestManualApprovalLegalStaleP1_01 manual 审批执行前法务状态变化：审批必须失效 409，不得公开。
func TestManualApprovalLegalStaleP1_01(t *testing.T) {
	e := getEnv(t)
	e.setPublishReview(t, "manual")
	owner := e.register(t, "Manual 法务作者")
	admin := e.register(t, "Manual 法务管理员")
	e.promoteAdmin(t, admin)
	apacheText, _ := legaldoc.LicenseText("Apache-2.0")
	conflictZip := mustZip(t, map[string][]byte{
		"index.html":   htmlDoc("manual legal stale"),
		"package.json": []byte(`{"name":"manual-legal-stale","version":"1.0.0","license":"MIT"}`),
		"LICENSE":      []byte(apacheText),
	})
	workID := owner.createWork("Manual 法务作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "bundle.zip", conflictZip)
	vID := v["id"].(string)
	owner.publish(workID, vID)
	// 直接插入一条待审批记录，模拟审批排队期间法务检测变为冲突（绕过请求时门禁，
	// 专测 approvals.go 执行路径的同一完整守卫）。
	approvalID := "apr_manual_legal_stale"
	var workRevision int
	if err := e.store.Pool.QueryRow(context.Background(), `select revision from works where id=$1`, workID).Scan(&workRevision); err != nil {
		t.Fatal(err)
	}
	payload := fmt.Sprintf(`{"visibility":"public","revision":%d,"title":"Manual 法务作品"}`, workRevision)
	if _, err := e.store.Pool.Exec(context.Background(), `insert into approvals(id,action,requester_id,target_type,target_id,payload,status,reason,expires_at,created_at)
		values($1,'work.publish',$2,'work',$3,$4::jsonb,'pending','首次公开',$5,now())`,
		approvalID, owner.userID, workID, payload, time.Now().UTC().Add(time.Hour)); err != nil {
		t.Fatalf("插入待审批记录失败: %v", err)
	}
	status, body, _ := admin.json(http.MethodPost, "/api/approvals/"+approvalID+"/approve", map[string]any{"reason": "尝试批准"}, nil)
	code := ""
	if errObj, ok := body["error"].(map[string]any); ok {
		code, _ = errObj["code"].(string)
	}
	if status != http.StatusConflict || (code != "license_conflict" && code != "legal_confirmation_required") {
		t.Fatalf("审批执行应因法务冲突失效 409，实际 %d %+v", status, body)
	}
	var approvalStatus, workVisibility string
	if err := e.store.Pool.QueryRow(context.Background(), `select status from approvals where id=$1`, approvalID).Scan(&approvalStatus); err != nil {
		t.Fatal(err)
	}
	if err := e.store.Pool.QueryRow(context.Background(), `select visibility from works where id=$1`, workID).Scan(&workVisibility); err != nil {
		t.Fatal(err)
	}
	if approvalStatus == "approved" || workVisibility == "public" {
		t.Fatalf("法务冲突时审批不得批准、作品不得公开: approval=%s visibility=%s", approvalStatus, workVisibility)
	}
}

// insertLegacyPublished 直插一个“已发布但法务未确认/扫描阻断”的历史版本，模拟 R-01 旧固定版。
func insertLegacyPublished(t *testing.T, e *testEnv, sourceVersionID, newID, semver string, conflict bool, scanBlocked bool) {
	t.Helper()
	legal := `{"license":{"confidence":"high","conflict":false},"needsConfirmation":false}`
	if conflict {
		legal = `{"license":{"confidence":"high","conflict":true},"needsConfirmation":true}`
	}
	scanState, scanFindings := "passed", `[]`
	if scanBlocked {
		scanState = "blocked"
		scanFindings = `[{"code":"private_key","severity":"block","path":"index.html","line":1}]`
	}
	_, err := e.store.Pool.Exec(context.Background(), `insert into work_versions(id,work_id,semver,status,prerelease,files,license,copyright,
		license_source,legal_detection,scan_state,scan_findings,digest,manifest_sha256,dist_sha256,dist_size,dist_format,preview_entry,created_at,published_at)
		select $1, work_id, $2, 'published', false, files, license, copyright, 'detected', $3::jsonb, $4, $5::jsonb,
			digest, manifest_sha256, dist_sha256, dist_size, dist_format, preview_entry, now(), now()
		from work_versions where id=$6`, newID, semver, legal, scanState, scanFindings, sourceVersionID)
	if err != nil {
		t.Fatalf("插入历史未确认已发布版本失败: %v", err)
	}
}

// TestR01LegacyUnconfirmedVersionHidden 覆盖 R-01：公开作品中历史未确认版本在 works 详情/固定版/
// 版本列表/票据/默认解析全部隐藏；owner 治理读仍可见；公开切换校验所有已发布版本。
func TestR01LegacyUnconfirmedVersionHidden(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "R01 旧版作者")
	admin := e.register(t, "R01 旧版管理员")
	e.promoteAdmin(t, admin)
	anon := e.newClient()
	anon.t = t
	workID := owner.createWork("R01 旧版作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("r01 clean"))
	vID := v["id"].(string)
	e.publishPublic(t, owner, nil, workID, vID)
	legacyID, legacySemver := "ver_r01_legacy", "2.0.0"
	insertLegacyPublished(t, e, vID, legacyID, legacySemver, true, false)

	// 匿名固定版（ID 与 SemVer）都 404 version_not_found。
	for _, sel := range []string{url.QueryEscape(legacyID), url.QueryEscape(legacySemver)} {
		status, body, hdr := anon.json(http.MethodGet, "/api/works/"+workID+"?version="+sel, nil, nil)
		if status != http.StatusNotFound || body["error"].(map[string]any)["code"] != "version_not_found" {
			t.Fatalf("未确认旧版 %s 匿名详情期望 404 version_not_found，实际 %d %+v", sel, status, body)
		}
		if cc := hdr.Get("Cache-Control"); cc != "private, no-store" {
			t.Fatalf("未确认旧版 404 缓存应为 private,no-store，实际 %q", cc)
		}
	}
	// 版本列表不包含；默认版本仍指向已确认正式版。
	list := anon.mustStatus(http.StatusOK, http.MethodGet, "/api/works/"+workID+"/versions", nil)
	for _, item := range list["items"].([]any) {
		if item.(map[string]any)["id"] == legacyID {
			t.Fatalf("未确认旧版不得出现在匿名版本列表: %+v", item)
		}
	}
	detail := anon.mustStatus(http.StatusOK, http.MethodGet, "/api/works/"+workID, nil)
	if ver := detail["version"].(map[string]any); ver["id"] != vID {
		t.Fatalf("默认版本应回退到已确认版 %s，实际 %+v", vID, ver["id"])
	}
	// 票据（下载/预览）均不可签发。
	for _, kind := range []string{"download-ticket", "preview-ticket"} {
		status, body, _ := anon.json(http.MethodPost, "/api/works/"+workID+"/versions/"+legacyID+"/"+kind, map[string]any{}, nil)
		if status != http.StatusNotFound || body["error"].(map[string]any)["code"] != "version_not_found" {
			t.Fatalf("未确认旧版 %s 期望 404 version_not_found，实际 %d %+v", kind, status, body)
		}
	}
	// owner 治理读可见固定版（含 legalDetection），但缓存 private,no-store。
	status, ownerDetail, hdr := owner.json(http.MethodGet, "/api/works/"+workID+"?version="+url.QueryEscape(legacyID), nil, nil)
	if status != http.StatusOK {
		t.Fatalf("owner 治理读未确认旧版应 200，实际 %d", status)
	}
	if cc := hdr.Get("Cache-Control"); cc != "private, no-store" {
		t.Fatalf("owner 响应缓存应 private,no-store，实际 %q", cc)
	}
	if ownerDetail["version"].(map[string]any)["legalDetection"] == nil {
		t.Fatalf("owner 应看到 legalDetection 证据用于修复")
	}
	// 公开切换校验所有已发布版本：私有作品直插未确认 published 后切换公开必须 409。
	privateWork := owner.createWork("R01 切换作品", "site")
	pv := owner.createVersion(privateWork, "v1.0.0", "index.html", htmlDoc("switch clean"))
	pvID := pv["id"].(string)
	owner.publish(privateWork, pvID)
	insertLegacyPublished(t, e, pvID, "ver_r01_switch_legacy", "2.0.0", true, false)
	status, body, _ := owner.json(http.MethodPatch, "/api/works/"+privateWork, map[string]any{"visibility": "public"}, nil)
	if status != http.StatusConflict {
		t.Fatalf("含未确认已发布版本的公开切换期望 409，实际 %d %+v", status, body)
	}
	code := body["error"].(map[string]any)["code"]
	if code != "license_conflict" && code != "legal_confirmation_required" {
		t.Fatalf("公开切换错误码期望 license_conflict/legal_confirmation_required，实际 %v", code)
	}
}

// TestR02CacheByViewer 覆盖 R-02：只有匿名公开表示公共缓存；owner/登录/特权/拒绝响应 private,no-store，
// 且匿名↔owner 顺序请求不得泄漏 legalDetection 或污染缓存头。
func TestR02CacheByViewer(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "R02 缓存作者")
	stranger := e.register(t, "R02 缓存路人")
	anon := e.newClient()
	anon.t = t
	workID := owner.createWork("R02 缓存作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("r02 cache"))
	vID := v["id"].(string)
	e.publishPublic(t, owner, nil, workID, vID)
	insertLegacyPublished(t, e, vID, "ver_r02_legacy", "2.0.0", true, false)

	check := func(client *testClient, path, wantCC string, wantLegal bool) {
		t.Helper()
		status, body, hdr := client.json(http.MethodGet, path, nil, nil)
		if status != http.StatusOK {
			t.Fatalf("%s 期望 200，实际 %d %+v", path, status, body)
		}
		if cc := hdr.Get("Cache-Control"); cc != wantCC {
			t.Fatalf("%s Cache-Control=%q，期望 %q", path, cc, wantCC)
		}
		vary := strings.Join(hdr.Values("Vary"), ",")
		if wantCC != "public, max-age=30, must-revalidate" {
			if !strings.Contains(vary, "Cookie") || !strings.Contains(vary, "Authorization") {
				t.Fatalf("%s 缺少 Vary Cookie/Authorization: %q", path, vary)
			}
		}
		if wantLegal {
			if body["version"].(map[string]any)["legalDetection"] == nil {
				t.Fatalf("%s 应包含 legalDetection", path)
			}
		} else if body["version"] != nil && body["version"].(map[string]any)["legalDetection"] != nil {
			t.Fatalf("%s 匿名响应不得包含 legalDetection", path)
		}
	}
	// 顺序 1：匿名 → owner（固定未确认旧版）→ 匿名；缓存头与正文互不污染。
	check(anon, "/api/works/"+workID, "public, max-age=30, must-revalidate", false)
	check(owner, "/api/works/"+workID+"?version="+url.QueryEscape("ver_r02_legacy"), "private, no-store", true)
	check(anon, "/api/works/"+workID, "public, max-age=30, must-revalidate", false)
	// 登录普通用户一律 private,no-store。
	check(stranger, "/api/works/"+workID, "private, no-store", false)
	// 列表按 viewer 分流。
	checkList := func(client *testClient, want string) {
		t.Helper()
		status, _, hdr := client.json(http.MethodGet, "/api/works?limit=5", nil, nil)
		if status != http.StatusOK || hdr.Get("Cache-Control") != want {
			t.Fatalf("列表缓存期望 %q，实际 status=%d cc=%q", want, status, hdr.Get("Cache-Control"))
		}
	}
	checkList(anon, "public, max-age=30, must-revalidate")
	checkList(owner, "private, no-store")
	// 拒绝响应（私有作品匿名 404）也 private,no-store。
	privateID := owner.createWork("R02 私有作品", "site")
	pv := owner.createVersion(privateID, "v1.0.0", "index.html", htmlDoc("private cache"))
	owner.publish(privateID, pv["id"].(string))
	status, _, hdr := anon.json(http.MethodGet, "/api/works/"+privateID, nil, nil)
	if status != http.StatusNotFound || hdr.Get("Cache-Control") != "private, no-store" {
		t.Fatalf("私有 404 期望 private,no-store，实际 %d %q", status, hdr.Get("Cache-Control"))
	}
}

// TestA01SameValueVisibilityGuard 同值可见性请求必须先鉴权/状态再幂等。
func TestA01SameValueVisibilityGuard(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "A01 作者")
	stranger := e.register(t, "A01 路人")
	workID := owner.createWork("A01 同值作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("a01"))
	vID := v["id"].(string)
	e.publishPublic(t, owner, nil, workID, vID)
	// 非作者对已公开作品同值 PATCH 必须在幂等短路前被拒绝，不能拿到卡片。
	status, body, _ := stranger.json(http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"}, nil)
	if status == http.StatusOK {
		t.Fatalf("非作者同值可见性请求不应 200: %+v", body)
	}
	// 作者同值仍幂等 200。
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"})
	// 归档后同值 public 必须先返回 409 work_archived，而不是幂等 200。
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/archive", map[string]any{})
	status, body, _ = owner.json(http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"}, nil)
	if status != http.StatusConflict || body["error"].(map[string]any)["code"] != "work_archived" {
		t.Fatalf("归档后同值公开期望 409 work_archived，实际 %d %+v", status, body)
	}
}

// TestA02ModerationSummarySplit 作者摘要与管理员治理分流；私有从未公开目标对管理员 404。
func TestA02ModerationSummarySplit(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "A02 作者")
	admin := e.register(t, "A02 管理员")
	stranger := e.register(t, "A02 路人")
	e.promoteAdmin(t, admin)
	privateID := owner.createWork("A02 私有作品", "site")
	pv := owner.createVersion(privateID, "v1.0.0", "index.html", htmlDoc("a02 private"))
	owner.publish(privateID, pv["id"].(string))
	// 管理员不能读从未公开私有作品的治理摘要（无 break-glass）。
	if status, _, _ := admin.json(http.MethodGet, "/api/works/"+privateID+"/moderation", nil, nil); status != http.StatusNotFound {
		t.Fatalf("管理员读私有作品治理摘要期望 404，实际 %d", status)
	}
	// 非作者普通用户 404。
	if status, _, _ := stranger.json(http.MethodGet, "/api/works/"+privateID+"/moderation", nil, nil); status != http.StatusNotFound {
		t.Fatalf("路人读治理摘要期望 404，实际 %d", status)
	}
	// 作者摘要成功且不含 reasonInternal。
	ownerResp := owner.mustStatus(http.StatusOK, http.MethodGet, "/api/works/"+privateID+"/moderation", nil)
	if _, has := ownerResp["reasonInternal"]; has {
		t.Fatalf("作者摘要不得包含内部理由: %+v", ownerResp)
	}
}

// TestA03WithdrawRevokesPreview 私有 owner 撤回后旧预览 URL 失效且新预览票据 404。
func TestA03WithdrawRevokesPreview(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "A03 作者")
	workID := owner.createWork("A03 撤回作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("a03 preview"))
	vID := v["id"].(string)
	owner.publish(workID, vID)
	// 架构清理：预览是字节能力，私有作品任何角色都不得签发预览票。
	if status, body, _ := owner.json(http.MethodPost, "/api/works/"+workID+"/versions/"+vID+"/preview-ticket", map[string]any{}, nil); status == http.StatusOK {
		t.Fatalf("私有作品不应签发预览票: %d %+v", status, body)
	}
	// 公开后预览票可兑；撤回后旧 URL 必须失效、新票 404。
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"})
	ticket := owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/versions/"+vID+"/preview-ticket", nil)
	urlOld := ticket["url"].(string)
	if status, _, body := fetchURL(t, urlOld); status != http.StatusOK || !strings.Contains(string(body), "a03 preview") {
		t.Fatalf("撤回前预览票应可兑换: %d %s", status, body)
	}
	owner.mustStatus(http.StatusOK, http.MethodPost, "/api/works/"+workID+"/versions/"+vID+"/withdraw", map[string]any{"reason": "A03 撤回"})
	if status, _, _ := fetchURL(t, urlOld); status == http.StatusOK {
		t.Fatalf("撤回后旧预览 URL 必须失效")
	}
	status, body, _ := owner.json(http.MethodPost, "/api/works/"+workID+"/versions/"+vID+"/preview-ticket", map[string]any{}, nil)
	if status != http.StatusNotFound {
		t.Fatalf("撤回版本新预览票据期望 404，实际 %d %+v", status, body)
	}
}

// TestA04AppealRejectAudit 驳回申诉也必须返回真实 aud_ 且审计落库。
func TestA04AppealRejectAudit(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "A04 作者")
	admin := e.register(t, "A04 管理员")
	e.promoteAdmin(t, admin)
	workID := owner.createWork("A04 申诉作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("a04 appeal"))
	vID := v["id"].(string)
	e.publishPublic(t, owner, nil, workID, vID)
	admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/works/"+workID+"/takedown", map[string]any{
		"category": "other", "internalReason": "A04 下架理由说明不少于十个字符",
	})
	appeal := owner.mustStatus(http.StatusCreated, http.MethodPost, "/api/works/"+workID+"/appeals", map[string]any{
		"message": "A04 申诉说明不少于十个字符",
	})
	appealID := appeal["id"].(string)
	decide := admin.mustStatus(http.StatusOK, http.MethodPost, "/api/admin/appeals/"+appealID+"/decide", map[string]any{
		"decision": "rejected", "reason": "A04 驳回理由",
	})
	auditID, _ := decide["auditId"].(string)
	if !strings.HasPrefix(auditID, "aud_") {
		t.Fatalf("驳回申诉必须返回真实 aud_ auditId: %+v", decide)
	}
	var count int
	if err := e.store.Pool.QueryRow(context.Background(), `select count(*) from audit where id=$1 and action='appeal.decide' and result='success'`, auditID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("驳回申诉审计应落库: count=%d err=%v", count, err)
	}
}

// TestA06AutoPendingApprovalDisabled auto 模式遗留 pending 审批不可执行、审批列表不可用。
func TestA06AutoPendingApprovalDisabled(t *testing.T) {
	e := getEnv(t) // 默认 auto
	owner := e.register(t, "A06 作者")
	admin := e.register(t, "A06 管理员")
	e.promoteAdmin(t, admin)
	workID := owner.createWork("A06 遗留审批作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("a06"))
	owner.publish(workID, v["id"].(string))
	approvalID := "apr_a06_legacy"
	var revision int
	if err := e.store.Pool.QueryRow(context.Background(), `select revision from works where id=$1`, workID).Scan(&revision); err != nil {
		t.Fatal(err)
	}
	payload := fmt.Sprintf(`{"visibility":"public","revision":%d,"title":"A06 遗留审批作品"}`, revision)
	if _, err := e.store.Pool.Exec(context.Background(), `insert into approvals(id,action,requester_id,target_type,target_id,payload,status,reason,expires_at,created_at)
		values($1,'work.publish',$2,'work',$3,$4::jsonb,'pending','首次公开',$5,now())`,
		approvalID, owner.userID, workID, payload, time.Now().UTC().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	status, body, _ := admin.json(http.MethodPost, "/api/approvals/"+approvalID+"/approve", map[string]any{"reason": "尝试批准"}, nil)
	if status != http.StatusConflict || body["error"].(map[string]any)["code"] != "manual_mode_disabled" {
		t.Fatalf("auto 模式遗留审批期望 409 manual_mode_disabled，实际 %d %+v", status, body)
	}
	if status, body, _ := admin.json(http.MethodGet, "/api/approvals", nil, nil); status != http.StatusConflict || body["error"].(map[string]any)["code"] != "manual_mode_disabled" {
		t.Fatalf("auto 模式审批列表期望 409 manual_mode_disabled，实际 %d %+v", status, body)
	}
	var approvalStatus, visibility string
	_ = e.store.Pool.QueryRow(context.Background(), `select status from approvals where id=$1`, approvalID).Scan(&approvalStatus)
	_ = e.store.Pool.QueryRow(context.Background(), `select visibility from works where id=$1`, workID).Scan(&visibility)
	if approvalStatus == "approved" || visibility == "public" {
		t.Fatalf("auto 模式不得执行遗留审批: approval=%s visibility=%s", approvalStatus, visibility)
	}
}

// TestA05SlugTombstoneClaim 删除后墓碑期不可复用 slug；改名命中墓碑 409 + suggestions；
// 同 title 重建得到新 packageName（旧固定包引用不被换包）。
func TestA05SlugTombstoneClaim(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "A05 墓碑作者")
	workID := owner.createWork("A05 墓碑作品", "site")
	v := owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("a05 tombstone"))
	vID := v["id"].(string)
	e.publishPublic(t, owner, nil, workID, vID)
	var oldSlug, oldPackage string
	if err := e.store.Pool.QueryRow(context.Background(), `select slug from works where id=$1`, workID).Scan(&oldSlug); err != nil || oldSlug == "" {
		t.Fatalf("读取旧 slug 失败: %q %v", oldSlug, err)
	}
	oldPackage = "@" + owner.username + "/" + oldSlug
	owner.mustStatus(http.StatusOK, http.MethodDelete, "/api/works/"+workID, nil)
	// 同 title 重建：墓碑占用旧 slug，新作品必须得到不同 packageName。
	recreatedID := owner.createWork("A05 墓碑作品", "site")
	var newSlug string
	if err := e.store.Pool.QueryRow(context.Background(), `select slug from works where id=$1`, recreatedID).Scan(&newSlug); err != nil {
		t.Fatalf("读取新 slug 失败: %v", err)
	}
	newPackage := "@" + owner.username + "/" + newSlug
	if newSlug == "" || newPackage == oldPackage {
		t.Fatalf("墓碑期同 title 重建不得复用旧 packageName: old=%s new=%s", oldPackage, newPackage)
	}
	// 旧固定包引用必须 404（作品已删除），不得被新作品接管。
	if status, _, _ := owner.json(http.MethodGet, "/api/packages/"+owner.username+"/"+oldSlug, nil, nil); status != http.StatusNotFound {
		t.Fatalf("旧固定包引用期望 404，实际 %d", status)
	}
	// 改名显式命中墓碑 slug → 409 slug_taken + suggestions。
	renameID := recreatedID
	status, body, _ := owner.json(http.MethodPatch, "/api/works/"+renameID, map[string]any{"slug": oldSlug}, nil)
	if status != http.StatusConflict || body["error"].(map[string]any)["code"] != "slug_taken" {
		t.Fatalf("改名到墓碑 slug 期望 409 slug_taken，实际 %d %+v", status, body)
	}
	details, _ := body["error"].(map[string]any)["details"].(map[string]any)
	suggestions, _ := details["suggestions"].([]any)
	if len(suggestions) == 0 {
		t.Fatalf("墓碑冲突应返回 suggestions: %+v", body)
	}
}

// TestS01MergedPackageUpTo100MiB S-01：合并后 12.5MiB 包可建版（单文件仍 ≤10MiB），
// 不再出现“上传成功、建版 400”的旧 10MiB 上限；小文件读取成功。
func TestS01MergedPackageUpTo100MiB(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "S01 大包作者")
	workID := owner.createWork("S01 大包作品", "skill")
	big := make([]byte, 6<<20) // ~6MiB 随机字节，单文件 <10MiB，避免 zip 高压缩比
	if _, err := cryptorand.Read(big); err != nil {
		t.Fatal(err)
	}
	zipData := mustZip(t, map[string][]byte{
		"SKILL.md":        []byte("---\nname: s01-big\ndescription: S01 大包夹具\n---\n# S01\n"),
		"assets/big1.bin": big,
		"assets/big2.bin": big,
		"index.html":      htmlDoc("s01 big package"),
	})
	if int64(len(zipData)) <= 10<<20 {
		t.Fatalf("夹具应 >10MiB 且 ≤100MiB，实际 %d", len(zipData))
	}
	v := owner.createVersion(workID, "v1.0.0", "bundle.zip", zipData)
	vID := v["id"].(string)
	// 文件正文是分发字节：S-01 读取验证放在作品公开（可分发）之后。
	owner.confirmVersionLegal(workID, vID)
	owner.publish(workID, vID)
	owner.mustStatus(http.StatusOK, http.MethodPatch, "/api/works/"+workID, map[string]any{"visibility": "public"})
	// 小文件读取成功；大包不再被 10MiB 旧上限拒绝。
	file := owner.mustStatus(http.StatusOK, http.MethodGet, "/api/works/"+workID+"/versions/"+vID+"/file?path=SKILL.md", nil)
	if text, _ := file["text"].(string); !strings.Contains(text, "S01") {
		t.Fatalf("SKILL.md 读取内容不符: %+v", file)
	}
	files := owner.mustStatus(http.StatusOK, http.MethodGet, "/api/works/"+workID+"/versions/"+vID+"/files", nil)
	if len(files["items"].([]any)) < 3 {
		t.Fatalf("大包文件清单不完整: %+v", files)
	}
}

func TestMyWorksDraftVersionCountP1(t *testing.T) {
	e := getEnv(t)
	owner := e.register(t, "草稿计数作者")
	workID := owner.createWork("草稿计数作品", "site")
	owner.createVersion(workID, "v1.0.0", "index.html", htmlDoc("draft count"))

	out := owner.mustStatus(http.StatusOK, http.MethodGet, "/api/me/works", nil)
	items, _ := out["items"].([]any)
	var found map[string]any
	for _, raw := range items {
		card, _ := raw.(map[string]any)
		if card["id"] == workID {
			found = card
			break
		}
	}
	if found == nil {
		t.Fatalf("/api/me/works 缺少作品 %s: %+v", workID, out)
	}
	count, _ := found["draftVersionCount"].(float64)
	if count != 1 {
		t.Fatalf("owner 草稿数期望 1，实际 %+v", found["draftVersionCount"])
	}
}
