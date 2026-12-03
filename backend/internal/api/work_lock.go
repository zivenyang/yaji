package api

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// lockWorkTx 按作品串行化跨表变更（作品/版本/审批/通知），统一锁序，避免
// “审批→作品”与“作品→审批”并发时触发 PostgreSQL 死锁。key 只作为 advisory
// lock 名称，不改变任何业务数据；不同作品可并行。
func lockWorkTx(ctx context.Context, tx pgx.Tx, workID string) error {
	_, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtext($1))`, "yaji.work:"+workID)
	return err
}

// isSerializationFailure 识别可安全重试的 PostgreSQL 死锁/序列化失败。
func isSerializationFailure(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	return pgErr.Code == "40P01" || pgErr.Code == "40001"
}
