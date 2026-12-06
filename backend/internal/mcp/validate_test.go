package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"yaji/internal/auth"
	"yaji/internal/httpx"
	"yaji/internal/model"
)

// searchToolSchema 复刻 yaji_search_works 的契约形状：未知字段严格拒绝。
func searchToolSchema() *Tool {
	return &Tool{
		Name:  "yaji_search_works",
		Scope: auth.ScopeRead,
		InputSchema: map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties": map[string]any{
				"q":           map[string]any{"type": "string"},
				"kind":        map[string]any{"type": "string", "enum": []string{"skill", "site"}},
				"tags":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"environment": map[string]any{"type": "string"},
				"sort":        map[string]any{"type": "string"},
				"limit":       map[string]any{"type": "integer", "minimum": 1, "maximum": 50},
				"cursor":      map[string]any{"type": "string"},
			},
		},
	}
}

func fileVersionTool() *Tool {
	return &Tool{
		Name:  "yaji_create_version",
		Scope: auth.ScopePublish,
		InputSchema: map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties": map[string]any{
				"workId": map[string]any{"type": "string"},
				"semver": map[string]any{"type": "string"},
				"files": map[string]any{
					"type": "array", "maxItems": 100,
					"items": map[string]any{
						"type":                 "object",
						"additionalProperties": false,
						"required":             []string{"path", "content"},
						"properties": map[string]any{
							"path":     map[string]any{"type": "string"},
							"content":  map[string]any{"type": "string"},
							"encoding": map[string]any{"type": "string"},
						},
					},
				},
			},
			"required": []string{"workId", "semver"},
		},
	}
}

func nullableTool() *Tool {
	return &Tool{
		Name:  "yaji_manage_issue",
		Scope: auth.ScopeFeedback,
		InputSchema: map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties": map[string]any{
				"workId":         map[string]any{"type": "string"},
				"fixedVersionId": map[string]any{"type": []string{"string", "null"}},
				"confirm":        map[string]any{"type": "boolean"},
			},
		},
	}
}

func TestValidateArgumentsUnknownField(t *testing.T) {
	terr := ValidateArguments(searchToolSchema(), json.RawMessage(`{"query":"zzz-no-such","limit":3}`))
	if terr == nil {
		t.Fatal("未知字段 query 应被拒绝")
	}
	if terr.Code != "unknown_field" {
		t.Fatalf("错误码 = %q，期望 unknown_field（%+v）", terr.Code, terr)
	}
	if terr.Details["field"] != "query" || terr.Details["path"] != "query" {
		t.Fatalf("details 应指明未知字段 query：%+v", terr.Details)
	}
	if !strings.Contains(terr.Message, "可用参数") || !strings.Contains(terr.Message, "q") {
		t.Fatalf("错误信息应列出可用参数（含 q）：%q", terr.Message)
	}
	if len(terr.NextSteps) == 0 {
		t.Fatal("unknown_field 必须给出 nextSteps")
	}
}

func TestValidateArgumentsAcceptsDeclaredFields(t *testing.T) {
	cases := []string{
		`{"q":"zzz-no-such","limit":3}`,
		`{"q":"x","limit":50}`,
		`{"tags":["a","b"],"sort":"latest","environment":"offline","kind":"skill","cursor":"abc"}`,
		`{"q":"x","cursor":null}`,
		`{}`,
		`null`,
		``,
	}
	for _, raw := range cases {
		if terr := ValidateArguments(searchToolSchema(), json.RawMessage(raw)); terr != nil {
			t.Fatalf("合法参数 %s 被拒绝：%+v", raw, terr)
		}
	}
}

func TestValidateArgumentsTypeMismatch(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string // 期望 message 片段
	}{
		{"limit 字符串", `{"limit":"3"}`, "类型应为 integer"},
		{"limit 小数", `{"limit":3.5}`, "类型应为 integer"},
		{"tags 非数组", `{"tags":"a"}`, "类型应为 array"},
		{"tags 元素非字符串", `{"tags":[1]}`, "tags[0]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			terr := ValidateArguments(searchToolSchema(), json.RawMessage(tc.raw))
			if terr == nil {
				t.Fatalf("%s 应被拒绝", tc.raw)
			}
			if terr.Code != "invalid_params" {
				t.Fatalf("错误码 = %q，期望 invalid_params（%+v）", terr.Code, terr)
			}
			if !strings.Contains(terr.Message, tc.want) {
				t.Fatalf("message = %q，应包含 %q", terr.Message, tc.want)
			}
		})
	}
}

// 枚举/长度/范围属于业务值域校验：传输层只校验结构与类型，保持与 HTTP
// 业务错误码一致（例如非法 outcome 仍由业务返回 invalid）。
func TestValidateArgumentsDefersValueConstraintsToBusiness(t *testing.T) {
	cases := []string{
		`{"limit":0}`,
		`{"limit":51}`,
		`{"kind":"bogus"}`,
	}
	for _, raw := range cases {
		if terr := ValidateArguments(searchToolSchema(), json.RawMessage(raw)); terr != nil {
			t.Fatalf("值域约束 %s 不应在传输层拒绝（应由业务校验）：%+v", raw, terr)
		}
	}
}

