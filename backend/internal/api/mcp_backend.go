package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"time"

	"yaji/internal/auth"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/mcp"
)

func strSchema(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}
func objSchema(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}
func idemProp() map[string]any {
	return map[string]any{"type": "string", "minLength": 8, "maxLength": 128, "description": "幂等键；相同参数重试返回首次结果"}
}

// Tools 返回契约第 6 节工具清单。
func (s *Server) Tools() []mcp.Tool {
	t := func(name, desc, scope string, schema map[string]any) mcp.Tool {
		return mcp.Tool{Name: name, Description: desc, Scope: scope, InputSchema: schema}
	}
	return []mcp.Tool{
		t("yaji_whoami", "返回当前授权账号、角色与可用作用域。", auth.ScopeRead, objSchema(map[string]any{})),
		t("yaji_search_works", "搜索公开作品；返回 WorkCard 列表与不透明游标。", auth.ScopeRead, objSchema(map[string]any{
			"q": strSchema("关键词"), "kind": strSchema("skill|site|doc|prompt|mcp|plugin"),
			"tags":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"environment": strSchema("offline|intranet|client"),
			"sort":        strSchema("latest|popular|featured"), "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 50},
			"cursor": strSchema("上一页返回的 nextCursor"),
		})),
		t("yaji_get_work", "读取作品与推荐/指定版本详情。显式 version 不存在返回 version_not_found，不回退。", auth.ScopeRead, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "version": strSchema("可选：semver 或版本 ID"),
		}, "workId")),
		t("yaji_get_version", "读取固定版本详情与文件清单。", auth.ScopeRead, objSchema(map[string]any{
			"workId": strSchema("作品 ID（可选，省略时按 versionId 反查）"), "versionId": strSchema("版本 ID"),
		}, "versionId")),
		t("yaji_list_versions", "列出作品版本摘要。", auth.ScopeRead, objSchema(map[string]any{"workId": strSchema("作品 ID")}, "workId")),
		t("yaji_get_operation", "按 operationId 查询写操作状态与结果。", auth.ScopeRead, objSchema(map[string]any{"operationId": strSchema("操作 ID")}, "operationId")),
		t("yaji_get_approval", "按 ID 读取单个审批状态（pending/cancelled/expired/consumed）；发起人或管理员可读。", auth.ScopeRead, objSchema(map[string]any{
			"approvalId": strSchema("审批 ID"),
		}, "approvalId")),
		t("yaji_list_my_feedback", "列出我提交的反馈与举报及状态。", auth.ScopeRead, objSchema(map[string]any{})),
		t("yaji_list_feedback_todo", "维护者待办：列出我维护作品的 quality 反馈（open/tracking）。", auth.ScopeFeedback, objSchema(map[string]any{})),
		t("yaji_get_feedback", "读取单条反馈；仅提交者、维护者或管理员可读。", auth.ScopeRead, objSchema(map[string]any{"feedbackId": strSchema("反馈 ID")}, "feedbackId")),
		t("yaji_list_my_works", "列出我维护的作品（含私有）。", auth.ScopeRead, objSchema(map[string]any{})),
		t("yaji_like_work", "切换点赞公开可读作品。", auth.ScopeSocial, objSchema(map[string]any{"workId": strSchema("作品 ID"), "idempotency_key": idemProp()}, "workId")),
		t("yaji_bookmark_version", "收藏固定版本（可已撤回，保留提示）。", auth.ScopeSocial, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "versionId": strSchema("版本 ID"), "idempotency_key": idemProp(),
		}, "workId", "versionId")),
		t("yaji_fork_version", "将允许 Fork 的公开作品指定版复制为当前账号的独立私有作品。", auth.ScopeSocial, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "versionId": strSchema("版本 ID"), "idempotency_key": idemProp(),
		}, "workId", "versionId")),
		t("yaji_create_download_ticket", "为已发布固定版本创建短时下载任务，返回非凭据 downloadId、原件摘要与大小；文件需经认证传输。", auth.ScopeRead, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "versionId": strSchema("版本 ID"), "idempotency_key": idemProp(),
		}, "workId", "versionId")),
		t("yaji_submit_feedback", "提交版级 quality 反馈或 report 举报。", auth.ScopeFeedback, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "versionId": strSchema("版本 ID"), "kind": map[string]any{"type": "string", "enum": []string{"quality", "report"}},
			"title": strSchema("标题"), "expected": strSchema("预期"), "actual": strSchema("实际"), "environment": strSchema("环境"),
			"idempotency_key": idemProp(),
		}, "workId", "versionId", "kind", "title", "expected", "actual")),
		t("yaji_track_feedback", "维护者将 quality 反馈标记为处理中。", auth.ScopeFeedback, objSchema(map[string]any{
			"feedbackId": strSchema("反馈 ID"), "idempotency_key": idemProp(),
		}, "feedbackId")),
		t("yaji_resolve_feedback", "维护者关闭反馈并关联同作品发布时间更晚的已发布修复版。", auth.ScopeFeedback, objSchema(map[string]any{
			"feedbackId": strSchema("反馈 ID"), "explanation": strSchema("解决说明 1–400 字"), "fixedVersionId": strSchema("修复版 ID（可选但建议）"),
			"idempotency_key": idemProp(),
		}, "feedbackId", "explanation")),
		t("yaji_create_work", "创建私有作品；默认禁止 Fork、无推荐版。", auth.ScopePublish, objSchema(map[string]any{
			"title": strSchema("标题 1–80 字"), "kind": map[string]any{"type": "string", "enum": []string{"skill", "site", "doc", "prompt", "mcp", "plugin"}},
			"summary": strSchema("简介"), "tags": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": 5},
			"idempotency_key": idemProp(),
		}, "title", "kind")),
		t("yaji_set_work_tags", "修改作品标签（最多 5 个，不发新版本）。", auth.ScopePublish, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "tags": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": 5},
			"idempotency_key": idemProp(),
		}, "workId", "tags")),
		t("yaji_set_work_visibility", "设置作品可见性；私有转公开首次需要管理员审批。", auth.ScopePublish, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "visibility": map[string]any{"type": "string", "enum": []string{"public", "private"}},
			"idempotency_key": idemProp(),
		}, "workId", "visibility")),
		t("yaji_create_upload", "创建作品包上传任务（单文件或分片），返回非凭据 uploadId 与传输地址；用同一 OAuth Bearer 经已认证传输端 PUT 原始字节。", auth.ScopePublish, objSchema(map[string]any{
			"filename": strSchema("文件名"), "size": map[string]any{"type": "integer", "minimum": 1, "maximum": 104857600},
			"sha256":          strSchema("原始字节 SHA-256（64 位十六进制，可带 sha256: 前缀）"),
			"mode":            map[string]any{"type": "string", "enum": []string{"single", "multipart"}, "description": "single（≤10MiB，默认）或 multipart（分片/断点续传）"},
			"partSize":        map[string]any{"type": "integer", "minimum": 5242880, "maximum": 10485760, "description": "仅 multipart：分片大小 5–10 MiB，缺省 5 MiB"},
			"idempotency_key": idemProp(),
		}, "filename", "size", "sha256")),
		t("yaji_upload_part", "分片模式：获取第 N 片的传输指令（partUrl 与 X-Part-Sha256 头）。原始字节由传输端用同一 OAuth Bearer PUT；ID/URL 本身不授权。", auth.ScopePublish, objSchema(map[string]any{
			"uploadId": strSchema("分片上传任务 ID"), "partNo": map[string]any{"type": "integer", "minimum": 1},
			"sha256":          strSchema("该片原始字节 SHA-256（64 位十六进制，可带 sha256: 前缀）"),
			"idempotency_key": idemProp(),
		}, "uploadId", "partNo", "sha256")),
		t("yaji_complete_upload", "分片模式：校验分片连续性、总大小与总摘要，合并为已完成上传；随后用 uploadId 创建版本。重复调用按首次结果重放。", auth.ScopePublish, objSchema(map[string]any{
			"uploadId": strSchema("分片上传任务 ID"), "sha256": strSchema("整包原始字节 SHA-256"),
			"size": map[string]any{"type": "integer", "minimum": 1}, "idempotency_key": idemProp(),
		}, "uploadId", "sha256", "size")),
		t("yaji_create_version", "用 uploadId 创建 ready 版本并做格式校验；不自动发布。", auth.ScopePublish, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "semver": strSchema("语义化版本，如 v1.2.0"), "notes": strSchema("版本说明"),
			"uploadId": strSchema("上传任务 ID"), "previewEntry": strSchema("可选预览入口路径"),
			"requirements":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"dependencies":    map[string]any{"type": "array", "items": map[string]any{"type": "object"}},
			"taskSpec":        map[string]any{"type": "object"},
			"idempotency_key": idemProp(),
		}, "workId", "semver", "uploadId")),
		t("yaji_publish_version", "发布 ready 版本；若推荐指针为空则设为推荐版。重复发布不重复写审计。", auth.ScopePublish, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "versionId": strSchema("版本 ID"), "idempotency_key": idemProp(),
		}, "workId", "versionId")),
		t("yaji_withdraw_version", "撤回指定已发布版本；推荐版撤回后置空不回退。", auth.ScopePublish, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "versionId": strSchema("版本 ID"), "reason": strSchema("理由 2–400 字"),
			"idempotency_key": idemProp(),
		}, "workId", "versionId", "reason")),
		t("yaji_record_version_evidence", "记录一次真实执行结果（outcome=passed|failed）。仅作品所有者、版本已发布；记录成功不等于平台已验证。", auth.ScopePublish, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "versionId": strSchema("版本 ID"),
			"harness": strSchema("客户端/执行器名称"), "harnessVersion": strSchema("客户端版本（可选）"),
			"environment": strSchema("环境说明（可选）"), "task": strSchema("执行的任务/用例"),
			"outcome":         map[string]any{"type": "string", "enum": []string{"passed", "failed"}},
			"method":          strSchema("记录方法（可选，如 manual/automated）"),
			"idempotency_key": idemProp(),
		}, "workId", "versionId", "harness", "task", "outcome")),
		t("yaji_import_git_version", "从受限 host 的 Git 仓库导入 subdir 快照为 ready 版本；不保存历史。", auth.ScopePublish, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "url": strSchema("https Git 地址（测试可 file://）"), "ref": strSchema("分支/tag/commit"),
			"subdir": strSchema("仓库内子目录"), "semver": strSchema("版本号"), "notes": strSchema("版本说明"), "previewEntry": strSchema("预览入口"),
			"idempotency_key": idemProp(),
		}, "workId", "url", "semver")),
		t("yaji_list_pending_approvals", "管理员：列出待审批动作。", auth.ScopeAdmin, objSchema(map[string]any{"status": strSchema("默认 pending")})),
		t("yaji_approve_action", "管理员：批准并原子执行审批动作。发起人不能自批。", auth.ScopeAdmin, objSchema(map[string]any{
			"approvalId": strSchema("审批 ID"), "reason": strSchema("说明"), "idempotency_key": idemProp(),
		}, "approvalId", "reason")),
		t("yaji_deny_action", "管理员：拒绝审批动作。", auth.ScopeAdmin, objSchema(map[string]any{
			"approvalId": strSchema("审批 ID"), "reason": strSchema("拒绝说明"), "idempotency_key": idemProp(),
		}, "approvalId", "reason")),
		t("yaji_admin_takedown_version", "管理员：单版下架（=quarantined，可恢复）；直接生效、不走审批，返回 version/actionId/status/defaultVersionId/latestVersionId。", auth.ScopeAdmin, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "versionId": strSchema("版本 ID"),
			"category":        map[string]any{"type": "string", "enum": []string{"illegal", "malware", "security", "privacy", "harassment", "hate", "spam", "copyright", "impersonation", "other"}},
			"internalReason":  strSchema("内部理由 10–4000 字（不进公开面）"),
			"idempotency_key": idemProp(),
		}, "workId", "versionId", "category", "internalReason")),
		// 兼容旧工具名：内部改调 P1 单版处置端点（quarantined，直接生效），不再创建审批。
		// TODO(task-15): 契约 §10.9 已改名；待调用方迁移后删除本别名。
		t("yaji_admin_withdraw_version", "已弃用别名：等价 yaji_admin_takedown_version（单版隔离，直接生效、不走审批）。", auth.ScopeAdmin, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "versionId": strSchema("版本 ID"), "reason": strSchema("理由（作为内部理由）"),
			"idempotency_key": idemProp(),
		}, "workId", "versionId", "reason")),
		t("yaji_list_reports", "管理员：举报队列（仅公开作品）。", auth.ScopeAdmin, objSchema(map[string]any{})),
		t("yaji_dismiss_report", "管理员：处置举报；内部理由不进入提交者可见回复。", auth.ScopeAdmin, objSchema(map[string]any{
			"feedbackId": strSchema("举报 ID"), "internalReason": strSchema("内部理由"), "idempotency_key": idemProp(),
		}, "feedbackId", "internalReason")),
		t("yaji_search_audit", "管理员：按操作/角色/动作/目标查询审计。", auth.ScopeAdmin, objSchema(map[string]any{
			"q": strSchema("关键词"), "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
		})),
	}
}

