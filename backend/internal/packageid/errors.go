package packageid

import (
	"errors"
	"strings"
)

// ErrorCode 是包标识错误的稳定分类，供 handler 映射 HTTP 状态码与用户文案。
// 新增分类时必须同步错误文案表，不要在调用方解析 Message。
type ErrorCode string

const (
	// CodeEmptyInput 输入为空（空标题、空 slug、空引用）。
	CodeEmptyInput ErrorCode = "empty_input"
	// CodeInvalidRef 引用整体语法不合法（缺少 @、路径段数量不对等）。
	CodeInvalidRef ErrorCode = "invalid_ref"
	// CodeInvalidOwner owner 不符合 `[a-z0-9][a-z0-9._-]{2,31}`。
	CodeInvalidOwner ErrorCode = "invalid_owner"
	// CodeInvalidSlug slug 不符合 `[a-z0-9][a-z0-9._-]{0,63}`。
	CodeInvalidSlug ErrorCode = "invalid_slug"
	// CodeInvalidVersion 版本不是 SemVer 2.0，或 dist-tag 不受支持。
	CodeInvalidVersion ErrorCode = "invalid_version"
	// CodeUnsupportedScheme 暂不支持 yaji:// 等 URL 形式引用。
	CodeUnsupportedScheme ErrorCode = "unsupported_scheme"
	// CodeEmptyTitle 标题为空，无法生成 slug。
	CodeEmptyTitle ErrorCode = "empty_title"
	// CodeUnmappableTitle 标题没有任何可映射的 ASCII/汉字，无法生成 slug。
	CodeUnmappableTitle ErrorCode = "unmappable_title"
	// CodeReservedScope owner 命中平台保留作用域（@yaji/@admin/@system/@official）。
	CodeReservedScope ErrorCode = "reserved_scope"
	// CodeReservedSlug slug 命中平台保留名，不分配给用户包。
	CodeReservedSlug ErrorCode = "reserved_slug"
	// CodeDedupExhausted 数字后缀与短哈希都用尽后仍冲突（几乎只会在异常数据下出现）。
	CodeDedupExhausted ErrorCode = "dedup_exhausted"
)

// Error 是带稳定分类的包标识错误。
type Error struct {
	Code    ErrorCode // 稳定错误分类
	Field   string    // 出错字段：ref/owner/slug/version/title
	Input   string    // 原始输入（已做长度裁剪，可直接回显）
	Message string    // 中文可读说明
}

const maxEchoInput = 120

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("packageid: ")
	b.WriteString(string(e.Code))
	if e.Field != "" {
		b.WriteString(": ")
		b.WriteString(e.Field)
	}
	if e.Message != "" {
		b.WriteString(": ")
		b.WriteString(e.Message)
	}
	if input := echoInput(e.Input); input != "" {
		b.WriteString("（输入：")
		b.WriteString(input)
		b.WriteString("）")
	}
	return b.String()
}

// codeError 构造标准错误；input 会被裁剪，避免把超长输入带进日志。
func codeError(code ErrorCode, field, input, message string) *Error {
	return &Error{Code: code, Field: field, Input: input, Message: message}
}

func echoInput(in string) string {
	in = strings.TrimSpace(in)
	if in == "" {
		return ""
	}
	rs := []rune(in)
	if len(rs) > maxEchoInput {
		return string(rs[:maxEchoInput]) + "…"
	}
	return in
}

// CodeOf 返回错误链中的第一个稳定分类；不是 *Error 时返回空串。
func CodeOf(err error) ErrorCode {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// HasCode 判断 err 是否为指定分类。
func HasCode(err error, code ErrorCode) bool {
	return CodeOf(err) == code
}
