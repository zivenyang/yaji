package artifacts

import (
	"strings"
	"testing"
)

// TestMCPRemoteStructureValidation 覆盖复审 P2：remotes 必须是数组，每项对象含
// string type 与合法 http/https url（无凭据）；packages 存在时必须是数组对象；
// description/version 类型错误必须拒绝，不能仅因字段存在就判定通过。
func TestMCPRemoteStructureValidation(t *testing.T) {
	cases := []struct {
		name string
		doc  string
	}{
		{"remotes 是字符串", `{"name":"io.yaji/x","remotes":"https://example.com/mcp"}`},
		{"remotes 元素不是对象", `{"name":"io.yaji/x","remotes":["https://example.com/mcp"]}`},
		{"remotes 缺 url", `{"name":"io.yaji/x","remotes":[{"type":"sse"}]}`},
		{"remotes 缺 type", `{"name":"io.yaji/x","remotes":[{"url":"https://example.com/mcp"}]}`},
		{"remotes type 不是字符串", `{"name":"io.yaji/x","remotes":[{"type":1,"url":"https://example.com/mcp"}]}`},
		{"remotes url 是非法 scheme", `{"name":"io.yaji/x","remotes":[{"type":"sse","url":"ftp://example.com/mcp"}]}`},
		{"remotes url 含凭据", `{"name":"io.yaji/x","remotes":[{"type":"sse","url":"https://user:pass@example.com/mcp"}]}`},
		{"remotes url 是相对路径", `{"name":"io.yaji/x","remotes":[{"type":"sse","url":"/mcp"}]}`},
		{"remotes url 不是字符串", `{"name":"io.yaji/x","remotes":[{"type":"sse","url":42}]}`},
		{"packages 是字符串", `{"name":"io.yaji/x","packages":"npm"}`},
		{"packages 元素不是对象", `{"name":"io.yaji/x","packages":["npm"]}`},
		{"description 类型错误", `{"name":"io.yaji/x","description":123}`},
		{"version 类型错误", `{"name":"io.yaji/x","version":123}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, err := Analyze(KindMCP, "server.json", []byte(tc.doc), "", DefaultLimits)
			if err == nil || a != nil {
				t.Fatalf("非法 MCP 描述必须返回 invalid_artifact，实际 a=%+v err=%v", a, err)
			}
			fe, ok := err.(*FormatError)
			if !ok || fe.Code != "invalid_format" {
				t.Fatalf("期望 invalid_format，实际 %#v", err)
			}
			if strings.Contains(fe.Message, "formatCheck") {
				t.Fatalf("错误信息不应自称格式通过: %s", fe.Message)
			}
		})
	}
}

func TestMCPRemoteValidStructurePasses(t *testing.T) {
	doc := `{
  "name": "io.yaji/knowledge",
  "description": "仅登记分发，不托管远程服务行为。",
  "version": "1.0.0",
  "remotes": [
    {"type": "streamable-http", "url": "https://example.com/mcp"},
    {"type": "sse", "url": "http://127.0.0.1:9100/sse"}
  ],
  "packages": [
    {"registry": "npm", "name": "yaji-knowledge", "version": "1.0.0"}
  ]
}`
	a, err := Analyze(KindMCP, "server.json", []byte(doc), "", DefaultLimits)
	if err != nil {
		t.Fatalf("合法 MCP 描述应通过: %v", err)
	}
	if a.FormatCheck != "passed" {
		t.Fatalf("合法结构才应 formatCheck=passed，实际 %q", a.FormatCheck)
	}
	mcpMeta, ok := a.Manifest["mcp"].(map[string]any)
	if !ok || mcpMeta["name"] != "io.yaji/knowledge" {
		t.Fatalf("manifest 未记录 MCP 名称: %+v", a.Manifest)
	}
}
