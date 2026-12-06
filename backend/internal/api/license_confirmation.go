package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/model"
	"yaji/internal/workstate"
)

type confirmLicenseRequest struct {
	Reason string `json:"reason"`
}

// handleConfirmLicense 记录作者对协议冲突/低置信度检测的确认。
// 确认只改变“是否可公开/如何展示”，不修改包内协议文件或 legalDetection 事实。
func (s *Server) handleConfirmLicense(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireScope(r, "yaji:publish")
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if work.OwnerID != actor.User.ID && !actor.IsAdmin() {
		httpx.WriteError(w, r, httpx.Err(http.StatusForbidden, "forbidden", "只有作品所有者可以确认协议"))
		return
	}
	version, err := s.getVersionInWork(r.Context(), work.ID, r.PathValue("versionId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if version.Status == workstate.VersionWithdrawn || version.Status == workstate.VersionQuarantined {
		httpx.WriteError(w, r, s.conflict("invalid_state", "撤回或隔离的版本不能记录协议确认"))
		return
	}
	var req confirmLicenseRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	req.Reason = strings.TrimSpace(req.Reason)
	if n := len([]rune(req.Reason)); n < 2 || n > 500 {
		httpx.WriteError(w, r, s.invalid("确认理由必须为 2–500 个字符"))
		return
	}
	if len(version.LicenseConfirmation) > 0 {
		vv, _ := s.buildVersionView(r.Context(), actor, work, version, false)
		httpx.WriteJSON(w, http.StatusOK, map[string]any{"version": vv, "idempotentReplay": true})
		return
	}
	needs, conflict, _ := legalStatusForVersion(version)
	if !needs && !version.LicenseConfirmationRequired {
		httpx.WriteError(w, r, httpx.Err(http.StatusBadRequest, "no_license_conflict", "该版本没有需要确认的协议冲突"))
		return
	}
	now := time.Now().UTC()
	payload, _ := json.Marshal(map[string]any{
		"status":    "confirmed",
		"reason":    req.Reason,
		"conflict":  conflict,
		"decidedBy": actor.User.ID,
		"decidedAt": now,
	})
	var updated *model.WorkVersion
	err = s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
		row, uerr := db.One[model.WorkVersion](r.Context(), tx,
			`update work_versions set license_confirmation=$2 where id=$1 returning *`, version.ID, payload)
		if uerr != nil {
			return uerr
		}
		row.Decode()
		updated = row
		return nil
	})
	if err != nil {
		if db.IsImmutableTrigger(err) {
			httpx.WriteError(w, r, httpx.Err(http.StatusConflict, "work_published_immutable", "协议确认已记录，不能覆盖"))
			return
		}
		s.logger.Error("记录协议确认失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "记录协议确认失败"))
		return
	}
	s.audit(r, "version.confirm_license", "version", version.ID, "success", req.Reason,
		map[string]any{"workId": work.ID, "conflict": conflict})
	vv, _ := s.buildVersionView(r.Context(), actor, work, updated, false)
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{
		"version": vv, "operationId": httpx.OperationID(r.Context()),
	})
}
