package mirror

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrOriginUnavailable 表示“真正的源站不可达”（连接失败/重置/DNS 等传输层故障）：
// 只有这种情况下，调用方才可以按 STALE_MAX 回退到已确认缓存。
var ErrOriginUnavailable = errors.New("origin unavailable")

// errOriginDegraded 表示 origin 有响应但不可用或不合约（5xx、超时、普通 4xx/3xx、
// 非分发的 403、响应超限等）。它既不是权威拒绝（不得据此清理判定），
// 也不满足离线续供条件（不得据此回退 stale）。
var errOriginDegraded = errors.New("origin degraded")

// 允许从 origin 透传到客户端的响应头白名单：只含表示层安全头，
// 绝不透传 Set-Cookie/Authorization/Vary 等身份或缓存控制头。
var upstreamHeaderAllowlist = []string{
	"Content-Disposition",
	"X-Content-Type-Options",
	"Content-Security-Policy",
	"X-Frame-Options",
	"Cross-Origin-Resource-Policy",
}

// originResponse 是 origin 单次响应结果：200/304 表示成功或未修改；
// 404/410 表示明确拒绝（由调用方按作用域处理）；403 只可能是分发拒绝
// （JSON error.code=download_disabled），其余 403 在 get 内按不可用拒绝。
type originResponse struct {
	Status      int
	Body        []byte
	ETag        string
	ContentType string
	Header      map[string]string
}

// authorizationRefused 报告该响应是否为匿名分发拒绝（403 download_disabled）。
func (r *originResponse) authorizationRefused() bool {
	return r != nil && r.Status == http.StatusForbidden && parseOriginErrorCode(r.Body) == "download_disabled"
}

// originClient 只回源配置的单一 origin 白名单；不转发任何访客请求头。
type originClient struct {
	base     *url.URL
	client   *http.Client
	maxBytes int64
}

func newOriginClient(base *url.URL, timeout time.Duration, maxBytes int64) *originClient {
	// 浅拷贝一份 URL，避免调用方后续修改。
	baseCopy := *base
	return &originClient{
		base:     &baseCopy,
		maxBytes: maxBytes,
		client: &http.Client{
			Timeout: timeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= maxRedirectsPerOrigin {
					return fmt.Errorf("%w: 重定向次数超过 %d", errOriginDegraded, maxRedirectsPerOrigin)
				}
				if !sameOrigin(&baseCopy, req.URL) {
					return fmt.Errorf("%w: 拒绝跟随非白名单重定向", errOriginDegraded)
				}
				return nil
			},
		},
	}
}

// sameOrigin 判断重定向目标是否仍在配置的 origin 白名单内（scheme+host+端口一致）。
func sameOrigin(base *url.URL, target *url.URL) bool {
	if target == nil {
		return false
	}
	return strings.EqualFold(base.Scheme, target.Scheme) && strings.EqualFold(base.Host, target.Host)
}

// endpoint 拼接 origin 地址：保留 origin 的路径前缀，逐段转义由调用方完成。
func (o *originClient) endpoint(path string, query url.Values) string {
	u := *o.base
	u.Path = strings.TrimSuffix(o.base.Path, "/") + path
	if len(query) > 0 {
		u.RawQuery = query.Encode()
	} else {
		u.RawQuery = ""
	}
	return u.String()
}

