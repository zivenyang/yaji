package issues_test

// 本文件是 Issues 服务层的真实 PostgreSQL 集成测试（隔离库）。
//
// 与纯规则单测不同：编号并发、限流计数、评论锁定/限流、fixedVersion 校验、
// 归档/下架冻结、标签懒初始化等依赖 DB 事务语义，必须在真实 PostgreSQL 上验证。
//
// 运行方式（隔离库，禁止开发库）：
//
//	YAJI_TEST_DATABASE_URL=postgres://... go test ./internal/issues -count=1 -run Integration
//
// 未设置环境变量时整体 skip（不冒充通过）；需要 PostgreSQL 13+（与生产一致）。

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"yaji/internal/db"
	"yaji/internal/ids"
	"yaji/internal/issues"
	"yaji/internal/notifications"
)

var (
	issuesTestOnce  sync.Once
	issuesTestStore *db.Store
	issuesTestErr   error
)

func issuesStore(t *testing.T) *db.Store {
	t.Helper()
	if os.Getenv("YAJI_DISABLE_INTEGRATION") == "1" {
		t.Skip("集成测试被 YAJI_DISABLE_INTEGRATION=1 禁止")
	}
	url := strings.TrimSpace(os.Getenv("YAJI_TEST_DATABASE_URL"))
	if url == "" {
		t.Skip("需要 YAJI_TEST_DATABASE_URL（隔离 PostgreSQL），缺少环境时跳过")
	}
	issuesTestOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		issuesTestStore, issuesTestErr = db.Open(ctx, url)
		if issuesTestErr == nil {
			issuesTestErr = db.Migrate(ctx, issuesTestStore)
		}
	})
	if issuesTestErr != nil {
		t.Fatalf("初始化隔离集成库失败: %v", issuesTestErr)
	}
	return issuesTestStore
}

func seedUser(t *testing.T, store *db.Store, role string) string {
	t.Helper()
	if role == "" {
		role = "member"
	}
	id := ids.New("usr")
	username := "it_" + strings.TrimPrefix(id, "usr_")
	if _, err := store.Exec(context.Background(), `insert into users(id,username,display_name,issuer,subject,role,status,created_at,updated_at)
		values($1,$2,'集成测试用户','https://test.invalid',gen_random_uuid(),$3,'active',now(),now())`, id, username, role); err != nil {
		t.Fatalf("插入测试用户失败: %v", err)
	}
	return id
}

func seedWork(t *testing.T, store *db.Store, ownerID, visibility, issuesVisibility string, enabled bool) string {
	t.Helper()
	id := ids.New("wk")
	slug := "it-" + strings.TrimPrefix(id, "wk_")
	everPublic := visibility == "public"
	var publishedAt *time.Time
	if everPublic {
		now := time.Now().UTC()
		publishedAt = &now
	}
	if _, err := store.Exec(context.Background(), `insert into works(
			id,owner_id,title,kind,summary,visibility,allow_fork,featured,tags,cover,environment,network,
			revision,ever_public,published_at,created_at,updated_at,slug,kind_source,issues_visibility,issues_enabled)
		values($1,$2,'集成测试作品','doc','',$3,true,false,'{}','','','',1,$4,$5,now(),now(),$6,'auto',$7,$8)`,
		id, ownerID, visibility, everPublic, publishedAt, slug, issuesVisibility, enabled); err != nil {
		t.Fatalf("插入测试作品失败: %v", err)
	}
	return id
}

var issueVersionSeq int64

func seedVersion(t *testing.T, store *db.Store, workID string, publishedAt *time.Time) string {
	t.Helper()
	id := ids.New("ver")
	semver := fmt.Sprintf("1.0.%d", atomic.AddInt64(&issueVersionSeq, 1))
	if _, err := store.Exec(context.Background(), `insert into work_versions(id,work_id,semver,status,digest,created_at,published_at)
		values($1,$2,$3,'published','sha256:integration',$4,$5)`,
		id, workID, semver, time.Now().UTC(), publishedAt); err != nil {
		t.Fatalf("插入测试版本失败: %v", err)
	}
	return id
}

func setArchived(t *testing.T, store *db.Store, workID string, archived bool) {
	t.Helper()
	var at any
	if archived {
		at = time.Now().UTC()
	}
	if _, err := store.Exec(context.Background(), `update works set archived_at=$2 where id=$1`, workID, at); err != nil {
		t.Fatalf("设置归档失败: %v", err)
	}
}

func setTakenDown(t *testing.T, store *db.Store, workID string, takenDown bool) {
	t.Helper()
	state := "clear"
	if takenDown {
		state = "taken_down"
	}
	// works_moderation_timestamp_check 要求 moderation_state 与 taken_down_at 一致。
	if _, err := store.Exec(context.Background(),
		`update works set moderation_state=$2,
		        taken_down_at = case when $2='taken_down' then now() else null end
		 where id=$1`, workID, state); err != nil {
		t.Fatalf("设置下架失败: %v", err)
	}
}

