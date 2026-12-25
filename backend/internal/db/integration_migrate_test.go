package db_test

// P4 迁移器集成测试：需要 YAJI_TEST_DATABASE_URL；每个测试使用独立 schema 隔离。
//
// 覆盖：
//   - 空库 0001→head 一次成功，Plan/Status 只读零写；
//   - 已迁移到 0015 的存量库升级到 0016，校验和自动回填、重复执行幂等；
//   - 0016 失败注入：单文件事务整体回滚，schema_migrations 不前进，修复后可重试；
//   - 已应用迁移文件被改写（校验和不符）时拒绝继续，不静默接受历史被重写。

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"yaji/internal/db"
	"yaji/internal/notifications"
	migrations "yaji/migrations"
)

func TestReadOnlySnapshotKeepsOneViewAcrossConcurrentCommit(t *testing.T) {
	schema := "snapshot_read_" + strconv.FormatInt(time.Now().UnixNano(), 10)
	store := newMigrateTestStore(t, schema)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := store.Exec(ctx, `create table snapshot_values (value integer not null)`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec(ctx, `insert into snapshot_values(value) values (1)`); err != nil {
		t.Fatal(err)
	}

	readFirst := make(chan struct{})
	continueRead := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		result <- store.WithReadOnlySnapshot(ctx, func(snapshotCtx context.Context) error {
			var first int
			if err := store.QueryRow(snapshotCtx, `select value from snapshot_values`).Scan(&first); err != nil {
				return err
			}
			close(readFirst)
			select {
			case <-continueRead:
			case <-snapshotCtx.Done():
				return snapshotCtx.Err()
			}
			var second int
			if err := store.QueryRow(snapshotCtx, `select value from snapshot_values`).Scan(&second); err != nil {
				return err
			}
			if first != second {
				return fmt.Errorf("snapshot changed across reads: %d then %d", first, second)
			}
			return nil
		})
	}()
	select {
	case <-readFirst:
	case <-ctx.Done():
		t.Fatal("只读快照没有完成第一次读取")
	}
	if _, err := store.Exec(ctx, `update snapshot_values set value=2`); err != nil {
		t.Fatal(err)
	}
	close(continueRead)
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("只读快照第二次读取超时")
	}
}

const expectedHead = 45

func checkUpgradePlan(t *testing.T, plan *db.MigrationPlan, from int64) {
	t.Helper()
	if plan.AppliedHead != from || plan.Head != expectedHead || int64(len(plan.Pending)) != expectedHead-from {
		t.Fatalf("unexpected plan after %d: %+v", from, plan)
	}
	for i, f := range plan.Pending {
		if want := from + int64(i) + 1; f.Version != want {
			t.Fatalf("expected pending migration %d, got %d", want, f.Version)
		}
	}
}

func newMigrateTestStore(t *testing.T, schema string) *db.Store {
	t.Helper()
	dbURL := strings.TrimSpace(os.Getenv("YAJI_TEST_DATABASE_URL"))
	if dbURL == "" {
		t.Skip("未设置 YAJI_TEST_DATABASE_URL；迁移器集成测试跳过")
	}
	ctx := context.Background()
	adminCfg, err := pgxpool.ParseConfig(dbURL)
	if err != nil {
		t.Fatalf("解析测试数据库 DSN 失败: %v", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, adminCfg)
	if err != nil {
		t.Fatalf("连接测试数据库失败: %v", err)
	}
	defer pool.Close()
	for _, stmt := range []string{
		`drop schema if exists ` + schema + ` cascade`,
		`create schema ` + schema,
	} {
		if _, err := pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("准备隔离 schema 失败: %v", err)
		}
	}
	cfg, err := pgxpool.ParseConfig(dbURL)
	if err != nil {
		t.Fatalf("解析测试数据库 DSN 失败: %v", err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	isolated, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("连接隔离 schema 失败: %v", err)
	}
	store := &db.Store{Pool: isolated}
	t.Cleanup(func() {
		isolated.Close()
		cleanupCfg, err := pgxpool.ParseConfig(dbURL)
		if err != nil {
			return
		}
		cleanup, err := pgxpool.NewWithConfig(context.Background(), cleanupCfg)
		if err != nil {
			return
		}
		defer cleanup.Close()
		_, _ = cleanup.Exec(context.Background(), `drop schema if exists `+schema+` cascade`)
	})
	return store
}

type embeddedMigration struct {
	version int64
	name    string
	body    []byte
}

func embeddedMigrations(t *testing.T) []embeddedMigration {
	t.Helper()
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		t.Fatalf("读取内嵌迁移失败: %v", err)
	}
	var out []embeddedMigration
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		prefix := strings.SplitN(entry.Name(), "_", 2)[0]
		version, err := strconv.ParseInt(prefix, 10, 64)
		if err != nil {
			t.Fatalf("迁移文件名版本号非法: %s", entry.Name())
		}
		body, err := fs.ReadFile(migrations.FS, entry.Name())
		if err != nil {
			t.Fatalf("读取迁移 %s 失败: %v", entry.Name(), err)
		}
		out = append(out, embeddedMigration{version: version, name: entry.Name(), body: body})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	return out
}

