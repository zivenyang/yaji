package packages

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"yaji/internal/db"
)

// A-05 墓碑/别名/作品占名的事务内判定，需要真实 PostgreSQL。
// 使用独立库：YAJI_TEST_DATABASE_URL=... go test ./internal/packages -run TestNameClaimTx -v
//
// 注意：isolated full integration 会并行跑多个包的集成测试，其他测试可能 TRUNCATE users。
// 本测试把建 owner、插墓碑/别名、全部断言放在**同一事务**内：外部 TRUNCATE 会阻塞在
// 事务锁上直到本测试回滚，避免 users 被清空后随后的 alias FK 插入失败（曾出现 SQLSTATE 23503）。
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
	tx, err := store.Pool.Begin(ctx)
	if err != nil {
		t.Fatalf("开启事务失败: %v", err)
	}
	// 回滚即自动清理本测试全部行；事务存活期间外部 TRUNCATE 会等待，不会产生 FK 竞态。
	defer func() { _ = tx.Rollback(ctx) }()

	now := time.Now().UTC()
	// 唯一后缀：同一测试库可能残留上次失败运行的 committed 行（旧版测试提交过），
	// 也避免 -count 重复使用 fixed id 触发主键冲突。
	suffix := fmt.Sprintf("%d", now.UnixNano())
	owner := "usr_a05_owner_" + suffix
	other := "usr_a05_other_" + suffix
	workID := "wk_a05_work_" + suffix
	for _, id := range []string{owner, other} {
		if _, err := tx.Exec(ctx, `insert into users(id,username,display_name,issuer,subject,role,status,created_at,updated_at)
			values($1,$2,$3,'https://test.invalid',gen_random_uuid(),'member','active',now(),now())`, id, id, id); err != nil {
			t.Fatalf("插入用户失败: %v", err)
		}
	}

	tombSlug := "tomb-name-" + suffix
	aliasSlug := "alias-name-" + suffix
	otherSlug := "other-owner-name-" + suffix
	workNameSlug := "work-name-" + suffix
	check := func(ownerID, slug string) *NameClaim {
		t.Helper()
		if err := LockNameClaimTx(ctx, tx, ownerID, slug); err != nil {
			t.Fatalf("LockNameClaimTx %s/%s: %v", ownerID, slug, err)
		}
		claim, err := CheckNameClaimTx(ctx, tx, ownerID, slug, now)
		if err != nil {
			t.Fatalf("check %s/%s: %v", ownerID, slug, err)
		}
		return claim
	}

	// 1) 完全空闲
	if c := check(owner, "free-name-"+suffix); c.Taken {
		t.Fatalf("空闲 slug 不应被占用：%+v", c)
	}

	// 2) 墓碑期
	if _, err := tx.Exec(ctx, `insert into work_slug_tombstones(owner_id,slug,work_id,created_at,expires_at)
		values($1,$2,null,now(),$3)`, owner, tombSlug, now.Add(TombstoneTTL)); err != nil {
		t.Fatalf("插入墓碑失败: %v", err)
	}
	c := check(owner, tombSlug)
	if !c.Taken || c.Kind != NameClaimTombstone || c.ReleasableAt == nil || len(c.Suggestions) == 0 {
		t.Fatalf("墓碑期判定错误：%+v", c)
	}
	if c.ReleasableAt.Sub(now) < 89*24*time.Hour || c.ReleasableAt.Sub(now) > 91*24*time.Hour {
		t.Fatalf("墓碑 TTL 应约 90 天：%v", c.ReleasableAt.Sub(now))
	}

	// 3) 墓碑到期释放（用同一 Go 时钟的过去时间，避免 DB now() 偏差造成假失败）
	expired := now.Add(-time.Minute)
	if _, err := tx.Exec(ctx, `update work_slug_tombstones set expires_at=$2 where owner_id=$1 and slug=$3`, owner, expired, tombSlug); err != nil {
		t.Fatalf("更新墓碑失败: %v", err)
	}
	if c := check(owner, tombSlug); c.Taken {
		t.Fatalf("到期墓碑应释放：%+v", c)
	}

	// 4) 跨 owner 不拦截
	if _, err := tx.Exec(ctx, `insert into work_slug_tombstones(owner_id,slug,work_id,created_at,expires_at)
		values($1,$2,null,now(),now()+interval '30 days')`, other, otherSlug); err != nil {
		t.Fatalf("插入他人墓碑失败: %v", err)
	}
	if c := check(owner, otherSlug); c.Taken {
		t.Fatalf("跨 owner 同名不应拦截：%+v", c)
	}

	// 5) 作品占用
	if _, err := tx.Exec(ctx, `insert into works(id,owner_id,title,kind,slug,visibility,created_at,updated_at)
		values($1,$2,'A05','doc',$3,'private',now(),now())`, workID, owner, workNameSlug); err != nil {
		t.Fatalf("插入作品失败: %v", err)
	}
	if c := check(owner, workNameSlug); !c.Taken || c.Kind != NameClaimWork {
		t.Fatalf("作品占用判定错误：%+v", c)
	}

	// 6) 别名占用（未过期），到期后释放
	if _, err := tx.Exec(ctx, `insert into work_slug_aliases(owner_id,old_slug,work_id,created_at,expires_at)
		values($1,$2,$3,now(),now()+interval '30 days')`, owner, aliasSlug, workID); err != nil {
		t.Fatalf("插入别名失败: %v", err)
	}
	if c := check(owner, aliasSlug); !c.Taken || c.Kind != NameClaimAlias || c.ReleasableAt == nil {
		t.Fatalf("别名占用判定错误：%+v", c)
	}
	if _, err := tx.Exec(ctx, `update work_slug_aliases set expires_at=$2 where owner_id=$1 and old_slug=$3`, owner, now.Add(-time.Minute), aliasSlug); err != nil {
		t.Fatalf("更新别名失败: %v", err)
	}
	if c := check(owner, aliasSlug); c.Taken {
		t.Fatalf("到期别名应释放：%+v", c)
	}

	// 不提交：defer Rollback 清理本测试全部行，保证 -count 重复运行/隔离全量不残留。
}