// CallTool 是 MCP 后端入口：复用 HTTP handler 的权限、校验、审计与响应形状。
func (s *Server) CallTool(r *http.Request, actor *auth.Actor, name string, args json.RawMessage, idemKey string) (map[string]any, *mcp.ToolError) {
	if actor == nil {
		return nil, &mcp.ToolError{Code: "unauthorized", Message: "缺少授权", Details: map[string]any{}, NextSteps: []string{"先完成 OAuth 授权"}}
	}
	var argMap map[string]json.RawMessage
	if len(args) > 0 {
		if err := json.Unmarshal(args, &argMap); err != nil {
			return nil, badToolArgs("arguments 必须是 JSON 对象")
		}
	}
	if argMap == nil {
		argMap = map[string]json.RawMessage{}
	}
	delete(argMap, "idempotency_key")
	canonical, _ := json.Marshal(argMap)
	ctx := context.WithValue(r.Context(), agentToolContextKey{}, true)
	if idemKey == "" {
		_, result, te := s.executeTool(r.WithContext(ctx), actor, name, canonical)
		return result, te
	}
	if len(idemKey) < 8 || len(idemKey) > 128 {
		return nil, badToolArgs("idempotency_key 长度必须为 8–128")
	}
	sum := sha256.Sum256(canonical)
	req := idemRequest{"user:" + actor.User.ID, "mcp:" + name, idemKey, hex.EncodeToString(sum[:])}
	var result map[string]any
	var te *mcp.ToolError
	replay, err := s.runIdempotent(ctx, req, func(ctx context.Context) (int, string, string, string) {
		var status int
		status, result, te = s.executeTool(r.WithContext(ctx), actor, name, canonical)
		if te != nil {
			op, _ := te.Details["operationId"].(string)
			return status, "application/json", string(mustJSON(toolErrorResult(te, op))), op
		}
		return status, "application/json", string(mustJSON(result)), result["operationId"].(string)
	})
	if err != nil {
		var ae *httpx.APIError
		if errors.As(err, &ae) {
			return nil, &mcp.ToolError{Code: ae.Code, Message: ae.Message, Details: ae.Details, NextSteps: errorNextSteps(ae.Code)}
		}
		return nil, toolErr("retry_same_key", "未能确认结果，请用相同幂等键重试", []string{"保留原参数与原键"})
	}
	if replay != nil {
		if err := json.Unmarshal([]byte(*replay.Body), &result); err != nil {
			return nil, toolErr("internal", "幂等结果损坏", nil)
		}
		if isErr, _ := result["__toolError"].(bool); isErr {
			return nil, toolErrorFromStored(result)
		}
		if object, ok := result["object"].(map[string]any); ok {
			if (name == "yaji_create_upload" && object["transportAuth"] != "oauth_bearer") ||
				(name == "yaji_create_download_ticket" && object["downloadId"] == nil) {
				return nil, toolErr("transfer_renewal_required", "旧协议传输任务不能安全重放，请创建新的传输任务", nil)
			}
		}
		result["idempotentReplayed"] = true
		return result, nil
	}
	return result, te
}