func codeOf(err error) string {
	if err == nil {
		return ""
	}
	if de := issues.AsError(err); de != nil {
		return de.Code
	}
	return "非领域错误:" + err.Error()
}

// TestIntegrationIssueNumberingConcurrent 验证作品内编号在并发下唯一且连续（FOR UPDATE）。
func TestIntegrationIssueNumberingConcurrent(t *testing.T) {
	store := issuesStore(t)
	owner := seedUser(t, store, "member")
	workID := seedWork(t, store, owner, "public", "public", true)
	svc := issues.New(store)

	const n = 8
	var wg sync.WaitGroup
	numbers := make(chan int, n)
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			issue, err := svc.Create(context.Background(), issues.CreateInput{
				WorkID: workID, ActorID: owner, Title: "并发编号测试", Body: "body",
				Now: time.Now().UTC(),
			})
			if err != nil {
				errs <- err
				return
			}
			numbers <- issue.Number
		}()
	}
	wg.Wait()
	close(numbers)
	close(errs)
	for err := range errs {
		t.Fatalf("并发创建失败: %v", err)
	}
	seen := map[int]bool{}
	for num := range numbers {
		if num < 1 || num > n {
			t.Fatalf("编号超出范围: %d", num)
		}
		if seen[num] {
			t.Fatalf("编号重复: %d", num)
		}
		seen[num] = true
	}
	if len(seen) != n {
		t.Fatalf("应创建 %d 个唯一编号，实际 %d", n, len(seen))
	}
}

// TestIntegrationIssueRateLimit 验证 24h 每作品 10 个 Issue 上限。
func TestIntegrationIssueRateLimit(t *testing.T) {
	store := issuesStore(t)
	owner := seedUser(t, store, "member")
	workID := seedWork(t, store, owner, "public", "public", true)
	svc := issues.New(store)
	for i := 0; i < issues.MaxIssuesPerWindow; i++ {
		if _, err := svc.Create(context.Background(), issues.CreateInput{
			WorkID: workID, ActorID: owner, Title: fmt.Sprintf("限流测试 %d", i),
			Now: time.Now().UTC(),
		}); err != nil {
			t.Fatalf("第 %d 个 Issue 创建失败: %v", i+1, err)
		}
	}
	_, err := svc.Create(context.Background(), issues.CreateInput{
		WorkID: workID, ActorID: owner, Title: "超限 Issue", Now: time.Now().UTC(),
	})
	if codeOf(err) != "rate_limited" {
		t.Fatalf("第 %d 个 Issue 应 429 rate_limited，实际 %v", issues.MaxIssuesPerWindow+1, err)
	}
}

