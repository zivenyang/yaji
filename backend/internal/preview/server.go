// Package preview 实现独立预览站：/pv/{ticket}/{path}；入口目录作为站点根，
// 支持目录索引、无扩展名与 SPA history 回退，但只读取版本文件清单。
// 票据只存哈希、10 分钟有效、绑定版本与查看者；每次请求重新校验
// 版本 published、作品当前可见性、账号状态与文件清单，撤回/转私立即 404。
package preview

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"yaji/internal/analytics"
	"yaji/internal/auth"
	"yaji/internal/config"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/model"
	"yaji/internal/policy"
	"yaji/internal/previewplan"
	"yaji/internal/registry"
	"yaji/internal/storage"

	"github.com/jackc/pgx/v5"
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

func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Cfg.PreviewMode() == "host" && s.handleHostPreview(w, r) {
			return
		}
		s.mux.ServeHTTP(w, r)
	})
}

func previewHostToken(host, wildcard string) (string, bool) {
	wildcard = strings.ToLower(strings.Trim(wildcard, "."))
	if wildcard == "" {
		return "", false
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = strings.TrimSuffix(h, ".")
	}
	suffix := "." + wildcard
	if !strings.HasSuffix(host, suffix) {
		return "", false
	}
	token := strings.TrimSuffix(host, suffix)
	if token == "" || strings.Contains(token, ".") {
		return "", false
	}
	return token, true
}

// handleHostPreview maps <ticket>.<wildcard-host>/<path> to the same runtime
// used by path mode. The Host header is authoritative only for ticket lookup;
// every request still revalidates the ticket/version policy.
func (s *Server) handleHostPreview(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path == "/healthz" {
		return false
	}
	token, ok := previewHostToken(r.Host, s.Cfg.PreviewWildcardHost)
	if !ok {
		return false
	}
	s.servePreview(w, r, token, strings.TrimPrefix(r.URL.Path, "/"))
	return true
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if !s.Cfg.PreviewEnabled {
		s.notFound(w)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "previewEnabled": true})
}

func (s *Server) notFound(w http.ResponseWriter) {
	s.failPreview(w, http.StatusNotFound)
}

// failPreview 输出统一的预览失败响应；下架公开面可按实例配置返回 410。
func (s *Server) failPreview(w http.ResponseWriter, status int) {
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte("预览不可用"))
}