type agentToolContextKey struct{}

func (s *Server) executeTool(r *http.Request, actor *auth.Actor, name string, canonical []byte) (int, map[string]any, *mcp.ToolError) {
	opID := ids.New("op")
	now := time.Now().UTC()
	_, err := s.Store.Exec(r.Context(), `insert into operations(id,action,actor_id,status,created_at,updated_at)
		values($1,$2,$3,'pending',$4,$4)`, opID, "mcp:"+name, actor.User.ID, now)
	if err != nil {
		return 500, nil, toolErr("internal", "创建操作记录失败", nil)
	}
	ctx := httpx.WithOperationID(r.Context(), opID)
	ctx = context.WithValue(ctx, actorCtxKey{}, actor)
	ctx = context.WithValue(ctx, opResultCtxKey{}, &opResult{})
	req := r.Clone(ctx)
	req.Body = http.NoBody

	statusCode, body, callErr := s.dispatchTool(req, actor, name, canonical)
	if callErr != nil {
		s.finishToolOperation(ctx, opID, "failed", nil, map[string]any{"code": callErr.Code, "message": callErr.Message})
		callErr.Details["operationId"] = opID
		return 400, nil, callErr
	}
	if statusCode >= 400 {
		te := toolErrorFromResponse(statusCode, body)
		te.NextSteps = errorNextSteps(te.Code)
		s.finishToolOperation(ctx, opID, "failed", nil, map[string]any{"code": te.Code, "message": te.Message, "statusCode": statusCode})
		return statusCode, nil, te
	}
	objectID := extractObjectID(body)
	status := toolStatus(name, body)
	next := toolNextSteps(name, status)
	result := map[string]any{
		"object": body, "objectId": objectID, "status": status, "nextSteps": next,
		"operationId": opID,
	}
	s.finishToolOperation(ctx, opID, "succeeded", map[string]any{"objectId": objectID, "status": status}, nil)
	return statusCode, result, nil
}

