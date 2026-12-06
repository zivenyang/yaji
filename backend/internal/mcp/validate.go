package mcp

// MCP 工具入参严格校验（GA 契约）：tools/call 的 arguments 必须与工具
// inputSchema 的结构一致。
//
//   - 未在 schema 声明的字段（additionalProperties=false）→ unknown_field，
//     与 HTTP 严格 JSON 使用同一错误码；历史实现会静默忽略未知字段并返回
//     看似成功的结果（例如把 query 当成 q 忽略后返回未过滤列表）。
//   - 类型不符（含数组元素、对象的 properties）或缺少必填字段 → invalid_params，
//     避免参数被静默丢弃（例如 JSON 整数被按字符串读取后 limit 不生效）。
//
// 枚举/长度/范围等“值域语义”仍由业务 handler 校验，保持与 HTTP API 相同的
// 错误码（invalid/冲突等），不在传输层复制第二套业务规则。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"unicode/utf8"
)

// unknownFieldEchoLimit 限制回显未知字段名的长度，避免把超长客户端字符串写进错误体。
const unknownFieldEchoLimit = 64

// ValidateArguments 按工具 inputSchema 校验一次 tools/call 的参数。
//
// 只实现雅集工具 schema 实际使用的结构子集（type/properties/required/
// additionalProperties/items），不引入第三方校验器，也不在发现与调用之间
// 维护第二份 schema。
//
// 可选字段显式传 null 视为「未提供」：强类型客户端序列化可选字段时常带 null，
// 这不改变任何业务语义，也不进入 dispatch。必填字段的 null 一律拒绝。
func ValidateArguments(tool *Tool, args json.RawMessage) *ToolError {
	if tool == nil {
		return toolInvalidParams("", "工具定义缺失，无法校验参数", nil)
	}
	root, terr := decodeArgsObject(args)
	if terr != nil {
		return terr
	}
	// 根 schema 固定为 object；validateValue 会按 properties/required/
	// additionalProperties 递归校验全部参数。
	return validateValue(tool.InputSchema, root, "", true)
}

// decodeArgsObject 解析 arguments 为根对象；空或 null 视为空对象。
func decodeArgsObject(args json.RawMessage) (map[string]any, *ToolError) {
	trimmed := bytes.TrimSpace(args)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return map[string]any{}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var root any
	if err := dec.Decode(&root); err != nil {
		return nil, toolInvalidParams("", "arguments 必须是 JSON 对象", nil)
	}
	// 拒绝同一请求里的第二个 JSON 值（例如对象后跟垃圾），与 HTTP 严格 JSON 一致。
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, toolInvalidParams("", "arguments 只能包含一个 JSON 对象", nil)
	}
	obj, ok := root.(map[string]any)
	if !ok {
		return nil, toolInvalidParams("", "arguments 必须是 JSON 对象", nil)
	}
	return obj, nil
}

// validateValue 递归校验一个值；path 是面向 Agent 的参数路径（如 files[0].path）。
// required 只影响 null 的接受度：true 表示该位置不允许 null。
func validateValue(schema map[string]any, value any, path string, required bool) *ToolError {
	types := schemaTypes(schema)
	nullable := containsString(types, "null")
	if value == nil {
		if nullable || !required {
			return nil
		}
		return toolInvalidParams(path, "参数不能为 null："+fieldLabel(path), nil)
	}
	if len(types) > 0 && !matchesAnyType(value, types) {
		return toolInvalidParams(path, fmt.Sprintf("参数 %s 类型应为 %s", fieldLabel(path), strings.Join(types, "|")), nil)
	}
	switch v := value.(type) {
	case []any:
		return validateArray(schema, v, path)
	case map[string]any:
		return validateObject(schema, v, path)
	}
	return nil
}

func validateArray(schema map[string]any, values []any, path string) *ToolError {
	items, _ := schema["items"].(map[string]any)
	if items == nil {
		return nil
	}
	for i, item := range values {
		if terr := validateValue(items, item, fmt.Sprintf("%s[%d]", path, i), true); terr != nil {
			return terr
		}
	}
	return nil
}

