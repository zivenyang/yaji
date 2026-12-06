package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/model"
	"yaji/internal/workstate"
)

var coverTemplates = map[string]bool{
	"atlas": true, "city": true, "connector": true, "letters": true, "mapkit": true,
	"notes": true, "ridge": true, "spectrum": true, "tide": true,
}

func validCoverKey(key string) bool {
	return key == "title" || coverTemplates[key]
}

// coverURLFor 返回上传封面的只读地址；模板/标题封面由 Web 渲染，不返回 URL。
func coverURLFor(w *model.Work) string {
	if strings.HasPrefix(w.Cover, "upload:") {
		return "/api/works/" + w.ID + "/cover"
	}
	return ""
}

// handleUploadCover 接收作者上传的封面图片。图片只作为作品展示资产，不进入版本包。
// 限制 5 MiB、JPEG/PNG/GIF、单边 128–4096；不执行图片解码以外的处理。
func (s *Server) handleUploadCover(w http.ResponseWriter, r *http.Request) {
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
	if !s.guardWorkWrite(w, r, actor, work, workstate.ActionEditWork) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 5<<20)
	if err := r.ParseMultipartForm(5 << 20); err != nil {
		httpx.WriteError(w, r, s.invalid("封面请求格式不正确或超过 5 MiB"))
		return
	}
	file, _, ferr := r.FormFile("image")
	if ferr != nil {
		httpx.WriteError(w, r, s.invalid("必须提供 image 文件"))
		return
	}
	defer file.Close()
	data, rerr := io.ReadAll(io.LimitReader(file, 5<<20+1))
	if rerr != nil || len(data) == 0 {
		httpx.WriteError(w, r, s.invalid("读取封面失败"))
		return
	}
	if len(data) > 5<<20 {
		httpx.WriteError(w, r, httpx.Err(http.StatusRequestEntityTooLarge, "invalid", "封面不能超过 5 MiB"))
		return
	}
	cfg, format, derr := image.DecodeConfig(bytes.NewReader(data))
	if derr != nil {
		httpx.WriteError(w, r, s.invalid("封面必须是 JPEG/PNG/GIF 图片"))
		return
	}
	if format != "jpeg" && format != "png" && format != "gif" {
		httpx.WriteError(w, r, s.invalid("封面只支持 JPEG/PNG/GIF"))
		return
	}
	if cfg.Width < 128 || cfg.Height < 80 || cfg.Width > 4096 || cfg.Height > 4096 {
		httpx.WriteError(w, r, s.invalid("封面尺寸必须在 128×80 至 4096×4096 之间"))
		return
	}
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	if err := s.Blob.Put(r.Context(), "covers/"+sha, data, http.DetectContentType(data)); err != nil {
		s.logger.Error("写入封面失败", "error", err)
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "保存封面失败"))
		return
	}
	var updated *model.Work
	err = s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
		row, uerr := db.One[model.Work](r.Context(), tx, `update works
			set cover=$2, revision=revision+1, updated_at=now()
			where id=$1 returning *`, work.ID, "upload:"+sha)
		updated = row
		return uerr
	})
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "保存封面失败"))
		return
	}
	s.audit(r, "work.cover.upload", "work", work.ID, "success", "", map[string]any{"bytes": len(data), "format": format})
	s.writeWorkCard(w, r, actor, updated)
}

// handleGetCover 返回上传封面；模板/标题封面不经过该路由。
func (s *Server) handleGetCover(w http.ResponseWriter, r *http.Request) {
	work, err := s.getWork(r.Context(), r.PathValue("workId"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !s.requireReadableWork(w, r, s.actor(r), work) {
		return
	}
	if !strings.HasPrefix(work.Cover, "upload:") {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "not_found", "该作品没有上传封面"))
		return
	}
	sha := strings.TrimPrefix(work.Cover, "upload:")
	data, gerr := s.Blob.Get(r.Context(), "covers/"+sha)
	if gerr != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusNotFound, "not_found", "封面不存在"))
		return
	}
	w.Header().Set("Content-Type", http.DetectContentType(data))
	httpx.SetCache(w, "public, max-age=300", "")
	_, _ = w.Write(data)
}

// handleSetCover 设置内置模板或标题生成封面。上传图片走 handleUploadCover。
func (s *Server) handleSetCover(w http.ResponseWriter, r *http.Request) {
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
	if !s.guardWorkWrite(w, r, actor, work, workstate.ActionEditWork) {
		return
	}
	var req struct {
		Cover string `json:"cover"`
	}
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if !validCoverKey(req.Cover) {
		httpx.WriteError(w, r, s.invalid("cover 必须是内置模板或 title"))
		return
	}
	var updated *model.Work
	err = s.Store.WithTx(r.Context(), func(tx pgx.Tx) error {
		row, uerr := db.One[model.Work](r.Context(), tx, `update works
			set cover=$2, revision=revision+1, updated_at=now()
			where id=$1 returning *`, work.ID, req.Cover)
		updated = row
		return uerr
	})
	if err != nil {
		httpx.WriteError(w, r, httpx.Err(http.StatusInternalServerError, "internal", "更新封面失败"))
		return
	}
	s.audit(r, "work.cover.set", "work", work.ID, "success", "", map[string]any{"cover": req.Cover})
	s.writeWorkCard(w, r, actor, updated)
}