func badToolArgs(msg string) *mcp.ToolError {
	return &mcp.ToolError{Code: "invalid_params", Message: msg, Details: map[string]any{}, NextSteps: []string{"检查工具 inputSchema 后重试"}}
}

func toolErr(code, msg string, next []string) *mcp.ToolError {
	if next == nil {
		next = []string{}
	}
	return &mcp.ToolError{Code: code, Message: msg, Details: map[string]any{}, NextSteps: next}
}

func (s *Server) finishToolOperation(ctx context.Context, opID, status string, result, errObj map[string]any) {
	_, err := s.Store.Exec(context.WithoutCancel(ctx), `update operations set status=$2, result=$3, error=$4, updated_at=now() where id=$1`,
		opID, status, mustJSON(result), mustJSON(errObj))
	if err != nil {
		s.logger.Error("更新 MCP 操作失败", "error", err)
	}
}

func toolErrorResult(te *mcp.ToolError, opID string) map[string]any {
	return map[string]any{
		"__toolError": true, "code": te.Code, "message": te.Message, "details": te.Details,
		"nextSteps": te.NextSteps, "operationId": opID,
	}
}

func toolErrorFromStored(m map[string]any) *mcp.ToolError {
	te := &mcp.ToolError{Details: map[string]any{}, NextSteps: []string{}}
	if v, ok := m["code"].(string); ok {
		te.Code = v
	}
	if v, ok := m["message"].(string); ok {
		te.Message = v
	}
	if v, ok := m["details"].(map[string]any); ok {
		te.Details = v
	}
	if v, ok := m["nextSteps"].([]any); ok {
		for _, x := range v {
			if s, ok := x.(string); ok {
				te.NextSteps = append(te.NextSteps, s)
			}
		}
	}
	return te
}

func toolErrorFromResponse(status int, body map[string]any) *mcp.ToolError {
	te := &mcp.ToolError{Code: "tool_failed", Message: http.StatusText(status), Details: map[string]any{}}
	if e, ok := body["error"].(map[string]any); ok {
		if v, ok := e["code"].(string); ok {
			te.Code = v
		}
		if v, ok := e["message"].(string); ok {
			te.Message = v
		}
		if v, ok := e["details"].(map[string]any); ok {
			te.Details = v
		}
		if v, ok := e["operationId"].(string); ok && v != "" {
			te.Details["operationId"] = v
		}
	} else {
		te.Code = "http_" + itoa(status)
		te.Message = fmt.Sprintf("后端返回 HTTP %d", status)
	}
	te.Details["httpStatus"] = status
	return te
}

func errorNextSteps(code string) []string {
	switch code {
	case "not_found", "version_not_found":
		return []string{"核对对象 ID 与当前可见性；私有或已撤回资源对无权者不暴露存在性"}
	case "forbidden", "insufficient_scope", "csrf_invalid":
		return []string{"确认当前账号角色、授权 scope 与资源所有权", "需要新授权时重新 OAuth 授权"}
	case "invalid_artifact":
		return []string{"根据 details.reason/path 修正制品结构后重新上传；校验失败不是发布成功"}
	case "version_conflict":
		return []string{"使用新的 semver 或查询已有版本；已发布内容不可覆盖"}
	case "invalid_fixed_version":
		return []string{"选择同作品、已发布、发布时间晚于被反馈版本的修复版"}
	case "approval_required", "pending_approval":
		return []string{"等待独立管理员经已验证渠道批准", "发起人用 yaji_get_approval 查询；没有可信渠道时保持 pending"}
	case "approval_cancelled", "approval_expired", "approval_denied", "approval_consumed", "stale":
		return []string{"该审批不可复用；需要时重新发起申请并获取新的 approvalId", "用 yaji_get_approval 确认当前状态"}
	case "idempotency_conflict":
		return []string{"保持参数不变以重放，或更换 idempotency_key"}
	case "outcome_unknown":
		return []string{"用 originalOperationId 查原操作及审计；未核对前不要换键或重新提交"}
	case "processing":
		return []string{"相同幂等键正在处理中，稍后重试；不要更换参数或 key"}
	case "upload_incomplete":
		return []string{"查询上传状态的 receivedParts/missingParts，补齐缺片后重新 complete", "缺片或状态不对的上传不能用于创建版本"}
	case "upload_part_mismatch":
		return []string{"核对分片大小（非末片=partSize，末片=剩余大小）与 X-Part-Sha256 后重传该片", "整包摘要必须与创建上传任务时声明一致"}
	case "upload_expired", "upload_not_ready", "upload_not_pending":
		return []string{"重新创建上传任务并完成 PUT 后再创建版本；过期会话不能被唤醒"}
	case "git_host_not_allowed", "insecure_git_url", "forbidden_git_scheme":
		return []string{"管理员在 YAJI_GIT_ALLOWED_HOSTS / 安全策略中放行来源；不要改用未授权来源"}
	default:
		return []string{"读取错误 message 与 details；必要时由管理员查询审计与操作记录"}
	}
}