func validateObject(schema map[string]any, object map[string]any, path string) *ToolError {
	properties, _ := schema["properties"].(map[string]any)
	required := schemaRequired(schema)
	// 必填字段：缺失或显式 null 都是 invalid_params，不能进入业务层再判断。
	for _, key := range required {
		value, ok := object[key]
		if !ok {
			return toolInvalidParams(joinPath(path, key), "缺少必填参数 "+fieldLabel(joinPath(path, key)), nil)
		}
		if value == nil {
			return toolInvalidParams(joinPath(path, key), "参数不能为 null："+fieldLabel(joinPath(path, key)), nil)
		}
	}
	// 未知字段：additionalProperties=false 时严格拒绝，与 HTTP 严格 JSON 的
	// unknown_field 语义一致；不再静默忽略后继续返回结果。
	additional, hasAdditional := schema["additionalProperties"]
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value := object[key]
		propSchema, declared := properties[key]
		if declared {
			prop, ok := propSchema.(map[string]any)
			if !ok {
				continue
			}
			isRequired := containsString(required, key)
			if terr := validateValue(prop, value, joinPath(path, key), isRequired); terr != nil {
				return terr
			}
			continue
		}
		switch add := additional.(type) {
		case bool:
			if !add && hasAdditional {
				return unknownFieldError(joinPath(path, key), key, properties)
			}
		case map[string]any:
			if terr := validateValue(add, value, joinPath(path, key), false); terr != nil {
				return terr
			}
		}
	}
	return nil
}

func unknownFieldError(path, field string, properties map[string]any) *ToolError {
	allowed := make([]string, 0, len(properties))
	for name := range properties {
		allowed = append(allowed, name)
	}
	sort.Strings(allowed)
	message := "未知参数：" + clipField(path)
	if len(allowed) > 0 {
		message += "；可用参数：" + strings.Join(allowed, "、")
	}
	details := map[string]any{"field": field, "path": path}
	if len(allowed) > 0 {
		flow := make([]any, 0, len(allowed))
		for _, name := range allowed {
			flow = append(flow, name)
		}
		details["allowedFields"] = flow
	}
	return &ToolError{
		Code:    "unknown_field",
		Message: message,
		Details: details,
		NextSteps: []string{
			"按工具 inputSchema 使用声明的参数名；未知字段会被拒绝，不会静默忽略",
			"调用 tools/list 重新读取该工具的 inputSchema 后再重试",
		},
	}
}

func toolInvalidParams(path, message string, details map[string]any) *ToolError {
	if details == nil {
		details = map[string]any{}
	}
	if path != "" {
		details["field"] = path
		details["path"] = path
	}
	return &ToolError{
		Code:    "invalid_params",
		Message: message,
		Details: details,
		NextSteps: []string{
			"按工具 inputSchema 修正参数类型、必填项或取值范围后重试",
		},
	}
}

// ---- schema 读取辅助 ----

func schemaTypes(schema map[string]any) []string {
	switch t := schema["type"].(type) {
	case string:
		return []string{t}
	case []string:
		return t
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func schemaRequired(schema map[string]any) []string {
	switch r := schema["required"].(type) {
	case []string:
		return r
	case []any:
		out := make([]string, 0, len(r))
		for _, item := range r {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func matchesAnyType(value any, types []string) bool {
	for _, typ := range types {
		if matchesType(value, typ) {
			return true
		}
	}
	return false
}

func matchesType(value any, typ string) bool {
	switch typ {
	case "object":
		_, ok := value.(map[string]any)
		return ok
	case "array":
		_, ok := value.([]any)
		return ok
	case "string":
		_, ok := value.(string)
		return ok
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "integer":
		n, ok := value.(json.Number)
		return ok && !strings.ContainsAny(n.String(), ".eE")
	case "number":
		_, ok := value.(json.Number)
		return ok
	case "null":
		return value == nil
	}
	return false
}

func containsString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func joinPath(parent, key string) string {
	if parent == "" {
		return key
	}
	return parent + "." + key
}

func fieldLabel(path string) string {
	if path == "" {
		return "arguments"
	}
	return clipField(path)
}

func clipField(value string) string {
	if utf8.RuneCountInString(value) <= unknownFieldEchoLimit {
		return value
	}
	runes := []rune(value)
	return string(runes[:unknownFieldEchoLimit]) + "…"
}
