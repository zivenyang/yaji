package packages

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/db"
	"yaji/internal/packageid"
)

// NameClaimKind 是 slug 被占用的来源（A-05）。
type NameClaimKind string

const (
	NameClaimNone      NameClaimKind = ""
	NameClaimWork      NameClaimKind = "work"
	NameClaimAlias     NameClaimKind = "alias"
	NameClaimTombstone NameClaimKind = "tombstone"
)

// NameClaim 是创建/改名/Fork 事务内对 slug 的占用判定结果。
//
// Taken=false 表示当前 owner 下该 slug 可用；Taken=true 时 Kind 说明来源：
//   - work：同 owner 现有作品；
//   - alias：未过期的旧包名别名（90 天）；
//   - tombstone：已删除作品墓碑期（90 天）。
//
// ReleasableAt 仅 alias/tombstone 有值；到期后可复用。Suggestions 为可用候选。
type NameClaim struct {
	Slug         string
	Taken        bool
	Kind         NameClaimKind
	Reason       string
	ReleasableAt *time.Time
	Suggestions  []string
}

// nameClaimLockKey 为 (ownerID, lower(slug)) 生成稳定的 64 位 advisory lock key。
// 同一 owner+slug 的并发创建/改名/Fork 在事务内串行；不同 owner 互不影响。
func nameClaimLockKey(ownerID, slug string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(strings.ToLower(strings.TrimSpace(ownerID))))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(strings.ToLower(strings.TrimSpace(slug))))
	return int64(h.Sum64())
}

// LockNameClaimTx 在调用方事务内获取 (ownerID, slug) 的事务级 advisory lock。
// 必须在创建/改名/Fork 的同一事务内、写 works 之前调用；事务提交/回滚自动释放。
func LockNameClaimTx(ctx context.Context, q db.Queryer, ownerID, slug string) error {
	if strings.TrimSpace(ownerID) == "" || strings.TrimSpace(slug) == "" {
		return fmt.Errorf("packages: LockNameClaimTx 需要 ownerID 与 slug")
	}
	_, err := q.Exec(ctx, `select pg_advisory_xact_lock($1)`, nameClaimLockKey(ownerID, slug))
	if err != nil {
		return fmt.Errorf("packages: 获取包名事务锁失败: %w", err)
	}
	return nil
}

// CheckNameClaimTx 在调用方事务内检查 slug 是否被同 owner 的作品/未过期别名/
// 未过期墓碑占用。调用前应先 LockNameClaimTx（锁内检查，避免并发竞态）。
// 跨 owner 的同名 slug 不拦截（npm 作用域语义）。
func CheckNameClaimTx(ctx context.Context, q db.Queryer, ownerID, slug string, now time.Time) (*NameClaim, error) {
	canonical, err := packageid.NormalizeSlug(slug)
	if err != nil {
		return nil, err
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	claim := &NameClaim{Slug: canonical}
	var workID string
	err = q.QueryRow(ctx,
		`select id from works where owner_id=$1 and lower(slug)=lower($2) limit 1`,
		ownerID, canonical).Scan(&workID)
	if err == nil {
		claim.Taken = true
		claim.Kind = NameClaimWork
		claim.Reason = "同 owner 下已有作品使用该 slug"
		claim.Suggestions = claimSuggestions(canonical)
		return claim, nil
	}
	if !isNoRows(err) {
		return nil, fmt.Errorf("packages: 查询作品 slug 失败: %w", err)
	}
	var expires time.Time
	err = q.QueryRow(ctx,
		`select expires_at from work_slug_aliases
		 where owner_id=$1 and lower(old_slug)=lower($2) and expires_at > $3 limit 1`,
		ownerID, canonical, now).Scan(&expires)
	if err == nil {
		claim.Taken = true
		claim.Kind = NameClaimAlias
		claim.Reason = "slug 是 90 天内旧包名别名占用（到期前不可复用）"
		claim.ReleasableAt = &expires
		claim.Suggestions = claimSuggestions(canonical)
		return claim, nil
	}
	if !isNoRows(err) {
		return nil, fmt.Errorf("packages: 查询别名失败: %w", err)
	}
	err = q.QueryRow(ctx,
		`select expires_at from work_slug_tombstones
		 where owner_id=$1 and lower(slug)=lower($2) and expires_at > $3 limit 1`,
		ownerID, canonical, now).Scan(&expires)
	if err == nil {
		claim.Taken = true
		claim.Kind = NameClaimTombstone
		claim.Reason = "slug 处于已删除作品墓碑期（90 天），到期前不可复用"
		claim.ReleasableAt = &expires
		claim.Suggestions = claimSuggestions(canonical)
		return claim, nil
	}
	if !isNoRows(err) {
		return nil, fmt.Errorf("packages: 查询墓碑失败: %w", err)
	}
	return claim, nil
}

func claimSuggestions(slug string) []string {
	avail, err := packageid.CheckAvailability(slug, packageid.DedupOptions{Taken: []string{slug}})
	if err != nil || len(avail.Suggestions) == 0 {
		return []string{slug + "-2"}
	}
	return avail.Suggestions
}

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }
