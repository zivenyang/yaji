package api

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"yaji/internal/access"
	"yaji/internal/auth"
	"yaji/internal/db"
	"yaji/internal/httpx"
	"yaji/internal/ids"
	"yaji/internal/mcp"
	"yaji/internal/model"
	"yaji/internal/notifications"
	"yaji/internal/packages"
	"yaji/internal/policy"
	"yaji/internal/workstate"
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

// 查询工具显式声明只读，不能从名称或 scope 推断是否会修改业务对象。
func queryTool(name, desc, scope string, schema map[string]any) mcp.Tool {
	return mcp.Tool{Name: name, Description: desc, Scope: scope, InputSchema: schema, ReadOnly: true}
}

// Tools 返回契约第 7 节工具清单。
func (s *Server) Tools() []mcp.Tool {
	t := func(name, desc, scope string, schema map[string]any) mcp.Tool {
		return mcp.Tool{Name: name, Description: desc, Scope: scope, InputSchema: schema}
	}
	tools := []mcp.Tool{
		queryTool("yaji_whoami", "返回当前授权账号、角色与可用作用域。", auth.ScopeRead, objSchema(map[string]any{})),
		queryTool("yaji_search_works", "搜索公开作品；返回 WorkCard 列表与不透明游标。", auth.ScopeRead, objSchema(map[string]any{
			"q": strSchema("关键词"), "kind": strSchema("skill|site|doc|prompt|mcp|plugin"),
			"tags":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"environment": strSchema("offline|intranet|client"),
			"sort":        strSchema("latest|popular|featured"), "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 50},
			"cursor":   strSchema("上一页返回的 nextCursor"),
			"creation": map[string]any{"type": "string", "enum": []string{"result", "method"}, "description": "按公开默认版筛选。result 为有展示或可见创作署名的成果，method 为可获取且直接必要依赖齐全的方法，含 methodTask。"},
		})),
		queryTool("yaji_get_work", "读取作品与默认/指定版本详情：接受 workId 或 packageRef（@owner/slug[@versionOrTag]）；显式 version 不存在返回 version_not_found，不回退。includeVersions=true 时附带版本摘要与 nextSemver（owner 含草稿，非 owner 仅已发布）。", auth.ScopeRead, objSchema(map[string]any{
			"workId": strSchema("作品 ID（与 packageRef 二选一）"), "packageRef": strSchema("包引用 @owner/slug[@versionOrTag]（与 workId 二选一）"),
			"version":         strSchema("可选：semver 或版本 ID"),
			"includeVersions": map[string]any{"type": "boolean", "description": "可选；true 时附带 versions 摘要与 nextSemver"},
		})),
		queryTool("yaji_get_version_quality", "只读查看已发布固定版的作者自测、近期发版和公开问题。可指定同作品的 fromVersionId 比较文件与声明。作者记录不保证安全或适用。", auth.ScopeRead, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "versionId": strSchema("目标固定版 ID"), "fromVersionId": strSchema("可选的对比基准固定版 ID"),
		}, "workId", "versionId")),
		queryTool("yaji_get_version", "读取固定版本详情与文件清单。", auth.ScopeRead, objSchema(map[string]any{
			"workId": strSchema("作品 ID（可选，省略时按 versionId 反查）"), "versionId": strSchema("版本 ID"),
		}, "versionId")),
		queryTool("yaji_list_versions", "列出作品版本摘要（含 prerelease/isDefault/isLatest/dist/license/copyright）。", auth.ScopeRead, objSchema(map[string]any{"workId": strSchema("作品 ID")}, "workId")),
		queryTool("yaji_get_operation", "按 operationId 查询写操作状态与结果。", auth.ScopeRead, objSchema(map[string]any{"operationId": strSchema("操作 ID")}, "operationId")),
		queryTool("yaji_get_approval", "按 ID 读取单个审批状态（pending/cancelled/expired/consumed）；发起人或管理员可读。", auth.ScopeRead, objSchema(map[string]any{
			"approvalId": strSchema("审批 ID"),
		}, "approvalId")),
		{Name: "yaji_get_creator_impact", Scope: auth.ScopeRead, ReadOnly: true, Description: "我的创作回响，查看公开引用我的作者、他们的作品与按日记录。仅含目前可见的公开版本。", InputSchema: objSchema(map[string]any{
			"workId": strSchema("可选，本人公开作品 ID"), "range": map[string]any{"type": "string", "enum": []string{"all", "7d", "30d"}}, "page": map[string]any{"type": "integer", "minimum": 1, "maximum": 1000000},
		})},
		queryTool("yaji_list_my_works", "按更新时间倒序列出本人作品（含私有），用 nextCursor 续页。", auth.ScopeRead, objSchema(map[string]any{
			"limit":  map[string]any{"type": "integer", "minimum": 1, "maximum": 100, "default": 50},
			"cursor": strSchema("上一页返回的 nextCursor"),
		})),
		t("yaji_like_work", "切换点赞公开可读作品。", auth.ScopeSocial, objSchema(map[string]any{"workId": strSchema("作品 ID"), "idempotency_key": idemProp()}, "workId")),
		t("yaji_fork_version", "将允许 Fork 的公开作品指定版复制为当前账号的独立私有作品。", auth.ScopeSocial, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "versionId": strSchema("版本 ID"), "idempotency_key": idemProp(),
		}, "workId", "versionId")),
		t("yaji_create_download_ticket", "仅限宿主处理，结果不得交给模型。为已发布固定版本创建短时下载票据，只返回 token URL `/api/transfers/downloads/{token}`、确定性 tarball 的 dist_sha256 与大小；旧 by-id 协议已删除。", auth.ScopeSocial, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "versionId": strSchema("版本 ID"), "idempotency_key": idemProp(),
		}, "workId", "versionId")),
		t("yaji_create_work", "创建私有作品，只写作品资料；kind 可省略（由首个版本自动识别，省略时 kindStatus=pending），服务端自动生成 slug/packageName。经授权用 yaji_create_version 创建版本草稿，发版和公开前分别核对 yaji_preview_action。", auth.ScopePublish, objSchema(map[string]any{
			"title": strSchema("标题 1–80 字"), "kind": map[string]any{"type": "string", "enum": []string{"skill", "site", "doc", "prompt", "mcp", "plugin"}, "description": "可选；省略时由首个版本自动识别"},
			"summary": strSchema("简介"), "tags": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": 5},
			"cover":           strSchema("可选封面：atlas/city/connector/files/letters/mapkit/notes/ridge/spectrum/tide/title"),
			"allowFork":       map[string]any{"type": "boolean", "description": "可选；默认 false"},
			"idempotency_key": idemProp(),
		}, "title")),
		t("yaji_update_work", "更新作品资料（标题/简介/标签/封面），不产生新版本。设置、可见性、类型修正仍用各自工具。", auth.ScopePublish, objSchema(map[string]any{
			"workId":          strSchema("作品 ID"),
			"title":           strSchema("可选标题 1–80 字"),
			"summary":         strSchema("可选简介 ≤1000 字"),
			"tags":            map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": 5},
			"cover":           strSchema("可选封面模板或 title；自定义图片用 yaji_set_work_cover"),
			"allowFork":       map[string]any{"type": "boolean", "description": "可选；公开作品是否允许 Fork"},
			"allowDownload":   map[string]any{"type": "boolean", "description": "可选；是否允许下载发布包"},
			"idempotency_key": idemProp(),
		}, "workId")),
		t("yaji_set_work_cover", "用已确认的包内图片更新整个作品的封面。公开作品立即生效，须获授权。", auth.ScopePublish, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "versionId": strSchema("固定版本 ID"), "path": strSchema("制品内 JPEG/PNG/GIF 相对路径，最多 5 MiB"), "sha256": strSchema("确认过的图片文件摘要，非整包摘要"), "idempotency_key": idemProp(),
		}, "workId", "versionId", "path", "sha256")),
		t("yaji_set_work_tags", "修改作品标签（最多 5 个，不发新版本）。", auth.ScopePublish, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "tags": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "maxItems": 5},
			"idempotency_key": idemProp(),
		}, "workId", "tags")),
		t("yaji_set_work_visibility", "改变整件作品的受众。公开前先用 yaji_preview_action 核对影响。至少需一个已发布版本，manual 实例首次公开需独立审批。", auth.ScopePublish, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "visibility": map[string]any{"type": "string", "enum": []string{"public", "private"}},
			"expectedSnapshot": snapshotSchema(), "versionId": strSchema("使用公开预览时必填的固定版本 ID"),
			"idempotency_key": idemProp(),
		}, "workId", "visibility")),
		t("yaji_create_upload", "创建作品包上传任务（单文件或分片），返回非凭据 uploadId 与传输地址；用同一 OAuth Bearer 经已认证传输端 PUT 原始字节。", auth.ScopePublish, objSchema(map[string]any{
			"filename": strSchema("文件名"), "size": map[string]any{"type": "integer", "minimum": 1, "maximum": 104857600},
			"sha256":          strSchema("原始字节 SHA-256（64 位十六进制，可带 sha256: 前缀）"),
			"mode":            map[string]any{"type": "string", "enum": []string{"single", "multipart"}, "description": "single（≤10MiB，默认）或 multipart（分片/断点续传）"},
			"partSize":        map[string]any{"type": "integer", "minimum": 5242880, "maximum": 10485760, "description": "仅 multipart：分片大小 5–10 MiB，缺省 5 MiB"},
			"transferMode":    map[string]any{"type": "string", "enum": []string{"put_grant"}, "description": "显式启用新上传模式：OAuth 仅控制面，字节用限用途 PUT 授权；省略时仍走旧 OAuth 传输端"},
			"idempotency_key": idemProp(),
		}, "filename", "size", "sha256")),
		t("yaji_upload_part", "分片模式：获取第 N 片的传输指令（partUrl 与 X-Part-Sha256 头）。原始字节由传输端用同一 OAuth Bearer PUT；ID/URL 本身不授权。", auth.ScopePublish, objSchema(map[string]any{
			"uploadId": strSchema("分片上传任务 ID"), "partNo": map[string]any{"type": "integer", "minimum": 1},
			"sha256":          strSchema("该片原始字节 SHA-256（64 位十六进制，可带 sha256: 前缀）"),
			"idempotency_key": idemProp(),
		}, "uploadId", "partNo", "sha256")),
		t("yaji_complete_upload", "显式完成上传（新模式整包/分片均需调用）：校验大小/摘要并冻结清单；随后用 uploadId 创建版本。重复调用按首次结果重放。", auth.ScopePublish, objSchema(map[string]any{
			"uploadId": strSchema("上传任务 ID"), "sha256": strSchema("整包原始字节 SHA-256"),
			"size": map[string]any{"type": "integer", "minimum": 1}, "idempotency_key": idemProp(),
		}, "uploadId", "sha256", "size")),
		queryTool("yaji_get_upload_status", "查询上传会话状态（只读）：未完成/已准备/已消费/已失效、已收/缺失槽位、完成与消费回执引用；不改状态、不写通用幂等快照。", auth.ScopePublish, objSchema(map[string]any{
			"uploadId": strSchema("上传任务 ID"),
		}, "uploadId")),
		t("yaji_issue_upload_grant", "仅限宿主处理，结果不得交给模型。签发一次限用途 PUT 授权（OAuth 控制面动作）：整包需预声明大小/摘要，分片必须给 partNo 与片摘要；只返回短时敏感 JSON 文本（url/method/headers/expiresAt），不支持幂等键。", auth.ScopePublish, objSchema(map[string]any{
			"uploadId": strSchema("put_grant 上传任务 ID"),
			"partNo":   map[string]any{"type": "integer", "minimum": 1, "description": "仅分片模式：从 1 开始的分片号"},
			"sha256":   strSchema("整包（single）或该片（multipart）原始字节 SHA-256"),
		}, "uploadId")),
		t("yaji_create_version", "创建 ready 版本草稿：files（文本/小文件内联，≤4 MiB）与 uploadId（大包/二进制）二选一；服务端自动识别类型/文档形态/协议并生成确定性 tarball。publish=true 时创建后尝试发布：协议冲突返回 ready + blockedReasons，不假成功。", auth.ScopePublish, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "semver": strSchema("语义化版本，如 v1.2.0"), "notes": strSchema("版本说明（可选）"),
			"uploadId": strSchema("上传任务 ID（与 files 二选一）"),
			"files": map[string]any{
				"type": "array", "maxItems": 100,
				"description": "内联文件（与 uploadId 二选一）；总解码大小 ≤4 MiB；path 必须相对、无 ..、不重复",
				"items": map[string]any{
					"type": "object", "additionalProperties": false,
					"properties": map[string]any{
						"path":     strSchema("相对路径，如 SKILL.md"),
						"content":  strSchema("文件内容；encoding=utf8 时为文本，base64 时为编码后文本"),
						"encoding": map[string]any{"type": "string", "enum": []string{"utf8", "base64"}, "description": "默认 utf8"},
					},
					"required": []string{"path", "content"},
				},
			},
			"publish":           map[string]any{"type": "boolean", "description": "可选；true=创建后尝试发布；协议冲突时返回 ready 草稿"},
			"previewEntry":      strSchema("可选预览入口路径"),
			"prerelease":        map[string]any{"type": "boolean", "description": "可选；省略时按 SemVer 后缀推导"},
			"license":           map[string]any{"type": "object", "description": "可选：手动协议声明（否则自动发现）"},
			"copyright":         map[string]any{"type": "object", "description": "可选：手动版权声明"},
			"sourceProvider":    strSchema("可选来源：github/gitea/git/skills.sh/clawhub/mcp-registry/npm/pypi/manual/other"),
			"sourceUrl":         strSchema("可选上游 https 地址；公开来源默认可见"),
			"sourceRef":         strSchema("可选分支/tag"),
			"sourceCommit":      strSchema("可选 7–64 位 commit"),
			"sourcePath":        strSchema("可选仓库内子目录"),
			"sourceAuthor":      strSchema("可选上游原作者/组织"),
			"sourceVisibility":  strSchema("可选 public/private；默认 public"),
			"sourceRetrievedAt": strSchema("可选 RFC3339 抓取时间"),
			"requirements":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			"creation":          creationSchema(),
			"idempotency_key":   idemProp(),
		}, "workId", "semver")),
		t("yaji_update_version", "更新 ready 草稿的版本号/说明/预览入口/预发布/协议/来源；发布后只允许预发布标记，其他字段请走修正版。", auth.ScopePublish, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "versionId": strSchema("版本 ID"),
			"semver": strSchema("可选新版本号"), "notes": strSchema("可选版本说明"),
			"previewEntry":   strSchema("可选预览入口路径"),
			"prerelease":     map[string]any{"type": "boolean", "description": "可选；正式/预发布"},
			"license":        map[string]any{"type": "object", "description": "可选新协议声明"},
			"copyright":      map[string]any{"type": "object", "description": "可选新版权声明"},
			"sourceProvider": strSchema("可选来源提供方"), "sourceUrl": strSchema("可选上游 URL"),
			"sourceRef": strSchema("可选分支/tag"), "sourceCommit": strSchema("可选 commit"),
			"sourcePath": strSchema("可选仓库内子目录"), "sourceAuthor": strSchema("可选上游作者"),
			"sourceVisibility": strSchema("public/private"), "sourceRetrievedAt": strSchema("RFC3339"),
			"idempotency_key": idemProp(),
		}, "workId", "versionId")),
		t("yaji_delete_version", "删除 ready 草稿版本（不可恢复；已发布/撤回/隔离返回 409）。不删作品，不影响默认/最新指针。", auth.ScopePublish, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "versionId": strSchema("版本 ID"), "idempotency_key": idemProp(),
		}, "workId", "versionId")),
		t("yaji_confirm_version_license", "记录作者对协议冲突/低置信度检测的确认与理由（2–500 字）。只记录确认，不修改 license/copyright；修改草稿协议请用 yaji_update_version。", auth.ScopePublish, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "versionId": strSchema("版本 ID"),
			"reason":          strSchema("确认理由 2–500 字"),
			"idempotency_key": idemProp(),
		}, "workId", "versionId", "reason")),
		t("yaji_publish_version", "发布 ready 版本并按 SemVer 重算 default/latest 指针。已公开作品可能立即对外可见，先用 yaji_preview_action 核对影响，再带 expectedSnapshot 提交。重复发布不重复写审计。", auth.ScopePublish, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "versionId": strSchema("版本 ID"), "expectedSnapshot": snapshotSchema(), "idempotency_key": idemProp(),
		}, "workId", "versionId")),
		t("yaji_reissue_version", "复用已发布版本的 files/dist 生成修正版：重建 manifest 后发布并撤回旧版；可修正 source/license/copyright/licenseReason/semver/notes。", auth.ScopePublish, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "versionId": strSchema("旧版本 ID"),
			"semver": strSchema("可选新版本号；省略时 patch+1"), "notes": strSchema("修正说明"),
			"license":        map[string]any{"type": "object", "description": "可选新协议声明"},
			"copyright":      map[string]any{"type": "object", "description": "可选新版权声明"},
			"licenseReason":  strSchema("协议冲突确认理由；公开作品冲突修正时必填"),
			"publish":        map[string]any{"type": "boolean", "description": "默认 true；false 只创建 ready 修正版"},
			"sourceProvider": strSchema("可选来源提供方"), "sourceUrl": strSchema("可选上游 https 地址"),
			"sourceRef": strSchema("可选分支/tag"), "sourceCommit": strSchema("可选 commit"),
			"sourcePath": strSchema("可选仓库内子目录"), "sourceAuthor": strSchema("可选上游作者"),
			"sourceVisibility": strSchema("public/private"), "sourceRetrievedAt": strSchema("RFC3339"),
			"idempotency_key": idemProp(),
		}, "workId", "versionId")),
		t("yaji_withdraw_version", "撤回指定已发布版本并重算 default/latest 指针；固定版不回退。", auth.ScopePublish, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "versionId": strSchema("版本 ID"), "reason": strSchema("理由 2–400 字"),
			"idempotency_key": idemProp(),
		}, "workId", "versionId", "reason")),
		t("yaji_record_version_evidence", "作者记录已发布版本的检查或试跑结果。关联 Issue 时传 number 或 repair 的 taskId，并注明 verificationKind。未关联的记录只用于版本，不代表平台或反馈人验证。", auth.ScopePublish, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "versionId": strSchema("版本 ID"),
			"harness": strSchema("客户端/执行器名称"), "harnessVersion": strSchema("客户端版本（可选）"),
			"environment": strSchema("环境说明（可选）"), "task": strSchema("执行的任务/用例"),
			"outcome":          map[string]any{"type": "string", "enum": []string{"passed", "failed"}},
			"method":           strSchema("记录方法（可选，如 manual/automated）"),
			"number":           map[string]any{"type": "integer", "minimum": 1, "description": "作品内 Issue 编号"},
			"taskId":           strSchema("本人的活跃 repair 任务，须与作品、版本和 Issue 一致"),
			"verificationKind": map[string]any{"type": "string", "enum": []string{"file_check", "isolated_run", "real_environment"}, "description": "文件检查、隔离行为试跑、实际环境验证。关联 Issue 时必填"},
			"idempotency_key":  idemProp(),
		}, "workId", "versionId", "harness", "task", "outcome")),
		t("yaji_import_git_version", "从受限 host 的 Git 仓库导入 subdir 快照为 ready 版本；不保存历史。", auth.ScopePublish, objSchema(map[string]any{
			"workId": strSchema("作品 ID"), "url": strSchema("https Git 地址（测试可 file://）"), "ref": strSchema("分支/tag/commit"),
			"subdir": strSchema("仓库内子目录"), "semver": strSchema("版本号"), "notes": strSchema("版本说明"), "previewEntry": strSchema("预览入口"),
			"creation":        creationSchema(),
			"idempotency_key": idemProp(),
		}, "workId", "url", "semver")),
		queryTool("yaji_list_pending_approvals", "管理员：列出待审批动作。", auth.ScopeAdmin, objSchema(map[string]any{"status": strSchema("默认 pending")})),
		t("yaji_approve_action", "管理员：批准并原子执行审批动作。发起人不能自批。", auth.ScopeAdmin, objSchema(map[string]any{
			"approvalId": strSchema("审批 ID"), "reason": strSchema("说明"), "idempotency_key": idemProp(),
		}, "approvalId", "reason")),
		t("yaji_deny_action", "管理员：拒绝审批动作。", auth.ScopeAdmin, objSchema(map[string]any{
			"approvalId": strSchema("审批 ID"), "reason": strSchema("拒绝说明"), "idempotency_key": idemProp(),
		}, "approvalId", "reason")),
		queryTool("yaji_search_audit", "管理员：按操作/角色/动作/目标查询审计。", auth.ScopeAdmin, objSchema(map[string]any{
			"q": strSchema("关键词"), "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 200},
		})),
	}
	// P1 增量工具（mcp_p1_tools.go）与 P2 工具（mcp_p2_tools.go）：定义在此统一 append，
	// dispatch/nextSteps/status 由各自 helper 接管；旧 feedback 工具已在 P2 删除。
	tools = append(tools, s.P1Tools()...)
	tools = append(tools, s.P2Tools()...)
	tools = append(tools, s.P3Tools()...)
	tools = append(tools, s.TopicTools()...)
	tools = append(tools, creationTools()...)
	tools = append(tools, taskTools()...)
	tools = append(tools, guideTool(), previewTool())
	tools = append(tools, galleryTools()...)
	// P2：窄工具保留兼容，但在发现结果中标注 deprecated 与替代工具。
	deprecate := func(name, replacement string) {
		for i := range tools {
			if tools[i].Name != name {
				continue
			}
			tools[i].Deprecated = true
			tools[i].Replacement = replacement
			tools[i].Description = "[DEPRECATED → " + replacement + "] " + tools[i].Description
			return
		}
	}
	deprecate("yaji_set_work_tags", "yaji_update_work")
	deprecate("yaji_set_version_legal", "yaji_update_version")
	deprecate("yaji_set_version_prerelease", "yaji_update_version")
	// 统一补齐描述符默认值：发现、调用、重放与契约测试都读取同一份工具定义。
	for i := range tools {
		t := &tools[i]
		switch t.Name {
		case "yaji_list_pending_approvals", "yaji_approve_action", "yaji_deny_action":
			t.Feature = featureManualReview
		case "yaji_issue_upload_grant":
			t.Feature = featureUploadPutGrant
			t.Sensitive = true
			t.HostOnly = true
		case "yaji_create_download_ticket":
			t.HostOnly = true
		case "yaji_publish_version", "yaji_set_work_visibility", "yaji_manage_issue":
			t.OutputSchema = managementOutcomeSchema()
			t.Idempotent = true
		}
		t.AdminOnly = t.AdminOnly || t.Scope == auth.ScopeAdmin
		if t.ReplayAction == "" {
			t.ReplayAction = mcpReplayAction(t.Name)
		}
	}
	return tools
}