// applyMigrationsUpTo 模拟旧版迁移器：逐文件事务应用，schema_migrations 不记录 checksum。
func applyMigrationsUpTo(t *testing.T, ctx context.Context, store *db.Store, maxVersion int64) {
	t.Helper()
	if _, err := store.Exec(ctx, `create table schema_migrations (
		version bigint primary key,
		name text not null,
		applied_at timestamptz not null default now()
	)`); err != nil {
		t.Fatalf("创建旧版 schema_migrations 失败: %v", err)
	}
	for _, m := range embeddedMigrations(t) {
		if m.version > maxVersion {
			continue
		}
		err := store.WithTx(ctx, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, string(m.body), pgx.QueryExecModeSimpleProtocol); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `insert into schema_migrations(version,name) values($1,$2)`, m.version, m.name)
			return err
		})
		if err != nil {
			t.Fatalf("应用旧迁移 %s 失败: %v", m.name, err)
		}
	}
}

func scalarInt(t *testing.T, ctx context.Context, store *db.Store, sql string, args ...any) int64 {
	t.Helper()
	var v int64
	if err := store.QueryRow(ctx, sql, args...).Scan(&v); err != nil {
		t.Fatalf("查询 %q 失败: %v", sql, err)
	}
	return v
}

func scalarBool(t *testing.T, ctx context.Context, store *db.Store, sql string, args ...any) bool {
	t.Helper()
	var v bool
	if err := store.QueryRow(ctx, sql, args...).Scan(&v); err != nil {
		t.Fatalf("查询 %q 失败: %v", sql, err)
	}
	return v
}

func scalarText(t *testing.T, ctx context.Context, store *db.Store, sql string, args ...any) string {
	t.Helper()
	var v string
	if err := store.QueryRow(ctx, sql, args...).Scan(&v); err != nil {
		t.Fatalf("查询 %q 失败: %v", sql, err)
	}
	return v
}

func TestMigrateEmptyAndPlanReadOnly(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	store := newMigrateTestStore(t, "db_migrate_empty_it")

	planBefore, err := db.PlanMigrations(ctx, store)
	if err != nil {
		t.Fatalf("空库 PlanMigrations 失败: %v", err)
	}
	if planBefore.SchemaMigrationsExists {
		t.Fatal("空库计划不应已存在 schema_migrations")
	}
	if planBefore.AppliedHead != 0 || len(planBefore.Pending) == 0 {
		t.Fatalf("空库计划异常: appliedHead=%d pending=%d", planBefore.AppliedHead, len(planBefore.Pending))
	}
	if scalarBool(t, ctx, store, `select to_regclass('schema_migrations') is not null`) {
		t.Fatal("只读 PlanMigrations 创建了 schema_migrations（dry-run 必须零写）")
	}

	if err := db.MigrateWithOptions(ctx, store, db.MigrateOptions{Timeout: 2 * time.Minute}); err != nil {
		t.Fatalf("空库迁移失败: %v", err)
	}
	plan, err := db.PlanMigrations(ctx, store)
	if err != nil {
		t.Fatalf("迁移后 PlanMigrations 失败: %v", err)
	}
	if !plan.UpToDate || len(plan.Pending) != 0 {
		t.Fatalf("迁移后仍有待应用: pending=%d warnings=%v", len(plan.Pending), plan.Warnings)
	}
	if plan.AppliedHead != plan.Head || plan.Head != expectedHead {
		t.Fatalf("head 不符：appliedHead=%d head=%d，期望均=%d", plan.AppliedHead, plan.Head, expectedHead)
	}
	if len(plan.Applied) != expectedHead {
		t.Fatalf("已应用文件数=%d，期望 %d", len(plan.Applied), expectedHead)
	}
	for _, f := range plan.Applied {
		if f.ChecksumMatches == nil || !*f.ChecksumMatches {
			t.Fatalf("迁移 %s 校验和未记录/不匹配", f.Name)
		}
		if f.Statements <= 0 || f.SHA256 == "" {
			t.Fatalf("迁移 %s 计划缺少语句数/校验和", f.Name)
		}
	}
	status, err := db.ReadMigrationStatus(ctx, store)
	if err != nil {
		t.Fatalf("ReadMigrationStatus 失败: %v", err)
	}
	if !status.Healthy() {
		t.Fatalf("空库迁移后状态不健康: %+v", status)
	}

	// 幂等重跑：不新增记录、不报错。
	before := scalarInt(t, ctx, store, `select count(*) from schema_migrations`)
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatalf("迁移器幂等重跑失败: %v", err)
	}
	after := scalarInt(t, ctx, store, `select count(*) from schema_migrations`)
	if before != after {
		t.Fatalf("幂等重跑新增了迁移记录：%d → %d", before, after)
	}
}