func TestValidateArgumentsRequiredAndNested(t *testing.T) {
	terr := ValidateArguments(fileVersionTool(), json.RawMessage(`{"workId":"w1"}`))
	if terr == nil || terr.Code != "invalid_params" || !strings.Contains(terr.Message, "semver") {
		t.Fatalf("缺少必填 semver 应 invalid_params：%+v", terr)
	}
	if terr.Details["field"] != "semver" {
		t.Fatalf("details.field = %v，期望 semver", terr.Details["field"])
	}
	terr = ValidateArguments(fileVersionTool(), json.RawMessage(`{"workId":"w1","semver":"v1.0.0","files":[{"path":"a.md","content":"ok"}]}`))
	if terr != nil {
		t.Fatalf("合法嵌套 files 被拒绝：%+v", terr)
	}
	terr = ValidateArguments(fileVersionTool(), json.RawMessage(`{"workId":"w1","semver":"v1.0.0","files":[{"path":"a.md","content":"ok","mode":"x"}]}`))
	if terr == nil || terr.Code != "unknown_field" || terr.Details["path"] != "files[0].mode" {
		t.Fatalf("嵌套未知字段应 unknown_field 且带路径：%+v", terr)
	}
	terr = ValidateArguments(fileVersionTool(), json.RawMessage(`{"workId":"w1","semver":"v1.0.0","files":[{"content":"ok"}]}`))
	if terr == nil || terr.Code != "invalid_params" || terr.Details["field"] != "files[0].path" {
		t.Fatalf("嵌套缺少必填 path 应 invalid_params：%+v", terr)
	}
}

func TestValidateArgumentsNullableAndBoolean(t *testing.T) {
	if terr := ValidateArguments(nullableTool(), json.RawMessage(`{"workId":"w1","fixedVersionId":null}`)); terr != nil {
		t.Fatalf("显式 null（schema 允许 null）应通过：%+v", terr)
	}
	if terr := ValidateArguments(nullableTool(), json.RawMessage(`{"workId":"w1","confirm":"yes"}`)); terr == nil || terr.Code != "invalid_params" {
		t.Fatalf("boolean 字段传字符串应 invalid_params：%+v", terr)
	}
	if terr := ValidateArguments(nullableTool(), json.RawMessage(`"not-object"`)); terr == nil || terr.Code != "invalid_params" {
		t.Fatalf("非对象 arguments 应 invalid_params：%+v", terr)
	}
}

// spyBackend 记录是否真正进入业务 dispatch；校验失败时不得调用。
type spyBackend struct {
	calls int
}

func (b *spyBackend) Tools() []Tool { return []Tool{*searchToolSchema()} }

func (b *spyBackend) ToolAccess(ctx context.Context, actor *auth.Actor, tool *Tool) Access {
	return Access{Visible: true, Allowed: true}
}

func (b *spyBackend) CallTool(r *http.Request, actor *auth.Actor, name string, args json.RawMessage, idem string) (map[string]any, *ToolError) {
	b.calls++
	return map[string]any{"object": map[string]any{"items": []any{}}}, nil
}

func newValidationHandler(backend Backend) *Handler {
	return &Handler{
		Backend: backend,
		Origin:  "http://localhost:18080",
		Authenticate: func(r *http.Request) (*auth.Actor, *httpx.APIError) {
			return &auth.Actor{
				User:     model.User{ID: "usr_test", Username: "tester", Role: "member", Status: "active"},
				AuthType: auth.AuthBearer, Scopes: map[string]bool{auth.ScopeRead: true},
			}, nil
		},
	}
}

func TestHandlerRejectsUnknownFieldBeforeDispatch(t *testing.T) {
	spy := &spyBackend{}
	h := newValidationHandler(spy)
	ts := httptest.NewServer(h)
	defer ts.Close()

	post := func(body string) map[string]any {
		req, _ := http.NewRequest(http.MethodPost, ts.URL, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("MCP 传输层应保持 200（工具错误用 isError 表达），实际 %d", resp.StatusCode)
		}
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return out
	}

	out := post(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"yaji_search_works","arguments":{"query":"zzz-no-such","limit":3}}}`)
	result, _ := out["result"].(map[string]any)
	if result == nil || result["isError"] != true {
		t.Fatalf("未知字段应返回 isError=true：%v", out)
	}
	structured, _ := result["structuredContent"].(map[string]any)
	if structured["code"] != "unknown_field" {
		t.Fatalf("code = %v，期望 unknown_field：%v", structured["code"], out)
	}
	if spy.calls != 0 {
		t.Fatalf("校验失败不得进入业务 dispatch，实际调用 %d 次", spy.calls)
	}

	out = post(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"yaji_search_works","arguments":{"q":"zzz-no-such","limit":3}}}`)
	result, _ = out["result"].(map[string]any)
	if result == nil || result["isError"] == true {
		t.Fatalf("合法参数应调用成功：%v", out)
	}
	if spy.calls != 1 {
		t.Fatalf("合法参数应进入业务 dispatch 一次，实际 %d", spy.calls)
	}
}