// featureUploadPutGrant 是远程 MCP 新上传模式的实例功能开关（默认关闭）。
const featureUploadPutGrant = "upload_put_grant"
const featureManualReview = "manual_review"

// ToolAccess 用工具描述符与同一份角色/scope/注册客户端事实判定入口。
// 返回 Allowed=false 表示角色或功能拒绝（业务 isError，不发 OAuth challenge）；
// Visible=false 且 Requestable=true 表示仅缺可补授 scope（403 insufficient_scope）。
func (s *Server) ToolAccess(ctx context.Context, actor *auth.Actor, tool *mcp.Tool) mcp.Access {
	if actor == nil {
		return mcp.Access{Reason: "缺少已认证的调用者"}
	}
	if actor.Delegated() {
		if !mcp.DelegationTool(tool) || !actor.HasScope(auth.ScopeRead) {
			return mcp.Access{Reason: "超出只读委托范围"}
		}
		return mcp.Access{Allowed: true, Visible: true}
	}
	if tool.Scope == auth.ScopeAdmin && !actor.IsAdmin() {
		return mcp.Access{Reason: "该工具需要管理员角色；重新授权不会改变结果"}
	}
	if tool.Feature == featureUploadPutGrant && (s.Cfg == nil || !s.Cfg.UploadPutGrantEnabled) {
		return mcp.Access{Reason: "实例尚未启用新上传模式（put_grant）；不能通过重新授权获得"}
	}
	if tool.Feature == featureManualReview && (s.Cfg == nil || !s.manualApprovalsEnabled()) {
		disabled := errManualModeDisabled()
		return mcp.Access{DeniedCode: disabled.Code, Reason: disabled.Message}
	}
	if actor.HasScope(tool.Scope) {
		return mcp.Access{Visible: true, Allowed: true}
	}
	requestable := false
	if s.Auth != nil {
		scopes := mcp.CachedRequestableScopes(ctx, func() ([]string, error) {
			return s.Auth.RequestableScopes(ctx, actor)
		})
		for _, sc := range scopes {
			if sc == tool.Scope {
				requestable = true
				break
			}
		}
	}
	return mcp.Access{Allowed: true, Requestable: requestable, Reason: "当前授权缺少作用域 " + tool.Scope}
}