func TestMigrateFrom0015AndFailureRollback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	store := newMigrateTestStore(t, "db_migrate_upgrade_it")
	applyMigrationsUpTo(t, ctx, store, 15)

	// 0015 存量库：待应用 0016 至当前版本，旧记录没有校验和，新表尚未创建。
	plan, err := db.PlanMigrations(ctx, store)
	if err != nil {
		t.Fatalf("0015 库 PlanMigrations 失败: %v", err)
	}
	checkUpgradePlan(t, plan, 15)
	if len(plan.UnrecordedChecksums) != 15 {
		t.Fatalf("旧库应有 15 个未记录校验和，实际 %d", len(plan.UnrecordedChecksums))
	}
	if scalarBool(t, ctx, store, `select to_regclass('retention_job_state') is not null`) {
		t.Fatal("dry-run 计划不应创建 0016 新表（必须零写）")
	}

	// 失败注入：预置同名但缺列的 retention_job_state，使 0016 的 comment/insert 失败。
	if _, err := store.Exec(ctx, `create table retention_job_state (job text primary key)`); err != nil {
		t.Fatalf("注入冲突表失败: %v", err)
	}
	err = db.MigrateWithOptions(ctx, store, db.MigrateOptions{Timeout: time.Minute})
	if err == nil || !strings.Contains(err.Error(), "0016_p4_retention.sql") {
		t.Fatalf("0016 应失败并指出文件名，实际 err=%v", err)
	}
	if got := scalarInt(t, ctx, store, `select coalesce(max(version),0) from schema_migrations`); got != 15 {
		t.Fatalf("失败后 schema_migrations 前进了：max(version)=%d，期望 15", got)
	}
	if !scalarBool(t, ctx, store, `select to_regclass('retention_job_state') is not null`) {
		t.Fatal("注入表不应被删除（验证失败未半删）")
	}

	// 修复后可重试：删掉冲突表，0016 及后续迁移成功应用，历史校验和回填。
	if _, err := store.Exec(ctx, `drop table retention_job_state`); err != nil {
		t.Fatalf("清理冲突表失败: %v", err)
	}
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatalf("修复后重试迁移失败（应可重试）: %v", err)
	}
	if got := scalarInt(t, ctx, store, `select coalesce(max(version),0) from schema_migrations`); got != expectedHead {
		t.Fatalf("重试后 head=%d，期望 %d", got, expectedHead)
	}
	if got := scalarInt(t, ctx, store, `select count(*) from schema_migrations where checksum is null or checksum=''`); got != 0 {
		t.Fatalf("重试后仍有 %d 条记录未回填校验和", got)
	}
	if !scalarBool(t, ctx, store, `select to_regclass('retention_job_state') is not null`) {
		t.Fatal("0016 重试后 retention_job_state 未创建")
	}
	if got := scalarInt(t, ctx, store, `select count(*) from retention_job_state`); got != 4 {
		t.Fatalf("retention_job_state 种子行=%d，期望 4", got)
	}

	// 0016 可重复执行（幂等）：手工复跑 SQL 不报错、不重复种子。
	var body string
	for _, m := range embeddedMigrations(t) {
		if m.version == 16 {
			body = string(m.body)
		}
	}
	if body == "" {
		t.Fatal("未找到 0016 迁移文件")
	}
	err = store.WithTx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, body, pgx.QueryExecModeSimpleProtocol)
		return err
	})
	if err != nil {
		t.Fatalf("0016 手工复跑失败（应幂等）: %v", err)
	}
	if got := scalarInt(t, ctx, store, `select count(*) from retention_job_state`); got != 4 {
		t.Fatalf("0016 复跑后种子行=%d，期望 4", got)
	}

	// 状态可读且健康。
	status, err := db.ReadMigrationStatus(ctx, store)
	if err != nil {
		t.Fatalf("ReadMigrationStatus 失败: %v", err)
	}
	if !status.Healthy() || status.AppliedHead != expectedHead {
		t.Fatalf("升级后状态异常: %+v", status)
	}
}

func TestMigrateFrom0021ToHead(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	store := newMigrateTestStore(t, "db_migrate_0021_it")
	applyMigrationsUpTo(t, ctx, store, 21)

	plan, err := db.PlanMigrations(ctx, store)
	if err != nil {
		t.Fatalf("0021 库 PlanMigrations 失败: %v", err)
	}
	checkUpgradePlan(t, plan, 21)
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatalf("0021 → %04d 迁移失败: %v", expectedHead, err)
	}
	if got := scalarInt(t, ctx, store, `select coalesce(max(version),0) from schema_migrations`); got != expectedHead {
		t.Fatalf("0021 升级后 head=%d，期望 %d", got, expectedHead)
	}
	if !scalarBool(t, ctx, store, `select to_regclass('version_preview_derivatives') is not null and to_regclass('agent_tasks') is not null and to_regclass('agent_steps') is not null and to_regclass('gallery_picks') is not null and to_regclass('version_thanks') is null`) {
		t.Fatal("升级后缺少预览、任务或展厅表")
	}
}

func TestMigrateRetireThanks(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	store := newMigrateTestStore(t, "db_migrate_rc2_it")
	applyMigrationsUpTo(t, ctx, store, 31)
	if _, err := store.Exec(ctx, `insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at) values('u','artist','作者','x','member','active',now(),now());
		insert into creator_exhibitions(user_id,displayed) values('u',array['thanked','published','thanks_100','inspired'])`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatal(err)
	}
	if !scalarBool(t, ctx, store, `select displayed=array['published','inspired'] and revision=2 and to_regclass('version_thanks') is null from creator_exhibitions where user_id='u'`) {
		t.Fatal("retired milestones were not removed cleanly")
	}
}

