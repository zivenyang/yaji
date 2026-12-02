package migrate

import (
	"context"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/db"
	migrations "yaji/migrations"
)

// currentMigrationHead 从内嵌迁移 FS 计算当前 head，避免新增迁移后测试硬编码过期。
func currentMigrationHead(t *testing.T) int64 {
	t.Helper()
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		t.Fatalf("读取内嵌迁移失败: %v", err)
	}
	var head int64
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
			continue
		}
		prefix, _, ok := strings.Cut(e.Name(), "_")
		if !ok {
			continue
		}
		var v int64
		if _, err := fmt.Sscanf(prefix, "%d", &v); err != nil {
			continue
		}
		if v > head {
			head = v
		}
	}
	if head == 0 {
		t.Fatal("未找到内嵌迁移")
	}
	return head
}

// M-0012：删除 quality feedback 行与 quality 专用列；report 兜底保留；重复执行幂等。
func TestMigration0012DropsQualityFeedback(t *testing.T) {
	store := newIsolatedStore(t, "migrate_it_0012")
	ctx := context.Background()
	var maxVersion int64
	applyMigrationsUpTo(t, store, 11)
	now := time.Now().UTC()
	owner, reporter := "usr_0012", "usr_0012r"
	if _, err := store.Exec(ctx, `insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at) values
		($1,'u0012','U0012','x','member','active',$3,$3),
		($2,'u0012r','U0012R','x','member','active',$3,$3)`, owner, reporter, now); err != nil {
		t.Fatalf("插入用户失败: %v", err)
	}
	if _, err := store.Exec(ctx, `insert into works(id,owner_id,title,kind,slug,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,created_at,updated_at)
		values('wk_0012',$1,'0012','doc','m0012','','private',false,false,'{}','','','',1,false,$2,$2)`, owner, now); err != nil {
		t.Fatalf("插入作品失败: %v", err)
	}
	if _, err := store.Exec(ctx, `insert into work_versions(id,work_id,semver,notes,status,digest,format_check,source_type,source_label,files,created_at)
		values('ver_0012','wk_0012','1.0.0','','ready',$1,'passed','upload','本地上传','[]'::jsonb,$2)`,
		"sha256:"+strings.Repeat("a", 64), now); err != nil {
		t.Fatalf("插入版本失败: %v", err)
	}
	// 存量夹具：quality（带 quality 专用列）与 report 各一条。
	if _, err := store.Exec(ctx, `insert into feedback(id,work_id,version_id,kind,reporter_id,assignee_id,title,expected,actual,environment,status,internal_reason,resolution_explanation,fixed_version_id,resolved_at,created_at,updated_at) values
		('fb_q','wk_0012','ver_0012','quality',$1,$2,'旧 quality','预期','实际','环境','resolved','内部','修复说明','ver_0012',$3,$4,$4),
		('fb_r','wk_0012','ver_0012','report',$1,null,'举报标题','预期保留','实际保留','环境保留','open','举报内部理由',null,null,null,$4,$4)`,
		reporter, owner, now, now); err != nil {
		t.Fatalf("插入 feedback 夹具失败: %v", err)
	}
	// 只应用 0012（存量 P1 库状态）；0013 的迁移链在下方单独验证。
	applyMigrationsUpTo(t, store, 12)
	var quality, report int
	if err := store.QueryRow(ctx, `select count(*) filter (where kind='quality'), count(*) filter (where kind='report') from feedback`).Scan(&quality, &report); err != nil {
		t.Fatalf("读取 feedback 失败: %v", err)
	}
	if quality != 0 || report != 1 {
		t.Fatalf("quality 行应删除、report 保留，实际 quality=%d report=%d", quality, report)
	}
	var title, expected, actual, environment, internal string
	if err := store.QueryRow(ctx, `select title,expected,actual,environment,coalesce(internal_reason,'') from feedback where id='fb_r'`).
		Scan(&title, &expected, &actual, &environment, &internal); err != nil {
		t.Fatalf("report 行字段应保留: %v", err)
	}
	if title != "举报标题" || expected != "预期保留" || actual != "实际保留" || environment != "环境保留" || internal != "举报内部理由" {
		t.Fatalf("report 保留字段不正确: %q/%q/%q/%q/%q", title, expected, actual, environment, internal)
	}
	// 确认 0012 后 report 行可被 select * 扫描（旧 model.Feedback 已随 P2 删除，
	// 这里用局部结构体保持同一回归意图，不回退旧模型）。
	type feedbackReportRow struct {
		ID    string `db:"id"`
		Title string `db:"title"`
	}
	if _, err := db.One[feedbackReportRow](ctx, store, `select id, title from feedback where id='fb_r'`); err != nil {
		t.Fatalf("0012 后 feedback report 行读取失败: %v", err)
	}
	for _, col := range []string{"assignee_id", "resolution_explanation", "fixed_version_id", "resolved_at"} {
		var exists bool
		if err := store.QueryRow(ctx, `select exists(select 1 from information_schema.columns where table_schema=current_schema() and table_name='feedback' and column_name=$1)`, col).Scan(&exists); err != nil {
			t.Fatalf("查询列 %s 失败: %v", col, err)
		}
		if exists {
			t.Fatalf("quality 列 %s 应已删除", col)
		}
	}
	for _, col := range []string{"expected", "actual", "environment", "internal_reason", "status"} {
		var exists bool
		if err := store.QueryRow(ctx, `select exists(select 1 from information_schema.columns where table_schema=current_schema() and table_name='feedback' and column_name=$1)`, col).Scan(&exists); err != nil || !exists {
			t.Fatalf("report 使用列 %s 应保留: err=%v exists=%v", col, err, exists)
		}
	}
	// 直接重复执行 0012 两次：幂等、无报错、report 行不变。
	body, err := fs.ReadFile(migrations.FS, "0012_p1_drop_quality_feedback.sql")
	if err != nil {
		t.Fatalf("读取 0012 失败: %v", err)
	}
	for i := 0; i < 2; i++ {
		tx, err := store.Pool.Begin(ctx)
		if err != nil {
			t.Fatalf("开启 0012 复跑事务失败: %v", err)
		}
		if _, err := tx.Exec(ctx, string(body), pgx.QueryExecModeSimpleProtocol); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatalf("第 %d 次复跑 0012 失败: %v", i+1, err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("提交 0012 复跑失败: %v", err)
		}
	}
	if err := store.QueryRow(ctx, `select count(*) from feedback`).Scan(&report); err != nil || report != 1 {
		t.Fatalf("复跑后 report 行数不应变化: err=%v count=%d", err, report)
	}

	// P2：0012→0013 升级必须把 feedback report 迁移到 reports 并删除旧表。
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatalf("0012 库升级 0013 失败: %v", err)
	}
	if err := store.QueryRow(ctx, `select max(version) from schema_migrations`).Scan(&maxVersion); err != nil || maxVersion != currentMigrationHead(t) {
		t.Fatalf("schema_migrations 应到当前迁移头 %d: err=%v max=%d", currentMigrationHead(t), err, maxVersion)
	}
	var feedbackExists bool
	if err := store.QueryRow(ctx, `select exists(select 1 from information_schema.tables where table_schema=current_schema() and table_name='feedback')`).Scan(&feedbackExists); err != nil || feedbackExists {
		t.Fatalf("0013 后 feedback 表必须不存在: err=%v exists=%v", err, feedbackExists)
	}
	var migrated int
	if err := store.QueryRow(ctx, `select count(*) from reports`).Scan(&migrated); err != nil || migrated != 1 {
		t.Fatalf("旧 report 应迁移为 1 行 reports: err=%v count=%d", err, migrated)
	}
	var category, status, detail, internalReason string
	if err := store.QueryRow(ctx, `select category,status,detail,coalesce(internal_reason,'') from reports`).
		Scan(&category, &status, &detail, &internalReason); err != nil {
		t.Fatalf("读取迁移后的 report 失败: %v", err)
	}
	if category != "other" || status != "open" || internalReason != "举报内部理由" {
		t.Fatalf("迁移映射不正确: category=%q status=%q internalReason=%q", category, status, internalReason)
	}
	if !strings.Contains(detail, "举报标题") || !strings.Contains(detail, "预期保留") {
		t.Fatalf("旧 report detail 应拼接标题/预期/实际/环境: %q", detail)
	}
}

