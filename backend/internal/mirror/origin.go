package mirror

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrOriginUnavailable 表示 origin 不可达、超时、5xx、响应超限或重定向不在白名单。
// 调用方据此决定是否回退到已缓存对象（proxy stale）或记录同步失败。
var ErrOriginUnavailable = errors.New("origin unavailable")

// 允许从 origin 透传到客户端的响应头白名单：只含表示层安全头，
// 绝不透传 Set-Cookie/Authorization/Vary 等身份或缓存控制头。
var upstreamHeaderAllowlist = []string{
	"Content-Disposition",
	"X-Content-Type-Options",
	"Content-Security-Policy",
	"X-Frame-Options",
	"Cross-Origin-Resource-Policy",
}

// originResponse 是 origin 单次响应结果（只处理 200/304/404/410）。
type originResponse struct {
	Status      int
	Body        []byte
	ETag        string
	ContentType string
	Header      map[string]string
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
					return fmt.Errorf("%w: 重定向次数超过 %d", ErrOriginUnavailable, maxRedirectsPerOrigin)
				}
				if !sameOrigin(&baseCopy, req.URL) {
					return fmt.Errorf("%w: 拒绝跟随非白名单重定向", ErrOriginUnavailable)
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
func (o *originClient) get(ctx context.Context, path string, query url.Values, ifNoneMatch string) (*originResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.endpoint(path, query), nil)
	if err != nil {
		return nil, fmt.Errorf("%w: 构造回源请求失败: %v", ErrOriginUnavailable, err)
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("User-Agent", "yaji-mirror/1")
	if ifNoneMatch != "" {
		req.Header.Set("If-None-Match", ifNoneMatch)
	}
	resp, err := o.client.Do(req)
	if err != nil {
		if errors.Is(err, ErrOriginUnavailable) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %v", ErrOriginUnavailable, err)
	}
	defer resp.Body.Close()

	if resp.ContentLength > o.maxBytes {
		return nil, fmt.Errorf("%w: origin 响应体超过上限 %d 字节", ErrOriginUnavailable, o.maxBytes)
	}
	switch resp.StatusCode {
	case http.StatusOK, http.StatusNotModified, http.StatusNotFound, http.StatusGone:
	default:
		// 3xx（被 CheckRedirect 拦截时以响应形式返回）与 5xx/4xx 一律视为不可用，
		// 不把 origin 内部状态码原样暴露给镜像客户端。
		return nil, fmt.Errorf("%w: origin 状态 %d", ErrOriginUnavailable, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, o.maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: 读取 origin 响应失败: %v", ErrOriginUnavailable, err)
	}
	if int64(len(body)) > o.maxBytes {
		return nil, fmt.Errorf("%w: origin 响应体超过上限 %d 字节", ErrOriginUnavailable, o.maxBytes)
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

// originError 是带 HTTP 状态语义的 origin 结果错误（404/410 由调用方按“停止分发”处理）。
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