func TestMigrateRejectsRewrittenHistory(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	store := newMigrateTestStore(t, "db_migrate_checksum_it")
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	// 模拟已应用文件被改写：篡改记录的 checksum。
	tampered := "deadbeef"
	if _, err := store.Exec(ctx, `update schema_migrations set checksum=$1 where version=15`, tampered); err != nil {
		t.Fatalf("篡改 checksum 失败: %v", err)
	}
	plan, err := db.PlanMigrations(ctx, store)
	if err != nil {
		t.Fatalf("PlanMigrations 失败: %v", err)
	}
	if len(plan.ChecksumMismatches) != 1 || plan.ChecksumMismatches[0] != 15 {
		t.Fatalf("未检出 0015 校验和不匹配: %+v", plan.ChecksumMismatches)
	}
	err = db.Migrate(ctx, store)
	if err == nil || !strings.Contains(err.Error(), "在应用后被修改") {
		t.Fatalf("改写历史应被拒绝，实际 err=%v", err)
	}
	status, err := db.ReadMigrationStatus(ctx, store)
	if err != nil {
		t.Fatalf("ReadMigrationStatus 失败: %v", err)
	}
	if status.Healthy() {
		t.Fatal("校验和不匹配时 status 不应判健康")
	}
}

func TestMigrateShowcaseExamples(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	store := newMigrateTestStore(t, "db_migrate_showcase_it")
	applyMigrationsUpTo(t, ctx, store, 26)
	for _, stmt := range []string{
		`insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at) values('usr_demo','demo','作者','x','member','active',now(),now())`,
		`insert into works(id,owner_id,title,kind,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,published_at,created_at,updated_at,slug,kind_source)
        values('wk_doc','usr_demo','作品','doc','','public',false,false,'{}','notes','offline','',1,true,now(),now(),now(),'demo','auto')`,
		`insert into work_versions(id,work_id,semver,status,digest,profile,created_at,published_at) values
        ('ver_one','wk_doc','1.0.0','published','sha256:one','{"showcase":{"headline":"标题","before":"甲","after":"乙"},"capability":{"task":"任务"}}',now(),now()),
        ('ver_two','wk_doc','2.0.0','published','sha256:two','{"showcase":{"headline":"保留"}}',now(),now())`,
	} {
		if _, err := store.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatal(err)
	}
	if !scalarBool(t, ctx, store, `select count(*)=2 from work_versions where
        (id='ver_one' and digest='sha256:one' and profile='{"showcase":{"headline":"标题","examples":[{"before":"甲","after":"乙"}]},"capability":{"task":"任务"}}'::jsonb)
        or (id='ver_two' and digest='sha256:two' and profile='{"showcase":{"headline":"保留"}}'::jsonb)`) {
		t.Fatal("样例迁移改变了版本内容")
	}
	if _, err := store.Exec(ctx, `update work_versions set profile='{}' where id='ver_one'`); err == nil || !strings.Contains(err.Error(), "immutable") {
		t.Fatalf("迁移后版本冻结缺失: %v", err)
	}
}

func TestMigrateCommunityDoesNotNotifyPastReleases(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	store := newMigrateTestStore(t, "db_migrate_community_it")
	applyMigrationsUpTo(t, ctx, store, 27)
	for _, stmt := range []string{
		`insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at)
        select 'usr_'||x,x,x,'x','member','active',now(),now() from unnest(array['alice','bob']) x`,
		`insert into works(id,owner_id,title,kind,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,published_at,created_at,updated_at,slug,kind_source)
        select 'wk_'||x,'usr_'||u,x,'doc','','private',false,false,'{}','notes','offline','',1,x<>'draft',now(),now(),now(),x,'auto'
        from (values ('original','alice'),('result','bob'),('draft','bob')) v(x,u)`,
		`insert into work_versions(id,work_id,semver,status,digest,relations,created_at,published_at) values
        ('ver_one','wk_original','1.0.0','published','sha256:one',null,now(),now()),
        ('ver_two','wk_result','1.0.0','published','sha256:two','[{"kind":"created_with","versionId":"ver_one"}]',now(),now()),
        ('ver_three','wk_draft','1.0.0','published','sha256:three','[{"kind":"derived_from","versionId":"ver_one"}]',now(),now())`,
	} {
		if _, err := store.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatal(err)
	}
	if !scalarBool(t, ctx, store, `select count(*)=4 and bool_and((work_id,milestone) in (
        ('wk_original','debut'),('wk_original','first_reuse'),('wk_result','debut'),('wk_result','credit:wk_original')))
        and not exists (select from notification_outbox) and not exists(select from notifications) from publication_milestones`) {
		t.Fatal("升级应保留公开历史，跳过草稿并保持收件箱为空")
	}
}

