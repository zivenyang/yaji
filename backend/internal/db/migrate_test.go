package db

import (
	"testing"
	"time"
)

func TestCountSQLStatements(t *testing.T) {
	cases := []struct {
		name string
		sql  string
		want int
	}{
		{"empty", "", 0},
		{"only comments", "-- a\n-- b;\n/* c; c */", 0},
		{"single with semicolon", "select 1;", 1},
		{"single without semicolon", "select 1", 1},
		{"two statements", "select 1;\nselect 2;", 2},
		{"semicolon in string", "select ';';\nselect 2;", 2},
		{"semicolon in dollar quote", "do $$ begin raise notice 'a;b'; end $$;\nselect 1;", 2},
		{"semicolon in tagged dollar quote", "do $body$ begin perform 1; end $body$;", 1},
		{"block comment with semicolon", "/* ; */ select 1;", 1},
		{"trailing comment after statement", "select 1; -- done", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CountSQLStatements([]byte(tc.sql)); got != tc.want {
				t.Fatalf("CountSQLStatements(%q)=%d，期望 %d", tc.sql, got, tc.want)
			}
		})
	}
}

func TestMigrationVersion(t *testing.T) {
	cases := map[string]int64{
		"0001_init.sql":                     1,
		"0016_p4_retention.sql":             16,
		"0017_remote_mcp.sql":               17,
		"0018_upload_object_claims.sql":     18,
		"0019_notification_suppression.sql": 19,
		"0020_real_data_metadata.sql":       20,
		"0021_version_draft_editable.sql":   21,
	}
	for name, want := range cases {
		got, err := migrationVersion(name)
		if err != nil {
			t.Fatalf("migrationVersion(%q) 失败: %v", name, err)
		}
		if got != want {
			t.Fatalf("migrationVersion(%q)=%d，期望 %d", name, got, want)
		}
	}
	for _, bad := range []string{"init.sql", "_x.sql", "abc_x.sql"} {
		if _, err := migrationVersion(bad); err == nil {
			t.Fatalf("migrationVersion(%q) 应失败", bad)
		}
	}
}

func TestLoadMigrationFiles(t *testing.T) {
	files, err := loadMigrationFiles()
	if err != nil {
		t.Fatalf("loadMigrationFiles 失败: %v", err)
	}
	if len(files) < 23 {
		t.Fatalf("迁移文件不足：got %d, 期望 >=23（候选 0023）", len(files))
	}
	for i := 1; i < len(files); i++ {
		if files[i-1].Version >= files[i].Version {
			t.Fatalf("迁移文件未按版本严格升序：%d >= %d", files[i-1].Version, files[i].Version)
		}
	}
	head := files[len(files)-1]
	if head.Version != 23 || head.Name != "0023_version_preview_derivatives.sql" {
		t.Fatalf("当前 migration head 期望 0023_version_preview_derivatives.sql，实际 %d/%s", head.Version, head.Name)
	}
	for _, f := range files {
		if len(f.SHA256) != 64 {
			t.Fatalf("迁移 %s 校验和长度异常: %q", f.Name, f.SHA256)
		}
		if f.SizeBytes == 0 || f.Statements == 0 {
			t.Fatalf("迁移 %s 内容为空（size=%d statements=%d）", f.Name, f.SizeBytes, f.Statements)
		}
		if len(f.Body) == 0 {
			t.Fatalf("迁移 %s 未读取到正文", f.Name)
		}
	}
	// 0013 含 8 张表与 DO 块，语句数应明显大于 10；防止计数器把美元引用块算成多条。
	for _, f := range files {
		if f.Version == 13 && f.Statements < 10 {
			t.Fatalf("0013 语句数估算异常: %d", f.Statements)
		}
	}
}

func TestResolveMigrationTimeout(t *testing.T) {
	t.Setenv(MigrationTimeoutEnv, "")
	if got := ResolveMigrationTimeout(0); got != DefaultMigrationTimeout {
		t.Fatalf("默认超时=%s，期望 %s", got, DefaultMigrationTimeout)
	}
	if got := ResolveMigrationTimeout(90 * time.Second); got != 90*time.Second {
		t.Fatalf("显式超时=%s，期望 90s", got)
	}
	t.Setenv(MigrationTimeoutEnv, "7m")
	if got := ResolveMigrationTimeout(0); got != 7*time.Minute {
		t.Fatalf("环境变量超时=%s，期望 7m", got)
	}
	t.Setenv(MigrationTimeoutEnv, "not-a-duration")
	if got := ResolveMigrationTimeout(0); got != DefaultMigrationTimeout {
		t.Fatalf("非法环境变量应回退默认，实际 %s", got)
	}
}
