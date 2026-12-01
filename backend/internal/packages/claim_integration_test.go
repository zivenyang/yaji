package packages

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/db"
)

// A-05 墓碑/别名/作品占名的事务内判定，需要真实 PostgreSQL。
// 使用独立库：YAJI_TEST_DATABASE_URL=... go test ./internal/packages -run TestNameClaimTx -v
func TestNameClaimTx(t *testing.T) {
	dbURL := os.Getenv("YAJI_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("需要 YAJI_TEST_DATABASE_URL 独立测试库")
	}
	ctx := context.Background()
	store, err := db.Open(ctx, dbURL)
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	if err := db.Migrate(ctx, store); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	now := time.Now().UTC()
	owner := "usr_a05_owner"
	other := "usr_a05_other"
	for _, id := range []string{owner, other} {
		_, _ = store.Exec(ctx, `delete from users where id=$1`, id)
		_, err := store.Exec(ctx, `insert into users(id,username,display_name,password_hash,role,status,created_at,updated_at)
			values($1,$2,$3,'x','member','active',now(),now())`, id, id, id)
		if err != nil {
			t.Fatalf("插入用户失败: %v", err)
		}
	}
	defer store.Exec(ctx, `delete from users where id in ($1,$2)`, owner, other)

	check := func(ownerID, slug string) *NameClaim {
		t.Helper()
		var claim *NameClaim
		err := store.WithTx(ctx, func(tx pgx.Tx) error {
			if err := LockNameClaimTx(ctx, tx, ownerID, slug); err != nil {
				return err
			}
			var cerr error
			claim, cerr = CheckNameClaimTx(ctx, tx, ownerID, slug, now)
			return cerr
		})
		if err != nil {
			t.Fatalf("check %s/%s: %v", ownerID, slug, err)
		}
		return claim
	}

	// 1) 完全空闲
	if c := check(owner, "free-name"); c.Taken {
		t.Fatalf("空闲 slug 不应被占用：%+v", c)
	}

	// 2) 墓碑期
	if _, err := store.Exec(ctx, `insert into work_slug_tombstones(owner_id,slug,work_id,created_at,expires_at)
		values($1,'tomb-name',null,now(),$2)`, owner, now.Add(TombstoneTTL)); err != nil {
		t.Fatalf("插入墓碑失败: %v", err)
	}
	c := check(owner, "tomb-name")
	if !c.Taken || c.Kind != NameClaimTombstone || c.ReleasableAt == nil || len(c.Suggestions) == 0 {
		t.Fatalf("墓碑期判定错误：%+v", c)
	}
	if c.ReleasableAt.Sub(now) < 89*24*time.Hour || c.ReleasableAt.Sub(now) > 91*24*time.Hour {
		t.Fatalf("墓碑 TTL 应约 90 天：%v", c.ReleasableAt.Sub(now))
	}

	// 3) 墓碑到期释放
	// 注意：必须用 Go 侧同一时钟的过去时间，不能用 DB now()-1s 再与 Go now 比较——
	// 容器/宿主时钟偏差或测试 setup 耗时会让“1 秒前”仍晚于 Go now，造成假失败。
	expired := now.Add(-time.Minute)
	if _, err := store.Exec(ctx, `update work_slug_tombstones set expires_at=$2 where owner_id=$1 and slug='tomb-name'`, owner, expired); err != nil {
		t.Fatalf("更新墓碑失败: %v", err)
	}
	if c := check(owner, "tomb-name"); c.Taken {
		t.Fatalf("到期墓碑应释放：%+v", c)
	}

	// 4) 跨 owner 不拦截
	if _, err := store.Exec(ctx, `insert into work_slug_tombstones(owner_id,slug,work_id,created_at,expires_at)
		values($1,'other-owner-name',null,now(),now()+interval '30 days')`, other); err != nil {
		t.Fatalf("插入他人墓碑失败: %v", err)
	}
	if c := check(owner, "other-owner-name"); c.Taken {
		t.Fatalf("跨 owner 同名不应拦截：%+v", c)
	}

	// 5) 作品占用
	if _, err := store.Exec(ctx, `insert into works(id,owner_id,title,kind,slug,visibility,created_at,updated_at)
		values('wk_a05_work',$1,'A05','doc','work-name','private',now(),now())`, owner); err != nil {
		t.Fatalf("插入作品失败: %v", err)
	}
	if c := check(owner, "work-name"); !c.Taken || c.Kind != NameClaimWork {
		t.Fatalf("作品占用判定错误：%+v", c)
	}

	// 6) 别名占用（未过期），到期后释放
	if _, err := store.Exec(ctx, `insert into work_slug_aliases(owner_id,old_slug,work_id,created_at,expires_at)
		values($1,'alias-name','wk_a05_work',now(),now()+interval '30 days')`, owner); err != nil {
		t.Fatalf("插入别名失败: %v", err)
	}
	if c := check(owner, "alias-name"); !c.Taken || c.Kind != NameClaimAlias || c.ReleasableAt == nil {
		t.Fatalf("别名占用判定错误：%+v", c)
	}
	if _, err := store.Exec(ctx, `update work_slug_aliases set expires_at=$2 where owner_id=$1 and old_slug='alias-name'`, owner, now.Add(-time.Minute)); err != nil {
		t.Fatalf("更新别名失败: %v", err)
	}
	if c := check(owner, "alias-name"); c.Taken {
		t.Fatalf("到期别名应释放：%+v", c)
	}
}
