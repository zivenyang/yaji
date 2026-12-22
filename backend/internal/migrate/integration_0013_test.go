package migrate

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"yaji/internal/db"
	"yaji/migrations"
)

// M-0013：空库 0001→0013 建齐 P2 表/索引/触发器，且 feedback 表不存在。
func TestMigration0013EmptyDatabase(t *testing.T) {
	store := newIsolatedStore(t, "migrate_it_0013_empty")
	ctx := context.Background()
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatalf("空库 0001→0013 迁移失败: %v", err)
	}
	var maxVersion int64
	if err := store.QueryRow(ctx, `select max(version) from schema_migrations`).Scan(&maxVersion); err != nil || maxVersion != currentMigrationHead(t) {
		t.Fatalf("schema_migrations 应到当前迁移头 %d: err=%v max=%d", currentMigrationHead(t), err, maxVersion)
	}
	for _, table := range []string{"issues", "issue_comments", "issue_labels", "issue_label_links",
		"issue_assignees", "issue_events", "reports", "notifications"} {
		var exists bool
		if err := store.QueryRow(ctx, `select exists(select 1 from information_schema.tables where table_schema=current_schema() and table_name=$1)`, table).Scan(&exists); err != nil || !exists {
			t.Fatalf("0013 应创建表 %s: err=%v exists=%v", table, err, exists)
		}
	}
	var feedbackExists bool
	if err := store.QueryRow(ctx, `select exists(select 1 from information_schema.tables where table_schema=current_schema() and table_name='feedback')`).Scan(&feedbackExists); err != nil || feedbackExists {
		t.Fatalf("0013 后 feedback 表必须不存在: err=%v exists=%v", err, feedbackExists)
	}
	for _, idx := range []string{"issues_work_state_number_idx", "issues_work_visibility_updated_idx",
		"issues_author_created_idx", "issue_comments_issue_created_idx", "issue_labels_work_lower_name_idx",
		"issue_assignees_user_idx", "issue_events_issue_created_idx", "reports_status_created_idx",
		"reports_work_created_idx", "reports_reporter_created_idx", "notifications_user_created_idx",
		"notifications_user_dedupe_idx"} {
		var exists bool
		if err := store.QueryRow(ctx, `select exists(select 1 from pg_indexes where schemaname=current_schema() and indexname=$1)`, idx).Scan(&exists); err != nil || !exists {
			t.Fatalf("0013 应创建索引 %s: err=%v exists=%v", idx, err, exists)
		}
	}
	for _, trg := range []string{"works_issues_visibility_trg", "issues_visibility_trg"} {
		var exists bool
		if err := store.QueryRow(ctx, `select exists(select 1 from pg_trigger where tgname=$1 and not tgisinternal)`, trg).Scan(&exists); err != nil || !exists {
			t.Fatalf("0013 应创建触发器 %s: err=%v exists=%v", trg, err, exists)
		}
	}
	var constraintExists bool
	if err := store.QueryRow(ctx, `select exists(select 1 from pg_constraint where conname='works_issues_visibility_check' and conrelid='works'::regclass)`).Scan(&constraintExists); err != nil || !constraintExists {
		t.Fatalf("works_issues_visibility_check 约束缺失: err=%v exists=%v", err, constraintExists)
	}
}

