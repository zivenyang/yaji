package reports_test

// 本文件是 Reports 服务层的真实 PostgreSQL 集成测试（隔离库）。
//
// 运行方式（隔离库，禁止开发库）：
//
//	YAJI_TEST_DATABASE_URL=postgres://... go test ./internal/reports -count=1 -run Integration
//
// 未设置环境变量时整体 skip（不冒充通过）。

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"yaji/internal/db"
	"yaji/internal/ids"
	"yaji/internal/reports"
)

var (
	reportsTestOnce  sync.Once
	reportsTestStore *db.Store
	reportsTestErr   error
)

func reportsStore(t *testing.T) *db.Store {
	t.Helper()
	if os.Getenv("YAJI_DISABLE_INTEGRATION") == "1" {
		t.Skip("集成测试被 YAJI_DISABLE_INTEGRATION=1 禁止")
	}
	url := strings.TrimSpace(os.Getenv("YAJI_TEST_DATABASE_URL"))
	if url == "" {
		t.Skip("需要 YAJI_TEST_DATABASE_URL（隔离 PostgreSQL），缺少环境时跳过")
	}
	reportsTestOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		reportsTestStore, reportsTestErr = db.Open(ctx, url)
		if reportsTestErr == nil {
			reportsTestErr = db.Migrate(ctx, reportsTestStore)
		}
	})
	if reportsTestErr != nil {
		t.Fatalf("初始化隔离集成库失败: %v", reportsTestErr)
	}
	return reportsTestStore
}

func seedUser(t *testing.T, store *db.Store, role string) string {
	t.Helper()
	if role == "" {
		role = "member"
	}
	id := ids.New("usr")
	username := "rit_" + strings.TrimPrefix(id, "usr_")
	if _, err := store.Exec(context.Background(), `insert into users(id,username,display_name,issuer,subject,role,status,created_at,updated_at)
		values($1,$2,'举报集成测试用户','https://test.invalid',gen_random_uuid(),$3,'active',now(),now())`, id, username, role); err != nil {
		t.Fatalf("插入测试用户失败: %v", err)
	}
	return id
}

func seedWork(t *testing.T, store *db.Store, ownerID, visibility string) string {
	t.Helper()
	id := ids.New("wk")
	slug := "rit-" + strings.TrimPrefix(id, "wk_")
	everPublic := visibility == "public"
	var publishedAt *time.Time
	if everPublic {
		now := time.Now().UTC()
		publishedAt = &now
	}
	if _, err := store.Exec(context.Background(), `insert into works(
			id,owner_id,title,kind,summary,visibility,allow_fork,featured,tags,cover,environment,network,
			revision,ever_public,published_at,created_at,updated_at,slug,kind_source,issues_visibility,issues_enabled)
		values($1,$2,'举报集成测试作品','doc','',$3,true,false,'{}','','','',1,$4,$5,now(),now(),$6,'auto','internal',true)`,
		id, ownerID, visibility, everPublic, publishedAt, slug); err != nil {
		t.Fatalf("插入测试作品失败: %v", err)
	}
	return id
}

func seedVersion(t *testing.T, store *db.Store, workID string) string {
	t.Helper()
	id := ids.New("ver")
	semver := fmt.Sprintf("1.1.%d", time.Now().UnixNano()%1_000_000)
	now := time.Now().UTC()
	if _, err := store.Exec(context.Background(), `insert into work_versions(id,work_id,semver,status,digest,created_at,published_at)
		values($1,$2,$3,'published','sha256:reports-integration',$4,$4)`, id, workID, semver, now); err != nil {
		t.Fatalf("插入测试版本失败: %v", err)
	}
	return id
}

func reportCode(err error) string {
	if err == nil {
		return ""
	}
	if de := reports.AsError(err); de != nil {
		return de.Code
	}
	return "非领域错误:" + err.Error()
}

