// 迁移执行与只读计划/状态查询。
//
// 设计约束（P4 GA）：
//   - 迁移历史只增不改：每个文件只执行一次，执行记录写入 schema_migrations；
//     文件校验和写入 checksum 列，已应用文件被修改会被拒绝（防止静默重写历史）。
//   - 每个迁移文件在自己的事务里执行：失败时该文件整体回滚、schema_migrations 不前进，
//     已成功的前序文件保留；修复后可从失败文件重试（不需要手工清库）。
//   - 整个执行过程持有固定 key 的会话级 advisory lock，多实例不会同时迁移。
//   - 整个执行有超时（默认 5 分钟），可用参数或 YAJI_MIGRATION_TIMEOUT 覆盖。
//   - PlanMigrations / MigrationStatus 只读：不建表、不写 schema_migrations、不迁移。
package db

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"yaji/migrations"
)

const (
	// DefaultMigrationTimeout 是单次迁移执行的总超时（含锁等待与全部待应用文件）。
	DefaultMigrationTimeout = 5 * time.Minute
	// migrationLockKey 是跨实例迁移互斥使用的固定 advisory lock key。
	migrationLockKey int64 = 77802131
	// MigrationTimeoutEnv 可在不修改代码的情况下覆盖迁移超时（time.ParseDuration 格式）。
	MigrationTimeoutEnv = "YAJI_MIGRATION_TIMEOUT"
)

// migrationFile 是内嵌迁移文件的静态描述。
type migrationFile struct {
	Version    int64
	Name       string
	SizeBytes  int64
	SHA256     string
	Statements int
	Body       []byte
}

// MigrationFile 是迁移计划/状态中单个文件的描述（可 JSON 序列化，不含 SQL 正文）。
type MigrationFile struct {
	Version          int64      `json:"version"`
	Name             string     `json:"name"`
	SizeBytes        int64      `json:"sizeBytes"`
	SHA256           string     `json:"sha256"`
	Statements       int        `json:"statements"`
	Applied          bool       `json:"applied"`
	AppliedAt        *time.Time `json:"appliedAt,omitempty"`
	RecordedName     string     `json:"recordedName,omitempty"`
	RecordedChecksum string     `json:"recordedChecksum,omitempty"`
	// ChecksumMatches 为 nil 表示该版本在 checksum 列引入前应用、尚未记录校验和。
	ChecksumMatches *bool `json:"checksumMatches,omitempty"`
}

// MigrationPlan 是一次只读迁移计划。inSync=true 时不执行任何写操作。
type MigrationPlan struct {
	DryRun        bool       `json:"dryRun"`
	Timeout       string     `json:"timeout"`
	GeneratedAt   time.Time  `json:"generatedAt"`
	DatabaseTime  time.Time  `json:"databaseTime"`
	Head          int64      `json:"head"`
	AppliedHead   int64      `json:"appliedHead"`
	UpToDate      bool       `json:"upToDate"`
	LastAppliedAt *time.Time `json:"lastAppliedAt,omitempty"`
	// SchemaMigrationsExists=false 表示空库（尚未执行任何迁移）。
	SchemaMigrationsExists bool `json:"schemaMigrationsExists"`
	// MigrationLockHeld=true 表示另一个进程正在迁移；此时计划可能看到中间状态。
	MigrationLockHeld bool            `json:"migrationLockHeld"`
	Applied           []MigrationFile `json:"applied"`
	Pending           []MigrationFile `json:"pending"`
	// UnknownApplied 是 schema_migrations 中记录但当前二进制没有对应文件的版本（升级前删除文件/降级）。
	UnknownApplied []int64 `json:"unknownApplied,omitempty"`
	// ChecksumMismatches 是已应用文件的校验和与记录不一致的版本（历史被改写）。
	ChecksumMismatches []int64 `json:"checksumMismatches,omitempty"`
	// NameMismatches 是版本相同但文件名不同的记录（重命名历史文件）。
	NameMismatches []int64 `json:"nameMismatches,omitempty"`
	// UnrecordedChecksums 是旧库中在 checksum 列引入前应用、尚未回填校验和的版本。
	UnrecordedChecksums []int64  `json:"unrecordedChecksums,omitempty"`
	Warnings            []string `json:"warnings,omitempty"`
}