func TestMigrateIssueEvidenceKeepsLegacyScope(t *testing.T) {
	ctx := t.Context()
	store := newMigrateTestStore(t, "db_migrate_issue_evidence_it")
	applyMigrationsUpTo(t, ctx, store, 34)
	for _, stmt := range []string{
		`insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at) values('usr_demo','demo','作者','x','member','active',now(),now())`,
		`insert into works(id,owner_id,title,kind,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,published_at,created_at,updated_at,slug,kind_source)
        values('wk_doc','usr_demo','作品','doc','','public',false,false,'{}','notes','offline','',1,true,now(),now(),now(),'demo','auto')`,
		`insert into work_versions(id,work_id,semver,status,digest,created_at,published_at)
        values('ver_one','wk_doc','1.0.0','published','sha256:one',now(),now())`,
		`insert into version_evidence(id,work_id,version_id,client,task,outcome,recorded_by,recorded_at)
        values('ev_one','wk_doc','ver_one','local','修复 #1','passed','usr_demo',now())`,
	} {
		if _, err := store.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatal(err)
	}
	if !scalarBool(t, ctx, store, `select count(*)=1 from version_evidence where id='ev_one' and outcome='passed' and task='修复 #1'
        and issue_id is null and issue_revision is null and verification_kind is null and agent_task_id is null`) {
		t.Fatal("原始版本证据丢失或被追溯关联")
	}
}

func TestMigrateTaskVerificationKind(t *testing.T) {
	ctx := t.Context()
	store := newMigrateTestStore(t, "db_migrate_task_verification_kind")
	applyMigrationsUpTo(t, ctx, store, 35)
	for _, stmt := range []string{
		`insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at) values('usr_demo','demo','作者','x','member','active',now(),now())`,
		`insert into works(id,owner_id,title,kind,summary,visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,published_at,created_at,updated_at,slug,kind_source)
        values('wk_doc','usr_demo','作品','doc','','public',false,false,'{}','notes','offline','',1,true,now(),now(),now(),'demo','auto')`,
		`insert into work_versions(id,work_id,semver,status,digest,created_at,published_at)
        values('ver_one','wk_doc','1.0.0','published','sha256:one',now(),now())`,
		`insert into agent_tasks(id,actor_id,work_id,version_id,goal,issue_number,revision,work_revision,version_digest,target_fingerprint,status)
        values('task_old','usr_demo','wk_doc','ver_one','repair',1,2,1,'sha256:one','original','active')`,
	} {
		if _, err := store.Exec(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatal(err)
	}
	if !scalarBool(t, ctx, store, `select count(*)=1 from agent_tasks where id='task_old' and revision=2 and target_fingerprint='original'
        and minimum_verification_kind is null`) {
		t.Fatal("升级后旧修复任务的修订或门槛已改变")
	}
	if _, err := store.Exec(ctx, `update agent_tasks set minimum_verification_kind='automated'`); err == nil {
		t.Fatal("不能把记录方式作为最低验证种类")
	}
}

func TestMigrateFrom0036PreservesDiscussionHistory(t *testing.T) {
	ctx := t.Context()
	store := newMigrateTestStore(t, "db_migrate_discussion_it")
	applyMigrationsUpTo(t, ctx, store, 36)

	// 旧话题与已修复 Issue 同名，回复还提到编号并附上修复版，仍不能据此建立关联。
	if _, err := store.Exec(ctx, `
		insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at)
		select x,x,x,'x','member','active',now(),now() from unnest(array['owner','reader','reporter']) x;
		insert into works(id,owner_id,title,kind,summary,visibility,issues_visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,published_at,created_at,updated_at,slug,kind_source)
		values('wk','owner','周报','doc','','public','public',false,false,'{}','notes','offline','',1,true,now(),now(),now(),'weekly','auto');
		insert into work_versions(id,work_id,semver,status,digest,created_at,published_at)
		values('ver','wk','1.0.1','published','sha256:fix',now(),now());
		insert into issues(id,work_id,number,author_id,title,visibility,state,state_reason,fixed_version_id,closed_by,closed_at,created_at,updated_at)
		values('iss','wk',1,'reporter','缺少负责人','public','closed','completed','ver','owner',now(),now(),now());
		insert into work_topics(id,work_id,author_id,body,created_at,updated_at)
		values('topic','wk','reader','缺少负责人',now(),now());
		insert into work_topic_replies(id,topic_id,author_id,body,card_work_id,card_version_id,created_at)
		values('reply','topic','owner','已修复 #1','wk','ver',now());
		insert into notifications(id,user_id,type,work_id,issue_id,actor_id,payload,dedupe_key,read_at,created_at)
		values('closed','reporter','issue_closed','wk','iss','owner','{"versionId":"ver"}','closed',now(),now()),
		      ('reuse','reader','new_reuse','wk',null,'owner','{}','reuse',null,now());
		insert into notification_outbox(id,user_id,type,work_id,dedupe_key,created_at)
		values('pending','reader','followed_release','wk','release',now());
		insert into community_mutes(user_id,type)
		select 'reporter',x from unnest(array['first_reuse','new_reuse','followed_release','related_release','creator_featured']) x;
	`); err != nil {
		t.Fatal(err)
	}
	plan, err := db.PlanMigrations(ctx, store)
	if err != nil {
		t.Fatal(err)
	}
	checkUpgradePlan(t, plan, 36)

	// 对比完整行，包含已读时间、未读、去重键、待投递状态及原有静音偏好。
	history := map[string]string{}
	for _, table := range []string{"work_topics", "work_topic_replies", "issues", "notifications", "notification_outbox", "community_mutes"} {
		query := `select jsonb_agg(old_row order by old_row)::text from (
            select to_jsonb(r)-'resolution_revision'-'topic_link_id'-'reply_order' as old_row from ` + table + ` r) snapshot`
		history[query] = scalarText(t, ctx, store, query)
	}
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatal(err)
	}
	if got := scalarInt(t, ctx, store, `select count(*) from work_topic_issues`); got != 0 {
		t.Fatalf("从历史讨论推断了 %d 条关联", got)
	}
	for query, before := range history {
		if after := scalarText(t, ctx, store, query); before != after {
			t.Fatalf("升级后历史数据改变或补发通知（%s）：%s → %s", query, before, after)
		}
	}

	if _, err := store.Exec(ctx, `
		insert into work_topic_issues(topic_id,issue_id,work_id,linked_by) values('topic','iss','wk','owner');
		insert into notifications(id,user_id,type,work_id,created_at)
		select x,'reader',x,'wk',now() from unnest(array['topic_reply','topic_resolved','issue_fixed']) x;
		insert into community_mutes(user_id,type) values('reader','topic_reply'),('reader','topic_resolved');
	`); err != nil {
		t.Fatalf("升级后无法写入显式关联、新通知或静音偏好: %v", err)
	}
	if _, err := store.Exec(ctx, `insert into community_mutes(user_id,type) values('reader','issue_fixed')`); err == nil || !strings.Contains(err.Error(), "community_mutes_type_check") {
		t.Fatalf("issue_fixed 应受事务通知不可静音的约束: %v", err)
	}
}

