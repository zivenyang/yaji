// Package preview 实现独立预览站：/pv/{ticket}/{path}。
// 票据只存哈希、10 分钟有效、绑定版本与查看者；每次请求重新校验
// 版本 published、作品当前可见性、账号状态与文件清单，撤回/转私立即 404。
package preview

import (
	"context"
	"net/http"
	"path"
	"strings"
	"time"

	"yaji/internal/auth"
	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/model"
	"yaji/internal/storage"
)

type Server struct {
	Cfg   *config.Config
	Store *db.Store
	Blob  storage.Store
	mux   *http.ServeMux
}

func New(cfg *config.Config, store *db.Store, blob storage.Store) *Server {
	s := &Server{Cfg: cfg, Store: store, Blob: blob, mux: http.NewServeMux()}
	s.mux.HandleFunc("GET /pv/{ticket}/{path...}", s.handlePreview)
	s.mux.HandleFunc("OPTIONS /pv/{ticket}/{path...}", s.handleOptions)
	s.mux.HandleFunc("GET /healthz", s.handleHealth)
	s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		s.notFound(w)
	})
	return s
}

func (s *Server) Handler() http.Handler { return s.mux }

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if !s.Cfg.PreviewEnabled {
		s.notFound(w)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "previewEnabled": true})
}

func (s *Server) notFound(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte("预览不可用"))
}

func (s *Server) handleOptions(w http.ResponseWriter, r *http.Request) {
	if !s.Cfg.PreviewEnabled {
		s.notFound(w)
		return
	}
	s.setHeaders(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setHeaders(w http.ResponseWriter) {
	pv := strings.TrimRight(s.Cfg.PreviewBaseURL, "/")
	frameAncestors := s.Cfg.PreviewFrameAncestors
	if len(frameAncestors) == 0 {
		frameAncestors = []string{strings.TrimRight(s.Cfg.PublicOrigin, "/")}
	}
	csp := "sandbox allow-scripts; default-src 'none'; " +
		"script-src " + pv + " 'unsafe-inline'; " +
		"style-src " + pv + " 'unsafe-inline'; " +
		"img-src " + pv + " data:; " +
		"font-src " + pv + "; " +
		"connect-src " + pv + "; " +
		"base-uri 'none'; form-action 'none'; object-src 'none'; " +
		"frame-ancestors " + strings.Join(frameAncestors, " ")
	h := w.Header()
	h.Set("Content-Security-Policy", csp)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
}

func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request) {
	if !s.Cfg.PreviewEnabled {
		s.notFound(w)
		return
	}
	s.setHeaders(w)
	ctx := r.Context()
	token := r.PathValue("ticket")
	if token == "" {
		s.notFound(w)
		return
	}
	ticket, err := db.One[model.Ticket](ctx, s.Store.Pool, `select * from preview_tickets where token_hash=$1`, auth.HashToken(token))
	if err != nil || ticket.RevokedAt != nil || time.Now().UTC().After(ticket.ExpiresAt) {
		s.notFound(w)
		return
	}
	version, err := s.loadVersion(ctx, ticket.VersionID)
	if err != nil || version.WorkID != ticket.WorkID || version.Status != "published" {
		s.notFound(w)
		return
	}
	work, err := db.One[model.Work](ctx, s.Store.Pool, `select * from works where id=$1`, ticket.WorkID)
	if err != nil {
		s.notFound(w)
		return
	}
	if work.Visibility != "public" {
		// 私有作品只允许所有者本人已绑定的票据。
		if ticket.UserID == nil || *ticket.UserID != work.OwnerID {
			s.notFound(w)
			return
		}
	}
	if ticket.UserID != nil {
		user, err := db.One[struct {
			ID     string `db:"id"`
			Status string `db:"status"`
		}](ctx, s.Store.Pool, `select id,status from users where id=$1`, *ticket.UserID)
		if err != nil || user.Status != "active" {
			s.notFound(w)
			return
		}
	}
	filePath := r.PathValue("path")
	if filePath == "" || strings.HasSuffix(filePath, "/") {
		if version.PreviewEntry == nil {
			s.notFound(w)
			return
		}
		filePath = *version.PreviewEntry
	}
	if path.Clean(filePath) != filePath || strings.HasPrefix(filePath, "/") || strings.Contains(filePath, "..") {
		s.notFound(w)
		return
	}
	var meta *model.FileMeta
	for i := range version.Files {
		if version.Files[i].Path == filePath {
			meta = &version.Files[i]
			break
		}
	}
	if meta == nil {
		s.notFound(w)
		return
	}
	data, err := s.Blob.Get(ctx, storage.FileKey(version.ID, meta.Path))
	if err != nil || len(data) != int(meta.Size) {
		s.notFound(w)
		return
	}
	ct := meta.ContentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Length", itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) loadVersion(ctx context.Context, id string) (*model.Version, error) {
	v, err := db.One[model.Version](ctx, s.Store.Pool, `select * from work_versions where id=$1`, id)
	if err != nil {
		return nil, err
	}
	v.Decode()
	return v, nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