// dispatchTool 将 MCP 工具映射为同一业务 handler 的内部调用。
func (s *Server) dispatchTool(r *http.Request, actor *auth.Actor, name string, args json.RawMessage) (int, map[string]any, *mcp.ToolError) {
	var a map[string]json.RawMessage
	_ = json.Unmarshal(args, &a)
	get := func(k string) string {
		raw, ok := a[k]
		if !ok {
			return ""
		}
		var s string
		_ = json.Unmarshal(raw, &s)
		return s
	}
	has := func(k string) bool { _, ok := a[k]; return ok }
	required := func(keys ...string) *mcp.ToolError {
		for _, k := range keys {
			if !has(k) || get(k) == "" {
				return badToolArgs("缺少必填参数 " + k)
			}
		}
		return nil
	}
	do := func(method, path string, body any, contentType string) (int, map[string]any, *mcp.ToolError) {
		var raw []byte
		switch b := body.(type) {
		case nil:
		case []byte:
			raw = b
		default:
			raw, _ = json.Marshal(b)
		}
		return s.internalCall(r, method, path, raw, contentType)
	}
	switch name {
	case "yaji_whoami":
		return do("GET", "/api/me", nil, "")
	case "yaji_search_works":
		q := url.Values{}
		if v := get("q"); v != "" {
			q.Set("q", v)
		}
		if v := get("kind"); v != "" {
			q.Set("kind", v)
		}
		if raw, ok := a["tags"]; ok {
			var tags []string
			if json.Unmarshal(raw, &tags) == nil && len(tags) > 0 {
				q.Set("tags", strings.Join(tags, ","))
			}
		}
		if v := get("environment"); v != "" {
			q.Set("environment", v)
		}
		if v := get("sort"); v != "" {
			q.Set("sort", v)
		}
		if v := get("limit"); v != "" {
			q.Set("limit", v)
		}
		if v := get("cursor"); v != "" {
			q.Set("cursor", v)
		}
		return do("GET", "/api/works?"+q.Encode(), nil, "")
	case "yaji_get_work":
		if err := required("workId"); err != nil {
			return 0, nil, err
		}
		path := "/api/works/" + url.PathEscape(get("workId"))
		if has("version") {
			path += "?version=" + url.QueryEscape(get("version"))
		}
		return do("GET", path, nil, "")
	case "yaji_get_version":
		if err := required("versionId"); err != nil {
			return 0, nil, err
		}
		workID := get("workId")
		if workID == "" {
			var found string
			err := s.Store.QueryRow(r.Context(), `select work_id from work_versions where id=$1`, get("versionId")).Scan(&found)
			if err != nil {
				return 0, nil, toolErr("version_not_found", "版本不存在", errorNextSteps("version_not_found"))
			}
			workID = found
		}
		return do("GET", "/api/works/"+url.PathEscape(workID)+"?version="+url.QueryEscape(get("versionId")), nil, "")
	case "yaji_list_versions":
		if err := required("workId"); err != nil {
			return 0, nil, err
		}
		return do("GET", "/api/works/"+url.PathEscape(get("workId"))+"/versions", nil, "")
	case "yaji_get_operation":
		if err := required("operationId"); err != nil {
			return 0, nil, err
		}
		return do("GET", "/api/operations/"+url.PathEscape(get("operationId")), nil, "")
	case "yaji_get_approval":
		if err := required("approvalId"); err != nil {
			return 0, nil, err
		}
		return do("GET", "/api/approvals/"+url.PathEscape(get("approvalId")), nil, "")
	case "yaji_list_my_feedback":
		return do("GET", "/api/me/feedback", nil, "")
	case "yaji_list_feedback_todo":
		return do("GET", "/api/me/feedback/todo", nil, "")
	case "yaji_get_feedback":
		if err := required("feedbackId"); err != nil {
			return 0, nil, err
		}
		return do("GET", "/api/feedback/"+url.PathEscape(get("feedbackId")), nil, "")
	case "yaji_list_my_works":
		return do("GET", "/api/me/works", nil, "")
	case "yaji_like_work":
		if err := required("workId"); err != nil {
			return 0, nil, err
		}
		return do("POST", "/api/works/"+url.PathEscape(get("workId"))+"/likes", map[string]any{}, "")
	case "yaji_bookmark_version":
		if err := required("workId", "versionId"); err != nil {
			return 0, nil, err
		}
		return do("PUT", "/api/works/"+url.PathEscape(get("workId"))+"/bookmark", map[string]any{"versionId": get("versionId")}, "")
	case "yaji_fork_version":
		if err := required("workId", "versionId"); err != nil {
			return 0, nil, err
		}
		return do("POST", "/api/works/"+url.PathEscape(get("workId"))+"/versions/"+url.PathEscape(get("versionId"))+"/fork", map[string]any{}, "")
	case "yaji_create_download_ticket":
		if err := required("workId", "versionId"); err != nil {
			return 0, nil, err
		}
		return do("POST", "/api/works/"+url.PathEscape(get("workId"))+"/versions/"+url.PathEscape(get("versionId"))+"/download-ticket", map[string]any{}, "")

	case "yaji_submit_feedback":
		if err := required("workId", "versionId", "kind", "title", "expected", "actual"); err != nil {
			return 0, nil, err
		}
		body := map[string]any{"versionId": get("versionId"), "kind": get("kind"), "title": get("title"), "expected": get("expected"), "actual": get("actual")}
		if v := get("environment"); v != "" {
			body["environment"] = v
		}
		return do("POST", "/api/works/"+url.PathEscape(get("workId"))+"/feedback", body, "")
	case "yaji_track_feedback":
		if err := required("feedbackId"); err != nil {
			return 0, nil, err
		}
		return do("POST", "/api/feedback/"+url.PathEscape(get("feedbackId"))+"/track", map[string]any{}, "")
	case "yaji_resolve_feedback":
		if err := required("feedbackId", "explanation"); err != nil {
			return 0, nil, err
		}
		body := map[string]any{"explanation": get("explanation")}
		if has("fixedVersionId") {
			body["fixedVersionId"] = get("fixedVersionId")
		}
		return do("POST", "/api/feedback/"+url.PathEscape(get("feedbackId"))+"/resolve", body, "")
	case "yaji_create_work":
		if err := required("title", "kind"); err != nil {
			return 0, nil, err
		}
		body := map[string]any{"title": get("title"), "kind": get("kind"), "summary": get("summary")}
		if raw, ok := a["tags"]; ok {
			var tags []string
			if json.Unmarshal(raw, &tags) != nil {
				return 0, nil, badToolArgs("tags 必须是字符串数组")
			}
			body["tags"] = tags
		}
		if raw, ok := a["allowFork"]; ok {
			var b bool
			_ = json.Unmarshal(raw, &b)
			body["allowFork"] = b
		}
		return do("POST", "/api/works", body, "")
	case "yaji_set_work_tags":
		if err := required("workId"); err != nil {
			return 0, nil, err
		}
		rawTags, ok := a["tags"]
		if !ok {
			return 0, nil, badToolArgs("缺少必填参数 tags")
		}
		var tags []string
		if err := json.Unmarshal(rawTags, &tags); err != nil {
			return 0, nil, badToolArgs("tags 必须是字符串数组")
		}
		return do("PATCH", "/api/works/"+url.PathEscape(get("workId")), map[string]any{"tags": tags}, "")
	case "yaji_set_work_visibility":
		if err := required("workId", "visibility"); err != nil {
			return 0, nil, err
		}
		return do("PATCH", "/api/works/"+url.PathEscape(get("workId")), map[string]any{"visibility": get("visibility")}, "")
	case "yaji_create_upload":
		if err := required("filename", "sha256"); err != nil {
			return 0, nil, err
		}
		var size int64
		if err := json.Unmarshal(a["size"], &size); err != nil {
			return 0, nil, badToolArgs("size 必须是整数")
		}
		body := map[string]any{"filename": get("filename"), "size": size, "sha256": get("sha256")}
		if v := get("mode"); v != "" {
			body["mode"] = v
		}
		if raw, ok := a["partSize"]; ok && len(raw) > 0 && string(raw) != "null" {
			var partSize int64
			if err := json.Unmarshal(raw, &partSize); err != nil {
				return 0, nil, badToolArgs("partSize 必须是整数")
			}
			body["partSize"] = partSize
		}
		return do("POST", "/api/transfers/uploads", body, "")
	case "yaji_upload_part":
		if err := required("uploadId", "sha256"); err != nil {
			return 0, nil, err
		}
		var partNo int64
		if err := json.Unmarshal(a["partNo"], &partNo); err != nil || partNo < 1 {
			return 0, nil, badToolArgs("partNo 必须是从 1 开始的正整数")
		}
		checksum, ok := normalizeSHA256(get("sha256"))
		if !ok {
			return 0, nil, badToolArgs("sha256 必须是 64 位十六进制或 sha256:<hex>")
		}
		bare := strings.TrimPrefix(checksum, "sha256:")
		uploadID := get("uploadId")
		// 先经 HTTP 状态端点重新校验主体、模式与有效期；ID 本身不授权。
		status, st, te := do("GET", "/api/transfers/uploads/"+url.PathEscape(uploadID), nil, "")
		if te != nil {
			return status, st, te
		}
		if status >= 400 {
			return status, st, nil
		}
		if mode, _ := st["mode"].(string); mode != "multipart" {
			return 0, nil, toolErr("invalid_params", "该上传不是分片模式", []string{"用 yaji_create_upload(mode=multipart) 重新创建分片上传任务"})
		}
		partCount := int64(0)
		if v, ok := st["partCount"].(float64); ok {
			partCount = int64(v)
		}
		if partCount > 0 && partNo > partCount {
			return 0, nil, badToolArgs(fmt.Sprintf("partNo 超出范围：该上传共 %d 片", partCount))
		}
		partURL := strings.TrimRight(s.Cfg.PublicOrigin, "/") + "/api/transfers/uploads/" + url.PathEscape(uploadID) + "/parts/" + fmt.Sprint(partNo)
		return 200, map[string]any{
			"uploadId": uploadID, "partNo": partNo, "method": "PUT", "url": partURL,
			"sha256": checksum, "partCount": partCount, "receivedParts": st["receivedParts"],
			"headers":       map[string]string{"Content-Type": "application/octet-stream", "X-Part-Sha256": bare},
			"transportAuth": "oauth_bearer",
			"nextSteps": []string{
				"由传输端用同一 OAuth Bearer PUT 原始字节到 url，并带 headers 中的 X-Part-Sha256；ID/URL 本身不授权",
				"全部分片完成后调用 yaji_complete_upload",
			},
		}, nil
	case "yaji_complete_upload":
		if err := required("uploadId", "sha256"); err != nil {
			return 0, nil, err
		}
		var size int64
		if err := json.Unmarshal(a["size"], &size); err != nil || size < 1 {
			return 0, nil, badToolArgs("size 必须是正整数")
		}
		return do("POST", "/api/transfers/uploads/"+url.PathEscape(get("uploadId"))+"/complete",
			map[string]any{"sha256": get("sha256"), "size": size}, "")
	case "yaji_create_version":
		if err := required("workId", "semver", "uploadId"); err != nil {
			return 0, nil, err
		}
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		fields := map[string]string{"semver": get("semver"), "notes": get("notes"), "uploadId": get("uploadId")}
		for _, k := range []string{"previewEntry", "requirements", "dependencies", "taskSpec"} {
			if raw, ok := a[k]; ok && len(raw) > 0 && string(raw) != "null" {
				if k == "previewEntry" {
					// JSON 字符串需要去掉外层引号；其它字段按 JSON 文本原样传给 HTTP 表单。
					var entry string
					if json.Unmarshal(raw, &entry) == nil {
						fields[k] = entry
					}
				} else {
					fields[k] = string(raw)
				}
			}
		}
		for k, v := range fields {
			_ = mw.WriteField(k, v)
		}
		_ = mw.Close()
		return do("POST", "/api/works/"+url.PathEscape(get("workId"))+"/versions", buf.Bytes(), mw.FormDataContentType())
	case "yaji_publish_version":
		if err := required("workId", "versionId"); err != nil {
			return 0, nil, err
		}
		return do("POST", "/api/works/"+url.PathEscape(get("workId"))+"/versions/"+url.PathEscape(get("versionId"))+"/publish", map[string]any{}, "")
	case "yaji_withdraw_version":
		if err := required("workId", "versionId", "reason"); err != nil {
			return 0, nil, err
		}
		return do("POST", "/api/works/"+url.PathEscape(get("workId"))+"/versions/"+url.PathEscape(get("versionId"))+"/withdraw", map[string]any{"reason": get("reason")}, "")
	case "yaji_record_version_evidence":
		if err := required("workId", "versionId", "harness", "task", "outcome"); err != nil {
			return 0, nil, err
		}
		body := map[string]any{
			"harness": get("harness"), "task": get("task"), "outcome": get("outcome"),
		}
		for _, k := range []string{"harnessVersion", "environment", "method"} {
			if v := get(k); v != "" {
				body[k] = v
			}
		}
		return do("POST", "/api/works/"+url.PathEscape(get("workId"))+"/versions/"+url.PathEscape(get("versionId"))+"/evidence", body, "")
	case "yaji_import_git_version":
		if err := required("workId", "url", "semver"); err != nil {
			return 0, nil, err
		}
		body := map[string]any{"url": get("url"), "ref": get("ref"), "subdir": get("subdir"), "semver": get("semver"), "notes": get("notes"), "previewEntry": get("previewEntry")}
		return do("POST", "/api/works/"+url.PathEscape(get("workId"))+"/git-import", body, "")
	case "yaji_list_pending_approvals":
		status := get("status")
		if status == "" {
			status = "pending"
		}
		return do("GET", "/api/approvals?status="+url.QueryEscape(status), nil, "")
	case "yaji_approve_action":
		if err := required("approvalId", "reason"); err != nil {
			return 0, nil, err
		}
		return do("POST", "/api/approvals/"+url.PathEscape(get("approvalId"))+"/approve", map[string]any{"reason": get("reason")}, "")
	case "yaji_deny_action":
		if err := required("approvalId", "reason"); err != nil {
			return 0, nil, err
		}
		return do("POST", "/api/approvals/"+url.PathEscape(get("approvalId"))+"/deny", map[string]any{"reason": get("reason")}, "")
	case "yaji_admin_takedown_version":
		if err := required("workId", "versionId", "category", "internalReason"); err != nil {
			return 0, nil, err
		}
		return do("POST", "/api/admin/works/"+url.PathEscape(get("workId"))+"/versions/"+url.PathEscape(get("versionId"))+"/takedown",
			map[string]any{"category": get("category"), "internalReason": get("internalReason")}, "")
	case "yaji_admin_withdraw_version":
		if err := required("workId", "versionId", "reason"); err != nil {
			return 0, nil, err
		}
		reason := get("reason")
		if n := len([]rune(reason)); n < 10 {
			reason += "（旧工具别名：单版隔离）"
		}
		return do("POST", "/api/admin/works/"+url.PathEscape(get("workId"))+"/versions/"+url.PathEscape(get("versionId"))+"/takedown",
			map[string]any{"category": "other", "internalReason": reason}, "")
	case "yaji_list_reports":
		return do("GET", "/api/admin/reports", nil, "")
	case "yaji_dismiss_report":
		if err := required("feedbackId", "internalReason"); err != nil {
			return 0, nil, err
		}
		return do("POST", "/api/feedback/"+url.PathEscape(get("feedbackId"))+"/dismiss", map[string]any{"internalReason": get("internalReason")}, "")
	case "yaji_search_audit":
		q := url.Values{}
		if v := get("q"); v != "" {
			q.Set("q", v)
		}
		if v := get("limit"); v != "" {
			q.Set("limit", v)
		}
		return do("GET", "/api/audit?"+q.Encode(), nil, "")
	default:
		return 0, nil, toolErr("unknown_tool", "未知工具："+name, []string{"调用 tools/list 获取可用工具"})
	}
}