func (s *Server) handleOptions(w http.ResponseWriter, r *http.Request) {
	if !s.Cfg.PreviewEnabled {
		s.notFound(w)
		return
	}
	s.setHeaders(w)
	httpx.SetCache(w, string(policy.CachePrivateNoStore), policy.VaryIdentity)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setHeaders(w http.ResponseWriter) {
	frameAncestors := s.Cfg.PreviewFrameAncestors
	if len(frameAncestors) == 0 {
		frameAncestors = []string{strings.TrimRight(s.Cfg.PublicOrigin, "/")}
	}
	var csp string
	if s.Cfg.PreviewMode() == "host" {
		csp = "sandbox allow-scripts allow-same-origin; default-src 'none'; " +
			"script-src 'self' 'unsafe-inline'; " +
			"style-src 'self' 'unsafe-inline'; " +
			"img-src 'self' data: blob:; " +
			"font-src 'self'; " +
			"connect-src 'self'; " +
			"media-src 'self' blob:; " +
			"worker-src 'self' blob:; " +
			"base-uri 'self'; form-action 'none'; object-src 'none'; " +
			"frame-ancestors " + strings.Join(frameAncestors, " ")
	} else {
		pv := strings.TrimRight(s.Cfg.PreviewBaseURL, "/")
		csp = "sandbox allow-scripts; default-src 'none'; " +
			"script-src " + pv + " 'unsafe-inline'; " +
			"style-src " + pv + " 'unsafe-inline'; " +
			"img-src " + pv + " data:; " +
			"font-src " + pv + "; " +
			"connect-src " + pv + "; " +
			"base-uri 'self'; form-action 'none'; object-src 'none'; " +
			"frame-ancestors " + strings.Join(frameAncestors, " ")
	}
	h := w.Header()
	h.Set("Content-Security-Policy", csp)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	h.Set("Access-Control-Allow-Origin", "*")
	// HSTS 只在 public + HTTPS 主站下发；预览站通常独立 origin，规则与主站一致。
	if s.Cfg.Mode == "public" {
		if u, err := url.Parse(strings.TrimRight(s.Cfg.PublicOrigin, "/")); err == nil && u.Scheme == "https" {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
	}
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
}

func acceptsHTML(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request) {
	s.servePreview(w, r, r.PathValue("ticket"), r.PathValue("path"))
}

func (s *Server) servePreview(w http.ResponseWriter, r *http.Request, token, filePath string) {
	if !s.Cfg.PreviewEnabled {
		s.notFound(w)
		return
	}
	s.setHeaders(w)
	ctx := r.Context()
	if token == "" {
		s.notFound(w)
		return
	}
	ticket, err := db.One[model.Ticket](ctx, s.Store.Pool, `select * from preview_tickets where token_hash=$1`, auth.HashToken(token))
	if err != nil {
		s.notFound(w)
		return
	}
	version, err := s.loadVersion(ctx, ticket.VersionID)
	if err != nil || version.WorkID != ticket.WorkID {
		s.notFound(w)
		return
	}
	work, err := db.One[model.Work](ctx, s.Store.Pool, `select * from works where id=$1`, ticket.WorkID)
	if err != nil {
		s.notFound(w)
		return
	}
	// 架构收敛：预览可见性/版本状态统一由 policy 判定，preview 只做票据/绑定/文件读取。
	// 下架优先于票据撤销/过期：旧票据兑换也必须得到 work_taken_down（实例可配置 404）。
	pvViewer := policy.GuestViewer()
	if ticket.UserID != nil {
		pvViewer = policy.UserViewer(*ticket.UserID, nil)
	}
	decision := policy.EvaluatePreview(pvViewer,
		policy.WorkFactsFrom(work.ID, work.OwnerID, work.Visibility, work.ModerationState,
			work.ArchivedAt != nil, work.AllowDownload, work.AllowFork),
		policy.VersionFactsFrom(version.ID, version.Status, version.LicenseSource,
			version.LegalDetection, version.ScanFindings, version.ScanState, version.DistSHA256 != nil))
	if !decision.Allowed {
		status := decision.HTTPStatus
		// 实例可配置下架公开面 404；私有/从未公开的拒绝已由 policy 返回 not_found。
		if decision.ErrorCode == "work_taken_down" && s.Cfg.TakedownPublicStatus == "404" {
			status = http.StatusNotFound
		}
		s.failPreview(w, status)
		return
	}
	if ticket.RevokedAt != nil || time.Now().UTC().After(ticket.ExpiresAt) {
		s.notFound(w)
		return
	}
	// 私有作品签发的票据即使作品后来公开，也要求会话/令牌仍有效：退出、撤销或过期后立即失效。
	if ticket.IssuedVisibility == "private" && !s.ticketBindingValid(ctx, ticket) {
		s.notFound(w)
		return
	}
	httpx.SetCache(w, string(decision.Cache), policy.VaryHeader(decision))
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
	plan, planFound, planErr := s.loadPreviewPlan(ctx, version.ID)
	if planErr != nil {
		// A plan read failure must never widen exposure to the full manifest.
		s.notFound(w)
		return
	}
	if planFound && (plan == nil || plan.Kind == "unsupported") {
		s.notFound(w)
		return
	}
	if strings.HasPrefix(filePath, "__yaji/derived/") {
		s.serveDerivative(w, r, version, plan, planFound, filePath)
		return
	}
	files := version.Files
	entry := version.PreviewEntry
	if planFound {
		files = filterPlanFiles(version.Files, plan.Exposed)
		if plan.Entry != "" {
			entry = &plan.Entry
			// plan.Entry points into version.Files; keep it in the filtered set.
			if len(filterPlanFiles(version.Files, []string{plan.Entry})) == 0 {
				s.notFound(w)
				return
			}
		}
	}
	resolution, ok := resolvePreviewPath(filePath, files, entry, acceptsHTML(r))
	if !ok {
		s.notFound(w)
		return
	}
	if resolution.Fallback {
		w.Header().Set("X-Yaji-Preview-Fallback", "1")
	}
	filePath = resolution.Path
	var meta *model.FileMeta
	for i := range files {
		if files[i].Path == filePath {
			meta = &files[i]
			break
		}
	}
	if meta == nil {
		s.notFound(w)
		return
	}
	// P1 文件正文存于内容寻址 blobs，按文件 sha256 读取并校验大小。
	blobs := registry.NewBlobs(s.Blob, s.Store)
	data, err := blobs.Get(ctx, meta.SHA256)
	if err != nil || len(data) != int(meta.Size) {
		s.notFound(w)
		return
	}
	ct := meta.ContentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	if s.Cfg.PreviewMode() == "path" {
		if isHTMLContentType(ct) {
			data = injectPathShim(rewriteHTML(data, previewBasePath(token)))
		} else if isCSSContentType(ct) {
			data = rewriteCSS(data, previewBasePath(token))
		}
	} else if isHTMLContentType(ct) {
		data = injectHostShim(data)
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Length", itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
	// 预览统计：票据兑换成功才计数；失败不阻断预览响应（§3.8）。
	actorID, ownerID := "", ""
	if ticket.UserID != nil {
		actorID = *ticket.UserID
	}
	if work != nil {
		ownerID = work.OwnerID
	}
	// 一次预览只记入口 HTML/Viewer，子资源请求不重复计数。
	if entry != nil && resolution.Path == *entry {
		analytics.SafeRecord(ctx, s.Store, s.Cfg.SessionSecret, analytics.Event{
			Type: analytics.EventVersionPreview, WorkID: version.WorkID, VersionID: version.ID,
			OwnerID: ownerID, ActorID: actorID, IP: previewClientIP(r), UserAgent: r.UserAgent(),
			Method: r.Method, Source: "preview",
		}, nil)
	}
}

// serveDerivative serves a converted Office PDF. Derivative URLs are bound to
// the same ticket/version/user checks as normal preview files and bypass the
// siteRoot file resolver deliberately.
func (s *Server) serveDerivative(w http.ResponseWriter, r *http.Request, version *model.WorkVersion, plan *previewplan.Plan, planFound bool, filePath string) {
	raw := strings.TrimPrefix(filePath, "__yaji/derived/")
	if !planFound || plan == nil || raw == "" || strings.Contains(raw, "/") || strings.Contains(raw, "..") {
		s.notFound(w)
		return
	}
	sha := "sha256:" + raw
	derivative, err := db.One[model.VersionPreviewDerivative](r.Context(), s.Store.Pool,
		`select * from version_preview_derivatives where version_id=$1 and pdf_sha256=$2 and status='ready'`,
		version.ID, sha)
	if err != nil || derivative.PDFSize == nil || derivative.PDFSHA256 == nil {
		s.notFound(w)
		return
	}
	// Derivatives are authorized by the same plan as source files. A converted
	// PDF whose Office source is not exposed must not become a side channel.
	if !plan.AllowsDerivativeSource(derivative.SourcePath) {
		s.notFound(w)
		return
	}
	blobs := registry.NewBlobs(s.Blob, s.Store)
	data, err := blobs.Get(r.Context(), sha)
	if err != nil || int64(len(data)) != *derivative.PDFSize {
		s.notFound(w)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", "inline")
	w.Header().Set("Content-Length", itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// loadPreviewPlan distinguishes the only safe legacy case (no row) from
// database/JSON failures. Any read failure is returned to the caller so the
// request fails closed instead of falling back to the full manifest.
func (s *Server) loadPreviewPlan(ctx context.Context, versionID string) (*previewplan.Plan, bool, error) {
	var raw []byte
	if err := s.Store.QueryRow(ctx, `select plan from version_preview_plans where version_id=$1`, versionID).Scan(&raw); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, false, nil
		}
		return nil, false, err
	}
	var plan previewplan.Plan
	if err := json.Unmarshal(raw, &plan); err != nil {
		return nil, true, err
	}
	return &plan, true, nil
}

func filterPlanFiles(files []model.FileMeta, exposed []string) []model.FileMeta {
	allowed := make(map[string]struct{}, len(exposed))
	for _, p := range exposed {
		allowed[p] = struct{}{}
	}
	out := make([]model.FileMeta, 0, len(files))
	for _, file := range files {
		if _, ok := allowed[file.Path]; ok {
			out = append(out, file)
		}
	}
	return out
}

// previewClientIP 返回客户端 IP（仅内存参与统计 visitor key 计算，不写库）。
func previewClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	return r.RemoteAddr
}

// ticketBindingValid 校验票据绑定的会话或访问令牌仍有效、未撤销、未过期，
// 且属于票据记录的用户。绑定缺失（旧票据/匿名票据）一律视为无效。
func (s *Server) ticketBindingValid(ctx context.Context, ticket *model.Ticket) bool {
	if ticket.UserID == nil {
		return false
	}
	now := time.Now().UTC()
	switch {
	case ticket.SessionID != nil:
		row, err := db.One[struct {
			UserID    string     `db:"user_id"`
			ExpiresAt time.Time  `db:"expires_at"`
			RevokedAt *time.Time `db:"revoked_at"`
		}](ctx, s.Store.Pool, `select user_id,expires_at,revoked_at from sessions where id=$1`, *ticket.SessionID)
		if err != nil || row.UserID != *ticket.UserID || row.RevokedAt != nil || now.After(row.ExpiresAt) {
			return false
		}
		return true
	case ticket.AccessTokenID != nil:
		row, err := db.One[struct {
			UserID    string     `db:"user_id"`
			Kind      string     `db:"kind"`
			ExpiresAt time.Time  `db:"expires_at"`
			RevokedAt *time.Time `db:"revoked_at"`
		}](ctx, s.Store.Pool, `select user_id,kind,expires_at,revoked_at from oauth_tokens where id=$1`, *ticket.AccessTokenID)
		if err != nil || row.UserID != *ticket.UserID || row.Kind != "access" || row.RevokedAt != nil || now.After(row.ExpiresAt) {
			return false
		}
		return true
	default:
		return false
	}
}

func (s *Server) loadVersion(ctx context.Context, id string) (*model.WorkVersion, error) {
	v, err := db.One[model.WorkVersion](ctx, s.Store.Pool, `select * from work_versions where id=$1`, id)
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
