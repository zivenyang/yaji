// Package httpx 提供 HTTP JSON 响应、统一错误、请求上下文和游标编码。
// 本包只含无状态工具，不访问数据库。
package httpx

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// MaxJSONBody 是普通 JSON 请求体上限。
	MaxJSONBody int64 = 1 << 20
	// MaxUploadBody 是制品上传（multipart/transfer）请求体上限（S-01 裁决：合并后
	// 版本包 ≤100 MiB；单文件 ≤10 MiB 由 upload/artifacts 层另行限制）。
	MaxUploadBody int64 = 100 << 20
)

type ctxKey string

const (
	ctxRequestID   ctxKey = "yaji.requestID"
	ctxOperationID ctxKey = "yaji.operationID"
)

// APIError 是统一错误对象。所有面向用户的错误都使用中文 message。
type APIError struct {
	Code        string         `json:"code"`
	Message     string         `json:"message"`
	Details     map[string]any `json:"details"`
	HTTPStatus  int            `json:"-"`
	OperationID string         `json:"-"`
}

func (e *APIError) Error() string { return e.Code + ": " + e.Message }

// Err 构造 APIError。
func Err(status int, code, message string) *APIError {
	return &APIError{Code: code, Message: message, Details: map[string]any{}, HTTPStatus: status}
}

// ErrDetails 构造带 details 的 APIError。
func ErrDetails(status int, code, message string, details map[string]any) *APIError {
	if details == nil {
		details = map[string]any{}
	}
	return &APIError{Code: code, Message: message, Details: details, HTTPStatus: status}
}

func (e *APIError) WithOperation(id string) *APIError {
	e.OperationID = id
	return e
}

// AsAPIError 将任意 error 转为面向外部的 APIError，未知错误统一 500 且不泄露内部细节。
func AsAPIError(err error) *APIError {
	if err == nil {
		return nil
	}
	var ae *APIError
	if errors.As(err, &ae) {
		if ae.HTTPStatus == 0 {
			ae.HTTPStatus = http.StatusInternalServerError
		}
		if ae.Details == nil {
			ae.Details = map[string]any{}
		}
		return ae
	}
	return Err(http.StatusInternalServerError, "internal", "服务器内部错误，请稍后重试或联系管理员")
}

// WriteJSON 写入 JSON 响应。
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	// 允许调用方预先设置更具体的缓存策略（如 P0-02 分发拒绝的 private, no-store）；
	// 未设置时保持既有默认 no-store。
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.WriteHeader(status)
	if v != nil {
		enc := json.NewEncoder(w)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(v)
	}
}

// ErrorBody 是统一错误响应外壳。
type ErrorBody struct {
	Error errorPayload `json:"error"`
}

type errorPayload struct {
	Code        string         `json:"code"`
	Message     string         `json:"message"`
	Details     map[string]any `json:"details"`
	OperationID string         `json:"operationId,omitempty"`
}

// WriteError 写入统一错误。operationId 若存在会带上。
//
// AR-4：错误/拒绝响应绝不能沿用调用方先前的公共缓存头（例如公开元数据 handler
// 已写入 public, max-age）。这里统一强制 private, no-store，确保共享缓存不缓存
// 404/410/500 与任何拒绝表示；调用方事先写入的 Vary 保留。
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	ae := AsAPIError(err)
	opID := OperationID(r.Context())
	if ae.OperationID != "" {
		opID = ae.OperationID
	}
	if opID != "" {
		ae.OperationID = opID
		w.Header().Set("X-Operation-Id", opID)
	}
	status := ae.HTTPStatus
	if status == 0 {
		status = http.StatusInternalServerError
	}
	details := ae.Details
	if details == nil {
		details = map[string]any{}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	WriteJSON(w, status, ErrorBody{Error: errorPayload{
		Code: ae.Code, Message: ae.Message, Details: details, OperationID: opID,
	}})
}