// 空库 0001→0012 一次通过，且 feedback 已是 report-only 结构（0013 后表被删除，
// 由 integration_0013_test.go 覆盖；本测试固定在 0012 校验历史结构）。
func TestMigration0012EmptyDatabase(t *testing.T) {
	store := newIsolatedStore(t, "migrate_it_0012_empty")
	ctx := context.Background()
	applyMigrationsUpTo(t, store, 12)
	var maxVersion int64
	if err := store.QueryRow(ctx, `select max(version) from schema_migrations`).Scan(&maxVersion); err != nil || maxVersion != 12 {
		t.Fatalf("schema_migrations 应到 0012: err=%v max=%d", err, maxVersion)
	}
	var qualityCols, reportCols int
	if err := store.QueryRow(ctx, `select
		count(*) filter (where column_name in ('assignee_id','resolution_explanation','fixed_version_id','resolved_at')),
		count(*) filter (where column_name in ('expected','actual','environment','internal_reason','status'))
		from information_schema.columns where table_schema=current_schema() and table_name='feedback'`).Scan(&qualityCols, &reportCols); err != nil {
		t.Fatalf("查询 feedback 列失败: %v", err)
	}
	if qualityCols != 0 || reportCols != 5 {
		t.Fatalf("空库 feedback 结构不正确：qualityCols=%d reportCols=%d", qualityCols, reportCols)
	}
	var qualityRows int
	if err := store.QueryRow(ctx, `select count(*) from feedback where kind='quality'`).Scan(&qualityRows); err != nil || qualityRows != 0 {
		t.Fatalf("空库不应有 quality 行: err=%v rows=%d", err, qualityRows)
	}
}
