// Package db 提供 PostgreSQL 连接池、迁移与通用查询辅助。
// 业务 SQL 放在各领域包中，但统一使用本包的扫描/事务辅助，保证错误语义一致。
package db

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"yaji/migrations"
)

// ErrNotFound 是数据库行不存在的统一哨兵错误。
var ErrNotFound = errors.New("not found")

// Queryer 由 pgxpool.Pool 与 pgx.Tx 共同实现。
type Queryer interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Store 持有连接池。
type Store struct {
	Pool *pgxpool.Pool
}

// Open 连接数据库并验证可用性。带有限重试，便于本地 docker 启动顺序。
func Open(ctx context.Context, databaseURL string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("解析 YAJI_DATABASE_URL 失败: %w", err)
	}
	cfg.MaxConns = 12
	cfg.MinConns = 1
	cfg.MaxConnLifetime = time.Hour
	cfg.MaxConnIdleTime = 10 * time.Minute
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("连接 PostgreSQL 失败: %w", err)
	}
	var last error
	for i := 0; i < 15; i++ {
		pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		last = pool.Ping(pingCtx)
		cancel()
		if last == nil {
			return &Store{Pool: pool}, nil
		}
		select {
		case <-ctx.Done():
			pool.Close()
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
	pool.Close()
	return nil, fmt.Errorf("PostgreSQL 不可用: %w", last)
}

func (s *Store) Close() { s.Pool.Close() }

type transactionKey struct{}

type boundTransaction struct {
	store *Store
	tx    pgx.Tx
}

type transactionStarter interface {
	Queryer
	Begin(context.Context) (pgx.Tx, error)
}

func (s *Store) queryer(ctx context.Context) transactionStarter {
	if bound, _ := ctx.Value(transactionKey{}).(*boundTransaction); bound != nil && bound.store == s {
		return bound.tx
	}
	return s.Pool
}

func (s *Store) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	return s.queryer(ctx).Exec(ctx, sql, args...)
}

func (s *Store) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	return s.queryer(ctx).Query(ctx, sql, args...)
}

func (s *Store) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	return s.queryer(ctx).QueryRow(ctx, sql, args...)
}

// InTransaction binds all Store queries on the returned context to a single transaction.
func (s *Store) InTransaction(ctx context.Context, fn func(context.Context) error) error {
	return s.WithTx(ctx, func(tx pgx.Tx) error {
		return fn(context.WithValue(ctx, transactionKey{}, &boundTransaction{s, tx}))
	})
}

// WithTx 执行一个事务（有外层事务时使用 savepoint）；fn 返回错误则回滚。
func (s *Store) WithTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	tx, err := s.queryer(ctx).Begin(ctx)
	if err != nil {
		return fmt.Errorf("开启事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("提交事务失败: %w", err)
	}
	return nil
}

// One 查询单行并扫描到 T。使用 db tag 映射列名；未知列忽略，缺失字段置零。
func One[T any](ctx context.Context, q Queryer, sql string, args ...any) (*T, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	v, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByNameLax[T])
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// All 查询多行。
func All[T any](ctx context.Context, q Queryer, sql string, args ...any) ([]T, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items, err := pgx.CollectRows(rows, pgx.RowToStructByNameLax[T])
	if err != nil {
		return nil, err
	}
	return items, nil
}

// Exec 执行语句。
func Exec(ctx context.Context, q Queryer, sql string, args ...any) error {
	_, err := q.Exec(ctx, sql, args...)
	return err
}

// IsUniqueViolation 判断唯一约束冲突。
func IsUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// IsImmutableTrigger 判断版本不可变触发器拒绝。
func IsImmutableTrigger(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "P0001" && strings.Contains(pgErr.Message, "immutable")
}

// IsForeignKeyViolation 判断外键冲突。
func IsForeignKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

// Migrate 在咨询锁保护下执行内嵌迁移。每个文件一个版本号，按前缀排序。
func Migrate(ctx context.Context, store *Store) error {
	conn, err := store.Pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("获取迁移连接失败: %w", err)
	}
	defer conn.Release()
	// 固定 key 的会话级咨询锁，避免多实例同时迁移。
	if _, err := conn.Exec(ctx, `select pg_advisory_lock(77802131)`); err != nil {
		return fmt.Errorf("获取迁移锁失败: %w", err)
	}
	defer func() {
		_, _ = conn.Exec(context.Background(), `select pg_advisory_unlock(77802131)`)
	}()
	if _, err := conn.Exec(ctx, `create table if not exists schema_migrations (
		version bigint primary key,
		name text not null,
		applied_at timestamptz not null default now()
	)`); err != nil {
		return fmt.Errorf("创建 schema_migrations 失败: %w", err)
	}
	applied := map[int64]bool{}
	rows, err := conn.Query(ctx, `select version from schema_migrations`)
	if err != nil {
		return fmt.Errorf("读取迁移记录失败: %w", err)
	}
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			rows.Close()
			return err
		}
		applied[v] = true
	}
	rows.Close()
	if rows.Err() != nil {
		return rows.Err()
	}
	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		return fmt.Errorf("读取内嵌迁移失败: %w", err)
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	for _, name := range files {
		version, err := migrationVersion(name)
		if err != nil {
			return err
		}
		if applied[version] {
			continue
		}
		body, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			return fmt.Errorf("读取迁移 %s 失败: %w", name, err)
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			return err
		}
		// 迁移文件包含多个语句，必须使用简单查询协议。
		if _, err := tx.Exec(ctx, string(body), pgx.QueryExecModeSimpleProtocol); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("执行迁移 %s 失败: %w", name, err)
		}
		if _, err := tx.Exec(ctx, `insert into schema_migrations(version, name) values($1,$2)`, version, name); err != nil {
			_ = tx.Rollback(ctx)
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("提交迁移 %s 失败: %w", name, err)
		}
	}
	return nil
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