// internalCall 直接调用 mux（不经过 HTTP 网络与幂等中间件），保持与外部 HTTP 完全相同的业务规则。
func (s *Server) internalCall(r *http.Request, method, path string, body []byte, contentType string) (int, map[string]any, *mcp.ToolError) {
	var reader *bytes.Reader
	if body == nil {
		reader = bytes.NewReader(nil)
	} else {
		reader = bytes.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req = req.WithContext(r.Context())
	req.RemoteAddr = r.RemoteAddr
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	respBody := rec.Body.Bytes()
	out := map[string]any{}
	if len(respBody) > 0 {
		_ = json.Unmarshal(respBody, &out)
	}
	return rec.Code, out, nil
}

func extractObjectID(body map[string]any) string {
	preferred := []string{"downloadId", "workId", "versionId", "feedbackId", "approvalId", "uploadId", "jobId", "operationId", "userId"}
	for _, k := range preferred {
		if v, ok := body[k].(string); ok && v != "" {
			return v
		}
	}
	if v, ok := body["id"].(string); ok && v != "" {
		return v
	}
	for _, v := range body {
		switch x := v.(type) {
		case map[string]any:
			if id := extractObjectID(x); id != "" {
				return id
			}
		case []any:
			for _, item := range x {
				if m, ok := item.(map[string]any); ok {
					if id := extractObjectID(m); id != "" {
						return id
					}
				}
			}
		}
	}
	return ""
}

func toolStatus(name string, body map[string]any) string {
	if v, ok := body["status"].(string); ok && v != "" {
		return v
	}
	switch name {
	case "yaji_create_upload":
		return "awaiting_upload"
	case "yaji_upload_part":
		return "part_ready"
	case "yaji_create_work":
		return "private"
	case "yaji_fork_version":
		return "private"
	case "yaji_create_version", "yaji_import_git_version":
		return "ready"
	case "yaji_publish_version":
		return "published"
	case "yaji_withdraw_version":
		return "withdrawn"
	case "yaji_submit_feedback":
		return "open"
	case "yaji_track_feedback":
		return "tracking"
	case "yaji_resolve_feedback":
		return "resolved"
	case "yaji_record_version_evidence":
		return "evidence_recorded"
	case "yaji_admin_takedown_version", "yaji_admin_withdraw_version":
		if v, ok := body["status"].(string); ok && v != "" {
			return v
		}
		return "quarantined"
	case "yaji_dismiss_report":
		return "dismissed"
	case "yaji_set_work_visibility":
		if _, ok := body["approvalId"]; ok {
			return "pending_approval"
		}
		return "ok"
	case "yaji_approve_action":
		return "consumed"
	case "yaji_deny_action":
		return "denied"
	case "yaji_create_download_ticket":
		return "ticket_ready"
	default:
		return "ok"
	}
}

func toolNextSteps(name, status string) []string {
	switch name {
	case "yaji_create_upload":
		if status == "uploading" || status == "awaiting_upload" {
			return []string{"用 uploadId 和同一账号仍有效的 OAuth 授权经认证传输端 PUT 原始字节；不要把凭据放入工具参数或输出", "multipart 模式：逐片调用 yaji_upload_part 获取 partUrl 并 PUT，全部完成后 yaji_complete_upload", "上传成功后调用 yaji_create_version（传 uploadId），再显式 yaji_publish_version"}
		}
		return []string{"用 uploadId 和同一账号仍有效的 OAuth 授权经认证传输端 PUT 原始字节；不要把凭据放入工具参数或输出", "上传成功后调用 yaji_create_version（传 uploadId），再显式 yaji_publish_version"}
	case "yaji_upload_part":
		return []string{"由传输端用同一 OAuth Bearer PUT 原始字节到返回的 partUrl，并带 X-Part-Sha256", "需要断点续传时先查上传状态（GET /api/transfers/uploads/{uploadId}）补齐 missingParts", "全部分片完成后调用 yaji_complete_upload"}
	case "yaji_complete_upload":
		return []string{"调用 yaji_create_version（传 uploadId）创建 ready 版本；上传完成不等于已发布", "创建版本后再显式 yaji_publish_version"}
	case "yaji_create_work":
		return []string{"创建上传任务 yaji_create_upload，校验通过后 yaji_publish_version", "发布不自动公开；首次公开需 yaji_set_work_visibility=public 并等待管理员审批"}
	case "yaji_create_version":
		return []string{"核对 digest 与 packageSha256；调用 yaji_publish_version 发布（上传/校验成功不等于已发布）"}
	case "yaji_publish_version":
		return []string{"如需公开，调用 yaji_set_work_visibility=public 并等待管理员审批", "使用固定版本链接，不要把它与推荐版混为一谈"}
	case "yaji_withdraw_version":
		return []string{"旧链接不会回退到其他版本；如需新内容请发布新版本", "检查是否存在下载/预览旧票据（服务端会立即失效）"}
	case "yaji_submit_feedback":
		return []string{"用 yaji_get_feedback 或 yaji_list_my_feedback 查询处理状态与维护者回复"}
	case "yaji_track_feedback":
		return []string{"修复并发布新版本后，用 yaji_resolve_feedback 关联 fixedVersionId"}
	case "yaji_resolve_feedback":
		return []string{"用 yaji_get_feedback 复核提交者可见的解决说明；关联不等于已验证"}
	case "yaji_list_feedback_todo":
		return []string{"用 yaji_track_feedback 标记处理中，修复后用 yaji_resolve_feedback 关联修复版", "需要记录真实执行结果时调用 yaji_record_version_evidence"}
	case "yaji_get_approval":
		return []string{"pending：等待独立管理员经已验证渠道批准；consumed：查询目标确认结果后继续，无需再次批准", "不要复用已取消或过期的 approvalId"}
	case "yaji_record_version_evidence":
		return []string{"证据已记录；这不等于平台验证通过或客户端兼容", "若结果为 failed，修复后发布新版本并重新记录证据"}
	case "yaji_admin_takedown_version", "yaji_admin_withdraw_version":
		return []string{"单版处置=quarantined：已发布的默认/最新指针会立即重算回退，旧下载/预览票据立即失效", "需要恢复时调用管理员恢复接口并带上 actionId；处置必须带 category 与内部理由"}
	case "yaji_set_work_visibility":
		if status == "pending_approval" {
			return []string{"保持私有，等待独立管理员经已验证渠道批准；用 yaji_get_approval 查询状态", "审批被拒绝/过期时需重新发起"}
		}
		return []string{"公开后可设置 allowFork；转私立即生效"}
	case "yaji_fork_version":
		return []string{"Fork 是独立私有作品；发布前请检查来源声明与许可", "确认副本可读后再决定是否公开"}

	case "yaji_create_download_ticket":
		return []string{"用 downloadId 和同一账号仍有效的 OAuth 授权经认证传输端 GET 原件；核对实际字节 SHA-256 后再使用"}
	case "yaji_approve_action":
		return []string{"用 yaji_get_operation 查询执行结果；审批已一次性消费", "向发起人回报结果；不要重复批准"}
	case "yaji_search_audit":
		return []string{"用 operationId 或对象 ID 进一步定位；审计不含令牌/密码/完整文件内容"}
	default:
		return []string{}
	}
}
