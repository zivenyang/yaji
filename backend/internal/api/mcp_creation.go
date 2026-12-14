package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"yaji/internal/auth"
	"yaji/internal/creation"
	"yaji/internal/httpx"
	"yaji/internal/mcp"
)

func creationSchema() map[string]any {
	return objSchema(map[string]any{
		"capability": objSchema(map[string]any{
			"task": strSchema("可复用的任务"), "input": strSchema("所需材料"), "output": strSchema("产出"), "usage": strSchema("如何在受托环境使用"),
		}, "task", "input", "output", "usage"),
		"showcase": objSchema(map[string]any{"headline": strSchema("成果标题"), "before": strSchema("脱敏输入，与 after 成对"), "after": strSchema("实际输出示例")}, "headline"),
		"relations": map[string]any{"type": "array", "maxItems": creation.MaxLinks, "items": objSchema(map[string]any{
			"kind":      map[string]any{"type": "string", "enum": []string{creation.DependsOn, creation.CreatedWith, creation.DerivedFrom, creation.ShowcaseOf}},
			"versionId": strSchema("本实例公开固定版 ID"), "optional": map[string]any{"type": "boolean", "description": "仅 depends_on"},
		}, "kind", "versionId")},
	})
}

func creationTools() []mcp.Tool {
	fixed := objSchema(map[string]any{"versionId": strSchema("固定版本 ID")}, "versionId")
	return []mcp.Tool{
		{Name: "yaji_search_capabilities", Scope: auth.ScopeRead, ReadOnly: true, Description: "按任务查找可复用方法，返回公开活跃作品默认版摘要。", InputSchema: objSchema(map[string]any{"q": strSchema("目标任务、输入或输出关键词"), "environment": strSchema("offline|client|intranet"), "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 25}})},
		{Name: "yaji_get_capability", Scope: auth.ScopeRead, ReadOnly: true, Description: "查看固定版的输入、输出、用法、运行条件与验证证据。作者声明不构成授权。", InputSchema: fixed},
		{Name: "yaji_resolve_dependencies", Scope: auth.ScopeRead, ReadOnly: true, Description: "检查固定版直接运行依赖。missingRequired>0 时停止。逐项检查子依赖，禁止自动安装。", InputSchema: fixed},
		{Name: "yaji_get_creation_recipe", Scope: auth.ScopeRead, ReadOnly: true, Description: "查看固定版的制作来源、可复用方法、直接依赖和公开衍生作品。", InputSchema: fixed},
	}
}

func (s *Server) queryCreation(ctx context.Context, a *auth.Actor, name string, args json.RawMessage) (map[string]any, error) {
	var in struct {
		VersionID   string `json:"versionId"`
		Q           string `json:"q"`
		Environment string `json:"environment"`
		Limit       *int   `json:"limit"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return nil, s.invalid("参数不正确")
	}
	if name == "yaji_search_capabilities" {
		limit := 10
		if in.Limit != nil {
			limit = *in.Limit
		}
		items, err := s.searchCapabilities(ctx, in.Q, in.Environment, limit)
		return map[string]any{"items": items}, err
	}
	w, v, err := s.readCreation(ctx, a, "", in.VersionID)
	if err != nil {
		return nil, err
	}
	switch name {
	case "yaji_get_capability":
		if v.Profile.Capability == nil {
			return nil, s.notFound()
		}
		result := capabilityDetail(v)
		result["evidence"] = s.loadEvidence(ctx, v.ID)
		result["environment"] = w.Environment
		return result, nil
	case "yaji_resolve_dependencies":
		_, deps, err := s.resolveRelations(ctx, v)
		return map[string]any{"versionId": v.ID, "items": deps.Items, "missingRequired": deps.MissingRequired, "missingOptional": deps.MissingOptional}, err
	case "yaji_get_creation_recipe":
		out, err := s.creationRecipe(ctx, w, v)
		if err != nil {
			return nil, err
		}
		var m map[string]any
		err = json.Unmarshal(mustJSON(out), &m)
		return m, err
	}
	return nil, s.invalid("未知查询")
}

func (s *Server) dispatchCreation(ctx context.Context, a *auth.Actor, name string, args json.RawMessage) (int, map[string]any, *mcp.ToolError) {
	out, err := s.queryCreation(ctx, a, name, args)
	if err == nil {
		return http.StatusOK, out, nil
	}
	var apiErr *httpx.APIError
	if errors.As(err, &apiErr) {
		return apiErr.HTTPStatus, nil, toolErr(apiErr.Code, apiErr.Message, errorNextSteps(apiErr.Code))
	}
	s.logger.Error("读取创作信息失败", "error", err)
	return 500, nil, toolErr("internal", "读取创作信息失败", nil)
}

func isCreationQuery(name string) bool {
	switch name {
	case "yaji_search_capabilities", "yaji_get_capability", "yaji_get_creation_recipe", "yaji_resolve_dependencies":
		return true
	}
	return false
}