// MigrationStatus 是供 yaji-admin/healthz 读取的轻量迁移状态。
type MigrationStatus struct {
	Timeout                string     `json:"timeout"`
	GeneratedAt            time.Time  `json:"generatedAt"`
	Head                   int64      `json:"head"`
	AppliedHead            int64      `json:"appliedHead"`
	Pending                int        `json:"pending"`
	UpToDate               bool       `json:"upToDate"`
	SchemaMigrationsExists bool       `json:"schemaMigrationsExists"`
	MigrationLockHeld      bool       `json:"migrationLockHeld"`
	LastAppliedAt          *time.Time `json:"lastAppliedAt,omitempty"`
	ChecksumMismatches     []int64    `json:"checksumMismatches,omitempty"`
	NameMismatches         []int64    `json:"nameMismatches,omitempty"`
	UnknownApplied         []int64    `json:"unknownApplied,omitempty"`
	UnrecordedChecksums    []int64    `json:"unrecordedChecksums,omitempty"`
}

// Healthy 表示迁移历史完整、无待应用、无校验和/未知版本异常。
func (s MigrationStatus) Healthy() bool {
	if !s.SchemaMigrationsExists {
		return s.Head == 0
	}
	return s.UpToDate &&
		len(s.ChecksumMismatches) == 0 &&
		len(s.NameMismatches) == 0 &&
		len(s.UnknownApplied) == 0
}

// MigrateOptions 控制一次迁移执行。
type MigrateOptions struct {
	// Timeout<=0 时依次取 YAJI_MIGRATION_TIMEOUT 环境变量与 DefaultMigrationTimeout。
	Timeout time.Duration
}

// Migrate 以默认配置在咨询锁保护下执行内嵌迁移。每个文件一个事务、一个版本号。
func Migrate(ctx context.Context, store *Store) error {
	return MigrateWithOptions(ctx, store, MigrateOptions{})
}

// ResolveMigrationTimeout 返回本次迁移使用的超时，并给出可审计的来源无关结果。
func ResolveMigrationTimeout(explicit time.Duration) time.Duration {
	if explicit > 0 {
		return explicit
	}
	if raw := strings.TrimSpace(os.Getenv(MigrationTimeoutEnv)); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			return d
		}
	}
	return DefaultMigrationTimeout
}

