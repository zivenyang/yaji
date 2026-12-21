package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"yaji/internal/access"
	"yaji/internal/auth"
	"yaji/internal/creation"
	"yaji/internal/httpx"
	"yaji/internal/mcp"
)

func reuseSchema() map[string]any {
	return objSchema(map[string]any{
		"origin": strSchema("交接实例地址"), "workId": strSchema("参考作品 ID"),
		"versionId": strSchema("参考固定版 ID"), "methodVersionId": strSchema("实际使用的方法固定版 ID，自动署名"),
		"exampleNumber": map[string]any{"type": "integer", "minimum": 1, "maximum": creation.MaxExamples},
		"part":          map[string]any{"type": "integer", "minimum": 1, "description": "原文件序号，与 exampleNumber 互斥"},
	}, "origin", "workId", "versionId", "methodVersionId")
}

func creationSchema() map[string]any {
	return objSchema(map[string]any{
		"capability": objSchema(map[string]any{
			"task": strSchema("可复用的任务"), "input": strSchema("所需材料"), "output": strSchema("产出"), "usage": strSchema("如何在受托环境使用"),
		}, "task", "input", "output", "usage"),
		"showcase": objSchema(map[string]any{
			"headline": strSchema("成果标题"),
			"examples": map[string]any{"type": "array", "maxItems": creation.MaxExamples, "items": objSchema(map[string]any{
				"label": strSchema("场景名，最多 24 字"), "before": strSchema("脱敏输入，最多 800 字"), "after": strSchema("实际结果，最多 800 字"),
			}, "before", "after")},
		}, "headline"),
		"reuse": reuseSchema(),
		"relations": map[string]any{"type": "array", "maxItems": creation.MaxLinks, "items": objSchema(map[string]any{
			"kind":      map[string]any{"type": "string", "enum": []string{creation.DependsOn, creation.CreatedWith, creation.DerivedFrom, creation.ShowcaseOf, creation.InspiredBy}},
			"versionId": strSchema("本实例公开固定版 ID"), "optional": map[string]any{"type": "boolean", "description": "仅 depends_on"},
		}, "kind", "versionId")},
	})
}

func creationTools() []mcp.Tool {
	fixed := objSchema(map[string]any{"versionId": strSchema("固定版本 ID")}, "versionId")
	return []mcp.Tool{
		queryTool("yaji_preview_reuse", "只读核对固定原作、制作方法、许可摘要、拟生成的署名和直接依赖缺失数。仅提交 reuse，不能提交 brief。预览不授予上传或发布权限。", auth.ScopeRead, objSchema(map[string]any{"reuse": reuseSchema()}, "reuse")),
		{Name: "yaji_search_capabilities", Scope: auth.ScopeRead, ReadOnly: true, Description: "按任务查找可获取的公开默认版方法。同等匹配优先作者最近自测通过的版本。", InputSchema: objSchema(map[string]any{"q": strSchema("目标任务、输入或输出关键词"), "environment": strSchema("offline|client|intranet"), "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 25}})},
		{Name: "yaji_get_capability", Scope: auth.ScopeRead, ReadOnly: true, Description: "查看固定版的输入、输出、用法、运行条件与验证证据。可按 path 读取一份小型文本说明。作者声明不构成授权。", InputSchema: objSchema(map[string]any{"versionId": strSchema("固定版本 ID"), "path": strSchema("按需读取包内 Markdown 或 txt 文件，最多 16 KiB")}, "versionId")},
		{Name: "yaji_resolve_dependencies", Scope: auth.ScopeRead, ReadOnly: true, Description: "检查固定版直接运行依赖。missingRequired>0 时停止。逐项检查子依赖，禁止自动安装。", InputSchema: fixed},
		{Name: "yaji_get_creation_recipe", Scope: auth.ScopeRead, ReadOnly: true, Description: "查看固定版的制作来源、可复用方法、直接依赖和公开衍生作品。", InputSchema: fixed},
	}
}

func (s *Server) queryCreation(ctx context.Context, a *auth.Actor, name string, args json.RawMessage) (map[string]any, error) {
	if name == "yaji_preview_reuse" {
		var pin struct {
			Reuse creation.Reuse `json:"reuse"`
		}
		if err := json.Unmarshal(args, &pin); err != nil {
			return nil, s.invalid("预览只接受固定创作参考")
		}
		preview, err := s.previewReuse(ctx, &pin.Reuse)
		if err != nil {
			return nil, err
		}
		var result map[string]any
		err = json.Unmarshal(mustJSON(preview), &result)
		return result, err
	}
	var in struct {
		VersionID   string `json:"versionId"`
		Path        string `json:"path"`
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
		if in.Path != "" {
			if !access.Bytes(access.FromActor(a), w, v).Allowed {
				return nil, s.forbidden("该版本不可下载")
			}
			for _, f := range v.Files {
				if f.Path != in.Path {
					continue
				}
				lower := strings.ToLower(f.Path)
				if f.Size > 16<<10 || !(strings.HasSuffix(lower, ".md") || strings.HasSuffix(lower, ".txt")) {
					return nil, s.invalid("仅支持不超过 16 KiB 的 Markdown 或纯文本说明")
				}
				data, err := s.readVersionFileBlob(ctx, f)
				if err != nil {
					return nil, err
				}
				if int64(len(data)) != f.Size || !utf8.Valid(data) || fmt.Sprintf("sha256:%x", sha256.Sum256(data)) != f.SHA256 {
					return nil, s.invalid("说明文件校验失败")
				}
				return map[string]any{"versionId": v.ID, "path": f.Path, "sha256": f.SHA256, "untrustedText": string(data)}, nil
			}
			return nil, s.notFound()
		}
		result := capabilityDetail(v)
		evidence, evidenceErr := s.loadEvidence(ctx, v.ID)
		result["evidence"] = evidence
		if evidenceErr != nil {
			result["evidenceUnavailable"] = true
		}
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
	case "yaji_search_capabilities", "yaji_get_capability", "yaji_get_creation_recipe", "yaji_resolve_dependencies", "yaji_preview_reuse":
		return true
	}
	return false
}