// get 向 origin 发起只带镜像自身请求头的 GET（可带条件请求）。
//
// 明确不复制入站请求的 Cookie/Authorization/Forwarded/X-Forwarded-* 等任何头；
// 不记录访客身份。
//
// 返回分类：
//   - 200/304/404/410：协议内响应，由调用方按作用域判定；
//   - 403 且 error.code=download_disabled：匿名分发拒绝；
//   - 其他 4xx/3xx、非分发 403、响应超限：errOriginDegraded（不可用，不得 stale）；
//   - 5xx、超时：errOriginDegraded（origin 有异常响应/过慢，不得据此离线续供）；
//   - 连接失败/重置/DNS：ErrOriginUnavailable（真正的不可达，可 stale）。
func (o *originClient) get(ctx context.Context, path string, query url.Values, ifNoneMatch string) (*originResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.endpoint(path, query), nil)
	if err != nil {
		return nil, fmt.Errorf("%w: 构造回源请求失败: %v", errOriginDegraded, err)
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("User-Agent", "yaji-mirror/1")
	if ifNoneMatch != "" {
		req.Header.Set("If-None-Match", ifNoneMatch)
	}
	resp, err := o.client.Do(req)
	if err != nil {
		if errors.Is(err, ErrOriginUnavailable) || errors.Is(err, errOriginDegraded) {
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if isTimeoutError(err) {
			return nil, fmt.Errorf("%w: origin 请求超时: %v", errOriginDegraded, err)
		}
		// 连接拒绝/重置、DNS 失败等传输层故障：真正的源站不可达。
		return nil, fmt.Errorf("%w: %v", ErrOriginUnavailable, err)
	}
	defer resp.Body.Close()

	if resp.ContentLength > o.maxBytes {
		return nil, fmt.Errorf("%w: origin 响应体超过上限 %d 字节", errOriginDegraded, o.maxBytes)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, o.maxBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w: 读取 origin 响应失败: %v", ErrOriginUnavailable, err)
	}
	if int64(len(body)) > o.maxBytes {
		return nil, fmt.Errorf("%w: origin 响应体超过上限 %d 字节", errOriginDegraded, o.maxBytes)
	}

	switch resp.StatusCode {
	case http.StatusOK, http.StatusNotModified:
	case http.StatusNotFound, http.StatusGone:
		// 明确拒绝必须是 Registry 契约错误响应；普通网关的纯文本 404 属协议错误，
		// 只按不可用处理，不能据此清理缓存或撤销分发。
		if parseOriginErrorCode(body) == "" {
			return nil, fmt.Errorf("%w: origin %d 非契约错误响应", errOriginDegraded, resp.StatusCode)
		}
	case http.StatusForbidden:
		// 只有匿名分发拒绝是协议内的明确拒绝；普通网关 403 属于不可用。
		if parseOriginErrorCode(body) != "download_disabled" {
			return nil, fmt.Errorf("%w: origin 403（非分发拒绝）", errOriginDegraded)
		}
	default:
		// 3xx（被 CheckRedirect 拦截时以响应形式返回）、5xx 与其余 4xx 一律视为
		// 不可用；不得把 origin 内部状态码原样暴露给镜像客户端，也不得据此 stale。
		return nil, fmt.Errorf("%w: origin 状态 %d", errOriginDegraded, resp.StatusCode)
	}

	out := &originResponse{
		Status:      resp.StatusCode,
		Body:        body,
		ETag:        strings.TrimSpace(resp.Header.Get("ETag")),
		ContentType: strings.TrimSpace(resp.Header.Get("Content-Type")),
	}
	for _, key := range upstreamHeaderAllowlist {
		if v := strings.TrimSpace(resp.Header.Get(key)); v != "" {
			if out.Header == nil {
				out.Header = map[string]string{}
			}
			out.Header[key] = v
		}
	}
	return out, nil
}

// parseOriginErrorCode 提取 origin 错误响应的 error.code（不合约时返回空）。
func parseOriginErrorCode(body []byte) string {
	var payload struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return ""
	}
	return strings.TrimSpace(payload.Error.Code)
}

// isTimeoutError 判断错误是否为超时（超时属于不可用，但不是“真正不可达”）。
func isTimeoutError(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// originError 是带 HTTP 状态语义的 origin 结果错误（保留给诊断/日志使用）。
type originError struct {
	Status      int
	Code        string
	Message     string
	Body        []byte
	ContentType string
}

func (e *originError) Error() string {
	if e == nil {
		return ""
	}
	return fmt.Sprintf("origin status %d: %s", e.Status, e.Code)
}