// CallTool 是 MCP 后端入口：复用 HTTP handler 的权限、校验、审计与响应形状。
func (s *Server) CallTool(r *http.Request, actor *auth.Actor, tool *mcp.Tool, args json.RawMessage, idemKey string) (map[string]any, *mcp.ToolError) {
	if actor.Delegated() {
		if idemKey != "" || !s.ToolAccess(r.Context(), actor, tool).Visible {
			return nil, toolErr("forbidden", "超出只读委托范围", nil)
		}
		return s.delegatedRead(r.Context(), actor, tool.Name, args)
	}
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
	name := tool.Name
	if idemKey != "" && tool.Sensitive {
		return nil, badToolArgs("该工具每次签发新的敏感凭据，不支持幂等键，也不参与通用结果重放")
	}
	if (name == "yaji_start_task" || name == "yaji_advance_task" || name == "yaji_manage_topic_issue") && len(strings.TrimSpace(idemKey)) < 8 {
		return nil, badToolArgs("此操作需提供 8–128 字节的幂等键")
	}
	canonical, _ := json.Marshal(argMap)
	ctx := context.WithValue(r.Context(), agentToolContextKey{}, true)
	if tool.ReadOnly {
		// 保留操作审计。查询总是重读当前事实，不写入或重放幂等快照，也不触发写后处理。
		_, result, te := s.executeTool(r.WithContext(ctx), actor, name, canonical)
		return result, te
	}
	// A successful receipt can be read back after the client opts into stricter
	// requests. Check the header only for new execution, as on the HTTP path.
	executeWrite := func(innerCtx context.Context) (int, map[string]any, *mcp.ToolError) {
		if err := checkToolSnapshotRequirement(r, name, argMap); err != nil {
			return err.HTTPStatus, nil, &mcp.ToolError{Code: err.Code, Message: err.Message, Details: err.Details, NextSteps: []string{err.Message}}
		}
		return s.executeTool(r.WithContext(innerCtx), actor, name, canonical)
	}
	if idemKey == "" {
		innerCtx, hooks := withUploadCleanupHooks(ctx)
		status, result, te := executeWrite(innerCtx)
		if te == nil && status >= 200 && status < 300 {
			s.runUploadCleanupHooks(hooks)
			_, _, _ = notifications.Dispatch(context.WithoutCancel(r.Context()), s.Store, 50)
		}
		return result, te
	}
	if len(idemKey) < 8 || len(idemKey) > 128 {
		return nil, badToolArgs("idempotency_key 长度必须为 8–128")
	}
	sum := sha256.Sum256(canonical)
	req := idemRequest{"user:" + actor.User.ID, "mcp:" + name, idemKey, hex.EncodeToString(sum[:])}
	var result map[string]any
	var te *mcp.ToolError
	var uploadHooks *uploadCleanupHooks
	replay, err := s.runIdempotent(ctx, req, func(ctx context.Context) (int, string, string, string) {
		var status int
		innerCtx, hooks := withUploadCleanupHooks(ctx)
		uploadHooks = hooks
		status, result, te = executeWrite(innerCtx)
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
	// 幂等事务已成功提交（无 err）；此时才允许删除已消费上传的 S3 对象与派发通知。
	s.runUploadCleanupHooks(uploadHooks)
	_, _, _ = notifications.Dispatch(context.WithoutCancel(r.Context()), s.Store, 50)
	if replay != nil {
		// P1-13：MCP 幂等重放同样先按当前角色/作品/版本状态重新授权。
		if gerr := s.mcpReplayGuard(r, actor, name, canonical, *replay.Body); gerr != nil {
			return nil, gerr
		}
		if err := json.Unmarshal([]byte(*replay.Body), &result); err != nil {
			return nil, toolErr("internal", "幂等结果损坏", nil)
		}
		// replayIssueMCPTarget already checked the exact deletion receipt.
		// Its tombstone deliberately fails the ordinary Issue read check.
		deletedIssue := name == "yaji_manage_issue" && string(argMap["deleted"]) == "true"
		if !deletedIssue && !s.canDiscloseResultRefs(r.Context(), actor, result) {
			return nil, toolErr("not_found", "原操作目标已不可见，不能重放旧结果", errorNextSteps("not_found"))
		}
		if isErr, _ := result["__toolError"].(bool); isErr {
			return nil, toolErrorFromStored(result)
		}
		if name == "yaji_advance_task" || name == "yaji_start_task" {
			obj, _ := result["object"].(map[string]any)
			task, err := db.One[agentTask](ctx, s.Store, `select * from agent_tasks where actor_id=$1 and id=$2`, actor.ID(), mapString(obj, "taskId"))
			if err != nil {
				return nil, toolErr("not_found", "原任务已不可见", nil)
			}
			taskReq := r.WithContext(context.WithValue(ctx, actorCtxKey{}, actor))
			w, v, err := s.taskTarget(taskReq, actor, task)
			if err != nil {
				return nil, toolErr("not_found", "原任务目标已不可见", nil)
			}
			// The receipt belongs to the original step. Never substitute a new
			// decision or replay a preview whose public destinations have changed.
			if preview, ok := obj["preview"].(map[string]any); ok {
				target := task.target(mapString(preview, "action"))
				if obj["revision"] != float64(task.Revision) || s.checkActionSnapshot(taskReq, target, mustJSON(preview["snapshot"])) != nil {
					delete(obj, "preview")
					result["nextSteps"] = []string{"原任务预览已失效，请用 yaji_get_task 重新核对当前步骤和影响。"}
				}
			}
			if !access.ExposeVersion(w, v) {
				links, _ := result["links"].(map[string]any)
				delete(links, "public")
				obj["publiclyVisible"] = false
			}
		} else if name == "yaji_set_work_visibility" {
			obj, _ := result["object"].(map[string]any)
			links, _ := result["links"].(map[string]any)
			if links["public"] != nil {
				if w, err := s.getWork(ctx, mapString(obj, "id")); err != nil || !access.PubliclyVisible(w) {
					delete(links, "public")
				}
			}
		}
		result["idempotentReplayed"] = true
		return result, nil
	}
	return result, te
}

// mcpReplayGuard 在 MCP 幂等重放前重新校验“当前”角色与目标独立性（A-07 lead 裁决）。
//
// 同 actor/key/body 首次成功后的重放：动作自身终态（已归档/已下架/已撤回/已隔离/
// 已处理申诉）允许回放首次结果；只有独立越权变化（失权/转移/删除/scope 撤销/票据撤销）
// 才按当前权限拒绝，且不回放敏感载荷。不同请求体已由 request hash 返回 409。
func (s *Server) mcpReplayGuard(r *http.Request, actor *auth.Actor, name string, canonical []byte, replayBody string) *mcp.ToolError {
	var args map[string]any
	_ = json.Unmarshal(canonical, &args)
	workID, _ := args["workId"].(string)
	versionID, _ := args["versionId"].(string)
	scope := auth.ScopePublish
	action := "write"
	for _, tool := range s.Tools() {
		if tool.Name == name {
			scope = tool.Scope
			action = tool.ReplayAction
			break
		}
	}
	if scope == auth.ScopeAdmin {
		if actor == nil || !actor.IsAdmin() || !actor.HasScope(auth.ScopeAdmin) {
			return toolErr("forbidden", "重放该管理员操作需要 yaji:admin 权限", errorNextSteps("forbidden"))
		}
		if name == "yaji_admin_decide_report" {
			reportID, _ := args["reportId"].(string)
			return s.replayReportGuardMCP(r.Context(), r, actor, reportID)
		}
		if name == "yaji_decide_appeal" {
			if appealID, _ := args["appealId"].(string); appealID != "" {
				var status string
				if err := s.Store.QueryRow(r.Context(), `select status from work_appeals where id=$1`, appealID).Scan(&status); err != nil {
					return toolErr("not_found", "申诉不存在（目标已删除）", errorNextSteps("not_found"))
				}
				if status != "open" && status != "accepted" && status != "rejected" {
					return toolErr(workstate.CodeInvalidState, "申诉状态已发生独立变化，不能重放旧结果", errorNextSteps(workstate.CodeInvalidState))
				}
			}
		}
		if workID == "" {
			return nil
		}
		if _, err := s.getWork(r.Context(), workID); err != nil {
			return toolErr("not_found", "作品不存在（目标已删除）", errorNextSteps("not_found"))
		}
		return nil // 管理员动作自身终态允许回放；存在性已复核。
	}
	if actor == nil {
		return toolErr("unauthorized", "重放写请求需要有效身份", errorNextSteps("unauthorized"))
	}
	// /mcp 由 MCP handler 自行验票，actor 只显式传给 CallTool，不经过 authMiddleware
	// 的 actorCtxKey 注入；重放守卫内的 issue 目标复核（replayIssueTarget /
	// replayIssueScopeError）仍通过 s.actor(r) 读取身份。这里把已认证 actor 放回
	// 请求上下文，否则 MCP 同键重放会被误判为匿名（unauthorized）。
	r = r.WithContext(context.WithValue(r.Context(), actorCtxKey{}, actor))
	if !actor.HasScope(scope) {
		return toolErr("forbidden", "当前授权缺少重放该操作所需 scope："+scope, errorNextSteps("forbidden"))
	}
	if name == "yaji_create_topic" || name == "yaji_reply_to_topic" || name == "yaji_manage_topic_issue" {
		return s.mcpReplayTopicGuard(r, canonical, replayBody)
	}
	if workID == "" {
		if name == "yaji_create_issue" || name == "yaji_comment_issue" || name == "yaji_update_issue" ||
			name == "yaji_manage_issue" || name == "yaji_manage_issue_labels" {
			return s.replayIssueMCPTarget(r.Context(), r, actor, name, args, replayBody)
		}
		return nil
	}
	work, err := s.getWork(r.Context(), workID)
	if err != nil {
		return toolErr("not_found", "作品不存在（目标已删除）", errorNextSteps("not_found"))
	}
	// 架构收敛：重放授权/生命周期统一由 policy 判定，不再本地比较 visibility/moderation/archived。
	wf := access.Work(work)
	pv := access.FromActor(actor)
	if action == "pick" && actor.ID() != work.OwnerID {
		return toolErr("forbidden", "只能选择自己的代表作", errorNextSteps("forbidden"))
	}
	if action == "fork" && !access.AllowsFork(work) {
		return toolErr("not_found", "作品不可复制", errorNextSteps("not_found"))
	}
	if replayNeedsPublish(action) {
		d := policy.EvaluateWork(pv, wf, policy.ActionWritePublish)
		if !d.Allowed {
			// 动作自身终态例外：归档/解档在归档态、申诉提交在下架态仍可回放首次成功。
			ownTerminal := ((action == "archive" || action == "unarchive") && d.ErrorCode == workstate.CodeWorkArchived) ||
				(action == "submit_appeal" && d.ErrorCode == workstate.CodeWorkTakenDown)
			if !ownTerminal {
				return toolErr(d.ErrorCode, d.Message, errorNextSteps(d.ErrorCode))
			}
		}
	} else {
		d := policy.EvaluateWork(pv, wf, policy.ActionReadMetadata)
		if !d.Allowed {
			return toolErr(d.ErrorCode, d.Message, errorNextSteps(d.ErrorCode))
		}
	}
	if name == "yaji_record_version_evidence" || name == "yaji_create_issue" || name == "yaji_comment_issue" || name == "yaji_update_issue" ||
		name == "yaji_manage_issue" || name == "yaji_manage_issue_labels" {
		if gerr := s.replayIssueMCPTarget(r.Context(), r, actor, name, args, replayBody); gerr != nil {
			return gerr
		}
	}
	if versionID == "" {
		return nil
	}
	version, verr := s.getVersionInWork(r.Context(), workID, versionID)
	if verr != nil {
		return toolErr(workstate.CodeVersionNotFound, "指定版本不存在（目标已删除）", errorNextSteps(workstate.CodeVersionNotFound))
	}
	if version.Status == workstate.VersionWithdrawn && action != "withdraw_version" {
		return toolErr(workstate.CodeVersionNotFound, "版本已撤回，不能重放旧的成功结果", errorNextSteps(workstate.CodeVersionNotFound))
	}
	if version.Status == workstate.VersionQuarantined && action != "admin_takedown_version" {
		return toolErr(workstate.CodeVersionNotFound, "版本已隔离，不能重放旧的成功结果", errorNextSteps(workstate.CodeVersionNotFound))
	}
	// 票据撤销另判：下载/预览票重放按当前分发/预览资格判断，撤销后不得回放旧 URL。
	if action == "download_ticket" || action == "preview_ticket" {
		var d policy.Decision
		if action == "preview_ticket" {
			d = policy.EvaluatePreview(pv, wf, access.Version(version))
		} else {
			d = policy.EvaluateBytesTicket(pv, wf, access.Version(version))
		}
		if !d.Allowed {
			return toolErr(d.ErrorCode, "票据授权已撤销，不能重放旧下载/预览结果", errorNextSteps(d.ErrorCode))
		}
	}
	return nil
}

// mcpReplayAction 把工具名归一化为 A-07 的“动作自身终态”分类。
func mcpReplayAction(name string) string {
	switch name {
	case "yaji_archive_work":
		return "archive"
	case "yaji_unarchive_work":
		return "unarchive"
	case "yaji_publish_version":
		return "publish_version"
	case "yaji_withdraw_version":
		return "withdraw_version"
	case "yaji_admin_takedown_version":
		return "admin_takedown_version"
	case "yaji_admin_restore_version":
		return "admin_restore_version"
	case "yaji_submit_appeal":
		return "submit_appeal"
	case "yaji_create_download_ticket":
		return "download_ticket"
	case "yaji_create_preview_ticket":
		return "preview_ticket"
	case "yaji_bookmark_work":
		return "bookmark"
	case "yaji_like_work":
		return "like"
	case "yaji_set_representative_work":
		return "pick"
	case "yaji_fork_version":
		return "fork"
	case "yaji_follow_user":
		return "follow"
	case "yaji_submit_report", "yaji_create_issue", "yaji_comment_issue", "yaji_update_issue":
		// P2 反馈类写动作：非 owner-only，重放按作品可读性判定。
		return "feedback"
	default:
		return "write"
	}
}

// resolveMCPPackageWork 按 @owner/slug 解析作品；A-08：支持 work_slug_aliases 别名，
// 但墓碑期/已删除作品必须 404，不得解析到新 work（同名重建由 A-05 的 claim 锁阻止）。
func (s *Server) resolveMCPPackageWork(ctx context.Context, ref *packages.PackageRef) (*model.Work, *mcp.ToolError) {
	work, err := db.One[model.Work](ctx, s.Store, `select w.* from works w join users u on u.id=w.owner_id
		where lower(u.username)=lower($1) and lower(w.slug)=lower($2)`, ref.Owner, ref.Slug)
	if err == nil {
		return work, nil
	}
	alias, aerr := db.One[model.WorkSlugAlias](ctx, s.Store, `select * from work_slug_aliases
		where lower(old_slug)=lower($1) and expires_at > now() and owner_id in
			(select id from users where lower(username)=lower($2))`, ref.Slug, ref.Owner)
	if aerr == nil {
		work, werr := db.One[model.Work](ctx, s.Store, `select * from works where id=$1`, alias.WorkID)
		if werr == nil {
			return work, nil
		}
	}
	return nil, toolErr("not_found", "包不存在或别名已过期（墓碑期旧包引用不换包）", errorNextSteps("not_found"))
}

// mcpDefaultVersionReason 区分空 default 的原因（A-08）。
func (s *Server) mcpDefaultVersionReason(ctx context.Context, workID string) string {
	var published, stable int
	if err := s.Store.QueryRow(ctx, `select
		count(*) filter (where status='published'),
		count(*) filter (where status='published' and not prerelease)
		from work_versions where work_id=$1`, workID).Scan(&published, &stable); err != nil {
		return "unknown"
	}
	switch {
	case published == 0:
		return "no_published_version"
	case stable == 0:
		return "prerelease_only"
	default:
		// 有正式版但 default 指针为空/悬空：服务端尚未重算或指针不可用。
		return "default_unrecomputed"
	}
}

type agentToolContextKey struct{}

func (s *Server) executeTool(r *http.Request, actor *auth.Actor, name string, canonical []byte) (int, map[string]any, *mcp.ToolError) {
	if actor.Delegated() {
		return 403, nil, toolErr("forbidden", "只读委托禁止通用工具执行", nil)
	}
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
	objectID := toolObjectID(name, body)
	status := toolStatus(name, body)
	next := toolNextSteps(name, status)
	if body != nil {
		if v, ok := body["nextSteps"].([]any); ok && len(v) > 0 {
			next = make([]string, 0, len(v))
			for _, item := range v {
				if text, ok := item.(string); ok && text != "" {
					next = append(next, text)
				}
			}
		} else if v, ok := body["nextSteps"].([]string); ok && len(v) > 0 {
			next = v
		}
	}
	result := map[string]any{
		"object": body, "objectId": objectID, "status": status, "nextSteps": next,
		"operationId": opID,
	}
	if links := s.toolLinks(body); len(links) > 0 {
		result["links"] = links
	}
	summary := map[string]any{"objectId": objectID, "status": status}
	if name == "yaji_manage_topic_issue" || (name == "yaji_manage_issue" && body["deleted"] == true) {
		summary = opResultFrom(req).data
	}
	s.finishToolOperation(ctx, opID, "succeeded", summary, nil)
	return statusCode, result, nil
}

type inlineVersionFile struct {
	Path     string `json:"path"`
	Content  string `json:"content"`
	Encoding string `json:"encoding"`
}

// parseInlineVersionFiles 校验 files 数组的外形；内容/路径/大小在 zip 构造时再校验。
func parseInlineVersionFiles(raw json.RawMessage) ([]inlineVersionFile, error) {
	var files []inlineVersionFile
	if err := json.Unmarshal(raw, &files); err != nil {
		return nil, errors.New("files 必须是 {path,content,encoding?} 对象数组")
	}
	if len(files) == 0 {
		return nil, errors.New("files 不能为空；大包请改用 uploadId")
	}
	if len(files) > 100 {
		return nil, errors.New("files 最多 100 个文件")
	}
	return files, nil
}

// inlineVersionFilesZip 把内联文件打成 ZIP，交给同一 create_version 管线分析。
// 上限 4 MiB（解码后总量）是 MCP 参数可控性上限；更大的包必须走 uploadId。
func inlineVersionFilesZip(files []inlineVersionFile) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	seen := map[string]bool{}
	total := 0
	for _, f := range files {
		name := strings.TrimSpace(strings.ReplaceAll(f.Path, "\\", "/"))
		if name == "" || strings.HasPrefix(name, "/") || strings.ContainsRune(name, 0) || (len(name) >= 2 && name[1] == ':') {
			return nil, fmt.Errorf("文件路径必须是非空相对路径：%q", f.Path)
		}
		cleaned := path.Clean(name)
		if cleaned != name || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
			return nil, fmt.Errorf("文件路径必须是规范化的相对路径（不得含 .. 或重复分隔符）：%q", f.Path)
		}
		if seen[cleaned] {
			return nil, fmt.Errorf("文件路径重复：%s", cleaned)
		}
		seen[cleaned] = true
		var data []byte
		switch strings.ToLower(strings.TrimSpace(f.Encoding)) {
		case "", "utf8":
			data = []byte(f.Content)
		case "base64":
			decoded, derr := base64.StdEncoding.DecodeString(f.Content)
			if derr != nil {
				return nil, fmt.Errorf("文件 %s 的 base64 内容不合法", cleaned)
			}
			data = decoded
		default:
			return nil, fmt.Errorf("文件 %s 的 encoding 只能是 utf8 或 base64", cleaned)
		}
		total += len(data)
		if total > 4<<20 {
			return nil, fmt.Errorf("内联文件总解码大小超过 4 MiB；请改用 uploadId 上传大包")
		}
		header := &zip.FileHeader{Name: cleaned, Method: zip.Deflate}
		header.SetMode(0o644)
		writer, werr := zw.CreateHeader(header)
		if werr != nil {
			return nil, werr
		}
		if _, werr := writer.Write(data); werr != nil {
			return nil, werr
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func mapString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	value, _ := m[key].(string)
	return value
}

// toolLinks returns safe, human-facing Web links for the object touched by a
// write/read tool. It never includes tickets or credentials.
func (s *Server) toolLinks(body map[string]any) map[string]string {
	if body == nil || s.Cfg == nil || strings.TrimSpace(s.Cfg.PublicOrigin) == "" {
		return nil
	}
	origin := strings.TrimRight(s.Cfg.PublicOrigin, "/")
	workID, versionID := "", ""
	workPublic := false
	versionPublished := false
	if work, ok := body["work"].(map[string]any); ok {
		workID = mapString(work, "id")
		workPublic = mapString(work, "visibility") == "public"
	}
	if version, ok := body["version"].(map[string]any); ok {
		if versionID == "" {
			versionID = mapString(version, "id")
		}
		if workID == "" {
			workID = mapString(version, "workId")
		}
		versionPublished = mapString(version, "status") == "published"
	}
	if workID == "" {
		workID = mapString(body, "workId")
	}
	if versionID == "" {
		versionID = mapString(body, "versionId")
	}
	if versionID == "" && isVersionID(mapString(body, "id")) {
		versionID = mapString(body, "id")
	}
	if workID == "" && mapString(body, "title") != "" && mapString(body, "id") != "" {
		workID = mapString(body, "id")
		versionID = ""
		workPublic = mapString(body, "visibility") == "public"
	}
	if workID == "" {
		return nil
	}
	link := origin + "/works/" + url.PathEscape(workID)
	if versionID != "" {
		link += "?version=" + url.QueryEscape(versionID)
	}
	links := map[string]string{"work": link}
	if workPublic && (versionID == "" || versionPublished) || (mapString(body, "taskId") != "" && body["publiclyVisible"] == true) {
		links["public"] = link
	}
	return links
}

func versionIDFromCreateResponse(body map[string]any) string {
	if body == nil {
		return ""
	}
	if version, ok := body["version"].(map[string]any); ok {
		if id, ok := version["id"].(string); ok {
			return id
		}
	}
	if id, ok := body["versionId"].(string); ok {
		return id
	}
	return ""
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
	case "target_changed":
		return []string{"重新读取任务或调用 yaji_preview_action，核对影响后再决定"}
	case "version_conflict":
		return []string{"使用新的 semver 或查询已有版本；已发布内容不可覆盖"}
	case "invalid_fixed_version":
		return []string{"选择同作品、已发布、发布时间晚于被反馈版本的修复版"}
	case "approval_required", "pending_approval":
		return []string{"等待独立管理员经已验证渠道批准", "发起人用 yaji_get_approval 查询；没有可信渠道时保持 pending"}
	case "approval_cancelled", "approval_expired", "approval_denied", "approval_consumed", "stale":
		return []string{"该审批不可复用；需要时重新发起申请并获取新的 approvalId", "用 yaji_get_approval 确认当前状态"}
	case "idempotency_conflict":
		return []string{"仅用原参数和原键恢复。先核对原操作，只有明确委托的新动作才换键"}
	case "outcome_unknown":
		return []string{"用 originalOperationId 查原操作及审计；未核对前不要换键或重新提交"}
	case "processing":
		return []string{"相同幂等键正在处理中，稍后重试；不要更换参数或 key"}
	case "invalid_files", "files_too_large":
		return []string{"检查 files 的 path/encoding/大小（总解码 ≤4 MiB、≤100 文件、无 ..）", "大包/二进制改用 yaji_create_upload 取得 uploadId"}
	case "version_not_draft":
		return []string{"只有 ready 草稿可以删除/编辑；已发布版本只能撤回或创建修正版", "用 yaji_list_versions 确认版本状态"}
	case "upload_incomplete":
		return []string{"查询上传状态的 receivedParts/missingParts，补齐缺片后重新 complete", "缺片或状态不对的上传不能用于创建版本"}
	case "upload_part_mismatch":
		return []string{"核对分片大小（非末片=partSize，末片=剩余大小）与 X-Part-Sha256 后重传该片", "整包摘要必须与创建上传任务时声明一致"}
	case "upload_expired", "upload_not_ready", "upload_not_pending":
		return []string{"重新创建上传任务并完成 PUT 后再创建版本；过期会话不能被唤醒"}
	case "git_host_not_allowed", "insecure_git_url", "forbidden_git_scheme":
		return []string{"管理员在 YAJI_GIT_ALLOWED_HOSTS / 安全策略中放行来源；不要改用未授权来源"}
	}
	if steps := P3ErrorNextSteps(code); len(steps) > 0 {
		return steps
	}
	if steps := TopicErrorNextSteps(code); len(steps) > 0 {
		return steps
	}
	if steps := P2ErrorNextSteps(code); len(steps) > 0 {
		return steps
	}
	if steps := P1ErrorNextSteps(code); len(steps) > 0 {
		return steps
	}
	return []string{"读取错误 message 与 details；必要时由管理员查询审计与操作记录"}
}

// parseMCPPackageRef 解析 MCP 工具的包引用 @owner/slug[@versionOrTag]。
// owner/slug 大小写不敏感（归一为小写）；selector 可为 SemVer/latest/next，空表示默认版本。
func parseMCPPackageRef(raw string) (owner, slug, selector string, ok bool) {
	ref := strings.TrimSpace(raw)
	ref = strings.TrimPrefix(ref, "@")
	parts := strings.SplitN(ref, "/", 2)
	if len(parts) != 2 {
		return "", "", "", false
	}
	owner = strings.ToLower(strings.TrimSpace(parts[0]))
	rest := strings.TrimSpace(parts[1])
	if i := strings.LastIndex(rest, "@"); i >= 0 {
		slug = strings.ToLower(strings.TrimSpace(rest[:i]))
		selector = strings.TrimSpace(rest[i+1:])
	} else {
		slug = strings.ToLower(rest)
	}
	if owner == "" || slug == "" {
		return "", "", "", false
	}
	return owner, slug, selector, true
}

// searchWorksQuery 把 yaji_search_works 的参数映射为 /api/works 查询串。
// limit 在 inputSchema 中是 JSON 整数：必须按数字读取。按字符串读取会把
// 客户端显式 limit 静默丢弃，使返回数量与请求不一致（历史缺陷）。
func searchWorksQuery(a map[string]json.RawMessage) url.Values {
	q := url.Values{}
	str := func(param string) {
		raw, ok := a[param]
		if !ok {
			return
		}
		// Preserve an explicitly empty creation enum for validation by the
		// shared handler. Optional null still means omitted.
		var s *string
		if json.Unmarshal(raw, &s) != nil || s == nil || (*s == "" && param != "creation") {
			return
		}
		q.Set(param, *s)
	}
	for _, param := range []string{"q", "kind", "environment", "sort", "cursor", "creation"} {
		str(param)
	}
	if raw, ok := a["tags"]; ok {
		var tags []string
		if json.Unmarshal(raw, &tags) == nil && len(tags) > 0 {
			q.Set("tags", strings.Join(tags, ","))
		}
	}
	if raw, ok := a["limit"]; ok && strings.TrimSpace(string(raw)) != "null" {
		var n int64
		if json.Unmarshal(raw, &n) == nil {
			// 越界值也原样交给业务层，由 /api/works 的 QueryInt 返回 invalid，
			// 不在传输层静默改写为默认值。
			q.Set("limit", strconv.FormatInt(n, 10))
		}
	}
	return q
}

// dispatchTool 将 MCP 工具映射为同一业务 handler 的内部调用。
func (s *Server) dispatchTool(r *http.Request, actor *auth.Actor, name string, args json.RawMessage) (int, map[string]any, *mcp.ToolError) {
	if actor.Delegated() {
		return 403, nil, toolErr("forbidden", "只读委托禁止通用工具分派", nil)
	}
	switch name {
	case "yaji_preview_action":
		var t actionTarget
		if json.Unmarshal(args, &t) != nil || t.WorkID == "" || t.VersionID == "" {
			return 0, nil, badToolArgs("预览需要作品和固定版")
		}
		q := url.Values{"action": {t.Action}}
		if t.Number != nil {
			q.Set("number", strconv.Itoa(*t.Number))
		}
		return s.internalCall(r, "GET", "/api/works/"+url.PathEscape(t.WorkID)+"/versions/"+url.PathEscape(t.VersionID)+"/action-preview?"+q.Encode(), nil, "")
	case "yaji_get_guide":
		return s.dispatchGuide(r.Context(), actor, args)
	case "yaji_start_task", "yaji_advance_task", "yaji_get_task":
		return s.dispatchTask(r, actor, name, args)
	}
	if isCreationQuery(name) {
		return s.dispatchCreation(r.Context(), actor, name, args)
	}
	// 话题工具（mcp_topics_tools.go）复用 HTTP 话题策略；handled=false 才继续分发。
	if status, body, terr, handled := s.DispatchTopicTool(r, actor, name, args); handled {
		return status, body, terr
	}
	// P3 工具（mcp_p3_tools.go）前置；handled=false 才落到 P2/P1 与旧工具 switch。
	if status, body, terr, handled := s.DispatchP3Tool(r, actor, name, args); handled {
		return status, body, terr
	}
	// P2 工具（mcp_p2_tools.go）其次；handled=false 才落到 P1 与旧工具 switch。
	if status, body, terr, handled := s.DispatchP2Tool(r, actor, name, args); handled {
		return status, body, terr
	}
	// P1 增量工具（mcp_p1_tools.go）其次；handled=false 才落到下面的旧工具 switch。
	if status, body, terr, handled := s.DispatchP1Tool(r, actor, name, args); handled {
		return status, body, terr
	}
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
	int64Value := func(m map[string]json.RawMessage, k string) int64 {
		raw, ok := m[k]
		if !ok || len(raw) == 0 || string(raw) == "null" {
			return 0
		}
		var v int64
		_ = json.Unmarshal(raw, &v)
		return v
	}
	boolValue := func(k string) bool {
		raw, ok := a[k]
		if !ok || len(raw) == 0 || string(raw) == "null" {
			return false
		}
		var v bool
		_ = json.Unmarshal(raw, &v)
		return v
	}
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
	case "yaji_get_creator_impact":
		values := url.Values{}
		for _, field := range []string{"workId", "range"} {
			if has(field) {
				values.Set(field, get(field))
			}
		}
		if has("page") {
			values.Set("page", strconv.FormatInt(int64Value(a, "page"), 10))
		}
		status, body, err := do("GET", "/api/me/impact?"+values.Encode(), nil, "")
		// The source picker belongs to the Web view. Keep the tool response bounded.
		delete(body, "sources")
		return status, body, err
	case "yaji_get_exhibition":
		user := get("userId")
		if user == "" {
			user = actor.ID()
		}
		return do("GET", "/api/users/"+url.PathEscape(user)+"/exhibition", nil, "")
	case "yaji_edit_exhibition", "yaji_set_curation":
		if !boolValue("confirmed") {
			return 0, nil, badToolArgs("需要本人明确确认展示内容")
		}
		delete(a, "confirmed")
		delete(a, "idempotency_key")
		if name == "yaji_edit_exhibition" {
			return do("PATCH", "/api/me/exhibition", a, "")
		}
		version := get("versionId")
		delete(a, "versionId")
		return do("PUT", "/api/me/curations/"+url.PathEscape(version), a, "")
	case "yaji_get_gallery":
		path := "/api/gallery"
		if id := get("versionId"); id != "" {
			if boolValue("personal") {
				return 0, nil, badToolArgs("不能同时指定 versionId 和 personal=true")
			}
			path += "?view=related&versionId=" + url.QueryEscape(id)
		} else if boolValue("personal") {
			path += "?view=personal"
		}
		return do("GET", path, nil, "")
	case "yaji_set_representative_work":
		return do("PUT", "/api/works/"+url.PathEscape(get("workId"))+"/versions/"+url.PathEscape(get("versionId"))+"/pick", map[string]any{"enabled": boolValue("enabled")}, "")
	case "yaji_search_works":
		return do("GET", "/api/works?"+searchWorksQuery(a).Encode(), nil, "")
	case "yaji_get_work":
		workID := get("workId")
		version := get("version")
		if workID == "" {
			rawRef := get("packageRef")
			if rawRef == "" {
				return 0, nil, badToolArgs("必须提供 workId 或 packageRef")
			}
			// A-08：统一 ParsePackageRef，支持 @owner/slug、@latest/@next、精确 build 与别名。
			ref, perr := packages.ParsePackageRef(rawRef)
			if perr != nil {
				return 0, nil, badToolArgs("packageRef 不合法：" + perr.Error())
			}
			work, werr := s.resolveMCPPackageWork(r.Context(), ref)
			if werr != nil {
				return 0, nil, werr
			}
			workID = work.ID
			if version == "" {
				versions, verr := db.All[model.WorkVersion](r.Context(), s.Store,
					`select * from work_versions where work_id=$1`, work.ID)
				if verr != nil {
					return 0, nil, toolErr("internal", "读取版本失败", errorNextSteps("internal"))
				}
				selected, serr := packages.SelectVersion(versions, work.DefaultVersionID, ref.Selector)
				if serr != nil {
					code := "version_not_found"
					if ve, ok := serr.(*packages.VersionError); ok && ve.Code != "" {
						code = ve.Code
					}
					// A-08：@latest/空选择器在“无默认正式版”时仍返回作品元数据 + defaultVersionReason，
					// 让 Agent 区分“已重算为空/仅预发布”；显式 @next/精确版解析失败仍报对应错误。
					if code != "no_stable_version" || (ref.Selector != "latest" && ref.Selector != "") {
						return 0, nil, toolErr(code, "包引用无法解析到可读版本："+serr.Error(), errorNextSteps(code))
					}
				} else {
					version = selected.ID
				}
			}
		}
		path := "/api/works/" + url.PathEscape(workID)
		if version != "" {
			path += "?version=" + url.QueryEscape(version)
		}
		status, body, terr := do("GET", path, nil, "")
		// A-08：空 default 不应只给 null；区分“无已发布版本/仅预发布/指针不可用”，
		// 让 Agent 能判断是已重算为空还是数据尚未重算。
		if terr == nil && status == http.StatusOK && body != nil {
			if v, ok := body["version"]; !ok || v == nil {
				body["defaultVersionReason"] = s.mcpDefaultVersionReason(r.Context(), workID)
			}
			if boolValue("includeVersions") {
				lstatus, lbody, lerr := do("GET", "/api/works/"+url.PathEscape(workID)+"/versions", nil, "")
				if lerr == nil && lstatus == http.StatusOK {
					items, _ := lbody["items"].([]any)
					body["versions"] = items
					if v, ok := lbody["nextSemver"]; ok {
						body["nextSemver"] = v
					}
					published, draft := 0, 0
					for _, item := range items {
						if m, ok := item.(map[string]any); ok {
							switch m["status"] {
							case "published":
								published++
							case "ready":
								draft++
							}
						}
					}
					body["releaseState"] = map[string]any{
						"hasVersions": len(items) > 0, "hasPublished": published > 0, "hasDraft": draft > 0,
						"publishedCount": published, "draftCount": draft,
					}
				} else if lerr != nil {
					body["versionsError"] = lerr.Message
				}
			}
		}
		return status, body, terr
	case "yaji_get_version_quality":
		if err := required("workId", "versionId"); err != nil {
			return 0, nil, err
		}
		path := "/api/works/" + url.PathEscape(get("workId")) + "/versions/" + url.PathEscape(get("versionId")) + "/quality"
		if has("fromVersionId") {
			path += "?fromVersionId=" + url.QueryEscape(get("fromVersionId"))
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
	case "yaji_list_my_works":
		return do("GET", "/api/me/works?"+searchWorksQuery(a).Encode(), nil, "")
	case "yaji_like_work":
		if err := required("workId"); err != nil {
			return 0, nil, err
		}
		return do("POST", "/api/works/"+url.PathEscape(get("workId"))+"/likes", map[string]any{}, "")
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

	case "yaji_create_work":
		if err := required("title"); err != nil {
			return 0, nil, err
		}
		body := map[string]any{"title": get("title"), "summary": get("summary")}
		if v := get("kind"); v != "" {
			body["kind"] = v
		}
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
		if v := get("cover"); v != "" {
			body["cover"] = v
		}
		return do("POST", "/api/works", body, "")
	case "yaji_update_work":
		if err := required("workId"); err != nil {
			return 0, nil, err
		}
		body := map[string]any{}
		for _, k := range []string{"title", "summary", "cover"} {
			if v := get(k); v != "" {
				body[k] = v
			}
		}
		for _, k := range []string{"allowFork", "allowDownload"} {
			if raw, ok := a[k]; ok {
				var value bool
				if json.Unmarshal(raw, &value) != nil {
					return 0, nil, badToolArgs(k + " 必须是布尔值")
				}
				body[k] = value
			}
		}
		if raw, ok := a["tags"]; ok {
			var tags []string
			if json.Unmarshal(raw, &tags) != nil {
				return 0, nil, badToolArgs("tags 必须是字符串数组")
			}
			body["tags"] = tags
		}
		if len(body) == 0 {
			return 0, nil, badToolArgs("至少提供 title/summary/tags/cover/allowFork/allowDownload 之一")
		}
		return do("PATCH", "/api/works/"+url.PathEscape(get("workId")), body, "")
	case "yaji_set_work_cover":
		if err := required("workId", "versionId", "path", "sha256"); err != nil {
			return 0, nil, err
		}
		return s.setCoverFromVersion(r, actor, get("workId"), get("versionId"), get("path"), get("sha256"))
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
		body := map[string]any{"visibility": get("visibility")}
		if has("expectedSnapshot") || has("versionId") {
			if !has("expectedSnapshot") || get("versionId") == "" {
				return 0, nil, badToolArgs("公开预览需要同时传 versionId 和 expectedSnapshot")
			}
			body["expectedSnapshot"], body["versionId"] = a["expectedSnapshot"], get("versionId")
		}
		return do("PATCH", "/api/works/"+url.PathEscape(get("workId")), body, "")
	case "yaji_get_upload_status":
		if err := required("uploadId"); err != nil {
			return 0, nil, err
		}
		view, aerr := s.getUploadStatus(r, actor, get("uploadId"))
		if aerr != nil {
			return aerr.HTTPStatus, nil, toolErr(aerr.Code, aerr.Message, errorNextSteps(aerr.Code))
		}
		return http.StatusOK, view, nil
	case "yaji_issue_upload_grant":
		if err := required("uploadId"); err != nil {
			return 0, nil, err
		}
		var partNo int64
		if raw, ok := a["partNo"]; ok && len(raw) > 0 && string(raw) != "null" {
			if err := json.Unmarshal(raw, &partNo); err != nil || partNo < 1 {
				return 0, nil, badToolArgs("partNo 必须是从 1 开始的正整数")
			}
		}
		view, aerr := s.issueUploadGrant(r, actor, get("uploadId"), partNo, get("sha256"))
		if aerr != nil {
			return aerr.HTTPStatus, nil, toolErr(aerr.Code, aerr.Message, errorNextSteps(aerr.Code))
		}
		return http.StatusOK, view, nil
	case "yaji_create_upload":
		if err := required("filename", "sha256"); err != nil {
			return 0, nil, err
		}
		var size int64
		if err := json.Unmarshal(a["size"], &size); err != nil {
			return 0, nil, badToolArgs("size 必须是整数")
		}
		if strings.TrimSpace(get("transferMode")) == transferModePutGrant {
			upload, _, partCount, aerr := s.createUploadSession(r, actor, createUploadInput{
				Filename: get("filename"), Size: size, SHA256: get("sha256"), Mode: get("mode"),
				PartSize: int64Value(a, "partSize"), TransferMode: transferModePutGrant,
			})
			if aerr != nil {
				return aerr.HTTPStatus, nil, toolErr(aerr.Code, aerr.Message, errorNextSteps(aerr.Code))
			}
			view := map[string]any{
				"uploadId": upload.ID, "transferMode": transferModePutGrant, "mode": upload.Mode,
				"filename": upload.Filename, "size": upload.ExpectedSize, "sha256": upload.ExpectedSHA256,
				"partCount": partCount, "expiresAt": upload.ExpiresAt, "status": "awaiting_upload",
				"nextSteps": []string{
					"整包由受信宿主调用 yaji_issue_upload_grant(uploadId, sha256) 并 PUT 原始字节，票据不得交给模型",
					"分片由宿主逐片签发并上传，全部完成后调用 yaji_complete_upload",
					"完成后用 yaji_create_version(workId, semver, uploadId) 建草稿",
				},
			}
			if upload.PartSize != nil {
				view["partSize"] = *upload.PartSize
			}
			return http.StatusCreated, view, nil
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
		if upload, lerr := s.loadUploadOr404(r.Context(), get("uploadId")); lerr == nil && transferModeOf(upload) == transferModePutGrant {
			view, aerr := s.completePutGrantUpload(r, actor, upload.ID, get("sha256"), size)
			if aerr != nil {
				return aerr.HTTPStatus, nil, toolErr(aerr.Code, aerr.Message, errorNextSteps(aerr.Code))
			}
			return http.StatusOK, view, nil
		}
		return do("POST", "/api/transfers/uploads/"+url.PathEscape(get("uploadId"))+"/complete",
			map[string]any{"sha256": get("sha256"), "size": size}, "")
	case "yaji_create_version":
		if err := required("workId", "semver"); err != nil {
			return 0, nil, err
		}
		uploadID := strings.TrimSpace(get("uploadId"))
		rawFiles, hasFiles := a["files"]
		if uploadID != "" && hasFiles {
			return 0, nil, badToolArgs("files 与 uploadId 只能二选一：文本/小文件用 files，大包/二进制先 create_upload")
		}
		if uploadID == "" && !hasFiles {
			return 0, nil, badToolArgs("必须提供 files（内联文本/小文件）或 uploadId（已完成的传输）")
		}
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		fields := map[string]string{"semver": get("semver"), "notes": get("notes")}
		if uploadID != "" {
			fields["uploadId"] = uploadID
		}
		for _, k := range []string{"previewEntry", "prerelease", "license", "copyright", "requirements", "creation",
			"sourceProvider", "sourceUrl", "sourceRef", "sourceCommit", "sourcePath", "sourceAuthor", "sourceVisibility", "sourceRetrievedAt"} {
			if raw, ok := a[k]; ok && len(raw) > 0 && string(raw) != "null" {
				switch k {
				case "previewEntry", "sourceProvider", "sourceUrl", "sourceRef", "sourceCommit",
					"sourcePath", "sourceAuthor", "sourceVisibility", "sourceRetrievedAt":
					// JSON 字符串需要去掉外层引号；其它字段按 JSON 文本原样传给 HTTP 表单。
					var entry string
					if json.Unmarshal(raw, &entry) == nil {
						fields[k] = entry
					}
				case "prerelease":
					var flag bool
					if json.Unmarshal(raw, &flag) != nil {
						return 0, nil, badToolArgs("prerelease 必须是布尔值")
					}
					fields[k] = fmt.Sprint(flag)
				default:
					// license/copyright 等对象按 JSON 文本原样传给 HTTP 表单。
					fields[k] = string(raw)
				}
			}
		}
		if hasFiles {
			files, ferr := parseInlineVersionFiles(rawFiles)
			if ferr != nil {
				code := "invalid_files"
				if strings.Contains(ferr.Error(), "4 MiB") {
					code = "files_too_large"
				}
				return 0, nil, toolErr(code, ferr.Error(), []string{
					"修正 files 的 path/encoding/大小后重试；总解码大小 ≤4 MiB",
					"二进制或更大的包改用 yaji_create_upload 取得 uploadId，再调用本工具",
				})
			}
			zipBytes, zerr := inlineVersionFilesZip(files)
			if zerr != nil {
				code := "invalid_files"
				if strings.Contains(zerr.Error(), "4 MiB") {
					code = "files_too_large"
				}
				return 0, nil, toolErr(code, zerr.Error(), []string{"检查 files 后重试，或改用 uploadId 上传大包"})
			}
			part, perr := mw.CreateFormFile("artifact", "package.zip")
			if perr != nil {
				return 0, nil, toolErr("internal", "构造内联文件包失败", nil)
			}
			if _, werr := part.Write(zipBytes); werr != nil {
				return 0, nil, toolErr("internal", "写入内联文件包失败", nil)
			}
		}
		for k, v := range fields {
			_ = mw.WriteField(k, v)
		}
		_ = mw.Close()
		status, body, terr := do("POST", "/api/works/"+url.PathEscape(get("workId"))+"/versions", buf.Bytes(), mw.FormDataContentType())
		if terr != nil || status >= 400 {
			return status, body, terr
		}
		if boolValue("publish") {
			versionID := versionIDFromCreateResponse(body)
			if versionID != "" {
				pstatus, pbody, perr := do("POST", "/api/works/"+url.PathEscape(get("workId"))+"/versions/"+url.PathEscape(versionID)+"/publish", map[string]any{}, "")
				if perr == nil && pstatus == http.StatusOK {
					body["status"] = "published"
					body["published"] = true
					for _, k := range []string{"defaultVersionId", "latestVersionId"} {
						if v, ok := pbody[k]; ok {
							body[k] = v
						}
					}
					if v, ok := pbody["version"]; ok {
						body["version"] = v
					}
				} else {
					body["status"] = "ready"
					body["published"] = false
					code := "publish_failed"
					if perr != nil {
						code = perr.Code
						body["publishError"] = map[string]any{"code": perr.Code, "message": perr.Message, "details": perr.Details}
					} else if e, ok := pbody["error"].(map[string]any); ok {
						if c, ok := e["code"].(string); ok {
							code = c
						}
						body["publishError"] = e
					}
					if code == "license_conflict" || code == "legal_confirmation_required" {
						body["blockedReasons"] = []string{"license_confirmation"}
						body["nextSteps"] = []string{
							"版本已保存为 ready 草稿。修改协议用 yaji_update_version，作者本人明确确认后用 yaji_confirm_version_license 记录理由",
							"发版前重新用 yaji_preview_action 核对影响与委托，ready 表示尚未发布",
						}
					} else {
						body["blockedReasons"] = []string{code}
						body["nextSteps"] = []string{"版本已创建但未能自动发布。查看 publishError，重新用 yaji_preview_action 核对影响与委托"}
					}
				}
			}
		}
		return status, body, nil
	case "yaji_reissue_version":
		if err := required("workId", "versionId"); err != nil {
			return 0, nil, err
		}
		body := map[string]any{}
		for _, k := range []string{"semver", "notes", "licenseReason", "sourceProvider", "sourceUrl", "sourceRef",
			"sourceCommit", "sourcePath", "sourceAuthor", "sourceVisibility", "sourceRetrievedAt"} {
			if v := get(k); v != "" {
				body[k] = v
			}
		}
		for _, k := range []string{"license", "copyright"} {
			if raw, ok := a[k]; ok && len(raw) > 0 && string(raw) != "null" {
				body[k] = json.RawMessage(raw)
			}
		}
		if raw, ok := a["publish"]; ok {
			var b bool
			if json.Unmarshal(raw, &b) != nil {
				return 0, nil, badToolArgs("publish 必须是布尔值")
			}
			body["publish"] = b
		}
		return do("POST", "/api/works/"+url.PathEscape(get("workId"))+"/versions/"+url.PathEscape(get("versionId"))+"/reissue", body, "")
	case "yaji_update_version":
		if err := required("workId", "versionId"); err != nil {
			return 0, nil, err
		}
		body := map[string]any{}
		for _, k := range []string{"semver", "notes", "previewEntry", "sourceProvider", "sourceUrl", "sourceRef",
			"sourceCommit", "sourcePath", "sourceAuthor", "sourceVisibility", "sourceRetrievedAt"} {
			if v := get(k); v != "" {
				body[k] = v
			}
		}
		for _, k := range []string{"license", "copyright"} {
			if raw, ok := a[k]; ok && len(raw) > 0 && string(raw) != "null" {
				body[k] = json.RawMessage(raw)
			}
		}
		if raw, ok := a["prerelease"]; ok {
			var b bool
			if json.Unmarshal(raw, &b) != nil {
				return 0, nil, badToolArgs("prerelease 必须是布尔值")
			}
			body["prerelease"] = b
		}
		if len(body) == 0 {
			return 0, nil, badToolArgs("至少提供一个要更新的字段")
		}
		return do("PATCH", "/api/works/"+url.PathEscape(get("workId"))+"/versions/"+url.PathEscape(get("versionId")), body, "")
	case "yaji_delete_version":
		if err := required("workId", "versionId"); err != nil {
			return 0, nil, err
		}
		return do("DELETE", "/api/works/"+url.PathEscape(get("workId"))+"/versions/"+url.PathEscape(get("versionId")), nil, "")
	case "yaji_confirm_version_license":
		if err := required("workId", "versionId", "reason"); err != nil {
			return 0, nil, err
		}
		return do("POST", "/api/works/"+url.PathEscape(get("workId"))+"/versions/"+url.PathEscape(get("versionId"))+"/license-confirmation",
			map[string]any{"reason": get("reason")}, "")
	case "yaji_publish_version":
		if err := required("workId", "versionId"); err != nil {
			return 0, nil, err
		}
		body := map[string]any{}
		if has("expectedSnapshot") {
			body["expectedSnapshot"] = a["expectedSnapshot"]
		}
		return do("POST", "/api/works/"+url.PathEscape(get("workId"))+"/versions/"+url.PathEscape(get("versionId"))+"/publish", body, "")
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
		for _, k := range []string{"harnessVersion", "environment", "method", "number", "taskId", "verificationKind"} {
			if v, ok := a[k]; ok {
				if string(v) == "null" {
					return 0, nil, badToolArgs(k + " 不能为 null")
				}
				body[k] = v
			}
		}
		return do("POST", "/api/works/"+url.PathEscape(get("workId"))+"/versions/"+url.PathEscape(get("versionId"))+"/evidence", body, "")
	case "yaji_import_git_version":
		if err := required("workId", "url", "semver"); err != nil {
			return 0, nil, err
		}
		body := map[string]any{"url": get("url"), "ref": get("ref"), "subdir": get("subdir"), "semver": get("semver"), "notes": get("notes"), "previewEntry": get("previewEntry")}
		if raw, ok := a["creation"]; ok {
			body["creation"] = raw
		}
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
	case "yaji_search_audit":
		q := url.Values{}
		if v := get("q"); v != "" {
			q.Set("q", v)
		}
		if raw, ok := a["limit"]; ok && strings.TrimSpace(string(raw)) != "null" {
			var n int64
			if json.Unmarshal(raw, &n) == nil {
				// 越界值交给业务层返回 invalid，不静默丢弃或改写。
				q.Set("limit", strconv.FormatInt(n, 10))
			}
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
	preferred := []string{"downloadId", "issueId", "reportId", "commentId", "labelId", "workId", "versionId", "approvalId", "uploadId", "jobId", "operationId", "userId"}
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

func toolObjectID(name string, body map[string]any) string {
	switch name {
	case "yaji_get_version_quality":
		return mapString(body, "versionId")
	case "yaji_preview_reuse":
		reuse, _ := body["reuse"].(map[string]any)
		return mapString(reuse, "versionId")
	case "yaji_get_topic":
		topic, _ := body["topic"].(map[string]any)
		return mapString(topic, "id")
	case "yaji_get_issue":
		issue, _ := body["issue"].(map[string]any)
		return mapString(issue, "id")
	case "yaji_get_work_analytics":
		work, _ := body["work"].(map[string]any)
		return mapString(work, "id")
	}
	if IsReadOnlyAnalyticsTool(name) {
		return ""
	}
	return extractObjectID(body)
}

func toolStatus(name string, body map[string]any) string {
	if v, ok := body["status"].(string); ok && v != "" {
		return v
	}
	switch name {
	case "yaji_create_upload":
		return "awaiting_upload"
	case "yaji_issue_upload_grant":
		return "grant_issued"
	case "yaji_get_upload_status":
		return "ok"
	case "yaji_upload_part":
		return "part_ready"
	case "yaji_create_work":
		return "private"
	case "yaji_update_work", "yaji_set_work_cover":
		return "ok"
	case "yaji_update_version":
		return "ready"
	case "yaji_delete_version":
		return "deleted"
	case "yaji_confirm_version_license":
		return "confirmed"
	case "yaji_fork_version":
		return "private"
	case "yaji_create_version", "yaji_import_git_version":
		return "ready"
	case "yaji_publish_version":
		return "published"
	case "yaji_reissue_version":
		if version, ok := body["version"].(map[string]any); ok && mapString(version, "status") == workstate.VersionReady {
			return "ready"
		}
		return "published"
	case "yaji_withdraw_version":
		return "withdrawn"
	case "yaji_record_version_evidence":
		return "evidence_recorded"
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
	}
	if st := P3ToolStatus(name, body); st != "" {
		return st
	}
	if st := TopicToolStatus(name); st != "" {
		return st
	}
	if st := P2ToolStatus(name, body); st != "" {
		return st
	}
	if st := P1ToolStatus(name, body); st != "" {
		return st
	}
	return "ok"
}

func toolNextSteps(name, status string) []string {
	switch name {
	case "yaji_preview_action":
		return []string{"ifApplied 是条件结果。只有 allowed=true 且委托覆盖该影响时才可提交 expectedSnapshot，预览不会自动执行或批准"}
	case "yaji_start_task", "yaji_advance_task", "yaji_get_task":
		return []string{"用 yaji_get_task 核对 revision、nextAction 和 preview。只查进度到此停止。wait_approval 需等待，verify 需当前问题和固定版的作者实测证据，changed/blocked 需停止复核。"}
	case "yaji_get_version_quality":
		return []string{"核对比较方向和验证种类。作者自测只覆盖所述用例，公开问题按编号单独核对。查看不授权下载、运行或升级。"}
	case "yaji_search_capabilities":
		return []string{"按任务选择 versionId，调用 yaji_get_capability 查看用法"}
	case "yaji_preview_reuse":
		return []string{"仅 canReuse=true 时核对实际来源、许可和逐层依赖。预览不授予上传或公开权限，交回成品时仅传 creation.reuse，不上传 brief。"}
	case "yaji_get_creation_recipe":
		return []string{"仅选可用的制作方法，按固定 versionId 调用 yaji_get_capability；来源和演示不等于运行依赖"}
	case "yaji_get_capability":
		return []string{"调用 yaji_resolve_dependencies 检查直接运行依赖；执行前核对用户委托"}
	case "yaji_resolve_dependencies":
		return []string{"缺少必要依赖时停止，按 versionId 递归核对子依赖并去重，固定版本不能漂移"}

	case "yaji_create_upload":
		if status == "uploading" || status == "awaiting_upload" {
			return []string{"由受信宿主调用 yaji_issue_upload_grant 签发并上传，全部完成后调用 yaji_complete_upload", "不要把上传凭据放入工具参数、输出或证据；过期就重新签发", "上传成功后用 yaji_create_version（传 uploadId）建草稿"}
		}
		return []string{"用 uploadId 和同一账号仍有效的 OAuth 授权经认证传输端 PUT 原始字节；不要把凭据放入工具参数或输出", "上传成功后用 yaji_create_version（传 uploadId）建草稿"}
	case "yaji_get_upload_status":
		return []string{"pending：按 receivedParts/missingParts 继续签发并上传；uploaded：调用 yaji_create_version；used：已提交版本，不要重复上传", "状态查询是只读的，不写通用幂等快照"}
	case "yaji_issue_upload_grant":
		return []string{"仅由受信宿主使用返回的 URL 和请求头完成 PUT，不向模型传递或持久化凭据", "过期或被撤销后重新签发；同一目标重新签发会替换旧授权", "完成后调用 yaji_complete_upload"}
	case "yaji_upload_part":
		return []string{"由传输端用同一 OAuth Bearer PUT 原始字节到返回的 partUrl，并带 X-Part-Sha256", "需要断点续传时先查上传状态（GET /api/transfers/uploads/{uploadId}）补齐 missingParts", "全部分片完成后调用 yaji_complete_upload"}
	case "yaji_complete_upload":
		return []string{"调用 yaji_create_version（传 uploadId）创建 ready 版本；上传完成不等于已发布", "发版前用 yaji_preview_action 核对影响和委托"}
	case "yaji_create_work":
		return []string{"经授权用 yaji_create_version(workId, semver, files=[...]) 创建版本草稿", "大包/二进制：yaji_create_upload → 授权/PUT → yaji_complete_upload → yaji_create_version(uploadId)", "默认私有。发版、公开前分别用 yaji_preview_action 核对影响和授权"}
	case "yaji_update_work", "yaji_set_work_cover":
		return []string{"用 yaji_get_work 复核标题/简介/标签/封面；资料编辑不产生新版本"}
	case "yaji_update_version":
		return []string{"核对版本号、说明和预览入口。若需发版，先用 yaji_preview_action 核对影响和委托", "如改动了协议/版权，发布前按需 yaji_confirm_version_license 记录确认"}
	case "yaji_delete_version":
		return []string{"草稿已删除；如需重新发版，调用 yaji_create_version 创建新版本", "已发布版本不能删除，只能撤回或创建修正版"}
	case "yaji_confirm_version_license":
		return []string{"协议确认已记录。若需发版，先用 yaji_preview_action 重新核对影响和委托", "确认理由已写入审计；不要重复确认或把它当成发布成功"}
	case "yaji_create_version":
		if status == "published" {
			return []string{"版本已发布。如需公开整件作品，先用 yaji_preview_action(action=share) 核对影响和委托", "使用固定版本引用 @owner/slug@version；默认版本/最新版本已按 SemVer 重算"}
		}
		return []string{"核对 digest 与 dist.sha256/dist.size。若需发版，先用 yaji_preview_action 核对影响和委托", "遇到协议冲突，作者明确确认后才能调用 yaji_confirm_version_license"}
	case "yaji_publish_version":
		return []string{"defaultVersionId/latestVersionId 已按 SemVer 重算。若需公开，先用 yaji_preview_action(action=share) 核对整个作品的受众和委托", "使用固定版本链接与 dist.sha256，不要引用 latest/next 作为固定安装目标"}
	case "yaji_reissue_version":
		if status == "ready" {
			return []string{"修正版仍为草稿，旧版本保持不变。发版前先用 yaji_preview_action 核对影响与委托，撤回旧版需单独授权"}
		}
		return []string{"修正版已复用旧 dist 重建 manifest，旧版本已撤回；核对 source/license 与 manifest 摘要"}
	case "yaji_withdraw_version":
		return []string{"旧链接不会回退到其他版本；如需新内容请发布新版本", "检查是否存在下载/预览旧票据（服务端会立即失效）"}
	case "yaji_get_approval":
		return []string{"pending：等待独立管理员经已验证渠道批准；consumed：查询目标确认结果后继续，无需再次批准", "不要复用已取消或过期的 approvalId"}
	case "yaji_record_version_evidence":
		return []string{"证据已记录；这不等于平台验证通过或客户端兼容", "若结果为 failed，修复后发布新版本并重新记录证据"}
	case "yaji_set_work_visibility":
		if status == "pending_approval" {
			return []string{"保持私有，等待独立管理员经已验证渠道批准；用 yaji_get_approval 查询状态", "审批被拒绝/过期时需重新发起"}
		}
		return []string{"公开后可设置 allowFork；转私立即生效"}
	case "yaji_fork_version":
		return []string{"Fork 是独立私有作品；发布前请检查来源声明与许可", "确认副本可读后再决定是否公开"}

	case "yaji_create_download_ticket":
		return []string{"受信宿主用返回的票据 URL 和对应 OAuth 授权下载并核对 SHA-256，不向模型传递票据"}
	case "yaji_approve_action":
		return []string{"用 yaji_get_operation 查询执行结果；审批已一次性消费", "向发起人回报结果；不要重复批准"}
	case "yaji_deny_action":
		return []string{"用 yaji_get_approval 复核拒绝结果；审批不能被复用", "如仍有发布需求，请发起人修正后重新申请或按 auto 模式确认实例配置"}
	case "yaji_search_audit":
		return []string{"用 operationId 或对象 ID 进一步定位；审计不含令牌/密码/完整文件内容"}
	case "yaji_set_work_tags":
		return []string{"用 yaji_get_work 复核标签展示；标签变更不产生新版本，也不改变已发布文件"}
	case "yaji_edit_exhibition", "yaji_set_curation":
		return []string{"用 yaji_get_exhibition 复核当前作品展"}
	case "yaji_set_representative_work":
		return []string{"通过 yaji_get_creation_recipe 复核目标版本的代表作状态"}
	case "yaji_like_work":
		return []string{"用 yaji_get_work_stats 查看点赞计数；点赞是幂等切换动作"}
	case "yaji_import_git_version":
		return []string{"导入只保存 subdir 快照。若需发版，先用 yaji_preview_action 核对影响和委托", "核对导入版本的 dist.sha256 与来源 commit"}
	}
	if steps := P3ToolNextSteps(name, status); len(steps) > 0 {
		return steps
	}
	if steps := TopicToolNextSteps(name, status); len(steps) > 0 {
		return steps
	}
	if steps := P2ToolNextSteps(name, status); len(steps) > 0 {
		return steps
	}
	if steps := P1ToolNextSteps(name, status); len(steps) > 0 {
		return steps
	}
	return []string{}
}