func submit(t *testing.T, svc *reports.Service, workID, reporterID, category, detail, versionID string) *reports.Report {
	t.Helper()
	rp, err := svc.Submit(context.Background(), reports.SubmitInput{
		WorkID: workID, ReporterID: reporterID, Category: category, Detail: detail,
		VersionID: versionID, Now: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("提交举报失败: %v", err)
	}
	return rp
}

// TestIntegrationReportSubmitAndValidation 验证分类/详情长度/版本同作品校验。
func TestIntegrationReportSubmitAndValidation(t *testing.T) {
	store := reportsStore(t)
	owner := seedUser(t, store, "member")
	reporter := seedUser(t, store, "member")
	workID := seedWork(t, store, owner, "public")
	versionID := seedVersion(t, store, workID)
	otherWork := seedWork(t, store, owner, "public")
	foreignVersion := seedVersion(t, store, otherWork)
	svc := reports.New(store)

	if _, err := svc.Submit(context.Background(), reports.SubmitInput{
		WorkID: workID, ReporterID: reporter, Category: "quality", Detail: "这是一个足够长的举报详情",
		Now: time.Now().UTC(),
	}); reportCode(err) != "invalid" {
		t.Fatalf("非法分类应 invalid，实际 %v", err)
	}
	if _, err := svc.Submit(context.Background(), reports.SubmitInput{
		WorkID: workID, ReporterID: reporter, Category: "copyright", Detail: "太短",
		Now: time.Now().UTC(),
	}); reportCode(err) != "invalid" {
		t.Fatalf("过短详情应 invalid，实际 %v", err)
	}
	if _, err := svc.Submit(context.Background(), reports.SubmitInput{
		WorkID: workID, ReporterID: reporter, Category: "copyright",
		Detail: "版本不属于目标作品的举报详情", VersionID: foreignVersion, Now: time.Now().UTC(),
	}); reportCode(err) != "version_not_found" {
		t.Fatalf("跨作品版本应 version_not_found，实际 %v", err)
	}
	rp := submit(t, svc, workID, reporter, "copyright", "该作品疑似包含未授权转载内容，请核实", versionID)
	if rp.Status != reports.StatusOpen || rp.VersionID == nil || *rp.VersionID != versionID {
		t.Fatalf("提交结果不符合预期: %+v", rp)
	}
	got, err := svc.GetByID(context.Background(), rp.ID)
	if err != nil || got.ReporterID != reporter {
		t.Fatalf("读取举报失败: %+v %v", got, err)
	}
}

// TestIntegrationReportDecideStateMachine 验证 open→reviewing→resolved|dismissed 与终态 409。
func TestIntegrationReportDecideStateMachine(t *testing.T) {
	store := reportsStore(t)
	owner := seedUser(t, store, "member")
	reporter := seedUser(t, store, "member")
	admin := seedUser(t, store, "admin")
	workID := seedWork(t, store, owner, "public")
	svc := reports.New(store)

	// open → reviewing → resolved。
	rp := submit(t, svc, workID, reporter, "malware", "疑似恶意脚本，请在隔离环境核实", "")
	reviewing, err := svc.Decide(context.Background(), reports.DecideInput{
		ReportID: rp.ID, ActorID: admin, Decision: reports.DecisionReviewing,
		InternalReason: "已进入人工复核", Now: time.Now().UTC(),
	})
	if err != nil || reviewing.Status != reports.StatusReviewing || reviewing.HandledBy == nil || *reviewing.HandledBy != admin {
		t.Fatalf("open→reviewing 失败: %+v %v", reviewing, err)
	}
	resolved, err := svc.Decide(context.Background(), reports.DecideInput{
		ReportID: rp.ID, ActorID: admin, Decision: reports.DecisionResolved,
		InternalReason: "确认存在风险", Resolution: "已移除相关版本", Now: time.Now().UTC(),
	})
	if err != nil || resolved.Status != reports.StatusResolved || resolved.Resolution == nil || *resolved.Resolution != "已移除相关版本" {
		t.Fatalf("reviewing→resolved 失败: %+v %v", resolved, err)
	}
	if resolved.InternalReason == nil || *resolved.InternalReason != "确认存在风险" {
		t.Fatalf("管理员表示应包含内部理由: %+v", resolved)
	}
	// 终态再次处置：409 report_not_open。
	if _, err := svc.Decide(context.Background(), reports.DecideInput{
		ReportID: rp.ID, ActorID: admin, Decision: reports.DecisionDismissed,
		InternalReason: "再试一次", Resolution: "再试一次", Now: time.Now().UTC(),
	}); reportCode(err) != "report_not_open" {
		t.Fatalf("终态再次处置应 report_not_open，实际 %v", err)
	}

	// open 直接 dismissed。
	rp2 := submit(t, svc, workID, reporter, "spam", "该内容疑似垃圾广告推广，请核实处理", "")
	dismissed, err := svc.Decide(context.Background(), reports.DecideInput{
		ReportID: rp2.ID, ActorID: admin, Decision: reports.DecisionDismissed,
		InternalReason: "证据不足", Resolution: "维持现状", Now: time.Now().UTC(),
	})
	if err != nil || dismissed.Status != reports.StatusDismissed {
		t.Fatalf("open→dismissed 失败: %+v %v", dismissed, err)
	}

	// resolved 缺少 resolution → 400 invalid（不写库）。
	rp3 := submit(t, svc, workID, reporter, "other", "这是一个需要人工核实的其他类举报", "")
	if _, err := svc.Decide(context.Background(), reports.DecideInput{
		ReportID: rp3.ID, ActorID: admin, Decision: reports.DecisionResolved,
		InternalReason: "确认", Now: time.Now().UTC(),
	}); reportCode(err) != "invalid" {
		t.Fatalf("resolved 缺少 resolution 应 invalid，实际 %v", err)
	}
	if _, err := svc.Decide(context.Background(), reports.DecideInput{
		ReportID: rp3.ID, ActorID: admin, Decision: "accept",
		InternalReason: "确认", Resolution: "结果", Now: time.Now().UTC(),
	}); reportCode(err) != "invalid" {
		t.Fatalf("未知 decision 应 invalid，实际 %v", err)
	}
	// 状态机失败不应写入状态：仍是 open。
	after, err := svc.GetByID(context.Background(), rp3.ID)
	if err != nil || after.Status != reports.StatusOpen {
		t.Fatalf("失败处置不应改变状态: %+v %v", after, err)
	}
}

// TestIntegrationReportListPrivacy 验证提交者列表隔离与管理员队列只含曾公开作品。
func TestIntegrationReportListPrivacy(t *testing.T) {
	store := reportsStore(t)
	owner := seedUser(t, store, "member")
	reporterA := seedUser(t, store, "member")
	reporterB := seedUser(t, store, "member")
	publicWork := seedWork(t, store, owner, "public")
	privateWork := seedWork(t, store, owner, "private")
	svc := reports.New(store)

	rpA := submit(t, svc, publicWork, reporterA, "privacy", "疑似泄露个人隐私信息，请立即核实", "")
	rpB := submit(t, svc, publicWork, reporterB, "harassment", "疑似骚扰内容，请在治理后台核实", "")
	rpPrivate := submit(t, svc, privateWork, reporterA, "other", "私有作品的举报仅管理员可调查核实", "")

	mine, err := svc.List(context.Background(), reports.ListFilter{ReporterID: reporterA, Limit: 50})
	if err != nil {
		t.Fatalf("读取我的举报失败: %v", err)
	}
	idsSeen := map[string]bool{}
	for _, rp := range mine.Items {
		idsSeen[rp.ID] = true
	}
	if !idsSeen[rpA.ID] || !idsSeen[rpPrivate.ID] || idsSeen[rpB.ID] {
		t.Fatalf("提交者列表应只含自己的举报: %+v", idsSeen)
	}
	// 管理员队列（无 ReporterID 过滤）只返回 ever_public 作品的候选。
	adminPage, err := svc.List(context.Background(), reports.ListFilter{Limit: 100})
	if err != nil {
		t.Fatalf("读取管理员举报队列失败: %v", err)
	}
	queue := map[string]bool{}
	for _, rp := range adminPage.Items {
		queue[rp.ID] = true
		if rp.ID == rpPrivate.ID {
			t.Fatalf("私有（从未公开）作品的举报不应进入管理员队列")
		}
	}
	if !queue[rpA.ID] || !queue[rpB.ID] {
		t.Fatalf("公开作品举报应进入管理员队列: %+v", queue)
	}
}
