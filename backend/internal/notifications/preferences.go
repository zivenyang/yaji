package notifications

import (
	"context"

	"github.com/jackc/pgx/v5"

	"yaji/internal/db"
)

func Muted(ctx context.Context, q db.Queryer, user string) ([]string, error) {
	var kinds []string
	err := q.QueryRow(ctx, `select array(select type from community_mutes where user_id=$1 order by type)`, user).Scan(&kinds)
	return kinds, err
}

func SetMuted(ctx context.Context, store *db.Store, user string, kinds []string) error {
	return store.WithTx(ctx, func(tx pgx.Tx) error {
		// Serialize replacements even when the user does not have any mutes yet.
		if _, err := tx.Exec(ctx, `select id from users where id=$1 for no key update`, user); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `delete from community_mutes where user_id=$1`, user); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `insert into community_mutes(user_id,type) select $1,unnest($2::text[])`, user, kinds)
		return err
	})
}
