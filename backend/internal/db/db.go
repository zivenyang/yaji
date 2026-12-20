// Package db 提供 PostgreSQL 连接池、迁移与通用查询辅助。
// 业务 SQL 放在各领域包中，但统一使用本包的扫描/事务辅助，保证错误语义一致。
package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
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
	return s.WithTxContext(ctx, func(txCtx context.Context, _ pgx.Tx) error { return fn(txCtx) })
}

// WithTxContext lets existing pgx operations and Store-based business checks
// share a transaction. A nested call binds the context to the savepoint.
func (s *Store) WithTxContext(ctx context.Context, fn func(context.Context, pgx.Tx) error) error {
	return s.WithTx(ctx, func(tx pgx.Tx) error {
		return fn(context.WithValue(ctx, transactionKey{}, &boundTransaction{s, tx}), tx)
	})
}

// WithReadOnlySnapshot runs a read-only callback against one repeatable-read
// snapshot. Queries made through Store with the returned context share it.
func (s *Store) WithReadOnlySnapshot(ctx context.Context, fn func(context.Context) error) error {
	if bound, _ := ctx.Value(transactionKey{}).(*boundTransaction); bound != nil && bound.store == s {
		return fmt.Errorf("只读快照不能嵌套在现有事务中")
	}
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return fmt.Errorf("开启只读快照失败: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	txCtx := context.WithValue(ctx, transactionKey{}, &boundTransaction{s, tx})
	if err := fn(txCtx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("提交只读快照失败: %w", err)
	}
	return nil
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