// MigrateWithOptions 执行所有待应用迁移。
//
// 失败语义：某个文件失败时该文件事务回滚，schema_migrations 不写入该版本；
// 返回的错误带文件名与重试提示。已成功应用的前序文件不回滚（按文件原子），
// 修复失败原因后重跑即可从失败点继续，不需要数据库重建。
func MigrateWithOptions(ctx context.Context, store *Store, opts MigrateOptions) error {
	if store == nil || store.Pool == nil {
		return errors.New("迁移失败：数据库连接未初始化")
	}
	timeout := ResolveMigrationTimeout(opts.Timeout)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	files, err := loadMigrationFiles()
	if err != nil {
		return err
	}
	conn, err := store.Pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("获取迁移连接失败（超时 %s）: %w", timeout, err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `select pg_advisory_lock($1)`, migrationLockKey); err != nil {
		return fmt.Errorf("获取迁移锁失败（超时 %s，可能其他实例正在迁移）: %w", timeout, err)
	}
	defer func() {
		// 释放锁使用独立短超时，避免主 ctx 取消后锁泄漏。
		unlockCtx, unlockCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer unlockCancel()
		_, _ = conn.Exec(unlockCtx, `select pg_advisory_unlock($1)`, migrationLockKey)
	}()
	if err := ensureSchemaMigrations(ctx, conn); err != nil {
		return err
	}
	applied, err := readAppliedMigrations(ctx, conn)
	if err != nil {
		return err
	}
	byVersion := make(map[int64]appliedMigration, len(applied))
	for _, row := range applied {
		byVersion[row.Version] = row
	}
	// 已应用但当前二进制没有文件的版本 = 用旧二进制连新库（降级），拒绝继续。
	var unknown []int64
	for _, row := range applied {
		if _, ok := findMigrationFile(files, row.Version); !ok {
			unknown = append(unknown, row.Version)
		}
	}
	if len(unknown) > 0 {
		sort.Slice(unknown, func(i, j int) bool { return unknown[i] < unknown[j] })
		return fmt.Errorf("数据库已应用迁移版本 %v，但当前程序没有对应迁移文件；禁止用旧版本程序升级新库（只允许前滚）", unknown)
	}
	// 校验并回填文件校验和：已应用文件被修改是硬错误，不允许静默重写历史。
	for _, f := range files {
		row, ok := byVersion[f.Version]
		if !ok {
			continue
		}
		if row.Name != f.Name {
			return fmt.Errorf("迁移文件历史不一致：版本 %d 记录名 %q，当前文件 %q；禁止重命名已应用迁移", f.Version, row.Name, f.Name)
		}
		if row.Checksum != "" && row.Checksum != f.SHA256 {
			return fmt.Errorf("迁移文件 %s 在应用后被修改（记录校验和 %s，当前 %s）；禁止重写已应用迁移，请新建更大版本号迁移", f.Name, row.Checksum, f.SHA256)
		}
		if row.Checksum == "" {
			if _, err := conn.Exec(ctx, `update schema_migrations set checksum=$2 where version=$1 and (checksum is null or checksum='')`, f.Version, f.SHA256); err != nil {
				return fmt.Errorf("回填迁移 %s 校验和失败: %w", f.Name, err)
			}
		}
	}
	// 按版本升序应用待执行文件。
	for _, f := range files {
		if _, ok := byVersion[f.Version]; ok {
			continue
		}
		if err := applyMigrationFile(ctx, conn, f); err != nil {
			return err
		}
	}
	return nil
}

type appliedMigration struct {
	Version   int64
	Name      string
	Checksum  string
	AppliedAt time.Time
}

// ensureSchemaMigrations 创建迁移记录表，并幂等补 checksum 列（迁移器自有记账结构，
// 不属于产品迁移文件；P4 之前的库会在首次执行时自动补齐）。
func ensureSchemaMigrations(ctx context.Context, conn *pgxpool.Conn) error {
	if _, err := conn.Exec(ctx, `create table if not exists schema_migrations (
		version bigint primary key,
		name text not null,
		applied_at timestamptz not null default now()
	)`); err != nil {
		return fmt.Errorf("创建 schema_migrations 失败: %w", err)
	}
	if _, err := conn.Exec(ctx, `alter table schema_migrations add column if not exists checksum text`); err != nil {
		return fmt.Errorf("补 schema_migrations.checksum 列失败: %w", err)
	}
	return nil
}