// seedMigration0013Fixture 构造 P1 库夹具：2 用户 + 1 公开作品 + 1 版本 + report/quality feedback。
func seedMigration0013Fixture(t *testing.T, store *db.Store) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	if _, err := store.Exec(ctx, `insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at) values
		('usr_13owner','u13owner','U13 Owner','x','member','active',$1,$1),
		('usr_13reporter','u13reporter','U13 Reporter','x','member','active',$1,$1)`, now); err != nil {
		t.Fatalf("插入用户失败: %v", err)
	}
	if _, err := store.Exec(ctx, `insert into works(id,owner_id,title,kind,slug,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,issues_visibility,issues_enabled,moderation_state,created_at,updated_at)
		values('wk_13','usr_13owner','0013 fixture','doc','m0013','','public',false,false,'{}','','','',1,true,'public',true,'clear',$1,$1)`, now); err != nil {
		t.Fatalf("插入作品失败: %v", err)
	}
	if _, err := store.Exec(ctx, `insert into work_versions(id,work_id,semver,notes,status,digest,format_check,source_type,source_label,files,created_at)
		values('ver_13','wk_13','1.0.0','','ready',$1,'passed','upload','本地上传','[]'::jsonb,$2)`,
		"sha256:"+strings.Repeat("a", 64), now); err != nil {
		t.Fatalf("插入版本失败: %v", err)
	}
	if _, err := store.Exec(ctx, `insert into feedback(id,work_id,version_id,kind,reporter_id,title,expected,actual,environment,status,internal_reason,created_at,updated_at) values
		('fb13_open','wk_13','ver_13','report','usr_13reporter','举报 A','预期 A','实际 A','环境 A','open','内部 A',$1,$1),
		('fb13_tracking','wk_13','ver_13','report','usr_13reporter','举报 B','','','','tracking','内部 B',$1,$1),
		('fb13_resolved','wk_13','ver_13','report','usr_13reporter','举报 C','预期 C','','','resolved','内部 C',$1,$1),
		('fb13_dismissed','wk_13','ver_13','report','usr_13reporter','举报 D','','实际 D','','dismissed','内部 D',$1,$1),
		('fb13_quality','wk_13','ver_13','quality','usr_13reporter','旧 quality','','','','resolved','内部 quality',$1,$1)`,
		now); err != nil {
		t.Fatalf("插入 feedback 夹具失败: %v", err)
	}
}

