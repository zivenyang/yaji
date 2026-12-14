package api

import (
	"context"
	"embed"
	"encoding/json"
	"strings"

	"yaji/internal/auth"
	"yaji/internal/mcp"
)

//go:embed guides/*.md
var guides embed.FS
var topics = []string{"use", "publish", "maintain", "resume"}

const guidePrefix = "yaji://guides/"

func guideTool() mcp.Tool {
	return mcp.Tool{Name: "yaji_get_guide", Scope: auth.ScopeRead, ReadOnly: true, Description: "按需读取一份雅集官方流程指引。", InputSchema: objSchema(map[string]any{"topic": map[string]any{"type": "string", "enum": topics}}, "topic")}
}
func (s *Server) Resources(_ context.Context, a *auth.Actor) []mcp.Resource {
	out := []mcp.Resource{}
	if !a.HasScope(auth.ScopeRead) {
		return out
	}
	for _, k := range topics {
		out = append(out, mcp.Resource{URI: guidePrefix + k, Name: "yaji-" + k, MimeType: "text/markdown"})
	}
	return out
}
func (s *Server) ReadResource(ctx context.Context, a *auth.Actor, uri string) (mcp.ResourceContent, *mcp.ToolError) {
	for _, r := range s.Resources(ctx, a) {
		if r.URI == uri {
			data, err := guides.ReadFile("guides/" + strings.TrimPrefix(uri, guidePrefix) + ".md")
			if err == nil {
				return mcp.ResourceContent{URI: uri, MimeType: r.MimeType, Text: string(data)}, nil
			}
		}
	}
	return mcp.ResourceContent{}, toolErr("not_found", "没有可见的指引", nil)
}
func (s *Server) dispatchGuide(ctx context.Context, a *auth.Actor, args json.RawMessage) (int, map[string]any, *mcp.ToolError) {
	var in struct {
		Topic string `json:"topic"`
	}
	_ = json.Unmarshal(args, &in)
	res, err := s.ReadResource(ctx, a, guidePrefix+in.Topic)
	if err != nil {
		return 400, nil, err
	}
	return 200, map[string]any{"topic": in.Topic, "guide": res.Text}, nil
}