func readAppliedMigrations(ctx context.Context, conn *pgxpool.Conn) ([]appliedMigration, error) {
	rows, err := conn.Query(ctx, `select version, name, coalesce(checksum,''), applied_at from schema_migrations order by version`)
	if err != nil {
		return nil, fmt.Errorf("读取迁移记录失败: %w", err)
	}
	defer rows.Close()
	var out []appliedMigration
	for rows.Next() {
		var row appliedMigration
		if err := rows.Scan(&row.Version, &row.Name, &row.Checksum, &row.AppliedAt); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func applyMigrationFile(ctx context.Context, conn *pgxpool.Conn, f migrationFile) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return fmt.Errorf("开启迁移 %s 事务失败: %w", f.Name, err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	// 迁移文件包含多个语句，必须使用简单查询协议。
	if _, err := tx.Exec(ctx, string(f.Body), pgx.QueryExecModeSimpleProtocol); err != nil {
		return fmt.Errorf("执行迁移 %s 失败（该文件事务已回滚，schema_migrations 未前进；修复后重试）: %w", f.Name, err)
	}
	if _, err := tx.Exec(ctx, `insert into schema_migrations(version, name, checksum) values($1,$2,$3)`, f.Version, f.Name, f.SHA256); err != nil {
		return fmt.Errorf("记录迁移 %s 失败（已回滚）: %w", f.Name, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("提交迁移 %s 失败（未记录，重试安全）: %w", f.Name, err)
	}
	return nil
}

// PlanMigrations 以只读事务返回迁移计划：已应用/待应用/文件校验和/预计语句数。
//
// 只读保证：开启 ReadOnly + RepeatableRead 事务，不建 schema_migrations、不写任何表；
// 对象存储与业务表也不会被访问。若另一个实例正在持有迁移锁，结果里会标记
// MigrationLockHeld=true，调用方不应据此判断迁移失败。
func PlanMigrations(ctx context.Context, store *Store) (*MigrationPlan, error) {
	if store == nil || store.Pool == nil {
		return nil, errors.New("查询迁移计划失败：数据库连接未初始化")
	}
	files, err := loadMigrationFiles()
	if err != nil {
		return nil, err
	}
	plan := &MigrationPlan{
		DryRun:      true,
		Timeout:     ResolveMigrationTimeout(0).String(),
		GeneratedAt: time.Now().UTC(),
		Head:        files[len(files)-1].Version,
	}
	tx, err := store.Pool.BeginTx(ctx, pgx.TxOptions{
		AccessMode: pgx.ReadOnly,
		IsoLevel:   pgx.RepeatableRead,
	})
	if err != nil {
		return nil, fmt.Errorf("开启只读计划事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if err := tx.QueryRow(ctx, `select now()`).Scan(&plan.DatabaseTime); err != nil {
		return nil, fmt.Errorf("读取数据库时间失败: %w", err)
	}
	var exists bool
	if err := tx.QueryRow(ctx, `select to_regclass('schema_migrations') is not null`).Scan(&exists); err != nil {
		return nil, fmt.Errorf("检查 schema_migrations 失败: %w", err)
	}
	plan.SchemaMigrationsExists = exists
	var hasChecksum bool
	if exists {
		if err := tx.QueryRow(ctx, `select exists(
			select 1 from information_schema.columns
			 where table_schema = current_schema() and table_name='schema_migrations' and column_name='checksum')`).Scan(&hasChecksum); err != nil {
			return nil, fmt.Errorf("检查 schema_migrations.checksum 失败: %w", err)
		}
	}
	if err := tx.QueryRow(ctx, `select exists(
		select 1 from pg_locks where locktype='advisory' and classid=0 and objid=$1 and objsubid=1 and granted)`, migrationLockKey).Scan(&plan.MigrationLockHeld); err != nil {
		return nil, fmt.Errorf("检查迁移锁失败: %w", err)
	}
	applied := map[int64]appliedMigration{}
	if exists {
		var rows pgx.Rows
		if hasChecksum {
			rows, err = tx.Query(ctx, `select version, name, coalesce(checksum,''), applied_at from schema_migrations order by version`)
		} else {
			rows, err = tx.Query(ctx, `select version, name, '', applied_at from schema_migrations order by version`)
		}
		if err != nil {
			return nil, fmt.Errorf("读取迁移记录失败: %w", err)
		}
		for rows.Next() {
			var row appliedMigration
			if err := rows.Scan(&row.Version, &row.Name, &row.Checksum, &row.AppliedAt); err != nil {
				rows.Close()
				return nil, err
			}
			applied[row.Version] = row
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()
	}
	for _, f := range files {
		entry := MigrationFile{
			Version: f.Version, Name: f.Name, SizeBytes: f.SizeBytes,
			SHA256: f.SHA256, Statements: f.Statements,
		}
		row, ok := applied[f.Version]
		if !ok {
			plan.Pending = append(plan.Pending, entry)
			continue
		}
		entry.Applied = true
		at := row.AppliedAt.UTC()
		entry.AppliedAt = &at
		entry.RecordedName = row.Name
		entry.RecordedChecksum = row.Checksum
		if row.Name != f.Name {
			plan.NameMismatches = append(plan.NameMismatches, f.Version)
		}
		switch {
		case row.Checksum == "":
			plan.UnrecordedChecksums = append(plan.UnrecordedChecksums, f.Version)
		case row.Checksum != f.SHA256:
			plan.ChecksumMismatches = append(plan.ChecksumMismatches, f.Version)
			match := false
			entry.ChecksumMatches = &match
		default:
			match := true
			entry.ChecksumMatches = &match
		}
		plan.Applied = append(plan.Applied, entry)
		plan.AppliedHead = f.Version
		if plan.LastAppliedAt == nil || row.AppliedAt.After(*plan.LastAppliedAt) {
			last := row.AppliedAt.UTC()
			plan.LastAppliedAt = &last
		}
	}
	for version := range applied {
		if _, ok := findMigrationFile(files, version); !ok {
			plan.UnknownApplied = append(plan.UnknownApplied, version)
		}
	}
	sort.Slice(plan.UnknownApplied, func(i, j int) bool { return plan.UnknownApplied[i] < plan.UnknownApplied[j] })
	plan.UpToDate = len(plan.Pending) == 0
	if len(plan.ChecksumMismatches) > 0 {
		plan.Warnings = append(plan.Warnings,
			fmt.Sprintf("已应用迁移文件被修改（版本 %v）：禁止重写历史，请新建更大版本号迁移", plan.ChecksumMismatches))
	}
	if len(plan.NameMismatches) > 0 {
		plan.Warnings = append(plan.Warnings,
			fmt.Sprintf("已应用迁移文件名与记录不一致（版本 %v）：历史迁移只能追加，不能重命名", plan.NameMismatches))
	}
	if len(plan.UnknownApplied) > 0 {
		plan.Warnings = append(plan.Warnings,
			fmt.Sprintf("数据库中存在当前程序没有的迁移版本 %v：可能是降级运行，禁止继续写库", plan.UnknownApplied))
	}
	if len(plan.UnrecordedChecksums) > 0 {
		plan.Warnings = append(plan.Warnings,
			fmt.Sprintf("版本 %v 应用时尚未记录校验和；下次执行迁移（含 yajid 启动）会自动回填", plan.UnrecordedChecksums))
	}
	if plan.MigrationLockHeld {
		plan.Warnings = append(plan.Warnings, "检测到迁移 advisory lock 被其他进程持有；计划可能不是最终状态")
	}
	return plan, nil
}

// ReadMigrationStatus 返回只读迁移状态（供 yaji-admin / healthz 使用）。
func ReadMigrationStatus(ctx context.Context, store *Store) (*MigrationStatus, error) {
	plan, err := PlanMigrations(ctx, store)
	if err != nil {
		return nil, err
	}
	status := &MigrationStatus{
		Timeout:                plan.Timeout,
		GeneratedAt:            plan.GeneratedAt,
		Head:                   plan.Head,
		AppliedHead:            plan.AppliedHead,
		Pending:                len(plan.Pending),
		UpToDate:               plan.UpToDate,
		SchemaMigrationsExists: plan.SchemaMigrationsExists,
		MigrationLockHeld:      plan.MigrationLockHeld,
		LastAppliedAt:          plan.LastAppliedAt,
		ChecksumMismatches:     plan.ChecksumMismatches,
		NameMismatches:         plan.NameMismatches,
		UnknownApplied:         plan.UnknownApplied,
		UnrecordedChecksums:    plan.UnrecordedChecksums,
	}
	return status, nil
}

// loadMigrationFiles 读取并按版本排序内嵌迁移文件；拒绝重复版本。
func loadMigrationFiles() ([]migrationFile, error) {
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		return nil, fmt.Errorf("读取内嵌迁移失败: %w", err)
	}
	seen := map[int64]string{}
	var files []migrationFile
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		name := entry.Name()
		version, err := migrationVersion(name)
		if err != nil {
			return nil, err
		}
		if prev, ok := seen[version]; ok {
			return nil, fmt.Errorf("迁移版本 %d 重复：%s 与 %s", version, prev, name)
		}
		seen[version] = name
		body, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			return nil, fmt.Errorf("读取迁移 %s 失败: %w", name, err)
		}
		sum := sha256.Sum256(body)
		files = append(files, migrationFile{
			Version: version, Name: name, SizeBytes: int64(len(body)),
			SHA256: hex.EncodeToString(sum[:]), Statements: CountSQLStatements(body), Body: body,
		})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Version < files[j].Version })
	if len(files) == 0 {
		return nil, errors.New("没有可用的内嵌迁移文件")
	}
	return files, nil
}

func findMigrationFile(files []migrationFile, version int64) (migrationFile, bool) {
	for _, f := range files {
		if f.Version == version {
			return f, true
		}
	}
	return migrationFile{}, false
}

func migrationVersion(name string) (int64, error) {
	i := strings.IndexByte(name, '_')
	if i <= 0 {
		return 0, fmt.Errorf("迁移文件名 %s 必须以数字前缀开头", name)
	}
	v, err := strconv.ParseInt(name[:i], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("迁移文件名 %s 版本号无效", name)
	}
	return v, nil
}

// CountSQLStatements 估算 SQL 文件中的语句数（用于迁移计划展示，不参与执行）。
// 处理行注释、块注释、单/双引号字符串与 $tag$ 美元引用（DO 块），避免把块内分号计入。
func CountSQLStatements(body []byte) int {
	count := 0
	hasContent := false
	i, n := 0, len(body)
	for i < n {
		switch {
		case body[i] == '-' && i+1 < n && body[i+1] == '-':
			for i < n && body[i] != '\n' {
				i++
			}
		case body[i] == '/' && i+1 < n && body[i+1] == '*':
			i += 2
			for i+1 < n && !(body[i] == '*' && body[i+1] == '/') {
				i++
			}
			if i+1 < n {
				i += 2
			} else {
				i = n
			}
		case body[i] == ' ' || body[i] == '\t' || body[i] == '\r' || body[i] == '\n':
			i++
		case body[i] == '\'':
			hasContent = true
			i++
			for i < n {
				if body[i] == '\'' {
					if i+1 < n && body[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
		case body[i] == '"':
			hasContent = true
			i++
			for i < n {
				if body[i] == '"' {
					i++
					break
				}
				i++
			}
		case body[i] == '$':
			if tag, ok := dollarQuoteTag(body[i:]); ok {
				hasContent = true
				i += len(tag)
				if idx := strings.Index(string(body[i:]), tag); idx >= 0 {
					i += idx + len(tag)
				} else {
					i = n
				}
			} else {
				hasContent = true
				i++
			}
		case body[i] == ';':
			if hasContent {
				count++
			}
			hasContent = false
			i++
		default:
			hasContent = true
			i++
		}
	}
	if hasContent {
		count++
	}
	return count
}

// dollarQuoteTag 识别 $tag$ 形式（tag 允许空串/字母/数字/下划线）。
func dollarQuoteTag(b []byte) (string, bool) {
	if len(b) < 2 || b[0] != '$' {
		return "", false
	}
	i := 1
	for i < len(b) && b[i] != '$' {
		c := b[i]
		if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return "", false
		}
		i++
	}
	if i >= len(b) {
		return "", false
	}
	return string(b[:i+1]), true
}