func TestMigrateFrom0038PreservesDiscussionEvents(t *testing.T) {
	ctx := t.Context()
	store := newMigrateTestStore(t, "db_migrate_resolution_it")
	applyMigrationsUpTo(t, ctx, store, 38)
	// 0038 wrote the application's nanoseconds in issue_closed and PostgreSQL
	// epoch seconds in fixed. Use a nonzero sub-microsecond remainder and a
	// future closed_at to ensure migration does not compare the two clocks.
	if _, err := store.Exec(ctx, `
		insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at)
		select x,x,x,'x','member','active',now(),now() from unnest(array['owner','reader','reporter','assignee']) x;
		insert into works(id,owner_id,title,kind,summary,visibility,issues_visibility,allow_fork,featured,tags,cover,environment,network,revision,ever_public,published_at,created_at,updated_at,slug,kind_source)
		values('wk','owner','周报','doc','','public','public',false,false,'{}','notes','offline','',1,true,now(),now(),now(),'weekly','auto');
		insert into work_versions(id,work_id,semver,status,digest,created_at,published_at,license_source)
		values('v','wk','1.0.1','published','sha256:fix',now(),now(),'user');
		insert into issues(id,work_id,number,author_id,title,visibility,state,state_reason,fixed_version_id,closed_by,closed_at,created_at,updated_at)
		values('i','wk',1,'reporter','修复示例','public','closed','completed','v','owner','2033-05-18 03:33:20.123456+00',now(),now());
		insert into issue_assignees(issue_id,user_id,assigned_at) values ('i','assignee',now());
		insert into work_topics(id,work_id,author_id,body,created_at,updated_at)
		values('t','wk','reader','示例',now(),now());
		insert into work_topic_issues(topic_id,issue_id,work_id,created_at) values('t','i','wk',now()-interval '2 hours');
		insert into community_mutes(user_id,type) values('reader','topic_reply');
		insert into notifications(id,user_id,type,work_id,issue_id,payload,dedupe_key,read_at,created_at) values
		('closed','reporter','issue_closed','wk','i','{"versionId":"v"}','issue_closed:i:2000000000123456789',now(),now()),
		('prior','reporter','issue_closed','wk','i','{"versionId":"v"}','issue_closed:i:1999999999123456789',null,now()),
		('relinked','reader','topic_resolved','wk','i','{"topicId":"t","versionId":"v"}','fixed:i:2000000000.123456:v',null,now()-interval '1 hour');
		insert into notification_outbox(id,user_id,type,work_id,issue_id,payload,dedupe_key,created_at) values
		('fix','assignee','issue_fixed','wk','i','{"versionId":"v"}','fixed:i:2000000000.123456:v',now()),
		('notice','reader','topic_resolved','wk','i','{"topicId":"t","versionId":"v"}','fixed:i:2000000000.123456:v',now());
	`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatal(err)
	}
	if !scalarBool(t, ctx, store, `select count(*)=3 from notifications`) ||
		!scalarBool(t, ctx, store, `select count(*)=2 from notification_outbox where status='pending'`) ||
		!scalarBool(t, ctx, store, `select count(*)=1 from community_mutes where user_id='reader' and type='topic_reply'`) {
		t.Fatal("migration changed notification counts, queue status or preferences")
	}
	if sent, failed, err := notifications.Dispatch(ctx, store, 20); err != nil || sent != 2 || failed != 0 {
		t.Fatal(sent, failed, err)
	}
	read := func(user string) []notifications.View {
		t.Helper()
		page, err := notifications.ScanPage(ctx, store, user, false, 10, "")
		if err != nil {
			t.Fatal(err)
		}
		rows, err := notifications.ResolveDiscussion(ctx, store, user, page.Items)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	closed := read("reporter")
	if len(closed) != 2 || closed[0].ID != "prior" || closed[0].Payload["versionId"] != nil || closed[0].ReadAt != nil ||
		closed[1].ReadAt == nil || closed[1].Payload["semver"] != "1.0.1" {
		t.Fatal(closed)
	}
	if rows := read("assignee"); len(rows) != 1 || rows[0].Payload["versionId"] != "v" {
		t.Fatal(rows)
	}
	if rows := read("reader"); len(rows) != 1 || rows[0].ID != "relinked" || rows[0].Payload["topicId"] != "t" {
		t.Fatal(rows)
	}
}

func TestMigrateFrom0040PreservesIndependentGrants(t *testing.T) {
	ctx := t.Context()
	store := newMigrateTestStore(t, "db_migrate_0040_it")
	applyMigrationsUpTo(t, ctx, store, 40)
	if _, err := store.Exec(ctx, `
      insert into users(id,username,display_name,issuer,subject,role,created_at,updated_at)
        values ('m','author','合成作者','https://test.invalid',gen_random_uuid(),'member',now(),now());
      insert into sessions(id,user_id,token_hash,csrf_token,created_at,expires_at,platform_sid,subject_version,policy_version)
        values ('web','m','web-test','test',now(),now()+interval '1 hour','test',7,3);
      insert into oauth_clients values ('independent','external','{}','{authorization_code,refresh_token}','{code}','none','yaji:read',now());
      insert into oauth_tokens(id,token_hash,kind,client_id,user_id,scope,family_id,created_at,expires_at,subject_version,policy_version)
        select kind,kind,kind,'independent','m','yaji:read','test',now(),now()+interval '1 hour',7,3 from unnest(array['access','refresh']) kind;
    `); err != nil {
		t.Fatal(err)
	}
	plan, err := db.PlanMigrations(ctx, store)
	if err != nil {
		t.Fatal(err)
	}
	checkUpgradePlan(t, plan, 40)
	if err = db.Migrate(ctx, store); err != nil {
		t.Fatal(err)
	}
	if !scalarBool(t, ctx, store, `select (select count(*) from sessions where revoked_at is null)=1
        and (select count(*) from oauth_tokens where revoked_at is null and platform_sid is null and subject_version=7 and policy_version=3)=2
        and not exists(select from delegation_tokens) and not exists(select from delegation_proofs)`) {
		t.Fatal("0041 affected independent grants")
	}
}

func TestMigrateFrom0041Identity(t *testing.T) {
	ctx := t.Context()
	store := newMigrateTestStore(t, "db_migrate_0041_identity")
	applyMigrationsUpTo(t, ctx, store, 41)
	if _, err := store.Exec(ctx, `
 insert into users(id,username,display_name,issuer,subject,role,created_at,updated_at)
 select name,name,'test',origin,gen_random_uuid(),'admin',now(),now()
 from (values('existing','https://issuer.example.test'),('archive','urn:yaji:retired'),('sample','urn:yaji:sample')) u(name,origin);
 insert into sessions(id,user_id,token_hash,csrf_token,created_at,expires_at,platform_sid,subject_version,policy_version)
 values('sid','existing','test','test',now(),now()+interval '1 hour','session',2,1);
 insert into delegation_tokens(id,token_hash,user_id,platform_sid,subject_version,policy_version,client_id,resource,purpose,scope,assertion_jti,expires_at)
 values('read','test','existing','session',2,1,'ai-cloud-yaji','https://works.example.test/mcp','read','yaji:read','reference',now()+interval '3 minutes');
 insert into delegation_proofs values('client','ai-cloud-yaji','digest',now()+interval '1 minute');
 `); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.Migrate(ctx, store); err != nil {
			t.Fatal(err)
		}
	}
	if !scalarBool(t, ctx, store, `select (select count(*) from user_identities)=1 and not exists(select from user_credentials)
 and exists(select from users u join user_identities i on i.user_id=u.id join sessions s on s.identity_id=i.id join delegation_tokens t on t.identity_id=i.id
 where i.source='oiam' and i.issuer=u.issuer and i.subject=u.subject::text and u.id='existing' and u.username='existing' and u.role='admin'
 and t.client_id='ai-cloud-yaji' and t.revoked_at is null and s.revoked_at is null) and exists(select from delegation_proofs)`) {
		t.Fatal("0041 provenance changed")
	}
}