// M-0013：P1 库 0012→0013 先迁移 report 行（状态/内部理由/detail 拼接），再删除 feedback；
// 只迁移 kind='report'，quality 行不进入 reports；迁移文件可重复执行。
func TestMigration0013MigratesLegacyReports(t *testing.T) {
	store := newIsolatedStore(t, "migrate_it_0013_p1")
	ctx := context.Background()
	applyMigrationsUpTo(t, store, 12)
	seedMigration0013Fixture(t, store)
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatalf("P1 库 0012→0013 迁移失败: %v", err)
	}
	var maxVersion int64
	if err := store.QueryRow(ctx, `select max(version) from schema_migrations`).Scan(&maxVersion); err != nil || maxVersion != currentMigrationHead(t) {
		t.Fatalf("schema_migrations 应到当前迁移头 %d: err=%v max=%d", currentMigrationHead(t), err, maxVersion)
	}
	var feedbackExists bool
	if err := store.QueryRow(ctx, `select exists(select 1 from information_schema.tables where table_schema=current_schema() and table_name='feedback')`).Scan(&feedbackExists); err != nil || feedbackExists {
		t.Fatalf("0013 后 feedback 表必须不存在: err=%v exists=%v", err, feedbackExists)
	}
	var total int
	if err := store.QueryRow(ctx, `select count(*) from reports`).Scan(&total); err != nil || total != 4 {
		t.Fatalf("应迁移 4 条 report（不迁移 quality）: err=%v count=%d", err, total)
	}
	// 状态映射 tracking→reviewing；category=other；internal_reason 保留；resolution/handled_* 置空。
	rows, err := store.Query(ctx, `select id,status,category,internal_reason,resolution,handled_by,handled_at,detail,created_at from reports order by created_at,id`)
	if err != nil {
		t.Fatalf("读取 reports 失败: %v", err)
	}
	defer rows.Close()
	seen := map[string]bool{}
	var statuses, categories, internals, details []string
	for rows.Next() {
		var id, status, category, detail string
		var internal, resolution, handledBy *string
		var handledAt *time.Time
		var createdAt time.Time
		if err := rows.Scan(&id, &status, &category, &internal, &resolution, &handledBy, &handledAt, &detail, &createdAt); err != nil {
			t.Fatalf("扫描 reports 失败: %v", err)
		}
		if internal != nil {
			internals = append(internals, *internal)
		}
		statuses = append(statuses, status)
		categories = append(categories, category)
		details = append(details, detail)
		seen[id] = true
		if resolution != nil || handledBy != nil || handledAt != nil {
			t.Fatalf("迁移后的 report 不应有处置结果: id=%s resolution=%v handledBy=%v handledAt=%v", id, resolution, handledBy, handledAt)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("遍历 reports 失败: %v", err)
	}
	wantStatuses := map[string]bool{"open": true, "reviewing": true, "resolved": true, "dismissed": true}
	for _, st := range statuses {
		if !wantStatuses[st] {
			t.Fatalf("未知状态映射: %q", st)
		}
		delete(wantStatuses, st)
	}
	if len(wantStatuses) != 0 {
		t.Fatalf("状态映射不完整，缺少: %v（实际 %v）", wantStatuses, statuses)
	}
	for _, category := range categories {
		if category != "other" {
			t.Fatalf("迁移 report 分类应为 other，实际 %q", category)
		}
	}
	if len(details) != 4 {
		t.Fatalf("detail 数量应为 4，实际 %d", len(details))
	}
	joined := strings.Join(details, "\n---\n")
	for _, needle := range []string{"举报 A", "预期 A", "实际 A", "环境 A", "举报 B", "预期 C", "实际 D"} {
		if !strings.Contains(joined, needle) {
			t.Fatalf("detail 应拼接标题/预期/实际/环境，缺少 %q: %s", needle, joined)
		}
	}
	for _, needle := range []string{"内部 A", "内部 B", "内部 C", "内部 D"} {
		if !strings.Contains(strings.Join(internals, "|"), needle) {
			t.Fatalf("internal_reason 应保留 %q，实际 %v", needle, internals)
		}
	}
	// 确定性 ID：rpt_ + md5(feedback:旧 id) 前 20 位。
	var id string
	if err := store.QueryRow(ctx, `select id from reports where internal_reason='内部 A'`).Scan(&id); err != nil {
		t.Fatalf("读取迁移 report id 失败: %v", err)
	}
	if len(id) != len("rpt_")+20 || !strings.HasPrefix(id, "rpt_") {
		t.Fatalf("迁移 report id 应为 rpt_+20 位 md5，实际 %q", id)
	}

	// 迁移文件可重复执行（迁移器本身只跑一次；演练会直接复跑 SQL）。
	body, err := fs.ReadFile(migrations.FS, "0013_p2_issues_reports_notifications.sql")
	if err != nil {
		t.Fatalf("读取 0013 失败: %v", err)
	}
	for i := 0; i < 2; i++ {
		tx, err := store.Pool.Begin(ctx)
		if err != nil {
			t.Fatalf("开启 0013 复跑事务失败: %v", err)
		}
		if _, err := tx.Exec(ctx, string(body), pgx.QueryExecModeSimpleProtocol); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatalf("第 %d 次复跑 0013 失败: %v", i+1, err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("提交 0013 复跑失败: %v", err)
		}
	}
	var afterRerun int
	if err := store.QueryRow(ctx, `select count(*) from reports`).Scan(&afterRerun); err != nil || afterRerun != 4 {
		t.Fatalf("复跑后 reports 行数不应变化: err=%v count=%d", err, afterRerun)
	}
}

