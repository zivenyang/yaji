package packages

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"yaji/internal/db"
	"yaji/internal/model"
)

// sqlRepository 是 Repository 的生产实现，所有 SQL 都只读。
type sqlRepository struct {
	q db.Queryer
}

// UserByUsername 按 username 大小写不敏感查找用户。
func (r *sqlRepository) UserByUsername(ctx context.Context, username string) (*model.User, error) {
	return db.One[model.User](ctx, r.q, `select * from users where lower(username) = lower($1)`, username)
}

// WorkByOwnerSlug 按 owner + slug 查找作品（slug 大小写不敏感）。
// 结果包含私有/下架作品，可见性由 handler 的 workstate 守卫判定。
func (r *sqlRepository) WorkByOwnerSlug(ctx context.Context, ownerID, slug string) (*model.Work, error) {
	return db.One[model.Work](ctx, r.q,
		`select * from works where owner_id = $1 and lower(slug) = lower($2)`, ownerID, slug)
}

// PublishedVersions 读取已发布版本（含预发布），按 SemVer 降序返回。
// 只选择摘要所需列，避免把 files/manifest 等大字段读进解析路径。
func (r *sqlRepository) PublishedVersions(ctx context.Context, workID string) ([]model.WorkVersion, error) {
	versions, err := db.All[model.WorkVersion](ctx, r.q, `
		select id, work_id, semver, notes, status, prerelease, digest,
		       license, license_source, copyright, legal_detection,
		       scan_state, scan_findings, scanned_at,
		       source_type, source_label, source_url, source_commit, source_private,
		       source_provider, source_ref, source_path, source_author, source_retrieved_at,
		       supersedes_version_id, license_confirmation, license_confirmation_required,
		       dist_sha256, dist_size, dist_format, created_at, published_at, withdrawn_at
		  from work_versions
		 where work_id = $1 and status = 'published'`, workID)
	if err != nil {
		return nil, err
	}
	SortPublishedVersions(versions)
	return versions, nil
}

// UnexpiredAliasByOwnerSlug 查找未过期的旧 slug 别名，并带出 canonical 包的 owner/slug。
func (r *sqlRepository) UnexpiredAliasByOwnerSlug(ctx context.Context, ownerID, slug string) (*Alias, error) {
	type aliasRow struct {
		OldSlug        string    `db:"old_slug"`
		WorkID         string    `db:"work_id"`
		CanonicalSlug  *string   `db:"canonical_slug"`
		CanonicalOwner string    `db:"canonical_owner"`
		ExpiresAt      time.Time `db:"expires_at"`
	}
	row, err := db.One[aliasRow](ctx, r.q, `
		select a.old_slug, a.work_id, a.expires_at,
		       w.slug as canonical_slug, coalesce(u.username, '') as canonical_owner
		  from work_slug_aliases a
		  join works w on w.id = a.work_id
		  join users u on u.id = w.owner_id
		 where a.owner_id = $1
		   and lower(a.old_slug) = lower($2)
		   and a.expires_at > now()`, ownerID, slug)
	if err != nil {
		return nil, err
	}
	if row.CanonicalSlug == nil || *row.CanonicalSlug == "" {
		return nil, db.ErrNotFound
	}
	return &Alias{
		OldSlug:        row.OldSlug,
		WorkID:         row.WorkID,
		CanonicalSlug:  *row.CanonicalSlug,
		CanonicalOwner: row.CanonicalOwner,
	}, nil
}

// SlugsByOwner 返回同 owner 下全部非空 slug（含私有/归档/下架作品），供重名检测。
func (r *sqlRepository) SlugsByOwner(ctx context.Context, ownerID string) ([]string, error) {
	type slugRow struct {
		Slug *string `db:"slug"`
	}
	rows, err := db.All[slugRow](ctx, r.q,
		`select slug from works where owner_id = $1 and slug is not null`, ownerID)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.Slug != nil && *row.Slug != "" {
			out = append(out, *row.Slug)
		}
	}
	return out, nil
}

// UnexpiredAliasSlugsByOwner 返回同 owner 下未过期别名旧名，供重名检测。
func (r *sqlRepository) UnexpiredAliasSlugsByOwner(ctx context.Context, ownerID string) ([]string, error) {
	type slugRow struct {
		OldSlug string `db:"old_slug"`
	}
	rows, err := db.All[slugRow](ctx, r.q,
		`select old_slug from work_slug_aliases where owner_id = $1 and expires_at > now()`, ownerID)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.OldSlug != "" {
			out = append(out, row.OldSlug)
		}
	}
	return out, nil
}

// TombstonesByOwner 返回 owner 下未过期的删除作品墓碑（0010 迁移后生效）。
// 0010 尚未部署时（表不存在）降级为空列表，避免 availability 因迁移顺序 500；
// 0010 部署后墓碑期内 slug 不可复用（P1-09，TTL = TombstoneTTL 90 天）。
func (r *sqlRepository) TombstonesByOwner(ctx context.Context, ownerID string) ([]Tombstone, error) {
	type tombstoneRow struct {
		Slug      string    `db:"slug"`
		ExpiresAt time.Time `db:"expires_at"`
	}
	rows, err := db.All[tombstoneRow](ctx, r.q,
		`select slug, expires_at from work_slug_tombstones where owner_id = $1 and expires_at > now()`, ownerID)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "42P01" {
			// undefined_table：0010 迁移尚未执行，墓碑语义暂不可用。
			return nil, nil
		}
		return nil, err
	}
	out := make([]Tombstone, 0, len(rows))
	for _, row := range rows {
		out = append(out, Tombstone{Slug: row.Slug, ExpiresAt: row.ExpiresAt})
	}
	return out, nil
}