func TestMigrateFrom0042Identity(t *testing.T) {
	ctx := t.Context()
	store := newMigrateTestStore(t, "db_migrate_0042_identity")
	applyMigrationsUpTo(t, ctx, store, 42)
	if _, err := store.Exec(ctx, `
insert into users(id,username,display_name,issuer,subject,role,created_at,updated_at)
 values('author','author','author','urn:yaji:external',gen_random_uuid(),'admin',now(),now());
insert into user_identities(id,user_id,source,issuer,subject)
 values('initial','author','oidc','https://example.test/op','Pair-A');
insert into sessions(id,user_id,identity_id,token_hash,csrf_token,created_at,expires_at,subject_version,policy_version)
 values('old','author','initial',gen_random_uuid()::text,gen_random_uuid()::text,now(),now()+interval '1 hour',1,1);
`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatal(err)
	}
	if !scalarBool(t, ctx, store, `select exists(select from user_identities i join sessions s on s.identity_id=i.id
 where i.id='initial' and i.retired_at is null and i.enabled and s.revoked_at is null)`) {
		t.Fatal("0042 active binding or session changed")
	}
	insert := `insert into user_identities(user_id,source,issuer,subject) values('author','direct','https://example.test/op','Pair-A')`
	if _, err := store.Exec(ctx, insert); err == nil {
		t.Fatal("two current bindings")
	}
	if _, err := store.Exec(ctx, `update user_identities set enabled=false,retired_at=now() where id='initial'`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec(ctx, `update user_identities set retired_at=null,enabled=true where id='initial'`); err == nil {
		t.Fatal("retired binding became current")
	}
	if _, err := store.Exec(ctx, insert); err != nil {
		t.Fatal(err)
	}
	if !scalarBool(t, ctx, store, `select exists(select from sessions s join user_identities i on i.id=s.identity_id
 where i.id='initial' and i.source='oidc' and not i.enabled and s.revoked_at is not null)`) {
		t.Fatal("historical authorization lost")
	}
}

func TestMigrateFrom0043ReviewedWrite(t *testing.T) {
	ctx := t.Context()
	store := newMigrateTestStore(t, "db_migrate_0043_review")
	applyMigrationsUpTo(t, ctx, store, 43)
	if _, err := store.Exec(ctx, `insert into delegation_proofs values('client','reader','test',now()+interval '1 hour');
 insert into direct_streams(issuer,received,head) values('https://direct.example.test',9,10);
 insert into users(id,username,display_name,issuer,subject,role,created_at,updated_at) values('m','author','作者','https://issuer.example.test',gen_random_uuid(),'member',now(),now());
 insert into delegation_tokens(id,token_hash,user_id,identity_id,platform_sid,subject_version,policy_version,client_id,resource,purpose,scope,assertion_jti,expires_at)
 values('test','test','m','m','session',1,1,'ai-cloud-yaji','https://example.test/mcp','read','yaji:read','test',now()+interval '1 minute')`); err != nil {
		t.Fatal(err)
	}
	plan, e := db.PlanMigrations(ctx, store)
	if e != nil {
		t.Fatal(e)
	}
	checkUpgradePlan(t, plan, 43)
	for range 2 {
		if e = db.Migrate(ctx, store); e != nil {
			t.Fatal(e)
		}
	}
	if !scalarBool(t, ctx, store, `select exists(select from direct_streams where received=9 and head=10) and exists(select from delegation_proofs where jti_hash='test') and exists(select from delegation_tokens where revoked_at is null) and not exists(select from write_registrations)`) {
		t.Fatal("read history changed or write enabled")
	}
	if _, e = store.Exec(ctx, `update delegation_tokens set scope='yaji:publish'`); e == nil {
		t.Fatal("read promoted")
	}
}

func TestMigrateFrom0044MultiDelegation(t *testing.T) {
	ctx := t.Context()
	store := newMigrateTestStore(t, "db_migrate_0044_multi")
	applyMigrationsUpTo(t, ctx, store, 44)
	if _, e := store.Exec(ctx, `insert into write_registrations(route,profile,issuer,client_id,resource,received,head,blocked)
 select r,'yaji-direct-reviewed-write-v1','https://issuer.test',r,'https://works.test/mcp',3,5,true from unnest(array['a','b'])r;
 insert into write_floors values('a','user','family.changed','draft',7);
 insert into reviewed_steps(business_key,route,user_id,identity_id,subject_hash,first_hash,binding_hash,constraints,args_hash,state,operation_id,receipt)
 values('same','a','member','binding','subject','first','binding','{}','args','committed','op1','{"operationId":"op1"}')`); e != nil {
		t.Fatal(e)
	}
	plan, err := db.PlanMigrations(ctx, store)
	if err != nil {
		t.Fatal(err)
	}
	checkUpgradePlan(t, plan, 44)
	for range 2 {
		if e := db.Migrate(ctx, store); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := store.Exec(ctx, `insert into reviewed_steps(business_key,route,user_id,identity_id,subject_hash,first_hash,binding_hash,constraints,args_hash,state)
 values('same','b','member','binding','subject','first','binding','{}','args','pending')`); e != nil {
		t.Fatal(e)
	}
	if _, e := store.Exec(ctx, `delete from reviewed_steps where route='a'`); e == nil {
		t.Fatal("immutable receipt deleted")
	}
	if !scalarBool(t, ctx, store, `select (select count(*) from reviewed_steps where business_key='same')=2
 and exists(select from reviewed_steps s join write_registrations r using(route) join write_floors f using(route)
 where s.receipt->>'operationId'='op1' and r.blocked and r.received=3 and r.head=5 and f.value=7) and not exists(select from m5_registrations)`) {
		t.Fatal("history lost")
	}
}