// M-0013：可见性触发器与约束（private 作品不能有 public Issue；转私强制 internal）。
func TestMigration0013VisibilityGuards(t *testing.T) {
	store := newIsolatedStore(t, "migrate_it_0013_guard")
	ctx := context.Background()
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatalf("空库迁移失败: %v", err)
	}
	now := time.Now().UTC()
	if _, err := store.Exec(ctx, `insert into users(id,username,display_name,issuer,subject,role,status,created_at,updated_at)
		values('usr_g','ug','UG','https://test.invalid',gen_random_uuid(),'member','active',$1,$1)`, now); err != nil {
		t.Fatalf("插入用户失败: %v", err)
	}
	// 直接插入 private + issues_visibility='public'：触发器必须强制为 internal。
	if _, err := store.Exec(ctx, `insert into works(id,owner_id,title,kind,slug,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,issues_visibility,issues_enabled,moderation_state,created_at,updated_at)
		values('wk_g','usr_g','guard','doc','guard','','private',false,false,'{}','','','',1,false,'public',true,'clear',$1,$1)`, now); err != nil {
		t.Fatalf("插入私有作品失败: %v", err)
	}
	var visibility, issuesVisibility string
	if err := store.QueryRow(ctx, `select visibility,issues_visibility from works where id='wk_g'`).Scan(&visibility, &issuesVisibility); err != nil {
		t.Fatalf("读取作品失败: %v", err)
	}
	if visibility != "private" || issuesVisibility != "internal" {
		t.Fatalf("私有作品 issues_visibility 应被触发器强制 internal: %s/%s", visibility, issuesVisibility)
	}
	// 私有作品插入 public Issue 必须被触发器拒绝（SQLSTATE 23514）。
	_, err := store.Exec(ctx, `insert into issues(id,work_id,number,author_id,title,body,visibility,created_at,updated_at)
		values('iss_bad','wk_g',1,'usr_g','x','', 'public',$1,$1)`, now)
	var pgErr *pgconn.PgError
	if err == nil || !errors.As(err, &pgErr) || pgErr.Code != "23514" {
		t.Fatalf("私有作品公开 Issue 应被 23514 拒绝，实际 err=%v", err)
	}
	// 公开作品可插入 public Issue；转私时 UPDATE 同时设两个 visibility，触发器归一为 internal。
	if _, err := store.Exec(ctx, `insert into works(id,owner_id,title,kind,slug,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,issues_visibility,issues_enabled,moderation_state,created_at,updated_at)
		values('wk_gp','usr_g','guard public','doc','guard-public','','public',false,false,'{}','','','',1,true,'public',true,'clear',$1,$1)`, now); err != nil {
		t.Fatalf("插入公开作品失败: %v", err)
	}
	if _, err := store.Exec(ctx, `insert into issues(id,work_id,number,author_id,title,body,visibility,created_at,updated_at)
		values('iss_good','wk_gp',1,'usr_g','公开','', 'public',$1,$1)`, now); err != nil {
		t.Fatalf("公开作品公开 Issue 应可插入: %v", err)
	}
	if _, err := store.Exec(ctx, `update works set visibility='private' where id='wk_gp'`); err != nil {
		t.Fatalf("转私失败: %v", err)
	}
	if err := store.QueryRow(ctx, `select issues_visibility from works where id='wk_gp'`).Scan(&issuesVisibility); err != nil || issuesVisibility != "internal" {
		t.Fatalf("转私后 issues_visibility 应为 internal: err=%v value=%q", err, issuesVisibility)
	}
	// notifications 去重唯一索引下 dedupe_key 冲突可忽略（幂等重试不重复）。
	if _, err := store.Exec(ctx, `insert into notifications(id,user_id,type,payload,dedupe_key,created_at)
		values('ntf_1','usr_g','issue_opened','{}'::jsonb,'dup:1',$1) on conflict do nothing`, now); err != nil {
		t.Fatalf("插入通知失败: %v", err)
	}
	if _, err := store.Exec(ctx, `insert into notifications(id,user_id,type,payload,dedupe_key,created_at)
		values('ntf_2','usr_g','issue_opened','{}'::jsonb,'dup:1',$1) on conflict do nothing`, now); err != nil {
		t.Fatalf("重复通知应被忽略而非报错: %v", err)
	}
	var notifications int
	if err := store.QueryRow(ctx, `select count(*) from notifications where user_id='usr_g'`).Scan(&notifications); err != nil || notifications != 1 {
		t.Fatalf("dedupe_key 冲突应只保留 1 条通知: err=%v count=%d", err, notifications)
	}
}