// DecodeJSON 限制大小并解析 JSON。body 为空返回 invalid。
func DecodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, MaxJSONBody+1))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return Err(http.StatusBadRequest, "invalid", "请求体不能为空")
		}
		// 严格 JSON：未知字段统一为 400 unknown_field（api-contract §1/§1.1），
		// 与 works PATCH 的显式校验保持同一错误码；其他格式错误仍为 invalid。
		if field, ok := unknownJSONField(err); ok {
			return ErrDetails(http.StatusBadRequest, "unknown_field", "未知字段："+field,
				map[string]any{"field": field})
		}
		return Err(http.StatusBadRequest, "invalid", "请求 JSON 格式不正确："+safeJSONErr(err))
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return Err(http.StatusBadRequest, "invalid", "请求体只能包含一个 JSON 对象")
	}
	return nil
}

// unknownJSONField 从 encoding/json 的未知字段错误中提取字段名。
// Go 的错误文本稳定为 `json: unknown field "name"`，这里不再向上层泄漏该文本。
func unknownJSONField(err error) (string, bool) {
	const marker = `unknown field "`
	msg := err.Error()
	i := strings.Index(msg, marker)
	if i < 0 {
		return "", false
	}
	rest := msg[i+len(marker):]
	j := strings.IndexByte(rest, '"')
	if j < 0 {
		return "", false
	}
	return rest[:j], true
}

func safeJSONErr(err error) string {
	s := err.Error()
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// WithRequestID / RequestID。
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, ctxRequestID, id)
}
func RequestID(ctx context.Context) string {
	v, _ := ctx.Value(ctxRequestID).(string)
	return v
}

// WithOperationID / OperationID。
func WithOperationID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, ctxOperationID, id)
}
func OperationID(ctx context.Context) string {
	v, _ := ctx.Value(ctxOperationID).(string)
	return v
}

// Cursor 是透明游标：base64url(JSON)。只用于稳定排序后的续页。
type Cursor map[string]any

func EncodeCursor(c Cursor) string {
	if len(c) == 0 {
		return ""
	}
	b, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func DecodeCursor(s string) (Cursor, error) {
	if s == "" {
		return nil, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, Err(http.StatusBadRequest, "invalid_cursor", "游标格式不正确")
	}
	var c Cursor
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, Err(http.StatusBadRequest, "invalid_cursor", "游标格式不正确")
	}
	return c, nil
}

// QueryInt 读取整数查询参数并校验范围。
func QueryInt(r *http.Request, name string, def, min, max int) (int, error) {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < min || n > max {
		return 0, ErrDetails(http.StatusBadRequest, "invalid", fmt.Sprintf("参数 %s 必须是 %d–%d 的整数", name, min, max), map[string]any{"field": name})
	}
	return n, nil
}

// ParseTime 解析 RFC3339 时间。
func ParseTime(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, Err(http.StatusBadRequest, "invalid", "时间格式必须为 RFC3339")
	}
	return t.UTC(), nil
}

// Nonce 生成用于页面表单的一次性随机串（不用于安全令牌存储）。
func Nonce(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// SafePathPart 对 URL 路径段做转义，用于拼接预览/下载地址。
func SafePathPart(parts ...string) string {
	escaped := make([]string, 0, len(parts))
	for _, p := range parts {
		for _, seg := range strings.Split(p, "/") {
			if seg == "" {
				continue
			}
			escaped = append(escaped, url.PathEscape(seg))
		}
	}
	return strings.Join(escaped, "/")
}

// IsNoStore checks the mandatory cache policy on internal identity responses.
func IsNoStore(h http.Header) bool {
	return len(h.Values("Cache-Control")) == 1 && h.Get("Cache-Control") == "no-store"
}

// SetCache 统一写入策略内核产生的缓存头（architecture/policy-kernel.md §1）：
// Cache-Control 只允许由 internal/policy 决定，经本 helper 落到响应；Vary 为空时不写。
func SetCache(w http.ResponseWriter, cache, vary string) {
	if cache != "" {
		w.Header().Set("Cache-Control", cache)
	}
	if vary != "" {
		w.Header().Set("Vary", vary)
	}
}
