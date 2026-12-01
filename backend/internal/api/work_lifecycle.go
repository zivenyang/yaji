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
	"yaji/internal/registry"
	"yaji/internal/workstate"
)

// handleArchiveWork 归档作品：只读快照，仍在发现流展示但降权；不撤销已签发票据。
// 归档后仅解档/删除可写，其余内容写操作 409 work_archived（§3.4，与旧「隐藏」行为相反）。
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
	gerr := workstate.GuardWorkAction(workProjection(work), workstate.ActionArchiveWork, workstateViewer(actor))
	if gerr != nil {
		// 重复归档按幂等处理：返回当前 WorkCard（state=archived），不产生副作用。
		if gerr.Code == workstate.CodeWorkArchived && work.ArchivedAt != nil {
			s.writeWorkCard(w, r, actor, work)
			return
		}
		s.writeWorkstateError(w, r, gerr)
		return
	}
	now := time.Now().UTC()
	err = s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `update works set archived_at=$2, revision=revision+1, updated_at=$2 where id=$1`, work.ID, now); err != nil {
			return err
		}
		// manual 模式下等待审批的首次公开随归档取消；归档本身不撤销预览/下载票据。
		if _, err := tx.Exec(r.Context(), `update approvals set status='cancelled', decision_reason='作品已归档', decided_at=$2
			where target_type='work' and target_id=$1 and status='pending'`, work.ID, now); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		s.logger.Error("归档作品失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "归档作品失败"))
		return
	}
	work.ArchivedAt = &now
	work.Revision++
	work.UpdatedAt = now
	s.audit(r, "work.archive", "work", work.ID, "success", "", nil)
	setOperationResult(r, map[string]any{"workId": work.ID, "state": "archived"})
	s.writeWorkCard(w, r, actor, work)
}

// handleUnarchiveWork 解档；已归档作品写操作恢复。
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
	gerr := workstate.GuardWorkAction(workProjection(work), workstate.ActionUnarchiveWork, workstateViewer(actor))
	if gerr != nil {
		// 未归档时的解档按幂等处理（旧契约返回 200）。
		if gerr.Code == workstate.CodeInvalidState {
			s.writeWorkCard(w, r, actor, work)
			return
		}
		s.writeWorkstateError(w, r, gerr)
		return
	}
	now := time.Now().UTC()
	if _, err := s.Store.Exec(r.Context(), `update works set archived_at=null, revision=revision+1, updated_at=$2 where id=$1`, work.ID, now); err != nil {
		s.logger.Error("恢复作品失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "恢复作品失败"))
		return
	}
	work.ArchivedAt = nil
	work.Revision++
	work.UpdatedAt = now
	s.audit(r, "work.unarchive", "work", work.ID, "success", "", nil)
	setOperationResult(r, map[string]any{"workId": work.ID, "state": workState(work)})
	s.writeWorkCard(w, r, actor, work)
}

// handleDeleteWork 永久删除作品及版本；下架/归档后仍允许所有者删除（§3.4、§3.5.3）。
// 数据库级联清理收藏/点赞/反馈/票据，文件对象在事务提交后尽力删除。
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
	if !s.guardWorkWrite(w, r, actor, work, workstate.ActionDeleteWork) {
		return
	}
	var versions []model.WorkVersion
	released, missing := 0, 0
	err = s.Store.InTransaction(r.Context(), func(ctx context.Context) error {
		rows, err := db.All[model.WorkVersion](ctx, s.Store, `select * from work_versions where work_id=$1`, work.ID)
		if err != nil {
			return err
		}
		versions = rows
		versionIDs := make([]string, 0, len(rows))
		for _, v := range rows {
			versionIDs = append(versionIDs, v.ID)
		}
		// R-02/R-03：同一事务内先递减版本所有内容寻址对象引用（tarball/manifest/每个文件），
		// ref_count 归零后 GC 可回收；缺失记录只计数不阻断删除（历史数据容错）。
		blobs := registry.NewBlobs(s.Blob, s.Store)
		seen := map[string]bool{}
		for i := range rows {
			v := &rows[i]
			v.Decode()
			digests := make([]string, 0, len(v.Files)+2)
			if v.DistSHA256 != nil {
				digests = append(digests, *v.DistSHA256)
			}
			if v.ManifestSHA256 != nil {
				digests = append(digests, *v.ManifestSHA256)
			}
			for _, f := range v.Files {
				if f.SHA256 != "" {
					digests = append(digests, f.SHA256)
				}
			}
			for _, digest := range digests {
				if seen[digest] {
					continue
				}
				seen[digest] = true
				ok, rerr := blobs.Release(ctx, s.Store, digest)
				if rerr != nil {
					return rerr
				}
				if ok {
					released++
				} else {
					missing++
				}
			}
		}
		if _, err := s.Store.Exec(ctx, `update approvals set status='cancelled', decision_reason='作品已删除', decided_at=now()
			where status='pending' and (target_id=$1 or target_id = any($2))`, work.ID, versionIDs); err != nil {
			return err
		}
		_, err = s.Store.Exec(ctx, `delete from works where id=$1`, work.ID)
		return err
	})
	if err != nil {
		s.logger.Error("删除作品失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "删除作品失败"))
		return
	}
	for _, version := range versions {
		version.Decode()
		s.cleanupVersionObjects(context.Background(), version.Files, version.ID)
	}
	if missing > 0 {
		s.logger.Warn("删除作品时存在缺失/已归零的 blob 引用（已尽力释放，不阻断删除）",
			"workId", work.ID, "released", released, "missing", missing)
	}
	s.audit(r, "work.delete", "work", work.ID, "success", "", map[string]any{
		"releasedBlobRefs": released, "missingBlobRefs": missing,
	})
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"deleted": true, "operationId": httpx.OperationID(r.Context())})
}
