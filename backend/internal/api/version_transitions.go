package api

import (
	"context"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/model"
	"yaji/internal/notifications"
	"yaji/internal/workstate"
)

// publishVersionTx 是发布 ready→published 的唯一事务实现；调用方负责权限、
// 归档/下架/法务/扫描守卫。返回重算后的 default/latest 指针。
func (s *Server) publishVersionTx(ctx context.Context, work *model.Work, version *model.WorkVersion) (defaultID, latestID *string, err error) {
	now := time.Now().UTC()
	err = s.Store.WithTx(ctx, func(tx pgx.Tx) error {
		if lerr := lockWorkTx(ctx, tx, work.ID); lerr != nil {
			return lerr
		}
		if merr := s.regeneratePublishManifest(ctx, tx, work, version); merr != nil {
			return merr
		}
		manifestSHA := any(nil)
		if version.ManifestSHA256 != nil {
			manifestSHA = *version.ManifestSHA256
		}
		tag, uerr := tx.Exec(ctx, `update work_versions
			set status='published', published_at=coalesce(published_at,$2), withdrawn_at=null,
			    manifest_sha256=$3
			where id=$1 and status='ready'`, version.ID, now, manifestSHA)
		if uerr != nil {
			return uerr
		}
		if tag.RowsAffected() != 1 {
			return httpx.Err(http.StatusConflict, "invalid_state", "版本状态已变化，请刷新后重试")
		}
		if _, uerr = tx.Exec(ctx, `update works set
			published_at = coalesce(published_at, $2),
			slug_locked_at = coalesce(slug_locked_at, $2),
			revision = revision + 1,
			updated_at = $2
			where id=$1`, work.ID, now); uerr != nil {
			return uerr
		}
		defaultID, latestID, uerr = recomputeVersionPointers(ctx, tx, work.ID)
		if uerr != nil {
			return uerr
		}
		return notifications.Announce(ctx, tx, work.ID, version.ID)
	})
	if err != nil {
		return nil, nil, err
	}
	version.Status = workstate.VersionPublished
	if version.PublishedAt == nil {
		version.PublishedAt = &now
	}
	version.WithdrawnAt = nil
	return defaultID, latestID, nil
}

// withdrawVersionTx 是 published→withdrawn 的唯一事务实现；同时撤销该版本的票据并
// 重算指针。调用方负责权限/状态守卫。
func (s *Server) withdrawVersionTx(ctx context.Context, work *model.Work, version *model.WorkVersion) (defaultID, latestID *string, err error) {
	now := time.Now().UTC()
	err = s.Store.WithTx(ctx, func(tx pgx.Tx) error {
		if lerr := lockWorkTx(ctx, tx, work.ID); lerr != nil {
			return lerr
		}
		tag, uerr := tx.Exec(ctx, `update work_versions
			set status='withdrawn', withdrawn_at=coalesce(withdrawn_at,$2)
			where id=$1 and status in ('published','withdrawn')`, version.ID, now)
		if uerr != nil {
			return uerr
		}
		if tag.RowsAffected() != 1 {
			return httpx.Err(http.StatusConflict, "invalid_state", "版本状态已变化，请刷新后重试")
		}
		if rerr := revokeVersionTickets(ctx, tx, version.ID); rerr != nil {
			return rerr
		}
		defaultID, latestID, uerr = recomputeVersionPointers(ctx, tx, work.ID)
		return uerr
	})
	if err != nil {
		return nil, nil, err
	}
	version.Status = workstate.VersionWithdrawn
	if version.WithdrawnAt == nil {
		version.WithdrawnAt = &now
	}
	return defaultID, latestID, nil
}

// Both direct publication and approval hold the work lock before entering here.
func makeWorkPublicTx(ctx context.Context, tx pgx.Tx, workID, explicitIssues string) (*model.Work, error) {
	updated, err := db.One[model.Work](ctx, tx, `update works set visibility='public', ever_public=true,
        issues_visibility = case when ever_public then issues_visibility
            when $2 <> '' then $2 else 'public' end,
        revision=revision+1, updated_at=now() where id=$1 returning *`, workID, explicitIssues)
	if err != nil {
		return nil, err
	}
	return updated, notifications.Announce(ctx, tx, workID, "")
}
