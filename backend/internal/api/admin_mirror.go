package api

// P2 只读镜像健康摘要（docs/api-contract.md §4.1 / docs/publish-model-p2-plan.md §7.3）：
//
//	GET /api/admin/mirror → {configured,url,healthy,mode,staleItems,lastSyncAt,lastError,checkedAt}
//
// 配置 YAJI_MIRROR_STATUS_URL（镜像基址或完整 /api/mirror/status URL）时，以 2s 超时探测
// 镜像 /api/mirror/status；未配置时返回 {configured:false}。响应 admin only，
// 恒 private,no-store，且绝不回显 URL 中的凭据（userinfo/query 一律剥离）。

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"yaji/internal/access"
	"yaji/internal/httpx"
	"yaji/internal/policy"
)

// mirrorStatusProbeTimeout 是镜像状态探测的固定超时（契约 2s）。
const mirrorStatusProbeTimeout = 2 * time.Second

// mirrorStatusProbeMaxBytes 限制探测响应体大小，避免异常镜像拖垮后台接口。
const mirrorStatusProbeMaxBytes = 1 << 20

// mirrorStatusProbe 是镜像 /api/mirror/status 的响应子集（docs/api-contract.md §4.1）。
// 使用指针区分“字段缺失”与零值；响应不回显 origin/cacheDir 等内部信息。
type mirrorStatusProbe struct {
	Mode       string  `json:"mode"`
	Healthy    bool    `json:"healthy"`
	StaleItems *int64  `json:"staleItems"`
	LastSyncAt *string `json:"lastSyncAt"`
	LastError  *string `json:"lastError"`
}

// handleAdminMirror 返回镜像健康摘要：admin + yaji:admin，恒 private,no-store。
func (s *Server) handleAdminMirror(w http.ResponseWriter, r *http.Request) {
	actor, err := s.requireUser(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	d := policy.EvaluateAdminMirror(access.FromActor(actor))
	if !d.Allowed {
		s.writePolicyError(w, r, d)
		return
	}
	httpx.SetCache(w, string(d.Cache), d.Vary)

	checkedAt := time.Now().UTC()
	rawStatusURL := strings.TrimSpace(os.Getenv("YAJI_MIRROR_STATUS_URL"))
	// 未配置：明确 configured=false，不猜测、不返回假健康。
	if rawStatusURL == "" {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"configured": false,
			"checkedAt":  checkedAt.Format(time.RFC3339),
		})
		return
	}
	statusURL, ok := normalizeMirrorStatusURL(rawStatusURL)
	if !ok {
		httpx.WriteJSON(w, http.StatusOK, map[string]any{
			"configured": true,
			"url":        "",
			"healthy":    false,
			"mode":       nil,
			"staleItems": nil,
			"lastSyncAt": nil,
			"lastError":  "YAJI_MIRROR_STATUS_URL 不是合法的 http(s) URL",
			"checkedAt":  checkedAt.Format(time.RFC3339),
		})
		return
	}

	probeCtx, cancel := context.WithTimeout(r.Context(), mirrorStatusProbeTimeout)
	defer cancel()
	req, reqErr := http.NewRequestWithContext(probeCtx, http.MethodGet, statusURL, nil)
	if reqErr != nil {
		writeMirrorProbeResult(w, statusURL, mirrorStatusProbe{}, "镜像状态请求构造失败", checkedAt)
		return
	}
	// 不转发访客 Cookie/Authorization：后台只读探测使用独立服务地址。
	req.Header.Set("Accept", "application/json")
	resp, doErr := (&http.Client{Timeout: mirrorStatusProbeTimeout}).Do(req)
	if doErr != nil {
		writeMirrorProbeResult(w, statusURL, mirrorStatusProbe{}, "镜像状态探测失败："+doErr.Error(), checkedAt)
		return
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, mirrorStatusProbeMaxBytes+1))
	if readErr != nil {
		writeMirrorProbeResult(w, statusURL, mirrorStatusProbe{}, "读取镜像状态失败："+readErr.Error(), checkedAt)
		return
	}
	if len(body) > mirrorStatusProbeMaxBytes {
		writeMirrorProbeResult(w, statusURL, mirrorStatusProbe{}, "镜像状态响应过大", checkedAt)
		return
	}
	if resp.StatusCode != http.StatusOK {
		writeMirrorProbeResult(w, statusURL, mirrorStatusProbe{}, "镜像状态返回 HTTP "+http.StatusText(resp.StatusCode), checkedAt)
		return
	}
	var probe mirrorStatusProbe
	if err := json.Unmarshal(body, &probe); err != nil {
		writeMirrorProbeResult(w, statusURL, mirrorStatusProbe{}, "镜像状态响应不是合法 JSON", checkedAt)
		return
	}
	if !probe.Healthy && probe.LastError == nil {
		probe.LastError = strPtr("镜像报告 unhealthy")
	}
	writeMirrorProbeResult(w, statusURL, probe, "", checkedAt)
}

// writeMirrorProbeResult 输出统一摘要；probeErr 非空表示探测失败（healthy=false）。
func writeMirrorProbeResult(w http.ResponseWriter, statusURL string, probe mirrorStatusProbe, probeErr string, checkedAt time.Time) {
	healthy := probe.Healthy && probeErr == ""
	lastError := probe.LastError
	if probeErr != "" {
		lastError = &probeErr
	}
	var mode any
	if probe.Mode != "" {
		mode = probe.Mode
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"configured": true,
		"url":        statusURL,
		"healthy":    healthy,
		"mode":       mode,
		"staleItems": probe.StaleItems,
		"lastSyncAt": probe.LastSyncAt,
		"lastError":  lastError,
		"checkedAt":  checkedAt.Format(time.RFC3339),
	})
}

// normalizeMirrorStatusURL 校验并归一化镜像状态 URL：
//   - 只允许 http/https；
//   - 剥离 userinfo 与 query/fragment（可能含凭据，绝不回显、也不用于请求）；
//   - 未以 /api/mirror/status 结尾时追加该路径（配置只需镜像基址）。
//
// 返回的 URL 既用于探测也用于响应回显，保证不含凭据。
func normalizeMirrorStatusURL(raw string) (string, bool) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", false
	}
	parsed.User = nil
	parsed.RawQuery = ""
	parsed.Fragment = ""
	path := strings.TrimSuffix(parsed.Path, "/")
	if !strings.HasSuffix(path, "/api/mirror/status") {
		path += "/api/mirror/status"
	}
	parsed.Path = path
	return parsed.String(), true
}

func strPtr(v string) *string { return &v }
