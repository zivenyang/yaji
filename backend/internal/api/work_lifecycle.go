package api

import (
	"context"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/model"
)

// handleArchiveWork 软归档作品：保留版本、点赞、收藏和审计，仅从公开/社交读路径隐藏。
func (s *Server) handleArchiveWork(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireScope(r, auth.ScopePublish)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if err := s.requireWorkOwner(r, actor, work); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if work.ArchivedAt != nil {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"archived": true, "archivedAt": work.ArchivedAt, "operationId": httpx.OperationID(r.Context())})
		return
	}
	now := time.Now().UTC()
	err = s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `update works set archived_at=$2, updated_at=$2 where id=$1`, work.ID, now); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `update approvals set status='cancelled', decision_reason='作品已归档', decided_at=$2
			where target_type='work' and target_id=$1 and status='pending'`, work.ID, now); err != nil {
			return err
		}
		return revokeWorkTickets(r.Context(), tx, work.ID)
	})
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "归档作品失败"))
		return
	}
	s.audit(r, "work.archive", "work", work.ID, "success", "", nil)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"archived": true, "archivedAt": now, "operationId": httpx.OperationID(r.Context())})
}

func (s *Server) handleUnarchiveWork(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireScope(r, auth.ScopePublish)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if err := s.requireWorkOwner(r, actor, work); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if _, err := s.Store.Exec(r.Context(), `update works set archived_at=null, updated_at=now() where id=$1`, work.ID); err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "恢复作品失败"))
		return
	}
	s.audit(r, "work.unarchive", "work", work.ID, "success", "", nil)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"archived": false, "operationId": httpx.OperationID(r.Context())})
}

// handleDeleteWork 永久删除作品及版本；数据库级联清理收藏/点赞/反馈/票据，
// 文件对象在事务提交后尽力删除，避免孤儿对象长期占用存储。
func (s *Server) handleDeleteWork(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireScope(r, auth.ScopePublish)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if err := s.requireWorkOwner(r, actor, work); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	var versions []model.Version
	err = s.Store.InTransaction(r.Context(), func(ctx context.Context) error {
		rows, err := db.All[model.Version](ctx, s.Store, `select * from work_versions where work_id=$1`, work.ID)
		if err != nil {
			return err
		}
		versions = rows
		versionIDs := make([]string, 0, len(rows))
		for _, v := range rows {
			versionIDs = append(versionIDs, v.ID)
		}
		if _, err := s.Store.Exec(ctx, `update approvals set status='cancelled', decision_reason='作品已删除', decided_at=now()
			where status='pending' and (target_id=$1 or target_id = any($2))`, work.ID, versionIDs); err != nil {
			return err
		}
		_, err = s.Store.Exec(ctx, `delete from works where id=$1`, work.ID)
		return err
	})
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "删除作品失败"))
		return
	}
	for _, version := range versions {
		version.Decode()
		s.cleanupVersionObjects(context.Background(), version.Files, version.ID)
	}
	s.audit(r, "work.delete", "work", work.ID, "success", "", nil)
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"deleted": true, "operationId": httpx.OperationID(r.Context())})
}