// TestIntegrationIssueLockComment 验证锁定后评论只允许 owner/admin。
func TestIntegrationIssueLockComment(t *testing.T) {
	store := issuesStore(t)
	owner := seedUser(t, store, "member")
	author := seedUser(t, store, "member")
	other := seedUser(t, store, "member")
	admin := seedUser(t, store, "admin")
	workID := seedWork(t, store, owner, "public", "public", true)
	svc := issues.New(store)
	issue, err := svc.Create(context.Background(), issues.CreateInput{
		WorkID: workID, ActorID: author, Title: "锁定测试", Now: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("创建 Issue 失败: %v", err)
	}
	if _, err := svc.SetLocked(context.Background(), issue.ID, owner, true, time.Now().UTC()); err != nil {
		t.Fatalf("锁定失败: %v", err)
	}
	if _, err := svc.AddComment(context.Background(), issues.AddCommentInput{
		IssueID: issue.ID, ActorID: other, Body: "普通用户评论", Now: time.Now().UTC(),
	}); codeOf(err) != "issue_locked" {
		t.Fatalf("锁定后普通用户评论应 issue_locked，实际 %v", err)
	}
	if _, err := svc.AddComment(context.Background(), issues.AddCommentInput{
		IssueID: issue.ID, ActorID: author, Body: "作者评论", Now: time.Now().UTC(),
	}); codeOf(err) != "issue_locked" {
		t.Fatalf("锁定后作者评论也应 issue_locked，实际 %v", err)
	}
	if _, err := svc.AddComment(context.Background(), issues.AddCommentInput{
		IssueID: issue.ID, ActorID: admin, IsAdmin: true, Body: "管理员评论", Now: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("锁定后管理员应可评论: %v", err)
	}
	if _, err := svc.AddComment(context.Background(), issues.AddCommentInput{
		IssueID: issue.ID, ActorID: owner, IsOwner: true, Body: "所有者评论", Now: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("锁定后所有者应可评论: %v", err)
	}
}

// TestIntegrationIssueCommentEditDelete 验证评论编辑/软删除与列表裁剪。
func TestIntegrationIssueCommentEditDelete(t *testing.T) {
	store := issuesStore(t)
	owner := seedUser(t, store, "member")
	author := seedUser(t, store, "member")
	other := seedUser(t, store, "member")
	workID := seedWork(t, store, owner, "public", "public", true)
	svc := issues.New(store)
	issue, err := svc.Create(context.Background(), issues.CreateInput{
		WorkID: workID, ActorID: author, Title: "评论编辑测试", Now: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("创建 Issue 失败: %v", err)
	}
	comment, err := svc.AddComment(context.Background(), issues.AddCommentInput{
		IssueID: issue.ID, ActorID: author, Body: "第一条评论", Now: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("发表评论失败: %v", err)
	}
	if _, err := svc.EditComment(context.Background(), issues.EditCommentInput{
		IssueID: issue.ID, CommentID: comment.ID, ActorID: other, Body: "别人编辑",
		Now: time.Now().UTC(),
	}); codeOf(err) != "forbidden" {
		t.Fatalf("非作者编辑评论应 forbidden，实际 %v", err)
	}
	edited, err := svc.EditComment(context.Background(), issues.EditCommentInput{
		IssueID: issue.ID, CommentID: comment.ID, ActorID: author, Body: "编辑后的评论",
		Now: time.Now().UTC(),
	})
	if err != nil || edited.Body != "编辑后的评论" || edited.EditedAt == nil {
		t.Fatalf("作者编辑评论失败: %+v %v", edited, err)
	}
	if err := svc.DeleteComment(context.Background(), issues.DeleteCommentInput{
		IssueID: issue.ID, CommentID: comment.ID, ActorID: other, Now: time.Now().UTC(),
	}); codeOf(err) != "forbidden" {
		t.Fatalf("非作者删除评论应 forbidden，实际 %v", err)
	}
	if err := svc.DeleteComment(context.Background(), issues.DeleteCommentInput{
		IssueID: issue.ID, CommentID: comment.ID, ActorID: owner, IsOwner: true, Now: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("所有者删除评论失败: %v", err)
	}
	list, err := svc.ListComments(context.Background(), issue.ID)
	if err != nil || len(list) != 0 {
		t.Fatalf("软删除评论不应出现在列表: %v %v", list, err)
	}
	if row, err := svc.GetComment(context.Background(), issue.ID, comment.ID); err != nil || row.DeletedAt == nil {
		t.Fatalf("软删除评论应保留审计行: %+v %v", row, err)
	}
}

// TestIntegrationIssueParticipant 验证参与者事实（作者/指派人/评论者，含已删除评论）。
func TestIntegrationIssueParticipant(t *testing.T) {
	store := issuesStore(t)
	owner := seedUser(t, store, "member")
	author := seedUser(t, store, "member")
	commenter := seedUser(t, store, "member")
	assignee := seedUser(t, store, "member")
	outsider := seedUser(t, store, "member")
	workID := seedWork(t, store, owner, "public", "internal", true)
	svc := issues.New(store)
	issue, err := svc.Create(context.Background(), issues.CreateInput{
		WorkID: workID, ActorID: author, Title: "参与者测试", Now: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("创建 Issue 失败: %v", err)
	}
	if _, err := svc.AddComment(context.Background(), issues.AddCommentInput{
		IssueID: issue.ID, ActorID: commenter, Body: "评论", Now: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("评论失败: %v", err)
	}
	if _, err := svc.SetAssignees(context.Background(), issue.ID, owner, "", []string{assignee}, time.Now().UTC()); err != nil {
		t.Fatalf("指派失败: %v", err)
	}
	for _, uid := range []string{author, commenter, assignee} {
		ok, err := svc.WorkParticipant(context.Background(), workID, uid)
		if err != nil || !ok {
			t.Fatalf("用户 %s 应为本作品参与者: %v %v", uid, ok, err)
		}
	}
	for _, uid := range []string{outsider, ""} {
		ok, err := svc.WorkParticipant(context.Background(), workID, uid)
		if err != nil || ok {
			t.Fatalf("用户 %q 不应为参与者: %v %v", uid, ok, err)
		}
	}
	// 删除评论后仍算参与者（反滥用口径）。
	comments, _ := svc.ListComments(context.Background(), issue.ID)
	if err := svc.DeleteComment(context.Background(), issues.DeleteCommentInput{
		IssueID: issue.ID, CommentID: comments[0].ID, ActorID: commenter, Now: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("删除评论失败: %v", err)
	}
	if ok, _ := svc.WorkParticipant(context.Background(), workID, commenter); !ok {
		t.Fatalf("已删除评论的作者仍应算参与者")
	}
}

// TestIntegrationIssueLabels 验证标签懒初始化/唯一/校验/删除。
func TestIntegrationIssueLabels(t *testing.T) {
	store := issuesStore(t)
	owner := seedUser(t, store, "member")
	workID := seedWork(t, store, owner, "public", "public", true)
	svc := issues.New(store)
	labels, err := svc.ListLabels(context.Background(), workID)
	if err != nil {
		t.Fatalf("懒初始化标签失败: %v", err)
	}
	if len(labels) != 3 {
		t.Fatalf("默认标签应为 3 个，实际 %d", len(labels))
	}
	again, err := svc.ListLabels(context.Background(), workID)
	if err != nil || len(again) != 3 {
		t.Fatalf("重复读取不应重复初始化: %d %v", len(again), err)
	}
	custom, err := svc.CreateLabel(context.Background(), workID, "regression", "ff0000", "回归")
	if err != nil {
		t.Fatalf("新建标签失败: %v", err)
	}
	if _, err := svc.CreateLabel(context.Background(), workID, "Regression", "00ff00", ""); codeOf(err) != "label_exists" {
		t.Fatalf("大小写不敏感重名应 label_exists，实际 %v", err)
	}
	if _, err := svc.UpdateLabel(context.Background(), issues.UpdateLabelInput{
		WorkID: workID, LabelID: custom.ID, Color: strptr("zzzzzz"),
	}); codeOf(err) != "invalid" {
		t.Fatalf("非法颜色应 invalid，实际 %v", err)
	}
	if _, err := svc.UpdateLabel(context.Background(), issues.UpdateLabelInput{
		WorkID: workID, LabelID: custom.ID, Name: strptr("bug"),
	}); codeOf(err) != "label_exists" {
		t.Fatalf("改成默认标签名应 label_exists，实际 %v", err)
	}
	if err := svc.DeleteLabel(context.Background(), workID, custom.ID); err != nil {
		t.Fatalf("删除标签失败: %v", err)
	}
	if err := svc.DeleteLabel(context.Background(), workID, custom.ID); codeOf(err) != "label_not_found" {
		t.Fatalf("重复删除应 label_not_found，实际 %v", err)
	}
}

func strptr(s string) *string { return &s }

// TestIntegrationIssueFixedVersion 验证 fixedVersion 校验（同作品/已发布/晚于上下文/未撤回）。
func TestIntegrationIssueFixedVersion(t *testing.T) {
	store := issuesStore(t)
	owner := seedUser(t, store, "member")
	workID := seedWork(t, store, owner, "public", "public", true)
	base := time.Now().UTC().Add(-48 * time.Hour)
	ctxVersion := seedVersion(t, store, workID, &base)
	later := base.Add(24 * time.Hour)
	fixed := seedVersion(t, store, workID, &later)
	earlier := seedVersion(t, store, workID, &base)
	otherWork := seedWork(t, store, owner, "public", "public", true)
	foreign := seedVersion(t, store, otherWork, &later)
	svc := issues.New(store)
	issue, err := svc.Create(context.Background(), issues.CreateInput{
		WorkID: workID, ActorID: owner, Title: "修复版本测试", VersionContextID: ctxVersion,
		Now: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("创建带上下文版本 Issue 失败: %v", err)
	}
	if _, err := svc.ChangeState(context.Background(), issues.StateChangeInput{
		IssueID: issue.ID, ActorID: owner, IsOwner: true, Target: "closed", Reason: strptr("completed"),
		Now: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("关闭 Issue 失败: %v", err)
	}
	if _, err := svc.SetFixedVersion(context.Background(), issue.ID, owner, earlier, time.Now().UTC()); codeOf(err) != "invalid_state" {
		t.Fatalf("早于上下文版本应 invalid_state，实际 %v", err)
	}
	if _, err := svc.SetFixedVersion(context.Background(), issue.ID, owner, foreign, time.Now().UTC()); codeOf(err) != "version_not_found" {
		t.Fatalf("跨作品版本应 version_not_found，实际 %v", err)
	}
	updated, err := svc.SetFixedVersion(context.Background(), issue.ID, owner, fixed, time.Now().UTC())
	if err != nil || updated.FixedVersionID == nil || *updated.FixedVersionID != fixed {
		t.Fatalf("合法修复版本应写入: %+v %v", updated, err)
	}
	cleared, err := svc.SetFixedVersion(context.Background(), issue.ID, owner, "", time.Now().UTC())
	if err != nil || cleared.FixedVersionID != nil {
		t.Fatalf("空 fixedVersionId 应清空: %+v %v", cleared, err)
	}
}

// TestIntegrationIssueLifecycleFreeze 验证归档/下架冻结与私有作品公开 Issue 拒绝。
func TestIntegrationIssueLifecycleFreeze(t *testing.T) {
	store := issuesStore(t)
	owner := seedUser(t, store, "member")
	publicWork := seedWork(t, store, owner, "public", "public", true)
	svc := issues.New(store)
	issue, err := svc.Create(context.Background(), issues.CreateInput{
		WorkID: publicWork, ActorID: owner, Title: "冻结测试", Now: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("创建 Issue 失败: %v", err)
	}
	setArchived(t, store, publicWork, true)
	if _, err := svc.Create(context.Background(), issues.CreateInput{
		WorkID: publicWork, ActorID: owner, Title: "归档后新建", Now: time.Now().UTC(),
	}); codeOf(err) != "work_archived" {
		t.Fatalf("归档后新建应 work_archived，实际 %v", err)
	}
	if _, err := svc.AddComment(context.Background(), issues.AddCommentInput{
		IssueID: issue.ID, ActorID: owner, IsOwner: true, Body: "归档后评论", Now: time.Now().UTC(),
	}); codeOf(err) != "work_archived" {
		t.Fatalf("归档后评论应 work_archived，实际 %v", err)
	}
	setArchived(t, store, publicWork, false)
	setTakenDown(t, store, publicWork, true)
	if _, err := svc.Create(context.Background(), issues.CreateInput{
		WorkID: publicWork, ActorID: owner, Title: "下架后新建", Now: time.Now().UTC(),
	}); codeOf(err) != "work_taken_down" {
		t.Fatalf("下架后新建应 work_taken_down，实际 %v", err)
	}
	if _, err := svc.AddComment(context.Background(), issues.AddCommentInput{
		IssueID: issue.ID, ActorID: owner, IsOwner: true, Body: "下架后评论", Now: time.Now().UTC(),
	}); codeOf(err) != "work_taken_down" {
		t.Fatalf("下架后评论应 work_taken_down，实际 %v", err)
	}
	setTakenDown(t, store, publicWork, false)

	// 私有作品不能有公开 Issue（服务层 400 + DB 触发器兜底）。
	privateWork := seedWork(t, store, owner, "private", "internal", true)
	if _, err := svc.Create(context.Background(), issues.CreateInput{
		WorkID: privateWork, ActorID: owner, Title: "私有公开 Issue", Visibility: "public",
		Now: time.Now().UTC(),
	}); codeOf(err) != "invalid" {
		t.Fatalf("私有作品公开 Issue 应 invalid，实际 %v", err)
	}
	privateIssue, err := svc.Create(context.Background(), issues.CreateInput{
		WorkID: privateWork, ActorID: owner, Title: "私有内部 Issue", Now: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("私有作品内部 Issue 应允许: %v", err)
	}
	if privateIssue.Visibility != "internal" {
		t.Fatalf("私有作品 Issue 默认应 internal，实际 %s", privateIssue.Visibility)
	}
	if _, err := svc.SetVisibility(context.Background(), privateIssue.ID, owner, "public", time.Now().UTC()); codeOf(err) != "invalid" {
		t.Fatalf("私有作品单条 Issue 设公开应 invalid，实际 %v", err)
	}
}

// TestIntegrationIssueSoftDelete 验证软删除后列表不出现、事件保留。
func TestIntegrationIssueSoftDelete(t *testing.T) {
	store := issuesStore(t)
	owner := seedUser(t, store, "member")
	workID := seedWork(t, store, owner, "public", "public", true)
	svc := issues.New(store)
	keep, err := svc.Create(context.Background(), issues.CreateInput{WorkID: workID, ActorID: owner, Title: "保留 Issue", Now: time.Now().UTC()})
	if err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	del, err := svc.Create(context.Background(), issues.CreateInput{WorkID: workID, ActorID: owner, Title: "删除 Issue", Now: time.Now().UTC()})
	if err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	if err := svc.SoftDelete(context.Background(), del.ID, owner, time.Now().UTC()); err != nil {
		t.Fatalf("软删除失败: %v", err)
	}
	page, err := svc.List(context.Background(), issues.ListFilter{WorkID: workID, ViewerID: owner, Limit: 50})
	if err != nil {
		t.Fatalf("列表失败: %v", err)
	}
	found := map[string]bool{}
	for _, it := range page.Items {
		found[it.ID] = true
	}
	if !found[keep.ID] || found[del.ID] {
		t.Fatalf("软删除 Issue 不应出现在列表: %+v", found)
	}
	events, err := svc.ListEvents(context.Background(), del.ID)
	if err != nil || len(events) < 2 {
		t.Fatalf("软删除应保留 deleted 事件: %d %v", len(events), err)
	}
	if err := svc.SoftDelete(context.Background(), del.ID, owner, time.Now().UTC()); err != nil {
		t.Fatalf("重复软删除应幂等: %v", err)
	}
}

// TestIntegrationIssueTimelineEvents 验证编辑/关闭/重开/锁定/指派时间线。
func TestIntegrationIssueTimelineEvents(t *testing.T) {
	store := issuesStore(t)
	owner := seedUser(t, store, "member")
	assignee := seedUser(t, store, "member")
	workID := seedWork(t, store, owner, "public", "public", true)
	svc := issues.New(store)
	issue, err := svc.Create(context.Background(), issues.CreateInput{WorkID: workID, ActorID: owner, Title: "时间线测试", Now: time.Now().UTC()})
	if err != nil {
		t.Fatalf("创建失败: %v", err)
	}
	if _, err := svc.EditContent(context.Background(), issues.EditContentInput{
		IssueID: issue.ID, ActorID: owner, IsOwner: true, Title: strptr("时间线测试（已编辑）"), Now: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("编辑失败: %v", err)
	}
	if _, err := svc.ChangeState(context.Background(), issues.StateChangeInput{
		IssueID: issue.ID, ActorID: owner, IsOwner: true, Target: "closed", Reason: strptr("not_planned"), Now: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("关闭失败: %v", err)
	}
	if _, err := svc.ChangeState(context.Background(), issues.StateChangeInput{
		IssueID: issue.ID, ActorID: owner, IsOwner: true, Target: "open", Now: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("重开失败: %v", err)
	}
	if _, err := svc.SetLocked(context.Background(), issue.ID, owner, true, time.Now().UTC()); err != nil {
		t.Fatalf("锁定失败: %v", err)
	}
	if _, err := svc.SetLocked(context.Background(), issue.ID, owner, false, time.Now().UTC()); err != nil {
		t.Fatalf("解锁失败: %v", err)
	}
	if _, err := svc.SetAssignees(context.Background(), issue.ID, owner, "", []string{assignee}, time.Now().UTC()); err != nil {
		t.Fatalf("指派失败: %v", err)
	}
	events, err := svc.ListEvents(context.Background(), issue.ID)
	if err != nil {
		t.Fatalf("读取时间线失败: %v", err)
	}
	types := map[string]int{}
	for _, e := range events {
		types[e.Type]++
	}
	for _, want := range []string{"opened", "edited", "closed", "reopened", "locked", "unlocked", "assigned"} {
		if types[want] == 0 {
			t.Fatalf("时间线缺少事件 %q: %+v", want, types)
		}
	}
}

type notificationRow struct {
	Type      string          `db:"type"`
	DedupeKey *string         `db:"dedupe_key"`
	Payload   json.RawMessage `db:"payload"`
}

func notificationsFor(t *testing.T, store *db.Store, userID, notifyType string) []notificationRow {
	t.Helper()
	// 候选起通知走事务性待投递：读取前先派发已登记事件。
	if _, _, err := notifications.Dispatch(context.Background(), store, 200); err != nil {
		t.Fatalf("投递待处理通知失败: %v", err)
	}
	rows, err := db.All[notificationRow](context.Background(), store,
		`select type, dedupe_key, payload from notifications
		 where user_id=$1 and type=$2 order by created_at asc, id asc`, userID, notifyType)
	if err != nil {
		t.Fatalf("读取通知失败: %v", err)
	}
	return rows
}

// TestIntegrationIssueNotifications 验证契约 §2.3 四类 Issue 通知的接收人、去重键与
// payload 白名单：issue_opened / issue_commented / issue_closed / issue_assigned。
func TestIntegrationIssueNotifications(t *testing.T) {
	store := issuesStore(t)
	owner := seedUser(t, store, "member")
	author := seedUser(t, store, "member")
	commenter := seedUser(t, store, "member")
	assignee := seedUser(t, store, "member")
	workID := seedWork(t, store, owner, "public", "public", true)
	svc := issues.New(store)
	ctx := context.Background()

	// issue_opened → 作品所有者；payload 只含定位与公开信息。
	issue, err := svc.Create(ctx, issues.CreateInput{
		WorkID: workID, ActorID: author, ActorDisplayName: "作者甲",
		Title: "通知测试 Issue", Now: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("创建 Issue 失败: %v", err)
	}
	opened := notificationsFor(t, store, owner, "issue_opened")
	if len(opened) != 1 || opened[0].DedupeKey == nil || *opened[0].DedupeKey != "issue_opened:"+issue.ID {
		t.Fatalf("issue_opened 通知缺失/去重键错误: %+v", opened)
	}
	var openedPayload map[string]any
	if err := json.Unmarshal(opened[0].Payload, &openedPayload); err != nil {
		t.Fatalf("解析通知 payload 失败: %v", err)
	}
	if openedPayload["issueId"] != issue.ID || openedPayload["title"] != "通知测试 Issue" ||
		openedPayload["actorDisplayName"] != "作者甲" || openedPayload["workId"] != workID {
		t.Fatalf("issue_opened payload 不符合契约: %+v", openedPayload)
	}
	for _, forbidden := range []string{"reporter", "reporterId", "internalReason", "sourceUrl", "cookie", "authorization"} {
		if _, ok := openedPayload[forbidden]; ok {
			t.Fatalf("通知 payload 不得包含 %q: %+v", forbidden, openedPayload)
		}
	}

	// 自操作不通知：所有者创建自己的 Issue 不再通知自己。
	if _, err := svc.Create(ctx, issues.CreateInput{
		WorkID: workID, ActorID: owner, ActorDisplayName: "所有者",
		Title: "所有者自己的 Issue", Now: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("所有者创建 Issue 失败: %v", err)
	}
	if got := notificationsFor(t, store, owner, "issue_opened"); len(got) != 1 {
		t.Fatalf("自建 Issue 不应通知所有者自己: %+v", got)
	}

	// issue_commented → 所有者 + Issue 作者 + 指派人，排除操作者。
	comment, err := svc.AddComment(ctx, issues.AddCommentInput{
		IssueID: issue.ID, ActorID: commenter, ActorDisplayName: "评论者",
		Body: "一条评论", Now: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("发表评论失败: %v", err)
	}
	for _, target := range []string{owner, author} {
		rows := notificationsFor(t, store, target, "issue_commented")
		if len(rows) != 1 || rows[0].DedupeKey == nil ||
			*rows[0].DedupeKey != "issue_commented:"+comment.ID+":"+target {
			t.Fatalf("用户 %s 的 issue_commented 通知错误: %+v", target, rows)
		}
	}
	if got := notificationsFor(t, store, commenter, "issue_commented"); len(got) != 0 {
		t.Fatalf("评论者不应收到自己的评论通知: %+v", got)
	}

	// issue_assigned → 新被指派人（排除操作者）。
	if _, err := svc.SetAssignees(ctx, issue.ID, owner, "所有者", []string{assignee}, time.Now().UTC()); err != nil {
		t.Fatalf("指派失败: %v", err)
	}
	assignedRows := notificationsFor(t, store, assignee, "issue_assigned")
	if len(assignedRows) != 1 || assignedRows[0].DedupeKey == nil ||
		*assignedRows[0].DedupeKey != "issue_assigned:"+issue.ID+":"+assignee {
		t.Fatalf("issue_assigned 通知错误: %+v", assignedRows)
	}
	if got := notificationsFor(t, store, owner, "issue_assigned"); len(got) != 0 {
		t.Fatalf("操作者不应收到指派通知: %+v", got)
	}

	// issue_closed → 作者 + 指派人，排除操作者；payload 携带 stateReason。
	closedReason := "completed"
	if _, err := svc.ChangeState(ctx, issues.StateChangeInput{
		IssueID: issue.ID, ActorID: author, ActorDisplayName: "作者甲",
		IsOwner: false, Target: "closed", Reason: &closedReason, Now: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("关闭 Issue 失败: %v", err)
	}
	closedRows := notificationsFor(t, store, assignee, "issue_closed")
	if len(closedRows) != 1 || closedRows[0].DedupeKey == nil ||
		!strings.HasPrefix(*closedRows[0].DedupeKey, "issue_closed:"+issue.ID+":") {
		t.Fatalf("issue_closed 通知错误: %+v", closedRows)
	}
	var closedPayload map[string]any
	_ = json.Unmarshal(closedRows[0].Payload, &closedPayload)
	if closedPayload["stateReason"] != "completed" {
		t.Fatalf("issue_closed payload 应含 stateReason: %+v", closedPayload)
	}
	if got := notificationsFor(t, store, author, "issue_closed"); len(got) != 0 {
		t.Fatalf("关闭操作者不应收到 issue_closed: %+v", got)
	}
}

// TestIntegrationCloseWithFixedVersionAtomic 验证「关闭 completed + 关联修复版本」的原子性：
// fixedVersion 校验失败时 Issue 必须保持 open，不得先关闭再报错。
func TestIntegrationCloseWithFixedVersionAtomic(t *testing.T) {
	store := issuesStore(t)
	owner := seedUser(t, store, "member")
	author := seedUser(t, store, "member")
	workID := seedWork(t, store, owner, "public", "public", true)
	base := time.Now().UTC().Add(-72 * time.Hour)
	contextVersion := seedVersion(t, store, workID, &base)
	earlyVersion := seedVersion(t, store, workID, &base) // 与上下文同时间，不"晚于"
	validVersion := seedVersion(t, store, workID, func() *time.Time { v := base.Add(48 * time.Hour); return &v }())
	otherWork := seedWork(t, store, owner, "public", "public", true)
	foreignVersion := seedVersion(t, store, otherWork, func() *time.Time { v := base.Add(48 * time.Hour); return &v }())
	svc := issues.New(store)
	ctx := context.Background()

	issue, err := svc.Create(ctx, issues.CreateInput{
		WorkID: workID, ActorID: author, Title: "原子关闭测试", VersionContextID: contextVersion,
		Now: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("创建 Issue 失败: %v", err)
	}

	// 1) 不存在的 fixedVersion → 404 version_not_found，Issue 保持 open。
	if _, err := svc.CloseWithFixedVersion(ctx, issues.CloseWithFixedVersionInput{
		IssueID: issue.ID, ActorID: owner, IsOwner: true, Reason: "completed",
		FixedVersionID: "ver_does_not_exist", Now: time.Now().UTC(),
	}); codeOf(err) != "version_not_found" {
		t.Fatalf("不存在版本应 version_not_found，实际 %v", err)
	}
	assertOpen(t, svc, issue.ID, "不存在版本失败后")

	// 2) 早于/等于上下文版本 → 409 invalid_state，Issue 仍 open。
	if _, err := svc.CloseWithFixedVersion(ctx, issues.CloseWithFixedVersionInput{
		IssueID: issue.ID, ActorID: owner, IsOwner: true, Reason: "completed",
		FixedVersionID: earlyVersion, Now: time.Now().UTC(),
	}); codeOf(err) != "invalid_state" {
		t.Fatalf("早于上下文版本应 invalid_state，实际 %v", err)
	}
	assertOpen(t, svc, issue.ID, "非法顺序失败后")

	// 3) 跨作品版本 → 404 version_not_found，Issue 仍 open。
	if _, err := svc.CloseWithFixedVersion(ctx, issues.CloseWithFixedVersionInput{
		IssueID: issue.ID, ActorID: owner, IsOwner: true, Reason: "completed",
		FixedVersionID: foreignVersion, Now: time.Now().UTC(),
	}); codeOf(err) != "version_not_found" {
		t.Fatalf("跨作品版本应 version_not_found，实际 %v", err)
	}
	assertOpen(t, svc, issue.ID, "跨作品版本失败后")

	// 4) 合法关闭：同一事务写 closed + fixed_version_id，作者收到 issue_closed 通知。
	closed, err := svc.CloseWithFixedVersion(ctx, issues.CloseWithFixedVersionInput{
		IssueID: issue.ID, ActorID: owner, ActorDisplayName: "所有者", IsOwner: true,
		Reason: "completed", FixedVersionID: validVersion, Now: time.Now().UTC(),
	})
	if err != nil {
		t.Fatalf("合法原子关闭失败: %v", err)
	}
	if closed.State != issues.StateClosed || closed.StateReason == nil || *closed.StateReason != "completed" ||
		closed.FixedVersionID == nil || *closed.FixedVersionID != validVersion || closed.ClosedAt == nil {
		t.Fatalf("原子关闭结果不符合契约: %+v", closed)
	}
	if got := notificationsFor(t, store, author, "issue_closed"); len(got) != 1 {
		t.Fatalf("作者应收到 issue_closed 通知: %+v", got)
	}
	events, err := svc.ListEvents(ctx, issue.ID)
	if err != nil {
		t.Fatalf("读取时间线失败: %v", err)
	}
	found := false
	for _, e := range events {
		if e.Type == "closed" && strings.Contains(string(e.Payload), validVersion) {
			found = true
		}
	}
	if !found {
		t.Fatalf("closed 事件 payload 应包含 fixedVersionId: %+v", events)
	}

	// 5) 终态重复关闭 → 409 invalid_state，状态不变。
	if _, err := svc.CloseWithFixedVersion(ctx, issues.CloseWithFixedVersionInput{
		IssueID: issue.ID, ActorID: owner, IsOwner: true, Reason: "completed",
		FixedVersionID: validVersion, Now: time.Now().UTC(),
	}); codeOf(err) != "invalid_state" {
		t.Fatalf("重复关闭应 invalid_state，实际 %v", err)
	}
}

func assertOpen(t *testing.T, svc *issues.Service, issueID, when string) {
	t.Helper()
	got, err := svc.GetByID(context.Background(), issueID, "")
	if err != nil {
		t.Fatalf("%s读取 Issue 失败: %v", when, err)
	}
	if got.State != issues.StateOpen || got.FixedVersionID != nil || got.ClosedAt != nil || got.StateReason != nil {
		t.Fatalf("%s Issue 应保持 open 且未写关闭字段: %+v", when, got)
	}
}
